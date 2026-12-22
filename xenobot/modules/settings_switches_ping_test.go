//go:build testtools

package modules

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/reports"
)

// TestSettingsReportThreshold holds the report threshold of the Switches page to /reports ping: the
// same stored row, a page that draws what is stored, the same refusals and no forged press.
func TestSettingsReportThreshold(t *testing.T) {
	const menuMsgID = 7272
	ping := func(t *testing.T, chatID int64) int {
		t.Helper()
		n, err := reports.PingAfter(context.Background(), chatID)
		if err != nil {
			t.Fatalf("PingAfter: %v", err)
		}
		return n
	}
	press := func(t *testing.T, env *settingsEnv, chatID int64, action, v string) {
		t.Helper()
		chat := env.chat
		chat.Id = chatID
		settingsSwPress(t, env, chat, menuMsgID, "a", action, "p", "t", "t", settingsSwPingKey, "v", v)
	}

	t.Run("the page and the command store the same row", func(t *testing.T) {
		env := newSettingsSwitchesEnv(t)
		menuChat := env.addChat()
		settingsSwCleanup(t, menuChat.Id)

		settingsSwRunReports(env, env.chat, "ping 3")
		press(t, env, menuChat.Id, "st", "3")

		command, ok := settingsSwReportsRow(t, env.chat.Id)
		menu, menuOK := settingsSwReportsRow(t, menuChat.Id)
		if !ok || !menuOK || command.PingAfter != 3 || menu.PingAfter != 3 || menu.Status != command.Status || menu.Enabled != command.Enabled {
			t.Errorf("command row = %+v, page row = %+v, want both threshold 3", command, menu)
		}
		if !settingsAntifloodSentHas(env, env.chat.Id, staffMarker("reports_ping_set")) {
			t.Error("/reports ping 3 was not confirmed")
		}
		text, keyboard := env.lastEdit(menuChat.Id, menuMsgID)
		selected := slices.ContainsFunc(settingsAllButtons(keyboard), func(b gotgbot.InlineKeyboardButton) bool {
			return b.Text == settingsSelectedPrefix+"3"
		})
		if !strings.Contains(text, staffMarker("settings_sw_ping")) || !selected {
			t.Errorf("page = %q %+v, want the line and 3 selected", text, keyboard)
		}
	})

	t.Run("a threshold set by command is drawn on the page", func(t *testing.T) {
		env := newSettingsSwitchesEnv(t)
		settingsSwRunReports(env, env.chat, "ping 4")
		_, _, keyboard := settingsSwOpenPage(t, env)
		if !slices.ContainsFunc(settingsAllButtons(keyboard), func(b gotgbot.InlineKeyboardButton) bool {
			return b.Text == settingsSelectedPrefix+"4"
		}) {
			t.Errorf("keyboard = %+v, want 4 selected", keyboard)
		}
	})

	t.Run("a value outside 1 to 5 and a forged press write nothing", func(t *testing.T) {
		env := newSettingsSwitchesEnv(t)
		for _, args := range []string{"ping 0", "ping 6", "ping", "ping two", "ping 03"} {
			settingsSwRunReports(env, env.chat, args)
		}
		for _, v := range []string{"0", "6", "03", "-1", "x"} {
			press(t, env, env.chat.Id, "st", v)
		}
		press(t, env, env.chat.Id, "tg", "2")
		if _, has := settingsSwReportsRow(t, env.chat.Id); has {
			t.Errorf("a refused value wrote a row")
		}
		if !settingsAntifloodSentHas(env, env.chat.Id, staffMarker("reports_ping_usage")) {
			t.Error("/reports ping 6 did not answer the usage")
		}
	})

	t.Run("a bot that is not an admin is refused by both", func(t *testing.T) {
		env := newSettingsSwitchesEnv(t)
		env.fake.setBotRole(env.chat.Id, staffRoleMember)
		refusal := staffMarker("connections_is_user_connected_bot_not_admin")
		settingsSwRunReports(env, env.chat, "ping 4")
		press(t, env, env.chat.Id, "st", "4")
		text, _ := env.lastEdit(env.chat.Id, menuMsgID)
		if !settingsAntifloodSentHas(env, env.chat.Id, refusal) || !strings.Contains(text, refusal) {
			t.Errorf("page = %q, want both refused", text)
		}
		if n := ping(t, env.chat.Id); n != 1 {
			t.Errorf("threshold = %d, want 1", n)
		}
	})

	t.Run("a plain member is refused by both", func(t *testing.T) {
		env := newSettingsSwitchesEnv(t)
		env.admin.Id = uniqueLinkOwnerID()
		settingsSwRunReports(env, env.chat, "ping 4")
		press(t, env, env.chat.Id, "st", "4")
		if n := ping(t, env.chat.Id); n != 1 {
			t.Errorf("threshold = %d, want 1", n)
		}
	})
}
