---
phase: 39-shows-up
plan: 21
subsystem: presence-pacing
tags: [showsup, pacer, rate-limit, translate, reminders, rituals, review-fix]
requires:
  - phase: 39-shows-up
    provides: review-fix plan 39-20
provides:
  - "`showsUpPaced` and `chatSendReplyIssued` reporting whether a Telegram request was actually issued through `chatPacer`"
  - "WR-03 fixes at reminder forward, reminder confirmation, and ritual send"
  - "IN-01 fix keeping the translate per-message latch on issued unknown send errors"
affects: [chat_send, showsup_worker, showsup_remind, showsup_ritual, showsup_translate, AGENTS]
tech-stack:
  added: []
  patterns: [pacer invocation tracking excluding 429 retry_after]
key-files:
  modified:
    - xenobot/modules/chat_send.go
    - xenobot/modules/showsup_worker.go
    - xenobot/modules/showsup_remind.go
    - xenobot/modules/showsup_ritual.go
    - xenobot/modules/showsup_translate.go
    - xenobot/modules/showsup_worker_test.go
    - xenobot/modules/showsup_remind_test.go
    - xenobot/modules/showsup_ritual_test.go
    - xenobot/modules/showsup_translate_test.go
    - AGENTS.md
decisions:
  - "showsUpPaced resets issued to false if Telegram returns a 429 retry_after so a subsequent retry timeout inside wait still classifies as never issued."
requirements-completed: [SHOW-01, SHOW-03]
completed: 2026-12-02
---

# Phase 39 Plan 21: Pacer Issuance Tracking and Translate Latch Summary

Closed review findings **WR-03** and **IN-01** from `39-REVIEW.md`.

## Changes
- **Pacer issuance (`xenobot/modules/chat_send.go`)**:
  - Added `showsUpPaced(ctx, call) (err error, issued bool)` and `chatSendReplyIssued` (with `chatSendReply` delegating to it).
- **WR-03 call sites (`showsup_worker.go`, `showsup_remind.go`, `showsup_ritual.go`)**:
  - `forward()`: `!issued` restores the taken row (`shutdown` when root ended, else `rate limited`).
  - `showsUpRemindConfirm()`: `!issued` deletes the unconfirmed row and counts dropped.
  - `chatRitualSend()`: `!issued` gives back the daily claim (`shutdown` when root ended, else `rate limited`).
- **IN-01 (`showsup_translate.go`)**:
  - `chatTranslateSend()` uses `chatSendReplyIssued` and releases the per-message latch only when `!issued || showsUpRateLimited(err)`, keeping the latch on issued unknown send errors (e.g. 5xx).
- **Tests & Docs**:
  - Added TDD red tests using `showsUpBlockPacerOnce` and `showsUpTranslateFailClient`; all verified green with `-race`, `go vet`, and `gofmt`. Updated `AGENTS.md`.
