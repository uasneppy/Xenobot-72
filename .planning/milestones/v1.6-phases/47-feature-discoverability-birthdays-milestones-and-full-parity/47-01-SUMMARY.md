---
phase: 47-feature-discoverability-birthdays-milestones-and-full-parity
plan: 01
subsystem: database
tags: [postgres, gorm, msgpack, migrations, birthdays, milestones, welcome-back, presence]

requires:
  - phase: 46-deeper-memory-recognition-and-transparency
    provides: "chat_presence room_memory_enabled (msgpack rm) and the 20261208130000 migration this one sorts after"
provides:
  - "migration 20261209120000: four chat_presence columns, idx_chat_presence_birthdays, chat_member_birthdays, chat_milestones, chat_member_activity"
  - "presence.Settings BirthdaysEnabled (bd), BirthdayHour (bh), MilestonesEnabled (ms), WelcomeBackEnabled (wb) with column-targeted setters and ListBirthdayChats"
  - "xenobot/db/birthdays: month and day only, one-winner ClaimYear"
  - "xenobot/db/milestones: pure For sequence and a monotonic Observe with a silent first baseline"
  - "xenobot/db/memberactivity: distinct UTC active days and a one-winner welcome-back claim"
affects: [47-02 retention and backup, 47-03 features command, 47-04 birthday command, 47-05 greeting cycle, 47-06 milestones and welcome-backs, 47-07 cb page]

actuals:
  tokens: 23650
  tasks: 3
  commits: 5

plan_head_before: 20fde8a22754367e15bd2821194111dcbccf5f81
plan_head_after: 574663c84a4b5adb82a7b40f48513fc5f84abeee
commits: 5

tech-stack:
  added: []
  patterns:
    - "One conditional UPDATE (or a row-locked read then update) per claim, so the WHERE re-check gives one winner on PostgreSQL"
    - "BIGINT unix seconds and UTC day numbers instead of text times, so SQLite and PostgreSQL run one statement"
    - "Concurrent subtests registered only when db.DB.Name() is postgres, never skipped, and listed in make test-postgres-integrity"

key-files:
  created:
    - migrations/20261209120000_add_birthdays_and_milestones.sql
    - xenobot/db/migrations/community_migration_test.go
    - xenobot/db/presence/community.go
    - xenobot/db/presence/community_test.go
    - xenobot/db/models/chat_member_birthday.go
    - xenobot/db/models/chat_milestone.go
    - xenobot/db/models/chat_member_activity.go
    - xenobot/db/birthdays/repository.go
    - xenobot/db/birthdays/repository_test.go
    - xenobot/db/birthdays/testmain_test.go
    - xenobot/db/milestones/repository.go
    - xenobot/db/milestones/repository_test.go
    - xenobot/db/milestones/testmain_test.go
    - xenobot/db/memberactivity/repository.go
    - xenobot/db/memberactivity/repository_test.go
    - xenobot/db/memberactivity/testmain_test.go
  modified:
    - xenobot/db/models/chat_presence.go
    - xenobot/db/presence/repository.go
    - xenobot/db/presence/repository_test.go
    - xenobot/modules/test_harness_test.go
    - Makefile

key-decisions:
  - "P47-11 followed as planned: birthday_hour CHECK accepts 0 and the code reads 0 as 9, so legacy direct inserts never fail"
  - "memberactivity counts a day only when it is later than last_active_day (a stricter `<` than the plan's `<>`), so a late-delivered older observation never double counts a day or moves last_seen backwards"
  - "chat_member_birthdays model tags carry only the simple month, day and greeted-year checks; the CASE date check lives in the migration and in birthdays.ValidDate"

patterns-established:
  - "Phase 47 storage packages are fresh-read, IDs-only, scoped by chat, with DeleteChat and DeleteChatTx for the later retention and backup plans"

requirements-completed:
  - MIL-01
  - MIL-02
  - MIL-03

coverage:
  - id: D1
    description: "Migration 20261209120000 adds the four chat_presence columns, the hour CHECK, the partial index and the three tables idempotently with no transaction control, CONCURRENTLY or foreign key"
    requirement: "MIL-01"
    verification:
      - kind: unit
        ref: "xenobot/db/migrations/community_migration_test.go#TestCommunityMigrationStatements"
        status: pass
      - kind: integration
        ref: "xenobot/db/migrations/community_migration_test.go#TestCommunityMigrationPostgres (XENOBOT_TEST_DATABASE=true, ran, not skipped)"
        status: pass
    human_judgment: false
  - id: D2
    description: "presence.Settings round-trips the four new fields through PostgreSQL and the chat_presence cache key; an old cached value decodes the switches off and the hour as 9; ListBirthdayChats pages the birthdays-on groups"
    requirement: "MIL-01"
    verification:
      - kind: unit
        ref: "xenobot/db/presence/community_test.go#TestCommunitySettings"
        status: pass
      - kind: unit
        ref: "xenobot/db/presence/community_test.go#TestCommunitySettingsOldCache"
        status: pass
      - kind: unit
        ref: "xenobot/db/presence/community_test.go#TestListBirthdayChats"
        status: pass
    human_judgment: false
  - id: D3
    description: "Birthdays store month, day and last greeted year only, refuse an impossible date in Go and in the table, and give one winner per member per year to concurrent claims"
    requirement: "MIL-01"
    verification:
      - kind: unit
        ref: "xenobot/db/birthdays/repository_test.go#TestBirthdayRepository"
        status: pass
      - kind: integration
        ref: "xenobot/db/birthdays/repository_test.go#TestBirthdayYearClaim (PostgreSQL, eight goroutines, ran)"
        status: pass
    human_judgment: false
  - id: D4
    description: "Milestones keep a monotonic high-water mark with a silent first baseline and one Crossed winner among concurrent observers"
    requirement: "MIL-02"
    verification:
      - kind: unit
        ref: "xenobot/db/milestones/repository_test.go#TestMilestoneFor"
        status: pass
      - kind: integration
        ref: "xenobot/db/milestones/repository_test.go#TestMilestoneObserve (PostgreSQL, eight goroutines, ran)"
        status: pass
    human_judgment: false
  - id: D5
    description: "Member activity counts distinct UTC active days and gives exactly one winner to concurrent welcome-back claims"
    requirement: "MIL-03"
    verification:
      - kind: unit
        ref: "xenobot/db/memberactivity/repository_test.go#TestMemberActivityObserve"
        status: pass
      - kind: integration
        ref: "xenobot/db/memberactivity/repository_test.go#TestMemberActivityObserve concurrent subtest (PostgreSQL, ran)"
        status: pass
    human_judgment: false

duration: 11min
completed: 2026-12-08
status: complete
---

# Phase 47 Plan 01: Birthdays, Milestones and Activity Storage Summary

**Append-only migration 20261209120000, four rolling-deploy-safe chat_presence settings and three fresh-read repositories (birthdays, milestones, member activity) whose claims each have exactly one winner under eight concurrent PostgreSQL callers.**

## Performance

- **Duration:** 11 min
- **Started:** 2026-12-08T18:59:15Z
- **Completed:** 2026-12-08T19:10:10Z
- **Tasks:** 3 (one tracer, two TDD)
- **Files:** 21 changed (2029 insertions)

## Accomplishments

- Tracer: the migration, `ChatPresence` fields, `presence.Settings` (`bd`, `bh`, `ms`, `wb`), `defaultRow`, `GetFresh`, `ReplacePortableTx` and the community setters were proven end to end, from SQL to a cached read-back, before any expansion. The tracer verify command was re-run and passed (`Tracer verified end-to-end`).
- Birthdays hold exactly `(chat_id, user_id, birth_month, birth_day, last_greeted_year)`. 02-30 is refused in Go (`ErrInvalidDate`) and by `chk_chat_member_birthdays_date` (SQLSTATE 23514, proven on PostgreSQL). `Set` keeps `last_greeted_year` on update, `ListDue` applies the 29 February rule, `ClaimYear` is one conditional update.
- Milestones: `For` is pure (0 below 50, 50, 100, 250, 500, 1000, then 1, 2.5, 5 times 10^n); `Observe` stores a silent baseline first, claims a higher milestone under a row lock, and `Release` never undoes a later crossing.
- Member activity: three raw statements (insert, conditional welcome claim, touch) that run on SQLite and PostgreSQL; a day counts only when later than `last_active_day`.
- `make test-postgres-integrity` now runs `TestCommunityMigrationPostgres`, `TestBirthdayYearClaim`, `TestMilestoneObserve`, `TestMemberActivityObserve` and the three new packages; the module harness migrates the three new models.

## Task Commits

1. **Task 1 (tracer): migration, ChatPresence and db/presence** - `6a70989` (feat)
2. **Task 2 RED: birthdays and milestones tests** - `dd38de4` (test)
3. **Task 2 GREEN: birthdays and milestones repositories** - `1af5ce2` (feat)
4. **Task 3 RED: member activity tests** - `a2762cd` (test)
5. **Task 3 GREEN: member activity, harness AutoMigrate, Makefile** - `574663c` (feat)

## TDD notes

- RED (Task 2, `dd38de4`): `TestBirthdayRepository`, `TestBirthdayYearClaim`, `TestMilestoneFor` and `TestMilestoneObserve` run against compiling stubs and fail on their assertions (`ValidDate` false, `For` -1, operations returning an error). Semantic assessment: the failures are the planned behaviour rows, not build, load or fixture faults.
- RED (Task 3, `a2762cd`): `TestMemberActivityObserve` fails on its assertions against a compiling stub in all eight subtests.
- GREEN: `1af5ce2` and `574663c`; no REFACTOR commit was needed. The machine classifier `gsd_run check tdd-red-evidence` was not run because the plan is `type: execute` with two `tdd="true"` tasks, not a `type: tdd` plan.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Bug] Existing presence tests compare a whole Settings literal**
- **Found during:** Task 1
- **Issue:** The plan says every existing `xenobot/db/presence` test passes unedited, but `Defaults()` and `normalizeSettings` must return `BirthdayHour` 9 (the plan's own contract), and six existing tests in `repository_test.go` compare a full `Settings` struct built without that field, so they failed with `BirthdayHour:9` against `BirthdayHour:0`.
- **Fix:** added `BirthdayHour: DefaultBirthdayHour` to those six literals, as Phase 45 did for its hours. No assertion was weakened; `TestPresenceMsgpackOldCache` is untouched. gofmt also removed one pre-existing blank line at the end of that file.
- **Files modified:** xenobot/db/presence/repository_test.go
- **Commit:** 6a70989

**2. [Rule 1 - Bug] Statements test cannot ban BEGIN on a DO block**
- **Found during:** Task 1
- **Issue:** The plan lists BEGIN among words no statement may contain, but the hand-written `DO $$ BEGIN ... END $$` block it requires contains BEGIN.
- **Fix:** the test bans a statement that starts with BEGIN (a top-level BEGIN) instead; the DO block is checked for `duplicate_object`.
- **Files modified:** xenobot/db/migrations/community_migration_test.go
- **Commit:** 6a70989

**3. [Rule 2 - Hardening] Activity day counting uses a later-day guard**
- **Found during:** Task 3 design
- **Issue:** the plan's `last_active_day <> today` would count a day twice for a late-delivered older observation and move `last_active_day` backwards.
- **Fix:** `last_active_day < today` with CASE guards for `last_active_day` and, on the touch path, `last_seen_unix`; a test covers the older observation.
- **Files modified:** xenobot/db/memberactivity/repository.go
- **Commit:** 574663c

**Total deviations:** 3 auto-fixed (2 Rule 1, 1 Rule 2). **Impact:** none on the plan's contracts.

## Verification run

- `go test -tags testtools -race -count=1 ./xenobot/db/migrations ./xenobot/db/presence ./xenobot/db/birthdays ./xenobot/db/milestones ./xenobot/db/memberactivity` exit 0.
- PostgreSQL (after `XENOBOT_TEST_MIGRATION_CHAIN=true XENOBOT_TEST_DATABASE=true go test -run '^TestRepositoryMigrationChain$' ./xenobot/db/migrations` applied the chain): `XENOBOT_TEST_DATABASE=true go test -tags testtools -race -count=1 -v -run '^(TestCommunityMigrationPostgres|TestBirthdayYearClaim|TestMilestoneObserve|TestMemberActivityObserve)$' ./xenobot/db/migrations ./xenobot/db/birthdays ./xenobot/db/milestones ./xenobot/db/memberactivity` exit 0; all four PASS and none skipped, and the eight-goroutine subtests ran.
- Also on PostgreSQL: `TestCommunitySettings`, `TestCommunitySettingsOldCache`, `TestListBirthdayChats` pass.
- Task 3 verify: `go test ./xenobot/db/memberactivity` and `-run '^(TestApplyPresenceRoomMemory|TestApplyPresenceShowsUp)$' ./xenobot/modules` pass; `grep -c TestMemberActivityObserve Makefile` prints 1.
- Regression: `./xenobot/db/backup`, `./xenobot/db/models`, and the module tests `TestPresenceApply`, `TestPresenceKeys`, `TestSettingsPresenceRoomCatchup`, `TestPhase33Codes`, `TestSettingsRememberRoomMemory`, `TestShowsUpRemindCreate` pass.
- `CGO_ENABLED=0 go build ./...` ok; `go vet -tags testtools ./xenobot/db/...` clean; gofmt clean on touched files; `git diff --exit-code xenobot/modules/copy_settings.go main.go` exit 0; `make -n test-postgres-integrity` parses.
- Acceptance greps: last migration is `20261209120000_add_birthdays_and_milestones.sql`; new boolean tags without `default:` = 3; msgpack tags `bd|bh|ms|wb` = 4; birthday model `column:` lines = 5 (exactly the MIL-01 columns, no birth year or age); `db.DB.WithContext` in birthdays = 7; `db.DB.Name() == "postgres"` = 1 in each of the three test files; Makefile registrations = 1, 1; harness models = 3; test signatures all on one line.
- Not run: `make test`, `golangci-lint`, the whole `xenobot/modules` package (per the environment instructions).

## Known Stubs

None.

## Threat Flags

None. The new tables and statements are exactly those in the plan's threat model (T-47-01 to T-47-04); no new endpoint, auth path or trust boundary.

## Notes for later plans

- AGENTS.md is not edited here: this plan adds storage only and invalidates no existing rule; the Phase 47 bullets belong to the plans that add behaviour.
- Retention (47-02) can call `birthdays.Delete`, `memberactivity.DeleteMember`, and the three `DeleteChat` / `DeleteChatTx` functions as named.

## Self-Check: PASSED
