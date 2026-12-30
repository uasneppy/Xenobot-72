package modules

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// chatGuardMinRetryRemaining is the minimum remaining job deadline required to launch a silent
// lexical-guard retry instead of silently dropping the violating draft. Package variable so
// tight-deadline tests can verify the cutoff cleanly.
var chatGuardMinRetryRemaining = 12 * time.Second

// The in-memory output-guard counters, per replica, for the developer /stats: numbers only.
var (
	chatGuardRetriedCount   atomic.Int64
	chatGuardRecoveredCount atomic.Int64
	chatGuardTrimmedCount   atomic.Int64
	chatGuardDroppedCount   atomic.Int64
)

// chatGuardStatsSection renders the output guard line for chatStatsSection (numbers only).
func chatGuardStatsSection() string {
	return fmt.Sprintf(
		"\n    <b>Output guard:</b> retried %d, recovered %d, trimmed %d, dropped %d",
		chatGuardRetriedCount.Load(), chatGuardRecoveredCount.Load(), chatGuardTrimmedCount.Load(), chatGuardDroppedCount.Load(),
	)
}

type chatGuardStatus int

const (
	chatGuardOK chatGuardStatus = iota
	chatGuardDropped
	chatGuardShutdown
	chatGuardSilent
)

type chatGuardParseOutcome int

const (
	chatGuardParsed chatGuardParseOutcome = iota
	chatGuardParseSilent
	chatGuardParseFailed
)

// chatGuardSpec configures a single post-generation lexical guard pass over parsed output.
type chatGuardSpec[T any] struct {
	Lane     string
	ChatID   int64
	Provider string
	Req      chatRequest
	Initial  T
	Texts    []string
	JSONMode bool
	Parse    func(chatAnswer) (T, []string, chatGuardParseOutcome)
	// Salvage, when set, makes something clean of texts the guard still blocks after the retry: first of
	// the retry's texts, then of the first draft's. Only the conversation reply sets it; every other lane drops.
	Salvage func(texts []string) (T, bool)
}

func chatGuardRetryNote(jsonMode bool) string {
	if jsonMode {
		return "Your previous draft contained unacceptable language. Rewrite the same JSON object cleanly with zero slurs, profanity, vulgarity, or insults, preserving the exact same language, meaning, and valid JSON schema, with no extra text and no lecturing."
	}
	return "Your previous draft contained unacceptable language. Rewrite the reply completely with zero slurs, profanity, vulgarity, or insults, preserving the exact same language and meaning without lecturing. " + chatprompt.ReplyNote
}

// chatWithGuardRetry returns a copy of req with the lexical retry reminder appended only to User
// and (when non-empty) UserNoMedia, keeping Static, Dynamic, and Attachments byte-identical.
func chatWithGuardRetry(req chatRequest, jsonMode bool) chatRequest {
	note := "\n\n" + chatGuardRetryNote(jsonMode)
	req.User += note
	if req.UserNoMedia != "" {
		req.UserNoMedia += note
	}
	return req
}

// chatGuardParsePlain builds a Parse callback for single-string plain-text lanes.
func chatGuardParsePlain(extract func(chatAnswer) string) func(chatAnswer) (string, []string, chatGuardParseOutcome) {
	return func(ans chatAnswer) (string, []string, chatGuardParseOutcome) {
		text := extract(ans)
		if text == "" {
			return "", nil, chatGuardParseFailed
		}
		return text, []string{text}, chatGuardParsed
	}
}

// chatSentenceEnd matches the end of a sentence (its marks, any closing quotes, the space after them) or a
// line break.
var chatSentenceEnd = regexp.MustCompile("[.!?…。！？।]+[\"'»”’)\\]]*(?:\\s+|$)|\\n+")

// chatSentences splits text into its sentences, each with the space that follows it. The full stop of a list
// number ("1.") or of a one-letter abbreviation ("м.") ends no sentence.
func chatSentences(text string) []string {
	var out []string
	from := 0
	for _, at := range chatSentenceEnd.FindAllStringIndex(text, -1) {
		if text[at[0]] == '.' && chatShortToken(text[from:at[0]]) {
			continue
		}
		out = append(out, text[from:at[1]])
		from = at[1]
	}
	if from < len(text) {
		out = append(out, text[from:])
	}
	return out
}

// chatShortToken reports whether text ends with a list number or a single letter.
func chatShortToken(text string) bool {
	words := strings.Fields(text)
	if len(words) == 0 {
		return false
	}
	last := words[len(words)-1]
	return utf8.RuneCountInString(last) == 1 || strings.Trim(last, "0123456789") == ""
}

// chatCleanSentences returns text without the sentences the word guard blocks, or nothing when no sentence
// with a letter is left or the rest is still blocked as a whole.
func chatCleanSentences(text string) string {
	var kept strings.Builder
	for _, sentence := range chatSentences(text) {
		if !lexguard.Check(sentence).Blocked {
			kept.WriteString(sentence)
		}
	}
	clean := strings.TrimSpace(kept.String())
	if !strings.ContainsFunc(clean, unicode.IsLetter) || lexguard.Check(clean).Blocked {
		return ""
	}
	return clean
}

// chatGuardSalvageReply is the conversation reply's Salvage: the clean sentences of its one text.
func chatGuardSalvageReply(texts []string) (string, bool) {
	if len(texts) == 0 {
		return "", false
	}
	clean := chatCleanSentences(texts[0])
	return clean, clean != ""
}

func chatGuardIsShutdown(ctx, root context.Context, err error) bool {
	if root != nil && root.Err() != nil {
		return true
	}
	if ctx != nil && errors.Is(ctx.Err(), context.Canceled) {
		return true
	}
	return errors.Is(err, context.Canceled)
}

// chatSendReserve is the part of the job's deadline an optional provider call (the continuation, the
// language retry, the style retry) must leave free, so the ready reply still has a live context to be
// sent with. Package variable so tests can shrink it.
var chatSendReserve = 5 * time.Second

// chatOptionalCallContext derives the context of an optional provider call: it ends chatSendReserve
// before the job's deadline, so a slow call is cut short while the send still has time. A context with
// no deadline is only made cancellable.
func chatOptionalCallContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok {
		return context.WithDeadline(ctx, deadline.Add(-chatSendReserve))
	}
	return context.WithCancel(ctx)
}

func chatGuardCanRetry(ctx, root context.Context) (retryOK bool, shutdown bool) {
	if chatGuardIsShutdown(ctx, root, nil) {
		return false, true
	}
	if ctx != nil && ctx.Err() != nil {
		return false, false
	}
	if ctx != nil {
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < chatGuardMinRetryRemaining {
			return false, false
		}
	}
	return true, false
}

func chatGuardLogEvent(lane string, chatID int64, res lexguard.Result, outcome string) {
	log.WithFields(log.Fields{
		"lane":     lane,
		"chat_id":  chatID,
		"category": res.Category.String(),
		"tier":     res.Tier.String(),
		"outcome":  outcome,
	}).Debug("[Chat] lexical output guard")
}

// chatGuardDrop gives up on a clean answer: a lane with a Salvage keeps what is clean of the retry (when
// there was one) or of the first draft, every other lane gets nothing.
func chatGuardDrop[T any](spec chatGuardSpec[T], res lexguard.Result, retryTexts []string) (T, chatAnswer, chatGuardStatus) {
	var zero T
	if spec.Salvage != nil {
		for _, texts := range [][]string{retryTexts, spec.Texts} {
			if val, ok := spec.Salvage(texts); ok {
				chatGuardTrimmedCount.Add(1)
				chatGuardLogEvent(spec.Lane, spec.ChatID, res, "trimmed")
				return val, chatAnswer{}, chatGuardOK
			}
		}
	}
	chatGuardDroppedCount.Add(1)
	chatGuardLogEvent(spec.Lane, spec.ChatID, res, "drop")
	return zero, chatAnswer{}, chatGuardDropped
}

// chatGuardEnforce checks spec.Texts against lexguard before Telegram delivery. On a first
// violation it runs at most one silent user-turn retry (without ever calling chatRecordFailure or
// touching chatBreakers) when root is active and enough ctx deadline remains; otherwise it drops
// (see chatGuardDrop) or reports shutdown.
func chatGuardEnforce[T any](ctx, root context.Context, spec chatGuardSpec[T]) (T, chatAnswer, chatGuardStatus) {
	var zero T
	res := lexguard.CheckAny(spec.Texts...)
	if !res.Blocked {
		return spec.Initial, chatAnswer{}, chatGuardOK
	}
	retryOK, shutdown := chatGuardCanRetry(ctx, root)
	if shutdown {
		chatGuardLogEvent(spec.Lane, spec.ChatID, res, "shutdown")
		return zero, chatAnswer{}, chatGuardShutdown
	}
	if !retryOK {
		return chatGuardDrop(spec, res, nil)
	}

	chatGuardRetriedCount.Add(1)
	chatGuardLogEvent(spec.Lane, spec.ChatID, res, "retry")
	callCtx, cancel := chatOptionalCallContext(ctx)
	retryAns, err := chatConverse(callCtx, root, chatCall{Lane: spec.Lane, ChatID: spec.ChatID}, spec.Provider, chatWithGuardRetry(spec.Req, spec.JSONMode))
	cancel()
	if err != nil {
		if chatGuardIsShutdown(ctx, root, err) {
			chatGuardLogEvent(spec.Lane, spec.ChatID, res, "shutdown")
			return zero, chatAnswer{}, chatGuardShutdown
		}
		return chatGuardDrop(spec, res, nil)
	}
	if retryAns.Outcome == chatRefused || spec.Parse == nil {
		return chatGuardDrop(spec, res, nil)
	}
	val, retryTexts, parseOutcome := spec.Parse(retryAns)
	switch parseOutcome {
	case chatGuardParseSilent:
		chatGuardLogEvent(spec.Lane, spec.ChatID, res, "silent")
		return val, retryAns, chatGuardSilent
	case chatGuardParseFailed:
		return chatGuardDrop(spec, res, nil)
	}
	if res2 := lexguard.CheckAny(retryTexts...); res2.Blocked {
		return chatGuardDrop(spec, res2, retryTexts)
	}
	chatGuardRecoveredCount.Add(1)
	chatGuardLogEvent(spec.Lane, spec.ChatID, res, "recovered")
	return val, retryAns, chatGuardOK
}
