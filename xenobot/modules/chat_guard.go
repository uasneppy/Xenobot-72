package modules

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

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
	chatGuardDroppedCount   atomic.Int64
)

// chatGuardStatsSection renders the output guard line for chatStatsSection (numbers only).
func chatGuardStatsSection() string {
	return fmt.Sprintf(
		"\n    <b>Output guard:</b> retried %d, recovered %d, dropped %d",
		chatGuardRetriedCount.Load(), chatGuardRecoveredCount.Load(), chatGuardDroppedCount.Load(),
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

func chatGuardDrop[T any](spec chatGuardSpec[T], res lexguard.Result) (T, chatAnswer, chatGuardStatus) {
	var zero T
	chatGuardDroppedCount.Add(1)
	chatGuardLogEvent(spec.Lane, spec.ChatID, res, "drop")
	return zero, chatAnswer{}, chatGuardDropped
}

// chatGuardEnforce checks spec.Texts against lexguard before Telegram delivery. On a first
// violation it runs at most one silent user-turn retry (without ever calling chatRecordFailure or
// touching chatBreakers) when root is active and enough ctx deadline remains; otherwise it drops
// silently or reports shutdown.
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
		return chatGuardDrop(spec, res)
	}

	chatGuardRetriedCount.Add(1)
	chatGuardLogEvent(spec.Lane, spec.ChatID, res, "retry")
	retryAns, err := chatConverse(ctx, root, chatCall{Lane: spec.Lane, ChatID: spec.ChatID}, spec.Provider, chatWithGuardRetry(spec.Req, spec.JSONMode))
	if err != nil {
		if chatGuardIsShutdown(ctx, root, err) {
			chatGuardLogEvent(spec.Lane, spec.ChatID, res, "shutdown")
			return zero, chatAnswer{}, chatGuardShutdown
		}
		return chatGuardDrop(spec, res)
	}
	if retryAns.Outcome == chatRefused || spec.Parse == nil {
		return chatGuardDrop(spec, res)
	}
	val, retryTexts, parseOutcome := spec.Parse(retryAns)
	switch parseOutcome {
	case chatGuardParseSilent:
		chatGuardLogEvent(spec.Lane, spec.ChatID, res, "silent")
		return val, retryAns, chatGuardSilent
	case chatGuardParseFailed:
		return chatGuardDrop(spec, res)
	}
	if res2 := lexguard.CheckAny(retryTexts...); res2.Blocked {
		return chatGuardDrop(spec, res2)
	}
	chatGuardRecoveredCount.Add(1)
	chatGuardLogEvent(spec.Lane, spec.ChatID, res, "recovered")
	return val, retryAns, chatGuardOK
}
