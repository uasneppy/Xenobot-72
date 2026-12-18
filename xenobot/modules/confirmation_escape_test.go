//go:build testtools

package modules

import (
	"fmt"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/filters"
	"github.com/uasneppy/Xenobot-72/xenobot/db/notes"
)

// TestFilterAndNoteConfirmationsEscapeTheName is the regression test of review B28: the four confirmation
// replies of /filter, /stop, /save and /clear splice the typed name into HTML, so a name with <, > or & must
// be escaped. Before, the name went in raw, Telegram refused the reply as malformed HTML and the admin saw
// nothing although the filter or note was stored or removed.
func TestFilterAndNoteConfirmationsEscapeTheName(t *testing.T) {
	withRealLocales(t)
	const name = "a<b>&c"
	const shown = "a&lt;b&gt;&amp;c"

	filterChat := filterApplyChat(t)
	want := fmt.Sprintf(removeNameLocale(t, "filters_added_success"), shown)
	if got := removeNameReply(t, filtersModule.addFilter, filterChat, "/filter "+name+" hi there"); got != want {
		t.Errorf("/filter replied %q, want %q", got, want)
	}
	if !filters.DoesFilterExists(filterChat, name) {
		t.Fatal("/filter did not store the keyword as typed")
	}
	want = fmt.Sprintf(removeNameLocale(t, "filters_removed_success"), shown)
	if got := removeNameReply(t, filtersModule.rmFilter, filterChat, "/stop "+name); got != want {
		t.Errorf("/stop replied %q, want %q", got, want)
	}
	if filters.DoesFilterExists(filterChat, name) {
		t.Error("/stop left the filter stored")
	}

	noteChat := noteApplyChat(t)
	want = fmt.Sprintf(removeNameLocale(t, "notes_save_success"), shown, shown, shown)
	if got := removeNameReply(t, notesModule.addNote, noteChat, "/save "+name+" Be kind"); got != want {
		t.Errorf("/save replied %q, want %q", got, want)
	}
	if !notes.DoesNoteExists(noteChat, name) {
		t.Fatal("/save did not store the name as typed")
	}
	want = fmt.Sprintf(removeNameLocale(t, "notes_removed_success"), shown)
	if got := removeNameReply(t, notesModule.rmNote, noteChat, "/clear "+name); got != want {
		t.Errorf("/clear replied %q, want %q", got, want)
	}
	if notes.DoesNoteExists(noteChat, name) {
		t.Error("/clear left the note stored")
	}
}
