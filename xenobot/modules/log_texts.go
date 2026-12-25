package modules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// The last messages of each member, kept while the group's log takes message texts, so that an edit
// can show what was there before.

const (
	logTextKept  = 100
	logTextRunes = 1000
	// logTextTTL is both the age past which a text is dropped at the member's next write and the key's
	// life after the last one, so no text outlives twice that.
	logTextTTL = 24 * time.Hour
	// logTextUnits is what one of the two texts of a post may take, so both fit in one message.
	logTextUnits = 1500
)

type logStored struct {
	MessageID int64  `json:"m"`
	Text      string `json:"t"`
	Media     string `json:"k"`
	// Sum is the hash of the whole text and kind, which tells a change past the cut.
	Sum string `json:"h"`
	// Date is the message's edit date, or its date; At is the date it was sent.
	Date int64 `json:"d"`
	At   int64 `json:"at"`
}

func logTextKey(chatID, userID int64) string {
	return "xenobot:log:text:{" + strconv.FormatInt(chatID, 10) + "}:" + strconv.FormatInt(userID, 10)
}

// logTextScript stores a message over the earlier one of its ID. It returns false with no earlier
// one, "" when nothing changed or the earlier one is newer, and the earlier one otherwise, so of
// several replicas only one gets it. It first drops what was sent before ARGV[5], oldest message
// first: every write renews the key's expiry, so that alone would keep a busy member's old texts.
// A message that old is not stored again when edited. KEYS[2] is the member's forget marker: a message
// sent before they asked to be forgotten is not stored.
var logTextScript = redis.NewScript(`
local id = ARGV[1]
local new = cjson.decode(ARGV[2])
local gone = redis.call('GET', KEYS[2])
if gone and tonumber(gone) >= new.at then return false end
while true do
	local oldest = redis.call('ZRANGE', KEYS[1], 0, 0)[1]
	if not oldest or cjson.decode(oldest).at >= tonumber(ARGV[5]) then break end
	redis.call('ZREMRANGEBYRANK', KEYS[1], 0, 0)
end
local cur = redis.call('ZRANGEBYSCORE', KEYS[1], id, id)[1]
local old = cur and cjson.decode(cur)
if old then
	if old.d > new.d or old.h == new.h then return '' end
	redis.call('ZREMRANGEBYSCORE', KEYS[1], id, id)
end
if new.at >= tonumber(ARGV[5]) then
	redis.call('ZADD', KEYS[1], id, ARGV[2])
	redis.call('ZREMRANGEBYRANK', KEYS[1], 0, -(tonumber(ARGV[3]) + 1))
	redis.call('EXPIRE', KEYS[1], ARGV[4])
end
return cur or false
`)

// logKeepsTexts reports whether the group's log takes message texts.
func logKeepsTexts(ctx context.Context, chatID int64) bool {
	_, texts := logKeepsOf(ctx, chatID)
	return texts
}

// logTextNote remembers a member's message, and posts what an edit changed in it.
func logTextNote(b *gotgbot.Bot, client *redis.Client, msg *gotgbot.Message, userID int64, edited bool) {
	// Telegram deletes no message this old, and its text has left the store.
	if edited && msg.Date < logNow().Add(-deletionDropAge).Unix() {
		return
	}
	// A command the bot handles is for the bot, not the conversation.
	if name, ok := botCommandName(b, msg); ok && helpers.IsBotCommand(name) {
		return
	}
	full, media := chatMessageText(msg), chatLogMediaTag(msg)
	if full == "" && media == "" {
		return
	}
	sum := sha256.Sum256([]byte(media + "\x00" + full))
	entry := logStored{
		MessageID: msg.MessageId, Text: logCut(full, logTextRunes), Media: media,
		Sum: hex.EncodeToString(sum[:8]), Date: msg.Date, At: msg.Date,
	}
	if edited {
		entry.Date = msg.EditDate
	}
	record, err := json.Marshal(entry)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	raw, err := logTextScript.Run(ctx, client,
		[]string{logTextKey(msg.Chat.Id, userID), chatForgetKey(msg.Chat.Id, userID)},
		msg.MessageId, record, logTextKept, int(logTextTTL.Seconds()),
		logNow().Add(-logTextTTL).Unix()).Text()
	var old *logStored
	switch {
	case errors.Is(err, redis.Nil):
		// An edit of a message that was never seen: only words are worth a post, so a moving
		// location says nothing.
		if !edited || full == "" {
			return
		}
	case err != nil:
		log.WithFields(log.Fields{"chat_id": msg.Chat.Id, "user_id": userID, "message_id": msg.MessageId}).
			Debugf("[LogChannel] the message could not be remembered: %s", chatRedisErrClass(err))
		return
	case !edited || raw == "":
		return
	default:
		var prior logStored
		if json.Unmarshal([]byte(raw), &prior) != nil {
			return
		}
		if !chatIsForgotten(ctx, client, msg.Chat.Id, userID, prior.At) {
			old = &prior
		}
	}
	logTextEdited(b, msg, old, entry)
}

func logTextEdited(b *gotgbot.Bot, msg *gotgbot.Message, old *logStored, now logStored) {
	chat, user, url := msg.Chat, *msg.From, logMessageURL(&msg.Chat, msg.MessageId)
	logEvent(b, &chat, logchannels.CategoryMessages, logKindEdit, func(v logView) logPost {
		was := html.EscapeString(logWord(v.Tr, "log_w_unknown", nil))
		if old != nil {
			was = logTextValue(v, *old)
		}
		return logPost{Icon: "✏️", Tag: "log_t_edited", Link: url, IDs: []int64{user.Id}, Lines: []logLine{
			{"log_l_who", logUser(&user)}, {"log_l_was", was}, {"log_l_now", logTextValue(v, now)},
		}}
	})
}

// logTextValue is the kind and words of a message, as code, where its links cannot be tapped and its
// line breaks cannot pass for lines of the post.
func logTextValue(v logView, e logStored) string {
	text := strings.TrimSpace(e.Media + " " + memberReqStripBidi(e.Text))
	if text == "" {
		return html.EscapeString(logWord(v.Tr, "log_w_none", nil))
	}
	return "<code>" + html.EscapeString(logCutUnits(text, logTextUnits)) + "</code>"
}

// logCut is s at most runes long, a cut one ending "…".
func logCut(s string, runes int) string {
	if r := []rune(s); len(r) > runes {
		return string(r[:runes-1]) + "…"
	}
	return s
}

// logCutUnits is s at most units long as Telegram counts it, a cut one ending "…".
func logCutUnits(s string, units int) string {
	if utf16Units(s) <= units {
		return s
	}
	n := 0
	for i, r := range s {
		if n += utf16.RuneLen(r); n > units-1 {
			return s[:i] + "…"
		}
	}
	return s
}
