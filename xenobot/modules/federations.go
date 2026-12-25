package modules

import (
	"bytes"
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
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"
	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db/federations"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/tracing"
)

const (
	fedHandlerGroup      = -6
	fedExportCooldown    = 30 * time.Minute
	fedCallbackNamespace = "fed"
)

var federationsModule = moduleStruct{
	moduleName:   "Federations",
	handlerGroup: fedHandlerGroup,
}

func parseToggleArg(arg string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "on", "yes", "true", "enable":
		return true, true
	case "off", "no", "false", "disable":
		return false, true
	default:
		return false, false
	}
}

func parseFedID(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return "", false
	}
	return id.String(), true
}

func (moduleStruct) newFed(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	if !chat_status.RequirePrivate(b, ctx, chat) {
		text, _ := tr.GetString("feds_pm_only")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	name := strings.TrimSpace(strings.Join(ctx.Args()[1:], " "))
	if name == "" {
		text, _ := tr.GetString("feds_need_name")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	fed, err := federations.CreateFederation(from.Id, name)
	if err != nil {
		if errors.Is(err, federations.ErrAlreadyOwnsFed) {
			text, _ := tr.GetString("feds_already_own")
			replyHTML(b, msg, text)
			return ext.EndGroups
		}
		log.Errorf("[Federations] newFed: %v", err)
		text, _ := tr.GetString("feds_create_failed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	text, _ := tr.GetString("feds_created", i18n.TranslationParams{
		"name": html.EscapeString(fed.Name),
		"id":   fed.FedID,
	})
	replyHTML(b, msg, text)
	return ext.EndGroups
}

func (moduleStruct) renameFed(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	name := strings.TrimSpace(strings.Join(ctx.Args()[1:], " "))
	if name == "" {
		text, _ := tr.GetString("feds_need_name")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	var oldName string
	if before := federations.GetFedByOwner(from.Id); before != nil {
		oldName = before.Name
	}
	fed, err := federations.RenameFederation(from.Id, name)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			text, _ := tr.GetString("feds_no_fed")
			replyHTML(b, msg, text)
			return ext.EndGroups
		}
		text, _ := tr.GetString("feds_rename_failed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	text, _ := tr.GetString("feds_renamed", i18n.TranslationParams{
		"name": html.EscapeString(fed.Name),
	})
	replyHTML(b, msg, text)
	logFedChange(b, fed, from, "feds_log_renamed", i18n.TranslationParams{"old": html.EscapeString(oldName)})
	return ext.EndGroups
}

func (moduleStruct) delFed(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	if !chat_status.RequirePrivate(b, ctx, chat) {
		text, _ := tr.GetString("feds_pm_only")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	fed := federations.GetFedByOwner(from.Id)
	if fed == nil {
		text, _ := tr.GetString("feds_no_fed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	// The button names the federation it was drawn for, so a stale button can never delete a
	// federation the owner made later (MAL-09).
	data := encodeCallbackData(fedCallbackNamespace, map[string]string{"a": "del", "f": fed.FedID})
	cancel := encodeCallbackData(fedCallbackNamespace, map[string]string{"a": "noop"})
	confirm, _ := tr.GetString("feds_delfed_confirm", i18n.TranslationParams{
		"name": html.EscapeString(fed.Name),
	})
	yes, _ := tr.GetString("feds_delfed_confirm_btn")
	no, _ := tr.GetString("feds_delfed_cancel_btn")
	_, err := msg.Reply(b, confirm, &gotgbot.SendMessageOpts{
		ParseMode: formatting.HTML,
		ReplyMarkup: gotgbot.InlineKeyboardMarkup{
			InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
				{
					{Text: yes, CallbackData: data},
					{Text: no, CallbackData: cancel},
				},
			},
		},
	})
	if err != nil {
		log.Error(err)
	}
	return ext.EndGroups
}

func (moduleStruct) joinFed(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	if chat_status.RequirePrivate(b, ctx, chat) {
		text, _ := tr.GetString("feds_group_only")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if !chat_status.RequireUserOwner(b, ctx, chat, from.Id) {
		text, _ := tr.GetString("feds_owner_only_join")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	fedID, ok := parseFedID(strings.Join(ctx.Args()[1:], " "))
	if !ok {
		text, _ := tr.GetString("feds_invalid_id")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	fed := federations.GetFedContext(tracing.UpdateContext(ctx), fedID)
	if fed == nil {
		text, _ := tr.GetString("feds_not_found")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	err := federations.JoinFed(chat.Id, chat.Title, fedID)
	if err != nil {
		if errors.Is(err, federations.ErrAlreadyJoined) {
			text, _ := tr.GetString("feds_already_joined")
			replyHTML(b, msg, text)
			return ext.EndGroups
		}
		text, _ := tr.GetString("feds_join_failed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	commandEntry(b, chat, actorOfCommand(ctx), "log_w_fed_joined", logText(fed.Name, settingsAuditRunes))
	text, _ := tr.GetString("feds_joined", i18n.TranslationParams{
		"name": html.EscapeString(fed.Name),
		"id":   fed.FedID,
	})
	replyHTML(b, msg, text)
	logFedChat(b, fed, from, "feds_log_joined", chat)
	return ext.EndGroups
}

func (moduleStruct) leaveFed(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	if chat_status.RequirePrivate(b, ctx, chat) {
		text, _ := tr.GetString("feds_group_only")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if !chat_status.RequireUserOwner(b, ctx, chat, from.Id) {
		text, _ := tr.GetString("feds_owner_only_join")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	left := chatFedName(tracing.UpdateContext(ctx), chat)
	var leftFed *models.Federation
	if membership := federations.GetChatFedContext(tracing.UpdateContext(ctx), chat.Id); membership != nil {
		leftFed = federations.GetFedContext(tracing.UpdateContext(ctx), membership.FedID)
	}
	if err := federations.LeaveFed(chat.Id); err != nil {
		text, _ := tr.GetString("feds_not_in_fed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	commandEntry(b, chat, actorOfCommand(ctx), "log_w_fed_left", logText(left, settingsAuditRunes))
	text, _ := tr.GetString("feds_left")
	replyHTML(b, msg, text)
	logFedChat(b, leftFed, from, "feds_log_left", chat)
	return ext.EndGroups
}

func (moduleStruct) quietFed(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	if chat_status.RequirePrivate(b, ctx, chat) {
		text, _ := tr.GetString("feds_group_only")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if !chat_status.RequireUserAdmin(b, ctx, chat, from.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return ext.EndGroups
	}
	if federations.GetChatFedContext(tracing.UpdateContext(ctx), chat.Id) == nil {
		text, _ := tr.GetString("feds_not_in_fed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	args := ctx.Args()[1:]
	if len(args) == 0 {
		text, _ := tr.GetString("feds_invalid_toggle")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	enabled, ok := parseToggleArg(args[0])
	if !ok {
		text, _ := tr.GetString("feds_invalid_toggle")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	defer commandSetting(b, chat, actorOfCommand(ctx), "log_w_fed_quiet", fedQuietRead(chat.Id))()
	if err := federations.SetQuietFed(chat.Id, enabled); err != nil {
		text, _ := tr.GetString("feds_not_in_fed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	key := "feds_quiet_off"
	if enabled {
		key = "feds_quiet_on"
	}
	text, _ := tr.GetString(key)
	replyHTML(b, msg, text)
	return ext.EndGroups
}

func formatFedInfo(tr *i18n.Translator, fed *models.Federation) string {
	text, _ := tr.GetString("feds_info", i18n.TranslationParams{
		"name":   html.EscapeString(fed.Name),
		"id":     fed.FedID,
		"owner":  strconv.FormatInt(fed.OwnerID, 10),
		"chats":  federations.CountFedChats(fed.FedID),
		"bans":   federations.CountFedBans(fed.FedID),
		"admins": len(federations.ListFedAdmins(fed.FedID)),
		"subs":   len(federations.ListSubscribedFedIDs(fed.FedID)),
		"reason": strconv.FormatBool(fed.RequireReason),
		"notify": strconv.FormatBool(fed.NotifyOwner),
	})
	return text
}

func (moduleStruct) fedInfo(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	if chat_status.CheckDisabledCmd(b, msg, "fedinfo") {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	arg := strings.TrimSpace(strings.Join(ctx.Args()[1:], " "))
	var fed *models.Federation
	if arg != "" {
		fedID, ok := parseFedID(arg)
		if !ok {
			text, _ := tr.GetString("feds_invalid_id")
			replyHTML(b, msg, text)
			return ext.EndGroups
		}
		fed = federations.GetFedContext(tracing.UpdateContext(ctx), fedID)
	} else if !chat_status.RequirePrivate(b, ctx, chat) {
		if membership := federations.GetChatFedContext(tracing.UpdateContext(ctx), chat.Id); membership != nil {
			fed = federations.GetFedContext(tracing.UpdateContext(ctx), membership.FedID)
		}
	}
	if fed == nil {
		fed = federations.GetFedByOwner(from.Id)
	}
	if fed == nil {
		text, _ := tr.GetString("feds_not_found")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	replyHTML(b, msg, formatFedInfo(tr, fed))
	return ext.EndGroups
}

func (moduleStruct) fedAdmins(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	if chat_status.CheckDisabledCmd(b, msg, "fedadmins") {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	arg := strings.TrimSpace(strings.Join(ctx.Args()[1:], " "))
	var fed *models.Federation
	if arg != "" {
		fedID, ok := parseFedID(arg)
		if !ok {
			text, _ := tr.GetString("feds_invalid_id")
			replyHTML(b, msg, text)
			return ext.EndGroups
		}
		fed = federations.GetFedContext(tracing.UpdateContext(ctx), fedID)
	} else {
		fed = federations.GetFedByOwner(from.Id)
		if fed == nil {
			if membership := federations.GetChatFedContext(tracing.UpdateContext(ctx), ctx.EffectiveChat.Id); membership != nil {
				fed = federations.GetFedContext(tracing.UpdateContext(ctx), membership.FedID)
			}
		}
	}
	if fed == nil {
		text, _ := tr.GetString("feds_not_found")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	var bld strings.Builder
	header, _ := tr.GetString("feds_admins_header", i18n.TranslationParams{
		"name": html.EscapeString(fed.Name),
	})
	bld.WriteString(header)
	bld.WriteString("\n")
	fmt.Fprintf(&bld, "• %s (<code>%d</code>)", formatting.MentionHtml(fed.OwnerID, "owner"), fed.OwnerID)
	for _, adminID := range federations.ListFedAdmins(fed.FedID) {
		_, name, found := user.GetUserInfoById(adminID)
		if !found || name == "" {
			name = strconv.FormatInt(adminID, 10)
		}
		fmt.Fprintf(&bld, "\n• %s (<code>%d</code>)", formatting.MentionHtml(adminID, name), adminID)
	}
	replyHTML(b, msg, bld.String())
	return ext.EndGroups
}

func (moduleStruct) chatFed(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	if requireUser(b, ctx) == nil {
		return ext.EndGroups
	}
	if chat_status.CheckDisabledCmd(b, msg, "chatfed") {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	if chat_status.RequirePrivate(b, ctx, chat) {
		text, _ := tr.GetString("feds_group_only")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	membership := federations.GetChatFedContext(tracing.UpdateContext(ctx), chat.Id)
	if membership == nil {
		text, _ := tr.GetString("feds_not_in_fed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	fed := federations.GetFedContext(tracing.UpdateContext(ctx), membership.FedID)
	if fed == nil {
		text, _ := tr.GetString("feds_not_in_fed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	text, _ := tr.GetString("feds_chatfed", i18n.TranslationParams{
		"name": html.EscapeString(fed.Name),
		"id":   fed.FedID,
	})
	replyHTML(b, msg, text)
	return ext.EndGroups
}

func (moduleStruct) myFeds(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	feds := federations.ListFedsForAdmin(from.Id)
	if len(feds) == 0 {
		text, _ := tr.GetString("feds_myfeds_none")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	header, _ := tr.GetString("feds_myfeds_header")
	var bld strings.Builder
	bld.WriteString(header)
	for _, fed := range feds {
		role := "admin"
		if fed.OwnerID == from.Id {
			role = "owner"
		}
		fmt.Fprintf(&bld, "\n• <b>%s</b> (<code>%s</code>) — %s", html.EscapeString(fed.Name), fed.FedID, role)
	}
	replyHTML(b, msg, bld.String())
	return ext.EndGroups
}

func ownedFedOrReply(b *gotgbot.Bot, ctx *ext.Context) *models.Federation {
	from := ctx.EffectiveUser
	tr := ctxTr(ctx)
	fed := federations.GetFedByOwner(from.Id)
	if fed == nil {
		text, _ := tr.GetString("feds_no_fed")
		replyHTML(b, ctx.EffectiveMessage, text)
	}
	return fed
}

func (m moduleStruct) fedPromote(b *gotgbot.Bot, ctx *ext.Context) error {
	return m.changeFedAdmin(b, ctx, true)
}

func (m moduleStruct) fedDemote(b *gotgbot.Bot, ctx *ext.Context) error {
	return m.changeFedAdmin(b, ctx, false)
}

func (moduleStruct) changeFedAdmin(b *gotgbot.Bot, ctx *ext.Context, promote bool) error {
	msg := ctx.EffectiveMessage
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	fed := ownedFedOrReply(b, ctx)
	if fed == nil {
		return ext.EndGroups
	}
	targetID := extraction.ExtractUser(b, ctx)
	if targetID == -1 {
		return ext.EndGroups
	}
	if targetID == 0 {
		text, _ := tr.GetString("common_no_user_specified")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if promote && !extraction.ConfirmUsername(b, ctx, targetID) {
		return ext.EndGroups
	}
	if targetID == from.Id {
		text, _ := tr.GetString("feds_cannot_promote_self")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if targetID == fed.OwnerID {
		text, _ := tr.GetString("feds_cannot_promote_owner")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if promote {
		err := federations.PromoteFedAdmin(fed.FedID, targetID)
		if err != nil {
			if errors.Is(err, federations.ErrAlreadyAdmin) || errors.Is(err, federations.ErrOwnerIsAdmin) {
				text, _ := tr.GetString("feds_already_admin")
				replyHTML(b, msg, text)
				return ext.EndGroups
			}
			text, _ := tr.GetString("feds_create_failed")
			replyHTML(b, msg, text)
			return ext.EndGroups
		}
		target := formatting.MentionHtml(targetID, strconv.FormatInt(targetID, 10))
		text, _ := tr.GetString("feds_promoted", i18n.TranslationParams{"user": target})
		replyHTML(b, msg, text)
		logFedChange(b, fed, from, "feds_log_promoted", i18n.TranslationParams{"target": target})
		return ext.EndGroups
	}
	if err := federations.DemoteFedAdmin(fed.FedID, targetID); err != nil {
		text, _ := tr.GetString("feds_not_fed_admin")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	target := formatting.MentionHtml(targetID, strconv.FormatInt(targetID, 10))
	text, _ := tr.GetString("feds_demoted", i18n.TranslationParams{"user": target})
	replyHTML(b, msg, text)
	logFedChange(b, fed, from, "feds_log_demoted", i18n.TranslationParams{"target": target})
	return ext.EndGroups
}

func (moduleStruct) fedDemoteMe(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	fedID, ok := parseFedID(strings.Join(ctx.Args()[1:], " "))
	if !ok {
		text, _ := tr.GetString("feds_invalid_id")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if federations.IsFedOwner(fedID, from.Id) {
		text, _ := tr.GetString("feds_cannot_promote_owner")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if err := federations.DemoteFedAdmin(fedID, from.Id); err != nil {
		text, _ := tr.GetString("feds_demoteme_not_admin")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	text, _ := tr.GetString("feds_demoteme_ok")
	replyHTML(b, msg, text)
	return ext.EndGroups
}

func (moduleStruct) fedReason(b *gotgbot.Bot, ctx *ext.Context) error {
	return toggleOwnedFed(b, ctx, func(fed *models.Federation, enabled bool) error {
		if err := federations.SetRequireReason(fed.FedID, enabled); err != nil {
			return err
		}
		key := "feds_log_reason_off"
		if enabled {
			key = "feds_log_reason_on"
		}
		logFedChange(b, fed, ctx.EffectiveUser, key, nil)
		return nil
	}, "feds_fedreason_on", "feds_fedreason_off")
}

func (moduleStruct) fedNotif(b *gotgbot.Bot, ctx *ext.Context) error {
	return toggleOwnedFed(b, ctx, func(fed *models.Federation, enabled bool) error {
		return federations.SetNotifyOwner(fed.FedID, enabled)
	}, "feds_fednotif_on", "feds_fednotif_off")
}

func toggleOwnedFed(
	b *gotgbot.Bot,
	ctx *ext.Context,
	set func(*models.Federation, bool) error,
	onKey, offKey string,
) error {
	msg := ctx.EffectiveMessage
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	fed := ownedFedOrReply(b, ctx)
	if fed == nil {
		return ext.EndGroups
	}
	args := ctx.Args()[1:]
	if len(args) == 0 {
		text, _ := tr.GetString("feds_invalid_toggle")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	enabled, ok := parseToggleArg(args[0])
	if !ok {
		text, _ := tr.GetString("feds_invalid_toggle")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if err := set(fed, enabled); err != nil {
		text, _ := tr.GetString("feds_create_failed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	key := offKey
	if enabled {
		key = onKey
	}
	text, _ := tr.GetString(key)
	replyHTML(b, msg, text)
	return ext.EndGroups
}

func resolveFbanFed(b *gotgbot.Bot, ctx *ext.Context, from *gotgbot.User) *models.Federation {
	chat := ctx.EffectiveChat
	tr := ctxTr(ctx)
	if chat_status.RequirePrivate(b, ctx, chat) {
		fed := federations.GetFedByOwner(from.Id)
		if fed == nil {
			text, _ := tr.GetString("feds_no_fed")
			replyHTML(b, ctx.EffectiveMessage, text)
		}
		return fed
	}
	membership := federations.GetChatFedContext(tracing.UpdateContext(ctx), chat.Id)
	if membership == nil {
		text, _ := tr.GetString("feds_not_in_fed")
		replyHTML(b, ctx.EffectiveMessage, text)
		return nil
	}
	if !federations.IsFedAdmin(membership.FedID, from.Id) {
		text, _ := tr.GetString("feds_not_admin")
		replyHTML(b, ctx.EffectiveMessage, text)
		return nil
	}
	return federations.GetFedContext(tracing.UpdateContext(ctx), membership.FedID)
}

func (m moduleStruct) fban(b *gotgbot.Bot, ctx *ext.Context) error {
	return m.applyFban(b, ctx, true)
}

func (m moduleStruct) unfban(b *gotgbot.Bot, ctx *ext.Context) error {
	return m.applyFban(b, ctx, false)
}

func (moduleStruct) applyFban(b *gotgbot.Bot, ctx *ext.Context, ban bool) error {
	msg := ctx.EffectiveMessage
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	fed := resolveFbanFed(b, ctx, from)
	if fed == nil {
		return ext.EndGroups
	}
	targetID, reason := extraction.ExtractUserAndText(b, ctx)
	if targetID == -1 {
		return ext.EndGroups
	}
	if targetID == 0 {
		text, _ := tr.GetString("common_no_user_specified")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if !chat_status.IsValidUserId(targetID) {
		text, _ := tr.GetString("common_anonymous_user_error")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if !extraction.ConfirmUsername(b, ctx, targetID) {
		return ext.EndGroups
	}
	if targetID == from.Id || targetID == b.Id {
		text, _ := tr.GetString("feds_cannot_fban_self")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if targetID == fed.OwnerID {
		text, _ := tr.GetString("feds_cannot_fban_owner")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if federations.IsFedAdmin(fed.FedID, targetID) {
		text, _ := tr.GetString("feds_cannot_fban_admin")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if ban {
		if fed.RequireReason && strings.TrimSpace(reason) == "" {
			text, _ := tr.GetString("feds_need_reason")
			replyHTML(b, msg, text)
			return ext.EndGroups
		}
		previous := federations.GetFedBanContext(tracing.UpdateContext(ctx), fed.FedID, targetID)
		_, created, err := federations.Fban(fed.FedID, targetID, from.Id, reason)
		if err != nil {
			text, _ := tr.GetString("feds_fban_failed")
			replyHTML(b, msg, text)
			return ext.EndGroups
		}
		if !created {
			text, _ := tr.GetString("feds_fban_already")
			replyHTML(b, msg, text)
		} else {
			text, _ := tr.GetString("feds_fban_ok", i18n.TranslationParams{
				"user":   formatting.MentionHtml(targetID, strconv.FormatInt(targetID, 10)),
				"name":   html.EscapeString(fed.Name),
				"reason": html.EscapeString(reason),
			})
			replyHTML(b, msg, text)
		}
		// A repeated /fban with the same reason changes nothing: no second
		// announcement and no second ban loop.
		if fbanChanged(created, previous, reason) {
			notifyFedAction(b, fed, from, fmt.Sprintf(
				"FBAN <code>%d</code> by %s\nReason: %s",
				targetID,
				formatting.MentionHtml(from.Id, from.FirstName),
				html.EscapeString(reason),
			))
			queueFedFanout(fed.FedID, targetID, func() {
				runFedFanout(b, fed, *from, "FBAN", targetID, applyActiveFban, logFedFanout(b, fed, targetID, reason, true))
			})
		}
		return ext.EndGroups
	}
	tracked, err := federations.Unfban(fed.FedID, targetID)
	if err != nil {
		key := "common_settings_save_failed"
		if errors.Is(err, gorm.ErrRecordNotFound) {
			key = "feds_unfban_not_banned"
		}
		text, _ := tr.GetString(key)
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	text, _ := tr.GetString("feds_unfban_ok", i18n.TranslationParams{
		"user": formatting.MentionHtml(targetID, strconv.FormatInt(targetID, 10)),
		"name": html.EscapeString(fed.Name),
	})
	replyHTML(b, msg, text)
	notifyFedAction(b, fed, from, fmt.Sprintf(
		"UNFBAN <code>%d</code> by %s",
		targetID,
		formatting.MentionHtml(from.Id, from.FirstName),
	))
	queueFedFanout(fed.FedID, targetID, func() {
		runFedFanout(b, fed, *from, "UNFBAN", targetID, activeUnfban(tracked), logFedFanout(b, fed, targetID, "", false))
	})
	return ext.EndGroups
}

// fedFanoutJob is one waiting fan-out of a federation.
type fedFanoutJob struct {
	userID int64
	run    func()
}

// fedFanoutMax is how many fan-outs one federation may have waiting. Past it a ban is only
// stored, and the check at the user's next message or join carries it out.
const fedFanoutMax = 500

// fedFanouts holds the waiting fan-outs of every federation that has one running.
var fedFanouts = struct {
	sync.Mutex
	waiting map[string][]fedFanoutJob
}{waiting: make(map[string][]fedFanoutJob)}

// queueFedFanout runs a fan-out in the background, one at a time for each federation and in
// order, so one federation never takes more than one place in the shared pacer. A newer fan-out
// about a user takes the place of one that still waits.
func queueFedFanout(fedID string, userID int64, run func()) {
	fedFanouts.Lock()
	defer fedFanouts.Unlock()
	jobs, running := fedFanouts.waiting[fedID]
	for i := range jobs {
		if jobs[i].userID == userID {
			jobs[i].run = run
			return
		}
	}
	if len(jobs) >= fedFanoutMax {
		log.Warnf("[Federations] %d fan-outs of one federation are waiting; the one for user %d is left to the passive check", len(jobs), userID)
		return
	}
	fedFanouts.waiting[fedID] = append(jobs, fedFanoutJob{userID: userID, run: run})
	if !running {
		go drainFedFanouts(fedID)
	}
}

// drainFedFanouts runs the waiting fan-outs of one federation until none is left.
func drainFedFanouts(fedID string) {
	for {
		fedFanouts.Lock()
		jobs := fedFanouts.waiting[fedID]
		if len(jobs) == 0 {
			delete(fedFanouts.waiting, fedID)
			fedFanouts.Unlock()
			return
		}
		fedFanouts.waiting[fedID] = jobs[1:]
		fedFanouts.Unlock()
		func() {
			defer error_handling.RecoverFromPanic("drainFedFanouts", "Federations")
			jobs[0].run()
		}()
	}
}

// runFedFanout runs an fban or unfban across the federation's chats and, when some
// of them failed, follows the federation notice with "N of M groups failed" to the
// same destinations, so a partial failure is reported and never dropped. took is
// called for each chat the action took effect in.
func runFedFanout(b *gotgbot.Bot, fed *models.Federation, actor gotgbot.User, label string, userID int64,
	apply func(*gotgbot.Bot, string, int64, func(int64)) (failed, total int), took func(int64)) {
	defer error_handling.RecoverFromPanic("runFedFanout", "Federations")
	failed, total := apply(b, fed.FedID, userID, took)
	if failed == 0 {
		return
	}
	notifyFedAction(b, fed, &actor, fmt.Sprintf("%s <code>%d</code>: %d of %d groups failed", label, userID, failed, total))
}

// fedPacer paces the federation fan-out's Telegram calls fleet-wide, with its own
// keys so an /fban across many groups never spends the staff, lockdown, member
// requirements or deletion budgets.
var fedPacer = ratelimit.NewTelegramPacer(ratelimit.TelegramPacerOptions{
	NextKey:    "xenobot:fed:pace:next",
	BlockKey:   "xenobot:fed:pace:block",
	Interval:   100 * time.Millisecond,
	MaxRetries: 3,
	MaxWait:    60 * time.Second,
})

// fedCallTimeout bounds one Telegram request of the federation fan-out.
const fedCallTimeout = 10 * time.Second

// fedHeldBudget is how long a fan-out waits for its groups that are under a limit of their own.
const fedHeldBudget = time.Minute

// fedPaced runs one fan-out call through fedPacer, bounded by fedCallTimeout.
func fedPaced(ctx context.Context, chatID int64, call func(context.Context) error) error {
	return fedPacer.DoChat(ctx, chatID, func(callCtx context.Context) error {
		bounded, cancel := context.WithTimeout(callCtx, fedCallTimeout)
		defer cancel()
		return call(bounded)
	})
}

// fbanChanged reports whether an /fban changed anything worth announcing: a new ban,
// or a reason that differs from the stored one once both are trimmed.
func fbanChanged(created bool, previous *models.FederationBan, reason string) bool {
	if created || previous == nil {
		return true
	}
	return strings.TrimSpace(previous.Reason) != strings.TrimSpace(reason)
}

// fedEachChat makes one paced call per chat and returns how many failed and how many there
// were. A chat under a Telegram limit of its own is left for the end, so it does not hold up
// the others, and all of those together get fedHeldBudget. A failure is logged at Warn by IDs.
func fedEachChat(label string, userID int64, chatIDs []int64, call func(context.Context, int64) error, took func(int64)) (failed, total int) {
	var held []int64
	run := func(ctx context.Context, chatIDs []int64) {
		for _, chatID := range chatIDs {
			err := fedPaced(ctx, chatID, func(ctx context.Context) error { return call(ctx, chatID) })
			switch {
			case errors.Is(err, errFedLeaveChat):
			case errors.Is(err, ratelimit.ErrChatRateLimited) && ratelimit.HasShortChatWait(ctx):
				held = append(held, chatID)
			case err != nil:
				failed++
				log.Warnf("[Federations] active %s chat %d user %d: %v", label, chatID, userID, err)
			case took != nil:
				took(chatID)
			}
		}
	}
	run(ratelimit.ShortChatWait(context.Background()), chatIDs)
	if len(held) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), fedHeldBudget)
		defer cancel()
		run(ctx, held)
	}
	return failed, len(chatIDs)
}

// errFedLeaveChat is a fan-out call that found it has nothing to do in the chat.
var errFedLeaveChat = errors.New("federation fan-out: nothing to do in this chat")

// applyActiveFban bans the user in every chat of the federation the bot has seen
// them in, each call through fedPacer, and returns how many of those chats failed
// and how many there were. The member is read first: a chat that already banned them keeps
// its own ban, and only a ban placed here is recorded, so /unfban lifts no other. A failure
// is logged at Warn by IDs.
func applyActiveFban(b *gotgbot.Bot, fedID string, userID int64, took func(int64)) (failed, total int) {
	defer error_handling.RecoverFromPanic("applyActiveFban", "Federations")
	chatIDs, err := federations.ListFedChatIDs(fedID)
	if err != nil {
		log.Warnf("[Federations] active fban: listing the chats of a federation failed for user %d: %v", userID, err)
		return 0, 0
	}
	return fedEachChat("fban", userID, federations.ChatsContainingUser(userID, chatIDs), func(ctx context.Context, chatID int64) error {
		member, err := b.GetChatMemberWithContext(ctx, chatID, userID, nil)
		if err != nil {
			return err
		}
		if member.GetStatus() == gotgbot.ChatMemberStatusBanned {
			return errFedLeaveChat
		}
		if _, err := b.BanChatMemberWithContext(ctx, chatID, userID, nil); err != nil {
			return err
		}
		recordFedBan(fedID, chatID, userID)
		return nil
	}, took)
}

func recordFedBan(fedID string, chatID, userID int64) {
	if err := federations.RecordBanChat(fedID, chatID, userID); err != nil {
		log.Warnf("[Federations] the ban of user %d in chat %d was not recorded, /unfban will not lift it: %v", userID, chatID, err)
	}
}

// applyActiveUnfban mirrors applyActiveFban after an /unfban: it unbans the user, with
// only_if_banned so a member is never removed, in the chats where this federation's ban is
// recorded. A ban stored before there were records (tracked false) is lifted, as before, in
// every chat of the federation the bot has seen the user in. A record is dropped once the
// unban is confirmed.
func applyActiveUnfban(b *gotgbot.Bot, fedID string, userID int64, tracked bool, took func(int64)) (failed, total int) {
	defer error_handling.RecoverFromPanic("applyActiveUnfban", "Federations")
	chatIDs, err := federations.ListBanChats(fedID, userID)
	if err != nil {
		log.Warnf("[Federations] active unfban: the records of user %d could not be read, nothing is unbanned: %v", userID, err)
		return 0, 0
	}
	if !tracked {
		all, err := federations.ListFedChatIDs(fedID)
		if err != nil {
			log.Warnf("[Federations] active unfban: listing the chats of a federation failed for user %d: %v", userID, err)
			return 0, 0
		}
		for _, chatID := range federations.ChatsContainingUser(userID, all) {
			if !slices.Contains(chatIDs, chatID) {
				chatIDs = append(chatIDs, chatID)
			}
		}
	}
	var lift []int64
	for _, chatID := range chatIDs {
		if fedUnbanApplies(fedID, chatID, userID, tracked) {
			lift = append(lift, chatID)
		}
	}
	return fedEachChat("unfban", userID, lift, func(ctx context.Context, chatID int64) error {
		if _, err := b.UnbanChatMemberWithContext(ctx, chatID, userID, &gotgbot.UnbanChatMemberOpts{OnlyIfBanned: true}); err != nil {
			return err
		}
		if err := federations.DeleteBanChat(fedID, chatID, userID); err != nil {
			log.Warnf("[Federations] the record of user %d in chat %d was not dropped: %v", userID, chatID, err)
		}
		return nil
	}, took)
}

// activeUnfban is applyActiveUnfban for a removed ban, in the shape runFedFanout takes.
func activeUnfban(tracked bool) func(*gotgbot.Bot, string, int64, func(int64)) (int, int) {
	return func(b *gotgbot.Bot, fedID string, userID int64, took func(int64)) (int, int) {
		return applyActiveUnfban(b, fedID, userID, tracked, took)
	}
}

// fedUnbanApplies reports whether fedID's /unfban may lift the ban in the chat. A chat that
// no longer takes this federation's bans is left alone and its record dropped. A chat where
// another federation of its tree still bans the user keeps them out, and that federation takes
// the record; for an untracked ban it gets one whether or not there was one. Anything that
// cannot be read leaves the chat and the record as they are.
func fedUnbanApplies(fedID string, chatID, userID int64, tracked bool) bool {
	unreadable := func(err error) bool {
		log.Warnf("[Federations] active unfban: the bans of chat %d could not be read for user %d, nothing is unbanned there: %v", chatID, userID, err)
		return false
	}
	membership, err := federations.LoadChatFed(context.Background(), chatID)
	if err != nil {
		return unreadable(err)
	}
	reached := membership != nil && membership.FedID == fedID
	if membership != nil && !reached {
		subs, err := federations.LoadSubscribedFedIDs(membership.FedID)
		if err != nil {
			return unreadable(err)
		}
		reached = slices.Contains(subs, fedID)
	}
	if !reached {
		if err := federations.DeleteBanChat(fedID, chatID, userID); err != nil {
			log.Warnf("[Federations] the record of user %d in chat %d was not dropped: %v", userID, chatID, err)
		}
		return false
	}
	ban, source, err := federations.FindBanInFedTree(membership.FedID, userID)
	if err != nil {
		return unreadable(err)
	}
	if ban == nil {
		return true
	}
	// An untracked ban has no records to tell what it placed, and it is lifted wherever the user
	// was seen. The remaining federation takes the chat on the same footing, not on a confirmed
	// ban, or its own /unfban would never lift it.
	move := !tracked
	if tracked {
		var recorded []int64
		recorded, err = federations.ListBanChats(fedID, userID)
		move = slices.Contains(recorded, chatID)
	}
	if err == nil && move {
		err = federations.MoveBanChat(fedID, source, chatID, userID)
	}
	if err != nil {
		log.Warnf("[Federations] the record of user %d in chat %d was not moved: %v", userID, chatID, err)
	}
	return false
}

// fedLogAllowed reports whether the federation may still post in its log chat. /setfedlog typed in a
// group needs the owner to be an administrator there, and that is asked again, live, before every
// post: an owner who lost it could otherwise go on writing into the group through /fban reasons, and
// nothing in the group would show why. A definite no clears the link. A failed check posts nothing
// and keeps the link. A channel was linked by its own administrator's post, which needs nothing of
// the owner there, so a channel stays linked.
func fedLogAllowed(b *gotgbot.Bot, fed *models.Federation) bool {
	member, err := b.GetChatMember(fed.LogChatID, fed.OwnerID, nil)
	if err == nil && member != nil {
		switch member.GetStatus() {
		case gotgbot.ChatMemberStatusCreator, gotgbot.ChatMemberStatusAdministrator:
			return true
		}
	}
	chat, chatErr := b.GetChat(fed.LogChatID, nil)
	if chatErr != nil || chat == nil {
		log.Debugf("[Federations] fed log check: %v", chatErr)
		return false
	}
	if chat.Type == gotgbot.ChatTypeChannel {
		return true
	}
	if err != nil || member == nil {
		log.Warnf("[Federations] fed log check of owner %d in chat %d: %v", fed.OwnerID, fed.LogChatID, err)
		return false
	}
	if err := federations.ClearFedLogChat(fed.FedID, fed.LogChatID); err == nil {
		log.Infof("[Federations] fed log in chat %d cleared: owner %d is no administrator there", fed.LogChatID, fed.OwnerID)
	}
	return false
}

func notifyFedAction(b *gotgbot.Bot, fed *models.Federation, actor *gotgbot.User, htmlText string) {
	notifyFedText(b, fed, actor, func(*i18n.Translator) string { return htmlText }, nil)
}

// notifyFedText is notifyFedAction with the text written for each destination; logText, when
// not nil, writes the log chat's copy.
func notifyFedText(b *gotgbot.Bot, fed *models.Federation, actor *gotgbot.User,
	text func(*i18n.Translator) string, logText func(*i18n.Translator) string) {
	if fed == nil {
		return
	}
	if fed.NotifyOwner && (actor == nil || actor.Id != fed.OwnerID) {
		tr := i18n.MustNewTranslator(lang.GetUserLanguage(context.Background(), fed.OwnerID))
		if _, err := b.SendMessage(fed.OwnerID, text(tr), &gotgbot.SendMessageOpts{ParseMode: formatting.HTML}); err != nil {
			log.Debugf("[Federations] owner notify: %v", err)
		}
	}
	if fed.LogChatID != 0 && fedLogAllowed(b, fed) {
		if logText == nil {
			logText = text
		}
		tr := i18n.MustNewTranslator(lang.GetGroupLanguage(context.Background(), fed.LogChatID))
		if _, err := b.SendMessage(fed.LogChatID, logText(tr), &gotgbot.SendMessageOpts{ParseMode: formatting.HTML}); err != nil {
			log.Debugf("[Federations] fed log: %v", err)
		}
	}
}

// logFedChange tells the federation's destinations that actor changed who governs it or what it
// does. {actor} and {fed} are filled in; params may replace either. Values are HTML already.
func logFedChange(b *gotgbot.Bot, fed *models.Federation, actor *gotgbot.User, key string, params i18n.TranslationParams) {
	if fed == nil || actor == nil {
		return
	}
	notifyFedText(b, fed, actor, func(tr *i18n.Translator) string {
		return fedChangeText(tr, fed, actor, key, params)
	}, nil)
}

func fedChangeText(tr *i18n.Translator, fed *models.Federation, actor *gotgbot.User, key string,
	params i18n.TranslationParams) string {
	all := i18n.TranslationParams{
		"actor": formatting.MentionHtml(actor.Id, actor.FirstName),
		"fed":   html.EscapeString(fed.Name),
	}
	for name, value := range params {
		all[name] = value
	}
	text, _ := tr.GetString(key, all)
	return text
}

// logFedChat is logFedChange for a group joining or leaving. A Staff Group is never named, nor
// is a group that cannot be told apart from one.
func logFedChat(b *gotgbot.Bot, fed *models.Federation, actor *gotgbot.User, key string, chat *gotgbot.Chat) {
	if fed == nil || actor == nil {
		return
	}
	row, err := staff.GetStaffGroupFresh(chat.Id)
	named := err == nil && row == nil
	notifyFedText(b, fed, actor, func(tr *i18n.Translator) string {
		target, _ := tr.GetString("feds_log_a_group")
		if named {
			target = fmt.Sprintf("<b>%s</b> (<code>%d</code>)", html.EscapeString(chat.Title), chat.Id)
		}
		return fedChangeText(tr, fed, actor, key, i18n.TranslationParams{"target": target})
	}, nil)
}

// announceFedLogChange tells the log chat that was (before) that the federation's log moved or
// was removed: it would otherwise only fall silent. The new chat has the command's reply or its
// own post, and neither chat is named.
func announceFedLogChange(b *gotgbot.Bot, before *models.Federation, actor *gotgbot.User, newLogChatID int64) {
	if before.LogChatID == 0 || before.LogChatID == newLogChatID {
		return
	}
	key := "feds_log_logchat_set"
	if newLogChatID == 0 {
		key = "feds_log_logchat_unset"
	}
	logFedChange(b, before, actor, key, nil)
}

func (moduleStruct) fedStat(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	if chat_status.CheckDisabledCmd(b, msg, "fedstat") {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	args := ctx.Args()[1:]
	targetID := from.Id
	var reasonFed string
	if len(args) > 0 {
		if fedID, ok := parseFedID(args[len(args)-1]); ok {
			reasonFed = fedID
			args = args[:len(args)-1]
		}
	}
	if len(args) > 0 || msg.ReplyToMessage != nil {
		extracted := extraction.ExtractUser(b, ctx)
		if extracted == -1 {
			return ext.EndGroups
		}
		if extracted != 0 {
			targetID = extracted
		}
	}
	if reasonFed != "" {
		ban := federations.GetFedBanContext(tracing.UpdateContext(ctx), reasonFed, targetID)
		if ban == nil {
			text, _ := tr.GetString("feds_fedstat_none")
			replyHTML(b, msg, text)
			return ext.EndGroups
		}
		fed := federations.GetFedContext(tracing.UpdateContext(ctx), reasonFed)
		name := reasonFed
		if fed != nil {
			name = fed.Name
		}
		text, _ := tr.GetString("feds_fedstat_reason", i18n.TranslationParams{
			"name":   html.EscapeString(name),
			"id":     reasonFed,
			"reason": html.EscapeString(ban.Reason),
			"date":   ban.CreatedAt.UTC().Format(time.RFC3339),
		})
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	bans, err := federations.ListUserFedBans(targetID)
	if err != nil || len(bans) == 0 {
		text, _ := tr.GetString("feds_fedstat_none")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	header, _ := tr.GetString("feds_fedstat_header", i18n.TranslationParams{
		"user": formatting.MentionHtml(targetID, strconv.FormatInt(targetID, 10)),
	})
	var bld strings.Builder
	bld.WriteString(header)
	for _, ban := range bans {
		name := ban.FedID
		if fed := federations.GetFedContext(tracing.UpdateContext(ctx), ban.FedID); fed != nil {
			name = fed.Name
		}
		fmt.Fprintf(&bld, "\n• <b>%s</b> (<code>%s</code>)", html.EscapeString(name), ban.FedID)
	}
	replyHTML(b, msg, bld.String())
	return ext.EndGroups
}

func (moduleStruct) subFed(b *gotgbot.Bot, ctx *ext.Context) error {
	return changeSub(b, ctx, true)
}

func (moduleStruct) unsubFed(b *gotgbot.Bot, ctx *ext.Context) error {
	return changeSub(b, ctx, false)
}

func changeSub(b *gotgbot.Bot, ctx *ext.Context, subscribe bool) error {
	msg := ctx.EffectiveMessage
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	fed := ownedFedOrReply(b, ctx)
	if fed == nil {
		return ext.EndGroups
	}
	targetID, ok := parseFedID(strings.Join(ctx.Args()[1:], " "))
	if !ok {
		text, _ := tr.GetString("feds_invalid_id")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if subscribe {
		err := federations.SubscribeFed(fed.FedID, targetID)
		if err != nil {
			switch {
			case errors.Is(err, federations.ErrSubSelf):
				text, _ := tr.GetString("feds_sub_self")
				replyHTML(b, msg, text)
			case errors.Is(err, federations.ErrAlreadySub):
				text, _ := tr.GetString("feds_already_sub")
				replyHTML(b, msg, text)
			case errors.Is(err, federations.ErrSubLimit):
				text, _ := tr.GetString("feds_sub_max")
				replyHTML(b, msg, text)
			default:
				text, _ := tr.GetString("feds_not_found")
				replyHTML(b, msg, text)
			}
			return ext.EndGroups
		}
		text, _ := tr.GetString("feds_sub_ok")
		replyHTML(b, msg, text)
		logFedSub(b, ctx, fed, from, "feds_log_subscribed", targetID)
		return ext.EndGroups
	}
	if err := federations.UnsubscribeFed(fed.FedID, targetID); err != nil {
		text, _ := tr.GetString("feds_not_sub")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	text, _ := tr.GetString("feds_unsub_ok")
	replyHTML(b, msg, text)
	logFedSub(b, ctx, fed, from, "feds_log_unsubscribed", targetID)
	return ext.EndGroups
}

// logFedSub is logFedChange for a subscription to another federation.
func logFedSub(b *gotgbot.Bot, ctx *ext.Context, fed *models.Federation, actor *gotgbot.User, key, targetFedID string) {
	name := targetFedID
	if target := federations.GetFedContext(tracing.UpdateContext(ctx), targetFedID); target != nil {
		name = target.Name
	}
	logFedChange(b, fed, actor, key, i18n.TranslationParams{"target": html.EscapeString(name), "id": targetFedID})
}

func (moduleStruct) fedSubs(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	if chat_status.CheckDisabledCmd(b, msg, "fedsubs") {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	fed := ownedFedOrReply(b, ctx)
	if fed == nil {
		return ext.EndGroups
	}
	subs := federations.ListSubscribedFedIDs(fed.FedID)
	if len(subs) == 0 {
		text, _ := tr.GetString("feds_subs_none")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	header, _ := tr.GetString("feds_subs_header")
	var bld strings.Builder
	bld.WriteString(header)
	for _, id := range subs {
		name := id
		if sub := federations.GetFedContext(tracing.UpdateContext(ctx), id); sub != nil {
			name = sub.Name
		}
		fmt.Fprintf(&bld, "\n• <b>%s</b> (<code>%s</code>)", html.EscapeString(name), id)
	}
	replyHTML(b, msg, bld.String())
	return ext.EndGroups
}

// setfedlogPendingKey is the marker key of a channel post /setfedlog <fed id>; the value is the
// fed ID. It sits outside the xenobot:cache: prefix.
func setfedlogPendingKey(channelID, messageID int64) string {
	return fmt.Sprintf("xenobot:setfedlog:%d:%d", channelID, messageID)
}

// setFedLog is /setfedlog. Posted in a channel with a fed ID it records a one-hour marker and asks
// for the owner's forward (the post has no sender, so it neither checks nor reveals the
// federation). That post forwarded by the federation owner, to the bot's private chat or to a
// group, sets the federation log to the channel the post came from (setFedLogFromForward). Typed
// in a group by an administrator of that group who owns a federation, it makes that group the
// federation log.
func (moduleStruct) setFedLog(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	if chat == nil || msg == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	if chat.Type == "channel" {
		fedID, ok := parseFedID(strings.TrimSpace(strings.Join(ctx.Args()[1:], " ")))
		if !ok {
			text, _ := tr.GetString("feds_setfedlog_need_id")
			replyHTML(b, msg, text)
			return ext.EndGroups
		}
		if err := storePendingMarker(setfedlogPendingKey(chat.Id, msg.MessageId), []byte(fedID)); err != nil {
			log.Errorf("[Federations] failed to store pending setfedlog for channel %d: %v", chat.Id, err)
			text, _ := tr.GetString("common_settings_save_failed")
			replyHTML(b, msg, text)
			return ext.EndGroups
		}
		text, _ := tr.GetString("feds_setfedlog_forward_to_owner")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	if channelID, messageID, ok := channelForwardOrigin(msg); ok {
		// A forwarded channel post never falls into the group branch: the bound chat is the
		// channel the post came from, never the chat the forward was sent in.
		setFedLogFromForward(b, ctx, from, channelID, messageID)
		return ext.EndGroups
	}
	if chat_status.RequirePrivate(b, ctx, chat) {
		text, _ := tr.GetString("feds_group_only")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if !chat_status.RequireUserAdmin(b, ctx, chat, from.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return ext.EndGroups
	}
	fed := ownedFedOrReply(b, ctx)
	if fed == nil {
		return ext.EndGroups
	}
	if err := federations.SetFedLogChat(fed.FedID, chat.Id); err != nil {
		text, _ := tr.GetString("feds_create_failed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	text, _ := tr.GetString("feds_setfedlog_ok")
	replyHTML(b, msg, text)
	announceFedLogChange(b, fed, from, chat.Id)
	return ext.EndGroups
}

// setFedLogFromForward is step 2 of the channel flow. In order, each step refusing before the
// next: the marker of the forwarded post is read without consuming it (none or expired:
// feds_setfedlog_no_pending); the federation it names must be owned by the forwarder
// (feds_not_owner, the marker left for the owner); the marker is consumed once (a lost race:
// feds_setfedlog_no_pending); the federation log is set to the channel of the forward's origin.
func setFedLogFromForward(b *gotgbot.Bot, ctx *ext.Context, from *gotgbot.User, channelID, messageID int64) {
	msg := ctx.EffectiveMessage
	tr := ctxTr(ctx)
	reply := func(key string) {
		text, _ := tr.GetString(key)
		replyHTML(b, msg, text)
	}
	key := setfedlogPendingKey(channelID, messageID)
	raw, ok := peekPendingMarker(key)
	if !ok || messageID == 0 {
		reply("feds_setfedlog_no_pending")
		return
	}
	fedID, ok := parseFedID(string(raw))
	if !ok {
		reply("feds_setfedlog_no_pending")
		return
	}
	fed := federations.GetFedContext(tracing.UpdateContext(ctx), fedID)
	if fed == nil || fed.OwnerID != from.Id {
		reply("feds_not_owner")
		return
	}
	if !consumePendingMarker(key) {
		reply("feds_setfedlog_no_pending")
		return
	}
	if err := federations.SetFedLogChat(fed.FedID, channelID); err != nil {
		log.Errorf("[Federations] SetFedLogChat to channel %d: %v", channelID, err)
		reply("feds_create_failed")
		return
	}
	reply("feds_setfedlog_ok")
	// fed was read before the change: it names the log chat that was.
	announceFedLogChange(b, fed, from, channelID)
}

func (moduleStruct) unsetFedLog(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	fed := ownedFedOrReply(b, ctx)
	if fed == nil {
		return ext.EndGroups
	}
	if err := federations.SetFedLogChat(fed.FedID, 0); err != nil {
		text, _ := tr.GetString("feds_create_failed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	text, _ := tr.GetString("feds_unsetfedlog_ok")
	replyHTML(b, msg, text)
	announceFedLogChange(b, fed, from, 0)
	return ext.EndGroups
}

func allowFedExport(fedID string) bool {
	client := cache.GetRedisClient()
	if client == nil {
		return true
	}
	ok, err := client.SetNX(cache.Context, "xenobot:fed_export:"+fedID, "1", fedExportCooldown).Result()
	if err != nil {
		return true
	}
	return ok
}

func (moduleStruct) fbanList(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	fed := ownedFedOrReply(b, ctx)
	if fed == nil {
		return ext.EndGroups
	}
	if !allowFedExport(fed.FedID) {
		text, _ := tr.GetString("feds_export_wait")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	bans, err := federations.ListFedBans(fed.FedID)
	if err != nil {
		text, _ := tr.GetString("feds_create_failed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	if len(bans) == 0 {
		text, _ := tr.GetString("feds_export_empty")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	format := "csv"
	if len(ctx.Args()) > 1 {
		format = strings.ToLower(strings.TrimSpace(ctx.Args()[1]))
	}
	var (
		payload  []byte
		fileName string
	)
	switch format {
	case "json", "jsonl", "ndjson":
		payload, err = formatFedBanJSONL(bans)
		fileName = "fbanlist.json"
	case "minicsv":
		payload, err = formatFedBanCSV(bans, true)
		fileName = "fbanlist.csv"
	default:
		payload, err = formatFedBanCSV(bans, false)
		fileName = "fbanlist.csv"
	}
	if err != nil {
		text, _ := tr.GetString("feds_create_failed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	_, err = b.SendDocument(ctx.EffectiveChat.Id, gotgbot.InputFileByReader(fileName, bytes.NewReader(payload)), &gotgbot.SendDocumentOpts{
		ReplyParameters: &gotgbot.ReplyParameters{MessageId: msg.MessageId},
	})
	if err != nil {
		log.Error(err)
		text, _ := tr.GetString("feds_create_failed")
		replyHTML(b, msg, text)
	}
	return ext.EndGroups
}

// fedImportWaitMinutes is what is left of an import cooldown in whole minutes, rounded up, and
// never under one.
func fedImportWaitMinutes(wait time.Duration) int {
	minutes := int((wait + time.Minute - 1) / time.Minute)
	if minutes < 1 {
		minutes = 1
	}
	return minutes
}

// importFBans is /importfbans: the owner replies to a CSV or JSON ban list and the bans are
// written into their federation in one transaction (federations.ImportBans). A list of more
// than federations.MaxImportBans bans is refused before any write (the parser stops reading
// at that row), and a federation takes one import per ratelimit.DefaultImportCooldown.
func (moduleStruct) importFBans(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	from := requireUser(b, ctx)
	if from == nil {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	fed := ownedFedOrReply(b, ctx)
	if fed == nil {
		return ext.EndGroups
	}
	var doc *gotgbot.Document
	if msg.ReplyToMessage != nil {
		doc = msg.ReplyToMessage.Document
	}
	if doc == nil {
		text, _ := tr.GetString("feds_import_need_file")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	// One import per federation per cooldown, taken before the file is fetched so two imports
	// into one federation never run at once. An import that wrote nothing gives it back.
	limiter := ratelimit.GetBackupRateLimiter()
	allowed, wait := limiter.AcquireFedImport(fed.FedID)
	if !allowed {
		text, _ := tr.GetString("feds_import_wait", i18n.TranslationParams{"minutes": fedImportWaitMinutes(wait)})
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	imported := false
	defer func() {
		if !imported {
			limiter.ReleaseFedImport(fed.FedID)
		}
	}()
	release, fileWait, ok := takeImportFile(from.Id)
	if !ok {
		text, _ := tr.GetString("backup_import_rate_limited", i18n.TranslationParams{"time": ratelimit.FormatCooldown(fileWait)})
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	defer release()
	data, failText := downloadFedBanDocument(b, doc, tr)
	if data == nil {
		if failText == "" {
			failText, _ = tr.GetString("feds_import_failed")
		}
		replyHTML(b, msg, failText)
		return ext.EndGroups
	}
	tooMany := func() {
		text, _ := tr.GetString("feds_import_too_many", i18n.TranslationParams{"limit": federations.MaxImportBans})
		replyHTML(b, msg, text)
	}
	bans, err := parseFedBanFile(doc.FileName, data)
	if errors.Is(err, errFedBanFileTooLong) {
		tooMany()
		return ext.EndGroups
	}
	if err != nil || len(bans) == 0 {
		text, _ := tr.GetString("feds_import_failed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	for i := range bans {
		if bans[i].BannedBy == 0 {
			bans[i].BannedBy = from.Id
		}
	}
	written, err := federations.ImportBans(fed.FedID, bans)
	if errors.Is(err, federations.ErrImportTooLarge) {
		tooMany()
		return ext.EndGroups
	}
	if err != nil {
		log.Errorf("[Federations] importFBans into %s: %v", fed.FedID, err)
		text, _ := tr.GetString("feds_import_failed")
		replyHTML(b, msg, text)
		return ext.EndGroups
	}
	imported = true
	text, _ := tr.GetString("feds_import_ok", i18n.TranslationParams{"count": written})
	replyHTML(b, msg, text)
	logFedChange(b, fed, from, "feds_log_imported", i18n.TranslationParams{"count": written})
	return ext.EndGroups
}

func (moduleStruct) fedCallback(b *gotgbot.Bot, ctx *ext.Context) error {
	query, ok := callbackQueryFromContext(ctx)
	if !ok {
		return ext.EndGroups
	}
	decoded, ok := decodeCallbackData(query.Data, fedCallbackNamespace)
	if !ok {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	action := decoded.Fields["a"]
	switch action {
	case "noop":
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: trS(tr, "feds_delfed_cancel_btn")})
		return ext.EndGroups
	case "del":
		fed := federations.GetFedByOwner(query.From.Id)
		if fed == nil {
			_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: trS(tr, "feds_callback_denied"), ShowAlert: true})
			return ext.EndGroups
		}
		if want := decoded.Fields["f"]; want == "" || want != fed.FedID {
			_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: trS(tr, "feds_callback_stale")})
			return ext.EndGroups
		}
		// Told before the rows go, while the federation still has its destinations.
		logFedChange(b, fed, &query.From, "feds_log_deleted", nil)
		if err := federations.DeleteFederation(fed.FedID); err != nil {
			_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: trS(tr, "feds_delete_failed"), ShowAlert: true})
			return ext.EndGroups
		}
		text, _ := tr.GetString("feds_deleted")
		if query.Message != nil {
			_, _, _ = query.Message.EditText(b, &gotgbot.EditMessageTextOpts{Text: text, ParseMode: formatting.HTML})
		}
		_, _ = query.Answer(b, nil)
		return ext.EndGroups
	default:
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: trS(tr, "feds_callback_stale")})
		return ext.EndGroups
	}
}

// fedReadWarnGate limits the warning of an unreadable fed-ban lookup to one per chat per hour.
var fedReadWarnGate = &memberDeleteWarnGate{label: "federation ban read"}

// warnFedReadFailed says, with IDs only, that the passive check could not read the bans, so it
// did nothing: a member is never banned on a guess.
func warnFedReadFailed(chatID, userID int64) {
	if fedReadWarnGate.allow(chatID, time.Now()) {
		log.Warnf("[Federations] passive fban: the bans could not be read in chat %d for user %d, nothing done", chatID, userID)
	}
}

func (moduleStruct) enforceFedBan(b *gotgbot.Bot, ctx *ext.Context) error {
	chat := ctx.EffectiveChat
	msg := ctx.EffectiveMessage
	if chat == nil || chat_status.RequirePrivate(b, ctx, chat) || msg == nil {
		return ext.ContinueGroups
	}
	membership, err := federations.LoadChatFed(tracing.UpdateContext(ctx), chat.Id)
	if err != nil {
		var userID int64
		if ctx.EffectiveSender != nil {
			userID = ctx.EffectiveSender.Id()
		}
		warnFedReadFailed(chat.Id, userID)
		return ext.ContinueGroups
	}
	if membership == nil {
		return ext.ContinueGroups
	}

	check := func(userID int64, name, username string) {
		if !chat_status.IsValidUserId(userID) || userID == b.Id {
			return
		}
		ban, sourceFed, err := federations.FindBanInFedTree(membership.FedID, userID)
		if err != nil {
			warnFedReadFailed(chat.Id, userID)
		}
		if ban == nil {
			return
		}
		if chat_status.IsUserAdminForUpdate(b, ctx, chat.Id, userID) {
			return
		}
		if _, err := b.BanChatMember(chat.Id, userID, nil); err != nil {
			log.Debugf("[Federations] passive fban: %v", err)
			return
		}
		recordFedBan(sourceFed, chat.Id, userID)
		logPassiveFedBan(tracing.UpdateContext(ctx), b, chat, userID, name, username, sourceFed, ban)
		if membership.Quiet {
			return
		}
		tr := ctxTr(ctx)
		fedName := sourceFed
		if fed := federations.GetFedContext(tracing.UpdateContext(ctx), sourceFed); fed != nil {
			fedName = fed.Name
		}
		text, _ := tr.GetString("feds_passive_ban", i18n.TranslationParams{
			"user":   formatting.MentionHtml(userID, name),
			"name":   html.EscapeString(fedName),
			"reason": html.EscapeString(ban.Reason),
		})
		_, _ = b.SendMessage(chat.Id, text, &gotgbot.SendMessageOpts{ParseMode: formatting.HTML})
	}

	if len(msg.NewChatMembers) > 0 {
		for _, member := range msg.NewChatMembers {
			check(member.Id, member.FirstName, member.Username)
		}
		return ext.ContinueGroups
	}
	sender := ctx.EffectiveSender
	if sender == nil || sender.IsAnonymousChannel() || !sender.IsUser() {
		return ext.ContinueGroups
	}
	if ctx.EffectiveUser != nil && ctx.EffectiveUser.IsBot {
		return ext.ContinueGroups
	}
	check(sender.Id(), sender.Name(), sender.Username())
	return ext.ContinueGroups
}

// fedUnbanSeen matches a member who stops being banned, by whoever.
func fedUnbanSeen(u *gotgbot.ChatMemberUpdated) bool {
	return u.OldChatMember.GetStatus() == gotgbot.ChatMemberStatusBanned &&
		u.NewChatMember.GetStatus() != gotgbot.ChatMemberStatusBanned
}

// forgetFedBan drops the records of a member seen unbanned, so a ban the group places later is
// its own and no /unfban lifts it.
func (moduleStruct) forgetFedBan(_ *gotgbot.Bot, ctx *ext.Context) error {
	chatID := ctx.ChatMember.Chat.Id
	userID := ctx.ChatMember.NewChatMember.GetUser().Id
	if err := federations.ForgetBanChats(chatID, userID); err != nil {
		log.Warnf("[Federations] the records of user %d in chat %d were not dropped: %v", userID, chatID, err)
	}
	return ext.ContinueGroups
}

func LoadFederations(dispatcher *ext.Dispatcher) {
	SetModuleEnabled(federationsModule.moduleName, true)

	dispatcher.AddHandler(helpers.NewBotCommand("newfed", federationsModule.newFed))
	dispatcher.AddHandler(helpers.NewBotCommand("renamefed", federationsModule.renameFed))
	dispatcher.AddHandler(helpers.NewBotCommand("delfed", federationsModule.delFed))
	dispatcher.AddHandler(helpers.NewBotCommand("joinfed", federationsModule.joinFed))
	dispatcher.AddHandler(helpers.NewBotCommand("leavefed", federationsModule.leaveFed))
	dispatcher.AddHandler(helpers.NewBotCommand("quietfed", federationsModule.quietFed))
	dispatcher.AddHandler(helpers.NewBotCommand("fedinfo", federationsModule.fedInfo))
	helpers.AddCmdToDisableable("fedinfo")
	dispatcher.AddHandler(helpers.NewBotCommand("fedadmins", federationsModule.fedAdmins))
	helpers.AddCmdToDisableable("fedadmins")
	dispatcher.AddHandler(helpers.NewBotCommand("chatfed", federationsModule.chatFed))
	dispatcher.AddHandler(helpers.NewBotCommand("myfeds", federationsModule.myFeds))
	dispatcher.AddHandler(helpers.NewBotCommand("fedpromote", federationsModule.fedPromote))
	dispatcher.AddHandler(helpers.NewBotCommand("feddemote", federationsModule.fedDemote))
	dispatcher.AddHandler(helpers.NewBotCommand("feddemoteme", federationsModule.fedDemoteMe))
	dispatcher.AddHandler(helpers.NewBotCommand("fedreason", federationsModule.fedReason))
	dispatcher.AddHandler(helpers.NewBotCommand("fednotif", federationsModule.fedNotif))
	dispatcher.AddHandler(helpers.NewBotCommand("fban", federationsModule.fban))
	helpers.MultiCommand(dispatcher, []string{"unfban", "funban"}, federationsModule.unfban)
	dispatcher.AddHandler(helpers.NewBotCommand("fedstat", federationsModule.fedStat))
	helpers.AddCmdToDisableable("fedstat")
	dispatcher.AddHandler(helpers.NewBotCommand("fbanstat", federationsModule.fedStat))
	dispatcher.AddHandler(helpers.NewBotCommand("subfed", federationsModule.subFed))
	dispatcher.AddHandler(helpers.NewBotCommand("unsubfed", federationsModule.unsubFed))
	dispatcher.AddHandler(helpers.NewBotCommand("fedsubs", federationsModule.fedSubs))
	helpers.AddCmdToDisableable("fedsubs")
	// A channel post has no sender, so setfedlog is a raw command with channel posts allowed.
	dispatcher.AddHandler(helpers.NewBotCommand("setfedlog", federationsModule.setFedLog).SetAllowChannel(true))
	dispatcher.AddHandler(helpers.NewBotCommand("unsetfedlog", federationsModule.unsetFedLog))
	dispatcher.AddHandler(helpers.NewBotCommand("fbanlist", federationsModule.fbanList))
	dispatcher.AddHandler(helpers.NewBotCommand("importfbans", federationsModule.importFBans))
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix(fedCallbackNamespace+"|"), federationsModule.fedCallback))

	dispatcher.AddHandlerToGroup(
		handlers.NewMessage(message.All, federationsModule.enforceFedBan),
		federationsModule.handlerGroup,
	)
	dispatcher.AddHandlerToGroup(
		handlers.NewChatMember(fedUnbanSeen, federationsModule.forgetFedBan),
		federationsModule.handlerGroup,
	)
}

func init() {
	RegisterLegacyModule("Federations", 235, LoadFederations)
}
