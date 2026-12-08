---
phase: 47-feature-discoverability-birthdays-milestones-and-full-parity
plan: 02
subsystem: retention-and-backup
tags: [retention, forgetme, backup, presence, birthdays, milestones, welcome-back]

requires:
  - phase: 47-01
    provides: "presence community setters, ValidBirthdayHour, and the birthdays, milestones and memberactivity repositories with Delete, DeleteChat and DeleteChatTx"
provides:
  - "applyPresenceBirthdaysEnabled, applyPresenceBirthdayHour, applyPresenceMilestonesEnabled and applyPresenceWelcomeBackEnabled with presenceWrites fields and delete seams"
  - "chatForgetMemberAt and /forgetme delete the member's birthday and activity row of that group"
  - "BackupModulePresence exports and imports the three switches and a non-default birthday hour, never a row, and a reset or import erases the rows in step with the switches"
affects: [47-03 features command, 47-04 birthday command, 47-05 greeting cycle, 47-06 milestones and welcome-backs, 47-07 cb page, 47-08 closing plan and AGENTS.md]

actuals:
  tokens: 8300
  tasks: 2
  commits: 3

plan_head_before: 4fa2a5c8d847ba50a0207004b23ca7d2e2d8bc4a
plan_head_after: 6aad73e155f964eb84da8f0c343c34da491a814a
commits: 3

tech-stack:
  added: []
  patterns:
    - "A data switch is an applyPresenceDataSwitch call with a package-variable delete seam, so a test can make the wipe fail"
    - "A backup import reads the stored switch inside the import transaction and deletes a switch's rows when the import writes it off or turns it on from off"

key-files:
  created:
    - xenobot/modules/presence_community_apply_test.go
    - xenobot/db/backup/presence_community_test.go
  modified:
    - xenobot/modules/presence.go
    - xenobot/modules/chat_memory.go
    - xenobot/modules/chat.go
    - xenobot/modules/chat_forget_test.go
    - xenobot/modules/chat_memory_test.go
    - xenobot/db/backup/types.go
    - xenobot/db/backup/backup.go
    - xenobot/db/backup/testmain_test.go
    - xenobot/db/backup/roundtrip_test.go

key-decisions:
  - "Milestones owns the high-water row through the data-switch path in both directions, so a re-enabled switch baselines silently (P47-05)"
  - "chatForgetMemberStrict (the /memories Clear all) is left at its three deletes (P47-07)"
  - "The forget-marker condition of chatForgetMemberAt is not widened for birthdays or activity; the birthday cycle re-checks live membership and the marker (47-05)"

requirements-completed:
  - MIL-01
  - MIL-02
  - MIL-03

coverage:
  - id: D1
    description: "Birthdays, Milestones and Welcome-backs switches own their rows: On clears leftovers first and writes nothing when that fails, Off writes first then clears, another group is never touched; the birthday hour accepts 6..12 only"
    requirement: "MIL-01"
    verification:
      - kind: unit
        ref: "xenobot/modules/presence_community_apply_test.go#TestApplyPresenceCommunity"
        status: pass
    human_judgment: false
  - id: D2
    description: "A seen leave and /forgetme delete the member's birthday and activity row of that group only; a failed delete never blocks the goodbye and /forgetme answers failed when any of its five deletes fails"
    requirement: "MIL-03"
    verification:
      - kind: unit
        ref: "xenobot/modules/chat_forget_test.go#TestChatForgetMember"
        status: pass
      - kind: unit
        ref: "xenobot/modules/chat_memory_test.go#TestForgetMeCommand"
        status: pass
    human_judgment: false
  - id: D3
    description: "BackupModulePresence round-trips the three switches and a non-default hour with omitempty parity, normalises a bad hour to 9, never carries a row of the three tables, and a reset or import erases the rows in step with the switches"
    requirement: "MIL-02"
    verification:
      - kind: unit
        ref: "xenobot/db/backup/presence_community_test.go#TestBackupPresenceCommunity"
        status: pass
      - kind: unit
        ref: "xenobot/db/backup/presence_community_test.go#TestCommunityTablesStayOutOfBackup"
        status: pass
      - kind: integration
        ref: "xenobot/db/backup/roundtrip_test.go#TestAllModulesRoundTripEveryMeaningfulField (XENOBOT_TEST_DATABASE=true, PostgreSQL, ran, not skipped)"
        status: pass
    human_judgment: false

duration: 8min
completed: 2026-12-08
status: complete
---

# Phase 47 Plan 02: Retention and Backup Parity Summary

**Birthdays, Milestones and Welcome-backs now own and erase their rows (switch off, seen leave, /forgetme, Backup reset and import) before any feature writes to them, and their settings travel in BackupModulePresence while no personal or runtime row ever does.**

## Performance

- **Duration:** 8 min (2026-12-08T19:12:52Z to 19:20:26Z)
- **Tasks:** 2 (one tracer, one TDD)
- **Files:** 11 changed

## Accomplishments

- Tracer: four apply helpers (`applyPresenceBirthdaysEnabled`, `applyPresenceBirthdayHour`, `applyPresenceMilestonesEnabled`, `applyPresenceWelcomeBackEnabled`) with `presenceWrites` fields and the delete seams `chatBirthdaysDeleteChat`, `chatMilestonesDeleteChat`, `chatActivityDeleteChat`; `chatForgetMemberAt` and `forgetMe` extended through `chatBirthdaysDeleteMember` and `chatActivityDeleteMember`. Proven through the real leave path (chat_member update) and the real `/forgetme` command in the dispatcher, then the tracer verify command was re-run and passed (`Tracer verified end-to-end`).
- Backup parity: four `omitempty` fields in `PresencePortableBackup`, `exportPresenceData` omits the default hour, `importPresence` normalises the hour, `importCommunityData` keeps each switch's rows in step inside the import transaction, `clearPresence` deletes all three tables' rows.

## Task Commits

1. **Task 1 (tracer): apply helpers, forget hooks, /forgetme counting** - `fb1a5d9` (feat)
2. **Task 2 RED: backup parity tests** - `3f7eeee` (test)
3. **Task 2 GREEN: backup parity implementation** - `6aad73e` (feat)

## TDD notes

- RED (`3f7eeee`): the `PresencePortableBackup` fields were committed with the tests so the package compiles; `backup.go` was held at HEAD. `TestBackupPresenceCommunity` (import-in-step and reset subtests) and `TestCommunityTablesStayOutOfBackup` failed on assertions (rows `{1,1,1}` where `{0,0,0}` was planned; `birthdays_enabled` absent from the export). Semantic assessment: the target tests executed and failed on the planned behaviour rows, not on build, load or fixture faults. The machine classifier `gsd_run check tdd-red-evidence` was not run: the plan is `type: execute` with one `tdd="true"` task.
- GREEN (`6aad73e`): one assertion in the new test was a test bug (pretty-printed JSON spacing, `"birthday_hour": 11`) and was corrected in the same commit. No REFACTOR commit.

## Deviations from Plan

None - plan executed exactly as written. (The RED commit also carries the struct fields and the `testmain_test.go` and `roundtrip_test.go` edits so the tests compile and fail on assertions; this is the same stub approach as 47-01.)

## Verification run

- `go test -tags testtools -race -count=1 ./xenobot/db/backup` ok (SQLite).
- PostgreSQL: `XENOBOT_TEST_DATABASE=true go test -tags testtools -race -count=1 -v -run '^(TestBackupPresenceCommunity|TestCommunityTablesStayOutOfBackup|TestAllModulesRoundTripEveryMeaningfulField)$' ./xenobot/db/backup` all three PASS, none skipped (the testmain does not build a SQLite database when `db.DB` is already connected).
- `go test -tags testtools -race -count=1 -run '^(TestApplyPresenceCommunity|TestApplyPresenceShowsUp|TestApplyPresenceRemembers|TestChatForgetMember|TestForgetMeCommand|TestChatMemoryGuards)$' ./xenobot/modules` ok; the four new subtests (`a leave deletes the member's birthday and activity`, `a failed birthday delete is logged by IDs and the goodbye still goes`, `only a birthday`, `a failed birthday delete`) ran and passed under `-v`.
- `git diff --exit-code 4fa2a5c -- xenobot/modules/copy_settings.go main.go` exit 0; `CGO_ENABLED=0 go build ./...` ok; `go vet -tags testtools ./xenobot/db/backup ./xenobot/modules` clean; gofmt clean on every file this plan touched (it still lists unrelated pre-existing files).
- Acceptance greps: `applyPresence(...)` functions 4; `chatBirthdaysDeleteMember|chatActivityDeleteMember` in chat_memory.go 6, in chat.go 2; `chatForgetMemberStrict` makes 3 deletes; backup `omitempty` tags 4; `DeleteChatTx` calls in backup.go 6; `func importCommunityData` 1.
- Not run: `make test`, `golangci-lint`, the whole `xenobot/modules` package (per the environment instructions).

## Known Stubs

None.

## Threat Flags

None. No new endpoint, auth path or trust boundary beyond the plan's threat model (T-47-05 to T-47-08, all mitigated and covered by the tests above).

## For plan 47-08 (AGENTS.md, carried over verbatim)

AGENTS.md was not edited here (47-03 runs in the same wave). The rules this plan changes, for 47-08 to record:

- **Apply helpers:** `applyPresenceBirthdaysEnabled`, `applyPresenceMilestonesEnabled` and `applyPresenceWelcomeBackEnabled` go through `applyPresenceDataSwitch` (On deletes leftovers first and writes nothing on a failed delete, Off writes then deletes, a failed delete is `presenceSaveFailed`), with the delete seams `chatBirthdaysDeleteChat` (birthdays), `chatMilestonesDeleteChat` (the high-water row, so a re-enabled switch baselines silently) and `chatActivityDeleteChat` (activity rows). `applyPresenceBirthdayHour` accepts 6..12 (`presence.ValidBirthdayHour`), owns no data. None judges a person's rights; the `cb` page does (P47-08).
- **Forget hooks:** `chatForgetMemberAt` (a seen leave: `leftMember`, `cleanService`) also calls `chatBirthdaysDeleteMember` and `chatActivityDeleteMember` (both variables, `birthdays.Delete`, `memberactivity.DeleteMember`), each failure one Warn with chat and user IDs only, never blocking the goodbye. The forget-marker condition is unchanged. `/forgetme` (`forgetMe`) tries five deletes (notes, follow-ups, reminders, birthday, activity), answers `chat_forgetme_failed` when any fails and `chat_forgetme_done` when any removed something; its reply texts still say notes, follow-ups and reminders until 47-08 changes them. `chatForgetMemberStrict` (the `/memories` Clear all) is unchanged at three deletes (P47-07).
- **Backup:** `PresencePortableBackup` gains `birthdays_enabled`, `birthday_hour`, `milestones_enabled`, `welcome_back_enabled`, all `omitempty` (the hour only when valid and not 9). Import normalises the hour (0 or out of range reads 9) and `importCommunityData` deletes a switch's rows when the import writes it off or turns it on from off (read inside the import transaction); `clearPresence` deletes the group's rows of `chat_member_birthdays`, `chat_milestones` and `chat_member_activity`. No row of the three tables is ever exported or imported (`TestCommunityTablesStayOutOfBackup`). Tests: `TestApplyPresenceCommunity`, `TestBackupPresenceCommunity`, `TestCommunityTablesStayOutOfBackup`, new subtests of `TestChatForgetMember`, `TestForgetMeCommand` and `TestAllModulesRoundTripEveryMeaningfulField`.

## Self-Check: PASSED
