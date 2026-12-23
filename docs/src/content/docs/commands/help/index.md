---
title: Help Commands
description: Complete guide to Help module commands and features
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

# 📦 Help Commands

The main entry point and navigation system for Xenobot-72.
### Navigation Commands:
- `/start`: Show the welcome message with navigation menu.
- `/help`: Show help menu with module list; use /help <module> for details.
- `/about`: Show bot information and version.
- `/donate`: Show whether this bot accepts donations.

**Navigation System:**
The Help module provides the bot's main entry points and navigation. When a user sends `/start` in a private chat, the bot displays a welcome message with an inline keyboard for navigating to different modules.

The `/help` command shows a module list. Clicking a module button displays that module's commands and usage information. When `/help` is used in a group chat, the bot redirects the user to a private message for detailed help to avoid cluttering the group.

`/about` shows bot information and the version, while `/donate` says whether the bot accepts donations.


## Available Commands

| Command | Description | Disableable |
|---------|-------------|-------------|
| `/about` | Show bot information and version. | ❌ |
| `/donate` | Show whether this bot accepts donations. | ❌ |
| `/help` | Show help menu with module list; use /help <module> for details. | ❌ |
| `/start` | Show the welcome message with navigation menu. | ❌ |

## Usage Examples

### Basic Usage

```
/about
/donate
/help
```

For detailed command usage, refer to the commands table above.

## Required Permissions

Commands in this module are available to all users.

## Configuration Wizard

Accessible from the `/about` keyboard via the **Configuration** button
(`configuration` callback prefix), the wizard walks new users through
setting up Xenobot-72 in three steps:

1. **Step 1** — Add Xenobot-72 to a group (deep-link button + "Done").
2. **Step 2** — Promote Xenobot-72 to admin with recommended permissions
   (instructions + "Done").
3. **Step 3** — Turn on the protection: a button opens the list of the groups
   you manage, and a group opens on the settings menu with Protection first.
   "Continue" leads to the Help module.

The wizard is PM-only and uses your own language.

## Deep-Link Support in `/start`

When `/start` is used with a parameter in private chat, the bot resolves it
as a deep link:

| Prefix | Example | Behavior |
|--------|---------|----------|
| `help_` | `start=help_admin` | Opens help for a specific module |
| `connect_` | `start=connect_-1001234` | Connects user to that group in PM |
| `settings_` | `start=settings_-1001234` | Opens the group's settings menu, for those who may open it |
| `protect_` | `start=protect_-1001234` | The same, on the Protection page |
| `rules_` | `start=rules_-1001234` | Shows the group's rules |
| `notes_` | `start=notes_-1001234` | Lists all notes in the group (admin-only notes hidden from non-admins) |
| `note_` | `start=note_-1001234_welcome` | Shows a specific note (respects admin-only flag) |
