---
phase: 39-shows-up
plan: 23
subsystem: presence-banter
tags: [showsup, banter, stickers, telegram-errors, review-fix]
requires:
  - phase: 39-shows-up
    provides: review-fix plan 39-22
provides:
  - "File-error-only 400 matching (`showsUpBanterRefused`) vs chat-rights 400 fallback (`showsUpBanterChatRefused`)"
affects: [showsup_banter, showsup_banter_test, AGENTS]
tech-stack:
  added: []
  patterns: [separate stale-file 400 deletion from chat-permission 400 preservation]
key-files:
  modified:
    - xenobot/modules/showsup_banter.go
    - xenobot/modules/showsup_banter_test.go
    - AGENTS.md
decisions:
  - "Only 400 descriptions containing file-error markers (`wrong file`, `file_id`, `file id`, `invalid file`, `sticker_`) delete an admin-added banter item; other non-target 400s preserve the list, give back the cooldown, count `showsUpBanterMissedCount`, and fall through to the text reply."
requirements-completed: [SHOW-02]
completed: 2026-12-02
---

# Phase 39 Plan 23: Preserve Banter Items on Non-File 400s Summary

Closed review finding **WR-05** from `39-REVIEW.md`.

## Changes
- **Banter error handling (`xenobot/modules/showsup_banter.go`)**:
  - Updated `showsUpBanterRefused` to match only 400 descriptions indicating a stale/invalid file (`wrong file`, `file_id`, `file id`, `invalid file`, `sticker_`).
  - Added `showsUpBanterChatRefused` for other non-target 400 errors (such as missing sticker/GIF send permissions): keeps the item in `chat_presence_media`, gives the cooldown back, increments `showsUpBanterMissedCount`, logs by IDs and error class only, and falls through to the text reply.
- **Tests & Docs**:
  - Added WR-05 failing test (`a chat-rights 400 keeps the item, gives the cooldown back, and falls through to text`) in `showsup_banter_test.go` (observed red before fix, green after) and updated `AGENTS.md`.
  - Verified green with `-race`, `go vet`, and `gofmt` (`6.676s`).
