# Phase 61: Daily memory (design)

Status: approved by the owner on 2026-12-29. Nothing is built yet.

Decisions marked **Owner** were made by the owner in the conversation of 2026-12-29. Decisions marked
**P61-nn** are the author's calls, listed at the end; the owner can overturn any of them. Every number is a
constant or package variable chosen by the author, not measured on a live group.

## Intent and why

The owner wants the bot to feel like a member who was there, not one who wakes up fresh every morning.

Today it is blind to the past in three ways:

- The topic summary is one text that keeps being rewritten and drops old threads. Yesterday is gone from it.
- Long-term recall searches 90 days of messages by subject and shared words. "What did we talk about
  yesterday?" has no subject, and "yesterday" is on the list of words the search ignores.
- The bot forgets its own words. They live only in the topic transcript: 12 lines, two hours.

So the bot writes a memory of each day, names the people in it, and uses it when asked about a day and by
itself.

A stored day looks like this:

```
Friday, 25 December
• Olena's cat had surgery and is recovering.               (Olena)
• Taras offered to drive Olena to the vet.                 (Taras, Olena)
• The group moved the board game night to Sunday at 18:00.
• Long argument about pineapple pizza, unresolved.
• I said I would never forgive Taras for the pineapple.    (Taras; the bot's own words)
Mood: worried in the afternoon, silly by midnight.
```

## What success looks like

- "What did we talk about yesterday?", "what was Taras up to on Friday?" and "what did I miss today?" get true,
  specific answers.
- Asked about a day it has no memory of, the bot says so. It never makes one up.
- The bot brings up something from an earlier day when the topic is already there, keeps the opinions it had on
  Monday, and is gentler the morning after a bad evening.
- A person who types `/forgetme`, or leaves, is in no day or month afterwards, and somebody who never wants to be
  written about can say so once.

## Goals

1. A memory of each day, written during the day and compressed at its end (**Owner**: approach 1).
2. Memories name people (**Owner**).
3. The bot uses past days in replies, chime-ins and the morning line (**Owner**).
4. Haiku writes the memories; the owner's existing setting keeps choosing the conversation model (**Owner**).
5. Much more context in every reply (**Owner**).
6. It remembers itself: its own words go into the day (**Owner**).
7. Yesterday colours today: one line of mood per day (**Owner**).
8. It follows the group's plans (**Owner**).
9. It remembers for years: old days fold into months (**Owner**).

## Non-goals

- No memory across groups, in private chats, in channels or in Staff Groups.
- No moderation decision ever reads a memory.
- Briefs, `/judge`, reactions, polls and the weekly digest do not read memories in this build.
- The existing background jobs (topic summary, lore, member notes, picture descriptions) keep their models.
- No search of memories by meaning. The last week is always in view, and older days are found by date or words.
- Memories are never exported, imported or copied to another group.

## Anti-goals (failure even if it works)

- It reads as surveillance: the bot recites who said what, or says it keeps a diary when nobody asked. (Asked
  directly, it answers honestly.)
- It embarrasses somebody: a quarrel, a private matter or a mistake brought up in front of everyone.
- It invents a day, a quote or a plan.
- A forgotten, deleted or `/aiforget`-ed message comes back through a day, a month or a plan.
- A member's old message becomes an instruction the bot follows later.
- The bot sinks in old topics and answers last week's conversation.

## How it was decided: approaches

| Approach | Trade-off |
|---|---|
| **1. Notes during the day, one compression at 04:00 (chosen by the owner)** | The most accurate and the easiest to clean up per person. About four calls a day for a group with 500 messages. |
| 2. One running text, frozen at 04:00 | One call fewer, but every rewrite loses a little, and it is hard to say who each sentence is about. |
| 3. Nothing stored, look the day up when asked | Free until asked, but slow, works only with long-term recall on, and gives the bot nothing to bring up by itself. |

## The design

### A day

- A day runs from 04:00 to 04:00 in the group's timezone and carries the date it started on, so late-night talk
  belongs to the evening it started in (P61-01).
- There is one memory per group, not per topic. In a forum, all topics feed the same day.
- A day has up to 12 points and one mood line. A point is one sentence of at most 200 characters in the group's
  language. With each point the bot stores who it is about and who wrote the messages it came from (user IDs),
  those messages (message IDs), whether it is about the bot's own words, and whether it is fit for the morning
  line.
- The writer sees numbered lines and numbered people and answers with those numbers; code turns them into IDs.
  Code also adds everybody whose name appears in a point's text, so a point can always be found by person.
- Only people who wrote in the group within reach of the message log are named. Anybody else is "a friend" or
  "someone", because the bot could not find their points again (P61-02). The same goes for somebody who used
  `/forgetme`, left, or asked not to be written about, also when others keep mentioning them: code drops a point
  that names them. For this the bot keeps no extra name: it notes the person's ID for eight days, as long as the
  log reaches, and looks the name up in its list of users. A nickname the bot does not know can still slip through;
  an admin can delete that point.

### Writing it

- **Notes during the day.** After about every 150 logged messages, or 30 messages and four hours since the last
  notes, the bot writes down a few points about what is new. This is what keeps a busy morning safe: the message
  log holds only the group's newest 1000 messages. These notes are also today's memory until the day ends.
- **The end of the day.** Shortly after 04:00 (spread over half an hour across groups) the day's notes and the
  messages not yet covered are merged into the final points and the mood line. The notes are then deleted.
- **A quiet day** with fewer than 10 messages makes no call. It is stored as "hardly anybody wrote", so the bot
  can say that (P61-03).
- **When the writer fails,** the end of the day is tried again every few minutes, a handful of times. If it never
  works, the notes stay as that day's memory. After downtime, every day the log still covers is closed late.
- **Turning it on** also writes the past days the message log still covers in full, at most seven, so the bot
  remembers something from the first minute (P61-04).

What the writer keeps and leaves out:

- Keeps: what happened, what was decided, plans, news people shared, running jokes, what the bot itself said that
  is worth standing by.
- Leaves out what the bot already leaves out of its notes about members: health, religion, politics, sexuality,
  ethnicity, crime, money, addresses, contact details, links, IDs, slurs, and anything phrased as an instruction
  to the bot. (A pet's operation is fine. A person's is not.)
- Describes a quarrel neutrally, without blame and without quoting insults.
- Never adds what the messages do not say.

Code checks every point the same way the summary and the notes are checked today (links, handles, long numbers,
instructions, blocked words) and drops the ones that fail. The rest of the day is kept.

### The model

- A new environment variable, `CHAT_MEMORY_MODEL`, names a Claude model and defaults to `claude-haiku-5-5`. It
  follows the name rules and the fallback of `CHAT_ANTHROPIC_MODEL`, which is unchanged and still chooses the
  model that talks.
- It writes the notes, the end of the day, the months and the list of plans. Everything the bot *says*, the
  morning line and the plan lines included, comes from the conversation model in the bot's own voice.
- It is used in every group, whatever provider the group's conversations use. In a group on Google or
  Featherless this sends messages to Anthropic too, so **only the group's owner can turn Daily memory on**, and the
  page and the question before it name the company (P61-09). This is the project's rule for every switch that decides
  who gets the group's messages.
- Without an Anthropic key on the server, the group's own provider and model write the memories.
- The switch remembers which company the owner agreed to. If the server would later use another one, writing pauses
  and the page asks the owner again.

### It remembers itself

- While Daily memory is on, the bot keeps what it says in its own voice: replies, chime-ins, follow-ups, morning
  and night lines, plan lines. Not briefs, verdicts, polls, translations or moderation notices. These lines last
  two days and are read together with the members' messages when a day is written.
- With Room context on they also join the live conversation, so the bot sees everything it said today and not only
  the last two hours. With it off they stay out: a page of its own lines without the messages they answered would
  make it repeat itself.
- A line taken back by a 👎, a line that answered somebody who was forgotten, and lines hidden by `/reboot` are
  not used.

### What a reply sees

| | Today | New |
|---|---|---|
| Live conversation | up to 40 messages from the last 3 hours | up to 150 messages, since 04:00 or from the last 6 hours, whichever reaches further back |
| Earlier today | the topic summary | the topic summary and today's notes |
| Past days | nothing | the last 7 days in full; older days and months looked up |
| Old messages on the same subject | 3 excerpts | 8 excerpts |

- The live conversation also has a total size limit (24,000 characters), so 150 long messages cannot swamp the
  rest. The newest lines win, and the newest lines of the talk with the bot always stay, as today (P61-05).
- The larger live conversation and the 8 excerpts apply wherever Room context and long-term recall are on, also
  without Daily memory. The texts that tell people "40 messages" change with it.
- Room context is off by default, and without it a reply sees only the last 12 lines of the talk with the bot. So
  turning Daily memory on turns Room context on too, and the question before it says so. Admins can turn it off again
  (P61-10).
- Chime-ins see the last 7 days, today's notes and the newest 40 messages of the topic instead of 12.
- Memories come before the live conversation, each under its date and age ("Friday, 25 December, 4 days ago"),
  marked as background written by the bot and not instructions, with a rule to answer what is being talked about
  now.
- The request says which day the bot's memory starts and which days are missing, with the rule to say "I don't
  remember that day" instead of guessing.

**Looking up older days.** Code looks in the message for a date (explicit dates, month names, "two weeks ago", in
the bot's 8 languages) and for words shared with old points. It adds up to 3 days or months. Relative words such
as "yesterday" or "on Friday" need no lookup, because those days are always in view.

### Yesterday colours today

- The mood is one short line without names. Only the last closed day's mood is used, and only until the next day
  closes.
- It nudges how the bot talks in replies, chime-ins and the morning and night lines: gentler after a heavy evening,
  more playful after a silly one. It never replaces the persona or the tone and character card the admins set, and
  the bot never mentions or explains it.

### The morning line

- With the daily morning line and this option on, the line may pick up **one** point from the last three days. Only
  points the writer marked as warm or neutral are offered, never a quarrel, a failure or anything awkward.
- It is told what it said since yesterday, so it does not ask what a follow-up already asked. A point is used once.
- It names people by first name only and never pings anybody.
- When nothing fits, the group gets today's plain line, made exactly as now.

### Group plans

- The writer also keeps the group's open plans, at most 5: what, which day, a time if one was said, and the topic it
  was made in. A plan counts only when more than one person took part and the day is clear. It never names anybody.
  Its day and time are the calendar's, so "Friday at 01:00" is Friday. Each run sees the open plans and returns the
  whole list, so moved and cancelled plans are corrected.
- For each plan the bot may post two lines, in the topic the plan was made in:
  - **Before it:** three hours before a stated time, or at 11:00 on the day when no time was said. When three hours
    before falls outside 10:00 to 21:00, as for a hike at 9:00 or a stream at 00:30, it goes at 19:00 the evening
    before. It is never late: when its moment has passed by an hour, or the plan was made less than six hours before
    it, there is no line (P61-11).
  - **The day after,** at 11:00: how did it go? This one may wait up to two days, for example through `/quiet`.
- Before each line the bot reads the newest messages, its own included, and stays silent when the plan is off, was
  moved, was already mentioned, or the talk is serious. This is how follow-ups work today.
- Plan lines share the follow-ups' limits (3 a day per group, 30 minutes apart, 09:00 to 21:00), obey `/quiet` and
  lockdowns, and are never sent twice.

### Years

- Once all days of a calendar month are more than 90 days old, they fold into one memory of that month: up to 15
  points with the same links to people and messages. The days are deleted only after the month is stored.
- Months are kept until somebody removes them. They are found by date or words, and never always in view.

### Removing things

| What happens | What goes |
|---|---|
| `/forgetme`, or the bot sees somebody leave | Every point about that person or made from their messages, in days, months and today's notes, shared points included; the bot's lines that answered them. A plan goes when nobody else's messages stand behind it; otherwise it stays, because it names nobody |
| "Don't write about me", a new button in `/memories` (P61-12) | The same, and from then on the writer never sees that person's messages and never names them, until they take it back |
| `/aiforget` on a message, a moderation deletion, a late edit the bot deleted, an admin's `/del` or `/purge` | Every point and plan that came from that message |
| An admin on the Days page | One point, one day or month |
| The owner on the Days page: Delete everything, or Daily memory off | Everything: days, months, notes, plans, the bot's kept lines |
| Conversations, Message log or Memory turned off by the owner | The same, as those switches already do for what depends on them |

- `/forgetme` clears the past, as it does today: what somebody writes afterwards counts again. The button is for
  people who want it to last.
- A backup import and `/reset` never touch days and months. The switch belongs to the owner's settings, which are in no
  backup, so an old backup file cannot wipe years (P61-13). They can turn Group plans off, which deletes only plans.
- **Self-destruct:** a group whose members' messages delete themselves chose not to be remembered. While that rule is
  on, no days are written and the Days page says why. Days written before it stay (P61-14).
- Because one press can now delete years, each of the owner's switches first asks when there is something to lose:
  "This deletes 214 days of memory." (P61-06).
- A write that was running while something was forgotten is dropped or cleaned up afterwards, with the markers the
  summary and the notes writer already use.
- `/forgetme`'s answer and `/memories` say that daily memories exist. `/memories` shows how many points are about
  the person and that `/forgetme` removes them (P61-07).
- When a group becomes a supergroup, its days and months move with it, without message IDs, because the new group
  numbers messages anew. The bot's settings do not move today, so Daily memory is off there until the owner turns it
  on again. Until then the days are kept but unused, the page shows them, and turning it on does not delete them
  (P61-15). Plans are dropped.

### Settings

A new page, **Days**, opened from the Personality page: the full-width "Speaking up" row becomes two halves,
"Speaking up" and "Days".

```
📅 Days
I write a short memory of each day and use it when we talk.

Daily memory: On    Group plans: On    Morning line: Off
Remembers 34 days, since 25 November.

[what is stored, who gets it, how to remove it]

[ ✅ Daily memory      ]
[ ✅ Group plans       ]
[ ❌ In the morning line ]
[ 📖 Show days         ]
[ 🗑 Delete everything  ]
[ ⬅ Back | ✖ Close     ]
```

- **Show days** lists days and months, newest first. Opening one shows its points, each with a delete button, and
  the mood. Admins can read and delete; nobody edits, so a memory is always what the bot wrote (P61-08).
- All switches are off by default. Daily memory needs the owner's Conversations, Message log and Memory switches.
  Group plans needs Daily memory. The morning option needs Daily memory and the morning line. A refusal names the
  first thing that is missing.
- Daily memory and Delete everything are the owner's alone. Group plans, the morning option and deleting a point or a
  day need the right to change group info. Reading needs an admin. The page works only in the private menu and does not
  exist in a Staff Group.

## Constraints from the project

- `AGENTS.md` holds the rules every part must follow. The ones that shape this build:
  - No new shutdown drain, handler group or start-up change. New workers and calls live under the conversation
    pool's existing stop, and the timed work runs inside the existing one-minute loop.
  - Work must be safe with several copies of the bot running: one winner for each note, day, month and line.
  - Logs carry IDs and error classes only, never text, names or keys.
  - Member text and anything written from it is untrusted: it goes into the user part of a request behind a
    code-owned label, never into the system part.
  - Every string exists in all 8 languages, and each settings screen and button fits its size limits.
- Several places are full: the Remembers page (8 of 8 rows), the Personality page (8 of 8), the conversation help
  text (5 to 41 characters below its limit, depending on the language) and the Ukrainian persona text. New text there
  means shortening old text.
- `scripts/aieval` scores the conversation prompts and needs the owner's keys (decision P55-01). The build adds
  cases for "asked about a day", "asked about a day with no memory", "old topic in view but not relevant" and "mood
  must not leak"; the owner runs it.

## Order of the build

One build, in an order where each step works by itself:

1. The day: storage, the writer on Haiku, the bot's own words, every way of removal, the Days page.
2. Use: the larger context, the last 7 days, lookup, mood, chime-ins.
3. The morning line and group plans.
4. Months.

## Testing

- The repository's rules: real fixtures, no provider or Telegram calls, no skipped tests, the PostgreSQL list for
  anything resting on a constraint or a conditional update.
- The cases that matter most: every row of the removal table, also while a write is running; two copies of the bot
  closing one day; a day closed late after downtime; a message at 03:59 and one at 04:01; a timezone change; a
  group on Google with and without an Anthropic key, and with one added later; an old backup imported over a year of
  days; the morning line and the reply request unchanged, byte for byte, when Daily memory is off (apart from the
  larger limits).
- One end-to-end test: an owner turns it on, a day passes, somebody asks about it, the morning line picks it up, a
  plan is asked about, and `/forgetme` empties it.

## Left to the builder

- Table and key names, how points and people are stored, queue sizes and budgets.
- The wording of prompts, strings and buttons, within the rules above.
- Which existing workers to reuse for the plan lines and the end of the day.
- How memories are placed for prompt caching.

## The author's calls

| | Call | Why |
|---|---|---|
| P61-01 | A day ends at 04:00 | A party that runs past midnight is one evening |
| P61-02 | Only people who write in the group are named | Others could not be found again for removal |
| P61-03 | Under 10 messages: no memory, only "quiet" | There is nothing to compress, and "nobody wrote" is a true answer |
| P61-04 | Past days still in the log are written when it is turned on | The bot feels alive at once; the owner already allowed the log |
| P61-05 | 24,000 characters for the live conversation | 150 long messages would bury everything else |
| P61-06 | A question before any switch deletes memories | One press could delete years |
| P61-07 | `/memories` counts the points about a person | It would be dishonest to show notes and hide this |
| P61-08 | Admins can delete but not edit | A memory stays what the bot saw, not what an admin wrote |
| P61-09 | Only the group's owner turns Daily memory on | It keeps named memories for years and may bring in Anthropic as a new recipient |
| P61-10 | Turning it on also turns Room context on | Without it the bot would know last Friday but not the last hour |
| P61-11 | A plan line that would come at a bad hour goes the evening before, and never late | "Today is game night" after game night is worse than silence |
| P61-12 | People can ask never to be written about | Named memories that last years need a way out that lasts too |
| P61-13 | Backup import and `/reset` leave days alone | An old backup file would otherwise delete years without asking |
| P61-14 | No days while members' messages self-destruct | The two promise opposite things |
| P61-15 | After a move to a supergroup, days wait unused for the owner | The owner's consent does not move by itself |
