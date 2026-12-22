//go:build testtools

package claude

import (
	"errors"
	"testing"
)

// TestUsageKeptOnAnswersWithoutAResult: an answer that gives no text or verdict was still billed.
func TestUsageKeptOnAnswersWithoutAResult(t *testing.T) {
	body := []byte(`{"stop_reason":"end_turn","content":[],"usage":{"input_tokens":10,"output_tokens":4,"cache_read_input_tokens":3,"cache_creation_input_tokens":2}}`)
	_, err := parseConverseReply(body)
	err = withUsage(body, err)
	var used *UsageError
	if !errors.As(err, &used) || !errors.Is(err, ErrEmptyAnswer) {
		t.Fatalf("err = %v, want a usage error that is still an empty answer", err)
	}
	if in, out, read, write := used.TokenUsage(); in != 15 || out != 4 || read != 3 || write != 2 {
		t.Errorf("usage = %d %d %d %d, want the whole prompt 15, 4, 3, 2", in, out, read, write)
	}
	if got := withUsage([]byte(`{}`), ErrNoReply); got != ErrNoReply {
		t.Errorf("an answer without usage must keep its error, got %v", got)
	}
}
