# Phase 51: The Record Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Record every moderation action, post automatic ones to the group's log channel, and answer `/history` and `/why` from that record.

**Architecture:** A new table and repository (`xenobot/db/modrecords`), one module function `recordModeration` that writes a row and posts the log line, called by each punishment site after Telegram confirmed the action, and two private-chat commands that read it.

**Tech Stack:** Go 1.26, gotgbot v2, GORM/PostgreSQL (SQLite in tests), go-redis (miniredis in tests).

**Spec:** `docs/superpowers/specs/2026-12-21-phases-51-56-moderation-and-companion-design.md`, section "Phase 51" and "Shared rules".

## Global Constraints

- Read the parts of `AGENTS.md` that your files touch (grep it; it is 8,800 lines) and follow them. Update it in the same commit when a rule changes; keep additions short.
- No new Go dependency, shutdown drain, handler group or `main.go` change.
- Never edit an applied migration. New migration file names sort after `20261212120000_add_recall_and_knowledge.sql`.
- Existing request goldens (`TestLegacy*`) stay byte-identical. The only allowed change: cases of `TestLegacyLogCategoryRequests` that treat `automated` as an unknown category.
- A failed record or log post never delays, undoes or changes a punishment or its notice, beyond the 2 s write bound. It leaves one Warn line with chat and user IDs and an error class, never a name, reason or message text.
- A record is written only after Telegram confirmed the action.
- `/why` and every group-visible text never name an admin, a Staff Group or another group's admin.
- Replies are HTML; every spliced value is `html.EscapeString`-ed. New texts exist in all 8 locale files (en, es, fr, hi, id, pt, ru, uk); `uk` and `en` follow `docs/src/content/docs/contributing/locale-style.md`.
- Tests: `-tags testtools -race -count=1`, no `t.Skip`, no `t.Parallel` in `xenobot/modules`, fresh chat and user IDs, rows removed in `t.Cleanup`. Keep `xenobot/modules` tests light.
- Commits: Conventional Commits, ending with the two attribution lines given in the dispatch. Never mention a model name.

## Review Focus

- A blacklist hit that warns and reaches the limit gives exactly two rows, not three.
- A silent command (`/sban`) is recorded although it replies nothing.
- `/why` typed by a member whose name or a reason holds `<b>&` renders without breaking the message.
- A punishment Telegram refused leaves no record and no log post.
- The eleventh automatic action in a minute is recorded although it is not posted.

---

### Task 1: Storage

**Files:**
- Create: `migrations/20261221120000_add_mod_records.sql`, `xenobot/db/models/mod_record.go`, `xenobot/db/modrecords/repository.go`
- Test: `xenobot/db/modrecords/testmain_test.go`, `xenobot/db/modrecords/repository_test.go`, `xenobot/db/migrations/mod_records_migration_test.go`
- Modify: `xenobot/modules/test_harness_test.go` (AutoMigrate list), `Makefile` (`test-postgres-integrity`: test names and package), `AGENTS.md` (Data)

**Interfaces — Produces** (package `modrecords`):

```go
type Record struct {
	ID, ChatID, TargetID int64
	TargetIsChat         bool
	ActorKind            string // ActorAdmin "admin", ActorAnonAdmin "anon_admin", ActorRule "rule", ActorAI "ai", ActorStaff "staff"
	ActorID              int64
	Action, Source       string
	Practice             bool
	Reason               string
	UntilAt              *time.Time
	MessageID            int64
	CorrectedBy          int64
	CorrectedAt          *time.Time
	CreatedAt            time.Time
}
var ErrInvalid error
func Add(ctx context.Context, r Record) (int64, error)            // returns the new ID; a zero CreatedAt becomes now
func Get(ctx context.Context, id int64) (*Record, error)          // nil, nil when absent
func ListForTarget(ctx context.Context, chatID, targetID int64, offset, limit int) ([]Record, error)
func CountForTarget(ctx context.Context, chatID, targetID int64, since time.Time) (map[string]int, error) // by action; zero since = all
func ListForMember(ctx context.Context, userID int64, since time.Time, limit int) ([]Record, error)       // all chats
func Rekey(ctx context.Context, oldChatID, newChatID int64) error
func DeleteOlderThan(ctx context.Context, cutoff time.Time, limit int) (int64, error)
```

Exported constants for every action (`ActionWarn` ... ) and source (`SourceCommand` ...) named in the spec table. The spec's `corrected_*` and `practice` columns are created now and written in Phase 53.

- [ ] **Step 1: Write failing tests** in `repository_test.go`: `TestModRecordAdd` (every field round-trips; a reason of 600 runes is stored as its first 500; an unknown action, source or actor kind, a zero chat, a zero target give `ErrInvalid` and no row), `TestModRecordLists` (newest first, offset and limit, another chat's and another member's rows absent, practice rows absent from `ListForTarget`, `CountForTarget` and `ListForMember`, `since` respected), `TestModRecordRekey` (rows move, other chats' stay, same or zero ID is a no-op), `TestModRecordDeleteOlderThan` (only older rows, at most `limit`, returns the count).
- [ ] **Step 2: Run** `go test -tags testtools -race -count=1 ./xenobot/db/modrecords` — expect a build failure.
- [ ] **Step 3: Implement.** Table `chat_mod_records`, `id BIGSERIAL`, columns as in the spec, `NOT NULL` with zero defaults except `until_at` and `corrected_at`; `reason VARCHAR(500)`; indexes `idx_chat_mod_records_target (chat_id, target_id, created_at DESC)`, `idx_chat_mod_records_member (target_id, created_at DESC)` (needed by `/why`), `idx_chat_mod_records_created (created_at)`. No `CHECK` on action or source, no foreign key. Read fresh, never cached. The model has no `default:` tag.
- [ ] **Step 4: Migration tests**, modelled on `xenobot/db/migrations/recall*_test.go`: `TestModRecordsMigrationStatements` (no database) and `TestModRecordsMigrationDefaults` (PostgreSQL only; statements run twice). Add the PostgreSQL one and `TestModRecordRekey` to the Makefile target.
- [ ] **Step 5: Run** both packages, `golangci-lint run ./xenobot/db/...`; expect clean. **Commit** `feat(moderation): store a record of moderation actions`.

### Task 2: The Automatic actions log category

**Files:**
- Modify: `xenobot/db/logchannels/repository.go`, `xenobot/modules/logchannels.go`, `xenobot/modules/settings_logchannel.go`, the 8 locale files, `AGENTS.md`
- Test: existing `*logchannel*` and `*log_categor*` tests in those packages, `xenobot/i18n/settings_locale_test.go`

**Interfaces — Produces:** `logchannels.CategoryAutomated = "automated"`, included in `AllCategories` after `CategoryUser`; page control code `m`; locale key `settings_log_cat_automated` ("Automatic actions" / "Автоматичні дії").

- [ ] **Step 1: Extend tests first:** the Log channel page draws five categories (two-column grid, odd last cell alone), a press on `m` stores `cat_automated` alone, `/nolog automated` and `/log automated` work, `CategoryEnabled(row, "automated")` follows the column.
- [ ] **Step 2: Run them, expect failures. Step 3: Implement.** `settingsLogCategoryCount` becomes 5. `other` stays an unknown name. Update every text that lists the categories, in all 8 languages, and the AGENTS.md sentences that say four categories exist and that nothing writes `cat_automated`.
- [ ] **Step 4: Run** `go test -tags testtools -race -count=1 -run 'Log' ./xenobot/modules ./xenobot/db/logchannels ./xenobot/i18n`, `make check-translations`. **Commit** `feat(logchannels): bring back the automatic actions category`.

### Task 3: `recordModeration` and the log poster

**Files:**
- Create: `xenobot/modules/moderation_record.go`, `xenobot/modules/moderation_log.go`
- Test: `xenobot/modules/moderation_record_test.go`

**Interfaces — Consumes:** Tasks 1 and 2. **Produces:**

```go
type modEntry struct {
	Chat         *gotgbot.Chat
	TargetID     int64
	TargetIsChat bool
	TargetName   string // may be empty; used in the log post only
	Actor        *gotgbot.User // nil for rule, ai
	ActorKind    string
	Action, Source, Reason string
	Until        int64 // unix seconds, 0 for none
	MessageID    int64
	SkipLog      bool // the site already posts its own log line
}
func recordModeration(b *gotgbot.Bot, e modEntry) int64      // the record ID, 0 when not stored
func modActionOf(p autoPunishment) string                      // tmute -> mute, tban -> ban
func modFlushLogSummaries(ctx context.Context, b *gotgbot.Bot) // called by the hourly sweep, Task 7
```

Rules: write bound 2 s through the seam `modRecordAdd` (default `modrecords.Add`). Then, unless `SkipLog`, one post through `actionlog`: `CategoryAutomated` for `rule` and `ai`, `CategoryAdmin` otherwise, in the group's language, HTML, link previews off. Post text: `#AUTO_<ACTION>` or `#<ACTION>` on the first line, then member mention and ID, rule name, reason, end time (`formatChatTime`), `Record: #<id>` when stored. The post is still made when the row could not be stored.

Cap (automated posts only): Redis `xenobot:mod:log:{<chat>}:<unix minute>` counts posts, expiry 2 h; at most `modLogPerMinute = 10`. An action over the cap increments the hash `xenobot:mod:logskip:{<chat>}` by action (expiry 24 h) and posts nothing. The next automated post of that chat in a later minute, or `modFlushLogSummaries`, takes the hash atomically (one Lua script: read and delete) and posts one line "and N more: 30 mute, 7 delete". `modFlushLogSummaries` finds chats through the set `xenobot:mod:logskip:chats`. Without Redis every post is made.

- [ ] **Step 1: Failing tests:** `TestRecordModeration` (row fields; the admin and automated posts' exact text with a reason and name holding `<b>&`; category off posts nothing but stores; no log channel; a failing `modRecordAdd` still posts and logs one line without the reason or name; `SkipLog`), `TestModerationLogCap` (12 actions in one stopped minute: 12 rows, 10 posts; the next minute's action posts the summary once and then itself; two replicas post one summary; no Redis posts all 12; the flush posts the summary without a new action).
- [ ] **Step 2: Run, expect build failure. Step 3: Implement. Step 4: Run** `-run '^(TestRecordModeration|TestModerationLogCap)$'`, lint. **Commit** `feat(moderation): record actions and post automatic ones to the log`.

### Task 4: Manual sites

**Files:**
- Modify: `xenobot/modules/moderation.go`, `bans.go`, `mute.go`, `warns.go`, `reports.go`, and any file holding the `unrestrict` buttons, the Remove warn button and the join-request Ban button
- Test: `xenobot/modules/moderation_record_manual_test.go`

**Interfaces — Consumes:** `recordModeration`, `modEntry`.

- The pipeline records after `execute` succeeded for: ban, dban, sban, tban (`ban`), kick, dkick, skick (`kick`), mute, dmute, smute, tmute (`mute`), unban, unmute; `SkipLog` because it already posts through `actionlog.Admin`. `/kickme` and `/banme` are not recorded. A channel ban or unban has `TargetIsChat`.
- `/tban`, `/tmute` and default durations carry the end date their request used.
- `/warn`, `/dwarn`, `/swarn` record `warn` and post under `admin`; `/rmwarn` and the Remove warn button `unwarn`, `/resetwarns` `resetwarns`, both only when something was removed. `/resetallwarns` is not recorded.
- When a warn reaches the limit and the limit action applied, a second row: source `warnlimit`, actor kind `rule`, the action as applied with its end date. This applies to every caller of `applyWarn`, so put it at one place all callers share; the warn's own row stays with its caller.
- An anonymous admin (`actorIsAnonymous`) is stored as `anon_admin` with actor ID 0.
- Report buttons Kick, Ban and Delete: source `report`. The admin Unmute, Unban and join-request Ban buttons: source `command`.

- [ ] **Step 1: Failing table test** `TestManualActionsAreRecorded`, one row per command above, run through the real handlers on the existing golden toolkits (`newModerationGoldenSite`, `newNoticeGoldenSite`), asserting the stored rows; plus: a refused `banChatMember` (400) stores nothing; `/sban` stores and replies nothing; the warn that reaches the limit gives exactly `warn` then `ban`; an anonymous admin; the three report buttons.
- [ ] **Step 2: Run, expect failures. Step 3: Implement. Step 4: Run** `-run '^(TestManualActionsAreRecorded|TestLegacy.*)$'` and lint; goldens unchanged. **Commit** `feat(moderation): record manual actions`.

### Task 5: Automatic sites

**Files:**
- Modify: `xenobot/modules/antiflood.go`, `blacklists.go`, `staff_forwardblock_watch.go`, `memberreq_enforce.go`, `captcha.go`, `aispam.go`, the staff fan-out files (`staff_action_run.go`, `staff_undo*.go`)
- Test: `xenobot/modules/moderation_record_auto_test.go`

- Actor kind `rule` for flood, blacklist, fwdblock, requirement and captcha; `ai` for aispam; `staff` with the issuer's ID for staff actions.
- One row per decision. Blacklist and forward blocklist: the punishment row, or a `delete` row when the action only deletes and the delete succeeded. A rule's warn is `warn` with that rule's source; its limit action is Task 4's second row.
- Flood: a row only when `floodPunish` applied something (an inert action records nothing). A sender chat's ban has `TargetIsChat`.
- Requirements: after the punishment took effect; `requirement`. Captcha: only when the failure action applied; `captcha`. The 24-hour mute carries its end date.
- AI: a `delete` row only when the delete succeeded; reason empty; no category, probability or model in the row or the post.
- Staff: one row per group where the action applied, written in the worker after the result is set; `SkipLog` (the staff log post exists). An undo writes the opposite action (`unban`, `unmute`, or `ban`, `mute` when it restores), source `staff`. Nothing is written for a Staff Group itself.
- Not recorded: lockdown joiner bans, "Ban N recent joiners", purges, self-destruct, locks.

- [ ] **Step 1: Failing test** `TestAutomaticActionsAreRecorded`, one subtest per site on its existing toolkit, asserting rows and that the punishment, notice and request order are unchanged; negatives: refused punishment, inert flood action, failed AI delete, an album forward (one row), a lockdown ban (no row).
- [ ] **Step 2: Run, expect failures. Step 3: Implement. Step 4: Run** it with `TestLegacy.*`, `TestStaffAction.*`, `TestEventMessage.*`, `TestEscalation`, lint. **Commit** `feat(moderation): record automatic and staff actions`.

### Task 6: `/history` and `/why`

**Files:**
- Create: `xenobot/modules/moderation_history.go` (module `History`, registered with `RegisterLegacyModule`), `xenobot/modules/moderation_why.go`
- Modify: 8 locale files, `xenobot/utils/xenopersona/factsheet.go` (one line naming `/why`), generated docs, help icon table, `AGENTS.md`
- Test: `xenobot/modules/moderation_history_test.go`, `xenobot/modules/moderation_why_test.go`

**`/history`** (`helpers.WrapCommand`, `Disableable`, `RequireGroup`, then the live admin check `requireLockdownAuthority(false)`, anonymous re-entry as `judge` has):
- Target by reply, ID or `@name` through the extraction helper other commands use; none gives `history_usage`.
- Sends the presser's private chat: name and ID, counts per action for all time, then 10 records, newest first: date in the group's zone, action, who (admin's stored ID as a mention; rule name; "AI filter"; "Staff Group"; "an admin" for anonymous), reason cut at 100 runes, end time. The whole message stays under 3,800 UTF-16 units: fewer records per page when needed.
- The group gets `history_sent`; on a 403 `history_start_first` with a `/start` URL button. No record is ever shown in the group.
- Paging callback `hist|v1`, fields `c` chat, `t` target, `o` offset; accepted only in the presser's own private chat; every press repeats the live admin check in chat `c`. At most 64 bytes.

**`/why`** (`WrapCommand`, `Disableable`, any member):
- In private: the sender's own `warn`, `mute`, `kick`, `ban` rows of the last 30 days, at most 20, newest first, grouped by group title (stored title, else "a group"). Each: date, action, reason, end time, or "ended" when past. A group's appeal link is a URL button (at most 5 buttons). None gives `why_nothing`.
- Never the admin, rule author, Staff Group, chat ID or another person.
- In a group: `why_private` with a `/start why` button; the deep link shows the same answer.
- A corrected row (`CorrectedAt` set) is not shown in `/why`.

- [ ] **Step 1: Failing tests** `TestHistoryCommand`, `TestHistoryPaging` (a non-admin's forged press, a press in a group, a demoted admin: refused with nothing shown), `TestWhyCommand`, `TestHistoryTextsFitEveryLocale`, and that `/why` output contains neither the admin's name nor ID nor the Staff Group's sentinel title.
- [ ] **Step 2: Run, expect failures. Step 3: Implement. Step 4: Run** them, `TestXenopersona.*`, `TestHelp.*`, `TestLocale.*`, `make generate-docs`, `make check-docs`, `make check-translations`, lint. **Commit** `feat(moderation): add /history and /why`.

### Task 7: Upkeep and safeguards

**Files:**
- Modify: `xenobot/modules/staff_sweeper.go`, `xenobot/modules/staff_watchers.go`, `/forgetme` texts and `chat_help_msg` line, `AGENTS.md`
- Test: `xenobot/modules/moderation_record_upkeep_test.go`, `xenobot/db/backup/*_test.go`

- The hourly staff sweep, under its existing lock, deletes records older than 365 days in batches of 1,000 (at most 20 batches a cycle) and calls `modFlushLogSummaries`. A failure does not stop the link sweep.
- `onMigrateMessage` calls `modrecords.Rekey` for every group, in both directions, whether or not a Staff Group is involved.
- `/forgetme` leaves records alone. Its three answer texts and help line say moderation history is kept, in 8 languages; `chat_help_msg` stays within its 3,996-unit test limit.
- Neither backup, import, copy nor reset touches `chat_mod_records`.

- [ ] **Step 1: Failing tests** `TestModRecordSweep`, `TestModRecordMigration` (through the dispatcher), `TestForgetMeKeepsModRecords`, `TestModRecordsStayOutOfBackup`, `TestModRecordLogsCarryIDsOnly` (a debug-level hook over a failed write, failed post and failed sweep: no name, reason or title).
- [ ] **Step 2: Run, expect failures. Step 3: Implement. Step 4: Run** them, lint, `make check-translations`. **Commit** `feat(moderation): keep records for a year and follow group migrations`.
