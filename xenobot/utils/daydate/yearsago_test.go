//go:build testtools

package daydate

import (
	"testing"
	"time"
)

// "A year ago in summer" and "in May two years ago" name that season or month of that year, one range, and
// "this summer" is read with its other endings.
func TestSeasonAndMonthYearsAgo(t *testing.T) {
	today := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	const (
		lastSummer = "2025-06-01..2025-08-31"
		autumn2024 = "2024-09-01..2024-11-30"
		may2024    = "2024-05-01..2024-05-31"
		summer     = "2026-06-01..2026-08-31"
		spring     = "2026-03-01..2026-05-31"
		autumn     = "2026-09-01..2026-11-30"
		winter     = "2025-12-01..2026-02-28"
	)
	for text, want := range map[string]string{
		"рік тому влітку ми їздили": lastSummer, "влітку рік тому": lastSummer, "два роки тому восени": autumn2024,
		"у травні два роки тому": may2024, "2 роки тому в травні": may2024,
		"год назад летом": lastSummer, "два года назад в мае": may2024,
		"a year ago in summer": lastSummer, "in summer a year ago": lastSummer, "in May two years ago": may2024,
		"two years ago in May":  may2024,
		"hace un año en verano": lastSummer, "en mayo hace dos años": may2024,
		"il y a un an en été": lastSummer, "en mai il y a deux ans": may2024,
		"há um ano no verão": lastSummer, "em maio há dois anos": may2024,
		"setahun yang lalu di musim panas": lastSummer, "di bulan mei dua tahun lalu": may2024,
		"एक साल पहले गर्मियों में": lastSummer, "दो साल पहले मई में": may2024,
		"цього літа": summer, "цієї весни": spring, "цієї осені": autumn, "цієї зими": "2026-12-01..2026-12-29",
		"этого лета": summer, "этим летом": summer, "этой зимой": "2026-12-01..2026-12-29",
		"este verano": summer, "esta primavera": spring, "cet été": summer, "cet hiver": "2026-12-01..2026-12-29",
		"neste verão": summer, "musim panas ini": summer, "इस साल गर्मियों में": summer, "this summer": summer,
		"a year ago in winter": winter,
	} {
		if got := show(Find(text, today)); got != want {
			t.Errorf("Find(%q) = %q, want %q", text, got, want)
		}
	}
}
