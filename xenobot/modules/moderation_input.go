package modules

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// moderationView is what the blacklist and the AI spam filter judge of one message.
type moderationView struct {
	// Own is the member's text, caption and link targets, then the poll question, options,
	// description, quiz explanation and their link targets, one per line.
	Own string
	// QuotedExternal is the part quoted from another chat, its link targets and that
	// chat's title. A quote of this group's own messages is never in it, so nobody is
	// judged for quoting a spammer.
	QuotedExternal string
}

func moderationViewOf(msg *gotgbot.Message) moderationView {
	if msg == nil {
		return moderationView{}
	}
	own := []string{buildModerationMatchText(msg), moderationPollText(msg.Poll)}
	view := moderationView{Own: joinNonEmpty(append(own, moderationPollLinks(msg.Poll)...)...)}

	// Telegram also sets external_reply for a reply across topics of one forum, which is
	// not another chat.
	reply := msg.ExternalReply
	if reply == nil || (reply.Chat != nil && reply.Chat.Id == msg.Chat.Id) {
		return view
	}
	var parts []string
	if msg.Quote != nil {
		parts = append(parts, msg.Quote.Text)
		parts = append(parts, extractEntityURLs(msg.Quote.Text, msg.Quote.Entities)...)
	}
	view.QuotedExternal = joinNonEmpty(append(parts, externalReplyTitle(reply))...)
	return view
}

// externalReplyTitle is the title of the chat an external reply comes from, "" for a
// private person's message.
func externalReplyTitle(reply *gotgbot.ExternalReplyInfo) string {
	if reply.Origin != nil {
		origin := reply.Origin.MergeMessageOrigin()
		if origin.Chat != nil {
			return origin.Chat.Title
		}
		if origin.SenderChat != nil {
			return origin.SenderChat.Title
		}
	}
	if reply.Chat != nil {
		return reply.Chat.Title
	}
	return ""
}

// moderationPollText is the poll question, its options, description and quiz explanation,
// one per line.
func moderationPollText(poll *gotgbot.Poll) string {
	if poll == nil {
		return ""
	}
	parts := []string{poll.Question}
	for _, option := range poll.Options {
		parts = append(parts, option.Text)
	}
	return joinNonEmpty(append(parts, poll.Description, poll.Explanation)...)
}

// moderationPollLinks are the link targets of the poll's description and quiz explanation.
func moderationPollLinks(poll *gotgbot.Poll) []string {
	if poll == nil {
		return nil
	}
	links := extractEntityURLs(poll.Description, poll.DescriptionEntities)
	return append(links, extractEntityURLs(poll.Explanation, poll.ExplanationEntities)...)
}

// joinNonEmpty joins the parts that hold anything but white space, one per line.
func joinNonEmpty(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "\n")
}

// MatchText is everything the word lists are matched against.
func (v moderationView) MatchText() string {
	return joinNonEmpty(v.Own, v.QuotedExternal)
}

// Hash identifies what was judged: 16 hex digits of a SHA-256 over both parts and any extra
// text a judge is also sent, each length-prefixed so that text moving between them changes it.
func (v moderationView) Hash(extra ...string) string {
	buf := fmt.Appendf(nil, "%d:%s%d:%s", len(v.Own), v.Own, len(v.QuotedExternal), v.QuotedExternal)
	for _, part := range extra {
		buf = fmt.Appendf(buf, "%d:%s", len(part), part)
	}
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:8])
}

// buildModerationMatchText builds a unified searchable string for moderation.
// It includes message text, caption text, and URL entities from both.
func buildModerationMatchText(msg *gotgbot.Message) string {
	if msg == nil {
		return ""
	}

	// No entities means no URL can be extracted: skip the slice/map allocations
	// and reproduce the trim + dedupe of Text and Caption directly.
	if len(msg.Entities) == 0 && len(msg.CaptionEntities) == 0 {
		text := strings.TrimSpace(msg.Text)
		caption := strings.TrimSpace(msg.Caption)
		switch {
		case text == "":
			return caption
		case caption == "" || caption == text:
			return text
		default:
			return text + "\n" + caption
		}
	}

	parts := make([]string, 0, 4)
	seen := make(map[string]struct{})
	appendUnique := func(s string) {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return
		}
		if _, ok := seen[trimmed]; ok {
			return
		}
		seen[trimmed] = struct{}{}
		parts = append(parts, trimmed)
	}

	appendUnique(msg.Text)
	appendUnique(msg.Caption)

	for _, url := range extractEntityURLs(msg.Text, msg.Entities) {
		appendUnique(url)
	}
	for _, url := range extractEntityURLs(msg.Caption, msg.CaptionEntities) {
		appendUnique(url)
	}

	return strings.Join(parts, "\n")
}

func extractEntityURLs(source string, entities []gotgbot.MessageEntity) []string {
	if len(entities) == 0 {
		return nil
	}

	// Allocate lazily: most messages carry entities that are not URLs.
	var urls []string
	for _, entity := range entities {
		if entity.Url != "" {
			urls = append(urls, entity.Url)
			continue
		}
		// "url" entities store raw links in the text/caption itself.
		if entity.Type == "url" {
			if extracted := extractEntityText(source, entity.Offset, entity.Length); extracted != "" {
				urls = append(urls, extracted)
			}
		}
	}
	if urls == nil {
		return []string{}
	}
	return urls
}

// extractEntityText returns the UTF-16 code-unit range [offset, offset+length)
// of source. The walk is single pass: encoding the whole source per entity is
// wasteful for messages with many links. Boundary handling matches
// utf16.Encode/Decode round tripping, including code units that split a
// surrogate pair (those decode to U+FFFD).
func extractEntityText(source string, offset, length int64) string {
	if source == "" || offset < 0 || length <= 0 {
		return ""
	}

	end := offset + length
	var (
		unit int64
		b    strings.Builder
	)
	// Code units never outnumber source bytes, so this stays bounded.
	b.Grow(int(min(length, int64(len(source)))))
	for _, r := range source {
		if unit >= end {
			return b.String()
		}

		width := int64(1)
		if r > 0xFFFF {
			width = 2
		}

		covered := min(unit+width, end) - max(unit, offset)
		switch {
		case covered == width:
			b.WriteRune(r)
		case covered > 0:
			b.WriteRune(utf8.RuneError)
		}
		unit += width
	}

	// Whole source walked: apply the same range check utf16.Encode would have.
	if offset >= unit || length > unit-offset {
		return ""
	}
	return b.String()
}
