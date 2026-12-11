---
phase: 48-better-turns
reviewed: 2026-12-11T19:33:07Z
depth: standard
iteration: 1
diff_base: f41fa30c
files_reviewed: 55
files_reviewed_list:
  - Makefile
  - migrations/20261210120000_add_avoid_phrases.sql
  - xenobot/db/backup/backup.go
  - xenobot/db/backup/roundtrip_test.go
  - xenobot/db/backup/types.go
  - xenobot/db/migrations/avoid_phrases_migration_test.go
  - xenobot/db/models/chat_presence.go
  - xenobot/db/presence/avoid.go
  - xenobot/db/presence/avoid_test.go
  - xenobot/db/presence/repository.go
  - xenobot/i18n/settings_locale_test.go
  - xenobot/modules/chat_avoid.go
  - xenobot/modules/chat_avoid_test.go
  - xenobot/modules/chat_background_test.go
  - xenobot/modules/chat_brief.go
  - xenobot/modules/chat_brief_test.go
  - xenobot/modules/chat_chime.go
  - xenobot/modules/chat_continue.go
  - xenobot/modules/chat_continue_test.go
  - xenobot/modules/chat_converse.go
  - xenobot/modules/chat_env_test.go
  - xenobot/modules/chat_filter_legacy_test.go
  - xenobot/modules/chat_guard_test.go
  - xenobot/modules/chat_lore.go
  - xenobot/modules/chat_lore_callback_test.go
  - xenobot/modules/chat_prompt.go
  - xenobot/modules/chat_repeat.go
  - xenobot/modules/chat_repeat_test.go
  - xenobot/modules/chat_rewrite.go
  - xenobot/modules/chat_rewrite_test.go
  - xenobot/modules/chat_run.go
  - xenobot/modules/chat_send.go
  - xenobot/modules/presence.go
  - xenobot/modules/presence_avoid_apply_test.go
  - xenobot/modules/remembers_e2e_test.go
  - xenobot/modules/settings_phase33_test.go
  - xenobot/modules/settings_presence.go
  - xenobot/modules/settings_presence_avoid.go
  - xenobot/modules/settings_presence_avoid_test.go
  - xenobot/modules/settings_presence_media.go
  - xenobot/modules/settings_presence_speaking.go
  - xenobot/modules/settings_presence_speaking_test.go
  - xenobot/utils/chatprompt/ambient.go
  - xenobot/utils/chatprompt/reminder.go
  - xenobot/utils/chatprompt/reminder_test.go
  - xenobot/utils/chatprompt/reply.go
  - xenobot/utils/claude/converse.go
  - xenobot/utils/claude/converse_background_test.go
  - xenobot/utils/claude/request.go
  - xenobot/utils/featherless/classify.go
  - xenobot/utils/featherless/converse.go
  - xenobot/utils/featherless/converse_background_test.go
  - xenobot/utils/gemini/request.go
  - xenobot/utils/gemini/request_background_test.go
  - xenobot/utils/xenopersona/xenopersona_test.go
findings:
  critical: 0
  warning: 1
  info: 6
  total: 7
status: issues_found
---

# Phase 48: Code Review Report

**Reviewed:** 2026-12-11T19:33:07Z
**Depth:** standard
**Files Reviewed:** 55
**Status:** issues_found

## Summary

Reviewed all 55 computed files against the Phase 48 spec (P48-01..P48-07, cross-cutting rules), the plan, and the AGENTS.md Phase 48 bullets, tracing new calls through `chatConverse`, `chatGuardEnforce`, provider leaf builders, presence storage/cache, and settings dispatch at commit `03cb2f51`. No new goroutines, handler groups, drains, dependencies, or log lines carrying phrase/prompt text were found. The locale YAML files, persona/example-exchange prose, AGENTS.md, and docs are outside the computed `.go`/`.sql`/`Makefile` set and were not reviewed as code (AGENTS.md/spec/plan were read for rules only). The two env-gated `t.Skip` calls in the new PostgreSQL migration test follow the existing sibling pattern in that package and are not flagged. Review method: `gsd-code-reviewer` role via the generic-agent workaround, with every finding re-verified against source by the parent before this file was written. Seven findings from the review were already closed by later commits on this branch (the between-phase fixup `8cbc5989` and Phase 49 work); they are listed under Closed Findings so this report reflects what remains open now.

## Warnings

### WR-01: `ContinueNote` quotes the partial between literal tags that member-induced text can break out of

**File:** `xenobot/utils/chatprompt/reply.go:82`
**Issue:** `ContinueNote` quotes the model's cut-off partial between literal `<partial>`/`</partial>` tags after only `Clean` (`reply.go:83-91`), and `Clean` (`chatprompt.go:319` at `03cb2f51`) defangs reply tags via `NeutralizeReplyTags` (`reply.go:66-73`) but not the new partial tags or other `<…>` section labels. Neither `ExtractReply` nor the rewrite table strips `<partial>`, so a member who induces the model to emit `</partial>` plus instructions inside its reply breaks out of the quoted block in the continuation request — which `chatContinueAppend` places after every member part, the strongest slot. This contradicts the cross-cutting rule that new sections have section labels neutralised.
**Fix:** defang angle brackets (or at minimum the partial tags) inside the quoted partial before framing it.

## Info

### IN-01: `chatLaneChime` has no production caller

**File:** `xenobot/modules/chat_send.go:91`
**Issue:** Category: necessity. `chatLaneChime` has no production caller: chime filtering goes through `chatFilterReplyMax` (`chat_chime.go:531`), which hardcodes `chatLaneReply` at `chat_send.go:91`; only the definition, rule table, and `chat_rewrite_test.go` lane loop reference the chime lane. Behaviour is identical today because reply and chime lanes carry the same three rules, but a future chime-only rule would silently never apply to chime-ins.
**Fix:** route chime filtering through `chatLaneChime` (lane parameter on the max-filter) or drop the unused lane.

### IN-02: `settingsPresenceRunAvoidCancel` lacks the group/staff gates its siblings have

**File:** `xenobot/modules/settings_presence_avoid.go:358`
**Issue:** `settingsPresenceRunAvoidCancel` (`settings_presence_avoid.go:358-364`) is the only avoid Run handler without `settingsPresenceGroupRefused`/`settingsPresenceStaffGate` before acting: it cancels a wait in Redis and redraws the list via a DB read. Impact is bounded — the dispatcher `pageHidden` hook refuses definite Staff Group rows for all page-`pr` actions before Run, and the group-menu path still requires the Admin right — but a group-menu press redraws the phrase list into the group message and an unreadable-staff lookup proceeds instead of failing closed before any read, contrary to the plan's gate contract for these actions.
**Fix:** add the same two gates used at `settings_presence_avoid.go:294,302,316,382,410`.

### IN-03: `AvoidNote` quotes the admin phrase without defanging authority markers

**File:** `xenobot/utils/chatprompt/reply.go:105`
**Issue:** `AvoidNote` quotes the admin phrase with only `Clean` (`reply.go:105-109`); forged authority markers (`[trusted]`, `speaker authority`) that `defangAuthority` (`chatprompt.go:174` at `03cb2f51`, applied to card/title) exists to rewrite survive into the user text. Only a `can_change_info` admin can set phrases and the phrase is quoted under a code-owned sentence, so impact is limited.
**Fix:** run the quoted phrase through `defangAuthority` as well.

### IN-04: Style-retry token accounting drops cache and thought tokens

**File:** `xenobot/modules/chat_run.go:731`
**Issue:** Style-retry token accounting sums only input/output tokens (`chat_run.go:731-732` at `03cb2f51`; still the case on the current tree), dropping `CacheReadTokens`/`CacheWriteTokens`/`ThoughtTokens` from the retry and its guard retry answers, while `chatContinue` sums all five (`chat_continue.go:126-130`); the final answered-token log therefore undercounts style-retry turns.
**Fix:** sum the same fields in `chatRunStyleRetryCall` as in `chatContinue`.

### IN-05: The continuation gate measures raw answer text, not visible text

**File:** `xenobot/modules/chat_run.go:556`
**Issue:** The conversation-continuation gate measures raw `answer.Text` runes (`chat_run.go:556` at `03cb2f51`; still the case now), not the visible/filtered text P48-05 specifies; a truncated answer whose raw text is ≥600 runes only because of a leaked planning prefix that `chatFilterReply` would strip to <600 never gets its continuation.
**Fix:** gate on the filtered text length while still quoting the raw partial in the note.

### IN-06: Worst case is two extra calls on the style path, against the documented bound

**File:** `xenobot/modules/chat_run.go:716`
**Issue:** When the style-retry answer is lexguard-blocked, `chatGuardEnforce` at `chat_run.go:716` makes its own internal retry call (`chat_guard.go:157` at `03cb2f51`) before `chatRunStyleRetryCall` falls back. With a preceding language retry the reply can spend three extra calls in all (language, style, guard), against spec §48.4's "Worst case per reply is therefore one more call than today" (bounded in practice by the guard's own deadline gate).
**Fix:** use a no-retry guard pass for the style answer, or correct the documented bound.

## Closed Findings (fixed after the Phase 48 tip, verified on the current tree)

### WR-02 (closed): Optional provider calls ran on the full job context with no send reserve

Continuation and style-retry calls checked only a launch gate, then ran on `ctx` to the job deadline. Closed by `8cbc5989` (between-phase fixup): all three optional calls (continuation, style retry, language retry) now run on `chatOptionalCallContext` (deadline minus `chatSendReserve`) behind `chatGuardCanRetry` launch gates (`chat_continue.go:106,118`, `chat_run.go:647,655,724,737`).

### WR-03 (closed): Style retry accepted a truncated second answer

Only errors and refusals kept the first guarded text; a `chatTruncated` draft replaced the complete reply. Closed: the style retry now also keeps the guarded text on `chatTruncated` (`chat_run.go:744`).

### WR-04 (closed): Whole-word avoided-phrase matching failed on punctuation-edged phrases

Boundaries were required even where the phrase edge is not a word character (`!!!` in `wow!!!`, `ok!` in `ok!go` could never match). Closed by `8cbc5989`: a boundary is required only on an edge where the phrase's own edge rune is a word rune (`chat_avoid.go` `chatAvoidFind`).

### WR-05 (closed): `chatCutAvoided` tidied the whole reply, not only the cut

The `[ \t]{2,}` collapse, newline rewrite and punctuation-spacing rewrite touched text far from any cut (French `Bonjour !` became `Bonjour!` when an unrelated phrase was cut). Closed by `8cbc5989`: only whitespace touching a removed span is tidied (`chat_avoid.go` `chatCutAvoided`).

### IN-07 (closed): Language retry launched with no remaining-deadline gate

The pre-existing language-retry block had no `chatGuardCanRetry` check. Closed with WR-02: it now checks `canRetry` and runs on the optional-call context (`chat_run.go:647-655`).

### IN-08 (closed): Style-retry log always claimed repetition

The Debug log always said "the reply repeats a recent opening" even for avoided-phrase retries. Closed: the log now reads "retrying the reply once for style" with a `reason` field carrying the class (`repetition`/`avoided`, never the phrase text).

### IN-09 (closed): Hardcoded `"Reply language: "` prefix duplicated the reminder format

`chatContinueAppend` hardcoded the literal prefix. Closed: both places now share `chatprompt.ReplyLanguagePrefix` (`chat_continue.go:90`, `chatprompt.go:145`).

---

_Reviewed: 2026-12-11T19:33:07Z_
_Reviewer: the agent (gsd-code-reviewer, generic-agent workaround)_
_Depth: standard_
