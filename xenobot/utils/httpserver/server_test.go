package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/captchaweb"
)

func TestWebhookLimitsProcessingAndRejectsOverflow(t *testing.T) {
	s := New(0, time.Now())
	bot := newHTTPServerTestBot(&httpServerBotClient{})
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: 1})
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	dispatcher.AddHandler(handlers.NewMessage(message.All, func(*gotgbot.Bot, *ext.Context) error {
		started <- struct{}{}
		<-release
		return ext.EndGroups
	}))
	if err := s.RegisterWebhook(bot, dispatcher, "test-secret", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		releaseOnce()
		if err := s.Stop(); err != nil {
			t.Error(err)
		}
	})
	send := func(id int) int {
		body := fmt.Sprintf(`{"update_id":%d,"message":{"message_id":%d,"date":1,"chat":{"id":-1001,"type":"supergroup"},"text":"hello"}}`, id, id)
		req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(body))
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "test-secret")
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, req)
		return rr.Code
	}
	if status := send(1); status != http.StatusOK {
		t.Fatalf("first update: %d", status)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first update did not start")
	}
	if status := send(2); status != http.StatusOK {
		t.Fatalf("queued update: %d", status)
	}
	if status := send(3); status != http.StatusServiceUnavailable {
		t.Fatalf("overflow update: got %d, want 503", status)
	}
	select {
	case <-started:
		t.Fatal("second update started while the only worker was busy")
	default:
	}
	releaseOnce()
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	default:
		t.Fatal("shutdown dropped an accepted queued update")
	}
	if status := send(4); status != http.StatusServiceUnavailable {
		t.Fatalf("update after shutdown: got %d, want 503", status)
	}
}

type httpServerBotClient struct {
	mu      sync.Mutex
	methods []string
}

func (c *httpServerBotClient) RequestWithContext(_ context.Context, _ string, method string, _ map[string]any, _ *gotgbot.RequestOpts) (json.RawMessage, error) {
	c.mu.Lock()
	c.methods = append(c.methods, method)
	c.mu.Unlock()

	switch method {
	case "setWebhook", "deleteWebhook":
		return json.RawMessage(`true`), nil
	default:
		return json.RawMessage(`true`), nil
	}
}

func (c *httpServerBotClient) GetAPIURL(*gotgbot.RequestOpts) string {
	return "https://api.telegram.org"
}

func (c *httpServerBotClient) FileURL(token string, path string, _ *gotgbot.RequestOpts) string {
	return "https://api.telegram.org/file/bot" + token + "/" + path
}

func (c *httpServerBotClient) called(method string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	for _, got := range c.methods {
		if got == method {
			return true
		}
	}
	return false
}

func newHTTPServerTestBot(client *httpServerBotClient) *gotgbot.Bot {
	return &gotgbot.Bot{
		Token:     "999:test",
		BotClient: client,
		User: gotgbot.User{
			Id:       999,
			IsBot:    true,
			Username: "XenobotTestBot",
		},
	}
}

var (
	httpServerDBOnce sync.Once
	httpServerDBErr  error
)

func setupHTTPServerDB(t *testing.T) {
	t.Helper()

	httpServerDBOnce.Do(func() {
		if db.DB == nil {
			db.DB, httpServerDBErr = gorm.Open(
				sqlite.Open("file:httpserver_test?mode=memory&cache=shared"),
				&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)},
			)
			if httpServerDBErr != nil {
				return
			}
		}
		httpServerDBErr = db.DB.AutoMigrate(&db.Chat{}, &db.User{})
	})
	if httpServerDBErr != nil {
		t.Fatalf("setup HTTP server DB: %v", httpServerDBErr)
	}
}

func TestNewServer(t *testing.T) {
	t.Parallel()

	startTime := time.Now().Add(-time.Hour)
	s := New(8080, startTime)
	if s == nil {
		t.Fatal("expected non-nil server")
	}
	if s.port != 8080 {
		t.Errorf("expected port 8080, got %d", s.port)
	}
	if s.mux == nil {
		t.Error("expected non-nil mux")
	}
	if !s.startTime.Equal(startTime) {
		t.Errorf("expected startTime %v, got %v", startTime, s.startTime)
	}
}

func TestCheckDatabaseWithHealthyConnection(t *testing.T) {
	setupHTTPServerDB(t)

	if !checkDatabase() {
		t.Fatal("checkDatabase() = false, want true with configured test DB")
	}
}

// TestCheckRedisPings holds I8: the health check asks Redis with PING and writes no key, so two
// replicas probing at once never touch a shared key; with no Redis client it reports false.
func TestCheckRedisPings(t *testing.T) {
	prevMarshal, prevManager, prevClient := cache.GetCacheState()
	t.Cleanup(func() { cache.SetCacheState(prevMarshal, prevManager, prevClient) })

	cache.SetCacheState(prevMarshal, prevManager, nil)
	if checkRedis() {
		t.Fatal("checkRedis() = true, want false with no Redis client")
	}

	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache.SetCacheState(prevMarshal, prevManager, client)
	if !checkRedis() {
		t.Fatal("checkRedis() = false, want true with a live Redis")
	}
	if keys := server.Keys(); len(keys) != 0 {
		t.Fatalf("the health check wrote keys %v, want none", keys)
	}

	server.Close()
	if checkRedis() {
		t.Fatal("checkRedis() = true, want false once Redis is down")
	}
}

// TestHealthWithCacheDisabledAndNoRedis holds I8: with DISABLE_CACHE=true the bot runs without
// Redis, so /health is not unhealthy for want of it; with the cache on it is.
func TestHealthWithCacheDisabledAndNoRedis(t *testing.T) {
	setupHTTPServerDB(t)
	prevMarshal, prevManager, prevClient := cache.GetCacheState()
	t.Cleanup(func() { cache.SetCacheState(prevMarshal, prevManager, prevClient) })
	cache.SetCacheState(prevMarshal, prevManager, nil)
	prevConfig := config.AppConfig
	t.Cleanup(func() { config.AppConfig = prevConfig })

	for _, tc := range []struct {
		disable bool
		want    int
	}{{true, http.StatusOK}, {false, http.StatusServiceUnavailable}} {
		cfg := config.Config{}
		if prevConfig != nil {
			cfg = *prevConfig
		}
		cfg.DisableCache = tc.disable
		config.AppConfig = &cfg

		s := New(8080, time.Now())
		s.RegisterHealth()
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/health", nil))
		if rr.Code != tc.want {
			t.Errorf("DISABLE_CACHE=%v with no Redis: status %d, want %d (%s)", tc.disable, rr.Code, tc.want, rr.Body.String())
		}
	}
}

func TestValidateWebhookValidSecret(t *testing.T) {
	t.Parallel()

	s := New(9000, time.Now())
	s.secret = "mysecret"

	req := httptest.NewRequest(http.MethodPost, "/webhook/mysecret", nil)
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "mysecret")

	if !s.validateWebhook(req) {
		t.Error("expected validateWebhook to return true for matching secret")
	}
}

func TestValidateWebhookWrongSecret(t *testing.T) {
	t.Parallel()

	s := New(9001, time.Now())
	s.secret = "mysecret"

	req := httptest.NewRequest(http.MethodPost, "/webhook/mysecret", nil)
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "wrongsecret")

	if s.validateWebhook(req) {
		t.Error("expected validateWebhook to return false for mismatched secret")
	}
}

func TestValidateWebhookEmptyServerSecret(t *testing.T) {
	t.Parallel()

	s := New(9002, time.Now())
	s.secret = ""

	req := httptest.NewRequest(http.MethodPost, "/webhook/", nil)
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "anything")

	if s.validateWebhook(req) {
		t.Error("expected validateWebhook to return false when server secret is empty")
	}
}

func TestValidateWebhookMissingHeader(t *testing.T) {
	t.Parallel()

	s := New(9003, time.Now())
	s.secret = "mysecret"

	req := httptest.NewRequest(http.MethodPost, "/webhook/mysecret", nil)
	if s.validateWebhook(req) {
		t.Error("expected validateWebhook to return false when header is missing")
	}
}

func TestValidateWebhookEmptyHeader(t *testing.T) {
	t.Parallel()

	s := New(9004, time.Now())
	s.secret = "mysecret"

	req := httptest.NewRequest(http.MethodPost, "/webhook/mysecret", nil)
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "")

	if s.validateWebhook(req) {
		t.Error("expected validateWebhook to return false when header is empty")
	}
}

func TestWebhookHandlerMethodNotAllowed(t *testing.T) {
	t.Parallel()

	s := New(9005, time.Now())
	s.secret = "mysecret"

	req := httptest.NewRequest(http.MethodGet, "/webhook/mysecret", nil)
	rr := httptest.NewRecorder()

	s.webhookHandler(rr, req)

	if rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected status 405, got %d", rr.Code)
	}
}

func TestWebhookHandlerUnauthorized(t *testing.T) {
	t.Parallel()

	s := New(9006, time.Now())
	s.secret = "mysecret"

	body := strings.NewReader("{}")
	req := httptest.NewRequest(http.MethodPost, "/webhook/mysecret", body)
	rr := httptest.NewRecorder()

	s.webhookHandler(rr, req)

	if rr.Code != http.StatusUnauthorized {
		t.Errorf("expected status 401, got %d", rr.Code)
	}
}

func TestWebhookHandlerRejectsInvalidJSON(t *testing.T) {
	t.Parallel()

	s := New(9006, time.Now())
	s.secret = "mysecret"

	req := httptest.NewRequest(http.MethodPost, "/webhook/mysecret", strings.NewReader("{"))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "mysecret")
	rr := httptest.NewRecorder()

	s.webhookHandler(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", rr.Code)
	}
}

func TestWebhookHandlerRejectsOversizedBody(t *testing.T) {
	t.Parallel()

	s := New(9006, time.Now())
	s.secret = "mysecret"
	body := strings.NewReader(strings.Repeat("x", maxRequestBodySize+1))
	req := httptest.NewRequest(http.MethodPost, "/webhook/mysecret", body)
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "mysecret")
	rr := httptest.NewRecorder()

	s.webhookHandler(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", rr.Code)
	}
}

func TestWebhookHandlerAcceptsAuthorizedTelegramUpdate(t *testing.T) {
	client := &httpServerBotClient{}
	s := New(9006, time.Now())
	t.Cleanup(func() {
		if err := s.Stop(); err != nil {
			t.Error(err)
		}
	})
	s.secret = "mysecret"
	s.bot = newHTTPServerTestBot(client)
	s.dispatcher = ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})

	body := `{"update_id":1,"message":{"message_id":2,"date":1,"chat":{"id":-1001,"type":"supergroup","title":"Webhook Chat"},"from":{"id":42,"is_bot":false,"first_name":"Member"},"text":"hello"}}`
	req := httptest.NewRequest(http.MethodPost, "/webhook/mysecret", strings.NewReader(body))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "mysecret")
	rr := httptest.NewRecorder()

	s.webhookHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rr.Code)
	}
	if strings.TrimSpace(rr.Body.String()) != "OK" {
		t.Errorf("expected OK response body, got %q", rr.Body.String())
	}
}

func TestRegisterHealth(t *testing.T) {
	s := New(8080, time.Now())
	s.RegisterHealth()

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rr := httptest.NewRecorder()

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("recovered panic in /health handler: %v", r)
		}
	}()

	s.mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK && rr.Code != http.StatusServiceUnavailable {
		t.Errorf("expected status 200 or 503, got %d", rr.Code)
	}
	ct := rr.Header().Get("Content-Type")
	if !strings.Contains(ct, "application/json") {
		t.Errorf("expected application/json content type, got %s", ct)
	}
}

// TestMetricsNotServedWithoutToken holds the closed default: with no METRICS_AUTH_TOKEN,
// /metrics, /db_metrics and /debug/pprof/ answer a plain 404 and are not listed at start.
func TestMetricsNotServedWithoutToken(t *testing.T) {
	s := New(8080, time.Now())
	s.SetMetricsAuthToken("")
	s.RegisterMetrics()
	s.RegisterDBMetrics()
	s.RegisterPPROF()

	unknown := httptest.NewRecorder()
	s.mux.ServeHTTP(unknown, httptest.NewRequest(http.MethodGet, "/no-such-page", nil))

	for _, path := range []string{"/metrics", "/db_metrics", "/debug/pprof/", "/debug/pprof/heap", "/debug/pprof/cmdline"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer anything-at-all-here")
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, req)
		if rr.Code != http.StatusNotFound || rr.Body.String() != unknown.Body.String() {
			t.Errorf("%s: status %d body %q, want the 404 of an unknown path", path, rr.Code, rr.Body.String())
		}
	}
	for _, endpoint := range s.endpointList() {
		if endpoint != "/health" {
			t.Errorf("endpoint list names %q, which is not served", endpoint)
		}
	}
}

func TestMetricsRequiresToken(t *testing.T) {
	t.Parallel()

	const token = "super-secret-token"

	s := New(9100, time.Now())
	s.SetMetricsAuthToken(token)
	s.RegisterMetrics()

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("no auth header: expected 401, got %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	rr = httptest.NewRecorder()
	s.mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("wrong token: expected 401, got %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr = httptest.NewRecorder()
	s.mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Errorf("correct token: expected 200, got %d", rr.Code)
	}
}

func TestDBMetricsRequiresToken(t *testing.T) {
	setupHTTPServerDB(t)

	const token = "db-metrics-secret"

	s := New(9101, time.Now())
	s.SetMetricsAuthToken(token)
	s.RegisterDBMetrics()

	req := httptest.NewRequest(http.MethodGet, "/db_metrics", nil)
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("no auth header: expected 401, got %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/db_metrics", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	rr = httptest.NewRecorder()
	s.mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("wrong token: expected 401, got %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/db_metrics", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr = httptest.NewRecorder()
	s.mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Errorf("correct token: expected 200, got %d", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("expected application/json content type, got %s", ct)
	}
	if !strings.Contains(rr.Body.String(), "open_connections") {
		t.Errorf("expected database metrics JSON, got %s", rr.Body.String())
	}
}

func TestDBMetricsDoesNotLeakError(t *testing.T) {
	t.Parallel()

	s := New(9102, time.Now())
	s.SetMetricsAuthToken("db-metrics-secret")
	s.RegisterDBMetrics()

	req := httptest.NewRequest(http.MethodGet, "/db_metrics", nil)
	req.Header.Set("Authorization", "Bearer db-metrics-secret")
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, req)

	if rr.Code == http.StatusInternalServerError {
		body := strings.TrimSpace(rr.Body.String())
		if body != "internal error" {
			t.Errorf("error response body = %q, want %q", body, "internal error")
		}
	}
}

func TestRegisterPPROF(t *testing.T) {
	const token = "pprof-listing-token"

	s := New(8080, time.Now())
	s.SetMetricsAuthToken(token)
	s.RegisterPPROF()

	paths := []string{
		"/debug/pprof/",
		"/debug/pprof/heap",
		"/debug/pprof/goroutine",
		"/debug/pprof/threadcreate",
		"/debug/pprof/block",
		"/debug/pprof/mutex",
		"/debug/pprof/allocs",
		"/debug/pprof/cmdline",
		"/debug/pprof/symbol",
	}
	for _, path := range paths {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Errorf("expected status 200 for %s, got %d", path, rr.Code)
		}
	}

	if !s.pprofEnabled {
		t.Error("expected pprofEnabled to be true after registration")
	}
}

// TestPPROFRequiresToken holds I7: with METRICS_AUTH_TOKEN set, /debug/pprof/ (heap, goroutine
// dumps, the command line) needs the same bearer token as /metrics.
func TestPPROFRequiresToken(t *testing.T) {
	const token = "pprof-secret-token"

	s := New(8080, time.Now())
	s.SetMetricsAuthToken(token)
	s.RegisterPPROF()

	for _, path := range []string{"/debug/pprof/", "/debug/pprof/cmdline"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, req)
		if rr.Code != http.StatusUnauthorized {
			t.Errorf("%s without a token: status %d, want 401", path, rr.Code)
		}

		req = httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rr = httptest.NewRecorder()
		s.mux.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Errorf("%s with the token: status %d, want 200", path, rr.Code)
		}
	}
}

func TestRegisterWebhookConfiguresTelegramWebhook(t *testing.T) {
	client := &httpServerBotClient{}
	bot := newHTTPServerTestBot(client)
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	s := New(8080, time.Now())

	err := s.RegisterWebhook(bot, dispatcher, "secret-token", "https://example.test")
	if err != nil {
		t.Fatalf("RegisterWebhook() error = %v", err)
	}
	if !s.webhookEnabled {
		t.Fatal("webhookEnabled = false, want true")
	}
	if s.secret != "secret-token" {
		t.Fatalf("secret = %q, want secret-token", s.secret)
	}
	if !client.called("setWebhook") {
		t.Fatal("setWebhook was not called")
	}

	req := httptest.NewRequest(http.MethodGet, "/webhook", nil)
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("registered webhook route status = %d, want 405 for GET", rr.Code)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/webhook/secret-token", nil)
	rr2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rr2, req2)
	if rr2.Code != http.StatusNotFound {
		t.Fatalf("/webhook/<secret> path should not be registered, got status %d", rr2.Code)
	}
}

func TestStartAndStopEphemeralServerKeepsWebhookRegistered(t *testing.T) {
	client := &httpServerBotClient{}
	s := New(0, time.Now())
	s.bot = newHTTPServerTestBot(client)
	s.webhookEnabled = true

	if err := s.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if s.server == nil {
		t.Fatal("server was not initialized by Start")
	}
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if client.called("deleteWebhook") {
		t.Fatal("Stop deleted the webhook; a rolling replacement may already own it")
	}
}

func TestStopWithNilServer(t *testing.T) {
	t.Parallel()

	s := New(9007, time.Now())

	if err := s.Stop(); err != nil {
		t.Errorf("expected nil error from Stop on unstarted server, got: %v", err)
	}
}

func TestStopWaitsForWebhookDispatches(t *testing.T) {
	s := New(0, time.Now())
	s.dispatchWG.Add(1)

	stopped := make(chan error, 1)
	go func() {
		stopped <- s.Stop()
	}()

	select {
	case err := <-stopped:
		t.Fatalf("Stop returned before dispatch completed: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	s.dispatchWG.Done()
	if err := <-stopped; err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

func TestWebhookValidatesHeaderNotPath(t *testing.T) {
	t.Parallel()

	client := &httpServerBotClient{}
	bot := newHTTPServerTestBot(client)
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})

	s := New(9200, time.Now())
	t.Cleanup(func() {
		if err := s.Stop(); err != nil {
			t.Error(err)
		}
	})
	if err := s.RegisterWebhook(bot, dispatcher, "my-secret", "https://example.test"); err != nil {
		t.Fatalf("RegisterWebhook() error = %v", err)
	}

	validBody := `{"update_id":1,"message":{"message_id":1,"date":1,"chat":{"id":1,"type":"private"},"from":{"id":1,"is_bot":false,"first_name":"T"},"text":"hi"}}`

	t.Run("correct header accepted on /webhook", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(validBody))
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "my-secret")
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Errorf("correct header: expected 200, got %d", rr.Code)
		}
	})

	t.Run("wrong header rejected on /webhook", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(validBody))
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "wrong-secret")
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, req)
		if rr.Code != http.StatusUnauthorized {
			t.Errorf("wrong header: expected 401, got %d", rr.Code)
		}
	})

	t.Run("missing header rejected on /webhook", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(validBody))
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, req)
		if rr.Code != http.StatusUnauthorized {
			t.Errorf("missing header: expected 401, got %d", rr.Code)
		}
	})

	t.Run("secret-bearing path is not routed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/webhook/my-secret", strings.NewReader(validBody))
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "my-secret")
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, req)
		if rr.Code != http.StatusNotFound {
			t.Errorf("secret path: expected 404, got %d", rr.Code)
		}
	})
}

func TestWebhookAcceptsRecentRichBlockTypes(t *testing.T) {
	client := &httpServerBotClient{}
	bot := newHTTPServerTestBot(client)
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: 1})
	processed := make(chan struct{}, 1)
	dispatcher.AddHandler(handlers.NewMessage(message.All, func(*gotgbot.Bot, *ext.Context) error {
		processed <- struct{}{}
		return ext.EndGroups
	}))

	s := New(9201, time.Now())
	t.Cleanup(func() {
		if err := s.Stop(); err != nil {
			t.Error(err)
		}
	})
	if err := s.RegisterWebhook(bot, dispatcher, "test-secret", "https://example.test"); err != nil {
		t.Fatalf("RegisterWebhook() error = %v", err)
	}

	body := `{"update_id":31,"message":{"message_id":31,"date":1,"chat":{"id":-1001,"type":"supergroup"},"from":{"id":1,"is_bot":false,"first_name":"T"},"text":"hello","rich_message":{"blocks":[{"type":"buttons","buttons":[{"text":"open","callback_data":"cb"}]},{"type":"expandable_blockquote","text":"quoted"}]}}}`
	req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(body))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "test-secret")
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("rich-message update: expected 200, got %d", rr.Code)
	}

	select {
	case <-processed:
	case <-time.After(time.Second):
		t.Fatal("rich-message update was accepted but not dispatched")
	}
}

// TestCaptchaWebRoutesRegistration registers the three captcha routes the way main does, with
// the captchaweb route patterns (no method: the handlers check their own) through Handle, and
// drives them through the real mux.
func TestCaptchaWebRoutesRegistration(t *testing.T) {
	s := New(0, time.Now())
	s.RegisterHealth()
	tag := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Handler", name)
			w.WriteHeader(http.StatusOK)
		})
	}
	s.Handle(captchaweb.RoutePage, tag("page"))
	s.Handle(captchaweb.RouteVerify, tag("verify"))
	s.Handle(captchaweb.RouteHealth, tag("health"))

	do := func(method, target string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, httptest.NewRequest(method, target, nil))
		return rr
	}

	t.Run("page answers GET and HEAD", func(t *testing.T) {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rr := do(method, "/captcha")
			if rr.Code != http.StatusOK || rr.Header().Get("X-Handler") != "page" {
				t.Fatalf("%s /captcha = %d via %q, want 200 via page", method, rr.Code, rr.Header().Get("X-Handler"))
			}
		}
	})
	t.Run("verify answers POST", func(t *testing.T) {
		rr := do(http.MethodPost, "/captcha/verify")
		if rr.Code != http.StatusOK || rr.Header().Get("X-Handler") != "verify" {
			t.Fatalf("POST /captcha/verify = %d via %q, want 200 via verify", rr.Code, rr.Header().Get("X-Handler"))
		}
	})
	t.Run("the mux leaves the method to the handler", func(t *testing.T) {
		// A method pattern would make the mux answer these itself with a bare 405; the handler
		// must be reached so that its own 405 (with its headers) is what the client sees.
		for _, method := range []string{http.MethodGet, http.MethodOptions} {
			rr := do(method, "/captcha/verify")
			if rr.Header().Get("X-Handler") != "verify" {
				t.Fatalf("%s /captcha/verify reached %q, want the verify handler", method, rr.Header().Get("X-Handler"))
			}
		}
	})
	t.Run("health answers GET", func(t *testing.T) {
		rr := do(http.MethodGet, "/captcha/health")
		if rr.Code != http.StatusOK || rr.Header().Get("X-Handler") != "health" {
			t.Fatalf("GET /captcha/health = %d via %q, want 200 via health", rr.Code, rr.Header().Get("X-Handler"))
		}
	})
	t.Run("trailing slash is not the page", func(t *testing.T) {
		if rr := do(http.MethodGet, "/captcha/"); rr.Code != http.StatusNotFound {
			t.Fatalf("GET /captcha/ = %d, want 404", rr.Code)
		}
	})
	t.Run("the bot's own health route still answers", func(t *testing.T) {
		rr := do(http.MethodGet, "/health")
		if got := rr.Header().Get("Content-Type"); got != "application/json" {
			t.Fatalf("GET /health Content-Type = %q, want application/json (route missing?)", got)
		}
	})
	t.Run("Start lists the routes among its endpoints", func(t *testing.T) {
		listed := strings.Join(s.endpointList(), " ")
		for _, pattern := range []string{captchaweb.RoutePage, captchaweb.RouteVerify, captchaweb.RouteHealth} {
			if !strings.Contains(listed, pattern) {
				t.Fatalf("endpoints %q lack %q", listed, pattern)
			}
		}
	})
}
