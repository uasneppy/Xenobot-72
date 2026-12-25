package modules

import (
	"reflect"
	"strings"
	"testing"
)

func TestChatRewriteTable(t *testing.T) {
	var names []string
	for _, r := range chatRewriteRules {
		names = append(names, r.Name)
	}
	if want := []string{"reasoning", "links", "bare domains", "handles"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("rule order = %v, want %v", names, want)
	}

	t.Run("brief lane never strips reasoning", func(t *testing.T) {
		for _, r := range chatRewriteRules {
			if r.Name == "reasoning" && r.Lanes&chatLaneBrief != 0 {
				t.Fatalf("reasoning rule covers the brief lane")
			}
		}
		seen := 0
		for _, c := range filterLegacyCases() {
			if c.stripped == c.in {
				continue
			}
			seen++
			if got := strings.TrimSpace(chatRewrite(chatLaneBrief, c.in)); got != c.sanitized {
				t.Errorf("%s: brief lane = %q, want %q", c.name, got, c.sanitized)
			}
		}
		if seen == 0 {
			t.Fatal("no golden case is planning-shaped")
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
