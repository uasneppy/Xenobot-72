//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reactions"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// quietClock fixes the clock of the quiet time and returns it.
func quietClock(t *testing.T) time.Time {
	t.Helper()
	now := time.Date(2026, 12, 23, 14, 30, 0, 0, time.UTC)
	chatSwap(t, &chatQuietNow, func() time.Time { return now })
	return now
}

// quietOnText is the answer that names the end.
func quietOnText(chatID int64, end time.Time) string {
	return chatCannedTextWith(chatID, "quiet_on", i18n.TranslationParams{
		"time": formatChatTime(end, chatClock(context.Background(), chatID), "02.01.2006 15:04"),
	})
}

// TestQuietCommand: /quiet of a live administrator stores the end of the quiet time and names it in the group's
// zone; everything else says why nothing changed.
func TestQuietCommand(t *testing.T) {
	env := newChatEnv(t)
	LoadPresence(env.dispatcher)
	now := quietClock(t)
	admin := rebootAdmin(env)
	run := func(from *gotgbot.User, text string) string {
		t.Helper()
		before := len(env.sends())
		env.deliver(env.commandMessage(from, text, nil))
		sends := env.sends()
		if len(sends) != before+1 {
			t.Fatalf("%q sent %d messages, want 1", text, len(sends)-before)
		}
		return sends[before]
	}
	if text := quietOnText(env.chatID, now.Add(time.Hour)); !strings.Contains(text, "23.12.2026 17:30 (UTC+2)") {
		t.Fatalf("the answer does not name the end in the group's zone: %q", text)
	}
	for args, span := range map[string]time.Duration{
		"": 12 * time.Hour, " 1m": time.Minute, " 6h": 6 * time.Hour, " 6H": 6 * time.Hour, " 7d": 7 * 24 * time.Hour, " 1w": 7 * 24 * time.Hour,
	} {
		if got, want := run(admin, "/quiet"+args), quietOnText(env.chatID, now.Add(span)); got != want {
			t.Errorf("/quiet%s = %q, want %q", args, got, want)
		}
		if end, err := chatQuietEnd(context.Background(), env.chatID); err != nil || !end.Equal(now.Add(span)) || !chatIsQuiet(env.chatID) {
			t.Errorf("/quiet%s stored %v, %v", args, end, err)
		}
	}
	stored := now.Add(6 * time.Hour)
	run(admin, "/quiet 6h")
	unchanged := func(what string) {
		t.Helper()
		if end, _ := chatQuietEnd(context.Background(), env.chatID); !end.Equal(stored) {
			t.Errorf("%s changed the end to %v", what, end)
		}
	}
	for _, args := range []string{" 0h", " 8d", " 30", " soon", " 1h now", " 99999999999999999999h"} {
		if got := run(admin, "/quiet"+args); got != chatCanned(t, "quiet_usage") {
			t.Errorf("/quiet%s = %q, want the usage", args, got)
		}
		unchanged("/quiet" + args)
	}

	// The key expires by itself, a few days after the end.
	if ttl := env.mr.TTL(chatQuietKey(env.chatID)); ttl <= 6*time.Hour || ttl > 6*time.Hour+4*24*time.Hour {
		t.Errorf("TTL = %v", ttl)
	}

	member := env.member("Mo")
	env.fake.setStatus(member.Id, gotgbot.ChatMemberStatusMember)
	if got := run(member, "/quiet off"); got != chatCanned(t, "chat_status_user_admin_cmd_error") {
		t.Errorf("a member's /quiet = %q", got)
	}
	unchanged("a member's /quiet off")

	for range 2 { // the second one finds nothing to end
		if got := run(admin, "/quiet off"); got != chatCanned(t, "quiet_off") || chatIsQuiet(env.chatID) {
			t.Errorf("/quiet off = %q, still quiet %v", got, chatIsQuiet(env.chatID))
		}
	}

	chatSwap(t, &chatRedisClient, func() *redis.Client { return nil })
	for _, args := range []string{"", " off"} {
		if got := run(admin, "/quiet"+args); got != chatCanned(t, "quiet_failed") {
			t.Errorf("without Redis /quiet%s = %q", args, got)
		}
	}
	if chatIsQuiet(env.chatID) {
		t.Error("a group without Redis is quiet though nobody can have asked")
	}
}

// TestQuietAnonymousAdmin: an anonymous admin proves who they are first.
func TestQuietAnonymousAdmin(t *testing.T) {
	env := newChatEnv(t)
	LoadPresence(env.dispatcher)
	LoadBotUpdates(env.dispatcher)
	t.Cleanup(func() { cache.InvalidateAdminCache(env.chatID) })
	admin := rebootAdmin(env)
	env.fake.listAdmins(admin.Id)
	cmd := env.commandMessage(&gotgbot.User{Id: 1087968824, IsBot: true, FirstName: "Group", Username: "GroupAnonymousBot"}, "/quiet 2h", nil)
	cmd.SenderChat = &gotgbot.Chat{Id: env.chatID, Type: "supergroup", Title: "Facility 7"}
	env.deliver(cmd)
	data := ""
	for _, call := range env.client.callsFor("sendMessage") {
		for _, row := range staffKeyboardOf(call.Params["reply_markup"]) {
			for _, button := range row {
				if _, ok := decodeCallbackData(button.CallbackData, "anon_admin"); ok {
					data = button.CallbackData
				}
			}
		}
	}
	if data == "" || chatIsQuiet(env.chatID) {
		t.Fatalf("before the proof: prompt %q, quiet %v", data, chatIsQuiet(env.chatID))
	}
	env.nextUpdate++
	if err := env.dispatcher.ProcessUpdate(env.bot, &gotgbot.Update{UpdateId: env.nextUpdate, CallbackQuery: &gotgbot.CallbackQuery{
		Id: "quiet-anon", From: *admin, Data: data, ChatInstance: "quiet-anon",
		Message: gotgbot.Message{MessageId: 9001, Date: 1, Chat: gotgbot.Chat{Id: env.chatID, Type: "supergroup"}},
	}}, nil); err != nil {
		t.Fatalf("ProcessUpdate: %v", err)
	}
	if !chatIsQuiet(env.chatID) {
		t.Error("the proof did not start the quiet time")
	}
}

// TestQuietPhrase: an administrator's addressed "be quiet" does what /quiet does with no model; anybody else's is
// ordinary talk.
func TestQuietPhrase(t *testing.T) {
	const admin, member, unknown = gotgbot.ChatMemberStatusAdministrator, gotgbot.ChatMemberStatusMember, "unknown"
	for _, tc := range []struct {
		name, status, text string
		off                bool // conversations are off
		answer             func(chatID int64, now time.Time) string
		quiet, asksModel   bool
	}{
		{name: "an admin", status: admin, text: "помовч, будь ласка", quiet: true,
			answer: func(id int64, now time.Time) string { return quietOnText(id, now.Add(12*time.Hour)) }},
		{name: "the owner, with a time", status: gotgbot.ChatMemberStatusCreator, text: "be quiet for 2 hours", quiet: true,
			answer: func(id int64, now time.Time) string { return quietOnText(id, now.Add(2*time.Hour)) }},
		{name: "an admin where conversations are off", status: admin, text: "помовч", off: true, quiet: true,
			answer: func(id int64, now time.Time) string { return quietOnText(id, now.Add(12*time.Hour)) }},
		{name: "until the morning of the group's zone", status: admin, text: "помовч до ранку", quiet: true,
			answer: func(id int64, _ time.Time) string {
				return quietOnText(id, time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC))
			}},
		{name: "a time out of bounds", status: admin, text: "помовч 3 тижні",
			answer: func(id int64, _ time.Time) string { return chatCannedText(id, "quiet_usage") }},
		{name: "a member", status: member, text: "помовч", asksModel: true,
			answer: func(int64, time.Time) string { return "Ні." }},
		{name: "rights that cannot be checked", status: unknown, text: "помовч",
			answer: func(id int64, _ time.Time) string { return chatCannedText(id, "lockdown_check_failed") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newChatEnv(t)
			now := quietClock(t)
			if tc.off {
				if err := chatconv.SetEnabled(context.Background(), env.chatID, false, 1); err != nil {
					t.Fatal(err)
				}
			}
			kate := env.member("Kate")
			env.fake.setStatus(kate.Id, tc.status)
			if tc.status == unknown {
				chatSwap(t, &chatLiveMemberRole, func(context.Context, *gotgbot.Bot, int64, int64) (chatMemberRole, error) {
					return chatRoleNone, errors.New("timeout")
				})
			}
			env.provider.script(chatAnswerText("Ні."))
			env.deliver(env.mention(kate, tc.text))
			if got, want := env.sends(), tc.answer(env.chatID, now); !slices.Equal(got, []string{want}) {
				t.Errorf("answers = %q, want %q", got, want)
			}
			if chatIsQuiet(env.chatID) != tc.quiet {
				t.Errorf("quiet = %v, want %v", chatIsQuiet(env.chatID), tc.quiet)
			}
			if asked := len(env.provider.calls()) > 0; asked != tc.asksModel {
				t.Errorf("the model was asked = %v, want %v", asked, tc.asksModel)
			}
			if lines := len(rebootLines(env, 0)); (lines > 0) == tc.off {
				t.Errorf("transcript lines = %d with conversations off = %v", lines, tc.off)
			}
		})
	}
}

// TestPhraseDropsTheOpeningLine: what a person wrote just before the fixed words is not answered after them: nothing
// follows a promise to be quiet, and a bare call of the bot before "remember ..." asks nothing.
func TestPhraseDropsTheOpeningLine(t *testing.T) {
	for _, tc := range []struct {
		name, opening, text string
		admin               bool
		calls               int
	}{
		{"a call, then quiet", "", "помовч", true, 0},
		{"a line, then quiet", "слухай", "помовч", true, 0},
		{"a line, then a quiet time out of bounds", "слухай", "помовч 3 тижні", true, 1},
		{"a call, then a fact", "", "запам'ятай, що я веган", false, 0},
		{"a line, then a fact", "привіт", "запам'ятай, що я веган", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newChatIntakeEnv(t, 100*time.Millisecond, time.Second)
			quietClock(t)
			if err := chatconv.SetMemoriesEnabled(context.Background(), env.chatID, true, 1); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = membermem.DeleteChat(context.Background(), env.chatID) })
			kate := env.member("Kate")
			if tc.admin {
				kate = rebootAdmin(env)
			}
			env.post(env.mention(kate, tc.opening))
			env.post(env.message(kate, tc.text))
			chatJobs.wait()
			if calls := env.provider.calls(); len(calls) != tc.calls {
				t.Errorf("provider calls = %d, want %d", len(calls), tc.calls)
			}
			if sends := env.sends(); len(sends) != 1+tc.calls {
				t.Errorf("answers = %q, want %d", sends, 1+tc.calls)
			}
		})
	}
}

// TestQuietPhraseInFollowOnTalk: while follow-on talk is open in a topic, an administrator's bare "be quiet" there is
// for the bot. "Remember" still needs an address.
func TestQuietPhraseInFollowOnTalk(t *testing.T) {
	const floor = "Stable."
	for _, tc := range []struct {
		name        string
		text        string
		member      bool  // the speaker is no administrator
		thread      int64 // where it is said; the talk is open in topic 0
		toSomebody  bool
		underPost   bool // a comment under a linked channel's post
		talkSetting bool // the admins switched follow-on talk off meanwhile
		quiet       bool
	}{
		{name: "an admin", text: "помовч", quiet: true},
		{name: "an admin with a time", text: "be quiet for two hours", quiet: true},
		{name: "a member", text: "помовч", member: true},
		{name: "in another topic", text: "помовч", thread: 7},
		{name: "to somebody else", text: "помовч", toSomebody: true},
		{name: "under a channel's post", text: "помовч", underPost: true, quiet: true},
		{name: "to somebody by name", text: "помовч, Денисе"},
		{name: "follow-on talk switched off", text: "помовч", talkSetting: true},
		{name: "remember", text: "запам'ятай, що я веган"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newChatFlowEnv(t)
			if err := chatconv.SetMemoriesEnabled(context.Background(), env.chatID, true, 1); err != nil {
				t.Fatal(err)
			}
			speaker := rebootAdmin(env)
			if tc.member {
				speaker = env.member("Mo")
				env.fake.setStatus(speaker.Id, gotgbot.ChatMemberStatusMember)
			}
			env.provider.script(chatAnswerText(floor), chatAnswerText("Ні."))
			env.deliver(env.mention(env.member("Alice"), "what is the reactor temp?"))
			if got := env.sends(); !slices.Equal(got, []string{floor}) {
				t.Fatalf("answers = %q", got)
			}
			if tc.talkSetting {
				if err := presence.SetActiveFloor(context.Background(), env.chatID, false, 1); err != nil {
					t.Fatal(err)
				}
			}
			msg := env.message(speaker, tc.text)
			if tc.thread > 0 {
				msg.IsTopicMessage, msg.MessageThreadId = true, tc.thread
			}
			if tc.toSomebody {
				msg.ReplyToMessage = &gotgbot.Message{MessageId: 5, Chat: msg.Chat, Text: "bla bla", From: env.member("Bob")}
			}
			if tc.underPost {
				msg.ReplyToMessage = &gotgbot.Message{
					MessageId: 5, Chat: msg.Chat, Text: "news", From: &gotgbot.User{Id: 777000, FirstName: "Telegram"},
					SenderChat: &gotgbot.Chat{Id: -1007, Type: "channel", Title: "News"}, IsAutomaticForward: true,
				}
			}
			asked := len(env.provider.calls())
			env.deliver(msg)
			if got := chatIsQuiet(env.chatID); got != tc.quiet {
				t.Errorf("quiet = %v, want %v; answers %q", got, tc.quiet, env.sends())
			}
			if tc.quiet && len(env.provider.calls()) != asked {
				t.Error("a model was asked")
			}
			if got := chatMemoryNotes(t, env.chatID, speaker.Id); len(got) != 0 {
				t.Errorf("notes = %q, want none", got)
			}
		})
	}
	t.Run("rights that cannot be checked", func(t *testing.T) {
		// Nobody spoke to the bot, so it neither answers nor lets a model promise something.
		env := newChatFlowEnv(t)
		env.provider.script(chatAnswerText(floor), chatAnswerText("Ні."))
		env.deliver(env.mention(env.member("Alice"), "what is the reactor temp?"))
		chatSwap(t, &chatLiveMemberRole, func(context.Context, *gotgbot.Bot, int64, int64) (chatMemberRole, error) {
			return chatRoleNone, errors.New("timeout")
		})
		env.deliver(env.message(rebootAdmin(env), "помовч"))
		if got := env.sends(); !slices.Equal(got, []string{floor}) || len(env.provider.calls()) != 1 || chatIsQuiet(env.chatID) {
			t.Errorf("answers = %q, %d model calls, quiet = %v", got, len(env.provider.calls()), chatIsQuiet(env.chatID))
		}
	})
	t.Run("before any talk", func(t *testing.T) {
		env := newChatFlowEnv(t)
		env.deliver(env.message(rebootAdmin(env), "помовч"))
		if chatIsQuiet(env.chatID) || len(env.sends()) != 0 {
			t.Errorf("quiet = %v, answers = %q", chatIsQuiet(env.chatID), env.sends())
		}
	})
}

// TestChatNextMorning: "until morning" and "until tomorrow" end at the next 08:00 of the group's zone.
func TestChatNextMorning(t *testing.T) {
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	at := func(month time.Month, day, hour, minute, second int) time.Time {
		return time.Date(2026, month, day, hour, minute, second, 0, kyiv)
	}
	for _, tc := range []struct{ now, want time.Time }{
		{at(12, 23, 22, 0, 0), at(12, 24, 8, 0, 0)},
		{at(12, 24, 2, 0, 0), at(12, 24, 8, 0, 0)},
		{at(12, 24, 8, 0, 0), at(12, 25, 8, 0, 0)},
		{at(12, 31, 23, 0, 0), time.Date(2027, 1, 1, 8, 0, 0, 0, kyiv)},
		{at(3, 28, 23, 0, 0), at(3, 29, 8, 0, 0)}, // the clocks go forward that night
		// Less than the shortest quiet time away is the next one.
		{at(12, 24, 7, 59, 30), at(12, 25, 8, 0, 0)},
	} {
		if got := chatNextMorning(tc.now.UTC(), kyiv); !got.Equal(tc.want) {
			t.Errorf("chatNextMorning(%v) = %v, want %v", tc.now, got.In(kyiv), tc.want)
		}
	}
}

// TestQuietPhraseUnderAGreeting: the line that was out of place is often one that opens no conversation, and an
// administrator answers it with "be quiet".
func TestQuietPhraseUnderAGreeting(t *testing.T) {
	env := newBirthdayGreetingEnv(t)
	env.celebrant(12, 2)
	runShowsUpBirthdayCycle(chatContext(), env.bot)
	chatJobs.wait()
	if got := len(env.sends()); got != 1 {
		t.Fatalf("greetings = %d", got)
	}
	for _, tc := range []struct {
		replyTo int64
		quiet   bool
	}{{9000, false}, {9001, true}} { // 9000 is not a line of the companion
		msg := env.message(rebootAdmin(env.chatEnv), "помовч")
		msg.ReplyToMessage = &gotgbot.Message{MessageId: tc.replyTo, Chat: msg.Chat, Text: "Notice.", From: &gotgbot.User{Id: env.bot.Id, IsBot: true}}
		env.deliver(msg)
		if got := chatIsQuiet(env.chatID); got != tc.quiet {
			t.Errorf("a reply to %d: quiet = %v, want %v", tc.replyTo, got, tc.quiet)
		}
	}
}

// quietLanes is everything the companion starts by itself: each runs its lane once, after asking for quiet the way
// the case wants, and returns how many times the bot acted. A lane that asks a model also gets the quiet that begins
// while the model thinks.
func quietLanes(t *testing.T) map[string]func(t *testing.T, quiet func(chatID int64), during bool) int {
	t.Helper()
	// step answers for the model; with during the quiet begins before the answer does.
	step := func(quiet func(int64), chatID int64, during bool, text string) func(context.Context, chatRequest) (chatAnswer, error) {
		return func(context.Context, chatRequest) (chatAnswer, error) {
			if during {
				quiet(chatID)
			}
			return chatAnswer{Text: text}, nil
		}
	}
	before := func(quiet func(int64), chatID int64, during bool) {
		if !during {
			quiet(chatID)
		}
	}
	return map[string]func(*testing.T, func(int64), bool) int{
		"static reaction": func(t *testing.T, quiet func(int64), during bool) int {
			env := newChatReactEnv(t)
			LoadReactions(env.dispatcher)
			env.presSettings.AIReactMode = presence.AIReactModeOff
			chatSwap(t, &reactionWrites.Rules, func(context.Context, int64) ([]reactions.Rule, error) {
				return []reactions.Rule{{ID: 1, Keyword: "alpha", Emoji: "👍", ChancePct: 100}}, nil
			})
			quiet(env.chatID)
			env.deliver(env.message(env.member("Alice"), "alpha"))
			return len(env.callsFor("setMessageReaction"))
		},
		"cat sticker": func(t *testing.T, quiet func(int64), during bool) int {
			env := newChatReactEnv(t)
			LoadReactions(env.dispatcher)
			env.presSettings.AIReactMode, env.presSettings.CatStickerEnabled = presence.AIReactModeOff, true
			chatSwap(t, &reactionWrites.Rules, func(context.Context, int64) ([]reactions.Rule, error) { return nil, nil })
			chatSwap(t, &catStickerRoll, func() bool { return true })
			quiet(env.chatID)
			msg := env.message(env.member("Alice"), "")
			msg.Sticker = &gotgbot.Sticker{FileId: "stk-1", FileUniqueId: "u-stk-1", Emoji: "🐱"}
			env.deliver(msg)
			return len(env.callsFor("setMessageReaction"))
		},
		"AI reaction": func(t *testing.T, quiet func(int64), during bool) int {
			env := newChatReactEnv(t)
			before(quiet, env.chatID, during)
			env.provider.script(step(quiet, env.chatID, during, `{"emoji":"🔥"}`))
			env.deliver(env.message(env.member("Alice"), "we fixed the lift today"))
			return len(env.callsFor("setMessageReaction"))
		},
		"consensus": func(t *testing.T, quiet func(int64), during bool) int {
			env := newPresenceReactionEnv(t, uniqueModuleChatID())
			chatSwap(t, &presenceSettingsGet, func(context.Context, int64) (presence.Settings, error) {
				return presence.Settings{ConsensusEnabled: true, ConsensusThreshold: 3}, nil
			})
			quiet(env.chatID)
			for _, id := range []int64{11, 12, 13} {
				env.dispatchReaction(&gotgbot.MessageReactionUpdated{
					Chat: gotgbot.Chat{Id: env.chatID, Type: "supergroup"}, MessageId: 5,
					User: &gotgbot.User{Id: id, FirstName: "Member"}, NewReaction: emojiReactions("🔥"),
				})
			}
			return len(env.callsFor("setMessageReaction"))
		},
		"chime-in": func(t *testing.T, quiet func(int64), during bool) int {
			env := newChimeEnv(t, presence.ChimeModeSometimes)
			before(quiet, env.chatID, during)
			env.provider.script(step(quiet, env.chatID, during, chimeSayGood))
			env.deliver(env.message(env.member("Alice"), chimeEligibleText))
			return len(env.sends())
		},
		"follow-on talk": func(t *testing.T, quiet func(int64), during bool) int {
			env := newChatFlowEnv(t)
			alice := env.member("Alice")
			env.provider.script(chatAnswerText("Stable."), step(quiet, env.chatID, during, "Rising."))
			env.deliver(env.mention(alice, "what is the reactor temp?"))
			answered := len(env.sends())
			env.mr.FastForward(time.Second)
			before(quiet, env.chatID, during)
			env.deliver(env.message(alice, "and the pressure?"))
			return len(env.sends()) - answered
		},
		"morning line": func(t *testing.T, quiet func(int64), during bool) int {
			env := newShowsUpRitualEnv(t)
			env.heard()
			before(quiet, env.chatID, during)
			env.provider.script(step(quiet, env.chatID, during, "Good morning. The line is running."))
			env.cycle()
			return len(env.lines())
		},
		"digest": func(t *testing.T, quiet func(int64), during bool) int {
			env := newShowsUpRitualEnv(t)
			ctx := context.Background()
			loc, _ := time.LoadLocation("Europe/Kyiv")
			env.at(time.Date(2026, time.December, 6, 20, showsUpRitualOffset(env.chatID)+1, 0, 0, loc))
			for name, err := range map[string]error{
				"morning": presence.SetRitualMorning(ctx, env.chatID, false, 1),
				"digest":  presence.SetWeeklyDigest(ctx, env.chatID, true, 1),
				"weekday": presence.SetDigestWeekday(ctx, env.chatID, int(time.Sunday), 1),
				"hour":    presence.SetDigestHour(ctx, env.chatID, 20, 1),
				"log":     chatconv.SetLogEnabled(ctx, env.chatID, true, 1),
			} {
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
			}
			for i := range int64(showsUpDigestMinMessages) {
				if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{
					MessageID: 500 + i, UserID: 999400 + i, Name: "Member", Text: fmt.Sprintf("Routine deck inspection %d", i),
					At: env.clock().Add(-time.Hour).Unix(),
				}); err != nil {
					t.Fatal(err)
				}
			}
			before(quiet, env.chatID, during)
			env.provider.script(step(quiet, env.chatID, during, "Weekly Facility Digest:\n- Decks inspected."))
			env.cycle()
			return len(env.lines())
		},
		"birthday": func(t *testing.T, quiet func(int64), during bool) int {
			env := newBirthdayGreetingEnv(t)
			env.celebrant(12, 2)
			quiet(env.chatID)
			runShowsUpBirthdayCycle(chatContext(), env.bot)
			chatJobs.wait()
			return len(env.sends())
		},
		"milestone": func(t *testing.T, quiet func(int64), during bool) int {
			env := newCommunityEnv(t)
			env.milestonesOn(true)
			env.setCount(60)
			env.join(env.newJoiner())
			env.mr.FastForward(communityMilestoneThrottle + time.Second)
			env.setCount(100)
			quiet(env.chatID)
			env.join(env.newJoiner())
			return len(env.milestoneLines(100))
		},
		"welcome-back": func(t *testing.T, quiet func(int64), during bool) int {
			env := newCommunityEnv(t)
			env.welcomeBackOn(true)
			alice := env.regular("Alice", communityWelcomeBackMinDays+1, communityWelcomeBackGap+24*time.Hour)
			quiet(env.chatID)
			env.say(alice)
			if row, found := env.activity(alice); !found || row.LastSeenUnix != env.clock().Unix() {
				t.Errorf("the member's day was not noted: %+v", row)
			}
			return len(env.welcomeBacks(alice))
		},
		"follow-up": func(t *testing.T, quiet func(int64), during bool) int {
			env := newFollowupEnv(t)
			followupSeed(t, env, env.member("Alice").Id, 777, "2026-11-30")
			before(quiet, env.chatID, during)
			env.script(step(quiet, env.chatID, during, "How did it go?"))
			env.cycle()
			if sent := len(env.sends()); sent > 0 {
				return sent
			}
			env.wantPending("quiet", 0, env.clock().Add(followupRetryWait))
			if env.gapKeyExists() {
				t.Error("the gap was not given back")
			}
			return 0
		},
	}
}

// TestQuietSilencesTheCompanion: with quiet on, or an answer that cannot be read, nothing the companion starts by
// itself happens; a quiet time that has ended, or none, changes nothing.
func TestQuietSilencesTheCompanion(t *testing.T) {
	set := func(t *testing.T, chatID int64, end time.Duration) {
		t.Helper()
		if err := chatQuietSet(context.Background(), chatID, time.Now().Add(end)); err != nil {
			t.Fatal(err)
		}
	}
	model := []string{"AI reaction", "chime-in", "follow-on talk", "morning line", "digest", "follow-up"}
	for name, run := range quietLanes(t) {
		for _, state := range []struct {
			name   string
			quiet  func(t *testing.T, chatID int64)
			during bool
			acts   int
		}{
			{"none", func(*testing.T, int64) {}, false, 1},
			{"ended", func(t *testing.T, id int64) { set(t, id, -time.Minute) }, false, 1},
			{"on", func(t *testing.T, id int64) { set(t, id, time.Hour) }, false, 0},
			{"unreadable", func(t *testing.T, id int64) {
				if err := chatRedisClient().Set(context.Background(), chatQuietKey(id), "?", time.Hour).Err(); err != nil {
					t.Fatal(err)
				}
			}, false, 0},
			{"begins while the model thinks", func(t *testing.T, id int64) { set(t, id, time.Hour) }, true, 0},
		} {
			if state.during && !slices.Contains(model, name) {
				continue
			}
			t.Run(name+"/"+state.name, func(t *testing.T) {
				if got := run(t, func(id int64) { state.quiet(t, id) }, state.during); got != state.acts {
					t.Errorf("the bot acted %d times, want %d", got, state.acts)
				}
			})
		}
	}
}

// TestQuietStickerOfItsOwn: the sticker after a chime-in is a second thing the bot starts, so it asks again.
func TestQuietStickerOfItsOwn(t *testing.T) {
	env := newShowsUpBanterEnv(t)
	env.add(showsUpBanterSticker, "u-hype")
	send := func() bool {
		return showsUpBanterSendChimeMedia(context.Background(), env.rc, env.bot, env.chatID, 0, 7, 5, env.items(), "hype")
	}
	if err := chatQuietSet(context.Background(), env.chatID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if send() {
		t.Error("a sticker of its own while quiet")
	}
	if err := chatQuietSet(context.Background(), env.chatID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !send() {
		t.Error("no sticker after the quiet time")
	}
}

// TestQuietLeavesWhatPeopleAskFor: a question to the bot and a reaction command still work.
func TestQuietLeavesWhatPeopleAskFor(t *testing.T) {
	quiet := func(t *testing.T, chatID int64) {
		t.Helper()
		if err := chatQuietSet(context.Background(), chatID, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("a question", func(t *testing.T) {
		env := newChatEnv(t)
		quiet(t, env.chatID)
		env.provider.script(chatAnswerText("Nominal."))
		env.deliver(env.mention(env.member("Alice"), "status?"))
		if got := env.sends(); !slices.Equal(got, []string{"Nominal."}) {
			t.Errorf("sends = %q", got)
		}
	})
	t.Run("the translate reaction", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		quiet(t, env.chatID)
		showsUpTranslateSeed(t, env, 700, "The lift is out of order today")
		env.provider.script(chatAnswerText("Ліфт сьогодні не працює"))
		showsUpTranslateReact(t, env, 700, env.member("Alice"), nil, []string{"🤓"})
		if got := len(env.callsFor("sendMessage")); got != 1 {
			t.Errorf("translations = %d, want 1", got)
		}
	})
}

// TestQuietFollowupIsNotLost: a follow-up whose days passed in the quiet time is asked after it, and one that is
// much too late is not.
func TestQuietFollowupIsNotLost(t *testing.T) {
	env := newFollowupEnv(t)
	alice := env.member("Alice")
	start := env.clock() // 1 December
	chatSwap(t, &chatQuietNow, env.clock)
	day := 24 * time.Hour
	for _, tc := range []struct {
		name     string
		quietEnd time.Duration // zero for no quiet time
		at       time.Duration
		sent     bool
	}{
		{"on time", 0, 2 * day, true},
		{"too late", 0, 6 * day, false},
		{"after a week of quiet", 7 * day, 7*day + time.Hour, true},
		{"three days after the quiet", 7 * day, 10 * day, true},
		{"later than that", 7 * day, 11 * day, false},
		{"a quiet time renewed for weeks", 30 * day, 30*day + time.Hour, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env.t = t
			env.reset()
			env.at(start, "Europe/Kyiv")
			before := len(env.sends())
			followupSeed(t, env, alice.Id, 777, "2026-11-30")
			if tc.quietEnd > 0 {
				if err := chatQuietSet(context.Background(), env.chatID, start.Add(tc.quietEnd)); err != nil {
					t.Fatal(err)
				}
			}
			env.mr.FastForward(tc.at)
			env.at(start.Add(tc.at), "Europe/Kyiv")
			env.script(chatAnswerText("How did it go?"))
			env.cycle()
			if got := len(env.sends()) - before; (got == 1) != tc.sent {
				t.Errorf("sent = %d, want sent = %v", got, tc.sent)
			}
			env.wantGone(tc.name)
		})
	}
}
