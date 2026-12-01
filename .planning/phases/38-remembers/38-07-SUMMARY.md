---
phase: 38-remembers
plan: 07
subsystem: chat
tags: [lore, callbacks, conversation, chime-ins, prompt]

requires:
  - phase: 38-remembers
    provides: chatprompt.UserWithLore (38-06), grouplore.Get, presence.Settings.LoreEnabled
provides:
  - chatLoreFor with the chatLoreRead seam and chatLoreReadTimeout
  - chatJob.lore, and the UserWithLore wraps in chatBuildRequest and chatChimeRequest
affects: [38-09 lore guards, lore lane and settings plans]

actuals:
  tokens: 9000
  tasks: 2
  commits: 1
plan_head_before: 9afb427
plan_head_after: 96084f6

tech-stack:
  added: []
  patterns:
    - "reader pattern of chatMemoryNotesFor: bounded read, any error is nil plus one Debug line with the chat ID"

key-files:
  created:
    - xenobot/modules/chat_lore.go
    - xenobot/modules/chat_lore_callback_test.go
  modified:
    - xenobot/modules/chat_run.go
    - xenobot/modules/chat_prompt.go
    - xenobot/modules/chat_chime.go

key-decisions:
  - "Lore is wrapped outermost (UserWithLore around UserWithMemory), so it comes before the member-notes section."

requirements-completed: []
status: complete
---

# Phase 38 Plan 07: Lore callbacks in replies and chime-ins Summary

**A group's stored lore now reaches a conversation reply's and a chime-in's user text first, as untrusted background, only when the owner's Conversations and Message log switches and the admins' Lore switch are on and the chat is not a Staff Group; every other request is byte-identical (one commit).** Requirement ID LORE-03 is left unmarked by the orchestrator's bookkeeping override.

## What was built

- `chat_lore.go`: `var chatLoreRead = grouplore.Get`, `chatLoreReadTimeout` (2 s) and `chatLoreFor(ctx, chatID) []string`. Order of gates: `chatSettingsLookup` (`Enabled && LogEnabled`), `presenceIsStaffGroup`, `presenceSettingsGet` (`LoreEnabled`), then the bounded read. Any error returns nil with one Debug line carrying the chat ID only. The file names none of `UserWithMemory(`, `MemorySection(`, `memoryNotes`.
- `chat_run.go`: `chatJob.lore []string` after `memoryNotes`; `chatProcessJob` sets `job.lore = chatLoreFor(ctx, job.chatID)` right after the memories read.
- `chat_prompt.go`: the `user` closure returns `chatprompt.UserWithLore(job.lore, chatprompt.UserWithMemory(...))`.
- `chat_chime.go`: `chatChimeRequest` sets `User: chatprompt.UserWithLore(chatLoreFor(ctx, job.chatID), chatprompt.ChimeUser(...))`, so the message and question paths both get it.

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^(TestChatBuildRequestLore|TestChimeRequestLore)$' ./xenobot/modules` failed to build (`undefined: chatLoreRead`, `undefined: chatLoreFor`, `job.lore undefined`).
- Green, new tests with `-v`: `--- PASS` for `TestChatBuildRequestLore` (off is byte-identical, on, empty, read fails, staff group, log off, plus one extra subtest "a real reply carries it") and `TestChimeRequestLore` (off, on, empty).
- Regression: `TestChatBuildRequestVoice`, `TestChimeRequestConversation`, `TestChatProvidersRequest`, `TestChatMemoryWriterAndPrompt`, `TestChimeProcess`, `TestChatWatcherAnswers`, `TestChatMemoryGuards` all PASS unchanged (`ok ... 4.116s`).
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- Acceptance greps: `UserWithMemory(|MemorySection(|memoryNotes` in `chat_lore.go` is 0; `job.lore = chatLoreFor` in `chat_run.go` is 1.

## Commits

- `96084f6` feat(remembers): lore callbacks in replies and chime-ins

## Deviations from Plan

**1. [Rule 2 - extra coverage] one added subtest.** `TestChatBuildRequestLore` has an extra subtest "a real reply carries it" that drives a mention through the dispatcher and checks the provider's request starts with the lore section, because the other subtests call `chatLoreFor` directly and would not catch a missing `job.lore = ...` line in `chatProcessJob`. No test of the plan was changed or weakened.

Otherwise none; the plan's `chat_run.go:299` anchor drift (function at :268, memories read at :299) was handled as the plan's corrections said.

## Known Stubs

None.

## Threat Flags

None. T-38-18 (lore only in the user text behind the untrusted header, asserted for both lanes), T-38-19 (own chat ID only, zero reads for Staff Group and log-off) and T-38-20 (2 s bound, failed read adds nothing and the reply is still sent) are mitigated as planned; go.mod and go.sum untouched.

## Self-Check: PASSED

Files exist: `chat_lore.go`, `chat_lore_callback_test.go`. Commit `96084f6` is in HEAD. Artifacts: `chatLoreFor`, `chatLoreRead`, `chatLoreReadTimeout`, `chatJob.lore`, `TestChatBuildRequestLore`, `TestChimeRequestLore` all exist.
