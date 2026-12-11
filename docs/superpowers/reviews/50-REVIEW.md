---
phase: 50-recall
reviewed: 2026-12-11T19:33:07Z
depth: standard
iteration: 1
diff_base: b87c4dcc
files_reviewed: 67
files_reviewed_list:
  - Makefile
  - migrations/20261212120000_add_recall_and_knowledge.sql
  - xenobot/config/config.go
  - xenobot/config/config_pure_test.go
  - xenobot/db/backup/backup.go
  - xenobot/db/backup/recall_clear_test.go
  - xenobot/db/backup/testmain_test.go
  - xenobot/db/chatconv/repository.go
  - xenobot/db/chatconv/repository_test.go
  - xenobot/db/knowledgebase/repository.go
  - xenobot/db/knowledgebase/repository_test.go
  - xenobot/db/knowledgebase/testmain_test.go
  - xenobot/db/migrations/recall_migration_test.go
  - xenobot/db/models/chat_conversation.go
  - xenobot/db/models/recall.go
  - xenobot/db/models/types.go
  - xenobot/db/recall/repository.go
  - xenobot/db/recall/repository_test.go
  - xenobot/db/recall/testmain_test.go
  - xenobot/i18n/settings_locale_test.go
  - xenobot/modules/chat.go
  - xenobot/modules/chat_aiforget.go
  - xenobot/modules/chat_caption.go
  - xenobot/modules/chat_caption_test.go
  - xenobot/modules/chat_forget_test.go
  - xenobot/modules/chat_log.go
  - xenobot/modules/chat_memory.go
  - xenobot/modules/chat_memory_test.go
  - xenobot/modules/chat_prompt.go
  - xenobot/modules/chat_recall.go
  - xenobot/modules/chat_recall_query.go
  - xenobot/modules/chat_recall_query_test.go
  - xenobot/modules/chat_recall_test.go
  - xenobot/modules/chat_run.go
  - xenobot/modules/chat_settings.go
  - xenobot/modules/recall_e2e_test.go
  - xenobot/modules/recall_safety_test.go
  - xenobot/modules/settings_chat.go
  - xenobot/modules/settings_chat_test.go
  - xenobot/modules/settings_knowledge.go
  - xenobot/modules/settings_knowledge_test.go
  - xenobot/modules/settings_list_input.go
  - xenobot/modules/settings_lorebook.go
  - xenobot/modules/settings_lorebook_test.go
  - xenobot/modules/settings_menu_test.go
  - xenobot/modules/settings_phase18_test.go
  - xenobot/modules/settings_phase19_test.go
  - xenobot/modules/settings_phase29_test.go
  - xenobot/modules/settings_phase30_test.go
  - xenobot/modules/settings_phase33_test.go
  - xenobot/modules/settings_presence_avoid_test.go
  - xenobot/modules/settings_presence_community_test.go
  - xenobot/modules/settings_presence_gestures_test.go
  - xenobot/modules/settings_presence_remembers_test.go
  - xenobot/modules/settings_presence_remembers_view_test.go
  - xenobot/modules/settings_presence_rituals_test.go
  - xenobot/modules/settings_presence_speaking_test.go
  - xenobot/modules/settings_test.go
  - xenobot/modules/showsup_stats.go
  - xenobot/modules/showsup_stats_test.go
  - xenobot/modules/showsup_worker.go
  - xenobot/modules/test_harness_test.go
  - xenobot/utils/chatprompt/caption.go
  - xenobot/utils/chatprompt/recall.go
  - xenobot/utils/chatprompt/recall_test.go
  - xenobot/utils/gemini/embed.go
  - xenobot/utils/gemini/embed_test.go
findings:
  critical: 1
  warning: 6
  info: 6
  total: 13
status: issues_found
---

# Phase 50: Code Review Report

**Reviewed:** 2026-12-11T19:33:07Z
**Depth:** standard
**Files Reviewed:** 67
**Status:** issues_found

## Summary

All 29 non-test files were read in full (plus traced helpers: `chatSummaryCheckInputMarkers`, `chatLogEditScript`, `chatExtractFrameRef`/`raidAIPhotoRef`, `downloadTelegramFileBytes`, `chatConverse`, marker write ordering in `forgetMe`/`aiForget`, backup cascades, gemini `exec`/`send`); the 38 test files were reviewed via diffs, test inventories, and targeted sections. The marker-safe store path, injection framing (User-only, `Clean`+`defangAuthority`), inert-without-key gates, byte-identical-off prompt path, and every spec-named deletion path are present and mostly sound. The provable defects concentrate on the knowledge-base embed pipeline (silent permanent shedding at queue capacity, a gate weaker than the worker gate), a caption read-modify-write race, an unbounded full-table load on every forget path, and a query-path forget window. One early suspicion (single log line overflowing the 1,200-rune chunk cap) was traced and cleared: log text is capped at 400 runes (`chat_log.go:36`), so formation stacks cannot exceed the cap; it is not listed. No PostgreSQL or test execution was performed in this review (read-only mandate); PG-specific behavior is assessed from source only. Review method: `gsd-code-reviewer` role via the generic-agent workaround (no typed agent in this runtime), with every finding re-verified against source by the parent before this file was written. Scope is `*.go`/`*.sql`/`Makefile` changed in `b87c4dcc..6cdc2511`; locale/docs/persona changes are outside the computed set.

## Critical Issues

### CR-01: Knowledge chunk embeddings shed permanently at queue capacity, under a false success notice

**File:** `xenobot/modules/settings_knowledge.go:280`
**Issue:** Knowledge-base chunk embeddings are shed permanently whenever the embed queue fills, with no retry and a false success notice. The typed door offers every chunk synchronously and discards the result (`chatEmbedOffer(...)` then `sendSavedList(... "settings_kb_saved")`). `chatEmbedEnqueue` (`xenobot/modules/chat_recall.go:267`) is a non-blocking send on a 32-slot queue with one worker; a full queue sheds (counted `shed`, debug-logged by IDs) and returns `false`, which no caller checks. Chunking (`xenobot/db/knowledgebase/repository.go:85`, step 1,350 runes) turns a maximum 200 KB ASCII document into ~152 chunks, and anything over ~43 KB already exceeds 32 chunks. The offer loop runs in microseconds while the single worker embeds one chunk per provider call, so at most one or two offers drain during the loop: for a 152-chunk document at least ~118 chunks are guaranteed shed. Unlike recall tasks (re-derived from `recall.NewestLastID` on the next log message), nothing ever re-offers knowledge chunks — `Candidates` (`repository.go:203`) only returns chunks with a full embedding, so shed chunks are silently unsearchable forever, while the admin was told the document saved. The same loss occurs on budget-cap and switch-off sheds in the worker (`chat_recall.go:291`, `chatEmbedReserve`).
**Fix:** Make knowledge offers reliable: check `chatEmbedOffer`'s result and retry with backoff in a background goroutine (bounded by draining), or add a re-offer sweep for chunks with empty embeddings, and only send the saved notice (or a "still embedding" variant) once offers are accepted.

## Warnings

### WR-01: Knowledge gates are weaker than the embed worker gate

**File:** `xenobot/modules/settings_knowledge.go:136`, `xenobot/modules/settings_knowledge.go:252`
**Issue:** Both the Add gate and the typed-door re-check test only `RecallEnabled` plus the API key. The worker (`xenobot/modules/chat_recall.go:291`) additionally requires `Enabled` and `LogEnabled` via `chatRecallSwitchesOn` (`chat_recall.go:132`). The weaker state is reachable: `applyChatEnabled` Off (`xenobot/modules/chat_settings.go:214`) and `applyChatLog` Off (`chat_settings.go:301`) delete stores but never clear the stored `recall_enabled` column, so "Conversations off (or Log off) with recall stored on" is a normal state. In it, the gate passes, the document stores, the worker sheds every chunk (`chat_recall.go:291`), and the saved notice still fires — the document then stays unembedded even after Conversations/Log are turned back on (no re-offer path exists, see CR-01).
**Fix:** Gate Add and the typed re-judgement on the full live predicate (`Enabled && LogEnabled && RecallEnabled`, fresh read, Staff fail-closed) instead of `RecallEnabled` alone; optionally clear `recall_enabled` when Conversations or Log goes off.

### WR-02: Caption read-modify-write can revert a concurrent message edit

**File:** `xenobot/modules/chat_caption.go:265`, `xenobot/modules/chat_caption.go:285`
**Issue:** The caption lane reads the whole log entry (`chatLogEntryAt`, line 265), rewrites `entry.Media`, and writes the entire stale entry back with `chatLogEditScript` (line 285). That script's only guard is existence (`xenobot/modules/chat_log.go:90`: `if #old == 0 then return 0 end`) — it does not compare against the entry that was read. If the author edits the message between the read and the write, `chatLogEdit` (`chat_log.go:118`) correctly stores the new text with `Edited=true`; the caption write then overwrites it with the pre-edit text and `Edited=false`, silently corrupting the log entry (the description itself survives). The absent-entry case is safe (script returns 0), which is the only interleaving the lane tests.
**Fix:** Use a compare-and-swap edit script that requires the current ring member to equal the raw JSON that was read (retry the read-modify-write a bounded number of times on mismatch), so a concurrent edit either wins or is re-read before the tag is applied.

### WR-03: A chunk deleted after the reply job filled its fields is still quoted in that reply

**File:** `xenobot/modules/chat_run.go:518`, `xenobot/modules/chat_recall_query.go:118`
**Issue:** `chatFillRecallForJob` runs at `chat_run.go:518`, before `chatLoadMediaForJob` at line 519, and copies chunk texts into `job.recallChunks`; `chatBuildRequest` only consumes them later (`chat_prompt.go:284` wrapping). Media downloading in between takes seconds, and `chatRecallForReply` performs no marker or existence re-check on the fetched texts. A `/aiforget` tombstoning a message in one of those chunks during that window (its delete runs at `chat_aiforget.go:224`) therefore does not stop the in-flight reply from carrying the forgotten chunk — the one path the spec's "a forgotten message must never come back through recall" was meant to close end-to-end. The window is narrow but fully inside normal operation (any reply with media attachments).
**Fix:** Move `chatFillRecallForJob` after `chatLoadMediaForJob`, and/or re-validate at build time: re-read the tombstone/forget markers for the selected chunks' message IDs and drop any chunk now marked before wrapping.

### WR-04: Every forget path loads all of a chat's chunk rows, embeddings included

**File:** `xenobot/db/recall/repository.go:176`
**Issue:** `deleteHolding` does `tx.Where("chat_id = ?", chatID).Find(&rows)` over models that include `Text` and the 3,072-byte `Embedding`, inside one transaction, just to find the rows holding one user/message. It backs `/forgetme` (`chat.go` `chatRecallDeleteByUser`), every `/aiforget` (`chat_aiforget.go:224`, even when the message is in no chunk), and every seen leave. A busy group accumulates chunks for the full 90-day retention (order of 10^5 rows), making each of these calls load hundreds of MB and risk ctx timeout (`chatMemoryReadTimeout` bounds both callers). Worse, when the delete fails the user is told "failed" but the chunks remain — and the query path reads `Candidates` directly with no marker check (`chat_recall_query.go:119`), so the forgotten content stays recallable until the sweep. Correctness of the filter never needed the payload columns.
**Fix:** Select only `id, msg_ids, user_ids` in the scan (or page IDs in batches), and delete in batches; embeddings and text should never be loaded for a deletion predicate.

### WR-05: The 5-document cap is raced by concurrent adds

**File:** `xenobot/db/knowledgebase/repository.go:116`
**Issue:** `Add` counts the chat's documents and inserts inside a default-isolation transaction (`repository.go:114`); on PostgreSQL READ COMMITTED a plain `Count` takes no lock, so two admins adding a document to the same group at the same time can both observe 4 and both insert, storing a 6th document in violation of the spec's hard "at most 5" (the Settings Add gate count at `settings_knowledge.go:142` is equally racy and is not authoritative). The store tx is the only enforcement point, and it enforces nothing against a concurrent writer.
**Fix:** Serialize adds per chat inside the transaction (e.g. `SELECT … FOR UPDATE` on the chat's `chat_conversations` row, or a transaction-scoped advisory lock keyed by chat ID on PostgreSQL) before counting.

### WR-06: Spoiler photos are captioned, defeating the spoiler

**File:** `xenobot/modules/chat_caption.go:70`
**Issue:** Spoiler photos are captioned, defeating the spoiler. `chatCaptionRef`'s photo branch (line 75) goes straight to `raidAIPhotoRef`, which has no spoiler notion, and no `HasMediaSpoiler` check exists anywhere in the caption path — unlike `chatExtractChimeMediaRef`, which explicitly refuses spoilers (`xenobot/modules/chat_media.go:481`). The resulting description is written into the public log tag (`chat_caption.go:283`) and from there reaches briefs, the summary, ambient context and recall chunks, i.e. the hidden content is disclosed in text to every bot-context reader. The plan's Task 8 test list expected "a spoiler photo yields none"; `chat_caption_test.go` contains no spoiler case, so the deviation is also untested.
**Fix:** Return `false` from `chatCaptionRef` when `msg.HasMediaSpoiler` is set, and add the planned spoiler case to `TestChatCaptionRef`.

## Info

### IN-01: The marker-race re-embed spends a second provider call without a second budget reservation

**File:** `xenobot/modules/chat_recall.go:359`
**Issue:** `emb:b` is reserved once (line 344); when the second marker read drops lines, line 359 embeds the rebuilt text again unreserved. The plan describes the extra call, but the plan's own Global Constraint ("every store-path embed reserves `emb:b`") and the bill bound in Review Focus 3 are violated on exactly the raced path (adversarially, a member timing `/forgetme` repeatedly could double-spend, bounded by marker churn).
**Fix:** Reserve again before the re-embed (shed on cap), or record the exception in AGENTS.md as built.

### IN-02: Three new repository tests never run against PostgreSQL

**File:** `Makefile:74`
**Issue:** The PostgreSQL integrity target lists both new packages but its anchored `-run` regex names only `TestRecallMigrationDefaults|TestRecallRepository`, so `TestKnowledgeBaseRepository` (`xenobot/db/knowledgebase/repository_test.go:86`), `TestRecallRepositorySweepAndClamp` (`xenobot/db/recall/repository_test.go:117`) and `TestVectorValueScan` (`repository_test.go:144`) never execute against PostgreSQL — the KB BYTEA write/read path in particular is only ever exercised on SQLite.
**Fix:** Add the three test names to the regex.

### IN-03: The planned `settings_chat_captions_status` body line was never built

**File:** `xenobot/modules/settings_chat.go:191`
**Issue:** The status block renders log/memory/recall lines but no captions status, and the key exists nowhere in code or locales. Parent verification: this was a deliberate fit decision during the build (the page had no 3800-unit headroom for another status line in most locales; the toggle button's state icon still conveys the switch, and the captions notice is on the page). It is a plan deviation, not a functional break.
**Fix:** Add the status line and key in all 8 locales if the page ever gains the room, or strike it from the plan.

### IN-04: The reply path embeds before checking whether anything is stored

**File:** `xenobot/modules/chat_recall_query.go:176`
**Issue:** `chatFillRecallForJob` embeds first (line 176) and only then reads candidates (`chatRecallForReply` line 119, `chatKnowledgeForReply` line 148). A recall-on group with an empty store spends an embed per reply (the 10-minute hash cache only helps repeats). The plan specified this order, but reading the candidate lists first and skipping the embed when both are empty is a strictly cheaper equivalent.
**Fix:** Fetch candidates before embedding; embed only if at least one list is non-empty.

### IN-05: The album gate is consumed before the enqueue

**File:** `xenobot/modules/chat_caption.go:131`
**Issue:** `chatCaptionAfterLog` does `SetNX` on the `cap:album` key (line 133) and only then offers the task; if the queue is full the offer sheds (`chat_caption.go:175`) and the album's single caption chance is lost for the 10-minute gate TTL (later album items are refused by the gate).
**Fix:** Acceptable as-is only if documented; otherwise release the gate key on shed (compare-and-delete) so a later album item can offer.

### IN-06: Any `NormalizeDoc` error is reported as the title refusal

**File:** `xenobot/modules/settings_knowledge.go:236`
**Issue:** Any `NormalizeDoc` error in the typed door is reported as the title refusal (`settings_kb_refuse_title`), including errors that are not about the title — e.g. an empty downloaded file with a valid file-name title passes the checks at lines 224–235 and fails inside `NormalizeDoc`, telling the admin the title (max 40) is the problem. The wait is correctly kept; only the reason is wrong.
**Fix:** Branch on the refusal cause (empty/too-large/non-UTF-8 already checked above; map the remainder by re-validating the specific condition) or add distinct error values in `NormalizeDoc`.

---

_Reviewed: 2026-12-11T19:33:07Z_
_Reviewer: the agent (gsd-code-reviewer, generic-agent workaround)_
_Depth: standard_
