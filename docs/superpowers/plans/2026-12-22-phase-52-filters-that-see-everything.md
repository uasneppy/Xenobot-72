# Phase 52: Filters That See Everything Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The blacklist and the AI spam filter see quotes from other chats, polls, link targets, edits, disguised letters, new members' pictures and whole albums, and punish one message once.

**Architecture:** One pure `moderationView` feeds both watchers. Small Redis helpers hold the per-message claim, the judged-view hash and the album state. A leaf package folds look-alike letters. Pictures reuse the raid image pool.

**Tech Stack:** Go 1.26, gotgbot v2, GORM/PostgreSQL (SQLite in tests), go-redis (miniredis in tests), golang.org/x/text (already a dependency).

**Spec:** `docs/superpowers/specs/2026-12-21-phases-51-56-moderation-and-companion-design.md`, sections "Phase 52", "53.4", "Shared rules" and "Testing".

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

## Review Focus

- An edit of an old message older than 47 h does nothing.
- An edit that only adds a link preview costs no provider call.
- A photo whose caption holds "casino❤️" with an emoji selector is not "disguised".
- An album item that arrives after the album was condemned is deleted and punishes nobody again.
- A picture sent by an admin, an approved member or a member who joined last week is never sent to the provider because of the new switch.

---

### Task 1: One view of a message

**Files:**
- Modify: `xenobot/modules/moderation_input.go`, `blacklists.go` (watcher and its `NewMessage` filter), `aispam.go`, `aispam_jev.go`
- Test: `xenobot/modules/moderation_input_test.go`, `xenobot/modules/moderation_view_test.go`

**Interfaces — Produces:**

```go
type moderationView struct {
	Own            string // buildModerationMatchText(msg), then the poll question and options, one per line
	QuotedExternal string // msg.Quote.Text and link targets of its entities, then the origin chat's title; only with msg.ExternalReply
}
func moderationViewOf(msg *gotgbot.Message) moderationView // nil-safe
func (v moderationView) MatchText() string                 // Own and QuotedExternal joined by "\n", empty parts left out
func (v moderationView) Hash() string                      // 16 hex of a SHA-256 over both parts, length-prefixed
```

- [ ] Tests first. `TestModerationViewOf`: plain text; caption with a text link; poll question and options; a quote with `ExternalReply` (origin channel, chat and hidden user, the last with no title); a quote **without** `ExternalReply` gives an empty `QuotedExternal`; `Hash` differs when text moves between the two parts.
- [ ] Through the dispatcher (`blacklist` toolkit in the existing blacklist tests): a blocked word inside an external quote, an external chat title and a poll option each delete the message; the same word in a same-group quote does nothing.
- [ ] AI request (httptest stand-in used by the existing aispam tests): a plain text sends today's body byte for byte; an external quote adds `message.quoted_external` (`omitempty`, truncated like `text`); a poll's question and options are its `text`; a message with an external quote and no own text is judged.
- [ ] Implement. `filters.go` keeps `buildModerationMatchText`. `aispamMessageText` stays the source of the member's own text, with the poll added. Link domains of the quote join `link_domains`. The blacklist handler's filter also accepts polls and external quotes. The question's code-owned instruction text says `quoted_external` is text quoted from another chat, only when the field is present.
- [ ] Run `go test -tags testtools -race -count=1 -run 'Moderation|Blacklist|AISpam|LegacyFilter' ./xenobot/modules`; expected PASS. Commit: `feat(moderation): judge external quotes and polls`.

### Task 2: Edited messages and one punishment per message

**Files:**
- Create: `xenobot/modules/moderation_once.go`, `xenobot/modules/moderation_once_test.go`
- Modify: `blacklists.go`, `aispam.go`, `staff_forwardblock_watch.go`, `AGENTS.md` (Handlers, Data, the statement that edits are seen by locks only)

**Interfaces — Produces:**

```go
// moderationItem is "m:<message id>", or "g:<media group id>" for an album (raidAIItemKey).
func modClaimPunish(chatID int64, item string, edited bool) bool // xenobot:mod:done:{<chat>}:<item>, SET NX, 48 h
func modViewSeen(chatID, msgID int64, hash string) bool          // xenobot:mod:view:{<chat>}:<msg>, 48 h; stores hash; true when the same hash was stored
func modViewForget(chatID, msgID int64)
func modIsEdit(ctx *ext.Context) bool                            // ctx.Update.EditedMessage != nil
```

`modClaimPunish` with no Redis client or a Redis error returns `!edited`. `modViewSeen` returns false then.

- [ ] Tests first, through the real dispatcher with miniredis:
  - a message edited into a blocked word is deleted and punished once; a second edit of it is deleted and not punished;
  - a forward matching the forward blocklist (mute) and the blacklist (ban) is muted once and not banned; a forward blocklist with action `none` leaves the blacklist's punishment in place;
  - an AI delete does not take the claim;
  - no Redis: a new message is punished, an edited one only deleted;
  - an edit whose `Date` is over 47 h (`deletionDropAge`) old is ignored by both watchers;
  - AI: a new message then an edit with the same view makes one provider call; a changed view makes two; a failed check forgets the hash, so the next edit is judged; the sender's hourly count does not grow on an edit;
  - admins, approved members, anonymous admins and the linked channel stay exempt on edits; antiflood and `/filter` ignore edits.
- [ ] Implement: `SetAllowEdited(true)` on both handlers; pass the chat explicitly to `chat_status` predicates (their context lookup reads only new messages, see the locks watchers). The claim is taken right before warn, or right before `escalate`, after every other check, so a lost claim counts no offence. The hash is stored at enqueue and forgotten when the check fails or is shed.
- [ ] Run the focused tests and `go test -tags testtools -race -count=1 -run 'Legacy|Locks|ForwardBlock|Escalation' ./xenobot/modules`; PASS. Commit: `feat(moderation): check edited messages and punish one message once`.

### Task 3: Look-alike letters

**Files:**
- Create: `xenobot/utils/lookalike/lookalike.go`, `lookalike_test.go`; `migrations/20261222120000_add_filter_options.sql`; `xenobot/db/models/filter_options.go`; `xenobot/db/filteropts/repository.go`, `repository_test.go`, `testmain_test.go`; `xenobot/db/migrations/filter_options_migration_test.go`
- Modify: `blacklists.go`, `settings_blacklist.go`, `settings_list.go` only if the table needs a hook, `xenobot/db/cache/local.go` (`skipLocal`), `xenobot/db/backup/{types,backup}.go`, `xenobot/modules/test_harness_test.go`, `xenobot/db/backup/testmain_test.go`, `Makefile` (PostgreSQL list), 8 locale files, `xenobot/i18n/settings_locale_test.go`, `AGENTS.md`

**Interfaces — Produces:**

```go
package lookalike // standard library and golang.org/x/text only
type Folded struct{ /* text, disguised word spans */ }
func Fold(s string) Folded
func (f Folded) Text() string
func (f Folded) HasDisguise() bool
func (f Folded) Contains(pattern string) bool // pattern already folded; true only for an occurrence overlapping a disguised word

package filteropts
type Options struct{ CatchDisguised bool } // zero value for a chat with no row
func Get(ctx context.Context, chatID int64) (Options, error)      // cached, key prefix "filter_options", in skipLocal
func GetFresh(ctx context.Context, chatID int64) (Options, error)
func SetCatchDisguised(ctx context.Context, chatID int64, on bool, by int64) error
```

The migration creates `chat_filter_options (chat_id BIGINT PRIMARY KEY, catch_disguised BOOLEAN NOT NULL DEFAULT FALSE, updated_by, updated_at)` and adds `ai_spam_settings.delete_images BOOLEAN NOT NULL DEFAULT FALSE` (used by Task 5).

Fold: NFKC, lower case, drop invisible characters (format, default-ignorable, soft hyphen), map Latin, Cyrillic and Greek look-alikes to one letter. A word is a run of letters, marks, digits and invisible characters. It is disguised when its letters come from two of the three alphabets, when an invisible character stands between two letters, or when NFKC changed one of its letters to another base letter (full-width, mathematical bold). Accented letters are not a disguise.

- [ ] Tests first. `TestFold`: "cаsino" with a Cyrillic а matches "casino"; zero-width inside the word matches; full-width and mathematical letters match; pure Cyrillic "сор" does not match Latin "cop"; "casino❤️" and "é" are not disguised; Hindi and Persian joiners do not crash; `Contains` skips an undisguised occurrence and finds a later disguised one; empty pattern is false.
- [ ] Watcher: with the switch off nothing changes; on, "cаsino" is deleted and punished with the stored word's own action and the notice names the stored word; a plain match still wins first; an unreadable option means off with one Warn line.
- [ ] Repository, migration (SQL statements test plus a PostgreSQL default test added to the Makefile list) and backup: the blacklists module carries `catch_disguised` (`omitempty`), import replaces it, reset deletes the row.
- [ ] Page: a full-width toggle **Catch disguised words** on the Blacklist page, drawn for an empty list too, right `settingsRightRestrictBotRestrict` like the page's other writes, written only through `applyCatchDisguised(ctx, chatID, on, by)`. Follow AGENTS.md for a setting without a command (drift, authority, callback bytes, page fits every locale, codes test).
- [ ] Run focused tests plus `make check-translations`; PASS. Commit: `feat(blacklist): catch words written with look-alike letters`.

### Task 4: Albums

**Files:**
- Create: `xenobot/modules/moderation_album.go`, `xenobot/modules/moderation_album_test.go`
- Modify: `lockdown.go` (register the collector in `raidFloodGroup`, after the flood watcher), `blacklists.go`, `locks.go`, `antiflood.go`, `staff_forwardblock_watch.go`, `aispam.go`, `reports.go` (the Delete button and the replied message's album), `AGENTS.md`

**Interfaces — Produces:**

```go
// key xenobot:mod:album:{<chat>}:<group>, 10 min; IDs and the condemned mark live in one hash or set changed by Lua,
// so an item is either in the list the condemner reads or sees the mark.
func (m moduleStruct) albumCollector(b *gotgbot.Bot, ctx *ext.Context) error // always ext.ContinueGroups
func modAlbumCondemn(chatID int64, group string) (ids []int64, first bool)   // first: this call set the mark
func modDeleteItem(b *gotgbot.Bot, msg *gotgbot.Message) (first bool, err error)
```

`modDeleteItem` on a message with no `MediaGroupId`, without Redis or on a Redis error makes exactly today's `deleteMessage` call through the site's current helper and returns `first` true. For an album it condemns it and deletes all known IDs, its own included, with one `deleteMessages`.

- [ ] Tests first: a caption with a blocked word on item 3 of 5 deletes all five known items in one call and punishes once; an item arriving afterwards is deleted by the collector, marks the update as moderated and punishes nobody; two items condemned at the same time (goroutines with `-race`) give `first` true once; two albums and two chats do not mix; a lock hit, a forward blocklist hit, an AI verdict and the report card's Delete each remove the whole album; no Redis deletes the one item as today; the raid flood counter still counts the album once.
- [ ] One album is one record: sites that write a Phase 51 record for a deletion alone write it only when `first` is true.
- [ ] `chatMarkModerated` and `chatForgetModerated` run for every deleted ID where the site runs them today.
- [ ] Run focused tests and the `Legacy` goldens; PASS. Commit: `feat(moderation): remove an album as one message`.

### Task 5: Pictures and the AI spam page

**Files:**
- Create: `xenobot/modules/settings_aispam.go`, `settings_aispam_test.go`, `xenobot/modules/aispam_pictures_test.go`
- Modify: `xenobot/db/models/aispam.go`, `xenobot/db/aispam/repository.go`, `raid_ai.go`, `raid_ai_image.go`, `raid_join.go`, `settings_switches.go`, 8 locale files, `xenobot/i18n/settings_locale_test.go`, `AGENTS.md`

**Interfaces — Produces:**

```go
package aispam
type Settings struct{ Enabled, DeleteImages bool }
func LoadSettings(ctx context.Context, chatID int64) (Settings, error)      // same cache key as IsAISpamEnabled
func SetDeleteImages(ctx context.Context, chatID int64, on bool) error

package modules
const aispamPictureBar = 0.90
func aispamPicturesOn(ctx context.Context, chatID int64) bool // filter on, switch on, raidAIImageConfigured(); an error is false
func applyAISpamPictures(ctx context.Context, chatID int64, on bool) aispamApplyResult
const settingsPageAISpam // key free among settingsPages, OffMain, PrivateOnly
```

- [ ] Tests first:
  - the watcher queues a new member's photo when only the picture switch is on, when only the raid trigger is on, and once when both are; neither: nothing;
  - with only the picture switch on, a verdict never counts toward a lockdown, and the join list is written although every raid trigger is off, without starting any trigger;
  - a probability of 0.89 is kept, 0.90 deleted; a group image bar of 0.95 raises the bar to 0.95; a cached verdict deletes too;
  - admin, approved, established members and edits are never sent;
  - a deleted picture leaves the same trail as a deleted text: the Phase 51 record (rule and action as in `processAISpam`), log channel entry, AI spam notice when on, `chatMarkModerated` and `chatForgetModerated`, the whole album.
- [ ] Page **AI spam**: opened by a full-width row on the Switches page (in a group menu it draws the private-only note), not on Main. It shows the filter's state, the toggle **Delete spam pictures** and the notice switch (the existing `aispam` event Silent flag through `applyEventSilent`), and a line saying new members' pictures are sent to the image provider. Turning pictures on without a configured image provider is refused with an alert; Off always works. Rights as the `/aispam` switch. Drift, authority, forged, callback bytes and fits-every-locale tests as AGENTS.md asks.
- [ ] The image job carries `countRaid` and `deletePicture` and the member; one request serves both. The deletion uses `raidAIContext()` for waiting and nothing new at shutdown.
- [ ] Run focused tests and `make check-translations`; PASS. Commit: `feat(aispam): delete new members' spam pictures`.

### Task 6: End to end and help

**Files:**
- Create: `xenobot/modules/phase52_e2e_test.go`
- Modify: help texts of Blacklists and AI spam in 8 locales, generated docs, `AGENTS.md` (Testing: one short Phase 52 bullet)

- [ ] `TestPhase52EndToEnd` through the real dispatcher with Telegram and the provider faked: the owner turns on Catch disguised words and Delete spam pictures with drawn buttons; then the matrix, one row per case, for the blacklist and the AI filter: new, edited, edited with no change, album, external quote, admin, approved member, channel, Redis down, two replicas (two dispatchers, one Redis and database: one punishment).
- [ ] The help texts say that edits, quotes from other chats and albums are checked, name both new switches, and say where pictures go. `TestHelpPagesFitOneMessage` passes.
- [ ] Run `make generate-docs`, `make check-docs`, `make check-translations`, `make lint`; all clean. Commit: `test: cover phase 52 end to end` (help and docs in their own `feat:` or `docs:` commit).
