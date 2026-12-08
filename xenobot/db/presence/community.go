package presence

import (
	"context"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

const (
	// DefaultBirthdayHour is the hour of the birthday greeting in the group's zone when none is set.
	DefaultBirthdayHour = 9
	// MinBirthdayHour and MaxBirthdayHour bound the configurable birthday greeting hour.
	MinBirthdayHour = 6
	MaxBirthdayHour = 12
)

// BirthdayChat is one group with Birthdays on: its chat ID, the hour of its greeting in its own zone and the
// forum topic the community posts go to (0 is General).
type BirthdayChat struct {
	ChatID   int64
	Hour     int
	ThreadID int64
}

// ValidBirthdayHour reports whether h is within [MinBirthdayHour, MaxBirthdayHour].
func ValidBirthdayHour(h int) bool {
	return h >= MinBirthdayHour && h <= MaxBirthdayHour
}

// normalizeBirthdayHour reads anything outside 6..12, a stored 0 included, as the default hour.
func normalizeBirthdayHour(h int) int {
	if ValidBirthdayHour(h) {
		return h
	}
	return DefaultBirthdayHour
}

// SetBirthdaysEnabled writes birthdays_enabled with one column-targeted upsert and drops the cache key.
func SetBirthdaysEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.BirthdaysEnabled = on
	return upsertColumns(ctx, row, []string{"birthdays_enabled"})
}

// SetMilestonesEnabled writes milestones_enabled with one column-targeted upsert and drops the cache key.
func SetMilestonesEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.MilestonesEnabled = on
	return upsertColumns(ctx, row, []string{"milestones_enabled"})
}

// SetWelcomeBackEnabled writes welcome_back_enabled with one column-targeted upsert and drops the cache key.
func SetWelcomeBackEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.WelcomeBackEnabled = on
	return upsertColumns(ctx, row, []string{"welcome_back_enabled"})
}

// SetBirthdayHour writes birthday_hour, refusing a value outside [6, 12] before any write.
func SetBirthdayHour(ctx context.Context, chatID int64, hour int, by int64) error {
	if !ValidBirthdayHour(hour) {
		return ErrInvalidValue
	}
	row := defaultRow(chatID, by)
	row.BirthdayHour = int16(hour) // #nosec G115 -- validated as 6 to 12
	return upsertColumns(ctx, row, []string{"birthday_hour"})
}

// ListBirthdayChats lists, fresh from the database, up to limit groups with Birthdays on whose chat ID is
// above afterID, in ascending chat ID order, so a caller pages through every group by passing the last chat
// ID it got (start from RitualCursorStart; a page shorter than limit means it reached the end). It reads only
// the rows the partial index idx_chat_presence_birthdays covers and creates nothing.
func ListBirthdayChats(ctx context.Context, afterID int64, limit int) ([]BirthdayChat, error) {
	if limit <= 0 {
		return nil, ErrInvalidValue
	}
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "list the chats with birthdays on")
	}
	var rows []models.ChatPresence
	err := db.DB.WithContext(ctx).
		Select("chat_id", "birthday_hour", "ritual_thread_id").
		Where("birthdays_enabled AND chat_id > ?", afterID).
		Order("chat_id").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrap(err, "list the chats with birthdays on")
	}
	out := make([]BirthdayChat, 0, len(rows))
	for _, row := range rows {
		out = append(out, BirthdayChat{
			ChatID:   row.ChatID,
			Hour:     normalizeBirthdayHour(int(row.BirthdayHour)),
			ThreadID: normalizeRitualThreadID(row.RitualThreadID),
		})
	}
	return out, nil
}
