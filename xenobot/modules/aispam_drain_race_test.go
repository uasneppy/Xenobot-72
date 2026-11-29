//go:build testtools

package modules

import (
	"sync"
	"testing"
)

// TestAISpamDrainToleratesLateStarts holds LKR-06: a check counted while the shutdown
// drain is waiting from zero must neither race nor panic. The pool's counter is the
// raidPostTracker, which allows a start concurrent with the wait (a sync.WaitGroup forbids
// an Add from zero concurrent with Wait); run under -race, this test flags a regression.
func TestAISpamDrainToleratesLateStarts(t *testing.T) {
	restoreAISpamPool(t)

	var starters sync.WaitGroup
	for range 8 {
		starters.Add(1)
		go func() {
			defer starters.Done()
			for range 200 {
				aispamInFlight.start()
				aispamInFlight.finish()
			}
		}()
	}
	for range 20 {
		DrainAISpamChecks()
	}
	starters.Wait()

	select {
	case <-aispamInFlight.idleChan():
	default:
		t.Fatal("the counter is not idle after every start finished")
	}
}
