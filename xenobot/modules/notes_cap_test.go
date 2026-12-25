//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/notes"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/content"
)

// A chat holds at most notes.MaxNotes notes. One that already has more keeps them readable, and an
// existing note can still be replaced.
func TestNotesCap(t *testing.T) {
	withRealLocales(t)
	ctx := context.Background()
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Facility"}
	admin := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	tr := i18n.MustNewTranslator("uk")
	seed := func(from, to int) {
		names := make([]string, 0, to-from)
		for i := from; i < to; i++ {
			names = append(names, fmt.Sprintf("note%d", i))
		}
		noteApplySeed(t, chat.Id, names...)
	}
	count := func() int64 {
		n, err := notes.CountNotesFresh(ctx, chat.Id)
		if err != nil {
			t.Fatalf("CountNotesFresh: %v", err)
		}
		return n
	}

	seed(0, notes.MaxNotes-1)
	if got := applyNoteAdd(ctx, chat.Id, noteApplyInput("last")).Outcome; got != noteAdded {
		t.Fatalf("the note that fills the list = %v, want added", got)
	}

	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	if err := notesModule.addNote(bot, newModuleMessageContext(bot, chat, admin, "/save onemore body")); err != ext.EndGroups {
		t.Fatalf("/save: %v", err)
	}
	if got := flowLastText(client, chat.Id); got != noteCapText(tr) || !strings.Contains(got, fmt.Sprint(notes.MaxNotes)) {
		t.Fatalf("/save at the cap answered %q", got)
	}
	if text, err := settingsNotesCheck(ctx, chat.Id, "onemore", tr); err != nil || text != noteCapText(tr) {
		t.Fatalf("the page's name check = %q, %v", text, err)
	}
	result := settingsNotesApply(ctx, chat.Id, "onemore", content.ExtractResult{Text: "body"}, tr)
	if result.Outcome != settingsListApplyTaken || result.Text != noteCapText(tr) {
		t.Fatalf("the page's add = %+v", result)
	}
	if got := applyNoteAdd(ctx, chat.Id, noteApplyInput("last")).Outcome; got != noteExists {
		t.Fatalf("an existing name at the cap = %v, want exists (it can be overwritten)", got)
	}
	if got := count(); got != notes.MaxNotes {
		t.Fatalf("stored notes = %d, want %d", got, notes.MaxNotes)
	}

	seed(notes.MaxNotes, notes.MaxNotes+50)
	entries, err := settingsNotesRead(ctx, chat.Id)
	if err != nil || len(entries) != notes.MaxNotes+50 {
		t.Fatalf("a longer list from before the cap reads %d entries, %v", len(entries), err)
	}
}
