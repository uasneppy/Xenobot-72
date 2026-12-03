---
phase: 38-remembers
plan: 14
subsystem: settings
tags: [settings, presence, remembers, lore, read-only, locales]

requires:
  - phase: 38-remembers
    provides: the Remembers sub-page pm, settingsRemembersLoreRead and the Clear lore card (38-13), the grouplore repository (38-03)
provides:
  - action pl, the read-only lore list under Clear on the Remembers sub-page (owner decision P38-07, droppable by reverting its one commit)
  - settings_btn_pm_view and settings_pm_view_intro in 8 languages with limit rows
  - the pl sentence and the row shape [1 1 1 1 2] in AGENTS.md
affects: [later safeguard and end-to-end plans of phase 38]

actuals:
  tokens: 40000
  tasks: 2
  commits: 1
plan_head_before: 6285da9ded985e4215ef21e1b98291cfd8a05b53
plan_head_after: f0d8f801a09835f4438970f68b52f099508fb8ba

key-files:
  created:
    - xenobot/modules/settings_presence_remembers_view_test.go
  modified:
    - xenobot/modules/settings_presence_remembers.go
    - xenobot/modules/settings_presence_remembers_test.go
    - xenobot/modules/settings_phase33_test.go
    - xenobot/i18n/settings_locale_test.go
    - locales/en.yml
    - locales/es.yml
    - locales/fr.yml
    - locales/hi.yml
    - locales/id.yml
    - locales/pt.yml
    - locales/ru.yml
    - locales/uk.yml
    - AGENTS.md

key-decisions:
  - "The view draws items numbered by their global position (N. text), cut at 100 runes with an ellipsis and only then HTML-escaped; the page line shows only with more than one page, as on the list pages."
  - "A stale pl press with no lore stored draws the Remembers sub-page and writes nothing, like the stale Clear ask."

requirements-completed: []
status: complete
---

# Phase 38 Plan 14: Read-only lore list Summary

**Admins can open a read-only, paged, escaped list of the group's lore from a `[📜 Show lore]` row under Clear on the Remembers sub-page, as one separately revertible commit (P38-07).** Requirement IDs LORE-04 and SET-01 are left unmarked by the orchestrator's bookkeeping override.

## What was built

- `settings_presence_remembers.go`: action `pl` (`settingsActPresenceLoreView`; field `v` required through `settingsParseNumber(v, 1)`, the private owner field `c`, `settingsRightAdmin`, so an administrator without `can_change_info` can read it), constants `settingsLoreViewPerPage` (6) and `settingsLoreViewItemRunes` (100), pure `renderSettingsPresenceLoreView(v, items, page)` (page clamped to 1..pages, items cut then escaped, `staff_panel_prev`/`staff_panel_next` with `{"a":"pl","v":n}`, `staff_panel_page`, Back `a=pm`, Close) and `settingsPresenceRunLoreView` (Staff Group and group-menu refusals first, one fresh lore read, a read error is the cannot-open edit, no lore draws the sub-page). The sub-page draws one `[📜 Show lore]` row (`settings_btn_pm_view`, `a=pl v=1`) under Clear only while lore holds items, so the rows are `[1 1 1 1 2]` (`[1 1 2]` with none). The view writes nothing.
- Locales: `settings_btn_pm_view` and `settings_pm_view_intro` in all 8 files (EN and UK verbatim from the plan, six translated), limit rows `{20, 28}` and `{40, 56}`, the button added to the full-width label list.
- AGENTS.md: the Phase 38 sub-page paragraph now names `pl`, its field and rights, the 6-per-page and 100-rune rules, the clamp, the stale-press behaviour and the row shape `[1 1 1 1 2]`.

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^(TestSettingsRemembersLoreView|TestSettingsRemembersLoreViewFits|TestPhase38ViewCode)$' ./xenobot/modules` failed to build (`undefined: settingsActPresenceLoreView`, `settingsLoreViewItemRunes`).
- Green: the same pattern plus `TestPhase33Codes|TestSettingsRemember|TestPhase38Codes` with `-v`: PASS for TestSettingsRemembersLoreView (5 subtests), TestSettingsRemembersLoreViewFits, TestPhase38ViewCode, TestPhase33Codes, TestPhase38Codes and every TestSettingsRemember* of 38-13.
- Wider: `-run '^(TestSettingsPresence|TestSettingsPersonality|TestSettingsStaffPrivacy|TestPhase3|TestSettingsMain|TestSettingsSpeaking)' ./xenobot/modules` ok (34.7 s); `go test -tags testtools -race -count=1 ./xenobot/i18n` ok (98.8 s); `go test -tags testtools -race -count=1 .` ok.
- `make check-translations`: "All translations present". `make check-docs`: "No drift detected".
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- `git diff` of `copy_settings.go` and `go.mod`/`go.sum`: unchanged.

## Commits

- `f0d8f80` feat(remembers): admins can read the group's lore (Task 1 made no commit, per the plan's commit protocol)

## Deviations from Plan

**1. [Rule 1 - Test conflict] Edited one assertion of 38-13's `TestSettingsRemembers`.**
- **Found during:** Task 1 green run.
- **Issue:** the plan says 38-13's tests need no edit, but the subtest "lore stored adds the Clear row" asserted the row widths `[1 1 1 2]` with lore stored. The plan's own binding requirement (and the design, line 340) makes that shape `[1 1 1 1 2]` once the Show lore row exists, so the old expectation is superseded by this plan, not weakened.
- **Fix:** the expected widths, the subtest name and the test's doc comment now say `[1 1 1 1 2]` (Clear plus Show lore); nothing else in that file changed. The edit sits in this plan's single commit, so reverting it restores the old test with the old behaviour.
- **Files modified:** `xenobot/modules/settings_presence_remembers_test.go`
- **Commit:** f0d8f80

**2. [Plan CORRECTION] `settingsPhase33Codes()` got the `pl` row** (`{settingsActPresenceLoreView, settingsPagePresence, []string{"v", "1"}}`) as the plan instructs.

**3. Added beyond the listed behaviours:** a stale press with no lore (draws the sub-page), a missing `v`, an extra key and `v` values `""`, `-1`, `10`, `1.0` refused in step 1, and Clear directly above the view row asserted in the row test.

## Known Stubs

None.

## Threat Flags

None: no new endpoint or schema. T-38-46 (cut then escape, 20 items of 160 `&` within 3800 units in 8 languages), T-38-47 (private owner field in step 1, zero `getChatMember` from a group menu, read-only) and T-38-48 (one digit, clamped, `v=ab` refused) are mitigated and tested.

## Artifacts produced

`settings_presence_remembers.go`: `settingsActPresenceLoreView` (`pl`), `settingsLoreViewPerPage` (6), `settingsLoreViewItemRunes` (100), `renderSettingsPresenceLoreView`; locale keys `settings_btn_pm_view`, `settings_pm_view_intro` (8 languages) with limits rows; tests `TestSettingsRemembersLoreView`, `TestSettingsRemembersLoreViewFits`, `TestPhase38ViewCode` in `settings_presence_remembers_view_test.go`; the `settingsPhase33Codes` row for `pl`; AGENTS.md sentence with `pl` and `[1 1 1 1 2]`.

## Self-Check: PASSED

All files and symbols above exist; commit f0d8f80 is an ancestor of HEAD; subject and both trailers verified.
