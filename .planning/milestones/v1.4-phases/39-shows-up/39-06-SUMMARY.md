---
phase: 39-shows-up
plan: 06
subsystem: presence
tags: [presence, apply-helpers, switches, reminders, retention]

requires:
  - phase: 39-shows-up
    provides: schema, repositories (presence setters, reminder.DeleteChat) and backup parity (plans 39-01 to 39-05)
provides:
  - presenceWrites.ReactTranslate, ReactRemind, ReactHighlight, MediaBanter, RitualMorning, RitualNight seams
  - chatRemindersDeleteChat seam
  - applyPresenceReactTranslate, applyPresenceReactRemind, applyPresenceReactHighlight, applyPresenceMediaBanter, applyPresenceRitualMorning, applyPresenceRitualNight
  - applyPresenceSwitch (shared helper for switches that own no data)
affects: [39-07, 39-08, 39-13]

actuals:
  tokens: 12000
  tasks: 1
  commits: 1
plan_head_before: ec81d2e
plan_head_after: 613d45a

key-files:
  created:
    - xenobot/modules/presence_showsup_test.go
  modified:
    - xenobot/modules/presence.go
    - AGENTS.md

key-decisions:
  - "Blocks C1-C5, T1 and D1-D2 applied verbatim; Remind goes through applyPresenceDataSwitch with reminder.DeleteChat, the other five through the new applyPresenceSwitch."
  - "Media banter Off keeps the admins' stickers and GIFs; chatRemindersDeleteMember is left to design task 13."

requirements-completed: []

status: complete
---

# Phase 39 Plan 06: Apply functions for the six Shows Up switches Summary

One write path per Shows Up switch in `xenobot/modules/presence.go`, with Remind's reminders kept in step with its switch (P39-19). One commit (613d45a).

## What was built

- Six `presenceWrites` seams (defaults `presence.SetReactTranslate` ... `presence.SetRitualNight`), the `chatRemindersDeleteChat` variable and the six `applyPresence*` functions plus `applyPresenceSwitch`, inserted above `applyPresenceDataSwitch` (blocks C1 to C5 verbatim).
- `TestApplyPresenceShowsUp` with seven subtests (block T1 verbatim).
- AGENTS.md: the apply-function description in the Phase 39 Data bullet and the test name in the Phase 39 test families bullet.

## Deviations from Plan

None - plan executed exactly as written. `gofmt -w` on `presence.go` swapped the two out-of-order imports (`models`, `lockdown`) as the plan predicted.

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^TestApplyPresenceShowsUp$' ./xenobot/modules` failed to build: `undefined: applyPresenceReactTranslate` (and the other five), `presenceWrites.ReactTranslate undefined` (and the rest), `undefined: chatRemindersDeleteChat`.
- Green: `-run '^(TestApplyPresenceShowsUp|TestApplyPresenceRemembers)$' -v` PASS, all seven `TestApplyPresenceShowsUp/` subtests and the ten of `TestApplyPresenceRemembers`.
- `-run 'ApplyPresence|SettingsPresence|Phase33Codes|Remembers|ChatWatchSharesPresenceReads' ./xenobot/modules`: `ok ... 6.734s`. `go test -tags testtools -race -count=1 .`: `ok`.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`; `gofmt -l` on the two Go files prints nothing.
- Mutation (a): Remind through `applyPresenceSwitch` failed `remind_on_deletes_leftovers_first`, `remind_on_with_a_failing_delete_writes_nothing`, `remind_off_writes_the_switch,_then_deletes` and `remind_off_with_a_failing_delete_keeps_the_written_switch`; reverted. Mutation (b): `err != nil && false` in `applyPresenceSwitch` (the line also occurs in `applyPresenceDataSwitch`, so the edit was anchored inside `applyPresenceSwitch`) failed `a_failed_write_is_presenceSaveFailed_and_stores_nothing`; reverted, green again afterwards.
- Gates: six `func applyPresence...` lines, one `applyPresenceSwitch`, three `chatRemindersDeleteChat`, AGENTS.md `applyPresenceRitualNight` 1 and `TestApplyPresenceShowsUp` 2; the commit touches no `copy_settings.go`, `xenobot/db`, `main.go`, go.mod or go.sum.

## Commits

- `613d45a` feat(showsup): apply functions for the six Shows Up switches

## Known Stubs

None.

## Threat Flags

None.

## Artifacts produced

Confirmed present: `presenceWrites` fields `ReactTranslate`, `ReactRemind`, `ReactHighlight`, `MediaBanter`, `RitualMorning`, `RitualNight`; `chatRemindersDeleteChat`; the six `applyPresence*` functions; `applyPresenceSwitch`; test `TestApplyPresenceShowsUp` with `showsUpSwitch`, `showsUpSwitchTable`, `showsUpSeedReminder`, `showsUpReminderCount`.

## Self-Check: PASSED
