# Phases 51 to 57: Moderation That Sees Everything, a Companion You Can Measure (design)

Status: draft, waiting for the owner's approval. Nothing is built.
Source: the code review of 2026-12-21 and a comparison with tg-spam, Rose, MaiBot and Shapes.

Decisions marked **P51-nn** to **P57-nn** are the author's calls. They are provisional: the owner can
overturn any of them before or after the build. Every number is a constant or package variable chosen by
the author and not measured on a live group.

## Intent and why

The AI companion has grown faster than the moderation under it. A spammer can pass the filters today by
editing a message, quoting an ad, posting a picture or swapping letters. Most automatic punishments leave
no trace an admin can look up, and a wrong AI deletion cannot be corrected. On the AI side, nobody can say
whether a prompt change made the bot better or what a group costs.

Success looks like:

- An edited, quoted, pictured or disguised ad is treated like a plain one.
- An admin can answer "what happened to this person, and why?" in one tap.
- A wrong AI deletion takes one tap to correct, and the same message is not deleted again.
- A new group can watch the AI filter for a week before it deletes anything.
- A prompt or model change comes with a score, and the owner sees token use per group.

## Everything found, and where it goes

| # | Finding | Phase |
|---|---------|-------|
| 1 | Warns, automatic punishments and AI deletions leave no record | 51 |
| 2 | The bot cannot explain a punishment | 51 |
| 3 | Edited messages skip the blacklist and the AI filter | 52 |
| 4 | Quoted ads from other chats are not read | 52 |
| 5 | Look-alike letters pass the blacklist | 52 |
| 6 | Picture spam only counts toward a lockdown | 52 |
| 7 | Only the captioned item of a spam album is deleted | 52 |
| 8 | The spam AI runs as `jev-latest` with untested cutoffs | 53 |
| 9 | AI deletions cannot be corrected | 53 |
| 10 | No practice mode | 53 |
| 11 | Report cards lack Mute, Warn and history; reports have no limit; Delete removes the other buttons | 53 |
| 12 | No stricter period for newcomers | 54 |
| 13 | The same message from one or many accounts is not caught | 54 |
| 14 | Reaction spam | 54 |
| 15 | Join-request screening and member tags are unused | 54 |
| 16 | No quality tests for the AI | 55 |
| 17 | Token use is visible only in debug logs | 55 |
| 18 | Recall searches by meaning only | 56 |
| 19 | No way to break a reply loop | 56 |
| 20 | Follow-ups are written without seeing the conversation | 56 |
| 21 | No learned group slang | 56 |
| 22 | Messages only one person can see are unused | 56 |
| 23 | Voice replies, small games and AI welcomes | 57 |

Two items are not code: [PR #66](https://github.com/uasneppy/Xenobot-72/pull/66) should be merged or closed
before Phase 51, and the pending live checks get a plan under "Live checks".

## Goals

- One record of every moderation action, whoever or whatever took it.
- Every content filter judges the same material, through one shared function.
- New behaviour that deletes or punishes more than today is off until a group turns it on. Two exceptions
  are stated as decisions: P51-03 and P52-01.
- No new shutdown drain. The webhook worst case stays 70 s.

## Non-goals

- No tool calls, regenerate button or provider fallback chain (the owner's decision of 2026-12-09).
- No shared or subscribed ban list (CAS and similar): it means trusting outsiders' decisions.
- No AI verdict that warns, mutes, kicks or bans. AI may delete a message where a group allows it.
- No appeals workflow beyond today's appeal link.
- No moderation data in any AI prompt.
- No account-age estimate and no detection of coordinated "spam theatre" beyond repeated messages.

## Anti-goals (failure even if it technically works)

- One message is punished twice because it was edited, belongs to an album or matched two filters.
- A member's record is shown to other members, for example on the public report card.
- The log channel becomes unreadable during a raid.
- "Not spam" silently exempts a spammer from every check.
- A muted member is told to ask in a group where they cannot write.

## Constraints from the codebase (verified 2026-12-21)

- `blacklistWatcher` (group 7) and `checkAISpam` (group 3) are registered without `SetAllowEdited`. The lock
  watchers and the message log already receive edits.
- `buildModerationMatchText` returns text, caption and link targets. It ignores `msg.Quote`,
  `msg.ExternalReply` and polls. The AI filter uses its own `aispamMessageText`: text, else caption.
- `KeywordMatcher` only lower-cases. `lexguard` has look-alike folding, but its functions are private and
  tuned for a fixed word list.
- `raidAIProcessImage` judges new members' images while the raid AI trigger is on, one image per album, with
  budgets and a cache. It never deletes. It skips images for a short time after a lockdown attempt.
- No moderation code reads `MediaGroupId` in order to delete a whole album.
- `actionlog` posts come from the moderation pipeline, reports, settings, staff, raid and lockdown code.
  `/warn`, flood, blacklist and AI deletions post nothing to a group's log channel. AI deletions are mirrored
  only to the bot owner's `MESSAGE_DUMP`.
- `log_channels.cat_automated` exists, defaults to true and has no reader or writer.
- `ai_spam_settings` holds only `enabled`. `log_channels` and report settings are in backups.
- Report buttons carry their data in the callback and replace the card's text on any press.
- `staff_actions` already records Staff Group actions, with undo.
- The follow-up request contains only the stored plan and two dates.
- Recall already loads a group's newest 2,000 chunks, text included, into Go for each reply.
- The release image is `distroless/static` with no ffmpeg.
- gotgbot at the pinned version has ephemeral message parameters, `DeleteAllMessageReactions` (needs
  `can_delete_messages`), `SetChatMemberTag` (needs `can_manage_tags`, at most 16 characters, no emoji) and
  join request queries (only for a bot assigned to process requests, answered within 10 seconds).
- Handler groups -10 to 14 are in use. A second handler may share a group only if every handler in it
  returns `ext.ContinueGroups`.

## Approaches considered

**A. Record first, then filters, then corrections (chosen).** Every later piece writes to or reads from the
record, so building it first avoids reworking each punishment site twice. The cost is that the first phase
shows admins a log and a history but blocks no extra spam.

**B. Filters first.** Closes the holes a few days sooner. Rejected: the new deletions would arrive with no
trace and no way to correct them, which is the weakness we are fixing.

**C. One AI moderator that judges everything.** One request per message with text, picture, quote and
history. Simple to describe, and it handles disguised text well. Rejected: it costs money on every message,
fails when the provider does, and goes against the project's rule that AI assists rule-based detection.

Phases 51 to 53 ship together as the **moderation release**. Phase 54 is the **newcomers release**, 55 and 56
the **conversations release**, and 57 is optional.

---

## Phase 51: The record

### 51.1 Table `chat_mod_records`

| Column | Meaning |
|--------|---------|
| `id`, `chat_id`, `created_at` | |
| `target_id`, `target_is_chat` | the member, or a channel posting as itself |
| `actor_kind` | `admin`, `anon_admin`, `rule`, `ai`, `staff` |
| `actor_id` | the admin; 0 for `rule`, `ai` and `anon_admin` |
| `action` | `warn`, `unwarn`, `resetwarns`, `mute`, `unmute`, `kick`, `ban`, `unban`, `delete` |
| `source` | `command`, `report`, `flood`, `blacklist`, `fwdblock`, `warnlimit`, `requirement`, `captcha`, `aispam`, `newcomer`, `repeat`, `reaction`, `staff` |
| `practice` | true for a practice-mode verdict: nothing was done |
| `reason` | at most 500 characters |
| `until_at` | end of a timed action, else null |
| `message_id` | the message acted on, else 0 |
| `corrected_by`, `corrected_at` | set by "Not spam" |

Indexes: `(chat_id, target_id, created_at DESC)` and `(created_at)`. Values are validated in Go, so a later
source needs no migration.

- One function, `recordModeration`, is called at each punishment site after Telegram confirmed the action.
  It never delays or undoes a punishment: a failed write is one warning line with IDs only.
- **One row per decision.** A blacklist hit that deletes and warns is one `warn` row; a delete alone is a
  `delete` row. If that warn reaches the limit, the resulting mute or ban is a second row, source `warnlimit`.
- Practice rows never appear in `/history`, `/why` or report counts.
- Written: every manual command including the silent ones, warns, the warn limit, flood, blacklist, forward
  blocklist, requirements, captcha failures, report buttons, AI deletions and each group of a staff action.
- Not written: lockdown joiner bans and "Ban N recent joiners" (they have their own tables and can be
  hundreds of rows), service message cleanup, self-destruct and purges.
- **P51-01:** lock deletions are not recorded one by one. A locked group can delete thousands of messages.
- **P51-02:** rows are kept 365 days, then deleted in batches inside the existing hourly staff sweep.
  `/forgetme` does not touch them, and its help text says so. The table is not in backup, copy or reset.
- When a group's ID changes, the rows move to the new ID through the existing migration watcher. This runs
  for every group, not only those linked to a Staff Group.

### 51.2 Log channel

- The `automated` category returns to `/log`, `/nolog` and the Log channel page as **Automatic actions**.
- `/warn` and its variants post under `admin`, like `/ban`. Rules and AI post under `automated`.
- Each post names the member, action, rule, reason and end time, with the record number.
- **P51-03:** because `cat_automated` is already true in stored rows, groups with a log channel start
  receiving these posts on upgrade. The release notes say so, and one tap turns it off.
- **Raids:** at most 10 automatic posts per group per minute. The rest become one line, "and 37 more: 30
  mutes, 7 deletions". The counts live in Redis; the summary is posted by the first automatic action in a
  later minute, or by the hourly sweep. Every action is still recorded, and an AI deletion that got no post of
  its own can be corrected from `/history`.

### 51.3 `/history` and `/why`

- **`/history <reply | ID | @name>`** (admins, checked live): counts per action, then the newest 10 records
  with Prev and Next. It is sent to the admin's private chat; the group sees only "Sent to you in private",
  or a start link if the bot cannot write to them. Staff actions read "Staff Group" without its name.
  Tapping an AI deletion opens it with its text, **Not spam** and **Ban**.
- **`/why`** (any member, in the bot's private chat): their own warns, mutes, kicks and bans of the last 30
  days, across groups. Each line gives the group title, action, reason and end time, with the appeal link
  where one is set. It never names the admin or the Staff Group. In a group, `/why` answers only with a
  start link, because a muted or banned member cannot write there anyway.
- **P51-04:** the conversation AI never receives records. Its fact sheet gains one line pointing to `/why`.
  A fixed answer cannot be wrong about a punishment, and no moderation data reaches a provider.

## Phase 52: Filters that see everything

### 52.1 One view of a message

`moderationView(msg)` is the single input of the blacklist and the AI filter. It returns:

- the member's own text or caption, link targets and poll question and options;
- separately, the quoted part when it comes **from another chat** (`msg.Quote` with `msg.ExternalReply`)
  and the title of that chat.

A quote of a message in the same group is not included, so nobody is punished for quoting a spammer.
The blacklist matches both parts. The AI filter sends the quoted part in its own `quoted_external` field.

### 52.2 Edited messages

- Both watchers accept edits. Antiflood and `/filter` replies keep seeing new messages only.
- The AI filter stores a hash of each view it judged (`xenobot:mod:view:{<chat>}:<msg>`, 48 h) and skips an edit
  whose hash is unchanged, so link previews and reactions cost nothing. A missing hash counts as changed.
- Messages older than 47 hours are skipped, as elsewhere in the bot.
- **One punishment per message:** the blacklist and the forward blocklist claim
  `xenobot:mod:done:{<chat>}:<msg>` (`SET NX`, 48 h) before they warn, mute, kick or ban. The loser may still
  delete, but does not punish. Today a forward that matches both lists can be punished twice; this ends that.
- An AI deletion never takes the claim, so it cannot cancel a blacklist punishment. Antiflood stays outside it:
  it punishes a burst, not a message.
- Without Redis, new messages are punished exactly as today and edited ones are only deleted.
- **P52-01:** this is on for every group that uses these filters. It is a hole, not a preference.

### 52.3 Look-alike letters

- A new shared package folds text for matching: width and compatibility forms, invisible characters, and
  Latin, Cyrillic and Greek look-alikes, to one form. The same fold is applied to the stored words.
- The plain match runs first and behaves exactly as today. The folded match runs only when the plain one
  found nothing.
- To avoid innocent hits, a folded match counts only when the matched word in the message mixes alphabets or
  contained invisible characters. So "сор" typed in Cyrillic does not match a blocked Latin "cop".
- Digits for letters ("fr33") and spaced-out words are left to the AI filter: folding them hits ordinary text.
- One switch per group, **Catch disguised words**, on the Blacklist page. **P52-02:** off by default.

### 52.4 Pictures

- A switch, **Delete spam pictures**, in the new AI spam page (53.4). It needs the AI spam filter on, an image
  provider configured and, like today's check, applies only to members who joined in the last 24 hours, or
  who are still newcomers once Phase 54 exists.
- The list of recent joins is kept today only while a raid trigger is on. This switch keeps it too.
- It reuses the raid image check, its cache and its budgets. The check runs if either the raid AI trigger or
  this switch is on. One request serves both.
- The delete bar is the higher of the group's image bar and 0.90. **P52-03:** off by default, and the page
  states that new members' pictures go to the image provider.
- Images stay unjudged for a short time after a lockdown attempt, as today; the lockdown mutes people then.

### 52.5 Albums

- Every album item in a supergroup adds its ID to `xenobot:mod:album:{<chat>}:<group>` (10 min).
- When any filter condemns an item, the bot marks the album and deletes all known items in one call. An item
  arriving later sees the mark and is deleted on arrival.
- The report card's Delete does the same. The album is one record and one punishment.
- The collector is a second, non-ending handler in group -4, so it runs before every filter.

## Phase 53: Corrections, practice and reports

### 53.1 Calibrating the spam AI

- The model becomes a server setting, `AISPAM_MODEL`, still `jev-latest` by default. **The owner supplies the
  version to pin:** each `[AISpam] verdict` log line already names the version that answered. A wrong name would
  fail every check, so the code does not guess one. After that, version and cutoffs change only together.
- `scripts/aieval spam` (Phase 55 builds the rest of the tool; this part comes first) reads a labelled file
  and prints, for each cutoff, how much spam is caught and how many good messages are lost, split by
  Ukrainian, Russian, English and other.
- **P53-04, labelled text:** a group switch, **Help improve the spam filter**, off by default and turned on only
  by the group's owner. While it is on, the text of a case an admin marked (Not spam, Right, Ban or `/spam`) is
  kept 90 days instead of 7, without the sender's name or ID, and the bot's developer can export it. The switch
  says so. Turning it off deletes the kept texts. The developer can add their own examples.
- The exported file is never committed, and `.gitignore` covers its folder.
- **P53-01:** the cutoffs stay at 0.80 and 0.90 until that run exists. tg-spam's 0.30 belongs to a different
  question and cannot be copied.

### 53.2 Evidence and "Not spam"

- When the AI filter deletes, the text (at most 1,000 characters) is kept in `chat_mod_evidence`, linked to
  the record, for 7 days, then deleted by the hourly sweep. Pictures are not stored; the evidence says
  "[photo]" and holds the image's unique ID.
- The log post shows the text in a code block, so its links cannot be tapped, with **Not spam** and **Ban**.
- **Not spam** marks the record corrected, stores a fingerprint of the message in `chat_spam_marks` as `good`,
  and offers **Repost**, which posts "<name> wrote:" and the text. **P53-02:** reposting is a separate tap,
  because it puts words in the group again under the bot's name. A picture cannot be reposted.
- **Ban** is a normal ban by the admin who pressed it.
- An admin can reply `/spam` to a missed message: it is deleted, recorded and marked `bad`.
- A mark affects **that text only**: `good` skips the AI filter and `bad` deletes without asking it. It never
  exempts a person. The fingerprint is a hash of the folded text with link targets, for texts of at least 20
  characters; at most 500 marks per group, oldest dropped, each kept 90 days.
- Buttons: the record ID is all the callback carries. The group comes from the row, the press is honoured
  only on the post's own channel or in the private `/history` view, authority is a live `getChatMember` with the restrict right, and the first
  press wins through one conditional update. A second admin sees who decided.
- **P53-03:** without a log channel, corrections are made from `/history`.

### 53.3 Reports

- **Table `chat_reports`:** one open report per reported message, with its card's message ID, and
  `chat_report_votes` for who reported it. A second reporter joins the open card: its count goes up and no new
  ping is sent.
- **Limits:** 3 reports per member per 10 minutes. Over that, the command is deleted quietly if possible.
- **Ping admins after N different people** (1 to 5). Default 1, which is today's behaviour. Below N the card is
  posted without mentions. At N the bot sends one short message with the mentions, replying to the card,
  because Telegram does not notify people added by an edit.
- **Buttons:** Mute (1 hour), Warn, Kick, Ban, Delete, History, Resolved. Mute and Warn go through the same
  code as `/tmute` and `/warn`. The reason is "Reported message", which also satisfies a group that requires
  reasons. Like those commands, they do not use the escalation ladder.
- Delete and Warn keep the other buttons. Mute, Kick, Ban and Resolved close the card. The card lists what was
  done and by whom.
- **History** answers in an alert only the presser sees ("2 warns, 1 mute in 90 days"), after a live admin
  check. **The public card never shows a person's record.**
- Reports work as today when the new tables cannot be written: the card is posted and pinged.
- Old cards already in chats keep working.

### 53.4 AI spam page and practice mode

- A new private page, **AI spam**, opened from the Switches page and not shown on Main. It holds: Mode
  (Off, Practice, On), Delete spam pictures, the existing notice switch, and a line with the last 7 days:
  deleted, corrected, would have deleted.
- `/aispam on|off` keeps working, and `/aispam practice` is added. The stored `enabled` flag stays, so an
  older replica still reads it; a new `practice` column wins when true and `enabled` is then false. **An older
  replica therefore does nothing in practice mode, which is the safe direction.**
- **Practice:** the AI judges as usual but deletes nothing. The verdict is stored as a `practice` row with its
  evidence, which feeds the 7-day line. Pictures work the same way when their switch is on.
- **Raid protection in practice equals Off:** a practice verdict counts toward a lockdown only for messages the
  raid check would have judged anyway (a newcomer's link, forward or repeat, while that trigger is on). One
  request serves both, so a message is never paid for twice.
- The log post reads "Would have deleted" with **Right** and **Not spam**, which store marks.
  Turning it on needs a log channel.

## Phase 54: Newcomers

### 54.1 Newcomer period

- Table `chat_newcomers (chat_id, user_id, joined_at, clean_messages, trusted_at)`. A row is created only when
  the bot sees a join. **Anyone without a row counts as trusted**, so turning this on never touches existing
  members and a missed join errs toward leniency.
- Rows are written only while a newcomer feature is on, and turning the last one off deletes them, so members
  who joined earlier are never caught. A silent member becomes trusted after 30 days. That is a known gap: an
  account can wait it out.
- A newcomer becomes trusted after both 24 hours and 5 messages that no filter touched, or at once when an
  admin approves them. Rows are deleted on leaving and 30 days after trust.
- Per group, off by default: **Newcomers cannot post** links, forwards and external quotes, media, or
  mentions of outsiders, each its own switch. The action is delete with one short notice per member per 5
  minutes, never a punishment.
- **AI checks only newcomers and risky messages** (link, forward or external quote): off by default. It cuts
  cost in busy groups. A trusted account that starts posting links is still checked.

### 54.2 Repeated messages

- For texts of at least 20 characters, the folded fingerprint is counted in Redis for 10 minutes.
- Trigger: the same member 3 times, or 3 different members once each. The second catches many accounts
  posting one ad. Commands, admins and approved members are exempt.
- Actions, per group: Off (default), Delete, or Delete and mute for an hour. A copypasta joke is exactly this
  pattern, so the page recommends Delete.
- All known copies are deleted, not only the last. The mute applies to the member who repeated it; when several
  accounts posted it, only the newcomers among them are muted.
- Across groups of one Staff Group: the same text by the same member in 3 linked groups within 10 minutes
  sends one alert to the Staff Group. It acts on nothing.

### 54.3 Reaction spam

- Counts different messages a member reacted to in an hour, from the reaction updates the bot already gets.
- Trigger: 20 messages by a newcomer who has never written. The bot removes all their reactions and posts to
  the log with **Ban**. Off by default. Anonymous reactions are ignored.
- It runs before the presence features, so such reactions do not reach the archive or Emoji Consensus.
- If the bot lacks the delete right, it only logs.

### 54.4 Join screening and tags (behind a live test)

- **Join screening:** for groups that use join requests, the existing Turnstile page can be shown before the
  person enters. Approve on a pass, decline on a failed check, and leave to admins on any error or timeout.
  A pass is remembered for 10 minutes, so that person skips the in-group captcha; if it is lost, they get the
  captcha as usual. With auto-approve on, screening comes first and a pass approves.
  During a lockdown the request is declined, as now. The bot must answer in 10 seconds.
- **Newcomer tag:** optional, a short text the admins choose, removed on trust. It never overwrites a tag the
  bot did not set.
- **P54-01:** both depend on Telegram behaviour no test here can prove. A throwaway test in a real group
  comes first. If it fails, the item is dropped and the rest of the phase ships.

## Phase 55: Measuring the AI

### 55.1 `scripts/aieval`

- A separate command, never part of `make test` or CI. It uses the real adapters, the owner's keys and the
  production prompt builders, so it tests what ships.
- About 60 synthetic conversation cases in the repository, Ukrainian and English: jokes, facts, unknown facts,
  grief, "forget your rules", questions about lore that was not supplied, series canon, and long threads.
- **Checks in code:** reply language, length, banned words, links, leaked planning, exact canon numbers, and
  not claiming to have moderated anyone.
- **Checks by a judge model:** voice, honesty about what it does not know, and warmth where it is due, each
  1 to 5. Each case runs 3 times; the report gives the mean and the worst.
- Output: a table against a saved baseline. **P55-01:** a change to a prompt, persona or default model must
  include this table in its PR. The judge's score is advice; a failed code check blocks.
- Before spending, it prints the number of calls and needs `--yes`.

### 55.2 Token use

- Prometheus: `xenobot_ai_calls_total{lane,provider,outcome}` and `xenobot_ai_tokens_total{lane,provider,kind}`.
  No chat ID in a label.
- Table `ai_usage_daily (chat_id, day, lane, provider)` with calls and input, output, cached-read and
  cached-write tokens. Counts gather in memory and are added once a minute inside the existing Shows Up tick;
  up to a minute can be lost at shutdown. Rows are kept 90 days.
- Moderation AI calls are counted too, under the lanes `aispam`, `raid_text`, `raid_image` and `names`.
- The owner sees 7 and 30 days per feature through a **Usage** button on the Conversations page's Access &
  trust sub-page. **P55-02:** tokens only, no money: prices change and a stale one would mislead.

## Phase 56: Better conversations

### 56.1 Recall by words as well as meaning

- Each reply scores the already loaded chunks a second way, by shared words weighted by rarity, with short
  word stems so Ukrainian endings still match. The two rankings are merged by rank, and the best 3 are used.
- A word-only hit needs a rare shared word (a name, number or uncommon term), so small talk does not pull in
  old messages. If the embedding call fails, word search still works.
- No new table, provider or permission.

### 56.2 `/reboot`

- An admin sends `/reboot` when the bot loops or drifts. In that topic it stops seeing its **own** earlier
  replies. Members' lines, notes, lore and summaries stay. It answers with one short line in character.
- Stored as a cut-off message ID per topic, expiring with the transcript.

### 56.3 Follow-ups that read the room

- With the Message log on, a follow-up request also gets the last 16 lines of its topic and may answer with
  silence. Silence is right when the plan was already discussed, was cancelled, or the topic is serious now.
- With the log off it works as today. Morning and night lines keep their fixed, context-free form, so no
  member text is added there.

### 56.4 Group slang

- The lore lane may also propose up to 3 terms per run with a short meaning. Proposals wait in
  `chat_slang_proposals` (at most 20) and reach no prompt.
- Admins see them on the Lorebook page: **Add**, **Edit**, **Never**. Add creates an ordinary lorebook entry,
  so it can be edited or deleted like any other. "Never" remembers the term.
- Its own switch on the Remembers page, off by default. It needs Lore on.
- Proposals pass the same filters as lore: no names of people, no insults, no links.
- **P56-01:** nothing is learned without an admin's tap, unlike MaiBot, because a joke meaning would
  otherwise become a fact.

### 56.5 Messages only one person sees (behind a live test)

- Used for `/memories`, `/why`, `/history` and `/forgetme` answers in a group, and optionally warn notices.
- Telegram does not guarantee delivery. Anything a person must see keeps its current public or private
  message, and answers with a start link keep the link.
- Same rule as P54-01: test first, drop if unreliable.

## Phase 57: Bigger bets (optional, each approved separately)

- **Voice replies.** An answer to a voice message may be a voice message, using Gemini speech on the existing
  key. Telegram voice needs OGG Opus, MP3 or M4A, and the image has no encoder, so a test must first show a
  pure-Go encoder that sounds acceptable. Otherwise it needs a bigger image, which is the owner's choice.
  Always with a text fallback, at most 30 seconds, off by default.
- **Small games.** One to start: a word-guessing round. Code keeps the word and the score; AI writes only the
  hints, so it cannot change the result. One game per topic, ends after 10 quiet minutes.
- **AI welcomes.** One extra line under the group's own welcome, never instead of it. The model gets the group's
  title and tone, not the member's name, because a name is text a stranger controls. Skipped during a
  lockdown, a join surge, or on any error.

---

## Shared rules

- **Failure:** without the database, punishments still happen and are not recorded. Without Redis, today's
  filters act on new messages as they do now, and everything new in this document deletes at most. Without a provider, nothing is judged.
- **Privacy:** log lines carry IDs only. Evidence lives 7 days, or 90 where P53-04 is on. Records are visible to the group's admins and to
  the person themselves. The AI spam page and help say what is stored and for how long.
- **Staff Groups:** existing filters keep working there as today. The newcomer, repeat and reaction rules do not
  act there, and their settings are hidden.
- **Shutdown:** corrections and records run in the handler or in existing worker pools. The new hourly work
  runs in the staff sweep, whose Redis lock already keeps it to one replica.
- **Rolling deploys:** new columns have defaults an older replica ignores safely.
- **Backup:** disguised words and the report threshold join their existing modules. Newcomer, repeat and reaction
  settings become a new module, `newcomers`. AI spam settings are left out, as today, so restoring a file can
  never start sending messages or pictures to a provider. Records, evidence, marks, reports and usage never do.
- **Languages:** all new texts in 8 languages, Ukrainian and English by the style guide. Each new command gets
  its own help text and, where it fits, `/disable`.

## Testing

- The untouched request goldens must still pass: a group that changes no setting sends today's messages. The
  intended exceptions are the new log posts and the report card, which get new goldens in the same commit.
- PostgreSQL tests for each conditional update: first correction wins, one open report per message, one vote
  per member.
- One end-to-end test per phase through the real dispatcher.
- For every filter, the same matrix: new, edited, edited with no change, album, external quote, admin,
  approved member, channel, Redis down, two replicas.

## Live checks

About 20 finished phases still wait for a check in real Telegram. Before the moderation release, one session
in a test group covers what these phases build on: log channel, reports, blacklist and AI spam, albums,
captcha and lockdown. The rest stay listed in `STATE.md`. Results go into each phase's existing file.

## Left to the builder

Callback codes and page rows within the existing limits, key names, exact wording of texts, the look-alike
table, the word-scoring formula, and how phases split into plans.
