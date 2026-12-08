//go:build testtools

package membermem

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestNormalize(t *testing.T) {
	long := strings.Repeat("x", MaxNoteRunes+1)
	ok := strings.Repeat("y", MaxNoteRunes)
	var many []string
	for i := range MaxNotes + 5 {
		many = append(many, strings.Repeat("n", i+1))
	}
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{"nil", nil, []string{}},
		{"clean and collapse", []string{"  likes\tcats \n and dogs  ", "\u200bzero\u202ewidth"}, []string{"likes cats and dogs", "zerowidth"}},
		{"drop empty and overlong", []string{"", "   ", long, ok}, []string{ok}},
		{"drop case repeats, keep the first", []string{"Has a cat", "has a CAT", "Plays chess"}, []string{"Has a cat", "Plays chess"}},
		{"cap at MaxNotes keeps the first", many, many[:MaxNotes]},
	}
	for _, tc := range cases {
		got := Normalize(tc.in)
		if strings.Join(got, "\n") != strings.Join(tc.want, "\n") || len(got) != len(tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestMemberMemoryStorage: notes are keyed by (chat, member), replaced as a whole, never cross a chat or
// a member, and removed by Delete and DeleteChat.
func TestMemberMemoryStorage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	chatA, chatB := time.Now().UnixNano()%1_000_000_000*-1-1, time.Now().UnixNano()%1_000_000_000*-1-2
	alice, bob := int64(7001), int64(7002)

	if got, err := Get(ctx, chatA, alice); err != nil || len(got) != 0 {
		t.Fatalf("a member with no row read %q, %v", got, err)
	}
	stored, err := Replace(ctx, chatA, alice, []string{"Likes cats", "Works as a nurse"})
	if err != nil || len(stored) != 2 {
		t.Fatalf("Replace stored %q, %v", stored, err)
	}
	if _, err := Replace(ctx, chatA, bob, []string{"Plays chess"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Replace(ctx, chatB, alice, []string{"Collects stamps"}); err != nil {
		t.Fatal(err)
	}
	read := func(chat, user int64) string {
		t.Helper()
		got, err := Get(ctx, chat, user)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(got, "|")
	}
	if read(chatA, alice) != "Likes cats|Works as a nurse" || read(chatA, bob) != "Plays chess" || read(chatB, alice) != "Collects stamps" {
		t.Fatalf("notes crossed a chat or a member: %q %q %q", read(chatA, alice), read(chatA, bob), read(chatB, alice))
	}

	// A replace is the whole list, not an append.
	if _, err := Replace(ctx, chatA, alice, []string{"Likes dogs"}); err != nil {
		t.Fatal(err)
	}
	if got := read(chatA, alice); got != "Likes dogs" {
		t.Fatalf("after a replace: %q", got)
	}
	// A list that normalises to nothing deletes the row.
	if _, err := Replace(ctx, chatA, alice, []string{"  ", strings.Repeat("z", MaxNoteRunes+1)}); err != nil {
		t.Fatal(err)
	}
	if got := read(chatA, alice); got != "" {
		t.Fatalf("an empty replace left %q", got)
	}

	if removed, err := Delete(ctx, chatA, bob); err != nil || !removed {
		t.Fatalf("Delete of a stored row = %v, %v", removed, err)
	}
	if removed, err := Delete(ctx, chatA, bob); err != nil || removed {
		t.Fatalf("Delete of a missing row = %v, %v", removed, err)
	}
	if err := DeleteChat(ctx, chatB); err != nil {
		t.Fatal(err)
	}
	if got := read(chatB, alice); got != "" {
		t.Fatalf("DeleteChat left %q", got)
	}
	_ = DeleteChat(ctx, chatA)
}

// TestMemberMemoryReplaceIf: a compare-and-swap write lands only while the stored list is still the one
// the caller read, so a list deleted meanwhile (the member's /forgetme) is never brought back.
func TestMemberMemoryReplaceIf(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	chat, user := time.Now().UnixNano()%1_000_000_000*-1-3, int64(7101)
	read := func() string {
		t.Helper()
		got, err := Get(ctx, chat, user)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(got, "|")
	}
	do := func(name string, expected, notes []string, wantApplied bool, wantStored string) {
		t.Helper()
		applied, err := ReplaceIf(ctx, chat, user, expected, notes)
		if err != nil || applied != wantApplied {
			t.Fatalf("%s: applied=%v err=%v, want applied=%v", name, applied, err, wantApplied)
		}
		if got := read(); got != wantStored {
			t.Fatalf("%s: stored %q, want %q", name, got, wantStored)
		}
	}

	do("first write with no row", nil, []string{"Likes cats"}, true, "Likes cats")
	do("a repeat that expected no row", nil, []string{"Other"}, false, "Likes cats")
	do("matching list is replaced", []string{"Likes cats"}, []string{"Likes cats", "Plays chess"}, true, "Likes cats|Plays chess")
	do("stale expectation writes nothing", []string{"Likes cats"}, []string{"Stale"}, false, "Likes cats|Plays chess")

	// The /forgetme race: the writer read the list, the member deleted it, the writer then writes.
	read1, _ := Get(ctx, chat, user)
	if _, err := Delete(ctx, chat, user); err != nil {
		t.Fatal(err)
	}
	do("deleted meanwhile", read1, []string{"Resurrected"}, false, "")
	do("deleted meanwhile, empty list", read1, nil, false, "")

	do("empty list with no row", nil, nil, true, "")
	if _, err := Replace(ctx, chat, user, []string{"One"}); err != nil {
		t.Fatal(err)
	}
	do("empty list deletes a matching row", []string{"One"}, nil, true, "")
	t.Cleanup(func() { _ = DeleteChat(context.Background(), chat) })
}

// TestMemberMemoryIdle: notes idle for IdleExpiry (180 days) read as absent and can be replaced by a
// writer that read "none"; Touch keeps an active member's notes alive; Delete still removes a stale row.
func TestMemberMemoryIdle(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	chat := time.Now().UnixNano()%1_000_000_000*-1 - 5
	t.Cleanup(func() { _ = DeleteChat(context.Background(), chat) })
	insert := func(user int64, notes string, age time.Duration) {
		t.Helper()
		row := &models.ChatMemberMemory{ChatID: chat, UserID: user, Notes: notes, UpdatedAt: time.Now().Add(-age)}
		if err := db.DB.WithContext(ctx).Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	read := func(user int64) string {
		t.Helper()
		got, err := Get(ctx, chat, user)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(got, "|")
	}
	day := 24 * time.Hour

	// A stale row reads as absent and a writer that read "none" replaces it.
	insert(7201, "Stale note", 181*day)
	if got := read(7201); got != "" {
		t.Fatalf("stale row: Get returned %q, want none", got)
	}
	applied, err := ReplaceIf(ctx, chat, 7201, nil, []string{"new"})
	if err != nil || !applied {
		t.Fatalf("stale row: ReplaceIf(nil) applied=%v err=%v, want applied", applied, err)
	}
	if got := read(7201); got != "new" {
		t.Fatalf("stale row replaced: Get returned %q, want new", got)
	}

	// A stale row that the writer read as "none" and then empties is deleted.
	insert(7202, "Stale note", 200*day)
	applied, err = ReplaceIf(ctx, chat, 7202, nil, nil)
	if err != nil || !applied {
		t.Fatalf("stale row: ReplaceIf(nil, nil) applied=%v err=%v, want applied", applied, err)
	}
	var left int64
	if err := db.DB.WithContext(ctx).Model(&models.ChatMemberMemory{}).Where("chat_id = ? AND user_id = ?", chat, 7202).Count(&left).Error; err != nil || left != 0 {
		t.Fatalf("stale row after an empty replace: count=%d err=%v, want 0", left, err)
	}

	// A stale row is never overwritten by a writer that expected notes.
	insert(7203, "Stale note", 181*day)
	applied, err = ReplaceIf(ctx, chat, 7203, []string{"Stale note"}, []string{"Overwrite"})
	if err != nil || applied {
		t.Fatalf("stale row: ReplaceIf(expected notes) applied=%v err=%v, want not applied", applied, err)
	}

	// A row at 179 days is live.
	insert(7204, "Fresh note", 179*day)
	if got := read(7204); got != "Fresh note" {
		t.Fatalf("179-day row: Get returned %q", got)
	}
	applied, err = ReplaceIf(ctx, chat, 7204, nil, []string{"Other"})
	if err != nil || applied {
		t.Fatalf("179-day row: ReplaceIf(nil) applied=%v err=%v, want not applied", applied, err)
	}
	if got := read(7204); got != "Fresh note" {
		t.Fatalf("179-day row changed: %q", got)
	}

	// Touch moves updated_at of an existing row to now.
	if err := Touch(ctx, chat, 7204); err != nil {
		t.Fatal(err)
	}
	var row models.ChatMemberMemory
	if err := db.DB.WithContext(ctx).Where("chat_id = ? AND user_id = ?", chat, 7204).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	if d := time.Since(row.UpdatedAt); d < -time.Second || d > time.Second {
		t.Fatalf("Touch: updated_at is %v away from now, want within a second", d)
	}

	// Touch of a missing row is no error and creates nothing.
	if err := Touch(ctx, chat, 7299); err != nil {
		t.Fatalf("Touch of a missing row: %v", err)
	}
	if err := db.DB.WithContext(ctx).Model(&models.ChatMemberMemory{}).Where("chat_id = ? AND user_id = ?", chat, 7299).Count(&left).Error; err != nil || left != 0 {
		t.Fatalf("Touch of a missing row created %d rows (err=%v)", left, err)
	}

	// Delete still removes a stale row.
	insert(7205, "Stale note", 300*day)
	deleted, err := Delete(ctx, chat, 7205)
	if err != nil || !deleted {
		t.Fatalf("Delete of a stale row: deleted=%v err=%v", deleted, err)
	}
}

// TestMemberMemoryTouchStale: Touch never brings back notes past IdleExpiry (review WR-01): a row idle for
// 181 days still reads as none after Touch, and its updated_at does not move.
func TestMemberMemoryTouchStale(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	chat := time.Now().UnixNano()%1_000_000_000*-1 - 7
	t.Cleanup(func() { _ = DeleteChat(context.Background(), chat) })
	old := time.Now().Add(-181 * 24 * time.Hour)
	if err := db.DB.WithContext(ctx).Create(&models.ChatMemberMemory{ChatID: chat, UserID: 7401, Notes: "Old secret note", UpdatedAt: old}).Error; err != nil {
		t.Fatal(err)
	}
	if err := Touch(ctx, chat, 7401); err != nil {
		t.Fatalf("Touch of a stale row: %v", err)
	}
	if got, err := Get(ctx, chat, 7401); err != nil || len(got) != 0 {
		t.Fatalf("after Touch a stale row reads %q (err %v), want none", got, err)
	}
	var row models.ChatMemberMemory
	if err := db.DB.WithContext(ctx).Where("chat_id = ? AND user_id = ?", chat, 7401).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.UpdatedAt.After(old.Add(time.Hour)) {
		t.Errorf("Touch moved a stale row's updated_at to %v", row.UpdatedAt)
	}
}

// TestMemberMemoryNoteHash: a note's name is the first 8 lower-case hex characters of the SHA-256 of its cleaned
// text, deterministic and the same for texts that clean alike, and empty for a note that cleans to nothing.
func TestMemberMemoryNoteHash(t *testing.T) {
	// sha256("likes cats") begins dd48c3eb: computed once and pinned.
	const likesCats = "dd48c3eb"
	if got := NoteHash("likes cats"); got != likesCats {
		t.Fatalf("NoteHash(likes cats) = %q, want %q", got, likesCats)
	}
	for _, same := range []string{"  likes\tcats \n", "likes\u200b cats", "likes   cats"} {
		if got := NoteHash(same); got != likesCats {
			t.Errorf("NoteHash(%q) = %q, want %q (it cleans to the same note)", same, got, likesCats)
		}
	}
	if NoteHash("Likes cats") == likesCats {
		t.Error("a different letter case must hash differently")
	}
	for _, empty := range []string{"", "   ", "\u200b\u202e"} {
		if got := NoteHash(empty); got != "" {
			t.Errorf("NoteHash(%q) = %q, want empty", empty, got)
		}
	}
	if h := NoteHash("anything"); len(h) != 8 || !validHash(h) {
		t.Errorf("NoteHash gave %q, want 8 lower-case hex characters", h)
	}
}

// TestMemberMemoryListByUser: a member's live notes of every group, newest first, none for expired rows, other
// members' rows or a zero user ID, and nothing is created by reading.
func TestMemberMemoryListByUser(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	base := time.Now().UnixNano()%1_000_000_000*-1 - 100
	chatOld, chatNew, chatStale, chatOther := base-1, base-2, base-3, base-4
	user := time.Now().UnixNano()%1_000_000 + 880_000_000
	other := user + 1
	for _, c := range []int64{chatOld, chatNew, chatStale, chatOther} {
		t.Cleanup(func() { _ = DeleteChat(context.Background(), c) })
	}
	insert := func(chat, who int64, notes string, age time.Duration) {
		t.Helper()
		row := &models.ChatMemberMemory{ChatID: chat, UserID: who, Notes: notes, UpdatedAt: time.Now().Add(-age)}
		if err := db.DB.WithContext(ctx).Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	day := 24 * time.Hour
	insert(chatOld, user, "Plays chess\nHas a cat", 10*day)
	insert(chatNew, user, "Collects stamps", time.Hour)
	insert(chatStale, user, "Very old", IdleExpiry+day)
	insert(chatOther, other, "Someone else's note", time.Minute)

	got, err := ListByUser(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ChatID != chatNew || got[1].ChatID != chatOld {
		t.Fatalf("ListByUser = %+v, want the newest group first and the stale one left out", got)
	}
	if strings.Join(got[0].Notes, "|") != "Collects stamps" || strings.Join(got[1].Notes, "|") != "Plays chess|Has a cat" {
		t.Fatalf("notes = %q and %q", got[0].Notes, got[1].Notes)
	}
	if got[0].UpdatedAt.IsZero() || !got[0].UpdatedAt.After(got[1].UpdatedAt) {
		t.Errorf("UpdatedAt = %v and %v, want the first newer", got[0].UpdatedAt, got[1].UpdatedAt)
	}
	for _, e := range got {
		if e.ChatID == chatOther {
			t.Fatal("another member's row leaked")
		}
	}
	if none, err := ListByUser(ctx, 0); err != nil || len(none) != 0 {
		t.Errorf("ListByUser(0) = %v, %v, want nothing", none, err)
	}
	if none, err := ListByUser(ctx, user+999); err != nil || len(none) != 0 {
		t.Errorf("ListByUser(unknown) = %v, %v, want an empty list", none, err)
	}
}

// TestMemberMemoryDeleteNoteByHash: one note goes by its hash, the rest keep their order, the last note deletes
// the row, and a changed list, an expired row, another group or a bad hash removes nothing.
func TestMemberMemoryDeleteNoteByHash(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	chat := time.Now().UnixNano()%1_000_000_000*-1 - 200
	otherChat := chat - 1
	user := time.Now().UnixNano()%1_000_000 + 881_000_000
	t.Cleanup(func() {
		_ = DeleteChat(context.Background(), chat)
		_ = DeleteChat(context.Background(), otherChat)
	})
	read := func(c, u int64) string {
		t.Helper()
		got, err := Get(ctx, c, u)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(got, "|")
	}
	if _, err := Replace(ctx, chat, user, []string{"one", "two", "three"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Replace(ctx, otherChat, user, []string{"two"}); err != nil {
		t.Fatal(err)
	}

	// A hit removes exactly that note and keeps the order of the others.
	deleted, remaining, err := DeleteNoteByHash(ctx, chat, user, NoteHash("two"))
	if err != nil || !deleted || strings.Join(remaining, "|") != "one|three" {
		t.Fatalf("hit: deleted=%v remaining=%q err=%v", deleted, remaining, err)
	}
	if got := read(chat, user); got != "one|three" {
		t.Fatalf("after the hit the group holds %q", got)
	}
	if got := read(otherChat, user); got != "two" {
		t.Fatalf("another group of the same member changed: %q", got)
	}

	// A stale button (the note is already gone) and an unknown or invalid hash remove nothing.
	for name, hash := range map[string]string{"gone": NoteHash("two"), "unknown": "deadbeef", "short": "abc", "upper": "DEADBEEF", "empty": ""} {
		deleted, remaining, err = DeleteNoteByHash(ctx, chat, user, hash)
		if err != nil || deleted {
			t.Errorf("%s: deleted=%v err=%v, want nothing removed", name, deleted, err)
		}
		if name == "gone" || name == "unknown" {
			if strings.Join(remaining, "|") != "one|three" {
				t.Errorf("%s: remaining = %q, want the current notes", name, remaining)
			}
		}
	}
	if got := read(chat, user); got != "one|three" {
		t.Fatalf("a refused delete changed the notes: %q", got)
	}
	if deleted, _, err := DeleteNoteByHash(ctx, 0, user, NoteHash("one")); err != nil || deleted {
		t.Errorf("chat 0: deleted=%v err=%v", deleted, err)
	}
	if deleted, _, err := DeleteNoteByHash(ctx, chat, 0, NoteHash("one")); err != nil || deleted {
		t.Errorf("user 0: deleted=%v err=%v", deleted, err)
	}
	if deleted, _, err := DeleteNoteByHash(ctx, chat, user+1, NoteHash("one")); err != nil || deleted {
		t.Errorf("another member: deleted=%v err=%v", deleted, err)
	}

	// The last note deletes the row.
	if deleted, remaining, err = DeleteNoteByHash(ctx, chat, user, NoteHash("one")); err != nil || !deleted || len(remaining) != 1 {
		t.Fatalf("second to last: deleted=%v remaining=%q err=%v", deleted, remaining, err)
	}
	deleted, remaining, err = DeleteNoteByHash(ctx, chat, user, NoteHash("three"))
	if err != nil || !deleted || len(remaining) != 0 {
		t.Fatalf("last: deleted=%v remaining=%q err=%v", deleted, remaining, err)
	}
	var rows int64
	if err := db.DB.WithContext(ctx).Model(&models.ChatMemberMemory{}).Where("chat_id = ? AND user_id = ?", chat, user).Count(&rows).Error; err != nil || rows != 0 {
		t.Fatalf("the row of an emptied list remains: count=%d err=%v", rows, err)
	}

	// An expired row reads as absent: nothing is removed from it.
	stale := &models.ChatMemberMemory{ChatID: chat, UserID: user + 2, Notes: "old\nolder", UpdatedAt: time.Now().Add(-IdleExpiry - time.Hour)}
	if err := db.DB.WithContext(ctx).Create(stale).Error; err != nil {
		t.Fatal(err)
	}
	if deleted, remaining, err = DeleteNoteByHash(ctx, chat, user+2, NoteHash("old")); err != nil || deleted || len(remaining) != 0 {
		t.Fatalf("expired: deleted=%v remaining=%q err=%v, want nothing", deleted, remaining, err)
	}
	var left int64
	if err := db.DB.WithContext(ctx).Model(&models.ChatMemberMemory{}).Where("chat_id = ? AND user_id = ?", chat, user+2).Count(&left).Error; err != nil || left != 1 {
		t.Fatalf("the expired row must be left as it was: count=%d err=%v", left, err)
	}

	// Two concurrent presses of the same button remove the note once.
	if _, err := Replace(ctx, chat, user+3, []string{"keep", "drop"}); err != nil {
		t.Fatal(err)
	}
	hash := NoteHash("drop")
	results := make(chan bool, 2)
	for range 2 {
		go func() {
			deleted, _, err := DeleteNoteByHash(ctx, chat, user+3, hash)
			results <- err == nil && deleted
		}()
	}
	won := 0
	for range 2 {
		if <-results {
			won++
		}
	}
	// On SQLite the second writer may meet a locked database; on PostgreSQL exactly one wins.
	if won > 1 {
		t.Fatalf("both presses removed the note (%d winners)", won)
	}
	if won == 0 { // SQLite refused both with "database is locked": press once more, alone
		if deleted, _, err := DeleteNoteByHash(ctx, chat, user+3, hash); err != nil || !deleted {
			t.Fatalf("a lone press: deleted=%v err=%v", deleted, err)
		}
	}
	if got := read(chat, user+3); got != "keep" {
		t.Fatalf("after two presses the notes = %q, want keep", got)
	}
}
