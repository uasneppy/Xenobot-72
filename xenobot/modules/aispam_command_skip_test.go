//go:build testtools

package modules

import (
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// TestAISpamCommandSkipNeedsARegisteredName holds LKR-03: only a command this bot
// registers is skipped by /aispam; a slash word that names no command of the bot (a
// spammer's `/x scam link`) is judged like any other text, and a command addressed to
// another bot is judged too.
func TestAISpamCommandSkipNeedsARegisteredName(t *testing.T) {
	// The registry is process-wide; ban is a real command of the bot, so recording it again
	// changes nothing for any other test.
	_ = helpers.NewBotCommand("ban", nil)

	cases := []struct {
		text string
		want bool
	}{
		{"/ban @someone", true},
		{"/BAN@XenoBot spam", true},
		{"/ban@otherbot", false},
		{"/x scam link https://t.me/spam", false},
		{"/joinnow free crypto", false},
		{"hello /ban", false},
		{"/", false},
	}
	for _, c := range cases {
		if got := aispamIsCommandForBot(c.text, "xenobot"); got != c.want {
			t.Errorf("aispamIsCommandForBot(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}
