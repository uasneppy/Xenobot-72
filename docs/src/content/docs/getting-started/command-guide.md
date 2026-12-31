---
title: Command guide
description: "Every command with its aliases, who may use it and what it does"
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

Every command I answer to is here, aliases included. `<user>` means a reply, `@username`, a mention or a numeric user ID. Before a command grants a role, punishes or restores by `@username`, I ask Telegram that the account still has that name, and refuse if it does not or I cannot tell. Times use `m`, `h`, `d` or `w`, for example `30m`, `6h`, `2d`, up to 366 days. Send `/help <module>` in a chat for the full text of a module.

Rights are checked on every use. Each table says who may run a command.

## Moderation

<details>
<summary><b>Bans</b>: <code>/ban</code> <code>/tban</code> <code>/kick</code> <code>/restrict</code> …</summary>

Notice. Both the admin and I must hold the right to restrict members. I check each time. The silent and delete variants also need the right to delete messages, for the admin and for me. After `/ban`, `/tban` or `/dban` a button deletes the user's last messages in this group: at most 50, from the last 47 hours. In a Staff Group the same commands act in every linked group, as described under Staff Group below.

| Command | What it does |
| --- | --- |
| `/ban <user> [reason]` | Ban a user |
| `/sban <user>` | Ban silently and delete your command |
| `/dban` | Ban the author of the replied-to message and delete that message |
| `/tban <user> <time>` | Ban for a set time |
| `/unban <user>` | Lift a ban |
| `/unbanall` | Group creator only: unban every user I know in the chat, after confirmation. Once in 10 minutes; in a very large group I stop at 5000 users and go on from there the next time |
| `/kick <user>` · `/skick <user>` · `/dkick` | Kick (the user can rejoin), kick silently, or kick and delete the replied-to message |
| `/kickme` · `/banme` | Remove yourself from the chat. Any member can use them, and I must be able to restrict |
| `/restrict` · `/unrestrict` | Choose ban, kick or mute (or unban, unmute) from an inline keyboard |

</details>

<details>
<summary><b>Mutes</b>: <code>/mute</code> <code>/tmute</code> <code>/unmute</code> …</summary>

Notice. Same rights as for bans.

| Command | What it does |
| --- | --- |
| `/mute <user>` | Mute a user |
| `/smute <user>` | Mute silently and delete your command |
| `/dmute` | Mute the author of the replied-to message and delete that message |
| `/tmute <user> <time>` | Mute for a set time |
| `/unmute <user>` | Unmute |

</details>

<details>
<summary><b>Warns</b>: <code>/warn</code> <code>/warns</code> <code>/setwarnlimit</code> …</summary>

Notice. I keep the count. Issuing a warning needs the right to restrict members, for the admin and for me. `/setwarnlimit`, `/setwarnmode`, `/resetwarns` and `/rmwarn` need an admin who can restrict members too. The other commands need an admin. I must be an admin for all of them, except where the row says otherwise.

| Command | What it does |
| --- | --- |
| `/warn <user> [reason]` · `/swarn` · `/dwarn` | Warn; warn silently and delete your command; warn and delete the replied-to message |
| `/warns <user>` | Show a user's warnings. Any member can ask |
| `/rmwarn` (`/unwarn`) | Remove a user's latest warning |
| `/resetwarns` (`/resetwarn`) | Reset a user's warnings to 0 |
| `/resetallwarns` | Delete every warning in the chat. Group creator only, with a confirmation button |
| `/warnings` | Show the chat's warn settings |
| `/setwarnlimit <n>` | Number of warnings before the action (1 to 100, default 3) |
| `/setwarnmode <ban/kick/mute/tban/tmute> [time]` | Action taken at the limit (default mute); `tban` and `tmute` take a duration |

</details>

<details>
<summary><b>Purges</b>: <code>/purge</code> <code>/del</code> …</summary>

Cleaning procedure. The admin and I both need the right to delete messages.

| Command | What it does |
| --- | --- |
| `/purge` | Delete every message from the replied-to one up to now, at most 1000 |
| `/del` | Delete the replied-to message |
| `/purgefrom` · `/purgeto` | Mark a start message, then within 30 seconds purge up to an end message, at most 1000 |

In a group with forum topics only `/del` works: Telegram does not tell which topic a message number belongs to.

</details>

<details>
<summary><b>Admin</b>: <code>/promote</code> <code>/demote</code> <code>/title</code> …</summary>

Supervisor access is granted by procedure.

| Command | What it does |
| --- | --- |
| `/adminlist` | List the chat's admins. Anyone can ask, but I must be an admin of the chat |
| `/promote <user>` · `/demote <user>` | Promote or demote a user. The admin and I both need the right to promote |
| `/title <user> <custom title>` | Set a custom admin title (same rights as promote) |
| `/setgtitle` (`/setgrouptitle`) | Change the group title |
| `/setgpic` (`/setgrouppic`) | Reply to a photo to make it the group picture |
| `/setgdesc` (`/setgroupdesc`, `/setdescription`) | Change the group description. These three need the right to change group info, for the admin and for me |
| `/invitelink` | Get the chat's invite link. In a public group anyone can ask; in any other the admin and I need the right to invite users |
| `/admincache` | Refresh the cached admin list (admins) |
| `/clearadmincache` | Clear the cached admin list (admins) |
| `/anonadmin <on/off>` | With no argument, show the AnonAdmin mode (anyone). Only the group creator changes it, and I must be an admin |

</details>

<details>
<summary><b>Approvals</b>: <code>/approve</code> <code>/approved</code> …</summary>

Approved members skip captcha, antiflood, blacklists, the forward blocklist, locks, the AI spam filter, the newcomer, repeat and reaction rules and the member requirements. I keep the list. These are admin commands; `/approve` and `/unapprove` need the right to restrict members.

| Command | What it does |
| --- | --- |
| `/approve <user> [reason]` · `/unapprove <user>` | Approve or unapprove a user |
| `/approval <user>` | Check a user's approval status |
| `/approved` | List approved users |
| `/unapproveall` | Remove every approval. Group creator only |

</details>

## Protection

<details>
<summary><b>Antiflood</b>: <code>/setflood</code> <code>/setfloodmode</code> …</summary>

Flood control. I count the messages so that you do not have to. Changing anything needs an admin who can restrict members, and I must be an admin too.

| Command | What it does |
| --- | --- |
| `/flood` | Show the current antiflood settings (anyone) |
| `/setflood <number/off/no>` | Limit (3 to 100): act on more than this many messages in a row within a minute, or more than twice as many within 20 seconds. `0`, `off` or `no` disables it |
| `/setfloodmode <ban/kick/mute/tban/tmute> [time]` | Action for flooders; `tban` and `tmute` take a duration |
| `/delflood` (`/clearflood`) `<yes/no/on/off>` | Also delete the flooded messages |

</details>

<details>
<summary><b>Lockdown</b>: <code>/lockdown</code> <code>/unlockdown</code> <code>/autolockdown</code> …</summary>

Notice. Authority is checked live with Telegram for the person who sent the command, never from the admin cache. Lockdowns need a supergroup. For what a lockdown does and how automatic detection works, see Lockdown and automatic raid detection under Features.

| Command | What it does |
| --- | --- |
| `/lockdown [reason]` | Lock the group at once. Needs the live creator or an admin who can restrict members, and I must be an admin who can restrict members |
| `/unlockdown` | Lift the lockdown and restore the permissions exactly. Same checks as `/lockdown` |
| `/lockdownstatus` | Show whether the group is locked, since when, by whom and why. Any live creator or admin |
| `/autolockdown [joins\|flood\|ai] [N\|on\|off]` | Show or change the automatic triggers. A number from 3 to 500 sets that threshold and turns the trigger on. Any admin can look. Only the creator or an admin who can restrict members can change |
| `/autoantiraid N\|off` | Alias for the join surge part of `/autolockdown`, with the same checks |

</details>

<details>
<summary><b>Captcha</b>: <code>/captcha</code> <code>/captchamode</code> …</summary>

New members stay muted until they solve the challenge. These are admin commands; changing a setting needs the right to restrict members. Math and text need no setup. Turnstile is described in Getting started.

| Command | What it does |
| --- | --- |
| `/captcha <on/off>` | Turn captcha verification on or off. The admin and I must both be admins |
| `/captchamode <math/text/turnstile>` | Challenge type (default math). `turnstile` is refused unless the web captcha is configured, Redis answers and I am an admin with the right to restrict members |
| `/captchatime <1-10>` | Timeout in minutes (default 2) |
| `/captchaaction <kick/ban/mute>` | Action on failure or timeout (default kick) |
| `/captchamaxattempts <1-10>` | Maximum attempts (default 3). I must be an admin |
| `/captchapending <user>` · `/captchaclear <user>` | View or clear the messages held from a user with a pending captcha |

</details>

<details>
<summary><b>AI spam filter</b>: <code>/aispam</code> <code>/spam</code></summary>

The filter is opt-in per chat. These are the commands. The rest is under Features.

| Command | What it does |
| --- | --- |
| `/aispam` | Show whether the filter is on and what is sent to the model (admins) |
| `/aispam <on/off/practice>` | Turn the filter on or off for this chat, or try it out: `practice` deletes nothing and posts what it would have deleted to the log channel (an admin who can restrict members) |
| `/spam` | Reply to a message: delete it as spam and, when its text has at least 20 characters, remember the text for 90 days, so that it is deleted at once when it comes back, also when the filter is off. The words under a picture or video are remembered only with a link or an @name in them. In `practice` the same text is only reported. The live creator or an admin who can restrict members |

</details>

<details>
<summary><b>Blacklists</b>: <code>/addblacklist</code> <code>/blaction</code> …</summary>

Words I remove on sight. You decide which. A word of one character is refused unless it is a symbol, because it would match almost every message, and so is a word of nothing but accent marks and invisible characters.

A word matches as a whole word, in any letter case: `bot` matches "buy a bot", not "bottle". A star opens an end: `spam*` also matches "spammer", and `*spam*` matches anywhere. A phrase goes in quotes: `/addblacklist "free money"`. Words from before this rule still match anywhere and are listed as `*word*`; to change one, remove it and add it again.

| Command | What it does |
| --- | --- |
| `/blacklists` (`/blocklists`) | List the blacklisted words (anyone) |
| `/addblacklist` (`/blacklist`, `/addblocklist`, `/blocklist`) `<words>` | Add words. The admin and I both need the right to restrict members |
| `/rmblacklist` (`/rmblocklist`, `/unblacklist`) `<words>` | Remove words (same rights) |
| `/blaction` (`/blacklistaction`) `<mute/kick/ban/tmute/tban/warn/none> [time]` | Action on a match. `none` only deletes the message; `tmute` and `tban` take a duration (same rights) |
| `/remallbl` (`/rmallbl`, `/rmblocklistall`, `/rmallblocklist`) | Remove every blacklisted word. Group creator only |

</details>

<details>
<summary><b>Locks</b>: <code>/lock</code> <code>/unlock</code> …</summary>

Locks delete a kind of message. Admins and approved members are never affected. `/lock` and `/unlock` need an admin who can restrict members, and I must be an admin too.

| Command | What it does |
| --- | --- |
| `/lock <types…>` · `/unlock <types…>` | Lock or unlock content types |
| `/locks` | Show the active locks (anyone) |
| `/locktypes` | List every lock type (anyone) |

Lock types: `all`, `messages`, `media`, `other`, `previews`, `comments`, `sticker`, `audio`, `voice`, `document`, `video`, `videonote`, `contact`, `photo`, `gif`, `url`, `bots`, `forward`, `game`, `location`, `rtl`, `anonchannel`, `programs`.
See [lock types](https://github.com/uasneppy/Xenobot-72/blob/main/docs/src/content/docs/api-reference/lock-types.md).

</details>

## Staff Group

<details>
<summary><b>Staff Group and forward blocklist</b>: <code>/setstaff</code> <code>/linkstaff</code> <code>/staff</code> <code>/addfwdblock</code> …</summary>

Notice. Cross-group commands are checked per group. The behaviour is described under Staff Group in Features.

| Command | What it does |
| --- | --- |
| `/setstaff` | Make this group your Staff Group. Group creator only, sent as yourself and not anonymously |
| `/unsetstaff` | Remove Staff status, unlink every group and delete the forward blocklist. Group creator only |
| `/linkstaff [ID]` | Link this group to your Staff Group. Add the Staff Group's chat ID when you own more than one. You must be the creator of both groups |
| `/unlinkstaff` | Unlink this group. You must be the creator of both groups |
| `/staff` | In the Staff Group: its chat ID, linked groups with Unlink buttons, Recent actions, and a lock line for a group in lockdown. In any other chat I stay silent |
| `/ban` · `/tban` · `/mute` · `/tmute` · `/kick` · `/unban` · `/unmute` | In the Staff Group these act in every linked group, after a confirmation card |
| `/addfwdblock <ID or @username>` · `/rmfwdblock <ID>` | Add or remove a blocked forward source, a channel or a group. The Staff Group's live creator only |
| `/fwdblocklist` | Show the list. Any admin of the Staff Group |
| `/fwdblockaction [none\|warn\|mute\|kick\|ban]` | Show or set the list's one action (default none, which only deletes). Any admin of the Staff Group can show it. Only the creator can set it |

</details>

## Content

<details>
<summary><b>Notes</b>: <code>/save</code> <code>/get</code> <code>#note</code> …</summary>

Notes. I remember so that the group does not have to. A chat holds at most 500 notes. A message that starts with `#` is read as `/get`.

| Command | What it does |
| --- | --- |
| `/get <name>` · `#name` | Get a note (anyone) |
| `/save` (`/addnote`) `<name> <text>` | Save a note. Reply to a message to save it, media included. Needs the right to change group info |
| `/clear` (`/rmnote`) `<name>` | Delete a note (same right) |
| `/notes` (`/saved`) | List the notes (anyone) |
| `/clearall` | Delete every note in the chat. Group creator only, with a confirmation button |
| `/privnote` (`/privatenotes`) `<yes/no/on/off>` | Send notes in a private chat through a button (an admin who can change group info) |

</details>

<details>
<summary><b>Filters</b>: <code>/filter</code> <code>/stop</code> …</summary>

Filters. When a trigger appears, I answer. A chat holds at most 150 filters.

| Command | What it does |
| --- | --- |
| `/filter` (`/addfilter`) `<trigger> <reply>` | Reply automatically when someone says the trigger. Quote multi-word triggers. Reply to a file to save it. Needs the right to change group info |
| `/filters` | List the filters (anyone) |
| `/stop` (`/rmfilter`, `/removefilter`) `<trigger>` | Remove a filter (same right) |
| `/stopall` | Remove every filter. Group creator only, with a confirmation |

</details>

<details>
<summary><b>Greetings</b>: <code>/welcome</code> <code>/setwelcome</code> <code>/cleanservice</code> …</summary>

Greetings. I welcome new members and say goodbye to the ones who leave. These are admin commands, and the settings menu offers the same changes. All but `/welcome` and `/goodbye` need the right to change group info.

| Command | What it does |
| --- | --- |
| `/welcome` · `/goodbye` `<yes/no/on/off>` | Turn the welcome or goodbye message on or off (an admin who can change group info) |
| `/setwelcome` · `/setgoodbye` | Set the text, or reply to a message |
| `/resetwelcome` · `/resetgoodbye` | Back to the default |
| `/cleanwelcome` · `/cleangoodbye` `<yes/no/on/off>` | Delete the previous welcome or goodbye message |
| `/cleanservice <yes/no/on/off>` | Delete "x joined the group" service messages |
| `/autoapprove <yes/no/on/off>` | Approve join requests automatically |

</details>

<details>
<summary><b>Rules</b>: <code>/rules</code> <code>/setrules</code> …</summary>

Regulations. Every facility has them. The rules can carry one media item and URL buttons, set from the settings menu in private. These are admin commands, except `/rules`; changing anything needs the right to change group info.

| Command | What it does |
| --- | --- |
| `/rules` | Show the chat rules (anyone) |
| `/setrules <text>` | Set the rules |
| `/resetrules` (`/clearrules`) | Clear the rules |
| `/privaterules <yes/no/on/off>` | Send the rules in a private chat |
| `/rulesbtn` (`/rulesbutton`) `<text>` | Set the rules button text |
| `/resetrulesbtn` (`/resetrulesbutton`, `/clearrulesbtn`, `/clearrulesbutton`) | Reset the button text |

</details>

<details>
<summary><b>Pins</b>: <code>/pin</code> <code>/permapin</code> …</summary>

Pinned notices stay at the top.

| Command | What it does |
| --- | --- |
| `/pinned` | Show the current pinned message (anyone, and I must be an admin) |
| `/pin [loud]` | Pin the replied-to message. `loud` or `notify` notifies members |
| `/permapin <text>` | Pin a custom message with markdown and buttons |
| `/unpin` · `/unpinall` | Unpin one or all |
| `/antichannelpin <yes/no/on/off>` | Stop Telegram from auto-pinning linked-channel posts (an admin who can change group info) |
| `/cleanlinked <yes/no/on/off>` | Delete messages sent by the linked channel (an admin who can change group info) |

Pinning needs an admin who can pin, and I must be able to pin too.

</details>

<details>
<summary><b>Reactions</b>: <code>/addreaction</code> …</summary>

I acknowledge a keyword with an emoji. Changing reactions needs the right to change group info.

| Command | What it does |
| --- | --- |
| `/addreaction <keyword> <emoji>` | React with the emoji when the keyword appears |
| `/removereaction <keyword>` | Remove a reaction |
| `/reactions` | List the reactions |
| `/resetreactions` | Clear every reaction |

</details>

<details>
<summary><b>Formatting</b>: <code>/markdownhelp</code></summary>

`/markdownhelp` (`/formatting`) opens an interactive guide to markdown, buttons and fillings such as `{first}`.

</details>

## Several groups

<details>
<summary><b>Federations</b>: <code>/newfed</code> <code>/fban</code> …</summary>

Federations share a ban list across groups. A federation can subscribe to at most 5 others.

| Who | Commands |
| --- | --- |
| Federation owner (private chat) | `/newfed <name>`, `/delfed` |
| Federation owner | `/renamefed <name>`, `/fedpromote`, `/feddemote`, `/fedreason on/off`, `/fednotif on/off`, `/subfed`, `/unsubfed`, `/fedsubs`, `/fbanlist [csv/json/minicsv]`, `/importfbans`, `/unsetfedlog` |
| Federation owner (federation log) | `/setfedlog` typed in a group you administer makes it the federation log; for a channel, post `/setfedlog <fed_id>` in the channel and forward that post to the bot in private or to a group within an hour |
| Group owner | `/joinfed <fed_id>`, `/leavefed` |
| Group admins | `/quietfed on/off` |
| Federation admins | `/fban`, `/unfban` (`/funban`), `/feddemoteme` |
| Anyone | `/fedinfo`, `/fedadmins`, `/chatfed`, `/myfeds`, `/fedstat` (`/fbanstat`) |

</details>

<details>
<summary><b>Connections</b>: <code>/connect</code> …</summary>

Manage a group from a private chat. Connected admins edit the chat from there. Members can only view, and only while `/allowconnect` lets them. Users who are banned or kicked cannot connect.

| Command | What it does |
| --- | --- |
| `/connect <chat id>` | In a private chat, connect to that group. In a group, `/connect` gives a button that does it |
| `/disconnect` · `/reconnect` | Leave the connected chat, or reconnect to the last one |
| `/connection` | Show the current connection |
| `/allowconnect <yes/no>` | Allow members to connect, yes by default (an admin who can change group info) |

</details>

<details>
<summary><b>Log channels</b>: <code>/setlog</code> <code>/log</code> …</summary>

What happens in the group gets filed: settings changes, what admins do, joins and leaves, what my rules did, reports and more. Add me as an admin of a channel, send `/setlog` there, then forward that message to the group. These are admin commands, and changing anything needs the right to change group info. The same switches are on the **Log channel** page of `/settings`.

| Command | What it does |
| --- | --- |
| `/setlog` · `/unsetlog` | Set or remove the log channel |
| `/logchannel` | Show the current log channel |
| `/logcategories` | List the categories: settings, admin, user (members), automated, reports, chat (the group itself), names, messages (edited message texts, off until you turn it on) (anyone) |
| `/log <category>` · `/nolog <category>` | Turn a category on or off, in a group with a log channel set |

</details>

<details>
<summary><b>Reports</b>: <code>/report</code> <code>@admin</code></summary>

A report reaches the admins. Admins cannot trigger one.

| Command | What it does |
| --- | --- |
| `/report [reason]` · `@admin` | Reply to a message to report it to the admins |
| `/reports <on/off/yes/no>` | In a group, an admin who can restrict members turns reporting on or off. In a private chat it changes your own setting |
| `/reports ping <1-5>` | How many different people must report a message before I mention the admins (default 1). Changing it needs an admin who can restrict members |
| `/reports block` · `unblock` · `showblocklist` | As a reply, stop a user from reporting or let them again; list the stopped ones. Blocking and unblocking need an admin who can restrict members |

</details>

<details>
<summary><b>History</b>: <code>/history</code> <code>/why</code></summary>

I keep moderation records for a year. A record never appears in the group.

| Command | What it does |
| --- | --- |
| `/history <user>` | I send you, in private, every record about that user in this group. Any live creator or admin |
| `/why` | In private: your own warnings, mutes, kicks and bans of the last 30 days, and your messages that I deleted by a rule or as spam. What a lock deleted is not listed. No admin is named. Anyone |

</details>

<details>
<summary><b>Disabling</b>: <code>/disable</code> <code>/enable</code> …</summary>

A disabled command stops working for non-admins only. Changing the list needs an admin who can change group info.

| Command | What it does |
| --- | --- |
| `/disable <command>` · `/enable <command>` | Disable or re-enable a command |
| `/disableable` | List the commands that can be disabled (anyone) |
| `/disabled` | List the disabled commands (anyone) |
| `/disabledel <yes/no/on/off>` | Delete disabled commands when non-admins use them |

</details>

## Conversations and presence

<details>
<summary><b>Conversations</b>: <code>/ask</code> <code>/unrollshort</code> <code>/judge</code> …</summary>

All of them need `ENABLE_CHAT=true` on the server, and all but `/reboot` answer only people the group's audience setting allows. `/ask`, `/referendum`, `/inspect` and `/reboot` need the owner's Conversations switch; `/referendum` and `/inspect` also need an admin's own switch for each. The briefs and `/judge` need the owner's Message log switch. None of them has any power over members.

| Command | What it does |
| --- | --- |
| `/ask <text>` · `/xeno <text>` | Ask me something. Disabling `/ask` silences `/xeno` too |
| `/unrollshort [N\|me\|duration] [pm]` | A short brief of a stretch of the conversation, from the replied-to message or over the last N messages (5 to 200), everything since your own last message (`me`) or a window such as `2h` (60 seconds to 7 days). `pm` sends it in private |
| `/unrolllong [N\|me\|duration] [pm]` | A detailed brief of the same stretch |
| `/judge [group\|pm\|staff]` | Admins: reply to the first message of a quarrel for an AI opinion with a score for each person. With no word it goes where the owner chose in `/settings` |
| `/modlog <question>` | Admins: ask the moderation records of the last 30 days in plain words, such as "what happened since yesterday?" or "why was Ivan muted?". The answer comes to your private chat. Needs the owner's Conversations switch; it only reads |
| `/referendum [topic]` | A native poll drafted from the topic, the replied-to message or the recent thread, open for 15 minutes. A tie gets a deadpan tie-breaker |
| `/inspect` | Reply to a message, photo, sticker, GIF or video for a playful verdict |
| `/reboot` | Any live creator or admin: I drop my own earlier replies in this topic, when I keep repeating myself |

</details>

<details>
<summary><b>Memory</b>: <code>/remember</code> <code>/memories</code> <code>/forgetme</code> …</summary>

`/remember` needs the owner's Conversations and Memory switches and answers only people the audience setting allows. The other three work in every group, whatever the switches say.

| Command | What it does |
| --- | --- |
| `/remember <fact>` | Save one fact about yourself, up to 198 characters. Dates, times and years may stand in it; links, @names and phone numbers are refused. I keep up to 12 notes about a member |
| `/memories` | In private, show the notes I keep about you in a group, and delete one or all. It also says how many daily memory points are about you and has **Don't write about me** |
| `/forgetme` | Delete what I keep about you in this group: notes, follow-ups, reminders, birthday, activity days, your lines in the message log, your side of our recent conversation, your recalled messages and the daily memory about you. The topic summaries are cleared too. The moderation history stays |
| `/aiforget` | Reply to a message: remove it from the message log, the conversation, the topic summary, recall, follow-ups and the daily memory. The message itself stays in the group. Its author, or any live creator or admin |

</details>

<details>
<summary><b>Presence</b>: <code>/features</code> <code>/birthday</code> <code>/setarchive</code> …</summary>

| Command | What it does |
| --- | --- |
| `/features` | List the companion features that are on in this group. Rate limited to one answer every 15 seconds |
| `/birthday [date\|remove]` | Save, show or delete your own birthday in this group, for example `/birthday 14 March`. Only the month and the day are kept. Saving works once the admins turn Birthdays on |
| `/setarchive` · `/unsetarchive` | Admins who can change group info: link or unlink the highlights archive. To link a channel or another supergroup, send `/setarchive` there and forward the post into the group, or run it inside a forum topic |
| `/setritual` · `/unsetritual` | The same admins: bind the daily rituals and the weekly digest to the current forum topic, or free them |
| `/quiet [time\|off]` | Any live creator or admin: I start nothing by myself for 12 hours, or for the time you give, from 1 minute to 7 days. `off` ends it. Questions to me and commands still work |

</details>

## Utilities

<details>
<summary><b>Misc</b>: <code>/info</code> <code>/id</code> <code>/tr</code> …</summary>

Small requests are processed too.

| Command | What it does |
| --- | --- |
| `/info [user]` | User info |
| `/id` | The chat ID, or the replied-to user's ID |
| `/ping` | Ping Telegram |
| `/stat` | Message count of the chat (groups only) |
| `/tr <lang code> <text or reply>` | Translate a message |
| `/tell <text>` | Admins: I reply to the replied-to message with your text |
| `/stickerid` | File ID of the replied-to sticker |
| `/zombies` | Kick the deleted accounts I know about. The admin needs the right to restrict members, and so do I. Once in 10 minutes, at most 5000 users a time |
| `/github <user[/repo]>` · `/wiki <query>` · `/ud <term>` | GitHub, English Wikipedia and Urban Dictionary lookups |
| `/removebotkeyboard` · `/runs` | Remove a stuck bot keyboard; a random quip |

</details>

<details>
<summary><b>Backup, languages, help</b>: <code>/export</code> <code>/lang</code> <code>/help</code> …</summary>

Backups are rate limited per chat: `/export` once every 5 minutes, `/import` once every 10 minutes and `/reset` once an hour.

| Command | What it does |
| --- | --- |
| `/export [modules…]` | Export the group's settings to JSON. An admin who can change group info, and I must be an admin |
| `/import [modules…]` | Restore from a replied-to backup file. Group creator only, and I must be an admin |
| `/reset [modules…]` | Reset settings to their defaults. Group creator only, and I must be an admin |
| `/lang` | In a private chat, choose your own language. In a group, an admin who can change group info sets the group's language |
| `/timezone [zone]` | Show or set the group's timezone: `Europe/Kyiv`, `UTC`, `+2` or `default`. Any admin can look; changing it needs the right to change group info |
| `/start` · `/help [module]` · `/about` · `/donate` | Navigation, help, bot info, donation info |

</details>

<details>
<summary><b>Dev</b>: bot owner and team only</summary>

Request denied for everyone else.

| Command | What it does |
| --- | --- |
| `/stats` | Bot statistics. Bot owner or a dev |
| `/exportspam` | In private: the texts that admins marked as spam or not spam, from groups that chose to help improve the filter, without the chat or the sender. Bot owner or a dev |
| `/chatinfo` · `/chatlist` · `/leavechat` | Inspect chats, list active chats, leave a chat. Bot owner or a dev |
| `/teamusers` | List the team. Bot owner or the team |
| `/addsudo` · `/remsudo` · `/adddev` · `/remdev` | Manage the team. Bot owner only |

</details>

<details>
<summary><b>Settings</b>: <code>/settings</code> <code>/cancel</code></summary>

The button menu is described under Settings menu in Features.

| Command | What it does |
| --- | --- |
| `/settings` | Open the settings menu. In a private chat with me it lists the groups you manage. In a group only the owner can open it, unless the owner lets admins in |
| `/cancel` | In a private chat with me, end the wait for a typed reply of the settings menu. In any other chat it is not my command and passes through |

</details>

## Retired

<details>
<summary><b>Raid mode</b>: <code>/antiraid</code> <code>/raidtime</code> <code>/raidactiontime</code></summary>

Retired. These three commands are one pointer to Lockdown. They change nothing, and nobody is temporarily banned by a raid mode any more. Automatic detection replaces it. Tune detection with `/autolockdown`, or with `/autoantiraid` for the join surge threshold.

| Command | What it does |
| --- | --- |
| `/antiraid` · `/raidtime` · `/raidactiontime` | Reply with a pointer to Lockdown and change nothing. A press on an old raid mode button gets the same reply |

</details>

`Users` (records users, chats and channels) and `BotUpdates` (the bot joining a group, admin-cache updates, anonymous-admin checks) are internal modules with no commands.
