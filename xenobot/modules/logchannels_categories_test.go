//go:build testtools

package modules

import (
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// TestLogCategoriesAcceptOnlyLiveNames drives /log and /nolog through the real dispatcher: the
// category nothing ever posts to is an unknown name, and /nolog automated and /log automated
// switch the automatic actions category alone.
func TestLogCategoriesAcceptOnlyLiveNames(t *testing.T) {
	withRealLocales(t)
	env := newSetLogFlowEnv(t)
	if err := logchannels.Set(env.group.Id, env.group.Title, env.channel.Id); err != nil {
		t.Fatalf("Set: %v", err)
	}
	row := func() (admin, automated, other bool) {
		t.Helper()
		got := logchannels.Get(env.group.Id)
		if got == nil {
			t.Fatal("the log channel row is gone")
		}
		return got.CatAdmin, got.CatAutomated, got.CatOther
	}

	env.process(textUpdate(env.group, env.admin, "/nolog other"))
	if got, want := flowLastText(env.client, env.group.Id), ukText(t, "logs_unknown_category"); got != want {
		t.Fatalf("/nolog of the dead name answered %q, want %q", got, want)
	}
	if admin, automated, other := row(); !admin || !automated || !other {
		t.Fatalf("flags after /nolog other: admin=%v automated=%v other=%v, want all on", admin, automated, other)
	}

	env.process(textUpdate(env.group, env.admin, "/nolog automated"))
	if reply := flowLastText(env.client, env.group.Id); !strings.Contains(reply, "automated") {
		t.Fatalf("/nolog automated answered %q, want it listed", reply)
	}
	if admin, automated, other := row(); !admin || automated || !other {
		t.Fatalf("flags after /nolog automated: admin=%v automated=%v other=%v, want only automated off", admin, automated, other)
	}

	env.process(textUpdate(env.group, env.admin, "/log automated"))
	if _, automated, _ := row(); !automated {
		t.Fatal("/log automated did not turn the category back on")
	}
}

// TestLogCategoryLocaleTexts holds the category list of /logcategories and of the module help to
// a line of its own for each live name, in every language, and the messages line to what it keeps.
func TestLogCategoryLocaleTexts(t *testing.T) {
	withRealLocales(t)
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		tr := i18n.MustNewTranslator(code)
		for _, key := range []string{"logs_categories", "logchannels_help_msg"} {
			text, err := tr.GetString(key)
			if err != nil {
				t.Fatalf("%s: %s: %v", code, key, err)
			}
			for _, name := range logchannels.AllCategories {
				line := logCategoryLine(text, name)
				if len(line) <= len(name)+10 {
					t.Errorf("%s: %s has no line that says what %q logs", code, key, name)
				}
				if name == logchannels.CategoryMessages && !strings.Contains(line, "48") {
					t.Errorf("%s: %s: the messages line %q does not say the texts are kept 48 hours", code, key, line)
				}
			}
			if key == "logs_categories" && strings.Contains(text, ", other") {
				t.Errorf("%s: %s still names other", code, key)
			}
		}
	}
}

// logCategoryLine is the list line of category name: the one that opens with a bullet and the name.
func logCategoryLine(text, name string) string {
	for _, line := range strings.Split(text, "\n") {
		for _, bullet := range []string{"• <code>" + name + "</code>", "× " + name + ":"} {
			if strings.HasPrefix(line, bullet) {
				return line
			}
		}
	}
	return ""
}
