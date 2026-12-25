---
title: Approvals Commands
description: Complete guide to Approvals module commands and features
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

# 📦 Approvals Commands

**👤 Approvals**

Grant trusted members immunity from automated anti-spam measures without making them admins.

**Admin Commands:**

- `/approve <reply/username/mention/userid> [reason]`
- `/unapprove <reply/username/mention/userid>`
- `/approval <reply/username/mention/userid>`
- `/approved`: List all approved users
- `/unapproveall`: Remove all approvals (creator only)

Approved users are exempt from: antiflood, blacklists, locks, and CAPTCHA.

**Newcomers:**

In `/settings` in the bot's private chat, open Requirements, then Newcomers. It can:

- delete links, forwards, media or mentions posted by people who have just joined;
- have the AI spam filter check only newcomers and risky messages (a link, a forward, a story, a quote from another chat, a contact or look-alike letters);
- remove the same message posted again and again;
- remove the reactions of a new account that only reacts.

Someone is new from joining, while a setting on this page that looks at newcomers was on (any but the same-message rule set to **Delete**), until 24 hours and 5 messages, or an admin's `/approve`; never longer than 30 days. The newcomer rules never affect people who were in the group before the first such setting was turned on. While one is on, everyone who has joined since and is still new is covered by every rule you turn on. For a new member the bot remembers the join time and a count of their messages, for up to two months; leaving the group deletes it.

A message a newcomer rule deletes still counts for the same-message rule: it can set it off, lead to the mute and count toward the Staff Group alert, but is not deleted or recorded a second time. The same-message rule covers everyone but admins, approved members, bots and posts sent anonymously or as a channel. **Delete and mute** also needs the bot's right to restrict members; without it the copies are only deleted.

Changing a rule needs the right to restrict members, and the bot needs the right to delete messages. The page is not there in a Staff Group.


## Module Aliases

This module can be accessed using the following aliases:

- `approval`
- `approve`
- `unapprove`

## Available Commands

| Command | Description | Disableable |
|---------|-------------|-------------|
| `/approval` | Show approval status or help for approvals | ❌ |
| `/approve` | Approve a user | ❌ |
| `/approved` | List all approved users | ❌ |
| `/unapprove` | Remove approval for a specified user | ❌ |
| `/unapproveall` | Remove all approvals (creator only) | ❌ |

## Usage Examples

### Basic Usage

```text
/approval
/approve
/approved
```

For detailed command usage, refer to the commands table above.

## Required Permissions

Commands in this module require administrator or admin-level permissions. `/approve` and `/unapprove` require the group owner or an admin who can restrict members.

