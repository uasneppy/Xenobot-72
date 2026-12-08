---
phase: 46-deeper-memory-recognition-and-transparency
plan: 02
subsystem: memory
tags: [telegram, memories, privacy, callbacks, deep-link, locales, factsheet]

requires:
  - phase: 46-deeper-memory-recognition-and-transparency
    provides: membermem.ListByUser, NoteHash, DeleteNoteByHash, chatIsForgotten (plan 46-01)
  - phase: 36-personality
    provides: member notes, forget marker (chatMarkForgotten), chatForgetMemberAt
provides:
  - "/memories: the member's private inspector of the notes kept about them (MEM-02)"
  - "mem_<chat ID> deep link and mem|v1 callbacks (open, list, delete by hash, 2-tap Clear all, close)"
  - "memories_* locale keys in all 8 languages and TestMemoriesLocaleKeys"
  - "/memories listed as a Chat command in the xenopersona fact sheet"
affects: [46-03 room-life memory capture and chat_help_msg compaction]

actuals:
  tokens: 14000
  tasks: 2
  commits: 2

tech-stack:
  added: []
  patterns:
    - "Private-data inspector: live fail-closed getChatMember gate on every list, deep link and press; every DB call scoped to (named group, presser's own user ID)"
    - "Callback data names a note by an 8-hex hash, never its text"

key-files:
  created:
    - xenobot/modules/chat_memories_view.go
    - xenobot/modules/chat_memories_view_test.go
    - xenobot/i18n/memories_locale_test.go
  modified:
    - xenobot/modules/chat.go
    - xenobot/modules/chat_factsheet_test.go
    - xenobot/utils/xenopersona/factsheet.go
    - locales/en.yml
    - locales/uk.yml
    - locales/es.yml
    - locales/fr.yml
    - locales/hi.yml
    - locales/id.yml
    - locales/pt.yml
    - locales/ru.yml
    - AGENTS.md

key-decisions:
  - "A deep link payload that names no valid group (not a negative decimal chat ID) gets the same opaque unavailable text as a group the member is not in, instead of falling back to the picker; a bare /memories in private opens the picker"
  - "Group /memories sends the PM in the group's language (the same choice as private briefs); only the private command and deep link use the member's own language"
  - "The callback validates the hash shape (8 lower-case hex) in step 1, so a malformed hash is an unavailable press, not a stale one"
  - "Clear all re-reads the notes after the delete and answers memories_delete_failed when any remain, because chatForgetMemberAt only logs delete failures"
  - "Back is always drawn on a group screen (it opens the picker), not only when several groups exist, because a callback redraw does not know the group count without 20 live checks"

patterns-established:
  - "memoriesPress: one press struct answers the query exactly once (answer first, then the slow redraw)"

requirements-completed: [MEM-02]

duration: ~45min
completed: 2026-12-08
status: complete
plan_head_before: 4bab59dfed90042d18fe813e12a28712aa99173e
plan_head_after: 5f729fd49dad8a95e900119e715bba3f6605db75
---

# Phase 46 Plan 02: Private /memories inspector Summary

**`/memories` lets a member see and prune the notes the bot keeps about them, only in their own private chat and only for groups a live `getChatMember` proves they are still in, with hash-addressed single-note delete buttons and a forget-marker-protected two-tap Clear all.**

## Performance

- **Duration:** ~45 min (start time was not captured at spawn; estimated)
- **Completed:** 2026-12-08
- **Tasks:** 2
- **Files modified:** 15 (3 created)

## Accomplishments

- `chat_memories_view.go`: `/memories` through `helpers.WrapCommand` (`Disableable`, checks its own name, works whatever the owner's switches say, like `/forgetme`). In a group it never posts a note or a count: it sends that group's inspector to the member's private chat and says so, or, when the private chat is unreachable or membership cannot be proved, answers with a `https://t.me/<bot>?start=mem_<chat ID>` URL button. All replies are sent inside the handler.
- `RegisterDeepLinkHandler("mem_", ...)` with strict payload parsing (negative decimal chat ID, at most 20 characters) that authorizes nothing; `mem|v1` callbacks check, in order: a private chat that is the presser's own, exactly the action's fields (`a` with `p`, `c` or `c`+`h`), the 8-hex hash shape, then a live membership check for any action that names a group. The query is answered exactly once.
- Delete buttons are `🗑 N`, four to a row, carrying `mem|v1|a=d&c=<chat>&h=<8hex>` (38 bytes at a 14-digit chat ID, far under 64); the delete is the row-locked `membermem.DeleteNoteByHash` and a second tap answers `memories_note_stale`. Clear all is `a=q` then `a=y`: `chatMarkForgotten` runs before `chatForgetMemberAt` deletes the notes, follow-ups and reminders of that one group.
- Notes are lexguard-filtered (`chatFilterLexClean`) and HTML-escaped before display; a blocked note is never shown but Clear all still deletes it. Logs carry chat and user IDs and the error class only.
- 16 `memories_*` keys in all 8 locales plus `TestMemoriesLocaleKeys` (exact key coverage, ceilings, markup, printf verbs, placeholders).
- `xenopersona/factsheet.go` moves `/memories` from Settings to the Chat commands (`FactSheetModuleNames` stays 32); `chat_factsheet_test.go` drops `memories` from the non-command topic loop.

## Task Commits

1. **Task 2 (landed first): `memories_*` locale keys and guard test** - `0c561bc` (feat)
2. **Task 1: `/memories` inspector, deep link, callbacks, factsheet, tests** - `5f729fd` (feat)

The order is reversed from the plan on purpose: the Task 1 tests render the real locale texts, so the keys had to exist at the Task 1 commit.

**Plan metadata:** committed with this SUMMARY (docs).

## Verification Run

- `go test -tags testtools -race -count=1 ./xenobot/i18n ./xenobot/utils/xenopersona`: pass (i18n 80 s).
- `go test ... -run '^(TestMemories|TestXenopersonaFactSheetMatchesRegistry|TestCommandRepliesStayInsideTheHandler|TestNoRawNewCommand|TestDisableRefusesNamesThatHaveNoCheck|TestForgetMeCommand|TestChatForgetMember|TestModulesRecordTheirCommands|TestHelpModuleNamesExist|TestChatWatcherGroupReachedByMention|TestEventEngineCallers|TestPMCopyCallers|TestBotCommandNameMatchesGotgbot|TestNewDispatcherWrapsCommandDeletion)' ./xenobot/modules`: pass.
- `TestLocaleStyle`, `TestLocalePlaceholdersMatchOtherLanguages`, `TestHelpPagesKeepTheirCommands`, `TestChatKeyLiteralsExist` pass (inside the full i18n run). `make check-translations`: all present. `make check-docs`: no drift (no `make generate-docs` needed).
- `CGO_ENABLED=0 go build ./...`: pass.
- Mutation check: letting a `left` status count as a member makes all four `TestMemories*` tests fail.
- Scan of the changed `.go` files for raw zero-width and format characters (lint ST1018): none.
- NOT run: `golangci-lint` (binary built for go1.25 cannot read the go1.26 config). No PostgreSQL-only test was added by this plan, so none was run; the new tests use the SQLite harness.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] `chatPaced` has no chat argument**
- **Issue:** The plan calls `chatPaced(ctx, chatID, ...)`; the real signature is `chatPaced(ctx, call)`.
- **Fix:** Called it without a chat ID. No behaviour change.

**2. [Rule 2 - Docs invariant] AGENTS.md**
- **Issue:** AGENTS.md must record new rules in the same commit.
- **Fix:** Added a `P46-02 (/memories)` bullet after P36-05 under the Chat memories rules. `AGENTS.md` is not in the plan's `files_modified`.
- **Committed in:** `5f729fd`

**3. [Deviation - plan wording] Invalid deep-link payload and Back button**
- A payload that does not parse (or is `>= 0`) answers the opaque unavailable text instead of falling back to the group list, which matches the plan's "fail closed" truth. A bare `/memories` in private opens the picker (or the one group directly).
- Back is always drawn on a group screen rather than only when several groups exist (see key-decisions).
- `memHandlerTimeout` is 10 s, not the plan's 5 s: up to 20 sequential paced live checks at network latency would not fit in 5 s.

**4. [Process] TDD discipline: no separate RED commits**
- Both tasks are `tdd="true"`; tests were written with the implementation and committed together, as in 46-01. Tests were checked by mutation instead (above).

### Out-of-scope files touched

- `AGENTS.md` (above) only. `docs/` needed no regeneration.

**Total deviations:** 1 blocking fix, 1 docs invariant, 2 plan-wording choices, 1 process note.
**Impact on plan:** None on the delivered behaviour; the privacy and fail-closed requirements are met as written.

## TDD Gate Compliance

No `test(46-02)` RED commits exist; each task is a single `feat(46-02)` commit with tests and implementation together. Flagged per the gate rules.

## Issues Encountered

- The first run failed two assertions of my own tests: an uppercase hash reached `DeleteNoteByHash` and answered "stale" (fixed by validating the hash shape in step 1), and the "another member's Yes" case pressed from the member's own private chat, which legitimately acts on that member's own data (the test now presses in the other member's chat).

## Known Stubs

None.

## Threat Flags

None beyond the plan's register. T-46-05 to T-46-10 are mitigated as planned: no note or count in a group (`TestMemoriesGroupNeverLeaksNotesAndLinksPM`), live fail-closed membership (`TestMemoriesPMFailClosedMembership`), private-chat and own-ID checks with scoped deletes (`TestMemoriesDeleteNoteByHashAndStalePress`), escaping and lexguard filtering, marker-before-delete (`TestMemoriesClearAllConfirmationAndForgetMarker`), zero-PII logs (`TestMemoriesLogsCarryIDsOnly`), and a 20-group cap under a 10 s bound.

## Next Phase Readiness

- 46-03 can build room-life capture on `presence.Settings.RoomMemoryEnabled` and extend `chat_help_msg` and the fact sheet. `chat_help_msg` was deliberately not edited here (it belongs to 46-03) and does not yet mention `/memories`; `TestXenopersonaFactSheetMatchesRegistry` and `TestHelpPagesKeepTheirCommands` pass without it.

## Self-Check: PASSED

- Created files exist: `chat_memories_view.go`, `chat_memories_view_test.go`, `memories_locale_test.go`: found.
- Commits `0c561bc` and `5f729fd` are reachable from HEAD.
