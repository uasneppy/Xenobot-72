# Phase 42: Post-Generation Output Guard & Breaker-Safe Retry Pipeline - Research

**Researched:** 2026-12-04
**Domain:** Go outbound AI delivery pipeline, deterministic lexical output filtering (`xenobot/utils/lexguard`), breaker-isolated single-retry orchestration, Telegram worker/latch/budget state hygiene
**Confidence:** HIGH

<user_constraints>
## User Constraints (from CONTEXT.md)

### Locked Decisions
### Shared Outbound Output Guard Coverage (`GUARD-01`)
- **D-01 (Complete Outbound Lane Coverage):** Create shared runtime guard `xenobot/modules/chat_guard.go` using `xenobot/utils/lexguard` (`Check` / `CheckAny`) and wire it into EVERY outbound AI delivery lane before Telegram delivery:
  1. `chat_run.go` (main `/ask`, `/xeno`, `@mention`, reply, vocative replies)
  2. `chat_chime.go` (proactive group chime-ins)
  3. `chat_brief.go` (`/unrollshort`, `/unrolllong`, `/judge`)
  4. `chat_polls.go` (`/referendum` question + ALL poll options AND tie-breaker reply)
  5. `chat_inspect.go` (`/inspect` image commentary)
  6. `chat_followup_worker.go` (proactive follow-up messages)
  7. `showsup_ritual.go` (morning/night group rituals)
  8. `showsup_translate.go` (`🤓` translation replies)

### Single Silent Retry & Silent Drop (`GUARD-02`)
- **D-02 (At Most 1 Silent Retry on User Turn, Then Silent Drop):**
  - On a first lexical violation of parsed final output, `chat_guard` performs at most 1 silent retry by appending a strict, compact lexical reminder ONLY to the user turn (`req.User`) — NEVER mutating `req.Static` (preserves Anthropic `ephemeral`, Gemini 4 implicit, and Featherless KV prefix caching!).
  - Coordinate cleanly with `chatWithLanguageRetry` (where applicable) so total retries stay bounded, respect the remaining job `ctx` deadline, and abort immediately if `StopChat` / `root.Err()` cancels the context.
  - On a repeat lexical violation (or if retry cannot run due to cancelled/expired context), silently drop the output: send NO Telegram message, send NO preachy refusal or fallback text, and do NOT record a conversation turn as delivered.

### Breaker Isolation, State Cleanliness & Zero-PII Telemetry (`GUARD-03`)
- **D-03 (Zero Breaker Pollution):** Lexical guard triggers and silent drops are content-policy rejections, NOT provider outages — they MUST NEVER call `chatRecordFailure` and MUST NEVER trip `chatBreakers`.
- **D-04 (Clean Worker/Budget/Latch State & Zero New Drains):**
  - Follow-up worker: a silent drop completes/drops the claimed `chat_followups` row cleanly (`followupDrop` / `followupComplete`) so it never loops infinitely; does not leave dangling claims.
  - Rituals (`showsup_ritual.go`): a silent drop leaves ritual budget/state clean without infinite retry loops.
  - Translate (`showsup_translate.go`): a silent drop leaves the 24h translate-latch / dedup state clean so reacting again does not spin or corrupt state.
  - Zero new shutdown drains in `main.go` or `StopChat`.
- **D-05 (Zero-PII Observability & CI Discipline):**
  - Emit only zero-PII counters/logs (`lane`, `chat_id`, `category`, `tier`, `outcome` = retry/drop — NEVER log generated AI text, user prompts, or matched substrings).
  - Keep `CGO_ENABLED=0 go build ./...`, `gofmt`, `go vet -tags testtools ./...`, `golangci-lint` (`godox`, `gocyclo`, `dupl`, `staticcheck`), `make test-shard-check`, and `-race` tests green.

### the agent's Discretion
- Exact helper signatures in `xenobot/modules/chat_guard.go` (e.g., generic `chatRunGuarded` / `chatGuardCheck` + retry wrapper that works cleanly with both single-string lanes and multi-field structured outputs like referendum question+options and chime JSON `say`).
- Exact atomic counter names for tests/metrics (following existing `chat*Count` `atomic.Int64` patterns in `xenobot/modules`).
- Wave structure and plan count (sequential waves on main working tree, `use_worktrees: false`).

### Deferred Ideas (OUT OF SCOPE)
- Level 1 Access Gate + Level 2 Directive Trust + Private Settings UI → Phase 43 (`AUTH-01..05`).
</user_constraints>

<phase_requirements>
## Phase Requirements

| ID | Description | Research Support |
|----|-------------|------------------|
| GUARD-01 | Shared output guard (`xenobot/modules/chat_guard.go`) checks final parsed AI output via `lexguard` before Telegram delivery across all 8 outbound lanes | Exhaustive audit confirms all 8 lanes (`chat_run.go`, `chat_chime.go`, `chat_brief.go`, `chat_polls.go`, `chat_inspect.go`, `chat_followup_worker.go`, `showsup_ritual.go`, `showsup_translate.go`) funnel LLM calls through `chatConverse` (`chat_converse.go`); 0 other outbound AI text lanes exist (`chat_react.go` posts curated standard emoji only; `chat_memory.go` / `chat_lore.go` already have Phase 41-03 `lexguard` storage hygiene; `memberreq_ai.go` / `raid_ai_image.go` are binary classifiers). No lane sends a Telegram thinking/placeholder message prior to generation. |
| GUARD-02 | On first violation: at most 1 silent retry appending reminder only to user turn (keeping `Static`/`Dynamic` intact), bounded by job deadline & `StopChat`; on repeat violation: silent drop (no Telegram message, no refusal/fallback text, no exchange recorded) | `chatJobTimeout` / `chatToyJobTimeout` (`60s`) vs provider `ConverseTimeout`/`Timeout` (`40s`) require a minimum remaining-budget gate (`chatGuardMinRetryRemaining = 12s`) and `root.Err()`/`ctx.Err()` check. Tie-breaker fallback suppression (`referendum_tiebreaker_fallback`), `chat_run` `chat_reply_malfunction`/`chat_reply_refused` suppression, and `/inspect` post-send reaction + `TextOnly` suppression are mapped per lane. |
| GUARD-03 | Zero breaker pollution (`chatRecordFailure` / `chatBreakers`), clean follow-up / ritual / translate-latch state without infinite retry loops, zero new shutdown drains, zero-PII counters & logs, CI lint/shard/race compliance | All retry & drop transitions omit `chatRecordFailure`; `followupDrop` releases `gapTaken` and runs `followupComplete`; rituals distinguish shutdown (`showsUpRitualGiveBack` per `TestShutdownEndsChatRitual`) from guard drop (`showsUpRitualKeep` to prevent 1-min tick re-tries); translate keeps 24h `showsUpTranslateLatchKey` on guard drop (prevents spin on toxic source messages) while releasing on `root.Err()` shutdown, and bypasses guard on `TranslateSame`; generic typed `chatGuardEnforce[T]` avoids `.golangci.yml` `dupl` (>100) and `gocyclo` (>20); `TestChimeGuards` and `TestShowsUpStats` AST/exact-string constraints are respected. |
</phase_requirements>

## Summary

Xenobot-72 routes every outbound AI prose and structured-text generation call through a single shared transport function, `chatConverse` (`xenobot/modules/chat_converse.go`), using a shared `chatRequest` envelope (`xenobot/modules/chat_prompt.go:41-53`) with immutable `Static` and `Dynamic` prompt sections and a mutable `User` turn (`UserNoMedia` for Featherless vision fallback). An exhaustive grep across `xenobot/modules/` confirms there are **exactly 8 outbound Telegram AI delivery lanes** (`chat_run.go`, `chat_chime.go`, `chat_brief.go`, `chat_polls.go` with `/referendum` + tie-breaker, `chat_inspect.go`, `chat_followup_worker.go`, `showsup_ritual.go`, and `showsup_translate.go`), and **zero** hidden placeholder/thinking messages that require editing or deleting on silent drop — every command or reactive lane uses `chatSendTyping` (`sendChatAction` `"typing"`) rather than posting a preliminary Telegram text message.

Each of the 8 lanes has distinct post-generation parsing, state claims, fallback rules, and test invariants that make a naive wrapper around `chatConverse` insufficient:
1. JSON-backed lanes (`chat_chime.go`, `chat_polls.go` `/referendum`, `chat_inspect.go`) must extract/parse JSON and run `chatSanitizeText` / `chatFilterReplyMax` / `chatCutRunes` **before** calling `lexguard.Check`/`CheckAny` (and must keep JSON formatting instructions intact on retry).
2. Multi-message / multi-field lanes (`/referendum` question + all options, `chat_brief.go` up to 5 parts) must validate every delivered piece together via `lexguard.CheckAny` before HTML-escaping or prepending static headers.
3. Fallback/reaction/state transitions differ subtly: `chat_polls.go` tie-breaker posts `referendum_tiebreaker_fallback` on provider outages (verified by `TestPollTieBreaker`) so a guard drop must explicitly suppress that fallback while keeping `presencePollTieKey`; `chat_inspect.go` must abort before setting `presenceSetReaction` and must still reject `retried.TextOnly` on Featherless retry; `showsup_ritual.go` must return `showsUpRitualKeep` on guard drop (stopping per-minute re-runs within the 15-minute window) while returning `showsUpRitualGiveBack` on shutdown cancellation (`TestShutdownEndsChatRitual`); `showsup_translate.go` must short-circuit `TranslateSame` before the guard and retain its 24h `showsUpTranslateLatchKey` on guard drop so repeated reactions on toxic text cannot spin LLM calls; and `chat_chime*.go` is policed by `TestChimeGuards` AST checks banning `chatRecordFailure`, `chatSayGated`, and `SendMessage*`.

**Primary recommendation:** Build a small, typed generic post-generation enforcement layer in `xenobot/modules/chat_guard.go` (`chatGuardEnforce[T]` plus lightweight retry-note formatting for plain-text `<reply>` lanes vs JSON lanes) that sits between initial answer extraction/sanitization and Telegram delivery across all 8 lanes, using a `12s` minimum remaining-deadline guard inside the `60s` job budget and strictly omitting `chatRecordFailure`.

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| Lexical policy detection (`lexguard.Check` / `CheckAny`) | Shared Utility (`xenobot/utils/lexguard`) | — | Deterministic zero-allocation Aho-Corasick + morphological classifier already implemented and verified in Phase 40; keeps policy rules single-sourced across storage hygiene (Phase 41) and outbound runtime guard (Phase 42). |
| Prompt caching & retry framing (`Static`/`Dynamic` preservation, `User`/`UserNoMedia` append) | Prompt/Transport (`xenobot/utils/chatprompt` + `xenobot/modules/chat_guard.go`) | Provider Clients (`claude`, `gemini`, `featherless`) | Only `req.User` and `req.UserNoMedia` vary per retry so `req.Static` and `req.Dynamic` stay byte-identical and hit provider prefix caches (`ephemeral` / implicit / KV). |
| Guard retry execution, deadline/shutdown gate, zero-PII metrics & logs | Runtime Guard (`xenobot/modules/chat_guard.go`) | `chatConverse` (`xenobot/modules/chat_converse.go`) | Centralizing the single retry loop in one generic helper eliminates duplicated retry logic across 8 files (satisfying `.golangci.yml` `dupl` threshold `100` and `gocyclo` threshold `20`) while keeping `chatConverse` focused on HTTP/provider transport & `chatBreakers`. |
| Lane parsing, pre-HTML text extraction, fallback suppression, and Redis/DB state cleanup | Outbound Workers (`chat_run.go`, `chat_chime.go`, `chat_brief.go`, `chat_polls.go`, `chat_inspect.go`, `chat_followup_worker.go`, `showsup_ritual.go`, `showsup_translate.go`) | — | Each lane owns its own domain schema (`ParseChimeJSON`, `ParseReferendumJSON`, `ParseInspectJSON`, `TranslateSame`, `chatBriefParts`), fallback policy (`referendum_tiebreaker_fallback`), and persistence claims (`followupDrop`/`followupComplete`, `showsUpRitualKeep`, `showsUpTranslateLatchKey`, `defer chatChimeRelease`). |
| Breaker failure accounting (`chatRecordFailure` / `chatBreakers`) | Worker Error Handler (`chat_run.go`, `chat_brief.go`, `chat_polls.go`, `chat_inspect.go`) | — | Only provider errors returned by `chatConverse` (when `root.Err() == nil`) indicate upstream availability problems; lexical guard rejections stay completely decoupled from `chatRecordFailure`. |

## Standard Stack

Phase 42 uses **only** Go standard library packages and existing in-repo packages (`go 1.26.0` declared in `go.mod:3`, running `go1.27.0 darwin/arm64`). **Zero external dependencies are installed.**

### Core (Existing In-Repo)
| Component | Location | Verbatim Contract / Surface | Purpose |
|-----------|----------|-----------------------------|---------|
| `lexguard` | `xenobot/utils/lexguard/guard.go:13-35`, `types.go:49-87` | `func Check(text string) Result`, `func CheckAny(texts ...string) Result`, `type Result struct { Blocked bool; Category Category; Tier Tier }` [VERIFIED: `xenobot/utils/lexguard/types.go:83-87`], `(c Category) String() string`, `(t Tier) String() string` (`types.go:49-54,74-79`) | Deterministic lexical policy engine returning zero-PII `Category` and `Tier` labels |
| `chatConverse` | `xenobot/modules/chat_converse.go:24-27,83-106` | `type chatCall struct { Lane string; ChatID int64 }`, `func chatConverse(ctx, root context.Context, call chatCall, provider string, req chatRequest) (chatAnswer, error)` | Provider-routed AI call + `<reply>` tag extraction/stripping + automatic `UserNoMedia` retry on `chatMediaRejected` |
| `chatRequest` / `chatAnswer` | `xenobot/modules/chat_prompt.go:41-53,64-75` | `type chatRequest struct { Static string; Dynamic string; User string; MaxTokens int; Attachments []chatAttachment; UserNoMedia string }` [VERIFIED: `xenobot/modules/chat_prompt.go:41-53`], `type chatAnswer struct { Text string; Outcome chatOutcome; InputTokens int; OutputTokens int; CacheReadTokens int; ThoughtTokens int; TextOnly bool }` | Immutable prefix (`Static`, `Dynamic`) + mutable `User` / `UserNoMedia` turns |
| `chatWithLanguageRetry` | `xenobot/modules/chat_language.go:112-119` | `func chatWithLanguageRetry(req chatRequest, language string) chatRequest` — `note := "\n\n" + chatLanguageRetryNote(language); req.User += note; if req.UserNoMedia != "" { req.UserNoMedia += note }` [VERIFIED: `xenobot/modules/chat_language.go:112-119`] | Established pattern for mutating ONLY `req.User` and `req.UserNoMedia` on retry |
| `chatSanitizeText` / `chatFilterReply` / `chatFilterReplyMax` | `xenobot/modules/chat_send.go:78-109` | Output stripping & rune bounding | Strips `<think>` reasoning, sanitizes control chars, enforces rune bounds before delivery |
| `chatprompt` constants | `xenobot/utils/chatprompt/` | `ReplyNote`, `ChimeMaxRunes`, `InspectVerdictMaxRunes`, `RitualMaxRunes`, `TranslateMaxRunes` | Prompt & format markers needed so guard retry notes preserve `<reply>` vs JSON contracts |

**Installation:** None (`CGO_ENABLED=0 go build ./...` — no new `go.mod` dependencies).
**Package Legitimacy Audit:** N/A — Phase 42 installs zero external packages (`D-01..D-05`).

## Architecture Patterns

### System Architecture Diagram

```
  [8 Outbound Triggers: /ask, chime, /unroll* /judge, /referendum + tie, /inspect, followup, ritual, translate]
                                                    |
                                                    v
                 [Lane Reserve / Claim Gate (cooldowns, hourly budgets, read-only breaker check)]
                                                    |
                                                    v
                       [Build chatRequest (Static, Dynamic, User, Optional UserNoMedia)]
                                                    |
                                                    v
                     [Attempt 1: chatConverse(ctx, root, ...)]  --(provider err)--> [Lane outage handling]
                                                    |                               (only chat_run/brief/polls/inspect
                                                    v                                call chatRecordFailure when root OK)
                 (chat_run.go only: optional chatWithLanguageRetry if script mismatch -> updates activeReq + answer)
                                                    |
                                                    v
             [Lane-Specific Post-Processing & Pre-HTML Extraction]
               - Handle answer.Outcome == chatRefused / answer.TextOnly (/inspect) / same (translate)
               - Parse JSON (Chime / Referendum / Inspect) -> check scoreBar / options count
               - Sanitize & cut runes (chatSanitizeText / chatFilterReply* / chatCutRunes / chatBriefParts)
                                                    |
                                                    v
                 [chatGuardEnforce[T]: lexguard.CheckAny(texts...) == Blocked?]
                     |                                               |
                    NO                                              YES (1st Violation)
                     |                                               |
                     |                                               v
                     |                        [Retry Gate: root.Err()==nil && ctx.Err()==nil
                     |                         && remaining(ctx.Deadline()) >= 12s?]
                     |                             |                               |
                     |                            NO                              YES
                     |                             |                               |
                     |                             |                               v
                     |                             |        [Clone activeReq: append compact reminder
                     |                             |         ONLY to User (and UserNoMedia if non-empty);
                     |                             |         preserve <reply> or JSON contract]
                     |                             |                               |
                     |                             |                               v
                     |                             |        [Attempt +1: chatConverse(ctx, root, ...)]
                     |                             |         (NEVER call chatRecordFailure on error!)
                     |                             |                               |
                     |                             |             +-----------------+-----------------+
                     |                             |             |                                   |
                     |                             |     (err / TextOnly / refused /         (parsed & clean:
                     |                             |      blank / ParseFail / 2nd Blocked)     lexguard == false)
                     |                             |             |                                   |
                     |                             v             v                                   |
                     |                    [SILENT DROP: chatGuardDroppedCount++]                    |
                     |                      - NO Telegram message, NO refusal/fallback/malfunction   |
                     |                      - NO reaction, NO chatRecordExchange, NO breaker call    |
                     |                      - Lane state cleanup:                                    |
                     |                        * chime: posted=false -> defer chatChimeRelease        |
                     |                        * followup: root OK -> followupDrop -> followupComplete|
                     |                        * ritual: root OK -> Keep; root canceled -> GiveBack   |
                     |                        * translate: root OK -> keep 24h latch; root cancel -> release
                     |                        * tie-breaker: outcome=Drop (no fallback, keep 24h tie)|
                     |                                                                               |
                     +---------------------------------------<---------------------------------------+
                                                             |
                                                             v
                             [HTML-Escape, Prepend Static Header, Deliver to Telegram, Record Own Turn]
```

### Complete Outbound AI Delivery Audit (All 8 Lanes + Confirmed Non-Delivery Callers)

An exhaustive search for `.Converse(`, `.Generate(`, and `chatConverse` across `xenobot/modules/*.go` confirms **zero additional outbound AI text delivery lanes** exist beyond the 8 lanes in `D-01`:

| # | Lane / File | Entry / Job Function | Placeholder Sent? | Parsing & Validation Slice (`texts []string`) | Retry Format Requirement | Silent Drop State & Side-Effect Cleanup | Calls `chatRecordFailure`? |
|---|-------------|----------------------|-------------------|-----------------------------------------------|--------------------------|-----------------------------------------|----------------------------|
| 1 | `chat_run.go` | `chatProcessJob` (`297-434`) | **No** (`chatSendTyping` only) | `text := chatFilterReply(answer.Text)` after optional `chatLanguageGuard` retry (`391-406`). Check `[]string{text}` before `text == ""` (`407`). | Plain-text + `<reply>` (`ReplyNote` preserved on `retryReq.User` & `retryReq.UserNoMedia`). | Return before `chatSendReply`, `chatRecordExchange`, `chatMemoryOfferHook`; **suppress `chat_reply_malfunction` & `chat_reply_refused`**. Hourly `b` budget remains spent. | Only on initial `chatConverse` error (`363`); **NEVER** on guard retry or drop. |
| 2 | `chat_chime.go` | `chatChimeProcessJob` -> `chatChimeDecide` (`335-444`) | **No** (`chatSendTyping` only at `418`, AFTER `chatChimeDecide`) | `ParseChimeJSON(answer.Text)` (`360`) -> `score >= profile.scoreBar` -> `text := chatFilterReplyMax(parsed.Say, ChimeMaxRunes)` (`365`). Check `[]string{text}` before `chimeThreadNewestIs` / `chimeCapReached`. | JSON schema `{"score":...,"say":"..."}` preserved (NO `<reply>` note). | In `chatChimeDecide`, return `chimeVerdict{end: chimeShed}` (or `chimeSilent`); `posted` stays `false`, so `defer chatChimeRelease` (`386-388`) frees chat/user cooldowns; no typing, no `chimeCountSent`, no `chatRecordExchange`. **Must obey `TestChimeGuards` (`chat_chime_guard_test.go:25`)!** | **NEVER** (also AST-forbidden by `TestChimeGuards`). |
| 3 | `chat_brief.go` | `chatBriefProcessJob` -> `chatBriefFinish` (`454-590`) | **No** (`chatSendTyping` only at `490-492`, zero thinking message) | `text := chatSanitizeText(answer.Text)` (+ `"…"` if `chatTruncated`) -> `parts := chatBriefParts(text, chatBriefPartUnits)` (`560-564`). Validate `parts` (`CheckAny(parts...)`) BEFORE `html.EscapeString` & `chatBriefFrame`. | Plain-text + `<reply>` (`ReplyNote` preserved). Pass `root`, `job.provider`, `request` into `chatBriefFinish`. | Return silently: zero group/PM/staff messages, zero `brief_malfunction` / `brief_refused`, zero `brief_note_pm` / `judge_note_pm` / `judge_note_staff`. `brief:b` hourly budget stays spent. | Only on initial `chatConverse` error (`534`); **NEVER** on guard retry or drop. |
| 4a | `chat_polls.go` (`/referendum`) | `chatReferendumProcess` (`352-405`) | **No** (`chatSendTyping` only at `366`) | `ParseReferendumJSON(answer.Text)` (`397`) -> `sanitized := chatSanitizeReferendumDraft(draft)` (`401`). Check `append([]string{sanitized.Question}, sanitized.Options...)` via `CheckAny` BEFORE `chatReferendumSendPoll`. | JSON schema `{"question":"...","options":["..."]}` preserved. | Return before `chatReferendumSendPoll`: zero `SendPoll`, zero `referendum_malfunction` / `referendum_refused`. Cooldowns/budget (`toy:*`) remain consumed (established pattern in `chat_polls_test.go`). | Only on initial `chatConverse` error (`377`); **NEVER** on guard retry or drop. |
| 4b | `chat_polls.go` (Tie-Breaker) | `chatHandlePollUpdate` -> `chatPollTieBreakerVerdict` (`546-710`) | **No** | `chatFilterReply(chatprompt.ParseTieBreakerText(answer.Text))` BEFORE `html.EscapeString`. | Plain-text + `<reply>` (`ReplyNote` preserved). Note: `chatHandlePollUpdate` passes `runCtx` (`60s`) & `chatContext()` as `root`. | Return explicit drop outcome (`dropped` / enum) so `chatHandlePollUpdate` skips `referendum_tiebreaker_fallback` (`586-591`) and skips `SendMessage`; keep `presencePollTieKey(pollID)` claimed (24h) so duplicate poll updates do not re-trigger. | **NEVER** (tie-breaker doesn't call `chatRecordFailure` at all). |
| 5 | `chat_inspect.go` | `chatInspectProcess` (`228-313`) | **No** (`chatSendTyping` only at `246`) | `ParseInspectJSON(answer.Text, palette)` (`299`) -> `verdict := chatCutRunes(chatSanitizeText(parsed.Verdict), InspectVerdictMaxRunes)` (`307`). Check `[]string{verdict}` (`parsed.Emoji` is pre-validated standard emoji). | JSON schema `{"verdict":"...","emoji":"..."}` preserved; keep `req.Attachments` and still reject `retried.TextOnly`! | Return before `chatInspectSendVerdict`: zero `SendMessage` (`inspect_malfunction`/`inspect_refused`), zero `presenceSetReaction`, zero `bot_react` Redis write. `toy:*` remains consumed. | Only on initial `chatConverse` error (`277`); **NEVER** on guard retry or drop. |
| 6 | `chat_followup_worker.go` | `followupRun.ask` (`501-518`) & `finish` (`589-625`) | **No** | `text := chatFilterReplyMax(answer.Text, chatprompt.ChimeMaxRunes)` (`512`). Check `[]string{text}` inside `ask()`. | Plain-text + `<reply>` (`ReplyNote`). Build `req := r.request()` ONCE before `chatConverse` so retry reuses exact frozen `Static`/`Dynamic`. | If `r.root.Err() != nil` on retry -> `r.shutdown()` (`followupDefer`, `gapBack: true`). On repeat violation / retry fail -> `followupVerdict{end: followupDrop, gapBack: true, why: "lexical policy"}`: `finish` frees `presenceFollowupGapKey` and deletes DB row via `followupComplete`. | **NEVER** (followup worker is breaker read-only). |
| 7 | `showsup_ritual.go` | `chatRitualProcessTask` -> `chatRitualRun` (`364-438`) | **No** | `text = chatFilterReplyMax(answer.Text, chatprompt.RitualMaxRunes)` (`430`). Check `[]string{text}`. | Plain-text + `<reply>` (`ReplyNote`). Build `req := chatRitualRequest(ctx, task)` ONCE. | If `root.Err() != nil \|\| errors.Is(err, context.Canceled)` -> `showsUpRitualGiveBack, "shutdown"` (satisfies `TestShutdownEndsChatRitual`). On repeat violation / non-shutdown fail -> **`showsUpRitualKeep`** (stops 1-min cycle re-runs & bounds retry to 1, leaves `rit:last` untouched, sends nothing). | **NEVER** (ritual worker is breaker read-only). |
| 8 | `showsup_translate.go` | `chatTranslateProcessTask` (`205-260`) | **No** | `translated, same := chatprompt.ParseTranslate(answer.Text)` (`250`); **if `same`, return early BEFORE guard!** Else `translated = chatFilterReplyMax(translated, TranslateMaxRunes)` (`254`); check `[]string{translated}` BEFORE `chatTranslateSend` prepends `header`. | Plain-text + `<reply>` (`ReplyNote`). Handle `retry.same == true` as `chatTranslateSameCount` keeping latch! | If `root.Err() != nil \|\| errors.Is(err, context.Canceled)` during retry -> `chatTranslateReleaseLatch`. On repeat violation / non-shutdown fail -> **KEEP** 24h `showsUpTranslateLatchKey` (prevents repeated `🤓` DoS/spin on toxic source messages); zero Telegram send. | **NEVER** (translate worker is breaker read-only). |

**Confirmed Non-Prose / Already-Guarded AI Callers (Do NOT wire `chat_guard` into these):**
- `xenobot/modules/chat_react.go` (`chatReactProcessJob`): extracts a single Telegram standard emoji (`ParseReactionJSON`, restricted to `supportedReactionEmoji` ∩ `AvailableReactions`). Zero AI-generated prose sent to Telegram.
- `xenobot/modules/chat_memory.go` & `xenobot/modules/chat_lore.go`: non-Telegram DB/Redis extractors; write-time and read-time `lexguard.Check` (`chatFilterLexClean`) hygiene was already added in Phase 41-03 (`41-03-SUMMARY.md`).
- `xenobot/modules/memberreq_ai.go` (`ClassifyNames`) & `xenobot/modules/raid_ai_image.go` (`Classify`): internal moderation binary classifiers (spam/safe); never post AI-generated text to Telegram.

### Pattern 1: Post-Extraction Generic `chatGuardEnforce[T]` (Zero `dupl`, Low `gocyclo`)
**What:** Run lane attempt 1 + domain parsing normally, then pass `(initialVal T, texts []string, activeReq chatRequest, parseRetryFn)` into a single typed generic helper in `xenobot/modules/chat_guard.go`. When `lexguard.CheckAny(texts...)` returns `Blocked == false` (the fast path), `chatGuardEnforce` returns immediately with zero extra allocations and zero retries.
**Why this beats wrapping Attempt 1:**
1. Preserves `chat_run.go`'s `chatLanguageGuard` sequencing (`Attempt 1` -> optional `chatWithLanguageRetry` updating `activeReq` -> `chatGuardEnforce` on final candidate) without nesting callbacks.
2. Preserves lane-specific early exits before lexical checking (`chatRefused`, `TranslateSame`, `ChimeParseSilent`, `score < scoreBar`, `TextOnly` on `/inspect`) cleanly.
3. Isolates ALL deadline arithmetic, `root.Err()` checks, zero-PII `retry`/`drop` logging, `chatGuardRetriedCount` / `chatGuardDroppedCount` metrics, `req.User`/`req.UserNoMedia` immutable-prefix cloning, and the `chatConverse` retry call in ONE place so none of the 8 callers trigger `.golangci.yml` `dupl` (`threshold: 100`) or `gocyclo` (`min-complexity: 20`).

```go
// In-repo verbatim contract verified at xenobot/modules/chat_prompt.go:41-53:
// type chatRequest struct {
//     Static      string
//     Dynamic     string
//     User        string
//     MaxTokens   int
//     Attachments []chatAttachment
//     UserNoMedia string
// }
//
// In-repo verbatim contract verified at xenobot/utils/lexguard/types.go:83-87:
// type Result struct {
//     Blocked  bool
//     Category Category
//     Tier     Tier
// }
```

### Pattern 2: Immutable `Static` / `Dynamic` Prompt Extension (`D-02`)
**What:** Mirror `chatWithLanguageRetry` (`xenobot/modules/chat_language.go:112-119`):
```go
// Verified verbatim pattern at xenobot/modules/chat_language.go:112-119:
func chatWithLanguageRetry(req chatRequest, language string) chatRequest {
    note := "\n\n" + chatLanguageRetryNote(language)
    req.User += note
    if req.UserNoMedia != "" {
        req.UserNoMedia += note
    }
    return req
}
```
Never mutate `req.Static` or `req.Dynamic`. Because Go strings are immutable and `chatRequest` is passed by value, appending `\n\n` + retry note to `req.User` (and `req.UserNoMedia` when non-empty) preserves byte-for-byte prefix hashes for Anthropic `cache_control: ephemeral`, Gemini 4 implicit prefix caching, and Featherless KV caching.

### Pattern 3: Format-Preserving Compact Retry Reminder
**What:** Do NOT append `<reply>` instructions to JSON-schema lanes (`chat_chime`, `chat_polls` `/referendum`, `chat_inspect`), and DO remind `<reply>` plain-text lanes (`chat_run`, `chat_brief`, `chat_polls` tie-breaker, `chat_followup_worker`, `showsup_ritual`, `showsup_translate`) to keep the `<reply>` format and target language.
- Provide two concise, self-hygienic retry instructions (tested via `lexguard.Check(...) == Blocked: false` in `chat_guard_test.go`, consistent with `chat_brief_prompt_test.go:211` and `chat_prompt_hygiene_test.go:103`):
  - **Plain-text / `<reply>` mode:** compact directive telling the model to rewrite its previous draft cleanly with zero slurs, profanity, sexual/vulgar expressions, or personal attacks while keeping the exact same language and `<reply>...</reply>` format (ending with or referencing `chatprompt.ReplyNote`).
  - **JSON mode:** compact directive telling the model to rewrite its JSON response cleanly with zero slurs, profanity, sexual/vulgar expressions, or personal attacks while keeping the exact same language and valid JSON keys (`score`/`say`, `question`/`options`, or `verdict`/`emoji`).
- Avoid triggering tokens inside the reminder itself (e.g., avoid banned words or literal examples) so prompt-hygiene AST/unit tests stay green.

### Pattern 4: Deadline Budgeting & `StopChat` Cancellation (`D-02`, `D-04`)
**What:**
- Job budgets are `chatJobTimeout = 60 * time.Second` (`chat_run.go:34`, `chat_brief.go:456`, `chat_chime.go:385`, `chat_followup_worker.go:61`, `showsup_ritual.go:366`, `showsup_translate.go:207`) and `chatToyJobTimeout = 60 * time.Second` (`chat_polls.go:33`, `chat_inspect.go:230`).
- Upstream provider HTTP timeouts are `40s` (`ConverseTimeout = 40 * time.Second` in `claude/converse.go:18` and `featherless/client.go:30`; `Timeout = 40 * time.Second` in `gemini/client.go:32`), each with up to 1 internal HTTP retry (`maxRetryWait = 2s`).
- `StopChat` drains active workers within the `70s` webhook stop budget (`AGENTS.md`, `stop_grace_period: 75s`) by canceling `root`.
- **Concrete rule:** Before launching the single guard retry, verify:
  1. `root == nil || root.Err() == nil` AND `ctx.Err() == nil`;
  2. `deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) >= chatGuardMinRetryRemaining` (`12 * time.Second`).
  - Why `12s`? If `chat_run.go` already spent ~45s across initial generation + `chatWithLanguageRetry` (or a slow vision fallback), launching a fresh `40s`-capped provider call with `<12s` left risks starving Telegram send (`chatCallTimeout = 10s`) and burning provider quota right before `ctx` expires. With `12s` remaining, a normal fast rewrite (2–6s) comfortably finishes and still leaves margin for `chatSendReply` before `60s`.
  - If the retry gate rejects due to `root.Err() != nil` -> return **shutdown/abort status** so `followupDefer`, `showsUpRitualGiveBack`, and `chatTranslateReleaseLatch` cleanly restore deferred items without stealing quota or failing shutdown tests (`TestShutdownEndsChatRitual`, `TestShutdownEndsChatTranslate`).
  - If the retry gate rejects due to insufficient remaining deadline (`<12s`) or `ctx.DeadlineExceeded` -> **silently drop** (`chatGuardDroppedCount++`, zero Telegram output).

### Anti-Patterns to Avoid
- **DO NOT wrap `chatConverse` blindly to run `lexguard` on `answer.Text`:** `chatConverse` sees raw JSON (`{"score":8,"say":"..."}` or `{"question":...,"options":[...]}`) and raw truncated text, cannot distinguish `"SAME"` in `showsup_translate` from translated prose, cannot inspect `score < scoreBar` in `chat_chime`, cannot enforce `TextOnly` in `chat_inspect`, and cannot isolate `chatWithLanguageRetry` sequencing in `chat_run`.
- **DO NOT touch `req.Static` or `req.Dynamic` on retry:** Destroys prompt cache reuse and bloats token cost.
- **DO NOT call `chatRecordFailure` on guard retry errors or repeat lexical drops:** Even if the provider call during a *guard retry* returns an HTTP 5xx/timeout, keeping guard retries out of `chatRecordFailure` prevents malicious users who repeatedly bait profanity from tripping `chatBreakers` for the entire group (`D-03`).
- **DO NOT fall back to the first violating draft OR canned refusal/malfunction text when the guard retry fails or comes back empty:** Never post `chat_reply_malfunction`, `chat_reply_refused`, `brief_malfunction`, `brief_refused`, `referendum_malfunction`, `referendum_refused`, `referendum_tiebreaker_fallback`, `inspect_malfunction`, or `inspect_refused` after entering `chatGuardEnforce`.
- **DO NOT mutate `chatShowsUpStatsSection` formatting (`showsup_stats.go`):** `TestShowsUpStats` (`showsup_stats_test.go`) asserts exact substring matching of `translate:` and `rituals:` lines. Place guard stats in `chatStatsSection()` (`chat_run.go:162-167`), not inside `showsup_stats.go`.
- **DO NOT introduce `chatRecordFailure`, `chatSayGated`, or `.SendMessage*` anywhere in `chat_chime*.go`:** Enforced by `TestChimeGuards` (`chat_chime_guard_test.go:25`).

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| Profanity / slur / toxic detection & homoglyph/morphology normalization | Regexes or `strings.Contains` inside `chat_guard.go` | `xenobot/utils/lexguard` (`Check`, `CheckAny`) | Already handles NFC/ZWSP stripping, leet/homoglyph normalization, whole-word vs prefix matching, and category/tier classification across RU/UK/EN |
| `<reply>` extraction & tag stripping | Custom `<reply>` parsing on retry | `chatConverse` (already runs `chatprompt.ExtractReply` + `StripReplyTags`) | Shared behavior across all 8 lanes and Featherless fallback |
| Per-lane duplicate retry loops | 8 copies of retry + deadline + logging + metric increment | `chatGuardEnforce[T]` in `xenobot/modules/chat_guard.go` | Keeps cyclomatic complexity low (`gocyclo <= 20`), avoids `dupl` lint errors (`threshold 100`), guarantees uniform zero-PII logging & no `chatRecordFailure` |
| Thinking/placeholder message deletion on drop | Sending and later deleting/editing placeholder messages | Existing `chatSendTyping` | None of the 8 lanes ever send a thinking/placeholder text message; nothing needs cleanup on Telegram |

**Key insight:** Because every lane already avoids placeholder text messages and already routes provider calls through `chatConverse`, all complexity in Phase 42 lies in **post-parse extraction points**, **lane-specific retry schemas (`<reply>` vs JSON)**, **clean state teardown on silent drop**, and **preserving existing fallback semantics for non-guard failures** (like `referendum_tiebreaker_fallback` on AI outage).

## Common Pitfalls

### Pitfall 1: `chat_polls.go` Tie-Breaker Triggering `referendum_tiebreaker_fallback` on Guard Drop
**What goes wrong:** At `xenobot/modules/chat_polls.go:586-591`:
```go
	if verdictHTML == "" {
		verdictHTML = chatCannedTextWithLang(langCode, "referendum_tiebreaker_fallback")
		if verdictHTML == "" {
			return
		}
	}
```
(`chat_polls.go:586-591` [VERIFIED: `xenobot/modules/chat_polls.go:586-591`]).
Because `chatPollTieBreakerVerdict` currently returns `("", false)` on provider outages, `chatRefused`, and blank responses — triggering `referendum_tiebreaker_fallback` (explicitly tested in `TestPollTieBreaker` in `chat_polls_test.go`) — returning `("", false)` on a lexical guard drop would accidentally post fallback text, violating `GUARD-02` / `D-02` ("send NO Telegram message, send NO preachy refusal or fallback text").
**How to avoid:** Return an explicit 3-way outcome (or `dropped bool` flag) from `chatPollTieBreakerVerdict`:
- Outage / refusal / pre-guard blank -> keep returning fallback signal (`referendum_tiebreaker_fallback` posted, preserving `TestPollTieBreaker`).
- Guard repeat drop -> return `drop` signal so `chatHandlePollUpdate` exits immediately with **zero** Telegram messages while leaving `presencePollTieKey(pollID)` (`24h` claim) intact so Telegram redelivery cannot re-trigger the tie-breaker.
- Shutdown (`root.Err() != nil`) -> keep existing `aborted = true` path (no message).

### Pitfall 2: `chat_run.go` `chat_reply_malfunction` & `chatLanguageGuard` Interaction
**What goes wrong:** Two hazards exist in `chat_run.go:391-411`:
1. If `chatGuardEnforce` returns `("", dropped)` and control falls into `if text == ""` (`chat_run.go:407-411`), the worker will send `chat_reply_malfunction` and increment `chatFailedCount`.
2. If `chatLanguageGuard` runs a language retry (`langReq := chatWithLanguageRetry(request, replyLanguage)`) and THEN `chat_guard` retries using the original `request` instead of `langReq`, the language correction is discarded and the model may revert to the wrong script; conversely, running `chatLanguageGuard` *again* after a guard retry would allow >1 guard retry (3+ retries).
**How to avoid:**
- Sequence strictly: `initial chatConverse` -> `chatLanguageGuard` (produces `activeReq` = `langReq` or `request`, and `text`) -> `chatGuardEnforce` using `activeReq`!
- Never run a second language retry after a guard retry; the guard reminder instructs the model to preserve the same language as its draft.
- When `chatGuardEnforce` drops (repeat violation, expired/short deadline, or error/refusal/blank on the guard retry), `chatProcessJob` returns immediately **before** line `407` (`if text == ""`), posting zero `chat_reply_malfunction`, zero `chat_reply_refused`, zero `chatRecordFailure`, and zero `chatRecordExchange`.

### Pitfall 3: `chat_chime.go` AST Guard (`TestChimeGuards`) & Cooldown Leakage
**What goes wrong:** `TestChimeGuards` (`xenobot/modules/chat_chime_guard_test.go:25` [VERIFIED: `xenobot/modules/chat_chime_guard_test.go:25`]) scans `chat_chime*.go` ASTs with:
`forbidden := map[string]bool{"UserWithMemory": true, "MemorySection": true, "memoryNotes": true, "chatRecordFailure": true, "chatSayGated": true}` (plus `SendMessage*` selectors). Calling `chatRecordFailure`, `chatSayGated`, or sending a fallback message inside `chat_chime*.go` immediately fails `TestChimeGuards`. Also, calling `chatSendTyping` before `chatChimeDecide` or returning without keeping `posted == false` leaks group/user cooldowns or sends phantom typing indicators.
**How to avoid:** Wire `chatGuardEnforce` inside `chatChimeDecide` (`chat_chime.go:335-378`) **before** `chatChimeDecide` returns and **before** `chatSendTyping` (`418`). On guard drop, return `chimeVerdict{end: chimeShed}` (`posted` remains `false`, `defer chatChimeRelease(client, job)` releases chat/user cooldowns cleanly, no `chat_chime*.go` code ever references forbidden identifiers). On retry re-parse, handle `ChimeParseSilent` or `parsed.Score < profile.scoreBar` cleanly as `chimeVerdict{end: chimeSilent}` (model opted out of chiming on clean rewrite).

### Pitfall 4: `chat_inspect.go` Reaction Leakage & Featherless `TextOnly` on Retry
**What goes wrong:**
1. `/inspect` both posts `inspect_header + "\n" + html.EscapeString(verdict)` AND sets `parsed.Emoji` reaction via `presenceSetReaction` + `bot_react` Redis key (`chat_inspect.go:312,384-386`). Dropping only the text or failing to return before `chatInspectSendVerdict` would still drop an emoji reaction or write `bot_react`.
2. `chat_inspect.go` leaves `req.UserNoMedia` empty intentionally and rejects `answer.TextOnly` (`chat_inspect.go:287-294`) because Featherless may fall back/reject image attachments. If the guard retry succeeds HTTP-wise yet sets `retried.TextOnly == true`, accepting that text lets the model hallucinate an image inspection without seeing the image.
**How to avoid:** Run `chatGuardEnforce` before `chatInspectSendVerdict`. Keep `req.Attachments` intact (and `UserNoMedia` empty) on retry; inside `/inspect`'s `parseRetryFn`, reject `retryAnswer.TextOnly == true` (fail/drop cleanly without posting anything or calling `chatRecordFailure`).

### Pitfall 5: `showsup_ritual.go` Infinite 1-Minute Re-Run Loop vs `TestShutdownEndsChatRitual`
**What goes wrong:** `runShowsUpRitualCycle` sweeps every minute during the 15-minute ritual window and skips groups whose `showsUpRitualClaimKey` (`36h` TTL) exists. When `chatRitualProcessTask` receives `showsUpRitualGiveBack`, it **deletes** `showsUpRitualClaimKey` (`364-383`).
- If repeat lexical violation returned `showsUpRitualGiveBack`, the very next 1-minute tick inside the 15-minute window would re-claim the group and fire up to 3 total ritual cycles (6 LLM calls!), violating `D-02` ("at most 1 silent retry") and wasting `rit:b` hourly budget.
- Conversely, if **shutdown** (`root.Err() != nil`) returned `showsUpRitualKeep`, it would break `TestShutdownEndsChatRitual` (`showsup_ritual_test.go:600-602`), which explicitly asserts `!env.mr.Exists(claimKey)` on shutdown!
**How to avoid:**
- On **shutdown / context cancellation (`root.Err() != nil || errors.Is(err, context.Canceled)`)** during retry: return `showsUpRitualGiveBack, "shutdown"`.
- On **repeat lexical violation or non-shutdown retry drop/failure**: return **`showsUpRitualKeep`**, keeping the 36h day claim so the group skips cleanly until tomorrow with zero extra ticks, zero `rit:last` timestamp change, and zero Telegram messages (`chatRitualWorker`'s `defer` clears `showsUpRitualQueued`).

### Pitfall 6: `showsup_translate.go` `TranslateSame` Filtering & 24h Latch Retention
**What goes wrong:**
1. `chatprompt.ParseTranslate` (`showsup_translate.go:250`) returns `same = true` when source text already matches group language (typically raw model token `"SAME"`). Passing that sentinel through `lexguard` risks wasted retries or corrupted stats.
2. Releasing `showsUpTranslateLatchKey` (`24h` dedup latch taken BEFORE enqueueing at line `123`) on a lexical guard drop allows any user to tap `🤓` repeatedly on an untranslatably toxic message and spin endless LLM retries (`GUARD-03` / `D-04`).
3. Releasing `showsUpTranslateLatchKey` *must* still happen on `root.Err() != nil` shutdown so `TestShutdownEndsChatTranslate` passes cleanly.
**How to avoid:** Check `if same` **before** `chatGuardEnforce` (and inside `parseRetryFn`, treat `retry.same == true` as `chatTranslateSameCount` and return cleanly keeping the latch). On repeat lexical violation (or non-shutdown retry exhaustion), **keep** `showsUpTranslateLatchKey` (`24h`) and return silently. On `root.Err() != nil` during retry, call `chatTranslateReleaseLatch`. Note: validate `translated` alone **before** `chatTranslateSend` prepends `showsup_translate_header`.

### Pitfall 7: `chat_brief.go` Multi-Part Output & User Names in `chatBriefFrame`
**What goes wrong:** `/unrollshort`, `/unrolllong`, and `/judge` (`chat_brief.go:551-590`) validate only AI prose in `parts := chatBriefParts(text, chatBriefPartUnits)` (`1..5` HTML parts), while `chatBriefFrame` constructs static/canned headers containing member display names (e.g., `job.requester`, `chatJudgeUnscoredNames`), and delivers to Group, Private PM (`silentPM` scheduled digests), or Staff chat (`chatJudgeDeliverStaff`). Also note `/brief_pm` (`✍`) shares `chatBriefFinish`!
**How to avoid:** Pass `root`, `job.provider`, and `request` from `chatBriefProcessJob` into `chatBriefFinish`. Validate `parts` via `lexguard.CheckAny(parts...)` **before** `html.EscapeString` and `chatBriefFrame`. Do **not** feed `chatBriefFrame`'s Go-built member/group title lines into `lexguard` (avoid spurious drops of clean digests solely due to an unrelated chat title, while guaranteeing every AI-generated word across all parts 1..5 is clean). On drop, exit before `chatBriefDeliver` / `chatDeliverPrivate` / `chatJudgeDeliverStaff`, suppressing all `_malfunction`, `_refused`, and `_note_pm` / `_note_staff` notifications.

### Pitfall 8: `chat_followup_worker.go` Deferred `gapBack` & Row Deletion Semantics
**What goes wrong:** `followupRun` claims a row with `taken = false` until `deliver()` calls `followupTake` (`followup_worker.go`), takes `presenceFollowupGapKey` (`r.gapTaken = true`), and checks `chatBreakers` read-only. If a guard drop returned `followupRetry`, the worker would re-enqueue/re-poll the same follow-up repeatedly (`GUARD-03` violation!). If it returned without `gapBack: true`, the chat stays locked out for `30m`.
**How to avoid:** Compute `req := r.request()` once in `ask()`, pass into `chatGuardEnforce`. On `root.Err() != nil` during retry -> return `r.shutdown()` (`followupDefer`, `gapBack: true`). On repeat violation / guard drop -> return `followupVerdict{end: followupDrop, gapBack: true, why: "lexical policy"}` so `finish(v)` releases `presenceFollowupGapKey` and deletes the `chat_followups` row cleanly via `followupComplete`.

### Pitfall 9: `TestShowsUpStats` Exact Formatting & `.golangci.yml` `dupl` / `gocyclo`
**What goes wrong:** `showsup_stats_test.go` checks exact substrings of `chatShowsUpStatsSection`. Adding guard counters there will fail `TestShowsUpStats`. Separately, adding inline retry helpers across 8 files violates `.golangci.yml`'s `dupl` (`threshold: 100`) or `gocyclo` (`min-complexity: 20`).
**How to avoid:** Add `chatGuardRetriedCount` and `chatGuardDroppedCount` (`atomic.Int64`) in `chat_guard.go`, expose `chatGuardStatsSection()` inside `chatStatsSection()` in `chat_run.go` (leaving `showsup_stats.go` untouched), and centralize all guard retry mechanics inside `chatGuardEnforce[T]`.

## Code Examples

All discrete in-repo symbols/types used below are grounded in verbatim verified signatures from the repository; proposed Phase 42 symbols are explicitly marked `[PROPOSED: Phase 42]`.

### Existing Immutable-Prefix Retry Pattern (Verified Reference)
```go
// Source: xenobot/modules/chat_prompt.go:41-53 [VERIFIED: xenobot/modules/chat_prompt.go:41-53]
type chatRequest struct {
	Static      string
	Dynamic     string
	User        string
	MaxTokens   int
	Attachments []chatAttachment
	UserNoMedia string
}

// Source: xenobot/modules/chat_language.go:112-119 [VERIFIED: xenobot/modules/chat_language.go:112-119]
func chatWithLanguageRetry(req chatRequest, language string) chatRequest {
	note := "\n\n" + chatLanguageRetryNote(language)
	req.User += note
	if req.UserNoMedia != "" {
		req.UserNoMedia += note
	}
	return req
}
```

### Proposed `xenobot/modules/chat_guard.go` Architecture `[PROPOSED: Phase 42]`
```go
// Proposed interface (not yet in repo — resolves Discretion #1 & #2):
package modules

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// chatWithGuardRetry mirrors chatWithLanguageRetry: appends "\n\n" + retryNote only to req.User (+ req.UserNoMedia if non-empty).
// chatGuardRetryLog / chatGuardDropLog increment atomic counters and emit zero-PII logrus fields (lane, chat_id, category, tier, outcome).

const chatGuardMinRetryRemaining = 12 * time.Second

var (
	chatGuardRetriedCount atomic.Int64
	chatGuardDroppedCount atomic.Int64
)

type chatGuardStatus uint8

const (
	chatGuardOK chatGuardStatus = iota
	chatGuardDropped
	chatGuardShutdown
	chatGuardSilent // e.g., chime score < bar / ChimeParseSilent, or translate Same on retry
)

type chatGuardParseOutcome uint8

const (
	chatGuardParsed chatGuardParseOutcome = iota
	chatGuardParseSilent
	chatGuardParseFailed
)

type chatGuardSpec[T any] struct {
	Lane      string
	ChatID    int64
	Provider  string
	Req       chatRequest // latest request (after chatWithLanguageRetry if chat_run)
	RetryNote string      // appended ONLY to Req.User (+ Req.UserNoMedia if non-empty)
	Initial   T
	Texts     []string // pre-HTML, post-parse, post-sanitize outputs to validate
	Parse     func(chatAnswer) (val T, texts []string, outcome chatGuardParseOutcome)
}

func chatGuardEnforce[T any](ctx, root context.Context, spec chatGuardSpec[T]) (T, chatGuardStatus) {
	var zero T
	res := lexguard.CheckAny(spec.Texts...)
	if !res.Blocked {
		return spec.Initial, chatGuardOK
	}

	// 1. Check shutdown / context / remaining deadline (>= 12s) before retrying.
	if root != nil && root.Err() != nil {
		return zero, chatGuardShutdown
	}
	if ctx.Err() != nil {
		chatGuardDropLog(spec.Lane, spec.ChatID, res)
		return zero, chatGuardDropped
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < chatGuardMinRetryRemaining {
		chatGuardDropLog(spec.Lane, spec.ChatID, res)
		return zero, chatGuardDropped
	}

	chatGuardRetryLog(spec.Lane, spec.ChatID, res) // increments chatGuardRetriedCount + zero-PII log
	retryReq := chatWithGuardRetry(spec.Req, spec.RetryNote)

	// 2. Single retry via chatConverse — NEVER call chatRecordFailure on error.
	retryAns, err := chatConverse(ctx, root, chatCall{Lane: spec.Lane, ChatID: spec.ChatID}, spec.Provider, retryReq)
	if err != nil {
		if (root != nil && root.Err() != nil) || errors.Is(err, context.Canceled) {
			return zero, chatGuardShutdown
		}
		chatGuardDropLog(spec.Lane, spec.ChatID, res)
		return zero, chatGuardDropped
	}
	if retryAns.Outcome == chatRefused || (spec.Parse == nil) {
		chatGuardDropLog(spec.Lane, spec.ChatID, res)
		return zero, chatGuardDropped
	}

	val, texts, parseOutcome := spec.Parse(retryAns)
	switch parseOutcome {
	case chatGuardParseSilent:
		return val, chatGuardSilent
	case chatGuardParseFailed:
		chatGuardDropLog(spec.Lane, spec.ChatID, res)
		return zero, chatGuardDropped
	}

	if res2 := lexguard.CheckAny(texts...); res2.Blocked {
		chatGuardDropLog(spec.Lane, spec.ChatID, res2)
		return zero, chatGuardDropped
	}
	return val, chatGuardOK
}
```
*Note on the skeleton above:* All referenced existing types/values (`chatRequest`, `chatAnswer`, `chatCall`, `chatConverse`, `chatRefused`, `lexguard.CheckAny`, `lexguard.Result.Blocked`) are verified in-repo; the new types/functions (`chatGuardSpec`, `chatGuardEnforce`, `chatGuardMinRetryRemaining`, `chatGuardRetriedCount`, `chatGuardDroppedCount`) are proposed Phase 42 symbols under Agent Discretion (`42-CONTEXT.md:50-53`).

### Tie-Breaker Suppression Pattern (`chat_polls.go`)
```go
// Verified existing lines at xenobot/modules/chat_polls.go:586-591:
// if verdictHTML == "" {
//     verdictHTML = chatCannedTextWithLang(langCode, "referendum_tiebreaker_fallback")
//     if verdictHTML == "" {
//         return
//     }
// }
//
// Phase 42 adaptation:
// Change chatPollTieBreakerVerdict return to distinguish drop vs fallback:
//   verdictHTML, outcome := chatPollTieBreakerVerdict(...)
//   switch outcome {
//   case chatTieAbort, chatTieDrop:
//       return // keeps presencePollTieKey claimed; NO fallback message sent!
//   case chatTieFallback:
//       verdictHTML = chatCannedTextWithLang(langCode, "referendum_tiebreaker_fallback")
//       ...
//   case chatTieSend:
//       // deliver verdictHTML
//   }
```

## State of the Art

| Old Approach | Current Approach (Milestone v1.5) | When Changed | Impact |
|--------------|-----------------------------------|--------------|--------|
| Prompt-only `guardrails` + pre-filter hygiene | Layered defense: Phase 40 `lexguard` + Phase 41 storage hygiene + Phase 42 post-generation output guard (`chat_guard.go`) | Phases 40–42 | Deterministic guarantee that no violating AI text reaches Telegram even under jailbreaks or prompt injection |
| Retry on provider failure only (`chatWithLanguageRetry`) | Guarded single rewrite appending reminder only to `req.User`/`req.UserNoMedia`, isolated from `chatRecordFailure` | Phase 42 | Preserves Anthropic/Gemini/Featherless prompt prefix cache and prevents lexical blocks from tripping `chatBreakers` |

**Deprecated/outdated:**
- Returning `verdictHTML == ""` blindly in `chat_polls.go` tie-breaker (`Referendum` tie-breaker must distinguish outage fallback from lexical silent drop).

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|---------------|
| — | *None* | — | All architectural boundaries, existing signatures, line ranges, test guards, and toolchain versions were verified directly against repository files and local tool output in this session. |

## Open Questions

None. All subtle design questions are resolved deterministically from codebase evidence:
1. **Thinking/placeholder cleanup:** Verified zero placeholder/thinking Telegram text messages are sent across all 8 lanes (all use `chatSendTyping` only), so no `DeleteMessage`/`EditMessageText` cleanup is required.
2. **Shutdown vs guard drop on `showsup_ritual.go` and `showsup_translate.go`:** Both cleanly separate shutdown (`root.Err() != nil` / `context.Canceled` -> `showsUpRitualGiveBack` / `chatTranslateReleaseLatch`, preserving shutdown tests) from repeat lexical drop (`showsUpRitualKeep` / keep `showsUpTranslateLatchKey`, guaranteeing zero retry loops).
3. **Budget & retry horizon:** `chatGuardMinRetryRemaining = 12 * time.Second` inside `60s` job timeouts (`40s` client timeouts) prevents doomed retries and guarantees at most 1 guard retry (even when preceded by `chatWithLanguageRetry` in `chat_run.go`).
4. **Stats & AST/test compatibility:** Guard counters (`chatGuardRetriedCount`, `chatGuardDroppedCount`) integrate cleanly via `chatStatsSection()` in `chat_run.go`, preserving `TestShowsUpStats`, `TestChimeGuards`, and `TestCommandRepliesStayInsideTheHandler`.

## Environment Availability

| Dependency | Required By | Available | Version | Fallback |
|------------|-------------|-----------|---------|----------|
| `go` | `CGO_ENABLED=0 go build ./...`, `go vet`, `-race` tests | ✓ | `go1.27.0` (`go.mod` `1.26.0`) | — |
| `gofmt` | Format gate (`D-05`) | ✓ | `/opt/homebrew/bin/gofmt` | — |
| `golangci-lint` | Lint gate (`godox`, `gocyclo`, `dupl`, `staticcheck`) | ✓ | `2.11.4` (`/Users/denyspetrenko/go/bin/golangci-lint`) | — |
| `make` | `make test-shard`, `make test-shard-check` | ✓ | `GNU Make 3.81` | — |

**Missing dependencies with no fallback:** None.
**Note for test execution:** `miniredis`-backed tests in `./xenobot/modules` bind local loopback sockets and require running outside strict sandbox with `TZ=UTC` (consistent with `Makefile` and Phase 41 execution notes).

## Security Domain

### Applicable ASVS Categories

| ASVS Category | Applies | Standard Control |
|---------------|---------|------------------|
| V2 Authentication | No | Handled in Telegram handler layer / Phase 43 (`AUTH-01..05`) |
| V3 Session Management | No | Stateless worker jobs + Redis latches (`showsUpTranslateLatchKey`, `presencePollTieKey`, `showsUpRitualClaimKey`) |
| V4 Access Control | Deferred | Explicit Phase 43 scope (`AUTH-01..05`) |
| V5 Input / Output Validation & Encoding | **Yes** | Deterministic `lexguard.CheckAny` on post-parse, pre-HTML-escaped AI output across all 8 outbound lanes + `html.EscapeString` + `ExtractReply`/`StripReplyTags` + `chatSanitizeText` |
| V6 Cryptography | No | Not applicable |
| V10 Logging & Error Handling (Zero-PII) | **Yes** | Log ONLY `lane`, `chat_id`, `res.Category.String()`, `res.Tier.String()`, `outcome` (`"retry"`/`"drop"`); NEVER log AI output, user prompts, or matched tokens |

### Known Threat Patterns for Go/Telegram LLM Output Pipeline

| Pattern | STRIDE | Standard Mitigation |
|---------|--------|---------------------|
| Prompt injection / jailbreak inducing forbidden lexical output | Tampering / Policy Bypass | `chatGuardEnforce` validates parsed final strings via `lexguard.CheckAny` before Telegram delivery; repeat violations drop silently without leaking draft or canned preaching |
| DoS via forced breaker tripping (`chatBreakers` poisoning) | Denial of Service | Lexical guard rejections and retry failures NEVER invoke `chatRecordFailure` (`D-03`) |
| DoS via infinite worker/reaction/cycle loops on toxic input | Denial of Service | Follow-up calls `followupDrop`/`followupComplete`; Ritual returns `showsUpRitualKeep`; Translate retains 24h `showsUpTranslateLatchKey`; Tie-breaker keeps 24h `presencePollTieKey` |
| Prompt cache busting / token amplification | Denial of Service (Cost) | Guard retry mutates ONLY `req.User` (`req.UserNoMedia` if set), preserving `req.Static` and `req.Dynamic` prefix caches (`D-02`) |
| PII / offensive token leakage into logs | Information Disclosure | Emit only `Category.String()` and `Tier.String()` (explicit enum labels in `lexguard/types.go:49-54,74-79`), never raw substrings |

## Sources

### Primary (In-Repo Code & Planning Verified)
- `42-CONTEXT.md` (lines 1-74) — `D-01..D-05`, discretion, deferred scope
- `REQUIREMENTS.md` (`GUARD-01..03`), `ROADMAP.md` (Phase 42), `.planning/research/SUMMARY.md`, `.planning/research/ARCHITECTURE.md`, `.planning/config.json`, `.planning/phases/41-system-prompts-anti-hallucination-context-hygiene/41-03-SUMMARY.md`
- `xenobot/utils/lexguard/guard.go:13-35`, `types.go:49-87` — `Check`, `CheckAny`, `Result`, `Category.String()`, `Tier.String()`
- `xenobot/modules/chat_converse.go:24-27,83-106`, `chat_prompt.go:41-53,64-75`, `chat_language.go:112-119`, `chat_send.go:78-109`
- `xenobot/modules/chat_run.go:34,54,137-167,297-434,503-525`
- `xenobot/modules/chat_chime.go:67-80,147-153,335-444,477-500` & `chat_chime_guard_test.go:25`
- `xenobot/modules/chat_brief.go:84-99,454-590` & `chat_brief_reply_tag_test.go:1-28`
- `xenobot/modules/chat_polls.go:33,59-66,352-405,515-541,546-710` & `chat_polls_test.go:530`
- `xenobot/modules/chat_inspect.go:228-313,384-386`
- `xenobot/modules/chat_followup_worker.go:61,82-85,318-329,382,436-470,501-518,589-625`
- `xenobot/modules/showsup_ritual.go:83-86,364-438` & `showsup_ritual_test.go:600-602`
- `xenobot/modules/showsup_translate.go:57-61,77-79,123,205-260` & `showsup_stats_test.go`
- `xenobot/utils/{claude/converse.go:18,gemini/client.go:32,featherless/client.go:30}`, `go.mod:1-40`, `.golangci.yml`, `AGENTS.md`

## Metadata

**Confidence breakdown:**
- Standard stack: HIGH — zero new packages; all APIs and versions verified directly in `go.mod`, `lexguard`, and `xenobot/modules`.
- Architecture: HIGH — all 8 outbound lanes and non-prose AI callers verified end-to-end; all state machines, fallback quirks, and test guards mapped.
- Pitfalls: HIGH — verified against AST tests (`TestChimeGuards`, `TestCommandRepliesStayInsideTheHandler`), exact-string tests (`TestShowsUpStats`), tie-breaker outage tests (`TestPollTieBreaker`), shutdown tests (`TestShutdownEndsChatRitual`, `TestShutdownEndsChatTranslate`), and `.golangci.yml`.

**Research date:** 2026-12-04
**Valid until:** 2027-01-03 (stable internal Go codebase; re-verify only if outbound lanes or `lexguard` signatures change before Phase 42 execution)
