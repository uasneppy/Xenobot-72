---
phase: 40-deterministic-lexical-guard-core
reviewed: 2026-12-03T15:50:22Z
depth: deep
files_reviewed: 9
files_reviewed_list:
  - xenobot/utils/lexguard/types.go
  - xenobot/utils/lexguard/normalize.go
  - xenobot/utils/lexguard/lexicon_data.go
  - xenobot/utils/lexguard/matcher.go
  - xenobot/utils/lexguard/guard.go
  - xenobot/utils/lexguard/leaf_test.go
  - xenobot/utils/lexguard/guard_test.go
  - xenobot/utils/lexguard/corpus_test.go
  - xenobot/utils/lexguard/bench_test.go
findings:
  critical: 4
  warning: 5
  info: 2
  total: 11
  necessity: 0
status: fixed
---

# Phase 40: Code Review Report

**Reviewed:** 2026-12-03T15:50:22Z
**Depth:** deep
**Files Reviewed:** 9
**Status:** fixed (see [40-REVIEW-FIX.md](./40-REVIEW-FIX.md))

## Summary

Reviewed the Phase 40 standalone leaf package `xenobot/utils/lexguard` (`types.go`, `normalize.go`, `lexicon_data.go`, `matcher.go`, `guard.go`, `leaf_test.go`, `guard_test.go`, `corpus_test.go`, `bench_test.go`) against `40-CONTEXT.md` (`D-01`..`D-11`), `.planning/notes/v1.5-forbidden-lexicon.md` (Categories 1–12, Section 11 bypass rules, Section 12 medical exceptions), `.planning/REQUIREMENTS.md` (`LEX-01`..`LEX-04`), and `AGENTS.md`.

**Verified strengths:**
- **Leaf isolation (`LEX-01`):** `TestLexguardPackageIsLeaf` and manual inspection confirm zero imports outside Go stdlib, `golang.org/x/text`, and `github.com/cloudflare/ahocorasick` (no `xenobot/config`, `xenobot/db`, or logging packages).
- **Concurrency & `-race` safety:** `go test -tags testtools -race -v -count=1 ./xenobot/utils/lexguard/...` and `go vet -tags testtools ./xenobot/utils/lexguard/...` pass. `matcherEngine` is immutable after `init()`, `matcher.go` uses `(*ahocorasick.Matcher).Contains` (verified read-only/zero-alloc) and `MatchThreadSafe` (atomic counter + `sync.Pool`), and never calls `(*Matcher).Match`.
- **Zero-PII `Result` contract (`D-10`):** `Result{Blocked, Category, Tier}` excludes raw input, normalized text, and matched substrings, and covers Categories `1..12` and Tiers `1..3`.
- **Lint (`godox`, `gocyclo`, `dupl`):** Running `golangci-lint v2.11.4` with `--default=none --enable=godox,gocyclo,dupl` reports `0` issues (full `golangci-lint run` fails on `typecheck` in this environment because `golangci-lint v2.11.4` cannot decode `go1.27.0` stdlib export data version 4).
- **Necessity check:** All `safeWordsList` / `safePrefixes` entries are explicitly required as defense-in-depth by `LEX-03`, `D-02`, and `D-06` (`0` necessity findings).

**Key defects found (4 Critical, 5 Warning, 2 Info):**
1. `isTokenRune` includes `'!'`, `'$'`, and `'@'`, fusing adjacent words without whitespace (`"Ой!Блять"`, `"ти!дебіл"`, `"oh!shit"`, `"ти!чмо"`, `"привіт!хуй"`, `"привіт@хуй"`) and bypassing all left-anchored Tier A, Tier B, and Tier C rules.
2. `collectViewBTokens` rejects single digits (`"п 1 з д а"`, `"x 0 й"`, `"s h 1 t"`) and drops spaced censor characters (`"х * й"`, `"п * з д а"`, `"f * c k"`), causing spaced leetspeak and spaced masking to bypass `lexguard`.
3. Productive prefix expansion and unanchored stems create guaranteed Scunthorpe false positives on ordinary words (`"без страха"`, `"от страха"`, `"Себастьян"`, `"вебархів"`, `"всё кончено"`, `"Scunthorpe's"`).
4. High-frequency Russian/Ukrainian variants from Categories 1, 4, 5, and 7 (`хуе*`/`хуё*`, `єбе`/`ебёт`, `дебил`, `идиот`, `имбецил`, `олигофрен`, `в жопе`, `кринж`) are missing from `lexicon_data.go`.

## Narrative Findings (AI reviewer)

### Critical Issues

### CR-01: `!`, `$`, and `@` in `isTokenRune` fuse adjacent words and bypass word-boundary/left-anchored matching

**File:** `xenobot/utils/lexguard/normalize.go:310-374`
**Issue:** `isTokenRune` treats `'@'`, `'$'`, and `'!'` as word-internal runes alongside letters and digits (`normalize.go:311`). When a message lacks whitespace after `'!'`, `'$'`, or `'@'` (e.g., `"Ой!Блять"`, `"ти!дебіл"`, `"oh!shit"`, `"ти!чмо"`, `"привіт!хуй"`, `"ти$дебіл"`, `"привіт@хуй"`), `collectViewATokens` produces a single fused segment. `appendFoldedSegment` only trims leading/trailing `'!'` (`normalize.go:336`), leaving internal `'!'`/`'$'`/`'@'` inside the token (producing `" ой!блять "`, `" ти!дебіл "`, `" ohishit "`, `" ти!чмо "`). Because `coalesceIntraChunk` only merges 1-rune parts and every regex in `maskedPatternStrings` is `^`-anchored, all left-anchored Tier A stems, Tier B whole words, and Tier C collocations fail to match.
**Fix:** In `appendFoldedSegment` / `collectViewATokens`, when a segment contains `'!'`, `'$'`, or `'@'` between multi-letter runs (or unconditionally alongside the leetspeak-folded token), also emit the sub-tokens split on `'!'`, `'$'`, and `'@'`:
```go
func appendFoldedSegment(tokens []string, seg string) []string {
	seg = strings.Trim(seg, "!")
	if seg == "" {
		return tokens
	}
	if strings.IndexByte(seg, '@') >= 0 {
		tokens = appendAtTokens(tokens, seg)
	} else {
		tokens = appendFoldedPair(tokens, seg)
	}
	if strings.ContainsAny(seg, "!$@") {
		for _, part := range splitAlnumParts(seg) {
			tokens = appendFoldedPair(tokens, part)
		}
	}
	return tokens
}
```
(Guard `splitAlnumParts` emission so `shouldEmitAtAsA` still handles `@sshole`/`f@ck`, and `viewA` does not fuse adjacent tokens when splitting; e.g., emit split parts only when at least two parts have `RuneCount >= 2`, or check split tokens separately.)

### CR-02: `collectViewBTokens` misses spaced leetspeak (`"п 1 з д а"`, `"x 0 й"`, `"s h 1 t"`) and spaced masking (`"х * й"`, `"п * з д а"`, `"f * c k"`)

**File:** `xenobot/utils/lexguard/normalize.go:513-586`
**Issue:**
1. `singleLetterField` (`normalize.go:553-568`) explicitly rejects digits (`!unicode.IsLetter(r)`), while `isSeparatorOnlyField` (`normalize.go:578-585`) returns `false` for digits. Consequently, a spaced digit-leetspeak character (`"1"`, `"0"`, `"4"`) breaks `singleRun` before it reaches length 3 (`"п 1 з д а"` splits into `"п"`, `"1"`, `"зда"`; `"x 0 й"` splits into `"x"`, `"0"`, `"й"`; `"s h 1 t"` splits into `"s"`, `"h"`, `"1"`, `"t"`), bypassing `viewB`, `viewA`, and `suspicious`.
2. `collectViewBTokens` skips `isSeparatorOnlyField` tokens when `len(singleRun) > 0` (`normalize.go:537-539`), discarding spaced mask symbols (`"*"`, `"#"`, etc.). As a result, `"х * й"` leaves `len(singleRun) == 2 < 3` (not coalesced), `"п * з д а"` coalesces to `"пзда"` (missing `"пизд"`/`"пізд"`), and `"f * c k"` coalesces to `"fck"` (missing `"fuck"`), while `extractSuspiciousTokens` sees only isolated 1-rune fields and never invokes `maskedPatternStrings`.
**Fix:** Track a separate spaced-obfuscation run in `collectViewBTokens` that includes 1-rune letters, 1-rune digits (when adjacent to letters and containing at least one letter in the run), and 1-rune mask symbols (`*`, `#`, `$`, `!`, `?`, `@`), preserving a raw masked candidate for `suspicious` when mask symbols are present and a leetspeak-folded candidate for `viewB` when digits/letters are present.

### CR-03: Scunthorpe false positives on ordinary Russian, Ukrainian, and English words (`"без страха"`, `"Себастьян"`, `"вебархів"`, `"всё кончено"`, `"Scunthorpe's"`)

**File:** `xenobot/utils/lexguard/lexicon_data.go:15,29,41,83,468,901,921-927`
**Issue:**
1. `tierAPrefixes` (`"с"`) × `tierAPrefixStems` (`"траха"`) produces `" страха"` (`lexicon_data.go:15, 41`), blocking ordinary Russian genitive singular of *fear* (`"без страха"`, `"от страха"`, `"чувство страха"`), because `safeWordsList` only contains `"страхування"` and `safePrefixes` only contains `"страхув"`.
2. `tierAPrefixes` (`"с"`, `"в"`) × `tierAPrefixStems` (`"еба"`) produces `" себа"` (blocking `"Себастьян"`, `"Себастиан"`) and `" веба"` (blocking `веб-` compounds like `"вебархів"`, `"вебаналітика"`, `"вебадрес"`).
3. `tierALeftAnchoredRules` line 468 (`{Pattern: " кончен", Category: CategoryAggressivePhrases, Tier: TierA}`, no trailing space) blocks ordinary Russian `"всё кончено"`, `"дело кончено"`, `"время кончено"` ("it is finished/over").
4. `tierAUnanchoredRules` line 83 (`"cunt"`, `SafeCheck: true`) blocks `"Scunthorpe's"` because `elideIntraWordApostrophes` turns it into `"scunthorpes"`, while `safeWordsList` (`lexicon_data.go:901`) only has exact `"scunthorpe"` and `safePrefixes` (`lexicon_data.go:921-927`) omits `"scunthorpe"`.
**Fix:**
```go
// 1. Remove `" страха"` / `" себа"` / `" веба"` false-positive expansions (do not apply
// single-letter "с"/"в" prefixes to "траха"/"еба", or add `"страха"`, `"себаст"`, `"веба"` to safeWords/safePrefixes).
// 2. Replace unanchored-right `" кончен"` at lexicon_data.go:468 with explicit insult forms:
{Pattern: " кончений", Category: CategoryAggressivePhrases, Tier: TierA},
{Pattern: " кончене", Category: CategoryAggressivePhrases, Tier: TierA},
{Pattern: " кончена", Category: CategoryAggressivePhrases, Tier: TierA},
{Pattern: " кончені", Category: CategoryAggressivePhrases, Tier: TierA},
{Pattern: " конченого", Category: CategoryAggressivePhrases, Tier: TierA},
{Pattern: " конченому", Category: CategoryAggressivePhrases, Tier: TierA},
{Pattern: " конченим", Category: CategoryAggressivePhrases, Tier: TierA},
{Pattern: " конченый", Category: CategoryAggressivePhrases, Tier: TierA},
{Pattern: " конченая", Category: CategoryAggressivePhrases, Tier: TierA},
{Pattern: " конченые", Category: CategoryAggressivePhrases, Tier: TierA},
// 3. Add "scunthorpe" to safePrefixes (lexicon_data.go:921).
```

### CR-04: Missing core Russian & Ukrainian variants of Category 1, 4, 5, and 7 entries (`хуе*`/`хуё*`, `єбе`/`ебёт`, `дебил`, `идиот`, `в жопе`, `кринж`)

**File:** `xenobot/utils/lexguard/lexicon_data.go:22-26,38,89-103,221-226,300-315,386`
**Issue:** Section 11 of `.planning/notes/v1.5-forbidden-lexicon.md` requires coverage across Ukrainian, Russian, English, and Surzhyk variants, and `lowerAndFoldYo` (`normalize.go:117`) folds `ё` to `е`. However, several core Russian/Ukrainian forms are missing and return `Blocked: false`:
- **Category 1 (`хуе*` / `хуё*`):** `tierAPrefixStems` (`lexicon_data.go:22-26`) has `хуй`, `хує`, `хуї`, `хуя`, `хую`, omitting `хуе` — so `охуенно`, `охуённо` (`-> охуенно`), `охуел`, `ахуенно`, `хуёвый` (`-> хуевый`), `хуёво` (`-> хуево`), `хуесос`, `хуета`, and `хуеплет` all bypass `lexguard`.
- **Category 1 (`єбе*` / `ебе*`):** `tierALeftAnchoredRules` (`lexicon_data.go:89-103`) includes `єбл/єбу/єбо/єбну/єбт` and `ебл/ебу/ебош/ебн/ебт`, omitting `єбе` and `ебе` — so `єбе`, `єбеш`, `ебёт` (`-> ебет`), `ебёшь`, and `ебётся` bypass `lexguard`.
- **Category 4 (`дебил`, `идиот`, `имбецил`, `олигофрен`):** Only Ukrainian/Surzhyk `дебіл`, `дибіл`, `ідіот`, `імбецил`, `олігофрен` are present (`lexicon_data.go:38, 221-226`); standard Russian `дебил`, `идиот`, `имбецил`, `олигофрен` bypass `lexguard`.
- **Category 5 (`жопе`, `писюн`/`писька`):** `lexicon_data.go:309-315` omits `" жопе"` (`"в жопе"`, `"по жопе"`), and lines 300-303 only include Ukrainian `і` (`пісюн`/`піська`).
- **Category 7 (`кринж`):** `lexicon_data.go:386` only has `" крінж"` (missing Russian `" кринж"`).
**Fix:** Add `{stem: "хуе", category: CategoryProfanity, safeCheck: true, hardcoreRepeat: true}` to `tierAPrefixStems`; add `" єбе"`, `" ебе"` (with `HardcoreRepeat: true`), `" дебил"`, `" идиот"`, `" имбецил"`, `" олигофрен"`, `" жопе"`, `" писюн"`, `" писька"`, and `" кринж"` to `tierALeftAnchoredRules` (plus safe-word guards if any edge case arises, e.g., `"ебеновый"` if needed).

---

### Warnings

### WR-01: `@`-prefixed masked tokens (`"@f*ck"`, `"@х*й"`) and several masked forms bypass `maskedPatternStrings`, while `sl0t` collides on `0`

**File:** `xenobot/utils/lexguard/lexicon_data.go:844-879`
**Issue:** All patterns in `maskedPatternStrings` are anchored with `^` without an optional `@?` prefix, so `@`-prefixed masked tokens such as `"@f*ck"`, `"@х*й"`, and `"@п*зда"` fail to match `maskedPatternStrings` (and split at `*` in `viewA`/`viewB`). In addition, common censoring placements such as `"пиз*а"`, `"су*а"`, `"е*ать"`, `"f***ing"`, `"f*ckers"`, and `"x0y"` are uncovered, whereas `^sl[*_#@$!?.0-9-]{1,2}t(?:s)?$` (`lexicon_data.go:878`) allows digits `0-9`, causing false positives on gaming/tech tokens like `"sl0t"` / `"sl0ts"`.
**Fix:** Strip a leading `@` from candidate tokens in `matchMaskedTokens` / `inspectMaskedTokens` (or allow `^@?`), add regexes for `пиз*а`, `су*а`, `[єеї]*ать`, `f*ckers`, and restrict the `sl_t` character class to exclude `'0'` (`[*_#@$!?.1-9-]`).

### WR-02: Unicode enclosing combining marks (`unicode.Me`, e.g., `U+20DD`) bypass `dropInvisible`/`stripCombiningMn`

**File:** `xenobot/utils/lexguard/normalize.go:84-95,133-191`
**Issue:** `dropInvisible` strips `Cc`, `Cf`, `Other_Default_Ignorable_Code_Point`, and `U+2800`, and `stripCombiningMn` strips `unicode.Mn`, leaving enclosing marks (`unicode.Me`, such as `U+20DD` combining enclosing circle) intact. Inserting one `U+20DD` inside a word (`"х\u20ddуй"`) splits `"х"` and `"уй"` in `viewA`, fails `coalesceIntraChunk` (because `"уй"` has length 2), and is excluded from `isSuspiciousToken`, bypassing `Check`.
**Fix:** Drop `unicode.Is(unicode.Me, r)` inside `dropInvisible` (`normalize.go:89-91`).

### WR-03: `D-11` zero-allocation clean-text target not met (`4,288 B/op`, `99 allocs/op` on 120B; `41,992 B/op`, `837 allocs/op` on 1.2KB)

**File:** `xenobot/utils/lexguard/normalize.go:260-291,513-680,721-733`
**Issue:** `40-CONTEXT.md` `D-11` specifies *"minimal latency and zero allocations on clean text"*, whereas `go test -bench=. -benchmem` measures `4,288 B/op` (`99 allocs/op`) on `BenchmarkCheckClean` and `41,992 B/op` (`837 allocs/op`) on `BenchmarkCheckLongBrief`. `buildViews` unconditionally builds all 5 normalized buffers (`viewA`, `viewB`, `viewC`, `viewCDouble`, `viewCHardcore`) and `suspicious` upfront: `collectViewBTokens` runs `strings.Fields` and allocates a `[]string` in `splitAlnumParts` for every word, `collapseRuns` allocates `make([]string, 0, len(tokens))` three times even when no character repeats `>= 2` times, and `extractSuspiciousTokens` calls `strings.Fields` a second time.
**Fix:** Guard `collapseRuns` with a zero-alloc pre-scan checking whether any token has a repeated-letter run `>= minRun`, short-circuit `splitAlnumParts` when a chunk has no non-alphanumeric byte, and/or evaluate `viewA` before lazily constructing secondary views (or reuse a `sync.Pool` scratch struct).

### WR-04: Structural duplication between `match*` and `inspect*` paths in `matcher.go`

**File:** `xenobot/utils/lexguard/matcher.go:98-220`
**Issue:** `matchViews` / `inspectViews`, `matchBuffer` / `inspectBuffer`, and `matchMaskedTokens` / `inspectMaskedTokens` duplicate the 6-stage view dispatch order, `Contains` -> `MatchThreadSafe` -> `SafeCheck` -> `hasUnsafeMatchingToken` logic, and masked-token matching loop. Any future view addition or `SafeCheck` change must be kept in sync manually across both paths.
**Fix:** Consolidate `matchBuffer`/`inspectBuffer` and `matchMaskedTokens`/`inspectMaskedTokens` into shared helpers taking a `fastFail bool` flag (or visitor callback) so `Check` and `inspectAll` share one traversal.

### WR-05: Missing Category 8/10/11 inflections and transliterations (`shitting`, `shitter`, `shitstorm`, `trannies`, `нахрен`, `похрен`, `гомик`, `xui`/`xyi`)

**File:** `xenobot/utils/lexguard/lexicon_data.go:441,465,629-638,652,655`
**Issue:** Several expected forms from Categories 8, 10, and 11 are missing: `"shitting"`, `"shitter"`, `"shitstorm"`, `"bullshitting"`, `"trannies"` (`"shit"` is exact Tier B; `" tranny"` misses `"trannies"`), Russian `"нахрен"` / `"похрен"` / `"херней"` / `"гомик"`, and pure-Latin `"xui"` / `"xyi"` / `"xuy"` (which `foldMixedToken` leaves un-folded because they contain no Cyrillic runes).
**Fix:** Add `" shitt"` (or `"shitting"`, `"shitter"`, `"shitstorm"`, `"bullshitting"`), `" trann"` / `"trannies"`, `" гомик"`, `"нахрен"`, `"похрен"`, `"херней"`, `"xui"`, `"xyi"`, `"xuy"` to `tierALeftAnchoredRules` / `tierBWordGroups`.

---

### Info

### IN-01: Self-closing `<br/>` without whitespace is not matched by `telegramBlockHTMLRe`

**File:** `xenobot/utils/lexguard/normalize.go:18`
**Issue:** `telegramBlockHTMLRe` uses `(?:\s[^>]*)?>`, so `<br/>` (without a space before `/`) is not stripped as a block tag and leaves a literal `"br"` token in `viewA`.
**Fix:** Update `telegramBlockHTMLRe` to allow an optional trailing slash: `` `(?i)</?(?:pre|blockquote|p|br|div)(?:\s[^>]*)?/?>` ``.

### IN-02: Missing regression tests for Russian `ё->е`/`и` forms, spaced leetspeak, `!`-joined tokens, and `"без страха"`/`"всё кончено"`

**File:** `xenobot/utils/lexguard/guard_test.go`, `xenobot/utils/lexguard/corpus_test.go`
**Issue:** Existing test suites pass under `-race`, but omit coverage for `"п 1 з д а"`, `"х * й"`, `"Ой!Блять"`, `"oh!shit"`, `"охуенно"`, `"ебёт"`, `"дебил"`, `"идиот"`, `"в жопе"`, and Scunthorpe cases `"без страха"`, `"Себастьян"`, `"вебархів"`, `"всё кончено"`, `"Scunthorpe's"`.
**Fix:** Add these adversarial and safe-corpus test cases alongside the fixes for `CR-01`..`CR-04`.

---

_Reviewed: 2026-12-03T15:50:22Z_
_Reviewer: the agent (gsd-code-reviewer)_
_Depth: deep_
