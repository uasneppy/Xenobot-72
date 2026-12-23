//go:build testtools

package jev

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestValidModel(t *testing.T) {
	for _, ok := range []string{"jev-latest", "jev-1.13.0", "A_b", strings.Repeat("a", 64)} {
		if !ValidModel(ok) {
			t.Errorf("ValidModel(%q) = false, want true", ok)
		}
	}
	for _, bad := range []string{"", strings.Repeat("a", 65), "jev latest", "jev/1", "jev\n", "jév"} {
		if ValidModel(bad) {
			t.Errorf("ValidModel(%q) = true, want false", bad)
		}
	}
}

func TestDecideSendsTheModelAndReadsTheVerdict(t *testing.T) {
	var body, auth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body, auth = string(raw), r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"model":"jev-1.13.0","answers":{"decision":{"probabilities":{"delete":0.7}},"language":{"choice":"other"}}}`))
	}))
	t.Cleanup(server.Close)

	client := Client{Endpoint: server.URL, Key: "k-123456", Model: "jev-1.13.0"}
	verdict, err := client.Decide(context.Background(), State{Message: MessageState{Text: "hi"}})
	if err != nil {
		t.Fatalf("Decide() error = %v", err)
	}
	if verdict.DeleteProbability != 0.7 || verdict.Language != "other" || verdict.Model != "jev-1.13.0" {
		t.Fatalf("verdict = %+v", verdict)
	}
	if !strings.Contains(body, `"model":"jev-1.13.0"`) || auth != "Bearer k-123456" {
		t.Fatalf("auth = %q, body = %s", auth, body)
	}
}

// No error may hold the key or the request URL: callers log and print them.
func TestDecideErrorsHoldNoKeyOrURL(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	t.Cleanup(slow.Close)
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad key k-secret-123", http.StatusUnauthorized)
	}))
	t.Cleanup(refusing.Close)

	cases := map[string]Client{
		"connection refused": {Endpoint: closed.URL + "/v1/systemone", Key: "k-secret-123"},
		"deadline":           {Endpoint: slow.URL + "/v1/systemone", Key: "k-secret-123"},
		"status":             {Endpoint: refusing.URL + "/v1/systemone", Key: "k-secret-123"},
		"bad endpoint":       {Endpoint: "http://host.invalid/\x7f/v1/systemone", Key: "k-secret-123"},
		"bad key header":     {Endpoint: refusing.URL + "/v1/systemone", Key: "k-secret-123\nx"},
	}
	for name, client := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			_, err := client.Decide(ctx, State{})
			if err == nil {
				t.Fatal("Decide() error = nil")
			}
			for _, secret := range []string{"k-secret-123", "systemone", "http://"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("error %q holds %q", err, secret)
				}
			}
			if name == "deadline" && !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("error %q is not context.DeadlineExceeded", err)
			}
		})
	}
}

// A caller's own client must not be able to make the key follow a redirect.
func TestDecideNeverFollowsARedirect(t *testing.T) {
	followed := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed = true }))
	t.Cleanup(target.Close)
	redirector := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusTemporaryRedirect))
	t.Cleanup(redirector.Close)

	client := Client{HTTP: &http.Client{}, Endpoint: redirector.URL, Key: "k-123456"}
	_, err := client.Decide(context.Background(), State{})
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != http.StatusTemporaryRedirect {
		t.Fatalf("Decide() error = %v, want status 307", err)
	}
	if followed {
		t.Fatal("the redirect was followed")
	}
}

func TestDecideCapsTheResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"model":"` + strings.Repeat("a", maxResponseBytes) + `","answers":{"decision":{"probabilities":{"delete":0.1}}}}`))
	}))
	t.Cleanup(server.Close)

	client := Client{Endpoint: server.URL, Key: "k-123456"}
	if _, err := client.Decide(context.Background(), State{}); err == nil {
		t.Fatal("Decide() accepted an answer past the size cap")
	}
}

func TestKeyRejected(t *testing.T) {
	for status, want := range map[int]bool{401: true, 402: true, 403: true, 400: false, 404: false, 429: false, 500: false} {
		if got := (&HTTPError{Status: status}).KeyRejected(); got != want {
			t.Errorf("%d: KeyRejected = %v, want %v", status, got, want)
		}
	}
}
