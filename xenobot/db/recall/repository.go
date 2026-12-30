// Package recall stores the embedding chunks of a group's message log (chat_recall_chunks,
// Phase 50). Every query is chat-scoped and read fresh. The embedding is a packed
// models.Vector; similarity is computed by the caller in Go over Candidates.
package recall

import (
	"context"
	"errors"
	"slices"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

const (
	// Dim is the embedding length every stored vector must have (or be empty while pending).
	Dim = 768
	// MaxCandidates caps one newest-first candidate scan.
	MaxCandidates = 2000
	// MaxTextRunes is the longest chunk text stored.
	MaxTextRunes = 1200
)

var (
	errNoDatabase   = errors.New("database not initialized")
	ErrInvalidChunk = errors.New("recall: invalid chunk")
)

// Chunk is one stored log chunk. ChatID is the scope argument of every call, not a field.
type Chunk struct {
	ID         int64
	ThreadID   int64
	FirstMsgID int64
	LastMsgID  int64
	MsgIDs     []int64
	UserIDs    []int64
	Text       string
	Embedding  models.Vector
	// CreatedAt is when the chunk's last message was written (when it was stored, for an unknown time); the
	// 90-day sweep counts from it.
	CreatedAt time.Time
}

func validate(c Chunk) error {
	if c.FirstMsgID <= 0 || c.LastMsgID < c.FirstMsgID {
		return ErrInvalidChunk
	}
	if c.Text == "" || utf8.RuneCountInString(c.Text) > MaxTextRunes {
		return ErrInvalidChunk
	}
	if len(c.Embedding) != 0 && len(c.Embedding) != Dim {
		return ErrInvalidChunk
	}
	return nil
}

// Insert stores one chunk. A chunk whose range another writer already stored inserts
// nothing and returns the existing row's ID with inserted false.
func Insert(ctx context.Context, chatID int64, c Chunk) (int64, bool, error) {
	if err := validate(c); err != nil {
		return 0, false, err
	}
	if db.DB == nil {
		return 0, false, xenoerrors.Wrap(errNoDatabase, "store recall chunk")
	}
	written, now := c.CreatedAt.UTC(), time.Now().UTC()
	if c.CreatedAt.IsZero() || written.After(now) {
		written = now
	}
	row := models.ChatRecallChunk{
		ChatID:     chatID,
		ThreadID:   c.ThreadID,
		FirstMsgID: c.FirstMsgID,
		LastMsgID:  c.LastMsgID,
		MsgIDs:     models.Int64Array(c.MsgIDs),
		UserIDs:    models.Int64Array(c.UserIDs),
		Text:       c.Text,
		Embedding:  c.Embedding,
		CreatedAt:  written,
	}
	res := db.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "chat_id"}, {Name: "thread_id"}, {Name: "first_msg_id"}, {Name: "last_msg_id"}},
		DoNothing: true,
	}).Create(&row)
	if res.Error != nil {
		return 0, false, xenoerrors.Wrapf(res.Error, "store the recall chunk of chat %d", chatID)
	}
	if res.RowsAffected == 1 {
		return row.ID, true, nil
	}
	var existing models.ChatRecallChunk
	err := db.DB.WithContext(ctx).
		Where("chat_id = ? AND thread_id = ? AND first_msg_id = ? AND last_msg_id = ?", chatID, c.ThreadID, c.FirstMsgID, c.LastMsgID).
		Take(&existing).Error
	if err != nil {
		return 0, false, xenoerrors.Wrapf(err, "read the stored recall chunk of chat %d", chatID)
	}
	return existing.ID, false, nil
}

// NewestLastID returns the greatest stored last message ID of one topic, 0 for none.
func NewestLastID(ctx context.Context, chatID, threadID int64) (int64, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "read newest recall chunk")
	}
	var last int64
	err := db.DB.WithContext(ctx).Model(&models.ChatRecallChunk{}).
		Where("chat_id = ? AND thread_id = ?", chatID, threadID).
		Select("COALESCE(MAX(last_msg_id), 0)").Scan(&last).Error
	if err != nil {
		return 0, xenoerrors.Wrapf(err, "read the newest recall chunk of chat %d thread %d", chatID, threadID)
	}
	return last, nil
}

// Candidates returns the chat's newest chunks first, at most limit (clamped to MaxCandidates).
func Candidates(ctx context.Context, chatID int64, limit int) ([]Chunk, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read recall chunks")
	}
	if limit <= 0 || limit > MaxCandidates {
		limit = MaxCandidates
	}
	var rows []models.ChatRecallChunk
	err := db.DB.WithContext(ctx).
		Where("chat_id = ?", chatID).
		Order("id DESC").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the recall chunks of chat %d", chatID)
	}
	out := make([]Chunk, 0, len(rows))
	for _, r := range rows {
		out = append(out, chunkOf(r))
	}
	return out, nil
}

func chunkOf(r models.ChatRecallChunk) Chunk {
	return Chunk{
		ID: r.ID, ThreadID: r.ThreadID, FirstMsgID: r.FirstMsgID, LastMsgID: r.LastMsgID,
		MsgIDs: []int64(r.MsgIDs), UserIDs: []int64(r.UserIDs), Text: r.Text,
		Embedding: r.Embedding, CreatedAt: r.CreatedAt,
	}
}

// Holding returns the chat's chunks that carry messageID, without their embeddings.
func Holding(ctx context.Context, chatID, messageID int64) ([]Chunk, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read recall chunks")
	}
	var rows []models.ChatRecallChunk
	err := db.DB.WithContext(ctx).Select("id", "msg_ids", "text").
		Where("chat_id = ? AND first_msg_id <= ? AND last_msg_id >= ?", chatID, messageID, messageID).
		Find(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the recall chunks of chat %d", chatID)
	}
	out := make([]Chunk, 0, len(rows))
	for _, r := range rows {
		if c := chunkOf(r); slices.Contains(c.MsgIDs, messageID) {
			out = append(out, c)
		}
	}
	return out, nil
}

// ReplaceText writes a chunk's new text while it still holds old, keeping the embedding. It reports
// whether it wrote; a chunk that changed or went away meanwhile is left alone.
func ReplaceText(ctx context.Context, chatID, id int64, old, text string) (bool, error) {
	if text == "" || utf8.RuneCountInString(text) > MaxTextRunes {
		return false, ErrInvalidChunk
	}
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "update recall chunk")
	}
	res := db.DB.WithContext(ctx).Model(&models.ChatRecallChunk{}).
		Where("chat_id = ? AND id = ? AND text = ?", chatID, id, old).Update("text", text)
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "update the recall chunk %d of chat %d", id, chatID)
	}
	return res.RowsAffected == 1, nil
}

// DeleteByID removes one chunk of the chat.
func DeleteByID(ctx context.Context, chatID, id int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete recall chunk")
	}
	if err := db.DB.WithContext(ctx).Where("chat_id = ? AND id = ?", chatID, id).Delete(&models.ChatRecallChunk{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the recall chunk %d of chat %d", id, chatID)
	}
	return nil
}

// DeleteByUser removes every chunk holding userID (the whole chunk, P50-04) and returns how
// many rows went. The ID lists are JSON text, so the holding rows are picked in Go inside
// one transaction.
func DeleteByUser(ctx context.Context, chatID, userID int64) (int64, error) {
	return deleteHolding(ctx, chatID, everyChunk, func(c Chunk) bool { return slices.Contains(c.UserIDs, userID) })
}

// DeleteByMessage removes every chunk holding messageID and returns how many rows went.
func DeleteByMessage(ctx context.Context, chatID, messageID int64) (int64, error) {
	return DeleteByMessages(ctx, chatID, messageID)
}

// DeleteByMessages removes every chunk holding one of the messages and returns how many rows went. It
// reads only the chunks whose range the messages' own range meets.
func DeleteByMessages(ctx context.Context, chatID int64, messageIDs ...int64) (int64, error) {
	if len(messageIDs) == 0 {
		return 0, nil
	}
	low, high := slices.Min(messageIDs), slices.Max(messageIDs)
	meets := func(tx *gorm.DB) *gorm.DB { return tx.Where("last_msg_id >= ? AND first_msg_id <= ?", low, high) }
	return deleteHolding(ctx, chatID, meets, func(c Chunk) bool {
		return slices.ContainsFunc(c.MsgIDs, func(id int64) bool { return slices.Contains(messageIDs, id) })
	})
}

func everyChunk(tx *gorm.DB) *gorm.DB { return tx }

func deleteHolding(ctx context.Context, chatID int64, scope func(*gorm.DB) *gorm.DB, holds func(Chunk) bool) (int64, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "delete recall chunks")
	}
	var removed int64
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []models.ChatRecallChunk
		// Only the ID lists decide a deletion: the text and the 3 KB embedding stay in the database.
		if err := tx.Scopes(scope).Select("id", "msg_ids", "user_ids").Where("chat_id = ?", chatID).Find(&rows).Error; err != nil {
			return err
		}
		ids := make([]int64, 0, len(rows))
		for _, r := range rows {
			if holds(chunkOf(r)) {
				ids = append(ids, r.ID)
			}
		}
		if len(ids) == 0 {
			return nil
		}
		res := tx.Where("chat_id = ? AND id IN ?", chatID, ids).Delete(&models.ChatRecallChunk{})
		if res.Error != nil {
			return res.Error
		}
		removed = res.RowsAffected
		return nil
	})
	if err != nil {
		return 0, xenoerrors.Wrapf(err, "delete the recall chunks of chat %d", chatID)
	}
	return removed, nil
}

// DeleteExpiredBefore removes every chunk created before cutoff, across all chats (the
// 90-day sweep), and returns how many rows went.
func DeleteExpiredBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "delete expired recall chunks")
	}
	res := db.DB.WithContext(ctx).Where("created_at < ?", cutoff).Delete(&models.ChatRecallChunk{})
	if res.Error != nil {
		return 0, xenoerrors.Wrap(res.Error, "delete the expired recall chunks")
	}
	return res.RowsAffected, nil
}

// DeleteChat removes every recall chunk of chatID.
func DeleteChat(ctx context.Context, chatID int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete chat recall chunks")
	}
	return DeleteChatTx(db.DB.WithContext(ctx), chatID)
}

// DeleteChatTx is DeleteChat inside the caller's transaction.
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete chat recall chunks")
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.ChatRecallChunk{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the recall chunks of chat %d", chatID)
	}
	return nil
}
