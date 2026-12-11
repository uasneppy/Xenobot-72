package modules

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
)

const (
	lorebookMaxActive       = 5
	lorebookMaxContentRunes = 2500
	lorebookScanMaxTurns    = 2
)

// lorebookScan holds the per-turn strings scanned by lorebookMatch: the current message,
// the quoted message (if any), and at most the last 2 transcript turns (P49-04).
type lorebookScan struct {
	Message string
	Quote   string
	Turns   []string
}

// lorebookTiming holds per-thread timing state for timed lorebook entries across turns.
// Counter is the topic message counter; Until/Cool store counter deadlines; Base stores
// "<updatedUnix>:<counter>" for Delay tracking.
type lorebookTiming struct {
	Counter int64
	Until   map[int64]int64
	Cool    map[int64]int64
	Base    map[int64]string
	// Unavailable is true when the timing state could not be loaded (no Redis, or a read error): there are no
	// timed effects then, so a delay is ignored and plain matching still works.
	Unavailable bool
}

type lorebookCandidate struct {
	entry       lorebook.Entry
	runes       int
	matchedKeys int
	sticky      bool
}

// lorebookMatch selects up to 5 entries and 2,500 content runes from entries without recursion.
// Always entries bypass matching, chance, and timing and consume budget first in list order;
// remaining budget goes to hits ordered by matched key count descending, then list order.
func lorebookMatch(entries []lorebook.Entry, scan lorebookScan, t lorebookTiming, roll func(pct int) bool) (always, hits []lorebook.Entry, next lorebookTiming) {
	next = lorebookTiming{
		Counter: t.Counter,
		Until:   map[int64]int64{},
		Cool:    map[int64]int64{},
		Base:    map[int64]string{},
	}
	if len(entries) == 0 {
		return nil, nil, next
	}
	if roll == nil {
		roll = func(pct int) bool {
			return pct >= 100 || chatReactRoll(pct)
		}
	}

	lorebookCarryTimers(entries, t, &next)
	delayMet := lorebookDelayBases(entries, t, &next)

	budget := lorebookBudget{}
	always, candidates := lorebookCollect(entries, lorebookScanTexts(scan), t, delayMet, roll, &budget)
	if budget.entries >= lorebookMaxActive {
		return always, nil, next
	}
	hits = lorebookSelect(candidates, t, &budget, &next)
	return always, hits, next
}

// lorebookBudget tracks how many entries and content runes the always and hit entries have used.
type lorebookBudget struct {
	entries int
	runes   int
}

// lorebookCarryTimers keeps the sticky and cooldown deadlines of enabled timed entries that have not run out.
func lorebookCarryTimers(entries []lorebook.Entry, t lorebookTiming, next *lorebookTiming) {
	enabledTimed := make(map[int64]bool, len(entries))
	for _, e := range entries {
		if e.Enabled && !e.Always {
			enabledTimed[e.ID] = true
		}
	}
	for id, until := range t.Until {
		if enabledTimed[id] && until >= t.Counter {
			next.Until[id] = until
		}
	}
	for id, cool := range t.Cool {
		if enabledTimed[id] && cool >= t.Counter {
			next.Cool[id] = cool
		}
	}
}

// lorebookDelayBases updates the delay base of every enabled non-always entry with a delay and reports
// which of them have waited long enough.
func lorebookDelayBases(entries []lorebook.Entry, t lorebookTiming, next *lorebookTiming) map[int64]bool {
	delayMet := make(map[int64]bool, len(entries))
	for _, e := range entries {
		if !e.Enabled || e.Always || e.Delay <= 0 {
			continue
		}
		if t.Unavailable {
			delayMet[e.ID] = true
			continue
		}
		raw := ""
		if t.Base != nil {
			raw = t.Base[e.ID]
		}
		updated, baseCounter, ok := parseLorebookBase(raw)
		if !ok || updated != e.UpdatedUnix {
			baseCounter = t.Counter
			next.Base[e.ID] = fmt.Sprintf("%d:%d", e.UpdatedUnix, baseCounter)
		} else {
			next.Base[e.ID] = raw
		}
		delayMet[e.ID] = t.Counter-baseCounter >= int64(e.Delay)
	}
	return delayMet
}

// lorebookCollect takes the always entries (spending the budget in list order) and gathers the entries that
// can fire as candidates: sticky ones, and ones whose keys, logic, timing and chance all pass.
func lorebookCollect(entries []lorebook.Entry, scanTexts []string, t lorebookTiming, delayMet map[int64]bool, roll func(int) bool, budget *lorebookBudget) (always []lorebook.Entry, candidates []lorebookCandidate) {
	for _, e := range entries {
		if !e.Enabled || strings.TrimSpace(e.Content) == "" {
			continue
		}
		runes := utf8.RuneCountInString(e.Content)
		if runes <= 0 {
			continue
		}
		if e.Always {
			if budget.entries < lorebookMaxActive && budget.runes+runes <= lorebookMaxContentRunes {
				always = append(always, e)
				budget.entries++
				budget.runes += runes
			}
			continue
		}
		matchedKeys := lorebookMatchedKeyCount(e.Keys, scanTexts)
		if until, ok := t.Until[e.ID]; ok && until >= t.Counter {
			candidates = append(candidates, lorebookCandidate{entry: e, runes: runes, matchedKeys: matchedKeys, sticky: true})
			continue
		}
		if !lorebookCanFire(e, matchedKeys, scanTexts, t, delayMet, roll) {
			continue
		}
		candidates = append(candidates, lorebookCandidate{entry: e, runes: runes, matchedKeys: matchedKeys})
	}
	return always, candidates
}

// lorebookCanFire is the non-sticky gate: cooldown, delay, keys, secondary keys and chance.
func lorebookCanFire(e lorebook.Entry, matchedKeys int, scanTexts []string, t lorebookTiming, delayMet map[int64]bool, roll func(int) bool) bool {
	if cool, ok := t.Cool[e.ID]; ok && cool >= t.Counter {
		return false
	}
	if e.Delay > 0 && !delayMet[e.ID] {
		return false
	}
	if matchedKeys == 0 || !lorebookSecondaryMatches(e.SecondaryKeys, e.Logic, scanTexts) {
		return false
	}
	return e.ChancePct > 0 && (e.ChancePct >= 100 || roll(e.ChancePct))
}

// lorebookSelect fills what is left of the budget with the candidates, most matched keys first, and starts the
// sticky and cooldown timers of a newly fired entry.
func lorebookSelect(candidates []lorebookCandidate, t lorebookTiming, budget *lorebookBudget, next *lorebookTiming) (hits []lorebook.Entry) {
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].matchedKeys > candidates[j].matchedKeys
	})
	for _, c := range candidates {
		if budget.entries >= lorebookMaxActive {
			break
		}
		if budget.runes+c.runes > lorebookMaxContentRunes {
			continue
		}
		hits = append(hits, c.entry)
		budget.entries++
		budget.runes += c.runes
		if !c.sticky && (c.entry.Sticky > 0 || c.entry.Cooldown > 0) {
			until := t.Counter + int64(c.entry.Sticky)
			if c.entry.Sticky > 0 {
				next.Until[c.entry.ID] = until
			}
			if c.entry.Cooldown > 0 {
				next.Cool[c.entry.ID] = until + int64(c.entry.Cooldown)
			}
		}
	}
	return hits
}

func parseLorebookBase(raw string) (updatedUnix, counter int64, ok bool) {
	if raw == "" {
		return 0, 0, false
	}
	left, right, found := strings.Cut(raw, ":")
	if !found {
		return 0, 0, false
	}
	u, err := strconv.ParseInt(left, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	c, err := strconv.ParseInt(right, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return u, c, true
}

func lorebookScanTexts(scan lorebookScan) []string {
	turns := scan.Turns
	if len(turns) > lorebookScanMaxTurns {
		turns = turns[len(turns)-lorebookScanMaxTurns:]
	}
	texts := make([]string, 0, 2+len(turns))
	for _, turn := range turns {
		if strings.TrimSpace(turn) != "" {
			texts = append(texts, turn)
		}
	}
	if strings.TrimSpace(scan.Quote) != "" {
		texts = append(texts, scan.Quote)
	}
	if strings.TrimSpace(scan.Message) != "" {
		texts = append(texts, scan.Message)
	}
	return texts
}

func lorebookMatchedKeyCount(keys, texts []string) int {
	if len(keys) == 0 || len(texts) == 0 {
		return 0
	}
	matched := 0
	for _, k := range keys {
		if k == "" {
			continue
		}
		for _, text := range texts {
			if matchStaticReactionKeyword(text, k, true) {
				matched++
				break
			}
		}
	}
	return matched
}

func lorebookSecondaryMatches(keys []string, logic int, texts []string) bool {
	if len(keys) == 0 {
		return true
	}
	hasAny := func(k string) bool {
		if k == "" {
			return false
		}
		for _, t := range texts {
			if matchStaticReactionKeyword(t, k, true) {
				return true
			}
		}
		return false
	}

	switch logic {
	case lorebook.LogicAll:
		for _, k := range keys {
			if !hasAny(k) {
				return false
			}
		}
		return true
	case lorebook.LogicNotAny:
		for _, k := range keys {
			if hasAny(k) {
				return false
			}
		}
		return true
	default: // lorebook.LogicAny
		for _, k := range keys {
			if hasAny(k) {
				return true
			}
		}
		return false
	}
}
