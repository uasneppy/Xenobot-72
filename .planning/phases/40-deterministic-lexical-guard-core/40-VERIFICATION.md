---
phase: 40-deterministic-lexical-guard-core
verified: 2026-12-03T18:14:00Z
status: passed
score: 4/4 must-haves verified
covered_files:
  - ".planning/phases/40-deterministic-lexical-guard-core/40-01-PLAN.md"
  - ".planning/phases/40-deterministic-lexical-guard-core/40-01-SUMMARY.md"
  - ".planning/phases/40-deterministic-lexical-guard-core/40-02-PLAN.md"
  - ".planning/phases/40-deterministic-lexical-guard-core/40-02-SUMMARY.md"
  - ".planning/phases/40-deterministic-lexical-guard-core/40-03-PLAN.md"
  - ".planning/phases/40-deterministic-lexical-guard-core/40-03-SUMMARY.md"
  - "xenobot/utils/lexguard/bench_test.go"
  - "xenobot/utils/lexguard/corpus_test.go"
  - "xenobot/utils/lexguard/guard.go"
  - "xenobot/utils/lexguard/guard_test.go"
  - "xenobot/utils/lexguard/leaf_test.go"
  - "xenobot/utils/lexguard/lexicon_data.go"
  - "xenobot/utils/lexguard/matcher.go"
  - "xenobot/utils/lexguard/normalize.go"
  - "xenobot/utils/lexguard/types.go"
covered_digest: "v4:sha256:ead7928a5263fdfd684cc7d7bde8fcdffbae7312ab0717ec6371d737627d9e86"
behavior_unverified: 0
overrides_applied: 0
re_verification:
  previous_status: gaps_found
  previous_score: 3/4
  gaps_closed:
    - "Added canonical Section 2 entries \"жити по поняттях\" (lexicon_data.go:722) and \"положенець\" (+ inflections \"положенця\", \"положенців\" at lexicon_data.go:565), added regression cases in guard_test.go:405-406, and formatted normalize.go:16 via gofmt (commit 0e304afe)."
  gaps_remaining: []
  regressions: []
---

# Phase 40: Deterministic Lexical Guard Core Verification Report

**Phase Goal:** Every downstream Xenobot-72 package can check text deterministically in-process against all 12 forbidden vocabulary categories with zero false positives on shipped bot prose or safe Scunthorpe words.
**Verified:** 2026-12-03T18:14:00Z
**Status:** passed
**Re-verification:** Yes — after gap closure (`0e304afe`)

## Goal Achievement

### Observable Truths (ROADMAP Success Criteria)

| # | Truth | Status | Evidence |
| --- | --- | --- | --- |
| 1 | `xenobot/utils/lexguard` compiles as a pure leaf package importing only Go stdlib, `golang.org/x/text`, and `github.com/cloudflare/ahocorasick` (enforced by `leaf_test.go`), encoding 100% of all 12 categories and entries from `.planning/notes/v1.5-forbidden-lexicon.md` with no truncated or dropped entries. | ✓ VERIFIED | Leaf isolation passes (`TestLexguardPackageIsLeaf` PASS under `-tags testtools -race`). Gap-closure commit `0e304afe` added `"положенець"` (with `"положенця"`, `"положенців"`) at `lexicon_data.go:565` and `"жити по поняттях"` at `lexicon_data.go:722`, plus regression cases `TestAll12Categories/cat2_polozhenets_uk` (`guard_test.go:405`) and `TestAll12Categories/cat2_zhyty_po_ponyattyakh` (`guard_test.go:406`), both passing under `-tags testtools -race`. |
| 2 | `lexguard` normalizes invisible, bidi, and zero-width runes, applies NFKC and combining-mark stripping, coalesces spaced or punctuated obfuscations (`х у й`, `п.и.з.д.а`), folds script-scoped Cyrillic↔Latin homoglyphs and leetspeak (`x0й`, `п1зда`, `eб4ть`), and detects partially censored tokens (`х*й`, `п*зда`, `єб*ть`). | ✓ VERIFIED | Regression-verified under `-tags testtools -race`: `TestPreprocessHTMLURLAndMentions`, `TestUnicodeCanonicalizationAndClusterSafeMn`, `TestMultiViewNormalizerAndAntiBypass`, `TestMaskedAndLeetspeakTokens`, and `TestMultilingualAdversarialCorpus` all PASS; `gofmt -l xenobot/utils/lexguard/` is clean after formatting `normalize.go:16`. |
| 3 | Tiered matching (`ahocorasick.Contains` fast path, small linear-time RE2 masked set, and strict Unicode word boundaries for short abbreviations like `хз`, `бл`, `ор`, `нах`, `сук`) enforces a safe-word allowlist that passes Section 12 neutral medical/anatomical/scientific terms and UK/RU/EN Scunthorpe collisions (`страхування`, `команда`, `художник`, `новинах`, `document`, `assume`) without false positives. | ✓ VERIFIED | Regression-verified under `-tags testtools -race`: `TestD01ContextSensitiveHomonyms`, `TestD02Section12MedicalSafeWords`, `TestD04TierBStrictWordBoundaries`, and `TestSection12AndScunthorpeCorpus` all PASS. |
| 4 | Automated golden tests under `-race` verify zero false positives across Xenobot-72's shipped prose (`persona.md`, `persona_uk.md`, `archive.md`, and all 8 `locales/*.yml`) and verified detection across a multilingual UK/RU/Surzhyk/EN adversarial corpus. | ✓ VERIFIED | `TestShippedProseZeroFalsePositives` (9.87s), `TestSection12AndScunthorpeCorpus`, `TestMultilingualAdversarialCorpus`, and `TestConcurrentCorpusRace` (13.23s) all PASS in `go test -tags testtools -race -v -count=1 ./xenobot/utils/lexguard/...` (14.587s total). |

**Score:** 4/4 truths verified (0 present, behavior-unverified)

### Advisory (New Scope, Unevidenced)

None

### Design Decisions Verification (`40-CONTEXT.md` `D-01`..`D-11`)

| Decision | Summary | Status | Evidence |
| --- | --- | --- | --- |
| `D-01` | ~35 context-dependent homonyms matched only in explicit Tier C collocations | ✓ VERIFIED | `tierCPhraseGroups` (`lexicon_data.go:712-876`); `TestD01ContextSensitiveHomonyms` passes |
| `D-02` | Section 12 neutral medical/anatomical/scientific terms allowed; vulgar derivatives/collocations blocked | ✓ VERIFIED | `safeWordsList` (`lexicon_data.go:921-933`); `TestD02Section12MedicalSafeWords` passes |
| `D-03` | Unambiguous insults blocked unconditionally across inflections/derivatives (Tier A) | ✓ VERIFIED | `tierAPrefixStems` + `tierALeftAnchoredRules` + `tierAUnanchoredRules` (`lexicon_data.go:24-533`) |
| `D-04` | Short 2–3 char abbreviations matched strictly on whole-word boundaries (Tier B) | ✓ VERIFIED | `tierBWordGroups` (`lexicon_data.go:540-710`); `TestD04TierBStrictWordBoundaries` passes |
| `D-05` | Polysemous everyday words on Tier C collocations; unambiguous slang on Tier A/B | ✓ VERIFIED | `тіло`, `кадр`, `малий`, `мала`, `дядя`, `масть`, `авторитет`, `стрілка`, `криша`, `злив`, `ratio`, `отвечаю`, `решала` scoped to `tierCPhraseGroups` |
| `D-06` | Soft euphemisms/slang blocked on word boundaries guarded by safe-word allowlist | ✓ VERIFIED | `блін`, `капець`, `піпець`, `фігня`, `фіг`, `нафіг`, `пофіг`, `рофл`, `крінж`, `імба`, `чел` + `safeWordsList`/`safePrefixes` |
| `D-07` | Explicit curated transliteration dictionary + Cyrillicized English; no blind Latin→Cyrillic folding | ✓ VERIFIED | `TestD07TransliterationsAndCyrillicizedEN` passes; `tierBWordGroups` lines 688–707 |
| `D-08` | Single-letter coalescing across spaces/dots/punctuation/emojis + repeated-letter collapse | ✓ VERIFIED | `TestMultiViewNormalizerAndAntiBypass` and `TestMultilingualAdversarialCorpus` pass |
| `D-09` | Strip Telegram HTML tags and raw URLs; check visible text and `@mentions` | ✓ VERIFIED | `TestPreprocessHTMLURLAndMentions` passes |
| `D-10` | `Check(text string) Result` returns zero-PII `{Blocked, Category, Tier}` | ✓ VERIFIED | `types.go:83-87`; `TestTracerCheckAndCheckAny` passes |
| `D-11` | Fast-fail on first match, zero-alloc clean path, unexported `inspectAll` diagnostic helper | ✓ VERIFIED | `BenchmarkCheckClean` (`10845 ns/op`, `0 B/op`, `0 allocs/op`) and `BenchmarkCheckCleanParallel` (`942.6 ns/op`, `0 B/op`, `0 allocs/op`) |

### Required Artifacts

| Artifact | Expected | Status | Details |
| --- | --- | --- | --- |
| `xenobot/utils/lexguard/types.go` | Exported `Category` (`0..12`), `Tier` (`0..3`), zero-PII `Result` | ✓ VERIFIED | 87 lines; imports nothing; `Result` has strictly `Blocked`, `Category`, `Tier` |
| `xenobot/utils/lexguard/normalize.go` | HTML/URL preprocessing, invisible/NFKC/cluster-safe `Mn` normalization, View A/B/C builders | ✓ VERIFIED | 1187 lines; `gofmt -l xenobot/utils/lexguard/` clean (`brailleBlank` alignment fixed at line 16 in `0e304afe`) |
| `xenobot/utils/lexguard/lexicon_data.go` | 100% 12-category canonical lexicon tables + masked RE2 + safeWords | ✓ VERIFIED | 1027 lines; Section 2 gap entries `"положенець"` (line 565) and `"жити по поняттях"` (line 722) present and compiled |
| `xenobot/utils/lexguard/matcher.go` | Immutable `init()`-compiled `masterAC`, `hardcoreAC`, `maskedRE2`, token-level `safeWords` verifier | ✓ VERIFIED | 257 lines; uses `Contains` then `MatchThreadSafe` |
| `xenobot/utils/lexguard/guard.go` | Public `Check`, `CheckAny`, unexported `inspectAll` | ✓ VERIFIED | 45 lines; scratch pool fast-fail path |
| `xenobot/utils/lexguard/leaf_test.go` | `go/parser` import-boundary guard (`//go:build testtools`) | ✓ VERIFIED | 53 lines; `TestLexguardPackageIsLeaf` passes under `-tags testtools` |
| `xenobot/utils/lexguard/guard_test.go` | API contract, zero-PII, HTML/URL/`@mention`, normalization, Category 1–12, Tier A/B/C unit tests | ✓ VERIFIED | 668 lines; includes `cat2 polozhenets uk` (line 405) and `cat2 zhyty po ponyattyakh` (line 406); all tests pass under `-tags testtools -race` |
| `xenobot/utils/lexguard/corpus_test.go` | Shipped-prose 11-file zero-FP golden suite, Section 12/Scunthorpe, adversarial corpus, `-race` (`//go:build testtools`) | ✓ VERIFIED | 537 lines; passes across all 11 shipped files + adversarial corpus under `-race` |
| `xenobot/utils/lexguard/bench_test.go` | Allocation and parallel throughput benchmarks | ✓ VERIFIED | 70 lines; 4 benchmarks pass with `-benchmem` |

### Key Link Verification

| From | To | Via | Status | Details |
| --- | --- | --- | --- | --- |
| `xenobot/utils/lexguard/guard.go` | `xenobot/utils/lexguard/normalize.go` | `Check` / `inspectAll` normalize input via `buildViewsWithScratch` / `buildViews` | ✓ WIRED | Verified and covered by `-race` tests |
| `xenobot/utils/lexguard/guard.go` | `xenobot/utils/lexguard/matcher.go` | `Check` / `inspectAll` evaluate views via `engine.matchViews` / `engine.inspectViews` | ✓ WIRED | Verified and covered by `-race` tests |
| `xenobot/utils/lexguard/matcher.go` | `github.com/cloudflare/ahocorasick` | `ahocorasick.NewStringMatcher`, `Contains`, `MatchThreadSafe` | ✓ WIRED | Verified and covered by `TestConcurrentCheckRace` / `TestConcurrentCorpusRace` |
| `xenobot/utils/lexguard/matcher.go` | `xenobot/utils/lexguard/lexicon_data.go` | `init()` compiles `buildLexiconRules`, `buildMaskedSpecs`, `buildSafeWords`, `safePrefixes` | ✓ WIRED | New Section 2 entries compiled and verified by `TestAll12Categories/cat2_polozhenets_uk` and `TestAll12Categories/cat2_zhyty_po_ponyattyakh` |
| `xenobot/utils/lexguard/matcher.go` | `xenobot/utils/lexguard/normalize.go` | `compileEngine` normalizes every rule pattern through `normalizePattern` | ✓ WIRED | Verified |
| `xenobot/utils/lexguard/corpus_test.go` | `xenobot/utils/xenopersona/{persona,persona_uk,archive}.md` | Direct `os.ReadFile` loop without importing `xenopersona` | ✓ WIRED | Verified (`TestShippedProseZeroFalsePositives` PASS) |
| `xenobot/utils/lexguard/corpus_test.go` | `locales/*.yml` | `yaml.Unmarshal` recursive walk over all 8 shipped locale files | ✓ WIRED | Verified (`TestShippedProseZeroFalsePositives` PASS) |

### Data-Flow Trace (Level 4)

Not applicable — `xenobot/utils/lexguard` is a pure in-process deterministic string-classification leaf package with no database queries, network fetches, or UI rendering.

### Behavioral Spot-Checks

| Behavior | Command | Result | Status |
| --- | --- | --- | --- |
| Full-repo `CGO_ENABLED=0` compile | `CGO_ENABLED=0 go build ./...` | Exited `0` | ✓ PASS |
| All tests with leaf guard + race detector | `go test -tags testtools -race -v -count=1 ./xenobot/utils/lexguard/...` | `PASS` in `14.587s` (including `TestLexguardPackageIsLeaf`, `TestAll12Categories/cat2_polozhenets_uk`, `TestAll12Categories/cat2_zhyty_po_ponyattyakh`, `TestShippedProseZeroFalsePositives`, `TestConcurrentCorpusRace`) | ✓ PASS |
| Default-tag tests with race detector | `go test -race -count=1 ./xenobot/utils/lexguard/...` | `PASS` in `1.472s` | ✓ PASS |
| Clean-path zero-alloc & parallel benchmarks | `go test -bench=. -benchmem -benchtime=100ms ./xenobot/utils/lexguard/...` | `BenchmarkCheckClean`: `10845 ns/op`, `0 B/op`, `0 allocs/op`; `BenchmarkCheckLongBrief`: `98254 ns/op`, `12 B/op`, `0 allocs/op`; `BenchmarkCheckObfuscated`: `2424 ns/op`, `246 B/op`, `10 allocs/op`; `BenchmarkCheckCleanParallel`: `942.6 ns/op`, `0 B/op`, `0 allocs/op` | ✓ PASS |
| `go vet` | `go vet -tags testtools ./xenobot/utils/lexguard/...` | Exited `0` | ✓ PASS |
| Lint (`godox`, `gocyclo`, `dupl`) | `~/go/bin/golangci-lint run --default=none --enable=godox,gocyclo,dupl ./xenobot/utils/lexguard/...` | `0 issues.` | ✓ PASS |
| Formatting check | `gofmt -l xenobot/utils/lexguard/` | Clean (empty output) | ✓ PASS |
| Debt marker scan | `grep -rn -E "TBD\|FIXME\|XXX\|TODO\|HACK\|PLACEHOLDER" xenobot/utils/lexguard/` | `0` matches | ✓ PASS |

### Requirements Coverage

| Requirement | Source Plan | Description | Status | Evidence |
| --- | --- | --- | --- | --- |
| `LEX-01` | `40-01`, `40-02` | Pure leaf package encoding 100% of all 12 categories from `.planning/notes/v1.5-forbidden-lexicon.md` with no truncated or dropped entries | ✓ SATISFIED | `TestLexguardPackageIsLeaf` PASS; missing Section 2 entries (`"жити по поняттях"`, `"положенець"`) added in `0e304afe` and verified by `TestAll12Categories` |
| `LEX-02` | `40-01`, `40-02` | Invisible/bidi/NFKC/cluster-safe `Mn` normalization, spaced/punctuated coalescing, homoglyph/leetspeak folding, masked token detection | ✓ SATISFIED | `normalize.go` + `matcher.go` + `guard_test.go` + `corpus_test.go` verified under `-race`; `gofmt -l` clean |
| `LEX-03` | `40-02`, `40-03` | Tiered matching (`Contains` fast path, RE2 masked set, strict Tier B boundaries) + Section 12 medical & Scunthorpe allowlist | ✓ SATISFIED | `matcher.go` + `lexicon_data.go` + `TestD01*`, `TestD02*`, `TestD04*`, `TestSection12AndScunthorpeCorpus` verified under `-race` |
| `LEX-04` | `40-03` | Automated golden tests under `-race` proving 0 FP on 11 shipped prose files and multilingual adversarial detection | ✓ SATISFIED | `TestShippedProseZeroFalsePositives`, `TestMultilingualAdversarialCorpus`, `TestConcurrentCorpusRace` pass under `-race` |

### Anti-Patterns Found

None — all prior blockers (`жити по поняттях`, `положенець`) and formatting warning (`normalize.go:16`) resolved in `0e304afe`; debt marker scan and `golangci-lint` (`godox`, `gocyclo`, `dupl`) returned 0 issues.

### Human Verification Required

None — all Phase 40 criteria are deterministic, in-process Go behaviors verifiable programmatically.

### Gaps Summary

No gaps remain. Gap-closure commit `0e304afe` closed both missing Section 2 entries (`"жити по поняттях"` and `"положенець"`), added regression coverage in `xenobot/utils/lexguard/guard_test.go`, and formatted `xenobot/utils/lexguard/normalize.go` so `gofmt -l xenobot/utils/lexguard/` is clean. All 4/4 ROADMAP Success Criteria and all `LEX-01`..`LEX-04` requirements pass under `CGO_ENABLED=0 go build ./...`, `go test -tags testtools -race -count=1 ./xenobot/utils/lexguard/...`, `go vet -tags testtools ./xenobot/utils/lexguard/...`, and `~/go/bin/golangci-lint run --default=none --enable=godox,gocyclo,dupl ./xenobot/utils/lexguard/...`.

---

_Verified: 2026-12-03T18:14:00Z_
_Verifier: the agent (gsd-verifier)_
