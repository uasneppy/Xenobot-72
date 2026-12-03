---
phase: 38-remembers
plan: 12
subsystem: chat
tags: [retention, forgetme, leave, switches, locales]

requires:
  - phase: 38-remembers
    provides: followup repository (38-04), grouplore repository (38-03), admin Lore/Follow-ups switches (38-02), follow-up worker (38-11)
provides:
  - chatForgetMember, called from leftMember (leave or kick) and cleanService (left_chat_member)
  - /forgetme that deletes notes and follow-ups, with updated texts in 8 languages
  - Off paths of Memories, Conversations and Message log that delete follow-ups and lore, and admin Lore/Follow-ups On/Off that keep switch and data in step
  - the P38-01 retention rule in AGENTS.md
affects: [later settings and safeguard plans of phase 38]

actuals:
  tokens: 13000
  tasks: 3
  commits: 1
plan_head_before: bce2890
plan_head_after: 224036b07fb9fc176f5e31b59fa2d7349929f3c7

key-files:
  created:
    - xenobot/modules/chat_forget_test.go
  modified:
    - xenobot/modules/chat_memory.go
    - xenobot/modules/greetings.go
    - xenobot/modules/chat.go
    - xenobot/modules/chat_settings.go
    - xenobot/modules/presence.go
    - xenobot/modules/chat_lore.go
    - xenobot/modules/chat_memory_test.go
    - xenobot/modules/chat_settings_test.go
    - xenobot/modules/presence_remembers_test.go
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
  - "chatForgetMember tries both deletes whatever the other did and only logs (IDs, no error text); /forgetme does the same and answers chat_forgetme_failed when either failed."
  - "The two admin switches share one helper, applyPresenceDataSwitch (On clears first and writes nothing on failure, Off writes first then clears), because lint's dupl flagged two near-identical bodies."

requirements-completed: []
status: complete
---

# Phase 38 Plan 12: Retention hooks Summary

**A member who leaves or is kicked, or who runs /forgetme, now leaves no notes or follow-ups in that group, and every Off path deletes the data it owns while On clears leftovers first (one commit).** Requirement IDs RET-01 and RET-02 are left unmarked by the orchestrator's bookkeeping override.

## What was built

- `chat_memory.go`: `chatForgetMember(ctx, chatID, userID)` deletes the member's notes (`membermem.Delete`) and follow-ups (`chatFollowupsDeleteMember`, acting rows included), each tried whatever the other did, failures logged with chat and user ID only, nothing returned; `chatForgetTimeout` (5 s). The file still names no Telegram identifier (`TestChatMemoryGuards` passes).
- `greetings.go`: the call sits in `leftMember` right after the `memberreq.ClearHolds` block, and in `cleanService` for `msg.LeftChatMember != nil && !IsBot && Id != bot.Id`, before the deletion step; `grep -c "chatForgetMember(" greetings.go` = 2.
- `chat.go`: `forgetMe` deletes notes and follow-ups; `done` when either existed, `nothing` when neither, `failed` when either delete failed.
- `chat_settings.go`: seams `chatLoreDeleteChat`, `chatFollowupsDeleteChat`, `chatFollowupsDeleteMember`; `applyChatEnabled` Off also deletes follow-ups and lore, `applyChatMemories` Off also deletes follow-ups, `applyChatLog` Off also deletes lore, each a failed save when the delete fails.
- `chat_lore.go`: `chatLoreClearChat = chatLoreClear`.
- `presence.go`: `applyPresenceLoreEnabled` and `applyPresenceFollowupsEnabled` go through `applyPresenceDataSwitch`: On clears (lore through `chatLoreClearChat`, follow-ups through `chatFollowupsDeleteChat`) before writing, no write when the clear fails; Off writes the switch, then clears, a failed clear is `presenceSaveFailed` with the switch written.
- Locales: `chat_forgetme_done` and `chat_forgetme_nothing` in all 8 languages (EN and UK verbatim from the Opus plan, six translated, no placeholders).
- AGENTS.md: P38-01 replaces P36-06 (text verbatim from the Opus plan); the P36-02 Off sentence, the P36-05 /forgetme sentence and the `chat_conversations` Data bullet (Message log Off also deletes lore and can now fail; Conversations Off deletes follow-ups and lore; Memories Off deletes follow-ups) are updated. `grep -c P36-06 AGENTS.md` = 0.

## Verification

- Red: the five-function `-run` command failed to build (`undefined: chatFollowupsDeleteMember`, `chatFollowupsDeleteChat`, `chatLoreDeleteChat`, `chatLoreClearChat`).
- Green: `go test -tags testtools -race -count=1 -run '^(TestChatForgetMember|TestForgetMeCommand|TestApplyChatMemories|TestApplyChatLog|TestApplyPresenceRemembers|TestSettingsChatLog|TestSettingsChatMemories|TestChatMemoryGuards)$' -v ./xenobot/modules` PASS for all eight functions (TestChatForgetMember: leave, kick, service message, a bot's leave, failed delete; TestApplyPresenceRemembers: eight new subtests).
- Mutation check (reverted): removing the `cleanService` call made `TestChatForgetMember/a_service_message` fail.
- Wider: `-run 'Presence|Lore|Followup|ChatMemory|Chat|Greet|CleanService|Deletion|MemberReqJoin|Settings(Chat|Presence)' ./xenobot/modules` ok (43 s); `TestCommandRepliesStayInsideTheHandler|TestEventEngineCallers|TestMemberDeletionExcludedMessages|TestPMCopyCallers|TestGreet|TestMemberReqJoin|TestCaptchaPending` ok; full `./xenobot/i18n` ok (96 s, includes `TestChatKeyLiteralsExist`, `TestLocaleStyle`, `TestLocalePlaceholdersMatchOtherLanguages`).
- `make check-translations`: "All translations present". `make check-docs`: "No drift detected".
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.` (the first run reported one `dupl` finding on the two presence apply functions; fixed by the shared helper).
- Commit subject and both trailers verified with the plan's check.

## Commits

- `224036b` feat(remembers): leaving or /forgetme leaves no notes or follow-ups (Tasks 1 and 2 made no commit, per the plan's commit protocol)

## Deviations from Plan

- The plan's `applyPresenceLoreEnabled` / `applyPresenceFollowupsEnabled` were to be edited in place; lint (`dupl`) flagged them as duplicates, so both now delegate to one helper, `applyPresenceDataSwitch`. Behaviour and order are as the plan states. Log lines changed from "saving lore_enabled failed" style to a line carrying chat ID and a `switch` name field; nothing asserted the old text.
- The `TestApplyChatLog` extension is a subtest of `TestApplyChatLog` (so the plan's `-run` pattern runs it), and `TestApplyChatMemories` carries the follow-up and lore cases inline.
- `/forgetme` tries the follow-up delete even when the notes delete failed (the plan said "either error -> failed"; this is the same answer, with the second delete still attempted).
- Failed-delete warnings in the apply functions follow the existing precedent of the same file (`%v` of the repository error, which carries the chat ID and no message text).

## Known Stubs

None.

## Threat Flags

None: no new endpoint, auth path or schema; T-38-37 to T-38-40 are mitigated and tested (Bob's and chat B's data stay in every leave case; the goodbye is sent after a failed delete).

## Artifacts produced

`chatForgetMember` (chat_memory.go); seams `chatLoreDeleteChat`, `chatFollowupsDeleteChat`, `chatFollowupsDeleteMember` (chat_settings.go) and `chatLoreClearChat` (chat_lore.go); extended `applyChatEnabled`, `applyChatMemories`, `applyChatLog`, `applyPresenceLoreEnabled`, `applyPresenceFollowupsEnabled` (via `applyPresenceDataSwitch`), `forgetMe`, `leftMember`, `cleanService`; locale keys `chat_forgetme_done`, `chat_forgetme_nothing` in 8 languages; `TestChatForgetMember` in `xenobot/modules/chat_forget_test.go`; extended `TestForgetMeCommand`, `TestApplyChatMemories`, `TestApplyChatLog`, `TestApplyPresenceRemembers`; AGENTS.md P38-01 and the updated sentences.

## Self-Check: PASSED
