//go:build testtools

package aiusage

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func freshChat(t *testing.T) int64 {
	t.Helper()
	id := -time.Now().UnixNano()
	t.Cleanup(func() {
		require.NoError(t, db.DB.Where("chat_id = ?", id).Delete(&models.ChatAIUsage{}).Error)
	})
	return id
}

// TestAIUsageAdd: each Add adds to the row of its chat, day, lane and provider, also from two
// replicas at once, and Sum returns the totals since a day.
func TestAIUsageAdd(t *testing.T) {
	ctx := context.Background()
	chat := freshChat(t)
	today := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	yesterday := today.AddDate(0, 0, -1)
	row := Row{ChatID: chat, Lane: LaneConversation, Provider: "anthropic", Calls: 1, Input: 100, Output: 10, CacheRead: 5, CacheWrite: 2}

	require.NoError(t, Add(ctx, yesterday, []Row{row}))
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, Add(ctx, today, []Row{row, {ChatID: chat, Lane: LaneEmbed, Provider: "google", Calls: 3, Input: 7}}))
		}()
	}
	wg.Wait()

	got, err := Sum(ctx, chat, yesterday)
	require.NoError(t, err)
	assert.Equal(t, []Row{
		{ChatID: chat, Lane: LaneConversation, Provider: "anthropic", Calls: 3, Input: 300, Output: 30, CacheRead: 15, CacheWrite: 6},
		{ChatID: chat, Lane: LaneEmbed, Provider: "google", Calls: 6, Input: 14},
	}, got)

	got, err = Sum(ctx, chat, today)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.EqualValues(t, 2, got[0].Calls, "yesterday is before since")

	got, err = Sum(ctx, freshChat(t), yesterday)
	require.NoError(t, err)
	assert.Empty(t, got)
	require.NoError(t, Add(ctx, today, nil), "nothing to add is no write")
}

// TestAIUsageDeleteOlderThan: only days before the cutoff's day go, in batches.
func TestAIUsageDeleteOlderThan(t *testing.T) {
	ctx := context.Background()
	chat := freshChat(t)
	cutoff := time.Date(2001, 3, 10, 12, 0, 0, 0, time.UTC)
	for _, days := range []int{-3, -2, -1, 0} {
		require.NoError(t, Add(ctx, cutoff.AddDate(0, 0, days), []Row{{ChatID: chat, Lane: LaneBrief, Provider: "google", Calls: 1}}))
	}
	n, err := DeleteOlderThan(ctx, cutoff, 2)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
	n, err = DeleteOlderThan(ctx, cutoff, 100)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	got, err := Sum(ctx, chat, cutoff.AddDate(-1, 0, 0))
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.EqualValues(t, 1, got[0].Calls, "the cutoff's own day stays")
}

// TestLanesListsEveryConstant: the list Lanes holds each Lane constant once.
func TestLanesListsEveryConstant(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "lanes.go", nil, 0)
	require.NoError(t, err)
	var want []string
	ast.Inspect(file, func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok && strings.HasPrefix(spec.Names[0].Name, "Lane") && spec.Names[0].Name != "Lanes" {
			value, err := strconv.Unquote(spec.Values[0].(*ast.BasicLit).Value)
			require.NoError(t, err)
			want = append(want, value)
		}
		return true
	})
	assert.ElementsMatch(t, want, Lanes)
}
