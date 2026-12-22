# Phase 56: Better Conversations Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The companion finds the right old messages, can be pulled out of a loop, asks follow-ups that fit the moment, and learns group slang only with an admin's approval.

**Architecture:** Each item changes one existing lane. Nothing adds a provider, a permission or a worker.

**Tech Stack:** Go 1.26, gotgbot v2, GORM/PostgreSQL (SQLite in tests), go-redis (miniredis in tests).

**Spec:** `docs/superpowers/specs/2026-12-21-phases-51-56-moderation-and-companion-design.md`, section "Phase 56", "Shared rules" and "Testing".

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

- A prompt change is scored with `scripts/aieval chat` when the owner's keys are available; without them the PR says the table is missing.
- **Messages only one person sees (56.5) are not built in this phase.** They wait for the live test of Phase 54, Task 6.

## Review Focus

- "Дякую, добре" pulls in no old message; a rare name in another case ending does.
- `/reboot` by a member who is no admin, and in a topic where the bot never spoke.
- A follow-up whose topic log was turned off between the claim and the call works as today.
- A slang proposal that repeats an existing lorebook title or a refused term is not offered again.
- Two admins press Add on the same proposal: one entry.

---

### Task 1: Recall by words as well as meaning

**Files:** create `xenobot/utils/wordrank/` (standard library only) with tests; modify `chat_recall_query.go`, `AGENTS.md`.

```go
package wordrank
func Tokens(s string) []string // lower case, letters and digits, at least 3 runes, a short stem: words over 5 runes keep the first max(5, len-3)
type Hit struct{ Index int; Score float64; Rare bool }
func Rank(query string, docs []string) []Hit // BM25 over docs, highest first; Rare: a shared token found in at most max(2, 2%) of docs
```

- Over the already loaded candidates: the meaning ranking (cosine, today's 0.55 floor) and the word ranking are merged by reciprocal rank (k = 60); the best 3 are kept, in time order. A chunk that only words found needs `Rare`. With no embedding (a failure, a budget) word search alone answers. Knowledge chunks merge the same way with their own limit of 2.
- [ ] Tests first: Ukrainian and English endings, small talk finds nothing, a phone-like number, an embed failure, today's result unchanged when words add nothing, 2,000 chunks under 50 ms. Commit: `feat(chat): find old messages by words as well as meaning`.

### Task 2: `/reboot`

- `helpers.WrapCommand`, `Disableable`, live admin check with the anonymous proof as `/judge`, conversations on. Stores `xenobot:chat:{<chat>}:reboot:<thread>` = the command's message ID with the transcript's expiry, renewed with it. `chatReadHistoryDetailedThread` leaves out bot turns up to that ID, for replies and chime-ins, and a quote of such a turn stays allowed when the member replies to it. Members' lines, notes, lore and summaries stay. One short line in character from a fixed list per language, no provider call, remembered as the bot's own turn.
- [ ] Tests: both topics apart, after expiry, conversations off, the note deleted by "Commands" cleaning, `/aiforget` unaffected. Commit: `feat(chat): add /reboot to break a reply loop`.

### Task 3: Follow-ups that read the room

- With the Message log on, the follow-up request also holds the last 16 lines of its topic (`chatLogRecentThread`, the plan's own author included), framed as members' conversation, and may answer `[SILENCE]`. The instruction says when: already discussed, cancelled, or a serious topic now. Silence drops the row, counts as silent in the stats, and gives the group's quiet period back. A failed log read is today's request. With the log off the request is byte for byte today's.
- [ ] Tests first, including forget markers on lines and `lexguard`. Commit: `feat(chat): let follow-ups read the room`.

### Task 4: Group slang

**Files:** `migrations/20261228120000_add_slang_proposals.sql` (`chat_slang_proposals`: `id`, `chat_id`, `term`, `meaning`, `state` `new` or `never`, `created_at`, unique (`chat_id`, folded term); `chat_presence.slang_enabled`), models, `xenobot/db/slang/`, `chatprompt/lore.go`, `chat_lore.go`, the Lorebook and Remembers settings pages, locales, docs, tests, `AGENTS.md`.

- With the switch on, a lore run may add `"slang":[{"term","meaning"}]`, at most 3; with it off the prompt and the accepted answer are byte for byte today's. Term 2 to 40 runes, meaning 5 to 160. Filters as for lore: no member names, links, `@names`, long digits, `lexguard`; not an existing lorebook title or key, not a `never`. At most 20 waiting, a full list takes no more. Proposals reach no prompt.
- Lorebook page: a row **Suggested words (N)** opens a list with **Add**, **Edit** (the page's two-step typed add, prefilled title) and **Never** per item. Add creates an ordinary entry through `lorebook.Add` and deletes the proposal in one transaction, so two presses make one entry; a full lorebook says so and keeps the proposal.
- Remembers page: the switch **Group slang**, needs Lore on (and what Lore needs), Off deletes waiting proposals and keeps `never`. Backup carries the switch only; reset deletes the rows; lore Clear leaves entries alone.
- [ ] Tests first, page families, disclosure text in 8 languages. Commit: `feat(chat): suggest group slang for admins to approve`.

### Task 5: End to end and finish

- [ ] `TestPhase56EndToEnd`: a reply that finds a chunk by a name after the embed call fails; `/reboot` then a request without the bot's old lines; a silent follow-up; a proposed word added by an admin and used in the next reply.
- [ ] Help, fact sheet, docs, one AGENTS.md bullet, checks clean. Commit.
