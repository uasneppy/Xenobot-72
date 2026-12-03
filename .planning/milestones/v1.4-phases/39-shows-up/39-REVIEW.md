---
phase: 39-shows-up
reviewed: 2026-12-02T00:00:00Z
depth: deep
files_reviewed: 74
files_reviewed_list:
  - AGENTS.md
  - Makefile
  - locales/en.yml
  - locales/es.yml
  - locales/fr.yml
  - locales/hi.yml
  - locales/id.yml
  - locales/pt.yml
  - locales/ru.yml
  - locales/uk.yml
  - main.go
  - main_test.go
  - migrations/20261206120000_add_shows_up.sql
  - xenobot/db/backup/backup.go
  - xenobot/db/backup/presence_showsup_test.go
  - xenobot/db/backup/roundtrip_test.go
  - xenobot/db/backup/testmain_test.go
  - xenobot/db/backup/types.go
  - xenobot/db/migrations/shows_up_migration_test.go
  - xenobot/db/models/chat_presence.go
  - xenobot/db/models/chat_presence_media.go
  - xenobot/db/models/chat_reminder.go
  - xenobot/db/presence/media.go
  - xenobot/db/presence/media_test.go
  - xenobot/db/presence/repository.go
  - xenobot/db/presence/showsup.go
  - xenobot/db/presence/showsup_test.go
  - xenobot/db/presence/testmain_test.go
  - xenobot/db/reminder/repository.go
  - xenobot/db/reminder/repository_test.go
  - xenobot/db/reminder/testmain_test.go
  - xenobot/i18n/settings_locale_test.go
  - xenobot/i18n/showsup_help_test.go
  - xenobot/i18n/showsup_locale_test.go
  - xenobot/modules/chat.go
  - xenobot/modules/chat_forget_test.go
  - xenobot/modules/chat_memory.go
  - xenobot/modules/chat_memory_test.go
  - xenobot/modules/chat_prompt.go
  - xenobot/modules/chat_react.go
  - xenobot/modules/chat_run.go
  - xenobot/modules/chat_style.go
  - xenobot/modules/chat_watch.go
  - xenobot/modules/devs.go
  - xenobot/modules/presence.go
  - xenobot/modules/presence_archive.go
  - xenobot/modules/presence_reactions.go
  - xenobot/modules/presence_showsup_test.go
  - xenobot/modules/settings_phase33_test.go
  - xenobot/modules/settings_presence.go
  - xenobot/modules/settings_presence_gestures.go
  - xenobot/modules/settings_presence_gestures_test.go
  - xenobot/modules/settings_presence_media.go
  - xenobot/modules/settings_presence_media_test.go
  - xenobot/modules/showsup_banter.go
  - xenobot/modules/showsup_banter_test.go
  - xenobot/modules/showsup_e2e_test.go
  - xenobot/modules/showsup_reactions.go
  - xenobot/modules/showsup_reactions_test.go
  - xenobot/modules/showsup_remind.go
  - xenobot/modules/showsup_remind_test.go
  - xenobot/modules/showsup_ritual.go
  - xenobot/modules/showsup_ritual_test.go
  - xenobot/modules/showsup_safety_test.go
  - xenobot/modules/showsup_stats.go
  - xenobot/modules/showsup_stats_test.go
  - xenobot/modules/showsup_translate.go
  - xenobot/modules/showsup_translate_test.go
  - xenobot/modules/showsup_worker.go
  - xenobot/modules/showsup_worker_test.go
  - xenobot/modules/showsup_worker_testtools.go
  - xenobot/modules/test_harness_test.go
  - xenobot/utils/chatprompt/showsup.go
  - xenobot/utils/chatprompt/showsup_test.go
findings:
  critical: 0
  warning: 5
  info: 8
  total: 13
  necessity: 1
status: issues_found
---

# Phase 39: Code Review Report

**Reviewed:** 2026-12-02
**Depth:** deep
**Files Reviewed:** 74 (the `git diff 530ad6a..HEAD` scope minus `.planning/` and `docs/`)
**Status:** issues_found

## Summary

Scope: reaction commands (`showsup_reactions.go`, `showsup_translate.go`, `showsup_remind.go`), the reminder and ritual loop
(`showsup_worker.go`, `showsup_ritual.go`), sticker and GIF answers (`showsup_banter.go`), the Gestures sub-page and media screen,
the `reminder` and `presence/media` repositories, the migration, backup, reset and import handling, and the touched Phase 20 to 38
chat files. Every finding below was checked against the current source.

Things that hold up:
- The dispatch order in `presenceDispatchReaction` (presence_reactions.go:247-289) matches P39-03. Highlight runs before the
  anonymous return. Only emoji that are newly added act. The three exclusions apply through `showsUpWithout`/`showsUpExcluded`
  (consensus, the consensus retry, the archive filter, the AI palette). With every switch off, behaviour is byte for byte as before.
- The take-before-send order in the worker, the token-scoped `Take`/`Release`/`Restore`, and the conditional `ClaimDue` give
  "never twice" for reminders.
- Retention is covered: leave, `/forgetme`, Off, reset and import all reach the reminders. `DeleteMember` and `DeleteOne` also
  delete acting rows, so a later `Take` finds nothing.
- The migration is idempotent with named inline constraints. The partial index matches the `ListRitualChats` predicate.
  `copy_settings.go` is untouched. The six switches travel in `PresencePortableBackup` with `omitempty`.
- No log line built in Phase 39 carries a text, a translation, a title, a name or a file ID.
- The translate prompt frames the message line by line (`| ` prefix plus an end marker), defangs reply tags and cuts at 400 runes.
- The ritual request carries no member text.
- `StartShowsUpWorker` is placed right after `StartFollowupWorker` and `StopShowsUpWorkerForTest` is in `main_test.go`. No new
  drain or handler group was added.

There are no Critical findings. The Warnings cluster around reminder delivery under pressure: a cancel lost after a 429, a lost
row on a transient DB error, a pacer deadline misread as "maybe sent", and the remind path as an unthrottled load on the
fleet-wide conversation pacer. The fifth Warning is sticker list loss on 400s that are not about the file.

Necessity was assessed with `~/.claude/gsd-core/references/necessity-review.md`. There is one necessity finding (IN-08).

Planners' known items:
- **429 restore against a concurrent leave: confirmed and mitigated.** `chatForgetMemberAt` writes the marker whenever Remind
  is on or the setting is unreadable (`chat_memory.go:256-258, 273-276`). The worker's `forgotten` step (`showsup_worker.go:305-314`)
  then drops the restored row. The cancel variant is **not** mitigated: see WR-01.
- **Spanish `chat_help_msg`: confirmed.** It measures 4093 UTF-16 units after removing tags. See IN-05.
- **Fit test builds header plus text itself: confirmed but harmless.** See IN-06.
- **"Next morning" wording: the stated example is wrong.** A tap at 06:00 is 4 h from 10:00, so `showsUpRemindDue` delivers it
  *tomorrow*. Only taps from 00:00 up to and including 04:00 local are delivered the same morning. See IN-04.
- **Typed-media refusal key `common_callback_invalid_request`: rejected as a defect.** AGENTS (the Gestures bullet) documents
  this key on purpose and explains why: `staff_unset_not_staff` would say "this is not a Staff Group" about a group the bot
  could not classify. AGENTS is the binding contract here, over the design's earlier wording.

## Warnings

### WR-01: A removed 🫡 is delivered anyway when the forward was rate limited

**File:** `xenobot/modules/showsup_worker.go:362-389, 439-447`; `xenobot/modules/showsup_remind.go:206-217`
**Issue:** `forward()` takes (deletes) the row and then forwards it. Suppose the member removes the 🫡 in that window. The remove
path stamps the update and calls `reminder.DeleteOne`, which finds no row (the row is taken) and deletes nothing. The forward then
gets a 429 or a pacer refusal: `j.busy("rate limited")` → `end()` → `reminder.Restore(row, now+10m)` puts the row back with its ID.
On the next cycle no step looks for a cancel:
- the forget marker is written only by `/forgetme` and leaves;
- the switch read only covers Off;
- the stamp key is never read by the worker.

So the reminder the member cancelled is forwarded 10 minutes later. Concrete case: the member taps 🫡 at 08:00, the reminder is
due the next day at 10:00:00, the forward meets a `retry_after` at 10:00:01, and the member removes 🫡 at 10:00:02. The member
receives the reminder at 10:10. The planners' known item covers leaves (the marker), not cancels.
**Fix:** Make the cancel durable apart from the row. Either:
- in `showsUpRemindCancel`, set a tombstone `presenceChatTag(chat)+"rmd:x:"+msg+":"+user` (for example 1 h TTL, longer than
  `showsUpRemindBusyWait`) and delete it on a newer add; then have the worker check it with `forgotten` right before `Take` and
  drop on a hit; or
- after a successful `Restore`, re-read the remind stamp and drop when the newest stamp is a removal (this needs the removal to
  record its kind in the stamp value).

### WR-02: A transient Staff Group lookup error permanently deletes a reminder

**File:** `xenobot/modules/showsup_worker.go:280-283` (through `presence.go:212-226`)
**Issue:** `group()` calls `presenceIsStaffGroup`, which is `presenceStaffGroupOrUnknown`. On *any* `staff.GetStaffGroupE` error
it returns the stand-in `presenceUnknownStaffGroup`, so the helper answers true. The step then returns
`showsUpRemindDropStep("staff group")`, and `end()` takes (deletes) the row. A one-second database blip at 10:00 therefore deletes
every claimed reminder of that cycle (up to 10), with nothing sent and nothing to retry. Fail closed is right for *acting* in a
Staff Group. It is wrong for *deleting member data* on an unknown answer: the next step, `showsUpRemindSwitch`, already treats an
error as `busy`. (Phase 38's follow-up worker has the same pattern; this instance is new Phase 39 code.)
**Fix:**
```go
row, err := presenceStaffChecked(j.row.ChatID)
switch {
case err != nil:
    return j.busy("staff group unreadable")
case row != nil:
    return showsUpRemindDropStep("staff group")
}
```

### WR-03: A context deadline inside the pacer wait is read as "maybe sent" (reminder lost, unconfirmed row kept, ritual day lost)

**File:** `xenobot/modules/showsup_worker.go:375-388`; `xenobot/modules/showsup_remind.go:280-295`;
`xenobot/modules/showsup_ritual.go:500-516`; root cause in `xenobot/utils/ratelimit/telegram_pacer.go:162-189`
**Issue:** `TelegramPacer.wait` returns the bare `ctx.Err()` (not `ErrRateLimited`) when the reserved slot lies beyond the caller's
deadline, and in that case no request is made. All three Phase 39 call sites classify that error as an unknown outcome:
- **Forward** (`showsup_worker.go:380-388`). The row is taken first. The earlier steps share the same 30 s `j.ctx`: a paced
  `getChatMember` can itself wait up to `MaxWait` (30 s) on the fleet pacer. If the forward's slot is past what is left, the
  forward returns `context.DeadlineExceeded` → `showsUpRemindDropStep("forward failed")`. The reminder is deleted although
  Telegram never received a request. This is not the shutdown loss AGENTS accepts: it happens with the process healthy, whenever
  the conversation pacer is busy.
- **Confirmation** (`showsup_remind.go:285-295`). The 12 s creation context is shared with the stamp, the paced `getChat` and the
  insert. A late slot lands in `default` → `showsUpRemindMadeCount++` and the row is *kept* with no confirmation. That is the case
  P39-06 calls worse than a lost tap.
- **Ritual send** (`showsup_ritual.go:508-516`). This is the `default` branch → `showsUpRitualKeep`, so the day's line is lost
  although nothing was sent.
**Fix:** Tell "the request was never issued" apart from "the request may have been issued". Add a Phase 39 wrapper (or a flag
argument to `chatPaced`) that records whether `call` was entered:
```go
func showsUpPaced(ctx context.Context, call func(context.Context) error) (err error, issued bool) {
    err = chatPaced(ctx, func(c context.Context) error { issued = true; return call(c) })
    return err, issued
}
```
Then treat `!issued` like `showsUpRateLimited` at all three sites: Restore the reminder, delete the unconfirmed row, give back the
ritual claim.

### WR-04: The remind path has no per-member throttle and amplifies onto the fleet-wide conversation pacer

**File:** `xenobot/modules/showsup_remind.go:150-201` (and `presence_reactions.go:270-272`)
**Issue:** Every newly added 🫡 makes two paced calls on `chatPacer`, which is fleet-wide (`xenobot:chat:pace:*`, 100 ms interval,
so 10 calls a second for *every* group's conversation replies, translations, rituals and reminders):
- a `getChat` (`showsUpRemindChat`);
- a private `sendMessage` (`showsUpRemindConfirm`).

Each add also holds the reaction handler goroutine for up to 12 s. The 5-per-member cap never binds when the member removes the 🫡
between adds (the remove deletes the row). The unique key never binds when each re-add follows a removal. Scenario: a member
script, or one fast thumb, toggles 🫡 on and off on one message about twice a second, giving about 4 paced calls a second. Two
such members take 80% of the fleet's conversation budget. Then:
- every group's conversation replies wait or are shed;
- rituals hit the pacer `MaxWait` and give back their claim;
- due reminders go to WR-03's lost path.

P39-06 chose "no cooldown" on purpose so that cancel-then-re-add works. This finding challenges that rationale: the cap,
unique-key, confirmation and pacer bounds it relies on do not bound add/remove cycles. It is not a contract breach.
**Fix (keeps cancel-then-re-add working):**
- cache the chat's `HasProtectedContent` for about 10 minutes (`presenceChatTag(chat)+"rmd:pc"`), so a re-add needs no `getChat`;
- add an hourly per-member, per-chat add budget through `chatReserveWith(client, chat, user, "rmd:b", 10, 200, 2000)` before the
  stamp. Over budget, shed silently (no row, no confirmation). The first few re-adds still work.

### WR-05: Any 400 on a banter send deletes an admin-added item, including 400s that are not about the file

**File:** `xenobot/modules/showsup_banter.go:150-159, 244-249`
**Issue:** `showsUpBanterRefused` is `Code == 400`, and every such answer (except reply-target-gone) deletes the item. Some 400s are
about the chat, not the `file_id`. For example: members may not send stickers or GIFs, and the bot is not an administrator, so
Telegram refuses the send with a rights error (unverified here whether that is a 400 or a 403). Then each bare sticker reply to the
bot deletes one more of the admins' items, and the cooldown is given back each time. Ten sticker replies empty the list the admins
built. This follows P39-12 literally ("any 400 ... deletes"), but the design marked the 400 semantics as unverified, and the
failure mode is silent loss of admin configuration.
**Fix:** Either:
- delete an item only on its second refusal within, say, 24 h (a small Redis counter `mb:bad:<id>`); or
- delete only when the description matches a file error (`wrong file identifier`, `file_id`, `wrong remote file`) and treat any
  other 400 as "fall through, keep the item".

## Info

### IN-01: A translation whose send outcome is unknown gives the latch back, so a second translation can be posted

**File:** `xenobot/modules/showsup_translate.go:276-283`
**Issue:** On any send error that is not a Telegram 4xx (a timeout, a 5xx, a dropped connection), `chatTranslateReleaseLatch` runs.
Telegram may already have posted the message, and then another member's 🤓 (or the same member's after 30 s) posts a second
translation. The reminder and ritual lanes keep their claim on an unknown outcome; translate does the opposite.
**Fix:** Release the latch only for `showsUpRateLimited(err)`, or for `!issued` with the WR-03 wrapper. Keep it otherwise.

### IN-02: The ritual job does not re-check its window when it runs

**File:** `xenobot/modules/showsup_ritual.go:376-423`
**Issue:** `showsUpRitualOffer` checks the window, but `chatRitualRun` does not. A job queued at 09:14 behind a full
`chatRitualQueue` (64 jobs, two workers, about 5 s each) can send at about 09:17, outside the 15-minute window. This is bounded at
a few minutes and is not a burst.
**Fix:** In `chatRitualRun`, call `showsUpRitualDue(showsUpNow(), chatClock(...), kind, chatID)` before the claim and skip (taking
no claim) when it is false or the day changed.

### IN-03: The ritual cursor wastes every other tick when exactly a page's worth of groups have a ritual on

**File:** `xenobot/modules/showsup_ritual.go:224-243`
**Issue:** With exactly 500 groups the page is full, so the cursor moves to the last ID. The next tick lists 0 rows and resets the
cursor. Every group is then looked at every 2 minutes, not every minute, which narrows the effective 15-minute window. This holds
for any multiple of 500.
**Fix:** When a page comes back empty and the cursor was not at the start, reset the cursor and list again in the same tick.

### IN-04: The "next morning" wording is inexact, and the planners' example of it is wrong

**File:** `xenobot/modules/showsup_remind.go:86-93`; `locales/*.yml` (`presence_help_msg`, `settings_pa_intro`, `settings_pa_hint`)
**Issue:** `showsUpRemindDue` picks the next 10:00 at least 6 h away. A tap from 00:00 up to and including 04:00 local is delivered
the same day at 10:00. A tap at 04:01 to 23:59 is delivered the next day at 10:00. The known-items note says a tap at 06:00 is
delivered the same morning; it is not (06:00 → tomorrow). "The next morning" is accurate except for taps after midnight, which a
reader would arguably still call "the next morning". The confirmation names the exact date and time, so the member is not misled.
**Fix:** None required. Optionally write "at 10:00 in the group's time zone, at least 6 hours later".

### IN-05: The Spanish `chat_help_msg` has 3 UTF-16 units of headroom

**File:** `locales/es.yml` (`chat_help_msg`)
**Issue:** Measured at 4093 UTF-16 units after removing tags and unescaping entities, against Telegram's 4096 limit. Phase 39
lengthened its `/forgetme` line. `TestChatHelpFitsOneMessage` holds the limit, but any later edit of the Spanish help will fail it.
**Fix:** Shorten one Spanish sentence now (for example the chime-in paragraph) to leave at least 100 units of headroom.

### IN-06: `TestShowsUpTextsFitEveryLocale` builds the translation message itself

**File:** `xenobot/modules/showsup_safety_test.go:253-287`
**Issue:** The test concatenates `showsup_translate_header_cut + "\n" + 1200 wide runes` instead of calling the production code
(`chatTranslateSend` composes `header+"\n"+translated`). The format is the same, `language_name` is the source production uses
(`chatLanguageName`), and the worst case is about 2,460 units, well under 4096. So the gap is harmless today. A future change to the
composer (a footer, a second header) would not be caught.
**Fix:** Extract `showsUpTranslateText(chatID, text, translated) string` from `chatTranslateSend` and measure that.

### IN-07: The loop's claim and stale-release writes are not counted in `chatJobs`

**File:** `xenobot/modules/showsup_worker.go:118-155`
**Issue:** `ReleaseStale` and `ClaimDue` run on `showsUpRecordContext` (`WithoutCancel`, 5 s) outside any `chatJobs` count.
`StopChat` therefore does not wait for them. A claim that commits while the shutdown closes the database leaves rows `acting`
until the 10-minute stale release. No reminder is lost or sent twice, so this only delays delivery. It is the same shape as the
Phase 38 follow-up loop.
**Fix:** None required. Optionally wrap the claim in `chatJobs.start()`/`finish()` and skip the claim when `chatDraining` is set
after the start.

### IN-08: Already-defended-elsewhere — the ritual reserves the same per-chat budget twice

**File:** `xenobot/modules/showsup_ritual.go:400-404`
**Category:** necessity
**Issue:** `chatReserveWith(client, chatID, 0, "rit:b", 2, 2, 300)` passes user ID 0, so the "user" key `rit:b:u:<chat>:0:<hour>`
and the "chat" key `rit:b:c:<chat>:<hour>` count exactly the same events with the same limit (`chat_run.go:259-279`). P39-17 says
"the chat slot is unused". The second `INCR` per ritual guards nothing the first does not.
**Fix:** Pass a chat limit that can never bind (for example `math.MaxInt64`). Better, add a variant that reserves only the user
and global units.

---

_Reviewed: 2026-12-02_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: deep_
