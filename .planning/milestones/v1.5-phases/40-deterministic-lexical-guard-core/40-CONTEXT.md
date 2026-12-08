# Phase 40: Deterministic Lexical Guard Core - Context

**Gathered:** 2026-12-03
**Status:** Ready for planning

<domain>
## Phase Boundary

Phase 40 delivers the pure, standalone Go leaf package `xenobot/utils/lexguard` (`LEX-01`–`LEX-04`), providing deterministic, zero-DB, zero-config 12-category forbidden-vocabulary and bypass detection for downstream `db/presence` (Phase 41) and `modules` (Phases 41–42) consumers. Prompt changes, storage/memory wiring, runtime retry orchestration, and authority gating belong to Phases 41–43.

</domain>

<decisions>
## Implementation Decisions

### Context-Sensitive Words & Section 12 Exceptions
- **D-01:** Context-dependent homonyms marked «як образа» / «у вульгарному контексті» / «у тюремному значенні» in `.planning/notes/v1.5-forbidden-lexicon.md` (~35 terms: *клоун, мавпа, тварина, свиня, курка, баран, осел, овоч, сміття, аутист, шизофренік, психопат, повія, проститутка, хрін, яйця, жопка, анус, сеча, блювота, півень, чорт, мужик, шкура, трап, фемка, NPC, pussy, retard*, etc.) are matched in Go `lexguard` **only in explicit offensive/vulgar collocations** (e.g., «ти клоун», «півень опущений», «на хрін», «іди в анус»); standalone neutral uses are governed by the system prompt (Phase 41).
- **D-02:** Neutral medical, anatomical, psychological, and scientific terms permitted by Section 12 (*анус, яєчка, сеча, блювота, шизофренія, аутизм, психопатія, дефекація, сперма, ерекція*) are allowed in `lexguard`'s safe-word allowlist; only vulgar/derogatory derivatives (*шизік, спермобак, блювотина*, etc.) and explicit offensive collocations are blocked in Go.
- **D-03:** Unambiguous insults with no neutral everyday meaning (*дебіл, ідіот, кретин, даун, урод, мразь, гнида, чмо, бидлан, лох, терпіла, жиробас*, etc.) are blocked unconditionally in Go across inflections and derivatives (Tier A).

### Everyday Words, Short Abbreviations & Soft Slang
- **D-04:** Short 2–3 character abbreviations (*хз, нх, бл, бля, нах, пох, сх, пнх, сук, ор, kys, stfu, gtfo, idgaf, fag, hoe*) are matched **only as standalone whole words on strict Unicode word boundaries (Tier B)** — zero substring hits inside ordinary words (*блок, схема, похід, сукня, новинах, організм*).
- **D-05:** Polysemous everyday words appearing in Categories 2/3/7 (*тіло, кадр, малий, мала, дядя, масть, авторитет, стрілка, криша, злив, ratio*) are placed on the phrase/collocation tier (Tier C, e.g., «фарту масті», «забити стрілку», «шо ти за тіп», «L ratio», «злився з розмови»), while unambiguous prison/gopnik jargon and toxic internet slang (*шконка, параша, мусора, пацан, братан, скуф, рофл, крінж, імба*) are blocked unconditionally on word boundaries.
- **D-06:** Soft euphemisms and internet slang from the canonical list (*блін, капець, піпець, фігня, фіг, нафіг, пофіг, рофл, крінж, імба, чел*) are blocked unconditionally in Go on word boundaries/inflections, guarded by the safe-word allowlist (preventing Scunthorpe collisions like *конфігурація* / *фігура* for *фіг*).

### Anti-Bypass Aggressiveness & Technical Exclusions
- **D-07:** Latin/Cyrillic transliteration defense (Section 11) uses an **explicit curated dictionary** of transliterated roots/forms (`hui/huy/khuy`, `pizd*`, `ebat/yebat`, `blyat/blyad`, `suka/cyka`, `pidor/pidar`, `mudak`, `nahuy/nakhuy`, `pohuy`, `govno`, `sraka`, `zhopa`, `dolboyob`, etc.) plus Cyrillicized English profanity (*фак, факап, факинг, шит, біч, ассхол*) — no blind whole-text Latin→Cyrillic conversion.
- **D-08:** De-obfuscation coalesces runs of single letters separated by spaces, dots, hyphens, punctuation, or emojis (`х у й`, `п.и.з.д.а`, `х🔥у🔥й`) AND runs an additional normalized view collapsing repeated letters (`хуууй`, `бляяять`) without corrupting normal words.
- **D-09:** `lexguard` strips/ignores Telegram HTML markup tags/attributes (`<b>`, `<code>`, `<a href="...">`) and raw URL paths/hashes (`https://...`) during matching to prevent false positives on URL tokens/attributes, while checking all visible text and `@mentions` in full.

### `lexguard.Check` Contract & Performance
- **D-10:** `lexguard.Check(text string) Result` returns a structured zero-PII `Result{Blocked bool, Category Category, Tier Tier}` (never including the matched substring or raw input text) so Phase 42 can record per-category (`1..12`) zero-PII metrics and craft targeted retry reminders. — **Reversibility:** `costly` — changing the exported `Result` signature later would require updating callers across `db/presence` (Phase 41) and `modules/chat_guard.go` (Phase 42).
- **D-11:** `lexguard.Check` fast-fails on the first matched violation for minimal latency and zero allocations on clean text; test/diagnostic code may expose a package-internal or test-only multi-hit inspection helper without slowing down the hot path.

### the agent's Discretion
- Internal data-structure layout (single vs per-tier `github.com/cloudflare/ahocorasick` DFAs, exact compiled RE2 count for masked forms, exact internal helper names, and benchmark suite structure) within the `leaf_test.go` import boundary (`stdlib` + `golang.org/x/text` + `github.com/cloudflare/ahocorasick`).

</decisions>

<canonical_refs>
## Canonical References

**Downstream agents MUST read these before planning or implementing.**

### Forbidden Lexicon & Milestone Requirements
- `.planning/notes/v1.5-forbidden-lexicon.md` — Unabridged 12-category forbidden lexicon, bypass rules, Section 12 priority & medical exceptions, and architectural matrix (100% MUST be covered in `lexguard`)
- `.planning/REQUIREMENTS.md` — Phase 40 requirements (`LEX-01`–`LEX-04`) and owner-locked prompt-vs-Go split
- `.planning/ROADMAP.md` — Phase 40 goal, dependencies, and success criteria

### Research & Architecture Constraints
- `.planning/research/STACK.md` — Verified `go.mod` dependencies (`golang.org/x/text v0.42.0`, `github.com/cloudflare/ahocorasick`), `Contains` vs `Match` concurrency safety, and zero-alloc guidance
- `.planning/research/PITFALLS.md` — UK/RU/EN Scunthorpe collisions, persona/locale self-collisions, and RE2 `\b` Cyrillic pitfalls
- `.planning/research/ARCHITECTURE.md` — Leaf package hierarchy and downstream `db/presence` + `modules` contracts
- `.planning/research/SUMMARY.md` — Synthesized constraints and Phase 40–43 roadmap ordering
- `AGENTS.md` — Repo-wide Go 1.26, test, and `-race` rules

</canonical_refs>

<code_context>
## Existing Code Insights

### Reusable Assets
- `xenobot/utils/namecanon/canon.go` + `xenobot/utils/namecanon/leaf_test.go`: Canonical invisible/bidi/control/braille-blank stripping (`dropInvisible`), `norm.NFKC`, and `go/parser` leaf import guard pattern.
- `xenobot/modules/reactions.go`: `isStaticWordRune` Unicode letter/digit/mark word-boundary helper pattern.
- `github.com/cloudflare/ahocorasick`: Already in `go.mod`; `(*Matcher).Contains([]byte) bool` is read-only, zero-alloc, and `-race`-safe (unlike `Match`, which mutates counters).

### Established Patterns
- Pure leaf packages under `xenobot/utils/*` must include `leaf_test.go` (using `go/parser` + `go/token`) asserting no imports from `xenobot/config`, `xenobot/db`, `xenobot/modules`, or logging packages.
- Self-collision corpus targets: `xenobot/utils/xenopersona/{persona.md,persona_uk.md,archive.md}` and all 8 `locales/*.yml` must pass with zero false positives.

### Integration Points
- Exported API (`lexguard.Check`, `lexguard.Result`, `lexguard.Category`, `lexguard.Tier`) will be consumed in Phase 41 (`db/presence`, `modules/chat_memory.go`, `modules/chat_lore.go`, `modules/chat_followup_worker.go`) and Phase 42 (`modules/chat_guard.go`).

</code_context>

<specifics>
## Specific Ideas

None — open to standard clean Go leaf-package approaches within the locked decisions above.

</specifics>

<deferred>
## Deferred Ideas

None — discussion stayed within phase scope.

</deferred>

---

*Phase: 40-deterministic-lexical-guard-core*
*Context gathered: 2026-12-03*
