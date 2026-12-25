---
title: Logchannels Commands
description: Complete guide to Logchannels module commands and features
---

# 📜 Logchannels Commands

**🧾 Log channel**

Everything that happens in the group, written to a channel of your own. Every facility keeps records.

**How to set it up**
- Add me to a channel as an admin.
- In that channel, send /setlog.
- Forward that message to the group.

**Admin commands**
- /unsetlog — removes the log channel.
- /logchannel — shows the current log channel.
- /logcategories — lists the categories.
- /log `<category>` — turns a category on.
- /nolog `<category>` — turns a category off.
To change anything with /setlog, /unsetlog, /log, /nolog, you must be the group owner or an admin who can change group info.

**Categories**
- `settings` — every settings change
- `admin` — what admins do to members and with commands
- `user` — members: joins, leaves, join requests, captcha, /kickme
- `automated` — what the rules and AI did
- `reports` — reports and what came of them
- `chat` — the group itself: title, photo, pins, topics, video chats, boosts, timer, my rights
- `names` — members' new names and usernames; while this is on I remember them for 60 days, and delete them on /forgetme or when the member leaves
- `messages` — edited messages (old and new text) and the text of messages the locks delete; off until you turn it on, keeps texts for 48 hours

## Available Commands

| Command | Description | Disableable |
|---------|-------------|-------------|
| `/log` | No description available | ❌ |
| `/logcategories` | No description available | ❌ |
| `/logchannel` | No description available | ❌ |
| `/nolog` | No description available | ❌ |
| `/setlog` | No description available | ❌ |
| `/unsetlog` | No description available | ❌ |

## Usage Examples

### Basic Usage

```text
/log
/logcategories
/logchannel
```

For detailed command usage, refer to the commands table above.

## Required Permissions

Most commands in this module require **admin permissions** in the group.

**Bot Permissions Required:**

- Delete messages
- Ban users
- Restrict users
- Pin messages (if applicable)

