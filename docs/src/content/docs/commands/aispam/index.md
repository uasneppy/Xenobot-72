---
title: Aispam Commands
description: Complete guide to the Aispam module — the per-chat AI spam filter
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

# 🤖 Aispam Commands

The Aispam module is an opt-in, per-chat AI spam filter. When it is on, every
message in the chat is judged by TypeSafe's Jev decision model against the
chat's own title, description and rules, and messages the model is confident
are spam are deleted. With **AI only when risky** on (the Newcomers page of
`/settings`), it judges newcomers' messages, and other members' only when they
carry a link, a forward, a story, a quote from another chat, a contact or
look-alike letters of another alphabet;
`/aispam` says so while it is on.

It is the only module that deletes on a judgement rather than a rule, and it is
off in every chat until an admin turns it on.

## Commands

| Command | Description | Disableable |
|---------|-------------|-------------|
| `/aispam` | Show whether the filter is on, and what is sent to the model | ✅ |
| `/aispam on` | Turn the filter on for this chat | ✅ |
| `/aispam off` | Turn the filter off for this chat | ✅ |
| `/aispam practice` | Judge messages but delete nothing (needs a log channel) | ✅ |
| `/spam` | As a reply, delete a message as spam and remember its text; works without the AI filter | ✅ |
| `/exportspam` | Developer team, private chat: the labelled texts of all groups as `.jsonl` | ❌ |

`on`/`off` also accept `yes`/`no`. A bare `/aispam` reports status and lists the
data sent to the model. While the filter is on it also says when the bot cannot
delete messages, or that checks are paused because it could not.

## What Happens To A Flagged Message

Only one action exists: the message is deleted. No warning, no mute, no
restriction and no reply. A message deleted on the model's verdict is also copied to
the bot operator's own chat (`MESSAGE_DUMP`), as the operator's audit trail: the group's
title and ID, the sender's name and ID, the probability, category and model version, and
up to 1,000 characters each of the text and of a text it quoted from another chat. The copy
has no expiry, and neither `/forgetme` nor anything a group's admin can press removes it.
The AI spam page and `/help` say so too. A deleted picture, a text deleted because of a
`/spam` mark and practice are not copied.

## Correcting The Filter

The text of a deleted message, or in practice of one the filter would have deleted (at most 1,000 characters; for a
picture `[photo]` and its caption), is kept
for 7 days with its moderation record, so the group's admins can check the decision; `/forgetme` does not erase it
in that time. The log channel post shows it in a code block, so its links cannot be tapped,
followed by the targets of links hidden behind words. It also says what kind of spam the filter saw and how sure it was, in
words and never as a number: "scam, very sure". It has two buttons:

- **Not spam** marks the deletion as corrected and stops the filter from deleting that text again in this group. For
  90 days the **Same message** rule of the Newcomers page does not count that text either. Two
  buttons take its place: **Repost** posts "<name> wrote:" and the text once, in its topic (a picture cannot be
  reposted), and **Trust this member** does what `/approve` does, so no filter touches the member any more, until
  `/unapprove`. A channel has no Trust button.
- **Ban** bans the member for good. A button to
  [delete their last messages](/commands/bans/#after-a-ban-deleting-their-last-messages) in the group then appears.

A message that cannot be shown whole (or is under 20 characters) can still be marked as corrected, but the filter
does not remember its text and may delete it again; the answer says so. If it was deleted because of a `/spam` mark,
that mark is taken away. If the mark cannot be stored, or Telegram
refuses the ban, nothing changes and the button can be pressed again.

A verdict about a picture says nothing about its caption, so **Not spam** and **Right** on it remember no text and the
answer says so.

**Show the decisions**, on the AI spam page of `/settings` in the bot's private chat, lists the filter's decisions, the
newest first and five a page: deletions, practice, messages it was not sure about and deletions of a text an admin
marked. Each line says when, whose message, what the filter did, the kind of spam and how sure it was, the start of the
text (while it is kept) and what an admin answered. A number opens the message with its buttons; a deletion also has **Right**
there, which marks the text as spam. So a group without a log channel can check the filter, and undo a `/spam` mark with
**Not spam**. The list is for admins who can restrict members, checked at every press.

The `/history` page of a member also has **Not spam** for each deletion nobody has decided on. It first shows you what was
deleted; you confirm there. A button works only in the group's current log channel or in your private chat, and only for an
admin who can restrict members, checked at the press. The first press decides; the next admin is told who did.

`/spam`, sent as a reply by an admin who can restrict members, deletes the message (or its whole album), records it
and marks its text as spam, when the text has 20 characters or more. It works without the AI filter: the same text is then
deleted at once, without asking the model, also when the filter is off, not set up or paused after provider failures. This
holds for members and for channels that post as themselves, for new messages and for edits; admins, approved members and
bots are spared. The record and the log post say the rule was "text an admin marked as spam", with the same **Not spam**
button. In practice mode such a message is only reported. For a picture or other media the text is remembered only when
the caption has a link or an `@name`, or the message has a link button. When a text is not remembered, or could not be
saved, the message is only deleted and recorded, and the bot says so once in the group.

A mark is about **that text only** (at least 20 characters; upper and lower case, spacing and look-alike letters do
not count, links do). It never exempts or condemns a person, is kept 90 days, and a group holds at most 500. Marks
given before the bot began to read link buttons, contacts, stories and other such parts of a message do not match a message
that has one: mark it again.

A member can see with `/why`, in private, that messages of theirs were deleted by the filter or as a marked text: the date
and the rule, without the text or the kind of spam, and the advice to write to an admin. Deletions an admin corrected are
not listed. `/why` lists messages deleted for a blocked word or a blocked source, by the newcomer limits and by the
**Same message** rule too; those deleted by locks are not listed.

## Practice Mode

`/aispam practice`, or **Mode** on the AI spam page, judges messages and pictures as **On** would and changes
nothing in the group: no deletion, no notice, no strike against the member. Each message it would have deleted is posted
to the log channel as **Would have deleted**, with **Right** (the same text is then deleted at once when practice
ends) and **Not spam**. Practice needs a log channel with the automatic actions category on; if that goes away,
nothing is checked until it is back, and `/aispam` says so. Practice decisions are not in `/history`, `/why` or any
punishment count. They count toward automatic raid protection only when its own check would have looked at the
message, and they spend the provider budget as **On** does.

The AI spam page also shows the last 7 days: how many messages the filter found (deleted, or in practice would have
deleted; not those of a text an admin marked), and how many of them the admins called right (**Right** or **Ban**), called
wrong (**Not spam**) or have not answered yet.

## When The Filter Is Not Sure

A message the filter rates at 0.60 or higher, but under the bar that deletes it, stays in the group. When it comes from a
newcomer (joined in the last 24 hours, or still new by a setting on the Newcomers page) or carries a link, a forward, a
story, a quote from another chat, a contact or look-alike letters, it is posted to the log channel as **Not sure, left in
the group** with its text and two buttons:

- **Spam** marks the text as spam and deletes the message (its whole album); the deletion is recorded as the admin's. When
  the message cannot be deleted the answer says so. In a group that became a supergroup meanwhile the bot no longer knows
  which message it was: the text is marked and the answer says that nothing was deleted.
- **Fine** marks the text as not spam, so for 90 days it is not judged again, and the **Same message** rule of the
  Newcomers page does not count it either.

This works while the filter is on or in practice and a log channel has the automatic actions category on, at most 10
times a day per group and once per message. Without such a log channel nobody is asked, and the AI spam page says what to
link. A message another rule of the group removed meanwhile is not asked about. The
text of these messages is kept for 7 days, like that of a deleted one. They are not deletions: they are not in `/history`
or `/why`, not in the week's figures, and they never count toward raid protection.

## Help Improve The Spam Filter

A switch on the AI spam page, off by default, that only the group's creator can turn on or off. With it on, the
text of each decision (**Not spam**, **Right**, **Ban**, `/spam`, and **Spam** and **Fine** on a message the filter was not
sure about) is labelled good or spam and kept for 90 days, also when the message was never deleted,
and the bot's developer team can read it and export it with `/exportspam`. The exported copy carries no sender,
group or date (in the bot's database the text still belongs to the moderation record it was kept for), only the
language of the text, which the bot works out from its letters and, where they do not tell, from the group's language. `@names`,
user IDs and phone numbers are removed first: any 7 or more digits with no letter between them count as a phone
number, and a link keeps only its site (no path, query or fragment), with or without `http`. First names written inside a message and
email addresses are not removed. A text that was cut when stored is never kept as good, and a verdict about a picture labels no text. When a group
becomes a supergroup these texts are deleted, as the switch does not move with it. `/forgetme` does not erase
these texts. Turning the switch off deletes them at once.

## Abuse Alerts

**Abuse alerts**, under **What is checked** on the AI spam page, is off by default. It needs the filter on or in practice and a log channel
that takes automatic actions; turning it on without them is refused, and while they are missing nothing is asked.
With it on, the request the filter already makes also asks whether the message harasses (insults, humiliation,
hounding) or threatens (violence, exposure or other harm) a particular person. Swearing with no target, jokes among
friends, arguing, criticism and quoting or reporting somebody else's abuse do not count. No extra request is made.

When the model is at least 0.85 sure and the message is not deleted as spam (in practice mode both may be told), the
bot posts to the log channel: who wrote it, the kind and how sure in words, the text (kept 7 days), a link to the
message and to the message it replies to. What was said in a voice message is shown as a transcript. It deletes, punishes and says nothing itself. One alert per message or
album, at most one per member every 10 minutes and 10 per group a day; without Redis none. Alerts are never folded into the
per-minute summary of automatic posts.

The post has four buttons: **Delete message** (needs the right to delete messages), **Mute for 1 hour** (needs the
right to restrict members; never an admin or somebody already muted for longer), **Delete and mute** (needs both;
if only one of the two works, the post says which) and **Fine**. The first press decides
and the post says who pressed. A deletion or mute is recorded as that admin's action. None of it marks a text as spam
or good, and alerts are not in the spam figures, the decision list, `/history` or `/why`. Admins, approved members and
messages the filter skips are not checked.

## Edits, Quotes And Albums

An edited message is judged again when its text or caption changes, and with
**Delete spam pictures** on an edited picture is checked too. Media captions,
polls, rich messages, checklists and text quoted from another chat are judged. A spam verdict on an album item removes the
whole album.

## Spam Pictures

**Delete spam pictures**, under **What is checked** on the AI spam page of `/settings` in the bot's private
chat, is off by default and works only while the filter is on and the bot owner
has configured an image AI provider (see below). With it on, photos, image
files sent as documents, stickers, GIFs and videos (one preview frame), new or
edited, from members who joined in the last 24 hours, or who are still new by a
setting on the Newcomers page (up to 30 days), are sent to that provider
without names or the caption, and a picture it rates as spam at 0.90 or higher (or
the group's own image bar, when higher) is deleted. Every picture of
an album is checked until one is spam; the whole album is then deleted. `/aispam` says that pictures are sent while this is on.

## Voice Messages

**Check voice messages**, under **What is checked** on the AI spam page of `/settings` in the bot's private
chat, is off by default. It works only while the filter is on or in practice and the
bot owner has set `GEMINI_API_KEY`. It covers the same members as **Delete spam
pictures**, with the same exceptions: voice messages, audio files (also sent as
files) and round video messages of members who joined in the last 24 hours, or who
are still new by a setting on the Newcomers page.

Such a clip goes to Google to be written down (a round video at the lowest media
resolution), and the words, with the caption, then go to the AI spam filter's
provider and are judged like a text: the same confidence bars, marked texts,
corrections, practice, questions and log posts. The post and the decision's page
show the words marked `[transcript]`. A message removed for what was said cannot be
reposted, and its transcript is not used by **Help improve** or **Learn from
corrections**.

A clip over 60 seconds or 5 MiB, or whose length cannot be read, is not checked. So
are clips over the limits of 5 an hour per member, 30 per group and 200 for all
groups, while two other clips are being checked, or while Google keeps failing.
A caption is then judged alone, as before. A transcript is kept for an hour so the
same file is written down once, and as long as a decision's text otherwise; it never
enters the message log, recall or the daily memory, and it is not copied to the bot
owner's private log.

## The AI Spam Notice

By default a deletion posts nothing in the group. The group owner can turn on
the AI spam notice on the Messages page of `/settings` in the bot's private
chat. With it on, a deletion posts one short notice naming the member, in the
deleted message's topic and never as a reply, or the group's own text when one
is set there. The notice never shows the probability, the category, the provider
or the model.

The notice is rate-limited: at most one per member every 5 minutes, and at most
3 per group a minute. Every spam message is still deleted whatever happens to the
notice; without Redis, or when Telegram's rate limit is near, no notice is
posted. The notice is removed by the group's "Bot messages" timer for automatic
punishments, and its private copy to the member, when the group turns it on, is
limited the same way.

## Thresholds

| The model reads the message as | Minimum probability to delete |
|-------------------------------|------------------------------|
| English | 0.80 |
| Anything else, including too short or mixed to tell | 0.90 |

Jev is English-first, so only a message it reads as English takes the lower bar.
The message's own language decides, not the chat's configured language: an
English chat still receives posts written in other languages, and those are held
to the higher bar. If the language answer is missing or unreadable, the higher
bar applies.

## What Is Skipped

These messages are never sent to the model:

- Anything from an admin or an approved user.
- Members still solving a captcha challenge.
- This bot's own commands: a bare `/command`, or `/command@thisbot`. A slash
  message aimed at another bot is judged like any other text.
- Messages with no text, rich message, checklist, caption, poll or quote from another chat (pictures are
  the separate switch above), and messages
  from bots, channels, anonymous admins or linked channels.

## What The Model Receives

For each checked message:

- The chat's title, description, rules and language.
- The sender's profile: days since the bot first saw them, messages in the last
  hour, warn count.
- The message text or caption (for a poll, its question, options, description
  and quiz explanation; for a rich message or a checklist, its words), the domains it links to, those
  behind its buttons included, and whether it is a forward or a reply to somebody. Of a text over 4,096
  characters (longer than one Telegram message) the first and the last 2,048 are sent, with a mark between
  them.
- Whether some words are written with look-alike letters of another alphabet or hidden characters. It is
  sent only for a message that has them; ordinary signs (`nº 5`), the joiners of Hindi and Persian and
  abbreviations with a Cyrillic ending do not count.
- If the message quotes another chat: the quoted text, the links in it and that
  chat's title.
- The sender's few most recent messages in this chat, and how many messages they
  posted in the last hour.
- For a reply, the text or caption of the message replied to in the same group (500 characters at most), as
  context: it is not judged. No name, ID or username goes with it. A reply to one of the bot's own messages,
  to another chat, or to a message that was taken back with `/aiforget` or `/forgetme` or removed by a filter
  sends none, and neither does one the bot cannot check (no Redis).
- With **Learn from corrections** on (the AI spam page of `/settings`, off by default), up to 3 messages this
  group's admins called fine and 3 they called spam, cut to 300 characters, with user IDs, @names and phone
  numbers removed. Only texts the bot still keeps are used (7 days, 90 with Help improve), never a picture
  verdict or a text whose member used `/forgetme`. Off sends none.

The sender window is kept in Redis for one hour, keyed per chat and user, and
expires on its own. About a message that stays the filter stores nothing else, apart
from a 48-hour hash of what was judged, the text for 7 days when the filter was not
sure or was in practice, and what an admin marks. A message joins the
window even when the check that follows it fails, and losing Redis costs the
window rather than the check: the message is still judged, with no history.

No names, usernames, user IDs, or phone numbers are sent, and nothing from other
chats beyond what a message itself quotes. `/aispam` prints a shorter form of
this list in the chat.

## AI Spam And Raid Protection

Automatic raid protection has an AI burst trigger (see `/autolockdown`). It is
separate from the opt-in filter above, and the two work together:

- **Deleted messages feed the trigger.** Every message `/aispam` deletes also
  counts as one AI spam verdict for the group's automatic AI spam trigger,
  whoever sent it. A message the filter keeps never counts.
- **The AI never locks a group on its own.** A lockdown starts only when at
  least 5 spam verdicts (the group's threshold, 3 to 500) from at least 3
  different accounts arrive within 120 seconds. One verdict never does. The
  lockdown is the same one `/lockdown` starts, and nothing is deleted, banned or
  restricted by the count itself.
- **Raid protection also checks new members' posts, with or without `/aispam`.**
  For members who joined the group in the last 24 hours, a text with a link, a
  forwarded text, or a text they just repeated is checked with TypeSafe. The check
  sends much less than the list above: the chat's title and language, the
  sender's days since the bot first saw them and a messages-last-hour number
  (always 1 here), and the text with the domains it links to and whether it is a
  forward. It never sends the chat's description or rules, the sender's warn
  count, whether the message is a reply, or any earlier message. When `/aispam` is on and will judge the text itself, the raid check
  sends nothing, so a message is never judged twice. These checks only report a
  verdict: they delete nothing.
- **Images go to the configured vision AI.** When the bot owner has configured
  Anthropic (`ANTHROPIC_API_KEY`) or Featherless AI (`FEATHERLESS_API_KEY` +
  `FEATHERLESS_MODEL`, optionally selected via `AI_MODERATION_PROVIDER`),
  a new member's suspicious photo, image document, GIF, sticker or video is judged
  by that provider. Only the image itself (for a GIF or video, Telegram's preview picture)
  and a fixed instruction are sent: no caption, name, username, user ID or chat
  information. A verdict counts only at 0.85 or higher, and the checks are
  limited to 20 per member, 150 per group and 500 for all groups per hour. Groups
  I have known for less than a week share at most half of that total.
- **Nothing is sent without the keys.** Without a configured moderation provider
  no image leaves the server. Without `TYPESAFE_API_KEY` no text is sent for the raid
  checks. With `ENABLE_AISPAM` off nothing is sent at all, no text, no image and no name. Without Redis the trigger does nothing.
- **Names are a separate check.** The AI spam-name rule of the Member requirements page (`/settings`) uses the same
  moderation provider and the same switch, but it is not part of the raid trigger or of `/aispam`: when an owner sets that rule,
  only a member's first name, last name and username are sent to the configured provider, never messages.
- **The owner's account terms apply.** Every image or name check sends that data to
  the configured provider under the terms of the owner's API account, so the owner decides
  before turning the checks on.

An admin can turn the trigger off for a group with `/autolockdown ai off`, or
change its threshold with `/autolockdown ai <N>`. This does not change what
`/aispam` itself deletes.

## Failure Behaviour

The filter fails open: a timeout, rate limit, server error or unparseable
answer produces no verdict and no action. `429` and `5xx` get exactly one retry,
honouring `Retry-After`. After five consecutive failures in a chat, checks for
that chat pause for five minutes; the stored setting is untouched, so protection
resumes on its own, and texts marked with `/spam` are recognised meanwhile.

The admins hear of an outage once, however many pauses it has: in the log channel
(automatic actions category), with one more post when a check works again. Without
such a log channel the group gets a notice at most once in 24 hours, which says that new
messages are not checked until the provider answers again; nothing tells it when that happens.
Practice mode says nothing in the group.

A key the provider refuses (401 or 402, or an error that names the key or the bill:
expired or unpaid) pauses the text checks of every group for five minutes at a time
and sends the bot owner (`OWNER_ID`) one private message, once until a check has
worked again. Any other 403 can be about one message, so it counts as a failure of
that group alone; when such failures pause a group, the bot owner is told once until
a check of that group has worked, and at most once a day.

Without the right to delete messages the filter can do nothing. `/aispam`, `/aispam on` and the AI spam page say so. When Telegram
refuses a deletion for that reason, the group is told once in 24 hours (in its log channel, else its owner in private, else
the group), and the filter no longer sends its messages to the provider until the bot has the right again; it looks at most
every 10 minutes. The raid check of new members' links, forwards and repeated texts (above) goes on: it deletes nothing. Practice mode deletes nothing and goes on.

Checks have hourly limits, so that nobody can run up the bot owner's bill: 120
plain messages and 120 risky ones (a link, a forward and the like) per member in
a group, 2000 per group, 12000 in all, and a few edits of one message. Groups I
have known for less than a week share at most half of the total. A message over a
limit stays unchecked, and when the group's limit is reached I say so in its log
channel, at most once a day.

Checks run on a bounded worker queue. When the queue is full — a raid, or a
provider brownout — checks are shed rather than queued unbounded. A shed check
means "not checked", and antiflood still owns floods.

## Required Permissions

| Command | Permissions |
|---------|-------------|
| `/aispam` | Admin only — requires `IsUserAdmin` |
| `/aispam on`, `/aispam off`, `/aispam practice` | Admin with the right to restrict members |
| `/spam`, the correction buttons and the list of decisions | Admin with the right to restrict members, checked live |

Enabling is refused, with a message explaining why, when the bot operator has
not configured an API key or has switched the filter off globally — an admin is
never left believing their chat is protected when it is not.

## Operator Setup

| Variable | Meaning |
|----------|---------|
| `TYPESAFE_API_KEY` | TypeSafe API key used for every check. One credential for the whole bot; chats cannot bring their own. Empty disables the feature. |
| `AISPAM_MODEL` | TypeSafe model version used for every check. Default `jev-latest`; `scripts/aieval` measures what a version catches and loses at each cutoff. |
| `ENABLE_AISPAM` | Global kill switch for every AI check, `/aispam`, the raid checks (text and images) and the AI spam-name rule of the Member requirements page. Default `true`; `/aispam` still stays off in chats that never enabled it, and the name rule stays off until an owner sets it to a punishment. Set to `false`, nothing goes to TypeSafe, Anthropic or Featherless AI even with the keys set. |
| `ANTHROPIC_API_KEY` | Anthropic key for the raid protection's image checks and the AI spam-name rule (and Anthropic conversations). Every check sends that image or member's names to Anthropic under the terms of the owner's API account. |
| `FEATHERLESS_API_KEY` | Featherless AI key for raid image checks and the AI spam-name rule (requires explicit `FEATHERLESS_MODEL`), and for Featherless AI conversations (requires explicit `CHAT_FEATHERLESS_MODEL`). |
| `FEATHERLESS_MODEL` | Explicit Featherless AI Hugging Face `owner/model` ID for raid image checks and the AI spam-name rule (no default; pick a vision-capable model for images). |
| `AI_MODERATION_PROVIDER` | Optional selector for AI moderation (`anthropic`, `featherless`, or empty for auto: Anthropic when configured, else Featherless AI). |

The key is registered with `logredact`, so it never appears in logs.
