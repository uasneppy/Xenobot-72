---
title: Setup guide
description: "From a BotFather token to a running bot, with the web captcha and HTTP endpoints"
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

## Getting started

### Prerequisites

- A bot token from [@BotFather](https://t.me/BotFather).
- Your numeric Telegram user ID (`OWNER_ID`).
- A chat or channel where I can post, usually a private channel with an ID like `-100…` (`MESSAGE_DUMP`).
- Either Docker with Compose v2, or Go 1.26 or newer with PostgreSQL and Redis. The bundled Compose stack uses PostgreSQL 17 and Redis 7, and CI tests against PostgreSQL 16.

### 1. Create the bot with BotFather

1. Send `/newbot` to [@BotFather](https://t.me/BotFather), choose a display name and a username, and copy the token.
2. Add the bot to your group and make it an admin, with the rights the features need: delete messages, ban and restrict members, pin messages, invite users. Telegram delivers reaction updates only to admin bots, so the reaction features (consensus, retraction, archive, 🤓 🫡 🏆) need the admin role too.
3. Add the bot as an admin of your `MESSAGE_DUMP` channel, and of any log channel you plan to use with `/setlog`.

### 2. Configure

```bash
git clone https://github.com/uasneppy/Xenobot-72.git
cd Xenobot-72
cp sample.env .env
# Fill in at least BOT_TOKEN, OWNER_ID, MESSAGE_DUMP and DATABASE_URL.
```

`.env` is git-ignored and loaded on startup. Real environment variables take precedence over it. Every option is listed under [Configuration](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/self-hosting/configuration.md).

### 3a. Run with Docker Compose (production stack, webhook mode)

[`docker-compose.yml`](https://github.com/uasneppy/Xenobot-72/blob/main/docker-compose.yml) starts the bot together with PostgreSQL 17 and Redis 7. The bot image is `ghcr.io/uasneppy/xenobot-72:latest`. The file sets `AUTO_MIGRATE=true`, `USE_WEBHOOKS=true` and `DROP_PENDING_UPDATES=true`, publishes port 8080, health-checks the container with `/app/xenobot-72 --health`, and sets `stop_grace_period: 75s` so a shutdown can use its full 60 second budget. You need a public HTTPS domain that proxies to port 8080.

```bash
# .env must define BOT_TOKEN, OWNER_ID, MESSAGE_DUMP, WEBHOOK_DOMAIN, WEBHOOK_SECRET,
# POSTGRES_PASSWORD and REDIS_PASSWORD
docker compose up -d
docker compose logs -f xenobot
```

Two facts about this stack.

- Compose passes only those variables and the optional `METRICS_AUTH_TOKEN` from `.env` into the containers. Turnstile settings, `TYPESAFE_API_KEY` and every other option need an override file. `local.docker-compose.yml` is already git-ignored, and the values must also exist in `.env`, because Compose reads `${...}` from it:

  ```yaml
  # local.docker-compose.yml
  services:
    xenobot:
      environment:
        TYPESAFE_API_KEY: ${TYPESAFE_API_KEY}
  ```

  Start it with `docker compose -f docker-compose.yml -f local.docker-compose.yml up -d`.
- The stack holds no passwords. Set `POSTGRES_PASSWORD` and `REDIS_PASSWORD` in `.env`, each made with `openssl rand -hex 32` (use only letters and digits, because the database password is part of `DATABASE_URL`). Compose refuses to start without them. Neither service publishes a port.
- **Upgrading an existing install:** the `postgres_data` volume keeps the password the database was created with (earlier versions of this file used `xenobot`). Set `POSTGRES_PASSWORD` to that old value and start the stack. Then change it with `docker compose exec postgres psql -U xenobot -d xenobot -c "ALTER USER xenobot PASSWORD '<new password>';"`, put the new value in `.env` and run `docker compose up -d` again. The Redis password can be changed at once.

### 3b. Run from source

```bash
# PostgreSQL and Redis must be reachable with the values in .env.
# For a fresh database, set AUTO_MIGRATE=true in .env (or run `make psql-migrate`).
make run                       # = go run main.go; long polling unless USE_WEBHOOKS=true

# or build a static binary
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o xenobot-72 .
./xenobot-72                  # keep migrations/ next to it when AUTO_MIGRATE=true
./xenobot-72 --version        # prints the version and exits
```

Locales are embedded in the binary. Migrations are read from `MIGRATIONS_PATH` (default `migrations`).

### Turnstile web captcha

Optional. Math and text captcha need none of this.

1. Point a public HTTPS hostname at a reverse proxy with TLS. The proxy forwards only `/captcha` and `/captcha/*` to the bot's `HTTP_PORT`. The captcha routes share that port with `/metrics`, `/db_metrics`, `/health`, pprof and the webhook, so nothing else may be forwarded. The bot enforces no path list itself.
2. In BotFather send `/newapp`, set the Web App URL to `https://<host>/captcha` and choose a short name. Later changes go through `/myapps`.
3. In Cloudflare create a Turnstile widget in Managed mode, with exactly your public host in its hostname list. Copy the site key and the secret key.
4. Set `CAPTCHA_WEB_BASE_URL`, `TELEGRAM_MINI_APP_SHORT_NAME`, `TURNSTILE_SITE_KEY` and `TURNSTILE_SECRET_KEY`. All four or none: with only some of them set, the bot refuses to start. Also set `CAPTCHA_WEB_TRUSTED_PROXIES`, because the bot warns at startup when it is empty. With Compose, pass them through the override file. Never commit the secret key.
5. Restart, then request `https://<host>/captcha/health`. It answers `200` when the bot has finished starting and Redis answers.
6. Run `/captchamode turnstile` in the group. It is refused unless the web captcha is running, Redis answers and I am an admin with the right to restrict members. Without Redis the web captcha is unavailable, and a group set to Turnstile gets the math captcha.

The full walk-through, with proxy examples and troubleshooting, is in [the web captcha guide](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/self-hosting/captcha-web.md).

### Webhook or polling

| | Polling (default) | Webhook |
| --- | --- | --- |
| Enable | `USE_WEBHOOKS=false` | `USE_WEBHOOKS=true` + `WEBHOOK_DOMAIN` + `WEBHOOK_SECRET` |
| What happens | The bot deletes any webhook, then long-polls | The bot calls `setWebhook` for `<WEBHOOK_DOMAIN>/webhook` with your secret token |
| Needs | Outbound internet only | A public HTTPS URL routed to `HTTP_PORT` |

In both modes I ask Telegram for `message_reaction` updates, which it sends only on request, use `poll` updates for the referendum tie-breaker, and ask for `chat_boost` and `removed_chat_boost` for the log channel. Telegram keeps one such list for the whole bot, so stop the old version before you start the new one: an old replica that registers the webhook or polls afterwards takes the boost updates off the list again. When you upgrade from a version older than the Presence features, finish the rolling deploy so no old replica is left, because an old replica registers a webhook without reaction updates, and check `getWebhookInfo` afterwards. In both modes the HTTP server runs, so `/health` is always available, and `/metrics` is too once `METRICS_AUTH_TOKEN` is set. More in [webhooks](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/self-hosting/webhooks.md).

## Endpoints and observability

| Endpoint | Description |
| --- | --- |
| `GET /health` | JSON with `status`, `checks` for the database and Redis, `version` and `uptime`. HTTP 503 when unhealthy |
| `GET /metrics` | Prometheus metrics, with bearer auth. Served only when `METRICS_AUTH_TOKEN` is set |
| `GET /db_metrics` | Database pool metrics as JSON, same auth |
| `POST /webhook` | Telegram updates. Webhook mode only. The secret token header is checked |
| `/debug/pprof/` | Go profiling. Only when `ENABLE_PPROF=true` and `METRICS_AUTH_TOKEN` is set, with the same auth |
| `/captcha`, `/captcha/verify`, `/captcha/health` | The web captcha page, its verify route and its health check. Only when the web captcha is configured |

`xenobot-72 --health` calls `/health` on the configured port and exits `0` on HTTP 200 and `1` otherwise, which suits a distroless image without curl. `xenobot-72 --version` prints the version and exits.

All of these routes share one port. With `METRICS_AUTH_TOKEN` empty, `/metrics`, `/db_metrics` and `/debug/pprof/` answer 404 and the server logs a warning. A public proxy must forward only `/captcha` and `/captcha/*`. Logs are JSON, and known secrets are redacted. More in [monitoring](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/self-hosting/monitoring.md) and [profiling](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/self-hosting/profiling.md).
