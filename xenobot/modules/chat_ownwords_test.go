//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// ownDaysOn turns on every switch the bot's own lines need.
func ownDaysOn(t *testing.T, chatID int64) {
	t.Helper()
	ctx := context.Background()
	chatConvCleanup(t, chatID)
	for name, err := range map[string]error{
		"enabled":  chatconv.SetEnabled(ctx, chatID, true, 1),
		"log":      chatconv.SetLogEnabled(ctx, chatID, true, 1),
		"memories": chatconv.SetMemoriesEnabled(ctx, chatID, true, 1),
		"days":     chatconv.SetDays(ctx, chatID, true, chatconv.ProviderAnthropic, 1),
	} {
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// ownSendDate makes the fake date what it sends now, as Telegram does: a line dated 1970 is past its two days.
func ownSendDate(env *chatEnv) {
	env.client.mu.Lock()
	defer env.client.mu.Unlock()
	env.client.responses["sendMessage"] = json.RawMessage(fmt.Sprintf(
		`{"message_id":9001,"date":%d,"chat":{"id":-1001,"type":"supergroup"}}`, time.Now().Unix()))
}

func ownWordsOf(t *testing.T, env *chatEnv) []chatOwnWord {
	t.Helper()
	words, err := chatOwnWords(context.Background(), env.rc, env.chatID, 0)
	if err != nil {
		t.Fatalf("chatOwnWords: %v", err)
	}
	return words
}

func ownIDs(words []chatOwnWord) []int64 {
	var ids []int64
	for _, w := range words {
		ids = append(ids, w.MessageID)
	}
	return ids
}

// TestOwnWordsStore: the lines are kept oldest first, the newest 400, for 48 hours, cut at 600 runes, and only
// while every switch of the Daily memory is on.
func TestOwnWordsStore(t *testing.T) {
	env := newChatEnv(t)
	ownDaysOn(t, env.chatID)
	ctx := context.Background()
	now := time.Now().Unix()
	keep := func(id, at int64, text string) {
		chatKeepOwnWord(ctx, env.rc, env.chatID, chatOwnWord{MessageID: id, At: at, Text: text})
	}

	keep(20, now-10, "second")
	keep(10, now-20, "first")
	keep(30, now, strings.Repeat("ї", 700))
	words := ownWordsOf(t, env)
	if got := ownIDs(words); !slices.Equal(got, []int64{10, 20, 30}) {
		t.Fatalf("order = %v", got)
	}
	if got := utf8.RuneCountInString(words[2].Text); got != 600 {
		t.Errorf("text = %d runes, want 600", got)
	}
	if ttl := env.mr.TTL(chatOwnKey(env.chatID)); ttl != 48*time.Hour {
		t.Errorf("TTL = %v", ttl)
	}
	if words, err := chatOwnWords(ctx, env.rc, env.chatID, now-15); err != nil || !slices.Equal(ownIDs(words), []int64{20, 30}) {
		t.Errorf("since = %v, %v", ownIDs(words), err)
	}

	// A line kept again replaces itself.
	keep(20, now-10, "second, again")
	if words := ownWordsOf(t, env); len(words) != 3 || words[1].Text != "second, again" {
		t.Errorf("after a repeat: %+v", words)
	}

	// Lines over 48 hours old leave at the next write, and are never read.
	old := now - int64((49 * time.Hour).Seconds())
	if _, err := env.mr.ZAdd(chatOwnKey(env.chatID), 1, fmt.Sprintf(`{"m":1,"a":%d,"x":"stale"}`, old)); err != nil {
		t.Fatal(err)
	}
	if got := ownIDs(ownWordsOf(t, env)); slices.Contains(got, 1) {
		t.Errorf("a stale line was read: %v", got)
	}
	keep(31, now, "fresh")
	if members, _ := env.mr.ZMembers(chatOwnKey(env.chatID)); len(members) != 4 {
		t.Errorf("stored = %d, want the stale line removed", len(members))
	}

	// A member that is no object leaves like any unreadable one, and the expiry is still set.
	env.mr.Del(chatOwnKey(env.chatID))
	for score, raw := range map[float64]string{1: "5", 2: "null", 3: "not json"} {
		if _, err := env.mr.ZAdd(chatOwnKey(env.chatID), score, raw); err != nil {
			t.Fatal(err)
		}
	}
	keep(31, now, "fresh")
	if members, _ := env.mr.ZMembers(chatOwnKey(env.chatID)); len(members) != 1 {
		t.Errorf("stored = %q, want the unreadable members removed", members)
	}
	if ttl := env.mr.TTL(chatOwnKey(env.chatID)); ttl != 48*time.Hour {
		t.Errorf("TTL = %v", ttl)
	}

	for i := range int64(400) {
		keep(100+i, now, "line")
	}
	if got := ownIDs(ownWordsOf(t, env)); len(got) != 400 || got[0] != 100 || got[399] != 499 {
		t.Errorf("cap: %d lines, %v..", len(got), got[:min(len(got), 3)])
	}

	n, err := chatDropOwnWords(ctx, env.rc, env.chatID, func(w chatOwnWord) bool { return w.MessageID < 103 })
	if err != nil || n != 3 || len(ownWordsOf(t, env)) != 397 {
		t.Errorf("drop = %d, %v", n, err)
	}
	if err := chatWipeOwnWords(ctx, env.rc, env.chatID); err != nil || env.mr.Exists(chatOwnKey(env.chatID)) {
		t.Errorf("wipe: %v", err)
	}
}

// TestOwnWordsSwitches: with any switch off, and in a Staff Group, nothing is written.
func TestOwnWordsSwitches(t *testing.T) {
	ctx := context.Background()
	for name, off := range map[string]func(t *testing.T, chatID int64) error{
		"conversations": func(_ *testing.T, id int64) error { return chatconv.SetEnabled(ctx, id, false, 1) },
		"message log":   func(_ *testing.T, id int64) error { return chatconv.SetLogEnabled(ctx, id, false, 1) },
		"memory":        func(_ *testing.T, id int64) error { return chatconv.SetMemoriesEnabled(ctx, id, false, 1) },
		"daily memory":  func(_ *testing.T, id int64) error { return chatconv.SetDays(ctx, id, false, "", 1) },
		"a staff group": func(t *testing.T, _ int64) error {
			chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return presenceUnknownStaffGroup })
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := newChatEnv(t)
			ownDaysOn(t, env.chatID)
			if err := off(t, env.chatID); err != nil {
				t.Fatal(err)
			}
			if chatDaysOn(ctx, env.chatID) {
				t.Error("chatDaysOn = true")
			}
			chatKeepOwnWord(ctx, env.rc, env.chatID, chatOwnWord{MessageID: 1, At: time.Now().Unix(), Text: "x"})
			if env.mr.Exists(chatOwnKey(env.chatID)) {
				t.Error("a line was kept")
			}
		})
	}
}

// wantOwnLine checks that exactly one line is kept, dated by the sent message.
func wantOwnLine(t *testing.T, env *chatEnv, want chatOwnWord) {
	t.Helper()
	words := ownWordsOf(t, env)
	if len(words) != 1 {
		t.Fatalf("kept = %+v, want one line", words)
	}
	got := words[0]
	if age := time.Now().Unix() - got.At; age < 0 || age > 60 {
		t.Errorf("At = %d", got.At)
	}
	if got.MessageID != want.MessageID || got.AnsweredID != want.AnsweredID || got.Thread != want.Thread ||
		!slices.Equal(got.ReplyTo, want.ReplyTo) || got.Text != want.Text {
		t.Errorf("kept %+v, want %+v", got, want)
	}
}

// TestOwnWordsWriters: a reply, a chime-in, a follow-up, a morning and a night line are kept; a canned line, a
// brief and a translation are not.
func TestOwnWordsWriters(t *testing.T) {
	t.Run("a reply", func(t *testing.T) {
		env := newChatEnv(t)
		ownDaysOn(t, env.chatID)
		ownSendDate(env)
		kate := env.member("Kate")
		env.provider.script(chatAnswerText("Nominal."))
		ask := env.mention(kate, "status?")
		env.deliver(ask)
		wantOwnLine(t, env, chatOwnWord{MessageID: 9001, AnsweredID: kate.Id, ReplyTo: []int64{ask.MessageId}, Text: "Nominal."})
	})
	t.Run("a chime-in", func(t *testing.T) {
		env := newChimeEnv(t, presence.ChimeModeSometimes)
		ownDaysOn(t, env.chatID)
		ownSendDate(env.chatEnv)
		alice := env.member("Alice")
		env.provider.script(chatAnswerText(chimeSayGood))
		said := env.message(alice, chimeEligibleText)
		env.deliver(said)
		wantOwnLine(t, env.chatEnv, chatOwnWord{MessageID: 9001, AnsweredID: alice.Id, ReplyTo: []int64{said.MessageId}, Text: chimeSayGoodText})
	})
	t.Run("a follow-up", func(t *testing.T) {
		env := newFollowupEnv(t)
		ownDaysOn(t, env.chatID)
		ownSendDate(env.chatEnv)
		alice := env.member("Alice")
		followupSeed(t, env, alice.Id, 777, "2026-11-30")
		env.script(chatAnswerText(followupTestReply))
		env.cycle()
		wantOwnLine(t, env.chatEnv, chatOwnWord{MessageID: 9001, AnsweredID: alice.Id, Thread: followupTestThread, ReplyTo: []int64{777}, Text: "How did the exam go?"})
	})
	for name, night := range map[string]bool{"a morning line": false, "a night line": true} {
		t.Run(name, func(t *testing.T) {
			env := newShowsUpRitualEnv(t)
			ownDaysOn(t, env.chatID)
			ownSendDate(env.chatEnv)
			if night {
				ctx := context.Background()
				if err := errors.Join(presence.SetRitualMorning(ctx, env.chatID, false, 1),
					presence.SetRitualNight(ctx, env.chatID, true, 1)); err != nil {
					t.Fatal(err)
				}
				loc := chatClockOf(env.chatID)
				env.at(time.Date(2026, time.December, 2, showsUpRitualNightHour, showsUpRitualOffset(env.chatID)+2, 0, 0, loc))
			}
			env.heard()
			env.provider.script(chatAnswerText("The line is running."))
			env.cycle()
			wantOwnLine(t, env.chatEnv, chatOwnWord{MessageID: 9001, Text: "The line is running."})
		})
	}
	t.Run("the weekly digest", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		ownDaysOn(t, env.chatID)
		ownSendDate(env.chatEnv)
		ctx := context.Background()
		if err := errors.Join(presence.SetRitualMorning(ctx, env.chatID, false, 1),
			presence.SetWeeklyDigest(ctx, env.chatID, true, 1),
			presence.SetDigestWeekday(ctx, env.chatID, int(time.Sunday), 1),
			presence.SetDigestHour(ctx, env.chatID, 20, 1)); err != nil {
			t.Fatal(err)
		}
		sunday := time.Date(2026, time.December, 6, 20, showsUpRitualOffset(env.chatID)+1, 0, 0, chatClockOf(env.chatID))
		env.at(sunday)
		for i := range showsUpDigestMinMessages {
			if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{
				MessageID: int64(500 + i), UserID: int64(999400 + i), Name: "Member",
				Text: fmt.Sprintf("Routine deck inspection %d", i), At: sunday.Add(-time.Duration(i+1) * time.Minute).Unix(),
			}); err != nil {
				t.Fatal(err)
			}
		}
		env.provider.script(chatAnswerText("Weekly Facility Digest:\n- Lift checked."))
		env.cycle()
		if len(env.lines()) != 1 || env.mr.Exists(chatOwnKey(env.chatID)) {
			t.Errorf("lines %d, kept %+v", len(env.lines()), ownWordsOf(t, env.chatEnv))
		}
	})
	t.Run("a canned refusal", func(t *testing.T) {
		env := newChatEnv(t)
		ownDaysOn(t, env.chatID)
		ownSendDate(env)
		env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) { return chatAnswer{Outcome: chatRefused}, nil })
		env.deliver(env.mention(env.member("Kate"), "status?"))
		if len(env.sends()) != 1 || env.mr.Exists(chatOwnKey(env.chatID)) {
			t.Errorf("sends %q, kept %+v", env.sends(), ownWordsOf(t, env))
		}
	})
	t.Run("a brief", func(t *testing.T) {
		env := newChatEnv(t)
		ownDaysOn(t, env.chatID)
		ownSendDate(env)
		msgs := briefTalk(env, env.member("Alice"), env.member("Bob"), env.member("Carol"))
		env.provider.script(chatAnswerText("Bob said the lift is stuck."))
		env.deliver(env.briefCommand(env.member("Dave"), msgs[1]))
		if len(env.sends()) != 1 || env.mr.Exists(chatOwnKey(env.chatID)) {
			t.Errorf("sends %q, key %v", env.sends(), env.mr.Exists(chatOwnKey(env.chatID)))
		}
	})
	t.Run("a translation", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		ownDaysOn(t, env.chatID)
		env.mu.Lock()
		env.sendDate = time.Now().Unix()
		env.mu.Unlock()
		showsUpTranslateSeed(t, env, 501, "Guten Morgen, wie geht es euch?")
		env.provider.script(chatAnswerText("<reply>Good morning, how are you all?</reply>"))
		showsUpTranslateReact(t, env, 501, &gotgbot.User{Id: 11, FirstName: "Member"}, nil, []string{showsUpCmdTranslate})
		if len(env.callsFor("sendMessage")) != 1 || env.mr.Exists(chatOwnKey(env.chatID)) {
			t.Errorf("sendMessage %d, key %v", len(env.callsFor("sendMessage")), env.mr.Exists(chatOwnKey(env.chatID)))
		}
	})
}

// TestOwnWordsTakenBack: a 👎 that takes a line back drops it, and /reboot drops its topic's lines up to itself.
func TestOwnWordsTakenBack(t *testing.T) {
	defer raidPosts.wait()
	for name, tc := range map[string]struct {
		deleteErr error
		stranger  bool
		kept      bool
	}{
		"taken back":               {},
		"already gone in Telegram": {deleteErr: &gotgbot.TelegramError{Method: "deleteMessage", Code: 400, Description: "Bad Request: message to delete not found"}},
		"no answer from Telegram":  {deleteErr: errors.New("timeout"), kept: true},
		"another member":           {stranger: true, kept: true},
	} {
		t.Run(name, func(t *testing.T) {
			defer raidPosts.wait()
			env := newThumbsDownEnv(t)
			ownDaysOn(t, env.chatID)
			ownSendDate(env)
			kate := env.member("Kate")
			env.provider.script(chatAnswerText("Nominal."))
			env.deliver(env.mention(kate, "status?"))
			if len(ownWordsOf(t, env)) != 1 {
				t.Fatal("no line was kept")
			}
			if tc.deleteErr != nil {
				env.client.mu.Lock()
				env.client.errors["deleteMessage"] = tc.deleteErr
				env.client.mu.Unlock()
			}
			who := kate
			if tc.stranger {
				who = env.member("Mo")
				env.fake.setStatus(who.Id, gotgbot.ChatMemberStatusMember)
			}
			env.thumbsDown(9001, who)
			if got := len(ownWordsOf(t, env)) == 1; got != tc.kept {
				t.Errorf("kept = %v, want %v", got, tc.kept)
			}
		})
	}
	t.Run("/reboot before the line is recorded", func(t *testing.T) {
		defer raidPosts.wait()
		env := newChatEnv(t)
		ownDaysOn(t, env.chatID)
		cmd := rebootCommand(env, rebootAdmin(env), 7)
		env.deliver(cmd)
		for id, thread := range map[int64]int64{cmd.MessageId - 2: 7, cmd.MessageId: 7, cmd.MessageId - 1: 8, cmd.MessageId + 1: 7} {
			chatKeepOwnWord(context.Background(), env.rc, env.chatID,
				chatOwnWord{MessageID: id, Thread: thread, At: time.Now().Unix(), Text: "line"})
		}
		if got := ownIDs(ownWordsOf(t, env)); !slices.Equal(got, []int64{cmd.MessageId - 1, cmd.MessageId + 1}) {
			t.Errorf("kept = %v, command %d", got, cmd.MessageId)
		}
	})
	t.Run("a thumbs down with Daily memory off", func(t *testing.T) {
		defer raidPosts.wait()
		env := newThumbsDownEnv(t)
		ownDaysOn(t, env.chatID)
		ownSendDate(env)
		kate := env.member("Kate")
		env.provider.script(chatAnswerText("Nominal."))
		env.deliver(env.mention(kate, "status?"))
		if err := chatconv.SetDays(context.Background(), env.chatID, false, "", 1); err != nil {
			t.Fatal(err)
		}
		env.thumbsDown(9001, kate)
		if got := ownIDs(ownWordsOf(t, env)); len(env.deletedIDs()) != 1 || !slices.Equal(got, []int64{9001}) {
			t.Errorf("deleted %v, kept %v", env.deletedIDs(), got)
		}
	})
	t.Run("/reboot with Daily memory off", func(t *testing.T) {
		defer raidPosts.wait()
		env := newChatEnv(t)
		ownDaysOn(t, env.chatID)
		admin := rebootAdmin(env)
		chatKeepOwnWord(context.Background(), env.rc, env.chatID,
			chatOwnWord{MessageID: 10, Thread: 7, At: time.Now().Unix(), Text: "line"})
		if err := chatconv.SetDays(context.Background(), env.chatID, false, "", 1); err != nil {
			t.Fatal(err)
		}
		env.deliver(rebootCommand(env, admin, 7))
		if got := ownIDs(ownWordsOf(t, env)); !slices.Equal(got, []int64{10}) {
			t.Errorf("kept = %v", got)
		}
	})
	t.Run("/reboot in one topic", func(t *testing.T) {
		defer raidPosts.wait()
		env := newChatEnv(t)
		ownDaysOn(t, env.chatID)
		admin := rebootAdmin(env)
		for id, thread := range map[int64]int64{10: 7, 20: 7, 15: 0, 16: 8, 999999: 7} {
			chatKeepOwnWord(context.Background(), env.rc, env.chatID,
				chatOwnWord{MessageID: id, Thread: thread, At: time.Now().Unix(), Text: "line"})
		}
		env.deliver(rebootCommand(env, admin, 7))
		if got := ownIDs(ownWordsOf(t, env)); !slices.Equal(got, []int64{15, 16, 999999}) {
			t.Errorf("left = %v", got)
		}
	})
}
