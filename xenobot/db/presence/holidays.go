package presence

import (
	"context"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/holidays"
)

// HolidayChat is one group with Holidays on and a country set: its chat ID, the country and the forum topic the
// greeting goes to (0 is General).
type HolidayChat struct {
	ChatID   int64
	Country  string
	ThreadID int64
}

// normalizeHolidayCountry reads a code the holiday table does not know as no country.
func normalizeHolidayCountry(code string) string {
	if holidays.Valid(code) {
		return code
	}
	return ""
}

// SetHolidaysEnabled writes holidays_enabled with one column-targeted upsert and drops the cache key.
func SetHolidaysEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.HolidaysEnabled = on
	return upsertColumns(ctx, row, []string{"holidays_enabled"})
}

// SetHolidayCountry writes holiday_country, refusing a code the holiday table does not know before any write.
func SetHolidayCountry(ctx context.Context, chatID int64, code string, by int64) error {
	if !holidays.Valid(code) {
		return ErrInvalidValue
	}
	row := defaultRow(chatID, by)
	row.HolidayCountry = code
	return upsertColumns(ctx, row, []string{"holiday_country"})
}

// ListHolidayChats lists, fresh from the database, up to limit groups with Holidays on and a known country whose
// chat ID is above afterID, in ascending chat ID order, paged as ListBirthdayChats is.
func ListHolidayChats(ctx context.Context, afterID int64, limit int) ([]HolidayChat, error) {
	if limit <= 0 {
		return nil, ErrInvalidValue
	}
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "list the chats with holidays on")
	}
	var rows []models.ChatPresence
	err := db.DB.WithContext(ctx).
		Select("chat_id", "holiday_country", "ritual_thread_id").
		Where("holidays_enabled AND holiday_country IN ? AND chat_id > ?", holidays.Countries, afterID).
		Order("chat_id").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrap(err, "list the chats with holidays on")
	}
	out := make([]HolidayChat, 0, len(rows))
	for _, row := range rows {
		out = append(out, HolidayChat{
			ChatID:   row.ChatID,
			Country:  row.HolidayCountry,
			ThreadID: normalizeRitualThreadID(row.RitualThreadID),
		})
	}
	return out, nil
}
