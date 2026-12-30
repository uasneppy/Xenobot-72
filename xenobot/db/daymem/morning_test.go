//go:build testtools

package daymem

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOfferMorning(t *testing.T) {
	ctx := context.Background()
	chatID := testChat(t)
	closeDay(t, chatID, "2026-12-01", 10, Point{Text: "too old", Fit: true})
	closeDay(t, chatID, "2026-12-03", 20, Point{Text: "older", Fit: true})
	closeDay(t, chatID, "2026-12-04", 30,
		Point{Text: "newest fit", Fit: true, About: []int64{5}, Sources: []int64{6}, Messages: []int64{7}},
		Point{Text: "awkward"})
	addNotes(t, chatID, "2026-12-05", 40, 5, Point{Text: "still running", Fit: true})

	got, ok, err := OfferMorning(ctx, chatID, "2026-12-02")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "newest fit", got.Text)
	assert.Equal(t, []int64{5}, got.About)
	assert.Equal(t, []int64{6}, got.Sources)
	assert.Equal(t, []int64{7}, got.Messages)

	next, ok, err := OfferMorning(ctx, chatID, "2026-12-02")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "older", next.Text)
	_, ok, err = OfferMorning(ctx, chatID, "2026-12-02")
	require.NoError(t, err)
	assert.False(t, ok, "nothing fit, unoffered and recent is left")

	require.NoError(t, ReturnMorning(ctx, chatID+1, got.ID), "another chat's ID returns nothing")
	_, ok, err = OfferMorning(ctx, chatID, "2026-12-02")
	require.NoError(t, err)
	assert.False(t, ok)
	require.NoError(t, ReturnMorning(ctx, chatID, got.ID))
	again, ok, err := OfferMorning(ctx, chatID, "2026-12-02")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, got.ID, again.ID)

	_, _, err = OfferMorning(ctx, chatID, "yesterday")
	assert.ErrorIs(t, err, ErrInvalidEntry)
}

// Several replicas ask at once: one point goes to one of them.
func TestOfferMorningOneWinner(t *testing.T) {
	chatID := testChat(t)
	closeDay(t, chatID, "2026-12-04", 10, Point{Text: "the only one", Fit: true})
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ok, err := OfferMorning(context.Background(), chatID, "2026-12-01")
			assert.NoError(t, err)
			if ok {
				mu.Lock()
				won++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	assert.Equal(t, 1, won)
}
