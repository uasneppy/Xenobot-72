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
		morn bool
	}
	quiet := func(span time.Duration) want { return want{kind: chatPhraseQuiet, span: span} }
	morning := want{kind: chatPhraseQuiet, morn: true}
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
		// The Ukrainian and Russian words can only be an order, so a question mark after them asks for a nod.
		"запам'ятай, що я веган, добре?":            remember("я веган"),
		"Запам’ятай, що я веган. Добре?) 🙏":         remember("я веган"),
		"запомни, что я веган, хорошо?":             remember("я веган"),
		"запам'ятай, що я не їм глютен?":            remember("я не їм глютен?"),
		"запам'ятай мій фільм «Quo vadis?»":         remember("мій фільм «Quo vadis?»"),
		"запам'ятай, що коли я сплю, я не тут, ок?": remember("коли я сплю, я не тут"),
		"запам'ятай, що я веган, добре ?":           remember("я веган"),
		"запам'ятай це, добре?":                     remember(""),
		"запам'ятай це?":                            remember(""), // nothing to save, not the note "це?"
		"запомни?":                                  remember(""),
		"запам'ятай, як мене звати?":                {},
		"запам'ятай, чи я веган?":                   {},
		"запомни, где я живу?":                      {},
		// A question and a reminiscence are talk.
		"remember me?":             {},
		"remember when we met":     {},
		"recuerda cuando llegaste": {},
		"remember I am vegan, ok?": {},
		"запам'ятав, що я веган?":  {},
		"remembering is hard":      {},
		"запам'ятайка моя":         {},
		"я запам'ятай":             {},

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
		// The time in words.
		"помовч п'ять хвилин":                 quiet(5 * time.Minute),
		"помовч на дві години, будь ласка":    quiet(2 * time.Hour),
		"помовч дванадцять годин":             quiet(12 * time.Hour),
		"помовч два дні":                      quiet(48 * time.Hour),
		"помовч півгодини":                    quiet(30 * time.Minute),
		"помовч на пів години":                quiet(30 * time.Minute),
		"помовч півтори години":               quiet(90 * time.Minute),
		"помовч на годину з половиною":        quiet(90 * time.Minute),
		"помовч дві з половиною години":       quiet(150 * time.Minute),
		"помолчи полчаса":                     quiet(30 * time.Minute),
		"помолчи пять минут":                  quiet(5 * time.Minute),
		"помолчи полтора часа":                quiet(90 * time.Minute),
		"помолчи час с половиной":             quiet(90 * time.Minute),
		"помолчи на одиннадцать дней":         quiet(-1),
		"be quiet for two hours":              quiet(2 * time.Hour),
		"be quiet for half an hour":           quiet(30 * time.Minute),
		"be quiet for an hour and a half":     quiet(90 * time.Minute),
		"be quiet for one and a half hours":   quiet(90 * time.Minute),
		"be quiet for a day and a half":       quiet(36 * time.Hour),
		"be quiet for half a minute":          quiet(-1),
		"be quiet 99999999999999999999 weeks": quiet(-1),
		"помовч до ранку":                     morning,
		"помовч до завтра, будь ласка":        morning,
		"помолчи до утра":                     morning,
		"помолчи до завтра":                   morning,
		"be quiet until morning":              morning,
		"be quiet till the morning please":    morning,
		"be quiet until tomorrow":             morning,
		"tais-toi, s'il te plaît":             quiet(chatQuietDefault),
		"помовч дві":                          {},
		"помовч п'ять разів":                  {},
		"помовч половину":                     {},
		"помовч годину дві":                   {},
		"помовч, до ранку далеко":             {},
		"be quiet until Friday":               {},
		"be quiet and a half":                 {},
		"мовчання золото":                     {},
		"quietly, what is tempe":              {},
		"привіт":                              {},
		"":                                    {},

		// Bigger numbers, a half with a point or a comma, and a unit before its number: about that long.
		"помовч п'ятнадцять хвилин":         quiet(15 * time.Minute),
		"помовч на двадцять хвилин":         quiet(20 * time.Minute),
		"помолчи двадцать минут":            quiet(20 * time.Minute),
		"помолчи пятнадцать минут":          quiet(15 * time.Minute),
		"помовч тридцять хвилин":            quiet(30 * time.Minute),
		"помолчи тридцать минут":            quiet(30 * time.Minute),
		"помовч сорок п'ять хвилин":         quiet(45 * time.Minute),
		"помолчи минут сорок":               quiet(40 * time.Minute),
		"be quiet for forty-five minutes":   quiet(45 * time.Minute),
		"be quiet for twenty minutes":       quiet(20 * time.Minute),
		"помолчи часа два":                  quiet(2 * time.Hour),
		"помовч години на дві":              quiet(2 * time.Hour),
		"помовч хвилин десять":              quiet(10 * time.Minute),
		"помолчи часа на полтора":           quiet(90 * time.Minute),
		"помовч двадцять одну хвилину":      quiet(21 * time.Minute),
		"помовч 1.5 години":                 quiet(90 * time.Minute),
		"помовч 1,5 год":                    quiet(90 * time.Minute),
		"помолчи 2,5 часа":                  quiet(150 * time.Minute),
		"be quiet for 1.5 hours":            quiet(90 * time.Minute),
		"помовч до завтрашнього ранку":      morning,
		"помолчи до завтрашнего утра":       morning,
		"помовч сорок разів":                {},
		"помовч двадцять":                   {},
		"помолчи час два":                   {}, // an hour or two
		"помовч години":                     quiet(time.Hour),
		"помовч 1.5":                        {},
		"помовч 1.25 години":                {},
		"be quiet, version 1.5 hours later": {},
		"помовч п'ять двадцять хвилин":      {},
		"помовч двадцять двадцять хвилин":   {},

		// A nod and a smile change nothing.
		"помовч, добре?":            quiet(chatQuietDefault),
		"be quiet, ok? 🙏":           quiet(chatQuietDefault),
		"помовч 🤫":                  quiet(chatQuietDefault),
		"помовч до завтра, гаразд?": morning,
		"помолчи полчасика":         quiet(30 * time.Minute),
		"silêncio um minutinho":     quiet(time.Minute),
		// A person's name is no unit of time, whatever it begins with.
		"помовч, Денисе":   {},
		"be quiet, James":  {},
		"be quiet, Diana":  {},
		"cállate, Horacio": {},
		"помолчи полгода":  {}, // half a year, not half an hour
	} {
		got := chatPhraseOf(text)
		if got.kind != w.kind || got.fact != w.fact || got.span != w.span || got.morning != w.morn {
			t.Errorf("chatPhraseOf(%q) = %+v, want %+v", text, got, w)
		}
	}
}

// TestChatFactDigits: a fact may hold times, dates and years; everything else with seven digits may be a phone number.
func TestChatFactDigits(t *testing.T) {
	for fact, want := range map[string]int{
		"працюю з 9:00 до 18:00":                       0,
		"працюю 9.00-18.30":                            0,
		"працюю 9:00 – 18:30, обід 13:00":              0,
		"народилась 12.10.1999 о 18:30":                0,
		"born 2026-12-23, wedding 31/12":               0,
		"born 12/31/1999":                              0,
		"born on 1-2-1999":                             0,
		"вчилась 2001-2006, переїхала у 2010 і 2014":   0,
		"день народження 05.03":                        0,
		"з 1999р. по 2004р.":                           0,
		"народився 12.10.1999 (27 років)":              2,
		"таблетки 2026-12-23 09:00 2 штуки":            1,
		"у шлюбі з 12.10.2015 - 11 років":              2,
		"двоє дітей, 7 і 12 років":                     3,
		"мій номер 067 123 45 67":                      10,
		"мій номер 067.123.45.67":                      10,
		"мій номер 067-12-10-19":                       9,
		"мій номер 12.10.19.45":                        8,
		"мій номер 12-10-19-45":                        8,
		"мій номер 050 12.11.10":                       9,
		"мій номер (050) 12.11 19.45":                  11,
		"мій номер +38 050 1999 12.10":                 13,
		"мій номер 050 12.10.1999 123 45 67":           10,
		"рахунок 1999.2001.2003":                       12,
		"карта 4149 1999 2001 2003":                    16,
		"о 29:00 і 12:75 нічого немає, 45.10.1999 теж": 16,
		"код 12101999":                                 8,
	} {
		if got := chatFactDigits(fact); got != want {
			t.Errorf("chatFactDigits(%q) = %d, want %d", fact, got, want)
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
		{name: "times and a date are no phone number", fact: "народилась 12.10.1999, працюю з 9:00 до 18:30", key: saved,
			notes: chatRememberPinned("народилась 12.10.1999, працюю з 9:00 до 18:30")},
		{name: "a phone number written like a date", fact: "мій номер 067.12.10.1999", key: "remember_refused"},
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

// TestChatRememberAudience: a note is read only when the bot answers its member, so both doors are open to those the
// owner lets talk to the bot and silent for everybody else. /memories and /forgetme stay open to all.
func TestChatRememberAudience(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		audience     int
		fails, saved bool
	}{
		{name: "a member where everyone may talk", status: gotgbot.ChatMemberStatusMember, audience: chatconv.AudienceEveryone, saved: true},
		{name: "a member where admins may", status: gotgbot.ChatMemberStatusMember, audience: chatconv.AudienceAdminsOnly},
		{name: "an admin where admins may", status: gotgbot.ChatMemberStatusAdministrator, audience: chatconv.AudienceAdminsOnly, saved: true},
		{name: "an admin where the owner may", status: gotgbot.ChatMemberStatusAdministrator, audience: chatconv.AudienceOwnerOnly},
		{name: "a role that cannot be read", status: gotgbot.ChatMemberStatusAdministrator, audience: chatconv.AudienceAdminsOnly, fails: true},
	} {
		for _, door := range []string{"command", "mention"} {
			t.Run(tc.name+" by "+door, func(t *testing.T) {
				env := newChatMemoryEnv(t)
				if err := chatconv.SetAudience(context.Background(), env.chatID, tc.audience, 1); err != nil {
					t.Fatal(err)
				}
				kate := env.member("Kate")
				env.fake.setStatus(kate.Id, tc.status)
				if tc.fails {
					chatSwap(t, &chatLiveMemberRole, func(context.Context, *gotgbot.Bot, int64, int64) (chatMemberRole, error) {
						return chatRoleNone, errors.New("timeout")
					})
				}
				msg := env.mention(kate, "запам'ятай, що я веган")
				if door == "command" {
					msg = env.commandMessage(kate, "/remember я веган", nil)
				}
				env.deliver(msg)
				if got := chatMemoryNotes(t, env.chatID, kate.Id); (len(got) == 1) != tc.saved {
					t.Errorf("notes = %q, want saved = %v", got, tc.saved)
				}
				if got := env.sends(); (len(got) == 1) != tc.saved {
					t.Errorf("answers = %q, want one only when it was saved", got)
				}
				if calls := env.provider.calls(); len(calls) != 0 {
					t.Errorf("%d provider calls, want none", len(calls))
				}
				if !tc.saved {
					env.deliver(env.commandMessage(kate, "/forgetme", nil))
					if got := env.sends(); len(got) != 1 {
						t.Errorf("/forgetme = %q, want an answer", got)
					}
				}
			})
		}
	}
}

// TestChatRememberConversation: the next reply knows the exchange and the note.
func TestChatRememberConversation(t *testing.T) {
	env := newChatMemoryEnv(t)
	kate := env.member("Kate")
	asked := env.mention(kate, "запам'ятай, що я веган")
	env.deliver(asked)
	// The lines carry who said them and what they answer, as every other exchange: names and /forgetme rest on it.
	if said := chatReadHistoryEntries(context.Background(), env.rc, env.chatID); len(said) != 2 ||
		said[0].UserID != kate.Id || said[0].At != asked.Date || said[1].Role != "b" || said[1].ReplyTo != asked.MessageId {
		t.Errorf("transcript = %+v", said)
	}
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
