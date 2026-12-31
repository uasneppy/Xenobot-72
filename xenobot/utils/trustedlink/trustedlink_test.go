//go:build testtools

package trustedlink

import "testing"

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"example.com":                          "example.com",
		"  HTTPS://WWW.Example.COM/a?b#c  ":    "example.com",
		"http://user:pw@example.com:8080/path": "example.com",
		"example.com.":                         "example.com",
		"docs.example.co.uk":                   "docs.example.co.uk",
		"bücher.de":                            "xn--bcher-kva.de",
		"www.co.uk.example.org":                "co.uk.example.org",
		"t.me/SomeChannel":                     "t.me/somechannel",
		"https://telegram.me/SomeChannel/12":   "t.me/somechannel",
		"telegram.dog/somechannel":             "t.me/somechannel",
		"https://t.me/somechannel?start=1":     "t.me/somechannel",
	} {
		got, ok := Normalize(in)
		if !ok || got != want {
			t.Errorf("Normalize(%q) = %q, %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{
		"", "   ", "com", "co.uk", "localhost", "github.io", "1.2.3.4", "http://[::1]/", "0x7f.0.0.1", "127.1",
		"t.me", "https://t.me/", "telegram.me", "t.me/+AbCdEf123", "t.me/joinchat/AbCdEf", "t.me/c/123/4",
		"t.me/s/somechannel", "t.me/share/url?url=evil.com", "t.me/proxy?server=x", "t.me/addstickers/x",
		"somechannel.t.me", "tg://resolve?domain=x", "mailto:a@example.com", "ftp://example.com",
		"javascript:alert(1)", "exa mple.com", `example.com\evil.com`, "exa%6dple.com", "example..com",
		"two.com other.com", "-bad.com", "a@b", "@somechannel",
	} {
		if got, ok := Normalize(in); ok {
			t.Errorf("Normalize(%q) = %q, want a refusal", in, got)
		}
	}
}

func TestMatch(t *testing.T) {
	entries := []string{"trusted.com", "t.me/goodchannel", "xn--bcher-kva.de"}
	for _, link := range []string{
		"trusted.com", "https://trusted.com/a/b?c=d#e", "http://TRUSTED.com", "www.trusted.com", "docs.trusted.com/x",
		"trusted.com.", "https://trusted.com:443/", "https://bücher.de/", "https://xn--bcher-kva.de",
		"t.me/goodchannel", "https://t.me/GoodChannel/15", "http://telegram.me/goodchannel?start=x", "t.me/goodchannel/",
	} {
		if !Match(entries, link) {
			t.Errorf("Match(%q) = false, want trusted", link)
		}
	}
	for _, link := range []string{
		"", "https://trusted.com@evil.com", "https://evil.com@trusted.com", "trusted.com.evil.com",
		"eviltrusted.com", "https://trusted.co", "https://trusted.com-evil.com", `https://trusted.com\@evil.com`,
		`https://evil.com\.trusted.com`, "https://trusted%2ecom.evil.com", "https://truѕted.com", "https://evil.com/trusted.com",
		"https://evil.com?u=https://trusted.com", "https://evil.com#@trusted.com", "tg://resolve?domain=goodchannel",
		"tg://openmessage?user_id=1", "mailto:a@trusted.com", "https://t.me/otherchannel", "https://t.me/goodchannelx",
		"https://t.me/+goodchannel", "https://t.me/joinchat/goodchannel", "https://t.me/goodchannel/../otherchannel",
		"https://t.me/goodchannel/%2e%2e/otherchannel", "https://goodchannel.t.me", "https://t.me", "https://t.me/s/goodchannel",
		"https:/trusted.com", "https:///trusted.com", "//evil.com", "https://trusted.com:evil/", "trusted.com\nevil.com",
		"https://trusted.com\u202e/", "ht\u200btps://trusted.com",
	} {
		if Match(entries, link) {
			t.Errorf("Match(%q) = true, want untrusted", link)
		}
	}
	if Match(nil, "https://trusted.com") {
		t.Error("an empty list trusts nothing")
	}
}
