//go:build testtools

package modrecords

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

var idSeq atomic.Int64

// newChat returns a fresh negative chat ID and removes its rows when the test ends.
func newChat(t *testing.T) int64 {
	t.Helper()
	id := -(time.Now().UnixNano()%1_000_000_000_000 + idSeq.Add(1))
	t.Cleanup(func() {
		if err := db.DB.Where("chat_id = ?", id).Delete(&models.ChatModRecord{}).Error; err != nil {
			t.Errorf("remove rows: %v", err)
		}
	})
	return id
}

func newUser() int64 { return time.Now().UnixNano()%1_000_000_000_000 + idSeq.Add(1) }

func record(chat, target int64, action string, at time.Time) Record {
	return Record{
		ChatID: chat, TargetID: target, ActorKind: ActorAdmin, ActorID: 7,
		Action: action, Source: SourceCommand, CreatedAt: at,
	}
}

func add(t *testing.T, r Record) int64 {
	t.Helper()
	id, err := Add(context.Background(), r)
	if err != nil {
		t.Fatalf("Add(%+v): %v", r, err)
	}
	return id
}

func get(t *testing.T, id int64) *Record {
	t.Helper()
	got, err := Get(context.Background(), id)
	if err != nil {
		t.Fatalf("Get(%d): %v", id, err)
	}
	return got
}

func ids(t *testing.T, rows []Record, err error) []int64 {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	out := make([]int64, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

func rowCount(t *testing.T, chat int64) int64 {
	t.Helper()
	var n int64
	if err := db.DB.Model(&models.ChatModRecord{}).Where("chat_id = ?", chat).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func TestModRecordAdd(t *testing.T) {
	ctx := context.Background()
	chat, target := newChat(t), newUser()
	until := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	corrected := time.Date(2026, 12, 21, 11, 0, 0, 0, time.UTC)
	want := Record{
		ChatID: chat, TargetID: -target, TargetIsChat: true, ActorKind: ActorStaff, ActorID: 99,
		Action: ActionMute, Source: SourceStaff, Practice: true, Reason: "spam <b>&",
		Category: CategoryLinkSpam, Certainty: CertaintyUnsure,
		UntilAt: &until, MessageID: 42, CorrectedBy: 5, CorrectedAt: &corrected,
		CreatedAt: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC),
	}
	id := add(t, want)
	want.ID = id
	got := get(t, id)
	if got == nil {
		t.Fatal("Get returned no record")
	}
	got.CreatedAt = got.CreatedAt.UTC()
	for _, p := range []*time.Time{got.UntilAt, got.CorrectedAt} {
		if p != nil {
			*p = p.UTC()
		}
	}
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("round trip:\n got %+v\nwant %+v", *got, want)
	}

	long := record(chat, target, ActionWarn, time.Time{})
	long.Reason = strings.Repeat("я", 500) + strings.Repeat("z", 100)
	before := time.Now().Add(-time.Second)
	stored := get(t, add(t, long))
	if stored.Reason != strings.Repeat("я", 500) {
		t.Errorf("reason kept %d runes, want the first 500", len([]rune(stored.Reason)))
	}
	if stored.CreatedAt.Before(before) || stored.CreatedAt.After(time.Now().Add(time.Second)) {
		t.Errorf("zero CreatedAt became %v, want now", stored.CreatedAt)
	}
	if stored.UntilAt != nil || stored.CorrectedAt != nil {
		t.Errorf("unset times = %v, %v, want nil", stored.UntilAt, stored.CorrectedAt)
	}

	if absent := get(t, -1); absent != nil {
		t.Errorf("Get of an absent ID = %+v, want nil", absent)
	}

	bad := newChat(t)
	for name, change := range map[string]func(*Record){
		"unknown action":     func(r *Record) { r.Action = "shout" },
		"unknown source":     func(r *Record) { r.Source = "rumour" },
		"unknown actor kind": func(r *Record) { r.ActorKind = "cat" },
		"unknown category":   func(r *Record) { r.Category = "none" },
		"unknown certainty":  func(r *Record) { r.Certainty = "0.93" },
		"zero chat":          func(r *Record) { r.ChatID = 0 },
		"zero target":        func(r *Record) { r.TargetID = 0 },
	} {
		r := record(bad, target, ActionWarn, time.Time{})
		change(&r)
		if _, err := Add(ctx, r); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err %v, want ErrInvalid", name, err)
		}
	}
	if n := rowCount(t, bad) + rowCount(t, 0); n != 0 {
		t.Errorf("invalid records stored %d rows, want 0", n)
	}
}

func TestModRecordLists(t *testing.T) {
	ctx := context.Background()
	chat, other := newChat(t), newChat(t)
	target, bystander := newUser(), newUser()
	now := time.Now().UTC().Truncate(time.Second)

	old := add(t, record(chat, target, ActionWarn, now.Add(-72*time.Hour)))
	// Added out of time order, so the order comes from created_at and not from the ID.
	newest := add(t, record(chat, target, ActionMute, now.Add(-time.Hour)))
	middle := add(t, record(chat, target, ActionWarn, now.Add(-48*time.Hour)))
	seen(t, other, target)
	elsewhere := add(t, record(other, target, ActionBan, now.Add(-2*time.Hour)))
	add(t, record(chat, bystander, ActionKick, now))
	practice := record(chat, target, ActionDelete, now)
	practice.Practice = true
	add(t, practice)

	for _, tc := range []struct {
		name          string
		offset, limit int
		want          []int64
	}{
		{"all, newest first", 0, 10, []int64{newest, middle, old}},
		{"limit", 0, 2, []int64{newest, middle}},
		{"offset", 2, 2, []int64{old}},
		{"no limit, no rows", 0, 0, []int64{}},
	} {
		rows, err := ListForTarget(ctx, chat, target, tc.offset, tc.limit)
		if got := ids(t, rows, err); !slices.Equal(got, tc.want) {
			t.Errorf("ListForTarget %s = %v, want %v", tc.name, got, tc.want)
		}
	}

	for _, tc := range []struct {
		name  string
		since time.Time
		want  map[string]int
	}{
		{"all", time.Time{}, map[string]int{ActionWarn: 2, ActionMute: 1}},
		{"since", now.Add(-50 * time.Hour), map[string]int{ActionWarn: 1, ActionMute: 1}},
	} {
		got, err := CountForTarget(ctx, chat, target, tc.since)
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(got, tc.want) {
			t.Errorf("CountForTarget %s = %v, want %v", tc.name, got, tc.want)
		}
	}

	// since is given in another zone: the bound is an instant, not a wall clock.
	since := now.Add(-50 * time.Hour).In(time.FixedZone("east", 14*3600))
	for _, tc := range []struct {
		name  string
		since time.Time
		limit int
		want  []int64
	}{
		{"all chats", time.Time{}, 10, []int64{newest, elsewhere, middle, old}},
		{"since", since, 10, []int64{newest, elsewhere, middle}},
		{"limit", time.Time{}, 2, []int64{newest, elsewhere}},
	} {
		rows, err := ListForMember(ctx, target, tc.since, []string{ActionWarn, ActionMute, ActionBan}, 5, tc.limit)
		if got := ids(t, rows, err); !slices.Equal(got, tc.want) {
			t.Errorf("ListForMember %s = %v, want %v", tc.name, got, tc.want)
		}
	}

	// The deletions asked for are those of the named sources alone.
	sole := newUser()
	wanted := record(chat, sole, ActionDelete, now.Add(-time.Hour))
	wanted.Source, wanted.ActorKind = SourceNewcomer, ActorRule
	newcomerID := add(t, wanted)
	add(t, record(chat, sole, ActionDelete, now))
	// An admin's own deletion with a wanted source, and a rule's that an admin called wrong, stay out; one an
	// admin decided on otherwise (Ban, Right) stays in.
	byHand := record(chat, sole, ActionDelete, now)
	byHand.Source = SourceNewcomer
	add(t, byHand)
	wrong := wanted
	if err := Overturn(ctx, add(t, wrong)); err != nil {
		t.Fatal(err)
	}
	confirmed := wanted
	confirmed.CreatedAt, confirmed.CorrectedAt, confirmed.CorrectedBy = now.Add(-2*time.Hour), &now, 7
	confirmedID := add(t, confirmed)
	add(t, record(chat, sole, ActionWarn, now))
	deletions, err := ListForMemberDeletions(ctx, sole, time.Time{}, []string{SourceNewcomer}, 10)
	if got := ids(t, deletions, err); !slices.Equal(got, []int64{newcomerID, confirmedID}) {
		t.Errorf("ListForMemberDeletions = %v, want %v", got, []int64{newcomerID, confirmedID})
	}

	// Rows of one instant: the one stored later comes first.
	tied := newUser()
	first := add(t, record(chat, tied, ActionWarn, now))
	second := add(t, record(chat, tied, ActionMute, now))
	rows, err := ListForTarget(ctx, chat, tied, 0, 10)
	if got := ids(t, rows, err); !slices.Equal(got, []int64{second, first}) {
		t.Errorf("ListForTarget of tied rows = %v, want %v", got, []int64{second, first})
	}
}

// TestListForMemberFilters proves the filters run in the query: newer rows of other actions and
// corrected rows do not use up the limit.
func TestListForMemberFilters(t *testing.T) {
	chat, target := newChat(t), newUser()
	now := time.Now()
	warn := add(t, record(chat, target, ActionWarn, now.Add(-3*time.Hour)))
	corrected := record(chat, target, ActionWarn, now.Add(-2*time.Hour))
	corrected.CorrectedAt, corrected.CorrectedBy = &now, 7
	add(t, corrected)
	add(t, record(chat, target, ActionDelete, now.Add(-time.Hour)))

	rows, err := ListForMember(context.Background(), target, time.Time{}, []string{ActionWarn}, 5, 1)
	if got := ids(t, rows, err); !slices.Equal(got, []int64{warn}) {
		t.Errorf("ListForMember = %v, want the older warn %d", got, warn)
	}
}

func TestModRecordRekey(t *testing.T) {
	ctx := context.Background()
	oldChat, newChatID, other := newChat(t), newChat(t), newChat(t)
	target := newUser()
	row := record(oldChat, target, ActionWarn, time.Time{})
	row.MessageID = 300
	moved := add(t, row)
	row.ChatID = other
	stays := add(t, row)

	for _, pair := range [][2]int64{{oldChat, oldChat}, {oldChat, 0}, {0, newChatID}} {
		if err := Rekey(ctx, pair[0], pair[1]); err != nil {
			t.Fatalf("Rekey(%v): %v", pair, err)
		}
		if got := get(t, moved).ChatID; got != oldChat {
			t.Fatalf("Rekey(%v) moved the row to %d, want a no-op", pair, got)
		}
	}

	if err := Rekey(ctx, oldChat, newChatID); err != nil {
		t.Fatal(err)
	}
	// The new supergroup numbers its messages anew, so the old ID names somebody else's message there.
	if got := get(t, moved); got.ChatID != newChatID || got.MessageID != 0 {
		t.Errorf("moved row is in chat %d with message %d, want %d and none", got.ChatID, got.MessageID, newChatID)
	}
	if got := get(t, stays); got.ChatID != other || got.MessageID != 300 {
		t.Errorf("another chat's row is in chat %d with message %d", got.ChatID, got.MessageID)
	}
}

func TestModRecordDeleteOlderThan(t *testing.T) {
	ctx := context.Background()
	chat, target := newChat(t), newUser()
	// Dates far in the past, so the all-chats delete can only reach this test's rows.
	cutoff := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 1; i <= 3; i++ {
		add(t, record(chat, target, ActionWarn, cutoff.Add(-time.Duration(i)*time.Hour)))
	}
	kept := add(t, record(chat, target, ActionWarn, cutoff.Add(time.Hour)))
	atCutoff := add(t, record(chat, target, ActionWarn, cutoff))

	for _, limit := range []int{0, -1} {
		if n, err := DeleteOlderThan(ctx, cutoff, limit); err != nil || n != 0 {
			t.Errorf("DeleteOlderThan with limit %d = %d, %v, want nothing removed", limit, n, err)
		}
	}
	for _, want := range []int64{2, 1, 0} {
		n, err := DeleteOlderThan(ctx, cutoff, 2)
		if err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Errorf("DeleteOlderThan removed %d, want %d", n, want)
		}
	}
	rows, err := ListForTarget(ctx, chat, target, 0, 10)
	if got := ids(t, rows, err); !slices.Equal(got, []int64{kept, atCutoff}) {
		t.Errorf("rows left = %v, want %v", got, []int64{kept, atCutoff})
	}
}

func TestModRecordAISpamCounts(t *testing.T) {
	ctx := context.Background()
	chat, other := newChat(t), newChat(t)
	verdict := func(c int64, practice bool, at time.Time) int64 {
		t.Helper()
		r := record(c, newUser(), ActionDelete, at)
		r.ActorKind, r.ActorID, r.Source, r.Practice = ActorAI, 0, SourceAISpam, practice
		return add(t, r)
	}
	deleted, banned := verdict(chat, false, time.Time{}), verdict(chat, false, time.Time{})
	wrongPractice := verdict(chat, true, time.Time{})
	verdict(chat, true, time.Time{})
	verdict(chat, false, time.Now().Add(-8*24*time.Hour))
	verdict(other, false, time.Time{})
	// An admin's /spam is not the filter's deletion.
	byHand := record(chat, newUser(), ActionDelete, time.Time{})
	byHand.Source = SourceAISpam
	add(t, byHand)
	// Ban and Right correct a record; only Not spam overturns it.
	for _, id := range []int64{deleted, banned, wrongPractice} {
		if _, _, err := Correct(ctx, id, 7, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int64{deleted, wrongPractice} {
		if err := Overturn(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	// Neither a doubtful message nor one an admin had marked was found by the filter.
	for _, source := range []string{SourceAIDoubt, SourceSpamMark} {
		r := record(chat, newUser(), ActionDelete, time.Time{})
		r.ActorKind, r.Source, r.Practice = ActorAI, source, source == SourceAIDoubt
		add(t, r)
	}
	got, err := CountAISpam(ctx, chat, time.Now().Add(-7*24*time.Hour))
	if err != nil || got != (AISpamCounts{Found: 4, Right: 1, Wrong: 2, Open: 1}) {
		t.Errorf("counts = %+v, %v", got, err)
	}
	if got, err := CountAISpam(ctx, newChat(t), time.Time{}); err != nil || got != (AISpamCounts{}) {
		t.Errorf("counts of a chat with no record = %+v, %v", got, err)
	}
}

// TestModRecordAIDecisions: the review list holds what the filter decided, practice and doubt included, and
// the deletions of marked texts, newest first, and nothing else of the chat; a page can be found by a
// record.
func TestModRecordAIDecisions(t *testing.T) {
	ctx := context.Background()
	chat, other := newChat(t), newChat(t)
	now := time.Now().UTC().Truncate(time.Second)
	put := func(c int64, source, actor string, practice bool, ago time.Duration) int64 {
		t.Helper()
		r := record(c, newUser(), ActionDelete, now.Add(-ago))
		r.ActorKind, r.Source, r.Practice = actor, source, practice
		return add(t, r)
	}
	deleted := put(chat, SourceAISpam, ActorAI, false, 3*time.Hour)
	practice := put(chat, SourceAISpam, ActorAI, true, 2*time.Hour)
	doubt := put(chat, SourceAIDoubt, ActorAI, true, time.Hour)
	marked := put(chat, SourceSpamMark, ActorRule, false, time.Hour) // the same second as doubt
	put(chat, SourceAISpam, ActorAdmin, false, 0)                    // /spam
	put(chat, SourceNewcomer, ActorRule, false, 0)
	put(other, SourceAISpam, ActorAI, false, 0)

	want := []int64{marked, doubt, practice, deleted}
	for _, tc := range []struct{ offset, limit, from, to int }{{0, 10, 0, 4}, {0, 2, 0, 2}, {2, 2, 2, 4}, {4, 2, 4, 4}} {
		rows, err := ListAIDecisions(ctx, chat, tc.offset, tc.limit)
		if got := ids(t, rows, err); !slices.Equal(got, want[tc.from:tc.to]) {
			t.Errorf("ListAIDecisions(%d, %d) = %v, want %v", tc.offset, tc.limit, got, want[tc.from:tc.to])
		}
	}
	if n, err := CountAIDecisions(ctx, chat); err != nil || n != 4 {
		t.Errorf("CountAIDecisions = %d, %v, want 4", n, err)
	}
	for i, id := range want {
		if n, err := AIDecisionsAfter(ctx, *get(t, id)); err != nil || n != i {
			t.Errorf("AIDecisionsAfter(record %d) = %d, %v, want %d", id, n, err, i)
		}
	}
	// A doubtful message is no action, so no list of what was done to a person has it.
	rec := get(t, doubt)
	rows, err := ListForTarget(ctx, chat, rec.TargetID, 0, 10)
	if got := ids(t, rows, err); len(got) != 0 {
		t.Errorf("ListForTarget holds the doubtful record: %v", got)
	}
}
