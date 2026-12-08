---
phase: 47-feature-discoverability-birthdays-milestones-and-full-parity
reviewed: 2026-12-08T21:43:03Z
depth: standard
files_reviewed: 68
files_reviewed_list:
  - AGENTS.md
  - Makefile
  - docs/src/content/docs/commands/presence/index.md
  - locales/en.yml
  - locales/es.yml
  - locales/fr.yml
  - locales/hi.yml
  - locales/id.yml
  - locales/pt.yml
  - locales/ru.yml
  - locales/uk.yml
  - migrations/20261209120000_add_birthdays_and_milestones.sql
  - xenobot/db/backup/backup.go
  - xenobot/db/backup/presence_community_test.go
  - xenobot/db/backup/roundtrip_test.go
  - xenobot/db/backup/testmain_test.go
  - xenobot/db/backup/types.go
  - xenobot/db/birthdays/repository.go
  - xenobot/db/birthdays/repository_test.go
  - xenobot/db/birthdays/testmain_test.go
  - xenobot/db/memberactivity/repository.go
  - xenobot/db/memberactivity/repository_test.go
  - xenobot/db/memberactivity/testmain_test.go
  - xenobot/db/migrations/community_migration_test.go
  - xenobot/db/milestones/repository.go
  - xenobot/db/milestones/repository_test.go
  - xenobot/db/milestones/testmain_test.go
  - xenobot/db/models/chat_member_activity.go
  - xenobot/db/models/chat_member_birthday.go
  - xenobot/db/models/chat_milestone.go
  - xenobot/db/models/chat_presence.go
  - xenobot/db/presence/community.go
  - xenobot/db/presence/community_test.go
  - xenobot/db/presence/repository.go
  - xenobot/db/presence/repository_test.go
  - xenobot/i18n/community_locale_test.go
  - xenobot/i18n/settings_locale_test.go
  - xenobot/modules/chat.go
  - xenobot/modules/chat_forget_test.go
  - xenobot/modules/chat_memory.go
  - xenobot/modules/chat_memory_test.go
  - xenobot/modules/chat_watch.go
  - xenobot/modules/memberreq_join.go
  - xenobot/modules/phase47_e2e_test.go
  - xenobot/modules/presence.go
  - xenobot/modules/presence_birthday.go
  - xenobot/modules/presence_birthday_parse.go
  - xenobot/modules/presence_birthday_parse_test.go
  - xenobot/modules/presence_birthday_test.go
  - xenobot/modules/presence_community.go
  - xenobot/modules/presence_community_apply_test.go
  - xenobot/modules/presence_community_birthday_test.go
  - xenobot/modules/presence_community_milestone_test.go
  - xenobot/modules/presence_community_welcomeback_test.go
  - xenobot/modules/presence_features.go
  - xenobot/modules/presence_features_test.go
  - xenobot/modules/presence_reactions.go
  - xenobot/modules/settings_phase33_test.go
  - xenobot/modules/settings_presence.go
  - xenobot/modules/settings_presence_community.go
  - xenobot/modules/settings_presence_community_test.go
  - xenobot/modules/settings_presence_test.go
  - xenobot/modules/showsup_ritual.go
  - xenobot/modules/showsup_stats.go
  - xenobot/modules/showsup_stats_test.go
  - xenobot/modules/showsup_worker.go
  - xenobot/modules/test_harness_test.go
  - xenobot/utils/xenopersona/factsheet.go
findings:
  critical: 1
  warning: 3
  info: 8
  total: 12
  necessity: 0
status: issues_found
---

# Phase 47: Code Review Report

**Reviewed:** 2026-12-08T21:43:03Z
**Depth:** standard
**Files Reviewed:** 68
**Status:** issues_found

## Summary

I reviewed the Phase 47 production code (`/features`, `/birthday` and its `bdy|v1` button, the birthday greeting cycle, milestones, welcome-backs, the `cb` settings page, the three new repositories, the migration, backup parity and retention), the eight locale diffs, and the new tests. I spent most of the time on the production code.

**What holds up:**
- **Locales:** placeholders and HTML tags match across all 8 languages. I checked this with a script against `en`.
- **Repositories:** the conditional SQL claims (`birthdays.ClaimYear`/`ReleaseYear`, `milestones.Observe`/`Release`, the `memberactivity` claim UPDATE) are correct, and their PostgreSQL concurrency tests are in `make test-postgres-integrity`.
- **Migration:** the DDL is idempotent (`ADD COLUMN IF NOT EXISTS`, `duplicate_object` DO block, `IF NOT EXISTS`). The CHECKs match the Go validators.
- **Backup:** reset and import delete the three tables' rows and keep them in step with the switches.
- **Shutdown and callback:** the shutdown path joins `StopChat` with no new drain. The button refuses a forged press before any I/O.
- **Settings page:** the `cb` page reads the database fresh before its "already stored" decision.

**What needs fixing:**
- **Critical:** one bug wipes an admin's `/setritual` topic binding when a welcome-back reply lands in a deleted or closed topic.
- **Birthday greeting:** a group-wide day claim is kept even when a member could not be confirmed or the 25-member listing cap was reached. Those members silently miss their greeting for the whole year.
- **Spanish and Portuguese dates:** the parser refuses "14 de marzo" / "14 de março", which is the form the bot itself writes back.
- **Forget marker:** the birthday greeting's forget check only catches a `/forgetme` that lands during the job. It does not cover a `/forgetme` whose birthday delete failed.

## Critical Issues

### CR-01: A welcome-back in a deleted or closed topic resets the group's ritual topic binding

**File:** `xenobot/modules/presence_community.go:447-453` (with `:654-657` and `:742-746`)

**Issue:** `communityPost` is shared by all three community posts. When the send fails with `chatIsThreadNotFound(err)`, it unconditionally runs `showsUpRitualClearThread(record, task.chatID, 0, 0)`, which is `presence.SetRitualThreadID(ctx, chatID, 0, 0)` (`xenobot/db/presence/showsup.go:98`). That writes `ritual_thread_id = 0` for the group.

For the birthday and milestone jobs this is the intended heal, because there `task.threadID` comes from `settings.RitualThreadID`. For the welcome-back job it is wrong: `task.threadID` is `chatMessageThreadID(msg)`, the forum topic of the *member's* message (`presence_community.go:656`), which has nothing to do with the ritual topic.

`chatIsThreadNotFound` also matches `topic_closed` / `topic closed` (`showsup_ritual.go:896-897`). So any welcome-back reply into a topic that an admin has closed, or that was deleted between the message and the post, silently erases the group's `/setritual` binding. After that, rituals, the digest, birthdays and milestones all post to General.

This is incorrect behaviour that loses admin configuration. Nothing in the tests or AGENTS.md describes it.

The heal is also unconditional for the ritual kinds: it clears the binding even if an admin re-bound the topic with `/setritual` between the settings read and the failed send.

**Fix:** heal only when the thread came from the stored ritual binding, and only while it still equals what was read.

```go
// chatRitualTask gains: threadFromSettings bool
case task.threadID > 0 && chatIsThreadNotFound(err):
    if task.threadFromSettings {
        record, cancel := showsUpRecordContext(ctx)
        defer cancel()
        if cur, rErr := presence.GetFresh(record, task.chatID); rErr == nil && cur.RitualThreadID == task.threadID {
            if healErr := showsUpRitualClearThread(record, task.chatID, 0, 0); healErr != nil { /* log IDs only */ }
        }
    }
    return showsUpRitualGiveBack, "thread not found"
```

The birthday and milestone runs set `threadFromSettings = true` where they assign `task.threadID = settings.RitualThreadID` (`:304`, `:569`). The welcome-back run never sets it. A compare-and-set UPDATE (`WHERE ritual_thread_id = ?`) in the repository would be better still. Add a welcome-back test that answers `400 TOPIC_CLOSED` and asserts that `ritual_thread_id` is unchanged.

## Warnings

### WR-01: One unconfirmed member, or more than 25 celebrants, loses birthday greetings for the whole year

**File:** `xenobot/modules/presence_community.go:313-345`, `:352-397`; `xenobot/db/birthdays/repository.go:154-168` (`birthdayListLimit` 25 at `presence_community.go:60`)

**Issue:** AGENTS.md says the per-member live check does this: "unknown skips and keeps the day claim open". The code keeps the day claim open only when *nobody* was claimed (`len(claimed) == 0 && unknownSeen`, `:317-320`).

When at least one celebrant is claimed and the post is sent, the job returns `showsUpRitualKeep`. The Redis day claim `rit:birthday:<yyyymmdd>` then stays for 36 h. That has two effects:

- **Unconfirmed members are dropped for the year.** A member whose `getChatMember` returned a 429, a 5xx, a timeout or a pacer shed, or whose year claim hit a DB error (`unknownSeen = true`), is never retried that day. From the next day on, `ListDue` no longer matches their month and day. They silently miss their greeting for the whole year.
- **Members past the listing cap are never seen.** `ListDue` is capped at 25 rows in user-ID order. The 26th and later celebrants of a day are never listed at all.

Both are permanent, unlogged losses, not a documented limit.

**Fix:** after a sent post (`end == showsUpRitualKeep && why == "sent"`), give the Redis day claim back without releasing the year claims when `unknownSeen` is true or `len(rows) == birthdayListLimit`. The year claims already stop anyone being greeted twice, so a re-run inside the 30-minute window greets only the remaining members. For example, return a new `showsUpRitualReleaseDayOnly` end, or `Del` the day key in place and return `Lost`. Then add a test with one member whose lookup fails next to a confirmed member, and one with 26 celebrants.

### WR-02: Spanish and Portuguese date input refuses the bot's own date format ("14 de marzo")

**File:** `xenobot/modules/presence_birthday_parse.go:211-221`; `locales/es.yml` and `locales/pt.yml` (`birthday_date: "{day} de {month}"`)

**Issue:** `birthdayParseNamed` accepts exactly two tokens, or three when the third is a four-digit year. "14 de marzo" splits into `["14", "de", "marzo"]`. The third token is not a year, so the parser returns `birthdayInvalid`, and "14 de marzo de 1990" (five tokens) is refused too.

That is the natural way to write a date in both languages, and it is the exact form the bot writes back in `birthday_view` / `birthday_set_done` (`{day} de {month}`). A Spanish or Portuguese member who copies the bot's own text, or writes the usual form, gets `birthday_invalid`. The usage hints work around this with the unnatural "14 marzo" / "14 março". No parse test covers a connector word.

**Fix:** before counting tokens, drop the connector tokens "de", "del" and "of". Optionally also drop a trailing "de <yyyy>". Add parse cases for "14 de marzo", "14 de março de 1990" and "March 14th, 1990".

```go
tokens = slices.DeleteFunc(tokens, func(t string) bool { return t == "de" || t == "del" || t == "of" })
```

### WR-03: The birthday greeting's forget check cannot catch a `/forgetme` whose birthday delete failed

**File:** `xenobot/modules/presence_community.go:305`, `:357`, `:391`; `xenobot/modules/chat.go:195-199`

**Issue:** The greeting checks the forget marker with `chatIsForgotten(ctx, client, chatID, userID, listedAt)`, where `listedAt` is the time of the listing. That function returns true only when the marker is at or after `listedAt`. So it fires only for a `/forgetme` that lands while the job is running.

The case the marker exists for is a `/forgetme` (or seen leave) whose `chatBirthdaysDeleteMember` failed. The member is told `chat_forgetme_failed`, the marker is written, and the row survives. That marker is always earlier than any later `listedAt`, so the next birthday greets the member anyway.

The reminder worker avoids this by comparing the marker with the row's `created_at` (AGENTS.md P39-19). `chat_member_birthdays` has no timestamp column, so the same check cannot be made.

**Fix:** add a `set_unix BIGINT NOT NULL DEFAULT 0` column, written by `birthdays.Set`, in a new migration. Then call `chatIsForgotten(..., row.SetUnix)` so a marker at or after the moment the date was saved suppresses the greeting and deletes the row. An existing row with 0 would mean "any marker counts".

A minimal alternative with no migration is to suppress the greeting while any marker exists (`sentAt <= 0` semantics). That costs a member who re-saves their date within the marker's 65 days one missed greeting, which errs toward privacy.

## Info

### IN-01: A welcome-back still names a member who ran `/forgetme` after the job was queued

**File:** `xenobot/modules/presence_community.go:730-758`

**Issue:** `chatCommunityWelcomeBackRun` posts the member's mention from `task.member` with no forget-marker re-check. The birthday path re-checks after its claim, but the welcome-back path does not. A `/forgetme` that arrives while the job waits on the queue or the pacer still gets a public "Welcome back, X".

**Fix:** call `chatIsForgotten(ctx, client, task.chatID, task.userID, sentAt)` with the message date carried on the task, right before `communityPost`, and treat true as a skip.

### IN-02: An activity row can be re-created right after a seen leave

**File:** `xenobot/modules/chat_memory.go:399-421`; `xenobot/modules/presence_community.go:694-722`

**Issue:** A seen leave deletes the member's activity row. It writes the forget marker only while memories or Remind are on. An unaddressed message already inside `communityActivityRecord` can pass the second forget check (no marker) after the delete and re-create the row, so the member's history survives the leave. The window is narrow.

**Fix:** also write the forget marker on a leave while Welcome-backs or Birthdays are on, as `chatRemindOn` widened it for Remind.

### IN-03: A queued welcome-back dropped at shutdown keeps the group's 3 h cooldown

**File:** `xenobot/modules/showsup_ritual.go:452-455`; AGENTS.md line 226

**Issue:** AGENTS.md says a post cut off by the shutdown gives back "the welcome-back's group cooldown". But `chatRitualWorker` returns early for a task it dequeues after `chatContext()` is cancelled, without running the job, so `xenobot:presence:{<chat>}:wb:cd` stays for 3 h. Nothing is sent twice, so this is harmless, but the documentation is inaccurate.

**Fix:** release the `wb:cd` key for a dropped `chatCommunityWelcomeBack` task, or reword the AGENTS.md sentence.

### IN-04: The Presence Main state does not count the three new switches

**File:** `xenobot/modules/settings_presence.go:434-500`

**Issue:** `settingsPresenceMainState` still counts only the earlier switches. A group with Birthdays, Milestones or Welcome-backs on, and nothing else, reads "Off" on Main.

**Fix:** add `stored.BirthdaysEnabled`, `stored.MilestonesEnabled` and `stored.WelcomeBackEnabled` to the counted list and update the "1..11" comment.

### IN-05: `/features` can advertise a disabled command when the disabled list cannot be read

**File:** `xenobot/modules/presence_features.go:111-114`

**Issue:** `disabling.GetChatDisabledCMDsCachedContext` returns no error (`xenobot/db/disabling/repository.go:81`), so a failed read becomes an empty list. The card then lists `/ask`, `/birthday` and the rest even where they are disabled. This contradicts the comment "Any read error is returned: the card never guesses."

**Fix:** use an error-returning variant and answer `features_unavailable` on an error.

### IN-06: `features_line_reactions` is wrong in the singular

**File:** `locales/en.yml` (`features_line_reactions`; the same in es, fr, hi, id, pt)

**Issue:** The line reads "I react with an emoji to {n} trigger words." With one rule it renders "1 trigger words". The ru and uk files avoid this with "слова-триггеры: {n}".

**Fix:** use the same count-after-colon form ("…trigger words: {n}") in every language, or a singular key.

### IN-07: The heal of the birthday and milestone topic is unconditional

**File:** `xenobot/modules/presence_community.go:447-453`

**Issue:** Even for the ritual kinds, the heal writes 0 without checking that the stored `ritual_thread_id` is still the one that failed. A `/setritual` done between the settings read (`:304` / `:569`) and the failed send is undone. This is covered by the CR-01 fix (compare before clearing).

**Fix:** see CR-01.

### IN-08: The generated docs show `/features` and `/birthday` as not disableable

**File:** `docs/src/content/docs/commands/presence/index.md:30-31`

**Issue:** Both descriptors set `Disableable: true` (`presence_reactions.go:122-134`). The docs generator detects only `AddCmdToDisableable(...)` (`scripts/generate_docs/parsers.go:155`), so the table shows ❌. The generator has the same limitation for `/unrollshort` and others, and the "Basic Usage" block also lost `/setritual` and `/unsetarchive`.

**Fix:** teach the generator to read `CommandDescriptor{Disableable: true}`, then regenerate.

---

_Reviewed: 2026-12-08T21:43:03Z_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
