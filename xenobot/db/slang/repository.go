// Package slang stores the words the lore writer suggests for a group (chat_slang_proposals): the ones
// waiting for an admin and the terms an admin refused. Every query is keyed by the group's chat ID. Rows are
// read fresh, never cached, never exported or copied, and reach no prompt.
package slang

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
	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

const (
	// MaxWaiting is the most proposals that wait in one group.
	MaxWaiting = 20
	// MaxNever is the most refused terms kept per group, the newest ones.
	MaxNever = 200
	// MinTermRunes and MaxTermRunes bound a term, MinMeaningRunes and MaxMeaningRunes its meaning.
	MinTermRunes    = 2
	MaxTermRunes    = 40
	MinMeaningRunes = 5
	MaxMeaningRunes = 160
)

var errNoDatabase = errors.New("database not initialized")

// Item is one suggested term and its meaning.
type Item struct {
	Term    string
	Meaning string
}

// Proposal is one waiting suggestion.
type Proposal struct {
	ID      int64
	Term    string
	Meaning string
}

// Fold is what two terms are compared by: invisible and control characters dropped, white space collapsed
// and lower case.
func Fold(term string) string {
	return strings.ToLower(membermem.Clean(term))
}

// Waiting returns the group's waiting proposals, oldest first.
func Waiting(ctx context.Context, chatID int64) ([]Proposal, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read slang proposals")
	}
	var rows []models.ChatSlangProposal
	err := db.DB.WithContext(ctx).Where("chat_id = ? AND state = ?", chatID, models.SlangNew).Order("id").Find(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the slang proposals of chat %d", chatID)
	}
	out := make([]Proposal, 0, len(rows))
	for _, row := range rows {
		out = append(out, Proposal{ID: row.ID, Term: row.Term, Meaning: row.Meaning})
	}
	return out, nil
}

// CountWaiting is the number of proposals waiting in the group.
func CountWaiting(ctx context.Context, chatID int64) (int, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "count slang proposals")
	}
	var n int64
	err := db.DB.WithContext(ctx).Model(&models.ChatSlangProposal{}).
		Where("chat_id = ? AND state = ?", chatID, models.SlangNew).Count(&n).Error
	if err != nil {
		return 0, xenoerrors.Wrapf(err, "count the slang proposals of chat %d", chatID)
	}
	return int(n), nil
}

// ByID reads one waiting proposal of the group; a missing, refused or foreign ID is (nil, nil).
func ByID(ctx context.Context, chatID, id int64) (*Proposal, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read slang proposal")
	}
	var row models.ChatSlangProposal
	err := db.DB.WithContext(ctx).Where("id = ? AND chat_id = ? AND state = ?", id, chatID, models.SlangNew).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read slang proposal %d of chat %d", id, chatID)
	}
	return &Proposal{ID: row.ID, Term: row.Term, Meaning: row.Meaning}, nil
}

// Propose stores the items that are new to the group while fewer than MaxWaiting wait and returns how many it
// stored. A term already waiting or refused is left as it is. The group's switches (Conversations, Message log,
// Lore, Group slang) are read with their rows locked inside the same transaction, so a switch turned off a
// moment ago stores nothing and an Off that lands meanwhile deletes after this write, never before it.
func Propose(ctx context.Context, chatID int64, items []Item) (int, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "store slang proposals")
	}
	added := 0
	unlock := lockWrites()
	defer unlock()
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		added = 0
		if err := lockChat(tx, chatID); err != nil {
			return err
		}
		on, err := switchesOn(tx, chatID)
		if err != nil || !on {
			return err
		}
		var waiting int64
		if err := tx.Model(&models.ChatSlangProposal{}).Where("chat_id = ? AND state = ?", chatID, models.SlangNew).
			Count(&waiting).Error; err != nil {
			return err
		}
		for _, item := range items {
			if waiting >= MaxWaiting {
				break
			}
			term, meaning := membermem.Clean(item.Term), membermem.Clean(item.Meaning)
			if !runesWithin(term, MinTermRunes, MaxTermRunes) || !runesWithin(meaning, MinMeaningRunes, MaxMeaningRunes) {
				continue
			}
			res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.ChatSlangProposal{
				ChatID: chatID, Term: term, TermKey: Fold(term), Meaning: meaning,
				State: models.SlangNew, CreatedAt: time.Now().UTC(),
			})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 1 {
				waiting++
				added++
			}
		}
		return nil
	})
	if err != nil {
		return 0, xenoerrors.Wrapf(err, "store slang proposals of chat %d", chatID)
	}
	return added, nil
}

func switchesOn(tx *gorm.DB, chatID int64) (bool, error) {
	share := clause.Locking{Strength: "SHARE"}
	var pres models.ChatPresence
	err := tx.Clauses(share).Select("lore_enabled", "slang_enabled").Where("chat_id = ?", chatID).Take(&pres).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil || !pres.LoreEnabled || !pres.SlangEnabled {
		return false, err
	}
	var conv models.ChatConversation
	err = tx.Clauses(share).Select("enabled", "log_enabled").Where("chat_id = ?", chatID).Take(&conv).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil && conv.Enabled && conv.LogEnabled, err
}

func runesWithin(s string, minRunes, maxRunes int) bool {
	n := utf8.RuneCountInString(s)
	return n >= minRunes && n <= maxRunes
}

// Never turns a waiting proposal into a refused term and reports whether it did: a second press, a missing or
// a foreign ID changes nothing. The group keeps the MaxNever most recently refused terms.
func Never(ctx context.Context, chatID, id int64) (bool, error) {
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "refuse a slang proposal")
	}
	changed := false
	unlock := lockWrites()
	defer unlock()
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		changed = false
		if err := lockChat(tx, chatID); err != nil {
			return err
		}
		// created_at becomes the time of the refusal, which the pruning orders by.
		res := tx.Model(&models.ChatSlangProposal{}).Where("id = ? AND chat_id = ? AND state = ?", id, chatID, models.SlangNew).
			Updates(map[string]any{"state": models.SlangNever, "created_at": time.Now().UTC()})
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		changed = true
		keep := tx.Model(&models.ChatSlangProposal{}).Select("id").
			Where("chat_id = ? AND state = ?", chatID, models.SlangNever).Order("created_at DESC, id DESC").Limit(MaxNever)
		return tx.Where("chat_id = ? AND state = ? AND id NOT IN (?)", chatID, models.SlangNever, keep).
			Delete(&models.ChatSlangProposal{}).Error
	})
	if err != nil {
		return false, xenoerrors.Wrapf(err, "refuse slang proposal %d of chat %d", id, chatID)
	}
	return changed, nil
}

// Accept makes the lorebook entry of a waiting proposal (title and key are term, the content is content, the
// other fields as the page's add leaves them) and deletes the proposal in the same transaction. A proposal that
// is gone is lorebook.Unclaimed, said before anything about the lorebook; a full lorebook or a taken title keeps
// the proposal.
func Accept(ctx context.Context, chatID, id int64, term, content string, by int64) (lorebook.AddResult, error) {
	res, err := lorebook.AddClaimed(ctx, chatID, lorebook.Entry{
		Title: term, Keys: []string{term}, Content: content, ChancePct: lorebook.DefaultChancePct, Enabled: true,
	}, by, func(tx *gorm.DB) (bool, error) {
		res := tx.Where("id = ? AND chat_id = ? AND state = ?", id, chatID, models.SlangNew).
			Delete(&models.ChatSlangProposal{})
		return res.RowsAffected == 1, res.Error
	})
	// The lorebook checks its title and cap before the claim, so the loser of two presses meets the winner's
	// entry: when the proposal is gone, that is the answer. A read that fails keeps the lorebook's.
	if err == nil && (res == lorebook.Duplicate || res == lorebook.Full) {
		if waiting, readErr := ByID(ctx, chatID, id); readErr == nil && waiting == nil {
			return lorebook.Unclaimed, nil
		}
	}
	return res, err
}

// DeleteWaiting removes the group's waiting proposals and keeps the refused terms.
func DeleteWaiting(ctx context.Context, chatID int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete slang proposals")
	}
	return DeleteWaitingTx(db.DB.WithContext(ctx), chatID)
}

// DeleteWaitingTx is DeleteWaiting inside the caller's transaction (a presence import).
func DeleteWaitingTx(tx *gorm.DB, chatID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete slang proposals")
	}
	err := tx.Where("chat_id = ? AND state = ?", chatID, models.SlangNew).Delete(&models.ChatSlangProposal{}).Error
	if err != nil {
		return xenoerrors.Wrapf(err, "delete the slang proposals of chat %d", chatID)
	}
	return nil
}

// DeleteChatTx removes every row of the group, the refused terms included (a presence reset).
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete chat slang")
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.ChatSlangProposal{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the slang of chat %d", chatID)
	}
	return nil
}

// nonPostgresWriteMu serializes Propose and Never on non-Postgres drivers (SQLite in unit tests).
var nonPostgresWriteMu sync.Mutex

func lockWrites() func() {
	if db.DB != nil && db.DB.Name() != "postgres" {
		nonPostgresWriteMu.Lock()
		return nonPostgresWriteMu.Unlock
	}
	return func() {}
}

// lockChat serializes one group's cap check and inserts on PostgreSQL.
func lockChat(tx *gorm.DB, chatID int64) error {
	if tx.Name() != "postgres" {
		return nil
	}
	return tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", fmt.Sprintf("xenobot:chat_slang:%d", chatID)).Error
}
