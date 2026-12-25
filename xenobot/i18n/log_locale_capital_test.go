//go:build testtools

package i18n

import (
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// A word that stands alone in a post, as its body or a line of its own, starts with a capital.
func TestLogStandaloneWordsStartWithCapital(t *testing.T) {
	alone := []string{
		"log_w_self", "log_w_staff", "log_w_deleted_too", "log_w_undoes", "staff_log_undoes", "log_w_more",
		"log_w_copied", "log_w_exported", "log_w_imported", "log_w_reset",
		"log_w_migrated", "log_w_background", "log_w_price_set",
	}
	prefixes := []string{
		"log_w_bot_", "log_w_photo_", "log_w_topic_", "log_w_general_", "log_w_video_", "log_w_giveaway_",
		"log_w_gift_", "log_w_owner_", "log_w_checklist_", "log_w_poll_", "log_w_community_", "log_w_boost_",
	}
	for _, code := range staffLocales {
		for key, value := range loadStaffLocale(t, code) {
			if !slices.Contains(alone, key) && !slices.ContainsFunc(prefixes, func(p string) bool {
				return strings.HasPrefix(key, p)
			}) {
				continue
			}
			// A text may open with a placeholder, and some scripts have no capitals.
			text, _ := value.(string)
			if first, _ := utf8.DecodeRuneInString(text); unicode.IsLower(first) {
				t.Errorf("%s %s: %q starts in lower case", code, key, text)
			}
		}
	}
}
