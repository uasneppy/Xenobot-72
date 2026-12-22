// Package knowledgebase stores a group's admin-written documents and their embedded text
// chunks (chat_kb_docs, chat_kb_chunks, Phase 50). Documents are never exported in backups
// (P50-08); every query is chat-scoped and read fresh.
package knowledgebase

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

const (
	// MaxDocs is the most documents one group keeps.
	MaxDocs = 5
	// MaxDocBytes is the largest document one group may add (200 KB).
	MaxDocBytes = 200 * 1024
	// MaxTitleRunes is the longest document title stored.
	MaxTitleRunes = 40
	// MaxChunkRunes is the longest chunk text a split can produce (window plus overlap tail).
	MaxChunkRunes = 2000
	// chunkRunes and chunkStep window the document text: 1,500-rune windows, 150 runes of
	// overlap between consecutive chunks.
	chunkRunes = 1500
	chunkStep  = 1350
)

// nonPostgresAddMu serializes Add on non-Postgres drivers (SQLite in unit tests), where
// pg_advisory_xact_lock is unavailable.
var nonPostgresAddMu sync.Mutex

var (
	errNoDatabase    = errors.New("database not initialized")
	ErrInvalidDoc    = errors.New("knowledgebase: invalid document")
	ErrInvalidVector = errors.New("knowledgebase: invalid embedding")
)

// Doc is one stored document's metadata.
type Doc struct {
	ID        int64
	Title     string
	Bytes     int
	AddedBy   int64
	CreatedAt time.Time
}

// Chunk is one document chunk. ChatID is the scope argument of every call, not a field.
type Chunk struct {
	ID        int64
	DocID     int64
	Seq       int
	Text      string
	Embedding models.Vector
}

// AddResult is what Add did.
type AddResult int

const (
	// Added means the document and its chunks were stored.
	Added AddResult = iota
	// Full means the chat already holds MaxDocs documents.
	Full
)

// NormalizeDoc trims and collapses the title to 1..40 runes and validates the data (1 byte
// to MaxDocBytes, valid UTF-8, not blank), returning the title and its text chunks.
func NormalizeDoc(title string, data []byte) (string, []string, error) {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" || utf8.RuneCountInString(title) > MaxTitleRunes {
		return "", nil, ErrInvalidDoc
	}
	if len(data) == 0 || len(data) > MaxDocBytes || !utf8.Valid(data) || strings.TrimSpace(string(data)) == "" {
		return "", nil, ErrInvalidDoc
	}
	return title, SplitChunks(string(data)), nil
}

// SplitChunks windows text into about-1,500-rune chunks stepping 1,350 runes (150 runes of
// overlap), never splitting a rune. A text of at most one window is one chunk. A window of
// nothing but whitespace is left out (a blank text gives no chunk): the embedding call
// refuses blank text, so such a chunk could never get its embedding.
func SplitChunks(text string) []string {
	runes := []rune(text)
	if len(runes) <= chunkRunes {
		if strings.TrimSpace(text) == "" {
			return nil
		}
		return []string{text}
	}
	var out []string
	for start := 0; start < len(runes); start += chunkStep {
		end := min(start+chunkRunes, len(runes))
		if chunk := string(runes[start:end]); strings.TrimSpace(chunk) != "" {
			out = append(out, chunk)
		}
		if end == len(runes) {
			break
		}
	}
	return out
}

// Add stores one document and its chunks (embeddings empty) in one transaction, refusing
// the MaxDocs+1-th document of the chat as Full.
func Add(ctx context.Context, chatID int64, title string, data []byte, by int64) (int64, []int64, AddResult, error) {
	title, chunks, err := NormalizeDoc(title, data)
	if err != nil {
		return 0, nil, Added, err
	}
	if db.DB == nil {
		return 0, nil, Added, xenoerrors.Wrap(errNoDatabase, "add knowledge document")
	}
	var docID int64
	var chunkIDs []int64
	result := Added
	if db.DB.Name() != "postgres" {
		nonPostgresAddMu.Lock()
		defer nonPostgresAddMu.Unlock()
	}
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Two concurrent adds must not both see 4 documents: serialize the count and the insert per chat.
		if tx.Name() == "postgres" {
			lockKey := fmt.Sprintf("xenobot:chat_kb_docs:%d", chatID)
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", lockKey).Error; err != nil {
				return err
			}
		}
		var count int64
		if err := tx.Model(&models.ChatKBDoc{}).Where("chat_id = ?", chatID).Count(&count).Error; err != nil {
			return err
		}
		if count >= MaxDocs {
			result = Full
			return nil
		}
		doc := models.ChatKBDoc{ChatID: chatID, Title: title, Bytes: len(data), AddedBy: by, CreatedAt: time.Now().UTC()}
		if err := tx.Create(&doc).Error; err != nil {
			return err
		}
		docID = doc.ID
		for seq, text := range chunks {
			row := models.ChatKBChunk{ChatID: chatID, DocID: doc.ID, Seq: seq, Text: text}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			chunkIDs = append(chunkIDs, row.ID)
		}
		return nil
	})
	if err != nil {
		return 0, nil, Added, xenoerrors.Wrapf(err, "add the knowledge document of chat %d", chatID)
	}
	return docID, chunkIDs, result, nil
}

// List returns the chat's documents ordered by ID.
func List(ctx context.Context, chatID int64) ([]Doc, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "list knowledge documents")
	}
	var rows []models.ChatKBDoc
	err := db.DB.WithContext(ctx).Where("chat_id = ?", chatID).Order("id ASC").Find(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "list the knowledge documents of chat %d", chatID)
	}
	out := make([]Doc, 0, len(rows))
	for _, r := range rows {
		out = append(out, Doc{ID: r.ID, Title: r.Title, Bytes: r.Bytes, AddedBy: r.AddedBy, CreatedAt: r.CreatedAt})
	}
	return out, nil
}

// Count returns how many documents the chat holds.
func Count(ctx context.Context, chatID int64) (int, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "count knowledge documents")
	}
	var n int64
	if err := db.DB.WithContext(ctx).Model(&models.ChatKBDoc{}).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
		return 0, xenoerrors.Wrapf(err, "count the knowledge documents of chat %d", chatID)
	}
	return int(n), nil
}

// SetChunkEmbedding writes one chunk's embedding, chat-scoped. A length that is neither 0
// nor recall.Dim is refused before any write.
func SetChunkEmbedding(ctx context.Context, chatID, chunkID int64, v models.Vector) error {
	if len(v) != 0 && len(v) != recall.Dim {
		return ErrInvalidVector
	}
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "write knowledge chunk embedding")
	}
	res := db.DB.WithContext(ctx).Model(&models.ChatKBChunk{}).
		Where("chat_id = ? AND id = ?", chatID, chunkID).
		Update("embedding", v)
	if res.Error != nil {
		return xenoerrors.Wrapf(res.Error, "write the embedding of knowledge chunk %d of chat %d", chunkID, chatID)
	}
	return nil
}

// All returns every chunk of the chat in document order, the ones still waiting for an embedding
// included.
func All(ctx context.Context, chatID int64) ([]Chunk, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read knowledge chunks")
	}
	var chunks []Chunk
	err := db.DB.WithContext(ctx).Model(&models.ChatKBChunk{}).
		Where("chat_id = ?", chatID).Order("doc_id ASC, seq ASC").Scan(&chunks).Error
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the knowledge chunks of chat %d", chatID)
	}
	return chunks, nil
}

// Candidates returns the chat's embedded chunks (a full Dim embedding), ordered by document
// and sequence. Chunks still waiting for their embedding are left out.
func Candidates(ctx context.Context, chatID int64) ([]Chunk, error) {
	chunks, err := All(ctx, chatID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(chunks, func(c Chunk) bool { return len(c.Embedding) != recall.Dim }), nil
}

// PendingChunk is a stored chunk that still waits for its embedding.
type PendingChunk struct {
	ChatID int64
	ID     int64
	Text   string
}

// Pending returns up to limit chunks of any chat with an ID above afterID whose embedding is still empty, oldest
// first, so a sweep can offer again what the embed queue shed or a restart cut off and can walk forward page by page.
func Pending(ctx context.Context, afterID int64, limit int) ([]PendingChunk, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read pending knowledge chunks")
	}
	if limit <= 0 {
		return nil, nil
	}
	var rows []models.ChatKBChunk
	err := db.DB.WithContext(ctx).Select("id", "chat_id", "text").
		Where("id > ? AND embedding = ?", afterID, []byte{}).Order("id ASC").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrap(err, "read the pending knowledge chunks")
	}
	out := make([]PendingChunk, 0, len(rows))
	for _, r := range rows {
		out = append(out, PendingChunk{ChatID: r.ChatID, ID: r.ID, Text: r.Text})
	}
	return out, nil
}

// DeleteDoc removes one document and its chunks in one transaction, chat-scoped. A foreign
// ID deletes nothing and reports false.
func DeleteDoc(ctx context.Context, chatID, id int64) (bool, error) {
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "delete knowledge document")
	}
	removed := false
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("chat_id = ? AND doc_id = ?", chatID, id).Delete(&models.ChatKBChunk{}).Error; err != nil {
			return err
		}
		res := tx.Where("chat_id = ? AND id = ?", chatID, id).Delete(&models.ChatKBDoc{})
		if res.Error != nil {
			return res.Error
		}
		removed = res.RowsAffected > 0
		return nil
	})
	if err != nil {
		return false, xenoerrors.Wrapf(err, "delete the knowledge document %d of chat %d", id, chatID)
	}
	return removed, nil
}

// DeleteChat removes every document and chunk of chatID.
func DeleteChat(ctx context.Context, chatID int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete chat knowledgebase")
	}
	return DeleteChatTx(db.DB.WithContext(ctx), chatID)
}

// DeleteChatTx is DeleteChat inside the caller's transaction.
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete chat knowledgebase")
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.ChatKBChunk{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the knowledge chunks of chat %d", chatID)
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.ChatKBDoc{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the knowledge documents of chat %d", chatID)
	}
	return nil
}
