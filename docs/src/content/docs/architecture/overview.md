---
title: Overview
description: "How an update travels through the bot, what it is built with and where things live"
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

## Architecture

```mermaid
flowchart TD
    TG["Telegram Bot API<br/>api.telegram.org or API_SERVER"]

    subgraph Delivery["Update delivery"]
        WH["HTTP server on HTTP_PORT<br/>POST /webhook, secret-checked<br/>/captcha routes only when configured"]
        LP["gotgbot Updater<br/>long polling"]
    end

    TG -->|"USE_WEBHOOKS=true"| WH
    TG -->|"USE_WEBHOOKS=false"| LP
    WH --> D
    LP --> D

    D["gotgbot Dispatcher<br/>DISPATCHER_MAX_ROUTINES workers<br/>tracing and command deletion processors"]

    subgraph Groups["Handler groups, run in order"]
        direction TB
        G1["-11 log watchers · -10 captcha sweeper · -9 forward blocklist · -8 member deletion<br/>-7 lockdown join guard · -6 fed-ban · -5 service message deletion<br/>-4 raid flood counter · -3 staff watchers<br/>-2 admin cache, member requirements · -1 user tracker"]
        G2["0 commands, help, greetings, reaction and poll updates · 1 settings typed reply · 2 raid AI watcher"]
        G3["3 AI spam · 4 antiflood · 5/6 locks · 7 blacklists · 8 reports, reactions<br/>9 filters · 10 pins · 11 log channel · 12 late raid flood · 13 conversations · 14 message log"]
        G1 --> G2 --> G3
    end

    D --> Groups
    Groups --> M["xenobot/modules<br/>modules register in init(), help loads last"]
    M --> R["xenobot/db repositories"]
    R -->|"reads"| L["In-process LRU<br/>CACHE_LOCAL_TTL"]
    L -->|"miss"| RD[("Redis<br/>cache, raid counters,<br/>captcha challenges, pacing")]
    RD -->|"miss"| PG[("PostgreSQL<br/>schema from migrations/*.sql")]
    R -->|"writes, then cache invalidation"| PG
    M -.->|"optional"| AI["TypeSafe, Anthropic Claude,<br/>Google Gemini and Featherless AI"]
    M -->|"replies and actions"| TG
```

- **Startup.** `xenobot/config` loads `.env` and validates it. `xenobot/db` connects to PostgreSQL (5 attempts) before `main()` runs and applies the SQL migrations when `AUTO_MIGRATE=true`. `main.go` then sets up Redis, the embedded locales, tracing, the bot client, the dispatcher, the monitors and the HTTP server. It loads the 43 modules, which register themselves in `init()` (help loads last), and posts a "Started Bot!" message to `MESSAGE_DUMP`.
- **Handler groups.** Handlers run in numeric order. Watchers pass the update on to the next handler. Commands end it. New commands go through `helpers.WrapCommand`, a pipeline that runs the permission and disable checks, and every command handler is built by `helpers.NewBotCommand`, which records its name. Command deletion wraps the dispatcher's processor and acts after every group has run. See [handler groups](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/architecture/handler-groups.md) and [AGENTS.md](https://github.com/uasneppy/Xenobot-72/blob/main/AGENTS.md).
- **Data.** Each domain has a repository package in `xenobot/db/<domain>/`. Reads go through a cache loader (process memory, then Redis, then PostgreSQL), and every write drops the cache keys it affects. Operational state in Redis, such as the raid counters and the captcha challenges, sits outside the cache prefix and survives `CLEAR_CACHE_ON_STARTUP`.
- **Background work.** The lockdown worker, the scheduled deletion worker, the follow-up loop (which also posts group plan lines) and the Shows Up loop (reminders, rituals, birthdays, the weekly digest, closing days and folding months for daily memory) resume from the database after a restart. Sweepers recheck the Staff Group links and the settings roster every hour. Every conversation lane (answers, briefs, reactions, toys, chime-ins, memory writers, the daily memory writer) shares one bounded pool that stops first at shutdown, so a cut-off answer is simply not sent.
- **Shutdown.** Handlers stop in reverse order inside a 60 second budget, 10 seconds each unless a handler registers its own timeout. The Compose file sets `stop_grace_period: 75s`, so Docker does not stop the process before the shutdown ends.

| Group | What runs there |
| --- | --- |
| -11 | Log channel watchers (joins, leaves, admins' actions, group changes, names, edits) |
| -10 | Captcha sweeper |
| -9 | Forward blocklist watcher |
| -8 | Member deletion (edited messages, self-destruct) |
| -7 | Lockdown join guard |
| -6 | Fed-ban check |
| -5 | Service message deletion watcher |
| -4 | Raid flood counter |
| -3 | Staff watchers |
| -2 | Admin cache update, member requirements watcher |
| -1 | Users tracker |
| 0 | Commands, help, greetings, reaction and poll updates (consensus, retraction, archive, reaction commands, tie-breakers) |
| 1 | Settings typed-reply door (private chats) |
| 2 | Raid AI candidate watcher |
| 3 | AI spam |
| 4 | Antiflood |
| 5, 6 | Locks |
| 7 | Blacklists |
| 8 | Reports, static and cat-sticker reactions |
| 9 | Filters |
| 10 | Pins |
| 11 | Log channel, highlights archive forward capture |
| 12 | Late raid flood counter (slash-prefixed texts only) |
| 13 | Group conversations watcher (in-character AI replies, active floor, chime-ins, AI reactions, ambient memory) |
| 14 | Message log watcher (the group's last 1000 messages, when the owner turns the log on) |

## Tech stack

| Area | Technology |
| --- | --- |
| Language | Go 1.26 (`go.mod`) |
| Telegram | [gotgbot v2](https://github.com/PaulSonOfLars/gotgbot), [gotg_md2html](https://github.com/PaulSonOfLars/gotg_md2html) |
| Database | PostgreSQL through [GORM](https://gorm.io), with plain SQL migrations in [`migrations/`](https://github.com/uasneppy/Xenobot-72/blob/main/migrations) |
| Cache | Redis ([go-redis v9](https://github.com/redis/go-redis), [gocache](https://github.com/eko/gocache)) with an in-process LRU ([golang-lru](https://github.com/hashicorp/golang-lru)) in front, msgpack encoding |
| Features | [base64Captcha](https://github.com/mojocn/base64Captcha) for captcha images, [Aho-Corasick](https://github.com/cloudflare/ahocorasick) keyword matching, Cloudflare Turnstile for the web captcha, TypeSafe, Anthropic Claude, Google Gemini and Featherless AI for optional AI checks and group conversations |
| Observability | Prometheus client, OpenTelemetry (OTLP gRPC or console exporter), logrus JSON logs with secret redaction |
| Tests | testify, SQLite (GORM driver), miniredis, optional real PostgreSQL |
| Tooling | golangci-lint v2, pre-commit, GoReleaser v2, Docker (distroless runtime) |
| Docs site | [Blume](https://useblume.dev/) on Bun |

## Project structure

```text
Xenobot-72/
├── main.go                    # entry point: cache, locales, tracing, bot, HTTP server, webhook or polling
├── xenobot/
│   ├── main.go                # LoadModules, ListModules, InitialChecks
│   ├── config/                # every env var: parsing, defaults, validation
│   ├── db/                    # GORM connection, migration runner, one repository package per domain
│   │   ├── models/            # GORM models (TableName() matches the SQL tables)
│   │   ├── cache/             # read-through loader: process memory → Redis → PostgreSQL
│   │   └── migrations/        # SQL migration runner with checksum verification
│   ├── i18n/                  # locale manager and translator
│   ├── modules/               # one file per bot module: bans.go, notes.go, captcha.go, lockdown.go, staff.go, settings.go, …
│   └── utils/                 # command pipeline, permission checks, callback codec, cache, HTTP server, web captcha, tracing, monitoring, AI clients (claude, gemini, featherless), prompt builders (chatprompt, xenopersona), lexical guard (lexguard), …
├── locales/                   # uk, en, es, fr, hi, id, pt, ru + config.yml (help aliases)
├── migrations/                # timestamped .sql files: the schema's source of truth
├── docker/                    # alpine (production), alpine.debug, goreleaser, pr-build Dockerfiles
├── docs/                      # Blume docs site: generated command pages, guides, architecture notes
├── scripts/                   # docs generator, translation checker, psql migrate and backup, test-result gate, captcha page tests
├── internal/testdb/           # SQLite-backed test database helper
├── formal/antiflood/          # TLA+ and Lean models of the antiflood counter reset
├── .github/workflows/         # CI, release, docs, Dependabot auto-merge, Pullfrog
├── docker-compose.yml         # production stack (bot + PostgreSQL 17 + Redis 7, webhook mode)
├── sample.env                 # annotated configuration template
├── AGENTS.md                  # contributor rulebook: handlers, cache, migrations, tests
└── Makefile
```
