---
phase: 47-feature-discoverability-birthdays-milestones-and-full-parity
fixed_at: 2026-12-08T22:15:00Z
review_path: /home/user/Xenobot-72/.planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-REVIEW.md
iteration: 1
findings_in_scope: 4
fixed: 4
skipped: 0
status: all_fixed
---

# Phase 47: Code Review Fix Report

**Fixed at:** 2026-12-08T22:15:00Z
**Source review:** /home/user/Xenobot-72/.planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-REVIEW.md
**Iteration:** 1

**Summary:**
- Findings in scope: 4 (CR-01, WR-01, WR-02, WR-03; Info findings are out of scope)
- Fixed: 4
- Skipped: 0

`workflow.use_worktrees` is `false` in this project, so the fixes were made and committed directly on `gsd/v1.6-community-companion` (no worktree, no sentinel, nothing pushed). Each finding was checked against the source first and each was real. Every fix has a regression test that failed before the change (RED) and passes after it (GREEN). Each commit also updates the matching Phase 47 sentence in AGENTS.md.

## Fixed Issues

### CR-01: A welcome-back in a deleted or closed topic resets the group's ritual topic binding

**Files modified:** `xenobot/modules/presence_community.go`, `xenobot/modules/showsup_ritual.go`, `xenobot/db/presence/showsup.go`, `AGENTS.md`, tests
**Commit:** 0eafbc9
**Applied fix:**
- `chatRitualTask` gains `threadFromSettings`. The birthday and milestone runs set it where they take `task.threadID` from `settings.RitualThreadID`; the welcome-back run never sets it.
- `communityPost` heals the topic only when that flag is set.
- The heal is a new conditional repository write, `presence.ClearRitualThreadIf(ctx, chatID, threadID)`. It is one `UPDATE ... WHERE chat_id = ? AND ritual_thread_id = ?`, followed by a cache drop. A `/setritual` done between the settings read and the failed send is therefore never undone. This also covers IN-07.
- `communityClearThread` is a new test seam for it. The send failure still gives the claim back as before.

**Tests:** `TestCommunityThreadHealGuard` (two subtests: welcome-back into a closed topic keeps the binding; a topic re-bound during the greeting is not reset) in `presence_community_welcomeback_test.go`. `TestClearRitualThreadIf` in `xenobot/db/presence/showsup_test.go`. The existing "deleted ritual topic heals to General" birthday test still passes.

### WR-01: One unconfirmed member, or more than 25 celebrants, loses birthday greetings for the whole year

**Files modified:** `xenobot/modules/presence_community.go`, `AGENTS.md`, `xenobot/modules/presence_community_birthday_test.go`
**Commit:** 593cb86
**Applied fix:**
- After a sent post, if `unknownSeen` is true or `len(rows) >= birthdayListLimit`, the new `communityBirthdayReleaseDay` deletes the Redis day claim on a shutdown-proof context.
- The year claims stay. `ListDue` already excludes members greeted this year, so the next tick inside the 30-minute window greets only the members still waiting. Nobody is greeted twice and nobody is dropped.
- The counter switch moved into `communityBirthdayCount`, which keeps `chatCommunityBirthdayRun` at cyclomatic complexity 18.

**Tests:** `TestBirthdayGreetingRetriesRemaining` (an unconfirmed member next to a confirmed one, then the retry after the member becomes readable; 3 celebrants with `birthdayListLimit` 2, then a settled third tick).

### WR-02: Spanish and Portuguese date input refuses the bot's own date format ("14 de marzo")

**Files modified:** `xenobot/modules/presence_birthday_parse.go`, `AGENTS.md`, `xenobot/modules/presence_birthday_parse_test.go`
**Commit:** c171a12
**Applied fix:** `birthdayParseNamed` drops the connector tokens `de`, `del` and `of` (`birthdayConnectors`) before counting tokens. "14 de marzo", "14 de marzo de 1990", "14 de março de 1990", "14 de marzo del 1990" and "14th of March" now parse. A connector alone, "foo de bar" and "14 de de" stay invalid. No locale text was changed (the usage hints remain valid).

**Tests:** new cases in `TestBirthdayParse` (positive Spanish, Portuguese and English forms plus three negatives). Six of them failed before the change.

### WR-03: The birthday greeting's forget check cannot catch a `/forgetme` whose birthday delete failed

**Files modified:** `migrations/20261209130000_add_birthday_set_unix.sql` (new), `xenobot/db/models/chat_member_birthday.go`, `xenobot/db/birthdays/repository.go`, `xenobot/modules/presence_community.go`, `Makefile`, `AGENTS.md`, tests
**Commit:** 0c45f3f
**Applied fix:**
- New migration: `ALTER TABLE chat_member_birthdays ADD COLUMN IF NOT EXISTS set_unix BIGINT NOT NULL DEFAULT 0`. Its timestamp is greater than every existing file in `migrations/`.
- `birthdays.Set` writes `set_unix = now` on insert and on update. `Birthday.SetUnix` is exposed through `Get` and `ListDue`.
- `communityBirthdayClaimAll` now calls `chatIsForgotten(..., row.SetUnix)` before the lookup and again after the claim. The unused `listedAt` is removed.
- A marker at or after the moment the date was saved holds the greeting back. A date saved again after the marker is greeted. A legacy row with `set_unix` 0 yields to any marker. The row is skipped, never deleted by the greeting.

**Choice and rationale (column versus suppress-on-any-marker):** I chose the column.
- *Suppress while any marker exists* needs no schema change, but a marker lives 65 days. A member who runs `/forgetme` or `/memories` Clear all and then saves a birthday again would be silently skipped for that long, while `/birthday` replies "saved". The behaviour has no way out for the member.
- The column keeps the privacy property the table was designed for. It adds a moment of saving, not a birth year or age, and the model and package comments now say so.
- The cost was one single-statement idempotent migration with offline and PostgreSQL tests. The model is already in every AutoMigrate list and the table is outside backups, so no list needed changing.
- The Makefile `test-postgres-integrity` `-run` list now includes `TestBirthdaySetUnixMigrationPostgres`.

**Stated limit (documented in AGENTS.md):** `/memories` Clear all writes the forget marker but does not delete birthdays, so it also holds the greeting back until the member saves the date again. The greeting does not delete the row.

**Tests:**
- `TestBirthdayGreetingForgetMarkerAgainstSavedTime`. Two members were wrongly named before the fix.
- A new `a save again moves the saved time and an older row reads 0` subtest in `xenobot/db/birthdays/repository_test.go`, and an updated Set/Get subtest.
- `TestBirthdaySetUnixMigrationStatements` and `TestBirthdaySetUnixMigrationPostgres`. The PostgreSQL test was run against the local database with `XENOBOT_TEST_DATABASE=true`.
- The shared `celebrant` helper now saves the date a day before the test clock, so the existing "marker at or after the listing" test keeps its meaning.

## Verification

Run on SQLite for the module harness; PostgreSQL on port 55432 for the migration tests.
- Targeted RED/GREEN for each fix, as above.
- `go test -tags testtools -race -run '^(TestPhase47|TestCommunity|TestBirthday|TestShowsUp|TestShutdownEnds|TestSettings|TestPresence|TestForgetMe|TestChatForgetMember|TestFeatures|TestApplyPresence)' ./xenobot/modules` passed twice.
- `go test -tags testtools -race` on `./xenobot/i18n` and `./xenobot/utils/xenopersona`, and `go test ./xenobot/db/...`, all passed.
- `make check-translations`, `make check-docs` and `make test-shard-check` passed. `CGO_ENABLED=0 go build ./...` passed.
- `gocyclo` stays at 18 or below on the touched non-test files. `dupl -t 100` reports no clone groups. `staticcheck` reports nothing in the touched files; its remaining findings are in untouched files.
- `main.go` and `xenobot/modules/copy_settings.go` are untouched. There are no new drains, handler groups or Go dependencies, `len(settingsPages)` stays 31 and `settingsMainOwnerRows` stays 17. No locale file was edited.

**Pre-existing flake (not touched by these fixes):** one first-time run of the whole family, and a `-count=6` run, reported a data race in the test hook `chatMemoryLogHook.Fire` (`chat_memory_test.go:368`) against a ritual-worker log line, seen while `TestCommunityLogsCarryIDsOnly` ran. The hook has no lock. The racing line, `chatRitualProcessTask`'s debug log at `showsup_ritual.go:516`, predates these fixes. Two further full runs, and 8 repeats of that test alone, were clean.

**Left for later (out of scope):** the user-facing line "I keep only the month and day" does not mention the save time. I judged that acceptable (it says nothing about the date), but the owner may want the wording to follow.

---

_Fixed: 2026-12-08T22:15:00Z_
_Fixer: Claude (gsd-code-fixer)_
_Iteration: 1_
