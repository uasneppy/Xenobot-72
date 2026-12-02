---
phase: 39-shows-up
plan: 13
subsystem: presence
tags: [presence, remind, retention, forgetme, leave]

requires:
  - phase: 39-shows-up
    provides: reminder repository DeleteMember (39-02), reminder worker reading the forget marker (39-12)
provides:
  - chatRemindersDeleteMember seam (reminder.DeleteMember) used by chatForgetMemberAt and forgetMe
  - chatRemindOn, widening the leave's forget marker to groups with Remind on
  - /forgetme counts reminders; chat_forgetme_done and chat_forgetme_nothing name reminders in 8 locales
affects: [39-15, 39-16, 39-17]

actuals:
  tokens: 30000
  tasks: 1
  commits: 1
plan_head_before: cbd7f05
plan_head_after: e2380cd

key-files:
  created: []
  modified:
    - xenobot/modules/chat_memory.go
    - xenobot/modules/chat.go
    - xenobot/modules/chat_forget_test.go
    - xenobot/modules/chat_memory_test.go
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
  - "Blocks T1-T8, C1-C4, L and D1-D4 were extracted from the plan text by script and applied verbatim; every anchor was checked to occur exactly once first."

requirements-completed: []

status: complete
---

# Phase 39 Plan 13: Retention Summary

A seen leave and /forgetme now delete a member's reminders of the group (pending and acting), the leave writes the forget marker when memories or Remind are on (an unreadable switch counts as on), /forgetme counts reminders, and both answers name them in 8 languages. One commit (e2380cd).

## What was built

- `chat_memory.go`: `chatRemindersDeleteMember = reminder.DeleteMember`, `chatForgetMemberAt` deletes reminders after the notes and follow-ups (failure: one Warn line with IDs only) and writes the marker for `chatMemoriesOn || chatRemindOn`; `chatRemindOn`.
- `chat.go`: `forgetMe` deletes and counts reminders; any failed delete is `chat_forgetme_failed`.
- Tests only gained lines (the diff of the two test files has 0 removed lines): `forgetSeedReminder`, `forgetReminderCount`, assertions in the existing subtests, and four new subtests.
- Locales: `chat_forgetme_done` and `chat_forgetme_nothing` replaced in all 8 files (3 `chat_forgetme_` keys each).
- AGENTS.md: D1 to D4, applied as the plan gives them.

## Deviations from Plan

None - plan executed exactly as written. (Ruling lines: none needed; all AGENTS.md anchors matched.)

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^(TestChatForgetMember|TestForgetMeCommand)$' ./xenobot/modules` failed to build with `undefined: chatRemindersDeleteMember` in `chat_forget_test.go:271` and `chat_memory_test.go:538`.
- Green: the six-test command (`TestChatForgetMember|TestForgetMeCommand|TestChatMemoryForgetRace|TestFollowupWorkerForgottenMember|TestShowsUpWorkerForgetDuringSend|TestShowsUpWorkerDrops`, `-v`): PASS, seven `TestChatForgetMember/` and five `TestForgetMeCommand/` subtests passed.
- `-run 'ChatMemory|ChatForget|ForgetMe|ApplyChatMemories|RemembersEndToEnd|ShowsUpRemind' ./xenobot/modules`: ok 6.9 s. `go test -tags testtools -race -count=1 . ./xenobot/i18n`: ok (root 1.1 s, i18n 106.7 s). `make check-translations`: all present. `make check-docs`: no drift. gofmt on the four Go files: nothing. `golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- Mutations a to f (each reverted, both production files identical to the green state afterwards) all failed as stated: (a) a_leave, a_kick, a_service_message (plus both failed-delete subtests), (b) and (c) a_leave_writes_the_forget_marker_when_memories_or_Remind_are_on, (d) and (f) only_reminders, (e) a_failed_reminder_delete.
- Gates: `chatRemindersDeleteMember(ctx, chat.Id, userID)` in chat.go 1; `chatMemoriesOn(ctx, chatID) || chatRemindOn(ctx, chatID)` 1; removed test lines in the commit 0; main.go, xenobot/db, xenobot/utils, xenobot/i18n, migrations, go.mod, go.sum untouched; AGENTS.md `chatRemindersDeleteMember` 3, `chatRemindOn` 1.

## Commits

- `e2380cd` feat(showsup): a leave and /forgetme delete a member's reminders

## Known Stubs

None.

## Threat Flags

None.

## Artifacts produced

Verified by grep: `var chatRemindersDeleteMember = reminder.DeleteMember` (chat_memory.go:249), `func chatRemindOn(ctx context.Context, chatID int64) bool` (chat_memory.go:274), `chatForgetMemberAt` deleting reminders and writing the marker for memories or Remind, `remindersRemoved, remindErr := chatRemindersDeleteMember(ctx, chat.Id, userID)` in chat.go (1), `forgetSeedReminder` (chat_forget_test.go:61), `forgetReminderCount` (:80), the four new subtests (`a failed reminder delete is logged by IDs and the goodbye still goes`, `a leave writes the forget marker when memories or Remind are on`, `only reminders`, `a failed reminder delete`), locale keys `chat_forgetme_done` and `chat_forgetme_nothing` in 8 files.

## Notes

- The mutation runs each rebuild the test binary (about 40 s each under -race); run them in the background.

## Self-Check: PASSED
