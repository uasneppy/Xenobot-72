//go:build testtools

package modules

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

func TestSettingsInputEntryField(t *testing.T) {
	env := newSettingsEnv(t)
	user := settingsInputTestUser()
	t.Cleanup(func() {
		env.redis.Del(settingsInputKey(user.Id))
		env.redis.Del(settingsInputDoneKey(user.Id))
	})

	nonce, err := newSettingsInputNonce()
	if err != nil {
		t.Fatal(err)
	}
	// settingsInputSet refuses non-zero EntryID.
	if _, err := settingsInputSet(context.Background(), user.Id, settingsInputWait{
		GroupID: -100, Page: settingsPageLorebook, Part: "k", PromptMsgID: 7, Nonce: nonce, EntryID: 42,
	}); err == nil {
		t.Fatal("settingsInputSet() accepted non-zero EntryID, want refusal")
	}

	// settingsInputSetEntry refuses invalid EntryID.
	if _, err := settingsInputSetEntry(context.Background(), user.Id, settingsInputWait{
		GroupID: -100, Page: settingsPageLorebook, Part: "k", PromptMsgID: 7, Nonce: nonce, EntryID: 0,
	}); err == nil {
		t.Fatal("settingsInputSetEntry(0) error = nil, want refusal")
	}

	// Round-trip EntryID via settingsInputSetEntry and settingsInputRead.
	prev, err := settingsInputSetEntry(context.Background(), user.Id, settingsInputWait{
		GroupID: -100, Page: settingsPageLorebook, Part: "k", PromptMsgID: 7, Nonce: nonce, EntryID: 9876543210,
	})
	if err != nil || prev != nil {
		t.Fatalf("settingsInputSetEntry() prev=%+v err=%v", prev, err)
	}
	got, marker, err := settingsInputRead(context.Background(), user.Id)
	if err != nil || got == nil {
		t.Fatalf("settingsInputRead() got=%+v marker=%q err=%v", got, marker, err)
	}
	if got.EntryID != 9876543210 || got.Page != settingsPageLorebook || got.Part != "k" {
		t.Errorf("read wait = %+v, want EntryID=9876543210, lb/k", got)
	}

	// Corrupt e values invalidate the whole wait.
	for _, badE := range []string{"0", "-1", "abc", "01", "123456789012345678", ""} {
		env.redis.HSet(settingsInputKey(user.Id), "e", badE)
		w, _, err := settingsInputRead(context.Background(), user.Id)
		if err != nil {
			t.Fatalf("settingsInputRead(%q) err=%v", badE, err)
		}
		if w != nil {
			t.Errorf("bad e=%q still read as wait %+v, want nil", badE, w)
		}
	}
}

func TestSettingsLorebookEntry(t *testing.T) {
	t.Run("every control cycle, typed keys with Cyrillic and duplicate dedupe, validation refusals, and Back page", func(t *testing.T) {
		env := newSettingsLorebookEnv(t)
		owner := settingsFiltersOwner(env, env.chat)
		t.Cleanup(func() { settingsLorebookClearWait(t, env, owner.Id) })

		ctx := context.Background()
		// Seed 9 entries before Target Entry "Zulu" so "Zulu" sits on list page 2.
		for i := 1; i <= 9; i++ {
			if _, err := lorebook.Add(ctx, env.chat.Id, lorebook.Entry{
				Title: fmt.Sprintf("Alpha %02d", i), Content: "fact", ChancePct: 100, Enabled: true,
			}, owner.Id); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := lorebook.Add(ctx, env.chat.Id, lorebook.Entry{
			Title:     "Zulu",
			Content:   "Line 1 <script> & Line 2",
			ChancePct: 100,
			Enabled:   true,
		}, owner.Id); err != nil {
			t.Fatal(err)
		}
		book, err := lorebook.GetFresh(ctx, env.chat.Id)
		if err != nil {
			t.Fatal(err)
		}
		var target lorebook.Entry
		for _, e := range book.Entries {
			if e.Title == "Zulu" {
				target = e
				break
			}
		}
		if target.ID == 0 {
			t.Fatal("missing target entry")
		}

		m := settingsListOpenMenuPage(env, env.chat, owner, settingsPageLorebook)
		// Jump to page 2 and tap "✏️ 10".
		m.press("a", settingsLorebookActPager, "v", "2")
		editBtn := m.button(settingsListEntryIcon + "10")
		m.tap(editBtn)

		text, kb := m.last()
		if !strings.Contains(text, staffMarker("settings_lb_title_line")+" Zulu") ||
			!strings.Contains(text, "Line 1 &lt;script&gt; &amp; Line 2") {
			t.Fatalf("entry screen body missing title/escaped content:\n%s", text)
		}
		if widths := settingsListRowWidths(kb); !slices.Equal(widths, []int{2, 2, 2, 2, 2, 2}) {
			t.Fatalf("entry screen row widths = %v, want [2 2 2 2 2 2]", widths)
		}

		idStr := strconv.FormatInt(target.ID, 10)
		// Cycle Logic: 0 -> 1 -> 2 -> 0
		for _, wantLogic := range []int{1, 2, 0} {
			m.press("a", settingsLorebookActSet, "r", idStr, "t", "lg", "v", strconv.Itoa(wantLogic))
			got, _ := lorebook.EntryByID(ctx, env.chat.Id, target.ID)
			if got == nil || got.Logic != wantLogic {
				t.Fatalf("Logic = %v, want %d", got, wantLogic)
			}
		}
		// Toggle Always: false -> true -> false
		for _, wantBool := range []bool{true, false} {
			v := "0"
			if wantBool {
				v = "1"
			}
			m.press("a", settingsLorebookActSet, "r", idStr, "t", "al", "v", v)
			got, _ := lorebook.EntryByID(ctx, env.chat.Id, target.ID)
			if got == nil || got.Always != wantBool {
				t.Fatalf("Always = %v, want %v", got, wantBool)
			}
		}
		// Toggle Enabled: true -> false -> true
		for _, wantBool := range []bool{false, true} {
			v := "0"
			if wantBool {
				v = "1"
			}
			m.press("a", settingsLorebookActSet, "r", idStr, "t", "en", "v", v)
			got, _ := lorebook.EntryByID(ctx, env.chat.Id, target.ID)
			if got == nil || got.Enabled != wantBool {
				t.Fatalf("Enabled = %v, want %v", got, wantBool)
			}
		}
		// Cycle Chance: 75 -> 50 -> 25 -> 10 -> 100
		for _, wantCh := range []int{75, 50, 25, 10, 100} {
			m.press("a", settingsLorebookActSet, "r", idStr, "t", "ch", "v", strconv.Itoa(wantCh))
			got, _ := lorebook.EntryByID(ctx, env.chat.Id, target.ID)
			if got == nil || got.ChancePct != wantCh {
				t.Fatalf("ChancePct = %v, want %d", got, wantCh)
			}
		}
		// Cycle Sticky, Cooldown, Delay: 2 -> 5 -> 10 -> 20 -> 50 -> 0
		for _, field := range []string{"sk", "cd", "dl"} {
			for _, wantVal := range []int{2, 5, 10, 20, 50, 0} {
				m.press("a", settingsLorebookActSet, "r", idStr, "t", field, "v", strconv.Itoa(wantVal))
				got, _ := lorebook.EntryByID(ctx, env.chat.Id, target.ID)
				var actual int
				switch field {
				case "sk":
					actual = got.Sticky
				case "cd":
					actual = got.Cooldown
				case "dl":
					actual = got.Delay
				}
				if actual != wantVal {
					t.Fatalf("%s = %d, want %d", field, actual, wantVal)
				}
			}
		}

		// Tap Back -> returns to page 2 holding entry 10.
		_, entryKB := m.last()
		backBtn, ok := settingsModDefaultsFindButton(t, entryKB, map[string]string{"a": settingsLorebookActPager, "v": "2"})
		if !ok {
			t.Fatal("entry Back button should target page 2")
		}
		m.tap(backBtn)
		listText, _ := m.last()
		if !strings.Contains(listText, "10. <code>Zulu</code>") {
			t.Fatalf("Back did not land on page 2:\n%s", listText)
		}

		// Open entry again and press uk (keys).
		m.press("a", settingsLorebookActEntry, "r", idStr, "v", "2")
		m.press("a", settingsLorebookActKeys, "r", idStr, "t", "k")
		waitKey := settingsInputKey(owner.Id)
		if gotE := env.redis.HGet(waitKey, "e"); gotE != idStr {
			t.Fatalf("wait field e = %q, want %q", gotE, idStr)
		}

		// 41-rune key refused keeping wait.
		before := len(env.fake.sentTo(owner.Id))
		settingsListDoorSay(env, owner, strings.Repeat("a", 41))
		settingsListDoorReply(t, env, owner, before, "settings_lb_refuse_key_long")
		if env.redis.HGet(waitKey, "e") != idStr {
			t.Fatal("wait lost after 41-rune key refusal")
		}

		// 11 keys refused keeping wait.
		before = len(env.fake.sentTo(owner.Id))
		settingsListDoorSay(env, owner, "k01, k02, k03, k04, k05, k06, k07, k08, k09, k10, k11")
		settingsListDoorReply(t, env, owner, before, "settings_lb_refuse_keys_many")
		if env.redis.HGet(waitKey, "e") != idStr {
			t.Fatal("wait lost after 11-key refusal")
		}

		// Valid Cyrillic + duplicate key saves deduplicated and closes wait.
		before = len(env.fake.sentTo(owner.Id))
		settingsListDoorSay(env, owner, " Бункер, bunker, БУНКЕР, door ")
		reply := settingsListDoorReply(t, env, owner, before, "settings_lb_keys_saved")
		if !strings.Contains(sentText(reply), "бункер, bunker, door") {
			t.Errorf("saved entry reply missing formatted keys:\n%s", sentText(reply))
		}
		settingsEditWaitGone(t, env.settingsEnv, owner)
		got, _ := lorebook.EntryByID(ctx, env.chat.Id, target.ID)
		if !slices.Equal(got.Keys, []string{"бункер", "bunker", "door"}) {
			t.Errorf("stored Keys = %v, want [бункер bunker door]", got.Keys)
		}

		// Secondary keys set then cleared via "-".
		m.press("a", settingsLorebookActKeys, "r", idStr, "t", "s")
		before = len(env.fake.sentTo(owner.Id))
		settingsListDoorSay(env, owner, "door, guard")
		settingsListDoorReply(t, env, owner, before, "settings_lb_secondary_saved")
		got, _ = lorebook.EntryByID(ctx, env.chat.Id, target.ID)
		if !slices.Equal(got.SecondaryKeys, []string{"door", "guard"}) {
			t.Errorf("SecondaryKeys = %v, want [door guard]", got.SecondaryKeys)
		}

		m.press("a", settingsLorebookActKeys, "r", idStr, "t", "s")
		before = len(env.fake.sentTo(owner.Id))
		settingsListDoorSay(env, owner, "-")
		settingsListDoorReply(t, env, owner, before, "settings_lb_secondary_saved")
		got, _ = lorebook.EntryByID(ctx, env.chat.Id, target.ID)
		if len(got.SecondaryKeys) != 0 {
			t.Errorf("SecondaryKeys after clear = %v, want empty", got.SecondaryKeys)
		}

		// Stale entry ends wait with settings_entries_already_removed.
		m.press("a", settingsLorebookActKeys, "r", idStr, "t", "k")
		if ok, err := lorebook.DeleteByID(ctx, env.chat.Id, target.ID); err != nil || !ok {
			t.Fatalf("DeleteByID() ok=%v err=%v", ok, err)
		}
		before = len(env.fake.sentTo(owner.Id))
		settingsListDoorSay(env, owner, "newkey")
		settingsListDoorReply(t, env, owner, before, "settings_entries_already_removed", "settings_edit_wait_stopped")
		settingsEditWaitGone(t, env.settingsEnv, owner)
	})
}

func TestSettingsLorebookEntryForged(t *testing.T) {
	env := newSettingsLorebookEnv(t)
	owner := settingsFiltersOwner(env, env.chat)
	groupMsg := env.openMenu(owner)
	chatIDStr := strconv.FormatInt(env.chat.Id, 10)
	gcmBefore := len(callsToChat(env.fake.staffBotClient, "getChatMember", env.chat.Id))

	cases := [][]string{
		{"a", settingsLorebookActEntry, "u", chatIDStr, "r", "1", "v", "1"},
		{"a", settingsLorebookActEntry, "c", chatIDStr, "r", "0", "v", "1"},
		{"a", settingsLorebookActEntry, "c", chatIDStr, "r", "1", "v", "0", "extra", "1"},
		{"a", settingsLorebookActSet, "u", chatIDStr, "r", "1", "t", "lg", "v", "1"},
		{"a", settingsLorebookActSet, "c", chatIDStr, "r", "0", "t", "lg", "v", "1"},
		{"a", settingsLorebookActSet, "c", chatIDStr, "r", "1", "t", "xx", "v", "1"},
		{"a", settingsLorebookActSet, "c", chatIDStr, "r", "1", "t", "lg", "v", "3"},
		{"a", settingsLorebookActSet, "c", chatIDStr, "r", "1", "t", "al", "v", "2"},
		{"a", settingsLorebookActSet, "c", chatIDStr, "r", "1", "t", "en", "v", "2"},
		{"a", settingsLorebookActSet, "c", chatIDStr, "r", "1", "t", "ch", "v", "80"},
		{"a", settingsLorebookActSet, "c", chatIDStr, "r", "1", "t", "sk", "v", "1"},
		{"a", settingsLorebookActSet, "c", chatIDStr, "r", "1", "t", "cd", "v", "3"},
		{"a", settingsLorebookActSet, "c", chatIDStr, "r", "1", "t", "dl", "v", "99"},
		{"a", settingsLorebookActKeys, "u", chatIDStr, "r", "1", "t", "k"},
		{"a", settingsLorebookActKeys, "c", chatIDStr, "r", "abc", "t", "k"},
		{"a", settingsLorebookActKeys, "c", chatIDStr, "r", "1", "t", "c"},
		{"a", settingsLorebookActKeys, "c", chatIDStr, "r", "1", "t", "k", "extra", "1"},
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

func TestSettingsLorebookEntryRights(t *testing.T) {
	env := newSettingsLorebookEnv(t)
	owner := settingsFiltersOwner(env, env.chat)
	env.setAdminsAllowed(env.chat.Id, true)
	admin := gotgbot.User{Id: uniqueLinkOwnerID() + 8_100_000, FirstName: "Limited"}
	t.Cleanup(func() { settingsLorebookClearWait(t, env, admin.Id) })

	ctx := context.Background()
	if _, err := lorebook.Add(ctx, env.chat.Id, lorebook.Entry{
		Title: "Vault", Content: "Secret", ChancePct: 100, Enabled: true,
	}, owner.Id); err != nil {
		t.Fatal(err)
	}
	book, err := lorebook.GetFresh(ctx, env.chat.Id)
	if err != nil || len(book.Entries) != 1 {
		t.Fatalf("book = %+v, err=%v", book, err)
	}
	idStr := strconv.FormatInt(book.Entries[0].ID, 10)

	// Admin without can_change_info can open entry screen, but us and uk answer settings_no_change_info alert.
	listEditAdmin(env.settingsEnv, env.chat, admin, false)
	m := settingsListOpenMenuPage(env, env.chat, admin, settingsPageLorebook)
	m.press("a", settingsLorebookActEntry, "r", idStr, "v", "1")
	if text, _ := m.last(); !strings.Contains(text, "Vault") {
		t.Fatalf("admin without can_change_info could not open entry screen:\n%s", text)
	}
	m.press("a", settingsLorebookActSet, "r", idStr, "t", "lg", "v", "1")
	if ans, alert := env.lastAnswer(); !alert || ans != staffMarker("settings_no_change_info") {
		t.Errorf("us without can_change_info = %q alert=%v, want settings_no_change_info", ans, alert)
	}
	m.press("a", settingsLorebookActKeys, "r", idStr, "t", "k")
	if ans, alert := env.lastAnswer(); !alert || ans != staffMarker("settings_no_change_info") {
		t.Errorf("uk without can_change_info = %q alert=%v, want settings_no_change_info", ans, alert)
	}
	if env.redis.Exists(settingsInputKey(admin.Id)) {
		t.Fatal("uk without can_change_info wrote wait key")
	}

	// Admin opens uk with can_change_info, then is demoted before typing keys -> stores nothing.
	listEditAdmin(env.settingsEnv, env.chat, admin, true)
	m.press("a", settingsLorebookActKeys, "r", idStr, "t", "k")
	listEditAdmin(env.settingsEnv, env.chat, admin, false)
	before := len(env.fake.sentTo(admin.Id))
	settingsListDoorSay(env, admin, "vault, bunker")
	settingsListDoorReply(t, env, admin, before, "settings_no_change_info")
	settingsEditWaitGone(t, env.settingsEnv, admin)
	got, _ := lorebook.EntryByID(ctx, env.chat.Id, book.Entries[0].ID)
	if len(got.Keys) != 0 {
		t.Errorf("demoted typist stored keys: %v", got.Keys)
	}
}

func TestSettingsLorebookEntryFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	maxKey := strings.Repeat("&", lorebook.MaxKeyRunes)
	keys10 := make([]string, lorebook.MaxKeys)
	for i := range keys10 {
		keys10[i] = maxKey
	}
	worstEntry := lorebook.Entry{
		ID:            99999999999999999,
		Title:         strings.Repeat("&", lorebook.MaxTitleRunes),
		Content:       strings.Repeat("&", lorebook.MaxContentRunes),
		Keys:          keys10,
		SecondaryKeys: keys10,
		Logic:         lorebook.LogicNotAny,
		ChancePct:     100,
		Sticky:        50,
		Cooldown:      50,
		Delay:         50,
		Always:        true,
		Enabled:       true,
	}

	for _, code := range memberReqScreenLanguages {
		t.Run(code, func(t *testing.T) {
			tr := i18n.MustNewTranslator(code)
			v := settingsView{
				Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1001234567890",
				GroupID: -1001234567890, GroupTitle: strings.Repeat("Ж", 64), OpenerName: "Admin",
			}
			notice := settingsNoticeOK(settingsListEntryText(tr, "settings_lb_keys_saved", "title", worstEntry.Title))
			until := time.Now().Add(settingsInputTTL)
			screens := []settingsScreen{
				renderSettingsLorebookEntry(v, worstEntry, 9999, notice),
				renderSettingsLorebookEntry(v, lorebook.Entry{ID: 99999999999999999, Title: "A", Content: "B", Logic: lorebook.LogicAny, ChancePct: 100}, 1, ""),
				renderSettingsLorebookEntry(v, lorebook.Entry{ID: 99999999999999999, Title: "A", Content: "B", Logic: lorebook.LogicAll, ChancePct: 75}, 1, ""),
				renderSettingsLorebookKeyPrompt(v, worstEntry, "k", until, true),
				renderSettingsLorebookKeyPrompt(v, worstEntry, "s", until, true),
			}
			for idx, s := range screens {
				if units := panelUTF16Len(s.Text); units == 0 || units > 3800 {
					t.Errorf("%s screen %d: UTF-16 len = %d, want 1..3800", code, idx, units)
				}
				if rows := len(s.Keyboard.InlineKeyboard); rows > 8 {
					t.Errorf("%s screen %d: rows = %d, want <= 8", code, idx, rows)
				}
				if s.Omitted != 0 {
					t.Errorf("%s screen %d: Omitted = %d, want 0", code, idx, s.Omitted)
				}
				for _, row := range s.Keyboard.InlineKeyboard {
					for _, btn := range row {
						if len(btn.CallbackData) > 64 {
							t.Errorf("%s screen %d btn %q: %d callback bytes (> 64)", code, idx, btn.Text, len(btn.CallbackData))
						}
						limit := 40
						if len(row) > 1 {
							limit = 20
						}
						if runes := utf8.RuneCountInString(btn.Text); runes > limit {
							t.Errorf("%s screen %d btn %q: %d runes (> %d)", code, idx, btn.Text, runes, limit)
						}
					}
				}
			}
		})
	}
}
