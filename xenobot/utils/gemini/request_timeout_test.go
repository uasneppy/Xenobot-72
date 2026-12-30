package gemini

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

type deadlineRecorder struct{ left time.Duration }

func (r *deadlineRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	if deadline, ok := req.Context().Deadline(); ok {
		r.left = time.Until(deadline)
	}
	return nil, errors.New("stop here")
}

// A request may ask for longer than the client's own limit, which both the context and the http.Client carry.
func TestRequestTimeoutOverridesTheClients(t *testing.T) {
	for _, tc := range []struct {
		asked    time.Duration
		min, max time.Duration
	}{
		{0, Timeout - 5*time.Second, Timeout},
		{2 * time.Minute, 115 * time.Second, 2 * time.Minute},
	} {
		rec := &deadlineRecorder{}
		c := &Client{APIKey: "k", Model: "gemini-4-hydrogen", HTTP: &http.Client{Transport: rec, Timeout: Timeout}}
		_, _ = c.Generate(context.Background(), Request{Static: "s", User: "u", MaxTokens: 10, Timeout: tc.asked})
		if rec.left < tc.min || rec.left > tc.max {
			t.Errorf("asked %v: the request had %v left, want %v to %v", tc.asked, rec.left, tc.min, tc.max)
		}
	}
}
