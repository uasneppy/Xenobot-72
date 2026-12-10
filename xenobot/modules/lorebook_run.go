package modules

import (
	"context"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

const lorebookTimingTTL = 24 * time.Hour

// lorebookGetFor reads a group's lorebook through its skipLocal cache; a variable only for tests.
var lorebookGetFor = lorebook.Get

func lorebookCounterKey(chatID, threadID int64) string {
	return fmt.Sprintf("xenobot:presence:{%d}:lb:n:%d", chatID, threadID)
}

func lorebookTimingKey(chatID, threadID int64) string {
	return fmt.Sprintf("xenobot:presence:{%d}:lb:%d", chatID, threadID)
}

// lorebookCountMessage increments the thread's message counter only when the group is not a Staff Group
// and its cached lorebook has at least one enabled timed entry. Direct callers pay one memo-free staff lookup;
// the watcher calls lorebookCountChatMessage after checking presenceIsStaffGroupMemo.
func lorebookCountMessage(ctx context.Context, client *redis.Client, chatID, threadID int64) {
	if chatID == 0 || client == nil || presenceIsStaffGroup(chatID) {
		return
	}
	lorebookCountChatMessage(ctx, client, chatID, threadID)
}

func lorebookCountChatMessage(ctx context.Context, client *redis.Client, chatID, threadID int64) {
	if chatID == 0 || client == nil {
		return
	}
	readCtx, cancel := context.WithTimeout(ctx, chatLoreReadTimeout)
	book, err := lorebookGetFor(readCtx, chatID)
	cancel()
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Lorebook] timed check could not read book")
		return
	}
	if !book.HasTimed {
		return
	}
	key := lorebookCounterKey(chatID, threadID)
	wCtx, wCancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer wCancel()
	pipe := client.TxPipeline()
	pipe.Incr(wCtx, key)
	pipe.Expire(wCtx, key, lorebookTimingTTL)
	if _, err := pipe.Exec(wCtx); err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "thread_id": threadID}).
			Debugf("[Lorebook] counter increment failed: %s", chatRedisErrClass(err))
	}
}

// lorebookFor returns enabled always-on entries and keyword/sticky hits for one reply or chime-in turn.
// Returns nil, nil in a Staff Group, on a read error, or when the book has no entries.
func lorebookFor(ctx context.Context, client *redis.Client, chatID, threadID int64, scan lorebookScan) (always, hits []chatprompt.LorebookItem) {
	if chatID == 0 || presenceIsStaffGroup(chatID) {
		return nil, nil
	}
	return lorebookForChat(ctx, client, chatID, threadID, scan)
}

func lorebookForChat(ctx context.Context, client *redis.Client, chatID, threadID int64, scan lorebookScan) (always, hits []chatprompt.LorebookItem) {
	if chatID == 0 {
		return nil, nil
	}
	readCtx, cancel := context.WithTimeout(ctx, chatLoreReadTimeout)
	book, err := lorebookGetFor(readCtx, chatID)
	cancel()
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Lorebook] read failed")
		return nil, nil
	}
	if len(book.Entries) == 0 {
		return nil, nil
	}

	var timing lorebookTiming
	saveTiming := false
	if book.HasTimed && client != nil {
		loaded, ok := lorebookLoadTiming(ctx, client, chatID, threadID)
		if ok {
			timing = loaded
			saveTiming = true
		}
	}

	alwaysEntries, hitEntries, next := lorebookMatch(book.Entries, scan, timing, chatReactRoll)
	if saveTiming && !lorebookTimingEqual(timing, next) {
		lorebookSaveTiming(ctx, client, chatID, threadID, next)
	}
	return lorebookPromptItems(alwaysEntries), lorebookPromptItems(hitEntries)
}

func lorebookLoadTiming(ctx context.Context, client *redis.Client, chatID, threadID int64) (lorebookTiming, bool) {
	t := lorebookTiming{
		Until: map[int64]int64{},
		Cool:  map[int64]int64{},
		Base:  map[int64]string{},
	}
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()

	counter, err := client.Get(rCtx, lorebookCounterKey(chatID, threadID)).Int64()
	if err != nil && err != redis.Nil {
		log.WithFields(log.Fields{"chat_id": chatID, "thread_id": threadID}).
			Debugf("[Lorebook] counter read failed: %s", chatRedisErrClass(err))
		return lorebookTiming{}, false
	}
	t.Counter = counter

	raw, err := client.HGetAll(rCtx, lorebookTimingKey(chatID, threadID)).Result()
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "thread_id": threadID}).
			Debugf("[Lorebook] timing read failed: %s", chatRedisErrClass(err))
		return lorebookTiming{}, false
	}
	for k, v := range raw {
		kind, idStr, found := strings.Cut(k, ":")
		if !found {
			continue
		}
		id, parseErr := strconv.ParseInt(idStr, 10, 64)
		if parseErr != nil || id <= 0 {
			continue
		}
		switch kind {
		case "u":
			if n, nErr := strconv.ParseInt(v, 10, 64); nErr == nil {
				t.Until[id] = n
			}
		case "c":
			if n, nErr := strconv.ParseInt(v, 10, 64); nErr == nil {
				t.Cool[id] = n
			}
		case "b":
			t.Base[id] = v
		}
	}
	return t, true
}

func lorebookSaveTiming(ctx context.Context, client *redis.Client, chatID, threadID int64, t lorebookTiming) {
	fields := make(map[string]any, len(t.Until)+len(t.Cool)+len(t.Base))
	for id, u := range t.Until {
		fields["u:"+strconv.FormatInt(id, 10)] = strconv.FormatInt(u, 10)
	}
	for id, c := range t.Cool {
		fields["c:"+strconv.FormatInt(id, 10)] = strconv.FormatInt(c, 10)
	}
	for id, b := range t.Base {
		fields["b:"+strconv.FormatInt(id, 10)] = b
	}

	key := lorebookTimingKey(chatID, threadID)
	wCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	pipe := client.TxPipeline()
	pipe.Del(wCtx, key)
	if len(fields) > 0 {
		pipe.HSet(wCtx, key, fields)
		pipe.Expire(wCtx, key, lorebookTimingTTL)
	}
	if _, err := pipe.Exec(wCtx); err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "thread_id": threadID}).
			Debugf("[Lorebook] timing write failed: %s", chatRedisErrClass(err))
	}
}

func lorebookTimingEqual(a, b lorebookTiming) bool {
	return maps.Equal(a.Until, b.Until) && maps.Equal(a.Cool, b.Cool) && maps.Equal(a.Base, b.Base)
}

func lorebookPromptItems(entries []lorebook.Entry) []chatprompt.LorebookItem {
	if len(entries) == 0 {
		return nil
	}
	out := make([]chatprompt.LorebookItem, len(entries))
	for i, e := range entries {
		out[i] = chatprompt.LorebookItem{Title: e.Title, Content: e.Content}
	}
	return out
}

func lorebookScanTurns(turns []chatprompt.Turn) []string {
	if len(turns) == 0 {
		return nil
	}
	start := max(0, len(turns)-lorebookScanMaxTurns)
	out := make([]string, 0, len(turns)-start)
	for _, t := range turns[start:] {
		out = append(out, t.Text)
	}
	return out
}
