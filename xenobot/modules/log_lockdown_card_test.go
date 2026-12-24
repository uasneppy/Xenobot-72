//go:build testtools

package modules

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// A confirm card in the log channel names no anonymous admin when it is edited: the lift, the
// revoke, and the two "already" texts.
func TestLogCardNamesNoAnonymousAdmin(t *testing.T) {
	env := newLockdownEnv(t)
	lockdownBurstEnv(env)
	channel := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "channel"}
	setStaffLogChannel(t, env.chat.Id, channel.Id)
	joiner := env.newJoiner("Raider")
	env.join(joiner, joiner, revokeTestLink)
	env.lockAsAdmin("raid")
	env.fake.setMemberRaw(env.chat.Id, env.admin.Id, strings.Replace(
		lockdownAdminJSON(env.admin.Id, true, true), `"is_anonymous":false`, `"is_anonymous":true`, 1))
	cache.InvalidateAdminCache(env.chat.Id)
	env.cycle()

	alert := env.fake.sentTo(channel.Id)[0]
	press := func(msgID int64, data string) { pressLockdownButton(env, env.admin, channel, msgID, data) }
	card := func(act string) (int64, string) {
		press(alert.MessageID, lockdownButtonData(t, alert.Params["reply_markup"], act))
		sent := env.fake.sentTo(channel.Id)
		asked := sent[len(sent)-1]
		confirm := map[string]string{"rk": "rc", "lk": "lc"}[act]
		return asked.MessageID, lockdownButtonData(t, asked.Params["reply_markup"], confirm)
	}
	name, id := "Ad&lt;b&gt;min", strconv.FormatInt(env.admin.Id, 10)
	wantAnon := func(what string, msgID int64) {
		t.Helper()
		edits := env.alertEdits(channel.Id, msgID)
		if len(edits) == 0 {
			t.Fatalf("%s: the card was not edited", what)
		}
		text := fmt.Sprint(edits[len(edits)-1].Params["text"])
		if strings.Contains(text, name) || strings.Contains(text, id) || !strings.Contains(text, staffMarker("eventmsg_admin_anon")) {
			t.Errorf("%s:\n%s", what, text)
		}
	}

	first, confirmFirst := card("rk")
	second, confirmSecond := card("rk")
	third, confirmThird := card("lk")
	fourth, confirmFourth := card("lk")
	press(first, confirmFirst)
	wantAnon("revoke done", first)
	press(second, confirmSecond)
	wantAnon("already revoked", second)
	press(third, confirmThird)
	wantAnon("lift done", third)
	press(fourth, confirmFourth)
	wantAnon("already lifted", fourth)
}
