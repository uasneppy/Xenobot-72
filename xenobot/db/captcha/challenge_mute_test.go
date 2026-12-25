package captcha

import (
	"testing"
	"time"
)

// Ending an attempt schedules an unmute that carries the challenge mute's marker, and a late delivery
// or a moved challenge only touches the attempt it was made for.
func TestAttemptEndCarriesTheChallengeMutesMarker(t *testing.T) {
	base := time.Now().UnixNano()
	userID, chatID := base+1, -(base + 2)
	ensureCaptchaParents(t, userID, chatID)
	attempt, err := CreateCaptchaAttemptPreMessage(userID, chatID, "7", 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = DeleteCaptchaAttempt(userID, chatID)
		_ = DeleteMutedUser(userID, chatID)
	})

	expires := time.Now().Add(5 * time.Minute).UTC().Truncate(time.Microsecond)
	if ok, err := SetCaptchaAttemptDelivered(attempt.ID, 11, expires); err != nil || !ok {
		t.Fatalf("SetCaptchaAttemptDelivered() = %v, %v", ok, err)
	}
	if ok, err := SetCaptchaAttemptDelivered(attempt.ID, 12, expires); err != nil || ok {
		t.Fatalf("second SetCaptchaAttemptDelivered() = %v, %v; want refused", ok, err)
	}
	if ok, err := MoveCaptchaChallenge(attempt.ID, 10, 0, 13); err != nil || ok {
		t.Fatalf("MoveCaptchaChallenge(stale) = %v, %v; want refused", ok, err)
	}
	if ok, err := MoveCaptchaChallenge(attempt.ID, 11, 0, 13); err != nil || !ok {
		t.Fatalf("MoveCaptchaChallenge() = %v, %v", ok, err)
	}
	row, err := GetCaptchaAttemptByID(attempt.ID)
	if err != nil || row == nil || row.MessageID != 13 || !row.ExpiresAt.Equal(expires) {
		t.Fatalf("attempt = %+v, %v", row, err)
	}

	if ok, err := ReleaseCaptchaAttemptAtomic(attempt.ID, userID, chatID); err != nil || !ok {
		t.Fatalf("ReleaseCaptchaAttemptAtomic() = %v, %v", ok, err)
	}
	if ok, err := ReleaseCaptchaAttemptAtomic(attempt.ID, userID, chatID); err != nil || ok {
		t.Fatalf("second ReleaseCaptchaAttemptAtomic() = %v, %v; want already gone", ok, err)
	}
	muted, err := GetMutedUser(userID, chatID)
	if err != nil || muted == nil || muted.MuteUntil != ChallengeMuteUntil(attempt.CreatedAt) {
		t.Fatalf("scheduled unmute = %+v, %v; want the marker %d", muted, err, ChallengeMuteUntil(attempt.CreatedAt))
	}
}
