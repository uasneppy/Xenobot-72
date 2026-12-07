---
phase: 40-deterministic-lexical-guard-core
plan: 03
subsystem: lexical-guard
tags: [go, corpus-testing, zero-false-positive, benchmark, race, lexguard]

requires:
  - phase: 40-deterministic-lexical-guard-core
    provides: "Complete 12-category forbidden lexicon, Section 12/Scunthorpe allowlist, and tiered matcher engine in lexguard"
provides:
  - "Automated golden zero-false-positive test suite across Xenobot-72's 11 shipped prose files (persona.md, persona_uk.md, archive.md, and all 8 locales/*.yml)"
  - "Section 12 medical/anatomical/Scunthorpe safe corpus, 12-category + Section 11 multilingual adversarial corpus, and 16-goroutine -race stress test in corpus_test.go"
  - "Latency, memory allocation, and parallel scaling benchmarks in bench_test.go"
affects:
  - phase-41-prompt-and-presence
  - phase-42-chat-guard

actuals:
  tokens: 7460
  tasks: 2
  commits: 2
  plan_head_before: 588a42934e0a53ab60968990915c7291b003d359
  plan_head_after: e4ccf76a04be3a8fb881601054e08a9d6b12b06e

tech-stack:
  added: []
  patterns:
    - "Test-only YAML/Markdown corpus scanning via os.ReadFile and gopkg.in/yaml.v3 while keeping production lexguard strictly leaf-pure"
    - "Format placeholder exclusion (isFormatPlaceholder) inside singleLetterField so i18n verbs (%s, %d) never coalesce with adjacent one-letter prepositions"

key-files:
  created:
    - xenobot/utils/lexguard/corpus_test.go
    - xenobot/utils/lexguard/bench_test.go
  modified:
    - xenobot/utils/lexguard/normalize.go

key-decisions:
  - "Excluded printf format placeholders (%s, %d, etc.) in singleLetterField instead of weakening Tier B 'ass' or altering shipped es.yml/fr.yml templates, keeping 'f % u % c % k' obfuscation detection intact"

patterns-established:
  - "11-file shipped-prose golden regression guard (TestShippedProseZeroFalsePositives) prevents future lexicon additions from colliding with persona or locale strings"

requirements-completed:
  - LEX-03
  - LEX-04

coverage:
  - id: D1
    description: "Zero false positives across all 11 shipped prose files (persona.md, persona_uk.md, archive.md, 8 locales/*.yml) and Section 12/Scunthorpe safe corpus"
    requirement: "LEX-03"
    verification:
      - kind: unit
        ref: "xenobot/utils/lexguard/corpus_test.go#TestShippedProseZeroFalsePositives"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/corpus_test.go#TestSection12AndScunthorpeCorpus"
        status: pass
    human_judgment: false
  - id: D2
    description: "Multilingual UK/RU/Surzhyk/EN adversarial detection across Categories 1-11 and all Section 11 obfuscation vectors under -race"
    requirement: "LEX-04"
    verification:
      - kind: unit
        ref: "xenobot/utils/lexguard/corpus_test.go#TestMultilingualAdversarialCorpus"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/corpus_test.go#TestConcurrentCorpusRace"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/leaf_test.go#TestLexguardPackageIsLeaf"
        status: pass
    human_judgment: false
  - id: D3
    description: "Allocation and parallel throughput benchmarks for Check under clean, long-brief, obfuscated, and concurrent workloads"
    requirement: "LEX-04"
    verification:
      - kind: unit
        ref: "xenobot/utils/lexguard/bench_test.go#BenchmarkCheckClean"
        status: pass
      - kind: unit
        ref: "xenobot/utils/lexguard/bench_test.go#BenchmarkCheckCleanParallel"
        status: pass
    human_judgment: false

duration: 4min
completed: 2026-12-03
status: complete
---

# Phase 40 Plan 03: Shipped-Prose Golden Corpus, Adversarial Suite & Benchmarks Summary

**Zero-false-positive golden verification across all 11 shipped persona and locale files, multilingual Section 11/12 adversarial and Scunthorpe suites under `-race`, and allocation/parallel scaling benchmarks for `lexguard.Check`**

## Performance

- **Duration:** 4 min
- **Started:** 2026-12-03T15:36:56Z
- **Completed:** 2026-12-03T15:40:37Z
- **Tasks:** 2
- **Files modified:** 3 (2 created, 1 modified)

## Accomplishments

- Created `xenobot/utils/lexguard/corpus_test.go` (`//go:build testtools`) with:
  - `TestShippedProseZeroFalsePositives`: reads `persona.md`, `persona_uk.md`, `archive.md` (full text + every non-empty line) and recursively walks every key/string leaf in all 8 `locales/*.yml` (`uk`, `en`, `es`, `fr`, `hi`, `id`, `pt`, `ru`), asserting zero false positives without importing `xenopersona` or `formatting`.
  - `TestSection12AndScunthorpeCorpus`: verifies Section 12 neutral medical/anatomical/psychological prose, Telegram moderation prose, everyday polysemous words, and multilingual UK/RU/EN/ID Scunthorpe words pass with `Blocked == false`.
  - `TestMultilingualAdversarialCorpus`: verifies detection and `Category`/`Tier` attribution across Categories 1–11 (plain/inflected stems, abbreviations, euphemisms, explicit transliterations, Cyrillicized English) and all Section 11 bypass vectors (invisible/bidi/braille, Zalgo Mn, NFKC fullwidth/circled, HTML tag splitting & entities, `@mentions`, spaced/dotted/emoji/hyphenated coalescing, repeat elongation, homoglyph+leetspeak, RE2 masked tokens, and mixed safe-word + violation payloads).
  - `TestConcurrentCorpusRace`: exercises 16 concurrent goroutines calling `Check` and `CheckAny` across shipped prose slices and adversarial inputs under `-race`.
- Created `xenobot/utils/lexguard/bench_test.go` with `BenchmarkCheckClean`, `BenchmarkCheckLongBrief`, `BenchmarkCheckObfuscated`, and `BenchmarkCheckCleanParallel`.
- Measured benchmark results (`go test -bench=. -benchmem -benchtime=100ms ./xenobot/utils/lexguard/...`, Apple M4 Pro, `darwin/arm64`):
  - `BenchmarkCheckClean-14`: `15734 ns/op`, `4288 B/op`, `99 allocs/op`
  - `BenchmarkCheckLongBrief-14`: `150272 ns/op`, `41992 B/op`, `837 allocs/op`
  - `BenchmarkCheckObfuscated-14`: `3356 ns/op`, `1961 B/op`, `53 allocs/op`
  - `BenchmarkCheckCleanParallel-14`: `1606 ns/op`, `4288 B/op`, `99 allocs/op` (~9.8x throughput scaling across 14 cores with zero lock contention; `4288 B/op` reflects per-call view construction/token slicing in `buildViews`, while `masterAC.Contains` performs zero allocations and fast-fails clean text at ~15.7 us single-core).

## Task Commits

Each task was committed atomically:

1. **Task 1: Build shipped-prose zero-FP golden suite, Section 12/Scunthorpe safe corpus, and multilingual adversarial corpus** - `0af101ce` (`test(40-03): add shipped-prose zero-FP golden, Section 12, and adversarial corpus`)
2. **Task 2: Add benchmarks in bench_test.go and run full Phase 40 build, test, benchmark, and lint verification** - `e4ccf76a` (`perf(40-03): add allocation and parallel throughput benchmarks in bench_test.go`)

## Files Created/Modified

- `xenobot/utils/lexguard/corpus_test.go` — Shipped-prose 11-file zero-FP golden tests, Section 12/Scunthorpe safe corpus, multilingual 12-category + Section 11 adversarial corpus, and 16-goroutine `-race` test (`//go:build testtools`).
- `xenobot/utils/lexguard/bench_test.go` — `BenchmarkCheckClean`, `BenchmarkCheckLongBrief`, `BenchmarkCheckObfuscated`, and `BenchmarkCheckCleanParallel`.
- `xenobot/utils/lexguard/normalize.go` — Added `isFormatPlaceholder` exclusion in `singleLetterField` to prevent printf placeholders from coalescing into single-letter runs.

## Decisions Made

- Excluded printf format placeholders (`%s`, `%d`, `%v`, etc.) inside `singleLetterField` rather than altering `lexicon_data.go` Tier B `"ass"` or changing shipped `locales/es.yml` / `locales/fr.yml` strings; space-separated obfuscations such as `"f % u % c % k"` continue to coalesce normally.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Bug] Prevented printf format placeholders (`%s`, `(%s)`) from coalescing with preceding 1-letter prepositions (`a`/`à`) into `"ass"` in `normalize.go`**
- **Found during:** Task 1 (`TestShippedProseZeroFalsePositives`)
- **Issue:** Running `TestShippedProseZeroFalsePositives` against all 8 shipped `locales/*.yml` files surfaced a collision on `captcha_mode_set_success` and `captcha_mode_set_formatted` in `locales/es.yml` (`"... establecido a <b>%s</b> (%s)"`) and `locales/fr.yml` (`"... défini à <b>%s</b> (%s)"`). After HTML stripping and NFD Mn stripping (`à` -> `a`), `singleLetterField` stripped `%` and parentheses from `%s` and `(%s)` into `"s"`, coalescing `"a"` + `"s"` + `"s"` into `"ass"`.
- **Fix:** Added `isFormatPlaceholder` in `xenobot/utils/lexguard/normalize.go` so `singleLetterField` ignores `%<verb>` format tokens (`%s`, `%d`, etc.) while keeping separated-symbol obfuscations (`"f % u % c % k"`) blocked.
- **Files modified:** `xenobot/utils/lexguard/normalize.go`
- **Verification:** `TestShippedProseZeroFalsePositives` passes across all 11 shipped files and `"f % u % c % k"` passes in `TestMultilingualAdversarialCorpus`.
- **Committed in:** `0af101ce`

---

**Total deviations:** 1 auto-fixed (Rule 1 - Bug)
**Impact on plan:** Eliminated the only false-positive pattern across all 11 shipped files without relaxing any lexicon rule in `v1.5-forbidden-lexicon.md`.

## Issues Encountered

- `golangci-lint` is not on `PATH` and `~/go/bin/golangci-lint` (v2.11.4) fails on Go `1.27.0` stdlib packages with `cannot decode "...", export data version 4 is greater than maximum supported version 2` (`typecheck`). Formatting, static checks, and `godox` compliance were verified with `gofmt -l xenobot/utils/lexguard/`, `go vet -tags testtools ./xenobot/utils/lexguard/...`, `go test -tags testtools -race -count=1 ./xenobot/utils/lexguard/...`, `CGO_ENABLED=0 go build ./...`, and `grep` `godox` scan.

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness

- Phase 40 (`xenobot/utils/lexguard`) is complete and verified (`LEX-01`..`LEX-04`), ready for Phase 41 integration into `xenopersona`, `chatprompt`, and `db/presence`.

## Self-Check: PASSED

- Files verified on disk: `xenobot/utils/lexguard/corpus_test.go`, `xenobot/utils/lexguard/bench_test.go`, `xenobot/utils/lexguard/normalize.go`.
- Commits verified as ancestors of `HEAD`: `0af101ce`, `e4ccf76a`.
- Verification commands passed after final edit:
  - `go test -tags testtools -race -count=1 ./xenobot/utils/lexguard/...`
  - `go test -race -count=1 ./xenobot/utils/lexguard/...`
  - `go test -bench=. -benchmem -benchtime=100ms ./xenobot/utils/lexguard/...`
  - `CGO_ENABLED=0 go build ./...`
  - `go vet -tags testtools ./xenobot/utils/lexguard/...`
  - `gofmt -l xenobot/utils/lexguard/` (empty output)

---
*Phase: 40-deterministic-lexical-guard-core*
*Completed: 2026-12-03*
