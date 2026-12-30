//go:build testtools

package daydate

import (
	"strings"
	"testing"
	"time"
)

func TestFindDates(t *testing.T) {
	// A Tuesday.
	today := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
	january := time.Date(2027, 1, 3, 1, 30, 0, 0, time.UTC)
	cases := []struct {
		text  string
		today time.Time
		want  string // "from..to" joined by " "; "" for none
	}{
		{text: "what was on 25.12?", want: "2026-12-25"},
		{text: "і що було 25/12", want: "2026-12-25"},
		{text: "2026-12-25 pls", want: "2026-12-25"},
		{text: "25.12.2025.", want: "2025-12-25"},
		{text: "03.05.26", want: "2026-05-03"},
		{text: "31.12", today: january, want: "2026-12-31"},
		{text: "29.02", want: "2024-02-29"},
		{text: "31.12", want: "2025-12-31"},

		{text: "what happened on 25 december?", want: "2026-12-25"},
		{text: "December 25th was fun", want: "2026-12-25"},
		{text: "on the 5th of May", want: "2026-05-05"},
		{text: "in November", want: "2026-11-01..2026-11-30"},
		{text: "in march", want: "2026-03-01..2026-03-31"},
		{text: "in may we met", want: "2026-05-01..2026-05-31"},
		{text: "remember december?", want: "2026-12-01..2026-12-29"},
		{text: "in December 20 people joined", want: "2026-12-01..2026-12-29"},
		{text: "two weeks ago", want: "2026-12-14..2026-12-20"},
		{text: "what did we say 3 days ago", want: "2026-12-26"},
		{text: "a month ago", want: "2026-11-01..2026-11-30"},

		{text: "що було 25 грудня?", want: "2026-12-25"},
		{text: "а 3-го січня", want: "2026-01-03"},
		{text: "що ми обговорювали в листопаді", want: "2026-11-01..2026-11-30"},
		{text: "два тижні тому", want: "2026-12-14..2026-12-20"},
		{text: "5 днів тому", want: "2026-12-24"},

		{text: "что было 25 декабря", want: "2026-12-25"},
		{text: "в мае", want: "2026-05-01..2026-05-31"},
		{text: "неделю назад", want: "2026-12-21..2026-12-27"},
		{text: "три дня назад", want: "2026-12-26"},

		{text: "¿qué pasó el 25 de diciembre?", want: "2026-12-25"},
		{text: "en mayo", want: "2026-05-01..2026-05-31"},
		{text: "hace dos semanas", want: "2026-12-14..2026-12-20"},

		{text: "le 1er décembre", want: "2026-12-01"},
		{text: "le 2 mars", want: "2026-03-02"},
		{text: "en novembre", want: "2026-11-01..2026-11-30"},
		{text: "il y a 3 jours", want: "2026-12-26"},

		{text: "25 de dezembro", want: "2026-12-25"},
		{text: "em março", want: "2026-03-01..2026-03-31"},
		{text: "duas semanas atrás", want: "2026-12-14..2026-12-20"},
		{text: "há 3 dias", want: "2026-12-26"},

		{text: "tanggal 25 Desember", want: "2026-12-25"},
		{text: "di bulan Maret", want: "2026-03-01..2026-03-31"},
		{text: "dua minggu yang lalu", want: "2026-12-14..2026-12-20"},
		{text: "seminggu lalu", want: "2026-12-21..2026-12-27"},

		{text: "25 दिसंबर को क्या हुआ", want: "2026-12-25"},
		{text: "२५ दिसंबर", want: "2026-12-25"},
		{text: "नवंबर में", want: "2026-11-01..2026-11-30"},
		{text: "दो हफ्ते पहले", want: "2026-12-14..2026-12-20"},

		{text: "25.12, 24.12, 23.12 and 22.12", want: "2026-12-25 2026-12-24 2026-12-23"},
		{text: "25.12 or 25 December", want: "2026-12-25"},

		// Ordinary words, times, prices and versions.
		{text: "see you at 17:30"},
		{text: "it is 3.5 km from here"},
		{text: "12.05 км пішки"},
		{text: "update to v4.0"},
		{text: "v25.12 is out"},
		{text: "Python 3.12 rocks"},
		{text: "version 10.11"},
		{text: "release 1.25.12"},
		{text: "server 192.168.10.12"},
		{text: "it costs $12.10"},
		{text: "це коштує 12.10 грн"},
		{text: "jam 12.10"},
		{text: "о 17.10 буду"},
		{text: "open 24/7"},
		{text: "rated 10/10"},
		{text: "add 1/2 cup"},
		{text: "https://example.com/2026-12-25/x"},
		{text: "you may march"},
		{text: "you may march 5 km"},
		{text: "may 5 people join?"},
		{text: "we 2 may go"},
		{text: "the 2 may disagree"},
		{text: "March is coming, or so they may say"},
		{text: "the march was long"},
		{text: "лютий мороз і листопад"},
		{text: "Марта, привіт"},
		{text: "Rio de Janeiro"},
		{text: "2 mayo jars"},
		{text: "j'ai mangé 2 mars"},
		{text: "next november"},
		{text: "31.02"},
		{text: "25.12.2027"},
		{text: "17:30 december is nice", want: "2026-12-01..2026-12-29"},
		{text: "two hours ago"},
		{text: "тому два дні я зайнятий"},
		{text: ""},
	}
	for _, tc := range cases {
		at := tc.today
		if at.IsZero() {
			at = today
		}
		var got []string
		for _, r := range Find(tc.text, at) {
			s := r.From.Format("2006-01-02")
			if !r.To.Equal(r.From) {
				s += ".." + r.To.Format("2006-01-02")
			}
			got = append(got, s)
		}
		if joined := strings.Join(got, " "); joined != tc.want {
			t.Errorf("Find(%q) = %q, want %q", tc.text, joined, tc.want)
		}
	}
}
