---
title: Handler Group Precedence
description: Which message watchers fire first and how propagation works in Xenobot-72.
---

# Handler Group Precedence

gotgbot dispatches incoming updates to handlers in ascending group number order. Lower group numbers fire first. Within the same group, handlers fire in registration order. A handler returning `ext.EndGroups` stops all further group processing for that update. `ext.ContinueGroups` allows downstream groups to continue firing.

This page documents every registered message watcher with its exact handler group number, verified from source code.

## Precedence Table

| Group | Module | Handler | Filter | Return on Match | Notes |
|-------|--------|---------|--------|-----------------|-------|
| -11 | LogEvents | the handlers in `logWatchers` | joins, leaves, join requests, member and bot status changes, group service messages, boosts, members' messages and edits | `ContinueGroups` (always) | The log channel watchers. They change nothing, make no Telegram call in the handler and post in the background. They see each update before any handler that may end it |
| -10 | Captcha | `handlePendingCaptchaMessage` | nil (all messages) | `EndGroups` | Intercepts messages from users with pending captcha; stores and deletes message |
| -9 | Staff | `forwardBlockWatcher` | a message with a forward origin (`msg.ForwardOrigin != nil`), new messages only | `ContinueGroups` (always, through a named result preset to it) | The Staff Group forward blocklist watcher, the only handler of the group. A message a member forwards from a listed channel (or from a group whose anonymous administrator posted it) into a group linked to the Staff Group is deleted, and the list's one action (delete only, warn, mute, kick or ban) is applied to the member once per album. It acts only in the group where the forward was posted, and only after a live recheck that the link's maker still owns both groups. Admins, approved users, anonymous admins, every `sender_chat` sender, automatic forwards, bots and unknown cases are exempt. It never ends an update |
| -8 | MemberDeletion | `memberEditedHandler`, `memberSelfDestructWatch` | an edited message (a raw handler, `ctx.EditedMessage != nil`) and `message.All` with no setter (new messages of real users) | `ContinueGroups` (always, through a named result preset to it) | The member message rules. The edit handler deletes a member's message edited later than the chat's grace after it was sent; the self-destruct watcher only offers a member's message to a bounded batcher, which queues it at its date plus the chosen delay. Neither ends an update. Admins, approved users, anonymous admins, bots and unknown cases are exempt, and a failed lookup keeps the message. Both rules start off |
| -7 | Lockdown | `lockdownOnJoinMember`, `lockdownOnJoinMessage`, `lockdownOnKicked`, `lockdownOnJoinRequest` | ChatMember (joined or kicked), `new_chat_members` service message, join request | `EndGroups` when a confirmed lockdown handled the update, `ContinueGroups` otherwise | The lockdown join guard. Records each join in the 10-minute tracker and counts it for the join surge trigger first, then reads the lockdown fresh; during a lockdown it records the joiner and ends the update so no welcome or captcha follows |
| -5 | ServiceDeletion | `serviceDeleteWatcher` | `serviceDeleteFilter` (a deletable service message type) with `SetAllowBot` | `ContinueGroups` (always, through a named result preset to it) | The service message deletion watcher, the only handler of the group. For a group or supergroup (never a Staff Group) it deletes a deletable service message now or queues it at its date plus the group's stored delay; for "member joined" and "member left" it acts only on a join or leave a bot caused, because the human ones are handled by `cleanService` in group 0 after join processing. It never ends an update |
| -4 | Lockdown | `raidFloodWatcher` | `message.All` | `ContinueGroups` (always) | The raid flood counter. Counts messages and media for the flood trigger, never deletes anything, and lets aispam, antiflood, locks and blacklists still see every message |
| -1 | BotUpdates | `botJoinedGroup` | MyChatMember (bot joined) | `EndGroups` | Early interceptor for bot group joins; leaves non-supergroups |
| -1 | Users | `logUsers` | `message.All` | `ContinueGroups` | Logs user activity; never blocks propagation |
| 0 | All modules | Commands, callbacks | Various | varies | Default group; standard command handlers |
| 1 | Settings | `settingsInput` | private messages only | `ContinueGroups` for anyone with no wait and no marker; `EndGroups` once consumed | The settings editor's typed-reply door: takes the owner's next private message after Set as the welcome, goodbye or rules part. Commands (group 0) are judged first, and a command is never taken as content |
| 2 | Lockdown | `raidAIWatcher` | `message.All` | `ContinueGroups` (always) | The raid AI candidate watcher. Hands a new member's suspicious text, photo, GIF, sticker or video to the raid AI pool; never sends anything to AI itself, never deletes, never waits |
| 3 | AISpam | `checkAISpam` | `message.All` | `ContinueGroups` (always) | Opt-in AI spam filter; enqueues a check and never blocks propagation |
| 4 | Antiflood | `checkFlood` | `message.All` | `EndGroups` on flood, `ContinueGroups` otherwise | Flood control; skips anon admins and media groups |
| 5 | Locks | `permHandler` | `message.All`, new and edited messages | `EndGroups` on violation | Permission-based locks (can_send_messages, etc.) |
| 6 | Locks | `restHandler` | `message.All`, new and edited messages | `EndGroups` on violation | Restriction-based locks (stickers, animations, etc.) |
| 7 | Blacklists | `blacklistWatcher` | non-command, non-media-group | `ContinueGroups` (always) | Checks words against blacklist; action taken but processing continues |
| 8 | Reports | (handler) | `message.All` | varies | Report tracking |
| 8 | Reactions | `checkReactions` | `message.All` | `EndGroups` | Checks message reactions against configured patterns; takes action (mute/ban) on violation |
| 9 | Filters | `filtersWatcher` | non-command, non-media-group | `ContinueGroups` (always) | Matches filter patterns; sends configured response but does not block |
| 10 | Pins | (handler) | `message.All` | `EndGroups` | Anti-channel-pin watcher |
| 13 | Chat | `chatWatcher` | `message.All` with no setter (new messages of real users) | `ContinueGroups` (always, through a named result preset to it) | The conversation watcher, the only handler of the group and the last group. It reacts only to a message addressed to the bot (a mention of the bot, or a reply to a message the conversation feature sent) by an ordinary member, in a group whose owner turned conversations on. It hands one job to the conversation pool and never sends or calls a provider itself. It ignores slash texts and ends no update |

## Propagation Behavior

:::caution[Critical propagation rules]
Understanding these rules is essential for debugging why a message did or did not trigger a particular watcher.

- **Captcha is first (group -10).** Any message from a user with a pending captcha is stored for moderator review and deleted. The message never reaches the raid flood counter, antiflood, blacklists, or filters.
- **Member message deletion adds a handler group and a dispatcher wrapper (group -8, commands).** The edit handler and the self-destruct watcher share group -8, after the captcha hold and before the lockdown join guard, and both always return `ContinueGroups`, so no other group changes behaviour. Deleting a member's command is not a handler group: `modules.CommandDeletionProcessor` wraps the tracing processor in the dispatcher, and after every handler group has run it deletes a command the bot itself registered (every command is built by `helpers.NewBotCommand`, which records its name), so the answer is always sent first. Another bot's command and an unknown word are never deleted.
- **The forward blocklist watcher never blocks (group -9).** It runs after the captcha hold and before the member deletion handlers, reads the Staff Group's list through the group's own link, and always returns `ContinueGroups`: the raid flood counter, the users tracker and the blacklist watcher still see the message, so a forward that a blacklist word also matches can be acted on by both. It starts no goroutine and writes nothing to Redis. A forward from a user or a hidden user carries no chat and can never match, and a message posted as a channel or as the group (`sender_chat`) is exempt.
- **The lockdown guard intercepts joins (group -7).** It counts every supergroup join for the join surge trigger, then, while a lockdown is active, records the joiner and ends the update, so welcome messages and captcha challenges never run for that join. With no lockdown it returns `ContinueGroups` and the join continues as usual. The old raid mode handler at group -5 is gone; the group now hosts the service message deletion watcher, which is not a join handler and never ends an update.
- **The raid flood counter never blocks (group -4).** It always returns `ContinueGroups` and deletes nothing. When a flood trigger fires it starts a lockdown, and the lockdown's muting stops the flood.
- **The raid AI candidate watcher never blocks (group 2).** It runs after the commands (group 0), so a command the bot handled has already ended the update and is never judged. It always returns `ContinueGroups`, applies a cheap rule to a new member's message (a link, a forward, or a repeat of one of their last texts; for media, any photo, image file, GIF, sticker or video) and puts the candidate on the raid AI pool's queue. The pool, not the watcher, calls TypeSafe (text) or the configured vision AI — Anthropic Claude or Featherless AI (images) — and only when the matching provider is configured. The watcher never deletes, restricts, bans or posts.
- **AI never decides alone.** A spam verdict, whether from the raid AI pool or from a message `/aispam` deleted, only adds one item to the AI burst count. Only the rule of at least N verdicts (the group's `ai_threshold`, default 5) from at least 3 different accounts within 120 seconds starts a lockdown, through the same start path as `/lockdown`. One verdict never does.
- **The conversation watcher is last (group 13).** It runs after aispam, antiflood, locks and blacklists. Those can delete a message and still pass it on (the blacklist always does), so the watcher can see a message that is already gone; the reply is therefore sent as a reply that Telegram refuses when its target is deleted, and the bot then stays silent. Group 13 handles no command, ignores slash texts and ends no update, so the late raid flood counter at group 12 still counts every slash text no command took.
- **Blacklists and Filters use ContinueGroups.** Both take their configured action (warn, mute, ban for blacklists; send reply for filters) but do not block downstream watchers. A message matching a blacklist word still gets checked by filters.
:::

## Interaction Examples

### Scenario 1: User with pending captcha sends a message

1. **Captcha (group -10)** intercepts the message, stores it in the pending queue, and deletes it from the chat.
2. Returns `EndGroups`. Nothing else fires.
3. After successful verification, the stored messages are deleted and the bot sends a type/count summary; their contents are not replayed.

### Scenario 2: User sends a flood of messages

1. Captcha (group -10) passes through (no pending captcha).
2. The raid flood counter (group -4) counts the message towards the flood trigger and continues. If enough of a burst comes from newly joined members, it starts a lockdown, but it does not touch this message.
3. Users (group -1) logs activity, continues.
4. Commands (group 0) fire normally for earlier messages.
5. The raid AI candidate watcher (group 2) looks at the message if the sender is a new member, queues it if it is suspicious and continues.
6. **Antiflood (group 4)** triggers after the flood threshold is reached, returns `EndGroups`.
7. Locks, blacklists, filters, and pins are all skipped for that message.

### Scenario 3: Message matches both a blacklist word and a filter

1. Captcha (group -10) passes through.
2. The raid flood counter (group -4) counts the message and continues.
3. Users (group -1) logs activity, continues.
4. Commands (group 0) — not a command, passes.
5. The raid AI candidate watcher (group 2) — sender is not a new member or the text is not suspicious, continues.
6. Antiflood (group 4) — not flooding, continues.
7. **Locks (groups 5-6)** check permissions. Message passes (no lock violation).
8. **Blacklists (group 7)** matches the word, takes configured action (e.g., warn user), returns `ContinueGroups`.
9. Reports (group 8) tracks the message.
10. **Filters (group 9)** matches the filter pattern, sends the configured response, returns `ContinueGroups`.
11. Pins (group 10) checks for anti-channel-pin conditions.

Both the blacklist action and the filter response are triggered for the same message.

## Related Pages

- [Request Flow](/architecture/request-flow) — Full update processing pipeline
- [Module Pattern](/architecture/module-pattern) — How modules register handlers
