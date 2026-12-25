package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

const (
	defaultPacerInterval   = 100 * time.Millisecond
	defaultPacerMaxRetries = 3
	defaultPacerMaxWait    = 60 * time.Second
	// pacerRedisTimeout bounds one reservation or block write, so a dead Redis
	// costs a fallback to the local interval and not a stalled run.
	pacerRedisTimeout = 2 * time.Second
	// pacerKeySlackMs keeps the slot key alive a little past the slot it records.
	pacerKeySlackMs = 1000
	// pacerWarnEvery limits the Redis-down warning to one per pacer per interval.
	pacerWarnEvery = time.Minute
	// pacerRedisBackoff is how long the pacer stays on its local interval after a
	// Redis failure, so an outage does not add a dial timeout to every call.
	pacerRedisBackoff = 5 * time.Second
)

// A 429 answered to a call about one chat holds back that chat only. When
// pacerFleetChats different chats draw one within pacerFleetWindow the limit is taken
// to be the bot's own, and every call is held for at most pacerFleetBlockUnits seconds.
// The cap keeps an owner of many groups from stalling everybody: a limit that is really
// the bot's own draws new 429s, which raise the block again.
const (
	pacerFleetChats      = 5
	pacerFleetWindow     = 10 * time.Second
	pacerFleetBlockUnits = 5
	// pacerLocalChatsPrune is how many remembered chats start a sweep of the ended ones.
	pacerLocalChatsPrune = 256
)

// pacerMaxRetryAfterSeconds clamps Telegram's retry_after to one day before it is
// multiplied by RetryAfterUnit, so an absurd value cannot overflow time.Duration
// into a negative or garbage block.
const pacerMaxRetryAfterSeconds = 86400

// TelegramPacerOptions tunes a TelegramPacer. Zero values take the defaults:
// 100 ms between calls, 3 retries, a 60 s cap on one wait and seconds as the unit
// of Telegram's retry_after.
type TelegramPacerOptions struct {
	// NextKey holds the next free slot, as a Unix time in milliseconds.
	NextKey string
	// BlockKey holds every reservation back until it expires. It is set by a 429 to a
	// call that is not about one chat, and by 429s from several chats at once. The block
	// of one chat is BlockKey plus ":" and the chat's ID.
	BlockKey string
	// Interval is the least gap between two calls across every replica.
	Interval time.Duration
	// MaxRetries is how many times a call is repeated after a 429.
	MaxRetries int
	// MaxWait is the longest wait a call accepts, for its own retry_after or for
	// its slot behind the shared block and other callers. A longer one fails the
	// call at once with ErrRateLimited and no Telegram request.
	MaxWait time.Duration
	// RetryAfterUnit is the length of one retry_after second; tests shorten it.
	RetryAfterUnit time.Duration
}

// TelegramPacer paces Telegram calls across every replica that shares one Redis.
// Each call reserves the next free slot in Redis, so the fleet as a whole stays
// one Interval apart, and a 429 extends a block that every replica's next reservation
// honours: the chat's own for a call made through DoChat, the shared one for a call made
// through Do. If Redis fails it falls back to a local interval.
type TelegramPacer struct {
	opts TelegramPacerOptions

	mu         sync.Mutex
	localNext  time.Time
	localBlock time.Time
	lastWarn   time.Time
	// localChats is when each chat's own block ends, as this replica last heard, and
	// localSeen when each chat last drew a 429 here.
	localChats map[int64]time.Time
	localSeen  map[int64]time.Time
	// redisDownUntil is when the pacer next tries Redis again after a failure.
	redisDownUntil time.Time
}

// ErrRateLimited is returned when Telegram kept answering 429 after the allowed
// retries, or asked for a wait longer than the cap.
var ErrRateLimited = errors.New("telegram rate limit: gave up after retries")

// ErrChatRateLimited is the ErrRateLimited of a call that was given up because of its own
// chat's limit: calls about other chats are not affected.
var ErrChatRateLimited = fmt.Errorf("%w for this chat", ErrRateLimited)

type shortChatWaitKey struct{}

// pacerShortChatWait is the longest limit of one chat that is waited out under ShortChatWait.
const pacerShortChatWait = time.Second

// ShortChatWait returns a context under which DoChat does not wait out a limit of one chat
// that lasts longer than a second: it gives up at once with ErrChatRateLimited. A worker that
// serves many chats one after another uses it, so a limited chat does not hold up the rest.
func ShortChatWait(ctx context.Context) context.Context {
	return context.WithValue(ctx, shortChatWaitKey{}, true)
}

// WaitForChat undoes ShortChatWait.
func WaitForChat(ctx context.Context) context.Context {
	return context.WithValue(ctx, shortChatWaitKey{}, false)
}

// HasShortChatWait reports whether ctx carries ShortChatWait.
func HasShortChatWait(ctx context.Context) bool {
	set, _ := ctx.Value(shortChatWaitKey{}).(bool)
	return set
}

// reserveSlotScript hands the caller a wait, in milliseconds, so that calls made
// through it are at least ARGV[1] ms apart and none starts before the shared
// block ends. The slot key lives until the slot it records, plus ARGV[2] ms.
// ARGV[3] is the caller's max wait in ms: when the slot is further away than that
// the script returns the distance without taking the slot, so a refused caller
// leaves the next-slot key exactly as it was. KEYS[3], when given, holds when the block
// of the caller's chat ends, as a Unix time in ms: while it lasts the script takes no slot either and returns what is left
// of it with 1 as the second value, so a held chat costs the others nothing.
var reserveSlotScript = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
if KEYS[3] then
  local held = tonumber(redis.call('GET', KEYS[3]) or '0') - now
  if held > 0 then return {held, 1} end
end
local nxt = tonumber(redis.call('GET', KEYS[1]) or '0')
local blk = redis.call('PTTL', KEYS[2])
local slot = math.max(now, nxt)
if blk > 0 then slot = math.max(slot, now + blk) end
local interval = tonumber(ARGV[1])
if slot - now > tonumber(ARGV[3]) then return {slot - now, 0} end
redis.call('SET', KEYS[1], slot + interval, 'PX', slot - now + interval + tonumber(ARGV[2]))
return {slot - now, 0}
`)

// extendBlockScript sets the block to ARGV[1] ms unless it already lasts longer.
var extendBlockScript = redis.NewScript(`
if redis.call('PTTL', KEYS[1]) < tonumber(ARGV[1]) then
  redis.call('SET', KEYS[1], 1, 'PX', ARGV[1])
end
return 1
`)

// extendChatBlockScript sets the chat's block (KEYS[1], the time it ends) to ARGV[1] ms
// from now unless it already lasts longer, and notes the chat (ARGV[2]) in the set of chats that drew a 429 in the
// last ARGV[3] ms (KEYS[2]). When that makes ARGV[4] chats, the shared block (KEYS[3]) is
// extended by ARGV[1] ms, at most ARGV[5], and the set starts again.
var extendChatBlockScript = redis.NewScript(`
local ms = tonumber(ARGV[1])
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
if tonumber(redis.call('GET', KEYS[1]) or '0') < now + ms then
  redis.call('SET', KEYS[1], now + ms, 'PX', ms)
end
redis.call('ZADD', KEYS[2], now, ARGV[2])
redis.call('ZREMRANGEBYSCORE', KEYS[2], '-inf', now - tonumber(ARGV[3]))
redis.call('PEXPIRE', KEYS[2], ARGV[3])
if redis.call('ZCARD', KEYS[2]) < tonumber(ARGV[4]) then return 0 end
redis.call('DEL', KEYS[2])
local fleet = math.min(ms, tonumber(ARGV[5]))
if redis.call('PTTL', KEYS[3]) < fleet then
  redis.call('SET', KEYS[3], 1, 'PX', fleet)
end
return 1
`)

// NewTelegramPacer returns a pacer for opts, with the defaults filled in.
func NewTelegramPacer(opts TelegramPacerOptions) *TelegramPacer {
	if opts.Interval <= 0 {
		opts.Interval = defaultPacerInterval
	}
	if opts.MaxRetries <= 0 {
		opts.MaxRetries = defaultPacerMaxRetries
	}
	if opts.MaxWait <= 0 {
		opts.MaxWait = defaultPacerMaxWait
	}
	if opts.RetryAfterUnit <= 0 {
		opts.RetryAfterUnit = time.Second
	}
	return &TelegramPacer{opts: opts}
}

// RetryAfterSeconds reports Telegram's retry_after for a 429 flood-control answer.
// It is false for any other error, and for a 429 that carries no retry_after.
func RetryAfterSeconds(err error) (int64, bool) {
	var tgErr *gotgbot.TelegramError
	if errors.As(err, &tgErr) && tgErr.Code == 429 && tgErr.ResponseParams != nil && tgErr.ResponseParams.RetryAfter > 0 {
		return tgErr.ResponseParams.RetryAfter, true
	}
	return 0, false
}

// Do runs a call that is not about one chat: it waits for a slot, runs call and, when
// Telegram answers 429 with a retry_after, extends the shared block and runs call again,
// up to MaxRetries times. The same closure is invoked every time, so its arguments (an
// until_date, for one) are identical on every attempt. Any other error is returned as it
// is. A retry_after above MaxWait, one still answered after MaxRetries retries, or a
// slot more than MaxWait away (behind a long block) returns an error that wraps
// ErrRateLimited; in the last case no Telegram request is made and no slot is taken.
func (p *TelegramPacer) Do(ctx context.Context, call func(context.Context) error) error {
	return p.DoChat(ctx, 0, call)
}

// DoChat is Do for a call about chatID, the chat Telegram counts the request against (for
// a send, the chat it lands in). Its 429 holds back that chat's calls and no others, and a
// call given up for it returns ErrChatRateLimited. A chatID of 0 means no one chat.
func (p *TelegramPacer) DoChat(ctx context.Context, chatID int64, call func(context.Context) error) error {
	for retries := 0; ; retries++ {
		if err := p.wait(ctx, chatID); err != nil {
			return err
		}
		err := call(ctx)
		seconds, limited := RetryAfterSeconds(err)
		if !limited {
			return err
		}
		seconds = min(seconds, pacerMaxRetryAfterSeconds)
		d := time.Duration(seconds) * p.opts.RetryAfterUnit
		// The full retry_after is recorded on purpose (research Q2, plan 02-06):
		// every replica keeps out of the flood, and wait turns a block longer than
		// MaxWait into a fast "rate limited" failure instead of a sleep.
		givenUp := ErrRateLimited
		if chatID == 0 {
			p.block(d)
		} else {
			p.blockChat(chatID, d)
			givenUp = ErrChatRateLimited
		}
		if d > p.opts.MaxWait || retries >= p.opts.MaxRetries || (chatID != 0 && HasShortChatWait(ctx) && d > pacerShortChatWait) {
			return fmt.Errorf("%w: %v", givenUp, err)
		}
	}
}

// ChatHeld reports whether this replica knows of a block on chatID that a call under
// ShortChatWait would not wait out. It asks nothing, so a worker can pass over a held chat's
// rows cheaply.
func (p *TelegramPacer) ChatHeld(chatID int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return time.Until(p.localChats[chatID]) > pacerShortChatWait
}

// HeldChats lists the chats ChatHeld answers true for, for a worker's query to leave out.
func (p *TelegramPacer) HeldChats() []int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	var held []int64
	for id, until := range p.localChats {
		if time.Until(until) > pacerShortChatWait {
			held = append(held, id)
		}
	}
	return held
}

// wait waits out the chat's own block, reserves a slot and sleeps until it starts, for
// MaxWait in all. It returns the context's error if the context ends first.
func (p *TelegramPacer) wait(ctx context.Context, chatID int64) error {
	left := p.opts.MaxWait
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		delay, held, ok := p.reserve(ctx, chatID, left)
		if !ok {
			// A reservation cut off by the caller's own context is not a Redis
			// failure: return the context's error and take no local slot.
			if err := ctx.Err(); err != nil {
				return err
			}
			delay, held = p.reserveLocal(chatID, left)
		}
		if held && (delay > left || (HasShortChatWait(ctx) && delay > pacerShortChatWait)) {
			return fmt.Errorf("%w: the chat is held for %s", ErrChatRateLimited, delay)
		}
		if delay > left {
			return fmt.Errorf("%w: next slot is %s away, over the %s cap", ErrRateLimited, delay, p.opts.MaxWait)
		}
		if err := pacerSleep(ctx, delay); err != nil {
			return err
		}
		if !held {
			return nil
		}
		left -= delay
	}
}

func pacerSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// chatBlockKey is the Redis key of one chat's block.
func (p *TelegramPacer) chatBlockKey(chatID int64) string {
	return p.opts.BlockKey + ":" + strconv.FormatInt(chatID, 10)
}

// reserve takes the next fleet-wide slot from Redis, no more than left away. held means the
// wait is the rest of the chat's own block and no slot was taken. ok is false when Redis
// is unavailable or fails, and the caller then uses the local interval.
func (p *TelegramPacer) reserve(ctx context.Context, chatID int64, left time.Duration) (delay time.Duration, held, ok bool) {
	if p.redisBackedOff() {
		return 0, false, false
	}
	client := cache.GetRedisClient()
	if client == nil {
		p.warnRedisDown(errors.New("no Redis client"))
		return 0, false, false
	}
	callCtx, cancel := context.WithTimeout(ctx, pacerRedisTimeout)
	defer cancel()
	keys := []string{p.opts.NextKey, p.opts.BlockKey}
	if chatID != 0 {
		keys = append(keys, p.chatBlockKey(chatID))
	}
	answer, err := reserveSlotScript.Run(callCtx, client, keys,
		max(p.opts.Interval.Milliseconds(), 1), pacerKeySlackMs, left.Milliseconds()).Int64Slice()
	if err == nil && len(answer) != 2 {
		err = fmt.Errorf("slot script answered %d values", len(answer))
	}
	if err != nil {
		// The caller's context ended during the round trip (a job budget, a
		// shutdown, a flight timeout): Redis did nothing wrong, so the pacer must
		// not fall back to its local interval, which ignores the shared block.
		if ctx.Err() != nil {
			return 0, false, false
		}
		p.warnRedisDown(err)
		return 0, false, false
	}
	delay, held = time.Duration(answer[0])*time.Millisecond, answer[1] == 1
	if held {
		p.mu.Lock()
		p.holdLocked(chatID, delay)
		p.mu.Unlock()
	}
	return delay, held, true
}

// reserveLocal is the per-replica stand-in for reserve when Redis is down: it
// spaces this replica's calls one interval apart and honours the local blocks. A
// slot more than left away, and any slot while the chat is held, is returned without
// moving the local next slot, so a refused caller takes no slot, as in the Redis script.
func (p *TelegramPacer) reserveLocal(chatID int64, left time.Duration) (delay time.Duration, held bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if until := p.localChats[chatID]; until.After(now) {
		return until.Sub(now), true
	}
	slot := now
	if p.localNext.After(slot) {
		slot = p.localNext
	}
	if p.localBlock.After(slot) {
		slot = p.localBlock
	}
	if slot.Sub(now) > left {
		return slot.Sub(now), false
	}
	p.localNext = slot.Add(p.opts.Interval)
	return slot.Sub(now), false
}

// holdLocked remembers that chatID is held for d. The caller holds p.mu.
func (p *TelegramPacer) holdLocked(chatID int64, d time.Duration) {
	now := time.Now()
	if len(p.localChats) >= pacerLocalChatsPrune {
		for id, until := range p.localChats {
			if !until.After(now) {
				delete(p.localChats, id)
			}
		}
	}
	if p.localChats == nil {
		p.localChats = make(map[int64]time.Time)
	}
	if until := now.Add(d); until.After(p.localChats[chatID]) {
		p.localChats[chatID] = until
	}
}

// blockChat extends the block of one chat, here and in Redis, by d. The 429s of
// pacerFleetChats different chats within pacerFleetWindow also extend the shared block,
// by at most pacerFleetBlockUnits.
func (p *TelegramPacer) blockChat(chatID int64, d time.Duration) {
	fleet := min(d, pacerFleetBlockUnits*p.opts.RetryAfterUnit)
	p.mu.Lock()
	now := time.Now()
	p.holdLocked(chatID, d)
	for id, at := range p.localSeen {
		if now.Sub(at) > pacerFleetWindow {
			delete(p.localSeen, id)
		}
	}
	if p.localSeen == nil {
		p.localSeen = make(map[int64]time.Time)
	}
	p.localSeen[chatID] = now
	if len(p.localSeen) >= pacerFleetChats {
		clear(p.localSeen)
		if until := now.Add(fleet); until.After(p.localBlock) {
			p.localBlock = until
		}
	}
	p.mu.Unlock()

	client := cache.GetRedisClient()
	if client == nil || p.redisBackedOff() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), pacerRedisTimeout)
	defer cancel()
	if err := extendChatBlockScript.Run(ctx, client,
		[]string{p.chatBlockKey(chatID), p.opts.BlockKey + ":chats", p.opts.BlockKey},
		max(d.Milliseconds(), 1), chatID, pacerFleetWindow.Milliseconds(), pacerFleetChats,
		max(fleet.Milliseconds(), 1)).Err(); err != nil {
		p.warnRedisDown(err)
	}
}

// block extends the shared block, and the local one, by d.
func (p *TelegramPacer) block(d time.Duration) {
	p.mu.Lock()
	if until := time.Now().Add(d); until.After(p.localBlock) {
		p.localBlock = until
	}
	p.mu.Unlock()

	client := cache.GetRedisClient()
	if client == nil || p.redisBackedOff() {
		return
	}
	// A fresh context: the block must be recorded even when the caller's context
	// has just ended.
	ctx, cancel := context.WithTimeout(context.Background(), pacerRedisTimeout)
	defer cancel()
	if err := extendBlockScript.Run(ctx, client, []string{p.opts.BlockKey}, max(d.Milliseconds(), 1)).Err(); err != nil {
		p.warnRedisDown(err)
	}
}

// redisBackedOff reports whether a recent Redis failure still keeps the pacer on
// its local interval.
func (p *TelegramPacer) redisBackedOff() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return time.Now().Before(p.redisDownUntil)
}

// warnRedisDown records a Redis failure, which keeps the pacer local for a few
// seconds, and logs it at most once per minute per pacer.
func (p *TelegramPacer) warnRedisDown(err error) {
	p.mu.Lock()
	now := time.Now()
	p.redisDownUntil = now.Add(pacerRedisBackoff)
	if !p.lastWarn.IsZero() && now.Sub(p.lastWarn) < pacerWarnEvery {
		p.mu.Unlock()
		return
	}
	p.lastWarn = now
	p.mu.Unlock()
	log.Warnf("[TelegramPacer] Redis unavailable (%v); pacing locally for %s", err, p.opts.NextKey)
}
