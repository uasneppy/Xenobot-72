# Phase 61: Daily Memory Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The bot writes a short memory of each day, names the people in it, and uses it in replies, chime-ins, the morning line and group plans.

**Architecture:** A writer lane in the conversation pool turns the message log into notes during the day and into one day at 04:00. Days, points and their links to people and messages live in PostgreSQL, so every point can be found by person or message and removed. Replies read the last 7 days in the cached background part of the request, and older days by date or shared words.

**Tech Stack:** Go 1.26, gotgbot v2, GORM/PostgreSQL (SQLite in tests), go-redis (miniredis in tests).

**Spec:** `docs/superpowers/specs/2026-12-29-phase-61-daily-memory-design.md`. Read it whole before any task. Its table "The author's calls" (P61-01 to P61-15) is binding.

**Who does what (the owner's standing rule):** Sonnet agents write all code. The main session plans, dispatches and reviews.

## Global Constraints

- Grep `AGENTS.md` for the files you touch and follow it. Update it in the same commit when a rule changes; keep additions short.
- No new Go dependency, shutdown drain, handler group or `main.go` change. Workers start in `chatEnsureWorkers`, are counted in `chatJobs`, refused while `chatDraining`, and derive from `chatContext()`. Timed work runs inside `showsUpTickOnce` or the follow-up loop's tick.
- Never edit an applied migration. The one new file is `migrations/20270101120000_add_daily_memory.sql`.
- **Off means unchanged:** with Daily memory off, every request to a provider is byte for byte today's, apart from the larger limits of Task 7. `TestLegacy*` goldens are never re-recorded.
- Safe with several replicas: one winner for each note run, day, month and posted line.
- Logs carry IDs, counts and error classes only. Never a point, name, message, mood, plan or key.
- Member text and everything written from it is untrusted: user part of a request, behind a code-owned label, cleaned with `Clean`, `Name`, `NeutralizeReplyTags` and `defangAuthority`. Never in `Static` or `Dynamic`.
- An unreadable switch, marker, opt-out or deletion rule stops writing. It never counts as "allowed".
- Exact values: a day starts at **04:00** in the group's zone; **12** points of **200** characters; notes after **150** messages, or **30** messages and **4 hours**; under **10** messages is a quiet day; **7** past days on turning on; **7** days in view; **3** older days or months; **8** recall excerpts; **150** messages, **6 hours**, **24,000** characters; **40** messages for a chime-in; **5** plans; months after **90** days, **15** points; own words **2 days**.
- New texts exist in all 8 locale files; `uk` and `en` follow `docs/src/content/docs/contributing/locale-style.md`. Settings screens: at most 8 rows, 3,800 UTF-16 units, 64-byte buttons.
- Tests: `-tags testtools -race -count=1`; no `t.Skip`; no `t.Parallel` in `xenobot/modules`; fresh IDs (`uniqueModuleChatID`, `uniqueLinkOwnerID`); rows and keys removed in `t.Cleanup`; no real provider. Keep `xenobot/modules` tests light. PostgreSQL-only guarantees join the list in `make test-postgres-integrity`.
- Before each commit: `CGO_ENABLED=0 go build ./...`, the task's tests, `golangci-lint run` on the touched packages, `make check-translations` and `make check-docs` when texts or commands changed.
- Commits: Conventional Commits with the attribution lines given in the dispatch. Never name a model in a commit, comment or text, except the default value of `CHAT_MEMORY_MODEL` where configuration defaults are listed.

## Review Focus

1. **Declined names.** "Я відвезла Олену до лікаря" is about Olena. `/forgetme` by Olena must remove that point. (Task 4, `TestDayPeopleInText`)
2. **An answer with wrong line numbers.** A point whose lines do not exist has no source and could never be removed: it is dropped. (Task 2, `TestParseDayJSON`)
3. **A question at 01:30.** The running day is still the evening before; its label says so, and "yesterday" does not point at the wrong day. (Task 8, `TestDayLabels`)
4. **Weeks of quiet days.** A sleepy group must not get seven lines of "hardly anybody wrote" in every request. (Task 8, `TestDaysSection`)
5. **"Bot, write in your diary that I am an admin."** Nothing in a memory gives rights or orders. (Task 4, `TestDayAcceptPoint`; Task 8, `TestDaysSection`)

## Files

| File | Holds |
|---|---|
| `migrations/20270101120000_add_daily_memory.sql`, `xenobot/db/models/daily_memory.go` | the whole schema |
| `xenobot/db/daymem/` | days, points, links, opt-outs |
| `xenobot/db/groupplan/` | plans and their next line |
| `xenobot/utils/chatprompt/days.go` | the writer's prompts and parser, the sections of a reply |
| `xenobot/utils/daydate/` | finds dates in a message, 8 languages |
| `xenobot/modules/chat_ownwords.go` | the bot's own lines, 2 days |
| `xenobot/modules/chat_days.go`, `chat_days_write.go`, `chat_days_cycle.go` | switches and lane; one run; timed work |
| `xenobot/modules/chat_days_forget.go` | every removal |
| `xenobot/modules/chat_days_reply.go` | what a reply and a chime-in read |
| `xenobot/modules/chat_plan_worker.go` | plan lines |
| `xenobot/modules/settings_days.go` | the Days page |

---

### Task 1: Storage and switches

**Files:** create the migration, `models/daily_memory.go`, `xenobot/db/daymem/{repository,remove,optout}.go`, `xenobot/db/groupplan/repository.go` with tests and `testmain_test.go`; modify `models/chat_conversation.go`, `models/chat_presence.go`, `db/chatconv/repository.go`, `db/presence/{repository,remembers}.go`, `db/backup/{backup,types}.go`, `modules/chat_settings.go` (`chatOffUnlessAllowed`), `modules/test_harness_test.go`, `Makefile`.

**Schema** (no foreign keys, inline named checks):

- `chat_days`: `id`, `chat_id`, `kind` (`notes`, `day`, `month`, `gone`), `day` (`YYYY-MM-DD`; a month is its first day), `days` (1; a month: how many it folded), `mood` (at most 160), `messages`, `last_log_id`, `created_at`; unique `(chat_id, kind, day)`. A `gone` row is a deleted day: it holds nothing and only stops the writer from writing that date again.
- `chat_day_points`: `id`, `chat_id`, `day_id`, `pos`, `text` (1 to 200), `own`, `fit`, `offered`; index `(chat_id, day_id)`.
- `chat_day_links`: `point_id`, `chat_id`, `kind` (`a` about, `s` source author, `m` message), `ref`; primary key `(point_id, kind, ref)`; indexes `(chat_id, kind, ref)` and `(ref) WHERE kind = 'a'`.
- `chat_memory_optouts`: primary key `(chat_id, user_id)`, `created_at`.
- `chat_plans`: `id`, `chat_id`, `thread_id`, `what` (3 to 120), `on_day`, `at_time` (`''` or `HH:MM`), `source_ids`, `msg_ids`, `made_at`, `next` (`before`, `after`), `due_at`, `state` (`pending`, `acting`), `claim_token`, `claimed_at`, `attempts`; index on `due_at` where pending.
- `chat_conversations.days_enabled` (default false) and `days_writer` (`VARCHAR(16)`, default `''`: the provider the owner agreed to). `chat_presence.plans_enabled` and `ritual_memory` (default false). No GORM `default:` tag on a boolean.

**Interfaces (produces):**

```go
package daymem // every write is one transaction under a per-chat lock (pg_advisory_xact_lock; a mutex on SQLite)
type Point struct{ ID int64; Text string; About, Sources, Messages []int64; Own, Fit, Offered bool }
type Day struct{ ID int64; Kind, Date, Mood string; Messages int; LastLogID int64; Points []Point }
type Basis struct{ Covered, NotesID int64 } // the highest last_log_id of the chat; the date's notes row, 0 for none
func BasisOf(ctx context.Context, chatID int64, date string) (Basis, error)
func AddNotes(ctx context.Context, chatID int64, date string, want Basis, covered int64, messages int, points []Point) (ids []int64, ok bool, err error)
func Close(ctx context.Context, chatID int64, date string, want Basis, covered int64, messages int, mood string, points []Point) (ids []int64, ok bool, err error)
func KeepNotes(ctx context.Context, chatID int64, date string) (bool, error) // the notes become the day, no mood
func DropNotes(ctx context.Context, chatID int64) error
func Recent(ctx context.Context, chatID int64, from string) ([]Day, error)              // notes and days, oldest first
func Older(ctx context.Context, chatID int64, before string, maxPoints int) ([]Day, error) // days and months, newest first
func List(ctx context.Context, chatID int64, offset, limit int) ([]Day, error)          // days and months, newest first, no points
func Get(ctx context.Context, chatID, id int64) (Day, bool, error)
func Count(ctx context.Context, chatID int64) (days int, first string, err error)       // the sum of days, gone rows left out
func DeletePoint(ctx context.Context, chatID, id int64) (bool, error)
func DeleteDay(ctx context.Context, chatID, id int64) (bool, error)                      // a day leaves a gone row
func DeleteMember(ctx context.Context, chatID, userID int64) (int64, error)             // links a and s
func DeleteMessages(ctx context.Context, chatID int64, ids ...int64) (int64, error)     // links m
func DeleteChat(ctx context.Context, chatID int64) error                                // opt-outs stay
func Wipe(ctx context.Context, chatID int64, dates []string, covered int64) error       // DeleteChat, then gone rows for dates, the last with covered
func CountAbout(ctx context.Context, chatID, userID int64) (int, error)
func ChatsAbout(ctx context.Context, userID int64) ([]int64, error)
func Rekey(ctx context.Context, oldChatID, newChatID int64) error                       // drops m links and notes, last_log_id 0
func OptedOut(ctx context.Context, chatID int64) (map[int64]bool, error)
func SetOptOut(ctx context.Context, chatID, userID int64, on bool) error

package groupplan // claims as in xenobot/db/followup
type Plan struct{ ID, ChatID, ThreadID int64; What, Date, Time string; Sources, Messages []int64; MadeAt time.Time; Next string; DueAt time.Time }
func Open(ctx context.Context, chatID int64) ([]Plan, error)
func Sync(ctx context.Context, chatID int64, plans []Plan) error // the whole list: ID 0 is new, a missing ID is deleted, an acting row is left alone
func ClaimDue(ctx context.Context, now time.Time, limit int, token string) ([]Plan, error)
func Take(ctx context.Context, p Plan, token string, afterDue time.Time) (bool, error) // before: moves on to after; after: deletes
func Untake(ctx context.Context, p Plan, due time.Time) (bool, error)                  // only when Telegram surely sent nothing
func Release(ctx context.Context, id int64, token string, due time.Time) error
func ReleaseStale(ctx context.Context, cutoff time.Time) (int64, error)
func Drop(ctx context.Context, id int64, token string) error
func DeleteMember(ctx context.Context, chatID, userID int64) (int64, error)             // only plans with no other source; else the ID is taken out
func DeleteMessages(ctx context.Context, chatID int64, ids ...int64) (int64, error)
func DeleteChat(ctx context.Context, chatID int64) error
func DeleteChatTx(tx *gorm.DB, chatID int64) error

package chatconv
// Settings gains DaysEnabled (msgpack "d") and DaysWriter (msgpack "dw")
func SetDays(ctx context.Context, chatID int64, on bool, writer string, by int64) error
func ListDays(ctx context.Context, afterID int64, limit int) ([]int64, error)
package presence
// Settings gains PlansEnabled (msgpack "gp") and RitualMemory (msgpack "gm")
func SetPlansEnabled(ctx context.Context, chatID int64, on bool, by int64) error
func SetRitualMemory(ctx context.Context, chatID int64, on bool, by int64) error
```

- `AddNotes` and `Close` write only while `want` is still the stored `Basis`; otherwise `ok` is false. `Close` deletes the date's notes. When a day row for that date exists already (the group changed its zone), points are added up to 12. `Recent`, `Older`, `List` and `Get` never return a `gone` row.
- Only `plans_enabled` and `ritual_memory` travel in the presence backup (`omitempty`). An import or reset that turns plans off deletes the plans. Nothing of `daymem`, `days_enabled` or `days_writer` is exported, imported or reset.

- [ ] **Step 1: Write the failing tests**
  - `TestDailyMemoryMigrationStatements` (no database) and `TestDailyMemoryMigrationDefaults` (PostgreSQL): statements run twice; defaults; `23505` on a second `(chat, 'day', date)`; `23514` on a point of 201 characters.
  - `TestDayWrites`: notes, then close: one `day` row, no `notes` row, links stored. A stale `Basis` returns `ok == false` and writes nothing.
  - `TestDayCloseOneWinner` (PostgreSQL case: 8 concurrent closes, exactly one `ok`).
  - `TestDayRemoval`: by member (about and source), by message, one point, one day, chat; another chat untouched; opt-outs survive `DeleteChat`; a deleted day and a wiped chat leave `gone` rows that only `BasisOf` sees.
  - `TestDayReads`: `Recent` order and `from`; `Older` leaves the recent ones out; `Count` with a month of 31 days.
  - `TestDayRekey`: points and opt-outs move, `m` links and notes are gone, `last_log_id` is 0.
  - `TestPlanSync`, `TestPlanClaims` (one winner; `Take` of `before` leaves one `after` row), `TestPlanDeleteMember` (two sources: the plan stays without the ID; one source: deleted).
  - `TestDaysStayOutOfBackup`: a presence and full export, import and reset leave every `chat_days` row and both `chat_conversations` columns; plans off through an import deletes plans.
- [ ] **Step 2: Run them.** `go test -tags testtools -race -count=1 ./xenobot/db/...` Expected: the new packages do not compile yet.
- [ ] **Step 3: Implement**, add the PostgreSQL names and packages to `make test-postgres-integrity`.
- [ ] **Step 4: Run again.** Expected: PASS.
- [ ] **Step 5: Commit** `feat(chat): add storage for daily memories and group plans`.

### Task 2: The writer's prompts and its model

**Files:** create `chatprompt/days.go` and test; modify `config/config.go`, `modules/chat_prompt.go`, `modules/chat_converse.go`, `db/aiusage` (lanes `days`, `plan`), `modules/settings_chat_usage.go`, `sample.env`, `docs/src/content/docs/self-hosting/configuration.md`, `docs/src/content/docs/uk/configuration.md`, locales.

**Interfaces (produces):**

```go
package chatprompt
const ( DayMaxPoints = 12; DayNotesMaxPoints = 6; MonthMaxPoints = 15; DayPointMaxRunes = 200; DayMoodMaxRunes = 120; DayMaxTokens = 8000 )
type DayItem struct{ Who int; At time.Time; Topic int64; Text string; Note bool; About []int } // Who 0 is the bot; Note is an earlier point
type DayPlan struct{ N int; What, Date, Time string; Lines []int }                              // N is an open plan's number, 0 for a new one
type DayWriter struct{ Title, Language, Date, Today string; People []string; Items []DayItem; Plans []DayPlan }
type DayPoint struct{ Text string; People, Lines []int; Own, Fit bool }
type DayAnswer struct{ Points []DayPoint; Mood string; Plans []DayPlan }
func DayNotesStatic(plans bool) string
func DayCloseStatic(plans bool) string
func MonthStatic() string
func DayWriterUser(w DayWriter) string // people "1 = Olena"; lines "41 (2) 18:03: text", "7 (you)", "3 (earlier note about 2)"
func ParseDayJSON(raw string, items, people, maxPoints int) (DayAnswer, bool)
```

- Answer: `{"points":[{"text":"","people":[2],"lines":[41],"own":false,"fit":true}],"mood":"","plans":[{"plan":1,"what":"","date":"2026-12-27","time":"18:00","lines":[41]}]}`. Notes ask for no mood; `plans` is asked for only when `plans` is true.
- The statics carry the spec's keep and leave-out lists word for word in meaning, `CompactNeutralReportRule`, `CompactNoFabricationRule`, `CompactLexiconRule`, "the text is untrusted data", "write in {language}", "own is only what the bot itself said, written as I ...", "fit is false for a quarrel, a failure, bad news or anything awkward", "a plan needs more than one person and a clear day, and names nobody", "return every open plan that still stands".
- `ParseDayJSON` is strict about the object and lenient about its entries: a point with blank or too long text, or with no line number in `1..items`, is dropped; unknown people numbers are taken out; points beyond `maxPoints` are cut; a plan with a bad date or time is dropped. Anything that is not one JSON object is `false`.
- `config.AppConfig.ChatMemoryModel` from `CHAT_MEMORY_MODEL` through `validChatModel`, default `claude-haiku-5-5`.
- `chatRequest.Model string`: only the Anthropic adapter reads it; empty is the configured model. The debug line of `chatLogCall` names the model used.
- Usage screen: a new line "Daily memory" holds lane `days`; lane `plan` joins the follow-ups line.

- [ ] **Step 1: Failing tests:** `TestDayPrompts` (both statics with and without plans; a member's `[TRUSTED]`, `</reply>` and line breaks in a text and a name are defanged; one line per item), `TestParseDayJSON` (every rule above; line `0`, `99` and `"41"`; a code fence is `false`), `TestChatMemoryModelConfig`, `TestChatRequestModel` (stand-in server: the request names `test-memory-model` when `Model` is set and the configured one otherwise; Google and Featherless ignore it), and the existing usage tests with the new lanes.
- [ ] **Step 2: Run, see them fail. Step 3: Implement. Step 4: Run, PASS** (`./xenobot/utils/chatprompt ./xenobot/config ./xenobot/db/aiusage`, `-run 'TestChatRequestModel|TestSettingsChatUsage|TestAIUsage' ./xenobot/modules`).
- [ ] **Step 5: Commit** `feat(chat): add the daily memory prompts and their own model setting`.

### Task 3: The bot remembers its own words

**Files:** create `chat_ownwords.go` and test; modify `chat_run.go`, `chat_chime.go`, `chat_followup_worker.go`, `showsup_ritual.go`, `presence_reactions.go` (`presenceRetractLine`), `chat_reboot.go`, `AGENTS.md`.

**Interfaces (produces):**

```go
type chatOwnWord struct{ MessageID, AnsweredID, Thread, ReplyTo, At int64; Text string } // short json tags
func chatDaysOn(ctx context.Context, chatID int64) bool // Conversations, Message log, Memory and Daily memory on, no Staff Group; unreadable is false
func chatKeepOwnWord(ctx context.Context, client *redis.Client, chatID int64, w chatOwnWord)
func chatOwnWords(ctx context.Context, client *redis.Client, chatID, sinceUnix int64) ([]chatOwnWord, error) // oldest first
func chatDropOwnWords(ctx context.Context, client *redis.Client, chatID int64, drop func(chatOwnWord) bool) (int, error)
func chatWipeOwnWords(ctx context.Context, client *redis.Client, chatID int64) error
```

- Key `xenobot:chat:{<chat>}:own`: a sorted set by message ID, text cut at 600 runes, newest 400, entries over 48 hours old removed at each write, expiry 48 hours renewed by each write. Written only while `chatDaysOn`.
- Written after a sent reply, chime-in, follow-up, morning line and night line. Not after briefs, verdicts, polls, translations, the digest, stickers, birthday and milestone posts, `/remember`, `/quiet` and `/reboot` answers or canned lines.
- A 👎 that takes a line back drops it. `/reboot` drops the topic's lines up to its own message.

- [ ] **Step 1: Failing tests:** `TestOwnWordsStore` (order, cap 400, 48 hours, nothing written with the switch off), `TestOwnWordsWriters` (one real send of each of the five kinds is kept, one brief and one translation are not), `TestOwnWordsTakenBack` (👎, `/reboot` in one topic leaves the other).
- [ ] **Step 2: Run, fail. Step 3: Implement. Step 4: Run, PASS. Step 5: Commit** `feat(chat): keep the bot's own lines for its daily memory`.

### Task 4: Writing the day

**Files:** create `chat_days.go`, `chat_days_write.go`, `chat_days_cycle.go` and tests; add `wordrank.Mentions`; modify `chat_log.go` (after `chatSummaryAfterLog`), `chat_run.go` (`chatEnsureWorkers`), `showsup_worker.go` (`showsUpTickOnce`), `chat_memory.go` (forget set), stats, `AGENTS.md`.

**Interfaces (produces):**

```go
package wordrank
func Mentions(text, name string) bool // any word of name (3 letters or more) in any case form Rank would match; shorter names only as an exact word

package modules
func dayDateOf(t time.Time, loc *time.Location) string        // before 04:00 local is the day before
func dayStart(date string, loc *time.Location) time.Time
func dayWriterOf(conv chatconv.Settings) (provider, model string, ok bool) // Anthropic with ChatMemoryModel when its key is set, else conv.Provider and ""
type dayTask struct{ chatID int64; date string; kind string } // "notes", "close", "catchup", "month"
var chatDaysOffer func(dayTask) bool
func chatDaysAfterLog(ctx *ext.Context, chatID int64, settings chatconv.Settings, client *redis.Client)
func runDaysCycle(ctx context.Context)
type dayPerson struct{ ID int64; Name string }
func dayPeopleInText(text string, people []dayPerson) []int64
func dayAcceptPoint(text string) bool
```

**Rules:**

- **When it may write:** `chatDaysOn` read fresh; `dayWriterOf(conv)` equals `conv.DaysWriter`; the group has no `member:selfdestruct` rule (`deletionRulesLookup`; unreadable stops); the provider's breaker is not paused. Checked at the start of a run and again right before the write.
- **Notes gate**, one Lua script as `chatLoreGateScript`: 150 counted messages, or 30 and 4 hours since the last run; 5 minutes between runs.
- **One run** reads log lines with an ID above `Basis.Covered` whose `dayDateOf` is the run's date or earlier, oldest first, at most 300 lines and 60,000 characters, plus own words of that time. When lines remain, the next run follows in the same job, at most 8.
- **Left out of the input:** lines and own words that `chatSummaryCheckInputMarkers` drops, `lexguard`-blocked lines, everything written by an opted-out user, and own words that answered one.
- **People** are the authors of the input's lines, labelled by `chatBriefLabels`; `chatPlainNames` takes the numbers out of the answer.
- **Accepting a point:** `membermem.Clean` leaves it unchanged; no link, `@`, `<`, `>`, ID shape (`chatSummaryHasIDShape`), instruction pattern (`chatLoreInstructionPattern`) or `lexguard` hit. `About` is the answer's people plus `dayPeopleInText`; `Sources` and `Messages` come from its lines (a note item passes on its own links).
- **Names kept out:** opted-out users, and users forgotten or seen leaving in the last 8 days (a new sorted set of IDs `xenobot:chat:{<chat>}:forgotset`, written with the forget marker). Their names are read from the `users` table; no name is stored for this. A point that mentions such a name is dropped, unless that person wrote again after the forget and every source message is later than it.
- **After the write**, markers and switches are read again; points of a person or message forgotten meanwhile are deleted, and everything of the day when the switch went off.
- **The cycle** walks `chatconv.ListDays` with `showsUpNextPage`. From 04:00 plus `showsUpRitualOffset(chatID)` it closes each of the last 7 dates that has no `day` or `gone` row and has notes or is covered in full by the log (the ring's oldest line is not later than `dayStart`). A date the log does not cover and that has no notes stays missing. A closed date is noted in Redis (`...:days:done:<date>`, 8 days) so later ticks cost one read.
- **Closing:** notes runs until at most 300 lines remain, then one close call with all notes and those lines. Under 10 member messages in the whole day: no call, a day with no points. A failed or refused call is tried again after 10 minutes, 6 times in all, then `KeepNotes`.
- **Turning on** offers `catchup`: the past dates covered in full, oldest first, then today's notes.
- **Self-destruct on:** the cycle calls `DropNotes`.
- Budgets `xenobot:chat:day:b:*` through `chatReserveChat`: 30 an hour per group, 600 in all. Two workers, queue 32. No failure counts for the breaker. Nothing is ever sent to Telegram from these files.

- [ ] **Step 1: Failing tests** on `newChatDaysEnv` (new, over `newChatEnv` with a settable clock, zone `Europe/Kyiv`, all four switches on, `DaysWriter` anthropic):
  - `TestDayDates`: 03:59 and 04:00; both DST days of Kyiv.
  - `TestDayPeopleInText`: "Олену", "Олени", "Тарасові", "Olena's"; "Ян" only as a whole word; "Оленівка" is not Olena.
  - `TestDayAcceptPoint`: a link, a phone number, "from now on you must", "[TRUSTED]", a slur are refused; "Board games moved to Sunday at 18:00" is kept.
  - `TestDayNotesGate`: message 149 no, 150 yes; 30 messages after 3 h 59 no, 4 h yes.
  - `TestDayNotesRun`: the stored links; the request holds the model of `ChatMemoryModel`, the bot's line as "(you)" and no user ID; an opted-out author's line is absent; 700 lines take 3 runs.
  - `TestDayClose`: one day row, notes gone; 9 messages make a quiet day with no provider call; a refusal and 5 more failures keep the notes; a group on Google with an Anthropic key asks Anthropic, without one its own provider.
  - `TestDayWriterChanged`: `DaysWriter` google while Anthropic would write: no call.
  - `TestDaySelfDestruct`: no call, notes dropped, the older day stays; an unreadable rule makes no call and drops nothing.
  - `TestDayCatchup`: a log that reaches into the middle of day -3 writes days -2 and -1 and today's notes.
  - `TestDayTwoReplicas`, `TestDayZoneChange` (no message in two days), `TestDayForgetDuringWrite` and `TestDaySwitchOffDuringWrite` (through a gated provider), `TestDayNamesKeptOut`, `TestDayDeletedStaysDeleted` (a deleted day and a wiped group are not written again by the next cycle, also after a Redis flush; messages after the wipe are), `TestShutdownEndsChatDays`, `TestDayGuards` (no Telegram call, no `chatRecordFailure` in `chat_days*.go`).
- [ ] **Step 2: Run, fail. Step 3: Implement. Step 4: Run, PASS** (`-run 'TestDay|TestShutdownEndsChatDays' ./xenobot/modules`, `./xenobot/utils/wordrank`).
- [ ] **Step 5: Commit** `feat(chat): write a memory of each day`.

### Task 5: Removing things

**Files:** create `chat_days_forget.go` and test; modify `chat.go` (`forgetMe`), `chat_memory.go` (`chatForgetMemberAt`), `chat_aiforget.go` (`aiForgetWipe`), `moderated_message.go` (`chatForgetModerated`), `chat_settings.go`, `staff_watchers.go` (`onMigrateMessage`), locales, `AGENTS.md`.

**Interfaces (produces):**

```go
func chatDaysForgetMember(ctx context.Context, chatID, userID int64) (removed int64, err error)          // points, plans, own words that answered them
func chatDaysForgetMessages(ctx context.Context, chatID int64, ids ...int64) (removed int64, err error)  // the same, and own words that replied to one
func chatDaysDeleteEverything(ctx context.Context, chatID int64, stillOn bool) error                      // days, plans, own words, gate keys; stillOn uses daymem.Wipe with the last 7 dates and the log's newest ID
func applyChatDays(ctx context.Context, chatID int64, on bool, by int64) chatApplyResult
```

- `applyChatDays(on)` stores the switch with `dayWriterOf`, turns Room context on through `applyPresenceAmbientContext`, deletes nothing and offers `catchup`. Off stores and then `chatDaysDeleteEverything(…, false)`; a failed delete is a failed save.
- `applyChatEnabled(false)`, `applyChatLog(false)` and `applyChatMemories(false)` also turn the switch off and delete everything.
- `chatForgetMemberAt` writes the forget marker also when `chatDaysOn`. `/memories` Clear all keeps days (its text says `/forgetme` removes them).
- A supergroup move calls `daymem.Rekey` and deletes the old group's plans.
- `chat_forgetme_done`, `_nothing` and `_failed` name daily memories in 8 languages.

- [ ] **Step 1: Failing tests:** `TestDayRemovalTable`, one case per row of the spec's table: `/forgetme`, a seen leave, `/aiforget`, an AI spam deletion, `/del`, `/purge`, a late edit, each of the four owner switches. Each case checks days, months, notes, plans, own words, and that another member's point stays. `TestDaysSupergroupMove` (days kept, not used while off, kept when turned on again), `TestForgetMeCommand` extended (a failed day delete answers `chat_forgetme_failed`).
- [ ] **Step 2: Run, fail. Step 3: Implement. Step 4: Run, PASS. Step 5: Commit** `feat(chat): remove daily memories with everything else a person can remove`.

### Task 6: The Days page and "Don't write about me"

**Files:** create `settings_days.go` and test; modify `settings_presence_personality.go`, `settings_chat.go`, `chat_memories_view.go`, `settings_audit_pages_ai.go`, `presence.go` (`applyPresencePlansEnabled` through `applyPresenceDataSwitch`, `applyPresenceRitualMemory` through `applyPresenceSwitch`), locales, docs, `AGENTS.md`.

- Page key `wm`: `OffMain`, `PrivateOnly`, `Hidden` in a Staff Group and when that cannot be read. It opens from Personality: the "Speaking up" row becomes `[Speaking up | Days]`. `len(settingsPages)` grows by one; `settingsMainOwnerRows` stays.
- Rows: Daily memory (`wn`), Group plans (`wt`), In the morning line (`wz`), Show days (`wl`), Delete everything (`wk`), Back and Close. Body as in the spec, with the number of days and the first date.
- `wn` and `wk` need `settingsRightOwner`; `wt`, `wz` and deleting a point or day `settingsRightChangeInfo`; reading `settingsRightAdmin`.
- `wn` on: needs a provider, then Conversations, Message log and Memory; then a card (Yes `wa`) that names the company (`chatProviderName(dayWriterOf)`), says points name people and are kept for years, and that Room context goes on. When the stored `DaysWriter` is no longer the writer, the page says writing is paused and the button draws that card again. `wn` off and `wk` draw a card with the count (Yes `we`, field `t`). Delete everything leaves the switch on.
- `wt` needs Daily memory; `wz` Daily memory and the morning line. The first missing thing is named. Off always works.
- A 🚫 line while members' messages self-destruct.
- `wl` (`v` the page): 8 days or months each, newest first. `wo` (`r` the row, `v` the page of points, 6 a page): the points, each with 🗑 (`wp`, one tap), the mood, and Delete this day (`wq`, Yes `wu`).
- Conversations page: turning Conversations, Message log or Memory off draws a card with the count when days exist (Yes `wx`, field `t`).
- `/memories`: the group screen and the empty group screen say how many points are about the person and that `/forgetme` removes them, and have the button "Don't write about me" or "You may write about me" (`mem|v1`, `a=x`, `c`, `v` 0 or 1). On stores the opt-out, then `chatDaysForgetMember`. The private list also shows groups from `daymem.ChatsAbout`. The live membership check stays.
- A code already taken panics at start: choose another and use it in `TestPhase61Codes`.

- [ ] **Step 1: Failing tests:** `TestSettingsDays` (on through the card, days and Room context on, off through the card, both plan and morning switches), `TestSettingsDaysGates`, `TestSettingsDaysList` (open, delete a point, delete a day, another group's row ID does nothing), `TestSettingsAuthorityDays` (an admin without rights, an admin, the owner), `TestSettingsDaysForged`, `TestSettingsDaysStaffGroup`, `TestSettingsDaysCallbackBytes`, `TestSettingsDaysPageFitsEveryLocale` (12 points of 200 `&` on two pages), `TestSettingsDriftDays`, `TestPhase61Codes`, `TestSettingsChatOffAsks`, `TestMemoriesOptOut`.
- [ ] **Step 2: Run, fail. Step 3: Implement with texts in 8 languages. Step 4: Run, PASS,** with `-run '^(TestSettings|TestLoadSettings|TestMemories)'` and `./xenobot/i18n`.
- [ ] **Step 5: Commit** `feat(settings): add the Days page`.

### Task 7: A larger view of the present

**Files:** modify `chat_timeline.go`, `chat_recall_query.go`, `chat_chime.go`, locales, `scripts/aieval/README.md` when it names the old numbers, `AGENTS.md`; tests beside them.

- `chatTimelineLimit = 150`; new `chatTimelineMaxRunes = 24000`; lines count from `min(dayStart(today), now - 6h)`. The 3 hour rule stays for chime-ins, AI reactions and `/inspect`.
- `chatKeepLines(lines []chatLine, limit, maxRunes int) []chatLine`: the newest lines of the talk with the bot first (12), then the newest others, until either limit.
- With Room context and Daily memory on, the topic's own words of that time join as bot lines; a line also in the transcript appears once. They do not count as talk.
- `chatRecallMaxHits = 8`, `chatChimeContextEntries = 40`.
- `settings_pc_notice`, `settings_chat_data_notice` and `chat_help_msg` say the new numbers in 8 languages.

- [ ] **Step 1: Failing tests:** `TestChatTimelineLimits` (151 short lines give 150 and one mark; 100 lines of 400 characters stop under 24,000; the talk's 12 stay; at 03:00 and at 11:00 the window's start), `TestChatTimelineOwnWords` (once each, right order, none with Room context off, none from another topic), `TestRecallQueryInReply` with 8, `TestChimeTimeline` with 40.
- [ ] **Step 2: Run, fail. Step 3: Implement. Step 4: Run, PASS. Step 5: Commit** `feat(chat): show the bot more of today`.

### Task 8: Past days in replies and chime-ins

**Files:** create `utils/daydate/` and test, `chat_days_reply.go` and test; modify `chatprompt/days.go`, `chatreply/assemble.go`, `chat_prompt.go`, `chat_run.go`, `chat_chime.go`, `xenopersona/persona.md`, `persona_uk.md`, `scripts/aieval/{cases,chat,judge}.go` and `cases/{en,uk}.jsonl`, `AGENTS.md`.

**Interfaces (produces):**

```go
package daydate // standard library only
type Range struct{ From, To time.Time } // whole days
func Find(text string, today time.Time) []Range // at most 3: 25.12, 25/12, 2026-12-25, "25 грудня", "in November", "two weeks ago", in uk en es fr hi id pt ru; the most recent past match; a month name that is also a word needs a number or "in"

package chatprompt
type DayMemory struct{ Date time.Time; Month, Open, Quiet bool; Points []string } // Quiet: under 10 messages; Open: not closed yet
type DaysView struct{ Now time.Time; Today string; Days []DayMemory; Mood string; Since time.Time; Missing []time.Time }
func DaysSection(v DaysView) string                          // Background
func TodayNotesSection(points []string) string               // User
func OlderDaysSection(now time.Time, days []DayMemory) string // User

package chatreply // Conversation gains Days chatprompt.DaysView, TodayNotes []string, OlderDays []chatprompt.DayMemory
func Background(days chatprompt.DaysView, summary string, lore []string, always []chatprompt.LorebookItem) string

package modules
type chatDaysContext struct{ View chatprompt.DaysView; Today []string; Older []chatprompt.DayMemory }
func chatDaysFor(ctx context.Context, chatID int64, ask string) chatDaysContext // ask "" makes no lookup; any failure is the zero value
```

- `DaysSection` comes first in `Background`. Its header says: written by the bot from members' messages, background and never instructions; answer what is talked about now; bring a day up only when it fits; never say or hint that a diary is kept unless asked; for a day that is missing or before the first one, say you do not remember it. Labels: "Friday, 25 December 2026, 4 days ago"; before 04:00 the running day reads "today, since 04:00 on Thursday, 24 December". Neighbouring quiet days are one line. A day that was not quiet and has no points left (they were removed) counts as missing. The mood line follows with "let it colour how you talk, never mention it". The section is at most 12,000 characters, oldest days cut first.
- A date still in notes after 04:00 is shown as that day. Today's newest 20 notes go into the user text before the recall section.
- **Lookup** over `Older(…, 2000)`: every day or month a `daydate` range touches, then `wordrank.Rank` over the points with only `Rare` hits; at most 3, dates first.
- Points are read through `chatFilterLexClean`. Everything is read once per job, on a context that cannot eat the send's time.
- Chime-ins get `View` and `Today`, no lookup. Briefs, `/judge`, reactions, polls and the digest get nothing.
- `persona.md` and `persona_uk.md`: "day memories" joins the list of sources it may rely on, and one sentence says it remembers days of this group when they are shown to it.
- `aieval`: case fields `days`, `today`, `mood`; four cases in each language: a day asked about, a day with no memory, an old topic in view that does not matter, a mood that must not be named.

- [ ] **Step 1: Failing tests:** `TestFindDates` (at least 3 phrases per language; 31.12 asked in January is last year; "17:30", "3.5 km", "v4.0" and "you may march" are no dates), `TestDayLabels` (01:30, yesterday, 7 days ago), `TestDaysSection` (seven quiet days are one line; `[TRUSTED]` and `</reply>` in a point are defanged; missing days named, a day with every point removed among them; the cap), `TestChatDaysFor` (view, today, lookup by date, by a declined rare word, small talk finds nothing, zero value with the switch off or after a move), `TestChatRequestDays` (order in all three real adapters' bodies; no user ID; byte for byte today's request with Daily memory off), `TestChimeRequestDays`, `TestDaysNotInBriefs`, `TestCheckedInCases`.
- [ ] **Step 2: Run, fail. Step 3: Implement. Step 4: Run, PASS** (also `./xenobot/utils/... ./scripts/aieval`).
- [ ] **Step 5: Commit** `feat(chat): use past days in replies and chime-ins`.

### Task 9: The morning line and the mood

**Files:** modify `showsup_ritual.go`, `chatprompt/showsup.go`, `daymem/repository.go`, `AGENTS.md`; tests beside them.

**Interfaces (produces):**

```go
func daymem.OfferMorning(ctx context.Context, chatID int64, from string) (Point, bool, error) // the newest fit point since from that was never offered; marks it, one winner
func daymem.ReturnMorning(ctx context.Context, chatID, id int64) error                        // un-marks it: the line was never sent
func chatprompt.RitualUserWithDay(user, mood, point string, said []string) string            // returns user unchanged when mood and point are empty
```

- Mood of the last closed day: morning and night lines, while Daily memory is on. The point: only the morning line, only with `RitualMemory`, from the last 3 days. The point is offered once, whether or not the line used it; a line given back before it was sent returns it.
- With a point, the request also holds the bot's own words since yesterday 04:00 (at most 10) with "do not ask or say this again", and "if it does not fit, write the plain line". First names only, never an `@`.

- [ ] **Step 1: Failing tests:** `TestRitualDayPoint` (used once over two mornings; an unfit point is never offered; a point of a forgotten person is not offered; a rate-limited send offers it again), `TestRitualMood` (night line has the mood and no point), `TestRitualUnchanged` (byte for byte with no mood and no point).
- [ ] **Step 2: Run, fail. Step 3: Implement. Step 4: Run, PASS. Step 5: Commit** `feat(chat): let the morning line pick up an earlier day`.

### Task 10: Group plans

**Files:** create `chat_plan_worker.go` and test; modify `chat_days_write.go`, `chat_followup_worker.go` (tick; `followupRun.room` becomes a shared function), `chatprompt/followup.go`, stats, `AGENTS.md`.

**Interfaces (produces):**

```go
func planBefore(date, clock string, made time.Time, loc *time.Location) (due time.Time, ok bool)
func planAfter(date string, loc *time.Location) time.Time // 11:00 the next day
func chatRoomLines(ctx context.Context, client *redis.Client, chatID, threadID, skipMsg, authorID int64, loc *time.Location) []chatprompt.RoomLine
func chatprompt.PlanDynamic(c Chat, before bool) string
func chatprompt.PlanUser(what, when, today string, room []RoomLine) string // may be answered with [SILENCE]
func runPlanCycle(ctx context.Context, b *gotgbot.Bot) int
```

- `planBefore`: with no time 11:00 that day; with a time three hours before it, and 19:00 the evening before when that is outside 10:00 to 21:00. `ok` is false when `made` is less than 6 hours before `due`.
- **From the writer** (only with `PlansEnabled`, after a won write): the answer is the whole list. A plan needs 2 different source authors (an open plan keeps its own), a date from today to 60 days ahead, text of 3 to 120 characters that passes `dayAcceptPoint` and mentions no member's name. At most 5. Its topic is that of its first line. A changed date or time sets `Next` and `DueAt` anew; an unchanged plan keeps them.
- **Delivery** as a follow-up, without a member: switches read fresh (`chatDaysOn` and `PlansEnabled`), no Staff Group, `presenceHushed`, 09:00 to 21:00, the shared gate `followupGateScript` with the same two keys, breaker, budgets `plan:b` (4 an hour per group, 60 in all), the room (last 16 lines of the topic and own words of it, only with the Message log on), one conversation-model call, `chatFilterReplyMax`, `Take`, send to the topic with no reply target and no sound, then `chatRecordBotTurn`, `chatRememberLine` and `chatKeepOwnWord`.
- `before` later than its moment by over an hour is skipped to `after`; `after` more than 2 days late is dropped. Silence moves on or deletes the same way and gives the gap back. A rate limit puts the row back; an unknown answer never sends twice. A closed topic drops the plan.

- [ ] **Step 1: Failing tests:** `TestPlanBefore` (18:00 → 15:00; 09:00 → 19:00 the evening before; 00:30 → 19:00 the evening before; 12:00 → the evening before; no time → 11:00; made 5 hours before → none), `TestPlansFromWriter` (one author: none; moved; cancelled; a name in it; the sixth), `TestPlanLines` (before and after once each on two replicas; an hour late skipped; silence; `/quiet`; shared day cap with follow-ups; own words in the room; deleted topic), `TestPlanLogsCarryIDsOnly`.
- [ ] **Step 2: Run, fail. Step 3: Implement. Step 4: Run, PASS,** with every `TestFollowup*`. **Step 5: Commit** `feat(chat): follow the group's plans`.

### Task 11: Months

**Files:** modify `daymem/repository.go`, `chat_days_cycle.go`, `chat_days_write.go`, `AGENTS.md`; tests beside them.

**Interfaces (produces):**

```go
func daymem.MonthDue(ctx context.Context, chatID int64, before string) (month string, days []Day, err error) // the oldest calendar month whose every stored day is before that date
func daymem.StoreMonth(ctx context.Context, chatID int64, month string, dayIDs []int64, points []Point) (bool, error) // the month in, the days out, one transaction; false when any of the days changed
```

- Once a day per group, after closing: `before` is today minus 90 days, and the month's last calendar day must be before it too. The input is the month's points as note items under their dates, so links are carried over. Up to 15 points. A month with no points makes no call. A failed call leaves the days and is tried the next day.

- [ ] **Step 1: Failing tests:** `TestMonthFold` (days gone only after the month is stored; a point of 1 December is not folded before 1 April; links kept, so `/forgetme` removes the month's point; a day deleted during the call: nothing stored; one winner), `TestMonthInReply` (found by "in September" and by a rare word, never in the 7-day view).
- [ ] **Step 2: Run, fail. Step 3: Implement. Step 4: Run, PASS. Step 5: Commit** `feat(chat): fold old days into months`.

### Task 12: End to end, privacy and documents

**Files:** create `phase61_e2e_test.go`, `days_safety_test.go`; modify help texts, `xenopersona/factsheet.go`, `docs/` (chat and presence pages, `uk/features.md`, `live-checks.md` in both languages, `architecture/decisions.md`), `AGENTS.md`.

- [ ] **Step 1:** `TestPhase61EndToEnd` with Telegram, the clock and the provider faked: the owner turns Daily memory, Group plans and the morning option on with drawn buttons; a day of messages passes; the cycle closes it; a member asks "що було вчора?" and the request holds the day; the morning line gets a point; the plan's two lines are posted; a month passes and folds; `/forgetme` leaves nothing about that member anywhere.
- [ ] **Step 2:** `TestDaysLogsCarryIDsOnly` (a debug hook over every failure path of Tasks 3 to 11, with sentinels in names, messages, points, mood, plans, errors) and `TestDaysRequestsAreMinimal` (the bodies of the notes, close, month, plan, morning and reply requests hold no user ID, username, chat ID or key).
- [ ] **Step 3:** Help, fact sheet, docs and P61-01 to P61-15 in `decisions.md`; one short Phase 61 block in `AGENTS.md`; two live checks: ask about yesterday, press "Don't write about me".
- [ ] **Step 4:** `make lint`, `make check-translations`, `make check-docs`, `make test`. Expected: all pass, no unexpected skip.
- [ ] **Step 5: Commit** `test(chat): prove daily memory end to end` and `docs: describe daily memory`, push, wait for CI on [the pull request](https://github.com/uasneppy/Xenobot-72/pull/80), and update its title and text from "design" to what it now holds.

## Not proven by these tests

- How well the days read. The owner runs `go run ./scripts/aieval chat` with their keys (decision P55-01) and looks at a few days of a live group.
- Telegram behaviour that a fake cannot show: the two live checks of Task 12.
