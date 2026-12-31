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
- Moderation record: I keep warnings, mutes, kicks, bans and deletions by a rule for 365 days, whether an admin, a rule or the AI filter acted. `/history` sends an admin a member's records in private. `/why` shows you, in private, your own warnings, mutes, kicks and bans of the last 30 days and the messages I deleted for a blocked word, a blocked forward, the newcomer or repeat rules, or as spam. It names no admin. Deletions by a lock, a timer or `/purge` and bans from a lockdown or a federation are not recorded.
- Names: I remember the first name and username of accounts I see. After 365 days without seeing an account I erase both and keep only its ID and language. The bot's owner and team are kept.
- Clean-up after a ban: after `/ban`, `/tban`, `/dban` or a ban from a report card or a spam post, a button deletes the person's last messages in that group, at most 50 from the last 47 hours. Nothing goes until an admin who can delete messages presses it. For this I keep message numbers, never texts.
- Purges, message deletion, promote and demote, custom admin titles, and changing the group title, photo and description.
- Approvals: approved members skip antiflood, blacklists, the forward blocklist, locks, the AI spam filter, the newcomer, repeat and reaction rules, member requirements and captcha without becoming admins.
- Anonymous admins prove who they are with one tap on a button before an admin command runs, and the command then runs as the person who tapped. `/anonadmin` shows or changes the group's AnonAdmin mode, and only the group creator can change it.

## Protection

Spam gets the same treatment as everything else: a procedure, and no opinions.

- **Protection page.** The first page of `/settings` in a private chat, and the one to open first. It says what does not work right now and why: a right I am missing, a filter that cannot run, a log channel I cannot post in. Then it shows seven parts, each on or off and with a button to its page: captcha, antiflood, repeated messages, newcomer limits, AI spam filter, disguised words and the log channel. **Turn on the recommended set** first lists what it would change: captcha, antiflood at 10 messages in a row, copies of the same message deleted, no links or forwards from newcomers, and disguised words. What you have already set stays as it is, and the AI spam filter is left out, because it sends messages to an AI service. The button is for admins who can restrict members, and I need that right too. When I am added to a supergroup, I say how much of this is on and give a button that opens the page.
- **What I read.** Blacklists, the link lock, the newcomer rules and the AI spam filter also check edited messages, polls, checklists, contact cards, link buttons and text quoted from another chat. One bad item removes its whole album, with one punishment.
- **Antiflood.** Off by default. With a limit N from 3 to 100, I act on anyone who sends more than N messages in a row within 60 seconds, or more than twice N within 20 seconds, whoever else is writing. The action is ban, kick, mute, timed ban or timed mute, and a 1 hour mute until an admin picks one. `/setflood` with `0`, `off` or `no` switches it off.
- **Locks.** 23 lock types: links, media, programs sent as files, stickers, forwards, bots, right-to-left text and more. Admins and approved members are never affected. With a log channel, each removed message is posted there, with its text only while **Message texts** is on, and so is the ban of a bot that the bots lock removes, with who added it.
- **Blacklists.** A blocked word matches as a whole word, a star opens an edge (`spam*`, `*spam*`), and a phrase goes in quotes. Words added before this rule still match anywhere and are listed as `*word*`. The action on a match: warn (the default), mute, kick, ban, timed mute, timed ban or none. With none, I only delete the message. **Catch disguised words**, on the Blacklist page, also finds a word written with look-alike letters or hidden characters. It is off by default, and an admin who can restrict members may turn it on.
- **Filters.** Keyword auto-replies, at most 150 filters in one chat.
- **Newcomers.** On the Newcomers page, all off by default, an admin who can restrict members can have me delete links, forwards, media or mentions of outsiders that a newcomer posts. A newcomer is someone who joined while a setting for newcomers was on, until they have been here 24 hours and sent 5 messages or an admin approves them, 30 days at most. These rules never warn or mute.
- **Repeated messages.** On the same page, off by default. When one member posts the same text 3 times within 10 minutes, or 3 members post it, I delete every copy. **Delete and mute** also mutes for an hour whoever posted three and, when 3 members posted it, the newcomers among them. Texts under 20 characters are not counted, and neither is a text an admin marked as not spam. When one member's copies reach 3 groups linked to one Staff Group, the Staff Group gets an alert, at most one an hour for that member and text.
- **Reaction spam.** On the same page, off by default. A newcomer who has never written and reacts to 20 different messages within an hour loses all their reactions in the group, and the log channel gets a post with a **Ban** button. This rule and the one above do nothing without Redis.
- **AI spam filter.** Off in every chat until an admin turns it on with `/aispam on`. When the model is confident, I delete the message quietly by default: no warn, no mute, no reply. An optional, rate-limited deletion notice can be enabled per group on the Messages page. Confident means 80 percent for English text and 90 percent for other languages. With **AI only when risky** on the Newcomers page, it checks newcomers, and others only when a message has a link, a forward, a story, a quote from another chat, a contact or look-alike letters. The provider, TypeSafe, gets the text, the group's title, description and rules, and the sender's last few messages, but no names or IDs. The filter does nothing without `TYPESAFE_API_KEY`, and `ENABLE_AISPAM=false` switches off every AI check of messages, pictures and names. While the provider is failing, messages stay, and the admins are told once that nothing is checked until it answers.
- **Checking the AI filter.** `/aispam practice` deletes nothing and posts to the log channel, which it needs, what I would have deleted. Each decision posted there says in words what kind of spam I saw and how sure I was, with **Not spam** and **Ban** or, in practice, **Right**. After **Not spam** come **Repost** and **Trust this member**, which approves the member. **Show the decisions**, on the AI spam page, lists them all, also in a group without a log channel. The buttons are for admins who can restrict members.
- **When I am not sure.** A doubtful message from a newcomer, or one with a link or another sign of risk, stays in the group. If the log channel takes automatic actions, I ask there: **Spam** or **Fine**, at most 10 times a day.
- **`/spam`.** As a reply, an admin who can restrict members deletes a message as spam, with the AI filter on or off. A text of at least 20 characters is remembered for 90 days and deleted at once when it comes back. In practice mode it is only reported.
- **Spam pictures.** **Delete spam pictures**, under **What is checked** on the AI spam page, is off by default and needs the filter and an image provider. Pictures, stickers and one frame of a GIF or video from members who joined in the last 24 hours, or who are still newcomers, are then checked, and deleted from 90 percent.
- **Voice messages.** **Check voice messages**, under **What is checked** on the AI spam page, is off by default and needs the filter and `GEMINI_API_KEY`. Voice messages, audio files and round videos from the same members, up to 60 seconds and 5 MiB, go to Google to be written down, and the words are judged like a text.
- **What the filter keeps.** The text of a message I deleted, doubted or would have deleted in practice is kept for 7 days for the group's admins, also after `/forgetme`. Each text message the AI filter deletes is also posted to the bot operator's `MESSAGE_DUMP` chat with the group and the sender's name and ID, and stays there. **Help improve the spam filter**, off by default and only for the group's owner, keeps marked texts for 90 days without IDs, `@names` and phone numbers, and the bot's developers can read them.
- **Join captcha.** Three modes: math, text in an image, and Turnstile. New members stay muted until they pass. The defaults are a time limit of 2 minutes (1 to 10 minutes via `/captchatime`, or 11 to 60 minutes on the Advanced page), kick on failure and 3 attempts, and each member has one open captcha per group. Turnstile is a Cloudflare check on a web page that opens as a Telegram Mini App. The bot's server decides the result, and the page only shows it. Math and text need none of the Turnstile setup. Without Redis the web captcha is unavailable, and a group set to Turnstile gets the math captcha instead. Setup is in [Getting started](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/self-hosting/setup-guide.md).
- **Lost rights.** When I lose my admin role, or the right to delete messages or restrict members, I say once which features of the group stop working: in the log channel, else to the owner in private, else in the group. In a linked group its Staff Group is told of a lost role or restrict right instead, and in a basic group only the lost admin role is told. At most once a day I also say that the captcha cannot mute new members or the AI spam filter cannot delete.

## Staff Group

A Staff Group is one group of trusted admins that manages your other groups.

The owner of a group makes it the Staff Group with `/setstaff`, sent as yourself and not anonymously. A person who owns both groups links another group to it with `/linkstaff`, and `/unlinkstaff` removes the link. A link lasts only while the person who made it is the live creator of both groups. I recheck, and I remove the link when the owner changes.

In the Staff Group, `/ban`, `/tban`, `/mute`, `/tmute`, `/kick`, `/unban` and `/unmute` act in every linked group.

- I post a confirmation card first. Only the sender can confirm it, and it expires after 5 minutes.
- In each linked group I act only where the issuer is a live admin who can restrict members, and never against that group's admins or owner.
- The result lists the groups as done, skipped or failed. In a very long list the done ones shrink to a number, and every skipped or failed group is still named.
- `/ban` and `/mute` take an optional duration, `/tban` and `/tmute` require one, with `m`, `h`, `d` or `w`. A duration longer than 366 days means permanent.
- `/sban`, `/dban`, `/skick`, `/dkick`, `/smute` and `/dmute` are refused in the Staff Group with a hint.
- A finished ban, mute, unban or unmute gets an Undo button that any Staff Group member can press. A kick cannot be undone. Each group is put back only where the person pressing it can restrict members, and only if nothing changed since.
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
- **AI burst.** 5 spam verdicts from at least 3 accounts within 120 seconds. One verdict never locks a group, and AI never deletes or bans on this path. Suspicious text from members who joined in the last 24 hours is checked by TypeSafe. Their photos, image files, GIFs, stickers and video thumbnails are checked by the configured vision AI (Anthropic or Featherless AI). Each check runs only when it is configured, and without a configured moderation provider no image is sent for it.
- All three are on by default, and `/autolockdown` sets each threshold from 3 to 500. Admins, approved users and commands I handle never count. After a lift I do not lock the group again automatically for 10 minutes. When I see a raid but cannot lock the group, I warn the Staff Group and the log channel, or the group itself with its admins mentioned when it has neither, at most once every 24 hours.

When a group is locked, I post an alert to its linked Staff Group and, when the admin log category is on, to its log channel, then a reminder every hour (15 minutes to 24 hours on the Advanced page). The alert has the buttons Lift, Ban recent joiners (bans for good, and cannot be undone) and, when they came by an invite link I made, Revoke link. Every press is checked live against the locked group. Being in the Staff Group is not enough.

The log channel also says who lifted a lockdown, how long it lasted and who revoked the link. It never names an anonymous admin; the Staff Group's alert does.

For an automatic lockdown of a group with neither, the alert goes to the group itself, with its admins mentioned, no names of the joiners and no Revoke link. I remind the group after an hour and then every 6 hours.

## Member requirements

Nine rules, each with its own punishment: off, warn, kick, ban or mute. Every rule starts off, and they are set only in `/settings`, because there is no command for them. Supergroups only.

- No last name. No username.
- Russian letters (the letters `ы ъ э ё`), Arabic letters or Chinese characters in the first or last name. The name rules go by the first and last name, never the username.
- No profile photo that I can see.
- Not subscribed to the group's linked channel. This works only in a group linked to a channel, and only while I am an admin of that channel.
- A spam-like name, judged by AI. I send only the first name, last name and username to the configured AI provider (Anthropic or Featherless AI), never messages. New members are checked, and those who were here before only after they change their name. The rule is off when `ENABLE_AISPAM` is false or no moderation provider is configured.
- A name or username that copies an administrator's, look-alike letters and an added “admin” or “support” included. A short one-word name such as Alex does not count, and anonymous admins are not compared.

Members are checked at their next message and, with Check on join, right after the captcha. Delete messages removes every message of a member who breaks a rule. A muted member gets an "I fixed it" button that frees only that member, and only from a mute the requirements placed. A check that cannot be answered punishes nobody. The log channel gets a post when a member is let back with "I fixed it" and when punishments are paused.

## Message deletion

Scheduled deletion lives on the Deletion page of `/settings` and keeps a chat readable. Everything starts at Keep or Off, and the queue survives a restart.

- **Service messages.** 12 kinds, among them member joined, member left, pinned message and title change. Each is kept, deleted at once, or deleted after 10 seconds, 1 minute, 10 minutes, 1 hour, 6 hours or 24 hours.
- **Bot messages.** 5 kinds: the welcome, the goodbye, the rules, automatic punishment notices, and replies to manual punishment commands. They are off by default and can be set from 1 minute to 24 hours.
- **Member messages.** 3 rules. Commands deletes every command I handle after I have answered it, an admin's included. A command meant for another bot, or an unknown word, is never touched. Edited messages deletes a member's message that is edited later than a grace of 30 seconds, 1, 5, 15 or 60 minutes after it was sent. Self-destruct deletes every message a member sends after 1, 5, 10 minutes or 1, 6, 24 hours, except pinned ones. The last two never touch admins and approved members.

A message older than 47 hours is dropped quietly, because Telegram no longer allows deleting it. Staff Group messages, lockdown alerts, captcha challenges and log posts are never deleted, and the Deletion page does not exist in a Staff Group.

## Custom messages and PM copies

Every group can decide what I say when I punish someone or lock the chat, from the **Messages** page in a private `/settings` menu. A group that sets nothing keeps the exact default replies.

- **Events.** Four families: manual punishments (ban, timed ban, kick, mute, timed mute, unban, unmute), automatic punishments (warn, warn limit, antiflood, blacklist, forward blocklist), screening notices (failed captcha, member requirement warn/kick/ban/mute, optional AI spam deletion notice) and lockdowns (manual start, join surge, flood, AI burst, lift). Staff Group actions, lockdown alerts, raid-scale removals, log posts and captcha challenges are never changed.
- **Editor and fallback.** Each event takes one custom text (replacing all 8 languages for that group), at most one media item, URL buttons, previews and a **Silent** switch (act without posting in the group). Placeholders such as `{first}`, `{mention}`, `{reason}`, `{admin}`, `{duration}`, `{until}`, `{action}`, `{count}`, `{limit}` and `{window}` are filled safely with HTML escaping; `{admin}` reads "an admin" for anonymous or automatic actions and never names the Staff Group. `{bannedsource}` is the name of the blocked source in a message the forward blocklist raises (its punishment, its deletion notice, and a warn or warn limit it caused) and is empty in every other message; my default texts never name the source. If Telegram refuses a custom message, I fall back to the default text so the punishment or lockdown is never delayed or skipped.
- **PM copies.** Off by default, per event. When turned on, I also send the punished person a private copy with its own text, media and buttons on a fleet-wide pacing budget. It goes only to someone who was a member of the group, a custom text always starts with a line of mine that names the group, and I send at most 10 a minute per group for automatic events, and for admin commands at most 30 an hour per group and 10 a day to one person. If the person blocked me or never started a private chat, an optional **Details** button on the group message lets only that person open their copy in private, and an optional log line records the missed delivery. No PM copy is ever sent for raid-scale removals or Staff Group actions.
- **Plain tone.** A per-group switch on the Messages page replaces my themed default texts with neutral wording across all 8 languages.

## Tuning, advanced thresholds and copy settings

Everything is configured group by group in the bot's private chat, with no Staff Group defaults or inheritance.

- **Advanced thresholds.** A private-only **Advanced** page exposes 12 detection and screening limits inside safe bounds, each with per-item and per-area resets: raid windows, new-member share and age, the AI bars for raid pictures and spam-like names, member requirement cap and pause, lockdown reminder interval and extended captcha timeouts (11 to 60 minutes).
- **Copy settings.** The **Copy settings** page copies custom messages and tuning values from one group you manage to another, after live permission checks on both groups and a confirmation card showing what will be overwritten.
- **Timezone.** `/timezone` (or the Timezone page) sets each group's IANA timezone (default `Europe/Kyiv`, configurable via `DEFAULT_TIMEZONE`) so timestamps in replies and logs match the group.

## Conversations

I can also be a member of the room, if the owner says so. Everything in this part and in the next three, except the 👎 retraction, is switched on per group by its owner or admins and kept bounded. I have no powers in conversation, and a chat line from me never bans, mutes or changes anything.

Conversations are off for the whole server until `ENABLE_CHAT=true`. Even then, nothing talks in a group until the group's live owner turns conversations on in the private **Conversations** page of `/settings`, behind a two-tap data notice card, and picks the provider: Anthropic, Google or Featherless AI. The server decides what is possible (keys and models), the owner decides per group. Without Redis there are no conversations and no message log.

- **When I answer.** A message that mentions me, a reply to one of my conversation lines, `/ask` and its alias `/xeno`, and, when the admins allow it, a message that starts with my name ("Xenobot, …", with the Ukrainian and Russian forms and any extra names the group chooses). Several quick messages get one answer: I wait about 2 seconds for the next one, 6 at most. `/ask` is answered without the wait. I answer one message at a time in a topic. I never converse in a private chat, and I never answer a message that moderation, locks, blacklists or antiflood deleted.
- **Active floor.** Admins can let me keep answering for 60 seconds in the topic where I just answered, at most 4 times in a row, without a reply swipe or a mention. The floor closes early when two members start talking to each other, and I am allowed to answer with silence.
- **What I can look at.** Photos, static stickers, one preview frame of a GIF, video or round video, image files, UTF-8 text and code files up to 64 KiB, and PDFs of up to 30 pages on Anthropic and Google. A voice message or audio file of up to 5 minutes is heard only when the group uses Google. When I did not receive something, I say so and never describe it.
- **Language and voice.** I answer in the group's language, and a Ukrainian group gets a persona written in Ukrainian. Admins can set a tone (deadpan, warm, playful or formal), a short character card, and voice matching, which leans my reply length toward how the group writes, and list up to 20 phrases I should avoid. A reply that repeats one of my recent lines is written again once. When someone is clearly struggling, I drop the deadpan.
- **Topics and quotes.** History is kept per forum topic, so one topic never sees another. I read the last 12 lines said to me and by me, and forget them 2 hours after the last one. With **Room context**, which admins turn on and which needs the message log, I read up to 150 lines (about 24,000 characters) of the topic since 04:00 or from the last 6 hours, whichever reaches further back, with who replied to whom and where time passed. A reply to one of my older or standalone lines (a follow-up, a ritual, a sticker) carries that line as context, and a selected quote carries the selected part. `/reboot` from an admin makes me forget what I said in this topic, for when I go round in circles.
- **Message log and briefs.** With the owner's Message log switch on, I keep the newest 1000 messages of the group: texts, captions, a media tag such as `[photo]`, first names and IDs, edits and what a message replies to. Turning the switch off deletes them. Anyone can use `/unrollshort` and `/unrolllong` for a brief of a stretch: from the message you reply to, the last N messages (5 to 200), everything since your last message (`me`) or a window from 60 seconds to 7 days, in the group or, with `pm`, in private. Reacting ✍ to a message sends a silent private brief when the admins allow it. Admins can run `/judge` for an AI opinion with a 1 to 10 score for each person, sent to the group, to themselves or to the Staff Group. A verdict decides nothing: nobody is warned, muted or banned because of a score.
- **Ask the moderation records.** With Conversations on, an admin can run `/modlog <question>` and get an AI answer in private from the group's moderation records of the last 30 days (at most the newest 200). The bot counts the totals itself. The provider gets first names, actions, rules, times and reasons, never IDs, usernames or message texts; anonymous admins are not named. The answer can be wrong: `/history` shows the exact list for a member. 6 questions an hour per admin, 20 per group.
- **Web search.** Off by default; the owner turns it on under **Access & trust** on the Conversations page. A reply you ask for (`/ask`, a mention, a reply or my name) may then search the web with Claude's own search tool, at most twice per answer, and ends with the sites it used. The provider takes words from the conversation as the query, results can be wrong, and searches cost extra. 3 answers with a search an hour per member, 15 per group. It works only with Claude: Featherless has no such tool, and Google's terms require a search widget that a Telegram message cannot show.
- **Toys.** `/referendum` drafts a native poll from a topic or a debate and stays open for 15 minutes, and when it ends tied, I post a deadpan tie-breaker. `/inspect` gives a playful verdict on a replied message, photo, sticker, GIF or video.
- **What leaves the server.** To the provider the owner chose go the addressed message, its attachments and what its author adds within those few seconds, the message it quotes (from another chat, with that chat's title) and the conversation described above, with the group's rules when it has any, or the stretch of messages for a brief. With Daily memory on, the days go along too, also with the weekly digest, and the messages of each day also go to the provider that writes the memory. Chime-ins, AI reactions, translations and the memory features below send the messages they work on, or add what they hold, once they are on. First names, the group's title and language and the date and time go along. I never add user IDs or usernames.

## Presence, reactions and highlights

Admins set these on the **Presence** page of `/settings`, in a private chat. The features that call no AI need no owner switch. The AI ones need Conversations on. I see reactions only while I am an admin of the group. None of it runs in a Staff Group.

- **Emoji consensus.** When enough different members (3 by default, from 2 to 20) react to a message with the same emoji, I add it too, once, with cooldowns. Hostile emojis never count, and neither do anonymous reactors.
- **👎 retraction.** On by default. If the message's author or a live admin reacts 👎 to a reaction I made, I take mine back, silently. If the person I answered, or an admin, puts 👎 on one of my own lines of the last 24 hours, I delete the line and no longer go by it. Briefs, verdicts, polls, translations and the answers of `/remember` and `/quiet` stay.
- **Static reactions.** Keyword rules from `/addreaction`. A keyword matches anywhere in a text, and on the **Reactions** page each rule can be set to whole words only, to captions too, and to its own chance in percent and cooldown.
- **Cat stickers.** A zero-AI micro-reaction to cat stickers, rolled with a chance and a cooldown.
- **AI emoji reactions.** Off, Low or Medium. A model picks at most one emoji that the chat allows, or none, and it sees photos, stickers and one frame of a GIF or video on models that can. Frequency is set per kind (text, sticker, photo) and can be limited to topics the admins list.
- **Highlights archive.** `/setarchive` links a channel, a supergroup or a forum topic. A message that gets enough different members' reactions (2 to 50, default 5) is copied or forwarded there once, with a jump button when the group is public or a supergroup. `/unsetarchive` removes the link. An admin's 🏆 archives a message at once.
- **Chime-ins.** The admins can let me add one short line to a conversation nobody asked me into, or answer a question that stayed unanswered for 8 minutes. They choose how often (rare, sometimes, often, with a daily cap), a tone and a character card, and may let me react to images. Two people talking to each other are never interrupted. This needs the message log too.
- **Quiet.** `/quiet 6h` from an admin, or an admin telling me to be quiet (while an active floor is open, my name is not needed), stops everything I start by myself, for 1 minute to 7 days (12 hours when no time is given). Moderation, questions to me and commands go on. Daily lines, birthdays and welcome-backs of that time are dropped, and follow-ups wait. `/quiet off` ends it.

## Memory and recall

Everything here is off by default. The owner switches on the message log, memories, recall and picture descriptions on the **Conversations** page, and Daily memory on the **Days** page. Admins switch on the rest on the **Presence** page.

- **Notes.** With the owner's Memories switch on, I keep up to 12 short notes (200 characters each) about a member, in that group only, from what the member tells me about themselves. Admins can also let me note what members say in the room, behind a second, separate switch. `/remember I do not eat meat`, or asking me to remember it, saves a fact in your own words, which I never reword or drop to make room. Dates, times and years may stand in it; links, `@names` and phone numbers may not, and I take facts only from people the owner's audience setting allows. Notes are used only when I answer that member. Briefs, verdicts and reactions never see them, and nobody else can read them.
- **See and delete.** `/memories` shows your notes in your own private chat and lets you delete one or all. It also says how many points of the daily memory are about you and has the **Don't write about me** button. `/forgetme` deletes your notes, follow-ups, reminders, birthday, activity days, message log lines, your side of our recent conversation, recalled messages and daily memory points in that group, and clears its topic summaries. The moderation history is kept. `/aiforget`, as a reply from the message's author or an admin, removes that message from the log, my conversation, the topic's summary, recall, follow-ups and the daily memory. A member I see leave loses their notes, follow-ups, reminders, birthday, activity days, recalled messages and daily memory points, and notes expire after 180 idle days.
- **Deleted messages.** What I delete, by a rule or for an admin, also leaves the message log, my conversation, recall, the summary that had read it and the daily memory. Telegram does not tell me about messages people delete by hand, so those stay until they age out.
- **Group lore.** Running jokes and facts of the group (at most 20 short items, naming nobody) are written from the message log once enough has been said: every 150 messages, or 30 messages after a day for small groups. Admins can read and clear them. With **Group slang** on as well, I suggest words the group uses in its own way, and none is used until an admin adds it to the lorebook.
- **Topic summaries.** A short summary of each topic, renewed about every 60 messages and naming nobody, keeps what the last lines no longer show. Turning it off deletes the summaries.
- **Lorebook.** Up to 50 entries written by admins. I read an entry when its keywords come up in a talk with me or before a chime-in, or always if the entry is set so.
- **Long-term recall.** When I answer, I can look up older messages of the group that fit, up to 90 days back. It needs the message log and a Google key on the server: Google builds the search index, whichever provider the group uses.
- **Documents.** Admins can add up to 5 documents (`.txt`, `.md` or a long message, up to 200 KB each) that I check before I answer. They need recall on.
- **Picture descriptions.** The provider adds a few words about each logged photo, sticker or preview frame to the message log, at most 30 an hour, so briefs and answers know what was shown.
- **Follow-ups.** With Memories on, when a member tells me about a dated plan ("the exam is on Friday"), I ask how it went once, the next morning in the group's timezone, never at night. With the message log on, I first read the topic's last 16 messages and stay silent when the question no longer fits.

### Daily memory

With **Daily memory** on, I write a short memory of each day and use it when we talk. It is off by default, only the group's owner can turn it on, on the **Days** page (**Presence**, **Personality**, **Days**), and it needs the owner's Conversations, Message log and Memory switches. Turning it on also turns **Room context** on.

- **What is kept.** A day runs from 04:00 to 04:00 in the group's timezone: up to 12 points of one sentence each, and one line of mood without names. During the day I make notes after about 150 messages, or 30 messages and four hours. A day with under 10 messages is only marked as quiet. Turning it on also writes the earlier days the message log still covers, at most 7. A day the log holds only in part, because it was switched on during that day, is written from the 10 or more messages it has.
- **Names.** Points name people by first name, and only people who write in the group. Health, religion, politics, money, addresses and the like are left out. A nickname or another spelling I do not know can slip through, and an admin can delete that point.
- **Who writes it.** Claude, with the model in `CHAT_MEMORY_MODEL`, when the server has an Anthropic key, whatever provider the group talks to. Otherwise the group's own provider. The page names the company before the owner agrees, and if another one would take over, writing pauses until the owner agrees again.
- **Where it is used.** Replies and chime-ins see the last 7 days (2 in a group on Featherless) and today's notes. A reply also looks up older days and months when you name a date or ask about something old. A day that is not shown is not forgotten: I ask which date you mean. The mood of the last closed day nudges how I talk.
- **Morning line and plans.** An admin can let the morning line pick up one warm or neutral point from the last three days, and switch on **Group plans**: I keep up to 5 open plans and write one line before each and one the day after.
- **My own words.** What I say is kept for 2 days, per topic, and read together with the messages.
- **Years.** Once all days of a month are more than 90 days old, they fold into one memory of that month, up to 15 points. Months stay until somebody removes them.
- **Removing.** `/forgetme`, or a member I see leave: every point about that person, made from their messages or naming them goes, in days, months and notes, and so does a mood that names them. **Don't write about me** in `/memories` does the same, and from then on I do not read their messages for it. Somebody who is not a member, such as a commenter from the linked channel, can still use it where a point is about them; it then removes the points about them or from their messages, not points that only name them. `/aiforget`, and a message a rule or an admin deletes: the points made from it. Admins delete a point or a day under **Show days**. The owner's **Delete everything**, or turning Daily memory off, deletes all of it.
- **Self-destruct.** While members' messages delete themselves, no days are written and no plan or memory lines are posted. Days written before stay.

## Shows up

- **Reaction commands.** 🤓 translates a message into the group's language. 🫡 sends you a private reminder of that message at the next 10:00 in the group's timezone that is at least six hours away, so start a private chat with me first. 🏆 from an admin archives the message at once.
- **Stickers and GIFs.** Admins add up to 10 stickers and GIFs per group. When a member answers me with a bare sticker or GIF, I may answer in kind, matched by mood, with a cooldown and a daily cap.
- **Rituals.** A morning line and a night line a day, at hours the admins choose in the group's timezone, only when the group has been talking. `/setritual` binds them to the current forum topic and `/unsetritual` frees them. No member's message goes into them. With Daily memory on, the mood of the day before colours them, and an admin can let the morning line pick up one point of an earlier day.
- **Weekly Facility Digest.** An optional weekly summary of the whole week, written from anonymized log lines picked from every day and, with Daily memory on, the points of those days, only when at least 20 messages were logged that week.
- **Holiday greetings.** Admins pick the group's country (Ukraine, Poland, Germany, Czechia, the UK, the US, Canada, France, Spain, Portugal or Brazil) under Rituals & Digest, **Holidays**, and I congratulate the group on its festive days: New Year at 00:00 in the group's timezone, the others at 09:00. The greeting is written by AI, so it needs Conversations, and names up to 6 recently active people by first name without tagging them. Days of mourning are skipped. With the Message log, Daily memory or group lore on, recent messages, memories fit to be said in front of everyone and the lore go to the provider for it. Private notes from `/memories` are never used, and `/forgetme` and **Don't write about me** are respected.
- **`/features`.** A card that lists, in the group's language, only the companion features that are on in this group.
- **Birthdays.** Opt-in, per group. `/birthday 14 March` saves only the month and the day, `/birthday` shows it and `/birthday remove` or the remove button deletes it. On the day I post one quiet greeting for everyone at the group's chosen hour, with no AI.
- **Milestones and welcome-backs.** Round member counts (50, 100, 250, 500, 1000, then 2,500, 5,000, 10,000, 25,000 and so on) get one line, and a regular who comes back after weeks of silence gets a quiet welcome. Neither uses AI.

## AI guardrails and who may use them

- **Who may talk to me.** The owner picks the audience of every AI door at once: everyone, admins and approved members, admins only, or the owner only. A second setting, directive trust, decides whose instructions I may follow: admins and the owner, or the owner only. Both are on the **Access & trust** page of **Conversations**, and a name, a note or a message in the chat cannot grant trust.
- **Lexical guard.** A deterministic guard with 12 categories checks what members and admins feed into prompts (notes, lore, topics, character cards) and what comes out. A reply that fails is retried silently once. Then only the blocked sentences are left out, and with nothing left I say so in one line. A chime-in that still fails is dropped. Planning text a model leaks is stripped, links become `[link removed]`, and a reply is capped at 1,200 characters.
- **No invented facts.** My prompt carries a fact sheet of my real commands and settings, so I do not claim features I do not have.
- **Failure is quiet.** A provider that fails, refuses or times out costs the group at most a short canned line, and a failure is told no more than once in 5 minutes. It never pauses moderation, and breakers per provider stop a failing one from being called again for a few minutes.
- **Usage.** Under **Access & trust** the owner sees the group's AI calls and tokens of the last 7 or 30 days, feature by feature. These are numbers only, kept for 90 days.

## Settings menu

`/settings` opens a button menu. Only the owner of the group can open it, unless the owner lets admins in on the Access page. A menu opened in the group answers only to the person who opened it. Every press checks again that the person is still allowed, and every change is the same change the matching command makes. The menu itself keeps no state; the exceptions are the short-lived private wait for a typed reply or backup file and one-time confirmation tokens in Redis.

Its pages: Protection (first, on a row of its own), Staff Group, Lockdown, Captcha, Antiflood, Defaults, Reasons, Warnings, Escalation, Locks, Welcome, Goodbye, Rules, Notes, Filters, Blacklist, Reactions, Messages, Requirements, Advanced, Copy settings, Backup, Deletion, Switches, Language, Timezone, Log channel, Anonymous admins, Conversations, Presence, Access (owner only) and Blocked sources (in a Staff Group only). Switches opens AI spam, and Requirements opens Newcomers. Conversations has an Access & trust page with Usage. Presence opens sub-pages for Personality, Speaking up, Days (the daily memory), Remembers, Lorebook, Knowledge (the documents), Gestures, Stickers and GIFs, Rituals & Digest, Holidays, Room & catch-up, Community & Birthdays and the Highlights Archive.

- Welcome, Goodbye, Rules and Messages take their text, media and buttons from a message you send to me in private. `/cancel` ends the wait.
- Protection, Blacklist, Filters, Notes, Reactions, Blocked sources, Messages, Defaults, Reasons, Escalation, Advanced, Copy settings, Backup, AI spam, Newcomers, Conversations and Presence (with all its sub-pages) work only in the private menu; a menu opened in the group shows a note instead.
- In a private chat with me, `/settings` lists the groups you manage.

## Content

Notes, filters and greetings are where I get to be friendly. Today's ration is tempe.

- Notes with `/get name` or `#name`, media included, optionally sent in private.
- Welcome and goodbye messages, with media, buttons and a switch that cleans up the previous one. Greet once welcomes each member only the first time they join.
- Rules with media, URL buttons and a custom button, pins with anti-channel-pin, automatic reactions, and a formatting guide for markdown, buttons and fillings.

## Several groups

- **Federations.** Shared ban lists across groups, with subscriptions to other federations (at most 5), federation admins, a federation log chat, and import and export of federation bans as CSV or JSON. A group's log channel says when a federation ban or unban took effect there, without naming the federation admin.
- **Connections.** Manage a group's settings from a private chat.
- **Log channel.** A channel of your own where I post what happens in the group, one post for each event, all in one layout: a hashtag, who did it and to whom, the reason and the details I know, the group, the time in the group's zone, a link to the message where there is one, and `#id` tags you can search by. `/setlog` links the channel.
- **What goes there.** Settings changes with the old and the new value. What admins do with my commands and by hand in Telegram: bans, mutes, rights, promotions. Joins, leaves and join requests; a captcha result is added to the join post. What my rules and the AI filter did. Reports and who closed them. Changes of the group itself: title, photo, pins, topics, video chats, boosts, the auto-delete timer, my own rights. Decisions on what the AI filter judged. Lockdown lifts and revoked invite links. Federation bans and unbans. Messages the locks removed. "I fixed it" and a pause of requirement punishments. New names and usernames. Edited messages with the old and the new text.
- **Categories.** Eight, turned on and off on the **Log channel** page of `/settings` or with `/log` and `/nolog`: Settings, Admin actions, Members, Automatic actions, Reports, Group, Names, Message texts. All are on for a new channel except Message texts.
- **What I remember for it.** With Names on, a member's last name and username, for 60 days after I last saw them. With Message texts on, each member's newest 100 messages, for at least 24 and at most 48 hours. Turning Names or Message texts off, or `/unsetlog`, deletes them at once. An edit of a message older than 47 hours is not reported. `/forgetme` and leaving delete both. Posts already in the channel stay. Both need Redis.
- **Limits.** What admins do is always posted. Events that happen by themselves are posted at most 10 a minute, and so are the actions of rules and the AI filter; the rest become one summary post. An anonymous admin is never named.
- **What cannot be seen.** Telegram does not tell bots about messages deleted by hand. Without admin rights I see no bans, mutes or promotions made by hand, and no boosts.
- **Reports.** `/report` or `@admin`, as a reply, posts one card for the message and counts the people who report it, at most 3 reports per member in 10 minutes. `/reports ping` sets how many must report before I mention the admins (1 to 5, default 1). The card's buttons mute for an hour, warn, kick, ban, delete the message or show the member's records, each for admins with that right. **Kick** and **Ban** also delete the message when that admin may. Reports are deleted 90 days after closing, or after being made if nobody closes them.
- **Disabling.** Commands can be disabled in each chat separately.

## Languages and backup

- 8 interface languages: Ukrainian (the default), English, Spanish, French, Hindi, Indonesian, Portuguese and Russian.
- `/export` writes a group's settings — custom event messages, Presence settings, lorebook entries and newcomer rules included — to a JSON file. `/import` and `/reset` work module by module, and the private **Backup** page in `/settings` runs the same three, asks for confirmation before an import or a reset, and never posts the backup file in a group. Old backups without custom messages import as before. Presence settings travel without the highlights archive target, the ritual topic and the added stickers and GIFs. Never part of a backup: lockdown, staff, deletion, member requirement, tuning, timezone, AI spam and forward blocklist settings, the moderation history and report cards, the owner's Access, Conversations and Daily memory switches, and what I remember (daily memories and group plans, member notes, lore, summaries, recalled messages, documents, follow-ups, reminders, birthdays, milestones and activity).

## Operations

- Webhook or long-polling mode, `/health`, Prometheus `/metrics` (with `METRICS_AUTH_TOKEN`) and optional OpenTelemetry tracing.
- Versioned SQL migrations with a checksum (`SHA-256`) per file, verified at startup.
- A Redis read-through cache with an in-process LRU layer in front, and logs as JSON with configured secrets redacted.
- Graceful shutdown inside a 60 second budget.
- A tool that measures the AI spam filter and my replies on test cases, started by hand with your own keys: [scripts/aieval](https://github.com/uasneppy/Xenobot-72/blob/main/scripts/aieval/README.md).
- A distroless Docker image, and release builds for Linux, macOS and Windows on amd64 and arm64.
