---
phase: 38-remembers
plan: 21
subsystem: chat-memory
tags: [member-memories, idle-expiry, touch, gap-closure]

requires:
  - phase: 38-remembers
    provides: membermem repository with the 180-day lazy idle expiry, notes writer (plans 38-04, 38-13, 38-20)
provides:
  - membermem.Touch with the staleness condition in its WHERE (a row idle for IdleExpiry is left as it is)
affects: [38-22, 38-REVIEW WR-01]

actuals:
  tokens: 6000
  tasks: 1
  commits: 1
plan_head_before: 21a4626
plan_head_after: 70e1a83

key-files:
  created: [xenobot/modules/chat_memory_idle_test.go]
  modified: [xenobot/db/membermem/repository.go, xenobot/db/membermem/repository_test.go, AGENTS.md]

key-decisions:
  - "Touch compares updated_at with a cutoff built from time.Now() exactly as the file's writes build updated_at, so the comparison is consistent on SQLite and PostgreSQL."

requirements-completed: []
status: complete
---

# Phase 38 Plan 21: Touch never revives expired notes (review WR-01) Summary

`membermem.Touch` now only moves `updated_at` of a row that is not yet idle for `IdleExpiry`, so the writer's unchanged path can no longer bring 181-day-old notes back into a member's prompts.

## What was built

- Task 1 (`70e1a83`): `Touch` WHERE gained `updated_at >= now-IdleExpiry`; doc comments of `Touch` and `IdleExpiry` updated. Tests `TestMemberMemoryTouchStale` (repository level) and `TestChatMemoryStaleNotesStayExpired` (writer level, new file `chat_memory_idle_test.go`). AGENTS.md: two edits (P38-01 sub-bullet and the `membermem` data paragraph), same commit.

## Red/green evidence

- Red: `TestMemberMemoryTouchStale` FAIL ("after Touch a stale row reads [\"Old secret note\"] (err <nil>), want none"); `TestChatMemoryStaleNotesStayExpired` FAIL ("expired notes came back after the writer: [\"Old secret note\"]"). Green: both PASS after the change.
- `TestMemberMemoryIdle` untouched and passing (git diff of `repository_test.go` shows only added lines).

## Verification

- `go test -tags testtools -race -count=1 ./xenobot/db/membermem`: PASS.
- `go test -tags testtools -race -count=1 -run '^(TestChatMemoryStaleNotesStayExpired|TestChatMemoryFollowupExtraction|TestChatMemoryWriterAndPrompt|TestChatMemoryForgetDuringWriter|TestChatMemoryForgetRace|TestChatMemoryFailuresChangeNothing|TestChatMemoryGuards|TestRemembersEndToEnd)$' -v ./xenobot/modules`: PASS (8 tests).
- `go test -tags testtools -race -count=1 .`: PASS.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- `gofmt -l` over the three Go files: empty; `grep -c "updated_at >= ?" repository.go` = 1.

## Deviations from Plan

None. Code, tests and AGENTS.md edits are the plan's verbatim blocks. (`gofmt -w` left the long `IdleExpiry` comment line as the plan words it.)

## Known Stubs

None.

## Threat Flags

None. T-38-64 mitigated by the WHERE condition and the two tests; T-38-SC: no new dependency.

## Artifacts produced

All present: `membermem.Touch` with `updated_at >= ?`; `TestMemberMemoryTouchStale` (`xenobot/db/membermem/repository_test.go`); `TestChatMemoryStaleNotesStayExpired` (`xenobot/modules/chat_memory_idle_test.go`).

## Self-Check: PASSED
