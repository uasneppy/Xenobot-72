//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

const repeatText = "Earn a fortune from home, ask me how today"

func repeatMessage(m *gotgbot.Message) { m.Text = repeatText }

func repeatRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	server := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	mreqSwap(t, &modRedisClient, func() *redis.Client { return rdb })
	return server
}

func repeatRule(t *testing.T, chatID int64, action int) {
	t.Helper()
	if _, err := newcomers.Set(context.Background(), chatID, 1, func(s *newcomers.Settings) { s.RepeatAction = action }); err != nil {
		t.Fatal(err)
	}
}

func newRepeatEnv(t *testing.T, action int) *newcomerRuleEnv {
	t.Helper()
	env := newNewcomerRuleEnv(t)
	repeatRule(t, env.chat.Id, action)
	return env
}

func (e *newcomerRuleEnv) post(userID int64) gotgbot.Message {
	msg := e.from(userID, repeatMessage)
	e.deliver(msg, false)
	return msg
}

func (e *newcomerRuleEnv) muted() []int64 {
	var ids []int64
	for _, call := range e.client.callsFor("restrictChatMember") {
		id, _ := strconv.ParseInt(fmt.Sprint(call.Params["user_id"]), 10, 64)
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (e *newcomerRuleEnv) recordOf(userID int64) []string {
	var out []string
	for _, r := range e.records() {
		if r.TargetID == userID {
			if r.Source != modrecords.SourceRepeat || r.ActorKind != modrecords.ActorRule {
				e.t.Errorf("record = %+v", r)
			}
			out = append(out, r.Action+" "+r.Reason[strings.LastIndexByte(r.Reason, ' ')+1:])
		}
	}
	slices.Sort(out)
	return out
}

func TestRepeatByOneMember(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDeleteMute)
	member := uniqueLinkOwnerID() // established: no row

	env.post(member)
	second := env.post(member)
	env.deliver(second, false) // redelivered
	if env.deleted() != 0 {
		t.Fatal("two copies were enough")
	}
	env.post(member)
	if calls := env.client.callsFor("deleteMessages"); len(calls) != 1 || env.deleted() != 3 {
		t.Fatalf("deleteMessages calls %d, deleted %d, want 1 and 3", len(calls), env.deleted())
	}
	if got := env.muted(); !slices.Equal(got, []int64{member}) {
		t.Fatalf("muted = %v", got)
	}
	if got := env.client.callsFor("restrictChatMember")[0].Params["until_date"]; got == nil {
		t.Fatal("the mute has no end")
	}
	notices := env.notices()
	if len(notices) != 1 || !strings.Contains(notices[0], "New&lt;b&gt;") {
		t.Fatalf("notices = %q", notices)
	}
	if got := env.recordOf(member); !slices.Equal(got, []string{"mute 3"}) {
		t.Fatalf("records = %v", got)
	}

	env.post(member)
	if env.deleted() != 4 || len(env.muted()) != 1 || len(env.records()) != 1 || len(env.notices()) != 1 {
		t.Fatalf("a later copy: deleted %d, mutes %d, records %d, notices %d",
			env.deleted(), len(env.muted()), len(env.records()), len(env.notices()))
	}
}

// TestRepeatComparesOwnWords: different stories of one channel, and different pictures with no caption over
// the channel's own button, are not one message posted again; the same words over a button are.
func TestRepeatComparesOwnWords(t *testing.T) {
	channel := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "channel", Title: "Everyday news of our district"}
	button := buttonMessage(gotgbot.InlineKeyboardButton{Text: "Subscribe to the channel", Url: "https://t.me/district"}).ReplyMarkup
	for name, tc := range map[string]struct {
		set    func(m *gotgbot.Message, i int)
		copies bool
	}{
		"stories": {set: func(m *gotgbot.Message, i int) { m.Story = &gotgbot.Story{Chat: channel, Id: int64(i + 1)} }},
		"pictures over one button": {set: func(m *gotgbot.Message, i int) {
			m.Photo, m.ReplyMarkup = []gotgbot.PhotoSize{{FileId: fmt.Sprint("file", i)}}, button
		}},
		"words over one button": {copies: true, set: func(m *gotgbot.Message, _ int) { m.Text, m.ReplyMarkup = "read this", button }},
		"one caption":           {copies: true, set: func(m *gotgbot.Message, _ int) { m.Photo, m.Caption = []gotgbot.PhotoSize{{}}, repeatText }},
	} {
		t.Run(name, func(t *testing.T) {
			repeatRedis(t)
			env := newRepeatEnv(t, newcomers.RepeatDeleteMute)
			member := uniqueLinkOwnerID()
			for i := range repeatCopies {
				env.deliver(env.from(member, func(m *gotgbot.Message) { tc.set(m, i) }), false)
			}
			if removed, muted := env.deleted() > 0, len(env.muted()) > 0; removed != tc.copies || muted != tc.copies {
				t.Errorf("deleted = %d, muted = %v, want copies %v", env.deleted(), env.muted(), tc.copies)
			}
		})
	}
}

func TestRepeatBySeveralMembers(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDeleteMute)
	old, fresh, other := uniqueLinkOwnerID(), env.member(0), env.member(0)

	env.post(old)
	env.post(fresh)
	env.post(other)
	if env.deleted() != 3 {
		t.Fatalf("deleted = %d, want 3", env.deleted())
	}
	want := []int64{fresh, other}
	slices.Sort(want)
	if got := env.muted(); !slices.Equal(got, want) {
		t.Fatalf("muted = %v, want the new members %v", got, want)
	}
	notices := env.notices()
	if len(notices) != 1 || strings.Contains(notices[0], "tg://user") {
		t.Fatalf("notices = %q", notices)
	}
	if got := env.recordOf(old); !slices.Equal(got, []string{"delete 1"}) {
		t.Fatalf("records of the established member = %v", got)
	}

	// Later copies go at once; only a new poster is muted.
	late, trusted := env.member(0), uniqueLinkOwnerID()
	env.post(late)
	env.post(trusted)
	if env.deleted() != 5 || len(env.muted()) != 3 || !slices.Contains(env.muted(), late) || len(env.records()) != 5 {
		t.Fatalf("later copies: deleted %d, muted %v, records %d", env.deleted(), env.muted(), len(env.records()))
	}
}

func TestRepeatReplicasAlbumsAndAIReports(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDelete)
	replica := *env
	replica.dispatcher = ext.NewDispatcher(&ext.DispatcherOpts{})
	LoadBlacklists(replica.dispatcher)
	LoadLockdown(env.dispatcher) // notes the album items

	member := uniqueLinkOwnerID()
	album := func(e *newcomerRuleEnv, group string) (first gotgbot.Message) {
		for i := range 2 {
			msg := e.from(member, func(m *gotgbot.Message) {
				m.MediaGroupId, m.Photo = group, []gotgbot.PhotoSize{{FileId: "p"}}
				if i == 0 {
					m.Caption = repeatText
				}
			})
			env.msgID, replica.msgID = e.msgID, e.msgID
			env.deliver(msg, false)
			if i == 0 {
				first = msg
			}
		}
		return first
	}
	first := album(env, "rep-a")
	replica.deliver(first, false) // redelivered to the other replica
	album(env, "rep-b")
	if env.deleted() != 0 {
		t.Fatal("two albums and a redelivery counted as three copies")
	}
	album(env, "rep-c")
	if env.deleted() != 6 || len(env.client.callsFor("deleteMessages")) != 1 {
		t.Fatalf("deleted = %d, want the six items of three albums", env.deleted())
	}
	if len(env.muted()) != 0 {
		t.Fatalf("delete only muted %v", env.muted())
	}
	if got := env.recordOf(member); !slices.Equal(got, []string{"delete 3"}) {
		t.Fatalf("records = %v", got)
	}
	// The AI filter's late deletion of a message this rule reported keeps its own record, with no
	// second notice.
	task := aispamTask{
		bot: env.bot, chat: env.chat, chatID: env.chat.Id, messageID: first.MessageId, itemKey: raidAIItemKey(&first),
		userID: member, user: *first.From, repeatOn: true,
	}
	aispamReportRemoval(context.Background(), task, modRemoval{confirmed: true, first: true})
	if len(env.records()) != 2 || len(env.notices()) != 1 {
		t.Fatalf("records %d, notices %d after the AI filter's deletion of a reported message", len(env.records()), len(env.notices()))
	}

	// And the other way round: what the AI filter reported first is not reported again.
	others := []int64{uniqueLinkOwnerID(), uniqueLinkOwnerID(), uniqueLinkOwnerID()}
	say := func(userID int64) gotgbot.Message {
		msg := env.from(userID, func(m *gotgbot.Message) { m.Text = "another advertisement, posted by three" })
		env.deliver(msg, false)
		return msg
	}
	say(others[0])
	say(others[1])
	last := env.from(others[2], func(m *gotgbot.Message) { m.Text = "another advertisement, posted by three" })
	if !modReportClaim(env.chat.Id, raidAIItemKey(&last), modClaimAI) {
		t.Fatal("the claim was taken")
	}
	notices := len(env.notices())
	env.deliver(last, false)
	if len(env.recordOf(others[2])) != 0 || len(env.recordOf(others[0])) != 1 || len(env.notices()) != notices {
		t.Fatalf("after the AI report: records %d, notices %d", len(env.records()), len(env.notices()))
	}
}

func TestRepeatSpares(t *testing.T) {
	server := repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDeleteMute)
	approved := uniqueLinkOwnerID()
	if err := approvals.AddApprovedUser(env.chat.Id, approved, 1, "test"); err != nil {
		t.Fatal(err)
	}
	untouched := func(name string) {
		t.Helper()
		if env.deleted() != 0 || len(env.muted()) != 0 || len(env.records()) != 0 {
			t.Fatalf("%s: deleted %d, muted %v, records %d", name, env.deleted(), env.muted(), len(env.records()))
		}
	}
	member := uniqueLinkOwnerID()
	for range 4 {
		env.post(env.admin.Id)
		env.post(approved)
		env.deliver(env.from(member, func(m *gotgbot.Message) { m.Text = "good morning all" }), false)
		env.deliver(env.from(member, func(m *gotgbot.Message) { m.Text = "/nosuch " + repeatText }), false)
		env.deliver(env.from(member, repeatMessage), true) // an edit
	}
	untouched("admins, approved, short texts, commands and edits")

	mark := spamFingerprint(moderationViewOf(&gotgbot.Message{Text: repeatText}))
	if err := spammarks.Set(context.Background(), env.chat.Id, mark, spammarks.VerdictGood, 1); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		env.post(member)
	}
	untouched("a text marked as not spam")

	server.FlushAll()
	repeatRule(t, env.chat.Id, newcomers.RepeatOff)
	for range 4 {
		env.post(member)
	}
	untouched("the rule off")
	for _, key := range server.Keys() {
		if strings.HasPrefix(key, "xenobot:mod:rep") {
			t.Errorf("the rule is off and %s was written", key)
		}
	}

	repeatRule(t, env.chat.Id, newcomers.RepeatDeleteMute)
	mreqSwap(t, &modRedisClient, func() *redis.Client { return nil })
	for range 4 {
		env.post(uniqueLinkOwnerID())
	}
	untouched("no Redis")
}

func TestRepeatStaffAlert(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDelete)
	staffChat, owner := uniqueModuleChatID(), uniqueLinkOwnerID()
	groups := []int64{env.chat.Id, uniqueModuleChatID(), uniqueModuleChatID(), uniqueModuleChatID()}
	staffCleanup(t, append([]int64{staffChat}, groups...)...)
	t.Cleanup(func() {
		db.DB.Where("chat_id IN ?", groups).Delete(&models.ChatNewcomerSettings{})
	})
	if _, err := staff.CreateStaffGroup(staffChat, owner, "Staff"); err != nil {
		t.Fatal(err)
	}
	for i, id := range groups {
		if err := staff.CreateLink(&models.StaffGroupLink{
			GroupChatID: id, StaffChatID: staffChat, OwnerUserID: owner, GroupTitle: fmt.Sprintf("G<%d>", i),
		}); err != nil {
			t.Fatal(err)
		}
		repeatRule(t, id, newcomers.RepeatDelete)
	}
	sentTo := func(chatID int64) (texts []string) {
		for _, call := range env.client.callsFor("sendMessage") {
			if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(chatID, 10) {
				texts = append(texts, fmt.Sprint(call.Params["text"]))
			}
		}
		return texts
	}
	post := func(userID, chatID int64) {
		msg := env.from(userID, repeatMessage)
		msg.Chat.Id = chatID
		env.deliver(msg, false)
	}

	member := uniqueLinkOwnerID()
	post(member, groups[0])
	post(member, groups[1])
	if len(sentTo(staffChat)) != 0 {
		t.Fatal("two groups were enough")
	}
	post(member, groups[2])
	post(member, groups[3])
	alerts := sentTo(staffChat)
	if len(alerts) != 1 || !strings.Contains(alerts[0], strconv.FormatInt(member, 10)) ||
		!strings.Contains(alerts[0], "G&lt;0&gt;") || !strings.Contains(alerts[0], "G&lt;2&gt;") ||
		!strings.Contains(alerts[0], "3") || strings.Contains(alerts[0], "fortune") {
		t.Fatalf("alerts = %q", alerts)
	}
	for _, id := range groups {
		if len(sentTo(id)) != 0 {
			t.Errorf("group %d was sent %q", id, sentTo(id))
		}
	}
	if env.deleted() != 0 {
		t.Fatalf("the alert acted: deleted %d", env.deleted())
	}

	// A group with the rule off is not one of the three.
	repeatRule(t, groups[1], newcomers.RepeatOff)
	another := uniqueLinkOwnerID()
	for _, id := range groups[:3] {
		post(another, id)
	}
	if len(sentTo(staffChat)) != 1 {
		t.Fatalf("alerts = %d with the rule off in one group", len(sentTo(staffChat)))
	}
}

// repeatClock moves the rule's clock and Redis' expiry together.
func repeatClock(t *testing.T, server *miniredis.Miniredis) func(time.Duration) {
	t.Helper()
	now := time.Unix(1_800_000_000, 0)
	mreqSwap(t, &repeatTime, func() time.Time { return now })
	return func(d time.Duration) {
		now = now.Add(d)
		server.FastForward(d)
	}
}

func repeatKeys(server *miniredis.Miniredis, prefix string) (keys []string) {
	for _, key := range server.Keys() {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	return keys
}

// repeatStaffEnv links the environment's group and n-1 others, all with the rule on, to a Staff Group.
func repeatStaffEnv(t *testing.T, env *newcomerRuleEnv, n int) (staffChat int64, groups []int64) {
	t.Helper()
	staffChat, owner := uniqueModuleChatID(), uniqueLinkOwnerID()
	groups = []int64{env.chat.Id}
	for len(groups) < n {
		groups = append(groups, uniqueModuleChatID())
	}
	staffCleanup(t, append([]int64{staffChat}, groups...)...)
	t.Cleanup(func() {
		db.DB.Where("chat_id IN ?", groups).Delete(&models.ChatNewcomerSettings{})
		db.DB.Where("chat_id IN ?", groups).Delete(&models.ChatSpamMark{})
	})
	if _, err := staff.CreateStaffGroup(staffChat, owner, "Staff"); err != nil {
		t.Fatal(err)
	}
	for i, id := range groups {
		if err := staff.CreateLink(&models.StaffGroupLink{
			GroupChatID: id, StaffChatID: staffChat, OwnerUserID: owner, GroupTitle: fmt.Sprintf("G%d", i),
		}); err != nil {
			t.Fatal(err)
		}
		repeatRule(t, id, newcomers.RepeatDelete)
	}
	return staffChat, groups
}

func (e *newcomerRuleEnv) postIn(chatID, userID int64) {
	msg := e.from(userID, repeatMessage)
	msg.Chat.Id = chatID
	e.deliver(msg, false)
}

func (e *newcomerRuleEnv) sentTo(chatID int64) (texts []string) {
	for _, call := range e.client.callsFor("sendMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(chatID, 10) {
			texts = append(texts, fmt.Sprint(call.Params["text"]))
		}
	}
	return texts
}

func TestRepeatMuteReadsTheMemberFirst(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDeleteMute)
	muted, left, narrow, admin, unknown, defaults := env.member(0), env.member(0), env.member(0), env.member(0), env.member(0), env.member(0)
	restricted := func(send, photos bool, until int64) string {
		return fmt.Sprintf(`{"status":"restricted","is_member":true,"can_send_messages":%t,"can_send_photos":%t,"can_react_to_messages":true,"can_edit_tag":true,"can_manage_topics":true,"until_date":%d,"user":{"id":1,"first_name":"x"}}`, send, photos, until)
	}
	for name, spammer := range map[string]struct {
		id     int64
		answer string
		mute   bool
	}{
		"an admin's permanent mute": {muted, restricted(false, false, 0), false},
		"left":                      {left, `{"status":"left","user":{"id":1,"first_name":"x"}}`, false},
		"narrower than the group":   {narrow, restricted(true, false, 0), false},
		"promoted":                  {admin, `{"status":"administrator","user":{"id":1,"first_name":"x"}}`, false},
		"unknown":                   {unknown, `{"status":"newstatus","user":{"id":1,"first_name":"x"}}`, false},
		"the group's own defaults":  {defaults, restricted(true, true, 0), true},
		"no reactions":              {env.member(0), strings.Replace(restricted(true, true, 0), `"can_react_to_messages":true`, `"can_react_to_messages":false`, 1), false},
		"no tag editing":            {env.member(0), strings.Replace(restricted(true, true, 0), `"can_edit_tag":true`, `"can_edit_tag":false`, 1), false},
		"no topics":                 {env.member(0), strings.Replace(restricted(true, true, 0), `"can_manage_topics":true`, `"can_manage_topics":false`, 1), false},
	} {
		// Their copy is counted first; what they are by the time two others post is read live.
		text := "the very same advertisement from " + name
		say := func(userID int64) {
			env.deliver(env.from(userID, func(m *gotgbot.Message) { m.Text = text }), false)
		}
		say(spammer.id)
		env.members = map[int64]string{spammer.id: spammer.answer}
		say(uniqueLinkOwnerID())
		say(uniqueLinkOwnerID())
		if got := slices.Contains(env.muted(), spammer.id); got != spammer.mute {
			t.Errorf("%s: muted = %t", name, got)
		}
	}
}

func TestRepeatStaffAlertRespectsTheMark(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDelete)
	staffChat, groups := repeatStaffEnv(t, env, 3)
	mark := spamFingerprint(moderationViewOf(&gotgbot.Message{Text: repeatText}))
	if err := spammarks.Set(context.Background(), groups[2], mark, spammarks.VerdictGood, 1); err != nil {
		t.Fatal(err)
	}
	member := uniqueLinkOwnerID()
	for _, id := range groups {
		env.postIn(id, member)
	}
	if got := env.sentTo(staffChat); len(got) != 0 {
		t.Fatalf("marked as not spam, alerts = %q", got)
	}
	mreqSwap(t, &repeatMarkRead, func(context.Context, int64, string) (string, error) { return "", errors.New("down") })
	member = uniqueLinkOwnerID()
	for _, id := range groups {
		env.postIn(id, member)
	}
	if got := env.sentTo(staffChat); len(got) != 0 {
		t.Fatalf("mark unreadable, alerts = %q", got)
	}
}

func TestRepeatWindow(t *testing.T) {
	server := repeatRedis(t)
	pass := repeatClock(t, server)
	env := newRepeatEnv(t, newcomers.RepeatDelete)

	member := uniqueLinkOwnerID()
	env.post(member)
	pass(6 * time.Minute)
	env.post(member)
	pass(5 * time.Minute) // the first copy is 11 minutes old, the list is not
	env.post(member)
	if env.deleted() != 0 {
		t.Fatalf("an old copy counted: deleted %d", env.deleted())
	}
	env.post(member)
	if env.deleted() != 3 {
		t.Fatalf("deleted = %d, want 3", env.deleted())
	}
	pass(5 * time.Minute)
	env.post(member)
	if env.deleted() != 4 {
		t.Fatalf("a copy inside the window was kept: deleted %d", env.deleted())
	}
	pass(6 * time.Minute) // 11 minutes after the trigger
	env.post(member)
	if env.deleted() != 4 {
		t.Fatalf("a copy after the window went: deleted %d", env.deleted())
	}
	pass(10*time.Minute + time.Second)
	if keys := repeatKeys(server, "xenobot:mod:rep:"); len(keys) != 0 {
		t.Fatalf("the list outlives its window: %v", keys)
	}
}

func TestRepeatStaffAlertWindow(t *testing.T) {
	server := repeatRedis(t)
	pass := repeatClock(t, server)
	env := newRepeatEnv(t, newcomers.RepeatDelete)
	staffChat, groups := repeatStaffEnv(t, env, 3)
	member := uniqueLinkOwnerID()
	round := func() {
		for _, id := range groups {
			env.postIn(id, member)
		}
	}

	env.postIn(groups[0], member)
	pass(6 * time.Minute)
	env.postIn(groups[1], member)
	pass(5 * time.Minute)
	env.postIn(groups[2], member)
	if got := env.sentTo(staffChat); len(got) != 0 {
		t.Fatalf("a group of 11 minutes ago counted: %q", got)
	}
	pass(10*time.Minute + time.Second)
	if keys := repeatKeys(server, "xenobot:mod:repx:"); len(keys) != 0 {
		t.Fatalf("the groups outlive their window: %v", keys)
	}
	round()
	pass(59 * time.Minute)
	round()
	if got := env.sentTo(staffChat); len(got) != 1 {
		t.Fatalf("within the hour: alerts = %d", len(got))
	}
	pass(2 * time.Minute)
	round()
	if got := env.sentTo(staffChat); len(got) != 2 {
		t.Fatalf("after the hour: alerts = %d", len(got))
	}
}

func TestRepeatListIsBounded(t *testing.T) {
	server := repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDelete)
	mreqSwap(t, &repeatCap, 5)
	reads := 0
	mreqSwap(t, &repeatMarkRead, func(ctx context.Context, chatID int64, fp string) (string, error) {
		reads++
		return spammarks.VerdictGood, nil
	})
	for range 12 {
		env.post(uniqueLinkOwnerID())
	}
	keys := repeatKeys(server, "xenobot:mod:rep:")
	copies := 0
	for _, key := range keys {
		if server.Type(key) != "hash" {
			continue
		}
		fields, _ := server.HKeys(key)
		for _, f := range fields {
			if strings.HasPrefix(f, "c:") {
				copies++
			}
		}
	}
	if copies != 5 {
		t.Errorf("copies kept = %d, want the newest 5", copies)
	}
	if reads != 1 {
		t.Errorf("a text marked as not spam read the mark %d times, want once", reads)
	}
}

func TestRepeatAlertAfterRemovalAndLatchGivenBack(t *testing.T) {
	server := repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDelete)
	staffChat, groups := repeatStaffEnv(t, env, 3)
	member := uniqueLinkOwnerID()
	env.postIn(groups[1], member)
	env.postIn(groups[2], member)
	env.post(uniqueLinkOwnerID())
	env.post(uniqueLinkOwnerID())
	env.post(member) // the third group and the third member at once
	removedAt, toldAt := -1, -1
	for i, call := range env.client.calls {
		if call.Method == "deleteMessages" && removedAt < 0 {
			removedAt = i
		}
		if call.Method == "sendMessage" && fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(staffChat, 10) {
			toldAt = i
		}
	}
	if removedAt < 0 || toldAt < removedAt {
		t.Fatalf("copies removed at call %d, staff told at %d", removedAt, toldAt)
	}

	env.hungChat = staffChat
	mreqSwap(t, &repeatPostTimeout, 300*time.Millisecond)
	other := uniqueLinkOwnerID()
	for _, id := range groups {
		env.postIn(id, other)
	}
	for _, key := range repeatKeys(server, "xenobot:mod:repalert:") {
		if strings.Contains(key, strconv.FormatInt(other, 10)) {
			t.Fatalf("nobody was told and the latch stayed: %s", key)
		}
	}
}

func TestRepeatRightsApprovalAndWhy(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDeleteMute)

	// Approved between their copy and the trigger.
	approved := env.member(0)
	env.post(approved)
	if err := approvals.AddApprovedUser(env.chat.Id, approved, 1, "test"); err != nil {
		t.Fatal(err)
	}
	member := uniqueLinkOwnerID()
	env.post(member)
	env.post(uniqueLinkOwnerID())
	if env.deleted() != 2 || slices.Contains(env.muted(), approved) || len(env.recordOf(approved)) != 0 {
		t.Fatalf("approved meanwhile: deleted %d, muted %v", env.deleted(), env.muted())
	}
	why, err := whyRead(context.Background(), member)
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := whyRender(i18n.MustNewTranslator("en"), why); !strings.Contains(text, "repeated messages") {
		t.Errorf("/why = %q", text)
	}

	for name, set := range map[string]func(*newcomerRuleEnv){
		"no delete right":   func(e *newcomerRuleEnv) { e.canDelete = false },
		"no restrict right": func(e *newcomerRuleEnv) { e.noRestrict = true },
	} {
		env := newRepeatEnv(t, newcomers.RepeatDeleteMute)
		set(env)
		member := uniqueLinkOwnerID()
		for range 3 {
			env.post(member)
		}
		records := env.records()
		if len(records) != 1 {
			t.Fatalf("%s: records = %+v", name, records)
		}
		r := records[0]
		if name == "no delete right" {
			if env.deleted() != 0 || r.Action != modrecords.ActionMute || r.Reason != "" || len(env.notices()) != 0 {
				t.Errorf("%s: deleted %d, record %q %q, notices %d", name, env.deleted(), r.Action, r.Reason, len(env.notices()))
			}
		} else if env.deleted() != 3 || len(env.muted()) != 0 || r.Action != modrecords.ActionDelete {
			t.Errorf("%s: deleted %d, muted %v, record %q", name, env.deleted(), env.muted(), r.Action)
		}
	}
}

// One message may have a repeat record and an AI record, never none and never two of one source,
// whichever removes it first and however many AI checks judge it.
func TestRepeatAndAIRecords(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDelete)
	for _, order := range []string{"repeat first", "AI first", "AI during the repeat removal"} {
		others := []int64{uniqueLinkOwnerID(), uniqueLinkOwnerID(), uniqueLinkOwnerID()}
		text := "yet another advertisement, by three, " + order
		say := func(m *gotgbot.Message) { m.Text = text }
		env.deliver(env.from(others[0], say), false)
		env.deliver(env.from(others[1], say), false)
		msg := env.from(others[2], say)
		task := aispamTask{
			bot: env.bot, chat: env.chat, chatID: env.chat.Id, messageID: msg.MessageId, itemKey: raidAIItemKey(&msg),
			userID: others[2], user: *msg.From, repeatOn: true, text: text, view: moderationViewOf(&msg),
		}
		// The text check and the picture check of one captioned picture.
		picture := task
		picture.pictureID = "pic"
		judge := func(gone bool) {
			for i, judged := range []aispamTask{task, picture} {
				if gone || i > 0 {
					env.client.errors["deleteMessage"] = errors.New("Bad Request: message to delete not found")
				}
				aispamReportRemoval(context.Background(), judged, aispamRemove(judged))
				delete(env.client.errors, "deleteMessage")
			}
		}
		ctx := ext.NewContext(env.bot, &gotgbot.Update{UpdateId: 1, Message: &msg}, nil)
		hold := newModerationHold()
		setUpdateModerationHold(ctx, hold)
		switch order {
		case "AI first":
			judge(false)
			_ = moduleStruct{}.repeatWatcher(env.bot, ctx)
		case "AI during the repeat removal":
			env.onDelete = func() { judge(true) }
			_ = moduleStruct{}.repeatWatcher(env.bot, ctx)
			env.onDelete = nil
		default:
			_ = moduleStruct{}.repeatWatcher(env.bot, ctx)
			judge(true)
		}
		hold.Drop()
		sources := map[string]int{}
		for _, r := range env.records() {
			if r.TargetID == others[2] {
				sources[r.Source]++
			}
		}
		wantRepeat := 1
		if order == "AI first" {
			wantRepeat = 0
		}
		if sources[modrecords.SourceAISpam] != 1 || sources[modrecords.SourceRepeat] != wantRepeat {
			t.Errorf("%s: records = %v", order, sources)
		}
		var evidence, ai int64
		db.DB.Model(&models.ChatModEvidence{}).Where("chat_id = ?", env.chat.Id).Count(&evidence)
		db.DB.Model(&models.ChatModRecord{}).Where("chat_id = ? AND source = ?", env.chat.Id, modrecords.SourceAISpam).Count(&ai)
		if evidence != ai {
			t.Errorf("%s: evidence rows = %d, AI records %d", order, evidence, ai)
		}
	}
}

const repeatLinkAd = "Cheap watches at https://shop.example, write to me today"

func repeatAd(m *gotgbot.Message) { m.Text = repeatLinkAd }

// deletions counts how often Telegram was asked to delete the message.
func (e *newcomerRuleEnv) deletions(msgID int64) (n int) {
	for _, call := range e.client.callsFor("deleteMessage") {
		if fmt.Sprint(call.Params["message_id"]) == strconv.FormatInt(msgID, 10) {
			n++
		}
	}
	for _, call := range e.client.callsFor("deleteMessages") {
		if slices.Contains(call.Params["message_ids"].([]int64), msgID) {
			n++
		}
	}
	return n
}

// sources lists a member's records as "source action".
func (e *newcomerRuleEnv) sources(userID int64) (out []string) {
	for _, r := range e.records() {
		if r.TargetID == userID {
			out = append(out, r.Source+" "+r.Action)
		}
	}
	slices.Sort(out)
	return out
}

// A message the newcomer rule removes still counts for the repeat rule, and is not deleted,
// recorded or announced a second time for itself.
func TestRepeatCountsWhatTheNewcomerRuleRemoves(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDeleteMute)
	if err := lang.ChangeGroupLanguage(env.chat.Id, "en"); err != nil {
		t.Fatal(err)
	}
	first, second, third, trusted := env.member(0), env.member(0), env.member(0), uniqueLinkOwnerID()
	var ids []int64
	for _, userID := range []int64{first, trusted, second, third} {
		msg := env.from(userID, repeatAd)
		env.deliver(msg, false)
		ids = append(ids, msg.MessageId)
	}
	for i, id := range ids {
		if n := env.deletions(id); n != 1 {
			t.Errorf("copy %d was deleted %d times, want once", i, n)
		}
	}
	want := []int64{first, second, third}
	slices.Sort(want)
	if got := env.muted(); !slices.Equal(got, want) {
		t.Errorf("muted = %v, want the three new accounts %v", got, want)
	}
	both := []string{
		modrecords.SourceNewcomer + " " + modrecords.ActionDelete,
		modrecords.SourceRepeat + " " + modrecords.ActionMute,
	}
	for _, userID := range want {
		if got := env.sources(userID); !slices.Equal(got, both) {
			t.Errorf("records of a new account = %v, want %v", got, both)
		}
	}
	if got := env.sources(trusted); !slices.Equal(got, []string{modrecords.SourceRepeat + " " + modrecords.ActionDelete}) {
		t.Errorf("records of the trusted account = %v", got)
	}
	// Each new account's repeat record says nothing was removed by it.
	for _, r := range env.records() {
		if r.Source == modrecords.SourceRepeat && r.TargetID != trusted && r.Reason != "" {
			t.Errorf("repeat record reports a removal: %q", r.Reason)
		}
	}
	var many, one int
	for _, text := range env.notices() {
		if strings.Contains(text, "several accounts") {
			many++
		}
		if strings.Contains(text, "again and again") {
			one++
		}
	}
	if many != 1 || one != 0 {
		t.Errorf("notices = %q", env.notices())
	}
}

// One new account's advertisement in three linked groups reaches the staff although the newcomer
// rule removes it in each.
func TestRepeatStaffAlertForNewcomerRemovals(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDelete)
	staffChat, groups := repeatStaffEnv(t, env, 3)
	member := uniqueLinkOwnerID()
	t.Cleanup(func() { db.DB.Where("chat_id IN ?", groups).Delete(&models.ChatNewcomer{}) })
	for _, id := range groups {
		if _, err := newcomers.Set(context.Background(), id, 1, func(s *newcomers.Settings) { s.NoLinks = true }); err != nil {
			t.Fatal(err)
		}
		if err := newcomers.Joined(context.Background(), id, member, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range groups {
		msg := env.from(member, repeatAd)
		msg.Chat.Id = id
		env.deliver(msg, false)
		if n := env.deletions(msg.MessageId); n != 1 {
			t.Fatalf("the copy in %d was deleted %d times", id, n)
		}
	}
	if alerts := env.sentTo(staffChat); len(alerts) != 1 {
		t.Fatalf("alerts = %q", alerts)
	}
}

// A member none of whose copies the rule removed keeps the mark, so a later removal is recorded.
func TestRepeatKeepsTheRecordMarkUntilSomethingIsRemoved(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDelete)
	taken, other, third := uniqueLinkOwnerID(), uniqueLinkOwnerID(), uniqueLinkOwnerID()
	first := env.from(taken, repeatMessage)
	// Another rule reported this one already.
	if !modReportClaim(env.chat.Id, raidAIItemKey(&first), modClaimAI) {
		t.Fatal("the claim was taken")
	}
	env.deliver(first, false)
	env.post(other)
	env.post(third)
	if got := env.recordOf(taken); len(got) != 0 {
		t.Fatalf("records = %v, nothing was removed by this rule", got)
	}
	env.post(taken)
	if got := env.recordOf(taken); !slices.Equal(got, []string{"delete 1"}) {
		t.Fatalf("records after a later removal = %v", got)
	}
}
