//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/jev"
)

// aispamExampleRecord is one decided record with its kept text.
type aispamExampleRecord struct {
	text, media, repost, fingerprint string
	source, actor                    string
	corrected, overturned            bool
	member                           int64
}

func aispamStoreExample(t *testing.T, chatID int64, r aispamExampleRecord) {
	t.Helper()
	ctx := context.Background()
	if r.source == "" {
		r.source, r.actor, r.corrected = modrecords.SourceAISpam, modrecords.ActorAI, true
	}
	if r.member == 0 {
		r.member = uniqueLinkOwnerID()
	}
	id, err := modrecords.Add(ctx, modrecords.Record{
		ChatID: chatID, TargetID: r.member, ActorKind: r.actor, Action: modrecords.ActionDelete, Source: r.source,
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.corrected {
		if _, _, err := modrecords.Correct(ctx, id, 1, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if r.overturned {
		if err := modrecords.Overturn(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := modevidence.Put(ctx, modevidence.Evidence{
		RecordID: id, ChatID: chatID, Text: r.text, MediaID: r.media, Repost: r.repost, Fingerprint: r.fingerprint,
		ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
}

// TestAISpamLearnsFromCorrections: with the switch on, a checked message carries what the group's admins
// decided before; with it off, or when that cannot be read, the request is what it was.
func TestAISpamLearnsFromCorrections(t *testing.T) {
	resetAISpamRuntime()
	withAISpamTestConfig(t, "typesafe-test-key", true, 0)
	_, client := withChatRedis(t)

	var (
		mu     sync.Mutex
		bodies []string
	)
	withAISpamJevServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading body: %v", err)
		}
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		_, _ = w.Write([]byte(aispamDecisionBody(0.1, "none")))
	})
	bot := newModuleTestBot(newModuleBotClient())
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadAISpam(dispatcher)

	newChat := func(t *testing.T, learn bool) gotgbot.Chat {
		t.Helper()
		chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Learn Chat"}
		if err := aispam.SetAISpamEnabled(chat.Id, true); err != nil {
			t.Fatal(err)
		}
		if err := aispam.SetLearnCorrections(context.Background(), chat.Id, learn); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			db.DB.Where("chat_id = ?", chat.Id).Delete(&models.AISpamSettings{})
			db.DB.Where("chat_id = ?", chat.Id).Delete(&models.ChatModRecord{})
			db.DB.Where("chat_id = ?", chat.Id).Delete(&models.ChatModEvidence{})
		})
		return chat
	}
	const judged = "come and see our new channel today, friends"
	ask := func(t *testing.T, chat gotgbot.Chat) (examples []jev.Example, asked bool, body string) {
		t.Helper()
		mu.Lock()
		bodies = nil
		mu.Unlock()
		msg := gotgbot.Message{
			MessageId: 900, Date: 2, Chat: chat, Text: judged, From: &gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Member"},
		}
		aispamProcessRawUpdate(t, dispatcher, bot, &gotgbot.Update{UpdateId: 9, Message: &msg})
		waitAISpamChecks()
		mu.Lock()
		defer mu.Unlock()
		if len(bodies) != 1 {
			t.Fatalf("provider requests = %d, want 1", len(bodies))
		}
		var sent struct {
			State struct {
				Chat struct {
					Examples []jev.Example `json:"examples"`
				} `json:"chat"`
			} `json:"state"`
			Questions map[string]aispamJevQuestion `json:"questions"`
		}
		if err := json.Unmarshal([]byte(bodies[0]), &sent); err != nil {
			t.Fatal(err)
		}
		return sent.State.Chat.Examples,
			strings.Contains(sent.Questions["decision"].Instructions, "chat.examples"), bodies[0]
	}
	seed := func(t *testing.T, chatID int64) {
		t.Helper()
		for _, text := range []string{"spam one", "spam two", "spam three", "spam four, call +380 44 123 45 67 or @seller"} {
			aispamStoreExample(t, chatID, aispamExampleRecord{text: text})
		}
		aispamStoreExample(t, chatID, aispamExampleRecord{text: "fine one " + strings.Repeat("ж", 600), overturned: true,
			source: modrecords.SourceAISpam, actor: modrecords.ActorAI, corrected: true})
		aispamStoreExample(t, chatID, aispamExampleRecord{
			text: "sent with /spam", source: modrecords.SourceAISpam, actor: modrecords.ActorAdmin,
		})
	}

	t.Run("on", func(t *testing.T) {
		chat := newChat(t, true)
		seed(t, chat.Id)
		other := newChat(t, true)
		aispamStoreExample(t, other.Id, aispamExampleRecord{text: "another group's decision"})

		forgotten := uniqueLinkOwnerID()
		for _, left := range []aispamExampleRecord{
			{text: "nobody decided on this", source: modrecords.SourceAISpam, actor: modrecords.ActorAI},
			{text: "a picture", media: "picture-id"},
			{text: judged},
			{text: "same fingerprint, other words", fingerprint: spamFingerprint(moderationViewOf(&gotgbot.Message{Text: judged}))},
			{text: "a cut good one", repost: modevidence.RepostCut, source: modrecords.SourceAISpam, actor: modrecords.ActorAI,
				corrected: true, overturned: true},
			{text: "written by a member who ran forgetme", member: forgotten},
		} {
			aispamStoreExample(t, chat.Id, left)
		}
		chatMarkForgotten(context.Background(), chat.Id, forgotten, time.Now().Unix()+10)

		examples, asked, body := ask(t, chat)
		var kept, deleted []string
		for _, e := range examples {
			switch e.Label {
			case "keep":
				kept = append(kept, e.Text)
			case "delete":
				deleted = append(deleted, e.Text)
			}
		}
		if !asked || len(kept) != 1 || len(deleted) != 3 {
			t.Fatalf("asked %v, keep %q, delete %q; want one keep and the three newest delete", asked, kept, deleted)
		}
		if n := len([]rune(kept[0])); n < 200 || n > jev.MaxExampleRunes {
			t.Errorf("an example of %d characters, want at most %d", n, jev.MaxExampleRunes)
		}
		if deleted[0] != "sent with /spam" || deleted[2] != "spam three" {
			t.Errorf("delete = %q, want the newest first", deleted)
		}
		for _, private := range []string{"123 45 67", "@seller", "another group", "nobody decided", "a picture",
			"same fingerprint", "a cut good one", "ran forgetme"} {
			if strings.Contains(body, private) {
				t.Errorf("the request holds %q", private)
			}
		}
	})

	nothing := func(t *testing.T, chat gotgbot.Chat) {
		t.Helper()
		if examples, asked, body := ask(t, chat); len(examples) != 0 || asked || strings.Contains(body, `"examples"`) {
			t.Errorf("examples = %v, asked %v", examples, asked)
		}
	}
	t.Run("off", func(t *testing.T) {
		chat := newChat(t, false)
		seed(t, chat.Id)
		nothing(t, chat)
	})
	t.Run("no decisions yet", func(t *testing.T) { nothing(t, newChat(t, true)) })
	t.Run("a read that fails", func(t *testing.T) {
		chat := newChat(t, true)
		seed(t, chat.Id)
		chatSwap(t, &aispamExamplesLookup, func(context.Context, int64, bool, time.Time, int) ([]modevidence.Example, error) {
			return nil, errors.New("database down")
		})
		nothing(t, chat)
	})
	t.Run("forget marks unreadable", func(t *testing.T) {
		chat := newChat(t, true)
		seed(t, chat.Id)
		if err := client.Close(); err != nil {
			t.Fatal(err)
		}
		nothing(t, chat)
	})
}
