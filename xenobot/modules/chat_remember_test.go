//go:build testtools

package modules

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// TestChatPhraseOf holds the fixed words the bot answers without a model, and what must stay ordinary talk.
func TestChatPhraseOf(t *testing.T) {
	type want struct {
		kind chatPhraseKind
		fact string
		span time.Duration
	}
	quiet := func(span time.Duration) want { return want{kind: chatPhraseQuiet, span: span} }
	remember := func(fact string) want { return want{kind: chatPhraseRemember, fact: fact} }
	for text, w := range map[string]want{
		"запам'ятай, що я веган":         remember("я веган"),
		"Запам’ятай: мене звати Катя":    remember("мене звати Катя"),
		"ЗАПАМʼЯТАЙ у мене два коти":     remember("у мене два коти"),
		"запамятай — я з Львова":         remember("я з Львова"),
		"запомни, что я веган":           remember("я веган"),
		"remember that I don't eat pork": remember("I don't eat pork"),
		"Remember: my name is Kate":      remember("my name is Kate"),
		"recuerda que soy vegano":        remember("soy vegano"),
		"souviens-toi que je suis végan": remember("je suis végan"),
		"lembre-se que sou vegano":       remember("sou vegano"),
		"ingat bahwa saya vegan":         remember("saya vegan"),
		"याद रखो कि मैं शाकाहारी हूँ":    remember("मैं शाकाहारी हूँ"),
		// A polite word may stand first, and the signs around the fact are not part of it.
		"please remember that I am vegan":    remember("I am vegan"),
		"Будь ласка, запам'ятай, що я веган": remember("я веган"),
		"запам'ятай:\nщо я веган":            remember("я веган"),
		"запам'ятай, що я веган, ":           remember("я веган"),
		// "This" points at what follows a sign; anywhere else it is a word of the fact.
		"запам'ятай це: я веган":                  remember("я веган"),
		"remember this - I don't eat pork":        remember("I don't eat pork"),
		"remember this is my last year at school": remember("this is my last year at school"),
		"запам'ятай, це моя дружина Оля":          remember("це моя дружина Оля"),
		// The word alone has nothing to save, and neither does "this": the answer says how to write it.
		"запам'ятай":     remember(""),
		"запам'ятай це":  remember(""),
		"remember this!": remember(""),
		// A question and a reminiscence are talk.
		"remember me?":             {},
		"remember when we met":     {},
		"recuerda cuando llegaste": {},
		"запам'ятай, що я веган, добре?": {},
		"remembering is hard": {},
		"запам'ятайка моя":    {},
		"я запам'ятай":        {},

		"помовч":                       quiet(chatQuietDefault),
		"Помовч, будь ласка!":          quiet(chatQuietDefault),
		"помовч 6h":                    quiet(6 * time.Hour),
		"помовч на 2 години":           quiet(2 * time.Hour),
		"помовч 6год":                  quiet(6 * time.Hour),
		"помовч 30хв":                  quiet(30 * time.Minute),
		"помолчи 2ч":                   quiet(2 * time.Hour),
		"помовч 2 г":                   quiet(2 * time.Hour),
		"be quiet for 30min":           quiet(30 * time.Minute),
		"be quiet for 2 hrs":           quiet(2 * time.Hour),
		"please be quiet":              quiet(chatQuietDefault),
		"Будь ласка, помовч годину":    quiet(time.Hour),
		"трохи помовч":                 quiet(chatQuietDefault),
		"помовч 30":                    {},
		"be quiet hour 2":              {},
		"не мовчи":                     {},
		"помовчи 30 хвилин":            quiet(30 * time.Minute),
		"помовч годину":                quiet(time.Hour),
		"помолчи 3 дня":                quiet(3 * 24 * time.Hour),
		"be quiet":                     quiet(chatQuietDefault),
		"Be quiet for 2 hours, please": quiet(2 * time.Hour),
		"be quiet for a week":          quiet(7 * 24 * time.Hour),
		"cállate por favor":            quiet(chatQuietDefault),
		"tais-toi 1 heure":             quiet(time.Hour),
		"fica quieto":                  quiet(chatQuietDefault),
		"diam 2 minggu":                quiet(-1), // out of bounds: the answer names them
		"चुप रहो":                      quiet(chatQuietDefault),
		"помовч 0h":                    quiet(-1),
		"помовч про політику":          {},
		"мовчання золото":              {},
		"quietly, what is tempe":       {},
		"привіт":                       {},
		"":                             {},
	} {
		got := chatPhraseOf(text)
		if got.kind != w.kind || got.fact != w.fact || got.span != w.span {
			t.Errorf("chatPhraseOf(%q) = %+v, want %+v", text, got, w)
		}
	}
}

// chatRememberPinned is the notes a member asked for, as they are stored.
func chatRememberPinned(facts ...string) []string {
	out := make([]string, 0, len(facts))
	for _, fact := range facts {
		out = append(out, chatNotePin+fact)
	}
	return out
}

// TestChatRemember: /remember and an addressed "remember" save the sender's own words to their notes of this
// group with no model, and the answer says what really happened.
func TestChatRemember(t *testing.T) {
	const saved, off = "remember_saved", "remember_off"
	many := make([]string, membermem.MaxNotes)
	for i := range many {
		many[i] = "note " + strconv.Itoa(i)
	}
	long := strings.Repeat("я", membermem.MaxNoteRunes)
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, env *chatEnv, userID int64)
		fact  string
		key   string
		notes []string
	}{
		{name: "a short fact is saved", fact: "я веган", key: saved, notes: chatRememberPinned("я веган")},
		{name: "the word that is dropped", fact: "що  у мене\nдва коти", key: saved, notes: chatRememberPinned("у мене два коти")},
		{name: "it joins the notes that are there", fact: "я веган", key: saved,
			setup: func(t *testing.T, env *chatEnv, userID int64) { chatMemorySeed(t, env.chatID, userID, "Has a cat") },
			notes: append([]string{"Has a cat"}, chatRememberPinned("я веган")...)},
		{name: "the same fact twice is one note", fact: "Я ВЕГАН", key: saved,
			setup: func(t *testing.T, env *chatEnv, userID int64) {
				chatMemorySeed(t, env.chatID, userID, "я веган", chatNotePin+"у мене кіт")
			},
			notes: chatRememberPinned("у мене кіт", "Я ВЕГАН")},
		{name: "memory off", fact: "я веган", key: off, setup: func(t *testing.T, env *chatEnv, _ int64) {
			if err := chatconv.SetMemoriesEnabled(context.Background(), env.chatID, false, 1); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a staff group keeps no notes", fact: "я веган", key: off, setup: func(t *testing.T, env *chatEnv, _ int64) {
			chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{ChatID: env.chatID} })
		}},
		{name: "a link", fact: "мій сайт https://example.com", key: "remember_refused"},
		{name: "a username", fact: "мій друг @someone_else", key: "remember_refused"},
		{name: "a phone number", fact: "мій номер 067 123 45 67", key: "remember_refused"},
		{name: "seven digits that are no phone number", fact: "працюю з 9:00 до 18:00", key: "remember_refused"},
		{name: "an angle bracket", fact: "люблю свого пса <3", key: "remember_refused"},
		{name: "foul language", fact: "Петро блядь", key: "remember_refused"},
		{name: "too long", fact: long, key: "remember_too_long"},
		{name: "a full list", fact: "я веган", key: "remember_full", notes: many,
			setup: func(t *testing.T, env *chatEnv, userID int64) { chatMemorySeed(t, env.chatID, userID, many...) }},
		{name: "switches unreadable", fact: "я веган", key: "remember_failed", setup: func(t *testing.T, _ *chatEnv, _ int64) {
			chatSwap(t, &chatMemorySettingsFresh, func(context.Context, int64) (chatconv.Settings, error) {
				return chatconv.Settings{}, errors.New("db down")
			})
		}},
		{name: "forgotten while it was on its way", fact: "я веган", key: "remember_failed", setup: func(t *testing.T, env *chatEnv, userID int64) {
			chatMarkForgotten(context.Background(), env.chatID, userID, time.Now().Unix()+60)
		}},
	} {
		for _, door := range []string{"command", "mention"} {
			t.Run(tc.name+" by "+door, func(t *testing.T) {
				env := newChatMemoryEnv(t)
				kate := env.member("Kate")
				if tc.setup != nil {
					tc.setup(t, env, kate.Id)
				}
				msg := env.mention(kate, "запам'ятай, "+tc.fact)
				if door == "command" {
					msg = env.commandMessage(kate, "/remember "+tc.fact, nil)
				}
				env.deliver(msg)
				want := chatRememberText(env.chatID, tc.key)
				if got := env.sends(); len(got) != 1 || want == "" || got[0] != want {
					t.Fatalf("answers = %q, want %q", got, want)
				}
				if reply := chatReplyTo(t, env.lastSend()); reply.MessageId != msg.MessageId {
					t.Errorf("the answer replies to %d, want %d", reply.MessageId, msg.MessageId)
				}
				if got := chatMemoryNotes(t, env.chatID, kate.Id); !slices.Equal(got, tc.notes) && len(got)+len(tc.notes) > 0 {
					t.Errorf("notes = %q, want %q", got, tc.notes)
				}
				if calls := env.provider.calls(); len(calls) != 0 {
					t.Errorf("%d provider calls, want none", len(calls))
				}
			})
		}
	}

	t.Run("the word alone gets the usage", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		kate := env.member("Kate")
		env.deliver(env.commandMessage(kate, "/remember", nil))
		env.deliver(env.mention(kate, "запам'ятай"))
		want := chatRememberText(env.chatID, "remember_usage")
		if got := env.sends(); !slices.Equal(got, []string{want, want}) {
			t.Errorf("answers = %q, want the usage twice", got)
		}
	})

	t.Run("conversations off", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		if err := chatconv.SetEnabled(context.Background(), env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
		kate := env.member("Kate")
		// A mention gets nothing there, whatever it says; the command says why it saved nothing.
		env.deliver(env.mention(kate, "запам'ятай, що я веган"))
		env.deliver(env.commandMessage(kate, "/remember я веган", nil))
		if got := env.sends(); !slices.Equal(got, []string{chatRememberText(env.chatID, off)}) {
			t.Errorf("answers = %q", got)
		}
	})
}

// TestChatRememberAddress: who is spoken to decides whether the words are for the bot.
func TestChatRememberAddress(t *testing.T) {
	const ask = "запам'ятай, що я веган"
	reply := func(env *chatEnv, msg *gotgbot.Message, id int64) *gotgbot.Message {
		msg.ReplyToMessage = &gotgbot.Message{MessageId: id, Chat: msg.Chat, Text: "Notice.", From: &gotgbot.User{Id: env.bot.Id, IsBot: true}}
		return msg
	}
	for _, tc := range []struct {
		name  string
		msg   func(t *testing.T, env *chatEnv, from *gotgbot.User) *gotgbot.Message
		saved bool
	}{
		{"nobody addressed", func(_ *testing.T, env *chatEnv, from *gotgbot.User) *gotgbot.Message { return env.message(from, ask) }, false},
		{"a reply to a line of the bot", func(t *testing.T, env *chatEnv, from *gotgbot.User) *gotgbot.Message {
			if err := chatRememberOwn(env.rc, env.chatID, 77); err != nil {
				t.Fatal(err)
			}
			return reply(env, env.message(from, ask), 77)
		}, true},
		{"a reply to another message of the bot", func(_ *testing.T, env *chatEnv, from *gotgbot.User) *gotgbot.Message {
			return reply(env, env.message(from, ask), 78)
		}, false},
		{"by name", func(t *testing.T, env *chatEnv, from *gotgbot.User) *gotgbot.Message {
			if err := presence.SetVocativeEnabled(context.Background(), env.chatID, true, 1); err != nil {
				t.Fatal(err)
			}
			return env.message(from, "Ксеноботе, "+ask)
		}, true},
		{"a reply to a line of the bot that begins with its name", func(t *testing.T, env *chatEnv, from *gotgbot.User) *gotgbot.Message {
			if err := chatRememberOwn(env.rc, env.chatID, 77); err != nil {
				t.Fatal(err)
			}
			return reply(env, env.message(from, "Ксеноботе, "+ask), 77)
		}, true},
		{"by name where the bot answers to none", func(_ *testing.T, env *chatEnv, from *gotgbot.User) *gotgbot.Message {
			return env.message(from, "Ксеноботе, "+ask)
		}, false},
		{"somebody else's words", func(_ *testing.T, env *chatEnv, from *gotgbot.User) *gotgbot.Message {
			msg := env.mention(from, ask)
			msg.ForwardOrigin = gotgbot.MessageOriginHiddenUser{SenderUserName: "Stranger"}
			return msg
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newChatMemoryEnv(t)
			kate := env.member("Kate")
			env.deliver(tc.msg(t, env, kate))
			if got := chatMemoryNotes(t, env.chatID, kate.Id); (len(got) == 1) != tc.saved {
				t.Errorf("notes = %q, want saved = %v", got, tc.saved)
			}
		})
	}

	t.Run("while a burst of the member is open", func(t *testing.T) {
		env := newChatIntakeEnv(t, 100*time.Millisecond, time.Second)
		if err := chatconv.SetMemoriesEnabled(context.Background(), env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = membermem.DeleteChat(context.Background(), env.chatID) })
		kate := env.member("Kate")
		env.post(env.mention(kate, "привіт"))
		env.post(env.message(kate, ask))
		chatJobs.wait()
		if got := chatMemoryNotes(t, env.chatID, kate.Id); !slices.Equal(got, chatRememberPinned("я веган")) {
			t.Errorf("notes = %q", got)
		}
		if calls := env.provider.calls(); len(calls) != 1 || !strings.Contains(calls[0].User, "[The message to answer]\nKate: привіт\n\n") {
			t.Errorf("the saved words joined the burst: %+v", calls)
		}
	})
}

// TestChatRememberConversation: the next reply knows the exchange and the note.
func TestChatRememberConversation(t *testing.T) {
	env := newChatMemoryEnv(t)
	kate := env.member("Kate")
	env.deliver(env.mention(kate, "запам'ятай, що я веган"))
	env.mr.FastForward(time.Minute)
	env.deliver(env.mention(kate, "що мені з'їсти?"))
	calls := env.provider.calls()
	if len(calls) != 1 {
		t.Fatalf("provider calls = %d", len(calls))
	}
	for _, want := range []string{"- " + chatNotePin + "я веган", "Kate: запам'ятай, що я веган", chatRememberText(env.chatID, "remember_saved")} {
		if !strings.Contains(calls[0].User, want) {
			t.Errorf("the request lacks %q:\n%s", want, calls[0].User)
		}
	}
}

// TestChatRememberSurvivesWriter: the automatic writer may rewrite or drop its own notes, never what the member
// asked the bot to remember.
func TestChatRememberSurvivesWriter(t *testing.T) {
	pinned := chatRememberPinned("у мене алергія на арахіс")
	for _, tc := range []struct{ name, answer, want string }{
		{"dropped", `{"notes":["Enjoys hiking"]}`, "Enjoys hiking|" + pinned[0]},
		{"reworded", `{"notes":["Has two cats","` + chatNotePin + `Allergic to peanuts"]}`, "Has two cats|" + pinned[0]},
		{"emptied", `{"notes":[]}`, pinned[0]},
		{"copied without its pin", `{"notes":["Has two cats","У мене алергія на арахіс"]}`, "Has two cats|" + pinned[0]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newChatMemoryEnv(t)
			kate := env.member("Kate")
			chatMemorySeed(t, env.chatID, kate.Id, append([]string{"Has a cat"}, pinned...)...)
			env.provider.script(chatAnswerText("Noted."), chatAnswerText(tc.answer))
			env.deliver(env.mention(kate, chatMemoryTalk))
			if got := strings.Join(chatMemoryNotes(t, env.chatID, kate.Id), "|"); got != tc.want {
				t.Errorf("notes = %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("a full list gives way first", func(t *testing.T) {
		auto := make([]string, membermem.MaxNotes)
		for i := range auto {
			auto[i] = "fact " + strconv.Itoa(i)
		}
		got := chatMemoryKeepPinned(append([]string{"old"}, pinned...), auto)
		if len(got) != membermem.MaxNotes || got[len(got)-1] != pinned[0] || got[0] != "fact 0" {
			t.Errorf("notes = %q", got)
		}
	})
	if !strings.HasPrefix(chatprompt.MemorySection(pinned), "[What this speaker told you") {
		t.Error("a pinned note is not shown")
	}
}
