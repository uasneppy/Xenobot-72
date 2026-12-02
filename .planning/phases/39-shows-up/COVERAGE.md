# Phase 39 (Shows Up): coverage and API declaration

Status: batch A planned (plans 39-01 to 39-06 = design tasks 1 to 6). Batch B (tasks 7 to 13) and batch C
(tasks 14 to 19) are not planned yet. They build on the declarations below.

Source of truth: `docs/superpowers/specs/2026-12-02-phase-39-shows-up-design.md` (P39-01 to P39-25, Data model,
Review notes). The planner replayed every batch A plan in order on a fresh clone of HEAD 39e77a2:

- each red step failed for its stated reason;
- each green step passed;
- `gofmt` and `golangci-lint` (new from origin/main) were clean;
- the AGENTS.md and Makefile anchors were checked in sequence;
- on a throwaway local PostgreSQL 16 database (dropped afterwards), `scripts/migrate_psql.sh` applied the whole chain
  including `20261206120000_add_shows_up.sql`. Every batch A test of `xenobot/db/migrations`, `reminder`, `presence`
  and `backup` then passed, including:
  - the PostgreSQL-only `TestShowsUpMigrationDefaults`;
  - the concurrent subtests of `TestReminderClaimOneWinner` and `TestPresenceMediaCapConcurrent`.

  One test of the full backup package fails on PostgreSQL: `TestAdminImportBlacklistModeStaysEffective`
  (`fk_blacklists_chat`). It fails identically at HEAD 39e77a2, is not in the integrity list and is unrelated to
  Phase 39.

So the names and signatures here are what exists after plan 39-06, not intentions.

## Plans

| Plan | Wave | Design task | Commit subject | Depends on |
|------|------|-------------|----------------|------------|
| 39-01 | 1 | 1 Migration and models | `feat(showsup): add the reminder and media tables and six presence switches` | none |
| 39-02 | 2 | 2 Reminder repository | `feat(showsup): reminder repository` | 39-01 |
| 39-03 | 3 | 3 Presence settings and media repository | `feat(showsup): presence switches, ritual listing and the sticker and GIF list` | 39-01, 39-02 |
| 39-04 | 4 | 4 Backup and reset parity | `feat(showsup): backup and reset keep the Shows Up switches and data in step` | 39-01 to 39-03 |
| 39-05 | 5 | 5 Prompts | `feat(showsup): translation and daily line prompts` | 39-01, 39-04 (AGENTS anchors) |
| 39-06 | 6 | 6 Apply helpers | `feat(showsup): apply functions for the six Shows Up switches` | 39-01 to 39-05 |

- Execution is serial, one commit per plan.

## API declaration (state after plan 39-06)

### Schema: `migrations/20261206120000_add_shows_up.sql` (39-01)

Twelve idempotent statements, constraints inline, no top-level `BEGIN`/`COMMIT`, no `ALTER TABLE ... ADD CONSTRAINT`.

- `chat_presence` gains six columns, each `BOOLEAN NOT NULL DEFAULT FALSE` and added with `ADD COLUMN IF NOT EXISTS`:
  - `react_translate`
  - `react_remind`
  - `react_highlight`
  - `media_banter`
  - `ritual_morning`
  - `ritual_night`
- Partial index `idx_chat_presence_rituals ON chat_presence (chat_id) WHERE ritual_morning OR ritual_night`. It is in
  the migration only, not in the GORM model.
- `chat_reminders` columns:
  - `id BIGSERIAL PRIMARY KEY`
  - `chat_id BIGINT NOT NULL`
  - `user_id BIGINT NOT NULL`
  - `message_id BIGINT NOT NULL`
  - `thread_id BIGINT NOT NULL DEFAULT 0`
  - `due_at TIMESTAMPTZ NOT NULL`
  - `state VARCHAR(8) NOT NULL DEFAULT 'pending'`
  - `claim_token VARCHAR(32) NOT NULL DEFAULT ''`
  - `claimed_at TIMESTAMPTZ NULL`
  - `attempts SMALLINT NOT NULL DEFAULT 0`
  - `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`

  Constraints and indexes:
  - `uk_chat_reminders_member_msg UNIQUE (chat_id, user_id, message_id)`
  - `chk_chat_reminders_state` (`state IN ('pending','acting')`)
  - `chk_chat_reminders_attempts` (`attempts >= 0`)
  - partial index `idx_chat_reminders_due (due_at) WHERE state = 'pending'`
  - partial index `idx_chat_reminders_acting (claimed_at) WHERE state = 'acting'`
  - no foreign key
- `chat_presence_media` columns:
  - `id BIGSERIAL PRIMARY KEY`
  - `chat_id BIGINT NOT NULL`
  - `kind VARCHAR(8) NOT NULL`
  - `file_id TEXT NOT NULL`
  - `file_unique_id VARCHAR(64) NOT NULL`
  - `label VARCHAR(16) NOT NULL DEFAULT ''`
  - `added_by BIGINT NOT NULL DEFAULT 0`
  - `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`

  Constraints and indexes:
  - `uk_chat_presence_media_unique UNIQUE (chat_id, file_unique_id)`
  - `chk_chat_presence_media_kind` (`kind IN ('sticker','gif')`)
  - `chk_chat_presence_media_file_id` (`char_length(file_id) BETWEEN 1 AND 255`)
  - `chk_chat_presence_media_unique` (`char_length(file_unique_id) BETWEEN 1 AND 64`)
  - index `idx_chat_presence_media_chat (chat_id)`
  - no foreign key

### Models (`xenobot/db/models`, 39-01)

- `models.ChatPresence` gains six fields with no `default:` tag:
  - `ReactTranslate`, `ReactRemind`, `ReactHighlight`, `MediaBanter`, `RitualMorning`, `RitualNight`, all `bool`.
- `models.ChatReminder` (`chat_reminder.go`), `TableName()` = `"chat_reminders"`. Fields:
  - `ID`, `ChatID`, `UserID`, `MessageID`, `ThreadID`: `int64`
  - `DueAt time.Time`
  - `State string`
  - `ClaimToken string`
  - `ClaimedAt *time.Time`
  - `Attempts int16`
  - `CreatedAt time.Time`

  Constants: `models.ChatReminderPending = "pending"` and `models.ChatReminderActing = "acting"`.
- `models.ChatPresenceMedia` (`chat_presence_media.go`), `TableName()` = `"chat_presence_media"`. Fields:
  - `ID`, `ChatID`: `int64`
  - `Kind`, `FileID`, `FileUniqueID`, `Label`: `string`
  - `AddedBy int64`
  - `CreatedAt time.Time`

  Constants: `models.ChatPresenceMediaSticker = "sticker"` and `models.ChatPresenceMediaGIF = "gif"`.
- AutoMigrate lists:
  - `ChatReminder` is added to `xenobot/modules/test_harness_test.go`, `xenobot/db/backup/testmain_test.go` and
    `xenobot/db/reminder/testmain_test.go`.
  - `ChatPresenceMedia` is added to `xenobot/modules/test_harness_test.go`, `xenobot/db/backup/testmain_test.go` and
    `xenobot/db/presence/testmain_test.go`.

### `xenobot/db/reminder` (new package, 39-02)

- `const MaxOpenPerMember = 5`, `const MaxOpenPerChat = 100`.
- Errors: `var ErrInvalidEntry`, `var ErrInvalidToken`.
- `type Entry struct { ChatID, UserID, MessageID, ThreadID int64; DueAt time.Time }`. `Add` refuses an entry with
  `ErrInvalidEntry` before any write when any of these holds:
  - chat ID >= 0
  - user ID <= 0
  - message ID <= 0
  - thread ID < 0
  - zero `DueAt`
- `type AddResult int` with `Added`, `Duplicate`, `MemberCapped` and `ChatCapped`.
- `func Add(ctx context.Context, e Entry) (AddResult, error)`:
  - counts the member's and then the chat's open rows inside the insert transaction;
  - the caps are soft;
  - the insert is `ON CONFLICT DO NOTHING`;
  - `DueAt` is stored as UTC at whole seconds.
- `func NewClaimToken() string`: 32 hex characters.
- `func ClaimDue(ctx context.Context, now time.Time, limit int, token string) ([]models.ChatReminder, error)`: one
  conditional `UPDATE`, rows read back by the token, oldest first.
- `func Take(ctx context.Context, id int64, token string) (bool, error)`: deletes the row only while it is held by
  `token` in state `acting`.
- `func Restore(ctx context.Context, row models.ChatReminder, dueAt time.Time) (bool, error)`:
  - puts a taken row back as pending with the same ID;
  - skips the caps;
  - `ON CONFLICT DO NOTHING`.
- `func Release(ctx context.Context, id int64, token string, countAttempt bool, maxAttempts int, dueAt time.Time) error`:
  - always moves `due_at`;
  - with `countAttempt`, a counted failure that reaches `maxAttempts` deletes the row.
- `func ReleaseStale(ctx context.Context, cutoff time.Time) (int64, error)`: no attempt is counted.
- `func DeleteOne(ctx context.Context, chatID, userID, messageID int64) (bool, error)`: pending or acting.
- `func DeleteMember(ctx context.Context, chatID, userID int64) (int64, error)`.
- `func DeleteChat(ctx context.Context, chatID int64) error`.
- `func DeleteChatTx(tx *gorm.DB, chatID int64) error` (nil tx → error).
- `func CountChat(ctx context.Context, chatID int64) (int64, error)`: pending and acting.
- There is no `Complete` and no `StillHeld`. Every drop of a claimed row (overdue, Staff Group, switch off, forget
  marker, member gone, a 4xx at the member read) is `Take(id, token)`, the token-checked delete.

### `xenobot/db/presence` (39-03)

- `presence.Settings` gains six fields. The msgpack tags let an older cached value decode all six as off:

  | Field | msgpack tag |
  |-------|-------------|
  | `ReactTranslate` | `xt` |
  | `ReactRemind` | `xr` |
  | `ReactHighlight` | `xh` |
  | `MediaBanter` | `xm` |
  | `RitualMorning` | `xa` |
  | `RitualNight` | `xn` |

  `GetFresh` maps all six. `Defaults()` is unchanged.
- Setters, each `(ctx context.Context, chatID int64, on bool, by int64) error`:
  - `SetReactTranslate`
  - `SetReactRemind`
  - `SetReactHighlight`
  - `SetMediaBanter`
  - `SetRitualMorning`
  - `SetRitualNight`

  Each is a column-targeted upsert that drops `chat_presence:<chat>`.
- `const RitualCursorStart int64 = math.MinInt64`. Group IDs are negative, so a cursor starts, and starts again,
  from here, never from 0.
- `type RitualChat struct { ChatID int64; Morning, Night bool }`.
- `func ListRitualChats(ctx context.Context, afterID int64, limit int) ([]RitualChat, error)`:
  - fresh;
  - filter `(ritual_morning OR ritual_night) AND chat_id > afterID`;
  - ordered by `chat_id`;
  - `limit <= 0` → `ErrInvalidValue`.
- Media constants:
  - `MaxMedia = 10` (the design's `showsUpMediaMax`)
  - `MediaKindSticker` and `MediaKindGIF`, aliases of the model constants
  - `MaxMediaFileIDLen = 255`
  - `MaxMediaUniqueIDLen = 64`
  - `MaxMediaLabelRunes = 16`
- `type MediaAddResult int` with `MediaAdded`, `MediaDuplicate` and `MediaFull`.
- `type MediaItem struct { Kind, FileID, FileUniqueID, Label string; AddedBy int64 }`.
- `func ListMedia(ctx context.Context, chatID int64) ([]models.ChatPresenceMedia, error)`: fresh, ordered by ID,
  never cached.
- `func AddMedia(ctx context.Context, chatID int64, item MediaItem) (MediaAddResult, error)`:
  - counts then inserts in one transaction, `ON CONFLICT DO NOTHING`;
  - the label is trimmed and cut to 16 runes;
  - `ErrInvalidValue` comes before any write for any of these:
    - a chat ID >= 0
    - an unknown kind
    - an empty or over-long file ID
    - an empty or over-long `file_unique_id`
- `func DeleteMediaByID(ctx context.Context, chatID, id int64) (bool, error)`: `WHERE id = ? AND chat_id = ?`.
- `func DeleteMediaChat(ctx context.Context, chatID int64) error`.
- `func DeleteMediaChatTx(tx *gorm.DB, chatID int64) error`.

### `xenobot/db/backup` (39-04)

- `PresencePortableBackup` gains six fields. All are `bool` with `omitempty`:

  | Field | JSON key |
  |-------|----------|
  | `ReactTranslate` | `react_translate` |
  | `ReactRemind` | `react_remind` |
  | `ReactHighlight` | `react_highlight` |
  | `MediaBanter` | `media_banter` |
  | `RitualMorning` | `ritual_morning` |
  | `RitualNight` | `ritual_night` |

  No reminder and no media item is ever exported or imported.
- `presence.ReplacePortableTx` writes the six columns, so an import sets them.
- `func importShowsUpData(tx *gorm.DB, chatID int64, remind bool) error`:
  - unexported;
  - called right after `importRemembersData`;
  - deletes the chat's reminders unless both the stored and the imported Remind are on.
- `clearPresence` (presence `/reset`) also runs `reminder.DeleteChatTx` and `presence.DeleteMediaChatTx`.
- `xenobot/modules/copy_settings.go` is untouched.

### `xenobot/utils/chatprompt` (39-05, `showsup.go`, imports `strings` only)

- Constants:
  - `TranslateMaxTokens = 2000`
  - `TranslateMaxInputRunes = 400`
  - `TranslateMaxRunes = 1200`
  - `TranslateSame = "SAME"`
  - `RitualMaxTokens = 1500`
  - `RitualMaxRunes = 280`
  - `RitualMorning = "morning"`
  - `RitualNight = "night"`
- `func TranslateStatic() string`: code-owned, not the persona.
- `func TranslateDynamic(language string) string`: `"Target language: <language>"`, or `""` for a blank language.
- `func TranslateUser(text string) string`:
  - framed as untrusted data, every line behind `| `, closed by `[End of the message]`;
  - `CleanFileContent` cut at 400;
  - ends with `ReplyNote`;
  - `""` when blank.
- `func ParseTranslate(raw string) (text string, same bool)`:
  - SAME in any case, with quotes, backticks or a final full stop ignored;
  - otherwise the cleaned text cut at 1200;
  - a blank answer is `("", false)`.
- `func RitualUser(kind string) string`:
  - a code-owned line ending with `ReplyNote`;
  - `""` for any kind other than the two constants.

  It does NOT append `ReplyLanguageReminder`: the ritual job appends `chatprompt.ReplyLanguageReminder(replyLanguage)`
  after it.

### `xenobot/modules` (39-06, `presence.go`)

- `presenceWrites` gains six fields, each `func(ctx context.Context, chatID int64, on bool, by int64) error`:

  | Field | Default |
  |-------|---------|
  | `ReactTranslate` | `presence.SetReactTranslate` |
  | `ReactRemind` | `presence.SetReactRemind` |
  | `ReactHighlight` | `presence.SetReactHighlight` |
  | `MediaBanter` | `presence.SetMediaBanter` |
  | `RitualMorning` | `presence.SetRitualMorning` |
  | `RitualNight` | `presence.SetRitualNight` |

- `var chatRemindersDeleteChat = reminder.DeleteChat`: a test seam.
- Apply functions, each `(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult`:
  - `applyPresenceReactTranslate`
  - `applyPresenceReactRemind`: goes through `applyPresenceDataSwitch` with `chatRemindersDeleteChat`, so On wipes
    first and Off writes then wipes.
  - `applyPresenceReactHighlight`
  - `applyPresenceMediaBanter`: owns no data. Off keeps the media list.
  - `applyPresenceRitualMorning`
  - `applyPresenceRitualNight`
- `func applyPresenceSwitch(ctx context.Context, chatID int64, on bool, by int64, name string, write func(context.Context, int64, bool, int64) error) presenceApplyResult`:
  - one write;
  - on error, `presenceSaveFailed`, logging `chat_id` and `switch` only;
  - otherwise `presenceReadBack`.

### Tests and test helpers (names batch B and C must not redeclare in the same package)

| Package | Tests | Helpers / package-level test symbols |
|---------|-------|--------------------------------------|
| `xenobot/db/migrations` | `TestShowsUpMigrationStatements`, `TestShowsUpMigrationDefaults` (PostgreSQL only) | `showsUpMigration`, `showsUpStatements` |
| `xenobot/db/reminder` | `TestReminderAdd`, `TestReminderClaimOneWinner` (concurrent subtest PostgreSQL only), `TestReminderTakeRestore`, `TestReminderReleaseAndStale`, `TestReminderDeletes`, `TestMain` | `chatSeq`, `reminderChat`, `entryFor`, `storedRows`, `mustAdd`, `rowByID`, `claimOne`, `seedReminders` |
| `xenobot/db/presence` | `TestShowsUpSettings`, `TestShowsUpSettingsOldCache`, `TestPresenceMedia`, `TestPresenceMediaCapConcurrent` (concurrent case PostgreSQL only) | `showsUpSwitches`, `mediaChat`, `sticker`, `mustAddMedia`, `mediaCount` |
| `xenobot/db/backup` | `TestBackupPresenceShowsUp`, `TestShowsUpReset`; `TestAllModulesRoundTripEveryMeaningfulField` extended with six asserts | `showsUpKeys`, `showsUpPresenceRow` |
| `xenobot/utils/chatprompt` | `TestTranslatePrompts`, `TestRitualPrompts` | `wantTranslateStatic`, `wantRitualMorning`, `wantRitualNight` |
| `xenobot/modules` | `TestApplyPresenceShowsUp` | `showsUpSwitch` (type), `showsUpSwitchTable`, `showsUpSeedReminder`, `showsUpReminderCount` |

`Makefile` target `test-postgres-integrity`:
- the `-run` list now ends `|TestGroupLoreReplaceIf|TestShowsUpMigrationDefaults|TestReminderClaimOneWinner|TestPresenceMediaCapConcurrent)$$'`;
- the package list now ends `./xenobot/db/followup ./xenobot/db/reminder`.

### Not introduced in batch A

Batch A adds none of these. Each belongs to the batch named in the design's task list.

- No Redis key. The design's `tl:*`, `rmd:s:*`, `mb:*`, `seen`, `rit:*` and the budget families `tl:b` and `rit:b`
  are batch B and C.
- No callback code, control key or settings page. `pa pd pe pn pz`, part `g`, the Gestures sub-page and the media
  screen are tasks 7 and 8.
- No locale key, goroutine, queue, worker, drain, handler group or command.
- No `chatRemindersDeleteMember`: task 13 adds it with its callers.
- No `showsUpJumpURL`, `showsUpCommands`, `chatTranslateQueue`, `chatRitualQueue`, `StartShowsUpWorker` or
  `showsUpRitualOffset`.
- No `skipLocal` change: the six switches ride `chat_presence:<chat>`.

## Source audit (batch A)

| Source | ID | Item | Plan | Status |
|--------|----|------|------|--------|
| GOAL | — | Members use reactions as commands, the bot sends a sticker or GIF of its own, daily rituals in the group's zone | 39-01 to 39-06 (storage, prompts, switches); batch B and C (behaviour) | COVERED for batch A scope |
| REQ | SHOW-01 | Reactions as commands | 39-01, 39-02, 39-03, 39-04, 39-05, 39-06 (data, repo, switches, translate prompt); tasks 7, 9 to 13 | COVERED for batch A scope |
| REQ | SHOW-02 | Stickers and GIFs | 39-01, 39-03, 39-04, 39-06 (table, repo, reset, switch); tasks 8, 14 | COVERED for batch A scope |
| REQ | SHOW-03 | Timezone rituals | 39-01, 39-03, 39-04, 39-05, 39-06 (columns, partial index, ListRitualChats, prompt, switches); tasks 15, 16 | COVERED for batch A scope |
| CONTEXT | Data model | Migration, two tables, six booleans, partial index, models, AutoMigrate lists | 39-01 | COVERED |
| CONTEXT | Data model | Reminder repository method list | 39-02 | COVERED (see departure 4) |
| CONTEXT | Data model | Presence setters, msgpack tags, media repository, ListRitualChats | 39-03 | COVERED |
| CONTEXT | P39-10 | At most 10 media items, kinds, duplicate key, never exported, reset deletes | 39-03, 39-04 | COVERED (the "regular sticker only" filter is the typed add's, task 8) |
| CONTEXT | P39-13 | Ritual request user text (`RitualUser`), token cap | 39-05 | COVERED (static, dynamic, card and `ReplyLanguageReminder` are the job's, task 15) |
| CONTEXT | P39-04 | Translate prompt: static, dynamic, framed user text, SAME, 1200 cap | 39-05 | COVERED (the lane is task 10) |
| CONTEXT | P39-17 | `ListRitualChats(ctx, afterID, limit)` over the partial index | 39-03 | COVERED (cursor start `RitualCursorStart`) |
| CONTEXT | P39-19 | Remind Off deletes reminders, a failed delete is a failed save; reset deletes reminders and media; import parity; neither table exported | 39-04, 39-06 | COVERED (member retention and the forget marker are task 13) |
| CONTEXT | P39-25 | Numbers as constants | 39-02 (caps 5 and 100), 39-03 (10 items), 39-05 (token caps) | COVERED for batch A numbers |
| CONTEXT | P39-01 to P39-03, P39-05 to P39-09, P39-11, P39-12, P39-14 to P39-16, P39-18, P39-20 to P39-24 | Behaviour, settings, locales, stats, logs | batch B (tasks 7 to 13) / batch C (tasks 14 to 19) | Scoped to later batches (not a gap) |

## Planner departures and refinements (no design value changed)

1. `ListRitualChats` returns `[]RitualChat` with each group's two flags, and the cursor starts at `RitualCursorStart`
   (`math.MinInt64`), because group IDs are negative.
2. The PostgreSQL integrity entries are added by the plan that adds each test (39-01, 39-02, 39-03), not by task 19.
3. `presence.ReplacePortableTx` gains the six columns in 39-04, together with the backup mapping, not in 39-03.
4. The reminder repository has no `Complete` and no `StillHeld`:
   - every drop of a claimed row is `Take(id, token)`;
   - `DeleteOne` returns `(bool, error)`;
   - `Entry.ThreadID < 0` is refused.
5. chatprompt adds symbols beyond the design's list:
   - `TranslateDynamic`, `TranslateSame`, `TranslateMaxInputRunes`, `TranslateMaxRunes`, `RitualMaxRunes`,
     `RitualMorning` and `RitualNight`;
   - `TranslateStatic` is a function;
   - `RitualUser` ends with `ReplyNote` only.
6. New helper `applyPresenceSwitch` for the five switches that own no data.
7. The ritual partial index lives in the migration only, not in the GORM model.
8. Media:
   - `MediaItem` is a struct and the results are typed;
   - the label is cut to 16 runes, not refused;
   - the cap constant is `presence.MaxMedia`. Batch B may alias it as `showsUpMediaMax`, but must not duplicate the
     number.
9. `TestShowsUpMigrationDefaults` provokes `chk_chat_presence_media_unique` with an empty `file_unique_id`, because 65
   characters raise SQLSTATE 22001, not 23514.
10. `TestPresenceMediaCapConcurrent` has a sequential subtest, so it is not empty on SQLite.
11. Each plan is one task and one commit. `importShowsUpData` is its own function.
12. The round-trip extension asserts on `dstPresenceRow`.
13. `chatRemindersDeleteMember` is left to task 13. Added earlier, it would be an unused variable.
14. The weekday the design puts in the ritual's dynamic text has no chatprompt parameter: the ritual job folds it into
    `chatprompt.Chat.Date`.

## AGENTS.md and Makefile anchors after batch A (for batch B and C edits)

Each fenced line below is the exact text that ends the named place after plan 39-06. Each occurs exactly once,
checked with `grep -cF` on the replayed AGENTS.md and Makefile. Copy the bytes as they are.

The Data bullet of the six `chat_presence` columns ends:

```text
so turning Stickers and GIFs off keeps the items the admins added.
```

The `chat_reminders` Data bullet ends:

```text
(`reminder.DeleteChatTx`, in the backup's transaction).
```

The `chat_presence_media` Data bullet ends:

```text
(`presence.DeleteMediaChatTx`, in the reset's transaction); an import never touches them.
```

The `xenobot/utils/chatprompt` Go-rules bullet ends with the Phase 39 `showsup.go` sentence:

```text
with `TranslateMaxTokens` 2000 and `RitualMaxTokens` 1500.
```

The Testing bullet "Phase 39 test families" ends:

```text
Apply helpers: `TestApplyPresenceShowsUp` (`xenobot/modules/presence_showsup_test.go`).
```

The Makefile `test-postgres-integrity` `-run` list ends, and its package list ends:

```text
|TestPresenceMediaCapConcurrent)$$'
./xenobot/db/followup ./xenobot/db/reminder
```

Every batch B or C edit must check again that its `old_string` occurs exactly once after plan 39-06.

## Notes for batch B and C

- Threat IDs continue at T-39-15. T-39-SC is reserved and appears in every plan.
- The executor brief and `root-pin.sh` in the scratchpad apply. Lint in a scratch clone must use
  `--new-from-rev=42af151` if its origin/main is stale. Plans use `--new-from-rev=origin/main`.
- Never type a backslash-u escape through an editing tool: it becomes the raw format character. Use Go byte escapes
  (`"\xe2\x80\xae"`).
- `gofmt -l xenobot/modules/presence.go` was dirty at HEAD. Plan 39-06's `gofmt -w` fixes the import order, so later
  plans start from a clean file.
- The reminder worker (task 12) uses this sequence:
  1. `ClaimDue` with `NewClaimToken()`.
  2. Each drop is `Take(id, token)`.
  3. Before the forward: `Take`.
  4. On a 429 or pacer refusal: `Restore(row, now+10min)`.
  5. Outside the window: `Release(id, token, false, ..., next10am)`.
  6. A stale claim: `ReleaseStale(now-10min)`.

  Cancel (task 11) is `DeleteOne`. Retention (task 13) is `DeleteMember` behind a new `chatRemindersDeleteMember` seam.
- The settings sub-page (task 7) writes only through the six `applyPresence*` functions, and `presenceSaveFailed` is
  its failed-save outcome. Ritual On needs the owner's Conversations switch, enforced by the page (P39-14). The
  apply function judges no rights.
- The media screen (task 8) adds through `presence.AddMedia`:
  - it maps `MediaDuplicate` and `MediaFull` to its refusals;
  - the "regular sticker only" and animation checks happen before `AddMedia`;
  - its delete is `DeleteMediaByID(chatID, id)`, scoped to the chat.
- The banter branch (task 14) reads `presence.ListMedia` fresh and deletes a stale item on a 400 with `DeleteMediaByID`.
- The ritual lane (task 15) pages `presence.ListRitualChats(ctx, cursor, 500)` from `presence.RitualCursorStart`, and
  starts again from it after a short page.
- The ROADMAP's Phase 39 "Plans: TBD" line was not edited by batch A. The orchestrator or batch C updates it once
  all plans exist.
