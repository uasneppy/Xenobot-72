---
title: Design decisions
description: "Choices behind the companion and moderation features, and where the full designs are"
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

Short records of choices that are easy to undo by accident. The code and [AGENTS.md](https://github.com/uasneppy/Xenobot-72/blob/main/AGENTS.md) say what the bot does now; this page says why. The full design documents are kept at tag v4.0.0 and are linked in each section.

## Chime-ins and tone (phase 37)

[Full design](https://github.com/uasneppy/Xenobot-72/blob/v4.0.0/docs/superpowers/specs/2026-11-28-phase-37-speaks-up-design.md)

- Chime-ins require the owner's **Message log** switch, because the question trigger and the context
  need the group's recent messages. This ties the feature to a switch that stores message text.
- Chime-ins use their own topic list and do not use member memories.
- Reply to the triggering message rather than a plain post, so it is clear who it answers.
- Only top-level text messages trigger it (no replies, no media-only).
- Dial numbers above, the 8 minute question wait, the 280 rune cap and the typing beat.
- Tone values (Deadpan, Warm, Playful, Formal) and the 400 character card limit.
- Voice matching applies to conversation replies too, not only chime-ins, and needs the Message log.
- The daily cap counts sent lines only. A silent answer gives the cooldowns back, because silence is
  the expected answer; only a sent line keeps them.
- A question claims nothing until its timer fires; at fire time it takes the chat cooldown and checks
  the cap and the settings again, so a chime-in during the wait drops it and a switch turned off
  during the wait silences it.
- "Not in the middle of two people talking" is enforced by the two-person exchange guard (four
  entries, exactly two members, three minutes), by top-level-only triggers and by the model's silence.
- The audience check runs in the worker, after the cheap gate, so the watcher does no lookup.
- Voice-matching statistics have their own window (no 3-hour cutoff, at least 40 entries) and a key per
  thread.

## Memory, lore and follow-ups (phase 38)

[Full design](https://github.com/uasneppy/Xenobot-72/blob/v4.0.0/docs/superpowers/specs/2026-11-29-phase-38-remembers-design.md)

- **P38-01 (retention):** notes and follow-ups are deleted when the bot sees the member leave (a
  `chat_member` leave or kick, or a `left_chat_member` service message); notes also expire after 180 idle
  days, refreshed whenever the writer runs for the member.
- **P38-02 (lore source):** the Message log, on a cadence of at least 150 new messages, 6 hours apart, 3 a
  day; input the newest 200 entries capped at 12,000 runes; 20 items of 160 runes.
- **P38-03 (follow-up scope):** only from a message addressed to the bot (with the writer's 25-rune and
  15-minute limits), only a dated plan of the member's own in the narrow list, at most 3 per member, 20 per
  group, one per member per day; the day after at 10:00, window 09:00 to 21:00 in the group's zone, one line,
  once.
- **P38-04 (consent):** follow-ups need the owner's Conversations and Memories switches **and** the admins'
  Follow-ups switch; lore needs the owner's Conversations and Message log and the admins' Lore switch. Both
  default off.
- **P38-05 (delivery):** a reply to the creating message (no @-mention); if that message is gone the
  follow-up is dropped, never posted without its target; an unknown send outcome drops the row (never twice).
- **P38-06 (callbacks):** lore reaches conversation replies and chime-ins, in the user text; member notes
  still reach conversation replies only.
- **P38-07 (visibility, approved by the owner 2026-12-01):** whether admins can read the lore items on the sub-page
  (recommended and planned as its own droppable task: yes, read-only, 6 a page) or see only the count.
- **P38-08 (numbers):** every number above (cadence, caps, window, budgets, 180 days, 3-day overdue, 60-day
  horizon, stale claim) is a package variable or constant chosen by me, not measured on a live group.
- **P38-09 (lore names nobody, approved by the owner 2026-12-01):** lore never names or describes a member, enforced by the
  instruction and by a Go filter on the first names in the lines read. It makes callbacks vaguer ("someone
  always loses the Friday quiz" rather than "Bob…"), and in exchange `/forgetme` and a leave can honestly
  leave nothing about the member behind. The alternative (allow names the group uses publicly) needs a
  per-member lore purge that the rewrite cannot guarantee. Residual limit: a name of someone who never posted
  while the log held their messages (mentioned only by others, or older than the 1000-entry ring) cannot be
  filtered in Go; only the instruction guards it. The sub-page therefore says lore "is written not to name
  members", not that it never does.

Changed after review:

- Follow-up delivery takes the row (`followup.Take`) right before the send instead of `StillHeld` then `Complete` after it, and puts it back (`followup.Restore`) only when Telegram refused with a 429 or the pacer declined, so a fault after the send can never make the bot ask twice (WR-02).
- `/forgetme` and a seen leave write a forget marker (`xenobot:chat:{<chat>}:forgot:<user>`, 75 days since phase 60, because a follow-up can wait longer after a quiet time); the notes writer and the follow-up worker refuse to act on anything created before it (CR-01). `membermem.Touch` no longer revives a row past the 180-day idle expiry (WR-01).
- A presence `/reset` deletes the lore and follow-ups, and an import that writes a Remembers switch off, or turns it on from off, deletes or empties that switch's data; the two tables are still never exported or imported (WR-03).
- The lore list view (`pl`) has pages 1 to 9, not 1 to 4.
- The Conversations page texts of fr, es and pt were shortened so every stored state fits the 3800-unit cap (WR-04).

## Reaction commands, stickers and rituals (phase 39)

Decisions P39-01 to P39-25 are in the [full design](https://github.com/uasneppy/Xenobot-72/blob/v4.0.0/docs/superpowers/specs/2026-12-02-phase-39-shows-up-design.md). The rules that still bind are in AGENTS.md.

## Longer context and recall (phases 48 to 50)

[Full design](https://github.com/uasneppy/Xenobot-72/blob/v4.0.0/docs/superpowers/specs/2026-12-09-phases-48-50-deeper-context-design.md). P50-01 was built with its fallback: embeddings are packed in `BYTEA` columns and compared in Go, without pgvector.

| ID | Decision | Author's call |
|----|----------|---------------|
| P48-01 | Explicit Gemini context cache | No; rely on implicit caching |
| P48-02 | Where the trust line goes | Stays in `Dynamic` (safety over cache hits) |
| P48-03 | Who writes example dialogues | Code only |
| P48-04 | Admin-written late instruction | No |
| P48-05 | Which lanes are continued | Briefs and `/judge` always; conversation replies only under 600 runes |
| P48-06 | Repetition guard minimum length | 6 words |
| P48-07 | Avoided phrases syntax | Literal phrases, no regex |
| P49-01 | Summary names members | No, like lore |
| P49-02 | Summary switch | Admin switch on Remembers, needs owner's Log |
| P49-03 | `/aiforget` and the summary | Clear the topic summary |
| P49-04 | Lorebook scan depth | Message, quote, last 2 turns |
| P49-05 | Lorebook budget | 5 entries, 2,500 runes |
| P49-06 | Lorebook recursion | None |
| P49-07 | Lorebook in briefs | No |
| P49-08 | Where the Lorebook page lives | From Personality, paired with Remembers; new `OffMain` page flag |
| P49-09 | Split the code-owned archive | No |
| P49-10 | `/forgetme` and the log and summaries | **Owner's choice A:** `/forgetme` deletes the member's log entries and clears the group's summaries; a leave does not |
| P50-01 | Vector store | pgvector (image change), fallback `real[]` in Go |
| P50-02 | Embedding provider | Gemini, 768 dimensions |
| P50-03 | Recall retention | 90 days |
| P50-04 | `/forgetme` and shared chunks | Delete the whole chunk |
| P50-05 | Knowledge base file types | `.txt`, `.md`, long text; no PDF |
| P50-06 | Where the owner switches live | Half-width pairs on the Conversations page |
| P50-07 | Where the Knowledge page lives | From the Lorebook page |
| P50-08 | Knowledge base in backup | No |

## Moderation record, filters and conversations (phases 51 to 56)

[Full design](https://github.com/uasneppy/Xenobot-72/blob/v4.0.0/docs/superpowers/specs/2026-12-21-phases-51-56-moderation-and-companion-design.md)

The design left these points open, or building showed that it had to change. Each was decided without asking, because
the owner had approved autonomous development. Each can be reversed on its own.

### Worth the owner's look

| Decision | Why | If it was wrong |
|---|---|---|
| Edited pictures are checked too when **Delete spam pictures** is on (the plan said no) | An edit was an easy way past the check | Costs from the same hourly limits |
| Every picture of an album is checked until one is spam (the owner's decision; at first only the first picture was) | An ad could hide behind a clean first picture | An account's 20 checks an hour are two full albums; later pictures in that hour are not checked |
| The text of a message the AI filter deleted stays for 7 days even after `/forgetme` | Otherwise a spammer erases the case against them | Help says so; shorten the time |
| `/forgetme` keeps moderation history | Same reason | Its answer says so |
| A text an admin marked **Not spam** is never acted on by the repeated-message rule | The admin's word wins | A marked text can be repeated |
| What an admin was not shown in full (cut text, hidden link) can never be marked **Not spam** | They would clear something unseen | The button is missing there |
| Sending only commands does not count as "having written" for the reaction rule | A spam account can send `/start` | A shy newcomer with 20 reactions in an hour loses them |
| A newcomer's message that moderation removed takes back the trust it earned | Stricter on purpose | One removed message makes a newcomer start again |
| A shared contact counts as a mention of an outsider | A known form of advertising | Turn **No mentions** off |
| Follow-ups read the topic's last 16 messages whatever their age (the plan's reader stopped at 3 hours) | A follow-up goes out the next morning, so 3 hours would nearly always be empty | A few more silent follow-ups |
| Editing a suggested word keeps the word and asks for a new meaning | Telegram cannot fill in a text field for you | Add the entry by hand on the Lorebook page |

### Records and log posts (51)

- An admin's action in the log channel names the admin; an anonymous admin is "an admin". (Since 2026-12-24 this holds
  for every log post of `/ban`, `/mute` and `/kick` too.)
- A message a list deleted without a punishment still gets a record. `/why` shows staff records without their reason.
- `/history` has 8 records a page and uses the reader's own language.
- Not recorded: federation bans, `/zombies` kicks, the ban of the anti-bot lock, lockdown bans.
- `/why` still lists warns that were removed and mutes that were lifted early.

### Filters (52)

- A reply to another topic of the same forum is not an external quote. A quoted chat's title is judged.
- Poll descriptions and quiz explanations are judged too.
- When the blacklist deletes an edited message, its earlier text leaves the message log.
- Copy Settings does not copy **Catch disguised words**: it never copied the words either.
- An album item that arrives late can meet a second rule, but never a second punishment.

### Corrections and reports (53)

- Open reports are deleted after 90 days too.
- Practice mode and Help improve are read fresh, which costs one Redis read per message.
- Text kept for improvement keeps only the site of a link. Emails and first names stay in it.
- That text is dropped when a group becomes a supergroup, because the consent does not move.
- **Delete** on a report card checks only the admin who pressed it. Two reported pictures of one album make two cards.
- Over the report limit only `/report` commands are deleted, not messages that mention `@admin`.
- `/spam` on a picture remembers its caption only when it holds a link or an `@name`.

### Newcomers (54)

- "Outsider" means a `@name` the bot has not seen in this group. Mentioning a member who never wrote is deleted too.
- Messages deleted by an admin's `/del` or `/purge` still count toward a newcomer's five.
- One message can have both a repeat record and an AI record.
- With **No links** and **Delete and mute** both on, a newcomer who tries a blocked link 3 times in 10 minutes is muted
  for an hour.
- In a reaction raid only 10 log posts a minute carry the **Ban** button.
- Join screening, newcomer tags and messages only one person sees are not built. They wait for `scripts/livetest`.

### Measuring (55)

- A provider client's own single retry is not counted as a second call.
- Usage rows stay with the old chat ID when a group becomes a supergroup.
- The evaluation cases have never met a real model, so some expected words may prove too strict.

### Conversations (56)

- In a very small group an unusual word in small talk can bring up an old message.
- Names of three letters (Оля, Аня) are not matched across endings; a few unrelated short words
  count as one.
- A reply already being written when `/reboot` arrives is still sent and remembered.
- `/forgetme` and `/aiforget` leave suggested words alone: they name nobody and reach no prompt until an admin adds them.
- An added word is recognised only in the form it was saved in; other endings need extra keywords.
- The changed follow-up and lore prompts have not been scored on a real model.

## Repairs, clean-up and the companion's manners (phases 57 to 60)

The owner approved the list of ideas as a whole on 2026-12-23. The points below were open in it and were decided
while building. Each can be reversed on its own.

### Worth the owner's look

| Decision | Why | If it was wrong |
|---|---|---|
| Blocked words added before this change keep matching inside other words and are listed as `*word*` | Nobody's list changes behind their back | Remove the word and add it again |
| Antiflood counts within a time: more than N in a row in 60 seconds, or more than 2N in 20 seconds whoever else writes. There is no setting for the two times | The old count punished a slow story and missed a flood in a busy room | The times are two numbers in `antiflood.go`, chosen and not measured |
| The first mute of a new group lasts 1 hour. Stored settings stay, also an endless mute that was only the old default | An endless mute is a harsh default | `/setfloodmode mute` still mutes until an admin lifts it |
| An automatic lockdown with no Staff Group and no log channel alerts the group itself and mentions its admins | Nobody heard of it before | Link a log channel and the alert moves there |
| The AI filter asks admins about doubtful messages: from 60 percent up to the deletion limit, newcomers and risky messages only, at most 10 a day | Silent misses taught nobody anything | The numbers are chosen, not measured |
| **Right**, **Spam** and **Not spam** also teach the group: that text is removed, or left alone, next time | One press should be enough | The opposite press on a later message, or 90 days |
| What the bot deletes also leaves the message log, the transcript, the recall memory and the topic's summary | A deleted insult came back in an AI answer | Summaries rarely survive in a group where messages delete themselves |
| Up to 50 message IDs per person are kept for 47 hours, for the button after a ban | A bot cannot look up what a person wrote, so it has to remember the numbers. No text is kept | Nothing is deleted without the press |
| An answer to a mention or a reply waits about 2 seconds, so quick messages get one answer. `/ask` does not wait | Three lines used to get three answers | The times are in `chat_intake.go` |
| A note a person asked for (📌) can only be removed by that person | They asked for it | `/memories` |
| The recommended set on the Protection page: captcha, antiflood at 10 messages, repeated messages deleted, no links and no forwards from newcomers, disguised words. AI is not in it | It costs nothing and sends nothing anywhere | Each part is one switch on its own page |
| In open follow-on talk an admin's bare "be quiet" silences the bot, also when it was meant for a person | An admin who says it to the bot rarely adds its name | `/quiet off` |
| **Quiet** drops daily lines, birthdays and welcome-backs that fall in it; follow-ups wait up to 3 days | Catching up all at once would be louder than the quiet was worth | A birthday can be missed |
| 👎 deletes the bot's own line when the person it answered, or an admin, presses it | It is the shortest way to say "not that" | Briefs, verdicts, polls, translations and the answers of `/remember` and `/quiet` stay |

### Filters and blocked words (57)

- The `url` lock sees every link a reader can tap: in polls, buttons, contacts and quotes from other chats. The `previews`
  lock is unchanged. File names and ordinary buttons are not read.
- A text an admin marked as spam is removed also with the AI filter off. The deletion counts as a rule, not as an AI
  verdict.
- Chinese, Japanese, Thai, Lao, Khmer and Burmese words match anywhere, because these scripts put no spaces between words.
- "casino" does not match "casino's", and "argent" does not match "l'argent". A star at that edge catches them.
- A link is read like text: `casino` matches casino-bonus.com, and supercasino.com needs `*casino*`.
- A poll option or a checklist task that a member adds later is not read: deleting Telegram's notice would not remove it.
- A **Not spam** or `/spam` given before this change does not count for a message with a link button, a checklist or a
  contact any more, because more of the message is read now. Give it again when it matters.
- A 401 or 402 from the text provider pauses every group for 5 minutes and tells the bot owner. A 403 counts as that one
  group's failure, because one message can cause it.

### Clean-up and alarms (57 and 58)

- **Kick** and **Ban** on a report card also delete the reported message, when the admin may delete messages.
- After `/purge` the button can still count messages that are already gone. Pressing it is harmless.
- A lost right is told to the log channel, else to the owner in private, else to the group. In a basic group only the
  loss of the admin role is told.
- The result of **Ban recent joiners** on a card in the group shows numbers and no names.

### Protection page (58)

- The set turns on only what its card listed and what is still off. A captcha kind or an antiflood action already stored is
  kept.
- The AI filter in practice mode counts as off there, because it deletes nothing.
- Without Redis every group with the raid watch on reads "something does not work". It is true.
- The page opens from the button under the text after the bot is added. That text no longer says that setup is complete.

### The AI's decisions (58)

- **Very sure** starts at 97 percent. Pictures are never asked about.
- The list shows no text after 7 days, also when **Help improve** keeps it longer for the bot's developers.
- `/why` keeps a deletion an admin agreed with and leaves out one an admin called wrong.
- In practice mode, **Spam** on a doubtful message really deletes it, because an admin pressed it.
- The pause for a missing delete right is kept in memory, so each replica needs one refused deletion of its own.
- **Not spam** and **Fine** also keep the **Same message** rule off that text for 90 days. If **Fine** should not do that,
  it is a small change.
- With `MESSAGE_DUMP` set, the bot's operator gets a copy of every text deleted on the AI's verdict, with the group and the
  sender. The AI spam page and `/aispam` say so. The copy itself was there before.
- A group that becomes a supergroup keeps its records, but they lose their message IDs: the new group numbers messages anew.

### Companion (59 and 60)

- A forwarded message joins the talk marked as somebody else's words. It has no authority and writes no notes.
- One place per person and at most 4 people wait for an answer in a topic.
- In a busy room the newest 12 lines of the talk with the bot always stay inside the 40 lines it reads.
- `/remember` refuses links, usernames, angle brackets and long numbers, and says so.
- `/remember` follows the owner's **Access** setting: a note is read only when the bot answers that person. "Be quiet"
  works only for admins. From anyone else it is ordinary talk.
- Dates and times in a fact are fine; seven or more other digits are refused, because they look like a phone number.
- "Запам'ятай, що я веган, добре?" is saved. In languages where "remember" is also a question, a question mark makes it
  ordinary talk.
- `/forgetme` also clears the person's lines in the recent conversation.
- An edit made in the 2 seconds before an answer is not seen.
- When Redis cannot say whether a waiting message was taken back, the bot does not answer it.
- Forwarded posts no longer count toward how the group writes (**Voice matching**): they are not the members' own words.
- In a channel's discussion group, open follow-on talk goes on for the whole group, not for one post.
- The changed prompts have not been scored on a real model (decision P55-01 needs the owner's keys).

### Measuring (59)

- `go run ./scripts/aieval spam` sends exactly what the bot sends. Its 120 examples are invented; they are a start and no
  proof that 80 and 90 percent are the right limits.
- It suggests a limit only from at least 10 spam and 10 good messages, and puts lost good messages first.
- Exported spam texts have lost their hidden links, so their score is an estimate.

## Log channel posts (2026-12-24)

The owner asked for one layout for every log channel post, modelled on the GroupHelp bot's, and for as many logged events
as possible, with details.

| Decision | Why | If it was wrong |
|---|---|---|
| Eight categories; `chat` and `names` are on for a new channel, `messages` is off | Message texts make me keep what members write | One press on the **Log channel** page |
| An anonymous admin is no longer named in the posts of `/ban`, `/mute` and `/kick` (the old ones named the account behind the proof tap) | Anonymity is the group's choice | Nothing to undo in settings; it is a code change |
| A change of the **Access** page is still announced nowhere | The earlier decision D-11 stands | It can get a post like any other page |
| Messages deleted by hand are not logged | Telegram sends bots nothing about them | Nothing can be done |
| Boost updates are now asked from Telegram | A boost is an event of the group | Before a rolling deploy ends, an older replica can turn them off again |
| Joins and other events are capped at 10 a minute, the rest become one summary; what admins do is never capped | A raid must not flood the channel | The number is chosen, not measured |

## Daily memory (phase 61)

[Full design](https://github.com/uasneppy/Xenobot-72/blob/main/docs/superpowers/specs/2026-12-29-phase-61-daily-memory-design.md).
P61-01 to P61-15 are the design's calls. P61-16 onward were decided while it was built.

| ID | Decision | Author's call |
|----|----------|---------------|
| P61-01 | When a day ends | 04:00 in the group's timezone, so a party that runs past midnight is one evening |
| P61-02 | Who is named | Only people who write in the group, because others could not be found again for removal |
| P61-03 | A day under 10 messages | No call, only "quiet" |
| P61-04 | Turning it on | Past days the message log still covers in full are written, at most 7 |
| P61-05 | Size of the live conversation | 24,000 characters |
| P61-06 | Switches that delete memories | They ask first |
| P61-07 | `/memories` | Counts the daily memory points about the member |
| P61-08 | What admins may do | Delete, never edit |
| P61-09 | Who turns it on | Only the group's owner |
| P61-10 | Room context | Turning Daily memory on turns it on too |
| P61-11 | A plan line at a bad hour | It goes the evening before, and never late |
| P61-12 | Never being written about | A button in `/memories` |
| P61-13 | Backup import and `/reset` | They leave days alone |
| P61-14 | Self-destructing messages | No days are written while they delete themselves |
| P61-15 | A move to a supergroup | Days wait unused for the owner |
| P61-16 | Which lines go into a day | Only lines of that date. An earlier date with unread lines is closed first |
| P61-17 | A day that keeps failing | After 6 failed tries the notes stay as the day. An answer that can never work (refused, empty, unreadable, a definite 4xx other than a rejected key or a missing model) with no notes stores it without points. The operator is warned at the sixth try. An outage is retried hourly while the log covers the day |
| P61-18 | Keeping notes as the day | At most 12 points, spread evenly over the day |
| P61-19 | A deleted day | It stays deleted, and so do the last days while messages self-destruct |
| P61-20 | A point for the morning line | The writer must call it fit, and every note behind it. A point never says "today" or "tomorrow" |
| P61-21 | Matching a name in a point | By capital letter and position. A form two different names share links both, and a kept-out one drops the point |
| P61-22 | A switch turned off during a write | The memory is deleted. A Staff Group answer deletes nothing |
| P61-23 | The bot's own lines | Kept for 2 days, per topic, and they join a chime-in as well |
| P61-24 | A thumbs-down on a line | The points written from it go too |
| P61-25 | Lines hidden by `/reboot` | Points already written from them stay |
| P61-26 | A group the bot was removed from | Its days stay until somebody deletes them |
| P61-27 | What the plan and morning lines carry | The people and messages they came from, so a removal reaches them |
| P61-28 | When a plan was made | At the time of the newest line it came from |
| P61-29 | A plan the writer leaves out | Stays. It is called off only by an entry marked so, with a member's line that says it |
| P61-30 | Plan lines under self-destruct | Not posted |
| P61-31 | A month of 15 notes or fewer | Stored as it is, without a call. A larger one with under 5 usable points stays days |
| P61-32 | A month that keeps failing | Passed over for 30 days after 3 tries. Its days stay days |
| P61-33 | A note no month point cites | Its people and messages go to every point sharing a rare word with it |
| P61-34 | Names in a month | First names only |
| P61-35 | A removal during a write | A point an admin deleted from a day's notes is not written back |
| P61-36 | `/memories` in private | Also lists groups where the member opted out |
| P61-37 | Questions about days that are not shown | Featherless sees 2 past days and 40 lines. A day not shown is not forgotten: the bot asks for the date, and says so when a named day is not stored |
| P61-38 | Days looked up for a question | Up to 7 days or months, within 9,000 characters. Weekday names are read too |
| P61-39 | Which shared words bring back a day | Words that at most 3 points, or 5% of them, contain |
| P61-40 | Room for past days | 24,000 characters, so seven full days fit |

## Admin guard (2026-12-30)

[Full design](https://github.com/uasneppy/Xenobot-72/blob/main/docs/superpowers/specs/2026-12-30-admin-guard-design.md).

- Ten different people in five minutes. A moderator rarely does that outside a raid, and a hijacked account does it at once.
- Only the group's owner turns the guard on or off and ends a pause, so no admin can free themself.
- A pause takes away what the bot would do for the admin, never their Telegram rights: those the owner takes, with one button.
- The anonymous admin account is never paused, because the creator may be behind it.
- During a lockdown of a trigger or of somebody else the owner is only told, so that admins can clean up a raid.
- Limits: people a paused admin adds during a lockdown are still let in, admin-only notes stay readable, "Ban N recent joiners", `/fban`, warn-limit bans and `/zombies` are not counted, and another admin who may promote can end a pause by demoting and promoting again.

## Holiday greetings (2026-12-31)

[Full design](https://github.com/uasneppy/Xenobot-72/blob/main/docs/superpowers/specs/2026-12-31-holiday-greetings-design.md).

| Id | Decision | Why |
| --- | --- | --- |
| HOL-01 | Our own holiday table for 11 countries, festive days only | `rickar/cal` is outdated for Ukraine, and a model asked which day it is can invent one |
| HOL-02 | Days of mourning and remembrance are not in the table | Congratulating on one must never happen |
| HOL-03 | New Year at 00:00 in the group's timezone, other holidays at 09:00, never more than 30 minutes late | A greeting at midnight is expected only at New Year |
| HOL-04 | Written up to 10 minutes early and kept in Redis, written again if somebody was forgotten meanwhile | It lands on the minute and `/forgetme` still holds |
| HOL-05 | Sources are the message log, daily memory points fit for everyone and group lore, never private notes | Private notes are only for the member they are about |
| HOL-06 | Up to 6 recently active members by first name, no tags, silent | Nobody is woken or pinged |
| HOL-07 | Off by default; needs Conversations and a chosen country; not in a Staff Group, `/quiet` or a lockdown | Opt-in like the other rituals |
