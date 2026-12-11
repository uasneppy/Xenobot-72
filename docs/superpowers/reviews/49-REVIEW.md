---
phase: 49-longer-memory
reviewed: 2026-12-11T19:33:07Z
depth: standard
iteration: 1
diff_base: 03cb2f51
files_reviewed: 87
files_reviewed_list:
  - Makefile
  - migrations/20261211120000_add_summaries_and_lorebook.sql
  - xenobot/db/backup/backup.go
  - xenobot/db/backup/backup_test.go
  - xenobot/db/backup/lorebook_backup_test.go
  - xenobot/db/backup/presence_summaries_test.go
  - xenobot/db/backup/roundtrip_test.go
  - xenobot/db/backup/testmain_test.go
  - xenobot/db/backup/types.go
  - xenobot/db/cache/local.go
  - xenobot/db/cache/local_test.go
  - xenobot/db/lorebook/repository.go
  - xenobot/db/lorebook/repository_test.go
  - xenobot/db/lorebook/testmain_test.go
  - xenobot/db/migrations/long_memory_migration_test.go
  - xenobot/db/models/chat_presence.go
  - xenobot/db/models/longmemory.go
  - xenobot/db/presence/remembers.go
  - xenobot/db/presence/remembers_test.go
  - xenobot/db/presence/repository.go
  - xenobot/db/topicsummary/repository.go
  - xenobot/db/topicsummary/repository_test.go
  - xenobot/db/topicsummary/testmain_test.go
  - xenobot/i18n/settings_locale_test.go
  - xenobot/modules/chat.go
  - xenobot/modules/chat_aiforget.go
  - xenobot/modules/chat_aiforget_test.go
  - xenobot/modules/chat_avoid.go
  - xenobot/modules/chat_avoid_test.go
  - xenobot/modules/chat_chime.go
  - xenobot/modules/chat_chime_test.go
  - xenobot/modules/chat_continue.go
  - xenobot/modules/chat_continue_test.go
  - xenobot/modules/chat_forget_test.go
  - xenobot/modules/chat_guard.go
  - xenobot/modules/chat_log.go
  - xenobot/modules/chat_prompt.go
  - xenobot/modules/chat_repeat.go
  - xenobot/modules/chat_repeat_test.go
  - xenobot/modules/chat_run.go
  - xenobot/modules/chat_settings.go
  - xenobot/modules/chat_settings_test.go
  - xenobot/modules/chat_summary.go
  - xenobot/modules/chat_summary_test.go
  - xenobot/modules/chat_watch.go
  - xenobot/modules/longmemory_e2e_test.go
  - xenobot/modules/longmemory_safety_test.go
  - xenobot/modules/lorebook_match.go
  - xenobot/modules/lorebook_match_test.go
  - xenobot/modules/lorebook_run.go
  - xenobot/modules/lorebook_run_test.go
  - xenobot/modules/presence.go
  - xenobot/modules/presence_remembers_test.go
  - xenobot/modules/settings_backup.go
  - xenobot/modules/settings_backup_test.go
  - xenobot/modules/settings_input.go
  - xenobot/modules/settings_list.go
  - xenobot/modules/settings_list_input.go
  - xenobot/modules/settings_list_locale_test.go
  - xenobot/modules/settings_lorebook.go
  - xenobot/modules/settings_lorebook_entry_test.go
  - xenobot/modules/settings_lorebook_test.go
  - xenobot/modules/settings_main_test.go
  - xenobot/modules/settings_phase18_test.go
  - xenobot/modules/settings_phase19_test.go
  - xenobot/modules/settings_phase29_test.go
  - xenobot/modules/settings_phase30_test.go
  - xenobot/modules/settings_phase33_test.go
  - xenobot/modules/settings_presence_avoid_test.go
  - xenobot/modules/settings_presence_community_test.go
  - xenobot/modules/settings_presence_gestures_test.go
  - xenobot/modules/settings_presence_personality.go
  - xenobot/modules/settings_presence_personality_test.go
  - xenobot/modules/settings_presence_remembers.go
  - xenobot/modules/settings_presence_remembers_test.go
  - xenobot/modules/settings_presence_remembers_view_test.go
  - xenobot/modules/settings_presence_rituals_test.go
  - xenobot/modules/settings_presence_speaking_test.go
  - xenobot/modules/showsup_stats.go
  - xenobot/modules/showsup_stats_test.go
  - xenobot/modules/test_harness_test.go
  - xenobot/utils/chatprompt/chatprompt.go
  - xenobot/utils/chatprompt/lorebook.go
  - xenobot/utils/chatprompt/summary.go
  - xenobot/utils/chatprompt/summary_test.go
  - xenobot/utils/xenopersona/factsheet.go
findings:
  critical: 0
  warning: 7
  info: 4
  total: 11
status: issues_found
---

# Phase 49: Code Review Report

**Reviewed:** 2026-12-11T19:33:07Z
**Depth:** standard
**Files Reviewed:** 87
**Status:** issues_found

## Summary

Reviewed the Phase 49 diff at `b87c4dcc` against spec §49/P49-01..10, the plan's Global Constraints and Review Focus, and AGENTS.md Phase 49 bullets. All 28 non-test files were read in full at `b87c4dcc` plus their called helpers; the 59 test files were reviewed by diff skim plus full reads of the load-bearing tests (CAS lane, aiforget authority, lorebook placement/watcher), so no area was unread but test-file depth is skim-level outside those. Traced and found sound: `/aiforget` authority including anonymous-admin re-entry (`chat_aiforget.go:151-183`, `bot_updates.go` proof-tap reconstruction), injection framing (`chatprompt.Clean`+`defangAuthority`+labels, Background/User only), log-score/history/thread keying, and byte-identical request *bytes* when summaries/lorebook are absent. The provable defects cluster on races the pinned tests do not cover: a residual summary-CAS window when no row exists yet, lorebook cap/title races, timing-state read-modify-write, and a watcher Redis read per message that the pinned test cannot see because the test cache is in-memory. No CRITICAL was provable; one suspicion (sticky bypassing chance) is treated as intended sticky semantics and not reported. Review method: `gsd-code-reviewer` role via the generic-agent workaround, with every finding re-verified against source by the parent before this file was written. Scope is `*.go`/`*.sql`/`Makefile` changed in `03cb2f51..b87c4dcc`.

## Warnings

### WR-01: Summary CAS can resurrect a forgotten message when no row exists yet

**File:** `xenobot/modules/chat_summary.go:498`
**Issue:** `chat_summary.go:498-508` re-checks switches and markers, then calls `topicsummary.ReplaceIf`. `xenobot/db/topicsummary/repository.go:71-85`: when no row exists and `expected` is empty, the CAS *creates* the row. A `/aiforget` or `/forgetme` (or switch Off, `applyPresenceDataSwitch` writes off then wipes) landing after the recheck at line 502 but before the commit deletes nothing (no row), so the create succeeds with text summarised from the forgotten input, and the next run then feeds that row back as previous summary, making the leak durable. The existing-row case is safe (delete makes CAS fail at repository.go:72/90), and the pinned interleavings landing *inside the provider call* are caught — this is only the post-recheck window (last per-user `chatForgottenAt` GETs in `chatSummaryCheckInputMarkers`, chat_summary.go:342-357, widen it). Review Focus 1 says "must never undo".
**Fix:** after `ReplaceIf` reports `applied`, re-read markers+switches and `DeleteThread` if now triggered (post-write undo, the pattern `chatMemoryUndoIfForgotten` already uses in chat_memory.go). Ordering closes it: either the forgetter's delete lands after the commit, or the lane's post-check sees the marker (written first by `/aiforget`) and deletes.

### WR-02: Conversation watcher pays a Redis read per member message for every group; pinned "zero Redis commands" test is hollow

**File:** `xenobot/modules/chat_watch.go:79`
**Issue:** `chat_watch.go:79-80` calls `lorebookCountChatMessage` for every non-bot message; `xenobot/modules/lorebook_run.go:46` calls `lorebookGetFor` = `lorebook.Get`. `lorebook.Get` goes through `cache.GetFromCacheOrLoad`; `chat_lorebook` is `skipLocal` (`xenobot/db/cache/local.go` classification list: "must reach every replica at once"), so the local LRU is nilled (`loader.go:64-66`) and every call does a Redis GET (loader.go:81-83), plus a DB load on the 30-minute TTL expiry. This contradicts spec §49.3 ("so other groups pay no Redis call") and Review Focus 5. `lorebook_run_test.go:195-219` asserts zero watcher Redis commands via miniredis `CommandCount`, but modules tests install an in-memory cache store (`test_harness_test.go:306` `SetMarshal(...newModuleMemoryStore())`) while production uses a Redis store (`InitCache`), so the GET never reaches miniredis and the test passes vacuously for the cache layer.
**Fix:** memoize `HasTimed` per chat in-process with a short TTL (e.g. 30s) consulted by `lorebookCountChatMessage`, so the watcher pays Redis only on memo miss; and make the test count commands against a Redis-backed cache store or stub-assert the memo.

### WR-03: Lorebook Add (and Update rename check) races: duplicate titles and the 50-entry cap are not enforced under concurrency

**File:** `xenobot/db/lorebook/repository.go:270`
**Issue:** Inside a default-isolation transaction it `Pluck`s titles (plain SELECT, no row lock), checks `EqualFold` duplicates and `len < MaxEntries` in Go, then inserts with `OnConflict{DoNothing:true}` — which only guards the *case-sensitive* unique index `uk_chat_lorebook_title`. Two concurrent adds (two admins finishing step 2 together) both pass the checks: "Bunker" + "bunker" both insert, and two inserts at 49 entries yield 51. The DB has no count CHECK and no lower(title) unique index (migration lines 41-46), so both spec invariants (unique case-insensitive title; max 50/group) break. Same check-then-write shape in `Update` at repository.go:328-336.
**Fix:** take `pg_advisory_xact_lock` keyed by chat ID inside the Add/Update transaction before the Pluck (SQLite tests: a `SELECT ... FOR UPDATE` on a parent row or serialized writer), and/or add a unique index on `(chat_id, lower(title))`.

### WR-04: Redelivered message update re-logs an `/aiforget`-ed message (marker checked only on the edit path)

**File:** `xenobot/modules/chat_log.go:497`
**Issue:** The tombstone is consulted only when `ctx.EditedMessage != nil`; the new-message branch calls `chatLogRecord`, whose insert script ZADDs the entry at the message-ID score. A redelivered update for the same message ID (webhook retry / polling offset not acked after a crash) arriving after `/aiforget` deleted the entry re-inserts it, defeating the 7-day marker whose stated purpose is that "every writer reads before it stores text from that message" (spec §49.2). The summary lane then reads it back (its marker filter drops it pre-call, but briefs/other log readers see it).
**Fix:** apply the same `chatSummaryAIForgotten` fail-closed check before `chatLogRecord` in the non-edited branch.

### WR-05: Lorebook timing state is a non-atomic read-modify-write of the whole hash

**File:** `xenobot/modules/lorebook_run.go:93`
**Issue:** `lorebook_run.go:93-104` loads counter+hash, matches, then saves; `lorebook_run.go:171-176` saves by `DEL` + `HSET` of the entire snapshot. Two concurrent replies in one topic (parallel chat workers, or two replicas) each load the same snapshot; the last save clobbers the other's `Until`/`Cool`/`Base` changes, so sticky/cooldown/delay windows are lost or resurrected. Counter GET (line 117) and HGETALL (line 125) are also separate reads, so the snapshot can be internally inconsistent.
**Fix:** save only the diff against the loaded snapshot (`HSET` changed fields, `HDEL` removed fields) instead of DEL+HSET-all; that removes cross-entry clobbering (same-entry races remain but set the same deadline from the same counter).

### WR-06: Summary acceptance filters are over-broad and can starve summaries indefinitely

**File:** `xenobot/modules/chat_summary.go:319`
**Issue:** `chat_summary.go:319-323` rejects when total digit *characters* ≥ 7 (`chatMemoryDigits = \d`, chat_memory.go:613) or when the text whole-word-matches any name in `run.names`. Dates/times alone trip the digit rule ("meet on 2026-12-12 at 18:00" = 12 digit chars) — the headline use case (plans/decisions with dates) is rejected every run. Names are built from the *entire* ring, not the input (`chat_summary.go:413-424`, `chatLogSince(...,0)`), so a member named "Will"/"May"/"Mark" anywhere in the last 1000 log lines blocks any summary containing that common word (case-insensitive whole-word via `chatLoreNamesMember`).
**Fix:** count a *run* of ≥7 consecutive digits (phone/ID shape) instead of total digit chars, and build the names list from the selected input entries only (or drop the names check where the name is also a common word — at minimum scope it to input authors).

### WR-07: Lorebook entry edits are full-row read-modify-write; concurrent edits silently lose each other

**File:** `xenobot/modules/settings_lorebook.go:497`
**Issue:** `settingsLorebookRunSet` (settings_lorebook.go:497-502) and `settingsLorebookTyped` (:646-654) read the whole entry, mutate one field, and call `lorebook.Update`, which writes every column (repository.go Updates map). Admin A cycling Chance while Admin B cycles Sticky (or types keys) — both read the same snapshot and the second `Update` overwrites the first's change with no error. Presence settings avoid exactly this with column-targeted setters (AGENTS Data section).
**Fix:** add column-targeted update(s) for the entry fields (`UpdateField` per control/keys) used by RunSet/Typed, or optimistic concurrency on `updated_at` with a redraw on conflict.

## Info

### IN-01: The 150-word summary limit is instructed but never enforced

**File:** `xenobot/utils/chatprompt/summary.go:55`
**Issue:** Spec §49.1/plan pinned "at most 150 words"; `ParseSummaryJSON` (summary.go:55-72) and `chatSummaryAccept` (chat_summary.go:311-326) enforce only ≤1500 runes — a compliant 200+-word, 1400-rune answer is stored.
**Fix:** add a word-count check (≤150 words after cleaning) in `ParseSummaryJSON` or `chatSummaryAccept`.

### IN-02: Delay-after-edit is defeated by sticky bypass and by second-granularity `UpdatedUnix`

**File:** `xenobot/modules/lorebook_match.go:125`
**Issue:** `lorebook_match.go:125-133` appends sticky candidates and `continue`s before the cooldown (:135) and delay (:138) checks, so an entry edited to add `Delay` keeps firing through an open sticky window; editing never clears the Redis timing hash. `Entry.UpdatedUnix` is `row.UpdatedAt.Unix()` (`xenobot/db/lorebook/repository.go:484`, seconds), and delay reset compares it at lorebook_match.go:92 — an edit within the same second as creation/last edit does not reset the delay base.
**Fix:** check delay (and cooldown) before the sticky bypass, or clear the entry's timing fields on Update; carry full `UpdatedAt` precision for the base comparison.

### IN-03: With timing state unavailable, delay-gated entries never fire instead of plain-matching

**File:** `xenobot/modules/lorebook_run.go:93`
**Issue:** When `client == nil` or `lorebookLoadTiming` fails, timing stays zero; then `lorebook_match.go:98` computes `delayMet = (0-0 >= Delay) = false` for every `Delay > 0` entry. Spec §49.3: "no Redis means no timed effects, plain matching still works" — currently a Redis outage silently disables all delay entries (the book still loads from DB via the cache loader).
**Fix:** pass an explicit `timingOK` with the loaded state and treat delay as met (ignore it) when timing is unavailable.

### IN-04: Wrong refusal text for lexical violations in lorebook typed/add paths

**File:** `xenobot/modules/settings_lorebook.go:618`
**Issue:** Any `Normalize` error in `settingsLorebookTyped` — including `ErrLexicalViolation` from `normalizeKeys`' lexguard check — is refused with `settings_lb_refuse_key_long`. `settingsLorebookApplyPlain` (settings_lorebook.go:194-198): any `ErrInvalidEntry` (lexguard-blocked title/content included, since `ErrLexicalViolation` wraps it) is refused as "content too long".
**Fix:** branch on `errors.Is(err, lorebook.ErrLexicalViolation)` and show the generic refusal/blank text instead of the length text.

---

_Reviewed: 2026-12-11T19:33:07Z_
_Reviewer: the agent (gsd-code-reviewer, generic-agent workaround)_
_Depth: standard_
