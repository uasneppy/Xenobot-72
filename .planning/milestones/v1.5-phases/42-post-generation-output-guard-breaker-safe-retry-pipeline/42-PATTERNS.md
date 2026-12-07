# Phase 42: Post-Generation Output Guard & Breaker-Safe Retry Pipeline - Pattern Map

**Mapped:** 2026-12-04
**Files analyzed:** 18 (2 new files, 8 modified outbound lane files, 8 test suites)
**Analogs found:** 18 / 18

---

## File Classification

| New/Modified File | Role | Data Flow | Closest Analog | Match Quality |
|-------------------|------|-----------|----------------|---------------|
| `xenobot/modules/chat_guard.go` | service / guard utility | request-response + transform | `xenobot/modules/chat_language.go`, `xenobot/modules/chat_converse.go`, `xenobot/modules/chat_leak.go` | exact |
| `xenobot/modules/chat_guard_test.go` | test | request-response + AST + log audit | `xenobot/modules/chat_language_test.go`, `xenobot/modules/chat_hygiene_test.go`, `xenobot/modules/chat_brief_safety_test.go`, `xenobot/modules/chat_chime_guard_test.go` | exact |
| `xenobot/modules/chat_run.go` | service (worker pipeline) | request-response | self (`chatProcessJob`, `chatLanguageGuard`, `chatStatsSection`) | exact |
| `xenobot/modules/chat_chime.go` | service (worker pipeline) | request-response | self (`chatChimeDecide`, `chatChimeProcessJob`) | exact |
| `xenobot/modules/chat_brief.go` | service (worker pipeline) | request-response | self (`chatBriefProcessJob`, `chatBriefFinish`) | exact |
| `xenobot/modules/chat_polls.go` | service (worker + update handler) | request-response | self (`chatReferendumProcess`, `chatPollTieBreakerVerdict`, `chatHandlePollUpdate`) | exact |
| `xenobot/modules/chat_inspect.go` | service (worker pipeline) | request-response | self (`chatInspectProcess`, `chatInspectSendVerdict`) | exact |
| `xenobot/modules/chat_followup_worker.go` | service (batch worker) | batch + request-response | self (`followupRun.ask`, `followupRun.finish`) | exact |
| `xenobot/modules/showsup_ritual.go` | service (batch worker) | batch + request-response | self (`chatRitualRun`, `chatRitualProcessTask`) | exact |
| `xenobot/modules/showsup_translate.go` | service (worker pipeline) | request-response | self (`chatTranslateProcessTask`) | exact |
| `xenobot/modules/chat_language_test.go` | test | request-response | self (`TestChatLanguageRetry`) | exact |
| `xenobot/modules/chat_chime_test.go` | test | request-response | self (`newChimeEnv`, `wantQuiet`) | exact |
| `xenobot/modules/chat_brief_test.go` | test | request-response | self (`newChatEnv`, `briefCommand`) + `chat_brief_safety_test.go` | exact |
| `xenobot/modules/chat_polls_test.go` | test | request-response | self (`newChatPollEnv`, `TestPollTieBreaker`) | exact |
| `xenobot/modules/chat_inspect_test.go` | test | request-response | self (`newChatInspectEnv`) | exact |
| `xenobot/modules/chat_followup_worker_test.go` | test | batch + request-response | self (`newFollowupEnv`, `followupSeed`) | exact |
| `xenobot/modules/showsup_ritual_test.go` | test | batch + request-response | self (`newShowsUpRitualEnv`) | exact |
| `xenobot/modules/showsup_translate_test.go` | test | request-response | self (`newShowsUpTranslateEnv`, `showsUpTranslateReact`) | exact |

> **Scope note (Phase 41 already complete):** `chat_memory.go` (`chatMemoryAcceptNotes`, `chatMemoryNotesFor`) and `chat_lore.go` (`chatLoreAcceptItems`, `chatLoreFor`) do not deliver to Telegram and already enforce `lexguard.Check` in Phase 41 (`chat_hygiene_test.go`). Phase 42 covers the 8 outbound Telegram lanes listed in `42-CONTEXT.md` D-01.

---

## Pattern Assignments

### `xenobot/modules/chat_guard.go` (service / guard utility, request-response + transform)

**Analogs:**
- `xenobot/modules/chat_language.go` (prompt-cache-preserving `req.User` + `req.UserNoMedia` copy-mutation)
- `xenobot/modules/chat_converse.go` (`root.Err() == nil` retry gate, `chatCall`, `chatLogCall` zero-PII fields)
- `xenobot/modules/chat_leak.go` (post-parse output guard rationale and package-level organization)
- `xenobot/modules/chat_run.go` (`atomic.Int64` `chat*Count` counters and `chat*StatsSection()` formatting)
- `xenobot/utils/lexguard/guard.go` & `types.go` (`lexguard.Check`, `lexguard.CheckAny`, `Result{Blocked, Category, Tier}`)

**Imports pattern** (modeled on `chat_converse.go:3-17` and `chat_followup_worker.go:3-24`):
```go
package modules

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)
```

**Atomic counters & stats section pattern** (copy from `xenobot/modules/chat_run.go:151-167`, `chat_brief.go:84-99`):
```go
// The in-memory counters, per replica, for the developer /stats.
var (
	chatAnsweredCount atomic.Int64
	chatRefusedCount  atomic.Int64
	chatFailedCount   atomic.Int64
	chatShedCount     atomic.Int64
	chatCappedCount   atomic.Int64
)
```
Follow the exact `chatGuard*Count atomic.Int64` naming (e.g., `chatGuardCheckedCount`, `chatGuardRetriedCount`, `chatGuardRecoveredCount`, `chatGuardDroppedCount`) and append `chatGuardStatsSection()` inside `chatStatsSection()` right after `followupStatsSection()` (`chat_run.go:166`) — NEVER inside `chatShowsUpStatsSection()`, because `TestShowsUpStats` (`showsup_stats_test.go:32-47,61`) asserts exact body equality on `chatShowsUpStatsSection` and checks that `<b>Follow-ups:</b>` precedes the Shows Up section.

**Retry budget & request-mutation pattern** (copy from `xenobot/modules/chat_language.go:25,103-119` and `chat_run.go:34,49-54`):
```go
// chatLanguageRetryNote is the stronger instruction a retry ends with.
func chatLanguageRetryNote(language string) string {
	return "Your previous draft was not written in " + chatprompt.Clean(language, 60) +
		". Write the reply again entirely in " + chatprompt.Clean(language, 60) +
		"; keep only names and terms that stay as they are in their original script. " + chatprompt.ReplyNote
}

// chatWithLanguageRetry returns the request with the stronger language instruction as its last text,
// in the media-free prompt too.
func chatWithLanguageRetry(req chatRequest, language string) chatRequest {
	note := "\n\n" + chatLanguageRetryNote(language)
	req.User += note
	if req.UserNoMedia != "" {
		req.UserNoMedia += note
	}
	return req
}
```
Adapt for `chat_guard.go`:
- Take `req chatRequest` by value so the caller's original request is never mutated and `req.Static` / `req.Dynamic` remain 100% byte-identical (preserving Anthropic `ephemeral`, Gemini 4 implicit, and Featherless KV prefix caches).
- Mutate **both** `req.User` AND `if req.UserNoMedia != "" { req.UserNoMedia += note }` (so Featherless/Gemini media-reject fallback inside `chatConverse` keeps the guard reminder).
- **Plain-text vs JSON format suffix distinction:** Plain-text lanes (`conversation`, `brief`, `tiebreak`, `followup`, `ritual`, `translate`) end `req.User` with `chatprompt.ReplyNote` (`<reply>...</reply>`). JSON lanes (`chime`, `referendum`, `inspect`) do NOT use `<reply>` tags (`ParseChimeJSON`, `ParseReferendumJSON`, `ParseInspectJSON` expect raw JSON `{...}` — see `chatprompt/chime.go:159`, `chatprompt/toys.go:110,265`). Either include a `plainReply bool` / format hint parameter or keep the lexical reminder itself format-neutral and finish with `chatprompt.ReplyNote` only for plain-text lanes (or `"Keep the exact required output format."` for JSON lanes).
- **Zero literal forbidden tokens in the retry reminder:** Mirror `chatprompt/guardrails.go:3-5` (`CompactLexiconRule`) — pure ASCII/UTF-8 policy wording with zero forbidden trigger words so `lexguard.Check(note).Blocked == false`.
- **Deadline & shutdown gate variable:** Mirror `chatCooldown`/`chatStopWait` (`chat_run.go:49-54`) with a package variable like `var chatGuardMinRetryBudget = 12 * time.Second` (so unit tests can verify both the normal retry path inside the 60s `chatJobTimeout` and the skipped-retry drop path when `ctx` has `< chatGuardMinRetryBudget` left!).

**Shutdown & retry execution pattern** (copy from `xenobot/modules/chat_converse.go:86-95` and `chat_run.go:360-366`):
```go
if err != nil && root.Err() == nil && len(req.Attachments) > 0 && chatMediaRejected(provider, req, err) {
```
```go
	answer, err := chatConverse(ctx, root, chatCall{Lane: "conversation", ChatID: job.chatID}, job.provider, request)
	if err != nil {
		if root.Err() != nil || errors.Is(err, context.Canceled) {
			// Shutdown: neither a failure nor a success, and nothing is said.
			chatShedCount.Add(1)
			return
		}
```
Design a shared generic helper in `chat_guard.go` (e.g., `chatGuardRun[T any]`) parameterized by:
- `ctx, root context.Context`
- `call chatCall` (`Lane`, `ChatID`)
- `provider string`
- `req chatRequest`
- `initial T` (already parsed/sanitized value from the 1st `chatConverse` call)
- `texts func(T) []string` (or `check func(T) lexguard.Result`, e.g. `lexguard.Check` for single strings or `lexguard.CheckAny` for `ReferendumDraft`)
- `parse func(chatAnswer) (T, bool)` (lane-specific post-`chatConverse` parser/sanitizer, called only on retry!)
- `formatNote` / `plainReply bool`

Returning `(result T, tokens struct{ In, Out int }, outcome chatGuardOutcome)` where `outcome` distinguishes:
- `chatGuardClean` (1st output passed `lexguard` -> 0 extra provider calls)
- `chatGuardRetriedClean` (1st output blocked, 1 silent retry succeeded & passed -> use retry's parsed `T` + add token counts)
- `chatGuardDropped` (repeat violation, failed/refused/unparsable retry, or retry skipped because `ctx` deadline/cancelled)
- `chatGuardShutdown` (`root.Err() != nil` cancelled during retry -> caller sheds/releases latch/claim like any other `StopChat` cancel!)

> **Critical difference from `chat_language.go`:** In `chat_run.go:399-405`, a failed language retry falls back to the first answer. In `chat_guard.go`, any failed, refused, unparsable, deadline-skipped, or still-violating retry MUST return `chatGuardDropped` (never returning the violating first output) and MUST NEVER call `chatRecordFailure`.

**Zero-PII logging pattern** (copy from `xenobot/modules/chat_converse.go:112-116,134` and `xenobot/utils/lexguard/types.go:49,74,83-87`):
```go
	fields := log.Fields{
		"chat_id": call.ChatID, "lane": call.Lane, "provider": provider, "model": chatModelName(provider),
		"duration_ms": took.Milliseconds(),
	}
```
For `chat_guard.go`:
```go
log.WithFields(log.Fields{
	"lane":     call.Lane,
	"chat_id":  call.ChatID,
	"category": res.Category.String(),
	"tier":     res.Tier.String(),
	"outcome":  outcome, // "retry" | "recovered" | "drop" | "shutdown"
}).Debug("[Chat] lexical output guard")
```
NEVER log `answer.Text`, `req.User`, `userID` names, or matched substrings (D-05).

---

### `xenobot/modules/chat_guard_test.go` (test, request-response + AST + log audit)

**Analogs:**
- `xenobot/modules/chat_language_test.go` (`//go:build testtools`, unit + `newChatEnv` retry tests, `chatSwap`)
- `xenobot/modules/chat_hygiene_test.go` (`//go:build testtools`, `lexguard` obfuscated inputs, zero breaker impact, zero-PII log check)
- `xenobot/modules/chat_brief_safety_test.go` (`mreqLogCapture(t)` + `mreqLogLines(hook)` debug log sweep)
- `xenobot/modules/presence_react_api_test.go` (`assertChatBreakersClean(t)`)
- `xenobot/modules/chat_chime_guard_test.go` (AST invariant test on `chat_guard.go`)

**Build tag & test signature header** (mandatory for `scripts/test_shard.sh:20` & `make test-shard-check`):
```go
//go:build testtools

package modules
```
Every top-level test function MUST be a single line matching `^func Test[A-Za-z0-9_]*\([A-Za-z0-9_]+ \*testing\.T\)`.

**Zero-PII log assertion pattern** (copy from `xenobot/modules/chat_brief_safety_test.go:32-115` and `memberreq_lookup_budget_test.go:299-323`):
```go
	hook := mreqLogCapture(t)
	...
	lines := mreqLogLines(hook)
	for _, line := range lines {
		for _, value := range []string{secretText, secretName, secretReply} {
			if strings.Contains(line, value) {
				t.Fatalf("a log line carries %q: %s", value, line)
			}
		}
	}
```
(`mreqLogCapture` uses `logrustest.NewGlobal()`, which is mutex-safe under `-race` across worker goroutines, unlike an unguarded slice append.)

**Breaker cleanliness assertion pattern** (copy from `xenobot/modules/presence_react_api_test.go:52-63`):
```go
func assertChatBreakersClean(t *testing.T) {
	t.Helper()
	for provider, br := range chatBreakers {
		br.mu.Lock()
		groups := len(br.groups)
		till := br.providerTill
		br.mu.Unlock()
		if groups != 0 || !till.IsZero() {
			t.Errorf("chatBreakers[%s] poisoned: groups=%d providerTill=%v", provider, groups, till)
		}
	}
}
```

**Static AST guard pattern** (copy from `xenobot/modules/chat_chime_guard_test.go:19-65`):
Optional but high-value test in `chat_guard_test.go`: parse `chat_guard.go` with `go/parser` + `ast.Inspect` and assert `chatRecordFailure`, `chatSayGated`, `SendMessage*`, `SendPoll*`, and `go` statements (`*ast.GoStmt`) never appear inside `chat_guard.go`.

---

### `xenobot/modules/chat_run.go` (service, request-response)

**Analog:** `xenobot/modules/chat_run.go` lines 360-434 (`chatProcessJob` + `chatLanguageGuard` retry) and lines 152-167 (`chatStatsSection`)

**Current pipeline around insertion point** (`chat_run.go:391-434`):
```go
	text := chatFilterReply(answer.Text)
	if text != "" && chatLanguageGuard && chatScriptMismatch(languageCode, text) && !chatExplicitLanguageRequest(job.turn.Text) {
		replyLanguage := chatprompt.ReplyLanguageName(languageCode, languageOwn)
		log.WithFields(fields).Debug("[Chat] the reply was in the wrong script for the group's language, retrying once")
		retry, retryErr := chatConverse(ctx, root, chatCall{Lane: "conversation", ChatID: job.chatID}, job.provider, chatWithLanguageRetry(request, replyLanguage))
		if retryErr == nil && retry.Outcome != chatRefused {
			if retried := chatFilterReply(retry.Text); retried != "" {
				text = retried
				answer.InputTokens += retry.InputTokens
				answer.OutputTokens += retry.OutputTokens
			}
		}
	}
	if text == "" {
		chatFailedCount.Add(1)
		chatSayGated(ctx, job.bot, client, job, chatSaidMalfunction, "chat_reply_malfunction", chatMalfunctionGate)
		return
	}
	sent, err := chatSendReply(ctx, job.bot, job, text)
```

**Exact wiring & pitfalls:**
1. **Language-retry coordination (`D-02`):** If `chatLanguageGuard` triggered and performed a language retry (`langReq := chatWithLanguageRetry(request, replyLanguage)`), pass `langReq` (not the un-annotated `request`) into `chat_guard` so any subsequent lexical retry keeps the language instruction intact AND operates inside the remaining `ctx` deadline (`time.Until(deadline) >= chatGuardMinRetryBudget`). Also ensure `chatFilterReply` (which calls `chatStripReasoning` + `chatSanitizeText` + `chatReplyMaxRunes`) runs inside `chat_guard`'s `parse` callback on retry!
2. **Early return BEFORE line 407 (`if text == ""`)!** Returning `text == ""` from the guard without handling `dropped` first would fall into lines 407-411 and send `chat_reply_malfunction` (violating D-02: zero Telegram message, zero fallback text). Return immediately on `chatGuardDropped` / `chatGuardShutdown`:
   - On `chatGuardShutdown`: `chatShedCount.Add(1); return`
   - On `chatGuardDropped`: `return` (guard already incremented `chatGuardDroppedCount`; do NOT increment `chatFailedCount`, do NOT call `chatRecordFailure`, do NOT call `chatSendReply`, `chatRecordExchange`, or `chatMemoryOfferHook`).
3. **Stats integration:** Append `chatGuardStatsSection()` to `chatStatsSection()` (`chat_run.go:162-167`).

**Test analog:** `xenobot/modules/chat_language_test.go:111-161` (`newChatEnv(t)`, `env.provider.script(...)`, `env.deliver(...)`, `env.sends()`, `env.provider.calls()`), plus `assertChatBreakersClean(t)`, `env.rc` / `chatReadHistoryWithIDs` check (no exchange recorded), and `chatMemoryNotesFor` (no memory update queued).

---

### `xenobot/modules/chat_chime.go` (service, request-response)

**Analog:** `xenobot/modules/chat_chime.go` lines 335-444 (`chatChimeDecide` & `chatChimeProcessJob`)

**Current pipeline around insertion point** (`chat_chime.go:348-378`):
```go
	answer, err := chatConverse(ctx, root, chatCall{Lane: "chime", ChatID: job.chatID}, job.provider, request)
	if err != nil {
		if root.Err() != nil || errors.Is(err, context.Canceled) {
			return "", answer, chimeShedBecause("shutdown")
		}
		return "", answer, chimeShedBecause("provider error: " + chatErrorClass(err))
	}
	if answer.Outcome == chatRefused {
		return "", answer, chimeShedBecause("refused")
	}
	parsed, status := chatprompt.ParseChimeJSON(answer.Text)
	switch {
	case status == chatprompt.ChimeParseError:
		return "", answer, chimeShedBecause("unreadable answer")
	case status == chatprompt.ChimeParseSilent || parsed.Score < profile.scoreBar:
		return "", answer, chimeVerdict{end: chimeSilent}
	}
	text := chatFilterReplyMax(parsed.Say, chatprompt.ChimeMaxRunes)
	if text == "" {
		return "", answer, chimeShedBecause("blank after filtering")
	}
```

**Exact wiring & pitfalls:**
1. **Hook inside `chatChimeDecide`** right after line 368 (when `status == ChimeParseSay`, `parsed.Score >= profile.scoreBar`, and `text != ""`) and BEFORE `chimeThreadNewestIs` (line 369) and `chimeCapReached` (line 374) and `chatSendTyping` (line 418 — never type before a drop!).
2. **JSON parse on retry:** Re-run `ParseChimeJSON(retry.Text)` + `status == chatprompt.ChimeParseSay && parsed.Score >= profile.scoreBar` + `chatFilterReplyMax(parsed.Say, chatprompt.ChimeMaxRunes)` in the retry parser callback! Do NOT append `<reply>` `ReplyNote` (chime uses JSON `{"score":...,"say":...}`).
3. **Cooldown & AST-guard invariants:** Returning `chimeShedBecause("lexical guard")` (or `chimeVerdict{end: chimeSilent}`) from `chatChimeDecide` triggers `chatChimeProcessJob`'s `defer` (`chat_chime.go:390-395`) which calls `chatChimeRelease(client, job)` (releasing both chat & user cooldowns for messages, or chat cooldown for questions) and never calls `chimeCountSent` or `chatRecordExchange`. Keep `chat_chime.go` free of `chatRecordFailure` and `chatSayGated` (`TestChimeGuards` in `chat_chime_guard_test.go:25`).

**Test analog:** `xenobot/modules/chat_chime_test.go:38-115` (`newChimeEnv(t, presence.ChimeModeSometimes)`, `env.wantQuiet(alice.Id, ...)`, `env.cooldownsHeld(alice.Id)`, `env.dayCount()`).

---

### `xenobot/modules/chat_brief.go` (service, request-response)

**Analog:** `xenobot/modules/chat_brief.go` lines 529-590 (`chatBriefProcessJob` & `chatBriefFinish`)

**Current pipeline around insertion point** (`chat_brief.go:529-576`):
```go
	request := chatBriefRequest(job.kind, stretch, job.chatTitle, language, date)

	answer, err := chatConverse(ctx, root, chatCall{Lane: "brief", ChatID: job.chatID}, job.provider, request)
	...
	breaker.clear(job.chatID)
	chatBriefFinish(ctx, job, client, stretch, answer)
}

func chatBriefFinish(ctx context.Context, job chatBriefJob, client *redis.Client, stretch []chatLogEntry, answer chatAnswer) {
	chat := job.asChat()
	if answer.Outcome == chatRefused {
		...
		return
	}
	text := chatSanitizeText(answer.Text)
	if text != "" && answer.Outcome == chatTruncated {
		text += "…"
	}
	parts := chatBriefParts(text, chatBriefPartUnits)
	if len(parts) == 0 { ... }
	for i := range parts {
		parts[i] = html.EscapeString(parts[i])
	}
```

**Exact wiring & pitfalls:**
1. **Covers all 4 brief entrypoints:** `/unrollshort`, `/unrolllong`, `/judge` (group / PM / Staff Group), AND `✍` PM brief (`presence_reactions.go:622` enqueues `chatBriefJob{silentPM: true}` into the same `chatBriefProcessJob`).
2. **Thread `root` & `request`:** Pass `(ctx, root, job, client, stretch, request, answer)` into `chatBriefFinish` (or guard `text` inside `chatBriefProcessJob` before calling `chatBriefFinish`; `chatBriefFinish` has no external callers outside `chat_brief.go:545`).
3. **Check BEFORE `html.EscapeString` and `chatBriefFrame`:** Extract `text := chatSanitizeText(answer.Text)` (+ `"…"` if `chatTruncated`), validate `lexguard.Check(text)` BEFORE `chatBriefParts` / `html.EscapeString` / `chatBriefFrame` / `chatBriefMessages` so HTML escaping (`&lt;`, `&amp;`) never alters normalization and trusted i18n headers/notices are never checked unnecessarily.
4. **Silent drop BEFORE `len(parts) == 0`:** On `chatGuardDropped` or `chatGuardShutdown`, `return` silently — do NOT fall through to `chatSayGated(..., "brief_malfunction")` (lines 566-570), do NOT deliver to group, PM, or Staff Group, and do NOT send `brief_note_pm` / `judge_note_staff`. Note `chatBriefRequest` ends with `chatprompt.ReplyNote` (plain-text lane).

**Test analog:** `xenobot/modules/chat_brief_test.go:24-114` (`newChatEnv(t)`, `chatLogTurnOn(t, env)`, `env.briefCommand`, `briefTalk`), `xenobot/modules/chat_brief_judge_test.go:24-83` (`env.judge`, `judgeLinkStaff`, `env.sendsTo`), and `xenobot/modules/chat_brief_safety_test.go:32-115` (`mreqLogCapture`).

---

### `xenobot/modules/chat_polls.go` (service, request-response — 2 sub-lanes)

**Analog:** `xenobot/modules/chat_polls.go` lines 352-405 (`chatReferendumProcess`), 515-541 (`chatSanitizeReferendumDraft`), 564-598 (`chatHandlePollUpdate`), and 674-710 (`chatPollTieBreakerVerdict`)

**Sub-lane A: `/referendum` (`chatReferendumProcess:374-405`):**
```go
	draft, ok := chatprompt.ParseReferendumJSON(answer.Text)
	if !ok {
		chatToyFailedCount.Add(1)
		chatSayGated(ctx, job.bot, client, job.asChat(), chatReferendumSaidMalfunction, "referendum_malfunction", chatMalfunctionGate)
		return
	}
	sanitized, ok := chatSanitizeReferendumDraft(draft)
	if !ok {
		chatToyFailedCount.Add(1)
		chatSayGated(ctx, job.bot, client, job.asChat(), chatReferendumSaidMalfunction, "referendum_malfunction", chatMalfunctionGate)
		return
	}

	chatReferendumSendPoll(ctx, root, client, job, langCode, sanitized)
```
1. **Multi-field `lexguard.CheckAny` check (D-01):** Validate `sanitized.Question` AND **every** element of `sanitized.Options` together via `lexguard.CheckAny(append([]string{sanitized.Question}, sanitized.Options...)...)` right after `chatSanitizeReferendumDraft` (line 402) and BEFORE `chatReferendumSendPoll` (line 404).
2. **JSON retry:** Re-parse with `chatprompt.ParseReferendumJSON(retry.Text)` and `chatSanitizeReferendumDraft` (no `<reply>` `ReplyNote` — JSON object `{"question":"...","options":["...","..."]}`).
3. **Silent drop:** On `chatGuardDropped` / `chatGuardShutdown`, `return` silently — do NOT send `referendum_malfunction`, do NOT call `SendPollWithContext`, do NOT write `presencePollKey` to Redis, and do NOT call `chatRecordFailure`.

**Sub-lane B: Poll Tie-Breaker (`chatHandlePollUpdate:582-598` & `chatPollTieBreakerVerdict:674-710`):**
```go
	verdictHTML, aborted := chatPollTieBreakerVerdict(runCtx, meta, p, tiedOptions, maxVotes, langCode)
	if aborted || runCtx.Err() != nil || chatContext().Err() != nil {
		return
	}
	if verdictHTML == "" {
		verdictHTML = chatCannedTextWithLang(langCode, "referendum_tiebreaker_fallback")
		if verdictHTML == "" {
			return
		}
	}
```
```go
	cleaned := chatFilterReply(chatprompt.ParseTieBreakerText(answer.Text))
	if cleaned == "" {
		return "", false
	}
	return html.EscapeString(cleaned), false
```
1. **CRITICAL D-02 trap in `chatHandlePollUpdate`:** Returning `"", false` triggers `referendum_tiebreaker_fallback` (`"Deadlock recorded."`)! On a lexical guard drop, `chatPollTieBreakerVerdict` MUST return `"", true` (`aborted = true` — or a separate `dropped` flag) so `chatHandlePollUpdate` returns immediately with **zero Telegram message** (no fallback text!).
2. **Check before `html.EscapeString`:** Guard `cleaned` (after `chatFilterReply(chatprompt.ParseTieBreakerText(answer.Text))`) BEFORE `html.EscapeString(cleaned)`. `TieBreakerUser` uses `chatprompt.ReplyNote` (plain-text lane).
3. **Latch cleanliness:** `chatPollClaimTie` (`presencePollTieKey(pollID)`, 24h TTL) stays taken so duplicate `Update.Poll` deliveries never loop. `chatPollTieBreakerVerdict` already never calls `chatRecordFailure`.

**Test analog:** `xenobot/modules/chat_polls_test.go:62-140` (`newChatPollEnv`), lines 411-426 (`assertChatBreakersClean`), lines 535-685 (`TestPollTieBreaker`, `seedPollMeta`).

---

### `xenobot/modules/chat_inspect.go` (service, request-response)

**Analog:** `xenobot/modules/chat_inspect.go` lines 228-313 (`chatInspectProcess`)

**Current pipeline around insertion point** (`chat_inspect.go:274-313`):
```go
	answer, err := chatConverse(ctx, root, chatCall{Lane: "inspect", ChatID: job.chatID}, job.provider, req)
	...
	chatBreaker(job.provider).clear(job.chatID)

	if answer.TextOnly { ... return }
	if answer.Outcome == chatRefused { ... return }
	parsed, ok := chatprompt.ParseInspectJSON(answer.Text, palette)
	if !ok { ... return }
	verdict := chatCutRunes(chatSanitizeText(parsed.Verdict), chatprompt.InspectVerdictMaxRunes)
	if verdict == "" { ... return }

	chatInspectSendVerdict(ctx, root, job, parsed, verdict)
```

**Exact wiring & pitfalls:**
1. **Struct carrying `verdict` + `parsed`:** Keep `parsed` (`Emoji`, `EmojiValid`) paired with sanitized `verdict` inside the guard loop so if a retry cleans `verdict`, `chatInspectSendVerdict` receives the retry's `parsed.Emoji` / `parsed.EmojiValid` (and checks `!retry.TextOnly` so a vision-stripped retry never posts a fabricated verdict!).
2. **JSON retry preserving attachments:** Keep `req.Attachments` intact (no `<reply>` `ReplyNote` — JSON `{"verdict":"...","emoji":"..."}`).
3. **Silent drop before `chatInspectSendVerdict`:** On drop, `return` without sending `inspect_malfunction`, without calling `SendMessageWithContext`, without calling `presenceSetReaction`, and without calling `chatRecordFailure`.

**Test analog:** `xenobot/modules/chat_inspect_test.go:64-149` (`newChatInspectEnv`), lines 461-482 (`assertChatBreakersClean`), lines 485-505.

---

### `xenobot/modules/chat_followup_worker.go` (service / batch worker, batch + request-response)

**Analog:** `xenobot/modules/chat_followup_worker.go` lines 501-518 (`followupRun.ask`), 526-558 (`followupRun.deliver`), 589-625 (`followupRun.finish`)

**Current pipeline around insertion point** (`chat_followup_worker.go:501-518`):
```go
func (r *followupRun) ask() (string, followupVerdict) {
	answer, err := chatConverse(r.ctx, r.root, chatCall{Lane: "followup", ChatID: r.row.ChatID}, r.conv.Provider, r.request())
	if err != nil {
		if r.root.Err() != nil {
			return "", r.shutdown()
		}
		log.WithFields(r.fields()).Debugf("[Followup] the provider failed: %s", chatErrorClass(err))
		return "", followupVerdict{end: followupRetry, gapBack: true, why: "provider error"}
	}
	if answer.Outcome == chatRefused {
		return "", followupVerdict{end: followupRetry, gapBack: true, why: "refused"}
	}
	text := chatFilterReplyMax(answer.Text, chatprompt.ChimeMaxRunes)
	if text == "" {
		return "", followupVerdict{end: followupDrop, gapBack: true, why: "nothing to say"}
	}
	return text, followupVerdict{}
}
```

**Exact wiring & pitfalls (`D-04`):**
1. **Guard inside `r.ask()` BEFORE returning to `r.deliver()` (`followupTake`):** Keeping the guard inside `r.ask()` means `r.taken` is still `false` when `r.finish(v)` runs (`chat_followup_worker.go:589-625`).
2. **State cleanliness on drop:** Returning `followupVerdict{end: followupDrop, gapBack: true, why: "lexical guard"}` causes `r.finish` to:
   - Delete `presenceFollowupGapKey(r.row.ChatID)` (`v.gapBack && r.gapTaken` at lines 595-599 — frees the 30-min gap because nothing was posted).
   - Call `followupComplete(record, r.row.ID, r.token)` (`!r.taken` at lines 602-606 — deletes the claimed `chat_followups` row cleanly with zero dangling claims and zero infinite retry loops, unlike `followupRetry`!).
   - Increment `followupDroppedCount.Add(1)`.
3. **Shutdown distinction:** If `r.root.Err() != nil` during the guard retry, return `r.shutdown()` (`followupDefer`, keeping row due after restart); if the guard retry fails/refuses/repeats violation or `r.ctx` deadline expires without `r.root.Err()`, return `followupDrop` with `gapBack: true`.
4. **Plain-text lane:** `r.request()` ends with `chatprompt.ReplyNote`. Note `r.ask()` already never calls `chatRecordFailure`.

**Test analog:** `xenobot/modules/chat_followup_worker_test.go:125-180` (`newFollowupEnv`, `followupSeed`), lines 425-540, and `chat_hygiene_test.go:201-246` (`env.wantGone`, `env.wantNoSend`, `env.gapKeyExists`).

---

### `xenobot/modules/showsup_ritual.go` (service / batch worker, batch + request-response)

**Analog:** `xenobot/modules/showsup_ritual.go` lines 364-438 (`chatRitualProcessTask` & `chatRitualRun`)

**Current pipeline around insertion point** (`showsup_ritual.go:373-382` & `420-438`):
```go
	end, why := chatRitualRun(ctx, root, client, task)
	fields := log.Fields{"chat_id": task.chatID}
	if end == showsUpRitualGiveBack {
		record, cancelRecord := showsUpRecordContext(ctx)
		defer cancelRecord()
		if err := client.Del(record, showsUpRitualClaimKey(task.chatID, task.kind, task.day)).Err(); err != nil {
			log.WithFields(fields).Debugf("[Chat] the ritual claim could not be given back: %s", chatRedisErrClass(err))
		}
	}
```
```go
	answer, err := chatConverse(ctx, root, chatCall{Lane: chatRitualLane, ChatID: task.chatID}, provider, chatRitualRequest(ctx, task))
	if err != nil { ... }
	text := ""
	if answer.Outcome != chatRefused {
		text = chatFilterReplyMax(answer.Text, chatprompt.RitualMaxRunes)
	}
	if text == "" {
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "no line"
	}
	return chatRitualSend(ctx, root, client, task, text)
```

**Exact wiring & pitfalls (`D-04`):**
1. **Signature preservation:** Keep `func chatRitualRun(ctx, root context.Context, client *redis.Client, task chatRitualTask) (showsUpRitualEnd, string)` unchanged because `showsup_ritual_test.go:408` calls `chatRitualRun` directly!
2. **Claim & retry-loop cleanliness (`D-04`):** Look carefully at `showsUpRitualGiveBack` vs `showsUpRitualKeep`:
   - `showsUpRitualKeep` keeps `showsUpRitualClaimKey(task.chatID, task.kind, task.day)` set (`36h` TTL), stopping the 1-minute ticker from re-enqueueing that day's ritual in the remaining 15-min window (zero extra ticks, zero extra budget spend — note `chatRitualChatHourlyBudget = 2`, whereas `showsUpRitualMaxTries = 3`!).
   - By contrast, `showsUpRitualGiveBack` deletes the claim key so the next 1-minute tick retries up to `showsUpRitualMaxTries` (3) times before `tries > 3` returns `showsUpRitualKeep` (and each try consumes `chatRitualChatHourlyBudget`).
   - Returning `showsUpRitualKeep` on a post-retry lexical drop (while returning `showsUpRitualGiveBack` ONLY on `root.Err() != nil` shutdown, matching line 424) prevents repeated ticks from burning the 2/hr ritual budget after `chat_guard` already spent 1 retry; `defer showsUpRitualUnqueue(task.key())` in `chatRitualWorker` (`showsup_ritual.go:317`) always clears the in-memory queued set.
3. **Plain-text lane & counters:** `chatRitualRequest` ends with `chatprompt.ReplyNote`. Use `showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")` on drop (or skipped on shutdown), and note `chatRitualRun` never calls `chatRecordFailure`.

**Test analog:** `xenobot/modules/showsup_ritual_test.go:38-132` (`newShowsUpRitualEnv`, `env.heard()`, `env.cycle()`, `env.lines()`, `env.claimKey`, `env.tries`), lines 340-415.

---

### `xenobot/modules/showsup_translate.go` (service, request-response)

**Analog:** `xenobot/modules/showsup_translate.go` lines 146-155 (`chatTranslateReleaseLatch`), 205-260 (`chatTranslateProcessTask`)

**Current pipeline around insertion point** (`showsup_translate.go:235-260`):
```go
	answer, err := chatConverse(ctx, root, chatCall{Lane: chatTranslateLane, ChatID: task.chatID}, task.provider, req)
	if err != nil {
		if root.Err() != nil || ctx.Err() != nil {
			showsUpCount(&chatTranslateShedCount, "translate", "shed")
		} else {
			showsUpCount(&chatTranslateFailedCount, "translate", "failed")
			log.WithFields(fields).Debugf("[Chat] the translation failed: %s", chatErrorClass(err))
		}
		chatTranslateReleaseLatch(client, task)
		return
	}
	if answer.Outcome == chatRefused {
		showsUpCount(&chatTranslateFailedCount, "translate", "failed")
		return
	}
	translated, same := chatprompt.ParseTranslate(answer.Text)
	if same {
		showsUpCount(&chatTranslateSameCount, "translate", "same")
		return
	}
	if translated = chatFilterReplyMax(translated, chatprompt.TranslateMaxRunes); translated == "" {
		showsUpCount(&chatTranslateFailedCount, "translate", "failed")
		return
	}
	chatTranslateSend(ctx, client, task, language, translated)
```

**Exact wiring & pitfalls (`D-04`):**
1. **Guard ONLY `!same && translated != ""`:** Run `chat_guard` after line 255 and BEFORE `chatTranslateSend` (line 259). If the retry returns `SAME` (`ParseTranslate`), treat it as `same` (`chatTranslateSameCount`, keep latch, return).
2. **24h Latch cleanliness (`D-04`):** Look at `chatTranslateProcessTask:246-258` and `showsup_translate_test.go:147-165`: `SAME`, `chatRefused`, and blank answers intentionally **KEEP** `showsUpTranslateLatchKey` (`24h` TTL) so reacting `🤓` again on the same toxic source message does not spin or hammer the provider. On a lexical guard drop, do **NOT** call `chatTranslateReleaseLatch(client, task)` (keep the 24h latch clean, increment `chatTranslateFailedCount` via `showsUpCount(&chatTranslateFailedCount, "translate", "failed")`, and return).
3. **Shutdown exception:** ONLY if `root.Err() != nil` cancelled the guard retry (`chatGuardShutdown`), increment `chatTranslateShedCount` and call `chatTranslateReleaseLatch(client, task)` (matching lines 237-244 and `TestShutdownEndsChatTranslate` in `showsup_translate_test.go:325-361`).
4. **Plain-text lane & breaker isolation:** `chatprompt.TranslateUser` ends with `chatprompt.ReplyNote`. `showsup_translate.go:24` never calls `chatRecordFailure`.

**Test analog:** `xenobot/modules/showsup_translate_test.go:40-95` (`newShowsUpTranslateEnv`, `showsUpTranslateSeed`, `showsUpTranslateReact`), lines 147-188 (latch kept vs released + breaker check), lines 325-361 (shutdown).

---

## Shared Patterns

### 1. Zero-PII Observability & `atomic.Int64` Counters
**Sources:** `xenobot/modules/chat_converse.go:112-151`, `xenobot/modules/chat_run.go:151-167`, `xenobot/utils/lexguard/types.go:49-87`
**Apply to:** `chat_guard.go`, `chat_run.go`, `chat_guard_test.go`
- Counters use package-level `atomic.Int64` variables named `chatGuard*Count` and render numbers only inside `chatStatsSection()`.
- Log lines use `log.WithFields(log.Fields{...}).Debug(...)` carrying ONLY scalar metadata: `"lane"`, `"chat_id"`, `"category"` (`res.Category.String()`), `"tier"` (`res.Tier.String()`), and `"outcome"`. Never log generated AI text, user prompts, display names, or matched substrings.
- Verify in tests with `mreqLogCapture(t)` + `mreqLogLines(hook)` (`memberreq_lookup_budget_test.go:299-323`) asserting sentinel forbidden words/prompts never appear in captured debug logs.

### 2. Circuit-Breaker Isolation
**Sources:** `xenobot/modules/chat_converse.go:29-35`, `xenobot/modules/chat_run.go:372,503-525`, `xenobot/modules/presence_react_api_test.go:52-63`
**Apply to:** `chat_guard.go` and all 8 modified lanes
- Lexical violations, retry errors inside `chat_guard`, and silent drops are content-policy rejections, NOT provider outages: `chat_guard.go` MUST NEVER call `chatRecordFailure` and MUST NEVER mutate `chatBreakers`.
- Notice in `chat_run.go`, `chat_brief.go`, `chat_polls.go`, `chat_inspect.go`, the initial `chatConverse` already succeeded and called `breaker.clear(job.chatID)` before the guard runs; an error during the guard's silent retry must simply return `chatGuardDropped` (or `chatGuardShutdown`) without touching `chatRecordFailure`.
- Verify every lane's guard tests with `assertChatBreakersClean(t)` (`presence_react_api_test.go:52-63`).

### 3. Prompt-Cache-Preserving Retry Mutation
**Sources:** `xenobot/modules/chat_language.go:104-119`, `xenobot/modules/chat_prompt.go:41-53`, `xenobot/utils/chatprompt/reply.go:22-25`, `xenobot/utils/chatprompt/toys.go:110,265`, `xenobot/utils/chatprompt/chime.go:159`
**Apply to:** `chat_guard.go`, `chat_run.go`
- `req` is passed by value; `req.Static` and `req.Dynamic` are NEVER touched.
- Reminder is appended ONLY to `req.User` AND `if req.UserNoMedia != "" { req.UserNoMedia += note }`.
- Plain-text lanes (`conversation`, `brief`, `tiebreak`, `followup`, `ritual`, `translate`) preserve `chatprompt.ReplyNote` at the end of the reminder; JSON lanes (`chime`, `referendum`, `inspect`) preserve their single-JSON-object instruction without injecting `<reply>` tags.

### 4. Deadline & `StopChat` Cancellation Safety
**Sources:** `xenobot/modules/chat_converse.go:86`, `xenobot/modules/chat_run.go:362`, `xenobot/modules/chat_followup_worker.go:504`, `xenobot/modules/showsup_ritual.go:422`, `xenobot/modules/showsup_translate.go:237`
**Apply to:** `chat_guard.go` and all 8 modified lanes
- Zero new `main.go` drains, zero new worker pools, zero `go` statements in `chat_guard.go`.
- Before issuing the 1 silent retry, verify:
  1. `root.Err() == nil && ctx.Err() == nil`
  2. If `deadline, ok := ctx.Deadline(); ok`, `time.Until(deadline) >= chatGuardMinRetryBudget` (e.g., `12s`, package `var` for testability).
- If `root.Err() != nil` before or during retry, return `chatGuardShutdown` so each lane executes its existing `StopChat` shed/cleanup path (`chatShedCount`, `chatChimeRelease`, `r.shutdown()`, `showsUpRitualGiveBack`, `chatTranslateReleaseLatch`).
- If `ctx` deadline is too short or expires without `root.Err()`, return `chatGuardDropped` (silent drop, zero message).

### 5. CI, Linter & Shard-Check Compliance
**Sources:** `.golangci.yml:1-45`, `Makefile:35-66`, `scripts/test_shard.sh:19-22`, `xenobot/modules/command_replies_guard_test.go:207-239`, `xenobot/modules/chat_chime_guard_test.go:19-65`
**Apply to:** all new/modified `.go` and `_test.go` files
- **`make test-shard-check` (`scripts/test_shard.sh:20`):** Every top-level test in `xenobot/modules/*_test.go` MUST use a single-line signature matching `^func Test[A-Za-z0-9_]*\([A-Za-z0-9_]+ \*testing\.T\)$` (never wrap parameters across lines).
- **`//go:build testtools`:** New test files using `testtools` helpers (`assertChatBreakersClean`, `mreqLogCapture`, `newChimeEnv`, etc.) MUST start with `//go:build testtools`.
- **`dupl` (`.golangci.yml:15-16`, threshold 100):** Centralize the check -> budget/ctx gate -> retry -> parse -> re-check -> log/counter flow in `chat_guard.go` (`chatGuardRun`) instead of repeating retry loops across the 8 lane files.
- **`gocyclo` (`.golangci.yml:17-21`, min 20 / CI warns > 15):** Keep each lane's guard hook to a single call to `chatGuardRun` plus a clean switch/early return; split `chat_guard.go` into small single-purpose helpers (`chatGuardCanRetry`, `chatGuardWithRetry`, `chatGuardLog`).
- **`godox` (`.golangci.yml:11`):** Zero `TODO`, `FIXME`, `HACK`, or `XXX` comments anywhere.
- **`staticcheck` / `errcheck` / `go vet -tags testtools ./...` / `gofmt` / `CGO_ENABLED=0 go build ./...`:** No unused parameters/fields, no unchecked non-void returns that trigger `errcheck`, always `defer cancel()` on derived contexts.

---

## No Analog Found

| File / Mechanism | Role | Data Flow | Reason |
|------------------|------|-----------|--------|
| `chatGuardRun` multi-field atomic retry (`chatReferendumProcess`) | guard utility | request-response | Existing `lexguard` call sites (`chatMemoryAcceptNotes`, `chatLoreAcceptItems` in Phase 41) drop individual list elements silently without LLM retry; checking a whole structured output (`Question` + all `Options`) via `lexguard.CheckAny` and retrying the full JSON object once before atomic drop is new to `chat_guard.go`. |

---

## Metadata

**Analog search scope:** `xenobot/modules/` (`chat_*.go`, `showsup_*.go`, `memberreq_lookup_budget_test.go`, `presence_react_api_test.go`, `presence_reactions.go`, `command_replies_guard_test.go`, `devs.go`), `xenobot/utils/lexguard/`, `xenobot/utils/chatprompt/`, `xenobot/utils/metrics/`, `scripts/test_shard.sh`, `.golangci.yml`, `.github/workflows/ci.yml`, `Makefile`
**Files scanned:** 35+ tracked files
**Pattern extraction date:** 2026-12-04
