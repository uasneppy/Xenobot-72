---
phase: 38-remembers
plan: 13
subsystem: settings
tags: [settings, presence, remembers, lore, followups, locales]

requires:
  - phase: 38-remembers
    provides: applyPresenceLoreEnabled / applyPresenceFollowupsEnabled and chatLoreClearChat (38-12), grouplore and followup repositories (38-03, 38-04), Lore and Follow-ups switches in chat_presence (38-02)
provides:
  - Remembers sub-page pm of the private Presence page (switches lo and fu, Clear lore card pq and pj), reached from a full-width row of the Personality page
  - 15 settings_* locale keys in 8 languages with limit rows
  - the Phase 38 sub-page paragraph and the new Personality row shape in AGENTS.md
affects: [later safeguard and end-to-end plans of phase 38]

actuals:
  tokens: 60000
  tasks: 2
  commits: 1
plan_head_before: 69bc3587cad7f663ccac9820e0b5f563db79f8bb
plan_head_after: 49c83b2

key-files:
  created:
    - xenobot/modules/settings_presence_remembers.go
    - xenobot/modules/settings_presence_remembers_test.go
  modified:
    - xenobot/modules/settings_presence.go
    - xenobot/modules/settings_presence_personality.go
    - xenobot/modules/settings_presence_personality_test.go
    - xenobot/modules/settings_presence_speaking_test.go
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
  - "The Remembers page reads the group lore and the follow-up count through two seams (settingsRemembersLoreRead, settingsRemembersFollowupCount) before every draw; a read error is the cannot-open edit, so a page never shows a count it could not read."
  - "A stale Clear ask or Yes with no lore stored draws the page and writes nothing (no card, no chatLoreClearChat call)."

requirements-completed: []
status: complete
---

# Phase 38 Plan 13: The Remembers sub-page Summary

**A private, owner-gated Remembers sub-page (pm) on the Personality page lets admins switch group lore and follow-ups, see both counts and clear the lore behind a two-tap card, with no new page, row budget or drain (one commit).** Requirement IDs SET-01, LORE-04, RET-02 and SAFE-01 are left unmarked by the orchestrator's bookkeeping override.

## What was built

- `settings_presence_remembers.go`: action codes `pm` (open, `settingsRightAdmin`), `pq` (Clear ask) and `pj` (Clear Yes, field `e`, expiry through `settingsCardNumber`/`settingsCardExpired`), all needing the private owner field `c` in step 1; controls `lo` and `fu` (`settingsRightChangeInfo`, `tg` only, `settingsEditSwitchValue`). Every run starts with `settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p)`.
- Enabling gates: lore through `settingsPresenceChatLocks` (Conversations then Message log: `settings_ps_need_owner`, `settings_ps_need_log`); follow-ups through the owner's Conversations then Memories (`settings_ps_need_owner`, `settings_pm_need_memories`); an unreadable owner switch is the cannot-open edit; a press of the stored value redraws without a write; Off and Clear always work. Writes go through `applyPresenceLoreEnabled` / `applyPresenceFollowupsEnabled`, Clear Yes through `chatLoreClearChat`.
- `renderSettingsPresenceRemembers` body order: intro, blank, lore line, follow-ups line, counts, the inactive note under the stated condition, blank, disclosure, blank, hint; keyboard `[1 1 2]`, `[1 1 1 2]` with lore stored (Clear), Back `a=pf`. `renderSettingsPresenceLoreClearCard` uses `settingsCardRowsTo` (Yes `a=pj` with `e`, No `a=pm`).
- `settings_presence.go`: the two merge functions also copy `settingsPresenceRemembersControls()` / `settingsPresenceRemembersActions()`. `settings_presence_personality.go`: one full-width `settings_btn_pf_remembers` row after Speaking up (the Personality page is now `[1 1 1 2 2 1 1 2]`).
- Locales: 15 keys in all 8 files (EN and UK verbatim from the Opus table, the six others translated; placeholders `{state}`, `{lore}`, `{followups}` identical). `settings_locale_test.go`: 15 `settingsLocaleLimits` rows, `settings_pm_need_memories` in `settingsAlertKeys`, `settings_btn_pm_lore` and `settings_btn_pm_followups` in `phase18Toggles`, `settings_btn_pf_remembers` and `settings_btn_pm_clear` in the full-width label list.
- AGENTS.md: the Phase 38 sub-page paragraph at the end of the Callbacks Presence bullet (after the Phase 36 Personality paragraph; the plan's "Phase 37 Speaking up paragraph" anchor does not exist there), and the stale Personality row shape `[1 1 1 2 2 2]` replaced by `[1 1 1 2 2 1 1 2]`; the Speaking up page's own `[1 1 1 2 2 2]` in the Handlers bullet is unchanged.

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^(TestSettingsRemember|TestPhase38Codes|TestSettingsPresencePersonalityOpens|TestSettingsSpeakingPageFitsEveryLocale|TestPhase37Codes)' ./xenobot/modules` failed to build (`undefined: settingsActPresenceRemembers`, `renderSettingsPresenceRemembers`, `settingsRemembersState`, `settingsPresenceControlLore`, ...).
- Green: `go test -tags testtools -race -count=1 -run '^(TestSettingsRemember|TestPhase38Codes|TestSettingsPresencePersonalityOpens|TestSettingsSpeakingPageFitsEveryLocale|TestPhase37Codes|TestSettingsSpeaking|TestPhase33Codes)' -v ./xenobot/modules` PASS for TestSettingsRemembers, TestSettingsRememberGates, TestSettingsRememberClear, TestSettingsRemembersForged, TestSettingsAuthorityRemembers, TestSettingsRemembersStaffGroup, TestSettingsRemembersCallbackBytes, TestSettingsRemembersPageFitsEveryLocale, TestPhase38Codes, TestSettingsPresencePersonalityOpens, TestSettingsSpeaking*, TestPhase37Codes, TestPhase33Codes.
- Wider: `-run '^(TestSettingsPresence|TestSettingsStaffPrivacy|TestSettingsControlActionAllowList|TestSettingsMain|TestSettingsPhase|TestSettingsGateAllDoors|TestChatMemory|TestPresence|TestShutdownEnds)' ./xenobot/modules` ok (46.7 s); `go test -tags testtools -race -count=1 .` ok; full `go test -tags testtools -race -count=1 ./xenobot/i18n` ok (97 s, includes `TestLocaleStyle`, `TestLocalePlaceholdersMatchOtherLanguages`, the limits and label tables).
- `make check-translations`: "All translations present". `make check-docs`: "No drift detected".
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.` (the first run reported one `ineffassign` on a dead initialiser; fixed).
- AGENTS.md greps: `settings_presence_remembers.go` 1, `[1 1 1 2 2 1 1 2]` 2 lines, `[1 1 1 2 2 2]` 1 line. `git diff --quiet` on `copy_settings.go`: unchanged.

## Commits

- `49c83b2` feat(remembers): the Remembers settings sub-page (Task 1 made no commit, per the plan's commit protocol)

## Deviations from Plan

- Set edits beyond the Opus list, as the plan's CORRECTIONS require: `TestSettingsSpeaking` Personality widths and the `settingsPhase33Codes` table (pm, pq, pj) were updated.
- The AGENTS.md anchor was the Phase 36 Personality paragraph, not a Phase 37 Speaking up paragraph (as the plan's anchor correction states).
- `settingsRemembersStoredLoreCount` (production helper) was named to avoid a clash with the test helper `settingsRemembersLoreItems`.
- Tests added beyond the listed behaviours: counts line rendered with the real English locale, stored-value presses write nothing, a failed write and a failed clear keep the stored state with the save-failed notice, turning lore on clears leftovers, turning lore and follow-ups off deletes their data.

## Known Stubs

None.

## Threat Flags

None: no new endpoint, auth path or schema; T-38-41 to T-38-45 are mitigated and tested (forged and group-menu presses refused in step 1 with zero lookups, writes need `can_change_info`, enabling gates, Staff Group refusal before any read, expiring Clear card, byte and length limits in 8 languages).

## Artifacts produced

`settings_presence_remembers.go`: codes `pm`, `pq`, `pj` (`settingsActPresenceRemembers`, `settingsActPresenceLoreClearAsk`, `settingsActPresenceLoreClearYes`), controls `lo`, `fu` (`settingsPresenceControlLore`, `settingsPresenceControlFollowups`), type `settingsRemembersState`, `renderSettingsPresenceRemembers`, `renderSettingsPresenceLoreClearCard`, `settingsPresenceRemembersActions`, `settingsPresenceRemembersControls`, seams `settingsRemembersLoreRead`, `settingsRemembersFollowupCount`; the 15 locale keys in 8 languages with `settingsLocaleLimits` rows; tests `TestSettingsRemembers`, `TestSettingsRememberGates`, `TestSettingsRememberClear`, `TestSettingsRemembersForged`, `TestSettingsAuthorityRemembers`, `TestSettingsRemembersStaffGroup`, `TestSettingsRemembersCallbackBytes`, `TestSettingsRemembersPageFitsEveryLocale`, `TestPhase38Codes` and toolkit `settingsRemembersMenu`; set edits in `TestSettingsPresencePersonalityOpens`, `TestSettingsSpeaking` and `settingsPhase33Codes`; AGENTS.md paragraph and row shape.

## Self-Check: PASSED
