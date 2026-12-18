package models

import (
	"math"
	"testing"
	"time"
)

// TestWarnCountIsCapped holds review B2 at the point of use: a member's row can hold any num_warns
// (a backup import used to store whatever the file said), and no read may build more than
// WarnCountMax times for it. 2 billion warns used to write about 16 GB on every read.
func TestWarnCountIsCapped(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	recent := now.Unix() - 60

	for _, stored := range []int{WarnCountMax + 1, 2_000_000_000, math.MaxInt} {
		w := &Warns{NumWarns: stored, Reasons: StringArray{"a"}, WarnTimes: Int64Array{recent}, UpdatedAt: now}
		got := w.NormalisedTimes()
		if len(got) != WarnCountMax || cap(got) != WarnCountMax {
			t.Fatalf("num_warns %d: NormalisedTimes has %d times (capacity %d), want %d", stored, len(got), cap(got), WarnCountMax)
		}
		if got[0] != recent || got[len(got)-1] != recent {
			t.Fatalf("num_warns %d: times run from %d to %d, want every time at %d", stored, got[0], got[len(got)-1], recent)
		}
		if count, reasons, times := w.Counted(0, now); count != WarnCountMax || len(times) != WarnCountMax || len(reasons) != 1 {
			t.Fatalf("num_warns %d: Counted(0) = %d warns, %d reasons, %d times; want %d, 1, %d",
				stored, count, len(reasons), len(times), WarnCountMax, WarnCountMax)
		}
		if count, reasons, times := w.Counted(7, now); count != WarnCountMax || len(times) != WarnCountMax || len(reasons) != 1 {
			t.Fatalf("num_warns %d: Counted(7) = %d warns, %d reasons, %d times; want %d, 1, %d",
				stored, count, len(reasons), len(times), WarnCountMax, WarnCountMax)
		}
	}

	// More stored times than the cap: the row still yields WarnCountMax of them.
	many := make(Int64Array, WarnCountMax+50)
	for i := range many {
		many[i] = recent
	}
	over := &Warns{NumWarns: len(many), WarnTimes: many, UpdatedAt: now}
	if got := over.NormalisedTimes(); len(got) != WarnCountMax {
		t.Fatalf("a row with %d stored times yields %d, want %d", len(many), len(got), WarnCountMax)
	}

	// A count at the cap is not touched.
	atCap := &Warns{NumWarns: WarnCountMax, UpdatedAt: now}
	if count, _, times := atCap.Counted(0, now); count != WarnCountMax || len(times) != WarnCountMax {
		t.Fatalf("num_warns at the cap: Counted(0) = %d warns, %d times; want %d of each", count, len(times), WarnCountMax)
	}
}
