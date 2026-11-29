package modules

import (
	"testing"
	"time"
)

// TestManualDefaultUntilStaysUnderTelegramLimit proves a default /ban or /mute duration
// of the full 366 days is held 60 s under Telegram's limit, as applyTimedPunishment holds
// it, so a clock skew can never turn the timed default into a permanent one (MMZ-07).
func TestManualDefaultUntilStaysUnderTelegramLimit(t *testing.T) {
	fixed := time.Unix(1_800_000_000, 0)
	prev := punishNow
	punishNow = func() time.Time { return fixed }
	t.Cleanup(func() { punishNow = prev })

	limit := fixed.Unix() + int64(punishMaxSecs) - int64(punishMaxMargin/time.Second)

	until, ok := manualDefaultUntil(punishMaxSecs)
	if !ok {
		t.Fatal("manualDefaultUntil(366 days) ok = false, want a timed end")
	}
	if until != limit {
		t.Fatalf("manualDefaultUntil(366 days) = %d, want the clamped end %d", until, limit)
	}

	until, ok = manualDefaultUntil(3600)
	if !ok || until != fixed.Unix()+3600 {
		t.Fatalf("manualDefaultUntil(1 hour) = %d, %v, want %d, true", until, ok, fixed.Unix()+3600)
	}
}
