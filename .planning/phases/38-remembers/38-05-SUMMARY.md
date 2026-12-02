---
phase: 38-remembers
plan: 05
subsystem: database
tags: [member-memories, idle-expiry, repository, gorm]

requires:
  - phase: 38-remembers
    provides: existing xenobot/db/membermem repository (Phase 36) with Get, Replace, ReplaceIf, Delete
provides:
  - membermem.IdleExpiry (180 days, P38-01), membermem.Touch, and stale-row handling in membermem.Get and membermem.ReplaceIf
affects: [later Phase 38 plans that call membermem.Touch when a member is active]

actuals:
  tokens: 3500
  tasks: 2
  commits: 1
plan_head_before: 89f335e7b7f55dc9e3e94e9b9b1058c82993bf57
plan_head_after: 5418995

tech-stack:
  added: []
  patterns:
    - "lazy expiry: a stale row reads as absent and is overwritten or deleted by the next writer, no sweeper"

key-files:
  created: []
  modified:
    - xenobot/db/membermem/repository.go
    - xenobot/db/membermem/repository_test.go

key-decisions:
  - "A stale row inside ReplaceIf takes the not-found branch with one difference: the row still exists, so an empty expected list overwrites it with Updates, or deletes it when nothing is kept; a non-empty expected list writes nothing."

requirements-completed: []
status: complete
---

# Phase 38 Plan 05: Member notes idle expiry Summary

**Member notes idle for 180 days now read as absent (`Get`), are replaced or deleted by the next writer (`ReplaceIf`), and `Touch` keeps an active member's notes alive; no sweeper (one commit).** Requirement ID RET-01 is left unmarked by the orchestrator's bookkeeping override.

## What was built

- `var IdleExpiry = 180 * 24 * time.Hour` with a doc comment naming P38-01, and an unexported `stale(row)` helper.
- `Get`: a row whose `UpdatedAt` is before `now - IdleExpiry` returns `nil, nil`.
- `Touch(ctx, chatID, userID)`: updates `updated_at` of an existing row to now; a missing row is no error and creates nothing; the error carries only IDs.
- `ReplaceIf`: inside the locked transaction a stale row takes the absent branch. Expected notes non-empty: write nothing. Expected empty: overwrite the stale row (or delete it when `kept` is empty) and report applied.
- `Delete` is unchanged and still removes a stale row.

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^TestMemberMemoryIdle$' ./xenobot/db/membermem` failed to build (`undefined: Touch`).
- Green: `go test -tags testtools -race -count=1 -run '^TestMemberMemory' -v ./xenobot/db/membermem` exit 0: `--- PASS` for `TestMemberMemoryStorage`, `TestMemberMemoryReplaceIf`, `TestMemberMemoryIdle` (`ok ... 1.068s`). `TestNormalize` and the pre-existing tests are untouched.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: 0 issues.
- Acceptance grep: `grep -c "P38-01" xenobot/db/membermem/repository.go` is at least 1.

## Commits

- `5418995` feat(remembers): member notes expire after 180 idle days

## Deviations from Plan

None. The test additionally covers a stale row emptied by `ReplaceIf(nil, nil)` and a stale row against a writer that expected notes (both stated by the plan's behavior).

## Known Stubs

None.

## Threat Flags

None. T-38-13 and T-38-14 are mitigated as planned (stale row reads as absent, overwritten or deleted by the next writer inside the locked transaction, `Delete` still removes it, all proved in `TestMemberMemoryIdle`); go.mod/go.sum untouched.

## Artifacts produced

All present: `membermem.IdleExpiry`, `membermem.Touch`, stale handling in `membermem.Get` and `membermem.ReplaceIf` (`xenobot/db/membermem/repository.go`); `TestMemberMemoryIdle` (`repository_test.go`).

## Self-Check: PASSED
