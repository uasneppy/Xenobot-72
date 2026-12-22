# Phases 51 to 56: decisions made during the build

The design left these points open, or building showed that it had to change. Each was decided without asking, because
the owner had approved autonomous development. Each can be reversed on its own.

## Worth the owner's look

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

## Records and log posts (51)

- An admin's action in the log channel names the admin; an anonymous admin is "an admin". The older posts of `/ban` and
  `/mute` still name the account behind an anonymous proof tap, as before.
- A message a list deleted without a punishment still gets a record. `/why` shows staff records without their reason.
- `/history` has 8 records a page and uses the reader's own language.
- Not recorded: federation bans, `/zombies` kicks, the ban of the anti-bot lock, lockdown bans.
- `/why` still lists warns that were removed and mutes that were lifted early.

## Filters (52)

- A reply to another topic of the same forum is not an external quote. A quoted chat's title is judged.
- Poll descriptions and quiz explanations are judged too.
- When the blacklist deletes an edited message, its earlier text leaves the message log.
- Copy Settings does not copy **Catch disguised words**: it never copied the words either.
- An album item that arrives late can meet a second rule, but never a second punishment.

## Corrections and reports (53)

- Open reports are deleted after 90 days too.
- Practice mode and Help improve are read fresh, which costs one Redis read per message.
- Text kept for improvement keeps only the site of a link. Emails and first names stay in it.
- That text is dropped when a group becomes a supergroup, because the consent does not move.
- **Delete** on a report card checks only the admin who pressed it. Two reported pictures of one album make two cards.
- Over the report limit only `/report` commands are deleted, not messages that mention `@admin`.
- `/spam` on a picture remembers its caption only when it holds a link or an `@name`.

## Newcomers (54)

- "Outsider" means a `@name` the bot has not seen in this group. Mentioning a member who never wrote is deleted too.
- Messages deleted by an admin's `/del` or `/purge` still count toward a newcomer's five.
- One message can have both a repeat record and an AI record.
- With **No links** and **Delete and mute** both on, a newcomer who tries a blocked link 3 times in 10 minutes is muted
  for an hour.
- In a reaction raid only 10 log posts a minute carry the **Ban** button.
- Join screening, newcomer tags and messages only one person sees are not built. They wait for `scripts/livetest`.

## Measuring (55)

- A provider client's own single retry is not counted as a second call.
- Usage rows stay with the old chat ID when a group becomes a supergroup.
- The evaluation cases have never met a real model, so some expected words may prove too strict.

## Conversations (56)

- In a very small group an unusual word in small talk can bring up an old message.
- Names of three letters (Оля, Аня) are not matched across endings; a few unrelated short words
  count as one.
- A reply already being written when `/reboot` arrives is still sent and remembered.
- `/forgetme` and `/aiforget` leave suggested words alone: they name nobody and reach no prompt until an admin adds them.
- An added word is recognised only in the form it was saved in; other endings need extra keywords.
- The changed follow-up and lore prompts have not been scored on a real model.
