---
phase: 39-shows-up
plan: 07
subsystem: settings
tags: [settings, presence, gestures, locales]

requires:
  - phase: 39-shows-up
    provides: the six applyPresence* functions (plan 39-06), presence setters and reminder repository (39-01 to 39-05)
provides:
  - Gestures sub-page pa of the Presence page with six switch controls (tw rq hg mz rn rg)
  - settingsGesturesSwitches table, settingsGesturesMediaList seam, settingsGesturesInactive, renderSettingsPresenceGestures
  - Presence page archive row as two half-width cells (Archive, Gestures)
  - 21 new settings_ locale keys and the shortened settings_btn_pr_archive in 8 languages
affects: [39-08, 39-13]

actuals:
  tokens: 40000
  tasks: 1
  commits: 1
plan_head_before: 8f1e05a717a0005540a891dbe7bd9815ad66c018
plan_head_after: f88f5c0

key-files:
  created:
    - xenobot/modules/settings_presence_gestures.go
    - xenobot/modules/settings_presence_gestures_test.go
  modified:
    - xenobot/modules/settings_presence.go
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
  - "Blocks T1, N1, C1-C9, L and D1-D2 applied verbatim (extracted from the plan text by script, not retyped)."

requirements-completed: []

status: complete
---

# Phase 39 Plan 07: Gestures settings sub-page Summary

The private Gestures sub-page `pa` switches the six Shows Up features through their apply functions, gated on the owner's consents and the admin's `can_change_info`, with page `pr` still at 8 rows. One commit (f88f5c0).

## What was built

- `settings_presence_gestures.go`: the six controls driven from one table, the gates (translate needs Conversations then Message log, stickers/GIFs and both daily lines Conversations, highlight a linked archive, remind nothing), the inactive notes, the pure renderer and the Set/open handlers.
- `settings_presence.go`: merges the Gestures controls and action, and draws the archive row as `[Archive | Gestures]`.
- Eight locale files: 21 new keys plus the shortened archive label; `settings_locale_test.go` rows and list moves (C3-C7); `settings_phase33_test.go` gains `pa` and the six controls (C1, C2).
- AGENTS.md: Presence bullet sentence (D1) and test-families sentence (D2).

## Deviations from Plan

None - plan executed exactly as written.

## Verification

- Red: modules command failed to build (`undefined: settingsActPresenceGestures`, `undefined: settingsPresenceControlTranslate` and the other five controls); i18n command failed in `TestSettingsLocaleKeys` (`missing key settings_btn_pa_translate`, `settings_btn_pr_gestures` and the rest, every language).
- Green: the nine named tests PASS (`TestSettingsGesturesPageFitsEveryLocale` 0.53 s).
- `go test -tags testtools -race -count=1 -run 'SettingsPresence|Phase33Codes|Phase38Codes|SettingsRemember|SettingsSpeaking|ApplyPresence|SettingsGestures|Phase39Codes|SettingsStaffPrivacy' ./xenobot/modules`: `ok ... 38.778s`.
- `go test -tags testtools -race -count=1 . ./xenobot/i18n`: `ok` both (i18n 96.6 s).
- `make check-translations`: all present; `make check-docs`: no drift; `gofmt -l` on the five Go files: nothing; `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- Mutations (each reverted): (a) translate gate to Conv failed `TestSettingsGesturesGates/log_off,_archive_linked`; (b) archive gate disabled failed `.../conversations_off`; (c) same-value short cut disabled failed `.../a_press_of_the_stored_value_writes_nothing`.
- Gates: `settingsActPresenceGestures = "pa"` 1, merge calls 2, `"settings_btn_pr_gestures"` 1, 21 Gestures keys in each of the 8 locale files, AGENTS.md `settingsGesturesSwitches` 1 and `TestSettingsGesturesPageFitsEveryLocale` 2; the commit touches no `copy_settings.go`, `xenobot/db`, `main.go`, go.mod, go.sum or migrations.

## Commits

- `f88f5c0` feat(showsup): Gestures settings sub-page for the Shows Up switches

## Known Stubs

None.

## Threat Flags

None.

## Artifacts produced

Confirmed present: constants `settingsActPresenceGestures` and the six `settingsPresenceControl*`; `settingsGesturesMediaList`; types `settingsGesturesGate` (four constants), `settingsGesturesSwitch`, `settingsGesturesState`; functions `settingsGesturesSwitches`, `settingsPresenceGesturesActions`, `settingsPresenceGesturesControls`, `settingsGesturesInactive`, `renderSettingsPresenceGestures`, `settingsGesturesRow`, `settingsGesturesDraw`, `settingsPresenceRunGestures`, `settingsGesturesGateOpen`, `settingsPresenceSetGesture`; the eight tests and helpers `settingsGesturesMenu`, `settingsGesturesToggle`, `settingsGesturesLinkArchive`, `settingsGesturesAllOn`, `settingsGesturesCombos`.

## Self-Check: PASSED
