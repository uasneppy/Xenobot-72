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
- `/forgetme` and a seen leave write a forget marker (`xenobot:chat:{<chat>}:forgot:<user>`, 65 days); the notes writer and the follow-up worker refuse to act on anything created before it (CR-01). `membermem.Touch` no longer revives a row past the 180-day idle expiry (WR-01).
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

- An admin's action in the log channel names the admin; an anonymous admin is "an admin". The older posts of `/ban` and
  `/mute` still name the account behind an anonymous proof tap, as before.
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
