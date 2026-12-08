---
phase: 47-feature-discoverability-birthdays-milestones-and-full-parity
plan: 06
subsystem: presence-community
tags: [milestones, welcome-backs, ritual-lane, redis-throttle, postgres-claim, stopchat, locales]

requires:
  - phase: 47-01
    provides: "milestones.For, Observe and Release; memberactivity.Observe and WelcomeRule; presence MilestonesEnabled, WelcomeBackEnabled and RitualThreadID"
  - phase: 47-02
    provides: "chatActivityDeleteMember, so a leave or /forgetme deletes a member's activity row"
  - phase: 47-05
    provides: "communityPost, chatCommunityEnqueue, chatCommunityKind, chatCommunityRun and communityMemberState on the ritual lane, and the community locale limits table"
provides:
  - "communityJoinOffer: the join hook on the welcome path of memberReqJoinThenWelcome, behind a 60 s per-group SET NX throttle, queuing one milestone job on the ritual lane"
  - "chatCommunityMilestoneRun: paced getChatMemberCount, a silent baseline on the first observation and one quiet milestone_line only when the monotonic high-water claim is won, the mark given back when nothing was sent"
  - "communityActivityWatch: the group 13 hook that notes an unaddressed message's activity at most once per member per 6 h and decides a welcome-back in the same conditional write"
  - "chatCommunityWelcomeBackRun: one quiet reply to the returning regular's message behind a 60 day member claim, a 3 h group claim, forget checks before and after the write"
  - "milestone_line and welcomeback_line in 8 languages with limits rows; TestCommunityMilestone, TestCommunityWelcomeBack, TestShutdownEndsCommunityPosts, TestCommunityLogsCarryIDsOnly, TestCommunityPostsFitEveryLocale"
affects: [47-07 cb page, 47-08 closing plan and AGENTS.md]

actuals:
  tokens: 12500
  tasks: 3
  commits: 4

plan_head_before: 94cc861720438e2177bb967195cfb9a7ba8d66f9
plan_head_after: d71e75e2352b29cffd9ccec6196adaf84f57b83c
commits: 4

tech-stack:
  added: []
  patterns:
    - "A hot-path hook gates on the update's memos first, then a Redis SET NX throttle, and only then touches the database, so an off switch or a recent sighting costs no write"
    - "A job that owns its claim returns only Keep or Lost to the ritual lane and gives its own claim back, so the lane's day-claim give-back never applies to it"
    - "A returning member's claim is never given back after a failed post: a welcome-back can be lost but is never sent twice"

key-files:
  created:
    - xenobot/modules/presence_community_milestone_test.go
    - xenobot/modules/presence_community_welcomeback_test.go
  modified:
    - xenobot/modules/presence_community.go
    - xenobot/modules/showsup_ritual.go
    - xenobot/modules/memberreq_join.go
    - xenobot/modules/chat_watch.go
    - xenobot/i18n/community_locale_test.go
    - locales/en.yml
    - locales/uk.yml
    - locales/es.yml
    - locales/fr.yml
    - locales/hi.yml
    - locales/id.yml
    - locales/pt.yml
    - locales/ru.yml

key-decisions:
  - "Both locale keys were written in all 8 locales with their limits rows in Tasks 1 and 2, not Task 3, because TestCommunityLocaleKeys and make check-translations would otherwise fail on those commits (the same call as 47-05); Task 3 then holds the length proof"
  - "communityActivityWatch asks the Staff Group memo before the settings memo, not after, because TestChatWatchSharesPresenceReads (which must stay unedited) expects a Staff Group to cost no settings read; the Staff Group answer is the update's shared memo, so a normal message adds no lookup"
  - "Both hooks return at once while chatDraining is set, so a late message cannot burn a regular's 60 day claim on a job that StopChat would refuse"
  - "The activity throttle is taken before the lockdown check, as the plan orders it, so a lockdown costs that member the next 6 h of activity notes (one write saved per member, accepted)"
  - "The welcome-back claim in PostgreSQL is taken before the group cooldown, so a replica that loses the cooldown race burns the member's claim; the welcome is lost, never doubled"

patterns-established:
  - "Counters for community posts count sent only when the send answered, never for an unknown outcome"

requirements-completed:
  - MIL-02

coverage:
  - id: D1
    description: "With Milestones on, an accepted human join offers at most one member-count check per group per 60 s; the first observation stores a silent baseline, a crossed round count posts one quiet line to RitualThreadID or General, a repeat or a drop posts nothing, and a bot, a service account, the bot itself, a private chat, a Staff Group, a lockdown or a switch that is off queue or post nothing"
    requirement: "MIL-02"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_community_milestone_test.go#TestCommunityMilestone"
        status: pass
    human_judgment: false
  - id: D2
    description: "A rate-limited milestone post gives the high-water mark back to the previous value, and an unknown send outcome keeps the claim"
    requirement: "MIL-02"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_community_milestone_test.go#TestCommunityMilestone"
        status: pass
    human_judgment: false
  - id: D3
    description: "With Welcome-backs on, an unaddressed message writes activity at most once per member per 6 h; with the switch off it makes no Observe call and no Redis write"
    requirement: "MIL-02"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_community_welcomeback_test.go#TestCommunityWelcomeBack"
        status: pass
    human_judgment: false
  - id: D4
    description: "A regular with 10 or more active days who speaks after 21 or more days gets one quiet reply to that message; 9 days or a 20 day gap gets none; the group's 3 h cooldown and the member's 60 day claim hold"
    requirement: "MIL-02"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_community_welcomeback_test.go#TestCommunityWelcomeBack"
        status: pass
    human_judgment: false
  - id: D5
    description: "An addressed, vocative, active-floor or moderated message, a Staff Group, a lockdown and a forgotten member write nothing; a forget that lands between the check and the write deletes the row again"
    requirement: "MIL-02"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_community_welcomeback_test.go#TestCommunityWelcomeBack"
        status: pass
      - kind: integration
        ref: "xenobot/modules/presence_personality_runtime_test.go#TestChatWatchSharesPresenceReads"
        status: pass
    human_judgment: false
  - id: D6
    description: "StopChat ends a hung count and a hung send inside its wait with nothing posted, the mark and the group cooldown given back, and nothing queued while draining; no drain, handler group or main.go change"
    requirement: "MIL-02"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_community_milestone_test.go#TestShutdownEndsCommunityPosts"
        status: pass
    human_judgment: false
  - id: D7
    description: "Failure lines name the chat and carry no name, last name or error text; both lines fit one message in all 8 languages with the name escaped and isolated"
    requirement: "MIL-02"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_community_welcomeback_test.go#TestCommunityLogsCarryIDsOnly"
        status: pass
      - kind: integration
        ref: "xenobot/modules/presence_community_welcomeback_test.go#TestCommunityPostsFitEveryLocale"
        status: pass
      - kind: unit
        ref: "xenobot/i18n#TestCommunityLocaleKeys"
        status: pass
    human_judgment: false
---

# Phase 47 Plan 06: Milestones and welcome-backs Summary

**Round member-count milestones and returning-regular welcome-backs as deterministic, zero-AI, 8-locale quiet posts on the existing ritual lane, with a 6 h write throttle, a 60 s count throttle and every post claimed exactly once.**

## Performance

- **Duration:** about 55 min
- **Started:** 2026-12-08T19:41Z (first read)
- **Completed:** 2026-12-08T20:40Z
- **Tasks:** 3 (the tracer, one TDD task, one proof task)
- **Files modified:** 15 (2 created)

## Accomplishments

- A real accepted join that crosses 50, 100, 250, 500, 1000 and onward posts one quiet `milestone_line` after a silent baseline, with at most one `getChatMemberCount` per group per minute; the claim is the monotonic high-water row, so replicas never post twice and a shrinking group never repeats.
- A regular (10 or more distinct UTC active days) who speaks after 21 or more days is welcomed back once in reply to that message, behind a PostgreSQL 60 day claim and a Redis 3 h group claim; the hot path writes nothing when the switch is off or the member was seen in the last 6 h.
- Staff Groups, lockdowns, addressed, vocative, active-floor and moderated messages, forgotten members (checked before and after the write, a raced row deleted) and draining all do nothing; StopChat ends both job kinds with nothing posted.
- No new shutdown drain, handler group, handler registration or `main.go` change; both posts ride `chatRitualQueue` under StopChat.

## Task Commits

1. **Task 1 (tracer): milestone on an accepted join** - `6c1a1d7` (feat)
2. **Task 2 (TDD): welcome-back** - `e1bac02` (test, RED: failing tests on a no-op scaffold), `a457e7f` (feat, GREEN)
3. **Task 3: shutdown, log and length proofs** - `d71e75e` (test)

Tracer gate: the tracer's `<verify>` (`TestCommunityMilestone`, `TestBirthdayGreeting`, `TestMemberReqJoin*`, `TestGreetOnce*`, `TestCommandRepliesStayInsideTheHandler`, `git diff --exit-code main.go`, `CGO_ENABLED=0 go build ./...`) was re-run end to end and passed before the expansion tasks: "Tracer verified end-to-end, expanding".

## Verification Run

- `TestCommunityMilestone|TestCommunityWelcomeBack|TestShutdownEndsCommunityPosts|TestCommunityLogsCarryIDsOnly|TestCommunityPostsFitEveryLocale|TestChatWatchSharesPresenceReads|TestCommandRepliesStayInsideTheHandler|TestMemberReqJoin|TestBirthdayGreeting|TestShutdownEndsBirthdayGreeting|TestShutdownEndsChatRitual|TestGreetOnce|TestChatWatcherAnswers|TestChatWatcherIgnores|TestRoomMemoryGates|TestChimeGuards|TestChatMemoryGuards|TestEventEngineCallers|TestShowsUpRitual|TestShowsUpSeenWatch|TestShowsUpStats` on `./xenobot/modules` with `-tags testtools -race -count=1`: ok. A wider selection of the group 13 watcher tests (`TestChatWatch*`, `TestChatFlow*`, `TestRoomMemory*`, `TestChimeWatch*`, `TestChatReplyToBot*`, `TestChatTopicHistoryIsolation`, `TestChatVocativeAddressing`, `TestChatBotNamesAddressing`): ok.
- `make check-translations`: all translations present. `go test -tags testtools -race -count=1 ./xenobot/i18n`: ok (includes `TestCommunityLocaleKeys`, `TestLocaleStyle`).
- `git diff --exit-code main.go xenobot/modules/copy_settings.go`: clean. `CGO_ENABLED=0 go build ./...`: ok. `go vet -tags testtools ./xenobot/modules ./xenobot/i18n`: ok. `gofmt -l` on the touched files: clean (other files in the tree were already unformatted and were left alone).
- Acceptance greps: `communityJoinOffer(bot, ctx.EffectiveChat, user)` 1, `milestones.For` 1, `"ms:cnt"` 1, `communityActivityWatch(b, ctx, userID)` 1, `"act:seen:"` 1, `"wb:cd"` 1, `AllowSendingWithoutReply: false` 1, locale keys 2 in each of the 8 files, the three new single-line test signatures 3.

## Files Created/Modified

- `xenobot/modules/presence_community.go` - join offer, milestone job, activity watcher, welcome-back job, seams, counters, keys, texts
- `xenobot/modules/showsup_ritual.go` - `userID`, `messageID`, `member` on `chatRitualTask`
- `xenobot/modules/memberreq_join.go` - the welcome closure offers the join before the welcome
- `xenobot/modules/chat_watch.go` - one call after `showsUpSeenWatch`
- `xenobot/modules/presence_community_milestone_test.go`, `presence_community_welcomeback_test.go` - toolkit `newCommunityEnv` and all tests
- `locales/*.yml`, `xenobot/i18n/community_locale_test.go` - `milestone_line` and `welcomeback_line` with their limits rows

## Decisions Made

See `key-decisions` above; the Staff Group-before-settings order in the watcher and the early draining return are the two that differ from the plan's wording.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] Locale keys and limits rows written in Tasks 1 and 2**
- **Found during:** Task 1
- **Issue:** The plan lists the 6 other locales and the limits rows under Task 3, but `TestCommunityLocaleKeys` and `make check-translations` fail on any commit that adds a key to only some locales or without a limits row.
- **Fix:** Each key was added in all 8 locales with its limits row in the task that introduced it; Task 3 holds the length proof (`TestCommunityPostsFitEveryLocale`).
- **Files modified:** `locales/*.yml`, `xenobot/i18n/community_locale_test.go`
- **Commits:** `6c1a1d7`, `a457e7f`

**2. [Rule 1 - Bug] Watcher order adjusted to keep `TestChatWatchSharesPresenceReads` unedited**
- **Found during:** Task 2 design
- **Issue:** Reading the presence settings before the Staff Group memo (the plan's order) would add a settings read in a Staff Group, where the existing test expects none.
- **Fix:** The Staff Group memo is asked first; it is the update's shared memo, so a normal message costs no extra lookup, and the settings read still comes from the shared memo before any Redis call.
- **Files modified:** `xenobot/modules/presence_community.go`
- **Commit:** `a457e7f`

**3. [Rule 2 - Missing critical functionality] Early draining return in both hooks**
- **Found during:** Task 3
- **Issue:** A message arriving while StopChat drains would write the member's welcome-back claim and then find the queue closed, burning the claim for nothing.
- **Fix:** `communityJoinOffer` and `communityActivityWatch` return at once while `chatDraining` is set; `TestShutdownEndsCommunityPosts` proves it.
- **Files modified:** `xenobot/modules/presence_community.go`
- **Commit:** `d71e75e`

**4. [Process] TDD RED commit carries a scaffold**
- **Issue:** The RED tests need the seams, key helpers and two signatures to compile; the RED commit (`e1bac02`) adds them with a no-op `communityActivityWatch` and an empty `communityWelcomeBackText`, so the tests fail on behaviour rather than on compilation. The GREEN commit replaces both bodies.

**Total deviations:** 4 (1 blocking, 1 bug-avoidance, 1 missing-critical, 1 process). **Impact:** none on scope; all behaviour rows of the plan are covered.

## Issues Encountered

- Two of my first Task 3 test drafts counted recorded send attempts too widely (the join's ordinary welcome and the refused send are both recorded by the fake); the assertions were narrowed to the member's own line and to a before/after count. No production change.
- `TestCheckAISpamCommandCarveOut` was not run (known to fail when run alone).

## Known Stubs

None.

## Threat Flags

None. The two hooks add no endpoint, no auth path and no schema; the threat register T-47-20 to T-47-24 is covered by `TestCommunityWelcomeBack` (Observe call counts), `TestCommunityMilestone` (count reads), `TestShutdownEndsCommunityPosts`, `TestCommunityPostsFitEveryLocale` and the Staff Group, lockdown and forget cases.

## Next Phase Readiness

Ready for 47-07 (the cb settings page): the Milestones and Welcome-backs switches it exposes now have working runtime behaviour, and `chatCommunityKind` plus the `chatRitualTask` member fields are in place for 47-08's documentation.

## Self-Check: PASSED

- Created files exist: `xenobot/modules/presence_community_milestone_test.go`, `xenobot/modules/presence_community_welcomeback_test.go`.
- Commits `6c1a1d7`, `e1bac02`, `a457e7f`, `d71e75e` are ancestors of HEAD.
- Every task's `<automated>` verify and acceptance criteria were re-run after the last commit (see Verification Run).
