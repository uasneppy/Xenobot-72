---
title: Permission System
description: Complete reference of permission checking functions
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

# 🔐 Permission System

This page documents all permission checking functions in Xenobot-72.

## Overview

- **Total Functions**: 26
- **Location**: `xenobot/utils/chat_status/ (chat_status.go, access.go, permission_responder.go)`

## Function Summary

| Function | Returns | Description |
|----------|---------|-------------|
| `CanBotDelete` | `bool` | CanBotDelete checks if the bot has permission to delete m... |
| `CanBotPin` | `bool` | CanBotPin checks if the bot has permission to pin message... |
| `CanBotPromote` | `bool` | CanBotPromote checks if the bot has permission to promote... |
| `CanBotRestrict` | `bool` | CanBotRestrict checks if the bot has permission to restri... |
| `IsBotAdmin` | `bool` | IsBotAdmin checks if the bot has administrator privileges... |
| `IsChannelId` | `bool` | IsChannelId checks if an ID represents a Telegram channel... |
| `IsValidUserId` | `bool` | IsValidUserId checks if an ID represents a valid Telegram... |
| `IsApproved` | `bool` | IsApproved checks if a user is in the approved whitelist ... |
| `RequireBotAdmin` | `bool` | RequireBotAdmin ensures the bot has administrator privile... |
| `RequireGroup` | `bool` | RequireGroup ensures the command is being used in a group... |
| `RequirePrivate` | `bool` | RequirePrivate ensures the command is being used in a pri... |
| `RequireUserAdmin` | `bool` | RequireUserAdmin ensures a user has administrator privile... |
| `RequireUserOwner` | `bool` | RequireUserOwner ensures a user is the chat creator/owner... |
| `RequireUser` | `*gotgbot.User` | RequireUser extracts the effective user from the update context safely... |
| `CanInvite` | `bool` | CanInvite checks if the bot and user have permissions to ... |
| `CanUserChangeInfo` | `bool` | CanUserChangeInfo checks if a user has permission to chan... |
| `CanUserDelete` | `bool` | CanUserDelete checks if a user has permission to delete m... |
| `CanUserPin` | `bool` | CanUserPin checks if a user has permission to pin message... |
| `CanUserPromote` | `bool` | CanUserPromote checks if a user has permission to promote... |
| `CanUserRestrict` | `bool` | CanUserRestrict checks if a user has permission to restri... |
| `IsUserAdmin` | `bool` | IsUserAdmin checks if a user has administrator privileges... |
| `IsUserBanProtected` | `bool` | IsUserBanProtected checks if a user is protected from bei... |
| `IsUserInChat` | `bool` | IsUserInChat checks if a user is currently a member of th... |
| `GetEffectiveUser` | `*gotgbot.User` | GetEffectiveUser safely extracts the user from the context without nil panics... |
| `GetChat` | `*gotgbot.Chat` | GetChat safely retrieves a chat by ID with caching... |
| `CheckDisabledCmd` | `bool` | CheckDisabledCmd checks if a command is disabled in the c... |

## Functions by Category

### 🤖 Bot Permission Checks

#### `CanBotDelete`

```go
func CanBotDelete(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat) bool
```

CanBotDelete checks if the bot has permission to delete messages in the chat. Validates the bot's CanDeleteMessages permission.

**Parameters:**
- `b`
- `ctx`
- `chat`

#### `CanBotPin`

```go
func CanBotPin(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat) bool
```

CanBotPin checks if the bot has permission to pin messages in the chat. Validates the bot's CanPinMessages permission.

**Parameters:**
- `b`
- `ctx`
- `chat`

#### `CanBotPromote`

```go
func CanBotPromote(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat) bool
```

CanBotPromote checks if the bot has permission to promote/demote members in the chat. Validates the bot's CanPromoteMembers permission.

**Parameters:**
- `b`
- `ctx`
- `chat`

#### `CanBotRestrict`

```go
func CanBotRestrict(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat) bool
```

CanBotRestrict checks if the bot has permission to restrict members in the chat. Validates the bot's CanRestrictMembers permission.

**Parameters:**
- `b`
- `ctx`
- `chat`

#### `IsBotAdmin`

```go
func IsBotAdmin(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat) bool
```

IsBotAdmin checks if the bot has administrator privileges in the specified chat. Returns true for private chats (bot is always "admin" in private). For groups, verifies the bot's actual admin status.

**Parameters:**
- `b`
- `ctx`
- `chat`

### PermissionResponder

Located in `xenobot/utils/chat_status/permission_responder.go`.

Centralizes permission-failure messaging with support for callback-query answers and chat replies.

```go
// Create a responder
responder := chat_status.NewPermissionResponder(b, ctx)

// Respond with default message
responder.Respond()

// Respond with a reply to the original message
responder.WithReply()

// Respond with fallback if reply fails
responder.WithReplyFallback()
```

**Functions**:

| Function | Description |
|----------|-------------|
| `NewPermissionResponder()` | Creates a new responder instance |
| `Respond()` | Sends permission failure message |
| `WithReply()` | Sends as a reply to the original message |
| `WithReplyFallback()` | Sends as reply, falls back to regular message if reply fails |

### 🔢 ID Validation

#### `IsChannelId`

```go
func IsChannelId(id int64) bool
```

IsChannelId checks if an ID represents a Telegram channel. Channel IDs have the format -100XXXXXXXXXX (-100 prefix followed by 10+ digits).

**Parameters:**
- `id`

#### `IsValidUserId`

```go
func IsValidUserId(id int64) bool
```

IsValidUserId checks if an ID represents a valid Telegram user. User IDs are always positive (> 0). Channel IDs are negative with format -100XXXXXXXXXX (< -1000000000000). Regular chat/group IDs are negative but in a different range.

**Parameters:**
- `id`

### 📋 Other

#### `IsApproved`

```go
func IsApproved(b *gotgbot.Bot, chatID, userID int64) bool
```

IsApproved checks if a user is in the approved whitelist for a chat. Approved users are immune to anti-spam measures (antiflood, blacklists, locks, captcha). This is a simple delegation to the DB layer for consistent usage in watcher handlers.

**Parameters:**
- `b`
- `chatID`
- `userID`

### ✅ Requirement Checks

#### `RequireBotAdmin`

```go
func RequireBotAdmin(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat) bool
```

RequireBotAdmin ensures the bot has administrator privileges in the chat. Uses IsBotAdmin internally to perform the check.

**Parameters:**
- `b`
- `ctx`
- `chat`

#### `RequireGroup`

```go
func RequireGroup(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat) bool
```

RequireGroup ensures the command is being used in a group chat. Returns false for private chats.  nolint:dupl // RequirePrivate/RequireGroup have symmetric logic

**Parameters:**
- `b`
- `ctx`
- `chat`

#### `RequirePrivate`

```go
func RequirePrivate(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat) bool
```

RequirePrivate ensures the command is being used in a private chat. Returns false for group chats and supergroups.  nolint:dupl // RequirePrivate/RequireGroup have symmetric logic

**Parameters:**
- `b`
- `ctx`
- `chat`

#### `RequireUserAdmin`

```go
func RequireUserAdmin(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, userId int64) bool
```

RequireUserAdmin ensures a user has administrator privileges in the chat. Uses IsUserAdmin internally to perform the check.

**Parameters:**
- `b`
- `ctx`
- `chat`
- `userId`

#### `RequireUserOwner`

```go
func RequireUserOwner(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, userId int64) bool
```

RequireUserOwner ensures a user is the chat creator/owner. Checks for "creator" status specifically, not just administrator.

**Parameters:**
- `b`
- `ctx`
- `chat`
- `userId`

#### `RequireUser`

```go
func RequireUser(b *gotgbot.Bot, ctx *ext.Context) *gotgbot.User
```

RequireUser extracts the effective user from the update context. Returns nil for channel messages where `ctx.EffectiveSender` is nil. Always check the return value before accessing fields.

**Parameters:**
- `b`
- `ctx`

### 👮 User Permission Checks

#### `CanInvite`

```go
func CanInvite(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, msg *gotgbot.Message) bool
```

CanInvite checks if the bot and user have permissions to generate invite links. Returns true immediately if the chat has a public username. Validates both bot and user permissions for invite link generation.

**Parameters:**
- `b`
- `ctx`
- `chat`
- `msg`

#### `CanUserChangeInfo`

```go
func CanUserChangeInfo(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, userId int64) bool
```

CanUserChangeInfo checks if a user has permission to change chat information. Handles anonymous admins and validates the CanChangeInfo permission.

**Parameters:**
- `b`
- `ctx`
- `chat`
- `userId`

#### `CanUserDelete`

```go
func CanUserDelete(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, userId int64) bool
```

CanUserDelete checks if a user has permission to delete messages in the chat. Handles anonymous admins and validates the CanDeleteMessages permission.

**Parameters:**
- `b`
- `ctx`
- `chat`
- `userId`

#### `CanUserPin`

```go
func CanUserPin(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, userId int64) bool
```

CanUserPin checks if a user has permission to pin messages in the chat. Handles anonymous admins and validates the CanPinMessages permission.

**Parameters:**
- `b`
- `ctx`
- `chat`
- `userId`

#### `CanUserPromote`

```go
func CanUserPromote(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, userId int64) bool
```

CanUserPromote checks if a user has permission to promote/demote other members. Handles anonymous admins and validates the CanPromoteMembers permission.

**Parameters:**
- `b`
- `ctx`
- `chat`
- `userId`

#### `CanUserRestrict`

```go
func CanUserRestrict(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, userId int64) bool
```

CanUserRestrict checks if a user has permission to restrict other members. Handles anonymous admins and validates the CanRestrictMembers permission.

**Parameters:**
- `b`
- `ctx`
- `chat`
- `userId`

### 👤 User Status Checks

#### `IsUserAdmin`

```go
func IsUserAdmin(b *gotgbot.Bot, chatID, userId int64) bool
```

IsUserAdmin checks if a user has administrator privileges in a chat. Uses caching system to avoid repeated API calls and handles special Telegram admin accounts. Returns true if the user is an admin, creator, or special Telegram account.

**Parameters:**
- `b`
- `chatID`
- `userId`

#### `IsUserBanProtected`

```go
func IsUserBanProtected(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, userId int64) bool
```

IsUserBanProtected checks if a user is protected from being banned. Returns true for private chats, admins, and special Telegram accounts. Used to prevent banning of administrators and system accounts.

**Parameters:**
- `b`
- `ctx`
- `chat`
- `userId`

#### `IsUserInChat`

```go
func IsUserInChat(b *gotgbot.Bot, chat *gotgbot.Chat, userId int64) bool
```

IsUserInChat checks if a user is currently a member of the specified chat. Returns false for special Telegram accounts and users with "left" or "kicked" status.

**Parameters:**
- `b`
- `chat`
- `userId`

#### `GetEffectiveUser`

```go
func GetEffectiveUser(ctx *ext.Context) *gotgbot.User
```

GetEffectiveUser safely extracts the user from the context without nil panics. Returns nil for channel messages where `ctx.EffectiveSender` is nil. Use this instead of direct `ctx.EffectiveSender.User` access to avoid nil pointer dereferences.

**Parameters:**
- `ctx`

### 🔧 Utility Functions

#### `CheckDisabledCmd`

```go
func CheckDisabledCmd(bot *gotgbot.Bot, msg *gotgbot.Message, cmd string) bool
```

CheckDisabledCmd checks if a command is disabled in the chat and handles deletion if configured. Returns true if the command should be blocked, false if it should proceed. Skips checks for private chats and admin users. If command is disabled for non-admin users, optionally deletes the message based on chat settings.

**Parameters:**
- `bot`
- `msg`
- `cmd`

## Settings menu

`/settings` opens a button menu in the group or in private. Every press re-checks live, with `getChatMember`, that the
presser is the creator or an administrator of the group being configured; the cached admin list is never used. A menu
opened in the group answers only to the admin who opened it. Each control then needs the same right as the command it
mirrors, and a control the presser lacks the right for is still drawn and its press refused.

| Control | Right needed | Mirrors |
|---------|--------------|---------|
| Protection: open the page (private menu only) | Admin (and the owner gate below) | no command |
| Protection: Turn on the recommended set | Creator, or an admin who can restrict members, and the bot an admin who can restrict members (judged at the ask and again at the Yes) | no command |
| Captcha on/off | Admin, and the bot an admin | `/captcha` |
| Captcha mode, time limit and failure action | Admin | `/captchamode`, `/captchatime`, `/captchaaction` |
| Antiflood limit, action and delete switch | Admin, and the bot an admin | `/setflood`, `/setfloodmode`, `/delflood` |
| Warnings: limit and action at the limit | Admin, and the bot an admin | `/setwarnlimit`, `/setwarnmode` |
| Locks: each lock on or off | Admin, and the bot an admin | `/lock`, `/unlock` |
| Switches: Reports | Admin, and the bot an admin | `/reports` |
| Switches: AI spam filter | Admin | `/aispam` |
| Switches: Auto-approve joins | Creator, or an admin who can change info, and the bot an admin | `/autoapprove` |
| Language: the group's language | Admin | the language buttons of `/lang` |
| Log channel: each category on or off | Admin | `/log`, `/nolog` |
| Anonymous admins: the mode on or off | Creator, and the bot an admin; any admin may view, also while the bot is not an admin (looser than the command's view) | `/anonadmin` |
| Lockdown Lift, trigger switches and thresholds | Creator, or an admin who can restrict members | `/unlockdown`, `/autolockdown` |
| Staff Group link and unlink | Live creator of both groups | `/linkstaff`, `/unlinkstaff` |
| Blacklist: open the page, page through it, open the action screen (private menu only) | Admin (and the owner gate above) | no command |
| Blacklist: delete a word, Add words, set the action | Creator, or an admin who can restrict members, and the bot an admin who can restrict members (judged at the ask and again at the Yes; a typed reply is judged again at each step) | `/rmblacklist`, `/addblacklist`, `/blacklistaction` |
| Filters: open the page and page through it (private menu only) | Admin (and the owner gate above) | no command |
| Filters: delete a filter, Add (keyword, then reply) | Creator, or an admin who can change info | `/stop`, `/filter` |
| Notes: open the page and page through it (private menu only) | Admin (and the owner gate above) | no command |
| Notes: delete a note, Add (name, then content) | Creator, or an admin who can change info, and the bot an admin | `/clear`, `/save` |
| Welcome and Goodbye: Set text, media or buttons, Remove, Delete last | Creator, or an admin who can change info | `/setwelcome`, `/setgoodbye`, `/resetwelcome`, `/resetgoodbye`, `/cleanwelcome`, `/cleangoodbye` |
| Rules: Set and Remove of the text, the media and the buttons | Admin, and the bot an admin | `/setrules`, `/clearrules` |
| Media under text: Welcome and Goodbye | Creator, or an admin who can change info | no command |
| Media under text: Rules | Admin, and the bot an admin | no command |
| Greet once (Welcome) | Admin | no command; the on/off switch of `/welcome` |
| Welcome and Goodbye on/off switch, every Preview and Full preview, Cancel | Admin | `/welcome`, `/goodbye` |
| Member requirements: open the page and a rule screen (the profile photo, channel and AI spam-name rules included) | Admin (and the owner gate above) | no command |
| Member requirements: every punishment choice, the card's Yes, Check on join, Delete messages (the profile photo, channel and AI spam-name rules included) | Creator, or an admin who can restrict members | no command |
| Member requirements: a punishing value for the channel rule | The same, and the group must have a linked channel (a live check at the press) | no command |
| Member requirements: a punishing value for the AI spam-name rule | The same, and the bot's AI must be configured (`ENABLE_AISPAM` on and Anthropic or Featherless AI moderation configured; a check of the server, made after the right) | no command |
| Deletion: open the hub, a list and a row screen | Admin (and the owner gate above); the page does not exist in a Staff Group | no command |
| Deletion: every choice (Keep, Off, Delete now, a delay) | Creator, or an admin who can change info | `/cleanservice` (joined and left) |
| Member messages: open the section, a list and a row screen | Admin (and the owner gate above); the section does not exist in a Staff Group | no command |
| Member messages: every choice of Commands, Edited messages and Self-destruct (Off included) and the Self-destruct card's Yes | Creator, or an admin who can change info (judged again at the Yes) | no command |
| Member requirements: I fixed it | Only the held member; an administrator who presses it is refused and uses `/unmute`. An approved member is freed at the tap, once the live marker proves the mute is the requirements' own. A member held for a spam-like name frees themselves by renaming (the button judges the new name once) or by an admin's approval | no command |

### Typing a message into the editor

After Set the bot waits ten minutes for your next private message. That message is judged like a button press: a live
check that you are still the creator or an administrator of the group, the owner gate above, the right of the part from
the table, and a live look at the group. If you lost access in between, the wait ends and the bot says so; if the bot
cannot tell, it says the check failed and keeps waiting. Nothing is saved on a guess. `/cancel` in the bot's private chat
ends the wait.

The typed adds of the Blacklist, Filters and Notes pages are judged the same way at every step, with the right of the page from
the table. Filters and Notes take two messages (the keyword or name, then the reply or content): the first is kept in the wait
for at most its ten minutes, never logged, and the second is checked again against a fresh read, so a keyword or name another
admin stored in between is refused and nothing is overwritten.

### Who can open the menu

By default only the group's owner (its creator) can open the settings menu, whichever way they come in: the `/settings`
command in the group, the Open in private button and the buttons of a menu that is already open. An administrator who is
not the owner is told that only the owner can open it, and an open menu stops answering such an administrator at their
next press.

- The owner can let the group's administrators in from the menu's Access page, and take that back at any time. The
  switch is off until the owner turns it on.
- A group with no live owner (the owner's account was deleted) lets its administrators in, because nobody is left who
  could grant it.
- If the bot cannot tell whether the switch is on or whether the group has an owner, it refuses and says the check
  failed. It never lets someone in on a guess.
- The setting commands themselves (`/setrules`, `/setwelcome`, `/captchamode`, `/setflood` and the rest) are not
  affected. They work for administrators exactly as before.

## Special Telegram IDs

| ID | Description |
|----|-------------|
| `1087968824` | Anonymous Admin Bot (GroupAnonymousBot) |
| `777000` | Telegram System Account |
| `136817688` | SendAsChannel Bot (for users sending messages as channel) |

## Usage Example

```go
func (m moduleStruct) myCommand(b *gotgbot.Bot, ctx *ext.Context) error {
    chat := ctx.EffectiveChat
    user := ctx.EffectiveSender.User
    
    // Check if user is admin
    if !chat_status.RequireUserAdmin(b, ctx, chat, user.Id) {
        return ext.EndGroups
    }
    
    // Check if bot can restrict
    if !chat_status.CanBotRestrict(b, ctx, chat) {
        return ext.EndGroups
    }
    
    // Proceed with action...
    return ext.EndGroups
}
```

