---
phase: 39-shows-up
plan: 17
subsystem: presence
tags: [presence, safety, logs, privacy, locale]

requires:
  - phase: 39-shows-up
    provides: the translate (39-10), reminder (39-11, 39-12), banter (39-14) and ritual (39-15) code and toolkits
provides:
  - TestShowsUpLogsCarryIDsOnly (4 subtests), TestShowsUpRequestIsMinimal (2 subtests), TestShowsUpTextsFitEveryLocale (showsup_safety_test.go)
  - helpers showsUpLogLines, showsUpWantLines and the showsUpSentinel* constants
affects: [39-18, 39-19]

actuals:
  tokens: 12000
  tasks: 1
  commits: 1
plan_head_before: 2f48f61
plan_head_after: 720b156

key-files:
  created:
    - xenobot/modules/showsup_safety_test.go
  modified:
    - AGENTS.md

key-decisions:
  - "The test file and the AGENTS.md edit were applied verbatim; the AGENTS.md anchor occurred exactly once. No production file was edited."

requirements-completed: []

status: complete
---

# Phase 39 Plan 17: Safety sweeps Summary

Three test sweeps prove that Shows Up failure logs carry chat IDs and error classes only, that the translate and ritual
requests of the three real adapters carry no identifier or key, and that the longest message of each feature fits 4096
UTF-16 units in all 8 languages.

## What was built

- `xenobot/modules/showsup_safety_test.go` (verbatim from the plan): `TestShowsUpLogsCarryIDsOnly` (translate, remind and
  its delivery, stickers and GIFs, rituals), `TestShowsUpRequestIsMinimal` (translate; rituals on all three providers) and
  `TestShowsUpTextsFitEveryLocale`.
- `AGENTS.md`: the Safety sentence appended after the `showsup_stats_heading` sentence of the "Phase 39 test families" bullet.

## Deviations from Plan

None. Every helper the test calls exists under the same name and signature (the file compiled and passed on the first
run); no Ruling was needed. The sweeps passed at once, as the plan states.

## Guard mutations (each alone, run with the three tests, each reverted with `git checkout`)

| # | File and change | Failed subtest | Result |
|---|-----------------|----------------|--------|
| a | `showsup_translate.go`: log `err` instead of `chatErrorClass(err)` in "the translation failed" | `TestShowsUpLogsCarryIDsOnly/translate` | FAIL as named |
| b | `showsup_remind.go`: log `err` in "the reminder is dropped" | `TestShowsUpLogsCarryIDsOnly/remind_and_its_delivery` | FAIL as named |
| c | `showsup_banter.go`: log `err` in "the answer in kind could not be sent" | `TestShowsUpLogsCarryIDsOnly/stickers_and_GIFs` | FAIL as named |
| d | `showsup_banter.go`: add `item.FileID` to the refused-item line | `TestShowsUpLogsCarryIDsOnly/stickers_and_GIFs` | FAIL as named |
| e | `showsup_ritual.go`: `"provider error " + err.Error()` | `TestShowsUpLogsCarryIDsOnly/rituals` | FAIL as named |
| f | `showsup_ritual.go`: log `err` in "the ritual line could not be sent" | `TestShowsUpLogsCarryIDsOnly/rituals` | FAIL as named |
| g | `showsup_translate.go`: append the user ID to `TranslateUser(task.text ...)` | `TestShowsUpRequestIsMinimal/translate` | FAIL as named |
| h | `showsup_ritual.go`: append the chat ID to the dynamic block's `Title` | `TestShowsUpRequestIsMinimal/rituals_on_all_three_providers` | FAIL as named |
| i | `showsup_remind.go`: `showsUpTitleRunes = 2100` | `TestShowsUpTextsFitEveryLocale` | FAIL as named |

Each mutation failed only its named test and subtest. Before the first mutation and after the last revert `git diff HEAD |
sha256sum` was `e3b0c442...b855` (empty diff) and `git status --short` listed only the new test file.

## Verification

- `go test -tags testtools -race -count=1 -run '^(TestShowsUpLogsCarryIDsOnly|TestShowsUpRequestIsMinimal|TestShowsUpTextsFitEveryLocale|TestChatProvidersRequest|TestRemembersLogsCarryIDsOnly|TestRemembersRequestIsMinimal)$' -v ./xenobot/modules`: PASS (all 4 + 2 subtests and the top-level tests).
- `go test -tags testtools -race -count=1 -run 'ShowsUp|LogsCarryIDsOnly|RequestIsMinimal|SettingsGestures' ./xenobot/modules`: PASS.
- `go test -tags testtools -race -count=1 -run '^(TestShowsUpLocaleKeys|TestSettingsLocaleKeys)$' ./xenobot/i18n`: PASS.
- `go test -tags testtools -race -count=1 .`: PASS.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`; `gofmt -l` on the test file: empty.
- Acceptance greps: `showsUpSentinel` 36 occurrences (>= 30), `test-owner/test-model` 1, `t.Skip`/`t.Parallel` outside comments 0, `TestShowsUpLogsCarryIDsOnly` and `TestShowsUpRequestIsMinimal` once each in AGENTS.md; the commit holds only `AGENTS.md` and `xenobot/modules/showsup_safety_test.go`.

## Commits

- 720b156 test(showsup): logs carry IDs only and requests carry no IDs

## Artifacts produced (grep-verified)

- `func TestShowsUpLogsCarryIDsOnly(` (4 subtests: translate, remind and its delivery, stickers and GIFs, rituals), `func TestShowsUpRequestIsMinimal(` (2 subtests), `func TestShowsUpTextsFitEveryLocale(`: present in `xenobot/modules/showsup_safety_test.go` (build tag `testtools`).
- `func showsUpLogLines(t *testing.T) *[]string`, `func showsUpWantLines(t *testing.T, lines []string, fragments ...string)` and the `showsUpSentinel*` constants (Text, Translation, Ritual, Title, Name, FileID, Unique, Error): present in the same file.

## Self-Check: PASSED
