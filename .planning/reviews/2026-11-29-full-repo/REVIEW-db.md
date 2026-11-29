---
scope: xenobot/db/** (non-test), scripts/migrate_psql.sh
reviewed: 2026-11-29
depth: deep (repositories, models vs migrations, cache loader, backup import/export, migration runner vs psql script)
findings:
  critical: 0
  high: 0
  medium: 4
  low: 7
  total: 11
status: issues_found
---

# DB layer review (xenobot/db, scripts/migrate_psql.sh)

Every finding below was checked against the code at the cited lines. Things I looked at and dropped
because they hold up: the cache loader's generation guard and local layer, the deletion queue
(claim, release, LEAST/MIN upsert, exact-kind drops), member requirement holds (ClaimHold,
ReclaimStaleHold, TakeHoldByID, ClearHoldOnClean), lockdown Start/BeginLift/FinishLift/joiner and
alert claims, ban runs, staff links (DeleteLink*, SetLinkHealth, RekeyChat), escalation
CountOffence, adminindex ReplaceChat, membermem ReplaceIf, eventmsg ReplaceAllValidatedTx,
presence column-targeted upserts, raiddetection, chatconv, timezone, modtuning, warns dated writes,
notes and filters add/update/remove. Captcha/holds/queue timestamps are TIMESTAMPTZ (migration
20260730030000 etc.), so the pgx "discard time zone" behaviour does not bite those comparisons.

---

## DB-01 (medium): cached "already stored" short-circuits silently drop writes (antiflood, language)

**Files:**
- `xenobot/db/antiflood/repository.go:50-56` (`SetFloodContext`), `:82-88` (`SetFloodActionContext`),
  `:156-162` (`SetFloodMsgDelContext`)
- `xenobot/db/lang/repository.go:113-114` (`ChangeUserLanguage`), `:149-150` (`ChangeGroupLanguage`)

**What is wrong:** each writer reads the current value through the cached getter
(`GetAntifloodSettingsCachedContext` — key `antiflood:<chat>`, not in `skipLocal`; `checkUserInfo` /
`chats.GetChatSettings` — keys `user:<id>` / `chat:<id>`, not in `skipLocal`) and returns `nil`
**without writing** when the cached value already equals the requested one. The cached value can be
stale: the in-process layer on another replica lives `CACHE_LOCAL_TTL`, and the accepted I9 race can
leave a stale value in Redis until TTL (30 min for these keys). The short-circuit turns "stale read
for a few seconds" into "write lost": the caller reports success, the database keeps the other value,
and because nothing was written no `DeleteCache` runs either, so the stale entry is not dropped by
"the next write" as AGENTS.md's I9 note assumes.

**Failure scenario:** replica A: `/setflood 10` (DB = 10, A drops its local copy). Within 10 s on
replica B, whose local layer still holds limit 5, an admin runs `/setflood 5`. `SetFloodContext` sees
cached 5 == 5, returns nil, B answers "limit set to 5", the read-back (`floodReadBack`) may even show
the cached 5. DB stays 10. Same for `/setfloodmode`, `/delflood`, the Antiflood page and `/lang`
(group language stays the old one while the bot says it changed).

**Fix:** never decide "no-op" from a cached read on a write path. Either drop the short-circuit (the
upsert is idempotent) or compare against a fresh read (`GetFloodFreshContext`, a plain `SELECT` for
`chats.language` / `users.language`). Always `DeleteCache` after the (possibly redundant) write.

**Confidence:** high (logic is unconditional; staleness window is documented behaviour).

---

## DB-02 (medium): `GetChatConnectionSetting` creates a row whose stored value differs from what it returns (GORM `default:true` swallows `false`)

**File:** `xenobot/db/connections/repository.go:26-45`; model `xenobot/db/models/connections.go:21`
(`AllowConnect bool gorm:"column:allow_connect;default:true"`); migration
`20250805200527_initial_migration.sql:117` (`allow_connect boolean default true`).

**What is wrong:** on a chat with no `connection_settings` row the read path creates
`&models.ConnectionChatSettings{ChatId: chatID, AllowConnect: false}` with `db.CreateRecord`. GORM
omits a zero-valued field that has a `default:` tag, so PostgreSQL stores `allow_connect = TRUE`,
while the function returns `AllowConnect: false` to its caller. (It is also a read that creates rows.)

**Failure scenario:** a non-admin member runs `/connect <group>` in PM for a group that never touched
connections: `canUserConnectToChat` (`xenobot/modules/connections_auth.go:12-17`) gets `false` and
denies. The row now says TRUE, so the member's second `/connect` succeeds, although the code's
intended default (and the first answer) is "off". `/allowconnect` with no argument likewise says
"currently off" the first time and "currently on" afterwards without anyone changing it.

**Fix:** decide the intended default once. If it is off: write the row with an explicit column map
(`db.DB.Model(&models.ConnectionChatSettings{}).Create(map[string]any{"chat_id": id, "allow_connect": false})`)
or drop the `default:true` tag, and ship a migration that sets the column default to FALSE. Better
still, stop creating rows from the read path (return the default without writing; let
`ToggleAllowConnect` upsert).

**Confidence:** high.

---

## DB-03 (medium): migration advisory lock is session-scoped but taken through the pooled handle

**File:** `xenobot/db/migrations/runner.go:49-58`

**What is wrong:** `pg_advisory_lock` / `pg_advisory_unlock` are connection-scoped, but both are
issued with `m.db.Exec(...)` on the pooled `*gorm.DB`, so lock, migration statements and unlock may
run on different physical connections. It works today only because `init()` is single-goroutine and
`database/sql` happens to reuse the last-returned idle connection. If that connection is recycled
mid-run (`DB_CONN_MAX_LIFETIME_MIN` / `DB_CONN_MAX_IDLE_TIME_MIN` reached during a long migration,
a bad-conn retry, any other goroutine touching `db.DB`), the lock is released early (a second replica
starts applying the same files concurrently) or the unlock lands on another connection, where
PostgreSQL only emits a WARNING and returns `false` — GORM reports no error, so the lock stays held
by an idle pooled connection of replica 1 and replica 2 blocks forever inside `xenobot/db` `init()`
(before `main`, before health checks).

**Fix:** take a dedicated connection for the whole run
(`sqlDB.Conn(ctx)` → run lock, all migrations and unlock on that `*sql.Conn`, or `m.db.Connection(func(tx *gorm.DB) error {...})`),
and check the boolean result of `pg_advisory_unlock`. Alternatively use `pg_advisory_xact_lock` as the
first statement of each migration transaction plus a re-check of `isMigrationApplied` inside it.

**Confidence:** medium (latent; depends on pool recycling during migrations).

---

## DB-04 (medium): importing the `admin` module rewrites every blacklist word's action without its duration; `/reset admin` does the same

**Files:** `xenobot/db/backup/backup.go:633-640` (`importAdmin`), `:1145-1149` (`clearAdmin`),
`:371-373` (`exportAdminData`).

**What is wrong:** the admin module (unrelated to the blacklist UI) carries `BlacklistMode` and on
import runs `UPDATE blacklists SET action = <BlacklistMode> WHERE chat_id = ?` over the *target's*
words, leaving `action_secs` as it was; `clearAdmin` sets every word to `warn` the same way. The
value comes from `entries[0].Action` of an unordered `findChatRows` query, so for a group with mixed
actions it is an arbitrary word's action, and it is not validated or sanitized (no
`sanitizeImportedBlacklist`, no duration). Since Phase 26 the action/secs pair is what decides a timed
punishment.

**Failure scenario:** target group's words are all `ban` (secs 0). Owner imports only the `admin`
module (Backup page bit, or `/import` with that module) from a group whose first stored word is
`tmute`. Every target word becomes `tmute` with `action_secs = 0`, which is inert: blacklisted
messages are deleted but nobody is punished any more, silently. Conversely `tban 86400` words become
`mute` with a stale 86400 in `action_secs`. `/reset admin` turns a group's carefully set per-word
actions into `warn`.

**Fix:** stop touching `blacklists` from the admin module (the blacklists module already carries
per-word actions and seconds). If backward compatibility for legacy files is needed, apply
`BlacklistMode` only when the blacklists module is not part of the same import, write
`action_secs = 0` together with it, and validate it against `blacklistActionValues`. Make
`clearAdmin` leave blacklist words alone (or reset `action_secs` too).

**Confidence:** high.

---

## DB-05 (low): notes settings loader caches a default on a database error

**File:** `xenobot/db/notes/repository.go:22-48` (`getNotesSettingsContext`)

**What is wrong:** inside the `GetFromCacheOrLoad` loader, a read error other than "not found"
returns `models.NotesSettings{Private: false}, nil` (lines 37-39), and a failed create also returns
the default with `nil`. Because the loader reports success, the default is written to Redis and the
local layer for `CacheTTLNotesSettings` (30 min). AGENTS.md: a failed read must be returned, never
replaced by defaults the cache keeps.

**Failure scenario:** one transient DB error while a member types `#rules` in a group with private
notes on: for the next 30 minutes every note of that group is posted publicly in the group instead
of via the PM button.

**Fix:** return the error from the loader (`return models.NotesSettings{}, err`) and let the caller
fall back without caching; same for the create error path.

**Confidence:** high.

---

## DB-06 (low): backup import accepts values the commands refuse; duplicate keys abort the whole import

**File:** `xenobot/db/backup/backup.go` — `importReactions` 896-922, `importApprovals` 683-698,
`importLocks` 840-855, `importDisabling` 766-787, `importWarns` 947-960, `importGreetings` 815-838,
`importRules` 936-945.

**What is wrong:** only filters, blacklist words, notes and event messages are checked and
de-duplicated (`keepValidEntries`, `ValidateMessage`). The others are inserted as given:
- reactions: keyword not lower-cased, no 100-code-point limit, emoji not checked against
  `supportedReactionEmoji`, no 100-per-group cap, duplicates not removed (unique
  `idx_reactions_chat_keyword` → the whole `/import` fails);
- approvals / locks / disabled commands: duplicates hit `uk_*` unique indexes → whole import fails;
  `importDisabling` keeps `disabled = false` for a row whose JSON omits the key (`json:"disabled,omitempty"`),
  after which `DisableCMD` (`xenobot/db/disabling/repository.go:15-33`, `ON CONFLICT DO NOTHING`) can
  never disable that command while replying that it did;
- warns: `warn_limit` only checked `> 0` (commands allow 1..100);
- greetings / rules buttons: no `content.ValidButtonURL` check (a `javascript:` / `tg://` link makes
  Telegram refuse every welcome / `/rules` send with BUTTON_URL_INVALID).

**Fix:** run the same validators the commands use (`validButtonLinks`, emoji/keyword/cap checks,
1..100 limit), lower-case and de-duplicate with `keepValidEntries` for every list module, default a
missing `disabled` to `true`, and count drops in `report.Skipped`.

**Confidence:** high (behaviour), impact limited to the owner's own group.

---

## DB-07 (low): `SetArchiveEnabled(true)` can commit `archive_enabled = true` with no target

**File:** `xenobot/db/presence/repository.go:299-327`

**What is wrong:** the transaction reads `archive_chat_id` without a row lock, then upserts
`archive_enabled = true`. A concurrent `ClearArchiveTarget` (`:343-350`, `/unsetarchive`, the page's
unlink) can commit `archive_chat_id = 0, archive_enabled = false` in between; the enable then
overwrites `archive_enabled` to true. Result: Highlights Archive on with destination 0 (every
delivery fails at Telegram, and the "refuse enable without target" invariant is broken).

**Fix:** make the write conditional:
`UPDATE chat_presence SET archive_enabled = true, ... WHERE chat_id = ? AND archive_chat_id <> 0`
and treat 0 rows as `ErrInvalidValue`, or take `SELECT ... FOR UPDATE` on the row first.

**Confidence:** medium (narrow race).

---

## DB-08 (low): runner refuses every pending migration when `MIGRATIONS_PATH` is not already clean

**File:** `xenobot/db/migrations/runner.go:184-199` (glob) and `:418-426` (`applyMigration` path check)

**What is wrong:** `filepath.Join(m.migrationsPath, "*.sql")` cleans the directory part, so for
`MIGRATIONS_PATH=./migrations` the glob yields `migrations/x.sql`, and
`strings.HasPrefix(filepath, m.migrationsPath)` (`"./migrations"`) is false → "invalid migration file
path". Applied files still verify (they are read directly), so the bot starts fine until a release
ships a new migration, then `log.Fatalf` at startup on every replica. Same for any non-clean absolute
path (`/app/../app/migrations`). `scripts/migrate_psql.sh` has no such check, so the two appliers
disagree.

**Fix:** `m.migrationsPath = filepath.Clean(path)` in `NewMigrationRunner` and compare with
`filepath.Rel`/cleaned prefixes.

**Confidence:** high (config-dependent).

---

## DB-09 (low): the two appliers disagree on what a migration may contain

**Files:** `xenobot/db/migrations/runner.go:388-413` (`isTransactionControlStatement`), `:493`
(ADD CONSTRAINT regex), `scripts/migrate_psql.sh:69-73,160-175`

**What is wrong:**
- `END;`, `END WORK;`, `START TRANSACTION;` at top level are stripped by the Go runner but executed by
  the psql script (inside `--single-transaction`, `END` commits half the file and the trailing
  `INSERT INTO schema_migrations` then runs outside the transaction).
- A top-level `ROLLBACK;` is refused by the psql script but passed to `tx.Exec` by the Go runner,
  which silently ends its transaction; the following statements and the `schema_migrations` row then
  run in autocommit.
- The Go runner wraps `ALTER TABLE ONLY x ADD CONSTRAINT` and indented / mid-line occurrences (also
  inside `--` comments, where only the first line of the generated DO block stays commented) in a
  `duplicate_object` DO block; the psql perl only matches `^ALTER TABLE <t> ADD CONSTRAINT` at the
  start of a line, and only in the auto-prepared temp dir (not when `MIGRATIONS_DIR` is set or
  `scripts/migrations/` exists).
No existing file triggers these (all are applied), but AGENTS.md requires the appliers to agree, and a
new file can pass CI's Go-runner chain and break the psql path or vice versa.

**Fix:** share one rule set: refuse top-level `ROLLBACK` and `END`/`START TRANSACTION` in the Go
runner as the script does (or strip the same set in both), and make both ADD CONSTRAINT rewrites use
the same pattern (or drop the rewrite and require idempotent hand-written DO blocks in new files).

**Confidence:** high (static divergence), impact latent.

---

## DB-10 (low): federation admin authority is read from a cache that is not in `skipLocal`

**File:** `xenobot/db/federations/repository.go:358-396` (`IsFedAdmin` → `ListFedAdmins` →
`fed_admins:<fed>`), `:420-431` (`DemoteFedAdmin`).

**What is wrong:** `/fban` authority is decided from the cached admin list. `DemoteFedAdmin` drops the
key on its own replica only; other replicas keep serving the old list for `CACHE_LOCAL_TTL`, and a
load that raced the delete can re-`SET` the old list in Redis until `CacheTTLFederation` (accepted I9
race). AGENTS.md: authority reads must be fresh or the key listed in `skipLocal`.

**Failure scenario:** the owner demotes a rogue fed admin; for the next seconds (or until TTL in the
race) that admin can still `/fban` across every group of the federation from another replica.

**Fix:** add the `fed_admins:` (and `fed:` for the owner) prefixes to `skipLocal`, or read
`federation_admins` fresh in `IsFedAdmin` for state-changing commands.

**Confidence:** medium.

---

## DB-11 (low): `LoadGreetingSettings` returns `goodbye off` while it stores `goodbye on`

**File:** `xenobot/db/greetings/repository.go:52-76`; model `xenobot/db/models/greetings.go:27`
(`ShouldGoodbye ... default:true`).

**What is wrong:** for a known chat with no row, the read path builds `ShouldGoodbye: false` and
`db.CreateRecord`s it; GORM omits the zero-valued field with a `default:true` tag, so the row stores
`goodbye_enabled = TRUE` while this call returns `false`. The first leave after the row is created is
handled with goodbye off, every later one with goodbye on. (AGENTS.md documents "the first write
stores goodbye on"; the in-memory value of the creating call contradicts it.)

**Fix:** build the default struct with `ShouldGoodbye: true` (matching what is stored and what the
settings page shows), or create the row with an explicit column map.

**Confidence:** high.

---

## Not findings (noted)

- `chats.UpdateChat` (`xenobot/db/chats/repository.go:93-96`) uses PostgreSQL-only JSONB syntax
  (`users || to_jsonb(?::bigint)`, `@>`); on SQLite this statement errors. Test-parity only.
- `exportAdminData`/`exportBlacklistsData` pick `entries[0].Action` from an unordered query
  (non-deterministic `blacklist_mode`); folded into DB-04.
