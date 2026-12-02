---
phase: 39-shows-up
plan: 12
subsystem: presence
tags: [presence, remind, worker, delivery, shutdown]

requires:
  - phase: 39-shows-up
    provides: reminder repository (39-02), remind creation and shared helpers showsUpNow, showsUpRecordContext, showsUpRemindTitle, showsUpRemindKeyboard, showsUpRateLimited (39-11)
provides:
  - StartShowsUpWorker, one loop per process on the conversation pool's context, started in postInit right after StartFollowupWorker
  - runShowsUpRemindCycle and the per-row job (take before forward, drop or give back by the design's rules)
  - StopShowsUpWorkerForTest (testtools) called from main_test.go before db.DB is restored
affects: [39-13, 39-15, 39-16, 39-17]

actuals:
  tokens: 50000
  tasks: 1
  commits: 1
plan_head_before: 0b36782
plan_head_after: ee95b80

key-files:
  created:
    - xenobot/modules/showsup_worker.go
    - xenobot/modules/showsup_worker_test.go
    - xenobot/modules/showsup_worker_testtools.go
  modified:
    - main.go
    - main_test.go
    - AGENTS.md

key-decisions:
  - "Blocks T1, N1, N2, C1, C2 and D1 to D3 were extracted from the plan text by script (not retyped) and applied verbatim."

requirements-completed: []

status: complete
---

# Phase 39 Plan 12: Reminder worker and delivery Summary

A due reminder is claimed by token, checked against the window, member, switch and forget rules, taken (deleted) and only then forwarded to the member's private chat with one best-effort line and jump button; nothing is sent twice, and the loop ends with StopChat. One commit (ee95b80).

## What was built

- `showsup_worker.go`: `StartShowsUpWorker` (one loop, context from `chatContext()`, restarts after the pool is restored), `runShowsUpRemindCycle` (stale release, claim up to 10 by token, nothing without Redis), per-row job steps overdue, group, window, forgotten, member, forgotten again, then take and forward; 429 or pacer refusal restores the taken row due in ten minutes; 400, 403 and unknown outcomes leave it deleted.
- `showsup_worker_testtools.go`: `StopShowsUpWorkerForTest`; `main_test.go` calls it right after the follow-up stop; `main.go` gains exactly one line.
- AGENTS.md: D1 (Startup and shutdown bullet), D2 (Presence remind sentence), D3 (test families), applied with their plan text.

## Deviations from Plan

None - plan executed exactly as written.

## Verification

- Red: modules command failed to build (`undefined: runShowsUpRemindCycle`, `showsUpRemindSentCount`, `showsUpRemindSwitch`, `showsUpRemindDeferredCount`, `showsUpRemindTake`, `showsUpTick`, `showsUpWorkerMu`, `showsUpWorkerDone`).
- Green: `go test -tags testtools -race -count=1 -run '^(TestShowsUpWorkerSends|TestShowsUpWorkerWindow|TestShowsUpWorkerDrops|TestShowsUpWorkerDefers|TestShowsUpWorkerForgetDuringSend|TestShowsUpWorkerTwoReplicas|TestShowsUpWorkerStale|TestShutdownEndsShowsUp|TestShowsUpRemindCreate|TestShowsUpRemindCancel|TestCommandRepliesStayInsideTheHandler)$' -v ./xenobot/modules`: PASS, eleven top-level passes (`ok ... 4.843s`); subtests Window 6, Drops 10, Defers 4, ForgetDuringSend 3.
- `go test -tags testtools -race -count=1 -run 'FollowupWorker|ShutdownEndsFollowups|ShutdownEndsChat|ShutdownEndsPresence|ChatForget' ./xenobot/modules`: `ok 4.793s`. `go test -tags testtools -race -count=1 .`: `ok 1.101s`.
- `gofmt -l` on the three new Go files and `main_test.go`: nothing (`main.go` not formatted, per the plan). `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- Mutations a to j (each reverted, `showsup_worker.go` identical to the plan block afterwards) all FAILED in the named subtest: (a) the_delete_wins_the_take (plus the marker and failed-take subtests), (b) forward_outcome_unknown (plus the 400 and 403 forward cases), (c) 21:00_waits_for_10:00_tomorrow, (d) three_days_after_the_due_day_drops, (e) the_marker_alone_is_honoured_right_before_the_take (plus the failed-take subtest), (f) left (and kicked), (g) Remind_off, (h) forward_rate_limited_(429), (i) TestShowsUpWorkerStale, (j) TestShutdownEndsShowsUp.
- Gates: `grep -c 'modules.StartShowsUpWorker(b)' main.go` 1 and the commit's main.go diff is one added line; `modules.StopShowsUpWorkerForTest()` in main_test.go 1; `showsUpRemindProcess(b, row, token)` 1; non-comment `chatAnyProviderConfigured` in the new file 0; AGENTS.md `TestShutdownEndsShowsUp` 3 and `StopShowsUpWorkerForTest` 2; the commit touches no xenobot/db, xenobot/utils, xenobot/i18n, locales, migrations, go.mod or go.sum.

## Commits

- `ee95b80` feat(showsup): deliver a member's reminder in private the next morning

## Known Stubs

None.

## Threat Flags

None.

## Artifacts produced

Every symbol of the plan's "Artifacts this plan produces" section was verified with a grep: variables `showsUpWorkerMu`, `showsUpWorkerDone`, `showsUpRemindProcess`, `showsUpRemindTake`, `showsUpRemindSwitch`, `showsUpTick`, `showsUpRemindBatch`, `showsUpRemindStaleClaim`, `showsUpRemindCycleGuard`, `showsUpRemindJobTimeout`, `showsUpRemindBusyWait`, `showsUpRemindOverdueDays`, `showsUpRemindWindowStart`, `showsUpRemindWindowEnd`, counters `showsUpRemindSentCount` and `showsUpRemindDeferredCount`; functions `StartShowsUpWorker`, `showsUpWorkerRunning`, `showsUpTickOnce`, `runShowsUpRemindCycle`, `showsUpRemindReleaseStale`, `showsUpRemindClaim`, `showsUpHandleRow`, `showsUpRemindGiveBack`, `showsUpRemindNextTen`, `showsUpRemindProcessRow`, `showsUpRemindDropStep`, `showsUpRemindMemberStep`; types `showsUpRemindOutcome` with its five constants, `showsUpRemindStep`, `showsUpRemindJob` with methods now, busy, overdue, group, window, forgotten, member, forward, line, fields, end (one each); `StopShowsUpWorkerForTest`; the eight tests, `showsUpWorkerClient` (set, forwardCount, lastForward), `showsUpWorkerEnv` (seed, seedIn, cycle, wantNothingSent, wantPending), `newShowsUpWorkerEnv`, `showsUpWorkerDefaultNow`, `showsUpRemindLineText`.

## Notes

- The disk filled during the final verification (the Go build cache had grown to 54 GB); `go clean -cache` was run and the subtest count re-run passed. No source was affected.

## Self-Check: PASSED
