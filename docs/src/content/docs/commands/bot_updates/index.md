---
title: Bot Updates
description: Bot event handling and anonymous admin verification
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

# 🤖 Bot Updates

This module handles bot lifecycle events and anonymous admin verification. It has no user-facing commands — all functionality is automatic or triggered by other modules.

## What This Module Does

### Bot Group Join Handling

When the bot is added to a group or channel:

1. **Non-supergroup groups**: The bot sends a message asking the group to be converted to a supergroup, then leaves.
2. **Channels**: The bot leaves immediately (channels are not supported).
3. **Supergroups**: The bot says, in this order, that it is not an admin yet (when that is so), that it is online, and what protects the group: only the watch for raids until an admin turns on more, or, in a group with earlier settings, how many of the seven protections are on. The **Open in private** button leads an admin to the Protection page of the settings menu; for anyone else it opens nothing.

This handler runs at **group -1** (before all other handlers) to ensure the bot is in a valid chat before any other processing occurs.

### Admin Cache Auto-Update

When a chat member's admin status changes, this module automatically invalidates and reloads the admin cache for that chat. This ensures permission checks always use fresh data.

### Lost Rights

When somebody takes away the bot's admin role, its right to delete messages or its right to restrict members, the bot says so once and names what stops working, fully or in part. Only features that are switched on in that group are named: captcha, antiflood, blocked words, the Staff Group's blocked sources, locks, the AI spam filter, the newcomer rules, repeated messages, the member requirements, the rules of the Deletion page and the automatic lockdown. The warn limit is not named, because it is on in every group. If none of them needs the right, nothing is sent. In a basic group (not a supergroup) only the admin role counts, because the bot cannot restrict anyone there.

The message goes to the first place that takes it:

1. the group's log channel, if the `automated` category is on;
2. the group's owner, in private, if they have started the bot;
3. the group itself.

When the right is back, one line says so in the same way. A group linked to a Staff Group already gets a notice there about a lost admin role or restrict right, so only the right to delete messages is reported here. A bot that left or was removed sends nothing.

### Anonymous Admin Verification

When an anonymous admin (GroupAnonymousBot) sends a command, the bot cannot directly identify the real user. This module provides a verification flow:

1. Bot detects anonymous sender and stores the original message in cache (20s TTL)
2. Bot sends a "Verify Admin" button to the chat
3. Clicking admin is verified against the actual admin list
4. If verified, the original command is executed with the real user's context
5. If the button expires (20s), the command is silently dropped

**Supported commands for anonymous admin verification:**

- Admin: `/promote`, `/demote`, `/title`
- Bans: `/ban`, `/dban`, `/sban`, `/tban`, `/unban`, `/restrict`, `/unrestrict`
- Mutes: `/mute`, `/smute`, `/dmute`, `/tmute`, `/unmute`
- Pins: `/pin`, `/unpin`, `/permapin`, `/unpinall`
- Purges: `/purge`, `/del`
- Warns: `/warn`, `/swarn`, `/dwarn`

## Module Aliases

> These are help-menu module names, not command aliases.

This module can be accessed using the following aliases:

- `botupdates`

## Available Commands

This module has no user-facing commands. All functionality is automatic or triggered via callback buttons during anonymous admin verification.

## Technical Notes

**Handler Registration:**

| Handler | Type | Group | Filter | Return |
|---------|------|-------|--------|--------|
| `botJoinedGroup` | `MyChatMember` | -1 | Bot joined chat | `EndGroups` (leaves non-supergroups) |
| `adminCacheAutoUpdate` | `ChatMember` | 0 | Admin status change | `ContinueGroups` |
| `verifyAnonymousAdmin` | `CallbackQuery` | 0 | `anon_admin` prefix | `EndGroups` |

**Security Notes:**
- Anonymous admin callbacks are verified against the live admin list, not just the cache
- Callback data uses the versioned callback codec (`anon_admin|v1|...`) with legacy fallback support
- Cached anonymous admin messages expire after 20 seconds to prevent stale executions

## Related Pages

- [Admin Commands](/commands/admin/) - Commands that support anonymous admin verification
- [Handler Group Precedence](/architecture/handler-groups) - Where this module fits in the handler pipeline
- [Anonymous Admin](/architecture/anonymous-admin) - Deep dive into anonymous admin handling
