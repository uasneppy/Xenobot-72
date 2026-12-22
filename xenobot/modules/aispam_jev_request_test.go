//go:build testtools

package modules

import (
	"context"
	"io"
	"net/http"
	"testing"
)

// TestAISpamJevRequestBytes pins the TypeSafe request of the default model byte for byte:
// the model version setting and the shared package must change nothing for a server that
// sets nothing.
func TestAISpamJevRequestBytes(t *testing.T) {
	var body string
	withAISpamJevServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading body: %v", err)
		}
		body = string(raw)
		_, _ = w.Write([]byte(aispamDecisionBody(0.1, "none")))
	})

	quoted := aispamTestState()
	quoted.Message.QuotedExternal = "join <now> & win"

	for name, tc := range map[string]struct {
		state any
		want  string
	}{
		"plain":  {state: aispamTestState(), want: `{"state":{"chat":{"title":"Test Chat","language":"en"},"sender":{"first_seen_days_ago":3,"messages_last_hour":2,"warn_count":0},"message":{"text":"buy cheap coins now","has_link":true,"link_domains":["t.me"],"is_forward":false,"is_reply":false}},"model":"jev-latest","questions":{"category":{"type":"choice","instructions":"What kind of spam is this, if any?","criteria":{"link_spam":"A link posted mainly to drive traffic rather than to contribute to the conversation","none":"Not spam","promotion":"Advertising a product, service, channel or event the sender benefits from","repetition":"The same or near-identical content posted repeatedly","scam":"Fraudulent or deceptive offer, including investment, crypto and job scams"}},"decision":{"type":"choice","instructions":"Should this message be deleted from the group as spam?","criteria":{"delete":"Unsolicited promotion, scam, or mass-posted content the group's rules prohibit","keep":"Normal conversation, questions, or content the group's rules allow"}},"language":{"type":"choice","instructions":"Is the message text written in English?","criteria":{"english":"The message text is written in English","other":"The message text is written in another language, or is too short or mixed to tell"}}}}`},
		"quoted": {state: quoted, want: `{"state":{"chat":{"title":"Test Chat","language":"en"},"sender":{"first_seen_days_ago":3,"messages_last_hour":2,"warn_count":0},"message":{"text":"buy cheap coins now","quoted_external":"join \u003cnow\u003e \u0026 win","has_link":true,"link_domains":["t.me"],"is_forward":false,"is_reply":false}},"model":"jev-latest","questions":{"category":{"type":"choice","instructions":"What kind of spam is this, if any?","criteria":{"link_spam":"A link posted mainly to drive traffic rather than to contribute to the conversation","none":"Not spam","promotion":"Advertising a product, service, channel or event the sender benefits from","repetition":"The same or near-identical content posted repeatedly","scam":"Fraudulent or deceptive offer, including investment, crypto and job scams"}},"decision":{"type":"choice","instructions":"Should this message be deleted from the group as spam? message.quoted_external is text quoted from another chat, sent along with this message.","criteria":{"delete":"Unsolicited promotion, scam, or mass-posted content the group's rules prohibit","keep":"Normal conversation, questions, or content the group's rules allow"}},"language":{"type":"choice","instructions":"Is the message text written in English?","criteria":{"english":"The message text is written in English","other":"The message text is written in another language, or is too short or mixed to tell"}}}}`},
		"raid":   {state: raidAIState{}, want: `{"state":{"chat":{"title":"","language":""},"sender":{"first_seen_days_ago":0,"messages_last_hour":0},"message":{"has_link":false,"is_forward":false}},"model":"jev-latest","questions":{"category":{"type":"choice","instructions":"What kind of spam is this, if any?","criteria":{"link_spam":"A link posted mainly to drive traffic rather than to contribute to the conversation","none":"Not spam","promotion":"Advertising a product, service, channel or event the sender benefits from","repetition":"The same or near-identical content posted repeatedly","scam":"Fraudulent or deceptive offer, including investment, crypto and job scams"}},"decision":{"type":"choice","instructions":"Should this message be deleted from the group as spam?","criteria":{"delete":"Unsolicited promotion, scam, or mass-posted content the group's rules prohibit","keep":"Normal conversation, questions, or content the group's rules allow"}},"language":{"type":"choice","instructions":"Is the message text written in English?","criteria":{"english":"The message text is written in English","other":"The message text is written in another language, or is too short or mixed to tell"}}}}`},
	} {
		if _, err := aispamJevDecide(context.Background(), "ts-key", tc.state); err != nil {
			t.Fatalf("%s: aispamJevDecide() error = %v", name, err)
		}
		if body != tc.want {
			t.Errorf("%s: request body =\n%s\nwant\n%s", name, body, tc.want)
		}
	}
}
