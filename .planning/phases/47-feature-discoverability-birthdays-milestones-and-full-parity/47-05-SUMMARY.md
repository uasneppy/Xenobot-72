---
phase: 47-feature-discoverability-birthdays-milestones-and-full-parity
plan: 05
subsystem: presence-birthdays
tags: [birthday-greeting, shows-up-loop, ritual-lane, redis-claim, postgres-claim, stopchat, locales]

requires:
  - phase: 47-01
    provides: "presence.ListBirthdayChats, BirthdaysEnabled and RitualThreadID settings, birthdays.ListDue, ClaimYear, ReleaseYear and Delete"
  - phase: 47-02
    provides: "the leave and /forgetme deletes of a member's birthday row, so a forgotten member normally has no row left"
  - phase: 47-04
    provides: "/birthday and the stored month and day rows, the community_locale_test.go limits table"
provides:
  - "runShowsUpBirthdayCycle: at most one greeting job per group-local day, handed to the ritual lane inside a 30 minute window at birthday_hour plus the chat's 0..29 minute offset, with no provider and no silent-group check"
  - "chatCommunityBirthdayRun: one consolidated quiet greeting naming every celebrant confirmed live, behind a Redis day claim and a PostgreSQL year claim per member"
  - "communityPost: the shared quiet HTML sender of the community greetings (47-06 reuses it), and chatCommunityEnqueue, chatCommunityKind and chatCommunityRun, the community dispatch of the ritual lane"
  - "birthday_greeting and birthday_greeting_more in 8 languages with limits rows"
affects: [47-06 milestones and welcome-backs, 47-07 cb page, 47-08 closing plan and AGENTS.md]

actuals:
  tokens: 11800
  tasks: 3
  commits: 3

plan_head_before: 2b477ea37bd8562fe178d4d2b621fb3c094d3345
plan_head_after: bb8a754b6a2aac9020db8c81350b6fdd87f7c22b
commits: 3

tech-stack:
  added: []
  patterns:
    - "A new job kind rides the ritual lane through a single dispatch line at the top of chatRitualRun, so the lane, its queue, workers and StopChat accounting are reused unchanged"
    - "Claims are taken before the post and given back on every outcome that sent nothing; an unknown send outcome keeps them"
    - "A cut-off send during shutdown gives the claims back through a context-cancelled check, not only an unissued request"

key-files:
  created:
    - xenobot/modules/presence_community.go
    - xenobot/modules/presence_community_birthday_test.go
  modified:
    - xenobot/modules/showsup_worker.go
    - xenobot/modules/showsup_ritual.go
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
  - "The two greeting keys were written in all 8 locales and given their limits rows in Task 1, not Task 3, because make check-translations and TestCommunityLocaleKeys would otherwise fail on the Task 1 commit; Task 3 then holds the length proof"
  - "A send cut off by the shutdown gives the day claim and the year claims back whether or not the request had been issued (root cancelled and the error is context.Canceled), as the plan's behaviour row requires; the residual is a double greeting only if Telegram delivered a request the client had already abandoned"
  - "The forget marker is read once before the member lookup (as planned) and once more after the year claim, so a /forgetme that lands between the two gives that member's claim back and the member is not named"
  - "A bot account in the birthday list is skipped without a claim"
  - "When the live lookup of a celebrant fails, or gives an unknown status, the member is not named or claimed; if nobody else is claimed the day claim is given back so the next minute inside the window retries"

patterns-established:
  - "communityPost is the one place a community greeting is sent: HTML, DisableNotification, link previews off, topic from RitualThreadID, thread-not-found self-heal, never recorded as a conversation turn"

requirements-completed:
  - MIL-01

coverage:
  - id: D1
    description: "In a group with Birthdays on, the Shows Up tick hands one greeting job per group-local day to the ritual lane inside the 30 minute window; the job posts one quiet HTML greeting naming the celebrant to RitualThreadID or General, makes no provider call and needs no provider configured"
    requirement: "MIL-01"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_community_birthday_test.go#TestBirthdayGreeting"
        status: pass
    human_judgment: false
  - id: D2
    description: "29 February members are greeted on 28 February in a common year and on 29 February in a leap year; a year is claimed once, also across two replicas and after the Redis day claim is lost"
    requirement: "MIL-01"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_community_birthday_test.go#TestBirthdayGreeting"
        status: pass
    human_judgment: false
  - id: D3
    description: "A Staff Group, a lockdown (or an unreadable lockdown answer), the switch read fresh as off, a forget marker at or after the listing, a left or kicked member and an unreadable member each post or name nothing and give back what they took; a left member's row is deleted"
    requirement: "MIL-01"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_community_birthday_test.go#TestBirthdayGreeting"
        status: pass
    human_judgment: false
  - id: D4
    description: "A 429 gives the day claim and every year claim back, an unknown send outcome keeps them, a deleted topic heals RitualThreadID to 0 and gives them back, and eleven celebrants name ten and count one more"
    requirement: "MIL-01"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_community_birthday_test.go#TestBirthdayGreeting"
        status: pass
    human_judgment: false
  - id: D5
    description: "StopChat during a hung send returns, posts nothing, gives the day and year claims back, refuses a late job and a cycle hands none; no drain, handler group or main.go change"
    requirement: "MIL-01"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_community_birthday_test.go#TestShutdownEndsBirthdayGreeting"
        status: pass
    human_judgment: false
  - id: D6
    description: "Failure log lines name the chat and carry no member name, stored date or error text; the greeting for eleven celebrants with markup and right-to-left names fits 4096 UTF-16 units in all 8 languages with names escaped and isolated"
    requirement: "MIL-01"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_community_birthday_test.go#TestBirthdayGreetingLogsCarryIDsOnly"
        status: pass
      - kind: integration
        ref: "xenobot/modules/presence_community_birthday_test.go#TestBirthdayGreetingFitsEveryLocale"
        status: pass
      - kind: unit
        ref: "xenobot/i18n#TestCommunityLocaleKeys"
        status: pass
    human_judgment: false
  - id: D7
    description: "The wording of birthday_greeting and birthday_greeting_more in es, fr, hi, id, pt and ru reads naturally and suits the persona's dry register"
    requirement: "MIL-01"
    verification: []
    human_judgment: true
    rationale: "Machine tests hold keys, ceilings, placeholders and markup; they do not hold translation quality or tone"

duration: 40min
completed: 2026-12-08
status: complete
---

# Phase 47 Plan 05: Birthday Greeting Summary

**One consolidated, deterministic, quiet birthday greeting per group per local day at the group's waking hour, run inside the existing Shows Up loop and ritual lane under StopChat, behind a Redis day claim, a per-member PostgreSQL year claim and live membership, Staff Group, lockdown and forget checks, with no provider.**

## Performance

- **Duration:** about 40 min
- **Tasks:** 3 (one tracer, one TDD, one auto)
- **Files:** 13 changed (2 created)

## Accomplishments

- Tracer: `showsUpTickOnce` runs `runShowsUpBirthdayCycle` after the ritual cycle; `chatRitualRun` dispatches a community kind to `chatCommunityRun` as its first statement; one birthday in one group produced one quiet greeting through the real loop and lane with no provider (`Tracer verified end-to-end`).
- Task 2: every behaviour row of the plan as `TestBirthdayGreeting` subtests (leap-year days, Staff Group, lockdown, unreadable lockdown, switch off, forget marker, left, kicked and unreadable members, 429, unknown send, deleted topic, two replicas plus a Redis flush, eleven celebrants), `TestShutdownEndsBirthdayGreeting` and `TestBirthdayGreetingLogsCarryIDsOnly`.
- Task 3: `TestBirthdayGreetingFitsEveryLocale` (eleven markup and right-to-left names, 8 languages, both greeting forms).

## Task Commits

1. **Task 1 (tracer): cycle, offer, lane run, shared sender, tick and dispatch hooks, greeting keys in 8 locales, tracer tests** - `8f3cc7f` (feat)
2. **Task 2: every gate, give-back and the shutdown proof** - `0b8498f` (test)
3. **Task 3: the length and escaping proof in 8 languages** - `bb8a754` (test)

## TDD notes (Task 2)

Task 1's tracer already carried the whole job, so Task 2's tests were written against complete code and passed at once; there was no genuine RED. They were proven to have teeth by four manual mutations, each reverted: dropping the give-back after a failed post failed the 429, deleted-topic and shutdown tests; dropping the in-job Staff Group and lockdown gate failed that subtest; replacing the post-listing forget check failed the forget-marker subtest; flipping the leap-year rule failed the 29 February subtest. `gsd_run check tdd-red-evidence` was not run (the plan is `type: execute`).

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] Greeting keys, all 8 locales and limits rows moved into Task 1**
- **Found during:** Task 1
- **Issue:** the plan adds the keys to `en` and `uk` in Task 1 and the other six locales plus the limits rows in Task 3. `make check-translations` and `TestCommunityLocaleKeys` (every `birthday_` key needs a limits row and all 8 files) would fail on the Task 1 commit.
- **Fix:** wrote both keys in all 8 files and the two limits rows (`{200, 260}`, `{220, 280}`) in the Task 1 commit. Task 3 keeps the length proof test and its verify commands.
- **Files modified:** locales/*.yml, xenobot/i18n/community_locale_test.go
- **Commit:** 8f3cc7f

**2. [Rule 2 - Missing critical] Shutdown-cut send and a second forget check**
- **Found during:** Task 1 and 2
- **Issue:** (a) the plan's `communityPost` gives the claims back only for a send that was not issued; a hung send cut by StopChat is issued, so the plan's own shutdown behaviour row would have kept the claims. (b) The forget marker was checked only before the lookup and claim, so a `/forgetme` landing in between would still be greeted.
- **Fix:** (a) a root-cancelled context with a `context.Canceled` error gives the claims back as "shutdown"; (b) the marker is read again right after the year claim and the claim is released and the member skipped when it is set.
- **Files modified:** xenobot/modules/presence_community.go
- **Commit:** 8f3cc7f

**Total deviations:** 2 auto-fixed (1 blocking, 1 missing-critical). **Impact:** none on scope; both strengthen the stated safety gates.

## Known limits

- A group with more than `birthdayListLimit` (25) celebrants on one day greets the first 25 by user ID only; the rest are not listed that day and the day claim is kept (a stated limit, not expected in practice).
- A greeting whose send was cut off by the shutdown after Telegram had already accepted it can be repeated after a restart; the claims are given back by design.
- A tick that finds a celebrant whose live record cannot be read retries every minute inside the 30 minute window (the day claim is given back only while nobody could be confirmed).

## Verification run

- `go test -tags testtools -race -count=1 -run '^(TestBirthdayGreeting|TestShutdownEndsBirthdayGreeting|TestBirthdayGreetingLogsCarryIDsOnly|TestBirthdayGreetingFitsEveryLocale|TestShowsUp|TestShutdownEndsChatRitual|TestCommandRepliesStayInsideTheHandler)' ./xenobot/modules` exit 0.
- `make check-translations` exit 0; `go test -tags testtools -race -count=1 ./xenobot/i18n` exit 0 (80 s, includes `TestCommunityLocaleKeys`, `TestLocaleStyle`, `TestLocalePlaceholdersMatchOtherLanguages`).
- `git diff --exit-code main.go xenobot/modules/copy_settings.go` exit 0; `CGO_ENABLED=0 go build ./...` ok; `go vet -tags testtools ./xenobot/modules` clean; gofmt clean on the new and edited non-test files (pre-existing gofmt noise in other test files was left alone).
- Acceptance greps: `runShowsUpBirthdayCycle(ctx, b)` in showsup_worker.go 1; `chatCommunityRun(ctx, root, client, task)` in showsup_ritual.go 1; `chatAnyProviderConfigured` in presence_community.go 0; `DisableNotification: true` in presence_community.go 1; the two test signatures on one line 2; `communityBirthdayRelease` in presence_community.go 6; `^birthday_greeting(_more)?:` 2 in each of the 8 locale files.
- Not run: `make test`, `golangci-lint`, the whole `xenobot/modules` package, `make check-docs` (no generated docs or command registry changed).

## Known Stubs

None.

## Threat Flags

None. The surface is exactly the plan's threat model: T-47-16 (names through `memberReqMention`, `TestBirthdayGreetingFitsEveryLocale`), T-47-17 (Redis day claim plus year claim, `TestBirthdayGreeting` two replicas and Redis flush), T-47-18 (live membership, fail-closed forget marker, `TestBirthdayGreeting`), T-47-19 (Staff Group and lockdown at the offer and in the job, fresh switch).

## For plan 47-08 (AGENTS.md, carried over)

AGENTS.md was not edited here. Rules this plan adds:

- **Birthday greeting (MIL-01, P47-03, P47-04, P47-08):** `presence_community.go`. `showsUpTickOnce` runs `runShowsUpBirthdayCycle` after the ritual cycle; it needs Redis but no provider and no member to have spoken. `showsUpBirthdayNextPage` lists groups with Birthdays on (`presence.ListBirthdayChats`, 500 a page, its own cursor `showsUpBirthdayCursor` under `showsUpRitualMu`). `showsUpBirthdayOffer` hands a `chatRitualTask` of kind `chatCommunityBirthday` (`birthday`, with `birthdayHour`) to `chatCommunityEnqueue` only inside `showsUpBirthdayDueAt` (hour plus the chat's 0..29 minute offset, 30 minute `showsUpBirthdayWindow`, a non-existent DST slot is never due), with the day claim `xenobot:presence:{<chat>}:rit:birthday:<yyyymmdd>` untaken, the job not queued here, and no Staff Group or lockdown (both fail closed). `chatRitualRun` sends a kind `chatCommunityKind` accepts to `chatCommunityRun` first.
- **Job order (`chatCommunityBirthdayRun`):** window again; the day claim (`showsUpTake`, 36 h); Staff Group or lockdown (GiveBack); `communityBirthdaySwitch` (`presence.GetFresh`) error or off (GiveBack), `RitualThreadID` read from it; `communityBirthdayList` (`birthdays.ListDue`, month and day of the local day, `includeFeb29` on 28 February of a common year, local year, `birthdayListLimit` 25); per member `chatIsForgotten` against the listing time, a live `communityMemberLookup` (`gone` deletes the row, unknown or an error skips and keeps the day claim open), a bot account skipped, `communityBirthdayClaim` (`birthdays.ClaimYear`), the forget marker again; none claimed is GiveBack when any member was unknown, else Keep; `communityBirthdayText` (first `birthdayGreetingMaxNames` 10 named through `memberReqMention`, the rest in `birthday_greeting_more`); `communityPost`. A GiveBack deletes the day claim (the lane does) and `communityBirthdayReleaseAll` restores each member's previous year (`birthdays.ReleaseYear`, only while it still holds the claimed year) on `showsUpRecordContext`.
- **`communityPost`:** one HTML message, `DisableNotification` true, link previews off, `MessageThreadId` from the ritual topic, through `showsUpPaced`. Success keeps the claims; not issued, a 429 or a shutdown-cut send gives them back; a thread-not-found answer heals `RitualThreadID` to 0 (`showsUpRitualClearThread`) and gives them back; anything else is an unknown outcome that keeps them and logs one Warn with the chat ID and `chatSendErrClass`. A community post is never recorded with `chatRecordBotTurn`. Reached only through the package variable `chatRitualProcess`.
- **Shutdown:** no drain, handler, group or `main.go` change; the job is counted in `chatJobs`, refused while `chatDraining` and cut by `StopChat`; the 70 s webhook worst case and `stop_grace_period: 75s` are unchanged (`TestShutdownEndsBirthdayGreeting`).
- **Counters:** `showsUpBirthdaySentCount`, `showsUpBirthdaySkippedCount`, `showsUpBirthdayFailedCount`, mirrored to `xenobot_showsup_events_total{feature="birthday",outcome=sent|skipped|failed}`; 47-06 or 47-08 may add them to the `/stats` Shows Up section.
- **Locale keys:** `birthday_greeting` (`{names}`) and `birthday_greeting_more` (`{names}`, `{n}`), ceilings `{200, 260}` and `{220, 280}`.
- **Tests:** `TestBirthdayGreeting`, `TestShutdownEndsBirthdayGreeting`, `TestBirthdayGreetingLogsCarryIDsOnly`, `TestBirthdayGreetingFitsEveryLocale` (`presence_community_birthday_test.go`, toolkit `newBirthdayGreetingEnv`).

## Self-Check: PASSED
