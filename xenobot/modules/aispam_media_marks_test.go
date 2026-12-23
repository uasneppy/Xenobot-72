//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/callbackquery"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// A verdict about a picture says nothing about its caption: neither press remembers or labels it.
func TestAISpamPictureVerdictMarksNoCaption(t *testing.T) {
	const caption = "good morning to everyone in the group"
	for _, c := range []struct{ name, action, want string }{
		{"a deletion", spamNotSpam, "spam_not_remembered"},
		{"a practice", spamRight, "spam_confirmed_not_remembered"},
	} {
		t.Run(c.name, func(t *testing.T) {
			withRealLocales(t)
			env := newPictureEnv(t)
			pictureSwitches(t, env.chat.Id, true, true)
			raidAIOff(t, env.chat.Id)
			channel := uniqueModuleChatID()
			if err := logchannels.Set(env.chat.Id, env.chat.Title, channel); err != nil {
				t.Fatalf("logchannels.Set: %v", err)
			}
			if c.action == spamRight {
				practiceMode(t, env.chat.Id)
			}
			setImprove(t, env.chat.Id, true)
			t.Cleanup(func() {
				db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ChatModEvidence{})
				db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ChatSpamMark{})
			})
			env.dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix(spamCallbackNamespace+"|"), aispamModule.spamCallback).
				SetAllowChannel(true))
			member := env.newMembers(1, time.Hour)[0]
			env.sendMedia(member, gotgbot.Message{Photo: photoNamed("cap" + c.action), Caption: caption})
			env.settleAI()
			rows := practiceRows(t, env.chat.Id)
			if len(rows) != 1 {
				t.Fatalf("records = %d, want 1", len(rows))
			}
			env.dispatchSpamPress(env.admin, gotgbot.Chat{Id: channel, Type: "channel"}, spamData(c.action, rows[0].ID))
			answers := env.fake.callsFor("answerCallbackQuery")
			if len(answers) != 1 {
				t.Fatalf("answers = %d, want 1", len(answers))
			}
			got := fmt.Sprint(answers[0].Params["text"])
			tr := i18n.MustNewTranslator(lang.GetUserLanguage(context.Background(), env.admin.Id))
			if want := settingsText(tr, c.want); want == "" || got != want {
				t.Errorf("answer = %q, want %q", got, want)
			}
			fingerprint := spamFingerprint(moderationViewOf(&gotgbot.Message{Caption: caption}))
			if mark, err := spammarks.Get(context.Background(), env.chat.Id, fingerprint); err != nil || mark != "" {
				t.Errorf("mark = %q, %v, want none", mark, err)
			}
			if ev := evidenceOfRecord(t, rows[0].ID); ev.Fingerprint != "" || ev.Labelled {
				t.Errorf("evidence = %+v, want no fingerprint and no label", ev)
			}
		})
	}
}

// /spam on media remembers a caption only when it carries a link or an @name of its own, and says so once
// when it does not.
func TestSpamCommandOnMedia(t *testing.T) {
	e := newCorrectEnv(t)
	setImprove(t, e.chat.Id, true)
	photo := []gotgbot.PhotoSize{{FileId: "p", FileUniqueId: "up", Width: 1, Height: 1}}
	for _, c := range []struct {
		name  string
		msg   gotgbot.Message
		marks bool
	}{
		{"an ordinary caption", gotgbot.Message{Photo: photo, Caption: "good morning to all of you today"}, false},
		{"a caption with a link", gotgbot.Message{Photo: photo, Caption: "free coins at coins.example/join today"}, true},
		{"a caption with a hidden link", gotgbot.Message{
			Photo: photo, Caption: "free coins for every member here",
			CaptionEntities: []gotgbot.MessageEntity{{Type: "text_link", Offset: 0, Length: 4, Url: "https://coins.example"}},
		}, true},
		{"a caption with a name", gotgbot.Message{Video: &gotgbot.Video{}, Caption: "free coins, write to @coin_boss today"}, true},
		{"a voice note with an ordinary caption", gotgbot.Message{Voice: &gotgbot.Voice{}, Caption: "listen to this one, all of you"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e.nextID += 10
			reply := c.msg
			reply.MessageId, reply.Date, reply.Chat, reply.From = e.nextID-1, time.Now().Unix(), e.chat, &e.member
			update := aispamMessageUpdate(e.chat, e.admin, e.nextID, "/spam")
			update.Message.Date = time.Now().Unix()
			update.Message.ReplyToMessage = &reply
			said := len(e.callsTo("sendMessage", e.chat.Id))
			aispamProcessRawUpdate(t, e.dispatcher, e.bot, update)

			e.wantDeleted(t, reply.MessageId)
			rows := e.records(t)
			if len(rows) == 0 || rows[0].MessageID != reply.MessageId {
				t.Fatalf("no record: %+v", rows)
			}
			if answers := e.callsTo("sendMessage", e.chat.Id)[said:]; c.marks != (len(answers) == 0) || len(answers) > 1 ||
				len(answers) == 1 && !strings.Contains(fmt.Sprint(answers[0].Params["text"]), "I will not recognise it next time") {
				t.Errorf("/spam said %+v in the group, want one answer when the text is not remembered", answers)
			}
			mark, err := spammarks.Get(context.Background(), e.chat.Id, spamFingerprint(moderationViewOf(&reply)))
			if err != nil || (mark == spammarks.VerdictBad) != c.marks {
				t.Errorf("mark = %q, %v, want marked %v", mark, err, c.marks)
			}
			var kept int64
			if err := db.DB.Model(&models.ChatModEvidence{}).Where("record_id = ?", rows[0].ID).Count(&kept).Error; err != nil {
				t.Fatal(err)
			}
			if (kept == 1) != c.marks {
				t.Errorf("kept texts = %d, want kept %v", kept, c.marks)
			}
		})
	}
}

// dispatchSpamPress taps a correction button on a log post.
func (e *raidAIImageEnv) dispatchSpamPress(from gotgbot.User, chat gotgbot.Chat, data string) {
	e.t.Helper()
	id := e.updateID()
	update := &gotgbot.Update{UpdateId: id, CallbackQuery: &gotgbot.CallbackQuery{
		Id: fmt.Sprint(id), From: from, Data: data, ChatInstance: "picture-test",
		Message: gotgbot.Message{MessageId: 555, Date: time.Now().Unix(), Chat: chat},
	}}
	if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
		e.t.Fatalf("ProcessUpdate: %v", err)
	}
}
