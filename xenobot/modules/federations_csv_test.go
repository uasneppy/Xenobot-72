package modules

import (
	"encoding/csv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestFedBanCSVKeepsFormulasAsText(t *testing.T) {
	reasons := []string{"=1+1", "+cmd", "-2", "@sum", "\tx", "\rx", "  =x", "'=quoted", "plain = text", "'just quoted", ""}
	bans := make([]models.FederationBan, len(reasons))
	for i, reason := range reasons {
		bans[i] = models.FederationBan{UserID: int64(100 + i), Reason: reason, BannedBy: 7}
	}
	for _, mini := range []bool{false, true} {
		data, err := formatFedBanCSV(bans, mini)
		require.NoError(t, err)
		rows, err := csv.NewReader(strings.NewReader(string(data))).ReadAll()
		require.NoError(t, err)
		for i, row := range rows[1:] {
			cell := strings.TrimLeft(row[1], " ")
			if cell != "" {
				require.NotContains(t, "=+-@\t\r", cell[:1], "row %d %q is a formula", i, row[1])
			}
		}
		parsed, err := parseFedBanCSV(data)
		require.NoError(t, err)
		require.Len(t, parsed, len(reasons))
		for i, ban := range parsed {
			// The parser trims a reason, as storing one does.
			require.Equal(t, strings.TrimSpace(reasons[i]), ban.Reason, "row %d", i)
		}
	}
}
