//go:build testtools

package i18n

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// guardLocaleLimits is the length ceiling, in code points as written, of every guard_ key (the admin
// guard): English first, then every other language. The buttons stay short, and an answer to a button
// press stays within Telegram's 200.
var guardLocaleLimits = map[string][2]int{
	"guard_blocked":         {80, 120},
	"guard_alert":           {180, 230},
	"guard_alert_lockdown":  {150, 190},
	"guard_alert_anonymous": {160, 190},
	"guard_alert_by_hand":   {180, 200},
	"guard_alert_more":      {20, 24},
	"guard_btn_fine":        {20, 24},
	"guard_btn_remove":      {20, 28},
	"guard_done_fine":       {70, 90},
	"guard_done_removed":    {60, 70},
	"guard_done_refused":    {110, 140},
	"guard_done_ended":      {40, 60},
	"guard_not_owner":       {50, 70},
	"guard_failed":          {60, 70},
}

// TestGuardLocaleKeys checks every guard_ key in all 8 locales: present, within its ceiling, no
// markup, and the placeholders of en.yml.
func TestGuardLocaleKeys(t *testing.T) {
	english := loadStaffLocale(t, "en")
	for _, lang := range staffLocales {
		data := loadStaffLocale(t, lang)
		var failures []string
		for key := range data {
			if _, ok := guardLocaleLimits[key]; !ok && strings.HasPrefix(key, "guard_") {
				failures = append(failures, fmt.Sprintf("%s: the limits table has no row for %s", lang, key))
			}
		}
		for key, limit := range guardLocaleLimits {
			text, isString := data[key].(string)
			ceiling := limit[1]
			if lang == "en" {
				ceiling = limit[0]
			}
			switch {
			case !isString || strings.TrimSpace(text) == "":
				failures = append(failures, fmt.Sprintf("%s: missing or empty %s", lang, key))
			case utf8.RuneCountInString(text) > ceiling:
				failures = append(failures, fmt.Sprintf("%s: %s has %d characters, ceiling %d",
					lang, key, utf8.RuneCountInString(text), ceiling))
			case strings.ContainsAny(text, "<>&`"):
				failures = append(failures, fmt.Sprintf("%s: %s holds markup", lang, key))
			}
			englishText, _ := english[key].(string)
			if got, want := staffPlaceholders(text), staffPlaceholders(englishText); !slices.Equal(got, want) {
				failures = append(failures, fmt.Sprintf("%s: %s has placeholders %v, en.yml has %v", lang, key, got, want))
			}
		}
		slices.Sort(failures)
		for _, failure := range failures {
			t.Error(failure)
		}
	}
}
