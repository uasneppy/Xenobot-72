package presence

import (
	"context"
	"math"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

// RitualCursorStart is the cursor ListRitualChats starts from: every chat ID is above it.
const RitualCursorStart int64 = math.MinInt64

// RitualChat is one group with a daily ritual or weekly digest on: its chat ID, switches,
// configured hours/weekday, and dedicated forum thread ID.
type RitualChat struct {
	ChatID        int64
	Morning       bool
	Night         bool
	WeeklyDigest  bool
	MorningHour   int
	NightHour     int
	DigestWeekday int
	DigestHour    int
	ThreadID      int64
}

// SetReactTranslate writes react_translate with a column-targeted upsert and drops the cache key. It turns the
// translate reaction command on or off and never touches another column.
func SetReactTranslate(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.ReactTranslate = on
	return upsertColumns(ctx, row, []string{"react_translate"})
}

// SetReactRemind writes react_remind with a column-targeted upsert and drops the cache key. It turns the remind
// reaction command on or off and never touches another column.
func SetReactRemind(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.ReactRemind = on
	return upsertColumns(ctx, row, []string{"react_remind"})
}

// SetReactHighlight writes react_highlight with a column-targeted upsert and drops the cache key. It turns the
// highlight reaction command on or off and never touches another column.
func SetReactHighlight(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.ReactHighlight = on
	return upsertColumns(ctx, row, []string{"react_highlight"})
}

// SetMediaBanter writes media_banter with a column-targeted upsert and drops the cache key. It turns the sticker
// and GIF answers on or off and never touches another column.
func SetMediaBanter(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.MediaBanter = on
	return upsertColumns(ctx, row, []string{"media_banter"})
}

// SetRitualMorning writes ritual_morning with a column-targeted upsert and drops the cache key. It turns the
// daily morning line on or off and never touches another column.
func SetRitualMorning(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.RitualMorning = on
	return upsertColumns(ctx, row, []string{"ritual_morning"})
}

// SetRitualNight writes ritual_night with a column-targeted upsert and drops the cache key. It turns the daily
// night line on or off and never touches another column.
func SetRitualNight(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.RitualNight = on
	return upsertColumns(ctx, row, []string{"ritual_night"})
}

// SetRitualMorningHour writes ritual_morning_hour, refusing values outside [5, 12] before any write.
func SetRitualMorningHour(ctx context.Context, chatID int64, hour int, by int64) error {
	if !ValidRitualMorningHour(hour) {
		return ErrInvalidValue
	}
	row := defaultRow(chatID, by)
	row.RitualMorningHour = int16(hour) // #nosec G115 -- validated as 5 to 12
	return upsertColumns(ctx, row, []string{"ritual_morning_hour"})
}

// SetRitualNightHour writes ritual_night_hour, refusing values outside [18, 23] before any write.
func SetRitualNightHour(ctx context.Context, chatID int64, hour int, by int64) error {
	if !ValidRitualNightHour(hour) {
		return ErrInvalidValue
	}
	row := defaultRow(chatID, by)
	row.RitualNightHour = int16(hour) // #nosec G115 -- validated as 18 to 23
	return upsertColumns(ctx, row, []string{"ritual_night_hour"})
}

// SetRitualThreadID writes ritual_thread_id, refusing negative values before any write.
func SetRitualThreadID(ctx context.Context, chatID, threadID, by int64) error {
	if !ValidRitualThreadID(threadID) {
		return ErrInvalidValue
	}
	row := defaultRow(chatID, by)
	row.RitualThreadID = threadID
	return upsertColumns(ctx, row, []string{"ritual_thread_id"})
}

// ClearRitualThreadIf resets ritual_thread_id to 0 (General) only while it still equals threadID, in one conditional
// statement, and reports whether a row changed. A caller whose post found its topic gone uses it, so a /setritual that
// bound another topic in the meantime is never undone. A threadID of 0 or less changes nothing.
func ClearRitualThreadIf(ctx context.Context, chatID, threadID int64) (bool, error) {
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "clear the ritual topic")
	}
	if threadID <= 0 {
		return false, nil
	}
	res := db.DB.WithContext(ctx).Model(&models.ChatPresence{}).
		Where("chat_id = ? AND ritual_thread_id = ?", chatID, threadID).
		Updates(map[string]any{"ritual_thread_id": 0, "updated_at": time.Now().UTC()})
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "clear the ritual topic of chat %d", chatID)
	}
	if res.RowsAffected == 0 {
		return false, nil
	}
	cache.DeleteCache(CacheKey(chatID))
	return true, nil
}

// SetWeeklyDigest writes weekly_digest with a column-targeted upsert and drops the cache key.
func SetWeeklyDigest(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.WeeklyDigest = on
	return upsertColumns(ctx, row, []string{"weekly_digest"})
}

// SetDigestWeekday writes digest_weekday, refusing values outside [0, 6] before any write.
func SetDigestWeekday(ctx context.Context, chatID int64, weekday int, by int64) error {
	if !ValidDigestWeekday(weekday) {
		return ErrInvalidValue
	}
	row := defaultRow(chatID, by)
	row.DigestWeekday = int16(weekday) // #nosec G115 -- validated as 0 to 6
	return upsertColumns(ctx, row, []string{"digest_weekday"})
}

// SetDigestHour writes digest_hour, refusing values outside {9, 12, 18, 20, 21} before any write.
func SetDigestHour(ctx context.Context, chatID int64, hour int, by int64) error {
	if !IsValidDigestHour(hour) {
		return ErrInvalidValue
	}
	row := defaultRow(chatID, by)
	row.DigestHour = int16(hour) // #nosec G115 -- validated in ValidDigestHours
	return upsertColumns(ctx, row, []string{"digest_hour"})
}

// ListRitualChats lists, fresh from the database, up to limit groups with a morning line, a night line, or
// Weekly Facility Digest on whose chat ID is above afterID, in ascending chat ID order, so a caller pages
// through every group by passing the last chat ID it got (start from RitualCursorStart; a page shorter than
// limit means it reached the end). It reads only the rows the partial index idx_chat_presence_rituals covers
// and creates nothing.
func ListRitualChats(ctx context.Context, afterID int64, limit int) ([]RitualChat, error) {
	if limit <= 0 {
		return nil, ErrInvalidValue
	}
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "list the chats with a ritual on")
	}
	var rows []models.ChatPresence
	err := db.DB.WithContext(ctx).
		Select("chat_id", "ritual_morning", "ritual_night", "weekly_digest", "ritual_morning_hour", "ritual_night_hour", "digest_weekday", "digest_hour", "ritual_thread_id").
		Where("(ritual_morning OR ritual_night OR weekly_digest) AND chat_id > ?", afterID).
		Order("chat_id").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrap(err, "list the chats with a ritual on")
	}
	out := make([]RitualChat, 0, len(rows))
	for _, row := range rows {
		out = append(out, RitualChat{
			ChatID:        row.ChatID,
			Morning:       row.RitualMorning,
			Night:         row.RitualNight,
			WeeklyDigest:  row.WeeklyDigest,
			MorningHour:   normalizeRitualMorningHour(int(row.RitualMorningHour)),
			NightHour:     normalizeRitualNightHour(int(row.RitualNightHour)),
			DigestWeekday: normalizeDigestWeekday(int(row.DigestWeekday)),
			DigestHour:    normalizeDigestHour(int(row.DigestHour)),
			ThreadID:      normalizeRitualThreadID(row.RitualThreadID),
		})
	}
	return out, nil
}
