# Phase 39 (Shows Up): coverage and API declaration

Status: all three batches are planned. Batch A is plans 39-01 to 39-06 (design tasks 1 to 6), batch B plans 39-07
to 39-13 (tasks 7 to 13) and batch C plans 39-14 to 39-19 (tasks 14 to 19); each batch's section says how its plans
were replayed, and the "Coverage check (all batches)" at the end maps SHOW-01 to SHOW-03 and the 19 design tasks to
the plans. The declarations below build on one another in plan order.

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

# Batch B1 (plans 39-07 to 39-10 = design tasks 7 to 10)

Status: written plan by plan; a plan is listed here only once its file exists in the phase directory and its replay
passed. The planner replayed each batch B1 plan on a scratch clone that already held the end state of plans 39-01 to
39-06 (the batch A replay, checked block for block against the committed batch A plan files), in order:

- each red step failed for its stated reason and each green step passed;
- `gofmt -l` on the plan's own Go files printed nothing (other files of `xenobot/modules` that `gofmt -l` lists were
  already unformatted at HEAD);
- `golangci-lint run --new-from-rev=42af151` (origin/main) printed `0 issues.`;
- `make check-translations` and `make check-docs` passed for every plan that touches a locale or a command;
- every AGENTS.md anchor was checked to occur exactly once at its point of the sequence;
- each rendered plan was applied mechanically, as its text says, to a fresh clone of the 39-06 state (plus the earlier
  B1 plans), and the result was byte-identical to the replayed commit.

## Plans (batch B1)

| Plan | Wave | Design task | Commit subject | Depends on |
|------|------|-------------|----------------|------------|
| 39-07 | 7 | 7 Gestures sub-page | `feat(showsup): Gestures settings sub-page for the Shows Up switches` | 39-01 to 39-06 |
| 39-08 | 8 | 8 media screen and typed add | `feat(showsup): sticker and GIF list on the Gestures media screen` | 39-07 |
| 39-09 | 9 | 9 reaction routing and exclusions | `feat(showsup): route the reaction commands and archive an admin's highlight` | 39-08 |
| 39-10 | 10 | 10 translate lane | `feat(showsup): translate a logged message on a member's 🤓 reaction` | 39-09 |

## API declaration (state after plan 39-07)

### `xenobot/modules/settings_presence_gestures.go` (new, 39-07)

- Constants: `settingsActPresenceGestures = "pa"`; the six controls of page `pr`:

  | Constant | Code | Switch | Apply function (39-06) | Gate when turning on |
  |----------|------|--------|------------------------|----------------------|
  | `settingsPresenceControlTranslate` | `tw` | `react_translate` | `applyPresenceReactTranslate` | `settingsGesturesGateConvLog` |
  | `settingsPresenceControlRemind` | `rq` | `react_remind` | `applyPresenceReactRemind` | `settingsGesturesGateNone` |
  | `settingsPresenceControlHighlight` | `hg` | `react_highlight` | `applyPresenceReactHighlight` | `settingsGesturesGateArchive` |
  | `settingsPresenceControlMedia` | `mz` | `media_banter` | `applyPresenceMediaBanter` | `settingsGesturesGateConv` |
  | `settingsPresenceControlMorning` | `rn` | `ritual_morning` | `applyPresenceRitualMorning` | `settingsGesturesGateConv` |
  | `settingsPresenceControlNight` | `rg` | `ritual_night` | `applyPresenceRitualNight` | `settingsGesturesGateConv` |

- `var settingsGesturesMediaList = presence.ListMedia`: the page's fresh read of the media list (a test seam).
- `type settingsGesturesGate int` with `settingsGesturesGateNone`, `settingsGesturesGateConv`,
  `settingsGesturesGateConvLog`, `settingsGesturesGateArchive`.
- `type settingsGesturesSwitch struct { control, lineKey, buttonKey string; gate settingsGesturesGate; read func(presence.Settings) bool; apply func(context.Context, int64, bool, int64) presenceApplyResult }`.
- `func settingsGesturesSwitches() []settingsGesturesSwitch`: the table, in page order `tw rq hg mz rn rg`.
- `type settingsGesturesState struct { MediaItems int; ConvUnlocked, LogUnlocked bool }`.
- `func settingsPresenceGesturesActions() map[string]settingsPageAction`: `pa` only (`settingsRightAdmin`, `Validate`
  requires `c`). Plan 39-08 extends it with the media actions.
- `func settingsPresenceGesturesControls() map[string]settingsControl`: the six controls (`settingsRightChangeInfo`,
  `Actions: []string{settingsActToggle}`, `Validate: settingsEditSwitchValue`).
- `func settingsGesturesInactive(stored presence.Settings, st settingsGesturesState) []string`: the note keys
  `settings_pa_inactive_translate` (translate on, Conversations or Message log locked),
  `settings_pa_inactive_highlight` (highlight on, the archive not both linked and on), `settings_pa_inactive_ai`
  (stickers and GIFs or a daily line on, Conversations locked).
- `func renderSettingsPresenceGestures(v settingsView, stored presence.Settings, st settingsGesturesState, notice string) settingsScreen`:
  pure; after 39-07 the keyboard is six full-width toggles and `[Back (a=op p=pr) | Close]`, 7 rows.
- `func settingsGesturesRow(p *settingsPress, stored *presence.Settings) (presence.Settings, bool)`,
  `func settingsGesturesDraw(p *settingsPress, stored *presence.Settings, notice string) *settingsScreen` (reads the
  media list and the owner locks for view; a read error is the cannot-open edit),
  `func settingsPresenceRunGestures(p *settingsPress) *settingsScreen`,
  `func settingsGesturesGateOpen(p *settingsPress, gate settingsGesturesGate, stored presence.Settings) bool`,
  `func settingsPresenceSetGesture(sw settingsGesturesSwitch) func(*settingsPress, string) *settingsScreen`.

### `xenobot/modules/settings_presence.go` (39-07)

- `settingsPresenceMergeControls` and `settingsPresenceMergeActions` copy the Gestures controls and actions.
- `renderSettingsPresence`: the archive row is `[settings_btn_pr_archive (a=ph) | settings_btn_pr_gestures (a=pa)]`;
  page `pr` keeps 8 rows.

### Locale keys after 39-07

- New in all 8 files (21), inserted right after `settings_btn_pm_view` in this order: `settings_btn_pr_gestures`,
  `settings_pa_title`, `settings_pa_intro`, `settings_pa_translate_line`, `settings_pa_remind_line`,
  `settings_pa_highlight_line`, `settings_pa_media_line` (`{state}`, `{count}`), `settings_pa_morning_line`,
  `settings_pa_night_line`, `settings_pa_inactive_translate`, `settings_pa_inactive_highlight`,
  `settings_pa_inactive_ai`, `settings_pa_admin_note`, `settings_pa_notice`, `settings_pa_hint`,
  `settings_btn_pa_translate`, `settings_btn_pa_remind`, `settings_btn_pa_highlight`, `settings_btn_pa_media`,
  `settings_btn_pa_morning`, `settings_btn_pa_night` (each button `{state}`).
- Edited: `settings_btn_pr_archive` (en `📌 Archive →`, uk `📌 Архів →`); its `settingsLocaleLimits` row is `{14, 18}`
  and it sits in the two-column list of `TestSettingsLabelLengths` with `settings_btn_pr_gestures`.
- The last key of the inserted block is `settings_btn_pa_night`, a stable anchor for 39-08's keys.

### Tests and test helpers after 39-07 (names later plans must not redeclare in `xenobot/modules`)

- Tests: `TestSettingsGestures`, `TestSettingsGesturesGates`, `TestSettingsGesturesForged`,
  `TestSettingsAuthorityGestures`, `TestSettingsGesturesStaffGroup`, `TestSettingsGesturesCallbackBytes`,
  `TestSettingsGesturesPageFitsEveryLocale`, `TestPhase39Codes` (`settings_presence_gestures_test.go`);
  `TestPhase33Codes` lists `pa` and the six controls.
- Helpers: `settingsGesturesMenu(t, conv, log bool) (*settingsListEnv, *settingsBlacklistMenu)`,
  `settingsGesturesToggle(control, v string) []string`, `settingsGesturesLinkArchive(t, chatID)`,
  `settingsGesturesAllOn() presence.Settings`, `settingsGesturesCombos() []presence.Settings`.
- Exact shapes plan 39-08 changes on purpose (feature growth, the eighth row): `TestSettingsGestures` expects row widths
  `[1 1 1 1 1 1 2]`, and `TestSettingsGesturesPageFitsEveryLocale` expects exactly 7 rows on the sub-page.

### Departures and refinements in 39-07 (no design value changed)

1. The design's eighth Gestures row (`[📎 Manage stickers & GIFs →]`, action `pe`) and its two keys
   (`settings_btn_pa_media_list`, `settings_pa_wait_ended`) are added by plan 39-08 with the media screen they open.
2. Highlight's gate is a linked archive (`ArchiveChatID != 0`, `settings_ph_need_target`), its inactive note shows while
   the archive is not both linked and on.
3. The page draws the owner locks through `settingsPresenceChatLocksForView` (a read error draws them locked); a switch
   being turned on reads them through `settingsPresenceChatLocks`, and a read error is the cannot-open edit.
4. `TestSettingsGesturesPageFitsEveryLocale` sweeps the 64 combinations in the longest state plus one all-unlocked
   pass, in the private view only.

## AGENTS.md anchors after plan 39-07

Each line below occurs exactly once after plan 39-07 (checked with `grep -cF` on the replayed AGENTS.md).

The Presence bullet's Gestures sentence (P39-20) ends:

```text
all 64 stored combinations in the longest state, and `TestPhase39Codes`).
```

The Testing bullet "Phase 39 test families" ends:

```text
`TestPhase33Codes` lists `pa` and the six controls.
```

The batch A anchors of the Data bullets (the six `chat_presence` columns, `chat_reminders`, `chat_presence_media`) and of
the chatprompt Go-rules bullet are unchanged by 39-07.

## API declaration (state after plan 39-08)

### `xenobot/modules/settings_presence_media.go` (new, 39-08)

- Constants: `settingsActPresenceMedia = "pe"` (open the media screen), `settingsActPresenceMediaAdd = "pd"`,
  `settingsActPresenceMediaCancel = "pz"` (field `t` = `g`), `settingsActPresenceMediaRemove = "pn"` (field `r`, the
  row ID), `settingsPresencePartMedia = "g"` (the typed part on page `pr`), `settingsMediaDeletePerRow = 5`.
- Seams: `var settingsMediaAdd = presence.AddMedia`, `var settingsMediaDelete = presence.DeleteMediaByID`.
- `func settingsPresenceMediaActions() map[string]settingsPageAction`: `pe` and `pz` need `settingsRightAdmin`, `pd`
  and `pn` `settingsRightChangeInfo`; every `Validate` requires the private owner field `c`; `pn` reads `r` through
  `settingsListParseID`.
- `init()` registers `settingsTypedParts[settingsTypedPartKey("pr", "g")]`: `Part` `g`, `CancelCode` `pz`, `Right`
  `settingsRightChangeInfo`, `Typed` `settingsPresenceTypedMedia`, `WaitEndedKey` `settings_pa_wait_ended`.
- `func renderSettingsPresenceMedia(v settingsView, items []models.ChatPresenceMedia, notice string) settingsScreen`:
  pure; the intro (`{max}`), one numbered line per item (a sticker's emoji escaped), `[➕ Add]` while
  `len(items) < presence.MaxMedia`, `🗑 N` buttons five to a row (a row ID over 17 digits gets no button and counts in
  `Omitted`), `[Back (a=pa) | Close]`; at most 4 rows.
- `func renderSettingsPresenceMediaPrompt(v settingsView, until time.Time, replaced bool) settingsScreen` and
  `func settingsMediaCancelRow(k *settingsKeyboard, v settingsView) []gotgbot.InlineKeyboardButton` (one row).
- `func settingsMediaRead(p *settingsPress) ([]models.ChatPresenceMedia, bool)`,
  `func settingsMediaDraw(p *settingsPress, notice string) *settingsScreen`,
  `func settingsPresenceRunMedia`, `settingsPresenceRunMediaAdd`, `settingsPresenceRunMediaCancel`,
  `settingsPresenceRunMediaRemove` (each `func(p *settingsPress) *settingsScreen`).
- `func settingsMediaItemOf(msg *gotgbot.Message, by int64) (presence.MediaItem, bool)`: a regular sticker
  (`gotgbot.StickerTypeRegular`, its emoji as the label) or an animation; anything else, and an empty or over-long file
  ID, is false.
- `func settingsPresenceTypedMedia(r *settingsInputReply)` and `func settingsMediaSendSaved(r *settingsInputReply)`.

### `xenobot/modules/settings_presence_gestures.go` (39-08)

- `settingsPresenceGesturesActions` also copies `settingsPresenceMediaActions`.
- `renderSettingsPresenceGestures`: an eighth row, full width, `settings_btn_pa_media_list` (`a=pe`), right above the
  navigation row: widths `[1 1 1 1 1 1 1 2]`.

### Locale keys after 39-08

- New in all 8 files (14), inserted right after `settings_btn_pa_night` in this order: `settings_btn_pa_media_list`,
  `settings_pa_wait_ended`, `settings_pe_title`, `settings_pe_intro` (`{max}`), `settings_pe_empty`,
  `settings_pe_item_sticker` (`{n}`, `{emoji}`), `settings_pe_item_gif` (`{n}`), `settings_btn_pe_add`,
  `settings_pe_wait`, `settings_pe_saved`, `settings_pe_refuse_kind`, `settings_pe_refuse_full` (`{max}`),
  `settings_pe_refuse_exists`, `settings_pe_removed`. The last key of the block is `settings_pe_removed`.
- `settings_btn_pa_media_list` and `settings_btn_pe_add` are in the full-width list of `TestSettingsLabelLengths`; all
  14 have `settingsLocaleLimits` rows.

### Tests and test helpers after 39-08

- Test: `TestSettingsGesturesMedia` (`settings_presence_media_test.go`, nine subtests). Plan 39-07's tests now expect
  the eighth row, the media screen's sizes (largest button a delete, exactly 53 bytes) and the four codes.
- Helpers: `settingsMediaWorstItems(n int) []models.ChatPresenceMedia`, `settingsMediaSticker(unique, emoji string)
  gotgbot.Message`, `settingsMediaGIF(unique string) gotgbot.Message`, `settingsMediaSay(env, m, msg) []string`,
  `settingsMediaStored(t, chatID) []models.ChatPresenceMedia`, `settingsMediaSeed(t, chatID, unique)`,
  `settingsMediaWait(t, env, m)`, `settingsMediaWant(t, replies, key)`.

### Departures and refinements in 39-08 (no design value changed)

1. The typed handler's Staff Group answer is `common_callback_invalid_request`, not the design's
   `staff_unset_not_staff` (whose text says the group is not a Staff Group, false here, and names one); the Personality
   and Speaking up handlers answer the same way.
2. Managing the list needs no owner consent (only turning Stickers and GIFs on does, plan 39-07).
3. A duplicate gives the claim back and keeps the wait; a list filled meanwhile finishes the wait with
   `settings_pe_refuse_full` and closes the prompt; a stale Add on a full list writes no wait.
4. A delete is idempotent and answers `settings_pe_removed` only when a row went.
5. The prompt's Cancel row is built by `settingsMediaCancelRow`, because an inline copy duplicated
   `renderSettingsTimezonePrompt` and `dupl` reported it.

## AGENTS.md anchors after plan 39-08

Each line below occurs exactly once after plan 39-08.

The Presence bullet's media-screen sentence (appended after the 39-07 Gestures anchor) ends:

```text
chat ID and a 17-digit row ID, and no line logs a file ID (`TestSettingsGesturesMedia`).
```

The Testing bullet "Phase 39 test families" ends:

```text
`TestPhase33Codes` lists `pe`, `pd`, `pz` and `pn`.
```

The 39-07 anchor `all 64 stored combinations in the longest state, and `TestPhase39Codes`).` still occurs once (the
media sentence follows it on the same line); the 39-07 Testing anchor (`... lists `pa` and the six controls.`) also
still occurs once, with the 39-08 sentence after it.

## API declaration (state after plan 39-09)

### `xenobot/modules/showsup_reactions.go` (new, 39-09)

- Constants `showsUpCmdTranslate = "🤓"`, `showsUpCmdRemind = "🫡"`, `showsUpCmdHighlight = "🏆"`.
- `type showsUpCommand struct { emoji string; on func(presence.Settings) bool; archiveVote bool }`;
  `var showsUpCommands` = translate, remind, highlight (only highlight has `archiveVote` true).
- `func showsUpExcluded(s presence.Settings) map[string]struct{}`: every command emoji whose switch is on (nil when
  none): Emoji Consensus and the AI reaction palette leave them out.
- `func showsUpArchiveExcluded(s presence.Settings) map[string]struct{}`: the same without `archiveVote` commands
  (🤓 and 🫡 only): the archive count leaves them out.
- `func showsUpCommandSet(s presence.Settings, keep func(showsUpCommand) bool) map[string]struct{}`.
- `func showsUpWithout(emojis []string, excluded map[string]struct{}) []string`: returns `emojis` itself when nothing
  is excluded.
- `func showsUpHandleHighlight(ctx context.Context, b *gotgbot.Bot, mru *gotgbot.MessageReactionUpdated, settings presence.Settings)`.

### `xenobot/modules/presence_reactions.go` (39-09)

- `presenceDispatchReaction` order after 39-09: retraction; highlight (`settings.ReactHighlight` and 🏆 in `added`);
  `if mru.User == nil { return }`; consensus with `showsUpWithout(added, excluded)` and
  `showsUpWithout(removed, excluded)`, `excluded := showsUpExcluded(settings)`; archive; ✍ PM brief.
  Plan 39-10 inserts translate and plan 39-11 remind right after the `mru.User == nil` return, translate first.
- `presenceConsensusRetry` loops over `showsUpWithout(emojis, showsUpExcluded(settings))`.

### `xenobot/modules/presence_archive.go` (39-09)

- `func presenceArchiveFilterEmojis(emojis []string, mode string, excluded map[string]struct{}) []string` and
  `func presenceArchiveOp(mru *gotgbot.MessageReactionUpdated, mode string, excluded map[string]struct{}) string`.
- `presenceArchiveTrackAndCheck` returns only whether this add reached the threshold.
- `func presenceArchiveClaimAndDeliver(ctx context.Context, client *redis.Client, b *gotgbot.Bot, mru *gotgbot.MessageReactionUpdated, settings presence.Settings)`:
  latch and lockdown check, durable claim, latch set, delivery for the winner. Used by `presenceHandleArchive` and
  `showsUpHandleHighlight`.

### `xenobot/modules/chat_react.go` (39-09)

- `chatReactJob.excluded map[string]struct{}`, set in `chatReactWatch` (`showsUpExcluded(pres)`), applied in
  `chatReactProcessJob` right after `presenceAllowedPalette`.

### Tests and test helpers after 39-09

- Tests: `TestShowsUpDispatchOrder` (2 subtests), `TestShowsUpExclusions` (5), `TestShowsUpHighlight` (4)
  (`xenobot/modules/showsup_reactions_test.go`). Plan 39-10 leaves this file untouched: the anonymous 🤓 case is a row
  of `TestShowsUpTranslate`.
- Helpers: `const showsUpArchiveTarget int64 = -100999000339`, `showsUpArchiveSettings(t, translate, remind, highlight bool)`,
  `showsUpAdmins(t, ids ...int64)`, `showsUpArchiveChat(t) gotgbot.Chat`,
  `showsUpReactAs(env *archiveReactionEnv, chat gotgbot.Chat, msgID int64, actor *gotgbot.Chat, emojis ...string)`.

### Departures and refinements in 39-09 (no design value changed)

1. 🏆 joins the consensus and AI-palette exclusions while Highlight is on (P39-03 names "its emoji" for every command);
   only the archive count keeps a member's 🏆 as a vote.
2. `presenceConsensusRetry` also filters, so a switch turned on during the consensus cooldown is honoured.
3. The highlight branch repeats the vote path's defensive checks (chat type, bot, Staff Group of the group and the
   destination, Redis); a member's 🏆 with Highlight on costs one cached admin check.
4. A code block of a rendered plan always ends at a line end (the planner's render now asserts it), because a block
   that ended mid-line could not be applied byte for byte.

## AGENTS.md anchors after plan 39-09

Each line below occurs exactly once after plan 39-09.

The Presence bullet's reaction-command sentence (appended after the 39-08 media anchor, same line) ends:

```text
claims it first. It adds no goroutine, Redis key, drain or handler group (`TestShowsUpDispatchOrder`, `TestShowsUpExclusions`, `TestShowsUpHighlight`).
```

The Testing bullet "Phase 39 test families" ends:

```text
`showsUpArchiveChat`, `showsUpReactAs`).
```

The 39-08 anchors still occur once each, with the 39-09 sentences after them.

## API declaration (state after plan 39-10)

### `xenobot/modules/showsup_translate.go` (new, 39-10)

- Constants `chatTranslateQueueCapacity = 16`, `chatTranslateWorkerCount = 1`, `chatTranslateBudgetFamily = "tl:b"`,
  `chatTranslateLane = "translate"`, `showsUpTranslateMinLetters = 2`.
- Variables `showsUpTranslateCooldown = 30 * time.Second`, `showsUpTranslateLatchTTL = 24 * time.Hour`,
  `chatTranslateUserHourlyBudget int64 = 3`, `chatTranslateChatHourlyBudget int64 = 15`,
  `chatTranslateGlobalHourlyBudget int64 = 200`, `chatTranslateQueue chan chatTranslateTask`,
  `chatTranslateProcess = chatTranslateProcessTask`.
- Counters (`atomic.Int64`, for design task 16's `/stats` section): `chatTranslateDoneCount`, `chatTranslateSameCount`,
  `chatTranslateShedCount`, `chatTranslateCappedCount`, `chatTranslateFailedCount`.
- `type chatTranslateTask struct { bot *gotgbot.Bot; chatID, userID, messageID, threadID int64; provider, text string }`.
- Redis keys: `showsUpTranslateLatchKey(chatID, msgID int64) string` = `xenobot:presence:{<chat>}:tl:<msg>` (24 h) and
  `showsUpTranslateCooldownKey(chatID, userID int64) string` = `xenobot:presence:{<chat>}:tl:u:<user>` (30 s); budget
  keys `xenobot:chat:tl:b:u|c|g:...` through `chatReserveWith`.
- `func showsUpTake(ctx context.Context, client *redis.Client, key string, ttl time.Duration) bool` (`SET NX`; a Redis
  error is not taken): a shared helper later plans may reuse.
- `func showsUpTranslatable(text string) bool`, `func showsUpHandleTranslate(ctx context.Context, b *gotgbot.Bot, mru *gotgbot.MessageReactionUpdated)`,
  `func chatTranslateReleaseLatch(client *redis.Client, task chatTranslateTask)`, `func chatTranslateEnsureWorkers()`,
  `func chatTranslateWorker()`, `func chatTranslateEnqueue(task chatTranslateTask) bool`,
  `func chatTranslateProcessTask(task chatTranslateTask)`,
  `func chatTranslateSend(ctx context.Context, client *redis.Client, task chatTranslateTask, language, translated string)`.

### Other code after 39-10

- `presenceDispatchReaction`: retraction; highlight; anonymous return; **translate** (`settings.ReactTranslate` and 🤓
  in `added`, `showsUpHandleTranslate(stepCtx, b, mru)` on a `presenceStepContext`); consensus; archive; ✍ PM brief.
  Plan 39-11 inserts remind right after the translate block.
- `chatEnsureWorkers` ends with `chatLoreEnsureWorkers()` then `chatTranslateEnsureWorkers()`; design task 15 adds the
  ritual lane after it.

### Locale keys after 39-10

- New in all 8 files (2), inserted right after `settings_pe_removed`: `showsup_translate_header` and
  `showsup_translate_header_cut` (each `{language}`, plain text). The last key of the block is
  `showsup_translate_header_cut`, a stable anchor for later `showsup_` keys.
- `xenobot/i18n/showsup_locale_test.go` holds `showsUpLocaleLimits` (two rows: `{40, 50}` and `{70, 80}`),
  `showsUpPlainKeys` (the keys sent with no parse mode) and `TestShowsUpLocaleKeys`; every later `showsup_` key adds a row
  (and, if it is sent as plain text, joins `showsUpPlainKeys`).

### Tests and test helpers after 39-10

- Tests: `TestShowsUpTranslate` (7 subtests) and `TestShutdownEndsChatTranslate` (`xenobot/modules/showsup_translate_test.go`),
  `TestShowsUpLocaleKeys` (`xenobot/i18n/showsup_locale_test.go`).
- Helpers (package `modules`): `newShowsUpTranslateEnv(t) *chatReactEnv` (the AI reaction environment plus
  `LoadPresence`, the log and Translate on, consensus and retraction off, `chatAudienceAdmin` false),
  `showsUpTranslateSeed(t, env, msgID, text)`, `showsUpTranslateReact(t, env, msgID, user, oldEmojis, newEmojis)` (a nil
  user is an anonymous admin; waits for `chatJobs`), `showsUpTranslateHeader(t, env, key) string`,
  `var showsUpZeroWidthSpace`. Package `i18n`: `showsUpKeyPrefix`, `showsUpLimit`, `showsUpLocaleLimits`,
  `showsUpPlainKeys`.

### Departures and refinements in 39-10 (no design value changed)

1. `showsUpLocaleLimits` and `TestShowsUpLocaleKeys` are created here, with the first `showsup_` keys, not in design
   task 17 (which adds the later rows and the fit sweeps).
2. `TestShutdownEndsChatTranslate` is added beside `TestShowsUpTranslate` (AGENTS.md proves every `StopChat` lane).
3. The header names the group language by its own name; the seven other languages use a bracketed form with no
   grammatical case.
4. A send refused with a 4xx other than 429 keeps the latch; a 429, a pacer refusal, a 5xx or a transport error gives
   it back.
5. A refusal is counted as failed (the five counters of P39-23).
6. `TestShowsUpDispatchOrder` is not extended; the anonymous 🤓 case is a row of `TestShowsUpTranslate`.

## AGENTS.md anchors after plan 39-10

Each line below occurs exactly once after plan 39-10.

Startup and shutdown, the new bullet after the Phase 38 follow-up loop bullet, ends:

```text
worst case and `stop_grace_period: 75s` are unchanged (`TestShutdownEndsChatTranslate`).
```

The Presence bullet's translate sentence (after the 39-09 anchor, same line) ends:

```text
never called) and no canned line is posted (`TestShowsUpTranslate`, `TestShutdownEndsChatTranslate`).
```

The Testing bullet "Phase 39 test families" ends:

```text
`showsup_` keys of the locale files, so a plan that adds a `showsup_` key adds its row.
```

# Batch B2 (plans 39-11 to 39-13 = design tasks 11 to 13)

Status: written plan by plan; a plan is listed here only once its file exists in the phase directory and its replay
passed. The planner replayed each batch B2 plan on a scratch clone that already held the end state of plans 39-01 to
39-10 (the batch A and B1 replays), in order:

- each red step failed for its stated reason and each green step passed;
- `gofmt -l` on the plan's own Go files printed nothing;
- `golangci-lint run --new-from-rev=42af151` (origin/main) printed `0 issues.`;
- `make check-translations` and `make check-docs` passed for every plan that touches a locale;
- every AGENTS.md anchor was checked to occur exactly once at its point of the sequence;
- each rendered plan was applied mechanically, as its text says, to a fresh clone of the previous state, and the result
  was byte-identical to the replayed commit;
- the mutation checks each plan lists failed exactly in the subtest it names.

## Plans (batch B2)

| Plan | Wave | Design task | Commit subject | Depends on |
|------|------|-------------|----------------|------------|
| 39-11 | 11 | 11 remind creation and cancel | `feat(showsup): remind a member in private on their 🫡 reaction` | 39-02, 39-09, 39-10 |
| 39-12 | 12 | 12 worker and delivery | `feat(showsup): deliver a member's reminder in private the next morning` | 39-02, 39-11 |
| 39-13 | 13 | 13 retention | `feat(showsup): a leave and /forgetme delete a member's reminders` | 39-02, 39-12 |

## API declaration (state after plan 39-11)

### `xenobot/modules/showsup_remind.go` (new, 39-11)

- Constants `showsUpRemindDueHour = 10`, `showsUpRecordTimeout = 5 * time.Second`, `showsUpTitleRunes = 64`,
  `showsUpSupergroupBase int64 = -1000000000000`.
- Variables `showsUpNow = time.Now` (the clock of the Shows Up features; plan 39-12 and later plans read it),
  `showsUpRemindMinLead = 6 * time.Hour`, `showsUpRemindCreateTimeout = 12 * time.Second`,
  `showsUpRemindStampTTL = 10 * time.Minute`, the seams `showsUpRemindAdd = reminder.Add` and
  `showsUpRemindDeleteOne = reminder.DeleteOne`.
- Counters (`atomic.Int64`, P39-23, for design task 16): `showsUpRemindMadeCount`, `showsUpRemindCancelledCount`,
  `showsUpRemindDroppedCount` (the worker of plan 39-12 counts its drops here too).
- Redis key `showsUpRemindStampKey(chatID, msgID, userID int64) string` = `xenobot:presence:{<chat>}:rmd:s:<msg>:<user>`
  (10 minutes), written only by `showsUpRemindStampScript` (strict: an update equal to or older than the stored stamp is
  stale).
- Shared helpers later plans reuse: `showsUpRecordContext(ctx) (context.Context, context.CancelFunc)` (WithoutCancel, 5 s),
  `showsUpJumpURL(chatID, msgID int64) string` (`t.me/c/` for a supergroup ID at or below -1000000000000, else ""),
  `showsUpRemindTitle(title string, chatID int64) string` (`chatprompt.Clean(title, 64)` or the chat ID),
  `showsUpRemindKeyboard(chatID, msgID int64) *gotgbot.InlineKeyboardMarkup` (the `showsup_remind_button` URL button, nil
  without a link), `showsUpRateLimited(err error) bool` (`ratelimit.ErrRateLimited` or a Telegram 429).
- `func showsUpRemindDue(now time.Time, loc *time.Location) time.Time`: the next 10:00 of the zone at least six hours away.
- `func showsUpHandleRemind(b *gotgbot.Bot, mru *gotgbot.MessageReactionUpdated, added bool, updateID int64)` (its own
  12 s context from `chatContext()`), `showsUpRemindCreate(ctx, b, mru, updateID)`, `showsUpRemindCancel(ctx, mru,
  updateID)`, `showsUpRemindStamp(ctx, client, chatID, msgID, userID, updateID) (bool, error)`,
  `showsUpRemindStampHeld(ctx, client, chatID, msgID, userID, updateID) bool`, `showsUpRemindChat(ctx, b, chatID)
  (*gotgbot.ChatFullInfo, error)`, `showsUpRemindDelete(ctx, chatID, userID, msgID int64) bool`,
  `showsUpRemindConfirm(ctx, b, chatID, userID, msgID int64, text string)`.

### Other code after 39-11

- `presenceDispatchReaction`: retraction; highlight; anonymous return; translate; **remind**
  (`settings.ReactRemind` and 🫡 in `added` or `removed`: `showsUpHandleRemind(b, mru, slices.Contains(added,
  showsUpCmdRemind), updateID)`); consensus; archive; ✍ PM brief.

### Locale keys after 39-11

- New in all 8 files (3), inserted right after `showsup_translate_header_cut`: `showsup_remind_confirm` (`{group}`,
  `{date}`, `{time}`, `{zone}`), `showsup_remind_line` (`{group}`, sent by plan 39-12), `showsup_remind_button`. All three
  are plain text (in `showsUpPlainKeys`); their `showsUpLocaleLimits` rows are `{100, 120}`, `{50, 70}` and `{24, 28}`.
  The last key of the block is `showsup_remind_button`, a stable anchor for later `showsup_` keys.

### Tests and test helpers after 39-11 (names later plans must not redeclare in `xenobot/modules`)

- Tests: `TestShowsUpRemindCreate` (7 subtests) and `TestShowsUpRemindCancel` (5) (`xenobot/modules/showsup_remind_test.go`).
- Helpers: `showsUpRemindClient` (type: `getChat` with the protected flag or an error, private sends refused with a
  scripted error; methods `set(protected bool, getChatErr, privateErr error)`, `counts() (getChats, private int)`),
  `showsUpRemindEnv` (type over `*chatEnv`; methods `clock`, `at(now, zone)`, `reaction(user, msgID, old, new)
  *gotgbot.Update`, `process(u)` (never waits for `chatJobs`), `tap`, `untap`, `memberRows(userID)`,
  `privateSends(userID) []map[string]any`), `newShowsUpRemindEnv(t)` (the chat env plus `LoadPresence`, Remind on,
  `showsUpNow` and the zone settable), `showsUpRemindDefaultNow(t)` (08:00 Tuesday 2026-12-01, Europe/Kyiv),
  `showsUpRemindRows(t, chatID)`, `showsUpRemindConfirmText(t, group, date, clock, zone)`, `showsUpRemindButtons(t, params)`.

### Departures and refinements in 39-11 (no design value changed)

1. The gate order is Redis, the lockdown, then the Conversations settings for the audience (an unreadable setting stores
   nothing).
2. The stamp script treats an equal update ID as stale, so a redelivered add makes no second `getChat`.
3. A removal is honoured without Redis and when its stamp cannot be written; a re-check that cannot read the stamp
   deletes the row; a stale removal deletes nothing.
4. A cap or a repeat is silent (no new locale text).
5. The confirmation and the delivery line are plain text in the group's language; the title is `chatprompt.Clean(title,
   64)` or the chat ID. The confirmation follows the style guide's colon rule ("🫡 Noted: I will remind you ...").
6. The text and keyboard are built before the insert; the deletes after a refused confirmation and the re-check's delete
   run on `showsUpRecordContext`; a send cut by a shutdown keeps the row (unknown).
7. `thread_id` is 0.
8. `showsup_remind_line` is added here with the other two keys; plan 39-12 sends it.
9. Only the three counters the creation moves exist after 39-11; plan 39-12 adds sent and deferred.
10. Accepted limit: a removal that lands after the re-check and before the confirmation leaves a confirmation of a
    reminder that no longer exists.
11. `/forgetme` already writes the forget marker unconditionally (`chat.go`, Phase 38 review CR-01), so P39-19's widened
    marker condition concerns only `chatForgetMemberAt` (plan 39-13).

## AGENTS.md anchors after plan 39-11

Each line below occurs exactly once after plan 39-11.

Startup and shutdown, the Phase 39 translate bullet (with the remind sentence appended), ends:

```text
and adds no drain, handler registration or allowance (`TestShowsUpRemindCreate`).
```

The Presence bullet's remind sentence (after the 39-10 translate anchor, same line) ends:

```text
cannot be written (`TestShowsUpRemindCreate`, `TestShowsUpRemindCancel`).
```

The Testing bullet "Phase 39 test families" ends:

```text
never wait for `chatJobs` there, which would deadlock on the outer handler's count.
```

## API declaration (state after plan 39-12)

### `xenobot/modules/showsup_worker.go` (new, 39-12)

- `func StartShowsUpWorker(b *gotgbot.Bot)`: one tick at once, then one per `showsUpTick` until `chatContext()` ends; a
  second call while a loop runs starts nothing (`showsUpWorkerRunning() bool`, guarded by `showsUpWorkerMu` and the
  channel `showsUpWorkerDone`, closed when the loop ended). No stop function: `StopChat` ends the loop.
- `func showsUpTickOnce(ctx context.Context, b *gotgbot.Bot)`: today only `runShowsUpRemindCycle`; **design task 15 adds
  the ritual cycle here**.
- `func runShowsUpRemindCycle(ctx context.Context, b *gotgbot.Bot) int` (rows handled; no provider gate; no Redis: 0),
  `showsUpRemindReleaseStale(ctx, start) bool`, `showsUpRemindClaim(ctx, start, token) []models.ChatReminder`,
  `showsUpHandleRow(ctx, b, row, token, start)` (cycle guard, `chatJobs`, `chatDraining`),
  `showsUpRemindGiveBack(ctx, row, token, due)`, `showsUpRemindNextTen(now, loc) time.Time`.
- Variables: `showsUpRemindProcess = showsUpRemindProcessRow` (the goroutine reaches the sends only through it), the seams
  `showsUpRemindTake = reminder.Take` and `showsUpRemindSwitch = presence.GetFresh`; `showsUpTick = time.Minute`,
  `showsUpRemindBatch = 10`, `showsUpRemindStaleClaim = 10 * time.Minute`, `showsUpRemindCycleGuard = 4 * time.Minute`,
  `showsUpRemindJobTimeout = 30 * time.Second`, `showsUpRemindBusyWait = 10 * time.Minute`, `showsUpRemindOverdueDays = 2`,
  `showsUpRemindWindowStart = 9`, `showsUpRemindWindowEnd = 21`; counters `showsUpRemindSentCount` and
  `showsUpRemindDeferredCount` (`atomic.Int64`; drops count in 39-11's `showsUpRemindDroppedCount`).
- Types: `showsUpRemindOutcome` (`showsUpRemindNext`, `showsUpRemindDrop`, `showsUpRemindLost`, `showsUpRemindLater`,
  `showsUpRemindDone`), `showsUpRemindStep{outcome, due, why}`, `showsUpRemindJob` (pointer methods `now`, `busy`,
  `overdue`, `group`, `window`, `forgotten`, `member`, `forward`, `line`, `fields`, `end`), `showsUpRemindDropStep(why)`,
  `showsUpRemindMemberStep(merged gotgbot.MergedChatMember)`. Step order: overdue, group, window, forgotten, member,
  forgotten again, then the forward (take first, then `ForwardMessageWithContext`, then the line).

### `xenobot/modules/showsup_worker_testtools.go` (new, 39-12, build tag `testtools`)

- `func StopShowsUpWorkerForTest()`: cancels the pool, waits for the loop, restores the pool (as
  `StopFollowupWorkerForTest`).

### Other code after 39-12

- `main.go`: `modules.StartShowsUpWorker(b)` right after `modules.StartFollowupWorker(b)` (the only line added; `main.go`
  stays as it was at HEAD otherwise, gofmt-dirty line included). `main_test.go`: `modules.StopShowsUpWorkerForTest()`
  right after `modules.StopFollowupWorkerForTest()`.

### Locale keys after 39-12

- None added; `showsup_remind_line` (added by 39-11) is sent here.

### Tests and test helpers after 39-12 (names later plans must not redeclare in `xenobot/modules`)

- Tests (`xenobot/modules/showsup_worker_test.go`): `TestShowsUpWorkerSends`, `TestShowsUpWorkerWindow` (6 subtests),
  `TestShowsUpWorkerDrops` (10), `TestShowsUpWorkerDefers` (4), `TestShowsUpWorkerForgetDuringSend` (3),
  `TestShowsUpWorkerTwoReplicas`, `TestShowsUpWorkerStale`, `TestShutdownEndsShowsUp`.
- Helpers: `showsUpWorkerClient` (type: answers `forwardMessage` itself, scripted member and forward errors, an
  `onMember` hook; methods `set(memberErr, forwardErr error, onMember func(ctx context.Context))`, `forwardCount() int`,
  `lastForward() map[string]any`), `showsUpWorkerEnv` (type; methods `seed(userID, msgID)`, `seedIn(chatID, userID, msgID,
  due)`, `cycle() int`, `wantNothingSent(t, userID, before, why)`, `wantPending(t, userID, want, why)`),
  `newShowsUpWorkerEnv(t)` (group "Facility 7"), `showsUpWorkerDefaultNow(t)`, `showsUpRemindLineText(t, group)`.

### Departures and refinements in 39-12 (no design value changed)

1. No `chatAnyProviderConfigured()` gate (a reminder needs no provider); the root package's postInit test therefore runs
   a cycle on its SQLite handle with no `chat_reminders` table, which logs one debug line, and `main_test.go` stops the
   loop before it restores `db.DB`.
2. The tick function is `showsUpTickOnce`, which design task 15 extends with the ritual cycle; the interval is `showsUpTick`.
3. `showsUpRemindJobTimeout` (30 s) and the 4-minute cycle guard are the planner's numbers, sized to end a cycle inside
   the 10-minute stale release.
4. The forget marker is read twice (after the window and right before the take), as the follow-up worker does.
5. Every drop is the token-checked `reminder.Take`; a take error at the forward gives the row back free for ten minutes
   and sends nothing; a drop whose take fails stays claimed until the stale release.
6. An unknown member status gives the row back for ten minutes; a member read cut by a shutdown gives it back unchanged.
7. `reminder.Release` is always uncounted (`maxAttempts` 1 is inert).
8. The delivery line uses `AllowSendingWithoutReply` true and the chats table's cached title (or the chat ID).
9. A rate-limited forward whose row cannot be restored (a newer row exists) is dropped with a debug line.
10. `main.go` is not gofmt-clean at HEAD; the plan adds one line and never formats it.

## AGENTS.md anchors after plan 39-12

Each line below occurs exactly once after plan 39-12.

Startup and shutdown: the 39-11 translate bullet still ends with its 39-11 anchor (unchanged, still unique); right after
it a new bullet (the Shows Up loop) ends:

```text
before it restores `db.DB` (`TestShutdownEndsShowsUp`).
```

The Presence bullet's delivery sentence (appended on the same line after the 39-11 remind sentence, whose 39-11 anchor
is still unique but no longer ends the line) ends:

```text
`TestShowsUpWorkerStale`, `TestShutdownEndsShowsUp`).
```

The Testing bullet "Phase 39 test families" ends:

```text
`main_test.go` stops the loop through `StopShowsUpWorkerForTest`.
```

## API declaration (state after plan 39-13, the end of batch B2)

### `xenobot/modules/chat_memory.go` (39-13)

- `var chatRemindersDeleteMember = reminder.DeleteMember` (a seam: one member's reminders of one group, pending and
  acting alike; returns `(int64, error)`).
- `func chatRemindOn(ctx context.Context, chatID int64) bool`: `presenceSettingsGet` (cached); an error counts as on.
- `chatForgetMemberAt(ctx, chatID, userID, at)`: writes the forget marker when `chatMemoriesOn(ctx, chatID) ||
  chatRemindOn(ctx, chatID)`, then deletes notes, follow-ups and reminders, each tried whatever the others did; a failed
  reminder delete is the Warn line `[Chat] the reminders of a leaving member could not be deleted` with `chat_id` and
  `user_id` only.

### `xenobot/modules/chat.go` (39-13)

- `forgetMe`: the forget marker first (unchanged: every group), then three deletes (notes, follow-ups, reminders through
  `chatRemindersDeleteMember(ctx, chat.Id, userID)`); `chat_forgetme_failed` when any delete fails,
  `chat_forgetme_done` when any of the three removed something, else `chat_forgetme_nothing`.

### Locale keys after 39-13

- Edited in all 8 files (2): `chat_forgetme_done` and `chat_forgetme_nothing` name reminders (no placeholder, as before);
  `chat_forgetme_failed` is unchanged. No new key.

### Tests and test helpers after 39-13 (names later plans must not redeclare in `xenobot/modules`)

- `xenobot/modules/chat_forget_test.go`: helpers `forgetSeedReminder(t, chatID, userID, msgID int64, acting bool)` and
  `forgetReminderCount(t, chatID, userID int64) int64`; `newForgetEnv` now also seeds four reminders (Alice 31 pending and
  32 acting, Bob 33, Alice 34 in the other group) and `want` checks them; new subtests of `TestChatForgetMember`:
  `a failed reminder delete is logged by IDs and the goodbye still goes`, `a leave writes the forget marker when memories
  or Remind are on` (7 subtests in all).
- `xenobot/modules/chat_memory_test.go`: new subtests of `TestForgetMeCommand`: `only reminders`, `a failed reminder
  delete` (5 subtests in all). Every earlier assertion of both tests is unchanged; the diff of the two test files only adds
  lines.

### Departures and refinements in 39-13 (no design value changed)

1. `/forgetme` already writes the forget marker in every group (Phase 38 review CR-01), so P39-19's widened condition
   applies only to `chatForgetMemberAt`; `forgetMe`'s marker line is unchanged.
2. An unreadable Remind switch counts as on for the marker (the marker only ever stops a send).
3. The seam `chatRemindersDeleteMember` lives in `chat_memory.go` beside `chatForgetMemberAt` (the follow-up seam lives in
   `chat_settings.go`); both callers use it.
4. The reminder delete of a leave runs after the notes and follow-up deletes, whatever they did; the existing
   failed-delete subtest's count of "leaving member" lines is still one, because its reminder delete succeeds.
5. `chat_forgetme_failed` keeps its text (P39-22 edits only the two other keys); the `/forgetme` keys have no limits
   table, `TestLocaleStyle` and the placeholder guard hold them. Spanish uses "recordatorios" for reminders and keeps
   "recordatorios de seguimiento" for follow-ups.
6. Note for batch C (help task): the `chat_help_msg` line "/forgetme — deletes the notes I keep about you in this
   group." already omitted follow-ups (since Phase 38) and now also omits reminders; P39-22 edits only the two answer
   keys, so 39-13 leaves it. The Gestures notice (`settings_pa_notice`) and the Remembers and memory notices enumerate
   nothing `/forgetme` would now miss (checked after 39-13).

## AGENTS.md anchors after plan 39-13 (for batch C)

Each line below occurs exactly once after plan 39-13.

The Chat bullets' P36-05 (/forgetme) paragraph: its edited third line starts with (unique):

```text
    `chat_forgetme_failed` when any delete fails (both texts name reminders since Phase 39).
```

The P38-01 retention paragraph ends:

```text
`/forgetme` already wrote the marker in every group, so its marker is unchanged.
```

The `chat_reminders` Data bullet's retention sentence ends:

```text
A seen leave and `/forgetme` delete one member's rows of the group (`chatRemindersDeleteMember`, P39-19).
```

The Testing bullet "Phase 39 test families" ends:

```text
`a leave writes the forget marker when memories or Remind are on`, `only reminders` and `a failed reminder delete`).
```

Still unique from earlier plans and unchanged by 39-13: the 39-12 anchors of the Shows Up loop's Startup bullet and of
the Presence bullet's delivery sentence.

# Batch C (plans 39-14 to 39-19 = design tasks 14 to 19)

Status: written plan by plan; a plan is listed here only once its file exists in the phase directory and its replay
passed. The planner replayed each batch C plan on a scratch clone that already held the end state of plans 39-01 to
39-13 (the batch A, B1 and B2 replays), in order:

- each red step failed for its stated reason and each green step passed;
- `gofmt -l` on the plan's own Go files printed nothing;
- `golangci-lint run --new-from-rev=42af151` (origin/main) printed `0 issues.`;
- `make check-translations` and `make check-docs` passed for every plan that touches a locale;
- every AGENTS.md anchor was checked to occur exactly once at its point of the sequence;
- each rendered plan was applied mechanically, as its text says, to a fresh clone of the previous state, and the result
  was byte-identical to the replayed commit (`diff -rq`, no `.git`);
- the mutation checks each plan lists failed exactly in the subtest it names;
- `gsd_run query verify.plan-structure` and `gsd_run query frontmatter.validate --schema plan` reported `valid: true`.

## Plans (batch C)

| Plan | Wave | Design task | Commit subject | Depends on |
|------|------|-------------|----------------|------------|
| 39-14 | 14 | 14 Media banter | `feat(showsup): answer a sticker or GIF with one of the group's own` | 39-03, 39-08, 39-13 |
| 39-15 | 15 | 15 Rituals | `feat(showsup): a quiet morning and night line in the group's own zone` | 39-03, 39-04, 39-08, 39-12, 39-14 |
| 39-16 | 16 | 16 Stats | `feat(showsup): show the Shows Up counters in the developer /stats` | 39-10, 39-11, 39-12, 39-14, 39-15 |
| 39-17 | 17 | 17 Safety sweeps | `test(showsup): logs carry IDs only and requests carry no IDs` | 39-10, 39-11, 39-12, 39-14, 39-15, 39-16 |
| 39-18 | 18 | 18 End to end | `test(showsup): the whole phase end to end through the dispatcher` | 39-07, 39-08, 39-09, 39-10, 39-11, 39-12, 39-14, 39-15, 39-17 |
| 39-19 | 19 | 19 Docs and rules | `fix(showsup): the help names the reaction commands and what /forgetme deletes`, then `docs(agents): roll up the Phase 39 handler groups and Redis keys` | 39-07, 39-13, 39-18 |

## API declaration (state after plan 39-14)

### `xenobot/modules/showsup_banter.go` (new, 39-14)

- Constants `showsUpBanterSticker` (= `models.ChatPresenceMediaSticker`), `showsUpBanterGIF` (= `models.ChatPresenceMediaGIF`).
- Variables `showsUpBanterChance = 50`, `showsUpBanterRoll` (func() bool), `showsUpBanterPick` (func(n int) int),
  `showsUpBanterCooldown = 10 * time.Minute`, `showsUpBanterDayCap = 6`, `showsUpBanterDayTTL = 48 * time.Hour`,
  `showsUpBanterLastTTL = 7 * 24 * time.Hour`, the seams `showsUpBanterMedia = presence.ListMedia` and
  `showsUpBanterDelete = presence.DeleteMediaByID`, `showsUpBanterGateScript` (`*redis.Script`).
- Counters (`atomic.Int64`, P39-23, for design task 16): `showsUpBanterSentCount`, `showsUpBanterMissedCount` (the gate
  closed, the roll lost or a rate limit: the text reply followed), `showsUpBanterDroppedCount` (a stale item deleted).
- Redis keys: `showsUpBanterCooldownKey(chatID) string` = `xenobot:presence:{<chat>}:mb:cd` (10 minutes),
  `showsUpBanterDayKey(chatID, day) string` = `:mb:day:<yyyymmdd>` (48 hours, counted after a send),
  `showsUpBanterLastKey(chatID) string` = `:mb:last` (7 days).
- `func showsUpBanterKindOf(b *gotgbot.Bot, msg *gotgbot.Message) string`: `sticker` or `gif` for a captionless sticker
  or GIF replying to one of the bot's messages, else "".
- `func showsUpBanter(ctx, root context.Context, client *redis.Client, job *chatJob) bool` (true: the job is over),
  `showsUpBanterGate(ctx, client, chatID) (bool, string)`, `showsUpBanterGiveBack(client, chatID)`,
  `showsUpBanterChoose(items []models.ChatPresenceMedia, kind, last string) models.ChatPresenceMedia`,
  `showsUpBanterSend(ctx, job *chatJob, item) (*gotgbot.Message, error)`, `showsUpBanterRefused(err error) bool`,
  `showsUpBanterRecord(ctx, client, chatID, item, sent *gotgbot.Message)`.

### Other code after 39-14

- `chat_run.go`: `chatJob.banterKind string`, `chatJob.pres *presenceSettingsMemo`,
  `func chatJobPresence(ctx context.Context, job *chatJob) (presence.Settings, error)` (one read kept on the job; plan
  39-15 adds the rituals' seen note to it); `chatProcessJob` runs `showsUpBanter` right after `chatTakeCooldown` and before
  the breaker.
- `chat_watch.go`: `chatJobOf` sets `job.banterKind = showsUpBanterKindOf(b, msg)`.
- `chat_style.go`: `chatVoiceOf` keeps its signature and delegates to
  `func chatVoiceFrom(readCtx, ctx context.Context, chatID, threadID int64, pres presence.Settings, err error) chatVoice`;
  `func chatVoiceOfJob(ctx context.Context, job chatJob) chatVoice` reuses `job.pres`.
- `chat_prompt.go`: `chatBuildRequest` takes its voice from `chatVoiceOfJob(ctx, job)`.

### Tests and test helpers after 39-14 (names later plans must not redeclare in `xenobot/modules`)

- Test: `TestShowsUpBanter` (8 subtests, `xenobot/modules/showsup_banter_test.go`).
- Helpers: `showsUpBanterClient` (type; methods `fail(errs ...error)`, `sent() []showsUpBanterSent`), `showsUpBanterSent`
  (type), `showsUpBanterEnv` (type over `*chatEnv`; methods `banterOn`, `add(kind, unique)`, `items`, `replyWith(from,
  kind)`, `next`, `cooldownHeld`, `dayCount`, `methods`), `newShowsUpBanterEnv(t)`, `showsUpBanterErr(code, description)`.

### Departures and refinements in 39-14 (no design value changed)

1. The design's "the job's one presence settings read ... handed to request building (`chatVoiceOf`)" is a read kept on
   the job (`chatJob.pres`, `chatJobPresence`) and `chatVoiceOfJob`; `chatVoiceOf` keeps its signature for the chime-in and
   follow-up lanes. The baseline of one read for an answered bare sticker reply was measured on the untouched code with a
   throwaway probe and is pinned by the switched-off subtest.
2. `showsUpBanterKindOf` also checks that the message replies to the bot (the only way a captionless sticker or GIF is
   addressed), so a mention-addressed message is never answered in kind.
3. The gate script returns `:mb:last` as well; the day count and `:mb:last` are written after a send in one transaction.
4. A 403 and any error that is not a deleted target, a 400 or a 429/pacer refusal is the design's unknown outcome: the
   cooldown is kept and the job stops (counted in `chatFailedCount`, one Warn line by class); a shutdown during the send
   also keeps the cooldown.
5. "byte for byte as today" is held by the five unedited conversation tests plus the switched-off subtest, which compares
   the provider request with `chatBuildRequest` of the same job carrying no read of its own and pins the Telegram methods
   `[sendChatAction sendMessage]`.

## AGENTS.md anchors after plan 39-14

Each line below occurs exactly once after plan 39-14.

Startup and shutdown, the Shows Up loop bullet (39-12) now ends:

```text
shutdown keeps its cooldown, so it is never sent twice (`TestShowsUpBanter`).
```

The Presence bullet's Stickers and GIFs sentence (after the 39-12 delivery anchor, same line) ends:

```text
line logs a file ID (`TestShowsUpBanter`).
```

The Testing bullet "Phase 39 test families" ends:

```text
before the branch existed) and today's provider request (`chatBuildRequest` of the same job with no read of its own).
```

## API declaration (state after plan 39-15)

### `xenobot/modules/showsup_ritual.go` (new, 39-15)

- Constants `chatRitualQueueCapacity = 64`, `chatRitualWorkerCount = 2`, `chatRitualBudgetFamily = "rit:b"`,
  `chatRitualLane = "ritual"`.
- Variables `showsUpRitualMorningHour = 9`, `showsUpRitualNightHour = 22`, `showsUpRitualWindow = 15 * time.Minute`,
  `showsUpRitualClaimTTL = 36 * time.Hour`, `showsUpRitualMaxTries = 3`, `showsUpRitualSeenWithin = 24 * time.Hour`,
  `showsUpRitualSeenTTL = 36 * time.Hour`, `showsUpRitualLastTTL = 72 * time.Hour`, `showsUpRitualPage = 500`,
  `chatRitualChatHourlyBudget int64 = 2`, `chatRitualGlobalHourlyBudget int64 = 300`, the seams
  `showsUpRitualOwner = chatconv.GetFresh` and `showsUpRitualSwitch = presence.GetFresh`, `chatRitualQueue`
  (`chan chatRitualTask`), `chatRitualProcess = chatRitualProcessTask`, `showsUpRitualMu`, `showsUpRitualCursor`
  (starts at `presence.RitualCursorStart`) and `showsUpRitualQueued` (`map[string]struct{}`).
- Counters (`atomic.Int64`, P39-23, for design task 16): `showsUpRitualSentCount`, `showsUpRitualSilentCount`,
  `showsUpRitualSkippedCount`, `showsUpRitualFailedCount`.
- Type `chatRitualTask{bot *gotgbot.Bot; chatID int64; kind, day string}` with `key() string`; type `showsUpRitualEnd`
  (`showsUpRitualLost`, `showsUpRitualGiveBack`, `showsUpRitualKeep`).
- Redis keys: `showsUpSeenKey(chatID) string` = `xenobot:presence:{<chat>}:seen` (unix seconds, 36 hours),
  `showsUpRitualLastKey(chatID) string` = `:rit:last` (72 hours), `showsUpRitualClaimKey(chatID, kind, day) string` =
  `:rit:<kind>:<yyyymmdd>` (36 hours), `showsUpRitualTryKey(chatID, kind, day) string` = `:rit:try:<kind>:<yyyymmdd>`;
  hourly budgets `xenobot:chat:rit:b:u|c|g:...` through `chatReserveWith`.
- `func showsUpRitualOffset(chatID int64) int` (0..29), `func showsUpRitualSlot(local time.Time, kind string, chatID int64)
  (time.Time, bool)` (false for a wall clock a DST gap moved), `func showsUpRitualDue(now time.Time, loc *time.Location,
  kind string, chatID int64) (string, bool)` (the group's day, inside `[slot, slot+15m)`).
- `func showsUpNoteSeen(ctx, client, chatID)`, `func showsUpSeenWatch(ctx *ext.Context, chatID int64)` (peeks at the memo,
  never reads), `func showsUpRitualHeard(ctx, client, chatID, now) bool`.
- `func runShowsUpRitualCycle(ctx context.Context, b *gotgbot.Bot) int` (rituals handed), `showsUpRitualKinds`,
  `showsUpRitualNextPage`, `showsUpRitualOffer`, `showsUpRitualClaimed`, `showsUpRitualQueue`, `showsUpRitualUnqueue`.
- The lane: `chatRitualEnsureWorkers()`, `chatRitualWorker()`, `chatRitualEnqueue(task) bool`,
  `chatRitualProcessTask(task)`, `chatRitualRun(ctx, root, client, task) (showsUpRitualEnd, string)`,
  `chatRitualAllowed(ctx, client, task) (string, string)`, `showsUpRitualCountTry`, `chatRitualRequest(ctx, task)
  chatRequest`, `chatRitualSend(ctx, root, client, task, text) (showsUpRitualEnd, string)`.

### Other code after 39-15

- `chat_run.go`: `chatEnsureWorkers` calls `chatRitualEnsureWorkers()` after `chatTranslateEnsureWorkers()`;
  `chatProcessJob` calls `chatJobPresence` right before `chatBuildRequest`; `chatJobPresence` notes the message
  (`showsUpNoteSeen`) when its read succeeded and a ritual is on.
- `presence.go`: `func presenceSettingsPeek(ctx *ext.Context) (presence.Settings, bool)` (the memo, never a read).
- `chat_watch.go`: `chatWatch` ends with `showsUpSeenWatch(ctx, chat.Id)`.
- `showsup_worker.go`: `showsUpTickOnce` runs `runShowsUpRemindCycle` then `runShowsUpRitualCycle`.

### Tests and test helpers after 39-15 (names later plans must not redeclare in `xenobot/modules`)

- Tests: `TestShowsUpRitual` (10 subtests), `TestShowsUpSeenWatch` (3 subtests), `TestShutdownEndsChatRitual`
  (`xenobot/modules/showsup_ritual_test.go`).
- Helpers: `showsUpRitualEnv` (type over `*chatEnv`; methods `clock`, `at(now)`, `heard`, `cycle`, `lines`,
  `claimKey(kind)`, `tries(kind)`), `newShowsUpRitualEnv(t)` (the morning ritual on, the group named "Facility 7"),
  `showsUpRitualMorningAt(t, chatID, zone, year, month, day, after)`.

### Departures and refinements in 39-15 (no design value changed)

1. The offset is `((chatID % 30) + 30) % 30`, because Go's `%` of a negative group ID is negative or zero.
2. The design's "a slot that `time.Date` normalised out of a gap never matches" does not hold by itself: `time.Date`
   moves 22:10 on 2026-09-05 in Pacific/Easter to 21:10 at the old offset. `showsUpRitualSlot` reports a slot whose wall
   clock is not the asked hour and minute as missing, so the night line is skipped that day. The 2026 transitions of
   Pacific/Easter and Europe/Kyiv were read from the embedded zone database.
3. The try count is incremented in the job after the claim and the job's own checks, right before the breaker; every
   give-back before it is free, and a job whose count passes 3 keeps the claim (the day is given up).
4. The budget call copies the lore lane's shape: `chatReserveWith(client, chatID, 0, "rit:b", 2, 2, 300)`.
5. The in-process queued set is keyed by chat, kind and day and dropped by the worker's deferred unqueue.
6. The cycle needs a configured provider and Redis; with neither it returns at once (the root package's postInit test).
7. The conversation job's note of an addressed message is made on its one presence read (`chatJobPresence` right before
   request building), so an answered message still costs one read; `TestChatWatchSharesPresenceReads` is unedited.
8. The weekday is folded into the dynamic block's date (`2026-12-02 (Wednesday)`, batch A departure 14); the title is the
   chats table's cached one; the voice is tone and card only.
9. `TestShutdownEndsChatRitual` is added beside the design's two tests, because every `StopChat` lane has its own shutdown
   test in AGENTS.md.
10. Numbers that are mine: the 500-group page per tick, the 36-hour seen expiry, the 72-hour expiry of `:rit:last` and the
    36-hour claim expiry (the design names none of them).

## AGENTS.md anchors after plan 39-15

Each line below occurs exactly once after plan 39-15.

Startup and shutdown, the Shows Up loop bullet now ends:

```text
and `stop_grace_period: 75s` are unchanged (`TestShutdownEndsChatRitual`).
```

The Presence bullet's ritual sentence (after the 39-14 Stickers and GIFs anchor, same line) ends:

```text
(`TestShowsUpRitual`, `TestShowsUpSeenWatch`, with `TestChatWatchSharesPresenceReads` unedited).
```

The Testing bullet "Phase 39 test families" ends:

```text
and Kyiv's two DST days).
```

## API declaration (state after plan 39-16)

### `xenobot/modules/showsup_stats.go` (new, 39-16)

- `const showsUpStatsFallbackHeading = "Gestures:"`.
- `func chatShowsUpStatsSection(tr *i18n.Translator) string`: a bold heading (`showsup_stats_heading` in the
  developer's language, escaped; the fallback for a nil translator or an empty text) and four lines of numbers: translate
  done, same, shed, capped, failed; reminders made, sent, dropped, deferred, cancelled; stickers and GIFs sent, missed,
  dropped; rituals sent, silent, skipped, failed.

### Other code after 39-16

- `devs.go`: `getStats` builds `devs.LoadAllStats() + raidAIStatsSection() + chatShowsUpStatsSection(tr) +
  captchaWebStatsSection()`.
- Locale key `showsup_stats_heading` (8 files, no placeholder, no markup); `showsUpLocaleLimits` row `{64, 72}` and a place
  in `showsUpPlainKeys` (`xenobot/i18n/showsup_locale_test.go`). The table now covers every `showsup_` key of the design.

### Tests and test helpers after 39-16 (names later plans must not redeclare in `xenobot/modules`)

- Test: `TestShowsUpStats` (2 subtests, `xenobot/modules/showsup_stats_test.go`). No new helper.

### Departures and refinements in 39-16 (no design value changed)

1. The design names `chatShowsUpStatsSection()` with no argument; a heading from a locale key needs the developer's
   translator, so the function takes `tr *i18n.Translator`, and `getStats` (which holds that translator) appends it right
   after `raidAIStatsSection()` (whose last line is the Phase 38 follow-ups') instead of inside `chatStatsSection`, which
   is unchanged.
2. The heading text names the page and the three features and carries its own colon; the line labels are English like
   every other line of `/stats`. The limits `{64, 72}` and the texts are mine (measured: en 59, longest other 63 in fr).

## AGENTS.md anchors after plan 39-16

Each line below occurs exactly once after plan 39-16.

The Presence bullet's stats sentence (after the 39-15 ritual anchor, same line) ends:

```text
other line of `/stats` (`TestShowsUpStats`).
```

The web captcha `/stats` bullet now reads (two wrapped lines):

```text
- The developer `/stats` also gets the web captcha's counters: `getStats` appends `captchaWebStatsSection` after
  `raidAIStatsSection` and, since Phase 39, the Shows Up section (`chatShowsUpStatsSection`) (issued,
```

The Testing bullet "Phase 39 test families" ends:

```text
`ownerStatsText`); `showsUpLocaleLimits` has the `showsup_stats_heading` row, a plain key.
```

## API declaration (state after plan 39-17)

No production code changes. New test file `xenobot/modules/showsup_safety_test.go`:

- Tests: `TestShowsUpLogsCarryIDsOnly` (4 subtests: translate, remind and its delivery, stickers and GIFs, rituals),
  `TestShowsUpRequestIsMinimal` (2 subtests: translate, rituals on all three providers), `TestShowsUpTextsFitEveryLocale`.
- Helpers (names later plans must not redeclare): the constants `showsUpSentinelText`, `showsUpSentinelTranslation`,
  `showsUpSentinelRitual`, `showsUpSentinelTitle`, `showsUpSentinelName`, `showsUpSentinelFileID`,
  `showsUpSentinelUnique`, `showsUpSentinelError`; `showsUpLogLines(t) *[]string`, `showsUpWantLines(t, lines,
  fragments...)`.

### Departures and refinements in 39-17 (no design value changed)

1. The sweeps guard code that exists, so they pass at once and the plan has no red run (as plan 38-16's sweeps did);
   nine guard mutations (six log lines, two requests, one title cap) each make exactly the named subtest fail.
2. The design's "the locale fit tables (`showsUpLocaleLimits`)" adds no row here: the table already covers every
   `showsup_` key after plan 39-16 (enforced by `TestShowsUpLocaleKeys`). The plan adds `TestShowsUpTextsFitEveryLocale`,
   the fit of the rendered messages (a 1200-rune translation of two-unit runes under the cut header, a confirmation and a
   delivery line with a 64-rune title) to 4096 UTF-16 units in all 8 languages.
3. The request sweep configures Featherless (`withChatFeatherless`) and raises the ritual budget for its one subtest
   (three calls of one group in one hour pass the budget of two); the models are `test-model` and `test-owner/test-model`.
4. A Telegram error's description and a provider error's text are sentinels too, so a line that logged an error instead
   of its class would fail.

## AGENTS.md anchors after plan 39-17

Each line below occurs exactly once after plan 39-17.

The Testing bullet "Phase 39 test families" ends:

```text
reminder's confirmation and its delivery line with a 64-rune title to 4096 UTF-16 units in all 8 languages.
```

## API declaration (state after plan 39-18)

No production code changes. New test file `xenobot/modules/showsup_e2e_test.go`:

- Test: `TestShowsUpEndToEnd` (5 subtests: a member's 🤓 translates a logged message once; a 🫡 confirms in private
  and is delivered the next morning while a removed 🫡 never is; an admin's 🏆 copies the message to the linked
  Highlights Archive once; a sticker reply to the bot is answered with the sticker the owner added; a morning line
  follows a member's message once though a second replica runs its loop).
- Helpers (names later plans must not redeclare): `showsUpE2EClient` (with `callsFor`), `showsUpE2E` (with `clock`,
  `at`, `tap`, `tapMarked`, `controlTap`, `react`, `privateSends`), `newShowsUpE2E(t, menu, controls...)` and
  `showsUpE2EHeader(t, e)`.

### Departures and refinements in 39-18 (no design value changed)

1. The design names only the file and the test. The five subtests (one path per feature, one environment each, about
   3 s in all) are the planner's choice, kept light because `xenobot/modules` is near its CI time limit; the night
   line, a GIF and the refusals stay with the unit tests of plans 39-10 to 39-15.
2. Every switch is set by a press of a drawn button; the only fixture writes are the linked Highlights Archive
   (`settingsGesturesLinkArchive`, as plan 39-07's tests do), the group's title in the chats table and the Telegram
   fake's member statuses.
3. The test wraps the conversation environment's Telegram fake (`showsUpE2EClient`), because the module fake answers
   `true` to a method it does not know: the wrapper answers the group's `getChat` and records `forwardMessage`,
   `copyMessage`, `sendSticker` and `sendAnimation`.
4. The ritual subtest proves the day's claim, not only the silent check: a member speaks again inside the window, the
   test asserts the group is heard, and only then a second replica's loop runs and must hand nothing. A first draft
   stopped the replica at the silent check and passed for that wrong reason. Six guard mutations each fail exactly the
   named subtest; the emoji is 🫡 for remind throughout.

## AGENTS.md anchors after plan 39-18

Each line below occurs exactly once after plan 39-18.

The Testing bullet "Phase 39 test families" ends:

```text
added on the media screen, with no provider call; and a morning line follows a member's message once, while a second replica's loop in the same window finds the day claimed.
```

## API declaration (state after plan 39-19)

No production Go code changes. New test file `xenobot/i18n/showsup_help_test.go`:

- Test: `TestShowsUpHelpTexts` (one loop over `staffLocales`, no subtests).
- Helper (a name later plans must not redeclare in `xenobot/i18n`): the table `showsUpForgetMeWords`
  (`map[string][]string`, one row per language).

Locale texts edited in all 8 files (no key added or removed):

- `chat_help_msg`: the `/forgetme` bullet now names notes, follow-ups and reminders, in the words of
  `chat_forgetme_done`. In English: "• /forgetme — deletes your notes, follow-ups and reminders in this group."
- `presence_help_msg`: one line appended to its Notes, naming the Gestures page of /settings, 🤓, 🫡 and 🏆 with their
  limits, the answers in kind, the morning and night lines, and the owner's Conversations.
- Measured lengths after the edits (UTF-16 units, the help tests' rule): `chat_help_msg` at most 4093 (es) of 4096,
  `presence_help_msg` at most 1416 (fr).

Generated pages: `docs/src/content/docs/commands/chat/index.md` and `docs/src/content/docs/commands/presence/index.md`
(by `make generate-docs`).

### Departures and refinements in 39-19 (no design value changed)

1. The Makefile is not edited. Plans 39-01 to 39-03 already put the three Phase 39 PostgreSQL tests and the
   `./xenobot/db/reminder` package in `test-postgres-integrity` (batch A departure 2); task 2 only checks them as a
   precondition.
2. Of the AGENTS.md parts design task 19 names, Startup (no drain), Settings (`pa`) and Testing (the families and the
   PostgreSQL names) were already complete after plan 39-18. Plan 39-19 adds only what was missing: the reaction route
   at handler group 0, the answer-in-kind mark and the seen note at group 13, a compact Data bullet of the Phase 39
   Redis keys (pointing to the `Presence` bullet, as the Phase 38 keys bullet does), and the help test's sentence.
3. The `/forgetme` line of `chat_help_msg` is reworded inside its bullet, closing B2 departure 6. P39-22 lists only the
   two answer keys, and the design forbids a new paragraph in `chat_help_msg`; a reworded bullet adds no paragraph.
   Spanish says "del grupo" instead of "en este grupo" to stay inside 4096 units (4093 measured).
4. The Presence help gains one Notes line in all 8 languages. The design does not name the Presence help; the planner
   added it because the help is where a member learns the commands and the design's first risk is that 🫡 is used
   socially. The line states only what the code does.
5. A new guard, `TestShowsUpHelpTexts`, pins the facts of both help edits (not their wording) and their fit; it fails
   with 48 lines before the edits. The design names no test for task 19.
6. `make generate-docs` changed nothing before the plan (no drift) and exactly the two command pages after it.

## AGENTS.md anchors after plan 39-19

Each line below occurs exactly once after plan 39-19.

The Testing bullet "Phase 39 test families" ends:

```text
(`showsUpForgetMeWords`, one row per language), each help within 4096 UTF-16 units in all 8 languages.
```

The Data bullet of the Phase 39 Redis keys ends:

```text
kind or ritual starts; a removed 🫡 still deletes its reminder, and the reminder cycle claims no row, so every reminder waits in PostgreSQL until Redis is back.
```

## Coverage check (all batches)

Every design task and every requirement of Phase 39 has a plan; no item is unplanned and none is deferred.

| Design task | Plan | Design task | Plan |
|-------------|------|-------------|------|
| 1 Migration and models | 39-01 | 11 Remind creation and cancel | 39-11 |
| 2 Reminder repository | 39-02 | 12 Worker and delivery | 39-12 |
| 3 Presence settings and media repository | 39-03 | 13 Retention | 39-13 |
| 4 Backup and reset parity | 39-04 | 14 Media banter | 39-14 |
| 5 Prompts | 39-05 | 15 Rituals | 39-15 |
| 6 Apply helpers | 39-06 | 16 Stats | 39-16 |
| 7 Gestures sub-page | 39-07 | 17 Safety sweeps | 39-17 |
| 8 Media screen and typed add | 39-08 | 18 End to end | 39-18 |
| 9 Reaction routing and exclusions | 39-09 | 19 Docs and rules | 39-19 |
| 10 Translate lane | 39-10 | | |

| Source | ID | Item | Plans | Status |
|--------|----|------|-------|--------|
| GOAL | — | Members use reactions as commands, the bot answers a sticker or GIF in kind, daily lines in the group's zone | 39-01 to 39-19 | COVERED |
| REQ | SHOW-01 | Reactions as commands (🤓 translate, 🫡 remind, 🏆 highlight) | 39-01 to 39-06 (data, repository, switches, prompt), 39-07 (page), 39-09 (routing, highlight), 39-10 (translate), 39-11 (remind and cancel), 39-12 (delivery), 39-13 (retention), 39-16 (stats), 39-17 (sweeps), 39-18 (end to end), 39-19 (help) | COVERED |
| REQ | SHOW-02 | Stickers and GIFs | 39-01, 39-03, 39-04, 39-06 (table, repository, reset, switch), 39-07 and 39-08 (page and media screen), 39-14 (answers in kind), 39-16, 39-17, 39-18, 39-19 | COVERED |
| REQ | SHOW-03 | Timezone rituals | 39-01, 39-03, 39-04, 39-05, 39-06 (columns, listing, prompt, switches), 39-07 (page and gates), 39-12 (the loop the ritual cycle runs in), 39-15 (rituals and the seen note), 39-16, 39-17, 39-18, 39-19 | COVERED |
| CONTEXT | P39-01 to P39-03 | The emoji, triggers and routing | 39-09 (39-10 and 39-11 add their branches) | COVERED |
| CONTEXT | P39-04, P39-05 | Translate and its contexts | 39-05 (prompt), 39-10 (lane) | COVERED |
| CONTEXT | P39-06 to P39-08 | Remind creation, delivery, cancel | 39-02, 39-11, 39-12 | COVERED |
| CONTEXT | P39-09 | Highlight | 39-07 (switch gate), 39-09 | COVERED |
| CONTEXT | P39-10 to P39-12 | The list, answers in kind, stale media | 39-03, 39-08, 39-14 | COVERED |
| CONTEXT | P39-13 to P39-17 | Rituals: what, consent, schedule, silent skip, lane | 39-03, 39-05, 39-07 (consent gate), 39-12 (loop), 39-15 | COVERED |
| CONTEXT | P39-18 | Shutdown | 39-10, 39-11, 39-12, 39-14, 39-15 (each proves no drain is added) | COVERED |
| CONTEXT | P39-19 | Retention | 39-04, 39-06, 39-13 | COVERED |
| CONTEXT | P39-20 | Settings | 39-07, 39-08 | COVERED |
| CONTEXT | P39-21 | Disclosure | 39-07 (`settings_pa_notice`), 39-19 (the Presence help for members) | COVERED |
| CONTEXT | P39-22 | Locale keys | 39-07, 39-08, 39-10, 39-11, 39-13, 39-16 | COVERED |
| CONTEXT | P39-23 | Observability | 39-10, 39-11, 39-12, 39-14, 39-15 (counters), 39-16 (the `/stats` section) | COVERED |
| CONTEXT | P39-24 | Logs | 39-17 (sweep), each lane plan | COVERED |
| CONTEXT | P39-25 | Numbers | every plan that names one (package variables or constants) | COVERED |

## Review-fix batch (39-20 to 39-24)

Covers every in-scope finding from `39-REVIEW.md` (WR-01..WR-05 and IN-01, IN-02, IN-03, IN-05, IN-08). Deferred items (IN-04 wording, IN-06 fit-test composer extraction, IN-07 claim writes outside `chatJobs`) and the rejected item (`common_callback_invalid_request`) are tracked in `39-VERIFICATION.md` and the final report.

| Finding | Summary | Plan | Status |
|---|---|---|---|
| WR-01 | Cancel tombstone `rmd:x:<msg>:<user>` (1h TTL) written atomically on cancel, cleared on newer add, checked before `member`, before `Take`, and before `Restore` | 39-20 | PLANNED |
| WR-02 | Transient Staff Group error (`presenceUnknownStaffGroup`) defers 10 min instead of dropping claimed reminders | 39-20 | PLANNED |
| WR-03 | `showsUpPaced` tracks whether the Telegram call was actually issued; `!issued` treated like a rate limit at forward, remind confirmation, and ritual send | 39-21 | PLANNED |
| IN-01 | `chatTranslateSend` keeps the per-message latch on an unknown send outcome and releases it only on `!issued` or `showsUpRateLimited(err)` | 39-21 | PLANNED |
| WR-04 | Cache `HasProtectedContent` (`rmd:pc`, 10 min) and enforce an hourly add budget (`rmd:b`: 10/member, 200/group, 2000/global) before the stamp (Ruling departing from P39-06 'no cooldown') | 39-22 | PLANNED |
| WR-05 | Delete banter item only on file-error 400s; non-file 400s keep the item, return the cooldown, and fall through to text reply | 39-23 | PLANNED |
| IN-02 | Ritual job re-checks its window (`showsUpRitualDue`) before taking the daily claim | 39-24 | PLANNED |
| IN-03 | `showsUpRitualNextPage` wraps and re-lists from `RitualCursorStart` in the same tick when an exact page multiple returns empty | 39-24 | PLANNED |
| IN-05 | Spanish `chat_help_msg` shortened to leave >= 100 UTF-16 units headroom below 4096 | 39-24 | PLANNED |
| IN-08 | `showsup_ritual.go` reserves only group and global budget units (`chatReserveChat`) instead of double-counting user ID 0 | 39-24 | PLANNED |

