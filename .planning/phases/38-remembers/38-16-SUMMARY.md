---
phase: 38-remembers
plan: 16
subsystem: testing
tags: [safety, logs, provider-requests, mutation-checks, follow-ups, lore]

requires:
  - phase: 38-remembers
    provides: the lore job, the follow-up writer and worker, chatForgetMember (plans 38-04 to 38-15)
provides:
  - TestRemembersLogsCarryIDsOnly (every Phase 38 failure path, sentinels, chat ID on each failure line)
  - TestRemembersRequestIsMinimal (real Anthropic adapter, lore and follow-up bodies carry no identifier)
  - TestChatFollowupsOn (direct test of the Memories and Follow-ups gate)
  - the six-row mutation-check table below (input to plan 38-19)
affects: [38-19]

actuals:
  tokens: 6000
  tasks: 3
  commits: 1
plan_head_before: 562e2063c1d3e9b3b35a920b0302192c329ba787
plan_head_after: f6e6e4b9d9bc238c0c1081dde004c2ae782e6fdc

key-files:
  created:
    - xenobot/modules/remembers_safety_test.go

key-decisions:
  - "A direct unit test of chatFollowupsOn was added (orchestrator ruling) so mutation (c) is observable."

requirements-completed: []
status: complete
---

# Phase 38 Plan 16: Safety sweeps Summary

**No Phase 38 log line carries member text, a lore item, a note, a follow-up's text, a first name or an error's own words; the lore and follow-up request bodies built by the real Anthropic adapter carry no user ID, username, chat ID or message ID; and each of the six key guards is shown by hand mutation to be caught by a named test.** Requirement ID SAFE-01 is left unmarked by the orchestrator's bookkeeping override.

## What was built

`xenobot/modules/remembers_safety_test.go`:

- `TestRemembersLogsCarryIDsOnly`: a logrus hook at debug level (mutex-guarded, since the pool logs from goroutines) with sentinels (`SENTINEL-NAME`, `-MSG`, `-LORE`, `-WHAT`, `-NOTE`, `-ERR`) in every member message, lore item, note, follow-up text, first name and injected error. It drives: a lore job whose provider errors, answers a non-lore object and whose write fails (a temporary GORM query callback on `chat_group_lore`, since `grouplore.ReplaceIf` has no seam), an unreadable lore; a writer run whose `chatFollowupAdd` errors and returns a non-`Added` result; a worker cycle with provider error, member check 500, send 500, a claim lost during the provider call, `followupComplete` failing after the send and on a drop; and `chatForgetMember` with both deletes failing (GORM delete callback on `chat_member_memories`, `chatFollowupsDeleteMember` swapped). Each failure line is asserted to exist and to name the chat ID; at the end no captured line contains `SENTINEL`.
- `TestRemembersRequestIsMinimal`: an httptest stand-in for the real Anthropic adapter; the lore body and the follow-up body must carry the expected content and none of the user IDs, usernames, chat ID, bot username, first name (follow-up) or message IDs.
- `TestChatFollowupsOn` (added after the mutation-(c) finding, see Deviations): Memories ON + Follow-ups ON true; Memories OFF + Follow-ups ON false; Memories ON + Follow-ups OFF false; an unreadable presence read false.

No production code was changed.

## Mutation checks (by hand, not committed, each reverted)

| # | Mutation | Test | Failed |
|---|----------|------|--------|
| a | remove the `left`/`kicked` drop in `followupProcessRow` (`checkMember`) | `TestFollowupWorkerDrops` (`member_left`) | yes |
| b | `followupWindowEnd = 25` | `TestFollowupWorkerWindow` (`evening_waits_for_tomorrow_morning`) | yes |
| c | remove the `if !chatMemoriesOn(ctx, chatID) { return false }` guard of `chatFollowupsOn` | `TestChatFollowupsOn` (`Memories_OFF_and_Follow-ups_ON`: `chatFollowupsOn = true, want false`) | yes |
| d | remove the `StillHeld` check (`!held` case) in `deliver` | `TestFollowupWorkerForgetDuringCall` | yes |
| e | remove the name filter (`chatLoreNamesMember`) | `TestChatLoreAcceptItems` ("Bob always loses the quiz" and "анна likes tea" kept) | yes |
| f | remove the instruction pattern | `TestChatLoreAcceptItems` (instruction phrases kept) | yes |

After the last revert `git status --short` showed only the untracked test file and `git diff HEAD` hashed to the empty digest, as before the checks. The plan's literal test for (c), `TestChatMemoryFollowupExtraction`, stayed green under the mutation (`ok`, exit 0); the direct test is the one that catches it.

## Verification

- `go test -tags testtools -race -count=1 -run '^(TestRemembersLogsCarryIDsOnly|TestRemembersRequestIsMinimal)$' -v ./xenobot/modules`: PASS (first run, before any commit).
- `go test -tags testtools -race -count=1 -run '^TestChatFollowupsOn$' ./xenobot/modules`: PASS; FAIL under mutation (c); PASS after `git checkout -- xenobot/modules/chat_memory.go`.
- The five plan-named tests plus the three new ones together: `ok`.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- `go test -tags testtools -race -count=1 .`: `ok`. No other package was modified.

## Commits

- `f6e6e4b` test(remembers): logs carry IDs only and requests carry no IDs (Tasks 1 and 2 made no commit, per the plan's commit protocol)

## Deviations from Plan

**1. [Rule 2 - Missing coverage] Added `TestChatFollowupsOn` and kept mutation (c) as the plan names it.**
- **Found during:** Task 2, mutation (c).
- **Issue:** the plan's named test `TestChatMemoryFollowupExtraction` cannot see the Memories check inside `chatFollowupsOn`: its only caller, `chatMemoryProcessTask`, already gates on Memories (`chatMemoriesOn`) before the provider call and re-checks `MemoriesEnabled` through `chatMemorySettingsFresh` after it (defence in depth), so removing the inner check changes nothing observable through `deliver`.
- **Fix:** orchestrator ruling: a direct unit test of `chatFollowupsOn`. Mutation (c) now turns it red.
- **Files modified:** xenobot/modules/remembers_safety_test.go
- **Commit:** f6e6e4b

**2. [Rule 3 - No seam] The lore write failure and the notes delete failure use temporary GORM callbacks** instead of a seam, because `grouplore.ReplaceIf` and `membermem.Delete` have none. They are registered per test and removed in cleanup.

**3. Test data names no real model:** the stand-in and the config swap use `test-model` (accepted by `claude.ValidModel`).

## Open questions for the reviewer

- Not covered by the sweep: `applyChatEnabled` (`chat_settings.go`) logs `deleting the ... of chat %d failed: %v` with the raw repository error for the notes, follow-up and lore deletes. It follows the file's existing convention (chat ID plus the repository error, no member text); the orchestrator accepted it and it was not changed.

## Known Stubs

None.

## Threat Flags

None. T-38-51, T-38-52 and T-38-53 are mitigated and tested.

## Artifacts produced

Tests `TestRemembersLogsCarryIDsOnly`, `TestRemembersRequestIsMinimal` (and `TestChatFollowupsOn`) in `xenobot/modules/remembers_safety_test.go`; the six-row mutation table above.

## Self-Check: PASSED

`xenobot/modules/remembers_safety_test.go` exists, commit f6e6e4b is an ancestor of HEAD, subject and both trailers verified, tree clean apart from this summary.
