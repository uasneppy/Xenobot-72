package modules

import (
	"math"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestFloodCounterNeverSizesMemoryByStoredLimit holds review B1 at the point of use: a flood limit
// stored before the backup import clamped it can be any number, and the counter must not allocate
// by it. The first message of a member used to ask for limit+5 message IDs (terabytes for a limit
// near 10^12, which ends the process for every group).
func TestFloodCounterNeverSizesMemoryByStoredLimit(t *testing.T) {
	highest := models.FloodLimitMax + 5
	for _, c := range []struct {
		limit, want int
	}{
		{math.MinInt, 5},
		{-6, 5},
		{0, 5},
		{2, 7},
		{100, highest},
		{101, highest},
		{1_000_000_000_000, highest},
		{math.MaxInt, highest},
	} {
		if got := floodTrackedIDs(c.limit); got != c.want {
			t.Errorf("floodTrackedIDs(%d) = %d, want %d", c.limit, got, c.want)
		}
	}

	for _, limit := range []int{1_000_000_000_000, math.MaxInt} {
		mod := antifloodStruct{}
		settings := &db.AntifloodSettings{ChatId: -4343, Limit: limit}
		for msgID := int64(1); msgID <= int64(highest)+20; msgID++ {
			punish, state := mod.updateFloodWithSettings(settings.ChatId, 7, msgID, settings)
			if punish {
				t.Fatalf("limit %d: message %d punished, want the stored limit kept as the threshold", limit, msgID)
			}
			if state.messageCount != int(msgID) {
				t.Fatalf("limit %d: count after message %d = %d", limit, msgID, state.messageCount)
			}
			if len(state.messageIDs) > highest {
				t.Fatalf("limit %d: %d message IDs tracked after message %d, want at most %d",
					limit, len(state.messageIDs), msgID, highest)
			}
			if state.messageIDs[len(state.messageIDs)-1] != msgID {
				t.Fatalf("limit %d: the newest tracked ID is %d, want %d",
					limit, state.messageIDs[len(state.messageIDs)-1], msgID)
			}
		}
	}
}
