//go:build testtools

package modules

import (
	"context"
	"errors"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
)

func TestApplyPresenceRoomMemory(t *testing.T) {
	ctx := context.Background()
	chatID := uniqueModuleChatID()
	settingsPresenceCleanup(t, chatID)
	userID := uniqueLinkOwnerID()
	t.Cleanup(func() { _ = membermem.DeleteChat(context.Background(), chatID) })

	if _, err := membermem.Replace(ctx, chatID, userID, []string{"Likes chess", "Has a cat"}); err != nil {
		t.Fatal(err)
	}

	on := applyPresenceRoomMemoryEnabled(ctx, chatID, true, 9)
	if on.Outcome != presenceApplied || on.Settings == nil || !on.Settings.RoomMemoryEnabled {
		t.Fatalf("on: %+v", on)
	}
	if got := settingsPresenceStored(t, chatID); !got.RoomMemoryEnabled {
		t.Fatalf("stored after on = %+v, want room memory on", got)
	}

	off := applyPresenceRoomMemoryEnabled(ctx, chatID, false, 9)
	if off.Outcome != presenceApplied || off.Settings == nil || off.Settings.RoomMemoryEnabled {
		t.Fatalf("off: %+v", off)
	}
	if notes, err := membermem.Get(ctx, chatID, userID); err != nil || len(notes) != 2 {
		t.Fatalf("turning the switch off changed the stored notes: %q, %v", notes, err)
	}

	boom := errors.New("write failed")
	chatSwap(t, &presenceWrites.RoomMemoryEnabled, func(context.Context, int64, bool, int64) error { return boom })
	failed := applyPresenceRoomMemoryEnabled(ctx, chatID, true, 9)
	if failed.Outcome != presenceSaveFailed || !errors.Is(failed.Err, boom) || failed.Settings != nil {
		t.Fatalf("failed write: %+v", failed)
	}
	if got := settingsPresenceStored(t, chatID); got.RoomMemoryEnabled {
		t.Fatalf("the switch was stored although the write failed: %+v", got)
	}
}
