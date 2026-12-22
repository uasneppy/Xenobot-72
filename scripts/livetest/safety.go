package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/joho/godotenv"
)

var tokenShape = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)

// checkToken refuses a missing token and the token of the real bot. The real bot
// is recognised by its number, the part before the colon, so an older or newer
// secret of the same bot is refused too. No message holds a token.
func checkToken(token string, cfg config) error {
	if token == "" {
		return errors.New("set LIVETEST_TOKEN to the token of your THROWAWAY bot first (see README.md)")
	}
	if !tokenShape.MatchString(token) {
		return errors.New("LIVETEST_TOKEN does not look like a bot token. Copy it again from @BotFather")
	}
	id, _, _ := strings.Cut(token, ":")
	sameBot := func(other string) bool {
		otherID, _, _ := strings.Cut(strings.TrimSpace(other), ":")
		return otherID == id
	}
	const refusal = "refusing to start: LIVETEST_TOKEN is the bot in BOT_TOKEN (%s). " +
		"This test changes group members and answers join requests, so it must never run on your real bot. " +
		"Make a new throwaway bot with @BotFather"
	if sameBot(cfg.getenv("BOT_TOKEN")) {
		return fmt.Errorf(refusal, "from the environment")
	}
	for dir := cfg.dir; ; dir = filepath.Dir(dir) {
		path := filepath.Join(dir, ".env")
		data, err := os.ReadFile(path)
		switch {
		// A folder called .env (a Python environment) holds no BOT_TOKEN.
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.EISDIR):
		case err != nil:
			return fmt.Errorf("refusing to start: cannot read %s to check it does not hold this bot", path)
		default:
			// The parse error is dropped on purpose: it can quote a secret.
			values, err := godotenv.UnmarshalBytes(data)
			if err != nil {
				return fmt.Errorf("refusing to start: cannot understand %s, so I cannot check that BOT_TOKEN there is another bot", path)
			}
			if sameBot(values["BOT_TOKEN"]) {
				return fmt.Errorf(refusal, "in "+path)
			}
		}
		if filepath.Dir(dir) == dir {
			return nil
		}
	}
}

// guardClient is the only way out to Telegram. It lets through the few methods
// the tests need, only for the one test group, records what Telegram answered
// and removes the token from every error.
type guardClient struct {
	inner *gotgbot.BaseBotClient
	token string
	group int64

	mu      sync.Mutex
	queries map[string]bool // join request and button IDs seen in the test group

	record func(method string, took time.Duration, err error)
}

func newGuard(token string, group int64, apiURL string) *guardClient {
	return &guardClient{
		inner: &gotgbot.BaseBotClient{
			Client:             http.Client{},
			DefaultRequestOpts: &gotgbot.RequestOpts{Timeout: 15 * time.Second, APIURL: apiURL},
		},
		token:   token,
		group:   group,
		queries: map[string]bool{},
		record:  func(string, time.Duration, error) {},
	}
}

// allowID lets the program answer one join request or button press.
func (g *guardClient) allowID(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.queries[id] = true
}

func (g *guardClient) knows(id any) bool {
	s, _ := id.(string)
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.queries[s]
}

func (g *guardClient) allowed(method string, params map[string]any) bool {
	switch method {
	case "getMe", "getWebhookInfo", "getUpdates":
		return true
	case "getChat", "getChatMember", "sendMessage", "deleteMessage", "setChatMemberTag",
		"editEphemeralMessageText", "deleteEphemeralMessage":
		id, ok := params["chat_id"].(int64)
		return ok && id == g.group
	case "setMyCommands", "deleteMyCommands":
		scope, ok := params["scope"].(gotgbot.BotCommandScopeChat)
		return ok && scope.ChatId == g.group
	case "answerChatJoinRequestQuery", "sendChatJoinRequestWebApp":
		return g.knows(params["chat_join_request_query_id"])
	case "answerCallbackQuery":
		return g.knows(params["callback_query_id"])
	}
	return false
}

func (g *guardClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if !g.allowed(method, params) {
		return nil, fmt.Errorf("%s was not sent: the program only acts in the test group", method)
	}
	started := time.Now()
	res, err := g.inner.RequestWithContext(ctx, token, method, params, opts)
	took := time.Since(started)
	if err != nil {
		var tg *gotgbot.TelegramError
		if !errors.As(err, &tg) {
			err = errors.New(hideToken(err.Error(), g.token))
		}
	}
	if method != "getUpdates" {
		g.record(method, took, err)
	}
	return res, err
}

func (g *guardClient) GetAPIURL(opts *gotgbot.RequestOpts) string { return g.inner.GetAPIURL(opts) }

func (g *guardClient) FileURL(token, path string, opts *gotgbot.RequestOpts) string {
	return g.inner.FileURL(token, path, opts)
}

// hideToken removes the token and its secret half from a text.
func hideToken(text, token string) string {
	text = strings.ReplaceAll(text, token, "<TOKEN>")
	if _, secret, ok := strings.Cut(token, ":"); ok && secret != "" {
		text = strings.ReplaceAll(text, secret, "<TOKEN>")
	}
	return text
}

// hideNames removes the names the program has seen, as whole words.
func hideNames(text string, names map[string]bool) string {
	for name := range names {
		re := regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])@?` + regexp.QuoteMeta(name) + `($|[^\p{L}\p{N}_])`)
		// Twice: two names can share the one character between them.
		for range 2 {
			text = re.ReplaceAllString(text, "${1}[name]${2}")
		}
	}
	return text
}
