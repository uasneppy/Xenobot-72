---
phase: 44-continuity-and-persona-polish
plan: 01
subsystem: chat
tags: [redis, chat-continuity, forum-topics, lexguard, companion]

requires: []
provides:
  - "Topic-isolated rolling Redis conversation history (:h / :h:<threadID> + :ht) and atomic single-slot chatWipeMemory"
  - "Atomic standalone companion bot turn recording (chatRecordBotTurn) and :mine tracking across /inspect, /referendum, tie-breakers, group briefs, follow-ups, rituals, and banter"
  - "Deterministic reply-to-bot quoted Turn{Bot: true} extraction, poll/media fallback, lexguard filtering, and historyIDs[job.quotedMessageID] deduplication"
affects: [44-02, 45-ritual-thread]

actuals:
  tokens: 16199
  tasks: 3
  commits: 3

commits: 3
plan_head_before: 9448a2ae49d58f034793bad7a56803fbfc71af38
plan_head_after: c9f9481041b0064f82589f7f5281c2c3b8ac4353

tech-stack:
  added: []
  patterns:
    - "Topic-isolated rolling Redis history keyed under xenobot:chat:{<chatID>}:h[:<threadID>] with 3h :ht tracking set in the same slot"
    - "Atomic standalone companion turn recording via chatRecordBotTurn (:mine ZSET + lexguard-cleaned :h[:<threadID>] LPUSH/LTRIM)"
    - "Purely deterministic chatJobOf bot-quote extraction paired with worker-side historyIDs[job.quotedMessageID] deduplication"

key-files:
  created: []
  modified:
    - xenobot/modules/chat_settings.go
    - xenobot/modules/chat_history.go
    - xenobot/modules/chat_run.go
    - xenobot/modules/chat_watch.go
    - xenobot/modules/chat_chime.go
    - xenobot/modules/chat_inspect.go
    - xenobot/modules/chat_polls.go
    - xenobot/modules/chat_brief.go
    - xenobot/modules/chat_followup_worker.go
    - xenobot/modules/showsup_ritual.go
    - xenobot/modules/showsup_banter.go
    - xenobot/utils/chatprompt/ambient_test.go
    - xenobot/modules/chat_settings_test.go
    - xenobot/modules/chat_watch_test.go
    - xenobot/modules/chat_chime_test.go
    - xenobot/modules/chat_followup_worker_test.go
    - xenobot/modules/chat_inspect_test.go
    - xenobot/modules/chat_polls_test.go
    - xenobot/modules/chat_brief_test.go
    - xenobot/modules/chat_brief_judge_test.go
    - xenobot/modules/showsup_ritual_test.go
    - xenobot/modules/showsup_banter_test.go

key-decisions:
  - "Kept chatJobOf purely deterministic (zero Redis reads) and placed historyIDs[job.quotedMessageID] deduplication in chatProcessJob so showsup_banter_test.go request equality and watcher latency remain intact"
  - "Guarded chatRememberOwn against nil client or non-positive messageID so group brief recording stays safe when Redis is unavailable"
  - "Passed unescaped plain text (verdict, tie-breaker guarded/fallback text) into chatRecordBotTurn while keeping HTML escaping strictly for Telegram sendMessage payloads"

patterns-established:
  - "Topic-scoped history wrappers: *Thread functions accept threadID while 0-thread legacy wrappers delegate with threadID = 0"
  - "Group-only :mine isolation: chatBriefDeliver calls chatRememberOwn while chatDeliverPrivate and chatJudgeDeliverStaff never touch source group :mine or :h"

requirements-completed:
  - CONT-01
  - CONT-02

coverage:
  - id: D1
    description: "Topic-isolated rolling Redis history (:h / :h:<threadID>, :ht with 3h TTL) and atomic single-slot chatWipeMemory across chat_run.go and chat_chime.go"
    requirement: "CONT-02"
    verification:
      - kind: unit
        ref: "xenobot/modules/chat_settings_test.go#TestChatWipeMemoryTopics"
        status: pass
      - kind: integration
        ref: "xenobot/modules/chat_watch_test.go#TestChatTopicHistoryIsolation"
        status: pass
      - kind: integration
        ref: "xenobot/modules/chat_chime_test.go#TestChimeTopicHistoryIsolation"
        status: pass
    human_judgment: false
  - id: D2
    description: "Companion producers record :mine and topic-scoped :h via chatRecordBotTurn (/inspect, tie-breakers, follow-ups, rituals, banter) or chatRememberOwn (/referendum, group briefs/judges), excluding PM and Staff deliveries"
    requirement: "CONT-01"
    verification:
      - kind: integration
        ref: "xenobot/modules/chat_inspect_test.go#TestInspectVisionAndRetraction"
        status: pass
      - kind: integration
        ref: "xenobot/modules/chat_polls_test.go#TestReferendumPollFlowAndTopicIsolation"
        status: pass
      - kind: integration
        ref: "xenobot/modules/chat_polls_test.go#TestPollTieBreaker"
        status: pass
      - kind: integration
        ref: "xenobot/modules/chat_brief_test.go#TestChatBriefShort"
        status: pass
      - kind: integration
        ref: "xenobot/modules/chat_brief_test.go#TestChatBriefReplyFree"
        status: pass
      - kind: integration
        ref: "xenobot/modules/chat_brief_judge_test.go#TestChatJudge"
        status: pass
      - kind: integration
        ref: "xenobot/modules/chat_brief_judge_test.go#TestChatJudgeStaff"
        status: pass
      - kind: integration
        ref: "xenobot/modules/chat_followup_worker_test.go#TestFollowupWorkerDeliver"
        status: pass
      - kind: integration
        ref: "xenobot/modules/showsup_ritual_test.go#TestShowsUpRitual"
        status: pass
      - kind: integration
        ref: "xenobot/modules/showsup_banter_test.go#TestShowsUpBanter"
        status: pass
    human_judgment: false
  - id: D3
    description: "Reply-to-bot continuity in chatJobOf + chatProcessJob: Turn{Bot: true} formatting, [Poll] and media fallback, lexguard quote gate, in-window historyIDs deduplication, and moderation notice safety"
    requirement: "CONT-01"
    verification:
      - kind: unit
        ref: "xenobot/utils/chatprompt/ambient_test.go#TestUserWithAmbient"
        status: pass
      - kind: integration
        ref: "xenobot/modules/chat_watch_test.go#TestChatReplyToBotContinuity"
        status: pass
      - kind: integration
        ref: "xenobot/modules/chat_authority_test.go#TestChatAuthorityDirectiveTrust"
        status: pass
    human_judgment: false

duration: 28min
completed: 2026-12-07
status: complete
---

# Phase 44 Plan 01: Topic-Isolated History & Reply-to-Bot Continuity Summary

**Topic-isolated rolling Redis history (`:h:<threadID>` + `:ht`), atomic companion turn recording across all 6 producers, and `lexguard`-gated reply-to-bot continuity with in-window deduplication**

## Performance

- **Duration:** 28 min
- **Started:** 2026-12-07T19:16:01Z
- **Completed:** 2026-12-07T19:44:00Z
- **Tasks:** 3
- **Files modified:** 22

## Accomplishments
- Partitioned rolling conversation transcripts by `(chatID, threadID)` under `xenobot:chat:{<chatID>}:h[:<threadID>]` with a 3-hour `:ht` topic index and single-slot atomic `chatWipeMemory`, wired into both `chat_run.go` and `chat_chime.go`.
- Wired `chatRecordBotTurn` into `/inspect` verdicts, poll tie-breakers, dated follow-ups, rituals, and banter stickers/GIFs, and wired `chatRememberOwn` into `/referendum` polls and group `/unrollshort` / `/unrolllong` / `/judge` deliveries while keeping PM and Staff deliveries isolated.
- Added `Turn{Bot: true}` quoted context, `[Poll]` question extraction, fallback quoted media attachment, and `lexguard` filtering in `chatJobOf`, paired with `historyIDs[job.quotedMessageID]` deduplication in `chatProcessJob`.

## Task Commits

Each task was committed atomically:

1. **Task 1: Add topic-isolated history keys, chatRecordBotTurn, atomic chatWipeMemory, and thread-scoped run/chime wiring (CONT-02)** - `46e4043` (feat)
2. **Task 2: Wire chatRecordBotTurn and chatRememberOwn across all companion producers (CONT-01)** - `b862f6a` (feat)
3. **Task 3: Wire reply-to-bot quoted and media extraction in chatJobOf + historyIDs dedup in chatProcessJob + full Wave 1 regression check (CONT-01)** - `c9f9481` (feat)

## Files Created/Modified
- `xenobot/modules/chat_settings.go` - Added `chatHistoryThreadKey`, `chatHistoryThreadsKey`, and atomic single-slot `chatWipeMemory` across `:h`, `:mine`, `:ht`, and all tracked `:h:<tid>`.
- `xenobot/modules/chat_history.go` - Added `*Thread` transcript readers/writers, `chatRecordBotTurn`, `chatHistoryThreadsTTL`, nil-client guard on `chatRememberOwn`, and 0-thread legacy wrappers.
- `xenobot/modules/chat_run.go` - Added `chatJob.quotedFromBot`, thread-scoped history reads/writes, and `historyIDs[job.quotedMessageID]` quote deduplication.
- `xenobot/modules/chat_chime.go` - Switched `chatChimeDecide` and `chatChimeProcessJob` to thread-scoped history reads/writes.
- `xenobot/modules/chat_watch.go` - Added reply-to-bot `Turn{Bot: true}` extraction, `[Poll]` fallback, `lexguard` gate, and fallback media extraction in `chatJobOf`.
- `xenobot/modules/chat_inspect.go` - Captured sent verdict message and recorded unescaped verdict via `chatRecordBotTurn`.
- `xenobot/modules/chat_polls.go` - Recorded sent `/referendum` polls via `chatRememberOwn` and tie-breaker plain verdicts via `chatRecordBotTurn`.
- `xenobot/modules/chat_brief.go` - Returned sent messages from `chatBriefSend`/`chatBriefSendAll` and recorded `:mine` strictly inside `chatBriefDeliver`.
- `xenobot/modules/chat_followup_worker.go` - Updated `afterSend` to pass delivered text to `chatRecordBotTurn` under `r.row.ThreadID`.
- `xenobot/modules/showsup_ritual.go` - Replaced `chatRememberOwn` with `chatRecordBotTurn` (`threadID = 0`) in `chatRitualSend`.
- `xenobot/modules/showsup_banter.go` - Added `showsUpBanterHistoryLabel` and recorded banter sends via `chatRecordBotTurn` under `job.threadID`.
- `xenobot/utils/chatprompt/ambient_test.go` - Added `Turn{Bot: true}` quoted context test in `TestUserWithAmbient`.
- `xenobot/modules/chat_settings_test.go`, `chat_watch_test.go`, `chat_chime_test.go`, `chat_followup_worker_test.go`, `chat_inspect_test.go`, `chat_polls_test.go`, `chat_brief_test.go`, `chat_brief_judge_test.go`, `showsup_ritual_test.go`, `showsup_banter_test.go` - Added and updated `-race` unit/integration tests covering topic isolation, wipe atomicity, producer tracking, PM/Staff exclusion, and reply-to-bot continuity.

## Decisions Made
- Kept `chatJobOf` purely deterministic without Redis calls so existing request-equality invariants (`showsup_banter_test.go`) remain untouched, performing `historyIDs` deduplication inside `chatProcessJob`.
- Added a nil-client and non-positive `messageID` guard to `chatRememberOwn` alongside the `chatRedisClient() != nil` check in `chatBriefDeliver`.
- Preserved unescaped plain text for `chatRecordBotTurn` in `/inspect` and poll tie-breakers while keeping HTML-escaped payloads for Telegram delivery.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Bug] Added nil-client guard to `chatRememberOwn`**
- **Found during:** Task 2
- **Issue:** `chatRememberOwn` previously dereferenced `client.TxPipelined` directly without checking `client == nil || messageID <= 0`, unlike `chatRecordBotTurn`.
- **Fix:** Added `if client == nil || messageID <= 0 { return nil }` in `chatRememberOwn`.
- **Files modified:** `xenobot/modules/chat_history.go`
- **Verification:** `CGO_ENABLED=0 go build ./...` and Task 2 `-race` suite passed.
- **Committed in:** `b862f6a`

**2. [Rule 2 - Missing Critical] Added PM/Staff `:mine` isolation assertion in `chat_brief_judge_test.go`**
- **Found during:** Task 2
- **Issue:** Plan specified verifying PM briefs and Staff verdicts do not record into source group `:mine`; `/judge` Staff Group tests reside in `chat_brief_judge_test.go` alongside `chat_brief_test.go`.
- **Fix:** Added `:mine` assertions for group, PM, and Staff `/judge` deliveries in `chat_brief_judge_test.go` in addition to `chat_brief_test.go`.
- **Files modified:** `xenobot/modules/chat_brief_judge_test.go`
- **Verification:** `go test -tags testtools -race -count=1 -run '^(...|TestChatJudge|...)' ./xenobot/modules` passed.
- **Committed in:** `b862f6a`

---

**Total deviations:** 2 auto-fixed (1 bug guard, 1 test-coverage addition)
**Impact on plan:** Minor defensive guard and extended test coverage in the sibling `/judge` test file; zero scope creep.

## Issues Encountered
- Initial Task 1 run of `TestChimeTopicHistoryIsolation` called `chatChimeProcessJob` directly without logging the triggering message in `chatLogRecord`, causing `chimeThreadNewestIs` to shed the job as stale; fixed the test setup to log the trigger message first and verified pass under `-race`.

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness
- Wave 1 continuity (`CONT-01` and `CONT-02`) is complete and verified with `CGO_ENABLED=0 go build ./...`, `go vet -tags testtools ./...`, `-race` tests on `./xenobot/utils/chatprompt` and `./xenobot/modules`, and `make test-shard-check`.
- Ready for Plan 44-02 (`PERS-01`, `PERS-02`, `CONT-03`) or subsequent Phase 44 work.

## Self-Check: PASSED

- All 22 modified source/test files and `44-01-SUMMARY.md` present on disk.
- Task commits `46e4043`, `b862f6a`, and `c9f9481` verified in `HEAD` history.
- Verification commands passed: `CGO_ENABLED=0 go build ./...`, `go vet -tags testtools ./...`, `go test -tags testtools -race -count=1 ./xenobot/utils/chatprompt`, targeted `-race` `xenobot/modules` suite (`24.907s`), and `make test-shard-check`.

---
*Phase: 44-continuity-and-persona-polish*
*Completed: 2026-12-07*
