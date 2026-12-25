package config

import (
	"strings"
	"testing"
)

// TestTransportWarnings proves that a remote database or Redis reached without required TLS is
// warned about once each, a local or encrypted one is not, and no warning repeats the address.
func TestTransportWarnings(t *testing.T) {
	for _, name := range []string{"PGHOST", "PGSSLMODE", "PGSERVICE", "PGSSLROOTCERT"} {
		t.Setenv(name, "")
	}
	const remoteDB = "postgres://bot:s3cret@db.example.com/x?sslmode=require"
	for _, tc := range []struct {
		name                          string
		database, redisAddr, redisURL string
		wantDB, wantRedis             bool
	}{
		{name: "no sslmode", database: "postgres://bot:s3cret@db.example.com/x", wantDB: true},
		{name: "disable", database: "postgres://bot:s3cret@203.0.113.7/x?sslmode=disable", wantDB: true},
		{name: "allow", database: "postgres://bot@db.example.com/x?sslmode=allow", wantDB: true},
		{name: "prefer, keyword form", database: "host=db.example.com user=bot sslmode=prefer", wantDB: true},
		{name: "require", database: remoteDB},
		{name: "verify-full", database: "postgres://bot@db.example.com/x?sslmode=verify-full&sslrootcert=system"},
		{name: "second host remote", database: "postgres://bot@localhost,db.example.com/x?sslmode=disable", wantDB: true},
		{name: "loopback", database: "postgres://bot@127.0.0.1/x?sslmode=disable"},
		{name: "IPv6 loopback", database: "postgres://bot@[::1]:5432/x"},
		{name: "localhost", database: "postgres://bot@localhost/x"},
		{name: "compose service", database: "postgres://bot@postgres:5432/x"},
		{name: "private address", database: "postgres://bot@10.1.2.3/x"},
		{name: "unix socket", database: "host=/var/run/postgresql user=bot"},
		{name: "remote Redis address", redisAddr: "redis.example.com:6379", wantRedis: true},
		{name: "remote Redis URL", redisURL: "redis://:s3cret@203.0.113.7:6379", wantRedis: true},
		{name: "Redis over TLS", redisAddr: "redis.example.com:6379", redisURL: "rediss://:s3cret@redis.example.com:6379"},
		{name: "local Redis", redisAddr: "redis:6379"},
		{name: "private Redis", redisURL: "redis://172.16.0.9:6379"},
		{name: "both remote", database: "postgres://bot@db.example.com/x", redisAddr: "redis.example.com:6379", wantDB: true, wantRedis: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{DatabaseURL: tc.database, RedisAddress: tc.redisAddr, RedisURL: tc.redisURL}
			if cfg.DatabaseURL == "" {
				cfg.DatabaseURL = remoteDB
			}
			var gotDB, gotRedis bool
			warnings := transportWarnings(cfg)
			for _, warning := range warnings {
				gotDB = gotDB || strings.Contains(warning, "sslmode=verify-full")
				gotRedis = gotRedis || strings.Contains(warning, "rediss://")
				for _, secret := range []string{"s3cret", "example.com", "203.0.113.7"} {
					if strings.Contains(warning, secret) {
						t.Errorf("warning %q names %q", warning, secret)
					}
				}
			}
			want := 0
			if tc.wantDB {
				want++
			}
			if tc.wantRedis {
				want++
			}
			if gotDB != tc.wantDB || gotRedis != tc.wantRedis || len(warnings) != want {
				t.Errorf("warnings = %q, want database %v Redis %v", warnings, tc.wantDB, tc.wantRedis)
			}
		})
	}
	if warnings := transportWarnings(&Config{DatabaseURL: remoteDB, RedisAddress: "redis.example.com:6379", DisableCache: true}); len(warnings) != 0 {
		t.Errorf("warnings with the cache off = %q, want none", warnings)
	}
}
