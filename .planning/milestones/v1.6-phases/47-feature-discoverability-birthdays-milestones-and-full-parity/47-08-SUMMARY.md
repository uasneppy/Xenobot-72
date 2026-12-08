---
phase: 47-feature-discoverability-birthdays-milestones-and-full-parity
plan: 08
subsystem: presence-community
tags: [e2e, forgetme, stats, agents-md, locales, closing-gates, postgres-integrity]

requires:
  - phase: 47-02
    provides: "birthday and activity deletion on a seen leave and /forgetme, counted in the reply"
  - phase: 47-03
    provides: "/features"
  - phase: 47-04
    provides: "/birthday and the bdy|v1 button"
  - phase: 47-05
    provides: "the birthday greeting cycle and the community counters"
  - phase: 47-06
    provides: "milestone and welcome-back posts"
  - phase: 47-07
    provides: "the Community & Birthdays page"
provides:
  - "TestPhase47EndToEnd and newPhase47E2E: birthday, milestone, welcome-back and /features through the real dispatcher"
  - "the community line of the developer /stats (chatShowsUpStatsSection)"
  - "chat_forgetme_done, chat_forgetme_nothing and chat_forgetme_failed in 8 languages naming the birthday and the activity days"
  - "AGENTS.md carries every Phase 47 rule, the P47-01..P47-11 decisions and the test families"
affects: []

actuals:
  tokens: 17200
  tasks: 3
  commits: 6

plan_head_before: 1067dc79208f3cac5f0feba253cfec8ebc6994af
plan_head_after: db7b7dd1871e4bb56a11bce53f5787871a7be139
commits: 6

tech-stack:
  added: []
  patterns:
    - "One showsUpE2E environment per subtest, the owner's presses made in the menu callback before the group's environment exists"
    - "A closing e2e asserts exact counts of quiet sends (never a sweep): one greeting, one milestone line, one welcome-back"

key-files:
  created:
    - xenobot/modules/phase47_e2e_test.go
  modified:
    - xenobot/modules/showsup_stats.go
    - xenobot/modules/showsup_stats_test.go
    - locales/en.yml
    - locales/uk.yml
    - locales/es.yml
    - locales/fr.yml
    - locales/hi.yml
    - locales/id.yml
    - locales/pt.yml
    - locales/ru.yml
    - AGENTS.md

key-decisions:
  - "The /forgetme failed text speaks of the member's data in all 8 languages, the done and nothing texts list notes, follow-ups, reminders, the birthday and the activity days; chat_help_msg is unchanged (P47-09)"
  - "The /features end-to-end subtest asserts the three community lines are listed and that the off features' lines are not, instead of asserting 'no AI line': the shared Shows Up environment has the owner turn Conversations on, so the chat and briefs lines are legitimately on"

patterns-established:
  - "AGENTS.md is synced once per phase by the closing plan, from the earlier summaries' rule lists, with every cited test and identifier grep-checked"

requirements-completed:
  - DISC-01
  - MIL-01
  - MIL-02
  - MIL-03

coverage:
  - id: D1
    description: "A member's birthday goes from the owner's Birthdays press to one quiet greeting on the day (a second tick posts nothing) to deletion by /forgetme, whose text names the birthday; the next year's tick posts nothing"
    requirement: "MIL-01"
    verification:
      - kind: integration
        ref: "xenobot/modules/phase47_e2e_test.go#TestPhase47EndToEnd/a member's birthday is greeted once and forgotten on request"
        status: pass
    human_judgment: false
  - id: D2
    description: "A real chat_member join that makes the member count 100 posts one quiet milestone line and a second join inside the throttle reads no count"
    requirement: "MIL-02"
    verification:
      - kind: integration
        ref: "xenobot/modules/phase47_e2e_test.go#TestPhase47EndToEnd/a join reaching 100 members posts one milestone line"
        status: pass
    human_judgment: false
  - id: D3
    description: "An established regular's unaddressed message after 30 quiet days gets one quiet reply to it; the next message gets nothing"
    requirement: "MIL-02"
    verification:
      - kind: integration
        ref: "xenobot/modules/phase47_e2e_test.go#TestPhase47EndToEnd/a returning regular is welcomed back once"
        status: pass
    human_judgment: false
  - id: D4
    description: "/features lists the birthdays, milestones and welcome-backs lines and none of an off feature's"
    requirement: "DISC-01"
    verification:
      - kind: integration
        ref: "xenobot/modules/phase47_e2e_test.go#TestPhase47EndToEnd//features lists exactly what is on"
        status: pass
    human_judgment: false
  - id: D5
    description: "The developer /stats carries one community line with the seven counters, numbers only"
    requirement: "MIL-03"
    verification:
      - kind: unit
        ref: "xenobot/modules/showsup_stats_test.go#TestShowsUpStats"
        status: pass
    human_judgment: false
  - id: D6
    description: "/forgetme's three texts name the birthday and the activity days (or the member's data) in all 8 languages, with the /forgetme line of chat_help_msg and its length unchanged"
    requirement: "MIL-03"
    verification:
      - kind: unit
        ref: "xenobot/i18n#TestShowsUpHelpTexts, TestLocaleStyle, TestLocalePlaceholdersMatchOtherLanguages, TestChatKeyLiteralsExist"
        status: pass
      - kind: integration
        ref: "xenobot/modules#TestForgetMeCommand"
        status: pass
    human_judgment: false
  - id: D7
    description: "AGENTS.md states every rule Phase 47 added or changed; docs, translations, shard list, i18n, xenopersona, the phase's packages, the Phase 47 module tests and the PostgreSQL integrity target pass; main.go and copy_settings.go are unchanged"
    requirement: "MIL-03"
    verification:
      - kind: other
        ref: "see Verification Run below"
        status: pass
    human_judgment: false
---

# Phase 47 Plan 08: Closing parity Summary

**TestPhase47EndToEnd proves birthdays, milestones, welcome-backs and /features through the real dispatcher, /forgetme and /stats reflect the new data in every language, and AGENTS.md carries every Phase 47 rule with every closing gate green.**

## Performance

- **Tasks:** 3 (one tracer, two auto)
- **Files:** 12 changed (1 created)

## Accomplishments

- Tracer: the owner works the private menu (Back to Presence, Room & catch-up, Community & Birthdays, the Birthdays cell), a member saves `/birthday 14 March`, one `showsUpTickOnce` at the group's greeting hour on 14 March 2027 posts exactly one quiet greeting naming the member, a second tick in the window posts nothing, `/forgetme` answers the new text and deletes the row, and 14 March 2028 posts nothing. The tracer's verify command passed before the expansion ("Tracer verified end-to-end, expanding").
- Milestone, welcome-back and `/features` subtests on their own environments; the milestone one uses a real `chat_member` join through the greetings module and a counted `communityMemberCount` seam.
- `/stats` gained `community: birthdays sent %d, skipped %d, failed %d; milestones sent %d, skipped %d; welcome-backs sent %d, skipped %d`, pinned by `TestShowsUpStats` with distinct values 118..124.
- `chat_forgetme_*` rewritten in all 8 locales; `chat_help_msg` is byte-identical to before.
- AGENTS.md: the Phase 47 bullets in Startup and shutdown, Handlers (group 0, group 13, the Phase 39 read-cost sentence and the 45 `pc` row count), Callbacks (`bdy|v1`), the Presence settings area (`/features`, `/birthday`, greeting, milestones, welcome-backs, the `cb` page), Chat retention (P36-05, P38-01), Data (four columns, three tables, five Redis keys) and Testing (test families, toolkits, the P47-01..P47-11 decisions and the two review rules).

## Task Commits

1. **Task 1 (tracer): birthday end to end and the en and uk /forgetme texts** - `4f34e6e` (test)
2. **Task 2 RED: the community /stats line specified** - `775c021` (test)
3. **Task 2 GREEN: the community /stats counters** - `7dc0ab8` (feat)
4. **Task 2: milestone, welcome-back and /features end to end, six more /forgetme locales** - `0b6f2f2` (test)
5. **Task 3: AGENTS.md** - `db7b7dd` (docs)

`bcf6687` in the measured range is the orchestrator's own fix (the callback-byte sweep's message for the eighth row of Room & catch-up), not part of this plan.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Plan vs code] /features subtest cannot assert "no AI line"**
- **Found during:** Task 2
- **Issue:** The plan says `/features` lists the three community lines "and no AI line". The Shows Up end-to-end environment has the owner turn Conversations and the Message log on first, so the chat and briefs lines are legitimately on.
- **Fix:** The subtest asserts the three community lines are present and that the lines of the features that are off (translate, remind, rituals, stickers and GIFs, highlight, archive, chime-ins, lore) are absent.
- **Commit:** `0b6f2f2`

**2. [Rule 1 - Acceptance wording] Ukrainian "nothing" text rephrased**
- **Found during:** Task 1
- **Issue:** The acceptance grep needs the literal `день народження` in both `chat_forgetme_done` and `chat_forgetme_nothing`; the natural negative form is the genitive `дня народження`.
- **Fix:** The nothing text says `ні даних про день народження чи дні активності`.
- **Commit:** `4f34e6e`

**3. [Process] Activity throttle key not deleted in t.Cleanup**
- The plan asks the welcome-back subtest to delete `xenobot:presence:{<chat>}:act:seen:<user>` in cleanup. Every end-to-end environment runs on its own miniredis (`withChatRedis`), so no key outlives the test; the cleanup would be dead code and was left out.

**Total deviations:** 3 (two plan-vs-code facts, one process). **Impact:** none on scope; every behaviour row of the plan is asserted.

## Verification Run

| Gate | Result |
|------|--------|
| `go test -tags testtools -race -count=1 -run '^(TestPhase47EndToEnd\|TestForgetMeCommand\|TestChatForgetMember)$' ./xenobot/modules` and `-run '^(TestShowsUpHelpTexts\|TestLocaleStyle\|TestLocalePlaceholdersMatchOtherLanguages)$' ./xenobot/i18n` (tracer) | pass |
| `make generate-docs` then `make check-docs` | no generated change, "No drift detected" |
| `make check-translations` | "All translations are present" |
| `make test-shard-check` | exit 0 |
| `make lint` | NOT RUN: the installed golangci-lint 2.5.0 was built with go1.25 and refuses the repository's go1.26.0 ("can't load config"). Replaced by the standalone checkers over the phase's files: `gocyclo -over 19` (only `chatMemoryWatchRoom` at exactly 20, unchanged and pre-existing, appears among touched files), `dupl -t 100` (no group involves a Phase 47 file), `staticcheck -tags testtools -checks all,-ST1000,-ST1003 ./xenobot/modules/` (no finding in a Phase 47 file) |
| `go test -tags testtools -race -count=1 ./xenobot/i18n ./xenobot/utils/xenopersona ./xenobot/db/presence ./xenobot/db/birthdays ./xenobot/db/milestones ./xenobot/db/memberactivity ./xenobot/db/backup ./xenobot/db/migrations` | all ok (i18n 84 s) |
| The plan's full Phase 47 module list (anchored, plus `TestCatStickerMicroTriggers`, `TestChatWatchSharesPresenceReads`, `TestSettingsPresenceRoomCatchup`, `TestSettingsAuthorityCommunity`) and a prefix sweep (`TestSettingsCommunity*`, `TestBirthday*`, `TestFeatures*`, `TestCommunity*`, `TestForgetMe*`, `TestChatForgetMember`, `TestApplyPresence*`, `TestShutdownEndsBirthday*`, `TestShutdownEndsCommunity*`, `TestShowsUp*`, the guards) on `./xenobot/modules`; `TestNoRawNewCommand` on `./xenobot/utils/helpers` | all ok |
| `make test-postgres-integrity` (the whole target, `XENOBOT_TEST_DATABASE=true`; the schema chain was already applied to the test database, so `TestRepositoryMigrationChain` refuses a non-empty schema and was not re-run) | all 33 packages ok, 100 top-level PASS, no SKIP; includes `TestCommunityMigrationPostgres`, `TestBirthdayYearClaim`, `TestMilestoneObserve`, `TestMemberActivityObserve` (their eight-goroutine cases ran), `TestAllModulesRoundTripEveryMeaningfulField` |
| `git diff --exit-code 2b45f1a -- main.go xenobot/modules/copy_settings.go` | exit 0 |
| `CGO_ENABLED=0 go build ./...` | ok |
| AGENTS.md acceptance greps: `Phase 47` 13, `bdy\|v1` 5, the three table names 8, `P47-0x/1x` 24, `TestPhase47EndToEnd` 1; every `Test*` and the identifiers cited in the new text exist | pass |
| `make test` | NOT RUN (per the task instructions) |

## Known Stubs

None.

## Threat Flags

None. The surface is the plan's threat model: T-47-28 (the community line holds atomic counters only, `TestShowsUpStats`), T-47-29 (the three /forgetme texts name every kind of data it deletes), T-47-30 (AGENTS.md synced once with grep-checked anchors and the closing gates).

## Open risks

- `make lint` could not run here (toolchain mismatch). The standalone `dupl`, `gocyclo` and `staticcheck` runs are the proxy; CI's golangci-lint v2 is the authority. Earlier waves already hit two CI-only findings that these tools now catch.
- `communityActivityGate` adds one memoised, cached `chat_presence` read per unaddressed supergroup message in groups that made none before (no Redis call and no database write while Welcome-backs is off); this is recorded in AGENTS.md.
- The `/forgetme` Ukrainian "nothing" text is wordier than its siblings; the other seven languages were kept to one natural sentence.

## Self-Check: PASSED

- Created files exist: `xenobot/modules/phase47_e2e_test.go`.
- Commits `4f34e6e`, `775c021`, `7dc0ab8`, `0b6f2f2`, `db7b7dd` are ancestors of HEAD.
- Every task's `<automated>` verify was re-run after the last code commit, except `make lint` (see above).
