package modules

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"
)

// The bot's own lines, kept so the day it writes can say what it said itself. They last two days; the
// transcript keeps only 12 lines for two hours.
const (
	chatOwnMax       = 400
	chatOwnTTL       = 48 * time.Hour
	chatOwnTextRunes = 600
)

// chatOwnWord is one line the bot said in its own voice: which message it is, whom it answered (0 for a
// morning or night line), the topic, when Telegram sent it and the messages it replied to (several when a
// reply answered a joined burst).
type chatOwnWord struct {
	MessageID  int64   `json:"m"`
	AnsweredID int64   `json:"u,omitempty"`
	Thread     int64   `json:"th,omitempty"`
	At         int64   `json:"a"`
	ReplyTo    []int64 `json:"r,omitempty"`
	// About and From are whom and which messages the point or plan the line says came from.
	About []int64 `json:"p,omitempty"`
	From  []int64 `json:"f,omitempty"`
	Text  string  `json:"x"`
}

// chatOwnMarks are the messages and members a forget or a removal of would take the line back: itself, under
// whom it answered, what it replied to and what its point or plan came from.
func chatOwnMarks(w chatOwnWord) []chatLogEntry {
	marks := []chatLogEntry{{MessageID: w.MessageID, UserID: w.AnsweredID, At: w.At}}
	for _, id := range slices.Concat(w.ReplyTo, w.From) {
		marks = append(marks, chatLogEntry{MessageID: id})
	}
	for _, id := range w.About {
		marks = append(marks, chatLogEntry{MessageID: w.MessageID, UserID: id, At: w.At})
	}
	return marks
}

// chatOwnOptedOut reports whether the line answers or speaks of a member who opted out.
func chatOwnOptedOut(w chatOwnWord, opted map[int64]bool) bool {
	return opted[w.AnsweredID] || slices.ContainsFunc(w.About, func(id int64) bool { return opted[id] })
}

// chatOwnStanding checks the marks of all the lines together and reports which of them nothing takes back.
// ok is false when the marks cannot be read.
func chatOwnStanding(ctx context.Context, client *redis.Client, chatID int64,
	words []chatOwnWord,
) (stands func(chatOwnWord) bool, ok bool) {
	var all []chatLogEntry
	for _, w := range words {
		all = append(all, chatOwnMarks(w)...)
	}
	clean, ok := chatSummaryCheckInputMarkers(ctx, client, chatID, all, true)
	if !ok {
		return nil, false
	}
	kept := make(map[chatLogEntry]bool, len(clean))
	for _, e := range clean {
		kept[e] = true
	}
	return func(w chatOwnWord) bool {
		return !slices.ContainsFunc(chatOwnMarks(w), func(e chatLogEntry) bool { return !kept[e] })
	}, true
}

// chatOwnKey is a sorted set of chatOwnWord by message ID (the chat ID is a hash tag).
func chatOwnKey(chatID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:own"
}

// chatKeepOwnScript adds one line in place of any with its ID, unless the topic's /reboot note (KEYS[2]) is
// at or above that ID, drops the lines dated before ARGV[3] (IDs grow with time, so they are the lowest),
// keeps the newest ARGV[4] and renews the expiry. One script, so replicas cannot interleave the add, the trim
// and a /reboot: the command stores its note before it drops, so either order removes the line.
var chatKeepOwnScript = redis.NewScript(`
local cut = tonumber(redis.call('GET', KEYS[2]) or '')
if cut and cut >= tonumber(ARGV[1]) then return 0 end
redis.call('ZREMRANGEBYSCORE', KEYS[1], ARGV[1], ARGV[1])
redis.call('ZADD', KEYS[1], ARGV[1], ARGV[2])
while true do
  local first = redis.call('ZRANGE', KEYS[1], 0, 0)[1]
  if not first then break end
  local ok, line = pcall(cjson.decode, first)
  if ok and type(line) == 'table' and (tonumber(line.a) or 0) >= tonumber(ARGV[3]) then break end
  redis.call('ZREM', KEYS[1], first)
end
redis.call('ZREMRANGEBYRANK', KEYS[1], 0, -tonumber(ARGV[4]) - 1)
redis.call('EXPIRE', KEYS[1], ARGV[5])
return 1
`)

// chatKeepOwnWord stores one sent line while the chat writes a daily memory. Best effort: the line is
// already out, so a shutdown does not cut the write and a failure only leaves it out of the day.
func chatKeepOwnWord(ctx context.Context, client *redis.Client, chatID int64, w chatOwnWord) {
	if client == nil || w.MessageID <= 0 || w.Text == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), chatRedisTimeout)
	defer cancel()
	if !chatDaysOn(ctx, chatID) {
		return
	}
	if runes := []rune(w.Text); len(runes) > chatOwnTextRunes {
		w.Text = string(runes[:chatOwnTextRunes])
	}
	raw, err := json.Marshal(w)
	if err == nil {
		err = chatKeepOwnScript.Run(ctx, client, []string{chatOwnKey(chatID), chatRebootKey(chatID, w.Thread)},
			w.MessageID, raw,
			time.Now().Add(-chatOwnTTL).Unix(), chatOwnMax, int(chatOwnTTL.Seconds())).Err()
	}
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] an own line could not be kept: %s", chatRedisErrClass(err))
	}
}

// chatKeepSent is chatKeepOwnWord for the message Telegram returned: its ID and send time go into w.
func chatKeepSent(ctx context.Context, client *redis.Client, chatID int64, sent *gotgbot.Message, w chatOwnWord) {
	if sent == nil {
		return
	}
	w.MessageID, w.At = sent.MessageId, sent.Date
	if w.At <= 0 {
		w.At = time.Now().Unix()
	}
	chatKeepOwnWord(ctx, client, chatID, w)
}

// chatOwnScan reads the stored lines, oldest first, beside their stored form. A member that does not parse
// is skipped.
func chatOwnScan(ctx context.Context, client *redis.Client, chatID int64) ([]chatOwnWord, []string, error) {
	members, err := client.ZRange(ctx, chatOwnKey(chatID), 0, -1).Result()
	if err != nil {
		return nil, nil, err
	}
	words := make([]chatOwnWord, 0, len(members))
	raws := make([]string, 0, len(members))
	for _, raw := range members {
		var w chatOwnWord
		if json.Unmarshal([]byte(raw), &w) != nil {
			continue
		}
		words, raws = append(words, w), append(raws, raw)
	}
	return words, raws, nil
}

// chatOwnWords returns the lines sent at sinceUnix or later, never older than two days, oldest first.
func chatOwnWords(ctx context.Context, client *redis.Client, chatID, sinceUnix int64) ([]chatOwnWord, error) {
	words, _, err := chatOwnScan(ctx, client, chatID)
	if err != nil {
		return nil, err
	}
	since := max(sinceUnix, time.Now().Add(-chatOwnTTL).Unix())
	kept := words[:0]
	for _, w := range words {
		if w.At >= since {
			kept = append(kept, w)
		}
	}
	return kept, nil
}

// chatTopicOwnWords is the topic's kept lines sent at sinceUnix or later while the chat writes a daily memory;
// none otherwise, and none when they cannot be read.
func chatTopicOwnWords(ctx context.Context, client *redis.Client, chatID, threadID, sinceUnix int64) []chatOwnWord {
	if client == nil || !chatDaysOn(ctx, chatID) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	words, err := chatOwnWords(ctx, client, chatID, sinceUnix)
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] the own lines could not be read: %s", chatRedisErrClass(err))
		return nil
	}
	return slices.DeleteFunc(words, func(w chatOwnWord) bool { return w.Thread != threadID })
}

// chatDropOwnWords removes the lines drop picks and reports how many went.
func chatDropOwnWords(ctx context.Context, client *redis.Client, chatID int64, drop func(chatOwnWord) bool) (int, error) {
	words, raws, err := chatOwnScan(ctx, client, chatID)
	if err != nil {
		return 0, err
	}
	var gone []any
	for i, w := range words {
		if drop(w) {
			gone = append(gone, raws[i])
		}
	}
	if len(gone) == 0 {
		return 0, nil
	}
	n, err := client.ZRem(ctx, chatOwnKey(chatID), gone...).Result()
	return int(n), err
}

// chatTakeBackOwnWords is chatDropOwnWords for a line that was taken back. It runs on its own bound,
// because the send or delete before it may have used up the caller's. The error is logged here; a caller that
// promised the lines are gone needs it too.
func chatTakeBackOwnWords(ctx context.Context, client *redis.Client, chatID int64, drop func(chatOwnWord) bool) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), chatRedisTimeout)
	defer cancel()
	_, err := chatDropOwnWords(ctx, client, chatID, drop)
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] an own line could not be dropped: %s", chatRedisErrClass(err))
	}
	return err
}

// chatWipeOwnWords removes every kept line of the chat.
func chatWipeOwnWords(ctx context.Context, client *redis.Client, chatID int64) error {
	return client.Del(ctx, chatOwnKey(chatID)).Err()
}
