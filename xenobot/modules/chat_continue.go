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

// joinContinuation joins a cut-off answer and its continuation. The overlap (the longest suffix of first
// of at least chatContinueMinOverlap runes that starts second, compared case-sensitively after collapsing
// whitespace) is removed from the original second, so its line breaks survive. The parts are joined with
// one space; with the line break second started with when it did; with nothing when first already ends
// with whitespace or an opening bracket or quote, or second starts with punctuation.
func joinContinuation(first, second string) string {
	trimmed := strings.TrimLeftFunc(second, unicode.IsSpace)
	if trimmed == "" {
		return first
	}
	newline := strings.Contains(second[:len(second)-len(trimmed)], "\n")
	f := []rune(collapseSpaces(first))
	sr := []rune(collapseSpaces(trimmed))
	max := len(f)
	if len(sr) < max {
		max = len(sr)
	}
	for n := max; n >= chatContinueMinOverlap; n-- {
		if string(f[len(f)-n:]) != string(sr[:n]) {
			continue
		}
		rest := chatContinueSkipCollapsed(trimmed, n)
		trimmed = strings.TrimLeftFunc(rest, unicode.IsSpace)
		newline = newline || strings.Contains(rest[:len(rest)-len(trimmed)], "\n")
		break
	}
	if trimmed == "" {
		return first
	}
	fl, _ := utf8.DecodeLastRuneInString(first)
	sf, _ := utf8.DecodeRuneInString(trimmed)
	switch {
	case first == "" || unicode.IsSpace(fl):
		return first + trimmed
	case newline:
		return first + "\n" + trimmed
	case unicode.IsPunct(sf) || unicode.Is(unicode.Ps, fl) || unicode.Is(unicode.Pi, fl) || fl == '"' || fl == '\'':
		return first + trimmed
	}
	return first + " " + trimmed
}

// chatContinueSkipCollapsed returns s after its first n runes as collapseSpaces would count them (a run
// of whitespace is one rune), keeping the original whitespace of what is left.
func chatContinueSkipCollapsed(s string, n int) string {
	count := 0
	inSpace := false
	for i, r := range s {
		if count >= n && (!inSpace || !unicode.IsSpace(r)) {
			return s[i:]
		}
		if unicode.IsSpace(r) {
			if !inSpace {
				count++
			}
			inSpace = true
			continue
		}
		inSpace = false
		count++
	}
	return ""
}

// chatContinueAppend adds the continue note to a user text, keeping a trailing reply-language reminder
// (the last paragraph, see chatprompt.ReplyLanguageReminder) the very last line.
func chatContinueAppend(user, note string) string {
	if i := strings.LastIndex(user, "\n\n"); i >= 0 && strings.HasPrefix(user[i+2:], chatprompt.ReplyLanguagePrefix) {
		return user[:i] + "\n\n" + note + user[i:]
	}
	return user + "\n\n" + note
}

// chatContinue asks the provider once more for the rest of an answer it cut off at the token limit.
// reserve takes the hourly budget unit the extra call needs (nil or false keeps the first answer). Any
// failure, refusal, empty answer or cancelled root returns first unchanged and is never a breaker
// failure: the first answer is still a usable, if short, one.
func chatContinue(ctx, root context.Context, call chatCall, provider string, req chatRequest, first chatAnswer, reserve func() bool) chatAnswer {
	if first.Outcome != chatTruncated || strings.TrimSpace(first.Text) == "" || root.Err() != nil {
		return first
	}
	// Not enough of the job's deadline left: keep the first answer rather than let the call expire the
	// context and lose a ready reply. Checked before the reserve, so no budget unit is spent.
	if ok, _ := chatGuardCanRetry(ctx, root); !ok {
		return first
	}
	if reserve != nil && !reserve() {
		log.WithField("chat_id", call.ChatID).Debug("[Chat] no allowance left to continue a cut-off answer")
		return first
	}
	note := chatprompt.ContinueNote(first.Text)
	req.User = chatContinueAppend(req.User, note)
	if req.UserNoMedia != "" {
		req.UserNoMedia = chatContinueAppend(req.UserNoMedia, note)
	}
	callCtx, cancel := chatOptionalCallContext(ctx)
	defer cancel()
	second, err := chatConverse(callCtx, root, call, provider, req)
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
