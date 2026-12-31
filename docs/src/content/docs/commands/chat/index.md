---
title: Chat Commands
description: Complete guide to Chat module commands and features
---

# 📦 Chat Commands

**🗨 Conversations**

In a group whose owner turned conversations on, I answer members who talk to me. Briefly. I have no powers in conversation: a chat line from me bans, mutes or changes nothing.

**Commands for everyone**
- /ask `<text>` — asks me something. /xeno works too.
- /unrollshort `[<N|me|2h>] [pm]` — tells briefly who talked about what, from the message you reply to or over the last `N` messages, since your last message (`me`), or a window such as `2h`; add `pm` for private chat.
- /unrolllong `[<N|me|2h>] [pm]` — gives a detailed brief of the same stretch.
- /referendum `[<topic>]` — opens a short group poll on the topic, replied debate, or recent thread.
- /inspect — gives a deadpan inspection verdict on the replied message, photo, GIF, video, voice message (Google only), or sticker.
- /forgetme — deletes your notes, follow-ups and reminders in this group; moderation history is kept.
- /aiforget — removes the replied message from the log, transcript and topic summary and long-term recall (author or admin).
- /memories — shows, in a private chat, the notes I keep about you and lets you delete them.
- /remember `<fact>` — saves a fact about you to those notes.

**Admin commands**
- /reboot — breaks my reply loop: in this topic I forget what I said.
- /judge `[group|pm|staff]` — gives an AI opinion of who was at fault, from the message you reply to until now, with a score for each person. `group` posts it in the group, `pm` sends it to your private chat, `staff` to the Staff Group; with no word it goes where the owner chose in /settings.
- /modlog `<question>` — answers in private from 30 days of moderation records.

**Message log**
The owner turns it on in /settings in private. While it is on, I keep the newest 1000 messages of the group: texts, captions, a media tag such as [photo], each sender's first name and ID, and edits. Turning the log off deletes them. Older or earlier messages cannot be briefed. The AI gets the topic's last 16 messages for a follow-up, and up to 150 for a reply with room context on.

**Chime-ins**
With the message log and chime-ins on in /settings (Presence, Personality, Speaking up), I may add a short unprompted line or answer an 8-minute unanswered question, using configured frequency, tone and card. Recent messages go with first names only to the owner's AI provider.

**Notes**
I answer a message that mentions me, a reply to one of my conversation replies, and /ask; several messages in a row get one answer. I start no conversation, except a chime-in the admins allowed, and I never talk in a private chat. Only the group's owner can turn conversations on, in /settings in private.
What goes to the AI provider the owner chose: for a conversation, the message (with attached photo/sticker/file, GIF/video preview frame, or audio on Google), the message it replies to or a quote from another chat with its title, forwarded posts, the group's rules and its recent conversation with me; for a brief or a verdict, the stretch of messages; for /modlog, your question and those records (first names, actions, reasons). Always members' first names, the group's title and language, and the date and time. No IDs and no usernames.
A verdict is an AI opinion and decides nothing.
If the owner turns memories on in /settings, I keep up to 12 short notes per member, only in that group, from what a member tells me about themselves when talking to me or after one of my chime-ins; the admins may also let me note what members say in the room (in /settings). I use notes only when I answer that member. Notes are never used in briefs, verdicts or reactions, and no one else can read them. They go to the same provider. Turning memories or conversations off wipes everyone's notes.
Daily memory (/settings: Presence, Personality, Days; owner only): I keep a short memory of each day, with names; its writer gets the messages.
The owner sees the group's AI calls and tokens (kept 90 days): /settings → Conversations → Access & trust → Usage.

## Available Commands

| Command | Description | Disableable |
|---------|-------------|-------------|
| `/forgetme` | No description available | ✅ |
| `/inspect` | No description available | ✅ |
| `/judge` | No description available | ✅ |
| `/modlog` | for a conversation, the message (with attached photo/sticker/file, GIF/video preview frame, or audio on Google), the message it replies to or a quote from another chat with its title, forwarded posts, the group's rules and its recent conversation with me; for a brief or a verdict, the stretch of messages; for /modlog, your question and those records (first names, actions, reasons). Always members' first names, the group's title and language, and the date and time. No IDs and no usernames. | ✅ |
| `/referendum` | No description available | ✅ |
| `/remember` | No description available | ✅ |
| `/unrolllong` | No description available | ✅ |
| `/unrollshort` | No description available | ✅ |

## Usage Examples

### Basic Usage

```text
/forgetme
/inspect
/judge
```

For detailed command usage, refer to the commands table above.

## Required Permissions

Commands in this module are available to all users unless otherwise specified.

