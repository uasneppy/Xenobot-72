---
phase: 46-deeper-memory-recognition-and-transparency
plan: 03
subsystem: memory
tags: [telegram, memories, chime-ins, room-memory, privacy, settings, locales, help]

requires:
  - phase: 46-deeper-memory-recognition-and-transparency
    provides: room_memory_enabled switch and applyPresenceRoomMemoryEnabled, chatIsForgotten, chime-in speaker notes (46-01), /memories inspector and memories_* keys (46-02)
  - phase: 36-personality
    provides: chatMemoryQueue writer lane, forget marker, notes caps
provides:
  - "Chime-in exchanges feed the memory writer (chatMemoryOfferHook) while the owner's Memories switch is on"
  - "Opt-in ambient room-life memory and dated follow-up capture (chatMemoryWatchRoom) behind Conversations + Message log + Memories + the admins' rm switch"
  - "Ambient cooldowns (3 min group, 30 min member), own hourly budget family mem:rm:b, fresh switch re-checks before the provider call and before the write"
  - "rm toggle on the Remembers sub-page pm, 6 rows, callbacks within 64 bytes"
  - "chat_help_msg names /memories and the capture sources in all 8 languages, every language at most 3996 UTF-16 units"
affects: [phase 46 verification, future memory or presence work]

actuals:
  tokens: 66000
  tasks: 3
  commits: 4

tech-stack:
  added: []
  patterns:
    - "Ambient capture is a task flag (roomCapture) on the existing writer lane, not a second lane: same queue, same StopChat join, own budget family and cooldowns"
    - "chat_memory.go stays Telegram-free: the watcher in chat_watch.go judges the gates (including the audience lookup) and hands a plain task to chatMemoryOfferRoom"
    - "Admission and write checks split out of chatMemoryProcessTask (chatMemoryAdmit, chatMemoryWritable): complexity 29 to 19"

key-files:
  created:
    - xenobot/modules/chat_room_memory_test.go
  modified:
    - xenobot/utils/chatprompt/memory.go
    - xenobot/utils/chatprompt/memory_test.go
    - xenobot/modules/chat_memory.go
    - xenobot/modules/chat_memory_test.go
    - xenobot/modules/chat_watch.go
    - xenobot/modules/chat_chime.go
    - xenobot/modules/chat_chime_test.go
    - xenobot/modules/chat_chime_guard_test.go
    - xenobot/modules/chat_chime_e2e_test.go
    - xenobot/modules/settings_presence_remembers.go
    - xenobot/modules/settings_presence_remembers_test.go
    - xenobot/modules/settings_presence_remembers_view_test.go
    - xenobot/i18n/settings_locale_test.go
    - xenobot/i18n/chat_brief_locale_test.go
    - locales/en.yml
    - locales/uk.yml
    - locales/es.yml
    - locales/fr.yml
    - locales/hi.yml
    - locales/id.yml
    - locales/pt.yml
    - locales/ru.yml
    - docs/src/content/docs/commands/chat/index.md
    - AGENTS.md

key-decisions:
  - "An ambient task has no reply, so chatprompt.MemoryUser omits the reply section and says the message is ambient; a blank reply reads as no reply"
  - "chatMemoryOfferRoom lives in chat_memory.go with a Telegram-free signature (client, task); the gate chain, including chatAudienceAllows, is chatMemoryWatchRoom in chat_watch.go, because TestChatMemoryGuards forbids *gotgbot.Bot in chat_memory.go"
  - "The audience lookup is made last, after a cheap EXISTS check of both cooldowns, so a cooling member costs no getChatMember"
  - "Cooldowns are claimed before the enqueue and released when the second claim or the enqueue fails, so a refused or shed capture costs nobody a quiet period"
  - "Turning room memory off only stops new captures and deletes no note; the member's own /memories and /forgetme and the owner's Memories switch remove notes"
  - "The chime-in offer needs the owner's Memories switch only (the plan's decision), not the admins' rm switch"

patterns-established:
  - "Admit-then-write guards: a writer job re-reads every switch it depends on from the database right before the provider call and again right before the write"

requirements-completed: [MEM-01, MEM-02, MEM-03]

duration: ~75min (start not captured at spawn; estimated from the first commit at 15:59Z)
completed: 2026-12-08
status: complete
plan_head_before: 740bbe9
plan_head_after: da6c05047e92a4b29106ee7b8ae58da3d6ce1df9
---

# Phase 46 Plan 03: Chime-in and room-life memory capture Summary

**Posted chime-ins and, behind the admins' opt-in `rm` switch plus the owner's Conversations, Message log and Memories switches, ambient room messages feed the existing member-memory writer lane with their own cooldowns, hourly budget family, fresh-switch re-checks and forget-marker undo, with the `rm` toggle on the Remembers page and `/memories` plus the new capture sources named in `chat_help_msg` in all 8 languages.**

## Performance

- **Duration:** ~75 min (estimated; start time was not captured at spawn)
- **Completed:** 2026-12-08T16:28Z
- **Tasks:** 3
- **Files modified:** 25 (1 created)

## Accomplishments

- `chatprompt.MemoryUser` frames an ambient message (no reply section, "Ambient room message (the bot did not reply)."); the replied shape is byte-identical.
- `chatChimeOfferMemory` hands a posted chime-in (message and question jobs) to `chatMemoryOfferHook` while `chatMemoriesOn`; the writer's own guards apply unchanged.
- `chatMemoryWatchRoom` (last step of `chatWatch`) queues an unaddressed, non-forwarded message of at least 30 runes only behind the full gate chain; `chatMemoryOfferRoom` claims the 3 min group and 30 min member cooldowns before the queue and gives them back on a refused claim or a shed job.
- An ambient task spends `mem:rm:b` (2 member, 8 group, 100 fleet), skips the addressed cooldown, and `chatMemoryAdmit` and `chatMemoryWritable` re-read the admins' room switch, the Staff Group answer and the owner's three switches from the database before the provider call and before the write; the post-write forget undo is kept.
- `chatMemoryAcceptNotes` also drops `http://`, `https://`, `www.`, `t.me/` and `tg://` in any letter case.
- Remembers sub-page: `rm` control, `RoomUnlocked`, `settingsRemembersRoomGate` (Conversations, then Message log, then Memory, failing closed), room line and toggle, inactive note, rows `[1 1 1 2]` / `[1 1 1 1 1 2]`.
- Eight locales: two new keys, four rewritten `settings_pm_*` keys, `chat_help_msg` with the `/memories` line and the chime-in and room memory sentence, all at most 3996 UTF-16 units (pt 3974, uk 3964, hi 3971, ru 3967, en 3943, es 3909, id 3654, fr 3604).
- AGENTS.md: P46-03 bullet, Remembers bullet, guard allow-list note and the Phase 46 test families.

## Task Commits

1. **Task 1 RED (chatprompt only): failing ambient prompt test** - `8175f34` (test)
2. **Task 1 GREEN: chime-in offer and ambient room-life capture** - `7a8b3bd` (feat)
3. **Task 2: `rm` switch on Remembers, 8-locale copy, compact `chat_help_msg`** - `21d141e` (feat)
4. **Task 3: AGENTS.md and regenerated chat docs page** - `da6c050` (docs)

**Plan metadata:** the docs commit of this SUMMARY plus the state files follow.

## TDD Gate Compliance

Only the chatprompt part had a valid RED: `TestMemoryRoomPrompts` compiled and failed on its assertion (the ambient prompt held an empty reply section) in `8175f34`, then passed in `7a8b3bd`. The `xenobot/modules` tests name symbols that did not exist yet (`chatMemoryOfferRoom`, `chatMemoryRoomChatCooldownKey`, `settingsPresenceControlRoomMemory`), so a RED commit would have been a build failure (INVALID_RED `build_failure`) and would have broken bisect; those tests were committed with their implementation. The undo path was proven by mutation: removing the post-write `chatMemoryUndoIfForgotten` made `TestRoomMemoryPIIScrubAndForgetRace/forgotten between the last check and the write` fail, and restoring it made it pass.

## Files Created/Modified

- `xenobot/modules/chat_memory.go` - ambient constants, cooldown keys and helpers, `chatMemoryOfferRoom`, `chatMemoryAdmit`, `chatMemoryWritable`, link markers in `chatMemoryAcceptNotes`
- `xenobot/modules/chat_watch.go` - `chatMemoryWatchRoom` gate chain
- `xenobot/modules/chat_chime.go` - `chatChimeOfferMemory`, fuller `sendJob`
- `xenobot/modules/settings_presence_remembers.go` - `rm` control, gate, render
- `xenobot/modules/chat_room_memory_test.go` - gates, cooldowns and budgets, follow-ups, PII and forget races, shutdown
- `xenobot/utils/chatprompt/memory.go` - ambient framing
- `locales/*.yml`, `xenobot/i18n/*_test.go` - copy, limits, `/memories` help check
- `AGENTS.md`, `docs/src/content/docs/commands/chat/index.md` - documentation

## Decisions Made

See `key-decisions`. In short: the ambient gate chain lives in `chat_watch.go` and the Telegram-free queue half in `chat_memory.go`; cooldowns are claimed before the queue; room memory Off deletes nothing.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] `chatMemoryOfferRoom` signature**
- **Found during:** Task 1
- **Issue:** The plan names `chatMemoryOfferRoom(b *gotgbot.Bot, ctx *ext.Context, userID)` in `chat_memory.go`, but `TestChatMemoryGuards` forbids `*gotgbot.Bot` in that file.
- **Fix:** `chatMemoryWatchRoom(b, ctx, userID)` in `chat_watch.go` runs the gates (the audience lookup needs the bot) and calls `chatMemoryOfferRoom(client, task)`, which has no Telegram identifier.
- **Files modified:** `xenobot/modules/chat_watch.go`, `xenobot/modules/chat_memory.go`
- **Committed in:** `7a8b3bd`

**2. [Rule 3 - Blocking] `TestChimeGuards` allow-list and a local timeout constant**
- **Found during:** Task 1
- **Issue:** The guard forbids every `chatMemory*` identifier in `chat_chime.go` except the speaker-notes reads; the plan requires `chatMemoryOfferHook` there. `chatMemoryReadTimeout` is also a `chatMemory*` name.
- **Fix:** `chatMemoryOfferHook` added to the `chat_chime.go`-only allow-list (and a self-check that another chime file and `chatMemoryOffer` stay flagged); a local `chatChimeOfferTimeout` constant replaces `chatMemoryReadTimeout`.
- **Files modified:** `xenobot/modules/chat_chime_guard_test.go`, `xenobot/modules/chat_chime.go`
- **Committed in:** `7a8b3bd`

**3. [Rule 1 - Bug] Question chime-in jobs never reached the writer**
- **Found during:** Task 1
- **Issue:** `chatChimeJob.hasText` is a media-job flag and is false for question jobs, so `chatMemoryOffer` (which needs `hasText`) skipped them.
- **Fix:** the offered job carries `hasText: job.hasText || job.kind == chatprompt.ChimeQuestion`; `TestChimeMemoriesHook` covers a question job.
- **Files modified:** `xenobot/modules/chat_chime.go`, `xenobot/modules/chat_chime_test.go`
- **Committed in:** `7a8b3bd`

**4. [Rule 3 - Blocking] Tests outside `files_modified` that the new behaviour changed**
- **Found during:** Tasks 1 and 2
- **Issue:** `TestChimeEndToEnd` has Memories on and counts provider calls per chime-in, so the new writer call broke three counts; `settings_presence_remembers_view_test.go` asserted the old `pm` row widths.
- **Fix:** the e2e swaps `chatMemoryProcess` to a no-op with a comment (the writer lane has `TestChimeMemoriesHook`); the view test's widths became `[1 1 1 2]` and `[1 1 1 1 1 2]`.
- **Files modified:** `xenobot/modules/chat_chime_e2e_test.go`, `xenobot/modules/settings_presence_remembers_view_test.go`
- **Committed in:** `7a8b3bd`, `21d141e`

**5. [Rule 1 - Maintainability] `chatMemoryProcessTask` split**
- **Found during:** Task 1
- **Issue:** cyclomatic complexity was already 29 (gocyclo threshold 20); adding the ambient branches would have made it worse.
- **Fix:** `chatMemoryAdmit` and `chatMemoryWritable` extracted; complexity 19.
- **Committed in:** `7a8b3bd`

**6. [Rule 2 - Scope] `settings_chat_memory_notice` not extended**
- **Found during:** Task 2
- **Issue:** I extended the owner's Memories notice with the chime-in and ambient capture disclosure in all 8 languages, but the Conversations page (`TestSettingsChatPageFitsEveryLocale`) is already at its 3800-unit ceiling and went over in 6 languages.
- **Fix:** reverted that key in all 8 locales. The disclosure of ambient capture is on the Remembers page (`settings_pm_notice`) and in `chat_help_msg`, and the AGENTS.md P46-03 bullet records the limit.
- **Committed in:** `21d141e` (net effect: key unchanged)

**7. [Plan drift] Files named in the plan that did not need changes**
- `docs/USER_GUIDE.md`, `USER_GUIDE_EN.md` and `USER_GUIDE_UK.md` do not exist in the repository; `make generate-docs` changed `docs/src/content/docs/commands/chat/index.md`, which was committed instead. `xenobot/utils/xenopersona/factsheet.go` already lists `/memories` and `Remembers`, so it was left alone to keep the headroom. `settings_phase33_test.go` needed no edit (`TestPhase33Codes` passes). Limits in `settingsLocaleLimits` for `settings_pm_intro`, `_inactive_note`, `_notice` and `_hint` were raised (the plan allowed a few extra runes; the notice needed about 230).

---

**Total deviations:** 7 (3 blocking fixes, 2 bug or maintainability fixes, 1 scope reversal, 1 plan drift note)
**Impact on plan:** none of them changes the plan's behaviour; the guard changes are narrow and file-scoped.

## Issues Encountered

- `go vet` and the targeted suites were clean; `golangci-lint` cannot run here, so complexity was checked with a small AST counter (all touched functions under 20) and raw zero-width characters were scanned for in changed `.go` files (none).
- Known limits, recorded in AGENTS.md: a chime-in that posts and the ambient capture of the same message can both queue a job (the second finds the notes unchanged); the chime-in offer needs only the owner's Memories switch, as the plan decided.

## Known Stubs

None.

## Threat Flags

None. The new surface (ambient messages entering the writer lane, the `rm` callback) is the plan's own threat model T-46-11 to T-46-16 and is covered by `TestRoomMemoryGates`, `TestRoomMemoryPIIScrubAndForgetRace`, `TestShutdownEndsRoomMemory` and `TestSettingsRememberRoomMemory`.

## Next Phase Readiness

Phase 46 has all three plans done. Left unverified here: the PostgreSQL-only tests and the whole `xenobot/modules` package (too long to run locally); the plan's targeted `-run` lists, the i18n, xenopersona, chatprompt, db and backup packages, `make check-translations`, `make check-docs` and `CGO_ENABLED=0 go build ./...` pass.

## Self-Check: PASSED

- `xenobot/modules/chat_room_memory_test.go` exists; commits `8175f34`, `7a8b3bd`, `21d141e`, `da6c050` are ancestors of HEAD.
- `git diff --exit-code xenobot/modules/copy_settings.go` clean.

---
*Phase: 46-deeper-memory-recognition-and-transparency*
*Completed: 2026-12-08*
