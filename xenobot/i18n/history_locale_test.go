//go:build testtools

package i18n

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// historyLocaleLimits has one row per history_ and why_ key (Phase 51, /history and /why): the length ceiling in code
// points as written, placeholders included. The test fails when the rows do not cover exactly those keys of every
// locale file, so a plan that adds one adds its row here. history_help_msg is a help page, held by the help tests.
var historyLocaleLimits = map[string]int{
	"history_usage":                 200,
	"history_sent":                  120,
	"history_start_first":           160,
	"history_btn_start":             32,
	"history_failed":                120,
	"history_unavailable":           160,
	"history_title":                 60,
	"history_user":                  30,
	"history_none":                  80,
	"history_totals":                30,
	"history_range":                 60,
	"history_action_warn":           24,
	"history_action_unwarn":         24,
	"history_action_resetwarns":     24,
	"history_action_mute":           24,
	"history_action_unmute":         24,
	"history_action_kick":           24,
	"history_action_ban":            24,
	"history_action_unban":          24,
	"history_action_delete":         24,
	"history_action_reactions":      24,
	"history_action_reactions_kept": 24,
	"history_who_staff":             24,
	"why_private":                   120,
	"why_btn_open":                  32,
	"why_title":                     90,
	"why_nothing":                   120,
	"why_a_group":                   24,
	"why_ended":                     24,
	"why_appeal":                    24,
	"why_more":                      80,
	"why_ai_hint":                   110,
	"why_failed":                    120,
}

func TestHistoryLocaleKeys(t *testing.T) {
	for _, code := range staffLocales {
		values := loadStaffLocale(t, code)
		var keys []string
		for key, value := range values {
			if !strings.HasPrefix(key, "history_") && !strings.HasPrefix(key, "why_") || key == "history_help_msg" {
				continue
			}
			keys = append(keys, key)
			text, _ := value.(string)
			if limit := historyLocaleLimits[key]; strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > limit {
				t.Errorf("%s: %s = %q, want 1 to %d code points", code, key, value, limit)
			}
		}
		if len(keys) != len(historyLocaleLimits) {
			slices.Sort(keys)
			t.Errorf("%s: %d history_ and why_ keys, want %d: %v", code, len(keys), len(historyLocaleLimits), keys)
		}
	}
}
