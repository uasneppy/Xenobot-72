// Package milestones stores the member-count milestone high-water mark of the Milestones feature (Phase 47).
package milestones

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// ErrInvalidValue is returned, before any statement, for an argument that cannot be used.
var (
	ErrInvalidValue = errors.New("milestones: invalid value")
	errNotYet       = errors.New("milestones: not implemented")
)

// Outcome is what Observe did.
type Outcome int

// The outcomes of Observe.
const (
	Baseline Outcome = iota
	Crossed
	Unchanged
)

// Result is the answer of Observe.
type Result struct {
	Outcome  Outcome
	Previous int64
}

// For returns the largest milestone at or below count.
func For(count int64) int64 { return -1 }

// Observe records a milestone.
func Observe(ctx context.Context, chatID, milestone int64, now time.Time) (Result, error) {
	return Result{}, errNotYet
}

// Release gives a crossing back.
func Release(ctx context.Context, chatID, milestone, previous int64) (bool, error) {
	return false, errNotYet
}

// Get reads the high-water mark.
func Get(ctx context.Context, chatID int64) (int64, bool, error) { return 0, false, errNotYet }

// DeleteChat removes a chat's mark.
func DeleteChat(ctx context.Context, chatID int64) error { return errNotYet }

// DeleteChatTx removes a chat's mark inside tx.
func DeleteChatTx(tx *gorm.DB, chatID int64) error { return errNotYet }
