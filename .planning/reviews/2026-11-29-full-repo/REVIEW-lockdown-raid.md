---
scope: lockdown*.go, raid*.go, autolockdown.go, aispam.go, aispam_jev.go, antiraid.go (xenobot/modules), plus the xenobot/db/lockdown repository functions they call
reviewed: 2026-11-29
depth: deep (call chains traced into xenobot/db/lockdown)
findings:
  critical: 0
  high: 0
  medium: 3
  low: 5
  total: 8
status: issues_found
---

# Lockdown / raid / aispam review (2026-11-29)

Every finding below was checked against the current source; anything I could not trace end to end was dropped.
Severity scale: critical / high / medium / low.

## Summary

The core lockdown invariants hold: a lockdown is only ended through `liftLockdownRow`
(restore first, then the conditional `BeginLift`), the worker's ban and unban read the live member
inside the paced unit, the marker `ban_until` keeps deliberate bans safe, every claim has a stale release,
the raid AI and image paths have their breakers and budgets in the documented order, and no message text
or token reaches a log. The problems I found are in the edges:

1. A join-request row lets a raider dodge the ban (LKR-01).
2. A race lets a lift finish while a ban that may have landed is never live-checked (LKR-02).
3. `/aispam` never looks at any text that starts with `/word`, and because the raid AI path hands such texts to `/aispam`, that is a complete AI-filter bypass (LKR-03).

The rest are low-severity races and design gaps.

---

### LKR-01 — medium — A pending join request lets a raider join through an open link and never be banned

**File:** `xenobot/modules/lockdown_guard.go:521-551` (`lockdownExistingJoin`); interacts with
`lockdown_guard.go:344-388` (`lockdownOnJoinRequest`) and `lockdown_worker.go:369-400` (`lockdownDeclineOne`).

**What is wrong.** The guard deduplicates by the `(lockdown_id, user_id)` row alone. The function only treats
"a request row met by a member or service join" as a different event when the row is already in a finished state
(`row.JoinPath == request && rec.Path != request && finished`, line 526). If the request row is still `pending`
or `acting` (the worker has not declined it yet), the code falls through to `fresh || !finished`
(line 540). That branch returns `(letIn=false, done=true)`, so the guard ends the update and writes no ban row.
The worker then declines the request: the decline answers "gone" or succeeds, and the row becomes `declined`.
Nobody ever bans the member who is now in the group. At the lift, `declined` rows are neither unbanned nor
reported.

**Failure scenario.** During an active lockdown, which is when the lockdown pacer is backed up with bans, so the
row stays pending for a long time:
1. A raider sends a join request. It is recorded as a pending request row.
2. The same account joins at once through an ordinary invite link that has no approval.
3. The `chat_member` join gets verdict ban, finds the pending request row and is "handled".
4. The raider stays in the group (muted by the locked defaults during the lockdown) and is a normal member after the lift.

This defeats the "every self-join is removed" rule.

**Minimal fix.** In `lockdownExistingJoin`, handle a request-path row met by a member or service join before the
generic dedupe branch, whatever its state:
- **Pending:** convert it in place to the join with one conditional update (`state = pending AND join_path = request`):
  set `join_path`, `ban_until`, the performer and the link, as `ReclaimJoin` does, but allow `pending` as a from-state
  for request rows only.
- **Acting** (decline in flight): return `done=false`, so the loop looks again once the worker moves the row,
  or wake the worker and retry.
- **Exempt verdict:** keep the existing pending→exempt move.

**Confidence:** high on the code path; medium on Telegram letting a requester join through a non-approval link
(the Bot API does not forbid it).

---

### LKR-02 — medium — A lift can finish while a `ban_failed` row whose ban may have landed is never live-checked

**Files:** `xenobot/db/lockdown/repository.go:27-32` (`unfinishedJoinerStates`, which has no `ban_failed`),
`xenobot/modules/lockdown_worker.go:513-560` (`lockdownProcessLift`: `RouteUncertainBans`, the unban loop, then
`FinishLift`), `lockdown.go:619-624` (inline lift), `lockdown_worker.go:440-446` (final ban failure →
`ban_failed`), `lockdown_response.go:162-166,225-247` (`restoreJoiner` puts a row claimed from `ban_failed` back
to `ban_failed`).

**What is wrong.** `RouteUncertainBans` is the only step that moves `ban_failed` rows, whose 5xx or timeout may still
have banned the user, into the lift's live-checked unban. It runs once at the start of a lift cycle.
`FinishLift` only waits for `pending/acting/banned/unbanning`. A row can become `ban_failed` after the
route step but before `FinishLift`:
- On another replica, `lockdownBanOne` claimed the row while the lockdown was active and its third failure lands (`acting → ban_failed`).
- `lockdownResponseBanOne` was holding a row claimed from `ban_failed` and restores it.

In `lockdownProcessLift` that window covers the whole paced unban loop (up to 50 rows, minutes under load). Once
`FinishLift` wins, the lockdown is `lifted`, nothing lists it again, and the row keeps its possible 330-day marker ban.

**Failure scenario.**
1. Replica B is banning joiner J and gets a 502 on the third attempt.
2. Meanwhile replica A has already run `RouteUncertainBans` for the lift and is unbanning other rows.
3. B writes `ban_failed`.
4. A's `FinishLift` succeeds.

J, possibly an innocent self-joiner, stays banned for 330 days after the lift. The tally does not mention them,
because `ban_failed` is not counted in `lockdownPostTally`.

**Minimal fix.** Add `models.JoinerStateBanFailed` to the states `FinishLift` treats as unfinished. This is safe
because `RouteUncertainBans` converts every non-request `ban_failed` row at the start of each lift cycle. Or run
`RouteUncertainBans` and `FinishLift` in one transaction (route, then the conditional finish).

**Confidence:** high (the window is real and only needs a final failed attempt to land in it).

---

### LKR-03 — medium — Spam that starts with "/word" is never judged by `/aispam`, and the raid AI path defers to `/aispam`, so it is not judged at all

**Files:** `xenobot/modules/aispam.go:222` and `228-243` (`aispamEligible` / `aispamIsCommandForBot`),
`xenobot/modules/raid_ai.go:274-276` (`aispamWillJudge` early return in `raidAIWatchText`).

**What is wrong.** `aispamIsCommandForBot` treats any text or caption whose first field is `/` followed by at least
one character, with no `@` addressee, as "one of this bot's own commands". It never checks that the bot registers
the word (`helpers.IsBotCommand`, which command deletion uses). A command the bot really handles already ends
the update at group 0, so any slash text that reaches group 3 was handled by no command. Skipping it is therefore
never right.

In a chat with `/aispam` on, `raidAIWatchText` sees `aispamWillJudge == true` and returns without
enqueueing (D-03 "leave it to /aispam"). `/aispam` then drops the message as a command.

**Failure scenario.** In a group with `/aispam` on, a spammer posts `/x Join https://scam.example for free crypto`,
or a photo captioned `/promo …`.
- Neither TypeSafe path sees it, so nothing is deleted.
- The message never feeds the AI burst counter.
- A wave of such messages from new accounts cannot trip the AI lockdown trigger.

**Minimal fix.** In `aispamIsCommandForBot`, return true only when the name is registered for this bot
(`helpers.IsBotCommand(name)`, plus the `@thisbot` check). Simpler still, drop the command carve-out, because a
handled command never reaches group 3.

**Confidence:** high.

---

### LKR-04 — low — The worker can place a marker ban after the lift has already restored the permissions

**File:** `xenobot/modules/lockdown_worker.go:408-430` (`lockdownBanOne`).

**What is wrong.**
- `ListPendingFresh` only lists rows of active lockdowns, and `ClaimJoiner` moves the row to `acting`.
- After that, the paced unit (it can wait up to `MaxWait` 60 s × retries for a slot during a raid) bans with no check that the lockdown is still active.
- `lockdownResponseBanOne` re-reads the lockdown inside its paced unit for exactly this reason (`lockdown_response.go:198-209`); the worker ban does not.

**Failure scenario.**
1. The worker claims joiner J.
2. An admin runs `/unlockdown`, which restores the permissions and records the lift.
3. The worker's slot arrives and it bans J with a 330-day marker.
4. The next lift cycle unbans J, unless LKR-02 hits.

AGENTS.md states that joiners still pending when the lift starts are never banned. An `acting` row is in the
same position in practice, and the user is removed from a group that is already open.

**Minimal fix.** Inside the paced closure, before `BanChatMemberWithContext`, read `lockdown.GetFresh(row.LockdownID)`.
When it is no longer active, return nil with a flag and move the row `acting → cancelled` (or back to `pending`,
which the lift then cancels).

**Confidence:** high.

---

### LKR-05 — low — A lift path restores a stale row's permissions without re-checking that the row is still active

**Files:**
- `xenobot/modules/lockdown.go:585-608` (`liftLockdownRow`: `getChat` comparison, then `setLockdownPermissions(row.PrePermissions)`, then `BeginLift`).
- `lockdown_alert_callbacks.go:308-345` (Lift Confirm: `ld` read at the top of the callback, then a live `getChatMember`, then `liftLockdownRow`).
- Same pattern: `lockdown_start.go:168-181`.

**What is wrong.** "Restore first, record after" assumes the row is still the chat's active lockdown when the
restore is sent. Nothing re-checks that between the caller's read and the restore. The stale window is:
- Alert Lift Confirm: up to the live member lookup (5 s) plus `getChat` (10 s).
- `/unlockdown` and the settings menu: the `getChat` comparison.

If another admin lifts lockdown A and someone starts a new lockdown B in that window, the stale caller restores
A's `pre_permissions`. That undoes B's lock. Then its `BeginLift(A)` loses, so it answers "already lifted",
and B stays recorded active while the group is open. The guard keeps banning joiners into an unlocked group.

Related: in `startLockdownRow`, when both `ConfirmLocked` calls fail with a database error, the
"lifted during the lock" check (`if err == nil && !confirmed`) is skipped. A lock that landed after an
`/unlockdown` of the unconfirmed row then stays in place with no active lockdown, and nothing ever restores it.

**Minimal fix.**
- In `liftLockdownRow`, re-read `lockdown.GetFresh(row.ID)` right before `setLockdownPermissions`, and return `lockdownLiftLost` without restoring when it is not active. This leaves only a sub-second residue.
- In `startLockdownRow`, when `ConfirmLocked` fails twice, still call `lockdownLiftedDuringLock` (it reads the row and acts only on lifting or lifted).

**Confidence:** high on the code; low likelihood (needs a lift plus a new lockdown inside seconds).

---

### LKR-06 — low — `/aispam` pool uses `sync.WaitGroup` with an `Add` that can race the drain's `Wait`

**File:** `xenobot/modules/aispam.go:434` (`aispamInFlight sync.WaitGroup`), `497-515` (`aispamEnqueue`: `Add(1)`
then the draining check), `530-547` (`DrainAISpamChecks`: `Wait` in a goroutine).

**What is wrong.**
- `aispamEnqueue` calls `Add(1)` before it reads `aispamDraining`, so an update that arrives during the drain still calls `Add` after `Wait` started.
- Go forbids a positive `Add` on a zero counter concurrent with `Wait`. When the last in-flight check's `Done` takes the counter to zero while such an `Add` happens, `WaitGroup` panics in `Done` ("sync: WaitGroup misuse: Add called concurrently with Wait").
- That panic is caught only by the outer `aispamWorker` recover, which ends that worker's loop. The waiter is never released, so the drain runs to its 9 s timeout.
- The raid pool was moved to `raidPostTracker` for exactly this reason (see the comment on `raidAIJobs`). `/aispam` still uses the `WaitGroup`.

**Failure scenario.** A busy group during shutdown: a message lands in `aispamEnqueue` just as the last running
check finishes, so the drain hangs its full 9 s and a worker goroutine dies. This happens only at shutdown, so the
impact is time-budget and log noise only.

**Minimal fix.** Replace `aispamInFlight` with a `raidPostTracker` (`start`/`finish`/`idleChan`), keeping the same
"count first, then read the flag" order.

**Confidence:** medium (the panic needs exact interleaving; the misuse itself is certain).

---

### LKR-07 — low — "Ban N recent joiners" can permanently ban members an admin added in the 10 minutes before the lock

**Files:** `xenobot/modules/lockdown_recent.go:58-104,181-218` (the tracker stores every join with no performer),
`lockdown_alert.go:213-249` (`lockdownBurstSnapshot` saves them as `pre` burst rows),
`xenobot/db/lockdown/burst.go:96-128,146-221` (exclusions are approved users, the bot, and exempt *joiner* rows only),
`lockdown_response.go:78-90` (`decideLockdownResponseBan` bans any member, restricted or left status).

**What is wrong.**
- The join guard exempts people a live admin added, but only for joins after the lock, through the joiner rows.
- The pre-lockdown tracker records joins without the performer, so a member (or a moderation bot) an admin added minutes before a join-surge or flood trigger becomes a `pre` burst row.
- That row is counted in N and queued, then banned with no end date. Only approved users and live admins are skipped.
- The raid join counter itself refuses to count admin-added joins as raid evidence (`raidJoinCounts`). The burst built from the same moment does not apply that rule.

**Failure scenario.**
1. An admin adds a new moderator account or helper bot.
2. A join surge locks the group two minutes later.
3. Another admin presses "Ban N recent joiners" to clear the raid.

The helper is banned for good. Nobody is told why it was included: the sample shows at most 10 accounts.

**Minimal fix.** Store the performer verdict in the tracker entry (an `x` flag set when `decideLockdownJoin`, or
`raidJoinCounts`, would have exempted or not counted the join), and skip those entries in
`lockdownBurstSnapshot`, or save them already `skipped/let_in`.

**Confidence:** high on the code path. This is a design gap; AGENTS.md does not promise this exemption.

---

### LKR-08 — low — Raid-only TypeSafe text checks have no hourly budget, and `/aispam`'s description fetch ignores the pool context

**Files:** `xenobot/modules/raid_ai.go:587-603` (`raidAIProcessText`: breaker only, no budget),
`aispam.go:740-768` (`aispamChatDescription`: `b.GetChat(chatID, nil)` with no context).

**What is wrong.**
- The image path is bounded per account, per chat and per fleet per hour (D-20, WR-01). The raid-only text path, which runs even in chats that never enabled `/aispam`, is bounded only by the 4-worker pool and the per-chat breaker, which counts failures, not successes.
- An attacker with many fresh accounts posting links in groups with `/aispam` off makes one TypeSafe call per message, around the clock, at pool throughput. Unlike images, there is no allowance to exhaust.
- Separately, `aispamChatDescription` makes a Telegram call that does not derive from `aispamContext()`, so `DrainAISpamChecks`' cancel does not cut it. A hung `getChat` keeps a worker until the HTTP client timeout, and the drain hits its 9 s limit.

**Failure scenario.** A raid of new accounts in many groups posts link spam. TypeSafe spend grows linearly with the
messages, with no per-hour ceiling, because successful calls never trip anything.

**Minimal fix.**
- Reserve a unit through the stateless `raidAIBudgetTake` (per account, per chat, global, like `raidAIReserveBudget`) before `aispamJevDecide` in `raidAIProcessText`.
- Pass `aispamContext()` into `b.GetChatWithContext` in `aispamChatDescription`.

**Confidence:** high on the facts; the budget part is a design judgement (AGENTS.md only specifies budgets for images).

---

## Checked and found sound (not findings)

- `startLockdownRow` concurrency (partial unique index), the unconfirmed-row settle and `lockdownLiftedDuringLock` in its normal path.
- The raw-permission round trip.
- The worker and lift live checks (`isLockdownBan` with 2 s tolerance; deliberate bans kept).
- `ReleaseStaleClaims` routing.
- Alert copy claim, sync and close state machine, and the reminder seq logic.
- `lockdown|` callback authority (copy row bound to the pressed chat, cards bound to the copy, live `getChatMember`).
- The ban run's fresh approvals and lockdown re-read before each account and inside the paced unit.
- Raid counters and scripts (hash tags, caps, TTLs), and the fire latch and lift quiet period.
- `raidAIEnqueue` / `raidAIFireAsync` counter-before-flag ordering.
- The image path's album gate, latch, cache, breaker-before-budget and per-chat singleflight key.
- Token scrubbing in `downloadTelegramFileBytes` and `raidAIScrub`, and the no-redirect clients.
- No message text in logs.

_Reviewer: Claude (gsd-code-reviewer)_
