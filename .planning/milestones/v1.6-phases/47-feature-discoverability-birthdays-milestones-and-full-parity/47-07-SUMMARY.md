---
phase: 47-feature-discoverability-birthdays-milestones-and-full-parity
plan: 07
subsystem: settings-presence
tags: [settings, presence, birthdays, milestones, welcome-backs, locales, factsheet]

requires:
  - phase: 47-01
    provides: "presence.ValidBirthdayHour, MinBirthdayHour, MaxBirthdayHour, DefaultBirthdayHour and the BirthdaysEnabled, BirthdayHour, MilestonesEnabled, WelcomeBackEnabled settings"
  - phase: 47-02
    provides: "applyPresenceBirthdaysEnabled, applyPresenceBirthdayHour, applyPresenceMilestonesEnabled, applyPresenceWelcomeBackEnabled and the delete seams"
  - phase: 47-06
    provides: "the milestone and welcome-back runtime the switches control"
provides:
  - "settingsActPresenceCommunity (cb): the private Community & Birthdays sub-page of pr, opened from a new full-width row of pc"
  - "controls bd, bh, ms, wb on page pr (settingsRightChangeInfo, no Owner gate), written through the four apply helpers"
  - "12 settings keys in 8 locales with limits and label-length rows, and the fact sheet entry Community & Birthdays"
  - "TestSettingsCommunity, TestSettingsCommunityForged, TestSettingsAuthorityCommunity, TestSettingsCommunityStaffGroup, TestSettingsCommunityCallbackBytes, TestSettingsCommunityPageFitsEveryLocale, TestPhase47Codes"
affects: [47-08 closing plan and AGENTS.md]

actuals:
  tokens: 13500
  tasks: 3
  commits: 3

plan_head_before: 791368f8c3a697b442ad8f2647c474c8872fae3f
plan_head_after: b58f8ddc94d994903324176185cd81343d44ba08

tech-stack:
  added: []
  patterns:
    - "A sub-page with several near-identical toggles routes them through one settingsPresenceCommunityToggle(current, apply) helper so the Set functions stay far under the dupl threshold"
    - "The page's one write path (settingsPresenceCommunitySet) refuses a group menu and a Staff Group before any read, reads fresh, writes nothing for the stored value and redraws from the apply result"

key-files:
  created:
    - xenobot/modules/settings_presence_community.go
    - xenobot/modules/settings_presence_community_test.go
  modified:
    - xenobot/modules/settings_presence.go
    - xenobot/modules/settings_presence_test.go
    - xenobot/modules/settings_phase33_test.go
    - xenobot/i18n/settings_locale_test.go
    - xenobot/utils/xenopersona/factsheet.go
    - locales/en.yml
    - locales/uk.yml
    - locales/es.yml
    - locales/fr.yml
    - locales/hi.yml
    - locales/id.yml
    - locales/pt.yml
    - locales/ru.yml

key-decisions:
  - "All 12 keys went into all 8 locales, with their limits rows, in the tracer commit (the same call as 47-05 and 47-06): a commit with a key in only some locales fails check-translations and the settings locale test"
  - "The birthday cell's limits row is {22, 26}, not the plan's {16, 20}: the ceiling counts the template with {state} as seven runes, while the 20-code-point half-cell rule is held on the rendered label (icon in place of {state}) by a new TestSettingsLabelLengths block"
  - "Milestones and Welcome-backs are full-width toggles whose label carries the state word (like the pc and Rituals toggles); only the Birthdays half cell carries the icon, as the plan says"
  - "Group-menu presses of bd, bh, ms and wb are refused by the Set function (after the live member check), not in step 1: a control's Validate sees only v, so the framework has no step-1 menu-kind check for controls; the cb action itself is refused in step 1 (private owner field)"

patterns-established:
  - "Phase 47 settings codes: cb is an action of pr; bd, bh, ms, wb are controls of pr"

requirements-completed:
  - MIL-01
  - MIL-02
  - MIL-03

coverage:
  - id: D1
    description: "pc has a last full-width row (pc is 8 rows) that opens cb; cb draws the intro, the three state lines, the stored-data notice and the hint in rows [2 1 1 2] with Back to pc and Close; opening pc and cb writes no row"
    requirement: "MIL-01"
    verification:
      - kind: integration
        ref: "xenobot/modules/settings_presence_community_test.go#TestSettingsCommunity"
        status: pass
      - kind: integration
        ref: "xenobot/modules/settings_presence_test.go#TestSettingsPresenceRoomCatchup"
        status: pass
    human_judgment: false
  - id: D2
    description: "bd, ms and wb toggle through applyPresenceBirthdaysEnabled, applyPresenceMilestonesEnabled and applyPresenceWelcomeBackEnabled; Off erases only that group's rows of that switch; a press of the stored value writes nothing; a failed write shows common_settings_save_failed; bh cycles 6..12 and wraps"
    requirement: "MIL-02"
    verification:
      - kind: integration
        ref: "xenobot/modules/settings_presence_community_test.go#TestSettingsCommunity"
        status: pass
    human_judgment: false
  - id: D3
    description: "Forged presses (bad hour, bad value, wrong core action, extra key, group menu cb) are refused in step 1 with zero getChatMember calls; a group menu's control press is refused before any read or write; an administrator without can_change_info or refused by the owner gate writes nothing; a Staff Group is refused before any read or write"
    requirement: "MIL-03"
    verification:
      - kind: integration
        ref: "xenobot/modules/settings_presence_community_test.go#TestSettingsCommunityForged"
        status: pass
      - kind: integration
        ref: "xenobot/modules/settings_presence_community_test.go#TestSettingsAuthorityCommunity"
        status: pass
      - kind: integration
        ref: "xenobot/modules/settings_presence_community_test.go#TestSettingsCommunityStaffGroup"
        status: pass
    human_judgment: false
  - id: D4
    description: "Every button of cb and pc is at most 64 bytes in every stored state; cb fits 3800 UTF-16 units with half cells at most 20 and full-width buttons at most 40 code points in all 8 languages; len(settingsPages) stays 31 and settingsMainOwnerRows 17"
    requirement: "MIL-03"
    verification:
      - kind: integration
        ref: "xenobot/modules/settings_presence_community_test.go#TestSettingsCommunityCallbackBytes"
        status: pass
      - kind: integration
        ref: "xenobot/modules/settings_presence_community_test.go#TestSettingsCommunityPageFitsEveryLocale"
        status: pass
      - kind: integration
        ref: "xenobot/modules/settings_presence_community_test.go#TestPhase47Codes"
        status: pass
      - kind: integration
        ref: "xenobot/modules/settings_phase33_test.go#TestPhase33Codes"
        status: pass
    human_judgment: false
  - id: D5
    description: "The 12 keys exist in 8 locales within their limits, the style guide holds for uk and en, and the fact sheet lists Community & Birthdays with the persona budget intact"
    requirement: "MIL-03"
    verification:
      - kind: unit
        ref: "xenobot/i18n#TestSettingsLocaleLimits"
        status: pass
      - kind: unit
        ref: "xenobot/i18n#TestSettingsLabelLengths"
        status: pass
      - kind: unit
        ref: "xenobot/i18n#TestLocaleStyle"
        status: pass
      - kind: unit
        ref: "xenobot/utils/xenopersona#TestEmpathyGearShift"
        status: pass
      - kind: integration
        ref: "xenobot/modules#TestXenopersonaFactSheetMatchesRegistry"
        status: pass
    human_judgment: false
---

# Phase 47 Plan 07: Community & Birthdays settings page Summary

**One private sub-page `cb` off Room & catch-up with the Birthdays switch and greeting hour, Milestones and Welcome-backs, a plain statement of what is stored, full 8-locale and length parity, and the fact sheet entry, with the page, row and owner-row counts the grid tests pin unchanged.**

## Performance

- **Duration:** about 50 min
- **Tasks:** 3 (the tracer, one test task, one parity task)
- **Files modified:** 15 (2 created)

## Accomplishments

- `pc` gains one full-width row (8 rows) that opens `cb`; `cb` draws `[2 1 1 2]`: the Birthdays cell and the hour stepper, then the Milestones and Welcome-backs toggles, then Back to `pc` and Close. Opening writes no row.
- `bd`, `ms` and `wb` write only through their apply helpers (Off erases that switch's rows and no other group's), `bh` steps 6, 7, ..., 12 and wraps to 6 through `applyPresenceBirthdayHour`; every write needs `can_change_info` on a fresh member record and no Owner Conversations switch (P47-08).
- The notice (P47-09) says what is stored: only the month and day a member saves with `/birthday`, per-member activity days (dates only, never text), one member count; leaving, `/forgetme` or turning a switch off deletes it. All 12 keys exist in en, uk, es, fr, hi, id, pt and ru.
- Fact sheet Presence settings now end with `Community & Birthdays`; the Ukrainian persona budget test still passes.

## Task Commits

1. **Task 1 (tracer): pc opens cb, Birthdays writes through the apply helper** - `ff05678` (feat)
2. **Task 2: every control, step-1 refusals, authority, Staff Group, bytes, pinned counts** - `67b4909` (test)
3. **Task 3: length and label-length parity, fact sheet** - `b58f8dd` (feat)

Tracer gate: the tracer's `<verify>` set (`TestSettingsCommunity`, `TestSettingsRituals`, `TestSettingsGestures`, `CGO_ENABLED=0 go build ./...`) passed before the expansion; `make check-translations` and `go test ./xenobot/i18n` were also green on that commit. "Tracer verified end-to-end, expanding".

## Verification Run

- `go test -tags testtools -race -count=1 -run '^(TestSettingsCommunity|TestSettingsCommunityForged|TestSettingsAuthorityCommunity|TestSettingsCommunityStaffGroup|TestSettingsCommunityCallbackBytes|TestSettingsCommunityPageFitsEveryLocale|TestPhase47Codes|TestPhase33Codes|TestSettingsPresenceRoomCatchup|TestXenopersonaFactSheetMatchesRegistry|TestSettingsRituals|TestSettingsGestures|TestSettingsMain.*|TestSettingsStaffPrivacy|TestPhase45RitualsCodes|TestSettingsControlActionAllowList)$' ./xenobot/modules`: ok.
- `make check-translations`: all present. `go test -tags testtools -race -count=1 ./xenobot/i18n ./xenobot/utils/xenopersona`: ok (includes `TestLocaleStyle`, `TestEmpathyGearShift`, the settings limits and label-length tests).
- `git diff --exit-code main.go xenobot/modules/copy_settings.go`: clean. `CGO_ENABLED=0 go build ./...`: ok. `go vet -tags testtools ./xenobot/modules`: clean.
- Lint stand-ins: `dupl -t 100` on the new file 0 clone groups; `gocyclo -over 19` on `settings_presence_community.go` and `settings_presence.go` nothing; `staticcheck -checks all,-ST1000,-ST1003 ./xenobot/modules/` nothing on the touched files; gofmt clean on every file this plan touched.
- Acceptance greps: `settingsActPresenceCommunity = "cb"` 1; `settingsPresenceCommunity(Controls|Actions)()` in `settings_presence.go` 2; `settings_btn_pc_community` in `settings_presence.go` 1; the 12 keys in each of the 8 locale files; `settingsActPresenceCommunity, settingsPagePresence` in `settings_phase33_test.go` 1; `len(pcKB) != 8` 1; `"settings_cb_notice"` in the limits table 1; `"Community & Birthdays"` in `factsheet.go` 1.
- Not run: `make test`, `golangci-lint`, the whole `xenobot/modules` package (per the environment instructions).

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] Keys in all 8 locales and the limits rows written in Task 1**
- **Found during:** Task 1
- **Issue:** The plan lists the 6 other locales and the limits rows under Task 3, but `make check-translations` and the settings locale test fail on a commit that adds a key to only some locales or without a limits row.
- **Fix:** All 12 keys, in all 8 locales, with their limits rows, went into the tracer commit; Task 3 holds the label-length rows, the page-length proof and the fact sheet.
- **Commit:** `ff05678`

**2. [Rule 1 - Bug] Birthday cell limits row {22, 26} instead of {16, 20}**
- **Found during:** Task 1
- **Issue:** The limits table counts template runes with `{state}` as seven characters; "🎂 Birthdays: {state}" is 20 runes, so the plan's {16, 20} could never hold, although the rendered half cell (icon in place of `{state}`) is 16.
- **Fix:** The row is {22, 26} and the real 20-code-point rule is enforced on the rendered label in a new `TestSettingsLabelLengths` block (both icons, every language), as for the other half cells.
- **Files modified:** `xenobot/i18n/settings_locale_test.go`
- **Commits:** `ff05678`, `b58f8dd`

**3. [Rule 1 - Bug] Group-menu control presses are refused after the member check, not in step 1**
- **Found during:** Task 2
- **Issue:** The plan says every cb press from a group menu is refused in step 1 with no `getChatMember`. A control's `Validate` sees only `v`, so for `bd`, `bh`, `ms` and `wb` the framework has no step-1 menu-kind check (the same is true of every other presence control); `settingsPresenceGroupRefused` in the Set function refuses it after the live member check and before any read or write. The `cb` action itself is refused in step 1.
- **Fix:** `TestSettingsCommunityForged` asserts zero lookups for the `cb` action and every bad-value, wrong-action and extra-key form, and for a group-menu `bd` press asserts the invalid-request alert and zero rows written.
- **Commit:** `67b4909`

**Total deviations:** 3 (1 blocking, 2 plan-vs-code facts). **Impact:** none on scope or on the security posture (no write is reachable from a group menu).

## Issues Encountered

None beyond the deviations above. Commit `791368f` (the orchestrator's complexity fix for `communityActivityWatch`) landed on the branch while this plan ran; it is not part of this plan, and `plan_head_before` is the head just after it.

## Known Stubs

None.

## Threat Flags

None. No new endpoint, auth path or trust boundary beyond the plan's threat model (T-47-25 to T-47-27, covered by `TestSettingsCommunityForged`, `TestSettingsAuthorityCommunity`, `TestSettingsCommunityStaffGroup` and the Off cases of `TestSettingsCommunity`).

## For plan 47-08 (AGENTS.md, carried over verbatim)

AGENTS.md was not edited here. The facts and rules 47-08 must record:

- **The page:** Community & Birthdays (`settings_presence_community.go`, sub-page `cb` of page `pr`, action `settingsActPresenceCommunity`) is reached from one new full-width row (`settings_btn_pc_community`, `a=cb`) that is the last row before the navigation row of Room & catch-up `pc`, so `pc` is now 8 rows; `pr` stays 8 rows, `len(settingsPages) == 31` and `settingsMainOwnerRows == 17` are unchanged. `cb` is private-only (`private` Validate requires the owner field `c`; a group menu's `cb` press is refused in step 1), `settingsRightAdmin` to open, hidden in a Staff Group (`settingsPresenceStaffGate`, fail closed, before any read or write) and makes no Owner Conversations check: nothing on it sends member text to a provider (P47-08).
- **Controls and rights:** `bd` Birthdays, `ms` Milestones and `wb` Welcome-backs are `tg` only (`settingsEditSwitchValue`, `v` exactly 0 or 1); `bh` is `st` only (`settingsPresenceValidBirthdayHour`: a canonical base-10 hour of 6..12, so `5`, `13`, `09`, `006`, `-1`, `x` are invalid before any I/O). All four declare `settingsRightChangeInfo`, judged on the press's fresh member record plus the owner gate. They write only through `applyPresenceBirthdaysEnabled`, `applyPresenceBirthdayHour`, `applyPresenceMilestonesEnabled` and `applyPresenceWelcomeBackEnabled` (Off deletes that switch's rows, a failed delete is `common_settings_save_failed`); a press of the stored value writes nothing. The four control Set functions share `settingsPresenceCommunitySet` and `settingsPresenceCommunityToggle`; a group menu's control press is refused by the Set function after the live member check (a control has no step-1 menu-kind check), before any read or write.
- **Rows and shape:** `cb` rows `[2 1 1 2]`: half-width Birthdays cell (`settings_btn_cb_birthdays`, state icon) and hour stepper (`settings_btn_cb_birthday_hour`, `a=st t=bh v=<next hour>`, 12 wraps to 6, an invalid stored hour reads 9), full-width Milestones and Welcome-backs toggles (state word), then Back (`a=pc`) and Close. The body is `settings_cb_intro`, the three state lines, `settings_cb_notice` (what is stored, P47-09) and `settings_cb_hint`. Opening writes no row. Every button is at most 64 bytes.
- **The 12 settings keys:** `settings_cb_title`, `settings_cb_intro`, `settings_cb_birthdays_line`, `settings_cb_milestones_line`, `settings_cb_welcomeback_line`, `settings_cb_notice`, `settings_cb_hint`, `settings_btn_cb_birthdays`, `settings_btn_cb_birthday_hour`, `settings_btn_cb_milestones`, `settings_btn_cb_welcomeback`, `settings_btn_pc_community`, each a row of `settingsLocaleLimits` (the birthday cell {22, 26}, held to 20 rendered code points in `TestSettingsLabelLengths`); the Milestones and Welcome-backs toggles are in the full-width toggle list and `settings_btn_pc_community` in the full-width label list.
- **Fact sheet:** the Presence entry's `Settings` in `xenobot/utils/xenopersona/factsheet.go` ends with `"Community & Birthdays"`; the persona budget tests still pass.
- **Tests:** `TestSettingsCommunity` (opens, Birthdays, hour stepper, Milestones and Welcome-backs erase only their own group's rows), `TestSettingsCommunityForged`, `TestSettingsAuthorityCommunity` (no `can_change_info`, owner gate, no Owner Conversations need), `TestSettingsCommunityStaffGroup`, `TestSettingsCommunityCallbackBytes`, `TestSettingsCommunityPageFitsEveryLocale` (8 languages, every switch mask, hours 6 and 12, 3800 units) and `TestPhase47Codes` in `settings_presence_community_test.go`; `settingsPhase33Codes()` and the `TestPhase33Codes` control list now include `cb`, `bd`, `bh`, `ms`, `wb`; `TestSettingsPresenceRoomCatchup` expects `pc` at 8 rows with the `a=cb` button. The toolkit is `settingsCommunityMenu`, which reuses `communitySwitchTable()` from `presence_community_apply_test.go`.
- **Page code lists:** page `pr` action codes now also include `cb`; page `pr` control codes in use now also include `bd`, `bh`, `ms`, `wb` (the Blacklist page's action `bd` and the Locks page's control `ms` live on other pages and do not collide).

## Self-Check: PASSED

- Created files exist: `xenobot/modules/settings_presence_community.go`, `xenobot/modules/settings_presence_community_test.go`.
- Commits `ff05678`, `67b4909`, `b58f8dd` are ancestors of HEAD.
- Every task's `<automated>` verify and acceptance criteria were re-run after the last code commit (see Verification Run).
