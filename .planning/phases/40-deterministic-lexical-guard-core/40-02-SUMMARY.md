---
phase: 40-deterministic-lexical-guard-core
plan: 02
subsystem: lexical-guard
tags: [go, ahocorasick, regexp, lexicon, scunthorpe, tier-matching]

requires:
  - phase: 40-deterministic-lexical-guard-core
    provides: "Pure leaf xenobot/utils/lexguard API, multi-view normalizer, and two-stage Contains+MatchThreadSafe engine"
provides:
  - "Complete 12-category forbidden lexicon tables across Tier A, Tier B, Tier C, masked RE2 specs, and Section 12 allowlist in lexicon_data.go"
  - "Normalized deduplicated engine compilation, hardcoreAC, canonicalized safe-word token verification, and RE2 masked-token scanner in matcher.go"
  - "Unit test coverage for Categories 1-12, D-01..D-07, Section 12 medical terms, Scunthorpe exclusions, transliterations, and masked/leetspeak tokens"
affects:
  - 40-03-PLAN
  - phase-41-prompt-and-presence
  - phase-42-chat-guard

actuals:
  tokens: 22518
  tasks: 2
  commits: 2
  plan_head_before: f9d9d85897aed2a0044800e3d0b0490f63b1624d
  plan_head_after: 2cfe0911229a5c908c9ecd36e310965ddb68459e

tech-stack:
  added: []
  patterns:
    - "Left-anchored prefix+root expansion with nonEmptyPrefixStems separation for bare abbreviation Tier B preservation"
    - "Compile-time normalizePattern canonicalization and deduplication merging SafeCheck/HardcoreRepeat flags"
    - "Token-level safeWords/safePrefixes verification per occurrence inside hasUnsafeMatchingToken"

key-files:
  created:
    - xenobot/utils/lexguard/lexicon_data.go
  modified:
    - xenobot/utils/lexguard/matcher.go
    - xenobot/utils/lexguard/guard_test.go

key-decisions:
  - "Separated nonEmptyPrefixStems for bare єб so standalone Tier B abbreviation єбн matches Tier B rather than being shadowed by Tier A єб"
  - "Placed опущений on Tier B strict whole-word boundaries so Russian пропущено never collides"
  - "Canonicalized safeWords keys at init via canonicalizeText for exact runtime view parity"

patterns-established:
  - "Table-driven lexicon_data.go builders keep matcher.go and lexicon_data.go within leaf and gocyclo bounds"

requirements-completed:
  - LEX-01
  - LEX-02
  - LEX-03

coverage:
  - id: D1
    description: "100% of Categories 1-12 from v1.5-forbidden-lexicon.md encoded in lexicon_data.go across Tier A/B/C, masked RE2, and safeWords"
    requirement: "LEX-01"
    verification:
      - kind: unit
        ref: "xenobot/utils/lexguard/leaf_test.go#TestLexguardPackageIsLeaf"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/guard_test.go#TestAll12Categories"
        status: pass
    human_judgment: false
  - id: D2
    description: "Transliteration dictionary, Cyrillicized English profanity, and anchored linear-time masked/leetspeak RE2 detection"
    requirement: "LEX-02"
    verification:
      - kind: unit
        ref: "xenobot/utils/lexguard/guard_test.go#TestD07TransliterationsAndCyrillicizedEN"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/guard_test.go#TestMaskedAndLeetspeakTokens"
        status: pass
    human_judgment: false
  - id: D3
    description: "Tiered matcher with strict Tier B word boundaries, Tier C homonym collocations, Section 12 medical allowlist, and Scunthorpe token-level safe-word checks"
    requirement: "LEX-03"
    verification:
      - kind: unit
        ref: "xenobot/utils/lexguard/guard_test.go#TestD01ContextSensitiveHomonyms"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/guard_test.go#TestD02Section12MedicalSafeWords"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/guard_test.go#TestD04TierBStrictWordBoundaries"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/guard_test.go#TestConcurrentCheckRace"
        status: pass
    human_judgment: false

duration: 8min
completed: 2026-12-03
status: complete
---

# Phase 40 Plan 02: Deterministic Lexical Guard Core — Lexicon & Tiered Matcher Summary

**Complete 12-category Ukrainian/Russian/Surzhyk/English forbidden lexicon, Section 12 medical and Scunthorpe allowlists, normalized deduplicated Aho-Corasick + RE2 masked-token matcher, and unit test verification**

## Performance

- **Duration:** 8 min
- **Started:** 2026-12-03T15:27:36Z
- **Completed:** 2026-12-03T15:35:37Z
- **Tasks:** 2
- **Files modified:** 3 (1 created, 2 modified)

## Accomplishments

- Encoded all 12 categories from `.planning/notes/v1.5-forbidden-lexicon.md` into `xenobot/utils/lexguard/lexicon_data.go`, including left-anchored prefix+root expansions (`tierAPrefixStems`, `nonEmptyPrefixStems`, `tierAPrefixes`), explicit Russian/Surzhyk `еб`/`ъ`/`суч`/`муд`/`манд` stems, strict Tier B whole-word rules (`tierBWordGroups`), Tier C offensive/vulgar collocations (`tierCPhraseGroups`), explicit Latin transliterations (`D-07`), Cyrillicized English profanity, anchored RE2 masked/leetspeak patterns (`maskedPatternStrings`), and Section 12 medical + multilingual Scunthorpe allowlists (`safeWordsList`, `safePrefixes`).
- Updated `xenobot/utils/lexguard/matcher.go` to compile normalized, deduplicated rules from `buildLexiconRules()`, `buildMaskedSpecs()`, `buildSafeWords()`, and `safePrefixes`, verifying `SafeCheck` tokens per occurrence in `hasUnsafeMatchingToken`.
- Expanded `xenobot/utils/lexguard/guard_test.go` with `TestAll12Categories`, `TestD01ContextSensitiveHomonyms`, `TestD02Section12MedicalSafeWords`, `TestD04TierBStrictWordBoundaries`, `TestD07TransliterationsAndCyrillicizedEN`, and `TestMaskedAndLeetspeakTokens`, all passing under `-tags testtools -race -count=1`.

## Task Commits

Each task was committed atomically:

1. **Task 1: Encode 100% of Categories 1-12, Tier A/B/C splits, Section 12 allowlist, and masked RE2 specs in lexicon_data.go** - `8d8767eb` (`feat(40-02): encode 12-category forbidden lexicon and Section 12 allowlist`)
2. **Task 2: Wire full tiered matcher, safe-word token verifier, and masked RE2 scanner in matcher.go/guard.go + comprehensive unit tests** - `2cfe0911` (`feat(40-02): wire full 12-category matcher, safe-word verifier, and unit tests`)

## Files Created/Modified

- `xenobot/utils/lexguard/lexicon_data.go` — Complete 12-category lexicon tables, prefix+root builders, masked RE2 regex specs, and Section 12 / Scunthorpe safe-word tables.
- `xenobot/utils/lexguard/matcher.go` — Production `init()` compilation via `normalizePattern` with pattern deduplication and `hasUnsafeMatchingToken` per-occurrence safe-word check.
- `xenobot/utils/lexguard/guard_test.go` — Comprehensive `t.Parallel()` test suites covering Categories 1–12, `D-01`..`D-07`, masked/leetspeak tokens, and concurrency safety.

## Decisions Made

- Separated `nonEmptyPrefixStems` for bare `єб` so standalone Tier B abbreviation `"єбн"` resolves to `TierB` (`CategoryEvasionEuphemism`) instead of being shadowed by a prefix-free `" єб"` `TierA` entry, while `"єбнутий"`, `"єблан"`, and all `<prefix>єб` forms remain `TierA`.
- Placed `"опущений"` on Tier B strict whole-word boundaries (`" опущений "`, `" опущенного "`, `" опущеного "`) so `"пропущено"` never collides.
- Kept `guard.go` unchanged because `Check`, `CheckAny`, and `inspectAll` were already wired to `buildViews`, `engine.matchViews`, and `engine.inspectViews` in Plan `40-01`.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Bug] Updated Plan 01 tracer test vector `"shitty weather"` to `"shitake mushroom"` in `TestTracerCheckAndCheckAny`**
- **Found during:** Task 2 (`go test -tags testtools -race -count=1 ./xenobot/utils/lexguard/...`)
- **Issue:** Plan 01's `TestTracerCheckAndCheckAny` asserted `"shitty weather"` was unblocked against minimal tracer rules, whereas `"shitty"` is an explicit Category 10 forbidden word (`v1.5-forbidden-lexicon.md:91`) encoded as `TierA` in `lexicon_data.go`.
- **Fix:** Updated the Tier B whole-word boundary miss case in `TestTracerCheckAndCheckAny` to `"shitake mushroom"` and verified `"shitty weather"` returns `Blocked: true, CategoryEnglishProfanity, TierA` in `TestAll12Categories`.
- **Files modified:** `xenobot/utils/lexguard/guard_test.go`
- **Commit:** `2cfe0911`

## Issues Encountered

- `~/go/bin/golangci-lint` (v2.11.4) fails on Go `1.27.0` stdlib packages with `cannot decode "internal/goarch", export data version 4 is greater than maximum supported version 2` (`typecheck`). Formatting, static checks, and `godox` compliance were verified with `gofmt -l`, `go vet -tags testtools ./xenobot/utils/lexguard/...`, `go test -tags testtools -race -count=1 ./xenobot/utils/lexguard/...`, `CGO_ENABLED=0 go build ./...`, and `grep` `godox` scan.

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness

- Complete 12-category lexicon and tiered matcher are in place and unit-tested, ready for Plan `40-03` whole-repo shipped-prose corpus validation (`persona.md`, `persona_uk.md`, `archive.md`, all 8 `locales/*.yml`) and performance benchmarks.

## Self-Check: PASSED

- Files verified on disk: `xenobot/utils/lexguard/lexicon_data.go`, `xenobot/utils/lexguard/matcher.go`, `xenobot/utils/lexguard/guard_test.go`.
- Commits verified as ancestors of `HEAD`: `8d8767eb`, `2cfe0911`.
- Verification commands passed after final edit:
  - `go test -tags testtools -race -count=1 ./xenobot/utils/lexguard/...`
  - `CGO_ENABLED=0 go build ./...`
  - `go vet -tags testtools ./xenobot/utils/lexguard/...`

---
*Phase: 40-deterministic-lexical-guard-core*
*Completed: 2026-12-03*
