//go:build testtools

package daydate

import (
	"testing"
	"time"
)

// TestComingDates: a date with no year that comes round again within weeks is not last year's when the
// sentence is about what is coming.
func TestComingDates(t *testing.T) {
	today := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		text, want string
		soon       bool // the one range found comes round again soon
	}{
		// About what is to come: no past date.
		{text: "Що плануємо на 31 грудня?"},
		{text: "що будемо робити 1 січня"},
		{text: "31.12 будемо святкувати?"},
		{text: "будемо святкувати 31.12?"},
		{text: "что будем делать 1 января?"},
		{text: "планируем на 31 декабря"},
		{text: "what are we doing on 1 January?"},
		{text: "what are we doing on January 1st?"},
		{text: "we will meet on 25 December"},
		// After a deadline word, when the latest such day is long ago.
		{text: "здати на 31 грудня"},
		{text: "до 1.01"},
		{text: "к 31 декабря"},
		{text: "due by 31 December"},
		{text: "until the 5th of January"},
		// After a deadline word, about the past.
		{text: "що було на 25 грудня?", want: "2026-12-25"},
		{text: "что было на 25 декабря?", want: "2026-12-25"},
		{text: "anything until 25 December?", want: "2026-12-25"},
		// Found, but marked when it comes round again soon.
		{text: "what happened on 31 December?", want: "2025-12-31", soon: true},
		{text: "а 1 січня?", want: "2026-01-01", soon: true},
		{text: "что с 31.12?", want: "2025-12-31", soon: true},
		{text: "що було 25 грудня?", want: "2026-12-25"},
		{text: "what about 1 March?", want: "2026-03-01", soon: true},
		{text: "what about 5 March?", want: "2026-03-05"},
		// A range that has begun ends today.
		{text: "24-31 грудня", want: "2026-12-24..2026-12-30"},
		{text: "24-31 December", want: "2026-12-24..2026-12-30"},
		{text: "Dec 24-31", want: "2026-12-24..2026-12-30"},
		// A year said or written: untouched.
		{text: "що плануємо робити, як 31 грудня минулого року?", want: "2025-12-31"},
		{text: "we will redo what we did on 31 December 2025", want: "2025-12-31"},
		{text: "до 31.12.2025", want: "2025-12-31"},
		{text: "by 1 January last year", want: "2025-01-01"},
	}
	for _, tc := range cases {
		found := Find(tc.text, today)
		if got := show(found); got != tc.want {
			t.Errorf("Find(%q) = %q, want %q", tc.text, got, tc.want)
			continue
		}
		if len(found) == 1 && found[0].ComesSoon != tc.soon {
			t.Errorf("Find(%q).ComesSoon = %v, want %v", tc.text, found[0].ComesSoon, tc.soon)
		}
	}
}

// TestRangeWithItsEndStillToCome: a range that has begun ends today, not on last year's far end.
func TestRangeWithItsEndStillToCome(t *testing.T) {
	december := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	january := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	for _, text := range []string{"24-31 грудня", "24-31 December", "Dec 24-31"} {
		for _, tc := range []struct {
			today time.Time
			want  string
		}{
			{december, "2026-12-24..2026-12-30"},
			{january, "2026-12-24..2026-12-31"},
		} {
			found := Find(text, tc.today)
			if got := show(found); got != tc.want || len(found) != 1 || found[0].ComesSoon {
				t.Errorf("%s: Find(%q) = %q %+v, want %q", tc.today.Format(time.DateOnly), text, got, found, tc.want)
			}
		}
	}
}
