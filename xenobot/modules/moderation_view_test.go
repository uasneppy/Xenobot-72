//go:build testtools

package modules

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// externalChannelReply is an external reply to a post of a channel with the title.
func externalChannelReply(title string) *gotgbot.ExternalReplyInfo {
	channel := gotgbot.Chat{Id: -1009000000001, Type: "channel", Title: title}
	return &gotgbot.ExternalReplyInfo{
		Origin: gotgbot.MessageOriginChannel{Chat: channel, MessageId: 5},
		Chat:   &channel,
	}
}

func TestModerationViewOf(t *testing.T) {
	chat := gotgbot.Chat{Id: -1001234, Type: "supergroup", Title: "Home"}
	for _, tc := range []struct {
		name string
		msg  *gotgbot.Message
		want moderationView
	}{
		{name: "nil"},
		{name: "plain text", msg: &gotgbot.Message{Chat: chat, Text: " hello "}, want: moderationView{Own: "hello"}},
		{
			name: "caption with a text link",
			msg: &gotgbot.Message{Chat: chat, Caption: "see this", CaptionEntities: []gotgbot.MessageEntity{
				{Type: "text_link", Offset: 0, Length: 3, Url: "https://hidden.example"},
			}},
			want: moderationView{Own: "see this\nhttps://hidden.example"},
		},
		{
			name: "poll question and options",
			msg: &gotgbot.Message{Chat: chat, Poll: &gotgbot.Poll{
				Question: "Which one?", Options: []gotgbot.PollOption{{Text: "red"}, {Text: "blue"}},
			}},
			want: moderationView{Own: "Which one?\nred\nblue"},
		},
		{
			name: "poll description and quiz explanation with their link targets",
			msg: &gotgbot.Message{Chat: chat, Poll: &gotgbot.Poll{
				Question: "Which one?", Options: []gotgbot.PollOption{{Text: "red"}},
				Description: "read this", DescriptionEntities: []gotgbot.MessageEntity{
					{Type: "text_link", Offset: 0, Length: 4, Url: "https://about.example"},
				},
				Explanation: "see t.me/answer", ExplanationEntities: []gotgbot.MessageEntity{
					{Type: "url", Offset: 4, Length: 11},
				},
			}},
			want: moderationView{Own: "Which one?\nred\nread this\nsee t.me/answer\nhttps://about.example\nt.me/answer"},
		},
		{
			name: "external quote of a channel",
			msg: &gotgbot.Message{
				Chat: chat, Text: "lol", ExternalReply: externalChannelReply("Cheap Coins"),
				Quote: &gotgbot.TextQuote{Text: "join now", Entities: []gotgbot.MessageEntity{
					{Type: "text_link", Offset: 0, Length: 4, Url: "https://t.me/coins"},
				}},
			},
			want: moderationView{Own: "lol", QuotedExternal: "join now\nhttps://t.me/coins\nCheap Coins"},
		},
		{
			name: "external quote of a chat",
			msg: &gotgbot.Message{
				Chat: chat, Quote: &gotgbot.TextQuote{Text: "join now"},
				ExternalReply: &gotgbot.ExternalReplyInfo{Origin: gotgbot.MessageOriginChat{
					SenderChat: gotgbot.Chat{Id: -1009000000002, Type: "supergroup", Title: "Other Group"},
				}},
			},
			want: moderationView{QuotedExternal: "join now\nOther Group"},
		},
		{
			name: "external quote of a hidden user has no title",
			msg: &gotgbot.Message{
				Chat: chat, Text: "lol", Quote: &gotgbot.TextQuote{Text: "join now"},
				ExternalReply: &gotgbot.ExternalReplyInfo{Origin: gotgbot.MessageOriginHiddenUser{SenderUserName: "Someone"}},
			},
			want: moderationView{Own: "lol", QuotedExternal: "join now"},
		},
		{
			name: "quote of this group",
			msg:  &gotgbot.Message{Chat: chat, Text: "lol", Quote: &gotgbot.TextQuote{Text: "join now"}},
			want: moderationView{Own: "lol"},
		},
		{
			name: "external reply inside this group, another topic",
			msg: &gotgbot.Message{
				Chat: chat, Text: "lol", Quote: &gotgbot.TextQuote{Text: "join now"},
				ExternalReply: &gotgbot.ExternalReplyInfo{
					Origin: gotgbot.MessageOriginUser{SenderUser: gotgbot.User{Id: 7}}, Chat: &chat,
				},
			},
			want: moderationView{Own: "lol"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := moderationViewOf(tc.msg); got != tc.want {
				t.Fatalf("moderationViewOf() = %#v, want %#v", got, tc.want)
			}
		})
	}

	both := moderationView{Own: "a", QuotedExternal: "b"}
	if got := both.MatchText(); got != "a\nb" {
		t.Errorf("MatchText() = %q", got)
	}
	if got := (moderationView{QuotedExternal: "b"}).MatchText(); got != "b" {
		t.Errorf("MatchText() without own text = %q", got)
	}
	moved := []moderationView{both, {Own: "a\nb"}, {QuotedExternal: "a\nb"}, {Own: "ab"}}
	seen := map[string]bool{}
	for _, view := range moved {
		hash := view.Hash()
		if len(hash) != 16 || seen[hash] {
			t.Errorf("Hash(%#v) = %q, want 16 hex digits unlike the others", view, hash)
		}
		seen[hash] = true
	}
}

// TestBlacklistJudgesQuotesAndPolls drives the blacklist watcher through the dispatcher.
func TestBlacklistJudgesQuotesAndPolls(t *testing.T) {
	chat := gotgbot.Chat{Id: blacklistApplyChat(t), Type: "supergroup", Title: "Home"}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", chat.Id).Delete(&models.ChatModRecord{}) })
	blacklistApplySeed(t, chat.Id, "none", "casino")

	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadBlacklists(dispatcher)

	sender := &gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Member"}
	quote := &gotgbot.TextQuote{Text: "best casino in town"}
	for i, tc := range []struct {
		name    string
		msg     gotgbot.Message
		deleted bool
	}{
		{"external quote", gotgbot.Message{Text: "lol", Quote: quote, ExternalReply: externalChannelReply("News")}, true},
		{"external chat title", gotgbot.Message{Text: "lol", ExternalReply: externalChannelReply("Casino Royal")}, true},
		{"external quote and no own text", gotgbot.Message{
			Sticker: &gotgbot.Sticker{}, Quote: quote, ExternalReply: externalChannelReply("News"),
		}, true},
		{"poll option", gotgbot.Message{Poll: &gotgbot.Poll{
			Question: "Where?", Options: []gotgbot.PollOption{{Text: "home"}, {Text: "casino"}},
		}}, true},
		{"poll description", gotgbot.Message{Poll: &gotgbot.Poll{Question: "Where?", Description: "to the casino"}}, true},
		{"poll explanation link", gotgbot.Message{Poll: &gotgbot.Poll{
			Question: "Where?", Explanation: "here", ExplanationEntities: []gotgbot.MessageEntity{
				{Type: "text_link", Offset: 0, Length: 4, Url: "https://casino.example"},
			},
		}}, true},
		{"link button", *buttonMessage(gotgbot.InlineKeyboardButton{Text: "Play now", Url: "https://casino.example"}), true},
		{"rich message", *rich(chat, gotgbot.RichBlockParagraph{Text: gotgbot.RichTextString("the casino")}), true},
		{"quote of this group", gotgbot.Message{Text: "lol", Quote: quote}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := tc.msg
			msg.MessageId, msg.Date, msg.Chat, msg.From = int64(100+i), 1, chat, sender
			before := len(client.callsFor("deleteMessage"))
			if err := dispatcher.ProcessUpdate(bot, &gotgbot.Update{UpdateId: msg.MessageId, Message: &msg}, nil); err != nil {
				t.Fatalf("ProcessUpdate() error = %v", err)
			}
			deletes := client.callsFor("deleteMessage")[before:]
			if !tc.deleted {
				if len(deletes) != 0 {
					t.Fatalf("deleteMessage calls = %d, want none", len(deletes))
				}
				return
			}
			if len(deletes) != 1 || fmt.Sprint(deletes[0].Params["message_id"]) != fmt.Sprint(msg.MessageId) {
				t.Fatalf("deleteMessage calls = %v, want message %d", deletes, msg.MessageId)
			}
		})
	}
}

// goldenViewPlainRequest is the whole TypeSafe request for a plain text message, recorded before the
// message view existed. A message with no poll and no external quote must keep sending these bytes.
const goldenViewPlainRequest = `{"state":{"chat":{"title":"View Chat","language":"uk"},"sender":{"first_seen_days_ago":0,"messages_last_hour":1,"warn_count":0},"message":{"text":"see https://a.example today","has_link":true,"link_domains":["a.example"],"is_forward":false,"is_reply":false}},"model":"jev-latest","questions":{"category":{"type":"choice","instructions":"What kind of spam is this, if any?","criteria":{"link_spam":"A link posted mainly to drive traffic rather than to contribute to the conversation","none":"Not spam","promotion":"Advertising a product, service, channel or event the sender benefits from","repetition":"The same or near-identical content posted repeatedly","scam":"Fraudulent or deceptive offer, including investment, crypto and job scams"}},"decision":{"type":"choice","instructions":"Should this message be deleted from the group as spam?","criteria":{"delete":"Unsolicited promotion, scam, or mass-posted content the group's rules prohibit","keep":"Normal conversation, questions, or content the group's rules allow"}},"language":{"type":"choice","instructions":"Is the message text written in English?","criteria":{"english":"The message text is written in English","other":"The message text is written in another language, or is too short or mixed to tell"}}}}`

// TestAISpamJudgesQuotesAndPolls reads the request the TypeSafe stand-in receives.
func TestAISpamJudgesQuotesAndPolls(t *testing.T) {
	resetAISpamRuntime()
	withAISpamTestConfig(t, "typesafe-test-key", true, 0)

	var (
		mu     sync.Mutex
		bodies []string
	)
	withAISpamJevServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading body: %v", err)
		}
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		_, _ = w.Write([]byte(aispamDecisionBody(0.1, "none")))
	})

	bot := newModuleTestBot(newModuleBotClient())
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadAISpam(dispatcher)

	// ask runs one message of a fresh member in a fresh group and returns the requests it caused.
	ask := func(t *testing.T, msg gotgbot.Message) []string {
		t.Helper()
		chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "View Chat"}
		if err := aispam.SetAISpamEnabled(chat.Id, true); err != nil {
			t.Fatalf("SetAISpamEnabled() error = %v", err)
		}
		t.Cleanup(func() { db.DB.Where("chat_id = ?", chat.Id).Delete(&models.AISpamSettings{}) })
		msg.MessageId, msg.Date, msg.Chat = 7, 1, chat
		msg.From = &gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Member"}
		mu.Lock()
		bodies = nil
		mu.Unlock()
		aispamProcessRawUpdate(t, dispatcher, bot, &gotgbot.Update{UpdateId: 7, Message: &msg})
		waitAISpamChecks()
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), bodies...)
	}

	type sent struct {
		State struct {
			Message map[string]any `json:"message"`
		} `json:"state"`
		Questions map[string]aispamJevQuestion `json:"questions"`
	}
	decode := func(t *testing.T, requests []string) sent {
		t.Helper()
		if len(requests) != 1 {
			t.Fatalf("provider requests = %d, want 1", len(requests))
		}
		var body sent
		if err := json.Unmarshal([]byte(requests[0]), &body); err != nil {
			t.Fatalf("decoding the request: %v", err)
		}
		return body
	}
	const plainInstructions = "Should this message be deleted from the group as spam?"

	t.Run("plain text", func(t *testing.T) {
		requests := ask(t, gotgbot.Message{Text: "see https://a.example today"})
		if len(requests) != 1 || requests[0] != goldenViewPlainRequest {
			t.Fatalf("request =\n%s\nwant\n%s", requests, goldenViewPlainRequest)
		}
	})

	t.Run("external quote", func(t *testing.T) {
		body := decode(t, ask(t, gotgbot.Message{
			Text: "lol", ExternalReply: externalChannelReply("Cheap Coins"),
			Quote: &gotgbot.TextQuote{Text: "join https://scam.example/x " + strings.Repeat("я", aispamMaxMessageLen), Entities: []gotgbot.MessageEntity{
				{Type: "text_link", Offset: 0, Length: 4, Url: "https://hidden.example"},
			}},
		}))
		quoted, _ := body.State.Message["quoted_external"].(string)
		if !strings.HasPrefix(quoted, "join https://scam.example/x") || len([]rune(quoted)) > aispamMaxMessageLen+1 {
			t.Errorf("quoted_external = %d runes, %.60q", len([]rune(quoted)), quoted)
		}
		if body.State.Message["text"] != "lol" || body.State.Message["has_link"] != true {
			t.Errorf("message = %v", body.State.Message["text"])
		}
		if got := fmt.Sprint(body.State.Message["link_domains"]); got != "[scam.example hidden.example]" {
			t.Errorf("link_domains = %s", got)
		}
		if got := body.Questions["decision"].Instructions; !strings.HasPrefix(got, plainInstructions) ||
			!strings.Contains(got, "quoted_external") {
			t.Errorf("instructions = %q", got)
		}
	})

	t.Run("external quote and no own text", func(t *testing.T) {
		body := decode(t, ask(t, gotgbot.Message{
			Sticker: &gotgbot.Sticker{}, ExternalReply: externalChannelReply("Cheap Coins"),
			Quote: &gotgbot.TextQuote{Text: "join now"},
		}))
		if got := body.State.Message["quoted_external"]; got != "join now\nCheap Coins" {
			t.Errorf("quoted_external = %v", got)
		}
		if _, ok := body.State.Message["text"]; ok {
			t.Errorf("text = %v, want none", body.State.Message["text"])
		}
	})

	t.Run("poll", func(t *testing.T) {
		body := decode(t, ask(t, gotgbot.Message{Poll: &gotgbot.Poll{
			Question: "/aispam earning?", Options: []gotgbot.PollOption{{Text: "yes t.me/scam"}, {Text: "no"}},
		}}))
		if got := body.State.Message["text"]; got != "/aispam earning?\nyes t.me/scam\nno" {
			t.Errorf("text = %v", got)
		}
		if _, ok := body.State.Message["quoted_external"]; ok {
			t.Error("a poll sent quoted_external")
		}
		if got := body.Questions["decision"].Instructions; got != plainInstructions {
			t.Errorf("instructions = %q", got)
		}
	})

	t.Run("poll description and explanation", func(t *testing.T) {
		body := decode(t, ask(t, gotgbot.Message{Poll: &gotgbot.Poll{
			Question: "Which one?", Options: []gotgbot.PollOption{{Text: "red"}},
			Description: "read this", DescriptionEntities: []gotgbot.MessageEntity{
				{Type: "text_link", Offset: 0, Length: 4, Url: "https://about.example"},
			},
			Explanation: "because", ExplanationEntities: []gotgbot.MessageEntity{
				{Type: "text_link", Offset: 0, Length: 7, Url: "https://answer.example"},
			},
		}}))
		if got := body.State.Message["text"]; got != "Which one?\nred\nread this\nbecause" {
			t.Errorf("text = %v", got)
		}
		if got := fmt.Sprint(body.State.Message["link_domains"]); got != "[about.example answer.example]" {
			t.Errorf("link_domains = %s", got)
		}
	})
}

// TestAISpamQuoteStaysOutOfHistoryAndIsMirroredApart: what a member quotes from another chat
// is not their own message, so it never joins their recent texts, and the owner's audit copy
// labels it and cuts it on its own.
func TestAISpamQuoteStaysOutOfHistoryAndIsMirroredApart(t *testing.T) {
	resetAISpamRuntime()
	withMiniredis(t)
	const dumpChatID = -100998
	withAISpamTestConfig(t, "typesafe-test-key", true, dumpChatID)

	var (
		mu     sync.Mutex
		bodies []string
	)
	withAISpamJevServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading body: %v", err)
		}
		mu.Lock()
		bodies = append(bodies, string(raw))
		probability := 0.1
		if len(bodies) == 1 {
			probability = 0.99
		}
		mu.Unlock()
		_, _ = w.Write([]byte(aispamDecisionBody(probability, "scam")))
	})

	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Quote Chat"}
	if err := aispam.SetAISpamEnabled(chat.Id, true); err != nil {
		t.Fatalf("SetAISpamEnabled() error = %v", err)
	}
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chat.Id).Delete(&models.AISpamSettings{})
		db.DB.Where("chat_id = ?", chat.Id).Delete(&models.ChatModRecord{})
	})
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadAISpam(dispatcher)

	sender := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Member"}
	aispamProcessRawUpdate(t, dispatcher, bot, &gotgbot.Update{UpdateId: 1, Message: &gotgbot.Message{
		MessageId: 1, Date: 1, Chat: chat, From: &sender,
		Text:          strings.Repeat("o", aispamMaxMessageLen+100),
		ExternalReply: externalChannelReply("Cheap Coins"),
		Quote:         &gotgbot.TextQuote{Text: "quoted bait"},
	}})
	waitAISpamChecks()
	aispamProcessUpdate(t, dispatcher, bot, chat, sender, 2, "a plain follow-up")
	waitAISpamChecks()

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(bodies))
	}
	if !strings.Contains(bodies[1], "recent_from_sender") || strings.Contains(bodies[1], "quoted bait") ||
		strings.Contains(bodies[1], "Cheap Coins") {
		t.Errorf("second request = %s, want the sender's own history and nothing quoted", bodies[1])
	}

	var mirrors []string
	for _, call := range client.callsFor("sendMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == fmt.Sprint(dumpChatID) {
			mirrors = append(mirrors, fmt.Sprint(call.Params["text"]))
		}
	}
	if len(mirrors) != 1 {
		t.Fatalf("audit mirrors = %d, want 1", len(mirrors))
	}
	own, quoted, found := strings.Cut(mirrors[0], "\n<b>Quoted from another chat:</b>\n")
	if !found || quoted != "quoted bait\nCheap Coins" || strings.Contains(own, "quoted bait") {
		t.Errorf("audit mirror = %.120q ... quoted block %q", own, quoted)
	}
}
