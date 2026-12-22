// Package lorebook stores admin-written keyword lorebook entries (chat_lorebook).
// Reads go through the skipLocal Redis cache key chat_lorebook:<chat>, dropped on every write.
package lorebook

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

const (
	// MaxEntries is the most lorebook entries kept per group.
	MaxEntries = 50
	// MaxTitleRunes bounds an entry's title.
	MaxTitleRunes = 40
	// MaxKeys bounds primary and secondary keys separately per entry.
	MaxKeys = 10
	// MinKeyRunes and MaxKeyRunes bound a single key phrase.
	MinKeyRunes = 2
	MaxKeyRunes = 40
	// MaxContentRunes bounds an entry's reference text.
	MaxContentRunes = 1000
	// MinChancePct, MaxChancePct and DefaultChancePct bound trigger probability.
	MinChancePct     = 1
	MaxChancePct     = 100
	DefaultChancePct = 100
	// MaxTiming bounds Sticky, Cooldown and Delay in topic messages.
	MaxTiming = 50

	// LogicAny, LogicAll and LogicNotAny are the secondary-key matching modes.
	LogicAny    = 0
	LogicAll    = 1
	LogicNotAny = 2

	cacheTTL = cache.DefaultCacheTTL
)

var (
	errNoDatabase = errors.New("database not initialized")
	// ErrInvalidEntry is returned when any lorebook field falls outside its allowed shape or bounds.
	ErrInvalidEntry = errors.New("lorebook: invalid entry")
	// ErrLexicalViolation wraps ErrInvalidEntry when text contains prohibited wording.
	ErrLexicalViolation = fmt.Errorf("%w: prohibited wording", ErrInvalidEntry)
	// ErrDuplicateTitle is returned when Update tries to rename an entry to another entry's title.
	ErrDuplicateTitle = errors.New("lorebook: duplicate title")
)

// AddResult is the outcome of Add.
type AddResult int

const (
	// Added means the new entry was stored.
	Added AddResult = iota
	// Duplicate means the group already has an entry with that title (case-insensitive).
	Duplicate
	// Full means the group already has MaxEntries entries.
	Full
	// Unclaimed means AddClaimed's claim said there is nothing to add; nothing was stored.
	Unclaimed
)

// Entry is one admin-written lorebook entry.
type Entry struct {
	ID            int64    `msgpack:"id"`
	Title         string   `msgpack:"t"`
	Keys          []string `msgpack:"k"`
	SecondaryKeys []string `msgpack:"sk"`
	Logic         int      `msgpack:"lg"`
	ChancePct     int      `msgpack:"ch"`
	Sticky        int      `msgpack:"st"`
	Cooldown      int      `msgpack:"cd"`
	Delay         int      `msgpack:"dl"`
	Content       string   `msgpack:"c"`
	Always        bool     `msgpack:"al"`
	Enabled       bool     `msgpack:"en"`
	UpdatedUnix   int64    `msgpack:"u"`
}

// Book is a chat's cached lorebook: the ordered entries and whether any enabled entry uses timing.
type Book struct {
	Entries  []Entry `msgpack:"e"`
	HasTimed bool    `msgpack:"ht"`
}

// CacheKey returns the skipLocal cache key for a chat's lorebook.
func CacheKey(chatID int64) string {
	return cache.CacheKey("chat_lorebook", chatID)
}

// Normalize cleans and validates all fields of e, splitting comma-separated key strings,
// lower-casing and case-insensitively deduping keys, and refusing any out-of-range value.
func Normalize(e Entry) (Entry, error) {
	e.Title = membermem.Clean(e.Title)
	if n := utf8.RuneCountInString(e.Title); n < 1 || n > MaxTitleRunes {
		return Entry{}, ErrInvalidEntry
	}
	if lexguard.Check(e.Title).Blocked {
		return Entry{}, ErrLexicalViolation
	}

	e.Content = membermem.Clean(e.Content)
	if n := utf8.RuneCountInString(e.Content); n < 1 || n > MaxContentRunes {
		return Entry{}, ErrInvalidEntry
	}
	if lexguard.Check(e.Content).Blocked {
		return Entry{}, ErrLexicalViolation
	}

	keys, err := normalizeKeys(e.Keys)
	if err != nil {
		return Entry{}, err
	}
	e.Keys = keys

	skeys, err := normalizeKeys(e.SecondaryKeys)
	if err != nil {
		return Entry{}, err
	}
	e.SecondaryKeys = skeys

	if e.Logic < LogicAny || e.Logic > LogicNotAny {
		return Entry{}, ErrInvalidEntry
	}
	if e.ChancePct < MinChancePct || e.ChancePct > MaxChancePct {
		return Entry{}, ErrInvalidEntry
	}
	if e.Sticky < 0 || e.Sticky > MaxTiming || e.Cooldown < 0 || e.Cooldown > MaxTiming || e.Delay < 0 || e.Delay > MaxTiming {
		return Entry{}, ErrInvalidEntry
	}
	return e, nil
}

func normalizeKeys(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var out []string
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		if strings.ContainsAny(item, "\n\r") {
			return nil, ErrInvalidEntry
		}
		for _, part := range strings.Split(item, ",") {
			k := strings.ToLower(membermem.Clean(part))
			if k == "" {
				continue
			}
			if n := utf8.RuneCountInString(k); n < MinKeyRunes || n > MaxKeyRunes {
				return nil, ErrInvalidEntry
			}
			if lexguard.Check(k).Blocked {
				return nil, ErrLexicalViolation
			}
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
			out = append(out, k)
			if len(out) > MaxKeys {
				return nil, ErrInvalidEntry
			}
		}
	}
	return out, nil
}

func computeHasTimed(entries []Entry) bool {
	for _, e := range entries {
		if e.Enabled && (e.Sticky > 0 || e.Cooldown > 0 || e.Delay > 0) {
			return true
		}
	}
	return false
}

func normalizeBook(b Book) Book {
	for i := range b.Entries {
		if b.Entries[i].ChancePct <= 0 {
			b.Entries[i].ChancePct = DefaultChancePct
		}
	}
	b.HasTimed = computeHasTimed(b.Entries)
	return b
}

// Get returns chatID's lorebook through the skipLocal Redis cache. It creates nothing.
func Get(ctx context.Context, chatID int64) (Book, error) {
	b, err := cache.GetFromCacheOrLoad(ctx, CacheKey(chatID), cacheTTL, func(ctx context.Context) (Book, error) {
		return GetFresh(ctx, chatID)
	})
	if err != nil {
		return Book{}, err
	}
	return normalizeBook(b), nil
}

// GetFresh reads chatID's lorebook directly from the database, ordered by ID.
func GetFresh(ctx context.Context, chatID int64) (Book, error) {
	if db.DB == nil {
		return Book{}, xenoerrors.Wrap(errNoDatabase, "read lorebook")
	}
	var rows []models.ChatLorebookEntry
	if err := db.DB.WithContext(ctx).Where("chat_id = ?", chatID).Order("id").Find(&rows).Error; err != nil {
		return Book{}, xenoerrors.Wrapf(err, "read lorebook of chat %d", chatID)
	}
	entries := make([]Entry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, entryFromModel(row))
	}
	return normalizeBook(Book{Entries: entries}), nil
}

// EntryByID reads one lorebook entry by ID only when it belongs to chatID. Missing or foreign
// entries return (nil, nil).
func EntryByID(ctx context.Context, chatID, id int64) (*Entry, error) {
	if id <= 0 {
		return nil, nil
	}
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read lorebook entry")
	}
	var row models.ChatLorebookEntry
	err := db.DB.WithContext(ctx).Where("id = ? AND chat_id = ?", id, chatID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read lorebook entry %d of chat %d", id, chatID)
	}
	entry := entryFromModel(row)
	return &entry, nil
}

// Count returns the number of lorebook entries stored for chatID, fresh from the database.
func Count(ctx context.Context, chatID int64) (int, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "count lorebook entries")
	}
	var n int64
	if err := db.DB.WithContext(ctx).Model(&models.ChatLorebookEntry{}).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
		return 0, xenoerrors.Wrapf(err, "count lorebook entries of chat %d", chatID)
	}
	return int(n), nil
}

// Add validates and inserts one lorebook entry in a single transaction, enforcing MaxEntries and
// case-insensitive title uniqueness, and drops the cache key when an entry is stored.
func Add(ctx context.Context, chatID int64, e Entry, by int64) (AddResult, error) {
	return AddClaimed(ctx, chatID, e, by, nil)
}

// errClaimedDuplicate rolls back a claim whose entry could not be inserted after all.
var errClaimedDuplicate = errors.New("lorebook: duplicate title")

// AddClaimed is Add that also runs claim in the same transaction once the title and the cap allow the entry
// (nil claims nothing), so a source row is removed and the entry is stored together or neither is. A claim
// that answers false stores nothing (Unclaimed): another caller took the source first.
func AddClaimed(ctx context.Context, chatID int64, e Entry, by int64, claim func(tx *gorm.DB) (bool, error)) (AddResult, error) {
	norm, err := Normalize(e)
	if err != nil {
		return Added, err
	}
	if db.DB == nil {
		return Added, xenoerrors.Wrap(errNoDatabase, "add lorebook entry")
	}
	result := Added
	unlock := lockChatWrites()
	defer unlock()
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockChat(tx, chatID); err != nil {
			return err
		}
		var titles []string
		if err := tx.Model(&models.ChatLorebookEntry{}).Where("chat_id = ?", chatID).Pluck("title", &titles).Error; err != nil {
			return err
		}
		for _, t := range titles {
			if strings.EqualFold(t, norm.Title) {
				result = Duplicate
				return nil
			}
		}
		if len(titles) >= MaxEntries {
			result = Full
			return nil
		}
		if claim != nil {
			claimed, err := claim(tx)
			if err != nil {
				return err
			}
			if !claimed {
				result = Unclaimed
				return nil
			}
		}
		row := modelFromEntry(chatID, norm, by, time.Now().UTC())
		insert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		if insert.Error != nil {
			return insert.Error
		}
		if insert.RowsAffected == 0 {
			if claim != nil {
				return errClaimedDuplicate
			}
			result = Duplicate
		}
		return nil
	})
	if errors.Is(err, errClaimedDuplicate) {
		return Duplicate, nil
	}
	if err != nil {
		return Added, xenoerrors.Wrapf(err, "add lorebook entry in chat %d", chatID)
	}
	if result == Added {
		cache.DeleteCache(CacheKey(chatID))
	}
	return result, nil
}

// Update validates e and updates the matching row belonging to chatID. A missing or foreign ID
// writes nothing and returns (false, nil).
func Update(ctx context.Context, chatID int64, e Entry, by int64) (bool, error) {
	if e.ID <= 0 {
		return false, ErrInvalidEntry
	}
	return Modify(ctx, chatID, e.ID, by, func(cur *Entry) bool {
		id := cur.ID
		*cur = e
		cur.ID = id
		return true
	})
}

// Modify reads entry id of chatID inside one locked transaction, lets mutate change it, validates the result and
// writes it back, so two admins changing two fields of one entry never lose each other's change. A missing or
// foreign ID writes nothing and returns (false, nil); a mutate that returns false is ErrInvalidEntry.
func Modify(ctx context.Context, chatID, id, by int64, mutate func(*Entry) bool) (bool, error) {
	if id <= 0 || mutate == nil {
		return false, ErrInvalidEntry
	}
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "update lorebook entry")
	}
	updated := false
	unlock := lockChatWrites()
	defer unlock()
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockChat(tx, chatID); err != nil {
			return err
		}
		var existing models.ChatLorebookEntry
		err := tx.Where("id = ? AND chat_id = ?", id, chatID).Take(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		entry := entryFromModel(existing)
		if !mutate(&entry) {
			return ErrInvalidEntry
		}
		entry.ID = id
		norm, err := Normalize(entry)
		if err != nil {
			return err
		}
		var otherTitles []string
		if err := tx.Model(&models.ChatLorebookEntry{}).
			Where("chat_id = ? AND id <> ?", chatID, id).
			Pluck("title", &otherTitles).Error; err != nil {
			return err
		}
		for _, t := range otherTitles {
			if strings.EqualFold(t, norm.Title) {
				return ErrDuplicateTitle
			}
		}
		res := tx.Model(&models.ChatLorebookEntry{}).
			Where("id = ? AND chat_id = ?", id, chatID).
			Updates(map[string]any{
				"title":          norm.Title,
				"keys":           strings.Join(norm.Keys, ","),
				"secondary_keys": strings.Join(norm.SecondaryKeys, ","),
				"logic":          int16(norm.Logic), // #nosec G115 -- validated 0..2
				"content":        norm.Content,
				"always":         norm.Always,
				"chance_pct":     int16(norm.ChancePct), // #nosec G115 -- validated 1..100
				"sticky":         int16(norm.Sticky),    // #nosec G115 -- validated 0..50
				"cooldown":       int16(norm.Cooldown),  // #nosec G115 -- validated 0..50
				"delay":          int16(norm.Delay),     // #nosec G115 -- validated 0..50
				"enabled":        norm.Enabled,
				"updated_at":     time.Now().UTC(),
			})
		if res.Error != nil {
			return res.Error
		}
		updated = res.RowsAffected > 0
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrDuplicateTitle) || errors.Is(err, ErrInvalidEntry) {
			return false, err
		}
		return false, xenoerrors.Wrapf(err, "update lorebook entry %d of chat %d", id, chatID)
	}
	if updated {
		cache.DeleteCache(CacheKey(chatID))
	}
	return updated, nil
}

// nonPostgresWriteMu serializes Add and Modify on non-Postgres drivers (SQLite in unit tests), where
// pg_advisory_xact_lock is unavailable.
var nonPostgresWriteMu sync.Mutex

func lockChatWrites() func() {
	if db.DB != nil && db.DB.Name() != "postgres" {
		nonPostgresWriteMu.Lock()
		return nonPostgresWriteMu.Unlock
	}
	return func() {}
}

// lockChat serializes the title and cap checks of one chat's lorebook writes on PostgreSQL: without it two
// concurrent adds both pass the checks and store a duplicate title or a 51st entry.
func lockChat(tx *gorm.DB, chatID int64) error {
	if tx.Name() != "postgres" {
		return nil
	}
	return tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", fmt.Sprintf("xenobot:chat_lorebook:%d", chatID)).Error
}

// DeleteByID deletes entry id only when it belongs to chatID, dropping the cache when deleted.
func DeleteByID(ctx context.Context, chatID, id int64) (bool, error) {
	if id <= 0 {
		return false, nil
	}
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "delete lorebook entry")
	}
	res := db.DB.WithContext(ctx).Where("id = ? AND chat_id = ?", id, chatID).Delete(&models.ChatLorebookEntry{})
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "delete lorebook entry %d of chat %d", id, chatID)
	}
	if res.RowsAffected > 0 {
		cache.DeleteCache(CacheKey(chatID))
		return true, nil
	}
	return false, nil
}

// DeleteChat removes every lorebook entry of chatID and drops the cache key.
func DeleteChat(ctx context.Context, chatID int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete chat lorebook")
	}
	if err := DeleteChatTx(db.DB.WithContext(ctx), chatID); err != nil {
		return err
	}
	cache.DeleteCache(CacheKey(chatID))
	return nil
}

// DeleteChatTx is DeleteChat inside the caller's transaction. The caller must drop CacheKey(chatID)
// after the transaction commits.
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete chat lorebook")
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.ChatLorebookEntry{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete lorebook of chat %d", chatID)
	}
	return nil
}

// ReplaceAllTx replaces all lorebook entries of chatID inside tx, normalizing each entry, keeping
// the first occurrence of a title (case-insensitive) up to MaxEntries, and counting skipped items.
// The caller must drop CacheKey(chatID) after the transaction commits.
func ReplaceAllTx(tx *gorm.DB, chatID int64, entries []Entry, by int64) (skipped int, err error) {
	if tx == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "replace chat lorebook")
	}
	if err := DeleteChatTx(tx, chatID); err != nil {
		return 0, err
	}
	seen := make(map[string]struct{}, len(entries))
	kept := 0
	now := time.Now().UTC()
	for _, raw := range entries {
		norm, normErr := Normalize(raw)
		if normErr != nil {
			skipped++
			continue
		}
		key := strings.ToLower(norm.Title)
		if _, dup := seen[key]; dup {
			skipped++
			continue
		}
		if kept >= MaxEntries {
			skipped++
			continue
		}
		seen[key] = struct{}{}
		row := modelFromEntry(chatID, norm, by, now)
		if err := tx.Create(&row).Error; err != nil {
			return 0, xenoerrors.Wrapf(err, "import lorebook entry for chat %d", chatID)
		}
		kept++
	}
	return skipped, nil
}

func modelFromEntry(chatID int64, norm Entry, by int64, now time.Time) models.ChatLorebookEntry {
	return models.ChatLorebookEntry{
		ChatID:        chatID,
		Title:         norm.Title,
		Keys:          strings.Join(norm.Keys, ","),
		SecondaryKeys: strings.Join(norm.SecondaryKeys, ","),
		Logic:         int16(norm.Logic), // #nosec G115 -- validated 0..2
		Content:       norm.Content,
		Always:        norm.Always,
		ChancePct:     int16(norm.ChancePct), // #nosec G115 -- validated 1..100
		Sticky:        int16(norm.Sticky),    // #nosec G115 -- validated 0..50
		Cooldown:      int16(norm.Cooldown),  // #nosec G115 -- validated 0..50
		Delay:         int16(norm.Delay),     // #nosec G115 -- validated 0..50
		Enabled:       norm.Enabled,
		CreatedBy:     by,
		UpdatedAt:     now,
	}
}

func entryFromModel(row models.ChatLorebookEntry) Entry {
	return Entry{
		ID:            row.ID,
		Title:         row.Title,
		Keys:          splitStoredKeys(row.Keys),
		SecondaryKeys: splitStoredKeys(row.SecondaryKeys),
		Logic:         int(row.Logic),
		ChancePct:     int(row.ChancePct),
		Sticky:        int(row.Sticky),
		Cooldown:      int(row.Cooldown),
		Delay:         int(row.Delay),
		Content:       row.Content,
		Always:        row.Always,
		Enabled:       row.Enabled,
		UpdatedUnix:   row.UpdatedAt.Unix(),
	}
}

func splitStoredKeys(stored string) []string {
	if strings.TrimSpace(stored) == "" {
		return nil
	}
	parts := strings.Split(stored, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		k := strings.ToLower(membermem.Clean(part))
		if k != "" {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
