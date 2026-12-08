---
phase: 40-deterministic-lexical-guard-core
plan: 01
subsystem: lexical-guard
tags: [go, ahocorasick, unicode, normalization, leaf-package, zero-pii]

requires: []
provides:
  - "Pure leaf package xenobot/utils/lexguard enforced by TestLexguardPackageIsLeaf"
  - "Zero-PII Result{Blocked, Category, Tier}, Category (0..12), Tier (0..3), Check, and CheckAny"
  - "Cluster-safe Unicode canonicalizer preserving precomposed Ukrainian й and ї"
  - "Telegram HTML/entity/URL/@mention preprocessor and View A/B/C multi-view normalizer"
  - "Immutable init()-compiled Aho-Corasick DFA engine using Contains + MatchThreadSafe"
affects:
  - 40-02-PLAN
  - 40-03-PLAN
  - phase-41-prompt-and-presence
  - phase-42-chat-guard

actuals:
  tokens: 10901
  tasks: 2
  commits: 2
  plan_head_before: 92092bea09617bb6079553e6b6aee0cf3c90cf53
  plan_head_after: e1704fd347b5e87031c33bfe7f1e2636d91f1ce6

tech-stack:
  added: []
  patterns:
    - "Pure leaf package isolation (stdlib + golang.org/x/text + github.com/cloudflare/ahocorasick)"
    - "Two-stage DFA lookup: read-only ahocorasick.Contains fast path then MatchThreadSafe + safe-word token check"
    - "Cluster-safe NFD Mn stripping scanning full cluster for U+0306/U+0308 before dropping combining marks"
    - "Three-view space-padded normalization (script-scoped View A, coalesced View B, repeat-collapsed View C)"

key-files:
  created:
    - xenobot/utils/lexguard/types.go
    - xenobot/utils/lexguard/normalize.go
    - xenobot/utils/lexguard/matcher.go
    - xenobot/utils/lexguard/guard.go
    - xenobot/utils/lexguard/leaf_test.go
    - xenobot/utils/lexguard/guard_test.go
  modified: []

key-decisions:
  - "Used space-padded byte buffers and rune boundary helpers instead of RE2 \\b for Cyrillic boundary matching"
  - "Skipped View B/C buffer construction when input contains no coalesced single-letter runs or repeated-letter runs"
  - "Required internal @ or leetspeak/ss-adjacent @ before emitting @->a substitution so clean @ask/@admin handles stay uncorrupted"

patterns-established:
  - "Leaf package guard: //go:build testtools TestLexguardPackageIsLeaf parses all non-test *.go imports"
  - "Zero-PII Result contract: Result exposes only Blocked bool, Category Category, Tier Tier"

requirements-completed:
  - LEX-01
  - LEX-02

coverage:
  - id: D1
    description: "Pure leaf package xenobot/utils/lexguard with zero-PII Result, Category (0..12), Tier (0..3), Check, and CheckAny"
    requirement: "LEX-01"
    verification:
      - kind: unit
        ref: "xenobot/utils/lexguard/leaf_test.go#TestLexguardPackageIsLeaf"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/guard_test.go#TestTracerCheckAndCheckAny"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/guard_test.go#TestConcurrentCheckRace"
        status: pass
    human_judgment: false
  - id: D2
    description: "HTML/URL/@mention preprocessing, cluster-safe Mn normalization preserving й/ї, and View A/B/C anti-bypass pipeline"
    requirement: "LEX-02"
    verification:
      - kind: unit
        ref: "xenobot/utils/lexguard/guard_test.go#TestPreprocessHTMLURLAndMentions"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/guard_test.go#TestUnicodeCanonicalizationAndClusterSafeMn"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/guard_test.go#TestMultiViewNormalizerAndAntiBypass"
        status: pass
    human_judgment: false

duration: 5min
completed: 2026-12-03
status: complete
---

# Phase 40 Plan 01: Deterministic Lexical Guard Core — Leaf & Normalizer Summary

**Pure leaf package `xenobot/utils/lexguard` with zero-PII `Check`/`CheckAny` API, immutable `ahocorasick.Contains`/`MatchThreadSafe` engine, Telegram HTML/URL/`@mention` preprocessor, cluster-safe `Mn` normalizer preserving `й`/`ї`, and View A/B/C obfuscation pipeline**

## Performance

- **Duration:** 5 min
- **Started:** 2026-12-03T15:21:46Z
- **Completed:** 2026-12-03T15:26:39Z
- **Tasks:** 2
- **Files modified:** 6 created

## Accomplishments

- Established `xenobot/utils/lexguard` as a verified pure leaf package importing only Go stdlib, `golang.org/x/text/unicode/norm`, and `github.com/cloudflare/ahocorasick` (`TestLexguardPackageIsLeaf` under `-tags testtools`).
- Implemented the zero-PII `Result{Blocked, Category, Tier}`, `Category` (`0..12`), `Tier` (`0..3`), `Check`, `CheckAny`, and package-internal `inspectAll` diagnostic helper (`D-10`, `D-11`).
- Implemented immutable `init()`-compiled `masterAC` and `hardcoreAC` DFAs using `Contains` Stage-1 fast path and `MatchThreadSafe` Stage-2 verification with token-level `safeWords`/`safePrefixes` checks.
- Implemented `stripHTMLAndURLs` (closed Telegram HTML tag allowlist, post-tag entity decoding, URL stripping preserving `@mentions` and `<...>` placeholders), `dropInvisible`, `canonicalizeText` (cluster-safe `Mn` stripping preserving precomposed `й`/`ї` across Zalgo CCC orderings and intra-word apostrophe elision), `normalizePattern`, and multi-view `buildViews` (View A script-scoped homoglyph/leetspeak folding skipping pure numeric/`0x` tokens, View B single-letter coalescing across dots/emojis `>= 2` and spaces `>= 3`, View C repeat collapse `>=3->1`, `>=3->2`, and `>=2->1`, plus suspicious-token extraction).

## Task Commits

Each task was committed atomically:

1. **Task 1: End-to-end lexguard leaf tracer slice — types, DFA skeleton, Check/CheckAny API, and leaf import guard** - `29fbd959` (`feat(40-01): add lexguard pure leaf tracer slice and API contract`)
2. **Task 2: Full HTML/URL/@mention preprocessing, cluster-safe Mn normalization, and View A/B/C normalizer** - `e1704fd3` (`feat(40-01): add HTML/URL, cluster-safe Mn, and multi-view normalizer`)

## Files Created/Modified

- `xenobot/utils/lexguard/types.go` — Exported `Category` (`0..12`), `Tier` (`0..3`), `String()` labelers, and zero-PII `Result` struct.
- `xenobot/utils/lexguard/normalize.go` — `stripHTMLAndURLs`, `dropInvisible`, `canonicalizeText`, `normalizePattern`, `buildViews`, `foldMixedToken`, `extractSuspiciousTokens`, and View A/B/C builders.
- `xenobot/utils/lexguard/matcher.go` — `ruleEntry`, `maskedSpec`, `matcherEngine`, `compileEngine`, `matchViews`, `matchBuffer`, `matchMaskedTokens`, `inspectViews`, and tracer rules (replaced by full lexicon in Plan `40-02`).
- `xenobot/utils/lexguard/guard.go` — Public `Check`, `CheckAny`, and package-internal `inspectAll`.
- `xenobot/utils/lexguard/leaf_test.go` — `//go:build testtools` `TestLexguardPackageIsLeaf` `go/parser` import guard.
- `xenobot/utils/lexguard/guard_test.go` — Unit tests for API contract, zero-PII `Result`, concurrency safety (`-race`), HTML/URL/`@mention` handling, invisible/NFKC/Zalgo normalization, script-scoped folding, View B coalescing, View C repeat collapse, and suspicious token extraction.

## Decisions Made

- Left `viewB`, `viewC`, `viewCDouble`, and `viewCHardcore` as `nil` whenever a pass produces no change relative to `viewA`, avoiding redundant Aho-Corasick scans on clean inputs.
- Applied `@->a` replacement only for internal `@` (`f@ck`) or leetspeak/`ss`-adjacent `@` (`@sshole`, `@55hole`) so clean `@ask` and `@admin` handles are never mutated.
- Kept `tracerRules()` seeded in `matcher.go` so all Plan 01 tracer and normalization checks execute end-to-end before Plan `40-02` replaces them with `lexicon_data.go`.

## Deviations from Plan

None - plan executed exactly as written.

## Issues Encountered

- `golangci-lint` binary is not installed in the execution environment; `go vet -tags testtools ./xenobot/utils/lexguard/...`, `gofmt -l`, `go test -tags testtools -race -count=1 ./xenobot/utils/lexguard/...`, and `CGO_ENABLED=0 go build ./xenobot/utils/lexguard/...` all passed cleanly.

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness

- `xenobot/utils/lexguard` leaf boundary, `Result` contract, and `normalizePattern`/`buildViews`/`matchViews` pipeline are verified and ready for Plan `40-02` (`lexicon_data.go` full 12-category dictionary and masked RE2 specs).

## Self-Check: PASSED

- Files verified on disk: `xenobot/utils/lexguard/types.go`, `xenobot/utils/lexguard/normalize.go`, `xenobot/utils/lexguard/matcher.go`, `xenobot/utils/lexguard/guard.go`, `xenobot/utils/lexguard/leaf_test.go`, `xenobot/utils/lexguard/guard_test.go`.
- Commits verified as ancestors of `HEAD`: `29fbd959`, `e1704fd3`.
- Verification commands passed after final edit:
  - `go test -tags testtools -race -count=1 ./xenobot/utils/lexguard/...`
  - `CGO_ENABLED=0 go build ./xenobot/utils/lexguard/...`
  - `go vet -tags testtools ./xenobot/utils/lexguard/...`

---
*Phase: 40-deterministic-lexical-guard-core*
*Completed: 2026-12-03*
