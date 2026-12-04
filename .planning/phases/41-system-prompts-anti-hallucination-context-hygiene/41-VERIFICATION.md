---
phase: 41-system-prompts-anti-hallucination-context-hygiene
verified: 2026-12-04T14:25:00Z
status: passed
score: 4/4 must-haves verified
covered_files:
  - ".planning/phases/41-system-prompts-anti-hallucination-context-hygiene/41-01-PLAN.md"
  - ".planning/phases/41-system-prompts-anti-hallucination-context-hygiene/41-01-SUMMARY.md"
  - ".planning/phases/41-system-prompts-anti-hallucination-context-hygiene/41-02-PLAN.md"
  - ".planning/phases/41-system-prompts-anti-hallucination-context-hygiene/41-02-SUMMARY.md"
  - ".planning/phases/41-system-prompts-anti-hallucination-context-hygiene/41-03-PLAN.md"
  - ".planning/phases/41-system-prompts-anti-hallucination-context-hygiene/41-03-SUMMARY.md"
  - "AGENTS.md"
  - "locales/en.yml"
  - "locales/es.yml"
  - "locales/fr.yml"
  - "locales/hi.yml"
  - "locales/id.yml"
  - "locales/pt.yml"
  - "locales/ru.yml"
  - "locales/uk.yml"
  - "xenobot/db/presence/personality.go"
  - "xenobot/db/presence/personality_test.go"
  - "xenobot/db/presence/repository.go"
  - "xenobot/db/presence/speaking.go"
  - "xenobot/db/presence/speaking_test.go"
  - "xenobot/i18n/settings_locale_test.go"
  - "xenobot/modules/chat_brief_prompt.go"
  - "xenobot/modules/chat_brief_prompt_test.go"
  - "xenobot/modules/chat_factsheet_test.go"
  - "xenobot/modules/chat_followup_worker.go"
  - "xenobot/modules/chat_hygiene_test.go"
  - "xenobot/modules/chat_lore.go"
  - "xenobot/modules/chat_memory.go"
  - "xenobot/modules/chat_prompt_hygiene_test.go"
  - "xenobot/modules/chat_watch_test.go"
  - "xenobot/modules/settings_presence_personality.go"
  - "xenobot/modules/settings_presence_speaking.go"
  - "xenobot/utils/chatprompt/ambient.go"
  - "xenobot/utils/chatprompt/ambient_test.go"
  - "xenobot/utils/chatprompt/chatprompt_test.go"
  - "xenobot/utils/chatprompt/chime.go"
  - "xenobot/utils/chatprompt/chime_test.go"
  - "xenobot/utils/chatprompt/followup.go"
  - "xenobot/utils/chatprompt/followup_test.go"
  - "xenobot/utils/chatprompt/guardrails.go"
  - "xenobot/utils/chatprompt/lore.go"
  - "xenobot/utils/chatprompt/lore_test.go"
  - "xenobot/utils/chatprompt/memory.go"
  - "xenobot/utils/chatprompt/memory_test.go"
  - "xenobot/utils/chatprompt/reaction.go"
  - "xenobot/utils/chatprompt/reaction_test.go"
  - "xenobot/utils/chatprompt/showsup.go"
  - "xenobot/utils/chatprompt/showsup_test.go"
  - "xenobot/utils/chatprompt/toys.go"
  - "xenobot/utils/chatprompt/toys_test.go"
  - "xenobot/utils/xenopersona/archive.md"
  - "xenobot/utils/xenopersona/factsheet.go"
  - "xenobot/utils/xenopersona/persona.md"
  - "xenobot/utils/xenopersona/persona_uk.md"
  - "xenobot/utils/xenopersona/xenopersona.go"
  - "xenobot/utils/xenopersona/xenopersona_test.go"
covered_digest: "v4:sha256:98e52881d0e09af4013d72f1632603a00614e5e1d191c2fc2f021620d4bf8787"
behavior_unverified: 0
overrides_applied: 0
human_verification: []
---

# Phase 41: System Prompts, Anti-Hallucination & Context Hygiene Verification Report

**Phase Goal:** All 12 AI lanes carry consistent lexical prohibition, anti-hallucination, and non-imitating rules inside prompt budgets, and persistent memory, lore, follow-ups, and presence settings cannot store or replay violating vocabulary.
**Verified:** 2026-12-04T14:25:00Z
**Status:** passed
**Re-verification:** No — initial verification

## Goal Achievement

### Observable Truths (ROADMAP Success Criteria)

| # | Truth | Status | Evidence |
| --- | --- | --- | --- |
| 1 | `xenopersona` (EN/UK) and all compact `chatprompt` lanes enforce the 12-category lexical prohibition, anti-bypass rules, non-preachy neutrality, and Section 12 behavior-over-adaptation priority above tone, character card, style, memory, lore, and ambient context, keeping `Static` byte-identical per language within existing token/byte ceilings (`<= 12,000` tokens in `xenopersona`, `< 3,000` B in `ReactionStatic`). | ✓ VERIFIED | `persona.md:52-56` & `persona_uk.md:52-56` embed categories (1)-(12), anti-bypass, non-preachy neutrality, Section 12 medical exception, and absolute priority; `archive.md` trimmed from 38,984 to 33,174 runes (`-5,810` runes) keeping all 12 canon strings (`TestStaticSystemTextKeepsTheCanonRules`). `StaticSystemText()` = 45,873 runes (~11,468 tokens) and `StaticSystemTextFor("uk")` = 46,105 runes (~11,526 tokens), byte-identical across calls. `chatprompt/guardrails.go:10` (`CompactLexiconRule`, 649 B) is wired into `TranslateStatic` (1,811 B), `ReactionStatic` (2,306 B < 3,000 B), `ReferendumStatic` (1,874 B < 3,000 B), `InspectStatic` (1,892 B < 3,000 B), `TieBreakerStatic` (1,514 B), `MemoryStatic` (2,522 B, omitting `"followups"`), `MemoryStaticWithFollowups` (3,562 B), `LoreStatic` (2,540 B, `strings.Count(..., "{") == 2`), `ChimeDynamic`, `FollowupDynamic`, and `chatBriefInstruction` (`chatBriefShort` 1,495 B, `chatBriefLong` 1,556 B, `chatBriefJudge` 2,185 B); `RitualUser` enforces non-vulgar/non-preachy rules under `StaticFor(code)` (`showsup_ritual.go:500`). |
| 2 | `TranslateStatic` (`🤓` translate) and `chatBriefInstruction` (`/unroll*`, `/judge`) translate and summarize toxic source messages neutrally or euphemistically without reproducing verbatim slurs or profanity. | ✓ VERIFIED | `showsup.go:33-43` removed the old uncensored translation directive and embeds `CompactNeutralReportRule` (230 B) + `CompactLexiconRule`; `chat_brief_prompt.go:64-73` embeds `CompactNoFabricationRule`, `CompactNeutralReportRule`, and `CompactLexiconRule` for `/unrollshort`, `/unrolllong`, `/judge`, and silent PM briefs (`chat_brief.go:529`). `TestTranslatePrompts`, `TestShowsUpTranslate`, `TestChatBriefPrompt` (including `< 16,000` combined tokens at 30k cap), and `TestPromptHygieneZeroFalsePositives` PASS under `-tags testtools -race`. |
| 3 | Deterministic `lexguard` write-time and read-time hygiene drops violating entries from `chatMemoryAcceptNotes`, `chatFollowupStore`, `chatLoreAcceptItems`, and `db/presence` fields (`CharacterCard`, `ChimeTopics`, `ReactTopics`, `BotNames`), while `ambient` room context and `CardBlock` carry explicit understand-without-imitating framing. | ✓ VERIFIED | `db/presence/personality.go:48,87-103,169,202` & `speaking.go:86-100` enforce `ErrLexicalViolation` on write (`NormalizeTopics`, `NormalizeBotNames`, `NormalizeCharacterCard`, `Set*`, `ReplacePortableTx`) and scrub dirty legacy DB/msgpack rows on read (`splitStoredList`, `filterCleanStoredList`, `repository.go:197-213` `normalizeSettings` called by `Get`, `GetFresh`, `ReplacePortableTx`); `settings_presence_speaking.go:413` & `settings_presence_personality.go:419` map `ErrLexicalViolation` to 8-locale `settings_pf_refuse_lexical` before blank fallback. `chat_memory.go:206,229-250,403,460` filters write (`chatMemoryAcceptNotes` + `chatFollowupStore`), read (`chatMemoryNotesFor`), and `MemoryUser` input while preserving raw `existing` for `membermem.ReplaceIf` CAS. `chat_lore.go:58,282,406` filters `chatLoreAcceptItems`, `chatLoreFor`, and `LoreUser` input while preserving raw `existing` for `grouplore.ReplaceIf` CAS. `chat_followup_worker.go:319,381-386` runs `checkHygiene` before `checkTiming`/`checkMember`/`takeGate`/`checkBreakerAndBudgets`, deleting dirty rows with zero Telegram/Redis-gate/AI calls and zero-PII logs. `ambient.go:23,70,74`, `chime.go:34-36,105,128`, `memory.go:115`, and `lore.go:34` carry explicit understand-without-imitating framing. |
| 4 | Prompts across conversation, chime-in, brief, memory, lore, and follow-up lanes forbid fabricating member quotes, events, memories, or group lore absent from supplied context; an embedded code-owned Xenobot-72 capability/command/settings fact sheet prevents inventing non-existent commands (verified by an automated drift test against `DefaultHelpRegistry()`); and `# Two kinds of question` in `persona.md` and `persona_uk.md` enforces honest uncertainty ("don't know / not sure") on unknown real-world facts. | ✓ VERIFIED | `HALL-01`: `persona.md:48,60`, `persona_uk.md:48,60`, `ambient.go:70,74`, `chime.go:157,201`, `chat_brief_prompt.go:67`, `memory.go:25,115`, `followup.go:26,29`, `lore.go:23,34`, `toys.go:64,191,321` forbid fabricating quotes/events/memories/lore absent from supplied context. `HALL-02`: `xenopersona/factsheet.go:17-263` builds a stdlib-only 32-module / 53-command / `/settings`-distinguishing fact sheet (`1,484` runes) inserted between persona and archive in `xenopersona.go:30,34`; `TestXenopersonaFactSheetMatchesRegistry` (`chat_factsheet_test.go:23-103`) proves exact 32-module match with `DefaultHelpRegistry()`, `helpers.IsBotCommand` parity for all slash tokens in EN/UK static text, `AltHelpOptions["Chat"]` command parity, non-command topic exclusion, and zero `lexguard` hits. `HALL-03`: `persona.md:36` & `persona_uk.md:36` enforce explicit honest uncertainty (`"not sure"` / `"не впевнена"`) on unknown real-world facts while retaining the real-world vs series boundary. |

**Score:** 4/4 truths verified (0 present, behavior-unverified)

### Context Decisions Verification (`41-CONTEXT.md` `D-01`..`D-05`)

| Decision | Summary | Status | Evidence |
| --- | --- | --- | --- |
| `D-01` | Compact 12-category lexical policy, anti-bypass, non-preachy neutrality, Section 12 priority, `<= 12,000` tokens (`xenopersona`), `< 3,000` B (`ReactionStatic`), byte-identical `Static`/`StaticFor` per language | ✓ VERIFIED | `persona.md:52-56`, `persona_uk.md:52-56`, `chatprompt/guardrails.go:10`, `TestStaticSystemTextSize` (11,468 EN / 11,526 UK), `TestPromptHygieneZeroFalsePositives` (`ReactionStatic` 2,306 B) |
| `D-02` | Neutral/euphemistic toxic source handling in `TranslateStatic` and `chatBriefInstruction`, removing uncensored directive | ✓ VERIFIED | `showsup.go:33-43`, `chat_brief_prompt.go:64-73`; `TestTranslatePrompts`, `TestShowsUpTranslate`, `TestChatBriefPrompt` pass |
| `D-03` | Deterministic write-time & read-time `lexguard` filtering in `chatMemoryAcceptNotes`, `chatFollowupStore`, `chatLoreAcceptItems`, `db/presence` (`CharacterCard`, `ChimeTopics`, `ReactTopics`, `BotNames`), plus non-imitating framing on `ambient` and `CardBlock` | ✓ VERIFIED | `db/presence/{personality,speaking,repository}.go`, `chat_memory.go`, `chat_lore.go`, `chat_followup_worker.go`, `ambient.go`, `chime.go`; `TestChatMemoryHygieneWriteAndRead`, `TestChatLoreHygieneWriteAndRead`, `TestFollowupWorkerHygieneDrops`, `TestPresenceHygieneApplyAndRead` pass |
| `D-04` | Three-scope anti-hallucination (`HALL-01` grounding, `HALL-02` code-owned fact sheet + `DefaultHelpRegistry()` drift test, `HALL-03` `# Two kinds of question` honest uncertainty) | ✓ VERIFIED | `factsheet.go`, `chat_factsheet_test.go`, `persona.md`, `persona_uk.md`, `chatprompt/*.go`, `chat_brief_prompt.go` |
| `D-05` | Leaf invariants (`xenopersona`, `chatprompt`, `lexguard`), `TestShippedProseZeroFalsePositives` = 0 hits, legacy golden tests, `CGO_ENABLED=0 go build ./...`, `go vet`, `-race`, `check-translations`, `test-shard-check` | ✓ VERIFIED | All verified directly (commands below) |

### Decision Coverage Gate (`check.decision-coverage-verify`)

```json
{
  "skipped": false,
  "blocking": false,
  "total": 5,
  "honored": 5,
  "not_honored": [],
  "message": "All trackable CONTEXT.md decisions are honored by shipped artifacts."
}
```

### Required Artifacts

| Artifact | Expected | Status | Details |
| --- | --- | --- | --- |
| `xenobot/utils/xenopersona/archive.md` | Trimmed series canon archive preserving all 12 canon substrings | ✓ VERIFIED | 33,174 runes (`5,810` runes trimmed from 38,984); all 12 `TestStaticSystemTextKeepsTheCanonRules` substrings & zero URLs verified |
| `xenobot/utils/xenopersona/factsheet.go` | Stdlib-only code-owned module/command/settings fact sheet | ✓ VERIFIED | 263 lines; exports `FactSheetEntry`, `FactSheetModuleNames`, `FactSheetCommands`, `FactSheetText` (1,484 runes, 32 modules, 53 commands); `TestXenopersonaPackageIsLeaf` passes |
| `xenobot/utils/xenopersona/xenopersona.go` | Byte-identical EN/UK static assembly embedding `FactSheetText()` | ✓ VERIFIED | 64 lines; `staticText` & `staticTextUK` place `FactSheetText()` between persona and `stripLeadingComment(archiveMD)` |
| `xenobot/utils/xenopersona/persona.md` | EN persona with 12-category policy, Section 12 priority, `HALL-01`, `HALL-03` | ✓ VERIFIED | 73 lines; contains `# Two kinds of question` (`not sure`), `HALL-01` grounding, and `## Language and conduct boundaries` |
| `xenobot/utils/xenopersona/persona_uk.md` | UK persona mirror with `HALL-01`, `HALL-03`, 12-category policy | ✓ VERIFIED | 73 lines; contains `# Два види запитань` (`не впевнена`), `HALL-01` grounding, `## Межі мови та поведінки`, 0 `lexguard` hits |
| `xenobot/utils/xenopersona/xenopersona_test.go` | Leaf, stability, size ceiling, and guardrail assertions | ✓ VERIFIED | 243 lines; adds `TestStaticSystemTextEmbedsFactSheet` & `TestStaticSystemTextGuardrails`; all 11 tests pass under `-race` |
| `xenobot/modules/chat_factsheet_test.go` | Automated `DefaultHelpRegistry()`, `helpers.IsBotCommand`, and `lexguard` drift test | ✓ VERIFIED | 103 lines (`//go:build testtools`, single-line signature); passes under `-race` and `make test-shard-check` |
| `xenobot/utils/chatprompt/guardrails.go` | Stdlib-only shared compact guardrail constants | ✓ VERIFIED | 21 lines; exports `CompactLexiconRule` (649 B), `CompactNeutralReportRule` (230 B), `CompactNoFabricationRule` (159 B), `CompactNonImitationLine` (134 B); zero braces; `TestChatpromptPackageIsLeaf` passes |
| `xenobot/utils/chatprompt/showsup.go` | Aligned `TranslateStatic` (`HYG-02`) and `RitualUser` | ✓ VERIFIED | 118 lines; uncensored directive removed; embeds `CompactNeutralReportRule` & `CompactLexiconRule` (1,811 B) |
| `xenobot/modules/chat_brief_prompt.go` | Aligned `chatBriefInstruction` (`/unroll*`, `/judge`) | ✓ VERIFIED | 451 lines; embeds `CompactNoFabricationRule`, `CompactNeutralReportRule`, `CompactLexiconRule`; `short`=1,495 B, `long`=1,556 B, `judge`=2,185 B |
| `xenobot/utils/chatprompt/ambient.go` | Non-imitation header + `CompactNonImitationLine` in `UserWithMedia` | ✓ VERIFIED | 195 lines; preserves `UserWithAmbient(nil, ...)` == `UserWithFiles(...)` byte identity |
| `xenobot/utils/chatprompt/chime.go` | Non-imitation `CardBlock`, lexical-priority `StyleLine`/`ReplyStyleLine`, grounded `ChimeDynamic`/`ChimeUser` | ✓ VERIFIED | 279 lines; preserves `ReplyStyleLine` forbidden-token guard and `ChimeUser` suffix |
| `xenobot/utils/chatprompt/reaction.go` | `ReactionStatic` (< 3,000 B) aligned with `CompactLexiconRule` | ✓ VERIFIED | 292 lines (2,306 B); removes `🖕`/`🤬`, protects `reactionTopicLine` |
| `xenobot/utils/chatprompt/toys.go` | `ReferendumStatic` (1,874 B), `InspectStatic` (1,892 B), `TieBreakerStatic` (1,514 B) | ✓ VERIFIED | 441 lines; embeds `CompactLexiconRule` + `GROUNDING` rules across all three |
| `xenobot/utils/chatprompt/memory.go` | `MemoryStatic` (2,522 B) & `MemorySection` hygiene + `HALL-01` | ✓ VERIFIED | 133 lines; omits `"followups"`, embeds `CompactLexiconRule`, adds non-imitation/no-fabrication to `MemorySection` |
| `xenobot/utils/chatprompt/followup.go` | `followupParagraph` & `followupInstruction` lexical/grounding rules | ✓ VERIFIED | 134 lines; embeds `CompactLexiconRule` + `CompactNoFabricationRule` + silent-drop fallback |
| `xenobot/utils/chatprompt/lore.go` | `LoreStatic` (2,540 B, 2 `{` braces) & `loreSectionHeader` | ✓ VERIFIED | 137 lines; embeds `CompactLexiconRule`, preserves `strings.Count(LoreStatic(), "{") == 2`, `UserWithLore(nil, user) == user` |
| `xenobot/modules/chat_prompt_hygiene_test.go` | Cross-package `lexguard` zero-FP & budget verification | ✓ VERIFIED | 110 lines (`//go:build testtools`); `TestPromptHygieneZeroFalsePositives` passes across all 30 rendered samples |
| `xenobot/db/presence/personality.go` | Write rejection (`ErrLexicalViolation`) & read scrubbing (`splitStoredList`/`filterCleanStoredList`) | ✓ VERIFIED | 249 lines; guards `NormalizeTopics`, `NormalizeBotNames`, `TopicList`, `BotNameList` |
| `xenobot/db/presence/speaking.go` | Write rejection (`ErrLexicalViolation`) & `normalizedCard` scrubber | ✓ VERIFIED | 151 lines; guards `NormalizeCharacterCard` & `SetCharacterCard` |
| `xenobot/db/presence/repository.go` | Read-time scrubbing in `normalizeSettings` (`Get`, `GetFresh`, `ReplacePortableTx`) | ✓ VERIFIED | 672 lines; scrubs `ReactTopics`, `BotNames`, `ChimeTopics`, `CharacterCard` on DB/cache reads and backup imports |
| `xenobot/modules/settings_presence_speaking.go` & `settings_presence_personality.go` | Maps `ErrLexicalViolation` to 8-locale `settings_pf_refuse_lexical` | ✓ VERIFIED | Present in all 8 `locales/*.yml` + registered in `settingsLocaleLimits` (`{68, 82}`) |
| `xenobot/modules/chat_memory.go` | `chatFilterLexClean`, write-time (`chatMemoryAcceptNotes`/`chatFollowupStore`) & read-time (`chatMemoryNotesFor`/`MemoryUser`) filtering | ✓ VERIFIED | 558 lines; preserves raw `existing` for `membermem.ReplaceIf` CAS |
| `xenobot/modules/chat_lore.go` | Write-time (`chatLoreAcceptItems`) & read-time (`chatLoreFor`/`LoreUser`) filtering | ✓ VERIFIED | 491 lines; preserves raw `existing` for `grouplore.ReplaceIf` CAS; `TestChatLoreGuards` passes |
| `xenobot/modules/chat_followup_worker.go` | `followupRun.checkHygiene` inside `decide()` | ✓ VERIFIED | 635 lines; runs immediately after `checkForgotten`, deletes dirty rows before Telegram/gate/budget/AI calls with category-only log |
| `xenobot/modules/chat_hygiene_test.go` | End-to-end `-race` and zero-PII tests | ✓ VERIFIED | 393 lines (`//go:build testtools`); tests `TestChatMemoryHygieneWriteAndRead`, `TestChatLoreHygieneWriteAndRead`, `TestFollowupWorkerHygieneDrops`, `TestPresenceHygieneApplyAndRead` |

### Key Link Verification

| From | To | Via | Status | Details |
| --- | --- | --- | --- | --- |
| `xenopersona.go` | `factsheet.go` | `staticText` / `staticTextUK` embed `FactSheetText()` between persona & archive | ✓ WIRED | `xenopersona.go:30,34`; `compiledFactSheet` package-var init resolves before `staticText` |
| `chat_factsheet_test.go` | `factsheet.go` | Compares `FactSheetModuleNames()` / `FactSheetCommands()` vs `DefaultHelpRegistry()` & `helpers.IsBotCommand` | ✓ WIRED | `chat_factsheet_test.go:29-102` |
| `lexguard/corpus_test.go` | `persona.md`, `persona_uk.md`, `archive.md`, `locales/*.yml` | `TestShippedProseZeroFalsePositives` full-file + per-line + recursive YAML scan | ✓ WIRED | `corpus_test.go:97-184`; 0 hits across all 11 files |
| `chat_brief_prompt.go` | `chatprompt/guardrails.go` | `chatBriefInstruction` embeds `CompactNoFabricationRule`, `CompactNeutralReportRule`, `CompactLexiconRule` | ✓ WIRED | `chat_brief_prompt.go:67,71,72` |
| `ambient.go` & `chime.go` | `chat_watch_test.go` & `chat_style_test.go` | Synchronized ambient header & `ReplyStyleLine` / `CardBlock` constraints | ✓ WIRED | `ambient.go:23`, `chime.go:34-36,128`, `chat_watch_test.go:567`, `chat_style_test.go:191-208` |
| `db/presence/{personality,speaking,repository}.go` | `xenobot/utils/lexguard` | `lexguard.Check` in normalizers, `splitStoredList`, and `normalizeSettings` | ✓ WIRED | `personality.go:94,169,202`, `speaking.go:86`, `repository.go:206-211,528-534` |
| `settings_presence_{speaking,personality}.go` | `locales/*.yml` | `errors.Is(err, presence.ErrLexicalViolation)` -> `settings_pf_refuse_lexical` | ✓ WIRED | `settings_presence_speaking.go:413-414`, `settings_presence_personality.go:419-420`, verified across all 8 locales |
| `chat_memory.go` & `chat_lore.go` | `xenobot/utils/lexguard` | `chatFilterLexClean` + `lexguard.Check` on write/read/writer-input paths preserving CAS | ✓ WIRED | `chat_memory.go:206,229-250,403,460`, `chat_lore.go:58,282,406` |
| `chat_followup_worker.go` | `xenobot/utils/lexguard` | `followupRun.checkHygiene` inside `decide()` | ✓ WIRED | `chat_followup_worker.go:319,381-386` |

### Data-Flow Trace (Level 4)

| Artifact | Data Variable | Source | Produces Real Data | Status |
| --- | --- | --- | --- | --- |
| `settings_presence_speaking.go` | `stored.CharacterCard`, `stored.ChimeTopicList()` | `presence.GetFresh` / `Get` -> `normalizeSettings` -> `normalizedCard` / `filterCleanStoredList` -> `lexguard.Check` | Yes (PostgreSQL / Redis msgpack scrubbed on read) | ✓ FLOWING |
| `settings_presence_personality.go` | `stored.TopicList()`, `stored.BotNameList()` | `presence.GetFresh` / `Get` -> `normalizeSettings` -> `splitStoredList` -> `lexguard.Check` | Yes (PostgreSQL / Redis msgpack scrubbed on read) | ✓ FLOWING |
| `chat_run.go` / `chat_prompt.go` | `job.memoryNotes`, `job.lore`, `voice.Card` | `chatMemoryNotesFor` (`membermem.Get` + `chatFilterLexClean`), `chatLoreFor` (`grouplore.Get` + `chatFilterLexClean`), `chatVoiceOf` (`presence.Settings` scrubbed) | Yes (PostgreSQL scrubbed on read; CAS preserved in writers) | ✓ FLOWING |
| `chat_followup_worker.go` | `r.row.What` | `followup.ClaimDue` -> `checkHygiene` (`lexguard.Check(r.row.What)`) -> `FollowupUser` or `followupComplete` | Yes (dirty legacy DB rows dropped prior to Telegram/AI calls) | ✓ FLOWING |

### Behavioral Spot-Checks

| Check | Command | Result | Status |
| --- | --- | --- | --- |
| Leaf, stability, size, guardrail, and zero-FP suites (`-race`) | `go test -tags testtools -v -race -count=1 ./xenobot/utils/xenopersona/... ./xenobot/utils/chatprompt/... ./xenobot/utils/lexguard/...` | `ok xenopersona (1.335s)`, `ok chatprompt (1.304s)`, `ok lexguard (16.098s)` — EN 11,468 tokens, UK 11,526 tokens, 0 `lexguard` false positives | ✓ PASS |
| DB presence, backup, memory, lore, followup, captcha (`TZ=UTC`), and i18n (`-race`) | `TZ=UTC go test -tags testtools -race -count=1 ./xenobot/db/grouplore/... ./xenobot/db/membermem/... ./xenobot/db/followup/... ./xenobot/db/presence/... ./xenobot/db/backup/... ./xenobot/db/captcha/... ./xenobot/i18n/...` | All 7 packages PASS (`grouplore` 1.386s, `membermem` 1.381s, `followup` 1.415s, `presence` 1.587s, `backup` 1.889s, `captcha` 1.368s, `i18n` 46.217s) | ✓ PASS |
| Focused Phase 41 hygiene, factsheet, brief, and guard tests (`-race`, `TZ=UTC`, sandbox bypass for miniredis) | `TZ=UTC go test -tags testtools -v -race -count=1 -run '^(TestXenopersonaFactSheetMatchesRegistry\|TestPromptHygieneZeroFalsePositives\|TestChatBriefPrompt\|TestChatMemoryGuards\|TestChatLoreGuards\|TestChatMemoryHygieneWriteAndRead\|TestChatLoreHygieneWriteAndRead\|TestFollowupWorkerHygieneDrops\|TestPresenceHygieneApplyAndRead)$' ./xenobot/modules` | `PASS` (`3.567s`) | ✓ PASS |
| All 228 AI / Presence / ShowsUp / Toys / LegacyPhase30Baseline module tests (`-race`, `TZ=UTC`, sandbox bypass for miniredis; excluding pre-existing macOS APFS `TestChatClockReadsTheGroup`) | `TZ=UTC go test -tags testtools -race -count=1 -run '^Test(Xenopersona\|PromptHygiene\|Chat[^C]\|ChatC[^l]\|Chime\|Followup\|ForgetMe\|ShowsUp\|Referendum\|Inspect\|TieBreaker\|Presence\|ApplyPresence\|SettingsPresence\|SettingsSpeaking\|LegacyPhase30Baseline)' ./xenobot/modules` + `TZ=UTC go test -tags testtools -v -race -count=1 -run '^TestChat(Conversation\|Converse\|ClockFollowsDST)' ./xenobot/modules` | `PASS` (`21.951s` + `2.952s`) | ✓ PASS |
| Legacy request regression suites (`TestLegacy.*Requests.*`) & Phase 41 module suite (`-race`, `TZ=UTC`, sandbox bypass) | `TZ=UTC go test -tags testtools -v -race -count=1 -run '^(TestXenopersonaFactSheetMatchesRegistry\|TestPromptHygieneZeroFalsePositives\|TestChatBriefPrompt\|TestChatMemory.*\|TestChatLore.*\|TestFollowupWorker.*\|TestForgetMe.*\|TestChatHygiene.*\|TestChatMemoryHygieneWriteAndRead\|TestChatLoreHygieneWriteAndRead\|TestFollowupWorkerHygieneDrops\|TestPresenceHygieneApplyAndRead\|TestChatAmbientContext\|TestChatBuildRequestVoice\|TestChime.*\|TestShowsUpTranslate\|TestShowsUpRequestIsMinimal\|TestApplyPresenceSpeaking\|TestSettingsSpeakingTyped\|TestSettingsPresencePersonalityTyped\|TestLegacyPhase30Baseline\|TestLegacy.*Requests.*)$' ./xenobot/modules` | `PASS` (`12.350s`) | ✓ PASS |
| 8-locale translation parity | `make check-translations` | `PASS` (1,076 keys present in all 8 locales) | ✓ PASS |
| CI test shard completeness | `make test-shard-check` | Exited `0` (0 diff across all 2,549 `./xenobot/modules` tests) | ✓ PASS |
| Static analysis & cross-compile | `go vet -tags testtools ./... && CGO_ENABLED=0 go build ./...` | Both exited `0` cleanly | ✓ PASS |
| Debt marker & skipped-test scan | `grep -rn -E "TBD\|FIXME\|XXX\|TODO\|HACK\|PLACEHOLDER\|coming soon\|not yet implemented"` & `grep -rn -E "t\.Skip"` across Phase 41 files | `NO_DEBT_MARKERS`, `NO_SKIPPED_TESTS` | ✓ PASS |
| Formatting check on Phase 41 edits | `gofmt -l` across modified/created Go files | Clean for all Phase 41-edited lines (`chatprompt_test.go:65` pre-existing `\u200f` alignment from commit `193203b5c` noted below) | ✓ PASS |

### Requirements Coverage

| Requirement | Source Plan | Description | Status | Evidence |
| --- | --- | --- | --- | --- |
| `HYG-01` | `41-01`, `41-02` | `xenopersona` (EN/UK) and all 12 AI lanes embed compact 12-category prohibition, anti-bypass, non-preachy neutrality, and Section 12 priority within token/byte budgets and byte-identical `Static` per language | ✓ SATISFIED | `persona.md`, `persona_uk.md`, `archive.md`, `chatprompt/guardrails.go`, `showsup.go`, `chat_brief_prompt.go`, `chime.go`, `reaction.go`, `toys.go`, `memory.go`, `followup.go`, `lore.go`; verified by `TestStaticSystemTextSize`, `TestPromptHygieneZeroFalsePositives`, `TestChatBriefPrompt` |
| `HYG-02` | `41-02` | `TranslateStatic` and `chatBriefInstruction` translate/summarize toxic source text neutrally/euphemistically without verbatim slurs or profanity | ✓ SATISFIED | `showsup.go:33-43`, `chat_brief_prompt.go:64-73`; verified by `TestTranslatePrompts`, `TestShowsUpTranslate`, `TestChatBriefPrompt` |
| `HYG-03` | `41-02`, `41-03` | Deterministic `lexguard` write/read hygiene across `chatMemoryAcceptNotes`, `chatFollowupStore`, `chatLoreAcceptItems`, `db/presence` (`CharacterCard`, `ChimeTopics`, `ReactTopics`, `BotNames`), and non-imitating `ambient`/`CardBlock`/`Memory`/`Lore` framing | ✓ SATISFIED | `db/presence/{personality,speaking,repository}.go`, `settings_presence_{speaking,personality}.go`, `locales/*.yml`, `chat_memory.go`, `chat_lore.go`, `chat_followup_worker.go`, `ambient.go`, `chime.go`, `memory.go`, `lore.go`; verified by `TestChatMemoryHygieneWriteAndRead`, `TestChatLoreHygieneWriteAndRead`, `TestFollowupWorkerHygieneDrops`, `TestPresenceHygieneApplyAndRead` |
| `HALL-01` | `41-01`, `41-02` | Grounding across conversation, chime-in, brief, memory, lore, and follow-up prompts forbidding fabricating member quotes, events, memories, or group lore | ✓ SATISFIED | `persona.md`, `persona_uk.md`, `guardrails.go`, `ambient.go`, `chime.go`, `chat_brief_prompt.go`, `memory.go`, `followup.go`, `lore.go`, `toys.go` |
| `HALL-02` | `41-01` | Code-owned Xenobot-72 capability/command/settings fact sheet in static system context preventing phantom commands, backed by automated `DefaultHelpRegistry()` drift test | ✓ SATISFIED | `xenopersona/factsheet.go`, `xenopersona/xenopersona.go`, `modules/chat_factsheet_test.go` (`TestXenopersonaFactSheetMatchesRegistry` PASS) |
| `HALL-03` | `41-01` | `# Two kinds of question` in `persona.md` and `# Два види запитань` in `persona_uk.md` enforce honest uncertainty on unknown real-world facts | ✓ SATISFIED | `persona.md:36`, `persona_uk.md:36`, `TestStaticSystemTextGuardrails` PASS |

### Anti-Patterns Found

| File | Line | Pattern | Severity | Impact |
| --- | --- | --- | --- | --- |
| `xenobot/utils/chatprompt/reaction.go` | 57 | Stray trailing literal backtick ``+ "`"`` appended after `CompactLexiconRule` | ⚠️ Warning | Minor cosmetic prompt typo (`ReactionStatic` ends with `` ` ``); non-blocking — `< 3,000` B ceiling (2,306 B), byte-stability, and 0 `lexguard` hits remain intact. Same pattern in `xenobot/utils/chatprompt/toys.go:65,192,322` (`ReferendumStatic`, `InspectStatic`, `TieBreakerStatic`). |
| `xenobot/utils/chatprompt/chatprompt_test.go` | 65 | Pre-existing whitespace alignment on `"  \u200f ":                  DefaultName,` (from commit `193203b5c`, 2026-11-19) | ℹ️ Info | Flagged by `gofmt -l xenobot/utils/chatprompt/`; not introduced by Phase 41 (`git diff` confirms all Phase 41 edits are `gofmt`-clean). |

*Environment observations outside Phase 41 scope:* `TestChatClockReadsTheGroup` and `TestApplyTimezone` fail on macOS case-insensitive APFS (`time.LoadLocation("europe/warsaw")` succeeds before `timezoneTitleSegments`, pre-existing commit `85d697cd`); `xenobot/db/captcha` requires `TZ=UTC` for SQLite `chk_captcha_expires_at`; `~/go/bin/golangci-lint` fails `typecheck` against Go `1.27.0` (`export data version 4 > 2`).

### Human Verification Required

None — all Phase 41 deliverables (prompt text, token/byte budgets, `DefaultHelpRegistry()` drift test, leaf import invariants, 8-locale refusal keys, and deterministic write/read storage hygiene) are verified programmatically under `-tags testtools -race`. Live LLM output compliance and post-generation enforcement are covered by Phase 42 (`GUARD-01..03`).

### Gaps Summary

**No blocking gaps found.** All 4/4 ROADMAP Success Criteria, all 5 `41-CONTEXT.md` decisions (`D-01`..`D-05`), and all 6 scoped requirements (`HYG-01..03`, `HALL-01..03`) are verified in the live codebase and pass `-tags testtools -race`, `make check-translations`, `make test-shard-check`, `go vet -tags testtools ./...`, and `CGO_ENABLED=0 go build ./...`.

---

_Verified: 2026-12-04T14:25:00Z_
_Verifier: the agent (gsd-verifier)_
