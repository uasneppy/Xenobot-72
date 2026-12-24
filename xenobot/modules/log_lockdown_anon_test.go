//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// The log channel's copy of a lockdown's alert names no anonymous admin, at the post, at its
// edits and in the ban post; the Staff Group's copy names them as before.
func TestLogCopyNamesNoAnonymousAdmin(t *testing.T) {
	env := newLockdownEnv(t)
	staffChat := lockdownBurstEnv(env)
	channel := uniqueModuleChatID()
	setStaffLogChannel(t, env.chat.Id, channel)
	for i := 0; i < 2; i++ {
		joiner := env.newJoiner(fmt.Sprintf("Raider%d", i))
		env.join(joiner, joiner, revokeTestLink)
	}
	row := env.lockAsAdmin("raid")
	env.fake.setMemberRaw(env.chat.Id, env.admin.Id, strings.Replace(
		lockdownAdminJSON(env.admin.Id, true, true), `"is_anonymous":false`, `"is_anonymous":true`, 1))
	cache.InvalidateAdminCache(env.chat.Id)
	env.cycle()

	name, id := "Ad&lt;b&gt;min", strconv.FormatInt(env.admin.Id, 10)
	toStaff, toLog := env.fake.sentTo(staffChat.Id), env.fake.sentTo(channel)
	if len(toStaff) != 1 || len(toLog) != 1 {
		t.Fatalf("%d alerts reached the Staff Group and %d the log channel", len(toStaff), len(toLog))
	}
	if text := fmt.Sprint(toStaff[0].Params["text"]); !strings.Contains(text, name) || !strings.Contains(text, "tg://user?id="+id) {
		t.Errorf("the Staff Group's alert no longer names the starter:\n%s", text)
	}
	wantAnon := func(what, text string) {
		t.Helper()
		if strings.Contains(text, name) || strings.Contains(text, id) || !strings.Contains(text, staffMarker("eventmsg_admin_anon")) {
			t.Errorf("%s:\n%s", what, text)
		}
	}
	wantAnon("the log alert", fmt.Sprint(toLog[0].Params["text"]))

	// Revoke and lift: the footers of the log copy name nobody either.
	press := func(msgID int64, data string) { pressLockdownButton(env, env.admin, staffChat, msgID, data) }
	press(toStaff[0].MessageID, lockdownButtonData(t, toStaff[0].Params["reply_markup"], "rk"))
	sent := env.fake.sentTo(staffChat.Id)
	card := sent[len(sent)-1]
	press(card.MessageID, lockdownButtonData(t, card.Params["reply_markup"], "rc"))
	env.cycle()
	edits := env.alertEdits(channel, toLog[0].MessageID)
	if len(edits) != 1 {
		t.Fatalf("the log alert was edited %d times after the revoke", len(edits))
	}
	wantAnon("the revoked footer", fmt.Sprint(edits[0].Params["text"]))

	applyLockdownLiftOf(context.Background(), env.bot, env.chat.Id, &env.admin, 0, logActor{Anonymous: true})
	env.cycleUntilIdle()
	edits = env.alertEdits(channel, toLog[0].MessageID)
	if len(edits) != 2 || !strings.Contains(fmt.Sprint(edits[1].Params["text"]), staffMarker("lockdown_alert_lifted_footer")) {
		t.Fatalf("the log alert's edits after the lift = %d", len(edits))
	}
	wantAnon("the lifted footer", fmt.Sprint(edits[1].Params["text"]))
	staffEdits := env.alertEdits(staffChat.Id, toStaff[0].MessageID)
	if len(staffEdits) == 0 || !strings.Contains(fmt.Sprint(staffEdits[len(staffEdits)-1].Params["text"]), name) {
		t.Errorf("the Staff Group's footers no longer name the lifter: %v", staffEdits)
	}

	before := len(env.fake.sentTo(channel))
	run := &models.ChatLockdownBanRun{StartedBy: env.admin.Id, StartedByName: "Ad<b>min"}
	tally := map[string]map[string]int64{models.BurstStateBanned: {"": 1}}
	if outcome, err := lockdownBanLogPost(context.Background(), env.bot, row, run, tally); outcome != lockdownCallDone || err != nil {
		t.Fatalf("lockdownBanLogPost = %v, %v", outcome, err)
	}
	wantAnon("the ban post", fmt.Sprint(env.fake.sentTo(channel)[before].Params["text"]))
}
