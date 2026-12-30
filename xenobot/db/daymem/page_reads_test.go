//go:build testtools

package daymem

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The reads of the Days page and of /memories run queries of their own, so they are held here, where they
// also run on PostgreSQL.
func TestPageReads(t *testing.T) {
	ctx := context.Background()
	chatID := testChat(t)
	closeDay(t, chatID, "2026-12-21", 1, Point{Text: "d21"})
	closeDay(t, chatID, "2026-12-23", 3, Point{Text: "d23"})

	page, total, err := Shown(ctx, chatID, 1, 1)
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	require.Len(t, page, 1)
	assert.Equal(t, "2026-12-21", page[0].Date)

	day, found, err := Get(ctx, chatID, page[0].ID)
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, day.Points, 1)
	dayID, found, err := PointDay(ctx, chatID, day.Points[0].ID)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, day.ID, dayID)

	member := int64(4242)
	require.NoError(t, SetOptOut(ctx, chatID, member, true))
	t.Cleanup(func() { assert.NoError(t, SetOptOut(ctx, chatID, member, false)) })
	chats, err := OptedOutChats(ctx, member)
	require.NoError(t, err)
	assert.Contains(t, chats, chatID)
}
