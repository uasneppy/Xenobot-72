package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	// The zone database is embedded, so a zone name resolves in every build: the Windows and macOS
	// release binaries may have no system zone database. It is imported here, not in main, so it is
	// initialised before this package reads DEFAULT_TIMEZONE.
	_ "time/tzdata"
	"unicode/utf8"

	"github.com/joho/godotenv"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/featherless"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/gemini"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/jev"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/logredact"
)

func isCliModeActive() bool {
	if len(os.Args) < 2 {
		return false
	}

	for _, arg := range os.Args[1:] {
		switch arg {
		case "--version", "-version", "-v", "--health", "-health":
			return true
		}
	}
	return false
}

// DefaultRedisAddress is the Redis address used when neither REDIS_ADDRESS nor
// a parsable REDIS_URL is set; setDefaults logs a warning when it applies it.
const DefaultRedisAddress = "localhost:6379"

// REDIS_URL format: redis://user:password@host:port (standard Redis URL format)
func getRedisAddress() string {
	if addr := os.Getenv("REDIS_ADDRESS"); addr != "" {
		return addr
	}

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		return ""
	}

	parsed, err := url.Parse(redisURL)
	if err != nil {
		// The parse error embeds the whole raw URL, password included, and no
		// secret is registered with logredact yet: log only a redacted form.
		log.Warnf("Failed to parse REDIS_URL %q (credentials redacted)", RedactURL(redisURL))
		return ""
	}

	return parsed.Host
}

// RedactURL returns raw with everything between the scheme and the last '@'
// replaced by "[REDACTED]", so a URL that may carry credentials can be logged.
// It works on text that url.Parse refuses (a password holding '/' or a space),
// because it never parses: it keeps the scheme and what follows the last '@'.
// A value with no '@' carries no userinfo and is returned unchanged.
func RedactURL(raw string) string {
	at := strings.LastIndex(raw, "@")
	if at < 0 {
		return raw
	}
	prefix := ""
	if i := strings.Index(raw[:at], "://"); i >= 0 {
		prefix = raw[:i+3]
	}
	return prefix + "[REDACTED]" + raw[at:]
}

func getRedisURL() string {
	if os.Getenv("REDIS_ADDRESS") != "" {
		return ""
	}
	return os.Getenv("REDIS_URL")
}

func getRedisPassword() string {
	if pass := os.Getenv("REDIS_PASSWORD"); pass != "" {
		return pass
	}
	if os.Getenv("REDIS_ADDRESS") != "" {
		return ""
	}

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		return ""
	}

	parsed, err := url.Parse(redisURL)
	if err != nil {
		return ""
	}

	if parsed.User != nil {
		pass, _ := parsed.User.Password()
		return pass
	}

	return ""
}

func parseRedisDB() (int, error) {
	raw := os.Getenv("REDIS_DB")
	if raw == "" {
		return 1, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("REDIS_DB must be an integer 0-15")
	}
	if v < 0 || v > 15 {
		return 0, fmt.Errorf("REDIS_DB must be an integer 0-15")
	}
	return v, nil
}

func getHTTPPort() int {
	value := os.Getenv("HTTP_PORT")
	if value == "" {
		value = os.Getenv("PORT")
	}
	return typeConvertor{str: value}.Int()
}

// Local read-through cache defaults (CACHE_LOCAL_TTL, CACHE_LOCAL_MAX_ENTRIES).
const (
	DefaultCacheLocalTTLSeconds = 10
	DefaultCacheLocalMaxEntries = 50000
)

// getCacheLocalTTL reads CACHE_LOCAL_TTL. Unlike other integers, 0 is a real
// setting (layer off), so only an unset or unparsable value falls back to the
// default; a typo must not silently disable the layer.
func getCacheLocalTTL() int {
	raw := os.Getenv("CACHE_LOCAL_TTL")
	if raw == "" {
		return DefaultCacheLocalTTLSeconds
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		log.WithError(err).WithField("value", raw).Warn("Failed to convert CACHE_LOCAL_TTL to int, using default")
		return DefaultCacheLocalTTLSeconds
	}
	return v
}

type Config struct {
	BotToken    string `validate:"required"`
	BotVersion  string
	ApiServer   string
	WorkingMode string
	Debug       bool

	OwnerId            int64 `validate:"required,min=1"`
	MessageDump        int64 `validate:"required,min=1"`
	DropPendingUpdates bool
	AllowedUpdates     []string
	ValidLangCodes     []string

	DatabaseURL string `validate:"required"`

	DBMaxIdleConns       int `validate:"min=1,max=100"`
	DBMaxOpenConns       int `validate:"min=1,max=1000"`
	DBConnMaxLifetimeMin int `validate:"min=1,max=1440"`
	DBConnMaxIdleTimeMin int `validate:"min=1,max=60"`

	EnableDBMonitoring bool `env:"ENABLE_DB_MONITORING" envDefault:"false"`

	RedisAddress  string `validate:"required"`
	RedisURL      string
	RedisPassword string
	RedisDB       int

	HTTPPort int `validate:"min=1,max=65535"`

	UseWebhooks   bool
	WebhookDomain string
	WebhookSecret string

	EnablePerformanceMonitoring bool
	EnableBackgroundStats       bool
	DispatcherMaxRoutines       int `validate:"min=1,max=1000"`
	ClearCacheOnStartup         bool
	DisableCache                bool
	InactivityThresholdDays     int `validate:"min=1,max=365"`
	ActivityCheckInterval       int `validate:"min=1,max=24"`
	EnableAutoCleanup           bool

	// CacheLocalTTLSeconds bounds how long a replica serves a read-through
	// value from process memory before asking Redis again; 0 turns the local
	// layer off.
	CacheLocalTTLSeconds int `validate:"min=0,max=300"`
	CacheLocalMaxEntries int `validate:"min=100,max=1000000"`

	HTTPMaxIdleConns        int `validate:"min=10,max=1000"`
	HTTPMaxIdleConnsPerHost int `validate:"min=5,max=500"`

	AutoMigrate           bool
	AutoMigrateSilentFail bool
	MigrationsPath        string

	ResourceMaxGoroutines int `validate:"min=100,max=10000"`
	ResourceMaxMemoryMB   int `validate:"min=100,max=10000"`
	ResourceGCThresholdMB int `validate:"min=100,max=5000"`

	EnablePPROF bool

	MetricsAuthToken string

	// AI spam filter (TypeSafe Jev). EnableAISpam is the global AI kill switch: when
	// false it stops /aispam, every raid AI check, text (TypeSafe) and image
	// (Anthropic Claude) alike, and the AI spam-name rule of the member
	// requirements. The text feature is inert without TypeSafeAPIKey. AISpamModel
	// (AISPAM_MODEL, default jev-latest) is the model version of every TypeSafe call.
	EnableAISpam   bool
	TypeSafeAPIKey string
	AISpamModel    string

	// Image checks of the AI raid trigger and the AI spam-name rule of the member
	// requirements, through the Anthropic API or Featherless AI. The feature is
	// inert while EnableAISpam is false or when no configured moderation provider
	// has its credentials (AnthropicAPIKey for Anthropic; FeatherlessAPIKey plus
	// FeatherlessModel for Featherless). AIModerationProvider (AI_MODERATION_PROVIDER,
	// optional: "anthropic" or "featherless") picks the moderation provider when
	// both are configured; empty defaults to Anthropic when set, else Featherless.
	// Keys are secrets registered with logredact.RegisterSecret. Invalid model
	// names are rejected in setDefaults without logging the value: AnthropicModel
	// falls back to claude.DefaultModel, while FeatherlessModel has no built-in
	// default and stays empty until explicitly set.
	AnthropicAPIKey      string
	AnthropicModel       string
	FeatherlessAPIKey    string
	FeatherlessModel     string
	AIModerationProvider string

	// Conversations (Phase 20). EnableChat (ENABLE_CHAT, default false) is the server-wide
	// switch of the whole feature: an Anthropic key exported for another tool already turns
	// the image and name checks on, and conversations cost more and speak in public, so they
	// need their own explicit switch. A provider can serve conversations only with the switch
	// on and its configuration set (AnthropicAPIKey, reused; GeminiAPIKey, a secret registered
	// with logredact; or FeatherlessAPIKey plus explicit ChatFeatherlessModel, with no built-in
	// default). ChatAnthropicModel (CHAT_ANTHROPIC_MODEL, default claude-haiku-5-5) and
	// ChatGeminiModel (CHAT_GEMINI_MODEL, default gemini-4-hydrogen) are separate from
	// AnthropicModel, which must stay a model that accepts a forced tool call; an invalid name
	// is replaced by the default (or empty for Featherless) with a warning that logs no value.
	EnableChat bool
	// ChatAllowedGroups (CHAT_ALLOWED_GROUPS) are the only groups conversations may run in; nil, the
	// default, is every group. A value with no valid ID in it is no group.
	ChatAllowedGroups    []int64
	GeminiAPIKey         string
	ChatAnthropicModel   string
	ChatGeminiModel      string
	ChatFeatherlessModel string
	// ChatMemoryModel (CHAT_MEMORY_MODEL, default claude-haiku-5-5) is the Claude model that writes
	// the daily memory; it follows the rules of ChatAnthropicModel, which keeps choosing the model
	// that talks.
	ChatMemoryModel string
	// ChatEmbedModel (CHAT_EMBED_MODEL, default gemini-embedding-001) names the Gemini
	// embedding model of long-term recall (Phase 50). It rides the same GeminiAPIKey and is
	// validated like the other chat models: an invalid name falls back to the default.
	ChatEmbedModel string

	// DefaultTimezone is the zone every group without a choice of its own shows times in
	// (DEFAULT_TIMEZONE, an IANA name, default Europe/Kyiv). DefaultLocation is it loaded; an
	// invalid name stops startup.
	DefaultTimezone string
	DefaultLocation *time.Location

	// Web captcha (Cloudflare Turnstile in a Telegram Mini App). It is on only when
	// all four of CAPTCHA_WEB_BASE_URL, TELEGRAM_MINI_APP_SHORT_NAME,
	// TURNSTILE_SITE_KEY and TURNSTILE_SECRET_KEY are set; a partial set stops
	// startup. TurnstileSecretKey is registered with logredact and is sent only to
	// Cloudflare. CaptchaWebTrustedProxies is a comma-separated list of IPs or CIDRs
	// of the reverse proxies whose X-Forwarded-For the verify route may read.
	CaptchaWebBaseURL        string
	TelegramMiniAppShortName string
	TurnstileSiteKey         string
	TurnstileSecretKey       string
	CaptchaWebTrustedProxies string
}

var AppConfig *Config

// captchaWebShortNameRe is a loose superset of BotFather's Mini App short names.
var captchaWebShortNameRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// captchaWebMinSecretLen is the log redactor's floor: a shorter secret could not be scrubbed.
const captchaWebMinSecretLen = 6

// CaptchaWebConfigured reports whether all four required web captcha settings are set.
func (c *Config) CaptchaWebConfigured() bool {
	return c.CaptchaWebBaseURL != "" &&
		c.TelegramMiniAppShortName != "" &&
		c.TurnstileSiteKey != "" &&
		c.TurnstileSecretKey != ""
}

// validateCaptchaWeb checks the web captcha settings all-or-nothing. Every error
// names the variable and the rule only, never a value.
func validateCaptchaWeb(cfg *Config) error {
	required := []struct {
		name  string
		value string
	}{
		{"CAPTCHA_WEB_BASE_URL", cfg.CaptchaWebBaseURL},
		{"TELEGRAM_MINI_APP_SHORT_NAME", cfg.TelegramMiniAppShortName},
		{"TURNSTILE_SITE_KEY", cfg.TurnstileSiteKey},
		{"TURNSTILE_SECRET_KEY", cfg.TurnstileSecretKey},
	}
	var missing []string
	for _, r := range required {
		if r.value == "" {
			missing = append(missing, r.name)
		}
	}

	switch {
	case len(missing) == len(required):
		if cfg.CaptchaWebTrustedProxies != "" {
			return fmt.Errorf("CAPTCHA_WEB_TRUSTED_PROXIES is set but the web captcha is not configured; set CAPTCHA_WEB_BASE_URL, TELEGRAM_MINI_APP_SHORT_NAME, TURNSTILE_SITE_KEY and TURNSTILE_SECRET_KEY, or remove it")
		}
		return nil
	case len(missing) > 0:
		return fmt.Errorf("web captcha settings are incomplete: missing %s", strings.Join(missing, ", "))
	}

	if !validCaptchaWebBaseURL(cfg.CaptchaWebBaseURL) {
		return fmt.Errorf("CAPTCHA_WEB_BASE_URL must be an https URL with a host, no user info, query or fragment, and a path that is empty or /")
	}
	if !captchaWebShortNameRe.MatchString(cfg.TelegramMiniAppShortName) {
		return fmt.Errorf("TELEGRAM_MINI_APP_SHORT_NAME must be 1 to 64 letters, digits or underscores")
	}
	if len(cfg.TurnstileSecretKey) < captchaWebMinSecretLen {
		return fmt.Errorf("TURNSTILE_SECRET_KEY must be at least %d characters so it can be scrubbed from logs", captchaWebMinSecretLen)
	}
	if !validCaptchaWebProxies(cfg.CaptchaWebTrustedProxies) {
		return fmt.Errorf("CAPTCHA_WEB_TRUSTED_PROXIES must be a comma-separated list of IP addresses or CIDR prefixes")
	}
	return nil
}

// validCaptchaWebBaseURL reports whether raw is an https URL with a host and
// nothing but an empty or "/" path. It never returns the parse error, which
// would echo the URL.
func validCaptchaWebBaseURL(raw string) bool {
	if strings.ContainsAny(raw, "?#") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return u.Scheme == "https" &&
		u.Hostname() != "" &&
		u.User == nil &&
		u.RawQuery == "" &&
		u.Fragment == "" &&
		(u.Path == "" || u.Path == "/")
}

// validCaptchaWebProxies reports whether every comma-separated entry of list is
// an IP address or a CIDR prefix. Empty entries (an empty list, a trailing or a
// doubled comma) are skipped, which is the rule of captchaweb.ParseTrustedProxies
// that parses the same setting at runtime; the package is a leaf and cannot be
// shared, so the two tests hold the same table of inputs.
func validCaptchaWebProxies(list string) bool {
	for _, entry := range strings.Split(list, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			if _, err := netip.ParsePrefix(entry); err != nil {
				return false
			}
			continue
		}
		if _, err := netip.ParseAddr(entry); err != nil {
			return false
		}
	}
	return true
}

// DefaultTimezoneName is the zone used when DEFAULT_TIMEZONE is unset.
const DefaultTimezoneName = "Europe/Kyiv"

// LoadDefaultLocation loads the zone DEFAULT_TIMEZONE names (an empty value is DefaultTimezoneName).
func LoadDefaultLocation(name string) (*time.Location, error) {
	if name == "" {
		name = DefaultTimezoneName
	}
	loc, err := time.LoadLocation(name)
	if err != nil || name == "Local" {
		return nil, fmt.Errorf("DEFAULT_TIMEZONE %q is not a timezone name such as Europe/Kyiv or UTC", name)
	}
	return loc, nil
}

// minWebhookSecretLen is the shortest WEBHOOK_SECRET the bot starts with in webhook mode.
const minWebhookSecretLen = 16

// webhookSecretPlaceholderPrefix starts every example secret that sample.env and the docs have
// ever shown ("your-random-secret-string" and the like), which are public.
const webhookSecretPlaceholderPrefix = "your-"

// minMetricsTokenLen is the shortest METRICS_AUTH_TOKEN the bot starts with; unset is allowed
// and leaves the metrics endpoints unserved.
const minMetricsTokenLen = 16

func ValidateConfig(cfg *Config) error {
	loc, err := LoadDefaultLocation(cfg.DefaultTimezone)
	if err != nil {
		return err
	}
	cfg.DefaultLocation = loc
	if cfg.BotToken == "" {
		return fmt.Errorf("BOT_TOKEN is required")
	}
	if cfg.OwnerId == 0 {
		return fmt.Errorf("OWNER_ID is required and must be greater than 0")
	}
	if cfg.MessageDump == 0 {
		return fmt.Errorf("MESSAGE_DUMP is required and must be greater than 0")
	}
	if cfg.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	// LoadConfig applies DefaultRedisAddress (with a warning) before it calls
	// this, so the check guards direct callers of ValidateConfig.
	if !cfg.DisableCache && cfg.RedisAddress == "" {
		return fmt.Errorf("REDIS_ADDRESS or REDIS_URL is required")
	}

	if cfg.UseWebhooks {
		if cfg.WebhookDomain == "" {
			return fmt.Errorf("WEBHOOK_DOMAIN is required when USE_WEBHOOKS is enabled")
		}
		if cfg.WebhookSecret == "" {
			return fmt.Errorf("WEBHOOK_SECRET is required when USE_WEBHOOKS is enabled for security")
		}
		// Whoever knows the secret can post forged updates, so a copied example or a value short
		// enough to guess is as good as none. The error never repeats the value.
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(cfg.WebhookSecret)), webhookSecretPlaceholderPrefix) {
			return fmt.Errorf("WEBHOOK_SECRET is still the example value: set a random one (for example: openssl rand -hex 32)")
		}
		if len(cfg.WebhookSecret) < minWebhookSecretLen {
			return fmt.Errorf("WEBHOOK_SECRET must be at least %d characters: set a random one (for example: openssl rand -hex 32)", minWebhookSecretLen)
		}
	}

	if cfg.MetricsAuthToken != "" {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(cfg.MetricsAuthToken)), webhookSecretPlaceholderPrefix) {
			return fmt.Errorf("METRICS_AUTH_TOKEN is still the example value: set a random one (for example: openssl rand -hex 32) or leave it unset")
		}
		if len(cfg.MetricsAuthToken) < minMetricsTokenLen {
			return fmt.Errorf("METRICS_AUTH_TOKEN must be at least %d characters: set a random one (for example: openssl rand -hex 32) or leave it unset", minMetricsTokenLen)
		}
	}

	if cfg.HTTPPort <= 0 || cfg.HTTPPort > 65535 {
		return fmt.Errorf("HTTP_PORT must be between 1 and 65535")
	}

	if cfg.DispatcherMaxRoutines != 0 && (cfg.DispatcherMaxRoutines < 1 || cfg.DispatcherMaxRoutines > 1000) {
		return fmt.Errorf("DISPATCHER_MAX_ROUTINES must be between 1 and 1000")
	}

	if cfg.CacheLocalTTLSeconds < 0 || cfg.CacheLocalTTLSeconds > 300 {
		return fmt.Errorf("CACHE_LOCAL_TTL must be between 0 and 300 seconds")
	}
	if cfg.CacheLocalMaxEntries != 0 && (cfg.CacheLocalMaxEntries < 100 || cfg.CacheLocalMaxEntries > 1000000) {
		return fmt.Errorf("CACHE_LOCAL_MAX_ENTRIES must be between 100 and 1000000")
	}

	if cfg.DBMaxIdleConns != 0 && (cfg.DBMaxIdleConns < 1 || cfg.DBMaxIdleConns > 100) {
		return fmt.Errorf("DB_MAX_IDLE_CONNS must be between 1 and 100")
	}
	if cfg.DBMaxOpenConns != 0 && (cfg.DBMaxOpenConns < 1 || cfg.DBMaxOpenConns > 1000) {
		return fmt.Errorf("DB_MAX_OPEN_CONNS must be between 1 and 1000")
	}
	if cfg.DBConnMaxLifetimeMin != 0 && (cfg.DBConnMaxLifetimeMin < 1 || cfg.DBConnMaxLifetimeMin > 1440) {
		return fmt.Errorf("DB_CONN_MAX_LIFETIME_MIN must be between 1 and 1440 minutes")
	}
	if cfg.DBConnMaxIdleTimeMin != 0 && (cfg.DBConnMaxIdleTimeMin < 1 || cfg.DBConnMaxIdleTimeMin > 60) {
		return fmt.Errorf("DB_CONN_MAX_IDLE_TIME_MIN must be between 1 and 60 minutes")
	}

	if cfg.RedisDB < 0 || cfg.RedisDB > 15 {
		return fmt.Errorf("REDIS_DB must be an integer 0-15")
	}

	return validateCaptchaWeb(cfg)
}

func LoadConfig() (*Config, error) {
	_ = godotenv.Load()

	redisDB, err := parseRedisDB()
	if err != nil {
		return nil, err
	}

	cfg := &Config{
		BotToken:    os.Getenv("BOT_TOKEN"),
		BotVersion:  "5.2.0",
		ApiServer:   os.Getenv("API_SERVER"),
		WorkingMode: "worker",
		Debug:       typeConvertor{str: os.Getenv("DEBUG")}.Bool(),

		OwnerId:            typeConvertor{str: os.Getenv("OWNER_ID")}.Int64(),
		MessageDump:        typeConvertor{str: os.Getenv("MESSAGE_DUMP")}.Int64(),
		DropPendingUpdates: typeConvertor{str: os.Getenv("DROP_PENDING_UPDATES")}.Bool(),

		DatabaseURL: os.Getenv("DATABASE_URL"),

		DBMaxIdleConns:       typeConvertor{str: os.Getenv("DB_MAX_IDLE_CONNS")}.Int(),
		DBMaxOpenConns:       typeConvertor{str: os.Getenv("DB_MAX_OPEN_CONNS")}.Int(),
		DBConnMaxLifetimeMin: typeConvertor{str: os.Getenv("DB_CONN_MAX_LIFETIME_MIN")}.Int(),
		DBConnMaxIdleTimeMin: typeConvertor{str: os.Getenv("DB_CONN_MAX_IDLE_TIME_MIN")}.Int(),

		EnableDBMonitoring: typeConvertor{str: os.Getenv("ENABLE_DB_MONITORING")}.Bool(),

		RedisAddress:  getRedisAddress(),
		RedisURL:      getRedisURL(),
		RedisPassword: getRedisPassword(),
		RedisDB:       redisDB,

		HTTPPort: getHTTPPort(),

		UseWebhooks:   typeConvertor{str: os.Getenv("USE_WEBHOOKS")}.Bool(),
		WebhookDomain: os.Getenv("WEBHOOK_DOMAIN"),
		WebhookSecret: os.Getenv("WEBHOOK_SECRET"),

		EnablePerformanceMonitoring: typeConvertor{str: os.Getenv("ENABLE_PERFORMANCE_MONITORING")}.Bool(),
		EnableBackgroundStats:       typeConvertor{str: os.Getenv("ENABLE_BACKGROUND_STATS")}.Bool(),
		DispatcherMaxRoutines:       typeConvertor{str: os.Getenv("DISPATCHER_MAX_ROUTINES")}.Int(),

		ClearCacheOnStartup: typeConvertor{str: os.Getenv("CLEAR_CACHE_ON_STARTUP")}.Bool(),
		DisableCache:        typeConvertor{str: os.Getenv("DISABLE_CACHE")}.Bool(),

		CacheLocalTTLSeconds: getCacheLocalTTL(),
		CacheLocalMaxEntries: typeConvertor{str: os.Getenv("CACHE_LOCAL_MAX_ENTRIES")}.Int(),

		InactivityThresholdDays: typeConvertor{str: os.Getenv("INACTIVITY_THRESHOLD_DAYS")}.Int(),
		ActivityCheckInterval:   typeConvertor{str: os.Getenv("ACTIVITY_CHECK_INTERVAL")}.Int(),
		EnableAutoCleanup:       typeConvertor{str: os.Getenv("ENABLE_AUTO_CLEANUP")}.Bool(),

		HTTPMaxIdleConns:        typeConvertor{str: os.Getenv("HTTP_MAX_IDLE_CONNS")}.Int(),
		HTTPMaxIdleConnsPerHost: typeConvertor{str: os.Getenv("HTTP_MAX_IDLE_CONNS_PER_HOST")}.Int(),

		AutoMigrate:           typeConvertor{str: os.Getenv("AUTO_MIGRATE")}.Bool(),
		AutoMigrateSilentFail: typeConvertor{str: os.Getenv("AUTO_MIGRATE_SILENT_FAIL")}.Bool(),
		MigrationsPath:        os.Getenv("MIGRATIONS_PATH"),

		ResourceMaxGoroutines: typeConvertor{str: os.Getenv("RESOURCE_MAX_GOROUTINES")}.Int(),
		ResourceMaxMemoryMB:   typeConvertor{str: os.Getenv("RESOURCE_MAX_MEMORY_MB")}.Int(),
		ResourceGCThresholdMB: typeConvertor{str: os.Getenv("RESOURCE_GC_THRESHOLD_MB")}.Int(),

		EnablePPROF: typeConvertor{str: os.Getenv("ENABLE_PPROF")}.Bool(),

		MetricsAuthToken: os.Getenv("METRICS_AUTH_TOKEN"),

		EnableAISpam:   typeConvertor{str: os.Getenv("ENABLE_AISPAM")}.Bool(),
		TypeSafeAPIKey: os.Getenv("TYPESAFE_API_KEY"),
		AISpamModel:    os.Getenv("AISPAM_MODEL"),

		AnthropicAPIKey:      os.Getenv("ANTHROPIC_API_KEY"),
		AnthropicModel:       os.Getenv("ANTHROPIC_MODEL"),
		FeatherlessAPIKey:    os.Getenv("FEATHERLESS_API_KEY"),
		FeatherlessModel:     os.Getenv("FEATHERLESS_MODEL"),
		AIModerationProvider: os.Getenv("AI_MODERATION_PROVIDER"),

		EnableChat:           typeConvertor{str: os.Getenv("ENABLE_CHAT")}.Bool(),
		ChatAllowedGroups:    typeConvertor{str: os.Getenv("CHAT_ALLOWED_GROUPS")}.Int64List(),
		GeminiAPIKey:         os.Getenv("GEMINI_API_KEY"),
		ChatAnthropicModel:   os.Getenv("CHAT_ANTHROPIC_MODEL"),
		ChatMemoryModel:      os.Getenv("CHAT_MEMORY_MODEL"),
		ChatGeminiModel:      os.Getenv("CHAT_GEMINI_MODEL"),
		ChatFeatherlessModel: os.Getenv("CHAT_FEATHERLESS_MODEL"),
		ChatEmbedModel:       os.Getenv("CHAT_EMBED_MODEL"),

		DefaultTimezone: strings.TrimSpace(os.Getenv("DEFAULT_TIMEZONE")),

		CaptchaWebBaseURL:        strings.TrimSpace(os.Getenv("CAPTCHA_WEB_BASE_URL")),
		TelegramMiniAppShortName: strings.TrimSpace(os.Getenv("TELEGRAM_MINI_APP_SHORT_NAME")),
		TurnstileSiteKey:         strings.TrimSpace(os.Getenv("TURNSTILE_SITE_KEY")),
		TurnstileSecretKey:       strings.TrimSpace(os.Getenv("TURNSTILE_SECRET_KEY")),
		CaptchaWebTrustedProxies: strings.TrimSpace(os.Getenv("CAPTCHA_WEB_TRUSTED_PROXIES")),
	}

	cfg.setDefaults()

	if err := ValidateConfig(cfg); err != nil {
		return nil, fmt.Errorf("configuration validation failed: %w", err)
	}

	cfg.AllowedUpdates = []string{
		"message",
		"edited_message",
		"channel_post",
		"edited_channel_post",
		"inline_query",
		"chosen_inline_result",
		"callback_query",
		"shipping_query",
		"pre_checkout_query",
		"poll",
		"poll_answer",
		"my_chat_member",
		"chat_member",
		"chat_join_request",
		"message_reaction",
		"chat_boost",
		"removed_chat_boost",
	}

	cfg.ValidLangCodes = typeConvertor{str: os.Getenv("ENABLED_LOCALES")}.StringArray()
	if (len(cfg.ValidLangCodes) == 1 && cfg.ValidLangCodes[0] == "") || (len(cfg.ValidLangCodes) == 0) {
		cfg.ValidLangCodes = []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"}
	}
	// The default language is always offered, so a restricted list can never leave a
	// chat unable to switch back to it.
	if !slices.Contains(cfg.ValidLangCodes, "uk") {
		cfg.ValidLangCodes = append([]string{"uk"}, cfg.ValidLangCodes...)
	}

	return cfg, nil
}

func (cfg *Config) setDefaults() {
	if cfg.ApiServer == "" {
		cfg.ApiServer = "https://api.telegram.org"
	}
	if cfg.WorkingMode == "" {
		cfg.WorkingMode = "worker"
	}
	if cfg.RedisAddress == "" {
		// Kept for deployments that rely on a local Redis, but said aloud: a bot
		// that silently joins the wrong Redis splits its locks, pacers and
		// captcha challenges from the rest of the fleet.
		cfg.RedisAddress = DefaultRedisAddress
		if !cfg.DisableCache {
			log.Warnf("[Config] Neither REDIS_ADDRESS nor a parsable REDIS_URL is set; using the default %s", DefaultRedisAddress)
		}
	}
	if cfg.RedisDB == 0 && os.Getenv("REDIS_DB") != "0" {
		cfg.RedisDB = 1
	}

	if cfg.HTTPPort == 0 {
		cfg.HTTPPort = 8080
	}

	if cfg.InactivityThresholdDays == 0 {
		cfg.InactivityThresholdDays = 30
	}
	if cfg.ActivityCheckInterval == 0 {
		cfg.ActivityCheckInterval = 1
	}
	if os.Getenv("ENABLE_AUTO_CLEANUP") == "" {
		cfg.EnableAutoCleanup = true
	}

	if cfg.DBMaxIdleConns == 0 {
		cfg.DBMaxIdleConns = 50
	}
	if cfg.DBMaxOpenConns == 0 {
		cfg.DBMaxOpenConns = 200
	}
	if cfg.DBConnMaxLifetimeMin == 0 {
		cfg.DBConnMaxLifetimeMin = 240
	}
	if cfg.DBConnMaxIdleTimeMin == 0 {
		cfg.DBConnMaxIdleTimeMin = 60
	}

	if cfg.DispatcherMaxRoutines == 0 {
		cfg.DispatcherMaxRoutines = 200
	}

	if cfg.CacheLocalMaxEntries == 0 {
		cfg.CacheLocalMaxEntries = DefaultCacheLocalMaxEntries
	}

	if !cfg.Debug {
		if os.Getenv("ENABLE_PERFORMANCE_MONITORING") == "" {
			cfg.EnablePerformanceMonitoring = true
		}
		if os.Getenv("ENABLE_BACKGROUND_STATS") == "" {
			cfg.EnableBackgroundStats = true
		}
	}

	if cfg.HTTPMaxIdleConns == 0 {
		cfg.HTTPMaxIdleConns = 100
	}
	if cfg.HTTPMaxIdleConnsPerHost == 0 {
		cfg.HTTPMaxIdleConnsPerHost = 50
	}

	if cfg.MigrationsPath == "" {
		cfg.MigrationsPath = "migrations"
	}

	if cfg.ResourceMaxGoroutines == 0 {
		cfg.ResourceMaxGoroutines = 1000
	}
	if cfg.ResourceMaxMemoryMB == 0 {
		cfg.ResourceMaxMemoryMB = 500
	}
	if cfg.ResourceGCThresholdMB == 0 {
		cfg.ResourceGCThresholdMB = 400
	}

	// Global kill switch: on unless explicitly disabled. The feature stays
	// inert without TYPESAFE_API_KEY, so an unset flag is not a decision to
	// delete anything.
	if os.Getenv("ENABLE_AISPAM") == "" {
		cfg.EnableAISpam = true
	}

	cfg.AISpamModel = validAISpamModel(cfg.AISpamModel)

	// The model name ends up in a request body, so one that is not a plain
	// model id is replaced by the default instead of being used.
	if cfg.AnthropicModel == "" {
		cfg.AnthropicModel = claude.DefaultModel
	} else if !claude.ValidModel(cfg.AnthropicModel) {
		// The rejected value is never logged: setDefaults runs before registerSecrets, and a
		// variable pasted into the wrong place could be a key.
		log.Warnf("[Config] ANTHROPIC_MODEL (%d characters) is not a valid model name, using %s",
			utf8.RuneCountInString(cfg.AnthropicModel), claude.DefaultModel)
		cfg.AnthropicModel = claude.DefaultModel
	}
	cfg.ChatAnthropicModel = validChatModel("CHAT_ANTHROPIC_MODEL", cfg.ChatAnthropicModel, claude.DefaultModel)
	cfg.ChatMemoryModel = validChatModel("CHAT_MEMORY_MODEL", cfg.ChatMemoryModel, claude.DefaultModel)
	cfg.ChatGeminiModel = validChatModel("CHAT_GEMINI_MODEL", cfg.ChatGeminiModel, gemini.DefaultModel)
	cfg.ChatEmbedModel = validChatModel("CHAT_EMBED_MODEL", cfg.ChatEmbedModel, gemini.DefaultEmbedModel)
	cfg.FeatherlessModel = validFeatherlessModel("FEATHERLESS_MODEL", cfg.FeatherlessModel)
	cfg.ChatFeatherlessModel = validFeatherlessModel("CHAT_FEATHERLESS_MODEL", cfg.ChatFeatherlessModel)
	cfg.AIModerationProvider = validModerationAIProvider(cfg.AIModerationProvider)
}

// validChatModel returns value, or def when value is empty or not a plain model id. The
// rejected value is never logged, only its length, because a variable pasted into the wrong
// place could be a key.
func validChatModel(name, value, def string) string {
	value = strings.TrimSpace(value)
	switch {
	case value == "":
		return def
	case !claude.ValidModel(value):
		log.Warnf("[Config] %s (%d characters) is not a valid model name, using %s", name, utf8.RuneCountInString(value), def)
		return def
	}
	return value
}

// validAISpamModel returns value, or jev.DefaultModel when value is empty or not a model
// version. The rejected value is never logged, only its length.
func validAISpamModel(value string) string {
	value = strings.TrimSpace(value)
	switch {
	case value == "":
		return jev.DefaultModel
	case !jev.ValidModel(value):
		log.Warnf("[Config] AISPAM_MODEL (%d characters) is not a valid model name, using %s",
			utf8.RuneCountInString(value), jev.DefaultModel)
		return jev.DefaultModel
	}
	return value
}

// validFeatherlessModel returns value when it is a valid Hugging Face model id (owner/model),
// else empty (Featherless has no built-in default model). The rejected value is never logged.
func validFeatherlessModel(name, value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if !featherless.ValidModel(value) {
		log.Warnf("[Config] %s (%d characters) is not a valid Featherless model name (expected owner/model), leaving unset",
			name, utf8.RuneCountInString(value))
		return ""
	}
	return value
}

// validModerationAIProvider returns "anthropic", "featherless", or "" (auto). An unknown value
// is dropped with a warning that logs only its length.
func validModerationAIProvider(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	switch value {
	case "", "anthropic", "featherless":
		return value
	default:
		log.Warnf("[Config] AI_MODERATION_PROVIDER (%d characters) is not anthropic or featherless, using auto",
			utf8.RuneCountInString(value))
		return ""
	}
}

// registerSecrets registers every configured secret with logredact so its exact
// value is scrubbed from all log output.
func registerSecrets(cfg *Config) {
	logredact.RegisterSecret(
		cfg.BotToken,
		cfg.DatabaseURL,
		cfg.RedisPassword,
		cfg.WebhookSecret,
		cfg.MetricsAuthToken,
		cfg.TypeSafeAPIKey,
		cfg.AnthropicAPIKey,
		cfg.GeminiAPIKey,
		cfg.FeatherlessAPIKey,
		cfg.TurnstileSecretKey,
	)
}

func init() {
	if isCliModeActive() {
		AppConfig = &Config{}
		return
	}

	log.SetLevel(log.DebugLevel)
	log.SetFormatter(
		&log.JSONFormatter{
			DisableHTMLEscape: true,
			PrettyPrint:       false,
			CallerPrettyfier: func(f *runtime.Frame) (string, string) {
				return f.Function, fmt.Sprintf("%s:%d", path.Base(f.File), f.Line)
			},
		},
	)

	logredact.Install(nil)

	cfg, err := LoadConfig()
	if err != nil {
		if os.Getenv("BOT_TOKEN") == "" {
			// Keep the local cache layer at its production default so test
			// binaries exercise the same read path as a deployed bot.
			AppConfig = &Config{
				CacheLocalTTLSeconds: DefaultCacheLocalTTLSeconds,
				CacheLocalMaxEntries: DefaultCacheLocalMaxEntries,
			}
			return
		}
		log.Fatalf("[Config] Failed to load configuration: %v", err)
	}

	AppConfig = cfg

	registerSecrets(cfg)

	if cfg.Debug {
		log.SetLevel(log.DebugLevel)
	} else {
		log.SetLevel(log.InfoLevel)
	}
	log.SetReportCaller(cfg.Debug)

	for _, warning := range transportWarnings(cfg) {
		log.Warn(warning)
	}

	log.Info("[Config] Configuration loaded and validated successfully")
}
