//go:build testtools

package modules

import (
	"context"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/greetings"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// A mark hashes the printed form of a value, where a nested pointer would print as its address and
// report a change that never happened. Each stored type a mark takes is loaded twice here.
func TestSettingsAuditMarkOfEqualLoads(t *testing.T) {
	e := newAuditEnv(t)
	ctx, chat, by := context.Background(), e.chat.Id, e.owner.Id
	t.Cleanup(func() {
		_ = presence.DeleteMediaChat(ctx, chat)
		db.DB.Where("chat_id = ?", chat).Delete(&models.ChatLorebookEntry{})
		db.DB.Where("chat_id = ?", chat).Delete(&models.ChatPresence{})
		db.DB.Where("chat_id = ?", chat).Delete(&models.GreetingSettings{})
	})
	buttons := []models.Button{{Name: "Map", Url: "https://example.com/map", SameLine: true}}
	if err := greetings.SetWelcomeText(chat, "hello", "", buttons, db.TEXT); err != nil {
		t.Fatal(err)
	}
	if _, err := presence.AddMedia(ctx, chat, presence.MediaItem{Kind: models.ChatPresenceMediaGIF, FileID: "file", FileUniqueID: "unique", AddedBy: by}); err != nil {
		t.Fatal(err)
	}
	if _, err := lorebook.Add(ctx, chat, lorebook.Entry{Title: "Castle", Keys: []string{"keep"}, SecondaryKeys: []string{"moat"}, Content: "old", ChancePct: 100, Enabled: true}, by); err != nil {
		t.Fatal(err)
	}
	if err := presence.SetReactTopics(ctx, chat, "cats\ntrains", by); err != nil {
		t.Fatal(err)
	}

	for name, load := range map[string]func() (any, int, error){
		"buttons": func() (any, int, error) {
			s, err := settingsEditGreetingsRead(ctx, chat)
			if err != nil {
				return nil, 0, err
			}
			return s.WelcomeSettings.Button, len(s.WelcomeSettings.Button), nil
		},
		"media": func() (any, int, error) {
			items, err := settingsGesturesMediaList(ctx, chat)
			return items, len(items), err
		},
		"lorebook entry": func() (any, int, error) {
			book, err := settingsLorebookGetFresh(ctx, chat)
			if err != nil || len(book.Entries) == 0 {
				return nil, 0, err
			}
			return book.Entries[0], 1, nil
		},
		"list": func() (any, int, error) {
			s, err := presenceSettingsGet(ctx, chat)
			if err != nil {
				return nil, 0, err
			}
			return s.TopicList(), len(s.TopicList()), nil
		},
	} {
		var marks []string
		for range 2 {
			cache.ResetLocalForTest()
			value, n, err := load()
			if err != nil || n == 0 {
				t.Fatalf("%s: loaded %d, err %v", name, n, err)
			}
			marks = append(marks, settingsAuditMark(value))
		}
		if marks[0] != marks[1] {
			t.Errorf("%s: two loads of one value mark differently", name)
		}
	}
}
