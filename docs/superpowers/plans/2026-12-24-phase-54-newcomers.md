# Phase 54: Newcomers Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Stricter, opt-in rules for people who just joined, for repeated messages and for reaction spam, that never touch members who were there before.

**Architecture:** One table says who is still a newcomer; a missing row means trusted. Content rules, the repeat counter and the reaction counter read it through one lookup that fails toward trust.

**Tech Stack:** Go 1.26, gotgbot v2, GORM/PostgreSQL (SQLite in tests), go-redis (miniredis in tests).

**Spec:** `docs/superpowers/specs/2026-12-21-phases-51-56-moderation-and-companion-design.md`, section "Phase 54", "Shared rules" and "Testing".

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

- Nothing here acts in a Staff Group, and its settings are hidden there.
- **Join screening and the newcomer tag are not built in this phase.** They need a live test first (P54-01); Task 6 builds only the test program.

## Review Focus

- Turning a rule on in a group of 5,000 affects nobody who is already there.
- A failed read of the newcomer row or of approvals never deletes anything.
- An album or an edit counts once toward clean messages and once toward repeats.
- Two replicas and a redelivered update do not count one message twice.
- A copypasta joke with the rule Off costs no Redis call.

---

### Task 1: Storage and trust

**Files:** Create `migrations/20261224120000_add_newcomers.sql`, `xenobot/db/models/newcomer.go`, `xenobot/db/newcomers/` (repository, tests, testmain), a migration test, `xenobot/modules/newcomers.go`, `newcomers_test.go`; modify the join path (`greetings.go`), `chat_forget.go` or the leave path, approvals command, staff sweep upkeep, migration rekey, backup (new module `newcomers`), harness lists, `Makefile`, `AGENTS.md`.

**Schema:** `chat_newcomers` PK (`chat_id`, `user_id`), `joined_at`, `clean_messages`, `last_message_id`, `wrote` bool, `trusted_at` NULL. `chat_newcomer_settings` PK `chat_id`: booleans `no_links`, `no_forwards`, `no_media`, `no_mentions`, `ai_only_risky`, `reaction_guard`; `repeat_action` smallint 0 to 2 (Off, Delete, Delete and mute); `updated_by`, `updated_at`; CHECK on the range.

**Interfaces — Produces:**

```go
package newcomers
type Settings struct{ NoLinks, NoForwards, NoMedia, NoMentions, AIOnlyRisky, ReactionGuard bool; RepeatAction int }
func (s Settings) NeedsRows() bool // any rule that asks who is new
func Get(ctx, chatID int64) (Settings, error); func GetFresh(ctx, chatID int64) (Settings, error) // skipLocal key
func Set(ctx, chatID, by int64, change func(*Settings)) (Settings, error) // locked read-modify-write; when NeedsRows turns false, the chat's rows go in the same transaction
func Joined(ctx, chatID, userID int64, at time.Time) error // a rejoin starts over
func CountClean(ctx, chatID, userID, messageID int64, now time.Time) error // idempotent per message; sets trusted_at at 24 h and 5
func Trust(ctx, chatID, userID int64, now time.Time) error; func Delete(ctx, chatID, userID int64) error
func State(ctx, chatID, userID int64) (isNew, wrote bool, err error) // no row, trusted, or older than 30 days: not new

package modules
func newcomerState(ctx context.Context, chatID, userID int64) (isNew, wrote bool) // an error is not new, one gated Warn
```

- [ ] Tests first: every rule of the interface; a join seen by both the `chat_member` update and the service message; bots never; `/approve` trusts at once; leaving deletes; turning the last rule off deletes all rows; the hourly upkeep drops rows 30 days after trust or join; a moderated message (`updateModerated`, or removed later by the AI filter) never counts as clean.
- [ ] Clean messages are counted by the message log's watcher position (after every filter), at most one write per member per message and none for a trusted member. No new handler group.
- [ ] Commit: `feat(newcomers): remember who just joined`.

### Task 2: What newcomers cannot post

- One function `newcomerRuleHit(msg, view, settings) string` (pure): links (URL and text-link entities, `t.me` and domains in text), forwards and external quotes, media (photo, video, animation, document, audio, voice, video note, sticker), mentions of outsiders (an `@name` or text mention of somebody the users table does not know as a member seen in this chat, or a channel or bot name; an unknown answer is not a hit). It runs in the blacklist watcher's group right after the blacklist, new messages and edits, after the exemptions admins, approved, anonymous admins, linked channel, bots.
- A hit deletes the message (its whole album), records `delete` with source `newcomer` and actor kind `rule`, posts to the automatic log, and sends one notice per member per 5 minutes in the group's language, scheduled as `bot:punish_auto`. Never a warn, mute, kick or ban; it takes no punishment claim.
- [ ] Tests: each kind by a newcomer, a trusted member and a member without a row; edits; albums; no delete right; no Redis (notice limited by an in-process map, still deleted); the rule name in the log, `/history` and `/why`.
- [ ] Commit: `feat(newcomers): limit what new members can post`.

### Task 3: AI only for newcomers and risky messages

- `ai_only_risky`: the AI filter skips a message unless the sender is new or it has a link, a forward or an external quote. Off is today's behaviour. `aispamWillJudge` learns the message, so the raid text check still judges what the filter skips and no message is paid for twice. Phase 52 pictures: "recent joiner" becomes "joined in the last 24 hours or still new".
- [ ] Tests with provider call counts for: new plain, trusted plain, trusted link, trusted quote, edit into a link, a failed newcomer read (judged). Commit: `feat(aispam): check only newcomers and risky messages when asked`.

### Task 4: Repeated messages

- `repeat_action` over the Phase 53 fingerprint (at least 20 characters). Redis `xenobot:mod:rep:{<chat>}:<fingerprint>` holds message ID, user ID and time for 10 minutes, one Lua script adds idempotently per message or album and returns the copies. Trigger: 3 by one member, or 3 different members. Runs after the newcomer rules, same exemptions, not for commands or edits.
- On a trigger all known copies are deleted in one call; later copies within the window go at once. Action 2 also mutes for one hour: the repeating member, or, when several accounts posted it, only those who are new. Mutes go through `applyTimedPunishment` and the Phase 52 claim; records use source `repeat`; one group notice per trigger.
- Across groups: for a chat linked to a Staff Group, the same member and fingerprint in 3 linked groups within 10 minutes sends one alert to the Staff Group (`SET NX`, an hour), naming member, groups and the count, never the text's links as links. It acts on nothing and needs no setting in the groups beyond the rule being on in each.
- [ ] Tests: both triggers, two replicas, redelivery, an album, admins, no Redis (rule inert), established members not muted in the several-accounts case, the alert once. Commit: `feat(moderation): catch the same message posted again and again`.

### Task 5: Reaction spam

- `reaction_guard`: in `handleReaction`, before every presence feature, count different messages a member reacted to in an hour (`xenobot:mod:react:{<chat>}:<user>`, a set, one hour). At 20 by a member who is new and has not written: remove all their reactions (`DeleteAllMessageReactions` through the lockdown-style pacer with its own keys, only with the delete right), record `delete` with source `reaction`, post to the automatic log with a **Ban** button (Phase 53's callback and rights), and skip presence features for the rest of that hour. Anonymous reactions and reactions by bots are ignored.
- [ ] Tests: 19 and 20; a member who wrote; trusted; no right (log only); presence features not reached; no goroutine. Commit: `feat(moderation): stop reaction spam from new accounts`.

### Task 6: Settings page, live-test program, end to end

- Private page **Newcomers**, OffMain, opened from a row of the Requirements page, hidden in Staff Groups; right to change `settingsRightRestrict`. Rows: the four rules as a grid, AI only when risky (needs the AI filter configured), repeats as a cycle with the recommendation Delete, reactions; the body says existing members are never affected. All setting families AGENTS.md asks for.
- `scripts/livetest/`: a stand-alone program for a throwaway bot and group (token from the environment, no database), with a README in English and Ukrainian. Commands: `join` (receives `chat_join_request` with a `query_id`, answers with a web app and with approve, decline and queue, prints timings), `tag` (sets, reads back and clears a member tag, and what happens to one an admin set), `ephemeral` (sends, edits and deletes a message only one member sees, as a reply to a command and to a button, with the reader online and offline). It prints what Telegram answered and asks the person what they saw. It never runs in CI.
- [ ] `TestPhase54EndToEnd`, backup round trip, help texts in 8 languages, docs, one AGENTS.md bullet, checks clean. Commits.
