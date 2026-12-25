//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
)

// newCommandJudgeEnv is the AI filter's environment (its provider calls everything spam) with the
// judging modules and /id and /rules, in the order the bot loads them.
func newCommandJudgeEnv(t *testing.T) *correctEnv {
	t.Helper()
	e := newCorrectEnv(t)
	e.mode(t, aispam.ModeOff)
	LoadMisc(e.dispatcher)
	LoadUsers(e.dispatcher)
	LoadLocks(e.dispatcher)
	LoadAntiflood(e.dispatcher)
	LoadRules(e.dispatcher)
	LoadBlacklists(e.dispatcher)
	LoadPin(e.dispatcher)
	LoadCommandJudge(e.dispatcher)
	lockGoldenCleanup(t, e.chat.Id)
	t.Cleanup(func() { antifloodModule.syncHelperMap.Clear() })
	return e
}

func commandOf(text string) gotgbot.Message {
	var msg gotgbot.Message
	commandMessage(text)(&msg)
	return msg
}

// answers is how many messages the bot sent to the group.
func (e *correctEnv) answers() int { return len(e.callsTo("sendMessage", e.chat.Id)) }

func (e *correctEnv) lock(t *testing.T, kinds ...string) {
	t.Helper()
	for _, kind := range kinds {
		if err := locks.UpdateLock(e.chat.Id, kind, true); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCommandTextIsJudged(t *testing.T) {
	word := func(t *testing.T, e *correctEnv) {
		if err := blacklists.AddBlacklistContext(context.Background(), e.chat.Id, "casino", "none"); err != nil {
			t.Fatal(err)
		}
	}
	link := func(text, url string) gotgbot.Message {
		msg := commandOf(text)
		msg.Entities = append(msg.Entities, gotgbot.MessageEntity{
			Type: "url", Offset: int64(strings.Index(text, url)), Length: int64(len(url)),
		})
		return msg
	}
	photo := commandOf("/id casino")
	photo.Caption, photo.Text, photo.CaptionEntities, photo.Entities = photo.Text, "", photo.Entities, nil
	photo.Photo = []gotgbot.PhotoSize{{FileId: "f", FileUniqueId: "u"}}
	forward := commandOf("/rules hi")
	forward.ForwardOrigin = gotgbot.MessageOriginHiddenUser{}

	for name, tc := range map[string]struct {
		set func(*testing.T, *correctEnv)
		msg gotgbot.Message
	}{
		"blacklist":          {word, commandOf("/id best casino in town")},
		"blacklist, caption": {word, photo},
		"url lock":           {func(t *testing.T, e *correctEnv) { e.lock(t, "url") }, link("/rules buy at https://spam.example", "https://spam.example")},
		"messages lock, link": {func(t *testing.T, e *correctEnv) { e.lock(t, "messages") },
			link("/rules buy at https://spam.example", "https://spam.example")},
		"forward lock":  {func(t *testing.T, e *correctEnv) { e.lock(t, "forward") }, forward},
		"photo lock":    {func(t *testing.T, e *correctEnv) { e.lock(t, "photo") }, photo},
		"group mark":    {func(t *testing.T, e *correctEnv) { e.markBad(t, "/rules "+markedText) }, commandOf("/rules " + markedText)},
		"AI filter":     {func(t *testing.T, e *correctEnv) { e.mode(t, aispam.ModeOn) }, commandOf("/id best casino in town")},
		"admin command": {word, commandOf("/setflood casino")},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCommandJudgeEnv(t)
			tc.set(t, e)
			before := e.answers()
			id := e.post(t, tc.msg, false)
			if !e.wasDeleted(id) {
				t.Fatal("the message stayed")
			}
			// The AI filter answers after the update, so only it lets the command run.
			if ran := e.answers() != before; ran && name != "AI filter" && name != "group mark" {
				t.Errorf("the command of a removed message ran")
			}
			if n := len(e.callsTo("deleteMessage", e.chat.Id)); n > 1 && !strings.Contains(name, "messages lock") {
				t.Errorf("deleted %d times, want once", n)
			}
		})
	}
}

func TestCommandNewcomerRule(t *testing.T) {
	e := newCommandJudgeEnv(t)
	if _, err := newcomers.Set(context.Background(), e.chat.Id, 1, func(s *newcomers.Settings) {
		s.NoLinks = true
	}); err != nil {
		t.Fatal(err)
	}
	newcomerJoined(e.chat.Id, e.chat.Type, e.member, time.Now())
	if id := e.post(t, commandOf("/id"), false); e.wasDeleted(id) {
		t.Error("a newcomer's bare command was removed")
	}
	if id := e.post(t, commandOf("/id join t.me/spam"), false); !e.wasDeleted(id) {
		t.Error("a newcomer's link after a command stayed")
	}
}

// TestCommandsStillWork: rules that would hit any command, or its name, spare a member's plain
// command, and nobody the rules spare is judged.
func TestCommandsStillWork(t *testing.T) {
	e := newCommandJudgeEnv(t)
	mreqSwap(t, &lookupCommandUserCooldown, 0) // one member sends several commands at once
	e.botSite.client.responses["getChatAdministrators"] = fmt.Appendf(nil,
		`[{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"Xenobot-72"},"can_delete_messages":true},%s]`,
		lockdownAdminJSON(e.admin.Id, true, false))
	e.mode(t, aispam.ModeOn)
	e.lock(t, "messages", "all", "url")
	for _, listed := range []string{"id", "rules", "casino"} {
		if err := blacklists.AddBlacklistContext(context.Background(), e.chat.Id, listed, "none"); err != nil {
			t.Fatal(err)
		}
	}
	for _, text := range []string{"/id", "/rules", "/rules@" + e.bot.Username, "/ID"} {
		before, asked := e.answers(), e.asked.Load()
		id := e.post(t, commandOf(text), false)
		if e.wasDeleted(id) || e.answers() != before+1 {
			t.Errorf("%s: deleted %v, %d answers, want an answered command", text, e.wasDeleted(id), e.answers()-before)
		}
		if e.asked.Load() != asked {
			t.Errorf("%s was sent to the provider", text)
		}
	}
	// With words after it, the locks on all messages still spare it.
	e.mode(t, aispam.ModeOff)
	if id := e.post(t, commandOf("/id @someone why"), false); e.wasDeleted(id) {
		t.Error("a command with a reason was removed by a lock on messages")
	}
	// A listed name of a command is not a word of the message, whatever follows it.
	if id := e.post(t, commandOf("/id hello"), false); e.wasDeleted(id) {
		t.Error("the command's own name met the blacklist")
	}

	msg := commandOf("/id casino")
	msg.From = &e.admin
	if id := e.post(t, msg, false); e.wasDeleted(id) {
		t.Error("an administrator's command was removed")
	}
	if err := approvals.AddApprovedUser(e.chat.Id, e.member.Id, e.admin.Id, ""); err != nil {
		t.Fatal(err)
	}
	if id := e.post(t, commandOf("/id casino"), false); e.wasDeleted(id) {
		t.Error("an approved member's command was removed")
	}
}

// TestCommandsCountForAntiflood: a command counts once, also /pin, whose handler sits after antiflood.
func TestCommandsCountForAntiflood(t *testing.T) {
	for _, command := range []string{"/id", "/id x", "/pin"} {
		t.Run(command, func(t *testing.T) {
			e := newCommandJudgeEnv(t)
			if err := antiflood.SetFlood(e.chat.Id, 3); err != nil {
				t.Fatal(err)
			}
			if err := antiflood.SetFloodMode(e.chat.Id, "mute"); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				e.post(t, commandOf(command), false)
			}
			if n := len(e.callsTo("restrictChatMember", e.chat.Id)); n != 0 {
				t.Fatalf("muted after 3 commands with a limit of 3: counted twice")
			}
			id := e.post(t, commandOf(command), false)
			if n := len(e.callsTo("restrictChatMember", e.chat.Id)); n != 1 || !e.wasDeleted(id) {
				t.Fatalf("fourth command: %d mutes, deleted %v", n, e.wasDeleted(id))
			}
		})
	}
}

// TestCommandEditIsJudged: an edit into a command with spam behind it is no way round the filter.
func TestCommandEditIsJudged(t *testing.T) {
	e := newCommandJudgeEnv(t)
	e.mode(t, aispam.ModeOn)
	if id := e.post(t, commandOf("/id"), true); e.wasDeleted(id) {
		t.Error("an edit into a bare command was removed")
	}
	if id := e.post(t, commandOf("/id best casino in town"), true); !e.wasDeleted(id) {
		t.Error("an edit into a command with spam stayed")
	}
}

func TestCommandIsBare(t *testing.T) {
	bare := func(set func(*gotgbot.Message), text string) bool {
		msg := commandOf(text)
		if set != nil {
			set(&msg)
		}
		return commandIsBare(&msg)
	}
	for text, want := range map[string]bool{"/id": true, "/id@xenobot \n": true, "/id x": false, "/id\nx": false} {
		if got := bare(nil, text); got != want {
			t.Errorf("%q: bare = %v", text, got)
		}
	}
	for name, set := range map[string]func(*gotgbot.Message){
		"hidden link": func(m *gotgbot.Message) {
			m.Entities = append(m.Entities, gotgbot.MessageEntity{Type: "text_link", Length: 3, Url: "https://x.example"})
		},
		"forward": func(m *gotgbot.Message) { m.ForwardOrigin = gotgbot.MessageOriginHiddenUser{} },
		"photo": func(m *gotgbot.Message) {
			m.Caption, m.Text, m.Photo = m.Text, "", []gotgbot.PhotoSize{{}}
		},
		"button": func(m *gotgbot.Message) {
			m.ReplyMarkup = &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{{Text: "go", Url: "https://x.example"}}}}
		},
	} {
		if bare(set, "/id") {
			t.Errorf("%s: called bare", name)
		}
	}
}

// TestCommandCopiesAreCounted: the repeat rule sees the text behind a command.
func TestCommandCopiesAreCounted(t *testing.T) {
	e := newCommandJudgeEnv(t)
	if _, err := newcomers.Set(context.Background(), e.chat.Id, 1, func(s *newcomers.Settings) {
		s.RepeatAction = newcomers.RepeatDelete
	}); err != nil {
		t.Fatal(err)
	}
	for range repeatCopies {
		e.post(t, commandOf("/id write me about the investment offer"), false)
	}
	calls := fmt.Sprint(len(e.callsTo("deleteMessages", e.chat.Id)) + len(e.callsTo("deleteMessage", e.chat.Id)))
	if calls == "0" {
		t.Error("the third copy behind a command removed nothing")
	}
}
