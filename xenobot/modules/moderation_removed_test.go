//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// deleteAnswer answers every deletion that names messageID with err.
type deleteAnswer struct {
	gotgbot.BotClient
	messageID int64
	err       error
}

func (c deleteAnswer) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	ids, _ := params["message_ids"].([]int64)
	if c.err != nil && (method == "deleteMessage" && params["message_id"] == c.messageID ||
		method == "deleteMessages" && slices.Contains(ids, c.messageID)) {
		return nil, c.err
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

// TestDeletedByAnAdmin: whatever deletes a message for an admin marks it as taken, so that nobody is asked
// about it, and has the AI and the clean-up button forget it only once it is gone from the group.
func TestDeletedByAnAdmin(t *testing.T) {
	defer raidPosts.wait()
	const messageID = 303
	telegram := func(code int, text string) error { return &gotgbot.TelegramError{Code: code, Description: text} }
	answers := []struct {
		name string
		err  error
		gone bool
	}{
		{"deleted", nil, true},
		{"gone before", telegram(400, "Bad Request: message to delete not found"), true},
		{"too old", telegram(400, "Bad Request: message can't be deleted"), false},
		{"a rate limit", telegram(429, "Too Many Requests: retry after 30"), false},
		{"an outage", telegram(502, "Bad Gateway"), false},
	}

	type site struct {
		chatID, senderID int64
		bot              *gotgbot.Bot
		run              func()
	}
	command := func(text string, id int64, call func(*gotgbot.Bot, *ext.Context) error) func(t *testing.T) site {
		return func(t *testing.T) site {
			withMiniredisServer(t)
			s := newModerationGoldenSite(t)
			return site{s.chat.Id, moderationGoldenTarget.Id, s.bot, func() {
				ctx := s.commandCtx(text, true, false)
				ctx.EffectiveMessage.MessageId = id
				if err := call(s.bot, ctx); err != nil && err != ext.EndGroups {
					t.Fatalf("%s = %v", text, err)
				}
			}}
		}
	}
	card := func(action string) func(t *testing.T) site {
		return func(t *testing.T) site {
			e := newReportEnv(t)
			e.report(t, e.users[0], messageID)
			return site{e.chat.Id, e.member.Id, e.bot, func() { e.act(t, e.admin, action) }}
		}
	}
	for name, open := range map[string]func(t *testing.T) site{
		"del":                     command("/del", 400, purgesModule.delCmd),
		"dban":                    command("/dban bad", 400, bansModule.dBan),
		"dkick":                   command("/dkick bad", 400, bansModule.dkick),
		"dmute":                   command("/dmute bad", 400, mutesModule.dMute),
		"dwarn":                   command("/dwarn bad", 400, warnsModule.dWarnUser),
		"purge":                   command("/purge", 306, purgesModule.purge),
		"purge of many":           command("/purge", 330, purgesModule.purge),
		"Delete on a report card": card(reportActDelete),
		"Ban on a report card":    card(reportActBan),
		"the delete button": func(t *testing.T) site {
			withMiniredisServer(t)
			s := newModerationGoldenSite(t)
			return site{s.chat.Id, 0, s.bot, func() {
				_ = purgesModule.deleteButtonHandler(s.bot, newModuleCallbackContext(s.bot, s.chat, botSiteAdmin,
					encodeCallbackData("deleteMsg", map[string]string{"m": fmt.Sprint(messageID)})))
			}}
		},
		"the clean-up button": func(t *testing.T) site {
			e := newWipeEnv(t, messageID)
			return site{e.chat.Id, e.member.Id, e.bot, func() { e.tap(t, e.admin, e.reply(), e.data) }}
		},
	} {
		for _, answer := range answers {
			t.Run(name+", "+answer.name, func(t *testing.T) {
				defer raidPosts.wait()
				s := open(t)
				withForgetting(t, s.chatID)
				sender := s.senderID
				if sender == 0 {
					sender = 42
				}
				client := chatRedisClient()
				if err := chatLogRecord(client, s.chatID, chatLogEntry{MessageID: messageID, UserID: sender, Name: "Bo", Text: "x"}); err != nil {
					t.Fatal(err)
				}
				lastMessagesSeed(t, s.chatID, sender, deletionNow().Add(-time.Minute), messageID)
				forgetSummary(t, s.chatID, 0, messageID)
				s.bot.BotClient = deleteAnswer{s.bot.BotClient, messageID, answer.err}

				s.run()

				if !chatIsModerated(t.Context(), client, s.chatID, messageID) {
					t.Error("the message is not marked as taken")
				}
				tombstone, err := chatSummaryAIForgotten(t.Context(), client, s.chatID, messageID)
				if err != nil {
					t.Fatal(err)
				}
				logged, err := chatLogHas(t.Context(), client, s.chatID, messageID)
				if err != nil {
					t.Fatal(err)
				}
				summary := forgetSummaryKept(t, s.chatID, 0)
				remembered := slices.Contains(lastMessagesOf(t, s.chatID, sender), messageID)
				if tombstone != answer.gone || logged == answer.gone || summary == answer.gone || remembered == answer.gone {
					t.Errorf("tombstone %v, logged %v, summary %v, remembered %v; the message is gone: %v",
						tombstone, logged, summary, remembered, answer.gone)
				}
			})
		}
	}
}

// TestAISpamDoubtOfAFloodBurst: antiflood deletes the earlier messages of a burst while the provider is still
// being asked about them, and nobody is asked whether they are spam.
func TestAISpamDoubtOfAFloodBurst(t *testing.T) {
	for _, mode := range []aispam.Mode{aispam.ModeOn, aispam.ModePractice} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			e := newReviewEnv(t)
			e.mode(t, mode)
			withFloodDeletion(t, e.chat.Id)
			LoadAntiflood(e.dispatcher)
			release := make(chan struct{})
			withAISpamJevServer(t, func(w http.ResponseWriter, _ *http.Request) {
				<-release
				_, _ = fmt.Fprint(w, aispamDecisionBody(0.7, "scam"))
			})
			for i := range 4 {
				e.nextID++
				msg := gotgbot.Message{
					MessageId: e.nextID, Chat: e.chat, From: &e.member, Date: time.Now().Unix(),
					Text: fmt.Sprintf("the best prices number %d are at t.me/somewhere today", i),
				}
				aispamProcessRawUpdate(t, e.dispatcher, e.bot, &gotgbot.Update{UpdateId: uniqueLinkOwnerID(), Message: &msg})
			}
			if got := len(e.callsTo("deleteMessage", e.chat.Id)); got != 4 {
				t.Fatalf("antiflood deleted %d messages, want the burst of 4", got)
			}
			close(release)
			waitAISpamChecks()
			if rows := e.doubts(t); len(rows) != 0 {
				t.Errorf("asked about %d deleted messages: %+v", len(rows), rows)
			}
		})
	}
}

// TestAISpamDoubtOfALateEdit: the Deletion page's rule for late edits deletes a message while the provider is
// still being asked about the edit, and nobody is asked whether it is spam.
func TestAISpamDoubtOfALateEdit(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprint("late ", late), func(t *testing.T) {
			e := newReviewEnv(t)
			e.mode(t, aispam.ModeOn)
			withFastDeletionPacer(t)
			deletionCleanup(t, e.chat.Id)
			LoadMemberDeletion(e.dispatcher)
			if err := deletion.SetRule(t.Context(), e.chat.Id, deletion.KindMemberEdited, 60); err != nil {
				t.Fatal(err)
			}
			cache.LoadAdminCache(e.bot, e.chat.Id)
			t.Cleanup(deletionInline.wait)
			release := make(chan struct{})
			withAISpamJevServer(t, func(w http.ResponseWriter, _ *http.Request) {
				<-release
				_, _ = fmt.Fprint(w, aispamDecisionBody(0.7, "scam"))
			})
			e.nextID++
			now := time.Now().Unix()
			msg := gotgbot.Message{
				MessageId: e.nextID, Chat: e.chat, From: &e.member, Date: now - 300, EditDate: now - 280,
				Text: "the best prices are at t.me/somewhere today",
			}
			deleted, asked := 0, 1
			if late {
				msg.EditDate, deleted, asked = now, 1, 0
			}
			aispamProcessRawUpdate(t, e.dispatcher, e.bot, &gotgbot.Update{UpdateId: uniqueLinkOwnerID(), EditedMessage: &msg})
			deletionInline.wait()
			close(release)
			waitAISpamChecks()
			if got := len(e.callsTo("deleteMessage", e.chat.Id)); got != deleted {
				t.Fatalf("%d messages were deleted, want %d", got, deleted)
			}
			if rows := e.doubts(t); len(rows) != asked {
				t.Errorf("asked about the message %d times, want %d", len(rows), asked)
			}
		})
	}
}

// withFloodDeletion has antiflood act at the fourth message and delete the whole burst.
func withFloodDeletion(t *testing.T, chatID int64) {
	t.Helper()
	t.Cleanup(func() { db.DB.Where("chat_id = ?", chatID).Delete(&models.AntifloodSettings{}) })
	if err := antiflood.SetFlood(chatID, 3); err != nil {
		t.Fatalf("SetFlood: %v", err)
	}
	if err := antiflood.SetFloodMsgDel(chatID, true); err != nil {
		t.Fatalf("SetFloodMsgDel: %v", err)
	}
}

// TestAISpamNoticeOfATakenAlbum: a blocked word takes an album while the provider is still being asked about
// its caption. Telegram deletes an album that is gone without a word, and the group hears of it once.
func TestAISpamNoticeOfATakenAlbum(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		t.Run(fmt.Sprint("blocked word ", blocked), func(t *testing.T) {
			e := newReviewEnv(t)
			e.turnOn(t)
			e.dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, lockdownModule.albumCollector), raidFloodGroup)
			LoadBlacklists(e.dispatcher)
			settingsListCleanup(t, e.chat.Id)
			if blocked {
				settingsListSeedBlacklistAction(t, e.chat.Id, "casino", "mute")
			}
			release := make(chan struct{})
			withAISpamJevServer(t, func(w http.ResponseWriter, _ *http.Request) {
				<-release
				_, _ = fmt.Fprint(w, aispamDecisionBody(0.95, "scam"))
			})
			for i, caption := range []string{"", "the best casino is at t.me/somewhere today"} {
				e.nextID++
				msg := gotgbot.Message{
					MessageId: e.nextID, Chat: e.chat, From: &e.member, Date: time.Now().Unix(), MediaGroupId: "taken", Caption: caption,
					Photo: []gotgbot.PhotoSize{{FileId: fmt.Sprint("f", i), FileUniqueId: fmt.Sprint("u", i), Width: 1, Height: 1}},
				}
				aispamProcessRawUpdate(t, e.dispatcher, e.bot, &gotgbot.Update{UpdateId: uniqueLinkOwnerID(), Message: &msg})
			}
			close(release)
			waitAISpamChecks()
			if len(e.callsTo("deleteMessages", e.chat.Id)) == 0 {
				t.Fatal("the album was not deleted")
			}
			var said []string
			for _, call := range e.callsTo("sendMessage", e.chat.Id) {
				said = append(said, fmt.Sprint(call.Params["text"]))
			}
			if len(said) != 1 || strings.Contains(said[0], "looked like spam") == blocked {
				t.Errorf("the group reads %q, want one notice, the AI's only without the blocked word", said)
			}
		})
	}
}

// TestRuleKeepsWhatItCouldNotDelete: a message a rule meant to delete and Telegram left in the group stays in
// what the AI keeps, like every message people can still read.
func TestRuleKeepsWhatItCouldNotDelete(t *testing.T) {
	defer raidPosts.wait()
	refused := &gotgbot.TelegramError{Code: 429, Description: "Too Many Requests: retry after 30"}

	t.Run("a flood", func(t *testing.T) {
		defer raidPosts.wait()
		env := newAlbumEnv(t, "none", "mute")
		withForgetting(t, env.group)
		withFloodDeletion(t, env.group)
		member := env.member()
		var updates []*gotgbot.Update
		for range 4 {
			updates = append(updates, env.message(member, "hello"))
		}
		first := updates[0].Message.MessageId
		env.bot.BotClient = deleteAnswer{env.bot.BotClient, first, refused}
		for _, update := range updates {
			env.process(update)
		}
		wantForgotten(t, env.group, []int64{first + 1, first + 2}, first)
	})

	t.Run("a late album item", func(t *testing.T) {
		defer raidPosts.wait()
		env := newAlbumEnv(t, "none", "none")
		member := env.member()
		modAlbumAdd(env.group, "late", 1, member.Id)
		modAlbumCondemn(env.group, "late")
		item := env.photo(member, "late", "")
		tooOld := &gotgbot.TelegramError{Code: 400, Description: "Bad Request: message can't be deleted"}
		env.bot.BotClient = deleteAnswer{env.bot.BotClient, item.Message.MessageId, tooOld}
		env.process(item)
		if got := lastMessagesOf(t, env.group, member.Id); !slices.Contains(got, item.Message.MessageId) {
			t.Errorf("the last messages are %v, want %d among them: it is still in the group", got, item.Message.MessageId)
		}
	})

	t.Run("an AI verdict", func(t *testing.T) {
		defer raidPosts.wait()
		e := newReviewEnv(t)
		withForgetting(t, e.chat.Id)
		e.bot.BotClient = deleteAnswer{e.bot.BotClient, e.nextID + 1, refused}
		e.spam(t, e.member, 0)
		e.spam(t, e.member, 0)
		wantForgotten(t, e.chat.Id, []int64{e.nextID}, e.nextID-1)
	})

	t.Run("a requirement", func(t *testing.T) {
		defer raidPosts.wait()
		env := newChatRecallEnv(t)
		env.bot.BotClient = deleteAnswer{env.bot.BotClient, 701, &gotgbot.TelegramError{Code: 502, Description: "Bad Gateway"}}
		for _, id := range []int64{701, 702} {
			memberReqDeleteMessage(t.Context(), env.bot, memberReqCase{
				Chat: gotgbot.Chat{Id: env.chatID, Type: "supergroup"}, User: *env.member("Alice"), Source: memberReqFromMessage,
				MessageID: id, MessageDate: 1, Settings: &models.ChatRequirements{DeleteMessages: true},
			})
		}
		wantForgotten(t, env.chatID, []int64{702}, 701)
	})
}
