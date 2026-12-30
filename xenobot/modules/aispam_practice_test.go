//go:build testtools

package modules

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
)

func practiceMode(t *testing.T, chatID int64) {
	t.Helper()
	if err := aispam.SetMode(context.Background(), chatID, aispam.ModePractice); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
}

// practiceRows are the chat's records as stored, practice ones included.
func practiceRows(t *testing.T, chatID int64) []models.ChatModRecord {
	t.Helper()
	var rows []models.ChatModRecord
	if err := db.DB.Where("chat_id = ?", chatID).Order("id").Find(&rows).Error; err != nil {
		t.Fatalf("records: %v", err)
	}
	return rows
}

// wantNothingDone fails when a practice did anything to the group.
func (e *correctEnv) wantNothingDone(t *testing.T) {
	t.Helper()
	for _, method := range []string{"deleteMessage", "deleteMessages", "banChatMember", "restrictChatMember", "setMessageReaction"} {
		if calls := e.botSite.client.callsFor(method); len(calls) != 0 {
			t.Errorf("%s calls = %d, want none in practice", method, len(calls))
		}
	}
	if sends := e.callsTo("sendMessage", e.chat.Id); len(sends) != 0 {
		t.Errorf("group sends = %d, want none in practice", len(sends))
	}
	for _, key := range e.redis.Keys() {
		if strings.Contains(key, ":mod:") && strings.HasPrefix(key, "xenobot:chat:") {
			t.Errorf("a message was marked moderated: %s", key)
		}
	}
}

func (e *correctEnv) post(t *testing.T, msg gotgbot.Message, edited bool) int64 {
	t.Helper()
	if msg.MessageId == 0 {
		e.nextID++
		msg.MessageId = e.nextID
	}
	msg.Chat, msg.Date = e.chat, time.Now().Unix()
	if msg.From == nil && msg.SenderChat == nil {
		msg.From = &e.member
	}
	update := &gotgbot.Update{UpdateId: uniqueLinkOwnerID(), Message: &msg}
	if edited {
		update.Message, update.EditedMessage = nil, &msg
	}
	aispamProcessRawUpdate(t, e.dispatcher, e.bot, update)
	waitAISpamChecks()
	return msg.MessageId
}

func TestAISpamPractice(t *testing.T) {
	defer raidPosts.wait()
	e := newCorrectEnv(t)
	practiceMode(t, e.chat.Id)
	e.turnOn(t) // the group notice is on: practice still says nothing

	id := e.post(t, gotgbot.Message{Text: aispamNoticeSpamText}, false)
	e.wantNothingDone(t)
	rows := practiceRows(t, e.chat.Id)
	if len(rows) != 1 || !rows[0].Practice || rows[0].Action != "delete" || rows[0].MessageID != id {
		t.Fatalf("records = %+v, want one practice delete of %d", rows, id)
	}
	if ev := evidenceOfRecord(t, rows[0].ID); ev.Text != aispamNoticeSpamText || ev.Fingerprint == "" {
		t.Fatalf("evidence = %+v", ev)
	}
	if listed := e.records(t); len(listed) != 0 {
		t.Fatalf("history lists a practice row: %+v", listed)
	}
	posts := e.callsTo("sendMessage", e.channel)
	if len(posts) != 1 || !strings.Contains(fmt.Sprint(posts[0].Params["text"]), "Would have deleted") {
		t.Fatalf("log posts = %v", posts)
	}
	want := []string{"Right|" + spamData(spamRight, rows[0].ID), "Not spam|" + spamData(spamNotSpam, rows[0].ID)}
	if got := buttonsOf(posts[0].Params["reply_markup"]); !slices.Equal(got, want) {
		t.Fatalf("buttons = %q, want %q", got, want)
	}

	// Edits: unchanged asks nothing, changed asks and posts nothing more.
	asked := e.asked.Load()
	e.post(t, gotgbot.Message{MessageId: id, Text: aispamNoticeSpamText}, true)
	if e.asked.Load() != asked {
		t.Error("an unchanged edit was judged again")
	}
	e.post(t, gotgbot.Message{MessageId: id, Text: aispamNoticeSpamText + " today only"}, true)
	// An album is one hit.
	for range 2 {
		e.post(t, gotgbot.Message{Caption: "cheap coins for everyone " + aispamNoticeSpamText, MediaGroupId: "al",
			Photo: []gotgbot.PhotoSize{{FileId: "f", FileUniqueId: "u", Width: 1, Height: 1}}}, false)
	}
	if rows, posts := practiceRows(t, e.chat.Id), e.callsTo("sendMessage", e.channel); len(rows) != 2 || len(posts) != 2 {
		t.Fatalf("records = %d, posts = %d, want one more for the album", len(rows), len(posts))
	}
	e.wantNothingDone(t)

	// A text marked bad is a hit with no request; one marked good is none.
	mreqSwap(t, &spamMarkGet, func(context.Context, int64, string) (string, error) { return spammarks.VerdictBad, nil })
	asked = e.asked.Load()
	e.post(t, gotgbot.Message{Text: "a text the group already marked"}, false)
	if e.asked.Load() != asked || len(practiceRows(t, e.chat.Id)) != 3 {
		t.Fatalf("asked %d times more, records %d", e.asked.Load()-asked, len(practiceRows(t, e.chat.Id)))
	}
	e.wantNothingDone(t)

	// With the log channel gone, nothing is sent to the provider.
	if err := logchannels.Set(e.chat.Id, e.chat.Title, e.channel); err != nil {
		t.Fatal(err)
	}
	if err := logchannels.SetCategory(e.chat.Id, logchannels.CategoryAutomated, false); err != nil {
		t.Fatalf("SetCategory: %v", err)
	}
	mreqSwap(t, &spamMarkGet, spammarks.Get)
	asked = e.asked.Load()
	e.post(t, gotgbot.Message{Text: "nobody would ever read a post about this one"}, false)
	if e.asked.Load() != asked {
		t.Error("the provider was asked with nowhere to post")
	}
}

// The same burst counts toward a lockdown in practice as it does with the filter off.
func TestAISpamPracticeRaidAsOff(t *testing.T) {
	run := func(t *testing.T, mode aispam.Mode) []string {
		e := newCorrectEnv(t)
		withRaidAITextBudgets(t, 2, 100, 1000)
		mreqSwap(t, &raidSettingsLookup, func(context.Context, int64) (*models.ChatRaidDetection, error) {
			return &models.ChatRaidDetection{AIEnabled: true, AIThreshold: 500}, nil
		})
		e.dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, lockdownModule.raidAIWatcher), raidAIGroup)
		if err := aispam.SetMode(context.Background(), e.chat.Id, mode); err != nil {
			t.Fatal(err)
		}
		newcomers := []gotgbot.User{{Id: 71001, FirstName: "a"}, {Id: 71002, FirstName: "b"}, e.member}
		for _, u := range newcomers {
			if _, err := e.redis.ZAdd(raidKey(e.chat.Id, raidPartJoined), float64(raidNow().UnixMilli()), fmt.Sprint(u.Id)); err != nil {
				t.Fatal(err)
			}
		}
		marked := "a marked link t.me/marked for the whole group"
		if err := spammarks.Set(context.Background(), e.chat.Id,
			spamFingerprint(moderationViewOf(&gotgbot.Message{Text: marked})), spammarks.VerdictBad, 1); err != nil {
			t.Fatal(err)
		}
		old := gotgbot.User{Id: 71099, FirstName: "old"}
		send := func(from gotgbot.User, text string) {
			e.post(t, gotgbot.Message{From: &from, Text: text}, false)
			raidAIJobs.wait()
		}
		for _, u := range newcomers[:2] {
			send(u, "join my channel t.me/spam now")
		}
		send(newcomers[2], marked)
		send(newcomers[2], "no link at all, a newcomer says hello") // not a candidate
		send(old, "an old member with a link t.me/spam")            // not a candidate
		send(newcomers[0], "second link t.me/spam2 from the same account")
		send(newcomers[0], "third link t.me/spam3, over the account's budget")
		items, _ := e.redis.ZMembers(raidKey(e.chat.Id, raidPartAIVerdicts))
		if mode == aispam.ModePractice {
			e.wantNothingDone(t)
			if got := e.asked.Load(); got != 7 {
				t.Errorf("practice requests = %d, want one for each of the seven messages", got)
			}
		}
		return items
	}
	off, practice := run(t, aispam.ModeOff), run(t, aispam.ModePractice)
	if len(off) != 4 || !slices.Equal(off, practice) {
		t.Fatalf("counter items: off %v, practice %v", off, practice)
	}
}

func TestAISpamPracticePictures(t *testing.T) {
	env := newPictureEnv(t)
	if err := aispam.SetDeleteImages(context.Background(), env.chat.Id, true); err != nil {
		t.Fatal(err)
	}
	practiceMode(t, env.chat.Id)
	raidAIOff(t, env.chat.Id)
	member := env.newMembers(1, time.Hour)[0]

	// With no log channel nothing leaves the server.
	env.sendMedia(member, gotgbot.Message{Photo: photoNamed("pr0")})
	env.settleAI()
	if got := env.claudeRequests(); got != 0 {
		t.Fatalf("provider requests with no log = %d, want 0", got)
	}

	channel := uniqueModuleChatID()
	if err := logchannels.Set(env.chat.Id, env.chat.Title, channel); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ChatModEvidence{}) })
	var ids []int64
	for i := range 2 {
		ids = append(ids, env.deliverPicture(member, gotgbot.Message{
			Photo: photoNamed(fmt.Sprintf("pr%d", i+1)), Caption: "coins for everyone, write me now", MediaGroupId: "pr",
		}, false))
	}
	env.deliverPicture(member, gotgbot.Message{MessageId: ids[0], Photo: photoNamed("pr9"), Caption: "new picture", MediaGroupId: "pr"}, true)

	if got := env.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted = %v in practice", got)
	}
	rows := practiceRows(t, env.chat.Id)
	if len(rows) != 1 || !rows[0].Practice {
		t.Fatalf("records = %+v, want one practice row for the album", rows)
	}
	if ev := evidenceOfRecord(t, rows[0].ID); ev.MediaID != "upr1" || !strings.HasPrefix(ev.Text, "[photo]") {
		t.Fatalf("evidence = %+v", ev)
	}
	posts := 0
	for _, c := range env.fake.callsFor("sendMessage") {
		if fmt.Sprint(c.Params["chat_id"]) == fmt.Sprint(channel) {
			posts++
		} else {
			t.Errorf("a send outside the log channel: %v", c.Params)
		}
	}
	if posts != 1 {
		t.Errorf("log posts = %d, want 1", posts)
	}
	if ev, _ := modevidence.Get(context.Background(), rows[0].ID); ev == nil {
		t.Error("no evidence")
	}
}
