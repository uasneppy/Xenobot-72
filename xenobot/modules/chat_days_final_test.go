//go:build testtools

package modules

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// The Message log and Daily memory switched on in one evening: what the log holds of that day is written at
// 04:00. Only a log that was trimmed may have lost the day's beginning for good.
func TestDayFirstEvening(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines int
		hour  int
		ring  int
		want  bool
	}{
		{name: "switched on in the evening", lines: 30, hour: 19, want: true},
		{name: "too few lines of the day", lines: chatDaysQuiet - 1, hour: 19},
		{name: "a full log that starts at noon", lines: 30, hour: 12, ring: 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newChatDaysEnv(t)
			if tc.ring != 0 {
				chatSwap(t, &chatLogMax, tc.ring)
			}
			env.chatter(tc.lines, uniqueLinkOwnerID(), env.at(1, tc.hour))
			env.run(chatDaysClose, env.date(1))
			var want []string
			calls := 0
			if tc.want {
				want, calls = []string{"day " + env.date(1)}, 1
			}
			if got := env.kinds(); !slices.Equal(got, want) || len(env.provider.calls()) != calls {
				t.Fatalf("stored %v after %d calls, want %v", got, len(env.provider.calls()), want)
			}
		})
	}
}

// The writer is told the number of members the code asks of a new plan.
func TestPlanRuleMatchesTheCode(t *testing.T) {
	words := map[int]string{2: "two"}
	want := "at least " + words[dayPlanSources] + " different people"
	if static := chatprompt.DayCloseStatic(true); !strings.Contains(static, want) {
		t.Errorf("the prompt does not ask for %s members (%q)", strconv.Itoa(dayPlanSources), want)
	}
}
