---
phase: 39-shows-up
plan: 16
subsystem: presence
tags: [presence, stats, observability, locale]

requires:
  - phase: 39-shows-up
    provides: the translate (39-10), reminder (39-11, 39-12), banter (39-14) and ritual (39-15) counters
provides:
  - chatShowsUpStatsSection(tr) and showsUpStatsFallbackHeading (showsup_stats.go), appended by getStats after raidAIStatsSection() (P39-23)
  - locale key showsup_stats_heading in 8 files, with its showsUpLocaleLimits row {64, 72} and a place in showsUpPlainKeys
affects: [39-17]

actuals:
  tokens: 14000
  tasks: 1
  commits: 1
plan_head_before: 2f48f61
plan_head_after: 9747876a980fb5a398b84c7ee48e853298b444b9

key-files:
  created:
    - xenobot/modules/showsup_stats.go
    - xenobot/modules/showsup_stats_test.go
  modified:
    - xenobot/modules/devs.go
    - xenobot/i18n/showsup_locale_test.go
    - locales/en.yml, es.yml, fr.yml, hi.yml, id.yml, pt.yml, ru.yml, uk.yml
    - AGENTS.md

key-decisions:
  - "Blocks T1, T2, N1, C1, L and D1 to D3 were applied verbatim; every anchor occurred exactly once."

requirements-completed: []

status: complete
---

# Phase 39 Plan 16: Stats Summary

The developer /stats now carries a Shows Up section (17 counters of this replica: translate, reminders, stickers and GIFs, rituals, numbers only) right after the conversation section and before the web captcha's, under a heading in the developer's language (`showsup_stats_heading`, escaped, `Gestures:` fallback).

## Commit
- 9747876 feat(showsup): show the Shows Up counters in the developer /stats

## TDD
- Red: modules command failed to compile (`undefined: chatShowsUpStatsSection`, `undefined: showsUpStatsFallbackHeading`); i18n `TestShowsUpLocaleKeys` failed in all 8 language subtests.
- Green: both subtests of `TestShowsUpStats` pass.

## Verification (all PASS)
- `go test -tags testtools -race -count=1 -run '^(TestShowsUpStats|TestRaidAIStats|TestRaidAIStatsDevsOnly|TestDevStatsPropagatesSendAndEditErrors|TestDevChatInfoLeaveChatStatsAndTeamList|TestCaptchaWebStatsSection)$' -v ./xenobot/modules`: ok
- `go test -tags testtools -race -count=1 -run 'Stats|ShowsUp' ./xenobot/modules`: ok (7.0s)
- `go test -tags testtools -race -count=1 . ./xenobot/i18n`: ok (1.1s, 107s)
- `make check-translations`, `make check-docs`: ok; `golangci-lint run --new-from-rev=origin/main ./xenobot/...`: 0 issues; gofmt -l: nothing.

## Mutation checks (each reverted; file diffs against the originals empty)
- (a) section dropped from getStats: FAIL in the owner's /stats subtest.
- (b) banter sent/missed swapped: FAIL in the every-counter subtest.
- (c) section appended after the web captcha: FAIL in the owner's /stats subtest.
- (d) heading key renamed to showsup_stats_title: FAIL in the every-counter subtest.

## Deviations from Plan
None. No Ruling lines (all AGENTS.md anchors matched verbatim).

## Artifacts produced (grep-verified)
- `const showsUpStatsFallbackHeading = "Gestures:"` and `func chatShowsUpStatsSection(tr *i18n.Translator) string`: present in showsup_stats.go.
- devs.go holds `raidAIStatsSection() + chatShowsUpStatsSection(tr) + captchaWebStatsSection()` (count 1); chat_run.go untouched.
- `showsup_stats_heading` once in each of the 8 locale files; twice in showsup_locale_test.go (limits row, plain key).
- `func TestShowsUpStats(` with two subtests, build tag testtools. AGENTS.md: TestShowsUpStats 2, chatShowsUpStatsSection 2.

## Notes for 39-17
Counters are read, none added; no goroutine, drain, key or handler group.

## Self-Check: PASSED
