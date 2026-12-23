package modules

import (
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"

	log "github.com/sirupsen/logrus"

	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/callbackquery"

	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
)

type delMsgEntry struct {
	userID    int64
	timestamp time.Time
	msgID     int64
	senderID  int64 // who sent the marked message, 0 when unknown
}

// purgeMarkKey keys a /purgefrom mark by chat and admin, so two admins cleaning up at
// once each keep their own mark and /purgeto only ever uses the caller's own.
type purgeMarkKey struct {
	chatID int64
	userID int64
}

func purgeMark(chatID, userID int64) purgeMarkKey {
	return purgeMarkKey{chatID: chatID, userID: userID}
}

var (
	purgesModule = moduleStruct{moduleName: "Purges"}
	delMsgs      = sync.Map{}
)

func checkPurgePermissions(bot *gotgbot.Bot, ctx *ext.Context) (*gotgbot.User, bool) {
	user := chat_status.RequireUser(bot, ctx)
	if user == nil {
		chat_status.NewPermissionResponder(bot).Respond(ctx, "common_cannot_identify_user", "", chat_status.WithReply())
		return nil, false
	}
	if !chat_status.RequireGroup(bot, ctx, nil) {
		chat_status.NewPermissionResponder(bot).Respond(ctx, "chat_status_group_only_error", "", chat_status.WithReply())
		return nil, false
	}
	if !chat_status.RequireBotAdmin(bot, ctx, nil) {
		chat_status.NewPermissionResponder(bot).Respond(ctx, "chat_status_bot_not_admin", "", chat_status.WithReply())
		return nil, false
	}
	if !chat_status.CanBotDelete(bot, ctx, nil) {
		chat_status.NewPermissionResponder(bot).Respond(ctx, "chat_status_bot_delete_error", "", chat_status.WithReply())
		return nil, false
	}
	if !chat_status.RequireUserAdmin(bot, ctx, nil, user.Id) {
		chat_status.NewPermissionResponder(bot).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return nil, false
	}
	if !chat_status.CanUserDelete(bot, ctx, nil, user.Id) {
		chat_status.NewPermissionResponder(bot).Respond(ctx, "chat_status_delete_cmd_error", "chat_status_delete_button_error", chat_status.WithReply())
		return nil, false
	}
	return user, true
}

// purgeNoticeOpts are the send options of a purge notice: HTML, and the forum topic the command
// came from, so a notice that replies to nothing does not land in the General topic.
func purgeNoticeOpts(msg *gotgbot.Message) *gotgbot.SendMessageOpts {
	opts := formatting.Shtml()
	opts.MessageThreadId = chatMessageThreadID(msg)
	return opts
}

// purgeRefusedInForum answers a range purge sent in a group with forum topics with a refusal, in
// the topic the command came from, and reports true. Message IDs are numbered across the whole
// group and the Bot API cannot tell which topic an ID belongs to, so a range taken in one topic
// would also delete what the other topics got in between. /del, which deletes only the replied
// message, is not refused.
func purgeRefusedInForum(bot *gotgbot.Bot, ctx *ext.Context) bool {
	msg := ctx.EffectiveMessage
	if !ctx.EffectiveChat.IsForum && !msg.IsTopicMessage {
		return false
	}
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	text, _ := tr.GetString("purges_forum_refused")
	if _, err := msg.Reply(bot, text, purgeNoticeOpts(msg)); err != nil {
		log.Error(err)
	}
	return true
}

type PurgeWorker struct {
	gone       []int64
	errors     []error
	errorCount int
	mu         sync.Mutex
}

// purgeMsgsConcurrent deletes the messages from msgId to deleteTo. gone is those that are not in the group any more or
// can never be deleted; a rate limit or an outage may leave others.
func (moduleStruct) purgeMsgsConcurrent(bot *gotgbot.Bot, chat *gotgbot.Chat, pFrom bool, msgId, deleteTo int64) (gone []int64, ok bool) {
	if !pFrom {
		_, err := bot.DeleteMessage(chat.Id, msgId, nil)
		if err != nil {
			if strings.Contains(err.Error(), "message can't be deleted") {
				tr := i18n.MustNewTranslator(lang.GetLanguage(&ext.Context{EffectiveChat: chat}))
				text, _ := tr.GetString("purges_cannot_delete_old")
				_, err = bot.SendMessage(chat.Id, text,
					&gotgbot.SendMessageOpts{
						ReplyParameters: &gotgbot.ReplyParameters{
							MessageId:                deleteTo + 1,
							AllowSendingWithoutReply: true,
						},
					},
				)
				if err != nil {
					log.Error(err)
					return nil, false
				}
			} else if !strings.Contains(err.Error(), "message to delete not found") {
				log.Error(err)
				return nil, false
			}
		}
		gone = append(gone, msgId)
	}

	loopFrom := msgId
	if !pFrom {
		loopFrom = msgId + 1
	}

	totalMessages := deleteTo - loopFrom + 1
	if totalMessages <= 0 {
		return gone, true
	}

	if totalMessages <= 10 {
		for mId := deleteTo; mId >= loopFrom; mId-- {
			if helpers.DeleteMessageWithErrorHandling(bot, chat.Id, mId) == nil {
				gone = append(gone, mId)
			}
		}
		return gone, true
	}

	const maxConcurrentMsgDeletions = 10
	worker := &PurgeWorker{
		gone:   gone,
		errors: make([]error, 0),
	}

	jobs := make(chan int64, totalMessages)
	for mId := deleteTo; mId >= loopFrom; mId-- {
		jobs <- mId
	}
	close(jobs)

	var wg sync.WaitGroup
	for i := 0; i < maxConcurrentMsgDeletions; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer error_handling.RecoverFromPanic("purgeMsgsConcurrent", "purges")
			for messageID := range jobs {
				err := helpers.DeleteMessageWithErrorHandling(bot, chat.Id, messageID)
				worker.mu.Lock()
				if err == nil {
					worker.gone = append(worker.gone, messageID)
				} else {
					worker.errorCount++
					if worker.errorCount <= 5 {
						worker.errors = append(worker.errors, err)
					}
				}
				worker.mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if len(worker.errors) > 0 {
		log.WithFields(log.Fields{
			"chat_id":       chat.Id,
			"error_count":   worker.errorCount,
			"sample_errors": worker.errors,
		}).Warn("Some messages could not be deleted during purge")
	}

	return worker.gone, true
}

func (moduleStruct) purgeMsgs(bot *gotgbot.Bot, chat *gotgbot.Chat, pFrom bool, msgId, deleteTo int64) (gone []int64, ok bool) {
	return purgesModule.purgeMsgsConcurrent(bot, chat, pFrom, msgId, deleteTo)
}

// purgeForget takes a purged range, at most 1000 messages, out of what the AI keeps and those that are gone from the
// group out of the last messages of their senders, as far as they are known (modForgetDeleted). What a purge left in
// the group stays there for the clean-up button.
func purgeForget(chatID, from, to int64, gone []int64, senderIDs ...int64) {
	var left []int64
	for id := from; id <= to; id++ {
		if !slices.Contains(gone, id) {
			left = append(left, id)
		}
	}
	modForgetDeleted(chatID, gone, senderIDs...)
	chatForgetModerated(chatID, left...)
}

func (m moduleStruct) purge(bot *gotgbot.Bot, ctx *ext.Context) error {
	if _, ok := checkPurgePermissions(bot, ctx); !ok {
		return ext.EndGroups
	}
	if purgeRefusedInForum(bot, ctx) {
		return ext.EndGroups
	}

	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	args := ctx.Args()[1:]

	if reply := extraction.ReplyTarget(msg); reply != nil {
		msgId := reply.MessageId
		deleteTo := msg.MessageId - 1
		totalMsgs := deleteTo - msgId + 1

		const maxPurgeMessages = 1000
		if totalMsgs > maxPurgeMessages {
			tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
			text, _ := tr.GetString("purges_limit_exceeded")
			_, err := msg.Reply(bot, fmt.Sprintf(text, maxPurgeMessages), formatting.Shtml())
			if err != nil {
				log.Error(err)
			}
			return ext.EndGroups
		}

		gone, purge := m.purgeMsgs(bot, chat, false, msgId, deleteTo)
		_ = helpers.DeleteMessageWithErrorHandling(bot, chat.Id, msg.MessageId)
		purgeForget(chat.Id, msgId, deleteTo, gone, messageSenderID(reply))

		if purge {
			tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
			Text := purgeDoneText(tr, totalMsgs, args)
			pMsg, err := bot.SendMessage(chat.Id, Text, purgeNoticeOpts(msg))
			if err != nil {
				log.Error(err)
			} else {
				go func(msgToDelete *gotgbot.Message) {
					defer error_handling.RecoverFromPanic("purgeNotifyDelete", "purges")
					time.Sleep(3 * time.Second)
					_, _ = msgToDelete.Delete(bot, nil)
				}(pMsg)
			}
		}
	} else {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("purges_reply_to_purge")
		_, err := msg.Reply(bot, text, nil)
		if err != nil {
			log.Error(err)
			return err
		}
	}

	return ext.EndGroups
}

func (moduleStruct) delCmd(bot *gotgbot.Bot, ctx *ext.Context) error {
	if _, ok := checkPurgePermissions(bot, ctx); !ok {
		return ext.EndGroups
	}

	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat

	reply := extraction.ReplyTarget(msg)
	if reply == nil {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("purges_reply_to_delete")
		_, err := msg.Reply(bot, text, nil)
		if err != nil {
			log.Error(err)
			return err
		}

	} else {
		msgId := reply.MessageId
		_ = helpers.DeleteMessageWithErrorHandling(bot, chat.Id, msgId)
		_, _ = msg.Delete(bot, nil)
		modForgetDeleted(chat.Id, []int64{msgId}, messageSenderID(reply))
	}

	return ext.EndGroups
}

func (moduleStruct) deleteButtonHandler(b *gotgbot.Bot, ctx *ext.Context) error {
	query, ok := callbackQueryFromContext(ctx)
	if !ok {
		return ext.EndGroups
	}
	chat := ctx.EffectiveChat
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		chat_status.NewPermissionResponder(b).Respond(ctx, "", "common_cannot_identify_user")
		return ext.EndGroups
	}

	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	msgIDRaw := ""
	decoded, ok := decodeCallbackData(query.Data, "deleteMsg")
	if !ok {
		log.Warnf("[Purges] Invalid callback data format: %s", query.Data)
		errText, _ := tr.GetString("purges_invalid_button_data")
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: errText})
		return ext.EndGroups
	}
	msgIDRaw, _ = decoded.Field("m")
	if msgIDRaw == "" {
		log.Warnf("[Purges] Invalid callback data format: %s", query.Data)
		errText, _ := tr.GetString("purges_invalid_button_data")
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: errText})
		return ext.EndGroups
	}

	msgId, err := strconv.ParseInt(msgIDRaw, 10, 64)
	if err != nil {
		log.Warnf("[Purges] Invalid message ID in callback: %s", msgIDRaw)
		errText, _ := tr.GetString("purges_invalid_message_id")
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: errText})
		return ext.EndGroups
	}

	if !chat_status.CanUserDelete(b, ctx, nil, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_delete_cmd_error", "chat_status_delete_button_error", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.CanBotDelete(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_delete_error", "", chat_status.WithReply())
		return ext.EndGroups
	}

	if err := helpers.DeleteMessageWithErrorHandling(b, chat.Id, msgId); err != nil {
		return err
	}
	modForgetDeleted(chat.Id, []int64{msgId})

	_, err = query.Answer(b, nil)
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

func (moduleStruct) purgeFrom(bot *gotgbot.Bot, ctx *ext.Context) error {
	user, ok := checkPurgePermissions(bot, ctx)
	if !ok {
		return ext.EndGroups
	}
	if purgeRefusedInForum(bot, ctx) {
		return ext.EndGroups
	}

	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat

	if reply := extraction.ReplyTarget(msg); reply != nil {
		TodelId := reply.MessageId
		mark := purgeMark(chat.Id, user.Id)
		if existing, ok := delMsgs.Load(mark); ok {
			if entry, ok := existing.(delMsgEntry); ok && entry.msgID == TodelId {
				tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
				text, _ := tr.GetString("purges_message_marked")
				_, _ = msg.Reply(bot, text, nil)
				return ext.EndGroups
			}
			if existing != nil {
				tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
				text, _ := tr.GetString("purges_message_marked")
				_, _ = msg.Reply(bot, text, nil)
				return ext.EndGroups
			}
		}
		if err := helpers.DeleteMessageWithErrorHandling(bot, chat.Id, msg.MessageId); err != nil {
			_, _ = msg.Reply(bot, err.Error(), nil)
			return ext.EndGroups
		}
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("purges_marked_for_deletion")
		pMsg, err := bot.SendMessage(chat.Id, text,
			&gotgbot.SendMessageOpts{
				ReplyParameters: &gotgbot.ReplyParameters{
					MessageId:                TodelId,
					AllowSendingWithoutReply: true,
				},
			},
		)
		if err != nil {
			log.Error(err)
			return err
		}
		delMsgs.Store(mark, delMsgEntry{userID: user.Id, timestamp: time.Now(), msgID: TodelId, senderID: messageSenderID(reply)})

		go func(chatId, toDelId int64, msgToDelete *gotgbot.Message) {
			defer error_handling.RecoverFromPanic("purgeFromCleanup", "purges")
			time.Sleep(30 * time.Second)
			if existingId, ok := delMsgs.Load(mark); ok {
				if entry, ok := existingId.(delMsgEntry); ok && entry.msgID == toDelId {
					delMsgs.Delete(mark)
				}
			}
			_, err := msgToDelete.Delete(bot, nil)
			if err != nil {
				log.WithFields(log.Fields{
					"chat_id":    chatId,
					"message_id": msgToDelete.MessageId,
				}).Debug("Failed to delete purgefrom notification message")
			}
		}(chat.Id, TodelId, pMsg)
	} else {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("purges_reply_to_purgefrom")
		_, err := msg.Reply(bot, text, nil)
		if err != nil {
			log.Error(err)
			return err
		}
	}
	return ext.EndGroups
}

func (m moduleStruct) purgeTo(bot *gotgbot.Bot, ctx *ext.Context) error {
	user, ok := checkPurgePermissions(bot, ctx)
	if !ok {
		return ext.EndGroups
	}
	if purgeRefusedInForum(bot, ctx) {
		return ext.EndGroups
	}

	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	args := ctx.Args()[1:]

	if reply := extraction.ReplyTarget(msg); reply != nil {
		mark := purgeMark(chat.Id, user.Id)
		msgIdInterface, ok := delMsgs.Load(mark)
		msgId, markedSender := int64(0), int64(0)
		if ok {
			if entry, ok := msgIdInterface.(delMsgEntry); ok {
				msgId, markedSender = entry.msgID, entry.senderID
			} else if legacy, ok := msgIdInterface.(int64); ok {
				msgId = legacy
			}
		}
		if msgId == 0 {
			tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
			text, _ := tr.GetString("purges_need_purgefrom")
			_, err := msg.Reply(bot, text, nil)
			if err != nil {
				log.Error(err)
				return err
			}
			return ext.EndGroups
		}
		deleteTo := reply.MessageId
		if msgId == deleteTo {
			tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
			text, _ := tr.GetString("purges_use_del_single")
			_, err := msg.Reply(bot, text, nil)
			if err != nil {
				log.Error(err)
				return err
			}
			return ext.EndGroups
		}
		startId, endId := msgId, deleteTo
		if deleteTo < msgId {
			startId, endId = deleteTo, msgId
		}
		totalMsgs := endId - startId + 1

		const maxPurgeMessages = 1000
		if totalMsgs > maxPurgeMessages {
			tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
			text, _ := tr.GetString("purges_limit_exceeded")
			_, err := msg.Reply(bot, fmt.Sprintf(text, maxPurgeMessages), formatting.Shtml())
			if err != nil {
				log.Error(err)
			}
			return ext.EndGroups
		}

		delMsgs.Delete(mark)

		gone, purge := m.purgeMsgs(bot, chat, true, startId, endId)
		if err := helpers.DeleteMessageWithErrorHandling(bot, chat.Id, msg.MessageId); err != nil {
			log.Error(err)
		}
		purgeForget(chat.Id, startId, endId, gone, markedSender, messageSenderID(reply))
		if purge {
			tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
			Text := purgeDoneText(tr, totalMsgs, args)
			pMsg, err := bot.SendMessage(chat.Id, Text, purgeNoticeOpts(msg))
			if err != nil {
				log.Error(err)
			} else {
				go func(msgToDelete *gotgbot.Message) {
					defer error_handling.RecoverFromPanic("purgeNotifyDelete", "purges")
					time.Sleep(3 * time.Second)
					_, _ = msgToDelete.Delete(bot, nil)
				}(pMsg)
			}
		}
	} else {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("purges_reply_to_purgeto")
		_, err := msg.Reply(bot, text, nil)
		if err != nil {
			log.Error(err)
			return err
		}
	}
	return ext.EndGroups
}

func purgeChecks(cmd string) []helpers.CheckFunc {
	return []helpers.CheckFunc{
		helpers.CheckDisabled(cmd),
		helpers.RequireGroup(),
		helpers.RequireBotAdmin(),
		helpers.CanBotDelete(),
		helpers.RequireUserAdmin(),
		helpers.CanUserDelete(),
	}
}

var (
	delDesc       = helpers.CommandDescriptor{Name: "del"}
	purgeDesc     = helpers.CommandDescriptor{Name: "purge"}
	purgeFromDesc = helpers.CommandDescriptor{Name: "purgefrom"}
	purgeToDesc   = helpers.CommandDescriptor{Name: "purgeto"}
)

func initPurgeDescs() {
	delDesc.RequiredChecks = purgeChecks("del")
	purgeDesc.RequiredChecks = purgeChecks("purge")
	purgeFromDesc.RequiredChecks = purgeChecks("purgefrom")
	purgeToDesc.RequiredChecks = purgeChecks("purgeto")
}

func LoadPurges(dispatcher *ext.Dispatcher) {
	SetModuleEnabled(purgesModule.moduleName, true)
	initPurgeDescs()

	helpers.WrapCommand(dispatcher, delDesc, pipelineHandler(purgesModule.delCmd))
	helpers.WrapCommand(dispatcher, purgeDesc, pipelineHandler(purgesModule.purge))
	helpers.WrapCommand(dispatcher, purgeFromDesc, pipelineHandler(purgesModule.purgeFrom))
	helpers.WrapCommand(dispatcher, purgeToDesc, pipelineHandler(purgesModule.purgeTo))
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix("deleteMsg"), purgesModule.deleteButtonHandler))
}

func init() {
	RegisterLegacyModule("Purges", 90, LoadPurges)
	initPurgeDescs()
	RegisterAnonymousAdminHandler("purge", anonPipelineHandler(purgeDesc, purgesModule.purge))
	RegisterAnonymousAdminHandler("del", anonPipelineHandler(delDesc, purgesModule.delCmd))
	RegisterAnonymousAdminHandler("purgefrom", anonPipelineHandler(purgeFromDesc, purgesModule.purgeFrom))
	RegisterAnonymousAdminHandler("purgeto", anonPipelineHandler(purgeToDesc, purgesModule.purgeTo))
}

// purgeDoneText is the HTML notice after a purge: the count, and the reason the admin typed, escaped.
func purgeDoneText(tr *i18n.Translator, total int64, args []string) string {
	if len(args) >= 1 {
		temp, _ := tr.GetString("purges_purged_with_reason")
		return fmt.Sprintf(temp, total, html.EscapeString(strings.Join(args, " ")))
	}
	temp, _ := tr.GetString("purges_purged_messages")
	return fmt.Sprintf(temp, total)
}
