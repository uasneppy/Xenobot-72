package main

import (
	"slices"
	"testing"
	"time"
)

// TestPollingOptsUseLongPoll pins the getUpdates options of polling mode. The long-poll timeout
// must be set (0 is short polling: Telegram answers at once and the updater asks again without a
// pause), the request must be allowed to outlast it, and it must stay under the two limits that
// would cut it: the transport's ResponseHeaderTimeout, shared by every Bot API call, and the
// 10 s shutdown allowance of the updater stop handler, because updater.Stop() waits for the poll
// in flight.
func TestPollingOptsUseLongPoll(t *testing.T) {
	allowed := []string{"message", "callback_query"}
	opts := newPollingOpts(true, allowed)
	if opts == nil || opts.GetUpdatesOpts == nil {
		t.Fatal("newPollingOpts returned no getUpdates options")
	}
	if !opts.DropPendingUpdates {
		t.Error("DropPendingUpdates = false, want the value passed in (true)")
	}
	if newPollingOpts(false, nil).DropPendingUpdates {
		t.Error("DropPendingUpdates = true, want the value passed in (false)")
	}
	if !slices.Equal(opts.GetUpdatesOpts.AllowedUpdates, allowed) {
		t.Errorf("AllowedUpdates = %v, want %v", opts.GetUpdatesOpts.AllowedUpdates, allowed)
	}

	longPoll := time.Duration(opts.GetUpdatesOpts.Timeout) * time.Second
	if longPoll <= 0 {
		t.Fatalf("getUpdates timeout = %s, want a long poll (0 makes the updater ask Telegram in a tight loop)", longPoll)
	}
	if opts.GetUpdatesOpts.RequestOpts == nil {
		t.Fatal("getUpdates has no RequestOpts, want a request timeout longer than the long poll")
	}
	if requestTimeout := opts.GetUpdatesOpts.RequestOpts.Timeout; requestTimeout <= longPoll {
		t.Errorf("request timeout %s is not longer than the long poll %s: every idle poll would be cut", requestTimeout, longPoll)
	}
	if headerTimeout := newBotAPITransport(1, 1).ResponseHeaderTimeout; headerTimeout > 0 && longPoll >= headerTimeout {
		t.Errorf("long poll %s reaches the transport's ResponseHeaderTimeout %s: every idle poll would fail", longPoll, headerTimeout)
	}
	// The updater stop handler is a plain RegisterHandler: it gets the 10 s default allowance.
	if stopAllowance := 10 * time.Second; longPoll >= stopAllowance {
		t.Errorf("long poll %s reaches the updater stop handler's %s allowance: a stop would be cut while a poll is in flight", longPoll, stopAllowance)
	}
}
