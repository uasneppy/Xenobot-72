package modules

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/notes"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// TestNoteOverwriteCardRefusesAnotherAdmin proves another admin's tap on a /save overwrite
// card neither applies nor burns it: the card stays for the admin who made it (MMZ-11).
func TestNoteOverwriteCardRefusesAnotherAdmin(t *testing.T) {
	client := newModuleBotClient()
	otherID := uniqueLinkOwnerID()
	client.responses["getChatAdministrators"] = json.RawMessage(fmt.Sprintf(
		`[{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"Xenobot-72"},"can_change_info":true,"can_restrict_members":true},`+
			`{"status":"administrator","user":{"id":%d,"is_bot":false,"first_name":"Other"},"can_change_info":true}]`,
		otherID,
	))
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Notes Chat"}
	creator := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	other := gotgbot.User{Id: otherID, FirstName: "Other"}
	t.Cleanup(func() {
		_ = notes.RemoveAllNotes(chat.Id)
		cache.InvalidateAdminCache(chat.Id)
	})
	if err := notes.AddNote(chat.Id, "rules", "old", "", nil, db.TEXT, false, false, false, false, false, false); err != nil {
		t.Fatalf("AddNote: %v", err)
	}
	token := "owner-note-token"
	if err := setNoteOverwriteCache(token, overwriteNote{
		overwriteBase: overwriteBase{ChatID: chat.Id, UserID: creator.Id, ItemName: "rules", Text: "new", DataType: db.TEXT},
	}); err != nil {
		t.Fatalf("setNoteOverwriteCache: %v", err)
	}
	t.Cleanup(func() { deleteNoteOverwriteCache(token) })

	press := func(from gotgbot.User, action string) {
		t.Helper()
		ctx := newModuleCallbackContext(bot, chat, from, encodeCallbackData("notes.overwrite", map[string]string{"a": action, "t": token}))
		if err := notesModule.noteOverWriteHandler(bot, ctx); err != ext.EndGroups {
			t.Fatalf("noteOverWriteHandler(%s by %d) error = %v, want EndGroups", action, from.Id, err)
		}
	}

	press(other, "yes")
	press(other, "no")
	if _, err := getOverwriteCache[overwriteNote](noteOverwriteCacheKey(token)); err != nil {
		t.Fatalf("another admin's taps consumed the card: %v", err)
	}
	if got := notes.GetNote(chat.Id, "rules").NoteContent; got != "old" {
		t.Fatalf("note content after another admin's tap = %q, want old", got)
	}
	if calls := client.callsFor("editMessageText"); len(calls) != 0 {
		t.Fatalf("editMessageText calls = %d, want the card left as it is", len(calls))
	}

	press(creator, "yes")
	if got := notes.GetNote(chat.Id, "rules").NoteContent; got != "new" {
		t.Fatalf("note content after the creator's Yes = %q, want new", got)
	}
}
