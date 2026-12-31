//go:build testtools

package i18n

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// communityKeyPrefixes are the key families of Phase 47 (the /features card, birthdays, milestones and welcome-backs),
// the bot's own alarms and the answers to /remember and /quiet (phases 57-60), all outside the settings menu; the settings_ keys have their rows in
// settingsLocaleLimits.
var communityKeyPrefixes = []string{"features_", "birthday_", "milestone_", "welcomeback_", "bot_alarm_", "remember_", "quiet_"}

// communityLimit is the length ceiling of one key in code points as written, placeholders included: English against
// max, every other language against other.
type communityLimit struct {
	max   int
	other int
}

// communityLocaleLimits has one row per community key. The test fails when it does not cover exactly those keys of
// every locale file, so a plan that adds a key of these families adds its row here.
var communityLocaleLimits = map[string]communityLimit{
	// The /features card: a bold title, one short line per feature, a hint and three neutral answers.
	"features_title":            {40, 52},
	"features_hint":             {120, 160},
	"features_none":             {90, 120},
	"features_private":          {90, 120},
	"features_unavailable":      {90, 120},
	"features_line_chat":        {110, 150},
	"features_line_vocative":    {110, 150},
	"features_line_floor":       {110, 150},
	"features_line_briefs":      {110, 150},
	"features_line_pmbrief":     {110, 150},
	"features_line_memories":    {110, 150},
	"features_line_days":        {110, 150},
	"features_line_chime":       {110, 150},
	"features_line_aireact":     {110, 150},
	"features_line_lore":        {110, 150},
	"features_line_referendum":  {110, 150},
	"features_line_inspect":     {110, 150},
	"features_line_translate":   {110, 150},
	"features_line_banter":      {110, 150},
	"features_line_rituals":     {110, 150},
	"features_line_digest":      {110, 150},
	"features_line_holidays":    {110, 150},
	"features_line_reactions":   {110, 150},
	"features_line_consensus":   {110, 150},
	"features_line_cat":         {110, 150},
	"features_line_archive":     {110, 150},
	"features_line_highlight":   {110, 150},
	"features_line_remind":      {110, 150},
	"features_line_birthdays":   {110, 150},
	"features_line_milestones":  {110, 150},
	"features_line_welcomeback": {110, 150},
	"features_line_welcome":     {110, 150},
	"features_line_goodbye":     {110, 150},

	// /birthday (Phase 47): neutral answers, the date line, the remove button and the twelve month names, each
	// with its accepted spellings after a |.
	"birthday_private":     {110, 150},
	"birthday_off":         {110, 150},
	"birthday_unavailable": {110, 150},
	"birthday_usage":       {220, 300},
	"birthday_view":        {110, 150},
	"birthday_view_none":   {110, 150},
	"birthday_set_done":    {110, 150},
	"birthday_set_today":   {150, 200},
	"birthday_set_feb29":   {110, 150},
	"birthday_removed":     {110, 150},
	"birthday_none":        {110, 150},
	"birthday_ambiguous":   {160, 220},
	"birthday_invalid":     {110, 150},
	"birthday_failed":      {110, 150},
	"birthday_not_yours":   {120, 160},
	"birthday_btn_remove":  {24, 32},
	"birthday_date":        {24, 36},
	"birthday_month_1":     {80, 120},
	"birthday_month_2":     {80, 120},
	"birthday_month_3":     {80, 120},
	"birthday_month_4":     {80, 120},
	"birthday_month_5":     {80, 120},
	"birthday_month_6":     {80, 120},
	"birthday_month_7":     {80, 120},
	"birthday_month_8":     {80, 120},
	"birthday_month_9":     {80, 120},
	"birthday_month_10":    {80, 120},
	"birthday_month_11":    {80, 120},
	"birthday_month_12":    {80, 120},

	// The birthday greeting (Phase 47): one consolidated line naming the celebrants, and its "and n more" form.
	"birthday_greeting":      {200, 260},
	"birthday_greeting_more": {220, 280},

	// The member-count milestone line (Phase 47): the round count as written, no member named.
	"milestone_line": {140, 190},

	// The welcome-back line (Phase 47): one quiet reply naming the returning member.
	"welcomeback_line": {140, 190},

	// The alarms the bot raises about itself: a lost right with what stops, one line when it is back, a captcha
	// that cannot mute, and the two feature names that have no settings page.
	"bot_alarm_lost_admin":       {200, 230},
	"bot_alarm_lost_delete":      {170, 195},
	"bot_alarm_lost_restrict":    {170, 195},
	"bot_alarm_lost_both":        {170, 205},
	"bot_alarm_back_delete":      {100, 120},
	"bot_alarm_back_restrict":    {100, 120},
	"bot_alarm_back_both":        {100, 130},
	"bot_alarm_captcha":          {220, 260},
	"bot_alarm_aispam":           {240, 290},
	"bot_alarm_feature_repeat":   {24, 30},
	"bot_alarm_feature_lockdown": {24, 36},

	// What /remember and an addressed "remember ..." answer: saved, or why not.
	"remember_saved":    {110, 140},
	"remember_off":      {110, 140},
	"remember_refused":  {160, 185},
	"remember_too_long": {110, 140},
	"remember_full":     {110, 140},
	"remember_failed":   {110, 140},
	"remember_usage":    {110, 140},

	// What /quiet and an admin's addressed "be quiet" answer.
	"quiet_on":     {180, 220},
	"quiet_off":    {110, 140},
	"quiet_usage":  {160, 200},
	"quiet_failed": {110, 140},
}

// communityPlainKeys are the community keys sent with no parse mode: they may hold no tag and no entity. None of the
// features_ keys is plain (the card is sent in HTML and its title is bold); a button label, an alert and a month name are.
var communityPlainKeys = []string{
	"birthday_btn_remove", "birthday_not_yours",
	"remember_saved", "remember_off", "remember_refused", "remember_too_long", "remember_full", "remember_failed", "remember_usage",
	"quiet_on", "quiet_off", "quiet_usage", "quiet_failed",
	"birthday_month_1", "birthday_month_2", "birthday_month_3", "birthday_month_4", "birthday_month_5", "birthday_month_6",
	"birthday_month_7", "birthday_month_8", "birthday_month_9", "birthday_month_10", "birthday_month_11", "birthday_month_12",
}

// TestCommunityLocaleKeys checks every community key in all 8 locales: present and not blank, within its ceiling, no
// markup other than b, i and code tags (none at all in a plain key), no printf verb, and the placeholders of en.yml.
func TestCommunityLocaleKeys(t *testing.T) {
	english := loadStaffLocale(t, "en")
	for _, lang := range staffLocales {
		t.Run(lang, func(t *testing.T) {
			data := loadStaffLocale(t, lang)
			var failures []string
			for key := range data {
				for _, prefix := range communityKeyPrefixes {
					if !strings.HasPrefix(key, prefix) {
						continue
					}
					if _, ok := communityLocaleLimits[key]; !ok {
						failures = append(failures, fmt.Sprintf("%s: the limits table has no row for %s", lang, key))
					}
				}
			}
			for key, limit := range communityLocaleLimits {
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
				if !slices.Contains(communityPlainKeys, key) {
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
