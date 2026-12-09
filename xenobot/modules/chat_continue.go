package modules

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// chatContinueMinOverlap is the shortest repeated stretch joinContinuation removes.
const chatContinueMinOverlap = 20

// chatContinueShortReplyRunes is the visible length under which a cut-off conversation reply is
// continued; a longer one is already a full reply and keeps its first answer.
const chatContinueShortReplyRunes = 600

func collapseSpaces(s string) string { return strings.Join(strings.Fields(s), " ") }

// joinContinuation joins a cut-off answer and its continuation: leading whitespace of second is
// trimmed, the longest suffix of first (at least chatContinueMinOverlap runes, compared case-sensitively
// after collapsing whitespace) that starts second is removed from second, and the two parts are joined
// with one space unless one side already ends or starts with whitespace or punctuation.
func joinContinuation(first, second string) string {
	second = strings.TrimLeftFunc(second, unicode.IsSpace)
	if second == "" {
		return first
	}
	f := []rune(collapseSpaces(first))
	s := collapseSpaces(second)
	sr := []rune(s)
	max := len(f)
	if len(sr) < max {
		max = len(sr)
	}
	for n := max; n >= chatContinueMinOverlap; n-- {
		if string(f[len(f)-n:]) == string(sr[:n]) {
			s = string(sr[n:])
			second = strings.TrimLeftFunc(s, unicode.IsSpace)
			break
		}
	}
	if second == "" {
		return first
	}
	fl, _ := utf8.DecodeLastRuneInString(first)
	sf, _ := utf8.DecodeRuneInString(second)
	if first == "" || unicode.IsSpace(fl) || unicode.IsPunct(fl) || unicode.IsPunct(sf) {
		return first + second
	}
	return first + " " + second
}

// chatContinue asks the provider once more for the rest of an answer it cut off at the token limit.
// reserve takes the hourly budget unit the extra call needs (nil or false keeps the first answer). Any
// failure, refusal, empty answer or cancelled root returns first unchanged and is never a breaker
// failure: the first answer is still a usable, if short, one.
func chatContinue(ctx, root context.Context, call chatCall, provider string, req chatRequest, first chatAnswer, reserve func() bool) chatAnswer {
	if first.Outcome != chatTruncated || strings.TrimSpace(first.Text) == "" || root.Err() != nil {
		return first
	}
	if reserve != nil && !reserve() {
		log.WithField("chat_id", call.ChatID).Debug("[Chat] no allowance left to continue a cut-off answer")
		return first
	}
	note := "\n\n" + chatprompt.ContinueNote(first.Text)
	req.User += note
	if req.UserNoMedia != "" {
		req.UserNoMedia += note
	}
	second, err := chatConverse(ctx, root, call, provider, req)
	if err != nil || second.Outcome == chatRefused || strings.TrimSpace(second.Text) == "" {
		return first
	}
	first.Text = joinContinuation(first.Text, second.Text)
	first.Outcome = second.Outcome
	first.InputTokens += second.InputTokens
	first.OutputTokens += second.OutputTokens
	first.CacheReadTokens += second.CacheReadTokens
	first.CacheWriteTokens += second.CacheWriteTokens
	first.ThoughtTokens += second.ThoughtTokens
	first.TextOnly = first.TextOnly || second.TextOnly
	return first
}
