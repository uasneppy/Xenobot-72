---
phase: 39-shows-up
plan: 01
subsystem: database
tags: [postgres, migration, gorm, chat_presence, reminders, presence-media]

requires:
  - phase: 38-remembers
    provides: migration, model and testmain shapes this plan copies (chat_followups, chat_presence switches)
provides:
  - migration 20261206120000_add_shows_up.sql (chat_reminders, chat_presence_media, six chat_presence switches, partial ritual index)
  - models.ChatReminder (ChatReminderPending/ChatReminderActing), models.ChatPresenceMedia (ChatPresenceMediaSticker/ChatPresenceMediaGIF)
  - models.ChatPresence.ReactTranslate, ReactRemind, ReactHighlight, MediaBanter, RitualMorning, RitualNight (off by default)
  - harness registrations and the xenobot/db/reminder package testmain
  - make test-postgres-integrity runs TestShowsUpMigrationDefaults
affects: [39-02, all later Phase 39 plans]

actuals:
  tokens: 14000
  tasks: 1
  commits: 1
plan_head_before: 530ad6a
plan_head_after: 563117d

tech-stack:
  added: []
  patterns:
    - "append-only idempotent migration with inline named constraints, tested database-free and on PostgreSQL"

key-files:
  created:
    - migrations/20261206120000_add_shows_up.sql
    - xenobot/db/models/chat_reminder.go
    - xenobot/db/models/chat_presence_media.go
    - xenobot/db/reminder/testmain_test.go
    - xenobot/db/migrations/shows_up_migration_test.go
  modified:
    - xenobot/db/models/chat_presence.go
    - xenobot/modules/test_harness_test.go
    - xenobot/db/backup/testmain_test.go
    - xenobot/db/presence/testmain_test.go
    - AGENTS.md
    - Makefile

key-decisions:
  - "Migration SQL, models and tests copied verbatim from the plan's exact-code blocks; no model carries a GORM default tag."
  - "No backup, export, import or reset code touched; the new tables appear only in test harness lists."

requirements-completed: [SHOW-01, SHOW-02, SHOW-03]

status: complete
---

# Phase 39 Plan 01: Shows Up schema Summary

Append-only migration, two models and six off-by-default chat_presence switches for reminders, admin-added stickers and GIFs and timezone rituals, with harness registration, migration tests, the PostgreSQL integrity entry and the AGENTS.md schema bullets (one commit).

## What was built

- `migrations/20261206120000_add_shows_up.sql` (block N1 verbatim): six `chat_presence` BOOLEAN switches, `idx_chat_presence_rituals`, `chat_reminders` (unique `(chat_id, user_id, message_id)`, two named CHECKs, partial due and acting indexes) and `chat_presence_media` (unique `(chat_id, file_unique_id)`, three named CHECKs, chat index). Idempotent, constraints inline.
- `models.ChatReminder`, `models.ChatPresenceMedia`, the six `ChatPresence` fields, AutoMigrate registrations in the modules harness, the backup testmain, the presence testmain and the new `xenobot/db/reminder` testmain.
- `TestShowsUpMigrationStatements` (database-free) and `TestShowsUpMigrationDefaults` (PostgreSQL only); Makefile `test-postgres-integrity` entry; four AGENTS.md bullets (reminders, media, the six switches, Phase 39 test families).

## Deviations from Plan

None - plan executed exactly as written.

## Verification

- Red (before the migration file): `go test -tags testtools -race -count=1 -run '^TestShowsUpMigration' ./xenobot/db/migrations` FAIL, `read 20261206120000_add_shows_up.sql: open .../migrations/20261206120000_add_shows_up.sql: no such file or directory`.
- Green: `go test -tags testtools -race -count=1 -run '^(TestShowsUpMigrationStatements|TestShowsUpMigrationDefaults|TestRemembersMigrationStatements)$' -v ./xenobot/db/migrations` PASS (`TestShowsUpMigrationStatements` PASS, `TestShowsUpMigrationDefaults` SKIP: no PostgreSQL DSN locally, an allowed skip, CI runs it through `make test-postgres-integrity`).
- `go vet -tags testtools ./xenobot/db/... ./xenobot/modules/` PASS.
- `go test -tags testtools -race -count=1 -run '^(TestApplyPresenceRemembers|TestBackupPresenceRemembers)$' ./xenobot/modules` ok.
- `go test -tags testtools -race -count=1 . ./xenobot/db/migrations ./xenobot/db/models ./xenobot/db/backup ./xenobot/db/presence ./xenobot/db/reminder` all ok (`reminder`: `[no tests to run]`).
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...` `0 issues.`; `gofmt -l` over the eight Go files printed nothing.
- Acceptance greps: no `default:` in the two new models, no ADD CONSTRAINT/REFERENCES/CONCURRENTLY/NOT VALID in the migration, AGENTS.md and Makefile markers present once; `git diff --stat -- xenobot/db/backup` lists only `testmain_test.go`; `copy_settings.go`, `main.go`, `go.mod`, `go.sum` unchanged.

## Commits

- `563117d` feat(showsup): add the reminder and media tables and six presence switches

## Known Stubs

None.

## Threat Flags

None.

## Artifacts produced

Confirmed present: file `migrations/20261206120000_add_shows_up.sql` with both tables, all constraints and indexes and the six columns; `models.ChatReminder`, `models.ChatPresenceMedia`, constants `ChatReminderPending`, `ChatReminderActing`, `ChatPresenceMediaSticker`, `ChatPresenceMediaGIF`; `ChatPresence.ReactTranslate`, `ReactRemind`, `ReactHighlight`, `MediaBanter`, `RitualMorning`, `RitualNight`; `xenobot/db/reminder/testmain_test.go`; `TestShowsUpMigrationStatements`, `TestShowsUpMigrationDefaults`, const `showsUpMigration`, helper `showsUpStatements`; Makefile entry for `TestShowsUpMigrationDefaults`.

## Self-Check: PASSED
