package modules

import (
	"reflect"
	"testing"
)

func TestChatRewriteTable(t *testing.T) {
	var names []string
	for _, r := range chatRewriteRules {
		names = append(names, r.Name)
	}
	if want := []string{"reasoning", "links", "handles"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("rule order = %v, want %v", names, want)
	}

	t.Run("brief lane never strips reasoning", func(t *testing.T) {
		for _, c := range filterLegacyCases() {
			if c.stripped == c.in {
				continue
			}
			got := chatRewrite(chatLaneBrief, c.in)
			for _, r := range chatRewriteRules {
				if r.Name == "reasoning" && r.Lanes&chatLaneBrief != 0 {
					t.Fatalf("reasoning rule covers the brief lane")
				}
			}
			if chatSanitizeText(c.in) != chatSanitizeText(got) {
				t.Errorf("%s: brief lane output differs from sanitize of input", c.name)
			}
		}
	})

	t.Run("every rule is idempotent", func(t *testing.T) {
		for _, r := range chatRewriteRules {
			for _, c := range filterLegacyCases() {
				once := r.Apply(c.in)
				if twice := r.Apply(once); twice != once {
					t.Errorf("rule %s on %s: twice = %q, once = %q", r.Name, c.name, twice, once)
				}
			}
		}
		for _, lane := range []chatRewriteLane{chatLaneReply, chatLaneChime, chatLaneBrief} {
			for _, c := range filterLegacyCases() {
				once := chatRewrite(lane, c.in)
				if twice := chatRewrite(lane, once); twice != once {
					t.Errorf("lane %d on %s is not idempotent", lane, c.name)
				}
			}
		}
	})
}
