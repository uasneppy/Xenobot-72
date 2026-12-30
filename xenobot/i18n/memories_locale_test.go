//go:build testtools

package i18n

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// memoriesLocaleLimit is the length ceiling of one memories_ key in code points as written, placeholders
// and markup included: English against max, every other language against other.
type memoriesLocaleLimit struct {
	max   int
	other int
}

// memoriesLocaleLimits has one row per memories_ key (the /memories inspector, Phase 46). The test fails
// when it does not cover exactly those keys of every locale file, so a change that adds a key adds its row.
// Keys that label a button (memories_btn_*, memories_pm_group_btn) are plain text with no markup.
var memoriesLocaleLimits = map[string]memoriesLocaleLimit{
	"memories_group_sent_pm":   {100, 140},
	"memories_group_open_pm":   {120, 160},
	"memories_btn_open_pm":     {24, 32},
	"memories_pm_list_intro":   {160, 220},
	"memories_pm_group_btn":    {24, 48},
	"memories_pm_empty":        {140, 190},
	"memories_pm_group_empty":  {60, 90},
	"memories_pm_unavailable":  {140, 180},
	"memories_pm_group_header": {70, 100},
	"memories_days_count":      {80, 88},
	"memories_days_forgetme":   {23, 27},
	"memories_days_unread":     {52, 72},
	"memories_days_opted_out":  {130, 150},
	"memories_btn_optout":      {28, 32},
	"memories_btn_optin":       {30, 34},
	"memories_optout_done":     {98, 110},
	"memories_optout_partial":  {94, 92},
	"memories_optin_done":      {72, 92},
	"memories_optout_failed":   {40, 48},
	"memories_pm_group_hint":   {220, 280},
	"memories_btn_clear_all":   {20, 24},
	"memories_clear_ask":       {178, 192},
	"memories_cleared":         {144, 156},
	"memories_note_deleted":    {40, 60},
	"memories_note_stale":      {50, 70},
	"memories_delete_failed":   {80, 110},
	"memories_unavailable":     {80, 110},
	"memories_wait":            {40, 60},
}

// memoriesAllowedTags is the markup a memories_ text may carry: bold, italic and code.
var memoriesAllowedTags = []string{"<b>", "</b>", "<i>", "</i>", "<code>", "</code>"}

func TestMemoriesLocaleKeys(t *testing.T) {
	english := loadStaffLocale(t, "en")
	for _, lang := range staffLocales {
		t.Run(lang, func(t *testing.T) {
			data := loadStaffLocale(t, lang)
			var failures []string
			for key := range data {
				if strings.HasPrefix(key, "memories_") {
					if _, ok := memoriesLocaleLimits[key]; !ok {
						failures = append(failures, fmt.Sprintf("%s: the limits table has no row for %s", lang, key))
					}
				}
			}
			for key, limit := range memoriesLocaleLimits {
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
				for _, tag := range memoriesAllowedTags {
					stripped = strings.ReplaceAll(stripped, tag, "")
				}
				if strings.ContainsAny(stripped, "<>&`") || strings.Contains(stripped, "**") {
					failures = append(failures, fmt.Sprintf("%s: %s holds markup other than b, i and code tags", lang, key))
				}
				for _, tag := range []string{"b", "i", "code"} {
					if strings.Count(text, "<"+tag+">") != strings.Count(text, "</"+tag+">") {
						failures = append(failures, fmt.Sprintf("%s: %s has an unbalanced <%s>", lang, key, tag))
					}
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
