---
phase: 46-deeper-memory-recognition-and-transparency
fixed_at: 2026-12-08T00:00:00Z
review_path: /home/user/Xenobot-72/.planning/phases/46-deeper-memory-recognition-and-transparency/46-REVIEW.md
iteration: 2
findings_in_scope: 2
fixed: 2
skipped: 0
status: all_fixed
---

# Phase 46: Code Review Fix Report (iteration 2)

**Fixed at:** 2026-12-08
**Source review:** `.planning/phases/46-deeper-memory-recognition-and-transparency/46-REVIEW.md`
**Iteration:** 2

**Summary:**
- Findings in scope: 2 (WR-01, WR-02; the ids are new and unrelated to the first review's WR-01..WR-06)
- Fixed: 2
- Skipped: 0
- Out of scope: IN-07 (not covered by either fix, see below)

Verification ran in the main checkout (`workflow.use_worktrees` is false), with targeted `-tags testtools -race` runs only.

## Fixed Issues

### WR-01: The async moderation marker is written after the ambient writer has already sent the message to the provider

**Files modified:** `xenobot/modules/moderated_message.go`, `xenobot/modules/aispam.go`, `xenobot/modules/chat_watch.go`, `xenobot/modules/memberreq_watch.go`, `xenobot/modules/moderation_hold_test.go` (new), `AGENTS.md`
**Commit:** d479ab4
**Status:** fixed: requires human verification (privacy-sensitive ordering logic; the regression tests prove the ordering, a live provider was not exercised)

**What I measured first**
- AI spam (`checkAISpam`, group 3) enqueues a judgement for every eligible text message of a non-admin, non-approved, non-command sender in a group where it is on and TypeSafe is configured. It is not a prefiltered subset, so a "skip capture whenever AI spam accepted the message" design would switch ambient capture off for almost every member of those groups.
- The member requirements delete is not applied to every message. It applies only to messages the watcher (group -2) hands to an enforcement job: a name-rule violator, a held member, or a member with clean names whose lookup positives are not cached. With only name rules on, that is violators only. With lookup rules on, it is the first message per member per positive-cache window (30 min). The delete also needs the group's Delete messages switch on.

**Design chosen (adapted from the reviewer's suggestion)**
- *Member requirements:* `memberReqStartJob` now takes the update context and calls `markUpdateModerated` when the runner accepted the job and the settings' `DeleteMessages` is on. The decision is synchronous at group -2, before group 13 runs, and the existing `chatMemoryWatchRoom` check on `updateModerated` skips the capture. A refused job deletes nothing and marks nothing. With Delete messages off nothing changes.
- *AI spam:* instead of skipping capture (the reviewer's simple option) or a Redis "judged" key (which needs polling or a requeue-with-delay), I added an in-process `moderationHold`.
  - `checkAISpam` creates a hold and puts it on the update (`setUpdateModerationHold`) only when `aispamEnqueue` accepted the task.
  - `chatMemoryWatchRoom` runs all its cheap gates, then parks the offer on the hold with `hold.Defer(...)` instead of offering at once.
  - `processAISpam` calls `Release` on a keep verdict or a failed check, since neither deletes anything. That runs the parked offer once on the AI spam worker. `defer task.hold.Drop()` settles every other exit (delete verdict, shutdown cut-off, panic) and discards the offer.
  - The offer claims its ambient cooldowns and queue slot only when it runs, so a dropped message costs neither.
- No goroutine, shutdown drain, handler group or new Redis key was added. The memory writer worker is never blocked, so WR-03's queue protection is unaffected. No identifier or text is added to any request, log line or callback. Fail-closed holds: a delete verdict, a cut-off check and a panic all drop the capture, and an unreadable state never offers.
- The earlier Redis marker (`chatMarkModerated` and the `chatIsModerated` checks in admit and writable) stays as a second line.

**Stated limits (also in AGENTS.md and in `moderated_message.go`)**
- The room note of a message AI spam judges arrives one provider round trip later.
- A check that is cut off at shutdown never captures its message.
- The hold is in process. A removal decided on another replica is covered only by the Redis marker.
- A message the requirements hand to a job in a Delete-messages-on group is never captured, even when the job ends up deleting nothing (the safe direction).
- Self-destruct and edit-grace deletions, a flood burst's earlier messages, and the addressed writer (IN-07) are not covered.

**Tests** (`moderation_hold_test.go`)
- `TestModerationHold`: the parked offer runs once, in either order of Release and Defer, never after a Drop, and nil holds and a panicking offer are safe.
- `TestRoomMemoryWaitsForTheAISpamVerdict`: the real `checkAISpam` and `processAISpam` run behind a TypeSafe stand-in that holds its verdict.
  - Before the verdict the memory provider has seen no request.
  - Kept: one call and the note is stored.
  - Deleted: no provider call, no note, and the message is deleted.
  - Check failed (400): the capture goes ahead.
  - Not judged: captured at once.
- `TestRoomMemorySkipsMessagesTheRequirementsMayDelete`: rule broken with Delete messages on makes no provider call and stores no note. Delete messages off, or no rule broken, still captures.
- Mutation check: restoring `chat_watch.go` makes the AI spam test fail ("the provider saw 1 requests before the AI spam verdict") in kept, deleted and check-failed. Disabling the mark in `memberreq_watch.go` makes the requirements test fail ("provider calls = 1, want 0"). Both files were restored afterwards.

### WR-02: The list-draw cooldown silently swallows legitimate Prev, Next and Back taps

**Files modified:** `xenobot/modules/chat_memories_view.go`, `xenobot/modules/chat_memories_view_test.go`, `xenobot/i18n/memories_locale_test.go`, `locales/{en,es,fr,hi,id,pt,ru,uk}.yml`, `AGENTS.md`
**Commit:** 55dd226
**Status:** fixed

- No existing key fits (`memories_unavailable` would claim the view is broken), so I added `memories_wait` ("One moment, then try again.") to all 8 locale files, with no placeholders and a row in `memoriesLocaleLimits`.
- A refused button press (Prev, Next, Back) is now answered with the `memories_wait` toast (not an alert). The press is answered exactly once on every path: the claim moved before the answer, and each branch answers once.
- A refused private `/memories` gets one plain `memories_wait` reply per cooldown window. A second `SET NX` key, `xenobot:chat:mem:view:cd:<user>:told`, with the cooldown's lifetime, stops a resend loop from earning a reply per resend. It fails closed: no Redis or a Redis error says nothing.
- Cost protection is unchanged: the same 3 s `SET NX` claim, no membership call on any refused path, an action naming one group still not throttled, and still fail-open without Redis.
- `TestMemoriesListDrawIsThrottledPerMember` was extended. It checks that the repeat gets the wait text once and a second repeat gets nothing. The throttled press is answered exactly once with the toast and not as an alert. There are no extra membership checks, and the draw after the cooldown works again. Without the production change it fails ("a repeat inside the cooldown was not answered with the wait text once").
- AGENTS.md's cooldown bullet is updated (a refused draw is never silent).

## Skipped Issues

None.

## Not in scope

**IN-07** (the addressed writer does not read the AI spam marker) was left alone. Neither fix covers it: the hold covers only ambient captures. Dropping the `task.roomCapture &&` condition around `chatIsModerated` in `chatMemoryWritable` is the one-line fix the reviewer suggests. AGENTS.md now states that the addressed writer is not covered.

## Verification

- `CGO_ENABLED=0 go build ./...` and `go vet -tags testtools ./xenobot/modules` are clean. The five touched Go files are gofmt-clean, and no raw zero-width or format character is in any changed `.go` file.
- `make check-translations`, `make generate-docs` and `make check-docs` pass (no drift).
- `go test -tags testtools -race ./xenobot/i18n` passes in full (77 s).
- Targeted `./xenobot/modules` runs with `-race` all passed:
  - the new tests above and the existing moderated-message tests (`TestModerationWatchersMarkTheUpdate`, `TestRoomMemorySkipsModeratedMessages`, `TestAsyncModerationWritesTheMarker`);
  - `TestRoomMemory*`, `TestShutdownEndsRoomMemory`, `TestMemories*`;
  - `TestMemberReqWatcher*`, `TestMemberReqRunnerSheds`, the `TestCheckAISpam*` family and `TestLegacyAISpamRequests`;
  - the guard tests `TestChatMemoryGuards`, `TestChimeGuards`, `TestChatLoreGuards`, `TestPMCopyCallers`, `TestEventEngineCallers`, `TestCommandRepliesStayInsideTheHandler`, `TestXenopersonaFactSheetMatchesRegistry` and `TestShutdownDrainsAISpamChecks`.
- `TestCheckAISpamCommandCarveOut` fails when run in isolation, and it fails identically on the unmodified tree. It depends on the command registry being populated by other tests, so it is pre-existing and unrelated.
- The whole `xenobot/modules` package and `make test` were not run, per the instructions.

## Unverified

- The AI spam hand-off was proven against a TypeSafe stand-in and the fake Telegram client, not against a live provider or a multi-replica deployment.
- Note that if AI spam's provider is slow, the room notes of judged messages are delayed accordingly.

---

_Fixed: 2026-12-08_
_Fixer: Claude (gsd-code-fixer)_
_Iteration: 2_
