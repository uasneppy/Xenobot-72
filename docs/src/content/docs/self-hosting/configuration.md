---
title: Configuration
description: "Every environment variable in one set of tables"
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

I read every variable below in [`xenobot/config/config.go`](https://github.com/uasneppy/Xenobot-72/blob/main/xenobot/config/config.go), except the `OTEL_*` variables, which [`xenobot/utils/tracing/tracing.go`](https://github.com/uasneppy/Xenobot-72/blob/main/xenobot/utils/tracing/tracing.go) reads. [`sample.env`](https://github.com/uasneppy/Xenobot-72/blob/main/sample.env) is an annotated template. Booleans accept `true`, `yes` or `1`. An integer that fails to parse falls back to its default. Compose passes only five of these variables into the bot container, as described under Getting started.

<details open>
<summary><b>Required</b></summary>

| Variable | Default | Description |
| --- | --- | --- |
| `BOT_TOKEN` | — | Bot token from BotFather |
| `OWNER_ID` | — | Your numeric Telegram user ID. The owner can use the Dev commands |
| `MESSAGE_DUMP` | — | Chat or channel ID (a channel ID looks like `-100…`). Receives the startup message and the AI spam deletion mirror |
| `DATABASE_URL` | — | PostgreSQL DSN, for example `postgres://<user>:<password>@<host>:5432/<db>?sslmode=disable`. For a database on another host use `sslmode=verify-full` |

</details>

<details>
<summary><b>Redis and cache</b></summary>

| Variable | Default | Description |
| --- | --- | --- |
| `REDIS_ADDRESS` | `localhost:6379` | Redis `host:port`. Required unless `DISABLE_CACHE` is set. When set, it takes precedence over `REDIS_URL` |
| `REDIS_URL` | — | Alternative `redis://user:password@host:port` URL, used only when `REDIS_ADDRESS` is empty. For Redis on another host use `rediss://` (`REDIS_ADDRESS` is never encrypted) |
| `REDIS_PASSWORD` | empty | Redis password. Overrides the one in `REDIS_URL` |
| `REDIS_DB` | `1` | Database number, 0 to 15 |
| `DISABLE_CACHE` | `false` | Skip the read-through cache. The bot keeps running without Redis, with degraded caching and state |
| `CACHE_LOCAL_TTL` | `10` | Seconds a value stays in process memory (0 to 300, and `0` turns the local layer off) |
| `CACHE_LOCAL_MAX_ENTRIES` | `50000` | Size of the in-process LRU (100 to 1000000) |
| `CLEAR_CACHE_ON_STARTUP` | `false` | Delete the cache keys at startup. Operational keys outside the cache prefix are kept |

</details>

<details>
<summary><b>Telegram, updates and HTTP</b></summary>

| Variable | Default | Description |
| --- | --- | --- |
| `API_SERVER` | `https://api.telegram.org` | Custom Bot API server URL |
| `USE_WEBHOOKS` | `false` | `true` for webhook mode, `false` for long polling |
| `WEBHOOK_DOMAIN` | — | Required with webhooks. Public base URL; the bot registers `<domain>/webhook` |
| `WEBHOOK_SECRET` | — | Required with webhooks, at least 16 characters. Secret token Telegram sends in the `X-Telegram-Bot-Api-Secret-Token` header |
| `DROP_PENDING_UPDATES` | `false` | Throw away the updates that queued up while the bot was offline |
| `HTTP_PORT` | `8080` | Port for the HTTP server (1 to 65535) |
| `PORT` | — | Used when `HTTP_PORT` is unset |
| `DISPATCHER_MAX_ROUTINES` | `200` | Updates processed at the same time (1 to 1000) |
| `HTTP_MAX_IDLE_CONNS` | `100` | Idle connections kept for the Bot API client |
| `HTTP_MAX_IDLE_CONNS_PER_HOST` | `50` | Idle connections per host for the Bot API client |
| `ENABLED_LOCALES` | `uk,en,es,fr,hi,id,pt,ru` | Comma-separated languages offered by `/lang`. `uk` is always offered |
| `DEFAULT_TIMEZONE` | `Europe/Kyiv` | Default IANA timezone used by groups until changed with `/timezone` or in `/settings`. An invalid name stops startup |
| `DEBUG` | `false` | Debug logging with caller info. Also turns the two monitoring defaults below off |

</details>

<details>
<summary><b>Database pool and migrations</b></summary>

| Variable | Default | Description |
| --- | --- | --- |
| `DB_MAX_IDLE_CONNS` | `50` | Idle connections (1 to 100) |
| `DB_MAX_OPEN_CONNS` | `200` | Open connections (1 to 1000) |
| `DB_CONN_MAX_LIFETIME_MIN` | `240` | Connection lifetime in minutes (1 to 1440) |
| `DB_CONN_MAX_IDLE_TIME_MIN` | `60` | Idle time in minutes (1 to 60) |
| `AUTO_MIGRATE` | `false` | Apply `migrations/*.sql` at startup. The deploy manifests set it to `true` |
| `AUTO_MIGRATE_SILENT_FAIL` | `false` | Keep running after a migration checksum mismatch. Development only |
| `MIGRATIONS_PATH` | `migrations` | Folder that holds the SQL migrations |

</details>

<details>
<summary><b>AI checks</b></summary>

| Variable | Default | Description |
| --- | --- | --- |
| `TYPESAFE_API_KEY` | — | TypeSafe API key. The AI spam filter and the raid AI text checks do nothing without it |
| `AISPAM_MODEL` | `jev-latest` | TypeSafe model version for every AI text check. Pin one so a provider release cannot move the scores; `scripts/aieval` measures it. An invalid name is replaced by the default, with a warning |
| `ENABLE_AISPAM` | `true` | Master switch for every AI check: text, images and names. `/aispam` still has to be turned on per chat, and the AI spam-name rule stays off until an owner sets it to a punishment |
| `ANTHROPIC_API_KEY` | — | Anthropic API key for the raid image checks, the AI spam-name rule and Anthropic group conversations. Registered with the log redactor |
| `ANTHROPIC_MODEL` | `claude-haiku-5-5` | Claude model for the image and name checks. It must accept a forced tool call. An invalid name is replaced by the default, with a warning |
| `FEATHERLESS_API_KEY` | — | Featherless AI API key, shared by Featherless AI moderation (with `FEATHERLESS_MODEL`) and conversations (with `CHAT_FEATHERLESS_MODEL`). Registered with the log redactor |
| `FEATHERLESS_MODEL` | — | Explicit Featherless AI Hugging Face `owner/model` ID for raid image checks and the AI spam-name rule (no default; pick a vision-capable model for images) |
| `AI_MODERATION_PROVIDER` | empty (auto) | Selects AI moderation provider: empty (auto: Anthropic when set, else Featherless), `anthropic` or `featherless` |

</details>

<details>
<summary><b>Conversations</b></summary>

| Variable | Default | Description |
| --- | --- | --- |
| `ENABLE_CHAT` | `false` | Global switch for group conversations, and with them the message log, the brief commands and every AI presence feature (chime-ins, AI emoji reactions, memories, the daily memory, rituals, the digest). Even when `true`, a group's live owner must enable it per group from private `/settings` behind a two-tap data notice card |
| `CHAT_ALLOWED_GROUPS` | every group | Comma-separated chat IDs of the only groups conversations and their AI features may run in. Unset, a stranger's group can use your provider account too, within the hourly limits |
| `GEMINI_API_KEY` | — | Google Gemini API key, needed only for groups whose owner picks Google for conversations. Registered with the log redactor |
| `CHAT_ANTHROPIC_MODEL` | `claude-haiku-5-5` | Claude model used for Anthropic group conversations |
| `CHAT_MEMORY_MODEL` | `claude-haiku-5-5` | Claude model that writes the daily memory of a group, when `ANTHROPIC_API_KEY` is set (otherwise the group's own provider writes it) |
| `CHAT_GEMINI_MODEL` | `gemini-4-hydrogen` | Gemini model used for Google group conversations |
| `CHAT_EMBED_MODEL` | `gemini-embedding-001` | Gemini embedding model used for long-term recall and the knowledge base (needs `GEMINI_API_KEY`) |
| `CHAT_FEATHERLESS_MODEL` | — | Explicit Featherless AI Hugging Face `owner/model` ID for Featherless AI conversations, briefs and `/judge` (no default; Featherless is unavailable until both `FEATHERLESS_API_KEY` and this variable are set) |

</details>

<details>
<summary><b>Web captcha (Turnstile)</b></summary>

The first four variables go together: set all of them or none. With only some of them set, the bot refuses to start and names each missing variable.

| Variable | Default | Description |
| --- | --- | --- |
| `CAPTCHA_WEB_BASE_URL` | — | Public https URL of the bot's HTTP port, host only, with an empty path or `/` |
| `TELEGRAM_MINI_APP_SHORT_NAME` | — | Short name from BotFather: 1 to 64 letters, digits or underscores |
| `TURNSTILE_SITE_KEY` | — | Turnstile widget site key (public) |
| `TURNSTILE_SECRET_KEY` | — | Turnstile widget secret key, at least 6 characters. Registered with the log redactor |
| `CAPTCHA_WEB_TRUSTED_PROXIES` | — | Optional. Comma-separated IPs or CIDRs of your reverse proxies. Setting it without the four above stops startup |

</details>

<details>
<summary><b>Monitoring, maintenance and profiling</b></summary>

| Variable | Default | Description |
| --- | --- | --- |
| `METRICS_AUTH_TOKEN` | — | Turns on `/metrics`, `/db_metrics` and `/debug/pprof/`, which require `Authorization: Bearer <token>`. When unset they answer 404. At least 16 characters and not the example value, or the bot refuses to start (make one with `openssl rand -hex 32`) |
| `ENABLE_PERFORMANCE_MONITORING` | `true` if `DEBUG=false`, else `false` | Performance monitoring and remediation |
| `ENABLE_BACKGROUND_STATS` | `true` if `DEBUG=false`, else `false` | Background statistics collection |
| `ENABLE_DB_MONITORING` | `false` | Check the database pool every minute |
| `RESOURCE_MAX_GOROUTINES` | `1000` | Goroutine limit used by remediation |
| `RESOURCE_MAX_MEMORY_MB` | `500` | Memory limit used by remediation |
| `RESOURCE_GC_THRESHOLD_MB` | `400` | Memory above which a GC is triggered |
| `ENABLE_AUTO_CLEANUP` | `true` | Mark chats inactive after `INACTIVITY_THRESHOLD_DAYS` without activity |
| `INACTIVITY_THRESHOLD_DAYS` | `30` | Days without activity before a chat counts as inactive |
| `ACTIVITY_CHECK_INTERVAL` | `1` | Hours between activity checks |
| `ENABLE_PPROF` | `false` | Expose `/debug/pprof/`. Never enable in production |

</details>

<details>
<summary><b>Tracing (OpenTelemetry)</b></summary>

| Variable | Default | Description |
| --- | --- | --- |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | — | OTLP gRPC endpoint. With this empty and the console exporter off, tracing is disabled |
| `OTEL_EXPORTER_OTLP_INSECURE` | `false` | Plain gRPC without TLS when `true` |
| `OTEL_EXPORTER_CONSOLE` | `false` | Spans to stderr when `true` |
| `OTEL_SERVICE_NAME` | `xenobot-72` | Service name on the spans |
| `OTEL_TRACES_SAMPLE_RATE` | `1.0` | Sampling ratio, clamped to 0.0 to 1.0 |

</details>

<details>
<summary><b>Read by tooling, not by the bot</b></summary>

| Variable | Used by |
| --- | --- |
| `PSQL_DB_HOST`, `PSQL_DB_PORT`, `PSQL_DB_NAME`, `PSQL_DB_USER`, `PSQL_DB_PASSWORD`, `PSQL_DB_SSLMODE` | `make psql-migrate`, `make psql-status`, `make psql-reset` |
| `XENOBOT_TEST_DATABASE`, `XENOBOT_TEST_MIGRATION_CHAIN` | Tests: opt in to the PostgreSQL-backed tests and the migration chain test, both through `DATABASE_URL` |

</details>

## Data at rest

The database holds personal data about people in your groups:

- Telegram user IDs, names, usernames, language and which groups they are in.
- Moderation data: warns and their reasons, moderation history, reports, captcha attempts and the messages held during them, federation bans, and text the spam filter keeps for review.
- Text written by members, when a group turns the features on: AI memories and topic summaries, stored pieces of old messages for recall, reminders, birthdays and activity days.
- Text written by admins: rules, notes, filters, greetings and documents for the AI.

Redis also holds some of it for a while, message text included: for example the group's message log (up to 7 days idle) and conversation transcripts.

The bot does not encrypt the database or Redis itself. Protect them on your side:

- Put the database, Redis and their backups on an encrypted disk or volume.
- Restrict who can log in to the server, and do not publish the database or Redis ports.
- Encrypt any copy of a backup before it leaves the server (`make backup-db` writes plain compressed SQL), and delete old copies.
- Use `sslmode=verify-full` and `rediss://` when the database or Redis is on another host.

Never commit `.env`, and never paste real tokens, owner IDs, database URLs or webhook secrets into issues. I redact my own secrets from logs, but only the ones I know about.
