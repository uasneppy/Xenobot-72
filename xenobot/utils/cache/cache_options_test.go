package cache

import (
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
)

func TestNewRedisOptionsPreservesURLSemantics(t *testing.T) {
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("REDIS_DB", "")

	options, err := newRedisOptions(&config.Config{
		RedisURL: "rediss://alice:secret@redis.example.com:6380/0",
	})
	if err != nil {
		t.Fatalf("newRedisOptions() error = %v", err)
	}
	if options.Addr != "redis.example.com:6380" {
		t.Fatalf("Addr = %q, want redis.example.com:6380", options.Addr)
	}
	if options.Username != "alice" || options.Password != "secret" {
		t.Fatalf("credentials = %q/%q, want alice/secret", options.Username, options.Password)
	}
	if options.DB != 0 {
		t.Fatalf("DB = %d, want 0", options.DB)
	}
	if options.TLSConfig == nil {
		t.Fatal("TLSConfig = nil for rediss URL")
	}
}

func TestNewRedisOptionsUsesDirectConfiguration(t *testing.T) {
	options, err := newRedisOptions(&config.Config{
		RedisAddress:  "redis:6379",
		RedisPassword: "secret",
		RedisDB:       0,
	})
	if err != nil {
		t.Fatalf("newRedisOptions() error = %v", err)
	}
	if options.Addr != "redis:6379" || options.Password != "secret" || options.DB != 0 {
		t.Fatalf("options = %#v", options)
	}
}

// TestNewRedisOptionsNeverEchoesTheURL holds UTL-05: an unparsable REDIS_URL is
// reported in a redacted form, never with its password.
func TestNewRedisOptionsNeverEchoesTheURL(t *testing.T) {
	const password = "pa/ss w0rd-s3cret"
	_, err := newRedisOptions(&config.Config{
		RedisURL: "redis://default:" + password + "@redis:63 79",
	})
	if err == nil {
		t.Fatal("newRedisOptions() accepted an unparsable REDIS_URL")
	}
	if strings.Contains(err.Error(), password) || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("error carries the password: %v", err)
	}
	if !strings.Contains(err.Error(), "[REDACTED]@redis:63 79") {
		t.Fatalf("error = %v, want the redacted URL", err)
	}
}
