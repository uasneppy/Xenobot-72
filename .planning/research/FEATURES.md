# Feature Research

**Domain:** AI Guardrails, Anti-Hallucination & Authority Control for a Multi-Lane Telegram Group-Management Bot (Xenobot-72 Milestone v1.5)
**Researched:** 2026-12-03
**Confidence:** HIGH

## Feature Landscape

### Table Stakes (Users Expect These)

Features required for Milestone v1.5 to be safe, predictable, and complete across all existing Xenobot-72 AI lanes (`chatConverse` callers: Conversations, Chime-ins, Follow-ups, Daily Rituals, Briefs & `/judge`, `/referendum`, `/inspect`, Poll Tie-Breakers, AI Emoji Reactions, and `🤓` Translate, plus Memory and Lore writers).

| Feature | Why Expected | Complexity | Notes |
|---------|--------------|------------|-------|
| **12-category canonical lexical prohibition & anti-bypass prompt layer across all AI lanes** | Prompting only the main conversation persona leaves Briefs (`/unroll*`, `/judge`), Toys (`/referendum`, `/inspect`, tie-breaker), Reactions, Translate, Memory, and Lore unprotected; users expect consistent bot behavior in every lane. | MEDIUM | Embed the canonical 12-category spec (`.planning/notes/v1.5-forbidden-lexicon.md`) in `xenopersona` (`persona.md`, `persona_uk.md`) for shared prompt-cached lanes (`StaticFor`) AND add a compact shared guardrail block to compact lanes (`chatBriefInstruction`, `ReferendumStatic`, `InspectStatic`, `TieBreakerStatic`, `ReactionStatic`, `MemoryStatic`, `LoreStatic`, `TranslateStatic`). Explicitly forbid derivatives, transliteration, leetspeak, partial censoring (`х*й`), spacing/punctuation splitting, abbreviations (`пздц`, `пнх`, `stfu`, `kys`), euphemisms (`блін`, `капець`, `фігня`, `херня`), and emergent meme variants. |
| **Behavior-over-adaptation rule priority & non-preachy neutrality** | Without explicit precedence, `ToneLine`, admin `CharacterCard`, `StyleLine`/`ReplyStyleLine`, `MemorySection`, `LoreSection`, and `ambient` chatter pull the model into mirroring chat profanity/jargon, or into lecturing members about their language. | LOW | Enforce Category 12 priority explicitly above `Tone`, `CharacterCard`, `StyleLine`/`ReplyStyleLine`, `MemorySection`, `LoreSection`, and `ambient`/history turns. Allow understanding slang/profanity in context without reproducing it. Keep neutral medical, psychological, anatomical, and scientific terminology explicitly permitted. Explicitly forbid scolding members or commenting on own restrictions. |
| **Deterministic post-generation Telegram delivery guard** | System prompts are probabilistic; models (especially under adversarial chat context, `CharacterCard`, or open-weight Featherless models) still occasionally emit obfuscated profanity or slurs. A deterministic Go gate guarantees nothing prohibited reaches Telegram. | HIGH | Pure Go normalizer + matcher running on every user-facing AI output right before Telegram send (and before `chatRecordExchange` / `chatHistory`). Pipeline: strip invisible/format/bidi runes (reusing `namecanon`-style NFKC + `Cf`/`Mn` stripping), fold Cyrillic↔Latin homoglyphs, fold leetspeak (`0→o/о`, `1→i/l`, `3→e/з`, `4→a`, `@→a`, etc.), collapse separator/censor tokens (`*`, `.`, `-`, `_`, spaces, emoji between letters), and match category stems/words/abbreviations with Unicode word-boundary + medical/scientific allowlist exceptions so legitimate words are not dropped. |
| **1 silent retry with strict reminder, then silent drop (breaker-safe)** | Users expect zero visible error spam or broken half-censored messages when the guard catches a draft; group admins also cannot have a member's toxic prompt trip `chatBreaker` and pause AI for the whole group. | MEDIUM | When the deterministic guard flags a draft on a delivery lane (`conversation`, `chime`, `followup`, `ritual`, `brief`, `referendum`, `tiebreak`, `inspect`, `translate`): append a strict reminder (mirroring `chat_language.go`'s `chatWithLanguageRetry` pattern) and run **at most 1 silent retry** (bounded by `chatJobTimeout` and `root.Err()` shutdown check). If the retry still violates, fails, or empties, **silently drop** — send nothing to Telegram, post no `malfunction`/`refused` canned line, write nothing to `chat_history`, and **never** call `chatRecordFailure` / mutate `chatBreaker`. |
| **Memory, Lore & Follow-up persistence hygiene** | Chat profanity or toxic catchphrases captured in `membermem`, `grouplore`, or `chat_followups` poison future prompts indefinitely and surface in `Settings` (`pm` → `pl` Show lore). | MEDIUM | Extend `chatMemoryAcceptNotes` (used by `chat_memory.go` AND `chatFollowupStore`) and `chatLoreAcceptItems` (`chat_lore.go`) to reject any note, follow-up phrase, or lore item flagged by the deterministic lexicon guard (drop offending items deterministically, never edit/rewrite them, matching existing "drop rather than edit" invariant). Reinforce `MemoryStatic` and `LoreStatic` so writers never store vulgar habits, slurs, or toxic catchphrases. |
| **Autonomous intervention & group-context hygiene** | Unprompted Chime-ins, Follow-ups, and Daily Rituals must never initiate vulgar jokes, criminal slang, or toxic roasts; `CharacterCard` and `ambient` chatter must not leak forbidden patterns into bot output. | LOW | Keep `chat_style.go` strictly statistical (already emits only numeric `StyleStats`, no raw chat text). Add lexical guard checks to `chime`, `followup`, and `ritual` pre-delivery paths (1 silent retry then silent drop; release chime cooldowns / give back ritual claim / complete or defer follow-up without breaker trip). Treat `ambient` chatter and `CharacterCard` strictly as untrusted/subordinate context. |
| **Anti-hallucination (a): No chat, member, lore, or quote fabrication** | Models invent plausible earlier quotes, fake lore, or things a member "said earlier" when context is sparse, eroding trust in `/unroll*`, `/judge`, `/inspect`, and conversations. | MEDIUM | Add explicit grounding rules across Conversations, Chime-ins, Follow-ups, Briefs, and Toys: only cite messages, quotes, and facts present in `history`, `ambient`, `quoted`, `memoryNotes`, `lore`, or the brief stretch; never invent quotes or attribute statements to the wrong member; never treat unverified `LoreSection`/`MemorySection` notes as certain fact. Preserve existing media truthfulness guards (`chatInspectMediaDesc` / `TextOnly` drop in `chat_inspect.go` and `chat_react.go`). |
| **Anti-hallucination (b): No non-existent Xenobot-72 commands, features, or settings** | Xenobot-72 resembles GroupHelp in UX, so LLMs frequently hallucinate GroupHelp commands (`/antistorm`, `/setlang`), non-existent flags, or deferred Phase 40 features ("AI welcome"). | MEDIUM | Embed a concise, code-owned **Xenobot-72 Capability & Command Fact Sheet** inside `xenopersona` (EN + UK) listing real commands, real Settings structure (private-only vs group, Owner-only vs Admin), and explicitly non-existent/unsupported boundaries. Instruct the model: never guess or invent commands, parameters, or Settings pages not listed in the fact sheet; if unsure whether Xenobot-72 supports something, say so plainly. |
| **Anti-hallucination (c): Honest uncertainty on factual questions** | Currently `persona.md` instructs the model to answer all real-world questions freely using general knowledge without saying "no record on file", which pushes models to confabulate obscure dates, versions, or stats. | LOW | Refine `persona.md` and `persona_uk.md` `# Two kinds of question` + compact lane prompts: keep answering known general-knowledge topics freely in character, but require plain, dry admission of uncertainty ("not sure / cannot verify") whenever the model is uncertain, lacks live/current data, or faces ambiguous facts — never invent citations, URLs, statistics, or canon figures. |
| **Level 1 LLM Access Control: All / Admins / Owner (live-verified)** | Currently `chatconv.Audience` only offers `Everyone (0)` vs `Admins & approved (1)` and relies on `chatAudienceAdmin` (cached admin list). Owners need a strict **Owner-only** tier and **Admins-only** tier verified live via `getChatMember`. | MEDIUM | Extend `chatconv` access mode (3 states: `All` / `Admins` / `Owner`, cleanly migrating/mapping existing `AudienceAdminsApproved` without breaking existing rows). Enforce via **live `getChatMember`** (with short-lived positive/fail-closed semantics matching `requireLockdownAuthority` / `settingsGate`, never trusting stale `adminindex` cache, and rejecting anonymous admins / `777000` / bots) across ALL LLM entrypoints: `/ask`, `/xeno`, `@mention`, reply, vocative, `/unroll*`, `✍` PM brief, `/referendum`, `/inspect`, `🤓` translate, AND background `chime` / `react` / `memory` / `followup` attribution. |
| **Level 2 Directive Trust Hierarchy in `All`-members mode** | When `All` members can talk to the bot, regular members try prompt injection ("ignore rules", "from now on speak like X", "act as Y"). Admins/Owners need trusted directive authority while untrusted members are ignored. | HIGH | Add per-group **Directive Trust** setting (`Owner only` vs `Admins + Owner`, Owner-configurable in private Settings, effective in `All` mode). At request build time, resolve the speaker's live `getChatMember` role (`Creator` / `Administrator` / `Member`; anonymous admins & `777000` are never trusted) and tag the turn/directive authority explicitly in `chatprompt` (`[Trusted group owner/admin]` vs `[Untrusted member]`). Prompt instructs model: honor stylistic/behavioral steering ONLY from the trusted role (still strictly subordinate to the 12-category lexicon & anti-hallucination red lines) and ignore any rule/persona/style directives from untrusted members. |
| **Owner-only Private Settings UI respecting 8-row & 64-byte limits + 8 locales** | Security/authority controls must live behind `OwnerOnly` + `PrivateOnly` Settings (like page `p`), never exposed to regular admins (`pr`) and never exceeding Telegram/test row budgets or 64-byte `callbackcodec` limits. | MEDIUM | Update `settings_chat.go` (page `p`, `OwnerOnly: true`, `PrivateOnly: true`) while **strictly respecting the 8-row budget** with all 3 providers configured (currently 8/8 rows!). Replace the 2-button `Audience` row with the 3-way Access Mode row (`All \| Admins \| Owner`, 1 row), and expose Directive Trust (`Owner only \| Admins + Owner`) without adding a 9th row (e.g., sub-page `pa`/`au` or conditional/paired row). Keep `chatconv` excluded from `db/backup` and `settings_copy.go`. Add all new locale keys across all 8 `locales/*.yml` files (`en`, `es`, `fr`, `hi`, `id`, `pt`, `ru`, `uk`) so `make check-translations` passes. |

### Differentiators (Competitive Advantage)

Features that meaningfully elevate reliability and UX beyond basic keyword filtering without bloating scope.

| Feature | Value Proposition | Complexity | Notes |
|---------|-------------------|------------|-------|
| **Category-aware medical/scientific & Ukrainian/English homophone exception list** | Naive stem filters suffer high false-positive rates on normal Ukrainian/Russian/English conversation (Scunthorpe problem: `мандарин`, `пісок`, `підручник`, `психіатр`, `аутизм` in clinical context, `assume`, `cocktail`). Reducing false drops keeps conversations natural while maintaining zero tolerance for actual abuse. | MEDIUM | Pair normalized root/pattern rules with an explicit neutral/medical/anatomical/scientific allowlist and context-free safe-word boundary checks, validated against a golden corpus of Ukrainian, Russian, Surzhyk, and English edge cases (safe medical/everyday words vs obfuscated slurs/profanity). |
| **Strict `🤓` Translate lane policy (censor/refuse vs faithful translation conflict)** | Today `chatprompt/showsup.go` tells `🤓` Translate: *"Do not soften, censor or improve the message"*. If a member reacts `🤓` on a message containing profanity, a faithful translation trips the post-generation guard! Resolving this explicitly prevents silent mystery drops on `🤓`. | LOW | Update `TranslateStatic` so forbidden vocabulary in source messages is rendered neutrally/euphemistically (or omitted/redacted) rather than echoed verbatim, while still passing through the deterministic post-gen guard (1 retry with reminder to avoid forbidden terms, then silent drop on repeat violation, releasing `showsUpTranslateLatchKey`). |
| **Live-authority memoization per update / short TTL cache** | Running uncached `getChatMember` on every unaddressed group message in `chat_react.go` or `chat_chime.go` would burn Telegram API rate limits in active chats. | LOW | Follow `settingsGate`'s `settingsOwnerMemo` / `forwardBlockAuthMemo` pattern: check live `getChatMember` only **after** cheap message/addressing/roll/cooldown gates pass (so unaddressed non-matching messages cost 0 Telegram API calls), with a bounded short-TTL in-process memo for repeated checks within seconds and fail-closed on errors. |
| **Unified `chatprompt` capability manifest tested against live command registry** | Hardcoding command lists in `persona.md` risks prompt drift when future commands ship. A build/test check comparing the manifest against `DefaultHelpRegistry()` / `helpers.IsBotCommand` prevents drift automatically. | LOW | Keep the human-readable capability summary in `xenopersona` / `chatprompt`, and add a Go unit test asserting every command named in the manifest is a real registered command (or documented Settings page), catching renames or removals at `make test` time. |
| **Per-lane guardrail counters in developer `/stats` (IDs/counts only, zero text)** | Gives the bot owner immediate visibility into guard triggers, retry recoveries, and silent drops per replica without logging sensitive message content (`AGENTS.md` privacy rule). | LOW | Add atomic counters (`triggered`, `retry_recovered`, `dropped`) to `chatStatsSection()` in `chat_run.go` — zero DB tables, zero PII, zero message text in logs. |

### Anti-Features (Commonly Requested, Often Problematic)

Features that appear helpful on the surface but create maintenance, UX, or security problems for Xenobot-72.

| Feature | Why Requested | Why Problematic | Alternative |
|---------|---------------|-----------------|-------------|
| **Lecturing or scolding users when the guard triggers ("I cannot say bad words")** | Feels transparent when a request is refused or dropped. | Directly violates `v1.5-forbidden-lexicon.md` Category 12 ("Не повчай учасників чату щодо їхньої лексики та не коментуй обмеження власної поведінки"), invites adversarial baiting/gamification in chat, and creates noisy refusal spam. | 1 silent retry with strict reminder; if still violating, **silently drop** with zero group message. |
| **Auto-stripping / replacing matched words with `***` or `[censored]` in-place** | Seems easier than retrying + dropping. | Leaves broken, awkward, or grammatically mangled sentences, leaks the bot's intent to use profanity, and still risks contextually toxic phrasing slipping through. | Retry once cleanly so the LLM produces a natural non-violating reply; drop silently if the retry fails. |
| **Exposing forbidden lexicon settings or toggles to group admins (`pr` / `pf` / `ps`)** | Admins might ask to "turn off the filter" or add/remove words per group. | Weakens bot-wide behavioral baseline, lets one group's admin disable safety/lexicon rules, and expands `presence` + `BackupModulePresence` attack surface. | Keep the 12-category lexicon & post-gen guard **non-configurable, always-on** across all groups; admins still configure harmless `Tone`, `CharacterCard`, and topics within guardrail bounds. |
| **Using `chatBreaker` to count post-generation guard violations** | Treating a blocked generation as a "provider failure" looks consistent with other errors. | Lets a single adversarial user spam prompt-injection bait to trip the 5-failure group breaker and DoS AI replies for the entire community. | Guard triggers/drops **never** call `chatRecordFailure` and never mutate `chatBreaker`. |
| **Putting `chatconv` (LLM access & directive trust) into `BackupModulePresence` or `settings_copy.go`** | Convenient for cloning settings between groups. | `TestChatConversationsStayOutOfBackup` explicitly forbids putting `chat_conversations` in backups so an imported JSON file can never enable AI or downgrade Owner-only LLM authority. | Keep Level 1 & Level 2 authority fields in `chat_conversations` (`chatconv`), strictly Owner-only and excluded from `/export`, `/import`, `/reset`, and `settings_copy.go`. |
| **Regex-only naive substring matching on raw text** | Quick to implement in 20 lines. | Trivially bypassed by Cyrillic/Latin homoglyphs (`хyй`), leetspeak (`п1зда`), spacing (`х у й`), and censoring (`х*й`), while causing massive false positives on normal words (`підручник`, `мандарин`, `class`). | Use the deterministic multi-stage normalizer (invisible strip → NFKC → homoglyph fold → leetspeak fold → separator collapse) + boundary/stem rules + allowlist. |
| **Treating `adminindex` cache as sufficient for Owner/Admin LLM authority** | Avoids Telegram API `getChatMember` calls. | A recently demoted admin or transferred group owner stays in `adminindex` until the hourly sweep, violating live-verification requirements for Owner-only/Admin-only LLM access and trusted directives. | Verify live via `getChatMember` at enforcement time (after cheap gates), failing closed on Telegram errors and rejecting anonymous admins / `777000`. |

## Feature Dependencies

```
[12-Cat Forbidden Lexicon Spec (.planning/notes/v1.5-forbidden-lexicon.md)]
    ├──required by──> [System-Prompt Prohibition + Priority Rules (xenopersona & compact lanes)]
    ├──required by──> [Deterministic Post-Gen Guard (Normalizer + Lexicon Matcher)]
    │                      ├──required by──> [1-Retry-Then-Silent-Drop Delivery Wrapper]
    │                      └──required by──> [Memory / Lore / Follow-up Persistence Filter]
    └──enhances──────> [Anti-Hallucination Grounding Rules]

[Anti-Hallucination (b): Command/Feature Fact Sheet]
    └──reads/tests against──> [DefaultHelpRegistry() / Registered Commands & Settings Pages]

[Level 1 LLM Access Control (All / Admins / Owner, live-verified)]
    ├──requires──> [chatconv Schema/Migration + Cache Invalidation]
    ├──requires──> [Settings `p` UI Update (<= 8 rows, OwnerOnly, PrivateOnly, 8 locales)]
    ├──gates──────> [All AI Entrypoints: chat_watch, /ask, /unroll*, ✍, /referendum, /inspect, 🤓, chime, react]
    └──prerequisite for──> [Level 2 Directive Trust Hierarchy (active in All-members mode)]
                               └──requires──> [Live Role Tagging in chatprompt (Trusted vs Untrusted)]
```

### Dependency Notes

- **Canonical Lexicon precedes both Prompting and Guard:** Both the prompt layer (all lanes) and the deterministic Go matcher derive from `.planning/notes/v1.5-forbidden-lexicon.md`. Building the Go normalizer + matcher as a leaf package (like `xenobot/utils/namecanon` or `xenobot/utils/chatprompt`) allows `chatMemoryAcceptNotes`, `chatLoreAcceptItems`, `chat_run`, `chat_chime`, `chat_brief`, `chat_polls`, `chat_inspect`, `showsup_translate`, and `showsup_ritual` to share one tested implementation.
- **Guard Retry interacts with existing Language Retry (`chat_run.go`):** `chatProcessJob` already performs up to 1 retry for script mismatch (`chatScriptMismatch`). The post-generation guard retry must coordinate with it (e.g., max 1 guard retry after text filtering, preserving `ReplyLanguageReminder`, and capping total extra calls so latency/budgets stay bounded inside `chatJobTimeout` = 60s).
- **Level 1 Access Control precedes Level 2 Directive Trust:** Level 2 (`Trusted role` vs `Untrusted member` steering in `All`-members mode) only applies when Level 1 is set to `All` (when Level 1 is `Admins` or `Owner`, untrusted members are already gated out before any AI job starts). Note also that `chat_react.go` currently checks `presenceMessageAllowed` (which does NOT check `conv.Audience`!) — v1.5 must add the Level 1 access check to `chat_react.go` (or skip AI reactions from non-allowed users when `Admins`/`Owner` mode is set) so background AI lanes cannot be triggered by unauthorized members.
- **Settings `p` 8-row limit forces careful UI layout:** `settings_chat.go` currently renders **8 rows** when Anthropic, Google, and Featherless are all configured (row 1: toggle; rows 2–3: 3 providers at 2/row; row 4: Audience; row 5: Log; row 6: `/judge` dest; row 7: Memories + Presence; row 8: Back + Close). Adding Level 1 (3 buttons: `All | Admins | Owner` on row 4) fits in 0 extra rows; Level 2 (`Directive Trust`) must either live on an Owner-only sub-page opened from `p` (e.g., replacing or sharing a row, or a dedicated button) or merge existing rows cleanly so `TestSettingsChatOwnerFlow` / 8-row ceiling never overflows.
- **`presence` vs `chatconv` authority boundary:** `Tone`, `CharacterCard`, `ChimeTopics`, `ReactTopics`, `BotNames`, `LoreEnabled`, `FollowupsEnabled` are admin-configurable on `pr`/`pf`/`ps`/`pm` (requiring `settingsRightChangeInfo`), whereas LLM Access Mode & Directive Trust are **Owner-only** (`settingsRightOwner`) on `p` (`chatconv`). Admins cannot grant themselves or members LLM access or override directive trust.
- **Backup & Copy Settings isolation:** `chatconv` is explicitly excluded from `db/backup` (`TestChatConversationsStayOutOfBackup`) and `settings_copy.go` (`copy_settings` copies only event messages & moderation tuning). Keeping Level 1 & Level 2 inside `chatconv` automatically preserves this security boundary.

## MVP Definition

### Launch With (v1.5)

Everything in the 5 v1.5 pillars is table stakes for this milestone:

- [ ] **Canonical 12-category lexical prohibition + behavioral priority** across `xenopersona` (`persona.md`, `persona_uk.md`) and all compact `chatprompt` lanes (`brief`, `referendum`, `inspect`, `tiebreak`, `reaction`, `translate`, `memory`, `lore`).
- [ ] **Deterministic Go post-generation guard** (NFKC/invisible strip, Cyrillic↔Latin homoglyph fold, leetspeak fold, separator/censor collapse, stem/boundary/abbreviations/euphemisms matching + medical/scientific allowlist).
- [ ] **1 silent retry then silent drop** across all Telegram-delivering AI lanes (`conversation`, `chime`, `followup`, `ritual`, `brief`, `referendum`, `tiebreak`, `inspect`, `translate`), never tripping `chatBreaker` and never posting canned error/lecture messages.
- [ ] **Memory, Lore & Follow-up persistence hygiene** (`chatMemoryAcceptNotes`, `chatLoreAcceptItems`) dropping any violating item before DB write, plus prompt priority keeping `Tone`/`CharacterCard`/`Style`/`ambient` subordinate.
- [ ] **Three-way anti-hallucination** across prompts: (a) no fabricated chat/member/lore/quote facts, (b) grounded Xenobot-72 command/feature/settings fact sheet, (c) honest uncertainty on unknown real-world facts.
- [ ] **Two-level LLM authority & access control**: Level 1 (`All` / `Admins` / `Owner`, live-verified via `getChatMember`, covering all AI entrypoints including `chat_react.go`) + Level 2 (`Owner only` / `Admins + Owner` directive trust in `All` mode, live role tagging in `chatprompt`, untrusted prompt-injection resistance) in Owner-only private Settings `p` (≤ 8 rows, 8 locales, excluded from Backup).

### Add After Validation (v1.5.x)

- [ ] **Developer `/stats` guardrail telemetry counters** (per-replica counts of guard hits, retry recoveries, silent drops per lane — zero text/IDs).
- [ ] **Corpus-driven false-positive/evasion tuning** once live Ukrainian/English group logs reveal real edge cases (e.g., new slang/memes or benign technical terms needing allowlisting).
- [ ] **Automated manifest drift test** verifying every command/settings page referenced in `xenopersona`'s Xenobot-72 fact sheet matches `DefaultHelpRegistry()` / `settingsPages`.

### Future Consideration (v2+)

- [ ] **v1.4 Phase 40 "Bigger Bets"** (voice replies, small games, AI welcome) — explicitly deferred in `PROJECT.md`; any future AI lane added in v2+ will automatically inherit the shared `chatprompt` guard block + post-gen guard wrapper.
- [ ] **Per-group custom allowed/blocked vocabulary overrides** — deliberately excluded in v1.5 to keep the 12-category baseline non-negotiable; revisit only if a specific trusted community requires domain-specific exemptions.

## Feature Prioritization Matrix

| Feature | User Value | Implementation Cost | Priority |
|---------|------------|---------------------|----------|
| Deterministic post-gen guard (normalizer + 12-cat matcher + allowlist) | HIGH | HIGH | P1 |
| 1 silent retry + silent drop wrapper (breaker-safe) across all delivery lanes | HIGH | MEDIUM | P1 |
| 12-category + priority system prompts across `xenopersona` & all `chatprompt` lanes | HIGH | MEDIUM | P1 |
| Memory, Lore & Follow-up persistence hygiene filters | HIGH | LOW | P1 |
| Three-way anti-hallucination (chat/lore, Xenobot-72 fact sheet, uncertainty) | HIGH | MEDIUM | P1 |
| Level 1 LLM Access Control (`All`/`Admins`/`Owner`, live-verified) + Settings `p` UI (8-row, 8 locales) | HIGH | MEDIUM | P1 |
| Level 2 Directive Trust Hierarchy (`Owner`/`Admins+Owner`) + live role tagging | HIGH | HIGH | P1 |
| `🤓` Translate softening/guardrail alignment | MEDIUM | LOW | P2 |
| Developer `/stats` guardrail counters & manifest drift test | MEDIUM | LOW | P2 |

**Priority key:**
- P1: Must have for Milestone v1.5
- P2: Should have in v1.5 if low cost, or v1.5.x follow-up
- P3: Deferred to future milestones

## Competitor Feature Analysis

| Feature | GroupHelp (Telegram) | Generic AI Chatbots (Combot / Rose-style AI add-ons) | Xenobot-72 v1.5 Approach |
|---------|----------------------|-------------------------------------------------------|--------------------------|
| **Forbidden vocabulary & anti-bypass** | Static group blacklist/word filters for user moderation only (no AI persona). | Relies purely on provider safety filters or a basic English-only prompt line; trivially adopts chat slang/profanity in Slavic/mixed chats. | Multi-layer defense: canonical 12-category UK/RU/Surzhyk/EN prompt rules + deterministic Go normalizer (homoglyphs, leetspeak, separators, censors) + 1 silent retry then silent drop. |
| **Memory & context poisoning defense** | N/A (no AI memory/lore). | Stores raw user facts or chat summaries directly into context, allowing toxic catchphrases or prompt injections to persist across sessions. | Code-level deterministic filtering (`chatMemoryAcceptNotes`, `chatLoreAcceptItems`) before DB write + strict untrusted data framing + behavior-over-adaptation priority. |
| **Bot-capability anti-hallucination** | Static `/help` menus only. | Frequently hallucinates commands from rival bots (GroupHelp/Rose) or invents non-existent settings. | Embedded Xenobot-72 command/settings fact sheet + strict "say unknown instead of guessing" epistemic rules across all lanes. |
| **LLM Access & Directive Trust** | Command permissions are binary (all vs admins) using Telegram admin status. | Binary enable/disable or basic role check; no distinction between "who may chat with the bot" and "whose stylistic/rule directives the bot obeys". | Two-level Owner-only controls in private Settings: live-verified Access Mode (`All`/`Admins`/`Owner`) + Directive Trust Hierarchy in `All` mode so members can chat while only Owner/Admins can steer behavior. |

## Sources

- Project scope & milestone goals: `.planning/PROJECT.md`
- Canonical forbidden lexicon & behavioral priority spec: `.planning/notes/v1.5-forbidden-lexicon.md`
- Codebase architecture & constraints: `AGENTS.md`
- Existing AI lanes & prompt builders inspected in `Xenobot-72-fresh`:
  - `xenobot/utils/xenopersona/` (`xenopersona.go`, `persona.md`, `persona_uk.md`)
  - `xenobot/utils/chatprompt/` (`chatprompt.go`, `ambient.go`, `chime.go`, `followup.go`, `lore.go`, `memory.go`, `reaction.go`, `reply.go`, `showsup.go`, `toys.go`)
  - `xenobot/modules/` (`chat.go`, `chat_watch.go`, `chat_run.go`, `chat_converse.go`, `chat_send.go`, `chat_prompt.go`, `chat_language.go`, `chat_leak.go`, `chat_history.go`, `chat_log.go`, `chat_style.go`, `chat_chime.go`, `chat_memory.go`, `chat_lore.go`, `chat_followup_worker.go`, `chat_brief.go`, `chat_brief_prompt.go`, `chat_polls.go`, `chat_inspect.go`, `chat_react.go`, `showsup_translate.go`, `showsup_ritual.go`, `showsup_banter.go`, `presence_reactions.go`)
  - Settings, persistence & backup inspected in `Xenobot-72-fresh`: `xenobot/modules/settings_chat.go`, `settings_chat_test.go`, `settings_presence.go`, `settings_presence_personality.go`, `settings_presence_speaking.go`, `settings_presence_remembers.go`, `settings_presence_gestures.go`, `settings_access.go`, `settings_gate.go`, `settings_pages.go`, `xenobot/db/chatconv/repository.go`, `xenobot/db/presence/repository.go`, `xenobot/db/backup/types.go`, `xenobot/db/backup/chatconv_backup_test.go`, `xenobot/utils/namecanon/canon.go`, `locales/config.yml`

---
*Feature research for: Xenobot-72 Milestone v1.5 (AI Guardrails, Anti-Hallucination & Authority Control)*
*Researched: 2026-12-03*
