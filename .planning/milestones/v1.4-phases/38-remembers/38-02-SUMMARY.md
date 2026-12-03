---
phase: 38-remembers
plan: 02
subsystem: database
tags: [chat_presence, msgpack, backup, apply-functions, lore, followups]

requires:
  - phase: 38-remembers
    provides: plan 38-01 columns chat_presence.lore_enabled and followups_enabled and the models
provides:
  - presence.Settings.LoreEnabled (msgpack lo) and FollowupsEnabled (msgpack fu)
  - presence.SetLoreEnabled and presence.SetFollowupsEnabled column-targeted upserts
  - presenceWrites.LoreEnabled/FollowupsEnabled seams and applyPresenceLoreEnabled/applyPresenceFollowupsEnabled
  - PresencePortableBackup lore_enabled/followups_enabled (omitempty), export, import, ReplacePortableTx
affects: [38-12, later Phase 38 plans that read the switches]

actuals:
  tokens: 14000
  tasks: 2
  commits: 1
plan_head_before: afd81c3
plan_head_after: e9d7068db03b74aeb5212ac7dee09c944b929f0c

tech-stack:
  added: []
  patterns:
    - "new boolean presence field: new msgpack tag, column-targeted setter, portableCols entry, omitempty backup field"

key-files:
  created:
    - xenobot/db/presence/remembers.go
    - xenobot/db/presence/remembers_test.go
    - xenobot/modules/presence_remembers_test.go
  modified:
    - xenobot/db/presence/repository.go
    - xenobot/modules/presence.go
    - xenobot/db/backup/types.go
    - xenobot/db/backup/backup.go
    - xenobot/db/backup/presence_backup_test.go

key-decisions:
  - "The clearing of lore and follow-ups inside the apply functions is left to plan 38-12, as the plan says; these only write the column and read back."
  - "roundtrip_test.go was not edited: TestAllModulesRoundTripEveryMeaningfulField passed unchanged."

requirements-completed: [LORE-01, FUP-01, SET-01, SAFE-01]

status: complete
---

# Phase 38 Plan 02: Presence switches Summary

Lore and Follow-ups switches are readable, writable and backup-portable like every other chat_presence field, off by default and rolling-deploy safe (one commit).

## What was built

- `xenobot/db/presence/remembers.go`: `SetLoreEnabled` and `SetFollowupsEnabled`, each `defaultRow` plus `upsertColumns` of its own column only (a Go false is written, cache key dropped by `upsertColumns`).
- `presence.Settings` gains `LoreEnabled` (`msgpack:"lo"`) and `FollowupsEnabled` (`msgpack:"fu"`); mapped in `GetFresh`, set in `ReplacePortableTx`'s row, and both columns appended to `portableCols`.
- `PresencePortableBackup` gains the two fields with `omitempty`; `exportPresenceData` and `importPresence` carry them. No new table or row type in `backup.go`.
- `presenceWrites` seams `LoreEnabled`/`FollowupsEnabled` and `applyPresenceLoreEnabled`/`applyPresenceFollowupsEnabled` (copies of `applyPresenceVoiceMatch`; log lines carry the chat ID only).
- Tests: `TestRemembersSettings`, `TestRemembersSettingsOldCache` (presence), `TestBackupPresenceRemembers` (backup), `TestApplyPresenceRemembers` (modules).

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^TestRemembersSettings' ./xenobot/db/presence` failed to compile: `s.LoreEnabled undefined`, `undefined: SetFollowupsEnabled`; `go vet` of backup and modules failed with `got.LoreEnabled undefined` and `undefined: applyPresenceLoreEnabled`.
- Green, all exit 0 with `--- PASS`:
  - `go test -tags testtools -race -count=1 -run '^(TestRemembersSettings|TestRemembersSettingsOldCache)$' -v ./xenobot/db/presence`
  - `go test -tags testtools -race -count=1 -run '^(TestBackupPresenceRemembers|TestBackupPresenceSpeaking|TestBackupPresencePersonality|TestAllModulesRoundTripEveryMeaningfulField)$' -v ./xenobot/db/backup`
  - `go test -tags testtools -race -count=1 -run '^TestApplyPresenceRemembers$' -v ./xenobot/modules`
  - extra: whole `./xenobot/db/presence` package `ok`.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: 0 issues.
- Acceptance greps: `msgpack:"lo"` 1, `msgpack:"fu"` 1, `lore_enabled,omitempty` 1, `followups_enabled,omitempty` 1, `chat_group_lore|chat_followups` in backup.go 0, `copy_settings.go` unchanged.

## Commits

- `e9d7068` feat(remembers): presence switches for lore and follow-ups

## Deviations from Plan

None - plan executed exactly as written. `xenobot/db/backup/roundtrip_test.go` needed no edit.

## Known Stubs

None.

## Threat Flags

None. T-38-04 (old cache decodes both false, tested), T-38-05 (only booleans exported, omitempty, no new table in backup.go) and T-38-06 (failed write returns `presenceSaveFailed`, tested) are mitigated as planned.

## Artifacts produced

All present: `xenobot/db/presence/remembers.go` with `SetLoreEnabled`, `SetFollowupsEnabled`; `Settings.LoreEnabled` (lo), `Settings.FollowupsEnabled` (fu); `PresencePortableBackup.LoreEnabled`/`FollowupsEnabled`; `portableCols` entries `lore_enabled`, `followups_enabled`; `presenceWrites.LoreEnabled`/`FollowupsEnabled`; `applyPresenceLoreEnabled`, `applyPresenceFollowupsEnabled`; the four tests and `xenobot/modules/presence_remembers_test.go`.

## Self-Check: PASSED
