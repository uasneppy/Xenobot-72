---
phase: 38-remembers
plan: 15
subsystem: settings
tags: [settings, locales, disclosure, lore, follow-ups, consent]

requires:
  - phase: 38-remembers
    provides: the Remembers sub-page and the lore list (38-13, 38-14), the memory notice of Phase 36
provides:
  - owner disclosure of group lore (provider receives the newest logged messages a few times a day) in settings_chat_data_notice, 8 languages
  - owner disclosure of follow-ups, deletion on leave and the 180 day expiry in settings_chat_memory_notice, 8 languages
  - the English typo "bot, A tone" fixed
affects: [later safeguard and end-to-end plans of phase 38]

actuals:
  tokens: 14000
  tasks: 2
  commits: 1
plan_head_before: cde37c0
plan_head_after: 17de565b7010de0f6947ff697d95afd758bdfe75

key-files:
  modified:
    - locales/en.yml
    - locales/es.yml
    - locales/fr.yml
    - locales/hi.yml
    - locales/id.yml
    - locales/pt.yml
    - locales/ru.yml
    - locales/uk.yml
    - xenobot/i18n/settings_locale_test.go

key-decisions:
  - "Spanish and French additions were shortened (the plan's own shortening rule) because the Conversations page exceeded 3800 UTF-16 units; the cap was not raised."

requirements-completed: []
status: complete
---

# Phase 38 Plan 15: Owner disclosure on the Conversations page Summary

**The owner's Conversations page now tells, in all 8 languages, that group lore sends the newest logged messages (first names and text) to the provider a few times a day, that follow-ups exist, and that a member's notes and follow-ups go when they leave and unused notes expire after 180 days.** Requirement IDs SAFE-01 and RET-01 are left unmarked by the orchestrator's bookkeeping override.

## What was built

- `settings_chat_data_notice` gained the lore sentence; the English typo `bot, A tone` became `bot. A tone` (only English had it).
- `settings_chat_memory_notice` gained the follow-up, deletion-on-leave and 180 day sentences.
- EN and UK are the plan's verbatim texts; es, fr, hi, id, pt, ru translated, no placeholder changed.
- `settingsLocaleLimits` rows raised to `{1400, 1620}` and `{800, 900}`.

## Verification

- Red: with the old limit rows, `go test -tags testtools -race -count=1 ./xenobot/i18n` failed (`ru: settings_chat_memory_notice has 788 characters, ceiling 564`).
- Green: `go test -tags testtools -race -count=1 ./xenobot/i18n` ok (100 s); `-run '^(TestSettingsChatPageFitsEveryLocale|TestSettingsChatCallbackBytes|TestSettingsDriftChat|TestSettingsChatMemories)$' -v ./xenobot/modules`: all four PASS.
- Wider: `go test -tags testtools -race -count=1 .` ok.
- `make check-translations`: "All translations present". `make check-docs`: "No drift detected".
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- Acceptance greps: `bot, A tone` 0, `expire after 180 days` 1, `If the admins turn on group lore` 1 in en.yml; both limit rows present; 8 locale files changed. `go.mod`/`go.sum` and `copy_settings.go` untouched.

## Commits

- `17de565` feat(remembers): disclose lore and follow-ups on the Conversations page (Task 1 made no commit, per the plan's commit protocol)

## Deviations from Plan

**1. [Rule 1 - Page cap] Shortened the Spanish and French additions.**
- **Found during:** Task 1, `TestSettingsChatPageFitsEveryLocale` (es 3864, fr 3988 units with the first translations).
- **Fix:** the plan's rule ("shorten the new sentences in the failing language; never raise 3800"). The texts keep every disclosed fact (lore data sent, follow-ups, deleted on leave, 180 day expiry); the 3800 cap and the plan's EN/UK texts are unchanged.
- **Files modified:** locales/es.yml, locales/fr.yml
- **Commit:** 17de565

## Known Stubs

None.

## Threat Flags

None. T-38-49 (consent sentences in 8 languages) and T-38-50 (page within 3800 units) are mitigated and tested.

## Artifacts produced

Extended `settings_chat_data_notice` and `settings_chat_memory_notice` in 8 locale files (EN contains "If the admins turn on group lore"); `settingsLocaleLimits` rows `{1400, 1620}` and `{800, 900}`.

## Self-Check: PASSED

Files changed and commit 17de565 exist and is an ancestor of HEAD; subject and both trailers verified.
