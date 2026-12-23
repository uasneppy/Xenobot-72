---
title: Blacklists Commands
description: Complete guide to Blacklists module commands and features
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

# 📦 Blacklists Commands

*User Commands:*
× /blacklists: Check all the blacklists in chat.

*Admin Commands:*
× /addblacklist `<words>`: Blacklists words in the current chat, separated by spaces; a phrase goes in quotes.
× /rmblacklist `<words>`: Removes words from current Blacklisted Words in Chat.
× /blaction `<mute/kick/ban/warn/none>`: Sets the action to be performed by bot when a blacklist word is detected.
× /blacklistaction: Same as above

*Owner Only:*
× /remallbl /rmallbl: Removes all the blacklisted words from chat

*Note:*
The Default mode for Blacklist is **warn**, which will delete the message and issue a warning to the user.

**Available Actions:**
The following actions can be set using `/blaction`:
- `none` - Just deletes the message without any further action
- `warn` - Deletes message and issues a warning to the user (default)
- `mute` - Deletes message and mutes the user
- `kick` - Deletes message and kicks the user (they can rejoin)
- `ban` - Deletes message and permanently bans the user

**Commands:**
- `/addblacklist &lt;words&gt;` - Blacklists words or phrases in quotes in the current chat
- `/rmblacklist &lt;words&gt;` - Removes words from current Blacklisted Words in Chat
- `/blaction &lt;mute/kick/ban/warn/none&gt;` - Sets the action to be performed by bot when a blacklist word is detected
- `/remallbl` / `/rmallbl` - Removes all the blacklisted words from chat (Owner Only)


## How a Word Matches

| Typed | Matches | Does not match |
|-------|---------|----------------|
| `bot` | "buy a BOT", "bot-channel" | "bottle", "robot" |
| `spam*` | "spam", "spammer" | "antispam" |
| `*bot` | "chatbot" | "bottle" |
| `*bot*` | "bottle", "chatbot", "robots" | "boat" |
| `"free money"` | "Free money!", also over a line break | "free your money", "carefree money" |

- Letter case never matters.
- A star at an edge opens that edge. A star inside a word is an ordinary character, and a
  word of stars alone is refused.
- A phrase is written in quotes: `"…"`, `“…”`, `„…“` or `«…»`. A space outside quotes
  separates two words. A phrase may go over several lines; a quote you forget to close
  holds the rest of its line.
- Letters, digits, `_` and an apostrophe between two letters make up a word, so `bot`
  does not match "bot2" or "my_bot". An edge that is not one of them needs no boundary:
  `$$$` matches "easy$$$money", and `@name` matches "write@name" but not "@names".
- Blank characters that only look like a space, such as the empty Braille pattern, count
  as spaces.
- A link is read like any text: `casino` matches `casino-bonus.com`, and only `*casino*`
  also matches `supercasino.com`.
- Scripts written without spaces between words (Chinese, Japanese, Thai, Lao, Khmer,
  Burmese) match anywhere.
- The same letters are one entry, whatever its stars. `/rmblacklist` takes a word with or
  without its stars, or as `/blacklists` shows it.

Words added before whole words existed, and those of an older backup, still match
anywhere and are listed as `*word*`. To make one a whole word, remove it and add it again.

## What Is Checked

- New and edited messages (up to 47 hours old), link targets, polls and text
  quoted from other chats.
- A blocked word in an album removes the whole album, and punishes once.
- **Catch disguised words**, on the Blacklist page of `/settings` in the bot's
  private chat, also counts a listed word written with look-alike letters or
  hidden characters. It is off by default.

## Module Aliases

> These are help-menu module names, not command aliases.

This module can be accessed using the following aliases:

- `blacklist`
- `unblacklist`

## Available Commands

| Command | Description | Disableable |
|---------|-------------|-------------|
| `/addblacklist` | Add a trigger to the blacklist | ❌ |
| `/blacklist` | Add a trigger to the blacklist | ❌ |
| `/blacklistaction` | Set action for blacklist triggers | ❌ |
| `/blacklists` | List all blacklisted triggers | ✅ |
| `/blaction` | Set action for blacklist triggers | ❌ |
| `/remallbl` | Remove all blacklist triggers | ❌ |
| `/rmallbl` | Alias of `/remallbl` | ❌ |
| `/rmblacklist` | Remove a trigger from the blacklist | ❌ |

## Usage Examples

### Basic Usage

```
/addblacklist spam* casino "free money"
/rmblacklist casino
/blacklistaction tmute 2h
```

For detailed command usage, refer to the commands table above.

## Required Permissions

- `/addblacklist`, `/blacklist` — Requires admin + **Restrict Members** permission (`CanUserRestrict`)
- `/rmblacklist` — Requires admin + **Restrict Members** permission (`CanUserRestrict`)
- `/blaction`, `/blacklistaction` — Requires admin + **Restrict Members** permission (`CanUserRestrict`)
- `/remallbl`, `/rmallbl` — Requires **chat owner** (creator)
- `/blacklists` — Available to all users (disableable)

**Bot must also be admin** with Restrict Members permission for add/remove/action commands.
