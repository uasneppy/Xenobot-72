---
phase: 39-shows-up
plan: 19
subsystem: docs
tags: [help, locales, generated-docs, agents-md, presence, forgetme]

requires:
  - phase: 39-shows-up
    provides: every Shows Up production file, locale key and AGENTS.md part of plans 39-01 to 39-18
provides:
  - TestShowsUpHelpTexts and showsUpForgetMeWords in xenobot/i18n/showsup_help_test.go
  - Gestures line of presence_help_msg and reworded /forgetme line of chat_help_msg in 8 locales
  - regenerated Chat and Presence command pages
  - AGENTS.md roll-up (reaction route at group 0, banter mark and seen note at group 13, Phase 39 Redis keys, help test)
affects: []

actuals:
  tokens: 14000
  tasks: 2
  commits: 2
plan_head_before: ea58845
plan_head_after: b187751

key-files:
  created:
    - xenobot/i18n/showsup_help_test.go
  modified:
    - locales/en.yml
    - locales/es.yml
    - locales/fr.yml
    - locales/hi.yml
    - locales/id.yml
    - locales/pt.yml
    - locales/ru.yml
    - locales/uk.yml
    - docs/src/content/docs/commands/chat/index.md
    - docs/src/content/docs/commands/presence/index.md
    - AGENTS.md

key-decisions:
  - "All 16 locale anchors, the 2 docs anchors and the 4 AGENTS.md anchors occurred exactly once in the real tree; no ruling was needed. The Makefile precondition (3 PostgreSQL test names and ./xenobot/db/reminder) held, and the Makefile is untouched."

requirements-completed: []

status: complete
---

# Phase 39 Plan 19: Docs and rules roll-up Summary

The Presence help now tells members what the three reaction commands do (🫡 is a private reminder, removing it cancels it), the
/forgetme help names notes, follow-ups and reminders in all 8 languages, and AGENTS.md carries the Phase 39 handler, key and
test facts that no earlier plan wrote.

## What was built

- Task 1: `xenobot/i18n/showsup_help_test.go` (verbatim): `TestShowsUpHelpTexts` and `showsUpForgetMeWords`. RED first: 48
  `does not name` failures (six per language). The 16 locale edits (D1 to D16) were applied by an exact-match replace script
  (each `old_string` asserted to occur exactly once, `\n` kept as backslash-n), equivalent to the Edit tool on these very long
  single-line YAML values. `make generate-docs` changed exactly `commands/chat/index.md` and `commands/presence/index.md`, with a
  diff equal to D17 and D18; a second run changed nothing. D19 (the help-test sentence in the Testing bullet of AGENTS.md).
- Task 2: D20 to D22 in AGENTS.md (reaction route at handler group 0, answer-in-kind mark and `showsUpSeenWatch` at group 13, the
  Phase 39 Redis keys bullet in the Data section). Makefile checked, not edited.

## Deviations from Plan

None. Only difference of method: the locale edits were made through a scratch script (kept in the scratchpad, not in the tree)
instead of 16 Edit calls, with the same exactly-once assertion.

## Verification

- RED: `go test -tags testtools -race -count=1 -run '^TestShowsUpHelpTexts$' ./xenobot/i18n`: FAIL, 48 `does not name` lines.
- `go test -tags testtools -race -count=1 -run '^(TestShowsUpHelpTexts|TestChatHelpFitsOneMessage|TestChatHelpIncludesToys|TestHelpPagesKeepTheirCommands|TestLocaleStyle|TestLocalePlaceholdersMatchOtherLanguages|TestShowsUpLocaleKeys|TestSettingsLocaleKeys)$' -v ./xenobot/i18n`: PASS (8 tests, 39.8 s).
- `go test -tags testtools -race -count=1 ./xenobot/i18n` (whole package): `ok` (108 s).
- `go test -tags testtools -race -count=1 -run '^(TestHelpModuleNamesExist|TestForgetMeCommand|TestShowsUpEndToEnd)$' ./xenobot/modules`: `ok`.
- `go test -tags testtools -race -count=1 .`: `ok` (run before each commit).
- `make generate-docs` (twice; second changes nothing), `make check-translations`, `make check-docs`: pass.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`; `gofmt -l` on the test file: empty.

## Commits

- f34c68f fix(showsup): the help names the reaction commands and what /forgetme deletes
- b187751 docs(agents): roll up the Phase 39 handler groups and Redis keys

## Artifacts produced (grep-verified)

- `func TestShowsUpHelpTexts(` and `showsUpForgetMeWords = ` present once in `xenobot/i18n/showsup_help_test.go`.
- `grep -c '^presence_help_msg: .*🫡' locales/*.yml` is 1 in all 8 files; `On the Gestures page of /settings` once in `locales/en.yml`;
  the old /forgetme line is gone from `locales/en.yml` and the chat page; both generated pages carry the new text.
- AGENTS.md: `TestShowsUpHelpTexts` 1, `The Phase 39 Redis keys` 1, `routes the reaction commands of` 1, `banterKind` marker sentence 1.
- Code symbols named in the new AGENTS.md text exist: `presenceDispatchReaction`, `showsUpCommands`, `banterKind`,
  `showsUpSeenWatch`, `showsup_banter.go`, budget families `tl:b` and `rit:b`.

## Self-Check: PASSED
