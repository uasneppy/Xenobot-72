//go:build testtools

package modules

import (
	"fmt"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
)

func TestLorebookMatch(t *testing.T) {
	base := func(id int64, title string, keys []string, content string) lorebook.Entry {
		return lorebook.Entry{
			ID:          id,
			Title:       title,
			Keys:        keys,
			Logic:       lorebook.LogicAny,
			ChancePct:   100,
			Content:     content,
			Enabled:     true,
			UpdatedUnix: 1000,
		}
	}
	titles := func(list []lorebook.Entry) []string {
		out := make([]string, len(list))
		for i, e := range list {
			out[i] = e.Title
		}
		return out
	}

	t.Run("primary", func(t *testing.T) {
		e := base(1, "Bunker", []string{"bunker", "voice room"}, "On Discord.")
		if _, hits, _ := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "hello everyone"}, lorebookTiming{}, nil); len(hits) != 0 {
			t.Fatalf("unexpected hit without key: %+v", titles(hits))
		}
		_, hits, _ := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "see you in the voice room"}, lorebookTiming{}, nil)
		if len(hits) != 1 || hits[0].Title != "Bunker" {
			t.Fatalf("hits = %v, want [Bunker]", titles(hits))
		}
	})

	t.Run("secondary any", func(t *testing.T) {
		e := base(1, "Bunker", []string{"bunker"}, "On Discord.")
		e.SecondaryKeys = []string{"discord", "mumble"}
		e.Logic = lorebook.LogicAny

		if _, hits, _ := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "meet at bunker"}, lorebookTiming{}, nil); len(hits) != 0 {
			t.Fatalf("matched without secondary: %v", titles(hits))
		}
		if _, hits, _ := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "meet at bunker on mumble"}, lorebookTiming{}, nil); len(hits) != 1 {
			t.Fatalf("missed with matching secondary: %v", titles(hits))
		}
	})

	t.Run("secondary all", func(t *testing.T) {
		e := base(1, "Deploy", []string{"deploy"}, "Use checklist.")
		e.SecondaryKeys = []string{"prod", "friday"}
		e.Logic = lorebook.LogicAll

		if _, hits, _ := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "deploy to prod"}, lorebookTiming{}, nil); len(hits) != 0 {
			t.Fatalf("matched with partial secondaries: %v", titles(hits))
		}
		if _, hits, _ := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "deploy to prod", Quote: "on friday"}, lorebookTiming{}, nil); len(hits) != 1 {
			t.Fatalf("missed when all secondaries present across scan: %v", titles(hits))
		}
	})

	t.Run("secondary not-any", func(t *testing.T) {
		e := base(1, "Finale", []string{"ending"}, "Notes.")
		e.SecondaryKeys = []string{"spoiler", "leak"}
		e.Logic = lorebook.LogicNotAny

		if _, hits, _ := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "great ending", Quote: "watch out for spoiler"}, lorebookTiming{}, nil); len(hits) != 0 {
			t.Fatalf("matched despite forbidden secondary key: %v", titles(hits))
		}
		if _, hits, _ := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "great ending"}, lorebookTiming{}, nil); len(hits) != 1 {
			t.Fatalf("missed clean not-any match: %v", titles(hits))
		}
	})

	t.Run("whole words", func(t *testing.T) {
		e := base(1, "Bunker", []string{"bunker"}, "Secret room.")
		if _, hits, _ := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "bunkers2 abunker"}, lorebookTiming{}, nil); len(hits) != 0 {
			t.Fatalf("subword matched: %v", titles(hits))
		}
		if _, hits, _ := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "inside bunker!"}, lorebookTiming{}, nil); len(hits) != 1 {
			t.Fatalf("whole word missed: %v", titles(hits))
		}
	})

	t.Run("cyrillic", func(t *testing.T) {
		e := base(1, "Бункер", []string{"бункер"}, "Кімната.")
		if _, hits, _ := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "бункерний комплекс"}, lorebookTiming{}, nil); len(hits) != 0 {
			t.Fatalf("Cyrillic prefix matched longer word: %v", titles(hits))
		}
		if _, hits, _ := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "Бункер, будь ласка"}, lorebookTiming{}, nil); len(hits) != 1 {
			t.Fatalf("Cyrillic whole word missed: %v", titles(hits))
		}
	})

	t.Run("case", func(t *testing.T) {
		e := base(1, "Cat", []string{"cat"}, "Meow.")
		if _, hits, _ := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "THE CAT"}, lorebookTiming{}, nil); len(hits) != 1 {
			t.Fatalf("case-insensitive match missed: %v", titles(hits))
		}
	})

	t.Run("disabled", func(t *testing.T) {
		alwaysOff := base(1, "AlwaysOff", nil, "always")
		alwaysOff.Always = true
		alwaysOff.Enabled = false

		keyOff := base(2, "KeyOff", []string{"bunker"}, "key")
		keyOff.Enabled = false

		stickyOff := base(3, "StickyOff", []string{"room"}, "sticky")
		stickyOff.Sticky = 3
		stickyOff.Enabled = false

		always, hits, next := lorebookMatch(
			[]lorebook.Entry{alwaysOff, keyOff, stickyOff},
			lorebookScan{Message: "bunker"},
			lorebookTiming{Counter: 2, Until: map[int64]int64{3: 5}},
			nil,
		)
		if len(always) != 0 || len(hits) != 0 {
			t.Fatalf("disabled entries matched: always=%v hits=%v", titles(always), titles(hits))
		}
		if len(next.Until) != 0 {
			t.Fatalf("disabled entry kept in Until: %+v", next.Until)
		}
	})

	t.Run("chance", func(t *testing.T) {
		e := base(1, "Rare", []string{"coin"}, "Heads!")
		e.ChancePct = 30
		e.Cooldown = 4

		_, missHits, missTiming := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "coin"}, lorebookTiming{Counter: 1}, func(int) bool { return false })
		if len(missHits) != 0 || len(missTiming.Cool) != 0 {
			t.Fatalf("miss created hits=%v cool=%v", titles(missHits), missTiming.Cool)
		}

		_, okHits, okTiming := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "coin"}, lorebookTiming{Counter: 2}, func(pct int) bool { return pct == 30 })
		if len(okHits) != 1 || okTiming.Cool[1] != 6 {
			t.Fatalf("hit = %v timing = %+v", titles(okHits), okTiming)
		}
	})

	t.Run("sticky", func(t *testing.T) {
		e := base(1, "Sticky", []string{"bunker"}, "Voice chat.")
		e.Sticky = 3
		e.ChancePct = 10

		_, hits, timing := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "bunker"}, lorebookTiming{Counter: 1}, func(int) bool { return true })
		if len(hits) != 1 || timing.Until[1] != 4 {
			t.Fatalf("match step = %v, until=%+v", titles(hits), timing.Until)
		}

		for _, c := range []int64{2, 3, 4} {
			timing.Counter = c
			_, hits, timing = lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "unrelated"}, timing, func(int) bool { return false })
			if len(hits) != 1 {
				t.Fatalf("counter %d should stay sticky without key or roll pass", c)
			}
		}

		timing.Counter = 5
		_, hits, _ = lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "unrelated"}, timing, func(int) bool { return false })
		if len(hits) != 0 {
			t.Fatalf("counter 5 should leave sticky window, got %v", titles(hits))
		}
	})

	t.Run("cooldown", func(t *testing.T) {
		e := base(1, "Combo", []string{"bunker"}, "Voice chat.")
		e.Sticky = 1
		e.Cooldown = 2

		_, hits, timing := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "bunker"}, lorebookTiming{Counter: 1}, nil)
		if len(hits) != 1 || timing.Until[1] != 2 || timing.Cool[1] != 4 {
			t.Fatalf("turn 1 timing = %+v", timing)
		}

		// Step 2: sticky active even without key.
		timing.Counter = 2
		_, hits, timing = lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "idle"}, timing, nil)
		if len(hits) != 1 {
			t.Fatalf("counter 2 should remain sticky")
		}

		// Steps 3 and 4: blocked by cooldown even with key.
		for _, c := range []int64{3, 4} {
			timing.Counter = c
			_, hits, timing = lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "bunker"}, timing, nil)
			if len(hits) != 0 {
				t.Fatalf("counter %d should be in cooldown", c)
			}
		}

		// Step 5: cooldown elapsed.
		timing.Counter = 5
		_, hits, _ = lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "bunker"}, timing, nil)
		if len(hits) != 1 {
			t.Fatalf("counter 5 cooldown should have expired")
		}
	})

	t.Run("delay and delay resets on edit", func(t *testing.T) {
		e := base(1, "Delayed", []string{"bunker"}, "Later.")
		e.Delay = 2
		e.UpdatedUnix = 100

		// Counter 1 sets base "100:1"; 1-1 < 2 -> blocked.
		_, hits, timing := lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "bunker"}, lorebookTiming{Counter: 1}, nil)
		if len(hits) != 0 || timing.Base[1] != "100:1" {
			t.Fatalf("counter 1 hits=%v base=%+v", titles(hits), timing.Base)
		}

		// Counter 2: 2-1 = 1 < 2 -> blocked.
		timing.Counter = 2
		_, hits, timing = lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "bunker"}, timing, nil)
		if len(hits) != 0 {
			t.Fatalf("counter 2 should wait for delay: %v", titles(hits))
		}

		// Counter 3: 3-1 = 2 >= 2 -> fires.
		timing.Counter = 3
		_, hits, timing = lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "bunker"}, timing, nil)
		if len(hits) != 1 {
			t.Fatalf("counter 3 should satisfy delay")
		}

		// Editing the entry changes UpdatedUnix, resetting base at counter 4.
		e.UpdatedUnix = 200
		timing.Counter = 4
		_, hits, timing = lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "bunker"}, timing, nil)
		if len(hits) != 0 || timing.Base[1] != "200:4" {
			t.Fatalf("edited entry did not reset delay base: hits=%v base=%+v", titles(hits), timing.Base)
		}

		timing.Counter = 6
		_, hits, _ = lorebookMatch([]lorebook.Entry{e}, lorebookScan{Message: "bunker"}, timing, nil)
		if len(hits) != 1 {
			t.Fatalf("counter 6 after edit delay should fire")
		}
	})

	t.Run("budget order", func(t *testing.T) {
		entries := []lorebook.Entry{
			base(1, "OneA", []string{"alpha", "never1"}, "1a"),
			base(2, "TwoA", []string{"alpha", "beta", "never2"}, "2a"),
			base(3, "Three", []string{"alpha", "beta", "gamma"}, "3"),
			base(4, "OneB", []string{"alpha"}, "1b"),
			base(5, "TwoB", []string{"beta", "gamma"}, "2b"),
			base(6, "OneC", []string{"gamma"}, "1c"),
			base(7, "OneD", []string{"alpha"}, "1d"),
		}
		_, hits, _ := lorebookMatch(entries, lorebookScan{Message: "alpha beta gamma"}, lorebookTiming{}, nil)
		got := titles(hits)
		want := []string{"Three", "TwoA", "TwoB", "OneA", "OneB"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("budget order = %v, want %v", got, want)
		}
	})

	t.Run("rune budget", func(t *testing.T) {
		entries := []lorebook.Entry{
			base(1, "E1", []string{"k"}, strings.Repeat("a", 900)),
			base(2, "E2", []string{"k"}, strings.Repeat("b", 900)),
			base(3, "TooBig", []string{"k"}, strings.Repeat("c", 800)),
			base(4, "Small", []string{"k"}, strings.Repeat("d", 600)),
		}
		_, hits, _ := lorebookMatch(entries, lorebookScan{Message: "k"}, lorebookTiming{}, nil)
		got := titles(hits)
		want := []string{"E1", "E2", "Small"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("rune budget = %v, want %v", got, want)
		}
	})

	t.Run("always first", func(t *testing.T) {
		a1 := base(1, "A1", nil, "always 1")
		a1.Always = true
		a2 := base(2, "A2", nil, "always 2")
		a2.Always = true
		h1 := base(3, "H1", []string{"alpha", "beta"}, "hit 1")
		h2 := base(4, "H2", []string{"alpha"}, "hit 2")
		h3 := base(5, "H3", []string{"alpha"}, "hit 3")
		h4 := base(6, "H4", []string{"alpha"}, "hit 4")

		always, hits, _ := lorebookMatch([]lorebook.Entry{h4, a1, h1, h2, a2, h3}, lorebookScan{Message: "alpha beta"}, lorebookTiming{}, nil)
		if got := strings.Join(titles(always), ","); got != "A1,A2" {
			t.Fatalf("always = %s, want A1,A2", got)
		}
		if got := strings.Join(titles(hits), ","); got != "H1,H4,H2" {
			t.Fatalf("hits = %s, want H1,H4,H2", got)
		}
	})

	t.Run("no recursion", func(t *testing.T) {
		first := base(1, "First", []string{"bunker"}, "Actually refers to cellar.")
		second := base(2, "Second", []string{"cellar"}, "Underground room.")
		_, hits, _ := lorebookMatch([]lorebook.Entry{first, second}, lorebookScan{Message: "meet at bunker"}, lorebookTiming{}, nil)
		if got := titles(hits); len(got) != 1 || got[0] != "First" {
			t.Fatalf("recursion occurred: %v", got)
		}
	})

	t.Run("quote and turns scanned, older turns not", func(t *testing.T) {
		entries := []lorebook.Entry{
			base(1, "Ancient", []string{"ancient"}, "Too old"),
			base(2, "Recent1", []string{"recent1"}, "Turn -2"),
			base(3, "Recent2", []string{"recent2"}, "Turn -1"),
			base(4, "Quoted", []string{"quoted"}, "Quote"),
			base(5, "Current", []string{"current"}, "Message"),
		}
		_, hits, _ := lorebookMatch(entries, lorebookScan{
			Message: "current",
			Quote:   "quoted",
			Turns:   []string{"ancient", "recent1", "recent2"},
		}, lorebookTiming{}, nil)
		got := titles(hits)
		want := []string{"Recent1", "Recent2", "Quoted", "Current"}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("scanned = %v, want %v", got, want)
		}
	})
}

func TestLorebookMatchIgnoresDelayWhenTimingIsUnavailable(t *testing.T) {
	entries := []lorebook.Entry{{ID: 1, Title: "Delayed", Keys: []string{"bunker"}, Content: "the voice room", ChancePct: 100, Delay: 5, Enabled: true}}
	scan := lorebookScan{Message: "meet in the bunker"}
	_, hits, _ := lorebookMatch(entries, scan, lorebookTiming{}, nil)
	if len(hits) != 0 {
		t.Fatalf("with timing loaded and the delay unmet, hits = %d, want 0", len(hits))
	}
	_, hits, _ = lorebookMatch(entries, scan, lorebookTiming{Unavailable: true}, nil)
	if len(hits) != 1 {
		t.Fatalf("with timing unavailable, hits = %d, want the plain keyword match", len(hits))
	}
}
