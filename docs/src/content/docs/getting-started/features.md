---
title: Features
description: "Everything Xenobot-72 does, area by area"
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

## Moderation

Procedure first. Rights are checked every time, mine included.

- Ban and mute, each with silent (`s`), delete-the-message (`d`) and timed (`t`) variants. Kick with silent and delete variants. Inline keyboards for restrict and unrestrict.
- Manual command defaults and shortcuts, set per group in `/settings`: default durations for `/ban` and `/mute` given without one, a "reason required" switch, saved reason shortcuts that expand to full text, and an optional appeal button added to ban messages and their private copies.
- Warnings with a limit (default 3, from 1 to 100), optional warn expiry in days (off by default), and an action at the limit: mute (the default), kick, ban, timed mute or timed ban.
- Escalation ladder (off by default): define what a member's 1st, 2nd and later automatic offences receive (for example timed mute, longer mute, then ban), per group.
- Purges, message deletion, promote and demote, custom admin titles, and changing the group title, photo and description.
- Approvals: trusted members skip antiflood, blacklists, locks and captcha without becoming admins.
- Anonymous admins prove who they are with one tap on a button before an admin command runs, and the command then runs as the person who tapped. `/anonadmin` shows or changes the group's AnonAdmin mode, and only the group creator can change it.

## Protection

Spam gets the same treatment as everything else: a procedure, and no opinions.

- **Antiflood.** Ban, kick, mute, timed ban or timed mute anyone who sends more than N messages in a row, with N from 3 to 100. `/setflood` with `0`, `off` or `no` switches it off.
- **Locks.** 22 lock types: links, media, stickers, forwards, bots, right-to-left text and more. Admins and approved members are never affected.
- **Blacklists.** An action on a match: mute, kick, ban, timed mute, timed ban, warn or none. With none, I only delete the message.
- **Filters.** Keyword auto-replies, at most 150 filters in one chat.
- **AI spam filter.** Off in every chat until an admin turns it on with `/aispam on`. When the model is confident, I delete the message quietly by default: no warn, no mute, no reply. An optional, rate-limited deletion notice can be enabled per group on the Messages page. Confident means 80 percent for English text and 90 percent for other languages (tunable per group on the Advanced page). The filter does nothing without `TYPESAFE_API_KEY`, and `ENABLE_AISPAM=false` switches off every AI check I have. Deletions are mirrored to the `MESSAGE_DUMP` chat.
- **Join captcha.** Three modes: math, text in an image, and Turnstile. New members stay muted until they pass. The defaults are a time limit of 2 minutes (1 to 10 minutes via `/captchatime`, or 11 to 60 minutes on the Advanced page), kick on failure and 3 attempts, and each member gets one attempt per group. Turnstile is a Cloudflare check on a web page that opens as a Telegram Mini App. The bot's server decides the result, and the page only shows it. Math and text need none of the Turnstile setup. Without Redis the web captcha is unavailable, and a group set to Turnstile gets the math captcha instead. Setup is in [Getting started](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/self-hosting/setup-guide.md).

## Staff Group

A Staff Group is one group of trusted admins that manages your other groups.

The owner of a group makes it the Staff Group with `/setstaff`, sent as yourself and not anonymously. A person who owns both groups links another group to it with `/linkstaff`, and `/unlinkstaff` removes the link. A link lasts only while the person who made it is the live creator of both groups. I recheck, and I remove the link when the owner changes.

In the Staff Group, `/ban`, `/tban`, `/mute`, `/tmute`, `/kick`, `/unban` and `/unmute` act in every linked group.

- I post a confirmation card first. Only the sender can confirm it, and it expires after 5 minutes.
- In each linked group I act only where the issuer is a live admin who can restrict members, and never against that group's admins or owner.
- The result lists every group as done, skipped or failed. Nothing is dropped from the list.
- `/ban` and `/mute` take an optional duration, `/tban` and `/tmute` require one, with `m`, `h`, `d` or `w`. A duration longer than 366 days means permanent.
- `/sban`, `/dban`, `/skick`, `/dkick`, `/smute` and `/dmute` are refused in the Staff Group with a hint.
- Every finished action gets an Undo button that any Staff Group member can press. A kick cannot be undone. Each group is put back only where the person pressing it can restrict members, and only if nothing changed since.
- Each applied action and each undo is posted to the log channel of the group it applied to, under the admin category. The post names who and whom. It never names the Staff Group.
- `/staff` shows the Staff Group's chat ID, its linked groups with Unlink buttons, Recent actions (10 a page) and a lock line for any group in lockdown.

**Forward blocklist.** A Staff Group keeps one list of blocked forward sources, channels and groups, at most 200, and one action for the whole list: none, warn, mute, kick or ban. None is the default and only deletes the message. In every linked group I delete a message forwarded from a listed source and apply the action to the member who forwarded it. Only the Staff Group's live creator changes the list. Other admins of the Staff Group can view it. The list is edited with `/addfwdblock`, `/rmfwdblock` and `/fwdblockaction`, or on the Blocked sources page of the settings menu.

Stated limit: when a normal member forwards a message that another member posted in a group, Telegram labels the forward with that original sender, not with the group, so it can never match the list. Only forwards of channel posts, and of a group post made by an anonymous admin, can match. Admins, approved members, channels posting as themselves and anonymous admins posting a blocked forward are exempt.

## Lockdown and automatic raid detection

`/lockdown` locks a supergroup at once, with no confirm step. Only admins can talk, new members are removed, and join requests are declined until the lift. `/unlockdown` restores every permission exactly and unbans the people I removed, except accounts banned for good with Ban recent joiners. A lockdown never ends on its own. The bans I place on joiners last 330 days from each join.

Authority is checked live, never from the admin cache. `/lockdown` and `/unlockdown` need the live creator or an admin with the right to restrict members, and the bot must be an admin with that right.

Automatic detection starts the same lockdown. Counters live in Redis, so detection is inert without it, and `/lockdown` still works. These settings are not part of backups.

- **Join surge.** 15 different accounts joining within 60 seconds.
- **Message flood.** 30 items (messages, photos, GIFs, stickers) within 30 seconds, with at least 60 percent of them from at least 3 members who joined in the last 24 hours.
- **AI burst.** 5 spam verdicts from at least 3 accounts within 120 seconds. One verdict never locks a group, and AI never deletes or bans on this path. Suspicious text from members who joined in the last 24 hours is checked by TypeSafe. Their photos, image files, GIFs, stickers and video thumbnails are checked by the configured vision AI (Anthropic Claude or Featherless AI). Each check runs only when it is configured, and without a configured moderation provider no image leaves the server.
- All three are on by default, and `/autolockdown` sets each threshold from 3 to 500. Admins, approved users and commands I handle never count. After a lift I do not lock the group again automatically for 10 minutes. When I see a raid but cannot lock the group, I warn the Staff Group and the log channel, at most once every 24 hours.

When a group is locked, I post an alert to its linked Staff Group and, when the admin log category is on, to its log channel, then an hourly reminder. The alert has three buttons: Lift, Ban recent joiners (bans for good, and cannot be undone) and Revoke link. Every press is checked live against the locked group. Being in the Staff Group is not enough.

## Member requirements

Eight rules, each with its own punishment: off, warn, kick, ban or mute. Every rule starts off, and they are set only in `/settings`, because there is no command for them. Supergroups only.

- No last name. No username.
- Russian letters (the letters `ы ъ э ё`), Arabic letters or Chinese characters in the first or last name. The name rules go by the first and last name, never the username.
- No profile photo that I can see.
- Not subscribed to the group's linked channel. This works only in a group linked to a channel, and only while I am an admin of that channel.
- A spam-like name, judged by AI. I send only the first name, last name and username to the configured AI provider (Anthropic Claude or Featherless AI), never messages. The rule is off when `ENABLE_AISPAM` is false or no moderation provider is configured.

Members are checked at their next message and, with Check on join, right after the captcha. Delete messages removes the messages of a held member. A muted member gets an "I fixed it" button that frees only that member, and only from a mute the requirements placed. A check that cannot be answered punishes nobody.

## Message deletion

Scheduled deletion lives on the Deletion page of `/settings` and keeps a chat readable. Everything starts at Keep or Off, and the queue survives a restart.

- **Service messages.** 12 kinds, among them member joined, member left, pinned message and title change. Each is kept, deleted at once, or deleted after 10 seconds, 1 minute, 10 minutes, 1 hour, 6 hours or 24 hours.
- **Bot messages.** 5 kinds: the welcome, the goodbye, the rules, automatic punishment notices, and replies to manual punishment commands. They are off by default and can be set from 1 minute to 24 hours.
- **Member messages.** 3 rules. Commands deletes every command I handle after I have answered it, an admin's included. A command meant for another bot, or an unknown word, is never touched. Edited messages deletes a member's message that is edited later than a grace of 30 seconds, 1, 5, 15 or 60 minutes after it was sent. Self-destruct deletes every message a member sends after 1, 5, 10 minutes or 1, 6, 24 hours.

A message older than 47 hours is dropped quietly, because Telegram no longer allows deleting it. Staff Group messages, lockdown alerts, captcha challenges and log posts are never deleted, and the Deletion page does not exist in a Staff Group.

## Custom messages and PM copies

Every group can decide what I say when I punish someone or lock the chat, from the **Messages** page in a private `/settings` menu. A group that sets nothing keeps the exact default replies.

- **Events.** Four families: manual punishments (ban, timed ban, kick, mute, timed mute, unban, unmute), automatic punishments (warn, warn limit, antiflood, blacklist, forward blocklist), screening notices (failed captcha, member requirement warn/kick/ban/mute, optional AI spam deletion notice) and lockdowns (manual start, join surge, flood, AI burst, lift). Staff Group actions, lockdown alerts, raid-scale removals, log posts and captcha challenges are never changed.
- **Editor and fallback.** Each event takes one custom text (replacing all 8 languages for that group), at most one media item, URL buttons, previews and a **Silent** switch (act without posting in the group). Placeholders such as `{first}`, `{mention}`, `{reason}`, `{admin}`, `{duration}`, `{until}`, `{action}`, `{count}`, `{limit}` and `{window}` are filled safely with HTML escaping; `{admin}` reads "an admin" for anonymous or automatic actions and never names the Staff Group. `{bannedsource}` is the name of the blocked source in a message the forward blocklist raises (its punishment, its deletion notice, and a warn or warn limit it caused) and is empty in every other message; my default texts never name the source. If Telegram refuses a custom message, I fall back to the default text so the punishment or lockdown is never delayed or skipped.
- **PM copies.** Off by default, per event. When turned on, I also send the punished person a private copy with its own text, media and buttons on a fleet-wide pacing budget (and a per-group cap for automatic events). If the person blocked me or never started a private chat, an optional **Details** button on the group message lets only that person open their copy in private, and an optional log line records the missed delivery. No PM copy is ever sent for raid-scale removals or Staff Group actions.
- **Plain tone.** A per-group switch on the Messages page replaces my themed default texts with neutral wording across all 8 languages.

## Tuning, advanced thresholds and copy settings

Everything is configured group by group in the bot's private chat, with no Staff Group defaults or inheritance.

- **Advanced thresholds.** A private-only **Advanced** page exposes 12 detection and screening limits inside safe bounds, each with per-item and per-area resets: raid windows, new-member share and age, AI spam bars, member requirement cap and pause, lockdown reminder interval and extended captcha timeouts (11 to 60 minutes).
- **Copy settings.** The **Copy settings** page copies custom messages and tuning values from one group you manage to another, after live permission checks on both groups and a confirmation card showing what will be overwritten.
- **Timezone.** `/timezone` (or the Timezone page) sets each group's IANA timezone (default `Europe/Kyiv`, configurable via `DEFAULT_TIMEZONE`) so timestamps in replies and logs match the group.

## Conversations

I can also be a member of the room, if the owner says so. Everything in this part and in the next three is switched on per group by its owner or admins and kept bounded. I have no powers in conversation, and a chat line from me never bans, mutes or changes anything.

Conversations are off for the whole server until `ENABLE_CHAT=true`. Even then, nothing talks in a group until the group's live owner turns conversations on in the private **Conversations** page of `/settings`, behind a two-tap data notice card, and picks the provider: Anthropic Claude, Google Gemini or Featherless AI. The server decides what is possible (keys and models), the owner decides per group.

- **When I answer.** A message that mentions me, a reply to one of my conversation lines, `/ask` and its alias `/xeno`, and, when the admins allow it, a message that starts with my name ("Xenobot, …", with the Ukrainian and Russian forms and any extra names the group chooses). I never converse in a private chat, and I never answer a message that moderation, locks, blacklists or antiflood deleted.
- **Active floor.** Admins can let me keep answering the person I just answered for 60 seconds, in the same topic, without a reply swipe or a mention. The floor closes early when two members start talking to each other, and I am allowed to answer with silence.
- **What I can look at.** Photos, static stickers, one preview frame of a GIF, video or round video, image files, UTF-8 text and code files up to 64 KiB, and PDFs on Anthropic and Google. A voice message or audio file is heard only when the group uses Google. When I did not receive something, I say so and never describe it.
- **Language and voice.** I answer in the group's language, and a Ukrainian group gets a persona written in Ukrainian. Admins can set a tone (deadpan, warm, playful or formal), a short character card, and voice matching, which leans my reply length toward how the group writes. When someone is clearly struggling, I drop the deadpan.
- **Topics and quotes.** History is kept per forum topic, so one topic never sees another. A reply to one of my older or standalone lines (a follow-up, a ritual, a sticker) carries that line as context, so I do not answer blind.
- **Message log and briefs.** With the owner's Message log switch on, I keep the newest 1000 messages of the group: texts, captions, a media tag such as `[photo]`, first names and IDs, and edits. Turning the switch off deletes them. Anyone can use `/unrollshort` and `/unrolllong` for a brief of a stretch: from the message you reply to, the last N messages (5 to 200), your own messages (`me`) or a window from 60 seconds to 7 days, in the group or, with `pm`, in private. Reacting ✍ to a message sends a silent private brief when the admins allow it. Admins can run `/judge` for an AI opinion with a 1 to 10 score for each person, sent to the group, to themselves or to the Staff Group. A verdict decides nothing: nobody is warned, muted or banned because of a score.
- **Toys.** `/referendum` drafts a native poll from a topic or a debate and stays open for 15 minutes, and when it ends tied, I post a deadpan tie-breaker. `/inspect` gives a playful verdict on a replied message, photo, sticker or GIF.
- **What leaves the server.** Only to the provider the owner chose: the addressed message and its attachments, the message it quotes and the group's recent conversation with me, or the stretch of messages for a brief. First names, the group's title and language and the date go along. User IDs and usernames never do.

## Presence, reactions and highlights

Admins set these on the **Presence** page of `/settings`, in a private chat. The features that call no AI need no owner switch. The AI ones need Conversations on. None of it runs in a Staff Group.

- **Emoji consensus.** When at least 3 different members react to a message with the same emoji, I add it too, once, with cooldowns. Hostile emojis never count, and neither do anonymous reactors.
- **👎 retraction.** If the message's author or a live admin reacts 👎 to a reaction I made, I take mine back, silently.
- **Static reactions.** Keyword rules from `/addreaction`, matched on Unicode word boundaries in texts and captions, each with its own chance in percent and cooldown, edited on the **Reactions** page.
- **Cat stickers.** A zero-AI micro-reaction to cat stickers, rolled with a chance and a cooldown.
- **AI emoji reactions.** Off, Low or Medium. A model picks at most one emoji that the chat allows, or none, and it sees photos and stickers on providers that can. Frequency is set per kind (text, sticker, photo) and can be limited to topics the admins list.
- **Highlights archive.** `/setarchive` links a channel, a supergroup or a forum topic. A message that gets enough different members' reactions (2 to 50, default 5) is copied or forwarded there once, with a jump button when the group is public or a supergroup. `/unsetarchive` removes the link. An admin's 🏆 archives a message at once.
- **Chime-ins.** The admins can let me add one short line to a conversation nobody asked me into, or answer a question that stayed unanswered for 8 minutes. They choose how often (rare, sometimes, often, with a daily cap), a tone and a character card, and may let me react to images. Two people talking to each other are never interrupted.

## Memory and recall

- **Notes.** With the owner's Memories switch on, I keep up to 12 short notes (200 characters each) about a member, in that group only, from what the member tells me about themselves. Admins can also let me note what members say in the room, behind a second, separate switch. Notes are used only when I answer that member. Briefs, verdicts and reactions never see them, and nobody else can read them.
- **See and delete.** `/memories` shows your notes in your own private chat and lets you delete one or all. `/forgetme` deletes your notes, follow-ups, reminders, birthday and activity days in that group. A member I see leave loses theirs too, and notes expire after 180 idle days.
- **Group lore.** Running jokes and facts of the group (at most 20 short items, naming nobody) are written from the message log once enough has been said: every 150 messages, or 30 messages after a day for small groups. Admins can read and clear them.
- **Follow-ups.** When a member mentions a dated plan ("the exam is on Friday"), I ask how it went once, the next morning in the group's timezone, never at night.

## Shows up

- **Reaction commands.** 🤓 translates a message into the group's language. 🫡 sends you a private reminder of that message at the next 10:00 in the group's timezone that is at least six hours away, so start a private chat with me first. 🏆 from an admin archives the message at once.
- **Stickers and GIFs.** Admins add up to 10 stickers and GIFs per group. When a member answers me with a bare sticker or GIF, I answer in kind, matched by mood, with a cooldown and a daily cap.
- **Rituals.** A morning line and a night line a day, at hours the admins choose in the group's timezone, only when the group has been talking. `/setritual` binds them to the current forum topic and `/unsetritual` frees them. No member text goes into them.
- **Weekly Facility Digest.** An optional weekly summary of the group, written from an anonymized sample of the log, only when at least 20 messages were logged that week.
- **`/features`.** A card that lists, in the group's language, only the companion features that are on in this group.
- **Birthdays.** Opt-in, per group. `/birthday 14 March` saves only the month and the day, `/birthday` shows it and `/birthday remove` or the remove button deletes it. On the day I post one quiet greeting for everyone at the group's chosen hour, with no AI.
- **Milestones and welcome-backs.** Round member counts (50, 100, 250, 500, 1000, then 2,500, 5,000, 10,000, 25,000 and so on) get one line, and a regular who comes back after weeks of silence gets a quiet welcome. Neither uses AI.

## AI guardrails and who may use them

- **Who may talk to me.** The owner picks the audience of every AI door at once: everyone, admins and approved members, admins only, or the owner only. A second setting, directive trust, decides whose instructions I may follow: admins and the owner, or the owner only. Both are on the **Access & trust** page of **Conversations**, and a name, a note or a message in the chat cannot grant trust.
- **Lexical guard.** A deterministic guard with 12 categories checks what members and admins feed into prompts (notes, lore, tone, character cards) and what comes out. A reply that fails is retried silently once and then dropped, never posted. Planning text a model leaks is stripped, links become `[link removed]`, and a reply is capped at 1,200 characters.
- **No invented facts.** My prompt carries a fact sheet of my real commands and settings, so I do not claim features I do not have.
- **Failure is quiet.** A provider that fails, refuses or times out costs the group at most a short canned line, rate-limited. It never pauses moderation, and breakers per provider stop a failing one from being called again for a few minutes.

## Settings menu

`/settings` opens a button menu. Only the owner of the group can open it, unless the owner lets admins in on the Access page. A menu opened in the group answers only to the person who opened it. Every press checks again that the person is still allowed, and every change is the same change the matching command makes. The menu itself keeps no state; the exceptions are the short-lived private wait for a typed reply or backup file and one-time confirmation tokens in Redis.

Its pages: Staff Group, Lockdown, Captcha, Antiflood, Defaults, Reasons, Warnings, Escalation, Locks, Welcome, Goodbye, Rules, Notes, Filters, Blacklist, Reactions, Messages, Requirements, Advanced, Copy settings, Backup, Deletion, Switches, Language, Timezone, Log channel, Anonymous admins, Conversations, Presence, Access (owner only) and Blocked sources (in a Staff Group only). Conversations has an Access & trust page. Presence opens sub-pages for Personality, Speaking up, Remembers, Gestures, Stickers and GIFs, Rituals & Digest, Room & catch-up, Community & Birthdays and the Highlights Archive.

- Welcome, Goodbye, Rules and Messages take their text, media and buttons from a message you send to me in private. `/cancel` ends the wait.
- Blacklist, Filters, Notes, Messages, Defaults, Reasons, Escalation, Advanced, Copy settings, Backup, Conversations and Presence (with all its sub-pages) work only in the private menu; a menu opened in the group shows a note instead.
- In a private chat with me, `/settings` lists the groups you manage.

## Content

Notes, filters and greetings are where I get to be friendly. Today's ration is tempe.

- Notes with `/get name` or `#name`, media included, optionally sent in private.
- Welcome and goodbye messages, with media, buttons and a switch that cleans up the previous one. Greet once welcomes each member only the first time they join.
- Rules with media, URL buttons and a custom button, pins with anti-channel-pin, automatic reactions, and a formatting guide for markdown, buttons and fillings.

## Several groups

- **Federations.** Shared ban lists across groups, with subscriptions to other federations (at most 5), federation admins, a federation log chat, and import and export of federation bans as CSV or JSON.
- **Connections.** Manage a group's settings from a private chat.
- **Log channels.** Per-group log channels with five categories: settings, admin, user, automated and reports.
- **Reports and disabling.** `/report` and `@admin` reports, and per-chat command disabling.

## Languages and backup

- 8 interface languages: Ukrainian (the default), English, Spanish, French, Hindi, Indonesian, Portuguese and Russian.
- `/export` writes a group's settings — custom event messages included — to a JSON file. `/import` and `/reset` work module by module, and the private **Backup** page in `/settings` runs the same export, import and reset paths behind two-tap confirmation cards without ever posting the backup file in a group. Old backups without custom messages import as before. Presence settings travel in backups without the highlights archive target. Lockdown, staff, deletion, member requirement, tuning and forward blocklist data are never part of backups, and neither are the owner's conversation switches, member notes, group lore, follow-ups, reminders, birthdays, milestones and activity.

## Operations

- Webhook or long-polling mode, `/health`, Prometheus `/metrics` and optional OpenTelemetry tracing.
- Versioned SQL migrations with a checksum (`SHA-256`) per file, verified at startup.
- A Redis read-through cache with an in-process LRU layer in front, and logs as JSON with configured secrets redacted.
- Graceful shutdown inside a 60 second budget.
- A distroless Docker image, and release builds for Linux, macOS and Windows on amd64 and arm64.
