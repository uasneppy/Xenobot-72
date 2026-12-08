---
phase: 46-deeper-memory-recognition-and-transparency
plan: 01
subsystem: memory
tags: [postgres, gorm, msgpack, chime, member-memories, presence, backup]

requires:
  - phase: 36-personality
    provides: membermem notes, UserWithMemory framing, forget marker, chatMemoriesOn
  - phase: 45-natural-presence-upgrade
    provides: chat_presence columns, vision-aware chime-in request builder
provides:
  - chat_presence.room_memory_enabled (default false) and idx_chat_member_memories_user (user_id, chat_id)
  - presence.Settings.RoomMemoryEnabled (msgpack rm), SetRoomMemoryEnabled, BackupModulePresence parity, applyPresenceRoomMemoryEnabled
  - membermem.UserChatMemory, ListByUser, NoteHash, DeleteNoteByHash (row-locked hash CAS)
  - chatIsForgotten (fail-closed forget check shared with the notes writer)
  - MEM-01 live: chime-ins carry the triggering speaker's lexguard-clean notes
affects: [46-02 /memories inspector, 46-03 room-life memory capture]

actuals:
  tokens: 82000
  tasks: 2
  commits: 2

tech-stack:
  added: []
  patterns:
    - "Speaker-notes read fenced behind chatMemoriesOn + chatIsForgotten (fail closed) before UserWithMemory nests inside UserWithLore"
    - "File-scoped allow-list in the chime AST guard: chat_chime.go alone may name the notes read and frame"

key-files:
  created:
    - migrations/20261208130000_add_room_memory_and_user_index.sql
    - xenobot/db/migrations/room_memory_migration_test.go
    - xenobot/db/backup/presence_room_memory_test.go
    - xenobot/modules/presence_room_memory_test.go
  modified:
    - xenobot/db/models/chat_presence.go
    - xenobot/db/models/chat_member_memory.go
    - xenobot/db/presence/repository.go
    - xenobot/db/presence/repository_test.go
    - xenobot/db/backup/types.go
    - xenobot/db/backup/backup.go
    - xenobot/db/backup/presence_backup_test.go
    - xenobot/db/backup/roundtrip_test.go
    - xenobot/db/membermem/repository.go
    - xenobot/db/membermem/repository_test.go
    - xenobot/modules/presence.go
    - xenobot/modules/chat_memory.go
    - xenobot/modules/chat_chime.go
    - xenobot/modules/chat_chime_question.go
    - xenobot/modules/chat_chime_test.go
    - xenobot/modules/chat_chime_e2e_test.go
    - xenobot/modules/chat_chime_guard_test.go
    - xenobot/modules/chat_lore_test.go
    - xenobot/modules/chat_memory_test.go
    - Makefile
    - AGENTS.md

key-decisions:
  - "chatIsForgotten treats no client, chat 0, user 0 and an unreadable marker as forgotten (an unknown answer never reads a member's notes); chatMemoryForgotten now delegates to it with unchanged behaviour"
  - "The notes read sits in chatChimeDecide after the budgets and media download, right before the request is built, so a shed job costs no notes read"
  - "The chime AST guard allows only UserWithMemory, memoryNotes, chatMemoriesOn and chatMemoryNotesFor, and only in chat_chime.go; MemorySection and the rest of the writer stay forbidden everywhere in the chime lane"
  - "DeleteNoteByHash answers (false, nil, nil) for an absent or expired row and (false, current, nil) for an unmatched hash; an invalid hash, chat 0 or user 0 never touch the database"

requirements-completed: [MEM-01, MEM-02, MEM-03]

duration: ~25min
completed: 2026-12-08
status: complete
plan_head_before: a577d3aeabcebf7ac6108ff5fc73dc2716446341
plan_head_after: c0e4461a921893394247f7d0f4b1148dd1886fa0
---

# Phase 46 Plan 01: Memory storage foundations and chime-in speaker notes Summary

**Opt-in `room_memory_enabled` switch with Redis/PostgreSQL/backup parity, a `(user_id, chat_id)` notes index with user-scoped `ListByUser` and row-locked `DeleteNoteByHash`, and MEM-01: chime-ins now see the triggering speaker's own lexguard-clean notes under the owner's Memories switch, failing closed on `/forgetme`.**

## Performance

- **Duration:** ~25 min (start time was not captured at spawn; estimated from the commit times)
- **Completed:** 2026-12-08T15:35Z
- **Tasks:** 2
- **Files modified:** 25 (4 created)

## Accomplishments

- Migration `20261208130000` adds `chat_presence.room_memory_enabled BOOLEAN NOT NULL DEFAULT false` and `idx_chat_member_memories_user (user_id, chat_id)`, two idempotent statements with no transaction control. SQLite AutoMigrate gets the same index through the model tags. `TestRoomMemoryMigrationPostgres` and `TestMemberMemoryDeleteNoteByHash` are registered in `make test-postgres-integrity`, and `./xenobot/db/membermem` joined its package list.
- `RoomMemoryEnabled` (msgpack `rm`, JSON `omitempty`) is wired through `Defaults`, `fromRow`, `defaultRow`, `ReplacePortableTx`, the column-targeted `SetRoomMemoryEnabled`, `BackupModulePresence` export and import, and `applyPresenceRoomMemoryEnabled` (turning it off keeps stored notes). `copy_settings.go` is untouched.
- `membermem` gained `ListByUser` (live rows only, newest first), `NoteHash` (8-hex SHA-256 prefix of the cleaned note) and `DeleteNoteByHash` (single transaction under `FOR UPDATE`, deletes the row when the last note goes, honours `IdleExpiry`).
- MEM-01: `chatChimeMemoryNotes` reads the speaker's notes only while `chatMemoriesOn` holds and `!chatIsForgotten`, and `chatChimeRequestWithMedia` nests `UserWithMemory` inside `UserWithLore`. Static and Dynamic parts never carry notes, so the provider cache is unaffected, and with the switch off, no notes, or a forgotten speaker the request is byte-identical to before.

## Task Commits

1. **Task 1: migration, models, db/presence and backup parity, apply helper** - `f8b994b` (feat)
2. **Task 2: membermem ListByUser/NoteHash/DeleteNoteByHash and MEM-01 chime-in read** - `c0e4461` (feat)

**Plan metadata:** committed with this SUMMARY (docs).

## Verification Run

- `go test -tags testtools -race -count=1 ./xenobot/db/migrations ./xenobot/db/presence ./xenobot/db/membermem ./xenobot/db/backup ./xenobot/db/models`: pass.
- `go test ... -run '^(TestApplyPresenceRoomMemory|TestChime|TestChatChime|TestChatLore|TestChatMemory|TestShutdownEndsChatChime|TestForgetMeCommand|TestChatForgetMember|TestApplyChatMemories|TestPMCopyCallers|TestEventEngineCallers|TestCommandRepliesStayInsideTheHandler|TestRemembers|TestChatFollowup|TestChatBuildRequest|TestChatWatch|TestChatEndToEnd)' ./xenobot/modules`: pass.
- Mutation checks: removing the `job.memoryNotes` assignment fails `TestChimeMemoryReadInjectsNotes`; dropping the `chatIsForgotten` condition fails `TestChimeMemoryOffOrForgotten`.
- `CGO_ENABLED=0 go build ./...`: pass. `git diff HEAD~2 -- xenobot/modules/copy_settings.go`: empty.
- NOT run locally: `TestRoomMemoryMigrationPostgres` (PostgreSQL only; skips without `DATABASE_URL`). Its database-free half `TestRoomMemoryMigrationStatements` passes. `TestMemberMemoryDeleteNoteByHash` ran on SQLite; the `FOR UPDATE` concurrency case needs PostgreSQL to be conclusive. `golangci-lint` could not be run: the installed binary was built with go1.25 and refuses the go1.26.0 config.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] `TestChimeGuards` forbade the new read**
- **Found during:** Task 2
- **Issue:** `chat_chime_guard_test.go` (not in `files_modified`) bans `UserWithMemory`, `memoryNotes` and every `chatMemory*` identifier in all `chat_chime*.go` files, so MEM-01 would fail the suite.
- **Fix:** A file-scoped allow-list (`chimeMemoryReaderFile = "chat_chime.go"`) for exactly `UserWithMemory`, `memoryNotes`, `chatMemoriesOn` and `chatMemoryNotesFor`; `MemorySection`, `chatMemoryOffer` and the rest stay flagged. `TestChimeGuardsGuardFails` gained cases proving that.
- **Files modified:** `xenobot/modules/chat_chime_guard_test.go`
- **Committed in:** `c0e4461`

**2. [Rule 1 - Bug] Phase 37 E2E asserted the superseded "no notes in chime-ins" rule**
- **Found during:** Task 2
- **Issue:** `TestChimeEndToEnd` (`chat_chime_e2e_test.go`, not in `files_modified`) failed because the asker's note now reaches the chime-in request.
- **Fix:** Assert the asker's note is in the user part and absent from the cached Static and Dynamic parts.
- **Files modified:** `xenobot/modules/chat_chime_e2e_test.go`
- **Committed in:** `c0e4461`

**3. [Rule 2 - Missing critical] Question jobs had no `sentAt`**
- **Found during:** Task 2
- **Issue:** Without a trigger time on question jobs, `chatIsForgotten` could not compare the forget marker with the question.
- **Fix:** `sentAt: chatChimeSentAt(asked.Unix())` in `chimeQuestionFire` (`chat_chime_question.go`, not in `files_modified`).
- **Committed in:** `c0e4461`

**4. [Rule 2 - Docs invariant] AGENTS.md rules invalidated**
- **Issue:** The P36-01 sentence, the P37-02 decision and the chime lane's "member memories never reach this lane" sentence became false. AGENTS.md requires updating it in the same commit.
- **Fix:** Rewrote those three passages for MEM-01 (`AGENTS.md`).
- **Committed in:** `c0e4461`

**5. [Process] TDD discipline: no separate RED commits**
- Both tasks are `tdd="true"`. Tests were written alongside the implementation and committed together with it; the RED step was not committed separately. Tests were checked against the implementation by mutation (see above) instead. See TDD Gate Compliance below.

---

**Total deviations:** 4 auto-fixed (1 blocking, 1 bug, 2 missing critical) plus 1 process note
**Impact on plan:** Every auto-fix was required by MEM-01 or by an existing guard that the plan itself said to update. No scope creep.

## TDD Gate Compliance

No `test(46-01)` RED commits exist; each task is a single `feat(46-01)` commit with tests and implementation together. Flagged per the gate rules; behaviour is covered by the tests listed above and by the mutation checks.

## Issues Encountered

- The first full run of the chime tests failed on `TestChimeEndToEnd` (deviation 2); fixed.
- The plan's `TestChimeMemoryReadInjectsNotes` asks for a lexguard-blocked note to be filtered. The test uses `п1зда` and first asserts `lexguard.Check` blocks it, so it cannot pass vacuously.

## Known Stubs

None.

## Threat Flags

None. The only new surface is a user-scoped read (`ListByUser`) and a row-locked delete (`DeleteNoteByHash`) in `db/membermem`; neither is exposed to any caller yet. Plan 46-02 must pass only the asking member's own user ID to `ListByUser` (stated in its doc comment).

## Next Phase Readiness

- 46-02 can build the private `/memories` inspector on `membermem.ListByUser`, `NoteHash` and `DeleteNoteByHash`.
- 46-03 can gate room-life memory capture on `presence.Settings.RoomMemoryEnabled` and `applyPresenceRoomMemoryEnabled`.
- Run `make test-postgres-integrity` (or the two PostgreSQL-only tests named above) against a real database before verifying the phase.

## Self-Check: PASSED

- Created files exist: migration, `room_memory_migration_test.go`, `presence_room_memory_test.go` (backup and modules): found.
- Commits `f8b994b` and `c0e4461` are reachable from HEAD.

---
*Phase: 46-deeper-memory-recognition-and-transparency*
*Completed: 2026-12-08*
