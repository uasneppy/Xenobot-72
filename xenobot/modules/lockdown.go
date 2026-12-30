package modules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/callbackquery"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lockdown"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// lockdownModule groups the lockdown commands and the join guard. Its handlerGroup
// (-7) is the guard's group: it runs before fed-ban (-6), greetings and captcha, so a
// joiner is handled once, by the lockdown.
var lockdownModule = moduleStruct{
	moduleName:   "Lockdown",
	handlerGroup: -7,
}

const (
	// lockdownReasonMaxRunes caps the reason an admin types.
	lockdownReasonMaxRunes = 300
	// lockdownNameMaxRunes caps a name stored on a lockdown row.
	lockdownNameMaxRunes = 64
	// lockdownTitleMaxRunes caps the group title stored on a lockdown row.
	lockdownTitleMaxRunes = 128
	// lockdownLiveCheckTimeout bounds the live getChatMember of the command's sender.
	lockdownLiveCheckTimeout = 5 * time.Second
)

// The reason and the names are user-controlled, and the translator runs a
// printf-style pass over interpolated text, so they are spliced in after the
// translation, in place of these tokens.
const (
	lockdownReasonToken = "<<lockdown-reason>>"
	lockdownNameToken   = "<<lockdown-name>>"
)

var (
	// lockdownDesc and unlockdownDesc are deliberately not Disableable: a chat
	// cannot switch off its raid tool. Their authority check is a live getChatMember
	// of the sender, never the admin cache.
	lockdownDesc = helpers.CommandDescriptor{
		Name:           "lockdown",
		RequiredChecks: []helpers.CheckFunc{requireLockdownGroup(), requireLockdownAuthority(true)},
	}
	unlockdownDesc = helpers.CommandDescriptor{
		Name:           "unlockdown",
		RequiredChecks: []helpers.CheckFunc{requireLockdownGroup(), requireLockdownAuthority(true)},
	}
)

// lockdownRefuse replies to the command message with a translated refusal and returns
// false. It does not use chat_status.PermissionResponder: that finds the chat through
// the update, and the anonymous-admin proof clears the callback query from the update
// before it re-runs the command, so after the proof it finds no chat and the refusal
// would be lost.
func lockdownRefuse(c *helpers.CommandContext, key string) bool {
	if c.Msg == nil || c.Tr == nil {
		return false
	}
	text, err := c.Tr.GetString(key)
	if err != nil || text == "" {
		log.Errorf("[Lockdown] refusal text %s: %v", key, err)
		return false
	}
	if _, err := c.Msg.Reply(c.Bot, text, nil); err != nil {
		log.Warnf("[Lockdown] refusal reply: %v", err)
	}
	return false
}

// requireLockdownGroup refuses a private chat. It reads the chat the command context
// carries, not the update, for the reason given on lockdownRefuse: helpers.RequireGroup
// reads the update and would refuse every command re-run after the anonymous-admin proof.
func requireLockdownGroup() helpers.CheckFunc {
	return func(c *helpers.CommandContext) bool {
		if c.Chat != nil && c.Chat.Type != "private" {
			return true
		}
		return lockdownRefuse(c, "chat_status_group_only_error")
	}
}

// lockdownBeginLift is the call that records a lift, reached only through
// liftLockdownRow. It is a variable only so a test can make the record write fail;
// production code never reassigns it.
var lockdownBeginLift = lockdown.BeginLift

// lockdownCurrentLookup reads a chat's current lockdown (active, else one still being
// lifted) fresh from the database. It is a variable only so a test can make the read
// fail; production code never reassigns it. applyLockdownLiftOf and the settings
// Lockdown page read through it.
var lockdownCurrentLookup = lockdown.GetCurrentFresh

// lockdownLiveMember asks Telegram, live and uncached, for one member of a group.
func lockdownLiveMember(b *gotgbot.Bot, chatID, userID int64) (gotgbot.MergedChatMember, error) {
	return lockdownLiveMemberContext(context.Background(), b, chatID, userID)
}

// lockdownLiveMemberContext is lockdownLiveMember bounded by the caller's context as well.
func lockdownLiveMemberContext(parent context.Context, b *gotgbot.Bot, chatID, userID int64) (gotgbot.MergedChatMember, error) {
	ctx, cancel := context.WithTimeout(parent, lockdownLiveCheckTimeout)
	defer cancel()

	member, err := b.GetChatMemberWithContext(ctx, chatID, userID, nil)
	if err != nil {
		return gotgbot.MergedChatMember{}, err
	}
	if member == nil {
		return gotgbot.MergedChatMember{}, errors.New("getChatMember returned no member")
	}
	return member.MergeChatMember(), nil
}

// lockdownLivePresser is lockdownLiveMember for the person who asks to act: an admin the admin
// guard has paused reads as a plain member, so every door refuses them as it refuses one. Never
// use it for the target of an action.
func lockdownLivePresser(b *gotgbot.Bot, chatID, userID int64) (gotgbot.MergedChatMember, error) {
	return lockdownLivePresserContext(context.Background(), b, chatID, userID)
}

// lockdownLivePresserContext is lockdownLivePresser bounded by the caller's context as well.
func lockdownLivePresserContext(parent context.Context, b *gotgbot.Bot, chatID, userID int64) (gotgbot.MergedChatMember, error) {
	member, err := lockdownLiveMemberContext(parent, b, chatID, userID)
	if err == nil && member.Status == gotgbot.ChatMemberStatusAdministrator && chat_status.IsPaused(chatID, userID) {
		return gotgbot.MergedChatMember{Status: gotgbot.ChatMemberStatusMember, User: member.User}, nil
	}
	return member, err
}

// requireLockdownAuthority admits only the group's creator, or an administrator
// holding can_restrict_members when needRestrict is set, judged by a live
// getChatMember of the sender. The admin cache, the Telegram service IDs and the
// chat's AnonAdmin setting never authorize: a failed lookup refuses. An anonymous
// admin always gets the proof button, even when the chat's AnonAdmin mode is on, and
// the check refuses that first message; the person who taps the button is the sender
// of the re-run, so they are checked live here like anyone else and are the one
// recorded. It replies to the command message itself (lockdownRefuse), so it is valid
// only inside the command pipeline.
func requireLockdownAuthority(needRestrict bool) helpers.CheckFunc {
	return func(c *helpers.CommandContext) bool {
		_, ok := lockdownAuthorityMember(c, needRestrict)
		return ok
	}
}

// lockdownAuthorityMember is the body of requireLockdownAuthority. It returns the live
// member record of the sender when the check passes, so a caller that needs more than the
// verdict (the settings owner gate) reuses the record instead of asking Telegram again. On
// a refusal it has replied exactly as requireLockdownAuthority always did and returns false.
func lockdownAuthorityMember(c *helpers.CommandContext, needRestrict bool) (gotgbot.MergedChatMember, bool) {
	if c.User == nil || c.Chat == nil || c.Ctx == nil {
		return gotgbot.MergedChatMember{}, false
	}
	refuse := func(key string) (gotgbot.MergedChatMember, bool) {
		lockdownRefuse(c, key)
		return gotgbot.MergedChatMember{}, false
	}

	if sender := c.Ctx.EffectiveSender; sender != nil && sender.IsAnonymousAdmin() {
		if err := chat_status.PromptAnonAdminProof(c.Bot, c.Chat, c.Msg); err != nil {
			log.Errorf("[Lockdown] anonymous admin proof prompt in chat %d: %v", c.Chat.Id, err)
		}
		return gotgbot.MergedChatMember{}, false
	}

	// A message sent as another chat or channel cannot be tied to one person.
	if sender := c.Ctx.EffectiveSender; sender != nil && sender.Chat != nil && sender.Chat.Id != c.Chat.Id {
		return refuse("chat_status_user_admin_cmd_error")
	}

	member, err := lockdownLivePresser(c.Bot, c.Chat.Id, c.User.Id)
	if err != nil {
		log.Warnf("[Lockdown] live check of user %d in chat %d failed: %v", c.User.Id, c.Chat.Id, err)
		return refuse("lockdown_check_failed")
	}

	if needRestrict {
		switch staffIssuerSkipReason(member) {
		case "":
			return member, true
		case staffReasonSkipIssuerNoRight:
			return refuse("chat_status_restrict_cmd_error")
		}
		return refuse("chat_status_user_admin_cmd_error")
	}
	if member.Status == gotgbot.ChatMemberStatusCreator || member.Status == gotgbot.ChatMemberStatusAdministrator {
		return member, true
	}
	return refuse("chat_status_user_admin_cmd_error")
}

// lockdownHasPermissions reports whether a getChat permissions member is present
// and is a JSON object. A group whose permissions cannot be read is never locked,
// because the lift could not put them back.
func lockdownHasPermissions(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(trimmed)
}

// lockdownCapRunes cuts s to at most n runes.
func lockdownCapRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// lockdownReasonFromArgs joins the words after the command into the reason, trimmed
// and cut to lockdownReasonMaxRunes.
func lockdownReasonFromArgs(args []string) string {
	return lockdownCapRunes(strings.TrimSpace(strings.Join(args, " ")), lockdownReasonMaxRunes)
}

// lockdownCommandArgs is the words after the command itself, empty when the message
// has no words at all.
func lockdownCommandArgs(ctx *ext.Context) []string {
	args := ctx.Args()
	if len(args) == 0 {
		return nil
	}
	return args[1:]
}

// lockdownTime renders a moment the way the staff history does, in loc with its short label.
func lockdownTime(t time.Time, loc *time.Location) string {
	return formatChatTime(t, loc, "2 Jan 15:04")
}

// lockdownSplice replaces each token of text with its value, in token, value order.
// The values are already HTML-escaped; they go in after translation.
func lockdownSplice(text string, pairs ...string) string {
	for i := 0; i+1 < len(pairs); i += 2 {
		text = strings.ReplaceAll(text, pairs[i], pairs[i+1])
	}
	return text
}

// lockdownJoinLines joins the non-empty lines of a reply with newlines.
func lockdownJoinLines(lines []string) string {
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if line != "" {
			kept = append(kept, line)
		}
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// lockdownMention renders a person for a group message: a mention that escapes the
// name, or the escaped name alone when there is no user ID.
func lockdownMention(userID int64, name string) string {
	if userID == 0 {
		return html.EscapeString(name)
	}
	return formatting.MentionHtml(userID, name)
}

// replyLockdown sends an HTML reply to the command message and logs a failure.
func replyLockdown(b *gotgbot.Bot, msg *gotgbot.Message, text string) {
	if msg == nil || text == "" {
		return
	}
	if _, err := msg.Reply(b, text, formatting.Shtml()); err != nil {
		log.Errorf("[Lockdown] reply: %v", err)
	}
}

// lockdownText translates key with the given params and logs a missing key.
func lockdownText(tr *i18n.Translator, key string, params ...i18n.TranslationParams) string {
	text, err := tr.GetString(key, params...)
	if err != nil {
		log.Errorf("[Lockdown] translate %s: %v", key, err)
	}
	return text
}

// lockdownReasonLine is the "Reason: ..." line, empty when there is no reason.
func lockdownReasonLine(tr *i18n.Translator, reason string) string {
	if reason == "" {
		return ""
	}
	line := lockdownText(tr, "lockdown_reason_line", i18n.TranslationParams{"reason": lockdownReasonToken})
	return lockdownSplice(line, lockdownReasonToken, html.EscapeString(reason))
}

// lockdownAlreadyActiveText tells the existing lockdown: since when, who started it
// and the reason. An automatic lockdown says the bot locked it on its own and names the
// trigger with its numbers instead.
func lockdownAlreadyActiveText(tr *i18n.Translator, row *models.ChatLockdown, loc *time.Location) string {
	since := row.CreatedAt
	if row.LockedAt != nil {
		since = *row.LockedAt
	}
	if lockdownStartedAutomatically(row) {
		text := lockdownText(tr, "lockdown_already_active_auto", i18n.TranslationParams{"since": lockdownTime(since, loc)})
		sentence := lockdownTriggerSentence(tr, row.TriggerKind, row.TriggerCount, row.TriggerWindow, row.TriggerPercent)
		return strings.TrimSpace(text + "\n" + sentence)
	}
	text := lockdownText(tr, "lockdown_already_active", i18n.TranslationParams{
		"since": lockdownTime(since, loc),
		"name":  lockdownNameToken,
	})
	text = lockdownSplice(text, lockdownNameToken, lockdownMention(row.StartedBy, row.StartedByName))
	if line := lockdownReasonLine(tr, row.Reason); line != "" {
		text += "\n" + line
	}
	return strings.TrimSpace(text)
}

// lockdown locks the group the command was sent in: it stores the group's raw
// permissions, then sets every default permission off, and only after Telegram
// confirmed that announces the lockdown. A second /lockdown makes no Telegram call
// and reports the lockdown that already runs.
func (m moduleStruct) lockdown(b *gotgbot.Bot, ctx *ext.Context) error {
	chat := ctx.EffectiveChat
	msg := ctx.EffectiveMessage
	actor := chat_status.GetEffectiveUser(ctx)
	if chat == nil || msg == nil || actor == nil {
		return ext.EndGroups
	}
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	reply := func(text string) error {
		replyLockdown(b, msg, text)
		return ext.EndGroups
	}
	failed := func() error { return reply(lockdownText(tr, "lockdown_state_failed")) }
	// refuse answers a refusal. Telegram's own words never reach the group: the
	// call sites log them before they refuse.
	refuse := func(key string) error { return reply(lockdownText(tr, key)) }

	// A basic group cannot honour "banned until the lift", so it is refused before
	// anything is read or written.
	if chat.Type != "supergroup" {
		return refuse("lockdown_basic_group")
	}

	active, err := lockdown.GetActiveFresh(chat.Id)
	if err != nil {
		return failed()
	}
	// A row whose lock Telegram never confirmed, and that is older than the time one
	// /lockdown takes, is a command that stopped half way. It is settled from the live
	// permissions before anything is said or started: a lock that took effect is
	// reported as the lockdown that runs, a lock that never did is dropped and a new
	// lockdown starts. A younger row may still be its own command's, and is left alone.
	if active != nil && active.LockedAt == nil && time.Since(active.UpdatedAt) > lockdownUnconfirmedGrace {
		if _, _, settleErr := settleUnconfirmedLockdown(context.Background(), b, active); settleErr != nil {
			log.Warnf("[Lockdown] unconfirmed lockdown %d of chat %d could not be settled: %v", active.ID, chat.Id, settleErr)
			return refuse("lockdown_permissions_unreadable")
		}
		if active, err = lockdown.GetActiveFresh(chat.Id); err != nil {
			return failed()
		}
	}
	if active != nil {
		return reply(lockdownAlreadyActiveText(tr, active, chatClockOf(active.ChatID)))
	}

	name := lockdownCapRunes(staffFullName(actor), lockdownNameMaxRunes)
	res := startLockdownRow(context.Background(), b, lockdownStartParams{
		Chat:        chat,
		TriggerKind: models.LockdownTriggerManual,
		Reason:      lockdownReasonFromArgs(lockdownCommandArgs(ctx)),
		StarterID:   actor.Id,
		StarterName: name,
	})
	switch res.Outcome {
	case lockdownStartNotSupergroup:
		return refuse("lockdown_basic_group")
	case lockdownStartBotCheckFailed:
		return refuse("lockdown_bot_check_failed")
	case lockdownStartBotCannotRestrict:
		return refuse("lockdown_bot_cannot_restrict")
	case lockdownStartPermissionsUnreadable:
		return refuse("lockdown_permissions_unreadable")
	case lockdownStartStateFailed:
		return failed()
	case lockdownStartAlreadyActive:
		return reply(lockdownAlreadyActiveText(tr, res.Row, chatClockOf(res.Row.ChatID)))
	case lockdownStartLockUnknown:
		return refuse("lockdown_lock_unknown")
	case lockdownStartLockFailed:
		return refuse("lockdown_lock_failed")
	case lockdownStartLiftedMeanwhile:
		return refuse("lockdown_already_lifted")
	}
	postLockdownStartEvent(b, ctx, msg, tr, actor, name, res.Row, res.BotMember)
	return ext.EndGroups
}

// lockdownDefinitiveRefusal reports whether err is Telegram's own refusal of a request:
// an answer with a 4xx code (not enough rights, bad request, a rate limit), none of
// which applies the request. Anything else, a 5xx answer included, a timeout, a dropped
// connection or an answer that cannot be decoded, leaves it unknown whether the request
// took effect.
func lockdownDefinitiveRefusal(err error) bool {
	var tgErr *gotgbot.TelegramError
	return errors.As(err, &tgErr) && tgErr.Code >= 400 && tgErr.Code < 500
}

// unlockdown lifts the group's lockdown through liftLockdownRow, which restores the
// stored permissions before it records the lift, so nothing is announced as lifted
// before it is. A recorded lift is announced through postLockdownLiftReplyEvent (the
// group's own lifted message, or today's reply); every other outcome keeps its reply.
func (m moduleStruct) unlockdown(b *gotgbot.Bot, ctx *ext.Context) error {
	chat := ctx.EffectiveChat
	msg := ctx.EffectiveMessage
	actor := chat_status.GetEffectiveUser(ctx)
	if chat == nil || msg == nil || actor == nil {
		return ext.EndGroups
	}
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	res := applyLockdownLiftOf(context.Background(), b, chat.Id, actor, 0, logActorOf(ctx, actor))
	if res.Outcome != liftApplyDone {
		replyLockdown(b, msg, lockdownLiftApplyText(tr, res, actor.Id))
		return ext.EndGroups
	}
	// A recorded lift is the group's own lifted message, or today's reply when none is
	// stored, as a reply to the command; the tally follows it as before.
	postLockdownLiftReplyEvent(b, ctx, msg, tr, actor, res)
	lockdownPostInlineTally(b, res.Row, res.Lift)
	return ext.EndGroups
}

// lockdownPostInlineTally posts the lift's tally when the caller's own liftLockdownRow
// won FinishLift: the worker then has no lift left to finish, so it would post none.
// Every lift caller calls it after its own announcement, so the tally follows the lifted
// notice exactly as it does when the worker finishes a lift, and a lift with nothing to
// report posts nothing (lockdownPostTally).
func lockdownPostInlineTally(b *gotgbot.Bot, row *models.ChatLockdown, res lockdownLiftResult) {
	if row == nil || res.Outcome != lockdownLiftDone || !res.Finished {
		return
	}
	lockdownPostTally(context.Background(), b, *row)
}

// lockdownLiftApplyOutcome is how one applyLockdownLiftOf call ended.
type lockdownLiftApplyOutcome int

const (
	// liftApplyDone means the permissions were restored and this caller recorded the lift.
	liftApplyDone lockdownLiftApplyOutcome = iota
	// liftApplyStateFailed means the chat's lockdown could not be read; nothing was done.
	liftApplyStateFailed
	// liftApplyNotActive means the chat has no lockdown to lift; no Telegram call was made.
	liftApplyNotActive
	// liftApplyInProgress means a lift was already recorded and its joiners are still
	// being unbanned; Row names the lifter and nothing was repeated.
	liftApplyInProgress
	// liftApplyRestoreFailed means Telegram did not confirm the restore; the lockdown
	// stays active.
	liftApplyRestoreFailed
	// liftApplyRecordFailed means the lift could not be recorded; the lockdown stays
	// active.
	liftApplyRecordFailed
	// liftApplyLost means the permissions were restored but another caller recorded the
	// lift first.
	liftApplyLost
)

// lockdownLiftApply is what applyLockdownLiftOf reports.
type lockdownLiftApply struct {
	Outcome lockdownLiftApplyOutcome
	// Row is the lockdown that was read; nil for liftApplyStateFailed, liftApplyNotActive and a
	// liftApplyLost that applyLockdownLiftOf returned for a lockdown other than the confirmed one.
	Row *models.ChatLockdown
	// Lift is liftLockdownRow's result; meaningful once a lift was tried.
	Lift lockdownLiftResult
	// ActorName is the name recorded as the lifter, capped to lockdownNameMaxRunes.
	ActorName string
}

// applyLockdownLiftOf lifts the lockdown of a chat for the actor and is the one lift entry
// shared by /unlockdown and the settings menu. It reads the chat's current lockdown
// fresh (active, else one still being lifted; neither makes a Telegram call) and lifts
// only through liftLockdownRow, which restores the stored permissions before the one
// conditional record. The caller has already judged the actor's authority and posts
// whatever the outcome needs said; by is who the log names. When onlyID is not zero (the
// settings menu's Lift card confirmed that lockdown) and the lockdown now current for the
// chat is another row, nothing is lifted and the outcome is liftApplyLost ("already
// lifted"), because the confirmation was for a lockdown that is gone. The row is read once,
// so no lockdown can start between the comparison and the lift.
func applyLockdownLiftOf(
	ctx context.Context, b *gotgbot.Bot, chatID int64, actor *gotgbot.User, onlyID uint, by logActor,
) lockdownLiftApply {
	row, err := lockdownCurrentLookup(chatID)
	if err != nil {
		return lockdownLiftApply{Outcome: liftApplyStateFailed}
	}
	if row == nil {
		return lockdownLiftApply{Outcome: liftApplyNotActive}
	}
	if onlyID != 0 && row.ID != onlyID {
		return lockdownLiftApply{Outcome: liftApplyLost}
	}
	if row.State == models.LockdownStateLifting {
		return lockdownLiftApply{Outcome: liftApplyInProgress, Row: row}
	}

	name := lockdownCapRunes(staffFullName(actor), lockdownNameMaxRunes)
	res := liftLockdownRow(ctx, b, row, actor.Id, name, by)
	out := lockdownLiftApply{Outcome: liftApplyDone, Row: row, Lift: res, ActorName: name}
	switch res.Outcome {
	case lockdownLiftRestoreFailed:
		out.Outcome = liftApplyRestoreFailed
	case lockdownLiftRecordFailed:
		out.Outcome = liftApplyRecordFailed
	case lockdownLiftLost:
		out.Outcome = liftApplyLost
	}
	return out
}

// lockdownLiftApplyText is the reply for one applyLockdownLiftOf result, exactly as
// /unlockdown sends it. The lifter's name and a lift in progress's lifter are escaped
// and spliced in after the translation.
func lockdownLiftApplyText(tr *i18n.Translator, r lockdownLiftApply, actorID int64) string {
	switch r.Outcome {
	case liftApplyStateFailed:
		return lockdownText(tr, "lockdown_state_failed")
	case liftApplyNotActive:
		return lockdownText(tr, "lockdown_not_active")
	case liftApplyInProgress:
		var lifterID int64
		var lifterName string
		if r.Row != nil {
			if r.Row.LiftedBy != nil {
				lifterID = *r.Row.LiftedBy
			}
			lifterName = r.Row.LiftedByName
		}
		text := lockdownText(tr, "lockdown_lift_in_progress", i18n.TranslationParams{"name": lockdownNameToken})
		return lockdownSplice(text, lockdownNameToken, lockdownMention(lifterID, lifterName))
	case liftApplyRestoreFailed:
		return lockdownText(tr, "lockdown_restore_failed")
	case liftApplyRecordFailed:
		return lockdownText(tr, "lockdown_lift_record_failed")
	case liftApplyLost:
		return lockdownText(tr, "lockdown_already_lifted")
	}
	return lockdownLiftedText(tr, actorID, r.ActorName, r.Lift)
}

// lockdownLiftOutcome is how one lift attempt ended.
type lockdownLiftOutcome int

const (
	// lockdownLiftDone means the permissions were restored and this caller recorded
	// the lift.
	lockdownLiftDone lockdownLiftOutcome = iota
	// lockdownLiftRestoreFailed means Telegram did not confirm the restore. The
	// lockdown stays active and nobody is unbanned.
	lockdownLiftRestoreFailed
	// lockdownLiftRecordFailed means the lift could not be recorded. The lockdown
	// stays active.
	lockdownLiftRecordFailed
	// lockdownLiftLost means the permissions were restored but another caller
	// recorded the lift first.
	lockdownLiftLost
)

// lockdownLiftResult is what liftLockdownRow reports. Finished and Unbanning are only
// meaningful for lockdownLiftDone.
type lockdownLiftResult struct {
	Outcome lockdownLiftOutcome
	// ManualChange is true when the live permissions were not the locked set.
	ManualChange bool
	// Finished is true when no joiner was left to handle, so the lockdown is lifted.
	Finished bool
	// Unbanning is how many removed joiners the worker is now unbanning.
	Unbanning int64
}

// lockdownRelockAfterLostLift repairs the narrow window left after the re-read in
// liftLockdownRow: this call restored row's permissions and then lost the record to
// another lift, and a newer lockdown of the chat may already be confirmed in between.
// The restore would have unlocked the group under it, so its locked permissions are sent
// again. Best effort: a failed read or call is only logged.
func lockdownRelockAfterLostLift(ctx context.Context, b *gotgbot.Bot, row *models.ChatLockdown) {
	active, err := lockdown.GetActiveFresh(row.ChatID)
	if err != nil {
		log.Warnf("[Lockdown] active lockdown of chat %d could not be read after a lost lift: %v", row.ChatID, err)
		return
	}
	if active == nil || active.ID == row.ID || active.LockedAt == nil || active.LockedPermissions == "" {
		return
	}
	if err := setLockdownPermissions(ctx, b, active.ChatID, active.LockedPermissions); err != nil {
		log.Warnf("[Lockdown] lockdown %d of chat %d could not be locked again after a lost lift: %v", active.ID, active.ChatID, err)
	}
}

// liftLockdownRow lifts the lockdown of row for the actor. It is the only caller of the
// lockdownBeginLift seam, shared by /unlockdown and the alert's Lift Confirm. The order
// is the safety property: it sends the stored raw permissions back first, and only when
// Telegram confirmed that does it record the lift (who lifted, and whether the live
// permissions had been changed by hand) through the one conditional update that lets
// exactly one caller win. A failed restore or a failed record write leaves the
// lockdown active, so nothing ends a lockdown that was not really lifted. Once the lift
// is recorded it finishes at once when no joiner is left to unban; otherwise it wakes
// the worker. The caller has already judged the actor's authority and that the
// lockdown is active. The recorded lift is posted to the log channel here, naming by.
func liftLockdownRow(
	ctx context.Context, b *gotgbot.Bot, row *models.ChatLockdown, actorID int64, actorName string, by logActor,
) lockdownLiftResult {
	// Was the group reopened by hand? A failed read only skips the comparison and
	// never blocks the lift. Before Telegram confirmed the lock the permissions may
	// not have changed yet, so there is nothing to compare.
	manualChange := false
	if row.LockedAt != nil {
		live, err := fetchLockdownChat(ctx, b, row.ChatID)
		if err != nil {
			log.Warnf("[Lockdown] getChat for chat %d before the lift failed: %v", row.ChatID, err)
		} else if lockdownHasPermissions(live.Permissions) {
			if same, cmpErr := samePermissions(string(live.Permissions), row.LockedPermissions); cmpErr == nil {
				manualChange = !same
			}
		}
	}

	// The caller read row before the authority checks and the comparison above. Another
	// admin may have lifted it meanwhile and a new lockdown started; restoring this row's
	// permissions then would unlock the group under the new lockdown (LKR-05). So it is
	// read again right before the restore: a lockdown no longer active sends nothing and
	// is a lost lift, and an unreadable one changes nothing.
	current, err := lockdown.GetFresh(row.ID)
	if err != nil {
		log.Warnf("[Lockdown] lockdown %d could not be re-read before the restore: %v", row.ID, err)
		return lockdownLiftResult{Outcome: lockdownLiftRestoreFailed, ManualChange: manualChange}
	}
	if current == nil || current.State != models.LockdownStateActive {
		return lockdownLiftResult{Outcome: lockdownLiftLost, ManualChange: manualChange}
	}

	// Restore first. A refusal leaves the lockdown active and unbans nobody.
	if err := setLockdownPermissions(ctx, b, row.ChatID, row.PrePermissions); err != nil {
		log.Warnf("[Lockdown] restore for chat %d failed: %v", row.ChatID, err)
		return lockdownLiftResult{Outcome: lockdownLiftRestoreFailed, ManualChange: manualChange}
	}

	won, err := lockdownBeginLift(row.ID, actorID, actorName, manualChange)
	if err != nil {
		log.Errorf("[Lockdown] lift of lockdown %d could not be recorded: %v", row.ID, err)
		return lockdownLiftResult{Outcome: lockdownLiftRecordFailed, ManualChange: manualChange}
	}
	if !won {
		lockdownRelockAfterLostLift(ctx, b, row)
		return lockdownLiftResult{Outcome: lockdownLiftLost, ManualChange: manualChange}
	}
	res := lockdownLiftResult{Outcome: lockdownLiftDone, ManualChange: manualChange}
	// Deferred, so the post counts the joiners left to unban.
	defer func() { logLockdownLifted(b, *row, by, res) }()
	// A ban whose answer was a failure may have landed, so it goes to the worker's
	// live-checked unban instead of letting FinishLift pass it by. A failed write
	// leaves the lift unfinished; the worker routes them on its next cycle.
	if _, routeErr := lockdown.RouteUncertainBans(row.ID); routeErr != nil {
		log.Errorf("[Lockdown] uncertain bans of lockdown %d were not routed to the unban: %v", row.ID, routeErr)
		wakeLockdownWorker()
		return res
	}
	res.Finished, err = lockdown.FinishLift(row.ID)
	if err != nil {
		log.Errorf("[Lockdown] lockdown %d lift was not finished: %v", row.ID, err)
	}
	if !res.Finished {
		// Joiners are left to handle: the worker cancels the ones not yet banned,
		// unbans the lockdown's own bans and posts the tally.
		wakeLockdownWorker()
		if tally, tallyErr := lockdown.TallyJoiners(row.ID); tallyErr != nil {
			log.Errorf("[Lockdown] joiners of lockdown %d could not be counted: %v", row.ID, tallyErr)
		} else {
			res.Unbanning = tally[models.JoinerStateBanned]
		}
	}
	return res
}

// lockdownLiftedText is the public notice of a lift that was recorded: who lifted it,
// a note when the permissions had been changed by hand, and how many removed joiners
// are being unbanned.
func lockdownLiftedText(tr *i18n.Translator, actorID int64, actorName string, res lockdownLiftResult) string {
	text := lockdownText(tr, "lockdown_lifted", i18n.TranslationParams{"name": lockdownNameToken})
	lines := []string{lockdownSplice(text, lockdownNameToken, lockdownMention(actorID, actorName))}
	if res.ManualChange {
		lines = append(lines, lockdownText(tr, "lockdown_lifted_manual_change"))
	}
	if !res.Finished && res.Unbanning > 0 {
		lines = append(lines, lockdownText(tr, "lockdown_lifted_unbanning", i18n.TranslationParams{"count": res.Unbanning}))
	}
	return lockdownJoinLines(lines)
}

// LoadLockdown registers /lockdown, /unlockdown and /lockdownstatus, and the join
// guard that handles everyone who joins a locked group.
func LoadLockdown(dispatcher *ext.Dispatcher) {
	SetModuleEnabled(lockdownModule.moduleName, true)

	loadLockdownGuard(dispatcher)
	// The flood watcher sits at group -4: after the join guard (-7) and fed-ban (-6),
	// before the staff watchers (-3), aispam, antiflood, locks and blacklists, so a
	// message those later end was already counted. It never ends a message's handling.
	dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, lockdownModule.raidFloodWatcher), raidFloodGroup)
	// The album collector follows the flood watcher in the same group (moderation_album.go).
	dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, lockdownModule.albumCollector), raidFloodGroup)
	// The raid AI candidate watcher sits at group 2, between the commands at 0 (a handled
	// command ends the update first) and aispam at 3. It never ends an update.
	dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, unlessCommandJudged(lockdownModule.raidAIWatcher)).SetAllowEdited(true), raidAIGroup)
	// The late flood watcher sits after every other group and counts the slash-prefixed
	// texts that reach it: a command the bot handles ends the update first (D-07).
	dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, lockdownModule.raidFloodLateWatcher), raidFloodLateGroup)
	helpers.WrapCommand(dispatcher, lockdownDesc, pipelineHandler(lockdownModule.lockdown))
	helpers.WrapCommand(dispatcher, unlockdownDesc, pipelineHandler(lockdownModule.unlockdown))
	helpers.WrapCommand(dispatcher, lockdownStatusDesc, pipelineHandler(lockdownModule.lockdownStatus))
	helpers.WrapCommand(dispatcher, autolockdownDesc, pipelineHandler(lockdownModule.autolockdown))
	// The alert's Lift button also sits on the copy posted in the group's log channel,
	// and gotgbot drops a callback from a channel message unless the handler allows it.
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix("lockdown|"), lockdownModule.lockdownAlertCallback).SetAllowChannel(true))
}

func init() {
	RegisterLegacyModule("Lockdown", 238, LoadLockdown)
	// An anonymous admin proves who they are first; the proof re-enters here as the
	// person who tapped, and the same live check runs for them.
	RegisterAnonymousAdminHandler("lockdown", anonPipelineHandler(lockdownDesc, lockdownModule.lockdown))
	RegisterAnonymousAdminHandler("unlockdown", anonPipelineHandler(unlockdownDesc, lockdownModule.unlockdown))
	RegisterAnonymousAdminHandler("lockdownstatus", anonPipelineHandler(lockdownStatusDesc, lockdownModule.lockdownStatus))
	RegisterAnonymousAdminHandler("autolockdown", anonPipelineHandler(autolockdownDesc, lockdownModule.autolockdown))
}
