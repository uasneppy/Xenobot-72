//go:build testtools

package daydate

import (
	"testing"
	"time"
)

func TestRound2(t *testing.T) {
	var (
		tue  = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
		july = time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	)
	const (
		week2  = "2026-12-14..2026-12-20"
		year2  = "2024-01-01..2024-12-31"
		may2   = "2024-05-01..2024-05-31"
		half   = "2026-06-01..2026-06-30@06-29"
		spring = "2026-03-01..2026-05-31"
		summer = "2026-06-01..2026-08-31"
		autumn = "2026-09-01..2026-11-30"
		winter = "2025-12-01..2026-02-28"
		now    = "2026-12-01..2026-12-29"
	)
	cases := []struct {
		text, want string
		today      time.Time
	}{
		// The week and the year before last.
		{text: "the week before last", want: week2},
		{text: "the year before last", want: year2},
		{text: "in May the year before last", want: may2},
		{text: "on friday the week before last", want: "2026-12-18@12-18"},
		{text: "friday before last"},
		{text: "позаминулого тижня", want: week2},
		{text: "на позаминулому тижні", want: week2},
		{text: "позаминулий тиждень", want: week2},
		{text: "позаминулого року", want: year2},
		{text: "у травні позаминулого року", want: may2},
		{text: "3 травня позаминулого року", want: "2024-05-03"},
		{text: "позаторік", want: year2},
		{text: "позаминулої п'ятниці"},
		{text: "позаминулий грудень"},
		{text: "позапрошлая неделя", want: week2},
		{text: "на позапрошлой неделе", want: week2},
		{text: "позапрошлый год", want: year2},
		{text: "в позапрошлом году в мае", want: may2},
		{text: "la semana antepasada", want: week2},
		{text: "el año antepasado", want: year2},
		{text: "semana retrasada", want: week2},
		{text: "ano retrasado", want: year2},
		{text: "l'avant-dernière semaine", want: week2},
		{text: "l'avant-dernière année", want: year2},
		{text: "dua minggu lalu", want: week2 + "@12-15"},
		{text: "पिछले से पिछले हफ्ते", want: week2},
		{text: "पिछले से पिछले साल", want: year2},

		// Half a year.
		{text: "half a year ago", want: half},
		{text: "a half year ago", want: half},
		{text: "півроку тому", want: half},
		{text: "пів року тому", want: half},
		{text: "полгода назад", want: half},
		{text: "hace medio año", want: half},
		{text: "há meio ano", want: half},
		{text: "setengah tahun lalu", want: half},
		{text: "आधा साल पहले", want: half},
		{text: "il y a six mois", want: half},
		{text: "छह महीने पहले", want: half},
		{text: "half a month ago"},
		{text: "two and a half years ago"},
		{text: "a year and a half ago"},
		{text: "hace un año y medio"},
		{text: "півроку тому що"},

		// Seasons.
		{text: "what did we do last summer?", want: summer},
		{text: "last summer", today: july, want: "2025-06-01..2025-08-31"},
		{text: "in the summer", today: july, want: "2026-06-01..2026-07-10"},
		{text: "in the summer of 2024", want: "2024-06-01..2024-08-31"},
		{text: "last winter", want: winter},
		{text: "in winter", want: now},
		{text: "in the fall", want: autumn},
		{text: "last spring", want: spring},
		{text: "summer last year", want: "2025-06-01..2025-08-31"},
		{text: "next summer"},
		{text: "in summer we will travel"},
		{text: "Summer is here"},
		{text: "don't fall"},
		{text: "spring the trap"},
		{text: "влітку", want: summer},
		{text: "що було влітку?", want: summer},
		{text: "минулого літа", want: summer},
		{text: "минулої зими", want: winter},
		{text: "восени", want: autumn},
		{text: "навесні", want: spring},
		{text: "взимку минулого року", want: winter},
		{text: "влітку поїдемо"},
		{text: "наступного літа"},
		{text: "до літа"},
		{text: "мої літа минають"},
		{text: "летом", want: summer},
		{text: "прошлой зимой", want: winter},
		{text: "прошлым летом", want: summer},
		{text: "осенью", want: autumn},
		{text: "весной", want: spring},
		{text: "летом поедем"},
		{text: "el verano pasado", want: summer},
		{text: "en verano", want: summer},
		{text: "en el otoño", want: autumn},
		{text: "el invierno pasado", want: winter},
		{text: "en primavera", want: spring},
		{text: "l'été dernier", want: summer},
		{text: "en été", want: summer},
		{text: "pendant l'hiver dernier", want: winter},
		{text: "au printemps", want: spring},
		{text: "j'ai été là"},
		{text: "le printemps"},
		{text: "no verão passado", want: summer},
		{text: "no outono", want: autumn},
		{text: "musim panas lalu", want: summer},
		{text: "musim dingin lalu", want: winter},
		{text: "पिछली गर्मियों में", want: summer},
		{text: "सर्दियों में", want: now},
		{text: "बहुत गर्मी है"},

		// A price is no date.
		{text: "скільки коштує 3.05?"},
		{text: "3.05 це дорого коштує?"},
		{text: "сколько стоит 3.05?"},
		{text: "how much is 3.05?"},
		{text: "is it 3.05 or 4.10?"},
		{text: "3.05 чи 4.10?"},
		{text: "3.05 или 4.10?"},
		{text: "custou 3.05?"},
		{text: "vale 3.05?"},
		{text: "¿cuesta 3.05?"},
		{text: "ça coûte 3.05 ?"},
		{text: "harga 3.05?"},
		{text: "कीमत 3.05?"},
		{text: "що було 3.05 чи 4.05?", want: "2026-05-03 2026-05-04"},
		{text: "що було 3.05?", want: "2026-05-03"},

		{text: "tahun lalu di bulan Mei", want: "2025-05-01..2025-05-31"},
	}
	for _, tc := range cases {
		at := tc.today
		if at.IsZero() {
			at = tue
		}
		if got := show(Find(tc.text, at)); got != tc.want {
			t.Errorf("%s: Find(%q) = %q, want %q", at.Format("2006-01-02"), tc.text, got, tc.want)
		}
	}
}

func BenchmarkFindRepeated(b *testing.B) {
	today := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	for name, unit := range map[string]string{"friday": "Friday ", "number": "25.12 "} {
		text := ""
		for len(text) < 4000 {
			text += unit
		}
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				Find(text, today)
			}
		})
	}
}
