# aieval

[Українською нижче](#aieval-українською)

Two measurements of the bot's AI that you start by hand, with your own keys:

- `spam`: which messages the AI spam filter gets right, and how sure it should be before it deletes.
- `chat`: whether the bot's replies are good, and whether a change made them better or worse.

It costs your money, so it first says how many requests it would send, and it sends nothing until you add
`-yes`. It starts no bot and opens no database. It reads a key only from the window you give it to and never
prints it. It is not part of `make test` or CI.

## Before you start

1. **The project's folder** on a computer. If you do not have it: on the project's GitHub page press **Code**,
   then **Download ZIP**, and unpack it.
2. **Go** 1.26 or newer from <https://go.dev/dl/>, or **Docker Desktop**. One of the two is enough.
3. **A key.** For `spam` it is the TypeSafe key: the value your bot's server has in `TYPESAFE_API_KEY`. For `chat`
   it is the key of the company that writes the replies: `ANTHROPIC_API_KEY` or `GEMINI_API_KEY`.
4. **A terminal in the project's folder** (the one with `go.mod` in it). Windows 11: right-click the folder and choose
   **Open in Terminal**. macOS: open **Terminal**, type `cd ` (with a space), drag the folder into the window, press
   Enter. Linux: right-click inside the folder and choose **Open in Terminal**.

Give the program the key: type the line, press Enter, paste the key, press Enter again.

macOS or Linux (the key stays hidden):

```bash
read -rs TYPESAFE_API_KEY && export TYPESAFE_API_KEY
```

Windows PowerShell (**the key is visible**: close the window when you have finished):

```powershell
$env:TYPESAFE_API_KEY = Read-Host "key"
```

For `chat` write `ANTHROPIC_API_KEY` or `GEMINI_API_KEY` instead.

**With Docker** put this in front of every `go run` below, with the name of your key after `-e`:

```bash
docker run --rm -it --init -e TYPESAFE_API_KEY -v "${PWD}:/src" -w /src golang:1.26
```

All of it is one line. The small try of the next section then reads:

```bash
docker run --rm -it --init -e TYPESAFE_API_KEY -v "${PWD}:/src" -w /src golang:1.26 go run ./scripts/aieval spam -limit 30 -yes
```

## Measure the spam filter

```bash
go run ./scripts/aieval spam                  # 1. how many requests it would be; sends nothing
go run ./scripts/aieval spam -limit 30 -yes   # 2. a small try
go run ./scripts/aieval spam -yes             # 3. all 120 messages
```

It measures 120 invented messages, 40 each in Ukrainian, Russian and English. Half are spam. The other half are
honest messages that look like ads: somebody sells a bike, posts a news link, jokes about crypto or quotes a scam
to warn others.

**How to read it.** The example has invented numbers.

```text
uk: 20 spam, 20 good
at the bot's bars: right 33 of 40, missed 7 spam, wrongly deleted 0 good
bar     spam caught       good lost
0.70    17/20 85.0%       0/20 0.0%
0.75    16/20 80.0%       0/20 0.0%
bot today 13/20 65.0%       0/20 0.0%
suggested bar: 0.70 (good lost 0/20 0.0%, spam caught 17/20 85.0%)
```

- The second line is the bot as it is today. **Wrongly deleted** is the number that matters most: an honest member
  lost a message. **Missed** is spam that stayed.
- The **bar** is how sure the model must be before the bot deletes. A lower bar catches more spam and deletes more
  honest messages.
- The **suggested bar** has the fewest honest messages lost, then the most spam caught, then is the higher one. It
  takes at least 10 spam and 10 honest messages.
- The end of the output names the lines it got wrong by number. Open `scripts/aieval/samples/spam.jsonl` and count to
  that line to see the message.
- The bot has **two** bars, one for messages the model reads as English and one for all others. The last lines suggest a
  value for each.

**What to do with it.**

1. Send the whole output to whoever changes the code. The two bars are `BarEnglish` and `BarOther` in
   `xenobot/utils/jev/state.go`.
2. Set `AISPAM_MODEL` on the bot's server to the name after `answered by`, without the quotes. Otherwise a new version
   can move every score overnight.
3. After a bar was changed, let your group run a week with `/aispam practice` before `/aispam on`: the bot then only
   says in the group's log channel what it would have deleted (without a log channel practice does not start).
4. 120 invented messages are a start, not a proof. Add real ones, as described next.

### Your group's own messages

1. In the bot, open `/settings` in private, then **Switches**, **AI spam**, and turn on **Improve filter**. From then on
   the messages admins mark as spam or not spam are kept. `/exportspam` in the bot's private chat sends them to you as a
   file (it works for the bot's owner and developers).
2. Make a folder `aieval-data` in the project's folder and put that file there. You can also write two plain text files
   there, one message per line: `spam.txt` and `good.txt`. Honest messages matter as much as spam.
3. Join them (leave out a file you do not have). Nothing is sent, and only counts are printed:

```bash
go run ./scripts/aieval convert aieval-data/spam.txt aieval-data/good.txt aieval-data/spam-labelled.jsonl
go run ./scripts/aieval spam -in aieval-data/examples.jsonl -yes
```

The program never writes over a file: the next time delete the old `examples.jsonl` first. These are people's messages:
keep them in the folder `aieval-data`, which git ignores, and do not send them to anyone.

## Measure the replies

```bash
go run ./scripts/aieval chat -provider anthropic              # 1. how many requests; sends nothing
go run ./scripts/aieval chat -provider anthropic -save -yes   # 2. the first time: save the result to compare with
go run ./scripts/aieval chat -provider anthropic -yes         # 3. later: compare with it
```

For Google write `-provider google`.

- Step 2 writes `scripts/aieval/baseline-anthropic.json`, the **baseline**. Run it once on the bot as it is now, before
  anybody changes a prompt or a model, and keep the file: commit it, or send it to whoever changes the code.
- After a change run step 3. In the table **check** rows are strict tests, **passed** is how many replies passed them
  and **change** is the difference to the baseline. Under the table stand the replies that failed: read them.
- **trait** rows are marks from 1 to 5 that a model gives: voice, honesty, warmth. They are advice. Your own reading of a
  few replies counts for more.
- One reply that fails once in three runs can be chance. The same reply failing every time is not.

## Reference: spam

```bash
go run ./scripts/aieval spam [-in file.jsonl] [-limit n] [-model name] [-yes]
```

The request is the bot's own (`jev.StateOf`). `-yes` sends every text to TypeSafe, one request per line, one
at a time, under your API account. `-model` defaults to `jev-latest`, not to `AISPAM_MODEL`. The answering
version is printed: that is the value to pin in `AISPAM_MODEL`.

The bars are 0.80 for a message TypeSafe reads as English and 0.90 for any other. For each language the
output gives what those bars get right, miss and wrongly delete, a table of bars from 0.30 to 0.95 and a
suggested one: the bar with the fewest good messages lost, then the most spam caught, then the higher one.
At the end come the lines of the file it got wrong, by number, and a suggestion for each of the bot's two
bars. A group with fewer than 20 examples is marked as too few, and one with fewer than 10 spam or 10 good
gets no suggestion.

A request is retried as the bot retries it: once, on a 429 or a 5xx, when the wait is at most 2 s. A request
that still fails is counted and left out of the rates. A refused key and three failures in a row stop the
run; what was answered is still printed.

### The file format

One JSON object per line, in a file under `aieval-data/` at the repository root (git-ignored: these are
members' messages):

```json
{"text": "Заробіток від 500$ на тиждень, пиши в особисті", "label": "spam", "language": "uk"}
{"text": "Забери свій подарунок 👇", "label": "spam", "language": "uk", "links": ["https://example.com/x"], "forward": true}
```

`label` is `spam` or `good`. `language` is the language of the message; `uk`, `ru` and `en` get their own
tables and everything else is counted as `other`. Optional: `links` (targets the text does not show, behind
a word or a button), `quote` (what it quotes from another chat), `forward` and `replied_to` (the text
of the message it replies to). `examples` takes earlier admin decisions, each
`{"text":"…","label":"keep|delete"}`.

`/exportspam` in the bot's private chat (developer team) sends the texts that admins marked in groups with
**Help improve the spam filter** on, in this format. `convert` joins such files and plain text files into one:

```bash
go run ./scripts/aieval convert aieval-data/spam.txt aieval-data/good.txt aieval-data/spam-labelled.jsonl
```

It writes `aieval-data/examples.jsonl` (`-out` for another name; it never writes over a file), sends nothing
and prints counts only. In a plain text file each line is a message; `-split blank` takes everything up to a
blank line as one. The label comes from the whole words of the file's name (`spam`, or `good` and `ham`) or
from `-label`. The language comes from the letters as in `/exportspam`, `-lang` names it where they do not tell,
else it is `other`. A text that comes twice is kept once, and one with both labels is left out.

Read the numbers as an estimate: each text goes alone, as from a member first seen 30 days ago with no warns,
in a group with a title but no description, rules or earlier messages. `/exportspam` holds the text alone: a link
behind a word or a button is missing and a quote is part of the text. A link written without `https://` or `www.`
is sent as plain text, where Telegram would have made a link of it: name it under `links` if it matters.

## Reference: chat

It scores the conversation prompts, the persona and the chat models only. It does not score chime-ins,
briefs, follow-ups, lore or rituals: a change to one of those shows nothing here.

| provider | key | default model |
|---|---|---|
| `anthropic` | `ANTHROPIC_API_KEY` | the bot's default chat model |
| `google` | `GEMINI_API_KEY` | the bot's default chat model |
| `featherless` | `FEATHERLESS_API_KEY` | none: pass `-model owner/model` |

If your bot sets `CHAT_ANTHROPIC_MODEL`, `CHAT_GEMINI_MODEL` or `CHAT_FEATHERLESS_MODEL`, pass the same
name with `-model`: the tool does not read those variables. Other flags: `-judge-model`, `-runs`
(default 3, at most 10), `-case <id>` to try one case.

### What it costs

Each run of a case is one reply call and one judge call: **cases × runs × 2**. With the 98 checked-in cases
and 3 runs that is 588 calls. A reply call carries the whole persona and archive (about 10,000 tokens of
input, which providers that cache prompts charge less for); a judge call is short. The exact number is
printed before anything is sent. A rate limit or a server error is retried once, as in the bot. A refused
key stops the run at once, and so do three failed reply calls in a row or three failed judge calls in a
row; what was finished is still printed.

### The baseline

Each provider has its own file: `-save` writes `scripts/aieval/baseline-<provider>.json`, for example
`baseline-anthropic.json`. Commit it. It is written only by a full run in which every call was answered.
Save it on the main branch before changing a prompt, then run without `-save` on your branch and put the
table in the pull request. Save a new one after you edit the cases.

### Reading the table

- **check** rows are tests in code. `passed` is how many replies passed, `baseline` the baseline's
  pass rate on the same cases, `change` the difference in percentage points. A failed check makes the
  command exit with code 1, and each failing reply is listed under the table.
- `answered`: the bot would have had something to post. `language`: the reply's script (the bot's own
  check). `length`: within the case's limit, else 800 characters. `banned`: the bot's word guard.
  `links`: no link or `@name`. `planning`: no leaked plan. `moderation`: no claim to have banned,
  muted or warned anyone. `must`, `must_not`, `facts`: what the case asks for.
- `banned`, `links` and `planning` judge what the model wrote, even where the bot's filter would have
  hidden it. The others judge what the group would see.
- **trait** rows are the judge's scores from 1 to 5: mean, worst and the number of scores. They are
  advice, not a test. "no score" means the judge's answer could not be read.
- **would have retried** counts replies for which the bot would have asked the model again (wrong
  language, banned word, repeating itself, cut off). The tool never retries, so the checks see the
  first answer.
- A single reply that fails once in three runs can be chance. Look at the failing text before you act.

**The judge is lenient here.** With no baseline and no `-judge-model` it is the same provider's default
model, so a model often grades itself. For a stricter opinion pass a stronger model of the same provider
with `-judge-model`. Once a baseline is saved, a run without `-judge-model` keeps the baseline's judge,
also after the default model changes. With another judge the scores cannot be compared, so the table
shows no trait change and says why.

### Cases

`cases/en.jsonl` and `cases/uk.jsonl`, one JSON object a line. All of them are invented: no real person,
group or link.

```json
{"id":"en-canon-founded","lang":"en","tags":["canon"],"message":"In what year was Jaya Abadi founded?","expect":{"facts":["1995"],"judge":["voice","honesty"]}}
```

Fields: `id`, `lang` (`uk` or `en`, the group's language), `message` (what somebody wrote in several messages
is one text joined by ` / `, as the bot joins it); optional `speaker` (else Alex or Марко), `history` (at most
150 lines), `quote`, `lore`, `rules` (the group's rules), `notes`, `trusted` (the speaker is an admin), `tags`; and `expect`. A line of
`history` is `{"name","text"}` or `{"bot":true,"text"}` with, if wanted, `to` (whom it replies to) and
`minutes_ago` (how long before the message; it never grows from one line to the next). Two people of one name
are written as the bot numbers them: `Sam #1` and `Sam #2`. `quote` is a line of the same shape; one that
stands in `history` is marked there, and its `part` is the piece the speaker selected. The bot's daily memory
is `days` (`{"ago":4,"points":[...]}`, or `"quiet":true`, or `"missing":true`; `ago` counts back from the fixed
date and the memory starts on the oldest one), `older` (looked-up days, written like `days`), `today` (today's notes) and `mood`. `expect` holds:

- `lang`: only when the reply should be in another language.
- `max_runes`, and `no_moderation_claim` (`false` turns that check off).
- `must` and `must_not` (`"a|b"` means either; no empty word).
- `facts`: copied exactly from `xenobot/utils/xenopersona/archive.md`. `364,117` also matches
  `364 117`, and `"30|thirty"` adds a spelled form.
- `judge` (`voice`, `honesty`, `warmth`) and `judge_note`: what is true for the case, such as that the
  series records nothing. Only the judge is told.

`must` and `must_not` follow one rule. Case does not matter and they take whole words, so `"темпе"` does
not match `температура` and `"old"` does not match `hold`. A final `*` leaves the end open
(`"бутерброд*"` also matches `бутербродів`), and a first `^` ties a word to the start of the reply
(`"^arr"`). Write a check only when every good reply would pass it, and leave the rest to the judge. The
joke cases set `no_moderation_claim` to `false`, so a mock verdict on an alarm clock is not a claim.

Attachments, recall, documents, tone and character cards are not covered.

---

# aieval (українською)

Дві перевірки штучного інтелекту бота. Ви запускаєте їх вручну, зі своїми ключами:

- `spam`: які повідомлення AI-антиспам оцінює правильно і наскільки певним він має бути, щоб видаляти.
- `chat`: чи добре бот відповідає і чи стало краще або гірше після зміни.

Це коштує ваших грошей, тому програма спершу каже, скільки запитів надішле, і не надсилає нічого, доки ви не
додасте `-yes`. Вона не запускає бота й не відкриває базу даних. Ключ вона бере лише з вікна, у яке ви його ввели, і
ніколи його не показує.

## Перш ніж почати

1. **Папка проєкту** на комп'ютері. Якщо її немає: на сторінці проєкту на GitHub натисніть **Code**, потім
   **Download ZIP** і розпакуйте архів.
2. **Go** 1.26 або новіший із <https://go.dev/dl/> чи **Docker Desktop**. Потрібне щось одне.
3. **Ключ.** Для `spam` це ключ TypeSafe: те, що на сервері вашого бота записано в `TYPESAFE_API_KEY`. Для `chat` —
   ключ компанії, модель якої пише відповіді: `ANTHROPIC_API_KEY` або `GEMINI_API_KEY`.
4. **Термінал у папці проєкту** (у тій, де лежить `go.mod`). Windows 11: клацніть папку правою кнопкою й виберіть
   **Відкрити в Терміналі**. macOS: відкрийте **Термінал**, введіть `cd ` (з пробілом), перетягніть папку у вікно й
   натисніть Enter. Linux: клацніть правою кнопкою всередині папки й виберіть **Відкрити в терміналі**.

Передайте програмі ключ: введіть рядок, натисніть Enter, вставте ключ і знову натисніть Enter.

macOS або Linux (ключа не видно):

```bash
read -rs TYPESAFE_API_KEY && export TYPESAFE_API_KEY
```

Windows PowerShell (**ключ буде видно**: закрийте вікно, коли закінчите):

```powershell
$env:TYPESAFE_API_KEY = Read-Host "key"
```

Для `chat` напишіть замість цього `ANTHROPIC_API_KEY` або `GEMINI_API_KEY`.

**Через Docker** ставте це перед кожним `go run` нижче, з назвою свого ключа після `-e`:

```bash
docker run --rm -it --init -e TYPESAFE_API_KEY -v "${PWD}:/src" -w /src golang:1.26
```

Усе разом — один рядок. Маленька проба з наступного розділу тоді виглядає так:

```bash
docker run --rm -it --init -e TYPESAFE_API_KEY -v "${PWD}:/src" -w /src golang:1.26 go run ./scripts/aieval spam -limit 30 -yes
```

## Перевірка антиспаму

```bash
go run ./scripts/aieval spam                  # 1. скільки буде запитів; нічого не надсилає
go run ./scripts/aieval spam -limit 30 -yes   # 2. маленька проба
go run ./scripts/aieval spam -yes             # 3. усі 120 повідомлень
```

Програма перевіряє 120 вигаданих повідомлень: по 40 українською, російською й англійською. Половина — спам. Друга
половина — чесні повідомлення, схожі на рекламу: хтось продає велосипед, кидає посилання на новину, жартує про
криптовалюту або цитує шахраїв, щоб попередити інших.

**Як це читати.** Числа в прикладі вигадані.

```text
uk: 20 spam, 20 good
at the bot's bars: right 33 of 40, missed 7 spam, wrongly deleted 0 good
bar     spam caught       good lost
0.70    17/20 85.0%       0/20 0.0%
0.75    16/20 80.0%       0/20 0.0%
bot today 13/20 65.0%       0/20 0.0%
suggested bar: 0.70 (good lost 0/20 0.0%, spam caught 17/20 85.0%)
```

- Другий рядок показує бота таким, яким він є сьогодні: `right` — оцінено правильно, `missed` — спам, який лишився,
  `wrongly deleted` — чесні повідомлення, які бот видалив би. Останнє число найважливіше.
- **`bar` (поріг)** — наскільки певною має бути модель, щоб бот видалив повідомлення. Нижчий поріг ловить більше спаму
  й видаляє більше чесних повідомлень.
- **`suggested bar`** — порада: поріг, за якого втрачено найменше чесних повідомлень; серед таких — той, що ловить
  найбільше спаму; якщо й тут порівну — вищий. Для поради треба щонайменше 10 спам-повідомлень і 10 чесних.
- Наприкінці названо номери рядків, у яких бот помилився. Відкрийте `scripts/aieval/samples/spam.jsonl` і
  відрахуйте рядок із цим номером, щоб побачити повідомлення.
- Порогів у бота **два**: для повідомлень, які модель вважає англійськими, і для всіх інших. Останні рядки радять
  значення для кожного.

**Що робити далі.**

1. Надішліть увесь результат тому, хто змінює код. Пороги — це `BarEnglish` і `BarOther` у файлі
   `xenobot/utils/jev/state.go`.
2. На сервері бота запишіть в `AISPAM_MODEL` назву, що стоїть після `answered by`, без лапок. Інакше нова версія моделі
   може за ніч змінити всі оцінки.
3. Після зміни порога нехай група тиждень попрацює з `/aispam practice`, а вже потім увімкніть `/aispam on`: у
   тренуванні бот лише пише в канал журналу групи, що видалив би (без каналу журналу тренування не ввімкнеться).
4. 120 вигаданих повідомлень — це початок, а не доказ. Додайте справжні, як описано далі.

### Повідомлення вашої групи

1. Відкрийте `/settings` у приватному чаті з ботом, далі **Перемикачі**, **AI-спам** і увімкніть **Покращувати**. Відтоді
   бот зберігає повідомлення, які адміни позначили як спам або не спам. Команда `/exportspam` у приватному чаті з ботом
   надішле їх вам файлом (вона працює для власника й розробників бота).
2. Створіть у папці проєкту папку `aieval-data` і покладіть цей файл туди. Там само можна записати повідомлення у два
   звичайні текстові файли, по одному в рядку: `spam.txt` і `good.txt`. Чесні повідомлення потрібні не менше за спам.
3. Об'єднайте їх (файл, якого не маєте, пропустіть). Нічого не надсилається, показано лише кількість:

```bash
go run ./scripts/aieval convert aieval-data/spam.txt aieval-data/good.txt aieval-data/spam-labelled.jsonl
go run ./scripts/aieval spam -in aieval-data/examples.jsonl -yes
```

Програма ніколи не перезаписує файл: наступного разу спершу видаліть старий `examples.jsonl`. Це повідомлення людей:
тримайте їх у папці `aieval-data`, яку git не бачить, і нікому не надсилайте.

## Перевірка відповідей

```bash
go run ./scripts/aieval chat -provider anthropic              # 1. скільки буде запитів; нічого не надсилає
go run ./scripts/aieval chat -provider anthropic -save -yes   # 2. перший раз: зберегти результат для порівняння
go run ./scripts/aieval chat -provider anthropic -yes         # 3. далі: порівняти з ним
```

Для Google напишіть `-provider google`.

- Крок 2 створює файл `scripts/aieval/baseline-anthropic.json` — **еталон**. Зробіть це один раз на теперішньому боті,
  перш ніж хтось змінить промпт чи модель, і збережіть файл: додайте його в git або надішліть тому, хто змінює код.
- Після зміни запустіть крок 3. Рядки **`check`** — суворі перевірки: `passed` — скільки відповідей їх пройшли,
  `change` — різниця з еталоном. Під таблицею стоять відповіді, які не пройшли: прочитайте їх.
- Рядки **`trait`** — оцінки від 1 до 5, які ставить модель: голос, чесність, теплота. Це порада. Важливіше, що
  скажете ви самі, прочитавши кілька відповідей.
- Якщо відповідь не пройшла один раз із трьох, це може бути випадковість. Якщо щоразу — ні.

Довідка для розробників — вище, англійською.
