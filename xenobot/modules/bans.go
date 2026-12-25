package modules

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/callbackquery"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/tracing"
)

var bansModule = moduleStruct{moduleName: "Bans"}

func kickMember(b *gotgbot.Bot, chatID, userID int64) error {
	return kickMemberContext(context.Background(), b, chatID, userID)
}

// kickMemberContext removes a member with the member-removing unbanChatMember the Bot API
// defines (only_if_banned false): a current member is removed from the group and can join again.
// It is the kick of /kick, the captcha and the member requirements, bounded by ctx.
func kickMemberContext(ctx context.Context, b *gotgbot.Bot, chatID, userID int64) error {
	_, err := b.UnbanChatMemberWithContext(ctx, chatID, userID, &gotgbot.UnbanChatMemberOpts{OnlyIfBanned: false})
	return err
}

func (m moduleStruct) dkick(b *gotgbot.Bot, ctx *ext.Context) error {
	return moderationDkick(&m).run(b, ctx)
}

func kickTargetValidation(c *moderationCtx, t *target) error {
	prefix := strings.ToLower(c.Module.moduleName)
	return validateTarget(c, t.userID, true, prefix+"_kick_user_not_in_chat", prefix+"_kick_cannot_kick_admin", prefix+"_kick_is_bot_itself")
}

// kickDefaultReply is the kick event's default reply (an eventDefaultReply): the text and the
// options /kick and /dkick sent before Phase 21, byte for byte (TestLegacyModerationRequests).
func kickDefaultReply(tr *i18n.Translator, in eventDefaultInput) (string, *gotgbot.SendMessageOpts) {
	prefix := strings.ToLower(bansModule.moduleName)
	baseStr, _ := tr.GetString(prefix + "_kick_kicked_user")
	text := fmt.Sprintf(baseStr, formatting.MentionHtml(in.Target.Id, in.Target.FirstName)) +
		moderationReasonLine(tr, prefix+"_kick_kicked_reason", in.Reason)
	return text, formatting.Shtml()
}

// kickReply is the success reply of /kick and /dkick, the kick event: the default reply built by
// kickDefaultReply, or the group's stored kick message, through replyEvent after the kick (D-03).
func kickReply(c *moderationCtx, t *target) error {
	kickuser, err := c.targetInfo(t.userID)
	if err != nil {
		log.Error(err)
		return err
	}

	member := eventTargetOf(kickuser)
	kickIn := eventDefaultInput{Target: member, Reason: t.reason, TimeVal: t.timeVal}
	text, opts := kickDefaultReply(c.Tr, kickIn)
	err = c.replyEvent(eventReply{
		Event:        eventmsg.EventKick,
		Target:       member,
		Values:       eventValues{Reason: t.reason},
		Default:      text,
		PlainDefault: func() string { return kickPlainDefaultReply(c.Tr, kickIn) },
		Opts:         opts,
	})
	if err != nil {
		log.Error(err)
		return err
	}
	return nil
}

func banTargetValidation(c *moderationCtx, t *target) error {
	prefix := strings.ToLower(c.Module.moduleName)
	return validateTarget(c, t.userID, false, "", prefix+"_ban_is_admin", prefix+"_ban_is_bot_itself")
}

func moderationDkick(m *moduleStruct) *moderationCommand {
	return &moderationCommand{
		module:        m,
		gates:         []gateFn{deleteModGates},
		extract:       extractFromReply,
		validate:      kickTargetValidation,
		reasonChecked: true,
		execute: func(c *moderationCtx, t *target) error {
			if err := kickMember(c.Bot, c.Chat.Id, t.userID); err != nil {
				return err
			}
			t.applied = true
			t.deleted = deleteReplyAfterPunish(c, "dkick")
			return nil
		},
		reply:     kickReply,
		logAction: "dkick",
		recordAs:  modrecords.ActionKick,
	}
}

func moderationTban(m *moduleStruct) *moderationCommand {
	return &moderationCommand{
		module:   m,
		gates:    []gateFn{standardModGates},
		extract:  extractFromArgs,
		validate: banTargetValidation,
		execute: func(c *moderationCtx, t *target) error {
			_time := extractTemporalTarget(c, t)
			if _time == -1 {
				return ext.EndGroups
			}
			if manualApplyReasonRequired(c, t.reason, c.manualDefaults()) {
				return errManualReasonRequired
			}
			t.reason = expandManualReason(c.Chat.Id, t.reason)
			c.noteTarget(t.userID)
			_, err := c.Chat.BanMember(c.Bot, t.userID, &gotgbot.BanChatMemberOpts{UntilDate: _time})
			t.applied = err == nil
			return err
		},
		reply: func(c *moderationCtx, t *target) error {
			banUser, err := c.targetInfo(t.userID)
			if err != nil {
				log.Error(err)
				return err
			}

			member := eventTargetOf(banUser)
			tbanIn := eventDefaultInput{Target: member, Reason: t.reason, TimeVal: t.timeVal}
			text, opts := tbanDefaultReply(c.Tr, tbanIn)
			err = c.replyEvent(eventReply{
				Event:        eventmsg.EventTimedBan,
				Target:       member,
				Values:       eventValues{Reason: t.reason, Duration: t.timeVal, Until: eventUntil(t.untilDate)},
				Default:      text,
				PlainDefault: func() string { return tbanPlainDefaultReply(c.Tr, tbanIn) },
				Opts:         withWipeRow(c, opts, t.userID),
			})
			if err != nil {
				log.Error(err)
				return err
			}
			return nil
		},
		logAction: "tban",
		recordAs:  modrecords.ActionBan,
	}
}

// tbanDefaultReply is the timed ban event's default reply (an eventDefaultReply): the text and the
// options /tban sent before Phase 21, byte for byte (TestLegacyModerationRequests).
func tbanDefaultReply(tr *i18n.Translator, in eventDefaultInput) (string, *gotgbot.SendMessageOpts) {
	prefix := strings.ToLower(bansModule.moduleName)
	temp, _ := tr.GetString(prefix + "_ban_tban")
	text := fmt.Sprintf(temp, formatting.MentionHtml(in.Target.Id, in.Target.FirstName), in.TimeVal) +
		moderationReasonLine(tr, prefix+"_ban_ban_reason", in.Reason)
	return text, formatting.Shtml()
}

// banDefaultReply is the ban event's default reply (an eventDefaultReply): the text and the Unban
// keyboard /ban and /dban sent before Phase 21, byte for byte (TestLegacyModerationRequests).
func banDefaultReply(tr *i18n.Translator, in eventDefaultInput) (string, *gotgbot.SendMessageOpts) {
	prefix := strings.ToLower(bansModule.moduleName)
	baseStr, _ := tr.GetString(prefix + "_ban_normal_ban")
	text := fmt.Sprintf(baseStr, formatting.MentionHtml(in.Target.Id, in.Target.FirstName)) +
		moderationReasonLine(tr, prefix+"_ban_ban_reason", in.Reason)
	return text, &gotgbot.SendMessageOpts{
		ParseMode: formatting.HTML,
		ReplyMarkup: gotgbot.InlineKeyboardMarkup{
			InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
				{
					{
						Text:         trS(tr, "bans_unban_button"),
						CallbackData: encodeCallbackData("unrestrict", map[string]string{"a": "unban", "u": fmt.Sprint(in.Target.Id)}),
					},
				},
			},
		},
	}
}

// banDefaultReply is held to the eventDefaultReply shape at compile time.
var _ eventDefaultReply = banDefaultReply

// banReplyWithButton is the success reply of /ban and /dban, the ban event: the default reply built
// by banDefaultReply, or the group's stored ban message, through replyEvent after the ban (D-03).
// When a default ban duration applied (t.untilDate > 0), it emits EventTimedBan with duration and until.
func banReplyWithButton(c *moderationCtx, t *target) error {
	banUser, err := c.targetInfo(t.userID)
	if err != nil {
		log.Error(err)
		return err
	}

	member := eventTargetOf(banUser)
	if t.untilDate > 0 {
		tbanIn := eventDefaultInput{Target: member, Reason: t.reason, TimeVal: t.timeVal}
		text, opts := tbanDefaultReply(c.Tr, tbanIn)
		err = c.replyEvent(eventReply{
			Event:        eventmsg.EventTimedBan,
			Target:       member,
			Values:       eventValues{Reason: t.reason, Duration: t.timeVal, Until: eventUntil(t.untilDate)},
			Default:      text,
			PlainDefault: func() string { return tbanPlainDefaultReply(c.Tr, tbanIn) },
			Opts:         withWipeRow(c, opts, t.userID),
		})
	} else {
		banIn := eventDefaultInput{Target: member, Reason: t.reason, TimeVal: t.timeVal}
		text, opts := banDefaultReply(c.Tr, banIn)
		err = c.replyEvent(eventReply{
			Event:        eventmsg.EventBan,
			Target:       member,
			Values:       eventValues{Reason: t.reason},
			Default:      text,
			PlainDefault: func() string { return banPlainDefaultReply(c.Tr, banIn) },
			Opts:         withWipeRow(c, opts, t.userID),
		})
	}
	if err != nil {
		log.Error(err)
		return err
	}
	return nil
}

func moderationBan(m *moduleStruct) *moderationCommand {
	return &moderationCommand{
		module: m,
		gates:  []gateFn{standardModGates},
		extract: func(c *moderationCtx) (target, error) {
			uid, reason := extraction.ExtractUserAndText(c.Bot, c.Ctx)
			if uid == -1 {
				return target{}, fmt.Errorf("extraction failed")
			}
			if uid == 0 {
				noUserKey := "common_no_user_specified"
				text, _ := c.Tr.GetString(noUserKey)
				_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
				if err != nil {
					log.Error(err)
					return target{}, err
				}
				return target{}, fmt.Errorf("no user")
			}
			return target{userID: uid, reason: reason, isChannel: chat_status.IsChannelId(uid), fromArgs: true}, nil
		},
		validate: func(c *moderationCtx, t *target) error {
			if t.isChannel {
				return nil
			}
			return banTargetValidation(c, t)
		},
		reasonChecked: true,
		execute: func(c *moderationCtx, t *target) error {
			if t.isChannel {
				if extraction.ReplyTarget(c.Msg) != nil {
					_, err := c.Bot.BanChatSenderChat(c.Chat.Id, t.userID, nil)
					t.applied = err == nil
					return err
				}
				return nil
			}
			return manualBanMember(c, t)
		},
		reply: func(c *moderationCtx, t *target) error {
			var text string
			var sendMsgOptns *gotgbot.SendMessageOpts

			if t.isChannel {
				if extraction.ReplyTarget(c.Msg) != nil {
					temp, _ := c.Tr.GetString("bans_anonymous_ban_user")
					text = fmt.Sprintf(temp, formatting.MentionHtml(t.userID, channelTargetName(c.Msg, t.userID)))
				} else {
					text, _ = c.Tr.GetString("bans_anonymous_ban_reply_only")
					return logReplyError(c.replyHint(text, formatting.Shtml()))
				}
				sendMsgOptns = formatting.Shtml()
			} else {
				return banReplyWithButton(c, t)
			}
			err := c.replySuccess(text, sendMsgOptns)
			if err != nil {
				log.Error(err)
				return err
			}
			return nil
		},
		logAction: "ban",
		recordAs:  modrecords.ActionBan,
	}
}

// channelTargetName is the display name of the channel /ban or /unban acts on:
// the replied post's sender chat when it is that channel, else the stored channel
// name, else the ID. The command always acts on the channel it extracted, never on
// the reply's sender.
func channelTargetName(msg *gotgbot.Message, channelID int64) string {
	if reply := extraction.ReplyTarget(msg); reply != nil {
		if sender := reply.GetSender(); sender != nil && sender.Id() == channelID {
			return sender.Name()
		}
	}
	if _, name, found := extraction.GetUserInfo(channelID); found && name != "" {
		return name
	}
	return strconv.FormatInt(channelID, 10)
}

func moderationKick(m *moduleStruct) *moderationCommand {
	return &moderationCommand{
		module:        m,
		gates:         []gateFn{standardModGates},
		extract:       extractFromArgs,
		validate:      kickTargetValidation,
		reasonChecked: true,
		execute: func(c *moderationCtx, t *target) error {
			err := kickMember(c.Bot, c.Chat.Id, t.userID)
			t.applied = err == nil
			return err
		},
		reply:     kickReply,
		logAction: "kick",
		recordAs:  modrecords.ActionKick,
	}
}

func moderationKickme(m *moduleStruct) *moderationCommand {
	return &moderationCommand{
		module: m,
		gates: []gateFn{
			func(c *moderationCtx) bool {
				if !chat_status.RequireGroup(c.Bot, c.Ctx, nil) {
					chat_status.NewPermissionResponder(c.Bot).Respond(c.Ctx, "chat_status_group_only_error", "", chat_status.WithReply())
					return false
				}
				if !chat_status.CanBotRestrict(c.Bot, c.Ctx, nil) {
					chat_status.NewPermissionResponder(c.Bot).Respond(c.Ctx, "chat_status_bot_restrict_group_error", "chat_status_bot_restrict_error")
					return false
				}
				return true
			},
		},
		extract: func(c *moderationCtx) (target, error) {
			if chat_status.IsUserAdmin(c.Bot, c.Chat.Id, c.User.Id) {
				text, _ := c.Tr.GetString(strings.ToLower(c.Module.moduleName) + "_kickme_is_admin")
				_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
				if err != nil {
					log.Error(err)
					return target{}, err
				}
				return target{}, fmt.Errorf("user is admin")
			}
			return target{userID: c.User.Id}, nil
		},
		execute: func(c *moderationCtx, t *target) error {
			err := kickMember(c.Bot, c.Chat.Id, t.userID)
			t.applied = err == nil
			return err
		},
		reply: func(c *moderationCtx, t *target) error {
			text, _ := c.Tr.GetString(strings.ToLower(c.Module.moduleName) + "_kickme_ok_out")
			_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
			if err != nil {
				log.Error(err)
				return err
			}
			return nil
		},
		logAction: "kickme",
		logUser:   true,
	}
}

func moderationSban(m *moduleStruct) *moderationCommand {
	return &moderationCommand{
		module:        m,
		gates:         []gateFn{deleteModGates},
		extract:       extractUserAndOptionalReason,
		validate:      banTargetValidation,
		reasonChecked: true,
		execute: func(c *moderationCtx, t *target) error {
			if err := manualBanMember(c, t); err != nil {
				return err
			}
			_, err := c.Msg.Delete(c.Bot, nil)
			return err
		},
		reply:     nil,
		logAction: "sban",
		recordAs:  modrecords.ActionBan,
	}
}

func moderationDban(m *moduleStruct) *moderationCommand {
	return &moderationCommand{
		module:  m,
		gates:   []gateFn{deleteModGates},
		extract: extractFromArgs,
		validate: func(c *moderationCtx, t *target) error {
			if extraction.ReplyTarget(c.Msg) == nil {
				text, _ := c.Tr.GetString(strings.ToLower(c.Module.moduleName) + "_ban_dban_no_reply")
				if text == "" {
					text, _ = c.Tr.GetString("common_no_reply_to_message")
				}
				_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
				if err != nil {
					log.Error(err)
					return err
				}
				return fmt.Errorf("no reply")
			}
			if replyTargetMismatch(c.Msg, t.userID) {
				return refuseReplyMismatch(c)
			}
			return banTargetValidation(c, t)
		},
		reasonChecked: true,
		execute: func(c *moderationCtx, t *target) error {
			if err := manualBanMember(c, t); err != nil {
				return err
			}
			t.deleted = deleteReplyAfterPunish(c, "dban")
			return nil
		},
		reply:     banReplyWithButton,
		logAction: "dban",
		recordAs:  modrecords.ActionBan,
	}
}

func moderationUnban(m *moduleStruct) *moderationCommand {
	return &moderationCommand{
		module: m,
		gates:  []gateFn{standardModGates},
		extract: func(c *moderationCtx) (target, error) {
			uid := extraction.ExtractUser(c.Bot, c.Ctx)
			if uid == -1 {
				return target{}, fmt.Errorf("extraction failed")
			}
			if uid == 0 {
				noUserKey := "common_no_user_specified"
				text, _ := c.Tr.GetString(noUserKey)
				_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
				if err != nil {
					log.Error(err)
					return target{}, err
				}
				return target{}, fmt.Errorf("no user")
			}
			return target{userID: uid, isChannel: chat_status.IsChannelId(uid), fromArgs: true}, nil
		},
		validate: func(c *moderationCtx, t *target) error {
			if t.userID == c.Bot.Id {
				text, _ := c.Tr.GetString(strings.ToLower(c.Module.moduleName) + "_unban_is_bot_itself")
				if text == "" {
					text, _ = c.Tr.GetString("common_cannot_target_self")
				}
				_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
				if err != nil {
					log.Error(err)
					return err
				}
				return errTargetIsBot
			}
			return nil
		},
		execute: func(c *moderationCtx, t *target) error {
			if t.isChannel {
				if extraction.ReplyTarget(c.Msg) != nil {
					_, err := c.Bot.UnbanChatSenderChat(c.Chat.Id, t.userID, nil)
					t.applied = err == nil
					return err
				}
				return nil
			}
			c.noteTarget(t.userID)
			// only_if_banned: without it Telegram removes a current member, so /unban
			// of a member who is not banned would kick them.
			_, err := c.Chat.UnbanMember(c.Bot, t.userID, &gotgbot.UnbanChatMemberOpts{OnlyIfBanned: true})
			t.applied = err == nil
			return err
		},
		reply: func(c *moderationCtx, t *target) error {
			var text string
			if t.isChannel {
				if extraction.ReplyTarget(c.Msg) != nil {
					temp, _ := c.Tr.GetString("bans_anonymous_unban_user")
					text = fmt.Sprintf(temp, formatting.MentionHtml(t.userID, channelTargetName(c.Msg, t.userID)))
				} else {
					text, _ = c.Tr.GetString("bans_anonymous_unban_reply_only")
					return logReplyError(c.replyHint(text, formatting.Shtml()))
				}
			} else {
				banUser, err := c.targetInfo(t.userID)
				if err != nil {
					log.Error(err)
					return err
				}
				member := eventTargetOf(banUser)
				unbanIn := eventDefaultInput{Target: member}
				text, opts := unbanDefaultReply(c.Tr, unbanIn)
				err = c.replyEvent(eventReply{
					Event:        eventmsg.EventUnban,
					Target:       member,
					Default:      text,
					PlainDefault: func() string { return unbanPlainDefaultReply(c.Tr, unbanIn) },
					Opts:         opts,
				})
				if err != nil {
					log.Error(err)
					return err
				}
				return nil
			}
			err := c.replySuccess(text, formatting.Shtml())
			if err != nil {
				log.Error(err)
				return err
			}
			return nil
		},
		logAction: "unban",
		recordAs:  modrecords.ActionUnban,
	}
}

// unbanDefaultReply is the unban event's default reply (an eventDefaultReply): the text and the
// options /unban of a member sent before Phase 21, byte for byte (TestLegacyModerationRequests).
// The channel /unban keeps its own reply.
func unbanDefaultReply(tr *i18n.Translator, in eventDefaultInput) (string, *gotgbot.SendMessageOpts) {
	temp, _ := tr.GetString(strings.ToLower(bansModule.moduleName) + "_unban_unbanned_user")
	return fmt.Sprintf(temp, formatting.MentionHtml(in.Target.Id, in.Target.FirstName)), formatting.Shtml()
}

func (m moduleStruct) kick(b *gotgbot.Bot, ctx *ext.Context) error {
	return moderationKick(&m).run(b, ctx)
}

func (m moduleStruct) kickme(b *gotgbot.Bot, ctx *ext.Context) error {
	return moderationKickme(&m).run(b, ctx)
}

func (m moduleStruct) tBan(b *gotgbot.Bot, ctx *ext.Context) error {
	return moderationTban(&m).run(b, ctx)
}

func (m moduleStruct) ban(b *gotgbot.Bot, ctx *ext.Context) error {
	return moderationBan(&m).run(b, ctx)
}

func (m moduleStruct) sBan(b *gotgbot.Bot, ctx *ext.Context) error {
	return moderationSban(&m).run(b, ctx)
}

func (m moduleStruct) dBan(b *gotgbot.Bot, ctx *ext.Context) error {
	return moderationDban(&m).run(b, ctx)
}

func (m moduleStruct) unban(b *gotgbot.Bot, ctx *ext.Context) error {
	return moderationUnban(&m).run(b, ctx)
}

func (moduleStruct) restrict(b *gotgbot.Bot, ctx *ext.Context) error {
	chat := ctx.EffectiveChat
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	msg := ctx.EffectiveMessage

	if !chat_status.RequireGroup(b, ctx, chat) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_group_only_error", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.CanUserRestrict(b, ctx, chat, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_restrict_cmd_error", "chat_status_restrict_button_error")
		return ext.EndGroups
	}
	if !chat_status.CanBotRestrict(b, ctx, chat) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_restrict_group_error", "chat_status_bot_restrict_error")
		return ext.EndGroups
	}

	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	userId := extraction.ExtractUser(b, ctx)
	switch userId {
	case -1:
		return ext.EndGroups
	case 0:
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
		text, _ := tr.GetString("common_user_not_in_chat")
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}

	if chat_status.IsUserBanProtected(b, ctx, nil, userId) {
		text, _ := tr.GetString("bans_restrict_admin_error")
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}

	if userId == b.Id {
		text, _ := tr.GetString("bans_restrict_self_error")
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}

	text, _ := tr.GetString("bans_restrict_question")
	_, err := msg.Reply(b, text,
		&gotgbot.SendMessageOpts{
			ReplyMarkup: gotgbot.InlineKeyboardMarkup{
				InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
					{
						{
							Text:         trS(tr, "button_ban"),
							CallbackData: encodeCallbackData("restrict", map[string]string{"a": "ban", "u": fmt.Sprint(userId)}),
						},
						{
							Text:         trS(tr, "button_kick"),
							CallbackData: encodeCallbackData("restrict", map[string]string{"a": "kick", "u": fmt.Sprint(userId)}),
						},
					},
					{{
						Text:         trS(tr, "button_mute"),
						CallbackData: encodeCallbackData("restrict", map[string]string{"a": "mute", "u": fmt.Sprint(userId)}),
					}},
				},
			},
		},
	)
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

func (moduleStruct) restrictButtonHandler(b *gotgbot.Bot, ctx *ext.Context) error {
	query, ok := callbackQueryFromContext(ctx)
	if !ok {
		return ext.EndGroups
	}
	if query.Message == nil {
		return answerInvalidCallback(b, ctx, query)
	}
	chat := ctx.EffectiveChat
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	if !chat_status.CanUserRestrict(b, ctx, chat, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_restrict_cmd_error", "chat_status_restrict_button_error")
		return ext.EndGroups
	}

	action := ""
	userIDRaw := ""
	if decoded, ok := decodeCallbackData(query.Data, "restrict"); ok {
		action, _ = decoded.Field("a")
		userIDRaw, _ = decoded.Field("u")
	}
	if action == "" || userIDRaw == "" {
		log.WithField("callbackData", query.Data).Error("Malformed restrict callback data")
		errText, _ := tr.GetString("bans_invalid_callback_data")
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{
			Text:      errText,
			ShowAlert: true,
		})
		return ext.EndGroups
	}
	switch action {
	case "kick", "mute", "ban":
	default:
		log.WithField("callbackData", query.Data).Error("Unknown restrict callback action")
		errText, _ := tr.GetString("bans_invalid_callback_data")
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: errText, ShowAlert: true})
		return ext.EndGroups
	}
	userId, err := strconv.ParseInt(userIDRaw, 10, 64)
	if err != nil {
		log.WithFields(log.Fields{
			"callbackData": query.Data,
			"error":        err,
		}).Error("Failed to parse userId from restrict callback")
		errText, _ := tr.GetString("bans_invalid_user_id")
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{
			Text:      errText,
			ShowAlert: true,
		})
		return ext.EndGroups
	}

	// The target comes from callback data, which Telegram does not authenticate, and a card can
	// outlive a promotion: refuse whom /kick, /mute and /ban refuse.
	if userId == b.Id || chat_status.IsUserBanProtected(b, ctx, chat, userId) {
		text, _ := tr.GetString("common_cannot_target_admin")
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: text, ShowAlert: true})
		return ext.EndGroups
	}

	if action == "kick" || action == "mute" {
		if state := readLiveTarget(b, chat.Id, userId); state != liveTargetInChat {
			answerLiveTargetRefusal(b, query, tr, state)
			return ext.EndGroups
		}
	}

	var helpText string
	entry := modEntry{Chat: chat, TargetID: userId, Source: modrecords.SourceCommand}

	actionUser, err := b.GetChat(userId, nil)
	if err != nil {
		log.Error(err)
		return err
	}

	switch action {
	case "kick":
		if err := kickMember(b, chat.Id, userId); err != nil {
			log.Error(err)
			return err
		}
		entry.Action = modrecords.ActionKick
		temp, _ := tr.GetString("bans_restrict_kicked")
		helpText = fmt.Sprintf(temp,
			formatting.MentionHtml(user.Id, user.FirstName),
			formatting.MentionHtml(userId, actionUser.FirstName),
		)
	case "mute":
		_, err := chat.RestrictMember(b, userId,
			MutedPermissions,
			nil,
		)
		if err != nil {
			log.Error(err)
			return err
		}
		entry.Action = modrecords.ActionMute
		temp, _ := tr.GetString("bans_restrict_muted")
		helpText = fmt.Sprintf(temp,
			formatting.MentionHtml(user.Id, user.FirstName),
			formatting.MentionHtml(int64(userId), actionUser.FirstName),
		)
	case "ban":
		targetWasMember(tracing.UpdateContext(ctx), b, chat, userId) // keeps them known as one after the ban
		_, err := chat.BanMember(b, int64(userId), &gotgbot.BanChatMemberOpts{})
		if err != nil {
			log.Error(err)
			return err
		}
		entry.Action = modrecords.ActionBan
		temp, _ := tr.GetString("bans_restrict_banned")
		helpText = fmt.Sprintf(temp,
			formatting.MentionHtml(user.Id, user.FirstName),
			formatting.MentionHtml(int64(userId), actionUser.FirstName),
		)
	}

	// Deferred: the record follows the edit and the answer, and is made even when they fail.
	entry.TargetName = actionUser.FirstName
	defer func() {
		recordModeration(b, byAdmin(ctx, user, entry))
	}()

	_, _, err = query.Message.EditText(b, &gotgbot.EditMessageTextOpts{Text: helpText, ParseMode: formatting.HTML})
	if err != nil {
		log.Error(err)
		return err
	}
	_, err = query.Answer(b, nil)
	if err != nil {
		log.Error(err)
		return err
	}
	return ext.EndGroups
}

func (moduleStruct) unrestrict(b *gotgbot.Bot, ctx *ext.Context) error {
	chat := ctx.EffectiveChat
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	msg := ctx.EffectiveMessage
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	if !chat_status.RequireGroup(b, ctx, chat) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_group_only_error", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.CanUserRestrict(b, ctx, chat, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_restrict_cmd_error", "chat_status_restrict_button_error")
		return ext.EndGroups
	}
	if !chat_status.CanBotRestrict(b, ctx, chat) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_restrict_group_error", "chat_status_bot_restrict_error")
		return ext.EndGroups
	}

	userId := extraction.ExtractUser(b, ctx)
	switch userId {
	case -1:
		return ext.EndGroups
	case 0:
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

	if chat_status.IsUserBanProtected(b, ctx, nil, userId) {
		text, _ := tr.GetString("bans_unrestrict_admin_error")
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}

	if userId == b.Id {
		text, _ := tr.GetString("bans_unrestrict_self_error")
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}

	text, _ := tr.GetString("bans_unrestrict_question")
	unbanText, _ := tr.GetString("button_unban")
	unmuteText, _ := tr.GetString("button_unmute")
	_, err := msg.Reply(b, text,
		&gotgbot.SendMessageOpts{
			ReplyMarkup: gotgbot.InlineKeyboardMarkup{
				InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
					{
						{
							Text:         unbanText,
							CallbackData: encodeCallbackData("unrestrict", map[string]string{"a": "unban", "u": fmt.Sprint(userId)}),
						},
						{
							Text:         unmuteText,
							CallbackData: encodeCallbackData("unrestrict", map[string]string{"a": "unmute", "u": fmt.Sprint(userId)}),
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

	return ext.EndGroups
}

func (moduleStruct) unrestrictButtonHandler(b *gotgbot.Bot, ctx *ext.Context) error {
	query, ok := callbackQueryFromContext(ctx)
	if !ok {
		return ext.EndGroups
	}
	chat := ctx.EffectiveChat
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	msg := query.Message
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	if msg == nil {
		return answerInvalidCallback(b, ctx, query)
	}

	if !chat_status.CanUserRestrict(b, ctx, chat, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_restrict_cmd_error", "chat_status_restrict_button_error")
		return ext.EndGroups
	}

	action := ""
	userIDRaw := ""
	if decoded, ok := decodeCallbackData(query.Data, "unrestrict"); ok {
		action, _ = decoded.Field("a")
		userIDRaw, _ = decoded.Field("u")
	}
	if action == "" || userIDRaw == "" {
		log.WithField("callbackData", query.Data).Error("Malformed unrestrict callback data")
		errText, _ := tr.GetString("bans_invalid_callback_data")
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{
			Text:      errText,
			ShowAlert: true,
		})
		return ext.EndGroups
	}
	switch action {
	case "unmute", "unban":
	default:
		log.WithField("callbackData", query.Data).Error("Unknown unrestrict callback action")
		errText, _ := tr.GetString("bans_invalid_callback_data")
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: errText, ShowAlert: true})
		return ext.EndGroups
	}
	userId, err := strconv.ParseInt(userIDRaw, 10, 64)
	if err != nil {
		log.WithFields(log.Fields{
			"callbackData": query.Data,
			"error":        err,
		}).Error("Failed to parse userId from unrestrict callback")
		errText, _ := tr.GetString("bans_invalid_user_id")
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{
			Text:      errText,
			ShowAlert: true,
		})
		return ext.EndGroups
	}

	var helpText string
	entry := modEntry{Chat: chat, TargetID: userId, Source: modrecords.SourceCommand}

	switch action {
	case "unmute":
		if state := readLiveTarget(b, chat.Id, userId); state != liveTargetInChat {
			answerLiveTargetRefusal(b, query, tr, state)
			return ext.EndGroups
		}

		c, err := b.GetChat(chat.Id, nil)
		if err != nil {
			log.Error(err)
			return err
		}
		unmutePermissions, err := resolveUnmutePermissions(c)
		if err != nil {
			log.Error(err)
			return err
		}

		_, err = chat.RestrictMember(b, userId,
			unmutePermissions,
			nil,
		)
		if err != nil {
			log.Error(err)
			return err
		}

		entry.Action = modrecords.ActionUnmute
		temp, _ := tr.GetString("bans_unrestrict_unmuted")
		helpText = fmt.Sprintf(temp, formatting.MentionHtml(user.Id, user.FirstName))
	case "unban":
		if chat_status.IsChannelId(userId) {
			// Anonymous channel bans use BanChatSenderChat; unban must use the
			// matching sender-chat endpoint, not UnbanChatMember (which rejects
			// channel IDs and leaves the channel permanently banned).
			_, err := chat.UnbanSenderChat(b, userId, nil)
			if err != nil {
				log.Error(err)
				return err
			}
		} else {
			_, err := chat.Unban(b,
				userId,
				&gotgbot.UnbanChatMemberOpts{
					OnlyIfBanned: true,
				},
			)
			if err != nil {
				log.Error(err)
				return err
			}
		}

		entry.Action, entry.TargetIsChat = modrecords.ActionUnban, chat_status.IsChannelId(userId)
		temp, _ := tr.GetString("bans_unrestrict_unbanned")
		helpText = fmt.Sprintf(temp, formatting.MentionHtml(user.Id, user.FirstName))
	}

	// Deferred: the record follows the edit and the answer, and is made even when they fail.
	defer func() {
		recordModeration(b, byAdmin(ctx, user, entry))
	}()

	pmCopyMarkGroupActionResolved(chat.Id, msg.GetMessageId())
	editErr := editUnrestrictMessage(b, msg, ctx.EffectiveMessage, helpText)
	if editErr != nil {
		log.Error(editErr)
	}

	// The press is answered whether or not the edit landed: the action already took effect.
	_, err = query.Answer(b, nil)
	if err != nil {
		log.Error(err)
		return err
	}
	if editErr != nil {
		return editErr
	}

	return ext.EndGroups
}

// editUnrestrictMessage updates the ban/mute card after its Unban/Unmute button is pressed.
// Text messages are edited with EditText, captionless media (stickers and video notes) clear
// their inline keyboard with EditReplyMarkup, and caption-capable media (photo, video,
// animation, document, audio, voice) are edited with EditCaption.
func editUnrestrictMessage(b *gotgbot.Bot, msg gotgbot.MaybeInaccessibleMessage, effective *gotgbot.Message, helpText string) error {
	if effective == nil || effective.Text != "" {
		// The card's own text goes back in as HTML, so it is rebuilt from its entities
		// (OriginalHTML escapes the text and keeps the mentions), never inserted raw.
		updatedText := ""
		if effective != nil {
			updatedText = effective.OriginalHTML()
		}
		if updatedText != "" {
			updatedText = "<s>" + updatedText + "</s>\n\n"
		}
		_, _, err := msg.EditText(b, &gotgbot.EditMessageTextOpts{
			Text:      updatedText + helpText,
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
	updatedCaption := effective.OriginalCaptionHTML()
	if updatedCaption != "" {
		updatedCaption = "<s>" + updatedCaption + "</s>\n\n"
	}
	_, _, err := msg.EditCaption(b, &gotgbot.EditMessageCaptionOpts{
		Caption:   updatedCaption + helpText,
		ParseMode: formatting.HTML,
	})
	return err
}

func moderationSkick(m *moduleStruct) *moderationCommand {
	return &moderationCommand{
		module:        m,
		gates:         []gateFn{deleteModGates},
		extract:       extractUserAndOptionalReason,
		validate:      kickTargetValidation,
		reasonChecked: true,
		execute: func(c *moderationCtx, t *target) error {
			if err := kickMember(c.Bot, c.Chat.Id, t.userID); err != nil {
				return err
			}
			t.applied = true
			_, err := c.Msg.Delete(c.Bot, nil)
			return err
		},
		reply:     nil,
		logAction: "skick",
		recordAs:  modrecords.ActionKick,
	}
}

func (m moduleStruct) sKick(b *gotgbot.Bot, ctx *ext.Context) error {
	return moderationSkick(&m).run(b, ctx)
}

func moderationBanme(m *moduleStruct) *moderationCommand {
	return &moderationCommand{
		module: m,
		gates: []gateFn{
			func(c *moderationCtx) bool {
				if !chat_status.RequireGroup(c.Bot, c.Ctx, nil) {
					chat_status.NewPermissionResponder(c.Bot).Respond(c.Ctx, "chat_status_group_only_error", "", chat_status.WithReply())
					return false
				}
				if !chat_status.CanBotRestrict(c.Bot, c.Ctx, nil) {
					chat_status.NewPermissionResponder(c.Bot).Respond(c.Ctx, "chat_status_bot_restrict_group_error", "chat_status_bot_restrict_error")
					return false
				}
				return true
			},
		},
		extract: func(c *moderationCtx) (target, error) {
			if chat_status.IsUserAdmin(c.Bot, c.Chat.Id, c.User.Id) {
				text, _ := c.Tr.GetString("bans_banme_is_admin")
				_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
				if err != nil {
					log.Error(err)
					return target{}, err
				}
				return target{}, fmt.Errorf("user is admin")
			}
			return target{userID: c.User.Id}, nil
		},
		execute: func(c *moderationCtx, t *target) error {
			_, err := c.Chat.BanMember(c.Bot, t.userID, nil)
			t.applied = err == nil
			return err
		},
		reply: func(c *moderationCtx, t *target) error {
			text, _ := c.Tr.GetString("bans_banme_ok")
			_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
			if err != nil {
				log.Error(err)
				return err
			}
			return nil
		},
		logAction: "banme",
		logUser:   true,
	}
}

func (m moduleStruct) banme(b *gotgbot.Bot, ctx *ext.Context) error {
	return moderationBanme(&m).run(b, ctx)
}

func (m moduleStruct) unbanAllHandler(b *gotgbot.Bot, ctx *ext.Context) error {
	chat := ctx.EffectiveChat
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	msg := ctx.EffectiveMessage
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	if !chat_status.RequireGroup(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_group_only_error", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.RequireUserOwner(b, ctx, chat, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_owner_cmd_error", "chat_status_owner_button_error", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.CanBotRestrict(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_restrict_group_error", "chat_status_bot_restrict_error")
		return ext.EndGroups
	}
	text, _ := tr.GetString("bans_unbanall_ask")
	yesText, _ := tr.GetString("button_yes")
	noText, _ := tr.GetString("button_no")
	_, err := msg.Reply(b, text, &gotgbot.SendMessageOpts{
		ReplyMarkup: gotgbot.InlineKeyboardMarkup{
			InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
				{
					{Text: yesText, CallbackData: encodeCallbackData("unbanall", map[string]string{"a": "yes"})},
					{Text: noText, CallbackData: encodeCallbackData("unbanall", map[string]string{"a": "no"})},
				},
			},
		},
	})
	if err != nil {
		log.Error(err)
		return err
	}
	return ext.EndGroups
}

func (m moduleStruct) unbanAllCallback(b *gotgbot.Bot, ctx *ext.Context) error {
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
	action := ""
	if decoded, ok := decodeCallbackData(query.Data, "unbanall"); ok {
		action, _ = decoded.Field("a")
	}
	if action == "" {
		return answerInvalidCallback(b, ctx, query)
	}
	if (action == "yes" || action == "no") && query.Message == nil {
		text, _ := tr.GetString("common_callback_message_unavailable")
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return ext.EndGroups
	}
	defer error_handling.RecoverFromPanic("unbanall", "bans")
	var helpText string
	switch action {
	case "yes":
		chatID, card, chat := query.Message.GetChat().Id, query.Message, ctx.EffectiveChat
		by := pressActorOf(b, chat, user)
		// The card says that the run started, without buttons, before the run can finish and edit it.
		shown := make(chan struct{})
		if !startGroupWalk(chatID, groupRunUnbanAll, func(ctx context.Context) {
			<-shown
			unbanned := 0
			complete := walkGroupMembers(ctx, b, chatID, groupRunUnbanAll, func(userID int64) error {
				err := groupRunCall(ctx, chatID, func(callCtx context.Context) error {
					_, err := b.UnbanChatMemberWithContext(callCtx, chatID, userID, &gotgbot.UnbanChatMemberOpts{OnlyIfBanned: true})
					return err
				})
				if err != nil {
					log.Debugf("[Bans] unbanall user %d: %v", userID, err)
					return err
				}
				unbanned++
				return nil
			})
			if unbanned > 0 {
				logAdminAction(b, chat, by, "🕊", "UNBAN", nil, logCounted(unbanned, "unbanall"))
			}
			done := groupWalkText(tr, settingsText(tr, "bans_unbanall_done", i18n.TranslationParams{"count": unbanned}), complete)
			if _, _, err := card.EditText(b, &gotgbot.EditMessageTextOpts{Text: done, ParseMode: formatting.HTML}); err != nil {
				log.Warnf("[Bans] the result of /unbanall in chat %d was not posted: %v", chatID, err)
			}
		}) {
			_, err := query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: settingsText(tr, "common_group_run_busy"), ShowAlert: true})
			if err != nil {
				log.Error(err)
				return err
			}
			return ext.EndGroups
		}
		defer close(shown)
		helpText = settingsText(tr, "bans_unbanall_running")
	case "no":
		helpText, _ = tr.GetString("bans_unbanall_cancel")
	default:
		helpText, _ = tr.GetString("bans_unbanall_cancel")
	}
	if query.Message != nil {
		_, _, err := query.Message.EditText(b, &gotgbot.EditMessageTextOpts{Text: helpText, ParseMode: formatting.HTML})
		if err != nil {
			log.Error(err)
			return err
		}
	}
	_, err := query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: helpText})
	if err != nil {
		log.Error(err)
		return err
	}
	return ext.EndGroups
}

func restrictChecks(cmd string) []helpers.CheckFunc {
	return []helpers.CheckFunc{
		helpers.CheckDisabled(cmd),
		helpers.RequireGroup(),
		helpers.RequireUserAdmin(),
		helpers.RequireBotAdmin(),
		helpers.CanUserRestrict(),
		helpers.CanBotRestrict(),
	}
}

func deleteRestrictChecks(cmd string) []helpers.CheckFunc {
	return append(restrictChecks(cmd), helpers.CanBotDelete(), helpers.CanUserDelete())
}

var (
	banDesc        = helpers.CommandDescriptor{Name: "ban", RequiredChecks: []helpers.CheckFunc(nil)}
	sbanDesc       = helpers.CommandDescriptor{Name: "sban"}
	tbanDesc       = helpers.CommandDescriptor{Name: "tban"}
	dbanDesc       = helpers.CommandDescriptor{Name: "dban"}
	unbanDesc      = helpers.CommandDescriptor{Name: "unban"}
	banmeDesc      = helpers.CommandDescriptor{Name: "banme", Disableable: true}
	unbanAllDesc   = helpers.CommandDescriptor{Name: "unbanall"}
	kickDesc       = helpers.CommandDescriptor{Name: "kick"}
	dkickDesc      = helpers.CommandDescriptor{Name: "dkick"}
	skickDesc      = helpers.CommandDescriptor{Name: "skick"}
	kickmeDesc     = helpers.CommandDescriptor{Name: "kickme", Disableable: true}
	restrictDesc   = helpers.CommandDescriptor{Name: "restrict"}
	unrestrictDesc = helpers.CommandDescriptor{Name: "unrestrict"}
)

func initBanDescs() {
	banDesc.RequiredChecks = restrictChecks("ban")
	sbanDesc.RequiredChecks = deleteRestrictChecks("sban")
	tbanDesc.RequiredChecks = restrictChecks("tban")
	dbanDesc.RequiredChecks = deleteRestrictChecks("dban")
	unbanDesc.RequiredChecks = restrictChecks("unban")
	banmeDesc.RequiredChecks = []helpers.CheckFunc{helpers.CheckDisabled("banme"), helpers.RequireGroup(), helpers.CanBotRestrict()}
	unbanAllDesc.RequiredChecks = []helpers.CheckFunc{helpers.CheckDisabled("unbanall"), helpers.RequireGroup(), helpers.RequireUserOwner(), helpers.CanBotRestrict()}
	kickDesc.RequiredChecks = restrictChecks("kick")
	dkickDesc.RequiredChecks = deleteRestrictChecks("dkick")
	skickDesc.RequiredChecks = deleteRestrictChecks("skick")
	kickmeDesc.RequiredChecks = []helpers.CheckFunc{helpers.CheckDisabled("kickme"), helpers.RequireGroup(), helpers.CanBotRestrict()}
	restrictDesc.RequiredChecks = []helpers.CheckFunc{helpers.CheckDisabled("restrict"), helpers.RequireGroup(), helpers.CanUserRestrict(), helpers.CanBotRestrict()}
	unrestrictDesc.RequiredChecks = []helpers.CheckFunc{helpers.CheckDisabled("unrestrict"), helpers.RequireGroup(), helpers.CanUserRestrict(), helpers.CanBotRestrict()}
}

func LoadBans(dispatcher *ext.Dispatcher) {
	SetModuleEnabled(bansModule.moduleName, true)
	initBanDescs()

	helpers.WrapCommand(dispatcher, banDesc, pipelineHandler(bansModule.ban))
	helpers.WrapCommand(dispatcher, sbanDesc, pipelineHandler(bansModule.sBan))
	helpers.WrapCommand(dispatcher, tbanDesc, pipelineHandler(bansModule.tBan))
	helpers.WrapCommand(dispatcher, dbanDesc, pipelineHandler(bansModule.dBan))
	helpers.WrapCommand(dispatcher, unbanDesc, pipelineHandler(bansModule.unban))
	helpers.WrapCommand(dispatcher, banmeDesc, pipelineHandler(bansModule.banme))
	helpers.WrapCommand(dispatcher, unbanAllDesc, pipelineHandler(bansModule.unbanAllHandler))

	helpers.WrapCommand(dispatcher, kickDesc, pipelineHandler(bansModule.kick))
	helpers.WrapCommand(dispatcher, dkickDesc, pipelineHandler(bansModule.dkick))
	helpers.WrapCommand(dispatcher, skickDesc, pipelineHandler(bansModule.sKick))
	helpers.WrapCommand(dispatcher, kickmeDesc, pipelineHandler(bansModule.kickme))

	helpers.WrapCommand(dispatcher, restrictDesc, pipelineHandler(bansModule.restrict))
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix("restrict"), bansModule.restrictButtonHandler))
	helpers.WrapCommand(dispatcher, unrestrictDesc, pipelineHandler(bansModule.unrestrict))
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix("unrestrict"), bansModule.unrestrictButtonHandler))
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix("unbanall|"), bansModule.unbanAllCallback))
	// The button is under log channel posts too.
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix(wipeCallbackNamespace+"|"), bansModule.wipeCallback).SetAllowChannel(true))
}

func init() {
	RegisterLegacyModule("Bans", 70, LoadBans)
	initBanDescs()
	RegisterAnonymousAdminHandler("ban", anonPipelineHandler(banDesc, bansModule.ban))
	RegisterAnonymousAdminHandler("dban", anonPipelineHandler(dbanDesc, bansModule.dBan))
	RegisterAnonymousAdminHandler("sban", anonPipelineHandler(sbanDesc, bansModule.sBan))
	RegisterAnonymousAdminHandler("tban", anonPipelineHandler(tbanDesc, bansModule.tBan))
	RegisterAnonymousAdminHandler("unban", anonPipelineHandler(unbanDesc, bansModule.unban))
	RegisterAnonymousAdminHandler("kick", anonPipelineHandler(kickDesc, bansModule.kick))
	RegisterAnonymousAdminHandler("dkick", anonPipelineHandler(dkickDesc, bansModule.dkick))
	RegisterAnonymousAdminHandler("skick", anonPipelineHandler(skickDesc, bansModule.sKick))
	RegisterAnonymousAdminHandler("restrict", anonPipelineHandler(restrictDesc, bansModule.restrict))
	RegisterAnonymousAdminHandler("unrestrict", anonPipelineHandler(unrestrictDesc, bansModule.unrestrict))
}

// logReplyError logs a reply's error as the reply funcs always have and returns it unchanged.
func logReplyError(err error) error {
	if err != nil {
		log.Error(err)
	}
	return err
}
