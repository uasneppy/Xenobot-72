package modules

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"
	"github.com/eko/gocache/lib/v4/store"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/tracing"
)

const logHandlerGroup = 11

var logChannelsModule = moduleStruct{
	moduleName:   "LogChannels",
	handlerGroup: logHandlerGroup,
}

func setlogPendingKey(channelID, messageID int64) string {
	return fmt.Sprintf("xenobot:setlog:%d:%d", channelID, messageID)
}

// pendingMarkerTTL is how long a channel post's marker waits for its forward (/setlog and
// /setfedlog).
const pendingMarkerTTL = time.Hour

// storePendingMarker records the marker of a channel post under key for pendingMarkerTTL. The key
// sits outside the xenobot:cache: prefix. It fails when there is no marshaler, so a caller can tell
// the poster the request was not recorded.
func storePendingMarker(key string, value []byte) error {
	m := cache.GetMarshal()
	if m == nil {
		return errors.New("no cache marshaler")
	}
	return m.Set(cache.Context, key, value, store.WithExpiration(pendingMarkerTTL))
}

// peekPendingMarker reads a marker without consuming it. It fails closed: no marshaler, a miss
// and a read error are all "no marker".
func peekPendingMarker(key string) ([]byte, bool) {
	m := cache.GetMarshal()
	if m == nil {
		return nil, false
	}
	var marker []byte
	if _, err := m.Get(cache.Context, key, &marker); err != nil {
		return nil, false
	}
	return marker, true
}

// pendingMarkerConsumeMu serialises consumePendingMarker's get and delete when there is no Redis,
// so the fallback store takes a marker once on this process too.
var pendingMarkerConsumeMu sync.Mutex

// consumePendingMarker takes a marker once. With Redis it is one GETDEL, so concurrent forwards of
// the same channel post bind once; without Redis it is the marshaler's get then delete under
// pendingMarkerConsumeMu.
func consumePendingMarker(key string) bool {
	if rdb := cache.GetRedisClient(); rdb != nil {
		return rdb.GetDel(cache.Context, key).Err() == nil
	}
	pendingMarkerConsumeMu.Lock()
	defer pendingMarkerConsumeMu.Unlock()
	m := cache.GetMarshal()
	if m == nil {
		return false
	}
	var marker []byte
	if _, err := m.Get(cache.Context, key, &marker); err != nil {
		return false
	}
	_ = m.Delete(cache.Context, key)
	return true
}

// channelForwardOrigin reports the channel and the message ID a forwarded channel post came
// from. It is false for a nil message, a message that is not a forward, and a forward whose
// origin is not a channel.
func channelForwardOrigin(msg *gotgbot.Message) (channelID, messageID int64, ok bool) {
	if msg == nil || msg.ForwardOrigin == nil {
		return 0, 0, false
	}
	origin := msg.ForwardOrigin.MergeMessageOrigin()
	if origin.Chat == nil || origin.Chat.Type != "channel" {
		return 0, 0, false
	}
	return origin.Chat.Id, origin.MessageId, true
}

// forwarderRunsChannel is the last check of a /setlog or /setarchive forward before its marker is
// taken: whoever forwards the post has to be the channel's creator or an administrator who may post
// there, read live. Without it anyone who sees the post could give the channel to a group of their
// own. The bot is an administrator of the channel, so it can ask; a failed read refuses, and so does
// an anonymous administrator of the group, who cannot be told apart. It answers a refusal itself.
func forwarderRunsChannel(b *gotgbot.Bot, ctx *ext.Context, channelID, userID int64) bool {
	anonymous := ctx.EffectiveSender != nil && ctx.EffectiveSender.IsAnonymousAdmin()
	if !anonymous {
		member, err := b.GetChatMember(channelID, userID, nil)
		if err != nil || member == nil {
			log.Warnf("[LogChannels] live check of user %d in channel %d failed: %v", userID, channelID, err)
		} else {
			m := member.MergeChatMember()
			if m.Status == gotgbot.ChatMemberStatusCreator ||
				(m.Status == gotgbot.ChatMemberStatusAdministrator && m.CanPostMessages) {
				return true
			}
		}
	}
	text, _ := ctxTr(ctx).GetString("channel_link_not_admin")
	replyHTML(b, ctx.EffectiveMessage, text)
	return false
}

// setLog is /setlog. In a channel (step 1) the post needs no sender: it records a one-hour marker
// for the post and asks for the forward. In a group, a forward of a marked post by a live
// administrator binds the channel (step 2, bindSetLogForward), because the forward still carries
// the command text and this handler sees it before the group-11 watcher; anything else answers
// logs_need_channel.
func (moduleStruct) setLog(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	if chat == nil || msg == nil {
		return ext.EndGroups
	}
	if chat.Type == "channel" {
		tr := ctxTr(ctx)
		if err := storePendingMarker(setlogPendingKey(chat.Id, msg.MessageId), []byte("1")); err != nil {
			log.Errorf("[LogChannels] failed to store pending setlog for channel %d: %v", chat.Id, err)
			text, _ := tr.GetString("common_settings_save_failed")
			replyHTML(b, msg, text)
			return ext.EndGroups
		}
		text, _ := tr.GetString("logs_forward_to_group")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if requireUser(b, ctx) == nil {
		return ext.EndGroups
	}
	if bindSetLogForward(b, ctx) {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	text, _ := tr.GetString("logs_need_channel")
	replyHTML(b, msg, text)
	return ext.EndGroups
}

func (moduleStruct) unsetLog(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	from := chat_status.RequireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	if chat == nil || chat.Type == "private" {
		text, _ := tr.GetString("logs_group_only")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if !chat_status.RequireUserAdmin(b, ctx, chat, from.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return ext.EndGroups
	}
	if !requireChangeInfoRight(b, ctx, chat, from.Id) {
		return ext.EndGroups
	}
	to, had := logTargetOf(chat, logchannels.CategorySettings)
	if err := logchannels.Unset(chat.Id); err != nil {
		text, _ := tr.GetString("logs_not_set")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	text, _ := tr.GetString("logs_unset_ok")
	replyHTML(b, msg, text)
	if had {
		logSettingsPost(b, chat, logActorOf(ctx, from), settingsPageLog, to, had, func(v logView) []logLine {
			return logStateLine(v, "log_l_logchannel", "log_w_unlinked")
		})
	}
	return ext.EndGroups
}

func (moduleStruct) logChannel(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	from := chat_status.RequireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	if chat == nil || chat.Type == "private" {
		text, _ := tr.GetString("logs_group_only")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	// The log channel is private to the administrators: a member is never shown its ID.
	if !chat_status.RequireUserAdmin(b, ctx, chat, from.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return ext.EndGroups
	}
	settings := logchannels.GetContext(tracing.UpdateContext(ctx), chat.Id)
	if settings == nil {
		text, _ := tr.GetString("logs_not_set")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	text, _ := tr.GetString("logs_current", i18n.TranslationParams{
		"id": strconv.FormatInt(settings.LogChannelID, 10),
	})
	replyHTML(b, msg, text)
	return ext.EndGroups
}

func (moduleStruct) logCategories(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	if chat_status.RequireUser(b, ctx) == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	text, _ := tr.GetString("logs_categories")
	replyHTML(b, msg, text)
	return ext.EndGroups
}

func (m moduleStruct) enableLog(b *gotgbot.Bot, ctx *ext.Context) error {
	return m.setLogCategories(b, ctx, true)
}

func (m moduleStruct) disableLog(b *gotgbot.Bot, ctx *ext.Context) error {
	return m.setLogCategories(b, ctx, false)
}

// logCategoryWrites is the one-category write applyLogCategory goes through. It is a variable
// only so a test can make the write fail.
var logCategoryWrites = logchannels.SetCategory

// logApplyOutcome is how applyLogCategory ended.
type logApplyOutcome int

const (
	// logApplied is the zero value: the category was stored (or was already in that state).
	logApplied logApplyOutcome = iota
	// logUnknownCategory is a name that is not one of logchannels.AllCategories; nothing was
	// written.
	logUnknownCategory
	// logNotSet is a chat with no linked log channel; nothing was written.
	logNotSet
	// logSaveFailed is a write that failed; Err holds the error.
	logSaveFailed
)

// logApplyResult is what applyLogCategory reports: the outcome, the locale key of the reply the
// commands use for it (logs_unknown_category, logs_not_set, common_settings_save_failed, or
// logs_enabled / logs_disabled for an applied write), the log channel row read back after an
// applied write (nil when the read-back failed or found no channel) and the error: the write's
// for logSaveFailed, the read-back's for an applied write whose read-back failed.
type logApplyResult struct {
	Outcome logApplyOutcome
	Key     string
	Row     *models.LogChannel
	Err     error
}

// applyLogCategory turns one log category of a chat on or off. It is the one write path of
// /log and /nolog (which call it once per category they are given and keep their own loop,
// checks, reply and settings log post) and of the settings menu's Log channel page. The name
// is validated with logchannels.IsValidCategory, which lower-cases and trims it like the
// repository does, before any write; the write (logchannels.SetCategory) drops the
// log_channel:<chat> cache key. It sends nothing.
func applyLogCategory(ctx context.Context, chatID int64, name string, on bool) logApplyResult {
	if !logchannels.IsValidCategory(name) {
		return logApplyResult{Outcome: logUnknownCategory, Key: "logs_unknown_category"}
	}
	if err := logCategoryWrites(chatID, name, on); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return logApplyResult{Outcome: logNotSet, Key: "logs_not_set", Err: err}
		}
		log.Errorf("[LogChannels] SetCategory failed for chat %d: %v", chatID, err)
		return logApplyResult{Outcome: logSaveFailed, Key: "common_settings_save_failed", Err: err}
	}
	key := "logs_disabled"
	if on {
		key = "logs_enabled"
	}
	row, err := logchannels.LoadContext(ctx, chatID)
	return logApplyResult{Outcome: logApplied, Key: key, Row: row, Err: err}
}

func (moduleStruct) setLogCategories(b *gotgbot.Bot, ctx *ext.Context, enable bool) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	from := chat_status.RequireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	if chat == nil || chat.Type == "private" {
		text, _ := tr.GetString("logs_group_only")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if !chat_status.RequireUserAdmin(b, ctx, chat, from.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return ext.EndGroups
	}
	if !requireChangeInfoRight(b, ctx, chat, from.Id) {
		return ext.EndGroups
	}
	if logchannels.GetContext(tracing.UpdateContext(ctx), chat.Id) == nil {
		text, _ := tr.GetString("logs_not_set")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	args := ctx.Args()[1:]
	if len(args) == 0 {
		text, _ := tr.GetString("logs_usage")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	var unknown []string
	var changed []string
	// Resolved before the writes, so turning the settings category off is still told.
	to, had := logTargetOf(chat, logchannels.CategorySettings)
	for _, raw := range args {
		name := strings.ToLower(strings.TrimSpace(raw))
		// A failed save is logged by applyLogCategory and the loop goes on: when every save
		// fails the reply carries an empty list (pinned by the golden) and nothing is posted.
		switch res := applyLogCategory(tracing.UpdateContext(ctx), chat.Id, name, enable); res.Outcome {
		case logUnknownCategory:
			unknown = append(unknown, name)
		case logNotSet:
			text, _ := tr.GetString(res.Key)
			replyHTML(b, msg, text)
			return ext.EndGroups
		case logApplied:
			changed = append(changed, name)
		case logSaveFailed:
		}
	}
	if len(unknown) > 0 && len(changed) == 0 {
		text, _ := tr.GetString("logs_unknown_category")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	key := "logs_disabled"
	if enable {
		key = "logs_enabled"
	}
	text, _ := tr.GetString(key, i18n.TranslationParams{
		"cats": strings.Join(changed, ", "),
	})
	replyHTML(b, msg, text)
	if len(changed) > 0 {
		logSettingsPost(b, chat, logActorOf(ctx, from), settingsPageLog, to, had, func(v logView) []logLine {
			return logCategoryLines(v, changed, enable)
		})
	}
	return ext.EndGroups
}

// bindSetLogForward is step 2 of /setlog, shared by the command and the group-11 watcher: a
// forward, in a group, of a channel post that carries a live /setlog marker, by a live
// administrator of that group with can_change_info who also runs the channel (forwarderRunsChannel), binds the channel as
// the group's log channel. The checks run before the marker is consumed, so nobody else's forward
// burns it. It replies logs_set_ok and posts the settings log entry only when the channel was
// stored, and returns true then; a channel that had the log before is told that it moved. When the
// save fails after the marker was consumed it puts the marker back, replies
// common_settings_save_failed and returns true, so a later forward can still bind. It replies
// nothing on every other path.
func bindSetLogForward(b *gotgbot.Bot, ctx *ext.Context) bool {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	if msg == nil || chat == nil || (chat.Type != "group" && chat.Type != "supergroup") {
		return false
	}
	// A linked channel's automatic forward is nobody's forward: its from is the Telegram
	// service account, which the admin check would count as an administrator.
	if helpers.IsAutomaticForward(msg) {
		return false
	}
	channelID, messageID, ok := channelForwardOrigin(msg)
	if !ok || messageID == 0 {
		return false
	}
	key := setlogPendingKey(channelID, messageID)
	if _, ok := peekPendingMarker(key); !ok {
		return false
	}
	from := chat_status.RequireUser(b, ctx)
	if from == nil {
		return false
	}
	if !chat_status.RequireUserAdmin(b, ctx, chat, from.Id) {
		return false
	}
	// An administrator without the right is told so, and the marker stays for one who has it.
	if !requireChangeInfoRight(b, ctx, chat, from.Id) {
		return true
	}
	if !forwarderRunsChannel(b, ctx, channelID, from.Id) {
		return true
	}
	if !consumePendingMarker(key) {
		return false
	}
	tr := ctxTr(ctx)
	// Read before the write, whatever categories are on: the channel that loses the log is told.
	old := logchannels.GetContext(tracing.UpdateContext(ctx), chat.Id)
	if err := logchannels.Set(chat.Id, chat.Title, channelID); err != nil {
		// The marker was consumed: give it back so the next forward can still bind.
		log.Errorf("[LogChannels] Set for chat %d: %v", chat.Id, err)
		if err := storePendingMarker(key, []byte("1")); err != nil {
			log.Errorf("[LogChannels] could not give back the setlog marker of channel %d: %v", channelID, err)
		}
		text, _ := tr.GetString("common_settings_save_failed")
		replyHTML(b, msg, text)
		return true
	}
	text, _ := tr.GetString("logs_set_ok")
	replyHTML(b, msg, text)
	logSettingsPost(b, chat, logActorOf(ctx, from), settingsPageLog, logTarget{}, false, func(v logView) []logLine {
		return logStateLine(v, "log_l_logchannel", "log_w_linked")
	})
	if old != nil && old.LogChannelID != channelID {
		to := logTarget{chat: *chat, channelID: old.LogChannelID}
		logSettingsPost(b, chat, logActorOf(ctx, from), settingsPageLog, to, true, func(v logView) []logLine {
			return logStateLine(v, "log_l_logchannel", "log_w_moved")
		})
	}
	return true
}

// captureSetLogForward is the group-11 watcher for a forward of a marked post that carries no
// command text (the group-0 command binds every forward that does). It never ends an update.
func (moduleStruct) captureSetLogForward(b *gotgbot.Bot, ctx *ext.Context) error {
	bindSetLogForward(b, ctx)
	return ext.ContinueGroups
}

func LoadLogChannels(dispatcher *ext.Dispatcher) {
	SetModuleEnabled(logChannelsModule.moduleName, true)

	// A channel post has no sender, so setlog is a raw command with channel posts allowed:
	// WrapCommand would reply to the sender-less update.
	dispatcher.AddHandler(helpers.NewBotCommand("setlog", logChannelsModule.setLog).SetAllowChannel(true))
	dispatcher.AddHandler(helpers.NewBotCommand("unsetlog", logChannelsModule.unsetLog))
	dispatcher.AddHandler(helpers.NewBotCommand("logchannel", logChannelsModule.logChannel))
	dispatcher.AddHandler(helpers.NewBotCommand("logcategories", logChannelsModule.logCategories))
	dispatcher.AddHandler(helpers.NewBotCommand("log", logChannelsModule.enableLog))
	dispatcher.AddHandler(helpers.NewBotCommand("nolog", logChannelsModule.disableLog))

	dispatcher.AddHandlerToGroup(
		handlers.NewMessage(message.All, logChannelsModule.captureSetLogForward),
		logChannelsModule.handlerGroup,
	)
}

func init() {
	RegisterLegacyModule("LogChannels", 55, LoadLogChannels)
	RegisterAnonymousAdminHandler("setlog", logChannelsModule.setLog)
	RegisterAnonymousAdminHandler("unsetlog", logChannelsModule.unsetLog)
	RegisterAnonymousAdminHandler("log", logChannelsModule.enableLog)
	RegisterAnonymousAdminHandler("nolog", logChannelsModule.disableLog)
}
