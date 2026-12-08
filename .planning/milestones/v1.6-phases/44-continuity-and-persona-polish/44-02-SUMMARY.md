---
phase: 44-continuity-and-persona-polish
plan: 02
subsystem: persona, chat-lore
tags: [xenopersona, lexguard, redis-lua, lore-gate, continuity, docs]

requires:
  - phase: 44-continuity-and-persona-polish
    provides: "Topic-isolated rolling Redis history (:h[:<threadID>], :ht), atomic chatWipeMemory, chatRecordBotTurn, and reply-to-bot continuity (44-01)"
provides:
  - "Compact EN (366 runes) and natural modern literary UK (370 runes) empathy warmth gear-shift in persona.md and persona_uk.md within <= 12,000 tokens and zero lexguard false positives"
  - "Small-group lore cadence fallback (presenceLoreLastRunKey :lore:last, chatLoreSmallThreshold=30, chatLoreSmallAge=24h, chatLoreNow, 4-key chatLoreGateScript) and best-effort chatLoreWipe"
  - "AGENTS.md parity across all Phase 44 CONT-01..CONT-04 contracts and TestChimeProcess topic-77 transcript assertion fix"
affects: [45-natural-presence-upgrade, 46-deeper-memory, 47-discoverability-birthdays-milestones]

actuals:
  tokens: 16482
  tasks: 3
  commits: 4

commits: 4
plan_head_before: 5f9e4506c22651f8ef4741b197c1ca1466914663
plan_head_after: 79da4c502e3007c2b3d5928ee60391dbb958f4b1

tech-stack:
  added: []
  patterns:
    - "Dual-threshold single-slot Redis Lua lore gate (>= 150 messages OR >= 30 messages with >= 24h elapsed since :lore:last, honoring 6h cooldown and 3/day cap)"
    - "Best-effort lore gate cleanup (chatLoreWipe) deleting :lore:n, :lore:cd, and :lore:last on chatLoreClear, chatWipeLog, and chatWipeMemory while preserving :lore:day:<day>"

key-files:
  created: []
  modified:
    - xenobot/utils/xenopersona/persona.md
    - xenobot/utils/xenopersona/persona_uk.md
    - xenobot/utils/xenopersona/xenopersona_test.go
    - xenobot/modules/presence.go
    - xenobot/modules/chat_lore.go
    - xenobot/modules/chat_settings.go
    - xenobot/modules/chat_lore_gate_test.go
    - xenobot/modules/chat_chime_test.go
    - AGENTS.md

key-decisions:
  - "Preserved :lore:day:<day> in chatLoreWipe so repeatedly toggling Conversations, Message log, or Lore cannot bypass the 3/day lore AI spend cap"
  - "Fixed TestChimeProcess in chat_chime_test.go to read topic-77 transcript via chatReadHistoryThread(..., 77) and assert empty General :h after 44-01 topic isolation"
  - "Substituted go vet -tags testtools ./... and gofmt -l for make lint because golangci-lint is not installed in the VM"

patterns-established:
  - "Empathy gear-shift sits directly in # How you speak / # Як ти говориш without touching # Canon rules, # What you will not do, or FactSheetText()"
  - "Small-group lore gate tracks window-start/last-run timestamp in xenobot:presence:{<chatID>}:lore:last (7d TTL) inside the same {<chatID>} hash tag"

requirements-completed:
  - CONT-03
  - CONT-04

coverage:
  - id: D1
    description: "Compact EN (366 runes) and UK (370 runes) empathy warmth gear-shift in persona.md and persona_uk.md staying <= 12,000 tokens (46,241 runes EN, 46,477 runes UK; 1,523 runes UK headroom >= 1,400) with zero lexguard false positives"
    requirement: "CONT-03"
    verification:
      - kind: unit
        ref: "xenobot/utils/xenopersona/xenopersona_test.go#TestEmpathyGearShift"
        status: pass
      - kind: unit
        ref: "xenobot/utils/xenopersona/xenopersona_test.go#TestStaticSystemTextGuardrails"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/corpus_test.go#TestShippedProseZeroFalsePositives"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/corpus_test.go#TestConcurrentCorpusRace"
        status: pass
    human_judgment: false
  - id: D2
    description: "Small-group lore gate fallback (>= 30 messages after >= 24h via presenceLoreLastRunKey :lore:last, 7d TTL) inside 6h cooldown and 3/day cap, plus chatLoreWipe on chatLoreClear, chatWipeLog, and chatWipeMemory"
    requirement: "CONT-04"
    verification:
      - kind: unit
        ref: "xenobot/modules/chat_lore_gate_test.go#TestChatLoreSmallGroupFallback"
        status: pass
      - kind: unit
        ref: "xenobot/modules/chat_lore_gate_test.go#TestChatLoreGate"
        status: pass
      - kind: unit
        ref: "xenobot/modules/chat_settings_test.go#TestChatWipeMemoryTopics"
        status: pass
    human_judgment: false
  - id: D3
    description: "AGENTS.md synchronized with all Phase 44 contracts and full cross-package verification suite passing (CGO_ENABLED=0 build, test-shard-check, check-translations, check-docs, go vet, i18n/db, chatprompt, xenopersona, lexguard, and targeted -race modules suite)"
    verification:
      - kind: integration
        ref: "go test -tags testtools -json -race -count=1 -run '^(TestChat|TestInspect|TestReferendum|TestBrief|TestJudge|TestFollowup|TestShowsUp|TestChime|TestPresence|TestLegacy|TestRulesLegacy)' ./xenobot/modules | go run ./scripts/check_test_results"
        status: pass
      - kind: other
        ref: "CGO_ENABLED=0 go build ./... && make test-shard-check && make check-translations && make check-docs && go vet -tags testtools ./..."
        status: pass
    human_judgment: false

duration: 20min
completed: 2026-12-07
status: complete
---

# Phase 44 Plan 02: Empathy Gear-Shift, Small-Group Lore Fallback & AGENTS.md Sync Summary

**Compact EN (366 runes) and UK (370 runes) empathy warmth gear-shift within the `<12k`-token budget, 24h + 30-message small-group lore gate fallback (`:lore:last`) with multi-surface `chatLoreWipe`, and full Phase 44 `AGENTS.md` parity**

## Performance

- **Duration:** 20 min
- **Started:** 2026-12-07T19:44:44Z
- **Completed:** 2026-12-07T20:04:15Z
- **Tasks:** 3
- **Files modified:** 9

## Accomplishments
- Added the synchronized 366-rune English and 370-rune natural modern literary Ukrainian empathy warmth gear-shift paragraphs to `persona.md` and `persona_uk.md`, verified by `TestEmpathyGearShift` (`46,241` runes / `~11,560` tokens EN; `46,477` runes / `~11,619` tokens UK with `1,523` runes headroom under `48,000`) and zero `lexguard` false positives.
- Implemented `presenceLoreLastRunKey` (`xenobot:presence:{<chatID>}:lore:last`), `chatLoreSmallThreshold = 30`, `chatLoreSmallAge = 24 * time.Hour`, `chatLoreNow = raidNow`, the 4-key/8-arg `chatLoreGateScript`, and `chatLoreWipe` wired into `chatLoreClear`, `chatWipeLog`, and `chatWipeMemory`, verified by `TestChatLoreSmallGroupFallback` under `-race`.
- Updated `AGENTS.md` across conversation pipeline, message log/lore gate, briefs, chime-ins, toys, Redis key inventories, `xenopersona`, Startup/shutdown, and Phase 44 test families, and fixed a topic-77 transcript assertion in `TestChimeProcess`.

## Task Commits

Each task was committed atomically:

1. **Task 1: Add compact EN and natural literary UK empathy warmth gear-shift and tests (CONT-03)** - `28649f5` (feat)
2. **Task 2: Implement small-group lore cadence fallback (24h + 30 messages) and cleanup parity (CONT-04)** - `ba2bf6f` (feat)
3. **Task 3: Sync AGENTS.md for Phase 44 and run full module + safety verification** - `9f06712` (docs)
4. **Auto-fix during Task 3 verification: Update topic-77 chime transcript assertion** - `79da4c5` (fix)

## Files Created/Modified
- `xenobot/utils/xenopersona/persona.md` - Added 366-rune EN empathy warmth gear-shift paragraph in `# How you speak`.
- `xenobot/utils/xenopersona/persona_uk.md` - Added 370-rune UK empathy warmth gear-shift paragraph in `# Як ти говориш`.
- `xenobot/utils/xenopersona/xenopersona_test.go` - Added `TestEmpathyGearShift` verifying EN/UK phrases, token bounds, and `>= 1,400` rune headroom.
- `xenobot/modules/presence.go` - Added `presenceLoreLastRunKey(chatID)` (`lore:last` in `{<chatID>}` slot).
- `xenobot/modules/chat_lore.go` - Added `chatLoreSmallThreshold`, `chatLoreSmallAge`, `chatLoreNow`, updated 4-key `chatLoreGateScript` + `chatLoreGate`, and added `chatLoreWipe` called by `chatLoreClear`.
- `xenobot/modules/chat_settings.go` - Wired `chatLoreWipe` into `chatWipeMemory` and `chatWipeLog`.
- `xenobot/modules/chat_lore_gate_test.go` - Added `TestChatLoreSmallGroupFallback` covering brand-new `:lore:last` init, `24h + 30` trigger and subsequent cycle, busy `150` trigger, cooldown/`3/day` cap preservation of `n`, and wipe cleanup across `chatLoreClear`, `applyChatLog(false)`, and `applyChatEnabled(false)`.
- `xenobot/modules/chat_chime_test.go` - Updated `TestChimeProcess` topic-77 subtest to read `chatReadHistoryThread(..., 77)` and assert empty General `:h`.
- `AGENTS.md` - Synchronized Phase 44 contracts (`CONT-01`..`CONT-04`) and test families while preserving zero-migration / zero-drain / zero-UI invariants.

## Decisions Made
- Kept `:lore:day:<day>` untouched by `chatLoreWipe` so toggling settings Off/On cannot reset a group's `3/day` lore cap.
- Fixed `TestChimeProcess` in `chat_chime_test.go` (Rule 1) after `44-01` isolated chime transcripts by forum topic ID.
- Ran `go vet -tags testtools ./...` and `gofmt -l` in place of `make lint`, which could not execute because `golangci-lint` is not installed in the VM.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Bug] Updated topic-77 transcript assertion in `TestChimeProcess`**
- **Found during:** Task 3 (Full targeted `-race` `xenobot/modules` verification)
- **Issue:** `TestChimeProcess/a_score_at_the_bar_posts_one_reply_in_the_topic_and_a_reply_to_it_is_a_conversation` sent its trigger in topic `77` (`msg.MessageThreadId = 77`) and asserted `chatReadHistory(ctx, env.rc, env.chatID)` (`threadID = 0`), failing after Plan 44-01 isolated chime transcripts per topic.
- **Fix:** Switched the assertion to `chatReadHistoryThread(context.Background(), env.rc, env.chatID, 77)` and verified `chatReadHistory(...)` (General `:h`) remains empty.
- **Files modified:** `xenobot/modules/chat_chime_test.go`
- **Verification:** `go test -tags testtools -race -count=1 -run '^TestChimeProcess$' ./xenobot/modules` (`5.852s`) and full targeted `-race` `xenobot/modules` suite (`55.163s`) passed.
- **Committed in:** `79da4c5`

### Unrun Verification Gate
- `make lint` (`golangci-lint run`) could not be run because `golangci-lint` is not installed in this VM environment (`command not found`). Substituted `gofmt -l` (zero unformatted files) and `go vet -tags testtools ./...` (clean exit `0`), and manually verified `.golangci.yml` constraints (`godox`, `gocyclo`, `dupl`).

---

**Total deviations:** 1 auto-fixed (Rule 1 test assertion bug), 1 environment-unavailable tool (`golangci-lint` missing; `go vet` + `gofmt` clean)
**Impact on plan:** Fix ensures all existing chime tests reflect Phase 44 topic isolation; no scope creep.

## Issues Encountered
- Initial Task 3 targeted run surfaced the `TestChimeProcess` topic-77 transcript failure noted above; resolved and re-verified across the entire targeted `-race` suite (`check_test_results` exit `0`).

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness
- Phase 44 (`CONT-01`..`CONT-04`) is fully implemented, documented in `AGENTS.md`, and verified across `xenopersona`, `lexguard`, `chatprompt`, `i18n`, `db/*`, and `xenobot/modules` under `-race`.
- Ready for Phase 45 (`Natural Presence Upgrade`).

## Self-Check: PASSED

- All 9 modified files and `44-02-SUMMARY.md` present on disk.
- Task commits `28649f5`, `ba2bf6f`, `9f06712`, and `79da4c5` verified in `HEAD` history.
- Verification commands passed: `CGO_ENABLED=0 go build ./...`, `go vet -tags testtools ./...`, `gofmt -l`, `make test-shard-check`, `make check-translations`, `make check-docs`, `go test -tags testtools -race -count=1 ./xenobot/utils/chatprompt ./xenobot/utils/xenopersona ./xenobot/utils/lexguard`, `go test -tags testtools -count=1 ./xenobot/i18n ./xenobot/db/presence ./xenobot/db/grouplore ./xenobot/db/chatconv`, and targeted `-race` `xenobot/modules` suite (`55.163s`, verified via `scripts/check_test_results`).

---
*Phase: 44-continuity-and-persona-polish*
*Completed: 2026-12-07*
