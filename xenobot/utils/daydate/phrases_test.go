//go:build testtools

package daydate

import (
	"strings"
	"testing"
	"time"
)

func show(found []Range) string {
	var out []string
	for _, r := range found {
		s := r.From.Format("2006-01-02")
		if !r.To.Equal(r.From) {
			s += ".." + r.To.Format("2006-01-02")
		}
		if !r.Near.IsZero() {
			s += "@" + r.Near.Format("01-02")
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestPhrases(t *testing.T) {
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 12, 0, 0, 0, time.UTC) }
	var (
		tue     = day(2026, 12, 29) // the usual day of asking
		mon     = day(2026, 12, 28)
		sun     = day(2027, 1, 3)
		newYear = day(2027, 1, 1) // a Friday
		leap    = day(2028, 2, 29)
		mar31   = day(2026, 3, 31)
	)
	const (
		lastWeek  = "2026-12-21..2026-12-27"
		lastMonth = "2026-11-01..2026-11-30"
		lastYear  = "2025-01-01..2025-12-31"
		fri       = "2026-12-25@12-25"
		twoWeeks  = "2026-12-14..2026-12-20@12-15"
	)
	cases := map[string][]struct {
		text, want string
		today      time.Time
	}{
		"en": {
			{text: "what was on 3.05?", want: "2026-05-03"},
			{text: "in december last year", want: "2025-12-01..2025-12-31"},
			{text: "last december was cold", want: "2025-12-01..2025-12-31"},
			{text: "last november", want: lastMonth},
			{text: "25 december next year"},
			{text: "next year in may"},
			{text: "on 3 may last year", want: "2025-05-03"},
			{text: "what did we do last week?", want: lastWeek},
			{text: "last month was wild", want: lastMonth},
			{text: "last year", want: lastYear},
			{text: "a year ago", want: "2025-12-01..2025-12-31@12-29"},
			{text: "two weeks ago", want: twoWeeks},
			{text: "a couple of weeks ago", want: twoWeeks},
			{text: "a few days ago", want: "2026-12-26@12-26"},
			{text: "half a year ago"},
			{text: "a month ago", today: mar31, want: "2026-02-01..2026-02-28@02-28"},
			{text: "a year ago", today: leap, want: "2027-02-01..2027-02-28@02-28"},
			{text: "last week", today: newYear, want: lastWeek},
			{text: "last month", today: newYear, want: "2026-12-01..2026-12-31"},
			{text: "last year", today: newYear, want: "2026-01-01..2026-12-31"},
			{text: "last week", today: mon, want: lastWeek},
			{text: "last week", today: sun, want: lastWeek},
			{text: "what did we decide last friday?", want: fri},
			{text: "friday's plan, remember?", want: fri},
			{text: "who came on tuesday", want: "2026-12-22@12-22"},
			{text: "on sunday", today: sun, want: "2026-12-27@12-27"},
			{text: "on sunday", today: mon, want: "2026-12-27@12-27"},
			{text: "last fri was fun", want: fri},
			{text: "last week on friday", today: newYear, want: fri},
			{text: "on friday we will meet"},
			{text: "see you friday"},
			{text: "next friday"},
			{text: "every friday we play"},
			{text: "black friday deals"},
			{text: "friday next week"},
			{text: "j'ai sept 2 chats"},
			{text: "i sat on the sun"},
			{text: "what happened on the 20th?", want: "2026-12-20"},
			{text: "on the 31st", today: day(2026, 3, 5), want: "2026-01-31"},
			{text: "he lives on the 20th floor"},
			{text: "Dec. 20", want: "2026-12-20"},
			{text: "Dec 24-25", want: "2026-12-24..2026-12-25"},
			{text: "24 and 25 december", want: "2026-12-24 2026-12-25"},
			{text: "it is 10.10 am"},
			{text: "room 12.10?"},
			{text: "Windows 10.12?"},
			{text: "€ 25.12"},
			{text: "25.12 € each?"},
			{text: "score 3.05?"},
			{text: "the march, 5 of us"},
			{text: "call +1 555 12.10.99.1"},
		},
		"uk": {
			{text: "що було 3.05?", want: "2026-05-03"},
			{text: "за 3.05", want: "2026-05-03"},
			{text: "кава 3.05"},
			{text: "3.05 грн?"},
			{text: "python 3.11?"},
			{text: "+3.05?"},
			{text: "3 травня минулого року", want: "2025-05-03"},
			{text: "торік у грудні", want: "2025-12-01..2025-12-31"},
			{text: "минулого грудня", want: "2025-12-01..2025-12-31"},
			{text: "у листопаді минулого року", want: "2025-11-01..2025-11-30"},
			{text: "минулого листопада", want: lastMonth},
			{text: "3 травня наступного року"},
			{text: "минулого тижня", want: lastWeek},
			{text: "а на минулому тижні?", want: lastWeek},
			{text: "минулого місяця", want: lastMonth},
			{text: "в минулому році", want: lastYear},
			{text: "рік тому", want: "2025-12-01..2025-12-31@12-29"},
			{text: "пару тижнів тому", want: twoWeeks},
			{text: "кілька днів тому", want: "2026-12-26@12-26"},
			{text: "місяць тому", want: "2026-11-01..2026-11-30@11-29"},
			{text: "це був важкий тиждень тому що дощ"},
			{text: "що було в п'ятницю?", want: fri},
			{text: "в п’ятницю ходили", want: fri},
			{text: "у пʼятницю", want: fri},
			{text: "в пятницю", want: fri},
			{text: "минулої суботи", want: "2026-12-26@12-26"},
			{text: "у пт було весело", want: fri},
			{text: "в понеділок", want: "2026-12-28@12-28"},
			{text: "щоп'ятниці граємо"},
			{text: "кожну п'ятницю"},
			{text: "наступної п'ятниці"},
			{text: "в п'ятницю будемо грати"},
			{text: "читаю «субота» зараз"},
			{text: "здамо до п'ятниці"},
			{text: "20 числа", want: "2026-12-20"},
			{text: "що було 25-го?", want: "2026-12-25"},
			{text: "живу на 5-го поверху"},
			{text: "24-25 грудня", want: "2026-12-24..2026-12-25"},
			{text: "24 і 25 грудня", want: "2026-12-24 2026-12-25"},
			{text: "25.12 злотих"},
			{text: "10.10 вечора"},
			{text: "лютий був лютий"},
			{text: "2 год тому"},
			{text: "25 грудня в п'ятницю", want: "2026-12-25"},
		},
		"ru": {
			{text: "что было 3.05?", want: "2026-05-03"},
			{text: "3 мая прошлого года", want: "2025-05-03"},
			{text: "в ноябре прошлого года", want: "2025-11-01..2025-11-30"},
			{text: "в прошлом декабре", want: "2025-12-01..2025-12-31"},
			{text: "в следующем году в мае"},
			{text: "на прошлой неделе", want: lastWeek},
			{text: "в прошлом месяце", want: lastMonth},
			{text: "в прошлом году", want: lastYear},
			{text: "год назад", want: "2025-12-01..2025-12-31@12-29"},
			{text: "пару дней назад", want: "2026-12-27@12-27"},
			{text: "несколько недель назад", want: "2026-12-07..2026-12-13@12-08"},
			{text: "2 недели назад", want: twoWeeks},
			{text: "в пятницу", want: fri},
			{text: "а в среду что было?", want: "2026-12-23@12-23"},
			{text: "в среде разработки"},
			{text: "по пятницам"},
			{text: "в следующую пятницу"},
			{text: "20 числа", want: "2026-12-20"},
			{text: "что было 25-го", want: "2026-12-25"},
			{text: "24 и 25 декабря", want: "2026-12-24 2026-12-25"},
			{text: "25.12 злотых"},
			{text: "на 3-го человека"},
		},
		"es": {
			{text: "qué pasó el 3.05", want: "2026-05-03"},
			{text: "en abril del año pasado", want: "2025-04-01..2025-04-30"},
			{text: "en diciembre pasado", want: "2025-12-01..2025-12-31"},
			{text: "el 3 de mayo del año que viene"},
			{text: "la semana pasada", want: lastWeek},
			{text: "el mes pasado", want: lastMonth},
			{text: "el ano pasado", want: lastYear},
			{text: "hace un año", want: "2025-12-01..2025-12-31@12-29"},
			{text: "hace un par de semanas", want: twoWeeks},
			{text: "hace unos días", want: "2026-12-26@12-26"},
			{text: "el viernes", want: fri},
			{text: "el sabado pasado", want: "2026-12-26@12-26"},
			{text: "el próximo viernes"},
			{text: "los viernes jugamos"},
			{text: "el viernes vamos a salir"},
			{text: "santo domingo es bonito"},
			{text: "qué pasó el día 20?", want: "2026-12-20"},
			{text: "24 y 25 de diciembre", want: "2026-12-24 2026-12-25"},
		},
		"fr": {
			{text: "le 3.05", want: "2026-05-03"},
			{text: "le 3 mai de l'année dernière", want: "2025-05-03"},
			{text: "en décembre l’an dernier", want: "2025-12-01..2025-12-31"},
			{text: "en mai l'année prochaine"},
			{text: "la semaine dernière", want: lastWeek},
			{text: "le mois dernier", want: lastMonth},
			{text: "l'annee derniere", want: lastYear},
			{text: "il y a un an", want: "2025-12-01..2025-12-31@12-29"},
			{text: "il y a quelques jours", want: "2026-12-26@12-26"},
			{text: "vendredi dernier", want: fri},
			{text: "c'était vendredi", want: fri},
			{text: "vendredi prochain"},
			{text: "le vendredi on joue"},
			{text: "samedi on va sortir"},
			{text: "c'était quoi le 20 ?", want: "2026-12-20"},
			{text: "24 et 25 décembre", want: "2026-12-24 2026-12-25"},
			{text: "j'en veux sept ou mars"},
		},
		"hi": {
			{text: "3.05 को क्या हुआ?", want: "2026-05-03"},
			{text: "पिछले साल दिसंबर में", want: "2025-12-01..2025-12-31"},
			{text: "पिछले दिसंबर में", want: "2025-12-01..2025-12-31"},
			{text: "अगले साल मई में"},
			{text: "पिछले हफ्ते", want: lastWeek},
			{text: "पिछले महीने", want: lastMonth},
			{text: "पिछले साल", want: lastYear},
			{text: "एक साल पहले", want: "2025-12-01..2025-12-31@12-29"},
			{text: "कुछ दिन पहले", want: "2026-12-26@12-26"},
			{text: "दो हफ़्ते पहले", want: twoWeeks},
			{text: "शुक्रवार को क्या हुआ", want: fri},
			{text: "रविवार को", want: "2026-12-27@12-27"},
			{text: "अगले शुक्रवार"},
			{text: "हर शुक्रवार"},
			{text: "शुक्रवार को मिलेंगे"},
			{text: "20 तारीख को क्या हुआ", want: "2026-12-20"},
			{text: "24 और 25 दिसंबर", want: "2026-12-24 2026-12-25"},
		},
		"id": {
			{text: "pada 3.05", want: "2026-05-03"},
			{text: "bulan desember tahun lalu", want: "2025-12-01..2025-12-31"},
			{text: "desember lalu", want: "2025-12-01..2025-12-31"},
			{text: "3 mei tahun depan"},
			{text: "minggu lalu", want: lastWeek},
			{text: "bulan kemarin", want: lastMonth},
			{text: "tahun lalu", want: lastYear},
			{text: "setahun yang lalu", want: "2025-12-01..2025-12-31@12-29"},
			{text: "beberapa hari lalu", want: "2026-12-26@12-26"},
			{text: "2 minggu lalu", want: twoWeeks},
			{text: "hari jumat", want: fri},
			{text: "hari minggu kemarin", want: "2026-12-27@12-27"},
			{text: "jum'at kemarin", want: fri},
			{text: "jumat depan"},
			{text: "setiap jumat"},
			{text: "sabtu kita akan pergi"},
			{text: "tanggal 20 ada apa?", want: "2026-12-20"},
			{text: "dia 20 tahun"},
			{text: "sen 5 aja"},
		},
		"pt": {
			{text: "em 3.05", want: "2026-05-03"},
			{text: "em abril do ano passado", want: "2025-04-01..2025-04-30"},
			{text: "em dezembro passado", want: "2025-12-01..2025-12-31"},
			{text: "3 de maio do ano que vem"},
			{text: "semana passada", want: lastWeek},
			{text: "mês passado", want: lastMonth},
			{text: "ano passado", want: lastYear},
			{text: "há um ano", want: "2025-12-01..2025-12-31@12-29"},
			{text: "uns dias atrás", want: "2026-12-26@12-26"},
			{text: "sexta-feira", want: fri},
			{text: "na sexta?", want: fri},
			{text: "sábado passado", want: "2026-12-26@12-26"},
			{text: "na segunda vez"},
			{text: "a segunda parte"},
			{text: "sexta que vem"},
			{text: "toda sexta-feira"},
			{text: "o que rolou no dia 20?", want: "2026-12-20"},
			{text: "24 e 25 de dezembro", want: "2026-12-24 2026-12-25"},
			{text: "dom quixote"},
		},
	}
	for lang, list := range cases {
		if len(list) < 12 {
			t.Errorf("%s: %d phrases", lang, len(list))
		}
		for _, tc := range list {
			at := tc.today
			if at.IsZero() {
				at = tue
			}
			if got := show(Find(tc.text, at)); got != tc.want {
				t.Errorf("%s %s: Find(%q) = %q, want %q", lang, at.Format("2006-01-02"), tc.text, got, tc.want)
			}
		}
	}
}

func BenchmarkFind(b *testing.B) {
	today := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	text := string([]rune(strings.Repeat("минулого тижня в п'ятницю ми були на 3.05, потім last week on the 20th and 24-25 грудня. ", 30))[:1500])
	b.ResetTimer()
	for b.Loop() {
		Find(text, today)
	}
}
