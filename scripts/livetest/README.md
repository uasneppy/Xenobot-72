# livetest

[Українською нижче](#livetest-українською)

This small program checks three Telegram features by hand, in a test group, with a test bot.
No automatic test can prove that they work.

- `join`: screening people who ask to join.
- `tag`: the small label next to a member's name.
- `ephemeral`: a message that only one person can see.

The program asks you to do things on your phone. Then it asks what you saw.
It writes everything into a report file.
The program speaks Ukrainian. Add `-lang en` to a command for English; the commands below have it.

**Never use your real bot.** The program refuses to start if it sees that the token is your real bot's.

## What you need

- Two Telegram accounts. The **first** is yours, and it is the group owner. The **second** is another account.
  Log in to the second account on **one phone only** (no computer, tablet or second phone). The phone needs airplane mode, with Wi-Fi off too while it is on.
- A new, empty test group.
- A new test bot.
- A computer with this project's folder. If you do not have it: on the project's GitHub page choose the branch you were
  told to use, press **Code**, then **Download ZIP**, and unpack it. If you were sent the folder, use that.

## 1. Make a test bot

1. In Telegram, open **@BotFather**.
2. Send `/newbot`. Give it any name, and a username that ends in `bot`.
3. BotFather sends you a long **token**. It is a password. Do not send it to anyone.

## 2. Make a test group

1. Create a new group and add the bot to it.
2. In the group settings, set **Chat history for new members** to **Visible**.
3. Make the bot an admin. Turn on **Invite users via link** and **Manage tags** (the name may differ a little).
4. Create an invite link with **Request admin approval** turned on. You need it for `join`.
   Send this link to the second account in a private message.
5. For `join`, the bot must also be chosen to **process join requests**.
   Look for this in the group settings (join requests or invite links) and in the bot's settings in @BotFather.
   We could not check the exact menu names. The program tells you if this is not done.

## 3. Find the group's number

Send any message in the group. Press it and choose **Copy link**.
The link looks like `https://t.me/c/1234567890/5`.
Take the middle number and put `-100` in front of it: `-1001234567890`.

Below, replace `-1001234567890` with your number.

## 4. Choose how to run the program

Use **one** of the two ways.

- **Go:** install it from <https://go.dev/dl/> (version 1.26 or newer). Then close any terminal that was open and open a new one.
- **Docker:** install Docker Desktop, start it, and wait until it says it is running. You do not need Go.

Now open a terminal in the project folder (the one that has `go.mod` in it):

- **Windows 11:** right-click the folder and choose **Open in Terminal**.
- **Windows 10:** hold **Shift**, right-click the folder and choose **Open PowerShell window here**.
- **macOS:** open **Terminal**, type `cd ` (with a space), drag the folder into the window, press Enter.
- **Linux:** right-click inside the folder and choose **Open in Terminal**.

The first run downloads what it needs. It can stay silent for a few minutes. Wait.

## 5. Give the program the token

Type the command, press Enter, paste the token, press Enter again.

macOS or Linux (the token stays hidden while you paste it):

```bash
read -rs LIVETEST_TOKEN && export LIVETEST_TOKEN
```

Windows PowerShell (**the token is visible** on the screen: close the window when you have finished all tests):

```powershell
$env:LIVETEST_TOKEN = Read-Host "token"
```

## 6. Run the tests

Run them one at a time.
The program first asks: "Is @name your throwaway bot?" Answer `y` only if it is the test bot.

For `join` the second account must **not** be in the group. To get it out, it **leaves the group itself**.
Do not remove it: removing bans it. If you did, take it off **Removed users** in the group settings.
For `tag` and `ephemeral` the second account must **be** in the group.

### With Go

```bash
go run ./scripts/livetest join -group -1001234567890 -lang en
```

```bash
go run ./scripts/livetest tag -group -1001234567890 -lang en
```

```bash
go run ./scripts/livetest ephemeral -group -1001234567890 -lang en
```

### With Docker

```bash
docker run --rm -it --init -e LIVETEST_TOKEN -v "${PWD}:/src" -w /src golang:1.26 go run ./scripts/livetest join -group -1001234567890 -lang en
```

```bash
docker run --rm -it --init -e LIVETEST_TOKEN -v "${PWD}:/src" -w /src golang:1.26 go run ./scripts/livetest tag -group -1001234567890 -lang en
```

```bash
docker run --rm -it --init -e LIVETEST_TOKEN -v "${PWD}:/src" -w /src golang:1.26 go run ./scripts/livetest ephemeral -group -1001234567890 -lang en
```

### A different page for `join`

The program shows `https://example.com` to the person who asks to join.
To show another page, add `-url` with an `https` address:

```bash
go run ./scripts/livetest join -group -1001234567890 -lang en -url https://example.org
```

## While it runs

- Read each step and do it. Then answer.
- Answer `y` (yes) or `n` (no) and press Enter.
- Do not type people's names in your answers.
- While it says "Waiting...", type `s` and press Enter to skip that step.
- **Ctrl+C** stops the program. It tidies up and still writes the report.
- In the offline part of `ephemeral`, you have 10 seconds to switch on airplane mode on the second phone.
  When the program says so, switch it off again.
- If it says a join request could not be answered, accept or decline it by hand, then press Enter.

## What to send back

Each run makes a file like `livetest-join-20260101-120000.txt` in the project folder.
Send all three files. The program prints where each one is.
The files have no token and no names, only ID numbers. Please look through them before you send them.

---

# livetest (українською)

Ця маленька програма вручну перевіряє три функції Telegram: у тестовій групі, з тестовим ботом.
Жоден автоматичний тест не може довести, що вони працюють.

- `join`: перевірка людей, які подають заявку на вступ.
- `tag`: маленька позначка біля імені учасника.
- `ephemeral`: повідомлення, яке бачить лише одна людина.

Програма просить вас щось зробити в телефоні, а потім питає, що ви побачили.
Усе це вона записує у файл звіту.
Програма пише українською. Щоб вона писала англійською, додайте до команди `-lang en`.

**Ніколи не використовуйте справжнього бота.** Програма не запуститься, якщо побачить, що це токен вашого справжнього бота.

## Що потрібно

- Два акаунти Telegram. **Перший** — ваш, він власник групи. **Другий** — будь-який інший.
  У другий акаунт увійдіть **лише на одному телефоні** (без комп'ютера, планшета чи другого телефона). На телефоні має бути режим польоту. У режимі польоту Wi-Fi теж має бути вимкнений.
- Нова порожня тестова група.
- Новий тестовий бот.
- Комп'ютер із папкою цього проєкту. Якщо її немає: на сторінці проєкту на GitHub виберіть гілку, яку вам назвали,
  натисніть **Code**, потім **Download ZIP** і розпакуйте архів. Якщо папку вам надіслали, користуйтеся нею.

## 1. Створіть тестового бота

1. Відкрийте в Telegram **@BotFather**.
2. Надішліть `/newbot`. Придумайте назву та ім'я користувача, що закінчується на `bot`.
3. BotFather надішле довгий **токен**. Це пароль. Нікому його не надсилайте.

## 2. Створіть тестову групу

1. Створіть нову групу й додайте туди бота.
2. У налаштуваннях групи зробіть **історію чату видимою** для нових учасників.
3. Зробіть бота адміном. Увімкніть права **запрошувати за посиланням** і **керувати тегами** (назви можуть трохи відрізнятися).
4. Створіть посилання-запрошення з увімкненим **схваленням адміністратором**. Воно потрібне для `join`.
   Надішліть це посилання другому акаунту в особисті повідомлення.
5. Для `join` бота також треба призначити **обробляти заявки на вступ**.
   Пошукайте це в налаштуваннях групи (заявки на вступ або посилання-запрошення) та в налаштуваннях бота в @BotFather.
   Точних назв меню ми перевірити не могли. Якщо цього не зроблено, програма скаже.

## 3. Дізнайтеся номер групи

Надішліть у групу будь-яке повідомлення. Натисніть на нього й виберіть **Копіювати посилання**.
Посилання виглядає так: `https://t.me/c/1234567890/5`.
Візьміть середнє число й допишіть перед ним `-100`: `-1001234567890`.

Далі замість `-1001234567890` пишіть свій номер.

## 4. Виберіть, як запускати програму

Потрібен **один** із двох способів.

- **Go:** встановіть із <https://go.dev/dl/> (версія 1.26 або новіша). Потім закрийте відкриті термінали й відкрийте новий.
- **Docker:** встановіть Docker Desktop, запустіть його й дочекайтеся, поки він покаже, що працює. Go тоді не потрібен.

Тепер відкрийте термінал у папці проєкту (у тій, де лежить файл `go.mod`):

- **Windows 11:** клацніть папку правою кнопкою й виберіть **Відкрити в Терміналі**.
- **Windows 10:** утримуючи **Shift**, клацніть папку правою кнопкою й виберіть **Відкрити вікно PowerShell тут**.
- **macOS:** відкрийте **Термінал**, введіть `cd ` (з пробілом), перетягніть папку у вікно й натисніть Enter.
- **Linux:** клацніть правою кнопкою всередині папки й виберіть **Відкрити в терміналі**.

Під час першого запуску завантажується все потрібне. Кілька хвилин на екрані може нічого не з'являтися. Зачекайте.

## 5. Передайте програмі токен

Введіть команду, натисніть Enter, вставте токен і знову натисніть Enter.

macOS або Linux (токен не видно, коли ви його вставляєте):

```bash
read -rs LIVETEST_TOKEN && export LIVETEST_TOKEN
```

Windows PowerShell (**токен буде видно** на екрані: закрийте вікно, коли закінчите всі тести):

```powershell
$env:LIVETEST_TOKEN = Read-Host "token"
```

## 6. Запустіть тести

Запускайте по одному.
Спершу програма питає: «Це ваш тестовий бот — @name?» Відповідайте «так», лише якщо це тестовий бот.

Для `join` другого акаунта **не має бути** в групі. Якщо він уже там, нехай **сам вийде** з групи.
Не видаляйте його: видалення банить. Якщо вже видалили, приберіть його зі списку **«Видалені користувачі»** в налаштуваннях групи.
Для `tag` і `ephemeral` другий акаунт **має бути** в групі.

### Через Go

```bash
go run ./scripts/livetest join -group -1001234567890
```

```bash
go run ./scripts/livetest tag -group -1001234567890
```

```bash
go run ./scripts/livetest ephemeral -group -1001234567890
```

### Через Docker

```bash
docker run --rm -it --init -e LIVETEST_TOKEN -v "${PWD}:/src" -w /src golang:1.26 go run ./scripts/livetest join -group -1001234567890
```

```bash
docker run --rm -it --init -e LIVETEST_TOKEN -v "${PWD}:/src" -w /src golang:1.26 go run ./scripts/livetest tag -group -1001234567890
```

```bash
docker run --rm -it --init -e LIVETEST_TOKEN -v "${PWD}:/src" -w /src golang:1.26 go run ./scripts/livetest ephemeral -group -1001234567890
```

### Інша сторінка для `join`

Людині, яка подає заявку, програма показує `https://example.com`.
Щоб показати іншу сторінку, додайте `-url` з адресою `https`:

```bash
go run ./scripts/livetest join -group -1001234567890 -url https://example.org
```

## Під час роботи

- Прочитайте крок і виконайте його. Потім відповідайте.
- Відповідайте `так` або `ні` (чи `y` або `n`) і натискайте Enter.
- Не пишіть у відповідях імен людей.
- Коли програма пише «Чекаю...», введіть `s` і натисніть Enter, щоб пропустити цей крок.
- **Ctrl+C** зупиняє програму. Вона прибере за собою й усе одно запише звіт.
- В офлайн-частині `ephemeral` у вас є 10 секунд, щоб увімкнути режим польоту на другому телефоні.
  Коли програма скаже, вимкніть режим польоту.
- Якщо на заявку не вдалося відповісти, прийміть або відхиліть її вручну й натисніть Enter.

## Що надіслати назад

Кожен запуск створює в папці проєкту файл на зразок `livetest-join-20260101-120000.txt`.
Надішліть усі три файли. Програма показує, де лежить кожен.
У файлах немає токена та імен, лише числові ID. Перед надсиланням перегляньте їх.
