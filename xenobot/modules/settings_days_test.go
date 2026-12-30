//go:build testtools

package modules

import (
	"context"
	"errors"
	"html"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/groupplan"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/db/timezone"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

type settingsDaysEnv struct {
	*settingsListEnv
	owner gotgbot.User
	m     *settingsBlacklistMenu
	now   time.Time
	today string
}

// newSettingsDaysEnv is a group with a provider and its owner's menu on the Days page; on turns the owner's
// Conversations, Message log and Memory on.
func newSettingsDaysEnv(t *testing.T, on bool) *settingsDaysEnv {
	t.Helper()
	setCachedBotUsername(t, "XenobotTestBot")
	withChatProviders(t, true, true, true)
	env := &settingsDaysEnv{settingsListEnv: newSettingsListEnv(t)}
	chatID := env.chat.Id
	chatConvCleanup(t, chatID)
	settingsPresenceCleanup(t, chatID)
	ctx := context.Background()
	if err := timezone.Set(ctx, chatID, "Europe/Kyiv", 1); err != nil {
		t.Fatalf("timezone.Set: %v", err)
	}
	t.Cleanup(func() {
		_ = daymem.DeleteChat(ctx, chatID)
		_ = groupplan.DeleteChat(ctx, chatID)
		_ = db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatTimezone{}).Error
	})
	env.now = time.Date(2026, 12, 29, 13, 0, 0, 0, time.UTC)
	env.today = "2026-12-29"
	chatSwap(t, &chatDaysNow, func() time.Time { return env.now })
	chatSwap(t, &chatDaysOffer, func(dayTask) bool { return true })
	if on {
		env.switches(true)
	}
	env.owner = settingsFiltersOwner(env.settingsListEnv, env.chat)
	env.m = env.open(env.owner)
	return env
}

func (e *settingsDaysEnv) open(user gotgbot.User) *settingsBlacklistMenu {
	e.t.Helper()
	return settingsListOpenMenuPage(e.settingsListEnv, e.chat, user, settingsPageDays)
}

func (e *settingsDaysEnv) switches(on bool) {
	e.t.Helper()
	ctx := context.Background()
	for _, set := range []func(context.Context, int64, bool, int64) error{
		chatconv.SetEnabled, chatconv.SetLogEnabled, chatconv.SetMemoriesEnabled,
	} {
		if err := set(ctx, e.chat.Id, on, 1); err != nil {
			e.t.Fatalf("switch: %v", err)
		}
	}
}

func (e *settingsDaysEnv) daysOn(writer string) {
	e.t.Helper()
	if err := chatconv.SetDays(context.Background(), e.chat.Id, true, writer, 1); err != nil {
		e.t.Fatalf("SetDays: %v", err)
	}
}

func (e *settingsDaysEnv) conv() chatconv.Settings {
	e.t.Helper()
	s, err := chatconv.GetFresh(context.Background(), e.chat.Id)
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *settingsDaysEnv) pres() presence.Settings {
	e.t.Helper()
	s, err := presence.GetFresh(context.Background(), e.chat.Id)
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

// day stores one row with the given points and returns its ID.
func (e *settingsDaysEnv) day(chatID int64, kind, date string, days int, texts ...string) int64 {
	e.t.Helper()
	row := models.ChatDay{ChatID: chatID, Kind: kind, Day: date, Days: days, Mood: "calm", LastLogID: 1}
	if err := db.DB.Create(&row).Error; err != nil {
		e.t.Fatalf("Create day: %v", err)
	}
	for i, text := range texts {
		if err := db.DB.Create(&models.ChatDayPoint{ChatID: chatID, DayID: row.ID, Pos: i, Text: text}).Error; err != nil {
			e.t.Fatalf("Create point: %v", err)
		}
	}
	return row.ID
}

func (e *settingsDaysEnv) kinds() []string {
	e.t.Helper()
	var kinds []string
	if err := db.DB.Model(&models.ChatDay{}).Where("chat_id = ?", e.chat.Id).Order("kind, day").Pluck("kind", &kinds).Error; err != nil {
		e.t.Fatal(err)
	}
	return kinds
}

func (e *settingsDaysEnv) pointID(text string) string {
	e.t.Helper()
	var p models.ChatDayPoint
	if err := db.DB.Where("chat_id = ? AND text = ?", e.chat.Id, text).First(&p).Error; err != nil {
		e.t.Fatal(err)
	}
	return strconv.FormatInt(p.ID, 10)
}

func (e *settingsDaysEnv) has(m *settingsBlacklistMenu, keys ...string) {
	e.t.Helper()
	text, _ := m.last()
	for _, key := range keys {
		if !containsMarker(text, key) {
			e.t.Errorf("the screen lacks %s:\n%s", key, text)
		}
	}
}

// tapKey taps the drawn button of a locale key.
func (e *settingsDaysEnv) tapKey(m *settingsBlacklistMenu, key string) {
	e.t.Helper()
	button, ok := m.markedButton(key)
	if !ok {
		text, keyboard := m.last()
		e.t.Fatalf("no button %s on %v:\n%s", key, keyboard, text)
	}
	m.tap(button)
}

// alert presses and wants one alert of the key.
func (e *settingsDaysEnv) alert(m *settingsBlacklistMenu, key string, press func()) {
	e.t.Helper()
	answers := e.answerCount()
	press()
	if got := e.answerCount() - answers; got != 1 {
		e.t.Errorf("made %d answers, want 1", got)
	}
	if text, alert := e.lastAnswer(); !alert || !strings.Contains(text, staffMarker(key)) {
		e.t.Errorf("answered %q (alert %v), want the alert %s", text, alert, key)
	}
}

func TestSettingsDays(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	m := env.m
	env.has(m, "settings_page_days", "settings_days_intro", "settings_days_none", "settings_days_notice")
	_, keyboard := m.last()
	if got := settingsListRowWidths(keyboard); !slices.Equal(got, []int{1, 1, 1, 1, 1, 2}) {
		t.Errorf("row widths = %v", got)
	}

	env.tapKey(m, "settings_btn_days_memory")
	env.has(m, "settings_days_card")
	if conv := env.conv(); conv.DaysEnabled {
		t.Fatal("the question alone turned Daily memory on")
	}
	env.tapKey(m, "settings_btn_yes")
	conv := env.conv()
	if !conv.DaysEnabled || conv.DaysWriter != chatconv.ProviderAnthropic || !env.pres().AmbientContext {
		t.Fatalf("after Yes: %+v, room context %v", conv, env.pres().AmbientContext)
	}

	// Group plans on, then off, which deletes the plans.
	env.tapKey(m, "settings_btn_days_plans")
	if !env.pres().PlansEnabled {
		t.Fatal("Group plans did not go on")
	}
	if err := groupplan.Sync(context.Background(), env.chat.Id, []groupplan.Plan{{
		ChatID: env.chat.Id, What: "a hike", Date: "2030-01-02", Sources: []int64{1}, Messages: []int64{1},
		MadeAt: time.Now(), Next: models.ChatPlanBefore, DueAt: time.Now().Add(time.Hour),
	}}); err != nil {
		t.Fatal(err)
	}
	// A press of the stored value writes nothing and keeps the plans.
	m.press("a", settingsDaysActPlans, "v", "1")
	if got := dayPlansOf(t, env.chat.Id); len(got) != 1 {
		t.Fatalf("plans = %v", got)
	}
	env.tapKey(m, "settings_btn_days_plans")
	if env.pres().PlansEnabled || len(dayPlansOf(t, env.chat.Id)) != 0 {
		t.Fatal("Group plans Off kept something")
	}

	env.alert(m, "settings_days_need_morning", func() { env.tapKey(m, "settings_btn_days_morning") })
	if err := presence.SetRitualMorning(context.Background(), env.chat.Id, true, 1); err != nil {
		t.Fatal(err)
	}
	env.tapKey(m, "settings_btn_days_morning")
	if !env.pres().RitualMemory {
		t.Fatal("the morning option did not go on")
	}
	env.tapKey(m, "settings_btn_days_morning")
	if env.pres().RitualMemory {
		t.Fatal("the morning option did not go off")
	}

	// Off with something stored asks; with nothing stored it is one tap.
	env.day(env.chat.Id, models.ChatDayDay, "2026-12-27", 1, "one")
	m = env.open(env.owner)
	env.has(m, "settings_days_count")
	env.tapKey(m, "settings_btn_days_memory")
	env.has(m, "settings_days_card_off", "settings_days_card_count")
	if !env.conv().DaysEnabled || len(env.kinds()) != 1 {
		t.Fatal("the question alone turned it off")
	}
	env.tapKey(m, "settings_btn_yes")
	if env.conv().DaysEnabled || len(env.kinds()) != 0 {
		t.Fatalf("after Yes: %+v %v", env.conv(), env.kinds())
	}
	env.tapKey(m, "settings_btn_days_memory")
	env.tapKey(m, "settings_btn_yes")
	env.tapKey(m, "settings_btn_days_memory")
	if env.conv().DaysEnabled {
		t.Error("Off with nothing stored asked a question")
	}

	// Delete everything asks, and leaves the switch on.
	env.daysOn(chatconv.ProviderAnthropic)
	env.day(env.chat.Id, models.ChatDayDay, "2026-12-27", 1, "one")
	m = env.open(env.owner)
	env.tapKey(m, "settings_btn_days_wipe")
	env.has(m, "settings_days_card_wipe", "settings_days_card_count")
	env.tapKey(m, "settings_btn_yes")
	env.has(m, "settings_days_deleted_all")
	if !env.conv().DaysEnabled || slices.Contains(env.kinds(), models.ChatDayDay) || !slices.Contains(env.kinds(), models.ChatDayGone) {
		t.Errorf("after Delete everything: on %v, %v", env.conv().DaysEnabled, env.kinds())
	}
}

func TestSettingsDaysGates(t *testing.T) {
	env := newSettingsDaysEnv(t, false)
	m := env.m
	ctx := context.Background()
	on := func() { m.press("a", settingsDaysActMemory, "v", "1") }
	withChatProviders(t, false, false, false)
	env.alert(m, "settings_days_need_provider", on)
	env.has(m, "settings_days_no_writer")
	withChatProviders(t, true, true, true)
	env.alert(m, "settings_chat_need_conversations", on)
	_ = chatconv.SetEnabled(ctx, env.chat.Id, true, 1)
	env.alert(m, "settings_chat_need_log", on)
	_ = chatconv.SetLogEnabled(ctx, env.chat.Id, true, 1)
	env.alert(m, "settings_days_need_memories", on)
	// A forged Yes meets the same gates.
	env.alert(m, "settings_days_need_memories", func() {
		m.press("a", settingsDaysActOnYes, "w", "a", "e", settingsCardExpiry(time.Now()))
	})
	env.alert(m, "settings_days_need_days", func() { m.press("a", settingsDaysActPlans, "v", "1") })
	env.alert(m, "settings_days_need_days", func() { m.press("a", settingsDaysActMorning, "v", "1") })
	if env.conv().DaysEnabled || env.pres().PlansEnabled || env.pres().RitualMemory {
		t.Fatal("a refused press wrote")
	}
	m.press("a", settingsDaysActOnYes, "w", "a", "e", "1")
	env.has(m, "settings_card_expired")

	// Self-destruct says why nothing is written.
	_ = chatconv.SetMemoriesEnabled(ctx, env.chat.Id, true, 1)
	env.daysOn(chatconv.ProviderAnthropic)
	deletionSetRule(t, env.chat.Id, deletion.KindMemberSelfDestruct, 3600)
	m = env.open(env.owner)
	env.has(m, "settings_days_self_destruct")

	// Another company than the one agreed to: paused, the button asks again, and Off stays reachable.
	if err := chatconv.SetProvider(ctx, env.chat.Id, chatconv.ProviderGoogle, 1); err != nil {
		t.Fatal(err)
	}
	env.daysOn(chatconv.ProviderGoogle)
	m = env.open(env.owner)
	env.has(m, "settings_days_paused")
	env.tapKey(m, "settings_btn_days_memory")
	env.has(m, "settings_days_card", "settings_days_card_also")
	env.tapKey(m, "settings_btn_yes")
	if got := env.conv().DaysWriter; got != chatconv.ProviderAnthropic {
		t.Errorf("writer = %q", got)
	}
	env.daysOn(chatconv.ProviderGoogle)
	m = env.open(env.owner)
	env.tapKey(m, "settings_btn_days_off")
	if env.conv().DaysEnabled {
		t.Error("the paused page cannot turn Daily memory off")
	}
}

// A moved group holds days while Daily memory is off: the page shows them and Delete everything removes them
// without leaving dates that are never written.
func TestSettingsDaysMovedGroup(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	env.day(env.chat.Id, models.ChatDayDay, "2026-12-27", 1, "one")
	m := env.open(env.owner)
	env.has(m, "settings_days_off_stored")
	env.tapKey(m, "settings_btn_days_memory")
	env.has(m, "settings_days_card", "settings_days_card_back")
	env.tapKey(m, "settings_btn_yes")
	if got := env.kinds(); !slices.Equal(got, []string{models.ChatDayDay}) {
		t.Fatalf("turning it on deleted something: %v", got)
	}
	_ = chatconv.SetDays(context.Background(), env.chat.Id, false, "", 1)
	m = env.open(env.owner)
	env.tapKey(m, "settings_btn_days_wipe")
	env.has(m, "settings_days_card_wipe")
	if text, _ := m.last(); containsMarker(text, "settings_days_card_stays") {
		t.Error("the question says Daily memory stays on while it is off")
	}
	env.tapKey(m, "settings_btn_yes")
	if got := env.kinds(); len(got) != 0 {
		t.Errorf("after Delete everything with the switch off: %v", got)
	}
}

func TestSettingsDaysList(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	env.daysOn(chatconv.ProviderAnthropic)
	chatID, other := env.chat.Id, uniqueModuleChatID()
	t.Cleanup(func() { _ = daymem.DeleteChat(context.Background(), other) })
	foreign := env.day(other, models.ChatDayDay, "2026-12-27", 1, "foreign")
	month := env.day(chatID, models.ChatDayMonth, "2025-11-01", 30, "autumn")
	day := env.day(chatID, models.ChatDayDay, "2026-12-27", 1, "p1", "p2", "p3", "p4", "p5", "p6", "p7")
	notes := env.day(chatID, models.ChatDayNotes, env.today, 0, "now")
	var foreignPoint models.ChatDayPoint
	if err := db.DB.Where("chat_id = ?", other).First(&foreignPoint).Error; err != nil {
		t.Fatal(err)
	}

	m := env.open(env.owner)
	env.tapKey(m, "settings_btn_days_show")
	env.has(m, "settings_days_list")
	_, keyboard := m.last()
	if got := settingsListRowWidths(keyboard); !slices.Equal(got, []int{2, 1, 2}) {
		t.Fatalf("list rows = %v", got)
	}
	if first := keyboard[0][0]; !strings.Contains(first.Text, staffMarker("settings_days_today")) {
		t.Errorf("first row is %q, want today so far", first.Text)
	}
	if last := keyboard[1][0]; !strings.Contains(last.Text, staffMarker("settings_days_month")) {
		t.Errorf("the month is labelled %q", last.Text)
	}
	m.tap(keyboard[0][1])
	text, _ := m.last()
	if !strings.Contains(text, "1. p1") || strings.Contains(text, "p7") || !containsMarker(text, "settings_days_mood") {
		t.Fatalf("day screen:\n%s", text)
	}

	// The second page, and a point deleted there keeps the page.
	rowID := strconv.FormatInt(day, 10)
	m.press("a", settingsDaysActOpenDay, "r", rowID, "v", "2")
	m.press("a", settingsDaysActPoint, "r", env.pointID("p7"))
	env.has(m, "settings_days_point_deleted")
	if got := dayPointsOf(t, chatID); slices.Contains(got, "p7") || len(got) != 8 {
		t.Fatalf("points = %v", got)
	}
	m.press("a", settingsDaysActPoint, "r", "999999999")
	env.has(m, "settings_entries_already_removed")

	// Another group's row and point do nothing.
	for _, press := range [][]string{
		{"a", settingsDaysActOpenDay, "r", strconv.FormatInt(foreign, 10), "v", "1"},
		{"a", settingsDaysActPoint, "r", strconv.FormatInt(foreignPoint.ID, 10)},
		{"a", settingsDaysActDelete, "r", strconv.FormatInt(foreign, 10)},
		{"a", settingsDaysActDeleteYes, "r", strconv.FormatInt(foreign, 10), "e", settingsCardExpiry(time.Now())},
	} {
		m.press(press...)
		env.has(m, "settings_entries_already_removed")
		if text, _ := m.last(); strings.Contains(text, "foreign") {
			t.Errorf("%v showed another group's point", press)
		}
	}
	if got := dayPointsOf(t, other); !slices.Equal(got, []string{"foreign"}) {
		t.Fatalf("another group's points = %v", got)
	}

	// Today: the question says the rest is not written, and the date stays gone.
	m.press("a", settingsDaysActOpenDay, "r", strconv.FormatInt(notes, 10), "v", "1")
	env.tapKey(m, "settings_btn_days_delete_day")
	env.has(m, "settings_days_card_today")
	env.tapKey(m, "settings_btn_yes")
	env.has(m, "settings_days_day_deleted")
	if got := env.kinds(); !slices.Equal(got, []string{models.ChatDayDay, models.ChatDayGone, models.ChatDayMonth}) {
		t.Fatalf("rows = %v", got)
	}
	// No, then a month.
	m.press("a", settingsDaysActOpenDay, "r", strconv.FormatInt(month, 10), "v", "1")
	env.tapKey(m, "settings_btn_days_delete_month")
	env.has(m, "settings_days_card_day")
	env.tapKey(m, "settings_btn_no")
	env.has(m, "settings_days_mood")
	env.tapKey(m, "settings_btn_days_delete_month")
	env.tapKey(m, "settings_btn_yes")
	if got := env.kinds(); !slices.Equal(got, []string{models.ChatDayDay, models.ChatDayGone}) {
		t.Fatalf("rows = %v", got)
	}

	// Eight to a page.
	for i := 1; i <= 8; i++ {
		env.day(chatID, models.ChatDayDay, "2026-11-0"+strconv.Itoa(i), 1, "x")
	}
	m.press("a", settingsDaysActList, "v", "9")
	_, keyboard = m.last()
	if got := settingsListRowWidths(keyboard); !slices.Equal(got, []int{1, 1, 2}) {
		t.Errorf("a clamped last page has rows %v", got)
	}
}

func TestSettingsAuthorityDays(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	env.daysOn(chatconv.ProviderAnthropic)
	if err := presence.SetRitualMorning(context.Background(), env.chat.Id, true, 1); err != nil {
		t.Fatal(err)
	}
	day := strconv.FormatInt(env.day(env.chat.Id, models.ChatDayDay, "2026-12-27", 1, "one"), 10)
	point := env.pointID("one")
	expiry := settingsCardExpiry(time.Now())
	owners := [][]string{
		{"a", settingsDaysActMemory, "v", "0"},
		{"a", settingsDaysActMemory, "v", "1"},
		{"a", settingsDaysActOnYes, "w", "a", "e", expiry},
		{"a", settingsDaysActWipe},
		{"a", settingsDaysActWipeYes, "e", expiry, "t", settingsDaysKindAll},
		{"a", settingsDaysActWipeYes, "e", expiry, "t", settingsDaysKindOff},
		{"a", settingsActChatDaysYes, "e", expiry, "t", settingsChatControlLog},
	}
	infos := [][]string{
		{"a", settingsDaysActPlans, "v", "1"},
		{"a", settingsDaysActMorning, "v", "1"},
		{"a", settingsDaysActPoint, "r", point},
		{"a", settingsDaysActDelete, "r", day},
		{"a", settingsDaysActDeleteYes, "r", day, "e", expiry},
	}
	stored := func() {
		t.Helper()
		if !env.conv().DaysEnabled || env.pres().PlansEnabled || env.pres().RitualMemory || len(dayPointsOf(t, env.chat.Id)) != 1 {
			t.Fatalf("a refused press wrote: %+v %+v %v", env.conv(), env.pres(), env.kinds())
		}
	}

	listEditAdmin(env.settingsEnv, env.chat, env.admin, false)
	m := env.open(env.admin)
	env.has(m, "settings_days_intro") // reading needs an admin only
	m.press("a", settingsDaysActList, "v", "1")
	m.press("a", settingsDaysActOpenDay, "r", day, "v", "1")
	env.has(m, "settings_days_mood")
	for _, press := range owners {
		env.alert(m, "settings_access_owner_only", func() { m.press(press...) })
	}
	for _, press := range infos {
		env.alert(m, "settings_no_change_info", func() { m.press(press...) })
	}
	stored()

	listEditAdmin(env.settingsEnv, env.chat, env.admin, true)
	for _, press := range owners {
		env.alert(m, "settings_access_owner_only", func() { m.press(press...) })
	}
	stored()
	for _, press := range infos[:3] {
		m.press(press...)
	}
	if !env.pres().PlansEnabled || !env.pres().RitualMemory || len(dayPointsOf(t, env.chat.Id)) != 0 {
		t.Errorf("an admin with change info: %+v %v", env.pres(), env.kinds())
	}
	m.press(infos[4]...)
	if slices.Contains(env.kinds(), models.ChatDayDay) {
		t.Errorf("an admin with change info could not delete a day: %v", env.kinds())
	}
}

func TestSettingsDaysForged(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	m := env.m
	before := env.conv()
	for _, press := range [][]string{
		{"a", settingsDaysActMemory, "v", "2"},
		{"a", settingsDaysActMemory},
		{"a", settingsDaysActPlans, "v", "x"},
		{"a", settingsDaysActList, "v", "0"},
		{"a", settingsDaysActWipeYes, "e", "1", "t", "z"},
		{"a", settingsDaysActOpenDay, "r", "0", "v", "1"},
		{"a", settingsDaysActPoint, "r", "-1"},
		{"a", settingsDaysActDeleteYes, "r", "1"},
		{"a", settingsDaysActWipe, "x", "1"},
		{"a", settingsDaysActOnYes, "e", "1"},
		{"a", settingsDaysActOnYes, "e", "1", "w", "z"},
	} {
		env.alert(m, "common_callback_invalid_request", func() { m.press(press...) })
	}
	// A group menu carries u and is refused before any write.
	for _, action := range []string{settingsDaysActMemory, settingsDaysActPlans, settingsDaysActWipe} {
		msgID := env.openMenu(env.owner)
		env.press(env.owner, msgID, env.groupFields(env.owner, "a", action, "v", "0"))
	}
	if got := env.conv(); got != before {
		t.Errorf("a forged press changed the setting: %+v", got)
	}
}

func TestSettingsDaysStaffGroup(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	env.day(env.chat.Id, models.ChatDayDay, "2026-12-27", 1, "one")
	chatSwap(t, &settingsDaysStaffLookup, func(int64) (*models.StaffGroup, error) {
		return &models.StaffGroup{}, nil
	})
	for _, press := range [][]string{
		{"a", settingsActOpen, "p", settingsPageDays},
		{"a", settingsDaysActList, "v", "1"},
		{"a", settingsDaysActWipeYes, "e", settingsCardExpiry(time.Now()), "t", settingsDaysKindAll},
	} {
		env.alert(env.m, "common_callback_invalid_request", func() { env.m.press(press...) })
	}
	if len(env.kinds()) != 1 {
		t.Error("a Staff Group press deleted days")
	}
	chatSwap(t, &settingsDaysStaffLookup, func(int64) (*models.StaffGroup, error) { return nil, errors.New("no database") })
	env.alert(env.m, "common_callback_invalid_request", func() { env.m.press("a", settingsDaysActList, "v", "1") })
	chatSwap(t, &settingsDaysStaffLookup, staff.GetStaffGroupFresh)
}

// A count that cannot be read never lets a switch delete silently.
func TestSettingsChatOffAsks(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	m := settingsListOpenMenuPage(env.settingsListEnv, env.chat, env.owner, settingsPageChat)
	controls := []struct {
		control, name string
		on            func(chatconv.Settings) bool
	}{
		{settingsChatControlSwitch, "conversations", func(s chatconv.Settings) bool { return s.Enabled }},
		{settingsChatControlLog, "log", func(s chatconv.Settings) bool { return s.LogEnabled }},
		{settingsChatControlMemory, "memory", func(s chatconv.Settings) bool { return s.MemoriesEnabled }},
	}
	off := func(control string) {
		m.press("a", settingsActToggle, "p", settingsPageChat, "t", control, "v", "0")
	}
	for _, c := range controls {
		env.switches(true)
		env.daysOn(chatconv.ProviderAnthropic)
		env.day(env.chat.Id, models.ChatDayDay, "2026-12-27", 1, "one")
		off(c.control)
		env.has(m, "settings_days_card_switch_"+c.name, "settings_days_card_count")
		if !c.on(env.conv()) || len(env.kinds()) != 1 {
			t.Fatalf("%s: the question alone changed something", c.control)
		}
		env.tapKey(m, "settings_btn_yes")
		if c.on(env.conv()) || env.conv().DaysEnabled || len(env.kinds()) != 0 {
			t.Fatalf("%s: after Yes %+v %v", c.control, env.conv(), env.kinds())
		}
		// Nothing stored: one tap.
		env.switches(true)
		off(c.control)
		if c.on(env.conv()) {
			t.Errorf("%s: Off with nothing stored asked", c.control)
		}
	}

	// Notes alone are something to lose; a count that cannot be read asks without a number.
	env.switches(true)
	env.day(env.chat.Id, models.ChatDayNotes, env.today, 0, "now")
	off(settingsChatControlLog)
	env.has(m, "settings_days_card_switch_log")
	chatSwap(t, &settingsDaysShown, func(context.Context, int64, int, int) ([]daymem.Day, int, error) {
		return nil, 0, errors.New("down")
	})
	off(settingsChatControlMemory)
	env.has(m, "settings_days_card_switch_memory")
	if text, _ := m.last(); containsMarker(text, "settings_days_card_count") {
		t.Error("a number that could not be read was shown")
	}
	if !env.conv().MemoriesEnabled || !env.conv().LogEnabled {
		t.Error("an unread count let a switch delete silently")
	}
}

func TestSettingsDaysCallbackBytes(t *testing.T) {
	const id = "99999999999999999"
	for _, fields := range []map[string]string{
		{"a": settingsDaysActOpenDay, "r": id, "v": "2"},
		{"a": settingsDaysActPoint, "r": id},
		{"a": settingsDaysActDelete, "r": id},
		{"a": settingsDaysActDeleteYes, "r": id, "e": "29999999"},
		{"a": settingsDaysActWipeYes, "e": "29999999", "t": settingsDaysKindAll},
		{"a": settingsActChatDaysYes, "e": "29999999", "t": settingsChatControlMemory},
	} {
		fields["c"] = "-1001234567890"
		if data := encodeCallbackData(settingsCallbackNamespace, fields); data == "" {
			t.Errorf("%v does not fit 64 bytes", fields)
		}
	}
}

func TestSettingsDaysPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	amp := strings.Repeat("&", 200)
	point := models.ChatDayPoint{Text: amp}
	state := settingsDaysState{
		conv: chatconv.Settings{Provider: chatconv.ProviderFeatherless, DaysEnabled: true, DaysWriter: "other"},
		pres: presence.Settings{},
		days: 99999, first: "2025-11-25", selfDestruct: true,
	}
	withChatProviders(t, true, true, true)
	full := daymem.Day{ID: 1, Kind: models.ChatDayDay, Date: "2025-12-01", Mood: strings.Repeat("&", 160)}
	for i := range settingsDaysPointPage * 2 {
		full.Points = append(full.Points, daymem.Point{ID: int64(i + 1), Text: point.Text})
	}
	chatSwap(t, &settingsDaysGet, func(context.Context, int64, int64) (daymem.Day, bool, error) { return full, true, nil })
	for _, code := range []string{"en", "uk", "ru", "es", "fr", "id", "pt", "hi"} {
		tr := i18n.MustNewTranslator(code)
		view := settingsView{Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1001234567890",
			GroupID: -1001234567890, GroupTitle: strings.Repeat("W", 64)}
		screens := []string{renderSettingsDays(view, state, "").Text}
		for _, want := range []string{chatProviderName(chatconv.ProviderAnthropic), chatProviderName(chatconv.ProviderFeatherless)} {
			if !strings.Contains(screens[0], want) {
				t.Errorf("%s page does not name %s", code, want)
			}
		}
		// The largest day screen, as the page builds it: a full page of the longest points and mood.
		press := &settingsPress{
			query: &gotgbot.CallbackQuery{}, private: true, tr: tr,
			group: &gotgbot.Chat{Id: -1001234567890, Title: strings.Repeat("W", 64), Type: "supergroup"},
		}
		notice := settingsNoticeWarn(settingsText(tr, "settings_days_delete_failed"))
		screens = append(screens, settingsDaysRow(press, 1, 1, notice).Text)
		screens = append(screens, settingsCompose(view, "settings_page_days", []string{
			settingsText(tr, "settings_days_card", i18n.TranslationParams{"provider": chatProviderName(chatconv.ProviderAnthropic)}),
			settingsText(tr, "settings_days_card_also", i18n.TranslationParams{"conversations": chatProviderName(chatconv.ProviderFeatherless), "provider": chatProviderName(chatconv.ProviderAnthropic)}),
		}, "", false))
		for i, text := range screens {
			// Telegram counts the text as read: entities as one character.
			if n := len(utf16.Encode([]rune(html.UnescapeString(memberReqTagRe.ReplaceAllString(text, ""))))); n > 3800 {
				t.Errorf("%s screen %d is %d units", code, i, n)
			}
		}
		// Dates and months in the reader's language.
		if got := settingsDaysLabel(tr, daymem.Day{Kind: models.ChatDayMonth, Date: "2025-12-01"}, "2026-12-29"); !strings.Contains(got, "2025") || strings.Contains(got, "|") {
			t.Errorf("%s month label %q", code, got)
		}
	}
	uk := i18n.MustNewTranslator("uk")
	if got := settingsDaysLabel(uk, daymem.Day{Kind: models.ChatDayMonth, Date: "2025-12-01"}, "2026-12-29"); got != "грудень 2025" {
		t.Errorf("uk month = %q", got)
	}
	if got := settingsDaysDate(uk, "2025-12-27", "2026-12-29"); got != "27 грудня 2025" {
		t.Errorf("uk date = %q", got)
	}
	if got := settingsDaysDate(uk, "2026-12-27", "2026-12-29"); got != "27 грудня" {
		t.Errorf("uk date of this year = %q", got)
	}
}

// Points and moods are the writer's text: escaped, on one line and with no bidirectional controls.
func TestSettingsDaysShowsSafeText(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	day := strconv.FormatInt(env.day(env.chat.Id, models.ChatDayDay, "2026-12-27", 1, "<b>a</b>\n\n\u202eb"), 10)
	env.m.press("a", settingsDaysActOpenDay, "r", day, "v", "1")
	if text, _ := env.m.last(); !strings.Contains(text, "1. &lt;b&gt;a&lt;/b&gt; b") {
		t.Errorf("point shown as:\n%s", text)
	}
}

func TestSettingsDriftDays(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	// The page shows what the apply functions stored, and writes what they write.
	if res := applyChatDays(context.Background(), env.chat.Id, true, 1); res.Outcome != chatApplied {
		t.Fatal(res)
	}
	if res := applyPresencePlansEnabled(context.Background(), env.chat.Id, true, 1); res.Outcome != presenceApplied {
		t.Fatal(res)
	}
	m := env.open(env.owner)
	for _, key := range []string{"settings_btn_days_memory", "settings_btn_days_plans"} {
		button, ok := m.markedButton(key)
		if !ok || settingsButtonFields(t, button)["v"] != "0" || !strings.Contains(button.Text, "✅") {
			t.Errorf("%s = %+v", key, button)
		}
	}
	settingsDaysAuditWants(t, env, "days", "plans", "morning", "room")
}

func settingsDaysAuditWants(t *testing.T, env *settingsDaysEnv, ids ...string) {
	t.Helper()
	lines, err := settingsAuditDays(context.Background(), logView{Tr: i18n.MustNewTranslator("en")}, &env.chat)
	var got []string
	for _, line := range lines {
		got = append(got, line.Key)
	}
	if err != nil || !slices.Equal(got, ids) {
		t.Errorf("audit = %v, %v; want %v", got, err, ids)
	}
}

func TestPhase61Codes(t *testing.T) {
	for _, code := range []string{"wn", "wt", "wz", "wl", "wk", "wa", "we", "wo", "wp", "wq", "wu"} {
		if entry, ok := settingsActions[code]; !ok || entry.pageKey != settingsPageDays {
			t.Errorf("code %q maps to %+v", code, entry)
		}
	}
	if entry := settingsActions["wx"]; entry.pageKey != settingsPageChat {
		t.Errorf("wx maps to %+v", entry)
	}
	page, ok := settingsPageByKey(settingsPageDays)
	if !ok || !page.OffMain || !page.PrivateOnly || page.Hidden == nil {
		t.Errorf("page wm = %+v", page)
	}
	if len(settingsPages) != 38 || settingsMainOwnerRows != 18 {
		t.Errorf("pages %d, owner rows %d", len(settingsPages), settingsMainOwnerRows)
	}
	if memActOptOut != "w" || memActClose != "x" {
		t.Errorf("memories codes = %q %q", memActOptOut, memActClose)
	}
}

// A deletion that fails leaves the switch off and days stored: the page says both, and turning it on asks first.
func TestSettingsDaysFailedDelete(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	env.daysOn(chatconv.ProviderAnthropic)
	env.day(env.chat.Id, models.ChatDayDay, "2026-12-27", 1, "one")
	chatSwap(t, &chatDaysDeleteChat, func(context.Context, int64) error { return errors.New("down") })
	m := env.open(env.owner)
	env.tapKey(m, "settings_btn_days_memory")
	env.tapKey(m, "settings_btn_yes")
	env.has(m, "settings_days_delete_failed", "settings_days_off_stored")
	if _, ok := m.markedButton("settings_btn_days_wipe"); !ok {
		t.Error("no Delete everything after a failed delete")
	}
	if env.conv().DaysEnabled || len(env.kinds()) != 1 {
		t.Fatalf("on %v, rows %v", env.conv().DaysEnabled, env.kinds())
	}
	env.tapKey(m, "settings_btn_days_memory")
	env.has(m, "settings_days_card", "settings_days_card_back")
}

// The same after a Conversations switch: that page says what stayed.
func TestSettingsDaysFailedDeleteFromChat(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	env.daysOn(chatconv.ProviderAnthropic)
	env.day(env.chat.Id, models.ChatDayDay, "2026-12-27", 1, "one")
	chatSwap(t, &chatDaysDeleteChat, func(context.Context, int64) error { return errors.New("down") })
	m := settingsListOpenMenuPage(env.settingsListEnv, env.chat, env.owner, settingsPageChat)
	m.press("a", settingsActToggle, "p", settingsPageChat, "t", settingsChatControlLog, "v", "0")
	env.tapKey(m, "settings_btn_yes")
	env.has(m, "settings_days_chat_left", "settings_days_off_stored")
	if env.conv().LogEnabled || len(env.kinds()) != 1 {
		t.Fatalf("log %v, rows %v", env.conv().LogEnabled, env.kinds())
	}
}
