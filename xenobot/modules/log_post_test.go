//go:build testtools

package modules

import (
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

func logTestView(t *testing.T, code string) logView {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	return logView{Tr: i18n.MustNewTranslator(code), Loc: loc}
}

var logTestAt = time.Date(2026, 12, 24, 17, 34, 0, 0, time.UTC)

func TestLogPostLayout(t *testing.T) {
	withRealLocales(t)
	v := logTestView(t, "uk")
	chat := &gotgbot.Chat{Id: -1005550001, Type: "supergroup", Title: "Кухня", Username: "kitchen_test"}
	actor := logUser(&gotgbot.User{Id: 42, FirstName: "Олена", LastName: "Тест", Username: "olena_test"})

	got := logPost{
		Icon: "🔨", Tag: "BAN", Mark: "🟢", Body: "<b>Тіло</b>",
		Lines: []logLine{
			{"log_l_who", actor},
			{"log_l_whom", ""},
			{"log_l_reason", "флуд"},
			{"", "і ще 2"},
			{"Своя назва", "так"},
		},
		Link: "https://t.me/kitchen_test/7", Evidence: "a<b>c", IDs: []int64{501, -1005550009, 501, 0, 42},
		Tags: []string{"AUTO", "log_t_more"},
	}.html(v, chat, logTestAt)
	want := "🔨 #BAN 🟢\n" +
		"<b>Тіло</b>\n" +
		`<b>• Хто:</b> <a href="https://t.me/olena_test">Олена Тест</a> [<code>42</code>]` + "\n" +
		"<b>• Причина:</b> флуд\n" +
		"і ще 2\n" +
		"<b>• Своя назва:</b> так\n" +
		`<b>• Група:</b> <a href="https://t.me/kitchen_test">Кухня</a> [<code>-1005550001</code>]` + "\n" +
		"<b>• Дата:</b> 24.12.26, 19:34\n" +
		`<b>• </b><a href="https://t.me/kitchen_test/7">👀 Дивитись повідомлення</a>` + "\n" +
		"<code>a&lt;b&gt;c</code>\n" +
		"#id501 #id1005550009 #id42 #AUTO #ЩЕ"
	if got != want {
		t.Fatalf("post =\n%s\nwant\n%s", got, want)
	}

	t.Run("a post with nothing optional", func(t *testing.T) {
		got := logPost{Icon: "⚙️", Tag: "log_t_settings"}.html(v, &gotgbot.Chat{Id: -100, Type: "supergroup", Title: "Г"}, logTestAt)
		want := "⚙️ #НАЛАШТУВАННЯ\n<b>• Група:</b> Г [<code>-100</code>]\n<b>• Дата:</b> 24.12.26, 19:34"
		if got != want {
			t.Fatalf("post =\n%s", got)
		}
	})

	t.Run("words", func(t *testing.T) {
		if got := v.onOff(true); got != "Увімк." {
			t.Errorf("onOff = %q", got)
		}
		if got := v.span(7200); got != punishDurationLabel(v.Tr, 7200) || got == "" {
			t.Errorf("span = %q", got)
		}
	})
}

func TestLogPostHostile(t *testing.T) {
	withRealLocales(t)
	v := logTestView(t, "uk")
	const bidi = "\u202e\u2066"
	chat := &gotgbot.Chat{
		Id: -1005550002, Type: "supergroup", Username: `bad"><x`,
		Title: bidi + "<i>x</i>\n" + strings.Repeat("😀", 128),
	}
	name := bidi + `</a><b>Bob</b>` + "\n\n & " + strings.Repeat("я", 100)
	for _, evidence := range []string{strings.Repeat("<", 5000), strings.Repeat("😀", 5000), "</code><a href=x>"} {
		got := logPost{
			Icon: "🔨", Tag: "BAN",
			Lines:    []logLine{{"log_l_who", logUser(&gotgbot.User{Id: 7, FirstName: name, Username: `a"><i>b`})}},
			Evidence: evidence, IDs: []int64{7}, Tags: []string{"AUTO"},
		}.html(v, chat, logTestAt)
		if n := utf16Units(got); n > modLogMaxUnits {
			t.Errorf("length = %d, want at most %d", n, modLogMaxUnits)
		}
		for _, bad := range []string{"\u202e", "\u2066", "<i>", "<b>Bob", "</a><b>", `bad"`, "href=x>", "href=\"https://t.me/a"} {
			if strings.Contains(got, bad) {
				t.Errorf("post holds %q: %s", bad, got)
			}
		}
		if !strings.HasSuffix(got, "</code>\n#id7 #AUTO") {
			t.Errorf("post ends %q", got[len(got)-60:])
		}
		// The title is cut to 64 runes.
		if n := strings.Count(got, "😀"); evidence[0] != 0xf0 && n > 64 {
			t.Errorf("title emoji = %d", n)
		}
	}
}

func TestLogPeople(t *testing.T) {
	withRealLocales(t)
	for name, tc := range map[string]struct{ got, want string }{
		"nil user":       {logUser(nil), ""},
		"no username":    {logNamed(5, "Іра", ""), `<a href="tg://user?id=5">Іра</a> [<code>5</code>]`},
		"short username": {logNamed(5, "Іра", "ab"), `<a href="tg://user?id=5">Іра</a> [<code>5</code>]`},
		"no name":        {logNamed(5, "", "someone"), "<code>5</code>"},
		"invisible name": {logNamed(5, "\u200b\u2066", ""), "<code>5</code>"},
		"a bot": {
			logUser(&gotgbot.User{Id: 9, FirstName: "Bo", IsBot: true}),
			`<a href="tg://user?id=9">Bo</a> [<code>9</code>] 🤖`,
		},
		"a channel target": {logNamed(-1007, "News", ""), "News [<code>-1007</code>]"},
		"a public channel": {
			logChatName(-1007, "News", "newsroom"),
			`<a href="https://t.me/newsroom">News</a> [<code>-1007</code>]`,
		},
		"an untitled chat": {logChatName(-1007, "", "newsroom"), "<code>-1007</code>"},
		"text":             {logText(" a \n\n <b>  c \u202e", 64), "a &lt;b&gt; c"},
		"cut":              {logText("абвгдежз", 5), "абвг…"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", name, tc.got, tc.want)
		}
	}
}

func TestLogActor(t *testing.T) {
	withRealLocales(t)
	v := logTestView(t, "en")
	member := gotgbot.User{Id: 5, FirstName: "Ira"}
	anon := gotgbot.User{Id: lockdownGroupAnonymousBot, FirstName: "Group", Username: "GroupAnonymousBot", IsBot: true}

	plain := logActorFrom(member)
	if plain.id() != 5 || !strings.Contains(plain.html(v), "[<code>5</code>]") {
		t.Errorf("member = %d %q", plain.id(), plain.html(v))
	}
	for name, a := range map[string]logActor{
		"update performer": logActorFrom(anon),
		"command site":     logActorOf(nil, &anon),
		"marked":           {Anonymous: true, User: &member},
	} {
		if a.id() != 0 || a.html(v) != "an admin" {
			t.Errorf("%s = %d %q, want no ID and \"an admin\"", name, a.id(), a.html(v))
		}
	}
	if none := (logActor{}); none.id() != 0 || none.html(v) != "" {
		t.Errorf("no actor = %d %q", none.id(), none.html(v))
	}
}
