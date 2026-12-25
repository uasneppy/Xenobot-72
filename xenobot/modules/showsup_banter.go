package modules

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// Stickers and GIFs (Phase 39, SHOW-02, P39-11, P39-12; extended Phase 45, BANTR-01). A member who answers
// the bot with a bare sticker or GIF (a reply to a message the conversation feature sent, with no caption)
// sometimes gets a sticker or GIF of the group's own list back instead of a text reply, preferring items
// matching the incoming sticker's mood cluster. The branch runs inside the conversation job, after the
// member's cooldown and before the breaker and the budgets, so an answer in kind costs no provider unit;
// it is deterministic (a roll, a chat cooldown, a daily cap, never the same item twice in a row) and no AI
// picks the item. A miss, and every failure that sent nothing, falls through to the normal text reply.

const (
	// showsUpBanterSticker and showsUpBanterGIF are the two kinds of a member's message the branch answers; they equal
	// the kinds of the media list.
	showsUpBanterSticker = models.ChatPresenceMediaSticker
	showsUpBanterGIF     = models.ChatPresenceMediaGIF

	banterMoodLaugh    = "laugh"
	banterMoodLove     = "love"
	banterMoodHype     = "hype"
	banterMoodApplause = "applause"
	banterMoodSad      = "sad"
)

var banterCanonicalMoods = []string{
	banterMoodLaugh,
	banterMoodLove,
	banterMoodHype,
	banterMoodApplause,
	banterMoodSad,
}

var banterEmojiMoods = map[string]string{
	"😂": banterMoodLaugh, "🤣": banterMoodLaugh, "😆": banterMoodLaugh, "😹": banterMoodLaugh, "💀": banterMoodLaugh, "🤡": banterMoodLaugh,
	"❤": banterMoodLove, "🥰": banterMoodLove, "😍": banterMoodLove, "🥺": banterMoodLove, "🤗": banterMoodLove, "😘": banterMoodLove, "💕": banterMoodLove, "💖": banterMoodLove,
	"🔥": banterMoodHype, "⚡": banterMoodHype, "🎉": banterMoodHype, "🚀": banterMoodHype, "🤩": banterMoodHype, "😎": banterMoodHype, "💥": banterMoodHype, "🥳": banterMoodHype,
	"👏": banterMoodApplause, "🙌": banterMoodApplause, "👍": banterMoodApplause, "🫡": banterMoodApplause, "💯": banterMoodApplause, "🏆": banterMoodApplause, "✨": banterMoodApplause,
	"😭": banterMoodSad, "😢": banterMoodSad, "😔": banterMoodSad, "💔": banterMoodSad, "😞": banterMoodSad, "🥀": banterMoodSad, "😿": banterMoodSad,
}

var banterWordMoods = map[string]string{
	"laugh": banterMoodLaugh, "funny": banterMoodLaugh, "lol": banterMoodLaugh, "haha": banterMoodLaugh,
	"lmao": banterMoodLaugh, "rofl": banterMoodLaugh, "hehe": banterMoodLaugh,
	"love": banterMoodLove, "heart": banterMoodLove, "hug": banterMoodLove, "cute": banterMoodLove, "aww": banterMoodLove, "adore": banterMoodLove,
	"hype": banterMoodHype, "fire": banterMoodHype, "lit": banterMoodHype, "party": banterMoodHype, "boom": banterMoodHype, "wow": banterMoodHype, "epic": banterMoodHype,
	"applause": banterMoodApplause, "clap": banterMoodApplause, "gg": banterMoodApplause, "win": banterMoodApplause, "nice": banterMoodApplause, "respect": banterMoodApplause, "bravo": banterMoodApplause,
	"sad": banterMoodSad, "cry": banterMoodSad, "rip": banterMoodSad, "ouch": banterMoodSad, "oof": banterMoodSad, "pain": banterMoodSad,
}

var (
	// showsUpBanterChance is the chance, in percent, that an answer in kind is tried when the gate is open, and
	// showsUpBanterRoll the roll (a variable so a test can fix it).
	showsUpBanterChance = 50
	showsUpBanterRoll   = func() bool {
		return showsUpBanterChance > 0 && rand.IntN(100) < showsUpBanterChance // #nosec G404 -- non-cryptographic banter sampling
	}
	// showsUpBanterPick picks an index below n (a variable so a test can fix it).
	showsUpBanterPick = func(n int) int {
		return rand.IntN(n) // #nosec G404 -- non-cryptographic item choice
	}
	// showsUpBanterCooldown is the least time between two answers in kind in a group, showsUpBanterDayCap the most a
	// group gets in its own day, showsUpBanterDayTTL how long a day count lives and showsUpBanterLastTTL how long the
	// last item sent is remembered. Package variables only so a test can shrink them.
	showsUpBanterCooldown = 10 * time.Minute
	showsUpBanterDayCap   = 6
	showsUpBanterDayTTL   = 48 * time.Hour
	showsUpBanterLastTTL  = 7 * 24 * time.Hour
	// showsUpBanterMedia reads a group's list fresh and showsUpBanterDelete deletes one stale item; variables so a test
	// can make them fail.
	showsUpBanterMedia  = presence.ListMedia
	showsUpBanterDelete = presence.DeleteMediaByID

	// The media counters (P39-23), in memory per replica: an item sent, an answer in kind that fell through to the text
	// reply (the gate closed, the roll lost or a rate limit), and a stale item deleted after a 400.
	showsUpBanterSentCount    atomic.Int64
	showsUpBanterMissedCount  atomic.Int64
	showsUpBanterDroppedCount atomic.Int64
)

// showsUpBanterGateScript checks the chat cooldown and the day count of the answers in kind, takes the cooldown on a
// go, and returns the last item sent, in one step. KEYS[1] the cooldown, KEYS[2] the day count, KEYS[3] the last item
// (all of one {<chat>} slot); ARGV[1] the cooldown in seconds, ARGV[2] the day cap. It answers {1, last} on a go and
// {0, last} otherwise; the day is counted only after a send.
var showsUpBanterGateScript = redis.NewScript(`
local last = redis.call('GET', KEYS[3]) or ''
if redis.call('EXISTS', KEYS[1]) == 1 then return {0, last} end
local d = tonumber(redis.call('GET', KEYS[2]) or '0') or 0
if d >= tonumber(ARGV[2]) then return {0, last} end
redis.call('SET', KEYS[1], '1', 'EX', ARGV[1])
return {1, last}
`)

func showsUpBanterCooldownKey(chatID int64) string { return presenceChatTag(chatID) + "mb:cd" }

func showsUpBanterDayKey(chatID int64, day string) string {
	return presenceChatTag(chatID) + "mb:day:" + day
}

func showsUpBanterLastKey(chatID int64) string { return presenceChatTag(chatID) + "mb:last" }

// showsUpBanterKindOf is the kind of a member's message the branch may answer in kind: a sticker, or a GIF with no
// caption, that replies to one of the bot's messages; "" for anything else.
func showsUpBanterKindOf(b *gotgbot.Bot, msg *gotgbot.Message) string {
	if b == nil || msg == nil || msg.Caption != "" {
		return ""
	}
	reply := extraction.ReplyTarget(msg)
	if reply == nil || reply.From == nil || reply.From.Id != b.Id {
		return ""
	}
	switch {
	case msg.Sticker != nil:
		return showsUpBanterSticker
	case msg.Animation != nil:
		return showsUpBanterGIF
	}
	return ""
}

// showsUpBanter is the answer-in-kind branch of a conversation job (P39-11). It reports whether the job is over: true
// after a sent item, a deleted reply target or a send whose outcome is unknown (never twice), false when the normal
// text reply follows (banter off, no item, the gate closed, the roll lost, a stale item or a rate limit). It makes the
// job's one presence settings read, which request building then reuses.
func showsUpBanter(ctx, root context.Context, client *redis.Client, job *chatJob) bool {
	settings, err := chatJobPresence(ctx, job)
	if err != nil || !settings.MediaBanter || presenceIsStaffGroup(job.chatID) || presenceIsLockedDown(job.chatID) {
		return false
	}
	fields := log.Fields{"chat_id": job.chatID, "user_id": job.userID}
	items, err := showsUpBanterMedia(ctx, job.chatID)
	if err != nil {
		log.WithFields(fields).Debug("[Chat] the sticker and GIF list could not be read")
		return false
	}
	if len(items) == 0 {
		return false
	}
	open, last := showsUpBanterGate(ctx, client, job.chatID)
	if !open {
		showsUpCount(&showsUpBanterMissedCount, "banter", "missed")
		return false
	}
	if !showsUpBanterRoll() {
		showsUpCount(&showsUpBanterMissedCount, "banter", "missed")
		showsUpBanterGiveBack(client, job.chatID)
		return false
	}
	mood := showsUpMoodFromEmoji(job.banterEmoji)
	item, ok := showsUpBanterChoose(items, job.banterKind, mood, last)
	if !ok {
		showsUpBanterGiveBack(client, job.chatID)
		return false
	}
	sent, err := showsUpBanterSend(ctx, job, item)
	switch {
	case err == nil:
		showsUpCount(&showsUpBanterSentCount, "banter", "sent")
		showsUpBanterRecord(ctx, client, job.chatID, job.threadID, job.messageID, job.userID, item, sent)
		return true
	case root.Err() != nil:
		chatShedCount.Add(1)
		return true
	case chatReplyTargetGone(err):
		chatShedCount.Add(1)
		showsUpBanterGiveBack(client, job.chatID)
		log.WithFields(fields).Debug("[Chat] the addressed message was deleted before the answer in kind, nothing sent")
		return true
	case showsUpRateLimited(err):
		showsUpCount(&showsUpBanterMissedCount, "banter", "missed")
		showsUpBanterGiveBack(client, job.chatID)
		return false
	case showsUpBanterRefused(err):
		showsUpCount(&showsUpBanterDroppedCount, "banter", "dropped")
		showsUpBanterGiveBack(client, job.chatID)
		record, cancel := showsUpRecordContext(ctx)
		defer cancel()
		if _, delErr := showsUpBanterDelete(record, job.chatID, item.ID); delErr != nil {
			log.WithFields(fields).Debug("[Chat] a refused sticker or GIF could not be deleted from the list")
		}
		log.WithFields(fields).Debug("[Chat] a sticker or GIF of the list was refused and deleted")
		return false
	case showsUpBanterChatRefused(err):
		showsUpCount(&showsUpBanterMissedCount, "banter", "missed")
		showsUpBanterGiveBack(client, job.chatID)
		log.WithFields(fields).Debugf("[Chat] the answer in kind was refused by the chat, keeping the list: %s", chatSendErrClass(err))
		return false
	}
	chatFailedCount.Add(1)
	log.WithFields(fields).Warnf("[Chat] the answer in kind could not be sent: %s", chatSendErrClass(err))
	return true
}

// showsUpIsCanonicalMood reports whether mood is one of the 5 canonical banter mood clusters.
func showsUpIsCanonicalMood(mood string) bool {
	return slices.Contains(banterCanonicalMoods, mood)
}

// showsUpCleanMediaMood cleans a stored media label and rejects any text flagged by lexguard.
func showsUpCleanMediaMood(label string) string {
	cleaned := chatprompt.Clean(label, presence.MaxMediaLabelRunes)
	if cleaned == "" || lexguard.Check(cleaned).Blocked {
		return ""
	}
	return cleaned
}

// showsUpCanonicalMood matches cleaned emoji or keyword text against the 5 canonical mood clusters.
func showsUpCanonicalMood(cleaned string) (string, bool) {
	noVS := strings.ReplaceAll(cleaned, "\uFE0F", "")
	if m, ok := banterEmojiMoods[noVS]; ok {
		return m, true
	}
	lower := strings.ToLower(noVS)
	if m, ok := banterWordMoods[lower]; ok {
		return m, true
	}
	for _, r := range noVS {
		if m, ok := banterEmojiMoods[string(r)]; ok {
			return m, true
		}
	}
	for _, tok := range strings.Fields(lower) {
		if m, ok := banterWordMoods[tok]; ok {
			return m, true
		}
	}
	return "", false
}

// showsUpMediaMoodCluster maps a media label (emoji or tag text) to a canonical mood cluster or
// cleaned lowercase keyword, returning "" when empty or blocked by lexguard.
func showsUpMediaMoodCluster(label string) string {
	cleaned := showsUpCleanMediaMood(label)
	if cleaned == "" {
		return ""
	}
	if m, ok := showsUpCanonicalMood(cleaned); ok {
		return m
	}
	return strings.ToLower(cleaned)
}

// showsUpMoodFromEmoji maps an incoming sticker emoji (or label fallback) to its mood cluster.
func showsUpMoodFromEmoji(emoji string) string {
	return showsUpMediaMoodCluster(emoji)
}

// showsUpBanterAvailableMoods returns the distinct canonical moods present in items, in canonical order.
func showsUpBanterAvailableMoods(items []models.ChatPresenceMedia) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(banterCanonicalMoods))
	for _, item := range items {
		m := showsUpMediaMoodCluster(item.Label)
		if showsUpIsCanonicalMood(m) {
			seen[m] = true
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for _, m := range banterCanonicalMoods {
		if seen[m] {
			out = append(out, m)
		}
	}
	return out
}

// showsUpBanterGate runs the gate script: whether the cooldown is free and the day's cap not reached (the cooldown is
// then taken), and the last item sent. No client or a Redis error is a no.
func showsUpBanterGate(ctx context.Context, client *redis.Client, chatID int64) (bool, string) {
	if client == nil {
		return false, ""
	}
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	day := chimeDayOf(ctx, chatID)
	answer, err := showsUpBanterGateScript.Run(rCtx, client,
		[]string{showsUpBanterCooldownKey(chatID), showsUpBanterDayKey(chatID, day), showsUpBanterLastKey(chatID)},
		int(showsUpBanterCooldown.Seconds()), showsUpBanterDayCap).Slice()
	if err != nil || len(answer) != 2 {
		log.WithField("chat_id", chatID).Debugf("[Chat] the answer-in-kind gate failed: %s", chatRedisErrClass(err))
		return false, ""
	}
	won, _ := answer[0].(int64)
	last, _ := answer[1].(string)
	return won == 1, last
}

// showsUpBanterGiveBack gives the chat cooldown back after a try that sent nothing. Best effort, on its own context.
func showsUpBanterGiveBack(client *redis.Client, chatID int64) {
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	if err := client.Del(ctx, showsUpBanterCooldownKey(chatID)).Err(); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] the answer-in-kind cooldown could not be given back: %s", chatRedisErrClass(err))
	}
}

// showsUpBanterChoose picks the item to send using 4-tier priority:
// (1) mood cluster + matching kind, (2) mood cluster + any kind, (3) matching kind, (4) full pool,
// skipping last whenever the matched tier (or fallback) has >1 candidate.
func showsUpBanterChoose(items []models.ChatPresenceMedia, kind, mood, last string) (models.ChatPresenceMedia, bool) {
	if len(items) == 0 {
		return models.ChatPresenceMedia{}, false
	}
	var tier1, tier2, tier3 []models.ChatPresenceMedia
	for _, item := range items {
		if mood != "" && showsUpMediaMoodCluster(item.Label) == mood {
			if kind != "" && item.Kind == kind {
				tier1 = append(tier1, item)
			}
			tier2 = append(tier2, item)
		}
		if kind != "" && item.Kind == kind {
			tier3 = append(tier3, item)
		}
	}
	pool := items
	switch {
	case len(tier1) > 0:
		pool = tier1
	case len(tier2) > 0:
		pool = tier2
	case len(tier3) > 0:
		pool = tier3
	}
	if len(pool) > 1 && last != "" {
		fresh := make([]models.ChatPresenceMedia, 0, len(pool))
		for _, item := range pool {
			if item.FileUniqueID != last {
				fresh = append(fresh, item)
			}
		}
		if len(fresh) > 0 {
			pool = fresh
		}
	}
	return pool[showsUpBanterPick(len(pool))], true
}

// showsUpBanterSend sends the item as a reply to the member's message, in its topic, never without its reply target,
// through the conversation pacer.
func showsUpBanterSend(ctx context.Context, job *chatJob, item models.ChatPresenceMedia) (*gotgbot.Message, error) {
	return showsUpBanterSendItem(ctx, job.bot, job.chatID, job.threadID, job.messageID, false, item)
}

func showsUpBanterSendItem(ctx context.Context, bot *gotgbot.Bot, chatID, threadID, replyToMsgID int64, allowWithoutReply bool, item models.ChatPresenceMedia) (*gotgbot.Message, error) {
	var reply *gotgbot.ReplyParameters
	if replyToMsgID > 0 {
		reply = &gotgbot.ReplyParameters{MessageId: replyToMsgID, AllowSendingWithoutReply: allowWithoutReply}
	}
	var sent *gotgbot.Message
	err := chatPaced(ctx, chatID, func(callCtx context.Context) error {
		var sendErr error
		if item.Kind == showsUpBanterGIF {
			sent, sendErr = bot.SendAnimationWithContext(callCtx, chatID, gotgbot.InputFileByID(item.FileID),
				&gotgbot.SendAnimationOpts{MessageThreadId: threadID, ReplyParameters: reply})
			return sendErr
		}
		sent, sendErr = bot.SendStickerWithContext(callCtx, chatID, gotgbot.InputFileByID(item.FileID),
			&gotgbot.SendStickerOpts{MessageThreadId: threadID, ReplyParameters: reply})
		return sendErr
	})
	return sent, err
}

// showsUpBanterSendChimeMedia delivers an optional mood-matched sticker/GIF drop after a chime-in text
// reply succeeds, rate-limited by showsUpBanterGate and bounded by ctx (derived from chatContext()).
func showsUpBanterSendChimeMedia(ctx context.Context, client *redis.Client, bot *gotgbot.Bot, chatID, threadID, userID, replyToMsgID int64, items []models.ChatPresenceMedia, mood string) bool {
	if ctx.Err() != nil || client == nil || bot == nil || len(items) == 0 || !showsUpIsCanonicalMood(mood) {
		return false
	}
	if presenceIsStaffGroup(chatID) || presenceHushed(chatID) {
		return false
	}
	open, last := showsUpBanterGate(ctx, client, chatID)
	if !open {
		showsUpCount(&showsUpBanterMissedCount, "banter", "missed")
		return false
	}
	item, ok := showsUpBanterChoose(items, "", mood, last)
	if !ok {
		showsUpBanterGiveBack(client, chatID)
		return false
	}
	sent, err := showsUpBanterSendItem(ctx, bot, chatID, threadID, replyToMsgID, true, item)
	if err == nil {
		showsUpCount(&showsUpBanterSentCount, "banter", "sent")
		showsUpBanterRecord(ctx, client, chatID, threadID, replyToMsgID, userID, item, sent)
		return true
	}
	if ctx.Err() != nil {
		return false
	}
	if showsUpBanterRefused(err) {
		showsUpCount(&showsUpBanterDroppedCount, "banter", "dropped")
		showsUpBanterGiveBack(client, chatID)
		record, cancel := showsUpRecordContext(ctx)
		defer cancel()
		if _, delErr := showsUpBanterDelete(record, chatID, item.ID); delErr != nil {
			log.WithField("chat_id", chatID).Debug("[Chat] a refused sticker or GIF could not be deleted from the list")
		}
		return false
	}
	if showsUpRateLimited(err) || showsUpBanterChatRefused(err) {
		showsUpCount(&showsUpBanterMissedCount, "banter", "missed")
		showsUpBanterGiveBack(client, chatID)
		return false
	}
	log.WithField("chat_id", chatID).Debugf("[Chime] media drop could not be sent: %s", chatSendErrClass(err))
	return false
}

// showsUpBanterRefused reports a 400 whose description names a stale or invalid file, so only a bad file_id is
// removed from the group's list (WR-05).
func showsUpBanterRefused(err error) bool {
	var tgErr *gotgbot.TelegramError
	if !errors.As(err, &tgErr) || tgErr.Code != 400 {
		return false
	}
	desc := strings.ToLower(tgErr.Description)
	for _, marker := range []string{"wrong file", "file_id", "file id", "invalid file", "sticker_"} {
		if strings.Contains(desc, marker) {
			return true
		}
	}
	return false
}

// showsUpBanterChatRefused reports any other 400 on the banter send (e.g. missing sticker/GIF rights in the chat):
// nothing was sent, so the cooldown is returned and the text reply follows, while the list stays untouched.
func showsUpBanterChatRefused(err error) bool {
	var tgErr *gotgbot.TelegramError
	return errors.As(err, &tgErr) && tgErr.Code == 400
}

// showsUpBanterHistoryLabel returns the compact transcript label for a sent banter item.
func showsUpBanterHistoryLabel(item models.ChatPresenceMedia) string {
	if item.Kind == showsUpBanterGIF {
		return "[GIF]"
	}
	if clean := showsUpCleanMediaMood(item.Label); clean != "" {
		if label := chatprompt.Clean(clean, 8); label != "" {
			return "[sticker " + label + "]"
		}
	}
	return "[sticker]"
}

// showsUpBanterRecord books a sent item: the day count, the last item, and the sent message among
// the feature's own and the topic's rolling transcript so a reply to it keeps context. Best effort.
func showsUpBanterRecord(ctx context.Context, client *redis.Client, chatID, threadID, replyToMsgID, userID int64, item models.ChatPresenceMedia, sent *gotgbot.Message) {
	record, cancel := showsUpRecordContext(ctx)
	defer cancel()
	day := chimeDayOf(record, chatID)
	pipe := client.TxPipeline()
	pipe.Incr(record, showsUpBanterDayKey(chatID, day))
	pipe.Expire(record, showsUpBanterDayKey(chatID, day), showsUpBanterDayTTL)
	pipe.Set(record, showsUpBanterLastKey(chatID), item.FileUniqueID, showsUpBanterLastTTL)
	if _, err := pipe.Exec(record); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] the answer in kind could not be counted: %s", chatRedisErrClass(err))
	}
	if sent == nil {
		return
	}
	if err := chatRecordBotTurn(client, chatID, threadID, chatHistoryEntry{
		Text:      showsUpBanterHistoryLabel(item),
		MessageID: sent.MessageId,
		ReplyTo:   replyToMsgID,
		At:        time.Now().Unix(),
	}); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] the answer in kind could not be remembered: %s", chatRedisErrClass(err))
	}
	chatRememberLine(client, chatID, sent, chatOwnLine{UserID: userID})
}
