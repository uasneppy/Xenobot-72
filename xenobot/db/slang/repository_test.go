//go:build testtools

package slang

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

var chatSeq int64 = -1005600000000

// testChat is a fresh chat whose four switches are on, its rows removed at the end.
func testChat(t *testing.T) int64 {
	t.Helper()
	chatSeq--
	id := chatSeq - time.Now().UnixNano()%1_000_000*1000
	switches(t, id, true, true, true, true)
	t.Cleanup(func() {
		for _, m := range []any{&models.ChatSlangProposal{}, &models.ChatPresence{}, &models.ChatConversation{}, &models.ChatLorebookEntry{}} {
			db.DB.Where("chat_id = ?", id).Delete(m)
		}
	})
	return id
}

func switches(t *testing.T, chatID int64, conv, log, lore, slang bool) {
	t.Helper()
	ctx := context.Background()
	for _, err := range []error{
		chatconv.SetEnabled(ctx, chatID, conv, 1), chatconv.SetLogEnabled(ctx, chatID, log, 1),
		presence.SetLoreEnabled(ctx, chatID, lore, 1), presence.SetSlangEnabled(ctx, chatID, slang, 1),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func waiting(t *testing.T, chatID int64) []Proposal {
	t.Helper()
	got, err := Waiting(context.Background(), chatID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func propose(t *testing.T, chatID int64, items ...Item) int {
	t.Helper()
	n, err := Propose(context.Background(), chatID, items)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSlangFold(t *testing.T) {
	if got := Fold("  Big\u200b   KVITKA "); got != "big kvitka" {
		t.Errorf("Fold = %q", got)
	}
}

func TestSlangPropose(t *testing.T) {
	ctx := context.Background()
	t.Run("stores once, keeps the waiting one, skips never", func(t *testing.T) {
		chat := testChat(t)
		if n := propose(t, chat, Item{"Kvitka", "a flower pot"}, Item{"bunker", "the voice room"}); n != 2 {
			t.Fatalf("added = %d, want 2", n)
		}
		if n := propose(t, chat, Item{"KVITKA", "something else"}); n != 0 {
			t.Fatalf("a waiting term was added again (%d)", n)
		}
		got := waiting(t, chat)
		if len(got) != 2 || got[0].Term != "Kvitka" || got[0].Meaning != "a flower pot" {
			t.Fatalf("waiting = %+v", got)
		}
		if ok, err := Never(ctx, chat, got[0].ID); err != nil || !ok {
			t.Fatalf("Never = %v, %v", ok, err)
		}
		if ok, _ := Never(ctx, chat, got[0].ID); ok {
			t.Error("a second Never on the same row reported a change")
		}
		if n := propose(t, chat, Item{"kvitka", "a flower pot again"}); n != 0 {
			t.Errorf("a refused term was added again (%d)", n)
		}
		if got := waiting(t, chat); len(got) != 1 || got[0].Term != "bunker" {
			t.Fatalf("waiting after Never = %+v", got)
		}
		if p, err := ByID(ctx, chat, got[0].ID); err != nil || p != nil {
			t.Errorf("a refused row is not a waiting proposal: %+v %v", p, err)
		}
	})

	t.Run("at most 20 waiting, never rows do not count", func(t *testing.T) {
		chat := testChat(t)
		propose(t, chat, Item{"first", "a refused one"})
		if _, err := Never(ctx, chat, waiting(t, chat)[0].ID); err != nil {
			t.Fatal(err)
		}
		items := make([]Item, 0, MaxWaiting+2)
		for i := range MaxWaiting + 2 {
			items = append(items, Item{fmt.Sprintf("word%02d", i), "some meaning"})
		}
		if n := propose(t, chat, items...); n != MaxWaiting {
			t.Fatalf("added = %d, want %d", n, MaxWaiting)
		}
		if n := propose(t, chat, Item{"later", "some meaning"}); n != 0 {
			t.Errorf("a full list took %d more", n)
		}
	})

	t.Run("an invalid item is skipped", func(t *testing.T) {
		chat := testChat(t)
		if n := propose(t, chat, Item{"x", "too short a term"}, Item{"fine", "no"}, Item{"ok", "a good meaning"}); n != 1 {
			t.Errorf("added = %d, want 1", n)
		}
	})

	t.Run("any switch off stores nothing", func(t *testing.T) {
		chat := testChat(t)
		for i := range 4 {
			on := [4]bool{true, true, true, true}
			on[i] = false
			switches(t, chat, on[0], on[1], on[2], on[3])
			if n := propose(t, chat, Item{"word", "some meaning"}); n != 0 {
				t.Errorf("switch %d off: added = %d", i, n)
			}
		}
	})

	t.Run("only the newest refused terms are kept", func(t *testing.T) {
		chat := testChat(t)
		old := time.Now().Add(-time.Hour)
		rows := make([]models.ChatSlangProposal, 0, MaxNever)
		for i := range MaxNever {
			rows = append(rows, models.ChatSlangProposal{ChatID: chat, Term: fmt.Sprintf("old%03d", i),
				TermKey: fmt.Sprintf("old%03d", i), Meaning: "some meaning", State: models.SlangNever,
				CreatedAt: old.Add(time.Duration(i) * time.Second)})
		}
		if err := db.DB.Create(&rows).Error; err != nil {
			t.Fatal(err)
		}
		propose(t, chat, Item{"newest", "some meaning"})
		if _, err := Never(ctx, chat, waiting(t, chat)[0].ID); err != nil {
			t.Fatal(err)
		}
		var keys []string
		if err := db.DB.Model(&models.ChatSlangProposal{}).Where("chat_id = ?", chat).Pluck("term_key", &keys).Error; err != nil {
			t.Fatal(err)
		}
		if len(keys) != MaxNever {
			t.Fatalf("refused rows = %d, want %d", len(keys), MaxNever)
		}
		for _, k := range keys {
			if k == "old000" {
				t.Error("the oldest refused term is still kept")
			}
		}
	})

	t.Run("delete waiting keeps refused, delete chat removes all", func(t *testing.T) {
		chat := testChat(t)
		propose(t, chat, Item{"one", "some meaning"}, Item{"two", "some meaning"})
		if _, err := Never(ctx, chat, waiting(t, chat)[0].ID); err != nil {
			t.Fatal(err)
		}
		count := func() (n int64) {
			db.DB.Model(&models.ChatSlangProposal{}).Where("chat_id = ?", chat).Count(&n)
			return n
		}
		if err := DeleteWaiting(ctx, chat); err != nil {
			t.Fatal(err)
		}
		if got := count(); got != 1 {
			t.Errorf("rows after DeleteWaiting = %d, want the refused one", got)
		}
		if err := DeleteChatTx(db.DB, chat); err != nil {
			t.Fatal(err)
		}
		if got := count(); got != 0 {
			t.Errorf("rows after DeleteChatTx = %d", got)
		}
	})
}

// TestSlangAccept: the proposal and the entry change together. Two presses at once make one entry.
func TestSlangAccept(t *testing.T) {
	ctx := context.Background()
	entries := func(chat int64) int {
		n, err := lorebook.Count(ctx, chat)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	t.Run("two presses make one entry", func(t *testing.T) {
		chat := testChat(t)
		propose(t, chat, Item{"Kvitka", "a flower pot"})
		p := waiting(t, chat)[0]
		results := make([]lorebook.AddResult, 2)
		var wg sync.WaitGroup
		for i := range results {
			wg.Add(1)
			go func() {
				defer wg.Done()
				res, err := Accept(ctx, chat, p.ID, p.Term, p.Meaning, 7)
				if err != nil {
					t.Error(err)
				}
				results[i] = res
			}()
		}
		wg.Wait()
		if entries(chat) != 1 || len(waiting(t, chat)) != 0 {
			t.Fatalf("entries = %d, waiting = %d, results = %v", entries(chat), len(waiting(t, chat)), results)
		}
		book, err := lorebook.GetFresh(ctx, chat)
		if err != nil {
			t.Fatal(err)
		}
		e := book.Entries[0]
		if e.Title != "Kvitka" || len(e.Keys) != 1 || e.Keys[0] != "kvitka" || e.Content != "a flower pot" ||
			!e.Enabled || e.Always || e.ChancePct != lorebook.DefaultChancePct {
			t.Errorf("entry = %+v", e)
		}
	})

	t.Run("a full lorebook or a taken title keeps the proposal", func(t *testing.T) {
		chat := testChat(t)
		propose(t, chat, Item{"kvitka", "a flower pot"})
		p := waiting(t, chat)[0]
		if _, err := lorebook.Add(ctx, chat, lorebook.Entry{Title: "Kvitka", Content: "x", ChancePct: 100}, 7); err != nil {
			t.Fatal(err)
		}
		if res, err := Accept(ctx, chat, p.ID, p.Term, p.Meaning, 7); err != nil || res != lorebook.Duplicate {
			t.Errorf("Accept = %v, %v, want Duplicate", res, err)
		}
		for i := 1; i < lorebook.MaxEntries; i++ {
			if _, err := lorebook.Add(ctx, chat, lorebook.Entry{Title: fmt.Sprintf("t%02d", i), Content: "x", ChancePct: 100}, 7); err != nil {
				t.Fatal(err)
			}
		}
		if res, err := Accept(ctx, chat, p.ID, "other", p.Meaning, 7); err != nil || res != lorebook.Full {
			t.Errorf("Accept = %v, %v, want Full", res, err)
		}
		if len(waiting(t, chat)) != 1 || entries(chat) != lorebook.MaxEntries {
			t.Errorf("waiting = %d entries = %d", len(waiting(t, chat)), entries(chat))
		}
	})

	t.Run("a gone proposal is said to be gone, whatever the lorebook holds", func(t *testing.T) {
		chat := testChat(t)
		propose(t, chat, Item{"kvitka", "a flower pot"})
		p := waiting(t, chat)[0]
		if res, err := Accept(ctx, chat, p.ID, p.Term, p.Meaning, 7); err != nil || res != lorebook.Added {
			t.Fatalf("Accept = %v, %v", res, err)
		}
		// The second of two presses: the title is taken by the first one's entry.
		if res, err := Accept(ctx, chat, p.ID, p.Term, p.Meaning, 7); err != nil || res != lorebook.Unclaimed {
			t.Errorf("second Accept = %v, %v, want Unclaimed", res, err)
		}
		for i := 1; i < lorebook.MaxEntries; i++ {
			if _, err := lorebook.Add(ctx, chat, lorebook.Entry{Title: fmt.Sprintf("t%02d", i), Content: "x", ChancePct: 100}, 7); err != nil {
				t.Fatal(err)
			}
		}
		if res, err := Accept(ctx, chat, p.ID, "other", p.Meaning, 7); err != nil || res != lorebook.Unclaimed {
			t.Errorf("Accept of a gone row with a full lorebook = %v, %v, want Unclaimed", res, err)
		}
	})

	t.Run("another group's row is not accepted", func(t *testing.T) {
		chat, other := testChat(t), testChat(t)
		propose(t, chat, Item{"kvitka", "a flower pot"})
		p := waiting(t, chat)[0]
		if res, err := Accept(ctx, other, p.ID, p.Term, p.Meaning, 7); err != nil || res != lorebook.Unclaimed {
			t.Errorf("Accept = %v, %v, want Unclaimed", res, err)
		}
		if ok, err := Never(ctx, other, p.ID); err != nil || ok {
			t.Errorf("Never from another group = %v, %v", ok, err)
		}
		if entries(other) != 0 || len(waiting(t, chat)) != 1 {
			t.Error("another group changed this group's proposal")
		}
	})
}
