---
title: Конфігурація
description: "Усі змінні середовища в таблицях"
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

Усі змінні нижче я читаю з [`xenobot/config/config.go`](https://github.com/uasneppy/Xenobot-72/blob/main/xenobot/config/config.go), окрім змінних `OTEL_*`, які читає [`xenobot/utils/tracing/tracing.go`](https://github.com/uasneppy/Xenobot-72/blob/main/xenobot/utils/tracing/tracing.go). [`sample.env`](https://github.com/uasneppy/Xenobot-72/blob/main/sample.env) — анотований шаблон. Булеві значення приймають `true`, `yes` або `1`. Ціле число, яке не вдалося розібрати, замінюється типовим значенням. Compose передає в контейнер бота лише п'ять із цих змінних, як описано в розділі «Початок роботи».

<details open>
<summary><b>Обов'язкові</b></summary>

| Змінна | Типово | Опис |
| --- | --- | --- |
| `BOT_TOKEN` | — | Токен бота від BotFather |
| `OWNER_ID` | — | Ваш числовий Telegram ID. Власник може користуватися командами Dev |
| `MESSAGE_DUMP` | — | ID чату або каналу (ID каналу має вигляд `-100…`). Отримує стартове повідомлення й дзеркало видалень AI-фільтра спаму |
| `DATABASE_URL` | — | DSN PostgreSQL, наприклад `postgres://<user>:<password>@<host>:5432/<db>?sslmode=disable`. Для бази на іншому сервері використовуйте `sslmode=verify-full` |

</details>

<details>
<summary><b>Redis і кеш</b></summary>

| Змінна | Типово | Опис |
| --- | --- | --- |
| `REDIS_ADDRESS` | `localhost:6379` | Redis `host:port`. Обов'язковий, якщо не задано `DISABLE_CACHE`. Якщо задано, має пріоритет над `REDIS_URL` |
| `REDIS_URL` | — | Альтернативна адреса `redis://user:password@host:port`, використовується лише тоді, коли `REDIS_ADDRESS` порожній. Для Redis на іншому сервері використовуйте `rediss://` (`REDIS_ADDRESS` ніколи не шифрується) |
| `REDIS_PASSWORD` | порожньо | Пароль Redis. Перевизначає пароль із `REDIS_URL` |
| `REDIS_DB` | `1` | Номер бази, від 0 до 15 |
| `DISABLE_CACHE` | `false` | Пропустити кеш з наскрізним читанням. Бот працює без Redis, з обмеженим кешем і станом |
| `CACHE_LOCAL_TTL` | `10` | Скільки секунд значення лишається в пам'яті процесу (від 0 до 300, а `0` вимикає локальний шар) |
| `CACHE_LOCAL_MAX_ENTRIES` | `50000` | Розмір LRU в пам'яті процесу (від 100 до 1000000) |
| `CLEAR_CACHE_ON_STARTUP` | `false` | Видалити ключі кешу під час запуску. Оперативні ключі поза префіксом кешу зберігаються |

</details>

<details>
<summary><b>Telegram, оновлення й HTTP</b></summary>

| Змінна | Типово | Опис |
| --- | --- | --- |
| `API_SERVER` | `https://api.telegram.org` | Адреса власного сервера Bot API |
| `USE_WEBHOOKS` | `false` | `true` для режиму вебхука, `false` для long polling |
| `WEBHOOK_DOMAIN` | — | Потрібен із вебхуками. Публічна базова адреса; бот реєструє `<domain>/webhook` |
| `WEBHOOK_SECRET` | — | Потрібен із вебхуками, щонайменше 16 символів. Секретний токен, який Telegram надсилає в заголовку `X-Telegram-Bot-Api-Secret-Token` |
| `DROP_PENDING_UPDATES` | `false` | Відкинути оновлення, що назбиралися, поки бот був офлайн |
| `HTTP_PORT` | `8080` | Порт HTTP-сервера (від 1 до 65535) |
| `PORT` | — | Використовується, коли `HTTP_PORT` не задано |
| `DISPATCHER_MAX_ROUTINES` | `200` | Скільки оновлень обробляється одночасно (від 1 до 1000) |
| `HTTP_MAX_IDLE_CONNS` | `100` | Бездіяльні з'єднання, які клієнт Bot API тримає відкритими |
| `HTTP_MAX_IDLE_CONNS_PER_HOST` | `50` | Бездіяльні з'єднання на хост для клієнта Bot API |
| `ENABLED_LOCALES` | `uk,en,es,fr,hi,id,pt,ru` | Мови через кому, які пропонує `/lang`. `uk` пропонується завжди |
| `DEFAULT_TIMEZONE` | `Europe/Kyiv` | Типовий IANA-часовий пояс для груп, доки його не змінено командою `/timezone` або в `/settings`. Недійсна назва зупиняє запуск |
| `DEBUG` | `false` | Налагоджувальні журнали з даними про місце виклику. Також вимикає два типові значення моніторингу нижче |

</details>

<details>
<summary><b>Пул бази даних і міграції</b></summary>

| Змінна | Типово | Опис |
| --- | --- | --- |
| `DB_MAX_IDLE_CONNS` | `50` | Бездіяльні з'єднання (від 1 до 100) |
| `DB_MAX_OPEN_CONNS` | `200` | Відкриті з'єднання (від 1 до 1000) |
| `DB_CONN_MAX_LIFETIME_MIN` | `240` | Час життя з'єднання в хвилинах (від 1 до 1440) |
| `DB_CONN_MAX_IDLE_TIME_MIN` | `60` | Час бездіяльності в хвилинах (від 1 до 60) |
| `AUTO_MIGRATE` | `false` | Застосувати `migrations/*.sql` під час запуску. Маніфести розгортання задають `true` |
| `AUTO_MIGRATE_SILENT_FAIL` | `false` | Продовжити роботу після розбіжності контрольної суми міграції. Лише для розробки |
| `MIGRATIONS_PATH` | `migrations` | Тека з SQL-міграціями |

</details>

<details>
<summary><b>AI-перевірки</b></summary>

| Змінна | Типово | Опис |
| --- | --- | --- |
| `TYPESAFE_API_KEY` | — | Ключ API TypeSafe. Без нього AI-фільтр спаму й текстові AI-перевірки рейдів не працюють |
| `AISPAM_MODEL` | `jev-latest` | Версія моделі TypeSafe для всіх текстових AI-перевірок. Закріпіть її, щоб новий випуск провайдера не змістив оцінки; `scripts/aieval` її вимірює. Неприпустиму назву замінює типова, з попередженням |
| `ENABLE_AISPAM` | `true` | Головний перемикач усіх AI-перевірок: тексту, зображень та імен. `/aispam` усе одно треба ввімкнути для чату, а правило AI-перевірки імен лишається вимкненим, доки власник не задасть для нього дію |
| `ANTHROPIC_API_KEY` | — | Ключ API Anthropic для перевірок зображень у рейдах, AI-правила спам-імен і розмов у групах через Anthropic. Зареєстрований у редакторі журналів |
| `ANTHROPIC_MODEL` | `claude-haiku-5-5` | Модель Claude для перевірок зображень та імен. Має приймати примусовий виклик інструмента. Недійсну назву замінює типова, із попередженням |
| `FEATHERLESS_API_KEY` | — | Ключ API Featherless AI, спільний для AI-модерації (з `FEATHERLESS_MODEL`) і розмов у групах (з `CHAT_FEATHERLESS_MODEL`). Зареєстрований у редакторі журналів |
| `FEATHERLESS_MODEL` | — | Явний ідентифікатор Hugging Face `owner/model` на Featherless AI для перевірок зображень у рейдах і AI-правила спам-імен (без типового значення; для зображень потрібна vision-модель) |
| `AI_MODERATION_PROVIDER` | порожньо (авто) | Вибір провайдера AI-модерації: порожньо (авто: Anthropic якщо налаштований, інакше Featherless), `anthropic` або `featherless` |

</details>

<details>
<summary><b>Розмови</b></summary>

| Змінна | Типово | Опис |
| --- | --- | --- |
| `ENABLE_CHAT` | `false` | Глобальний перемикач розмов у групах, а з ними журналу повідомлень, команд підсумків і всіх ШІ-функцій присутності (репліки без запрошення, ШІ-реакції емодзі, пам'ять, ритуали, тижневе зведення). Навіть коли `true`, живий власник групи має ввімкнути їх для групи з приватного `/settings` після картки попередження у два натискання |
| `CHAT_ALLOWED_GROUPS` | усі групи | ID груп через кому, у яких дозволено розмови та пов'язані з ними ШІ-функції. Якщо не задано, ваш обліковий запис провайдера може витрачати й чужа група в межах погодинних лімітів |
| `GEMINI_API_KEY` | — | Ключ API Google Gemini, потрібен лише для груп, чий власник обрав Google для розмов. Зареєстрований у редакторі журналів |
| `CHAT_ANTHROPIC_MODEL` | `claude-haiku-5-5` | Модель Claude для розмов у групах через Anthropic |
| `CHAT_GEMINI_MODEL` | `gemini-4-hydrogen` | Модель Gemini для розмов у групах через Google |
| `CHAT_FEATHERLESS_MODEL` | — | Явний ідентифікатор Hugging Face `owner/model` на Featherless AI для розмов, підсумків і `/judge` (без типового значення; Featherless недоступний, доки не задано і `FEATHERLESS_API_KEY`, і цю змінну) |

</details>

<details>
<summary><b>Вебкапча (Turnstile)</b></summary>

Перші чотири змінні йдуть разом: задайте всі або жодної. Якщо задано лише деякі, бот відмовляється стартувати й називає кожну відсутню змінну.

| Змінна | Типово | Опис |
| --- | --- | --- |
| `CAPTCHA_WEB_BASE_URL` | — | Публічна https-адреса HTTP-порту бота, лише хост, із порожнім шляхом або `/` |
| `TELEGRAM_MINI_APP_SHORT_NAME` | — | Коротке ім'я з BotFather: від 1 до 64 літер, цифр або підкреслень |
| `TURNSTILE_SITE_KEY` | — | Ключ сайту віджета Turnstile (публічний) |
| `TURNSTILE_SECRET_KEY` | — | Секретний ключ віджета Turnstile, щонайменше 6 символів. Зареєстрований у редакторі журналів |
| `CAPTCHA_WEB_TRUSTED_PROXIES` | — | Необов'язково. IP або CIDR ваших зворотних проксі через кому. Якщо задати без чотирьох вище, запуск зупиняється |

</details>

<details>
<summary><b>Моніторинг, обслуговування й профілювання</b></summary>

| Змінна | Типово | Опис |
| --- | --- | --- |
| `METRICS_AUTH_TOKEN` | — | Вмикає `/metrics`, `/db_metrics` і `/debug/pprof/`, які вимагають `Authorization: Bearer <token>`. Без нього вони відповідають 404. Щонайменше 16 символів і не значення з прикладу, інакше бот не запуститься (згенеруйте: `openssl rand -hex 32`) |
| `ENABLE_PERFORMANCE_MONITORING` | `true` if `DEBUG=false`, else `false` | Моніторинг продуктивності й усунення проблем |
| `ENABLE_BACKGROUND_STATS` | `true` if `DEBUG=false`, else `false` | Фоновий збір статистики |
| `ENABLE_DB_MONITORING` | `false` | Перевіряти пул бази щохвилини |
| `RESOURCE_MAX_GOROUTINES` | `1000` | Ліміт горутин, який використовує усунення проблем |
| `RESOURCE_MAX_MEMORY_MB` | `500` | Ліміт пам'яті, який використовує усунення проблем |
| `RESOURCE_GC_THRESHOLD_MB` | `400` | Обсяг пам'яті, після якого запускається GC |
| `ENABLE_AUTO_CLEANUP` | `true` | Позначати чати неактивними після `INACTIVITY_THRESHOLD_DAYS` без активності |
| `INACTIVITY_THRESHOLD_DAYS` | `30` | Скільки днів без активності, щоб чат вважався неактивним |
| `ACTIVITY_CHECK_INTERVAL` | `1` | Години між перевірками активності |
| `ENABLE_PPROF` | `false` | Відкрити `/debug/pprof/`. Ніколи не вмикайте в продакшні |

</details>

<details>
<summary><b>Трасування (OpenTelemetry)</b></summary>

| Змінна | Типово | Опис |
| --- | --- | --- |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | — | Ендпоінт OTLP gRPC. Коли він порожній і консольний експортер вимкнено, трасування вимкнене |
| `OTEL_EXPORTER_OTLP_INSECURE` | `false` | Звичайний gRPC без TLS, коли `true` |
| `OTEL_EXPORTER_CONSOLE` | `false` | Спани в stderr, коли `true` |
| `OTEL_SERVICE_NAME` | `xenobot-72` | Назва сервісу на спанах |
| `OTEL_TRACES_SAMPLE_RATE` | `1.0` | Частка вибірки, обмежена від 0.0 до 1.0 |

</details>

<details>
<summary><b>Читає інструментарій, не бот</b></summary>

| Змінна | Де використовується |
| --- | --- |
| `PSQL_DB_HOST`, `PSQL_DB_PORT`, `PSQL_DB_NAME`, `PSQL_DB_USER`, `PSQL_DB_PASSWORD`, `PSQL_DB_SSLMODE` | `make psql-migrate`, `make psql-status`, `make psql-reset` |
| `XENOBOT_TEST_DATABASE`, `XENOBOT_TEST_MIGRATION_CHAIN` | Тести: вмикають тести на PostgreSQL і тест ланцюжка міграцій, обидва через `DATABASE_URL` |

</details>

Ніколи не комітьте `.env` і не вставляйте справжні токени, ID власників, URL баз даних чи секрети вебхуків у повідомлення про помилки. Я приховую власні секрети в журналах, але лише ті, про які знаю.
