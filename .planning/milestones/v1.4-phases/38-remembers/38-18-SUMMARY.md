---
phase: 38-remembers
plan: 18
subsystem: docs-ci
tags: [agents-md, makefile, postgres-integrity, verification]

requires:
  - phase: 38-remembers
    provides: plans 38-01 to 38-17 (tables, repositories, lanes, worker, retention, sub-page, safety sweeps, end-to-end test)
provides:
  - Makefile test-postgres-integrity runs TestRemembersMigrationDefaults, TestFollowupClaimOneWinner, TestGroupLoreReplaceIf over ./xenobot/db/grouplore and ./xenobot/db/followup
  - AGENTS.md Data bullets for chat_group_lore, chat_followups, the two chat_presence switches, the five Redis key families and the lore:b / fu:b budgets
  - AGENTS.md Testing paragraph "Phase 38 test families" (every test and toolkit of plans 01-17, decisions P38-01..P38-09 by reference)
affects: [38-19]

actuals:
  tokens: 14000
  tasks: 3
  commits: 1
plan_head_before: 9eb2197590f2386600f4b84ce98879108e6148d8
plan_head_after: 9bd193e

tech-stack:
  added: []
  patterns:
    - "AGENTS.md describes the code as built: identifiers, numbers and test names grepped from the tree and the 38-NN SUMMARY files"

key-files:
  created: []
  modified:
    - Makefile
    - AGENTS.md

key-decisions:
  - "Test names in the Testing paragraph come from the code, not the plan: the toolkit is chatLoreSeed/chatLoreStored/chatLoreFailures (not a plan name), the follow-up loop is stopped for tests by StopFollowupWorkerForTest from main_test.go, and Add's follow-up text cap is 120 runes in code (the table check allows 200)."

requirements-completed: []
status: complete
---

# Phase 38 Plan 18: AGENTS.md roll-up, Makefile and full verification Summary

CI's PostgreSQL run now proves the follow-up claim, the lore compare-and-swap and the Remembers migration, AGENTS.md records every Phase 38 table, key, budget, test family and decision, and the whole repository builds, lints and tests green (one commit).

## What was built

- `Makefile`: `-run '^(...|TestMigrationLockHoldsOnOneConnection|TestRemembersMigrationDefaults|TestFollowupClaimOneWinner|TestGroupLoreReplaceIf)$$'` and `./xenobot/db/grouplore ./xenobot/db/followup` after `./xenobot/db/presence` (`make -n test-postgres-integrity` prints both).
- `AGENTS.md` Data, after the Phase 37 chime-ins bullet, four bullets: `chat_group_lore` (columns, `pk_chat_group_lore`, `chk_chat_group_lore_items` 4000, fresh never-cached reads, no FK, never in backup/export/import/reset/Copy Settings, CAS on items and `last_log_id`, monotonic Clear); `chat_followups` (columns, `uk_chat_followups_member_day`, the four checks, the two partial indexes, `Add`'s typed `AddResult` and caps 3/20, `ClaimDue` conditional claim, `Release` always moving `due_at`, 10-minute stale release); the `chat_presence` columns `lore_enabled`/`followups_enabled` (msgpack `lo`/`fu`, `PresencePortableBackup` omitempty, who needs which switch) with `membermem.IdleExpiry`/`Touch`; the Redis keys `lore:n`, `lore:cd`, `lore:day:<day>`, `fu:gap`, `fu:day:<day>` and the budget families `lore:b` (2 per group, 40 total) and `fu:b` (1/4/60), all outside `xenobot:cache:`.
- `AGENTS.md` Testing, after the Phase 30 paragraph, "Phase 38 test families": the schema, repository, prompt, runtime, settings, view, safety and end-to-end tests of plans 01-17 (including `TestRemembersEndToEnd`, `TestRemembersLogsCarryIDsOnly`, `TestRemembersRequestIsMinimal`, `TestChatFollowupsOn`, `TestPhase38Codes`, `TestChatLoreGuards`), the toolkits `newChatLoreEnv`, `newChatFollowupEnv`, `newFollowupEnv`, `followupSeed`, `settingsRemembersMenu`, `newRemembersE2E`, `StopFollowupWorkerForTest`, the three PostgreSQL integrity names, and P38-01 to P38-09 by reference to the design document.

## Verification (Task 2)

All run on the final tree after the AGENTS.md and Makefile edits.

| Command | Result |
|---|---|
| `CGO_ENABLED=0 go build ./...` | exit 0 |
| `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...` | exit 0, `0 issues.` |
| `make check-translations` | exit 0, `Summary: All translations are present!` |
| `make check-docs` | exit 0, `No drift detected` |
| `make test-shard-check` | exit 0 (checkout path `/home/user/Xenobot-72` has no space) |
| `make test` (first run, before the toolchain repair) | exit 2, see Deviations |
| `make test` (final run, on the committed content) | exit 0, `EXIT=0` |

Final `make test` tail: `PASS`, `coverage: 81.5% of statements in ...`, `ok  github.com/uasneppy/Xenobot-72/xenobot/modules  501.530s  coverage: 81.5% ...`. 82 packages reported `ok`, 0 `--- FAIL`, 0 `unexpected test skip`. The only skips are the PostgreSQL-only tests the checker allows when no database is configured (including `TestRemembersMigrationDefaults`).

Other gates: `git diff --quiet c7ca679 -- go.mod go.sum xenobot/modules/copy_settings.go` exit 0; the commit holds only `Makefile` and `AGENTS.md`; the commit subject and both trailers verified with the plan's check.

## Commits

- `9bd193e` docs(remembers): AGENTS rules and PostgreSQL integrity list for Phase 38 (Tasks 1 and 2 made no commit, per the plan's commit protocol)

## Deviations from Plan

**1. [Rule 3 - Environment] `make test` failed on a sandbox toolchain fault, repaired, then re-run.**
- **Found during:** Task 2, first full run (`make test` exit 2, `test failure: ` with `exit status 1`).
- **Issue:** `go: no such tool "covdata"` reported for `github.com/uasneppy/Xenobot-72/xenobot/utils/actionlog`, a package with no test files (untouched since 2026-11-24, commit 85d697c). The same error reproduced with `go test -tags testtools -count=1 -coverpkg=$(go list ./xenobot/... | paste -sd, -) ./xenobot/utils/actionlog`, independent of this plan. Cause: the auto-downloaded `go1.26.0` toolchain under `/root/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.26.0.linux-amd64/pkg/tool/linux_amd64` ships no `covdata` binary (the system `/usr/local/go` is 1.24.7 and has one). In that first run every other package was `ok` (xenobot/modules 81.6%) and no test failed or was skipped unexpectedly.
- **Fix:** `go build -o <scratchpad>/covdata cmd/covdata` (built from the same toolchain's source) and copied into `$(go env GOTOOLDIR)/covdata`. No repository file or test was touched. The single-package command above then passed (`coverage: 0.0% of statements`) and `make test` was re-run in full on the final tree: exit 0. The first run's log is kept at `/tmp/claude-0/-home-user-Xenobot-72/8d305921-98e2-55da-be0f-26648f238db9/scratchpad/make-test-run1.log`. CI's `setup-go` toolchain is not affected.
- **Note:** the first run started before the AGENTS.md and Makefile edits landed, so it is not counted as the verification; only the second run is.

**2. Corrections to my own AGENTS.md text before the commit** (found by re-reading against the code): `followup.Add` returns `(AddResult, error)` (a cap or repeat is a typed result, an invalid entry or database fault is the error); `TestFollowupClaimOneWinner` proves the conditional claim, not a partial unique index; the lore lane has no member, so `chatReserveWith` is called with user ID 0 and the group limit in the user slot; `TestApplyChatMemories` and `TestForgetMeCommand` live in `chat_memory_test.go` and `TestApplyChatLog` in `chat_settings_test.go`.

No other deviations.

## Known Stubs

None.

## Threat Flags

None. T-38-56 (the three tests and two packages are in `test-postgres-integrity`), T-38-57 (Data and Testing text in the same commit), T-38-58 (all six commands green) and T-38-SC (`go.mod`/`go.sum` untouched) are mitigated as planned.

## Artifacts produced

Makefile `test-postgres-integrity` names `TestRemembersMigrationDefaults`, `TestFollowupClaimOneWinner`, `TestGroupLoreReplaceIf` and the packages `./xenobot/db/grouplore`, `./xenobot/db/followup` (`grep -c` of both gates is 1). AGENTS.md: `chat_group_lore`, `chat_followups`, `lore_enabled`/`followups_enabled`, `lore:n`, `lore:cd`, `lore:day`, `fu:gap`, `fu:day`, `lore:b`, `fu:b` and "Phase 38 test families" with `TestRemembersEndToEnd` all present.

## Self-Check: PASSED
