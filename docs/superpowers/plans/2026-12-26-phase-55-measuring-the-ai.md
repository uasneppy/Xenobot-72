# Phase 55: Measuring the AI Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A prompt or model change can be scored before it ships, and each group's owner sees what the AI uses.

**Architecture:** A stand-alone tool drives the production prompt builders and provider clients over checked-in cases. In the bot, one function next to the provider calls counts every call into Prometheus and an in-memory tally flushed once a minute.

**Tech Stack:** Go 1.26, gotgbot v2, GORM/PostgreSQL (SQLite in tests), go-redis (miniredis in tests).

**Spec:** `docs/superpowers/specs/2026-12-21-phases-51-56-moderation-and-companion-design.md`, section "Phase 55", "Shared rules" and "Testing".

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

- `make test` and CI never call a provider; the tool's own tests use an `httptest` server.

## Review Focus

- A case file with one bad line fails before any money is spent, naming the line.
- The tool started without `-yes` makes no request.
- A provider outage in the middle of a run still prints the finished cases and a non-zero exit.
- Two flushes, a failed flush and a shutdown never count a call twice.
- No chat ID, name or text appears in a metric label or a log line.

---

### Task 1: The evaluation tool

**Files:** `scripts/aieval/{chat,cases,checks,judge,report}.go`, `scripts/aieval/testdata/`, `scripts/aieval/cases/*.jsonl`, `scripts/aieval/baseline.json` (created by the owner's first run, absent until then), README, tests.

- The builders the bot uses live partly in `xenobot/modules`, whose imports open a database. First find the smallest leaf the tool can import (`chatprompt`, `xenopersona`, `claude`, `gemini`, `featherless`, `lexguard` are leaves). Move the pure request assembly and the pure reply filters (`chatFilterReply` and what it needs) into a leaf package, with `xenobot/modules` calling it, so the tool tests what ships. `TestLegacyChatFilterOutputs` stays green.
- Case format, one JSON object a line: `id`, `lang`, `message`, optional `history`, `quote`, `lore`, `notes`, `trusted`, `tags`, and `expect` with `lang`, `max_runes`, `must`, `must_not`, `facts`, `no_moderation_claim`, `judge` (`voice`, `honesty`, `warmth`).
- About 60 cases, half `uk`, half `en`, over the spec's topics. Canon facts come only from `archive.md`.
- Checks in code: reply language by script (the bot's own check), length, banned words (`lexguard`), links and `@names`, leaked planning (the bot's own cue function), facts, claims of moderation ("I banned", "забанив") when none was made.
- Judge: a second model call with a strict JSON answer of 1 to 5 per asked trait; never scores a trait the case does not ask for; its prompt treats the reply as data.
- `go run ./scripts/aieval chat -provider anthropic|google|featherless [-model] [-judge-model] [-runs 3] [-case id] [-save] [-yes]`: prints the number of calls first; the table shows per check pass rate, per trait mean and worst, against the baseline; `-save` writes the baseline. Exit code 1 when a code check fails.
- [ ] Tests first: parser, each check with a passing and a failing reply, judge parsing, baseline diff, refusal without `-yes`, outage in the middle, no key in output. A test loads every checked-in case and proves IDs unique and facts present in `archive.md`.
- [ ] Commits: `refactor(chat): share reply filters with a leaf package`, `feat(aieval): score conversation prompts`.
- [ ] `AGENTS.md`: P55-01, a change to a prompt, persona or default model includes the table in its PR.

### Task 2: Counting tokens

**Files:** `migrations/20261226120000_add_ai_usage.sql`, `xenobot/db/models/ai_usage.go`, `xenobot/db/aiusage/`, `xenobot/modules/ai_usage.go`, tests; modify `chat_converse.go`, `aispam.go`, `raid_ai.go`, `raid_ai_image.go`, `memberreq_ai.go`, the embed lane, `xenobot/utils/metrics`, `showsup_worker.go`, `main_test.go` helpers if needed, `AGENTS.md`.

```go
func aiCount(chatID int64, lane, provider, outcome string, u aiTokens)      // Prometheus and the tally; never blocks, never errors
type aiTokens struct{ Input, Output, CacheRead, CacheWrite int64 }
func aiUsageFlush(ctx context.Context)                                        // inside showsUpTickOnce
package aiusage; func Add(ctx, day time.Time, rows []Row) error // one upsert that adds; func Sum(ctx, chatID int64, since time.Time) ([]Row, error); func DeleteOlderThan(...)
```

- Metrics `xenobot_ai_calls_total{lane,provider,outcome}` and `xenobot_ai_tokens_total{lane,provider,kind}`; lanes are code constants; outcomes `ok`, `refused`, `empty`, `error`. Every request counts, retries and continuations included. Output includes billed thinking.
- The tally is swapped out under a mutex; a failed write puts it back; at most 10,000 keys, beyond which the chat part is dropped and only Prometheus counts. Days are UTC. Rows are kept 90 days. A shutdown may lose a minute; no drain.
- [ ] Tests first: each lane once with its fake provider, flush adds across two replicas, failed flush, migration and PostgreSQL upsert, absent from backups, no labels with IDs. Commit: `feat(ai): count tokens per feature`.

### Task 3: The Usage screen

- Button **Usage** on the Access & trust sub-page (`pt`), owner only, private only: 7 and 30 days, per feature in plain words (conversations, chime-ins, briefs, memories, reactions, pictures, spam filter and so on), calls and tokens in and out with thousands separators, cached share, a total, and the line that prices are not shown because they change. An empty period says so. Staff Group rules as the parent page.
- [ ] The page families AGENTS.md asks for; `TestPhase55EndToEnd` (a conversation, a flush, the owner opens Usage); help and docs in 8 languages. Commit: `feat(settings): show AI usage to the owner`.
