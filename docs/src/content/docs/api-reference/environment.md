---
title: Environment Variables
description: Configuration reference for all environment variables
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

# ⚙️ Environment Variables

This page documents all environment variables used to configure Xenobot-72.

## 📂 Activity monitoring configuration

### `ACTIVITY_CHECK_INTERVAL`

Hours between activity checks

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `1` |
| **Validation** | min=1,max=24 |

### `ENABLE_AUTO_CLEANUP`

Whether to automatically mark inactive chats

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `true` |

### `INACTIVITY_THRESHOLD_DAYS`

Days before marking a chat as inactive

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `30` |
| **Validation** | min=1,max=365 |

## 📂 AI spam filter configuration

### `ENABLE_AISPAM`

Global kill switch for every AI check. When `false`, no chat runs `/aispam`
checks regardless of its per-chat setting, and the AI raid trigger sends nothing
to any provider: no text goes to TypeSafe and no image goes to Anthropic or
Featherless AI, even when their API keys are set. `/autolockdown` then shows
the "AI checks are not set up" notice. The text checks are inert without
`TYPESAFE_API_KEY` either way. It also switches off the AI spam-name check of
the Member requirements page: with `false` no name goes to any AI provider, the
rule is inert in every group and its page says "AI not configured".

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `true` |

### `AISPAM_MODEL`

TypeSafe model version used by every AI text check, `/aispam` and the raid checks
alike. Pinning a version keeps the scores under the fixed cutoffs from moving with
a provider release; `go run ./scripts/aieval spam` measures a version first, on
checked-in samples or your own labelled messages (see `scripts/aieval/README.md`).
1 to 64 characters of `A-Z a-z 0-9 . _ -`; an invalid value falls back to the default with a warning.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |
| **Default** | `jev-latest` |

### `TYPESAFE_API_KEY`

TypeSafe API key used by every AI spam check. One credential for the whole bot;
chats cannot bring their own. Leaving it empty disables the feature and makes
`/aispam on` refuse.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |

### `ANTHROPIC_API_KEY`

Anthropic API key for the image checks of the AI raid trigger, the AI spam-name
rule of the Member requirements page, and Anthropic conversations. When Anthropic
is the active moderation provider, suspicious photos, image files, GIFs,
stickers and video thumbnails posted by members who joined in the last 24 hours
are sent to Anthropic to be judged as spam or not, and the AI spam-name rule
sends only a member's first name, last name and username. A burst of spam
verdicts from several accounts can lock the group; the AI never locks a group on
its own. With **Delete spam pictures** on, such pictures from members who are
still new by a setting on the Newcomers page (up to 30 days) are sent too. When neither Anthropic nor Featherless AI moderation is configured, no
image or name leaves the server and the text checks (through `TYPESAFE_API_KEY`)
are unchanged. Setting `ENABLE_AISPAM` to `false` also stops every AI check.

Every check sends that image or member's names to Anthropic under the terms of
the owner's API account, so the owner decides before setting the key. The key is
a secret: it is registered with the log redactor at startup, and any string
shaped like an Anthropic key (`sk-ant-...`) is scrubbed from log lines even when
it was never registered. It is sent only in the `x-api-key` request header,
never in a URL. The bot reads this standard name, so a key exported for another
tool on the same host turns the checks on.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |

### `ANTHROPIC_MODEL`

Claude model used for the image checks and for the AI spam-name check. Only used when
`ANTHROPIC_API_KEY` is set. Both requests force a tool call, so the model must accept
one (a Haiku-class model such as the default): other models answer HTTP 400, which the
checks read as a provider failure and pause on. The name must be a plain model id of 1 to 64 letters, digits, dots,
underscores or hyphens, starting with a letter or digit. Any other value is
replaced by the default with a warning in the log, so a bad name never reaches a
request URL.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |
| **Default** | `claude-haiku-5-5` |

### `FEATHERLESS_API_KEY`

Featherless AI API key (`https://featherless.ai`), shared by Featherless AI
conversations (requires `CHAT_FEATHERLESS_MODEL`) and Featherless AI moderation
(raid image checks and AI spam-name rule; requires `FEATHERLESS_MODEL`). Sent
only in the `Authorization: Bearer` header, never in a URL, and registered with
the log redactor at startup so it is scrubbed from logs.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |

### `FEATHERLESS_MODEL`

Explicit Featherless AI Hugging Face model ID (`owner/model`, up to 128 bytes)
used for raid image checks and the AI spam-name rule. There is **no built-in
default**: Featherless AI moderation remains unavailable until both
`FEATHERLESS_API_KEY` and a valid `FEATHERLESS_MODEL` are set. Choose a
vision-capable model so raid image checks can inspect photos, image files, GIFs,
stickers and video thumbnails. An invalid value is cleared with a warning
(without logging the value).

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |

### `AI_MODERATION_PROVIDER`

Selects which provider runs AI moderation (raid image checks and the AI
spam-name rule):

- Empty (default): auto-selects Anthropic when `ANTHROPIC_API_KEY` is set, else
  Featherless AI when both `FEATHERLESS_API_KEY` and `FEATHERLESS_MODEL` are
  set.
- `anthropic`: use Anthropic only.
- `featherless`: use Featherless AI only.

Any other value is cleared with a warning (falling back to auto).

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |

## 📂 Conversations configuration

Conversations let a group's owner turn on chat replies of Xenobot-72 in that
group, from the bot's private chat (`/settings`, Conversations). The bot never
converses in a private chat. A group's members' messages (plus attached photos,
stickers and supported files on addressed or replied-to messages) are sent to
the provider the owner chose, under the terms of your API account.

Supported conversation providers are Anthropic Claude (5.x generation), Google
Gemini (Gemini 4) and Featherless AI (any configured Hugging Face `owner/model`
ID; pick a vision-capable model to recognize photos, image files, stickers and
GIF/video thumbnails; raw PDFs are supported on Anthropic and Google). Use a
paid-tier Gemini key: on the free tier Google may use prompts to improve its
products and human reviewers may read them, and only paid services may serve
users in the EEA, Switzerland or the UK. The hourly limits are 12 replies per
member in a group, 80 per group and 800 for the whole bot.

Rough cost per reply, from the planning estimate of about 10,000 cached system tokens,
1,500 fresh input tokens and 300 output tokens at list prices on 2026-11-19. These are
estimates rather than measurements; actual costs depend on cache hit rate and message length.

| Model | Per reply | 1,000 replies |
|---|---|---|
| `claude-haiku-5-5` (default) | about $0.0004 | about $0.40 |
| `claude-sonnet-5-5` | about $0.007 | about $7 |
| `claude-opus-5-5` | about $0.014 | about $14 |
| `gemini-4-hydrogen` (default) | about $0.005 | about $5 |

### `ENABLE_CHAT`

Server-wide switch for conversations. With `false` (the default) no group can
turn them on, the settings page says they are not set up here, and nothing is
sent to any provider for a conversation.

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `false` |

### `CHAT_ALLOWED_GROUPS`

The groups conversations, and the AI features that come with them, may run in.
Unset, any group whose owner turns them on uses your provider account within the
hourly limits, a stranger's group too. In a group that is not listed the settings
page says conversations are not set up, and nothing is sent to a provider for
them. `/id` shows a group's ID; a group that becomes a supergroup gets a new one.

| Property | Value |
|----------|-------|
| **Type** | comma-separated chat IDs |
| **Required** | No |
| **Default** | every group |

### `GEMINI_API_KEY`

Google Gemini API key for groups whose owner picks Google as the provider.
Unset, Google cannot be picked. The key travels in a request header only and is
scrubbed from logs. Anthropic conversations use `ANTHROPIC_API_KEY`, and
Featherless AI conversations use `FEATHERLESS_API_KEY` together with
`CHAT_FEATHERLESS_MODEL`.

It also serves the AI spam filter's **Check voice messages** switch: voice
messages, audio files and round videos of new members are sent to Google to be
written down (model `CHAT_GEMINI_MODEL`), then judged by the filter's provider.
Unset, the switch cannot be turned on.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |

### `CHAT_ANTHROPIC_MODEL`

Claude model for conversations, separate from `ANTHROPIC_MODEL`. The name rules
are those of `ANTHROPIC_MODEL`: anything else falls back to the default with a
warning.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |
| **Default** | `claude-haiku-5-5` |

### `CHAT_MEMORY_MODEL`

Claude model that writes a group's daily memory when `ANTHROPIC_API_KEY` is set; without
the key the group's own provider and model write it. It does not change the model that
talks (`CHAT_ANTHROPIC_MODEL`). Same name rules; anything else falls back to the
default with a warning.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |
| **Default** | `claude-haiku-5-5` |

### `CHAT_GEMINI_MODEL`

Gemini model for conversations. Same name rules; anything else falls back to the
default with a warning.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |
| **Default** | `gemini-4-hydrogen` |

### `CHAT_EMBED_MODEL`

Gemini embedding model for long-term recall and the knowledge base (Phase 50).
Same name rules; anything else falls back to the default with a warning. It
uses `GEMINI_API_KEY`; groups stay inert until that key is set.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |
| **Default** | `gemini-embedding-001` |

### `CHAT_FEATHERLESS_MODEL`

Explicit Featherless AI Hugging Face model ID (`owner/model`, up to 128 bytes)
for conversations, message log briefs (`/unrollshort`, `/unrolllong`) and
`/judge`. There is **no built-in default**: Featherless AI cannot be picked on
the Conversations settings page until both `FEATHERLESS_API_KEY` and a valid
`CHAT_FEATHERLESS_MODEL` are set. An invalid value is cleared with a warning
(without logging the value).

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |

## 📂 Web captcha configuration

The web captcha verifies new members with Cloudflare Turnstile inside a Telegram
Mini App. It is on only when all four of `CAPTCHA_WEB_BASE_URL`,
`TELEGRAM_MINI_APP_SHORT_NAME`, `TURNSTILE_SITE_KEY` and `TURNSTILE_SECRET_KEY`
are set. With none of them set the bot starts as before and the web captcha is
off. With some but not all of them set, the bot refuses to start and the error
names every missing variable; it never prints a value. No variable has a
default.

### `CAPTCHA_WEB_BASE_URL`

Public address of the bot's HTTP port, as reachable from the internet behind
your reverse proxy. It must be an `https` URL with a host, no user info, no
query, no fragment, and a path that is empty or `/`. The captcha page is served
at `<base>/captcha`, and the Turnstile answer is checked against this host.

| Property | Value |
|----------|-------|
| **Type** | `string` (https URL) |
| **Required** | No (all four together) |

### `TELEGRAM_MINI_APP_SHORT_NAME`

Short name of the Mini App you created with BotFather `/newapp`. It must be 1 to
64 letters, digits or underscores.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No (all four together) |

### `TURNSTILE_SITE_KEY`

Site key of your Cloudflare Turnstile widget. It is public, because the browser
needs it to show the widget, so it is not scrubbed from logs.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No (all four together) |

### `TURNSTILE_SECRET_KEY`

Secret key of your Cloudflare Turnstile widget. The bot sends it only to
Cloudflare's `siteverify` endpoint, from the server. It must be at least 6
characters so the log redactor can scrub it. It is registered with the log
redactor at startup, and its exact value is scrubbed from every log line.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No (all four together) |

### `CAPTCHA_WEB_TRUSTED_PROXIES`

Comma-separated list of IP addresses or CIDR prefixes (for example
`10.0.0.0/8, 192.168.1.10, ::1`) of the reverse proxies whose `X-Forwarded-For`
header the verification route may trust. When it is empty the header is ignored.
Setting it without the four variables above stops startup, because a proxy list
alone is a misconfiguration.

| Property | Value |
|----------|-------|
| **Type** | `string` (comma-separated IPs or CIDRs) |
| **Required** | No |

## 📂 Bot settings

### `MESSAGE_DUMP` (Required)

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | Yes |
| **Validation** | required,min=1 |

### `OWNER_ID` (Required)

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | Yes |
| **Validation** | required,min=1 |

### `DROP_PENDING_UPDATES`

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `false` |

### `ENABLED_LOCALES`

Comma-separated list of language codes shown in the language picker (e.g.,
`en,es,fr,hi`). All embedded locale files are loaded regardless of this setting.

| Property | Value |
|----------|-------|
| **Type** | `string[]` |
| **Required** | No |
| **Default** | `en` |

## 📂 Core configuration

### `BOT_TOKEN` (Required)

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | Yes |
| **Validation** | required |

### `API_SERVER`

Custom Telegram Bot API server URL. Used with local telegram-bot-api server.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |
| **Default** | `https://api.telegram.org` |

### `DEBUG`

Enables debug logging and disables automatic performance monitoring.

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `false` |

## 📂 Database configuration

### `DATABASE_URL` (Required)

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | Yes |
| **Validation** | required |

For a database on another host use `sslmode=verify-full`. The bot logs a
warning when a remote address can be reached without TLS.

## 📂 Database connection pool configuration

### `DB_CONN_MAX_IDLE_TIME_MIN`

Max idle time in minutes

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `60` |
| **Validation** | min=1,max=60 |

### `DB_CONN_MAX_LIFETIME_MIN`

Max lifetime in minutes

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `240` |
| **Validation** | min=1,max=1440 |

### `DB_MAX_IDLE_CONNS`

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `50` |
| **Validation** | min=1,max=100 |

### `DB_MAX_OPEN_CONNS`

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `200` |
| **Validation** | min=1,max=1000 |

## 📂 Database migration settings

### `AUTO_MIGRATE`

Enable automatic database migrations on startup

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `false` |

### `AUTO_MIGRATE_SILENT_FAIL`

Continue running even if migrations fail

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `false` |

### `MIGRATIONS_PATH`

Path to migration files

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |
| **Default** | `migrations` |

## 📂 Database monitoring configuration

### `ENABLE_DB_MONITORING`

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `false` |

## 📂 Performance optimization settings

### `HTTP_MAX_IDLE_CONNS`

HTTP connection pool size

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `100` |
| **Validation** | min=10,max=1000 |

### `HTTP_MAX_IDLE_CONNS_PER_HOST`

HTTP connections per host

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `50` |
| **Validation** | min=5,max=500 |

## 📂 Profiling configuration

### `ENABLE_PPROF`

Enable pprof endpoints for performance profiling (development only)

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `false` |

## 📂 OpenTelemetry tracing configuration

### `OTEL_EXPORTER_OTLP_ENDPOINT`

OTLP gRPC endpoint for trace export (e.g., `localhost:4317`). When set, the bot sends traces to this endpoint.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |

### `OTEL_EXPORTER_CONSOLE`

Enable console exporter for debugging traces (outputs to stderr).

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `false` |

### `OTEL_EXPORTER_OTLP_INSECURE`

Use insecure OTLP gRPC connection (no TLS). Only used when `OTEL_EXPORTER_OTLP_ENDPOINT` is set.

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `false` |

### `OTEL_SERVICE_NAME`

Service name for trace identification.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |
| **Default** | `xenobot-72` |

### `OTEL_TRACES_SAMPLE_RATE`

Trace sampling rate from 0.0 (no traces) to 1.0 (all traces).

| Property | Value |
|----------|-------|
| **Type** | `float` |
| **Required** | No |
| **Default** | `1.0` |
| **Validation** | min=0.0,max=1.0 |

## 📂 HTTP Server configuration

### `HTTP_PORT`

Unified HTTP server for health checks, metrics, and webhooks. If `HTTP_PORT` is
unset, the bot uses `PORT` (as injected by Railway) before falling back to 8080.

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `8080` |
| **Validation** | min=1,max=65535 |

### `METRICS_AUTH_TOKEN`

Bearer token required by `/metrics`, `/db_metrics` and `/debug/pprof/`. Leaving
it empty turns those endpoints off (404) and logs a warning. A token shorter than
16 characters, or one starting with `your-`, stops startup.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |

## 📂 Redis configuration

### `REDIS_ADDRESS`

Redis host and port. It takes precedence over `REDIS_URL`; if neither is set,
the bot connects to `localhost:6379`.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |
| **Default** | `localhost:6379` |

### `REDIS_URL`

Standard Redis URL (`redis://user:password@host:port/db` or `rediss://...`).
When `REDIS_ADDRESS` is unset, the full URL is used so usernames, TLS, and the
path database are preserved. Explicit `REDIS_PASSWORD` and `REDIS_DB` values
override their URL components. For Redis on another host use `rediss://`;
`REDIS_ADDRESS` is never encrypted, and the bot warns about a remote one.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |

### `REDIS_DB`

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `1` |

Set `REDIS_DB=0` explicitly to select database zero.

### `REDIS_PASSWORD`

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | No |

## 📂 Local cache layer

Read-through lookups keep a short-lived copy in process memory in front of
Redis. See [Caching Architecture](/architecture/caching/#local-layer).

### `CACHE_LOCAL_TTL`

Seconds a replica serves a cached value from memory before reading Redis
again. Other replicas can see a change up to this long after a write; the
replica that wrote sees it immediately. `0` disables the local layer. An
unparsable value falls back to the default.

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `10` |
| **Validation** | min=0,max=300 |

### `CACHE_LOCAL_MAX_ENTRIES`

Maximum number of entries in the local layer; the least recently used entry is
evicted first.

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `50000` |
| **Validation** | min=100,max=1000000 |

## 📂 Resource monitoring limits

### `RESOURCE_GC_THRESHOLD_MB`

Memory threshold for triggering GC

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `400` |
| **Validation** | min=100,max=5000 |

### `RESOURCE_MAX_GOROUTINES`

Maximum goroutines before triggering cleanup

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `1000` |
| **Validation** | min=100,max=10000 |

### `RESOURCE_MAX_MEMORY_MB`

Maximum memory usage in MB

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `500` |
| **Validation** | min=100,max=10000 |

## 📂 Safety and performance limits

### `CLEAR_CACHE_ON_STARTUP`

Whether to clear disposable `xenobot:cache:*` entries on bot startup. Operational keys (lockdown, staff and raid detection state under `xenobot:lockdown:*`, `xenobot:staff:*` and `xenobot:raid:*`) and pending confirmations are preserved.

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `false` |

### `DISPATCHER_MAX_ROUTINES`

Max concurrent goroutines for dispatcher

| Property | Value |
|----------|-------|
| **Type** | `integer` |
| **Required** | No |
| **Default** | `200` |
| **Validation** | min=1,max=1000 |

### `ENABLE_BACKGROUND_STATS`

Automatically enabled in production (when `DEBUG=false`). Set to `false` to disable.

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `true` (production), `false` (debug) |

### `ENABLE_PERFORMANCE_MONITORING`

Automatically enabled in production (when `DEBUG=false`). Set to `false` to disable.

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `true` (production), `false` (debug) |

## 📂 Webhook configuration

### `USE_WEBHOOKS`

| Property | Value |
|----------|-------|
| **Type** | `boolean` |
| **Required** | No |
| **Default** | `false` |

### `WEBHOOK_DOMAIN`

Required when `USE_WEBHOOKS=true`.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | Conditional |

### `WEBHOOK_SECRET`

Required when `USE_WEBHOOKS=true`: at least 16 characters, and not an example value such as the old `sample.env` one, or the bot does not start.

| Property | Value |
|----------|-------|
| **Type** | `string` |
| **Required** | Conditional |

## Quick Reference

### Required Variables

```bash
BOT_TOKEN=
DATABASE_URL=
MESSAGE_DUMP=
OWNER_ID=
```

### Optional Variables

```bash
ACTIVITY_CHECK_INTERVAL=# hours between activity checks (default: 1)
AI_MODERATION_PROVIDER=# AI moderation provider: empty (auto: anthropic else featherless), anthropic, or featherless
AISPAM_MODEL=# TypeSafe model version for the AI text checks (default: jev-latest)
ANTHROPIC_API_KEY=# Anthropic key for the image checks of the AI raid trigger, the AI spam-name check and Anthropic conversations
ANTHROPIC_MODEL=# Claude model for moderation checks, must accept a forced tool call (default: claude-haiku-5-5)
API_SERVER=# custom API server URL (default: https://api.telegram.org)
AUTO_MIGRATE=# enable automatic database migrations (default: false)
AUTO_MIGRATE_SILENT_FAIL=# continue even if migrations fail (default: false)
CHAT_ANTHROPIC_MODEL=# Claude model for conversations (default: claude-haiku-5-5)
CHAT_EMBED_MODEL=# Gemini embedding model for long-term recall (default: gemini-embedding-001)
CHAT_FEATHERLESS_MODEL=# explicit Featherless AI Hugging Face owner/model ID for conversations (no default)
CHAT_GEMINI_MODEL=# Gemini model for conversations (default: gemini-4-hydrogen)
CHAT_MEMORY_MODEL=# Claude model that writes the daily memory (default: claude-haiku-5-5)
CAPTCHA_WEB_BASE_URL=# public https address of the bot's HTTP port for the web captcha (all four web captcha variables together or none)
CAPTCHA_WEB_TRUSTED_PROXIES=# comma-separated IPs or CIDRs of the reverse proxies whose X-Forwarded-For is trusted (empty: header ignored)
CLEAR_CACHE_ON_STARTUP=false # clear disposable cached data on startup
DB_CONN_MAX_IDLE_TIME_MIN=# max idle time in min (default: 60)
DB_CONN_MAX_LIFETIME_MIN=# max lifetime in min (default: 240)
DB_MAX_IDLE_CONNS=# (default: 50)
DB_MAX_OPEN_CONNS=# (default: 200)
DEBUG=# enable debug logging (default: false)
DISPATCHER_MAX_ROUTINES=# (default: 200)
DROP_PENDING_UPDATES=# (default: false)
ENABLE_AISPAM=# global kill switch for every AI check, text, images and names (default: true)
ENABLE_AUTO_CLEANUP=# (default: true)
CHAT_ALLOWED_GROUPS=# comma-separated chat IDs conversations may run in (default: every group)
ENABLE_CHAT=# server-wide switch for group conversations (default: false)
ENABLE_BACKGROUND_STATS=# (default: true in prod, false in debug)
ENABLE_DB_MONITORING=# (default: false)
ENABLE_PERFORMANCE_MONITORING=# (default: true in prod, false in debug)
ENABLE_PPROF=# enable pprof endpoints (default: false)
ENABLED_LOCALES=# comma-separated language codes (default: en)
FEATHERLESS_API_KEY=# Featherless AI API key (scrubbed from logs; shared by Featherless conversations and moderation)
FEATHERLESS_MODEL=# explicit Featherless AI Hugging Face owner/model ID for moderation checks (no default)
GEMINI_API_KEY=# Google Gemini key for conversations (scrubbed from logs; Google not offered when unset)
HTTP_MAX_IDLE_CONNS=# (default: 100)
HTTP_MAX_IDLE_CONNS_PER_HOST=# (default: 50)
HTTP_PORT=# unified HTTP server port (PORT fallback, then 8080)
INACTIVITY_THRESHOLD_DAYS=# days before marking inactive (default: 30)
METRICS_AUTH_TOKEN=# turns on /metrics, /db_metrics and pprof
MIGRATIONS_PATH=# path to migration files (default: migrations)
OTEL_EXPORTER_CONSOLE=# enable console trace exporter (default: false)
OTEL_EXPORTER_OTLP_ENDPOINT=# OTLP gRPC endpoint (e.g., localhost:4317)
OTEL_EXPORTER_OTLP_INSECURE=# use insecure OTLP gRPC (default: false)
OTEL_SERVICE_NAME=# service name for traces (default: xenobot-72)
OTEL_TRACES_SAMPLE_RATE=# trace sampling rate 0.0-1.0 (default: 1.0)
REDIS_DB=# Redis database number (default: 1)
REDIS_PASSWORD=# Redis password
REDIS_URL=# Redis URL (fallback for REDIS_ADDRESS + REDIS_PASSWORD)
RESOURCE_GC_THRESHOLD_MB=# GC threshold in MB (default: 400)
RESOURCE_MAX_GOROUTINES=# max goroutines (default: 1000)
RESOURCE_MAX_MEMORY_MB=# max memory in MB (default: 500)
TELEGRAM_MINI_APP_SHORT_NAME=# short name of the web captcha Mini App from BotFather /newapp (all four web captcha variables together or none)
TURNSTILE_SECRET_KEY=# Cloudflare Turnstile secret key (scrubbed from logs; all four web captcha variables together or none)
TURNSTILE_SITE_KEY=# Cloudflare Turnstile site key (public; all four web captcha variables together or none)
TYPESAFE_API_KEY=# TypeSafe API key for the AI spam filter
USE_WEBHOOKS=# enable webhook mode (default: false)
WEBHOOK_DOMAIN=# required if USE_WEBHOOKS=true
WEBHOOK_SECRET=# required if USE_WEBHOOKS=true
```
