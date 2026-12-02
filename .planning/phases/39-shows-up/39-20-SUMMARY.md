---
phase: 39-shows-up
plan: 20
subsystem: presence-reminders
tags: [showsup, reminders, redis, staff-group, review-fix]
requires:
  - phase: 39-shows-up
    provides: remind command (39-11), reminder worker (39-12)
provides:
  - Durable cancel tombstone (`rmd:x:<msg>:<user>`, 1h TTL) cleared atomically on newer add and checked before Restore/Take
  - Staff Group transient lookup error (`presenceUnknownStaffGroup`) defers 10 min instead of dropping reminders
affects: [showsup_remind, showsup_worker, AGENTS]
tech-stack:
  added: []
  patterns: [atomic Lua stamp + tombstone state transition, pointer identity check on presenceUnknownStaffGroup]
key-files:
  modified:
    - xenobot/modules/showsup_remind.go
    - xenobot/modules/showsup_worker.go
    - xenobot/modules/showsup_worker_test.go
    - AGENTS.md
decisions:
  - "Checked presenceStaffLookup(j.row.ChatID) == presenceUnknownStaffGroup in showsUpRemindJob.group() so production DB errors defer while test swaps on presenceStaffLookup returning a real *models.StaffGroup still drop."
requirements-completed: [SHOW-01]
completed: 2026-12-02
---

# Phase 39 Plan 20: Remind Cancel Tombstone and Staff Group Defer Summary

Closed review findings **WR-01** and **WR-02** from `39-REVIEW.md`.

## Changes
- **WR-01 (`xenobot/modules/showsup_remind.go`, `xenobot/modules/showsup_worker.go`)**:
  - Added `showsUpRemindCancelTTL` (1 h) and `showsUpRemindCancelKey` (`xenobot:presence:{<chat>}:rmd:x:<msg>:<user>`).
  - Updated `showsUpRemindStampScript` to atomically set `rmd:x` on removal and delete `rmd:x` on a newer add (with zero-ID test fallback in `showsUpRemindStamp`).
  - Added `showsUpRemindJob.cancelled()` step (before `member` and right before `forward`/`Take`), and checked `showsUpRemindIsCancelled` in `end()` right before `reminder.Restore` so a taken row whose 🫡 was removed during a rate-limited forward is dropped rather than restored.
- **WR-02 (`xenobot/modules/showsup_worker.go`)**:
  - Replaced `presenceIsStaffGroup(j.row.ChatID)` in `showsUpRemindJob.group()` with `presenceStaffLookup(j.row.ChatID)` checking `row == presenceUnknownStaffGroup` (`j.busy("staff group unreadable")`) vs `row != nil` (`showsUpRemindDropStep("staff group")`).
- **Tests & Docs (`xenobot/modules/showsup_worker_test.go`, `AGENTS.md`)**:
  - TDD red verified first (`TestShowsUpWorkerDefers/staff_group_lookup_unreadable` and `TestShowsUpWorkerCancelDuringForward`), then green across all 13 targeted tests + `go vet` + `gofmt`.
  - Updated `AGENTS.md` (Presence bullet, Phase 39 Redis keys, Phase 39 test families).
