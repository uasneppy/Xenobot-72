---
phase: 42-post-generation-output-guard-breaker-safe-retry-pipeline
plan: 02
subsystem: ai-output-guard
tags: [lexguard, chat_brief, chat_polls, chat_inspect, referendum, tie-breaker, vision, breaker-isolation, race-tested]

requires:
  - phase: 42-post-generation-output-guard-breaker-safe-retry-pipeline
    plan: 01
    provides: Shared generic post-generation guard chatGuardEnforce[T] in xenobot/modules/chat_guard.go
  - phase: 40-deterministic-lexical-guard-core
    provides: Deterministic 12-category lexical guard (lexguard.CheckAny, zero-PII Result)

provides:
  - Brief and /judge guard wiring (chatBriefExtractParts, chatBriefGuardParts) in xenobot/modules/chat_brief.go covering /unrollshort, /unrolllong, /judge (group/PM/staff), and ✍ PM brief
  - Referendum Question+Options atomic JSON-mode guard (chatReferendumTexts, chatReferendumGuardDraft) in xenobot/modules/chat_polls.go
  - Tie-breaker guard with distinct chatTieOutcome (chatTieDrop vs chatTieFallback) preserving TestPollTieBreaker outage fallback while suppressing referendum_tiebreaker_fallback on guard drops
  - Inspect JSON-mode guard (chatInspectGuardVerdict) in xenobot/modules/chat_inspect.go keeping req.Attachments intact, rejecting retried TextOnly == true, and aborting before chatInspectSendVerdict
  - Wave 2 -race tests (TestChatGuardBriefLane, TestChatGuardPollLanes, TestChatGuardInspectLane) in xenobot/modules/chat_guard_test.go

affects: [phase-42-wave-3, phase-43]

actuals:
  tokens: 7286
  tasks: 3
  commits: 3
  plan_head_before: c1981f1956305882caebdb578026336318bf1155
  plan_head_after: ec5a20b5c6ffe45ef10449a4654c421e2cc872f9

tech-stack:
  added: []
  patterns:
    - "Pre-HTML multi-part extraction (chatBriefExtractParts) checked via lexguard.CheckAny before html.EscapeString and chatBriefFrame"
    - "Multi-field atomic JSON draft check (Question + all Options via chatReferendumTexts) with full JSON retry"
    - "Distinct chatTieOutcome enum separating guard silent drops (chatTieDrop) from outage fallbacks (chatTieFallback) while retaining presencePollTieKey"
    - "Vision retry guard rejecting retryAns.TextOnly == true inside Parse before lexguard or verdict/reaction delivery"

key-files:
  created: []
  modified:
    - xenobot/modules/chat_brief.go
    - xenobot/modules/chat_polls.go
    - xenobot/modules/chat_inspect.go
    - xenobot/modules/chat_guard_test.go

key-decisions:
  - "Kept GUARD-01..03 unchecked in REQUIREMENTS.md until Wave 3 (42-03) wires the remaining followup, ritual, and translate lanes"
  - "Introduced chatTieOutcome (chatTieSend, chatTieFallback, chatTieDrop, chatTieShutdown) instead of overloading a boolean abort flag so guard drops suppress referendum_tiebreaker_fallback cleanly without breaking outage fallbacks"
  - "Accumulated retryAns.InputTokens and OutputTokens into answer on chatBriefFinish recovery so debug token telemetry stays accurate across guarded retries"

patterns-established:
  - "Interactive brief/poll/inspect guard drops exit before malfunction/refusal/fallback sends, presenceSetReaction, bot_react, and presencePollKey writes, and never call chatRecordFailure"

requirements-completed: []

coverage:
  - id: D1
    description: "chat_brief.go checks pre-HTML chatBriefParts via lexguard.CheckAny across /unrollshort, /unrolllong, /judge (group/PM/staff), and ✍ PM brief before html.EscapeString and chatBriefFrame"
    requirement: GUARD-01
    verification:
      - kind: integration
        ref: "xenobot/modules/chat_guard_test.go#TestChatGuardBriefLane"
        status: pass
    human_judgment: false
  - id: D2
    description: "chat_polls.go /referendum checks Question and all Options atomically in JSONMode before SendPollWithContext, and Tie-Breaker uses chatTieDrop to suppress referendum_tiebreaker_fallback while keeping presencePollTieKey"
    requirement: GUARD-02
    verification:
      - kind: integration
        ref: "xenobot/modules/chat_guard_test.go#TestChatGuardPollLanes"
        status: pass
    human_judgment: false
  - id: D3
    description: "chat_inspect.go enforces JSONMode guard preserving req.Attachments, rejecting retryAns.TextOnly == true, and aborting before chatInspectSendVerdict with zero reaction or bot_react leak"
    requirement: GUARD-03
    verification:
      - kind: integration
        ref: "xenobot/modules/chat_guard_test.go#TestChatGuardInspectLane"
        status: pass
    human_judgment: false

duration: 7min
completed: 2026-12-04
status: complete
---

# Phase 42 Plan 02: Brief, Poll & Inspect Output Guard Integration Summary

**Wired `chatGuardEnforce[T]` into `chat_brief.go`, `chat_polls.go` (`/referendum` + Tie-Breaker), and `chat_inspect.go` with zero breaker pollution, zero fallback/note/reaction leaks, and full `-race` test coverage.**

## Performance

- **Duration:** 7 min
- **Started:** 2026-12-04T15:15:14Z
- **Completed:** 2026-12-04T15:22:28Z
- **Tasks:** 3
- **Files modified:** 4

## Accomplishments
- **Brief & Judge lane (`xenobot/modules/chat_brief.go`):** Extracted `chatBriefExtractParts` and `chatBriefGuardParts` and threaded `root`/`request` into `chatBriefFinish` so `/unrollshort`, `/unrolllong`, `/judge` (group/PM/Staff), and `✍` PM brief all check pre-HTML parts via `lexguard.CheckAny` before `html.EscapeString` and `chatBriefFrame`, accumulating retry token counts on recovery and returning silently on drop without firing `brief_malfunction`, `brief_refused`, or `*_note_*` notices.
- **Referendum & Tie-Breaker lanes (`xenobot/modules/chat_polls.go`):** Added `chatReferendumTexts` and `chatReferendumGuardDraft` to check `sanitized.Question` + all `sanitized.Options` atomically in `JSONMode: true` before `chatReferendumSendPoll` (suppressing `SendPollWithContext`, `presencePollKey`, and `referendum_malfunction` on drop). Introduced `chatTieOutcome` (`chatTieSend`, `chatTieFallback`, `chatTieDrop`, `chatTieShutdown`) in `chatPollTieBreakerVerdict` / `chatHandlePollUpdate` so guard drops suppress `referendum_tiebreaker_fallback` while retaining `presencePollTieKey` and preserving `TestPollTieBreaker` outage fallback.
- **Inspect lane (`xenobot/modules/chat_inspect.go`):** Added `chatInspectVerdict` and `chatInspectGuardVerdict` in `JSONMode: true` preserving `req.Attachments`, rejecting `retryAns.TextOnly == true` inside `Parse`, and exiting before `chatInspectSendVerdict` on drop so neither text, `inspect_malfunction`, `presenceSetReaction`, nor `bot_react` Redis writes occur.
- **Wave 2 `-race` tests (`xenobot/modules/chat_guard_test.go`):** Added `TestChatGuardBriefLane`, `TestChatGuardPollLanes`, and `TestChatGuardInspectLane` with single-line `func TestXxx(t *testing.T)` signatures verified by `make test-shard-check` and `assertChatBreakersClean(t)`.

## Task Commits

Each task was committed atomically:

1. **Task 1: Wire output guard into chat_brief.go (unrollshort, unrolllong, judge, PM brief) with -race tests** - `e3e6c937` (feat)
2. **Task 2: Wire output guard into chat_polls.go (/referendum Question+Options and Tie-Breaker with fallback suppression)** - `5da4d912` (feat)
3. **Task 3: Wire JSON-mode output guard into chat_inspect.go (Attachments + TextOnly + no reaction leak) and verify Wave 2 gates** - `ec5a20b5` (feat)

## Files Created/Modified
- `xenobot/modules/chat_brief.go` - Pre-HTML multi-part lexical guard inside `chatBriefFinish` covering `/unrollshort`, `/unrolllong`, `/judge`, and `✍` PM brief.
- `xenobot/modules/chat_polls.go` - JSON-mode Question+Options guard for `/referendum` and `chatTieOutcome`-gated plain-text guard for Tie-Breaker rulings.
- `xenobot/modules/chat_inspect.go` - JSON-mode vision-preserving guard rejecting `TextOnly` retries and preventing reaction/`bot_react` leaks on drop.
- `xenobot/modules/chat_guard_test.go` - Wave 2 `-race` integration tests (`TestChatGuardBriefLane`, `TestChatGuardPollLanes`, `TestChatGuardInspectLane`).

## Decisions Made
- Kept `GUARD-01..03` unchecked in `REQUIREMENTS.md` until Wave 3 (`42-03`) completes the remaining 3 lanes (`chat_followup_worker.go`, `showsup_ritual.go`, `showsup_translate.go`).
- Replaced the boolean `aborted` return in `chatPollTieBreakerVerdict` with `chatTieOutcome` so `chatTieDrop` returns silently from `chatHandlePollUpdate` without falling into `referendum_tiebreaker_fallback`, while `chatTieFallback` continues to handle AI outages and refusals.

## Deviations from Plan

None - plan executed as written.

## Issues Encountered
- Sandboxed `go test` failed binding loopback ports for `miniredis` (`connect: operation not permitted`); retried `./xenobot/modules` test runs with `BypassSandbox: true` and `TZ=UTC`, where all `-race` tests passed cleanly.

## Verification Results

- `TZ=UTC go test -tags testtools -race -count=1 -run '^(TestChatGuard.*|TestInspectAudio|TestInspectChatCooldown|TestInspectGatesAndUsage|TestInspectMovingPictures|TestInspectVisionAndRetraction|TestShutdownEndsInspect|TestChatBriefShort|TestChatBriefLong|TestChatJudge|TestChatBriefLogsCarryIDsOnly|TestReferendumDoubleGateAndSafety|TestReferendumPollFlowAndTopicIsolation|TestPollTieBreaker|TestShutdownEndsChatBriefs|TestShutdownEndsChatToys)$' ./xenobot/modules`: PASS (`4.162s`)
- `make test-shard-check`: PASS (0 diff)
- `go vet -tags testtools ./...`: PASS
- `CGO_ENABLED=0 go build ./...`: PASS
- `gofmt -l xenobot/modules/chat_brief.go xenobot/modules/chat_polls.go xenobot/modules/chat_inspect.go xenobot/modules/chat_guard_test.go`: PASS (clean)
- `~/go/bin/golangci-lint run --default=none --enable=godox,gocyclo,dupl ./...`: PASS (`0 issues.`)

## Next Phase Readiness
- Wave 2 lanes (`chat_brief.go`, `chat_polls.go`, `chat_inspect.go`) are guarded and verified; ready for Wave 3 (`42-03-PLAN.md`: `chat_followup_worker.go`, `showsup_ritual.go`, `showsup_translate.go`).
- No blockers or deferred issues.

## Self-Check: PASSED

- Verified `xenobot/modules/chat_brief.go`, `xenobot/modules/chat_polls.go`, `xenobot/modules/chat_inspect.go`, `xenobot/modules/chat_guard_test.go`, and `42-02-SUMMARY.md` exist on disk.
- Verified commits `e3e6c937`, `5da4d912`, and `ec5a20b5` are ancestors of `HEAD`.

---
*Phase: 42-post-generation-output-guard-breaker-safe-retry-pipeline*
*Completed: 2026-12-04*
