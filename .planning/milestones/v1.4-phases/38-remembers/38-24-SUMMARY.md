---
phase: 38-remembers
plan: 24
subsystem: settings-ui-locales
tags: [locales, settings, conversations, fit-test, gap-closure, WR-04]

requires:
  - phase: 38-remembers
    provides: presence reset and import keep lore and follow-ups in step (plan 38-23)
provides:
  - TestSettingsChatPageFitsEveryLocale renders every stored state under three server setups
  - shorter settings_chat_data_notice and settings_chat_memory_notice in fr, es, pt
affects: [38-REVIEW WR-04]

actuals:
  tokens: 14000
  tasks: 1
  commits: 1
plan_head_before: 503e93028555b28e280cefaf570fe47ca39037
plan_head_after: 1c373486d322e3f3cd5af07a916b10f5b92bce8b

key-files:
  created: []
  modified: [xenobot/modules/settings_chat_test.go, locales/fr.yml, locales/es.yml, locales/pt.yml, AGENTS.md]

key-decisions:
  - "Texts pasted exactly from the plan; only the two keys changed, only in fr, es, pt; no limit row of settingsLocaleLimits changed."

requirements-completed: []
status: complete
---

# Phase 38 Plan 24: The Conversations page fits its cap in French, Spanish and Portuguese (review WR-04) Summary

The owner's Conversations page now stays within 3800 UTF-16 units in every stored state and every server setup in all 8 languages; the French, Spanish and Portuguese disclosure texts were shortened by wording only.

## What was built

- Extended `TestSettingsChatPageFitsEveryLocale`: three providers x every Conversations/Message log/Memories mask x both audiences x every /judge destination, under three setups (all providers set up, stored provider missing, none set up), plus the On card; holds 3800 units, at most 8 rows, buttons of 1 to 40 code points. Featherless model value is the neutral `test-owner/test-model`.
- `settings_chat_data_notice` and `settings_chat_memory_notice` shortened in `locales/fr.yml`, `locales/es.yml`, `locales/pt.yml` (every disclosure fact kept; the French data notice restores "et événements").
- AGENTS.md: the sentence about the page's fit test now names every stored state and the three setups (same commit).

## Red then green

Red (before the locale edit) failed exactly as the plan predicted: all providers fr 3816; stored provider missing es 3915, fr 3958, pt 3858; none set up es 3894, fr 3938, pt 3833 (state `anthropic on=false log=false memories=false audience=1 judge=2`). Green after the edit: all three subtests pass.

## Measured worst-case page length (UTF-16 units, temporary `t.Logf`, removed before commit)

| locale | all set up | stored missing | none set up |
|---|---|---|---|
| fr | 3497 | 3639 | 3619 |
| es | 3503 | 3634 | 3613 |
| pt | 3438 | 3565 | 3540 |
| en | 3425 | 3547 | 3519 |
| uk | 3585 | 3707 | 3672 |
| ru | 3574 | 3692 | 3660 |
| id | 3628 | 3747 | 3715 |
| hi | 3317 | 3411 | 3397 |

All equal the plan's expected numbers. Margins to 3800 in the stored-missing worst case: fr 161, es 166, pt 235, en 253, uk 93, ru 108, id 53, hi 389. Reported to the owner, not changed: id, uk and ru are under the cap with under 150 units of margin.

## Deviations from Plan

None - plan executed exactly as written.

## Verification

- `go test -tags testtools -race -count=1 -run '^TestSettingsChatPageFitsEveryLocale$' ./xenobot/modules`: FAIL before the locale edit as listed, PASS after.
- `go test -tags testtools -race -count=1 -run '^(TestSettingsChatPageFitsEveryLocale|TestSettingsChatCallbackBytes|TestSettingsDriftChat|TestSettingsChatMemories|TestSettingsChatLog|TestSettingsChatJudge|TestSettingsChatAuthority)$' -v ./xenobot/modules`: PASS (all seven).
- `go test -tags testtools -race -count=1 -run '^(TestSettingsLocaleKeys|TestLocalePlaceholdersMatchOtherLanguages|TestLocaleStyle|TestChatKeyLiteralsExist|TestSettingsLabelLengths)$' ./xenobot/i18n`: PASS; full `go test -tags testtools -race -count=1 ./xenobot/i18n`: PASS (97 s); `go test -tags testtools -race -count=1 .`: PASS.
- `make check-translations`: all translations present; `make check-docs`: no drift.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`; `gofmt -l xenobot/modules/settings_chat_test.go`: empty.
- `{provider}` check: 1 1 1. Locale diff of the commit: 3 files, 6 insertions, 6 deletions; `xenobot/i18n` diff empty.

## Commits

- 1c37348 fix(remembers): the Conversations page fits its cap in French, Spanish and Portuguese

## Artifacts produced

- The extended `TestSettingsChatPageFitsEveryLocale` (contains "stored provider missing"): present.
- Shorter `settings_chat_data_notice` and `settings_chat_memory_notice` in fr, es, pt (fr contains "Envoyé au fournisseur ({provider}) pour chaque message adressé au bot"): present.

## Self-Check: PASSED
