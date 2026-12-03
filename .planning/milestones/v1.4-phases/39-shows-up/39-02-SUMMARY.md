---
phase: 39-shows-up
plan: 02
subsystem: database
tags: [reminders, repository, claim, gorm, postgres-integrity]

requires:
  - phase: 39-shows-up
    provides: models.ChatReminder and the chat_reminders table (plan 39-01)
provides:
  - package xenobot/db/reminder (Add, NewClaimToken, ClaimDue, Take, Restore, Release, ReleaseStale, DeleteOne, DeleteMember, DeleteChat, DeleteChatTx, CountChat)
  - make test-postgres-integrity runs TestReminderClaimOneWinner over ./xenobot/db/reminder
affects: [39-11, 39-12, 39-13]

actuals:
  tokens: 14000
  tasks: 1
  commits: 1
plan_head_before: 5d5fe02
plan_head_after: 27e6fba

key-files:
  created:
    - xenobot/db/reminder/repository.go
    - xenobot/db/reminder/repository_test.go
  modified:
    - AGENTS.md
    - Makefile

key-decisions:
  - "Repository and tests copied verbatim from the plan's blocks N1 and T1; no Complete and no StillHeld, the worker drops a row with Take."

requirements-completed: []

status: complete
---

# Phase 39 Plan 02: Reminder repository Summary

`xenobot/db/reminder`, a method-for-method copy of the follow-up repository: caps of 5 open reminders per member and 100 per chat with typed results, one conditional `ClaimDue` read back by a 32-hex token, `Take` before the send, `Restore` after a rate limit, `DeleteOne` for the cancel, and the delete and count helpers. One commit.

## What was built

- `xenobot/db/reminder/repository.go` (block N1 verbatim): IDs only, no cache, no text.
- `xenobot/db/reminder/repository_test.go` (block T1 verbatim): `TestReminderAdd`, `TestReminderClaimOneWinner` (concurrent subtest registered on PostgreSQL only), `TestReminderTakeRestore`, `TestReminderReleaseAndStale`, `TestReminderDeletes`.
- AGENTS.md (D1 repository description in the `chat_reminders` Data bullet, D2 test families bullet) and Makefile (D3 `TestReminderClaimOneWinner` in the `-run` list, D4 `./xenobot/db/reminder` in the package list).

## Deviations from Plan

None - plan executed exactly as written.

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^TestReminder' ./xenobot/db/reminder` failed to compile with `undefined: Entry`, `undefined: AddResult`, `undefined: Add`, `undefined: NewClaimToken`, `undefined: ClaimDue`.
- Green: the five families PASS (`--- PASS: TestReminderAdd`, `TestReminderClaimOneWinner`, `TestReminderTakeRestore`, `TestReminderReleaseAndStale`, `TestReminderDeletes`; `ok ... xenobot/db/reminder`).
- Mutation 1: dropping `claim_token` from `Take`'s WHERE made `TestReminderTakeRestore/Take_deletes_only_for_the_holder` FAIL; reverted. Mutation 2: `member >= MaxOpenPerMember+100` made `TestReminderAdd/member_cap` FAIL; reverted. Green again afterwards.
- `go test -tags testtools -race -count=1 . ./xenobot/db/reminder`: both `ok`.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`; `gofmt -l xenobot/db/reminder/` printed nothing.
- Greps: `cache.` in repository.go 0; `func Take(`/`Restore(`/`DeleteOne(` 3; Makefile `TestReminderClaimOneWinner` 1 and `./xenobot/db/reminder` 1; AGENTS.md `reminder.CountChat` 1.

## Commits

- `27e6fba` feat(showsup): reminder repository

## Known Stubs

None.

## Threat Flags

None.

## Artifacts produced

Confirmed present in `xenobot/db/reminder/repository.go`: `MaxOpenPerMember`, `MaxOpenPerChat`, `ErrInvalidEntry`, `ErrInvalidToken`, `Entry`, `AddResult` (`Added`, `Duplicate`, `MemberCapped`, `ChatCapped`), `Add`, `NewClaimToken`, `ClaimDue`, `Take`, `Restore`, `Release`, `ReleaseStale`, `DeleteOne`, `DeleteMember`, `DeleteChat`, `DeleteChatTx`, `CountChat`; tests and helpers `reminderChat`, `entryFor`, `storedRows`, `mustAdd`, `rowByID`, `claimOne`, `seedReminders`; Makefile entry.

## Self-Check: PASSED
