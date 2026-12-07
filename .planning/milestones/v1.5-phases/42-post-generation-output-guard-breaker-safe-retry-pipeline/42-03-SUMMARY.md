---
phase: 42-post-generation-output-guard-breaker-safe-retry-pipeline
plan: 03
subsystem: ai-output-guard
tags: [lexguard, chat_followup_worker, showsup_ritual, showsup_translate, breaker-isolation, zero-pii, race-tested]

requires:
  - phase: 42-post-generation-output-guard-breaker-safe-retry-pipeline
    plan: 02
    provides: Interactive brief, poll, and inspect output guard integrations in xenobot/modules/
  - phase: 42-post-generation-output-guard-breaker-safe-retry-pipeline
    plan: 01
    provides: Shared generic post-generation guard chatGuardEnforce[T] in xenobot/modules/chat_guard.go

provides:
  - Follow-up worker output guard inside followupRun.ask() in xenobot/modules/chat_followup_worker.go returning followupDrop with gapBack=true on repeat violation and r.shutdown() on root cancellation
  - Daily ritual output guard inside chatRitualRun (preserving signature) and chatRitualGuardLine in xenobot/modules/showsup_ritual.go returning showsUpRitualKeep on guard drop and showsUpRitualGiveBack on shutdown
  - Translation output guard inside chatTranslateProcessTask / chatTranslateGuardText in xenobot/modules/showsup_translate.go bypassing TranslateSame before and on retry, checking pre-header translated prose, keeping 24h showsUpTranslateLatchKey on drop, and releasing latch on shutdown
  - Wave 3 -race suites (TestChatGuardFollowupLane, TestChatGuardRitualLane, TestChatGuardTranslateLane) in xenobot/modules/chat_guard_test.go and full Phase 42 verification across all 8 outbound AI lanes

affects: [phase-43]

actuals:
  tokens: 5884
  tasks: 3
  commits: 3
  plan_head_before: bca22e61fd5e63ca448a9f15f399f49fec27e03d
  plan_head_after: 7a83dd5da19bbcbe40f57c09d9d2820a72ae59c3

tech-stack:
  added: []
  patterns:
    - "Follow-up guard inside ask() before deliver() (followupTake) so guard drops trigger finish() -> followupComplete + gapBack deletion without infinite followupRetry loops"
    - "Ritual guard returning showsUpRitualKeep on post-retry drop to hold 36h showsUpRitualClaimKey against 1-min tick/budget spins while keeping showsUpRitualGiveBack on shutdown"
    - "Translate guard bypassing TranslateSame (both initial and chatGuardParseSilent on retry), guarding pre-header prose, and retaining 24h showsUpTranslateLatchKey on drop"

key-files:
  created: []
  modified:
    - xenobot/modules/chat_followup_worker.go
    - xenobot/modules/showsup_ritual.go
    - xenobot/modules/showsup_translate.go
    - xenobot/modules/chat_guard_test.go

key-decisions:
  - "Extracted chatRitualGuardLine and chatTranslateGuardText helpers to keep gocyclo low while preserving chatRitualRun's exact signature for showsup_ritual_test.go"
  - "Marked GUARD-01, GUARD-02, and GUARD-03 complete in REQUIREMENTS.md now that all 8 outbound AI delivery lanes are guarded and verified"

patterns-established:
  - "Background proactive & Shows-Up lanes remain breaker read-only (zero chatRecordFailure), add zero new StopChat drains, and preserve shutdown claim/latch release on root.Err()"

requirements-completed: [GUARD-01, GUARD-02, GUARD-03]

coverage:
  - id: D1
    description: "chat_followup_worker.go enforces chatGuardEnforce inside followupRun.ask() before r.deliver() with single frozen r.request(), returning followupDrop+gapBack on drop and r.shutdown() on root cancel"
    requirement: GUARD-02
    verification:
      - kind: integration
        ref: "xenobot/modules/chat_guard_test.go#TestChatGuardFollowupLane"
        status: pass
    human_judgment: false
  - id: D2
    description: "showsup_ritual.go preserves chatRitualRun signature, guards generated lines via chatGuardEnforce, returns showsUpRitualKeep on drop (no 1-min tick/budget spin), and returns showsUpRitualGiveBack on shutdown"
    requirement: GUARD-03
    verification:
      - kind: integration
        ref: "xenobot/modules/chat_guard_test.go#TestChatGuardRitualLane"
        status: pass
    human_judgment: false
  - id: D3
    description: "showsup_translate.go bypasses TranslateSame before guard and via chatGuardParseSilent on retry, checks pre-header translated prose, retains 24h latch on drop, and releases latch on shutdown"
    requirement: GUARD-01
    verification:
      - kind: integration
        ref: "xenobot/modules/chat_guard_test.go#TestChatGuardTranslateLane"
        status: pass
    human_judgment: false

duration: 18min
completed: 2026-12-04
status: complete
---

# Phase 42 Plan 03: Follow-Up, Ritual & Translate Output Guard Integration Summary

**Wired `chatGuardEnforce[T]` into `chat_followup_worker.go`, `showsup_ritual.go`, and `showsup_translate.go`, completing lexical output guard coverage across all 8 outbound AI lanes with clean claim/latch/row teardown, zero `chatBreakers` pollution, zero PII in logs, and all CI/lint/shard/race gates green.**

## Performance

- **Duration:** 18 min
- **Started:** 2026-12-04T15:23:51Z
- **Completed:** 2026-12-04T15:42:00Z
- **Tasks:** 3
- **Files modified:** 4

## Accomplishments
- **Follow-up Worker lane (`xenobot/modules/chat_followup_worker.go`):** Built `req := r.request()` once before `chatConverse` in `followupRun.ask()` and enforced `chatGuardEnforce` before `r.deliver()`. On drop (`chatGuardDropped` or non-root `chatGuardShutdown`), `ask()` returns `followupDrop` with `gapBack: true` so `r.finish()` releases `presenceFollowupGapKey` and deletes the row via `followupComplete` with zero infinite retry loops; on `r.root.Err() != nil` shutdown, `ask()` returns `r.shutdown()`.
- **Daily Ritual lane (`xenobot/modules/showsup_ritual.go`):** Preserved `chatRitualRun`'s exact signature and added `chatRitualGuardLine` using `chatGuardEnforce` on non-empty morning/night lines before `chatRitualSend`. On guard drop, it increments `showsUpRitualFailedCount` and returns `showsUpRitualKeep` (retaining `showsUpRitualClaimKey` to prevent 1-minute tick/budget spins while leaving `rit:last` unwritten); on `chatGuardShutdown`, it increments `showsUpRitualSkippedCount` and returns `showsUpRitualGiveBack` to preserve `TestShutdownEndsChatRitual`.
- **Translate lane (`xenobot/modules/showsup_translate.go`):** Kept initial `same` and blank early exits before the guard, extracted `chatTranslateGuardText` checking pre-header `translated` prose before `chatTranslateSend`, mapped retry `SAME` (`chatGuardParseSilent`) to `chatTranslateSameCount`, retained the 24h `showsUpTranslateLatchKey` on `chatGuardDropped` to block repeated `🤓` reaction spin on toxic messages, and released the latch via `chatTranslateReleaseLatch` on `chatGuardShutdown`.
- **Wave 3 `-race` tests & Phase 42 gates (`xenobot/modules/chat_guard_test.go`):** Added `TestChatGuardFollowupLane`, `TestChatGuardRitualLane`, and `TestChatGuardTranslateLane` with single-line `func TestXxx(t *testing.T)` signatures verified by `make test-shard-check`, `assertChatBreakersClean(t)`, and `mreqLogCapture` zero-PII checks.

## Task Commits

Each task was committed atomically:

1. **Task 1: Wire output guard into chat_followup_worker.go (clean drop + gapBack, zero retry loop) with -race tests** - `c2fa9e9a` (feat)
2. **Task 2: Wire output guard into showsup_ritual.go (preserve signature, Keep on drop, GiveBack on shutdown) with -race tests** - `54481395` (feat)
3. **Task 3: Wire output guard into showsup_translate.go (TranslateSame bypass + 24h latch hygiene) and run full Phase 42 verification** - `7a83dd5d` (feat)

## Files Created/Modified
- `xenobot/modules/chat_followup_worker.go` - `followupRun.ask()` guard integration with `followupDrop`/`gapBack` cleanup and `r.shutdown()` handling.
- `xenobot/modules/showsup_ritual.go` - `chatRitualRun` / `chatRitualGuardLine` guard integration returning `showsUpRitualKeep` on drop and `showsUpRitualGiveBack` on shutdown.
- `xenobot/modules/showsup_translate.go` - `chatTranslateProcessTask` / `chatTranslateGuardText` guard integration bypassing `TranslateSame`, preserving 24h latch on drop, and releasing on shutdown.
- `xenobot/modules/chat_guard_test.go` - Wave 3 `-race` suites (`TestChatGuardFollowupLane`, `TestChatGuardRitualLane`, `TestChatGuardTranslateLane`).

## Decisions Made
- Extracted `chatRitualGuardLine` and `chatTranslateGuardText` helpers to keep cyclomatic complexity low while preserving `chatRitualRun`'s exact signature (`showsup_ritual_test.go`).
- Marked `GUARD-01`, `GUARD-02`, and `GUARD-03` complete in `REQUIREMENTS.md` now that all 8 outbound AI lanes across Waves 1–3 are guarded and verified.

## Deviations from Plan

None - plan executed as written.

## Issues Encountered
- Initial sandboxed `./xenobot/modules` runs require `BypassSandbox: true` to bind loopback ports for `miniredis`; all `-race` tests ran with `BypassSandbox: true` and `TZ=UTC` and passed cleanly.

## Verification Results

- `TZ=UTC go test -tags testtools -race -count=1 ./xenobot/utils/lexguard/... ./xenobot/utils/chatprompt/...`: PASS (`14.690s` / `1.278s`, including `TestShippedProseZeroFalsePositives`)
- `TZ=UTC go test -tags testtools -race -count=1 -run '^(TestChatGuard.*|TestChatLanguageRetry|TestChimeGuards|TestChimeProcess|TestChatBriefShort|TestChatJudge|TestReferendumPollFlowAndTopicIsolation|TestPollTieBreaker|TestInspectGatesAndUsage|TestInspectVisionAndRetraction|TestFollowupWorkerSends|TestFollowupWorkerDrops|TestFollowupWorkerHygieneDrops|TestShowsUpRitual|TestShowsUpTranslate|TestShutdownEndsChat|TestShutdownEndsChatChime|TestShutdownEndsChatBriefs|TestShutdownEndsChatToys|TestShutdownEndsInspect|TestShutdownEndsFollowups|TestShutdownEndsChatRitual|TestShutdownEndsChatTranslate|TestShowsUpStats|TestPromptHygieneZeroFalsePositives|TestCommandRepliesStayInsideTheHandler)$' ./xenobot/modules`: PASS (`5.160s`)
- `make test-shard-check`: PASS (0 diff)
- `go vet -tags testtools ./...`: PASS
- `CGO_ENABLED=0 go build ./...`: PASS
- `gofmt -l` on all 10 Phase 42 files: PASS (clean)
- `~/go/bin/golangci-lint run --default=none --enable=godox,gocyclo,dupl ./...`: PASS (`0 issues.`)

## Next Phase Readiness
- Phase 42 (`42-01`, `42-02`, `42-03`) is complete across all 8 outbound AI lanes (`GUARD-01`, `GUARD-02`, `GUARD-03` satisfied).
- Ready for Phase 43 (`AUTH-01..05`: Two-Level LLM Authority, Injection Defense & Private Settings UI).

## Self-Check: PASSED

- Verified `xenobot/modules/chat_followup_worker.go`, `xenobot/modules/showsup_ritual.go`, `xenobot/modules/showsup_translate.go`, `xenobot/modules/chat_guard_test.go`, and `42-03-SUMMARY.md` exist on disk.
- Verified commits `c2fa9e9a`, `54481395`, and `7a83dd5d` are ancestors of `HEAD`.

---
*Phase: 42-post-generation-output-guard-breaker-safe-retry-pipeline*
*Completed: 2026-12-04*
