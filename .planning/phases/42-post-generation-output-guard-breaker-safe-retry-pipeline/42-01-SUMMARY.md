---
phase: 42-post-generation-output-guard-breaker-safe-retry-pipeline
plan: 01
subsystem: ai-output-guard
tags: [lexguard, chat_guard, chat_run, chat_chime, prompt-caching, breaker-isolation, zero-pii, race-tested]

requires:
  - phase: 40-deterministic-lexical-guard-core
    provides: Deterministic 12-category lexical guard (lexguard.Check, lexguard.CheckAny, zero-PII Result)
  - phase: 41-system-prompts-anti-hallucination-context-hygiene
    provides: Compact lexical rules and prompt-cache-preserving chatRequest layout

provides:
  - Shared generic post-generation output guard chatGuardEnforce[T] in xenobot/modules/chat_guard.go
  - Immutable-prefix retry builder chatWithGuardRetry (mutates only User and non-empty UserNoMedia; distinct plain <reply> vs JSON directives)
  - Remaining-deadline (chatGuardMinRetryRemaining = 12s) and StopChat root.Err() shutdown gating
  - Zero-PII atomic counters (chatGuardRetriedCount, chatGuardRecoveredCount, chatGuardDroppedCount) and chatGuardStatsSection() in chatStatsSection()
  - Conversation lane guard integration in xenobot/modules/chat_run.go coordinated with chatLanguageGuard via activeReq
  - Chime lane JSON-mode guard integration in xenobot/modules/chat_chime.go obeying TestChimeGuards AST bans
  - Wave 1 -race, AST safety, and zero-PII log audit suite in xenobot/modules/chat_guard_test.go

affects: [phase-42-wave-2, phase-42-wave-3, phase-43]

actuals:
  tokens: 9658
  tasks: 3
  commits: 3
  plan_head_before: 452b06b512a82120535e3f7f84bfbd4f4d7d4e03
  plan_head_after: 4e0d1dde2891838a93a911a02d398bbf45d52d31

tech-stack:
  added: []
  patterns:
    - "Generic post-parse guard chatGuardEnforce[T] separating initial parsing/filtering from single silent retry and silent drop"
    - "activeReq handoff from chatLanguageGuard to chatGuardEnforce preserving language cues across retries without launching a second language retry"
    - "JSONMode retry directive preserving JSON schema without injecting <reply> ReplyNote"

key-files:
  created:
    - xenobot/modules/chat_guard.go
    - xenobot/modules/chat_guard_test.go
  modified:
    - xenobot/modules/chat_run.go
    - xenobot/modules/chat_chime.go

key-decisions:
  - "Exposed chatGuardMinRetryRemaining as a package var (12s) and extracted chatRunPrepareReply / chatChimeGuardSay to keep gocyclo low and enable deterministic tight-deadline testing"
  - "Checked chat_chime parsed.Say after chatFilterReplyMax and before chimeThreadNewestIs, chimeCapReached, and chatSendTyping, keeping posted=false so defer chatChimeRelease frees cooldowns cleanly"
  - "Left GUARD-01..03 unchecked in REQUIREMENTS.md until Waves 2 and 3 wire the remaining 6 outbound AI lanes"

patterns-established:
  - "All lexical guard drops return before malfunction/refusal/fallback sends, exchange recording, and memory hooks, and never call chatRecordFailure"
  - "Test files in xenobot/modules use //go:build testtools and single-line func TestXxx(t *testing.T) signatures for make test-shard-check"

requirements-completed: []

coverage:
  - id: D1
    description: "Shared generic post-generation guard chatGuardEnforce[T] with immutable Static/Dynamic prefix retry, 12s deadline cutoff, root.Err() shutdown gate, zero-PII telemetry, and zero goroutines/breaker calls"
    requirement: GUARD-02
    verification:
      - kind: unit
        ref: "xenobot/modules/chat_guard_test.go#TestChatGuardCoreAndRetry"
        status: pass
      - kind: unit
        ref: "xenobot/modules/chat_guard_test.go#TestChatGuardASTSafety"
        status: pass
    human_judgment: false
  - id: D2
    description: "Conversation lane (chat_run.go) enforces chatGuardEnforce after chatLanguageGuard via activeReq, appends chatGuardStatsSection() to chatStatsSection(), and drops silently before chat_reply_malfunction, chatRecordExchange, and chatMemoryOfferHook"
    requirement: GUARD-01
    verification:
      - kind: integration
        ref: "xenobot/modules/chat_guard_test.go#TestChatGuardConversationLane"
        status: pass
      - kind: integration
        ref: "xenobot/modules/chat_guard_test.go#TestChatGuardBudgetAndShutdown"
        status: pass
    human_judgment: false
  - id: D3
    description: "Chime lane (chat_chime.go) enforces chatGuardEnforce in JSON mode inside chatChimeDecide before typing and stale checks, releases cooldowns on drop/silent, and passes TestChimeGuards AST checks"
    requirement: GUARD-01
    verification:
      - kind: integration
        ref: "xenobot/modules/chat_guard_test.go#TestChatGuardChimeLane"
        status: pass
      - kind: unit
        ref: "xenobot/modules/chat_chime_guard_test.go#TestChimeGuards"
        status: pass
    human_judgment: false
  - id: D4
    description: "Zero-PII debug logging and chatBreakers isolation verified across obfuscated drafts, guard retry HTTP 500s, and drops"
    requirement: GUARD-03
    verification:
      - kind: integration
        ref: "xenobot/modules/chat_guard_test.go#TestChatGuardZeroPIIAndNoBreakerPollution"
        status: pass
    human_judgment: false

duration: 10min
completed: 2026-12-04
status: complete
---

# Phase 42 Plan 01: Shared Output Guard Core, Conversation & Chime Lanes Summary

**Built the generic post-generation lexical output guard (`chatGuardEnforce[T]`) in `xenobot/modules/chat_guard.go` and wired the conversation (`chat_run.go`) and JSON-mode chime (`chat_chime.go`) lanes with `-race`, AST safety, and zero-PII log verification.**

## Performance

- **Duration:** 10 min
- **Started:** 2026-12-04T15:03:33Z
- **Completed:** 2026-12-04T15:13:27Z
- **Tasks:** 3
- **Files modified:** 4 (2 created, 2 modified)

## Accomplishments
- Implemented `xenobot/modules/chat_guard.go` with `chatGuardEnforce[T]`, `chatWithGuardRetry`, `chatGuardParsePlain`, `chatGuardCanRetry` (`chatGuardMinRetryRemaining = 12s` + `root.Err()` shutdown gate), zero-PII counters (`chatGuardRetriedCount`, `chatGuardRecoveredCount`, `chatGuardDroppedCount`), `chatGuardStatsSection()`, and scalar-only debug logging (`lane`, `chat_id`, `category`, `tier`, `outcome`).
- Wired `chat_run.go` via `chatRunPrepareReply` after `chatLanguageGuard` (passing `activeReq` so lexical retries preserve language cues and `UserNoMedia`) and returning silently on `chatGuardDropped` before `chat_reply_malfunction`, `chatRecordExchange`, or `chatMemoryOfferHook`; appended `chatGuardStatsSection()` to `chatStatsSection()` leaving `showsup_stats.go` untouched.
- Wired `chat_chime.go` via `chatChimeGuardSay` inside `chatChimeDecide` in `JSONMode: true` before `chimeThreadNewestIs`, `chimeCapReached`, and `chatSendTyping`, keeping `posted = false` on drop/silent so `defer chatChimeRelease` frees cooldowns cleanly and obeying `TestChimeGuards` AST bans.
- Created `xenobot/modules/chat_guard_test.go` (`//go:build testtools`, single-line signatures for `make test-shard-check`) covering core retry/prefix-cache/deadline/shutdown behavior, conversation recovery/drop/language coordination, chime JSON recovery/drop/silent/question cooldown release, zero-PII log capture (`mreqLogCapture`), `UserNoMedia` Featherless vision fallback, `StopChat` cancellation, and `TestChatGuardASTSafety`.

## Task Commits

Each task was committed atomically:

1. **Task 1: Build shared chat_guard.go core and wire conversation tracer slice in chat_run.go** - `226c5d15` (feat)
2. **Task 2: Wire JSON-mode output guard into chat_chime.go and add chime tests** - `b1325099` (feat)
3. **Task 3: Harden Wave 1 edge cases (zero-PII logs, AST safety, UserNoMedia/deadline/shutdown) and run Wave 1 lint & build gates** - `4e0d1dde` (test)

## Files Created/Modified
- `xenobot/modules/chat_guard.go` - Shared generic lexical output guard core, retry prompt builders (plain `<reply>` vs JSON), deadline/shutdown checks, zero-PII counters/logs, and stats section.
- `xenobot/modules/chat_run.go` - `chatRunPrepareReply` conversation guard hook coordinated with `chatLanguageGuard` + `chatGuardStatsSection()` appended to `chatStatsSection()`.
- `xenobot/modules/chat_chime.go` - `chatChimeGuardSay` JSON-mode guard hook inside `chatChimeDecide` before stale/cap/typing checks.
- `xenobot/modules/chat_guard_test.go` - Wave 1 `-race`, AST safety, zero-PII log audit, `UserNoMedia` fallback, deadline, and shutdown tests.

## Decisions Made
- Exposed `chatGuardMinRetryRemaining` as a `12s` package variable and extracted `chatRunPrepareReply` and `chatChimeGuardSay` so cyclomatic complexity stays low and tight-deadline tests can verify the cutoff cleanly inside `chat_run`.
- Preserved `REQUIREMENTS.md` checkboxes for `GUARD-01..03` as pending until Waves 2 (`42-02`) and 3 (`42-03`) complete the remaining 6 outbound AI lanes.

## Deviations from Plan

None - plan executed as written.

## Issues Encountered
- Initial sandboxed `go test` run failed binding loopback ports for `miniredis` (`connect: operation not permitted`); re-ran `./xenobot/modules` tests outside the sandbox as instructed, and all tests passed with `-race`.
- `~/go/bin/golangci-lint` fails on `staticcheck` across the repo because the installed binary's typecheck export-data decoder rejects Go 1.27 stdlib `internal/goarch` (version 4 > max 2); `~/go/bin/golangci-lint run --default=none --enable=godox,gocyclo,dupl ./...`, `go vet -tags testtools ./...`, `gofmt -l`, `make test-shard-check`, and `CGO_ENABLED=0 go build ./...` all exited 0 with 0 issues.

## Verification Results

- `TZ=UTC go test -tags testtools -race -count=1 -run '^(TestChatGuard.*|TestChatLanguageRetry|TestChimeGuards|TestChimeGuardsGuardFails|TestChimeProcess|TestChimeEndToEnd|TestChimeQuestionFlow|TestShutdownEndsChatChime|TestShowsUpStats|TestPromptHygieneZeroFalsePositives|TestCommandRepliesStayInsideTheHandler)$' ./xenobot/modules`: PASS (`7.200s`)
- `make test-shard-check`: PASS (0 diff)
- `go vet -tags testtools ./...`: PASS
- `CGO_ENABLED=0 go build ./...`: PASS
- `gofmt -l xenobot/modules/chat_guard.go xenobot/modules/chat_run.go xenobot/modules/chat_chime.go xenobot/modules/chat_guard_test.go`: PASS (clean)
- `~/go/bin/golangci-lint run --default=none --enable=godox,gocyclo,dupl ./...`: PASS (`0 issues.`)

## Next Phase Readiness
- Shared `chatGuardEnforce[T]` core is verified and ready for Wave 2 (`42-02-PLAN.md`: `chat_brief.go`, `chat_polls.go`, `chat_inspect.go`) and Wave 3 (`42-03-PLAN.md`: `chat_followup_worker.go`, `showsup_ritual.go`, `showsup_translate.go`).
- No blockers or deferred issues.

## Self-Check: PASSED

- Verified `xenobot/modules/chat_guard.go`, `xenobot/modules/chat_run.go`, `xenobot/modules/chat_chime.go`, `xenobot/modules/chat_guard_test.go`, and `42-01-SUMMARY.md` exist on disk.
- Verified commits `226c5d15`, `b1325099`, and `4e0d1dde` are ancestors of `HEAD`.

---
*Phase: 42-post-generation-output-guard-breaker-safe-retry-pipeline*
*Completed: 2026-12-04*
