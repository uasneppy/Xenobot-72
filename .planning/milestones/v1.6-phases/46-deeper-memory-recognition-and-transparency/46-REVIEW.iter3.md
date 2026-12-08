---
phase: 46-deeper-memory-recognition-and-transparency
reviewed: 2026-12-08T00:00:00Z
depth: standard
files_reviewed: 57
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
  - xenobot/modules/moderated_message.go
  - xenobot/modules/moderated_message_test.go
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
  warning: 2
  info: 1
  total: 3
  necessity: 0
status: issues_found
---

# Phase 46: Code Review Report (iteration 2)

**Reviewed:** 2026-12-08
**Depth:** standard
**Files Reviewed:** 57
**Status:** issues_found

## Summary

This pass re-reviews the whole Phase 46 scope after the six fix commits `06fe601..f8520f4`. I checked each earlier warning against the current source rather than the fix report.

`go build ./...` and `go vet -tags testtools ./xenobot/modules` are clean. The eight regression tests the fixer added pass under `-race`. No raw zero-width or Unicode format character appears in any Go file the phase changed (ST1018).

**Earlier warnings:**

| ID | Status | What I verified |
|----|--------|-----------------|
| WR-01 | Resolved | The deep link now parses the payload and makes exactly one live check, for the named group. A bare or unparsable payload gets the opaque unavailable text with no Telegram call. |
| WR-02 | Resolved, new UX defect | The per-member `SET NX` cooldown `xenobot:chat:mem:view:cd:<user>` bounds list draws and fails open without Redis, as documented. It also introduces a new defect: legitimate taps are silently swallowed (WR-02 below). |
| WR-03 | Resolved | `chatMemoryRoomQueued` is incremented once at enqueue. It is decremented on all four exits: the over-limit refusal, the draining path, the queue-full path, and the worker's dequeue. The worker decrements before the `chatContext` check, so a job shed at shutdown is also given back. `chatMemoryQueue` is created only once (`sync.Once` in `chatEnsureWorkers`), so no queue is dropped with items still counted. Addressed jobs keep 12 of the 16 slots. The `Add(1) > max` then `Add(-1)` pattern can only over-refuse ambient captures briefly, which is the safe direction. |
| WR-04 | Partially resolved | Details below. |
| WR-05 | Resolved | `chatForgetMemberStrict` writes the marker first, tries the notes, follow-up and reminder deletes whatever the others returned, and joins the errors. Clear all answers `memories_delete_failed` on any error and logs IDs only. |
| WR-06 | Resolved | `memories_pm_group_empty` exists in all 8 locales with the single placeholder `{group}`. It has a limits row, and the title is HTML-escaped. The aggregate `memories_pm_empty` remains only on the all-groups home screen. |

**WR-04 in detail.** The synchronous half is sound:
- The blacklist (group 7), both lock handlers (groups 5 and 6) and antiflood (group 4) call `markUpdateModerated` immediately before every delete call they make. All of these groups run before group 13.
- `chatMemoryWatchRoom` checks the mark before any Redis or database I/O.
- The other delete paths cannot reach the ambient path:
  - forward-blocklist deletions are of forwards, which the ambient path skips;
  - `checkPinned` deletions are of linked-channel automatic forwards, which `raidFloodSenderCounts` refuses;
  - captcha holds end the update at group -10.
- The Redis marker key `xenobot:chat:{<chat>}:mod:<msg>` collides with no other key family. It holds the value `1` with a 1 h TTL and never enters a provider request.
- `chatIsModerated` fails closed on a missing client or a read error. Its cost is one `EXISTS` before the provider call and one before the write.

The asynchronous half does not achieve its stated purpose of keeping removed text from the provider (WR-01 below).

**Info items:** IN-01 to IN-06 from the first review are unchanged and none has become more serious, so they are not repeated here. I add one new Info item about a gap next to the WR-04 mechanism.

## Narrative Findings (AI reviewer)

## Warnings

### WR-01: The async moderation marker is almost always written after the ambient writer has already sent the message to the provider

**File:** `xenobot/modules/chat_memory.go:587-589`; `xenobot/modules/aispam.go:184-203, 296-341`; `xenobot/modules/memberreq_enforce.go:694-720, 733-734`; `xenobot/modules/moderated_message.go:20-23`

**Issue:** The WR-04 fix re-reads `xenobot:chat:{<chat>}:mod:<msg>` in `chatMemoryAdmit`. That check exists so a message removed by the AI spam verdict or by the member requirements never reaches the AI provider. The ordering makes the check ineffective in the common case.

The AI spam path:
- `checkAISpam` (group 3) only enqueues a task and returns `ContinueGroups`.
- The marker is written in `processAISpam` only after `observeAISpamSender` (Redis) and a TypeSafe HTTP call (`aispamJevDecide`).

The ambient path:
- The same update reaches group 13 a few milliseconds later, and `chatMemoryOfferRoom` enqueues the capture.
- The single memory worker usually has an empty queue, so it dequeues at once.
- `chatMemoryAdmit` then does two local database reads and one `EXISTS`.
- That finishes well before an external TypeSafe round trip returns, so the provider call (`chatConverse`, carrying the member's text) starts with no marker present.

The member requirements path is later still:
- The watcher at group -2 only hands a job to the runner.
- `memberReqDeleteMessage`, which writes the marker, runs at the end of `memberReqEnforce`.
- Before it come a paced live `getChatMember`, up to 20 s of lookups, the claim, the punishment, and the paced, rate-limit-retrying notice.

In both cases the only check that can still see the marker is the one in `chatMemoryWritable`. That check prevents the note from being stored, but by then the spam or rule-breaking text has already been transferred to the provider.

The fix report and AGENTS describe this as "narrows the race window". In practice it is the normal ordering, not an edge race. MEM-03's ambient lane is the most privacy-sensitive lane, and its data-minimisation goal ("never feed the ambient room-life memory ... its text would go to the AI provider") is not met for the two async removers.

**Fix:** Mark the update synchronously wherever the decision or the pending judgment is known at handler time, and let `chatMemoryWatchRoom` skip on that mark.

- **Member requirements:** the watcher already knows synchronously when the sender's names break a name rule (`memberReqNameBreach`) and Delete messages is on. Call `markUpdateModerated(ctx)` there before handing the job. For a lookup-miss job, a mark such as `chat.moderation_pending` that also skips ambient capture is the safe direction.
- **AI spam:** when `aispamEnqueue` accepted a task for this update, set a pending mark, for example:

  ```go
  if aispamEnqueue(task) { ctx.Data[updateModerationPendingKey] = true }
  ```

  Then in the room watcher, either skip capture (the simple, fail-closed choice) or defer admission until the verdict is known. A deferred admission could work like this: `processAISpam` writes a short "judged" key on both outcomes, and `chatMemoryAdmit` refuses while neither `:mod:` nor `:judged:` exists, giving the cooldowns back.

Then update the stated limit in AGENTS (the P46 bullet and `moderated_message.go:20-23`) to describe the real guarantee.

### WR-02: The list-draw cooldown silently swallows legitimate Prev, Next and Back taps made within 3 s of a draw

**File:** `xenobot/modules/chat_memories_view.go:90-102, 401-403, 576-587, 257-264`

**Issue:** `/memories` in private and every `l` press (Prev, Next, and Back from a group screen or from the new one-group empty screen) all claim the same key, `xenobot:chat:mem:view:cd:<user>`, for 3 s. On a refused claim, `list()` has already answered the callback with an empty answer (`p.answer(ctx, "", false)`) and then returns without editing anything. The private command likewise returns `ext.EndGroups` with no reply.

The throttle hits normal navigation, not only abuse:
- A member who sends `/memories`, glances at page 1 and taps Next within 3 s gets no page change and no feedback.
- A member who opens a group with `o` (not throttled), sees it is the wrong one and taps Back within 3 s of the list draw stays on the group screen.

Telegram shows the spinner end with nothing happening, so the inspector looks broken. Because the command and the buttons share one key, a fast tap after `/memories` is enough to trigger this.

**Fix:**
- Tell the member why nothing happened: answer the refused press with a short toast instead of the empty answer, for example a new key `memories_wait` ("One moment, then try again."). This needs answering after the claim, not before it.
- And/or narrow what is throttled. For example, only throttle a draw that repeats the same page within the window. Or keep the verified group list of the last draw in a short Redis key holding chat IDs (re-verifying only the one group an action names), so that page turns cost no membership checks and need no throttle.

## Info

### IN-07: The AI spam moderation marker is consulted only for ambient captures, not by the addressed writer

**File:** `xenobot/modules/chat_memory.go:587-589, 619-621`

**Issue:** `chatIsModerated` is checked only when `task.roomCapture` is set.

A message that addresses the bot is answered by the conversation job before `processAISpam` deletes it, because both jobs are asynchronous and the reply uses `AllowSendingWithoutReply: false` only against a target that is already gone. Such a message is then offered to the addressed writer through `chatMemoryOffer`. If the verdict lands before the write, the marker exists, but the addressed job never reads it, so a note can still be stored from text that the AI spam filter removed. This is low frequency: spam rarely addresses the bot.

**Fix:** Drop the `task.roomCapture &&` condition around `chatIsModerated` in `chatMemoryWritable`, at least, so that every writer job refuses a message the group's moderation removed. The extra cost is one `EXISTS` per write.

---

_Reviewed: 2026-12-08_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
