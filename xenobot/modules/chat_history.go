package modules

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// A group's conversation memory, all in Redis (xenobot:chat:*), outside the xenobot:cache: prefix so
// CLEAR_CACHE_ON_STARTUP keeps it, and deleted when the owner turns conversations off
// (applyChatEnabled). It holds only what was addressed to the bot and the bot's own replies: the
// transcript keeps the newest 12 lines per topic for 2 hours, the set of the feature's message IDs
// the newest 200 for 24 hours. A line holds its author's user ID, only to tell two people of one name apart and for
// /forgetme; no provider ever gets it. No username is stored.

const (
	// chatRedisTimeout bounds one Redis round trip of the conversation feature.
	chatRedisTimeout = 500 * time.Millisecond
	// chatHistoryMax is how many lines the transcript keeps.
	chatHistoryMax = 12
	// chatHistoryTTL is how long the transcript lives after its last line.
	chatHistoryTTL = 2 * time.Hour
	// chatHistoryThreadsTTL is how long the tracked topic-ID set lives, outliving 2h topic keys.
	chatHistoryThreadsTTL = chatHistoryTTL + time.Hour
	// chatHistoryTextRunes is how much of a line's text the transcript keeps.
	chatHistoryTextRunes = 600
	// chatMineMax is how many of the feature's message IDs a chat keeps.
	chatMineMax = 200
	// chatMineTTL is how long the ID set lives after the last reply.
	chatMineTTL = 24 * time.Hour
	// chatLineTTL is how long a line of the companion can be taken back with a 👎.
	chatLineTTL = 24 * time.Hour
)

// chatHistoryEntry is one line of the transcript, stored as compact JSON.
type chatHistoryEntry struct {
	// Role is "u" for a member's message and "b" for the bot's reply.
	Role string `json:"r"`
	// UserID and Name are the member's (zero and empty for the bot).
	UserID int64  `json:"u,omitempty"`
	Name   string `json:"n,omitempty"`
	Text   string `json:"t"`
	// MessageID is the Telegram message ID of the line, the last one when a member wrote it in several messages.
	MessageID int64 `json:"m"`
	// Joined is the IDs of those earlier messages, so each of them is known as shown and as forgettable.
	Joined []int64 `json:"j,omitempty"`
	// ReplyTo is the message the line replies to, 0 for none.
	ReplyTo int64 `json:"q,omitempty"`
	At      int64 `json:"at"`
}

// messageIDs is every message the line holds.
func (e chatHistoryEntry) messageIDs() []int64 { return append(slices.Clone(e.Joined), e.MessageID) }

// chatReadHistory returns the chat's recent General conversation, oldest first. A Redis error or an
// entry that does not parse is left out: the reply then has less context, never none.
func chatReadHistory(ctx context.Context, client *redis.Client, chatID int64) []chatprompt.Turn {
	return chatReadHistoryThread(ctx, client, chatID, 0)
}

// chatReadHistoryThread returns a topic's recent conversation, oldest first.
func chatReadHistoryThread(ctx context.Context, client *redis.Client, chatID, threadID int64) []chatprompt.Turn {
	turns, _ := chatReadHistoryWithIDsThread(ctx, client, chatID, threadID)
	return turns
}

// chatReadHistoryWithIDs returns the chat's recent General conversation oldest first together with
// the set of decoded MessageIDs (> 0).
func chatReadHistoryWithIDs(ctx context.Context, client *redis.Client, chatID int64) ([]chatprompt.Turn, map[int64]bool) {
	return chatReadHistoryWithIDsThread(ctx, client, chatID, 0)
}

// chatReadHistoryWithIDsThread returns a topic's recent conversation oldest first together with the
// set of decoded MessageIDs (> 0).
func chatReadHistoryWithIDsThread(ctx context.Context, client *redis.Client, chatID, threadID int64) ([]chatprompt.Turn, map[int64]bool) {
	entries, ids, _ := chatReadHistoryDetailedThread(ctx, client, chatID, threadID)
	return chatHistoryTurns(entries), ids
}

// chatHistoryTurns is the entries as plain turns.
func chatHistoryTurns(entries []chatHistoryEntry) []chatprompt.Turn {
	turns := make([]chatprompt.Turn, 0, len(entries))
	for _, entry := range entries {
		turns = append(turns, chatprompt.Turn{Name: entry.Name, Text: entry.Text, Bot: entry.Role == "b"})
	}
	return turns
}

// chatReadHistoryDetailedThread returns the transcript entries of a topic that a prompt may show, oldest first.
// ids holds every decoded message ID, those of the left-out lines included. rebooted holds the bot's turns that
// /reboot hides: they never reach a prompt, only the repetition guard.
func chatReadHistoryDetailedThread(ctx context.Context, client *redis.Client, chatID, threadID int64) (shown []chatHistoryEntry, ids map[int64]bool, rebooted []chatprompt.Turn) {
	entries, cut, ok := chatLoadTranscript(ctx, client, chatID, threadID)
	if !ok {
		return nil, nil, nil
	}
	shown = make([]chatHistoryEntry, 0, len(entries))
	ids = make(map[int64]bool, len(entries))
	for _, entry := range entries {
		for _, id := range entry.messageIDs() {
			if id > 0 {
				ids[id] = true
			}
		}
		switch {
		case chatHistoryEntryIsDraft(entry):
		case chatRebootHides(entry, cut):
			rebooted = append(rebooted, chatHistoryTurns([]chatHistoryEntry{entry})...)
		default:
			shown = append(shown, entry)
		}
	}
	return shown, ids, rebooted
}

// chatLoadTranscript reads a topic's decoded entries, oldest first, and its /reboot cut-off (0 for none).
// A Redis error, of either read, is not ok; an entry that does not parse is left out.
func chatLoadTranscript(ctx context.Context, client *redis.Client, chatID, threadID int64) (entries []chatHistoryEntry, cut int64, ok bool) {
	if client == nil {
		return nil, 0, false
	}
	ctx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	var list *redis.StringSliceCmd
	var note *redis.StringCmd
	// Pipelined returns the first command error (redis.Nil for no note); each command's own result counts.
	_, _ = client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		list = pipe.LRange(ctx, chatHistoryThreadKey(chatID, threadID), 0, chatHistoryMax-1)
		note = pipe.Get(ctx, chatRebootKey(chatID, threadID))
		return nil
	})
	raw, err := list.Result()
	if err != nil {
		return nil, 0, false
	}
	if cut, err = note.Int64(); err != nil && !errors.Is(err, redis.Nil) {
		return nil, 0, false
	}
	entries = make([]chatHistoryEntry, 0, len(raw))
	// The list is newest first; the prompt wants oldest first.
	for i := len(raw) - 1; i >= 0; i-- {
		var entry chatHistoryEntry
		if json.Unmarshal([]byte(raw[i]), &entry) == nil {
			entries = append(entries, entry)
		}
	}
	return entries, cut, true
}

// chatRebootHides reports whether /reboot left this turn behind: a bot turn up to the cut-off. An old entry
// with no message ID counts as before it.
func chatRebootHides(entry chatHistoryEntry, cut int64) bool {
	return cut > 0 && entry.Role == "b" && entry.MessageID <= cut
}

// chatReadHistoryEntries returns the chat's General transcript entries, oldest first, with their
// roles and message IDs.
func chatReadHistoryEntries(ctx context.Context, client *redis.Client, chatID int64) []chatHistoryEntry {
	return chatReadHistoryEntriesThread(ctx, client, chatID, 0)
}

// chatReadHistoryEntriesThread returns a topic's transcript entries, oldest first, with their roles
// and message IDs. A Redis error or an entry that does not parse is left out.
func chatReadHistoryEntriesThread(ctx context.Context, client *redis.Client, chatID, threadID int64) []chatHistoryEntry {
	entries, _, _ := chatReadHistoryDetailedThread(ctx, client, chatID, threadID)
	return entries
}

// chatHistoryEntryIsDraft reports whether a transcript entry is one of the bot's own replies that holds a
// leaked planning draft, stored before the reply channel and the wider leak filter existed. Shown again as
// the bot's earlier turn it teaches the next reply to plan in the open, so the readers leave it out. Only
// the bot's turns are judged: a member who quotes planning words is never dropped.
func chatHistoryEntryIsDraft(entry chatHistoryEntry) bool {
	return entry.Role == "b" && chatDraftShown(entry.Text)
}

// chatRecordExchange stores one answered General exchange in the transcript and reply ID set.
func chatRecordExchange(client *redis.Client, chatID int64, member chatHistoryEntry, reply chatHistoryEntry) error {
	return chatRecordExchangeThread(client, chatID, 0, member, reply)
}

// chatRecordExchangeAttempts is how often chatRecordExchangeThread tries its transaction when an /aiforget
// tombstone is written in the middle of one.
const chatRecordExchangeAttempts = 3

// chatRecordExchangeThread stores one answered exchange in the topic-scoped transcript and the
// reply's message ID in the set of the feature's own messages, in one transaction. A member's line
// with a message that carries an /aiforget tombstone, or sent before its author's /forgetme, is left out and
// only the bot's line is stored, which is what those commands leave of an exchange recorded before them: the
// job read the member's text before the command ran, and must not put it back. The marks are watched, so one
// written between the read and the write fails the transaction and the read is made again; a mark that cannot
// be read stores nothing.
func chatRecordExchangeThread(client *redis.Client, chatID, threadID int64, member chatHistoryEntry, reply chatHistoryEntry) error {
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	member.Role, reply.Role = "u", "b"
	member.Text = chatprompt.Clean(member.Text, chatHistoryTextRunes)
	reply.Text = chatprompt.Clean(reply.Text, chatHistoryTextRunes)
	reply.Name = ""
	memberJSON, err := json.Marshal(member)
	if err != nil {
		return err
	}
	replyJSON, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	historyKey := chatHistoryThreadKey(chatID, threadID)
	marks := chatForgetMarks(chatID, member)
	record := func(tx *redis.Tx) error {
		forgotten, readErr := chatLineForgotten(ctx, tx, marks, member.At)
		if readErr != nil {
			return readErr
		}
		_, writeErr := tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			if forgotten {
				pipe.LPush(ctx, historyKey, replyJSON)
			} else {
				pipe.LPush(ctx, historyKey, memberJSON, replyJSON)
			}
			pipe.LTrim(ctx, historyKey, 0, chatHistoryMax-1)
			pipe.Expire(ctx, historyKey, chatHistoryTTL)
			// The /reboot note is renewed with the transcript, so it never ends before the old bot turns.
			pipe.Expire(ctx, chatRebootKey(chatID, threadID), chatHistoryTTL)
			if threadID > 0 {
				threadsKey := chatHistoryThreadsKey(chatID)
				pipe.SAdd(ctx, threadsKey, strconv.FormatInt(threadID, 10))
				pipe.Expire(ctx, threadsKey, chatHistoryThreadsTTL)
			}
			chatRememberOwnPipe(ctx, pipe, chatID, reply.MessageID)
			return nil
		})
		return writeErr
	}
	for attempt := 1; ; attempt++ {
		err = client.Watch(ctx, record, marks...)
		if !errors.Is(err, redis.TxFailedErr) || attempt >= chatRecordExchangeAttempts {
			return err
		}
	}
}

// chatForgetMarks is the keys that say a member's line was forgotten: the tombstones of its messages, and last the
// forget marker of its author. A message with no ID has nothing a tombstone could name.
func chatForgetMarks(chatID int64, member chatHistoryEntry) []string {
	var marks []string
	for _, id := range member.messageIDs() {
		if id > 0 {
			marks = append(marks, chatAIForgetKey(chatID, id))
		}
	}
	return append(marks, chatForgetKey(chatID, member.UserID))
}

// chatLineForgotten reads those keys for a line written at sentAt (0 when unknown: any marker counts).
func chatLineForgotten(ctx context.Context, tx redis.Cmdable, marks []string, sentAt int64) (bool, error) {
	tombstones, marker := marks[:len(marks)-1], marks[len(marks)-1]
	if len(tombstones) > 0 {
		if found, err := tx.Exists(ctx, tombstones...).Result(); err != nil || found > 0 {
			return found > 0, err
		}
	}
	at, err := tx.Get(ctx, marker).Int64()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	return at >= sentAt, err
}

// chatRecordBotTurn atomically records a standalone companion bot message in :mine and, when its
// cleaned, lexguard-safe text is non-empty, appends it as a bot turn in the topic's transcript.
func chatRecordBotTurn(client *redis.Client, chatID, threadID int64, reply chatHistoryEntry) error {
	if client == nil || reply.MessageID <= 0 {
		return nil
	}
	reply.Role = "b"
	reply.Name = ""
	reply.Text = chatprompt.Clean(reply.Text, chatHistoryTextRunes)
	if reply.Text != "" && lexguard.Check(reply.Text).Blocked {
		reply.Text = ""
	}
	var replyJSON []byte
	if reply.Text != "" {
		var err error
		replyJSON, err = json.Marshal(reply)
		if err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	historyKey := chatHistoryThreadKey(chatID, threadID)
	_, err := client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		chatRememberOwnPipe(ctx, pipe, chatID, reply.MessageID)
		if len(replyJSON) > 0 {
			pipe.LPush(ctx, historyKey, replyJSON)
			pipe.LTrim(ctx, historyKey, 0, chatHistoryMax-1)
			pipe.Expire(ctx, historyKey, chatHistoryTTL)
			// The /reboot note is renewed with the transcript, so it never ends before the old bot turns.
			pipe.Expire(ctx, chatRebootKey(chatID, threadID), chatHistoryTTL)
			if threadID > 0 {
				threadsKey := chatHistoryThreadsKey(chatID)
				pipe.SAdd(ctx, threadsKey, strconv.FormatInt(threadID, 10))
				pipe.Expire(ctx, threadsKey, chatHistoryThreadsTTL)
			}
		}
		return nil
	})
	return err
}

// chatRememberReboot stores a topic's /reboot cut-off for as long as a transcript lives; every later write of
// the transcript renews it. The topic joins the tracked set, so wiping the transcripts finds the note.
func chatRememberReboot(ctx context.Context, client *redis.Client, chatID, threadID, messageID int64) error {
	ctx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	_, err := client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.Set(ctx, chatRebootKey(chatID, threadID), messageID, chatHistoryTTL)
		if threadID > 0 {
			threadsKey := chatHistoryThreadsKey(chatID)
			pipe.SAdd(ctx, threadsKey, strconv.FormatInt(threadID, 10))
			pipe.Expire(ctx, threadsKey, chatHistoryThreadsTTL)
		}
		return nil
	})
	return err
}

// chatRememberOwn records a message the feature sent that is not an answered exchange (the canned
// refusal, /referendum poll, or group brief), so a reply to it is still an address.
func chatRememberOwn(client *redis.Client, chatID, messageID int64) error {
	if client == nil || messageID <= 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	_, err := client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		chatRememberOwnPipe(ctx, pipe, chatID, messageID)
		return nil
	})
	return err
}

// chatRememberRelay records a message the feature sent that only relays a member's own text (a 🤓
// translation): it joins the feature's own messages, so a reply to it is still an address, and it is
// also marked in the relay set, so a later quote shows it as member text and never as the bot's own words.
func chatRememberRelay(client *redis.Client, chatID, messageID int64) error {
	if client == nil || messageID <= 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	relayKey := chatRelayKey(chatID)
	_, err := client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		chatRememberOwnPipe(ctx, pipe, chatID, messageID)
		pipe.ZAdd(ctx, relayKey, redis.Z{Score: float64(messageID), Member: strconv.FormatInt(messageID, 10)})
		pipe.ZRemRangeByRank(ctx, relayKey, 0, -chatMineMax-1)
		pipe.Expire(ctx, relayKey, chatMineTTL)
		return nil
	})
	return err
}

// chatOwnMessageKind reports whether messageID is one the conversation feature sent in the chat and,
// when it is, whether it only relays a member's text. A Redis error is "not its own", and so is a
// message whose relay status cannot be read: the kind is unknown, so nothing of it is quoted rather
// than a member's text being shown in the bot's own voice (WR-04).
func chatOwnMessageKind(client *redis.Client, chatID, messageID int64) (own, relay bool) {
	if client == nil || messageID <= 0 {
		return false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	member := strconv.FormatInt(messageID, 10)
	var mine, rel *redis.FloatCmd
	// Pipelined returns the first command error (redis.Nil for a missing member); each command's own
	// result is what counts here.
	_, _ = client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		mine = pipe.ZScore(ctx, chatMineKey(chatID), member)
		rel = pipe.ZScore(ctx, chatRelayKey(chatID), member)
		return nil
	})
	if mine.Err() != nil {
		return false, false
	}
	switch err := rel.Err(); {
	case err == nil:
		return true, true
	case errors.Is(err, redis.Nil):
		return true, false
	default:
		return false, false
	}
}

// chatRememberOwnPipe adds a message ID to the sorted set of the feature's messages, scored by the
// ID (Telegram's IDs grow within a chat), keeps the newest chatMineMax and renews the expiry. It also
// renews the expiry of the relay subset (EXPIRE on a missing key does nothing; both keys share the
// chat's hash slot), so the relay set lives exactly as long as :mine and an ID can never outlive its
// relay mark (WR-04).
func chatRememberOwnPipe(ctx context.Context, pipe redis.Pipeliner, chatID, messageID int64) {
	key := chatMineKey(chatID)
	pipe.ZAdd(ctx, key, redis.Z{Score: float64(messageID), Member: strconv.FormatInt(messageID, 10)})
	pipe.ZRemRangeByRank(ctx, key, 0, -chatMineMax-1)
	pipe.Expire(ctx, key, chatMineTTL)
	pipe.Expire(ctx, chatRelayKey(chatID), chatMineTTL)
}

// chatOwnLine is one message the companion said in its own voice: whom it answered (0 for nobody) and whether it was a
// chime-in. A 👎 of that person or of an administrator takes the message back (presenceRetractLine). Briefs, verdicts,
// polls, translations, what /remember and /quiet answer and moderation notices are never remembered as one.
type chatOwnLine struct {
	UserID int64 `json:"u,omitempty"`
	Chime  bool  `json:"c,omitempty"`
}

// chatRememberLine keeps what a 👎 needs to know about a line that was just sent. Best effort: without it the line
// merely stays.
func chatRememberLine(client *redis.Client, chatID int64, sent *gotgbot.Message, line chatOwnLine) {
	if client == nil || sent == nil || sent.MessageId <= 0 {
		return
	}
	raw, err := json.Marshal(line)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
		defer cancel()
		err = client.Set(ctx, chatLineKey(chatID, sent.MessageId), raw, chatLineTTL).Err()
	}
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] a line could not be remembered for a 👎: %s", chatRedisErrClass(err))
	}
}

// chatIsLine reports whether a message is a line kept by chatRememberLine.
func chatIsLine(client *redis.Client, chatID, messageID int64) bool {
	if client == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	n, err := client.Exists(ctx, chatLineKey(chatID, messageID)).Result()
	return err == nil && n > 0
}

// chatLineKey holds one chatOwnLine.
func chatLineKey(chatID, messageID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:line:" + strconv.FormatInt(messageID, 10)
}
