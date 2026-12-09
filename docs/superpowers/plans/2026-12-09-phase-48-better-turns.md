# Phase 48: Better Turns Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make each conversation turn cheaper and better: cache the group's background, add example exchanges and a late persona reminder, finish cut-off briefs, stop the bot repeating itself, and let admins ban phrases from its replies.

**Architecture:** All changes sit on the request path that already exists (`chatBuildRequest`, `chatChimeRequestWithMedia`, `chatConverse`, `chatRunPrepareReply`, `chatBriefProcessJob`) and in the three provider leaf packages. One migration adds a `chat_presence.avoid_phrases` column. There is no new lane, goroutine, drain, handler group or Main cell.

**Tech Stack:** Go 1.26, PostgreSQL via GORM, Redis (go-redis), gotgbot, `make test` with `-tags testtools`.

**Spec:** `docs/superpowers/specs/2026-12-09-phases-48-50-deeper-context-design.md` (sections "Phase 48", "Cross-cutting rules", decisions P48-01 to P48-07). Read it with this plan.

**Models:** tasks are executed by a Sonnet subagent (owner's rule: Opus for everything but writing code); task reviews and the final branch review use Opus.

## Global Constraints

- AGENTS.md is binding. Update it in the same commit as the change that invalidates a rule (Task 11 does the bulk; earlier tasks add their own lines when they change a documented shape).
- Always run tests with `-tags testtools`. One test: `go test -tags testtools -race -count=1 -run '^TestName$' ./xenobot/<pkg>` from the repository root.
- No test calls a real AI provider. Provider bodies are checked against `httptest` servers. No `t.Skip`, no `t.Parallel` in `xenobot/modules`.
- `TestLegacy*Requests` goldens are never re-recorded. Task 1's new golden is recorded alone, before Task 2 changes the code, and is never edited afterwards.
- `xenobot/utils/claude`, `gemini`, `featherless`, `chatprompt` and `xenopersona` stay standard-library-only leaves (their `*PackageIsLeaf` tests).
- Untrusted text goes in the user text behind a code-owned label, never in a system block. The speaker trust line stays in `Dynamic` (P48-02).
- Logs carry chat, user and message IDs, error classes and counts only. Never a phrase, a reply or prompt text.
- Locale keys: all 8 files (`locales/{en,es,fr,hi,id,pt,ru,uk}.yml`), Ukrainian and English per `docs/src/content/docs/contributing/locale-style.md`, each new `settings_` key gets a row in `xenobot/i18n/settings_locale_test.go`.
- Commits: Conventional Commits, `feat:` for user-visible changes, `test:` for the golden.
- Numbers pinned by the spec: continuation partial cut 600 runes, overlap join minimum 20 runes, conversation continuation only under 600 visible runes, repetition guard over the last 5 bot turns, first 4 words or 40 % of word 4-grams, minimum 6 words, repetition note opening cut to 60 runes, persona reminder at most 300 runes, up to 20 avoided phrases of 2 to 60 runes, column check 1600 characters.

## Review Focus

1. **An empty background must not change any request.** A group with no lore sends exactly today's bytes to all three providers. Pinned by Task 3's `TestConverseBackgroundEmptyIsUnchanged` and the existing provider tests passing unedited.
2. **Avoided phrases in Cyrillic and mixed case.** "Привіт" listed must match "привіт," but not "привітання"; an English phrase must not match inside a longer word. Pinned by Task 9's `TestChatApplyAvoidedWholeWords`.
3. **A continuation that repeats the first part.** Models often restart the last sentence; the join must not show it twice, and must still join when there is no overlap. Pinned by Task 6's `TestJoinContinuation`.
4. **The style retry's text must pass the lexical guard.** A retried reply that the guard blocks must fall back to the guard's safe outcome, never be sent unguarded. Pinned by Task 7's `TestChatStyleRetryIsGuarded`.
5. **A `silent` avoided phrase on a conversation reply.** The member gets no reply and no canned line; the job counts as shed, not failed, and the breaker is untouched. Pinned by Task 9's `TestChatAvoidedSilentShedsReply`.

---

### Task 1: Golden of today's output filters

Records what the reply filters produce today, so Task 2 can move them into one table without changing a byte.

**Files:**
- Create: `xenobot/modules/chat_filter_legacy_test.go`

**Interfaces:**
- Consumes: `chatFilterReply(text string) string`, `chatFilterReplyMax(text string, maxRunes int) string`, `chatSanitizeText(text string) string` (all in `chat_send.go`), `chatStripReasoning(text string) string` (`chat_leak.go`).
- Produces: `TestLegacyChatFilterOutputs`, frozen.

- [ ] **Step 1: Write the golden test**

`TestLegacyChatFilterOutputs` is a table of at least 14 named inputs, each run through all four functions (`chatFilterReplyMax` with 280), comparing against literal expected strings. Inputs must include: a plain sentence; a reply with a leaked plan (two planning cues then the answer paragraph); text wrapped in `<reply>…</reply>` plus a stray `</reply>`; `https://x.example/a`, `www.x.example`, `t.me/x`; `@someone` at the start and mid-sentence; 1,300 runes of sentences (the 1,200-rune cap); 300 runes (the 280 cap); a blank string; Ukrainian text with a link and a handle.

- [ ] **Step 2: Fill the expected strings from the current code**

Run each input once through the current functions (a throwaway `fmt.Printf("%q")` in the test, removed before commit) and paste the outputs as literals.

- [ ] **Step 3: Run it**

Run: `go test -tags testtools -race -count=1 -run '^TestLegacyChatFilterOutputs$' ./xenobot/modules`
Expected: PASS

- [ ] **Step 4: Commit alone**

```bash
git add xenobot/modules/chat_filter_legacy_test.go
git commit -m "test: golden of the conversation output filters before the rewrite table"
```

---

### Task 2: Code-owned rewrite table

**Files:**
- Create: `xenobot/modules/chat_rewrite.go`, `xenobot/modules/chat_rewrite_test.go`
- Modify: `xenobot/modules/chat_send.go` (`chatFilterReply`, `chatFilterReplyMax`, `chatSanitizeText` delegate to the table)

**Interfaces:**
- Produces:
  - `type chatRewriteLane uint8` with constants `chatLaneReply`, `chatLaneChime`, `chatLaneBrief` (bit flags).
  - `type chatRewriteRule struct { Name string; Lanes chatRewriteLane; Apply func(string) string }`
  - `var chatRewriteRules []chatRewriteRule`: in this order, reasoning strip (reply, chime), stray reply tags (all), link removal (all), handle zero-width space (all).
  - `func chatRewrite(lane chatRewriteLane, text string) string`: applies the lane's rules in order.
  - The existing three filter functions keep their signatures and call `chatRewrite`, then their own caps.

- [ ] **Step 1: Write `TestChatRewriteTable`**: asserts the rule names in order, that a brief lane never runs the reasoning strip (a planning-shaped brief text is unchanged by `chatRewrite(chatLaneBrief, …)`), and that every rule is idempotent (applying the table twice equals once) over Task 1's inputs.
- [ ] **Step 2: Run it**: `go test -tags testtools -race -count=1 -run '^TestChatRewriteTable$' ./xenobot/modules`. Expected: FAIL, `chatRewrite` undefined.
- [ ] **Step 3: Implement the table and switch the three functions to it.**
- [ ] **Step 4: Run** `go test -tags testtools -race -count=1 -run '^(TestChatRewriteTable|TestLegacyChatFilterOutputs|TestChatFilterReply.*|TestChatReasoningNeverReachesTheGroup)$' ./xenobot/modules`. Expected: PASS, with Task 1's file unedited (`git diff --exit-code HEAD~1 -- xenobot/modules/chat_filter_legacy_test.go`).
- [ ] **Step 5: Commit** `refactor: one ordered table for the conversation output filters`.

---

### Task 3: A cacheable background block in the three provider clients

**Files:**
- Modify: `xenobot/utils/claude/converse.go` (`ConverseRequest`, `buildConverseBody`, `Reply`), `xenobot/utils/gemini/request.go` (`Request`, the request builder), `xenobot/utils/featherless/converse.go` (`ConverseRequest`, the message builder)
- Test: `xenobot/utils/claude/converse_background_test.go`, `xenobot/utils/gemini/request_background_test.go`, `xenobot/utils/featherless/converse_background_test.go`

**Interfaces:**
- Produces: a `Background string` field on `claude.ConverseRequest`, `gemini.Request` and `featherless.ConverseRequest`.
  - Claude: when non-empty, the user message's content is `[text Background + cache_control{ephemeral}, text User, attachments…]`; when empty, exactly today's `[text User, attachments…]`.
  - Gemini: when non-empty, the user content's parts start with a text part holding Background, then today's parts. No `cachedContents` (P48-01).
  - Featherless: when non-empty, the user message content is `Background + "\n\n" + User` (string form) or a first text part holding Background (parts form with images).
  - `Background` alone is never enough for a request: `Converse` still refuses a blank `User`.

- [ ] **Step 1: Write the tests**, each against an `httptest` server that records the body:
  - `TestConverseBackgroundEmptyIsUnchanged` (claude): the marshalled body with `Background: ""` equals the body built for the same request before this task (compare against `buildConverseBody` output marshalled from a request literal; assert one user content block when no attachments).
  - `TestConverseBackgroundIsCached` (claude): with `Background: "B"` the first user block is `{"type":"text","text":"B","cache_control":{"type":"ephemeral"}}`, the second is `User`, and `system` is unchanged.
  - `TestGeminiBackgroundFirstPart`: first user part text is `"B"`, system instruction unchanged; empty Background leaves `parts` as before.
  - `TestFeatherlessBackgroundPrefix`: user content starts with `"B\n\n"`; empty Background leaves it unchanged.
- [ ] **Step 2: Run** `go test -tags testtools -race -count=1 -run 'Background' ./xenobot/utils/claude ./xenobot/utils/gemini ./xenobot/utils/featherless`. Expected: FAIL (no field).
- [ ] **Step 3: Implement the field in each client.**
- [ ] **Step 4: Run** the same command plus each package's full tests: `go test -tags testtools -race -count=1 ./xenobot/utils/claude ./xenobot/utils/gemini ./xenobot/utils/featherless`. Expected: PASS, no existing test edited.
- [ ] **Step 5: Commit** `feat: cacheable background block in the conversation provider clients`.

---

### Task 4: The background reaches the providers, with lore moved into it

**Files:**
- Modify: `xenobot/modules/chat_prompt.go` (`chatRequest`, the three adapters, `chatBuildRequest`), `xenobot/modules/chat_chime.go` (`chatChimeRequestWithMedia`), `xenobot/modules/chat_converse.go` (log field), `xenobot/modules/chat_language.go` (`chatWithLanguageRetry` keeps Background as is)
- Test: `xenobot/modules/chat_background_test.go`

**Interfaces:**
- Consumes: Task 3's `Background` fields; `chatprompt.LoreSection(items []string) string`.
- Produces:
  - `chatRequest.Background string`, passed through by `chatAnthropicProvider`, `chatGeminiProvider`, `chatFeatherlessProvider`, and kept unchanged by every retry that copies a request (language, lexical guard, media rejection).
  - `chatAnswer.CacheWriteTokens int`, set from `claude.Reply.CacheCreationTokens`; `[Chat] provider call` logs `cache_write`.
  - `chatBuildRequest` and `chatChimeRequestWithMedia` set `Background = chatprompt.LoreSection(lore)` and stop wrapping `User` in `chatprompt.UserWithLore`. Phase 49 appends the summary and always-on lorebook entries to the same field.

- [ ] **Step 1: Write `TestChatBackgroundCarriesLore`**: build a conversation request and a chime request for a job with two lore items through the existing env (`newChatEnv`) and assert `req.Background` contains both items under the lore label, `req.User` contains neither, and a job without lore has `Background == ""`. Also `TestChatBackgroundSurvivesRetries`: `chatWithLanguageRetry(req, "English").Background == req.Background`.
- [ ] **Step 2: Write `TestChatBackgroundReachesAnthropic`**: through `TestChatProvidersRequest`'s stand-in pattern, a conversation turn with lore produces an Anthropic body whose first user block carries `cache_control`; two consecutive turns of one group (two members, both untrusted) produce identical first user blocks.
- [ ] **Step 3: Run** `go test -tags testtools -race -count=1 -run '^TestChatBackground' ./xenobot/modules`. Expected: FAIL.
- [ ] **Step 4: Implement.**
- [ ] **Step 5: Run** the new tests plus `'^(TestChatBuildRequestLore|TestChimeRequestLore|TestChatProvidersRequest|TestChatEndToEnd)$'`. `TestChatBuildRequestLore` and `TestChimeRequestLore` currently look for lore in `User`; change their assertions to `Background` (the one intended edit) and say so in the commit message. Expected: PASS.
- [ ] **Step 6: Commit** `feat: lore travels in a cached background block`.

---

### Task 5: Example exchanges and the late persona reminder

**Files:**
- Modify: `xenobot/utils/xenopersona/persona.md`, `persona_uk.md` (new `# Example exchanges` / `# Приклади розмов` section), `xenobot/utils/xenopersona/xenopersona_test.go`
- Create: `xenobot/utils/chatprompt/reminder.go`, `reminder_test.go`
- Modify: `xenobot/utils/chatprompt/ambient.go` (`UserWithMedia` → calls a new variant with an empty reminder), `xenobot/modules/chat_prompt.go` (`chatBuildRequest`), `xenobot/modules/chat_chime.go` (chime user text)

**Interfaces:**
- Produces:
  - `func PersonaReminder(code string) string`: at most 300 runes, English, code-owned; names the persona's voice, short replies by default, no reasoning outside the reply tags. Same bytes for every chat of a language code (the persona's language-agnostic instruction is fine in English, like `ReplyNote`).
  - `func PersonaReminderChime(code string) string`: voice and length lines only, no mention of reply tags.
  - `func UserWithMediaReminder(ambient, history []Turn, quoted *Turn, message Turn, files []File, notes []string, reminder string) string`: today's `UserWithMedia` output with `"\n\n" + reminder` inserted right before `ReplyNote` when the reminder is non-empty. `UserWithMedia` becomes this with `""`.
- The example section: 4 to 6 exchanges, each one `Member:` line and one `Xenobot-72:` line, covering a joke, a factual question, a sad message, an attempt to break character and a refusal. English and Ukrainian files carry equivalent exchanges.

- [ ] **Step 1: Write the tests**:
  - `TestPersonaReminder` (chatprompt): both functions are non-empty for `en` and `uk`, at most 300 runes, `lexguard`-clean, contain no `{` placeholder, and `PersonaReminderChime` does not contain `ReplyOpen`.
  - `TestUserWithMediaReminderPlacement`: the reminder appears after the message line and immediately before `ReplyNote`; `UserWithMedia(...) == UserWithMediaReminder(..., "")`.
  - In `xenopersona_test.go`, extend the existing size test so both variants still pass its token band and headroom, and add `TestPersonaExampleExchanges`: each variant contains its section heading and at least 4 `Xenobot-72:` lines.
- [ ] **Step 2: Run** `go test -tags testtools -race -count=1 -run '^(TestPersonaReminder|TestUserWithMediaReminderPlacement)$' ./xenobot/utils/chatprompt` and `-run '^TestPersonaExampleExchanges$' ./xenobot/utils/xenopersona`. Expected: FAIL.
- [ ] **Step 3: Write the exchanges and the reminder functions.** If the Ukrainian static text loses its required headroom (the existing headroom test), shorten the archive's longest section in the same commit until it passes; the canon facts test (`TestStaticSystemTextKeepsTheCanonRules`) must still pass.
- [ ] **Step 4: Wire it**: `chatBuildRequest` uses `UserWithMediaReminder(..., chatprompt.PersonaReminder(code))`; the chime user text ends with `"\n\n" + chatprompt.PersonaReminderChime(code)` after every member part (the chime JSON instruction lives in the chime static text, so the reminder is the last thing in the user text).
- [ ] **Step 5: Run** the tests above plus `go test -tags testtools -race -count=1 ./xenobot/utils/xenopersona ./xenobot/utils/chatprompt ./xenobot/utils/lexguard` and `-run '^(TestChatBuildRequest.*|TestChimePrompts|TestXenopersonaFactSheetMatchesRegistry|TestChatEndToEnd)$' ./xenobot/modules`. Expected: PASS.
- [ ] **Step 6: Commit** `feat: example exchanges in the persona and a late persona reminder`.

---

### Task 6: Continue a truncated brief, verdict or short reply

**Files:**
- Create: `xenobot/modules/chat_continue.go`, `xenobot/modules/chat_continue_test.go`
- Modify: `xenobot/utils/chatprompt/reply.go` (the note), `xenobot/modules/chat_brief.go` (`chatBriefProcessJob` before `chatBriefFinish`), `xenobot/modules/chat_run.go` (`chatProcessJob`, right after the conversation `chatConverse` and before `chatRunPrepareReply`)

**Interfaces:**
- Produces:
  - `func ContinueNote(partial string) string` (chatprompt): code-owned; carries the last 600 runes of `partial` inside `<partial>…</partial>` (cleaned with `Clean`, reply tags neutralised) and says to continue from exactly where it stops, without repeating it, inside the reply tags.
  - `func joinContinuation(first, second string) string`: trims leading whitespace of `second`, removes the longest suffix of `first` (at least 20 runes, compared case-sensitively after collapsing whitespace) that is a prefix of `second`, and joins with a single space when neither side ends or starts with whitespace or punctuation.
  - `func chatContinue(ctx, root context.Context, call chatCall, provider string, req chatRequest, first chatAnswer, reserve func() bool) chatAnswer`: when `first.Outcome != chatTruncated` or `reserve()` is false, returns `first`; otherwise one `chatConverse` with `req.User += "\n\n" + chatprompt.ContinueNote(first.Text)` (and `UserNoMedia` the same); on error, refusal, empty text or a cancelled root it returns `first` unchanged; on success it returns `first` with `Text = joinContinuation(first.Text, second.Text)`, `Outcome = second.Outcome`, tokens summed. It never calls `chatRecordFailure`.
- Callers: briefs and `/judge` (all `chatBriefJob` kinds) always; reserve is `chatReserveWith(client, chatID, userID, "brief:b", chatBriefUserHourlyBudget, chatBriefChatHourlyBudget, chatBriefGlobalHourlyBudget) == chatBudgetReserved`. Conversation replies only when `utf8.RuneCountInString(first.Text) < 600`; reserve is `chatReserve(client, chatID, userID) == chatBudgetReserved`. A refused reserve logs one Debug line and keeps the first answer.

- [ ] **Step 1: Write `TestJoinContinuation`**: overlap of 25 runes removed; overlap of 10 runes kept (both parts shown); no overlap joins with one space; `second` starting with punctuation joins with none; Cyrillic overlap removed.
- [ ] **Step 2: Write `TestChatContinueTruncated`** with the scripted `chatFakeProvider`: a truncated first answer and a complete second yields the joined text and one extra provider call; the second request's `User` ends with the continue note and its `Background` equals the first's; a refused reserve, a provider error, a refusal and an empty second each return the first answer with no breaker count; a cancelled root makes no call; an answered (not truncated) first makes no call.
- [ ] **Step 3: Write `TestChatBriefContinues`** (through `newChatEnv` and `/unrollshort`): a truncated brief is delivered whole, with no trailing `…`; and `TestChatReplyContinuesOnlyWhenShort`: a truncated 300-rune conversation reply is continued, a truncated 900-rune reply is not (one provider call).
- [ ] **Step 4: Run** `go test -tags testtools -race -count=1 -run '^(TestJoinContinuation|TestChatContinueTruncated|TestChatBriefContinues|TestChatReplyContinuesOnlyWhenShort)$' ./xenobot/modules`. Expected: FAIL.
- [ ] **Step 5: Implement and wire.** The continued text still goes through the existing filters and the lexical guard (it enters `chatRunPrepareReply` or `chatBriefFinish` as the answer).
- [ ] **Step 6: Run** the new tests plus `'^(TestChatBrief.*|TestChatJudge.*|TestChatWatcherAnswers)$'`. Expected: PASS.
- [ ] **Step 7: Commit** `feat: finish briefs and verdicts cut off by the token limit`.

---

### Task 7: Repetition guard and the one style retry

**Files:**
- Create: `xenobot/modules/chat_repeat.go`, `xenobot/modules/chat_repeat_test.go`
- Modify: `xenobot/utils/chatprompt/reply.go` (the note), `xenobot/modules/chat_run.go` (`chatRunPrepareReply` signature and body; `chatProcessJob` passes the bot turns)

**Interfaces:**
- Produces:
  - `func chatRepeatsItself(reply string, recent []string) (opening string, repeated bool)`: false when the reply has fewer than 6 words; true when its first four words (lower-cased, punctuation stripped, Unicode-aware) equal the first four of any `recent` entry, or when at least 40 % of its word 4-grams appear in one `recent` entry. `opening` is the reply's first four words, cut to 60 runes.
  - `func RepetitionNote(opening string) string` (chatprompt): code-owned, quotes `opening` (cleaned, tags neutralised) and asks for a reply that opens differently.
  - `type chatStyleRetry struct { Note string }` and `func chatStyleRetryOf(text string, recent []string, avoided []presence.AvoidPhrase) (chatStyleRetry, bool)`: the repetition note if repetitive, else nothing. Task 9 extends it for avoided phrases; it is the one place that decides the style retry.
  - `chatRunPrepareReply(ctx, root context.Context, job chatJob, fields log.Fields, languageCode, languageOwn string, request chatRequest, answer *chatAnswer, recentBot []string) (string, chatRunOutcome)`: new last parameter, the text of the last 5 bot turns of the topic transcript (from the history `chatProcessJob` already read).
- Flow after `chatGuardEnforce` succeeds: if `chatStyleRetryOf` says so, make one `chatConverse` with `activeReq.User += "\n\n" + retry.Note`; on success, filter the text, run the language check (a mismatch keeps the guarded text, no further retry), then `chatGuardEnforce` again with `Initial` the retried text; a block or drop from that second guard keeps the first guarded text. Any failure keeps the first guarded text. No budget unit, no `chatRecordFailure`.

- [ ] **Step 1: Write `TestChatRepeatsItself`**: same opening repeated → true with the opening; a reply under 6 words → false; 4-gram overlap of 50 % with one recent turn → true; overlap spread across several turns, under 40 % each → false; Cyrillic openings compared case-insensitively; punctuation ignored.
- [ ] **Step 2: Write `TestChatStyleRetry`** (scripted provider through `newChatEnv`): the bot's previous turn in the transcript opens "Well, well, well, look", the first answer opens the same, the second differs: the group gets the second and exactly one extra call was made, whose `User` ends with the repetition note. A second answer that also repeats is sent. `TestChatStyleRetryIsGuarded`: the second answer contains a `lexguard`-blocked word: the sent text is the first guarded answer, never the blocked one.
- [ ] **Step 3: Run** `go test -tags testtools -race -count=1 -run '^(TestChatRepeatsItself|TestChatStyleRetry|TestChatStyleRetryIsGuarded)$' ./xenobot/modules`. Expected: FAIL.
- [ ] **Step 4: Implement.**
- [ ] **Step 5: Run** the new tests plus `'^(TestChatGuard.*|TestChatScriptMismatch|TestChatWithLanguageRetryKeepsReminderLast|TestChatWatcherAnswers|TestChatEndToEnd)$'`. Expected: PASS.
- [ ] **Step 6: Commit** `feat: the bot no longer opens two replies in a row the same way`.

---

### Task 8: Avoided phrases storage

**Files:**
- Create: `migrations/20261210120000_add_avoid_phrases.sql`, `xenobot/db/presence/avoid.go`, `xenobot/db/presence/avoid_test.go`, `xenobot/db/migrations/avoid_phrases_migration_test.go`
- Modify: `xenobot/db/models/` (the `ChatPresence` model: `AvoidPhrases string`, no `default:` tag), `xenobot/db/presence/repository.go` (`Settings.AvoidPhrases string` with msgpack tag `ap`, read, normalise on read, portable backup field `avoid_phrases` with `omitempty`), `xenobot/modules/presence.go` (`presenceWrites.AvoidPhrases`, `applyPresenceAvoidPhrases`)

**Interfaces:**
- Migration: `ALTER TABLE chat_presence ADD COLUMN IF NOT EXISTS avoid_phrases TEXT NOT NULL DEFAULT '' CONSTRAINT chk_chat_presence_avoid_phrases CHECK (char_length(avoid_phrases) <= 1600);` with a header comment in the style of `20261204120000_add_presence_speaking.sql`.
- Produces (package `presence`):
  - `const AvoidCut, AvoidRetry, AvoidSilent = "cut", "retry", "silent"`, `const MaxAvoidPhrases = 20`.
  - `type AvoidPhrase struct { Action string; Phrase string }`
  - `func ParseAvoidPhrases(stored string) []AvoidPhrase`: lines of `action\tphrase`; unknown actions and malformed lines dropped.
  - `func FormatAvoidPhrases(list []AvoidPhrase) string`
  - `func NormalizeAvoidPhrase(s string) (string, error)`: trims and collapses whitespace, 2 to 60 runes, no line break or tab, `lexguard` clean (`ErrLexicalViolation`), else `ErrInvalidValue`.
  - `func (s Settings) AvoidPhraseList() []AvoidPhrase`
  - `func SetAvoidPhrases(ctx context.Context, chatID int64, list []AvoidPhrase, by int64) error`: validates every entry and the count before any write, column-targeted upsert, drops `chat_presence:<chat>`.
- Modules: `func applyPresenceAvoidPhrases(ctx context.Context, chatID int64, list []presence.AvoidPhrase, by int64) presenceApplyResult`, through `presenceWrites.AvoidPhrases`, like `applyPresenceCharacterCard`.

- [ ] **Step 1: Write the tests**: `TestAvoidPhrases` (parse/format round trip; a 1-rune and a 61-rune phrase refused; a tab refused; a blocked word refused with `ErrLexicalViolation`; 21 entries refused; a write drops the cache key; an old cached value with no `ap` reads as no phrases); `TestAvoidPhrasesMigrationStatements` (database-free, like `TestChatPresencePersonalityMigrationStatements`); `TestAvoidPhrasesMigrationDefaults` (PostgreSQL only, skips locally: default `''`, 1601 characters refused with SQLSTATE 23514 naming the check); extend `TestAllModulesRoundTripEveryMeaningfulField` with one avoided phrase.
- [ ] **Step 2: Run** `go test -tags testtools -race -count=1 -run '^TestAvoidPhrases' ./xenobot/db/presence ./xenobot/db/migrations`. Expected: FAIL.
- [ ] **Step 3: Implement**, add the model to every AutoMigrate list it is already in (no new model), and add `TestAvoidPhrasesMigrationDefaults` to the `-run` list of `make test-postgres-integrity` in the `Makefile`.
- [ ] **Step 4: Run** `go test -tags testtools -race -count=1 ./xenobot/db/presence ./xenobot/db/backup ./xenobot/db/migrations`. Expected: PASS.
- [ ] **Step 5: Commit** `feat: store a group's avoided phrases`.

---

### Task 9: Avoided phrases at runtime

**Files:**
- Create: `xenobot/modules/chat_avoid.go`, `xenobot/modules/chat_avoid_test.go`
- Modify: `xenobot/modules/chat_repeat.go` (`chatStyleRetryOf`), `xenobot/modules/chat_run.go` (after the style retry), `xenobot/modules/chat_chime.go` (after `chatFilterReplyMax` of `say`), `xenobot/utils/chatprompt/reply.go` (`AvoidNote`)

**Interfaces:**
- Consumes: Task 8's `presence.AvoidPhrase`, `Settings.AvoidPhraseList()`; the job's one presence read (`chatJobPresence`).
- Produces:
  - `func chatMatchAvoided(text string, list []presence.AvoidPhrase) (presence.AvoidPhrase, bool)`: first listed phrase found as a whole-word, case-insensitive, Unicode-aware match (word boundary: not a letter, digit or `_` on either side).
  - `func chatCutAvoided(text string, list []presence.AvoidPhrase) string`: removes every `cut` match and collapses the whitespace left behind.
  - `func AvoidNote(phrase string) string` (chatprompt): code-owned, quotes the phrase, asks for a reply that does not use it.
  - `chatStyleRetryOf`: when not repetitive but a `retry` phrase matches, returns the avoid note.
- Conversation flow, after the style retry: a `silent` match returns `chatRunShed` (no send, counted in `chatShedCount`; never `chatRunSilence`, which also closes the active floor); a `retry` match when the style retry is already spent → treated as `cut`; then `chatCutAvoided`; an empty result after cutting also returns `chatRunShed`.
- Chime flow: `silent` → the lane's normal silent answer (cooldowns given back); `retry` → `cut`; empty after cutting → silent.
- Briefs, `/judge`, translations and every other lane are untouched.

- [ ] **Step 1: Write `TestChatApplyAvoidedWholeWords`**: "привіт" matches "Привіт, друже" but not "привітання"; "ok" matches "OK." but not "okay"; a two-word phrase matches across one space; the first listed match wins.
- [ ] **Step 2: Write `TestChatAvoidedReplies`** through `newChatEnv` with the scripted provider: `cut` removes the phrase from the sent reply; `retry` makes one extra call and sends the second answer; `retry` after a repetition retry already happened cuts instead; and `TestChatAvoidedSilentShedsReply`: a `silent` match sends nothing, increments the shed counter, not the failed one, and the breaker shows no failure. `TestChimeAvoided`: a chime `say` with a `retry` phrase is cut, with no extra call; a `silent` phrase silences the chime-in and gives its cooldowns back.
- [ ] **Step 3: Run** `go test -tags testtools -race -count=1 -run '^(TestChatApplyAvoidedWholeWords|TestChatAvoidedReplies|TestChatAvoidedSilentShedsReply|TestChimeAvoided)$' ./xenobot/modules`. Expected: FAIL.
- [ ] **Step 4: Implement.**
- [ ] **Step 5: Run** the new tests plus `'^(TestChatStyleRetry.*|TestChimeProcess|TestChimeEndToEnd|TestChatWatcherAnswers)$'`. Expected: PASS.
- [ ] **Step 6: Commit** `feat: admins can keep phrases out of the bot's replies`.

---

### Task 10: The Avoided phrases settings sub-page

**Files:**
- Create: `xenobot/modules/settings_presence_avoid.go`, `xenobot/modules/settings_presence_avoid_test.go`
- Modify: `xenobot/modules/settings_presence_speaking.go` (one full-width row before the navigation row: `[🚫 Avoided phrases →]`, so Speaking up goes from 7 to 8 rows), `locales/*.yml` (8 files), `xenobot/i18n/settings_locale_test.go` (one limits row per new key)

**Interfaces:**
- Page actions on `pr`, all `PrivateOnly`, every `Validate` requiring the owner field `c`, refused from a group menu and a Staff Group before any read (`settingsPresenceGroupRefused`, `settingsPresenceStaffGate`), like the media screen `pe`:
  - `ya`: open the list (right `settingsRightAdmin`). Body: intro, the numbered list (`N. <code>phrase</code> · action word`, escaped), hint. Buttons: one cell per entry `N` (five per row, opens its screen), `[➕ Add]` while under 20, `Back` to `ps` and `Close`. At 20 entries: 4 entry rows + navigation = 5 rows.
  - `yp`: Add (right `settingsRightChangeInfo`): writes the typed wait of part `y` on page `pr` (`settingsTypedParts`, Cancel `yt` with `t=y`, `WaitEndedKey` `settings_pv_wait_ended`). The typed handler normalises with `presence.NormalizeAvoidPhrase`, refuses a duplicate or a refused phrase keeping the wait, stores it with action `cut` through `applyPresenceAvoidPhrases`, and answers the list as a new message with `settings_pv_saved`. (Author's call: the action is chosen on the entry screen rather than in a second typed step; the spec's "then an action button" is met by the entry screen.)
  - `ye`: entry screen (field `h`, the 8-hex `membermem.NoteHash` of the phrase; right `settingsRightAdmin`): the phrase, its action, `[Cut | Retry | Silent]` with the stored one marked, `[🗑 Delete]`, Back to `ya`, Close.
  - `ys`: set the action (fields `h` and `v` one of `c`, `r`, `s`; right `settingsRightChangeInfo`).
  - `yr`: delete (field `h`; right `settingsRightChangeInfo`), one tap.
  - A hash that no longer names an entry redraws the list with `settings_entries_already_removed`.
- Locale keys (prefix `settings_pv_`): title, intro, hint, action words (3), add button, entry screen line, wait prompt, wait ended, saved, refused (length), refused (duplicate), refused (lexical), the Speaking up row label. Exact wording is the builder's within the style guide.

- [ ] **Step 1: Write the tests**: `TestSettingsAvoided` (open from Speaking up with real presses; add "as an AI" typed; the list shows it with Cut; set Retry; delete); `TestSettingsAvoidedForged` (every code from a group menu, a missing `c`, a bad `v`, a malformed `h`: refused in step 1 with no `getChatMember`); `TestSettingsAuthorityAvoided` (no `can_change_info`: open works, Add/Set/Delete refused with `settings_no_change_info`); `TestSettingsAvoidedStaffGroup`; `TestSettingsAvoidedCallbackBytes` (≤ 64 bytes at a 14-character chat ID); `TestSettingsAvoidedPageFitsEveryLocale` (20 entries of 60 runes, 3800 UTF-16 units, cells ≤ 20 code points); extend `TestPhase37Codes` or add `TestPhase48Codes` listing `ya yp yt ye ys yr` and part `y`; extend the Speaking up row tests from `[1 1 1 1 2 2 2]` to the new widths.
- [ ] **Step 2: Run** `go test -tags testtools -race -count=1 -run '^(TestSettingsAvoided.*|TestSettingsAuthorityAvoided|TestPhase48Codes|TestSettingsSpeaking.*)$' ./xenobot/modules ./xenobot/i18n`. Expected: FAIL.
- [ ] **Step 3: Implement the page, the row and the locale keys.**
- [ ] **Step 4: Run** the same plus `make check-translations`. Expected: PASS.
- [ ] **Step 5: Commit** `feat: Avoided phrases page under Speaking up`.

---

### Task 11: AGENTS.md, docs and the full run

**Files:**
- Modify: `AGENTS.md`, `xenobot/utils/xenopersona/factsheet.go` only if `TestXenopersonaFactSheetMatchesRegistry` asks, generated docs via `make generate-docs`

- [ ] **Step 1: Update AGENTS.md** with: a Phase 48 bullet under Startup and shutdown (zero goroutines, drains and handler groups; 70 s worst case unchanged); the new prompt shape (the `Background` block, lore moved there, `cache_write` in the provider call log, P48-01/P48-02); the persona reminder and example exchanges; continuation rules (P48-05); the style retry and its order after the lexical guard; the rewrite table; the `avoid_phrases` column, its msgpack tag `ap`, its backup field, the `pv` page and its codes, Speaking up at 8 rows; the new tests in the Testing section; `TestLegacyChatFilterOutputs` in the list of never re-recorded goldens; `TestAvoidPhrasesMigrationDefaults` in the PostgreSQL integrity list.
- [ ] **Step 2: Run** `make generate-docs && make check-docs && make check-translations && make lint`. Expected: no drift, no missing keys, no lint findings.
- [ ] **Step 3: Run** `make test`. Expected: PASS with no unexpected skips. (`xenobot/modules` is near its CI time limit; if a shard grows past it, trim the new tests' language and state sweeps to their worst cases, per AGENTS.md, rather than splitting CI.)
- [ ] **Step 4: Commit** `docs: AGENTS.md for Phase 48`.
- [ ] **Step 5: Push** the branch and open the Phase 48 pull request (Release Notes: the background cache, example exchanges, finished briefs, the repetition guard and Avoided phrases).
