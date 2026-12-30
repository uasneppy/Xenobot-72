package modules

import (
	"context"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
)

// The record of moderation actions (Phase 51): every punishment site hands what it did to
// recordModeration, which stores one row and posts one line to the group's log channel
// (moderation_log.go). A site calls it only after Telegram confirmed the action.

// modRecordTimeout bounds the store of one record, so a slow database never holds a punishment up.
const modRecordTimeout = 2 * time.Second

// modRecordAdd stores one record. It is a variable so a test can fail or watch the write.
var modRecordAdd = modrecords.Add

// modEntry is one moderation action as a site reports it.
type modEntry struct {
	Chat         *gotgbot.Chat
	TargetID     int64
	TargetIsChat bool
	TargetName   string        // may be empty; used in the log post only
	Actor        *gotgbot.User // nil for rule, ai
	ActorKind    string
	Action       string
	Source       string
	Reason       string
	Until        int64 // unix seconds, 0 for none
	MessageID    int64
	SkipLog      bool // the site already posts its own log line
	Practice     bool // what the AI filter would have done; nothing was
	// Category and Certainty are what the AI filter thought, empty when no model judged.
	Category, Certainty string
	// Evidence is the text of an AI deletion, kept with the record and shown in its log post; the
	// record's ID, chat and expiry are filled in here.
	Evidence *modevidence.Evidence
	// Details are lines of the log post only, what the site knows beyond the record; a value that is
	// a log_ key is translated there.
	Details []logLine
	// Seconds is how long a timed punishment of a command lasts, for the log post.
	Seconds int64
	// Command is the command that asked for the action, without the slash, and ReplyDeleted that it
	// deleted the message it replied to as well. Both are for the log post.
	Command      string
	ReplyDeleted bool
	// actorUnchecked is logActor.Unchecked of Actor.
	actorUnchecked bool
	// targetUsername is what the log post links the target to.
	targetUsername string
	// guardID is the account the admin guard counts a removal against, when Actor does not name
	// it (an anonymous admin). It is never stored, logged or posted.
	guardID int64
}

// byAdmin fills in who took an action from the update that asked for it: the acting admin, or for an
// anonymous admin no account at all. A post that needs a name the site does not have takes the
// stored one.
func byAdmin(ctx *ext.Context, user *gotgbot.User, e modEntry) modEntry {
	if user != nil {
		e.guardID = user.Id
	}
	if actorIsAnonymous(ctx) {
		e.ActorKind = modrecords.ActorAnonAdmin
	} else {
		e.ActorKind, e.Actor, e.actorUnchecked = modrecords.ActorAdmin, user, updateShowsAccount(ctx)
	}
	if e.TargetName == "" && !e.SkipLog {
		_, e.TargetName, _ = extraction.GetUserInfo(e.TargetID)
	}
	return e
}

// recordLimit records the warn limit action of res as its own row, when one took effect. Every caller
// of applyWarn defers it before it records the warn itself, so the two read in the order they
// happened.
func (res warnApplyResult) recordLimit(b *gotgbot.Bot, targetName string) {
	if res.limit == nil {
		return
	}
	e := *res.limit
	e.TargetName = targetName
	recordModeration(b, e)
}

// modActionOf is the recorded action of an automatic punishment: a timed mute or ban is recorded as
// mute or ban, its end date saying that it is timed.
func modActionOf(p autoPunishment) string {
	switch p.Action {
	case "tmute":
		return modrecords.ActionMute
	case "tban":
		return modrecords.ActionBan
	}
	return p.Action
}

// modRecordChat is the group of a site that only has its ID: the stored title heads the log post.
func modRecordChat(chatID int64) *gotgbot.Chat {
	return &gotgbot.Chat{Id: chatID, Type: "supergroup", Title: chats.GetChatSettings(chatID).ChatName}
}

// ruleActedKey marks, in the update's data, that a rule's punishment took effect or its warn was
// stored. A rule whose delete was confirmed and that left no mark records the delete alone.
const ruleActedKey = "modRuleActed"

func markRuleActed(ctx *ext.Context) {
	if ctx.Data == nil {
		ctx.Data = map[string]any{}
	}
	ctx.Data[ruleActedKey] = true
}

// takeRuleActed reports the mark and removes it, so the next rule on the update starts clean.
func takeRuleActed(ctx *ext.Context) bool {
	acted, _ := ctx.Data[ruleActedKey].(bool)
	delete(ctx.Data, ruleActedKey)
	return acted
}

// recordReasonKey holds, in the update's data, the reason a rule wants in the record of the warn it is
// about to give, where it differs from the one the group reads.
const recordReasonKey = "modRecordReason"

// markRecordReason sets that reason for the warn that follows and returns the function that removes it.
func markRecordReason(ctx *ext.Context, reason string) (clear func()) {
	if ctx.Data == nil {
		ctx.Data = map[string]any{}
	}
	ctx.Data[recordReasonKey] = reason
	return func() { delete(ctx.Data, recordReasonKey) }
}

// recordReasonOf is the reason the warn's record gets: the rule's own, else the warn's.
func recordReasonOf(ctx *ext.Context, reason string) string {
	if own, ok := ctx.Data[recordReasonKey].(string); ok {
		return own
	}
	return reason
}

// recordRuleDelete records e as a delete when the rule's only effect was the confirmed delete.
func recordRuleDelete(b *gotgbot.Bot, e modEntry, deleteOnly bool) {
	if !deleteOnly {
		return
	}
	e.Action, e.Until = modrecords.ActionDelete, 0
	recordModeration(b, e)
}

// recordStaffAction records what a Staff Group run, an action or its undo, did in one linked group,
// read from the group's result. until is the end date of a ban or a mute, 0 for none. The staff log
// post exists already, so none is made here.
func recordStaffAction(b *gotgbot.Bot, card *staffActionCard, res staffGroupResult, until int64) {
	e := modEntry{
		Chat: &gotgbot.Chat{Id: res.Link.GroupChatID}, TargetID: card.Target,
		Actor: &gotgbot.User{Id: card.Issuer}, ActorKind: modrecords.ActorStaff,
		Source: modrecords.SourceStaff, Reason: card.Reason, SkipLog: true,
	}
	if card.Kind == staffKindUndo {
		e.Reason = "" // the card carries the undone action's reason, which is not the undo's
	}
	switch res.Reason {
	case staffReasonBanned, staffReasonBannedNotInGroup, staffReasonBannedRestrictionLost, staffReasonUndoneBanRestored:
		e.Action, e.Until = modrecords.ActionBan, until
	case staffReasonMuted, staffReasonUndoneRestrictionRestored:
		e.Action, e.Until = modrecords.ActionMute, until
	case staffReasonKicked:
		e.Action = modrecords.ActionKick
	case staffReasonUnbanned, staffReasonUndoneUnbanned:
		e.Action = modrecords.ActionUnban
	case staffReasonUnmuted, staffReasonUndoneUnmuted:
		e.Action = modrecords.ActionUnmute
	default:
		return // nothing was applied in this group
	}
	recordModeration(b, e)
}

// recordModeration stores one action and, unless e.SkipLog, posts it to the log channel. It returns
// the record's ID, 0 when it was not stored; the post is made all the same. A failure changes
// nothing about the punishment and leaves one Warn line with the IDs and the error's class.
func recordModeration(b *gotgbot.Bot, e modEntry) int64 {
	if e.Chat == nil {
		return 0
	}
	rec := modrecords.Record{
		ChatID: e.Chat.Id, TargetID: e.TargetID, TargetIsChat: e.TargetIsChat, ActorKind: e.ActorKind,
		Action: e.Action, Source: e.Source, Reason: e.Reason, MessageID: e.MessageID, Practice: e.Practice,
		Category: e.Category, Certainty: e.Certainty,
	}
	if e.Actor != nil {
		rec.ActorID = e.Actor.Id
	}
	if e.Until > 0 {
		until := time.Unix(e.Until, 0)
		rec.UntilAt = &until
	}
	ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
	id, err := modRecordAdd(ctx, rec)
	cancel()
	if err != nil {
		id = 0
		log.Warnf("[ModRecord] an action in chat %d on user %d was not stored: %s", e.Chat.Id, e.TargetID, escalationErrClass(err))
	}
	if e.Evidence != nil && id > 0 {
		evidence := *e.Evidence
		evidence.RecordID, evidence.ChatID, evidence.ExpiresAt = id, e.Chat.Id, time.Now().Add(modEvidenceLife)
		ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
		err := modevidence.Put(ctx, evidence)
		cancel()
		if err != nil {
			log.Warnf("[ModRecord] the text of record %d in chat %d was not stored: %s", id, e.Chat.Id, escalationErrClass(err))
		}
	}
	if !e.SkipLog && b != nil {
		modPostLog(b, e, id)
	}
	guardCountEntry(b, e)
	return id
}
