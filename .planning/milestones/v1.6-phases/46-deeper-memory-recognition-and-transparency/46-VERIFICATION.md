---
phase: 46-deeper-memory-recognition-and-transparency
verified: 2026-12-08T17:50:00Z
status: human_needed
score: 14/14 must-haves verified
covered_files:
  - ".planning/phases/46-deeper-memory-recognition-and-transparency/46-01-PLAN.md"
  - ".planning/phases/46-deeper-memory-recognition-and-transparency/46-01-SUMMARY.md"
  - ".planning/phases/46-deeper-memory-recognition-and-transparency/46-02-PLAN.md"
  - ".planning/phases/46-deeper-memory-recognition-and-transparency/46-02-SUMMARY.md"
  - ".planning/phases/46-deeper-memory-recognition-and-transparency/46-03-PLAN.md"
  - ".planning/phases/46-deeper-memory-recognition-and-transparency/46-03-SUMMARY.md"
  - "Makefile"
  - "migrations/20261208130000_add_room_memory_and_user_index.sql"
  - "xenobot/db/backup/backup.go"
  - "xenobot/db/backup/types.go"
  - "xenobot/db/membermem/repository.go"
  - "xenobot/db/models/chat_member_memory.go"
  - "xenobot/db/models/chat_presence.go"
  - "xenobot/db/presence/repository.go"
  - "xenobot/modules/aispam.go"
  - "xenobot/modules/antiflood.go"
  - "xenobot/modules/blacklists.go"
  - "xenobot/modules/chat.go"
  - "xenobot/modules/chat_chime.go"
  - "xenobot/modules/chat_memories_view.go"
  - "xenobot/modules/chat_memory.go"
  - "xenobot/modules/chat_watch.go"
  - "xenobot/modules/locks.go"
  - "xenobot/modules/memberreq_enforce.go"
  - "xenobot/modules/memberreq_watch.go"
  - "xenobot/modules/moderated_message.go"
  - "xenobot/modules/presence.go"
  - "xenobot/modules/settings_presence_remembers.go"
  - "xenobot/utils/chatprompt/memory.go"
  - "xenobot/utils/xenopersona/factsheet.go"
covered_digest: "v4:sha256:d77bd7e503d232383d272f6d4903c7b8acccee8e57c81e6586b9f0d93084808c"
behavior_unverified: 0
overrides_applied: 0
human_verification:
  - test: "In a real Telegram group with conversations and Memories on, run /memories as a member who has stored notes, once after starting the bot in private and once as a member who never started it."
    expected: "The group gets only the fixed sent-to-PM text (or the Open in private URL button) with no note and no count; the private chat shows the group's notes with 4-per-row delete buttons; a delete tap removes exactly that note; Clear all needs two taps and then shows the cleared notice; the deep link from the group button opens the same group's inspector."
    why_human: "Telegram client rendering, deep-link start flow and real callback delivery cannot be exercised here; tests drive a fake BotClient."
  - test: "With the owner's three switches and the admins' Remembers (rm) switch on, let a quiet member post a few substantive unaddressed messages, some containing a link, a phone number, a health or politics statement, then run /memories as that member."
    expected: "Only stable, non-sensitive self-volunteered facts are kept; nothing with a link, handle, long digit run, or a sensitive category appears; no capture happens for messages blacklist/locks/antiflood/AI spam removed."
    why_human: "Note quality and the model's adherence to the code-owned instruction depend on the live provider; code-side filters are tested, the model's judgement is not."
  - test: "In a group with chime-ins on and Memories on, let a member with stored notes trigger a chime-in."
    expected: "The chime-in line may reflect what is known about the member but never recites the notes or says it keeps notes."
    why_human: "Whether the provider obeys the untrusted 'never mention' framing is live model behaviour."
audit_acknowledged:
  milestone: v1.6
  at: 2026-12-08
  status: human_needed
---

# Phase 46: Deeper Memory, Recognition & Transparency Verification Report

**Phase Goal:** Chime-ins recognize known members safely, members can privately inspect and prune their stored group notes via `/memories`, and opt-in room-life capture remembers quiet regulars under strict privacy and cost controls.
**Verified:** 2026-12-08T17:50:00Z
**Status:** human_needed
**Re-verification:** No — initial verification

## Goal Achievement

### Observable Truths

| # | Truth | Status | Evidence |
| - | ----- | ------ | -------- |
| 1 | (SC1/MEM-01) With Owner Memories on and member not forgotten, chime-ins inject the trigger speaker's lexguard-cleaned notes via `UserWithMemory`, pass `chatGuardEnforce`, and stay byte-identical when off/empty | ✓ VERIFIED | `chat_chime.go:327-333` (`chatChimeMemoryNotes`: `chatMemoriesOn` + `chatIsForgotten` fail closed, `chatMemoryNotesFor` → `membermem.Get` + `chatFilterLexClean`), `:564`, `:763` (`UserWithLore(lore, UserWithMemory(notes, body))`), `:602` guard; `UserWithMemory = MemorySection(notes)+user` (empty adds nothing). `TestChimeMemoryReadInjectsNotes`, `TestChimeMemoryOffOrForgotten` PASS |
| 2 | (SC2/MEM-02) `/memories` never prints notes in a group | ✓ VERIFIED | `chat_memories_view.go:438-463`: group reply is only `memories_group_sent_pm` / `memories_group_open_pm` (fixed texts, no count) plus a `?start=mem_<chat>` URL button; notes go to `userID` private chat. `TestMemoriesGroupNeverLeaksNotesAndLinksPM` PASS |
| 3 | (SC2) Live, fail-closed `getChatMember` per group before listing or pruning | ✓ VERIFIED | `memoriesVerifyActiveMember` (`:162-189`): any error, nil, left, kicked, restricted non-member → false; called in list (`:221`), group view (`:377`), every group-naming callback (`:583`), deep link via `memoriesGroupView`. `TestMemoriesPMFailClosedMembership`, `TestMemoriesDeepLinkChecksOnlyTheNamedGroup` PASS |
| 4 | (SC2) `mem|v1` callbacks ≤ 64 B, `query.From.Id` + private-chat verified, hash-CAS delete | ✓ VERIFIED | `memoriesCallback` (`:550-590`) checks private chat == presser, strict field set and 8-hex hash (`memoriesDecode`); `membermem.DeleteNoteByHash` locks the row `FOR UPDATE` and scopes to (chat, presser). `TestMemoriesDeleteNoteByHashAndStalePress`, `TestMemberMemoryDeleteNoteByHash` (PostgreSQL run too) PASS |
| 5 | (SC2) Clear all clears a group's notes behind the forget marker; logs carry IDs only | ✓ VERIFIED | `clearAll` → `chatForgetMemberStrict` (marker then deletes), reports failure on any failed step; all log lines carry `chat_id`/`user_id` + error class. `TestMemoriesClearAllConfirmationAndForgetMarker`, `TestMemoriesClearAllReportsFailedDeletes`, `TestMemoriesLogsCarryIDsOnly` PASS |
| 6 | (SC2) factsheet + `chat_help_msg` ≤ 3,996 UTF-16 in 8 locales | ✓ VERIFIED | `xenobot/i18n` package PASS (incl. `TestChatHelpFitsOneMessage`, `TestShowsUpHelpTexts`, `TestMemoriesLocaleKeys`); `TestXenopersonaFactSheetMatchesRegistry` PASS; `make check-translations`, `make check-docs` clean |
| 7 | (SC3/MEM-03) Chime-ins invoke `chatMemoryOfferHook` when Memories is on | ✓ VERIFIED | `chatChimeOfferMemory` (`chat_chime.go:342-348`) called after a posted line (`:705`). `TestChimeMemoriesHook` PASS |
| 8 | (SC3) Opt-in room capture gated on Owner Conversations+Log+Memories, admin `rm`, !Staff, !Lockdown, ≥30 runes, non-forward, `chatAudienceAllows`, cooldowns | ✓ VERIFIED | `chatMemoryWatchRoom` (`chat_watch.go:117-152`) runs last, after addressed/vocative returns; lockdown fails closed (`presenceIsLockedDown`); `chatMemoryOfferRoom` claims 3 min chat + 30 min member cooldown, `chatMemoryRoomQueueMax` bound; dedicated `mem:rm:b` budget (2/8/100). `TestRoomMemoryGates`, `TestRoomMemoryCooldownsAndBudgets`, `TestRoomMemoryCannotFillTheWriterQueue` PASS |
| 9 | (SC3) Writer re-verifies forget marker, fresh owner+admin switches, PII/lexguard filters, post-write undo | ✓ VERIFIED | `chatMemoryAdmit` / `chatMemoryWritable` (`chat_memory.go:582-627`) re-read `presence.GetFresh` + `chatconv.GetFresh` and the moderation marker; `chatMemoryAcceptNotes` drops links, `@`, `<>`, ≥7 digits, lexguard-blocked; `ReplaceIf` CAS + `chatMemoryUndoIfForgotten`. `TestRoomMemoryPIIScrubAndForgetRace`, `TestChatMemoryForgetDuringWriter` PASS |
| 10 | (SC3) Erasure on leave, /forgetme, PM Clear All | ✓ VERIFIED | `chatForgetMemberAt` / `/forgetme` (existing, `TestForgetMeCommand` PASS) and Clear all (truth 5) |
| 11 | Messages removed by the group's own moderation are never captured | ✓ VERIFIED | `markUpdateModerated` in antiflood/blacklists/locks/memberreq_watch; AI spam parks the offer on a `moderationHold` released only on keep/failed check, dropped otherwise (`aispam.go:297-356`); Redis marker re-read before provider call and write. `TestModerationWatchersMarkTheUpdate`, `TestRoomMemorySkipsModeratedMessages`, `TestRoomMemoryWaitsForTheAISpamVerdict`, `TestRoomMemorySkipsMessagesTheRequirementsMayDelete`, `TestAsyncModerationWritesTheMarker`, `TestModerationHold` PASS |
| 12 | No user ID / username / chat ID reaches a provider | ✓ VERIFIED | Memory request = `MemoryStatic` + date + `MemoryUser(notes, message, reply)` (cleaned text only, `chatprompt/memory.go:41-69`); chime request adds notes only. `TestChatMemoryLogsCarryIDsOnly`, `TestChatMemoryWriterAndPrompt`, `TestMemoryRoomPrompts` PASS |
| 13 | No new shutdown drain, handler group or `main.go` registration | ✓ VERIFIED | `git diff 30cc171 HEAD -- main.go` empty; the only new `AddHandlerToGroup` is in a test; room capture uses `chatMemoryQueue` under `StopChat`. `TestShutdownEndsRoomMemory` PASS |
| 14 | Storage foundations: migration, `RoomMemoryEnabled` (msgpack `rm`) round-trip incl. backup, `ListByUser`/`NoteHash`/`DeleteNoteByHash`, `rm` toggle on `pm` with owner gate; `copy_settings.go` untouched | ✓ VERIFIED | Migration idempotent (`ADD COLUMN IF NOT EXISTS`, `CREATE INDEX IF NOT EXISTS`); `TestRoomMemoryMigrationPostgres` and `TestMemberMemoryDeleteNoteByHash` PASS on PostgreSQL (`XENOBOT_TEST_DATABASE=true`) and are added to `make test-postgres-integrity`; `TestBackupPresenceRoomMemory`, `TestPresenceMsgpackOldCache`, `TestSettingsRememberRoomMemory`, `TestApplyPresenceRoomMemory` PASS; `settingsRemembersRoomGate` Conversations→Log→Memory, fail closed; no diff on `copy_settings.go` |

**Score:** 14/14 truths verified (0 present, behavior-unverified)

### Required Artifacts

| Artifact | Expected | Status | Details |
| -------- | -------- | ------ | ------- |
| `migrations/20261208130000_add_room_memory_and_user_index.sql` | Idempotent DDL | ✓ VERIFIED | Column + index, PG-tested |
| `xenobot/db/membermem/repository.go` | ListByUser, NoteHash, DeleteNoteByHash | ✓ VERIFIED | Wired from `chat_memories_view.go` seams |
| `xenobot/modules/chat_chime.go` | MEM-01 read + MEM-03 offer | ✓ VERIFIED | Wired at `:564`, `:705`, `:763` |
| `xenobot/modules/chat_memories_view.go` | PM inspector, deep link, callbacks | ✓ VERIFIED | Registered in `chat.go:101-103` |
| `xenobot/modules/chat_memory.go` | Room admission, `mem:rm:b`, fresh re-checks, PII filter | ✓ VERIFIED | |
| `xenobot/modules/chat_watch.go` | `chatMemoryWatchRoom` hook | ✓ VERIFIED | Called last in `chatWatch` (`:102`) |
| `xenobot/modules/settings_presence_remembers.go` | `rm` toggle | ✓ VERIFIED | → `applyPresenceRoomMemoryEnabled` |
| `xenobot/modules/moderated_message.go` | Moderation mark/hold/marker | ✓ VERIFIED | Wired into 5 moderation paths |

### Key Link Verification

| From | To | Via | Status |
| ---- | -- | --- | ------ |
| chat_chime.go | chatprompt/memory.go | `UserWithMemory` inside `UserWithLore` | WIRED |
| db/presence | db/backup | `RoomMemoryEnabled` export/import | WIRED |
| chat.go | chat_memories_view.go | `WrapCommand(memoriesDesc)`, `RegisterDeepLinkHandler("mem_")`, `NewCallback("mem|")` | WIRED |
| chat_memories_view.go | db/membermem | `ListByUser`, `DeleteNoteByHash` (seams) | WIRED |
| chat_watch.go | chat_memory.go | `chatMemoryOfferRoom` → `chatMemoryQueue` | WIRED |
| chat_chime.go | chat_memory.go | `chatMemoryOfferHook` | WIRED |
| settings_presence_remembers.go | presence.go | `applyPresenceRoomMemoryEnabled` | WIRED |

### Data-Flow Trace (Level 4)

| Artifact | Data | Source | Real data | Status |
| -------- | ---- | ------ | --------- | ------ |
| /memories screens | notes per group | `membermem.ListByUser` / `Get` (fresh DB) after live membership | Yes | ✓ FLOWING |
| Chime request | `job.memoryNotes` | `membermem.Get` → lexguard filter | Yes | ✓ FLOWING |
| Room writer | `task.message` | update text → `MemoryUser` → provider → `ReplaceIf` | Yes | ✓ FLOWING |

### Behavioral Spot-Checks

| Behavior | Command | Result | Status |
| -------- | ------- | ------ | ------ |
| DB / prompt / backup packages | `go test -tags testtools -race ./xenobot/db/{membermem,presence,migrations,backup} ./xenobot/utils/chatprompt` | all ok | ✓ PASS |
| PG-only guarantees | `XENOBOT_TEST_DATABASE=true go test -run '^(TestRoomMemoryMigrationPostgres|TestMemberMemoryDeleteNoteByHash|...)$'` | PASS (not skipped) | ✓ PASS |
| MEM-01/02/03 module families + guards + shutdown | `go test -tags testtools -race -run '^(TestMemories.*|TestRoomMemory.*|TestChime.*|TestChatMemory.*|TestSettingsRemember.*|TestShutdownEnds...|TestModeration...|TestCommandRepliesStayInsideTheHandler|TestNoRawNewCommand|...)$' ./xenobot/modules` | ok (16.9 s) | ✓ PASS |
| Locales / persona | `go test ./xenobot/i18n ./xenobot/utils/xenopersona` | ok | ✓ PASS |
| Build / vet / docs / translations / shard list | `CGO_ENABLED=0 go build ./...`, `go vet`, `make check-translations`, `make check-docs`, `make test-shard-check` | clean | ✓ PASS |

`make test` (full) and `make lint` were not run (time budget; local golangci-lint cannot load the go1.26 config). CI on d479ab4 was reported green.

### Probe Execution

Not applicable: no probe scripts declared or conventional for this phase.

### Requirements Coverage

| Requirement | Source Plan | Status | Evidence |
| ----------- | ----------- | ------ | -------- |
| MEM-01 | 46-01, 46-03 | ✓ SATISFIED | Truths 1, 12 |
| MEM-02 | 46-01, 46-02, 46-03 | ✓ SATISFIED | Truths 2-6. REQUIREMENTS.md names `ReplaceIf` / `DeleteNoteAt`; the implementation is the equivalent row-locked `DeleteNoteByHash` (same CAS intent, planned in 46-01) |
| MEM-03 | 46-01, 46-03 | ✓ SATISFIED | Truths 7-11, 13 |

No orphaned requirements: REQUIREMENTS.md maps only MEM-01..03 to Phase 46, all claimed.

### Anti-Patterns Found

| File | Line | Pattern | Severity | Impact |
| ---- | ---- | ------- | -------- | ------ |
| (phase non-test files) | - | TBD/FIXME/XXX/TODO/placeholder | none found | - |
| `xenobot/modules/chat_memory.go` | 238-262 | IN-08 (open, info): a member-cooldown claim failure releases both keys, which can erase an earlier capture's 30 min member cooldown when AI spam verdicts arrive late | ℹ️ Info | Cost control still bounded by the `mem:rm:b` hourly budget (2 per member) and the 3 min chat cooldown; not a privacy issue |
| `xenobot/db/membermem/repository.go` | 179-185 | Two notes with the same 8-hex hash prefix would both be removed by one delete tap | ℹ️ Info | Collision probability negligible for ≤12 notes; removes, never exposes |

### Human Verification Required

1. **Live /memories flow** — run `/memories` in a group (member who started the bot, and one who did not), then use the private inspector. Expected: no note or count in the group; PM inspector with working per-note delete, two-tap Clear all, and deep link. Why human: real Telegram client and callbacks.
2. **Ambient capture note quality** — opt in to room memory and post substantive and sensitive/link/number messages. Expected: only stable non-sensitive facts kept; nothing from moderated messages. Why human: live provider judgement.
3. **Chime-in recognition tone** — expected: chime-in may reflect known facts but never recites the notes. Why human: live model obedience to untrusted framing.

### Gaps Summary

No gaps. Every roadmap success criterion and plan must-have is implemented, wired and exercised by passing tests, including the privacy invariants (group never sees notes, fail-closed live membership, moderated messages never captured, IDs never sent to a provider) and the no-new-drain/handler-group rule. Status is `human_needed` only for live Telegram/provider behaviour that cannot be exercised here.

---

_Verified: 2026-12-08T17:50:00Z_
_Verifier: Claude (gsd-verifier)_
