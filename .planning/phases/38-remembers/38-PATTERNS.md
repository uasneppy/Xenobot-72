# Phase 38: Remembers - Pattern Map

**Mapped:** 2026-12-01
**Source of the file list:** `docs/superpowers/plans/2026-11-29-phase-38-remembers.md` (20 tasks; its text is authoritative and must be carried verbatim) and `38-CONTEXT.md`.
**Files analyzed:** 52 created/modified (incl. tests and locale files)
**Analogs found:** 50 / 52 (the two new `xenobot/db/grouplore` and `xenobot/db/followup` packages have no exact analog; each copies a named sibling)

All paths below are git-tracked source. Line numbers were checked on 2026-12-01 against the working tree; where the plan's anchor has drifted, the real line is given and the row is marked **DRIFT**.

---

## File Classification

| New/Modified File | Task | Role | Data Flow | Closest Analog | Match |
|---|---|---|---|---|---|
| `migrations/20261205120000_add_remembers.sql` | 1 | migration | schema | `migrations/20261203120000_add_member_memories.sql`, `20261204120000_add_presence_speaking.sql` | exact (SQL given verbatim in plan) |
| `xenobot/db/models/chat_group_lore.go` | 1 | model | CRUD | `xenobot/db/models/chat_member_memory.go` (via `ChatMemberMemory`) | exact |
| `xenobot/db/models/chat_followup.go` | 1 | model | queue | `xenobot/db/models/scheduled_deletion.go` | exact |
| `xenobot/db/models/chat_presence.go` | 1 | model | CRUD | itself (`VoiceMatch` field :41) | exact |
| `xenobot/db/migrations/remembers_migration_test.go` | 1 | test | schema | `member_memories_migration_test.go`, `advanced_thresholds_postgres_test.go:84` | exact |
| `xenobot/modules/test_harness_test.go:381` / `xenobot/db/backup/testmain_test.go:85` | 1 | test harness | — | the `&models.ChatMemberMemory{}` line | exact |
| `xenobot/db/{grouplore,followup}/testmain_test.go` | 1 | test harness | — | `xenobot/db/membermem/testmain_test.go` | exact |
| `xenobot/db/presence/repository.go` | 2 | repository | CRUD | itself (`CharacterCard` entries) | exact |
| `xenobot/db/presence/remembers.go` | 2 | repository | CRUD | `xenobot/db/presence/speaking.go:117` `SetVoiceMatch` | exact |
| `xenobot/modules/presence.go` (writes, apply, keys) | 2, 9, 12, 13 | service | request-response | `applyPresenceVoiceMatch` :577; chime keys :62-87 | exact |
| `xenobot/db/backup/types.go`, `backup.go` | 2 | backup | transform | `PresencePortableBackup` :239-267; `exportPresenceData` :1427, `importPresence` :1469 | exact |
| `xenobot/db/presence/remembers_test.go` | 2 | test | CRUD | `xenobot/db/presence/speaking_test.go` | exact |
| `xenobot/db/backup/presence_backup_test.go` (+fn) | 2 | test | transform | `TestBackupPresenceSpeaking` :381 | exact |
| `xenobot/modules/presence_remembers_test.go` | 2 | test | — | `chatSwap` (`chat_env_test.go:154`) seam swap | role-match |
| `xenobot/db/grouplore/repository.go` (+test) | 3 | repository | CAS CRUD | `xenobot/db/membermem/repository.go` (`ReplaceIf` :121) | role-match (new package) |
| `xenobot/db/followup/repository.go` (+test) | 4 | repository | queue/claims | `xenobot/db/deletion/queue.go` (`ClaimDue` :325, `Release` :389, `ReleaseStale` :434) | role-match (new package) |
| `xenobot/db/membermem/repository.go` (+test fn) | 5 | repository | CRUD | itself (`Get` :78, `ReplaceIf` :121) | exact |
| `xenobot/utils/chatprompt/lore.go` (+test) | 6 | prompt (leaf) | transform | `xenobot/utils/chatprompt/memory.go` | exact |
| `xenobot/utils/chatprompt/followup.go` (+test) | 7 | prompt (leaf) | transform | `memory.go` + `chatprompt.go` `Dynamic` :80 | exact |
| `xenobot/modules/chat_lore.go` | 8-10, 13 | service + lane | event-driven/batch | `xenobot/modules/chat_memory.go` (lane :92-133) + `chat_chime_gate.go` (Lua gate) | exact |
| `xenobot/modules/chat_run.go` | 8, 10 | service | request-response | itself (`chatJob` :58, memories read :299-301, `chatEnsureWorkers` :157, `chatStatsSection` :150) | exact |
| `xenobot/modules/chat_prompt.go:275-276` | 8 | service | transform | itself (`user` closure) | exact |
| `xenobot/modules/chat_chime.go:468-486` | 8 | service | transform | itself (`chatChimeRequest`) | exact |
| `xenobot/modules/chat_log.go:449-456` (+`chatLogNewestID`) | 9, 10 | watcher | event-driven | itself (`chatLogWatch` :420, `chatLogSince` :165) | exact |
| `xenobot/modules/chat_lore_{callback,gate,}_test.go` | 8-10 | test | — | `chat_memory_test.go`, `chat_chime_test.go` (`TestChimeWatchMakesNoRedisCallWhenOff` :219) | exact |
| `xenobot/modules/chat_memory.go` (+follow-up, `chatForgetMember`) | 11, 13 | lane | batch | itself (`chatMemoryProcessTask` :205) | exact |
| `xenobot/modules/chat_memory_followup_test.go` | 11 | test | — | `newChatMemoryEnv` (`chat_memory_test.go:28`) | exact |
| `xenobot/modules/chat_followup_worker.go` (+test) | 12 | worker | DB-driven batch | `xenobot/modules/deletion_worker.go` :52-80 loop + `chat_chime_gate.go` Lua | role-match |
| `main.go:524` | 12 | wiring | — | `modules.StartDeletionWorker(b)` line 524 | exact |
| `xenobot/modules/greetings.go` (`leftMember` :1010/:1026, `cleanService` :1131) | 13 | handler | event-driven | the `memberreq.ClearHolds` block :1021-1029 | exact |
| `xenobot/modules/chat.go:164-187` (`forgetMe`) | 13 | command | request-response | itself | exact |
| `xenobot/modules/chat_settings.go` (apply fns) | 13 | service | CRUD | `applyChatMemories` :240, `chatNotesDeleteChat` seam | exact |
| `xenobot/modules/chat_forget_test.go` | 13 | test | — | `TestForgetMeCommand` (`chat_memory_test.go`) | exact |
| `xenobot/modules/settings_presence_remembers.go` | 14, 15 | settings sub-page | request-response | `xenobot/modules/settings_presence_speaking.go` (whole file) + `settings_card.go` | exact |
| `xenobot/modules/settings_presence.go:263-275` | 14 | settings registry | — | `settingsPresenceMergeControls/Actions` | exact |
| `xenobot/modules/settings_presence_personality.go:204-207` | 14 | settings page | — | the Speaking up full-width row | exact |
| `xenobot/modules/settings_presence_remembers{,_view}_test.go` | 14, 15 | test | — | `settings_presence_speaking_test.go` (`TestPhase37Codes` :743, `TestSettingsSpeakingStaffGroup` :635) | exact |
| `xenobot/modules/settings_presence_personality_test.go:60` | 14 | test (set edit) | — | widths literal | exact |
| `xenobot/i18n/settings_locale_test.go` | 13-16 | test table | — | `settingsLocaleLimits` :27, `settingsAlertKeys` :1085, label group :1447 | exact |
| `locales/*.yml` (8 files) | 13-16 | config | — | existing `settings_ps_*`, `chat_forgetme_*` keys | exact |
| `xenobot/modules/remembers_safety_test.go` | 17 | test | — | `chatMemoryLogHook` (`chat_memory_test.go:351`), `TestChatProvidersRequest` (`chat_provider_test.go:44`) | exact |
| `xenobot/modules/remembers_e2e_test.go` | 18 | test | — | `TestChatEndToEnd` (`chat_e2e_test.go:20`), `newChatEnvFor` (`chat_env_test.go:97`) | exact |
| `Makefile` (`test-postgres-integrity`) | 19 | config | — | target at Makefile:74-80 | exact (**DRIFT**: plan says :76-79) |
| `AGENTS.md` | 9, 12-15, 19 | docs | — | Phase 36/37 bullets | exact |

---

## Pattern Assignments (by task)

### Task 1 — migration, models, harness

**Migration test analog** `xenobot/db/migrations/member_memories_migration_test.go:17-60` (statement-split shape to copy):
```go
const memberMemoriesMigration = "20261203120000_add_member_memories.sql"
...
	runner := &MigrationRunner{}
	var run []string
	for _, stmt := range runner.splitSQLStatements(cleanSupabaseSQL(string(content))) {
		if strings.TrimSpace(stmt) == "" || isTransactionControlStatement(stmt) {
			continue
		}
		run = append(run, stripSQLComments(stmt))
	}
...
	for i, stmt := range run {
		upper := strings.ToUpper(stmt)
		for _, banned := range []string{"CONCURRENTLY", "NOT VALID", "BEGIN", "COMMIT", "ROLLBACK", "ADD CONSTRAINT", "REFERENCES"} {
```
Ordering const to compare against: `chatPresenceSpeakingMigration = "20261204120000_add_presence_speaking.sql"` (`chat_presence_speaking_migration_test.go:10`).

**PostgreSQL defaults test skeleton** `advanced_thresholds_postgres_test.go:84-118`:
```go
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run ...")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" { t.Skip("DATABASE_URL is required ...") }
	database, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	...
	tx := database.Begin()
	defer func() { _ = tx.Rollback().Error }()
	for pass := 1; pass <= 2; pass++ { for i, stmt := range <statements>(t) { tx.Exec(stmt) ... } }
	chat := captchaModeChatID(t)
```

**Model analog** `xenobot/db/models/scheduled_deletion.go` (copy tag shapes for `ChatFollowup`):
```go
	ChatID     int64      `gorm:"column:chat_id;not null;uniqueIndex:uk_scheduled_deletions_message,priority:1"`
	DeleteAt   time.Time  `gorm:"column:delete_at;not null;index:idx_scheduled_deletions_due,where:state = 'pending'"`
	State      string     `gorm:"column:state;size:8;not null;check:chk_scheduled_deletions_state,state IN ('pending','acting')"`
	ClaimToken string     `gorm:"column:claim_token;size:32;not null"`
	ClaimedAt  *time.Time `gorm:"column:claimed_at;index:idx_scheduled_deletions_acting,where:state = 'acting'"`
	Attempts   int16      `gorm:"column:attempts;not null;check:chk_scheduled_deletions_attempts,attempts >= 0"`
```
Constants pattern: `ScheduledDeletionPending = "pending"`, `ScheduledDeletionActing = "acting"` → `ChatFollowupPending/Acting`.

**ChatPresence fields** insert after `CharacterCard` (`chat_presence.go:42`), copy the `VoiceMatch` line shape (:40):
```go
	VoiceMatch         bool      `gorm:"column:voice_match;not null" json:"voice_match"`
```
Note: some existing fields DO carry `default:` (ArchiveThreshold etc.); the new booleans must not.

**Harness lines**: `xenobot/modules/test_harness_test.go:381` and `xenobot/db/backup/testmain_test.go:85` both read `&models.ChatMemberMemory{},` — append the two new models after them.

**Package testmain** (`xenobot/db/membermem/testmain_test.go`, copy verbatim, swap package/model):
```go
//go:build testtools

package membermem

import (
	"os"
	"testing"

	"github.com/uasneppy/Xenobot-72/internal/testdb"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestMain(m *testing.M) {
	os.Exit(testdb.Run(m, &models.ChatMemberMemory{}))
}
```

---

### Task 2 — presence switches, apply, backup

**Settings struct** `xenobot/db/presence/repository.go:56-92`; last entries to append after:
```go
	// CharacterCard is a short note from the group's admins about how the bot should behave there.
	CharacterCard string `msgpack:"cc"`
}
```
Add `LoreEnabled bool \`msgpack:"lo"\``, `FollowupsEnabled bool \`msgpack:"fu"\``. Mapping in `GetFresh` ends at :252 (`CharacterCard: row.CharacterCard,`). `ReplacePortableTx` row at :511 and `portableCols` list :515-540 (last entry `"character_card",`). Helpers: `defaultRow` :559, `upsertColumns` :594, `upsertColumnsTx`.

**Setter analog** `xenobot/db/presence/speaking.go:117`:
```go
func SetVoiceMatch(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.VoiceMatch = on
	return upsertColumns(ctx, row, []string{"voice_match"})
}
```

**Writes seam** `xenobot/modules/presence.go:257-280` (`presenceWrites` struct; **DRIFT**: plan says :265, struct opens at :257). Add `LoreEnabled`, `FollowupsEnabled func(ctx context.Context, chatID int64, on bool, by int64) error` and initialise in the literal below it.

**Apply analog** `presence.go:577-583`:
```go
func applyPresenceVoiceMatch(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	if err := presenceWrites.VoiceMatch(ctx, chatID, on, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving voice_match failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}
```

**Backup** `xenobot/db/backup/types.go:262-267` (append after `CharacterCard` with `,omitempty`):
```go
	ChimeMode     int    `json:"chime_mode,omitempty"`
	...
	CharacterCard string `json:"character_card,omitempty"`
```
Export at `backup.go:1460` (`CharacterCard: row.CharacterCard,`), import at :1503 (`CharacterCard: data.Settings.CharacterCard,`).

**Tests**: `speaking_test.go` (helpers `newChat(t)`, `rowCount(t, chatID)`, msgpack import `github.com/vmihailenco/msgpack/v5` for the old-cache test); `TestBackupPresenceSpeaking` :381 shape (`skipIfNoDb`, `utilscache.SetupTestMemoryMarshaler`, `ExportChatData(..., []string{BackupModulePresence})`, `ImportChatDataReport`, `assert.NotContains(string(plainRaw), key)`).

---

### Task 3 — `xenobot/db/grouplore/repository.go`

Copy package-doc, `errNoDatabase`, `Normalize`, `ReplaceIf` transaction shape from `xenobot/db/membermem/repository.go`:
```go
var errNoDatabase = errors.New("database not initialized")
...
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row models.ChatMemberMemory
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("chat_id = ? AND user_id = ?", chatID, userID).Take(&row).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if len(want) > 0 { return nil } // the notes the caller saw were deleted: write nothing
			...
			res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.ChatMemberMemory{...})
			applied = res.RowsAffected == 1
		case err != nil:
			return err
		}
		if !slices.Equal(split(row.Notes), want) { return nil }
		res = tx.Model(&models.ChatMemberMemory{}).Where(...).Updates(map[string]any{"notes": ..., "updated_at": time.Now()})
```
Reuse `membermem.Clean` (exported, :62) inside `grouplore.Normalize`. Error wrap: `xenoerrors.Wrapf(err, "... chat %d", chatID)` (import `xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"`). `Clear`'s CASE upsert uses `clause.OnConflict{Columns: ..., DoUpdates: clause.Assignments(map[string]any{"items": "", "updated_at": ..., "last_log_id": gorm.Expr("CASE WHEN ? > chat_group_lore.last_log_id THEN ? ELSE chat_group_lore.last_log_id END", n, n)})}`.

PostgreSQL-only concurrency subtest registration (`xenobot/db/escalation/repository_test.go:389-395`):
```go
	if db.DB.Name() != "postgres" {
		return
	}
	t.Run("...", func(t *testing.T) { ... gate := make(chan struct{}) ... close(gate) ... })
```

---

### Task 4 — `xenobot/db/followup/repository.go`

Copy from `xenobot/db/deletion/queue.go` (note: deletion's `Complete`/`Release` take `ids []int64`; follow-up versions take one `id int64` — adapt the `IN ?` to `id = ?`):
```go
// :304
func NewClaimToken() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic("deletion.NewClaimToken: crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(buf[:])
}
// :325 ClaimDue
	at := utcSecond(now)
	err := db.DB.WithContext(ctx).Exec(
		`UPDATE scheduled_deletions SET state = ?, claim_token = ?, claimed_at = ?
		 WHERE id IN (
		   SELECT id FROM scheduled_deletions
		   WHERE state = ? AND delete_at <= ?
		   ORDER BY delete_at, id LIMIT ?
		 ) AND state = ?`, ...)
	... Where("claim_token = ? AND state = ?", token, models.ScheduledDeletionActing).Order("delete_at, id").Find(&rows)
// :389 Release (counted path)
		if countAttempt {
			if err := held(tx.Model(&models.ScheduledDeletion{})).
				Where("attempts + 1 >= ?", maxAttempts).
				Delete(&models.ScheduledDeletion{}).Error; err != nil { return err }
			updates["attempts"] = gorm.Expr("attempts + 1")
			updates["delete_at"] = utcSecond(retryAt)
		}
// :434 ReleaseStale
		Where("state = ? AND (claimed_at IS NULL OR claimed_at < ?)", models.ScheduledDeletionActing, utcSecond(cutoff)).
		Updates(map[string]any{"state": ..Pending, "claim_token": "", "claimed_at": nil})
```
Plan difference: follow-up `Release` sets `due_at = utcSecond(dueAt)` on EVERY release (not only counted). `checkToken` (empty → `ErrInvalidToken`) at queue.go:~313. `utcSecond` at :59.

---

### Task 5 — membermem idle expiry

Modify `Get` (:78-90) after `Take(&row)`: stale row → `return nil, nil`. In `ReplaceIf` (:121-170) route a stale row to the same branch as `gorm.ErrRecordNotFound` (but row exists, so overwrite via `Updates` or delete). `Touch`: `db.DB.WithContext(ctx).Model(&models.ChatMemberMemory{}).Where("chat_id = ? AND user_id = ?", ...).Update("updated_at", time.Now())` (no row → no error).

---

### Tasks 6, 7 — chatprompt leaf

Analog `xenobot/utils/chatprompt/memory.go` (full file read). Copy-ready:
```go
func ParseMemoryJSON(raw string) ([]string, bool) {
	obj, ok := decodeSingleJSONObject(stripReactionCodeFence(raw))
	if !ok || len(obj) != 1 { return nil, false }
	rawNotes, ok := obj["notes"]
	...
	var items []json.RawMessage
	if err := json.Unmarshal(rawNotes, &items); err != nil || items == nil || len(items) > MaxMemoryNotes {
		return nil, false
	}
	for _, item := range items {
		text, ok := decodeJSONString(item)
		if !ok { return nil, false }
		note := Clean(text, MaxMemoryNoteRunes+1)
		if note == "" || utf8.RuneCountInString(note) > MaxMemoryNoteRunes { continue }
		key := strings.ToLower(note) ... dedupe
```
`MemorySection`/`UserWithMemory` (end of memory.go) is the exact template for `LoreSection`/`UserWithLore`:
```go
func UserWithMemory(notes []string, user string) string {
	return MemorySection(notes) + user
}
```
Helpers in `chatprompt.go`: `Turn` :49, `Chat` :58, `Dynamic(c Chat)` :80, `line(t Turn, max int)` :149, `Clean(s string, max int)` :178, `MaxQuotedRunes = 600` :25. `ReplyNote` in `reply.go:22`. `ChimeMaxRunes = 280` in `chime.go:22`. The leaf guard is `TestChatpromptPackageIsLeaf` (stdlib + `xenopersona` only: `regexp` and `time` are fine for Task 7).

---

### Task 8 — lore callbacks

`chat_prompt.go:275-277` (wrap here):
```go
	user := func(notes []string) string {
		return chatprompt.UserWithMemory(job.memoryNotes, chatprompt.UserWithMedia(ambient, history, job.quoted, job.turn, media.Files, notes))
	}
```
→ `chatprompt.UserWithLore(job.lore, chatprompt.UserWithMemory(...))`.

`chat_run.go:299-301` (where to add `job.lore = chatLoreFor(ctx, job.chatID)`; **DRIFT**: `chatProcessJob` itself is at :268, the memories read is at :299):
```go
	memories := chatMemoriesOn(ctx, job.chatID)
	if memories {
		job.memoryNotes = chatMemoryNotesFor(ctx, job.chatID, job.userID)
	}
```
`chatJob` struct :58-81 (add `lore []string` after `memoryNotes`).

`chat_chime.go:483` (wrap `User:`):
```go
		User:      chatprompt.ChimeUser(before, since, job.turn, job.kind, minutes),
```
`chatChimeRequest` has `ctx`; it is also used by the question path, so lore reaches both.

Reader pattern for `chatLoreFor` = `chatMemoryNotesFor` (`chat_memory.go:~155`):
```go
func chatMemoryNotesFor(ctx context.Context, chatID, userID int64) []string {
	readCtx, cancel := context.WithTimeout(ctx, chatMemoryReadTimeout)
	defer cancel()
	notes, err := membermem.Get(readCtx, chatID, userID)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Debug("[Chat] the member notes could not be read")
		return nil
	}
	return notes
}
```
Seams that exist: `chatSettingsLookup = chatconv.Get` (`chat_watch.go:39`), `presenceSettingsGet = presence.Get` (`presence_reactions.go:47`), `presenceIsStaffGroup(chatID)`.

**Guard constraint** (existing `TestChatMemoryGuards`, `chat_memory_test.go:401`): `UserWithMemory(`, `MemorySection(`, `memoryNotes` may appear only in `chat_prompt.go`, `chat_run.go`, `chat_memory.go`. `chat_lore.go` must not mention them.

---

### Task 9 — lore gate in `chatLogWatch`

Insertion point `chat_log.go:447-456`:
```go
	if ctx.EditedMessage != nil {
		_, err = chatLogEdit(client, chat.Id, entry)
	} else {
		err = chatLogRecord(client, chat.Id, entry)
	}
	if err != nil {
		log.WithField("chat_id", chat.Id).Debugf("[Chat] the message log could not be written: %s", chatRedisErrClass(err))
	}
```
Note: `chatLogWatch(b, ctx *ext.Context)` (:420); `ctx` here is `*ext.Context`, so `presenceIsStaffGroupMemo(ctx, chat.Id)` (`presence.go:190`) and `presenceSettingsOnce(ctx, chat.Id, chatWatchTimeout)` (:204) fit directly. The existing check is only `settings.LogEnabled` (no `Enabled`): the plan's `settings.Enabled && settings.LogEnabled` is an additional gate inside `chatLoreAfterLog`.

Gate script/runner analog `chat_chime_gate.go:56-110`:
```go
var chimeGateScript = redis.NewScript(`...`)
func chimeTakeGate(client *redis.Client, chatID, userID int64, p chimeProfile, win int, day string) bool {
	if client == nil { return false }
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	passed, err := chimeGateScript.Run(ctx, client, []string{
		presenceChimeGapKey(chatID), ...
	}, int(chimeGapTTL.Seconds()), ...).Int()
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chime] gate failed: %s", chatRedisErrClass(err))
		return false
	}
	return passed == 1
}
```
`chimeDayOf(ctx, chatID)` :192 (yyyymmdd in the group's zone). Key builder analog `presence.go:62-87`:
```go
func presenceChimeGapKey(chatID int64) string {
	return presenceChatTag(chatID) + "chime:gap"
}
func presenceChimeDayKey(chatID int64, day string) string {
	return presenceChatTag(chatID) + "chime:day:" + day
}
```
"Off makes no Redis call" test analog: `TestChimeWatchMakesNoRedisCallWhenOff` (`chat_chime_test.go:219`). Staff-group swap: `chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{ChatID: env.chatID} })` (`chat_react_test.go:81`/`:298`; **DRIFT**: plan cites :298 — the swap is at :298 inline and via `chatSwap` at :81). Redis: `withChatRedis(t)` (`chat_settings_test.go:20`) returns `(*miniredis.Miniredis, *redis.Client)`.

---

### Task 10 — lore lane

Copy verbatim shape of `chat_memory.go:92-133`:
```go
func chatMemoryEnsureWorkers() {
	chatMemoryQueue = make(chan chatMemoryTask, chatMemoryQueueCapacity)
	for range chatMemoryWorkerCount { go chatMemoryWorker() }
}
func chatMemoryWorker() {
	defer error_handling.RecoverFromPanic("chatMemoryWorker", "Chat")
	for task := range chatMemoryQueue {
		func() {
			defer chatJobs.finish()
			defer error_handling.RecoverFromPanic("chatMemoryProcess", "Chat")
			if chatContext().Err() != nil { chatMemoryShedCount.Add(1); return }
			chatMemoryProcess(task)
		}()
	}
}
func chatMemoryEnqueue(task chatMemoryTask) bool {
	chatEnsureWorkers()
	chatJobs.start()
	if chatDraining.Load() { chatJobs.finish(); chatMemoryShedCount.Add(1); return false }
	select {
	case chatMemoryQueue <- task:
		return true
	default:
		chatJobs.finish(); chatMemoryShedCount.Add(1)
		log.WithFields(...).Debug("[Chat] memory queue full, update shed")
		return false
	}
}
```
Job body template `chat_memory.go:205-295` (guards → breaker read-only → `chatReserveWith` switch → read → `chatConverse` → parse → filter → fresh re-check → CAS):
```go
	if chatBreaker(task.provider).isPaused(task.chatID, raidNow()) { chatMemoryShedCount.Add(1); return }
	switch chatReserveWith(client, task.chatID, task.userID, chatMemoryBudgetFamily,
		chatMemoryUserHourlyBudget, chatMemoryChatHourlyBudget, chatMemoryGlobalHourlyBudget) {
	case chatBudgetCapped: chatMemoryCappedCount.Add(1); return
	case chatBudgetFault:  chatMemoryShedCount.Add(1); return
	}
	...
	answer, err := chatConverse(ctx, root, chatCall{Lane: "memory", ChatID: task.chatID}, task.provider, request)
	if err != nil {
		if root.Err() != nil || ctx.Err() != nil { chatMemoryShedCount.Add(1); return }
		chatMemoryFailedCount.Add(1); log...Debugf("...: %s", chatErrorClass(err)); return
	}
	if answer.Outcome == chatRefused { ... }
```
Filter base `chatMemoryAcceptNotes` (`chat_memory.go:188`) and `chatMemoryDigits` (:181). Word match: `matchStaticReactionKeyword(text, keyword string, wordBoundary bool) bool` (`reactions.go:394`). Ambient turn text building `chat_run.go:410-418` (Media/Text concat). `chatLogSince(ctx, client, chatID, fromID)` `chat_log.go:165`; `chatLogKey(chatID)` lives in `chat_settings.go:92` (not chat_log.go). Wiring: `chatEnsureWorkers` (`chat_run.go:157-170`) — append `chatLoreEnsureWorkers()` after `chatMemoryEnsureWorkers()`; `chatStatsSection` (:150-155) appends `+ chatMemoryStatsSection()` — add `+ chatLoreStatsSection()`. Stats format analog `chatMemoryStatsSection` (:84-90). Shutdown test: `restoreChatPool(t)` (`chat_watch_test.go:340`), `TestShutdownEndsChatMemory` (`chat_memory_test.go:~367`). Guard-scan analog: `TestChatMemoryGuards` body above.

---

### Task 11 — follow-ups in the notes writer

`chatMemoryTask` (`chat_memory.go:77-81`) add `messageID, threadID int64`; `chatMemoryOffer` (:171-178) fill from `job.messageID`, `job.threadID` (both exist on `chatJob`, :62/:64). Request site to switch (:241-247):
```go
	date := time.Now().In(chatClock(ctx, task.chatID)).Format("2006-01-02")
	request := chatRequest{
		Static:    chatprompt.MemoryStatic(),
		Dynamic:   "Today's date: " + date + ".",
		User:      chatprompt.MemoryUser(existing, task.message, task.reply),
		MaxTokens: chatprompt.MemoryMaxTokens,
	}
```
(`time.Now()` → new seam `chatMemoryNow`). Unchanged path (:268-271) is where `membermem.Touch` goes; fresh re-check (:274) `chatMemorySettingsFresh` (= `chatconv.GetFresh`). Zone seam: `chatTimezoneLookup = timezone.Get` (`chat_clock.go:26`); `chatClock(ctx, chatID)` :154. Test env `newChatMemoryEnv` (`chat_memory_test.go:28`).
**Constraint**: `TestChatMemoryGuards` forbids `SendMessage`, `.Reply(`, `ReplyParameters`, `*gotgbot.Bot`, `chatSendReply`, `chatPaced`, `chatSayGated`, `chatRecordFailure(` in `chat_memory.go` — keep all Telegram work out of it (Tasks 11 and 13).

---

### Task 12 — follow-up worker

Loop state analog `deletion_worker.go:52-80`:
```go
var (
	deletionWorkerMu     sync.Mutex
	deletionWorkerCancel context.CancelFunc
	deletionWorkerDone   chan struct{}
)
func StartDeletionWorker(b *gotgbot.Bot) {
	deletionWorkerMu.Lock()
	defer deletionWorkerMu.Unlock()
	if deletionWorkerCancel != nil { return }
	ctx, cancel := context.WithCancel(deletionContext())
	done := make(chan struct{})
	deletionWorkerCancel = cancel
	deletionWorkerDone = done
	go func() {
		defer close(done)
		defer error_handling.RecoverFromPanic("deletionWorker", "Deletion")
		deletionWorkerLoop(ctx, b)
	}()
}
```
Difference per plan: context from `chatContext()`, no Stop function (StopChat's cancel ends it); idempotency keyed on "done not closed" so it restarts after `restoreChatPool`.
Send helpers: `chatPaced(ctx, call func(context.Context) error) error` (`chat_send.go:39`), `chatFilterReplyMax(text, maxRunes)` (:78), `chatSendReply(ctx, b, job chatJob, text)` (:103; takes a `chatJob`, so build one with `messageID`/`threadID`, `allowMissingReply` false), `chatReplyTargetGone(err)` (:187), `chatRememberOwn(client, chatID, messageID)` (`chat_history.go:146`), `chatAudienceAllows(ctx, b, audience, chatID, userID)` (`chat_watch.go:198`), `presenceIsLockedDown(chatID)` (`presence.go:221`), `presenceLockdownLookup` seam, `chatVoiceOf(ctx, chatID, threadID)` (`chat_style.go:43`), `chatLanguageName` (`chat_prompt.go:258`). `chatJobs.start()/finish()`, `chatDraining` (`chat_run.go:88-90`), `chatContext()` (:105).
Wiring `main.go:523-524`:
```go
	modules.StartLockdownWorker(b)
	modules.StartDeletionWorker(b)
```
Test fakes: `env.fake.setStatus(userID, status)` (`chat_env_test.go:272`), `chatReplyTo(t, params)` (:227), `env.markDeleted(id)` (`chat_brief_test.go:47`).
Guard: `TestCommandRepliesStayInsideTheHandler` — the goroutine must reach `chatSendReply` only through `followupProcess` (package var).

---

### Task 13 — retention

`greetings.go:1021-1029` (insert `chatForgetMember` after this block, inside `leftMember` :1010):
```go
	clearCtx, clearCancel := context.WithTimeout(tracing.UpdateContext(ctx), memberReqRecordTimeout)
	if _, clearErr := memberreq.ClearHolds(clearCtx, chat.Id, leftMember.Id); clearErr != nil {
		log.Errorf("[MemberReq] clearing the holds of user %d in chat %d on their leave failed: %s", leftMember.Id, chat.Id, memberReqErrText(clearErr))
	}
	clearCancel()
```
`cleanService` (:1131) currently branches on `msg.NewChatMembers != nil`; add the `msg.LeftChatMember` branch before the deletion step.
`chat.go:176-186` `forgetMe` switch (extend):
```go
	removed, err := membermem.Delete(ctx, chat.Id, userID)
	switch {
	case err != nil: ... chatReplyText(c, "chat_forgetme_failed")
	case removed:    chatReplyText(c, "chat_forgetme_done")
	default:         chatReplyText(c, "chat_forgetme_nothing")
	}
```
`chat_settings.go` apply analog `applyChatMemories` (:240-253) and `applyChatEnabled` (:171-184) "failed delete is a failed save":
```go
	if !on {
		if err := chatNotesDeleteChat(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the member notes of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
	}
```
`applyChatLog` (:226-235) currently cannot fail after the write (only `chatWipeLog`) — adding the lore delete is the stated new behaviour. Seam declaration analog: `chatNotesDeleteChat` (declared just after `chatConvWrites`, ~:140).

---

### Tasks 14-15 — Remembers sub-page `pm`

Whole-file analog `xenobot/modules/settings_presence_speaking.go`. Key shapes:
```go
func settingsPresenceSpeakingActions() map[string]settingsPageAction {
	return map[string]settingsPageAction{
		settingsActPresenceSpeaking: {
			Right: settingsRightAdmin, Validate: func(f map[string]string) bool { return f["c"] != "" },
			Run: settingsPresenceRunSpeaking,
		},
	}
}
...
		settingsPresenceControlVoice: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetVoice,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
...
func settingsPresenceRunSpeaking(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) { return nil }
	return settingsPresenceSpeakingRedraw(p, "")
}
func settingsPresenceSpeakingUnlocked(p *settingsPress) bool {
	convUnlocked, logUnlocked, err := settingsPresenceChatLocks(p.group.Id)
	if err != nil { ...; p.cannotOpen(); return false }
	switch {
	case !convUnlocked: p.answer(settingsText(p.tr, "settings_ps_need_owner"), true); return false
	case !logUnlocked:  p.answer(settingsText(p.tr, "settings_ps_need_log"), true); return false
	}
	return true
}
```
Renderer pieces: `newSettingsKeyboard(v)`, `k.row(settingsToggleButton(k, settingsPagePresence, control, label, on)...)` (`settings_pages.go:336`), nav row Back `{"a": settingsActPresencePersonality}` → for `pm` Back is `{"a": "pf"}` (= `settingsActPresencePersonality`), Close `{"a": settingsActClose}`, `k.screen(settingsCompose(v, "settings_pm_title", body, notice, false))`.
Card: `settingsCardRowsTo(k, yes, no)` (`settings_card.go:74`, adds `e` and nav row), `settingsCardExpired(fields)` (:46), `settingsCardNumber(raw)` (:27), `settingsCardLifetime` var (:17). Pager for Task 15: `settingsParseNumber(v, 1)`, labels `staff_panel_prev/next/page`.
Registry merge `settings_presence.go:263-275`:
```go
func settingsPresenceMergeControls(own map[string]settingsControl) map[string]settingsControl {
	maps.Copy(own, settingsPresencePersonalityControls())
	maps.Copy(own, settingsPresenceSpeakingControls())
	return own
}
```
Owner locks: `settingsPresenceChatLocks` (:~316), `settingsPresenceChatLocksForView` (:~330), `settingsPresenceReadChat` (returns `chatconv.Settings` incl. `MemoriesEnabled`), `settingsPresenceReadSettings`.
Personality row insertion `settings_presence_personality.go:204-207`:
```go
	// The Speaking up sub-page (Phase 37) opens from one full-width row of its own.
	if speaking, ok := k.button(settingsText(v.Tr, "settings_btn_pf_speaking"), map[string]string{"a": settingsActPresenceSpeaking}); ok {
		k.row(speaking)
	}
```
Width set edit: `settings_presence_personality_test.go:60` `[]int{1, 1, 1, 2, 2, 1, 2}` → `{1, 1, 1, 2, 2, 1, 1, 2}`.
Test analogs: `settingsSpeakingOwner` (:26), `settingsSpeakingMenu`/`settingsSpeakingAlert` (:40-50), `TestSettingsSpeakingStaffGroup` (:635, uses `mreqSwap(t, &settingsPresenceStaffLookup, ...)`, `settingsPresenceRows`), `TestPhase37Codes` (:743: `settingsPages`, `settingsMainOwnerRows`, `settingsActions[code].pageKey`, `settingsCoreActions`, `settingsPageByKey(settingsPagePresence)`), `settingsSpeakingWorstScreens` (:664), `settingsBlacklistWorstViews` (`settings_blacklist_test.go:1198`), `withRealLocales` (`settings_env_test.go:138`), `memberReqScreenLanguages`, `containsMarker` (`settings_env_test.go:431`), `settingsPresenceStored`/`settingsPresenceCleanup` (`settings_presence_test.go:34/:24`).

Locale limits table rows go into `settingsLocaleLimits` (`xenobot/i18n/settings_locale_test.go:27`) in the form:
```go
	"settings_btn_pf_speaking":          {16, 22},
	"settings_ps_need_owner":            {62, 82},
```
`settingsAlertKeys` at :1085 (add `settings_pm_need_memories`); full-width label group at :1447 (`"settings_btn_ps_topics", "settings_btn_ps_card", "settings_btn_pf_speaking",`).

---

### Task 16 — disclosure limits
`settings_locale_test.go:634` `"settings_chat_data_notice": {1160, 1360},` → `{1400, 1620}`; `:642` `"settings_chat_memory_notice": {548, 564},` → `{800, 900}`. (Anchors exact.)

### Task 17 — safety
Hook: `chatMemoryLogHook{lines *[]string; off atomic.Bool}` (`chat_memory_test.go:351`, **DRIFT**: plan cites :356; used at :325). Provider stand-in: `TestChatProvidersRequest` (`chat_provider_test.go:44`).

### Task 18 — e2e
`TestChatEndToEnd` (`chat_e2e_test.go:20`), `newChatEnvFor(t, chatID)` (`chat_env_test.go:97`).

### Task 19 — Makefile
`test-postgres-integrity` target is at Makefile:74-80 (`-run '^(...|TestChatPresenceToysMigrationDefaults)$$'` then package list ending `./xenobot/db/presence`). Append the three names before `)$$'` and the two packages after `./xenobot/db/presence`.

---

## Shared Patterns

- **Lane/shutdown contract** (Tasks 10, 12): `chatJobs.start()` before reading `chatDraining`; derive from `chatContext()`; worker loops start with `defer error_handling.RecoverFromPanic(name, "Chat")`. Source `chat_memory.go:92-133`.
- **Seams are package vars swapped via `chatSwap`** (`chat_env_test.go:154`) or `mreqSwap` in settings tests.
- **Logs IDs only**: `log.WithFields(log.Fields{"chat_id": ..., "user_id": ...}).Debug(...)`, errors as `chatErrorClass(err)` / `chatRedisErrClass(err)` (`chat_log.go:~458`).
- **Fresh-read repositories, no cache**: `membermem` pattern; `db.DB == nil` → `xenoerrors.Wrap(errNoDatabase, ...)`.
- **Settings press order**: `settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p)` first; owner gate only when enabling; same-value press redraws without a write; writes through `applyPresence*`.
- **Test hygiene**: `uniqueModuleChatID()` (`rules_command_test.go:14`), `uniqueLinkOwnerID()` (`staff_link_test.go:21`), `env.member(name)` (`chat_env_test.go:~160`), cleanup in `t.Cleanup`, no `t.Parallel`, PostgreSQL-only subtests registered by `if db.DB.Name() != "postgres" { return }`.

## No Analog Found

| File | Role | Reason |
|---|---|---|
| `xenobot/db/grouplore/repository.go` | repository | new package; copy `membermem` (CAS) — `Clear`'s monotonic `CASE` upsert has no precedent |
| `xenobot/db/followup/repository.go` | repository | new package; copy `deletion/queue.go` with single-row `id` APIs and per-member/per-chat soft caps in one transaction |

## Drifted anchors (plan vs code)

1. `presenceWrites` struct opens at `presence.go:257` (plan :265).
2. `chatProcessJob` is at `chat_run.go:268`; the memories read the plan means is at :299-301.
3. `chatMemoryLogHook` type is at `chat_memory_test.go:351` (plan :356).
4. `presenceStaffLookup` swap appears at `chat_react_test.go:81` (via `chatSwap`) and :298 (inline); plan's :298 is valid.
5. Makefile `test-postgres-integrity` spans :74-80 (plan :76-79).
6. `chatLogKey` lives in `chat_settings.go:92`, not `chat_log.go`.
7. `chatLogWatch` checks only `settings.LogEnabled` (not `Enabled`); the lore gate adds `Enabled` itself.
8. `deletion.Complete/Release` take `ids []int64`; follow-up versions per plan take one `id`.

## Metadata
**Analog search scope:** `xenobot/modules`, `xenobot/db/{membermem,deletion,presence,backup,migrations,escalation,models}`, `xenobot/utils/chatprompt`, `xenobot/i18n`, `main.go`, `Makefile`.
**Pattern extraction date:** 2026-12-01
