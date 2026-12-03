# Project Research Summary

**Project:** Xenobot-72 — Milestone v1.5 (AI Guardrails, Anti-Hallucination & Authority Control)
**Domain:** Go 1.26 Telegram group-management monolith with multi-provider LLM lanes (Anthropic, Google Gemini, Featherless AI), multilingual (UK/RU/Surzhyk/EN) deterministic output filtering, and live Telegram authority control
**Researched:** 2026-12-03
**Confidence:** HIGH

## Executive Summary

Milestone v1.5 hardens all 12 existing `chatConverse`-backed AI lanes in Xenobot-72—Conversations, Chime-ins, Follow-ups, Daily Rituals, Briefs & `/judge`, `/referendum`, Poll Tie-Breakers, `/inspect`, `🤓` Translate, AI Reactions, Member Memory writer, and Group Lore writer—against unwanted vocabulary adoption, hallucinations, and unauthorized or prompt-injected steering. Research across the codebase confirms that **zero new Go module dependencies** are needed: Go `1.26.0` stdlib, `golang.org/x/text v0.42.0` (`unicode/norm`, `transform`, `runes`), `github.com/cloudflare/ahocorasick` (`(*Matcher).Contains`), `gotgbot/v2`, GORM/PostgreSQL, and Redis (`msgpack/v5`) already pinned in `go.mod` provide every primitive required for a pure-Go normalizer, zero-allocation matcher, prompt-cached system rules, and live Telegram role verification.

The recommended architecture pairs a **prompt-level behavioral & anti-hallucination layer** (`xenopersona` + `chatprompt`) with a **deterministic post-generation and storage-hygiene Go guard** in a new leaf package (`xenobot/utils/lexguard`, named `chatguard` in architectural sketches—standardize on `lexguard` to avoid collision with `modules/chat_guard.go`). Every user-facing AI reply is parsed first (`ExtractReply`, `StripReplyTags`, `Parse*JSON`), checked deterministically for 12-category vocabulary across Unicode confusables, leetspeak, separators, and partial masking, retried silently at most once on violation, and silently dropped on repeat violation without ever mutating `chatBreakers` or exhausting `StopChat`'s 2-second drain. In parallel, two-level LLM authority (`All`/`Admins+Approved`/`Admins`/`Owner` access scope + `Admins+Owner`/`OwnerOnly` directive trust in `All` mode) extends `models.ChatConversation` (`chatconv`, kept strictly outside Backup and `copy_settings.go`), enforces live `lockdownLiveMember` verification across every AI entrypoint, and lives on a dedicated sub-page under Owner-only private Settings `p` so existing 8-row keyboard and 4096-unit locale ceilings remain intact.

The primary technical risks are (1) **Scunthorpe false-positive collisions** in Ukrainian/Russian/English (e.g., `страхування`, `команда`, `новинах`, `цей блок`, `document`, `assume`) if flat substring matching or ASCII-only `\b` is used, (2) **prompt-size, caching, and "pink elephant" regressions** from how `.planning/notes/v1.5-forbidden-lexicon.md` (~24.3 KB / ~14.3k runes) is embedded into `xenopersona` vs enforced in Go, (3) **stacked retries / breaker trips / `StopChat` timeouts** on single-worker lanes (`chatChime`, `chatBrief`, `chatMemory`, `chatLore`), and (4) **Telegram `429` storms, `SenderChat`/`777000` spoofing, rolling-deploy `msgpack` zero-value regressions, and `pt.yml` `chat_help_msg` overflow** (currently 17 UTF-16 units below the 3,996 test ceiling). All four risks have concrete, codebase-verified mitigations ready for phased implementation.

## Key Findings

### Recommended Stack

Milestone v1.5 requires **zero new external Go packages** and preserves `CGO_ENABLED=0 go build ./...` alongside all existing `Test*PackageIsLeaf` invariants (`xenopersona` stdlib-only; `chatprompt` stdlib + `xenopersona` only). See [STACK.md](file:///Users/denyspetrenko/Xenobot-72-fresh/.planning/research/STACK.md).

**Core technologies:**
- **Go `1.26.0` stdlib (`embed`, `strings`, `unicode`, `regexp`, `sync`)**: Static prompt embedding, rune-level invisible/punctuation stripping, custom UK/RU/EN homoglyph + leetspeak tables, and linear-time RE2 patterns (`~20–30` masked-vowel regexes without `\b`) — zero CGO and zero backtracking DoS.
- **`golang.org/x/text` (`v0.42.0`, `unicode/norm`, `transform`, `runes`)**: `norm.NFKC` compatibility folding + `norm.NFD` → `runes.Remove(runes.In(unicode.Mn))` → `norm.NFC` diacritic/Zalgo stripping — already used in `xenobot/utils/namecanon/canon.go` and `memberreq_rules.go`.
- **`github.com/cloudflare/ahocorasick` (`v0.0.0-20240916140611-054963ec9396`)**: Immutable compiled DFA queried via read-only, zero-allocation `(*Matcher).Contains([]byte)` on space-padded canonical buffers (`Match` mutates counters and races under `-race`; `MatchThreadSafe` allocates via `sync.Pool` and returns pattern indices only). Keep separate from per-chat mutable `keyword_matcher`.
- **Existing AI clients (`claude`, `gemini`, `featherless`) + `chatConverse`**: Keeps Anthropic `CacheControl: ephemeral` (`1,024`/`4,096`-token minimums), Gemini implicit prefix caching (`4,096` tokens on Gemini 4), and Featherless KV prefix reuse intact by keeping `Static` 100% byte-identical across chats and appending guard-retry reminders only to `req.User` / `req.UserNoMedia`.
- **Existing `chatconv` + `chat_status` / `lockdownLiveMember` (`gorm`, `go-redis/v9`, `msgpack/v5`)**: Append-only PostgreSQL migration on `chat_conversations` with `skipLocal` Redis invalidation (`cache.DeleteCache`) and live Telegram role checks.

### Expected Features

Every feature across the five v1.5 pillars maps cleanly to existing Xenobot-72 lanes, while explicit anti-features prevent UX noise, DoS via `chatBreakers`, and privilege leaks. See [FEATURES.md](file:///Users/denyspetrenko/Xenobot-72-fresh/.planning/research/FEATURES.md).

**Must have (table stakes):**
- **Canonical 12-category lexical prohibition & anti-bypass prompt rules** across `xenopersona` (EN/UK) and all compact `chatprompt` lanes, with Category 12 behavior-over-adaptation priority strictly above `Tone`, `CharacterCard`, `StyleLine`/`ReplyStyleLine`, `MemorySection`, `LoreSection`, and `ambient` chatter, plus non-preachy neutrality and Section 12 medical/scientific permissions.
- **Deterministic post-generation Telegram delivery guard** normalizing invisible/bidi runes, NFKC, Cyrillic↔Latin/Greek homoglyphs, leetspeak, apostrophes, and separator/censor tokens (`х*й`, `х у й`, `п.и.з.д.а`), backed by **1 silent retry then silent drop** across all delivery lanes without ever calling `chatRecordFailure`.
- **Memory, Lore & Follow-up persistence hygiene** filtering offending items out of `chatMemoryAcceptNotes`, `chatFollowupStore`, and `chatLoreAcceptItems` (and on read) plus validating `CharacterCard`, `ChimeTopics`, `ReactTopics`, and `BotNames` in `db/presence`.
- **Three-way anti-hallucination**: (a) strict grounding in `history`/`ambient`/`quoted`/`memory`/`lore`/brief transcripts with zero fabricated quotes, (b) code-owned Xenobot-72 command/feature/settings fact sheet preventing GroupHelp command hallucinations, and (c) honest uncertainty on unknown real-world facts (updating `# Two kinds of question` in `persona*.md`).
- **Two-level Owner-only LLM authority & access control**: Level 1 live-verified Access Mode (`All` / `Admins+Approved` / `Admins` / `Owner`) gating *all* AI entrypoints (including `/unroll*` and `chat_react.go`), plus Level 2 Directive Trust (`Owner only` vs `Admins + Owner`) in `All` mode via live role tagging in `chatprompt`, surfaced in Owner-only private Settings under `p` across all 8 locales.

**Should have (competitive / low-cost):**
- **Category-aware medical/scientific & UK/RU/EN Scunthorpe exception list** validated against a golden multilingual corpus and Xenobot-72's own `persona*.md` / `archive.md` / `locales/*.yml` assets.
- **Explicit `🤓` Translate (`TranslateStatic`) alignment** resolving its current *"Do not soften, censor or improve"* instruction so toxic source messages are translated neutrally/euphemistically instead of causing mystery drops or latch-release loops.
- **Short-TTL / post-cheap-gate live-authority memoization** avoiding Telegram `429` bursts in active groups, plus an **automated command-manifest drift test** against `DefaultHelpRegistry()`, and **zero-PII atomic guardrail counters** in developer `/stats`.

**Defer (v2+):**
- v1.4 Phase 40 *Bigger Bets* (voice replies, small games, AI welcome — explicitly deferred in `PROJECT.md`).
- Per-group custom allowed/blocked vocabulary overrides (deliberately excluded so group admins cannot weaken the global 12-category safety floor).

### Architecture Approach

Milestone v1.5 layers three governance and defense planes onto the existing `chatprompt` → `chatConverse` → `chatFilterReply` / storage / Telegram pipeline with **zero new goroutine pools, zero new shutdown drains, and zero `main.go` changes**. See [ARCHITECTURE.md](file:///Users/denyspetrenko/Xenobot-72-fresh/.planning/research/ARCHITECTURE.md).

**Major components:**
1. **`xenobot/utils/lexguard` (new pure leaf package)**: Holds the canonical 12-category dictionary, multi-view normalizer, tiered Aho-Corasick + RE2 + safe-word matcher, and `leaf_test.go` (allowing only stdlib + `x/text` + `ahocorasick`; zero `config`/`db`/`logrus`). Imported by both `db/presence` and `modules`.
2. **`xenobot/utils/xenopersona` & `xenobot/utils/chatprompt` (modified leaves)**: Carry static 12-category lexical rules, behavior-over-adaptation priority, 3-scope anti-hallucination rules + Xenobot-72 fact sheet, non-imitating framing on `ambient`/`memory`/`lore`/`CardBlock`, and `TrustTier` (`TrustUnset`/`TrustTrusted`/`TrustUntrusted`) framing in `Dynamic()`.
3. **`xenobot/modules/chat_guard.go` + 12 AI lane hooks**: Executes deterministic `lexguard` checks *after* `Parse*JSON`, `<think>` stripping, and `ExtractReply`/`StripReplyTags`, coordinates 1 silent guard retry within remaining job timeout and `StopChat` `root.Err()`, and silently drops on repeat violation with zero `chatBreakers` mutation.
4. **`xenobot/db/chatconv` + `modules/chat_authority.go` + `settings_chat_authority.go`**: Extends `chat_conversations` (`audience` `0..3`, `trust_level` `0..1`, excluded from `db/backup` and `copy_settings.go`), enforces live `lockdownLiveMember` verification (rejecting `777000` and anonymous `SenderChat` without proof tap), and exposes a dedicated `p` sub-page keeping `settings_chat.go` within its 8-row ceiling.

### Cross-Research Tensions & Trade-Offs (Must Resolve in Planning)

Research uncovered four explicit tensions across the four research documents and `.planning/notes/v1.5-forbidden-lexicon.md` that the roadmapper and phase plans must treat as deliberate decisions:

1. **Full ~24.3 KB Lexicon in `xenopersona` vs. Compact Policy in Prompts + Full Dictionary in Go (`STACK.md`/`ARCHITECTURE.md` vs. `PITFALLS.md` vs. Owner Note)**
   - *Owner Note (`.planning/notes/v1.5-forbidden-lexicon.md:3`):* Explicitly states *"Do not summarize, truncate, or drop entries from this specification without explicit owner approval."*
   - *`STACK.md` & `ARCHITECTURE.md`:* Propose embedding the full `~14,273`-rune (`~24.3 KB`, `~3,568` runes/4 tokens, `~7–10K` Cyrillic BPE tokens) spec via `//go:embed` into `xenopersona`'s `StaticSystemText`/`StaticSystemTextFor`, bumping `TestStaticSystemTextSize` and `TestUkrainianPersonaHasNothingThatVaries` from `12,000` to `20,000` tokens (keeping compact `chatprompt` lanes like `ReactionStatic < 3000B` on a compact summary block). `STACK.md` notes this even pushes compact Anthropic Haiku lanes above its `4,096`-token cache threshold if embedded there, though `ARCHITECTURE.md` keeps compact lanes compact.
   - *`PITFALLS.md`:* Warns strongly against dumping 400+ slur examples into *any* system prompt because (a) it breaks `TestStaticSystemTextSize` (`<= 12,000` tokens) and `TestReactionPrompts` (`< 3,000` bytes), (b) adds ~7–10K input tokens per cache miss and crowds 16K Featherless models during `30,000`-rune `/unrolllong` calls (`~23–30K` tokens), and (c) induces "pink elephant" negative-constraint priming and Featherless `content_filter` (`OutcomeRefused`) drops.
   - *Recommended Resolution:* **Never truncate or drop a single entry from the deterministic Go guard (`lexguard`)** — 100% of all 12 categories and entries live untruncated in `lexguard` + golden tests. For the **system prompt layer**, present this binary choice to the owner at Phase 2 `discuss-phase`: **(a) Owner-approved compact prompt policy** (all 12 categories described clearly with representative boundary examples in `persona*.md`, keeping `xenopersona <= 12,000` tokens and zero "pink elephant" priming) **or (b) Literal `//go:embed` in `xenopersona`** with `xenopersona_test.go` ceiling raised to `20,000` (while compact lanes use a compact guardrail block so `ReactionStatic < 3000B` holds).

2. **`🤓` Translate & `/unroll*`/`/judge` Faithfulness vs. Hard Lexical Drop (`FEATURES.md` vs. `PITFALLS.md`)**
   - `TranslateStatic` currently forbids softening or censoring member text, which clashes with a deterministic post-gen drop if a member translates or summarizes a message containing mild slang.
   - *Resolution:* Update `TranslateStatic` and `chatBriefInstruction` to translate/summarize meaning neutrally without reproducing verbatim slurs/profanity (redacting/euphemizing quoted profanity), and **keep** the 24h `showsUpTranslateLatchKey` when a translation still drops after 1 retry so toxic source messages cannot trigger infinite retry loops.

3. **Memory/Lore Guard Retry vs. Deterministic Drop-Only (`ARCHITECTURE.md` vs. `PITFALLS.md`)**
   - `chatMemoryJobTimeout` is only `50s` against `ConverseTimeout = 40s`, and both `chat_memory` and `chat_lore` have single workers (`workerCount = 1`).
   - *Resolution:* In `chatMemoryAcceptNotes`, `chatFollowupStore`, and `chatLoreAcceptItems`, prefer **deterministic Go filtering** (drop offending items on write AND on read, preserving clean items at zero extra LLM latency), reserving an optional LLM retry only if `time.Until(deadline) >= 15s`.

4. **Rolling-Deploy `msgpack` Compatibility & `chatconv.Audience` Encoding (`ARCHITECTURE.md` vs. `PITFALLS.md`)**
   - Expanding `Audience` (`0..1` → `0..3`) and adding `TrustLevel` (`msgpack:"t"`) on `chatconv.Settings` can cause v1.4 replicas sharing Redis (`chat_conv:<chat>`) to misread `Audience = 2/3` or write structs missing `t`.
   - *Resolution:* Verify v1.4 `chatAudienceAllows` semantics, ensure Go zero-values on new `msgpack` fields are safe/fail-closed (or dual-write/version `chatconv.CacheKey` if needed), and add `TestChatConvMsgpackCompat` decoding v1.4 payloads into the v1.5 struct.

### Critical Pitfalls

1. **Scunthorpe / Substring & Script Collisions** — Go RE2 `\b` is ASCII-only and matches inside Cyrillic words; naive stems collide with `страхування`, `команда`, `художник`, `оселитися`, `у новинах`, `цей блок` (`persona_uk.md`), `document`, `assume`. **Avoidance:** Tier detection into (A) unambiguous stems + safe-word allowlist, (B) strict Unicode whole-word boundaries for 2–3 char abbreviations (`хз`, `бл`, `нах`, `ор`, `сук`), and (C) prompt-governed Section 12 medical/homonym rules + explicit vulgar collocations; fold confusables per-token into the target script only; assert zero self-collisions on `persona*.md`, `archive.md`, and `locales/*.yml`.
2. **Prompt Size, Caching & Golden Test Breakage** — `ReactionStatic` (`< 3,000 B`), `persona_uk.md` (`~12,010` tokens vs `12,000` ceiling), `TestStaticSystemTextIsStable`, and `TestDynamic`/`TestUser` goldens break if per-group authority leaks into `Static` or unconditional lines change zero-value `Chat` rendering. **Avoidance:** Keep `Static` 100% invariant per language; put `TrustTier` only in `Dynamic` when `!= TrustUnset`; preserve `ReactionStatic < 3,000 B`.
3. **Stacked Retries, Breaker DoS & `StopChat` Drain Overruns** — Stacking guard retry on top of `chatMediaRejected` + `chatScriptMismatch` can yield 3–4 sequential 40s calls inside a 60s `chatJobTimeout` and stall `StopChat`'s 2s wait. **Avoidance:** Coordinate language + guard retry in `chat_run.go`, gate retries on `root.Err() == nil && time.Until(deadline) >= 12s`, **never** call `chatRecordFailure` on guard triggers/drops, and run cleanup (`followupComplete`, `showsUpRitualGiveBack`, `chatChimeRelease`) cleanly before/after state transitions.
4. **Live `getChatMember` `429`s, `777000`/`SenderChat` Spoofing, Entrypoint Gaps & Prompt Injection** — `chat_status.IsUserAdmin` uses a 30-min cache, treats `777000`/`1087968824` as admins, and cannot distinguish Owner from Admin; `/unroll*` and `chat_react.go` currently skip audience checks; `chatHistoryEntry` lacks `UserID` so display names can spoof authority. **Avoidance:** Use `lockdownLiveMember` only after cheap address/command/roll/cooldown gates (with optional short-TTL memo), fail closed on all API/Redis errors, reject `777000` and anonymous `SenderChat` without proof tap, gate every entrypoint, and compute `[TRUSTED]` vs `[UNTRUSTED]` in Go strictly for the current turn while stripping authority tokens in `chatprompt.Name()`.
5. **`chat_help_msg` 4096 Ceiling, Settings 8-Row Budget & Backup Boundary** — `pt.yml` `chat_help_msg` is already at **3,979 / 3,996** UTF-16 units; `settings_chat.go` (`p`) is at **8 / 8 rows**. **Avoidance:** Leave `chat_help_msg` untouched (document authority controls on the private Settings screen or `presence_help_msg` which has 2,680+ units headroom), put Access & Trust on a `p` sub-page keeping `w` registered, keep `chat_conversations` out of `db/backup` and `copy_settings.go`, and update all 8 locales.

## Implications for Roadmap

Based on component dependencies, leaf-package boundaries, and pitfall risk reduction, a **4-phase milestone structure** is recommended:

### Phase 1: Deterministic Lexical Guard Core (`xenobot/utils/lexguard`)
**Rationale:** Both `db/presence` (Phase 2) and `modules` (Phases 2–3) depend on one shared, zero-DB, zero-config normalizer and 12-category matcher. Building and corpus-testing `lexguard` first eliminates Scunthorpe collisions before wiring any prompts or runtime delivery paths.
**Delivers:** `xenobot/utils/lexguard` (`normalize.go`, `lexicon.go`, `guard.go`, `leaf_test.go`) covering all 12 categories from `.planning/notes/v1.5-forbidden-lexicon.md`, tiered matching (stems + allowlist, strict Unicode whole-word abbreviations, masked RE2 patterns), zero-alloc `ahocorasick.Contains` fast path, benchmarks, self-check against `persona*.md`/`archive.md`/`locales/*.yml`, and multilingual adversarial + Scunthorpe golden corpus.
**Addresses:** Deterministic 12-category lexical matcher, anti-bypass normalization, Section 12 medical/scientific allowlist (from [FEATURES.md](file:///Users/denyspetrenko/Xenobot-72-fresh/.planning/research/FEATURES.md)).
**Uses:** Go stdlib, `golang.org/x/text` (`norm`, `transform`, `runes`), `github.com/cloudflare/ahocorasick`.
**Avoids:** Pitfall 1 (Scunthorpe / `\b` / cross-script collisions), `ahocorasick.Match` data race, leaf-package import violations.

### Phase 2: System Prompts, Anti-Hallucination & Context/Storage Hygiene
**Rationale:** Establishes the behavioral baseline across all 12 AI lanes, fixes the prompt-embedding budget decision with the owner, adds the Xenobot-72 capability fact sheet, and seals persistent poisoning vectors (`membermem`, `grouplore`, `followups`, `CharacterCard`, `Topics`, `BotNames`) at both write time and read time before enabling enforcement hooks.
**Delivers:** Updated `xenopersona` (EN/UK lexical rules, Section 12 priority, 3-scope anti-hallucination, `# Two kinds of question` uncertainty update, Xenobot-72 fact sheet + `DefaultHelpRegistry()` drift test), updated compact `chatprompt` lanes (`ReactionStatic < 3000B`, `ReferendumStatic`, `InspectStatic`, `TieBreakerStatic`, `MemoryStatic*`, `LoreStatic`, `TranslateStatic`, `chatBriefInstruction`, `ChimeDynamic`, `FollowupDynamic`, `RitualUser`) with non-imitating framing on `ambient`/`history`/`CardBlock`, and deterministic `lexguard` write+read filters in `chat_memory.go`, `chat_lore.go`, and `db/presence/{personality,speaking}.go`.
**Addresses:** 12-category prompt rules, behavior-over-adaptation priority, 3-way anti-hallucination, `🤓` Translate alignment, Memory/Lore/Follow-up/Card hygiene.
**Avoids:** Pitfall 2 (prompt size/caching/golden test regressions, "pink elephant" priming) and persistent `membermem`/`grouplore` feedback loops.

### Phase 3: Post-Generation Output Guard & Breaker-Safe Retry Pipeline
**Rationale:** Wires the shared `modules/chat_guard.go` runtime gate across every Telegram-delivering AI lane with unified retry-budget, `StopChat`, and `chatBreakers` invariants, verified under `-race`.
**Delivers:** `xenobot/modules/chat_guard.go` (`chatGuardText`, `chatGuardAll`) integrated post-JSON-parse and post-`<think>`/`<reply>`-extraction in `chat_run.go` (coordinated with `chatLanguageGuard`), `chat_chime.go`, `chat_brief.go`, `chat_polls.go` (Referendum question + all options, plus Tie-Breaker), `chat_inspect.go`, `chat_followup_worker.go` (inside `ask()` before `followupTake`), `showsup_ritual.go` (with `showsUpRitualGiveBack`), and `showsup_translate.go` (preserving latch), plus optional zero-PII atomic counters in `/stats`.
**Addresses:** Post-gen Telegram guard across all delivery lanes, 1 silent retry then silent drop, breaker isolation, zero preachy refusal spam.
**Avoids:** Pitfall 3 (stacked 40s retries inside 60s `chatJobTimeout`, `chatBreakers` DoS, single-worker stalls, follow-up/ritual state bugs, `StopChat` 2s drain hangs).

### Phase 4: Two-Level LLM Authority, Injection Defense & Private Settings UI
**Rationale:** Depends on `chatprompt` dynamic/turn framing (Phase 2) and completes the milestone by adding persistent schema/cache support, live-verified authority gating across every AI entrypoint, prompt-injection defense in `All` mode, and Owner-only 8-locale UI.
**Delivers:** Append-only `chat_conversations` migration (`audience` `0..3`, `trust_level` `0..1`), rolling-deploy-safe `chatconv` repository + `cache.DeleteCache` + `TestChatConvMsgpackCompat`, `modules/chat_authority.go` (`lockdownLiveMember`, fail-closed, `777000`/anonymous `SenderChat` safe, short-TTL/post-cheap-gate memo), full entrypoint parity (`/ask`, `/xeno`, `@mention`, reply, vocative, `/unroll*`, `✍`, `/referendum`, `/inspect`, `🤓`, `🔔`, `chatChime`, `chatReact`), `TrustTier` propagation in `chatProcessJob` → `chatprompt` with `Name()` anti-spoofing, `settings_chat_authority.go` sub-page under `p` (`<= 8` rows, `<= 3800` UTF-16 units, `<= 64` B callbacks, `chat_conversations` excluded from Backup/`copy_settings`), and complete 8-locale YAML translations.
**Addresses:** Level 1 Access Control (`All`/`Admins+Approved`/`Admins`/`Owner`), Level 2 Directive Trust (`OwnerOnly`/`Admins+Owner`), private Settings UI & 8-locale parity.
**Avoids:** Pitfall 4 (`getChatMember` `429`s, fail-open bugs, `777000`/anon spoofing, entrypoint gaps, prompt injection via `FirstName`/`CharacterCard`/`history`) and Pitfall 5 (`pt.yml` `chat_help_msg` overflow, `p` 9th-row failure, Backup leakage, rolling-deploy `msgpack` regressions).

### Phase Ordering Rationale

- **Leaf-first (`lexguard` → `xenopersona`/`chatprompt` & `db/presence` → `modules/chat_guard` → `chatconv`/authority/UI)** respects Xenobot-72's strict acyclic package hierarchy (`TestXenopersonaPackageIsLeaf`, `TestChatpromptPackageIsLeaf`, `db/*` cannot import `modules`) and lets every later phase test against a proven, zero-Scunthorpe matcher.
- **Separating Prompts/Hygiene (Phase 2) from Post-Gen Retry Wiring (Phase 3)** isolates prompt-token/caching & `db/presence` goldens from concurrent worker state-machine changes (`chat_run`, `chat_chime`, `chat_followup_worker`, `showsup_ritual`, `StopChat`).
- **Placing Authority & Settings UI last (Phase 4)** ensures `chatprompt.Dynamic` already has the finalized prompt structure and allows end-to-end verification of `p` sub-pages, 8 locales, `TestLegacyPhase30Baseline`, and `make test-postgres-integrity` in one coherent pass.

### Research Flags

Phases needing deeper design resolution during `discuss-phase` / `plan-phase`:
- **Phase 2 (Prompt Policy & Hygiene):** Confirm with the owner whether `xenopersona` embeds the full ~24.3 KB `v1.5-forbidden-lexicon.md` verbatim (bumping `TestStaticSystemTextSize` to `20,000`) or uses a compact structured 12-category summary in prompts while `lexguard` enforces 100% of the verbatim spec in Go; also verify exact behavior of `/judge`, `/unroll*`, and `🤓` Translate on quoted user profanity.
- **Phase 4 (Authority & Settings UI):** Confirm whether `AudienceAdminsApproved` (`1`) remains selectable alongside `AdminsOnly` (`2`) or maps cleanly in the `p` sub-page UI (`All | Admins+Approved | Admins | Owner` vs `All | Admins | Owner`), verify `TrustLevel` default (`0 = Admins+Owner` vs `OwnerOnly`) for rolling-deploy zero-value safety, and confirm whether `AdminsOnly`/`OwnerOnly` should pause background `chatChimeWatch`/`chatReactWatch` on non-eligible senders.

Phases with well-documented, standard repo patterns (lightweight planning):
- **Phase 1 (`xenobot/utils/lexguard`):** Pure Go leaf package modeled directly on `namecanon` (`leaf_test.go`, `norm.NFKC`, `Cf`/`Mn` stripping) and `reactions.go` (`isStaticWordRune`) + `cloudflare/ahocorasick.Contains`.
- **Phase 3 (`modules/chat_guard.go`):** Directly mirrors `chatWithLanguageRetry` (`chat_language.go`) and `chatEmptyAnswer` breaker isolation across existing `chatConverse` lanes.

## Confidence Assessment

| Area | Confidence | Notes |
|------|------------|-------|
| Stack | HIGH | All packages (`go 1.26.0`, `x/text v0.42.0`, `cloudflare/ahocorasick`, `msgpack/v5`) and leaf constraints verified directly in `go.mod`, local module cache, and `*_test.go`; Anthropic/Gemini caching thresholds cross-checked against provider docs via web search (MEDIUM-HIGH for exact Gemini 4 model thresholds). |
| Features | HIGH | Derived directly from `.planning/PROJECT.md`, `.planning/notes/v1.5-forbidden-lexicon.md`, and complete inspection of all 12 AI lanes, `settings_chat.go`, `settings_presence*.go`, and `backup`. |
| Architecture | HIGH | Verified against live source files across `xenopersona`, `chatprompt`, `modules/chat_*`, `modules/showsup_*`, `modules/settings_*`, and `xenobot/db/*`, including exact line counts, worker pools, and test assertions. |
| Pitfalls | HIGH | Exact byte/UTF-16/token measurements (`pt.yml = 3979/3996`, `persona_uk.md ≈ 12,010` tokens, `settings_chat.go = 8/8` rows, `chatMemoryJobTimeout = 50s`), concrete UK/RU/EN Scunthorpe collisions, and `StopChat` budgets verified directly in repo files. |

**Overall confidence:** HIGH

### Gaps to Address

- **Owner decision on verbatim lexicon vs. compact summary in `xenopersona` prompts:** Resolve before locking Phase 2 tasks (`v1.5-forbidden-lexicon.md:3` vs `PITFALLS.md` Pitfall 2).
- **Exact Cyrillic BPE token counts across Anthropic / Gemini / Featherless:** Repo tests approximate `runes/4`, whereas Cyrillic UTF-8 tokenizes denser (`~1.5–2x` tokens per word). Measure actual `input_tokens` / `cache_read_input_tokens` on Anthropic and Gemini after Phase 2, especially for `/unrolllong` on 16K–32K Featherless models.
- **v1.4 `chatAudienceAllows` rolling-deploy behavior & `TrustLevel` default choice:** Check exact `switch`/`if` logic in `chat_watch.go:201` during Phase 4 planning so v1.4 replicas cannot fail open on new `Audience` enum values during a rolling deploy.
- **Live PostgreSQL & live Telegram verification:** `make test-postgres-integrity` (for the new `chat_conversations` migration) and live Telegram group tests (for `getChatMember` rate-limit behavior, `SenderChat` anonymous-admin proof taps, and real Featherless/Gemini/Anthropic guard triggers) require owner-environment runs alongside CI unit tests.

## Sources

### Primary (HIGH confidence — verified in `/Users/denyspetrenko/Xenobot-72-fresh`)
- `.planning/PROJECT.md` & `.planning/notes/v1.5-forbidden-lexicon.md` (137 lines, 24,324 bytes, 14,273 runes, 12 categories)
- `AGENTS.md`, `go.mod`, `Makefile`, `locales/*.yml`
- `xenobot/utils/xenopersona/{xenopersona.go,xenopersona_test.go,leaf_test.go,persona.md,persona_uk.md,archive.md}`
- `xenobot/utils/chatprompt/{chatprompt.go,chatprompt_test.go,leaf_test.go,ambient.go,chime.go,followup.go,lore.go,memory.go,reaction.go,reaction_test.go,reply.go,showsup.go,toys.go,frames.go}`
- `xenobot/utils/{namecanon/canon.go,keyword_matcher/matcher.go,chat_status/{chat_status.go,owner.go,access.go},claude/converse.go,gemini/{client.go,request.go},featherless/converse.go}`
- `xenobot/modules/{chat.go,chat_converse.go,chat_run.go,chat_watch.go,chat_prompt.go,chat_language.go,chat_leak.go,chat_send.go,chat_style.go,chat_history.go,chat_log.go,chat_chime.go,chat_brief.go,chat_brief_prompt.go,chat_polls.go,chat_inspect.go,chat_memory.go,chat_lore.go,chat_followup_worker.go,chat_react.go,showsup_translate.go,showsup_ritual.go,showsup_remind.go,showsup_banter.go,presence_reactions.go,reactions.go,lockdown.go,raid_flood.go,settings_chat.go,settings_chat_test.go,settings_presence*.go,settings_backup.go,settings_copy.go,copy_settings.go}`
- `xenobot/db/{models/chat_conversation.go,chatconv/repository.go,presence/{repository.go,personality.go,speaking.go},backup/{types.go,backup.go,chatconv_backup_test.go},cache/local.go}` & `xenobot/i18n/showsup_help_test.go`
- `go doc -src github.com/cloudflare/ahocorasick.Matcher.{Contains,Match,MatchThreadSafe}` & `go list golang.org/x/text/...`

### Secondary (MEDIUM-HIGH confidence)
- Anthropic Prompt Caching & Google Gemini Implicit Caching documentation (referenced via web search in [STACK.md](file:///Users/denyspetrenko/Xenobot-72-fresh/.planning/research/STACK.md): 1,024/4,096 token cache thresholds on Anthropic; 4,096 tokens on Gemini 4)

---
*Research completed: 2026-12-03*
*Ready for roadmap: yes*
