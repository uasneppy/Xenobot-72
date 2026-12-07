---
phase: 41-system-prompts-anti-hallucination-context-hygiene
plan: 01
subsystem: ai-prompts
tags: [xenopersona, lexguard, anti-hallucination, prompt-caching, factsheet]

requires:
  - phase: 40-lexguard
    provides: Deterministic 12-category lexical guard and TestShippedProseZeroFalsePositives
provides:
  - Trimmed archive.md (+5,810 runes reclaimed) preserving all 12 canon rules
  - Stdlib-only xenobot/utils/xenopersona/factsheet.go covering all 32 enabled modules and 53 verified commands
  - StaticSystemText() (11,468 tokens) and StaticSystemTextFor("uk") (11,526 tokens) with 12-category lexical policy, anti-bypass, Section 12 priority, HALL-01 grounding, and HALL-03 honest uncertainty
  - Automated DefaultHelpRegistry() and helpers.IsBotCommand drift test in xenobot/modules/chat_factsheet_test.go
affects: [chatprompt, modules, phase-41-wave-2, phase-42, phase-43]

actuals:
  tokens: 17172
  tasks: 2
  commits: 2
commits: 2
plan_head_before: 74e7dc3808fd61a433ef5df200e23b79e079539c
plan_head_after: e83f1fea9a74d71ad9cd4043109bffaf302e8f13

tech-stack:
  added: []
  patterns:
    - "Compiled package-level fact sheet struct initialized before staticText/staticTextUK var assembly"
    - "Cross-package DefaultHelpRegistry() + helpers.IsBotCommand + lexguard drift test in xenobot/modules"

key-files:
  created:
    - xenobot/utils/xenopersona/factsheet.go
    - xenobot/modules/chat_factsheet_test.go
  modified:
    - AGENTS.md
    - xenobot/utils/xenopersona/archive.md
    - xenobot/utils/xenopersona/xenopersona.go
    - xenobot/utils/xenopersona/persona.md
    - xenobot/utils/xenopersona/persona_uk.md
    - xenobot/utils/xenopersona/xenopersona_test.go

key-decisions:
  - "Initialized compiledFactSheet via package-level var buildFactSheet() rather than init() so staticText and staticTextUK evaluate after FactSheetText() is populated"
  - "Inserted FactSheetText() between persona*MD and archiveMD in xenopersona.go so existing prefix/suffix stability checks remain untouched"
  - "Called LoadHelp(dispatcher) after LoadAllModules(dispatcher) in TestXenopersonaFactSheetMatchesRegistry to verify /start, /help, /about, and /donate against helpers.IsBotCommand"

patterns-established:
  - "Abstract/neutral 12-category lexical policy phrasing in shipped prose verified by TestShippedProseZeroFalsePositives"
  - "Zero non-command slash tokens in static persona/archive/factsheet text enforced by regex check in TestXenopersonaFactSheetMatchesRegistry"

requirements-completed: [HYG-01, HALL-01, HALL-02, HALL-03]

coverage:
  - id: D1
    description: "Trim archive.md by >= 4,500 runes while preserving all 12 canon substrings and zero URLs"
    requirement: HYG-01
    verification:
      - kind: unit
        ref: "xenobot/utils/xenopersona/xenopersona_test.go#TestStaticSystemTextKeepsTheCanonRules"
        status: pass
      - kind: unit
        ref: "xenobot/utils/xenopersona/xenopersona_test.go#TestArchiveWritesNoAddress"
        status: pass
    human_judgment: false
  - id: D2
    description: "Stdlib-only factsheet.go embedded between persona and archive in StaticSystemText and StaticSystemTextFor(\"uk\")"
    requirement: HALL-02
    verification:
      - kind: unit
        ref: "xenobot/utils/xenopersona/leaf_test.go#TestXenopersonaPackageIsLeaf"
        status: pass
      - kind: unit
        ref: "xenobot/utils/xenopersona/xenopersona_test.go#TestStaticSystemTextEmbedsFactSheet"
        status: pass
    human_judgment: false
  - id: D3
    description: "Automated drift parity between FactSheet and DefaultHelpRegistry() / helpers.IsBotCommand with zero lexguard hits"
    requirement: HALL-02
    verification:
      - kind: integration
        ref: "xenobot/modules/chat_factsheet_test.go#TestXenopersonaFactSheetMatchesRegistry"
        status: pass
      - kind: other
        ref: "make test-shard-check"
        status: pass
    human_judgment: false
  - id: D4
    description: "Compact 12-category lexical policy, Section 12 priority, HALL-01 anti-fabrication, and HALL-03 honest uncertainty in EN/UK personas within <= 12,000 tokens and 0 lexguard false positives"
    requirement: HYG-01
    verification:
      - kind: unit
        ref: "xenobot/utils/xenopersona/xenopersona_test.go#TestStaticSystemTextGuardrails"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/corpus_test.go#TestShippedProseZeroFalsePositives"
        status: pass
    human_judgment: false

duration: 8min
completed: 2026-12-04
status: complete
---

# Phase 41 Plan 01: Static Prompts, Fact Sheet & Uncertainty Summary

**Trimmed 5,810 runes from `archive.md`, embedded a stdlib-only 32-module/53-command `FactSheetText()` backed by `TestXenopersonaFactSheetMatchesRegistry`, and hardened `persona.md` and `persona_uk.md` with compact 12-category lexical boundaries, Section 12 priority, `HALL-01` grounding, and `HALL-03` honest uncertainty within 11,468 EN and 11,526 UK tokens.**

## Performance

- **Duration:** 8 min
- **Started:** 2026-12-04T13:41:40Z
- **Completed:** 2026-12-04T13:49:55Z
- **Tasks:** 2
- **Files modified:** 8

## Accomplishments
- Reclaimed 5,810 runes from `xenobot/utils/xenopersona/archive.md` (38,984 -> 33,174 runes) across the four verbose narrative sections while preserving every canon figure and all 12 `TestStaticSystemTextKeepsTheCanonRules` substrings.
- Built stdlib-only `xenobot/utils/xenopersona/factsheet.go` (1,484 runes, 32 enabled modules, 53 verified slash commands, and explicit `/settings` separation for `conversations`, `messagelog`, `memories`, `Presence`, `Personality`, `Speaking up`, `Remembers`, `Gestures`), wired between persona and archive in `StaticSystemText()` and `StaticSystemTextFor("uk")`.
- Added `xenobot/modules/chat_factsheet_test.go` (`//go:build testtools`) verifying 32-module parity with `DefaultHelpRegistry()`, `helpers.IsBotCommand` parity for every slash token in EN and UK static texts, `AltHelpOptions["Chat"]` command parity, and zero `lexguard` hits.
- Updated `persona.md` and `persona_uk.md` with abstract 12-category lexical rules, anti-bypass clauses, non-preachy neutrality, Section 12 absolute priority, `HALL-01` anti-fabrication grounding, and `HALL-03` honest uncertainty (`not sure` / `не впевнена`), keeping `StaticSystemText()` at 45,873 runes (~11,468 tokens) and `StaticSystemTextFor("uk")` at 46,105 runes (~11,526 tokens) with 0 `lexguard` false positives.

## Task Commits

Each task was committed atomically:

1. **Task 1: Trim archive.md headroom, build code-owned factsheet.go, wire xenopersona.go, and prove DefaultHelpRegistry() drift parity end-to-end** - `e2d1d6b5` (feat)
2. **Task 2: Update persona.md and persona_uk.md with compact 12-category lexical policy, Section 12 priority, HALL-01 grounding, and HALL-03 uncertainty** - `e83f1fea` (feat)

## Files Created/Modified
- `xenobot/utils/xenopersona/archive.md` - Compressed verbose narrative by 5,810 runes while keeping all 12 canon strings and zero addresses.
- `xenobot/utils/xenopersona/factsheet.go` - Added stdlib-only capability/command/settings fact sheet (`FactSheetEntry`, `FactSheetModuleNames`, `FactSheetCommands`, `FactSheetText`).
- `xenobot/utils/xenopersona/xenopersona.go` - Inserted `FactSheetText()` between persona and archive for both EN and UK static texts.
- `xenobot/utils/xenopersona/persona.md` - Added `HALL-03` honest uncertainty, `HALL-01` grounding, and compact 12-category lexical boundaries with Section 12 priority.
- `xenobot/utils/xenopersona/persona_uk.md` - Added Ukrainian mirror of `HALL-03`, `HALL-01`, and 12-category/Section 12 guardrails.
- `xenobot/utils/xenopersona/xenopersona_test.go` - Added `TestStaticSystemTextEmbedsFactSheet` and `TestStaticSystemTextGuardrails`.
- `xenobot/modules/chat_factsheet_test.go` - Added `TestXenopersonaFactSheetMatchesRegistry` drift and `lexguard` check.
- `AGENTS.md` - Updated `xenopersona` and `StaticFor` descriptions to document `FactSheetText()` and `TestXenopersonaFactSheetMatchesRegistry`.

## Decisions Made
- Initialized `compiledFactSheet` via package-level `var compiledFactSheet = buildFactSheet()` instead of `init()` so `staticText` and `staticTextUK` package variables resolve the populated fact sheet during package initialization.
- Invoked `LoadHelp(dispatcher)` alongside `LoadAllModules(dispatcher)` in `TestXenopersonaFactSheetMatchesRegistry` because `Help` commands (`/start`, `/help`, `/about`, `/donate`) are registered by `LoadHelp` rather than `LoadAllModules`.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Bug] Fixed package-level initialization order between `factsheet.go` and `xenopersona.go`**
- **Found during:** Task 1 (`TestStaticSystemTextEmbedsFactSheet`)
- **Issue:** Initializing `factSheetTextCached` inside `init()` ran after `var staticText = ... + FactSheetText() + ...`, leaving an empty fact sheet inside `staticText` and `staticTextUK`.
- **Fix:** Replaced `init()` population with `var compiledFactSheet = buildFactSheet()` so Go's package-var dependency resolution builds the fact sheet before `staticText` and `staticTextUK`.
- **Files modified:** `xenobot/utils/xenopersona/factsheet.go`
- **Verification:** `go test -tags testtools -v -race -count=1 ./xenobot/utils/xenopersona/...` passed all tests including `TestStaticSystemTextEmbedsFactSheet`.
- **Committed in:** `e2d1d6b5` (part of Task 1 commit)

**2. [Rule 3 - Blocking] Added `LoadHelp(dispatcher)` in `TestXenopersonaFactSheetMatchesRegistry`**
- **Found during:** Task 1 (`TestXenopersonaFactSheetMatchesRegistry`)
- **Issue:** `LoadAllModules` does not load `LoadHelp`, so `/start`, `/help`, `/about`, and `/donate` were absent from `helpers.IsBotCommand`.
- **Fix:** Called `LoadHelp(dispatcher)` immediately after `LoadAllModules(dispatcher)` in `TestXenopersonaFactSheetMatchesRegistry`.
- **Files modified:** `xenobot/modules/chat_factsheet_test.go`
- **Verification:** `TestXenopersonaFactSheetMatchesRegistry` and `make test-shard-check` passed.
- **Committed in:** `e2d1d6b5` (part of Task 1 commit)

---

**Total deviations:** 2 auto-fixed (1 Rule 1 bug, 1 Rule 3 blocking)
**Impact on plan:** Both fixes were required for initialization correctness and full command-registry coverage; no scope creep.

## Issues Encountered
- `golangci-lint` is not installed in the local environment; formatting and static checks were verified via `gofmt -l`, `go vet -tags testtools`, `CGO_ENABLED=0 go build ./xenobot/utils/xenopersona/...`, and manual rule checks.

## User Setup Required
None - no external service configuration required.

## Next Phase Readiness
- `xenopersona` EN (~11,468 tokens) and UK (~11,526 tokens) prompts are cache-stable with ~474–532 tokens headroom under the 12,000-token cap and zero `lexguard` false positives.
- Ready for Wave 2 (`41-02` / `chatprompt` compact lanes, `chat_brief_prompt.go`, and `db/presence` + `modules` deterministic `lexguard` hygiene).

## Self-Check: PASSED
- Created files verified on disk: `xenobot/utils/xenopersona/factsheet.go`, `xenobot/modules/chat_factsheet_test.go`, `.planning/phases/41-system-prompts-anti-hallucination-context-hygiene/41-01-SUMMARY.md`.
- Task commits verified in git history: `e2d1d6b5`, `e83f1fea`.

---
*Phase: 41-system-prompts-anti-hallucination-context-hygiene*
*Completed: 2026-12-04*
