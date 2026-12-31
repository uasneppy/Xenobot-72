package modevidence

import (
	"context"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

// Example is the kept text of a decision the group's admins made, with what it takes to tell whether
// it may still be used.
type Example struct {
	Text, Links, Fingerprint, Repost string
	TargetID, MessageID              int64
	CreatedAt                        time.Time
}

// Examples returns at most limit kept texts of the chat's records since the given time that the
// admins called good (a verdict marked "Not spam" or "Fine") or spam (a verdict they confirmed, or a
// message they removed with /spam), newest record first. Expired texts and picture verdicts are left
// out.
func Examples(ctx context.Context, chatID int64, good bool, since time.Time, limit int) ([]Example, error) {
	tx, err := database(ctx, "read examples")
	if err != nil {
		return nil, err
	}
	verdicts := []string{modrecords.SourceAISpam, modrecords.SourceSpamMark, modrecords.SourceAIDoubt}
	query := tx.Table("chat_mod_evidence AS e").
		Select("e.text, e.links, e.fingerprint, e.repost, r.target_id, r.message_id, r.created_at").
		Joins("JOIN chat_mod_records AS r ON r.id = e.record_id AND r.chat_id = e.chat_id").
		Where("e.chat_id = ? AND e.expires_at > ? AND e.media_id = '' AND r.created_at > ?",
			chatID, time.Now().UTC(), since.UTC())
	if good {
		query = query.Where("r.overturned = ? AND r.source IN ?", true, verdicts)
	} else {
		query = query.Where("r.overturned = ? AND (r.corrected_at IS NOT NULL AND r.source IN ? OR r.source = ? AND r.actor_kind IN ?)",
			false, verdicts, modrecords.SourceAISpam, []string{modrecords.ActorAdmin, modrecords.ActorAnonAdmin})
	}
	var out []Example
	if err := query.Order("r.created_at DESC, r.id DESC").Limit(max(limit, 0)).Scan(&out).Error; err != nil {
		return nil, xenoerrors.Wrapf(err, "read the examples of chat %d", chatID)
	}
	return out, nil
}
