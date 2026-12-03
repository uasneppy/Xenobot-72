---
phase: 39-shows-up
plan: 22
subsystem: presence-reminders
tags: [showsup, reminders, rate-limit, redis, cache, review-fix]
requires:
  - phase: 39-shows-up
    provides: review-fix plan 39-21
provides:
  - "Protected-content cache key `xenobot:presence:{<chat>}:rmd:pc` (`showsUpRemindProtectedTTL` = 10 minutes)"
  - "Hourly reminder-add budget `xenobot:chat:rmd:b:u|c|g:...` (10/member, 200/group, 2000/global) via `chatReserveWith`"
  - "Ruling departing from P39-06 ('no cooldown') per review WR-04"
affects: [showsup_remind, showsup_remind_test, AGENTS]
tech-stack:
  added: []
  patterns: [fail-closed Redis budget before stamp, cached getChat protected flag with fallback title resolution]
key-files:
  modified:
    - xenobot/modules/showsup_remind.go
    - xenobot/modules/showsup_remind_test.go
    - AGENTS.md
decisions:
  - "Ruling (WR-04 departure from P39-06): enforced an hourly reminder-add budget (`rmd:b`: 10/member, 200/group, 2000/global) before writing the stamp and cached `HasProtectedContent` for 10 minutes (`rmd:pc`) to stop unthrottled 🫡 add/remove cycles from amplifying onto `chatPacer`. Removals (`showsUpRemindCancel`) remain unbudgeted."
requirements-completed: [SHOW-01]
completed: 2026-12-02
---

# Phase 39 Plan 22: Reminder Add Budget and Protected-Content Cache Summary

Closed review finding **WR-04** from `39-REVIEW.md`.

## Changes
- **Protected-content cache (`xenobot/modules/showsup_remind.go`)**:
  - Added `showsUpRemindProtectedKey(chatID)` (`rmd:pc`, `showsUpRemindProtectedTTL = 10 * time.Minute`) and `showsUpRemindProtectedAndTitle`.
  - Cached protected (`"1"`) groups reject new reminder adds silently with zero `getChat` calls; cached unprotected (`"0"`) groups resolve the title from `mru.Chat.Title` or `chats.GetChatBasicInfoCachedContext` with zero `getChat` calls.
- **Hourly add budget (`xenobot/modules/showsup_remind.go`)**:
  - Added `chatRemindBudgetFamily = "rmd:b"` (`10` per member, `200` per group, `2000` global) checked via `chatReserveWith` before writing the stamp; over-budget or Redis-fault adds shed silently while removals remain unbudgeted.
- **Ruling**:
  - Departed from design decision **P39-06** ("no cooldown" on reminders) per WR-04 to prevent fleet-wide `chatPacer` amplification.
- **Tests & Docs**:
  - Added `TestShowsUpRemindBudgetAndProtectedCache` (TDD red-first), updated `TestShowsUpRemindCancel` out-of-order subtest (`getChats != 1 || private != 2` due to `rmd:pc` cache), and updated `AGENTS.md`.
  - Verified green with `-race`, `go vet`, and `gofmt` (`6.891s`).
