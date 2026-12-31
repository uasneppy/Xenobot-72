package modules

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/trustedlinks"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/trustedlink"
)

// Trusted links: a message whose every link leads to a website or a Telegram chat the group's
// admins listed passes the url lock and the newcomers' No links rule. Nothing else asks the list.

// trustedLinksTimeout bounds the read of a group's list.
const trustedLinksTimeout = 2 * time.Second

// trustedLinksWarn keeps an unreadable list to one line a chat an hour.
var trustedLinksWarn = memberDeleteWarnGate{label: "the trusted links read"}

// linksTrusted reports a message that has a link and only trusted ones. It is asked only after a
// link was found by a rule that is on. A list that cannot be read trusts nothing.
func linksTrusted(msg *gotgbot.Message) bool {
	ctx, cancel := context.WithTimeout(context.Background(), trustedLinksTimeout)
	defer cancel()
	entries, err := trustedlinks.Get(ctx, msg.Chat.Id)
	if err != nil {
		if trustedLinksWarn.allow(msg.Chat.Id, time.Now()) {
			log.WithField("chat_id", msg.Chat.Id).Warnf("[TrustedLinks] the list could not be read: %s", escalationErrClass(err))
		}
		return false
	}
	if len(entries) == 0 {
		return false
	}
	links, readable := moderationLinksOf(msg)
	return readable && len(links) > 0 &&
		!slices.ContainsFunc(links, func(link string) bool { return !trustedlink.Match(entries, link) })
}

// moderationLinksOf are the targets of every link moderationHasLink and newcomerHasLink can see:
// those of moderationMoreLinks, of the entities of every written part and of a quote from another
// chat, and every link written out. readable is false when a link's target cannot be told.
func moderationLinksOf(msg *gotgbot.Message) (links []string, readable bool) {
	view := moderationViewOf(msg)
	rich := moderationRichOf(msg)
	readable = !rich.unread
	links = append(links, moderationMoreLinks(msg)...)

	written := append(rich.written, aispamURLPattern.FindAllString(view.Own, -1)...)
	written = append(written, aispamURLPattern.FindAllString(view.QuotedExternal, -1)...)
	for _, link := range written {
		// The pattern takes the punctuation that follows a link in a sentence.
		links = append(links, strings.TrimRight(link, `.,;:!?…)]}'"»”’`))
	}

	texts := moderationTexts(msg)
	if msg.Quote != nil && moderationQuotesOutside(msg) {
		texts = append(texts, moderationText{msg.Quote.Text, msg.Quote.Entities})
	}
	for _, t := range texts {
		for _, e := range t.entities {
			target := e.Url
			switch {
			case target != "":
			case e.Type == "url":
				target = extractEntityText(t.text, e.Offset, e.Length)
			case e.Type != "text_link":
				continue
			}
			if target == "" {
				readable = false
				continue
			}
			links = append(links, target)
		}
	}
	return links, readable
}
