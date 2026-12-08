---
phase: 46-deeper-memory-recognition-and-transparency
reviewed: 2026-12-08T00:00:00Z
depth: standard
files_reviewed: 49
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
  - xenobot/modules/chat_room_memory_test.go
  - xenobot/modules/chat_watch.go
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
  warning: 6
  info: 6
  total: 12
  necessity: 0
status: issues_found
---

# Phase 46: Code Review Report

**Reviewed:** 2026-12-08
**Depth:** standard
**Files Reviewed:** 49
**Status:** issues_found

## Summary

I reviewed the Phase 46 changes against diff base `45d8b5c9`: the `/memories` inspector, the hash-CAS note delete, notes in chime-ins (MEM-01), the opt-in ambient room memory (MEM-03), the migration, backup parity and the eight locale files.

The privacy-critical core holds up:
- Every inspector database call is scoped to the presser's own user ID and a group proved live by `getChatMember`. The membership check fails closed.
- Callbacks are accepted only in the presser's own private chat. Field sets are checked before any I/O. A hash is 8 hex characters and never note text, and callback data stays well under 64 bytes.
- `DeleteNoteByHash` is a row-locked transaction, and the writer's `ReplaceIf` compare-and-swap defeats a concurrent writer.
- Clear all writes the forget marker before deleting.
- The ambient path rechecks the admins' switch and the owner's switches fresh before the provider call and before the write.
- The migration is idempotent, has no top-level transaction statements and sorts after `20261208120000`.
- `RoomMemoryEnabled` goes through export, import, `ReplacePortableTx`, `GetFresh` and the reset row delete.
- All eight locales carry the 18 new keys with matching placeholders.
- No Unicode format characters were added in any Go source.

No blocker found. The warnings are about:
- wasted, budget-starving Telegram calls in the deep link and the list redraws;
- a shared writer queue that ambient capture can fill at fleet scale;
- ambient capture of messages that moderation already deleted;
- user-facing text that can be false (the empty state, "everything deleted").

The `necessity:` count is 0: the candidate guards (the hash pattern, the chat-ID sign checks) all sit on a trust boundary, so they are not necessity findings.

## Narrative Findings (AI reviewer)

## Warnings

### WR-01: Deep link always computes and throws away the full group list before checking the named group

**File:** `xenobot/modules/chat_memories_view.go:414-421`

**Issue:** `memoriesDeepLinkHandler` calls `memoriesHome(callCtx, ...)` unconditionally first. That is one `ListByUser` read plus up to `memMaxGroupsInspect` (20) paced `getChatMember` calls on the fleet-wide `chatPacer`.

`HandleDeepLink` passes the full payload, and this handler is registered only for prefix `mem_` (`deeplink_router.go:39-46`). So `strings.CutPrefix(arg, memDeepLinkPrefix)` is always `found == true`, and the `memoriesHome` screen is always replaced, either by `memoriesUnavailableScreen` or by the group view. The work is pure waste, and it spends the same 10 s `memHandlerTimeout` budget as the targeted check that follows.

Under a busy pacer (100 ms interval fleet-wide, `MaxWait` 30 s), the named group's `memoriesVerifyActiveMember` can then hit an expired context. A member who is in the group is answered "unavailable".

The doc comment "(a payload that names no group opens the picker)" is also false: a bare `mem_` fails `memoriesParseChatID` and gets the unavailable screen.

**Fix:**
```go
screen := memoriesUnavailableScreen(tr)
raw := strings.TrimPrefix(arg, memDeepLinkPrefix)
if raw == "" {
    screen = memoriesHome(callCtx, b, tr, user.Id, 1, true, "")
} else if chatID, valid := memoriesParseChatID(raw); valid {
    if view, ok := memoriesGroupView(callCtx, b, tr, user.Id, chatID); ok {
        screen = view
    }
}
```

### WR-02: `/memories` has no throttle and each draw makes up to 20 calls on the shared conversation pacer

**File:** `xenobot/modules/chat_memories_view.go:161-185, 307-320, 540-548, 589, 604`

**Issue:** `memoriesGroups` re-verifies membership live for up to 20 groups on every draw. These all redraw through `memoriesHome`: `/memories` in private, every Prev/Next/Back press (`memActList`), deleting the last note, and Clear all. Each check goes through `chatPaced`, which is the fleet-wide conversation pacer (`xenobot:chat:pace:*`, 100 ms interval) shared with every reply, chime-in, brief and ritual.

There is no per-user cooldown on the command or the buttons. One member with notes in many groups who repeatedly taps Next/Back or resends `/memories` costs up to 2 s of fleet-wide pacer time per press. That delays or sheds conversation replies in every group. AGENTS describes the pacer's purpose as keeping "the feature's own" budget, and the inspector now taxes it by up to 20× per press.

**Fix:** Do one or more of the following:
- Add a short per-user `SET NX` cooldown (for example 2–3 s) on `/memories` and on `l` presses.
- Cache the verified group set per user for the life of the message (a short Redis key holding chat IDs, re-verifying only the group a destructive action names).
- Use a separate pacer key family for the inspector's membership lookups.

### WR-03: Ambient captures share the 16-slot, single-worker writer queue and can shed addressed updates fleet-wide

**File:** `xenobot/modules/chat_memory.go:41-42, 218-238`; `xenobot/modules/chat_watch.go:116-140`

**Issue:** `chatMemoryOfferRoom` says "a noisy room can never fill the writer queue and starve the addressed updates". That holds per group only (3 min per-chat cooldown), not per fleet:
- Every group with room memory on can enqueue one ambient job every 3 minutes into the same `chatMemoryQueue`, which holds 16 jobs and has one worker.
- The ambient hourly budget (`mem:rm:b`, 100 globally) is reserved only inside `chatMemoryAdmit`, after the job is dequeued. Admission before that does two fresh DB reads (`presence.GetFresh`, `chatMemorySettingsFresh`).
- Provider calls take seconds (with `chatMemoryJobTimeout` at 50 s).

With a few hundred active groups, the queue is routinely full of ambient jobs. `chatMemoryEnqueue` then sheds the addressed writer jobs (`chatMemoryOffer`) and the chime-in offers, which are the updates a member actually asked for.

**Fix:**
- Bound the ambient jobs in flight separately. For example, keep an atomic counter of queued room captures and refuse ambient enqueue while it reaches about a quarter of the queue capacity.
- Or check the global `mem:rm:b` counter (read-only) before claiming the cooldowns and enqueueing.
- Fix the doc comment to state the real guarantee.

### WR-04: Ambient room memory captures messages that moderation already deleted

**File:** `xenobot/modules/chat_watch.go:102, 114-140`

**Issue:** `chatMemoryWatchRoom` runs at handler group 13. The blacklist watcher (group 7) deletes a matching message and then returns `ext.ContinueGroups` on every path (`blacklists.go:748+`). AGENTS also notes that aispam, antiflood and locks can delete a message and still pass it on.

The conversation reply path protects itself with `AllowSendingWithoutReply: false`. The ambient path has no equivalent check. A message that the group's own moderation removed is still sent to the AI provider and can become a stored note for up to 180 days, because a warn, mute or delete-only outcome writes no forget marker.

That stores content the group's rules rejected, which is a data-minimisation problem on the most privacy-sensitive lane. The 180-day persistence and the provider transfer make it worse than the accepted message-log limit.

**Fix:** Have the moderation watchers that delete-and-continue mark the update, for example by setting `ctx.Data["xenobot:deleted"] = true` where they delete. `chatMemoryWatchRoom` should return early when the mark is set. At minimum, document this as a stated limit beside the message-log one.

### WR-05: Clear all reports "everything deleted" after checking only the notes

**File:** `xenobot/modules/chat_memories_view.go:596-605`; `xenobot/modules/chat_memory.go:364-379`

**Issue:** `clearAll` calls `chatForgetMemberAt`, which logs and swallows every delete error (notes, follow-ups, reminders). `clearAll` then decides success only from `memoriesGetNotes` being empty.

If the follow-up or reminder delete failed, the member still sees `memories_cleared` ("everything I kept about you in that group is deleted"), and `memories_clear_ask` promised to delete follow-ups and reminders too. Those rows stay in PostgreSQL. The forget marker stops their delivery only if the marker write also succeeded, and `chatMarkForgotten` swallows that failure too.

Note also that `membermem.Get` hides a stale row, so a failed delete of an idle row also reads as success.

**Fix:** Give `clearAll` its own deletes that return errors, or add an error-returning variant of `chatForgetMemberAt`, and answer `memories_delete_failed` when any of the three deletes or the marker write fails:

```go
if err := chatForgetMemberStrict(ctx, target, p.userID); err != nil { p.answer(ctx, settingsText(p.tr, "memories_delete_failed"), true); return }
```

### WR-06: Single-group empty state tells the member they have no notes "in any of your groups"

**File:** `xenobot/modules/chat_memories_view.go:223-229, 333-336`; `locales/en.yml:2885`

**Issue:** `memoriesGroupView` returns `memoriesEmptyScreen` when the one named group has no clean notes. That screen's text is `memories_pm_empty` ("I keep no notes about you in any of your groups.").

This screen is used:
- in the group branch of `/memories` (sent to PM);
- by the `/start mem_<chat>` deep link;
- after the `o` (open) press.

In all three cases only one group was looked at, so the statement is false whenever the member has notes elsewhere. On a privacy-transparency feature, a false "no notes anywhere" is a correctness defect.

**Fix:** Add a per-group empty key (for example `memories_pm_group_empty`: "I keep no notes about you in {group}.") with a "See all groups" `l` button, and keep `memories_pm_empty` for the aggregate `memoriesHome` case.

## Info

### IN-01: Clear all's Yes button has no expiry

**File:** `xenobot/modules/chat_memories_view.go:296-303`

**Issue:** Every other two-tap confirm card in the project carries a lazy expiry field `e` (`settingsCardExpired`, the lockdown cards). The `y` button here never expires, so a stale card pressed days later still wipes the notes, follow-ups and reminders. Membership is re-verified and the data is the presser's own, so this is low risk.

**Fix:** Add `e` (unix minutes) and refuse an expired Yes with `settings_card_expired`. This needs about 12 more bytes; the data stays under 64.

### IN-02: Groups past the 20 most recently updated cannot be reached from the list

**File:** `xenobot/modules/chat_memories_view.go:176-178`

**Issue:** `memoriesGroups` stops after 20 inspected entries, ordered newest-first. Notes in older groups never appear in the picker or the pages, so the member can reach them only from `/memories` inside that group.

**Fix:** Say so on the list screen when more than 20 groups exist, or paginate the inspection.

### IN-03: The group branch builds a broken URL when the bot has no username

**File:** `xenobot/modules/chat_memories_view.go:389-392`

**Issue:** The URL becomes `https://t.me/?start=mem_<id>` when `c.Bot.Username` is empty. Other settings code leaves the Open-in-private row out and logs instead.

**Fix:** Skip the button, or send the plain text alone, when the username is empty.

### IN-04: A group screen can exceed 4096 UTF-16 units with emoji-dense notes

**File:** `xenobot/modules/chat_memories_view.go:267-293`

**Issue:** 12 notes of 200 runes each are drawn untruncated. Astral-plane characters count as 2 units each, so 12×400 units plus the header exceeds Telegram's limit. The edit or send would then fail silently, being logged at Debug only. This is unlikely with model-written notes, but no guard exists.

**Fix:** Cut the body at the 3800-unit settings cap, or truncate each note when drawing it.

### IN-05: Ambient cooldowns are not given back when the worker sheds the job

**File:** `xenobot/modules/chat_memory.go:212-238, 535-563`

**Issue:** `chatMemoryRoomRelease`'s comment says "a refused or shed capture costs nobody a quiet period". However, a job that `chatMemoryAdmit` sheds (switch off fresh, forget marker, breaker, capped budget) keeps both cooldowns, 3 min for the group and 30 min for the member.

**Fix:** Either release them on admit refusal for `roomCapture`, or reword the comment to say only claim and enqueue failures give them back.

### IN-06: The fact sheet no longer lists the owner's Memories setting

**File:** `xenobot/utils/xenopersona/factsheet.go:58`

**Issue:** `"memories"` was removed from the Chat `Settings` list so that `/memories` would not collide with `TestXenopersonaFactSheetMatchesRegistry`'s non-command topic check. The owner's Memories switch still exists, but the persona's capability inventory no longer mentions it.

**Fix:** Mention the Memories switch in the module's settings wording some other way, for example as `"memory switch"`, or adjust the test to allow a topic that is also a command.

---

_Reviewed: 2026-12-08_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
