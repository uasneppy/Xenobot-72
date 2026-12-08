---
phase: 46-deeper-memory-recognition-and-transparency
reviewed: 2026-12-08T18:00:00Z
depth: standard
files_reviewed: 59
files_reviewed_list:
  - AGENTS.md
  - Makefile
  - docs/src/content/docs/commands/chat/index.md
  - locales/en.yml
  - locales/es.yml
  - locales/fr.yml
  - locales/hi.yml
  - locales/id.yml
  - locales/pt.yml
  - locales/ru.yml
  - locales/uk.yml
  - migrations/20261208130000_add_room_memory_and_user_index.sql
  - xenobot/db/backup/backup.go
  - xenobot/db/backup/presence_backup_test.go
  - xenobot/db/backup/presence_room_memory_test.go
  - xenobot/db/backup/roundtrip_test.go
  - xenobot/db/backup/types.go
  - xenobot/db/membermem/repository.go
  - xenobot/db/membermem/repository_test.go
  - xenobot/db/migrations/room_memory_migration_test.go
  - xenobot/db/models/chat_member_memory.go
  - xenobot/db/models/chat_presence.go
  - xenobot/db/presence/repository.go
  - xenobot/db/presence/repository_test.go
  - xenobot/i18n/chat_brief_locale_test.go
  - xenobot/i18n/memories_locale_test.go
  - xenobot/i18n/settings_locale_test.go
  - xenobot/modules/aispam.go
  - xenobot/modules/antiflood.go
  - xenobot/modules/blacklists.go
  - xenobot/modules/chat.go
  - xenobot/modules/chat_chime.go
  - xenobot/modules/chat_chime_e2e_test.go
  - xenobot/modules/chat_chime_guard_test.go
  - xenobot/modules/chat_chime_question.go
  - xenobot/modules/chat_chime_test.go
  - xenobot/modules/chat_factsheet_test.go
  - xenobot/modules/chat_lore_test.go
  - xenobot/modules/chat_memories_view.go
  - xenobot/modules/chat_memories_view_test.go
  - xenobot/modules/chat_memory.go
  - xenobot/modules/chat_memory_test.go
  - xenobot/modules/chat_room_memory_queue_test.go
  - xenobot/modules/chat_room_memory_test.go
  - xenobot/modules/chat_watch.go
  - xenobot/modules/locks.go
  - xenobot/modules/memberreq_enforce.go
  - xenobot/modules/memberreq_watch.go
  - xenobot/modules/moderated_message.go
  - xenobot/modules/moderated_message_test.go
  - xenobot/modules/moderation_hold_test.go
  - xenobot/modules/presence.go
  - xenobot/modules/presence_room_memory_test.go
  - xenobot/modules/settings_presence_remembers.go
  - xenobot/modules/settings_presence_remembers_test.go
  - xenobot/modules/settings_presence_remembers_view_test.go
  - xenobot/utils/chatprompt/memory.go
  - xenobot/utils/chatprompt/memory_test.go
  - xenobot/utils/xenopersona/factsheet.go
findings:
  critical: 0
  warning: 0
  info: 1
  total: 1
  necessity: 0
status: issues_found
---

# Phase 46: Code Review Report (iteration 3)

**Reviewed:** 2026-12-08
**Depth:** standard
**Files Reviewed:** 59
**Status:** issues_found (Info only)

## Summary

This pass re-reviews the whole Phase 46 scope after the two fix commits `55dd226` (WR-02) and `d479ab4` (WR-01). I treated both as unverified and read the code itself rather than the fix report.

Checks run:

- `go build ./...`: clean.
- `go vet -tags testtools ./xenobot/modules`: clean.
- `gofmt -l` on every Go file the phase changed: clean.
- No raw zero-width or Unicode format character in any Go file the phase changed (ST1018).
- `TestModerationHold`, `TestRoomMemoryWaitsForTheAISpamVerdict`, `TestRoomMemorySkipsMessagesTheRequirementsMayDelete`, `TestMemories*`, `TestRoomMemory*` and `TestChatMemory*` pass under `-race`.
- The `memories_` locale tests in `xenobot/i18n` pass.
- `golangci-lint` could not run here: the installed binary was built with Go 1.25.

### WR-01 (moderation decided before an ambient capture reaches the provider): Resolved

**The AI spam hold:**

- **Hold creation.** `checkAISpam` creates the hold and stores it on the update (`setUpdateModerationHold`) only when `aispamEnqueue` returned true.
  - A refused enqueue (queue full, or draining) leaves no hold. That message is never judged, so the AI spam filter never deletes it, and capturing it at once is correct.
- **Every exit of `processAISpam` settles the hold.** `defer task.hold.Drop()` is the first defer after `aispamContext()`, so it covers the shed path, the cut-off path, the delete path and a panic (the worker's own `RecoverFromPanic` runs after it).
  - `Release` is called only on the failed-check path and the keep path. Neither path deletes the message.
- **Queued tasks the drain cuts off.** Such a task is never processed, so its hold is never settled. The parked closure then becomes unreachable with the task and is collected. There is no goroutine, timer or map entry, so it cannot be "parked forever" in a way that grows memory. It also fails closed: the text never reaches the provider.
- **Ordering races.**
  - A worker that settles the hold before group 13 runs is handled by the settled branch of `Defer`: an already-released hold runs the offer at once, and an already-dropped one discards it.
  - `ctx.Data` is written and read only on the dispatcher's goroutine.
  - The settle state is mutex-guarded.
  - The offer runs at most once: `Release` is idempotent through `settled`, `Defer` is called once per update, and `Drop` after `Release` changes nothing.
- **Panic safety.** `runModerationOffer` recovers a panicking offer, so neither the AI spam worker nor the update goroutine can be taken down by it.
- **Cooldowns and queue slots.** These are claimed only inside `chatMemoryOfferRoom`, so a dropped capture costs nothing. On every refusal of the offer they are given back. `chatMemoryRoomQueued` is balanced on all four exits.
- **Shutdown.** `StopChat` runs before `DrainAISpamChecks` (LIFO). An offer released afterwards meets `chatDraining` in `chatMemoryEnqueue`, which gives `chatJobs`, the room-queue count and the cooldowns back.
- **The memory writer lane is never blocked.** The AI spam worker spends at most about three Redis round trips running a released offer, each bounded by `chatRedisTimeout` (500 ms).

**The member requirements mark:**

- `memberReqStartJob` marks the update only when `memberReqRunAsync` returned true and the snapshot's `DeleteMessages` is on. A full runner and a draining runner both return false, and so mark nothing.
- `memberReqRunAsync`'s only caller is `memberReqStartJob`. Every executor delete of a member message (violator, held member, pause path) runs inside such a job, so every one of them is covered.
- The watcher runs at group -2, before the room watcher at group 13.

**The tests assert the privacy ordering, not internals.** `TestRoomMemoryWaitsForTheAISpamVerdict` holds the TypeSafe answer and asserts that zero provider requests were made before the verdict. `env.deliver` waits for `chatJobs`, so an eager capture would have been seen. It then asserts the provider calls, the stored notes and the delete for the keep, delete, failed-check and not-judged cases.

### WR-02 (refused `/memories` list draws were silent): Resolved

- **Buttons.** `list()` now claims the cooldown first, then answers a refused press with the `memories_wait` toast (`ShowAlert` false) and an allowed press with an empty answer.
  - `memoriesPress.answer` is guarded by `answered`, so the callback's deferred empty answer is a no-op afterwards. The query is answered exactly once on every path.
  - The test asserts two answers for two presses, and that the throttled one is the toast.
- **Command.** A repeated private `/memories` gets one `memories_wait` reply per window, through a second key `xenobot:chat:mem:view:cd:<user>:told`.
  - That key is a single-key `SET NX` with the cooldown's lifetime.
  - It fails closed (says nothing) without Redis. The draw itself fails open there, so the two never combine into silence.
  - Neither path makes a membership call.
- **Locales.** `memories_wait` exists in all 8 locale files with consistent plain text and no placeholders, and has a limits row (`{40, 60}`).
- **AGENTS.md** documents the key.

### Earlier Info items

IN-01 to IN-07 are unchanged and none has become more serious, so they are not repeated here. One new Info item follows. It is a consequence of the WR-01 fix and is bounded by the per-member hourly budget.

## Narrative Findings (AI reviewer)

## Info

### IN-08: A capture parked behind an AI spam backlog can erase the same member's running 30 min ambient cooldown

**File:** `xenobot/modules/chat_memory.go:238-242, 259-262`; `xenobot/modules/chat_watch.go:138-149`

**Issue:** `chatMemoryOfferRoom` claims the group cooldown first and then the member cooldown. When the member claim fails, it calls `chatMemoryRoomRelease`, which deletes both keys. That includes the member key, which in this case belongs to another, earlier capture of the same member.

Before `d479ab4` this state was almost unreachable: the watcher's `chatMemoryRoomCooling` check and the claim ran in the same update. The hold now separates the check, made at update time, from the claim, made when the verdict lands. The AI spam queue holds 256 tasks for 4 workers, and each check can take up to about 18 s (an 8 s timeout, one retry and up to 2 s of wait), so a verdict can arrive minutes later. The sequence is:

1. A member sends m1, then m2 more than 3 minutes later, while m1's verdict is still queued. Both pass the cooling check, because nothing has been claimed yet.
2. m1 is released, claims both cooldowns and queues its capture.
3. m2 is released more than 3 minutes after that. The 3 min group cooldown has expired, so its claim succeeds, but the member's 30 min cooldown is held by m1.
4. `chatMemoryRoomRelease` then deletes both keys, erasing m1's 30 min member cooldown.

The member can then be captured again after 3 minutes rather than 30. The per-member hourly budget `mem:rm:b` (2) still caps the provider calls, so the cost is at most one extra capture per member per hour, and no privacy gate is bypassed.

A related point: the gates checked only at update time are not re-read when a parked offer finally runs, possibly minutes later. These are the lockdown check, the provider breaker and `chatAudienceAllows`. `chatMemoryAdmit` re-reads the room switch, the owner switches, the Staff Group answer, the forget marker, the moderation marker and the breaker, but not the lockdown or the audience.

**Fix:**
- On a failed member claim, give back only what this call took: delete just the group key. For example, split `chatMemoryRoomRelease` into a group-key release for this path and keep the two-key release for the shed-enqueue path, where both keys were claimed by this call.
- Optionally, make `chatMemoryOfferRoom`'s deferred path re-run `chatMemoryRoomCooling` and `presenceIsLockedDown` before claiming, so the parked offer re-judges the cheap gates.

---

_Reviewed: 2026-12-08_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
