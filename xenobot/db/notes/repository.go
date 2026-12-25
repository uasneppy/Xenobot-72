package notes

import (
	"context"
	"errors"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func getNotesSettings(chatID int64) *models.NotesSettings {
	return getNotesSettingsContext(context.Background(), chatID)
}

func getNotesSettingsContext(ctx context.Context, chatID int64) *models.NotesSettings {
	settingsVal, err := cache.GetFromCacheOrLoad(ctx, cache.CacheKey("notes_settings", chatID), cache.CacheTTLNotesSettings, func(ctx context.Context) (models.NotesSettings, error) {
		noteSrc := &models.NotesSettings{}
		err := db.GetRecordContext(ctx, noteSrc, models.NotesSettings{ChatId: chatID})
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if !db.ChatExistsContext(ctx, chatID) {
				log.Debugf("[Database][getNotesSettings]: Chat %d doesn't exist, returning default settings", chatID)
				return models.NotesSettings{ChatId: chatID, Private: false}, nil
			}

			noteSrc = &models.NotesSettings{ChatId: chatID, Private: false}
			err := db.CreateRecordContext(ctx, noteSrc)
			if err != nil {
				log.Errorf("[Database][getNotesSettings]: %d - %v", chatID, err)
			}
		} else if err != nil {
			// Returned, never cached (DB-05): a cached default would post a group's private notes
			// publicly for the cache's whole TTL.
			return models.NotesSettings{}, err
		}
		return *noteSrc, nil
	})
	if err != nil {
		// Unknown fails toward private: a note is sent behind the private button rather than posted
		// in the group when the switch cannot be read (DB-05).
		log.Errorf("[Database][getNotesSettings]: cache load error %d - %v", chatID, err)
		return &models.NotesSettings{ChatId: chatID, Private: true}
	}
	return &settingsVal
}

func GetNotes(chatID int64) *models.NotesSettings {
	return getNotesSettings(chatID)
}

func GetNote(chatID int64, keyword string) (noteSrc *models.Notes) {
	noteSrc = &models.Notes{}
	err := db.GetRecord(noteSrc, models.Notes{ChatId: chatID, NoteName: keyword})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	} else if err != nil {
		log.Errorf("[Database] GetNote: %v - %d", err, chatID)
		return nil
	}

	return
}

type cachedNoteInfo struct {
	ID        uint
	Name      string
	AdminOnly bool
}

// NoteListEntry is one note of a chat's list: its row ID and its name. A value cached by an
// earlier build has no ID and reads as ID 0 until the notes_list key is dropped or expires.
type NoteListEntry struct {
	ID   uint
	Name string
}

func notesListCacheKey(chatID int64) string {
	return cache.CacheKey("notes_list", chatID)
}

func invalidateNotesCache(chatID int64) {
	cache.DeleteCache(notesListCacheKey(chatID))
}

func GetNotesList(chatID int64, admin bool) []string {
	return GetNotesListContext(context.Background(), chatID, admin)
}

func GetNotesListContext(ctx context.Context, chatID int64, admin bool) []string {
	entries := GetNotesListEntriesContext(ctx, chatID, admin)
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name)
	}
	return out
}

// GetNotesListEntriesContext is GetNotesListContext with each note's row ID beside its name, read
// through the same notes_list cache key; admin-only notes are left out unless admin is true.
func GetNotesListEntriesContext(ctx context.Context, chatID int64, admin bool) []NoteListEntry {
	cacheKey := notesListCacheKey(chatID)
	entries, err := cache.GetFromCacheOrLoad(ctx, cacheKey, cache.CacheTTLNotesList, func(ctx context.Context) ([]cachedNoteInfo, error) {
		var notes []*models.Notes
		if err := db.GetRecordsContext(ctx, &notes, models.Notes{ChatId: chatID}); err != nil {
			return nil, err
		}
		infos := make([]cachedNoteInfo, 0, len(notes))
		for _, n := range notes {
			infos = append(infos, cachedNoteInfo{ID: n.ID, Name: n.NoteName, AdminOnly: n.AdminOnly})
		}
		return infos, nil
	})
	if err != nil {
		return nil
	}
	out := make([]NoteListEntry, 0, len(entries))
	for _, e := range entries {
		if admin || !e.AdminOnly {
			out = append(out, NoteListEntry{ID: e.ID, Name: e.Name})
		}
	}
	return out
}

// DoesNoteExists reports whether the chat has a note with exactly this name. A failed read is logged and
// reads as false, which is the behaviour the callers that cannot refuse rely on; use NoteExistsContext where
// the error matters.
func DoesNoteExists(chatID int64, noteName string) bool {
	exists, err := NoteExistsContext(context.Background(), chatID, noteName)
	if err != nil {
		return false
	}
	return exists
}

// NoteExistsContext reports whether the chat has a note with exactly this name and returns the database
// error instead of hiding it. It creates nothing and uses no cache.
func NoteExistsContext(ctx context.Context, chatID int64, noteName string) (bool, error) {
	var note models.Notes
	err := db.DB.WithContext(ctx).Where("chat_id = ? AND note_name = ?", chatID, noteName).Take(&note).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		log.Errorf("[Database] NoteExistsContext: %v - %d", err, chatID)
		return false, err
	}
	return true, nil
}

// AddNote stores a note and reports only the error; a name the chat already has is left as it is.
func AddNote(chatID int64, noteName, replyText, fileID string, buttons models.ButtonArray, filtType int, pvtOnly, grpOnly, adminOnly, webPrev, isProtected, noNotif bool) error {
	_, err := AddNoteContext(context.Background(), chatID, noteName, replyText, fileID, buttons, filtType, pvtOnly, grpOnly, adminOnly, webPrev, isProtected, noNotif)
	return err
}

// AddNoteContext stores a note and reports whether a row was inserted: a name the chat already has (the unique
// key is chat and name) inserts nothing and is not an error, so a caller can tell a stored note from one that
// lost a race. The chat's note list cache is dropped only when a row was inserted.
func AddNoteContext(ctx context.Context, chatID int64, noteName, replyText, fileID string, buttons models.ButtonArray, filtType int, pvtOnly, grpOnly, adminOnly, webPrev, isProtected, noNotif bool) (inserted bool, err error) {
	now := time.Now().UTC()
	noterc := map[string]any{
		"chat_id":      chatID,
		"note_name":    noteName,
		"note_content": replyText,
		"msg_type":     filtType,
		"file_id":      fileID,
		"buttons":      buttons,
		"admin_only":   adminOnly,
		"private_only": pvtOnly,
		"group_only":   grpOnly,
		"web_preview":  webPrev,
		"is_protected": isProtected,
		"no_notif":     noNotif,
		"created_at":   now,
		"updated_at":   now,
	}

	result := db.DB.WithContext(ctx).Model(&models.Notes{}).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "chat_id"}, {Name: "note_name"}},
		DoNothing: true,
	}).Create(noterc)
	if result.Error != nil {
		log.Errorf("[Database][AddNote]: %d - %v", chatID, result.Error)
		return false, result.Error
	}
	if result.RowsAffected > 0 {
		invalidateNotesCache(chatID)
		return true, nil
	}
	return false, nil
}

func UpdateNote(chatID int64, noteName, replyText, fileID string, buttons models.ButtonArray, filtType int, pvtOnly, grpOnly, adminOnly, webPrev, isProtected, noNotif bool) (bool, error) {
	result := db.DB.Model(&models.Notes{}).
		Where("chat_id = ? AND note_name = ?", chatID, noteName).
		Updates(map[string]any{
			"note_content": replyText,
			"msg_type":     filtType,
			"file_id":      fileID,
			"buttons":      buttons,
			"admin_only":   adminOnly,
			"private_only": pvtOnly,
			"group_only":   grpOnly,
			"web_preview":  webPrev,
			"is_protected": isProtected,
			"no_notif":     noNotif,
			"updated_at":   time.Now().UTC(),
		})
	if result.Error != nil {
		log.Errorf("[Database][UpdateNote]: %d - %v", chatID, result.Error)
		return false, result.Error
	}
	if result.RowsAffected > 0 {
		invalidateNotesCache(chatID)
	}
	return result.RowsAffected > 0, nil
}

// RemoveNote deletes the chat's note with exactly this name.
func RemoveNote(chatID int64, noteName string) error {
	return RemoveNoteContext(context.Background(), chatID, noteName)
}

// RemoveNoteContext deletes the chat's note with exactly this name and drops the chat's note list cache when a
// row went. A name that is not stored is not an error.
func RemoveNoteContext(ctx context.Context, chatID int64, noteName string) error {
	result := db.DB.WithContext(ctx).Where("chat_id = ? AND note_name = ?", chatID, noteName).Delete(&models.Notes{})
	if result.Error != nil {
		log.Errorf("[Database][RemoveNote]: %d - %v", chatID, result.Error)
		return result.Error
	}
	if result.RowsAffected > 0 {
		invalidateNotesCache(chatID)
	}
	return nil
}

// ListNoteEntriesFresh reads the chat's note rows (ID, name and the admin-only flag) with one query, oldest
// first. It is fresh, chat-scoped and uncached, returns its error, and never touches notes_settings: it
// creates nothing and fills no notes_list entry.
func ListNoteEntriesFresh(ctx context.Context, chatID int64) ([]models.Notes, error) {
	var rows []models.Notes
	err := db.DB.WithContext(ctx).Select("id", "note_name", "admin_only").Where("chat_id = ?", chatID).Order("id").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// GetNoteEntryFresh reads one note row by its ID, only when it belongs to the chat: a missing ID and the ID
// of another chat's row both return nil and a nil error. It is fresh, chat-scoped and uncached, returns its
// read error, and never touches notes_settings.
func GetNoteEntryFresh(ctx context.Context, chatID, id int64) (*models.Notes, error) {
	var row models.Notes
	err := db.DB.WithContext(ctx).Where("id = ? AND chat_id = ?", id, chatID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// MaxNotes is the most notes a chat may hold before a new one is refused. A chat that already has more
// keeps them all.
const MaxNotes = 500

// CountNotesFresh returns how many notes the chat has and the database error instead of hiding it. It is
// fresh and uncached, and never touches notes_settings.
func CountNotesFresh(ctx context.Context, chatID int64) (int64, error) {
	var n int64
	err := db.DB.WithContext(ctx).Model(&models.Notes{}).Where("chat_id = ?", chatID).Count(&n).Error
	if err != nil {
		log.Errorf("[Database][CountNotesFresh]: %d - %v", chatID, err)
		return 0, err
	}
	return n, nil
}

// RemoveNoteByID deletes one note by its ID, only when it belongs to the chat, in one conditional statement,
// and returns the stored name of the row that went. A missing ID and the ID of another chat's row delete
// nothing and return removed false. The chat's notes_list cache is dropped only when a row went, and
// notes_settings is never touched.
func RemoveNoteByID(ctx context.Context, chatID, id int64) (name string, removed bool, err error) {
	var rows []models.Notes
	result := db.DB.WithContext(ctx).Clauses(clause.Returning{}).Where("id = ? AND chat_id = ?", id, chatID).Delete(&rows)
	if result.Error != nil {
		log.Errorf("[Database][RemoveNoteByID]: %d - %v", chatID, result.Error)
		return "", false, result.Error
	}
	if len(rows) != 1 {
		return "", false, nil
	}
	invalidateNotesCache(chatID)
	return rows[0].NoteName, true, nil
}

func RemoveAllNotes(chatID int64) error {
	err := db.DB.Where("chat_id = ?", chatID).Delete(&models.Notes{}).Error
	if err != nil {
		log.Errorf("[Database][RemoveAllNotes]: %d - %v", chatID, err)
		return err
	}
	invalidateNotesCache(chatID)
	return nil
}

func ensureNotesSettingsRecord(chatID int64) error {
	noteSrc := &models.NotesSettings{}
	err := db.GetRecord(noteSrc, models.NotesSettings{ChatId: chatID})
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if err := chats.EnsureChatInDb(chatID, ""); err != nil {
		return err
	}
	return db.CreateRecord(&models.NotesSettings{ChatId: chatID, Private: false})
}

func TooglePrivateNote(chatID int64, pref bool) error {
	if err := ensureNotesSettingsRecord(chatID); err != nil {
		log.Errorf("[Database][TooglePrivateNote]: ensure settings %d - %v", chatID, err)
		return err
	}
	err := db.UpdateRecordWithZeroValues(
		&models.NotesSettings{},
		models.NotesSettings{ChatId: chatID},
		map[string]any{"private": pref},
	)
	if err != nil {
		log.Errorf("[Database][TooglePrivateNote]: %d - %v", chatID, err)
		return err
	}

	cache.DeleteCache(cache.CacheKey("notes_settings", chatID))
	return nil
}

func LoadNotesStats() (notesNum, notesUsingChats int64) {
	err := db.DB.Model(&models.Notes{}).Count(&notesNum).Error
	if err != nil {
		log.Errorf("[Database] LoadNotesStats (notes): %v", err)
		return 0, 0
	}

	err = db.DB.Model(&models.Notes{}).Distinct("chat_id").Count(&notesUsingChats).Error
	if err != nil {
		log.Errorf("[Database] LoadNotesStats (chats): %v", err)
		return notesNum, 0
	}

	return
}
