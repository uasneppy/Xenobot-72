package modules

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
)

// Texts kept to improve the AI spam filter (Phase 53, P53-04): while a group's Help improve switch is
// on, a decision of an admin keeps the text for spamLabelledLife under the label good or bad, with
// user IDs, @names and phone numbers removed first. The sender is never stored with it; first names
// written in the text are not looked for.

const spamLabelledLife = 90 * 24 * time.Hour

// spamSettingsFresh is the read the store path judges by. A variable only for tests.
var spamSettingsFresh = aispam.LoadSettingsFresh

// spamImprove reports whether the chat helps improve the filter; a read that fails is no.
func spamImprove(ctx context.Context, chatID int64) bool {
	ctx, cancel := context.WithTimeout(ctx, modRecordTimeout)
	defer cancel()
	settings, err := spamSettingsFresh(ctx, chatID)
	if err != nil {
		log.Warnf("[AISpam] settings of chat %d could not be read: %s", chatID, escalationErrClass(err))
		return false
	}
	return settings.Improve
}

// spamKeepLabelled labels the text of a decided record, when the group helps improve the filter. A
// text nobody was shown whole is never called good.
func spamKeepLabelled(ctx context.Context, chatID, recordID int64, label string) {
	if !spamImprove(ctx, chatID) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, modRecordTimeout)
	defer cancel()
	evidence, err := modevidence.Get(ctx, recordID)
	if err != nil || evidence == nil {
		return
	}
	if label == modevidence.LabelGood && (evidence.Repost == modevidence.RepostCut || !spamShownWhole(spamBlock(evidence.Text, evidence.Links))) {
		return
	}
	kept := modevidence.Kept{Text: spamScrub(evidence.Text), Links: spamScrub(evidence.Links)}
	if evidence.Repost == modevidence.RepostOffered && kept.Text != evidence.Text {
		kept.RepostText = evidence.Text
	}
	if err := modevidence.Label(ctx, recordID, label, kept, time.Now().Add(spamLabelledLife)); err != nil {
		log.Warnf("[AISpam] the text of record %d in chat %d was not labelled: %s", recordID, chatID, escalationErrClass(err))
		return
	}
	spamDropIfOff(ctx, chatID, recordID)
}

// spamKeepMissed stores the text of a /spam, labelled bad, when the group helps improve the filter.
func spamKeepMissed(chatID, recordID int64, task aispamTask) {
	ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
	defer cancel()
	if !spamImprove(ctx, chatID) {
		return
	}
	evidence := *aispamEvidence(task)
	evidence.RecordID, evidence.ChatID = recordID, chatID
	evidence.Text, evidence.Links = spamScrub(evidence.Text), spamScrub(evidence.Links)
	evidence.Labelled, evidence.Label = true, modevidence.LabelBad
	evidence.ExpiresAt = time.Now().Add(spamLabelledLife)
	if err := modevidence.Put(ctx, evidence); err != nil {
		log.Warnf("[AISpam] the text of record %d in chat %d was not stored: %s", recordID, chatID, escalationErrClass(err))
		return
	}
	spamDropIfOff(ctx, chatID, recordID)
}

// spamDropIfOff drops the kept texts again when the switch went off while one was being written.
// When the switch cannot be read, only the text just written goes.
func spamDropIfOff(ctx context.Context, chatID, recordID int64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), modRecordTimeout)
	defer cancel()
	settings, err := spamSettingsFresh(ctx, chatID)
	switch {
	case err != nil:
		log.Warnf("[AISpam] settings of chat %d could not be read: %s", chatID, escalationErrClass(err))
		err = modevidence.Delete(ctx, recordID)
	case !settings.Improve:
		err = aispamDropLabelled(ctx, chatID)
	}
	if err != nil {
		log.Warnf("[AISpam] the kept texts of chat %d were not deleted: %s", chatID, escalationErrClass(err))
	}
}

var (
	spamScrubLink = regexp.MustCompile(`(?i)\b(?:tg://\S*|(?:https?://)?(?:www\.)?(t\.me|telegram\.me|telegram\.dog)/[^\s<>"']*|https?://[^\s<>"']+)`)
	spamScrubSub  = regexp.MustCompile(`(?i)\b[a-z0-9_]+\.t\.me\b`)
	spamScrubName = regexp.MustCompile(`(^|[^\p{L}\p{N}_])@[A-Za-z0-9_]{2,}(?:@[A-Za-z0-9_]+)*`)
	// A run of digits with the signs a phone number is written with.
	spamScrubNumber = regexp.MustCompile(`\+?\(?\p{Nd}(?:[\p{Nd}\p{Zs}\p{Pd}()._/]*\p{Nd})?`)
	// A number is part of a domain name only when it is bare digits and the rest of a domain and a
	// path follow it; anything less certain is removed.
	spamScrubBare = regexp.MustCompile(`^[0-9]+$`)
	spamScrubTail = regexp.MustCompile(`^\.(?:[a-z0-9-]+\.)*[a-z]{2,}/`)
)

// spamScrub removes user IDs, @names and phone numbers from a text. A link keeps its domain; a
// run of 7 digits or more is a number, whatever it was.
func spamScrub(s string) string {
	s = spamScrubSub.ReplaceAllString(s, "user.t.me")
	var out strings.Builder
	last := 0
	for _, m := range spamScrubLink.FindAllStringSubmatchIndex(s, -1) {
		out.WriteString(spamScrubPlain(s[last:m[0]]))
		link := s[m[0]:m[1]]
		switch {
		case m[2] >= 0:
			out.WriteString(s[m[0]:m[3]] + "/…")
		case strings.HasPrefix(strings.ToLower(link), "tg:"):
			out.WriteString("tg://…")
		default:
			// Another site: the domain stays as written, only what follows is cleaned.
			host := strings.Index(link, "://") + 3
			if end := strings.IndexAny(link[host:], "/?#"); end >= 0 {
				out.WriteString(link[:host+end] + spamScrubPlain(link[host+end:]))
			} else {
				out.WriteString(link)
			}
		}
		last = m[1]
	}
	out.WriteString(spamScrubPlain(s[last:]))
	return out.String()
}

// spamScrubPlain is spamScrub for text with no link in it.
func spamScrubPlain(s string) string {
	s = spamScrubName.ReplaceAllString(s, "${1}@user")
	return spamScrubDigits(s)
}

// spamScrubDigits replaces every number of 7 digits or more, unless it is part of a domain name.
func spamScrubDigits(s string) string {
	var out strings.Builder
	last := 0
	for _, m := range spamScrubNumber.FindAllStringIndex(s, -1) {
		digits := 0
		for _, r := range s[m[0]:m[1]] {
			if unicode.IsDigit(r) {
				digits++
			}
		}
		domain := spamScrubBare.MatchString(s[m[0]:m[1]]) && spamScrubTail.MatchString(s[m[1]:])
		if digits < 7 || domain {
			continue
		}
		out.WriteString(s[last:m[0]] + "[number]")
		last = m[1]
	}
	out.WriteString(s[last:])
	return out.String()
}
