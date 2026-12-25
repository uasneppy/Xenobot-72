package config

import (
	"net"
	"net/netip"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// transportWarnings returns the startup warnings for a database or Redis that is not on this
// host or its private network and can be reached without TLS. No warning holds any part of an
// address.
func transportWarnings(cfg *Config) []string {
	var warnings []string
	if databaseMayBePlaintext(cfg.DatabaseURL) {
		warnings = append(warnings, "[Config] DATABASE_URL points to a remote database without required TLS: "+
			"what the bot stores can be read on the way. Set sslmode=verify-full.")
	}
	if !cfg.DisableCache && redisIsPlaintext(cfg) {
		warnings = append(warnings, "[Config] Redis is remote and the connection is not encrypted. "+
			"Set REDIS_URL to a rediss:// address and leave REDIS_ADDRESS unset.")
	}
	return warnings
}

// databaseMayBePlaintext reads the address as the driver does and reports whether it can reach
// a remote host without TLS: sslmode absent, disable, allow or prefer. An address the driver
// refuses is left to the connection attempt to report.
func databaseMayBePlaintext(address string) bool {
	parsed, err := pgconn.ParseConfig(address)
	if err != nil {
		return false
	}
	if parsed.TLSConfig == nil && !isLocalHost(parsed.Host) {
		return true
	}
	for _, fallback := range parsed.Fallbacks {
		if fallback.TLSConfig == nil && !isLocalHost(fallback.Host) {
			return true
		}
	}
	return false
}

// redisIsPlaintext reports whether the Redis connection the bot makes is remote and without
// TLS. REDIS_ADDRESS is always without TLS; a REDIS_URL has it with the rediss scheme.
func redisIsPlaintext(cfg *Config) bool {
	if cfg.RedisURL != "" {
		parsed, err := url.Parse(cfg.RedisURL)
		return err == nil && parsed.Scheme == "redis" && !isLocalHost(parsed.Hostname())
	}
	if strings.HasPrefix(cfg.RedisAddress, "/") {
		return false
	}
	host, _, err := net.SplitHostPort(cfg.RedisAddress)
	if err != nil {
		host = cfg.RedisAddress
	}
	return !isLocalHost(host)
}

// isLocalHost reports whether traffic to host stays on this machine or a private network: an
// empty host or socket path, localhost, a name with one label (a compose or cluster service),
// or a loopback, private or link-local address.
func isLocalHost(host string) bool {
	if host == "" || strings.HasPrefix(host, "/") || strings.HasPrefix(host, "@") {
		return true
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()
	}
	host = strings.ToLower(host)
	return !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost")
}
