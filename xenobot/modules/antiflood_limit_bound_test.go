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
			punish, state := mod.updateFloodWithSettings(settings.ChatId, 7, msgID, 1, settings)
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

// TestFloodBusyCounterIsBounded is the same bound for the count that other people's messages do not
// interrupt: whatever limit is stored, it trips at twice the highest settable one and keeps no more IDs.
func TestFloodBusyCounterIsBounded(t *testing.T) {
	for _, limit := range []int{1_000_000_000_000, math.MaxInt} {
		mod := antifloodStruct{}
		settings := &db.AntifloodSettings{ChatId: -4344, Limit: limit}
		highest := int64(floodBusyFactor * models.FloodLimitMax)
		for msgID := int64(1); msgID <= highest+1; msgID++ {
			mod.noteFloodSender(settings.ChatId, 8)
			punish, state := mod.countFloodMessage(settings.ChatId, 7, msgID, 1, settings)
			if punish != (msgID > highest) {
				t.Fatalf("limit %d: message %d punish = %v, want it only past %d", limit, msgID, punish, highest)
			}
			if punish && len(state.messageIDs) != int(highest)+1 {
				t.Fatalf("limit %d: the burst holds %d IDs, want the %d that made it trip", limit, len(state.messageIDs), highest+1)
			}
		}
	}
}
