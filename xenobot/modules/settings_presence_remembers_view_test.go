//go:build testtools

package modules

import (
	"context"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// settingsRemembersViewItems are 14 lore items: the first is longer than the 100-rune cut and holds an
// ampersand inside the cut, the others hold one too, so the escaping is proved after the cut.
func settingsRemembersViewItems() []string {
	items := []string{"Tom & Jerry " + strings.Repeat("x", 140)}
	for i := 2; i <= 14; i++ {
		items = append(items, fmt.Sprintf("Item %02d & friends", i))
	}
	return items
}

// settingsRemembersViewShown is how the view draws one item: cut at 100 runes with an ellipsis, then escaped.
func settingsRemembersViewShown(item string) string {
	runes := []rune(item)
	if len(runes) > settingsLoreViewItemRunes {
		return html.EscapeString(string(runes[:settingsLoreViewItemRunes])) + "…"
	}
	return html.EscapeString(item)
}

// TestSettingsRemembersLoreView: with lore stored the sub-page draws [Show lore] under Clear; the view shows
// six escaped items a page, cut at 100 runes, with a pager and a page line, clamps the page, goes Back to
// the sub-page, is refused in step 1 from a group menu or with a malformed v, can be read by an
// administrator without can_change_info and writes nothing.
func TestSettingsRemembersLoreView(t *testing.T) {
	items := settingsRemembersViewItems()

	t.Run("the row exists only while lore holds items", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		_, keyboard := m.last()
		if widths := settingsListRowWidths(keyboard); !slices.Equal(widths, []int{1, 1, 1, 1, 1, 2}) {
			t.Errorf("row widths = %v, want [1 1 1 1 1 2] with no lore", widths)
		}
		if _, ok := settingsButtonByMarker(keyboard, "settings_btn_pm_view"); ok {
			t.Error("a Show lore button is drawn with no lore")
		}
		settingsRemembersSeedLore(t, env.chat.Id, items...)
		m.press("a", settingsActPresenceRemembers)
		_, keyboard = m.last()
		if widths := settingsListRowWidths(keyboard); !slices.Equal(widths, []int{1, 1, 1, 1, 1, 1, 1, 2}) {
			t.Errorf("row widths = %v, want [1 1 1 1 1 1 1 2] with lore stored", widths)
		}
		view, ok := settingsButtonByMarker(keyboard, "settings_btn_pm_view")
		if !ok {
			t.Fatal("no Show lore button with lore stored")
		}
		if fields := settingsButtonFields(t, view); fields["a"] != settingsActPresenceLoreView || fields["v"] != "1" {
			t.Errorf("Show lore carries %v, want a=pl v=1", fields)
		}
		// The view row is directly under Clear and directly above the navigation row.
		if _, ok := settingsButtonByMarker(keyboard[len(keyboard)-3:len(keyboard)-2], "settings_btn_pm_clear"); !ok {
			t.Error("Clear is not the row right above the Show lore row")
		}
		if _, ok := settingsButtonByMarker(keyboard[len(keyboard)-2:len(keyboard)-1], "settings_btn_pm_view"); !ok {
			t.Error("the Show lore row is not the one right above the navigation row")
		}
	})

	t.Run("pages, cut, escaping and the pager", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		settingsRemembersSeedLore(t, env.chat.Id, items...)
		m.press("a", settingsActPresenceRemembers)
		view, _ := m.markedButton("settings_btn_pm_view")
		m.tap(view)
		text, keyboard := m.last()
		if !containsMarker(text, "settings_pm_view_intro") {
			t.Errorf("the view lacks its intro:\n%s", text)
		}
		for i := 0; i < 6; i++ {
			if want := settingsRemembersViewShown(items[i]); !strings.Contains(text, want) {
				t.Errorf("page 1 lacks item %d %q:\n%s", i+1, want, text)
			}
		}
		if strings.Contains(text, "Tom &amp; Jerry "+strings.Repeat("x", 100)) {
			t.Error("the first item was not cut at 100 runes")
		}
		if !strings.Contains(text, "…") || !strings.Contains(text, "&amp;") {
			t.Errorf("the cut item lacks its ellipsis or the escaped ampersand:\n%s", text)
		}
		if strings.Contains(text, "Item 07") {
			t.Error("page 1 shows an item of page 2")
		}
		if !strings.Contains(text, staffMarker("staff_panel_page")+" 1 3") {
			t.Errorf("page 1 lacks the page line 1/3:\n%s", text)
		}
		if _, ok := settingsButtonByMarker(keyboard, "staff_panel_prev"); ok {
			t.Error("page 1 has a Prev button")
		}
		next, ok := settingsButtonByMarker(keyboard, "staff_panel_next")
		if !ok {
			t.Fatal("page 1 has no Next button")
		}
		if fields := settingsButtonFields(t, next); fields["a"] != settingsActPresenceLoreView || fields["v"] != "2" {
			t.Errorf("Next carries %v, want a=pl v=2", fields)
		}
		back, ok := settingsButtonByMarker(keyboard, "settings_btn_back")
		if !ok || settingsButtonFields(t, back)["a"] != settingsActPresenceRemembers {
			t.Errorf("Back must return to the sub-page (a=pm): %v", back)
		}

		m.press("a", settingsActPresenceLoreView, "v", "3")
		text, keyboard = m.last()
		for _, want := range []string{settingsRemembersViewShown(items[12]), settingsRemembersViewShown(items[13])} {
			if !strings.Contains(text, want) {
				t.Errorf("page 3 lacks %q:\n%s", want, text)
			}
		}
		if strings.Contains(text, "Item 12 &amp;") {
			t.Error("page 3 shows an item of page 2")
		}
		if _, ok := settingsButtonByMarker(keyboard, "staff_panel_next"); ok {
			t.Error("the last page has a Next button")
		}
		if _, ok := settingsButtonByMarker(keyboard, "staff_panel_prev"); !ok {
			t.Error("the last page has no Prev button")
		}

		m.press("a", settingsActPresenceLoreView, "v", "0")
		if text, _ := m.last(); !strings.Contains(text, staffMarker("staff_panel_page")+" 1 3") {
			t.Errorf("v=0 is not page 1:\n%s", text)
		}
		m.press("a", settingsActPresenceLoreView, "v", "9")
		if text, _ := m.last(); !strings.Contains(text, staffMarker("staff_panel_page")+" 3 3") {
			t.Errorf("v=9 is not the last page:\n%s", text)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("viewing the lore wrote %d presence rows", got)
		}
		if got := settingsRemembersLoreItems(t, env.chat.Id); got != len(items) {
			t.Errorf("viewing changed the lore to %d items, want %d", got, len(items))
		}
	})

	t.Run("a stale press with no lore draws the sub-page", func(t *testing.T) {
		_, m := settingsRemembersMenu(t, true, true, true)
		m.press("a", settingsActPresenceLoreView, "v", "1")
		if text, _ := m.last(); !containsMarker(text, "settings_pm_intro") {
			t.Errorf("a view with no lore drew:\n%s", text)
		}
	})

	t.Run("forged and group-menu presses are refused in step 1", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		settingsRemembersSeedLore(t, env.chat.Id, items...)
		lookups := func() int { return len(env.fake.callsFor("getChatMember")) }
		wantInvalid := func(name string, press func()) {
			t.Helper()
			before := lookups()
			press()
			if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
				t.Errorf("%s answered %q (alert %v), want the invalid-request alert", name, answer, alert)
			}
			if got := lookups(); got != before {
				t.Errorf("%s made %d getChatMember calls, want 0", name, got-before)
			}
		}
		for _, v := range []string{"ab", "", "-1", "10", "1.0"} {
			wantInvalid("v="+strconv.Quote(v), func() { m.press("a", settingsActPresenceLoreView, "v", v) })
		}
		wantInvalid("a missing v", func() { m.press("a", settingsActPresenceLoreView) })
		wantInvalid("an extra key", func() { m.press("a", settingsActPresenceLoreView, "v", "1", "x", "1") })
		groupMsg := env.openMenu(m.user)
		wantInvalid("a group menu's view", func() {
			env.press(m.user, groupMsg, env.groupFields(m.user, "a", settingsActPresenceLoreView, "v", "1"))
		})
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("refused presses wrote %d presence rows", got)
		}
	})

	t.Run("an administrator without can_change_info can view", func(t *testing.T) {
		env, _ := newSettingsPersonalityEnv(t)
		settingsSpeakingOwner(t, env, true, true)
		chatID := env.chat.Id
		settingsRemembersSeedLore(t, chatID, items...)
		t.Cleanup(func() { _ = grouplore.DeleteChat(context.Background(), chatID) })
		listEditAdmin(env.settingsEnv, env.chat, env.admin, false)
		m := settingsListOpenMenuPage(env, env.chat, env.admin, settingsPagePresence)
		m.press("a", settingsActPresencePersonality)
		m.press("a", settingsActPresenceRemembers)
		m.press("a", settingsActPresenceLoreView, "v", "1")
		text, _ := m.last()
		if !containsMarker(text, "settings_pm_view_intro") || !strings.Contains(text, settingsRemembersViewShown(items[0])) {
			t.Fatalf("an administrator without can_change_info could not view the lore:\n%s", text)
		}
		if got := settingsPresenceRows(t, chatID); got != 0 {
			t.Errorf("viewing wrote %d presence rows", got)
		}
		if got := settingsRemembersLoreItems(t, chatID); got != len(items) {
			t.Errorf("viewing changed the lore to %d items", got)
		}
	})
}

// TestSettingsRemembersLoreViewFits: 20 items of 160 ampersands in 8 languages, every page at most 3800
// UTF-16 units, every button at most 64 bytes, in a private and a group view.
func TestSettingsRemembersLoreViewFits(t *testing.T) {
	withRealLocales(t)
	items := make([]string, 20)
	for i := range items {
		items[i] = strings.Repeat("&", 160)
	}
	for _, code := range memberReqScreenLanguages {
		tr := i18n.MustNewTranslator(code)
		for viewName, v := range settingsBlacklistWorstViews(tr) {
			v.GroupTitle = strings.Repeat("Ж", 64)
			for page := 1; page <= 4; page++ {
				screen := renderSettingsPresenceLoreView(v, items, page)
				if screen.Omitted != 0 {
					t.Errorf("%s %s page %d omitted %d buttons", code, viewName, page, screen.Omitted)
				}
				if units := panelUTF16Len(screen.Text); units == 0 || units > 3800 {
					t.Errorf("%s %s page %d is %d UTF-16 units", code, viewName, page, units)
				}
				if rows := len(screen.Keyboard.InlineKeyboard); rows > 8 {
					t.Errorf("%s %s page %d has %d rows", code, viewName, page, rows)
				}
				for _, button := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
					if n := len(button.CallbackData); n < 1 || n > 64 {
						t.Errorf("%s %s page %d: %q carries %d bytes", code, viewName, page, button.Text, n)
					}
					if n := utf8.RuneCountInString(button.Text); n > 20 {
						t.Errorf("%s %s page %d: %q is %d code points, ceiling 20", code, viewName, page, button.Text, n)
					}
				}
			}
		}
	}
}

// TestPhase38ViewCode: the view's action code belongs to page pr, collides with no core action or other
// page, needs only the admin right and takes the page in the one field v.
func TestPhase38ViewCode(t *testing.T) {
	if settingsActPresenceLoreView != "pl" {
		t.Errorf("action code = %q, want pl", settingsActPresenceLoreView)
	}
	entry, ok := settingsActions[settingsActPresenceLoreView]
	if !ok || entry.pageKey != settingsPagePresence {
		t.Errorf("code pl maps to %+v (registered %v), want page %q", entry, ok, settingsPagePresence)
	}
	if slices.Contains(settingsCoreActions, settingsActPresenceLoreView) {
		t.Error("code pl collides with a core action")
	}
	for key, page := range settingsPages {
		if key == settingsPagePresence {
			continue
		}
		if _, dup := page.Actions[settingsActPresenceLoreView]; dup {
			t.Errorf("code pl collides with page %q", key)
		}
	}
	pr, _ := settingsPageByKey(settingsPagePresence)
	if got := pr.Actions[settingsActPresenceLoreView].Right; got != settingsRightAdmin {
		t.Errorf("action pl right = %v, want settingsRightAdmin", got)
	}
	if got := pr.Actions[settingsActPresenceLoreView].Fields; !slices.Equal(got, []string{"v"}) {
		t.Errorf("action pl fields = %v, want [v]", got)
	}
	if len(settingsPages) != 35 {
		t.Errorf("registered pages = %d, want 35", len(settingsPages))
	}
}
