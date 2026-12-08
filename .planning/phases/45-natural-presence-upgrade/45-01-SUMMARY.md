---
phase: 45-natural-presence-upgrade
plan: 01
subsystem: db, presence, backup
tags: [migrations, postgres, sqlite, msgpack, presence, backup]
requires:
  - phase: 44-continuity-and-persona-polish
    provides: topic-isolated rolling history and companion producer continuity
provides:
  - Migration 20261208120000_add_companion_presence_upgrade.sql (9 columns + updated idx_chat_presence_rituals)
  - models.ChatPresence fields (zero boolean GORM default tags)
  - db/presence msgpack rolling-deploy tags (af, rcm, cmd, rmh, rnh, rtid, wd, wy, wh), column-targeted setters, SetMediaLabel, extended ListRitualChats
  - modules/presence.go applyPresence* helpers
  - BackupModulePresence omitempty export/import/reset parity (RitualThreadID omitted on export)
affects: [45-02, 45-03, 45-04]
tech-stack:
  added: []
  patterns: [skipLocal cache invalidation, rolling-deploy msgpack zero-value normalization, omitempty portable backup]
key-files:
  created:
    - migrations/20261208120000_add_companion_presence_upgrade.sql
    - xenobot/db/migrations/companion_presence_upgrade_migration_test.go
    - xenobot/db/backup/presence_backup_test.go
  modified:
    - Makefile
    - xenobot/db/models/chat_presence.go
    - xenobot/db/presence/media.go
    - xenobot/db/presence/repository.go
    - xenobot/db/presence/showsup.go
    - xenobot/db/presence/speaking.go
    - xenobot/modules/presence.go
    - xenobot/db/backup/backup.go
    - xenobot/db/backup/types.go
key-decisions:
  - Zero GORM default tags on booleans; normalizeSettings fills 9/22/20 defaults for pre-v1.6 cached msgpack values.
  - RitualThreadID excluded from PresencePortableBackup to avoid cross-chat thread hijacking.
requirements-completed: [FLOW-01, CHIME-01, BANTR-01, RIT-01, RIT-02]
completed: 2026-12-08
---

# Phase 45 Plan 01: Schema, Cache, Repo, Apply Helpers, and Backup Parity Summary

## Commits
- `c16c900` — `feat(45-01): add Phase 45 presence schema, cache, repo, and apply helpers`
- `bcb5a17` — `feat(45-01): wire BackupModulePresence Phase 45 export/import/reset parity`

## Verification
- `CGO_ENABLED=0 go build ./...` — PASS
- `go test -tags testtools -race -count=1 ./xenobot/db/migrations ./xenobot/db/presence ./xenobot/db/backup` — PASS (`8.578s`, `2.936s`, `4.770s`)
- `make test-shard-check` — PASS
