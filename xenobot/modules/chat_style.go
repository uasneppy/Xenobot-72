package modules

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// Group voice (Phase 37): the tone, the character card and the style line of a group, which shape the
// dynamic block of the bot's own lines. The style is plain statistics of the group's message log (length,
// casing, punctuation, emoji), never text, so no second model call and nothing member-written reaches the
// prompt through it.

const (
	// chatStyleScanLimit is how many recent entries of a thread the style statistics are drawn from.
	chatStyleScanLimit = 120
	// chatStyleCacheTTL is how long a computed style is reused.
	chatStyleCacheTTL = 30 * time.Minute
)

// chatVoice is what a group's settings add to the dynamic block of a request. Style is the chime-in line
// (length, casing, emoji) and ReplyStyle the conversation reply's (a lean on length in sentences only,
// chatprompt.ReplyStyleLine), both drawn from one read of the group's statistics.
type chatVoice struct {
	Tone       int
	Card       string
	Style      string
	ReplyStyle string
}

// chatVoiceOf reads the group's tone, card and (when voice matching is on and the owner's Message log
// is on) style lines. Any read error is the zero voice: the request is then exactly today's.
func chatVoiceOf(ctx context.Context, chatID, threadID int64) chatVoice {
	readCtx, cancel := context.WithTimeout(ctx, chatWatchTimeout)
	defer cancel()
	pres, err := presenceSettingsGet(readCtx, chatID)
	return chatVoiceFrom(readCtx, ctx, chatID, threadID, pres, err)
}

// chatVoiceOfJob is chatVoiceOf for a conversation job: it reuses the job's presence read when the job made one
// (chatJobPresence), so an answered message costs the reads it cost before the answer-in-kind branch existed.
func chatVoiceOfJob(ctx context.Context, job chatJob) chatVoice {
	if job.pres == nil {
		return chatVoiceOf(ctx, job.chatID, job.threadID)
	}
	readCtx, cancel := context.WithTimeout(ctx, chatWatchTimeout)
	defer cancel()
	return chatVoiceFrom(readCtx, ctx, job.chatID, job.threadID, job.pres.settings, job.pres.err)
}

// chatVoiceFrom is the voice of settings already read (err is the read's error): readCtx bounds the setting read of
// voice matching and ctx the style statistics.
func chatVoiceFrom(readCtx, ctx context.Context, chatID, threadID int64, pres presence.Settings, err error) chatVoice {
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] the group's voice could not be read, using the default")
		return chatVoice{}
	}
	voice := chatVoice{Tone: pres.Tone, Card: pres.CharacterCard}
	if pres.VoiceMatch {
		if conv, err := chatSettingsLookup(readCtx, chatID); err == nil && conv.Enabled && conv.LogEnabled {
			stats := chatStyleStats(ctx, chatRedisClient(), chatID, threadID)
			voice.Style, voice.ReplyStyle = chatprompt.StyleLine(stats), chatprompt.ReplyStyleLine(stats)
		}
	}
	return voice
}

// chatStyleLine returns the group's chime-in style line for one thread, or "" when there are too few logged
// messages to judge from, there is no Redis or any Redis call fails.
func chatStyleLine(ctx context.Context, client *redis.Client, chatID, threadID int64) string {
	return chatprompt.StyleLine(chatStyleStats(ctx, client, chatID, threadID))
}

// chatStyleStats returns the group's style statistics for one thread, the zero value when there are too few
// logged messages to judge from, there is no Redis or any Redis call fails. Judged statistics are cached for
// chatStyleCacheTTL under the thread's own key; a sample too small is not, so a line appears as soon as the
// 40th message is logged.
func chatStyleStats(ctx context.Context, client *redis.Client, chatID, threadID int64) chatprompt.StyleStats {
	if client == nil {
		return chatprompt.StyleStats{}
	}
	key := presenceStyleKey(chatID, threadID)
	getCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	cached, err := client.Get(getCtx, key).Result()
	cancel()
	if err == nil {
		var stats chatprompt.StyleStats
		if json.Unmarshal([]byte(cached), &stats) == nil {
			return stats
		}
	} else if err != redis.Nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] the style cache could not be read: %s", chatRedisErrClass(err))
		return chatprompt.StyleStats{}
	}
	entries, err := chatLogRecentThreadWithin(ctx, client, chatID, threadID, math.MaxInt64, chatStyleScanLimit, 0)
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] the log could not be read for the style: %s", chatRedisErrClass(err))
		return chatprompt.StyleStats{}
	}
	stats := chatStyleStatsOf(entries)
	if chatprompt.StyleLine(stats) == "" {
		return chatprompt.StyleStats{}
	}
	if raw, err := json.Marshal(stats); err == nil {
		setCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
		if err := client.Set(setCtx, key, raw, chatStyleCacheTTL).Err(); err != nil {
			log.WithField("chat_id", chatID).Debugf("[Chat] the style could not be cached: %s", chatRedisErrClass(err))
		}
		cancel()
	}
	return stats
}

// chatStyleStatsOf computes the style statistics of log entries. Only entries with text of the group's own
// count, not what was forwarded; the lowercase share is taken over the texts that hold a letter.
func chatStyleStatsOf(entries []chatLogEntry) chatprompt.StyleStats {
	var lengths []int
	var lettered, lower, punct, emoji int
	for _, e := range entries {
		text := strings.TrimSpace(e.Text)
		if text == "" || e.Forwarded {
			continue
		}
		lengths = append(lengths, utf8.RuneCountInString(text))
		if first, ok := firstLetter(text); ok {
			lettered++
			if unicode.IsLower(first) {
				lower++
			}
		}
		if last, _ := utf8.DecodeLastRuneInString(text); strings.ContainsRune(".!?…", last) {
			punct++
		}
		if hasEmoji(text) {
			emoji++
		}
	}
	if len(lengths) == 0 {
		return chatprompt.StyleStats{}
	}
	slices.Sort(lengths)
	stats := chatprompt.StyleStats{
		Entries:     len(lengths),
		MedianRunes: lengths[len(lengths)/2],
		PunctShare:  float64(punct) / float64(len(lengths)),
		EmojiShare:  float64(emoji) / float64(len(lengths)),
	}
	if lettered > 0 {
		stats.LowerShare = float64(lower) / float64(lettered)
	}
	return stats
}

func firstLetter(s string) (rune, bool) {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return r, true
		}
	}
	return 0, false
}

// hasEmoji reports whether s holds a pictograph: a symbol-other rune or one of the emoji blocks.
func hasEmoji(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.So, r) || (r >= 0x1F300 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) {
			return true
		}
	}
	return false
}
