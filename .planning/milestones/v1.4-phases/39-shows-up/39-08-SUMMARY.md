---
phase: 39-shows-up
plan: 08
subsystem: settings
tags: [settings, presence, gestures, media, typed-reply, locales]

requires:
  - phase: 39-shows-up
    provides: presence.AddMedia, DeleteMediaByID, ListMedia and MaxMedia (plan 39-03), the Gestures sub-page pa and settingsGesturesMediaList (plan 39-07)
provides:
  - Media screen of the Gestures sub-page (actions pe pd pz pn) with the typed add of part g on page pr
  - settingsPresenceTypedMedia door handler, settingsMediaAdd and settingsMediaDelete seams
  - Gestures sub-page eighth row [Manage stickers & GIFs] (page pr stays 8 rows)
  - 14 new settings_ locale keys in 8 languages
affects: [39-13]

actuals:
  tokens: 60000
  tasks: 1
  commits: 1
plan_head_before: dce786e29a71f24660b7e1b4535198c099453b47
plan_head_after: 69a8896

key-files:
  created:
    - xenobot/modules/settings_presence_media.go
    - xenobot/modules/settings_presence_media_test.go
  modified:
    - xenobot/modules/settings_presence_gestures.go
    - xenobot/modules/settings_presence_gestures_test.go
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
  - "Blocks T1, C1-C13, N1, L and D1-D3 applied verbatim, extracted from the plan text by script (not retyped)."
  - "Staff Group answer of the typed handler is common_callback_invalid_request, not staff_unset_not_staff (the plan's recorded departure from P39-20)."

requirements-completed: []

status: complete
---

# Phase 39 Plan 08: Media screen and typed add Summary

An admin with `can_change_info` keeps up to 10 regular stickers or GIFs on the private media screen of the Gestures sub-page, adds one per typed wait and removes one per tap, scoped to the group. One commit (69a8896).

## What was built

- `settings_presence_media.go`: the four page actions (`pe` open, `pd` Add, `pz` Cancel, `pn` delete), the pure screen and prompt renderers, the typed part `g` registered in `settingsTypedParts` and its door handler `settingsPresenceTypedMedia` (regular sticker or GIF only; wrong kind and duplicate keep the wait, a full list ends it, a failed save releases the claim), and the `settingsMediaAdd` / `settingsMediaDelete` seams over `presence.AddMedia` / `presence.DeleteMediaByID`.
- `settings_presence_gestures.go`: the action set copies the media actions; the sub-page draws the media row (8 rows).
- 14 locale keys in all 8 files; limits rows and full-width label rows in `settings_locale_test.go`; the four codes in `settings_phase33_test.go`; plan 39-07's own tests grew to the eighth row, the media screen and its prompt (C3-C8).
- AGENTS.md: D1 (Gestures sentence), D2 (media screen paragraph), D3 (test families).

## Deviations from Plan

None - plan executed exactly as written.

## Verification

- Red: modules command failed to build (`undefined: settingsActPresenceMedia`, `...MediaAdd`, `...MediaCancel`, `settingsPresencePartMedia`, `renderSettingsPresenceMedia`, `renderSettingsPresenceMediaPrompt`); i18n command failed in `TestSettingsLocaleKeys` (`uk: missing key settings_btn_pa_media_list`, `settings_pe_intro` and the rest, every language).
- Green: the ten named tests PASS (`TestSettingsGesturesMedia` 0.30 s, all 9 subtests PASS); `TestSettingsLocaleKeys` and `TestSettingsLabelLengths` PASS.
- `go test -tags testtools -race -count=1 -run 'SettingsPresence|Phase33Codes|Phase38Codes|SettingsRemember|SettingsSpeaking|ApplyPresence|SettingsGestures|Phase39Codes|SettingsStaffPrivacy|SettingsInput' ./xenobot/modules`: `ok ... 32.437s`.
- `go test -tags testtools -race -count=1 . ./xenobot/i18n`: `ok` both (i18n 98.057 s).
- `make check-translations`: all present; `make check-docs`: no drift; `gofmt -l` on the six Go files: nothing; `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- Mutations (each reverted, file diff empty afterwards): (a) mask sticker accepted failed `one_sticker_or_GIF_per_wait;_a_wrong_kind_and_a_duplicate_keep_the_wait`; (b) duplicate branch finishing the wait failed the same subtest; (c) Add drawn at a full list (`<=`) failed `a_full_list_hides_Add,_refuses_a_stale_Add_and_ends_a_wait_the_list_filled_meanwhile`; (d) Staff Group check weakened to `== settingsPresenceStaff` failed `a_Staff_Group_refuses_every_press_and_a_reply_it_cannot_tell_apart_from_one_ends_the_wait`.
- Gates: `settingsTypedPartKey(settingsPagePresence, settingsPresencePartMedia)` 1 in the media file, `settingsPresenceMediaActions()` 1 and `"settings_btn_pa_media_list"` 1 in the gestures file, `staff_unset_not_staff` 0, 14 matching keys in each of the 8 locale files, AGENTS.md `settingsPresenceTypedMedia` 1 and `TestSettingsGesturesMedia` 2; the commit touches no `settings_presence.go`, `settings_input_door.go`, `copy_settings.go`, `xenobot/db`, `main.go`, go.mod, go.sum or migrations.

## Commits

- `69a8896` feat(showsup): sticker and GIF list on the Gestures media screen

## Known Stubs

None.

## Threat Flags

None.

## Artifacts produced

Confirmed present: constants `settingsActPresenceMedia`, `settingsActPresenceMediaAdd`, `settingsActPresenceMediaCancel`, `settingsActPresenceMediaRemove`, `settingsPresencePartMedia`, `settingsMediaDeletePerRow`; seams `settingsMediaAdd`, `settingsMediaDelete`; functions `settingsPresenceMediaActions`, `renderSettingsPresenceMedia`, `renderSettingsPresenceMediaPrompt`, `settingsMediaCancelRow`, `settingsMediaRead`, `settingsMediaDraw`, `settingsPresenceRunMedia`, `settingsPresenceRunMediaAdd`, `settingsPresenceRunMediaCancel`, `settingsPresenceRunMediaRemove`, `settingsMediaItemOf`, `settingsPresenceTypedMedia`, `settingsMediaSendSaved`; typed part `pr|g`; test `TestSettingsGesturesMedia` with helpers `settingsMediaWorstItems`, `settingsMediaSticker`, `settingsMediaGIF`, `settingsMediaSay`, `settingsMediaStored`, `settingsMediaSeed`, `settingsMediaWait`, `settingsMediaWant`.

## Self-Check: PASSED
