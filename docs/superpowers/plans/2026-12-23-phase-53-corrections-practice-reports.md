# Phase 53: Corrections, Practice and Reports Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Admins can correct the AI spam filter, try it without risk, and handle reports from one card; the developer can measure the filter before changing its cutoffs.

**Architecture:** Evidence and marks hang off the Phase 51 record. Every correction goes through one function guarded by one conditional update. Practice is a third state of the filter that shares its pipeline and differs only in the last step. Reports get their own two tables with a fallback to today's card.

**Tech Stack:** Go 1.26, gotgbot v2, GORM/PostgreSQL (SQLite in tests), go-redis (miniredis in tests).

**Spec:** `docs/superpowers/specs/2026-12-21-phases-51-56-moderation-and-companion-design.md`, sections "Phase 53", "Shared rules" and "Testing".

## Global Constraints

- Read the parts of `AGENTS.md` that your files touch (grep it; it is 8,800 lines) and follow them. Update it in the same commit when a rule changes; keep additions short.
- No new Go dependency, shutdown drain, handler group or `main.go` change.
- Never edit an applied migration. Each new migration file name sorts after every existing one.
- `TestLegacy*` goldens stay byte-identical: a plain new message (no album, quote, poll) in a group that changes no setting causes today's requests.
- Watchers return `ext.ContinueGroups` on every path that does today.
- New messages without Redis are punished as today; everything new in this phase deletes at most without Redis.
- Log lines carry IDs and error classes, never message text, names or matched words beyond what is logged today.
- Replies are HTML; every spliced value is `html.EscapeString`-ed. New texts exist in all 8 locale files (en, es, fr, hi, id, pt, ru, uk); `uk` and `en` follow `docs/src/content/docs/contributing/locale-style.md`.
- Tests: `-tags testtools -race -count=1`, no `t.Skip`, no `t.Parallel` in `xenobot/modules`, fresh chat and user IDs, rows removed in `t.Cleanup`. Keep `xenobot/modules` tests light.
- Commits: Conventional Commits, ending with the two attribution lines given in the dispatch. Never mention a model name.

- The report card changes on purpose: its new shape gets its own golden in the same commit. A press on a card posted before this phase keeps working.

## Review Focus

- Two admins press Not spam and Ban on one post at the same moment: one wins, the other is told who decided.
- A forwarded or replayed button pressed in another chat does nothing and reveals nothing.
- A message holding `</code>` or 1,000 emoji renders in the evidence block and fits the post.
- A `good` mark never lets the same member's other messages through.
- A practice verdict never deletes, warns, notifies the group or starts a lockdown that Off would not have started.

---

### Task 1: Storage

**Files:**
- Create: `migrations/20261223120000_add_corrections_and_reports.sql`, `xenobot/db/models/{mod_evidence,spam_mark,chat_report}.go`, `xenobot/db/modevidence/`, `xenobot/db/spammarks/`, `xenobot/db/reportcards/` (repository, tests, testmain each), a migration test
- Modify: `xenobot/db/models/aispam.go`, `xenobot/db/aispam/repository.go`, `xenobot/db/models/` and `xenobot/db/reports/` (ping threshold), `xenobot/db/modrecords/repository.go`, backup of the reports module, harness AutoMigrate lists, `Makefile`, `AGENTS.md`

**Schema** (no foreign keys):

| Table or column | Shape |
|---|---|
| `chat_mod_evidence` | `record_id` PK, `chat_id`, `text` (1,000 characters), `media_id` (image unique ID), `thread_id`, `labelled` bool, `label` (`good`, `bad` or empty), `language`, `expires_at`, `created_at` |
| `chat_spam_marks` | PK (`chat_id`, `fingerprint` CHAR(32)), `verdict` (`good`, `bad`), `marked_by`, `created_at` |
| `chat_reports` | `id`, `chat_id`, `message_id`, `target_id`, `card_message_id`, `state` (`open`, `closed`), `pinged_at`, `actions` text, `created_at`, `closed_at`; one open report per (`chat_id`, `message_id`) by a partial unique index |
| `chat_report_votes` | PK (`report_id`, `user_id`), `created_at` |
| `ai_spam_settings` | `practice`, `improve` booleans, default false |
| `report_chat_settings` | `ping_after` smallint, default 1, CHECK 1 to 5 |

**Interfaces — Produces:**

```go
package modrecords
func Correct(ctx context.Context, id, adminID int64, now time.Time) (won bool, rec *Record, err error) // conditional on corrected_at IS NULL

package modevidence
type Evidence struct{ RecordID, ChatID int64; Text, MediaID string; ThreadID int64; Labelled bool; Label, Language string; ExpiresAt time.Time }
func Put(ctx, Evidence) error; func Get(ctx, recordID int64) (*Evidence, error) // nil after expiry
func Label(ctx, recordID int64, label string, until time.Time) error // keeps the text to until and clears nothing that names a person
func DropLabelled(ctx, chatID int64) error; func DeleteExpired(ctx, now time.Time, limit int) (int64, error)
func ListLabelled(ctx, afterRecordID int64, limit int) ([]Evidence, error)

package spammarks
func Set(ctx, chatID int64, fingerprint, verdict string, by int64) error // newest verdict wins; keeps the newest 500 per chat
func Get(ctx, chatID int64, fingerprint string) (string, error)          // "" when none or older than 90 days
func DeleteOlderThan(ctx, cutoff time.Time, limit int) (int64, error)

package reportcards
func Open(ctx, chatID, messageID, targetID, reporterID int64) (r Report, votes int, created, voted bool, err error)
func SetCard(ctx, id, cardMessageID int64) error
func ClaimPing(ctx, id int64) (bool, error)
func AddAction(ctx, id int64, line string) (Report, error); func Close(ctx, id int64) (bool, error)
func GetByCard(ctx, chatID, cardMessageID int64) (*Report, error)

package aispam // Settings gains Practice, Improve
func SetMode(ctx, chatID int64, mode Mode) error // ModeOff, ModePractice, ModeOn; practice stores enabled=false, practice=true
func (s Settings) Mode() Mode                    // practice wins
func SetImprove(ctx, chatID int64, on bool) error
```

- [ ] Tests first for every function, including: concurrent `Correct`, `Open` and `ClaimPing` with one winner (PostgreSQL list), the 501st mark dropping the oldest, `IsAISpamEnabled` false in practice, evidence and marks and reports absent from backups, `ping_after` in the reports module of a backup (`omitempty`, sanitised to 1..5), reset clearing marks, evidence and reports of the chat with nothing touching `chat_mod_records`.
- [ ] Implement; the hourly staff sweep deletes expired evidence, marks over 90 days and closed reports over 90 days, in batches, beside the records' upkeep. `modrecords.Rekey`'s caller also re-keys the four tables.
- [ ] Commit: `feat(moderation): store evidence, spam marks and reports`.

### Task 2: Pinning and measuring the spam AI

**Files:** Modify `xenobot/config/config.go`, `sample.env`, deploy docs that list settings, `aispam_jev.go`; create `scripts/aieval/main.go`, `scripts/aieval/spam.go`, tests, `scripts/aieval/README.md`; `.gitignore` (`/aieval-data/`).

- `AISPAM_MODEL`: default `jev-latest`; 1 to 64 characters of `[A-Za-z0-9._-]`, an invalid value falls back with a warning. All TypeSafe calls use it.
- `go run ./scripts/aieval spam -in file.jsonl [-model name] [-yes]` reads lines `{"text","label":"spam|good","language"}`, prints how many requests it will make and stops unless `-yes`, asks the provider with the bot's own questions, and prints for cutoffs 0.30 to 0.95 in steps of 0.05: spam caught and good messages lost, in total and for `uk`, `ru`, `en`, `other`; a language with fewer than 20 examples is marked as too few. The key comes from the environment and appears in no output.
- The tool must not start the bot or connect to a database (`xenobot/config` and `xenobot/db` connect on import). Move the request, questions and parser it shares into a leaf package `xenobot/utils/jev` (standard library only, with a leaf test); `aispam_jev.go` keeps thin wrappers so existing tests stay valid.
- [ ] Tests first: config values; request body unchanged for the default; the tool against an `httptest` server: table values for a small fixture, refusal without `-yes`, a malformed line named by number, no key in the output, provider failures counted and left out of the rates.
- [ ] The cutoffs stay 0.80 and 0.90. Commit: `feat(aispam): choose the model version and measure cutoffs`.

### Task 3: Evidence, corrections and `/spam`

**Files:** Create `xenobot/modules/aispam_correct.go`, `aispam_fingerprint.go`, tests; modify `aispam.go`, the Phase 52 picture deletion, `moderation_log.go`, `moderation_history.go`, locales, docs, `AGENTS.md`.

**Interfaces — Produces:**

```go
func spamFingerprint(v moderationView) string // lookalike fold, collapsed white space, link targets; "" under 20 characters
func spamCorrect(b *gotgbot.Bot, press correctionPress, what string) // "good", "ban", "right", "repost"
```

- Order in the filter: eligibility and exemptions, then the mark, then the provider. `good` keeps the message with no call; `bad` deletes with no call and records like an AI deletion; an unreadable mark means ask the provider.
- The AI deletion stores evidence for its record (7 days) and its log post shows the text in `<code>` (cut to fit the post), with buttons **Not spam** and **Ban**. A picture shows "[photo]" and has no Repost. A post left out by the 10-a-minute cap can be corrected from `/history`.
- Callback `spam|v1`, fields `a` and `r` (record ID) only. The press is honoured in the group's current log channel on a post, or in the presser's private chat from `/history`. Order: strict parse, record fresh, place, live `getChatMember` of the presser in the record's chat with `can_restrict_members` or creator, `modrecords.Correct`, then the effect. The callback handler allows channel messages. Every refusal reads the same; a lost race says who decided.
- **Not spam**: corrected, `good` mark, buttons become **Repost**. **Repost** (once, by the same rights) posts "<name> wrote:" and the escaped text in the original topic with link previews off; the member's name is read live and is "a member" when unknown. **Ban** is a permanent ban by the presser through the manual ban's code path, refuses protected targets, and records it.
- `/history` shows **Not spam** for uncorrected AI deletions on the page.
- `/spam` in reply (admins with the restrict right by live check, anonymous proof as `/judge`, `Disableable`): deletes the message or its whole album, records `delete` with source `aispam` and the admin as actor, marks `bad` when long enough, answers nothing in the group beyond a refusal. It refuses admins, the bot and service accounts as targets.
- [ ] Tests first: each bullet through the dispatcher, the Review Focus races, and an IDs-only log test with a sentinel text and name.
- [ ] Commit: `feat(aispam): correct wrong deletions and mark spam by hand`.

### Task 4: Practice mode, the AI spam page and labelled text

**Files:** Modify `aispam.go`, `raid_ai.go`, `raid_ai_image.go`, `settings_aispam.go`, `settings_switches.go`, locales, docs, `AGENTS.md`; create `aispam_practice.go`, `aispam_export.go`, tests.

- `/aispam practice` beside `on` and `off`; the status names the mode. Practice needs a log channel with the automatic category on, for the command and the page alike, and says so otherwise.
- A practice hit deletes nothing: it stores a `delete` record with `Practice` true and evidence, and posts "Would have deleted" with **Right** and **Not spam**. Practice records never appear in `/history`, `/why` or counts of punishments. Room memory and the message log keep the message.
- A practice verdict reaches the raid counter only when `raidAIWatchText`'s own candidate rule accepted that message and its trigger is on; `aispamWillJudge` is true in practice so one request serves both. Pictures likewise.
- **Right** marks `bad` and **Not spam** marks `good`, both through `modrecords.Correct`.
- The page: Mode (Off, Practice, On), Delete spam pictures, the notice switch, the 7-day line (deleted, corrected, would have deleted), and **Help improve the spam filter**, whose press needs the live creator. Its text says: marked messages are kept 90 days without the sender, and the bot's developer can read them. Off deletes the kept text at once. The Switches page keeps its AI toggle as a row that opens this page and shows the mode; the old control code answers a stale press by redrawing.
- With the switch on, a decision (`good`, `right`, `ban`, `/spam`) labels its evidence `good` or `bad` and keeps it 90 days, with user IDs, `@names` and phone numbers removed from the text.
- `/exportspam` (developer team only, private chat only): sends the labelled texts of all groups as a `.jsonl` file in the format of Task 2, with no chat ID.
- [ ] Tests first for each bullet; the raid equality test runs the same burst in Off and Practice and compares the counter. Update the settings families AGENTS.md asks for.
- [ ] Commit: `feat(aispam): add practice mode and the AI spam page`.

### Task 5: Reports

**Files:** Create `xenobot/modules/report_card.go`, `report_card_test.go`; modify `reports.go`, `warns.go`/`mute.go` only to reuse their code paths, `settings_switches.go` or a small sub-page for the threshold, locales, docs, `AGENTS.md`.

- `/report` and `@admin` keep every refusal they have. Then: 3 reports per member per 10 minutes (Redis; without it no limit), over it the command message is deleted quietly when the bot can.
- First report of a message opens a card; a later reporter's vote raises "Reported by N people" on the card by an edit and sends nothing else; a repeat by the same member changes nothing. A closed report opens a new card.
- `ping_after` N, 1 to 5, set on the page and by `/reports ping <1-5>`. With 1 the card carries the mentions as today. With more, the card has none, and the vote that reaches N claims the ping and sends one short reply to the card with the mentions.
- Buttons: Mute (1 hour), Warn, Kick, Ban, Delete, History, Resolved, on the callback `report|v2` with `a` and `i` (report ID); the target comes from the row, and the press must be on that row's card. `report|v1` stays for old cards. Every press: live `getChatMember` of the presser and the right its command asks for. Mute and Warn use the code of `/tmute` and `/warn` with the reason "Reported message" (translated), no escalation ladder; they post no second group message besides what those commands post.
- Delete and Warn keep the other buttons, Mute, Kick, Ban and Resolved close the card. The card lists each action and who did it. Delete removes the whole album.
- History answers with an alert of at most 200 characters: counts of warns, mutes, kicks and bans in 90 days.
- When the tables cannot be written, today's `report|v1` card is posted with its mentions.
- [ ] Tests first for each bullet, two reporters at once (one card), a new golden for the card, `TestLegacyReports*` untouched except the card itself if one covers it.
- [ ] Commit: `feat(reports): one card per message with votes and more actions`.

### Task 6: End to end, help and docs

- [ ] `TestPhase53EndToEnd` through the real dispatcher: an AI deletion, Not spam, Repost, the same text again untouched; practice with Right and the next message still kept; `/spam` then the same text deleted with no provider call after switching On; three reporters with threshold 2; two replicas pressing at once.
- [ ] Privacy test: no member text, name or admin reaches a log line, `/why` or the export.
- [ ] Help texts of AI spam and Reports in 8 languages (what is stored, for how long, who can read it), generated docs, one Phase 53 bullet in AGENTS.md. `make check-docs`, `make check-translations`, `make lint` clean. Commit.
