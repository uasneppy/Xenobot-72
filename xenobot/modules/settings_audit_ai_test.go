//go:build testtools

package modules

import (
	"context"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func newAIAuditEnv(t *testing.T) *auditEnv {
	t.Helper()
	withChatProviders(t, true, true, true)
	e := newAuditEnv(t)
	t.Cleanup(func() {
		for _, model := range []any{&models.ChatPresence{}, &models.ChatConversation{}, &models.AISpamSettings{}} {
			db.DB.Where("chat_id = ?", e.chat.Id).Delete(model)
		}
	})
	return e
}

func TestSettingsAuditPresencePage(t *testing.T) {
	e := newAIAuditEnv(t)
	for _, set := range []func(context.Context, int64, bool, int64) error{chatconv.SetEnabled, chatconv.SetLogEnabled} {
		if err := set(context.Background(), e.chat.Id, true, 1); err != nil {
			t.Fatal(err)
		}
	}
	p := func(kind, control, value string) []string {
		return []string{"a", kind, "p", "pr", "t", control, "v", value}
	}
	e.run(t, "✨ Presence", []auditPress{
		{"consensus", p("tg", "c", "1"), []string{auditLine("Emoji consensus", "Off", "On")}, true},
		{"threshold", p("st", "ct", "5"), []string{auditLine("Consensus threshold", "3 members", "5 members")}, true},
		{"ai reactions", p("st", "ai", "l"), []string{auditLine("AI emoji reactions", "Off", "Low")}, true},
		{"cat", p("tg", "cs", "1"), []string{auditLine("Cat sticker replies", "Off", "On")}, true},
		{"ambient", p("tg", "ax", "1"), []string{auditLine("Ambient room context", "Off", "On")}, true},
		{"frequency", p("st", "qt", "3"), []string{auditLine("Text messages", "Normal", "Often")}, true},
		{"chime", p("st", "cn", "1"), []string{auditLine("Chime-ins", "Off", "Rare")}, true},
		{"tone", p("st", "tn", "1"), []string{auditLine("Tone", "Deadpan", "Warm")}, true},
		{"lore", p("tg", "lo", "1"), []string{auditLine("Group lore", "Off", "On")}, true},
		{"translate", p("tg", "tw", "1"), []string{auditLine("Translate", "Off", "On")}, true},
		{"morning", p("tg", "rn", "1"), []string{"<b>• Morning ritual:</b> Off (09:00) → On (09:00)\n"}, true},
		{"birthdays", p("tg", "bd", "1"), []string{"<b>• Birthdays:</b> Off (greeting at 09:00) → On (greeting at 09:00)\n"}, true},
		{"milestones", p("tg", "ms", "1"), []string{auditLine("Milestones", "Off", "On")}, true},
	})

	t.Run("typed topics and card are counted, never shown", func(t *testing.T) {
		e.t = t
		post := e.typed(t, []string{"a", "pw", "t", "k"}, "secrettopic, other")
		wantIn(t, post, "<b>• React only to:</b> 0 → 2\n")
		card := e.typed(t, []string{"a", "pw", "t", "d"}, "secretcard be kind")
		wantIn(t, card, "<b>• Character card:</b> Not set → Set\n")
		changed := e.typed(t, []string{"a", "pw", "t", "d"}, "secretcard two")
		wantIn(t, changed, "<b>• Character card:</b> changed\n")
		for _, p := range []string{post, card, changed} {
			if strings.Contains(p, "secret") {
				t.Errorf("typed words are in the post: %s", p)
			}
		}
		e.noPost(t, func() { e.press("a", "px", "t", "n") })
		cleared := e.onePost(t, func() { e.press("a", "px", "t", "k") })
		wantIn(t, cleared, "<b>• React only to:</b> 2 → 0\n")
	})
}

func TestSettingsAuditChatAndAISpam(t *testing.T) {
	withAISpamConfigured(t)
	e := newAIAuditEnv(t)
	p := func(page, kind, control, value string) []string {
		return []string{"a", kind, "p", page, "t", control, "v", value}
	}
	e.run(t, "🗨 Conversations", []auditPress{
		{"provider", p("p", "st", "m", "g"), []string{auditLine("Provider", "Anthropic (Claude)", "Google (Gemini)")}, true},
		{"audience", p("p", "st", "w", "a"), []string{"<b>• Who can talk to the bot:</b> Everyone → "}, true},
		{"log", p("p", "tg", "l", "1"), []string{auditLine("Message log", "Off", "On")}, true},
		{"judge", p("p", "st", "j", "p"), []string{auditLine("Judge verdict goes to", "Group", "Private chat")}, true},
		{"memory", p("p", "tg", "r", "1"), []string{auditLine("Member memories", "Off", "On")}, true},
	})
	t.Run("turning conversations on by the card", func(t *testing.T) {
		e.t = t
		e.noPost(t, func() { e.press(p("p", "tg", "e", "1")...) })
		post := e.onePost(t, func() { e.press("a", "py", "e", cardExpiry()) })
		wantIn(t, post, "🗨 Conversations\n", auditLine("Conversations", "Off", "On"))
	})
	e.run(t, "🧠 AI spam", []auditPress{
		{"mode", p("sp", "st", "m", "2"), []string{auditLine("Mode", "Off", "On")}, true},
		{"notice", p("sp", "tg", "n", "1"), []string{auditLine("Notice", "Off", "On")}, true},
		{"improve", p("sp", "tg", "h", "1"), []string{auditLine("Help improve the spam filter", "Off", "On")}, true},
	})
}
