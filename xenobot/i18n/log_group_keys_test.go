//go:build testtools

package i18n

import (
	"os"
	"regexp"
	"testing"
)

// The group's events hold their keys in tables, which make check-translations cannot see.
func TestLogGroupKeyLiteralsExist(t *testing.T) {
	literal := regexp.MustCompile(`"(log_[ltwn]_[a-z0-9_]+)"`)
	for _, name := range []string{"log_group.go", "log_boosts.go", "log_bot_rights.go", "log_names.go", "log_texts.go"} {
		source, err := os.ReadFile("../modules/" + name)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range literal.FindAllStringSubmatch(string(source), -1) {
			for _, lang := range staffLocales {
				if text, _ := loadStaffLocale(t, lang)[match[1]].(string); text == "" {
					t.Errorf("%s: %s (used in %s) is missing", lang, match[1], name)
				}
			}
		}
	}
}
