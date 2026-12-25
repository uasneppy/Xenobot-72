<div align="center">

<a href="https://ibb.co/jP8DcHMB"><img src="https://i.ibb.co/VcLT73Sr/Profile-banner-1.jpg" alt="Xenobot-72 (банер)"></a>

<h1>Xenobot-72</h1>

<p><b>Керування групами в Telegram на Go. Модерація, захист від рейдів, капча, власні повідомлення й тонке налаштування, а ще необов'язковий ШІ-компаньйон, що пам'ятає, реагує й з'являється вчасно. Без паніки.</b></p>

<p>
  <a href="https://github.com/uasneppy/Xenobot-72/actions/workflows/ci.yml"><img src="https://github.com/uasneppy/Xenobot-72/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/uasneppy/Xenobot-72/releases/latest"><img src="https://img.shields.io/github/v/release/uasneppy/Xenobot-72" alt="Останній випуск"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white" alt="Go 1.26"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="Ліцензія: MIT"></a>
  <a href="https://github.com/PaulSonOfLars/gotgbot"><img src="https://img.shields.io/badge/built%20with-gotgbot%20v2-26A5E4?logo=telegram&logoColor=white" alt="Збудовано на gotgbot v2"></a>
  <img src="https://img.shields.io/badge/storage-PostgreSQL%20%2B%20Redis-336791?logo=postgresql&logoColor=white" alt="PostgreSQL + Redis">
</p>

<p>
  <a href="README.md">English</a> •
  <a href="#що-я-роблю">Що я роблю</a> •
  <a href="#швидкий-старт">Швидкий старт</a> •
  <a href="#документація">Документація</a> •
  <a href="https://github.com/uasneppy/Xenobot-72/releases">Випуски</a> •
  <a href="#ліцензія">Ліцензія</a>
</p>

</div>

---

Я Xenobot-72, версія 72 з 74. Мене створено в Jaya Abadi, щоб керувати цим об'єктом. Об'єкт — це група в Telegram. Керування — це модерація, захист від спаму й рейдів, капча, правила, нотатки, привітання та журнали, і керую я стількома об'єктами, скільки ви мені дасте. Якщо власник групи дозволяє, я ще й беру участь у кімнаті: відповідаю, коли до мене звертаються, реагую, пам'ятаю те, що учасники самі вирішили розповісти, і з'являюся на днях народження. Усе це за згодою, а кожен учасник може побачити й видалити нотатки, які я про нього веду.

Я написана на Go поверх [gotgbot](https://github.com/PaulSonOfLars/gotgbot). Мої дані лежать у PostgreSQL. Redis тримає спільний кеш і лічильники рейдів. Чергувати вночі біля групи нікому не треба: я не сплю.

Якщо груп кілька, одна Staff-група довірених адмінів може діяти в усіх одразу, однією командою. Права кожного адміна я перевіряю в кожній групі окремо, перш ніж щось зробити. Без паніки. Я впораюся.

## Що я роблю

| Напрям | Коротко |
| --- | --- |
| **Модерація** | Бани, мути, кіки й попередження з тихими та тимчасовими варіантами, драбина покарань, збережені причини, апеляції та записи модерації (`/history`, `/why`) |
| **Спам** | Антифлуд, 22 типи блокувань, чорні списки цілих слів, що можуть ловити й замасковані, правила для повторів і новачків, а також ШІ-фільтр спаму з режимом практики |
| **Рейди** | `/lockdown` за командою або автоматично: на наплив учасників, потік повідомлень чи сплеск спаму. Зняття точно повертає всі дозволи |
| **Капча** | Приклад, текст на зображенні або Cloudflare Turnstile у Telegram Mini App |
| **Кілька груп** | Staff-група, адміни якої діють в усіх пов'язаних групах одразу, федерації, підключення та список заблокованих джерел пересилання |
| **Контент** | Нотатки, фільтри, правила, привітання й власні повідомлення з медіа та кнопками |
| **Компаньйон** | Необов'язкові розмови зі ШІ, підсумки, пам'ять, реакції, нагадування й дні народження. Усе вимкнено, доки група це не ввімкне |
| **Налаштування** | Одне приватне меню з кнопками, `/settings`. Права перевіряються на кожне натискання |

Я розмовляю українською (типово), англійською, іспанською, французькою, гінді, індонезійською, португальською та російською.

Повний перелік — у розділі [Можливості](docs/src/content/docs/uk/features.md), а всі команди — у [довіднику команд](docs/src/content/docs/uk/command-guide.md).

### Що бачить ШІ

ШІ необов'язковий, модерація працює й без нього. Розмови вимкнено, доки їх не дозволить сервер, а власник групи не прийме повідомлення про дані. Учасники можуть прочитати мої нотатки про них через `/memories` і видалити те, що я про них пам'ятаю, через `/forgetme`. Історія модерації лишається. Що саме та якому провайдеру надсилається, описано в розділі [Можливості](docs/src/content/docs/uk/features.md#розмови).

## Швидкий старт

Потрібні токен бота від [@BotFather](https://t.me/BotFather), ваш числовий Telegram ID і приватний канал, куди бот може писати.

```bash
git clone https://github.com/uasneppy/Xenobot-72.git
cd Xenobot-72
cp sample.env .env
```

**Через Docker Compose.** Запускає бота, PostgreSQL і Redis у режимі вебхука, тож потрібен публічний HTTPS-домен, що проксіює на порт 8080. У `.env` задайте `BOT_TOKEN`, `OWNER_ID`, `MESSAGE_DUMP`, `WEBHOOK_DOMAIN`, `WEBHOOK_SECRET`, `POSTGRES_PASSWORD` і `REDIS_PASSWORD` (кожен пароль згенеруйте командою `openssl rand -hex 32`).

```bash
docker compose up -d
```

Оновлення наявної інсталяції: том бази зберігає старий пароль, тому спершу задайте в `POSTGRES_PASSWORD` значення, з яким її створено (попередні версії використовували `xenobot`), а тоді змініть його через `ALTER USER`. Пароль Redis можна змінити одразу. Кроки описано в [посібнику з налаштування](docs/src/content/docs/uk/setup-guide.md).

**Із вихідного коду.** Працює через long polling, тож домен не потрібен. Потрібні Go 1.26, PostgreSQL і Redis. У `.env` задайте `BOT_TOKEN`, `OWNER_ID`, `MESSAGE_DUMP`, `DATABASE_URL`, `REDIS_ADDRESS` і `AUTO_MIGRATE=true`.

```bash
make run
```

Потім додайте бота до групи й зробіть його адміном. Кнопка під його першим повідомленням у групі відкриває в приватному чаті сторінку **Захист**: вона показує, що ввімкнено й що не працює, і після вашого «Так» вмикає рекомендований набір. Усе інше — в `/settings`. Про вебкапчу та решту встановлення — у [посібнику зі встановлення](docs/src/content/docs/uk/setup-guide.md).

## Документація

| Сторінка | Що в ній |
| --- | --- |
| [Можливості](docs/src/content/docs/uk/features.md) | Усе, що я вмію, за розділами |
| [Команди](docs/src/content/docs/uk/command-guide.md) | Усі команди, псевдоніми й хто може ними користуватися |
| [Встановлення](docs/src/content/docs/uk/setup-guide.md) | Запуск, вебкапча, вебхуки й HTTP-ендпоінти |
| [Конфігурація](docs/src/content/docs/uk/configuration.md) | Усі змінні середовища |
| [Усунення несправностей](docs/src/content/docs/self-hosting/troubleshooting.md) | Типові проблеми та рішення (англійською) |
| [Архітектура](docs/src/content/docs/uk/overview.md) | Як оновлення проходить крізь бота і структура проєкту |
| [Розробка](docs/src/content/docs/uk/development.md) | Цілі make, тести й CI |

Контриб'юторам варто прочитати й [AGENTS.md](AGENTS.md): правила для обробників, кешу, міграцій і тестів (англійською). Про проблеми безпеки пишіть за інструкцією в [SECURITY.md](.github/SECURITY.md).

## Авторство й подяки

- **Персонаж і світ.** Ім'я, персонаж і голос Xenobot-72 взято з *Mau Makan Apa?*, вебкоміксу й анімаційного серіалу Labirhin ([X](https://x.com/LabiLabirhin), [сайт](https://maumakanapa.art/)). Дякуємо Labirhin за такого чудового персонажа.

Цей проєкт — фанатська робота. Він не пов'язаний із Labirhin і не має схвалення Labirhin. Права на Xenobot-72 і Jaya Abadi належать Labirhin.

## Ліцензія

[MIT](LICENSE). Повний текст і повідомлення про авторські права — у [`LICENSE`](LICENSE). Я спираюся на [gotgbot](https://github.com/PaulSonOfLars/gotgbot) і [gotg_md2html](https://github.com/PaulSonOfLars/gotg_md2html) від PaulSonOfLars та на інші бібліотеки з відкритим кодом, перелічені в [`go.mod`](go.mod).
