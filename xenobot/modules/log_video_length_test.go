package modules

import (
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

func TestLogVideoLength(t *testing.T) {
	withRealLocales(t)
	uk, en := i18n.MustNewTranslator("uk"), i18n.MustNewTranslator("en")
	for _, tc := range []struct {
		secs   int64
		uk, en string
	}{
		{0, "&lt;1 хв", "&lt;1 minute(s)"},
		{45, "&lt;1 хв", "&lt;1 minute(s)"},
		{60, "1 хв", "1 minute(s)"},
		{90, "2 хв", "2 minute(s)"},
		{3600, "1 год", "1 hour(s)"},
		{3725, "1 год 2 хв", "1 hour(s) 2 minute(s)"},
		{90000, "25 год", "25 hour(s)"},
	} {
		if got := logVideoLength(uk, tc.secs); got != tc.uk {
			t.Errorf("uk %d s = %q, want %q", tc.secs, got, tc.uk)
		}
		if got := logVideoLength(en, tc.secs); got != tc.en {
			t.Errorf("en %d s = %q, want %q", tc.secs, got, tc.en)
		}
	}
}
