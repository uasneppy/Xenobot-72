package modules

import (
	"context"
	"errors"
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
// user IDs, @names and phone numbers removed first; first names written in the text are not looked
// for. The text stays tied to its record, which names the member; the export names nobody.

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
	// The verdict on a picture says nothing about its caption.
	if err != nil || evidence == nil || evidence.MediaID != "" {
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
		if err = aispamDropLabelled(ctx, chatID); err != nil {
			// At least the text just written must not stay.
			err = errors.Join(err, modevidence.Delete(ctx, recordID))
		}
	}
	if err != nil {
		log.Warnf("[AISpam] the kept texts of chat %d were not deleted: %s", chatID, escalationErrClass(err))
	}
}

var (
	spamScrubLink = regexp.MustCompile(`(?i)\b(?:tg://\S*|(?:https?://)?(?:www\.)?(t\.me|telegram\.me|telegram\.dog)/[^\s<>]*|https?://[^\s<>]+)`)
	spamScrubSub  = regexp.MustCompile(`(?i)\b[a-z0-9_]+\.t\.me\b`)
	spamScrubName = regexp.MustCompile(`(^|[^\p{L}\p{N}_])@[A-Za-z0-9_]{2,}(?:@[A-Za-z0-9_]+)*`)
	// Digits with anything but letters between them, so no separator splits a phone number. The
	// Hangul fillers are letters that show as nothing.
	spamScrubNumber = regexp.MustCompile(`\+?\(?\p{Nd}(?:(?:[^\p{L}\p{Nd}]|[\x{115F}\x{1160}\x{3164}\x{FFA0}])*\p{Nd})*`)
	// A link written without a scheme: a host name or IPv4 address with a path, query or fragment.
	spamScrubBare = regexp.MustCompile(`(?:(?:[\p{L}\p{M}\p{N}_-]+\.)+(?:\p{L}{2,}|xn--[A-Za-z0-9-]+)|(?:[0-9]{1,3}\.){3}[0-9]{1,3})\.?` +
		`(?::[0-9]+)?(?:/|[?#][\p{L}\p{N}_])[^\s<>]*`)
)

// spamScrub removes user IDs, @names and phone numbers from a text. A link keeps only its site,
// with or without http or https; anything else with 7 digits or more and no letter between them is a
// number, whatever it was.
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
			out.WriteString(spamScrubSite(link))
		}
		last = m[1]
	}
	out.WriteString(spamScrubPlain(s[last:]))
	return out.String()
}

// spamScrubSite is the site of an http or https link: its domain as written, without the user part
// before it and what follows. A host with no letter is no domain.
func spamScrubSite(link string) string {
	body, tail := spamLinkTail(link)
	start := strings.Index(body, "://") + 3
	domain := spamLinkHost(body[start:])
	domain = domain[strings.LastIndex(domain, "@")+1:]
	// A quote ends a host; whatever follows it unspaced goes with the path.
	if i := strings.IndexAny(domain, `"'`); i >= 0 {
		domain = domain[:i]
	}
	if strings.IndexFunc(domain, unicode.IsLetter) < 0 {
		domain = spamScrubDigits(domain)
	}
	return body[:start] + domain + tail
}

// spamLinkTail splits off the punctuation of the sentence that ends a link.
func spamLinkTail(link string) (body, tail string) {
	body = strings.TrimRight(link, `.,;:!?)]}»…"'`)
	return body, link[len(body):]
}

// spamLinkHost is what of a link without its scheme comes before the path, query and fragment.
func spamLinkHost(link string) string {
	if i := strings.IndexAny(link, "/?#"); i >= 0 {
		return link[:i]
	}
	return link
}

// spamScrubPlain is spamScrub for text with no http, https, t.me or tg link in it.
func spamScrubPlain(s string) string {
	s = spamScrubBare.ReplaceAllStringFunc(s, func(link string) string {
		body, tail := spamLinkTail(link)
		return spamLinkHost(body) + tail
	})
	s = spamScrubName.ReplaceAllString(s, "${1}@user")
	return spamScrubDigits(s)
}

// spamScrubDigits replaces every number of 7 digits or more.
func spamScrubDigits(s string) string {
	return spamScrubNumber.ReplaceAllStringFunc(s, func(number string) string {
		digits := 0
		for _, r := range number {
			if unicode.IsDigit(r) {
				digits++
			}
		}
		if digits < 7 {
			return number
		}
		return "[number]"
	})
}
