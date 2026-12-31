package modules

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// The send side of a conversation: the fleet-wide pacer of the feature's own Telegram calls, the
// reply and the canned lines.

// chatPacer paces every Telegram call of the conversation feature (the typing action and the
// replies) on keys of its own, so a busy group's conversation never spends the budget of staff,
// lockdown, deletion or member-requirement calls. A variable so a test can install a fast one.
var chatPacer = ratelimit.NewTelegramPacer(ratelimit.TelegramPacerOptions{
	NextKey:    "xenobot:chat:pace:next",
	BlockKey:   "xenobot:chat:pace:block",
	Interval:   100 * time.Millisecond,
	MaxRetries: 2,
	MaxWait:    30 * time.Second,
})

// chatCallTimeout bounds one Telegram request of the feature.
const chatCallTimeout = 10 * time.Second

// chatPaced runs one Telegram call under the conversation pacer.
func chatPaced(ctx context.Context, chatID int64, call func(context.Context) error) error {
	return chatPacer.DoChat(ctx, chatID, func(callCtx context.Context) error {
		bounded, cancel := context.WithTimeout(callCtx, chatCallTimeout)
		defer cancel()
		return call(bounded)
	})
}

// showsUpPaced runs chatPaced and reports whether the Telegram request was actually issued (not stopped in the pacer
// wait by a deadline/rate-limit before calling Telegram, nor answered with a 429 retry_after).
func showsUpPaced(ctx context.Context, chatID int64, call func(context.Context) error) (err error, issued bool) {
	err = chatPaced(ctx, chatID, func(c context.Context) error {
		issued = true
		callErr := call(c)
		if _, limited := ratelimit.RetryAfterSeconds(callErr); limited {
			issued = false
		}
		return callErr
	})
	return err, issued
}

// chatSendReply posts text as a plain reply to the addressed message: no parse mode, link
// previews off. A conversation reply is never sent without its reply target (a brief, whose
// command the command deletion removes after the handler, sets job.allowMissingReply): a message that aispam, antiflood, a lock or the
// blacklist deleted (they delete and pass the update on, so it still reaches the watcher), or that
// its sender deleted, makes Telegram refuse the reply, and the bot then stays silent
// (chatReplyTargetGone).
func chatSendReply(ctx context.Context, b *gotgbot.Bot, job chatJob, text string) (*gotgbot.Message, error) {
	sent, _, err := chatSendReplyIssued(ctx, b, job, text)
	return sent, err
}

// chatSendReplyIssued is chatSendReply that also reports whether the send request was actually issued through the
// pacer.
func chatSendReplyIssued(ctx context.Context, b *gotgbot.Bot, job chatJob, text string) (*gotgbot.Message, bool, error) {
	job.endTyping()
	var sent *gotgbot.Message
	err, issued := showsUpPaced(ctx, job.chatID, func(callCtx context.Context) error {
		msg, err := b.SendMessageWithContext(callCtx, job.chatID, text, &gotgbot.SendMessageOpts{
			MessageThreadId:    job.threadID,
			Entities:           job.entities,
			LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
			ReplyParameters: &gotgbot.ReplyParameters{
				MessageId:                job.messageID,
				AllowSendingWithoutReply: job.allowMissingReply,
			},
		})
		sent = msg
		return err
	})
	return sent, issued, err
}

// chatSendTyping shows "typing" in the chat once, best effort.
func chatSendTyping(ctx context.Context, b *gotgbot.Bot, job chatJob) {
	_ = chatPaced(ctx, job.chatID, func(callCtx context.Context) error {
		_, err := b.SendChatActionWithContext(callCtx, job.chatID, "typing", &gotgbot.SendChatActionOpts{
			MessageThreadId: job.threadID,
		})
		return err
	})
}

// chatTypingEvery is how often "typing" is shown again: Telegram takes it away after 5 seconds. Chosen by the
// author, not measured.
var chatTypingEvery = 4500 * time.Millisecond

// chatKeepTyping shows "typing" and shows it again every chatTypingEvery until the returned function is called or
// ctx ends. That function waits for a call in flight, so no "typing" follows the answer.
func chatKeepTyping(ctx context.Context, job chatJob) func() {
	chatSendTyping(ctx, job.bot, job)
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer error_handling.RecoverFromPanic("chatKeepTyping", "Chat")
		ticker := time.NewTicker(chatTypingEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				chatSendTyping(ctx, job.bot, job)
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// endTyping stops the job's "typing", if it is shown.
func (job *chatJob) endTyping() {
	if job.stopTyping != nil {
		job.stopTyping()
	}
}

// The canned lines and their gates.
const (
	chatSaidMalfunction = "malfunction"
	chatSaidAllowance   = "allowance"
	// chatMalfunctionGate is how often a chat may see the malfunction line.
	chatMalfunctionGate = 5 * time.Minute
	// chatAllowanceGate is how often a chat may see the allowance line.
	chatAllowanceGate = time.Hour
)

// chatSaidKey gates one canned line in one chat.
func chatSaidKey(chatID int64, kind string) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:said:" + kind
}

// chatCannedText is a canned line in the group's language.
func chatCannedText(chatID int64, key string) string {
	tr := i18n.MustNewTranslator(lang.GetGroupLanguage(context.Background(), chatID))
	text, err := tr.GetString(key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(text)
}

// chatSayGated posts a canned line as a reply when its gate is free: at most once per chat per
// window, across replicas. A Redis error or a lost gate posts nothing.
func chatSayGated(ctx context.Context, b *gotgbot.Bot, client *redis.Client, job chatJob, kind, key string, window time.Duration) {
	gateCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	won, err := client.SetNX(gateCtx, chatSaidKey(job.chatID, kind), "1", window).Result()
	cancel()
	if err != nil || !won {
		return
	}
	text := chatCannedText(job.chatID, key)
	if text == "" {
		return
	}
	if _, err := chatSendReply(ctx, b, job, text); err != nil {
		log.WithFields(log.Fields{"chat_id": job.chatID, "user_id": job.userID}).Debugf("[Chat] the %s line could not be sent: %s", kind, chatSendErrClass(err))
	}
}

// chatSendErrClass names a Telegram send error by its code only.
func chatSendErrClass(err error) string {
	var tgErr *gotgbot.TelegramError
	if errors.As(err, &tgErr) {
		return "Telegram " + strconv.Itoa(tgErr.Code)
	}
	if errors.Is(err, ratelimit.ErrRateLimited) {
		return "rate limited"
	}
	return "transport error"
}

// chatReplyTargetGone reports whether Telegram refused a send because the message it replies to is
// gone: a 400 whose description names the replied message. It is read by code first.
func chatReplyTargetGone(err error) bool {
	var tgErr *gotgbot.TelegramError
	if !errors.As(err, &tgErr) || tgErr.Code != 400 {
		return false
	}
	description := strings.ToLower(tgErr.Description)
	return strings.Contains(description, "replied") || strings.Contains(description, "reply message not found")
}
