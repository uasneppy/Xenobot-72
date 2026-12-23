//go:build testtools

package modules

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/filteropts"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/wordmatch"
)

// wholeWordSite is a group with an empty blocked word list and no action stored.
func wholeWordSite(t *testing.T) *botSite {
	t.Helper()
	s := newNoticeGoldenSite(t, deletion.KindBotAuto)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", s.chat.Id).Delete(&models.ChatFilterOptions{})
		if err := blacklists.RemoveAllBlacklist(s.chat.Id); err != nil {
			t.Errorf("RemoveAllBlacklist error = %v", err)
		}
	})
	return s
}

// wholeWordCommand runs one command of the site's admin and returns its last answer.
func wholeWordCommand(t *testing.T, s *botSite, run func(*ext.Context) error, text string) string {
	t.Helper()
	if err := run(s.commandCtx(text, false, false)); err != ext.EndGroups {
		t.Fatalf("%s error = %v, want EndGroups", text, err)
	}
	sends := s.client.callsFor("sendMessage")
	if len(sends) == 0 {
		t.Fatalf("%s was not answered", text)
	}
	return fmt.Sprint(sends[len(sends)-1].Params["text"])
}

func wholeWordAdd(t *testing.T, s *botSite, text string) string {
	t.Helper()
	return wholeWordCommand(t, s, func(ctx *ext.Context) error { return blacklistsModule.addBlacklist(s.bot, ctx) }, text)
}

// wholeWordStored is the chat's stored entries as "word/mode", sorted.
func wholeWordStored(t *testing.T, chatID int64) []string {
	t.Helper()
	var rows []models.BlacklistSettings
	if err := db.DB.Where("chat_id = ?", chatID).Find(&rows).Error; err != nil {
		t.Fatalf("read the list: %v", err)
	}
	stored := make([]string, 0, len(rows))
	for _, row := range rows {
		stored = append(stored, fmt.Sprintf("%s/%d", row.Word, row.MatchMode))
	}
	slices.Sort(stored)
	return stored
}

// TestBlacklistWatcherWholeWords: a word added now is deleted only as a whole word, a star opens an edge, a
// phrase in quotes is one entry, and a word stored before still matches anywhere.
func TestBlacklistWatcherWholeWords(t *testing.T) {
	withModerationGoldenLocales(t)
	cases := []struct {
		name, command, text string
		old                 string // a word stored before whole words existed
		want                string // the word the notice names, "" for a message left alone
	}{
		{name: "inside other words", command: "бот", text: "У суботу в мене робота"},
		{name: "a whole word", command: "бот", text: "Купи БОТ, недорого", want: "бот"},
		{name: "later in the message", command: "бот", text: "у суботу прийде бот", want: "бот"},
		{name: "an open end", command: "спам*", text: "ти спамер", want: "спам"},
		{name: "an open end holds the other", command: "спам*", text: "антиспам"},
		{name: "a phrase", command: "\u00abзаробіток без вкладень\u00bb", text: "Заробіток\nбез  вкладень!", want: "заробіток без вкладень"},
		{name: "a phrase's words alone", command: `"заробіток без вкладень"`, text: "заробіток є, вкладень нема"},
		{name: "the first entry that really matches", command: "бот робота", text: "субота, роботи і робота", want: "робота"},
		{name: "a sign needs no boundary", command: "$$$", text: "легкі$$$гроші", want: "$$$"},
		// The blank Braille pattern and the Hangul filler look like a space.
		{name: "blank characters around a word", command: "бот", text: "купи\u2800бот\u3164тут", want: "бот"},
		{name: "blank characters inside a phrase", command: "«легкі гроші»", text: "це легкі\u2800\u2800гроші", want: "легкі гроші"},
		{name: "a blank character blocked by itself", command: "\u2800", text: "а\u2800б", want: "\u2800"},
		{name: "a phrase over two lines", command: "\"заробіток\nбез вкладень\"", text: "чай без цукру"},
		{name: "an old word", old: "бот", text: "У суботу", want: "бот"},
		{name: "an old word beside a new one", old: "бот", command: "субот*", text: "робота", want: "бот"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := wholeWordSite(t)
			if tc.old != "" {
				if err := blacklists.AddBlacklist(s.chat.Id, tc.old); err != nil {
					t.Fatalf("AddBlacklist: %v", err)
				}
			}
			if tc.command != "" {
				wholeWordAdd(t, s, "/addblacklist "+tc.command)
			}
			if err := blacklists.SetBlacklistAction(s.chat.Id, "mute"); err != nil {
				t.Fatalf("SetBlacklistAction: %v", err)
			}
			before := len(s.client.callsFor("sendMessage"))
			if err := blacklistsModule.blacklistWatcher(s.bot, noticeGoldenMessage(s, 201, tc.text, false)); err != ext.ContinueGroups {
				t.Fatalf("blacklistWatcher error = %v, want ContinueGroups", err)
			}
			notices := s.client.callsFor("sendMessage")[before:]
			deletes, mutes := len(s.client.callsFor("deleteMessage")), len(s.client.callsFor("restrictChatMember"))
			if tc.want == "" {
				if deletes != 0 || mutes != 0 || len(notices) != 0 {
					t.Fatalf("%q: %d deletes, %d mutes, %d notices, want none", tc.text, deletes, mutes, len(notices))
				}
				return
			}
			if deletes != 1 || mutes != 1 || len(notices) != 1 {
				t.Fatalf("%q: %d deletes, %d mutes, %d notices, want one each", tc.text, deletes, mutes, len(notices))
			}
			if text := fmt.Sprint(notices[0].Params["text"]); !strings.Contains(text, "'"+tc.want+"'") {
				t.Errorf("notice = %q, want it to name %q", text, tc.want)
			}
		})
	}
}

// TestBlacklistDisguisedWholeWords: a disguised word is held to the same edges on the folded text.
func TestBlacklistDisguisedWholeWords(t *testing.T) {
	withModerationGoldenLocales(t)
	for _, tc := range []struct {
		name, command, text string
		want                bool
	}{
		// The a and the o are Cyrillic.
		{"a whole word", "casino", "best c\u0430sino in town", true},
		{"inside a longer word", "casino", "superc\u0430sino in town", false},
		{"an open end", "casino*", "c\u0430sinos in town", true},
		{"a phrase over a line break", `"free money"`, "get free m\u043eney\nor free\nm\u043eney", true},
		{"between blank characters", "casino", "best\u2800c\u0430sino\u2800in town", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := wholeWordSite(t)
			if err := filteropts.SetCatchDisguised(context.Background(), s.chat.Id, true, 1); err != nil {
				t.Fatalf("set the switch: %v", err)
			}
			wholeWordAdd(t, s, "/addblacklist "+tc.command)
			if err := blacklists.SetBlacklistAction(s.chat.Id, "none"); err != nil {
				t.Fatalf("SetBlacklistAction: %v", err)
			}
			if err := blacklistsModule.blacklistWatcher(s.bot, noticeGoldenMessage(s, 201, tc.text, false)); err != ext.ContinueGroups {
				t.Fatalf("blacklistWatcher error = %v, want ContinueGroups", err)
			}
			if got := len(s.client.callsFor("deleteMessage")) == 1; got != tc.want {
				t.Errorf("%q deleted = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

// TestBlacklistCommandsReadEntries: the commands store what was typed without stars and quotes, list it as it
// can be typed again, treat the same letters as one entry and remove an entry by any of its forms.
func TestBlacklistCommandsReadEntries(t *testing.T) {
	withModerationGoldenLocales(t)
	s := wholeWordSite(t)
	for _, word := range []string{"стара", "спроба*"} {
		if err := blacklists.AddBlacklist(s.chat.Id, word); err != nil {
			t.Fatalf("AddBlacklist: %v", err)
		}
	}

	added := wholeWordAdd(t, s, "/addblacklist Спам* *бот* \u201cШвидкі  гроші*\u201d казино\nпокер * \"\"")
	for _, shown := range []string{"<code>спам*</code>", "<code>*бот*</code>", "<code>&#34;швидкі гроші*&#34;</code>", "<code>казино</code>", "<code>покер</code>"} {
		if !strings.Contains(added, shown) {
			t.Errorf("answer = %q, want it to show %s", added, shown)
		}
	}
	refusals := s.client.callsFor("sendMessage")
	if text := fmt.Sprint(refusals[len(refusals)-2].Params["text"]); !strings.Contains(text, ": *, &#34;&#34;") {
		t.Errorf("refusal = %q, want it to name a lone star and empty quotes", text)
	}
	want := []string{"казино/7", "покер/7", "спам/5", "спроба*/0", "стара/0", "швидкі гроші/5", "бот/4"}
	slices.Sort(want)
	if got := wholeWordStored(t, s.chat.Id); !slices.Equal(got, want) {
		t.Fatalf("stored = %q, want %q", got, want)
	}

	// The same letters are one entry, whatever its edges: a word stored before keeps its meaning.
	again := wholeWordAdd(t, s, "/addblacklist стара* спам «швидкі гроші»")
	if strings.Contains(again, "<code>") || !strings.Contains(again, "стара*") || !strings.Contains(again, "&#34;швидкі гроші&#34;") {
		t.Errorf("answer = %q, want every entry already listed", again)
	}
	if got := wholeWordStored(t, s.chat.Id); !slices.Equal(got, want) {
		t.Fatalf("stored after the second add = %q, want %q", got, want)
	}

	list := wholeWordCommand(t, s, func(ctx *ext.Context) error { return blacklistsModule.listBlacklists(s.bot, ctx) }, "/blacklists")
	const wantList = "<code>*бот*</code>\n - <code>казино</code>\n - <code>покер</code>\n - <code>спам*</code>\n - " +
		"<code>*спроба**</code>\n - <code>*стара*</code>\n - <code>&#34;швидкі гроші*&#34;</code>"
	if !strings.HasSuffix(list, wantList) {
		t.Errorf("list = %q, want it to end with %q", list, wantList)
	}

	remove := func(text string, left ...string) {
		t.Helper()
		wholeWordCommand(t, s, func(ctx *ext.Context) error { return blacklistsModule.removeBlacklist(s.bot, ctx) }, "/rmblacklist "+text)
		slices.Sort(left)
		if got := wholeWordStored(t, s.chat.Id); !slices.Equal(got, left) {
			t.Fatalf("stored after /rmblacklist %s = %q, want %q", text, got, left)
		}
	}
	remove("Бот", "казино/7", "покер/7", "спам/5", "спроба*/0", "стара/0", "швидкі гроші/5")
	remove(`"швидкі гроші*" казино*`, "покер/7", "спам/5", "спроба*/0", "стара/0")
	remove("*стара*", "покер/7", "спам/5", "спроба*/0")
	remove("*спроба**", "покер/7", "спам/5")
	remove("швидкі", "покер/7", "спам/5")
}

// TestBlacklistRemoveLiteralStar: a star typed before stars meant anything is part of the stored word, and
// the word is still removed by what was typed then.
func TestBlacklistRemoveLiteralStar(t *testing.T) {
	existing := []string{"спам", "спам*", `"free`}
	for typed, want := range map[string]string{
		"спам*": "спам", "*спам*": "спам", "*спам**": "спам*", `"free`: `"free`, `*"free*`: `"free`, "ghost": "",
	} {
		if got, _ := blacklistListedWord(typed, existing); got != want {
			t.Errorf("%q removes %q, want %q", typed, got, want)
		}
	}
	if got, _ := blacklistListedWord("спам*", []string{"спам*"}); got != "спам*" {
		t.Errorf("%q removes %q, want the word as it was typed", "спам*", got)
	}
}

// TestBlacklistRecordShowsEntry: the record names the entry as the list shows it, for a punishment, a warn
// and a delete alone, while the group's notice names the bare word as before.
func TestBlacklistRecordShowsEntry(t *testing.T) {
	withModerationGoldenLocales(t)
	for _, tc := range []struct {
		action, record string
		mode           int
		shown          string
	}{
		{"mute", "mute blacklist rule 0", wordmatch.Anywhere, "*spam*"},
		{"warn", "warn blacklist rule 0", wordmatch.Listed | wordmatch.LeftClosed, "spam*"},
		{"none", "delete blacklist rule 0", wordmatch.Whole, "spam"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			s := wholeWordSite(t)
			if err := blacklists.AddBlacklistEntryContext(context.Background(), s.chat.Id,
				wordmatch.Entry{Word: "spam", Mode: tc.mode}, tc.action, 0); err != nil {
				t.Fatalf("AddBlacklistEntryContext: %v", err)
			}
			_ = blacklistsModule.blacklistWatcher(s.bot, noticeGoldenMessage(s, 101, "this has spam inside", false))
			rows := autoRows(t, s.chat.Id, noticeGoldenTarget.Id, tc.record)
			if want := "Blacklisted word: '" + tc.shown + "'"; rows[0].Reason != want {
				t.Errorf("record reason = %q, want %q", rows[0].Reason, want)
			}
			for _, send := range s.client.callsFor("sendMessage") {
				if text := fmt.Sprint(send.Params["text"]); strings.Contains(text, "*") {
					t.Errorf("notice = %q, want the bare word", text)
				}
			}
		})
	}
}

// TestSettingsBlacklistWholeWords: the page reads a typed message as /addblacklist does, shows each entry as
// it can be typed again beside the words stored before, sorted by their letters, and names it in the card and
// the notice of its delete.
func TestSettingsBlacklistWholeWords(t *testing.T) {
	env := newSettingsListEnv(t)
	if err := blacklists.AddBlacklist(env.chat.Id, "ложка"); err != nil {
		t.Fatalf("AddBlacklist: %v", err)
	}
	settingsListDoorWait(env, env.chat, env.admin)
	before := settingsEditSentCount(env.settingsEnv, env.admin)
	settingsListDoorSay(env, env.admin, "спам* \"Легкі  гроші\" спам\n*бот* ложка * казино")

	reply := settingsListDoorReply(t, env, env.admin, before, "settings_bl_saved_added", "settings_bl_saved_already", "settings_bl_saved_too_broad")
	page := fmt.Sprint(reply.Params["text"])
	for _, want := range []string{
		staffMarker("settings_bl_saved_added") + " 4", staffMarker("settings_bl_saved_already") + " 1",
		"1. <code>*бот*</code>\n2. <code>казино</code>\n3. <code>&#34;легкі гроші&#34;</code>\n4. <code>*ложка*</code>\n5. <code>спам*</code>",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the saved page lacks %q:\n%s", want, page)
		}
	}
	if got, want := wholeWordStored(t, env.chat.Id), []string{"бот/4", "казино/7", "легкі гроші/7", "ложка/0", "спам/5"}; !slices.Equal(got, want) {
		t.Errorf("stored = %q, want %q", got, want)
	}

	m := settingsBlacklistOpenMenu(env, env.chat)
	for _, shown := range []string{"&#34;легкі гроші&#34;", "*ложка*"} {
		m.tap(m.button("🗑 3"))
		if card, _ := m.last(); !strings.Contains(card, staffMarker("settings_bl_delete_ask")+" "+shown) {
			t.Errorf("the card does not name %s:\n%s", shown, card)
		}
		yes, _ := m.markedButton("settings_btn_yes")
		m.tap(yes)
		if text, _ := m.last(); !strings.Contains(text, staffMarker("settings_bl_removed")+" "+shown) {
			t.Errorf("the notice does not name %s:\n%s", shown, text)
		}
	}
	if got, want := wholeWordStored(t, env.chat.Id), []string{"бот/4", "казино/7", "спам/5"}; !slices.Equal(got, want) {
		t.Errorf("stored after the deletes = %q, want %q", got, want)
	}
}

// TestSettingsBlacklistSavedPageHoldsEntry: the saved page is the one that holds the first new entry, found by
// what the list shows for it.
func TestSettingsBlacklistSavedPageHoldsEntry(t *testing.T) {
	env := newSettingsListEnv(t)
	settingsListSeedBlacklist(t, env.chat.Id, settingsListWords(9)...)
	settingsListDoorWait(env, env.chat, env.admin)
	before := settingsEditSentCount(env.settingsEnv, env.admin)
	settingsListDoorSay(env, env.admin, "*zz*")
	reply := settingsListDoorReply(t, env, env.admin, before, "settings_bl_saved_added")
	if page := fmt.Sprint(reply.Params["text"]); !strings.Contains(page, "10. <code>*zz*</code>") {
		t.Errorf("the saved page does not hold the new entry:\n%s", page)
	}
}
