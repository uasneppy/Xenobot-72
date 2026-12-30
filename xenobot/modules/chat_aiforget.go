package modules

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

const chatAIForgetTTL = 7 * 24 * time.Hour

var (
	errAIForgetNoRedis = errors.New("redis client unavailable")

	// chatAIForgetLiveMember asks Telegram live for a non-author caller's role; fails closed.
	chatAIForgetLiveMember = lockdownLivePresser

	// chatSummaryDeleteThreadRemoved clears one topic summary row and reports whether one was deleted.
	chatSummaryDeleteThreadRemoved = topicsummary.DeleteThreadRemoved

	// chatLogDeleteMessageFor deletes one message entry by score from chatID's log ring.
	chatLogDeleteMessageFor = chatLogDeleteMessage

	// chatHistoryDeleteMessageFor deletes transcript entries matching one message ID across General and topic transcripts.
	chatHistoryDeleteMessageFor = chatHistoryDeleteMessage

	// chatHistoryDeleteUserFor deletes a member's own lines there for /forgetme.
	chatHistoryDeleteUserFor = chatHistoryDeleteUser
)

// aiforgetDesc is /aiforget: the replied message's author or a live creator/administrator may remove
// one message from everything the AI keeps (log ring, transcripts, topic summary, recall, follow-ups) and mark it
// forgotten for 7 days so in-flight writers or edits cannot put it back.
var aiforgetDesc = helpers.CommandDescriptor{
	Name:           "aiforget",
	Disableable:    true,
	RequiredChecks: []helpers.CheckFunc{helpers.CheckDisabled("aiforget"), helpers.RequireGroup()},
}

// chatMarkAIForgotten stores a 7-day tombstone for each message of the chat before deletes run.
func chatMarkAIForgotten(ctx context.Context, client *redis.Client, chatID int64, messageIDs ...int64) error {
	if client == nil {
		return errAIForgetNoRedis
	}
	if chatID == 0 {
		return nil
	}
	setCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	now := strconv.FormatInt(time.Now().Unix(), 10)
	_, err := client.Pipelined(setCtx, func(pipe redis.Pipeliner) error {
		for _, id := range messageIDs {
			if id > 0 {
				pipe.Set(setCtx, chatAIForgetKey(chatID, id), now, chatAIForgetTTL)
			}
		}
		return nil
	})
	return err
}

// chatAIForgot reports whether /aiforget removed messageID from what the AI keeps, for a writer that picked
// the message up before the command ran: a reply or chime-in in flight, the unanswered-question timer and the
// member-notes writer read it before they store or send anything made from that message. The tombstone names
// one message, so everything said after a forget is recorded as usual. A job with no message ID has nothing a
// tombstone could name; a tombstone that cannot be read counts as set, because an unknown answer never writes.
func chatAIForgot(ctx context.Context, client *redis.Client, chatID, messageID int64) bool {
	if messageID <= 0 {
		return false
	}
	forgotten, err := chatSummaryAIForgotten(ctx, client, chatID, messageID)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "message_id": messageID}).Debugf("[Chat] the /aiforget tombstone could not be read: %s", chatRedisErrClass(err))
	}
	return forgotten
}

// chatAIForgotAny reports whether one of a turn's messages was forgotten (see chatAIForgot).
func chatAIForgotAny(ctx context.Context, client *redis.Client, chatID int64, messageIDs []int64) bool {
	return slices.ContainsFunc(messageIDs, func(id int64) bool { return chatAIForgot(ctx, client, chatID, id) })
}

// chatTakenBack reports whether a member's message, sent at sentAt, was taken back since a job picked it up: with
// /aiforget, with its author's /forgetme, or by moderation. Marks that cannot be read count as set.
func chatTakenBack(ctx context.Context, client *redis.Client, chatID, userID, sentAt, messageID int64) bool {
	if client == nil {
		return true
	}
	readCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	marks := append([]string{chatModeratedKey(chatID, messageID)}, chatForgetMarks(chatID, chatHistoryEntry{UserID: userID, MessageID: messageID})...)
	taken, err := chatLineForgotten(readCtx, client, marks, sentAt)
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] the marks of a waiting message could not be read: %s", chatRedisErrClass(err))
	}
	return taken || err != nil
}

// chatLogDeleteMessage removes the messageID entry from chatID's log ring sorted set and reports whether one was deleted.
func chatLogDeleteMessage(ctx context.Context, client *redis.Client, chatID, messageID int64) (bool, error) {
	if client == nil {
		return false, errAIForgetNoRedis
	}
	if chatID == 0 || messageID <= 0 {
		return false, nil
	}
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	score := strconv.FormatInt(messageID, 10)
	removed, err := client.ZRemRangeByScore(rCtx, chatLogKey(chatID), score, score).Result()
	if err != nil {
		return false, err
	}
	return removed > 0, nil
}

// chatHistoryDeleteScript removes every line of the member ARGV[1] ("0" for nobody) and every line whose 'm', or whose
// 'j' (the earlier messages of a line written in several), holds one of the message IDs after it, across every list
// key in KEYS, preserving order and remaining PTTL on modified lists without using unpack so long lists cannot overflow
// the stack. A line stored before lines had their author's ID ('u') belongs to nobody.
var chatHistoryDeleteScript = redis.NewScript(`
local author = tonumber(ARGV[1])
local targets = {}
for i = 2, #ARGV do
	targets[tonumber(ARGV[i])] = true
end
local function gone(id)
	id = tonumber(id)
	return id ~= nil and targets[id] == true
end
local function holds(doc)
	if gone(doc['m']) or author > 0 and tonumber(doc['u']) == author then
		return true
	end
	if type(doc['j']) == 'table' then
		for _, id in ipairs(doc['j']) do
			if gone(id) then
				return true
			end
		end
	end
	return false
end
local removed = 0
for k = 1, #KEYS do
	local key = KEYS[k]
	local pttl = redis.call('PTTL', key)
	local items = redis.call('LRANGE', key, 0, -1)
	if #items > 0 then
		local kept = {}
		local dropped = 0
		for i = 1, #items do
			local ok, doc = pcall(cjson.decode, items[i])
			if ok and type(doc) == 'table' and holds(doc) then
				dropped = dropped + 1
			else
				kept[#kept + 1] = items[i]
			end
		end
		if dropped > 0 then
			removed = removed + dropped
			redis.call('DEL', key)
			if #kept > 0 then
				for i = 1, #kept do
					redis.call('RPUSH', key, kept[i])
				end
				if pttl > 0 then
					redis.call('PEXPIRE', key, pttl)
				end
			end
		end
	end
end
return removed
`)

// chatHistoryDeleteMessage is chatHistoryDeleteMessages for one message.
func chatHistoryDeleteMessage(ctx context.Context, client *redis.Client, chatID, messageID int64) (int, error) {
	return chatHistoryDeleteMessages(ctx, client, chatID, messageID)
}

// chatHistoryDeleteMessages removes every line that holds one of the messages across :h and every topic list tracked in :ht.
func chatHistoryDeleteMessages(ctx context.Context, client *redis.Client, chatID int64, messageIDs ...int64) (int, error) {
	if client == nil {
		return 0, errAIForgetNoRedis
	}
	targets := []any{"0"}
	for _, id := range messageIDs {
		if id > 0 {
			targets = append(targets, strconv.FormatInt(id, 10))
		}
	}
	if chatID == 0 || len(targets) == 1 {
		return 0, nil
	}
	return chatHistoryDelete(ctx, client, chatID, targets)
}

// chatHistoryDeleteUser removes every line of the member across the same lists; the bot's answers stay. Without a
// Redis client there is no transcript.
func chatHistoryDeleteUser(ctx context.Context, client *redis.Client, chatID, userID int64) (int, error) {
	if client == nil || userID <= 0 {
		return 0, nil
	}
	return chatHistoryDelete(ctx, client, chatID, []any{strconv.FormatInt(userID, 10)})
}

// chatHistoryDelete runs chatHistoryDeleteScript over the transcripts of General and every topic of the group.
func chatHistoryDelete(ctx context.Context, client *redis.Client, chatID int64, targets []any) (int, error) {
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	keys := []string{chatHistoryKey(chatID)}
	tids, err := client.SMembers(rCtx, chatHistoryThreadsKey(chatID)).Result()
	if err != nil {
		return 0, err
	}
	seen := map[int64]bool{0: true}
	for _, raw := range tids {
		tid, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil || tid <= 0 || seen[tid] {
			continue
		}
		seen[tid] = true
		keys = append(keys, chatHistoryThreadKey(chatID, tid))
	}
	removed, err := chatHistoryDeleteScript.Run(rCtx, client, keys, targets...).Int()
	if err != nil {
		return 0, err
	}
	return removed, nil
}

func (m moduleStruct) aiForget(c *helpers.CommandContext) error {
	chat, msg, ctx := c.Chat, c.Msg, c.Ctx
	if chat == nil || msg == nil || ctx == nil || (chat.Type != "group" && chat.Type != "supergroup") {
		return ext.EndGroups
	}
	if aiForgetRefuseSender(c) {
		return ext.EndGroups
	}
	reply := extraction.ReplyTarget(msg)
	if reply == nil || reply.MessageId <= 0 {
		chatReplyText(c, "chat_aiforget_usage")
		return ext.EndGroups
	}
	if !aiForgetAuthorized(c, reply) {
		return ext.EndGroups
	}

	var threadID int64
	if reply.IsTopicMessage {
		threadID = reply.MessageThreadId
	}
	failed, removedAny := aiForgetWipe(chat.Id, threadID, reply.MessageId)
	switch {
	case failed:
		chatReplyText(c, "chat_aiforget_failed")
	case removedAny:
		chatReplyText(c, "chat_aiforget_done")
	default:
		chatReplyText(c, "chat_aiforget_nothing")
	}
	return ext.EndGroups
}

// aiForgetRefuseSender reports true when the sender can never run the command (an anonymous admin gets the
// proof prompt, a channel identity and a bot get nothing) and the update must end.
func aiForgetRefuseSender(c *helpers.CommandContext) bool {
	chat, msg, ctx := c.Chat, c.Msg, c.Ctx
	if sender := ctx.EffectiveSender; sender != nil && sender.IsAnonymousAdmin() {
		if err := chat_status.PromptAnonAdminProof(c.Bot, chat, msg); err != nil {
			log.WithField("chat_id", chat.Id).Warnf("[Chat] anonymous admin proof prompt failed: %v", err)
		}
		return true
	}
	if sender := ctx.EffectiveSender; sender != nil && sender.Chat != nil && sender.Chat.Id != chat.Id {
		chatReplyText(c, "chat_status_user_admin_cmd_error")
		return true
	}
	return c.User == nil || c.User.IsBot
}

// aiForgetAuthorized lets the author of the replied-to message and a live creator or administrator through.
func aiForgetAuthorized(c *helpers.CommandContext, reply *gotgbot.Message) bool {
	if reply.From != nil && !reply.From.IsBot && reply.From.Id == c.User.Id {
		return true
	}
	chat := c.Chat
	member, err := chatAIForgetLiveMember(c.Bot, chat.Id, c.User.Id)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chat.Id, "user_id": c.User.Id}).Warnf("[Chat] /aiforget live admin check failed: %s", chatErrorClass(err))
		chatReplyText(c, "lockdown_check_failed")
		return false
	}
	if member.Status != gotgbot.ChatMemberStatusCreator && member.Status != gotgbot.ChatMemberStatusAdministrator {
		chatReplyText(c, "chat_status_user_admin_cmd_error")
		return false
	}
	return true
}

// aiForgetWipe writes the tombstone first, so no in-flight writer or later edit puts the message back, and then
// deletes every stored copy. It reports whether any step failed and whether anything was removed.
func aiForgetWipe(chatID, threadID, messageID int64) (failed, removedAny bool) {
	opCtx, cancel := context.WithTimeout(context.Background(), chatMemoryReadTimeout)
	defer cancel()
	fields := log.Fields{"chat_id": chatID, "message_id": messageID}
	client := chatRedisClient()

	if err := chatMarkAIForgotten(opCtx, client, chatID, messageID); err != nil {
		failed = true
		log.WithFields(fields).Warnf("[Chat] /aiforget tombstone write failed: %s", chatRedisErrClass(err))
	}
	if client != nil {
		if removed, err := chatLogDeleteMessageFor(opCtx, client, chatID, messageID); err != nil {
			failed = true
			log.WithFields(fields).Warnf("[Chat] /aiforget log delete failed: %s", chatRedisErrClass(err))
		} else if removed {
			removedAny = true
		}
		if removed, err := chatHistoryDeleteMessageFor(opCtx, client, chatID, messageID); err != nil {
			failed = true
			log.WithFields(fields).Warnf("[Chat] /aiforget transcript delete failed: %s", chatRedisErrClass(err))
		} else if removed > 0 {
			removedAny = true
		}
	}
	if removed, err := chatSummaryDeleteThreadRemoved(opCtx, chatID, threadID); err != nil {
		failed = true
		log.WithFields(log.Fields{"chat_id": chatID, "thread_id": threadID, "message_id": messageID}).Warn("[Chat] /aiforget topic summary delete failed")
	} else if removed {
		removedAny = true
	}
	if removed, err := chatRecallDeleteByMessage(opCtx, chatID, messageID); err != nil {
		failed = true
		log.WithFields(fields).Warn("[Chat] /aiforget recall chunk delete failed")
	} else if removed > 0 {
		removedAny = true
	}
	if removed, err := chatFollowupsDeleteMessage(opCtx, chatID, messageID); err != nil {
		failed = true
		log.WithFields(fields).Warn("[Chat] /aiforget follow-up delete failed")
	} else if removed > 0 {
		removedAny = true
	}
	// Last and on its own time; the tombstone above is what a day being written reads.
	if removed, err := chatDaysForgetMessages(context.Background(), chatID, messageID); err != nil {
		failed = true
		log.WithFields(fields).Warn("[Chat] /aiforget daily memory delete failed")
	} else if removed > 0 {
		removedAny = true
	}
	return failed, removedAny
}

func (m moduleStruct) aiForgetAnon(b *gotgbot.Bot, ctx *ext.Context) error {
	c, err := helpers.BuildCommandContext(b, ctx)
	if err != nil {
		return ext.EndGroups
	}
	return m.aiForget(c)
}
