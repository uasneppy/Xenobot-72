//go:build testtools

package modules

import (
	"fmt"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/filters"
	"github.com/uasneppy/Xenobot-72/xenobot/db/notes"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// removeNameReply runs /stop or /clear as the chat's creator and returns the text of the one reply.
func removeNameReply(t *testing.T, run func(*gotgbot.Bot, *ext.Context) error, chatID int64, text string) string {
	t.Helper()
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: chatID, Type: "supergroup", Title: "Names Chat"}
	admin := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	if err := run(bot, newModuleMessageContext(bot, chat, admin, text)); err != ext.EndGroups {
		t.Fatalf("%q error = %v, want EndGroups", text, err)
	}
	calls := client.callsFor("sendMessage")
	if len(calls) != 1 {
		t.Fatalf("%q: sendMessage calls = %d, want 1", text, len(calls))
	}
	reply, _ := calls[0].Params["text"].(string)
	return reply
}

// removeNameLocale returns the Ukrainian text of a locale key and fails when the key is missing.
func removeNameLocale(t *testing.T, key string) string {
	t.Helper()
	text, err := i18n.MustNewTranslator("uk").GetString(key)
	if err != nil || text == "" {
		t.Fatalf("locale key %s missing: %v", key, err)
	}
	return text
}

// TestStopRemovesFilterNamedInAnyScript is the regression test of review B4 for /stop: the unquoted keyword
// is the first word in any script, so a Ukrainian keyword is found and removed, a keyword that ends in a
// digit is not cut down to the digit, and an empty quoted form is refused instead of looked up.
func TestStopRemovesFilterNamedInAnyScript(t *testing.T) {
	withRealLocales(t)
	removed := removeNameLocale(t, "filters_removed_success")
	required := removeNameLocale(t, "filters_remove_keyword_required")
	chatID := filterApplyChat(t)
	filterApplySeed(t, chatID, "привіт", "привіт2", "2", "#тег", "hello")

	if got, want := removeNameReply(t, filtersModule.rmFilter, chatID, "/stop Привіт"), fmt.Sprintf(removed, "Привіт"); got != want {
		t.Errorf("/stop Привіт replied %q, want %q", got, want)
	}
	if filters.DoesFilterExists(chatID, "привіт") {
		t.Error("/stop Привіт left the filter stored")
	}

	if got, want := removeNameReply(t, filtersModule.rmFilter, chatID, "/stop привіт2 зайве"), fmt.Sprintf(removed, "привіт2"); got != want {
		t.Errorf("/stop привіт2 replied %q, want %q", got, want)
	}
	if filters.DoesFilterExists(chatID, "привіт2") {
		t.Error("/stop привіт2 left the filter stored")
	}
	if !filters.DoesFilterExists(chatID, "2") {
		t.Error("/stop привіт2 removed the filter named 2")
	}

	if got, want := removeNameReply(t, filtersModule.rmFilter, chatID, "/stop #тег"), fmt.Sprintf(removed, "#тег"); got != want {
		t.Errorf("/stop #тег replied %q, want %q", got, want)
	}
	if filters.DoesFilterExists(chatID, "#тег") {
		t.Error("/stop #тег left the filter stored")
	}

	if got := removeNameReply(t, filtersModule.rmFilter, chatID, `/stop ""`); got != required {
		t.Errorf(`/stop "" replied %q, want %q`, got, required)
	}
	for _, kept := range []string{"2", "hello"} {
		if !filters.DoesFilterExists(chatID, kept) {
			t.Errorf("filter %q is gone, want it kept", kept)
		}
	}
}

// TestClearRemovesNoteNamedInAnyScript is the regression test of review B4 for /clear: the name is read once
// as the first word in any script (without its leading #), so the note that is checked, deleted and named in
// the reply is the same one. Before, /clear правила deleted nothing and reported an empty name, and
// /clear правила2 deleted the note named 2.
func TestClearRemovesNoteNamedInAnyScript(t *testing.T) {
	withRealLocales(t)
	removed := removeNameLocale(t, "notes_removed_success")
	required := removeNameLocale(t, "notes_remove_keyword_required")
	missing := removeNameLocale(t, "notes_not_exists")
	chatID := noteApplyChat(t)
	noteApplySeed(t, chatID, "правила", "правила2", "2", "faq")

	if got, want := removeNameReply(t, notesModule.rmNote, chatID, "/clear правила2"), fmt.Sprintf(removed, "правила2"); got != want {
		t.Errorf("/clear правила2 replied %q, want %q", got, want)
	}
	if notes.DoesNoteExists(chatID, "правила2") {
		t.Error("/clear правила2 left the note stored")
	}
	for _, kept := range []string{"правила", "2"} {
		if !notes.DoesNoteExists(chatID, kept) {
			t.Errorf("/clear правила2 removed the note %q", kept)
		}
	}

	if got, want := removeNameReply(t, notesModule.rmNote, chatID, "/clear  #Правила зайве"), fmt.Sprintf(removed, "Правила"); got != want {
		t.Errorf("/clear #Правила replied %q, want %q", got, want)
	}
	if notes.DoesNoteExists(chatID, "правила") {
		t.Error("/clear #Правила left the note stored")
	}

	if got := removeNameReply(t, notesModule.rmNote, chatID, "/clear привіт"); got != missing {
		t.Errorf("/clear привіт replied %q, want %q", got, missing)
	}
	if got := removeNameReply(t, notesModule.rmNote, chatID, "/clear #"); got != required {
		t.Errorf("/clear # replied %q, want %q", got, required)
	}
	for _, kept := range []string{"2", "faq"} {
		if !notes.DoesNoteExists(chatID, kept) {
			t.Errorf("note %q is gone, want it kept", kept)
		}
	}
}
