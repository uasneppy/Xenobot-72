# aieval

Measures the AI providers the bot uses: the conversation prompts on synthetic cases (`chat`) and the
spam filter on examples you label (`spam`). It starts no bot and opens no database, and it does not
read `.env`: keys come from environment variables only and are never printed. Nothing is sent without
`-yes`. It is not part of `make test` or CI.

## chat

Did a change to a prompt, the persona or a default model make replies better or worse?

It scores the conversation prompts, the persona and the chat models only. It does not score chime-ins,
briefs, follow-ups, lore or rituals: a change to one of those shows nothing here.

Run it from the repository root:

```bash
go run ./scripts/aieval chat -provider anthropic                    # says how many calls, sends nothing
ANTHROPIC_API_KEY=... go run ./scripts/aieval chat -provider anthropic -save -yes   # first run: save the baseline
ANTHROPIC_API_KEY=... go run ./scripts/aieval chat -provider anthropic -yes         # later: compare with it
```

| provider | key | default model |
|---|---|---|
| `anthropic` | `ANTHROPIC_API_KEY` | the bot's default chat model |
| `google` | `GEMINI_API_KEY` | the bot's default chat model |
| `featherless` | `FEATHERLESS_API_KEY` | none: pass `-model owner/model` |

If your bot sets `CHAT_ANTHROPIC_MODEL`, `CHAT_GEMINI_MODEL` or `CHAT_FEATHERLESS_MODEL`, pass the same
name with `-model`: the tool does not read those variables. Other flags: `-judge-model`, `-runs`
(default 3, at most 10), `-case <id>` to try one case.

### What it costs

Each run of a case is one reply call and one judge call: **cases × runs × 2**. With the 86 checked-in
cases and 3 runs that is 516 calls. A reply call carries the whole persona and archive (about 10,000
tokens of input, which providers that cache prompts charge less for); a judge call is short. The exact number is printed
before anything is sent. A rate limit or a server error is retried once, as in the bot. A refused key
stops the run at once, and so do three failed reply calls in a row or three failed judge calls in a row;
what was finished is still printed.

### The baseline

Each provider has its own file: `-save` writes `scripts/aieval/baseline-<provider>.json`, for example
`baseline-anthropic.json`. Commit it. It is written only by a full run in which
every call was answered. Save it on the main branch before changing a prompt, then run without `-save`
on your branch and put the table in the pull request. Save a new one after you edit the cases.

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
40 lines), `quote`, `lore`, `notes`, `trusted` (the speaker is an admin), `tags`; and `expect`. A line of
`history` is `{"name","text"}` or `{"bot":true,"text"}` with, if wanted, `to` (whom it replies to) and
`minutes_ago` (how long before the message; it never grows from one line to the next). Two people of one name
are written as the bot numbers them: `Sam #1` and `Sam #2`. `quote` is a line of the same shape; one that
stands in `history` is marked there, and its `part` is the piece the speaker selected. `expect` holds:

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

Attachments, recall, documents, tone and character cards are not
covered.

## Українською

Перевіряє, чи відповіді бота не погіршилися після зміни промпту, персони чи моделі. Запускайте з
кореня репозиторію. Ключ береться лише зі змінної середовища й ніколи не друкується.

```bash
go run ./scripts/aieval chat -provider anthropic                                    # тільки порахує виклики
ANTHROPIC_API_KEY=... go run ./scripts/aieval chat -provider anthropic -save -yes   # перший раз: зберегти еталон
ANTHROPIC_API_KEY=... go run ./scripts/aieval chat -provider anthropic -yes         # далі: порівняти з еталоном
```

- Без `-yes` нічого не надсилається. Викликів буде: кейси × запуски × 2 (зараз 86 × 3 × 2 = 516).
- Інструмент оцінює лише промпти розмови, персону й моделі чату. Репліки без звертання, стислі
  перекази, нагадування, лор і ритуали він не перевіряє.
- Еталон — окремий файл для кожного провайдера: `scripts/aieval/baseline-<provider>.json`. Додайте його в git; зберігайте з гілки `main` перед
  зміною, а таблицю зі своєї гілки вставте в pull request.
- Рядки `check` — перевірки кодом: `passed` — скільки відповідей пройшли, `change` — різниця з
  еталоном у відсоткових пунктах. Якщо перевірка не пройшла, команда завершується з помилкою, а
  відповідь показано під таблицею.
- Рядки `trait` — оцінки моделі-судді від 1 до 5 (середня й найгірша). Це порада, а не тест.
  За замовчуванням модель оцінює сама себе, тому оцінки поблажливі; сильнішу модель задає
  `-judge-model`. Без цього прапорця суддя той самий, що в еталоні. Якщо суддя інший, зміну оцінок
  не показано.

## spam

Which messages does the AI spam filter get right, and which bar would do better?

Without `-in` it measures `samples/spam.jsonl`: 120 invented messages, 40 each in Ukrainian, Russian and
English, half of them spam and half honest messages that look like ads.

```bash
go run ./scripts/aieval spam                                      # says how many requests, sends nothing
TYPESAFE_API_KEY=... go run ./scripts/aieval spam -limit 30 -yes  # a small try, evenly mixed
TYPESAFE_API_KEY=... go run ./scripts/aieval spam -yes
TYPESAFE_API_KEY=... go run ./scripts/aieval spam -in aieval-data/examples.jsonl -model jev-1.13.0 -yes
```

The request is the bot's own (`jev.StateOf`). `-yes` sends every text to TypeSafe, one request per line, one
at a time, under your API account. `-model` defaults to `jev-latest`, not to `AISPAM_MODEL`. The answering
version is printed: that is the value to pin in `AISPAM_MODEL`.

The bar is how sure the model must be before the bot deletes: 0.80 for a message TypeSafe reads as English
and 0.90 for any other. For each language the output gives what those bars get right, miss and wrongly
delete, a table of bars from 0.30 to 0.95 and a suggested one: the bar with the fewest good messages lost,
then the most spam caught, then the higher one. At the end come the lines of the file it got wrong, by
number, and a suggestion for each of the bot's two bars. A group with fewer than 20 examples is marked as
too few.

A request is retried as the bot retries it: once, on a 429 or a 5xx, when the wait is at most 2 s. A request
that still fails is counted and left out of the rates. A refused key and three failures in a row stop the
run; what was answered is still printed.

### Your own examples

One JSON object per line, in a file under `aieval-data/` at the repository root (git-ignored: these are
members' messages):

```json
{"text": "Заробіток від 500$ на тиждень, пиши в особисті", "label": "spam", "language": "uk"}
{"text": "Забери свій подарунок 👇", "label": "spam", "language": "uk", "links": ["https://example.com/x"], "forward": true}
```

`label` is `spam` or `good`. `language` is the language of the message; `uk`, `ru` and `en` get their own
tables and everything else is counted as `other`. Optional: `links` (targets the text does not show, behind
a word or a button), `quote` (what it quotes from another chat) and `forward`.

`/exportspam` in the bot's private chat (developer team) sends the texts that admins marked in groups with
**Help improve the spam filter** on, in this format. `convert` joins such files and plain text files into one:

```bash
go run ./scripts/aieval convert spam.txt good.txt spam-labelled.jsonl
```

It writes `aieval-data/examples.jsonl` (`-out` for another name; it never writes over a file), sends nothing
and prints counts only. In a plain text file each line is a message; `-split blank` takes everything up to a
blank line as one. The label comes from the whole words of the file's name (`spam`, or `good` and `ham`) or
from `-label`. The language comes from the letters as in `/exportspam`, `-lang` names it where they do not tell,
else it is `other`. A text that comes twice is kept once, and one with both labels is left out.

Read the numbers as an estimate: each text goes alone, as from a member first seen 30 days ago with no warns,
in a group with a title but no description, rules or earlier messages.
