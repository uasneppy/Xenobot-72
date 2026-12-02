---
phase: 38-remembers
plan: 10
subsystem: chat
tags: [memories, followups, writer, touch]

requires:
  - phase: 38-remembers
    provides: followup repository (38-04), chatprompt follow-up text and extended parser (38-05/38-06), presence.FollowupsEnabled (38-07)
provides:
  - follow-up extraction in the notes writer behind the owner's Memories and the admins' Follow-ups switches
  - chatFollowupsOn, chatFollowupDue, followupDueHour, chatFollowupHorizonDays, the chatFollowupAdd and chatMemoryNow seams, two counters
  - membermem.Touch on the unchanged path
affects: [38-11 and later follow-up worker, settings and forgetme callers]

actuals:
  tokens: 9000
  tasks: 2
  commits: 1
plan_head_before: 0b324b5
plan_head_after: 5c6caad

key-files:
  created:
    - xenobot/modules/chat_memory_followup_test.go
  modified:
    - xenobot/modules/chat_memory.go

key-decisions:
  - "A follow-up is validated against the day strings in the group's zone (YYYY-MM-DD compares lexicographically), today through today plus chatFollowupHorizonDays."
  - "An unchanged notes answer that carries follow-ups still reads the fresh switches and stores them; an unchanged answer with none returns after Touch exactly as before."

requirements-completed: []
status: complete
---

# Phase 38 Plan 10: Follow-up extraction in the notes writer Summary

**With the owner's Memories and the admins' Follow-ups on, the notes writer now also stores a member's own dated plan, bounded by Go (a real day within 60 days in the group's zone, a phrase the notes filter keeps whole, caps counted never an error), and with follow-ups off its request is byte-identical to before (one commit).** Requirement IDs FUP-01 and RET-01 are left unmarked by the orchestrator's bookkeeping override.

## What was built

- `chatMemoryTask` gains `messageID`, `threadID`, filled by `chatMemoryOffer` from the job.
- `chatFollowupsOn` (Memories on per `chatMemoriesOn` and `presenceSettingsGet(...).FollowupsEnabled`), `chatFollowupDue` (day after at `followupDueHour` 10 in the group's zone), `chatFollowupHorizonDays` 60, seams `chatFollowupAdd` (= `followup.Add`) and `chatMemoryNow` (= `time.Now`), counters `chatFollowupStoredCount` and `chatFollowupRefusedCount`.
- `chatMemoryProcessTask`: with follow-ups on, the request carries `MemoryStaticWithFollowups`, `Today's date: YYYY-MM-DD (Weekday).` and `MemoryFollowupMaxTokens`, and the answer is parsed with `ParseMemoryJSONWithFollowups` (a malformed one stores nothing). Notes are written first as before; follow-ups are added after the same fresh switch read plus a fresh `presence.GetFresh`. `chatFollowupStore` parses each date in the group's zone, accepts today..today+60, requires `chatMemoryAcceptNotes` to keep the phrase whole, then adds `followup.Entry` with Go-computed `DueAt`. Anything but `Added` (a cap, a duplicate, an error) is counted and logged by IDs only.
- Unchanged path: `membermem.Touch` (error: one Debug line by IDs) so active notes never age out.
- No Telegram identifier entered `chat_memory.go`.

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^TestChatMemoryFollowupExtraction$' ./xenobot/modules` failed to build (`undefined: chatMemoryNow`, `chatFollowupAdd`, `chatFollowupStoredCount`, `chatFollowupRefusedCount`).
- Green: `-run '^(TestChatMemoryFollowupExtraction|TestChatMemoryWriterAndPrompt|TestChatMemoryGuards)$' -v` all PASS, every subtest (request, off is byte-identical, stored, refused by Go x3, last day of the horizon, memories off, caps, malformed extended answer, unchanged touches).
- `-run '^TestChatMemory' -v ./xenobot/modules`: PASS for all 8 functions (`TestChatMemoryFollowupExtraction`, `WriterAndPrompt`, `ForgetDuringWriter`, `NotOffered`, `FailuresChangeNothing`, `AcceptNotes`, `LogsCarryIDsOnly`, `Guards`).
- Mutation check (reverted): replacing the `membermem.Touch` call with a no-op made `unchanged touches` fail.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- `grep -c "\*gotgbot.Bot\|chatSendReply\|chatPaced\|ReplyParameters" xenobot/modules/chat_memory.go` prints 0.

## Commits

- `5c6caad` feat(remembers): the notes writer extracts dated follow-ups

## Deviations from Plan

- Added two small subtests beyond the plan's list: the last day of the horizon (2027-01-30) is accepted, and each refusal increments the refused counter. Added `chatFollowupStoreFresh` (a re-read of the admins' switch right before the add) as a helper, per the plan's "fresh `presence.GetFresh`". Otherwise as written.

## Known Stubs

None.

## Threat Flags

None: no new endpoint, auth path or schema; the follow-up path is the plan's T-38-28 to T-38-30 mitigations.

## Artifacts produced

All present in `xenobot/modules/chat_memory.go`: `chatMemoryTask.messageID`, `chatMemoryTask.threadID`, `chatFollowupsOn`, `chatFollowupDue`, `followupDueHour`, `chatFollowupHorizonDays`, `chatFollowupAdd`, `chatMemoryNow`, `chatFollowupStoredCount`, `chatFollowupRefusedCount`, and the `membermem.Touch` call. Test `TestChatMemoryFollowupExtraction` in `xenobot/modules/chat_memory_followup_test.go`.

## Self-Check: PASSED
