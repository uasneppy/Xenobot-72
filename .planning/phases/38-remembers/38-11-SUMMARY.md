---
phase: 38-remembers
plan: 11
subsystem: chat
tags: [followups, worker, startup, shutdown]

requires:
  - phase: 38-remembers
    provides: followup repository (38-04), chatprompt follow-up text (38-05/38-06), presence.FollowupsEnabled (38-07), follow-up extraction (38-10)
provides:
  - StartFollowupWorker and runFollowupCycle: the loop that asks about a stored plan once, the day after, in waking hours
  - followupProcessRow with the design's per-row order, the gate script, tunables, counters and seams
  - presenceFollowupGapKey, presenceFollowupDayKey, the stats section hook and the main.go start line
  - the AGENTS.md startup bullet
affects: [38-12 and later retention, settings and safeguard plans]

actuals:
  tokens: 12000
  tasks: 2
  commits: 1
plan_head_before: c2451c5
plan_head_after: efec731

key-files:
  created:
    - xenobot/modules/chat_followup_worker.go
    - xenobot/modules/chat_followup_worker_test.go
  modified:
    - xenobot/modules/presence.go
    - xenobot/modules/chat_run.go
    - main.go
    - AGENTS.md

key-decisions:
  - "A row is handled by a followupRun whose steps each return a verdict (go, drop, gone, defer, retry, sent), so the per-row order stays readable and under the cyclomatic limit; one finish writes the outcome."
  - "An unreadable switch, an unreadable member status or a failed gate or claim check gives the row back free in 10 minutes: unknown never sends and never deletes."
  - "A model that writes nothing between the tags deletes the row (the instruction invites silence); a provider error or a refusal is a counted retry."

requirements-completed: []
status: complete
---

# Phase 38 Plan 11: The follow-up worker Summary

**A follow-up that comes due is now asked about once: as a reply to the member's own message in its topic, with no @, between 09:00 and 21:00 in the group's zone, never after the member left or opted out, never twice, and with no new shutdown drain (one commit).** Requirement IDs FUP-02, FUP-03 and SAFE-01 are left unmarked by the orchestrator's bookkeeping override.

## What was built

- `chat_followup_worker.go`:
  - `StartFollowupWorker(b)`: state `followupWorkerMu` and `followupWorkerDone`; returns while a loop runs, starts a new one after the pool was restored; context is `chatContext()`; the goroutine starts with `defer close(done)` and `defer error_handling.RecoverFromPanic`; one cycle at once, then one per `followupTick`.
  - `runFollowupCycle(ctx, b) int`: skips without a server-wide provider, while draining or after the context ended; `followup.ReleaseStale` (10 minutes); stops without Redis (no claim, nothing lost); `followup.ClaimDue` (3 rows, one token); each row through `followupHandleRow`: past the 4-minute cycle guard or while draining it is released free, otherwise it is counted in `chatJobs` (taken before `chatDraining` is read) and run through the package variable `followupProcess` under its own recover.
  - `followupProcessRow` (= `followupProcess`): overdue (> event_on + 3 days) and Staff Group drop; fresh switches (conversations, Memories, follow-ups, provider); lockdown defers 30 minutes; the 09:00-21:00 window defers to the next 10:00 local (`followupNextTen`); one live `getChatMember` through `chatPaced` (left, kicked, restricted out, a 4xx other than 429 drop; anything unreadable waits 10 minutes); `chatAudienceAllows`; the gate script (verbatim from the Opus plan) for the day cap 3 (next day 10:00) and the 30-minute gap; breaker read only plus the `fu:b` budgets 1/4/60; one `chatConverse` call (lane `followup`, `Static: chatprompt.Static()`, `FollowupDynamic`, `FollowupUser`, `FollowupMaxTokens`) filtered by `chatFilterReplyMax(.., ChimeMaxRunes)`; `followup.StillHeld` right before the send; `chatSendReply` with `allowMissingReply` false.
  - Send outcomes: sent completes the row, counts the day (`INCR` + `EXPIRE` 172800), remembers the ID in the mine set and leaves the transcript alone; a deleted source drops; a 429 or pacer refusal waits 10 minutes with the gap given back; any other error drops (a lost follow-up beats a second one).
  - Tunables, counters, `followupComplete` seam (every delete of a claimed row), `followupStatsSection`.
- `presence.go`: `presenceFollowupGapKey` (`...:fu:gap`) and `presenceFollowupDayKey` (`...:fu:day:<day>`).
- `chat_run.go`: `chatStatsSection` appends `followupStatsSection()`.
- `main.go`: `modules.StartFollowupWorker(b)` on the line after `modules.StartDeletionWorker(b)` (one added line, none removed).
- `AGENTS.md`: the Phase 38 startup bullet after the Phase 37 chime-ins bullet, verbatim from the Opus plan.
- `chat_followup_worker_test.go`: the nine test functions, `newFollowupEnv`, `followupSeed`, and a small `followupClient` that makes `getChatMember` and `sendMessage` fail on demand and counts send attempts.

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^(TestFollowupWorker|TestShutdownEndsFollowups)' ./xenobot/modules` failed to build (`undefined: followupNow`, `followupUserHourlyBudget`, `followupTick`, `runFollowupCycle`, `presenceFollowupGapKey`, `presenceFollowupDayKey`, `followupSentCount`, `followupRetryWait`, `followupBusyWait`).
- Green: `go test -tags testtools -race -count=1 -run '^(TestFollowupWorker|TestShutdownEndsFollowups|TestCommandRepliesStayInsideTheHandler)' -v ./xenobot/modules` all PASS: Sends, Window (3 subtests), Drops (12), Defers (9), ForgetDuringCall, TwoReplicas, NoRedis, Stale, TestShutdownEndsFollowups, TestCommandRepliesStayInsideTheHandler (empty allow-list, unchanged). `-count=3` of the worker tests also passes.
- Wider run `-run '^(TestChat|TestShutdown|TestChime|TestCommandReplies|TestEventEngine|TestPMCopyCallers|TestMain|TestPresence|TestSettingsChat|TestMemory)' ./xenobot/modules`: `ok` (31 s).
- Mutation check (reverted): disabling the `!held` branch made `TestFollowupWorkerForgetDuringCall` fail with a line sent.
- `grep -c "modules.StartFollowupWorker(b)" main.go` = 1; `git diff` of main.go is exactly one added line.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`

## Commits

- `efec731` feat(remembers): the follow-up worker asks once how a plan went (Task 1 made no commit, per the plan's commit protocol)

## Deviations from Plan

- The plan did not say what an unreadable switch, an unreadable member status or a failed gate read does; the row is given back free in 10 minutes rather than deleted (unknown never acts, and a transient fault must not lose a follow-up). The design's text for an empty answer says "release counted", while the plan's test list says an empty reply is dropped and not a failure; I followed the plan's tests (the instruction asks the model to write nothing when asking is not natural), and a provider error or a refusal is a counted retry as the design says.
- `TestShutdownEndsFollowups` flushes the miniredis before restarting the loop: the cut-off call spent the member's one hourly budget unit (units are spent before the call, as in every other lane), so within the same hour the restarted loop would defer.
- A shutdown during the send itself deletes the row (unknown outcome), as the design says; a shutdown anywhere before the send releases it free with the gap given back.

## Open questions for the reviewer

- After the v3.4.3 merge the conversation, chime-in and other lanes use `chatprompt.StaticFor(code)` and add the reply-language line and reminder. The plan and its test fix the follow-up request at `chatprompt.Static()` with no `ReplyLanguage`, so the follow-up line follows only the dynamic block's `Language` name. Should the follow-up use `StaticFor(code)`, `ReplyLanguageName` and the reminder like the other lanes? Not improvised here.

## Known Stubs

None.

## Threat Flags

None: no new endpoint, auth path or schema; the plan's T-38-31 to T-38-36 mitigations are implemented and tested (two-replica claim, `StillHeld`, the reply with no @, window, log fields by IDs only, no new drain).

## Artifacts produced

All present in `xenobot/modules/chat_followup_worker.go`: `StartFollowupWorker`, `runFollowupCycle`, `followupProcess` (= `followupProcessRow`), `followupNextTen`, `followupNow`, `followupGateScript`, vars `followupTick`, `followupBatch`, `followupStaleClaim`, `followupCycleGuard`, `followupJobTimeout`, `followupMaxAttempts`, `followupRetryWait`, `followupBusyWait`, `followupOverdueDays`, `followupWindowStart`, `followupWindowEnd`, `followupDayCap`, `followupGap`, `followupUserHourlyBudget`, `followupChatHourlyBudget`, `followupGlobalHourlyBudget`, const `followupBudgetFamily` ("fu:b"), counters `followupSentCount`, `followupDroppedCount`, `followupDeferredCount`, `followupFailedCount`, seam `followupComplete`, `followupStatsSection`, state `followupWorkerMu`, `followupWorkerDone`. In `presence.go`: `presenceFollowupGapKey`, `presenceFollowupDayKey`. `main.go`: `modules.StartFollowupWorker(b)`. Tests and toolkit in `chat_followup_worker_test.go`: `TestFollowupWorkerSends`, `TestFollowupWorkerWindow`, `TestFollowupWorkerDrops`, `TestFollowupWorkerDefers`, `TestFollowupWorkerForgetDuringCall`, `TestFollowupWorkerTwoReplicas`, `TestFollowupWorkerNoRedis`, `TestFollowupWorkerStale`, `TestShutdownEndsFollowups`, `newFollowupEnv`, `followupSeed`. AGENTS.md: the Phase 38 bullet under "Startup and shutdown".

## Self-Check: PASSED
