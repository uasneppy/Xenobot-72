//go:build testtools

package modules

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/rules"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// TestChatRequestCarriesGroupRules: a conversation reply carries the group's rules in the cached
// background, and a group with none, or rules that cannot be read, sends what it sent before.
func TestChatRequestCarriesGroupRules(t *testing.T) {
	env := newChatEnv(t)
	t.Cleanup(func() { db.DB.Where("chat_id = ?", env.chatID).Delete(&models.RulesSettings{}) })
	ask := func() chatRequest {
		t.Helper()
		before := len(env.provider.calls())
		env.deliver(env.mention(env.member("Alice"), "what is not allowed here?"))
		calls := env.provider.calls()
		if len(calls) != before+1 {
			t.Fatalf("provider calls = %d, want one more than %d", len(calls), before)
		}
		return calls[before]
	}

	without := ask()
	var rows int64
	db.DB.Model(&models.RulesSettings{}).Where("chat_id = ?", env.chatID).Count(&rows)
	if rows != 0 {
		t.Errorf("a reply created %d rules rows", rows)
	}
	if strings.Contains(without.Background, "rules, written by its admins") {
		t.Fatalf("a group with no rules has a rules section: %q", without.Background)
	}

	if err := rules.SetChatRules(env.chatID, "<b>No ads</b> &amp; no flooding"); err != nil {
		t.Fatal(err)
	}
	with := ask()
	want := chatprompt.RulesSection("<b>No ads</b> &amp; no flooding")
	if want == "" || with.Background != without.Background+want {
		t.Errorf("Background = %q, want it to end with %q", with.Background, want)
	}
	if strings.Contains(with.Static+with.Dynamic+with.User, "no flooding") {
		t.Error("the rules reached more than the background")
	}

	if err := rules.SetPrivateRules(env.chatID, true); err != nil {
		t.Fatal(err)
	}
	if private := ask(); private.Background != without.Background {
		t.Errorf("rules sent in private only reached the conversation: %q", private.Background)
	}
	if err := rules.SetPrivateRules(env.chatID, false); err != nil {
		t.Fatal(err)
	}

	chatSwap(t, &chatRulesRead, func(context.Context, int64) (*models.RulesSettings, error) {
		return &models.RulesSettings{Rules: "No ads"}, errors.New("database down")
	})
	if failed := ask(); failed.Background != without.Background {
		t.Errorf("an unreadable row changed the background: %q", failed.Background)
	}
}

// TestChatRulesGuards: the group's rules reach the conversation reply alone, never a chime-in, a brief, a
// verdict, a reaction, a ritual or another lane.
func TestChatRulesGuards(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string][]string{
		"job.rules":     {"chat_run.go", "chat_prompt.go"},
		"chatRulesFor(": {"chat_run.go", "chat_rules.go"},
		"RulesSection(": nil,
		"chatRulesRead": {"chat_rules.go"},
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		body, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for word, files := range allowed {
			if !strings.Contains(string(body), word) {
				continue
			}
			seen[word] = true
			if !strings.Contains(" "+strings.Join(files, " ")+" ", " "+name+" ") {
				t.Errorf("%s uses %s: the group's rules go with a conversation reply alone", name, word)
			}
		}
	}
	for word, files := range allowed {
		if len(files) > 0 && !seen[word] {
			t.Errorf("no file uses %s: the guard guards nothing", word)
		}
	}
}
