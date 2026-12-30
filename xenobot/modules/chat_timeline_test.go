//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

const (
	timelineMark   = "[The message to answer replies to this line] "
	timelineQuoted = "[The message the speaker is replying to, for context]"
)

// newChatTimelineEnv is newChatEnv with no cooldown and the Message log and Room context switched on.
func newChatTimelineEnv(t *testing.T) *chatEnv {
	t.Helper()
	env := newChatEnv(t)
	chatSwap(t, &chatCooldown, time.Millisecond)
	if err := chatconv.SetLogEnabled(context.Background(), env.chatID, true, 1); err != nil {
		t.Fatalf("SetLogEnabled: %v", err)
	}
	if err := presence.SetAmbientContext(context.Background(), env.chatID, true, 1); err != nil {
		t.Fatalf("SetAmbientContext: %v", err)
	}
	return env
}

// timelineLog stores a member's message in the log as if it had been sent ago before now, and returns its ID.
func timelineLog(t *testing.T, env *chatEnv, from *gotgbot.User, ago time.Duration, entry chatLogEntry) int64 {
	t.Helper()
	env.nextMsg++
	entry.MessageID, entry.UserID, entry.Name, entry.At = env.nextMsg, from.Id, from.FirstName, time.Now().Add(-ago).Unix()
	if err := chatLogRecord(env.rc, env.chatID, entry); err != nil {
		t.Fatalf("chatLogRecord: %v", err)
	}
	return entry.MessageID
}

// timelineBot stores a line of the bot in the topic's transcript.
func timelineBot(t *testing.T, env *chatEnv, ago time.Duration, threadID int64, entry chatHistoryEntry) int64 {
	t.Helper()
	env.nextMsg++
	entry.MessageID, entry.At = env.nextMsg, time.Now().Add(-ago).Unix()
	if err := chatRecordBotTurn(env.rc, env.chatID, threadID, entry); err != nil {
		t.Fatalf("chatRecordBotTurn: %v", err)
	}
	return entry.MessageID
}

// lastUser is the user text of the newest request.
func (e *chatEnv) lastUser() string {
	e.t.Helper()
	calls := e.provider.calls()
	if len(calls) == 0 {
		e.t.Fatal("the provider was not asked")
	}
	return calls[len(calls)-1].User
}

// asks delivers a mention of the bot and returns the request it made.
func (e *chatEnv) asks(from *gotgbot.User, text string) string {
	e.t.Helper()
	before := len(e.provider.calls())
	e.mr.FastForward(time.Second)
	e.deliver(e.mention(from, text))
	if got := len(e.provider.calls()); got != before+1 {
		e.t.Fatalf("provider calls = %d, want %d", got, before+1)
	}
	return e.lastUser()
}

func wantConversation(t *testing.T, user string, lines ...string) {
	t.Helper()
	if got, want := chatConversationOf(user), strings.Join(lines, "\n"); got != want {
		t.Fatalf("conversation:\n%s\nwant:\n%s", got, want)
	}
	if n := strings.Count(user, "[Recent "); n != 1 {
		t.Errorf("%d conversation sections, want one:\n%s", n, user)
	}
}

// TestChatTimeline holds the one conversation of a reply's request with the Message log and Room context on.
func TestChatTimeline(t *testing.T) {
	t.Run("one list in message order with replies, gaps and numbered names", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		ann, bob, other := env.member("Ann"), env.member("Bob"), env.member("Bob")
		lift := timelineLog(t, env, bob, 150*time.Minute, chatLogEntry{Text: "is the lift open"})
		timelineLog(t, env, ann, 149*time.Minute, chatLogEntry{Text: "no", ReplyTo: lift})
		asked := timelineLog(t, env, other, 40*time.Minute, chatLogEntry{Text: "@" + env.bot.Username + " and the stairs?"})
		answered := timelineBot(t, env, 40*time.Minute, 0, chatHistoryEntry{Text: "The stairs are open.", ReplyTo: asked})
		timelineLog(t, env, bob, 39*time.Minute, chatLogEntry{Text: "good", ReplyTo: answered})
		photo := timelineLog(t, env, ann, 38*time.Minute, chatLogEntry{Media: "[photo: a door]", Text: "this one"})
		timelineLog(t, env, ann, 38*time.Minute, chatLogEntry{Text: "I mean the left one", ReplyTo: photo})
		timelineBot(t, env, 37*time.Minute, 0, chatHistoryEntry{Text: "The left door is a cupboard.", ReplyTo: photo})

		user := env.asks(other, "which door then?")
		wantConversation(t, user,
			"Bob #1: is the lift open",
			"Ann (to Bob #1): no",
			"[109 minutes later]",
			"Bob #2 (to Xenobot-72): and the stairs?",
			"Xenobot-72: The stairs are open.",
			"Bob #1 (to Xenobot-72): good",
			"Ann: [photo: a door] this one",
			"Ann: I mean the left one",
			"Xenobot-72 (to Ann): The left door is a cupboard.",
			"[37 minutes later]",
		)
		if !strings.Contains(user, "\nBob #2: which door then?") {
			t.Errorf("the message to answer does not use the name of its author's lines:\n%s", user)
		}
		for _, who := range []*gotgbot.User{ann, bob, other} {
			if strings.Contains(user, fmt.Sprint(who.Id)) {
				t.Errorf("a user ID is in the request:\n%s", user)
			}
		}
	})

	t.Run("only this topic and only the present", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		ann, bob := env.member("Ann"), env.member("Bob")
		// The window never reaches back further than a day, so 30 hours is always outside it.
		old := timelineLog(t, env, bob, 30*time.Hour, chatLogEntry{Text: "yesterday's news"})
		timelineBot(t, env, 30*time.Hour, 0, chatHistoryEntry{Text: "Old news.", ReplyTo: old})
		timelineLog(t, env, ann, 5*time.Hour, chatLogEntry{Text: "hours ago"})
		timelineLog(t, env, bob, time.Minute, chatLogEntry{Text: "another topic", Thread: 7})
		timelineLog(t, env, ann, time.Minute, chatLogEntry{Text: "still about that", ReplyTo: old})
		wantConversation(t, env.asks(ann, "well?"), "Ann: hours ago", "[4 hours later]", "Ann (to Bob): still about that")
	})

	t.Run("a hundred and fifty lines at most and the talk with the bot among them", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		ann, bob := env.member("Ann"), env.member("Bob")
		env.provider.script(chatAnswerText("Marble."))
		env.asks(ann, "what is the floor made of?")
		env.nextMsg = 9100 // the fake numbers every answer 9001
		for i := range 180 {
			timelineLog(t, env, bob, time.Minute, chatLogEntry{Text: fmt.Sprintf("chatter %d", i)})
		}
		lines := strings.Split(chatConversationOf(env.asks(ann, "and the walls?")), "\n")
		if len(lines) != chatTimelineLimit+1 {
			t.Fatalf("%d lines, want %d and one mark:\n%s", len(lines), chatTimelineLimit, strings.Join(lines, "\n"))
		}
		for i, want := range map[int]string{
			0: "Ann (to Xenobot-72): what is the floor made of?", 1: "Xenobot-72: Marble.", 2: "[32 messages were left out here]",
			3: "Bob: chatter 32", chatTimelineLimit: "Bob: chatter 179",
		} {
			if lines[i] != want {
				t.Errorf("line %d = %q, want %q", i, lines[i], want)
			}
		}
	})

	t.Run("a message said to the bot in several is not shown twice", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		chatSwap(t, &chatBurstWait, 120*time.Millisecond)
		chatSwap(t, &chatBurstMaxWait, 2*time.Second)
		ann, bob := env.member("Ann"), env.member("Bob")
		env.post(env.mention(ann, "hello"))
		env.post(env.message(ann, "one more thing"))
		chatJobs.wait()
		env.mr.FastForward(time.Second)
		wantConversation(t, env.asks(bob, "and me?"),
			"Ann (to Xenobot-72): hello", "Ann: one more thing", "Xenobot-72: "+chatFakeDefaultReply)
	})

	t.Run("forgotten, foreign and planning lines stay out", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		chatSwap(t, &chatLanguageGuard, true)
		ann := env.member("Ann")
		gone := timelineLog(t, env, ann, 5*time.Minute, chatLogEntry{Text: "забудь це"})
		timelineLog(t, env, ann, 4*time.Minute, chatLogEntry{Text: "а це лишається"})
		timelineBot(t, env, 3*time.Minute, 0, chatHistoryEntry{Text: "This reply was written in English."})
		timelineBot(t, env, 3*time.Minute, 0, chatHistoryEntry{Text: "Reply in Ukrainian, short, deadpan. Keep to about 20 characters."})
		timelineBot(t, env, 2*time.Minute, 0, chatHistoryEntry{Text: "Сходи відчинено."})
		if deleted, err := chatLogDeleteMessage(context.Background(), env.rc, env.chatID, gone); err != nil || !deleted {
			t.Fatalf("chatLogDeleteMessage = %v, %v", deleted, err)
		}
		env.provider.script(chatAnswerText("Так."))
		wantConversation(t, env.asks(ann, "справді?"), "Ann: а це лишається", "Xenobot-72: Сходи відчинено.")
	})

	t.Run("a reboot hides the bot's lines and keeps the members'", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		ann := env.member("Ann")
		timelineLog(t, env, ann, 5*time.Minute, chatLogEntry{Text: "before the reboot"})
		cut := timelineBot(t, env, 4*time.Minute, 0, chatHistoryEntry{Text: "The old loop."})
		if err := chatRememberReboot(context.Background(), env.rc, env.chatID, 0, cut); err != nil {
			t.Fatal(err)
		}
		wantConversation(t, env.asks(ann, "hello"), "Ann: before the reboot")
	})
}

// TestChatTimelineLimits holds how much of the present a reply shows: a number of lines, a number of
// characters, and a span that starts with the group's day or six hours ago, whichever is earlier.
func TestChatTimelineLimits(t *testing.T) {
	lines := func(n int, text string, talk int) []chatLine {
		out := make([]chatLine, n)
		for i := range out {
			out[i] = chatLine{talk: i < talk, chatLogEntry: chatLogEntry{MessageID: int64(i + 1), Name: "Bob", Text: text}}
		}
		return out
	}
	leftOut := func(kept []chatLine) (marks, messages int) {
		for _, l := range kept {
			if l.leftOut > 0 {
				marks, messages = marks+1, messages+l.leftOut
			}
		}
		return marks, messages
	}

	kept := chatKeepLines(lines(151, "hi", 1), chatTimelineLimit, chatTimelineMaxRunes)
	if marks, n := leftOut(kept); len(kept) != 150 || marks != 1 || n != 1 {
		t.Errorf("151 short lines: %d kept, %d marks over %d messages, want 150 and one over one", len(kept), marks, n)
	}

	kept = chatKeepLines(lines(100, strings.Repeat("ї", 400), 20), chatTimelineLimit, chatTimelineMaxRunes)
	total, talk := 0, 0
	for _, l := range kept {
		total += len([]rune(l.shownText())) + len([]rune(l.Name))
		if l.talk {
			talk++
		}
	}
	if total > 24000 || total <= 24000-403 {
		t.Errorf("long lines: %d characters kept, want just under 24000", total)
	}
	// The talk with the bot is the oldest here: its newest 12 stay all the same.
	if talk != 12 || kept[0].MessageID != 9 || kept[len(kept)-1].MessageID != 100 {
		t.Errorf("long lines: %d of the talk, from %d to %d", talk, kept[0].MessageID, kept[len(kept)-1].MessageID)
	}

	// The bot's kept lines are no talk: they never take the place of the twelve lines said to it and by it.
	own := make([]chatOwnWord, 12)
	for i := range own {
		own[i] = chatOwnWord{MessageID: int64(13 + i), Text: "said"}
	}
	seeded := lines(100, "hi", 12)
	seeded = append(seeded[:12], seeded[24:]...)
	kept = chatKeepLines(chatAddOwnLines(seeded, own), 20, chatTimelineMaxRunes)
	if len(kept) != 20 || kept[0].MessageID != 1 || kept[11].MessageID != 12 || kept[12].MessageID != 93 {
		t.Errorf("own lines and the talk: %d kept, ids %d, %d, %d", len(kept), kept[0].MessageID, kept[11].MessageID, kept[12].MessageID)
	}

	loc := time.FixedZone("x", 2*60*60)
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, loc) }
	for name, c := range map[string]struct{ now, want time.Time }{
		"at 03:00 the day began yesterday": {at(20, 3), at(19, 4)},
		"at 11:00 the day began at 04:00":  {at(20, 11), at(20, 4)},
		"at 05:00 six hours reach further": {at(20, 5), at(19, 4).Add(19 * time.Hour)},
		"at 09:00 six hours reach further": {at(20, 9), at(20, 3)},
	} {
		if got := chatTimelineStart(c.now.UTC(), loc); !got.Equal(c.want) {
			t.Errorf("%s: start = %v, want %v", name, got.In(loc), c.want)
		}
	}
}

// ownLine keeps a line of the bot as if it had been sent ago before now.
func ownLine(t *testing.T, env *chatEnv, ago time.Duration, id, thread int64, text string) {
	t.Helper()
	chatKeepOwnWord(context.Background(), env.rc, env.chatID, chatOwnWord{
		MessageID: id, Thread: thread, At: time.Now().Add(-ago).Unix(), Text: text,
	})
}

// TestChatTimelineOwnWords holds that with Daily memory on the bot also sees what it said earlier in the topic.
func TestChatTimelineOwnWords(t *testing.T) {
	seed := func(t *testing.T) (*chatEnv, *gotgbot.User) {
		t.Helper()
		env := newChatTimelineEnv(t)
		ownDaysOn(t, env.chatID)
		ann := env.member("Ann")
		env.nextMsg++
		ownLine(t, env, 3*time.Hour, int64(env.nextMsg), 0, "Good morning.")
		slept := timelineLog(t, env, ann, 2*time.Hour, chatLogEntry{Text: "slept badly"})
		said := timelineBot(t, env, time.Hour, 0, chatHistoryEntry{Text: "Coffee then."})
		ownLine(t, env, time.Hour, said, 0, "Coffee then.")
		env.nextMsg++
		ownLine(t, env, time.Hour, int64(env.nextMsg), 7, "Another topic.")
		timelineLog(t, env, ann, time.Minute, chatLogEntry{Text: "done"})
		env.nextMsg++
		chatKeepOwnWord(context.Background(), env.rc, env.chatID, chatOwnWord{
			MessageID: int64(env.nextMsg), At: time.Now().Add(-time.Minute).Unix(), ReplyTo: []int64{slept}, Text: "Still tired?",
		})
		return env, ann
	}

	t.Run("once each, in order, of this topic", func(t *testing.T) {
		env, ann := seed(t)
		wantConversation(t, env.asks(ann, "well?"),
			"Xenobot-72: Good morning.",
			"[60 minutes later]",
			"Ann: slept badly",
			"[60 minutes later]",
			"Xenobot-72: Coffee then.",
			"[59 minutes later]",
			"Ann: done",
			"Xenobot-72 (to Ann): Still tired?",
		)
	})

	for name, off := range map[string]func(env *chatEnv) error{
		"Room context off": func(env *chatEnv) error {
			return presence.SetAmbientContext(context.Background(), env.chatID, false, 1)
		},
		"Daily memory off": func(env *chatEnv) error {
			return chatconv.SetDays(context.Background(), env.chatID, false, "", 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			env, ann := seed(t)
			if err := off(env); err != nil {
				t.Fatal(err)
			}
			if user := env.asks(ann, "well?"); strings.Contains(user, "Good morning.") {
				t.Errorf("an own line outside the transcript is shown:\n%s", user)
			}
		})
	}
}

// TestChatTimelineNeedsBothSwitches holds what a request shows without the owner's Message log, without the
// admins' Room context, in a Staff Group and when the log cannot be read: the transcript alone, in the same
// format.
func TestChatTimelineNeedsBothSwitches(t *testing.T) {
	for name, off := range map[string]func(t *testing.T, env *chatEnv){
		"Message log off": func(t *testing.T, env *chatEnv) {
			if err := chatconv.SetLogEnabled(context.Background(), env.chatID, false, 1); err != nil {
				t.Fatal(err)
			}
		},
		"Room context off": func(t *testing.T, env *chatEnv) {
			if err := presence.SetAmbientContext(context.Background(), env.chatID, false, 1); err != nil {
				t.Fatal(err)
			}
		},
		"a Staff Group": func(t *testing.T, env *chatEnv) {
			chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{ChatID: env.chatID} })
		},
		"an unreadable log": func(t *testing.T, env *chatEnv) {
			env.mr.Del(chatLogKey(env.chatID))
			if err := env.mr.Set(chatLogKey(env.chatID), "not a sorted set"); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := newChatTimelineEnv(t)
			ann, bob, other := env.member("Ann"), env.member("Bob"), env.member("Bob")
			timelineLog(t, env, ann, 30*time.Minute, chatLogEntry{Text: "room chatter"})
			for i, said := range []struct {
				by   *gotgbot.User
				ago  time.Duration
				text string
			}{{bob, 70 * time.Minute, "is it open?"}, {other, 20 * time.Minute, "and now?"}} {
				at := time.Now().Add(-said.ago).Unix()
				env.nextMsg += 2
				member := chatHistoryEntry{UserID: said.by.Id, Name: said.by.FirstName, Text: said.text, MessageID: env.nextMsg - 1, At: at}
				reply := chatHistoryEntry{Text: fmt.Sprintf("Answer %d.", i+1), MessageID: env.nextMsg, ReplyTo: member.MessageID, At: at}
				if err := chatRecordExchangeThread(env.rc, env.chatID, 0, member, reply); err != nil {
					t.Fatal(err)
				}
			}
			off(t, env)
			wantConversation(t, env.asks(bob, "why?"),
				"Bob #1: is it open?", "Xenobot-72: Answer 1.", "[50 minutes later]", "Bob #2: and now?", "Xenobot-72: Answer 2.", "[20 minutes later]")
		})
	}
}

// TestChatTimelineMarksTheQuotedLine holds that the message the speaker replies to is marked where it stands in
// the conversation, and shown in a section of its own only when it is no line of it.
func TestChatTimelineMarksTheQuotedLine(t *testing.T) {
	t.Run("a member's line", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		ann, bob := env.member("Ann"), env.member("Bob")
		said := env.message(bob, "soup is a drink")
		env.deliver(said)
		env.deliver(env.message(ann, "no way"))
		ask := env.mention(ann, "is that so?")
		ask.ReplyToMessage = said
		env.deliver(ask)
		wantConversation(t, env.lastUser(), timelineMark+"Bob: soup is a drink", "Ann: no way")
		if strings.Contains(env.lastUser(), timelineQuoted) {
			t.Errorf("the marked line is quoted again:\n%s", env.lastUser())
		}
	})

	t.Run("a selected part", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		ann, bob := env.member("Ann"), env.member("Bob")
		said := env.message(bob, "soup is a drink and bread is a plate")
		env.deliver(said)
		ask := env.mention(ann, "is that so?")
		ask.ReplyToMessage = said
		ask.Quote = &gotgbot.TextQuote{Text: "bread is a plate", IsManual: true, Position: 20}
		env.deliver(ask)
		user := env.lastUser()
		wantConversation(t, user, timelineMark+"Bob: soup is a drink and bread is a plate")
		if !strings.Contains(user, "[The part of the marked message the speaker points at]\nBob: bread is a plate") || strings.Contains(user, timelineQuoted) {
			t.Errorf("the selected part is not shown once:\n%s", user)
		}
	})

	t.Run("a message longer than the log keeps", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		ann, bob := env.member("Ann"), env.member("Bob")
		// The log's cut falls on a space, so the kept text is shorter than the limit.
		text := strings.Repeat("abcdefg ", chatLogTextRunes/8) + "and that is all"
		said := env.message(bob, text)
		env.deliver(said)
		ask := env.mention(ann, "is that so?")
		ask.ReplyToMessage = said
		env.deliver(ask)
		wantConversation(t, env.lastUser(), timelineMark+"Bob: "+text)
	})

	t.Run("one of several messages shown as one line", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		if err := presence.SetAmbientContext(context.Background(), env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
		ann, bob := env.member("Ann"), env.member("Bob")
		env.nextMsg += 3
		first, at := env.nextMsg-2, time.Now().Unix()
		text := "soup is a drink " + strings.Repeat("and so on ", 45) + "you see"
		said := chatHistoryEntry{UserID: bob.Id, Name: bob.FirstName, Text: text, MessageID: first + 1, Joined: []int64{first}, At: at}
		if err := chatRecordExchangeThread(env.rc, env.chatID, 0, said, chatHistoryEntry{Text: "Noted.", MessageID: first + 2, ReplyTo: first + 1, At: at}); err != nil {
			t.Fatal(err)
		}
		ask := env.mention(ann, "is that so?")
		ask.ReplyToMessage = &gotgbot.Message{MessageId: first, Date: ask.Date, Chat: ask.Chat, From: bob, Text: "soup is a drink"}
		env.deliver(ask)
		user := env.lastUser()
		wantConversation(t, user, timelineMark+"Bob: "+text, "Xenobot-72: Noted.")
		if !strings.Contains(user, "[The part of the marked message the speaker points at]\nBob: soup is a drink\n") {
			t.Errorf("which of Bob's messages is meant is lost:\n%s", user)
		}
	})

	t.Run("a bot line that only the transcript holds", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		if err := presence.SetAmbientContext(context.Background(), env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
		ann := env.member("Ann")
		id := timelineBot(t, env, time.Minute, 0, chatHistoryEntry{Text: "The lift is closed."})
		timelineBot(t, env, time.Minute, 0, chatHistoryEntry{Text: "The stairs are open."})
		ask := env.message(ann, "since when?")
		ask.ReplyToMessage = &gotgbot.Message{MessageId: id, Date: ask.Date, Chat: ask.Chat, From: &env.bot.User, Text: "The lift is closed."}
		env.deliver(ask)
		wantConversation(t, env.lastUser(), timelineMark+"Xenobot-72: The lift is closed.", "Xenobot-72: The stairs are open.")
	})

	t.Run("a line that is not shown", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		ann, bob, other := env.member("Ann"), env.member("Bob"), env.member("Bob")
		env.deliver(env.message(other, "hi"))
		ask := env.mention(ann, "is that so?")
		ask.ReplyToMessage = &gotgbot.Message{MessageId: 3, Date: ask.Date - 86400, Chat: ask.Chat, From: bob, Text: "an old claim"}
		env.deliver(ask)
		wantConversation(t, env.lastUser(), "Bob #1: hi")
		if !strings.Contains(env.lastUser(), timelineQuoted+"\nBob #2: an old claim") {
			t.Errorf("the quoted message is missing or its author has the name of another:\n%s", env.lastUser())
		}
	})
}

// TestChatLogKeepsRepliesAndForwards holds what the log keeps of a message for the conversation: the message it
// replies to and that it is a forward of somebody else's words, both also after an edit.
func TestChatLogKeepsRepliesAndForwards(t *testing.T) {
	env := newChatTimelineEnv(t)
	ann, bob := env.member("Ann"), env.member("Bob")
	first := env.message(bob, "the lift is stuck")
	env.deliver(first)
	reply := env.message(ann, "agian?")
	reply.ReplyToMessage = first
	env.deliver(reply)
	edited := *reply
	edited.Text, edited.EditDate = "again?", reply.Date+5
	env.deliverEdit(&edited)
	forward := env.message(ann, "The lift was inspected today.")
	forward.ForwardOrigin = gotgbot.MessageOriginHiddenUser{Date: forward.Date, SenderUserName: "Inspector"}
	env.deliver(forward)

	entries := env.logged()
	if len(entries) != 3 || entries[0].ReplyTo != 0 || entries[1].ReplyTo != first.MessageId || entries[1].Text != "again?" ||
		entries[1].Forwarded || !entries[2].Forwarded {
		t.Fatalf("log = %+v", entries)
	}
	wantConversation(t, env.asks(bob, "who inspected it?"),
		"Bob: the lift is stuck", "Ann (to Bob): again?", "Ann: "+chatForwardedMark+" The lift was inspected today.")
}

// TestChimeTimeline holds that a chime-in shows the conversation as a reply does.
func TestChimeTimeline(t *testing.T) {
	seed := func(t *testing.T) (*chimeEnv, *gotgbot.User) {
		t.Helper()
		env := newChimeEnv(t, presence.ChimeModeOften)
		ann, bob, other := env.member("Ann"), env.member("Bob"), env.member("Bob")
		old := timelineLog(t, env.chatEnv, bob, 5*time.Hour, chatLogEntry{Text: "too old to show"})
		timelineLog(t, env.chatEnv, ann, 50*time.Minute, chatLogEntry{Text: "about that", ReplyTo: old})
		timelineLog(t, env.chatEnv, other, 20*time.Minute, chatLogEntry{Text: "news", Forwarded: true})
		return env, bob
	}
	// The people who speak are numbered first.
	want := []string{"Ann (to Bob #2): about that", "[30 minutes later]", "Bob #1: " + chatForwardedMark + " news", "[20 minutes later]"}

	t.Run("the newest forty messages and the bot's own words among them", func(t *testing.T) {
		env := newChimeEnv(t, presence.ChimeModeOften)
		ownDaysOn(t, env.chatID)
		ann := env.member("Ann")
		ownLine(t, env.chatEnv, time.Hour, 1, 0, "Said before them all.")
		for i := range 45 {
			timelineLog(t, env.chatEnv, ann, time.Minute, chatLogEntry{Text: fmt.Sprintf("chatter %d.", i)})
			if i == 20 {
				env.nextMsg++
				ownLine(t, env.chatEnv, time.Minute, int64(env.nextMsg), 0, "Said among them.")
			}
		}
		msg := env.message(ann, "does anybody know a good soup")
		msg.MessageId = timelineLog(t, env.chatEnv, ann, 0, chatLogEntry{Text: msg.Text})
		env.provider.script(chatAnswerText(`{"score":1,"say":""}`))
		chatChimeProcessJob(env.job(msg, chatprompt.ChimeMessage, presence.ChimeModeOften))
		user := env.lastUser()
		// The trigger is one of the forty and has a section of its own.
		if strings.Contains(user, "chatter 5.") || !strings.Contains(user, "chatter 6.") {
			t.Errorf("not the newest forty messages:\n%s", user)
		}
		if !strings.Contains(user, "chatter 20.\nXenobot-72: Said among them.\nAnn: chatter 21.") ||
			strings.Contains(user, "Said before them all.") {
			t.Errorf("own words:\n%s", user)
		}
	})

	t.Run("a Featherless chime-in is cut to the small size", func(t *testing.T) {
		env := newChimeEnv(t, presence.ChimeModeOften)
		ann := env.member("Ann")
		for range 40 {
			timelineLog(t, env.chatEnv, ann, time.Minute, chatLogEntry{Text: strings.Repeat("ї", 400)})
		}
		msg := env.message(ann, "does anybody know a good soup")
		msg.MessageId = timelineLog(t, env.chatEnv, ann, 0, chatLogEntry{Text: msg.Text})
		env.provider.script(chatAnswerText(`{"score":1,"say":""}`))
		job := env.job(msg, chatprompt.ChimeMessage, presence.ChimeModeOften)
		if err := chatconv.SetProvider(context.Background(), env.chatID, chatconv.ProviderFeatherless, 1); err != nil {
			t.Fatal(err)
		}
		chatChimeProcessJob(job)
		if got := len([]rune(chatConversationOf(env.lastUser()))); got > 8300 || got < 7000 {
			t.Errorf("conversation of %d characters, want about 8000", got)
		}
	})

	t.Run("long messages are cut to the chime-in's size", func(t *testing.T) {
		env := newChimeEnv(t, presence.ChimeModeOften)
		ann := env.member("Ann")
		for range 40 {
			timelineLog(t, env.chatEnv, ann, time.Minute, chatLogEntry{Text: strings.Repeat("ї", 400)})
		}
		msg := env.message(ann, "does anybody know a good soup")
		msg.MessageId = timelineLog(t, env.chatEnv, ann, 0, chatLogEntry{Text: msg.Text})
		env.provider.script(chatAnswerText(`{"score":1,"say":""}`))
		chatChimeProcessJob(env.job(msg, chatprompt.ChimeMessage, presence.ChimeModeOften))
		if got := len([]rune(chatConversationOf(env.lastUser()))); got > 12300 || got < 11000 {
			t.Errorf("conversation of %d characters, want about 12000", got)
		}
	})

	t.Run("text", func(t *testing.T) {
		env, bob := seed(t)
		msg := env.message(bob, "does anybody know a good soup")
		env.provider.script(chatAnswerText(`{"score":1,"say":""}`))
		job := env.job(msg, chatprompt.ChimeMessage, presence.ChimeModeOften)
		job.sentAt = msg.Date
		chatChimeProcessJob(job)
		user := env.lastUser()
		wantConversation(t, user, want...)
		if !strings.Contains(user, "\nBob #2: does anybody know a good soup") {
			t.Errorf("the trigger does not use the name of the conversation:\n%s", user)
		}
	})

	t.Run("picture", func(t *testing.T) {
		env, bob := seed(t)
		msg := env.message(bob, "")
		job := env.job(msg, chatprompt.ChimeMessage, presence.ChimeModeOften)
		job.sentAt, job.media, job.mediaKind, job.caption, job.hasText = msg.Date, &chatMediaRef{Kind: chatMediaImage}, "photo", "my soup", true
		entries, err := chatChimeEntries(context.Background(), env.rc, job)
		if err != nil {
			t.Fatal(err)
		}
		user := chatChimeRequestWithMedia(context.Background(), job, entries, nil, chatDownloadedMedia{}).User
		wantConversation(t, user, want...)
		if !strings.Contains(user, "\nBob #2: [photo] my soup") {
			t.Errorf("the trigger does not use the name of the conversation:\n%s", user)
		}
	})
}

// TestNumberedNamesStayInThePrompt: the numbers that tell two people of one name apart are the request's own; the
// members read the plain name.
func TestNumberedNamesStayInThePrompt(t *testing.T) {
	t.Run("a reply", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		bob, other := env.member("Bob"), env.member("Bob")
		timelineLog(t, env, bob, 2*time.Minute, chatLogEntry{Text: "tea is better"})
		timelineLog(t, env, other, time.Minute, chatLogEntry{Text: "coffee is better"})
		env.provider.script(chatAnswerText("Bob #2, Bob #1 is right. Not room #2, nor Bob #3."), chatAnswerText("Fine."))
		if user := env.asks(other, "who is right?"); !strings.Contains(user, "Bob #1: tea is better") {
			t.Fatalf("the request has no numbered names:\n%s", user)
		}
		const want = "Bob, Bob is right. Not room #2, nor Bob #3."
		if got := env.sends(); len(got) != 1 || got[0] != want {
			t.Errorf("sent = %q, want %q", got, want)
		}
		if user := env.asks(other, "sure?"); !strings.Contains(user, chatprompt.BotName+": "+want) {
			t.Errorf("the transcript keeps the numbers:\n%s", user)
		}
	})

	for name, answer := range map[string]string{
		"a chime-in":              `{"score":5,"say":"Bob \"B\" #2, ask Bob \"B\" #1."}`,
		"a chime-in's line break": `{"score":5,"say":"Hm.\nBob \"B\" #2, ask Bob \"B\" #1."}`,
		"a chime-in with escapes": `{"score":5,"say":"\u0042ob \"B\" #2, ask \u0042ob \"B\" #1."}`,
	} {
		t.Run(name, func(t *testing.T) {
			env := newChimeEnv(t, presence.ChimeModeOften)
			bob, other := env.member(`Bob "B"`), env.member(`Bob "B"`)
			timelineLog(t, env.chatEnv, other, 20*time.Minute, chatLogEntry{Text: "news"})
			env.provider.script(chatAnswerText(answer))
			const trigger = "does anybody know a good soup"
			msg := env.message(bob, trigger)
			msg.MessageId = timelineLog(t, env.chatEnv, bob, 0, chatLogEntry{Text: trigger})
			chatChimeProcessJob(env.job(msg, chatprompt.ChimeMessage, presence.ChimeModeOften))
			if got := env.sends(); len(got) != 1 || !strings.HasSuffix(got[0], `Bob "B", ask Bob "B".`) {
				t.Errorf("sent = %q", got)
			}
		})
	}
}

func TestChatPlainNames(t *testing.T) {
	numbered := map[string]string{"Bob #1": "Bob", "Bob #2": "Bob", "Bob #2 #2": "Bob #2", "Оля #10": "Оля"}
	for text, want := range map[string]string{
		"Bob #1 and Bob #2":           "Bob and Bob",
		"Bob #2 #2 knows":             "Bob #2 knows",
		"(Bob #1)":                    "(Bob)",
		"Bob #1's idea, Оля #10?":     "Bob's idea, Оля?",
		"Bob #12, Bob #1st, McBob #1": "Bob #12, Bob #1st, McBob #1",
		"Оля #1 and #10":              "Оля #1 and #10",
		"bob #1":                      "bob #1",
		"":                            "",
	} {
		if got := chatPlainNames(text, numbered); got != want {
			t.Errorf("chatPlainNames(%q) = %q, want %q", text, got, want)
		}
	}
	if got := chatPlainNames("Bob #1", nil); got != "Bob #1" {
		t.Errorf("with no numbered name = %q", got)
	}
}

const unshownAnswers = "Your own older replies are not shown here; earlier questions to you were already dealt with."

// TestChatTimelineUnshownAnswers holds that a question to the bot whose answer is not shown is marked as dealt
// with, once, at the head of the conversation, and that nothing else brings that sentence.
func TestChatTimelineUnshownAnswers(t *testing.T) {
	ask := func(env *chatEnv) string { return "@" + env.bot.Username + " when do we eat?" }
	const header = "[Recent conversation in this topic, oldest first]\n" + unshownAnswers + "\n"

	t.Run("no answer shown", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		ann := env.member("Ann")
		timelineLog(t, env, ann, 5*time.Hour, chatLogEntry{Text: ask(env)})
		if user := env.asks(ann, "well?"); !strings.Contains(user, header) || strings.Count(user, unshownAnswers) != 1 {
			t.Errorf("no sentence at the head:\n%s", user)
		}
	})

	t.Run("three hours old", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		ann := env.member("Ann")
		timelineLog(t, env, ann, 3*time.Hour, chatLogEntry{Text: ask(env)})
		if user := env.asks(ann, "well?"); !strings.Contains(user, header) {
			t.Errorf("no sentence at the head:\n%s", user)
		}
	})

	t.Run("the question being answered", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		ann := env.member("Ann")
		asked := timelineLog(t, env, ann, time.Hour, chatLogEntry{Text: ask(env)})
		again := env.mention(ann, "?")
		again.ReplyToMessage = &gotgbot.Message{MessageId: asked, Date: again.Date - 3600, Chat: again.Chat, From: ann, Text: ask(env)}
		env.deliver(again)
		if user := env.lastUser(); !strings.Contains(user, "when do we eat?") || strings.Contains(user, unshownAnswers) {
			t.Errorf("the sentence is in the request:\n%s", user)
		}
	})

	t.Run("older than every shown answer", func(t *testing.T) {
		env := newChatTimelineEnv(t)
		ann := env.member("Ann")
		timelineLog(t, env, ann, 5*time.Hour, chatLogEntry{Text: ask(env)})
		asked := timelineLog(t, env, ann, time.Hour, chatLogEntry{Text: ask(env)})
		timelineBot(t, env, time.Hour, 0, chatHistoryEntry{Text: "At noon.", ReplyTo: asked})
		if user := env.asks(ann, "well?"); !strings.Contains(user, header) {
			t.Errorf("no sentence at the head:\n%s", user)
		}
	})

	for name, seed := range map[string]func(env *chatEnv, ann *gotgbot.User){
		"answered": func(env *chatEnv, ann *gotgbot.User) {
			asked := timelineLog(t, env, ann, time.Hour, chatLogEntry{Text: ask(env)})
			timelineBot(t, env, time.Hour, 0, chatHistoryEntry{Text: "At noon.", ReplyTo: asked})
		},
		"asked a minute ago": func(env *chatEnv, ann *gotgbot.User) {
			timelineLog(t, env, ann, time.Minute, chatLogEntry{Text: ask(env)})
		},
		"nothing asked of the bot": func(env *chatEnv, ann *gotgbot.User) {
			timelineLog(t, env, ann, time.Hour, chatLogEntry{Text: "lunch?"})
		},
		"Room context off": func(env *chatEnv, ann *gotgbot.User) {
			env.asks(ann, "hello")
			if err := presence.SetAmbientContext(context.Background(), env.chatID, false, 1); err != nil {
				t.Fatal(err)
			}
			cut := timelineBot(t, env, 0, 0, chatHistoryEntry{Text: "The old loop."})
			if err := chatRememberReboot(context.Background(), env.rc, env.chatID, 0, cut); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := newChatTimelineEnv(t)
			ann := env.member("Ann")
			seed(env, ann)
			if user := env.asks(ann, "well?"); strings.Contains(user, unshownAnswers) {
				t.Errorf("the sentence is in the request:\n%s", user)
			}
		})
	}
}

// TestChatTimelineFeatherless holds the smaller window of a provider whose models may have little context.
func TestChatTimelineFeatherless(t *testing.T) {
	for name, c := range map[string]struct {
		text        string
		lines, most int
	}{
		"forty lines":    {"hm", 40, 8000},
		"eight thousand": {strings.Repeat("ї", 390), 20, 8000},
	} {
		t.Run(name, func(t *testing.T) {
			env := newChatTimelineEnv(t)
			if err := chatconv.SetProvider(context.Background(), env.chatID, chatconv.ProviderFeatherless, 1); err != nil {
				t.Fatal(err)
			}
			ann, bob := env.member("Ann"), env.member("Bob")
			for range 60 {
				timelineLog(t, env, bob, time.Minute, chatLogEntry{Text: c.text})
			}
			conversation := chatConversationOf(env.asks(ann, "well?"))
			if got := strings.Count(conversation, "Bob: "); got != c.lines || len([]rune(conversation)) > c.most+c.lines*2 {
				t.Errorf("%d lines of %d characters, want %d under %d", got, len([]rune(conversation)), c.lines, c.most)
			}
		})
	}
}
