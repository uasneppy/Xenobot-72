//go:build testtools

package modules

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// A switch that was never saved changed nothing, and the page says only that.
func TestSettingsDaysChatSaveFailed(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	env.daysOn(chatconv.ProviderAnthropic)
	env.day(env.chat.Id, models.ChatDayDay, "2026-12-27", 1, "one")
	writes := chatConvWrites
	writes.LogEnabled = func(context.Context, int64, bool, int64) error { return errors.New("down") }
	chatSwap(t, &chatConvWrites, writes)
	m := settingsListOpenMenuPage(env.settingsListEnv, env.chat, env.owner, settingsPageChat)
	m.press("a", settingsActToggle, "p", settingsPageChat, "t", settingsChatControlLog, "v", "0")
	env.tapKey(m, "settings_btn_yes")
	env.has(m, "common_settings_save_failed")
	if text, _ := m.last(); containsMarker(text, "settings_days_chat_left") || containsMarker(text, "settings_days_off_stored") {
		t.Errorf("a switch that was not saved reads as a half-finished deletion:\n%s", text)
	}
}

// The Yes of the card turns Daily memory on only for the company the card named.
func TestSettingsDaysCompanyChanged(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	if err := chatconv.SetProvider(context.Background(), env.chat.Id, chatconv.ProviderGoogle, 1); err != nil {
		t.Fatal(err)
	}
	m := env.open(env.owner)
	env.tapKey(m, "settings_btn_days_memory")
	env.has(m, "settings_days_card", "settings_days_card_also")
	yes, _ := m.markedButton("settings_btn_yes")
	withChatProviders(t, true, false, true)
	m.tap(yes)
	if env.conv().DaysEnabled {
		t.Fatalf("on for a company the card did not name: %q", env.conv().DaysWriter)
	}
	env.has(m, "settings_days_card")
	env.tapKey(m, "settings_btn_yes")
	if got := env.conv(); !got.DaysEnabled || got.DaysWriter != chatconv.ProviderGoogle {
		t.Errorf("after the second Yes: %+v", got)
	}
}

// Back from a day opens the page of the list that shows it.
func TestSettingsDaysBack(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	var oldest int64
	for i := 1; i <= settingsDaysPerPage+1; i++ {
		id := env.day(env.chat.Id, models.ChatDayDay, "2026-11-"+strconv.Itoa(10+i), 1, "x")
		if i == 1 {
			oldest = id
		}
	}
	m := env.open(env.owner)
	m.press("a", settingsDaysActOpenDay, "r", strconv.FormatInt(oldest, 10), "v", "1")
	env.tapKey(m, "settings_btn_back")
	if _, keyboard := m.last(); !slices.Equal(settingsListRowWidths(keyboard), []int{1, 1, 2}) {
		t.Errorf("Back from the oldest day: rows %v, want the second page", settingsListRowWidths(keyboard))
	}
}

// Delete everything in a group the server no longer allows still marks the dates, by the stored switch.
func TestSettingsDaysWipeOffList(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	env.daysOn(chatconv.ProviderAnthropic)
	env.day(env.chat.Id, models.ChatDayDay, "2026-12-27", 1, "one")
	chatSwap(t, &config.AppConfig.ChatAllowedGroups, []int64{-1})
	m := env.open(env.owner)
	env.tapKey(m, "settings_btn_days_wipe")
	env.tapKey(m, "settings_btn_yes")
	if got := env.kinds(); !slices.Contains(got, models.ChatDayGone) || slices.Contains(got, models.ChatDayDay) {
		t.Errorf("rows = %v", got)
	}
}

// The log channel hears of a deleted month by its month, of a wipe with no number when there is none, of
// Room context switched on with Daily memory, and never a point.
func TestSettingsDaysLogPosts(t *testing.T) {
	setCachedBotUsername(t, "XenobotTestBot")
	withChatProviders(t, true, true, true)
	e := newAuditEnv(t)
	chatID, ctx := e.chat.Id, context.Background()
	chatConvCleanup(t, chatID)
	settingsPresenceCleanup(t, chatID)
	t.Cleanup(func() { _ = daymem.DeleteChat(ctx, chatID) })
	seed := &settingsDaysEnv{settingsListEnv: &settingsListEnv{settingsEnv: e.settingsEnv}}
	seed.switches(true)
	month := seed.day(chatID, models.ChatDayMonth, "2025-11-01", 30, "SECRET autumn")

	var posts []string
	posts = append(posts, e.onePost(t, func() {
		e.press("a", settingsDaysActDeleteYes, "r", strconv.FormatInt(month, 10), "e", settingsCardExpiry(time.Now()))
	}))
	if !strings.Contains(posts[0], "November 2025") || strings.Contains(posts[0], "1 November") {
		t.Errorf("a deleted month is posted as:\n%s", posts[0])
	}
	posts = append(posts, e.onePost(t, func() {
		e.press("a", settingsDaysActWipeYes, "t", settingsDaysKindAll, "e", settingsCardExpiry(time.Now()))
	}))
	if !strings.Contains(posts[1], "Daily memory deleted") || strings.Contains(posts[1], "Daily memory deleted:") {
		t.Errorf("a wipe of nothing is posted as:\n%s", posts[1])
	}
	day := seed.day(chatID, models.ChatDayDay, "2026-12-27", 1, "SECRET one", "SECRET two")
	posts = append(posts, e.onePost(t, func() {
		e.press("a", settingsDaysActPoint, "r", seed.pointID("SECRET one"))
	}))
	posts = append(posts, e.onePost(t, func() {
		e.press("a", settingsDaysActDeleteYes, "r", strconv.FormatInt(day, 10), "e", settingsCardExpiry(time.Now()))
	}))
	for _, post := range posts {
		if strings.Contains(post, "SECRET") {
			t.Errorf("a post holds a point:\n%s", post)
		}
	}
}
