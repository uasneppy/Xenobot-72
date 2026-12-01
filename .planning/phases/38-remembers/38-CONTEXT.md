# Phase 38: Remembers - Context

**Gathered:** 2026-12-01
**Status:** Ready for planning
**Source:** PRD Express Path (`docs/superpowers/specs/2026-11-29-phase-38-remembers-design.md`, owner-approved 2026-12-01 including P38-07 and P38-09; reviewed against the code by Opus 5.5, see its "Review notes (Opus)")

<domain>
## Phase Boundary

In a group that opts in, the bot remembers what the group shared and what a member said was coming. It keeps a short lore notebook that names nobody, brings an item back only when it clearly fits, and asks once how a member's dated plan went. A member who leaves, types `/forgetme` or whose owner/admin switch is turned off leaves nothing behind. Everything is off by default behind the existing Owner and admin consent.

Requirements: `LORE-01`, `LORE-02`, `LORE-03`, `LORE-04`, `FUP-01`, `FUP-02`, `FUP-03`, `RET-01`, `RET-02`, `SET-01`, `SAFE-01`.

Out of this phase: Phases 39 and 40, the v3.5.0 version bump (separate bump-only PR), any member-facing `/remember` command, cross-group memory, any new command, handler group or shutdown drain.

</domain>

<decisions>
## Implementation Decisions (all LOCKED: the design document wins on any detail)

### Storage (migration `migrations/20261205120000_add_remembers.sql`)
- `chat_group_lore` (`chat_id` PK, `items` text at most 4000 chars one per line, `last_log_id`, `updated_at`) and `chat_followups` (`id`, `chat_id`, `user_id`, `message_id`, `thread_id`, `what` 1..200, `event_on` text `YYYY-MM-DD`, `due_at`, `state` pending|acting, `claim_token`, `claimed_at`, `attempts`, `created_at`; unique `(chat_id, user_id, event_on)`; partial indexes on due/acting). Plus `chat_presence.lore_enabled` and `followups_enabled` (`BOOLEAN NOT NULL DEFAULT FALSE`, msgpack `lo`/`fu`, no GORM `default:` tag).
- Read fresh, never cached, no foreign keys, never in backup/export/import/reset/Copy Settings (`copy_settings.go` untouched); `PresencePortableBackup` carries the two switches.

### Lore (LORE-01..04)
- Gate on the log watcher's write (Redis Lua, `{chat}` hash tag): at least 150 new messages, 6 h apart, 3 runs a day; needs owner Conversations + Message log + admin Lore switch + configured provider; inert without Redis.
- Lane joins `StopChat` (`chatJobs`, `chatDraining`, `chatContext()`); input: newest 200 log entries above `last_log_id`, at most 12,000 runes; output strict `{"lore":[...]}`, at most 20 items of 160 runes; `LoreMaxTokens` 3000; budgets family `lore:b`; failures never a provider failure of the group.
- P38-09: lore names and describes no member (instruction plus a Go filter on first names in the lines read); group-level public items only; Go filter drops links, handles, angle brackets, long digit runs and instruction words; compare-and-swap includes `last_log_id`; Clear never undone by an in-flight run.
- Callbacks: lore goes in the USER text (not the dynamic block) of conversation replies and chime-ins as untrusted background, used at most once, never announced; byte-identical requests with lore off or empty; member notes still never reach chime-ins.

### Follow-ups (FUP-01..03)
- Extracted by the Phase 36 notes writer when follow-ups are on AND the owner's Memories switch is on (second static instruction; writer dynamic text gains the weekday only when on). Own dated plans only, narrow list (exam/test, trip, event/concert/match, launch/presentation/deadline); never health, money, law, relationships, family, grief, politics, religion, job search, another person or a vague date. Go computes the date from the group's zone; past or over 60 days refused.
- At most 3 open per member, 20 per group, one per member per day. `due_at` = day after the event at 10:00 group time inside the 09:00-21:00 window.
- Worker `StartFollowupWorker` (tick 60 s, started in `postInit` after `StartDeletionWorker`, context from `chatContext()`, rows counted in `chatJobs`): conditional claims, 10-minute stale release, 4-minute cycle guard, per-row order lockdown, window, live member check, audience, gap 30 min, daily cap 3, hourly budgets 1/4/60 (`fu:b`), `StillHeld` re-check right before sending.
- Delivery: one in-character line as a REPLY to the creating message (`AllowSendingWithoutReply` false), no @-mention; message gone -> row dropped; unknown send outcome -> row deleted (never twice); 429/pacer refusal -> retried; never a canned error line; three attempts then dropped; the line is not written to the transcript, only its ID is remembered so a reply to it is a conversation.

### Retention and control (RET-01..02)
- Leave (chat_member leave/kick or `left_chat_member` service message) deletes the member's notes and follow-ups; notes idle 180 days expire (refreshed by `Touch`, stale row treated as absent). `/forgetme` also deletes follow-ups and says so. Enabling lore/follow-ups clears leftovers; disabling deletes data; owner Conversations Off or Message log Off deletes lore (a failed delete is a failed save); owner Memories/Conversations Off deletes follow-ups.

### Settings (SET-01) and safety (SAFE-01)
- Private sub-page `pm` from the Personality page row (`[1 1 1 2 2 1 2]` becomes eight rows): Lore and Follow-ups switches (enabling needs the owner switches; Off always works), counts, Clear lore two-tap card, read-only lore list (P38-07: own droppable plan, 6 per page). `PrivateOnly`, hidden in a Staff Group, every `Validate` requires the private owner field `c`, writes `settingsRightChangeInfo`, opening `settingsRightAdmin`; 64-byte callbacks and 8-locale fit; `len(settingsPages) == 31` and `settingsMainOwnerRows == 17` unchanged.
- Disclosure goes on the Settings notices and the `/forgetme` reply (`chat_help_msg` is full: Spanish 4087/4096). Logs carry chat/user IDs, error classes and counts only. No new drain, handler group or command: the 70 s webhook worst case and `stop_grace_period: 75s` are unchanged.
- Owner rules: Opus 5.5 plans, researches and reviews; Sonnet 5.5 executes; TDD red first; goldens never re-recorded; `xenobot/modules` tests stay light.

### Claude's Discretion
- Exact file split of new helpers inside the paths named by the 20-task plan; test fixture names beyond those named; the wording of non-UI log lines (IDs only).
- Wave grouping of the plan tasks, as long as every task keeps its dependencies and its exact text.

</decisions>

<canonical_refs>
## Canonical References

**Downstream agents MUST read these before planning or implementing.**

### Design and task source
- `docs/superpowers/specs/2026-11-29-phase-38-remembers-design.md` - the approved design (locked decisions, review notes, numbers)
- `docs/superpowers/plans/2026-11-29-phase-38-remembers.md` - the Opus-written 20-task plan: exact files, interfaces, failing tests, verbatim prompts/SQL/Lua, locale texts, commit steps. Plans must carry its task text verbatim.
- `AGENTS.md` - binding rulebook (Startup and shutdown, Handlers/Chat module bullet, Callbacks `settings|v1`, Data, Migrations, Go rules, Testing; Phase 36 and 37 bullets are the direct predecessors)

### Predecessor code and docs
- `docs/superpowers/specs/2026-11-28-phase-37-speaks-up-design.md` - chime-in lane, gate and settings page patterns
- `xenobot/modules/chat_memory.go`, `xenobot/db/membermem/repository.go`, `xenobot/utils/chatprompt/memory.go` - the notes writer lane Phase 38 extends
- `xenobot/modules/chat_chime*.go`, `chat_log.go`, `chat_history.go`, `chat_converse.go`, `chat_prompt.go`, `chat_run.go` - request building, log ring, conversation lane
- `xenobot/modules/deletion_worker.go`, `xenobot/db/deletion/queue.go` - the DB-driven worker and conditional-claim pattern the follow-up worker copies
- `xenobot/modules/settings_presence*.go`, `settings_list*.go`, `settings_reasons.go` - sub-page and list engine patterns
- `xenobot/modules/greetings.go` (`leftMember`, `cleanService`), `xenobot/modules/chat.go` (`/forgetme`), `xenobot/modules/chat_settings.go` (apply functions) - retention hooks
- `main.go` (`postInit` worker wiring), `migrations/`, `xenobot/db/migrations/runner.go`, `scripts/migrate_psql.sh`, `locales/*.yml`

</canonical_refs>

<specifics>
## Specific Ideas

- Follow-up example: a member tells the bot "I have an exam on Friday"; on Saturday at 10:00 group time the bot replies to that message with one short, in-character question about how it went.
- Lore example (nameless): "someone always loses the Friday quiz", never "Bob loses...".

</specifics>

<deferred>
## Deferred Ideas

- A member-facing `/remember` command and a "what do you know about me" view (after Phase 40).
- Per-member lore purge or named lore (rejected by P38-09).
- Phases 39 and 40 (separate designs and approvals).

</deferred>

---

*Phase: 38-remembers*
*Context gathered: 2026-12-01 via PRD Express Path*
