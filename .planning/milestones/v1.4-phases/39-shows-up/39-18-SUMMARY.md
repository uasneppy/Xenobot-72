---
phase: 39-shows-up
plan: 18
subsystem: presence
tags: [presence, e2e, dispatcher, translate, remind, highlight, banter, rituals]

requires:
  - phase: 39-shows-up
    provides: every Shows Up production file and toolkit of plans 39-01 to 39-17
provides:
  - TestShowsUpEndToEnd (5 subtests) in showsup_e2e_test.go
  - helpers showsUpE2EClient, showsUpE2E, newShowsUpE2E, showsUpE2EHeader
affects: [39-19]

actuals:
  tokens: 9000
  tasks: 1
  commits: 1
plan_head_before: 20acab2
plan_head_after: e266239

key-files:
  created:
    - xenobot/modules/showsup_e2e_test.go
  modified:
    - AGENTS.md

key-decisions:
  - "The test file (verbatim from the plan) compiled and passed on the first run with no adaptation; the AGENTS.md anchor occurred exactly once. No production file was edited."

requirements-completed: []

status: complete
---

# Phase 39 Plan 18: End-to-end proof through the dispatcher Summary

One end-to-end test proves each Shows Up feature from the owner's first press on the private menu to the message the group
gets, through the real dispatcher with only Telegram, the clock and the provider faked.

## What was built

- `xenobot/modules/showsup_e2e_test.go` (verbatim from the plan): `TestShowsUpEndToEnd` with five subtests (translate once
  per message; remind confirmed in private and delivered next morning while a removed one never is; admin's highlight
  copied to the Highlights Archive once; sticker reply answered with the stored sticker, no provider call; morning line
  once with a second replica finding the day claimed) on the toolkit `newShowsUpE2E`.
- `AGENTS.md`: block D1 applied with the Edit tool at the single anchor (end of the plan 39-17 safety sentence in the
  "Phase 39 test families" Testing bullet).

## Deviations from Plan

None. The test passed at once, as the plan expects. All helpers and symbols the test calls were grepped against the real
tree before writing and exist with the signatures the plan assumes (no Ruling needed).

Mutation anchors: the plan's text anchors for mutations (a) and (b) are not single-line in the real tree, so the same
change was applied mechanically at the real location, no test or production semantics changed:
- (a) `showsup_translate.go` line 123: the latch condition is the second operand of a two-line `||`; its
  `!showsUpTake(ctx, client, showsUpTranslateLatchKey(chatID, mru.MessageId), showsUpTranslateLatchTTL)` was replaced by `false`.
- (b) `showsup_remind.go` has the `if showsUpRemindDelete(ctx, chatID, userID, msgID) {` line twice (in the add path and in
  `showsUpRemindCancel`); only the one in `showsUpRemindCancel` (line 214) was changed.

## Guard mutations (each run alone with `-run '^TestShowsUpEndToEnd$' -v`, reverted from copies in the scratchpad)

| # | Mutation | Failed subtest | Result |
|---|----------|----------------|--------|
| a | `showsup_translate.go`: once-per-message latch replaced by `false` | a member's 🤓 ... gets one translation, a second tap nothing | FAIL as named, 4 others PASS |
| b | `showsup_remind.go` `showsUpRemindCancel`: `if false && showsUpRemindDelete(...)` | a 🫡 confirms in private ... a removed 🫡 never is | FAIL as named, 4 others PASS |
| c | `showsup_reactions.go`: `case presenceIsAdmin(b, chatID, mru.User.Id):` | an admin's 🏆 copies the message ... once | FAIL as named, 4 others PASS |
| d | `showsup_banter.go`: sticker case `return ""` | a sticker reply to the bot is answered ... | FAIL as named, 4 others PASS |
| e | `showsup_ritual.go` `showsUpRitualClaimed`: `n > 99` | a morning line follows a member's message once ... | FAIL as named, 4 others PASS |
| f | `showsup_ritual.go`: `DisableNotification: false,` | a morning line follows a member's message once ... | FAIL as named, 4 others PASS |

Before the first mutation and after the last revert `git diff HEAD | sha256sum` was `e3b0c442...b855` (empty diff) and
`git status --short` listed only the new test file.

## Verification

- `go test -tags testtools -race -count=1 -run '^TestShowsUpEndToEnd$' -v ./xenobot/modules`: PASS (5 subtests, 4.4 s).
- `go test -tags testtools -race -count=1 -run 'ShowsUp|SettingsGestures|RemembersEndToEnd|ChatEndToEnd' ./xenobot/modules`: `ok ... 9.264s`.
- `go test -tags testtools -race -count=1 .`: `ok`.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`; `gofmt -l` on the test file: empty.
- Acceptance greps: `t.Run(` 5, `t.Skip`/`t.Parallel` outside comments 0, `⏰` 0, `TestShowsUpEndToEnd` once in AGENTS.md; the commit holds
  only `AGENTS.md` and `xenobot/modules/showsup_e2e_test.go`.

## Commits

- e266239 test(showsup): the whole phase end to end through the dispatcher

## Artifacts produced (grep-verified)

- `func TestShowsUpEndToEnd(` (5 `t.Run` subtests), `type showsUpE2EClient struct` with `callsFor`, `type showsUpE2E struct`
  with `clock`, `at`, `tap`, `tapMarked`, `controlTap`, `react`, `privateSends`, `func newShowsUpE2E(`, `func showsUpE2EHeader(`:
  all present once in `xenobot/modules/showsup_e2e_test.go` (build tag `testtools`).

## Self-Check: PASSED
