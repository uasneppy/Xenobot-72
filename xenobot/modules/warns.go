package modules

import (
	"context"
	"errors"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/callbackquery"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/rules"
	"github.com/uasneppy/Xenobot-72/xenobot/db/warns"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/tracing"
)

var warnsModule = moduleStruct{moduleName: "Warns"}

// Serializes limit-punish + reset per (chat,user): two concurrent limit hits must
// not both punish and then wipe each other's freshly added warn with ResetUserWarns.
// ponytail: fixed 32 shards; resize only if warn-punish contention shows up.
var warnPunishShards [32]sync.Mutex

func warnPunishLock(chatID, userID int64) *sync.Mutex {
	return &warnPunishShards[uint64(chatID*31+userID)%uint64(len(warnPunishShards))]
}

// warnSettingsModes are the plain actions /setwarnmode and the settings page may write. The timed
// modes tban and tmute are written beside them only with a valid duration (warnTimedModes, D-07); the
// table's CHECK also allows the empty string, which applies nothing at the limit and is never written
// (D-17).
var warnSettingsModes = []string{"ban", "kick", "mute"}

// warnTimedModes are the timed limit actions, accepted only with a duration in punishMinSecs to
// punishMaxSecs (D-09).
var warnTimedModes = []string{"tban", "tmute"}

// warnSettingsOutcome is what an apply function did with its input.
type warnSettingsOutcome int

const (
	// warnSettingsApplied is the zero value: the value was valid and stored.
	warnSettingsApplied warnSettingsOutcome = iota
	// warnSettingsOutOfRange means the limit was outside 1..100; nothing was written.
	warnSettingsOutOfRange
	// warnSettingsUnknownMode means the action was not ban, kick or mute, nor a timed mode with a
	// duration; nothing was written.
	warnSettingsUnknownMode
	// warnSettingsSaveFailed means the repository returned an error; Err holds it.
	warnSettingsSaveFailed
	// warnSettingsBadDuration means a timed mode (tban, tmute) came with a duration outside
	// punishMinSecs to punishMaxSecs; nothing was written.
	warnSettingsBadDuration
	// warnSettingsBadExpiry means a warn expiry outside 0 to models.WarnExpiryMaxDays days; nothing
	// was written.
	warnSettingsBadExpiry
)

// warnSettingsResult is the verdict of an apply function. Key is the locale key the command
// replies with for that outcome. Stored is the row read back after a successful write (nil
// otherwise, or when the read-back failed), so a caller shows what is stored and never what it
// assumes.
type warnSettingsResult struct {
	Outcome warnSettingsOutcome
	Key     string
	Stored  *models.WarnSettings
	Err     error
}

// warnSettingsWriter holds the three repository writes of the warn settings, so a test can make
// one fail. Each write drops its own cache key. Mode writes the action and its duration in seconds
// (0 for a plain action) together; Expiry writes the warn expiry in days (0 is off).
type warnSettingsWriter struct {
	Limit  func(chatID int64, limit int) error
	Mode   func(ctx context.Context, chatID int64, mode string, secs int) error
	Expiry func(ctx context.Context, chatID int64, days int) error
}

// warnSettingsWrites is the write seam of the warn settings; production uses the repository.
var warnSettingsWrites = warnSettingsWriter{
	Limit: warns.SetWarnLimit, Mode: warns.SetWarnModeContext, Expiry: warns.SetWarnExpiryContext,
}

// warnReadBack reads the chat's warn settings after a write. A failed read-back is logged and
// returns nil; the write already happened.
func warnReadBack(ctx context.Context, chatID int64) *models.WarnSettings {
	stored, err := warns.LoadWarnSettingsContext(ctx, chatID)
	if err != nil {
		log.Warnf("[Warns] read-back after write failed for chat %d: %v", chatID, err)
		return nil
	}
	return stored
}

// applyWarnLimit validates and stores the warn limit: 1..100, anything else writes nothing.
// The repository write invalidates its own cache key.
func applyWarnLimit(ctx context.Context, chatID int64, limit int) warnSettingsResult {
	if limit < 1 || limit > 100 {
		return warnSettingsResult{Outcome: warnSettingsOutOfRange, Key: "warns_limit_range_error"}
	}
	if err := warnSettingsWrites.Limit(chatID, limit); err != nil {
		return warnSettingsResult{Outcome: warnSettingsSaveFailed, Key: "common_settings_save_failed", Err: err}
	}
	return warnSettingsResult{Key: "warns_limit_updated", Stored: warnReadBack(ctx, chatID)}
}

// applyWarnMode validates and stores the action at the warn limit and its duration in seconds,
// exactly as spelled; the caller lower-cases user text first (D-09):
//   - a plain mode (ban, kick, mute) stores seconds 0, clearing any duration, whatever secs says;
//   - a timed mode (tban, tmute) with seconds 0 is warnSettingsUnknownMode, the pinned reply of a
//     timed word alone;
//   - a timed mode with seconds outside punishMinSecs to punishMaxSecs is warnSettingsBadDuration;
//   - a valid timed mode stores the mode and the seconds in one write.
//
// Nothing is written on a refusal. The repository write invalidates its own cache key. It judges no
// person's rights.
func applyWarnMode(ctx context.Context, chatID int64, mode string, secs int) warnSettingsResult {
	switch {
	case slices.Contains(warnSettingsModes, mode):
		secs = 0
	case !slices.Contains(warnTimedModes, mode), secs == 0:
		return warnSettingsResult{Outcome: warnSettingsUnknownMode, Key: "warns_mode_unknown"}
	case !punishDurationValid(secs):
		return warnSettingsResult{Outcome: warnSettingsBadDuration, Key: "warns_mode_bad_duration"}
	}
	if err := warnSettingsWrites.Mode(ctx, chatID, mode, secs); err != nil {
		return warnSettingsResult{Outcome: warnSettingsSaveFailed, Key: "common_settings_save_failed", Err: err}
	}
	return warnSettingsResult{Key: "warns_mode_updated_" + mode, Stored: warnReadBack(ctx, chatID)}
}

// applyWarnExpiry validates and stores the group's warn expiry in days: 0 (off) to
// models.WarnExpiryMaxDays, anything else is warnSettingsBadExpiry with nothing written. The
// repository write drops warn_settings:<chat>; no warns key needs dropping, because the warns cache
// holds the raw row and counts at read time. There is no command: the Warnings page's expiry screen
// is its one caller, which logs a failed write by the chat ID. It judges no person's rights.
func applyWarnExpiry(ctx context.Context, chatID int64, days int) warnSettingsResult {
	if days < 0 || days > models.WarnExpiryMaxDays {
		return warnSettingsResult{Outcome: warnSettingsBadExpiry, Key: "common_callback_invalid_request"}
	}
	if err := warnSettingsWrites.Expiry(ctx, chatID, days); err != nil {
		return warnSettingsResult{Outcome: warnSettingsSaveFailed, Key: "common_settings_save_failed", Err: err}
	}
	return warnSettingsResult{Stored: warnReadBack(ctx, chatID)}
}

// warnModeArgs reads the arguments of /setwarnmode: the lower-cased first word and the seconds to
// hand applyWarnMode. A timed word followed by a second word gets that word's duration, or -1 when it
// is not a valid duration (applyWarnMode answers bad duration); a timed word alone gets 0, which keeps
// the pinned unknown reply; a plain word gets 0 whatever follows it (/setwarnmode ban 1d stores ban).
func warnModeArgs(args []string) (string, int) {
	mode := strings.ToLower(args[0])
	if !slices.Contains(warnTimedModes, mode) || len(args) < 2 {
		return mode, 0
	}
	secs, ok := parsePunishDuration(args[1])
	if !ok {
		return mode, -1
	}
	return mode, secs
}

func (moduleStruct) setWarnMode(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	connectedChat := chat_status.IsUserConnected(b, ctx, true, true)
	if connectedChat == nil {
		return ext.EndGroups
	}
	ctx.EffectiveChat = connectedChat
	chat := ctx.EffectiveChat
	args := ctx.Args()[1:]
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	if !chat_status.RequireBotAdmin(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_not_admin", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.RequireUserAdmin(b, ctx, chat, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return ext.EndGroups
	}
	if !requireRestrictRight(b, ctx, chat, user.Id) {
		return ext.EndGroups
	}

	var replyText string

	if len(args) > 0 {
		mode, secs := warnModeArgs(args)
		defer commandAudit(b, ctx, chat, settingsPageWarns).done()
		result := applyWarnMode(tracing.UpdateContext(ctx), chat.Id, mode, secs)
		switch result.Outcome {
		case warnSettingsSaveFailed:
			log.Errorf("[Warns] SetWarnMode failed for chat %d: %v", chat.Id, result.Err)
			errText, _ := tr.GetString(result.Key)
			_, _ = msg.Reply(b, errText, formatting.Shtml())
			return ext.EndGroups
		case warnSettingsUnknownMode:
			temp, _ := tr.GetString(result.Key)
			// The word is escaped: the reply is HTML and the word is what the admin typed (MMZ-06).
			replyText = fmt.Sprintf(temp, html.EscapeString(args[0]))
		case warnSettingsBadDuration:
			replyText, _ = tr.GetString(result.Key)
		default:
			if slices.Contains(warnTimedModes, mode) {
				replyText, _ = tr.GetString(result.Key, i18n.TranslationParams{"duration": punishDurationLabel(tr, secs)})
			} else {
				replyText, _ = tr.GetString(result.Key)
			}
		}
	} else {
		replyText, _ = tr.GetString("warns_specify_action")
	}

	_, err := msg.Reply(b, replyText, formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}
	return ext.EndGroups
}

// warnApplyResult is what applyWarn did, so a caller can say it without the warn module's reply.
type warnApplyResult struct {
	// Count is the member's stored warns after this one, Limit and Mode are the group's.
	Count, Limit int
	Mode         string
	// LimitReached is true when Count reached Limit. LimitApplied is true only when the group's
	// limit action took effect and the warns were reset; LimitErr is the action's error, in which
	// case the warn stays counted and nothing is reset.
	LimitReached, LimitApplied bool
	LimitErr                   error
	// Secs and Until are set when an effective timed limit action (tmute, tban with a duration) took
	// effect: its duration in seconds and the end date it was sent with, in unix seconds. Both are 0
	// for an untimed action and when nothing was applied.
	Secs  int
	Until int64
	// Reasons are the stored reasons including this warn's, taken before any reset.
	Reasons []string
	// Recorded is true once the warn is stored, so a returned error with Recorded set is the
	// reset's and one without it is the record's.
	Recorded bool
	// limit is the record of the limit action once it took effect, nil otherwise; recordLimit
	// stores it.
	limit *modEntry
}

// applyWarn records one warn for userID under warnPunishLock, runs afterRecord (when not nil)
// inside the lock right after the warn is stored, and at the group's warn limit runs the limit
// action (kick, the permanent mute or ban, or a timed mute or ban with the stored duration) and
// resets the member's warns only after the action took effect. It never sends a message: the caller words what happened. An error is the warn
// that could not be recorded or the reset that failed; a refused limit action is in LimitErr.
func applyWarn(ctx context.Context, b *gotgbot.Bot, chat *gotgbot.Chat, userID int64, reason string, afterRecord func()) (warnApplyResult, error) {
	var res warnApplyResult
	mu := warnPunishLock(chat.Id, userID)
	mu.Lock()
	defer mu.Unlock()
	// A settings read that fails stores no warn and punishes nobody (fail closed): the
	// caller answers common_settings_save_failed.
	settings, err := warns.GetWarnSettingErrContext(ctx, chat.Id)
	if err != nil {
		return res, err
	}
	numWarns, reasons, err := warns.WarnUserAt(ctx, userID, chat.Id, reason, punishNow())
	if err != nil {
		return res, err
	}
	res = warnApplyResult{Count: numWarns, Limit: settings.WarnLimit, Mode: settings.WarnMode, Reasons: reasons, Recorded: true}
	if afterRecord != nil {
		afterRecord()
	}
	if numWarns < settings.WarnLimit {
		return res, nil
	}
	res.LimitReached = true
	punished, until, actionErr := applyWarnLimitAction(ctx, b, chat, userID, settings.WarnMode, settings.WarnModeSecs)
	if actionErr != nil {
		res.LimitErr = actionErr
		return res, nil
	}
	if punished && until != 0 {
		res.Secs, res.Until = settings.WarnModeSecs, until
	}
	if punished {
		res.limit = &modEntry{
			Chat: chat, TargetID: userID, ActorKind: modrecords.ActorRule, Source: modrecords.SourceWarnLimit,
			Action: modActionOf(autoPunishment{Action: settings.WarnMode}), Reason: reason, Until: res.Until,
			Details: warnDetails(res.Count, res.Limit),
		}
		if _, resetErr := warns.ResetUserWarnsAt(ctx, userID, chat.Id, punishNow()); resetErr != nil {
			return res, resetErr
		}
		res.LimitApplied = true
	}
	return res, nil
}

// warnDetails is the log line of a warn: which one of how many.
func warnDetails(count, limit int) []logLine {
	return []logLine{{"log_l_warns", fmt.Sprintf("%d / %d", count, limit)}}
}

// applyWarnLimitAction runs the group's limit action for mode. punished is false for a mode the
// warn module does not know, which applies nothing. A timed mode (tmute, tban) acts only with a valid
// duration (autoActionEffective), through applyTimedPunishment, and returns the end date it sent; a
// timed mode with no duration falls to the default branch and stays inert, exactly as before (D-08).
// An end date refused locally (errPunishTimeRanOut) punishes nobody: punished is false with no error,
// so the warn stays counted and nothing is reset.
func applyWarnLimitAction(ctx context.Context, b *gotgbot.Bot, chat *gotgbot.Chat, userID int64, mode string, secs int) (punished bool, until int64, err error) {
	if p := (autoPunishment{Action: mode, Secs: secs}); p.Timed() && autoActionEffective(p.Action, p.Secs) {
		p.Until, err = applyTimedPunishment(b, chat.Id, userID, p.Action, p.Secs)
		switch {
		case errors.Is(err, errPunishTimeRanOut):
			log.Warnf("[Warns] warnlimit: the timed %s of user %d in chat %d was not sent (end date refused)", p.Action, userID, chat.Id)
			return false, 0, nil
		case err != nil:
			log.Errorf("[warn] warnlimit: %s (%d) - %s", p.Action, userID, err)
			return false, 0, err
		}
		return true, p.Until, nil
	}
	punished, err = applyWarnLimitUntimed(ctx, b, chat, userID, mode)
	return punished, 0, err
}

// applyWarnLimitUntimed runs an untimed limit action (kick, the permanent mute or ban) exactly as
// before Phase 26. punished is false for any other mode, which applies nothing.
func applyWarnLimitUntimed(ctx context.Context, b *gotgbot.Bot, chat *gotgbot.Chat, userID int64, mode string) (punished bool, err error) {
	switch mode {
	case "kick":
		err = kickMemberContext(ctx, b, chat.Id, userID)
		if err != nil {
			log.Errorf("[warn] warnlimit: kick (%d) - %s", userID, err)
			return false, err
		}
	case "mute":
		_, err = chat.RestrictMember(b, userID,
			MutedPermissions,
			nil,
		)
		if err != nil {
			log.Errorf("[warn] warnlimit: mute (%d) - %s", userID, err)
			return false, err
		}
	case "ban":
		_, err = chat.BanMember(b, userID, nil)
		if err != nil {
			log.Errorf("[warn] warnlimit: ban (%d) - %s", userID, err)
			return false, err
		}
	default:
		log.Warnf("[Warns] Unknown warn mode: %s", mode)
		return false, nil
	}
	return true, nil
}

// warnSource says who started a warn, so the deletion rules tell a moderator's /warn from an
// automatic one (the blacklist's warn action): each is its own kind (D-13).
type warnSource int

const (
	// warnSourceManual is a moderator's /warn, /dwarn or /swarn.
	warnSourceManual warnSource = iota
	// warnSourceAuto is a warn an automatic rule issued: the blacklist's warn action.
	warnSourceAuto
	// warnSourceFwdBlock is a warn the forward blocklist issued, automatic like warnSourceAuto.
	warnSourceFwdBlock
	// warnSourceReport is an admin's Warn button on a report card.
	warnSourceReport
)

// issuedByAdmin reports whether an admin asked for the warn, and not a rule.
func (s warnSource) issuedByAdmin() bool {
	return s == warnSourceManual || s == warnSourceReport
}

// recordSource is the modrecords source of a warn of this source.
func (s warnSource) recordSource() string {
	switch s {
	case warnSourceAuto:
		return modrecords.SourceBlacklist
	case warnSourceFwdBlock:
		return modrecords.SourceFwdBlock
	case warnSourceReport:
		return modrecords.SourceReport
	}
	return modrecords.SourceCommand
}

// deletionKind is the bot kind the warn message of this source is queued under.
func (s warnSource) deletionKind() string {
	if !s.issuedByAdmin() {
		return deletion.KindBotAuto
	}
	return deletion.KindBotManual
}

// warnThisUser warns userID in the update's chat and posts the warning (or, at the limit, the
// limit message). The warning goes through the event message engine (postEvent): a group's stored warn
// message replaces the default, keeping the bot's Remove warn row last (D-05), Silent posts nothing,
// and with nothing stored the default is today's request byte for byte. The limit message is the warn
// limit event when the limit action took effect; a stored mode the code applies nothing for keeps
// today's reply (warnPostLimit). source picks the deletion kind,
// the actor ({admin}: the issuer of /warn, /dwarn and /swarn, "an admin" for an automatic warn) and
// whether an automatic rule raised it. {bannedsource} is the blocked source's name when the forward
// blocklist raised the warn (bannedSourceOf) and empty for every other warn.
func (m moduleStruct) warnThisUser(b *gotgbot.Bot, ctx *ext.Context, userId int64, reason, warnType string, source warnSource) error {
	_, err := m.warnAndPost(b, ctx, userId, reason, warnType, source)
	return err
}

// warnAndPost is warnThisUser for a caller that also needs to know what was done: res.Recorded says
// the warn was stored.
func (moduleStruct) warnAndPost(
	b *gotgbot.Bot, ctx *ext.Context, userId int64, reason, warnType string, source warnSource,
) (res warnApplyResult, err error) {
	chat := ctx.EffectiveChat
	msg := ctx.EffectiveMessage
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	if chat_status.IsUserAdmin(b, chat.Id, userId) {
		text, _ := tr.GetString("warns_admin_warning_error")
		_, err = msg.Reply(b, text, nil)
		return res, err
	}

	chatMember, err := chat.GetMember(b, userId, nil)
	if err != nil {
		log.Error(err)
		return res, err
	}

	u := chatMember.MergeChatMember().User
	res, err = applyWarn(tracing.UpdateContext(ctx), b, chat, userId, reason, func() {
		switch warnType {
		case "dwarn":
			if reply := extraction.ReplyTarget(msg); reply != nil {
				if _, deleteErr := modDeleteForAdmin(b, chat.Id, messageSenderID(reply), reply.MessageId); deleteErr != nil {
					log.Errorf("[Warns] Failed to delete message: %v", deleteErr)
				}
			}
		case "swarn":
			_ = helpers.DeleteMessageWithErrorHandling(b, chat.Id, msg.MessageId)
		}
	})
	recorded := recordReasonOf(ctx, reason)
	if res.limit != nil {
		res.limit.Reason = recorded
	}
	if res.Recorded {
		// Deferred, and last registered runs first: after the group's message, the warn's record and
		// then the limit's.
		defer res.recordLimit(b, u.FirstName)
		entry := modEntry{
			Chat: chat, TargetID: userId, TargetName: u.FirstName, Action: modrecords.ActionWarn,
			Source: source.recordSource(), Reason: recorded, Details: warnDetails(res.Count, res.Limit),
		}
		if !source.issuedByAdmin() {
			// A rule's warn names the message it matched.
			markRuleActed(ctx)
			entry.ActorKind, entry.MessageID = modrecords.ActorRule, msg.MessageId
			defer recordModeration(b, entry)
		} else {
			if reply := extraction.ReplyTarget(msg); warnType == "dwarn" && reply != nil {
				entry.MessageID = reply.MessageId
			}
			defer func() {
				recordModeration(b, byAdmin(ctx, ctx.EffectiveUser, entry))
			}()
		}
	}
	if err != nil {
		if res.Recorded {
			// The warn is stored and the limit action took effect, but the reset failed.
			return res, err
		}
		text, _ := tr.GetString("common_settings_save_failed")
		_, sendErr := msg.Reply(b, text, formatting.Shtml())
		if sendErr != nil {
			return res, sendErr
		}
		return res, ext.EndGroups
	}
	if res.LimitErr != nil {
		return res, res.LimitErr
	}

	site := warnSite(b, ctx, tr, source)
	switch {
	case res.LimitApplied:
		reply := warnLimitEventReply(tr, msg.MessageId, u, reason, res)
		reply.Values.BannedSource = bannedSourceOf(ctx)
		reply.Opts.MessageThreadId = site.ThreadID
		err = postEvent(site, reply)
	case res.LimitReached:
		// A stored mode the code applies nothing for (tban, tmute, empty) is not an event: today's reply.
		err = warnPostLimit(b, chat, msg, tr, u, res, source)
	default:
		reply := warnEventReply(b, chat, msg.MessageId, tr, u, reason, res)
		reply.Values.BannedSource = bannedSourceOf(ctx)
		reply.Opts.MessageThreadId = site.ThreadID
		err = postEvent(site, reply)
	}
	if err != nil {
		log.Errorf("[warn] sendMessage (%d) - %s", userId, err)
		return res, err
	}
	return res, ext.EndGroups
}

// warnSite is the warn's eventSite: a reply to the triggering message (the command, or the member's
// own message for an automatic warn) in the group's language, queued under the source's kind. An
// automatic warn has no acting admin ({admin} reads "an admin"); a moderator's names its issuer, or
// "an admin" for an anonymous admin. The default is sent with b.SendMessage, today's call.
func warnSite(b *gotgbot.Bot, ctx *ext.Context, tr *i18n.Translator, source warnSource) eventSite {
	chat := ctx.EffectiveChat
	site := eventSite{
		Bot:       b,
		Chat:      chat,
		Tr:        tr,
		ReplyTo:   ctx.EffectiveMessage.MessageId,
		Kind:      source.deletionKind(),
		Automatic: !source.issuedByAdmin(),
		SendDefault: func(text string, opts *gotgbot.SendMessageOpts) (*gotgbot.Message, error) {
			return b.SendMessage(chat.Id, text, opts)
		},
	}
	if ctx.EffectiveMessage.IsTopicMessage {
		site.ThreadID = ctx.EffectiveMessage.MessageThreadId
	}
	if source.issuedByAdmin() {
		site.Actor = eventActor{User: ctx.EffectiveUser, Anonymous: actorIsAnonymous(ctx)}
	}
	return site
}

// warnEventReply is the warn event of one warning: the default built by warnDefaultReply with the
// bot's rows (Remove warn, and the Rules button while the group's rules are set) and the reply to
// the triggering message, the values a custom text fills, and the Remove warn row alone as the row a
// custom message keeps, after its own buttons (D-05, D-15).
func warnEventReply(b *gotgbot.Bot, chat *gotgbot.Chat, replyTo int64, tr *i18n.Translator, u gotgbot.User, reason string, res warnApplyResult) eventReply {
	removeWarnText, _ := tr.GetString("warns_remove_button")
	removeWarn := gotgbot.InlineKeyboardButton{
		Text:         removeWarnText,
		CallbackData: encodeCallbackData("rmWarn", map[string]string{"u": fmt.Sprint(u.Id)}),
	}
	row := []gotgbot.InlineKeyboardButton{removeWarn}
	// The Rules button shows whenever the rules are set (a text, a media or buttons),
	// the same test /rules and a welcome's {rules} button use.
	if rules.GetChatRulesInfo(chat.Id).HasContent() {
		rulesButtonText, _ := tr.GetString("common_rules_button_emoji")
		row = append(row, gotgbot.InlineKeyboardButton{
			Text: rulesButtonText,
			Url:  fmt.Sprintf("t.me/%s?start=rules_%d", b.Username, chat.Id),
		})
	}
	in := eventDefaultInput{Target: u, Reason: reason, Count: res.Count, Limit: res.Limit, Rows: [][]gotgbot.InlineKeyboardButton{row}}
	text, opts := warnDefaultReply(tr, in)
	opts.ReplyParameters = &gotgbot.ReplyParameters{MessageId: replyTo, AllowSendingWithoutReply: true}
	return eventReply{
		Event:        eventmsg.EventWarn,
		Target:       u,
		Values:       eventValues{Reason: reason, Count: res.Count, Limit: res.Limit, Action: eventActionWord(tr, "warn")},
		Default:      text,
		PlainDefault: func() string { return warnPlainDefaultReply(tr, in) },
		Opts:         opts,
		KeepRows:     [][]gotgbot.InlineKeyboardButton{{removeWarn}},
		KeepRowsLast: true,
	}
}

// warnLimitEventReply is the warn limit event of a limit action that took effect: the default built by
// warnLimitDefaultReply (the limit action's text with the count, the limit and the stored reasons, an
// empty keyboard) with the reply to the triggering message, and the values a custom text fills: the
// reason of the warn that reached the limit, the count, the limit and the translated word of the limit
// action. KeepRows stays nil: the default has no bot row, so a custom message has none either (D-15).
//
// A timed limit action (res.Secs set) names its duration: the default reads warns_limit_tmuted or
// _tbanned, {duration} is the duration in the group's language and {until} the end date the request was
// sent with, shown in the chat's zone (D-16). An untimed action leaves both empty, as before.
func warnLimitEventReply(tr *i18n.Translator, replyTo int64, u gotgbot.User, reason string, res warnApplyResult) eventReply {
	in := eventDefaultInput{Target: u, Count: res.Count, Limit: res.Limit, Action: res.Mode, Reasons: res.Reasons, Secs: res.Secs}
	text, opts := warnLimitDefaultReply(tr, in)
	opts.ReplyParameters = &gotgbot.ReplyParameters{MessageId: replyTo, AllowSendingWithoutReply: true}
	values := eventValues{Reason: reason, Count: res.Count, Limit: res.Limit, Action: eventActionWord(tr, res.Mode)}
	if res.Secs > 0 && res.Until > 0 {
		values.Duration, values.Until = punishDurationLabel(tr, res.Secs), time.Unix(res.Until, 0)
	}
	return eventReply{
		Event:        eventmsg.EventWarnLimit,
		Target:       u,
		Values:       values,
		Default:      text,
		PlainDefault: func() string { return warnLimitPlainDefaultReply(tr, in) },
		Opts:         opts,
		Appeal:       res.Mode == "ban" || (res.Mode == "tban" && res.Secs > 0 && res.Until > 0),
	}
}

// warnPostLimit posts the warn limit message exactly as before custom messages: the limit action's
// text (none for a mode the code applies nothing for) and the stored reasons, as a reply to the
// triggering message with an empty keyboard, queued under the source's kind.
func warnPostLimit(b *gotgbot.Bot, chat *gotgbot.Chat, msg *gotgbot.Message, tr *i18n.Translator, u gotgbot.User, res warnApplyResult, source warnSource) error {
	var reply string
	limitKeys := map[string]string{
		"kick": "warns_limit_kicked",
		"mute": "warns_limit_muted",
		"ban":  "warns_limit_banned",
	}
	if key, ok := limitKeys[res.Mode]; ok {
		temp, _ := tr.GetString(key)
		reply = fmt.Sprintf(temp, res.Count, res.Limit, formatting.MentionHtml(u.Id, u.FirstName))
	}
	var sb strings.Builder
	for _, warnReason := range res.Reasons {
		fmt.Fprintf(&sb, "\n - %s", html.EscapeString(warnReason))
	}
	reply += sb.String()
	if strings.TrimSpace(reply) == "" {
		return nil
	}
	var threadID int64
	if msg.IsTopicMessage {
		threadID = msg.MessageThreadId
	}
	sent, err := b.SendMessage(chat.Id, reply,
		&gotgbot.SendMessageOpts{
			MessageThreadId: threadID,
			ParseMode:       formatting.HTML,
			LinkPreviewOptions: &gotgbot.LinkPreviewOptions{
				IsDisabled: true,
			},
			ReplyParameters: &gotgbot.ReplyParameters{
				MessageId:                msg.MessageId,
				AllowSendingWithoutReply: true,
			},
			ReplyMarkup: &gotgbot.InlineKeyboardMarkup{},
		},
	)
	if err != nil {
		return err
	}
	scheduleBotMessage(sent, source.deletionKind())
	return nil
}

func (m moduleStruct) dispatchWarn(b *gotgbot.Bot, ctx *ext.Context, warnType string) error {
	mc, err := buildModerationCtx(&warnsModule, b, ctx)
	if err != nil {
		return ext.EndGroups
	}
	gate := standardModGates
	if warnType == "dwarn" {
		gate = deleteModGates // it deletes the replied message
	}
	if !gate(mc) {
		return ext.EndGroups
	}

	chat := ctx.EffectiveChat
	msg := ctx.EffectiveMessage
	tr := mc.Tr

	userId, reason := extraction.ExtractUserAndText(b, ctx)
	if userId == -1 {
		return ext.EndGroups
	} else if chat_status.IsChannelId(userId) {
		text, _ := tr.GetString("common_anonymous_user_error")
		_, err := msg.Reply(b, text, nil)
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	} else if userId == 0 {
		text, _ := tr.GetString("common_no_user_specified")
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}

	if !extraction.ConfirmUsername(b, ctx, userId) {
		return ext.EndGroups
	}
	if !chat_status.IsUserInChat(b, chat, userId) {
		return ext.EndGroups
	}
	if warnType == "dwarn" && replyTargetMismatch(msg, userId) {
		_ = refuseReplyMismatch(mc)
		return ext.EndGroups
	}
	if manualApplyReasonRequired(mc, reason, mc.manualDefaults()) {
		return ext.EndGroups
	}
	reason = expandManualReason(chat.Id, reason)

	return m.warnThisUser(b, ctx, userId, reason, warnType, warnSourceManual)
}

func (m moduleStruct) warnUser(b *gotgbot.Bot, ctx *ext.Context) error {
	return m.dispatchWarn(b, ctx, "warn")
}

func (m moduleStruct) sWarnUser(b *gotgbot.Bot, ctx *ext.Context) error {
	return m.dispatchWarn(b, ctx, "swarn")
}

func (m moduleStruct) dWarnUser(b *gotgbot.Bot, ctx *ext.Context) error {
	return m.dispatchWarn(b, ctx, "dwarn")
}

func (moduleStruct) warnings(b *gotgbot.Bot, ctx *ext.Context) error {
	chat := ctx.EffectiveChat
	msg := ctx.EffectiveMessage
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	if !chat_status.RequireGroup(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_group_only_error", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.RequireBotAdmin(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_not_admin", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.RequireUserAdmin(b, ctx, nil, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return ext.EndGroups
	}

	warnrc := warns.GetWarnSettingContext(tracing.UpdateContext(ctx), chat.Id)
	temp, _ := tr.GetString("warns_settings_display")
	text := fmt.Sprintf(temp, warnrc.WarnLimit, warnModeShown(warnrc.WarnMode, warnrc.WarnModeSecs))
	if warnrc.ExpiryDays > 0 {
		line, _ := tr.GetString("warns_settings_expiry", i18n.TranslationParams{"duration": punishDurationLabel(tr, warnrc.ExpiryDays*86400)})
		text += "\n" + line
	}
	_, err := msg.Reply(b, text, formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}
	return ext.EndGroups
}

// warnModeShown is the warn mode as /warnings shows it: an effective timed mode as the mode and the
// short duration ("tmute 2h"), anything else as stored (a timed mode with no duration stays the bare
// word, as before Phase 26).
func warnModeShown(mode string, secs int) string {
	if slices.Contains(warnTimedModes, mode) && autoActionEffective(mode, secs) {
		return mode + " " + punishDurationShort(secs)
	}
	return mode
}

func (moduleStruct) warns(b *gotgbot.Bot, ctx *ext.Context) error {
	chat := ctx.EffectiveChat
	msg := ctx.EffectiveMessage
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	userId := extraction.ExtractUser(b, ctx)
	if userId == -1 {
		if ctx.EffectiveUser == nil {
			text, _ := tr.GetString("common_anonymous_user_error")
			_, err := msg.Reply(b, text, nil)
			if err != nil {
				log.Error(err)
				return err
			}
			return ext.EndGroups
		}
		userId = ctx.EffectiveUser.Id
	} else if chat_status.IsChannelId(userId) {
		text, _ := tr.GetString("common_anonymous_user_error")
		_, err := msg.Reply(b, text, nil)
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	} else if userId == 0 {
		text, _ := tr.GetString("common_no_user_specified")
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}

	numWarns, reasons := warns.GetWarnsAt(tracing.UpdateContext(ctx), userId, chat.Id, punishNow())
	text := ""

	if numWarns != 0 {
		warnrc := warns.GetWarnSettingContext(tracing.UpdateContext(ctx), chat.Id)
		note := warnsExpiryNote(tr, warnrc.ExpiryDays)
		if len(reasons) > 0 {
			temp, _ := tr.GetString("warns_user_warnings_list")
			text = fmt.Sprintf(temp, numWarns, warnrc.WarnLimit)
			var sb strings.Builder
			for _, reason := range reasons {
				fmt.Fprintf(&sb, "\n - %s", reason)
			}
			text += sb.String() + note
			msgs := formatting.SplitMessage(text)
			for _, msgText := range msgs {
				_, err := msg.Reply(b, msgText, nil)
				if err != nil {
					log.Error(err)
					return err
				}
			}
		} else {
			temp, _ := tr.GetString("warns_user_warnings_no_reasons")
			_, err := msg.Reply(b, fmt.Sprintf(temp, numWarns, warnrc.WarnLimit)+note, nil)
			if err != nil {
				log.Error(err)
				return err
			}
		}
	} else {
		text, _ := tr.GetString("warns_user_no_warnings")
		_, err := msg.Reply(b, text, nil)
		if err != nil {
			log.Error(err)
			return err
		}
	}
	return ext.EndGroups
}

// warnsExpiryNote is the line /warns ends with while the group's warn expiry is on (a newline and
// warns_expiry_note, plain text because /warns sends no parse mode), and nothing while it is off, so
// the reply of a group without expiry is byte for byte what it was.
func warnsExpiryNote(tr *i18n.Translator, expiryDays int) string {
	if expiryDays <= 0 {
		return ""
	}
	line, _ := tr.GetString("warns_expiry_note", i18n.TranslationParams{"duration": punishDurationLabel(tr, expiryDays*86400)})
	return "\n" + line
}

func (moduleStruct) rmWarnButton(b *gotgbot.Bot, ctx *ext.Context) error {
	query, ok := callbackQueryFromContext(ctx)
	if !ok {
		return ext.EndGroups
	}
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	chat := ctx.EffectiveChat
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	if !chat_status.RequireUserAdmin(b, ctx, nil, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return ext.EndGroups
	}
	if !chat_status.RequireBotAdmin(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_not_admin", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !requireRestrictRight(b, ctx, chat, user.Id) {
		return ext.EndGroups
	}

	userMatch := ""
	if decoded, ok := decodeCallbackData(query.Data, "rmWarn"); ok {
		userMatch, _ = decoded.Field("u")
	}
	if userMatch == "" {
		log.Warnf("[Warns] Invalid callback data format: %s", query.Data)
		return answerInvalidCallback(b, ctx, query)
	}
	userId, parseErr := strconv.ParseInt(userMatch, 10, 64)
	if parseErr != nil {
		log.Errorf("[Warns] Failed to parse user ID from callback: %v", parseErr)
		return answerInvalidCallback(b, ctx, query)
	}
	var replyText string

	removed, removeErr := warns.RemoveWarnAt(tracing.UpdateContext(ctx), userId, chat.Id, punishNow())
	if removeErr != nil {
		replyText, _ = tr.GetString("error_generic")
	} else if removed {
		temp, _ := tr.GetString("warns_removed_by")
		replyText = fmt.Sprintf(temp, formatting.MentionHtml(user.Id, user.FirstName))
		defer func() {
			recordModeration(b, byAdmin(ctx, user, modEntry{
				Chat: chat, TargetID: userId, Action: modrecords.ActionUnwarn, Source: modrecords.SourceCommand,
			}))
		}()
	} else {
		replyText, _ = tr.GetString("warns_no_warns_to_remove")
	}

	if query.Message == nil {
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: replyText})
		return ext.EndGroups
	}

	pmCopyMarkGroupActionResolved(chat.Id, query.Message.GetMessageId())
	editErr := editRmWarnMessage(b, query.Message, ctx.EffectiveMessage, replyText)
	if editErr != nil {
		log.Error(editErr)
	}

	// The press is answered whether or not the edit landed: the warn removal already took effect.
	if _, err := query.Answer(b, nil); err != nil {
		log.Error(err)
		return err
	}
	if editErr != nil {
		return editErr
	}

	return ext.EndGroups
}

// editRmWarnMessage updates the warn card after its Remove warn button is pressed.
// Text messages are edited with EditText, captionless media (stickers and video notes) clear
// their inline keyboard with EditReplyMarkup, and caption-capable media (photo, video,
// animation, document, audio, voice) are edited with EditCaption.
func editRmWarnMessage(b *gotgbot.Bot, msg gotgbot.MaybeInaccessibleMessage, effective *gotgbot.Message, replyText string) error {
	if effective == nil {
		if m, ok := msg.(*gotgbot.Message); ok {
			effective = m
		}
	}
	if effective == nil || effective.Text != "" {
		_, _, err := msg.EditText(b, &gotgbot.EditMessageTextOpts{
			Text:      replyText,
			ParseMode: formatting.HTML,
		})
		return err
	}
	if effective.Sticker != nil || effective.VideoNote != nil {
		// Stickers and video notes cannot carry a caption; clear the inline keyboard so the button is not left live.
		_, _, err := msg.EditReplyMarkup(b, &gotgbot.EditMessageReplyMarkupOpts{
			ReplyMarkup: gotgbot.InlineKeyboardMarkup{},
		})
		return err
	}
	_, _, err := msg.EditCaption(b, &gotgbot.EditMessageCaptionOpts{
		Caption:   replyText,
		ParseMode: formatting.HTML,
	})
	return err
}

func (moduleStruct) setWarnLimit(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	connectedChat := chat_status.IsUserConnected(b, ctx, true, true)
	if connectedChat == nil {
		return ext.EndGroups
	}
	ctx.EffectiveChat = connectedChat
	chat := ctx.EffectiveChat
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	args := ctx.Args()[1:]
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	if !chat_status.RequireBotAdmin(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_not_admin", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.RequireUserAdmin(b, ctx, chat, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return ext.EndGroups
	}
	if !requireRestrictRight(b, ctx, chat, user.Id) {
		return ext.EndGroups
	}

	var replyText string

	if len(args) == 0 {
		replyText, _ = tr.GetString("warns_limit_set_help")
	} else {
		num, err := strconv.Atoi(args[0])
		if err != nil {
			temp, _ := tr.GetString("warns_invalid_number")
			replyText = fmt.Sprintf(temp, html.EscapeString(args[0]))
		} else {
			defer commandAudit(b, ctx, chat, settingsPageWarns).done()
			result := applyWarnLimit(tracing.UpdateContext(ctx), chat.Id, num)
			switch result.Outcome {
			case warnSettingsSaveFailed:
				log.Errorf("[Warns] SetWarnLimit failed for chat %d: %v", chat.Id, result.Err)
				errText, _ := tr.GetString(result.Key)
				_, _ = msg.Reply(b, errText, formatting.Shtml())
				return ext.EndGroups
			case warnSettingsOutOfRange:
				replyText, _ = tr.GetString(result.Key)
			default:
				temp, _ := tr.GetString(result.Key)
				replyText = fmt.Sprintf(temp, num)
			}
		}
	}

	_, err := msg.Reply(b, replyText, formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

func (moduleStruct) resetWarns(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	if !chat_status.RequireGroup(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_group_only_error", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.RequireBotAdmin(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_not_admin", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.RequireUserAdmin(b, ctx, nil, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return ext.EndGroups
	}

	userId := extraction.ExtractUser(b, ctx)
	if userId == -1 {
		return ext.EndGroups
	} else if chat_status.IsChannelId(userId) {
		text, _ := tr.GetString("common_anonymous_user_error")
		_, err := msg.Reply(b, text, nil)
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	} else if userId == 0 {
		text, _ := tr.GetString("common_no_user_specified")
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}
	if !extraction.ConfirmUsername(b, ctx, userId) {
		return ext.EndGroups
	}

	removed, resetErr := warns.ResetUserWarnsAt(tracing.UpdateContext(ctx), userId, chat.Id, punishNow())
	var text string
	if resetErr != nil {
		text, _ = tr.GetString("error_generic")
	} else if removed {
		text, _ = tr.GetString("warns_reset_success")
		defer func() {
			recordModeration(b, byAdmin(ctx, user, modEntry{
				Chat: chat, TargetID: userId, Action: modrecords.ActionResetWarns, Source: modrecords.SourceCommand,
			}))
		}()
	} else {
		text, _ = tr.GetString("warns_no_warns_to_remove")
	}
	_, err := msg.Reply(b, text, formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

func (moduleStruct) resetAllWarns(b *gotgbot.Bot, ctx *ext.Context) error {
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	yesText, _ := tr.GetString("common_yes")
	noText, _ := tr.GetString("common_no")

	if !chat_status.RequireGroup(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_group_only_error", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.RequireUserOwner(b, ctx, nil, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_owner_cmd_error", "chat_status_owner_button_error", chat_status.WithReply())
		return ext.EndGroups
	}

	warnrc := warns.GetAllChatWarns(chat.Id)
	if warnrc == 0 {
		text, _ := tr.GetString("warns_no_users_warned")
		_, err := msg.Reply(b, text, formatting.Shtml())
		return err
	}

	if chat_status.RequireUserOwner(b, ctx, chat, user.Id) {
		text, _ := tr.GetString("warns_reset_all_confirm")
		_, err := msg.Reply(b, text,
			&gotgbot.SendMessageOpts{
				ReplyMarkup: gotgbot.InlineKeyboardMarkup{
					InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
						{
							{
								Text:         yesText,
								CallbackData: encodeCallbackData("rmAllChatWarns", map[string]string{"a": "yes"}),
							},
							{
								Text:         noText,
								CallbackData: encodeCallbackData("rmAllChatWarns", map[string]string{"a": "no"}),
							},
						},
					},
				},
			},
		)
		if err != nil {
			log.Error(err)
			return err
		}
	}

	return ext.EndGroups
}

func (moduleStruct) warnsButtonHandler(b *gotgbot.Bot, ctx *ext.Context) error {
	query, ok := callbackQueryFromContext(ctx)
	if !ok {
		return ext.EndGroups
	}
	user := query.From
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	if !chat_status.RequireUserOwner(b, ctx, nil, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_owner_cmd_error", "chat_status_owner_button_error", chat_status.WithReply())
		return ext.EndGroups
	}

	response := ""
	if decoded, ok := decodeCallbackData(query.Data, "rmAllChatWarns"); ok {
		response, _ = decoded.Field("a")
	}
	if response == "" {
		log.Warnf("[Warns] Invalid callback data format: %s", query.Data)
		return answerInvalidCallback(b, ctx, query)
	}
	var helpText string

	var replyText string

	chat := ctx.EffectiveChat
	switch response {
	case "yes":
		if chat == nil {
			helpText, _ = tr.GetString("error_generic")
			replyText = helpText
			break
		}
		warned := warns.GetAllChatWarns(chat.Id)
		if err := warns.ResetAllChatWarns(chat.Id); err == nil {
			if warned > 0 {
				logAdminAction(b, chat, pressActorOf(b, chat, user), "♻️", "RESETWARNS", nil, logCounted(warned, "resetallwarns"))
			}
			helpText, _ = tr.GetString("warns_reset_all_success")
			replyText, _ = tr.GetString("warns_reset_all_final")
		} else {
			helpText, _ = tr.GetString("error_generic")
			replyText = helpText
		}
	case "no":
		helpText, _ = tr.GetString("warns_reset_all_cancelled")
		replyText = helpText
	default:
		return answerInvalidCallback(b, ctx, query)
	}

	if query.Message == nil {
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: helpText})
		return ext.EndGroups
	}

	_, _, err := query.Message.EditText(b, &gotgbot.EditMessageTextOpts{Text: replyText})
	if err != nil {
		log.Error(err)
		return err
	}

	_, err = query.Answer(b,
		&gotgbot.AnswerCallbackQueryOpts{
			Text: helpText,
		},
	)
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

func (moduleStruct) removeWarn(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	if !chat_status.RequireGroup(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_group_only_error", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.RequireBotAdmin(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_not_admin", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.RequireUserAdmin(b, ctx, nil, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return ext.EndGroups
	}

	userId := extraction.ExtractUser(b, ctx)
	if userId == -1 {
		return ext.EndGroups
	} else if chat_status.IsChannelId(userId) {
		text, _ := tr.GetString("common_anonymous_user_error")
		_, err := msg.Reply(b, text, nil)
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	} else if userId == 0 {
		text, _ := tr.GetString("common_no_user_specified")
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}
	if !extraction.ConfirmUsername(b, ctx, userId) {
		return ext.EndGroups
	}

	var replyText string
	removed, removeErr := warns.RemoveWarnAt(tracing.UpdateContext(ctx), userId, chat.Id, punishNow())
	if removeErr != nil {
		replyText, _ = tr.GetString("error_generic")
	} else if removed {
		temp, _ := tr.GetString("warns_removed_by")
		replyText = fmt.Sprintf(temp, formatting.MentionHtml(user.Id, user.FirstName))
		defer func() {
			recordModeration(b, byAdmin(ctx, user, modEntry{
				Chat: chat, TargetID: userId, Action: modrecords.ActionUnwarn, Source: modrecords.SourceCommand,
			}))
		}()
	} else {
		replyText, _ = tr.GetString("warns_no_warns_to_remove")
	}

	_, err := msg.Reply(b, replyText, formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}
	return ext.EndGroups
}

var (
	warnDesc        = helpers.CommandDescriptor{Name: "warn"}
	swarnDesc       = helpers.CommandDescriptor{Name: "swarn"}
	dwarnDesc       = helpers.CommandDescriptor{Name: "dwarn"}
	resetWarnsDesc  = helpers.CommandDescriptor{Name: "resetwarns", Aliases: []string{"resetwarn"}}
	removeWarnDesc  = helpers.CommandDescriptor{Name: "rmwarn", Aliases: []string{"unwarn"}}
	warnsStatusDesc = helpers.CommandDescriptor{Name: "warns", Disableable: true}
)

func adminBotUserChecks(cmd string) []helpers.CheckFunc {
	return []helpers.CheckFunc{
		helpers.CheckDisabled(cmd),
		helpers.RequireGroup(),
		helpers.RequireBotAdmin(),
		helpers.RequireUserAdmin(),
	}
}

func initWarnDescs() {
	warnDesc.RequiredChecks = restrictChecks("warn")
	swarnDesc.RequiredChecks = restrictChecks("swarn")
	dwarnDesc.RequiredChecks = deleteRestrictChecks("dwarn")
	resetWarnsDesc.RequiredChecks = append(adminBotUserChecks("resetwarns"), helpers.CanUserRestrict())
	removeWarnDesc.RequiredChecks = append(adminBotUserChecks("rmwarn"), helpers.CanUserRestrict())
	warnsStatusDesc.RequiredChecks = []helpers.CheckFunc{helpers.CheckDisabled("warns")}
}

func LoadWarns(dispatcher *ext.Dispatcher) {
	SetModuleEnabled(warnsModule.moduleName, true)
	initWarnDescs()

	helpers.WrapCommand(dispatcher, warnDesc, pipelineHandler(warnsModule.warnUser))
	helpers.WrapCommand(dispatcher, swarnDesc, pipelineHandler(warnsModule.sWarnUser))
	helpers.WrapCommand(dispatcher, dwarnDesc, pipelineHandler(warnsModule.dWarnUser))
	helpers.WrapCommand(dispatcher, resetWarnsDesc, pipelineHandler(warnsModule.resetWarns))
	helpers.WrapCommand(dispatcher, removeWarnDesc, pipelineHandler(warnsModule.removeWarn))
	helpers.WrapCommand(dispatcher, warnsStatusDesc, pipelineHandler(warnsModule.warns))
	for _, cfg := range []struct {
		name    string
		handler func(*gotgbot.Bot, *ext.Context) error
	}{
		{"setwarnlimit", warnsModule.setWarnLimit},
		{"setwarnmode", warnsModule.setWarnMode},
		{"resetallwarns", warnsModule.resetAllWarns},
	} {
		desc := helpers.CommandDescriptor{
			Name:           cfg.name,
			RequiredChecks: []helpers.CheckFunc{helpers.CheckDisabled(cfg.name)},
		}
		helpers.WrapCommand(dispatcher, desc, pipelineHandler(cfg.handler))
	}
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix("rmAllChatWarns"), warnsModule.warnsButtonHandler))
	helpers.WrapCommand(dispatcher, helpers.CommandDescriptor{
		Name: "warnings",
		RequiredChecks: []helpers.CheckFunc{
			helpers.CheckDisabled("warnings"),
			helpers.RequireGroup(),
			helpers.RequireBotAdmin(),
			helpers.RequireUserAdmin(),
		},
	}, pipelineHandler(warnsModule.warnings))
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix("rmWarn"), warnsModule.rmWarnButton))
}

func init() {
	RegisterLegacyModule("Warns", 200, LoadWarns)
	initWarnDescs()
	RegisterAnonymousAdminHandler("warn", anonPipelineHandler(warnDesc, warnsModule.warnUser))
	RegisterAnonymousAdminHandler("swarn", anonPipelineHandler(swarnDesc, warnsModule.sWarnUser))
	RegisterAnonymousAdminHandler("dwarn", anonPipelineHandler(dwarnDesc, warnsModule.dWarnUser))
	for _, name := range []string{"resetwarns", "resetwarn"} {
		RegisterAnonymousAdminHandler(name, anonPipelineHandler(resetWarnsDesc, warnsModule.resetWarns))
	}
	for _, name := range []string{"rmwarn", "unwarn"} {
		RegisterAnonymousAdminHandler(name, anonPipelineHandler(removeWarnDesc, warnsModule.removeWarn))
	}
	for name, handler := range map[string]func(*gotgbot.Bot, *ext.Context) error{
		"setwarnlimit": warnsModule.setWarnLimit,
		"setwarnmode":  warnsModule.setWarnMode,
	} {
		desc := helpers.CommandDescriptor{Name: name, RequiredChecks: []helpers.CheckFunc{helpers.CheckDisabled(name)}}
		RegisterAnonymousAdminHandler(name, anonPipelineHandler(desc, handler))
	}
}
