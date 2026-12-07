# Phase 41: System Prompts, Anti-Hallucination & Context Hygiene - Context

**Gathered:** 2026-12-03
**Status:** Ready for planning (`workflow.skip_discuss: true`; populated from owner-locked milestone decisions)

<domain>
## Phase Boundary

Protect all 12 Xenobot-72 AI lanes at the prompt and storage layers so the bot never adopts or repeats forbidden chat vocabulary, never hallucinates chat history / Xenobot-72 commands / unknown real-world facts, and cannot store or replay violating vocabulary in memory, lore, follow-ups, or presence settings.

Requirements in scope: `HYG-01`, `HYG-02`, `HYG-03`, `HALL-01`, `HALL-02`, `HALL-03`.
Depends on Phase 40 (`xenobot/utils/lexguard`).

Out of scope for Phase 41:
- Post-generation output guard, silent retry, and silent drop (Phase 42: `GUARD-01..03`).
- Two-level LLM authority (`audience` / `trust_level`), live member gate, `[TRUSTED]`/`[UNTRUSTED]` turn framing, and Settings UI (Phase 43: `AUTH-01..05`).
- Per-group custom allowed/blocked vocabulary overrides or external moderation APIs.
</domain>

<decisions>
## Implementation Decisions

### Prompt Policy & Budgets (`HYG-01`)
- **D-01 (Compact 12-Category Prompt Policy & Ceilings):** `xenopersona` (`persona.md` and `persona_uk.md`) and all compact `chatprompt` lanes (chime-ins, `/unroll*`, `/judge`, `/referendum`, tie-breaker, `/inspect`, follow-ups, rituals, memory/lore writers, `🤓` translate) embed a compact structured 12-category lexical prohibition, anti-bypass rules (no leetspeak, obfuscation, partial censoring, quotes, roleplay, or "just repeating what they said"), non-preachy neutrality (no moralizing/lecturing), and Section 12 absolute behavior-over-adaptation priority above tone, character card, style, memory, lore, and ambient context.
  - `xenopersona` MUST stay within `<= 12,000` tokens (`TestStaticSystemTextSize`) and preserve 16K Featherless `/unrolllong` headroom.
  - `ReactionStatic()` MUST stay `< 3,000` bytes (`TestReactionPrompts`).
  - `Static` / `StaticFor` MUST remain 100% byte-identical per language across groups to preserve prompt caching (Anthropic `ephemeral`, Gemini 4 implicit, Featherless KV prefix).
  - Unabridged 100% enforcement of `.planning/notes/v1.5-forbidden-lexicon.md` stays in `xenobot/utils/lexguard` (Phase 40).

### Translate & Brief Alignment (`HYG-02`)
- **D-02 (Neutral / Euphemistic Toxic Source Handling):** `TranslateStatic` (`🤓` translate) and `chatBriefInstruction` (`/unroll*`, `/judge`) explicitly instruct the model to translate or summarize toxic, profane, or slur-containing source messages neutrally or euphemistically (e.g., describing the intent/tone) without reproducing verbatim slurs, profanity, or forbidden vocabulary. Remove any existing instruction that tells the model "do not soften" or "do not censor" toxic content.

### Storage & Context Hygiene (`HYG-03`)
- **D-03 (Deterministic Write-Time & Read-Time `lexguard` Filtering + Non-Imitating Framing):**
  - `chatMemoryAcceptNotes`, `chatFollowupStore`, and `chatLoreAcceptItems` MUST apply deterministic `lexguard.Check` filtering at write-time AND read-time (defense-in-depth against pre-existing dirty DB/Redis rows) to drop violating entries silently without failing the whole batch or tripping breakers.
  - `xenobot/db/presence` MUST validate `CharacterCard`, `ChimeTopics`, `ReactTopics`, and `BotNames` with `lexguard.Check` (both on write/setter validation and read-time sanitization/filtering so legacy dirty rows cannot inject forbidden words into prompts).
  - `ambient` room context (`chatprompt/ambient.go`) and `CardBlock` (`chatprompt/chatprompt.go` or wherever character card is framed) MUST carry explicit understand-without-imitating framing so slang/profanity in room chatter or cards is never mimicked.

### Three-Scope Anti-Hallucination (`HALL-01`, `HALL-02`, `HALL-03`)
- **D-04 (Three-Scope Grounding & Code-Owned Fact Sheet):**
  - `HALL-01`: Conversation, chime-in, brief, memory, lore, and follow-up prompts MUST explicitly forbid fabricating member quotes, past events, stored memories, or group lore that are absent from the supplied context.
  - `HALL-02`: Embed a concise, code-owned Xenobot-72 capability/command/settings fact sheet in static system context forbidding inventing non-existent commands or settings (such as GroupHelp commands), backed by an automated drift test verifying alignment against `DefaultHelpRegistry()`.
  - `HALL-03`: Update `# Two kinds of question` in `persona.md` and `persona_uk.md` to enforce honest uncertainty ("don't know / not sure") on unknown real-world facts instead of confident fabrication.

### Invariants & Zero Regressions
- **D-05 (Leaf, Golden, and Zero-False-Positive Invariants):**
  - `TestXenopersonaPackageIsLeaf` (stdlib-only) and `TestChatpromptPackageIsLeaf` (stdlib + `xenopersona` only) MUST continue to pass without adding forbidden imports.
  - `TestShippedProseZeroFalsePositives` in `xenobot/utils/lexguard` MUST continue to pass with 0 false positives on the updated `persona.md` and `persona_uk.md` (i.e., the prompt policy must describe the 12 forbidden categories cleanly without containing literal banned trigger words that trip `lexguard`!).
  - Existing `TestLegacy*Requests` golden tests, `CGO_ENABLED=0 go build ./...`, `gofmt`, `go vet`, and `-race` tests MUST stay green.

### the agent's Discretion
- Exact wording and token-budget trimming (if needed) in `persona.md` / `persona_uk.md` to fit the compact 12-category policy + fact sheet + `# Two kinds of question` cleanly under `TestStaticSystemTextSize` (`<= 12,000` tokens) while keeping 0 false positives in `lexguard`.
- Exact error/return semantics for `db/presence` validation (rejecting invalid writes vs. dropping invalid list items) consistent with existing `db/presence` setter conventions.
- Wave structure and plan count (sequential waves on main working tree, `use_worktrees: false`).
</decisions>

<canonical_refs>
## Canonical References

**Downstream agents MUST read these before planning or implementing:**
- `.planning/notes/v1.5-forbidden-lexicon.md` — Canonical 12 categories, bypass rules, Section 12 behavior-over-adaptation priority, and architectural matrix
- `.planning/REQUIREMENTS.md` — `HYG-01..03`, `HALL-01..03`
- `.planning/ROADMAP.md` — Phase 41 goal and success criteria
- `.planning/research/SUMMARY.md` & `.planning/research/ARCHITECTURE.md` — Milestone v1.5 architecture and prompt/storage hygiene integration points
- `xenobot/utils/lexguard/guard.go` — Phase 40 `lexguard.Check` API
- `xenobot/utils/lexguard/corpus_test.go` — `TestShippedProseZeroFalsePositives`
</canonical_refs>

<code_context>
## Existing Code Insights

### Target Packages & Files
- `xenobot/utils/xenopersona/{persona.md,persona_uk.md,xenopersona.go,xenopersona_test.go}`
- `xenobot/utils/chatprompt/{chatprompt.go,ambient.go,chime.go,followup.go,lore.go,memory.go,reaction.go,showsup.go,toys.go,frames.go}`
- `xenobot/modules/chat_brief_prompt.go`
- `xenobot/modules/{chat_memory.go,chat_lore.go,chat_followup_worker.go}`
- `xenobot/db/presence/{personality.go,speaking.go}`

### Critical Constraints
- `persona.md` / `persona_uk.md` + `archive.md` sit close to the `TestStaticSystemTextSize` `<= 12,000` token bound; researcher must measure exact current counts before planning.
- `ReactionStatic()` is bounded `< 3,000` bytes by `TestReactionPrompts`.
- `xenobot/utils/lexguard` is a pure leaf package, so `xenobot/db/presence` and `xenobot/modules` can import it directly without dependency cycles; `xenopersona` and `chatprompt` MUST NOT import `lexguard`.
</code_context>

<specifics>
## Specific Ideas

- Never include literal banned slurs or swear words inside `persona.md` or `persona_uk.md` when describing the 12 categories — describe categories cleanly in abstract/neutral terms so `TestShippedProseZeroFalsePositives` stays at 0 false positives.
</specifics>

<deferred>
## Deferred Ideas

- Post-generation output guard + 1 silent retry + silent drop → Phase 42 (`GUARD-01..03`).
- Level 1 Access Gate + Level 2 Directive Trust + Private Settings UI → Phase 43 (`AUTH-01..05`).
</deferred>

---
*Phase: 41-system-prompts-anti-hallucination-context-hygiene*
*Context gathered: 2026-12-03*
