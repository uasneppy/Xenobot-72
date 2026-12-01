---
phase: 38-remembers
plan: 04
subsystem: database
tags: [follow-ups, repository, durable-queue, conditional-claims, gorm]

requires:
  - phase: 38-remembers
    provides: plan 38-01 models.ChatFollowup, the chat_followups table and the followup testmain
provides:
  - package xenobot/db/followup with MaxWhatRunes, MaxOpenPerMember, MaxOpenPerChat, ErrInvalidEntry, ErrInvalidToken, Entry, AddResult, Add, NewClaimToken, ClaimDue, StillHeld, Complete, Release, ReleaseStale, DeleteMember, DeleteChat, CountChat
affects: [38-05 and later Phase 38 plans that store, deliver or delete follow-ups]

actuals:
  tokens: 7200
  tasks: 2
  commits: 1
plan_head_before: 5dae2ba4f9b473fe5df5a0e66322ac85f74d56b3
plan_head_after: 99dbc1022a997c135fcf490214e2640b98f06db4

tech-stack:
  added: []
  patterns:
    - "durable queue with one conditional claim UPDATE read back by token, copied from xenobot/db/deletion/queue.go and adapted to a single row id"

key-files:
  created:
    - xenobot/db/followup/repository.go
    - xenobot/db/followup/repository_test.go
  modified: []

key-decisions:
  - "Release always moves due_at (unlike deletion.Release) so an uncounted release (rate limit, shutdown) still spaces the next try."
  - "Bad parameters that the plan has no named error for (claim limit or max attempts not positive, zero due time on Release) return ErrInvalidEntry, so the package keeps exactly the two errors the plan lists."

requirements-completed: []
status: complete
---

# Phase 38 Plan 04: The follow-up repository Summary

**`xenobot/db/followup` stores dated follow-ups durably with bounded volume (3 per member, 20 per chat, one per member and day) and claims, releases and deletes them race-safely by claim token (one commit).** Requirement IDs FUP-01, FUP-03 and RET-01 are left unmarked by the orchestrator's bookkeeping override.

## What was built

- `Add`: validates the entry (negative chat, positive user and message, trimmed text of 1..120 runes, `event_on` parsed with `2006-01-02`, non-zero due time), then in one transaction counts the member's open rows (`MemberCapped` at 3), the chat's (`ChatCapped` at 20), and inserts with `ON CONFLICT DO NOTHING` (`Duplicate` when no row landed). `due_at` is stored UTC truncated to the second.
- `NewClaimToken`: 16 random bytes as 32 hex characters.
- `ClaimDue`: one conditional `UPDATE ... WHERE id IN (SELECT ... ORDER BY due_at, id LIMIT ?) AND state = 'pending'`, rows read back by token.
- `StillHeld`, `Complete`, `Release`: act only on the row that still carries the token in state `acting`; `Release` always sets `due_at`, and with `countAttempt` deletes the row when `attempts + 1 >= maxAttempts`, else adds one attempt. Empty or over-long token is `ErrInvalidToken`.
- `ReleaseStale`: returns acting rows claimed before the cutoff to pending, no attempt counted.
- `DeleteMember` (pending and acting, one member, one chat), `DeleteChat`, `CountChat` (both states).
- No cache, no logging, errors wrapped with the chat ID only and never the follow-up text.

## Verification

- Red: `! go test -tags testtools -race -count=1 -run '^TestFollowup' ./xenobot/db/followup` failed to compile (`undefined: Entry`, `undefined: AddResult`, `undefined: Add`).
- Green: `go test -tags testtools -race -count=1 -run '^(TestFollowupAdd|TestFollowupClaimOneWinner|TestFollowupReleaseAndStale|TestFollowupDeletes)$' -v ./xenobot/db/followup` exit 0, `--- PASS` for all four functions and every subtest (`ok ... 1.104s`). The 8-claimer concurrency subtest is registered on PostgreSQL only and was not run locally, as expected.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: 0 issues.
- Acceptance greps: `func Complete(ctx context.Context, id int64, token string) error` count 1; `cache\.` count 0.

## Commits

- `99dbc10` feat(remembers): follow-up repository with conditional claims

## Deviations from Plan

None in design. One test-only slip fixed before the commit: the three-round counted-release subtest first claimed at a time earlier than the moved `due_at` of round 3; the claim time was moved to a day ahead (test clock, not a behavior change).

## Known Stubs

None.

## Threat Flags

None. T-38-10 (one conditional UPDATE claim, token-guarded Complete/Release/StillHeld, PostgreSQL one-winner subtest), T-38-11 (soft caps in the insert transaction, one row per member and day, 120-rune text, validated day) and T-38-12 (DeleteMember removes pending and acting rows of one member in one chat, tested) are mitigated as planned; go.mod/go.sum untouched.

## Artifacts produced

All present in `xenobot/db/followup/repository.go`: `MaxWhatRunes`, `MaxOpenPerMember`, `MaxOpenPerChat`, `ErrInvalidEntry`, `ErrInvalidToken`, `Entry`, `AddResult` (`Added`, `Duplicate`, `MemberCapped`, `ChatCapped`), `Add`, `NewClaimToken`, `ClaimDue`, `StillHeld`, `Complete`, `Release`, `ReleaseStale`, `DeleteMember`, `DeleteChat`, `CountChat`; tests `TestFollowupAdd`, `TestFollowupClaimOneWinner`, `TestFollowupReleaseAndStale`, `TestFollowupDeletes` in `repository_test.go`.

## Self-Check: PASSED
