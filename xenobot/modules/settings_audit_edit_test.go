//go:build testtools

package modules

import (
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestSettingsAuditEditorPages(t *testing.T) {
	e := newAuditEnv(t)
	t.Cleanup(func() {
		for _, model := range []any{&models.GreetingSettings{}, &models.RulesSettings{}} {
			db.DB.Where("chat_id = ?", e.chat.Id).Delete(model)
		}
	})
	e.run(t, "🎉 Welcome", []auditPress{
		{"off", []string{"a", "tg", "p", "w", "t", "e", "v", "0"}, []string{auditLine("Welcome", "On", "Off")}, true},
		{"delete last", []string{"a", "tg", "p", "w", "t", "d", "v", "1"}, []string{auditLine("Delete last welcome", "Off", "On")}, true},
	})
	e.run(t, "👋 Goodbye", []auditPress{
		{"delete last", []string{"a", "tg", "p", "g", "t", "d", "v", "1"}, []string{auditLine("Delete last goodbye", "Off", "On")}, true},
	})
	t.Run("typed welcome text, its change and its removal", func(t *testing.T) {
		e.t = t
		post := e.typed(t, []string{"a", "ws", "t", "x"}, "secretwelcome")
		wantIn(t, post, "<b>• Text:</b> Default → Set")
		post2 := e.typed(t, []string{"a", "ws", "t", "x"}, "secretwelcom2")
		wantIn(t, post2, "<b>• Text:</b> changed\n")
		post3 := e.onePost(t, func() { e.press("a", "wr", "t", "x") })
		wantIn(t, post3, "<b>• Text:</b> Set")
		for _, p := range []string{post, post2, post3} {
			if strings.Contains(p, "secretwelcom") {
				t.Errorf("the text is in the post: %s", p)
			}
		}
		e.noPost(t, func() { e.press("a", "wr", "t", "x") })
	})
	t.Run("typed rules", func(t *testing.T) {
		e.t = t
		post := e.typed(t, []string{"a", "rs", "t", "x"}, "secretrules")
		wantIn(t, post, "📜 Rules\n", "<b>• Text:</b> ")
		if strings.Contains(post, "secretrules") {
			t.Errorf("the text is in the post: %s", post)
		}
	})
}

func TestSettingsAuditMessagePages(t *testing.T) {
	e := newAuditEnv(t)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.ChatEventMessage{})
		db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.ChatEventMessageOptions{})
	})
	e.run(t, "📨 Messages", []auditPress{
		{"silent", []string{"a", "hq", "k", "bn", "v", "1"}, []string{auditLine("Admin actions · Ban · Silent", "Off", "On")}, true},
		{"private copy", []string{"a", "hp", "k", "bn", "v", "1"}, []string{auditLine("Admin actions · Ban · Private copy", "Off", "On")}, true},
		{"option", []string{"a", "ho", "t", "d", "v", "1"}, []string{auditLine("Details button", "Off", "On")}, true},
		{"plain tone", []string{"a", "ht", "v", "1"}, []string{auditLine("Plain tone", "Off", "On")}, true},
	})
	t.Run("typed event text", func(t *testing.T) {
		e.t = t
		post := e.typed(t, []string{"a", "hs", "k", "bn", "t", "x"}, "secretban")
		wantIn(t, post, "📨 Messages\n", "<b>• Admin actions · Ban · Text:</b> Default → Set")
		if strings.Contains(post, "secretban") {
			t.Errorf("the text is in the post: %s", post)
		}
		post = e.onePost(t, func() { e.press("a", "hr", "k", "bn", "t", "x") })
		wantIn(t, post, "<b>• Admin actions · Ban · Text:</b> Set")
	})
}

func TestSettingsAuditMreqAndDeletion(t *testing.T) {
	e := newAuditEnv(t)
	t.Cleanup(func() {
		for _, model := range []any{&models.ChatRequirements{}, &models.DeleteRule{}} {
			db.DB.Where("chat_id = ?", e.chat.Id).Delete(model)
		}
	})
	e.run(t, "🛂 Requirements", []auditPress{
		{"warn", []string{"a", "st", "p", "m", "t", "ln", "v", "1"}, []string{auditLine("Must have a last name", "Off", "Warn")}, true},
		{"card ask", []string{"a", "my", "t", "un", "v", "3", "e", cardExpiry()}, []string{auditLine("Must have a username", "Off", "Ban")}, true},
		{"join", []string{"a", "tg", "p", "m", "t", "j", "v", "1"}, []string{auditLine("Check on join", "Off", "On")}, true},
	})
	e.run(t, "🧹 Deletion", []auditPress{
		{"service", []string{"a", "st", "p", "d", "t", "sj", "v", "600"}, []string{"<b>• Service messages · Member joined:</b> "}, true},
		{"member", []string{"a", "st", "p", "d", "t", "mc", "v", "0"}, []string{"<b>• Member messages · Commands:</b> "}, true},
	})
}
