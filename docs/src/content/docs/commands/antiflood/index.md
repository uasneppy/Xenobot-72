---
title: Antiflood Commands
description: Complete guide to Antiflood module commands and features
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

# 🌊 Antiflood Commands

You know how sometimes, people join, send 100 messages, and ruin your chat? With antiflood, that happens no more!

Antiflood acts on anyone who sends too many messages too fast. One person's messages are counted in two ways, both under the one limit `N` you set:

- more than `N` messages in a row, all of them within a minute;
- more than `2 × N` messages within 20 seconds, whoever else is writing in between.

So with `/setflood 5` a member is stopped at the sixth message in a row within a minute, or at the eleventh within 20 seconds in a busy chat. Someone who tells a long story one message at a time is left alone. An album counts as one message, admins, approved members and the linked channel are never counted, and one burst is punished once.

The actions are ban, kick and mute, and a ban or a mute with a duration.

*Admin commands*:
× /flood: Get the current antiflood settings.
× /setflood `<number/off/no>`: Set the limit. Valid range is **3-100**. Set to '0', 'off', 'no', or 'false' to disable.
× /setfloodmode `<action type>`: Choose which action to take on a user who has been flooding. Options: ban/kick/mute, or tban/tmute with a duration from 1m to 366d (`/setfloodmode tmute 30m`)
× /delflood `<yes/no/on/off>`: If you want bot to delete messages flooded by user.

## Module Aliases

> These are help-menu module names, not command aliases.

This module can be accessed using the following aliases:

- `flood`

## Available Commands

| Command | Description | Disableable |
|---------|-------------|-------------|
| `/delflood` | Toggle deletion of flood messages | ❌ |
| `/flood` | Show current flood settings | ✅ |
| `/setflood` | Set the message limit | ❌ |
| `/setfloodmode` | Set action taken on flood detection | ❌ |

## Usage Examples

### Basic Usage

```
/delflood
/flood
/setflood
```

For detailed command usage, refer to the commands table above.

## Required Permissions

Most commands in this module require **admin permissions** in the group.

**Bot Permissions Required:**

- Delete messages
- Ban users (for kick/ban actions)
- Restrict users (for mute action)

**Command Permissions:**
- `/setflood`, `/setfloodmode`, `/delflood` — Require the group owner or an admin who can restrict members
- `/flood` — Available to all users (disableable)

**Defaults:**
- If you turn antiflood on without ever choosing an action, a flooder is muted for **1 hour**. A choice you made earlier stays
- The plain `mute` lasts until an admin lifts it; `tmute` ends by itself
- Message deletion on flood (`/delflood`) defaults to **off**

## Technical Notes

**Default Behavior**
Antiflood is **disabled by default**. You must explicitly enable it using `/setflood &lt;number&gt;`.
