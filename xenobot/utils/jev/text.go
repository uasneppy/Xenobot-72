package jev

import (
	"net/url"
	"regexp"
	"strings"
)

const (
	// MaxMessageRunes is how much of a message is sent to the model: the longest text or caption
	// Telegram takes, so only longer input put together from several parts is cut.
	MaxMessageRunes = 4096
	// CutMark stands where MessageText left out the middle of a text.
	CutMark = "\n[… the middle of the message is left out …]\n"
	// MaxLinkDomains is how many link domains are sent.
	MaxLinkDomains = 5
)

// URLPattern finds the links written in a message.
var URLPattern = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"]+|(?i)\bt\.me/[^\s<>"]+`)

// Truncate cuts s to at most limit characters. A limit of 0 or less cuts nothing.
func Truncate(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit])
}

// MessageText is what of a message's text is sent: all of it, or of one longer than MaxMessageRunes
// its first and its last half of that many characters, so an advertisement at the end of a long text
// is seen too.
func MessageText(s string) string {
	if len(s) <= MaxMessageRunes {
		return s
	}
	runes := []rune(s)
	if len(runes) <= MaxMessageRunes {
		return s
	}
	const half = MaxMessageRunes / 2
	return string(runes[:half]) + CutMark + string(runes[len(runes)-half:])
}

// LinkDomains turns link candidates into distinct domains, capped at MaxLinkDomains.
func LinkDomains(raw []string) []string {
	var (
		domains []string
		seen    = make(map[string]struct{}, len(raw))
	)
	for _, candidate := range raw {
		host := linkHost(candidate)
		if host == "" {
			continue
		}
		if _, ok := seen[host]; ok {
			continue
		}
		seen[host] = struct{}{}
		domains = append(domains, host)
		if len(domains) == MaxLinkDomains {
			break
		}
	}
	return domains
}

func linkHost(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), ".,;:!?)]}")
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		parsed, err = url.Parse("https://" + trimmed)
		if err != nil || parsed.Host == "" {
			return ""
		}
	}
	host := strings.ToLower(parsed.Hostname())
	host = strings.TrimPrefix(host, "www.")
	if host == "" || !strings.Contains(host, ".") {
		return ""
	}
	return host
}
