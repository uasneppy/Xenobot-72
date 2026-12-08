package presence

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// The stickers and GIFs a group's admins add (chat_presence_media, Phase 39). The list is read fresh, never
// cached (it is at most MaxMedia rows, read only by a banter job and the Settings page), never exported,
// imported or copied, and a presence reset deletes it (DeleteMediaChatTx). No error or log line built here
// carries a file ID.

const (
	// MaxMedia is the most stickers and GIFs one group keeps. It is a soft cap: AddMedia counts and inserts in one
	// transaction, so two concurrent adds can pass it by one.
	MaxMedia = 10
	// MediaKindSticker is a regular sticker; MediaKindGIF is an animation.
	MediaKindSticker = models.ChatPresenceMediaSticker
	MediaKindGIF     = models.ChatPresenceMediaGIF
	// MaxMediaFileIDLen bounds a stored file ID; MaxMediaUniqueIDLen bounds a file_unique_id.
	MaxMediaFileIDLen   = 255
	MaxMediaUniqueIDLen = 64
	// MaxMediaLabelRunes is how much of a sticker's emoji the label keeps.
	MaxMediaLabelRunes = 16
)

// MediaAddResult is the outcome of AddMedia.
type MediaAddResult int

const (
	// MediaAdded means a new item was stored.
	MediaAdded MediaAddResult = iota
	// MediaDuplicate means the group already has an item with that file_unique_id.
	MediaDuplicate
	// MediaFull means the group already has MaxMedia items.
	MediaFull
)

// MediaItem is one item to store: its kind (MediaKindSticker or MediaKindGIF), the file ID this bot received,
// the file_unique_id (the duplicate key), the label (a sticker's emoji, empty for a GIF) and the admin who
// added it.
type MediaItem struct {
	Kind         string
	FileID       string
	FileUniqueID string
	Label        string
	AddedBy      int64
}

// CleanMediaLabel strips control/format/private-use characters, collapses whitespace, enforces the
// 16-rune cap on ChatPresenceMedia.Label, and scrubs wording blocked by lexical policy.
func CleanMediaLabel(raw string) string {
	cleaned := membermem.Clean(raw)
	if cleaned == "" {
		return ""
	}
	if utf8.RuneCountInString(cleaned) > MaxMediaLabelRunes {
		cleaned = strings.TrimSpace(string([]rune(cleaned)[:MaxMediaLabelRunes]))
	}
	if lexguard.Check(cleaned).Blocked {
		return ""
	}
	return cleaned
}

// validMediaItem checks an item and returns it with its label cleaned and cut to MaxMediaLabelRunes runes.
func validMediaItem(chatID int64, it MediaItem) (MediaItem, bool) {
	it.Label = CleanMediaLabel(it.Label)
	switch {
	case chatID >= 0:
		return it, false
	case it.Kind != MediaKindSticker && it.Kind != MediaKindGIF:
		return it, false
	case it.FileID == "", utf8.RuneCountInString(it.FileID) > MaxMediaFileIDLen:
		return it, false
	case it.FileUniqueID == "", utf8.RuneCountInString(it.FileUniqueID) > MaxMediaUniqueIDLen:
		return it, false
	}
	return it, true
}

// ListMedia returns the group's items in the order they were added (by ID), fresh from the database. A group
// with none gets an empty list; nothing is created.
func ListMedia(ctx context.Context, chatID int64) ([]models.ChatPresenceMedia, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "list the presence media")
	}
	var rows []models.ChatPresenceMedia
	if err := db.DB.WithContext(ctx).Where("chat_id = ?", chatID).Order("id").Find(&rows).Error; err != nil {
		return nil, xenoerrors.Wrapf(err, "list the presence media of chat %d", chatID)
	}
	return rows, nil
}

// AddMedia stores one item. In one transaction it counts the group's items (MediaFull at MaxMedia) and then
// inserts with ON CONFLICT DO NOTHING on (chat_id, file_unique_id), so a repeat is MediaDuplicate and never
// overwrites. An item that cannot be stored (a chat ID that is not negative, an unknown kind, an empty or
// over-long file ID or file_unique_id) is ErrInvalidValue with nothing written.
func AddMedia(ctx context.Context, chatID int64, item MediaItem) (MediaAddResult, error) {
	item, ok := validMediaItem(chatID, item)
	if !ok {
		return MediaAdded, ErrInvalidValue
	}
	if db.DB == nil {
		return MediaAdded, xenoerrors.Wrap(errNoDatabase, "add a presence media item")
	}
	result := MediaAdded
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n int64
		if err := tx.Model(&models.ChatPresenceMedia{}).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
			return err
		}
		if n >= MaxMedia {
			result = MediaFull
			return nil
		}
		row := models.ChatPresenceMedia{
			ChatID: chatID, Kind: item.Kind, FileID: item.FileID, FileUniqueID: item.FileUniqueID,
			Label: item.Label, AddedBy: item.AddedBy, CreatedAt: time.Now().UTC().Truncate(time.Second),
		}
		insert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		if insert.Error != nil {
			return insert.Error
		}
		if insert.RowsAffected == 0 {
			result = MediaDuplicate
		}
		return nil
	})
	if err != nil {
		return MediaAdded, xenoerrors.Wrapf(err, "add a presence media item in chat %d", chatID)
	}
	return result, nil
}

// DeleteMediaByID deletes the item with that ID only when it belongs to chatID, so an ID of another group
// deletes nothing, and reports whether a row went. A second delete of the same ID is false with no error.
func DeleteMediaByID(ctx context.Context, chatID, id int64) (bool, error) {
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "delete a presence media item")
	}
	res := db.DB.WithContext(ctx).Where("id = ? AND chat_id = ?", id, chatID).Delete(&models.ChatPresenceMedia{})
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "delete a presence media item of chat %d", chatID)
	}
	return res.RowsAffected > 0, nil
}

// SetMediaLabel updates the label of item id only when it belongs to chatID, cleaning it via
// CleanMediaLabel so cross-chat item IDs never mutate another group's media row.
func SetMediaLabel(ctx context.Context, chatID, id int64, label string) (bool, error) {
	if chatID >= 0 || id <= 0 {
		return false, ErrInvalidValue
	}
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "update presence media label")
	}
	cleaned := CleanMediaLabel(label)
	res := db.DB.WithContext(ctx).Model(&models.ChatPresenceMedia{}).
		Where("chat_id = ? AND id = ?", chatID, id).
		Update("label", cleaned)
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "update a presence media label of chat %d", chatID)
	}
	return res.RowsAffected > 0, nil
}

// DeleteMediaChat deletes every item of one group.
func DeleteMediaChat(ctx context.Context, chatID int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete the presence media of a chat")
	}
	return DeleteMediaChatTx(db.DB.WithContext(ctx), chatID)
}

// DeleteMediaChatTx is DeleteMediaChat inside the caller's transaction (a presence reset).
func DeleteMediaChatTx(tx *gorm.DB, chatID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete the presence media of a chat")
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.ChatPresenceMedia{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the presence media of chat %d", chatID)
	}
	return nil
}
