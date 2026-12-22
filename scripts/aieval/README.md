# aieval

Measures the AI providers the bot uses on examples you label. It starts no bot and opens no
database, and it does not read `.env`.

## spam

What would each cutoff of the AI spam filter delete?

Write one JSON object per line into a file under `aieval-data/` at the repository root (git-ignored:
these are members' messages):

```json
{"text": "Заробіток від 500$ на тиждень, пиши в особисті", "label": "spam", "language": "uk"}
{"text": "о котрій завтра зустріч?", "label": "good", "language": "uk"}
```

`label` is `spam` or `good`. `language` is the language of the message; `uk`, `ru` and `en` get
their own tables and everything else is counted as `other`.

```bash
go run ./scripts/aieval spam -in aieval-data/spam.jsonl                      # says how many requests, sends nothing
TYPESAFE_API_KEY=... go run ./scripts/aieval spam -in aieval-data/spam.jsonl -yes
TYPESAFE_API_KEY=... go run ./scripts/aieval spam -in aieval-data/spam.jsonl -model jev-1.13.0 -yes
```

`-yes` sends every text to TypeSafe, one request per line, one at a time, under your API account.
`-model` defaults to `jev-latest`, not to `AISPAM_MODEL`. The answering version is printed: that is
the value to pin in `AISPAM_MODEL`.

For each cutoff from 0.30 to 0.95 the tables show the spam caught and the good messages lost. The
line "bot today" judges every example at the cutoff the bot itself would use: 0.80 for a message
TypeSafe reads as English and 0.90 otherwise. A language with fewer than 20 examples is marked as
too few.

`/exportspam` in the bot's private chat (developer team) sends the texts that admins marked in
groups with **Help improve the spam filter** on, in this format. Save the file under `aieval-data/`.

A request is retried as the bot retries it: once, on a 429 or a 5xx, when the wait is at most 2 s.
A request that still fails is counted and left out of the rates. A refused key (401, 403) stops the run.

Read the numbers as an estimate. The tool asks the bot's own questions, but each text goes alone, as
from a member first seen 30 days ago with no warns, in a group whose language is the line's: no group title, description, rules, quoted text,
earlier messages, forward or reply flag, and no links hidden behind words.
