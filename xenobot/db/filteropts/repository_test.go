//go:build testtools

package filteropts

import (
	"context"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestFilterOptionsRepository(t *testing.T) {
	ctx := context.Background()
	chatID := -time.Now().UnixNano()
	t.Cleanup(func() { db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatFilterOptions{}) })
	rows := func() (n int64) {
		db.DB.Model(&models.ChatFilterOptions{}).Where("chat_id = ?", chatID).Count(&n)
		return n
	}
	want := func(step string, on bool) {
		t.Helper()
		for name, read := range map[string]func(context.Context, int64) (Options, error){"Get": Get, "GetFresh": GetFresh} {
			got, err := read(ctx, chatID)
			if err != nil || got.CatchDisguised != on {
				t.Errorf("%s: %s = %+v, %v, want CatchDisguised %v", step, name, got, err, on)
			}
		}
	}

	want("a chat with no row", false)
	if rows() != 0 {
		t.Errorf("a read created a row")
	}
	if err := SetCatchDisguised(ctx, chatID, true, 7); err != nil {
		t.Fatalf("set on: %v", err)
	}
	want("after on", true)
	if err := SetCatchDisguised(ctx, chatID, false, 8); err != nil {
		t.Fatalf("set off: %v", err)
	}
	want("after off", false)
	var row models.ChatFilterOptions
	if err := db.DB.Where("chat_id = ?", chatID).Take(&row).Error; err != nil || rows() != 1 || row.CatchDisguised || row.UpdatedBy != 8 {
		t.Errorf("stored row = %+v (%d rows, %v), want one row off by 8", row, rows(), err)
	}
}
