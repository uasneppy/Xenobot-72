---
phase: 46-deeper-memory-recognition-and-transparency
fixed_at: 2026-12-08T17:10:00Z
review_path: /home/user/Xenobot-72/.planning/phases/46-deeper-memory-recognition-and-transparency/46-REVIEW.md
iteration: 1
findings_in_scope: 6
fixed: 6
skipped: 0
status: all_fixed
---

# Phase 46: Code Review Fix Report

**Fixed at:** 2026-12-08
**Source review:** /home/user/Xenobot-72/.planning/phases/46-deeper-memory-recognition-and-transparency/46-REVIEW.md
**Iteration:** 1

**Summary:**
- Findings in scope: 6 (WR-01 to WR-06; Info items IN-01 to IN-06 were out of scope and not touched)
- Fixed: 6
- Skipped: 0

Verification ran in the main checkout (no worktree). Each regression test was shown to fail with the production change reverted (mutation check) and to pass with it. No fix is a "requires human verification" item except where noted below.

## Fixed Issues

### WR-04: Ambient room memory captures messages that moderation already deleted

**Files modified:** `xenobot/modules/moderated_message.go` (new), `xenobot/modules/moderated_message_test.go` (new), `xenobot/modules/blacklists.go`, `xenobot/modules/locks.go`, `xenobot/modules/antiflood.go`, `xenobot/modules/aispam.go`, `xenobot/modules/memberreq_enforce.go`, `xenobot/modules/chat_watch.go`, `xenobot/modules/chat_memory.go`, `AGENTS.md`
**Commit:** 06fe601
**Applied fix:** There was no existing "deleted" signal in `ctx.Data`, so two signals were added. The watchers that delete in the update's own run and then continue (blacklist, both lock handlers, antiflood) call `markUpdateModerated(ctx)` before deleting, and `chatMemoryWatchRoom` returns on `updateModerated(ctx)`. The removals that happen after their update ended (the AI spam verdict in `processAISpam`, `memberReqDeleteMessage`, the single choke point of the member requirements) write a 1 h Redis marker `xenobot:chat:{<chat>}:mod:<msg>`. An ambient task re-reads it in `chatMemoryAdmit` (before the provider call) and in `chatMemoryWritable` (before the write), failing closed. The forward blocklist needed no change, because the ambient path already skips forwards. Captcha holds end the update at group -10, so group 13 never sees them. Tests: `TestModerationWatchersMarkTheUpdate`, `TestRoomMemorySkipsModeratedMessages`, `TestAsyncModerationWritesTheMarker`.
**Stated limits (documented in AGENTS.md):** a verdict that lands after the writer's last check, deletions by the self-destruct or edit-grace rules, and the earlier messages of an antiflood burst are not seen. The aispam and member-requirements marker narrows the race window but cannot close it, because those deletes are asynchronous by design. The ambient cooldowns are spent when a moderated message is refused at admission (the IN-05 behaviour, unchanged).
**Status:** fixed: requires human verification (the privacy rule is logic; the race window above is by design).

### WR-01: Deep link always computes and throws away the full group list

**Files modified:** `xenobot/modules/chat_memories_view.go`, `xenobot/modules/chat_memories_view_test.go`
**Commit:** 35b6ecb
**Applied fix:** `memoriesDeepLinkHandler` now parses the payload and makes the one live check of the named group; the wasted `memoriesHome` call is gone and the false doc comment is corrected. I chose not to adopt the review's variant that opens the picker for a bare `mem_`: an existing test pins the opaque "unavailable" answer for a payload naming no group, and an unparsable payload getting the same opaque text is the safer, oracle-free behaviour. Test: `TestMemoriesDeepLinkChecksOnlyTheNamedGroup` (exactly one `getChatMember` for the named group, none for a bare or unparsable payload).

### WR-06: Single-group empty state says "in any of your groups"

**Files modified:** `xenobot/modules/chat_memories_view.go`, `xenobot/modules/chat_memories_view_test.go`, `locales/{en,es,fr,hi,id,pt,ru,uk}.yml`, `xenobot/i18n/memories_locale_test.go`
**Commit:** 164677e
**Applied fix:** New key `memories_pm_group_empty` ("I keep no notes about you in {group}.") in all 8 locales with a row in `memoriesLocaleLimits`. `memoriesGroupView` now returns `memoriesGroupEmptyScreen` (the group's escaped title, Back to the list, Close); `memories_pm_empty` stays for the all-groups home. The review's "See all groups" button reuses the existing Back label (`settings_btn_back`, `a=l&p=1`), so no second key was needed. Test: `TestMemoriesGroupEmptyStateNamesOnlyThatGroup` (group command, deep link and open button; the aggregate text stays for a member with no notes anywhere). `make check-translations`, `make check-docs` and the full `./xenobot/i18n` package pass.

### WR-05: Clear all reports "everything deleted" after checking only the notes

**Files modified:** `xenobot/modules/chat_memory.go`, `xenobot/modules/chat_memories_view.go`, `xenobot/modules/chat_memories_view_test.go`, `AGENTS.md`
**Commit:** fc10268
**Applied fix:** Added `chatMarkForgottenStrict` (the error-returning marker write; `chatMarkForgotten` now wraps it with the same log line) and `chatForgetMemberStrict`, which writes the marker first, tries the notes, follow-up and reminder deletes whatever the others did, and returns the joined errors. Clear all answers `memories_delete_failed` for any of them (the rule `/forgetme` already follows) and draws the Done screen only on full success; the existing notes-left check is kept. `chatForgetMemberAt` (leave handling) is unchanged. Test: `TestMemoriesClearAllReportsFailedDeletes` (failing follow-up delete and failing reminder delete: failure alert, no Done screen, notes still tried, marker present).

### WR-02: `/memories` has no throttle; each draw makes up to 20 calls on the shared pacer

**Files modified:** `xenobot/modules/chat_memories_view.go`, `xenobot/modules/chat_memories_view_test.go`, `AGENTS.md`
**Commit:** af3ba2a
**Applied fix:** Of the review's three options I took the per-user cooldown: a list draw (`/memories` in private, the `l` Prev/Next/Back buttons) claims `xenobot:chat:mem:view:cd:<user>` (`SET NX`, `memListCooldown` 3 s) first; a refused draw is silent (the query is still answered once) and makes no Telegram call. It fails open without Redis or on a Redis error, as a cost control and not a privacy gate (every note still needs its live membership check). An action naming one group (one check) and the group-chat branch are not throttled. A cached verified-group set was rejected because it would show titles and counts of a group the member just left, and a separate pacer key family would still let one member spend its own budget. `newMemoriesEnv` sets the cooldown to 0 so the other tests redraw freely. Test: `TestMemoriesListDrawIsThrottledPerMember`.

### WR-03: Ambient captures share the 16-slot writer queue and can shed addressed updates fleet-wide

**Files modified:** `xenobot/modules/chat_memory.go`, `xenobot/modules/chat_room_memory_queue_test.go` (new), `AGENTS.md`
**Commit:** f8520f4
**Applied fix:** The queue is per replica, so the narrow fix is a per-replica bound rather than a Redis counter: `chatMemoryEnqueue` keeps at most `chatMemoryRoomQueueMax` (a quarter of the queue, 4) ambient captures waiting (`chatMemoryRoomQueued`, taken at enqueue and given back when the worker dequeues, and on the draining and queue-full paths). A capture beyond it is shed (counted, Debug line by IDs) and `chatMemoryOfferRoom` gives its cooldowns back. The budget is still reserved at admission. The misleading comment on the cooldown variables now states the real guarantee. No goroutine, drain or handler group was added. Test: `TestRoomMemoryCannotFillTheWriterQueue` (a blocked worker, 7 offers: 4 accepted, 3 refused with cooldowns returned, an addressed job still queues, count returns to 0 after the drain).

## Skipped Issues

None.

## Verification

- Ran in the main checkout (use_worktrees not used). `CGO_ENABLED=0 go build ./...` and `go vet -tags testtools ./xenobot/modules` clean.
- Targeted tests (all passed): the six new/extended families above, plus `TestChatMemory*`, `TestMemories*`, `TestRoomMemory*`, `TestChime*`, `TestForgetMe*`, `TestChatForgetMember`, `TestBlacklist*`, `TestLock*`, `TestAntiflood*`, `TestAISpam*`, `TestMemberReqDelete*`, `TestChatLore*`, `TestShutdownEnds*`, `TestSettingsRemember*`, `TestPhase33Codes`, and the guards `TestChatMemoryGuards`, `TestChimeGuards`, `TestChatLoreGuards`, `TestCommandRepliesStayInsideTheHandler`, `TestEventEngineCallers`, `TestPMCopyCallers`, `TestNoRawNewCommand`, `TestXenopersonaFactSheetMatchesRegistry`, `TestChatHelpFitsOneMessage` (`./xenobot/modules`, 42 s); `./xenobot/i18n` (full package, 78 s); `./xenobot/db/membermem`; `./xenobot/utils/chatprompt`; `make check-translations`; `make check-docs`.
- Not run (by instruction): the whole `./xenobot/modules` package, `make test`, `make lint` (golangci-lint is unavailable here). No raw zero-width or format characters were added to any Go file. `gofmt -l` is clean on every file I touched (the repository has unrelated pre-existing gofmt differences in other files, left alone).
- Unverified: behaviour against live Telegram and a real multi-replica deployment (the WR-04 async race window and the WR-03 per-replica bound are proved only in-process).

---

_Fixed: 2026-12-08_
_Fixer: Claude (gsd-code-fixer)_
_Iteration: 1_
