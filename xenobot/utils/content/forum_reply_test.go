//go:build testtools

package content

import (
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
)

// TestExtractWelcomeInForumTopic pins UTL-02: in a forum topic Telegram sets reply_to_message to
// the topic's forum_topic_created service message (or the thread root) on a message that is not
// an explicit reply, so /setwelcome and /setgoodbye with inline text must read the command's own
// text and not take the reply branch.
func TestExtractWelcomeInForumTopic(t *testing.T) {
	t.Parallel()
	cases := map[string]*gotgbot.Message{
		"topic created service message": {
			Text: "/setwelcome Hello {first}!", IsTopicMessage: true, MessageThreadId: 77,
			ReplyToMessage: &gotgbot.Message{MessageId: 77, ForumTopicCreated: &gotgbot.ForumTopicCreated{Name: "Topic"}},
		},
		"thread root": {
			Text: "/setwelcome Hello {first}!", IsTopicMessage: true, MessageThreadId: 78,
			ReplyToMessage: &gotgbot.Message{MessageId: 78, Text: "root"},
		},
	}
	for name, msg := range cases {
		got := ExtractWelcome(msg, "welcome", "en")
		if got.DataType != db.TEXT || !strings.Contains(got.Text, "Hello {first}!") {
			t.Errorf("%s: ExtractWelcome = (%q, %d), want the inline text as TEXT", name, got.Text, got.DataType)
		}
	}

	// A real reply in a topic still takes the replied message's content.
	reply := &gotgbot.Message{
		Text: "/setwelcome", IsTopicMessage: true, MessageThreadId: 79,
		ReplyToMessage: &gotgbot.Message{MessageId: 90, Text: "Replied welcome"},
	}
	if got := ExtractWelcome(reply, "welcome", "en"); got.DataType != db.TEXT || !strings.Contains(got.Text, "Replied welcome") {
		t.Errorf("a real reply in a topic: ExtractWelcome = (%q, %d), want the replied text", got.Text, got.DataType)
	}
}
