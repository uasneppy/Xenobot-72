---
phase: 39-shows-up
plan: 03
subsystem: database
tags: [presence, settings, media, ritual, repository, postgres-integrity]

requires:
  - phase: 39-shows-up
    provides: models.ChatPresence six columns and models.ChatPresenceMedia (plan 39-01)
provides:
  - presence.Settings fields ReactTranslate, ReactRemind, ReactHighlight, MediaBanter, RitualMorning, RitualNight (msgpack xt xr xh xm xa xn)
  - six column-targeted setters and ListRitualChats with RitualCursorStart
  - xenobot/db/presence/media.go sticker and GIF repository
  - make test-postgres-integrity runs TestPresenceMediaCapConcurrent
affects: [39-04, 39-08, 39-14, 39-15]

actuals:
  tokens: 16000
  tasks: 1
  commits: 1
plan_head_before: ea63594
plan_head_after: 1ff3c96

key-files:
  created:
    - xenobot/db/presence/showsup.go
    - xenobot/db/presence/media.go
    - xenobot/db/presence/showsup_test.go
    - xenobot/db/presence/media_test.go
  modified:
    - xenobot/db/presence/repository.go
    - AGENTS.md
    - Makefile

key-decisions:
  - "Blocks C1, N1, N2, T1, T2 and D1-D4 applied verbatim; ReplacePortableTx left to plan 39-04."

requirements-completed: []

status: complete
---

# Phase 39 Plan 03: Presence settings and media repository Summary

The six Shows Up switches are read through the existing `chat_presence:<chat>` cache key (older cached values decode all six off) and written by column-targeted setters; `ListRitualChats` pages ritual groups by cursor in ascending chat ID order; the admins' sticker and GIF list has a soft cap of 10, duplicate refusal and chat-scoped deletes. One commit (1ff3c96).

## What was built

- `repository.go`: six `Settings` fields and their mapping in `GetFresh`.
- `showsup.go`: `RitualCursorStart`, `RitualChat`, `SetReactTranslate`, `SetReactRemind`, `SetReactHighlight`, `SetMediaBanter`, `SetRitualMorning`, `SetRitualNight`, `ListRitualChats`.
- `media.go`: `MaxMedia`, kind and length constants, `MediaAddResult`, `MediaItem`, `ListMedia`, `AddMedia`, `DeleteMediaByID`, `DeleteMediaChat`, `DeleteMediaChatTx`.
- Tests `TestShowsUpSettings`, `TestShowsUpSettingsOldCache`, `TestPresenceMedia`, `TestPresenceMediaCapConcurrent`.
- AGENTS.md (D1-D3) and Makefile (D4, `TestPresenceMediaCapConcurrent` in the `-run` list; `./xenobot/db/presence` was already in the package list).

## Deviations from Plan

None to the code. The four AGENTS.md/Makefile replacements were applied with a script that asserted each `old_string` occurs exactly once, instead of four Edit calls; the resulting text is identical.

## Verification

- Red: the four-test command failed to compile (`undefined: MediaItem`, `MediaKindSticker`, `MediaAddResult`, `AddMedia`, `ListMedia`).
- Green: `--- PASS` for `TestPresenceMedia`, `TestPresenceMediaCapConcurrent`, `TestShowsUpSettings`, `TestShowsUpSettingsOldCache`; `ok xenobot/db/presence`.
- Mutation (a): removing `ReactRemind: row.ReactRemind,` from `GetFresh` failed `TestShowsUpSettings/each_switch_is_a_column-targeted_write_that_keeps_the_others`; reverted. Mutation (b): `Where("id = ?", id)` in `DeleteMediaByID` failed `TestPresenceMedia/DeleteMediaByID_is_scoped_to_the_chat`; reverted.
- `go test -tags testtools -race -count=1 -run '^(TestApplyPresence|TestSettingsPresence|TestChatWatchSharesPresenceReads|TestPhase33Codes)' ./xenobot/modules`: ok (5.0 s).
- `go test -tags testtools -race -count=1 . ./xenobot/db/presence ./xenobot/db/backup`: all ok.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`; gofmt clean.
- Greps: `msgpack:"x[trhman]"` in repository.go 6, `cache.` in media.go 0, `RitualCursorStart` in AGENTS.md 1, `TestPresenceMediaCapConcurrent` in Makefile 1. The commit touches no backup, modules, go.mod or go.sum file. The PostgreSQL-only concurrent subtest is not run locally.

## Artifacts produced

Every symbol of the plan's Artifacts section exists (fields, `showsup.go` and `media.go` symbols, the four tests, the helpers `showsUpSwitches`, `mediaChat`, `sticker`, `mustAddMedia`, `mediaCount`, the Makefile entry).

## Self-Check: PASSED
