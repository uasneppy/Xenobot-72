package config

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	logrustest "github.com/sirupsen/logrus/hooks/test"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/gemini"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/logredact"
)

// t.Parallel() because it mutates os.Args and must run sequentially.
func TestIsCliModeActive(t *testing.T) {
	saveArgs := os.Args
	defer func() { os.Args = saveArgs }()

	t.Run("no args returns false", func(t *testing.T) {
		os.Args = []string{"binary"}
		if isCliModeActive() {
			t.Errorf("isCliModeActive() = true, want false")
		}
	})

	t.Run("single positional arg returns false", func(t *testing.T) {
		os.Args = []string{"binary", "start"}
		if isCliModeActive() {
			t.Errorf("isCliModeActive() = true, want false")
		}
	})

	t.Run("--version returns true", func(t *testing.T) {
		os.Args = []string{"binary", "--version"}
		if !isCliModeActive() {
			t.Errorf("isCliModeActive() = false, want true")
		}
	})

	t.Run("-v returns true", func(t *testing.T) {
		os.Args = []string{"binary", "-v"}
		if !isCliModeActive() {
			t.Errorf("isCliModeActive() = false, want true")
		}
	})

	t.Run("--health returns true", func(t *testing.T) {
		os.Args = []string{"binary", "--health"}
		if !isCliModeActive() {
			t.Errorf("isCliModeActive() = false, want true")
		}
	})

	t.Run("mixed args with flag returns true", func(t *testing.T) {
		os.Args = []string{"binary", "run", "--version"}
		if !isCliModeActive() {
			t.Errorf("isCliModeActive() = false, want true")
		}
	})

	t.Run("-version returns true", func(t *testing.T) {
		os.Args = []string{"binary", "-version"}
		if !isCliModeActive() {
			t.Errorf("isCliModeActive() = false, want true")
		}
	})

	t.Run("-health returns true", func(t *testing.T) {
		os.Args = []string{"binary", "-health"}
		if !isCliModeActive() {
			t.Errorf("isCliModeActive() = false, want true")
		}
	})
}

// t.Parallel() because t.Setenv() is incompatible with parallel execution.
func TestLoadConfig(t *testing.T) {
	t.Run("returns error when required fields missing", func(t *testing.T) {
		t.Setenv("BOT_TOKEN", "")
		t.Setenv("OWNER_ID", "")
		t.Setenv("MESSAGE_DUMP", "")
		t.Setenv("DATABASE_URL", "")
		t.Setenv("REDIS_ADDRESS", "")
		t.Setenv("REDIS_URL", "")

		_, err := LoadConfig()
		if err == nil {
			t.Fatalf("expected error for missing required fields, got nil")
		}
	})

	t.Run("loads config with all required env vars", func(t *testing.T) {
		t.Setenv("BOT_TOKEN", "test-token")
		t.Setenv("OWNER_ID", "12345")
		t.Setenv("MESSAGE_DUMP", "67890")
		t.Setenv("DATABASE_URL", "postgres://localhost/test")
		t.Setenv("REDIS_ADDRESS", "redis:6379")
		t.Setenv("REDIS_PASSWORD", "")
		t.Setenv("REDIS_URL", "")
		t.Setenv("HTTP_PORT", "9090")

		cfg, err := LoadConfig()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if cfg.BotToken != "test-token" {
			t.Errorf("BotToken: got %q, want %q", cfg.BotToken, "test-token")
		}
		if cfg.OwnerId != 12345 {
			t.Errorf("OwnerId: got %d, want %d", cfg.OwnerId, 12345)
		}
		if cfg.MessageDump != 67890 {
			t.Errorf("MessageDump: got %d, want %d", cfg.MessageDump, 67890)
		}
		if cfg.DatabaseURL != "postgres://localhost/test" {
			t.Errorf("DatabaseURL: got %q, want %q", cfg.DatabaseURL, "postgres://localhost/test")
		}
		if cfg.RedisAddress != "redis:6379" {
			t.Errorf("RedisAddress: got %q, want %q", cfg.RedisAddress, "redis:6379")
		}
		if cfg.HTTPPort != 9090 {
			t.Errorf("HTTPPort: got %d, want %d", cfg.HTTPPort, 9090)
		}
		if cfg.ApiServer != "https://api.telegram.org" {
			t.Errorf("ApiServer: got %q, want %q", cfg.ApiServer, "https://api.telegram.org")
		}
		if cfg.BotVersion == "" {
			t.Errorf("BotVersion: got empty string, want non-empty")
		}
		if len(cfg.AllowedUpdates) == 0 {
			t.Errorf("AllowedUpdates: expected non-empty slice")
		}
		if !slices.Contains(cfg.AllowedUpdates, "message_reaction") {
			t.Errorf("AllowedUpdates: missing %q in %v", "message_reaction", cfg.AllowedUpdates)
		}
		for _, kind := range []string{"chat_boost", "removed_chat_boost"} {
			if !slices.Contains(cfg.AllowedUpdates, kind) {
				t.Errorf("AllowedUpdates: missing %q in %v", kind, cfg.AllowedUpdates)
			}
		}
		if slices.Contains(cfg.AllowedUpdates, "message_reaction_count") {
			t.Errorf("AllowedUpdates: must not include %q in %v", "message_reaction_count", cfg.AllowedUpdates)
		}
		if len(cfg.ValidLangCodes) != 8 || cfg.ValidLangCodes[0] != "uk" {
			t.Errorf("ValidLangCodes: got %v, want uk first and all 8 languages", cfg.ValidLangCodes)
		}
	})

	t.Run("webhook config loaded correctly", func(t *testing.T) {
		t.Setenv("BOT_TOKEN", "tk")
		t.Setenv("OWNER_ID", "1")
		t.Setenv("MESSAGE_DUMP", "1")
		t.Setenv("DATABASE_URL", "postgres://localhost/test")
		t.Setenv("REDIS_ADDRESS", "localhost:6379")
		t.Setenv("USE_WEBHOOKS", "true")
		t.Setenv("WEBHOOK_DOMAIN", "example.com")
		t.Setenv("WEBHOOK_SECRET", "test-webhook-secret")
		t.Setenv("HTTP_PORT", "8080")

		cfg, err := LoadConfig()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if !cfg.UseWebhooks {
			t.Errorf("UseWebhooks: got false, want true")
		}
		if cfg.WebhookDomain != "example.com" {
			t.Errorf("WebhookDomain: got %q, want %q", cfg.WebhookDomain, "example.com")
		}
		if cfg.WebhookSecret != "test-webhook-secret" {
			t.Errorf("WebhookSecret: got %q, want %q", cfg.WebhookSecret, "test-webhook-secret")
		}
	})

	t.Run("ENABLE_PPROF parsed as bool", func(t *testing.T) {
		t.Setenv("BOT_TOKEN", "tk")
		t.Setenv("OWNER_ID", "1")
		t.Setenv("MESSAGE_DUMP", "1")
		t.Setenv("DATABASE_URL", "postgres://localhost/test")
		t.Setenv("REDIS_ADDRESS", "localhost:6379")
		t.Setenv("ENABLE_PPROF", "yes")
		t.Setenv("HTTP_PORT", "8080")

		cfg, err := LoadConfig()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !cfg.EnablePPROF {
			t.Errorf("EnablePPROF: got false, want true")
		}
	})

	t.Run("local cache settings", func(t *testing.T) {
		cases := []struct {
			name, ttl, maxEntries string
			wantTTL, wantMax      int
		}{
			{name: "unset uses defaults", wantTTL: 10, wantMax: 50000},
			{name: "explicit zero disables", ttl: "0", wantTTL: 0, wantMax: 50000},
			{name: "typo falls back to default", ttl: "ten", maxEntries: "lots", wantTTL: 10, wantMax: 50000},
			{name: "explicit values kept", ttl: "30", maxEntries: "1000", wantTTL: 30, wantMax: 1000},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Setenv("BOT_TOKEN", "tk")
				t.Setenv("OWNER_ID", "1")
				t.Setenv("MESSAGE_DUMP", "1")
				t.Setenv("DATABASE_URL", "postgres://localhost/test")
				t.Setenv("REDIS_ADDRESS", "localhost:6379")
				t.Setenv("HTTP_PORT", "8080")
				t.Setenv("CACHE_LOCAL_TTL", tc.ttl)
				t.Setenv("CACHE_LOCAL_MAX_ENTRIES", tc.maxEntries)

				cfg, err := LoadConfig()
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if cfg.CacheLocalTTLSeconds != tc.wantTTL {
					t.Errorf("CacheLocalTTLSeconds: got %d, want %d", cfg.CacheLocalTTLSeconds, tc.wantTTL)
				}
				if cfg.CacheLocalMaxEntries != tc.wantMax {
					t.Errorf("CacheLocalMaxEntries: got %d, want %d", cfg.CacheLocalMaxEntries, tc.wantMax)
				}
			})
		}
	})

	t.Run("out-of-range CACHE_LOCAL_TTL is rejected", func(t *testing.T) {
		t.Setenv("BOT_TOKEN", "tk")
		t.Setenv("OWNER_ID", "1")
		t.Setenv("MESSAGE_DUMP", "1")
		t.Setenv("DATABASE_URL", "postgres://localhost/test")
		t.Setenv("REDIS_ADDRESS", "localhost:6379")
		t.Setenv("HTTP_PORT", "8080")
		t.Setenv("CACHE_LOCAL_TTL", "301")

		if _, err := LoadConfig(); err == nil {
			t.Fatal("LoadConfig() error = nil, want CACHE_LOCAL_TTL range error")
		}
	})
}

func TestValidateConfigPure(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		setup   func(*Config)
		wantErr string
	}{
		{name: "valid base config", setup: func(_ *Config) {}},
		{
			name:    "missing bot token",
			setup:   func(c *Config) { c.BotToken = "" },
			wantErr: "BOT_TOKEN is required",
		},
		{
			name:    "missing owner",
			setup:   func(c *Config) { c.OwnerId = 0 },
			wantErr: "OWNER_ID is required",
		},
		{
			name:    "missing message dump",
			setup:   func(c *Config) { c.MessageDump = 0 },
			wantErr: "MESSAGE_DUMP is required",
		},
		{
			name:    "missing database URL",
			setup:   func(c *Config) { c.DatabaseURL = "" },
			wantErr: "DATABASE_URL is required",
		},
		{
			name:    "missing redis address",
			setup:   func(c *Config) { c.RedisAddress = "" },
			wantErr: "REDIS_ADDRESS or REDIS_URL is required",
		},
		{
			name: "webhook requires domain",
			setup: func(c *Config) {
				c.UseWebhooks = true
				c.WebhookDomain = ""
				c.WebhookSecret = "secret"
			},
			wantErr: "WEBHOOK_DOMAIN is required",
		},
		{
			name: "webhook requires secret",
			setup: func(c *Config) {
				c.UseWebhooks = true
				c.WebhookDomain = "https://example.com"
				c.WebhookSecret = ""
			},
			wantErr: "WEBHOOK_SECRET is required",
		},
		{
			name: "webhook refuses the old sample.env secret",
			setup: func(c *Config) {
				c.UseWebhooks = true
				c.WebhookDomain = "https://example.com"
				c.WebhookSecret = "your-random-secret-string"
			},
			wantErr: "WEBHOOK_SECRET is still the example value",
		},
		{
			name: "webhook refuses a short secret",
			setup: func(c *Config) {
				c.UseWebhooks = true
				c.WebhookDomain = "https://example.com"
				c.WebhookSecret = "123456789012345"
			},
			wantErr: "WEBHOOK_SECRET must be at least 16 characters",
		},
		{
			name:    "invalid HTTP port",
			setup:   func(c *Config) { c.HTTPPort = 70000 },
			wantErr: "HTTP_PORT must be between 1 and 65535",
		},
		{
			name:    "invalid dispatcher routines",
			setup:   func(c *Config) { c.DispatcherMaxRoutines = 1001 },
			wantErr: "DISPATCHER_MAX_ROUTINES must be between 1 and 1000",
		},
		{
			name:    "negative local cache TTL",
			setup:   func(c *Config) { c.CacheLocalTTLSeconds = -1 },
			wantErr: "CACHE_LOCAL_TTL must be between 0 and 300 seconds",
		},
		{
			name:    "local cache TTL too long",
			setup:   func(c *Config) { c.CacheLocalTTLSeconds = 301 },
			wantErr: "CACHE_LOCAL_TTL must be between 0 and 300 seconds",
		},
		{
			name:  "local cache TTL at bounds",
			setup: func(c *Config) { c.CacheLocalTTLSeconds = 300 },
		},
		{
			name:    "local cache too small",
			setup:   func(c *Config) { c.CacheLocalMaxEntries = 99 },
			wantErr: "CACHE_LOCAL_MAX_ENTRIES must be between 100 and 1000000",
		},
		{
			name:    "local cache too large",
			setup:   func(c *Config) { c.CacheLocalMaxEntries = 1000001 },
			wantErr: "CACHE_LOCAL_MAX_ENTRIES must be between 100 and 1000000",
		},
		{
			name:    "invalid idle connections",
			setup:   func(c *Config) { c.DBMaxIdleConns = 101 },
			wantErr: "DB_MAX_IDLE_CONNS must be between 1 and 100",
		},
		{
			name:    "invalid open connections",
			setup:   func(c *Config) { c.DBMaxOpenConns = 1001 },
			wantErr: "DB_MAX_OPEN_CONNS must be between 1 and 1000",
		},
		{
			name:    "invalid connection lifetime",
			setup:   func(c *Config) { c.DBConnMaxLifetimeMin = 1441 },
			wantErr: "DB_CONN_MAX_LIFETIME_MIN must be between 1 and 1440 minutes",
		},
		{
			name:    "invalid idle time",
			setup:   func(c *Config) { c.DBConnMaxIdleTimeMin = 61 },
			wantErr: "DB_CONN_MAX_IDLE_TIME_MIN must be between 1 and 60 minutes",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := validBaseConfig()
			cfg.DispatcherMaxRoutines = 200
			cfg.DBMaxIdleConns = 50
			cfg.DBMaxOpenConns = 200
			cfg.DBConnMaxLifetimeMin = 240
			cfg.DBConnMaxIdleTimeMin = 60
			tc.setup(cfg)

			err := ValidateConfig(cfg)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("ValidateConfig() error = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateConfig() error = nil, want %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("ValidateConfig() error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestRedisEnvParsingPure(t *testing.T) {
	tests := []struct {
		name         string
		redisAddr    string
		redisPass    string
		redisURL     string
		wantAddr     string
		wantPassword string
	}{
		{
			name:         "explicit address and password take precedence",
			redisAddr:    "redis.internal:6379",
			redisPass:    "direct-password",
			redisURL:     "redis://:url-password@example.com:6380",
			wantAddr:     "redis.internal:6379",
			wantPassword: "direct-password",
		},
		{
			name:      "explicit address ignores URL credentials",
			redisAddr: "redis.internal:6379",
			redisURL:  "redis://:stale@example.com:6380",
			wantAddr:  "redis.internal:6379",
		},
		{
			name:         "url supplies host and password",
			redisURL:     "redis://:secret@example.com:6380/1",
			wantAddr:     "example.com:6380",
			wantPassword: "secret",
		},
		{
			name:     "invalid url returns empty values",
			redisURL: "://bad-url",
		},
		{
			name: "empty env returns empty values",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("REDIS_ADDRESS", tc.redisAddr)
			t.Setenv("REDIS_PASSWORD", tc.redisPass)
			t.Setenv("REDIS_URL", tc.redisURL)

			if got := getRedisAddress(); got != tc.wantAddr {
				t.Fatalf("getRedisAddress() = %q, want %q", got, tc.wantAddr)
			}
			if got := getRedisPassword(); got != tc.wantPassword {
				t.Fatalf("getRedisPassword() = %q, want %q", got, tc.wantPassword)
			}
		})
	}
}

// setRequiredConfigEnv sets the variables LoadConfig cannot start without.
func setRequiredConfigEnv(t *testing.T) {
	t.Helper()
	// LoadConfig registers the secrets it reads with logredact; take them out again.
	forgetRegisteredSecrets(t)
	t.Setenv("BOT_TOKEN", "test-token")
	t.Setenv("OWNER_ID", "12345")
	t.Setenv("MESSAGE_DUMP", "67890")
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("REDIS_ADDRESS", "redis:6379")
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("REDIS_URL", "")
	// A key exported on a developer machine must never leak into a test.
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_MODEL", "")
	t.Setenv("FEATHERLESS_API_KEY", "")
	t.Setenv("FEATHERLESS_MODEL", "")
	t.Setenv("CHAT_FEATHERLESS_MODEL", "")
	t.Setenv("AI_MODERATION_PROVIDER", "")
}

// t.Setenv() is incompatible with parallel execution.
func TestAnthropicConfig(t *testing.T) {
	t.Run("key and model load", func(t *testing.T) {
		setRequiredConfigEnv(t)
		t.Setenv("ANTHROPIC_API_KEY", "sk-ant-api03-FAKEconfigKEY0123456789abcdefg")
		t.Setenv("ANTHROPIC_MODEL", "test-vision-lite")

		cfg, err := LoadConfig()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.AnthropicAPIKey != "sk-ant-api03-FAKEconfigKEY0123456789abcdefg" {
			t.Errorf("AnthropicAPIKey: got %q", cfg.AnthropicAPIKey)
		}
		if cfg.AnthropicModel != "test-vision-lite" {
			t.Errorf("AnthropicModel: got %q, want %q", cfg.AnthropicModel, "test-vision-lite")
		}
	})

	t.Run("model defaults", func(t *testing.T) {
		setRequiredConfigEnv(t)
		t.Setenv("ANTHROPIC_API_KEY", "")
		t.Setenv("ANTHROPIC_MODEL", "")

		cfg, err := LoadConfig()
		if err != nil {
			t.Fatalf("a missing key must not fail LoadConfig: %v", err)
		}
		if cfg.AnthropicAPIKey != "" {
			t.Errorf("AnthropicAPIKey: got %q, want empty", cfg.AnthropicAPIKey)
		}
		if cfg.AnthropicModel != claude.DefaultModel {
			t.Errorf("AnthropicModel: got %q, want %q", cfg.AnthropicModel, claude.DefaultModel)
		}
	})

	t.Run("bad model falls back", func(t *testing.T) {
		for name, model := range map[string]string{
			"path traversal": "../v1/files",
			"too long":       strings.Repeat("a", 65),
			"query":          "model?key=x",
		} {
			t.Run(name, func(t *testing.T) {
				setRequiredConfigEnv(t)
				t.Setenv("ANTHROPIC_MODEL", model)

				cfg, err := LoadConfig()
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if cfg.AnthropicModel != claude.DefaultModel {
					t.Errorf("AnthropicModel: got %q, want %q", cfg.AnthropicModel, claude.DefaultModel)
				}
			})
		}
	})

	t.Run("a rejected model is not logged", func(t *testing.T) {
		const pasted = "sk-ant-api03-PastedIntoTheWrongVariable 0123456789"
		hook := logrustest.NewGlobal()
		defer hook.Reset()
		setRequiredConfigEnv(t)
		t.Setenv("ANTHROPIC_MODEL", pasted)

		cfg, err := LoadConfig()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.AnthropicModel != claude.DefaultModel {
			t.Fatalf("AnthropicModel: got %q, want the default", cfg.AnthropicModel)
		}
		warned := false
		for _, entry := range hook.AllEntries() {
			line := entry.Message
			for _, value := range entry.Data {
				line += " " + fmt.Sprint(value)
			}
			if strings.Contains(line, pasted) || strings.Contains(line, "sk-ant-") {
				t.Errorf("a log line carries the rejected ANTHROPIC_MODEL value: %q", line)
			}
			if strings.Contains(entry.Message, "ANTHROPIC_MODEL") {
				warned = true
			}
		}
		if !warned {
			t.Error("no warning names ANTHROPIC_MODEL: the case would prove nothing")
		}
	})

	t.Run("the key is registered", func(t *testing.T) {
		const key = "sk-ant-api03-RegisteredSecretForTest_abcdefghij"
		const botToken = "registersecretsbottoken"
		forgetRegisteredSecrets(t)
		registerSecrets(&Config{AnthropicAPIKey: key, BotToken: botToken})

		got := logredact.Scrub("calling model with key=" + key + " and " + botToken)
		if strings.Contains(got, key) {
			t.Errorf("Anthropic key leaked: %q", got)
		}
		if strings.Contains(got, botToken) {
			t.Errorf("bot token no longer registered: %q", got)
		}
		if !strings.Contains(got, logredact.Placeholder) {
			t.Errorf("expected %q in %q", logredact.Placeholder, got)
		}

		// A value the sk-ant- shape pattern cannot match proves the exact-value
		// registration on its own.
		const plain = "plain-anthropic-key-registered-by-exact-value"
		registerSecrets(&Config{AnthropicAPIKey: plain})
		if got := logredact.Scrub("key=" + plain); strings.Contains(got, plain) {
			t.Errorf("exact-value registration missing: %q", got)
		}
	})
}

func TestChatConfig(t *testing.T) {
	t.Run("defaults: off, no Gemini key, the default models", func(t *testing.T) {
		setRequiredConfigEnv(t)
		for _, name := range []string{"ENABLE_CHAT", "GEMINI_API_KEY", "CHAT_ANTHROPIC_MODEL", "CHAT_GEMINI_MODEL"} {
			t.Setenv(name, "")
		}
		cfg, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.EnableChat || cfg.GeminiAPIKey != "" {
			t.Errorf("EnableChat %v, GeminiAPIKey %q, want off and empty", cfg.EnableChat, cfg.GeminiAPIKey)
		}
		if cfg.ChatAnthropicModel != claude.DefaultModel || cfg.ChatGeminiModel != gemini.DefaultModel {
			t.Errorf("models %q %q", cfg.ChatAnthropicModel, cfg.ChatGeminiModel)
		}
	})
	t.Run("values load", func(t *testing.T) {
		setRequiredConfigEnv(t)
		t.Setenv("ENABLE_CHAT", "true")
		t.Setenv("GEMINI_API_KEY", "AIzaFAKEconfigKEY0123456789")
		t.Setenv("CHAT_ANTHROPIC_MODEL", "claude-sonnet-5-5")
		t.Setenv("CHAT_GEMINI_MODEL", "gemini-3.5-flash-lite")
		cfg, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.EnableChat || cfg.GeminiAPIKey != "AIzaFAKEconfigKEY0123456789" ||
			cfg.ChatAnthropicModel != "claude-sonnet-5-5" || cfg.ChatGeminiModel != "gemini-3.5-flash-lite" {
			t.Errorf("cfg = %v %q %q %q", cfg.EnableChat, cfg.GeminiAPIKey, cfg.ChatAnthropicModel, cfg.ChatGeminiModel)
		}
	})
	t.Run("a bad model falls back and is not logged", func(t *testing.T) {
		const pasted = "AIzaPastedIntoTheWrongVariable 0123456789"
		hook := logrustest.NewGlobal()
		defer hook.Reset()
		setRequiredConfigEnv(t)
		t.Setenv("CHAT_GEMINI_MODEL", pasted)
		t.Setenv("CHAT_ANTHROPIC_MODEL", "../v1/files")
		cfg, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.ChatGeminiModel != gemini.DefaultModel || cfg.ChatAnthropicModel != claude.DefaultModel {
			t.Errorf("models %q %q, want the defaults", cfg.ChatGeminiModel, cfg.ChatAnthropicModel)
		}
		warned := false
		for _, entry := range hook.AllEntries() {
			if strings.Contains(entry.Message, pasted) || strings.Contains(entry.Message, "../v1") {
				t.Errorf("a log line carries the rejected value: %q", entry.Message)
			}
			if strings.Contains(entry.Message, "CHAT_GEMINI_MODEL") {
				warned = true
			}
		}
		if !warned {
			t.Error("no warning names CHAT_GEMINI_MODEL")
		}
	})
	t.Run("the Gemini key is registered", func(t *testing.T) {
		const key = "plain-gemini-key-registered-by-exact-value"
		forgetRegisteredSecrets(t)
		registerSecrets(&Config{GeminiAPIKey: key})
		if got := logredact.Scrub("key=" + key); strings.Contains(got, key) {
			t.Errorf("Gemini key leaked: %q", got)
		}
	})
}

func TestChatEmbedModelConfig(t *testing.T) {
	t.Run("unset gives the default embed model", func(t *testing.T) {
		setRequiredConfigEnv(t)
		t.Setenv("CHAT_EMBED_MODEL", "")
		cfg, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.ChatEmbedModel != gemini.DefaultEmbedModel {
			t.Errorf("ChatEmbedModel = %q, want %q", cfg.ChatEmbedModel, gemini.DefaultEmbedModel)
		}
	})
	t.Run("a valid name is kept", func(t *testing.T) {
		setRequiredConfigEnv(t)
		t.Setenv("CHAT_EMBED_MODEL", "text-embedding-004")
		cfg, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.ChatEmbedModel != "text-embedding-004" {
			t.Errorf("ChatEmbedModel = %q", cfg.ChatEmbedModel)
		}
	})
	t.Run("an invalid name falls back and is not logged", func(t *testing.T) {
		const pasted = "AIzaPastedIntoTheWrongVariable 0123456789"
		hook := logrustest.NewGlobal()
		defer hook.Reset()
		setRequiredConfigEnv(t)
		t.Setenv("CHAT_EMBED_MODEL", pasted)
		cfg, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.ChatEmbedModel != gemini.DefaultEmbedModel {
			t.Errorf("ChatEmbedModel = %q, want the default", cfg.ChatEmbedModel)
		}
		warned := false
		for _, entry := range hook.AllEntries() {
			if strings.Contains(entry.Message, pasted) {
				t.Errorf("a log line carries the rejected value: %q", entry.Message)
			}
			if strings.Contains(entry.Message, "CHAT_EMBED_MODEL") {
				warned = true
			}
		}
		if !warned {
			t.Error("no warning names CHAT_EMBED_MODEL")
		}
	})
}

func TestFeatherlessConfig(t *testing.T) {
	t.Run("defaults: empty key, no built-in default models, auto moderation provider", func(t *testing.T) {
		setRequiredConfigEnv(t)
		cfg, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.FeatherlessAPIKey != "" || cfg.FeatherlessModel != "" || cfg.ChatFeatherlessModel != "" || cfg.AIModerationProvider != "" {
			t.Errorf("got %q %q %q %q, want all empty",
				cfg.FeatherlessAPIKey, cfg.FeatherlessModel, cfg.ChatFeatherlessModel, cfg.AIModerationProvider)
		}
	})

	t.Run("valid values load", func(t *testing.T) {
		setRequiredConfigEnv(t)
		t.Setenv("FEATHERLESS_API_KEY", "rc_FAKEconfigKEY0123456789")
		t.Setenv("FEATHERLESS_MODEL", "google/gemma-3-27b-it")
		t.Setenv("CHAT_FEATHERLESS_MODEL", "Qwen/Qwen3-32B")
		t.Setenv("AI_MODERATION_PROVIDER", "Featherless")
		cfg, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.FeatherlessAPIKey != "rc_FAKEconfigKEY0123456789" ||
			cfg.FeatherlessModel != "google/gemma-3-27b-it" ||
			cfg.ChatFeatherlessModel != "Qwen/Qwen3-32B" ||
			cfg.AIModerationProvider != "featherless" {
			t.Errorf("cfg = %q %q %q %q",
				cfg.FeatherlessAPIKey, cfg.FeatherlessModel, cfg.ChatFeatherlessModel, cfg.AIModerationProvider)
		}
	})

	t.Run("invalid models and provider are cleared and never logged", func(t *testing.T) {
		const pastedKey = "rc_PastedIntoTheWrongVariable0123456789"
		const badProvider = "secret-bad-provider-token"
		hook := logrustest.NewGlobal()
		defer hook.Reset()
		setRequiredConfigEnv(t)
		t.Setenv("FEATHERLESS_MODEL", pastedKey)
		t.Setenv("CHAT_FEATHERLESS_MODEL", "../v1/files")
		t.Setenv("AI_MODERATION_PROVIDER", badProvider)
		cfg, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.FeatherlessModel != "" || cfg.ChatFeatherlessModel != "" || cfg.AIModerationProvider != "" {
			t.Errorf("got %q %q %q, want all empty", cfg.FeatherlessModel, cfg.ChatFeatherlessModel, cfg.AIModerationProvider)
		}
		var warnedMod, warnedChat, warnedProv bool
		for _, entry := range hook.AllEntries() {
			if strings.Contains(entry.Message, pastedKey) || strings.Contains(entry.Message, "../v1") || strings.Contains(entry.Message, badProvider) {
				t.Errorf("a log line carries a rejected value: %q", entry.Message)
			}
			if strings.Contains(entry.Message, "FEATHERLESS_MODEL") && !strings.Contains(entry.Message, "CHAT_") {
				warnedMod = true
			}
			if strings.Contains(entry.Message, "CHAT_FEATHERLESS_MODEL") {
				warnedChat = true
			}
			if strings.Contains(entry.Message, "AI_MODERATION_PROVIDER") {
				warnedProv = true
			}
		}
		if !warnedMod || !warnedChat || !warnedProv {
			t.Errorf("warnings = mod:%v chat:%v prov:%v, want all true", warnedMod, warnedChat, warnedProv)
		}
	})

	t.Run("the Featherless key is registered", func(t *testing.T) {
		const key = "rc_RegisteredFeatherlessSecretForTest_012345"
		forgetRegisteredSecrets(t)
		registerSecrets(&Config{FeatherlessAPIKey: key})
		if got := logredact.Scrub("key=" + key); strings.Contains(got, key) {
			t.Errorf("Featherless key leaked: %q", got)
		}
	})
}

// TestValidLangCodesAlwaysOfferDefault: a restricted ENABLED_LOCALES must still offer
// Ukrainian, so a chat that switched away can always switch back.
func TestValidLangCodesAlwaysOfferDefault(t *testing.T) {
	t.Setenv("ENABLED_LOCALES", "en")
	t.Setenv("BOT_TOKEN", "test-token")
	t.Setenv("OWNER_ID", "12345")
	t.Setenv("MESSAGE_DUMP", "67890")
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("REDIS_ADDRESS", "redis:6379")
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("REDIS_URL", "")
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.ValidLangCodes; len(got) != 2 || got[0] != "uk" || got[1] != "en" {
		t.Errorf("ValidLangCodes = %v, want [uk en]", got)
	}
}

// TestRedisURLParseFailureNeverLogsThePassword holds UTL-05: a REDIS_URL that
// url.Parse refuses is logged in a redacted form. The password holds a slash and
// a space, which the structural logredact pattern does not catch.
func TestRedisURLParseFailureNeverLogsThePassword(t *testing.T) {
	const password = "pa/ss w0rd-s3cret"
	hook := logrustest.NewGlobal()
	defer hook.Reset()
	t.Setenv("REDIS_ADDRESS", "")
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("REDIS_URL", "redis://default:"+password+"@redis:63 79")

	if got := getRedisAddress(); got != "" {
		t.Fatalf("getRedisAddress() = %q, want empty on a parse failure", got)
	}
	warned := false
	for _, entry := range hook.AllEntries() {
		line := entry.Message
		for _, value := range entry.Data {
			line += fmt.Sprint(value)
		}
		if strings.Contains(line, "s3cret") || strings.Contains(line, "pa/ss") {
			t.Fatalf("log line carries the password: %q", line)
		}
		if strings.Contains(line, "REDIS_URL") && strings.Contains(line, "[REDACTED]@redis:63 79") {
			warned = true
		}
	}
	if !warned {
		t.Fatal("no redacted REDIS_URL warning was logged")
	}
}

func TestRedactURL(t *testing.T) {
	for raw, want := range map[string]string{
		"redis://user:secret@host:6379/0": "redis://[REDACTED]@host:6379/0",
		"redis://:p@ss/w rd@host:6379":    "redis://[REDACTED]@host:6379",
		"redis://host:6379":               "redis://host:6379",
		"user:secret@host":                "[REDACTED]@host",
		"":                                "",
	} {
		if got := RedactURL(raw); got != want {
			t.Errorf("RedactURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

// TestRedisDefaultAddressIsAnnounced holds UTL-06: the localhost default is
// kept for deployments that rely on it, but applying it logs a warning instead
// of passing silently.
func TestRedisDefaultAddressIsAnnounced(t *testing.T) {
	warnings := func(cfg *Config) int {
		hook := logrustest.NewGlobal()
		defer hook.Reset()
		cfg.setDefaults()
		n := 0
		for _, entry := range hook.AllEntries() {
			if strings.Contains(entry.Message, "REDIS_ADDRESS") && strings.Contains(entry.Message, DefaultRedisAddress) {
				n++
			}
		}
		return n
	}

	cfg := &Config{}
	if got := warnings(cfg); got != 1 {
		t.Fatalf("warnings with no Redis address = %d, want 1", got)
	}
	if cfg.RedisAddress != DefaultRedisAddress {
		t.Fatalf("RedisAddress = %q, want the default %q", cfg.RedisAddress, DefaultRedisAddress)
	}
	if got := warnings(&Config{RedisAddress: "redis:6379"}); got != 0 {
		t.Fatalf("warnings with REDIS_ADDRESS set = %d, want 0", got)
	}
	if got := warnings(&Config{DisableCache: true}); got != 0 {
		t.Fatalf("warnings with the cache disabled = %d, want 0", got)
	}
}

func TestInt64List(t *testing.T) {
	for in, want := range map[string][]int64{
		"": nil, "  ": nil, "-1001, 5,": {-1001, 5}, "x": {}, "x,-7": {-7},
	} {
		got := typeConvertor{str: in}.Int64List()
		if (got == nil) != (want == nil) || !slices.Equal(got, want) {
			t.Errorf("Int64List(%q) = %#v, want %#v", in, got, want)
		}
	}
}

func TestChatMemoryModelConfig(t *testing.T) {
	for value, want := range map[string]string{
		"":                  claude.DefaultModel,
		"claude-sonnet-5-5": "claude-sonnet-5-5",
		"../v1/files":       claude.DefaultModel,
	} {
		setRequiredConfigEnv(t)
		t.Setenv("CHAT_ANTHROPIC_MODEL", "claude-opus-5-5")
		t.Setenv("CHAT_MEMORY_MODEL", value)
		cfg, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.ChatMemoryModel != want || cfg.ChatAnthropicModel != "claude-opus-5-5" {
			t.Errorf("CHAT_MEMORY_MODEL=%q: memory %q, conversation %q", value, cfg.ChatMemoryModel, cfg.ChatAnthropicModel)
		}
	}
}
