//go:build testtools

package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func valuesJSON(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = "0"
	}
	parts[0] = "0.25"
	if n > 1 {
		parts[1] = "-0.5"
	}
	return strings.Join(parts, ",")
}

func TestGeminiEmbed(t *testing.T) {
	server, rec := newServer(t, func(w http.ResponseWriter, _ *http.Request) {
		respond(w, http.StatusOK, `{"embedding":{"values":[`+valuesJSON(EmbedDim)+`]}}`)
	})
	c := client(server)
	c.Model = DefaultEmbedModel
	got, err := c.Embed(context.Background(), "the bunker, saturday plan", 0)
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(got) != EmbedDim || got[0] != 0.25 || got[1] != -0.5 {
		t.Fatalf("values = %v... len %d", got[:2], len(got))
	}
	reqs := rec.all()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	req := reqs[0]
	if req.Path != "/v1beta/models/"+DefaultEmbedModel+":embedContent" {
		t.Errorf("path = %s", req.Path)
	}
	if req.RawQuery != "" {
		t.Errorf("query = %q, the key must never be in the URL", req.RawQuery)
	}
	if req.Header.Get("x-goog-api-key") != testKey {
		t.Error("key header missing")
	}
	var body map[string]any
	if err := json.Unmarshal(req.Body, &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != 3 {
		t.Errorf("body = %v, want exactly model, content and outputDimensionality", body)
	}
	if body["model"] != "models/"+DefaultEmbedModel {
		t.Errorf("model = %v", body["model"])
	}
	if body["outputDimensionality"] != float64(EmbedDim) {
		t.Errorf("outputDimensionality = %v", body["outputDimensionality"])
	}
	content := body["content"].(map[string]any)
	parts := content["parts"].([]any)
	if len(parts) != 1 || parts[0].(map[string]any)["text"] != "the bunker, saturday plan" {
		t.Errorf("content parts = %v", parts)
	}
	if len(content) != 1 {
		t.Errorf("content = %v, want only parts", content)
	}
}

func TestGeminiEmbedRefusals(t *testing.T) {
	server, rec := newServer(t, func(w http.ResponseWriter, _ *http.Request) {
		respond(w, http.StatusOK, `{"embedding":{"values":[`+valuesJSON(3)+`]}}`)
	})
	c := client(server)
	c.Model = DefaultEmbedModel

	// A short answer is not a usable embedding.
	if _, err := c.Embed(context.Background(), "text", 0); !errors.Is(err, ErrNoReply) {
		t.Fatalf("short answer err = %v, want ErrNoReply", err)
	}
	// An explicit dimension is honoured.
	got, err := c.Embed(context.Background(), "text", 3)
	if err != nil || len(got) != 3 {
		t.Fatalf("Embed dim 3 = %v, %v", got, err)
	}

	before := len(rec.all())
	noKey := *c
	noKey.APIKey = ""
	if _, err := noKey.Embed(context.Background(), "text", 0); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("no key err = %v", err)
	}
	badModel := *c
	badModel.Model = "../v1/files"
	if _, err := badModel.Embed(context.Background(), "text", 0); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("bad model err = %v", err)
	}
	if _, err := c.Embed(context.Background(), "   ", 0); err == nil {
		t.Fatal("blank text succeeded")
	}
	if _, err := c.Embed(context.Background(), "text", 4096); err == nil {
		t.Fatal("oversized dimension succeeded")
	}
	if after := len(rec.all()); after != before {
		t.Fatalf("refusals made requests: before %d after %d", before, after)
	}
}

func TestGeminiEmbedHTTPError(t *testing.T) {
	server, _ := newServer(t, func(w http.ResponseWriter, _ *http.Request) {
		respond(w, http.StatusBadRequest, `{"error":{"code":400,"message":"bad embed request","status":"INVALID_ARGUMENT"}}`)
	})
	c := client(server)
	c.Model = DefaultEmbedModel
	_, err := c.Embed(context.Background(), "text", 0)
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != http.StatusBadRequest {
		t.Fatalf("err = %v, want a 400 HTTPError", err)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Fatal("error carries the key")
	}
}

func TestGeminiEmbedRetryOnce(t *testing.T) {
	calls := 0
	server, _ := newServer(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			respond(w, http.StatusServiceUnavailable, `{"error":{"code":503,"message":"try again","status":"UNAVAILABLE"}}`)
			return
		}
		respond(w, http.StatusOK, fmt.Sprintf(`{"embedding":{"values":[%s]}}`, valuesJSON(EmbedDim)))
	})
	c := client(server)
	c.Model = DefaultEmbedModel
	got, err := c.Embed(context.Background(), "text", 0)
	if err != nil || len(got) != EmbedDim {
		t.Fatalf("Embed after retry = %d values, %v", len(got), err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (one retry)", calls)
	}
}
