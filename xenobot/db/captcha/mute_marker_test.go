//go:build testtools

package captcha

import (
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	dbmodels "github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestMutedUserMarker pins the MAL-02 marker: a failure-mute schedule stores the until_date it was
// sent with, and a later schedule of the challenge mute's unmute (no end date) clears it, so the
// unmute paths never match an old marker.
func TestMutedUserMarker(t *testing.T) {
	skipIfNoDb(t)
	base := time.Now().UnixNano()
	userID, chatID := base, base+1
	ensureCaptchaParents(t, userID, chatID)
	t.Cleanup(func() {
		_ = db.DB.Where("user_id = ? AND chat_id = ?", userID, chatID).Delete(&dbmodels.CaptchaMutedUsers{}).Error
	})

	unmuteAt := time.Now().Add(24 * time.Hour)
	if err := CreateMutedUserWithMarker(userID, chatID, unmuteAt, unmuteAt.Unix()); err != nil {
		t.Fatalf("CreateMutedUserWithMarker() error = %v", err)
	}
	row, err := GetMutedUser(userID, chatID)
	if err != nil || row == nil || row.MuteUntil != unmuteAt.Unix() {
		t.Fatalf("row = %+v, %v; want marker %d", row, err, unmuteAt.Unix())
	}

	if err := CreateMutedUser(userID, chatID, time.Now()); err != nil {
		t.Fatalf("CreateMutedUser() error = %v", err)
	}
	row, err = GetMutedUser(userID, chatID)
	if err != nil || row == nil || row.MuteUntil != 0 {
		t.Fatalf("row after a challenge-mute schedule = %+v, %v; want the marker cleared", row, err)
	}
}
