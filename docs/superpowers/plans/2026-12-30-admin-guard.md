# Admin Guard Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Stop an admin account that removes people en masse, and let the group's owner decide what happens to it.

**Architecture:** A repository `xenobot/db/adminguard` holds the switch and the pauses. `xenobot/modules/admin_guard*.go` counts
removals in Redis, inserts the pause (its winner alerts), blocks commands and buttons at handler group -12, and serves the
owner's buttons. Every place that judges an admin's authority also asks `adminguard.IsPaused`.

**Tech Stack:** Go 1.26, gotgbot, GORM (PostgreSQL, SQLite in tests), Redis (miniredis in tests).

**Spec:** docs/superpowers/specs/2026-12-30-admin-guard-design.md

## Global Constraints

- AGENTS.md binds every task. Update it in the commit that invalidates or adds a rule; keep additions short.
- 10 different people (`guardRemovals`), 5 minutes (`guardWindow`), lockdown alert at most once an hour (`guardLockdownAlertEvery`), blocked notice at most once a minute.
- Locale keys go into all 8 files in `locales/`; HTML only; `uk` and `en` follow `docs/src/content/docs/contributing/locale-style.md`.
- Log lines carry chat and user IDs and `escalationErrClass(err)` only.
- Tests use `-tags testtools`, no `t.Skip`, no `t.Parallel`, fresh IDs, cleaned rows. Golden tests are never re-recorded.
- No new goroutine outside `raidPostAsync`, no drain, no change to `main.go` or `copy_settings.go`.
- Commit messages carry no model name other than the attribution trailer given by the dispatcher.

## Review Focus

1. The owner cleans up 30 people: nothing happens, by command or by hand.
2. The same person is banned, unbanned and banned again ten times: counts as one.
3. The database cannot be read: every admin keeps working.
4. Two replicas pass the limit at once: one pause, one alert.
5. A paused admin opens private settings, a connected chat or a Staff Group and tries there: refused.

---

### Task 1: Storage

**Files:** Create `migrations/20270102120000_add_admin_guard.sql`, `xenobot/db/models/adminguard.go`, `xenobot/db/adminguard/{repository.go,repository_test.go,testmain_test.go}`. Modify `xenobot/db/cache/local.go` (skipLocal), `xenobot/modules/test_harness_test.go`, `Makefile` (`test-postgres-integrity`), a test under `xenobot/db/backup` (stays out of backup), a statement test and a PostgreSQL test in `xenobot/db/migrations`.

**Produces:**
```go
type State struct { Enabled bool; Paused []int64 }            // msgpack; cached under admin_guard:<chat>, in skipLocal
type Pause struct { ChatID, UserID int64; Removed int; CreatedAt time.Time }
func Get(ctx context.Context, chatID int64) (State, error)     // cached; creates nothing
func GetFresh(ctx context.Context, chatID int64) (State, error)
func ListPauses(ctx context.Context, chatID int64) ([]Pause, error) // fresh, oldest first
func SetEnabled(ctx context.Context, chatID int64, on bool, by int64) error // off deletes the chat's pauses in the same transaction
func AddPause(ctx context.Context, p Pause) (added bool, err error) // ON CONFLICT DO NOTHING; false,nil when the switch is off
func EndPause(ctx context.Context, chatID, userID int64) (ended bool, err error)
func IsPaused(ctx context.Context, chatID, userID int64) bool  // false when off, and on an error (one Warn, at most one a minute per process)
```
Tables: `chat_admin_guard(chat_id PK, enabled BOOLEAN NOT NULL DEFAULT FALSE, updated_by, updated_at)` and `chat_admin_guard_pauses(chat_id, user_id, removed INTEGER NOT NULL DEFAULT 0, created_at, PRIMARY KEY (chat_id, user_id))`. No foreign keys. Every write drops the cache key after commit.

- [ ] Write failing tests: `TestAdminGuardRepository` (no row reads off and creates none; on; off removes pauses; `AddPause` true then false; false while off; `EndPause` true then false; `IsPaused` follows each write; false when `db.DB` is nil), `TestAdminGuardPauseOneWinner` (8 concurrent `AddPause`, one true; concurrent case on PostgreSQL only, and in the integrity target).
- [ ] Implement, run `go test -tags testtools -race -count=1 ./xenobot/db/adminguard ./xenobot/db/cache ./xenobot/db/backup ./xenobot/db/migrations`, all pass. Commit `feat(adminguard): store the switch and the pauses`.

### Task 2: Counting, pausing, alerting

**Files:** Create `xenobot/modules/admin_guard.go` (count and pause), `admin_guard_alert.go` (alert and `guard|v1` buttons), `admin_guard_door.go` (group -12 door), and their tests. Modify `moderation_record.go`, `chat_status/access.go`, `chat_status/chat_status.go` (`IsUserConnected`), `settings_gate.go`, `lockdown.go` (`lockdownAuthorityMember`), `lockdown_alert_callbacks.go` (both authority functions), `aispam_correct.go` (`spamApply`), `staff_action_run.go`, `staff_undo.go` where it judges the presser, `report_card.go`, `moderation_wipe.go`, `bot_alarm.go`, 8 locales.

**Produces:**
```go
func guardCount(b *gotgbot.Bot, chat *gotgbot.Chat, adminID, targetID int64) // returns at once; the rest runs in raidPostAsync
func guardOnChatMember(b *gotgbot.Bot, ctx *ext.Context) error               // appended to logWatchers; always ContinueGroups
```

Decisions:
- `recordModeration` calls `guardCount` for actions ban and kick of actor kinds admin, anonymous admin and staff, whatever `SkipLog` is. `byAdmin` keeps the account of an anonymous admin in a new unexported `modEntry.guardID`; it is never stored, logged or posted. Correct any other site that builds an admin's entry without `byAdmin`.
- `guardOnChatMember` counts a removal by hand (as `logMemberChange.removal` recognises a ban or a kick) when the performer is not the member, not a bot. It also ends the pause of anybody who stops being an administrator.
- Redis: sorted set `xenobot:mod:guard:{<chat>}:<admin>`, member target ID, score `raidNow` in ms, one Lua script (add, trim, expire, count). No Redis: nothing.
- At 10 or more: a live `getChatMember` of the admin. Only status administrator goes on; creator, others and an unknown answer stop (the next removal asks again). The anonymous service account 1087968824 is not asked and goes on.
- An active lockdown (`lockdown.GetActiveFresh`): alert only, latched by `SET NX` `xenobot:mod:guard:lock:{<chat>}:<admin>`, 1 hour. An unreadable lockdown counts as none. Otherwise `AddPause`; only the caller that added it alerts.
- Alert order: owner in private, log channel (automated category), group: `botAlarmTargets` reordered. The bot sends the message with buttons **It's fine** (`a=f`) and, when the live record says `CanBeEdited`, **Remove admin** (`a=r`); fields exactly `a`, `c`, `u`; at most 64 bytes. Names come from `user.FindUsersByIDs`, escaped, at most 10, then a count. Outside the owner's private chat an anonymous admin is worded through `logShownActor`. When no send succeeds the pause stays.
- A press (registered with `SetAllowChannel(true)`) needs a live creator of chat `c`; anyone else gets an alert text and nothing changes. `f`: `EndPause`, delete the counter, edit the message. `r`: `promoteChatMember` with every right false; success ends the pause, drops the admin cache and edits the message; a refusal keeps the pause and edits the text to ask the owner to do it by hand. A pause already ended says so. The query is answered once on every path.
- Door: raw handlers in group -12 after the callback gate. In a group, a paused sender's command that `ownBotCommand` accepts, and a paused presser's button, end the update; a command gets the `guard_blocked` reply at most once a minute, a button always the alert text. A sender that is the group itself is looked up as 1087968824.
- Authority: `hasUserPermission`, `RequireUserAdmin`, the admin check of `IsUserConnected`, `settingsGate`, `lockdownAuthorityMember`, both lockdown button checks, `spamApply`, the report card, the wipe button and the staff action's and undo's per-group issuer check refuse a paused person with the text they give a non-admin. `IsUserAdmin` is not changed: moderation still spares a paused admin.

- [ ] Write failing tests through the real dispatcher (reuse `newStaffActionEnv`/`newSettingsEnv` style toolkits): `TestAdminGuardPausesByCommand` (nine `/ban` nothing; the tenth pauses, one alert to the owner's private chat naming ten people; the eleventh `/ban` sends no `banChatMember`), `TestAdminGuardPausesByHand`, `TestAdminGuardSpares` (owner, another bot, mutes, the same person ten times, removals spread over more than 5 minutes, switch off, no Redis), `TestAdminGuardLockdownAlertsOnly`, `TestAdminGuardDoors` (one row per authority door named above), `TestAdminGuardButtons` (fine, remove, remove refused, not the owner, pressed twice, forged fields), `TestAdminGuardAlertTargets` (owner refused with 403 goes to the log channel; an anonymous admin is unnamed there), `TestAdminGuardDatabaseDown`, `TestAdminGuardEndsWithTheRole`, `TestAdminGuardTwoReplicas`, `TestAdminGuardLogsCarryIDsOnly`.
- [ ] Implement; run the new tests, `^TestLegacy`, `^TestStaff`, `^TestSettingsGate`, `^TestReport`, `^TestSpam` and `./xenobot/utils/chat_status`. Commit `feat(moderation): pause an admin who removes people en masse`.

### Task 3: Settings page, Protection part, documentation

**Files:** Create `xenobot/modules/settings_adminguard.go` and test. Modify `protection.go` (eighth part, `protectionWithoutRedis`), `settings_protection.go` if needed, `settings_audit_pages.go`, tests that hold page counts, 8 locales, `presence`-free help text of the Bans or Admin module, `docs/src/content/docs/architecture/decisions.md` (section "Admin guard"), `AGENTS.md`.

Decisions:
- Page `ag`, `OffMain`, `PrivateOnly`, hidden where the Protection page is, Back to the Protection page. Control `s` (`tg` only, `v` 0 or 1) and action `au` (field `r` the user ID, 1 to 17 digits) both have `settingsRightOwner`; if a code is taken choose a free one. Writes go through `applyAdminGuard(ctx, chatID, on, by)` and `applyAdminGuardEnd(ctx, chatID, userID)` in `admin_guard.go`.
- The page shows the state, what it does with the numbers 10 and 5, the limit about by-hand actions, and up to 5 paused admins with a button each and a count of the rest.
- The switch is audited like other settings pages.

- [ ] Write failing tests: opens from Protection; the owner turns it on and off; an administrator is refused and nothing is written; a pause is listed and ended; forged fields; `CallbackBytes`; `PageFitsEveryLocale`; hidden in a Staff Group; drift with `adminguard.Get`; and `TestAdminGuardEndToEnd` (owner turns it on from the page, an admin bans ten, the owner presses **It's fine**, the admin's next `/ban` works).
- [ ] Implement; run `^TestSettings`, `^TestProtection`, `^TestPhase`, `./xenobot/i18n`, `make check-translations`, `make generate-docs`, `make check-docs`, `make lint`. Commit `feat(settings): add the Admin guard page`.
