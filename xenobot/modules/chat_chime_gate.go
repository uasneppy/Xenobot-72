package modules

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// The chime-in gate (Phase 37): the cheap, Redis-only decision that a message may start a chime-in job.
// It runs before any provider call and is deliberately strict: a chime-in is optional, so every doubt
// (no Redis, an error, a cap that cannot be read) means the bot stays quiet.

const (
	// chimeGapTTL ends a gap count that nobody keeps adding to, so a dead chat starts a fresh count.
	chimeGapTTL = 6 * time.Hour
	// chimeDayTTL outlives the local day it counts, so a chat in a far-ahead zone never loses its count early.
	chimeDayTTL = 48 * time.Hour
)

// chimeNow is the clock of the day counter, a variable only so a test can stop it.
var chimeNow = time.Now

// chimeProfile is one setting of the group owner's Rare, Sometimes and Often dial.
type chimeProfile struct {
	// minGap is how many member messages must pass after a chime-in before another is considered.
	minGap int
	// chancePct is the chance, in percent, that a message past the gap is considered.
	chancePct int
	// dailyCap is the most chime-ins a chat gets in one local day.
	dailyCap int
	// scoreBar is the lowest score (1 to 5) the model may give for its line to be posted.
	scoreBar int
	// chatCooldown and userCooldown are the quiet periods the gate starts when it passes.
	chatCooldown, userCooldown time.Duration
}

// chimeProfiles holds the three settings. Off has no profile: a chat that is Off never reaches the gate.
var chimeProfiles = map[int]chimeProfile{
	presence.ChimeModeRare:      {minGap: 40, chancePct: 8, dailyCap: 3, scoreBar: 5, chatCooldown: 90 * time.Minute, userCooldown: 60 * time.Minute},
	presence.ChimeModeSometimes: {minGap: 20, chancePct: 15, dailyCap: 8, scoreBar: 4, chatCooldown: 30 * time.Minute, userCooldown: 20 * time.Minute},
	presence.ChimeModeOften:     {minGap: 10, chancePct: 30, dailyCap: 20, scoreBar: 3, chatCooldown: 12 * time.Minute, userCooldown: 10 * time.Minute},
}

// chimeGateScript checks and updates four same-slot {<chatID>} keys in one step:
//   - KEYS[1]: the gap counter, KEYS[2]: the chat cooldown, KEYS[3]: the sender cooldown, KEYS[4]: the day counter.
//
// ARGV: [1] gap TTL secs, [2] minGap, [3] chat cooldown secs, [4] sender cooldown secs, [5] daily cap, [6] win (0 or 1).
// The gap is counted for every message; the day counter is only read here, never incremented (a chime-in is
// counted after it was sent, so a job that sends nothing never spends the day's allowance).
var chimeGateScript = redis.NewScript(`
local gap = redis.call('INCR', KEYS[1])
local gapTTL = tonumber(ARGV[1])
if gapTTL and gapTTL > 0 then
	redis.call('EXPIRE', KEYS[1], gapTTL)
end
if gap < (tonumber(ARGV[2]) or 1) then
	return 0
end
if redis.call('EXISTS', KEYS[2]) == 1 or redis.call('EXISTS', KEYS[3]) == 1 then
	return 0
end
local sent = tonumber(redis.call('GET', KEYS[4]) or '0') or 0
if sent >= (tonumber(ARGV[5]) or 0) then
	return 0
end
if tonumber(ARGV[6]) ~= 1 then
	return 0
end
if gapTTL and gapTTL > 0 then
	redis.call('SET', KEYS[1], '0', 'EX', gapTTL)
else
	redis.call('SET', KEYS[1], '0')
end
local chatCD = tonumber(ARGV[3])
if chatCD and chatCD > 0 then
	redis.call('SET', KEYS[2], '1', 'EX', chatCD)
end
local userCD = tonumber(ARGV[4])
if userCD and userCD > 0 then
	redis.call('SET', KEYS[3], '1', 'EX', userCD)
end
return 1
`)

// chimeTakeGate counts one member message and reports whether it may start a chime-in job: the gap has
// passed, neither the chat nor the sender is in cooldown, the day's cap is not reached and the chance roll
// (win, decided by the caller) was won. A pass resets the gap and starts both cooldowns. No client or any
// Redis error is a no.
func chimeTakeGate(client *redis.Client, chatID, userID int64, p chimeProfile, win int, day string) bool {
	if client == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	passed, err := chimeGateScript.Run(ctx, client, []string{
		presenceChimeGapKey(chatID),
		presenceChimeChatCooldownKey(chatID),
		presenceChimeUserCooldownKey(chatID, userID),
		presenceChimeDayKey(chatID, day),
	}, int(chimeGapTTL.Seconds()), p.minGap, int(p.chatCooldown.Seconds()), int(p.userCooldown.Seconds()), p.dailyCap, win).Int()
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chime] gate failed: %s", chatRedisErrClass(err))
		return false
	}
	return passed == 1
}

// chimeReleaseCooldowns gives both cooldowns back after a job that never posted (shed, capped, failed,
// silent, below the bar), because the gate starts them when it enqueues and a dropped job would otherwise
// still cost the chat its quiet period. The gap stays reset. Best effort, on its own context.
func chimeReleaseCooldowns(client *redis.Client, chatID, userID int64) {
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	if err := client.Del(ctx, presenceChimeChatCooldownKey(chatID), presenceChimeUserCooldownKey(chatID, userID)).Err(); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chime] cooldown release failed: %s", chatRedisErrClass(err))
	}
}

// chimeReleaseChatCooldown gives back the chat cooldown alone: a question job took it at fire time and
// never started a sender cooldown, so a sender's own cooldown is not its to delete.
func chimeReleaseChatCooldown(client *redis.Client, chatID int64) {
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	if err := client.Del(ctx, presenceChimeChatCooldownKey(chatID)).Err(); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chime] chat cooldown release failed: %s", chatRedisErrClass(err))
	}
}

// chimeTakeChatCooldown starts the chat-wide quiet period for a trigger that does not pass the gate (the
// unanswered-question timer) and reports whether it was free. No client or a Redis error is a no.
func chimeTakeChatCooldown(ctx context.Context, client *redis.Client, chatID int64, p chimeProfile) bool {
	if client == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	ok, err := client.SetNX(ctx, presenceChimeChatCooldownKey(chatID), "1", p.chatCooldown).Result()
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chime] chat cooldown failed: %s", chatRedisErrClass(err))
		return false
	}
	return ok
}

// chimeDoubleChatCooldownScript adds one cooldown (ARGV[1], milliseconds) to what is left of the chat's.
var chimeDoubleChatCooldownScript = redis.NewScript(`
redis.call('SET', KEYS[1], '1', 'PX', math.max(redis.call('PTTL', KEYS[1]), 0) + tonumber(ARGV[1]))
return 1
`)

// chimeDoubleChatCooldown makes a chime-in that was taken back cost a second chat cooldown.
func chimeDoubleChatCooldown(ctx context.Context, client *redis.Client, chatID int64, p chimeProfile) {
	if p.chatCooldown <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	if err := chimeDoubleChatCooldownScript.Run(ctx, client, []string{presenceChimeChatCooldownKey(chatID)}, p.chatCooldown.Milliseconds()).Err(); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chime] chat cooldown could not be extended: %s", chatRedisErrClass(err))
	}
}

// chimeCapReached reports whether the chat has had its day's allowance of chime-ins. A count that cannot
// be read counts as reached: the bot stays quiet when it cannot tell.
func chimeCapReached(ctx context.Context, client *redis.Client, chatID int64, p chimeProfile, day string) bool {
	if client == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	sent, err := client.Get(ctx, presenceChimeDayKey(chatID, day)).Int()
	switch {
	case err == redis.Nil:
		return p.dailyCap <= 0
	case err != nil:
		log.WithField("chat_id", chatID).Debugf("[Chime] day count failed: %s", chatRedisErrClass(err))
		return true
	}
	return sent >= p.dailyCap
}

// chimeCountSent counts one chime-in that was posted against the chat's day. Best effort.
func chimeCountSent(ctx context.Context, client *redis.Client, chatID int64, day string) {
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	key := presenceChimeDayKey(chatID, day)
	pipe := client.TxPipeline()
	pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, chimeDayTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chime] day count write failed: %s", chatRedisErrClass(err))
	}
}

// chimeDayOf is the chat's local day as yyyymmdd, in the zone its times are shown in, so a daily cap rolls
// over at the group's own midnight.
func chimeDayOf(ctx context.Context, chatID int64) string {
	return chimeNow().In(chatClock(ctx, chatID)).Format("20060102")
}

// chimeVisionCooldown is the conservative per-chat quiet period after a vision chime-in.
var chimeVisionCooldown = 10 * time.Minute

// chimeHasVisionCooldown reports whether the chat's vision chime cooldown is active (failing closed on error).
func chimeHasVisionCooldown(client *redis.Client, chatID int64) bool {
	if chimeVisionCooldown <= 0 {
		return false
	}
	if client == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	n, err := client.Exists(ctx, presenceChimeVisionCooldownKey(chatID)).Result()
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chime] vision cooldown check failed: %s", chatRedisErrClass(err))
		return true
	}
	return n > 0
}

// chimeTakeVisionCooldown claims the per-chat vision chime cooldown across replicas.
func chimeTakeVisionCooldown(ctx context.Context, client *redis.Client, chatID int64) bool {
	if chimeVisionCooldown <= 0 {
		return true
	}
	if client == nil {
		return false
	}
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	won, err := client.SetNX(rCtx, presenceChimeVisionCooldownKey(chatID), "1", chimeVisionCooldown).Result()
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chime] vision cooldown claim failed: %s", chatRedisErrClass(err))
		return false
	}
	return won
}

// chimeReleaseVisionCooldown gives back the per-chat vision chime cooldown when a vision job never posts.
func chimeReleaseVisionCooldown(client *redis.Client, chatID int64) {
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	if err := client.Del(ctx, presenceChimeVisionCooldownKey(chatID)).Err(); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chime] vision cooldown release failed: %s", chatRedisErrClass(err))
	}
}

// chimeTopicHit reports whether text mentions one of the group's chime topics as a whole word or phrase,
// in any letter case (the reaction keyword matcher's own boundary rule, so "cat" is not "category").
func chimeTopicHit(text string, topics []string) bool {
	for _, topic := range topics {
		if matchStaticReactionKeyword(text, topic, true) {
			return true
		}
	}
	return false
}

// chimeMatchedTopics returns the configured chime topics matched by text.
func chimeMatchedTopics(text string, topics []string) []string {
	if text == "" || len(topics) == 0 {
		return nil
	}
	var matched []string
	for _, topic := range topics {
		if matchStaticReactionKeyword(text, topic, true) {
			matched = append(matched, topic)
		}
	}
	return matched
}
