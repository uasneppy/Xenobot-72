//go:build testtools

package modules

import (
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
)

// liveRestricted makes the fake answer the member's getChatMember as restricted with no right
// to send and the given end date.
func (e *captchaReviewTimeoutEnv) liveRestricted(until int64) {
	e.client.responses["getChatMember"] = json.RawMessage(fmt.Sprintf(
		`{"status":"restricted","user":{"id":%d,"is_bot":false,"first_name":"Member"},"is_member":true,"can_send_messages":false,"until_date":%d}`,
		e.userID, until))
}

// TestCaptchaFailureMuteCarriesMarker pins MAL-02: the failure mute is sent with until_date, and
// the schedule stores that same marker, so the unmute paths can tell it from a mute placed later.
func TestCaptchaFailureMuteCarriesMarker(t *testing.T) {
	env := newCaptchaReviewTimeoutEnv(t)

	if err := executeCaptchaFailureAction(env.bot, env.chatID, env.userID, "mute", time.Now().Add(captchaFailureMuteSpan)); err != nil {
		t.Fatalf("executeCaptchaFailureAction(mute) error = %v", err)
	}
	row, err := captcha.GetMutedUser(env.userID, env.chatID)
	if err != nil || row == nil || row.MuteUntil == 0 {
		t.Fatalf("muted row = %+v, %v; want a schedule with a marker", row, err)
	}
	mutes := callsForUser(env.client, "restrictChatMember", env.userID)
	if len(mutes) != 1 {
		t.Fatalf("restrictChatMember calls = %d, want the failure mute", len(mutes))
	}
	if got := fmt.Sprint(mutes[0].Params["until_date"]); got != strconv.FormatInt(row.MuteUntil, 10) {
		t.Fatalf("failure mute until_date = %s, want the stored marker %d", got, row.MuteUntil)
	}
}

// TestCaptchaUnmuteKeepsLaterRestriction pins MAL-02: the fallback unmute worker and /captcha off
// lift the failure mute only while the live restriction still ends at its marker; an admin's
// mute placed since (another end date, or none) and a ban are left alone and the schedule is
// dropped.
func TestCaptchaUnmuteKeepsLaterRestriction(t *testing.T) {
	cases := []struct {
		name        string
		live        func(e *captchaReviewTimeoutEnv, marker int64)
		wantRestore bool
	}{
		{name: "still the captcha mute", live: func(e *captchaReviewTimeoutEnv, m int64) { e.liveRestricted(m) }, wantRestore: true},
		{name: "admin muted for good", live: func(e *captchaReviewTimeoutEnv, _ int64) { e.liveRestricted(0) }},
		{name: "admin muted for a week", live: func(e *captchaReviewTimeoutEnv, m int64) { e.liveRestricted(m + 6*86400) }},
		{name: "banned", live: func(e *captchaReviewTimeoutEnv, _ int64) { e.liveStatus("kicked") }},
	}
	runs := []struct {
		name string
		do   func(t *testing.T, e *captchaReviewTimeoutEnv)
	}{
		{name: "worker", do: func(_ *testing.T, e *captchaReviewTimeoutEnv) { unmuteExpiredCaptchaUsers(e.bot) }},
		{name: "captcha off", do: func(t *testing.T, e *captchaReviewTimeoutEnv) {
			// Only the schedule is pending here, not a challenge.
			if err := db.DB.Where("chat_id = ?", e.chatID).Delete(&db.CaptchaAttempts{}).Error; err != nil {
				t.Fatalf("delete the attempt: %v", err)
			}
			_ = disableCaptchaForChat(e.bot, e.chatID)
		}},
	}
	for _, run := range runs {
		for _, tc := range cases {
			t.Run(run.name+"/"+tc.name, func(t *testing.T) {
				env := newCaptchaReviewTimeoutEnv(t)
				marker := time.Now().Add(-time.Minute).Unix()
				if err := captcha.CreateMutedUserWithMarker(env.userID, env.chatID, time.Unix(marker, 0), marker); err != nil {
					t.Fatalf("CreateMutedUserWithMarker() error = %v", err)
				}
				tc.live(env, marker)

				run.do(t, env)

				if got := unmutesOf(t, env.client, env.userID); (got > 0) != tc.wantRestore {
					t.Fatalf("unmutes = %d, want restored %v", got, tc.wantRestore)
				}
				if got := len(callsForUser(env.client, "restrictChatMember", env.userID)); !tc.wantRestore && got != 0 {
					t.Fatalf("restrictChatMember calls = %d, want none over someone else's restriction or a ban", got)
				}
				if row, err := captcha.GetMutedUser(env.userID, env.chatID); err != nil || row != nil {
					t.Fatalf("muted row = %+v, %v; want it settled and gone", row, err)
				}
			})
		}
	}
}

// TestCaptchaSchedulesOfOlderAttempts: the schedule that a released attempt leaves behind still lifts a
// challenge mute with no end date when the attempt may come from an older build, and only then.
func TestCaptchaSchedulesOfOlderAttempts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		created time.Time
		lifted  bool
	}{
		{name: "older attempt", created: captchaProcessStart.Add(-time.Minute), lifted: true},
		{name: "attempt of this run", created: captchaProcessStart.Add(2 * time.Second)},
	} {
		for name, run := range map[string]func(e *captchaReviewTimeoutEnv){
			"worker":      func(e *captchaReviewTimeoutEnv) { unmuteExpiredCaptchaUsers(e.bot) },
			"captcha off": func(e *captchaReviewTimeoutEnv) { _ = disableCaptchaForChat(e.bot, e.chatID) },
		} {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				env := newCaptchaReviewTimeoutEnv(t)
				attempt, err := captcha.GetCaptchaAttemptIncludingExpired(env.userID, env.chatID)
				if err != nil || attempt == nil {
					t.Fatalf("attempt = %+v, %v", attempt, err)
				}
				if err := db.DB.Model(attempt).Update("created_at", tc.created).Error; err != nil {
					t.Fatal(err)
				}
				// The process ends between the release and the live read.
				if claimed, err := captcha.ReleaseCaptchaAttemptAtomic(attempt.ID, env.userID, env.chatID); err != nil || !claimed {
					t.Fatalf("release = %v, %v", claimed, err)
				}
				env.liveRestricted(0)

				run(env)

				if got := unmutesOf(t, env.client, env.userID); (got > 0) != tc.lifted {
					t.Fatalf("unmutes = %d, want lifted %v", got, tc.lifted)
				}
				if row, err := captcha.GetMutedUser(env.userID, env.chatID); err != nil || row != nil {
					t.Fatalf("muted row = %+v, %v; want it settled and gone", row, err)
				}
			})
		}
	}
}
