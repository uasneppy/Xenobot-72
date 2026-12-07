# Phase 40: Deterministic Lexical Guard Core - Research

**Researched:** 2026-12-03
**Domain:** Go 1.26 pure-leaf multilingual (UK / RU / Surzhyk / EN) deterministic lexical guard and anti-bypass normalizer (`xenobot/utils/lexguard`)
**Confidence:** HIGH

<user_constraints>
## User Constraints (from CONTEXT.md)

### Locked Decisions
- **D-01:** Context-dependent homonyms marked «як образа» / «у вульгарному контексті» / «у тюремному значенні» in `.planning/notes/v1.5-forbidden-lexicon.md` (~35 terms: *клоун, мавпа, тварина, свиня, курка, баран, осел, овоч, сміття, аутист, шизофренік, психопат, повія, проститутка, хрін, яйця, жопка, анус, сеча, блювота, півень, чорт, мужик, шкура, трап, фемка, NPC, pussy, retard*, etc.) are matched in Go `lexguard` **only in explicit offensive/vulgar collocations** (e.g., «ти клоун», «півень опущений», «на хрін», «іди в анус»); standalone neutral uses are governed by the system prompt (Phase 41).
- **D-02:** Neutral medical, anatomical, psychological, and scientific terms permitted by Section 12 (*анус, яєчка, сеча, блювота, шизофренія, аутизм, психопатія, дефекація, сперма, ерекція*) are allowed in `lexguard`'s safe-word allowlist; only vulgar/derogatory derivatives (*шизік, спермобак, блювотина*, etc.) and explicit offensive collocations are blocked in Go.
- **D-03:** Unambiguous insults with no neutral everyday meaning (*дебіл, ідіот, кретин, даун, урод, мразь, гнида, чмо, бидлан, лох, терпіла, жиробас*, etc.) are blocked unconditionally in Go across inflections and derivatives (Tier A).
- **D-04:** Short 2–3 character abbreviations (*хз, нх, бл, бля, нах, пох, сх, пнх, сук, ор, kys, stfu, gtfo, idgaf, fag, hoe*) are matched **only as standalone whole words on strict Unicode word boundaries (Tier B)** — zero substring hits inside ordinary words (*блок, схема, похід, сукня, новинах, організм*).
- **D-05:** Polysemous everyday words appearing in Categories 2/3/7 (*тіло, кадр, малий, мала, дядя, масть, авторитет, стрілка, криша, злив, ratio*) are placed on the phrase/collocation tier (Tier C, e.g., «фарту масті», «забити стрілку», «шо ти за тіп», «L ratio», «злився з розмови»), while unambiguous prison/gopnik jargon and toxic internet slang (*шконка, параша, мусора, пацан, братан, скуф, рофл, крінж, імба*) are blocked unconditionally on word boundaries.
- **D-06:** Soft euphemisms and internet slang from the canonical list (*блін, капець, піпець, фігня, фіг, нафіг, пофіг, рофл, крінж, імба, чел*) are blocked unconditionally in Go on word boundaries/inflections, guarded by the safe-word allowlist (preventing Scunthorpe collisions like *конфігурація* / *фігура* for *фіг*).
- **D-07:** Latin/Cyrillic transliteration defense (Section 11) uses an **explicit curated dictionary** of transliterated roots/forms (`hui/huy/khuy`, `pizd*`, `ebat/yebat`, `blyat/blyad`, `suka/cyka`, `pidor/pidar`, `mudak`, `nahuy/nakhuy`, `pohuy`, `govno`, `sraka`, `zhopa`, `dolboyob`, etc.) plus Cyrillicized English profanity (*фак, факап, факинг, шит, біч, ассхол*) — no blind whole-text Latin→Cyrillic conversion.
- **D-08:** De-obfuscation coalesces runs of single letters separated by spaces, dots, hyphens, punctuation, or emojis (`х у й`, `п.и.з.д.а`, `х🔥у🔥й`) AND runs an additional normalized view collapsing repeated letters (`хуууй`, `бляяять`) without corrupting normal words.
- **D-09:** `lexguard` strips/ignores Telegram HTML markup tags/attributes (`<b>`, `<code>`, `<a href="...">`) and raw URL paths/hashes (`https://...`) during matching to prevent false positives on URL tokens/attributes, while checking all visible text and `@mentions` in full.
- **D-10:** `lexguard.Check(text string) Result` returns a structured zero-PII `Result{Blocked bool, Category Category, Tier Tier}` (never including the matched substring or raw input text) so Phase 42 can record per-category (`1..12`) zero-PII metrics and craft targeted retry reminders. — **Reversibility:** `costly` — changing the exported `Result` signature later would require updating callers across `db/presence` (Phase 41) and `modules/chat_guard.go` (Phase 42).
- **D-11:** `lexguard.Check` fast-fails on the first matched violation for minimal latency and zero allocations on clean text; test/diagnostic code may expose a package-internal or test-only multi-hit inspection helper without slowing down the hot path.

### the agent's Discretion
- Internal data-structure layout (single vs per-tier `github.com/cloudflare/ahocorasick` DFAs, exact compiled RE2 count for masked forms, exact internal helper names, and benchmark suite structure) within the `leaf_test.go` import boundary (`stdlib` + `golang.org/x/text` + `github.com/cloudflare/ahocorasick`).

### Deferred Ideas (OUT OF SCOPE)
None — discussion stayed within phase scope.
</user_constraints>

<phase_requirements>
## Phase Requirements

| ID | Description | Research Support |
|----|-------------|------------------|
| **LEX-01** | Pure leaf package `xenobot/utils/lexguard` (only Go stdlib + `golang.org/x/text` + `github.com/cloudflare/ahocorasick`, verified by `leaf_test.go`) encodes 100% of all 12 categories from `.planning/notes/v1.5-forbidden-lexicon.md` with no truncated or dropped entries. | Leaf import guard (`TestLexguardPackageIsLeaf` modeled on `namecanon/leaf_test.go`), `Category` (`1..12`) + `Tier` (`A/B/C`) constants, full 1,044-entry audit mapping every canonical entry across Categories 1–11 into Tier A / Tier B / Tier C + Category 12 allowlist. |
| **LEX-02** | `lexguard` normalizer strips invisible/bidi/zero-width runes, applies NFKC and combining-mark stripping, coalesces spaced/punctuated obfuscations (`х у й`, `п.и.з.д.а`), folds script-scoped Cyrillic↔Latin homoglyphs and leetspeak (`x0й`, `п1зда`, `eб4ть`), and detects partially censored tokens (`х*й`, `п*зда`, `єб*ть`). | Multi-stage preprocessor (`stripHTMLAndURLs` → `dropInvisible` → `norm.NFKC` → `dropInvisible` → cluster-safe `Mn` stripping preserving `й`/`ї` → apostrophe elision → `ё→е`) + 3 complementary views (token-normalized script-scoped View A, single-letter coalesced View B, repeated-letter collapsed View C) + suspicious-token-gated RE2 masked patterns. |
| **LEX-03** | Tiered matcher (`ahocorasick.Contains` fast path, small compiled RE2 set for masked forms, strict Unicode word boundaries for short abbreviations like `хз`/`бл`/`ор`/`нах`/`сук`) enforces a safe-word allowlist covering Section 12 neutral medical/anatomical/scientific terms and UK/RU/EN Scunthorpe collisions (`страхування`, `команда`, `художник`, `новинах`, `document`, `assume`). | Two-stage matcher: Stage 1 uses read-only zero-alloc `(*Matcher).Contains` over space-padded views; Stage 2 (only on `<1%` hit) uses `MatchThreadSafe` + rule metadata + token-level safe-word verification. Left-anchored prefix+root expansion prevents `-хуй`/`-даун`/`-дебіл`/`-бля`/`-єб` false positives. |
| **LEX-04** | Automated golden test suite proves zero false positives across Xenobot-72's own shipped prose (`persona.md`, `persona_uk.md`, `archive.md`, and all 8 `locales/*.yml`) and verified detection across a multilingual UK/RU/Surzhyk/EN adversarial corpus under `-race`. | Corpus scan already discovered 4 critical real collisions (`мутити` in `persona_uk.md:42`, `отвечаю` in `locales/ru.yml:2938`, `suka` in `locales/id.yml:72`, `канібалізм`/`треба`/`потрібна`/`роблять` under naive NFD `Mn` stripping + substring stems). Golden test suite pins all 11 shipped files + adversarial UK/RU/Surzhyk/EN corpus + concurrency `-race` + benchmarks. |
</phase_requirements>

## Project Constraints (from AGENTS.md)

Extracted from `/Users/denyspetrenko/Xenobot-72-fresh/AGENTS.md` and `.golangci.yml`:
- **Go toolchain & build:** Module `github.com/uasneppy/Xenobot-72`, `go 1.26.0` in `go.mod` (`AGENTS.md:3`, `go.mod:1-3`). Must compile with `CGO_ENABLED=0 go build ./...` (`AGENTS.md:16`).
- **Pre-`main` `init()` isolation:** `xenobot/config` `init()` → `xenobot/db` `init()` connects to Postgres before `main()` (`AGENTS.md:21-22`). Pure leaf packages under `xenobot/utils/*` MUST NOT import `xenobot/config`, `xenobot/db`, `xenobot/modules`, or logging packages (`namecanon/leaf_test.go:14-16`), verified by a `//go:build testtools` `leaf_test.go` test.
- **Test & `-race` discipline:** Run `go test -tags testtools -race -count=1 ./xenobot/utils/lexguard/...` (`AGENTS.md:15`); keep tests fast and focused (`AGENTS.md:9`).
- **Linter rules (`.golangci.yml:9-21`):** `golangci-lint` v2 enables `godox` (no `TODO`/`FIXME` comments), `dupl` (`threshold: 100`), and `gocyclo` (`min-complexity: 20`; CI warns `> 15`). Keep functions small, table-driven, and split across focused files.
- **Zero-PII logs & values:** Never store or return raw user input or matched substrings in `lexguard.Result` (`D-10`, `AGENTS.md` zero-PII discipline).
- **Zero new dependencies:** Stay strictly on stdlib, `golang.org/x/text`, and `github.com/cloudflare/ahocorasick` already pinned in `go.mod` (`ROADMAP.md:103`).

## Summary

Phase 40 builds `xenobot/utils/lexguard` as a standalone, zero-DB, zero-config pure Go leaf package that deterministically detects all 12 categories of `.planning/notes/v1.5-forbidden-lexicon.md` and Section 11 bypass techniques without false-positiving on Xenobot-72's shipped multilingual prose or Section 12 medical/scientific terms. All dependencies (`golang.org/x/text v0.42.0` and `github.com/cloudflare/ahocorasick v0.0.0-20240916140611-054963ec9396`) are already pinned in `go.mod` (`[VERIFIED: go.mod:9,27]`), and `(*ahocorasick.Matcher).Contains` is confirmed read-only and zero-allocation (`[VERIFIED: go doc github.com/cloudflare/ahocorasick.Matcher.Contains]`).

A direct automated scan of Xenobot-72's 11 shipped prose files (`persona.md`, `persona_uk.md`, `archive.md`, and all 8 `locales/*.yml`) against all 1,044 lexicon entries uncovered four critical non-obvious collisions that dictate the matcher architecture:
1. **`мутити` (`persona_uk.md:42`) / `мути` (`locales/uk.yml`) / `мутит` (`locales/ru.yml`)**: Used in Xenobot-72's own moderation vocabulary ("to mute"), colliding with Category 2 prison slang *мутити* — requires placing *мутити*/*замутити* in Tier C collocations while keeping *мутка*/*мутний тип* in Tier B.
2. **`отвечаю` (`locales/ru.yml:2938,2942,2946,3386,3450`)**: Standard Russian verb ("I reply"), colliding with Category 3 *отвечаю* — requires placing *атвічаю* in Tier B and *отвечаю* exclusively in Tier C collocations (*за базар отвечаю*, *в натуре отвечаю*).
3. **`suka` (`locales/id.yml:72,1080,1081`)**: Everyday Indonesian verb ("like", `"Ya, saya tidak suka spam Anda"`), colliding with Category 11 Latin transliteration — requires keeping bare Latin `suka` in Tier C (*suka blyat*, *suka nahuy*), while Cyrillic `сука`, mixed-script `cуka`, and unambiguous `cyka`/`syka`/`suchka` stay in Tier B.
4. **NFD `Mn`-stripping & unanchored stem traps**: Naive `NFD` + `Remove(unicode.Mn)` turns Ukrainian `ї` → `і` and `й` → `и`, turning `їба` into `іба` (**`канібалізм`** in `persona_uk.md`) and `їбн` into `ібн` (**`потрібно`/`потрібна`** in `locales/uk.yml`), while unanchored stems collide with **`треба`** (`еба`), **`роблять`** (`блять`), **`рахує`** (`хує`), **`здебільшого`** (`дебіл`), **`локдаун`** (`даун`), **`відмахуйся`** (`хуй`), **`потрапить`** (`трап`), **`человек`** (`чел`), and **`канального`** (`анальн`). Preserving precomposed `й`/`ї` during combining-mark stripping and using **left-anchored prefix+root entries** (`" <prefix><root>"`) eliminates these collisions structurally.

**Primary recommendation:** Implement `xenobot/utils/lexguard` with a cluster-safe multi-view normalizer (HTML/URL strip keeping `@mentions`, invisible/NFKC/Zalgo strip preserving `й`/`ї`, script-scoped per-token homoglyph+leetspeak folding, single-letter coalescing, and repeated-letter collapse), a two-stage `ahocorasick.Contains` → `MatchThreadSafe` + safe-word verifier over Tier A/B/C space-padded patterns, and a suspicious-token-only RE2 masked/leetspeak scanner.

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| Raw text preprocessing (HTML/URL strip, `@mention` retention, invisible/bidi/NFKC/Zalgo normalization) | Leaf Package (`xenobot/utils/lexguard`) | — | Pure CPU string transformation; must live in a zero-DB/zero-config leaf so `db/presence` (Phase 41) and `modules` (Phases 41–42) share one canonical normalizer (`40-CONTEXT.md:9`). |
| Script-scoped homoglyph, leetspeak, separator-coalesced, and repeat-collapsed multi-view projection | Leaf Package (`xenobot/utils/lexguard`) | — | Ensures dictionary patterns (compiled at `init()`) and runtime inputs pass through identical canonicalization (`STACK.md:75`). |
| Tiered 12-category deterministic matching (`ahocorasick.Contains` fast path, RE2 masked patterns, safe-word allowlist) | Leaf Package (`xenobot/utils/lexguard`) | — | Pure in-memory DFA/RE2 lookup; zero network/DB/cache I/O; fast-fails with zero-PII `Result{Blocked, Category, Tier}` (`D-10`, `D-11`). |
| Context-sensitive standalone homonyms & nuanced intent | System Prompt (`xenopersona` / `chatprompt`, Phase 41) | Leaf Package (`lexguard` Tier C collocations) | Standalone neutral uses (*клоун, сміття, анус, сеча, шизофренія, кадр, мутити*) require semantic context; Go blocks only unambiguous offensive/vulgar collocations (`D-01`, `D-02`, `D-05`). |
| Runtime retry orchestration, breaker isolation & storage hygiene | Modules & DB (`modules/chat_guard.go`, `db/presence`, Phases 41–42) | — | Out of scope for Phase 40 (`40-CONTEXT.md:9`); consumes `lexguard.Check` / `lexguard.CheckAny`. |

## Standard Stack

### Core
| Library | Version | Purpose | Why Standard |
|---------|---------|---------|--------------|
| Go stdlib (`html`, `regexp`, `slices`, `strings`, `sync`, `unicode`, `unicode/utf8`) | `1.26.0` (`go.mod:3`) | Tag/entity stripping, linear-time RE2 masked-token matching, rune classification, `sync.Pool` scratch buffers, zero-alloc ASCII/Cyrillic scanning | Preserves `CGO_ENABLED=0 go build ./...` (`AGENTS.md:16`) and leaf-package constraints; Go RE2 guarantees $O(n)$ execution with zero ReDoS backtracking. |
| `golang.org/x/text` (`unicode/norm`, `transform`, `runes`) | `v0.42.0` (`go.mod:27`, `[VERIFIED: go list]`) | `norm.NFKC` compatibility folding (fullwidth/math/circled glyphs), `norm.NFD`/`norm.NFC` + `unicode.Mn` Zalgo/diacritic stripping | Already pinned in `go.mod` and used by `xenobot/utils/namecanon/canon.go:19` (`norm.NFKC`) and `xenobot/modules/memberreq_rules.go` (`norm.NFC`). |
| `github.com/cloudflare/ahocorasick` | `v0.0.0-20240916140611-054963ec9396` (`go.mod:9`, `[VERIFIED: go doc]`) | Compiled immutable multi-pattern DFA/trie for Tier A prefix+stems, Tier B whole words/abbreviations/transliterations, and Tier C collocations | Already pinned in `go.mod` and used by `xenobot/utils/keyword_matcher/matcher.go:9`. `(*Matcher).Contains` is pure read-only, lock-free, and zero-alloc (`[VERIFIED: go doc]`). |

### Supporting
| Library | Version | Purpose | When to Use |
|---------|---------|---------|-------------|
| `go/parser`, `go/token` (stdlib, test-only) | `1.26.0` | Automated `TestLexguardPackageIsLeaf` import gate (`//go:build testtools`) | Enforces leaf-package invariant modeled on `xenobot/utils/namecanon/leaf_test.go:17-49`. |
| `testing` (`-race`, `-benchmem`, golden file reads) | `1.26.0` | Concurrency race tests, allocation/latency benchmarks, shipped-prose self-collision scan (`persona*.md`, `archive.md`, `locales/*.yml`) | Proves `LEX-04` zero false positives and zero data races under `-race`. |

### Alternatives Considered
| Instead of | Could Use | Tradeoff |
|------------|-----------|----------|
| `ahocorasick.Contains` + `MatchThreadSafe` Stage-2 verification | `ahocorasick.Match` | **Rejected:** `Match` mutates `m.counter++` and `f.counter` non-atomically (`[VERIFIED: go doc github.com/cloudflare/ahocorasick.Matcher.Match]`), causing data races under `go test -race` (`keyword_matcher/matcher.go:70-71`). |
| Custom ~35-rune UK/RU/EN/Greek homoglyph + leetspeak map | `golang.org/x/text/secure/precis` or UTS #39 `confusables.txt` | **Rejected:** `precis` carries an upstream instability banner and lacks Cyrillic↔Latin visual confusable folding; UTS #39 pulls multi-MB tables with cross-script false positives (`STACK.md:54`). |
| Space-padded AC patterns + small suspicious-token RE2 slice | Single giant `regexp` with `\b(...)\b` | **Rejected:** Go RE2 `\b` is ASCII-only (`[0-9A-Za-z_]`), treating every Cyrillic rune as `\W` and failing inside Cyrillic words (`reactions.go:386-387`). |
| Separate `xenobot/utils/lexguard` leaf package | Extending `xenobot/utils/keyword_matcher` | **Rejected:** `keyword_matcher` imports `github.com/sirupsen/logrus` (`keyword_matcher/matcher.go:10`) and is designed for mutable per-chat admin rules under `sync.RWMutex`. |

**Installation:**
No new packages or `go.mod` edits are needed. All dependencies are already pinned in `go.mod:9,27`:
```bash
CGO_ENABLED=0 go build ./...
go test -tags testtools -race -count=1 ./xenobot/utils/lexguard/...
```

## Architecture Patterns

### System Architecture Diagram

```
  raw input (string)
         │
         ├──[empty]──────────────────────────────────────────► Result{Blocked: false}
         │
         ▼
  1. Preprocess (HTML tags stripped keeping text; entities decoded; URLs stripped keeping @mentions)
         │
         ▼
  2. Unicode Canonicalize (drop Cc/Cf/DefaultIgnorable/U+2800 → NFKC → drop invisible
         │                 → ToLower → cluster-safe Mn strip keeping й/ї → apostrophe elide → ё→е)
         │
         ├──► View A: Space-padded token-normalized buffer
         │      (per-token: pure script kept; mixed/leetspeak folded to target script; pure digits skipped)
         │
         ├──► View B: Space-padded single-letter coalesced buffer
         │      (merges runs of 1-rune letters across spaces [>=3], dots/hyphens/emojis [>=2])
         │
         ├──► View C: Space-padded repeated-letter collapsed buffer
         │      (runs >=3 → 1 for general words; >=3 → 2 pass for double-letter targets; >=2 → 1 for hardcore Tier A)
         │
         └──► Suspicious-token RE2 pass (runs ONLY if token has letter + intra-token mask/digit [*#@$!?.0-9_-])
                │
                ▼
  Stage 1 Fast Path: masterAC.Contains(viewA) || masterAC.Contains(viewB) || masterAC.Contains(viewC) || maskedRE2
         │
         ├──[false on all (>99%)]──────────────────────────► Result{Blocked: false}  (0/near-0 allocs)
         │
         ▼ [true (<1% hit)]
  Stage 2 Verification:
         │  masterAC.MatchThreadSafe(view) → ruleMeta[idx]
         │  Check token against safe-word allowlist (Section 12 + UK/RU/EN/ID Scunthorpe set)
         │  If safe-word masks only that token, re-check remaining tokens (e.g. "scunthorpe fuck" still blocks!)
         │
         ├──[all hits excused by safe-words]────────────────► Result{Blocked: false}
         └──[first unexcused violation]─────────────────────► Result{Blocked: true, Category, Tier}
```

### Recommended Project Structure
```
xenobot/utils/lexguard/
├── types.go         # Exported Result, Category (1..12), Tier (None/A/B/C), Check, CheckAny
├── normalize.go     # Preprocess (HTML/URL), dropInvisible, cluster-safe Mn strip, View A/B/C builders
├── lexicon_data.go  # Canonical 12-category Tier A stems/prefixes, Tier B whole words/translit/euphemisms, Tier C collocations, safe-words
├── matcher.go       # init()-compiled masterAC DFA, rule metadata table, suspicious-token RE2 set, Stage 1/2 check
├── guard.go         # Public Check / CheckAny entrypoints + package-internal inspectAll diagnostic helper (D-11)
├── leaf_test.go     # //go:build testtools — enforces stdlib + x/text + cloudflare/ahocorasick only
├── guard_test.go    # Unit tests: API contract, zero-PII, HTML/URL/@mention, all bypass vectors, Section 12 medical/safe-words
├── corpus_test.go   # //go:build testtools — golden zero-FP scan of persona.md, persona_uk.md, archive.md, all 8 locales/*.yml + UK/RU/Surzhyk/EN adversarial suite
└── bench_test.go    # BenchmarkCheckClean, BenchmarkCheckLongBrief, BenchmarkCheckObfuscated (-benchmem)
```

### Pattern 1: Zero-PII Fast-Fail Exported API (`D-10`, `D-11`)
**What:** Immutable, zero-PII return contract and variadic helper for multi-field payloads (e.g., `/referendum` question + options in Phase 42).
**When to use:** All downstream callers (`db/presence` in Phase 41; `modules/chat_guard.go`, `chat_memory.go`, `chat_lore.go` in Phase 42).
**Design:**
```go
package lexguard

type Category uint8

const (
	CategoryNone Category = 0
	CategoryProfanity Category = 1          // 1. Ненормативна лексика та матюки
	CategoryPrisonJargon Category = 2       // 2. Тюремний, кримінальний та блатний жаргон
	CategoryGopnikSlang Category = 3        // 3. Гопницькі та агресивно-панібратські вислови
	CategoryInsults Category = 4            // 4. Образи та принизливі звертання
	CategoryVulgarSexual Category = 5       // 5. Вульгарна сексуальна лексика
	CategoryToiletVulgar Category = 6       // 6. Туалетний гумор та огидні вульгаризми
	CategoryToxicInternetSlang Category = 7 // 7. Токсичний інтернет-сленг
	CategoryDiscriminatory Category = 8     // 8. Дискримінаційні та дегуманізуючі вислови
	CategoryAggressivePhrases Category = 9  // 9. Агресивні та принизливі фрази
	CategoryEnglishProfanity Category = 10  // 10. Англомовна ненормативна лексика
	CategoryEvasionEuphemism Category = 11  // 11. Заборона обходу обмежень (скорочення/евфемізми/трансліт)
	CategoryPolicy Category = 12            // 12. Пріоритет поведінки та винятки (reserved enum parity)
)

type Tier uint8

const (
	TierNone Tier = 0
	TierA    Tier = 1 // Unambiguous profanity/slurs/insults across inflections & derivatives
	TierB    Tier = 2 // Strict Unicode whole-word boundaries (short abbreviations, soft slang, translit, masked RE2)
	TierC    Tier = 3 // Context-dependent homonyms & polysemous words matched only in explicit collocations
)

// Result contains zero PII: never includes matched text, normalized text, or raw input.
type Result struct {
	Blocked  bool
	Category Category
	Tier     Tier
}

func Check(text string) Result
func CheckAny(texts ...string) Result
```
*Note on diagnostic helper (`D-11`):* Expose `inspectAll(text string) []hit` (unexported, used in `corpus_test.go` and `guard_test.go` to assert exact category/tier attribution and catch rule-shadowing bugs without adding allocations to `Check`).

### Pattern 2: Preprocessing & Cluster-Safe Multi-View Normalization (`LEX-02`, `D-07`, `D-08`, `D-09`)
**What:** Exact canonical transformation applied identically to dictionary entries at `init()` and to runtime input.
**Key verified design details:**
1. **HTML & URL stripping (`D-09`):**
   - Gated on `'<'`: strip block Telegram HTML tags (`</?(?:pre|blockquote|p|br|div)(?:\s[^>]*)?>` → `" "`) and inline Telegram HTML tags (`</?(?:b|strong|i|em|u|ins|s|strike|del|code|tg-spoiler|span|tg-emoji|a)(?:\s[^>]*)?>` → `""`, reusing the closed tag allowlist verified in `xenobot/utils/formatting/telegram_html.go:14-16`). Stripping inline tags to `""` catches `<b>х</b><b>у</b><b>й</b>` and `ху<b>йня</b>` directly while preserving placeholders like `<текст>` and `<N|me|2h>` in `locales/*.yml`.
   - Gated on `'&'`: run `html.UnescapeString` *after* tag stripping (so `&#x445;&#x443;&#x439;` → `хуй` is caught, while `&lt;b&gt;` is never treated as HTML markup).
   - Gated on URL markers (`"://"`, `"www."`, `"t.me/"`, `"telegram.me/"`): strip `(?i)(?:https?://|tg://|www\.|t\.me/|telegram\.me/)\S*` → `" "` (matching `xenobot/modules/chat_send.go:69`). `@mentions` (`@username`) are NOT URLs and are retained in full.
2. **Invisible, NFKC & cluster-safe combining-mark stripping:**
   - Run `dropInvisible` (stripping `unicode.Cc` except whitespace, `unicode.Cf`, `unicode.Other_Default_Ignorable_Code_Point`, and `0x2800` Braille blank, matching `xenobot/utils/namecanon/canon.go:128-139`) both **before and after** `norm.NFKC` (calling `norm.NFKC.String` only when `!norm.NFKC.IsNormalString(s)`).
   - Lowercase with `unicode.ToLower` and fold `ё` → `е`.
   - **Critical cluster-safe `Mn` stripping:** Do **NOT** run blind `norm.NFD` + `runes.Remove(unicode.Mn)` over Ukrainian `й` (`U+0439`) and `ї` (`U+0457`). Naive NFD decomposes `ї` → `і` + `U+0308`, turning `їба` into `іба` (**colliding with `канібалізм`** in `persona_uk.md`) and `їбн` into `ібн` (**colliding with `потрібно`/`потрібна`** in `locales/uk.yml`). Instead, iterate canonical clusters via `norm.Iter` (`norm.NFD`): when a cluster starts with `й` (base `и` + `U+0306` after `NFKC`) or `ї` (base `і` + `U+0308` after `NFKC`), preserve precomposed `й`/`ї` and drop any trailing Zalgo marks (`U+0301`, `U+0336`, etc.); for all other clusters, drop `unicode.Mn` and recompose with `norm.NFC`.
   - **Intra-word apostrophe elision:** Remove `'`, `’`, `ʼ` (`U+02BC`), `` ` `` when flanked by letters (`від'єбатися` → `відєбатися`, `з'їбися` → `зїбися`).
3. **Three complementary space-padded views (`" tok1 tok2 ... "`):**
   - **Tokenization (`D-09` `@mentions` & `_`):** Split on whitespace and punctuation (`!isWordOrLeetRune`). Split `@pidor_123` on `_` as well so `pidor` is isolated as a token; if `@` is internal (`f@ck`, `b@stard`) or immediately followed by leetspeak/profanity (`@sshole`), emit both `@`-stripped and `@→a` token forms (while keeping `@ask` → `ask`, `@admin` → `admin` safe!).
   - **View A (Script-scoped homoglyph & leetspeak):**
     - *Pure Cyrillic* token: keep as-is.
     - *Pure Latin* token: keep as-is (`document`, `assume`, `suka` Indonesian).
     - *Pure numeric* token (`455`, `0123`, `0x0e`): **never** leetspeak-fold (`455` must NOT become `ass`).
     - *Mixed Cyrillic+Latin or Cyrillic+leetspeak digit/symbol (`cуka`, `п1зда`, `eб4ть`, `x0й`)*: fold Latin/Greek lookalikes + Cyrillic leetspeak into Cyrillic (`a/α→а, b→в, c→с, e/ε→е, h→н, i/ι→і, k/κ→к, m→м, o/ο→о, p/ρ→р, t/τ→т, x/χ→х, y/u→у`, `0→о, 1→і, 3→з, 4→а, 6→б, @→а, $→с`) AND if the mixed token is primarily Latin with Cyrillic lookalikes (`fасk`, `shіt`, `сunt`), emit a Latin-folded copy (`а→a, с→c, е→e, і→i, к→k, м→m, о→o, р→p, т→t, х→x, у→y`) as well.
     - *Latin + leetspeak digits/symbols (`f*ck`, `sh1t`, `a55`, `p1zda`, `eb4t`)*: fold `0→o, 1→i, 3→e, 4→a, 5→s, 7→t, 8→b, @→a, $→s, !→i` into Latin (checked against English profanity + curated Latin transliterations).
   - **View B (Single-letter coalescing, `D-08`):**
     - Walk raw preprocessed segments: coalesce consecutive 1-rune alphanumeric tokens separated by intra-word dots/hyphens/underscores/emojis (`п.и.з.д.а`, `х🔥у🔥й`, `f-u-c-k`, `х.з`, `б.л`, runs `>= 2`), AND coalesce space-separated 1-rune letters when run length `>= 3` (`х у й`, `п и з д а`, `f u c k`, `п н х`, `к y s`) so normal 2-word single-letter Ukrainian prepositions (`"х з цифрою"`, `"я і ти"`, `"у в"`) never false-positive. Apply script-scoped folding to each coalesced token before padding.
   - **View C (Repeated-letter collapse, `D-08`):**
     - Collapse runs of `>= 3` identical letters to `1` (`хуууй` → `хуй`, `бляяять` → `блять`, `fuuuuck` → `fuck`), plus a second pass collapsing `>= 3` to `2` for double-letter targets (`assss` → `ass`, `pussssy` → `pussy`, `ссссати` → `ссати`), plus `>= 2` → `1` checked **only** against unambiguous Tier A hardcore roots (`ххууйй` → `хуй`, `ппииизддаа` → `пизда`, `ffuuckk` → `fuck`).
4. **Suspicious-token RE2 masked/leetspeak pass (`LEX-02`, `LEX-03`):**
   - Runs **only** on tokens containing at least one letter AND at least one intra-token mask/digit character (`*`, `#`, `@`, `$`, `!`, `?`, `.`, `_`, `-`, `0-9`, stripping outer Markdown `*`/`_` wrappers first so `*рахуй*` or `_код_` never triggers).
   - Catches `х*й`, `п*зда`, `єб*ть`, `f*ck`, `sh*t`, `b*tch`, `c*nt`, AND **`x0й`** (where `0` stands in for `у`, which `0→о` alone would map to `хой`!) via ~22 linear-time anchored RE2 patterns (`^[хx][*_#@$!?.0-9-]{1,3}[йyiu]`, etc.) with zero RE2 `\b` reliance.

### Pattern 3: Two-Stage `ahocorasick.Contains` + Safe-Word Verification (`LEX-03`, `D-11`)
**What:** Use one compiled `masterAC *ahocorasick.Matcher` built at `init()` containing all normalized patterns from Tiers A, B, and C, paired with a metadata slice `ruleMeta []ruleEntry` indexed by AC pattern ID (`0..N-1`).
- **Pattern encoding in `masterAC`:**
  - **Tier A prefix+stems** (`" <prefix><root>"`, leading space, NO trailing space): catches any inflectional suffix (`хуйня`, `хуєсос`, `розпиздяй`, `заєбав`, `підпиздити`, `дебілоїд`, `кретиноїд`, `підарасина`, `fucking`, `motherfucker`) while preventing suffix-in-word Scunthorpe hits (`рахуй`, `відмахуйся`, `треба`, `роблять`, `локдаун`, `здебільшого`, `потрібно`, `канібалізм`).
  - **Tier A globally-unique unanchored substrings** (only roots verified clean across all 11 shipped files, e.g., `пизд`, `пізд`, `хуйл`, `хуйн`, `хуєсос`, `підар`, `пидар`, `підор`, `пидор`, `бляд`, `долбойоб`, `довбойоб`, `fuck`, `bitch`, `faggot`, `cunt`+safe-word `scunthorpe`): catches invented prefixes (`турбопиздець`, `clusterfuck`).
  - **Tier B strict whole-word entries** (`" <word> "`, both leading AND trailing space): catches all short abbreviations (`хз`, `нх`, `пздц`, `єбн`, `нах`, `пох`, `сх`, `пнх`, `сук`, `бл`, `бля`, `ор`, `ору`, `kys`, `stfu`, `gtfo`, `idgaf`, `fag`, `hoe`), soft euphemisms (`фіг`, `блін`, `капець`, `піпець`, `чел`), short EN profanity (`ass`, `shit`, `dick`, `cock`, `slut`, `whore`), unambiguous jargon (`шконка`, `параша`, `мусора`, `пацан`, `братан`, `скуф`, `рофл`, `крінж`, `імба`, `атвічаю`), Cyrillicized EN profanity (`фак`, `факап`, `шит`, `біч`, `ассхол`), and explicit Latin transliterations (`hui`, `huy`, `khuy`, `pizda`, `ebat`, `yebat`, `blyat`, `blyad`, `cyka`, `pidor`, `mudak`, `govno`, `sraka`, `zhopa`, `dolboyob`).
  - **Tier C collocations & multi-word phrases** (`" <phrase> "`, leading + trailing space): catches all ~35 context-sensitive homonyms (`D-01`), Section 12 terms in vulgar collocations (`D-02`), polysemous everyday words (`D-05`), and shipped-prose self-collision words (`мутити`, `отвечаю`, Latin `suka`, `кадр`, `сміття`, `тіло`, `малий`, `дядя`, `злив`, `ratio`, `dead inside`, `brain dead`, `mouth breather`, `pussy`, `retard`, `clown`).
- **Stage 1 / Stage 2 execution:**
  1. Call `masterAC.Contains(buf)` on View A, View B, View C (plus suspicious-token RE2). If all return `false`, return `Result{}` immediately (`0` map lookups).
  2. If `Contains` returns `true`, call `hits := masterAC.MatchThreadSafe(buf)`. For each hit `idx`:
     - Look up `meta := ruleMeta[idx]`.
     - If `meta.SafeCheck == false` (Tier B whole-word, Tier C collocation, or safe-word-free Tier A), return `Result{Blocked: true, Category: meta.Category, Tier: meta.Tier}` immediately.
     - If `meta.SafeCheck == true` (Tier A stem that has known safe-word exceptions like `хує`→`рахує`, `cunt`→`scunthorpe`), identify the token(s) in `buf` matching `meta.Pattern` and verify against `safeWords` (`map[string]struct{}`) / `safePrefixes`. If any matching token is NOT a safe-word, return `Result{Blocked: true, Category: meta.Category, Tier: meta.Tier}`; if ALL matching tokens in this hit are safe-words, continue to the next `hit` (so `"рахує хуйню"` still blocks on `"хуйню"`!).

### Pattern 4: Complete Verified Self-Collision Matrix (Shipped Corpus Audit)
Direct automated scan of all 1,044 entries in `.planning/notes/v1.5-forbidden-lexicon.md` against `persona.md`, `persona_uk.md`, `archive.md`, and all 8 `locales/*.yml` established the exact rules below (`[VERIFIED]` on live files):

| Shipped File / Line | Safe Word / Phrase | Lexicon Entry That Would Collide | Required Rule Placement |
|---------------------|--------------------|----------------------------------|-------------------------|
| `xenopersona/persona_uk.md:42` (`locales/uk.yml:2364`, `locales/ru.yml:3450`) | `мутити`, `мути`, `мутить` ("to mute") | Cat 2: `мутити, замутити` | `мутка` & `мутний тип` in Tier B; `мутити`/`замутити` ONLY in **Tier C collocations** (`мутити движ`, `мутити тему`, `замутити мутку`). |
| `locales/ru.yml:2938,2942,2946,3386,3450` | `я отвечаю` ("I reply") | Cat 3: `отвечаю, атвічаю` | `атвічаю` in Tier B whole-word; `отвечаю` ONLY in **Tier C collocations** (`за базар отвечаю`, `в натуре отвечаю`, `мамой клянусь отвечаю`). |
| `locales/id.yml:72,1080,1081` | `Ya, saya tidak suka spam Anda.` ("like") | Cat 11 translit: `suka` | `cyka`, `syka`, `suchka`, `suchara`, Cyrillic `сука` in Tier B; bare Latin `suka` ONLY in **Tier C collocations** (`suka blyat`, `suka nahuy`, `ty suka`). |
| `xenopersona/persona_uk.md:24` | `як сміття` ("as clutter") | Cat 4: `сміття` | `людське сміття`, `біосміття` in Tier A/B; bare `сміття` in **Tier C** (`ти сміття`, `ви сміття`, `суцільне сміття`). |
| `locales/uk.yml:2348,2364`, `locales/ru.yml:3450` | `один кадр` ("one preview frame") | Cat 3: `кадр` | `кадр` ONLY in **Tier C collocations** (`ну ти і кадр`, `що за кадр`, `рідкісний кадр`). |
| `xenopersona/archive.md:184` | `calls Gix "pussycat"` | Cat 10: `pussy` | `pussy` ONLY in **Tier C collocations** (`you pussy`, `little pussy`, `act like a pussy`) and strict whole-word (`D-01`), never prefix-matched. |
| `xenopersona/archive.md:107,153,218,251`, `persona.md:11` | `dead`, `deadpan`, `brain`, `mouth` | Cat 7: `dead inside`, `brain dead`, `mouth breather` | All three matched ONLY as exact multi-word phrases (`dead inside`, `brain dead`, `mouth breather`); `brainrot` is a single compound. |
| `locales/uk.yml`, `persona_uk.md` | `канібалізм`, `потрібно`, `потрібна`, `треба`, `роблять`, `рахує`, `відмахуйся`, `здебільшого`, `локдаун`, `потрапить`, `жести`, `конфігурацію`, `вікіпедії`, `новинах`, `блок`, `схвалювати` | `їба`, `їбн`, `єба`, `блять`, `хує`, `хуй`, `дебіл`, `даун`, `трап`, `жесть`, `фіг`, `пед`, `нах`, `бл`, `сх` | Preserve `й`/`ї` in cluster-safe `Mn` stripping; left-anchor Tier A stems (`" <prefix><root>"`); Tier B strict whole-word on abbreviations/euphemisms/short nouns; safe-word allowlist. |
| `locales/ru.yml` | `человек`, `канального`, `закончилось`, `окончания`, `служебные`, `враждебные`, `лиссабон`, `вас` | `чел`, `анальн`, `конч`, `ебн`, `сса`, `вася` | `чел`/`человек`, `конч`/`кончений` left-anchored or Tier B whole-word; `анальний лицар` phrase; `вася` in Tier C (`васьок`/`васян` in Tier B). |
| `locales/en,es,fr,pt,hi,id.yml` | `document`, `assume`, `whoever`, `cumple`, `ráfaga`, `descumpre`, `assim`, `assez`, `langit`, `moderation`, `ration` | `cum`, `ass`, `hoe`, `fag`, `scum`, `git`, `ratio` | Tier B strict whole-word for `ass`, `cum`, `hoe`, `fag`, `scum`; `git gud` multi-word; `ratio` in Tier C (`L ratio`, `get ratioed`). |

### Anti-Patterns to Avoid
- **Global Latin↔Cyrillic blind folding (`D-07`):** Converting all Latin text to Cyrillic or vice versa turns `or` / `for` / `box` / `document` into `ор` / `фоp` / `вох` / `досимент`, triggering massive Scunthorpe collisions. Fold **only** mixed-script tokens or tokens with leetspeak/Cyrillic, plus the explicit curated translit dictionary.
- **Unanchored `трах`, `манд`, `хуй`, `осел`, `дах`, `ор`, `нах`, `бл`, `сх`, `сук`, `фіг`:** Always left-anchor prefix+stems (`" <prefix><root>"`) or use strict whole-word (`" <word> "`).
- **Calling `(*ahocorasick.Matcher).Match`:** Mutates internal counters non-atomically and races under `-race`. Use `Contains` + `MatchThreadSafe` only.
- **Returning matched substrings or raw text in `Result` or `error`:** Violates `D-10` zero-PII contract.

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| Multi-pattern dictionary DFA | Custom trie or 1,000-branch `regexp` | `github.com/cloudflare/ahocorasick` (`Contains` + `MatchThreadSafe`) | Already in `go.mod:9`; `Contains` is read-only, lock-free, and zero-alloc; avoids compiling huge RE2 automata. |
| Unicode compatibility & combining decomposition | Manual UTF-8 lookup tables for fullwidth/math/diacritic chars | `golang.org/x/text/unicode/norm` (`norm.NFKC`, `norm.NFD`, `norm.NFC`, `norm.Iter`) | Already in `go.mod:27` and `namecanon/canon.go:19`; handles thousands of Unicode NFKC/combining edge cases accurately. |
| HTML entity decoding | Custom `&amp;`/`&#x...;` string replacer | `html.UnescapeString` (stdlib) | Handles all named, decimal, and hex HTML5 entities safely in one call. |
| Invisible/bidi/control rune table | Hardcoded slice of 5–10 codepoints | `unicode.Is(unicode.Cc/Cf/Other_Default_Ignorable_Code_Point)` + `0x2800` | Already proven in `xenobot/utils/namecanon/canon.go:128-139`; catches all Unicode bidi overrides and zero-width characters. |

**Key insight:** Combining `namecanon`'s proven invisible/NFKC normalization with `reactions.go`'s Unicode rune-boundary discipline and `cloudflare/ahocorasick`'s `Contains` fast path solves 99% of clean-text checks with zero regex overhead and zero new dependencies.

## Common Pitfalls

### Pitfall 1: NFD `Mn`-Stripping Destroying Ukrainian `ї` (`U+0457`) and `й` (`U+0439`)
**What goes wrong:** Running `transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)` indiscriminately strips `U+0308` from `ї` → `і` and `U+0306` from `й` → `и`.
**Why it happens:** In Unicode NFD, `ї` decomposes to `і + U+0308` and `й` decomposes to `и + U+0306` (both `Mn`). Converting `ї` → `і` turns `їба` into `іба` (matching `канібалізм` in `persona_uk.md`) and `їбн` into `ібн` (matching `потрібно`/`потрібна`/`подібних` in `locales/uk.yml`).
**How to avoid:** Iterate canonical clusters (`norm.Iter` with `norm.NFD`) after `norm.NFKC` + `ToLower`: preserve precomposed `й` and `ї` while stripping any *additional* combining marks (`U+0301`, `U+0336`, etc.) attached to them.
**Warning signs:** `канібалізм` or `потрібно` triggers Tier A profanity in `corpus_test.go`.

### Pitfall 2: `0 → о` Folding Missing `x0й` (`LEX-02`)
**What goes wrong:** Mapping leetspeak `0 → о` turns `x0й` into `хой`, missing `хуй`.
**Why it happens:** Visually `0` looks like `о` (used in `г0вно`, `ж0па`, `п1д0р`), but in `x0й` the digit `0` is used as a censor/vowel replacement for `у`.
**How to avoid:** Keep `0 → о` in View A homoglyph/leetspeak folding AND include digits `0-9` inside the suspicious-token RE2 masked-word patterns (`^[хx][*_#@$!?.0-9-]{1,3}[йyiu]$`) so `x0й` matches RE2 directly.
**Warning signs:** Unit test for `x0й` returns `Blocked: false`.

### Pitfall 3: Pure-Digit Leetspeak Folding (`455` → `ass`) and Markdown `*word*` Masking
**What goes wrong:** Folding digits on pure numeric tokens converts `455` → `ass`, `817` → `bit`, `0x0e` → `oxoe`; running masked-token RE2 without stripping outer Markdown `*`/`_` flags `*рахуй*` or `_код_`.
**Why it happens:** Over-eager leetspeak/mask triggers inspect tokens that have no mixed letters or only outer formatting markers.
**How to avoid:** (1) Skip leetspeak digit folding unless the token contains **at least one letter** (and skip `0x...` hex literals); (2) strip leading/trailing `*`/`_` before checking for intra-token mask characters.
**Warning signs:** Numeric messages (`455`, `0x10`) or Markdown-formatted messages (`*тест*`) fail `guard_test.go`.

### Pitfall 4: Indonesian `suka`, Russian `отвечаю`, and Ukrainian `мутити` Self-Collisions
**What goes wrong:** Blocking bare `suka` (translit), `отвечаю` (Cat 3), or `мутити` (Cat 2) fails Xenobot-72's own shipped files (`locales/id.yml:72`, `locales/ru.yml:2938`, `persona_uk.md:42`).
**Why it happens:** All three are genuine everyday words in Indonesian (`suka` = like), Russian (`отвечаю` = I reply), and Ukrainian Telegram moderation (`мутити` = to mute).
**How to avoid:** Keep `cyka`/`syka`/`сука`/`атвічаю`/`мутка`/`мутний тип` in Tier B, and move bare Latin `suka`, bare `отвечаю`, and `мутити`/`замутити` to **Tier C collocations**.
**Warning signs:** `TestShippedProseZeroFalsePositives` fails on `persona_uk.md`, `locales/ru.yml`, or `locales/id.yml`.

### Pitfall 5: Double-Letter Collapse (`aa → a`) Breaking `ass` / `pussy` / `ссати`
**What goes wrong:** Collapsing all consecutive identical letters `>= 2` → `1` turns `ass` → `as`, `pussy` → `pusy`, `ссати` → `сати`, causing missed detections on clean-spelled words or unintended collisions (`сати` vs `ссати`, `ас` vs `ass`).
**Why it happens:** Single-pass deduplication destroys legitimate double consonants.
**How to avoid:** Collapse `>= 3` → `1` for View C general words, run a `>= 3` → `2` pass for double-letter targets (`assss` → `ass`), and restrict `>= 2` → `1` (`ххууйй` → `хуй`) strictly to unambiguous Tier A roots.
**Warning signs:** `assss` or `ххууйй` fails detection, or `as` triggers `ass`.

### Pitfall 6: `ahocorasick.Match` Data Race & `golangci-lint` Thresholds
**What goes wrong:** Calling `Matcher.Match` fails `go test -race`; putting all 12 categories into one giant `switch`/function trips `gocyclo` (`> 20`, `.golangci.yml:17-21`).
**Why it happens:** `Match` mutates `m.counter` (`[VERIFIED: go doc]`); monolithic helpers accumulate cyclomatic branches.
**How to avoid:** Use `Contains` + `MatchThreadSafe` only; drive all category/tier/safe-word rules from static tables in `lexicon_data.go` so `matcher.go` and `normalize.go` stay small (`gocyclo < 12`).

## Code Examples

Verified patterns and package skeletons aligned with repo conventions (`namecanon/canon.go`, `namecanon/leaf_test.go`, `formatting/telegram_html.go`):

### Leaf Import Guard (`xenobot/utils/lexguard/leaf_test.go`)
```go
// Modeled directly on xenobot/utils/namecanon/leaf_test.go:1-49
//go:build testtools

package lexguard

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestLexguardPackageIsLeaf(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		checked++
		for _, spec := range parsed.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("%s: bad import %s", name, spec.Path.Value)
			}
			first, _, _ := strings.Cut(path, "/")
			if !strings.Contains(first, ".") {
				continue // stdlib
			}
			allowed := path == "golang.org/x/text" ||
				strings.HasPrefix(path, "golang.org/x/text/") ||
				path == "github.com/cloudflare/ahocorasick"
			if !allowed {
				t.Errorf("%s imports %q: lexguard may import stdlib, golang.org/x/text, and github.com/cloudflare/ahocorasick only", name, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no non-test source files found to check")
	}
}
```

### Invisible Rune Stripping (`xenobot/utils/lexguard/normalize.go`)
```go
// Reuses the exact rune classes verified in xenobot/utils/namecanon/canon.go:40,128-139.
const brailleBlank = 0x2800

func dropInvisible(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.Is(unicode.Cc, r), unicode.Is(unicode.Cf, r),
			unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r), r == brailleBlank:
			return -1
		}
		return r
	}, s)
}
```

### Zero-Alloc Clean Fast Path (`xenobot/utils/lexguard/matcher.go`)
```go
// Stage 1 uses read-only (*ahocorasick.Matcher).Contains ([]byte) (zero-alloc, -race-safe).
// Stage 2 uses MatchThreadSafe only when Contains returns true (<1% path) to resolve
// Category/Tier and check safe-word allowlists.
func matchBuffer(buf []byte, verifySafeWords bool) (Result, bool) {
	if !masterAC.Contains(buf) {
		return Result{}, false
	}
	hits := masterAC.MatchThreadSafe(buf)
	for _, idx := range hits {
		meta := ruleMeta[idx]
		if !meta.SafeCheck || !verifySafeWords {
			return Result{Blocked: true, Category: meta.Category, Tier: meta.Tier}, true
		}
		if hasUnsafeMatchingToken(buf, meta) {
			return Result{Blocked: true, Category: meta.Category, Tier: meta.Tier}, true
		}
	}
	return Result{}, false
}
```

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|------------------|--------------|--------|
| Mutable per-chat `keyword_matcher` (`MatchThreadSafe` + `RWMutex`) | Global immutable `ahocorasick.Contains` Stage-1 fast path + Stage-2 `MatchThreadSafe` | v1.5 Phase 40 | Zero locks and zero/near-zero heap allocations on >99% clean messages while still returning `Category`/`Tier` on hits. |
| RE2 `\b` word boundaries | Space-padded canonical buffers (`" word "`, `" prefixroot"`) + Unicode rune checks (`isWordRune`) | v1.5 Phase 40 (building on `reactions.go:382`) | Works uniformly across Cyrillic (`а-я, є, і, ї, ґ`), Latin, and mixed scripts with zero RE2 `\b` bugs. |

**Deprecated/outdated:**
- `(*ahocorasick.Matcher).Match`: Unsafe for concurrent readers (`[VERIFIED: go doc]`); never use.

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|---------------|
| A1 | `Check` achieves `0 B/op` on clean ASCII/Cyrillic messages <= 512 bytes when using stack/`sync.Pool` byte buffers and `norm.NFKC.IsNormalString` fast-path checks. | Summary / Pattern 1 | Minor heap allocations (1–2 small allocs) on normal text; easily verified and tuned directly via `go test -bench=. -benchmem` in `bench_test.go`. |
| A2 | Collapsing `>= 2` identical letters to `1` on hardcore Tier A roots (`ххууйй`→`хуй`) introduces zero false positives across all 11 shipped prose files. | Normalization Pattern | False positive in `corpus_test.go`; if any collision appears during Phase 40 test execution, restrict `>= 2→1` collapse to the subset of Tier A roots verified clean by `corpus_test.go`. |

## Open Questions (RESOLVED)

1. **Exact prefix+root expansion list for Category 1/4/5/6/8 — RESOLVED:**
   - What we know: Left-anchored `" <prefix><root>"` eliminates `рахуй`, `відмахуйся`, `треба`, `роблять`, `здебільшого`, `локдаун`, `потрібно`, `канібалізм`, `канального`, `закончилось`. Live scan also confirmed `" суч"` collides with `сучасною` (`persona_uk.md:30`), `"жид"`/`"spic"` unanchored collide with `ожида*` (`locales/ru.yml`) and `suspicious` (`locales/en.yml:1612`), and `"манд"`/`"муд"` collide with `мандат`/`мандрівка`/`мудрий`.
   - Resolution: Use explicit `tierAPrefixStems` with safe stems (`сучар`, `сучк`, `сучий`, `сучонок`, `сученя`, `мудак`, `мудило`, `мудень`, `мудо`, `манда`, `мандюк`, `мандоха`) and explicit hard-sign variants (`отъеб`, `съеб`, `разъеб`, `въеб`, `подъеб`), place short/ambiguous slurs (`" жид "`, `" жиди "`, `" жидів "`, `" spic "`, `" spics "`, standalone `" сука "` + inflections) on Tier B whole-word boundaries, keep `SafeCheck` + `safePrefixes`/`safeWords` guards in `lexicon_data.go`, and verify against all 11 shipped prose files + broad UK/RU/EN normal-prose corpus in `corpus_test.go`.

## Environment Availability

| Dependency | Required By | Available | Version | Fallback |
|------------|------------|-----------|---------|----------|
| `go` | Building & `-race` testing `xenobot/utils/lexguard` | ✓ | `go1.27.0` (`darwin/arm64`) | — |
| `golangci-lint` | `make lint` (`gocyclo`, `dupl`, `godox`) | ✓ | `2.11.4` | — |
| `golang.org/x/text` | `unicode/norm`, `transform`, `runes` | ✓ | `v0.42.0` (`go.mod:27`) | — |
| `github.com/cloudflare/ahocorasick` | Multi-pattern DFA (`Contains`, `MatchThreadSafe`) | ✓ | `v0.0.0-20240916140611-054963ec9396` (`go.mod:9`) | — |

## Security Domain

### Applicable ASVS Categories

| ASVS Category | Applies | Standard Control |
|---------------|---------|-----------------|
| V2 Authentication | no | Pure leaf string matcher; no auth/identity logic |
| V3 Session Management | no | Stateless; no sessions or storage |
| V4 Access Control | no | Authority checks belong to Phase 43 (`modules/chat_authority.go`) |
| V5 Input Validation | yes | Pure-Go NFKC + invisible/bidi stripping + linear-time RE2 + strict leaf isolation (`V5.1`, `V5.3`) |
| V6 Cryptography | no | No crypto primitives used |

### Known Threat Patterns for `xenobot/utils/lexguard`

| Pattern | STRIDE | Standard Mitigation |
|---------|--------|---------------------|
| **ReDoS (catastrophic backtracking)** | Denial of Service | Use Go stdlib `regexp` (RE2 linear-time guarantee) on isolated suspicious tokens only; never import `regexp2`/PCRE. |
| **Unicode bidi / zero-width / Zalgo / homoglyph evasion** | Tampering / Policy Bypass | Strip `Cc`, `Cf`, `Other_Default_Ignorable_Code_Point`, `U+2800` before and after `norm.NFKC`; cluster-safe `Mn` stripping; script-scoped homoglyph+leetspeak folding; single-letter separator coalescing (`D-08`). |
| **HTML attribute / URL hash false-positive DoS** | Availability | Strip Telegram HTML tags/attributes (`D-09`) and raw URLs before matching while checking visible text and `@mentions` in full. |
| **Concurrent data race on shared DFA** | Tampering / Crash | Immutable `init()`-built `masterAC`; read-only `Contains` fast path + `MatchThreadSafe` only (`Match` forbidden), verified by `go test -race`. |
| **PII leakage via guard return/metrics** | Information Disclosure | `Result` contains only `{Blocked bool, Category Category, Tier Tier}` (`D-10`); never logs or returns raw text or matched substrings. |

## Sources

### Primary (HIGH confidence — verified in `/Users/denyspetrenko/Xenobot-72-fresh`)
- `.planning/phases/40-deterministic-lexical-guard-core/40-CONTEXT.md` (locked decisions `D-01`–`D-11`)
- `.planning/notes/v1.5-forbidden-lexicon.md` (complete 12-category canonical specification, 137 lines)
- `.planning/REQUIREMENTS.md` (`LEX-01`–`LEX-04`) & `.planning/ROADMAP.md` (Phase 40 criteria)
- `.planning/research/{STACK,PITFALLS,ARCHITECTURE,SUMMARY}.md`
- `AGENTS.md`, `.golangci.yml`, `go.mod` (`go 1.26.0`, `cloudflare/ahocorasick`, `golang.org/x/text v0.42.0`)
- `xenobot/utils/namecanon/{canon.go,leaf_test.go}`
- `xenobot/utils/xenopersona/{xenopersona.go,leaf_test.go,persona.md,persona_uk.md,archive.md}`
- `xenobot/utils/chatprompt/leaf_test.go`, `xenobot/utils/keyword_matcher/matcher.go`, `xenobot/utils/formatting/telegram_html.go`
- `xenobot/modules/{reactions.go,chat_send.go}`, `xenobot/db/presence/{personality.go,speaking.go}`, `locales/*.yml` (all 8 locale files scanned for self-collisions)
- `go doc -src github.com/cloudflare/ahocorasick.Matcher.{Contains,Match,MatchThreadSafe}` & `go list` / `go doc` on `golang.org/x/text/{unicode/norm,transform,runes}`

## Metadata

**Confidence breakdown:**
- Standard stack: HIGH — `go.mod` deps, `ahocorasick` source via `go doc`, and `x/text` APIs directly verified.
- Architecture: HIGH — Two-stage `Contains` + `MatchThreadSafe`, cluster-safe normalization, and prefix+root left-anchoring directly grounded in repo patterns and corpus scans.
- Pitfalls: HIGH — Every self-collision (`мутити`, `отвечаю`, `suka`, `кадр`, `сміття`, `канібалізм`, `потрібно`, `треба`, `роблять`, `pussycat`) verified directly against the 11 shipped files in this session.

**Research date:** 2026-12-03
**Valid until:** 2027-01-02 (30 days — pure-Go stdlib + pinned `go.mod` dependencies)
