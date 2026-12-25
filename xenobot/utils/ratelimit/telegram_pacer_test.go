//go:build testtools

package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// newPacerRedis starts a miniredis and installs a client for it as the package
// cache's Redis client. The client does not retry a failed command, so a closed
// server fails fast.
func newPacerRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run() error = %v", err)
	}
	t.Cleanup(mr.Close)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	cache.SetRedisClientForTest(t, client)
	return mr
}

// pacerOpts returns options with key names unique to the test.
func pacerOpts(t *testing.T) TelegramPacerOptions {
	t.Helper()
	return TelegramPacerOptions{
		NextKey:  "test:pace:next:" + t.Name(),
		BlockKey: "test:pace:block:" + t.Name(),
	}
}

func tg429(retryAfter int64) error {
	return &gotgbot.TelegramError{
		Code:           429,
		Description:    fmt.Sprintf("Too Many Requests: retry after %d", retryAfter),
		ResponseParams: &gotgbot.ResponseParameters{RetryAfter: retryAfter},
	}
}

// callLog records when and how often a paced call ran.
type callLog struct {
	mu    sync.Mutex
	times []time.Time
}

func (l *callLog) record() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.times = append(l.times, time.Now())
	return len(l.times)
}

func (l *callLog) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.times)
}

func (l *callLog) at(i int) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.times[i]
}

func TestTelegramPacerFleetSpacing(t *testing.T) {
	newPacerRedis(t)
	opts := pacerOpts(t)
	opts.Interval = 40 * time.Millisecond
	pacers := []*TelegramPacer{NewTelegramPacer(opts), NewTelegramPacer(opts)}

	var calls callLog
	var wg sync.WaitGroup
	t0 := time.Now()
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(p *TelegramPacer) {
			defer wg.Done()
			err := p.Do(context.Background(), func(context.Context) error {
				calls.record()
				return nil
			})
			if err != nil {
				t.Errorf("Do() error = %v, want nil", err)
			}
		}(pacers[i%2])
	}
	wg.Wait()

	if calls.count() != 6 {
		t.Fatalf("calls = %d, want 6", calls.count())
	}
	starts := make([]time.Time, 0, 6)
	for i := 0; i < 6; i++ {
		starts = append(starts, calls.at(i))
	}
	sort.Slice(starts, func(i, j int) bool { return starts[i].Before(starts[j]) })
	// The fleet reserves one slot per interval, so the i-th call cannot start
	// before t0 + i*interval. A late timer wake-up only delays a call, so this
	// bound holds under scheduler jitter where neighbour gaps do not. The 2ms
	// slack covers the script's millisecond flooring of Redis TIME.
	for i, start := range starts {
		earliest := time.Duration(i)*opts.Interval - 2*time.Millisecond
		if got := start.Sub(t0); got < earliest {
			t.Fatalf("call %d started %v after the first request, want at least %v across the fleet", i, got, earliest)
		}
	}
}

func TestTelegramPacerRetriesThenSucceeds(t *testing.T) {
	newPacerRedis(t)
	opts := pacerOpts(t)
	opts.Interval = time.Millisecond
	opts.RetryAfterUnit = 10 * time.Millisecond
	pacer := NewTelegramPacer(opts)

	type args struct{ chat, until int64 }
	want := args{chat: -1001, until: 1790000000}
	var seen []args
	var calls callLog
	err := pacer.Do(context.Background(), func(context.Context) error {
		n := calls.record()
		seen = append(seen, want)
		if n <= 2 {
			return tg429(1)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Do() error = %v, want nil", err)
	}
	if calls.count() != 3 {
		t.Fatalf("invocations = %d, want exactly 3", calls.count())
	}
	for i, got := range seen {
		if got != want {
			t.Fatalf("invocation %d args = %+v, want the same %+v", i, got, want)
		}
	}
}

func TestTelegramPacerGivesUp(t *testing.T) {
	newPacerRedis(t)
	opts := pacerOpts(t)
	opts.Interval = time.Millisecond
	opts.RetryAfterUnit = 10 * time.Millisecond
	opts.MaxRetries = 3
	pacer := NewTelegramPacer(opts)

	var calls callLog
	err := pacer.Do(context.Background(), func(context.Context) error {
		calls.record()
		return tg429(1)
	})
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("Do() error = %v, want ErrRateLimited", err)
	}
	if calls.count() != 4 {
		t.Fatalf("invocations = %d, want 4 (one try and 3 retries)", calls.count())
	}
}

func TestTelegramPacerRetryAfterCap(t *testing.T) {
	t.Run("equal to the cap is waited and retried", func(t *testing.T) {
		newPacerRedis(t)
		opts := pacerOpts(t)
		opts.Interval = time.Millisecond
		opts.RetryAfterUnit = 10 * time.Millisecond
		opts.MaxWait = 50 * time.Millisecond
		pacer := NewTelegramPacer(opts)

		var calls callLog
		err := pacer.Do(context.Background(), func(context.Context) error {
			if calls.record() == 1 {
				return tg429(5)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("Do() error = %v, want nil after the retry", err)
		}
		if calls.count() != 2 {
			t.Fatalf("invocations = %d, want 2", calls.count())
		}
		if gap := calls.at(1).Sub(calls.at(0)); gap < 45*time.Millisecond {
			t.Fatalf("retry came after %v, want it to wait out the 50ms retry_after", gap)
		}
	})

	t.Run("above the cap fails at once and still sets the block", func(t *testing.T) {
		mr := newPacerRedis(t)
		opts := pacerOpts(t)
		opts.Interval = time.Millisecond
		opts.RetryAfterUnit = 10 * time.Millisecond
		opts.MaxWait = 50 * time.Millisecond
		pacer := NewTelegramPacer(opts)

		var calls callLog
		err := pacer.Do(context.Background(), func(context.Context) error {
			calls.record()
			return tg429(6)
		})
		if !errors.Is(err, ErrRateLimited) {
			t.Fatalf("Do() error = %v, want ErrRateLimited", err)
		}
		if calls.count() != 1 {
			t.Fatalf("invocations = %d, want 1", calls.count())
		}
		ttl := mr.TTL(opts.BlockKey)
		if ttl < time.Millisecond || ttl > 60*time.Millisecond {
			t.Fatalf("block TTL = %v, want between 1ms and 60ms", ttl)
		}
	})
}

func TestTelegramPacerSharedBlock(t *testing.T) {
	mr := newPacerRedis(t)
	opts := pacerOpts(t)
	opts.Interval = time.Millisecond
	opts.RetryAfterUnit = 10 * time.Millisecond

	// Pacer A gives up at once (its cap is below the 30ms block), so it returns
	// right after seeing the 429 and leaves only the shared block behind.
	optsA := opts
	optsA.MaxWait = 20 * time.Millisecond
	pacerA := NewTelegramPacer(optsA)
	var seen429 time.Time
	err := pacerA.Do(context.Background(), func(context.Context) error {
		seen429 = time.Now()
		return tg429(3)
	})
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("pacer A error = %v, want ErrRateLimited", err)
	}
	ttl := mr.TTL(opts.BlockKey)
	if ttl <= 0 || ttl > 30*time.Millisecond {
		t.Fatalf("block TTL = %v, want more than 0 and at most 30ms", ttl)
	}

	pacerB := NewTelegramPacer(opts)
	var b callLog
	if err := pacerB.Do(context.Background(), func(context.Context) error {
		b.record()
		return nil
	}); err != nil {
		t.Fatalf("pacer B error = %v, want nil", err)
	}
	blockEnd := seen429.Add(30 * time.Millisecond)
	if started := b.at(0); started.Before(blockEnd.Add(-5 * time.Millisecond)) {
		t.Fatalf("pacer B called %v before the shared block ended, want to wait for it", blockEnd.Sub(started))
	}
}

func TestTelegramPacerRedisDownFallsBack(t *testing.T) {
	mr := newPacerRedis(t)
	opts := pacerOpts(t)
	opts.Interval = 40 * time.Millisecond
	pacer := NewTelegramPacer(opts)
	mr.Close()

	var calls callLog
	for i := 0; i < 3; i++ {
		err := pacer.Do(context.Background(), func(context.Context) error {
			calls.record()
			return nil
		})
		if err != nil {
			t.Fatalf("Do() #%d error = %v, want nil with Redis down", i, err)
		}
	}
	if calls.count() != 3 {
		t.Fatalf("invocations = %d, want 3", calls.count())
	}
	for i := 1; i < 3; i++ {
		if gap := calls.at(i).Sub(calls.at(i - 1)); gap < 35*time.Millisecond {
			t.Fatalf("local gap %d = %v, want at least 35ms", i, gap)
		}
	}
}

func TestTelegramPacerContextCancel(t *testing.T) {
	mr := newPacerRedis(t)
	opts := pacerOpts(t)
	opts.Interval = time.Millisecond
	pacer := NewTelegramPacer(opts)
	mr.Set(opts.BlockKey, "1")
	mr.SetTTL(opts.BlockKey, time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	var calls callLog
	started := time.Now()
	err := pacer.Do(ctx, func(context.Context) error {
		calls.record()
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Do() error = %v, want the context error", err)
	}
	if calls.count() != 0 {
		t.Fatalf("invocations = %d, want 0 after the context ended", calls.count())
	}
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatalf("Do() took %v, want it to stop when the context ended", elapsed)
	}
}

func TestTelegramPacerPassesOtherErrors(t *testing.T) {
	newPacerRedis(t)
	opts := pacerOpts(t)
	opts.Interval = time.Millisecond
	pacer := NewTelegramPacer(opts)

	badRequest := &gotgbot.TelegramError{Code: 400, Description: "Bad Request: chat not found"}
	var calls callLog
	err := pacer.Do(context.Background(), func(context.Context) error {
		calls.record()
		return badRequest
	})
	if err != error(badRequest) {
		t.Fatalf("Do() error = %v, want the 400 returned as-is", err)
	}
	if calls.count() != 1 {
		t.Fatalf("invocations = %d, want exactly 1", calls.count())
	}
}

func TestRetryAfterSeconds(t *testing.T) {
	if got, ok := RetryAfterSeconds(tg429(3)); !ok || got != 3 {
		t.Fatalf("RetryAfterSeconds(429 retry_after=3) = (%d, %v), want (3, true)", got, ok)
	}
	wrapped := fmt.Errorf("call failed: %w", tg429(7))
	if got, ok := RetryAfterSeconds(wrapped); !ok || got != 7 {
		t.Fatalf("RetryAfterSeconds(wrapped 429) = (%d, %v), want (7, true)", got, ok)
	}
	for name, err := range map[string]error{
		"429 without parameters": &gotgbot.TelegramError{Code: 429, Description: "Too Many Requests"},
		"400":                    &gotgbot.TelegramError{Code: 400, Description: "Bad Request"},
		"nil":                    nil,
		"plain error":            errors.New("boom"),
	} {
		if got, ok := RetryAfterSeconds(err); ok {
			t.Fatalf("RetryAfterSeconds(%s) = (%d, true), want false", name, got)
		}
	}
}

func TestTelegramPacerRefusesSlotAboveMaxWait(t *testing.T) {
	newOne := func(t *testing.T) (*miniredis.Miniredis, TelegramPacerOptions, *TelegramPacer) {
		mr := newPacerRedis(t)
		opts := pacerOpts(t)
		opts.Interval = time.Millisecond
		opts.MaxWait = 50 * time.Millisecond
		return mr, opts, NewTelegramPacer(opts)
	}
	setBlock := func(mr *miniredis.Miniredis, opts TelegramPacerOptions, ttl time.Duration) {
		mr.Set(opts.BlockKey, "1")
		mr.SetTTL(opts.BlockKey, ttl)
	}

	t.Run("exactly the cap is waited", func(t *testing.T) {
		mr, opts, pacer := newOne(t)
		setBlock(mr, opts, 50*time.Millisecond)

		var calls callLog
		started := time.Now()
		err := pacer.Do(context.Background(), func(context.Context) error {
			calls.record()
			return nil
		})
		if err != nil {
			t.Fatalf("Do() error = %v, want nil for a slot exactly at the cap", err)
		}
		if calls.count() != 1 {
			t.Fatalf("invocations = %d, want 1", calls.count())
		}
		if waited := calls.at(0).Sub(started); waited < 45*time.Millisecond {
			t.Fatalf("call came after %v, want it to wait out the 50ms block", waited)
		}
	})

	t.Run("one millisecond above the cap is refused", func(t *testing.T) {
		mr, opts, pacer := newOne(t)
		setBlock(mr, opts, 51*time.Millisecond)

		var calls callLog
		started := time.Now()
		err := pacer.Do(context.Background(), func(context.Context) error {
			calls.record()
			return nil
		})
		if !errors.Is(err, ErrRateLimited) {
			t.Fatalf("Do() error = %v, want ErrRateLimited", err)
		}
		if calls.count() != 0 {
			t.Fatalf("invocations = %d, want 0 for a refused call", calls.count())
		}
		if elapsed := time.Since(started); elapsed > 25*time.Millisecond {
			t.Fatalf("Do() took %v, want an immediate refusal", elapsed)
		}
	})

	t.Run("a refused caller takes no slot", func(t *testing.T) {
		mr, opts, pacer := newOne(t)
		if err := pacer.Do(context.Background(), func(context.Context) error { return nil }); err != nil {
			t.Fatalf("first Do() error = %v, want nil", err)
		}
		wantNext, err := mr.Get(opts.NextKey)
		if err != nil {
			t.Fatalf("read next slot: %v", err)
		}
		wantTTL := mr.TTL(opts.NextKey)

		setBlock(mr, opts, 51*time.Millisecond)
		var calls callLog
		err = pacer.Do(context.Background(), func(context.Context) error {
			calls.record()
			return nil
		})
		if !errors.Is(err, ErrRateLimited) {
			t.Fatalf("Do() error = %v, want ErrRateLimited", err)
		}
		if calls.count() != 0 {
			t.Fatalf("invocations = %d, want 0", calls.count())
		}
		gotNext, err := mr.Get(opts.NextKey)
		if err != nil {
			t.Fatalf("read next slot after the refusal: %v", err)
		}
		if gotNext != wantNext {
			t.Fatalf("next slot = %s after a refusal, want it unchanged at %s", gotNext, wantNext)
		}
		if gotTTL := mr.TTL(opts.NextKey); gotTTL != wantTTL {
			t.Fatalf("next slot TTL = %v after a refusal, want it unchanged at %v", gotTTL, wantTTL)
		}
	})
}

func TestTelegramPacerLocalRefusesAboveMaxWait(t *testing.T) {
	mr := newPacerRedis(t)
	opts := pacerOpts(t)
	opts.Interval = 40 * time.Millisecond
	opts.MaxWait = 50 * time.Millisecond
	opts.RetryAfterUnit = 10 * time.Millisecond
	pacer := NewTelegramPacer(opts)
	mr.Close()

	var first callLog
	err := pacer.Do(context.Background(), func(context.Context) error {
		first.record()
		return tg429(10)
	})
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("Do() #1 error = %v, want ErrRateLimited", err)
	}
	if first.count() != 1 {
		t.Fatalf("Do() #1 invocations = %d, want 1", first.count())
	}

	var second callLog
	started := time.Now()
	err = pacer.Do(context.Background(), func(context.Context) error {
		second.record()
		return nil
	})
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("Do() #2 error = %v, want ErrRateLimited from the local block", err)
	}
	if second.count() != 0 {
		t.Fatalf("Do() #2 invocations = %d, want 0", second.count())
	}
	if elapsed := time.Since(started); elapsed > 25*time.Millisecond {
		t.Fatalf("Do() #2 took %v, want an immediate refusal", elapsed)
	}

	// The 100 ms local block is now within the cap. Had the refused Do #2 moved
	// the local next slot one interval past the block, this call would still be
	// more than 50 ms away and be refused.
	time.Sleep(70 * time.Millisecond)
	var third callLog
	if err := pacer.Do(context.Background(), func(context.Context) error {
		third.record()
		return nil
	}); err != nil {
		t.Fatalf("Do() #3 error = %v, want nil once the block is within the cap", err)
	}
	if third.count() != 1 {
		t.Fatalf("Do() #3 invocations = %d, want 1", third.count())
	}
}

func TestTelegramPacerRetryAfterOverflow(t *testing.T) {
	mr := newPacerRedis(t)
	opts := pacerOpts(t)
	opts.Interval = time.Millisecond
	opts.MaxWait = 50 * time.Millisecond
	opts.RetryAfterUnit = 10 * time.Millisecond
	pacer := NewTelegramPacer(opts)

	var calls callLog
	err := pacer.Do(context.Background(), func(context.Context) error {
		calls.record()
		return tg429(math.MaxInt64)
	})
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("Do() error = %v, want ErrRateLimited", err)
	}
	if calls.count() != 1 {
		t.Fatalf("invocations = %d, want exactly 1", calls.count())
	}
	ttl := mr.TTL(opts.BlockKey)
	if ttl <= 0 || ttl > 86400*opts.RetryAfterUnit {
		t.Fatalf("block TTL = %v, want more than 0 and at most %v", ttl, 86400*opts.RetryAfterUnit)
	}

	other := NewTelegramPacer(opts)
	var refused callLog
	err = other.Do(context.Background(), func(context.Context) error {
		refused.record()
		return nil
	})
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("second pacer error = %v, want ErrRateLimited behind the block", err)
	}
	if refused.count() != 0 {
		t.Fatalf("second pacer invocations = %d, want 0", refused.count())
	}
}

// TestTelegramPacerCallerCancelIsNotRedisDown holds UTL-03: a reservation cut off
// by the caller's own context must not put the pacer on its local interval,
// which would ignore the fleet-wide block for the next few seconds.
func TestTelegramPacerCallerCancelIsNotRedisDown(t *testing.T) {
	mr := newPacerRedis(t)
	opts := pacerOpts(t)
	opts.Interval = time.Millisecond
	opts.MaxWait = time.Second
	pacer := NewTelegramPacer(opts)
	// A fleet-wide flood block far longer than MaxWait.
	if err := mr.Set(opts.BlockKey, "1"); err != nil {
		t.Fatalf("set block: %v", err)
	}
	mr.SetTTL(opts.BlockKey, time.Minute)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, ok := pacer.reserve(cancelled, 0, time.Minute); ok {
		t.Fatalf("reserve() with a cancelled context reported a slot")
	}
	if pacer.redisBackedOff() {
		t.Fatalf("a caller's cancelled context put the pacer on its local interval")
	}

	var calls callLog
	err := pacer.Do(context.Background(), func(context.Context) error {
		calls.record()
		return nil
	})
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("Do() error = %v, want ErrRateLimited from the shared block", err)
	}
	if calls.count() != 0 {
		t.Fatalf("invocations = %d, want 0 behind the shared block", calls.count())
	}
}

func TestTelegramPacerChatBlock(t *testing.T) {
	const busy, other = int64(-1001), int64(-1002)
	nothing := func(context.Context) error { return nil }
	for _, down := range []bool{false, true} {
		t.Run(fmt.Sprintf("redis down %v", down), func(t *testing.T) {
			mr := newPacerRedis(t)
			opts := pacerOpts(t)
			opts.Interval = time.Millisecond
			if down {
				mr.Close()
			}
			pacer := NewTelegramPacer(opts)
			replica := pacer
			if !down {
				replica = NewTelegramPacer(opts)
			}
			err := pacer.DoChat(context.Background(), busy, func(context.Context) error { return tg429(90) })
			if !errors.Is(err, ErrChatRateLimited) || !errors.Is(err, ErrRateLimited) {
				t.Fatalf("the limited call = %v, want ErrChatRateLimited", err)
			}
			start := time.Now()
			for _, chat := range []int64{other, 0} {
				if err := replica.DoChat(context.Background(), chat, nothing); err != nil {
					t.Errorf("a call for chat %d = %v, want it issued", chat, err)
				}
			}
			if took := time.Since(start); took > time.Second {
				t.Errorf("the calls for other chats took %s", took)
			}
			called := false
			err = replica.DoChat(context.Background(), busy, func(context.Context) error { called = true; return nil })
			if !errors.Is(err, ErrChatRateLimited) || called {
				t.Errorf("the held chat's next call = %v (issued %v), want ErrChatRateLimited and no request", err, called)
			}
			if !replica.ChatHeld(busy) || replica.ChatHeld(other) {
				t.Errorf("ChatHeld = %v, %v, want true, false", replica.ChatHeld(busy), replica.ChatHeld(other))
			}
		})
	}
}

// A held chat's waiting calls take no slots, and it is served when its block ends.
func TestTelegramPacerChatWaits(t *testing.T) {
	newPacerRedis(t)
	opts := pacerOpts(t)
	opts.Interval = time.Millisecond
	opts.RetryAfterUnit = 100 * time.Millisecond
	pacer := NewTelegramPacer(opts)
	start, tries := time.Now(), 0
	done := make(chan error, 1)
	limited := make(chan struct{})
	go func() {
		done <- pacer.DoChat(context.Background(), -1001, func(context.Context) error {
			if tries++; tries == 1 {
				defer close(limited)
				return tg429(4)
			}
			return nil
		})
	}()
	<-limited
	if err := pacer.DoChat(context.Background(), -1002, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 300*time.Millisecond {
		t.Errorf("another chat waited %s", took)
	}
	if err := <-done; err != nil || tries != 2 {
		t.Fatalf("the limited call = %v after %d tries, want nil after 2", err, tries)
	}
	if took := time.Since(start); took < 390*time.Millisecond {
		t.Errorf("the limited chat was asked again after %s", took)
	}
	calls := 0
	err := pacer.DoChat(ShortChatWait(context.Background()), -1001, func(context.Context) error { calls++; return tg429(20) })
	if !errors.Is(err, ErrChatRateLimited) || calls != 1 {
		t.Errorf("under ShortChatWait = %v after %d calls, want ErrChatRateLimited after 1", err, calls)
	}
}

// Limits from several chats at once are taken as the bot's own, for a short time only.
func TestTelegramPacerSeveralChatsBlockAll(t *testing.T) {
	mr := newPacerRedis(t)
	opts := pacerOpts(t)
	opts.Interval = time.Millisecond
	pacer := NewTelegramPacer(opts)
	for i := range int64(pacerFleetChats) {
		if mr.Exists(opts.BlockKey) {
			t.Fatalf("the shared block is set after %d chats", i)
		}
		_ = pacer.DoChat(context.Background(), -1001-i, func(context.Context) error { return tg429(3000) })
	}
	if ttl := mr.TTL(opts.BlockKey); ttl <= 0 || ttl > pacerFleetBlockUnits*time.Second {
		t.Errorf("the shared block lasts %s, want up to %d s", ttl, pacerFleetBlockUnits)
	}
}
