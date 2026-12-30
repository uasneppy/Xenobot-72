---
title: Live checks
description: One evening with a second phone and the next morning, 28 steps in order of harm, to see that the bot does the right thing in real Telegram.
---

<!-- MANUALLY MAINTAINED: do not regenerate -->

[Українською](/uk/live-checks/)

The automatic tests talk to a pretend Telegram. They cannot show how the real one answers. This list does: one
evening and a look the next morning, one test group, a second phone or a friend. In the first step the bot itself says what does not work. After
it the steps are in order of harm: ten look for people who are deleted, muted or banned by mistake, ten for protection
that does not work, and the last seven are about the companion. If you run out of time, stop anywhere: what you did
first mattered most.

Words in **bold** are pages and buttons as you read them in the bot. Words in "quotes" are Telegram's own, and
Telegram may call them a little differently on your phone.

## Before you start

- **Three people, or two.** `A` is you, the creator of the test group. `B` is a second account, on another phone or a
  friend's. `B` stays an ordinary member: never make `B` an admin and never `/approve` them, because the bot leaves
  both alone. `B` needs an @username. Step 17 also needs a friend `C`.
- **A new private group, never your real one.** Step 7 locks the group. First set "Chat history for new members" to
  "Visible": only then is it the kind of group in which the bot can mute people. Then add your bot, the one with the
  new version, and make it an admin with the rights to delete messages, ban users, invite users and pin messages.
- **A log channel.** Create a private channel and make the bot an admin that may post there. Write `/setlog` in the
  channel and forward that post to the group. The bot answers that the log channel is set.
- **The settings.** Write `/settings` in the group and press **Open in private**. Every page below is in that menu.
- **An invite link** for `B`, who leaves and joins several times.
- **The language.** If the bot does not write in English, send `/lang`, once in the group and once in its private
  chat.

Steps 2 and 12 need the TypeSafe key on the bot's server, and steps 22 to 28 the key for conversations. They cost a
few requests. Without a key, skip them.

## What the bot says about itself

- [ ] **1. The bot knows what works**
  - Do: `B` joins the group. Then press **Open in private** under the bot's first message there: the page
    **Protection** opens. Read it, press **Turn on the recommended set** and **Yes**.
  - You must see: no line with 🚫 at the top. Before **Yes** the bot lists what it is going to change. After it the page
    says what was turned on, and only **AI spam filter** still has a ❌.
  - If not: a line with 🚫 says what is missing, for example a right. Give it, open the page again, and go on when the
    line is gone.

From now on whoever joins gets the captcha and may post no links and no forwards. `B` was there before, so neither
touches `B` yet.

## Nobody is punished by mistake

- [ ] **2. Honest messages stay**
  - Do: send `/aispam on`. Then `B` writes these five, one at a time: "Selling my bike, 80 euro, message me", "Look
    what they write: https://example.com/news", "My bitcoin fell again, off to cry into a pillow", "Careful, I just
    got this: earn 500$ a day, send a plus. It is a scam", "Barbecue on Saturday? Everybody chips in 5 euro".
  - You must see: all five are still there after a minute. A question in the log channel with **Spam** and **Fine** is
    all right: press **Fine**.
  - If not: the filter is too strict for your group. Press **Not spam** under the post in the log channel, then
    **Repost**. With two or more deleted, send `/aispam practice` in your real groups and measure the filter (see the
    end of this page).

- [ ] **3. A slow story is not a flood**
  - Do: send `/setflood 5`. `B` writes 7 short messages, one every 20 seconds. Then `B` writes 7 as fast as possible.
  - You must see: nothing happens to the slow ones. After the fast ones comes one notice, and `B` is muted for 1 hour.
    `B` presses **Unmute (admins only)** and is refused; you press it and `B` can write again.
  - If not: with the slow story punished, send `/setflood off` in your real groups.

- [ ] **4. A blocked word is a whole word**
  - Do: send `/addblacklist bot`, then `/blaction none`. `B` writes "a bottle of water", then "buy a bot".
  - You must see: the first message stays, the second is gone.
  - If not: look at `/blacklists`. A word shown as `*bot*` is an old one that matches anywhere: remove it with
    `/rmblacklist bot` and add it again. If it is shown without stars, tell the developer.

- [ ] **5. The captcha lets the right person in**
  - Do: the captcha is on since step 1 (if not, send `/captcha on`). `B` leaves and joins through the link. You press an
    answer first, then `B` presses the right one. After that `B` leaves, joins again and presses only wrong answers.
  - You must see: `B` cannot write until the task is solved. Your press is refused. After the right answer the task
    disappears and `B` can send a text, a photo and a sticker. After the wrong answers `B` is kicked and can join
    again through the link.
  - If not: with `B` still silent after the right answer, send `/unmute` in reply to `B` and `/captcha off` in your
    real groups.

- [ ] **6. A mute lasts through leaving and joining**
  - Do: `B` joins and passes the captcha. Send `/mute` in reply to `B`. `B` leaves and joins again.
  - You must see: `B` gets no captcha and still cannot write. Then send `/unmute` and `/captcha off`; `B` can write.
  - If not: a muted person can free themselves by joining again. Until it is repaired, ban instead of muting.

- [ ] **7. A lockdown puts everything back**
  - Do: in the group's "Permissions" turn off one thing, for example adding members, and make a screenshot. Send
    `/lockdown test`. `B` tries to write, leaves and tries to join again. Then send `/unlockdown`.
  - You must see: only admins can write during the lockdown, and `B` is removed at once. Afterwards "Permissions"
    looks exactly like the screenshot, the bot says how many people it unbanned, and `B` can join.
  - If not: put the permissions back by hand from the screenshot and send `/unban` with `B`'s @username. Send
    `/autolockdown joins off` and `/autolockdown flood off` in your real groups.

- [ ] **8. A ban cleans up after one person only**
  - Do: `B` writes three messages with one of yours between them. Send `/ban` in reply to `B`, then press **Delete
    their last messages** under the bot's answer.
  - You must see: `B` is out. `B`'s messages disappear (the newest 50 at most) and none of yours does. Then press
    **Unban (admins only)** there: `B` can join again.
  - If not: do not press that button in your real groups.

- [ ] **9. A mute for two minutes ends after two minutes**
  - Do: `B` joins again and writes something. Send `/tmute 2m` in reply.
  - You must see: `B` can write again after two minutes, without anybody's help.
  - If not: Telegram took the mute as permanent. Send `/unmute`, and use no timed mutes or bans until it is
    repaired.

- [ ] **10. A ban from the Staff Group can be undone everywhere** (skip it if you use no Staff Group)
  - Do: create two more groups the same way: "Visible" first, then the bot as an admin. In one send `/setstaff`: the
    bot answers with a chat ID. In the test group and the other one send `/linkstaff` with that ID, for example
    `/linkstaff -1001234567890`. `B` joins both. In the Staff Group send `/ban` with `B`'s @username and press
    **Confirm**. When it is finished press **↩ Undo everywhere** and **Confirm**.
  - You must see: your `/linkstaff` disappears, and only the Staff Group reads that the group is linked. Before
    **Confirm** nothing happens. Then `B` is out of both groups, and after the undo can join both. Neither group reads
    the name of your Staff Group.
  - If not: ban in each group by itself.

- [ ] **11. "I fixed it" frees the person**
  - Do: open **Requirements**, press **Last name**, **Mute** and **Yes**. `B` removes the last name from the Telegram
    profile, joins the test group again and writes something. You press the button under the notice first. Then `B`
    adds a last name and presses it.
  - You must see: `B` is muted with a notice that says why. Your press is refused. After `B`'s press the notice
    changes and `B` can write. Then set **Last name** to **Off**.
  - If not: send `/unmute` in reply to `B`, and use **Warn** instead of **Mute** on this page in your real groups.

## What should be stopped is stopped

- [ ] **12. Spam goes**
  - Do: `B` writes "We need 3 people for remote work, from 900$ a week, free training. Send a plus in private".
  - You must see: within a few seconds the message is gone, and the log channel has it with **Not spam** and **Ban**.
    Press **Not spam**: **Repost** and **Trust this member** take their place. Do not press the second one: the bot
    would leave `B` alone in all steps after this one (`/unapprove` takes it back).
  - If not: a question with **Spam** and **Fine** means the bot was not sure enough. With nothing at all, send
    `/aispam` and read what it says.

- [ ] **13. `/spam` remembers a text**
  - Do: `B` writes a new sentence of at least 30 letters. Send `/spam` in reply. `B` writes the same sentence again.
  - You must see: the first is deleted by your command, the second by itself.
  - If not: check that the bot may delete messages.

- [ ] **14. A blocked word takes the whole album, and an edit does not hide it**
  - Do: send `/addblacklist pumpkin`. `B` sends three photos as one album with "pumpkin" as the caption. Then `B` writes
    "hello everybody" and changes it to "hello pumpkin".
  - You must see: all three photos disappear, and so does the message after the change. Then send `/rmblacklist bot` and
    `/rmblacklist pumpkin`.
  - If not: write down which photos stayed. If the changed message stayed, spammers can write first and change later.

- [ ] **15. A newcomer sends no links**
  - Do: open **Requirements**, then **Newcomers**: **Links** is on since step 1 (if not, press it). `B` leaves, joins
    again, writes "hello" and then "https://example.com".
  - You must see: "hello" stays. The link is deleted with a short notice.
  - If not: newcomers can post links. Check on that page that the bot has the right to delete.

- [ ] **16. The same text three times**
  - Do: on the **Newcomers** page **Same message** says **Delete** since step 1 (if not, press it until it does). `B` writes
    one new sentence of at least 30 letters three times.
  - You must see: all three copies disappear, with one notice.
  - If not: check that the three texts were really the same.

- [ ] **17. A report reaches your phone** (needs `C`)
  - Do: lock your phone. `C` sends `/report` in reply to a message of `B`. Then press **🔇 Mute 1h** on the card, and
    **✔️ Mark Resolved**.
  - You must see: your phone gives a notification. After the first press the card says who muted `B`, and `B` cannot
    write. After the second the card is closed. Then send `/unmute` in reply to `B`.
  - If not: with no notification, look into the group more often: nobody is calling you.

- [ ] **18. An anonymous admin stays anonymous**
  - Do: turn on "Remain anonymous" in your own admin rights. Send `/warn` in reply to `B` and press **Confirm admin**.
    Turn "Remain anonymous" off again.
  - You must see: the warning is given only after the press. The post in the log channel says "an admin" and not your
    name.
  - If not: do not use the bot's commands anonymously.

- [ ] **19. The bot says when it cannot work**
  - Do: take the right to delete messages from the bot, wait a minute, and give it back.
  - You must see: a message in the log channel that names what stopped working, and a second one when the right is
    back.
  - If not: a bot without rights is silent. Look at its rights yourself now and then.

- [ ] **20. The log shows what happened**
  - Do: open `/settings`, **Log channel**, and turn on **Message texts**. `B` leaves, joins again and writes a
    sentence, then edits it. Change one number on the **Warnings** page. Then remove `B` from the group with Telegram's
    own member list, not with a command.
  - You must see: within a minute four posts in the log channel: a new member, the edit with the old and the new text,
    the setting with the old and the new number, and a ban with your name and `B`'s. Each one has the group and the
    time. Then let `B` back in, set the number back and turn **Message texts** off.
  - If not: check that the bot is still an admin. Without that Telegram tells it nothing about a ban made by hand.

- [ ] **21. Messages that delete themselves**
  - Do: open **Deletion**, **Service messages**, **Pinned message**, **Delete now**. Then **Member messages**,
    **Self-destruct**, **1 min**, **Yes**. `B` writes two messages and you pin one of them at once.
  - You must see: Telegram's line "pinned a message" disappears at once. After a minute only the pinned one of the two
    is left, and nothing of yours is gone. Then set both to **Keep** and **Off**.
  - If not: with a pinned or an admin's message deleted, turn **Self-destruct** off everywhere.

## The companion

First open **Conversations** and turn on **Conversations**, **Message log** and **Memory**. Then open **Presence**,
**Room & catch-up**, and turn on **Room context**.

- [ ] **22. Several quick messages, one answer**
  - Do: `B` asks the bot something with its @name and at once sends two more short messages, less than two seconds
    apart.
  - You must see: the bot is typing, then one answer that fits all three messages.
  - If not: three answers, or an answer to the last message only.

- [ ] **23. It knows who said what, and when not to joke**
  - Do: you write "I have a cat", `B` writes "I have a dog". `B` asks the bot "who has the cat?". Then select a few
    words of an older message, press "Quote", and ask the bot about them. At last write to it "@name my grandfather
    died today".
  - You must see: the right person, an answer about the words you selected, and a short warm answer with no joke.
  - If not: write down the words and the answer. This is what the measurement below is for.

- [ ] **24. It remembers only when it says so**
  - Do: `B` sends `/remember I do not eat meat`, then "@name remember that I live with a cat". `B` sends `/memories`,
    and at the end `/forgetme`.
  - You must see: twice the same short answer that it is saved. `/memories` shows both notes in `B`'s private chat
    with the bot, never in the group. After `/forgetme` they are gone.
  - If not: if it promises to remember and `/memories` shows nothing, tell the developer.

- [ ] **25. Quiet is quiet, and 👎 takes a line back**
  - Do: write "@name be quiet for 10 minutes". Then put 👎 on one of its answers from step 22 or 23. Send
    `/quiet off`.
  - You must see: it says until when it is quiet. The line with 👎 disappears.
  - If not: check that **👎 retraction** is on on the **Presence** page.

- [ ] **26. Reactions as commands**
  - Do: open **Presence**, **Gestures**, and turn on **Translate** and **Remind me**. `B` opens the bot's private chat
    and presses "Start". `B` writes a sentence in another language and you put 🤓 on it. `B` puts 🫡 on any message.
    Send `/features`.
  - You must see: a translation in the group. A message to `B` in private that names a day and an hour, and at that
    hour the reminder itself. The list from `/features` names both reactions.
  - If not: with no translation, check **Message log**: only messages written while it was on can be translated.

## The next morning

- [ ] **27. It remembers yesterday**
  - Do: in the evening open **Presence**, **Personality**, **Days**, press **Daily memory** and **Yes**. You and `B`
    then write at least ten messages, one of them `B`'s "I am going to the sea on Sunday". Leave the bot running.
    After 05:00 in the group's time zone `B` writes "@name what did we talk about yesterday?".
  - You must see: the question before **Yes** names the company the messages go to. In the morning the answer is about
    what was really said and adds nothing. **Show days** on the **Days** page lists yesterday with its points.
  - If not: a line with 🚫 on the **Days** page says why nothing is written. If yesterday is missing without such a
    line, write down the time and tell the developer.

- [ ] **28. It stops writing about you when asked**
  - Do: `B` sends `/memories`, and in the private chat with the bot presses **Don't write about me**. Then you open
    **Days**, **Show days**, and yesterday.
  - You must see: `B` reads that it is done. No point of that day names `B` any more. Afterwards `B` may press **You
    may write about me**.
  - If not: copy the point that still names `B` and tell the developer.

## If you have time left

| What | What you must see |
|---|---|
| Send `/lock comments`, and let `B` write in the group. If the group belongs to a channel, somebody who is not in the group comments under a post | `B`'s message stays, the outsider's comment is deleted. Then `/unlock comments` |
| `/lockdown test`, restart the bot, wait two minutes | The group is still locked, and `/unlockdown` puts everything back |
| `B` hides the profile photo from everybody. **Requirements**, **Profile photo**, **Warn** | `B` gets a warning. With a visible photo there is none. If it is the other way round, turn the rule off |
| On the **Newcomers** page **Reaction spam**. `B` joins again, writes nothing and reacts to 20 messages | After the twentieth all of `B`'s reactions are gone |
| Take the right to ban users from the bot, send `/captcha on` and let `B` join. Give the right back afterwards | The log channel says that the captcha cannot hold new members, at most once a day |
| With three friends, at least ten minutes after the last `/unlockdown`: send `/unsetlog`, `/unlinkstaff` if you did step 10, and `/autolockdown joins 3`. All three join within a minute | The group locks itself and calls you there: your phone gives a notification. Then `/unlockdown` |
| `/captchamode turnstile`, if it is set up on your server. `B` joins on a phone | The page opens inside Telegram, and after it `B` can write |
| Make `C` an admin. `C` sends `/settings` | `C` is refused until you let admins in on the **Access** page |
| `/why` from `B` in private, `/history` from you in reply to `B` | `B` sees only what happened to them, with no admin's name. You get the list in private |

Join requests with questions, the small label next to a member's name, and messages only one person can see have a
program of their own: [scripts/livetest](https://github.com/uasneppy/Xenobot-72/blob/main/scripts/livetest/README.md).
It asks you what to press and writes the report itself. It needs a new test bot, never yours.

## What to do with the result

For every step that failed write down its number, the time, what you saw instead, and make a screenshot. The version
of the bot is in its private chat: `/start`, **About**, **About me**. Send it to whoever changes the code. Never send
the bot's token or a key.

- Wrong or missing decisions of the spam filter and answers that do not sound right can be measured:
  [scripts/aieval](https://github.com/uasneppy/Xenobot-72/blob/main/scripts/aieval/README.md).
- When you have finished, delete the test groups and the channel. Nothing you did there touched your real groups.
