# Requirements: Xenobot-72

**Defined:** 2026-12-03
**Core Value:** My trusted staff can protect every one of my communities from one place. We act on a bad actor across all groups at once, and the bot never lets anyone act in a group where they aren't an admin.

## v1.5 Requirements (AI Guardrails, Anti-Hallucination & Authority Control)

**Milestone Goal:** Protect all Xenobot-72 AI lanes from adopting or repeating unwanted chat vocabulary and from hallucinations via multi-layer defense (system prompts, memory/lore/style/context hygiene, and a deterministic post-generation guard with 1 silent retry then drop), and add per-group configurable LLM access and trust hierarchy (All / Admins / Owner).

**Owner-Locked Design Decisions:**
- **Canonical Forbidden Lexicon Source:** `.planning/notes/v1.5-forbidden-lexicon.md` (all 12 categories + anti-bypass + behavior-over-adaptation priority + architectural matrix).
- **Prompt vs. Go Enforcement Split (owner-approved):** System prompts (`xenopersona` + compact `chatprompt` lanes) embed a compact structured 12-category policy preserving existing `<= 12,000` token bounds (and 16K Featherless `/unrolllong` headroom) and `ReactionStatic < 3,000` bytes, while 100% of all 12 categories and entries live unabridged in `xenobot/utils/lexguard`.
- **Authority Defaults (owner-approved):** Access modes `All` (`0`), `Admins+Approved` (`1`), `AdminsOnly` (`2`), `OwnerOnly` (`3`); default Directive Trust in `All` mode = `Admins+Owner` (`0`, rolling-deploy zero-value safe), toggleable to `OwnerOnly` (`1`).

### Deterministic Lexical Guard Core

- [x] **LEX-01**: Pure leaf package `xenobot/utils/lexguard` (only Go stdlib + `golang.org/x/text` + `github.com/cloudflare/ahocorasick`, verified by `leaf_test.go`) encodes 100% of all 12 categories from `.planning/notes/v1.5-forbidden-lexicon.md` with no truncated or dropped entries.
- [x] **LEX-02**: `lexguard` normalizer strips invisible/bidi/zero-width runes, applies NFKC and combining-mark stripping, coalesces spaced/punctuated obfuscations (`х у й`, `п.и.з.д.а`), folds script-scoped Cyrillic↔Latin homoglyphs and leetspeak (`x0й`, `п1зда`, `eб4ть`), and detects partially censored tokens (`х*й`, `п*зда`, `єб*ть`).
- [x] **LEX-03**: Tiered matcher (`ahocorasick.Contains` fast path, small compiled RE2 set for masked forms, strict Unicode word boundaries for short abbreviations like `хз`/`бл`/`ор`/`нах`/`сук`) enforces a safe-word allowlist covering Section 12 neutral medical/anatomical/scientific terms and UK/RU/EN Scunthorpe collisions (`страхування`, `команда`, `художник`, `новинах`, `document`, `assume`).
- [x] **LEX-04**: Automated golden test suite proves zero false positives across Xenobot-72's own shipped prose (`persona.md`, `persona_uk.md`, `archive.md`, and all 8 `locales/*.yml`) and verified detection across a multilingual UK/RU/Surzhyk/EN adversarial corpus under `-race`.

### System Prompts & Context/Storage Hygiene

- [x] **HYG-01**: `xenopersona` (EN/UK) and all compact `chatprompt` lanes (chime-ins, `/unroll*`, `/judge`, `/referendum`, tie-breaker, `/inspect`, follow-ups, rituals, memory/lore writers, `🤓` translate) embed the compact 12-category lexical prohibition, anti-bypass rules, non-preachy neutrality, and Section 12 absolute behavior-over-adaptation priority above tone/card/style/memory/lore/ambient context, keeping `Static` byte-identical per language within existing token/byte ceilings (`<= 12,000` tokens in `xenopersona`, `< 3,000` B in `ReactionStatic`).
- [x] **HYG-02**: `TranslateStatic` (`🤓` translate) and `chatBriefInstruction` (`/unroll*`, `/judge`) are aligned with lexical guardrails so toxic source messages are translated or summarized neutrally/euphemistically without reproducing verbatim slurs or profanity.
- [x] **HYG-03**: Deterministic `lexguard` write-time and read-time hygiene drops violating entries from `chatMemoryAcceptNotes`, `chatFollowupStore`, and `chatLoreAcceptItems`; `db/presence` validates `CharacterCard`, `ChimeTopics`, `ReactTopics`, and `BotNames`; `ambient` room context and `CardBlock` carry explicit understand-without-imitating framing.

### Anti-Hallucination Guardrails

- [x] **HALL-01**: Chat/member fact grounding across conversation, chime-in, brief, memory, lore, and follow-up prompts forbids fabricating member quotes, events, stored memories, or group lore absent from the supplied context.
- [x] **HALL-02**: A code-owned Xenobot-72 capability/command/settings fact sheet is embedded in static system context forbidding hallucinated commands or settings (e.g., GroupHelp commands), backed by an automated drift test against `DefaultHelpRegistry()`.
- [x] **HALL-03**: `# Two kinds of question` in `persona.md` and `persona_uk.md` enforces honest uncertainty ("don't know / not sure") on unknown real-world facts instead of confident fabrication.

### Post-Generation Output Guard

- [x] **GUARD-01**: Shared runtime guard (`xenobot/modules/chat_guard.go`) validates final parsed output via `lexguard` before Telegram delivery across every outbound AI lane (`chat_run`, `chat_chime`, `chat_brief`, `chat_polls` referendum question + all options and tie-breaker, `chat_inspect`, `chat_followup_worker`, `showsup_ritual`, `showsup_translate`).
- [x] **GUARD-02**: On a first lexical violation, `chat_guard` performs at most 1 silent retry with a strict reminder appended to the user turn (coordinated with `chatWithLanguageRetry` within remaining job deadline and `StopChat` `root.Err()`); on repeat violation, it silently drops the output with no Telegram message and no preachy refusal text.
- [x] **GUARD-03**: Guard triggers and silent drops never call `chatRecordFailure`, never trip `chatBreakers`, leave follow-up/ritual/translate-latch state clean (no infinite retry loops), add zero new shutdown drains to `StopChat`, and record only zero-PII counters/logs.

### Two-Level LLM Authority & Access Control

- [ ] **AUTH-01**: Append-only PostgreSQL migration on `chat_conversations` adds extended `audience` (`0=All`, `1=Admins+Approved`, `2=AdminsOnly`, `3=OwnerOnly`) and `trust_level` (`0=Admins+Owner`, `1=OwnerOnly`) with `skipLocal` `cache.DeleteCache` on `chat_conv:<chat>`, rolling-deploy `msgpack` compatibility (`TestChatConvMsgpackCompat`), and strict exclusion from `db/backup` and `copy_settings.go`.
- [ ] **AUTH-02**: Level 1 live Access Gate enforces live `lockdownLiveMember` verification (fail-closed on API/Redis error, rejecting `777000` and anonymous `SenderChat` without proof tap, placed after cheap address/command/roll filters to avoid `429` bursts) across all AI entrypoints (`/ask`, `/xeno`, `@mention`, reply, vocative, `/unroll*`, `✍`, `/referendum`, `/inspect`, `🤓`, `🫡`, `chatChime`, `chatReact`).
- [ ] **AUTH-03**: Level 2 Directive Trust in `All` mode computes speaker trust tier in Go strictly for the current turn (never trusting `FirstName`, `CharacterCard`, `history`, `memory`, or `lore`), strips spoofing markers in `chatprompt.Name()`, and injects `[TRUSTED]` / `[UNTRUSTED]` framing in `Dynamic()` so non-trusted members cannot override bot rules, persona, or style.
- [ ] **AUTH-04**: Owner-only private Settings sub-page under `p` (`settings_chat_authority.go`) configures Access (`All` / `Admins+Approved` / `AdminsOnly` / `OwnerOnly`) and Directive Trust (`Admins+Owner` / `OwnerOnly`) while keeping `settings_chat.go` (`p`) within `<= 8` rows, `settingsMainOwnerRows == 17`, `<= 64`-byte callbacks, shown in Staff Groups too (owner amendment of 2026-12-04; originally hidden there), and leaving `chat_help_msg` untouched (`locales/pt.yml` within 3,996 UTF-16 guard).
- [ ] **AUTH-05**: Complete 8-locale translations (`en`, `es`, `fr`, `hi`, `id`, `pt`, `ru`, `uk`) passing `make check-translations`, `TestSettingsLabelLengths`, `TestLocaleStyle`, `TestLegacyPhase30Baseline`, and `-race` tests.

## Future Requirements

Deferred, tracked, not in this milestone.

- **BIG-01**: Voice replies (text-to-speech) where a configured provider supports it, opt-in and budgeted *(deferred from v1.4 Bigger Bets)*.
- **BIG-02**: Small games with the bot in a group, opt-in, bounded in cost and noise *(deferred from v1.4 Bigger Bets)*.
- **BIG-03**: AI-written welcome respecting captcha, member requirements, Greet once, and lockdown guard *(deferred from v1.4 Bigger Bets)*.
- Member-facing `/remember` command and a "what do you know about me" view.

## Out of Scope

| Feature | Reason |
|---------|--------|
| Per-group custom allowed/blocked vocabulary overrides | Group admins must not be able to weaken the global 12-category safety floor. |
| External third-party moderation / toxicity APIs | Adds latency, network dependencies, and privacy exposure; deterministic Go `lexguard` + prompt policy covers all lanes locally. |
| Cross-group memory or lore sharing | Preserves strict per-group memory isolation established in v1.4. |
| New `main.go` shutdown drains or extra goroutine pools | Guard retries and authority checks stay inside existing `StopChat` budgets (`stop_grace_period: 75s`). |

## Traceability

Which phases cover which requirements. Updated during roadmap creation.

| Requirement | Phase | Status |
|-------------|-------|--------|
| LEX-01 | Phase 40 | Complete |
| LEX-02 | Phase 40 | Complete |
| LEX-03 | Phase 40 | Complete |
| LEX-04 | Phase 40 | Complete |
| HYG-01 | Phase 41 | Complete |
| HYG-02 | Phase 41 | Complete |
| HYG-03 | Phase 41 | Complete |
| HALL-01 | Phase 41 | Complete |
| HALL-02 | Phase 41 | Complete |
| HALL-03 | Phase 41 | Complete |
| GUARD-01 | Phase 42 | Complete |
| GUARD-02 | Phase 42 | Complete |
| GUARD-03 | Phase 42 | Complete |
| AUTH-01 | Phase 43 | Pending |
| AUTH-02 | Phase 43 | Pending |
| AUTH-03 | Phase 43 | Pending |
| AUTH-04 | Phase 43 | Pending |
| AUTH-05 | Phase 43 | Pending |

**Coverage:**
- v1.5 requirements: 18 total
- Mapped to phases: 18
- Unmapped: 0

---
*Requirements defined: 2026-12-03*
*Last updated: 2026-12-03 after Milestone v1.5 roadmap creation*
