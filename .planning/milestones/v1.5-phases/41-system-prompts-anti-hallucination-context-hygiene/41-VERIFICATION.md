---
phase: 41-system-prompts-anti-hallucination-context-hygiene
verified: 2026-12-04T14:38:39Z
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
  - "xenobot/utils/lexguard/guard_test.go"
  - "xenobot/utils/lexguard/normalize.go"
  - "xenobot/utils/xenopersona/archive.md"
  - "xenobot/utils/xenopersona/factsheet.go"
  - "xenobot/utils/xenopersona/persona.md"
  - "xenobot/utils/xenopersona/persona_uk.md"
  - "xenobot/utils/xenopersona/xenopersona.go"
  - "xenobot/utils/xenopersona/xenopersona_test.go"
covered_digest: "v4:sha256:7ed9170ff2c1aa73a13fdc2591741def8b8ccc7df04cf8c86672c5cb55538b29"
behavior_unverified: 0
overrides_applied: 0
re_verification:
  previous_status: passed
  previous_score: 4/4
  gaps_closed:
    - "CR-01: Added unicode.Co stripping to lexguard.isDroppedInvisible and membermem.Clean pre-clean + rejection in chatMemoryAcceptNotes/chatLoreAcceptItems"
    - "WR-01: Removed stray trailing backtick literal from ReactionStatic, ReferendumStatic, InspectStatic, and TieBreakerStatic"
    - "WR-02: Applied cleanListEntry before lexguard.Check in db/presence splitStoredList"
    - "WR-03: Formatted xenobot/utils/chatprompt/chatprompt_test.go with gofmt"
    - "WR-04: Removed unused FactSheetEntry.Summary field across all 32 entries in xenobot/utils/xenopersona/factsheet.go"
    - "WR-05: Removed redundant normalizedCard call in db/presence ReplacePortableTx"
  gaps_remaining: []
  regressions: []
human_verification: []
---

# Phase 41: System Prompts, Anti-Hallucination & Context Hygiene Verification Report

**Phase Goal:** All 12 AI lanes carry consistent lexical prohibition, anti-hallucination, and non-imitating rules inside prompt budgets, and persistent memory, lore, follow-ups, and presence settings cannot store or replay violating vocabulary.
**Verified:** 2026-12-04T14:38:39Z (HEAD `92adb53bafb4aba777dfd3493ae0b668511ef717`)
**Status:** passed
**Re-verification:** Yes — re-verified after code-review fixes `807ec4e2..48002a79` (`41-REVIEW-FIX.md` closing `CR-01` and `WR-01..05`)

## Goal Achievement

### Observable Truths (ROADMAP Success Criteria)

| # | Truth | Status | Evidence |
| --- | --- | --- | --- |
| 1 | `xenopersona` (EN/UK) and all compact `chatprompt` lanes enforce the 12-category lexical prohibition, anti-bypass rules, non-preachy neutrality, and Section 12 behavior-over-adaptation priority above tone, character card, style, memory, lore, and ambient context, keeping `Static` byte-identical per language within existing token/byte ceilings (`<= 12,000` tokens in `xenopersona`, `< 3,000` B in `ReactionStatic`). | ✓ VERIFIED | `persona.md:52-56` & `persona_uk.md:52-56` embed categories (1)–(12), anti-bypass, non-preachy neutrality, Section 12 medical exception, and absolute priority; `archive.md` trimmed to 33,174 runes preserving all 12 canon rules (`TestStaticSystemTextKeepsTheCanonRules`). `StaticSystemText()` = 45,873 runes (~11,468 tokens) and `StaticSystemTextFor("uk")` = 46,105 runes (~11,526 tokens), byte-identical across calls. `chatprompt/guardrails.go:10` (`CompactLexiconRule`, 649 B) is wired into `TranslateStatic` (1,811 B), `ReactionStatic` (2,305 B < 3,000 B, trailing backtick removed in `a87aaacf`), `ReferendumStatic` (1,873 B < 3,000 B), `InspectStatic` (1,891 B < 3,000 B), `TieBreakerStatic` (1,513 B), `MemoryStatic` (2,522 B, omitting `"followups"`), `MemoryStaticWithFollowups` (3,562 B), `LoreStatic` (2,540 B, `strings.Count(..., "{") == 2`), `ChimeDynamic`, `FollowupDynamic`, and `chatBriefInstruction` (`chatBriefShort` 1,495 B, `chatBriefLong` 1,556 B, `chatBriefJudge` 2,185 B); `RitualUser` enforces non-vulgar/non-preachy rules under `StaticFor(code)` (`showsup_ritual.go:500`). |
| 2 | `TranslateStatic` (`🤓` translate) and `chatBriefInstruction` (`/unroll*`, `/judge`) translate and summarize toxic source messages neutrally or euphemistically without reproducing verbatim slurs or profanity. | ✓ VERIFIED | `showsup.go:33-43` removed the old uncensored directive and embeds `CompactNeutralReportRule` (230 B) + `CompactLexiconRule`; `chat_brief_prompt.go:64-73` embeds `CompactNoFabricationRule` (159 B), `CompactNeutralReportRule`, and `CompactLexiconRule` for `/unrollshort`, `/unrolllong`, `/judge`, and silent PM briefs (`chat_brief.go:529-531`). `TestTranslatePrompts`, `TestShowsUpTranslate`, `TestChatBriefPrompt` (including `< 16,000` combined tokens at 30k cap), and `TestPromptHygieneZeroFalsePositives` PASS under `-tags testtools -race`. |
| 3 | Deterministic `lexguard` write-time and read-time hygiene drops violating entries from `chatMemoryAcceptNotes`, `chatFollowupStore`, `chatLoreAcceptItems`, and `db/presence` fields (`CharacterCard`, `ChimeTopics`, `ReactTopics`, `BotNames`), while `ambient` room context and `CardBlock` carry explicit understand-without-imitating framing. | ✓ VERIFIED | **CR-01 + WR-02 + WR-05 verified on `HEAD`:** `lexguard/normalize.go:140-147` (`isDroppedInvisible`) now drops `unicode.Co` (with `0 B/op`, `0 allocs/op` across all 3 benchmarks); `chat_memory.go:394-410` (`chatMemoryAcceptNotes`, also invoked by `chatFollowupStore` at line 206) and `chat_lore.go:271-290` (`chatLoreAcceptItems`) pre-clean via `membermem.Clean` and drop entries with `cleaned != note/item` before `chatSanitizeText`, `chatLoreNamesMember`, `chatLoreInstructionPattern`, and `lexguard.Check`, defeating `unicode.Co` canonicalization-order splits while preserving raw `existing` for `membermem.ReplaceIf` / `grouplore.ReplaceIf` CAS. `db/presence/personality.go:87-104` (`splitStoredList`) applies `cleanListEntry(p)` before `lexguard.Check(p)` on read (`TopicList`, `BotNameList`, `ChimeTopicList`, `filterCleanStoredList`); `speaking.go:71-90` (`NormalizeCharacterCard`) and `repository.go:197-213,534` (`normalizeSettings`, `Get`, `GetFresh`, `ReplacePortableTx` without redundant `normalizedCard`) enforce write rejection (`ErrLexicalViolation`) and read scrubbing. `settings_presence_speaking.go:413-415` & `settings_presence_personality.go:419-421` map `ErrLexicalViolation` to 8-locale `settings_pf_refuse_lexical`. `chat_followup_worker.go:319,381-386` runs `checkHygiene` before `checkTiming`/`checkMember`/`takeGate`/`checkBreakerAndBudgets`, deleting dirty rows with zero Telegram/gate/AI calls and zero-PII logs. `ambient.go:23,70,74`, `chime.go:34-36,105,128`, `memory.go:115`, and `lore.go:34` carry explicit non-imitating framing. Verified by `TestChatMemoryHygieneWriteAndRead`, `TestChatLoreHygieneWriteAndRead`, `TestFollowupWorkerHygieneDrops`, `TestPresenceHygieneApplyAndRead`, `TestSplitStoredList`, `TestUnicodeCanonicalizationAndClusterSafeMn` (`-race` PASS). |
| 4 | Prompts across conversation, chime-in, brief, memory, lore, and follow-up lanes forbid fabricating member quotes, events, memories, or group lore absent from supplied context; an embedded code-owned Xenobot-72 capability/command/settings fact sheet prevents inventing non-existent commands (verified by an automated drift test against `DefaultHelpRegistry()`); and `# Two kinds of question` in `persona.md` and `persona_uk.md` enforces honest uncertainty ("don't know / not sure") on unknown real-world facts. | ✓ VERIFIED | `HALL-01`: `persona.md:48,60`, `persona_uk.md:48,60`, `ambient.go:70,74`, `chime.go:157,201`, `chat_brief_prompt.go:67`, `memory.go:25,115`, `followup.go:26,29`, `lore.go:23,34`, `toys.go:64,191,321` forbid fabricating quotes/events/memories/lore absent from supplied context. `HALL-02`: `xenopersona/factsheet.go:10-230` (unused `Summary` removed in `aa9779c6`) builds a stdlib-only 32-module / 53-command / `/settings`-distinguishing fact sheet (`1,484` runes) inserted between persona and archive in `xenopersona.go:30,34`; `TestXenopersonaFactSheetMatchesRegistry` (`chat_factsheet_test.go:23-103`) proves exact 32-module parity with `DefaultHelpRegistry()`, `helpers.IsBotCommand` parity for all slash tokens in EN/UK static text, `AltHelpOptions["Chat"]` command parity, non-command topic exclusion, and zero `lexguard` hits. `HALL-03`: `persona.md:36` & `persona_uk.md:36` enforce explicit honest uncertainty (`"not sure"` / `"не впевнена"`) on unknown real-world facts while preserving the real-world vs series boundary. |

**Score:** 4/4 truths verified (0 present, behavior-unverified)

### Context Decisions Verification (`41-CONTEXT.md` `D-01`..`D-05`)

| Decision | Summary | Status | Evidence |
| --- | --- | --- | --- |
| `D-01` | Compact 12-category lexical policy, anti-bypass, non-preachy neutrality, Section 12 priority, `<= 12,000` tokens (`xenopersona`), `< 3,000` B (`ReactionStatic`), byte-identical `Static`/`StaticFor` per language | ✓ VERIFIED | `persona.md:52-56`, `persona_uk.md:52-56`, `chatprompt/guardrails.go:10`, `TestStaticSystemTextSize` (11,468 EN / 11,526 UK), `TestPromptHygieneZeroFalsePositives` (`ReactionStatic` 2,305 B) |
| `D-02` | Neutral/euphemistic toxic source handling in `TranslateStatic` and `chatBriefInstruction`, removing uncensored directive | ✓ VERIFIED | `showsup.go:33-43`, `chat_brief_prompt.go:64-73`; `TestTranslatePrompts`, `TestShowsUpTranslate`, `TestChatBriefPrompt` pass |
| `D-03` | Deterministic write-time & read-time `lexguard` filtering in `chatMemoryAcceptNotes`, `chatFollowupStore`, `chatLoreAcceptItems`, `db/presence` (`CharacterCard`, `ChimeTopics`, `ReactTopics`, `BotNames`), plus non-imitating framing on `ambient` and `CardBlock` | ✓ VERIFIED | `lexguard/normalize.go:143`, `db/presence/{personality,speaking,repository}.go`, `chat_memory.go`, `chat_lore.go`, `chat_followup_worker.go`, `ambient.go`, `chime.go`; `TestChatMemoryHygieneWriteAndRead`, `TestChatLoreHygieneWriteAndRead`, `TestFollowupWorkerHygieneDrops`, `TestPresenceHygieneApplyAndRead`, `TestSplitStoredList` pass |
| `D-04` | Three-scope anti-hallucination (`HALL-01` grounding, `HALL-02` code-owned fact sheet + `DefaultHelpRegistry()` drift test, `HALL-03` `# Two kinds of question` honest uncertainty) | ✓ VERIFIED | `factsheet.go`, `chat_factsheet_test.go`, `persona.md`, `persona_uk.md`, `chatprompt/*.go`, `chat_brief_prompt.go` |
| `D-05` | Leaf invariants (`xenopersona`, `chatprompt`, `lexguard`), `TestShippedProseZeroFalsePositives` = 0 hits, legacy golden tests, `CGO_ENABLED=0 go build ./...`, `gofmt`, `go vet`, `-race`, `check-translations`, `test-shard-check` | ✓ VERIFIED | All verified directly on `HEAD` (see Behavioral Spot-Checks below); `gofmt -l` on all Phase 41 Go files is now 0 files |

### Decision Coverage

All trackable CONTEXT.md decisions are honored by shipped artifacts (`check.decision-coverage-verify`: `skipped: false, blocking: false, total: 5, honored: 5, not_honored: []`).

### Advisory (New Scope, Unevidenced)

None — all findings from `41-REVIEW.md` (`CR-01`, `WR-01`..`WR-05`) have been closed and verified. The three advisory Info notes in `41-REVIEW.md` (`IN-01` representative vs complete wording, `IN-02` non-parallel `logrus` test hook without mutex, `IN-03` local `golangci-lint` v2.11.4 Go 1.27 typecheck limitation) were checked and carry no deterministic failure evidence (`go test -race` passes across all packages).

### Required Artifacts

| Artifact | Expected | Status | Details |
| --- | --- | --- | --- |
| `xenobot/utils/lexguard/normalize.go` & `guard_test.go` | Drops `unicode.Co` in `isDroppedInvisible` (`CR-01`) with regression tests & 0 allocs | ✓ VERIFIED | `normalize.go:143` drops `unicode.Co`; `guard_test.go:210,218-223` tests `0xE000`, `"ху\uE000йня"`, `"pi\uE000zda"`; all 3 benchmarks stay `0 B/op`, `0 allocs/op` |
| `xenobot/utils/xenopersona/archive.md` | Trimmed series canon archive preserving all 12 canon substrings | ✓ VERIFIED | 33,174 runes; all 12 `TestStaticSystemTextKeepsTheCanonRules` substrings & zero URLs verified |
| `xenobot/utils/xenopersona/factsheet.go` | Stdlib-only code-owned module/command/settings fact sheet (`WR-04` clean) | ✓ VERIFIED | 230 lines; unused `Summary` field removed (`aa9779c6`); exports `FactSheetEntry`, `FactSheetModuleNames`, `FactSheetCommands`, `FactSheetText` (1,484 runes, 32 modules, 53 commands); `TestXenopersonaPackageIsLeaf` passes |
| `xenobot/utils/xenopersona/xenopersona.go` | Byte-identical EN/UK static assembly embedding `FactSheetText()` | ✓ VERIFIED | 64 lines; `staticText` & `staticTextUK` place `FactSheetText()` between persona and `stripLeadingComment(archiveMD)` |
| `xenobot/utils/xenopersona/persona.md` | EN persona with 12-category policy, Section 12 priority, `HALL-01`, `HALL-03` | ✓ VERIFIED | 73 lines; contains `# Two kinds of question` (`not sure`), `HALL-01` grounding, and `## Language and conduct boundaries` |
| `xenobot/utils/xenopersona/persona_uk.md` | UK persona mirror with `HALL-01`, `HALL-03`, 12-category policy | ✓ VERIFIED | 73 lines; contains `# Два види запитань` (`не впевнена`), `HALL-01` grounding, `## Межі мови та поведінки`, 0 `lexguard` hits |
| `xenobot/utils/xenopersona/xenopersona_test.go` | Leaf, stability, size ceiling, and guardrail assertions | ✓ VERIFIED | 243 lines; adds `TestStaticSystemTextEmbedsFactSheet` & `TestStaticSystemTextGuardrails`; all 11 tests pass under `-race` |
| `xenobot/modules/chat_factsheet_test.go` | Automated `DefaultHelpRegistry()`, `helpers.IsBotCommand`, and `lexguard` drift test | ✓ VERIFIED | 103 lines (`//go:build testtools`); passes under `-race` and `make test-shard-check` |
| `xenobot/utils/chatprompt/guardrails.go` | Stdlib-only shared compact guardrail constants | ✓ VERIFIED | 21 lines; exports `CompactLexiconRule` (649 B), `CompactNeutralReportRule` (230 B), `CompactNoFabricationRule` (159 B), `CompactNonImitationLine` (134 B); zero braces; `TestChatpromptPackageIsLeaf` passes |
| `xenobot/utils/chatprompt/showsup.go` | Aligned `TranslateStatic` (`HYG-02`) and `RitualUser` | ✓ VERIFIED | 118 lines; uncensored directive removed; embeds `CompactNeutralReportRule` & `CompactLexiconRule` (1,811 B) |
| `xenobot/modules/chat_brief_prompt.go` | Aligned `chatBriefInstruction` (`/unroll*`, `/judge`) | ✓ VERIFIED | 451 lines; embeds `CompactNoFabricationRule`, `CompactNeutralReportRule`, `CompactLexiconRule`; `short`=1,495 B, `long`=1,556 B, `judge`=2,185 B |
| `xenobot/utils/chatprompt/ambient.go` | Non-imitation header + `CompactNonImitationLine` in `UserWithMedia` | ✓ VERIFIED | 195 lines; preserves `UserWithAmbient(nil, ...)` == `UserWithFiles(...)` byte identity |
| `xenobot/utils/chatprompt/chime.go` | Non-imitation `CardBlock`, lexical-priority `StyleLine`/`ReplyStyleLine`, grounded `ChimeDynamic`/`ChimeUser` | ✓ VERIFIED | 279 lines; preserves `ReplyStyleLine` forbidden-token guard and `ChimeUser` suffix |
| `xenobot/utils/chatprompt/reaction.go` | `ReactionStatic` (< 3,000 B) aligned with `CompactLexiconRule` (`WR-01` clean) | ✓ VERIFIED | 292 lines (2,305 B); removes `🖕`/`🤬` and stray trailing backtick (`a87aaacf`), protects `reactionTopicLine` |
| `xenobot/utils/chatprompt/toys.go` | `ReferendumStatic` (1,873 B), `InspectStatic` (1,891 B), `TieBreakerStatic` (1,513 B) (`WR-01` clean) | ✓ VERIFIED | 441 lines; embeds `CompactLexiconRule` + `GROUNDING` rules with stray trailing backticks removed (`a87aaacf`) |
| `xenobot/utils/chatprompt/memory.go` | `MemoryStatic` (2,522 B) & `MemorySection` hygiene + `HALL-01` | ✓ VERIFIED | 133 lines; omits `"followups"`, embeds `CompactLexiconRule`, adds non-imitation/no-fabrication to `MemorySection` |
| `xenobot/utils/chatprompt/followup.go` | `followupParagraph` & `followupInstruction` lexical/grounding rules | ✓ VERIFIED | 134 lines; embeds `CompactLexiconRule` + `CompactNoFabricationRule` + silent-drop fallback |
| `xenobot/utils/chatprompt/lore.go` | `LoreStatic` (2,540 B, 2 `{` braces) & `loreSectionHeader` | ✓ VERIFIED | 137 lines; embeds `CompactLexiconRule`, preserves `strings.Count(LoreStatic(), "{") == 2`, `UserWithLore(nil, user) == user` |
| `xenobot/utils/chatprompt/chatprompt_test.go` | Name & turn sanitization tests (`WR-03` clean) | ✓ VERIFIED | Formatted with `gofmt` (`4e99c593`); all tests pass under `-race` |
| `xenobot/modules/chat_prompt_hygiene_test.go` | Cross-package `lexguard` zero-FP & budget verification | ✓ VERIFIED | 110 lines (`//go:build testtools`); `TestPromptHygieneZeroFalsePositives` passes across all 30 rendered samples |
| `xenobot/db/presence/personality.go` & `personality_test.go` | Write rejection (`ErrLexicalViolation`) & read scrubbing (`splitStoredList` with `cleanListEntry`, `WR-02` clean) | ✓ VERIFIED | 250 / 240 lines; `splitStoredList` cleans via `cleanListEntry(p)` before `lexguard.Check(p)` (`838d687b`); `TestSplitStoredList` verifies `\uE000`/`\u200b`/`\x00` scrubbing |
| `xenobot/db/presence/speaking.go` | Write rejection (`ErrLexicalViolation`) & `normalizedCard` scrubber | ✓ VERIFIED | 151 lines; guards `NormalizeCharacterCard` & `SetCharacterCard` |
| `xenobot/db/presence/repository.go` | Read-time scrubbing in `normalizeSettings` (`Get`, `GetFresh`, `ReplacePortableTx`, `WR-05` clean) | ✓ VERIFIED | 672 lines; `normalizeSettings` scrubs `ReactTopics`, `BotNames`, `ChimeTopics`, `CharacterCard`; `ReplacePortableTx:534` uses `norm.CharacterCard` directly (`48002a79`) |
| `xenobot/modules/settings_presence_speaking.go` & `settings_presence_personality.go` | Maps `ErrLexicalViolation` to 8-locale `settings_pf_refuse_lexical` | ✓ VERIFIED | Present in all 8 `locales/*.yml` + registered in `settingsLocaleLimits` (`{68, 82}`) |
| `xenobot/modules/chat_memory.go` | `membermem.Clean` pre-clean (`CR-01`), `chatFilterLexClean`, write-time & read-time filtering preserving `ReplaceIf` CAS | ✓ VERIFIED | 559 lines; `chatMemoryAcceptNotes:397-398` pre-cleans & rejects `cleaned != note`; read & `MemoryUser` use `chatFilterLexClean` while keeping raw `existing` for `membermem.ReplaceIf` |
| `xenobot/modules/chat_lore.go` | `membermem.Clean` pre-clean (`CR-01`), write-time & read-time filtering preserving `ReplaceIf` CAS | ✓ VERIFIED | 493 lines; `chatLoreAcceptItems:274-275` pre-cleans & rejects `cleaned != item`; read & `LoreUser` use `chatFilterLexClean` while keeping raw `existing` for `grouplore.ReplaceIf`; `TestChatLoreGuards` passes |
| `xenobot/modules/chat_followup_worker.go` | Deterministic `followupRun.checkHygiene` inside `decide()` | ✓ VERIFIED | 635 lines; runs after `checkForgotten`, deletes dirty rows before Telegram/gate/budget/AI calls with category-only log |
| `xenobot/modules/chat_hygiene_test.go` | End-to-end `-race` and zero-PII tests including `\uE000` PUA bypass cases | ✓ VERIFIED | 397 lines (`//go:build testtools`); tests `TestChatMemoryHygieneWriteAndRead` (`ху\uE000йня`, `pi\uE000zda`), `TestChatLoreHygieneWriteAndRead` (`ху\uE000йня`, `pi\uE000zda`), `TestFollowupWorkerHygieneDrops`, `TestPresenceHygieneApplyAndRead` |

### Key Link Verification

| From | To | Via | Status | Details |
| --- | --- | --- | --- | --- |
| `xenopersona.go` | `factsheet.go` | `staticText` / `staticTextUK` embed `FactSheetText()` between persona & archive | ✓ WIRED | `xenopersona.go:30,34`; `compiledFactSheet` package-var init resolves before `staticText` |
| `chat_factsheet_test.go` | `factsheet.go` | Compares `FactSheetModuleNames()` / `FactSheetCommands()` vs `DefaultHelpRegistry()` & `helpers.IsBotCommand` | ✓ WIRED | `chat_factsheet_test.go:29-102` |
| `lexguard/corpus_test.go` | `persona.md`, `persona_uk.md`, `archive.md`, `locales/*.yml` | `TestShippedProseZeroFalsePositives` full-file + per-line + recursive YAML scan | ✓ WIRED | `corpus_test.go:97-184`; 0 hits across all 11 files |
| `chat_brief_prompt.go` | `chatprompt/guardrails.go` | `chatBriefInstruction` embeds `CompactNoFabricationRule`, `CompactNeutralReportRule`, `CompactLexiconRule` | ✓ WIRED | `chat_brief_prompt.go:67,71,72` |
| `ambient.go` & `chime.go` | `chat_watch_test.go` & `chat_style_test.go` | Synchronized ambient header & `ReplyStyleLine` / `CardBlock` constraints | ✓ WIRED | `ambient.go:23`, `chime.go:34-36,128`, `chat_watch_test.go:567`, `chat_style_test.go:191-208` |
| `db/presence/{personality,speaking,repository}.go` | `xenobot/utils/lexguard` | `lexguard.Check` in normalizers, `splitStoredList` (via `cleanListEntry`), and `normalizeSettings` | ✓ WIRED | `personality.go:94-95,170,203`, `speaking.go:86`, `repository.go:206-211,528-534` |
| `settings_presence_{speaking,personality}.go` | `locales/*.yml` | `errors.Is(err, presence.ErrLexicalViolation)` -> `settings_pf_refuse_lexical` | ✓ WIRED | `settings_presence_speaking.go:413-414`, `settings_presence_personality.go:419-420`, verified across all 8 locales |
| `chat_memory.go` & `chat_lore.go` | `xenobot/utils/lexguard` & `membermem.Clean` | Pre-clean (`membermem.Clean`) + `chatFilterLexClean` + `lexguard.Check` on write/read/writer-input paths preserving CAS | ✓ WIRED | `chat_memory.go:206,229-250,397-406,461`, `chat_lore.go:59,274-286,408` |
| `chat_followup_worker.go` | `xenobot/utils/lexguard` | `followupRun.checkHygiene` inside `decide()` (`isDroppedInvisible` strips `unicode.Co`) | ✓ WIRED | `chat_followup_worker.go:319,381-386`, `lexguard/normalize.go:143` |

### Data-Flow Trace (Level 4)

| Artifact | Data Variable | Source | Produces Real Data | Status |
| --- | --- | --- | --- | --- |
| `settings_presence_speaking.go` | `stored.CharacterCard`, `stored.ChimeTopicList()` | `presence.GetFresh` / `Get` -> `normalizeSettings` -> `normalizedCard` / `filterCleanStoredList` (`splitStoredList` -> `cleanListEntry` -> `lexguard.Check`) | Yes (PostgreSQL / Redis msgpack scrubbed on read) | ✓ FLOWING |
| `settings_presence_personality.go` | `stored.TopicList()`, `stored.BotNameList()` | `presence.GetFresh` / `Get` -> `normalizeSettings` -> `splitStoredList` -> `cleanListEntry` -> `lexguard.Check` | Yes (PostgreSQL / Redis msgpack scrubbed on read) | ✓ FLOWING |
| `chat_run.go` / `chat_prompt.go` | `job.memoryNotes`, `job.lore`, `voice.Card` | `chatMemoryNotesFor` (`membermem.Get` + `chatFilterLexClean`), `chatLoreFor` (`grouplore.Get` + `chatFilterLexClean`), `chatVoiceOf` (`presence.Settings` scrubbed) | Yes (PostgreSQL scrubbed on read; CAS preserved in writers) | ✓ FLOWING |
| `chat_followup_worker.go` | `r.row.What` | `followup.ClaimDue` -> `checkHygiene` (`lexguard.Check(r.row.What)`) -> `FollowupUser` or `followupComplete` | Yes (dirty legacy DB rows dropped prior to Telegram/AI calls) | ✓ FLOWING |

### Behavioral Spot-Checks

| Check | Command | Result | Status |
| --- | --- | --- | --- |
| Leaf, stability, size, guardrail, PUA, and zero-FP suites (`-race`) | `go test -tags testtools -v -race -count=1 ./xenobot/utils/xenopersona/... ./xenobot/utils/chatprompt/... ./xenobot/utils/lexguard/...` | `ok xenopersona (1.290s)`, `ok chatprompt (1.175s)`, `ok lexguard (14.790s)` — EN 11,468 tokens, UK 11,526 tokens, 0 `lexguard` false positives | ✓ PASS |
| `lexguard` allocation & throughput benchmarks | `go test -tags testtools -bench='BenchmarkCheck(Clean|LongBrief)' -benchmem -run='^$' ./xenobot/utils/lexguard/...` | `BenchmarkCheckClean-14`: `10379 ns/op, 0 B/op, 0 allocs/op`; `BenchmarkCheckLongBrief-14`: `98567 ns/op, 0 B/op, 0 allocs/op`; `BenchmarkCheckCleanParallel-14`: `955.7 ns/op, 0 B/op, 0 allocs/op` | ✓ PASS |
| DB presence (`TestSplitStoredList`), backup, memory, lore, followup, captcha (`TZ=UTC`), and i18n (`-race`) | `TZ=UTC go test -tags testtools -race -count=1 ./xenobot/db/grouplore/... ./xenobot/db/membermem/... ./xenobot/db/followup/... ./xenobot/db/presence/... ./xenobot/db/backup/... ./xenobot/db/captcha/... ./xenobot/i18n/...` | All 7 packages PASS (`grouplore` 1.467s, `membermem` 1.458s, `followup` 1.472s, `presence` 1.671s, `backup` 1.903s, `captcha` 1.410s, `i18n` 46.116s) | ✓ PASS |
| Focused Phase 41 hygiene, factsheet, brief, and guard tests (`-race`, `TZ=UTC`, `BypassSandbox` for miniredis) | `TZ=UTC go test -tags testtools -v -race -count=1 -run '^(TestXenopersonaFactSheetMatchesRegistry\|TestPromptHygieneZeroFalsePositives\|TestChatBriefPrompt\|TestChatMemoryGuards\|TestChatLoreGuards\|TestChatMemoryHygieneWriteAndRead\|TestChatLoreHygieneWriteAndRead\|TestFollowupWorkerHygieneDrops\|TestPresenceHygieneApplyAndRead)$' ./xenobot/modules` | `PASS` (`3.647s`) | ✓ PASS |
| 248 unique AI / Presence / ShowsUp / Toys / LegacyPhase30Baseline / LegacyRequests module tests (`-race`, `TZ=UTC`, `BypassSandbox` for miniredis; excluding pre-existing macOS APFS `TestChatClockReadsTheGroup`) | `TZ=UTC go test -tags testtools -race -count=1 -run '^Test(Xenopersona\|PromptHygiene\|Chat[^C]\|ChatC[^l]\|Chime\|Followup\|ForgetMe\|ShowsUp\|Referendum\|Inspect\|TieBreaker\|Presence\|ApplyPresence\|SettingsPresence\|SettingsSpeaking\|LegacyPhase30Baseline\|Legacy.*Requests)' ./xenobot/modules && TZ=UTC go test -tags testtools -v -race -count=1 -run '^TestChat(Conversation\|Converse\|ClockFollowsDST)' ./xenobot/modules` | `PASS` (`23.474s` + `2.959s`, all 248 unique tests green) | ✓ PASS |
| 8-locale translation parity | `make check-translations` | `PASS` (`1076` keys present in all 8 locales) | ✓ PASS |
| CI test shard completeness | `make test-shard-check` | Exited `0` (0 diff across `./xenobot/modules`) | ✓ PASS |
| Static analysis, cross-compile, & `golangci-lint` | `go vet -tags testtools ./... && CGO_ENABLED=0 go build ./... && ~/go/bin/golangci-lint run --default=none --enable=godox,gocyclo,dupl ./...` | Exited `0`; `0 issues.` | ✓ PASS |
| Formatting check (`gofmt -l`) on Phase 41 `.go` files | `git diff --name-only 74e7dc38..HEAD -- '*.go' \| xargs gofmt -l` | 0 files listed (clean, including `chatprompt_test.go`) | ✓ PASS |
| Debt marker & skipped-test scan across Phase 41 files | `grep -n -E "TBD\|FIXME\|XXX\|TODO\|HACK\|PLACEHOLDER\|coming soon\|not yet implemented"` & `grep -n -E "t\.Skip"` | Clean across Phase 41 code/tests (`NO_SKIPPED_TESTS`; `# TODO: Translate` lines in `locales/{fr,pt,ru}.yml` are pre-existing upstream comments untouched by Phase 41) | ✓ PASS |

### Test Quality Audit

| Test File | Linked Req | Active | Skipped | Circular | Assertion Level | Verdict |
| --- | --- | --- | --- | --- | --- | --- |
| `xenobot/utils/xenopersona/xenopersona_test.go` & `xenobot/modules/chat_factsheet_test.go` | `HYG-01`, `HALL-01..03` | 12 | 0 | No | Value & Behavioral (`DefaultHelpRegistry()`, `helpers.IsBotCommand`, byte-stability, token bounds) | ✓ PASS |
| `xenobot/utils/lexguard/{guard_test,corpus_test}.go` | `HYG-03`, `D-05` | All | 0 | No | Value & Behavioral (`Check`, `inspectAll`, `TestShippedProseZeroFalsePositives`, PUA `0xE000`, `-race`) | ✓ PASS |
| `xenobot/modules/chat_prompt_hygiene_test.go` & `xenobot/utils/chatprompt/*_test.go` | `HYG-01`, `HYG-02`, `HALL-01` | All | 0 | No | Value & Behavioral (30 rendered samples against `lexguard.Check`, byte budgets, structural invariants) | ✓ PASS |
| `xenobot/db/presence/{personality_test,speaking_test}.go` & `xenobot/modules/chat_hygiene_test.go` | `HYG-03` | All | 0 | No | Behavioral (real SQLite/GORM + miniredis CAS, zero Telegram/provider/breaker side effects, zero-PII logs) | ✓ PASS |

**Disabled tests on requirements:** 0
**Circular patterns detected:** 0
**Insufficient assertions:** 0

### Requirements Coverage

| Requirement | Source Plan | Description | Status | Evidence |
| --- | --- | --- | --- | --- |
| `HYG-01` | `41-01`, `41-02` | `xenopersona` (EN/UK) and all 12 AI lanes embed compact 12-category prohibition, anti-bypass, non-preachy neutrality, and Section 12 priority within token/byte budgets and byte-identical `Static` per language | ✓ SATISFIED | `persona.md`, `persona_uk.md`, `archive.md`, `chatprompt/guardrails.go`, `showsup.go`, `chat_brief_prompt.go`, `chime.go`, `reaction.go`, `toys.go`, `memory.go`, `followup.go`, `lore.go`; verified by `TestStaticSystemTextSize`, `TestPromptHygieneZeroFalsePositives`, `TestChatBriefPrompt` |
| `HYG-02` | `41-02` | `TranslateStatic` and `chatBriefInstruction` translate/summarize toxic source text neutrally/euphemistically without verbatim slurs or profanity | ✓ SATISFIED | `showsup.go:33-43`, `chat_brief_prompt.go:64-73`; verified by `TestTranslatePrompts`, `TestShowsUpTranslate`, `TestChatBriefPrompt` |
| `HYG-03` | `41-02`, `41-03` | Deterministic `lexguard` write/read hygiene across `chatMemoryAcceptNotes`, `chatFollowupStore`, `chatLoreAcceptItems`, `db/presence` (`CharacterCard`, `ChimeTopics`, `ReactTopics`, `BotNames`), and non-imitating `ambient`/`CardBlock`/`Memory`/`Lore` framing | ✓ SATISFIED | `lexguard/normalize.go`, `db/presence/{personality,speaking,repository}.go`, `settings_presence_{speaking,personality}.go`, `locales/*.yml`, `chat_memory.go`, `chat_lore.go`, `chat_followup_worker.go`, `ambient.go`, `chime.go`, `memory.go`, `lore.go`; verified by `TestChatMemoryHygieneWriteAndRead`, `TestChatLoreHygieneWriteAndRead`, `TestFollowupWorkerHygieneDrops`, `TestPresenceHygieneApplyAndRead`, `TestSplitStoredList` |
| `HALL-01` | `41-01`, `41-02` | Grounding across conversation, chime-in, brief, memory, lore, and follow-up prompts forbidding fabricating member quotes, events, memories, or group lore | ✓ SATISFIED | `persona.md`, `persona_uk.md`, `guardrails.go`, `ambient.go`, `chime.go`, `chat_brief_prompt.go`, `memory.go`, `followup.go`, `lore.go`, `toys.go` |
| `HALL-02` | `41-01` | Code-owned Xenobot-72 capability/command/settings fact sheet in static system context preventing phantom commands, backed by automated `DefaultHelpRegistry()` drift test | ✓ SATISFIED | `xenopersona/factsheet.go`, `xenopersona/xenopersona.go`, `modules/chat_factsheet_test.go` (`TestXenopersonaFactSheetMatchesRegistry` PASS) |
| `HALL-03` | `41-01` | `# Two kinds of question` in `persona.md` and `# Два види запитань` in `persona_uk.md` enforce honest uncertainty on unknown real-world facts | ✓ SATISFIED | `persona.md:36`, `persona_uk.md:36`, `TestStaticSystemTextGuardrails` PASS |

### Anti-Patterns Found

| File | Line | Pattern | Severity | Impact |
| --- | --- | --- | --- | --- |
| — | — | None in Phase 41 scope | — | All `CR-01` and `WR-01..05` findings closed (`807ec4e2..48002a79`). |

*Environment observations outside Phase 41 scope:* `TestChatClockReadsTheGroup` and `TestApplyTimezone` fail on macOS case-insensitive APFS (`time.LoadLocation("europe/warsaw")` succeeds before `timezoneTitleSegments`, pre-existing commit `85d697cd`); `xenobot/db/captcha` requires `TZ=UTC` for SQLite `chk_captcha_expires_at`; `~/go/bin/golangci-lint` (`v2.11.4`) fails full `typecheck` against Go `1.27.0` (`export data version 4 > 2`), while non-typechecked linters (`godox,gocyclo,dupl`) pass with `0 issues.`.

### Human Verification Required

None — all Phase 41 deliverables (including `WR-05` in `db/presence/repository.go:211,501,534`, verified directly via `normalizeSettings` code inspection and `TestSpeakingSettings` `ReplacePortableTx` backup import coverage) are verified programmatically under `-tags testtools -race`. Live LLM output compliance and post-generation enforcement belong to Phase 42 (`GUARD-01..03`).

### Gaps Summary

**No gaps found.** After re-verification across `HEAD` (`92adb53b`) incorporating all 6 fix commits (`807ec4e2..48002a79`), all 4/4 ROADMAP Success Criteria, all 5 `41-CONTEXT.md` decisions (`D-01`..`D-05`), and all 6 scoped requirements (`HYG-01..03`, `HALL-01..03`) pass verification cleanly.

---

_Verified: 2026-12-04T14:38:39Z_
_Verifier: the agent (gsd-verifier)_
