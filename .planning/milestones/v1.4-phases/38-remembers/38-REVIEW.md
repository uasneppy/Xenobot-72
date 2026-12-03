---
phase: 38-remembers
reviewed: 2026-12-01T21:57:15Z
depth: deep
files_reviewed: 33
files_reviewed_list:
  - AGENTS.md
  - Makefile
  - locales/en.yml
  - locales/uk.yml
  - main.go
  - migrations/20261205120000_add_remembers.sql
  - xenobot/db/backup/backup.go
  - xenobot/db/backup/types.go
  - xenobot/db/followup/repository.go
  - xenobot/db/grouplore/repository.go
  - xenobot/db/membermem/repository.go
  - xenobot/db/models/chat_followup.go
  - xenobot/db/models/chat_group_lore.go
  - xenobot/db/models/chat_presence.go
  - xenobot/db/presence/remembers.go
  - xenobot/db/presence/repository.go
  - xenobot/modules/chat.go
  - xenobot/modules/chat_chime.go
  - xenobot/modules/chat_followup_worker.go
  - xenobot/modules/chat_followup_worker_testtools.go
  - xenobot/modules/chat_log.go
  - xenobot/modules/chat_lore.go
  - xenobot/modules/chat_memory.go
  - xenobot/modules/chat_prompt.go
  - xenobot/modules/chat_run.go
  - xenobot/modules/chat_settings.go
  - xenobot/modules/greetings.go
  - xenobot/modules/presence.go
  - xenobot/modules/settings_presence.go
  - xenobot/modules/settings_presence_personality.go
  - xenobot/modules/settings_presence_remembers.go
  - xenobot/utils/chatprompt/followup.go
  - xenobot/utils/chatprompt/lore.go
findings:
  critical: 1
  warning: 4
  info: 7
  total: 12
  necessity: 0
status: issues_found
---

# Phase 38: Code Review Report

**Reviewed:** 2026-12-01T21:57:15Z
**Depth:** deep
**Files Reviewed:** 33
**Status:** issues_found

## Summary

I reviewed the Phase 38 production diff (`git diff 42af151e..HEAD` over the listed files) against the design spec, its binding Opus review notes and AGENTS.md. I followed the call chains across the import graph: notes writer, follow-up store, worker, repositories, settings page, leave hooks, backup and presence.

Most of the design is implemented as written and holds up. The conditional claim, the stale release, the gate scripts, the hash tags, the migration shape, the language handling of the follow-up line, the shutdown wiring and the caps all match the spec. Lore stays in the user text, framed as untrusted.

Four problems are proven:

- **Forget race (Critical, CR-01).** A notes or follow-up writer that was queued or running when the member sent `/forgetme` or left writes that member's data back. The follow-up is then asked about in public.
- **Expired notes come back (WR-01).** `membermem.Touch` revives notes past the 180-day expiry. I proved this with an overlay test.
- **Second send after a fault (WR-02).** A sent follow-up whose `Complete` fails, or a process crash right after the send, is sent a second time.
- **Page over its cap (WR-04).** The Conversations page goes past the 3800-unit cap in French, Spanish and Portuguese. I measured this with an overlay probe over every stored state.

Separately, `/reset` and `/import` of the presence module leave the lore and follow-up data out of step with its switch (WR-03).

Necessity: I read `necessity-review.md`. No finding qualifies: every guard I looked at sits on a trust boundary or is a test seam.

Verification method: I ran two throwaway tests through `go test -overlay` from the scratchpad. No repository file was edited.
- `TestZZTouchRevivesStale` in `xenobot/db/membermem`: a 181-day-old row reads as none, then `Touch`, then `Get` returns `[Old secret note]`.
- `TestZZProbeChatPage` in `xenobot/modules`: `renderSettingsChat` over 3 providers × 8 switch masks × 2 audiences × 3 server configurations × 8 locales.

## Critical Issues

### CR-01: A notes/follow-up writer queued or running across `/forgetme` or a leave writes the member's data back (follow-up then asked in public)

**File:** `xenobot/modules/chat_memory.go:321`, `:371-393`, `:397-411`, `:238-246`; `xenobot/modules/chat.go:183-184`; `xenobot/db/membermem/repository.go:165-195`; `xenobot/modules/chat_followup_worker.go:494-503`

**Issue:** The writer task is queued when the reply is sent. The queue holds 16 jobs and has one worker, and each job runs up to `chatMemoryJobTimeout` (50 s), so a task can wait many minutes. The member's existing notes are read only when the job runs (`existing, err := membermem.Get(...)`, line 321). No path in the writer knows that the member was forgotten after the source message:

1. **Follow-ups have no guard at all.** On the `unchanged` path (line 389-392), and after an applied notes write (line 409-411), `chatFollowupStoreFresh` re-checks only the two switches before calling `followup.Add`. Take a member with no notes who says "I have a driving test on Friday". The model returns `notes: []` plus a follow-up, so `unchanged` is true. If the member sends `/forgetme`, or leaves or is kicked, while the job waits or the provider thinks, the row is still inserted after `followup.DeleteMember` ran.
2. **The worker never checks for a forget.** After `/forgetme` the member is still in the group, so `checkMember` passes and `StillHeld` passes (the row is new, not the deleted one). The bot then replies in public asking how the test went. The member explicitly asked to be forgotten, and the `chat_forgetme_done` text says the follow-ups were deleted.
3. **Notes come back the same way.** If `/forgetme` or the leave lands before the job reads `existing`, `existing` is empty. `ReplaceIf(expected=nil, ...)` then finds no row and inserts (`membermem/repository.go:184-195`). The member's notes are recreated from a message sent before the forget. After a leave and rejoin they are read back into that member's replies, which breaks P38-01 ("deleted when the bot sees them leave"). The `/forgetme` half of this hole predates Phase 38; the leave-retention promise and the follow-up half are new in this phase.

No test covers a forget that lands while a follow-up-producing writer is queued or running. `TestChatMemoryForgetDuringWriter` only covers notes that already existed, with the forget during the call. `chat_forget_test.go` only seeds rows directly.

**Fix:** Record the forget time and check it in the writer and in the worker.
```go
// chatForgetMember and forgetMe, after the deletes:
_ = client.Set(ctx, chatForgotKey(chatID, userID), time.Now().Unix(), 2*time.Hour).Err() // > queue wait + job timeout

// chatMemoryTask gains sentAt (the source message's date, job.turn / msg.Date).
// In chatMemoryProcessTask, right after the fresh switch read (line 385) and again AFTER the notes write
// and the follow-up store:
if forgotAt, ok := chatForgotSince(ctx, client, task.chatID, task.userID); ok && forgotAt >= task.sentAt {
    _, _ = membermem.Delete(ctx, task.chatID, task.userID)        // only on the post-write re-check
    _, _ = followup.DeleteMember(ctx, task.chatID, task.userID)
    chatMemoryShedCount.Add(1)
    return
}
```
The check after the write closes the time-of-check/time-of-use window. Also have `deliver` drop a row whose `created_at` is older than the member's forget marker. For the window after the marker expires, a column-backed marker (a `forgotten_at` per chat and member) is the durable version. Add a test: queue a follow-up-producing exchange, run `/forgetme` (and a leave) before the gated provider answers, then assert no notes row and no follow-up row, and that no line is sent at delivery.

## Warnings

### WR-01: `membermem.Touch` revives notes past the 180-day expiry

**File:** `xenobot/db/membermem/repository.go:109-119`; `xenobot/modules/chat_memory.go:371-377`

**Issue:** `Get` treats a row idle for `IdleExpiry` as absent, so the writer reads `existing == nil`. Whenever the model then keeps no notes (the common case for small talk), `notes` is `[]` and `slices.Equal([]string{}, nil)` is true. The `unchanged` branch then calls `Touch`. `Touch` is an unconditional `UPDATE ... SET updated_at = now WHERE chat_id AND user_id`, so the stale row becomes live again. The next `Get` returns the 181-day-old notes, and they go back into that member's prompts.

I proved this with an overlay test (`TestZZTouchRevivesStale`): after the seed `Get` returns `[]`, and after `Touch` it returns `[Old secret note]`. `TestMemberMemoryIdle` only touches a 179-day-old row. The disclosure promises "notes that are not used expire after 180 days".

**Fix:** Make `Touch` refuse a stale row:
```go
Where("chat_id = ? AND user_id = ? AND updated_at >= ?", chatID, userID, time.Now().Add(-IdleExpiry))
```
Alternatively, in the writer call `Touch` only when `len(existing) > 0`, and send the stale-row case through `ReplaceIf(nil, nil)`, which already deletes a stale row. Add a test that touches a 181-day-old row and asserts `Get` still returns none.

### WR-02: A delivered follow-up is sent again when `Complete` fails or the process dies after the send; the `StillHeld` check races the send

**File:** `xenobot/modules/chat_followup_worker.go:494-517`, `:527-546`; `xenobot/db/followup/repository.go:229-243`, `:289-304`

**Issue:** `deliver` sends first and deletes the row afterwards (`afterSend` → `followupComplete`). If that delete fails, the row stays `acting`. The failure only logs a Warn at line 543, and can come from a DB blip, the 5 s record timeout, a SIGKILL or OOM between the Telegram answer and the delete, or a panic in `afterSend`. After 10 minutes `ReleaseStale` returns the row to `pending` with its past `due_at`. The next cycle claims it. The 30-minute gap defers it once, and then the line is posted again: the "twice" anti-goal (spec item 4) is reached through a fault path.

Separately, a `/forgetme`, leave or Off that lands between `StillHeld` (line 496) and `chatSendReply` (line 505) is not seen.

**Fix:** Delete before sending, in line with "a lost follow-up is better than a second one":
- make `Complete` return `RowsAffected`;
- in `deliver`, replace `StillHeld` with `n, err := followup.Complete(...)`;
- send only when `n == 1`;
- on a 429 or pacer refusal (not sent), re-`Add` the same entry. The unique key `(chat_id, user_id, event_on)` keeps that safe, or accept the loss.

That removes both the double send and the time-of-check/time-of-use window. `afterSend` then no longer needs `followupComplete`.

### WR-03: `/reset` and `/import` of the presence module put the Remembers switches out of step with their data

**File:** `xenobot/db/backup/backup.go:1561-1566` (importPresence), `:1577-1582` (clearPresence → `presence.ClearTx` deletes the `chat_presence` row, `xenobot/db/presence/repository.go:555-563`)

**Issue:** The page keeps switch and data in step: Off deletes, and On clears leftovers first (`applyPresenceDataSwitch`, spec review note 12). The backup paths skip that step:

- `/reset presence` deletes the presence row, so both switches read off. `chat_group_lore` and every `chat_followups` row of the chat stay. Follow-ups are only dropped one by one when each comes due (up to about 61 days later).
- A later `/import` with `lore_enabled: true` (or `followups_enabled: true`) turns the switch on through `ReplacePortableTx` without the clear. The stale lore then goes straight back into conversation and chime-in prompts, and waiting follow-ups from before the reset are delivered.

**Fix:** In `clearPresence`, delete the chat's `chat_group_lore` row and `chat_followups` rows inside the same transaction, which matches "turning it off deletes it". In `importPresence`, when the imported value of a switch is true and the stored value was false (read inside the transaction), clear that switch's data first. When it is false, delete it. Drop the cache key after commit as today. Add a backup test: reset, then import with the switch on, and assert no old lore or follow-up remains.

### WR-04: The Conversations page goes past the 3800-unit cap in fr/es/pt; the fit test renders only one stored state

**File:** `locales/fr.yml`, `locales/es.yml`, `locales/pt.yml` (`settings_chat_data_notice`, `settings_chat_memory_notice`); test `xenobot/modules/settings_chat_test.go:551-581`

**Issue:** Phase 38 grew French by about 371 UTF-16 units: `settings_chat_data_notice` went from 1244 to 1436 and `settings_chat_memory_notice` from 502 to 681. Spanish grew by 465 and Portuguese by 571. `{provider}` appears 5 times on the page, and "Anthropic (Claude)" is 3 units longer than "Google (Gemini)". The fit test renders only `Provider: google, Enabled: true, LogEnabled: true`.

My overlay probe rendered every stored state with the test's 64-rune title and its notice:

| Server configuration | Stored provider and switches | fr | es | pt |
|---|---|---|---|---|
| All providers configured | Anthropic, Conversations off, log off, memories off, audience admins | **3816** | 3784 | 3731 |
| Stored provider not configured (the 🚫 line is added) | Anthropic, everything off | **3958** | **3915** | **3858** |

Every case stays under Telegram's 4096 limit, so the page still opens. The project cap and the test's claim are broken, though, and the margin to 4096 is only about 138 units. The open item's "about 2 units of margin" is therefore not real.

**Fix:**
- Shorten the French, Spanish and Portuguese texts. Spanish also has under 20 units of margin when all providers are configured.
- Make `TestSettingsChatPageFitsEveryLocale` render all three providers × every Enabled/Log/Memories mask × both audiences.
- Also render one case with the stored provider unconfigured (`withChatProviders(t, true, false, true)` with Anthropic stored), so the 🚫 line is measured.

## Info

### IN-01: The lore lane names the language by its own name only, unlike the conversation, chime-in and follow-up lanes

**File:** `xenobot/modules/chat_lore.go:397-402`

**Issue:** The `Dynamic` text is built by hand as `"Group language: " + language` with the language's own name ("Українська"). It does not use `chatprompt.ReplyLanguageName(code, language)` ("Ukrainian (Українська)"), which the v3.4.3 lanes use. The lore lane is a JSON writer and correctly uses `LoreStatic` rather than `StaticFor`. Still, lore written in the wrong language (a group where members write Russian in a `uk` group) feeds every later reply's prompt.

**Fix:** `language := chatprompt.ReplyLanguageName(code, own)`, and say "Write every item in <language>" in the dynamic block.

### IN-02: A follow-up line can be posted just after 21:00

**File:** `xenobot/modules/chat_followup_worker.go:363`, `:505`

**Issue:** The window is checked before `checkMember`, the gate and a provider call that can take up to `followupJobTimeout` (60 s). A row checked at 20:59:50 is posted at about 21:00:40.

**Fix:** Re-check `r.local().Hour() < followupWindowEnd` in `deliver` before the send, and defer to `followupNextTen` otherwise.

### IN-03: Clear lore with Redis unreachable does not raise `last_log_id`, so pre-Clear messages are rebuilt into lore

**File:** `xenobot/modules/chat_lore.go:302-313`

**Issue:** `chatLoreClear` falls back to `newest = 0`, and `grouplore.Clear`'s `CASE` keeps the old `last_log_id`. The next run therefore reads the messages logged before the Clear, which contradicts `settings_pm_clear_ask` ("do not rebuild them from messages already in the log"). In the same case, a run in flight that had read an empty lore still matches and writes after the Clear.

**Fix:** When the ring cannot be read, refuse the Clear with `common_settings_save_failed`. Alternatively, store a Clear timestamp and have `chatLorePrepare` ignore entries whose `At` is older than it.

### IN-04: Untagged `main_test.go` now needs a `testtools`-only symbol

**File:** `main_test.go:126` (`modules.StopFollowupWorkerForTest`, defined only under `//go:build testtools` in `xenobot/modules/chat_followup_worker_testtools.go`)

**Issue:** `go vet .` and `go test .` without `-tags testtools` now fail to compile (`undefined: modules.StopFollowupWorkerForTest`). I confirmed this with `go vet .`. CI and `make` always pass the tag, so nothing breaks today. However, every other test file that uses a testtools helper carries the tag itself.

**Fix:** Add `//go:build testtools` to `main_test.go`.

### IN-05: Follow-ups made from `/ask` or `/xeno` reply to the command message, which the Commands deletion rule removes

**File:** `xenobot/modules/chat_memory.go:262-263` (`messageID: job.messageID`); `xenobot/modules/chat_followup_worker.go:510-511`

**Issue:** For `/ask`, `job.messageID` is the command message. In a group with `member:commands` = 0 that message is deleted right after the handler. Such a follow-up is therefore always dropped at delivery as "source deleted", yet it holds one of the member's 3 open slots until it comes due.

**Fix:** Skip follow-up extraction when the job came from a command (`job.allowMissingReply`), or store the bot's reply ID as the reply target for that case.

### IN-06: Follow-ups are deleted when the group's stored provider is unconfigured at delivery time

**File:** `xenobot/modules/chat_followup_worker.go:344-345`

**Issue:** `!chatProviderConfigured(conv.Provider)` is a permanent drop. If an operator briefly removes or rotates one provider's key (with another still configured, so the cycle runs), every due follow-up of the groups on that provider is lost. The spec lists this drop as "the safe direction", so it is recorded only.

**Fix (optional):** Defer by `followupRetryWait` instead, and let the overdue rule bound the wait.

### IN-07: Open item (b): `Add` returns `MemberCapped` for a duplicate of an existing plan from a member at the cap

**File:** `xenobot/db/followup/repository.go:123-131`

**Issue:** The caps are counted before the conflict check. Nothing is written either way, and both outcomes increment `chatFollowupRefusedCount` (`chat_memory.go:212-214`). Only the Debug line's result number differs, so there is no behaviour or counter impact.

**Fix (optional):** Do the `ON CONFLICT DO NOTHING` insert first, or check for an existing `(chat, user, event_on)` row before the caps.

## Verdicts on the known open items

- **(a) `%v` of repository errors in `chat_settings.go` (lines 196, 200, 256, 277): no leak.** The statements are `DELETE ... WHERE chat_id = ?`. The GORM logger is parameterised, and the wrappers (`xenoerrors.Wrapf(..., "delete the ... of chat %d", chatID)`) add only the chat ID. The underlying driver error (connection, timeout, cancel) carries no member text. No finding.
- **(b) `MemberCapped` versus `Duplicate`: harmless.** Behaviour and counters are identical; only the Debug line differs. Recorded as IN-07.
- **(c) French margin on the Conversations page: not genuine.** The page is already over the cap in reachable states: fr 3816 with every provider configured, and fr/es/pt 3958/3915/3858 when the stored provider is not configured. It stays under Telegram's 4096. Recorded as WR-04.
- **(d) Accepted rulings: sound.**
  - `bce2890`: the follow-up request uses `StaticFor(code)`, `ReplyLanguageName` in `Dynamic`, and `ReplyLanguageReminder` as the very last line after `ReplyNote` (`chat_followup_worker.go:444-466`). This is consistent with `chatBuildRequest` and `chatChimeRequest`.
  - `69bc358`: `StopFollowupWorkerForTest` is build-tagged, cancels the pool, waits on `followupWorkerDone` and restores the pool. It does not leak into production builds. The only nit is IN-04.
  - `TestChatFollowupsOn` exercises `chatFollowupsOn`.
  - The Pending requirement checkboxes are intentionally left as they are.

## Checked and sound, by focus area

**1. Data lifecycle and privacy**
- Every `followup`, `grouplore` and `membermem` query is scoped by `chat_id`, plus `user_id` and `id` and token where relevant. No cross-group read or delete.
- `chatForgetMember` is hooked into both `leftMember` (chat_member leave or kick) and `cleanService` (`left_chat_member`, excluding bots and the bot itself). Both deletes are always tried.
- `/forgetme` deletes both the notes and the follow-ups, and answers `failed` when either delete fails.
- Conversations Off deletes notes, follow-ups and lore. Memories Off deletes notes and follow-ups. Message log Off deletes the ring and the lore. Each failed delete is a failed save.
- The lore and follow-ups switches: On clears leftovers first, Off writes the switch and then deletes. The `same` check reads fresh (`presence.GetFresh`), as DB-01 requires.
- Lore filter: links, `@`, angle brackets, 7 or more digits, ring first names and an EN/UK/RU instruction regex.
- The lore compare-and-swap covers both the items and `last_log_id`.
- The lore lane re-reads the switches fresh before writing.
- Lore view items are cut and then HTML-escaped.

**2. Follow-up delivery**
- `ClaimDue` is a conditional `UPDATE ... AND state='pending'` read back by a 32-hex token. Under PostgreSQL READ COMMITTED the re-check gives one winner.
- `Release`: a counted release deletes at `attempts+1 >= max` and always moves `due_at`. An uncounted release keeps attempts.
- `ReleaseStale` uses a 10-minute cutoff, above the worst cycle (3 × 60 s plus the 4-minute guard).
- `due_at` is computed in Go as the event day + 1 at 10:00 in the group's zone, which is DST-safe because 10:00 is never in a DST gap. `followupNextTen` and `followupTomorrowTen` normalise correctly through `time.Date`.
- The overdue rule (event + 3 days) uses string-compared ISO dates.
- Gate: `SET NX EX` on the gap plus a read-only day counter, with both keys under the `{chat}` tag. The day counter is `INCR` plus `EXPIRE` after the send.
- The reply uses `AllowSendingWithoutReply` false (the zero `allowMissingReply`). The text names no member and has no `@`, and the output goes through `chatFilterReplyMax`.
- An unknown send outcome deletes the row. A 429 or pacer refusal defers it.
- A panic mid-row is recovered, and the row is released by the stale release.

**3. Shutdown and startup**
- `StartFollowupWorker` sits in `postInit` right after `StartDeletionWorker` (`main.go:525`).
- The context is `chatContext()`, so `StopChat`'s cancel ends the loop.
- Every row is counted in `chatJobs` before `chatDraining` is read, and record writes use `WithoutCancel` with a 5 s bound.
- No new drain or handler registration was added.
- The lore lane joins `chatEnsureWorkers` and is counted and refused the same way.

**4. Prompt-injection surfaces**
- Lore is in the user text only (`UserWithLore` in `chatBuildRequest` and `chatChimeRequest`), behind an untrusted, possibly-outdated header.
- `LoreUser`, `LoreSection` and `FollowupUser` all go through `chatprompt.Clean` / `line()`, which strip control and format characters, defang reply tags and cap runes.
- `ParseLoreJSON` and `ParseMemoryJSONWithFollowups` are strict: one object, exact keys, caps and a real calendar date.
- No user ID, username or chat ID reaches a provider. Only the bot's own username and the group title appear, as in the other lanes.

**5. Language**
- The follow-up lane matches the conversation and chime lanes: the instruction comes from the stored group language and the reminder is last.
- The lore lane deviates (IN-01).
- The notes writer adds the weekday only while follow-ups are on, and is byte-identical otherwise.

**6. Migration**
- Idempotent: `ADD COLUMN IF NOT EXISTS`, `CREATE TABLE IF NOT EXISTS` and `CREATE INDEX IF NOT EXISTS`.
- All CHECKs are named and inline. There is no top-level `BEGIN`/`COMMIT` and no `ALTER TABLE ... ADD CONSTRAINT`.
- Partial indexes match the queries. The models carry no `default:` tags, and the booleans are written explicitly.
- Backup carries only the two booleans (`omitempty`). `chat_group_lore` and `chat_followups` are not exported or imported, and `copy_settings.go` is untouched, apart from the reset/import step gap in WR-03.

**7. Test quality (secondary)**
- New repository tests use the allowed PostgreSQL-only migration skip only.
- Coverage gaps worth closing:
  - a forget during a follow-up-producing writer (CR-01);
  - `Touch` on a stale row (WR-01);
  - a single stored state in the Conversations page fit test (WR-04);
  - presence reset followed by import (WR-03).

---

_Reviewed: 2026-12-01T21:57:15Z_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: deep_
