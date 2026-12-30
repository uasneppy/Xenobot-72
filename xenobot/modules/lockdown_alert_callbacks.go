package modules

import (
	"context"
	"errors"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lockdown"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// The lockdown| buttons act on another group than the one they sit in, so nothing the
// press carries is an authority. The handler loads the alert copy row named by r and its
// lockdown fresh, takes the locked chat from the lockdown row, and judges the presser by
// a live getChatMember of that chat. Confirm cards keep no state: the asker u and the
// expiry e travel in the callback data, so the buttons work with Redis down, and every
// fact that matters is checked live again at Confirm.

// lockdownAlertCallback dispatches the lockdown| buttons. Every path answers the query
// exactly once.
func (m moduleStruct) lockdownAlertCallback(b *gotgbot.Bot, ctx *ext.Context) error {
	query, ok := callbackQueryFromContext(ctx)
	if !ok {
		return ext.EndGroups
	}
	decoded, ok := decodeCallbackData(query.Data, lockdownCallbackNamespace)
	if !ok || query.Message == nil {
		return answerInvalidCallback(b, ctx, query)
	}
	fields := decoded.Fields
	fallback := ctxTr(ctx)

	// A Telegram service identity is refused before any read or lookup. A callback's
	// sender is the real pressing user, so this is defence in depth (D-05).
	if staffServiceUserIDs[query.From.Id] {
		answerStaffCallback(b, query, lockdownText(fallback, "lockdown_alert_post_as_yourself"), true)
		return ext.EndGroups
	}

	id, ok := lockdownParseCopyID(fields)
	if !ok {
		answerStaffCallback(b, query, lockdownText(fallback, "lockdown_alert_expired"), false)
		return ext.EndGroups
	}
	slot, err := lockdown.GetAlertSlotFresh(id)
	if err != nil {
		answerStaffCallback(b, query, lockdownText(fallback, "lockdown_alert_check_failed"), true)
		return ext.EndGroups
	}
	if slot == nil {
		answerStaffCallback(b, query, lockdownText(fallback, "lockdown_alert_expired"), false)
		return ext.EndGroups
	}
	// A copy row is honoured only on the chat it was posted in, so forged or replayed
	// data never reaches a lookup.
	if slot.DestChatID != query.Message.GetChat().Id {
		answerStaffCallback(b, query, lockdownText(fallback, "lockdown_alert_expired"), false)
		return ext.EndGroups
	}
	tr := lockdownSlotTranslator(slot)
	ld, err := lockdown.GetFresh(slot.LockdownID)
	if err != nil {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_check_failed"), true)
		return ext.EndGroups
	}
	if ld == nil {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_expired"), false)
		return ext.EndGroups
	}

	// A confirm card's Confirm and Cancel are honoured only on a card of this copy: a
	// message that replies to the copy and is not the copy itself. Callback data is not
	// authenticated, so the same data sent on the alert copy or on any other message
	// would otherwise edit that message.
	if lockdownCardAction(fields["a"]) && !lockdownIsCardOf(query, slot) {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_expired"), false)
		return ext.EndGroups
	}

	// A button of a lockdown that is lifting or lifted does nothing but say so. This runs
	// before any action and before any lookup of the chat's current lockdown: the copy row
	// names its own lockdown, so an old alert can never reach a newer one.
	if ld.State != models.LockdownStateActive {
		return m.lockdownStalePress(b, query, tr, slot, ld)
	}

	switch fields["a"] {
	case lockdownActLiftAsk:
		return m.lockdownLiftAsk(b, query, tr, slot, ld)
	case lockdownActLiftConfirm:
		return m.lockdownLiftConfirm(b, query, tr, slot, ld, fields)
	case lockdownActBanAsk:
		return m.lockdownBanAsk(b, query, tr, slot, ld)
	case lockdownActBanConfirm:
		return m.lockdownBanConfirm(b, query, tr, slot, ld, fields)
	case lockdownActRevokeAsk:
		return m.lockdownRevokeAsk(b, query, tr, slot, ld)
	case lockdownActRevokeConfirm:
		return m.lockdownRevokeConfirm(b, query, tr, slot, ld, fields)
	case lockdownActCancel:
		return m.lockdownCardCancel(b, query, tr, fields)
	}
	answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_expired"), false)
	return ext.EndGroups
}

// lockdownCardAction reports whether act is a button of a confirm card (a Confirm or
// the shared Cancel), as opposed to a button of the alert copy itself.
func lockdownCardAction(act string) bool {
	switch act {
	case lockdownActLiftConfirm, lockdownActBanConfirm, lockdownActRevokeConfirm, lockdownActCancel:
		return true
	}
	return false
}

// lockdownIsCardOf reports whether the pressed message is a confirm card of the alert
// copy slot: a message of the copy's chat, not the copy itself, that replies to the
// copy. Every card is posted as such a reply, and Telegram hands the pressed message
// over with the message it replies to.
func lockdownIsCardOf(query *gotgbot.CallbackQuery, slot *models.ChatLockdownAlert) bool {
	var pressed *gotgbot.Message
	switch msg := query.Message.(type) {
	case gotgbot.Message:
		pressed = &msg
	case *gotgbot.Message:
		pressed = msg
	}
	if pressed == nil || slot.MessageID <= 0 {
		return false
	}
	if pressed.Chat.Id != slot.DestChatID || pressed.MessageId == slot.MessageID {
		return false
	}
	return pressed.ReplyToMessage != nil && pressed.ReplyToMessage.MessageId == slot.MessageID
}

// lockdownParseCopyID reads the alert copy row ID r: an integer from 1 to the largest
// 63-bit value. Anything else is not ok, and the dispatcher answers it as no longer valid
// before any read.
func lockdownParseCopyID(fields map[string]string) (uint, bool) {
	id, err := strconv.ParseUint(fields["r"], 10, 63)
	if err != nil || id == 0 {
		return 0, false
	}
	return uint(id), true
}

// lockdownParseAsker reads the asker u: a positive 63-bit integer.
func lockdownParseAsker(fields map[string]string) (int64, bool) {
	asker, err := strconv.ParseInt(fields["u"], 10, 64)
	if err != nil || asker <= 0 {
		return 0, false
	}
	return asker, true
}

// lockdownParseCardFields reads a Confirm card's asker u and expiry e (unix minutes).
// Both must be positive 63-bit integers; anything else is not ok.
func lockdownParseCardFields(fields map[string]string) (asker int64, expiryMinute int64, ok bool) {
	asker, ok = lockdownParseAsker(fields)
	if !ok {
		return 0, 0, false
	}
	expiryMinute, err := strconv.ParseInt(fields["e"], 10, 64)
	if err != nil || expiryMinute <= 0 {
		return 0, 0, false
	}
	return asker, expiryMinute, true
}

// lockdownStalePress answers a press on any button of a lockdown that is lifting or
// lifted: "Already lifted by X at T", and nothing else. When the pressed message is the
// alert copy itself it is closed at once (edited to its lifted state, buttons gone);
// otherwise it is a confirm card, which is edited to the same text. No card is posted,
// nothing is lifted and the chat's current lockdown is never looked at.
func (m moduleStruct) lockdownStalePress(
	b *gotgbot.Bot, query *gotgbot.CallbackQuery, tr *i18n.Translator,
	slot *models.ChatLockdownAlert, ld *models.ChatLockdown,
) error {
	answerStaffCallback(b, query, lockdownAlreadyLiftedText(tr, ld, false, lockdownSlotClock(slot)), false)
	if query.Message.GetChat().Id == slot.DestChatID && query.Message.GetMessageId() == slot.MessageID {
		lockdownCloseSlotNow(context.Background(), b, slot, ld)
		return ext.EndGroups
	}
	// Only a confirm card of this copy is edited; any other message the data was sent
	// on is left as it is.
	if lockdownIsCardOf(query, slot) {
		editStaffCallbackMessage(b, query, lockdownAlreadyLiftedText(tr, lockdownShownRow(b, tr, slot, ld), true, lockdownSlotClock(slot)))
	}
	return ext.EndGroups
}

// lockdownButtonAuthority judges who pressed a button of a lockdown alert: a live
// getChatMember of the locked chat (taken from the lockdown row, never from the chat the
// button sits in), creator or administrator with can_restrict_members. The admin cache
// never authorizes, and a failed lookup refuses. When it refuses, refusalKey is the
// locale key of the reason. anonymous says the presser is hidden as an admin of the chat.
func lockdownButtonAuthority(b *gotgbot.Bot, chatID, userID int64) (ok, anonymous bool, refusalKey string) {
	member, err := lockdownLivePresser(b, chatID, userID)
	if err != nil {
		log.Warnf("[Lockdown] live check of user %d in chat %d for an alert button failed: %v", userID, chatID, err)
		return false, false, "lockdown_alert_check_failed"
	}
	switch staffIssuerSkipReason(member) {
	case "":
		return true, member.IsAnonymous, ""
	case staffReasonSkipIssuerNoRight:
		return false, false, "lockdown_alert_no_restrict"
	}
	return false, false, "lockdown_alert_not_admin"
}

// lockdownCardName is the presser on a card: an anonymous admin is not named on a card in the log
// channel.
func lockdownCardName(tr *i18n.Translator, slot *models.ChatLockdownAlert, anonymous bool, id int64, name string) string {
	if anonymous && slot.Dest == models.AlertDestLog {
		return html.EscapeString(logWord(tr, "eventmsg_admin_anon", nil))
	}
	return lockdownMention(id, name)
}

// lockdownAlreadyLiftedText says who lifted the lockdown and when. asHTML escapes the
// name and mentions the lifter, for a card; otherwise it is plain text, for a toast.
func lockdownAlreadyLiftedText(tr *i18n.Translator, ld *models.ChatLockdown, asHTML bool, loc *time.Location) string {
	when := ld.UpdatedAt
	if ld.LiftStartedAt != nil {
		when = *ld.LiftStartedAt
	}
	text := lockdownText(tr, "lockdown_alert_already_lifted", i18n.TranslationParams{
		"name": lockdownNameToken,
		"time": lockdownTime(when, loc),
	})
	name := ld.LiftedByName
	switch {
	case !asHTML:
	case ld.LiftedBy != nil:
		name = lockdownMention(*ld.LiftedBy, name)
	default:
		name = html.EscapeString(name)
	}
	return lockdownSplice(text, lockdownNameToken, name)
}

// lockdownGroupText translates key with the locked group's label spliced in after the
// translation.
func lockdownGroupText(tr *i18n.Translator, key string, ld *models.ChatLockdown, extra ...string) string {
	text := lockdownText(tr, key, i18n.TranslationParams{"group": lockdownGroupPlaceholder, "name": lockdownNameToken})
	pairs := append([]string{lockdownGroupPlaceholder, lockdownGroupLabel(ld)}, extra...)
	return lockdownSplice(text, pairs...)
}

// lockdownLiftAsk answers the alert's Lift lockdown button. A lockdown that is no longer
// active is answered as lifted. Otherwise the presser must be a live creator or
// administrator with can_restrict_members of the locked group, and gets a confirm card,
// a reply to the alert that only they can use.
func (m moduleStruct) lockdownLiftAsk(
	b *gotgbot.Bot, query *gotgbot.CallbackQuery, tr *i18n.Translator,
	slot *models.ChatLockdownAlert, ld *models.ChatLockdown,
) error {
	if ld.State != models.LockdownStateActive {
		answerStaffCallback(b, query, lockdownAlreadyLiftedText(tr, ld, false, lockdownSlotClock(slot)), false)
		return ext.EndGroups
	}
	if ok, _, key := lockdownButtonAuthority(b, ld.ChatID, query.From.Id); !ok {
		answerStaffCallback(b, query, lockdownText(tr, key), true)
		return ext.EndGroups
	}

	asker := strconv.FormatInt(query.From.Id, 10)
	copyID := strconv.FormatUint(uint64(slot.ID), 10)
	expiry := strconv.FormatInt(time.Now().Add(lockdownCardLifetime).Unix()/60, 10)
	confirmData := encodeCallbackData(lockdownCallbackNamespace, map[string]string{
		"a": lockdownActLiftConfirm, "r": copyID, "u": asker, "e": expiry,
	})
	cancelData := encodeCallbackData(lockdownCallbackNamespace, map[string]string{
		"a": lockdownActCancel, "r": copyID, "u": asker,
	})
	if confirmData == "" || cancelData == "" {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_check_failed"), true)
		return ext.EndGroups
	}

	answerStaffCallback(b, query, "", false)
	if _, err := b.SendMessage(query.Message.GetChat().Id, lockdownGroupText(tr, "lockdown_alert_lift_ask", ld), &gotgbot.SendMessageOpts{
		ParseMode:          formatting.HTML,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		ReplyParameters: &gotgbot.ReplyParameters{
			MessageId:                query.Message.GetMessageId(),
			AllowSendingWithoutReply: true,
		},
		ReplyMarkup: gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
			{Text: lockdownText(tr, "lockdown_alert_btn_confirm"), CallbackData: confirmData},
			{Text: lockdownText(tr, "lockdown_alert_btn_cancel"), CallbackData: cancelData},
		}}},
	}); err != nil {
		log.Warnf("[Lockdown] lift confirm card for lockdown %d could not be posted: %v", ld.ID, err)
	}
	return ext.EndGroups
}

// lockdownLiftConfirm runs the lift for the person who asked. The card's u field must be
// the presser; the lockdown and the presser's rights are read again live, and the lift
// itself is liftLockdownRow, the same path as /unlockdown, so the stored permissions go
// back before the lift is recorded. Every outcome is told on the card, which is edited to
// its final text and never deleted.
func (m moduleStruct) lockdownLiftConfirm(
	b *gotgbot.Bot, query *gotgbot.CallbackQuery, tr *i18n.Translator,
	slot *models.ChatLockdownAlert, ld *models.ChatLockdown, fields map[string]string,
) error {
	asker, expiryMinute, ok := lockdownParseCardFields(fields)
	if !ok {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_expired"), false)
		return ext.EndGroups
	}
	if asker != query.From.Id {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_not_yours"), true)
		return ext.EndGroups
	}
	// Expiry is lazy: the minute travels in the data, no timer and no Redis key.
	if expiryMinute < time.Now().Unix()/60 {
		answerStaffCallback(b, query, "", false)
		editStaffCallbackMessage(b, query, lockdownText(tr, "lockdown_alert_card_expired"))
		return ext.EndGroups
	}
	answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_working"), false)

	if ld.State != models.LockdownStateActive {
		editStaffCallbackMessage(b, query, lockdownAlreadyLiftedText(tr, lockdownShownRow(b, tr, slot, ld), true, lockdownPressClock(query, ld)))
		return ext.EndGroups
	}
	ok, anonymous, key := lockdownButtonAuthority(b, ld.ChatID, query.From.Id)
	if !ok {
		editStaffCallbackMessage(b, query, lockdownText(tr, key))
		return ext.EndGroups
	}

	name := lockdownCapRunes(staffFullName(&query.From), lockdownNameMaxRunes)
	res := liftLockdownRow(context.Background(), b, ld, query.From.Id, name, logActorOf(nil, &query.From))
	switch res.Outcome {
	case lockdownLiftRestoreFailed:
		editStaffCallbackMessage(b, query, lockdownGroupText(tr, "lockdown_alert_restore_failed", ld))
		return ext.EndGroups
	case lockdownLiftRecordFailed:
		editStaffCallbackMessage(b, query, lockdownGroupText(tr, "lockdown_alert_record_failed", ld))
		return ext.EndGroups
	case lockdownLiftLost:
		// Another admin recorded the lift first; who and when are read fresh.
		current, err := lockdown.GetFresh(ld.ID)
		if err != nil || current == nil {
			log.Warnf("[Lockdown] lockdown %d could not be read after a lost lift: %v", ld.ID, err)
			current = ld
		}
		editStaffCallbackMessage(b, query, lockdownAlreadyLiftedText(tr, lockdownShownRow(b, tr, slot, current), true, lockdownPressClock(query, ld)))
		return ext.EndGroups
	}

	done := lockdownGroupText(tr, "lockdown_alert_lift_done", ld, lockdownNameToken, lockdownCardName(tr, slot, anonymous, query.From.Id, name))
	// In the locked group itself the card is the public notice.
	inGroup := query.Message.GetChat().Id == ld.ChatID
	if inGroup {
		done = lockdownLiftedText(tr, query.From.Id, name, res)
	}
	editStaffCallbackMessage(b, query, done)
	lockdownAnnounceLift(b, ld, query.From.Id, name, res, !inGroup)
	lockdownPostInlineTally(b, ld, res)
	return ext.EndGroups
}

// lockdownAnnounceLift announces a lift that was recorded: first a wake of the lockdown
// worker, so the joiners left to unban are handled at once and neither the message read
// nor a custom send delays the worker's close step (D-23), then the public lift notice in
// the locked group's own language through postLockdownLiftEvent: the group's own lifted
// message when one is stored, else today's lockdown_lifted notice posted through
// lockdownPostLiftNotice (under the lockdown pacer, a failure only logged). The alert's
// Lift Confirm and a private settings menu's Lift both announce through it, so a lift by
// button is never silent unless the group silenced the message (D-26). withDefault is false
// when the group already reads who lifted the lockdown on the card that was pressed there; then
// only the group's own message is posted, as after a menu opened in the group.
func lockdownAnnounceLift(b *gotgbot.Bot, ld *models.ChatLockdown, actorID int64, actorName string, res lockdownLiftResult, withDefault bool) {
	wakeLockdownWorker()
	postLockdownLiftEvent(b, ld, actorID, actorName, res, withDefault)
}

// lockdownBanText translates a Ban card key with the account count and the locked
// group's label, which goes in after the translation.
func lockdownBanText(tr *i18n.Translator, key string, ld *models.ChatLockdown, count int64) string {
	text := lockdownText(tr, key, i18n.TranslationParams{
		"count": strconv.FormatInt(count, 10),
		"group": lockdownGroupPlaceholder,
	})
	return lockdownSplice(text, lockdownGroupPlaceholder, lockdownGroupLabel(ld))
}

// lockdownBanAsk answers the alert's Ban recent joiners button. The presser must be a
// live creator or administrator with can_restrict_members of the locked group. The
// approved users are read fresh: when they cannot be read nothing is offered, because a
// permanent ban must not be able to reach an approved user. The card says how many
// accounts a run would act on and is a reply to the pressed message; only the asker can
// confirm it. Nothing is stored until Confirm.
func (m moduleStruct) lockdownBanAsk(
	b *gotgbot.Bot, query *gotgbot.CallbackQuery, tr *i18n.Translator,
	slot *models.ChatLockdownAlert, ld *models.ChatLockdown,
) error {
	if ld.State != models.LockdownStateActive {
		answerStaffCallback(b, query, lockdownAlreadyLiftedText(tr, ld, false, lockdownSlotClock(slot)), false)
		return ext.EndGroups
	}
	if ok, _, key := lockdownButtonAuthority(b, ld.ChatID, query.From.Id); !ok {
		answerStaffCallback(b, query, lockdownText(tr, key), true)
		return ext.EndGroups
	}
	excluded, err := lockdownBanExcluded(b, ld.ChatID)
	if err != nil {
		log.Warnf("[Lockdown] the approved users of chat %d could not be read for a Ban press: %v", ld.ChatID, err)
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_ban_check_failed"), true)
		return ext.EndGroups
	}
	count, err := lockdown.CountBanCandidatesFresh(ld.ID, excluded)
	if err != nil {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_check_failed"), true)
		return ext.EndGroups
	}
	if count == 0 {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_ban_nothing"), true)
		return ext.EndGroups
	}

	asker := strconv.FormatInt(query.From.Id, 10)
	copyID := strconv.FormatUint(uint64(slot.ID), 10)
	expiry := strconv.FormatInt(time.Now().Add(lockdownCardLifetime).Unix()/60, 10)
	confirmData := encodeCallbackData(lockdownCallbackNamespace, map[string]string{
		"a": lockdownActBanConfirm, "r": copyID, "u": asker, "e": expiry,
	})
	cancelData := encodeCallbackData(lockdownCallbackNamespace, map[string]string{
		"a": lockdownActCancel, "r": copyID, "u": asker,
	})
	if confirmData == "" || cancelData == "" {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_check_failed"), true)
		return ext.EndGroups
	}

	answerStaffCallback(b, query, "", false)
	if _, err := b.SendMessage(query.Message.GetChat().Id, lockdownBanText(tr, "lockdown_ban_ask", ld, count), &gotgbot.SendMessageOpts{
		ParseMode:          formatting.HTML,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		ReplyParameters: &gotgbot.ReplyParameters{
			MessageId:                query.Message.GetMessageId(),
			AllowSendingWithoutReply: true,
		},
		ReplyMarkup: gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
			{Text: lockdownText(tr, "lockdown_alert_btn_confirm"), CallbackData: confirmData},
			{Text: lockdownText(tr, "lockdown_alert_btn_cancel"), CallbackData: cancelData},
		}}},
	}); err != nil {
		log.Warnf("[Lockdown] ban confirm card for lockdown %d could not be posted: %v", ld.ID, err)
	}
	return ext.EndGroups
}

// lockdownBanConfirm starts the ban run for the person who asked. The card's u field must
// be the presser; the lockdown, the presser's rights and the approved users are read
// again live. The card is edited to the running text first, then StartBanRun queues the
// burst (approved users and the bot left out; people an admin let in are marked skipped
// there) and stores the card with the run so the worker can report on it. The worker does
// the bans and edits the card last, with the result. Every refusal is told on the card,
// which is edited and never deleted.
func (m moduleStruct) lockdownBanConfirm(
	b *gotgbot.Bot, query *gotgbot.CallbackQuery, tr *i18n.Translator,
	slot *models.ChatLockdownAlert, ld *models.ChatLockdown, fields map[string]string,
) error {
	asker, expiryMinute, ok := lockdownParseCardFields(fields)
	if !ok {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_expired"), false)
		return ext.EndGroups
	}
	if asker != query.From.Id {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_not_yours"), true)
		return ext.EndGroups
	}
	if expiryMinute < time.Now().Unix()/60 {
		answerStaffCallback(b, query, "", false)
		editStaffCallbackMessage(b, query, lockdownText(tr, "lockdown_alert_card_expired"))
		return ext.EndGroups
	}
	answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_working"), false)

	if ld.State != models.LockdownStateActive {
		editStaffCallbackMessage(b, query, lockdownAlreadyLiftedText(tr, lockdownShownRow(b, tr, slot, ld), true, lockdownSlotClock(slot)))
		return ext.EndGroups
	}
	ok, anonymous, key := lockdownButtonAuthority(b, ld.ChatID, query.From.Id)
	if !ok {
		editStaffCallbackMessage(b, query, lockdownText(tr, key))
		return ext.EndGroups
	}
	excluded, err := lockdownBanExcluded(b, ld.ChatID)
	if err != nil {
		log.Warnf("[Lockdown] the approved users of chat %d could not be read for a Ban confirm: %v", ld.ChatID, err)
		editStaffCallbackMessage(b, query, lockdownText(tr, "lockdown_ban_check_failed"))
		return ext.EndGroups
	}

	// The card shows the running text before the run exists. The worker is the only one
	// that edits the card after that (with the result), and it cannot start before
	// StartBanRun below, so this edit can never land on top of a finished run's result.
	// A refusal below overwrites the running text with its own. With nobody to count the
	// card is left as it is and StartBanRun alone decides (busy or nothing left).
	count, err := lockdown.CountBanCandidatesFresh(ld.ID, excluded)
	if err != nil {
		editStaffCallbackMessage(b, query, lockdownText(tr, "lockdown_alert_check_failed"))
		return ext.EndGroups
	}
	if count > 0 {
		editStaffCallbackMessage(b, query, lockdownBanText(tr, "lockdown_ban_running", ld, count))
	}

	// The card's place is stored with the run in the same insert, so a worker that picks
	// the run up at once already knows where to report.
	// An anonymous admin is stored as the Group Anonymous Bot: the run's record never names them.
	starter, starterName := query.From.Id, lockdownCapRunes(staffFullName(&query.From), lockdownNameMaxRunes)
	if anonymous {
		starter, starterName = lockdownGroupAnonymousBot, ""
	}
	run := &models.ChatLockdownBanRun{
		LockdownID:    ld.ID,
		ChatID:        ld.ChatID,
		StartedBy:     starter,
		StartedByName: starterName,
		CardChatID:    query.Message.GetChat().Id,
		CardMsgID:     query.Message.GetMessageId(),
		CardDest:      slot.Dest,
	}
	started, queued, err := lockdown.StartBanRun(run, excluded)
	switch {
	case err != nil:
		editStaffCallbackMessage(b, query, lockdownText(tr, "lockdown_ban_start_failed"))
		return ext.EndGroups
	case !started:
		editStaffCallbackMessage(b, query, lockdownText(tr, "lockdown_ban_busy"))
		return ext.EndGroups
	case queued == 0:
		editStaffCallbackMessage(b, query, lockdownText(tr, "lockdown_ban_nothing"))
		return ext.EndGroups
	}

	wakeLockdownWorker()
	return ext.EndGroups
}

// lockdownInviteAuthority judges who pressed Revoke link: a live getChatMember of the
// locked chat (taken from the lockdown row), creator or administrator with
// can_invite_users. The right that matters is the one to manage invite links, not the
// restrict right of the Lift and Ban buttons. The admin cache never authorizes, and a
// failed lookup refuses. When it refuses, refusalKey is the locale key of the reason.
func lockdownInviteAuthority(b *gotgbot.Bot, chatID, userID int64) (ok, anonymous bool, refusalKey string) {
	member, err := lockdownLivePresser(b, chatID, userID)
	if err != nil {
		log.Warnf("[Lockdown] live check of user %d in chat %d for Revoke link failed: %v", userID, chatID, err)
		return false, false, "lockdown_alert_check_failed"
	}
	switch {
	case member.Status == gotgbot.ChatMemberStatusCreator:
		return true, member.IsAnonymous, ""
	case member.Status == gotgbot.ChatMemberStatusAdministrator && member.CanInviteUsers:
		return true, member.IsAnonymous, ""
	}
	return false, false, "lockdown_revoke_not_admin"
}

// lockdownRevokeRefusalKey is the locale key of the plain sentence that tells staff why a
// revoke failed. A rate limit (the pacer refused, or Telegram kept answering 429) is
// "busy". Only descriptions that name the cause are mapped: "not enough rights" and
// CHAT_ADMIN_REQUIRED mean "no rights"; INVITE_HASH_* and "invite link not found" mean
// the link is unknown, expired or not the bot's ("not found"). Everything else, a bare 403
// (the bot may have been removed from the chat), "chat not found", a 5xx answer or a
// dropped connection included, is the generic refusal rather than a wrong cause. Telegram's
// raw text never reaches the card.
func lockdownRevokeRefusalKey(err error) string {
	if errors.Is(err, ratelimit.ErrRateLimited) {
		return "lockdown_revoke_busy"
	}
	var tgErr *gotgbot.TelegramError
	if !errors.As(err, &tgErr) {
		return "lockdown_revoke_failed"
	}
	text := strings.ToLower(tgErr.Description)
	switch {
	case tgErr.Code == 429:
		return "lockdown_revoke_busy"
	case strings.Contains(text, "not enough rights"),
		strings.Contains(text, "chat_admin_required"):
		return "lockdown_revoke_no_rights"
	case strings.Contains(text, "invite_hash"),
		strings.Contains(text, "invite link not found"):
		return "lockdown_revoke_not_found"
	}
	return "lockdown_revoke_failed"
}

// lockdownRevokeAlreadyText says who revoked the link. asHTML escapes the name and
// mentions the person, for a card; otherwise it is plain text, for a toast.
func lockdownRevokeAlreadyText(tr *i18n.Translator, ld *models.ChatLockdown, asHTML bool) string {
	text := lockdownText(tr, "lockdown_revoke_already", i18n.TranslationParams{"name": lockdownNameToken})
	name := ld.LinkRevokedByName
	switch {
	case !asHTML:
	case ld.LinkRevokedBy != nil:
		name = lockdownMention(*ld.LinkRevokedBy, name)
	default:
		name = html.EscapeString(name)
	}
	return lockdownSplice(text, lockdownNameToken, name)
}

// lockdownRevokeAsk answers the alert's Revoke link button. The link is the one stored on
// the pressed copy, never anything from the callback data, and a copy whose link the bot
// could not revoke is answered as no longer valid. A revoked lockdown is answered with
// who revoked it. Otherwise the presser must be a live creator or administrator with
// can_invite_users of the locked group, and gets a confirm card, a reply to the alert
// that only they can use. Nothing is stored until Confirm.
func (m moduleStruct) lockdownRevokeAsk(
	b *gotgbot.Bot, query *gotgbot.CallbackQuery, tr *i18n.Translator,
	slot *models.ChatLockdownAlert, ld *models.ChatLockdown,
) error {
	if ld.State != models.LockdownStateActive {
		answerStaffCallback(b, query, lockdownAlreadyLiftedText(tr, ld, false, lockdownSlotClock(slot)), false)
		return ext.EndGroups
	}
	if !lockdownLinkRevocable(slot.Link) {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_expired"), false)
		return ext.EndGroups
	}
	if ld.LinkRevokedAt != nil {
		answerStaffCallback(b, query, lockdownRevokeAlreadyText(tr, ld, false), false)
		return ext.EndGroups
	}
	if ok, _, key := lockdownInviteAuthority(b, ld.ChatID, query.From.Id); !ok {
		answerStaffCallback(b, query, lockdownText(tr, key), true)
		return ext.EndGroups
	}

	asker := strconv.FormatInt(query.From.Id, 10)
	copyID := strconv.FormatUint(uint64(slot.ID), 10)
	expiry := strconv.FormatInt(time.Now().Add(lockdownCardLifetime).Unix()/60, 10)
	confirmData := encodeCallbackData(lockdownCallbackNamespace, map[string]string{
		"a": lockdownActRevokeConfirm, "r": copyID, "u": asker, "e": expiry,
	})
	cancelData := encodeCallbackData(lockdownCallbackNamespace, map[string]string{
		"a": lockdownActCancel, "r": copyID, "u": asker,
	})
	if confirmData == "" || cancelData == "" {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_check_failed"), true)
		return ext.EndGroups
	}

	text := lockdownSplice(
		lockdownText(tr, "lockdown_revoke_ask", i18n.TranslationParams{
			"link":  lockdownLinkPlaceholder,
			"group": lockdownGroupPlaceholder,
		}),
		lockdownLinkPlaceholder, "<code>"+html.EscapeString(slot.Link)+"</code>",
		lockdownGroupPlaceholder, lockdownGroupLabel(ld),
	)
	answerStaffCallback(b, query, "", false)
	if _, err := b.SendMessage(query.Message.GetChat().Id, text, &gotgbot.SendMessageOpts{
		ParseMode:          formatting.HTML,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		ReplyParameters: &gotgbot.ReplyParameters{
			MessageId:                query.Message.GetMessageId(),
			AllowSendingWithoutReply: true,
		},
		ReplyMarkup: gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
			{Text: lockdownText(tr, "lockdown_alert_btn_confirm"), CallbackData: confirmData},
			{Text: lockdownText(tr, "lockdown_alert_btn_cancel"), CallbackData: cancelData},
		}}},
	}); err != nil {
		log.Warnf("[Lockdown] revoke confirm card for lockdown %d could not be posted: %v", ld.ID, err)
	}
	return ext.EndGroups
}

// lockdownRevokeConfirm revokes the raid's invite link for the person who asked. The
// card's u field must be the presser; the lockdown, the link's state and the presser's
// rights are read again, the revoke is one paced revokeChatInviteLink of the link stored
// on the pressed copy, and the revoke is recorded (RecordLinkRevoked, which marks the
// live copies for a refresh) only after Telegram confirmed it. A refusal is told on the
// card, which is edited and never deleted, and records nothing.
func (m moduleStruct) lockdownRevokeConfirm(
	b *gotgbot.Bot, query *gotgbot.CallbackQuery, tr *i18n.Translator,
	slot *models.ChatLockdownAlert, ld *models.ChatLockdown, fields map[string]string,
) error {
	asker, expiryMinute, ok := lockdownParseCardFields(fields)
	if !ok {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_expired"), false)
		return ext.EndGroups
	}
	if asker != query.From.Id {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_not_yours"), true)
		return ext.EndGroups
	}
	if expiryMinute < time.Now().Unix()/60 {
		answerStaffCallback(b, query, "", false)
		editStaffCallbackMessage(b, query, lockdownText(tr, "lockdown_alert_card_expired"))
		return ext.EndGroups
	}
	answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_working"), false)

	if ld.State != models.LockdownStateActive {
		editStaffCallbackMessage(b, query, lockdownAlreadyLiftedText(tr, lockdownShownRow(b, tr, slot, ld), true, lockdownSlotClock(slot)))
		return ext.EndGroups
	}
	if ld.LinkRevokedAt != nil {
		editStaffCallbackMessage(b, query, lockdownRevokeAlreadyText(tr, lockdownShownRow(b, tr, slot, ld), true))
		return ext.EndGroups
	}
	if !lockdownLinkRevocable(slot.Link) {
		editStaffCallbackMessage(b, query, lockdownText(tr, "lockdown_alert_expired"))
		return ext.EndGroups
	}
	ok, anonymous, key := lockdownInviteAuthority(b, ld.ChatID, query.From.Id)
	if !ok {
		editStaffCallbackMessage(b, query, lockdownText(tr, key))
		return ext.EndGroups
	}

	ctx := context.Background()
	revokeErr := lockdownPaced(ctx, ld.ChatID, func(callCtx context.Context) error {
		call, cancel := context.WithTimeout(callCtx, lockdownCallTimeout)
		defer cancel()
		_, err := b.RevokeChatInviteLinkWithContext(call, ld.ChatID, slot.Link, nil)
		return err
	})
	if revokeErr != nil {
		// Telegram's own text stays in the log; the card gets a plain sentence.
		log.Warnf("[Lockdown] revoking the invite link of lockdown %d failed: %v", ld.ID, revokeErr)
		// Two admins confirming together can see Telegram refuse the second call because the
		// first already revoked the link. The lockdown is read again, and a recorded revoke
		// is told as such instead of a misleading "no longer works".
		if current, readErr := lockdown.GetFresh(ld.ID); readErr == nil && current != nil && current.LinkRevokedAt != nil {
			editStaffCallbackMessage(b, query, lockdownRevokeAlreadyText(tr, lockdownShownRow(b, tr, slot, current), true))
			return ext.EndGroups
		}
		editStaffCallbackMessage(b, query, lockdownText(tr, lockdownRevokeRefusalKey(revokeErr)))
		return ext.EndGroups
	}

	name := lockdownCapRunes(staffFullName(&query.From), lockdownNameMaxRunes)
	won, err := lockdown.RecordLinkRevoked(ld.ID, query.From.Id, name, slot.Link)
	if err != nil {
		// The link is revoked on Telegram's side, so the card says so; the copies keep
		// their Revoke button until a later press finds the link already revoked.
		log.Errorf("[Lockdown] the revoke of lockdown %d's invite link was done but not recorded: %v", ld.ID, err)
	}
	if err == nil && !won {
		// Another admin's revoke was recorded first; who and when are read fresh.
		current, readErr := lockdown.GetFresh(ld.ID)
		if readErr == nil && current != nil && current.LinkRevokedAt != nil {
			editStaffCallbackMessage(b, query, lockdownRevokeAlreadyText(tr, lockdownShownRow(b, tr, slot, current), true))
			return ext.EndGroups
		}
	}

	logLinkRevoked(b, ld.ChatID, query.From)
	editStaffCallbackMessage(b, query, lockdownSplice(
		lockdownText(tr, "lockdown_revoke_done", i18n.TranslationParams{"name": lockdownNameToken}),
		lockdownNameToken, lockdownCardName(tr, slot, anonymous, query.From.Id, name),
	))
	wakeLockdownWorker()
	return ext.EndGroups
}

// lockdownPostLiftNotice posts the default public lift notice into the locked group, under
// the lockdown pacer like every lockdown post, and returns what Telegram answered. It is the
// default send of a button lift's notice (postLockdownLiftEvent), which logs a failure; a
// failure changes nothing, because the lift is already recorded.
func lockdownPostLiftNotice(b *gotgbot.Bot, ld *models.ChatLockdown, text string) (*gotgbot.Message, error) {
	if text == "" {
		return nil, nil
	}
	var sent *gotgbot.Message
	err := lockdownPaced(context.Background(), ld.ChatID, func(callCtx context.Context) error {
		call, cancel := context.WithTimeout(callCtx, lockdownCallTimeout)
		defer cancel()
		var sendErr error
		sent, sendErr = b.SendMessageWithContext(call, ld.ChatID, text, &gotgbot.SendMessageOpts{
			ParseMode:          formatting.HTML,
			LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		})
		return sendErr
	})
	return sent, err
}

// lockdownCardCancel closes a confirm card without changing anything. Only the person
// who asked may cancel it.
func (m moduleStruct) lockdownCardCancel(
	b *gotgbot.Bot, query *gotgbot.CallbackQuery, tr *i18n.Translator, fields map[string]string,
) error {
	asker, ok := lockdownParseAsker(fields)
	if !ok {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_expired"), false)
		return ext.EndGroups
	}
	if asker != query.From.Id {
		answerStaffCallback(b, query, lockdownText(tr, "lockdown_alert_not_yours"), true)
		return ext.EndGroups
	}
	answerStaffCallback(b, query, "", false)
	editStaffCallbackMessage(b, query, lockdownText(tr, "lockdown_alert_cancelled"))
	return ext.EndGroups
}

// lockdownPressClock is the zone of a card that has no copy row at hand: the pressed chat's own zone in a
// Staff Group, the locked group's in its log channel, as the copies themselves show times.
func lockdownPressClock(query *gotgbot.CallbackQuery, ld *models.ChatLockdown) *time.Location {
	chat := query.Message.GetChat()
	if chat.Type == "channel" {
		return chatClockOf(ld.ChatID)
	}
	return chatClockOf(chat.Id)
}
