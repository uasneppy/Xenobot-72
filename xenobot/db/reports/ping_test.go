package reports

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestReportPingAfter(t *testing.T) {
	skipIfNoDb(t)
	ctx := context.Background()
	chatID := -time.Now().UnixNano()
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ReportChatSettings{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{})
	})
	want := func(step string, n int) {
		t.Helper()
		got, err := PingAfter(ctx, chatID)
		if err != nil || got != n {
			t.Errorf("%s: PingAfter = %d, %v, want %d", step, got, err, n)
		}
	}

	want("no row", 1)
	if err := SetPingAfter(ctx, chatID, 3); err != nil {
		t.Fatal(err)
	}
	want("set on a new row", 3)
	if on, err := LoadChatStatusContext(ctx, chatID); err != nil || !on {
		t.Errorf("a new row reads reports %v, %v, want on", on, err)
	}
	if err := SetChatReportStatus(chatID, false); err != nil {
		t.Fatal(err)
	}
	if err := SetPingAfter(ctx, chatID, 5); err != nil {
		t.Fatal(err)
	}
	want("changed", 5)
	if on, _ := LoadChatStatusContext(ctx, chatID); on {
		t.Error("SetPingAfter turned reports back on")
	}
	for _, n := range []int{0, 6} {
		if err := SetPingAfter(ctx, chatID, n); !errors.Is(err, ErrPingAfter) {
			t.Errorf("SetPingAfter(%d) = %v, want ErrPingAfter", n, err)
		}
	}
	want("after refusals", 5)
}
