package presence

import (
	"context"
	"math"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

// RitualCursorStart is the cursor ListRitualChats starts from: every chat ID is above it.
const RitualCursorStart int64 = math.MinInt64

// RitualChat is one group with a daily ritual on: its chat ID and which of the two lines it wants.
type RitualChat struct {
	ChatID  int64
	Morning bool
	Night   bool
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

// ListRitualChats lists, fresh from the database, up to limit groups with a morning or a night line on whose
// chat ID is above afterID, in ascending chat ID order, so a caller pages through every group by passing the
// last chat ID it got (start from RitualCursorStart; a page shorter than limit means it reached the end). It
// reads only the rows the partial index idx_chat_presence_rituals covers and creates nothing.
func ListRitualChats(ctx context.Context, afterID int64, limit int) ([]RitualChat, error) {
	if limit <= 0 {
		return nil, ErrInvalidValue
	}
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "list the chats with a ritual on")
	}
	var rows []models.ChatPresence
	err := db.DB.WithContext(ctx).
		Select("chat_id", "ritual_morning", "ritual_night").
		Where("(ritual_morning OR ritual_night) AND chat_id > ?", afterID).
		Order("chat_id").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrap(err, "list the chats with a ritual on")
	}
	out := make([]RitualChat, 0, len(rows))
	for _, row := range rows {
		out = append(out, RitualChat{ChatID: row.ChatID, Morning: row.RitualMorning, Night: row.RitualNight})
	}
	return out, nil
}
