# Admin guard

Approved by the owner in conversation on 2026-12-30. Points marked (call) were decided while writing.

## Why

One stolen or angry admin account can empty a group in minutes. Today the bot only writes it to the log channel.

## What people see

- **Trigger:** one admin removes 10 different people (ban or kick) within 5 minutes, by the bot's commands and buttons, in
  Telegram itself, or as a Staff Group action. The owner, other bots and the bot's own rules never count. Mutes do not count (call).
- **Pause:** the bot stops obeying that admin for this group: commands and buttons in the group, private settings, a
  connected private chat, Staff Group actions on this group, and buttons in the log channel. In the group they read one
  line saying that the owner has to decide.
- **Alert:** goes to the owner in private, else to the log channel, else to the group (call). It names the admin, how many
  were removed and up to 10 of them, with **It's fine** and **Remove admin**. Only the group's live owner may press.
  An anonymous admin is named only in the owner's private chat (call).
- **It's fine** ends the pause and starts the count again. **Remove admin** takes their rights. Telegram allows that only
  for admins the bot promoted; otherwise that button is absent and the text asks the owner to do it by hand.
- **During a lockdown** that a trigger or somebody else started there is an alert without a pause, at most once an hour
  for one admin. An admin who started the lockdown is paused as usual, or `/lockdown` would be a way round the guard;
  **Ban N recent joiners** is not counted, so they can still clean up a raid.
- **Anonymous admins** who were never asked to prove who they are share one account, which can be the creator's. It is
  never paused; the owner gets the alert, at most once an hour.
- **Admin guard page,** opened from the Protection page: the switch (owner only, off by default), what it does, and the
  paused admins, each with a button that ends the pause. This is the way back when no alert arrived (call).
- The guard is the eighth part of the Protection page. It is not in the recommended set, because only the owner may turn it on.

## Rules

- Pauses live in PostgreSQL: a restart or a Redis flush must not free the account. The insert decides who alerts, so
  several replicas send one alert.
- Counting is in Redis. Without it the guard counts nothing and the Protection page says so.
- An unreadable pause counts as no pause: a database fault must not lock every admin out.
- A pause ends by itself when the person is no longer an admin. Turning the guard off ends all pauses.
- Never in backups, resets by others or Copy Settings: an admin must not be able to switch it off that way.
- Logs carry IDs only.
- No new goroutine outside `raidPostAsync`, no shutdown drain.

## Limits

- The bot cannot stop what a paused admin does by hand in Telegram; the owner has to remove them.
- By-hand removals are seen only while the bot is an admin.
- The people removed are not brought back.
- 10 and 5 minutes are chosen, not measured.

## Approaches

1. **Block at the front door** (group commands and buttons). Small, but private settings and Staff Groups go round it.
2. **Block where authority is judged.** Covers every door, but the person reads "you are not an admin".
3. **Both (chosen):** the front door explains, the authority checks hold.
