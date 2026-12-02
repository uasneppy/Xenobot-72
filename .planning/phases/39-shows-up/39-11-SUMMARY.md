---
phase: 39-shows-up
plan: 11
subsystem: presence
tags: [presence, remind, reaction-command, locale]

requires:
  - phase: 39-shows-up
    provides: reminder repository (39-02), showsUpCmdRemind and reaction routing (39-09), translate gate and locale limits table (39-10)
provides:
  - Remind creation and cancel (showsUpHandleRemind, showsUpRemindCreate, showsUpRemindCancel) run from presenceDispatchReaction right after translate
  - Strict per-member stamp (showsUpRemindStampScript) ordering an add against a removal
  - Shared helpers showsUpNow, showsUpRecordContext, showsUpJumpURL, showsUpRateLimited for the delivery worker (39-12)
  - showsup_remind_confirm, showsup_remind_line, showsup_remind_button in 8 locales with showsUpLocaleLimits rows
affects: [39-12, 39-13, 39-16, 39-17]

actuals:
  tokens: 45000
  tasks: 1
  commits: 1
plan_head_before: 451b5c9
plan_head_after: e8c923e

key-files:
  created:
    - xenobot/modules/showsup_remind.go
    - xenobot/modules/showsup_remind_test.go
  modified:
    - xenobot/modules/presence_reactions.go
    - xenobot/i18n/showsup_locale_test.go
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
  - "Blocks T1, N1, C1 and the locale and AGENTS.md blocks were extracted from the plan text by script (not retyped) and applied verbatim."

requirements-completed: []

status: complete
---

# Phase 39 Plan 11: Remind creation and cancel Summary

A member's newly added saluting-face reaction, while Remind is on, stores one reminder for the next 10:00 of the group's zone at least six hours away and confirms it in private with the group, date, time, zone and a jump button; removing the reaction deletes it, and a newer removal wins in every interleaving. One commit (e8c923e).

## What was built

- `showsup_remind.go`: the gate (Redis, lockdown fail closed, Conversations audience), the strict stamp script `xenobot:presence:{<chat>}:rmd:s:<msg>:<user>`, one paced `getChat` (protected chat or failure stores nothing), `showsUpRemindDue`, the insert through the `showsUpRemindAdd` seam, the stamp re-check that deletes the row on a newer removal, the plain-text private confirmation (403, 429 or pacer refusal delete the row, unknown outcomes keep it), the removal path (honoured without Redis) and three counters. No goroutine, drain, handler group or main.go change.
- `presence_reactions.go`: the remind branch right after translate.
- Three locale keys in all 8 files; `showsUpLocaleLimits` rows and `showsUpPlainKeys` extended.
- AGENTS.md: D1 (Startup and shutdown bullet), D2 (Presence reaction-command sentence), D3 (test families).

## Deviations from Plan

None - plan executed exactly as written.

## Verification

- Red: modules command failed to build (`undefined: showsUpNow`, `showsUpRemindMadeCount`, `showsUpRemindDue`, `showsUpJumpURL`, `showsUpRemindDroppedCount`, `showsUpRemindCancelledCount`); i18n `TestShowsUpLocaleKeys` failed with `missing, empty or non-string showsup_remind_button` (and `_confirm`, `_line`) in every language.
- Green: `go test -tags testtools -race -count=1 -run '^(TestShowsUpRemindCreate|TestShowsUpRemindCancel|TestShowsUpTranslate|TestShowsUpDispatchOrder|TestShowsUpExclusions|TestShowsUpHighlight|TestCommandRepliesStayInsideTheHandler)$' -v ./xenobot/modules`: PASS, all seven subtests of `TestShowsUpRemindCreate` and all five of `TestShowsUpRemindCancel` (`ok ... 5.619s`).
- `go test ... -run 'PresenceArchive|PresenceConsensus|PresenceRetract|PresencePMBrief|PresenceMirror|ChatReact|ChatWatchSharesPresenceReads|ShutdownEndsChat|ShutdownEndsPresence|ApplyPresenceShowsUp' ./xenobot/modules`: `ok ... 9.381s`.
- `go test -tags testtools -race -count=1 . ./xenobot/i18n`: `ok` both (i18n 100.3 s).
- `make check-translations`: pass; `make check-docs`: no drift; `gofmt -l` on the four Go files: nothing; `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- Mutations a to i (each reverted, files identical to the committed ones afterwards) all FAILED in the subtest the plan names: (a) removing_the_reaction_deletes_the_reminder (and the before_the_insert case), (b) the removal-before-insert/re-check subtest (both orders), (c) the out-of-order subtest, (d) and (e) the never-started/rate-limit subtest, (f) the lockdown cases of the gate subtest (an unreadable lockdown and the audience case failed too), (g) the protected-chat subtest, (h) the out-of-order subtest, (i) the due-time subtest.
- Gates: `showsUpHandleRemind(b, mru, slices.Contains(added, showsUpCmdRemind), updateID)` 1; strict stamp line 1; non-comment `go func` in showsup_remind.go 0; `^showsup_remind_` 3 per locale file (8 files); AGENTS.md `TestShowsUpRemindCancel` 2 and `showsUpRemindStampScript` 1; the commit touches no main.go, xenobot/db, xenobot/utils, migrations, go.mod or go.sum.

## Commits

- `e8c923e` feat(showsup): remind a member in private on their 🫡 reaction

## Known Stubs

None.

## Threat Flags

None.

## Artifacts produced

Every symbol of the plan's "Artifacts this plan produces" section was verified with a grep (count 1 each) in `xenobot/modules/showsup_remind.go` or `showsup_remind_test.go`: constants `showsUpRemindDueHour`, `showsUpRecordTimeout`, `showsUpTitleRunes`, `showsUpSupergroupBase`; variables `showsUpNow`, `showsUpRemindMinLead`, `showsUpRemindCreateTimeout`, `showsUpRemindStampTTL`, `showsUpRemindAdd`, `showsUpRemindDeleteOne`, `showsUpRemindMadeCount`, `showsUpRemindCancelledCount`, `showsUpRemindDroppedCount`, `showsUpRemindStampScript`; functions `showsUpRemindStampKey`, `showsUpRecordContext`, `showsUpRemindDue`, `showsUpJumpURL`, `showsUpRemindTitle`, `showsUpRemindKeyboard`, `showsUpRateLimited`, `showsUpHandleRemind`, `showsUpRemindCreate`, `showsUpRemindCancel`, `showsUpRemindStamp`, `showsUpRemindStampHeld`, `showsUpRemindChat`, `showsUpRemindDelete`, `showsUpRemindConfirm` with the exact signatures; tests `TestShowsUpRemindCreate`, `TestShowsUpRemindCancel`; toolkit `showsUpRemindClient` (`set`, `counts`), `showsUpRemindEnv` (`clock`, `at`, `reaction`, `process`, `tap`, `untap`, `memberRows`, `privateSends`), `newShowsUpRemindEnv`, `showsUpRemindDefaultNow`, `showsUpRemindRows`, `showsUpRemindConfirmText`, `showsUpRemindButtons`, build tag `testtools`; the three locale keys in 8 files and the three `showsUpLocaleLimits` rows `{100, 120}`, `{50, 70}`, `{24, 28}`, all three in `showsUpPlainKeys`.

## Self-Check: PASSED
