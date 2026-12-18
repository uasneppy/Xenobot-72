package models

import (
	"math"
	"testing"
)

// TestClampFloodLimit pins the one flood limit rule /setflood, the Antiflood page and the backup
// import share: 0 and 3 to 100 are valid, and anything else is clamped to the nearest valid limit
// that keeps its meaning (review B1).
func TestClampFloodLimit(t *testing.T) {
	cases := []struct {
		in    int
		valid bool
		want  int
	}{
		{math.MinInt, false, 0},
		{-1, false, 0},
		{0, true, 0},
		{1, false, FloodLimitMin},
		{2, false, FloodLimitMin},
		{3, true, 3},
		{50, true, 50},
		{100, true, 100},
		{101, false, FloodLimitMax},
		{1_000_000_000_000, false, FloodLimitMax},
		{math.MaxInt, false, FloodLimitMax},
	}
	for _, c := range cases {
		if got := FloodLimitValid(c.in); got != c.valid {
			t.Errorf("FloodLimitValid(%d) = %v, want %v", c.in, got, c.valid)
		}
		got := ClampFloodLimit(c.in)
		if got != c.want {
			t.Errorf("ClampFloodLimit(%d) = %d, want %d", c.in, got, c.want)
		}
		if !FloodLimitValid(got) {
			t.Errorf("ClampFloodLimit(%d) = %d, which FloodLimitValid refuses", c.in, got)
		}
	}
}
