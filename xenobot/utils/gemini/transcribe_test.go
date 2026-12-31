package gemini

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTranscribe(t *testing.T) {
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"{\"transcript\":\"hi\"}"}]},"finishReason":"STOP"}]}`))
	}))
	defer server.Close()
	client := &Client{APIKey: "k", Model: DefaultModel, Endpoint: server.URL}
	for _, mime := range []string{VideoMP4, "audio/ogg"} {
		reply, err := client.Transcribe(context.Background(), TranscribeRequest{
			Instruction: "write", Clip: Attachment{MIMEType: mime, Data: []byte("x")}, MaxTokens: 10,
		})
		if err != nil || reply.Text != `{"transcript":"hi"}` {
			t.Fatalf("%s: %v %v", mime, reply, err)
		}
	}
	if len(bodies) != 2 || !strings.Contains(bodies[0], `"mediaResolution":"MEDIA_RESOLUTION_LOW"`) ||
		strings.Contains(bodies[1], "mediaResolution") {
		t.Errorf("bodies = %v", bodies)
	}
	// Only a transcription carries video.
	_, err := client.Generate(context.Background(), Request{
		Static: "s", User: "u", MaxTokens: 10, Attachments: []Attachment{{MIMEType: VideoMP4, Data: []byte("x")}},
	})
	if !errors.Is(err, ErrUnsupportedAttachment) {
		t.Errorf("Generate with video = %v", err)
	}
	_, err = client.Transcribe(context.Background(), TranscribeRequest{
		Instruction: "write", Clip: Attachment{MIMEType: "image/png", Data: []byte("x")}, MaxTokens: 10,
	})
	if !errors.Is(err, ErrUnsupportedAttachment) {
		t.Errorf("Transcribe of a picture = %v", err)
	}
}
