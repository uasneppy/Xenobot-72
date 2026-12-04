---
phase: 41-system-prompts-anti-hallucination-context-hygiene
plan: 03
subsystem: storage-hygiene
tags: [lexguard, db-presence, chat-memory, chat-lore, followup-worker, i18n, context-hygiene]

requires:
  - phase: 41-system-prompts-anti-hallucination-context-hygiene
    plan: 02
    provides: Compact chatprompt guardrails and cross-package zero-FP baseline
provides:
  - Write-time lexguard validation (ErrLexicalViolation) and 8-locale refusal feedback (settings_pf_refuse_lexical) across xenobot/db/presence and Presence Settings
  - Read-time scrubbing of legacy DB/Redis CharacterCard, ChimeTopics, ReactTopics, and BotNames in presence.normalizeSettings and splitStoredList
  - Write-time and read-time lexguard filtering in chat_memory.go, chat_lore.go, and followupRun.checkHygiene without CAS or breaker pollution
  - End-to-end -race hygiene and zero-PII regression suite in xenobot/modules/chat_hygiene_test.go
affects: [phase-42, phase-43, presence, chat-memory, chat-lore, followup-worker]

actuals:
  tokens: 12915
  tasks: 3
  commits: 3
commits: 3
plan_head_before: 9b3300d46b42d2fc174b4a6efc0a2a2bbab4018
plan_head_after: 866cd388898c7d2ed7d15f0d84b96bdaac2b5b9a

tech-stack:
  added: []
  patterns:
    - "Dedicated ErrLexicalViolation sentinel in db/presence mapped to settings_pf_refuse_lexical before blank fallback"
    - "Shared chatFilterLexClean helper in chat_memory.go reused across memory and lore lanes while preserving raw existing slices for CAS ReplaceIf"
    - "Deterministic followupRun.checkHygiene step before checkTiming/checkMember/takeGate/checkBreakerAndBudgets"

key-files:
  created:
    - xenobot/modules/chat_hygiene_test.go
  modified:
    - AGENTS.md
    - xenobot/db/presence/personality.go
    - xenobot/db/presence/speaking.go
    - xenobot/db/presence/repository.go
    - xenobot/db/presence/personality_test.go
    - xenobot/db/presence/speaking_test.go
    - xenobot/modules/settings_presence_speaking.go
    - xenobot/modules/settings_presence_personality.go
    - xenobot/i18n/settings_locale_test.go
    - locales/en.yml
    - locales/es.yml
    - locales/fr.yml
    - locales/hi.yml
    - locales/id.yml
    - locales/pt.yml
    - locales/ru.yml
    - locales/uk.yml
    - xenobot/modules/chat_memory.go
    - xenobot/modules/chat_lore.go
    - xenobot/modules/chat_followup_worker.go

key-decisions:
  - "Defined dedicated presence.ErrLexicalViolation sentinel and mapped it to 8-locale settings_pf_refuse_lexical before the blank fallback in settingsPresenceTypedCard and inside settingsPresenceRefusalKey"
  - "Reused package-private chatFilterLexClean in chat_memory.go for both memory and lore read/writer-input filtering while passing unmodified raw existing slices to membermem.ReplaceIf and grouplore.ReplaceIf CAS comparisons"
  - "Placed followupRun.checkHygiene immediately after checkForgotten and before checkTiming/checkMember/takeGate/checkBreakerAndBudgets so dirty legacy follow-ups drop with zero Telegram, Redis gate/budget, or LLM calls"

patterns-established:
  - "Presence read-time scrubbing inside normalizeSettings (Get/GetFresh/ReplacePortableTx) and splitStoredList drops dirty entries individually while preserving clean list siblings"
  - "Storage hygiene filters drop violating entries silently without calling chatRecordFailure, tripping chatBreakers, or logging PII"

requirements-completed: [HYG-03]

coverage:
  - id: D1
    description: "db/presence write-time rejection (ErrLexicalViolation), 8-locale settings_pf_refuse_lexical refusal feedback, ReplacePortableTx normalization, and read-time scrubbing in normalizeSettings/splitStoredList"
    requirement: "HYG-03"
    verification:
      - kind: integration
        ref: "xenobot/db/presence/personality_test.go#TestNormalizeTopics,TestNormalizeBotNames,TestPersonalitySettings"
        status: pass
      - kind: integration
        ref: "xenobot/db/presence/speaking_test.go#TestSpeakingSettings"
        status: pass
      - kind: integration
        ref: "xenobot/modules/chat_hygiene_test.go#TestPresenceHygieneApplyAndRead"
        status: pass
    human_judgment: false
  - id: D2
    description: "chat_memory.go write-time (chatMemoryAcceptNotes/chatFollowupStore) and read-time (chatMemoryNotesFor/MemoryUser) lexguard filtering preserving membermem.ReplaceIf CAS and zero-PII logs"
    requirement: "HYG-03"
    verification:
      - kind: integration
        ref: "xenobot/modules/chat_hygiene_test.go#TestChatMemoryHygieneWriteAndRead"
        status: pass
    human_judgment: false
  - id: D3
    description: "chat_lore.go write-time (chatLoreAcceptItems) and read-time (chatLoreFor/LoreUser) lexguard filtering preserving grouplore.ReplaceIf CAS and TestChatLoreGuards"
    requirement: "HYG-03"
    verification:
      - kind: integration
        ref: "xenobot/modules/chat_hygiene_test.go#TestChatLoreHygieneWriteAndRead"
        status: pass
    human_judgment: false
  - id: D4
    description: "followupRun.checkHygiene drops legacy dirty chat_followups rows before Telegram, Redis gate/budget, and provider calls with zero-PII logs"
    requirement: "HYG-03"
    verification:
      - kind: integration
        ref: "xenobot/modules/chat_hygiene_test.go#TestFollowupWorkerHygieneDrops"
        status: pass
    human_judgment: false

duration: 13min
completed: 2026-12-04
status: complete
---

# Phase 41 Plan 03: Storage & Context Hygiene Enforcement Summary

**Wired deterministic `xenobot/utils/lexguard` write-time rejection/filtering and read-time scrubbing across `xenobot/db/presence` (including 8-locale Settings refusal `settings_pf_refuse_lexical`), `chat_memory.go`, `chat_lore.go`, and `chat_followup_worker.go`, backed by end-to-end `-race` and zero-PII tests in `xenobot/modules/chat_hygiene_test.go`.**

## Performance

- **Duration:** 13 min
- **Started:** 2026-12-04T14:00:31Z
- **Completed:** 2026-12-04T14:13:04Z
- **Tasks:** 3
- **Files modified:** 21

## Accomplishments
- Added `presence.ErrLexicalViolation` and `lexguard.Check` write-time validation to `NormalizeTopics`, `NormalizeBotNames`, and `NormalizeCharacterCard` (protecting live setters and `ReplacePortableTx` backup imports), mapped to concise 8-locale refusal key `settings_pf_refuse_lexical` in `settings_presence_speaking.go`, `settings_presence_personality.go`, `locales/*.yml`, and `settings_locale_test.go`.
- Added read-time sanitization via `splitStoredList` + `filterCleanStoredList` in `xenobot/db/presence/personality.go` and `normalizeSettings` in `xenobot/db/presence/repository.go` (covering `Get`, `GetFresh`, and `ReplacePortableTx`), scrubbing dirty legacy DB and cached msgpack entries while preserving clean sibling list items.
- Wired `chatFilterLexClean` and `lexguard.Check` into `chatMemoryAcceptNotes` (covering both member memory notes and `chatFollowupStore`), `chatMemoryNotesFor`, `chatMemoryProcessTask` (`MemoryUser` input only, keeping raw `existing` for `membermem.ReplaceIf`), `chatLoreAcceptItems`, `chatLoreFor`, and `chatLorePrepare` (`LoreUser` input only, keeping raw `existing` for `grouplore.ReplaceIf`), plus `followupRun.checkHygiene` inside `followupRun.decide()`.
- Created `xenobot/modules/chat_hygiene_test.go` with `-race` coverage across memory, lore, follow-up worker, and presence apply/read/cache/Settings flows, verifying zero breaker pollution and zero PII in `logrus` output.

## Task Commits

Each task was committed atomically:

1. **Task 1 (tracer): Wire lexguard write-time and read-time hygiene into xenobot/db/presence and Settings** - `2e9f57d5` (feat)
2. **Task 2 (TDD): Wire lexguard write-time and read-time hygiene into chat_memory.go, chat_lore.go, and chat_followup_worker.go** - `0a41650a` (feat)
3. **Task 3: Add comprehensive -race hygiene test suite in chat_hygiene_test.go and run final verification gates** - `866cd388` (test)

## Files Created/Modified
- `xenobot/db/presence/personality.go`, `speaking.go`, `repository.go` - `ErrLexicalViolation`, write-time `lexguard.Check` in normalizers, `filterCleanStoredList` / `splitStoredList`, and read-time scrubbing in `normalizeSettings`.
- `xenobot/db/presence/personality_test.go`, `speaking_test.go` - Write rejection (plain + obfuscated), `ReplacePortableTx` mixed-list scrubbing, and dirty DB/msgpack read scrubbing tests.
- `xenobot/modules/settings_presence_speaking.go`, `settings_presence_personality.go` - Map `ErrLexicalViolation` to `settings_pf_refuse_lexical`.
- `locales/{en,es,fr,hi,id,pt,ru,uk}.yml`, `xenobot/i18n/settings_locale_test.go` - 8-locale `settings_pf_refuse_lexical` entries and `{68, 82}` ceiling registration.
- `AGENTS.md` - Documented Presence lexical validation, refusal key, and read-time scrubbing behavior.
- `xenobot/modules/chat_memory.go` - Shared `chatFilterLexClean` helper, write/read/writer-input filtering preserving `membermem.ReplaceIf` CAS.
- `xenobot/modules/chat_lore.go` - Write/read/writer-input filtering via `lexguard.Check` and `chatFilterLexClean` preserving `grouplore.ReplaceIf` CAS and `TestChatLoreGuards`.
- `xenobot/modules/chat_followup_worker.go` - `followupRun.checkHygiene` step inserted after `checkForgotten` before timing/member/gate/budget/provider calls.
- `xenobot/modules/chat_hygiene_test.go` - `-race` tests `TestChatMemoryHygieneWriteAndRead`, `TestChatLoreHygieneWriteAndRead`, `TestFollowupWorkerHygieneDrops`, and `TestPresenceHygieneApplyAndRead`.

## Decisions Made
- Defined `ErrLexicalViolation` as a dedicated sentinel in `xenobot/db/presence` and checked it before the blank fallback in `settingsPresenceTypedCard` so rejected character cards return `settings_pf_refuse_lexical` rather than `"Nothing to save..."`.
- Reused `chatFilterLexClean` in `chat_memory.go` across both memory and lore lanes so `chat_lore.go` stays free of duplication and free of memory-note/Telegram symbols guarded by `TestChatLoreGuards`.
- Returned `followupDropped("lexical policy: " + res.Category.String())` from `followupRun.checkHygiene` before `checkTiming`/`checkMember`/`takeGate`/`checkBreakerAndBudgets` so dirty legacy rows delete cleanly with zero external calls and zero PII in logs.

## Deviations from Plan

None - plan executed exactly as written.

## Issues Encountered
- Loopback miniredis tests in `./xenobot/modules` failed inside the sandbox with `connect: operation not permitted` and were executed with sandbox bypass (`BypassSandbox: true`) as instructed.
- Pre-existing `TestLegacyScreeningNoticeRequests` fails under non-UTC local timezone (`+02:00`) because SQLite evaluates `chk_captcha_expires_at` (`expires_at > created_at`) lexicographically against UTC vs local timestamps; running `./xenobot/modules` with `TZ=UTC` passes all tests cleanly (`5.944s`).
- `gofmt -l` across all Phase 41-03 modified Go files reports zero unformatted files; 46 pre-existing untouched files under `xenobot/` were reported by repo-wide `gofmt -l xenobot/` and left untouched per scope rules.
- `golangci-lint`, `staticcheck`, and `dupl` are not installed in the local environment; formatting, `go vet -tags testtools ./...`, `make check-translations`, `make test-shard-check`, and `CGO_ENABLED=0 go build ./...` all exited 0.

## User Setup Required
None - no external service configuration required.

## Next Phase Readiness
- Phase 41 (`41-01`, `41-02`, `41-03`) is complete across static prompts, compact `chatprompt` lanes, and deterministic `db/presence` + `modules` storage hygiene (`HYG-01..03`, `HALL-01..03`).
- Ready for Phase 41 verification (`/gsd-verify-work`) and Phase 42 post-generation output guard (`GUARD-01..03`).

## Self-Check: PASSED
- Created file verified on disk: `xenobot/modules/chat_hygiene_test.go`.
- Task commits verified in git history: `2e9f57d5`, `0a41650a`, `866cd388`.

---
*Phase: 41-system-prompts-anti-hallucination-context-hygiene*
*Completed: 2026-12-04*
