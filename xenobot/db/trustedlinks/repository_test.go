//go:build testtools

package trustedlinks

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func testChat(t *testing.T, offset int64) int64 {
	t.Helper()
	chatID := -time.Now().UnixNano() - offset
	t.Cleanup(func() { db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatTrustedLink{}) })
	return chatID
}

func TestTrustedLinksRepository(t *testing.T) {
	ctx := context.Background()
	chat, other := testChat(t, 0), testChat(t, 1)
	get := func(id int64) []string {
		t.Helper()
		entries, err := Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return entries
	}
	add := func(entry string, want AddResult) {
		t.Helper()
		got, err := Add(ctx, chat, entry, 7)
		if err != nil || got != want {
			t.Fatalf("Add(%q) = %v, %v, want %v", entry, got, err, want)
		}
	}

	if got := get(chat); len(got) != 0 {
		t.Fatalf("a chat with no rows trusts %v", got)
	}
	add("example.com", Added)
	add("example.com", Duplicate)
	add("t.me/somechannel", Added)
	// The write dropped the key the first read filled.
	if got := get(chat); !slices.Equal(got, []string{"example.com", "t.me/somechannel"}) {
		t.Fatalf("Get = %v", got)
	}

	rows, err := List(ctx, chat)
	if err != nil || len(rows) != 2 || rows[0].CreatedBy != 7 {
		t.Fatalf("List = %v, %v", rows, err)
	}
	if row, err := GetEntry(ctx, other, rows[0].ID); err != nil || row != nil {
		t.Fatalf("another chat reads the entry: %v, %v", row, err)
	}
	if row, err := RemoveByID(ctx, other, rows[0].ID); err != nil || row != nil {
		t.Fatalf("another chat removes the entry: %v, %v", row, err)
	}
	row, err := RemoveByID(ctx, chat, rows[0].ID)
	if err != nil || row == nil || row.Entry != "example.com" {
		t.Fatalf("RemoveByID = %v, %v", row, err)
	}
	if got := get(chat); !slices.Equal(got, []string{"t.me/somechannel"}) {
		t.Fatalf("Get after the removal = %v", got)
	}

	for i := 1; i < MaxEntries; i++ {
		add("site"+strconv.Itoa(i)+".example.com", Added)
	}
	add("onemore.example.com", Full)
	add("t.me/somechannel", Duplicate)
	if n, err := Count(ctx, chat); err != nil || n != MaxEntries {
		t.Fatalf("Count = %d, %v", n, err)
	}
}
