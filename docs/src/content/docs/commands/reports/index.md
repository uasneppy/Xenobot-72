---
title: Reports Commands
description: Complete guide to Reports module commands and features
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

# 📦 Reports Commands

We're all busy people who don't have time to monitor our groups 24/7. But how do you react if someone in your group is spamming?

× /report `<reason>`: reply to a message to report it to admins.
- @admin: same as /report but not a command.

*Admins Only:*
× /reports `<on/off/yes/no/true/false>`: change report setting, or view current status.
- If done in PM, toggles your status.
- If in a group, toggles that group's status.
× /reports `ping <1-5>`: how many different people must report a message before the admins are mentioned (1 by default). Also on the Switches page of `/settings`.
× /reports `block` (via reply only): Block a user from using /report or @admin.
× /reports `unblock` (via reply only): Unblock a user from using /report or @admin.
× /reports `showblocklist`: Check all the blocked users who cannot use /report or @admin.

To report a user, simply reply to his message with @admin or /report; Xenobot-72 will then reply with a message stating that admins have been notified.
You MUST reply to a message to report a user; you can't just use @admin to tag admins for no reason!

*NOTE:* Neither of these will get triggered if used by admins.

**How It Works:**

**Reporting a Message:**
1. **Reply to the offending message** with `/report` or mention `@admin`
2. The bot posts one report card with action buttons for quick moderation
3. The admins who have reports enabled are mentioned once: on the card, or, with `/reports ping` above 1, in a reply to it when that many different people have reported

**Admin Action Buttons:** see [The report card](#the-report-card).

**Personal vs Group Settings:**
- **In PM:** `/reports on/off` toggles whether YOU receive report notifications
- **In Group:** `/reports on/off` toggles whether reporting is enabled for that group


## Module Aliases

> These are help-menu module names, not command aliases.

This module can be accessed using the following aliases:

- `report`
- `reporting`

## Available Commands

| Command | Description | Disableable |
|---------|-------------|-------------|
| `/report` | Report a user to chat admins | ✅ |
| `/reports` | Toggle reporting in the group | ❌ |

## Usage Examples

### Basic Usage

```
/report
/reports
```

For detailed command usage, refer to the commands table above.

## Required Permissions

In a group, `/reports on|off|ping|block|unblock` require the group owner or an admin who can restrict members; a status view needs an admin.

**Who Can Report?**
✅ Regular users
❌ Admins (no need to report to themselves)
❌ Blocked users
❌ Anonymous channels / Telegram system accounts

**Who Can Be Reported?**
✅ Regular users
❌ The bot itself
❌ Admins (protected from reports)
❌ Anonymous channels / Telegram system accounts

## The report card

The first report of a message posts one card. More reports of the same message add to the card's count instead of
posting another. With `/reports ping` at 1 (the default) the card mentions the admins; above 1, they are mentioned
once, in a reply to the card, when that many different people have reported. A member can report 3 times in 10
minutes; a report over that is not passed on (a `/report` command over the limit is deleted, a message with `@admin`
stays).

| Button | What it does | Who can press it |
|--------|--------------|------------------|
| ➡ Message | Opens the reported message | Anyone |
| 🔇 Mute 1h | Like `/tmute 1h`; closes the card | Admins who can restrict members |
| ⚠️ Warn | Like `/warn`; the card stays open | Admins who can restrict members |
| Kick, Ban | Kicks or bans the reported member, then deletes the reported message; closes the card | Admins who can restrict members |
| Delete Message | Deletes the reported message; the card stays open | Admins who can delete messages |
| 📜 History | The member's warns, mutes, kicks and bans of 90 days, shown only to the one who pressed | Admins |
| Mark Resolved | Closes the card without doing anything | Admins |

**Kick** and **Ban** delete the message, with its album, only when the admin and the bot may delete messages. If that fails,
the kick or ban stands. After **Ban** the closed card keeps one button,
[Delete their last messages](/commands/bans/#after-a-ban-deleting-their-last-messages), for admins who can delete messages.

A card says what was done and by whom. An anonymous admin is not named. Reports are deleted 90 days after they are
closed, or 90 days after they were made if nobody closes them.
