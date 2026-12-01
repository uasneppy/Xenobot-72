---
phase: 38-remembers
plan: 20
subsystem: chat-memory
tags: [forget-race, redis-marker, notes-writer, followup-worker, gap-closure]

requires:
  - phase: 38-remembers
    provides: notes writer lane, follow-up worker, /forgetme and leave retention (plans 38-04 to 38-13)
provides:
  - Per-member forget marker xenobot:chat:{<chat>}:forgot:<user> written by /forgetme and by a seen leave before their deletes
  - Notes writer checks at start, before the write and after the write (undo)
  - Follow-up worker drops rows created at or before the marker, before the provider call and before the send
affects: [38-21, 38-REVIEW CR-01]

actuals:
  tokens: 20000
  tasks: 2
  commits: 2
plan_head_before: 5f4ad234a278e6b8f583676d51d0b81f00d823a4
plan_head_after: 12e459e1b92ffa1353f24322b60f2517b576cc8e

key-files:
  created: [xenobot/modules/chat_forget_race_test.go]
  modified: [xenobot/modules/chat_memory.go, xenobot/modules/chat_run.go, xenobot/modules/chat_watch.go, xenobot/modules/chat.go, xenobot/modules/greetings.go, xenobot/modules/chat_followup_worker.go, AGENTS.md]

key-decisions:
  - "Marker TTL is chatFollowupHorizonDays + followupOverdueDays + 2 days (65 today), written before the deletes, compared with the source message's Telegram date; a leave writes it only while memories are on (as the plan states)."

requirements-completed: []
status: complete
---

# Phase 38 Plan 20: forget race (review CR-01) Summary

A notes or follow-up writer queued or running across `/forgetme` or a seen leave no longer writes the member's data back, and the follow-up worker no longer asks about a forgotten member's plan, even when the forget's database delete failed.

## What was built

- Task 1 (`cdfa9ae`): helpers `chatForgetMemberAt`, `chatForgetKey`, `chatForgetMarkerTTL`, `chatMarkForgotten`, `chatForgottenAt`, `chatMemoryForgotten`, `chatMemoryUndoIfForgotten` and field `chatMemoryTask.sentAt` (filled from `chatJob.sentAt`, which `chatJobOf` takes from `msg.Date`) in `chat_memory.go`. `chatMemoryProcessTask` got two short `if chatMemoryForgotten` blocks (at start and right before the fresh-switch read) and a `chatMemoryUndoIfForgotten` call on the unchanged-notes path and at the end; its declaration line is untouched. `forgetMe` writes the marker before its two deletes; `leftMember` and `cleanService` call `chatForgetMemberAt` with the leave's date. AGENTS.md: four edits in the same commit.
- Task 2 (`12e459e`): `followupRun.checkForgotten` in `chat_followup_worker.go`, added to `decide`'s step list after `checkSwitches` and at the top of `deliver`. AGENTS.md: two edits.

## Red/green evidence

- Red 1: `TestChatMemoryForgetRace` first four subtests FAIL ("notes written across the forget", "follow-ups written across the forget"), the fifth passed. Green: all five PASS.
- Red 2: `TestFollowupWorkerForgottenMember` subtests 1 and 2 FAIL ("the provider was asked about a forgotten member's plan (1 calls)", "sends = [How did the exam go?]"), subtest 3 passed. Green: all three PASS.
- Mutation check (restored afterwards): removing `r.checkForgotten` from the step list fails subtest 1 ("the provider was asked ... (1 calls)") and leaves 2 and 3 green; removing the check at the top of `deliver` fails subtest 2 ("forgotten during the call: sends = [...]") and leaves 1 and 3 green.

## Verification

- `go test -tags testtools -race -count=1 -run '^TestChatMemoryForgetRace$' -v ./xenobot/modules`: PASS (5 subtests).
- Guard list of Task 1 (TestChatMemoryGuards, TestChatMemoryWriterAndPrompt, ... TestCommandRepliesStayInsideTheHandler): PASS.
- `go test -tags testtools -race -count=1 -run '^(TestFollowupWorkerForgottenMember|TestChatMemoryForgetRace)$' -v ./xenobot/modules`: PASS.
- Wide run `-run 'Presence|Lore|Followup|ChatMemory|Chat|Greet|CleanService|Deletion|MemberReqJoin|Settings(Chat|Presence)|Remembers|ForgetMe|CommandRepliesStayInsideTheHandler' ./xenobot/modules`: PASS (46.7 s).
- `go test -tags testtools -race -count=1 .` PASS; `go test -tags testtools -race -count=1 ./xenobot/db/membermem ./xenobot/db/followup` PASS.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.` (before each commit).
- `gofmt -l` over the touched files: empty. grep checks: `chatMarkForgotten(ctx, chat.Id, userID, c.Msg.Date)` in chat.go = 1; `chatForgetMemberAt(forgetCtx` in greetings.go = 2.

## Deviations from Plan

1. **Minor, no impact.** The plan's acceptance criterion says `grep -c "leaving member" chat_memory.go` is 2 at HEAD; it is 3 at HEAD and after (the third is the `chatForgetTimeout` comment). The two marker lines I added contain no such words, so the count is unchanged (3 before, 3 after) and `TestChatForgetMember` passes.
2. `gofmt -w chat_run.go` realigned the `chatJob` field block (the new commented field splits the alignment group); the diff is whitespace-only around the new field.

No other deviation; code, tests and AGENTS.md edits are the plan's verbatim blocks.

## Known Stubs

None.

## Threat Flags

None beyond the plan's register (T-38-60, T-38-61 mitigated; T-38-62 mitigated by the leave-only-while-memories-on rule and a fixed TTL; T-38-63 accepted: marker SET failing while Redis is unreachable, writer crash between insert and post-check, unmarked reply-time notes read, unseen leaves).

## Artifacts produced

All present: `chatForgetMemberAt`, `chatForgetKey`, `chatForgetMarkerTTL`, `chatMarkForgotten`, `chatForgottenAt`, `chatMemoryForgotten`, `chatMemoryUndoIfForgotten`, `chatMemoryTask.sentAt` (chat_memory.go); `chatJob.sentAt` (chat_run.go); `followupRun.checkForgotten` (chat_followup_worker.go); tests `TestChatMemoryForgetRace`, `TestFollowupWorkerForgottenMember` and helpers `forgetRaceCommand`, `forgetRaceLeave`, `forgetRaceStep`; Redis key `xenobot:chat:{<chat>}:forgot:<user>`.

## Self-Check: PASSED
