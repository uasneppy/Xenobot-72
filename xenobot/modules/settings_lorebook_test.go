//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

func lorebookSettingsCleanup(t *testing.T, chatID int64) {
	t.Helper()
	t.Cleanup(func() {
		_ = lorebook.DeleteChat(context.Background(), chatID)
	})
}

func newSettingsLorebookEnv(t *testing.T) *settingsListEnv {
	t.Helper()
	setCachedBotUsername(t, "XenobotTestBot")
	env := newSettingsListEnv(t)
	lorebookSettingsCleanup(t, env.chat.Id)
	return env
}

func settingsLorebookClearWait(t *testing.T, env *settingsListEnv, userID int64) {
	t.Helper()
	env.redis.Del(settingsInputKey(userID))
	env.redis.Del(settingsInputDoneKey(userID))
}

func TestSettingsLorebookOffMain(t *testing.T) {
	if len(settingsPages) != 32 {
		t.Fatalf("len(settingsPages) = %d, want 32", len(settingsPages))
	}
	if settingsMainOwnerRows != 17 {
		t.Fatalf("settingsMainOwnerRows = %d, want 17", settingsMainOwnerRows)
	}
	pg, ok := settingsPageByKey(settingsPageLorebook)
	if !ok || !pg.OffMain || !pg.PrivateOnly {
		t.Fatalf("lb page registration = %+v, ok=%v (want OffMain and PrivateOnly)", pg, ok)
	}

	var mainStateCalls atomic.Int64
	origCount := settingsLorebookCount
	chatSwap(t, &settingsLorebookCount, func(ctx context.Context, chatID int64) (int, error) {
		mainStateCalls.Add(1)
		return origCount(ctx, chatID)
	})

	env := newSettingsLorebookEnv(t)
	owner := settingsFiltersOwner(env, env.chat)
	entries := settingsMainEntries(env.bot, i18n.MustNewTranslator("en"), &env.chat, true, true)
	for _, entry := range entries {
		if entry.Key == settingsPageLorebook {
			t.Fatal("OffMain page lb appeared in settingsMainEntries")
		}
	}
	if mainStateCalls.Load() != 0 {
		t.Fatalf("OffMain page MainState called %d times, want 0", mainStateCalls.Load())
	}

	delEnv := newSettingsDelEnv(t)
	pm := delEnv.privateMenu()
	if shape := settingsMainShape(t, pm.mainKeyboard); shape != settingsMainShapePrivate {
		t.Fatalf("Main shape = %q, want %q", shape, settingsMainShapePrivate)
	}
	if len(pm.mainKeyboard) != settingsMainOwnerRows {
		t.Fatalf("Main rows = %d, want %d", len(pm.mainKeyboard), settingsMainOwnerRows)
	}

	// Still opens directly via a=op&p=lb.
	m := settingsListOpenMenuPage(env, env.chat, owner, settingsPageLorebook)
	text, _ := m.last()
	if !strings.Contains(text, staffMarker("settings_page_lorebook")) {
		t.Fatalf("op&p=lb did not open Lorebook page:\n%s", text)
	}
}

func TestSettingsLorebookList(t *testing.T) {
	t.Run("open from Personality, empty list, two-step add with Cyrillic, duplicate refusal, and delete", func(t *testing.T) {
		env := newSettingsLorebookEnv(t)
		owner := settingsFiltersOwner(env, env.chat)
		t.Cleanup(func() { settingsLorebookClearWait(t, env, owner.Id) })

		m := settingsListOpenMenuPage(env, env.chat, owner, settingsPagePresence)
		m.press("a", settingsActPresencePersonality)
		lbBtn, ok := m.markedButton("settings_btn_pf_lorebook")
		if !ok {
			t.Fatal("Personality page lacks settings_btn_pf_lorebook")
		}
		m.tap(lbBtn)

		text, kb := m.last()
		for _, want := range []string{
			staffMarker("settings_page_lorebook"),
			staffMarker("settings_lb_intro"),
			staffMarker("settings_lb_empty"),
		} {
			if !strings.Contains(text, want) {
				t.Errorf("empty Lorebook lacks %q:\n%s", want, text)
			}
		}
		if back, ok := settingsModDefaultsFindButton(t, kb, map[string]string{"a": settingsActPresencePersonality}); !ok || back.Text == "" {
			t.Error("Lorebook Back button should return to Personality")
		}

		addBtn, ok := m.markedButton("settings_btn_lb_add")
		if !ok {
			t.Fatal("Add button missing")
		}
		m.tap(addBtn)

		// Step 1: Cyrillic title.
		before := len(env.fake.sentTo(owner.Id))
		settingsListDoorSay(env, owner, "  Бункер  ")
		reply1 := settingsListDoorReply(t, env, owner, before,
			"settings_lb_title_line",
			"settings_lb_wait_content",
			"settings_entries_step",
		)
		if !strings.Contains(sentText(reply1), staffMarker("settings_lb_title_line")+" Бункер") {
			t.Fatalf("step 2 prompt missing title:\n%s", sentText(reply1))
		}

		// Step 2: content stored raw, line formatted cleanly, wait closed.
		before = len(env.fake.sentTo(owner.Id))
		settingsListDoorSay(env, owner, "Кімната <A> & B")
		reply2 := settingsListDoorReply(t, env, owner, before, "settings_lb_saved", "settings_lb_count")
		saved := sentText(reply2)
		if !strings.Contains(saved, settingsNoticeOKIcon+staffMarker("settings_lb_saved")+" Бункер") {
			t.Errorf("saved notice wrong:\n%s", saved)
		}
		if !strings.Contains(saved, "1. <code>Бункер</code> · "+staffMarker("settings_lb_no_keys")) {
			t.Errorf("list line wrong:\n%s", saved)
		}
		settingsEditWaitGone(t, env.settingsEnv, owner)

		// Duplicate title in another case is refused keeping wait.
		m.tap(addBtn)
		before = len(env.fake.sentTo(owner.Id))
		settingsListDoorSay(env, owner, "бункер")
		dupReply := settingsListDoorReply(t, env, owner, before, "settings_lb_refuse_exists")
		if !strings.Contains(sentText(dupReply), "бункер") {
			t.Errorf("duplicate refusal = %q", sentText(dupReply))
		}
		if env.redis.HGet(settingsInputKey(owner.Id), "t") != "t" {
			t.Fatal("wait should remain open at step 1 on duplicate refusal")
		}
		settingsLorebookClearWait(t, env, owner.Id)

		// Delete through confirmation card.
		book, err := lorebook.GetFresh(context.Background(), env.chat.Id)
		if err != nil || len(book.Entries) != 1 {
			t.Fatalf("book after add = %+v, err=%v", book, err)
		}
		m.press("a", settingsLorebookActAsk, "r", strconv.FormatInt(book.Entries[0].ID, 10), "v", "1")
		cardText, _ := m.last()
		if !strings.Contains(cardText, staffMarker("settings_lb_delete_ask")+" Бункер") {
			t.Fatalf("delete card wrong:\n%s", cardText)
		}
		m.press("a", settingsLorebookActYes, "r", strconv.FormatInt(book.Entries[0].ID, 10), "e", settingsCardExpiry(time.Now()))
		afterDel, _ := m.last()
		if !strings.Contains(afterDel, staffMarker("settings_lb_removed")+" Бункер") {
			t.Fatalf("removed notice missing:\n%s", afterDel)
		}
		if n, _ := lorebook.Count(context.Background(), env.chat.Id); n != 0 {
			t.Fatalf("count after delete = %d, want 0", n)
		}
	})

	t.Run("50-entry cap refuses Add before wait, group menu shows note, Staff Group fails closed", func(t *testing.T) {
		env := newSettingsLorebookEnv(t)
		owner := settingsFiltersOwner(env, env.chat)
		t.Cleanup(func() { settingsLorebookClearWait(t, env, owner.Id) })

		ctx := context.Background()
		for i := 1; i <= lorebook.MaxEntries; i++ {
			if _, err := lorebook.Add(ctx, env.chat.Id, lorebook.Entry{
				Title:     fmt.Sprintf("Entry %02d", i),
				Content:   "Fact",
				ChancePct: 100,
				Enabled:   true,
			}, owner.Id); err != nil {
				t.Fatal(err)
			}
		}

		m := settingsListOpenMenuPage(env, env.chat, owner, settingsPageLorebook)
		m.press("a", settingsLorebookActAdd)
		text, _ := m.last()
		if !strings.Contains(text, staffMarker("settings_lb_refuse_cap")) {
			t.Errorf("cap press did not show settings_lb_refuse_cap:\n%s", text)
		}
		if env.redis.Exists(settingsInputKey(owner.Id)) {
			t.Fatal("Add at cap created a wait key")
		}

		// Group menu shows PrivateOnly note without reading DB.
		var reads atomic.Int64
		orig := settingsLorebookGetFresh
		chatSwap(t, &settingsLorebookGetFresh, func(c context.Context, id int64) (lorebook.Book, error) {
			reads.Add(1)
			return orig(c, id)
		})
		groupMsg := env.openMenu(owner)
		env.press(owner, groupMsg, env.groupFields(owner, "a", settingsActOpen, "p", settingsPageLorebook))
		groupText, _ := env.lastEdit(env.chat.Id, groupMsg)
		if !strings.Contains(groupText, staffMarker("settings_entries_group_note")) {
			t.Errorf("group menu did not show private note:\n%s", groupText)
		}
		if reads.Load() != 0 {
			t.Fatalf("group menu read lorebook %d times", reads.Load())
		}

		// Staff Group hidden (including error -> fail closed).
		chatSwap(t, &settingsLorebookStaffLookup, func(int64) (*models.StaffGroup, error) {
			return &models.StaffGroup{ChatID: env.chat.Id}, nil
		})
		pg, _ := settingsPageByKey(settingsPageLorebook)
		if !pg.Hidden(&env.chat) {
			t.Error("Hidden = false for Staff Group")
		}
		chatSwap(t, &settingsLorebookStaffLookup, func(int64) (*models.StaffGroup, error) {
			return nil, fmt.Errorf("db down")
		})
		if !pg.Hidden(&env.chat) {
			t.Error("Hidden = false on Staff lookup error, want fail closed")
		}
	})
}

func TestSettingsLorebookForged(t *testing.T) {
	env := newSettingsLorebookEnv(t)
	owner := settingsFiltersOwner(env, env.chat)
	groupMsg := env.openMenu(owner)
	chatIDStr := strconv.FormatInt(env.chat.Id, 10)
	gcmBefore := len(callsToChat(env.fake.staffBotClient, "getChatMember", env.chat.Id))

	cases := [][]string{
		{"a", settingsLorebookActPager, "u", chatIDStr, "v", "1"},
		{"a", settingsLorebookActPager, "c", chatIDStr, "v", "1", "extra", "1"},
		{"a", settingsLorebookActAsk, "c", chatIDStr, "r", "0", "v", "1"},
		{"a", settingsLorebookActAsk, "c", chatIDStr, "r", "abc", "v", "1"},
		{"a", settingsLorebookActAsk, "u", chatIDStr, "r", "1", "v", "1"},
		{"a", settingsLorebookActYes, "u", chatIDStr, "r", "1", "e", "123"},
		{"a", settingsLorebookActYes, "c", chatIDStr, "r", "0", "e", "123"},
		{"a", settingsLorebookActAdd, "u", chatIDStr},
		{"a", settingsLorebookActAdd, "c", chatIDStr, "extra", "1"},
		{"a", settingsLorebookActCancel, "u", chatIDStr, "t", "t"},
		{"a", settingsLorebookActCancel, "c", chatIDStr, "t", "bad"},
	}
	for i, kv := range cases {
		m := map[string]string{}
		for j := 0; j+1 < len(kv); j += 2 {
			m[kv[j]] = kv[j+1]
		}
		env.press(owner, groupMsg, m)
		if gcmAfter := len(callsToChat(env.fake.staffBotClient, "getChatMember", env.chat.Id)); gcmAfter != gcmBefore {
			t.Fatalf("forged press case %d (%v) triggered getChatMember", i, m)
		}
	}
}

func TestSettingsLorebookCallbackBytes(t *testing.T) {
	withRealLocales(t)
	def := settingsLorebookDef()
	v := settingsView{
		Tr: i18n.MustNewTranslator("en"), Private: true, OwnerKey: "c", OwnerValue: "-1001234567890",
		GroupID: -1001234567890, GroupTitle: "Group",
	}
	entries := []settingsListEntry{{ID: 99999999999999999, Text: "Entry", Detail: "bunker"}}
	until := time.Now().Add(settingsInputTTL)
	screens := []settingsScreen{
		renderSettingsPresencePersonality(v, presence.Settings{}, true, ""),
		renderSettingsList(v, def, entries, 9999, ""),
		renderSettingsListCard(v, def, entries[0], 9999),
		renderSettingsListPrompt(v, def, "t", until, true, ""),
		renderSettingsListPrompt(v, def, "c", until, true, "Bunker"),
	}
	for idx, s := range screens {
		for _, btn := range settingsAllButtons(s.Keyboard.InlineKeyboard) {
			if len(btn.CallbackData) > 64 {
				t.Errorf("screen %d button %q callback %d bytes (> 64): %q", idx, btn.Text, len(btn.CallbackData), btn.CallbackData)
			}
		}
	}
}

func TestSettingsLorebookPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	def := settingsLorebookDef()
	title40 := strings.Repeat("&", lorebook.MaxTitleRunes)
	entries := make([]settingsListEntry, lorebook.MaxEntries)
	for i := range entries {
		entries[i] = settingsListEntry{
			ID:     99999999999999900 + int64(i),
			Text:   title40,
			Detail: "bunker, discord",
		}
	}
	for _, code := range memberReqScreenLanguages {
		t.Run(code, func(t *testing.T) {
			tr := i18n.MustNewTranslator(code)
			v := settingsView{
				Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1001234567890",
				GroupID: -1001234567890, GroupTitle: strings.Repeat("Ж", 64), OpenerName: "Admin",
			}
			screen := renderSettingsList(v, def, entries, 1, "")
			if units := panelUTF16Len(screen.Text); units == 0 || units > 3800 {
				t.Errorf("%s: list UTF-16 length = %d, want 1..3800", code, units)
			}
			if screen.Omitted != 0 {
				t.Errorf("%s: Omitted = %d, want 0", code, screen.Omitted)
			}
			if !strings.Contains(screen.Text, strings.Repeat("&amp;", settingsLorebookLineMax)) {
				t.Errorf("%s: title not cut at 24 runes and HTML-escaped:\n%s", code, screen.Text)
			}
			if strings.Contains(screen.Text, strings.Repeat("&amp;", settingsLorebookLineMax+1)) {
				t.Errorf("%s: title exceeded 24 runes:\n%s", code, screen.Text)
			}
			for _, row := range screen.Keyboard.InlineKeyboard {
				for _, btn := range row {
					if !strings.HasPrefix(btn.Text, "🗑") && btn.Url == "" {
						limit := 40
						if len(row) > 1 {
							limit = 20
						}
						if runes := utf8.RuneCountInString(btn.Text); runes > limit {
							t.Errorf("%s: button %q = %d runes (> %d)", code, btn.Text, runes, limit)
						}
					}
				}
			}
		})
	}
}
