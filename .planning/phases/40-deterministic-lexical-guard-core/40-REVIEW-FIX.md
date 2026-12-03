---
phase: 40-deterministic-lexical-guard-core
fixed_at: 2026-12-03T18:06:48Z
review_path: .planning/phases/40-deterministic-lexical-guard-core/40-REVIEW.md
iteration: 1
findings_in_scope: 11
fixed: 11
skipped: 0
status: all_fixed
---

# Phase 40: Code Review Fix Report

**Fixed at:** 2026-12-03T18:06:48Z
**Source review:** `.planning/phases/40-deterministic-lexical-guard-core/40-REVIEW.md`
**Iteration:** 1
**Verification environment:** Main checkout (`/Users/denyspetrenko/Xenobot-72-fresh`, `workflow.use_worktrees: false`)

**Summary:**
- Findings in scope: 11 (`CR-01`–`CR-04`, `WR-01`–`WR-05`, `IN-01`–`IN-02`)
- Fixed: 11
- Skipped: 0

## Fixed Issues

### CR-01: `!`, `$`, and `@` in `isTokenRune` fuse adjacent words and bypass word-boundary/left-anchored matching

**Files modified:** `xenobot/utils/lexguard/normalize.go`
**Commit:** `9fee7def`
**Applied fix:** Updated `appendFoldedSegment` and `extractSuspiciousTokens` (`appendSplitSuspiciousParts`) to emit sub-tokens split on `!`, `$`, and `@` whenever a segment contains two or more alphanumeric/trimmed parts alongside the leetspeak-folded token, preventing word fusion (`"Ой!Блять"`, `"ти!дебіл"`, `"oh!shit"`, `"привіт@хуй"`) without breaking `@ask`/`@sshole`/`f@ck`.

### CR-02: `collectViewBTokens` misses spaced leetspeak (`"п 1 з д а"`, `"x 0 й"`, `"s h 1 t"`) and spaced masking (`"х * й"`, `"п * з д а"`, `"f * c k"`)

**Files modified:** `xenobot/utils/lexguard/normalize.go`
**Commit:** `3797b03c`
**Applied fix:** Replaced `singleLetterField` with `singleAlnumField` (accepting bare single digits alongside single letters) and tracked a parallel spaced-mask run (`isMaskRunField`) in `collectViewBTokens` so spaced leetspeak coalesces into `viewB` and spaced masked tokens coalesce into `suspicious` when `hasAnyLetter` holds, leaving ordinary numbers (`"2 0 2 6"`, `"1.2.3"`) untouched.

### CR-03: Scunthorpe false positives on ordinary Russian, Ukrainian, and English words (`"без страха"`, `"Себастьян"`, `"вебархів"`, `"всё кончено"`, `"Scunthorpe's"`)

**Files modified:** `xenobot/utils/lexguard/lexicon_data.go`
**Commit:** `558c7a13`
**Applied fix:** Added `skipPrefixes: []string{"с", "в"}` on `еба`, `траха`, and `трахну` in `tierAPrefixStems` (eliminating `" страха"`, `" себа"`, `" веба"` while preserving `" съеб"`/`" въеб"`), replaced `" кончен"` with explicit insult inflections (keeping `"кончене"`/`"кончений"` blocked and `"всё кончено"` allowed), added whole-word Tier B `"конча"`, and added `"scunthorpe"` to `safePrefixes`.

### CR-04: Missing core Russian & Ukrainian variants of Category 1, 4, 5, and 7 entries (`хуе*`/`хуё*`, `єбе`/`ебёт`, `дебил`, `идиот`, `в жопе`, `кринж`)

**Files modified:** `xenobot/utils/lexguard/lexicon_data.go`
**Commit:** `2eb31892`
**Applied fix:** Added `{stem: "хуе"}` and `{stem: "дебил"}` to `tierAPrefixStems`, and added `" єбе"`, `" ебе"`, `" идиот"`, `" имбецил"`, `" олигофрен"`, `" жопе"`, `" писюн"`, `" письк"`, `" пиписьк"`, `" писечк"`, and `" кринж"` to `tierALeftAnchoredRules`.

### WR-01: `@`-prefixed masked tokens (`"@f*ck"`, `"@х*й"`) and several masked forms bypass `maskedPatternStrings`, while `sl0t` collides on `0`

**Files modified:** `xenobot/utils/lexguard/matcher.go`, `xenobot/utils/lexguard/lexicon_data.go`
**Commit:** `4d6f448e`
**Applied fix:** Stripped leading `@` (`strings.TrimLeft(tok, "@")`) in masked-token matching, added masked patterns for `x0y`, `пиз*а`, `су*а`, `е*ать`, `f***ing`, and `f*ckers`, and excluded `'0'` from the `sl*t` character class (`[*_#@$!?.1-9-]`).

### WR-02: Unicode enclosing combining marks (`unicode.Me`, e.g., `U+20DD`) bypass `dropInvisible`/`stripCombiningMn`

**Files modified:** `xenobot/utils/lexguard/normalize.go`
**Commit:** `f29828de`
**Applied fix:** Added `unicode.Is(unicode.Me, r)` to the dropped-rune branch in `dropInvisible`.

### WR-04: Structural duplication between `match*` and `inspect*` paths in `matcher.go`

**Files modified:** `xenobot/utils/lexguard/matcher.go`
**Commit:** `20243f99`
**Applied fix:** Consolidated `matchViews`/`inspectViews`, `matchBuffer`/`inspectBuffer`, and `matchMaskedTokens`/`inspectMaskedTokens` into shared `evalViews`, `scanBuffer`, and `scanMaskedTokens` helpers parameterized by `collectAll bool`.

### WR-03: `D-11` zero-allocation clean-text target not met

**Files modified:** `xenobot/utils/lexguard/normalize.go`, `xenobot/utils/lexguard/guard.go`, `xenobot/utils/lexguard/matcher.go`
**Commit:** `4ee4aed2`
**Applied fix:** Added a capacity-bounded `sync.Pool` scratch buffer (`checkScratch`) in `Check`, zero-alloc pre-scans for combining marks (`hasStrippableMarks`), intra-chunk coalescing (`needsCoalesceIntraChunkBytes`), and repeated-letter runs (`hasRepeatedLetterRunBytes`), lazy `viewB` materialization, and `bytes.HasPrefix` on precomputed `safePrefixBytes`. Clean-text benchmarks improved from `4,288 B/op` (`99 allocs/op`) to `0 B/op` (`0 allocs/op`) on `BenchmarkCheckClean` / `BenchmarkCheckCleanParallel` and from `41,992 B/op` (`837 allocs/op`) to `14 B/op` (`0 allocs/op`) on `BenchmarkCheckLongBrief`.

### WR-05: Missing Category 8/10/11 inflections and transliterations (`shitting`, `shitter`, `shitstorm`, `trannies`, `нахрен`, `похрен`, `гомик`, `xui`/`xyi`)

**Files modified:** `xenobot/utils/lexguard/lexicon_data.go`
**Commit:** `86b5cb36`
**Applied fix:** Added `" shitt"`, `" shitstorm"`, `" гомик"`, and `" trannies"` to `tierALeftAnchoredRules`, and added `"херней"`, `"херне"`, `"херни"`, `"херню"`, `"нахрен"`, `"похрен"`, `"xui"`, `"xyi"`, and `"xuy"` to `tierBWordGroups`.

### IN-01: Self-closing `<br/>` without whitespace is not matched by `telegramBlockHTMLRe`

**Files modified:** `xenobot/utils/lexguard/normalize.go`
**Commit:** `1ca11e48`
**Applied fix:** Updated `telegramBlockHTMLRe` to `(?i)</?(?:pre|blockquote|p|br|div)(?:\s[^>]*)?/?>`.

### IN-02: Missing regression tests for Russian `ё->е`/`и` forms, spaced leetspeak, `!`-joined tokens, and `"без страха"`/`"всё кончено"`

**Files modified:** `xenobot/utils/lexguard/guard_test.go`, `xenobot/utils/lexguard/corpus_test.go`
**Commit:** `7c0e3e39`
**Applied fix:** Added unit and corpus regression tests covering all `CR-01`–`CR-04`, `WR-01`–`WR-05`, and `IN-01` cases while preserving zero false positives across all 11 shipped prose files (`TestShippedProseZeroFalsePositives`).

## Verification

Ran in main checkout (`/Users/denyspetrenko/Xenobot-72-fresh`) after the final code/test edit:
- `CGO_ENABLED=0 go build ./...` — exited 0
- `go test -tags testtools -race -v -count=1 ./xenobot/utils/lexguard/...` — `PASS` (`14.725s`, `TestShippedProseZeroFalsePositives` `PASS` across all 11 files)
- `go test -bench=. -benchmem -benchtime=100ms ./xenobot/utils/lexguard/...` — `PASS` (`BenchmarkCheckClean`: `10571 ns/op`, `0 B/op`, `0 allocs/op`; `BenchmarkCheckLongBrief`: `100135 ns/op`, `14 B/op`, `0 allocs/op`; `BenchmarkCheckObfuscated`: `2431 ns/op`, `246 B/op`, `10 allocs/op`; `BenchmarkCheckCleanParallel`: `958.4 ns/op`, `0 B/op`, `0 allocs/op`)
- `go vet -tags testtools ./xenobot/utils/lexguard/...` — exited 0
- `~/go/bin/golangci-lint run --default=none --enable=godox,gocyclo,dupl ./xenobot/utils/lexguard/...` — `0 issues.`

---

_Fixed: 2026-12-03T18:06:48Z_
_Fixer: the agent (gsd-code-fixer)_
_Iteration: 1_
