---
phase: 38-remembers
plan: 09
subsystem: chat
tags: [lore, lane, job, filter, stopchat]

requires:
  - phase: 38-remembers
    provides: chatLoreTask and the chatLoreOffer seam (38-08), grouplore repository (38-03), chatprompt lore text and parser (38-04/38-06)
provides:
  - the lore lane (queue 4, one worker) and job inside chatEnsureWorkers, counted in chatJobs
  - chatLoreAcceptItems with chatLoreInstructionPattern, chatLoreClear, chatLogNewestID
  - chatLoreStatsSection appended to the developer /stats
affects: [38-10 and later lore settings and clear callers (chatLoreClear)]

actuals:
  tokens: 9000
  tasks: 2
  commits: 1
plan_head_before: 7d026f8
plan_head_after: 27f66bf

key-files:
  created:
    - xenobot/modules/chat_lore_test.go
  modified:
    - xenobot/modules/chat_lore.go
    - xenobot/modules/chat_run.go
    - xenobot/modules/chat_log.go

key-decisions:
  - "The run's request prepare step (reads and request build) is its own function chatLorePrepare, to keep chatLoreProcessTask under the gocyclo limit of 20."
  - "A run whose accepted list equals the stored one still writes through ReplaceIf, so last_log_id advances and the next run does not reread the same messages; it counts as unchanged."

requirements-completed: []
status: complete
---

# Phase 38 Plan 09: The lore lane and job Summary

**The gate's runs now reach a lane of their own that sends only first names and text of the newest log entries, keeps only nameless, group-level, instruction-free items, and writes by compare-and-swap so an admin's Clear or Off during the call is never undone (one commit).** Requirement IDs LORE-01, LORE-02, LORE-04 and SAFE-01 are left unmarked by the orchestrator's bookkeeping override.

## What was built

- `chat_lore.go`: `chatLoreEnqueue` (now the default of `chatLoreOffer`), `chatLoreEnsureWorkers`/`chatLoreWorker` copied from the memory lane (queue 4, one worker, `chatJobs` taken before `chatDraining` is read, `chatContext()`-derived), `chatLoreProcess` (= `chatLoreProcessTask`), the limits (`chatLoreChatHourlyBudget` 2, `chatLoreGlobalHourlyBudget` 40, `chatLoreMaxEntries` 200, `chatLoreMaxInputRunes` 12000, `chatLoreMinEntries` 20, `chatLoreJobTimeout` 60 s, `chatLoreBudgetFamily` "lore:b"), five atomic counters, `chatLoreStatsSection`, the seams `chatLoreConvFresh` and `chatLorePresenceFresh`. The job order: Redis, provider configured, the two switches and the Staff Group check, breaker (read only), budget, lore read (an error sheds, never overwrites), log above `last_log_id`, newest-backwards input budget, minimum of entries, first names of the whole ring, one `chatConverse` call (lane `lore`), `ParseLoreJSON`, `chatLoreAcceptItems`, fresh re-check, `grouplore.ReplaceIf`. Nothing calls `chatRecordFailure`.
- `chatLoreAcceptItems`: sanitize (links), `@<>`, 7+ digits, whole-word first names of at least 2 runes through `matchStaticReactionKeyword`, `chatLoreInstructionPattern` (verbatim from the Opus task), then `grouplore.Normalize`.
- `chatLoreClear`: `grouplore.Clear` with the ring's newest ID (0 without Redis or on a read error).
- `chat_log.go`: `chatLogNewestID` (`ZRevRangeWithScores` top score, 0 for an empty ring).
- `chat_run.go`: `chatEnsureWorkers` calls `chatLoreEnsureWorkers()`; `chatStatsSection` appends `chatLoreStatsSection()`.

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^(TestChatLoreJob|TestChatLoreAcceptItems|TestChatLoreGuards|TestShutdownEndsChatLore)$' ./xenobot/modules` failed to build (`undefined: chatLoreMinEntries`, `chatLoreProcess`, `chatLoreWrittenCount`, ...).
- Green with `-v`: `--- PASS` for `TestChatLoreJob` (writes, newest only, fits the input budget, too few, only entries above last_log_id with Carol filtered from the whole ring, clear during the call, lore switch off during the call, owner Message log off during the call, seven failure cases each leaving lore unchanged with 0 breaker failures, lore off asks nothing), `TestChatLoreAcceptItems`, `TestChatLoreGuards`, `TestShutdownEndsChatLore`, and `TestChatLoreGate` unchanged.
- Regression, all PASS: `TestChatMemoryGuards`, `TestCommandRepliesStayInsideTheHandler`, `TestShutdownEndsChatMemory`, `TestChimeGuards`, `TestChatLogWatcher`, `TestChatLogWatcherNeverEndsUpdate`, `TestChatLogWatcherGroupReached`.
- Mutation check (reverted): removing the fresh re-check and the whole-ring names made "switch off", "owner switch off" and "only entries above last_log_id" fail.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.` (first run flagged gocyclo 24 on `chatLoreProcessTask`; fixed by extracting `chatLorePrepare`.)
- Acceptance greps: `grep -c "chatRecordFailure(" chat_lore.go` is 0; `grep -c "chatLoreEnsureWorkers()" chat_run.go` is 1; `main.go`, `go.mod`, `go.sum` untouched.

## Commits

- `27f66bf` feat(remembers): the lore lane writes group lore from the message log

## Deviations from Plan

- Language handling: after the merge of v3.4.3 the conversation and chime requests use `chatprompt.StaticFor(code)` and a reply-language reminder. The lore request follows the plan as written (`Static: chatprompt.LoreStatic()`, `Dynamic` with the group language's own name from `chatLanguageName`), because lore is not a reply and needs neither; no blocker.
- Added a one-rune-name case to `TestChatLoreAcceptItems` and the owner Message log switch-off case to `TestChatLoreJob`, both beyond the plan's list; the plan's cases are all present.

## Known Stubs

None. `chatLoreOffer` now defaults to the real lane.

## Threat Flags

None beyond the plan's register. T-38-24 to T-38-27 are mitigated as planned (filter table, request-content assertions, Clear/Off compare-and-swap tests, lane on StopChat with a shutdown test); go.mod and go.sum untouched.

## Self-Check: PASSED

- chat_lore.go symbols exist: chatLoreEnqueue, chatLoreEnsureWorkers, chatLoreProcess, chatLoreAcceptItems, chatLoreInstructionPattern, chatLoreClear, chatLoreStatsSection, the five limit vars, chatLoreBudgetFamily, chatLoreJobTimeout, the five counters, chatLoreConvFresh, chatLorePresenceFresh.
- chat_log.go has chatLogNewestID; the four tests and `newChatLoreEnv` exist; commit 27f66bf is an ancestor of HEAD.
