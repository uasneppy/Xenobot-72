package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
)

// The message log: while the owner's Message log switch is on, the bot keeps the newest 1000
// messages of real members of the group in one Redis sorted set (xenobot:chat:{<chat>}:log), so
// /unrollshort, /unrolllong and /judge can brief a stretch of the conversation; the Bot API has no
// method that returns history. The score is the Telegram message ID (IDs grow within a chat, and a
// reply's target ID is the start of the stretch), the member a compact JSON entry. The log is Redis
// only, outside the xenobot:cache: prefix, written by two Lua scripts and deleted when the switch is
// turned off. What the bot itself deletes on purpose leaves the ring (chatForgetModerated); a message
// deleted by hand stays, because Telegram does not tell a bot about it.

const (
	// chatLogGroup is the handler group of the log watcher, right after the conversation watcher
	// (13) and the only handler of its group. It ends no update.
	chatLogGroup = 14
	// chatLogTTL is the idle expiry of the ring, renewed by every write.
	chatLogTTL = 7 * 24 * time.Hour
	// chatLogTextRunes is how much of a message's text an entry keeps.
	chatLogTextRunes = 400
	// chatLogReadTimeout bounds the read of a stretch (up to a ring's worth of entries).
	chatLogReadTimeout = 2 * time.Second
	// chatLogRecentScanLimit is the least the reverse scan of chatLogRecentThread reads. The scan
	// grows with the number of entries asked for (chatLogRecentScanPerEntry each), because in a forum
	// the topic's own messages are a small part of the newest ones.
	chatLogRecentScanLimit = 50
	// chatLogRecentScanPerEntry is how many newest ring entries are read per entry asked for.
	chatLogRecentScanPerEntry = 8
)

// chatLogRecentMaxAge is how old a message may be and still count as recent room chatter. A quiet
// chat's week-old messages are not "recent", and a model told they are would answer off a stale
// room. An entry with no date (written before dates were kept) is kept. A variable only for tests.
var chatLogRecentMaxAge = 3 * time.Hour

// chatLogMax is how many messages the ring keeps; a variable only so a test can shrink it.
var chatLogMax = 1000

// chatLogEntry is one logged message, stored as compact JSON. It holds the sender's user ID for
// telling two people of one name apart; the ID is never sent to a provider.
type chatLogEntry struct {
	MessageID int64  `json:"m"`
	UserID    int64  `json:"u"`
	Name      string `json:"n"`
	Text      string `json:"t,omitempty"`
	// Media is the English tag of an attached item, such as [photo].
	Media string `json:"k,omitempty"`
	// Thread is the forum topic's thread ID, 0 outside a topic.
	Thread int64 `json:"th,omitempty"`
	Edited bool  `json:"e,omitempty"`
	// ReplyTo is the message this one replies to, 0 for none.
	ReplyTo int64 `json:"r,omitempty"`
	// Forwarded marks a forwarded message that is not the sender's own words.
	Forwarded bool `json:"f,omitempty"`
	// At is the original Telegram message Unix timestamp (msg.Date), preserved across edits.
	At int64 `json:"at,omitempty"`
}

// shownText is the entry's text as one line of a conversation: the media tag, then the words. A forwarded
// message is marked, so it is not read as the sender's own words.
func (e chatLogEntry) shownText() string {
	text := strings.TrimSpace(e.Media + " " + e.Text)
	if e.Forwarded && text != "" {
		text = chatForwardedMark + " " + text
	}
	return text
}

// chatLogReplaceLua is the body of both scripts: it replaces any member at the message's own score, adds the entry, keeps the
// newest ARGV[3] and renews the expiry, in one round trip, so a redelivered update replaces the
// entry instead of duplicating it. The edit script (chatLogEditScript) is the same but writes
// nothing when no member sits at the score, so an edit of a message that was never logged, or that already left the ring,
// never inserts it.
const chatLogReplaceLua = `
local old = redis.call('ZRANGEBYSCORE', KEYS[1], ARGV[1], ARGV[1])
%s
for i = 1, #old do redis.call('ZREM', KEYS[1], old[i]) end
redis.call('ZADD', KEYS[1], ARGV[1], ARGV[2])
local n = redis.call('ZCARD', KEYS[1])
local keep = tonumber(ARGV[3])
if n > keep then redis.call('ZREMRANGEBYRANK', KEYS[1], 0, n - keep - 1) end
redis.call('EXPIRE', KEYS[1], ARGV[4])
return 1
`

var (
	chatLogInsertScript = redis.NewScript(chatLogReplace(""))
	chatLogEditScript   = redis.NewScript(chatLogReplace("if #old == 0 then return 0 end"))
)

func chatLogReplace(guard string) string {
	return fmt.Sprintf(chatLogReplaceLua, guard)
}

// chatLogSwapScript replaces the member at the message's score with ARGV[2] only while that member is still
// exactly ARGV[5], the JSON the caller read. It returns 1 when it swapped and 0 when the member is gone or changed,
// so a read-modify-write of one entry never reverts a concurrent edit.
var chatLogSwapScript = redis.NewScript(`
local old = redis.call('ZRANGEBYSCORE', KEYS[1], ARGV[1], ARGV[1])
if #old ~= 1 or old[1] ~= ARGV[5] then return 0 end
redis.call('ZREM', KEYS[1], old[1])
redis.call('ZADD', KEYS[1], ARGV[1], ARGV[2])
redis.call('EXPIRE', KEYS[1], ARGV[4])
return 1
`)

// chatLogRawAt is chatLogEntryAt that also returns the stored JSON, for a compare-and-swap write.
func chatLogRawAt(ctx context.Context, client *redis.Client, chatID, messageID int64) (string, chatLogEntry, bool, error) {
	if client == nil || messageID <= 0 {
		return "", chatLogEntry{}, false, nil
	}
	rCtx, cancel := context.WithTimeout(ctx, chatLogReadTimeout)
	defer cancel()
	id := strconv.FormatInt(messageID, 10)
	raw, err := client.ZRangeArgs(rCtx, redis.ZRangeArgs{Key: chatLogKey(chatID), Start: id, Stop: id, ByScore: true}).Result()
	if err != nil || len(raw) != 1 {
		return "", chatLogEntry{}, false, err
	}
	var entry chatLogEntry
	if json.Unmarshal([]byte(raw[0]), &entry) != nil {
		return "", chatLogEntry{}, false, nil
	}
	return raw[0], entry, true, nil
}

// chatLogSwap writes entry over the member whose stored JSON is expectedRaw. It reports whether the swap happened.
func chatLogSwap(client *redis.Client, chatID int64, expectedRaw string, entry chatLogEntry) (bool, error) {
	raw, err := json.Marshal(entry)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	swapped, err := chatLogSwapScript.Run(ctx, client, []string{chatLogKey(chatID)},
		strconv.FormatInt(entry.MessageID, 10), string(raw), chatLogMax, int(chatLogTTL.Seconds()), expectedRaw).Int()
	return swapped == 1, err
}

// chatLogWrite runs a replace script for one entry. It reports whether the entry was written.
func chatLogWrite(client *redis.Client, script *redis.Script, chatID int64, entry chatLogEntry) (bool, error) {
	raw, err := json.Marshal(entry)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	written, err := script.Run(ctx, client, []string{chatLogKey(chatID)},
		strconv.FormatInt(entry.MessageID, 10), string(raw), chatLogMax, int(chatLogTTL.Seconds())).Int()
	return written == 1, err
}

// chatLogRecord adds a message to the ring, replacing an entry of the same message ID.
func chatLogRecord(client *redis.Client, chatID int64, entry chatLogEntry) error {
	_, err := chatLogWrite(client, chatLogInsertScript, chatID, entry)
	return err
}

// chatLogEdit replaces the entry of an edited message and marks it edited; an ID that is not in
// the ring is left out. It preserves the original At timestamp when an existing entry carries one,
// and the picture description the caption lane wrote into the media tag: an edit is never
// described again, so a caption edit must not put the bare tag back.
func chatLogEdit(client *redis.Client, chatID int64, entry chatLogEntry) (bool, error) {
	if existing, ok, err := chatLogEntryAt(context.Background(), client, chatID, entry.MessageID); err != nil {
		return false, err
	} else if ok {
		if existing.At > 0 {
			entry.At = existing.At
		}
		entry.Media = chatLogKeepDescription(existing.Media, entry.Media)
	}
	entry.Edited = true
	return chatLogWrite(client, chatLogEditScript, chatID, entry)
}

// chatLogKeepDescription is the media tag of an edited entry: the stored tag when it is the edit's
// own tag with a description added ("[photo: a cat]" for "[photo]"), the edit's tag otherwise (an
// item of another kind replaced the described one, or nothing was described).
func chatLogKeepDescription(stored, edited string) string {
	if edited != "" && strings.HasPrefix(stored, strings.TrimSuffix(edited, "]")+": ") {
		return stored
	}
	return edited
}

// chatLogEntryAt reads the single logged entry at score messageID from chatID's log ring.
// Returns (zero, false, nil) when client is nil, messageID <= 0, absent, or malformed.
func chatLogEntryAt(ctx context.Context, client *redis.Client, chatID, messageID int64) (chatLogEntry, bool, error) {
	if client == nil || messageID <= 0 {
		return chatLogEntry{}, false, nil
	}
	rCtx, cancel := context.WithTimeout(ctx, chatLogReadTimeout)
	defer cancel()
	id := strconv.FormatInt(messageID, 10)
	raw, err := client.ZRangeArgs(rCtx, redis.ZRangeArgs{
		Key:     chatLogKey(chatID),
		Start:   id,
		Stop:    id,
		ByScore: true,
	}).Result()
	if err != nil || len(raw) == 0 {
		return chatLogEntry{}, false, err
	}
	var entry chatLogEntry
	if json.Unmarshal([]byte(raw[0]), &entry) != nil {
		return chatLogEntry{}, false, nil
	}
	return entry, true, nil
}

// chatLogHas reports whether the message is in the ring. The members are JSON, so the score is
// asked for with ZCOUNT. A Redis error is returned.
func chatLogHas(ctx context.Context, client *redis.Client, chatID, messageID int64) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	id := strconv.FormatInt(messageID, 10)
	n, err := client.ZCount(ctx, chatLogKey(chatID), id, id).Result()
	return n > 0, err
}

// chatLogSince returns the logged messages from fromID on, oldest first. An entry that does not
// parse is left out.
func chatLogSince(ctx context.Context, client *redis.Client, chatID, fromID int64) ([]chatLogEntry, error) {
	ctx, cancel := context.WithTimeout(ctx, chatLogReadTimeout)
	defer cancel()
	raw, err := client.ZRangeArgs(ctx, redis.ZRangeArgs{
		Key: chatLogKey(chatID), Start: strconv.FormatInt(fromID, 10), Stop: "+inf", ByScore: true,
	}).Result()
	if err != nil {
		return nil, err
	}
	entries := make([]chatLogEntry, 0, len(raw))
	for _, item := range raw {
		var entry chatLogEntry
		if json.Unmarshal([]byte(item), &entry) != nil {
			continue
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// chatLogNewestID returns the newest message ID in the group's log ring (its highest score), or 0 for an
// empty ring. A Clear of the group's lore stores it as the last log ID, so a lore run that read the ring
// before the Clear can never write.
func chatLogNewestID(ctx context.Context, client *redis.Client, chatID int64) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, chatLogReadTimeout)
	defer cancel()
	top, err := client.ZRevRangeWithScores(ctx, chatLogKey(chatID), 0, 0).Result()
	if err != nil {
		return 0, err
	}
	if len(top) == 0 {
		return 0, nil
	}
	return int64(top[0].Score), nil
}

// chatLogDeleteUserScript scans KEYS[1] and removes every JSON entry whose 'u' equals tonumber(ARGV[1]), returning the count removed.
var chatLogDeleteUserScript = redis.NewScript(`
local items = redis.call('ZRANGE', KEYS[1], 0, -1)
local target = tonumber(ARGV[1])
local removed = 0
for i = 1, #items do
	local ok, doc = pcall(cjson.decode, items[i])
	if ok and type(doc) == 'table' and tonumber(doc['u']) == target then
		removed = removed + redis.call('ZREM', KEYS[1], items[i])
	end
end
return removed
`)

// chatLogDeleteUserFor deletes every entry belonging to userID from chatID's log ring; a variable only so tests can fail it.
var chatLogDeleteUserFor = chatLogDeleteUser

// chatLogDeleteUser removes every logged message of userID from chatID's ring via one Lua script using cjson.
// When client is nil or userID <= 0 it returns (0, nil).
func chatLogDeleteUser(ctx context.Context, client *redis.Client, chatID, userID int64) (int, error) {
	if client == nil || userID <= 0 {
		return 0, nil
	}
	rCtx, cancel := context.WithTimeout(ctx, chatLogReadTimeout)
	defer cancel()
	removed, err := chatLogDeleteUserScript.Run(rCtx, client, []string{chatLogKey(chatID)}, strconv.FormatInt(userID, 10)).Int()
	if err != nil {
		return 0, err
	}
	return removed, nil
}

func chatLogZRevRange(ctx context.Context, client *redis.Client, chatID, start, stop int64) ([]string, error) {
	return client.ZRangeArgs(ctx, redis.ZRangeArgs{
		Key:   chatLogKey(chatID),
		Start: start,
		Stop:  stop,
		Rev:   true,
	}).Result()
}

// chatLogRecentThread performs a bounded reverse scan of the newest max(chatLogRecentScanLimit,
// limit*chatLogRecentScanPerEntry) entries in chatID's log ring, strictly filtering to
// entry.Thread == threadID && entry.MessageID < beforeMsgID so forum topics never bleed and the
// triggering message is never duplicated, and dropping entries older than chatLogRecentMaxAge. It
// returns up to limit matching entries ordered oldest-first, or (nil, nil) when none match.
func chatLogRecentThread(ctx context.Context, client *redis.Client, chatID, threadID, beforeMsgID int64, limit int) ([]chatLogEntry, error) {
	return chatLogRecentThreadWithin(ctx, client, chatID, threadID, beforeMsgID, limit, chatLogRecentMaxAge)
}

// chatLogRecentThreadWithin is chatLogRecentThread with the age cutoff as a parameter: maxAge 0 keeps
// entries of any age (the log's own 7 day expiry still applies). The style statistics use it, because the
// 3 hour cutoff is for "recent chatter" and a group's style is stable.
func chatLogRecentThreadWithin(ctx context.Context, client *redis.Client, chatID, threadID, beforeMsgID int64, limit int, maxAge time.Duration) ([]chatLogEntry, error) {
	if client == nil || limit <= 0 {
		return nil, nil
	}
	rCtx, cancel := context.WithTimeout(ctx, chatLogReadTimeout)
	defer cancel()
	scan := max(chatLogRecentScanLimit, limit*chatLogRecentScanPerEntry)
	raw, err := chatLogZRevRange(rCtx, client, chatID, 0, int64(scan)-1)
	if err != nil {
		return nil, err
	}
	oldest := int64(0)
	if maxAge > 0 {
		oldest = time.Now().Add(-maxAge).Unix()
	}
	entries := make([]chatLogEntry, 0, min(limit, len(raw)))
	for _, item := range raw {
		var entry chatLogEntry
		if json.Unmarshal([]byte(item), &entry) != nil {
			continue
		}
		if entry.Thread != threadID || entry.MessageID >= beforeMsgID {
			continue
		}
		if entry.At > 0 && entry.At < oldest {
			continue
		}
		entries = append(entries, entry)
		if len(entries) == limit {
			break
		}
	}
	if len(entries) == 0 {
		return nil, nil
	}
	slices.Reverse(entries)
	return entries, nil
}

// chatLogRecent scans chatID's log ring from newest to oldest, returning up to limit entries with
// entry.Thread == threadID (and entry.MessageID < beforeMsgID when beforeMsgID > 0), ordered oldest-first.
func chatLogRecent(ctx context.Context, client *redis.Client, chatID, threadID, beforeMsgID int64, limit int) ([]chatLogEntry, error) {
	if client == nil || limit <= 0 {
		return nil, nil
	}
	rCtx, cancel := context.WithTimeout(ctx, chatLogReadTimeout)
	defer cancel()
	raw, err := chatLogZRevRange(rCtx, client, chatID, 0, -1)
	if err != nil {
		return nil, err
	}
	entries := make([]chatLogEntry, 0, min(limit, len(raw)))
	for _, item := range raw {
		var entry chatLogEntry
		if json.Unmarshal([]byte(item), &entry) != nil {
			continue
		}
		if entry.Thread != threadID || (beforeMsgID > 0 && entry.MessageID >= beforeMsgID) {
			continue
		}
		entries = append(entries, entry)
		if len(entries) == limit {
			break
		}
	}
	if len(entries) == 0 {
		return nil, nil
	}
	slices.Reverse(entries)
	return entries, nil
}

// chatLogSinceUser scans chatID's log ring from newest to oldest for entries in threadID
// (strictly below beforeMsgID when beforeMsgID > 0) back to and including the newest entry
// from userID. Returns (nil, nil) if userID has no matching entry in that thread.
func chatLogSinceUser(ctx context.Context, client *redis.Client, chatID, threadID, userID, beforeMsgID int64) ([]chatLogEntry, error) {
	if client == nil || userID <= 0 {
		return nil, nil
	}
	rCtx, cancel := context.WithTimeout(ctx, chatLogReadTimeout)
	defer cancel()
	raw, err := chatLogZRevRange(rCtx, client, chatID, 0, -1)
	if err != nil {
		return nil, err
	}
	var entries []chatLogEntry
	found := false
	for _, item := range raw {
		var entry chatLogEntry
		if json.Unmarshal([]byte(item), &entry) != nil {
			continue
		}
		if entry.Thread != threadID || (beforeMsgID > 0 && entry.MessageID >= beforeMsgID) {
			continue
		}
		entries = append(entries, entry)
		if entry.UserID == userID {
			found = true
			break
		}
	}
	if !found {
		return nil, nil
	}
	slices.Reverse(entries)
	return entries, nil
}

// chatLogSinceTime scans chatID's log ring from newest to oldest, returning entries in threadID
// (strictly below beforeMsgID when beforeMsgID > 0) with entry.At >= cutoffUnix, ordered
// oldest-first. Legacy entries with entry.At <= 0 are skipped so they never match a time window.
func chatLogSinceTime(ctx context.Context, client *redis.Client, chatID, threadID, cutoffUnix, beforeMsgID int64) ([]chatLogEntry, error) {
	if client == nil {
		return nil, nil
	}
	rCtx, cancel := context.WithTimeout(ctx, chatLogReadTimeout)
	defer cancel()
	raw, err := chatLogZRevRange(rCtx, client, chatID, 0, -1)
	if err != nil {
		return nil, err
	}
	var entries []chatLogEntry
	for _, item := range raw {
		var entry chatLogEntry
		if json.Unmarshal([]byte(item), &entry) != nil {
			continue
		}
		if entry.Thread != threadID || (beforeMsgID > 0 && entry.MessageID >= beforeMsgID) {
			continue
		}
		if entry.At <= 0 || entry.At < cutoffUnix {
			continue
		}
		entries = append(entries, entry)
	}
	if len(entries) == 0 {
		return nil, nil
	}
	slices.Reverse(entries)
	return entries, nil
}

// chatLogMediaTag is the English tag of the item a message carries, in square brackets, or "" for
// none. A GIF is checked before the document Telegram also sets for it.
func chatLogMediaTag(msg *gotgbot.Message) string {
	switch {
	case msg.Animation != nil:
		return "[GIF]"
	case msg.Sticker != nil:
		return "[sticker]"
	case msg.Photo != nil:
		return "[photo]"
	case msg.Video != nil:
		return "[video]"
	case msg.VideoNote != nil:
		return "[video note]"
	case msg.Voice != nil:
		return "[voice]"
	case msg.Audio != nil:
		return "[audio]"
	case msg.Document != nil:
		return "[file]"
	case msg.Poll != nil:
		return "[poll]"
	case msg.Contact != nil:
		return "[contact]"
	case msg.Location != nil, msg.Venue != nil:
		return "[location]"
	case msg.Dice != nil:
		return "[dice]"
	case msg.Story != nil:
		return "[story]"
	case msg.Checklist != nil:
		return "[checklist]"
	case msg.Game != nil:
		return "[game]"
	case msg.RichMessage != nil:
		return "[rich message]"
	}
	return ""
}

// chatLogEntryOf builds the entry of a message: the sender's cleaned first name, the cleaned and
// cut text or caption, the media tag and the message it replies to.
func chatLogEntryOf(msg *gotgbot.Message, userID int64) chatLogEntry {
	entry := chatLogEntry{
		MessageID: msg.MessageId,
		UserID:    userID,
		Text:      chatprompt.Clean(chatMessageText(msg), chatLogTextRunes),
		Media:     chatLogMediaTag(msg),
		At:        msg.Date,
	}
	if msg.From != nil {
		entry.Name = chatprompt.Clean(msg.From.FirstName, chatprompt.MaxNameRunes)
	}
	if msg.IsTopicMessage {
		entry.Thread = msg.MessageThreadId
	}
	if target := extraction.ReplyTarget(msg); target != nil {
		entry.ReplyTo = target.MessageId
	}
	entry.Forwarded = chatForwardsOthers(msg, userID)
	return entry
}

// chatLogWatcher is the handler of group 14. Its result is a named value preset to
// ext.ContinueGroups, so no path and no recovered panic ends an update.
func (moduleStruct) chatLogWatcher(b *gotgbot.Bot, ctx *ext.Context) (result error) {
	result = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("chatLogWatcher", "Chat")
	// Newcomers earn trust here, after every filter, with the log on or off (Phase 54).
	newcomerCountMessage(b, ctx)
	chatLogWatch(b, ctx)
	return result
}

// chatLogWatch logs the message, cheapest checks first with no I/O before the settings read: a
// group or supergroup; not a message a moderation watcher is removing in this update; the server
// can run conversations at all (ENABLE_CHAT is the kill switch of
// the log); user content that is not a slash text; a real member; something to keep; the switch and
// the stored provider; Redis.
func chatLogWatch(b *gotgbot.Bot, ctx *ext.Context) {
	msg, chat := ctx.EffectiveMessage, ctx.EffectiveChat
	if msg == nil || chat == nil || (chat.Type != "group" && chat.Type != "supergroup") {
		return
	}
	if updateRemovedByModeration(ctx) {
		// A blacklist, a lock or antiflood is removing this message in this very update (review B14): it never
		// enters the log, so the summary, recall, lore and caption lanes never see it either. A message the
		// requirements only handed to a job is logged, and chatForgetModerated takes it out if the job deletes it.
		return
	}
	if !chatAnyProviderConfigured() {
		return
	}
	if _, slash, ok := raidFloodItemKey(msg); !ok || slash {
		return
	}
	userID, ok := raidFloodSenderCounts(b, ctx)
	if !ok || ctx.EffectiveSender.User.IsBot {
		return
	}
	entry := chatLogEntryOf(msg, userID)
	if entry.Text == "" && entry.Media == "" {
		return
	}
	lookupCtx, cancel := context.WithTimeout(context.Background(), chatWatchTimeout)
	defer cancel()
	settings, err := chatSettingsLookup(lookupCtx, chat.Id)
	if err != nil || !settings.LogEnabled || !chatProviderConfigured(settings.Provider) {
		return
	}
	client := chatRedisClient()
	if client == nil {
		return
	}
	if ctx.EditedMessage != nil {
		if forgotten, fErr := chatSummaryAIForgotten(lookupCtx, client, chat.Id, entry.MessageID); fErr != nil || forgotten {
			return
		}
		_, err = chatLogEdit(client, chat.Id, entry)
		// Also when the log write failed or the message already left the log: an old text is not kept.
		chatRecallAfterEdit(chat.Id, entry, settings, client)
	} else {
		// A redelivered update can arrive after /aiforget removed the entry: the tombstone holds for it too.
		if forgotten, fErr := chatSummaryAIForgotten(lookupCtx, client, chat.Id, entry.MessageID); fErr != nil || forgotten {
			return
		}
		err = chatLogRecord(client, chat.Id, entry)
	}
	if err != nil {
		log.WithField("chat_id", chat.Id).Debugf("[Chat] the message log could not be written: %s", chatRedisErrClass(err))
		return
	}
	if ctx.EditedMessage == nil {
		chatLoreAfterLog(ctx, chat.Id, settings, client)
		chatSummaryAfterLog(ctx, chat.Id, entry.Thread, settings, client)
		chatDaysAfterLog(ctx, chat.Id, settings, client)
		chatRecallAfterLog(ctx, chat.Id, entry.Thread, settings, client)
		chatCaptionAfterLog(ctx, b, chat.Id, msg, entry, settings, client)
	}
}

// chatRedisErrClass names a Redis error by its class only, never its text.
func chatRedisErrClass(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, redis.Nil):
		return "no value"
	}
	return "redis error"
}
