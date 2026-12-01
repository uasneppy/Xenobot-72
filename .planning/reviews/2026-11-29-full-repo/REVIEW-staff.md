---
scope: xenobot/modules/staff*.go (non-test, 20 files, ~9.3k lines)
reviewed: 2026-11-29
depth: deep (call chains traced into xenobot/db/staff, chat_status, bans.go)
findings:
  high: 1
  medium: 3
  low: 3
  total: 7
status: issues_found
---

# Staff Groups / staff actions — adversarial review

Files reviewed: staff.go, staff_action.go, staff_action_card.go, staff_action_decide.go,
staff_action_parse.go, staff_action_record.go, staff_action_run.go, staff_action_summary.go,
staff_forwardblock.go, staff_forwardblock_watch.go, staff_history.go, staff_link.go, staff_log.go,
staff_notify.go, staff_panel.go, staff_recheck.go, staff_sweeper.go, staff_undo.go, staff_unlink.go,
staff_watchers.go. Supporting code read: xenobot/db/staff/actions.go (CreateAction, SavePrior,
writeGroupResult, FinalizeAction, ClaimUndo, ReleaseUndo, FinalizeUndo), chat_status.CheckOwner,
chat_status.IsUserInChatWithError, helpers.IsAnonymousSender, bans.kickMemberContext.

Areas checked and found sound (no finding): the card hash state machine (create/transition Lua,
pending→running exactly once, issuer check and expiry inside the script, expiry timer vs. tap),
target-lock acquire/renew/release (compare-and-set / compare-and-delete, release on every early
Confirm return, release after final delivery), undo claim/release (conditional update scoped to
by + exact claim time; FinalizeUndo/ReleaseUndo on db.DB, never the run context), write-ahead prior
state before every action write, staffLinkStillCurrent before every write, link recheck semantics
(only OwnerMismatch deletes, single notice by RowsAffected), forged-callback refusals (record's
staff_chat_id vs pressed chat, card's staff_chat vs pressed chat), log posts never naming the Staff
Group, every goroutine starting with RecoverFromPanic.

---

## STF-01 — Staff `/unmute` (and undo's unmute) can lift a ban placed after the target read  
**Severity:** high  **Confidence:** high

**File:** `xenobot/modules/staff_action_run.go:796-818` (executeStaffCall, `staffCallUnmute`);
also reached from `xenobot/modules/staff_undo.go:815-816`.

**What is wrong.** The decision table refuses to unmute a kicked target precisely because
`restrictChatMember` replaces the target's status and lifts a ban (`decideStaffUnmute`,
staff_action_decide.go:315-331, and the comment at :200-204). The verdict is made on the target
read in `staffGroupPrechecks` (fetchLiveMember, staff_action_run.go:594). The mute and kick
paths re-read the target inside their paced unit (`staffRedecide`, S1 fix, :774 and :785), but the
unmute path does not: it makes one paced `getChat`, then a second paced
`restrictChatMember(perms, nil)` with no re-read. Between the read and the restrict there are a DB
write (`staffSavePrior`), a DB read (`staffLinkStillCurrent`) and **two** pacer slot waits, each of
which can last up to `MaxWait` (60 s) under a shared 429 block or a large fan-out.

**Failure scenario.** Staff Group issues `/unmute 123` for a muted spammer across 30 linked groups;
the fleet pacer is backed up. In group G the target reads `restricted, can_send_messages=false`
→ verdict unmute. While the run waits for its slots, a G admin bans the spammer (`kicked`). The
staff run then sends `restrictChatMember` with the group's default permissions → the ban is
replaced by a restriction and the spammer can rejoin. This is exactly the "never lift a ban by
accident" invariant the S1 fix closed for mute/kick. The same happens on an undo of a mute whose
prior state was "member" (`decideStaffUndoMute` → `staffCallUnmute` → this path).

**Fix.** Re-decide inside the restrict's paced unit, like mute:
```go
return paced(func(callCtx context.Context) error {
    if err := staffRedecide(callCtx, b, groupID, targetID, staffKindUnmute, staffCallUnmute, 0); err != nil {
        return err
    }
    _, err := b.RestrictChatMemberWithContext(callCtx, groupID, targetID, perms, nil)
    return err
})
```
For the undo path (where `staffKindUnmute`'s decision does not apply), re-read and refuse when the
live status is `kicked` (see STF-03).

---

## STF-02 — A timed staff `/ban` can shorten a ban placed after the target read  
**Severity:** medium  **Confidence:** high

**File:** `xenobot/modules/staff_action_run.go:759-768` (executeStaffCall, `staffCallBan`).

**What is wrong.** `decideStaffBan` never shortens a ban (D-12): a kicked target is re-banned only
when the new end date is later (`staffEndsLater`), and a lockdown ban only with the
`LockdownBan` lookup. That decision is taken on the earlier read. `banChatMember` with an
`until_date` replaces the current ban's end date, but the ban path has no re-read in its paced unit
(only the `staffUntilTooClose` guard), so a ban placed in the window is overwritten.

**Failure scenario.** `/tban 123 1d` across many groups. In group G the target reads `member` →
verdict ban. While the call waits for its pacer slot (up to 60 s), G's own admin permanently bans
the target (`kicked`, `until_date=0`). The staff ban arrives with `until=now+1d` and converts the
permanent ban into a one-day ban; the target is back tomorrow. Likewise a group admin's 30-day ban
placed in the window is cut to 1 day.

**Fix.** In the `staffCallBan` closure, when `newUntil != 0`, read the target once more and skip
with the fresh verdict when `decideStaffAction(staffKindBan, freshState, newUntil).Call !=
staffCallBan` (for a kicked fresh state also redo the `staffLockdownBanLookup`, or fail the group
closed when it would be needed). A permanent ban (`newUntil == 0`) cannot shorten anything and can
skip the re-read.

---

## STF-03 — Undo writes act on a state that may have changed since the read (D-04 race)  
**Severity:** medium  **Confidence:** high

**File:** `xenobot/modules/staff_undo.go:773-797` (runStaffUndoInGroup) and `:806-832`
(executeStaffUndoCall).

**What is wrong.** `decideStaffUndo` only acts when the live state is exactly what the staff action
left (`staffUndoLeftBehind`), and its one sanctioned exception — a restore/re-ban sent to a kicked
or left target — is safe *only* because of that equality. The equality is checked on the read in
`staffGroupPrechecks`; none of the four undo calls (`staffCallBan` re-ban with prior.Until,
`staffCallUnban` with only_if_banned, `staffCallUnmute`, `staffCallRestore`) re-reads the target
inside its paced unit. The window is the same as STF-01 (DB read, pacer waits up to 60 s).

**Failure scenarios.**
- Undo of a staff ban whose prior was `member`: verdict `unbanChatMember(only_if_banned=true)`.
  In the window a group admin replaces the staff's ban with their own permanent ban; the undo's
  unban lifts the admin's ban.
- Undo of a staff ban whose prior was a 2-hour ban: verdict re-ban with prior.Until. An admin's
  later permanent ban placed in the window is shortened to the prior 2 hours.
- Undo of a staff ban whose prior was `restricted`: verdict `restrictChatMember` (restore) on a
  kicked target. An admin's later ban placed in the window is lifted.

**Fix.** Inside each undo call's paced unit, read the target again and re-run
`staffUndoLeftBehind(card.UndoKind, applied, freshState)`; when it is false return a
`staffStateChangedError{Reason: staffReasonSkipChangedSince}` and map it in
runStaffUndoInGroup like the action path does (note: such a group did *not* reach its write, so
`Reached` should stay false for it so the claim can still be given back).

---

## STF-04 — Undo of `/unmute` overwrites (and can end) a restriction an admin placed afterwards  
**Severity:** medium  **Confidence:** medium

**File:** `xenobot/modules/staff_action_decide.go:411-417` (staffUndoLeftBehind, `staffKindUnmute`).

**What is wrong.** For an unmute, "left behind" is accepted for `member`, `left`, and **any**
`restricted && !Muted` state, without comparing the end date or the permission set. The staff
unmute sends `restrictChatMember(defaultPerms, no until_date)`, so what it leaves behind is at most
a permanent restriction with the group's default permissions. A later admin decision — e.g. a
timed or permanent partial restriction (no media, no links) — also reads `restricted, !Muted` and
is therefore treated as the staff's own state, violating D-04 ("leave the group alone whenever the
live state is not exactly what the staff action left").

**Failure scenario.** Staff unmutes user U across groups. In group G an admin then restricts U
permanently from sending media. A staff member presses Undo: prior state was "muted until T+1h",
so the undo restores the 1-hour mute with `use_independent_chat_permissions`. When the hour ends,
Telegram lifts all of U's restrictions — the admin's permanent media restriction is gone.

**Fix.** For `staffKindUnmute`, accept `restricted` only when `live.Until == 0` (the unmute sends
no end date) and, ideally, the live permission set equals the defaults the unmute applied (store
them with the group's result, or re-derive via `getChat` + `resolveUnmutePermissions`). Anything
else is `staffReasonSkipChangedSince`.

---

## STF-05 — `/unlinkstaff` tells any member whether the group is linked to a Staff Group  
**Severity:** low  **Confidence:** high

**File:** `xenobot/modules/staff_unlink.go:166-185` (unlinkStaff), `:152-153`
(deliverUnlinkRefusal), `:52-63` (checkUnlinkAuthority).

**What is wrong.** The descriptor has only `RequireGroup`, so any member may run `/unlinkstaff`.
An unlinked group answers `staff_unlink_not_linked` ("This group is not linked to a Staff
Group."), while a linked one answers `staff_unlink_refuse_not_owner` ("Only the creator of this
group and of its Staff Group can unlink it.") or `staff_check_failed`. The reply is posted in the
linked group itself (self-deleting after 30 s, visible to every member meanwhile). The module
states that a linked group's members must not learn it is linked (deliverLinkOutcome comment,
D-06/D-07: "the linked group must keep no trace").

**Failure scenario.** A raider joins a group and sends `/unlinkstaff`; the reply discloses that
the group is moderated through a cross-group Staff Group (and therefore that bans will propagate),
helping them choose targets.

**Fix.** Before revealing anything, require the sender to be the live creator of the *current*
group (one `CheckOwner(c.Chat.Id, c.User.Id)`), and answer every non-creator with one neutral text
(or nothing) regardless of link state.

---

## STF-06 — Staff action Confirm has no shutdown guard (undo Confirm does)  
**Severity:** low  **Confidence:** high

**File:** `xenobot/modules/staff_action_card.go:899-917` (staffActionConfirm) vs.
`xenobot/modules/staff_undo.go:456-471`.

**What is wrong.** The undo Confirm joins `staffActionRunsWG` before it commits anything and aborts
with `staff_undo_abort_restarting` once `StopStaffActions` has cancelled the run context. The action
Confirm creates the audit record and moves the card to running first, and only registers with the
drain inside `startStaffRun`. A Confirm that lands after `StopStaffActions` cancelled the context
(or after its 30 s wait returned and the DB is closing) consumes the card, writes a record, and
starts a run whose every group is immediately `fail_interrupted`; if the DB has already closed the
finalize fails and the record stays unfinished (reads "interrupted" in history). Nothing is wrongly
applied, but the issuer's confirmed action is silently dropped and must be re-issued.

**Fix.** Mirror the undo path: `runCtx := joinStaffRuns()` before `staffCreateActionRecord`, abort
with a restarting text when `runCtx.Err() != nil`, give the registration back on every non-start
path, and pass `runCtx` to `startJoinedStaffRun`.

---

## STF-07 — A coordinator panic releases the target lock while the fan-out is still writing; a DB error makes staff commands fall through to the local `/ban`  
**Severity:** low  **Confidence:** medium

**File (a):** `xenobot/modules/staff_action_run.go:318-335`.
The coordinator defers `releaseStaffTargetLock` and recovers from a panic, but the fan-out runs in
its own goroutine and is not cancelled or awaited on that path. A panic in the coordinator's
progress loop (e.g. in `spec.Render`) frees the per-target lock while workers keep sending
bans/mutes, so a second staff action or undo on the same target can run concurrently — exactly
what the lock exists to prevent (a restrict from one replacing the ban of the other). The card is
also left `running` and the record unfinalized.
**Fix:** on the panic path wait for `fanOutDone` (or cancel a derived context and wait) before the
deferred release runs; e.g. wrap the loop in a func with its own recover and always `<-fanOutDone`
afterwards.

**File (b):** `xenobot/modules/staff_action.go:101-106` with `xenobot/db/staff/repository.go:118`
(`getCachedRow` returns nil on a failed load). `isStaffChatCached` reads a DB error as "not a Staff
Group" and returns `ext.ContinueGroups`, so a staff `/ban 123 spam` typed in a Staff Group during a
DB/cache fault is handled by the per-group Bans module and bans the target **in the Staff Group
itself** instead of refusing. Fail-open on an authority-routing gate.
**Fix:** have the gate distinguish "not a Staff Group" from "unknown" (e.g. a `GetStaffGroupE`
returning the error) and, on unknown in a group, end the update with `staff_act_abort_check_failed`.

---

_Reviewer: Claude (gsd-code-reviewer), deep depth._
