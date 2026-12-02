---
phase: 38-remembers
plan: 22
subsystem: chat-followups
tags: [follow-ups, worker, take-before-send, gap-closure]

requires:
  - phase: 38-remembers
    provides: follow-up worker with the forget-marker checks in deliver (plan 38-20)
provides:
  - followup.Take (delete a held row for its holder) and followup.Restore (put a taken row back, caps skipped, ON CONFLICT DO NOTHING)
  - delete-before-send deliver; afterSend writes no row; a 429 or pacer refusal restores the row
affects: [38-23, 38-REVIEW WR-02]

actuals:
  tokens: 14000
  tasks: 2
  commits: 2
plan_head_before: 0f8df2c
plan_head_after: 8efee8b

key-files:
  created: [xenobot/db/followup/take_test.go, xenobot/modules/chat_followup_take_test.go]
  modified: [xenobot/db/followup/repository.go, xenobot/modules/chat_followup_worker.go, xenobot/modules/remembers_safety_test.go, AGENTS.md]

key-decisions:
  - "Take and Restore are new functions; Complete keeps its signature and still serves rows dropped before their take. StillHeld stays in the repository but the worker no longer calls it."
  - "A 429 or pacer refusal restores the row (nothing was sent); a failed take releases it free; every other failure leaves it deleted (a lost follow-up beats a second one)."

requirements-completed: []
status: complete
---

# Phase 38 Plan 22: A follow-up line is never sent twice (review WR-02) Summary

`deliver` now deletes the claimed row (`followup.Take`) right before the send and sends only when the take deleted it, so a failed write, a crash or a stale release after the send can no longer make the bot ask twice, and a forget during the provider call means nothing is sent.

## What was built

- Task 1 (`f719a24`): `followup.Take` and `followup.Restore` in `repository.go`, test `TestFollowupTakeAndRestore` (new `take_test.go`).
- Task 2 (`8efee8b`): seams `followupTake`/`followupRestore`, field `followupRun.taken`, method `followupRun.restore`, new `deliver` (38-20's `checkForgotten` stays first), `afterSend` without a delete, `finish` restoring a taken row after a rate limit. Tests `TestFollowupWorkerNeverTwice`, `TestFollowupWorkerTakeFails`, helper `followupSendHook`. AGENTS.md: the four edits the plan names, same commit.

## Red/green evidence

- Task 1 red: compile failure `undefined: Take`, `undefined: Restore`; green: whole `xenobot/db/followup` package PASS.
- Task 2 red: "a failed write after the send" FAIL ("sends = 2 after a failed write and a stale release, want exactly one") and "a stale release between the last check and the send" FAIL ("sends = 2, want exactly one"); the rate-limit subtest passed before and after, as the plan predicted. Green: all pass.
- Mutation check (reverted): take replaced by a no-op and a `followupComplete` after the send makes the first two NeverTwice subtests fail again with two sends (the 429 subtest also fails, row left `acting`). The first mutation attempt did not compile (unused variable), the second ran as recorded.

## Verification

- `go test -tags testtools -race -count=1 -v ./xenobot/db/followup`: PASS (TestFollowupTakeAndRestore and the existing tests).
- `go test -tags testtools -race -count=1 -run '^(TestFollowupWorkerNeverTwice|TestFollowupWorkerTakeFails|TestFollowupWorkerSends|TestFollowupWorkerWindow|TestFollowupWorkerDrops|TestFollowupWorkerDefers|TestFollowupWorkerForgetDuringCall|TestFollowupWorkerTwoReplicas|TestFollowupWorkerNoRedis|TestFollowupWorkerStale|TestShutdownEndsFollowups|TestFollowupWorkerForgottenMember|TestRemembersLogsCarryIDsOnly|TestRemembersRequestIsMinimal|TestRemembersEndToEnd|TestCommandRepliesStayInsideTheHandler)$' -v ./xenobot/modules`: PASS (16 tests).
- `go test -tags testtools -race -count=1 -run 'Followup|Remembers|ChatMemory|Forget|CommandRepliesStayInsideTheHandler' ./xenobot/modules`: PASS.
- `go test -tags testtools -race -count=1 ./xenobot/db/followup .`: PASS.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`; `gofmt -l` over the touched Go files: empty; `grep -c "followup.StillHeld|followupComplete(record, r.row.ID, r.token); err != nil"` in the worker: 0.

## Deviations from Plan

None. All code blocks, the one deliberate safety-subtest replacement ("complete fails after the send" became "the take fails before the send") and the AGENTS.md edits are the plan's verbatim text. No other existing test changed.

## Known Stubs

None.

## Artifacts produced

`followup.Take`, `followup.Restore`, `TestFollowupTakeAndRestore`, `followupTake`, `followupRestore`, `followupRun.taken`, `followupRun.restore`, `TestFollowupWorkerNeverTwice`, `TestFollowupWorkerTakeFails`, `followupSendHook`, subtest "the take fails before the send": all exist.

## Self-Check: PASSED
