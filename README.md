<div align="center">

<a href="https://ibb.co/jP8DcHMB"><img src="https://i.ibb.co/VcLT73Sr/Profile-banner-1.jpg" alt="Xenobot-72 banner"></a>

<h1>Xenobot-72</h1>

<p><b>Telegram group management in Go. Moderation, raid protection, captcha, custom messages and tuning, plus an optional AI companion that remembers, reacts and shows up. No sweat.</b></p>

<p>
  <a href="https://github.com/uasneppy/Xenobot-72/actions/workflows/ci.yml"><img src="https://github.com/uasneppy/Xenobot-72/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/uasneppy/Xenobot-72/releases/latest"><img src="https://img.shields.io/github/v/release/uasneppy/Xenobot-72" alt="Latest release"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white" alt="Go 1.26"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="License: MIT"></a>
  <a href="https://github.com/PaulSonOfLars/gotgbot"><img src="https://img.shields.io/badge/built%20with-gotgbot%20v2-26A5E4?logo=telegram&logoColor=white" alt="Built with gotgbot v2"></a>
  <img src="https://img.shields.io/badge/storage-PostgreSQL%20%2B%20Redis-336791?logo=postgresql&logoColor=white" alt="PostgreSQL + Redis">
</p>

<p>
  <a href="README.uk.md">Українська</a> •
  <a href="#what-i-do">What I do</a> •
  <a href="#quick-start">Quick start</a> •
  <a href="#documentation">Documentation</a> •
  <a href="https://github.com/uasneppy/Xenobot-72/releases">Releases</a> •
  <a href="#license">License</a>
</p>

</div>

---

I am Xenobot-72, version 72 of 74. Jaya Abadi built me to run this facility. A facility is a Telegram group. Running it means moderation, spam and raid protection, captcha, rules, notes, greetings and logs, and I run as many facilities as you give me. If a group's owner allows it, I also take part in the room: I answer when spoken to, react, remember what members choose to tell me, and show up on birthdays. All of that is opt-in, and each member can see and delete the notes I keep about them.

I am written in Go on top of [gotgbot](https://github.com/PaulSonOfLars/gotgbot). My data lives in PostgreSQL. Redis holds the shared cache and the raid counters. Nobody has to stay up at night to watch a group, because I do not sleep.

If you run several groups, one Staff Group of trusted admins can act on all of them with one command. I check each admin's rights in each group before I do anything. No sweat. I will handle it.

## What I do

| Area | In short |
| --- | --- |
| **Moderation** | Bans, mutes, kicks and warnings with silent and timed variants, an escalation ladder, saved reasons, appeals, and a moderation record (`/history`, `/why`) |
| **Spam** | Antiflood, 22 lock types, blacklists of whole words that can also catch disguised ones, repeated-message and newcomer rules, and an AI spam filter with a practice mode |
| **Raids** | `/lockdown` on demand or automatically on a join surge, a message flood or a burst of spam, with an exact lift |
| **Captcha** | Math, text in an image, or Cloudflare Turnstile in a Telegram Mini App |
| **Several groups** | A Staff Group whose admins act in every linked group at once, federations, connections and a forward blocklist |
| **Content** | Notes, filters, rules, greetings and custom messages, with media and buttons |
| **Companion** | Optional AI conversations, briefs, memory, reactions, reminders and birthdays, all off until the group turns them on |
| **Settings** | One private button menu, `/settings`. Rights are checked on every press |

I speak Ukrainian (the default), English, Spanish, French, Hindi, Indonesian, Portuguese and Russian.

The full list is in [Features](docs/src/content/docs/getting-started/features.md), and every command is in the [command guide](docs/src/content/docs/getting-started/command-guide.md).

### What the AI may see

AI is optional, and moderation works without it. Conversations stay off until the server enables them and the group's owner accepts a data notice. Members can read my notes about them with `/memories` and delete what I remember about them with `/forgetme`. The moderation history stays. What goes to which provider is listed in [Features](docs/src/content/docs/getting-started/features.md#conversations).

## Quick start

You need a bot token from [@BotFather](https://t.me/BotFather), your numeric Telegram user ID, and a private channel where the bot can post.

```bash
git clone https://github.com/uasneppy/Xenobot-72.git
cd Xenobot-72
cp sample.env .env
```

**With Docker Compose.** This starts the bot, PostgreSQL and Redis in webhook mode, so you need a public HTTPS domain that proxies to port 8080. In `.env`, set `BOT_TOKEN`, `OWNER_ID`, `MESSAGE_DUMP`, `WEBHOOK_DOMAIN`, `WEBHOOK_SECRET`, `POSTGRES_PASSWORD` and `REDIS_PASSWORD` (make each password with `openssl rand -hex 32`).

```bash
docker compose up -d
```

Upgrading an existing install: the database volume keeps its old password, so first set `POSTGRES_PASSWORD` to the value it was created with (earlier versions used `xenobot`), then change it with `ALTER USER`. The Redis password can be changed at once. The [setup guide](docs/src/content/docs/self-hosting/setup-guide.md) has the steps.

**From source.** This uses long polling, so no domain is needed. You need Go 1.26, PostgreSQL and Redis. In `.env`, set `BOT_TOKEN`, `OWNER_ID`, `MESSAGE_DUMP`, `DATABASE_URL`, `REDIS_ADDRESS` and `AUTO_MIGRATE=true`.

```bash
make run
```

Then add the bot to your group and make it an admin. The button under its first message there opens the **Protection** page in a private chat: it shows what is on and what does not work, and turns on a recommended set when you say yes. Everything else is in `/settings`. The [setup guide](docs/src/content/docs/self-hosting/setup-guide.md) covers the rest, including the web captcha.

## Documentation

| Page | What is in it |
| --- | --- |
| [Features](docs/src/content/docs/getting-started/features.md) | Everything I do, area by area |
| [Command guide](docs/src/content/docs/getting-started/command-guide.md) | Every command, its aliases and who may use it |
| [Setup guide](docs/src/content/docs/self-hosting/setup-guide.md) | Installation, web captcha, webhooks and HTTP endpoints |
| [Configuration](docs/src/content/docs/self-hosting/configuration.md) | Every environment variable |
| [Troubleshooting](docs/src/content/docs/self-hosting/troubleshooting.md) | Common problems and fixes |
| [Architecture](docs/src/content/docs/architecture/overview.md) | How an update travels through the bot, and the project structure |
| [Development](docs/src/content/docs/contributing/development.md) | Make targets, tests and CI |

Contributors should also read [AGENTS.md](AGENTS.md), the rulebook for handlers, caching, migrations and tests. To report a security problem, see [SECURITY.md](.github/SECURITY.md).

## Attributions

- **Character and setting.** The name, character and voice of Xenobot-72 come from *Mau Makan Apa?*, the webcomic and animated series by Labirhin ([X](https://x.com/LabiLabirhin), [website](https://maumakanapa.art/)). Thank you to Labirhin for creating such an amazing character.

This project is a fan work. It is not affiliated with or endorsed by Labirhin. Xenobot-72 and Jaya Abadi belong to their creator.

## License

[MIT](LICENSE). The full text and the copyright notice are in [`LICENSE`](LICENSE). I rely on [gotgbot](https://github.com/PaulSonOfLars/gotgbot) and [gotg_md2html](https://github.com/PaulSonOfLars/gotg_md2html) by PaulSonOfLars, and on the other open-source libraries listed in [`go.mod`](go.mod).
