//go:build testtools

package groupplan

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

var (
	nextChat atomic.Int64
	// claimAt is long before any plan of another package's test, so claims here only meet this test's rows.
	claimAt = time.Date(2001, 1, 2, 12, 0, 0, 0, time.UTC)
)

func testChat(t *testing.T) int64 {
	t.Helper()
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 5_000_000_000_000 + nextChat.Add(1)*1_000_000_000)
	t.Cleanup(func() { db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatPlan{}) })
	return chatID
}

func plan(what string) Plan {
	return Plan{
		ThreadID: 4, What: what, Date: "2001-01-02", Time: "18:00", Sources: []int64{1, 2}, Messages: []int64{10, 11},
		MadeAt: claimAt.Add(-24 * time.Hour), Next: models.ChatPlanBefore, DueAt: claimAt.Add(-time.Hour),
	}
}

func open(t *testing.T, chatID int64) []Plan {
	t.Helper()
	plans, err := Open(context.Background(), chatID)
	require.NoError(t, err)
	return plans
}

func whats(plans []Plan) []string {
	var out []string
	for _, p := range plans {
		out = append(out, p.What)
	}
	return out
}

func TestPlanSync(t *testing.T) {
	ctx := context.Background()
	c, other := testChat(t), testChat(t)
	require.NoError(t, Sync(ctx, other, []Plan{plan("elsewhere")}))
	require.NoError(t, Sync(ctx, c, []Plan{plan("hike"), plan("stream"), plan("claimed")}))
	got := open(t, c)
	require.Len(t, got, 3)
	first := got[0]
	assert.Equal(t, c, first.ChatID)
	assert.Equal(t, []int64{1, 2}, first.Sources)
	assert.Equal(t, []int64{10, 11}, first.Messages)
	assert.Equal(t, "18:00", first.Time)

	// A worker holds "claimed": the list cannot change or delete it.
	require.NoError(t, db.DB.Model(&models.ChatPlan{}).Where("chat_id = ? AND what = ?", c, "claimed").
		Updates(map[string]any{"state": models.ChatPlanActing, "claim_token": "t"}).Error)

	moved := got[0]
	moved.Date, moved.Time = "2001-01-03", ""
	foreign := open(t, other)[0]
	foreign.What = "stolen"
	require.NoError(t, Sync(ctx, c, []Plan{moved, foreign, plan("new")}))

	got = open(t, c)
	assert.ElementsMatch(t, []string{"hike", "claimed", "new"}, whats(got))
	for _, p := range got {
		if p.ID == moved.ID {
			assert.Equal(t, "2001-01-03", p.Date)
			assert.Empty(t, p.Time)
		}
	}
	assert.Equal(t, []string{"elsewhere"}, whats(open(t, other)))

	require.NoError(t, Sync(ctx, c, nil))
	assert.Equal(t, []string{"claimed"}, whats(open(t, c)))

	bad := plan("ab")
	assert.ErrorIs(t, Sync(ctx, c, []Plan{plan("fine"), bad}), ErrInvalidPlan)
	bad = plan("bad time")
	bad.Time = "9:00"
	assert.ErrorIs(t, Sync(ctx, c, []Plan{bad}), ErrInvalidPlan)
	assert.Equal(t, []string{"claimed"}, whats(open(t, c)))
}

func TestPlanClaims(t *testing.T) {
	ctx := context.Background()
	c := testChat(t)
	require.NoError(t, Sync(ctx, c, []Plan{plan("hike")}))

	var mu sync.Mutex
	var wins []string
	var wg sync.WaitGroup
	for _, token := range []string{"a", "b", "c", "d"} {
		wg.Go(func() {
			claimed, err := ClaimDue(ctx, claimAt, 10, token)
			assert.NoError(t, err)
			mu.Lock()
			defer mu.Unlock()
			for range claimed {
				wins = append(wins, token)
			}
		})
	}
	wg.Wait()
	require.Len(t, wins, 1)
	token := wins[0]
	p := open(t, c)[0]
	after := claimAt.Add(20 * time.Hour)

	ok, err := Take(ctx, p, "someone-else", after)
	require.NoError(t, err)
	assert.False(t, ok)
	ok, err = Take(ctx, p, token, after)
	require.NoError(t, err)
	require.True(t, ok)
	got := open(t, c)
	require.Len(t, got, 1)
	assert.Equal(t, models.ChatPlanAfter, got[0].Next)
	assert.True(t, got[0].DueAt.Equal(after))

	// Telegram surely sent nothing: the line before is due again.
	ok, err = Untake(ctx, p, claimAt)
	require.NoError(t, err)
	require.True(t, ok)
	got = open(t, c)
	assert.Equal(t, models.ChatPlanBefore, got[0].Next)
	assert.True(t, got[0].DueAt.Equal(claimAt))

	claimed, err := ClaimDue(ctx, claimAt, 10, "r")
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.NoError(t, Release(ctx, claimed[0].ID, "r", claimAt, true))
	claimed, err = ClaimDue(ctx, claimAt, 10, "s")
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	n, err := ReleaseStale(ctx, claimAt)
	require.NoError(t, err)
	assert.Zero(t, n, "a fresh claim is not stale")
	n, err = ReleaseStale(ctx, claimAt.Add(time.Minute))
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)

	claimed, err = ClaimDue(ctx, claimAt, 10, "u")
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	ok, err = Take(ctx, claimed[0], "u", after)
	require.NoError(t, err)
	require.True(t, ok)
	claimed, err = ClaimDue(ctx, after, 10, "v")
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	ok, err = Take(ctx, claimed[0], "v", time.Time{})
	require.NoError(t, err)
	require.True(t, ok)
	assert.Empty(t, open(t, c), "the line after ends the plan")
	ok, err = Untake(ctx, claimed[0], after)
	require.NoError(t, err)
	require.True(t, ok)
	got = open(t, c)
	require.Len(t, got, 1)
	assert.Equal(t, claimed[0].ID, got[0].ID)

	claimed, err = ClaimDue(ctx, after, 10, "w")
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.NoError(t, Drop(ctx, claimed[0].ID, "other"))
	assert.Len(t, open(t, c), 1)
	require.NoError(t, Drop(ctx, claimed[0].ID, "w"))
	assert.Empty(t, open(t, c))
	_, err = ClaimDue(ctx, after, 10, "")
	assert.ErrorIs(t, err, ErrInvalidToken)
}

func TestPlanDeleteMember(t *testing.T) {
	ctx := context.Background()
	c, other := testChat(t), testChat(t)
	alone := plan("alone")
	alone.Sources, alone.Messages = []int64{1}, []int64{20}
	require.NoError(t, Sync(ctx, c, []Plan{plan("shared"), alone}))
	require.NoError(t, Sync(ctx, other, []Plan{alone}))

	n, err := DeleteMember(ctx, c, 1)
	require.NoError(t, err)
	assert.Equal(t, int64(2), n)
	got := open(t, c)
	require.Equal(t, []string{"shared"}, whats(got))
	assert.Equal(t, []int64{2}, got[0].Sources)
	assert.Len(t, open(t, other), 1)

	n, err = DeleteMessages(ctx, c, 999)
	require.NoError(t, err)
	assert.Zero(t, n)
	n, err = DeleteMessages(ctx, c, 11)
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)
	assert.Empty(t, open(t, c))

	require.NoError(t, DeleteChat(ctx, other))
	assert.Empty(t, open(t, other))
}

// TestPlanSyncKeepsATakenLine: the writer's list was read before the worker took the line before the plan.
func TestPlanSyncKeepsATakenLine(t *testing.T) {
	ctx := context.Background()
	c := testChat(t)
	require.NoError(t, Sync(ctx, c, []Plan{plan("hike")}))
	read := open(t, c)
	claimed, err := ClaimDue(ctx, claimAt, 10, "a")
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	after := claimAt.Add(20 * time.Hour)
	ok, err := Take(ctx, claimed[0], "a", after)
	require.NoError(t, err)
	require.True(t, ok)

	read[0].What = "hike to the lake"
	require.NoError(t, Sync(ctx, c, read))
	got := open(t, c)
	require.Len(t, got, 1)
	assert.Equal(t, "hike to the lake", got[0].What)
	assert.Equal(t, models.ChatPlanAfter, got[0].Next, "the line before was sent")
	assert.True(t, got[0].DueAt.Equal(after), "due %v", got[0].DueAt)
	again, err := ClaimDue(ctx, claimAt, 10, "b")
	require.NoError(t, err)
	assert.Empty(t, again, "the line before would go out twice")

	// A moved plan takes the caller's next line.
	read[0].Date = "2001-01-09"
	require.NoError(t, Sync(ctx, c, read))
	got = open(t, c)
	assert.Equal(t, models.ChatPlanBefore, got[0].Next)
	assert.True(t, got[0].DueAt.Equal(read[0].DueAt))
}

// TestPlanSyncTakeDuringSync: ClaimDue and Take do not take the chat's lock, so one can commit between
// Sync's read and its update. A callback applies a take's effect there, on Sync's own connection.
func TestPlanSyncTakeDuringSync(t *testing.T) {
	ctx := context.Background()
	c := testChat(t)
	require.NoError(t, Sync(ctx, c, []Plan{plan("hike")}))
	read := open(t, c)
	after := claimAt.Add(20 * time.Hour)

	taken := false
	const name = "groupplan_test:take"
	require.NoError(t, db.DB.Callback().Update().Before("gorm:update").Register(name, func(tx *gorm.DB) {
		if taken || tx.Statement.Table != "chat_plans" {
			return
		}
		taken = true
		require.NoError(t, tx.Session(&gorm.Session{NewDB: true}).Exec(
			"UPDATE chat_plans SET next = ?, due_at = ?, attempts = 2 WHERE chat_id = ?", models.ChatPlanAfter, after, c).Error)
	}))
	t.Cleanup(func() { require.NoError(t, db.DB.Callback().Update().Remove(name)) })

	read[0].What = "hike to the lake"
	require.NoError(t, Sync(ctx, c, read))
	require.True(t, taken, "the take was not applied")
	var row models.ChatPlan
	require.NoError(t, db.DB.Where("chat_id = ?", c).Take(&row).Error)
	assert.Equal(t, "hike to the lake", row.What)
	assert.Equal(t, models.ChatPlanAfter, row.Next, "the line before was sent")
	assert.True(t, row.DueAt.Equal(after), "due %v", row.DueAt)
	assert.Equal(t, 2, row.Attempts)
}

// A line before a plan loses its place when it waits, a line after does not: it is claimed and read first.
func TestPlanClaimsLinesBeforeFirst(t *testing.T) {
	ctx := context.Background()
	c := testChat(t)
	after := plan("older line after")
	after.Next, after.DueAt = models.ChatPlanAfter, claimAt.Add(-24*time.Hour)
	require.NoError(t, Sync(ctx, c, []Plan{after, plan("newer line before")}))

	claimed, err := ClaimDue(ctx, claimAt, 1, "one")
	require.NoError(t, err)
	assert.Equal(t, []string{"newer line before"}, whats(claimed))
	require.NoError(t, Release(ctx, claimed[0].ID, "one", claimed[0].DueAt, false))

	claimed, err = ClaimDue(ctx, claimAt, 10, "both")
	require.NoError(t, err)
	assert.Equal(t, []string{"newer line before", "older line after"}, whats(claimed))
}
