// Package grouplore stores a group's lore: a short list of lasting facts about the group that is
// written from the group's message log. Every query is keyed by the group's chat ID and nothing here
// reads across groups.
//
// The row is read fresh and never cached, so an admin's Clear is seen by every replica at the next
// read. The table is never exported or imported; a presence reset, or an import that writes the Lore switch
// off, deletes the row (DeleteChatTx), and an import that turns it on from off empties it (ClearTx).
package grouplore

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

const (
	// MaxItems is the most lore items kept for one group.
	MaxItems = 20
	// MaxItemRunes is the longest lore item, in runes.
	MaxItemRunes = 160
)

var errNoDatabase = errors.New("database not initialized")

// Lore is one group's stored lore: the items and the newest log message ID the writer has read.
type Lore struct {
	Items     []string
	LastLogID int64
}

// Normalize cleans a list of lore items: each item has control and format characters dropped and its
// white space collapsed, an item that is empty or longer than MaxItemRunes is dropped, repeats that
// differ only by letter case are dropped, and at most MaxItems are kept, the first ones.
func Normalize(items []string) []string {
	out := make([]string, 0, min(len(items), MaxItems))
	seen := make(map[string]struct{}, len(items))
	for _, raw := range items {
		item := membermem.Clean(raw)
		if item == "" || utf8.RuneCountInString(item) > MaxItemRunes {
			continue
		}
		key := strings.ToLower(item)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, item)
		if len(out) == MaxItems {
			break
		}
	}
	return out
}

// Get returns the group's lore, fresh from the database (Lore{} for a chat with no row). It creates
// nothing and returns its error.
func Get(ctx context.Context, chatID int64) (Lore, error) {
	if db.DB == nil {
		return Lore{}, xenoerrors.Wrap(errNoDatabase, "read group lore")
	}
	var row models.ChatGroupLore
	err := db.DB.WithContext(ctx).Where("chat_id = ?", chatID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Lore{}, nil
	}
	if err != nil {
		return Lore{}, xenoerrors.Wrapf(err, "read the lore of chat %d", chatID)
	}
	return Lore{Items: split(row.Items), LastLogID: row.LastLogID}, nil
}

// ReplaceIf stores items and lastLogID only while the group's stored lore is still exactly the one the
// caller read (expected: Lore{} for no row), and reports whether it wrote. Both the item list and the
// last log ID must match, so an admin's Clear, which raises the last log ID even when the list was
// already empty, is never undone by a run that read the lore before it. The check and the write are one
// transaction with the row locked. An empty list keeps the row with empty items and the new last log ID.
func ReplaceIf(ctx context.Context, chatID int64, expected Lore, items []string, lastLogID int64) (bool, error) {
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "write group lore")
	}
	stored := strings.Join(Normalize(items), "\n")
	want := Normalize(expected.Items)
	applied := false
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row models.ChatGroupLore
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("chat_id = ?", chatID).Take(&row).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if len(want) > 0 || expected.LastLogID != 0 {
				return nil // the lore the caller saw is gone: write nothing
			}
			res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.ChatGroupLore{
				ChatID: chatID, Items: stored, LastLogID: lastLogID, UpdatedAt: time.Now(),
			})
			if res.Error != nil {
				return res.Error
			}
			applied = res.RowsAffected == 1
			return nil
		case err != nil:
			return err
		}
		if row.LastLogID != expected.LastLogID || !slices.Equal(split(row.Items), want) {
			return nil // someone else changed the lore since the caller read it
		}
		res := tx.Model(&models.ChatGroupLore{}).Where("chat_id = ?", chatID).
			Updates(map[string]any{"items": stored, "last_log_id": lastLogID, "updated_at": time.Now()})
		if res.Error != nil {
			return res.Error
		}
		applied = true
		return nil
	})
	if err != nil {
		return false, xenoerrors.Wrapf(err, "write the lore of chat %d", chatID)
	}
	return applied, nil
}

// Clear empties the group's lore with one upsert and raises the stored last log ID to lastLogID (never
// lowers it), so a run that read the lore before the Clear no longer matches and writes nothing.
func Clear(ctx context.Context, chatID int64, lastLogID int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "clear group lore")
	}
	return ClearTx(db.DB.WithContext(ctx), chatID, lastLogID)
}

// ClearTx is Clear inside the caller's transaction (a presence import, review WR-03).
func ClearTx(tx *gorm.DB, chatID int64, lastLogID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "clear group lore")
	}
	now := time.Now()
	err := tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "chat_id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"items":      "",
			"updated_at": now,
			"last_log_id": gorm.Expr("CASE WHEN ? > chat_group_lore.last_log_id THEN ? ELSE chat_group_lore.last_log_id END",
				lastLogID, lastLogID),
		}),
	}).Create(&models.ChatGroupLore{ChatID: chatID, Items: "", LastLogID: lastLogID, UpdatedAt: now}).Error
	if err != nil {
		return xenoerrors.Wrapf(err, "clear the lore of chat %d", chatID)
	}
	return nil
}

// DeleteChat removes the group's lore row.
func DeleteChat(ctx context.Context, chatID int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete group lore")
	}
	return DeleteChatTx(db.DB.WithContext(ctx), chatID)
}

// DeleteChatTx is DeleteChat inside the caller's transaction (a presence reset or import, review WR-03).
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete group lore")
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.ChatGroupLore{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the lore of chat %d", chatID)
	}
	return nil
}

func split(stored string) []string {
	if strings.TrimSpace(stored) == "" {
		return nil
	}
	return Normalize(strings.Split(stored, "\n"))
}
