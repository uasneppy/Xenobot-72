// Package birthdays stores the birthdays of the Birthdays community feature (Phase 47).
package birthdays

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

var (
	// ErrInvalidDate is returned, before any write, for a month and day that do not exist.
	ErrInvalidDate = errors.New("birthdays: invalid date")
	// ErrInvalidValue is returned, before any statement, for an argument that cannot be used.
	ErrInvalidValue = errors.New("birthdays: invalid value")
	errNotYet       = errors.New("birthdays: not implemented")
)

// Birthday is one member's stored birthday.
type Birthday struct {
	ChatID, UserID  int64
	Month, Day      int
	LastGreetedYear int
}

// ValidDate reports whether month and day name a date that exists in some year.
func ValidDate(month, day int) bool { return false }

// Set stores the birthday.
func Set(ctx context.Context, chatID, userID int64, month, day int) error { return errNotYet }

// Get reads one member's birthday.
func Get(ctx context.Context, chatID, userID int64) (Birthday, bool, error) {
	return Birthday{}, false, errNotYet
}

// Delete removes one member's birthday.
func Delete(ctx context.Context, chatID, userID int64) (bool, error) { return false, errNotYet }

// DeleteChat removes a chat's birthdays.
func DeleteChat(ctx context.Context, chatID int64) error { return errNotYet }

// DeleteChatTx removes a chat's birthdays inside tx.
func DeleteChatTx(tx *gorm.DB, chatID int64) error { return errNotYet }

// ListDue lists the members to greet on a date.
func ListDue(ctx context.Context, chatID int64, month, day int, includeFeb29 bool, year, limit int) ([]Birthday, error) {
	return nil, errNotYet
}

// ClaimYear claims a member's greeting for a year.
func ClaimYear(ctx context.Context, chatID, userID int64, year int) (bool, error) {
	return false, errNotYet
}

// ReleaseYear gives a claim back.
func ReleaseYear(ctx context.Context, chatID, userID int64, year, previous int) (bool, error) {
	return false, errNotYet
}
