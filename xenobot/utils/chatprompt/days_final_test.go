//go:build testtools

package chatprompt

import (
	"strings"
	"testing"
	"time"
)

// The writer is told the rule the code applies to a new plan: two members' lines.
func TestDayPlanRuleNamesTwoPeople(t *testing.T) {
	for _, static := range []string{DayNotesStatic(true), DayCloseStatic(true)} {
		for _, want := range []string{"at least two different people", "one person only is thrown away", `"lines":[41,43]`} {
			if !strings.Contains(static, want) {
				t.Errorf("the plan rules lack %q", want)
			}
		}
	}
}

func TestRitualPointSaysWhenItWasNoted(t *testing.T) {
	plain := RitualUser(RitualMorning)
	noted := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	got := RitualUserWithDay(plain, "", "Board game night moved to Sunday at 18:00", noted, nil)
	for _, want := range []string{"noted on Friday, 25 December 2026", "later day than today", "do not ask how it went"} {
		if !strings.Contains(got, want) {
			t.Errorf("the morning request lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "it happened on an earlier day") {
		t.Errorf("a plan is still said to have happened:\n%s", got)
	}
	if same := RitualUserWithDay(plain, "", "", noted, nil); same != plain {
		t.Errorf("without a point the request changed:\n%s", same)
	}
}

func TestDaysHeaderLeavesTheRestOfTheRequest(t *testing.T) {
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	got := DaysSection(DaysView{Now: day.AddDate(0, 0, 3).Add(12 * time.Hour), Unwritten: []time.Time{day}})
	for _, want := range []string{
		"unless something else in this request tells it",
		"answer from what this request shows and say you cannot say more yet; never mention writing",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the days block lacks %q:\n%s", want, got)
		}
	}
	missing := DaysSection(DaysView{Now: day.Add(12 * time.Hour), Missing: []time.Time{day.AddDate(0, 0, -1)}})
	if strings.Contains(missing, "never mention writing") {
		t.Errorf("the instruction for unwritten days stands with none:\n%s", missing)
	}
}
