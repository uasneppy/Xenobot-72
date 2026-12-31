//go:build testtools

package modules

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// phase52Env is one group with the blacklist, the AI spam filter, the album collector and the
// settings pages on the real dispatcher. Telegram, the text provider and the image provider are
// faked. The text provider calls spam only what holds phase52Spam.
type phase52Env struct {
	*raidAIImageEnv
	settings *settingsEnv
	owner    gotgbot.User
	replica  *settingsEnv
	judged   atomic.Int64
}

const (
	phase52Spam = "BUYNOW"
	// phase52Word is the listed word written with a Cyrillic a.
	phase52Word = "c\u0430sino"
)

func newPhase52Env(t *testing.T) *phase52Env {
	t.Helper()
	resetAISpamRuntime()
	t.Cleanup(resetAISpamRuntime)
	env := &phase52Env{raidAIImageEnv: newPictureEnv(t)}
	env.settings = &settingsEnv{lockdownEnv: env.lockdownEnv}
	chatID := env.chat.Id
	withAISpamJevServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		probability := 0.01
		if strings.Contains(string(body), phase52Spam) {
			probability = 0.99
		}
		env.judged.Add(1)
		_, _ = w.Write([]byte(aispamDecisionBody(probability, "scam")))
	})

	settingsCleanup(t, chatID)
	settingsListCleanup(t, chatID)
	settingsCatchCleanup(t, chatID)
	manualRecordsCleanup(t, chatID)
	// After the cleanups, which drop the raid settings.
	raidAIOff(t, chatID)
	env.fake.setCreator(chatID, env.admin.Id)
	env.fake.setBotRole(chatID, staffRoleAdmin)
	env.owner = env.settings.newOwner(env.chat)

	if err := blacklists.AddBlacklist(chatID, "casino"); err != nil {
		t.Fatalf("AddBlacklist: %v", err)
	}
	if err := blacklists.SetBlacklistAction(chatID, "mute"); err != nil {
		t.Fatalf("SetBlacklistAction: %v", err)
	}
	if err := aispam.SetAISpamEnabled(chatID, true); err != nil {
		t.Fatalf("SetAISpamEnabled: %v", err)
	}
	LoadSettings(env.dispatcher)
	LoadBlacklists(env.dispatcher)
	LoadAISpam(env.dispatcher)

	env.replica = env.settings.otherReplica()
	env.replica.fake.setBotRole(chatID, staffRoleAdmin)
	LoadBlacklists(env.replica.dispatcher)
	LoadAISpam(env.replica.dispatcher)

	env.turnOnWithDrawnButtons()
	return env
}

// turnOnWithDrawnButtons has the owner press the two switches as the pages draw them.
func (e *phase52Env) turnOnWithDrawnButtons() {
	e.t.Helper()
	menu := settingsBlacklistOpenMenuAs(&settingsListEnv{e.settings}, e.chat, e.owner)
	button, ok := menu.markedButton("settings_btn_bl_catch")
	if !ok {
		e.t.Fatal("the Blacklist page has no Catch disguised words switch")
	}
	menu.tap(button)

	settingsASPress(e.settings, e.owner, "a", settingsActOpen, "p", settingsPageAISpam)
	_, keyboard := e.settings.lastEdit(e.owner.Id, settingsASMsgID)
	button, ok = settingsButtonByMarker(keyboard, "settings_btn_as_checked")
	if !ok {
		e.t.Fatal("the AI spam page has no What is checked button")
	}
	e.settings.pressRaw(settingsPrivateChat(e.owner), e.owner, settingsASMsgID, button.CallbackData)
	_, keyboard = e.settings.lastEdit(e.owner.Id, settingsASMsgID)
	button, ok = settingsButtonByMarker(keyboard, "settings_btn_as_pictures")
	if !ok {
		e.t.Fatal("the AI spam page has no Delete spam pictures switch")
	}
	e.settings.pressRaw(settingsPrivateChat(e.owner), e.owner, settingsASMsgID, button.CallbackData)

	if !settingsCatchStored(e.t, e.chat.Id) {
		e.t.Fatal("Catch disguised words was not stored on")
	}
	if s, _ := settingsASStored(e.t, e.chat.Id); !s.DeleteImages {
		e.t.Fatal("Delete spam pictures was not stored on")
	}
}

func (e *phase52Env) message(from gotgbot.User, text string) gotgbot.Message {
	return gotgbot.Message{MessageId: e.updateID(), Date: time.Now().Unix(), Chat: e.chat, From: &from, Text: text}
}

// deliver runs msg through env's dispatcher, as an edit when edited, and waits for the checks.
func (e *phase52Env) deliver(env *settingsEnv, msg gotgbot.Message, edited bool) {
	e.t.Helper()
	update := &gotgbot.Update{UpdateId: e.updateID(), Message: &msg}
	if edited {
		msg.EditDate = time.Now().Unix()
		update = &gotgbot.Update{UpdateId: update.UpdateId, EditedMessage: &msg}
	}
	if err := env.dispatcher.ProcessUpdate(env.bot, update, nil); err != nil {
		e.t.Fatalf("ProcessUpdate: %v", err)
	}
	e.settleAI()
}

func (e *phase52Env) send(msg gotgbot.Message) { e.deliver(e.settings, msg, false) }
func (e *phase52Env) edit(msg gotgbot.Message) { e.deliver(e.settings, msg, true) }

// phase52Counts is what both replicas did so far: messages deleted, members muted and texts judged.
type phase52Counts struct{ deleted, muted, judged int }

func (e *phase52Env) counts() phase52Counts {
	replica := &raidAIImageEnv{lockdownEnv: e.replica.lockdownEnv}
	return phase52Counts{
		deleted: len(e.deletedIDs()) + len(replica.deletedIDs()),
		muted:   len(e.calls("restrictChatMember")) + len(replica.calls("restrictChatMember")),
		judged:  int(e.judged.Load()),
	}
}

func TestPhase52EndToEnd(t *testing.T) {
	env := newPhase52Env(t)
	newMember := func() gotgbot.User { return env.newJoiner("Member") }
	album := func(from gotgbot.User, caption string) {
		for _, c := range []string{"", "", caption} {
			msg := env.message(from, "")
			msg.MediaGroupId, msg.Caption = "p52-"+from.FirstName, c
			msg.Photo = photoNamed("p52album")
			env.send(msg)
		}
	}
	quoting := func(quoted string) gotgbot.Message {
		msg := env.message(newMember(), "look")
		msg.Quote = &gotgbot.TextQuote{Text: quoted}
		msg.ExternalReply = &gotgbot.ExternalReplyInfo{Origin: channelOrigin(uniqueModuleChatID())}
		return msg
	}
	channelPost := func(text string) gotgbot.Message {
		msg := env.message(gotgbot.User{Id: 777000, FirstName: "Telegram"}, text)
		msg.SenderChat = &gotgbot.Chat{Id: uniqueModuleChatID(), Type: "channel"}
		msg.IsAutomaticForward = true
		return msg
	}
	approved := func() gotgbot.User {
		user := newMember()
		if err := approvals.AddApprovedUser(env.chat.Id, user.Id, 1, "test"); err != nil {
			t.Fatalf("AddApprovedUser: %v", err)
		}
		t.Cleanup(func() { db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ApprovedUsers{}) })
		return user
	}
	// twice sends a message and then an edit of it, to the given replicas.
	twice := func(first, second *settingsEnv, text, edited string) {
		msg := env.message(newMember(), text)
		env.deliver(first, msg, false)
		msg.Text = edited
		env.deliver(second, msg, true)
	}

	// records counts the mod records of the group.
	records := func() int {
		var n int64
		if err := db.DB.Model(&models.ChatModRecord{}).Where("chat_id = ?", env.chat.Id).Count(&n).Error; err != nil {
			t.Fatalf("count the records: %v", err)
		}
		return int(n)
	}
	// oneRecord runs a row and wants exactly one mod record from it.
	oneRecord := func(run func()) func() {
		return func() {
			before := records()
			run()
			if got := records() - before; got != 1 {
				t.Errorf("mod records = %d, want 1", got)
			}
		}
	}

	rows := []struct {
		name string
		run  func()
		want phase52Counts
	}{
		// The blacklist. Every text is also judged once by the AI filter, which keeps it.
		{"blacklist new", oneRecord(func() { env.send(env.message(newMember(), phase52Word)) }), phase52Counts{1, 1, 1}},
		{"blacklist edited", func() { twice(env.settings, env.settings, "hello", phase52Word) }, phase52Counts{1, 1, 2}},
		{"blacklist edited with no change", func() {
			twice(env.settings, env.settings, phase52Word, phase52Word)
		}, phase52Counts{2, 1, 1}},
		{"blacklist album", func() {
			user := newMember()
			user.FirstName = "Listed"
			album(user, phase52Word)
		}, phase52Counts{3, 1, 1}},
		{"blacklist external quote", func() { env.send(quoting(phase52Word)) }, phase52Counts{1, 1, 1}},
		{"blacklist admin", func() { env.send(env.message(env.admin, phase52Word)) }, phase52Counts{}},
		{"blacklist approved member", func() { env.send(env.message(approved(), phase52Word)) }, phase52Counts{}},
		{"blacklist channel", func() { env.send(channelPost(phase52Word)) }, phase52Counts{}},
		{"blacklist two replicas", func() {
			twice(env.settings, env.replica, phase52Word, phase52Word+" again")
		}, phase52Counts{2, 1, 2}},

		// The AI filter. It only deletes.
		{"AI new", func() { env.send(env.message(newMember(), phase52Spam)) }, phase52Counts{1, 0, 1}},
		{"AI edited", func() { twice(env.settings, env.settings, "hello", phase52Spam) }, phase52Counts{1, 0, 2}},
		{"AI edited with no change", func() {
			twice(env.settings, env.settings, "good morning", "good morning")
		}, phase52Counts{0, 0, 1}},
		{"AI album", func() {
			user := newMember()
			user.FirstName = "Judged"
			album(user, phase52Spam)
		}, phase52Counts{3, 0, 1}},
		{"AI external quote", func() { env.send(quoting(phase52Spam)) }, phase52Counts{1, 0, 1}},
		{"AI admin", func() { env.send(env.message(env.admin, phase52Spam)) }, phase52Counts{}},
		{"AI approved member", func() { env.send(env.message(approved(), phase52Spam)) }, phase52Counts{}},
		{"AI channel", func() { env.send(channelPost(phase52Spam)) }, phase52Counts{}},
		{"AI two replicas", oneRecord(func() {
			twice(env.settings, env.replica, "good evening", phase52Spam)
		}), phase52Counts{1, 0, 2}},

		// Redis down: a new message is punished as before, an edit is only deleted.
		{"Redis down", func() {
			env.redis.SetError("down")
			defer env.redis.SetError("")
			env.send(env.message(newMember(), phase52Word))
			env.edit(env.message(newMember(), phase52Word))
			env.send(env.message(newMember(), phase52Spam))
		}, phase52Counts{3, 1, 3}},

		// Pictures: a new member's is sent to the image provider and deleted, an admin's is not sent.
		{"spam picture", func() {
			msg := env.message(env.newMembers(1, 2*time.Hour)[0], "")
			msg.Photo = photoNamed("p52picture")
			env.send(msg)
			msg = env.message(env.admin, "")
			msg.Photo = photoNamed("p52admin")
			env.send(msg)
		}, phase52Counts{1, 0, 0}},
		{"clean picture edited into spam", func() {
			env.answerProbability(0.1)
			msg := env.message(env.newMembers(1, 2*time.Hour)[0], "")
			msg.Photo = photoNamed("p52clean")
			env.send(msg)
			env.answerProbability(0.95)
			msg.Photo = photoNamed("p52edited")
			env.edit(msg)
		}, phase52Counts{1, 0, 0}},
	}
	for _, row := range rows {
		before := env.counts()
		row.run()
		after := env.counts()
		got := phase52Counts{after.deleted - before.deleted, after.muted - before.muted, after.judged - before.judged}
		if got != row.want {
			t.Errorf("%s: deleted/muted/judged = %+v, want %+v", row.name, got, row.want)
		}
	}
	if got := env.claudeRequests(); got != 3 {
		t.Errorf("image provider requests = %d, want 3", got)
	}
}
