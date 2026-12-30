package modules

import (
	"context"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// rebootDesc is /reboot: an administrator breaks a reply loop in one topic. Its authority is /judge's, a live
// getChatMember with the proof prompt for an anonymous admin, and it sits last so a disabled command or a
// private chat costs no Telegram call.
var rebootDesc = helpers.CommandDescriptor{
	Name:        "reboot",
	Disableable: true,
	RequiredChecks: []helpers.CheckFunc{
		helpers.CheckDisabled("reboot"), helpers.RequireGroup(), requireLockdownAuthority(false),
	},
}

// chatRebootLines are the answers, one picked per command through chatRebootPick (a test fixes it).
var (
	chatRebootLines = []string{
		"chat_reboot_line_1", "chat_reboot_line_2", "chat_reboot_line_3", "chat_reboot_line_4", "chat_reboot_line_5",
	}
	chatRebootPick = rand.IntN
)

// chatRebootTimeout bounds the note and the answer, which run in the handler.
const chatRebootTimeout = 10 * time.Second

// rebootCommand stores the command's message ID as the topic's cut-off, so the bot stops seeing its own
// earlier turns there (members' lines, notes, lore and summaries stay), and answers with one short line that
// is itself a turn after the cut. No provider is asked. Conversations off answers as /ask does; without Redis
// there is no transcript and no promise is made.
func (moduleStruct) rebootCommand(c *helpers.CommandContext) error {
	chat, msg := c.Chat, c.Msg
	ctx, cancel := context.WithTimeout(context.Background(), chatRebootTimeout)
	defer cancel()
	if !chatAnyProviderConfigured() {
		chatReplyText(c, "chat_off_hint")
		return ext.EndGroups
	}
	settings, err := chatSettingsLookup(ctx, chat.Id)
	if err != nil {
		log.WithField("chat_id", chat.Id).Debug("[Chat] the conversation setting could not be read, /reboot ignored")
		return ext.EndGroups
	}
	if !settings.Enabled || !chatProviderConfigured(settings.Provider) {
		chatReplyText(c, "chat_off_hint")
		return ext.EndGroups
	}
	client := chatRedisClient()
	if client == nil {
		chatReplyText(c, "chat_reboot_failed")
		return ext.EndGroups
	}
	threadID := chatMessageThreadID(msg)
	if err := chatRememberReboot(ctx, client, chat.Id, threadID, msg.MessageId); err != nil {
		log.WithField("chat_id", chat.Id).Warnf("[Chat] /reboot could not be stored: %s", chatRedisErrClass(err))
		chatReplyText(c, "chat_reboot_failed")
		return ext.EndGroups
	}
	logAdminAction(c.Bot, chat, logKnown(logActorOf(c.Ctx, c.User)), "🔄", "log_t_reboot", nil, func(_ logView, p *logPost) {
		if threadID > 0 {
			p.Lines = append(p.Lines, logLine{"log_l_topic", logCode(threadID)})
		}
	})
	// The topic's open active floor closes too: a loop it feeds would otherwise go on without anyone asking.
	chatClearActiveFloor(ctx, client, chat.Id, threadID)
	if settings.DaysEnabled {
		if err := chatTakeBackOwnWords(ctx, client, chat.Id, func(w chatOwnWord) bool {
			return w.Thread == threadID && w.MessageID <= msg.MessageId
		}); err != nil {
			// The kept lines would bring the loop back, so it does not say it forgot.
			chatReplyText(c, "chat_reboot_failed")
			return ext.EndGroups
		}
	}
	text, err := c.Tr.GetString(chatRebootLines[chatRebootPick(len(chatRebootLines))])
	if err != nil || strings.TrimSpace(text) == "" {
		return ext.EndGroups
	}
	// The "Commands" deletion rule removes the command right after this handler returns.
	job := chatJob{chatID: chat.Id, threadID: threadID, messageID: msg.MessageId, allowMissingReply: true}
	sent, err := chatSendReply(ctx, c.Bot, job, text)
	if err != nil {
		log.WithField("chat_id", chat.Id).Debugf("[Chat] the /reboot answer could not be sent: %s", chatSendErrClass(err))
		return ext.EndGroups
	}
	if err := chatRecordBotTurn(client, chat.Id, threadID, chatHistoryEntry{Text: text, MessageID: sent.MessageId, At: time.Now().Unix()}); err != nil {
		log.WithField("chat_id", chat.Id).Debugf("[Chat] the /reboot answer could not be recorded: %s", chatRedisErrClass(err))
	}
	chatRememberLine(client, chat.Id, sent, chatOwnLine{})
	return ext.EndGroups
}

// rebootAnon is the re-entry of /reboot after an anonymous admin's proof tap.
func rebootAnon(b *gotgbot.Bot, ctx *ext.Context) error {
	c, err := helpers.BuildCommandContext(b, ctx)
	if err != nil {
		return ext.EndGroups
	}
	return chatModule.rebootCommand(c)
}
