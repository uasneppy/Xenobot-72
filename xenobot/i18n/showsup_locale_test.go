//go:build testtools

package i18n

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// showsUpKeyPrefix is the key family of Phase 39 (Shows Up) outside the settings menu; the settings_pa_ and
// settings_pe_ keys have their rows in settingsLocaleLimits.
const showsUpKeyPrefix = "showsup_"

// showsUpLimit is the length ceiling of one key in code points as written, placeholders included: English against
// max, every other language against other.
type showsUpLimit struct {
	max   int
	other int
}

// showsUpLocaleLimits has one row per showsup_ key. The test fails when it does not cover exactly those keys of every
// locale file, so a plan that adds a showsup_ key adds its row.
var showsUpLocaleLimits = map[string]showsUpLimit{
	// The translation header is sent as plain text, so it holds no markup at all.
	"showsup_translate_header":     {40, 50},
	"showsup_translate_header_cut": {70, 80},
	// The reminder's private confirmation, its delivery line and the label of their jump button are plain text too.
	"showsup_remind_confirm": {100, 120},
	"showsup_remind_line":    {50, 70},
	"showsup_remind_button":  {24, 28},
	// The heading of the developer /stats section; the code escapes it into a bold tag, so it holds no markup.
	"showsup_stats_heading": {64, 72},
}

// showsUpPlainKeys are the showsup_ keys sent with no parse mode: they may hold no tag and no entity.
var showsUpPlainKeys = []string{
	"showsup_translate_header", "showsup_translate_header_cut",
	"showsup_remind_confirm", "showsup_remind_line", "showsup_remind_button",
	"showsup_stats_heading",
}

// TestShowsUpLocaleKeys checks every showsup_ key in all 8 locales: present and not blank, within its ceiling, no
// markup other than b, i and code tags (none at all in a plain key), no printf verb, and the placeholders of en.yml.
func TestShowsUpLocaleKeys(t *testing.T) {
	english := loadStaffLocale(t, "en")
	for _, lang := range staffLocales {
		t.Run(lang, func(t *testing.T) {
			data := loadStaffLocale(t, lang)
			var failures []string
			for key := range data {
				if strings.HasPrefix(key, showsUpKeyPrefix) {
					if _, ok := showsUpLocaleLimits[key]; !ok {
						failures = append(failures, fmt.Sprintf("%s: the limits table has no row for %s", lang, key))
					}
				}
			}
			for key, limit := range showsUpLocaleLimits {
				text, isString := data[key].(string)
				if !isString || strings.TrimSpace(text) == "" {
					failures = append(failures, fmt.Sprintf("%s: missing, empty or non-string %s", lang, key))
					continue
				}
				ceiling := limit.other
				if lang == "en" {
					ceiling = limit.max
				}
				if runes := utf8.RuneCountInString(text); runes > ceiling {
					failures = append(failures, fmt.Sprintf("%s: %s has %d characters, ceiling %d", lang, key, runes, ceiling))
				}
				stripped := text
				if !slices.Contains(showsUpPlainKeys, key) {
					for _, tag := range []string{"<b>", "</b>", "<i>", "</i>", "<code>", "</code>"} {
						stripped = strings.ReplaceAll(stripped, tag, "")
					}
				}
				if strings.ContainsAny(stripped, "<>&`") || strings.Contains(stripped, "**") {
					failures = append(failures, fmt.Sprintf("%s: %s holds markup it may not hold", lang, key))
				}
				if settingsVerbPattern.MatchString(text) {
					failures = append(failures, fmt.Sprintf("%s: %s holds a printf verb", lang, key))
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
		})
	}
}
