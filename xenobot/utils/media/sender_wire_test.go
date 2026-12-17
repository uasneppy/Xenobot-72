package media

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
)

// wireCall is one request the wire bot's server received: the Bot API method and the form fields as
// Telegram reads them.
type wireCall struct {
	method string
	fields map[string]string
}

// newWireBot is a bot with gotgbot's own client pointed at a local server, so a test sees the request
// Telegram would receive, field by field, and not the parameters the bot handed its client. The
// recording client of the other tests cannot see a keyboard that is encoded as the JSON null.
func newWireBot(t *testing.T) (*gotgbot.Bot, func() []wireCall) {
	t.Helper()
	var (
		mu    sync.Mutex
		calls []wireCall
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("the request is not a multipart form: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		fields := make(map[string]string, len(r.MultipartForm.Value))
		for name, values := range r.MultipartForm.Value {
			if len(values) > 0 {
				fields[name] = values[0]
			}
		}
		mu.Lock()
		calls = append(calls, wireCall{method: r.URL.Path[len("/bottest/"):], fields: fields})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42,"date":1,"chat":{"id":7,"type":"private"}}}`))
	}))
	t.Cleanup(srv.Close)
	bot := &gotgbot.Bot{
		Token: "test",
		BotClient: &gotgbot.BaseBotClient{
			Client:             *srv.Client(),
			DefaultRequestOpts: &gotgbot.RequestOpts{APIURL: srv.URL},
		},
	}
	return bot, func() []wireCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]wireCall(nil), calls...)
	}
}

// TestSendWithoutKeyboardSendsNoReplyMarkup pins the request of a message that has no keyboard. Telegram
// answers a reply_markup of null with 400 "Object expected as reply markup", so a message with no keyboard
// must carry no reply_markup field at all, for every media type the sender knows.
func TestSendWithoutKeyboardSendsNoReplyMarkup(t *testing.T) {
	kinds := map[string]struct {
		msgType int
		method  string
	}{
		"text":       {db.TEXT, "sendMessage"},
		"sticker":    {db.STICKER, "sendSticker"},
		"document":   {db.DOCUMENT, "sendDocument"},
		"photo":      {db.PHOTO, "sendPhoto"},
		"audio":      {db.AUDIO, "sendAudio"},
		"voice":      {db.VOICE, "sendVoice"},
		"video":      {db.VIDEO, "sendVideo"},
		"video note": {db.VIDEO_NOTE, "sendVideoNote"},
		"animation":  {db.ANIMATION, "sendAnimation"},
	}
	for name, kind := range kinds {
		t.Run(name, func(t *testing.T) {
			bot, calls := newWireBot(t)
			if _, err := Send(bot, Content{Text: "hello", FileID: "file-id", MsgType: kind.msgType}, Options{ChatID: 7}); err != nil {
				t.Fatalf("Send: %v", err)
			}
			got := calls()
			if len(got) != 1 || got[0].method != kind.method {
				t.Fatalf("the send made %+v, want one %s", got, kind.method)
			}
			if markup, present := got[0].fields["reply_markup"]; present {
				t.Errorf("%s with no keyboard carries reply_markup=%q, want no reply_markup field", kind.method, markup)
			}
		})
	}

	t.Run("a greeting with no keyboard", func(t *testing.T) {
		bot, calls := newWireBot(t)
		if _, err := SendGreetingMessage(bot, 7, GreetingMessage{Text: "hello", FileID: "file-id", MsgType: db.PHOTO}); err != nil {
			t.Fatalf("SendGreetingMessage: %v", err)
		}
		got := calls()
		if len(got) != 1 || got[0].method != "sendPhoto" {
			t.Fatalf("the greeting made %+v, want one sendPhoto", got)
		}
		if markup, present := got[0].fields["reply_markup"]; present {
			t.Errorf("a greeting with no keyboard carries reply_markup=%q, want no reply_markup field", markup)
		}
	})
}

// TestSendWithKeyboardSendsIt pins that a keyboard still reaches Telegram as it did: a keyboard with a
// button as its rows, and an empty keyboard as the empty object Telegram reads as no keyboard.
func TestSendWithKeyboardSendsIt(t *testing.T) {
	button := &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{{Text: "Rules", Url: "https://example.com/rules"}}}}
	cases := map[string]struct {
		keyboard *gotgbot.InlineKeyboardMarkup
		want     string
	}{
		"a button":          {button, `{"inline_keyboard":[[{"text":"Rules","url":"https://example.com/rules"}]]}`},
		"an empty keyboard": {&gotgbot.InlineKeyboardMarkup{}, `{}`},
	}
	for name, tc := range cases {
		for _, msgType := range []int{db.TEXT, db.PHOTO, db.DOCUMENT, db.STICKER} {
			t.Run(fmt.Sprintf("%s, media type %d", name, msgType), func(t *testing.T) {
				bot, calls := newWireBot(t)
				if _, err := Send(bot, Content{Text: "hello", FileID: "file-id", MsgType: msgType}, Options{ChatID: 7, Keyboard: tc.keyboard}); err != nil {
					t.Fatalf("Send: %v", err)
				}
				got := calls()
				if len(got) != 1 {
					t.Fatalf("the send made %+v, want one request", got)
				}
				if markup := got[0].fields["reply_markup"]; markup != tc.want {
					t.Errorf("%s carries reply_markup=%q, want %q", got[0].method, markup, tc.want)
				}
			})
		}
	}
}
