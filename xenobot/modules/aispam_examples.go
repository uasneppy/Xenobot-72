package modules

import (
	"context"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/jev"
)

// Learn from corrections: while a group's switch is on, a checked message is sent with a few messages
// its admins called fine or spam, read fresh from the evidence the group keeps anyway.

const (
	// aispamExamplesEach is how many examples of each kind are sent.
	aispamExamplesEach = 3
	// aispamExamplesRead is how many of each kind are read to find them.
	aispamExamplesRead = 20

	aispamLabelKeep   = "keep"
	aispamLabelDelete = "delete"
)

// aispamExamplesLookup is a variable only so a test can make the read fail.
var aispamExamplesLookup = modevidence.Examples

// examples is what the group's admins decided before, for the request of this check: none while the
// switch is off, and none when the switch, the texts or the forget marks cannot be read. Every text
// goes through spamScrub. Left out are the judged message and its own text, a text the admins were
// not shown whole as a good one, and whatever its member or message has since been forgotten
// (/forgetme, /aiforget). Records older than a forget marker lives are not used.
func (t aispamTask) examples() []jev.Example {
	ctx, cancel := context.WithTimeout(aispamContext(), modRecordTimeout)
	defer cancel()
	settings, err := aispamSettingsRead(ctx, t.chatID)
	client := chatRedisClient()
	if err != nil || !settings.LearnCorrections || client == nil {
		return nil
	}
	own := aispamExampleText(t.text)
	seen := map[string]bool{own: true}
	var out []jev.Example
	for _, label := range []string{aispamLabelKeep, aispamLabelDelete} {
		good := label == aispamLabelKeep
		rows, err := aispamExamplesLookup(ctx, t.chatID, good, time.Now().Add(-chatForgetMarkerTTL()), aispamExamplesRead)
		if err != nil {
			log.Warnf("[AISpam] the examples of chat %d could not be read: %s", t.chatID, escalationErrClass(err))
			return nil
		}
		for n, i := 0, 0; i < len(rows) && n < aispamExamplesEach; i++ {
			row := rows[i]
			text := aispamExampleText(row.Text)
			switch {
			case strings.TrimSpace(text) == "" || seen[text]:
			case row.Fingerprint != "" && row.Fingerprint == t.fingerprint || row.MessageID == t.messageID:
			case good && (row.Repost == modevidence.RepostCut || !spamShownWhole(spamBlock(row.Text, row.Links))):
			case chatIsForgotten(ctx, client, t.chatID, row.TargetID, row.CreatedAt.Unix()):
			case chatAIForgot(ctx, client, t.chatID, row.MessageID):
			default:
				seen[text] = true
				out = append(out, jev.Example{Text: text, Label: label})
				n++
			}
		}
	}
	return out
}

// aispamExampleText is a text as an example carries it.
func aispamExampleText(s string) string {
	return aispamTruncate(spamScrub(s), jev.MaxExampleRunes)
}
