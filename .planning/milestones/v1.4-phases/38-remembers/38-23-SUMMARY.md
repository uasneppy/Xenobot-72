---
phase: 38-remembers
plan: 23
subsystem: backup-presence
tags: [backup, reset, import, lore, follow-ups, gap-closure, WR-03]

requires:
  - phase: 38-remembers
    provides: follow-up take-before-send (plan 38-22)
provides:
  - grouplore.ClearTx, grouplore.DeleteChatTx, followup.DeleteChatTx (Clear, DeleteChat delegate to them)
  - backup.clearPresence deletes lore and follow-ups with the switches it turns off
  - backup.importRemembersData keeps lore and follow-ups in step with the switches an import writes
affects: [38-24, 38-REVIEW WR-03]

actuals:
  tokens: 9000
  tasks: 1
  commits: 1
plan_head_before: 2100f1d
plan_head_after: 1688c90

key-files:
  created: [xenobot/db/backup/presence_remembers_data_test.go]
  modified: [xenobot/db/grouplore/repository.go, xenobot/db/followup/repository.go, xenobot/db/backup/backup.go, AGENTS.md]

key-decisions:
  - "Lore turned on from off by an import is emptied with last_log_id kept (ClearTx(tx, chat, 0)), not deleted; the backup package cannot read the Redis ring so it cannot raise last_log_id as the page does (stated limit)."
  - "A switch that stays on across an import keeps its data."
  - "Neither table is exported or imported; reset and switch-changing imports delete or empty them. REQUIREMENTS.md SAFE-01 wording ('out of backup, export, import, reset') is not edited here; the orchestrator owns it."

requirements-completed: []
status: complete
---

# Phase 38 Plan 23: Presence reset and import keep lore and follow-ups in step with their switches (review WR-03) Summary

`/reset presence` now deletes the chat's lore row and follow-ups in the same transaction that deletes the `chat_presence` row, and an import deletes, empties or keeps the two data sets according to the Remembers switches it writes, so a switch can no longer come back on in front of stale data.

## What was built

- G1/F1: `grouplore.ClearTx`, `grouplore.DeleteChatTx` and `followup.DeleteChatTx` take the caller's transaction; `Clear`, `DeleteChat` delegate. Package comments reworded (tables never exported or imported).
- B1: `clearPresence` deletes both data sets; new `importRemembersData` (called in `importPresence` before `presence.ReplacePortableTx`) reads the stored switches inside the transaction and: lore off deletes the row, lore on from off empties it, lore staying on keeps it; follow-ups off or on-from-off are deleted, staying on keeps them. A file with no presence settings returns before any of this.
- T1: `TestBackupPresenceRemembersData` with five subtests.
- AGENTS.md: the four edits the plan names, in the same commit.

## Red/green evidence

- Red (before B1/G1/F1): subtests "a reset deletes ...", "an import that turns the switches on from off starts clean" and "an import that writes the switches off deletes the data" FAILED; the "keeps the switches on" and "without presence settings" subtests PASSED, as predicted.
- Green: all five subtests PASS.

## Verification

- `go test -tags testtools -race -count=1 -run '^TestBackupPresenceRemembersData$' -v ./xenobot/db/backup`: PASS (five subtests).
- `go test -tags testtools -race -count=1 ./xenobot/db/backup ./xenobot/db/grouplore ./xenobot/db/followup ./xenobot/db/presence`: PASS.
- `go test -tags testtools -race -count=1 -run '^(TestChatLoreJob|TestApplyPresenceRemembers|TestSettingsRememberClear|TestRemembersEndToEnd|TestChatForgetMember|TestFollowupWorkerSends)$' ./xenobot/modules`: PASS.
- `go test -tags testtools -race -count=1 .`: PASS.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`; `gofmt -l` over the four Go files: empty.
- PostgreSQL-only tests skip locally (expected).

## Deviations from Plan

One note, no code deviation: the acceptance criterion `grep -c "grouplore\|followup" xenobot/db/backup/types.go` prints 0 "[HEAD=0]" is wrong at HEAD: it prints 1 before and after, because `types.go:269` is the pre-existing `FollowupsEnabled ... json:"followups_enabled"` switch field. `types.go` is untouched by this plan and neither table entered the export format.

## Commits

- `1688c90` fix(remembers): presence reset and import keep lore and follow-ups in step with their switches

## Artifacts produced

`grouplore.ClearTx`, `grouplore.DeleteChatTx`, `followup.DeleteChatTx`, `backup.importRemembersData`, extended `backup.clearPresence`, `TestBackupPresenceRemembersData`: all exist.

## Self-Check: PASSED
