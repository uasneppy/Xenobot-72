package extraction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

func TestTemporaryUntilDate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		now      int64
		duration int64
		want     int64
		wantOK   bool
	}{
		{name: "minimum", now: 100, duration: 30, want: 130, wantOK: true},
		{name: "below minimum", now: 100, duration: 29},
		{name: "maximum", now: 100, duration: 366 * 24 * 60 * 60, want: 100 + 366*24*60*60, wantOK: true},
		{name: "above maximum", now: 100, duration: 366*24*60*60 + 1},
		{name: "addition overflow", now: math.MaxInt64 - 29, duration: 30},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := TemporaryUntilDate(tc.now, tc.duration)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("TemporaryUntilDate(%d, %d) = (%d, %v), want (%d, %v)", tc.now, tc.duration, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

type extractionBotCall struct {
	method string
	params map[string]any
}

type extractionBotClient struct {
	calls  []extractionBotCall
	errors map[string]error
}

func (c *extractionBotClient) RequestWithContext(_ context.Context, _ string, method string, params map[string]any, _ *gotgbot.RequestOpts) (json.RawMessage, error) {
	copied := make(map[string]any, len(params))
	for key, value := range params {
		copied[key] = value
	}
	c.calls = append(c.calls, extractionBotCall{method: method, params: copied})

	if err := c.errors[method]; err != nil {
		return nil, err
	}
	switch method {
	case "getChat":
		return json.RawMessage(
			`{"id":555123,"type":"private","first_name":"Fetched","username":"fallbackuser"}`,
		), nil
	case "sendMessage":
		return json.RawMessage(
			`{"message_id":42,"date":1,"chat":{"id":42,"type":"private","first_name":"Tester"}}`,
		), nil
	default:
		return json.RawMessage(`true`), nil
	}
}

func (c *extractionBotClient) GetAPIURL(*gotgbot.RequestOpts) string {
	return gotgbot.DefaultAPIURL
}

func (c *extractionBotClient) FileURL(token string, path string, _ *gotgbot.RequestOpts) string {
	return gotgbot.DefaultAPIURL + "/file/bot" + token + "/" + path
}

func (c *extractionBotClient) callsFor(method string) []extractionBotCall {
	var calls []extractionBotCall
	for _, call := range c.calls {
		if call.method == method {
			calls = append(calls, call)
		}
	}
	return calls
}

func newExtractionBot(client *extractionBotClient) *gotgbot.Bot {
	if client.errors == nil {
		client.errors = make(map[string]error)
	}
	return &gotgbot.Bot{
		Token:     "123:test",
		BotClient: client,
		User: gotgbot.User{
			Id:       123,
			IsBot:    true,
			Username: "ExtractionBot",
		},
	}
}

func newExtractionContext(bot *gotgbot.Bot, text string) *ext.Context {
	user := gotgbot.User{Id: 42, FirstName: "Tester"}
	chat := gotgbot.Chat{Id: 42, Type: "private", FirstName: "Tester"}
	msg := &gotgbot.Message{
		MessageId: 99,
		Date:      1,
		Chat:      chat,
		From:      &user,
		Text:      text,
	}
	return ext.NewContext(bot, &gotgbot.Update{UpdateId: 1, Message: msg}, nil)
}

func TestMain(m *testing.M) {
	cache.SetMarshal(nil)

	dbFile, err := os.CreateTemp("", "xenobot_extraction_test_*.db")
	if err != nil {
		fmt.Printf("temp file creation failed: %v\n", err)
		os.Exit(1)
	}
	dbFileName := dbFile.Name()
	if closeErr := dbFile.Close(); closeErr != nil {
		fmt.Printf("temp file close failed: %v\n", closeErr)
		os.Exit(1)
	}

	sqliteDB, err := gorm.Open(sqlite.Open(dbFileName), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		fmt.Printf("SQLite init failed: %v\n", err)
		os.Exit(1)
	}
	db.DB = sqliteDB

	if err := db.DB.AutoMigrate(&db.User{}, &db.Chat{}, &models.ChannelSettings{}); err != nil {
		fmt.Printf("AutoMigrate failed: %v\n", err)
		os.Exit(1)
	}

	exitCode := m.Run()

	if sqlDB, err := db.DB.DB(); err == nil {
		_ = sqlDB.Close()
	}
	_ = os.Remove(dbFileName)
	os.Exit(exitCode)
}

func TestExtractQuotes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		sentence     string
		matchQuotes  bool
		matchWord    bool
		wantInQuotes string
		wantAfter    string
	}{
		{
			name:         "quoted text extraction",
			sentence:     `"hello world" remaining`,
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "hello world",
			wantAfter:    "remaining",
		},
		{
			name:         "word extraction from sentence",
			sentence:     "firstword rest of text",
			matchQuotes:  false,
			matchWord:    true,
			wantInQuotes: "firstword",
			wantAfter:    "rest of text",
		},
		{
			name:         "empty string both flags true",
			sentence:     "",
			matchQuotes:  true,
			matchWord:    true,
			wantInQuotes: "",
			wantAfter:    "",
		},
		{
			name:         "unmatched opening quote returns empty",
			sentence:     `"hello`,
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "",
			wantAfter:    "",
		},
		{
			name:         "both flags false returns empty",
			sentence:     "some text here",
			matchQuotes:  false,
			matchWord:    false,
			wantInQuotes: "",
			wantAfter:    "",
		},
		{
			name:         "special characters in quotes preserved",
			sentence:     `"hello & <world>" rest`,
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "hello & <world>",
			wantAfter:    "rest",
		},
		{
			name:         "multiline content in quotes via (?s) flag",
			sentence:     "\"hello\nworld\" after",
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "hello\nworld",
			wantAfter:    "after",
		},
		{
			name:         "word with special chars hyphen underscore digits",
			sentence:     "hello-world_123 rest",
			matchQuotes:  false,
			matchWord:    true,
			wantInQuotes: "hello-world_123",
			wantAfter:    "rest",
		},
		{
			name:         "single word no remainder",
			sentence:     "onlyword",
			matchQuotes:  false,
			matchWord:    true,
			wantInQuotes: "onlyword",
			wantAfter:    "",
		},
		{
			name:         "quoted text no remainder",
			sentence:     `"onlythis"`,
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "onlythis",
			wantAfter:    "",
		},
		{
			name:         "matchQuotes takes priority over matchWord when quoted",
			sentence:     `"quoted content" after`,
			matchQuotes:  true,
			matchWord:    true,
			wantInQuotes: "quoted content",
			wantAfter:    "after",
		},
		{
			name:         "matchWord false with unquoted content returns empty",
			sentence:     "some word here",
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "",
			wantAfter:    "",
		},
		{
			name:         "no quotes but matchQuotes=true returns empty",
			sentence:     "hello world",
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "",
			wantAfter:    "",
		},
		{
			name:         "matchWord=true with numbers only",
			sentence:     "12345 rest",
			matchQuotes:  false,
			matchWord:    true,
			wantInQuotes: "12345",
			wantAfter:    "rest",
		},
		{
			name:         "matchWord=true with special chars only",
			sentence:     "+=-_{}[]( ) rest",
			matchQuotes:  false,
			matchWord:    true,
			wantInQuotes: "+=-_{}[](",
			wantAfter:    ") rest",
		},
		{
			// A word ends only at white space, so an at-sign stays inside it.
			name:         "matchWord=true email-like stays one word",
			sentence:     "test@example.com",
			matchQuotes:  false,
			matchWord:    true,
			wantInQuotes: "test@example.com",
			wantAfter:    "",
		},
		{
			name:         "matchQuotes=true starting with space then quote",
			sentence:     ` "hello" after`,
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "",
			wantAfter:    "",
		},
		{
			name:         "empty string matchQuotes only does not panic",
			sentence:     "",
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "",
			wantAfter:    "",
		},
		{
			name:         "empty string matchWord only does not panic",
			sentence:     "",
			matchQuotes:  false,
			matchWord:    true,
			wantInQuotes: "",
			wantAfter:    "",
		},
		{
			name:         "leading whitespace with matchWord strips spaces",
			sentence:     "   word rest",
			matchQuotes:  false,
			matchWord:    true,
			wantInQuotes: "word",
			wantAfter:    "rest",
		},
		{
			name:         "nested quotes extracted as-is",
			sentence:     `"say 'hello'" after`,
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "say 'hello'",
			wantAfter:    "after",
		},
		{
			// The regex \s? only consumes one trailing space; multiple trailing spaces leave
			// the remainder in afterWord.
			name:         "quote with no after and multiple trailing spaces",
			sentence:     `"onlythis"   `,
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "onlythis",
			wantAfter:    "  ",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotIn, gotAfter := ExtractQuotes(tc.sentence, tc.matchQuotes, tc.matchWord)
			if gotIn != tc.wantInQuotes {
				t.Errorf("inQuotes: got %q, want %q", gotIn, tc.wantInQuotes)
			}
			if gotAfter != tc.wantAfter {
				t.Errorf("afterWord: got %q, want %q", gotAfter, tc.wantAfter)
			}
		})
	}
}

func TestIdFromReply(t *testing.T) {
	t.Parallel()

	t.Run("nil ReplyToMessage returns zero and empty string", func(t *testing.T) {
		t.Parallel()
		msg := &gotgbot.Message{
			Text:           "/cmd reason text",
			ReplyToMessage: nil,
		}
		gotId, gotText := IdFromReply(msg)
		if gotId != 0 {
			t.Errorf("userId: got %d, want 0", gotId)
		}
		if gotText != "" {
			t.Errorf("text: got %q, want \"\"", gotText)
		}
	})

	t.Run("valid reply with From set returns sender ID and text", func(t *testing.T) {
		t.Parallel()
		msg := &gotgbot.Message{
			Text: "/cmd reason text",
			ReplyToMessage: &gotgbot.Message{
				From: &gotgbot.User{Id: 42},
			},
		}
		gotId, gotText := IdFromReply(msg)
		if gotId != 42 {
			t.Errorf("userId: got %d, want 42", gotId)
		}
		if gotText != "reason text" {
			t.Errorf("text: got %q, want \"reason text\"", gotText)
		}
	})

	t.Run("reply with no spaces in command text returns sender ID with empty text", func(t *testing.T) {
		t.Parallel()
		msg := &gotgbot.Message{
			Text: "/cmd",
			ReplyToMessage: &gotgbot.Message{
				From: &gotgbot.User{Id: 99},
			},
		}
		gotId, gotText := IdFromReply(msg)
		if gotId != 99 {
			t.Errorf("userId: got %d, want 99", gotId)
		}
		if gotText != "" {
			t.Errorf("text: got %q, want \"\"", gotText)
		}
	})

	t.Run("reply from SenderChat channel returns channel ID", func(t *testing.T) {
		t.Parallel()
		const channelId int64 = -1001234567890
		msg := &gotgbot.Message{
			Text: "/ban spam",
			ReplyToMessage: &gotgbot.Message{
				SenderChat: &gotgbot.Chat{Id: channelId},
			},
		}
		gotId, gotText := IdFromReply(msg)
		if gotId != channelId {
			t.Errorf("userId: got %d, want %d", gotId, channelId)
		}
		if gotText != "spam" {
			t.Errorf("text: got %q, want \"spam\"", gotText)
		}
	})

	t.Run("reply with SenderChat and dummy From prefers chat ID", func(t *testing.T) {
		t.Parallel()
		const channelId int64 = -1001234567891
		msg := &gotgbot.Message{
			Text: "/ban channel spam",
			ReplyToMessage: &gotgbot.Message{
				Chat:       gotgbot.Chat{Id: -10044, Type: "supergroup", Title: "Group"},
				From:       &gotgbot.User{Id: 136817688, IsBot: true, FirstName: "SendAsChannel"},
				SenderChat: &gotgbot.Chat{Id: channelId, Type: "channel", Title: "Sender Channel"},
			},
		}

		gotId, gotText := IdFromReply(msg)
		if gotId != channelId {
			t.Errorf("userId: got %d, want SenderChat ID %d", gotId, channelId)
		}
		if gotText != "channel spam" {
			t.Errorf("text: got %q, want \"channel spam\"", gotText)
		}
	})

	t.Run("reply with multiple spaces preserves full remaining text", func(t *testing.T) {
		t.Parallel()
		msg := &gotgbot.Message{
			Text: "/kick this is the reason",
			ReplyToMessage: &gotgbot.Message{
				From: &gotgbot.User{Id: 77},
			},
		}
		gotId, gotText := IdFromReply(msg)
		if gotId != 77 {
			t.Errorf("userId: got %d, want 77", gotId)
		}
		// SplitN with n=2 means second part is everything after first space
		if gotText != "this is the reason" {
			t.Errorf("text: got %q, want \"this is the reason\"", gotText)
		}
	})

	t.Run("empty text with valid reply returns sender ID and empty text", func(t *testing.T) {
		t.Parallel()
		msg := &gotgbot.Message{
			Text: "",
			ReplyToMessage: &gotgbot.Message{
				From: &gotgbot.User{Id: 55},
			},
		}
		gotId, gotText := IdFromReply(msg)
		if gotId != 55 {
			t.Errorf("userId: got %d, want 55", gotId)
		}
		if gotText != "" {
			t.Errorf("text: got %q, want \"\"", gotText)
		}
	})
}

//nolint:dupl // Intentionally similar table-driven test pattern for different quote scenarios
func TestExtractQuotes_AdditionalEdgeCases(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		sentence     string
		matchQuotes  bool
		matchWord    bool
		wantInQuotes string
		wantAfter    string
	}{
		{
			name:         "single word with matchWord=true extracts word with no after",
			sentence:     "hello",
			matchQuotes:  false,
			matchWord:    true,
			wantInQuotes: "hello",
			wantAfter:    "",
		},
		{
			// The regex \s? only consumes one trailing space; with exactly one trailing
			// space the afterWord captures empty string.
			name:         "quoted with exactly one trailing space yields empty afterWord",
			sentence:     "\"hello\" ",
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "hello",
			wantAfter:    "",
		},
		{
			name:         "multiple quotes only first extracted",
			sentence:     `"first" "second"`,
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "first",
			wantAfter:    `"second"`,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotIn, gotAfter := ExtractQuotes(tc.sentence, tc.matchQuotes, tc.matchWord)
			if gotIn != tc.wantInQuotes {
				t.Errorf("inQuotes: got %q, want %q", gotIn, tc.wantInQuotes)
			}
			if gotAfter != tc.wantAfter {
				t.Errorf("afterWord: got %q, want %q", gotAfter, tc.wantAfter)
			}
		})
	}
}

func TestExtractChatUsesGotgbotGetChatForNumericId(t *testing.T) {
	client := &extractionBotClient{}
	bot := newExtractionBot(client)
	ctx := newExtractionContext(bot, "/chat 555123")

	chat := ExtractChat(bot, ctx)
	if chat == nil {
		t.Fatal("ExtractChat() returned nil, want fetched chat")
	}
	if chat.Id != 555123 {
		t.Fatalf("chat.Id = %d, want 555123", chat.Id)
	}
	if calls := client.callsFor("getChat"); len(calls) != 1 {
		t.Fatalf("getChat calls = %d, want 1", len(calls))
	}
}

func TestExtractChatRepliesWhenNumericChatLookupFails(t *testing.T) {
	client := &extractionBotClient{errors: map[string]error{"getChat": errors.New("chat not found")}}
	bot := newExtractionBot(client)
	ctx := newExtractionContext(bot, "/connect 555123")

	if chat := ExtractChat(bot, ctx); chat != nil {
		t.Fatalf("ExtractChat() = %#v, want nil on lookup failure", chat)
	}
	if calls := client.callsFor("sendMessage"); len(calls) != 1 {
		t.Fatalf("sendMessage calls = %d, want chat-not-found reply", len(calls))
	}
}

func TestExtractChatUsesUsernameLookup(t *testing.T) {
	client := &extractionBotClient{}
	bot := newExtractionBot(client)
	ctx := newExtractionContext(bot, "/connect @fallbackuser")

	chat := ExtractChat(bot, ctx)
	if chat == nil {
		t.Fatal("ExtractChat(username) returned nil, want fetched chat")
	}
	if chat.Id != 555123 {
		t.Fatalf("ExtractChat(username) chat id = %d, want 555123", chat.Id)
	}
	if calls := client.callsFor("getChat"); len(calls) != 1 {
		t.Fatalf("getChat calls = %d, want 1", len(calls))
	}
}

func TestExtractChatRepliesWhenUsernameLookupFails(t *testing.T) {
	client := &extractionBotClient{errors: map[string]error{"getChat": errors.New("chat not found")}}
	bot := newExtractionBot(client)
	ctx := newExtractionContext(bot, "/connect @missing")

	if chat := ExtractChat(bot, ctx); chat != nil {
		t.Fatalf("ExtractChat(username missing) = %#v, want nil", chat)
	}
	if calls := client.callsFor("sendMessage"); len(calls) != 1 {
		t.Fatalf("sendMessage calls = %d, want chat-not-found reply", len(calls))
	}
}

func TestExtractChatWithoutArgumentReplies(t *testing.T) {
	client := &extractionBotClient{}
	bot := newExtractionBot(client)
	ctx := newExtractionContext(bot, "/chat")

	if chat := ExtractChat(bot, ctx); chat != nil {
		t.Fatalf("ExtractChat() = %#v, want nil without argument", chat)
	}
	if calls := client.callsFor("sendMessage"); len(calls) != 1 {
		t.Fatalf("sendMessage calls = %d, want missing chat id reply", len(calls))
	}
}

func TestGetUserIdUsesDatabaseBeforeTelegramFallback(t *testing.T) {
	if err := db.DB.Create(&db.User{UserId: 987654, UserName: "knownuser", Name: "Known"}).Error; err != nil {
		t.Fatalf("Create known user failed: %v", err)
	}
	client := &extractionBotClient{}
	bot := newExtractionBot(client)

	if got := GetUserId(bot, "@knownuser"); got != 987654 {
		t.Fatalf("GetUserId(@knownuser) = %d, want 987654", got)
	}
	if calls := client.callsFor("getChat"); len(calls) != 0 {
		t.Fatalf("getChat calls = %d, want DB hit without Telegram fallback", len(calls))
	}

	if got := GetUserId(bot, "@fallbackuser"); got != 555123 {
		t.Fatalf("GetUserId(@fallbackuser) = %d, want Telegram fallback id 555123", got)
	}
	if calls := client.callsFor("getChat"); len(calls) != 1 {
		t.Fatalf("getChat calls = %d, want one Telegram fallback", len(calls))
	}
}

func TestExtractUserAndTextFromGotgbotMessageShapes(t *testing.T) {
	client := &extractionBotClient{}
	bot := newExtractionBot(client)

	if err := db.DB.Create(&db.User{UserId: 777123, UserName: "extractuser", Name: "Extract"}).Error; err != nil {
		t.Fatalf("Create extract user failed: %v", err)
	}

	t.Run("reply without args uses replied sender", func(t *testing.T) {
		ctx := newExtractionContext(bot, "/ban")
		ctx.EffectiveMessage.ReplyToMessage = &gotgbot.Message{
			From: &gotgbot.User{Id: 1234, FirstName: "Reply Target"},
		}

		gotID, gotText := ExtractUserAndText(bot, ctx)
		if gotID != 1234 || gotText != "" {
			t.Fatalf("ExtractUserAndText(reply) = (%d, %q), want (1234, \"\")", gotID, gotText)
		}
	})

	t.Run("numeric argument preserves reason text", func(t *testing.T) {
		ctx := newExtractionContext(bot, "/ban 555123 repeated spam")

		gotID, gotText := ExtractUserAndText(bot, ctx)
		if gotID != 555123 || gotText != "repeated spam" {
			t.Fatalf("ExtractUserAndText(numeric) = (%d, %q), want (555123, repeated spam)", gotID, gotText)
		}
	})

	t.Run("channel id argument is accepted as id", func(t *testing.T) {
		ctx := newExtractionContext(bot, "/ban -1001234567890 channel raid")

		gotID, gotText := ExtractUserAndText(bot, ctx)
		if gotID != -1001234567890 || gotText != "channel raid" {
			t.Fatalf("ExtractUserAndText(channel) = (%d, %q), want channel id and reason", gotID, gotText)
		}
	})

	t.Run("username argument uses database lookup before API fallback", func(t *testing.T) {
		ctx := newExtractionContext(bot, "/ban @extractuser cached reason")

		gotID, gotText := ExtractUserAndText(bot, ctx)
		if gotID != 777123 || gotText != "cached reason" {
			t.Fatalf("ExtractUserAndText(username) = (%d, %q), want DB user and reason", gotID, gotText)
		}
	})

	t.Run("text mention entity uses embedded user id", func(t *testing.T) {
		ctx := newExtractionContext(bot, "/ban Alice entity reason")
		ctx.EffectiveMessage.Entities = []gotgbot.MessageEntity{
			{
				Type:   "text_mention",
				Offset: 5,
				Length: 5,
				User:   &gotgbot.User{Id: 888999, FirstName: "Alice"},
			},
		}

		gotID, gotText := ExtractUserAndText(bot, ctx)
		if gotID != 888999 || gotText != " entity reason" {
			t.Fatalf("ExtractUserAndText(text mention) = (%d, %q), want mention id and suffix", gotID, gotText)
		}
	})
}

func TestGetUserInfoChecksUsersAndChannels(t *testing.T) {
	if err := db.DB.Create(&db.User{UserId: 888123, UserName: "infouser", Name: "Info User"}).Error; err != nil {
		t.Fatalf("Create info user failed: %v", err)
	}
	if err := db.DB.Create(&models.ChannelSettings{
		ChatId:      -1001234567891,
		Username:    "infochannel",
		ChannelName: "Info Channel",
	}).Error; err != nil {
		t.Fatalf("Create info channel failed: %v", err)
	}

	username, name, found := GetUserInfo(888123)
	if !found || username != "infouser" || name != "Info User" {
		t.Fatalf("GetUserInfo(user) = (%q, %q, %v), want infouser/Info User/true", username, name, found)
	}

	username, name, found = GetUserInfo(-1001234567891)
	if !found || username != "infochannel" || name != "Info Channel" {
		t.Fatalf("GetUserInfo(channel) = (%q, %q, %v), want infochannel/Info Channel/true", username, name, found)
	}

	username, name, found = GetUserInfo(404404)
	if found || username != "" || name != "" {
		t.Fatalf("GetUserInfo(missing) = (%q, %q, %v), want empty/empty/false", username, name, found)
	}
}

func TestExtractTimeParsesValidInputAndRepliesForErrors(t *testing.T) {
	client := &extractionBotClient{}
	bot := newExtractionBot(client)
	ctx := newExtractionContext(bot, "/tban 2h reason")

	banTime, timeStr, reason := ExtractTime(bot, ctx, "2h reason")
	if banTime <= 0 {
		t.Fatalf("banTime = %d, want future unix timestamp", banTime)
	}
	if timeStr != "2 hours" {
		t.Fatalf("timeStr = %q, want 2 hours", timeStr)
	}
	if reason != "reason" {
		t.Fatalf("reason = %q, want reason", reason)
	}
	if calls := client.callsFor("sendMessage"); len(calls) != 0 {
		t.Fatalf("sendMessage calls = %d, want no error reply for valid time", len(calls))
	}

	for _, input := range []string{"", "xh", "2y", "53w"} {
		ExtractTime(bot, ctx, input)
	}
	if calls := client.callsFor("sendMessage"); len(calls) != 4 {
		t.Fatalf("sendMessage calls = %d, want one reply per invalid duration", len(calls))
	}
}

func TestIdFromReply_NilReply(t *testing.T) {
	t.Parallel()

	msg := &gotgbot.Message{
		ReplyToMessage: nil,
	}
	gotId, gotText := IdFromReply(msg)
	if gotId != 0 {
		t.Errorf("expected userId=0 for nil reply, got %d", gotId)
	}
	if gotText != "" {
		t.Errorf("expected empty text for nil reply, got %q", gotText)
	}
}

func TestIdFromReply_NilSender(t *testing.T) {
	t.Parallel()

	// gotgbot Message.GetSender() never returns nil; it always returns &Sender{}.
	// When both From and SenderChat are nil, Sender.Id() returns 0.
	// The function still extracts text from the parent message.
	msg := &gotgbot.Message{
		Text: "/cmd reason",
		ReplyToMessage: &gotgbot.Message{
			From:       nil,
			SenderChat: nil,
		},
	}
	gotId, gotText := IdFromReply(msg)
	if gotId != 0 {
		t.Errorf("expected userId=0 for nil sender, got %d", gotId)
	}
	if gotText != "reason" {
		t.Errorf("expected text 'reason' for nil sender, got %q", gotText)
	}
}

func TestIdFromReply_TextSplitVariations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		text       string
		wantUserId int64
		wantText   string
	}{
		{
			name:       "text with single space split",
			text:       "/cmd reason",
			wantUserId: 42,
			wantText:   "reason",
		},
		{
			// Any run of Unicode white space ends the command; the reason keeps its own.
			name:       "text with tab character split",
			text:       "/cmd\treason here",
			wantUserId: 42,
			wantText:   "reason here",
		},
		{
			name:       "text with multiple consecutive spaces",
			text:       "/cmd  reason  here",
			wantUserId: 42,
			wantText:   "reason  here",
		},
		{
			// Leading white space is skipped, so the first field is the command.
			name:       "text starting with space no command prefix",
			text:       " cmd reason",
			wantUserId: 42,
			wantText:   "reason",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			msg := &gotgbot.Message{
				Text: tc.text,
				ReplyToMessage: &gotgbot.Message{
					From: &gotgbot.User{Id: tc.wantUserId},
				},
			}
			gotId, gotText := IdFromReply(msg)
			if gotId != tc.wantUserId {
				t.Errorf("userId: got %d, want %d", gotId, tc.wantUserId)
			}
			if gotText != tc.wantText {
				t.Errorf("text: got %q, want %q", gotText, tc.wantText)
			}
		})
	}
}

// TestExtractQuotes_WordInAnyScript holds the word form for names outside ASCII: the word is everything up
// to the first white space, whatever its script, digits or punctuation (review B4: the old ASCII-only pattern
// gave "" for "привіт" and "2" for "правила2").
func TestExtractQuotes_WordInAnyScript(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		sentence  string
		wantWord  string
		wantAfter string
	}{
		{name: "ukrainian word", sentence: "привіт", wantWord: "привіт"},
		{name: "ukrainian word with rest", sentence: "правила для всіх", wantWord: "правила", wantAfter: "для всіх"},
		{name: "ukrainian word ending in a digit", sentence: "правила2", wantWord: "правила2"},
		{name: "ukrainian word before an ascii word", sentence: "привіт hello", wantWord: "привіт", wantAfter: "hello"},
		{name: "mixed scripts in one word", sentence: "faq-питання rest", wantWord: "faq-питання", wantAfter: "rest"},
		{name: "japanese word", sentence: "日本語 テスト", wantWord: "日本語", wantAfter: "テスト"},
		{name: "emoji word", sentence: "🔥 fire", wantWord: "🔥", wantAfter: "fire"},
		{name: "leading hash and ampersand kept", sentence: "#c&a rest", wantWord: "#c&a", wantAfter: "rest"},
		{name: "no-break space ends the word", sentence: "привіт\u00a0світ", wantWord: "привіт", wantAfter: "світ"},
		{name: "only white space", sentence: " \t\n", wantWord: ""},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotWord, gotAfter := ExtractQuotes(tc.sentence, false, true)
			if gotWord != tc.wantWord {
				t.Errorf("word: got %q, want %q", gotWord, tc.wantWord)
			}
			if gotAfter != tc.wantAfter {
				t.Errorf("afterWord: got %q, want %q", gotAfter, tc.wantAfter)
			}
		})
	}
}

//nolint:dupl // Test functions intentionally similar for clarity
func TestExtractQuotes_UnicodeContent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		sentence     string
		matchQuotes  bool
		matchWord    bool
		wantInQuotes string
		wantAfter    string
	}{
		{
			name:         "unicode word extracted correctly",
			sentence:     `"café" remaining`,
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "café",
			wantAfter:    "remaining",
		},
		{
			name:         "unicode content in quotes fully extracted",
			sentence:     `"日本語テスト" after`,
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "日本語テスト",
			wantAfter:    "after",
		},
		{
			name:         "emoji in quotes extracted correctly",
			sentence:     `"hello 🌍" world`,
			matchQuotes:  true,
			matchWord:    false,
			wantInQuotes: "hello 🌍",
			wantAfter:    "world",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotIn, gotAfter := ExtractQuotes(tc.sentence, tc.matchQuotes, tc.matchWord)
			if gotIn != tc.wantInQuotes {
				t.Errorf("inQuotes: got %q, want %q", gotIn, tc.wantInQuotes)
			}
			if gotAfter != tc.wantAfter {
				t.Errorf("afterWord: got %q, want %q", gotAfter, tc.wantAfter)
			}
		})
	}
}

func TestParseTemporaryDuration(t *testing.T) {
	t.Parallel()

	const now int64 = 1_700_000_000

	tests := []struct {
		name        string
		input       string
		wantBanTime int64
		wantTimeStr string
		wantReason  string
		wantErr     error
	}{
		{
			name:        "minutes with reason",
			input:       "15m repeated spam",
			wantBanTime: now + 15*60,
			wantTimeStr: "15 minutes",
			wantReason:  "repeated spam",
		},
		{
			name:        "hours without reason",
			input:       "2h",
			wantBanTime: now + 2*60*60,
			wantTimeStr: "2 hours",
		},
		{
			name:        "days joins multi word reason",
			input:       "3d raid cleanup needed",
			wantBanTime: now + 3*24*60*60,
			wantTimeStr: "3 days",
			wantReason:  "raid cleanup needed",
		},
		{
			name:        "weeks",
			input:       "4w long cooldown",
			wantBanTime: now + 4*7*24*60*60,
			wantTimeStr: "4 weeks",
			wantReason:  "long cooldown",
		},
		{
			name:    "empty input",
			input:   " \t\n ",
			wantErr: errNoTimeSpecified,
		},
		{
			name:    "invalid amount",
			input:   "xw bad amount",
			wantErr: errInvalidTimeAmount,
		},
		{
			name:    "invalid type",
			input:   "10y bad unit",
			wantErr: errInvalidTimeType,
		},
		{
			name:        "maximum duration",
			input:       "366d longest temporary ban",
			wantBanTime: now + 366*24*60*60,
			wantTimeStr: "366 days",
			wantReason:  "longest temporary ban",
		},
		{
			name:    "over maximum duration",
			input:   "367d too long",
			wantErr: errTimeLimitExceeded,
		},
		{
			name:    "zero amount",
			input:   "0h already elapsed",
			wantErr: errInvalidTimeAmount,
		},
		{
			name:    "negative amount",
			input:   "-1h already elapsed",
			wantErr: errInvalidTimeAmount,
		},
		{
			name:    "multiplication overflow",
			input:   "9223372036854775807w too large",
			wantErr: errTimeLimitExceeded,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			gotBanTime, gotTimeStr, gotReason, gotErr := parseTemporaryDuration(tc.input, now)
			if !errors.Is(gotErr, tc.wantErr) {
				t.Fatalf("parseTemporaryDuration() err = %v, want %v", gotErr, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if gotBanTime != tc.wantBanTime {
				t.Fatalf("banTime = %d, want %d", gotBanTime, tc.wantBanTime)
			}
			if gotTimeStr != tc.wantTimeStr {
				t.Fatalf("timeStr = %q, want %q", gotTimeStr, tc.wantTimeStr)
			}
			if gotReason != tc.wantReason {
				t.Fatalf("reason = %q, want %q", gotReason, tc.wantReason)
			}
		})
	}
}

func TestExtractUserAndTextExplicitTargetBeatsReply(t *testing.T) {
	client := &extractionBotClient{}
	bot := newExtractionBot(client)

	if err := db.DB.Create(&db.User{UserId: 777124, UserName: "explicitextract", Name: "Explicit"}).Error; err != nil {
		t.Fatalf("Create explicit user failed: %v", err)
	}

	withReply := func(text string) *ext.Context {
		ctx := newExtractionContext(bot, text)
		ctx.EffectiveMessage.ReplyToMessage = &gotgbot.Message{
			MessageId: 50,
			From:      &gotgbot.User{Id: 1234, FirstName: "Reply Target"},
		}
		return ctx
	}

	t.Run("username beats the reply", func(t *testing.T) {
		gotID, gotText := ExtractUserAndText(bot, withReply("/ban @explicitextract cached reason"))
		if gotID != 777124 || gotText != "cached reason" {
			t.Fatalf("ExtractUserAndText = (%d, %q), want (777124, cached reason)", gotID, gotText)
		}
	})

	t.Run("text mention beats the reply", func(t *testing.T) {
		ctx := withReply("/ban Alice entity reason")
		ctx.EffectiveMessage.Entities = []gotgbot.MessageEntity{
			{Type: "text_mention", Offset: 5, Length: 5, User: &gotgbot.User{Id: 888999, FirstName: "Alice"}},
		}
		gotID, gotText := ExtractUserAndText(bot, ctx)
		if gotID != 888999 || gotText != " entity reason" {
			t.Fatalf("ExtractUserAndText = (%d, %q), want (888999, \" entity reason\")", gotID, gotText)
		}
	})

	t.Run("numeric id beats the reply", func(t *testing.T) {
		gotID, gotText := ExtractUserAndText(bot, withReply("/ban 555123 repeated spam"))
		if gotID != 555123 || gotText != "repeated spam" {
			t.Fatalf("ExtractUserAndText = (%d, %q), want (555123, repeated spam)", gotID, gotText)
		}
	})

	t.Run("plain words fall back to the reply", func(t *testing.T) {
		gotID, gotText := ExtractUserAndText(bot, withReply("/ban spam words"))
		if gotID != 1234 || gotText != "spam words" {
			t.Fatalf("ExtractUserAndText = (%d, %q), want (1234, spam words)", gotID, gotText)
		}
	})

	t.Run("unresolved username is refused", func(t *testing.T) {
		before := len(client.callsFor("sendMessage"))
		client.errors["getChat"] = errors.New("chat not found")
		defer delete(client.errors, "getChat")
		gotID, _ := ExtractUserAndText(bot, withReply("/ban @nobodyholdsthis reason"))
		if gotID != -1 {
			t.Fatalf("ExtractUserAndText(unknown) = %d, want -1", gotID)
		}
		if got := len(client.callsFor("sendMessage")) - before; got != 1 {
			t.Fatalf("sendMessage calls = %d, want the not-found reply", got)
		}
	})
}

func TestReplyTarget(t *testing.T) {
	plain := &gotgbot.Message{MessageId: 50, From: &gotgbot.User{Id: 1234}}
	topicRoot := &gotgbot.Message{MessageId: 70, From: &gotgbot.User{Id: 5}, ForumTopicCreated: &gotgbot.ForumTopicCreated{Name: "t"}}
	threadRoot := &gotgbot.Message{MessageId: 80, From: &gotgbot.User{Id: 6}}

	tests := []struct {
		name string
		msg  *gotgbot.Message
		want *gotgbot.Message
	}{
		{name: "nil message", msg: nil, want: nil},
		{name: "no reply", msg: &gotgbot.Message{MessageId: 1}, want: nil},
		{name: "plain reply", msg: &gotgbot.Message{MessageId: 1, ReplyToMessage: plain}, want: plain},
		{name: "topic creation message", msg: &gotgbot.Message{MessageId: 1, ReplyToMessage: topicRoot}, want: nil},
		{
			name: "topic message implicitly replying to its thread root",
			msg:  &gotgbot.Message{MessageId: 1, IsTopicMessage: true, MessageThreadId: 80, ReplyToMessage: threadRoot},
			want: nil,
		},
		{
			name: "reply to a reply thread root outside a forum",
			msg:  &gotgbot.Message{MessageId: 1, MessageThreadId: 80, ReplyToMessage: threadRoot},
			want: threadRoot,
		},
		{
			name: "topic message replying to another message",
			msg:  &gotgbot.Message{MessageId: 1, IsTopicMessage: true, MessageThreadId: 80, ReplyToMessage: plain},
			want: plain,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ReplyTarget(tc.msg); got != tc.want {
				t.Fatalf("ReplyTarget() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestExtractUserAndTextForumImplicitReply(t *testing.T) {
	client := &extractionBotClient{}
	bot := newExtractionBot(client)
	if err := db.DB.Create(&db.User{UserId: 777125, UserName: "forumextract", Name: "Forum"}).Error; err != nil {
		t.Fatalf("Create forum user failed: %v", err)
	}

	inTopic := func(text string) *ext.Context {
		ctx := newExtractionContext(bot, text)
		ctx.EffectiveMessage.IsTopicMessage = true
		ctx.EffectiveMessage.MessageThreadId = 70
		ctx.EffectiveMessage.ReplyToMessage = &gotgbot.Message{
			MessageId:         70,
			From:              &gotgbot.User{Id: 5555, FirstName: "Topic Creator"},
			ForumTopicCreated: &gotgbot.ForumTopicCreated{Name: "topic"},
		}
		return ctx
	}

	if gotID, gotText := ExtractUserAndText(bot, inTopic("/ban")); gotID != 0 || gotText != "" {
		t.Fatalf("ExtractUserAndText(/ban in topic) = (%d, %q), want (0, \"\")", gotID, gotText)
	}
	if gotID, _ := ExtractUserAndText(bot, inTopic("/ban spam words")); gotID != 0 {
		t.Fatalf("ExtractUserAndText(/ban spam words in topic) = %d, want 0", gotID)
	}
	if gotID, gotText := ExtractUserAndText(bot, inTopic("/ban @forumextract reason")); gotID != 777125 || gotText != "reason" {
		t.Fatalf("ExtractUserAndText(/ban @name in topic) = (%d, %q), want (777125, reason)", gotID, gotText)
	}
	if gotID, gotText := ExtractUserAndText(bot, inTopic("/ban 555123 reason")); gotID != 555123 || gotText != "reason" {
		t.Fatalf("ExtractUserAndText(/ban id in topic) = (%d, %q), want (555123, reason)", gotID, gotText)
	}
	if gotID, _ := IdFromReply(inTopic("/ban").EffectiveMessage); gotID != 0 {
		t.Fatalf("IdFromReply(topic creation message) = %d, want 0", gotID)
	}
}
