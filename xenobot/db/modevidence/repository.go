// Package modevidence keeps the text of a message a moderation record is about
// (chat_mod_evidence, Phase 53). Every read is fresh and never cached. Times are stored in UTC.
package modevidence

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

// The labels an admin's decision gives a kept text.
const (
	LabelGood = "good"
	LabelBad  = "bad"
)

// The states of a record's repost.
const (
	RepostOffered = "offered"
	RepostDone    = "done"
	// RepostCut is stored with a text that was cut to fit: it is never posted again.
	RepostCut = "cut"
)

// Life is how long the text of a deletion is kept when nothing labels it.
const Life = 7 * 24 * time.Hour

// MaxTextRunes and MaxLinksRunes are the longest text and link list stored; longer ones are cut.
const (
	MaxTextRunes  = 1000
	MaxLinksRunes = 2000
)

var (
	errNoDatabase = errors.New("database not initialized")
	// ErrInvalid is returned for evidence or a label that cannot be stored; nothing is written.
	ErrInvalid = errors.New("modevidence: invalid evidence")
)

// Evidence is the kept text of one moderation record. It names no sender.
type Evidence struct {
	RecordID, ChatID int64
	Text, MediaID    string
	ThreadID         int64
	Labelled         bool
	Label, Language  string
	ExpiresAt        time.Time
	// Fingerprint is what a mark on the message would be about; Repost is one of the repost states.
	Fingerprint, Repost string
	// Links are the targets the text does not show, one per line.
	Links string
	// RepostText is the text as written, when Text had names and numbers removed and a repost is
	// still offered.
	RepostText string
}

func database(ctx context.Context, what string) (*gorm.DB, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, what)
	}
	return db.DB.WithContext(ctx), nil
}

// Put stores a record's evidence. A record that already has some keeps it. Of the repost states only
// RepostCut is stored.
func Put(ctx context.Context, e Evidence) error {
	if e.RecordID <= 0 || e.ChatID == 0 || e.ExpiresAt.IsZero() ||
		!slices.Contains([]string{"", LabelGood, LabelBad}, e.Label) {
		return ErrInvalid
	}
	tx, err := database(ctx, "store evidence")
	if err != nil {
		return err
	}
	if utf8.RuneCountInString(e.Text) > MaxTextRunes || e.Repost == RepostCut {
		e.Repost = RepostCut
	} else {
		e.Repost = ""
	}
	e.Text, e.Links = cut(e.Text, MaxTextRunes), cut(e.Links, MaxLinksRunes)
	row := models.ChatModEvidence{
		RecordID: e.RecordID, ChatID: e.ChatID, Text: e.Text, MediaID: e.MediaID, ThreadID: e.ThreadID,
		Labelled: e.Labelled, Label: e.Label, Language: e.Language,
		ExpiresAt: e.ExpiresAt.UTC(), CreatedAt: time.Now().UTC(), Fingerprint: e.Fingerprint, Links: e.Links,
		Repost: e.Repost,
	}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return xenoerrors.Wrapf(err, "store the evidence of record %d", e.RecordID)
	}
	return nil
}

// Get returns a record's evidence, nil and no error when there is none or it has expired.
func Get(ctx context.Context, recordID int64) (*Evidence, error) {
	tx, err := database(ctx, "read evidence")
	if err != nil {
		return nil, err
	}
	var rows []models.ChatModEvidence
	err = tx.Where("record_id = ? AND expires_at > ?", recordID, time.Now().UTC()).Limit(1).Find(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the evidence of record %d", recordID)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	e := evidenceOf(rows[0])
	return &e, nil
}

// Kept is what stays of a labelled text: what the caller removed the sender's names and numbers
// from, and RepostText, the text as written, only for a repost still offered.
type Kept struct{ Text, Links, RepostText string }

// Label marks a record's kept text good or bad, stores it as kept and keeps it until the given
// time. A record with no evidence, or an expired one, stays without.
func Label(ctx context.Context, recordID int64, label string, kept Kept, until time.Time) error {
	if (label != LabelGood && label != LabelBad) || until.IsZero() {
		return ErrInvalid
	}
	tx, err := database(ctx, "label evidence")
	if err != nil {
		return err
	}
	err = tx.Model(&models.ChatModEvidence{}).
		Where("record_id = ? AND expires_at > ?", recordID, time.Now().UTC()).
		Updates(map[string]any{
			"labelled": true, "label": label, "expires_at": until.UTC(),
			"text": cut(kept.Text, MaxTextRunes), "links": cut(kept.Links, MaxLinksRunes), "repost_text": kept.RepostText,
		}).Error
	if err != nil {
		return xenoerrors.Wrapf(err, "label the evidence of record %d", recordID)
	}
	return nil
}

// cut is the first n characters of s.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) > n {
		return string([]rune(s)[:n])
	}
	return s
}

// OfferRepost allows a record's text to be posted again, once. true means this call offered it.
func OfferRepost(ctx context.Context, recordID int64) (bool, error) {
	return moveRepost(ctx, recordID, "", RepostOffered)
}

// ClaimRepost takes an offered repost. true is for the one caller that may post.
func ClaimRepost(ctx context.Context, recordID int64) (bool, error) {
	return moveRepost(ctx, recordID, RepostOffered, RepostDone)
}

// ReleaseRepost gives back a claimed repost that was not posted.
func ReleaseRepost(ctx context.Context, recordID int64) error {
	_, err := moveRepost(ctx, recordID, RepostDone, RepostOffered)
	return err
}

// moveRepost changes the repost state with one conditional update, so of two callers one wins.
func moveRepost(ctx context.Context, recordID int64, from, to string) (bool, error) {
	tx, err := database(ctx, "claim a repost")
	if err != nil {
		return false, err
	}
	res := tx.Model(&models.ChatModEvidence{}).
		Where("record_id = ? AND repost = ? AND expires_at > ? AND created_at > ?",
			recordID, from, time.Now().UTC(), time.Now().Add(-Life).UTC()).
		Update("repost", to)
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "change the repost of record %d", recordID)
	}
	return res.RowsAffected == 1, nil
}

// Delete removes one record's text.
func Delete(ctx context.Context, recordID int64) error {
	tx, err := database(ctx, "delete evidence")
	if err != nil {
		return err
	}
	if err := tx.Where("record_id = ?", recordID).Delete(&models.ChatModEvidence{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the evidence of record %d", recordID)
	}
	return nil
}

// DropLabelled deletes a chat's labelled texts.
func DropLabelled(ctx context.Context, chatID int64) error {
	tx, err := database(ctx, "delete labelled evidence")
	if err != nil {
		return err
	}
	err = tx.Where("chat_id = ? AND labelled = ?", chatID, true).Delete(&models.ChatModEvidence{}).Error
	if err != nil {
		return xenoerrors.Wrapf(err, "delete the labelled evidence of chat %d", chatID)
	}
	return nil
}

// ListLabelled returns at most limit labelled, unexpired texts of every chat with a record ID above
// afterRecordID, in record ID order. A limit of 0 or less returns nothing.
func ListLabelled(ctx context.Context, afterRecordID int64, limit int) ([]Evidence, error) {
	tx, err := database(ctx, "list labelled evidence")
	if err != nil {
		return nil, err
	}
	var rows []models.ChatModEvidence
	err = tx.Where("labelled = ? AND record_id > ? AND expires_at > ?", true, afterRecordID, time.Now().UTC()).
		Order("record_id").Limit(max(limit, 0)).Find(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrap(err, "list the labelled evidence")
	}
	var out []Evidence
	for _, row := range rows {
		out = append(out, evidenceOf(row))
	}
	return out, nil
}

// DeleteExpired removes at most limit texts that expired by now and returns how many went. It also
// drops the text as written of a labelled one past its ordinary life, and with it the repost.
func DeleteExpired(ctx context.Context, now time.Time, limit int) (int64, error) {
	tx, err := database(ctx, "delete expired evidence")
	if err != nil {
		return 0, err
	}
	err = tx.Model(&models.ChatModEvidence{}).
		Where("(repost_text <> '' OR repost = ?) AND created_at <= ?", RepostOffered, now.Add(-Life).UTC()).
		Updates(map[string]any{"repost_text": "", "repost": ""}).Error
	if err != nil {
		return 0, xenoerrors.Wrap(err, "drop the texts kept for a repost")
	}
	ids := tx.Model(&models.ChatModEvidence{}).Select("record_id").
		Where("expires_at <= ?", now.UTC()).Limit(max(limit, 0))
	// The expiry is checked again, so a label given between the two reads keeps its text.
	res := tx.Where("record_id IN (?) AND expires_at <= ?", ids, now.UTC()).Delete(&models.ChatModEvidence{})
	if res.Error != nil {
		return 0, xenoerrors.Wrap(res.Error, "delete the expired evidence")
	}
	return res.RowsAffected, nil
}

// Rekey moves a chat's evidence to its new ID and deletes its labelled texts: the Help improve switch
// that allows keeping them does not move. A zero or unchanged ID does nothing.
func Rekey(ctx context.Context, oldChatID, newChatID int64) error {
	if oldChatID == 0 || newChatID == 0 || oldChatID == newChatID {
		return nil
	}
	tx, err := database(ctx, "move evidence")
	if err != nil {
		return err
	}
	err = tx.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("chat_id = ? AND labelled = ?", oldChatID, true).Delete(&models.ChatModEvidence{}).Error; err != nil {
			return err
		}
		return tx.Model(&models.ChatModEvidence{}).Where("chat_id = ?", oldChatID).Update("chat_id", newChatID).Error
	})
	if err != nil {
		return xenoerrors.Wrapf(err, "move the evidence of chat %d to %d", oldChatID, newChatID)
	}
	return nil
}

// DeleteChatTx deletes a chat's evidence inside the caller's transaction.
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	return tx.Where("chat_id = ?", chatID).Delete(&models.ChatModEvidence{}).Error
}

func evidenceOf(r models.ChatModEvidence) Evidence {
	return Evidence{
		RecordID: r.RecordID, ChatID: r.ChatID, Text: r.Text, MediaID: r.MediaID, ThreadID: r.ThreadID,
		Labelled: r.Labelled, Label: r.Label, Language: r.Language, ExpiresAt: r.ExpiresAt,
		Fingerprint: r.Fingerprint, Repost: r.Repost, Links: r.Links, RepostText: r.RepostText,
	}
}
