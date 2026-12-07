---
phase: 41-system-prompts-anti-hallucination-context-hygiene
plan: 02
subsystem: ai-prompts
tags: [chatprompt, guardrails, lexguard, anti-hallucination, context-hygiene]

requires:
  - phase: 41-system-prompts-anti-hallucination-context-hygiene
    plan: 01
    provides: Canonical 12-category lexical policy, Section 12 priority, and HALL-01/HALL-03 baseline in xenopersona
provides:
  - Stdlib-only shared compact guardrail constants in xenobot/utils/chatprompt/guardrails.go
  - HYG-02 neutral/euphemistic toxic source handling in TranslateStatic and chatBriefInstruction
  - HYG-03 non-imitation and HALL-01 grounding across ambient, CardBlock, StyleLine, ReplyStyleLine, Chime, Memory, Followup, and Lore
  - Compact 12-category lexical rules and HALL-01 grounding in Reaction, Referendum, Inspect, and TieBreaker prompts under < 3,000 B ceilings
  - Cross-package lexguard zero-FP and budget verification in xenobot/modules/chat_prompt_hygiene_test.go
affects: [chatprompt, modules, phase-41-wave-3, phase-42, phase-43]

actuals:
  tokens: 15576
  tasks: 3
  commits: 3
commits: 3
plan_head_before: 769280ff3ea293cbfb2b21ba389d03ee503aff4d
plan_head_after: c0748c6ba401fe40071f5a935a3e7b6a470f64c9

tech-stack:
  added: []
  patterns:
    - "Shared stdlib-only compact guardrail constants in chatprompt/guardrails.go consumed by chatprompt lanes and modules/chat_brief_prompt.go"
    - "Cross-package TestPromptHygieneZeroFalsePositives guarding all compact prompts and brief kinds against lexguard hits and byte-budget drift"

key-files:
  created:
    - xenobot/utils/chatprompt/guardrails.go
    - xenobot/modules/chat_prompt_hygiene_test.go
  modified:
    - xenobot/utils/chatprompt/showsup.go
    - xenobot/utils/chatprompt/showsup_test.go
    - xenobot/modules/chat_brief_prompt.go
    - xenobot/modules/chat_brief_prompt_test.go
    - xenobot/utils/chatprompt/ambient.go
    - xenobot/utils/chatprompt/ambient_test.go
    - xenobot/utils/chatprompt/chatprompt_test.go
    - xenobot/utils/chatprompt/chime.go
    - xenobot/utils/chatprompt/chime_test.go
    - xenobot/modules/chat_watch_test.go
    - xenobot/utils/chatprompt/reaction.go
    - xenobot/utils/chatprompt/reaction_test.go
    - xenobot/utils/chatprompt/toys.go
    - xenobot/utils/chatprompt/toys_test.go
    - xenobot/utils/chatprompt/memory.go
    - xenobot/utils/chatprompt/memory_test.go
    - xenobot/utils/chatprompt/followup.go
    - xenobot/utils/chatprompt/followup_test.go
    - xenobot/utils/chatprompt/lore.go
    - xenobot/utils/chatprompt/lore_test.go

key-decisions:
  - "Kept CompactLexiconRule (649 B), CompactNeutralReportRule (230 B), CompactNoFabricationRule (159 B), and CompactNonImitationLine (134 B) brace-free and trigger-word-free in stdlib-only chatprompt/guardrails.go so TestChatpromptPackageIsLeaf and LoreStatic brace invariants stay intact"
  - "Tightened guardrails.go prose after initial test feedback (chatBriefLong 1625 B -> 1556 B) so chatBriefShort (1495 B) and chatBriefLong (1556 B) stay under 1,600 bytes and chatBriefJudge (2185 B) stays under 2,400 bytes"
  - "Removed middle-finger and swearing emojis from ReactionStatic SPICY EMOJIS examples while preserving all required keywords and keeping ReactionStatic at 2,306 bytes (< 3,000 B)"

patterns-established:
  - "Leaf-safe shared prompt constants avoid dupl across compact AI lanes while keeping per-language Static prompts byte-identical"
  - "Neutral/euphemistic reporting rule replaces uncensored translation directive in both TranslateStatic and chatBriefInstruction"

requirements-completed: [HYG-01, HYG-02, HYG-03, HALL-01]

duration: 8min
completed: 2026-12-04
status: complete
---

# Phase 41 Plan 02: Compact Chatprompt Lanes & Context Hygiene Summary

**Added stdlib-only `xenobot/utils/chatprompt/guardrails.go` and aligned all compact `chatprompt` lanes (`TranslateStatic`, `RitualUser`, `ReactionStatic`, `ReferendumStatic`, `InspectStatic`, `TieBreakerStatic`, `Chime*`, `Memory*`, `Followup*`, `Lore*`, `ambient`, `CardBlock`, `StyleLine`, `ReplyStyleLine`) plus `chatBriefInstruction` with `HYG-01`, `HYG-02`, `HYG-03`, and `HALL-01` within every byte/token ceiling and with zero `lexguard` false positives.**

## Performance

- **Duration:** 8 min
- **Started:** 2026-12-04T13:51:20Z
- **Completed:** 2026-12-04T13:59:18Z
- **Tasks:** 3
- **Files modified:** 22

## Accomplishments
- Created `xenobot/utils/chatprompt/guardrails.go` exporting `CompactLexiconRule` (649 B), `CompactNeutralReportRule` (230 B), `CompactNoFabricationRule` (159 B), and `CompactNonImitationLine` (134 B) using stdlib-only zero-brace, zero-trigger-word prose.
- Removed the uncensored directive from `TranslateStatic` (1,811 B) and wired `CompactNeutralReportRule` + `CompactLexiconRule` into `TranslateStatic`, `ritualRules`, and `chatBriefInstruction` (`chatBriefShort` 1,495 B, `chatBriefLong` 1,556 B, `chatBriefJudge` 2,185 B).
- Added understand-without-imitating and `HALL-01` grounding to `ambient.go` (`UserWithAmbient(nil, ...)` byte-identical to `UserWithFiles(...)`) and `chime.go` (`CardBlock`, `StyleLine`, `ReplyStyleLine` with zero forbidden tokens, `ChimeDynamic`, `ChimeUser`), synchronized with `ambient_test.go`, `chatprompt_test.go`, `chime_test.go`, and `chat_watch_test.go`.
- Hardened `ReactionStatic` (2,306 B), `ReferendumStatic` (1,874 B), `InspectStatic` (1,892 B), `TieBreakerStatic` (1,514 B), `MemoryStatic` (2,522 B, omitting `"followups"`), `MemorySection`, `MemoryStaticWithFollowups` (3,562 B), `FollowupDynamic`, `LoreStatic` (2,540 B, `strings.Count(..., "{") == 2`), and `loreSectionHeader`, verified by `TestPromptHygieneZeroFalsePositives` in `xenobot/modules/chat_prompt_hygiene_test.go`.

## Task Commits

Each task was committed atomically:

1. **Task 1 (tracer): Add shared leaf-safe guardrails.go and align TranslateStatic, RitualUser, and chatBriefInstruction** - `6cacfe8c` (feat)
2. **Task 2: Add understand-without-imitating framing and HALL-01 grounding to ambient, CardBlock, StyleLine, ReplyStyleLine, and Chime prompts** - `d2a3a1c0` (feat)
3. **Task 3: Harden Reaction, Toy, Memory, Follow-up, and Lore compact prompts and add cross-package zero-FP + budget hygiene tests** - `c0748c6b` (feat)

## Files Created/Modified
- `xenobot/utils/chatprompt/guardrails.go` - Shared compact guardrail constants (`CompactLexiconRule`, `CompactNeutralReportRule`, `CompactNoFabricationRule`, `CompactNonImitationLine`).
- `xenobot/utils/chatprompt/showsup.go`, `showsup_test.go` - Replaced uncensored translation directive with neutral/euphemistic reporting (`HYG-02`) and aligned `ritualRules`.
- `xenobot/modules/chat_brief_prompt.go`, `chat_brief_prompt_test.go` - Embedded `CompactLexiconRule`, `CompactNeutralReportRule`, and `CompactNoFabricationRule` into `chatBriefInstruction`, verified byte ceilings and 16K combined token headroom.
- `xenobot/utils/chatprompt/ambient.go`, `ambient_test.go`, `chatprompt_test.go`, `xenobot/modules/chat_watch_test.go` - Understand-without-imitating framing on ambient room chatter and closing note while preserving empty-ambient byte identity.
- `xenobot/utils/chatprompt/chime.go`, `chime_test.go` - Non-imitation `CardBlock`, lexical-priority `StyleLine`/`ReplyStyleLine`, and grounded `ChimeDynamic`/`ChimeUser`.
- `xenobot/utils/chatprompt/reaction.go`, `reaction_test.go` - Removed `🖕`/`🤬` from `SPICY EMOJIS` examples, embedded `CompactLexiconRule`, and reinforced `reactionTopicLine`.
- `xenobot/utils/chatprompt/toys.go`, `toys_test.go` - Embedded `CompactLexiconRule` and `HALL-01` grounding across `ReferendumStatic`, `InspectStatic`, and `TieBreakerStatic`.
- `xenobot/utils/chatprompt/memory.go`, `memory_test.go`, `followup.go`, `followup_test.go`, `lore.go`, `lore_test.go` - Embedded lexical and anti-fabrication rules while preserving `"followups"` omission in `MemoryStatic` and `strings.Count(LoreStatic(), "{") == 2`.
- `xenobot/modules/chat_prompt_hygiene_test.go` - Added `TestPromptHygieneZeroFalsePositives` verifying byte ceilings, stability, structural invariants, and zero `lexguard` hits across all compact prompts and brief instructions.

## Decisions Made
- Kept `guardrails.go` free of curly braces and literal trigger words so `LoreStatic` retains `strings.Count(..., "{") == 2` and `lexguard.Check` returns `Blocked: false` on every rendered prompt.
- Compressed guardrail prose so `chatBriefLong` (1,556 B) stays comfortably under 1,600 bytes and `chatBriefJudge` (2,185 B) stays under 2,400 bytes.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Bug] Tightened `guardrails.go` prose to satisfy `< 1,600` B ceiling on `chatBriefLong`**
- **Found during:** Task 1 (`TestChatBriefPrompt`)
- **Issue:** Initial `guardrails.go` wording pushed `chatBriefInstruction(chatBriefLong)` to 1,625 bytes, exceeding the 1,600-byte ceiling.
- **Fix:** Trimmed ~70 bytes across `CompactLexiconRule`, `CompactNeutralReportRule`, and `CompactNoFabricationRule` without dropping any of the 12 categories, anti-bypass clauses, or neutrality/grounding rules (`chatBriefLong` now 1,556 B).
- **Files modified:** `xenobot/utils/chatprompt/guardrails.go`
- **Verification:** `TestChatBriefPrompt` passed (`short`: 1,495 B, `long`: 1,556 B, `judge`: 2,185 B).
- **Committed in:** `6cacfe8c` (part of Task 1 commit)

---

**Total deviations:** 1 auto-fixed (1 Rule 1 budget fix)
**Impact on plan:** Required to hold the `< 1,600` B `chatBriefLong` ceiling; no scope creep.

## Issues Encountered
- Miniredis loopback-binding tests in `./xenobot/modules` (`TestShowsUpTranslate`, `TestChatAmbientContext`, `TestChime*`) returned `connect: operation not permitted` inside the sandbox and were executed with sandbox bypass as specified.
- `golangci-lint` and `staticcheck` are not installed in the local environment; formatting, vet, shard parity, and `CGO_ENABLED=0` compilation were verified with `gofmt -l`, `go vet -tags testtools`, `make test-shard-check`, and `CGO_ENABLED=0 go build ./...`.

## User Setup Required
None - no external service configuration required.

## Next Phase Readiness
- All compact `chatprompt` lanes and `chatBriefInstruction` are protected under `HYG-01`, `HYG-02`, `HYG-03`, and `HALL-01` with verified byte budgets and zero `lexguard` false positives.
- Ready for Wave 3 (`41-03-PLAN.md`: storage hygiene in `chat_memory.go`, `chat_lore.go`, `chat_followup_worker.go`, and `xenobot/db/presence`).

## Self-Check: PASSED
- Created files verified on disk: `xenobot/utils/chatprompt/guardrails.go`, `xenobot/modules/chat_prompt_hygiene_test.go`, `.planning/phases/41-system-prompts-anti-hallucination-context-hygiene/41-02-SUMMARY.md`.
- Task commits verified in git history: `6cacfe8c`, `d2a3a1c0`, `c0748c6b`.

---
*Phase: 41-system-prompts-anti-hallucination-context-hygiene*
*Completed: 2026-12-04*
