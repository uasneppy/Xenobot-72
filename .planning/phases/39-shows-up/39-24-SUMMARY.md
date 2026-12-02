---
phase: 39-shows-up
plan: 24
subsystem: presence-rituals-i18n
tags: [showsup, rituals, pagination, rate-limit, i18n, review-fix]
requires:
  - phase: 39-shows-up
    provides: review-fix plan 39-23
provides:
  - "`chatReserveChat` helper in `chat_run.go` reserving `:c:` and `:g:` budgets without a `:u:` slot"
  - "IN-02 window/day re-check before claiming in `chatRitualRun`"
  - "IN-03 same-tick cursor wrap in `showsUpRitualNextPage`"
  - "IN-05 shortened Spanish `chat_help_msg` with >= 100 UTF-16 units headroom below 4096"
affects: [chat_run, showsup_ritual, showsup_ritual_test, locales/es.yml, showsup_help_test, AGENTS]
tech-stack:
  added: []
  patterns: [chat+global budget helper, same-tick cursor wrap on empty tail page]
key-files:
  modified:
    - xenobot/modules/chat_run.go
    - xenobot/modules/showsup_ritual.go
    - xenobot/modules/showsup_ritual_test.go
    - locales/es.yml
    - xenobot/i18n/showsup_help_test.go
    - AGENTS.md
decisions:
  - "Rituals reserve only group (`:c:`) and global (`:g:`) hourly budget slots via `chatReserveChat`, eliminating the duplicate user ID 0 key."
  - "When a non-start cursor page of `ListRitualChats` returns empty, `showsUpRitualNextPage` wraps and re-lists from `RitualCursorStart` within the same tick."
requirements-completed: [SHOW-01, SHOW-03]
completed: 2026-12-02
---

# Phase 39 Plan 24: Ritual Window/Cursor/Budget Hardening and Spanish Help Margin Summary

Closed review Info findings **IN-02**, **IN-03**, **IN-05**, and **IN-08** from `39-REVIEW.md`.

## Changes
- **Group+global budget helper (`xenobot/modules/chat_run.go`, `showsup_ritual.go`)**:
  - Extracted `chatBudgetStep` and `chatReserveSteps`; kept `chatReserveWith` delegating to it and added `chatReserveChat`.
  - Updated `chatRitualRun` to call `chatReserveChat` (IN-08, removing user ID 0 `:u:` key).
- **Ritual window & pagination (`xenobot/modules/showsup_ritual.go`)**:
  - IN-02: `chatRitualRun` re-checks `showsUpRitualDue` before taking the daily claim, skipping with `showsUpRitualSkippedCount` and claiming nothing if the window closed or local day changed while queued.
  - IN-03: `showsUpRitualNextPage` re-lists from `presence.RitualCursorStart` in the same tick if a non-start cursor returns an empty tail page, then updates the cursor on the wrapped page.
- **Spanish help headroom (`locales/es.yml`, `xenobot/i18n/showsup_help_test.go`)**:
  - IN-05: trimmed redundant Spanish phrasing in `chat_help_msg` while keeping every command, `1000`, `<code>group</code>`/`pm`/`staff`, and the `/forgetme` words; added explicit `<= 3996` UTF-16 assertion for `es` in `TestShowsUpHelpTexts`.
- **Verification**:
  - Observed TDD red failures on all four items, then verified green with `gofmt -l`, `go vet -tags testtools ./xenobot/... .`, `CGO_ENABLED=0 go build ./...`, `make check-translations`, `make check-docs`, `./xenobot/i18n` (`130.024s`), and targeted `./xenobot/modules` tests (`15.434s`).
