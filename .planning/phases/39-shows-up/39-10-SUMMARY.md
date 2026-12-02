---
phase: 39-shows-up
plan: 10
subsystem: presence
tags: [presence, translate, chat-lane, locale]

requires:
  - phase: 39-shows-up
    provides: chatprompt Translate* prompts and ParseTranslate (39-05), showsUpCmdTranslate and the reaction routing (39-09)
provides:
  - Translate gate showsUpHandleTranslate run from presenceDispatchReaction right after the anonymous return
  - Lane chatTranslateQueue (capacity 16, one worker) started in chatEnsureWorkers under StopChat
  - showsup_translate_header and showsup_translate_header_cut in 8 locales, showsUpLocaleLimits and TestShowsUpLocaleKeys
affects: [39-11, 39-16, 39-17]

actuals:
  tokens: 50000
  tasks: 1
  commits: 1
plan_head_before: 3e5d0c9
plan_head_after: b8c2481

key-files:
  created:
    - xenobot/modules/showsup_translate.go
    - xenobot/modules/showsup_translate_test.go
    - xenobot/i18n/showsup_locale_test.go
  modified:
    - xenobot/modules/presence_reactions.go
    - xenobot/modules/chat_run.go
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
  - "Blocks T1, T2, N1, C1, C2, L and D1-D3 extracted from the plan text by script (not retyped) and applied verbatim."

requirements-completed: []

status: complete
---

# Phase 39 Plan 10: Translate lane Summary

A member's newly added 🤓 on a logged message now yields one framed plain translation into the group's language, from the group's own provider, once per message per 24 hours, on a lane that joins StopChat and never counts as a breaker failure. One commit (b8c2481).

## What was built

- `showsup_translate.go`: the gate `showsUpHandleTranslate` (Conversations with provider, Message log, Redis, lockdown fail closed, audience, logged text with two letters, then the 30 s member cooldown and the 24 h message latch), the lane (`chatTranslateQueue`, one worker, capacity 16), `chatTranslateProcessTask` (read-only breaker, `tl:b` budgets 3/15/200, one `chatConverse` call), `chatTranslateSend`, the latch release and the five counters.
- `presence_reactions.go`: translate branch after the anonymous return; `chat_run.go`: `chatTranslateEnsureWorkers()` in `chatEnsureWorkers`.
- Both headers in all 8 locales; `showsUpLocaleLimits` and `TestShowsUpLocaleKeys`.
- AGENTS.md: D1 (StopChat lane bullet), D2 (Presence reaction-command sentence), D3 (test families).

## Deviations from Plan

None - plan executed exactly as written.

## Verification

- Red: modules command failed to build (`undefined: showsUpTranslateLatchKey`, `chatTranslateUserHourlyBudget`, `showsUpTranslateCooldown`, `chatTranslateTask`, `chatTranslateEnqueue`); i18n `TestShowsUpLocaleKeys` failed with `missing, empty or non-string showsup_translate_header` (and `_cut`) in every language.
- Green: `go test -tags testtools -race -count=1 -run '^(TestShowsUpTranslate|TestShutdownEndsChatTranslate|TestShowsUpDispatchOrder|TestShowsUpExclusions|TestShowsUpHighlight|TestCommandRepliesStayInsideTheHandler)$' -v ./xenobot/modules`: PASS, all seven `TestShowsUpTranslate` subtests (`ok ... 5.047s`).
- `go test ... -run 'PresenceArchive|PresenceConsensus|PresenceRetract|PresencePMBrief|PresenceMirror|ChatReact|ChatWatchSharesPresenceReads|ShutdownEndsChat|ShutdownEndsPresence|ShutdownEndsFollowups|ChatLore' ./xenobot/modules`: `ok ... 10.453s`.
- `go test -tags testtools -race -count=1 . ./xenobot/i18n`: `ok` both (i18n 101.7 s).
- `make check-translations`: all present; `make check-docs`: no drift; `gofmt -l` on the five Go files: nothing; `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- Mutations a to i (each reverted, file identical afterwards) all FAILED in the subtest the plan names: (a) one_framed_reply (also the SAME subtest), (b) nothing_is_asked_without_every_switch, (c) SAME subtest, (d) provider error subtest, (e) nothing_is_asked, (f) 400-rune subtest, (g) TestShutdownEndsChatTranslate, (h) nothing_is_asked, (i) used-up budget subtest.
- Gates: `showsUpHandleTranslate(stepCtx, b, mru)` 1, `chatTranslateEnsureWorkers()` 1, non-comment `chatRecordFailure` 0, `chatTranslateProcess(task)` 1, 2 header keys per locale file, AGENTS.md `TestShutdownEndsChatTranslate` 3 and `showsUpLocaleLimits` 1, commit touches no main.go, xenobot/db, xenobot/utils, migrations, go.mod or go.sum.

## Commits

- `b8c2481` feat(showsup): translate a logged message on a member's 🤓 reaction

## Known Stubs

None.

## Threat Flags

None.

## Artifacts produced

All constants, variables, the `chatTranslateTask` type, the functions `showsUpTranslateLatchKey`, `showsUpTranslateCooldownKey`, `showsUpTranslatable`, `showsUpHandleTranslate`, `showsUpTake`, `chatTranslateReleaseLatch`, `chatTranslateEnsureWorkers`, `chatTranslateWorker`, `chatTranslateEnqueue`, `chatTranslateProcessTask`, `chatTranslateSend`, the tests `TestShowsUpTranslate`, `TestShutdownEndsChatTranslate`, `TestShowsUpLocaleKeys` with helpers and the two locale keys exist as listed in the plan.
