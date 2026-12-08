---
phase: 38-remembers
verified: 2026-12-02T00:20:00Z
status: human_needed
score: 16/16 must-haves verified
covered_files: [".planning/phases/38-remembers/38-01-PLAN.md",".planning/phases/38-remembers/38-01-SUMMARY.md",".planning/phases/38-remembers/38-02-PLAN.md",".planning/phases/38-remembers/38-02-SUMMARY.md",".planning/phases/38-remembers/38-03-PLAN.md",".planning/phases/38-remembers/38-03-SUMMARY.md",".planning/phases/38-remembers/38-04-PLAN.md",".planning/phases/38-remembers/38-04-SUMMARY.md",".planning/phases/38-remembers/38-05-PLAN.md",".planning/phases/38-remembers/38-05-SUMMARY.md",".planning/phases/38-remembers/38-06-PLAN.md",".planning/phases/38-remembers/38-06-SUMMARY.md",".planning/phases/38-remembers/38-07-PLAN.md",".planning/phases/38-remembers/38-07-SUMMARY.md",".planning/phases/38-remembers/38-08-PLAN.md",".planning/phases/38-remembers/38-08-SUMMARY.md",".planning/phases/38-remembers/38-09-PLAN.md",".planning/phases/38-remembers/38-09-SUMMARY.md",".planning/phases/38-remembers/38-10-PLAN.md",".planning/phases/38-remembers/38-10-SUMMARY.md",".planning/phases/38-remembers/38-11-PLAN.md",".planning/phases/38-remembers/38-11-SUMMARY.md",".planning/phases/38-remembers/38-12-PLAN.md",".planning/phases/38-remembers/38-12-SUMMARY.md",".planning/phases/38-remembers/38-13-PLAN.md",".planning/phases/38-remembers/38-13-SUMMARY.md",".planning/phases/38-remembers/38-14-PLAN.md",".planning/phases/38-remembers/38-14-SUMMARY.md",".planning/phases/38-remembers/38-15-PLAN.md",".planning/phases/38-remembers/38-15-SUMMARY.md",".planning/phases/38-remembers/38-16-PLAN.md",".planning/phases/38-remembers/38-16-SUMMARY.md",".planning/phases/38-remembers/38-17-PLAN.md",".planning/phases/38-remembers/38-17-SUMMARY.md",".planning/phases/38-remembers/38-18-PLAN.md",".planning/phases/38-remembers/38-18-SUMMARY.md",".planning/phases/38-remembers/38-19-PLAN.md",".planning/phases/38-remembers/38-19-SUMMARY.md",".planning/phases/38-remembers/38-20-PLAN.md",".planning/phases/38-remembers/38-20-SUMMARY.md",".planning/phases/38-remembers/38-21-PLAN.md",".planning/phases/38-remembers/38-21-SUMMARY.md",".planning/phases/38-remembers/38-22-PLAN.md",".planning/phases/38-remembers/38-22-SUMMARY.md",".planning/phases/38-remembers/38-23-PLAN.md",".planning/phases/38-remembers/38-23-SUMMARY.md",".planning/phases/38-remembers/38-24-PLAN.md",".planning/phases/38-remembers/38-24-SUMMARY.md","Makefile","locales/en.yml","locales/es.yml","locales/fr.yml","locales/hi.yml","locales/id.yml","locales/pt.yml","locales/ru.yml","locales/uk.yml","main.go","migrations/20261205120000_add_remembers.sql","xenobot/db/backup/backup.go","xenobot/db/backup/types.go","xenobot/db/followup/repository.go","xenobot/db/grouplore/repository.go","xenobot/db/membermem/repository.go","xenobot/db/models/chat_followup.go","xenobot/db/models/chat_group_lore.go","xenobot/db/models/chat_presence.go","xenobot/db/presence/remembers.go","xenobot/db/presence/repository.go","xenobot/modules/chat.go","xenobot/modules/chat_chime.go","xenobot/modules/chat_followup_worker.go","xenobot/modules/chat_followup_worker_testtools.go","xenobot/modules/chat_log.go","xenobot/modules/chat_lore.go","xenobot/modules/chat_memory.go","xenobot/modules/chat_prompt.go","xenobot/modules/chat_run.go","xenobot/modules/chat_settings.go","xenobot/modules/chat_watch.go","xenobot/modules/greetings.go","xenobot/modules/presence.go","xenobot/modules/settings_presence.go","xenobot/modules/settings_presence_personality.go","xenobot/modules/settings_presence_remembers.go","xenobot/utils/chatprompt/followup.go","xenobot/utils/chatprompt/lore.go"]
covered_digest: "v4:sha256:c3145f20fd8cd606cbaf05b9d8fc27faea09644269a1b49d62d902c990ebf607"
behavior_unverified: 0
overrides_applied: 0
coincidental_reliance_items:
  - truth: "FUP-02/RET-02: a /forgetme or seen leave whose delete failed is still honoured by the follow-up worker"
    reason: undeclared-precondition
    harden: "checkForgotten compares the row's created_at (insert time) with the forget marker, so a row inserted by a writer that raced the forget (passed its pre-write check, forget landed before the insert) is protected only by chatMemoryUndoIfForgotten; if that delete also fails the member is asked anyway (two faults). Store the source message's Telegram date on the row and compare that with the marker."
human_verification:
  - test: "Turn Conversations, Message log and Lore on in one live group, let 150+ messages accumulate, then read the lore list on the Remembers sub-page"
    expected: "Items are group-level (running jokes, shared events, decisions), name no member (including names of people absent from the 1000-entry log ring), hold no private fact, link, handle or instruction"
    why_human: "The Go filter only catches first names present in the ring and a regex deny-list; namelessness and publicness are model behaviour (design 'Not verifiable offline', P38-09 residual limit)"
  - test: "Address the bot in a group with lore stored, on and off topic"
    expected: "A lore item is used at most once and only when it clearly fits; the bot never says it keeps notes"
    why_human: "Callback taste is model behaviour; fakes only prove the item reaches the user text"
  - test: "With Memories and Follow-ups on, tell the bot in uk, ru and en 'I have an exam on Friday' (25+ runes) on different weekdays"
    expected: "One chat_followups row with event_on = the correct Friday in the group's zone, nothing for health/money/another person/vague dates"
    why_human: "Weekday resolution and topic refusal are model extraction; Go only checks the date range and filters"
  - test: "Leave the row to come due in a group whose zone is far from UTC"
    expected: "Exactly one in-character question the day after, between 09:00 and 21:00 local, as a reply to the original message, the member notified without an @-mention"
    why_human: "Live Telegram notification behaviour for replies and real timezone window cannot be proved by fakes"
  - test: "Read the follow-up line itself"
    expected: "Short, persona-consistent, in the group's language, asks how it went"
    why_human: "Tone and language quality of generated text"
audit_acknowledged:
  milestone: v1.6
  at: 2026-12-08
  status: human_needed
---

# Phase 38: Remembers Verification Report

**Phase Goal:** In a group that opts in, the bot remembers what the group shared and what a member said was coming: it keeps a short lore notebook that names nobody, brings an item back only when it clearly fits, and asks once how a member's dated plan went, while a member who leaves or opts out leaves nothing behind.
**Verified:** 2026-12-02T00:20:00Z (HEAD 6751134)
**Status:** human_needed
**Re-verification:** No (initial verification; the 38-REVIEW gap-closure plans 38-20..38-24 are regression-checked below)

SAFE-01 is judged against the owner-ruled corrected wording (tables never exported/imported/copied; a presence `/reset` deletes them; an import that writes a switch off, or turns it on from off, deletes or empties that switch's data). ROADMAP success criterion 5 carries the same stale "stay out of ... reset" wording and was judged the same way.

## Goal Achievement

### Observable Truths (Roadmap success criteria + requirements)

| # | Truth | Status | Evidence |
|---|-------|--------|----------|
| SC1/LORE-01 | Lore written from the log by a rare budgeted lane: >=150 counted msgs, 6 h cooldown, 3/local day, no Redis call when off, inert without Redis | VERIFIED | `chat_lore.go:90-143` (Lua gate resets counter/starts cooldown/counts day before the job; `chatLoreAfterLog` returns before any Redis call unless conv+log+lore on and not Staff Group); hook `chat_log.go:474-476` new messages only; lane `chat_lore.go:204-245` joins `chatJobs/chatDraining/chatContext`; budgets `lore:b` 2/40 `chat_lore.go:427`. Tests `TestChatLoreGate`, `TestChatLoreJob`, `TestShutdownEndsChatLore` PASS |
| LORE-02 | <=20 group-level items, no name/link/handle/ID/instruction | VERIFIED (Go side) | `chatLoreAcceptItems` `chat_lore.go:269-294` (sanitize, `@<>`, 7 digits, whole-word first names of the whole ring `chat_lore.go:384-395`, instruction regex `:193`); `grouplore.Normalize`; `TestChatLoreAcceptItems` PASS. Model-side namelessness -> human |
| SC1/LORE-03 | Lore only in USER text behind untrusted header; byte-identical when off/empty | VERIFIED | `chat_prompt.go:277`, `chat_chime.go:487` wrap user text only; `chatprompt/lore.go:108-135` returns `user` unchanged with no item; `chatLoreFor` gates `chat_lore.go:38-58`; `TestChatBuildRequestLore`, `TestChimeRequestLore`, `TestLoreSection`, `TestRemembersRequestIsMinimal` PASS |
| LORE-04/SC4 | Admins read lore read-only and clear it; in-flight run never undoes a Clear | VERIFIED | `pl` view `settings_presence_remembers.go:434-452` (writes nothing), Clear `pq/pj` `:386-431`; CAS on items+last_log_id `grouplore/repository.go:86-130`, monotonic `ClearTx` `:150-167`, fresh switch re-read before write `chat_lore.go:466`; `TestGroupLoreReplaceIf` (PG), `TestChatLoreJob`, `TestSettingsRememberClear`, `TestSettingsRemembersLoreView` PASS |
| SC2/FUP-01 | Dated own plan stored durably, 3/member, 20/group, 1 per member-day, never forbidden topics; needs owner Memories + admin Follow-ups | VERIFIED (Go side) | Extraction rides the one writer call `chat_memory.go:420-457`; Go rules (today..+60d, notes filter) `:193-223`; caps + unique key in one tx `followup/repository.go:114-159`; double fresh switch read `chat_memory.go:481,515-524`; off-path request bytes unchanged (diff of `:264-271`). `TestChatMemoryFollowupExtraction`, `TestFollowupAdd`, `TestChatFollowupsOn` PASS. Topic refusal is model -> human |
| SC2/FUP-02 | Asked once, day after, 09-21 local, reply to source, `AllowSendingWithoutReply` false, no @-mention, never after leave/forgetme/switch off | VERIFIED | due = next day 10:00 `chat_memory.go:185-187`; window `chat_followup_worker.go:378-387`; switches/forget/member/audience checks `:332-423`; reply via `chatSendReply` with `allowMissingReply` zero `chat_send.go:111`; `chatFilterReplyMax` neutralises @; deleted source -> drop `:538`. `TestFollowupWorkerSends/Window/Drops/ForgottenMember` PASS |
| SC2/FUP-03 | Survives restart/2nd replica; no new drain; failure/unknown send/shutdown never asks twice | VERIFIED | conditional `ClaimDue` `followup/repository.go:175-207`, stale release 10 min, `Take` before send `chat_followup_worker.go:516-545`, `Restore` only on 429/pacer refusal; loop under `chatContext()` + `chatJobs` `:144-228`; started in `main.go:525`. `TestFollowupClaimOneWinner` (PG), `TestFollowupWorkerNeverTwice/TakeFails/TwoReplicas/Stale/NoRedis`, `TestShutdownEndsFollowups` PASS |
| SC3/RET-01 | Leave/kick deletes notes + follow-ups; notes expire after 180 idle days; Touch never revives | VERIFIED | `greetings.go:1036` (chat_member leave/kick) and `:1180` (service message), `chatForgetMemberAt` `chat_memory.go:249-260`; lazy expiry + guarded `Touch` `membermem/repository.go` (`stale`, `Touch` WHERE `updated_at >= now-IdleExpiry`). `TestChatForgetMember`, `TestMemberMemoryIdle`, `TestMemberMemoryTouchStale`, `TestChatMemoryStaleNotesStayExpired` PASS |
| SC3/RET-02 | /forgetme deletes follow-ups and says so; owner Memories/Conv off delete follow-ups; Conv/Log off delete lore; admin Off deletes; no resurface on next On | VERIFIED | `chat.go:181-195` (marker first, both deletes, honest answer); `chat_settings.go:193-202,255-258,276-279` (failed delete = failed save); `applyPresenceDataSwitch` wipe-before-On / wipe-after-Off `presence.go:679-705`; CR-01 marker + pre/post-write checks `chat_memory.go:302-334,391,475,488,509`. `TestForgetMeCommand`, `TestChatMemoryForgetRace`, `TestApplyChatMemories`, `TestApplyChatLog`, `TestApplyPresenceRemembers` PASS |
| SC4/SET-01 | Private `pm` sub-page from Personality; `lo`,`fu`,`pq`,`pj`,`pl`; owner gates; Off always works; hidden in Staff Group; 8 locales, 64-byte, 8 rows | VERIFIED | `settings_presence_remembers.go:66-107,278-370`; page `pr` `PrivateOnly` `settings_presence.go:183`; group/Staff refusal on every handler; `TestSettingsRemembers*`, `TestPhase38Codes`, `TestPhase38ViewCode`, `TestPhase33Codes`, `TestSettingsStaffPrivacy` PASS |
| SC5/SAFE-01a | Logs carry IDs/error classes/counts only | VERIFIED | Phase 38 lines log IDs + `chatErrorClass`/`chatRedisErrClass`; `TestRemembersLogsCarryIDsOnly`, `TestChatMemoryLogsCarryIDsOnly` PASS (see Info: `%v` DB errors in `chat_settings.go`) |
| SC5/SAFE-01b | Tables never exported/imported/copied; reset deletes; import switch-off deletes, off->on empties | VERIFIED | `backup.go` exports only the two booleans (`types.go:267-269`, omitempty); `clearPresence` deletes both tables; `importRemembersData` `backup.go:1600-1623`; `copy_settings.go` untouched (empty diff). `TestBackupPresenceRemembers`, `TestBackupPresenceRemembersData` (SQLite + PG), `TestCopySettingsMirrorAndExclusions` PASS |
| SC5/SAFE-01c | No new handler group, shutdown drain or command | VERIFIED | No `NewBotCommand/WrapCommand/AddHandlerToGroup/Register*Drain/handlers.New` added in production diff; lane and loop join `StopChat` |
| SC5/SAFE-01d | Every new setting off by default | VERIFIED | migration `BOOLEAN NOT NULL DEFAULT FALSE`, model tags without `default:` (`chat_presence.go:43-44`); `TestRemembersMigrationDefaults` (PG), `TestRemembersSettingsOldCache` PASS |
| SC5 | Without Redis lore inert and follow-ups wait | VERIFIED | `chatLoreGate` nil client false; `runFollowupCycle` claims nothing without Redis `chat_followup_worker.go:194`; `TestFollowupWorkerNoRedis` PASS |
| SC5 | PG integrity tests in Makefile | VERIFIED | `Makefile:76-79` lists the 3 tests and `./xenobot/db/grouplore ./xenobot/db/followup`; all 3 PASS on local PostgreSQL 16 |

**Score:** 16/16 truths verified (0 present, behavior-unverified). Model-quality aspects routed to human verification.

### Gap-closure regression check (5f4ad23..HEAD)

| Commit | Finding | Result |
|---|---|---|
| cdfa9ae, 12e459e | CR-01 forget race | Marker written before deletes (`/forgetme` always; leave when memories on); writer checks at start, before write, undo after write; worker drops rows created <= marker. No regression found; residual double-fault noted above |
| 70e1a83 | WR-01 Touch | Touch guarded by `updated_at >= now-IdleExpiry`; correct |
| f719a24, 8efee8b | WR-02 sent twice | `Take` before send, `Restore` only on 429/`ErrRateLimited`; `StillHeld` no longer used in production |
| 1688c90 | WR-03 reset/import | Correct per corrected SAFE-01; transactional |
| 1c37348 | WR-04 page cap | fr/es/pt notices shortened, lore/follow-up/leave/180-day disclosure retained; fit test broadened to every stored mask x 3 server setups, neutral `test-owner/test-model` |

Test integrity: only the mandated assertion swap in `remembers_safety_test.go`; no `^-func Test` removed; only `t.Skip` added is the allowed PostgreSQL-only migration test; no `TestLegacy*` file touched; no real model name in new test lines; `copy_settings.go` untouched.

### Behavioral Spot-Checks / Commands

| Command | Result |
|---|---|
| `CGO_ENABLED=0 go build ./...` | PASS |
| `go vet -tags testtools ./xenobot/... .` | PASS |
| Phase 38 `-run` pattern on `./xenobot/modules` (59 top-level tests) | PASS |
| Extra related module tests (32 top-level incl. `TestChatBuildRequestLore`, `TestCommandRepliesStayInsideTheHandler`, `TestChatWatchSharesPresenceReads`, `TestSettingsStaffPrivacy`, `TestCopySettingsMirrorAndExclusions`) | PASS |
| `go test . ./xenobot/db/... ./xenobot/utils/chatprompt ./xenobot/i18n` (SQLite) | PASS (50 packages) |
| PG: `./xenobot/db/migrations ./grouplore ./followup ./membermem` | PASS |
| PG: `./xenobot/db/backup` | 1 FAIL: `TestAdminImportBlacklistModeStaysEffective` (FK 23503 in its own seed; file untouched since 72a79ba, not in the integrity list) - pre-existing, out of scope. Phase 38 and integrity tests (`TestAllModulesRoundTripEveryMeaningfulField`, `TestBackupPresenceRemembers*`) PASS |
| `make check-translations` / `make check-docs` | PASS / PASS |
| `golangci-lint run --new-from-rev=origin/main ./xenobot/...` | PASS (0 issues) |
| Locale parity: 21 new/changed keys in all 8 files | PASS |
| CI on 6751134 | all 16 check runs completed, CI Success |

### Anti-Patterns Found

None blocking. No TODO/FIXME/placeholder; every goroutine recovers; no swallowed DB error on a state-changing path.

| File | Line | Pattern | Severity | Impact |
|---|---|---|---|---|
| xenobot/db/followup/repository.go | 211 | `StillHeld` exported with no production caller after WR-02 | Info | Dead code; design still names it |
| xenobot/modules/chat_settings.go | 183-314 | `%v` of DB error in logs | Info | Existing file pattern; no member content (parameterised SQL) |
| xenobot/modules/settings_presence_remembers.go | 240, 336 | `%v` of DB error | Info | Same |
| xenobot/modules/chat_followup_worker.go | 341 | `presenceIsStaffGroup` fails closed -> transient DB error drops a follow-up permanently | Info | Safe direction, loses the row |
| xenobot/modules/chat_followup_worker.go | 521-545 | Admin Follow-ups Off then On inside the seconds between `Take` and a 429 `Restore` resurfaces the row | Info | Narrow window |
| xenobot/modules/chat_followup_worker.go | 533 | A send cut off by the job deadline or shutdown after `Take` drops the row | Info | Documented in AGENTS (WR-02), lost not twice |

### Human Verification Required

See frontmatter `human_verification` (5 items: lore namelessness/publicness live, callback taste, "Friday" resolution across languages, live timezone window and reply notification without @-mention, tone of the follow-up line).

### Documentation drift (not blocking)

- `.planning/REQUIREMENTS.md` SAFE-01 and `.planning/ROADMAP.md` Phase 38 success criterion 5 (and the "Planning notes: Data" line) still say the tables stay out of "reset"; both need the corrected SAFE-01 wording.
- Design `docs/superpowers/specs/2026-11-29-phase-38-remembers-design.md` still describes `StillHeld` re-check then `Complete` after the send (code: `Take` before, `Restore` on 429) and `pl` pages 1..4 (code/AGENTS: 1..9).
- `AGENTS.md` (~L4007) says a forget "whose delete failed is still honoured": true for single faults only (see coincidental_reliance_items).

### Gaps Summary

No gaps. Every requirement and success criterion is implemented, wired and covered by passing tests (SQLite, PostgreSQL integrity and CI). Remaining items are live-model and live-Telegram qualities that only a real group can show.

---

_Verified: 2026-12-02T00:20:00Z_
_Verifier: Claude (gsd-verifier)_
