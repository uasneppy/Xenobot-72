// Package trustedlink decides whether a link leads somewhere a group's admins trust. It is pure:
// it reads nothing and asks nobody. Whatever it cannot read for sure is not trusted.
package trustedlink

import (
	"net"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

// MaxEntryRunes is the longest stored entry.
const MaxEntryRunes = 255

// telegramHost is the one name entries and links of Telegram's own link hosts are compared under.
const telegramHost = "t.me"

// telegramPaths are first path parts of a t.me link that name no chat: each leads wherever the rest
// of the link says.
var telegramPaths = []string{
	"joinchat", "share", "proxy", "socks", "addstickers", "addemoji", "addtheme", "addlist", "setlanguage",
	"confirmphone", "login", "invoice", "giftcode", "boost", "contact",
}

// link is a link's host in ASCII lower case and, for Telegram's hosts, its first path part.
type link struct {
	host, chat string
}

// Normalize turns what an admin typed (a full link or a bare host) into the entry to store: the
// host, or t.me/<name> for a Telegram chat. It refuses IP addresses, single labels, public
// suffixes, invite links and everything it cannot read.
func Normalize(input string) (string, bool) {
	l, ok := parse(strings.TrimSpace(input), true)
	if !ok {
		return "", false
	}
	if l.host == telegramHost {
		return telegramHost + "/" + l.chat, true
	}
	if rest, cut := strings.CutPrefix(l.host, "www."); cut && registrable(rest) {
		l.host = rest
	}
	if !registrable(l.host) || len(l.host) > MaxEntryRunes {
		return "", false
	}
	return l.host, true
}

// Match reports whether target, a link as a message carries it, is covered by one of the entries:
// its host is an entry or a subdomain of one, or it is a link to a trusted Telegram chat.
func Match(entries []string, target string) bool {
	l, ok := parse(target, false)
	if !ok {
		return false
	}
	if l.host == telegramHost {
		return slices.Contains(entries, telegramHost+"/"+l.chat)
	}
	return slices.ContainsFunc(entries, func(e string) bool {
		return !strings.Contains(e, "/") && (l.host == e || strings.HasSuffix(l.host, "."+e))
	})
}

// registrable reports a host that somebody can own: more than a public suffix.
func registrable(host string) bool {
	_, err := publicsuffix.EffectiveTLDPlusOne(host)
	return err == nil
}

// parse reads a web link, with or without its scheme. A link with user information is read only
// for a typed entry with its scheme: in a message it is the classic way to show one host and open
// another.
func parse(raw string, typed bool) (link, bool) {
	rest, hasScheme, ok := stripScheme(raw)
	if !ok {
		return link{}, false
	}
	authority, path := rest, ""
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		authority, path = rest[:i], rest[i:]
	}
	if i := strings.LastIndexByte(authority, '@'); i >= 0 {
		// Without a scheme it is a mail address or another scheme, mailto: among them.
		if !typed || !hasScheme {
			return link{}, false
		}
		authority = authority[i+1:]
	}
	host, port, hasPort := strings.Cut(authority, ":")
	if hasPort && (port == "" || strings.Trim(port, "0123456789") != "") {
		return link{}, false
	}
	host, ok = asciiHost(host)
	if !ok {
		return link{}, false
	}
	switch {
	case host == telegramHost || host == "www."+telegramHost || host == "telegram.me" || host == "telegram.dog":
		chat, ok := telegramChat(path)
		return link{host: telegramHost, chat: chat}, ok
	case strings.HasSuffix(host, "."+telegramHost) || strings.HasSuffix(host, ".telegram.me") || strings.HasSuffix(host, ".telegram.dog"):
		// name.t.me opens the chat "name": never a subdomain of a trusted host.
		return link{}, false
	}
	return link{host: host}, true
}

// stripScheme cuts http:// or https://. It refuses another scheme and a link with a character that
// readers take differently: a backslash, white space, a control or an invisible one.
func stripScheme(raw string) (rest string, hasScheme, ok bool) {
	if raw == "" || !utf8.ValidString(raw) || strings.ContainsFunc(raw, func(r rune) bool {
		return r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) {
		return "", false, false
	}
	scheme, after, found := strings.Cut(raw, "://")
	if !found || strings.ContainsAny(scheme, "/?#.") {
		return raw, false, true
	}
	return after, true, strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https")
}

// asciiHost is the host in its punycode form, lower case and without its final dot. IP addresses in
// any spelling, single labels and names with other characters are refused.
func asciiHost(host string) (string, bool) {
	if strings.Contains(host, "%") {
		return "", false
	}
	ascii, err := idna.Lookup.ToASCII(host)
	if err != nil {
		return "", false
	}
	ascii = strings.TrimSuffix(strings.ToLower(ascii), ".")
	labels := strings.Split(ascii, ".")
	if len(labels) < 2 || net.ParseIP(ascii) != nil {
		return "", false
	}
	for _, label := range labels {
		if label == "" || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") ||
			strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
			return "", false
		}
	}
	// A last label that reads as a number is a spelling of an IP address.
	last := labels[len(labels)-1]
	if strings.Trim(last, "0123456789") == "" || strings.HasPrefix(last, "0x") {
		return "", false
	}
	return ascii, true
}

// telegramChat is the lower-cased chat name a t.me path starts with. Invite links, Telegram's own
// pages and paths that climb out of the name are refused.
func telegramChat(path string) (string, bool) {
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for _, part := range parts {
		if part == "." || part == ".." || strings.Contains(strings.ToLower(part), "%2e") {
			return "", false
		}
	}
	chat := strings.ToLower(parts[0])
	if len(chat) < 3 || len(chat) > 32 || strings.Trim(chat, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" ||
		slices.Contains(telegramPaths, chat) {
		return "", false
	}
	return chat, true
}
