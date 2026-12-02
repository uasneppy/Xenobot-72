---
phase: 39-shows-up
plan: 15
subsystem: presence
tags: [presence, rituals, timezone, conversation, shows-up-loop]

requires:
  - phase: 39-shows-up
    provides: ListRitualChats and RitualCursorStart (39-03), RitualUser (39-05), showsUpTake and the lane pattern (39-10), the Shows Up loop (39-12), chatJobPresence (39-14)
provides:
  - showsup_ritual.go, the ritual cycle, the ritual lane and the silent-group note (P39-13 to P39-17)
  - presenceSettingsPeek (the update's memo, never a read)
  - the four ritual counters showsUpRitualSentCount, showsUpRitualSilentCount, showsUpRitualSkippedCount, showsUpRitualFailedCount (P39-23, for plan 39-16)
affects: [39-16, 39-17]

actuals:
  tokens: 60000
  tasks: 1
  commits: 1
plan_head_before: 97b6465
plan_head_after: 3ecec92

key-files:
  created:
    - xenobot/modules/showsup_ritual.go
    - xenobot/modules/showsup_ritual_test.go
  modified:
    - xenobot/modules/chat_run.go
    - xenobot/modules/presence.go
    - xenobot/modules/chat_watch.go
    - xenobot/modules/showsup_worker.go
    - AGENTS.md

key-decisions:
  - "Blocks T1, N1, C1 to C7 and D1 to D3 were applied verbatim (T1 and N1 copied from the plan file by line range); every anchor was checked to occur exactly once first."

requirements-completed: []

status: complete
---

# Phase 39 Plan 15: Rituals Summary

A group with a morning or night ritual on now gets at most one quiet line a day of each kind in its own zone (from 09:00 or 22:00 plus the chat ID modulo 30 minutes, for 15 minutes), only after a member spoke, claimed before the provider call, given back on a failure that sent nothing (3 tries a day), kept on an unknown send, skipped in a spring-forward gap and never caught up. One commit (3ecec92).

## What was built

- `showsup_ritual.go`: the slot, window and offset, the gap-safe slot check, the silent-group check (`:seen` against `:rit:last`), `runShowsUpRitualCycle` (500 groups a tick from an in-memory cursor), the offer in the design's order, the ritual lane (`chatRitualQueue`, two workers, capacity 64) with the claim, the job's own checks, the try count, the read-only breaker, the `rit:b` budgets, one `chatConverse` call and the quiet send, and the four counters.
- `chat_run.go`: `chatEnsureWorkers` starts the lane; `chatProcessJob` makes the job's presence read right before request building; `chatJobPresence` notes an addressed message while a ritual is on. `presence.go`: `presenceSettingsPeek`. `chat_watch.go`: `chatWatch` ends with `showsUpSeenWatch`. `showsup_worker.go`: `showsUpTickOnce` runs the ritual cycle after the reminder cycle, and the header comment follows.
- `TestShowsUpRitual` (ten subtests), `TestShowsUpSeenWatch` (three), `TestShutdownEndsChatRitual` with the toolkit `newShowsUpRitualEnv`.
- AGENTS.md: D1 (lane under StopChat), D2 (the ritual rules in the Presence bullet), D3 (the test family sentence).

## Deviations from Plan

None - plan executed exactly as written. Ruling lines: none needed; every code, test and AGENTS.md anchor matched exactly once.

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^(TestShowsUpRitual|TestShowsUpSeenWatch|TestShutdownEndsChatRitual)$' ./xenobot/modules` failed to build with `undefined: showsUpRitualMu`, `undefined: showsUpRitualCursor`, `undefined: showsUpRitualQueued` (and more, stopped after ten errors).
- Green: the thirteen-test command (`-v`): thirteen top-level PASS, ten `TestShowsUpRitual/` and three `TestShowsUpSeenWatch/` subtests PASS, `ok 5.2 s`.
- Wider families (`ShowsUp|ShutdownEnds|ChatWatch|ChatStyle|ChatBuildRequest|Chime|FollowupWorker|ChatMedia|ChatReact|ChatAsk|ChatDeleted|ChatEndToEnd|PresenceArchive|PresenceConsensus|SettingsGestures`): `ok 24.9 s`. `go test -tags testtools -race -count=1 .`: `ok`. The plan modified no other package besides `xenobot/modules`, so no other package run was needed. `gofmt -l` on the six Go files: nothing. `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- Mutations a to k and m (each reverted from a scratchpad backup, tree verified clean afterwards, no `.bak` in the repository): (a) two_replicas_claim_once; (b) a_silent_group_takes_no_claim...; (c) the_offset,_the_slot_and_the_window and also outside_the_window_and_after_an_outage...; (d) a_spring-forward_gap...; (e) the_offset,_the_slot_and_the_window and six other subtests (a negative offset breaks every cycle subtest); (f) a_failure_gives_the_claim_back...; (g) an_unknown_send_keeps_the_claim...; (h) a_morning_line_after_a_member_spoke...; (i) a_silent_group_takes_no_claim...; (j) TestShowsUpSeenWatch/rituals_off...; (k) TestShowsUpSeenWatch/an_addressed_reply...; (m) TestShutdownEndsChatRitual. Each compiled and failed in at least the subtest the plan names; (c) and (e) also failed in further subtests, which is stricter than the plan.
- Gates: `runShowsUpRitualCycle(ctx, b)` in showsup_worker.go 1; `chatRitualEnsureWorkers()` in chat_run.go 1; `showsUpSeenWatch(ctx, chat.Id)` in chat_watch.go 1; reads of settings inside `showsUpSeenWatch` 0; non-comment `chatRecordFailure` in showsup_ritual.go 0; `go chatRitualWorker()` 1; `TestShowsUpRitual\b` in AGENTS.md 2; `TestShutdownEndsChatRitual` in AGENTS.md 2; main.go, main_test.go, xenobot/db, xenobot/utils, xenobot/i18n, locales, migrations, go.mod, go.sum untouched by the commit; post-commit deletion check printed nothing.

## Commits

- `3ecec92` feat(showsup): a quiet morning and night line in the group's own zone

## Known Stubs

None.

## Threat Flags

None.

## Artifacts produced

Verified by grep in `showsup_ritual.go`: constants `chatRitualQueueCapacity`, `chatRitualWorkerCount`, `chatRitualBudgetFamily`, `chatRitualLane`; vars `showsUpRitualMorningHour`, `showsUpRitualNightHour`, `showsUpRitualWindow`, `showsUpRitualClaimTTL`, `showsUpRitualMaxTries`, `showsUpRitualSeenWithin`, `showsUpRitualSeenTTL`, `showsUpRitualLastTTL`, `showsUpRitualPage`, `chatRitualChatHourlyBudget`, `chatRitualGlobalHourlyBudget`, `showsUpRitualOwner`, `showsUpRitualSwitch`, `chatRitualQueue`, `chatRitualProcess`, `showsUpRitualMu`, `showsUpRitualCursor`, `showsUpRitualQueued`, the four `atomic.Int64` counters (lines 83 to 86); types `chatRitualTask` (with `key`), `showsUpRitualEnd` (`showsUpRitualLost`, `showsUpRitualGiveBack`, `showsUpRitualKeep`); functions `showsUpSeenKey`, `showsUpRitualLastKey`, `showsUpRitualClaimKey`, `showsUpRitualTryKey`, `showsUpRitualOffset`, `showsUpRitualSlot`, `showsUpRitualDue`, `showsUpNoteSeen`, `showsUpSeenWatch`, `showsUpRitualHeard`, `runShowsUpRitualCycle`, `showsUpRitualKinds`, `showsUpRitualNextPage`, `showsUpRitualOffer`, `showsUpRitualClaimed`, `showsUpRitualQueue`, `showsUpRitualUnqueue`, `chatRitualEnsureWorkers`, `chatRitualWorker`, `chatRitualEnqueue`, `chatRitualProcessTask`, `chatRitualRun`, `chatRitualAllowed`, `showsUpRitualCountTry`, `chatRitualRequest`, `chatRitualSend`. `presence.go`: `presenceSettingsPeek`. `chat_run.go`: `chatJobPresence` notes the message, `chatProcessJob` calls it before `chatBuildRequest`. `chat_watch.go`, `showsup_worker.go` edits present. Test file: `TestShowsUpRitual`, `TestShowsUpSeenWatch`, `TestShutdownEndsChatRitual`, `showsUpRitualEnv` (`clock`, `at`, `heard`, `cycle`, `lines`, `claimKey`, `tries`), `newShowsUpRitualEnv`, `showsUpRitualMorningAt`.

## Notes for the next plan

- Plan 39-16 reads `showsUpRitualSentCount`, `showsUpRitualSilentCount`, `showsUpRitualSkippedCount`, `showsUpRitualFailedCount` (package `modules`, `atomic.Int64`).
- `showsUpTickOnce` now runs the ritual cycle after the reminder cycle; the cycle returns at once with no provider configured or no Redis.
- Mutation script and backups live in the scratchpad, never in the repository.

## Self-Check: PASSED
