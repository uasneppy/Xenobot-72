---
title: Встановлення
description: "Від токена BotFather до запущеного бота, вебкапча й HTTP-ендпоінти"
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

## Початок роботи

### Передумови

- Токен бота від [@BotFather](https://t.me/BotFather).
- Ваш числовий Telegram ID (`OWNER_ID`).
- Чат або канал, у який я можу писати, зазвичай приватний канал з ID на кшталт `-100…` (`MESSAGE_DUMP`).
- Або Docker із Compose v2, або Go 1.26 чи новіший, а також PostgreSQL і Redis. Вбудований стек Compose використовує PostgreSQL 17 і Redis 7, а CI тестує проти PostgreSQL 16.

### 1. Створіть бота в BotFather

1. Надішліть `/newbot` до [@BotFather](https://t.me/BotFather), виберіть ім'я для показу й username та скопіюйте токен.
2. Додайте бота до групи й зробіть його адміном із правами, потрібними для функцій: видаляти повідомлення, банити й обмежувати учасників, закріплювати повідомлення, запрошувати користувачів. Telegram надсилає оновлення реакцій лише ботам-адмінам, тож функції реакцій (консенсус, відзив, архів, 🤓 🫡 🏆) теж потребують ролі адміна.
3. Додайте бота адміном до каналу `MESSAGE_DUMP` і до будь-якого каналу журналу, який плануєте підключити через `/setlog`.

### 2. Налаштуйте

```bash
git clone https://github.com/uasneppy/Xenobot-72.git
cd Xenobot-72
cp sample.env .env
# Fill in at least BOT_TOKEN, OWNER_ID, MESSAGE_DUMP and DATABASE_URL.
```

`.env` ігнорується git і завантажується під час запуску. Справжні змінні середовища мають пріоритет над ним. Усі параметри перелічено в розділі [Конфігурація](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/uk/configuration.md).

### 3a. Запуск через Docker Compose (робочий стек, режим вебхука)

[`docker-compose.yml`](https://github.com/uasneppy/Xenobot-72/blob/main/docker-compose.yml) запускає бота разом із PostgreSQL 17 і Redis 7. Образ бота — `ghcr.io/uasneppy/xenobot-72:latest`. Файл задає `AUTO_MIGRATE=true`, `USE_WEBHOOKS=true` і `DROP_PENDING_UPDATES=true`, публікує порт 8080, перевіряє контейнер командою `/app/xenobot-72 --health` і задає `stop_grace_period: 75s`, щоб вимкнення мало повний бюджет 60 секунд. Потрібен публічний HTTPS-домен, що проксіює на порт 8080.

```bash
# .env must define BOT_TOKEN, OWNER_ID, MESSAGE_DUMP, WEBHOOK_DOMAIN, WEBHOOK_SECRET,
# POSTGRES_PASSWORD and REDIS_PASSWORD
docker compose up -d
docker compose logs -f xenobot
```

Два факти про цей стек.

- Compose передає в контейнери лише ці змінні та необов'язковий `METRICS_AUTH_TOKEN` із `.env`. Налаштування Turnstile, `TYPESAFE_API_KEY` і всі інші параметри потребують файлу перевизначення. `local.docker-compose.yml` уже в git-ignore, а значення мають бути й у `.env`, бо Compose бере `${...}` звідти:

  ```yaml
  # local.docker-compose.yml
  services:
    xenobot:
      environment:
        TYPESAFE_API_KEY: ${TYPESAFE_API_KEY}
  ```

  Запустіть його командою `docker compose -f docker-compose.yml -f local.docker-compose.yml up -d`.
- У стеку немає паролів. Задайте `POSTGRES_PASSWORD` і `REDIS_PASSWORD` у `.env`, кожен згенеруйте командою `openssl rand -hex 32` (лише літери та цифри, бо пароль бази є частиною `DATABASE_URL`). Без них Compose не запуститься. PostgreSQL і Redis портів не публікують.
- **Оновлення наявної інсталяції:** том `postgres_data` зберігає пароль, з яким базу створено (попередні версії файлу використовували `xenobot`). Задайте `POSTGRES_PASSWORD` із цим старим значенням і запустіть стек. Потім змініть пароль командою `docker compose exec postgres psql -U xenobot -d xenobot -c "ALTER USER xenobot PASSWORD '<новий пароль>';"`, впишіть нове значення в `.env` і знову виконайте `docker compose up -d`. Пароль Redis можна змінити одразу.

### 3b. Запуск із вихідного коду

```bash
# PostgreSQL and Redis must be reachable with the values in .env.
# For a fresh database, set AUTO_MIGRATE=true in .env (or run `make psql-migrate`).
make run                       # = go run main.go; long polling unless USE_WEBHOOKS=true

# or build a static binary
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o xenobot-72 .
./xenobot-72                  # keep migrations/ next to it when AUTO_MIGRATE=true
./xenobot-72 --version        # prints the version and exits
```

Локалі вбудовано в бінарний файл. Міграції читаються з `MIGRATIONS_PATH` (типово `migrations`).

### Вебкапча Turnstile

Необов'язково. Математична й текстова капча цього не потребують.

1. Спрямуйте публічне HTTPS-ім'я хоста на зворотний проксі з TLS. Проксі пересилає на `HTTP_PORT` бота лише `/captcha` і `/captcha/*`. Маршрути капчі ділять цей порт із `/metrics`, `/db_metrics`, `/health`, pprof і вебхуком, тому більше нічого пересилати не можна. Сам бот списку дозволених шляхів не застосовує.
2. У BotFather надішліть `/newapp`, задайте Web App URL `https://<host>/captcha` і виберіть коротке ім'я. Пізніші зміни робляться через `/myapps`.
3. У Cloudflare створіть віджет Turnstile в режимі Managed, указавши у списку імен хостів рівно ваш публічний хост. Скопіюйте ключ сайту й секретний ключ.
4. Задайте `CAPTCHA_WEB_BASE_URL`, `TELEGRAM_MINI_APP_SHORT_NAME`, `TURNSTILE_SITE_KEY` і `TURNSTILE_SECRET_KEY`. Усі чотири або жодної: якщо задано лише деякі, бот відмовляється стартувати. Також задайте `CAPTCHA_WEB_TRUSTED_PROXIES`, бо бот попереджає під час запуску, коли вона порожня. У Compose передавайте їх через файл перевизначення. Секретний ключ ніколи не комітьте.
5. Перезапустіть і відкрийте `https://<host>/captcha/health`. Відповідь `200` означає, що бот завершив запуск і Redis відповідає.
6. Виконайте `/captchamode turnstile` у групі. Команду буде відхилено, якщо вебкапча не працює, Redis не відповідає або я не адмін із правом обмежувати учасників. Без Redis вебкапча недоступна, а група з Turnstile отримує математичну капчу.

Повний покроковий посібник із прикладами проксі та усуненням несправностей — у [посібнику з вебкапчі](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/self-hosting/captcha-web.md).

### Вебхук чи polling

| | Polling (типово) | Вебхук |
| --- | --- | --- |
| Увімкнення | `USE_WEBHOOKS=false` | `USE_WEBHOOKS=true` + `WEBHOOK_DOMAIN` + `WEBHOOK_SECRET` |
| Що відбувається | Бот видаляє будь-який вебхук і запускає long polling | Бот викликає `setWebhook` для `<WEBHOOK_DOMAIN>/webhook` із вашим секретним токеном |
| Потрібно | Лише вихідний інтернет | Публічна HTTPS-адреса, що веде на `HTTP_PORT` |

В обох режимах я прошу в Telegram оновлення `message_reaction`, які він надсилає лише на запит, оновлення `poll` використовую для арбітражу опитування `/referendum`, а `chat_boost` і `removed_chat_boost` прошу для каналу журналу. Telegram зберігає один такий список на весь бот, тому зупиніть стару версію, перш ніж запускати нову: стара репліка, яка після цього зареєструє вебхук або почне опитування, знову прибере зі списку оновлення про бусти. Оновлюючись із версії, старшої за функції присутності, завершіть послідовне розгортання так, щоб не лишилося жодної старої репліки: стара репліка реєструє вебхук без оновлень реакцій. Після цього перевірте `getWebhookInfo`. В обох режимах HTTP-сервер працює, тож `/health` і `/metrics` доступні завжди. Докладніше — у [вебхуках](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/self-hosting/webhooks.md).

## Ендпоінти й моніторинг

| Ендпоінт | Опис |
| --- | --- |
| `GET /health` | JSON з `status`, `checks` для бази й Redis, `version` і `uptime`. HTTP 503, коли стан нездоровий |
| `GET /metrics` | Метрики Prometheus з Bearer-авторизацією. Віддаються, лише коли задано `METRICS_AUTH_TOKEN` |
| `GET /db_metrics` | Метрики пулу бази як JSON, та сама авторизація |
| `POST /webhook` | Оновлення Telegram. Лише в режимі вебхука. Заголовок із секретним токеном перевіряється |
| `/debug/pprof/` | Профілювання Go. Лише коли `ENABLE_PPROF=true` |
| `/captcha`, `/captcha/verify`, `/captcha/health` | Сторінка вебкапчі, її маршрут перевірки й перевірка стану. Лише коли вебкапчу налаштовано |

`xenobot-72 --health` викликає `/health` на налаштованому порту й завершується з кодом `0` при HTTP 200 і `1` в іншому разі, що підходить для образу distroless без curl. `xenobot-72 --version` друкує версію й завершується.

Усі ці маршрути ділять один порт. Якщо `METRICS_AUTH_TOKEN` порожній, `/metrics`, `/db_metrics` і `/debug/pprof/` відповідають 404, а сервер пише попередження. Публічний проксі має пересилати лише `/captcha` і `/captcha/*`. Журнали — JSON, відомі секрети в них приховано. Докладніше — у [моніторингу](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/self-hosting/monitoring.md) і [профілюванні](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/self-hosting/profiling.md).
