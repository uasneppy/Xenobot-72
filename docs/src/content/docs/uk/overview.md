---
title: Архітектура
description: "Як оновлення проходить крізь бота, на чому він побудований і де що лежить"
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

## Архітектура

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

- **Запуск.** `xenobot/config` завантажує `.env` і перевіряє його. `xenobot/db` підключається до PostgreSQL (5 спроб) до запуску `main()` і застосовує SQL-міграції, коли `AUTO_MIGRATE=true`. Далі `main.go` налаштовує Redis, вбудовані локалі, трасування, клієнт бота, диспетчер, монітори й HTTP-сервер. Він завантажує 43 модуль, які реєструються самі в `init()` (довідка завантажується останньою), і публікує в `MESSAGE_DUMP` повідомлення «Started Bot!».
- **Групи обробників.** Обробники виконуються за номером. Спостерігачі передають оновлення далі. Команди його завершують. Нові команди йдуть через `helpers.WrapCommand` — конвеєр, що виконує перевірки прав і вимкнення, а кожен обробник команди створюється через `helpers.NewBotCommand`, який записує його ім'я. Видалення команд обгортає процесор диспетчера й діє після того, як відпрацюють усі групи. Див. [групи обробників](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/architecture/handler-groups.md) і [AGENTS.md](https://github.com/uasneppy/Xenobot-72/blob/main/AGENTS.md).
- **Дані.** Кожна предметна область має пакет-репозиторій у `xenobot/db/<domain>/`. Читання йдуть через завантажувач кешу (пам'ять процесу, потім Redis, потім PostgreSQL), а кожен запис скидає кеш-ключі, яких торкається. Оперативний стан у Redis, як-от лічильники рейдів і завдання капчі, лежить поза префіксом кешу й переживає `CLEAR_CACHE_ON_STARTUP`.
- **Фонова робота.** Воркер локдауну, воркер запланованого видалення, цикл перепитувань і цикл «З'являюся вчасно» (нагадування, ритуали, дні народження, тижневе зведення) відновлюються з бази після перезапуску. Свіпери щогодини перевіряють прив'язки Staff-груп і реєстр адмінів для меню налаштувань. Усі лінії розмов (відповіді, підсумки, реакції, забавки, репліки без запрошення, записувачі пам'яті) ділять один обмежений пул, що зупиняється першим під час вимкнення, тож перервану відповідь просто не надсилають.
- **Вимкнення.** Обробники зупиняються у зворотному порядку в межах бюджету 60 секунд, по 10 секунд кожен, якщо обробник не реєструє власний тайм-аут. Файл Compose задає `stop_grace_period: 75s`, щоб Docker не зупинив процес раніше, ніж закінчиться вимкнення.

| Група | Що там працює |
| --- | --- |
| -11 | Спостерігачі каналу журналу (вступи, виходи, дії адмінів, зміни групи, імена, редагування) |
| -10 | Свіпер капчі |
| -9 | Спостерігач списку блокування пересилань |
| -8 | Видалення повідомлень учасників (відредаговані, самовидалення) |
| -7 | Охоронець входу під час локдауну |
| -6 | Перевірка fed-ban |
| -5 | Спостерігач видалення службових повідомлень |
| -4 | Лічильник потоку повідомлень для рейдів |
| -3 | Спостерігачі Staff |
| -2 | Оновлення кешу адмінів, спостерігач вимог до учасників |
| -1 | Трекер користувачів |
| 0 | Команди, довідка, привітання, оновлення реакцій і опитувань (консенсус, відзив, архів, команди реакціями, розсуд при нічиїй) |
| 1 | Прийом набраної відповіді для налаштувань (приватні чати) |
| 2 | Спостерігач кандидатів для рейдового AI |
| 3 | AI-фільтр спаму |
| 4 | Антифлуд |
| 5, 6 | Замки |
| 7 | Чорні списки |
| 8 | Скарги, статичні й котячі реакції |
| 9 | Фільтри |
| 10 | Закріплення |
| 11 | Канал журналу, захоплення пересилання для архіву вибраного |
| 12 | Пізній лічильник потоку повідомлень (лише тексти зі скісною рискою на початку) |
| 13 | Спостерігач розмов у групах (AI-відповіді в образі персонажа, активне вікно, репліки без запрошення, ШІ-реакції, пам'ять кімнати) |
| 14 | Спостерігач журналу повідомлень (останні 1000 повідомлень групи, коли власник вмикає журнал) |

## Стек технологій

| Область | Технологія |
| --- | --- |
| Мова | Go 1.26 (`go.mod`) |
| Telegram | [gotgbot v2](https://github.com/PaulSonOfLars/gotgbot), [gotg_md2html](https://github.com/PaulSonOfLars/gotg_md2html) |
| База даних | PostgreSQL через [GORM](https://gorm.io), зі звичайними SQL-міграціями в [`migrations/`](https://github.com/uasneppy/Xenobot-72/blob/main/migrations) |
| Кеш | Redis ([go-redis v9](https://github.com/redis/go-redis), [gocache](https://github.com/eko/gocache)) із LRU в пам'яті процесу ([golang-lru](https://github.com/hashicorp/golang-lru)) попереду, кодування msgpack |
| Можливості | [base64Captcha](https://github.com/mojocn/base64Captcha) для зображень капчі, пошук ключових слів [Aho-Corasick](https://github.com/cloudflare/ahocorasick), Cloudflare Turnstile для вебкапчі, TypeSafe, Anthropic Claude, Google Gemini і Featherless AI для необов'язкових AI-перевірок та розмов у групах |
| Спостережуваність | Клієнт Prometheus, OpenTelemetry (OTLP gRPC або консольний експортер), журнали logrus у JSON із приховуванням секретів |
| Тести | testify, SQLite (драйвер GORM), miniredis, за бажанням справжній PostgreSQL |
| Інструменти | golangci-lint v2, pre-commit, GoReleaser v2, Docker (distroless) |
| Сайт документації | [Blume](https://useblume.dev/) на Bun |

## Структура проєкту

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
