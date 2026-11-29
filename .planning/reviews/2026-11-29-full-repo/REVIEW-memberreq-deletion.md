---
scope: member requirements, member deletion, deletion core/worker/batcher, command deletion
reviewed: 2026-11-29
depth: deep
files_reviewed_list:
  - xenobot/modules/memberreq.go
  - xenobot/modules/memberreq_ai.go
  - xenobot/modules/memberreq_ai_breaker.go
  - xenobot/modules/memberreq_ai_budget.go
  - xenobot/modules/memberreq_ai_latch.go
  - xenobot/modules/memberreq_enforce.go
  - xenobot/modules/memberreq_fixed.go
  - xenobot/modules/memberreq_held.go
  - xenobot/modules/memberreq_join.go
  - xenobot/modules/memberreq_limits.go
  - xenobot/modules/memberreq_lookup.go
  - xenobot/modules/memberreq_notice.go
  - xenobot/modules/memberreq_rules.go
  - xenobot/modules/memberreq_settings.go
  - xenobot/modules/memberreq_unmute.go
  - xenobot/modules/memberreq_warned.go
  - xenobot/modules/memberreq_watch.go
  - xenobot/modules/member_deletion.go
  - xenobot/modules/member_deletion_batcher.go
  - xenobot/modules/deletion_apply.go
  - xenobot/modules/deletion_bot.go
  - xenobot/modules/deletion_kinds.go
  - xenobot/modules/deletion_right.go
  - xenobot/modules/deletion_schedule.go
  - xenobot/modules/deletion_service.go
  - xenobot/modules/deletion_worker.go
  - xenobot/modules/command_deletion.go
  - (traced) xenobot/db/memberreq/holds.go, xenobot/db/memberreq/settings.go
  - (traced) xenobot/db/deletion/queue.go, xenobot/db/deletion/rules.go
  - (traced) xenobot/modules/captcha.go (finishCaptchaPass), captcha_web.go, pins.go, bans.go (kickMemberContext)
findings:
  medium: 1
  low: 3
  total: 4
---

# Review: member requirements and deletion

Adversarial pass over the member requirements executor, watcher, join entry, held release,
"I fixed it", lookups, AI rule (breaker, latch, budgets, flights), and the deletion core,
worker, self-destruct batcher, edit rule and command deletion. Every finding was traced
through the real call path; anything that could not be substantiated was dropped.

Checked and found sound (no finding): hold claim / reclaim conditional SQL and the
"one winner" property; the 90 s job vs 2 min StaleClaim margin; WR-02 defer and sticky-unknown
subtraction; WR-03 / SEC-02 re-read after slow lookups; D-29 names-bound bit drop; the D-22 gate
always reading the bot's standing fresh; singleflight leader panic recovery; AI gate release on
every path; bounded maps (breaker, latch, warn gates, warm backoff, pin notes); the cap Lua script
(hash-tagged keys); deletion `ClaimDue`/`Complete`/`Release` token discipline and earliest-wins
upsert; worker release-free of unsettled rows on a detached context; Staff Group refusal on every
deletion path (`deletionAct`, `Schedule`, `ScheduleBatch`, worker); the batcher's
rule/latch/ceiling/pin screens; all `ext.ContinueGroups`-preset watchers.

---

## MRD-01 (medium): a requirement mute can be left in place with no notice, no button and no retry path

**Files:** `xenobot/modules/memberreq_enforce.go:503-523` (`memberReqSendFailed`, mute branch),
`xenobot/modules/memberreq_notice.go:291-321,447-470` (`memberReqNoticeSend` on the job context,
`memberReqUndeliveredMute`), `xenobot/modules/memberreq_watch.go:531-542` (`StopMemberReqJobs`).

**What is wrong.** Two paths end with a member who carries the requirement mute marker but has
never been shown the "I fixed it" notice, and nothing in the system will ever retry:

1. *Unknown restrict answer + unreadable live record.* `memberReqSendStep` sends
   `restrictChatMember`; on a non-refusal error (5xx, transport error, timeout, or the job context
   being cancelled mid-request) `memberReqSendFailed` reads the live record **on the same job
   context**. If that read fails, it only logs and returns `memberReqNotApplied`, leaving the hold
   pending. The comment says "an unreadable record leaves the hold pending for the reclaim, which
   checks the marker first", but the reclaim (`memberReqPriorHold` → `ReclaimStaleHold`) only runs
   when the member sends another violating message, and a member the restrict actually muted
   (`MutedPermissions`, all send rights false) cannot send anything. `grep` confirms there is no
   sweeper of pending holds; the only other exits are a rejoin (`memberReqJoinReset`) or an
   admin's manual `/unmute`. The `alreadyMuted` adoption branch in `memberReqApplyStep` is
   therefore effectively unreachable for exactly the case it is meant to recover.
2. *Shutdown during the notice.* `StopMemberReqJobs` cancels the jobs' root context. A job that has
   already muted and marked the hold punished and is now in `memberReqPostEventNotice` →
   `memberReqNoticeSend(ctx, ...)` fails immediately (`memberReqPaced` returns the context error;
   the "retry once" branch fails the same way). `memberReqAnnounce` then calls
   `memberReqUndeliveredMute`, which lifts the mute on a detached 30 s context while the drain only
   waits 2 s (`memberReqStopWait`) and the database close follows a few handlers later. Either the
   lift finishes (the shutdown actively frees every member whose notice was in flight, and
   `RevertHoldToPending` may hit a closed database), or the process exits first and the member stays
   muted for 330 days with a *punished* hold and no notice. The second outcome contradicts AGENTS.md's
   shutdown contract ("a job cut off leaves at worst a pending hold that a reclaim retries") and the
   UI-SPEC rule that no member is left muted without the button.

Under shutdown the first path is near-deterministic for a job whose restrict request is in flight:
the request may land, and the live re-read on the already-cancelled context always fails.

**Failure scenario.** Telegram returns a 502 to `restrictChatMember` that was in fact applied, and the
immediate `getChatMember` also fails (same incident). The member is muted, the hold is pending, no
notice is posted. The member cannot post, so no job ever runs again for them; there is no button to
press. They stay muted until they leave and rejoin or an admin notices. The same happens at a deploy
for a job whose restrict call was in flight when `StopMemberReqJobs` cancelled the root.

**Minimal fix.** In `memberReqSendFailed`, do the mute verification on a detached bounded context
(`context.WithTimeout(context.WithoutCancel(ctx), memberReqUndeliveredTimeout)`, as
`memberReqUndeliveredMute` already does). When the record still cannot be read, fail toward lifting
exactly as `memberReqUndeliveredMute` does (lift through `memberReqUnmutePermissions` +
`memberReqLiftMute`, then back off the hold), instead of leaving a pending hold nobody will reclaim.
For path 2, send the mute notice on a detached context bounded by the remaining job budget (or skip
the lift when the failure is `memberReqContext().Err() != nil`, keeping the hold pending and relying
on a startup re-scan); at minimum do not let the root cancel turn an in-flight notice into a lift.

**Confidence:** high for the mechanism (traced end to end; no hold sweeper exists), medium for
frequency (needs a double fault or a shutdown inside one HTTP request / notice window).

---

## MRD-02 (low): an AI spam-name breach can be laundered by a stale baseline once the 30-day marker expires

**Files:** `xenobot/modules/memberreq_ai.go:513-525` (`memberReqAIMark` sets only the marker),
`xenobot/modules/memberreq_ai.go:391-402` (`memberReqAIDecideBar`), `xenobot/modules/memberreq_watch.go:247-255`
(`memberReqAIWatchSatisfiedBar`), `xenobot/modules/memberreq_watch.go:384-405` (`memberReqWatchClean` → `memberReqClean`
→ `ClearHoldOnClean`).

**What is wrong.** A breach writes the marker (30-day TTL) but never removes an existing baseline (180-day TTL,
per chat). A breach on names equal to the stored baseline is reachable through the paths that skip the baseline:
the join entry (`Joining`) for a rejoiner, and the held release / "I fixed it" (`IgnoreBaseline`). While the
marker lives, the watcher is never satisfied and the held release keeps the hold. When the marker expires, the
watcher's pure decision sees "no marker, baseline == hash" and calls the member satisfied; the clean path then
runs `ClearHoldOnClean`, which deletes a non-mute hold (e.g. a Warn hold carrying bit 128), and from then on the
member passes the AI rule without ever renaming. The code comment claims the marker exists so that a baseline
"can never launder a member whose names were judged spam", but only covers a baseline that *expired*, not one
left over from an earlier pass.

**Failure scenario.** Member M (names N) is first-sighted when the AI rule is switched on and gets baseline N.
M leaves; another account's judgement caches N as spam (or the chat lowers its AI bar). M rejoins: the join entry
judges N with the baseline skipped → breach → Warn hold + marker; with Delete messages on, M's messages are deleted
while held. 30 days later the marker expires; M's next message is "satisfied" in the watcher, the Warn hold is
deleted by the clean predicate, and M is never judged again for N.

**Minimal fix.** In the breach branch (`memberReqAIRecord` → `memberReqAIMark`), delete the baseline in the same
transaction that sets the marker (or set the marker TTL equal to the baseline TTL). Alternatively have
`memberReqAIDecideBar` / the watcher treat a cached verdict at or above the bar as overriding a baseline only for
members who hold a hold with bit 128.

**Confidence:** medium (traced; requires the rejoin/IgnoreBaseline breach on baseline-equal names).

---

## MRD-03 (low): the join entry welcomes members who were removed or are being muted by another run

**Files:** `xenobot/modules/memberreq_join.go:112-128`, `xenobot/modules/memberreq_enforce.go:503-523,690-706`.

**What is wrong.** `memberReqJoinThenWelcome` sends the welcome for every outcome except `Removed`, `Muted` and a
`Held` with a *punished* mute hold. Two outcomes are misread:
- `memberReqNotApplied` from a kick/ban whose answer was unknown (5xx/timeout, `memberReqSendFailed` leaves the
  hold pending and returns NotApplied): the kick may have landed, yet the welcome is posted and Greet once
  (`ClaimGreeting`) claims the member, so a real later join is not welcomed.
- `memberReqHeld` with `Hold == nil` (the claim was lost to the member's first-message job on another replica,
  `case hold != nil:` branch) or with a *pending* hold: the other run may be muting the member right now (its hold
  has `WelcomeHeld=false` because it is a message-source claim), so the member is welcomed while muted and
  "I fixed it" will not send a welcome later either.

**Failure scenario.** A joiner posts immediately; the message job wins the claim and mutes; the join entry gets
`Held` with no hold and posts "Welcome!" under a requirement mute notice.

**Minimal fix.** Treat `memberReqNotApplied` for a kick/ban hold and any `memberReqHeld` (regardless of the
returned hold) as "no welcome now"; for a lost/pending mute claim, record `welcome_held` on the winner's hold
(`SetHoldWelcomeHeld` by chat/user) so "I fixed it" sends it.

**Confidence:** high for the code path, low impact (cosmetic welcome + a consumed Greet-once claim).

---

## MRD-04 (low): a mute notice that timed out after being delivered is sent twice; the first copy is never scheduled

**File:** `xenobot/modules/memberreq_notice.go:291-321` (`memberReqNoticeSend`).

**What is wrong.** Every non-`ErrRateLimited` failure is retried once, including a client-side timeout
(`memberReqCallTimeout`, 10 s) or a dropped connection, where Telegram may already have posted the message.
The retry posts a second notice; only the second is scheduled (`memberReqScheduleNotice`) and stored as the hold's
notice ID. The first copy stays in the group forever (never queued for deletion) with a live "I fixed it" button,
and pressing it is not rescheduled either (SEC-01 compares the stored notice ID).

**Failure scenario.** A slow Telegram answer on `sendMessage` for a mute notice: two identical notices appear;
with a bot:punish_auto timer set, one disappears on schedule and the other stays.

**Minimal fix.** Retry once only for a definite refusal (`isTelegramClientError`), not for a timeout or transport
error whose outcome is unknown; or schedule every copy that may have been posted.

**Confidence:** medium (depends on Telegram delivering a request whose answer timed out).

---

_Reviewer: Claude (gsd-code-reviewer), depth: deep_
