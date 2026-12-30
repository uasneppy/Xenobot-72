package featherless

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
		{0, ConverseTimeout - 5*time.Second, ConverseTimeout},
		{2 * time.Minute, 115 * time.Second, 2 * time.Minute},
	} {
		rec := &deadlineRecorder{}
		c := &Client{APIKey: "k", Model: "owner/model", HTTP: &http.Client{Transport: rec, Timeout: ConverseTimeout}}
		_, _ = c.Converse(context.Background(), ConverseRequest{Static: "s", User: "u", MaxTokens: 10, Timeout: tc.asked})
		if rec.left < tc.min || rec.left > tc.max {
			t.Errorf("asked %v: the request had %v left, want %v to %v", tc.asked, rec.left, tc.min, tc.max)
		}
	}
}
