package chatprompt

import (
	"testing"
	"time"
)

func TestClockLine(t *testing.T) {
	kyiv := time.FixedZone("", 2*3600)
	delhi := time.FixedZone("", 5*3600+1800)
	at := time.Date(2026, 12, 23, 12, 5, 0, 0, time.UTC)
	const rest = " in this group. Mention the date or the time only when it matters to the answer.]\n\n"
	for _, tc := range []struct {
		name string
		at   time.Time
		want string
	}{
		{"utc", at, "[Now: Wednesday, 23 December 2026, 12:05 (UTC)" + rest},
		{"kyiv", at.In(kyiv), "[Now: Wednesday, 23 December 2026, 14:05 (UTC+02:00)" + rest},
		{"next day in delhi", at.Add(8 * time.Hour).In(delhi), "[Now: Thursday, 24 December 2026, 01:35 (UTC+05:30)" + rest},
		{"unknown", time.Time{}, ""},
	} {
		if got := ClockLine(tc.at); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
