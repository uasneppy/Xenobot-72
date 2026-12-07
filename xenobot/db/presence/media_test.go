//go:build testtools

package presence

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// mediaChat is newChat with the chat's media rows removed when the test ends.
func mediaChat(t *testing.T) int64 {
	t.Helper()
	chatID := newChat(t)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatPresenceMedia{})
	})
	return chatID
}

func sticker(unique string) MediaItem {
	return MediaItem{Kind: MediaKindSticker, FileID: "file-" + unique, FileUniqueID: unique, Label: "😼", AddedBy: 7}
}

func mustAddMedia(t *testing.T, ctx context.Context, chatID int64, item MediaItem, want MediaAddResult) {
	t.Helper()
	got, err := AddMedia(ctx, chatID, item)
	if err != nil {
		t.Fatalf("AddMedia(%+v): %v", item, err)
	}
	if got != want {
		t.Fatalf("AddMedia(%+v) = %v, want %v", item, got, want)
	}
}

func mediaCount(t *testing.T, chatID int64) int {
	t.Helper()
	rows, err := ListMedia(context.Background(), chatID)
	if err != nil {
		t.Fatal(err)
	}
	return len(rows)
}

func TestPresenceMedia(t *testing.T) {
	ctx := context.Background()

	t.Run("refusals write nothing", func(t *testing.T) {
		chatID := mediaChat(t)
		cases := map[string]struct {
			chat int64
			item MediaItem
		}{
			"positive chat":   {7, sticker("a")},
			"zero chat":       {0, sticker("a")},
			"unknown kind":    {chatID, MediaItem{Kind: "photo", FileID: "f", FileUniqueID: "u"}},
			"empty file id":   {chatID, MediaItem{Kind: MediaKindGIF, FileID: "", FileUniqueID: "u"}},
			"file id of 256":  {chatID, MediaItem{Kind: MediaKindGIF, FileID: strings.Repeat("f", MaxMediaFileIDLen+1), FileUniqueID: "u"}},
			"empty unique id": {chatID, MediaItem{Kind: MediaKindGIF, FileID: "f", FileUniqueID: ""}},
			"unique id of 65": {chatID, MediaItem{Kind: MediaKindGIF, FileID: "f", FileUniqueID: strings.Repeat("u", MaxMediaUniqueIDLen+1)}},
		}
		for name, tc := range cases {
			if got, err := AddMedia(ctx, tc.chat, tc.item); !errors.Is(err, ErrInvalidValue) {
				t.Errorf("%s: AddMedia = %v, %v, want ErrInvalidValue", name, got, err)
			}
		}
		if n := mediaCount(t, chatID); n != 0 {
			t.Fatalf("items = %d, want none", n)
		}
	})

	t.Run("stores a sticker and a GIF in the order they were added", func(t *testing.T) {
		chatID := mediaChat(t)
		mustAddMedia(t, ctx, chatID, sticker("s1"), MediaAdded)
		mustAddMedia(t, ctx, chatID, MediaItem{Kind: MediaKindGIF, FileID: "file-g1", FileUniqueID: "g1", AddedBy: 8}, MediaAdded)
		rows, err := ListMedia(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 {
			t.Fatalf("items = %d, want 2", len(rows))
		}
		if rows[0].Kind != MediaKindSticker || rows[0].FileID != "file-s1" || rows[0].FileUniqueID != "s1" ||
			rows[0].Label != "😼" || rows[0].AddedBy != 7 || rows[0].CreatedAt.IsZero() {
			t.Errorf("first item = %+v", rows[0])
		}
		if rows[1].Kind != MediaKindGIF || rows[1].Label != "" || rows[1].AddedBy != 8 || rows[1].ID <= rows[0].ID {
			t.Errorf("second item = %+v", rows[1])
		}
	})

	t.Run("a repeat is a duplicate and overwrites nothing", func(t *testing.T) {
		chatID := mediaChat(t)
		mustAddMedia(t, ctx, chatID, sticker("dup"), MediaAdded)
		again := sticker("dup")
		again.FileID = "another-file-id"
		mustAddMedia(t, ctx, chatID, again, MediaDuplicate)
		rows, err := ListMedia(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].FileID != "file-dup" {
			t.Fatalf("items = %+v, want the first item unchanged", rows)
		}
		other := mediaChat(t)
		mustAddMedia(t, ctx, other, sticker("dup"), MediaAdded) // the key is per chat
	})

	t.Run("the label keeps at most 16 runes", func(t *testing.T) {
		chatID := mediaChat(t)
		item := sticker("long")
		item.Label = "  " + strings.Repeat("я", MaxMediaLabelRunes+5) + "  "
		mustAddMedia(t, ctx, chatID, item, MediaAdded)
		rows, err := ListMedia(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].Label != strings.Repeat("я", MaxMediaLabelRunes) {
			t.Fatalf("label = %q, want 16 runes", rows[0].Label)
		}
	})

	t.Run("the eleventh item is refused as full", func(t *testing.T) {
		chatID := mediaChat(t)
		for i := range MaxMedia {
			mustAddMedia(t, ctx, chatID, sticker("cap-"+string(rune('a'+i))), MediaAdded)
		}
		mustAddMedia(t, ctx, chatID, sticker("cap-z"), MediaFull)
		if n := mediaCount(t, chatID); n != MaxMedia {
			t.Fatalf("items = %d, want %d", n, MaxMedia)
		}
	})

	t.Run("DeleteMediaByID is scoped to the chat", func(t *testing.T) {
		chatA, chatB := mediaChat(t), mediaChat(t)
		mustAddMedia(t, ctx, chatA, sticker("a1"), MediaAdded)
		mustAddMedia(t, ctx, chatB, sticker("b1"), MediaAdded)
		rowsA, err := ListMedia(ctx, chatA)
		if err != nil {
			t.Fatal(err)
		}
		id := rowsA[0].ID
		if gone, err := DeleteMediaByID(ctx, chatB, id); err != nil || gone {
			t.Fatalf("DeleteMediaByID(another chat) = %v, %v, want false", gone, err)
		}
		if n := mediaCount(t, chatA); n != 1 {
			t.Fatalf("another chat's ID deleted an item: %d left", n)
		}
		if gone, err := DeleteMediaByID(ctx, chatA, id); err != nil || !gone {
			t.Fatalf("DeleteMediaByID = %v, %v, want true", gone, err)
		}
		if gone, err := DeleteMediaByID(ctx, chatA, id); err != nil || gone {
			t.Fatalf("a second DeleteMediaByID = %v, %v, want false", gone, err)
		}
		if n := mediaCount(t, chatB); n != 1 {
			t.Fatalf("chat B lost its item: %d left", n)
		}
	})

	t.Run("DeleteMediaChat and DeleteMediaChatTx remove that chat only", func(t *testing.T) {
		chatA, chatB := mediaChat(t), mediaChat(t)
		mustAddMedia(t, ctx, chatA, sticker("a1"), MediaAdded)
		mustAddMedia(t, ctx, chatA, sticker("a2"), MediaAdded)
		mustAddMedia(t, ctx, chatB, sticker("b1"), MediaAdded)
		if err := DeleteMediaChat(ctx, chatA); err != nil {
			t.Fatal(err)
		}
		if n := mediaCount(t, chatA); n != 0 {
			t.Fatalf("chat A items = %d, want 0", n)
		}
		if n := mediaCount(t, chatB); n != 1 {
			t.Fatalf("chat B items = %d, want 1", n)
		}
		if err := DeleteMediaChatTx(db.DB.WithContext(ctx), chatB); err != nil {
			t.Fatal(err)
		}
		if n := mediaCount(t, chatB); n != 0 {
			t.Fatalf("chat B items after DeleteMediaChatTx = %d, want 0", n)
		}
		if err := DeleteMediaChatTx(nil, chatB); err == nil {
			t.Fatal("DeleteMediaChatTx(nil) returned no error")
		}
	})

	t.Run("CleanMediaLabel and chat-scoped SetMediaLabel", func(t *testing.T) {
		if got := CleanMediaLabel("  😂\u202e\x00  " + strings.Repeat("я", MaxMediaLabelRunes+4)); utf8.RuneCountInString(got) > MaxMediaLabelRunes {
			t.Fatalf("CleanMediaLabel exceeded cap: %q", got)
		}
		if got := CleanMediaLabel("p1zda"); got != "" {
			t.Fatalf("CleanMediaLabel did not scrub blocked wording: %q", got)
		}

		chatA, chatB := mediaChat(t), mediaChat(t)
		mustAddMedia(t, ctx, chatA, MediaItem{Kind: MediaKindGIF, FileID: "file-g1", FileUniqueID: "g1", AddedBy: 7}, MediaAdded)
		mustAddMedia(t, ctx, chatB, MediaItem{Kind: MediaKindSticker, FileID: "file-s2", FileUniqueID: "s2", Label: "❤️", AddedBy: 8}, MediaAdded)

		rowsA, err := ListMedia(ctx, chatA)
		if err != nil {
			t.Fatal(err)
		}
		idA := rowsA[0].ID

		if ok, err := SetMediaLabel(ctx, 0, idA, "hype"); ok || !errors.Is(err, ErrInvalidValue) {
			t.Fatalf("SetMediaLabel(chat=0) = %v, %v, want (false, ErrInvalidValue)", ok, err)
		}
		if ok, err := SetMediaLabel(ctx, chatA, 0, "hype"); ok || !errors.Is(err, ErrInvalidValue) {
			t.Fatalf("SetMediaLabel(id=0) = %v, %v, want (false, ErrInvalidValue)", ok, err)
		}
		// Cross-chat update must return false and leave chatA untouched.
		if ok, err := SetMediaLabel(ctx, chatB, idA, "hype"); err != nil || ok {
			t.Fatalf("SetMediaLabel(wrong chat) = %v, %v, want (false, nil)", ok, err)
		}
		rowsA, _ = ListMedia(ctx, chatA)
		if rowsA[0].Label != "" {
			t.Fatalf("wrong-chat SetMediaLabel mutated chatA: %q", rowsA[0].Label)
		}

		if ok, err := SetMediaLabel(ctx, chatA, idA, "  hype\u202e  "); err != nil || !ok {
			t.Fatalf("SetMediaLabel(chatA, hype) = %v, %v, want (true, nil)", ok, err)
		}
		rowsA, _ = ListMedia(ctx, chatA)
		if rowsA[0].Label != "hype" {
			t.Fatalf("chatA label = %q, want %q", rowsA[0].Label, "hype")
		}
		// Clearing back to empty string must persist "".
		if ok, err := SetMediaLabel(ctx, chatA, idA, ""); err != nil || !ok {
			t.Fatalf("SetMediaLabel(chatA, empty) = %v, %v, want (true, nil)", ok, err)
		}
		rowsA, _ = ListMedia(ctx, chatA)
		if rowsA[0].Label != "" {
			t.Fatalf("chatA cleared label = %q, want empty", rowsA[0].Label)
		}
		rowsB, _ := ListMedia(ctx, chatB)
		if rowsB[0].Label != "❤️" {
			t.Fatalf("chatB label = %q, want ❤️", rowsB[0].Label)
		}
	})
}

// TestPresenceMediaCapConcurrent: the cap is soft. Sequential adds stop at MaxMedia; two concurrent adds at
// MaxMedia-1 items both succeed or one is refused, so the list holds at most MaxMedia+1 items, and the next add
// is refused. The concurrent case runs on PostgreSQL only, because SQLite answers "database is locked" to a
// concurrent writer (make test-postgres-integrity).
func TestPresenceMediaCapConcurrent(t *testing.T) {
	ctx := context.Background()

	t.Run("sequential adds stop at the cap", func(t *testing.T) {
		chatID := mediaChat(t)
		for i := range MaxMedia - 1 {
			mustAddMedia(t, ctx, chatID, sticker("seq-"+string(rune('a'+i))), MediaAdded)
		}
		mustAddMedia(t, ctx, chatID, sticker("seq-last"), MediaAdded)
		mustAddMedia(t, ctx, chatID, sticker("seq-over"), MediaFull)
	})

	if db.DB.Name() == "postgres" {
		t.Run("two concurrent adds at nine items leave at most eleven", func(t *testing.T) {
			chatID := mediaChat(t)
			for i := range MaxMedia - 1 {
				mustAddMedia(t, ctx, chatID, sticker("con-"+string(rune('a'+i))), MediaAdded)
			}
			var (
				wg      sync.WaitGroup
				mu      sync.Mutex
				results []MediaAddResult
				failure error
				start   = make(chan struct{})
			)
			for _, unique := range []string{"con-x", "con-y"} {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					got, err := AddMedia(ctx, chatID, sticker(unique))
					mu.Lock()
					defer mu.Unlock()
					if err != nil && failure == nil {
						failure = err
					}
					results = append(results, got)
				}()
			}
			close(start)
			wg.Wait()
			if failure != nil {
				t.Fatal(failure)
			}
			n := mediaCount(t, chatID)
			if n < MaxMedia || n > MaxMedia+1 {
				t.Fatalf("items = %d after two concurrent adds at %d (results %v), want %d or %d", n, MaxMedia-1, results, MaxMedia, MaxMedia+1)
			}
			mustAddMedia(t, ctx, chatID, sticker("con-z"), MediaFull)
		})
	}
}
