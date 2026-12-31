// Package modrecords stores one row per moderation decision the bot carried out
// (chat_mod_records, Phase 51). Every read is fresh and never cached. Times are stored in UTC.
package modrecords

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

// Who decided.
const (
	ActorAdmin     = "admin"
	ActorAnonAdmin = "anon_admin"
	ActorRule      = "rule"
	ActorAI        = "ai"
	ActorStaff     = "staff"
)

// What was done.
const (
	ActionWarn       = "warn"
	ActionUnwarn     = "unwarn"
	ActionResetWarns = "resetwarns"
	ActionMute       = "mute"
	ActionUnmute     = "unmute"
	ActionKick       = "kick"
	ActionBan        = "ban"
	ActionUnban      = "unban"
	ActionDelete     = "delete"
)

// What led to it.
const (
	SourceCommand     = "command"
	SourceReport      = "report"
	SourceFlood       = "flood"
	SourceBlacklist   = "blacklist"
	SourceFwdBlock    = "fwdblock"
	SourceWarnLimit   = "warnlimit"
	SourceRequirement = "requirement"
	SourceCaptcha     = "captcha"
	SourceAISpam      = "aispam"
	SourceNewcomer    = "newcomer"
	SourceRepeat      = "repeat"
	SourceReaction    = "reaction"
	SourceStaff       = "staff"
	// SourceSpamMark is a text an admin marked as spam before.
	SourceSpamMark = "spammark"
	// SourceReactionKept is the reaction rule when it could remove nothing: the record only carries
	// the Ban button, and the member is not told of a deletion.
	SourceReactionKept = "reaction_kept"
	// SourceAIDoubt is a message the AI spam filter was not sure about and left in the group. It is always
	// stored as practice, because nothing was done, so no list or count of actions holds it.
	SourceAIDoubt = "aispam_doubt"
	// SourceAbuseAlert is a message the abuse alerts told the admins of. Like a doubt it is always stored
	// as practice: nothing was done to it, and it is no spam verdict.
	SourceAbuseAlert = "abuse_alert"
)

// The kind of spam the AI spam filter named; empty when it named none.
const (
	CategoryPromotion  = "promotion"
	CategoryScam       = "scam"
	CategoryLinkSpam   = "link_spam"
	CategoryRepetition = "repetition"
	CategoryPicture    = "picture"
	// The kinds of an abuse alert.
	CategoryHarassment = "harassment"
	CategoryThreat     = "threat"
)

// How sure the filter was, never as a number; empty when no model was asked.
const (
	CertaintyUnsure = "unsure"
	CertaintySure   = "sure"
	CertaintyVery   = "very"
)

// The kinds Kind names apart from the actions: the reaction rule stores the action delete, but it
// deletes no message.
const (
	KindReactions     = "reactions"
	KindReactionsKept = "reactions_kept"
)

// Kind is what a record is called and counted as: its action, or for the reaction rule whether the
// reactions were removed.
func Kind(action, source string) string {
	switch source {
	case SourceReaction:
		return KindReactions
	case SourceReactionKept:
		return KindReactionsKept
	}
	return action
}

// MaxReasonRunes is the longest reason stored; a longer one is cut.
const MaxReasonRunes = 500

var (
	errNoDatabase = errors.New("database not initialized")
	// ErrInvalid is returned for a record that cannot be stored; nothing is written.
	ErrInvalid = errors.New("modrecords: invalid record")

	actorKinds = []string{ActorAdmin, ActorAnonAdmin, ActorRule, ActorAI, ActorStaff}
	actions    = []string{
		ActionWarn, ActionUnwarn, ActionResetWarns, ActionMute, ActionUnmute,
		ActionKick, ActionBan, ActionUnban, ActionDelete,
	}
	sources = []string{
		SourceCommand, SourceReport, SourceFlood, SourceBlacklist, SourceFwdBlock, SourceWarnLimit,
		SourceRequirement, SourceCaptcha, SourceAISpam, SourceNewcomer, SourceRepeat, SourceReaction, SourceStaff,
		SourceReactionKept, SourceSpamMark, SourceAIDoubt, SourceAbuseAlert,
	}
	categories = []string{
		"", CategoryPromotion, CategoryScam, CategoryLinkSpam, CategoryRepetition, CategoryPicture,
		CategoryHarassment, CategoryThreat,
	}
	certainties = []string{"", CertaintyUnsure, CertaintySure, CertaintyVery}
)

// Record is one moderation decision. TargetID is the member, or a channel posting as itself.
type Record struct {
	ID, ChatID, TargetID int64
	TargetIsChat         bool
	ActorKind            string
	ActorID              int64
	Action, Source       string
	Practice             bool
	Reason               string
	UntilAt              *time.Time
	MessageID            int64
	CorrectedBy          int64
	CorrectedAt          *time.Time
	CreatedAt            time.Time
	// Category and Certainty are what the AI spam filter thought.
	Category, Certainty string
	// Overturned is read only: Overturn sets it.
	Overturned bool
}

// Add stores one record and returns its new ID. A zero CreatedAt becomes now.
func Add(ctx context.Context, r Record) (int64, error) {
	if r.ChatID == 0 || r.TargetID == 0 || !slices.Contains(actorKinds, r.ActorKind) ||
		!slices.Contains(actions, r.Action) || !slices.Contains(sources, r.Source) ||
		!slices.Contains(categories, r.Category) || !slices.Contains(certainties, r.Certainty) {
		return 0, ErrInvalid
	}
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "store moderation record")
	}
	if utf8.RuneCountInString(r.Reason) > MaxReasonRunes {
		r.Reason = string([]rune(r.Reason)[:MaxReasonRunes])
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	row := models.ChatModRecord{
		ChatID: r.ChatID, TargetID: r.TargetID, TargetIsChat: r.TargetIsChat,
		ActorKind: r.ActorKind, ActorID: r.ActorID, Action: r.Action, Source: r.Source,
		Practice: r.Practice, Reason: r.Reason, UntilAt: utc(r.UntilAt), MessageID: r.MessageID,
		CorrectedBy: r.CorrectedBy, CorrectedAt: utc(r.CorrectedAt), CreatedAt: r.CreatedAt.UTC(),
		AICategory: r.Category, AICertainty: r.Certainty,
	}
	if err := db.DB.WithContext(ctx).Create(&row).Error; err != nil {
		return 0, xenoerrors.Wrapf(err, "store a moderation record of chat %d", r.ChatID)
	}
	return row.ID, nil
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// Get returns one record by ID, nil and no error when there is none.
func Get(ctx context.Context, id int64) (*Record, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read moderation record")
	}
	var rows []models.ChatModRecord
	if err := db.DB.WithContext(ctx).Where("id = ?", id).Limit(1).Find(&rows).Error; err != nil {
		return nil, xenoerrors.Wrapf(err, "read moderation record %d", id)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	r := recordOf(rows[0])
	return &r, nil
}

// Correct marks a record corrected by an admin with one conditional update. won is true for the one
// caller that did it; rec is the record as stored, which names the admin who won, and nil when there
// is no such record.
func Correct(ctx context.Context, id, adminID int64, now time.Time) (won bool, rec *Record, err error) {
	if db.DB == nil {
		return false, nil, xenoerrors.Wrap(errNoDatabase, "correct moderation record")
	}
	res := db.DB.WithContext(ctx).Model(&models.ChatModRecord{}).
		Where("id = ? AND corrected_at IS NULL", id).
		Updates(map[string]any{"corrected_at": now.UTC(), "corrected_by": adminID})
	if res.Error != nil {
		return false, nil, xenoerrors.Wrapf(res.Error, "correct moderation record %d", id)
	}
	rec, err = Get(ctx, id)
	return res.RowsAffected == 1, rec, err
}

// Uncorrect gives back a correction whose effect did not happen, with one conditional update that
// names the same admin and time, so another admin's decision is never undone.
func Uncorrect(ctx context.Context, id, adminID int64, at time.Time) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "undo moderation correction")
	}
	err := db.DB.WithContext(ctx).Model(&models.ChatModRecord{}).
		Where("id = ? AND corrected_by = ? AND corrected_at = ?", id, adminID, at.UTC()).
		Updates(map[string]any{"corrected_at": nil, "corrected_by": 0}).Error
	if err != nil {
		return xenoerrors.Wrapf(err, "undo the correction of moderation record %d", id)
	}
	return nil
}

// Overturn notes that an admin called the decision of a record wrong.
func Overturn(ctx context.Context, id int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "overturn moderation record")
	}
	err := db.DB.WithContext(ctx).Model(&models.ChatModRecord{}).Where("id = ?", id).Update("overturned", true).Error
	if err != nil {
		return xenoerrors.Wrapf(err, "overturn moderation record %d", id)
	}
	return nil
}

// AISpamCounts are the messages the AI spam filter took for spam in a chat, practice included: how many it
// found, and how many of them an admin called right, called wrong and has not answered yet.
type AISpamCounts struct{ Found, Right, Wrong, Open int }

// CountAISpam counts the chat's verdicts of the AI spam filter since the given time. A message it was not
// sure about and a text an admin had marked are not counted.
func CountAISpam(ctx context.Context, chatID int64, since time.Time) (AISpamCounts, error) {
	if db.DB == nil {
		return AISpamCounts{}, xenoerrors.Wrap(errNoDatabase, "count AI spam verdicts")
	}
	var rows []struct {
		Decided, Overturned bool
		N                   int
	}
	query := db.DB.WithContext(ctx).Model(&models.ChatModRecord{}).
		Where("chat_id = ? AND source = ? AND action = ? AND actor_kind = ?", chatID, SourceAISpam, ActionDelete, ActorAI)
	err := after(query, since).Select("corrected_at IS NOT NULL AS decided, overturned, COUNT(*) AS n").
		Group("corrected_at IS NOT NULL, overturned").Scan(&rows).Error
	if err != nil {
		return AISpamCounts{}, xenoerrors.Wrapf(err, "count the AI spam verdicts of chat %d", chatID)
	}
	var out AISpamCounts
	for _, r := range rows {
		out.Found += r.N
		switch {
		case r.Overturned:
			out.Wrong += r.N
		case r.Decided:
			out.Right += r.N
		default:
			out.Open += r.N
		}
	}
	return out, nil
}

// aiDecisions are the rows an admin can review: every verdict of the AI spam filter, practice and doubt
// included, and the deletions of texts an admin had marked as spam.
func aiDecisions(ctx context.Context, chatID int64) *gorm.DB {
	return db.DB.WithContext(ctx).Model(&models.ChatModRecord{}).
		Where("chat_id = ? AND action = ? AND ((source = ? AND actor_kind = ?) OR source IN ?)",
			chatID, ActionDelete, SourceAISpam, ActorAI, []string{SourceAIDoubt, SourceSpamMark})
}

// ListAIDecisions returns the chat's reviewable AI decisions, newest first. A limit of 0 or less returns
// nothing.
func ListAIDecisions(ctx context.Context, chatID int64, offset, limit int) ([]Record, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read AI spam decisions")
	}
	rows, err := newest(aiDecisions(ctx, chatID).Offset(max(offset, 0)), limit)
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the AI spam decisions of chat %d", chatID)
	}
	return rows, nil
}

// CountAIDecisions counts what ListAIDecisions can return.
func CountAIDecisions(ctx context.Context, chatID int64) (int, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "count AI spam decisions")
	}
	var n int64
	if err := aiDecisions(ctx, chatID).Count(&n).Error; err != nil {
		return 0, xenoerrors.Wrapf(err, "count the AI spam decisions of chat %d", chatID)
	}
	return int(n), nil
}

// AIDecisionsAfter counts the chat's reviewable decisions that ListAIDecisions puts before r.
func AIDecisionsAfter(ctx context.Context, r Record) (int, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "count AI spam decisions")
	}
	var n int64
	at := r.CreatedAt.UTC()
	err := aiDecisions(ctx, r.ChatID).
		Where("(created_at > ? OR (created_at = ? AND id > ?))", at, at, r.ID).Count(&n).Error
	if err != nil {
		return 0, xenoerrors.Wrapf(err, "count the newer AI spam decisions of chat %d", r.ChatID)
	}
	return int(n), nil
}

// ListForTarget returns the chat's records about one target, newest first, without practice
// rows. A limit of 0 or less returns nothing.
func ListForTarget(ctx context.Context, chatID, targetID int64, offset, limit int) ([]Record, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read moderation records")
	}
	rows, err := list(db.DB.WithContext(ctx).
		Where("chat_id = ? AND target_id = ?", chatID, targetID).
		Offset(max(offset, 0)), limit)
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the moderation records of chat %d target %d", chatID, targetID)
	}
	return rows, nil
}

// ListSince returns the chat's records since the given time, newest first, practice rows included
// (the caller marks them). A limit of 0 or less returns nothing.
func ListSince(ctx context.Context, chatID int64, since time.Time, limit int) ([]Record, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read moderation records")
	}
	rows, err := newest(after(db.DB.WithContext(ctx).Where("chat_id = ?", chatID), since), limit)
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the moderation records of chat %d", chatID)
	}
	return rows, nil
}

// ListForMember returns the records about one member with one of the given actions, in every
// chat, since the given time (all of them for a zero since), without practice or corrected rows: first
// the newest share rows of each chat, then the others, each part newest first, so that no chat can push
// the rows of another past the limit. A ban by hand of someone the chat's member list does not hold is
// left out: anyone can ban any user ID in a chat of their own. A limit of 0 or less, or no action, returns
// nothing.
func ListForMember(ctx context.Context, userID int64, since time.Time, actions []string, share, limit int) ([]Record, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read moderation records")
	}
	seen := "EXISTS (SELECT 1 FROM chats c WHERE c.chat_id = chat_mod_records.chat_id AND c.users @> to_jsonb(chat_mod_records.target_id))"
	if db.DB.Name() != "postgres" { // the tests' SQLite keeps the list as JSON text
		seen = "EXISTS (SELECT 1 FROM chats c, json_each(c.users) u WHERE c.chat_id = chat_mod_records.chat_id AND u.value = chat_mod_records.target_id)"
	}
	ranked := after(db.DB.Model(&models.ChatModRecord{}).
		Select("*, ROW_NUMBER() OVER (PARTITION BY chat_id ORDER BY created_at DESC, id DESC) AS chat_rank").
		Where("target_id = ? AND action IN ? AND corrected_at IS NULL AND practice = ?", userID, actions, false).
		Where("(action <> ? OR actor_kind NOT IN ? OR "+seen+")", ActionBan, []string{ActorAdmin, ActorAnonAdmin, ActorStaff}), since)
	var rows []models.ChatModRecord
	err := db.DB.WithContext(ctx).Table("(?) AS ranked", ranked).
		Order(clause.OrderBy{Expression: clause.Expr{
			SQL: "CASE WHEN chat_rank > ? THEN 1 ELSE 0 END, created_at DESC, id DESC", Vars: []any{share},
		}}).
		Limit(max(limit, 0)).Find(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the moderation records of user %d", userID)
	}
	return recordsOf(rows), nil
}

// ListForMemberDeletions returns the deletions the bot itself made of one member's messages for those
// sources, as ListForMember does its actions. One an admin called wrong is left out; one an admin agreed
// with stays.
func ListForMemberDeletions(ctx context.Context, userID int64, since time.Time, sources []string, limit int) ([]Record, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read moderation records")
	}
	query := db.DB.WithContext(ctx).
		Where("target_id = ? AND action = ? AND source IN ? AND actor_kind IN ? AND overturned = ?",
			userID, ActionDelete, sources, []string{ActorRule, ActorAI}, false)
	rows, err := list(after(query, since), limit)
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the deletion records of user %d", userID)
	}
	return rows, nil
}

func after(query *gorm.DB, since time.Time) *gorm.DB {
	if since.IsZero() {
		return query
	}
	return query.Where("created_at >= ?", since.UTC())
}

// list reads the newest rows of query without practice ones.
func list(query *gorm.DB, limit int) ([]Record, error) {
	return newest(query.Where("practice = ?", false), limit)
}

func newest(query *gorm.DB, limit int) ([]Record, error) {
	var rows []models.ChatModRecord
	err := query.
		Order("created_at DESC, id DESC").Limit(max(limit, 0)).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return recordsOf(rows), nil
}

func recordsOf(rows []models.ChatModRecord) []Record {
	out := make([]Record, 0, len(rows))
	for _, row := range rows {
		out = append(out, recordOf(row))
	}
	return out
}

func recordOf(r models.ChatModRecord) Record {
	return Record{
		ID: r.ID, ChatID: r.ChatID, TargetID: r.TargetID, TargetIsChat: r.TargetIsChat,
		ActorKind: r.ActorKind, ActorID: r.ActorID, Action: r.Action, Source: r.Source,
		Practice: r.Practice, Reason: r.Reason, UntilAt: r.UntilAt, MessageID: r.MessageID,
		CorrectedBy: r.CorrectedBy, CorrectedAt: r.CorrectedAt, CreatedAt: r.CreatedAt,
		Category: r.AICategory, Certainty: r.AICertainty, Overturned: r.Overturned,
	}
}

// CountForTarget counts the chat's records about one target by action since the given time
// (all of them for a zero since), without practice rows.
func CountForTarget(ctx context.Context, chatID, targetID int64, since time.Time) (map[string]int, error) {
	return countForTarget(ctx, chatID, targetID, since, false)
}

// CountStanding is CountForTarget without the decisions an admin called wrong.
func CountStanding(ctx context.Context, chatID, targetID int64, since time.Time) (map[string]int, error) {
	return countForTarget(ctx, chatID, targetID, since, true)
}

func countForTarget(ctx context.Context, chatID, targetID int64, since time.Time, standing bool) (map[string]int, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "count moderation records")
	}
	var rows []struct {
		Action string
		Source string
		N      int
	}
	query := db.DB.WithContext(ctx).Model(&models.ChatModRecord{}).
		Where("chat_id = ? AND target_id = ? AND practice = ?", chatID, targetID, false)
	if standing {
		query = query.Where("overturned = ?", false)
	}
	if err := after(query, since).Select("action, source, COUNT(*) AS n").Group("action, source").Scan(&rows).Error; err != nil {
		return nil, xenoerrors.Wrapf(err, "count the moderation records of chat %d target %d", chatID, targetID)
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[Kind(r.Action, r.Source)] += r.N
	}
	return out, nil
}

// Rekey moves a chat's records to its new ID. They lose their message IDs: a new supergroup numbers its
// messages anew, so an old ID would name somebody else's. A zero or unchanged ID does nothing.
func Rekey(ctx context.Context, oldChatID, newChatID int64) error {
	if oldChatID == 0 || newChatID == 0 || oldChatID == newChatID {
		return nil
	}
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "move moderation records")
	}
	err := db.DB.WithContext(ctx).Model(&models.ChatModRecord{}).
		Where("chat_id = ?", oldChatID).Updates(map[string]any{"chat_id": newChatID, "message_id": 0}).Error
	if err != nil {
		return xenoerrors.Wrapf(err, "move the moderation records of chat %d to %d", oldChatID, newChatID)
	}
	return nil
}

// DeleteOlderThan removes at most limit records created before cutoff, across all chats, and
// returns how many went.
func DeleteOlderThan(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "delete old moderation records")
	}
	tx := db.DB.WithContext(ctx)
	ids := tx.Model(&models.ChatModRecord{}).Select("id").
		Where("created_at < ?", cutoff.UTC()).Limit(max(limit, 0))
	res := tx.Where("id IN (?)", ids).Delete(&models.ChatModRecord{})
	if res.Error != nil {
		return 0, xenoerrors.Wrap(res.Error, "delete the old moderation records")
	}
	return res.RowsAffected, nil
}
