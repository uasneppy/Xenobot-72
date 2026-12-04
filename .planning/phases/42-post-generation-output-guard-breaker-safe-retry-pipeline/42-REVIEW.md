---
phase: 42-post-generation-output-guard-breaker-safe-retry-pipeline
reviewed: 2026-12-04T19:00:28Z
depth: deep
files_reviewed: 10
files_reviewed_list:
  - xenobot/modules/chat_guard.go
  - xenobot/modules/chat_guard_test.go
  - xenobot/modules/chat_run.go
  - xenobot/modules/chat_chime.go
  - xenobot/modules/chat_brief.go
  - xenobot/modules/chat_polls.go
  - xenobot/modules/chat_inspect.go
  - xenobot/modules/chat_followup_worker.go
  - xenobot/modules/showsup_ritual.go
  - xenobot/modules/showsup_translate.go
findings:
  critical: 0
  warning: 1
  info: 2
  total: 3
  necessity: 0
status: issues_found
---

# Phase 42: Code Review Report

**Reviewed:** 2026-12-04T19:00:28Z
**Depth:** deep
**Files Reviewed:** 10
**Status:** issues_found

## Summary

Deep adversarial review of git diff `452b06b5..HEAD` across all 10 Phase 42 Go files (`xenobot/modules/chat_guard.go`, `xenobot/modules/chat_guard_test.go`, and the 8 modified lane files).

**Architecture & Security Assessment:**
- **Complete outbound lane coverage (no bypass paths):** Every AI-generated text/poll path through `chatConverse` (`conversation`, `chime`, `brief` covering `/unrollshort` + `/unrolllong` + `/judge` + `✍` PM brief, `/referendum` Question + all Options, `tiebreak`, `/inspect` verdict + `presenceSetReaction`, `followup`, `ritual`, and `translate`) is enforced through `chatGuardEnforce[T]` before any `SendMessageWithContext`, `SendPollWithContext`, or `presenceSetReaction` call. (`chat_react`, `chat_memory`, and `chat_lore` were cross-checked: `chat_react` outputs only a palette-validated single emoji, and `chat_memory`/`chat_lore` enforce `lexguard.Check` on write and read without Telegram delivery.)
- **Prompt caching & prefix immutability:** `chatWithGuardRetry` (`chat_guard.go:74-81`) appends only to `req.User` and non-empty `req.UserNoMedia`, preserving `req.Static`, `req.Dynamic`, `req.MaxTokens`, and `req.Attachments` byte-identical across retries, while keeping plain `<reply>` directives (`chatprompt.ReplyNote`) separate from JSON-mode directives.
- **Breaker isolation & state hygiene:** `chatGuardEnforce` never calls `chatRecordFailure` or touches `chatBreakers`, guards retry attempts with `chatGuardMinRetryRemaining` (`12s`) and `root.Err()` shutdown checks, and preserves clean cooldown/claim/row/latch teardown on silent drops (`chatChimeRelease`, `presencePollTieKey`, `followupDrop` + `gapBack`, `showsUpRitualKeep` vs `showsUpRitualGiveBack`, and `showsUpTranslateLatchKey`).
- **ASVS L1 zero-PII telemetry:** `chatGuardLogEvent` logs only `lane`, `chat_id`, `category`, `tier`, and `outcome`, and `chatGuardStatsSection` reports only replica-wide integer counters.
- **Verification & lint notes:** `CGO_ENABLED=0 go build ./...`, `go vet -tags testtools ./...`, `gofmt -l`, `make test-shard-check`, `make check-translations`, `~/go/bin/golangci-lint run --default=none --enable=godox,gocyclo,dupl --new-from-rev=452b06b5 ./...` (`0 issues`), `go test -tags testtools -race -count=1 ./xenobot/utils/lexguard/... ./xenobot/utils/chatprompt/...`, and `TZ=UTC go test -tags testtools -race -count=1 -run '^TestChatGuard' ./xenobot/modules` all passed. In the wider `./xenobot/modules` run covering related suites, every Phase 42 / Chat / Chime / Inspect / Referendum / Poll / Followup / ShowsUp / Shutdown test passed except unrelated pre-existing `TestChatClockReadsTheGroup` (`chat_clock_test.go:67`, macOS case-insensitive `time.LoadLocation("europe/warsaw")`). Locally installed `~/go/bin/golangci-lint` (`v2.11.4`) failed on `typecheck` against Go 1.27 stdlib `internal/goarch` (export data version 4 > max 2), so full `staticcheck`/`errcheck`/`govet`/`unused` CI checks (`golangci-lint v2.13.1` on Go `1.26.0`) were audited manually + via `go vet` and AST scans with zero defects found.

**Findings Summary:** 0 Critical, 1 Warning (`WR-01`), 2 Info (`IN-01`, `IN-02`), 0 Necessity.

## Narrative Findings (AI reviewer)

### Warnings

#### WR-01: Shutdown during `chatLanguageGuard` retry falls back to cancelled `chatSendReply`

**File:** `xenobot/modules/chat_run.go:448-478`
**Classification:** WARNING
**Issue:** Inside `chatRunPrepareReply`, when the initial reply triggers `chatLanguageGuard` (`chat_run.go:441`) and `StopChat()` cancels `root` while the language-retry `chatConverse` call (`chat_run.go:448`) is in flight, `retryErr` (`context.Canceled`) is silently ignored by `if retryErr == nil && retry.Outcome != chatRefused` (`chat_run.go:449`). If the initial wrong-script `text` does not trip `lexguard`, `chatGuardEnforce` (`chat_guard.go:142-145`) takes its fast path and returns `chatGuardOK` without checking `root.Err()`. `chatRunPrepareReply` then returns `(text, chatRunSend)`, causing `chatProcessJob` (`chat_run.go:403-412`) to attempt `chatSendReply` on the cancelled `ctx`, increment `chatFailedCount`, and log a `Warn` (`"[Chat] the reply could not be sent: cancelled"`) instead of shedding cleanly via `chatRunShed` (`chatShedCount`).
**Fix:** Check for shutdown cancellation immediately after the language retry call inside `chatRunPrepareReply`:
```go
retry, retryErr := chatConverse(ctx, root, chatCall{Lane: "conversation", ChatID: job.chatID}, job.provider, langReq)
if retryErr != nil && (root.Err() != nil || errors.Is(retryErr, context.Canceled)) {
	return "", chatRunShed
}
if retryErr == nil && retry.Outcome != chatRefused {
```

### Info

#### IN-01: Follow-up `ask()` requires `r.root.Err() != nil` on `chatGuardShutdown`, diverging from `chatGuardIsShutdown`

**File:** `xenobot/modules/chat_followup_worker.go:529-534` (cross-ref `xenobot/modules/chat_guard.go:94-102`)
**Classification:** INFO
**Issue:** `chatGuardIsShutdown` (`chat_guard.go:94-102`) classifies `errors.Is(ctx.Err(), context.Canceled)` and `errors.Is(err, context.Canceled)` as `chatGuardShutdown` even if `root.Err() == nil` (logging `outcome="shutdown"` and skipping `chatGuardDroppedCount.Add(1)`). However, `followupRun.ask` (`chat_followup_worker.go:529-534`) gates `r.shutdown()` on `guardStatus == chatGuardShutdown && r.root.Err() != nil`, falling through to `followupDrop` (`"lexical guard"`) whenever `r.root.Err() == nil`. In production `r.ctx` is derived solely from `r.root`, so this only surfaces if a provider adapter or test returns an unwrapped/wrapped `context.Canceled` independently of `r.root`, in which case the follow-up row would be dropped without incrementing `chatGuardDroppedCount` while `chat_guard` logged `"shutdown"`.
**Fix:** Either keep `r.root.Err() != nil` as the single shutdown truth inside `chatGuardIsShutdown` when `root != nil` (or log/count consistently if `r.root.Err() == nil && errors.Is(err, context.Canceled)` drops the row).

#### IN-02: Unreachable `chatGuardSilent` switch case in `chatRunPrepareReply`

**File:** `xenobot/modules/chat_run.go:468-475`
**Classification:** INFO
**Issue:** `chatRunPrepareReply` uses `chatGuardParsePlain` (`chat_run.go:468`), which only ever returns `chatGuardParsed` or `chatGuardParseFailed` (`chat_guard.go:84-92`), so `chatGuardEnforce` (`chat_guard.go:169-172`) can never return `chatGuardSilent` here. Unlike the other non-silent lanes (`chat_brief.go:596-602`, `chat_polls.go:404-410`, `chat_polls.go:769-774`, `chat_inspect.go:312-318`, `showsup_ritual.go:457-464`), `chat_run.go:473` includes `chatGuardSilent` (`case chatGuardDropped, chatGuardSilent:`), making that branch unreachable dead code. (Per `necessity-review.md`, unreachable code is Code Quality rather than `necessity`.)
**Fix:** Simplify `chat_run.go:473` to match the other plain-text lanes:
```go
	switch status {
	case chatGuardShutdown:
		return "", chatRunShed
	case chatGuardDropped:
		return "", chatRunDropped
	}
```

---

_Reviewed: 2026-12-04T19:00:28Z_
_Reviewer: the agent (gsd-code-reviewer)_
_Depth: deep_
