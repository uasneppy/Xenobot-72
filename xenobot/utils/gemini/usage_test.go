//go:build testtools

package gemini

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// TestUsageKept: an empty answer keeps its billed tokens, thinking counted as output, and an
// embedding reports the input tokens when the answer names them.
func TestUsageKept(t *testing.T) {
	body := []byte(`{"candidates":[{"finishReason":"STOP","content":{"parts":[]}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":1,"thoughtsTokenCount":5,"cachedContentTokenCount":4}}`)
	_, err := parseReply(body)
	err = withUsage(body, err)
	var used *UsageError
	if !errors.As(err, &used) || !errors.Is(err, ErrEmptyAnswer) {
		t.Fatalf("err = %v, want a usage error that is still an empty answer", err)
	}
	if in, out, read, write := used.TokenUsage(); in != 10 || out != 6 || read != 4 || write != 0 {
		t.Errorf("usage = %d %d %d %d, want 10 6 4 0", in, out, read, write)
	}

	server, _ := newServer(t, func(w http.ResponseWriter, _ *http.Request) {
		respond(w, http.StatusOK, `{"embedding":{"values":[`+valuesJSON(EmbedDim)+`]},"usageMetadata":{"promptTokenCount":9}}`)
	})
	c := client(server)
	c.Model = DefaultEmbedModel
	_, tokens, err := c.EmbedWithUsage(context.Background(), "plan", 0)
	if err != nil || tokens != 9 {
		t.Errorf("EmbedWithUsage tokens = %d, err = %v, want 9", tokens, err)
	}
}
