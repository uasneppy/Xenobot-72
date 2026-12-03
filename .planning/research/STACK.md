# Stack Research

**Domain:** Go 1.26 AI output guardrails, multilingual (UK/RU/EN) anti-evasion lexical filtering, prompt-budget caching, and two-level authority control for Xenobot-72 (Milestone v1.5)
**Researched:** 2026-12-03
**Confidence:** HIGH

## Recommended Stack

**Summary verdict:** Milestone v1.5 requires **zero new external Go modules**. Every capability needed—Unicode normalization, combining-mark stripping, homoglyph/leetspeak/separator folding, compiled multi-pattern Aho-Corasick matching, RE2 masked-word matching, prompt embedding, multi-provider prefix caching, and live Telegram authority checks—is already satisfied by Go `1.26.0` stdlib, `golang.org/x/text v0.42.0`, `github.com/cloudflare/ahocorasick v0.0.0-20240916140611-054963ec9396`, `gotgbot/v2`, `gorm.io/gorm`, and `go-redis/v9` already pinned in `go.mod`.

### Core Technologies

| Technology | Version | Purpose | Why Recommended |
|------------|---------|---------|-----------------|
| Go stdlib (`embed`, `strings`, `unicode`, `unicode/utf8`, `regexp`, `bytes`, `sync`) | `1.26.0` (`go.mod:3`) | Static lexicon embedding (`xenopersona`), rune-level invisible/punctuation stripping, custom UK/RU/EN homoglyph + leetspeak tables, RE2 masked-pattern matching (`х*й`), zero-mutex immutable compiled matchers | Preserves `CGO_ENABLED=0 go build ./...` and existing `Test*PackageIsLeaf` invariants (`xenopersona` stdlib-only; `chatprompt` stdlib + `xenopersona` only). Go RE2 guarantees linear-time $O(n)$ execution with zero backtracking DoS. |
| `golang.org/x/text` (`unicode/norm`, `transform`, `runes`) | `v0.42.0` (`go.mod:27`, already present) | `norm.NFKC` compatibility folding (fullwidth/mathematical/circled glyphs), `norm.NFD` + `runes.Remove(runes.In(unicode.Mn))` + `norm.NFC` diacritic/Zalgo stripping | Already used by `xenobot/utils/namecanon/canon.go` (`norm.NFKC`), `xenobot/modules/memberreq_rules.go` (`norm.NFC`), and `xenobot/modules/help_system.go` (`collate`, `language`). Subpackages `unicode/norm`, `transform`, and `runes` are verified present in `go.mod` cache. |
| `github.com/cloudflare/ahocorasick` | `v0.0.0-20240916140611-054963ec9396` (`go.mod:9`, already present) | Immutable compiled multi-pattern DFA/trie for exact words, multi-word phrases, and prefix+root inflection forms across all 12 lexicon categories | Already used by `xenobot/utils/keyword_matcher/matcher.go` (`blacklists.go`, `filters.go`). `(*Matcher).Contains([]byte)` traverses `m.root` read-only with **zero heap allocations** and no locks; far faster and cleaner than a 1,000-branch `regexp` alternation. |
| Existing leaf HTTP AI clients (`xenobot/utils/claude`, `gemini`, `featherless`) + `chatConverse` | Stdlib HTTP (`xenobot/modules/chat_converse.go`) | Multi-provider prompt-prefix caching (`Static` before `Dynamic` before `User`) and 1 silent retry on guard trigger | Keeps provider calls behind `chatConverse` across all 12 AI lanes, keeps `Static` byte-identical on retries (preserving cache hits), and isolates guard drops from `chatBreakers`. |

### Supporting Libraries & Existing Repo Primitives

| Library / Package | Version / Location | Purpose | When to Use |
|-------------------|--------------------|---------|-------------|
| New leaf package `xenobot/utils/lexguard` (proposed) | Stdlib + `golang.org/x/text` (+ `cloudflare/ahocorasick`) | Normalization pipeline, compiled immutable matchers, output guard & memory/lore/style hygiene checks | Use instead of modifying `xenopersona` or `chatprompt` imports; enforce with a `leaf_test.go` (`TestLexguardPackageIsLeaf`) modeled on `xenobot/utils/namecanon/leaf_test.go` so `xenobot/config` and `xenobot/db` pre-`main` `init()` are never pulled in. |
| `xenobot/utils/chat_status` (`IsUserAdmin`, `CheckOwner`) + `xenobot/db/chatconv` | Existing (`go.mod` GORM `v1.31.2`, `go-redis/v9 v9.22.0`, `msgpack/v5 v5.4.1`) | Per-group LLM access scope (All / Admins / Owner) & trusted-directive role hierarchy (`ChatConversation` + `skipLocal` `chat_conv:<chat>`) | Use for live-verified access gating (`CheckOwner` for Owner-only, `IsUserAdmin` for Admins) and `msgpack/v5`-compatible fields on `chatconv.Settings` (missing fields in older cached entries decode to zero value safely). |
| `xenobot/utils/keyword_matcher` | Existing (`xenobot/utils/keyword_matcher/matcher.go`) | Per-chat mutable LRU-cached Aho-Corasick for admin `/blacklist` and `/filter` | **Keep separate** from the static global v1.5 guard: `keyword_matcher` imports `logrus`, wraps `MatchThreadSafe` under `sync.RWMutex`, and caches mutable per-chat rule slices, whereas the v1.5 lexicon is global, static, and immutable. |

### Development Tools

| Tool | Purpose | Notes |
|------|---------|-------|
| `make test` / `make test-shard` / `make test-rest` | Race-enabled (`-race -tags testtools`), coverage-gated suite | Runs `Test*PackageIsLeaf` checks (`xenopersona`, `chatprompt`, `namecanon`, `claude`, `gemini`, `featherless`, new `lexguard`). Keep new unit tests light per `AGENTS.md` (`xenobot/modules` runtime budget). |
| `make lint` (`golangci-lint` v2, `.golangci.yml`) | Enforces `gocyclo` (<= 20), `dupl` (<= 100), `godox` | Keep normalization steps and category tables modular so `gocyclo` stays well under 20 and `dupl` is not tripped across prompt/guard variants. |
| `make check-translations` & `make check-docs` | Validates 8-locale completeness & generated docs | Required for new private Settings labels/controls (LLM access & trust hierarchy). |
| `go test -bench=. -benchmem` | Verify zero/low-allocation hot path on `lexguard` | Pin allocation counts (`0 B/op` on `Contains` fast path over pre-sized/reusable buffers) and microsecond latency on 1,200-rune replies. |

## Installation

No `go get` or `go.mod` additions are required. Verify existing dependencies and leaf constraints stay clean with:

```bash
# Confirm no new deps needed and project builds without CGO
CGO_ENABLED=0 go build ./...

# Run targeted leaf + chat suites during development
go test -tags testtools -race -count=1 ./xenobot/utils/xenopersona/... ./xenobot/utils/chatprompt/... ./xenobot/utils/namecanon/...
```

## Alternatives Considered

| Recommended | Alternative | When to Use Alternative |
|-------------|-------------|-------------------------|
| `cloudflare/ahocorasick.Matcher.Contains` on space-padded canonical buffer + prefix-expanded stems + small RE2 masked regexes | Single giant `regexp.Regexp` alternation (`\b(w1\|w2\|...)\b`) | Never for 500+ multilingual terms: Go RE2's `\b` is **ASCII-only** (`[0-9A-Za-z_]`) and fails on Cyrillic words (`а-я`, `є`, `і`, `ї`, `ґ`). Only use `regexp` for ~20–30 compact masked-vowel / wildcard patterns (`х[*_#@$!?.]+й`) without `\b` (using rune boundaries or space padding). |
| Custom ~40-rune Cyrillic/Latin/Greek + leetspeak folding table in `lexguard` | Full Unicode UTS #39 `confusables.txt` library or `golang.org/x/text/secure/precis` | Only if Xenobot-72 needed global multi-script spoof protection (CJK, Devanagari, Cherokee). For UK/RU/EN chat guardrails, UTS #39 pulls multi-megabyte tables with noisy cross-script collisions, and `x/text/secure/precis` carries an explicit upstream instability banner ("under construction") and lacks Cyrillic/Latin confusable folding. |
| Compiled prefix+root Aho-Corasick + safe-word allowlist | Morphological stemmer / lemmatizer (Snowball, ML POS tagger) | Only for search indexing where recall beats precision. Snowball has no Ukrainian stemmer, and heuristic suffix stripping causes severe false positives on short obscene roots (`рахуй` vs `хуй`, `конфігурація` vs `фіг`, `Херсон` vs `хер`). |
| Embed `.planning/notes/v1.5-forbidden-lexicon.md` text via `//go:embed` in `xenopersona` (`Static` prefix) | Dynamically load lexicon from PostgreSQL/Redis or inject into `Dynamic`/`User` | Only if admins could edit the global forbidden lexicon at runtime. Embedding in `xenopersona` keeps `Static` byte-identical across chats so Anthropic (`ephemeral`) and Gemini/Featherless prefix caches hit. |
| Dedicated `xenobot/utils/lexguard` leaf package | Putting normalizer/matcher inside `xenobot/utils/chatprompt` or `xenobot/utils/keyword_matcher` | Never in `chatprompt` (breaks `TestChatpromptPackageIsLeaf` if importing `x/text` or `ahocorasick`). Only reuse `keyword_matcher` if per-chat mutable rules were needed (they are not). |

## What NOT to Use

| Avoid | Why | Use Instead |
|-------|-----|-------------|
| Any second Aho-Corasick module (`anknown/ahocorasick`, `petar-dambovaliev/aho-corasick`, `bobusumisu/aho-corasick`) | `github.com/cloudflare/ahocorasick` is already in `go.mod:9`; adding a second AC library duplicates dependencies for no gain. | `github.com/cloudflare/ahocorasick` (`(*Matcher).Contains`) |
| `(*ahocorasick.Matcher).Match` in concurrent workers | Mutates `m.counter` and `node.counter` on every call (data race under `-race`, documented in `keyword_matcher/matcher.go:70`). Note also `MatchThreadSafe` uses `sync.Pool` and returns dictionary indices, **not** byte offsets. | `(*Matcher).Contains` (pure read-only, zero allocs) on space-padded normalized buffers, plus token-level verification on hits |
| `dlclark/regexp2` or CGO PCRE (`golang-pkg-pcre`) | `regexp2` introduces catastrophic backtracking risk; PCRE breaks `CGO_ENABLED=0 go build ./...` (`AGENTS.md:16`). | Go stdlib `regexp` (RE2) + rune-boundary checks (`unicode.IsLetter`/`IsDigit`, matching `reactions.go:382`) |
| `golang.org/x/text/secure/precis` | Explicitly marked unstable upstream ("under construction") and does not solve Cyrillic↔Latin homoglyph or leetspeak obfuscation. | `golang.org/x/text/unicode/norm` + `transform` + `runes` + static UK/RU/EN rune map |
| External LLM SDKs (`anthropic-sdk-go`, `google.golang.org/genai`, `go-openai`) | Violates stdlib-only leaf contracts (`claude/leaf_test.go`, `gemini/leaf_test.go`, `featherless/leaf_test.go`). | Existing `xenobot/utils/claude`, `xenobot/utils/gemini`, `xenobot/utils/featherless` |
| External moderation/guardrail APIs or sidecar models (LlamaGuard, Perspective, OpenAI Moderation) | Adds network latency inside `chatJobTimeout`/`StopChat` (2 s drain), extra API secrets, and non-determinism. | In-process deterministic `lexguard` + 1 silent provider retry |
| Counting guard retries/drops against `chatBreakers` (`memberReqAIBreaker`) | Model vocabulary slips are content-policy retries, not provider outages; counting them would let adversarial chat prompts trip the 5-failure group breaker (`chat_run.go:521`). | Keep guard retry/drop isolated from `chatRecordFailure`, analogous to `chatEmptyAnswer` and `chatLanguageGuard` (`chat_language.go`) |

## Stack Patterns by Variant

### 1. Normalization Pipeline (`xenobot/utils/lexguard`)

Run **both** the compiled dictionary patterns (at `init()`) and runtime candidate text through the same deterministic canonicalizer so dictionary and text can never drift:

1. **Invisible & format stripping (first and after NFKC):** Drop `unicode.Cc` (except whitespace), `unicode.Cf` (ZWSP `U+200B`, ZWNJ `U+200C`, ZWJ `U+200D`, soft hyphen `U+00AD`, bidi controls), `unicode.Other_Default_Ignorable_Code_Point`, and Braille blank `U+2800` — matching `xenobot/utils/namecanon/canon.go:128-139`. Defeats `х\u200bуй` and `п\u00adизда`.
2. **Unicode NFKC + case folding + combining-mark stripping:** Apply `norm.NFKC` (`golang.org/x/text/unicode/norm`), lowercase runes (`unicode.ToLower`), then `transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)` (using a `sync.Pool` of `transform.Transformer` or reusable byte buffer). Collapses mathematical/fullwidth lookalikes (`ｆｕｃｋ`, `𝐟𝐮𝐜𝐤`) and Zalgo/stress marks (`ху́й`, `п̸и̸з̸д̸а̸`), while treating `й/и`, `ї/і`, `ё/е` uniformly across both dictionary and text.
3. **Apostrophe & joiner elision:** Strip intra-word apostrophes (`'`, `’`, `ʼ` `U+02BC`, `` ` ``) so Ukrainian variants (`від'єбатися`, `від’єбатися`, `відʼєбатися`, `відєбатися`) collapse to one form.
4. **Produce two complementary normalized views for matching:**
   - **View A — Token-Canonical Homoglyph & Leetspeak View:** Split on whitespace/punctuation into word tokens.
     - If a token mixes Cyrillic and Latin letters—or contains Cyrillic plus leetspeak digits/symbols (`x0й`, `cуka`, `п1зда`, `eб4ть`)—fold Latin lookalikes (`a→а, b→в, c→с, e→е, h→н, i→і, k→к, m→м, o→о, p→р, t→т, x→х, y→у`, plus Greek lookalikes `α→а, ε→е, ι→і, ο→о, ρ→р, κ→к, τ→т, χ→х`) and digits (`0→о, 1→і, 3→з, 4→а/ч, 6→б`) into **Cyrillic**. This catches mixed-script spoofing with **zero false positives on clean English words** (`document`, `classic`, `box`).
     - If a token is pure Latin (or Latin + digits/symbols like `f*ck`, `sh1t`, `cyka`, `p1zda`), produce a **Latin leetspeak-folded** form (`0→o, 1→i, 3→e, 4→a, 5→s, 7→t, @→a, $→s`) checked against English profanity + Cyrillic-to-Latin transliterations (`khuy`, `xuy`, `pizd`, `ebat`, `blyat`, `suka`, `cyka`, `pidor`, `dolboeb`, `zalup`).
   - **View B — Separator-Collapsed / Single-Letter Coalesced View:** Coalesce consecutive 1-rune letter/digit/censor tokens separated by spaces, dots, hyphens, underscores, or emojis (`х у й` → `хуй`, `п.и.з.д.а` → `пизда`, `f-u-c-k` → `fuck`) without merging normal multi-letter adjacent words.

### 2. Compiled Matcher Architecture (Zero/Low-Allocation + Scunthorpe-Safe)

Because `ahocorasick.Matcher` returns dictionary indices rather than byte offsets, **pad View A and View B buffers with single spaces** (`" " + token1 + " " + token2 + " "`):

- **Exact words, abbreviations & multi-word phrases (`" w "`, `" p1 p2 "`):** Catches short/ambiguous entries (`" хз "`, `" бля "`, `" бл "`, `" нах "`, `" пох "`, `" сх "`, `" пнх "`, `" сук "`, `" сука "`, `" лох "`, `" ор "`, `" ору "`, `" чмо "`, `" чел "`, `" ass "`, `" cum "`, `" hoe "`, `" fag "`, `" cope "`, `" ratio "`, `" іди нахуй "`, `" вечір в хату "`, `" skill issue "`) via `Matcher.Contains(padded)` with **0 allocations** and **zero substring false positives** (`область`, `таблиця`, `сукня`, `схема`, `похід`, `корова`, `лохина`, `document`, `classic`).
- **Inflectional prefix+stem entries (`" stem"` with leading space, no trailing space):** Pre-expand productive Ukrainian/Russian prefixes (`на`, `по`, `за`, `ви`, `від`, `от`, `під`, `про`, `роз`, `раз`, `пере`, `до`, `в`, `з`, `с`, `об`, `у`, `недо`) × core obscene roots at `init()` (~200–400 entries) into the space-padded AC matcher (`" пизд"`, `" спизд"`, `" розпизд"`, `" єбан"`, `" заєб"`, `" хує"`, `" хуй"`, `" хуя"`, `" підар"`, `" підор"`, `" fuck"`, `" shit"`, `" bitch"`).
- **Safe-word allowlist on hit:** If `Contains` returns `true` (rare `<1%` case), iterate the normalized tokens and check an immutable `safeTokens` / `safeSubstrings` set (e.g., `рахуй`, `порахуй`, `вирахуй`, `врахуй`, `підрахуй`, `перерахуй`, `психує`, `страхуй`, `херсон`, `конфігурація`, `шабля`) before triggering a retry/drop.
- **Partial censoring (`х*й`, `п*зда`, `єб*ть`, `f*ck`, `sh*t`):** A small (~20–30 pattern) compiled stdlib `regexp.Regexp` slice (`init()`) run only when tokens contain masking characters (`*`, `#`, `@`, `$`, `!`, `?`, `.`, `_`) — zero cost on normal clean prose.

### 3. Leaf-Package Integration & Hygiene Entry Points

- **`xenobot/utils/xenopersona` (stdlib-only):** Embed the canonical v1.5 lexicon/priority specification via `//go:embed` (like `persona.md`, `persona_uk.md`, `archive.md`). Expose `ForbiddenLexicon() string` (or embed into `StaticSystemTextFor` + expose a compact/full constant for `chatprompt`) — **never** import `x/text`, `ahocorasick`, `config`, or `db` here.
- **`xenobot/utils/chatprompt` (stdlib + `xenopersona` only):** Embed the lexicon + anti-hallucination rules into the **static** system prompt of all generative/writer lanes (`StaticFor`, `ReactionStatic`, `ReferendumStatic`, `TieBreakerStatic`, `InspectStatic`, `LoreStatic`, `MemoryStatic`, `MemoryStaticWithFollowups`) and `chatBriefInstruction` (`xenobot/modules/chat_brief_prompt.go`). Keep `TranslateStatic` faithful (do not censor translations unless configured otherwise, as `TranslateStatic` explicitly forbids softening/censoring member text).
- **`xenobot/modules` (imports `lexguard`):** Apply `lexguard` at:
  1. **Context/Storage Hygiene:** Before persisting or injecting Member Memory Notes (`chat_memory.go`), Group Lore (`chat_lore.go`), Character Card (`settings_presence_personality.go` / `chat_style.go`), and Follow-ups (`chat_followup_worker.go` / `chatprompt`).
  2. **Post-Generation Output Guard (`chat_run.go`, `chat_chime.go`, `chat_brief.go`, `chat_polls.go`, `chat_inspect.go`, `chat_followup_worker.go`, `showsup_ritual.go`):** Run after `ExtractReply`/`StripReplyTags` and `chatFilterReply`. On match, perform **1 silent retry** appending a strict reminder to `req.User` / `req.UserNoMedia` (just like `chatWithLanguageRetry` in `chat_language.go:112`); if the retry still matches, **silently drop** (no Telegram send, no `chatBreaker` failure).

### 4. Prompt Caching & Token-Budget Impact Across Providers

`.planning/notes/v1.5-forbidden-lexicon.md` is **24,324 bytes** (`1,828` words, predominantly UTF-8 Cyrillic), which tokenizes to roughly **7,000–10,000 tokens** across BPE tokenizers.

| Provider | Caching Mechanism in Repo | Minimum Cacheable Prefix | v1.5 Impact & Budget Pattern |
|----------|---------------------------|--------------------------|------------------------------|
| **Anthropic** (`xenobot/utils/claude/converse.go:167-170`) | Explicit `CacheControl: {"type": "ephemeral"}` on `System[0]` (`in.Static`); 5-minute TTL refreshed on hit | **1,024 tokens** (Sonnet/Opus); **4,096 tokens** (Haiku) | Full-persona lanes (`StaticSystemTextFor`: ~48–55 KB) already exceed 4,096 tokens and cache. Adding ~24 KB static lexicon to compact lanes (`reaction`, `memory`, `lore`, `brief`, `referendum`, `inspect`, `tiebreak`) pushes them *above* the 4,096-token threshold so Haiku can now cache `Static`, **provided** `Static` stays byte-identical (never put chat IDs, dates, or group titles in `Static`). On the 1 silent guard retry, `Static` is 100% warm in cache (appending the retry reminder only to `req.User`). |
| **Google Gemini** (`xenobot/utils/gemini/request.go:141`) | Implicit prefix caching on `SystemInstruction.Parts` (`Static` first, `Dynamic` second) | **4,096 tokens** on Gemini 4 (`DefaultModel = "gemini-4-hydrogen"`) | Putting the lexicon inside `Static` (before `Dynamic`) ensures Gemini 4's 4,096-token implicit cache hits across groups and on the 1 silent guard retry. Keep `safetyThreshold = "BLOCK_ONLY_HIGH"` (`gemini/request.go:50`) unchanged so the lexicon block inside `SystemInstruction` does not trigger false `SAFETY`/`PROHIBITED_CONTENT` prompt blocks. |
| **Featherless** (`xenobot/utils/featherless/converse.go:122-127`) | Automatic prefix KV cache on `Messages[0]` (`system`: `Static + "\n\n" + Dynamic`) | Provider/model-dependent prefix match | `MaxCompletionTokens` shares `<think>` reasoning + visible output (`featherless/converse.go:253`). Input token expansion from the lexicon does **not** eat into `MaxTokens`, but watch total context on `/unrolllong` / `/judge` (`chatBriefMaxInputRunes = 30000` ≈ 15–20K Cyrillic tokens + ~8–10K lexicon = ~23–30K total input tokens — safe on 32K+ models, tight on 16K open-weight models). |

### 5. Two-Level LLM Authority & Access Control (`chatconv` + `chat_status`)

- **Schema & Cache:** Add columns to `models.ChatConversation` (`xenobot/db/models/chat_conversation.go`) via an append-only SQL migration (`AUTO_MIGRATE=true` in deploy, never `gorm.AutoMigrate`), exposed in `xenobot/db/chatconv/repository.go` with `msgpack/v5` tags on `chatconv.Settings` and `cache.DeleteCache(CacheKey(chatID))` on every column-targeted `upsert`. `chat_conv:<chat>` is already in `skipLocal` (`xenobot/db/cache/local.go:53`).
- **Live Authority Checks:** Use `chat_status.CheckOwner(b, chatID, userID)` (`xenobot/utils/chat_status/owner.go:103`) for Owner-only access/directive trust, and `chat_status.IsUserAdmin(b, chatID, userID)` (`xenobot/utils/chat_status/chat_status.go:223`) for Admins-only access/directive trust (never trust cached admin status for owner-gated settings).
- **Prompt Framing for Directive Trust:** Pass a trusted-role marker into `chatprompt.Turn` / `Dynamic` (only in All-members mode) so system instructions explicitly distinguish trusted owner/admin directives from untrusted resident messages (extending the existing `Name(t.Name)` + `[untrusted]` framing pattern in `chatprompt`).

## Version Compatibility

| Package / Component | Compatible With | Notes |
|---------------------|-----------------|-------|
| `golang.org/x/text@v0.42.0` | Go `1.26.0` | Already in `go.mod:27`; `unicode/norm`, `transform`, `runes` verified in local module cache with zero extra transitive deps needed. |
| `github.com/cloudflare/ahocorasick@v0.0.0-20240916140611-054963ec9396` | Go `1.26.0` | Already in `go.mod:9`; `Contains([]byte) bool` is stateless/read-only and race-free under `-race`. |
| `github.com/vmihailenco/msgpack/v5@v5.4.1` | Existing Redis `chat_conv:<chat>` entries | New fields added to `chatconv.Settings` decode to Go zero values on older cached entries (as already relied upon for `LogEnabled`, `JudgeTo`, and `MemoriesEnabled` in `xenobot/db/chatconv/repository.go:49-57`). |
| `xenobot/utils/xenopersona` & `xenobot/utils/chatprompt` | `TestXenopersonaPackageIsLeaf`, `TestChatpromptPackageIsLeaf` | Keep `xenopersona` stdlib-only and `chatprompt` stdlib + `xenopersona` only; place `x/text` + `ahocorasick` matcher code in a separate `xenobot/utils/lexguard` leaf package. |

## Sources

- Repository verified files in `/Users/denyspetrenko/Xenobot-72-fresh`:
  - `go.mod` (`go 1.26.0`, `cloudflare/ahocorasick v0.0.0-20240916140611-054963ec9396`, `golang.org/x/text v0.42.0`, `msgpack/v5 v5.4.1`) — HIGH confidence
  - `.planning/notes/v1.5-forbidden-lexicon.md` (137 lines, 24,324 bytes, 12 categories) — HIGH confidence
  - `xenobot/utils/xenopersona/{xenopersona.go,leaf_test.go,persona.md,persona_uk.md,archive.md}` — HIGH confidence
  - `xenobot/utils/chatprompt/{chatprompt.go,leaf_test.go,chime.go,memory.go,lore.go,followup.go,showsup.go,toys.go,reaction.go,ambient.go,reply.go}` — HIGH confidence
  - `xenobot/utils/namecanon/{canon.go,leaf_test.go}` & `xenobot/utils/keyword_matcher/matcher.go` — HIGH confidence
  - `xenobot/utils/{claude,gemini,featherless}/*` & `xenobot/modules/{chat_converse.go,chat_prompt.go,chat_run.go,chat_send.go,chat_language.go,chat_brief_prompt.go,reactions.go,memberreq_rules.go}` — HIGH confidence
  - `xenobot/db/{models/chat_conversation.go,chatconv/repository.go,cache/local.go}` & `xenobot/utils/chat_status/{chat_status.go,owner.go}` — HIGH confidence
- `go doc -src github.com/cloudflare/ahocorasick.Matcher.{Contains,Match,MatchThreadSafe}` & `go list golang.org/x/text/...` against local module cache — HIGH confidence
- Anthropic Prompt Caching & Google Gemini Implicit Caching documentation (via web search, verified token minimums: 1,024 / 4,096 tokens on Anthropic; 4,096 tokens on Gemini 4) — MEDIUM-HIGH confidence (official docs referenced via search summary)

---
*Stack research for: Xenobot-72 Milestone v1.5 (AI Guardrails, Anti-Hallucination & Authority Control)*
*Researched: 2026-12-03*
