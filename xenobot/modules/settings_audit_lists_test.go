//go:build testtools

package modules

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	db_filters "github.com/uasneppy/Xenobot-72/xenobot/db/filters"
	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	db_notes "github.com/uasneppy/Xenobot-72/xenobot/db/notes"
	db_reactions "github.com/uasneppy/Xenobot-72/xenobot/db/reactions"
)

// typed presses an Add button and sends each text as a private message of the owner; the last one
// is the write.
func (e *auditEnv) typed(t *testing.T, add []string, texts ...string) string {
	t.Helper()
	e.noPost(t, func() { e.press(add...) })
	for _, text := range texts[:len(texts)-1] {
		e.noPost(t, func() { sendPrivateMessage(e.settingsEnv, e.owner, gotgbot.Message{Text: text}) })
	}
	return e.onePost(t, func() {
		sendPrivateMessage(e.settingsEnv, e.owner, gotgbot.Message{Text: texts[len(texts)-1]})
	})
}

func wantIn(t *testing.T, post string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(post, want) {
			t.Errorf("post lacks %q:\n%s", want, post)
		}
	}
}

func cardExpiry() string { return strconv.FormatInt(time.Now().Unix()/60+5, 10) }

// readyKnowledge makes the knowledge base's Add open: an embedding key, recall and the log on.
func readyKnowledge(t *testing.T, chatID int64) {
	t.Helper()
	for _, set := range []func(context.Context, int64, bool, int64) error{
		chatconv.SetRecallEnabled, chatconv.SetEnabled, chatconv.SetLogEnabled,
	} {
		if err := set(context.Background(), chatID, true, 1); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = knowledgebase.DeleteChat(context.Background(), chatID) })
}

func newListAuditEnv(t *testing.T) *auditEnv {
	t.Helper()
	withChatProviders(t, true, true, true)
	e := newAuditEnv(t)
	settingsListCleanup(t, e.chat.Id)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.Reactions{})
		db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.ChatLorebookEntry{})
	})
	return e
}

func TestSettingsAuditLists(t *testing.T) {
	ctx := context.Background()
	e := newListAuditEnv(t)

	t.Run("blacklist", func(t *testing.T) {
		e.t = t
		post := e.typed(t, []string{"a", "bn"}, "spam")
		wantIn(t, post, "🔤 Blacklist\n", "<b>• Added:</b> spam\n")
		if strings.Contains(post, "Action:") {
			t.Errorf("a first word changed no action: %s", post)
		}
		post = e.onePost(t, func() { e.press("a", "bs", "v", "ban") })
		wantIn(t, post, auditLine("Action", "Warn", "Ban"))
		e.noPost(t, func() { e.press("a", "bs", "v", "ban") })
		post = e.onePost(t, func() { e.press("a", "bf", "v", "1") })
		wantIn(t, post, auditLine("Catch disguised words", "Off", "On"))

		rows, err := blacklists.ListBlacklistEntriesFresh(ctx, e.chat.Id)
		if err != nil || len(rows) != 1 {
			t.Fatalf("rows = %v, %v", rows, err)
		}
		id := strconv.Itoa(int(rows[0].ID))
		e.noPost(t, func() { e.press("a", "bx", "r", id, "v", "1") })
		e.noPost(t, func() { e.press("a", "by", "r", id, "e", "1") })
		post = e.onePost(t, func() { e.press("a", "by", "r", id, "e", cardExpiry()) })
		wantIn(t, post, "<b>• Removed:</b> spam\n")
		e.noPost(t, func() { e.press("a", "by", "r", id, "e", cardExpiry()) })
	})

	t.Run("filters", func(t *testing.T) {
		e.t = t
		post := e.typed(t, []string{"a", "ia"}, "hello", "secretreply one")
		wantIn(t, post, "<b>• Added:</b> hello\n")
		if strings.Contains(post, "secretreply") {
			t.Errorf("the reply is in the post: %s", post)
		}
		row, err := db_filters.ListFilterEntriesFresh(ctx, e.chat.Id)
		if err != nil || len(row) != 1 {
			t.Fatalf("filters = %v, %v", row, err)
		}
		post = e.onePost(t, func() { e.press("a", "iy", "r", strconv.Itoa(int(row[0].ID)), "e", cardExpiry()) })
		wantIn(t, post, "<b>• Removed:</b> hello\n")
	})

	t.Run("notes", func(t *testing.T) {
		e.t = t
		post := e.typed(t, []string{"a", "ea"}, "rulesnote", "secretcontent")
		wantIn(t, post, "<b>• Added:</b> rulesnote\n")
		if strings.Contains(post, "secretcontent") {
			t.Errorf("the content is in the post: %s", post)
		}
		rows, err := db_notes.ListNoteEntriesFresh(ctx, e.chat.Id)
		if err != nil || len(rows) != 1 {
			t.Fatalf("notes = %v, %v", rows, err)
		}
		post = e.onePost(t, func() { e.press("a", "ey", "r", strconv.Itoa(int(rows[0].ID)), "e", cardExpiry()) })
		wantIn(t, post, "<b>• Removed:</b> rulesnote\n")
	})

	t.Run("reactions", func(t *testing.T) {
		e.t = t
		post := e.typed(t, []string{"a", "xa"}, "cake 👍")
		wantIn(t, post, "<b>• Added:</b> cake (👍)\n")
		rows, err := db_reactions.ListReactionEntriesFresh(ctx, e.chat.Id)
		if err != nil || len(rows) != 1 {
			t.Fatalf("reactions = %v, %v", rows, err)
		}
		id := strconv.Itoa(int(rows[0].ID))
		post = e.onePost(t, func() { e.press("a", "xs", "r", id, "k", "wb", "v", "1") })
		wantIn(t, post, "<b>• cake:</b> changed\n")
		e.noPost(t, func() { e.press("a", "xs", "r", id, "k", "wb", "v", "1") })
		post = e.onePost(t, func() { e.press("a", "xy", "r", id, "e", cardExpiry()) })
		wantIn(t, post, "<b>• Removed:</b> cake (👍)\n")
	})

	t.Run("reason shortcuts", func(t *testing.T) {
		e.t = t
		post := e.typed(t, []string{"a", "sm"}, "flood", "secretreason text")
		wantIn(t, post, "<b>• Added:</b> flood\n")
		if strings.Contains(post, "secretreason") {
			t.Errorf("the reason is in the post: %s", post)
		}
	})

	t.Run("lorebook", func(t *testing.T) {
		e.t = t
		post := e.typed(t, []string{"a", "un"}, "Titleone", "secretlore text")
		wantIn(t, post, "<b>• Added:</b> Titleone\n")
		if strings.Contains(post, "secretlore") {
			t.Errorf("the content is in the post: %s", post)
		}
		book, err := lorebook.GetFresh(ctx, e.chat.Id)
		if err != nil || len(book.Entries) != 1 {
			t.Fatalf("lorebook = %v, %v", book, err)
		}
		id := strconv.FormatInt(book.Entries[0].ID, 10)
		post = e.onePost(t, func() { e.press("a", "us", "r", id, "t", "al", "v", "1") })
		wantIn(t, post, "<b>• Titleone:</b> changed\n")
		post = e.onePost(t, func() { e.press("a", "ud", "r", id, "e", cardExpiry()) })
		wantIn(t, post, "<b>• Removed:</b> Titleone\n")
	})

	t.Run("knowledge", func(t *testing.T) {
		e.t = t
		readyKnowledge(t, e.chat.Id)
		post := e.typed(t, []string{"a", "qn"}, "Secret first line\nand more")
		wantIn(t, post, "<b>• Documents:</b> 0 of 5 → 1 of 5\n")
		if strings.Contains(post, "Secret first line") {
			t.Errorf("the title is in the post: %s", post)
		}
	})
}

func TestSettingsAuditProtection(t *testing.T) {
	e := newListAuditEnv(t)
	post := e.onePost(t, func() { e.press("a", "ry", "e", cardExpiry(), "v", "255") })
	wantIn(t, post, auditLine("Captcha", "Off", "On"), auditLine("Links", "Off", "On"), auditLine("Catch disguised words", "Off", "On"))
	e.noPost(t, func() { e.press("a", "ry", "e", cardExpiry(), "v", "255") })
}
