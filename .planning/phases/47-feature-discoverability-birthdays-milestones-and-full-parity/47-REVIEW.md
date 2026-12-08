---
phase: 47-feature-discoverability-birthdays-milestones-and-full-parity
reviewed: 2026-12-08T22:19:33Z
depth: standard
iteration: 2
diff_base: 13eb16f
files_reviewed: 16
files_reviewed_list:
  - AGENTS.md
  - Makefile
  - migrations/20261209130000_add_birthday_set_unix.sql
  - xenobot/db/birthdays/repository.go
  - xenobot/db/birthdays/repository_test.go
  - xenobot/db/migrations/birthday_set_unix_migration_test.go
  - xenobot/db/models/chat_member_birthday.go
  - xenobot/db/presence/showsup.go
  - xenobot/db/presence/showsup_test.go
  - xenobot/modules/presence_birthday_parse.go
  - xenobot/modules/presence_birthday_parse_test.go
  - xenobot/modules/presence_community.go
  - xenobot/modules/presence_community_birthday_test.go
  - xenobot/modules/presence_community_welcomeback_test.go
  - xenobot/modules/showsup_ritual.go
  - xenobot/modules/chat_memory_test.go
findings:
  critical: 0
  warning: 1
  info: 6
  total: 7
  necessity: 0
status: issues_found
---

# Phase 47: Code Review Report (re-review of the review fixes)

**Reviewed:** 2026-12-08T22:19:33Z
**Depth:** standard
**Files Reviewed:** 16
**Status:** issues_found

## Summary

I re-reviewed the five commits after `13eb16f` (`0eafbc9` CR-01, `593cb86` WR-01, `c171a12` WR-02, `0c45f3f` WR-03, `182759e` test-only mutex). I read `47-REVIEW.iter2.md` and `47-REVIEW-FIX.md` first, then checked each fix against the current source, its tests and the AGENTS.md sentences it changed. The targeted tests pass (`TestBirthdayParse`, `TestBirthdayGreeting`, `TestBirthdayGreetingRetriesRemaining`, `TestBirthdayGreetingForgetMarkerAgainstSavedTime`, `TestCommunityThreadHealGuard`, `TestClearRitualThreadIf`, `TestBirthdaySetUnixMigrationStatements` and the birthdays repository tests).

**The four iteration-1 findings are closed:**

- **CR-01: closed.** The heal now runs only when `task.threadFromSettings` is set (`presence_community.go:470`). Only the birthday run (`:306`) and the milestone run (`:593`) set it, never the welcome-back run. The heal is the conditional `presence.ClearRitualThreadIf` (`showsup.go:112-130`): one `UPDATE ... WHERE chat_id = ? AND ritual_thread_id = ?`, with the `chat_presence:<chat>` cache key dropped only when a row changed. A `/setritual` made during the post is never undone, which also covers iteration-1 IN-07. The case of a stale cached thread ID is safe too, because the compare simply fails.
- **WR-01: closed for the cases it names.** After a sent post, the day claim is deleted when `unknownSeen` is set or the listing hit `birthdayListLimit` (`:338-342`). The delete runs after the post and on a shutdown-proof context. `chatRitualProcessTask` does nothing more for `Keep`, so nothing re-takes the claim. Year claims stay, and `ListDue` excludes `last_greeted_year = year` (`repository.go:166`), so a retry names only the members still waiting. `showsUpTake` (`SET NX`) still allows only one run per replica set. Cyclomatic complexity of `chatCommunityBirthdayRun` counts to 18.
- **WR-02: closed, and no new ambiguity.** The connectors `de`/`del`/`of` are dropped only on the named path. Numeric input without spaces never reaches it. `03 de 04` reduces to `["03","04"]`, has no month name, and stays `invalid` (it was `invalid` before as `03 04`). No locale's `birthday_month_*` spelling equals a connector (I checked with grep). The year is still read and discarded.
- **WR-03: closed for the case it names, and the migration is sound.**
  - The migration file is new, sorts last, and is one idempotent `ADD COLUMN IF NOT EXISTS set_unix BIGINT NOT NULL DEFAULT 0` with no transaction control.
  - The model has `not null` and no default tag.
  - The table stays outside backup, export, import and copy.
  - `TestBirthdaySetUnixMigrationPostgres` is in the `make test-postgres-integrity` `-run` list, and its package is in the target.
  - `Set` writes `set_unix` on insert and on conflict update.
  - The greeting compares the marker with `row.SetUnix` before the lookup and again after the claim.

**What needs attention:**

- **Warning (WR-01 below):** the WR-03 design has one regression. The forget marker is also written by `/memories` Clear all, and that path deliberately keeps the birthday row. Since the greeting now honours the marker against `set_unix`, Clear all now silently suspends the member's birthday greeting for up to 65 days. That contradicts the P47-07 owner decision ("`/memories` Clear all is unchanged", which AGENTS.md still states in two places), the Clear all prompt text and the "I will greet you on that day" reply.
- **Info (six items):** residual paths of the day-claim give-back, a rolling-deploy and clock-skew edge of `set_unix`, a remaining read/write race in the test log hook, and the ritual lane's own heal, which is still unconditional (pre-existing, not touched by the fixes).

## Warnings

### WR-01: `/memories` Clear all now silently suspends the birthday greeting, contradicting P47-07 and the user-facing texts

**File:** `xenobot/modules/presence_community.go:378`, `:412`; `xenobot/modules/chat_memory.go:470-476` (`chatForgetMemberStrict`); `AGENTS.md:2038` vs `AGENTS.md:4280` and `AGENTS.md:8443`; `locales/en.yml:2695` (`birthday_set_done`), `:2968` (`memories_clear_ask`)

**Issue:** The `/memories` Clear all path writes the forget marker first (`chatMarkForgottenStrict`). It then deletes notes, follow-ups and reminders, and on purpose not the birthday. AGENTS.md:831 says it "stays at three deletes ... because the inspector shows only those", and P47-07 at AGENTS.md:4280 and :8443 says "`/memories` Clear all is unchanged".

Before WR-03, the greeting compared the marker with the listing time, so Clear all had no lasting effect on birthdays. Now `communityBirthdayClaimAll` calls `chatIsForgotten(..., row.SetUnix)`. Any member whose date was saved before the Clear all is therefore skipped by every greeting until the marker expires (`chatForgetMarkerTTL`, 65 days):

- Nothing tells the member.
- `/birthday` still shows the date.
- `birthday_set_done` promised "I will greet you on that day".
- The Clear all prompt (`memories_clear_ask`) names only notes, follow-ups and reminders.

The fixer recorded this as a "stated limit" at AGENTS.md:2038. That sentence now contradicts the two P47-07 sentences, which still say Clear all is unchanged. It also changes an owner decision without the owner. The intended case (a `/forgetme` whose birthday delete failed) is narrow. The Clear all case is an ordinary user action, and it now has a silent, user-visible effect.

**Fix:** Pick one consistent behaviour and update every place that states it:

1. **Preferred:** make Clear all keep birthdays out of the marker's reach. For example, let the birthday greeting honour only a marker written by `/forgetme` or a seen leave. One way is a second key or a flag value written by `chatForgetMemberAt` and the `/forgetme` handler but not by `chatForgetMemberStrict`. Clear all is then truly "unchanged" for birthdays, as P47-07 says.
2. Or have `chatForgetMemberStrict` also delete the birthday (`chatBirthdaysDeleteMember`). In that case update `memories_clear_ask` and `memories_cleared` in all 8 locales, P47-07 and AGENTS.md:831/:4280/:8443, so the member is told the birthday goes too. This changes an owner decision, so it needs the owner's confirmation.

Either way, add a test: save a date, run `/memories` Clear all, reach the birthday, and assert the documented outcome.

## Info

### IN-01: A forget-marker read error still drops a celebrant for the year (residual of WR-01)

**File:** `xenobot/modules/presence_community.go:378-380`, `:412-415`; `xenobot/modules/chat_memory.go:497-501`

**Issue:** `chatIsForgotten` fails closed: on a Redis read error it returns true. The greeting then does `continue` without setting `unknownSeen`. A member whose marker read timed out (`chatRedisTimeout`) is treated as deliberately skipped. If nobody else is claimed, the job returns `Keep, "nobody to name"`, and if others are claimed the day claim is not given back. Either way that member silently misses their greeting for the year. This is the same loss WR-01 fixed for an unconfirmed `getChatMember`.

**Fix:** Distinguish "marker read failed" from "marker present", for example with a small variant that returns `(forgotten, unknown bool)`, and set `unknownSeen = true` for the failure. Failing closed (no greeting now) stays as it is.

### IN-02: The day claim is kept after an unknown send outcome, and after a capped listing in which nobody was claimed

**File:** `xenobot/modules/presence_community.go:318-325`, `:336-342`

**Issue:** The give-back runs only for `why == "sent"`. Two cases are left out:

- **Unknown send outcome.** On `"send outcome unknown"` (`Keep`), the year claims are kept. Giving the day claim back would therefore never greet anyone twice, but unconfirmed or capped celebrants are still dropped for the year.
- **Capped listing, nobody claimed.** A listing that hit `birthdayListLimit` but claimed nobody, with no unknown (every listed row a bot or held back by a forget marker), returns `Keep, "nobody to name"`. The members past the cap are then never listed. With WR-03, rows held back by a marker stay in `ListDue` (ordered by `user_id`) for the marker's whole life, so they can keep occupying the first slots.

Both cases are unlikely, but they are the same permanent, unlogged loss the fix addresses.

**Fix:** Release the day claim whenever `end == showsUpRitualKeep && (unknownSeen || len(rows) >= birthdayListLimit)`, whatever `why` is. Also release it in the `len(claimed) == 0` branch when `len(rows) >= birthdayListLimit`. A longer-term option is to exclude marker-held rows in the listing loop, so the cap is not spent on them.

### IN-03: A date saved through a replica on older code, or across a clock skew, can be held back by an earlier marker

**File:** `xenobot/db/birthdays/repository.go:95`, `:99`; `xenobot/modules/chat_memory.go:462`; `migrations/20261209130000_add_birthday_set_unix.sql`

**Issue:**

- **Rolling deploy.** During a rolling deploy, an older replica's `birthdays.Set` inserts without `set_unix`, so the column defaults to 0. On conflict it updates only `birth_month` and `birth_day`, so `set_unix` keeps its old value. A member who ran `/forgetme` (or Clear all, see WR-01) and then re-saved their date on an old replica is held back for up to 65 days, although `/birthday` said "saved".
- **Clock skew.** The marker is `max(time.Now(), msg.Date)` on the replica that wrote it, while `set_unix` is `time.Now()` on the replica that ran `/birthday`. A skew of a few seconds between hosts, or a save in the same second as the forget (`at >= set_unix`), holds the greeting back in the same way.

Both windows are narrow. Neither is in the AGENTS.md rolling-deploy caveats.

**Fix:** Document the rolling-deploy caveat beside the other Phase 47 ones. For the skew, compare with a small margin (`at > set_unix`), or write the marker and `set_unix` from the same clock source.

### IN-04: The test log hook still races between a late `Fire` and the unlocked read of `lines`

**File:** `xenobot/modules/chat_memory_test.go:358-374` (readers at `:350`, `chat_hygiene_test.go:25-37` and its callers, `showsup_safety_test.go:44`)

**Issue:** The new mutex serialises concurrent appends, which closes the reported writer/writer race. The readers, however, range over `lines` without the lock, right after `hook.off.Store(true)`. A `Fire` that passed the `off.Load()` check just before the store can still append while a reader iterates, which is a read/write race the `-race` detector can report. The hooks are also never removed from logrus, so every hook stays on the global hook list for the rest of the binary.

**Fix:** Take the lock for the `off` check and the append together. Give the hook a `snapshot()` that copies `lines` under the lock, and have the readers use it. Optionally replace `logrus.AddHook` with a hook set that `t.Cleanup` restores.

### IN-05: The ritual and digest lane's own topic heal is still unconditional

**File:** `xenobot/modules/showsup_ritual.go:929-936`

**Issue:** `chatRitualSend` still heals a missing topic with `showsUpRitualClearThread(record, task.chatID, 0, 0)`, an unconditional `SetRitualThreadID(0)`. This is the race CR-01 fixed for community posts: a `/setritual` made between the ritual's settings read and a failed send is reset to General.

Also, `chatIsThreadNotFound` matches `topic_closed`. A topic an admin only closed temporarily therefore loses the `/setritual` binding on the next ritual, digest, birthday or milestone post. The new AGENTS.md sentence at :2038 states this behaviour for community posts too ("a deleted or closed topic ... heals it to 0").

This code predates Phase 47 and is out of the fix scope.

**Fix:** Use `communityClearThread` (`ClearRitualThreadIf(ctx, chatID, task.threadID)`) in `chatRitualSend` as well. Decide with the owner whether a *closed* topic should heal at all, or only give the claim back.

### IN-06: The WR-03 migration comment and AGENTS.md overstate the seen-leave case

**File:** `migrations/20261209130000_add_birthday_set_unix.sql:2-3`; `AGENTS.md:2038`

**Issue:** Both say a seen leave whose birthday delete failed still holds the greeting back. A seen leave writes the marker only while the group's memories or Remind are on (`chatForgetMemberAt`, `chat_memory.go:402-404`). Otherwise there is no marker, and a surviving row is caught only by the live lookup, which reads "gone" and deletes the row. That lookup is the real guard for a leave, so the behaviour is fine, but the wording is wider than the code. The migration file is now immutable (checksums), so only AGENTS.md can be corrected.

**Fix:** In AGENTS.md:2038, say that a seen leave is caught by the live `getChatMember` (gone deletes the row), and by the marker only where memories or Remind write one.

---

The Warning is a regression introduced by the WR-03 fix and is in fix scope. All Info items are outside the four iteration-1 findings. IN-05 is pre-existing code, and IN-01 and IN-02 are residual paths that the WR-01 fix did not claim to cover.

_Reviewed: 2026-12-08T22:19:33Z_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
