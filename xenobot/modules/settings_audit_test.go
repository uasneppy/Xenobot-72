//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

func TestSettingsAuditDiff(t *testing.T) {
	line := func(key, value, mark string, entry bool) settingsAuditLine {
		return settingsAuditLine{Key: key, Name: "n-" + key, Value: value, Mark: mark, Entry: entry}
	}
	before := []settingsAuditLine{
		line("same", "1", "", false), line("value", "1", "", false), line("mark", "x", "a", false),
		line("gone", "", "", true), line("kept", "", "", true), line("setting-gone", "5", "", false),
	}
	after := []settingsAuditLine{
		line("kept", "", "", true), line("new", "", "", true), line("value", "2", "", false),
		line("mark", "x", "b", false), line("same", "1", "", false), line("setting-new", "7", "", false),
	}
	got := settingsAuditDiff(before, after)
	want := []settingsAuditChange{
		{Kind: settingsAuditAdded, Name: "n-new"},
		{Kind: settingsAuditChanged, Name: "n-value", Was: "1", Now: "2"},
		{Kind: settingsAuditChanged, Name: "n-mark", Was: "x", Now: "x"},
		{Kind: settingsAuditChanged, Name: "n-setting-new", Now: "7"},
		{Kind: settingsAuditRemoved, Name: "n-gone"},
		{Kind: settingsAuditChanged, Name: "n-setting-gone", Was: "5"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("diff = %+v\nwant %+v", got, want)
	}
	if got := settingsAuditDiff(before, before); len(got) != 0 {
		t.Fatalf("equal snapshots = %+v", got)
	}
}

// fakeAuditPage stands in for a settings page's audit function: it answers lines, which the test
// changes, and counts the snapshots.
type fakeAuditPage struct {
	lines []settingsAuditLine
	reads int
	err   error
}

func installFakeAudit(t *testing.T, pageKey string) *fakeAuditPage {
	t.Helper()
	page := &fakeAuditPage{}
	mreqSwap(t, &settingsAudits, map[string]settingsAuditFunc{
		pageKey: func(context.Context, logView, *gotgbot.Chat) ([]settingsAuditLine, error) {
			page.reads++
			return slices.Clone(page.lines), page.err
		},
	})
	return page
}

func TestSettingsAuditPost(t *testing.T) {
	const pageKey = "f"
	member := gotgbot.User{Id: 4242, FirstName: "Іра"}
	by := logActorFrom(member)
	entries := func(prefix string, n int) []settingsAuditLine {
		var out []settingsAuditLine
		for i := range n {
			key := prefix + strconv.Itoa(i)
			out = append(out, settingsAuditLine{Key: key, Name: key, Entry: true})
		}
		return out
	}

	t.Run("a change is one post with who, the section and the lines", func(t *testing.T) {
		s := newLogSite(t)
		page := installFakeAudit(t, pageKey)
		page.lines = []settingsAuditLine{
			{Key: "l", Name: "Ліміт <1>", Value: "5"},
			{Key: "w", Name: "Привітання", Value: "є", Mark: "a"},
			{Key: "log_word", Name: "log_t_more", Entry: true},
		}
		audit := settingsAuditBegin(s.bot, &s.chat, by, pageKey)
		page.lines = []settingsAuditLine{
			{Key: "l", Name: "Ліміт <1>", Value: "8"},
			{Key: "w", Name: "Привітання", Value: "є", Mark: "b"},
			{Key: "a", Name: strings.Repeat("y", 80), Entry: true},
			{Key: "b", Name: "мед", Value: "ban", Entry: true},
		}
		audit.done()
		pg, ok := settingsPageByKey(pageKey)
		if !ok {
			t.Fatal("no page f")
		}
		title := logWord(logTestView(t, "uk").Tr, pg.TitleKey, nil)
		want := "⚙️ #НАЛАШТУВАННЯ\n" +
			`<b>• Хто:</b> <a href="tg://user?id=4242">Іра</a> [<code>4242</code>]` + "\n" +
			"<b>• Розділ:</b> " + pg.Icon + " " + title + "\n" +
			"<b>• Ліміт &lt;1&gt;:</b> 5 → 8\n" +
			"<b>• Привітання:</b> змінено\n" +
			"<b>• Додано:</b> " + strings.Repeat("y", 59) + "…, мед (ban)\n" +
			"<b>• Прибрано:</b> log_t_more\n" +
			fmt.Sprintf("<b>• Група:</b> %s [<code>%d</code>]\n", s.chat.Title, s.chat.Id) +
			"<b>• Дата:</b> 21.12.26, 14:00\n#id4242"
		if posts := s.posts(); len(posts) != 1 || posts[0] != want {
			t.Fatalf("posts = %q\nwant %q", posts, want)
		}
	})

	t.Run("at most 12 change lines, then the rest is counted", func(t *testing.T) {
		s := newLogSite(t)
		page := installFakeAudit(t, pageKey)
		for i := range 14 {
			page.lines = append(page.lines, settingsAuditLine{Key: strconv.Itoa(i), Name: "s" + strconv.Itoa(i), Value: "0"})
		}
		audit := settingsAuditBegin(s.bot, &s.chat, by, pageKey)
		for i := range page.lines {
			page.lines[i].Value = "1"
		}
		page.lines = append(page.lines, entries("w", 15)...)
		audit.done()
		posts := s.posts()
		if len(posts) != 1 {
			t.Fatalf("posts = %q", posts)
		}
		// 11 changed lines and the joined line of 12 names; 3 settings and 3 names are left out.
		if n := strings.Count(posts[0], "0 → 1"); n != 11 {
			t.Errorf("changed lines = %d\n%s", n, posts[0])
		}
		if !strings.Contains(posts[0], "w0, w1,") || strings.Contains(posts[0], "w12") ||
			!strings.Contains(posts[0], "\nі ще 6\n") {
			t.Errorf("post = %s", posts[0])
		}
	})

	t.Run("nothing changed, no page, no channel and a failed read post nothing", func(t *testing.T) {
		s := newLogSite(t)
		page := installFakeAudit(t, pageKey)
		page.lines = entries("w", 2)
		settingsAuditBegin(s.bot, &s.chat, by, pageKey).done()

		if a := settingsAuditBegin(s.bot, &s.chat, by, "no-such-page"); a != nil {
			t.Error("an audit for a page with no function")
		}
		page.err = errors.New("secret")
		if a := settingsAuditBegin(s.bot, &s.chat, by, pageKey); a != nil {
			t.Error("an audit whose first read failed")
		}
		page.err = nil
		audit := settingsAuditBegin(s.bot, &s.chat, by, pageKey)
		page.lines, page.err = nil, errors.New("secret")
		audit.done()
		page.err = nil

		reads := page.reads
		if err := logchannels.SetCategory(s.chat.Id, logchannels.CategorySettings, false); err != nil {
			t.Fatal(err)
		}
		if a := settingsAuditBegin(s.bot, &s.chat, by, pageKey); a != nil || page.reads != reads {
			t.Errorf("category off: audit = %v, reads %d -> %d", a, reads, page.reads)
		}
		var none *settingsAudit
		none.after()
		none.post()
		none.done()
		if posts := s.posts(); len(posts) != 0 {
			t.Fatalf("posts = %q", posts)
		}
	})

	t.Run("the link removed by the change still takes the post, and an anonymous admin is not named", func(t *testing.T) {
		s := newLogSite(t)
		page := installFakeAudit(t, pageKey)
		page.lines = entries("w", 1)
		audit := settingsAuditBegin(s.bot, &s.chat, logActor{Anonymous: true}, pageKey)
		if err := logchannels.Unset(s.chat.Id); err != nil {
			t.Fatal(err)
		}
		page.lines = nil
		audit.done()
		posts := s.posts()
		if len(posts) != 1 || !strings.Contains(posts[0], "<b>• Хто:</b> адмін\n") || strings.Contains(posts[0], "#id") {
			t.Fatalf("posts = %q", posts)
		}
	})

	t.Run("logSetting shows was and now, or only now", func(t *testing.T) {
		s := newLogSite(t)
		word := func(w string) func(logView) string { return func(logView) string { return w } }
		logSetting(s.bot, &s.chat, by, word("Режим"), word("<old>"), word("new"))
		raidPosts.wait()
		logSetting(s.bot, &s.chat, by, word("Режим"), word(""), word("new"))
		raidPosts.wait()
		logSetting(s.bot, &s.chat, by, word("Режим"), nil, word("new"))
		posts := s.posts()
		if len(posts) != 3 || !strings.Contains(posts[0], "\n<b>• Режим:</b> &lt;old&gt; → new\n") ||
			!strings.Contains(posts[1], "\n<b>• Режим:</b> new\n") || !strings.Contains(posts[2], "\n<b>• Режим:</b> new\n") ||
			!strings.Contains(posts[0], "#НАЛАШТУВАННЯ\n<b>• Хто:</b> ") {
			t.Fatalf("posts = %q", posts)
		}
	})
}

func TestSettingsAuditPostFitsOneMessage(t *testing.T) {
	const pageKey = "f"
	s := newLogSite(t)
	page := installFakeAudit(t, pageKey)
	wide := strings.Repeat("😀", settingsAuditRunes)
	line := func(prefix string, i int, value string, entry bool) settingsAuditLine {
		key := prefix + strconv.Itoa(i)
		name := key + wide
		return settingsAuditLine{Key: key, Name: name, Value: value, Entry: entry}
	}
	for i := range 10 {
		page.lines = append(page.lines, line("s", i, wide, false))
	}
	for i := range 12 {
		page.lines = append(page.lines, line("old", i, "", true))
	}
	audit := settingsAuditBegin(s.bot, &s.chat, logActorFrom(gotgbot.User{Id: 4242, FirstName: wide}), pageKey)
	page.lines = nil
	for i := range 10 {
		page.lines = append(page.lines, line("s", i, strings.Repeat("🙂", settingsAuditRunes), false))
	}
	for i := range 12 {
		page.lines = append(page.lines, line("new", i, "", true))
	}
	audit.done()
	posts := s.posts()
	if len(posts) != 1 {
		t.Fatalf("posts = %d", len(posts))
	}
	visible := html.UnescapeString(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(posts[0], ""))
	if n := utf16Units(visible); n > modLogMaxUnits {
		t.Errorf("visible units = %d", n)
	}
	for _, want := range []string{
		"<b>• Хто:</b> ", "\n…\n<b>• Група:</b> ", "\n<b>• Дата:</b> 21.12.26, 14:00\n#id4242",
	} {
		if !strings.Contains(posts[0], want) {
			t.Errorf("post lacks %q:\n%s", want, posts[0])
		}
	}
}
