---
phase: 39-shows-up
plan: 04
subsystem: database
tags: [presence, backup, reset, import, reminders, postgres-integrity]

requires:
  - phase: 39-shows-up
    provides: six presence columns and setters (39-01, 39-03), reminder.DeleteChatTx (39-02), presence.DeleteMediaChatTx (39-03)
provides:
  - PresencePortableBackup react_translate, react_remind, react_highlight, media_banter, ritual_morning, ritual_night (all omitempty)
  - presence.ReplacePortableTx writes the six columns
  - clearPresence deletes the chat's reminders and sticker/GIF list
  - importShowsUpData keeps reminders in step with the Remind switch an import writes
affects: [39-08, 39-14]

actuals:
  tokens: 14000
  tasks: 1
  commits: 1
plan_head_before: d8c540e55e4137f2d2f34d1a6878cf167298a6d3
plan_head_after: f1c2934

key-files:
  created:
    - xenobot/db/backup/presence_showsup_test.go
  modified:
    - xenobot/db/presence/repository.go
    - xenobot/db/backup/types.go
    - xenobot/db/backup/backup.go
    - xenobot/db/backup/roundtrip_test.go
    - AGENTS.md

key-decisions:
  - "Blocks T1, T2, C1, C2, C3 and D1-D4 applied verbatim; importRemembersData left untouched, the Remind parity is its own function."

requirements-completed: []

status: complete
---

# Phase 39 Plan 04: Backup and reset parity Summary

The six Shows Up switches now travel in the presence backup module (omitted when off, so an old and a default file match), a presence reset deletes the group's reminders and its stickers and GIFs in the reset transaction, and an import that writes Remind off or turns it on from off deletes the reminders. No reminder or media item is exported or imported. One commit (f1c2934).

## What was built

- `repository.go`: `ReplacePortableTx` writes the six fields and the six columns of its column list.
- `types.go`: six `omitempty` fields in `PresencePortableBackup`.
- `backup.go`: export and import mapping, `reminder` import, `clearPresence` calls `reminder.DeleteChatTx` and `presence.DeleteMediaChatTx`, new `importShowsUpData(tx, chatID, remind)` called right after `importRemembersData`.
- Tests: `TestBackupPresenceShowsUp`, `TestShowsUpReset` (new file), `TestAllModulesRoundTripEveryMeaningfulField` extended (three fields per seeded row, six assertions).
- AGENTS.md D1-D4 (applied by a script asserting each `old_string` occurs exactly once; text identical to the plan).

## Deviations from Plan

None.

## Verification

- Red (before the change): `TestBackupPresenceShowsUp` failed (six missing keys, six `Should be true`); `TestShowsUpReset` failed in the reset subtest, "turns Remind on from off" and "writes Remind off" while "keeps Remind on" and "without presence settings" passed; `TestAllModulesRoundTripEveryMeaningfulField` failed on the six new assertions only.
- Green: `go test -tags testtools -race -count=1 -run '^(TestBackupPresenceShowsUp|TestShowsUpReset|TestAllModulesRoundTripEveryMeaningfulField)$' -v ./xenobot/db/backup`: all PASS, five `TestShowsUpReset/` subtests PASS.
- `go test -tags testtools -race -count=1 -run '^(TestBackup|TestCopySettings|TestSettingsBackup)' ./xenobot/modules`: ok (4.9 s).
- `go test -tags testtools -race -count=1 . ./xenobot/db/backup ./xenobot/db/presence ./xenobot/db/reminder`: all ok.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`; gofmt clean.
- Mutation (a): `if remind && stored.ReactRemind {` failed the three import subtests that change or keep Remind (turns on, keeps on, writes off); reverted. Mutation (b): deleting the `presence.DeleteMediaChatTx` block failed "a reset deletes the reminders and the stickers and GIFs"; reverted.
- Greps: `react_remind` in types.go 1, `chat_reminders|ChatReminder{|ChatPresenceMedia{` in types.go 0, `importShowsUpData` in AGENTS.md 1. The commit touches no `copy_settings.go`, go.mod, go.sum or main.go.
- PostgreSQL-only runs (`make test-postgres-integrity`) not executed locally.

## Artifacts produced

Every symbol of the plan's Artifacts section exists (six `PresencePortableBackup` fields, `importShowsUpData`, extended `clearPresence`/`exportPresenceData`/`importPresence`, `ReplacePortableTx` columns, `TestBackupPresenceShowsUp`, `TestShowsUpReset`, helpers `showsUpKeys`, `showsUpPresenceRow`).

## Self-Check: PASSED
