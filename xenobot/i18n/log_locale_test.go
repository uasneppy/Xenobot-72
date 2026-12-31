//go:build testtools

package i18n

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// logLocaleShared has one row per log_ key that more than one part of the log channel needs: the
// length ceiling in code points as written, placeholders included. The other parts have a map of
// their own in log_locale_<part>_test.go. TestLogLocaleKeys fails unless the maps together cover
// exactly the log_ keys of every locale file, so whoever adds a key adds its row.
var logLocaleShared = map[string]int{
	"log_l_who":         12,
	"log_l_whom":        14,
	"log_l_group":       10,
	"log_l_date":        10,
	"log_l_reason":      10,
	"log_l_rule":        10,
	"log_l_verdict":     20,
	"log_l_until":       12,
	"log_l_duration":    14,
	"log_l_record":      10,
	"log_l_link_view":   32,
	"log_l_was":         14,
	"log_l_now":         14,
	"log_l_section":     12,
	"log_l_added":       14,
	"log_l_removed":     14,
	"log_l_count":       12,
	"log_l_command":     12,
	"log_l_text":        10,
	"log_w_spoken":      75,
	"log_l_title":       10,
	"log_l_name":        10,
	"log_l_username":    20,
	"log_l_right_on":    14,
	"log_l_right_off":   16,
	"log_l_by_link":     14,
	"log_l_added_by":    20,
	"log_l_approved_by": 22,
	"log_t_settings":    16,
	"log_t_more":        10,
	"log_w_changed":     12,
	"log_w_and_more":    16,
	"log_w_none":        12,
	"log_w_more":        40,
	"log_n_join":        24,
	"log_n_leave":       24,
	"log_n_request":     28,
	"log_n_name":        28,
	"log_n_edit":        24,
	"log_n_delete":      24,
	"log_n_chat":        30,
	"log_n_authority":   60,
	"log_n_captcha":     20,
}

func logLocaleLimits(t *testing.T) map[string]int {
	t.Helper()
	all := map[string]int{}
	for _, part := range []map[string]int{
		logLocaleShared, logLocalePosts, logLocaleMembers, logLocaleGroup, logLocaleTexts, logLocalePages,
		logLocaleCommands, logLocaleAdmin, logLocaleRules,
	} {
		for key := range part {
			if _, twice := all[key]; twice {
				t.Errorf("%s has two rows", key)
			}
		}
		maps.Copy(all, part)
	}
	return all
}

func TestLogLocaleKeys(t *testing.T) {
	limits := logLocaleLimits(t)
	for _, code := range staffLocales {
		values := loadStaffLocale(t, code)
		var keys []string
		for key, value := range values {
			if !strings.HasPrefix(key, "log_") {
				continue
			}
			keys = append(keys, key)
			text, _ := value.(string)
			if limit := limits[key]; strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > limit {
				t.Errorf("%s: %s = %q, want 1 to %d code points", code, key, value, limit)
			}
			if strings.HasPrefix(key, "log_t_") && !isLogTag(text) {
				t.Errorf("%s: %s = %q, want letters, digits and _ only, at least one letter, upper case", code, key, text)
			}
		}
		if len(keys) != len(limits) {
			slices.Sort(keys)
			t.Errorf("%s: %d log_ keys, want %d: %v", code, len(keys), len(limits), keys)
		}
	}
}

// isLogTag reports whether s stays one hashtag: Telegram ends it at anything that is not a letter,
// a digit or "_", a combining mark included.
func isLogTag(s string) bool {
	letter := false
	for _, r := range s {
		switch {
		case unicode.IsLetter(r):
			if unicode.ToUpper(r) != r {
				return false
			}
			letter = true
		case r != '_' && !unicode.IsDigit(r):
			return false
		}
	}
	return letter
}
