---
phase: 38-remembers
plan: 01
subsystem: database
tags: [postgres, migration, gorm, chat_presence, lore, followups]

requires:
  - phase: 36-memories
    provides: chat_member_memories migration and testmain shapes this plan copies
  - phase: 37-chime-ins
    provides: chat_presence speaking columns the new switches sort after
provides:
  - migration 20261205120000_add_remembers.sql (chat_group_lore, chat_followups, two chat_presence switches)
  - models.ChatGroupLore, models.ChatFollowup, ChatFollowupPending/ChatFollowupActing
  - models.ChatPresence.LoreEnabled and FollowupsEnabled (off by default)
  - harness registration and two package testmains (grouplore, followup)
affects: [38-02, 38-03, 38-04, all later Phase 38 plans]

actuals:
  tokens: 18000
  tasks: 2
  commits: 1
plan_head_before: 75e457ec2d0c0a31d9b3cea38851738d59a3cbc3
plan_head_after: 7375db6d2ef4da3f28a2c213d60ba91b202d4eaa

tech-stack:
  added: []
  patterns:
    - "append-only idempotent migration with inline named constraints, tested database-free and on PostgreSQL"

key-files:
  created:
    - migrations/20261205120000_add_remembers.sql
    - xenobot/db/models/chat_group_lore.go
    - xenobot/db/models/chat_followup.go
    - xenobot/db/grouplore/testmain_test.go
    - xenobot/db/followup/testmain_test.go
    - xenobot/db/migrations/remembers_migration_test.go
  modified:
    - xenobot/db/models/chat_presence.go
    - xenobot/modules/test_harness_test.go
    - xenobot/db/backup/testmain_test.go

key-decisions:
  - "Migration SQL copied verbatim from the Opus task source; models carry no GORM default tag."
  - "No backup, export, import or reset code touched; the new tables appear only in test harness lists."

requirements-completed: [LORE-01, FUP-03, SAFE-01]

status: complete
---

# Phase 38 Plan 01: Remembers schema Summary

Append-only migration, two models and two off-by-default chat_presence switches for per-group lore and dated follow-ups, with harness registration and migration tests (one commit).

## What was built

- `migrations/20261205120000_add_remembers.sql`: `chat_presence.lore_enabled` and `followups_enabled` (BOOLEAN NOT NULL DEFAULT FALSE), `chat_group_lore` (pk, items length check), `chat_followups` (unique `(chat_id, user_id, event_on)`, four named CHECKs, partial due and acting indexes). All idempotent, constraints inline, no transaction control.
- `models.ChatGroupLore`, `models.ChatFollowup` (+ state constants), `ChatPresence.LoreEnabled`/`FollowupsEnabled`, none with a `default:` tag.
- `&models.ChatGroupLore{}, &models.ChatFollowup{}` added to the `xenobot/modules` and `xenobot/db/backup` test harnesses; new `xenobot/db/grouplore` and `xenobot/db/followup` testmains.
- `TestRemembersMigrationStatements` (database-free, 6 statements in order, banned tokens, file ordering) and `TestRemembersMigrationDefaults` (PostgreSQL only).

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^TestRemembersMigration' ./xenobot/db/migrations` failed with `read 20261205120000_add_remembers.sql: ... no such file or directory`.
- Green: `go test -tags testtools -race -count=1 -run '^(TestRemembersMigrationStatements|TestRemembersMigrationDefaults|TestMemberMemoriesMigrationStatements)$' -v ./xenobot/db/migrations` PASS; statements test PASS, `TestRemembersMigrationDefaults` SKIP locally (no `XENOBOT_TEST_DATABASE`), the allowed skip.
- Extra, beyond the plan: ran `TestRemembersMigrationDefaults` for real on a throwaway local PostgreSQL 16 (database built by `TestRepositoryMigrationChain` with `XENOBOT_TEST_MIGRATION_CHAIN=true`, then `XENOBOT_TEST_DATABASE=true`): PASS, so the migration runs twice, defaults read zero, 23505/23514 name the right constraints, presence switches read false. The cluster was removed afterwards.
- `go vet -tags testtools ./xenobot/db/... ./xenobot/modules/` exit 0.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: 0 issues.
- `git diff --quiet c7ca679 -- xenobot/modules/copy_settings.go go.mod go.sum` exit 0; `git diff --stat -- xenobot/db/backup` lists only `testmain_test.go`; `grep -c "default:"` is 0 for both new model files.

## Commits

- `7375db6` feat(remembers): add the lore and follow-up tables and two presence switches

## Deviations from Plan

None - plan executed exactly as written (the optional real-PostgreSQL run is an addition, not a change).

## Known Stubs

None.

## Threat Flags

None. No new endpoints or trust-boundary surface beyond the plan's threat model.

## Artifacts produced

All present: migration file with `chat_group_lore`, `chat_followups`, `uk_chat_followups_member_day`, `chk_*` constraints, `idx_chat_followups_due`, `idx_chat_followups_acting`; `models.ChatGroupLore`, `models.ChatFollowup`, `ChatFollowupPending`, `ChatFollowupActing`, `ChatPresence.LoreEnabled`, `ChatPresence.FollowupsEnabled`; `xenobot/db/grouplore/testmain_test.go`, `xenobot/db/followup/testmain_test.go`; `TestRemembersMigrationStatements`, `TestRemembersMigrationDefaults`, const `remembersMigration`.

## Self-Check: PASSED
