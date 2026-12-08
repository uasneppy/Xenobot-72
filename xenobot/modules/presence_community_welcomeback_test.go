//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberactivity"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// welcomeBackOn switches the group's Welcome-backs on or off through the repository.
func (e *communityEnv) welcomeBackOn(on bool) {
	e.t.Helper()
	if err := presence.SetWelcomeBackEnabled(context.Background(), e.chatID, on, 1); err != nil {
		e.t.Fatalf("SetWelcomeBackEnabled: %v", err)
	}
	cache.DeleteCache(presence.CacheKey(e.chatID))
}

// observes counts every call of the activity write from now on.
func (e *communityEnv) observes() *atomic.Int64 {
	e.t.Helper()
	var calls atomic.Int64
	real := communityActivityObserve
	chatSwap(e.t, &communityActivityObserve, func(ctx context.Context, chatID, userID int64, now time.Time, rule memberactivity.WelcomeRule) (bool, error) {
		calls.Add(1)
		return real(ctx, chatID, userID, now, rule)
	})
	return &calls
}

// advance moves the Shows Up clock and miniredis forward together.
func (e *communityEnv) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
	e.mr.FastForward(d)
}

// regular seeds a member who was active on days distinct days and last seen away before the env's clock, never welcomed
// back.
func (e *communityEnv) regular(name string, days int, away time.Duration) *gotgbot.User {
	e.t.Helper()
	user := e.member(name)
	lastSeen := e.clock().Add(-away)
	row := models.ChatMemberActivity{
		ChatID: e.chatID, UserID: user.Id,
		FirstSeenUnix: lastSeen.AddDate(0, -6, 0).Unix(), LastSeenUnix: lastSeen.Unix(),
		ActiveDays: days, LastActiveDay: int(memberactivity.UTCDay(lastSeen)),
	}
	if err := db.DB.Create(&row).Error; err != nil {
		e.t.Fatalf("seed activity: %v", err)
	}
	return user
}

// activity is a member's stored activity row.
func (e *communityEnv) activity(user *gotgbot.User) (models.ChatMemberActivity, bool) {
	e.t.Helper()
	row, found, err := memberactivity.Get(context.Background(), e.chatID, user.Id)
	if err != nil {
		e.t.Fatalf("memberactivity.Get: %v", err)
	}
	return row, found
}

// say delivers one unaddressed message of the member through the real dispatcher and returns it.
func (e *communityEnv) say(user *gotgbot.User) *gotgbot.Message {
	e.t.Helper()
	msg := e.message(user, "just chatting")
	e.deliver(msg)
	return msg
}

// welcomeBacks is the quiet replies the bot sent that carry the member's welcome-back line.
func (e *communityEnv) welcomeBacks(user *gotgbot.User) []map[string]any {
	var out []map[string]any
	want := communityWelcomeBackText(e.chatID, *user)
	for _, call := range e.client.callsFor("sendMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == fmt.Sprint(e.chatID) && fmt.Sprint(call.Params["text"]) == want {
			out = append(out, call.Params)
		}
	}
	return out
}

// anyWelcomeBack counts the welcome-back replies of every member: a quiet reply to a message that is no conversation turn.
func (e *communityEnv) anyWelcomeBack(users ...*gotgbot.User) int {
	total := 0
	for _, user := range users {
		total += len(e.welcomeBacks(user))
	}
	return total
}

// direct runs the activity watcher on a hand-built update, for the paths the dispatcher reaches only through other
// handlers (an active-floor turn, a message moderation is removing).
func (e *communityEnv) direct(user *gotgbot.User, mark func(*ext.Context)) {
	e.t.Helper()
	msg := e.message(user, "just chatting")
	ctx := ext.NewContext(e.bot, &gotgbot.Update{UpdateId: 1, Message: msg}, map[string]any{})
	mark(ctx)
	communityActivityWatch(e.bot, ctx, user.Id)
	chatJobs.wait()
}

// TestCommunityWelcomeBack: the activity of an unaddressed message is written at most once per member per 6 h and never
// with the switch off; an established regular who speaks after a long silence is welcomed back once, quietly, under a
// member, a group and a throttle claim; and nothing is written or posted for an addressed turn, a Staff Group, a
// lockdown, a moderated message or a forgotten member.
func TestCommunityWelcomeBack(t *testing.T) {
	t.Run("the activity write is throttled per member and absent when off", func(t *testing.T) {
		env := newCommunityEnv(t)
		calls := env.observes()
		off := env.member("Quiet")
		env.say(off)
		if calls.Load() != 0 || env.mr.Exists(communityActivitySeenKey(env.chatID, off.Id)) {
			t.Fatal("a group with Welcome-backs off wrote activity or a throttle key")
		}
		if _, found := env.activity(off); found {
			t.Fatal("a group with Welcome-backs off stored an activity row")
		}
		env.welcomeBackOn(true)
		alice := env.member("Alice")
		env.say(alice)
		env.say(alice)
		if calls.Load() != 1 {
			t.Fatalf("activity writes for two messages inside the throttle = %d, want 1", calls.Load())
		}
		if row, found := env.activity(alice); !found || row.ActiveDays != 1 {
			t.Fatalf("the first message stored %+v (found %v), want one active day", row, found)
		}
		if ttl := env.mr.TTL(communityActivitySeenKey(env.chatID, alice.Id)); ttl != communityActivitySeenTTL {
			t.Fatalf("throttle ttl = %v, want %v", ttl, communityActivitySeenTTL)
		}
		env.advance(communityActivitySeenTTL + time.Second)
		env.say(alice)
		if calls.Load() != 2 {
			t.Fatalf("activity writes after the throttle ended = %d, want 2", calls.Load())
		}
	})

	t.Run("a regular returning after 21 days is welcomed back once", func(t *testing.T) {
		env := newCommunityEnv(t)
		env.welcomeBackOn(true)
		nine := env.regular("Nine", 9, 22*24*time.Hour)
		short := env.regular("Short", 10, 20*24*time.Hour)
		env.say(nine)
		env.say(short)
		if env.anyWelcomeBack(nine, short) != 0 {
			t.Fatal("a member with 9 active days or a 20 day gap was welcomed back")
		}
		for _, user := range []*gotgbot.User{nine, short} {
			if row, _ := env.activity(user); row.LastSeenUnix != env.clock().Unix() || row.WelcomedBackUnix != 0 {
				t.Fatalf("activity of %d after a refused return = %+v", user.Id, row)
			}
		}
		regular := env.regular("Heron", 10, 22*24*time.Hour)
		msg := env.say(regular)
		lines := env.welcomeBacks(regular)
		if len(lines) != 1 {
			t.Fatalf("welcome-back replies = %d, want 1", len(lines))
		}
		reply := chatReplyTo(t, lines[0])
		if reply.MessageId != msg.MessageId || reply.AllowSendingWithoutReply {
			t.Fatalf("reply parameters = %+v, want the message %d with no sending without reply", reply, msg.MessageId)
		}
		if lines[0]["disable_notification"] != true || lines[0]["parse_mode"] != "HTML" {
			t.Fatalf("the welcome-back is not a quiet HTML post: %v", lines[0])
		}
		if row, _ := env.activity(regular); row.WelcomedBackUnix != env.clock().Unix() {
			t.Fatalf("welcomed_back_unix = %d, want %d", row.WelcomedBackUnix, env.clock().Unix())
		}
		env.advance(communityActivitySeenTTL + time.Second)
		env.say(regular)
		if len(env.welcomeBacks(regular)) != 1 {
			t.Fatal("a second message welcomed the member back again")
		}
	})

	t.Run("a group claim of 3 h and a member claim of 60 days hold", func(t *testing.T) {
		env := newCommunityEnv(t)
		env.welcomeBackOn(true)
		x := env.regular("Xavier", 12, 25*24*time.Hour)
		y := env.regular("Yara", 12, 25*24*time.Hour)
		env.say(x)
		if env.anyWelcomeBack(x) != 1 || !env.mr.Exists(communityWelcomeBackCooldownKey(env.chatID)) {
			t.Fatal("the first regular was not welcomed back with the group claim taken")
		}
		if ttl := env.mr.TTL(communityWelcomeBackCooldownKey(env.chatID)); ttl != communityWelcomeBackChatCooldown {
			t.Fatalf("group claim ttl = %v, want %v", ttl, communityWelcomeBackChatCooldown)
		}
		env.say(y)
		if env.anyWelcomeBack(y) != 0 {
			t.Fatal("a second regular was welcomed back inside the group cooldown")
		}
		if row, _ := env.activity(y); row.LastSeenUnix != env.clock().Unix() || row.WelcomedBackUnix != 0 {
			t.Fatalf("activity of the cooled member = %+v, want recorded and not claimed", row)
		}
		env.advance(communityWelcomeBackChatCooldown + time.Second)
		z := env.regular("Zoya", 12, 25*24*time.Hour)
		env.say(z)
		if env.anyWelcomeBack(z) != 1 {
			t.Fatal("a regular was not welcomed back after the group cooldown ended")
		}
		env.advance(30 * 24 * time.Hour)
		env.say(x)
		if env.anyWelcomeBack(x) != 1 {
			t.Fatalf("a member returning 30 days after a welcome-back got %d replies in all, want the first only", env.anyWelcomeBack(x))
		}
	})

	t.Run("an addressed turn, an active floor and a moderated message write nothing", func(t *testing.T) {
		env := newCommunityEnv(t)
		env.welcomeBackOn(true)
		calls := env.observes()
		if err := presence.SetVocativeEnabled(context.Background(), env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		cache.DeleteCache(presence.CacheKey(env.chatID))
		env.provider.script(chatAnswerText("Noted."), chatAnswerText("Noted."))
		mentioned := env.regular("Mentioned", 10, 22*24*time.Hour)
		env.deliver(env.mention(mentioned, "status?"))
		called := env.regular("Called", 10, 22*24*time.Hour)
		env.deliver(env.message(called, "Ксеноботе, звіт?"))
		floor := env.regular("Floor", 10, 22*24*time.Hour)
		env.direct(floor, func(ctx *ext.Context) { ctx.Data[chatActiveFloorEnqueuedKey] = true })
		moderated := env.regular("Moderated", 10, 22*24*time.Hour)
		env.direct(moderated, markUpdateModerated)
		if calls.Load() != 0 {
			t.Fatalf("activity writes for addressed, floor and moderated messages = %d, want 0", calls.Load())
		}
		for _, user := range []*gotgbot.User{mentioned, called, floor, moderated} {
			if row, _ := env.activity(user); row.WelcomedBackUnix != 0 || row.LastSeenUnix == env.clock().Unix() {
				t.Fatalf("activity of %d changed: %+v", user.Id, row)
			}
		}
	})

	t.Run("a Staff Group, a lockdown and a forgotten member write nothing", func(t *testing.T) {
		env := newCommunityEnv(t)
		env.welcomeBackOn(true)
		calls := env.observes()

		chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{ChatID: env.chatID} })
		staff := env.regular("Staff", 10, 22*24*time.Hour)
		env.say(staff)
		chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return nil })

		chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return &models.ChatLockdown{ChatID: env.chatID}, nil })
		locked := env.regular("Locked", 10, 22*24*time.Hour)
		env.say(locked)
		chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, nil })

		forgotten := env.regular("Forgotten", 10, 22*24*time.Hour)
		msg := env.message(forgotten, "just chatting")
		chatMarkForgotten(context.Background(), env.chatID, forgotten.Id, msg.Date)
		env.deliver(msg)

		if calls.Load() != 0 {
			t.Fatalf("activity writes for a Staff Group, a lockdown and a forgotten member = %d, want 0", calls.Load())
		}
		if env.anyWelcomeBack(staff, locked, forgotten) != 0 {
			t.Fatal("a welcome-back was posted where nothing may be")
		}
	})

	t.Run("a forget that lands between the check and the write deletes the row again", func(t *testing.T) {
		env := newCommunityEnv(t)
		env.welcomeBackOn(true)
		var racedUser int64
		real := communityActivityObserve
		chatSwap(t, &communityActivityObserve, func(ctx context.Context, chatID, userID int64, now time.Time, rule memberactivity.WelcomeRule) (bool, error) {
			racedUser = userID
			chatMarkForgotten(context.Background(), chatID, userID, 0)
			return real(ctx, chatID, userID, now, rule)
		})
		member := env.regular("Raced", 10, 22*24*time.Hour)
		env.say(member)
		if racedUser != member.Id {
			t.Fatal("the activity write did not run")
		}
		if _, found := env.activity(member); found {
			t.Fatal("an activity row written across a forget survived")
		}
		if env.anyWelcomeBack(member) != 0 {
			t.Fatal("a forgotten member was welcomed back")
		}
	})
}

// TestCommunityLogsCarryIDsOnly: the failure lines of the milestone and the welcome-back name the chat and carry no name,
// no error text and no stored value.
func TestCommunityLogsCarryIDsOnly(t *testing.T) {
	env := newCommunityEnv(t)
	lines := showsUpLogLines(t)
	env.milestonesOn(true)
	env.welcomeBackOn(true)

	chatSwap(t, &communityMemberCount, func(context.Context, *gotgbot.Bot, int64) (int64, error) {
		return 0, errors.New("Internal " + showsUpSentinelError)
	})
	env.join(env.newJoiner())

	real := communityActivityObserve
	chatSwap(t, &communityActivityObserve, func(context.Context, int64, int64, time.Time, memberactivity.WelcomeRule) (bool, error) {
		return false, errors.New("Internal " + showsUpSentinelError)
	})
	env.say(env.member(showsUpSentinelName))
	chatSwap(t, &communityActivityObserve, real)

	named := env.regular(showsUpSentinelName, 10, 22*24*time.Hour)
	named.LastName = "Heron-last-x7"
	env.failSends(&gotgbot.TelegramError{Method: "sendMessage", Code: 500, Description: "Internal " + showsUpSentinelError})
	env.say(named)
	if got := len(env.welcomeBacks(named)); got != 1 {
		t.Fatalf("welcome-back send attempts = %d, want the refused one", got)
	}
	showsUpWantLines(t, *lines, "the member count could not be read", "the member activity could not be recorded", "the community post could not be sent")
	for _, line := range *lines {
		if strings.Contains(line, "Heron-last-x7") {
			t.Errorf("a log line carries a last name: %s", line)
		}
	}
}

// TestCommunityPostsFitEveryLocale: the milestone line for the largest count and the welcome-back for a member whose
// 64-rune name holds markup and a right-to-left override fit one Telegram message in all 8 languages, with the name
// escaped and isolated and no placeholder left unfilled.
func TestCommunityPostsFitEveryLocale(t *testing.T) {
	withRealLocales(t)
	chatID := uniqueModuleChatID()
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{})
		for _, key := range []string{"chat_lang", "chat_settings", "chat"} {
			cache.DeleteCache(cache.CacheKey(key, chatID))
		}
	})
	head := "<script>&amp;\u202e"
	name := head + strings.Repeat("é", 64-len([]rune(head)))
	member := gotgbot.User{Id: 7000, FirstName: name}
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		if err := lang.ChangeGroupLanguage(chatID, code); err != nil {
			t.Fatalf("ChangeGroupLanguage(%s): %v", code, err)
		}
		milestone := communityMilestoneText(chatID, 1000000000000)
		welcome := communityWelcomeBackText(chatID, member)
		for label, text := range map[string]string{"milestone": milestone, "welcome-back": welcome} {
			switch {
			case text == "":
				t.Errorf("%s/%s: no text", code, label)
			case panelUTF16Len(text) > 1024:
				t.Errorf("%s/%s: %d UTF-16 units, over 1024", code, label, panelUTF16Len(text))
			case strings.Contains(text, "{"):
				t.Errorf("%s/%s: an unfilled placeholder in %q", code, label, text)
			case strings.Contains(text, "\u202e"):
				t.Errorf("%s/%s: a right-to-left override survived", code, label)
			}
		}
		if !strings.Contains(milestone, "1000000000000") {
			t.Errorf("%s: the milestone line does not carry the count: %q", code, milestone)
		}
		switch {
		case strings.Contains(welcome, "<script>") || !strings.Contains(welcome, "&lt;script&gt;"):
			t.Errorf("%s: the name is not HTML-escaped: %q", code, welcome)
		case !strings.Contains(welcome, "\u2068") || !strings.Contains(welcome, "\u2069"):
			t.Errorf("%s: the name is not isolated", code)
		}
	}
}

// TestCommunityThreadHealGuard: a community post that finds its topic deleted or closed heals the group's stored ritual
// topic only when the post went to that stored topic and it is still the stored one. A welcome-back replies in the
// member's own topic, so a closed topic there never erases the group's /setritual binding; a ritual topic an admin
// re-bound while a greeting was in flight is never reset to General.
func TestCommunityThreadHealGuard(t *testing.T) {
	t.Run("a welcome-back into a closed topic keeps the ritual topic binding", func(t *testing.T) {
		env := newCommunityEnv(t)
		env.welcomeBackOn(true)
		const ritualTopic, memberTopic int64 = 77, 88
		if err := presence.SetRitualThreadID(context.Background(), env.chatID, ritualTopic, 1); err != nil {
			t.Fatal(err)
		}
		cache.DeleteCache(presence.CacheKey(env.chatID))
		regular := env.regular("Heron", 10, 22*24*time.Hour)
		env.failSends(&gotgbot.TelegramError{Method: "sendMessage", Code: 400, Description: "Bad Request: TOPIC_CLOSED"})
		msg := env.message(regular, "just chatting")
		msg.IsTopicMessage, msg.MessageThreadId = true, memberTopic
		env.deliver(msg)
		if got := len(env.welcomeBacks(regular)); got != 1 {
			t.Fatalf("welcome-back send attempts = %d, want the refused one", got)
		}
		fresh, err := presence.GetFresh(context.Background(), env.chatID)
		if err != nil || fresh.RitualThreadID != ritualTopic {
			t.Fatalf("RitualThreadID = %d (err %v), want %d kept", fresh.RitualThreadID, err, ritualTopic)
		}
	})

	t.Run("a ritual topic re-bound during the post is not reset", func(t *testing.T) {
		env := newBirthdayGreetingEnv(t)
		const oldTopic, newTopic int64 = 77, 99
		if err := presence.SetRitualThreadID(context.Background(), env.chatID, oldTopic, 1); err != nil {
			t.Fatal(err)
		}
		env.celebrant(12, 2)
		real := communityBirthdayList
		chatSwap(t, &communityBirthdayList, func(ctx context.Context, chatID int64, month, day int, feb29 bool, year, limit int) ([]birthdays.Birthday, error) {
			if err := presence.SetRitualThreadID(ctx, chatID, newTopic, 1); err != nil {
				t.Errorf("SetRitualThreadID: %v", err)
			}
			return real(ctx, chatID, month, day, feb29, year, limit)
		})
		env.sendError(&gotgbot.TelegramError{Method: "sendMessage", Code: 400, Description: "Bad Request: message thread not found"})
		env.tick()
		fresh, err := presence.GetFresh(context.Background(), env.chatID)
		if err != nil || fresh.RitualThreadID != newTopic {
			t.Fatalf("RitualThreadID = %d (err %v), want the re-bound %d kept", fresh.RitualThreadID, err, newTopic)
		}
	})
}
