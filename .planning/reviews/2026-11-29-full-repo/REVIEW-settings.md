---
scope: xenobot/modules/settings*.go (non-test, 46 files, ~20.9k lines)
reviewed: 2026-11-29
depth: deep (press pipeline, owner gate, typed-reply door and wait store traced end to end; every page's controls/actions checked for step-1 validation, right, PrivateOnly/OwnerOnly/Hidden handling)
findings:
  critical: 0
  high: 0
  medium: 1
  low: 4
  total: 5
status: issues_found
---

# Settings menu review (xenobot/modules/settings*.go)

## Summary

I traced every way into the settings menu from start to finish:
- the `settings|v1` press pipeline (`settingsPress.verify`, `settingsCheckFields`, `runControl`, `runPageAction`);
- the owner gate (`settingsGate`, the owner-state singleflight and memo);
- the `shub|v1` list and the pick;
- the `/start settings_` deep link;
- the typed-reply door (`settingsInput`, `run`, `runList`, `authorize`, `botCheck`) and the Redis wait scripts (Set, Advance, SetPrompt, Claim, Finish, Release, both Cancel scripts, NoteRefusal).

Then I went through every page:
- Staff;
- Lockdown;
- Captcha;
- Antiflood;
- Warnings;
- Escalation;
- Manual defaults;
- Reason shortcuts;
- Locks;
- Blacklist;
- Filters;
- Notes;
- Reactions;
- Blocked sources;
- Welcome, Goodbye and Rules editors with their previews;
- Messages (group and PM definitions, options, Plain tone);
- Member requirements (channel and AI gates);
- Deletion;
- Switches;
- Language;
- Timezone;
- Log channel;
- Anonymous admins;
- Access;
- Conversations;
- Presence, including its Personality, Speaking, Room and Archive sub-pages;
- Advanced thresholds;
- Copy Settings;
- Backup.

For each one I checked step-1 validation, the declared right against the command it mirrors, how PrivateOnly, OwnerOnly and Hidden are enforced on Open, on controls and on actions, how errors are handled, HTML escaping, the size of callback data, and Staff Group privacy.

The authorization model holds:
- **PrivateOnly pages:** every control or action of a PrivateOnly page either requires the private owner field `c` in step 1, or refuses a group menu at run time (`settingsChatGroupRefused`, `settingsPresenceGroupRefused`).
- **OwnerOnly pages:** every control and action of an OwnerOnly page declares `settingsRightOwner`.
- **Hidden pages:** `pageHidden` guards every Hidden page's controls and actions.
- **Matching commands:** every right matches the command it mirrors.
- **Typed-reply door:** the door re-judges authority on every message.

I found no critical or high-severity defect. The findings below are real but narrow: inconsistencies with the documented invariants, a fail-open listing, and two flows where a valid user action is lost.

## Findings

### SET-01: Lift Yes, Unlink Yes, Access Yes, Staff Link pick and Staff panel pager have no step-1 Validate, so bad card fields cost live lookups before being refused (low)

- **File:** `settings_lockdown.go:43` (`ly`), `settings_staff.go:50-53` (`lk`, `uy`, `pg`), `settings_access.go:44` (`ay`). The contradicting comments are at `settings_lockdown.go:333` and `settings_staff.go:504`.
- **What is wrong:** these page actions declare `Fields` but no `Validate`. In `settingsCheckFields`, an action's own fields are "allowed, not required", so a missing or malformed field passes step 1, for example:
  - `r=abc` on `ly`;
  - `l=0` on `uy`;
  - `e=x` on `ay`;
  - `s=` on `lk`;
  - `v=zz` on `pg`.

  These fields are only parsed inside `Run`, after the press has already made:
  - the live `getChatMember`;
  - the owner gate (possibly a `getChatAdministrators` call);
  - for a private menu, the `getChat`.

  This contradicts AGENTS.md ("Yes carries `l` ... parsed by `settingsCardObjectID` ... else an invalid request answered before any lookup, like `e`") and the code's own comments ("r, a bad one is an invalid request before any lookup", "l, a bad one is an invalid request before any lookup"). Every newer page (Messages, lists, Backup, Copy, Escalation, Deletion `dy`, Member requirements `my`) does validate in step 1.
- **Failure scenario:** a forged `settings|v1` callback `a=uy&u=<opener>&l=0`, pressed by the menu's opener in a group menu, costs one live `getChatMember`, one `menuaccess` read and possibly one `getChatAdministrators` before it is answered as an invalid request. A forged `a=pg&v=1` in a Staff Group is worse: the panel is rebuilt with 2N+1 Telegram calls. Nothing is written, so the impact is limited to cost and invariant drift. The step-1 "no I/O for a forged press" guarantee does not hold for these five codes.
- **Fix:** add a `Validate` to each action:
  - `ly`: `settingsCardNumber(f["e"])` and `settingsCardObjectID(f, "r")` both ok;
  - `uy`: the same with `"l"`;
  - `ay`: `settingsCardNumber(f["e"])`;
  - `lk`: `s` absent, or `settingsParseNumber(s, 10)` with a value above 0;
  - `pg`: `settingsParseNumber(v, 3)`.

  Keep the run-time checks as defence in depth.
- **Confidence:** high.

### SET-02: A typed backup import whose Yes is rate-limited, or whose apply fails, loses the uploaded file; and the menu's limiter order differs from `/import` and `/reset` (medium)

- **File:** `settings_backup.go:439-466` (`settingsBackupRunImportYes`), `settings_backup.go:504-531` (`settingsBackupRunResetYes`). Compare `backup.go:669-676` (`/import`) and `backup.go:749-756` (`/reset`).
- **What is wrong:** the commands take `AcquireImport` and `AcquireReset` at ask time, before the confirm card exists. A rate-limited ask therefore never produces a card. The menu instead consumes the one-time Redis card (Lua GET+DEL inside `settingsBackupClaimCard`) first, and only then calls `AcquireImport` or `AcquireReset`. The two doors share one limiter key (`backup:import:<chat>`, `backup:reset:<chat>`).
- **Failure scenario:**
  1. The owner uploads a backup through the Backup page and gets the Import card.
  2. Within the next 10 minutes another admin runs `/import` (or any import completes); the limiter slot is taken.
  3. The owner presses Yes. The token is deleted, then `AcquireImport` refuses with "rate limited".
  4. The parsed backup, up to 2 MiB in Redis, is gone. The owner must wait out the cooldown and upload the file again.

  The same happens when `applyBackupImport` returns an error, because the cooldown is already taken and the card is spent. Reset has the same order, with a 1 hour cooldown.
- **Fix:** check (or acquire) the limiter before `consume`, right after the peek and bind check. Or acquire at ask time as the commands do: in `settingsBackupImportTyped` before `settingsBackupPutImportToken`, and in `settingsBackupRunResetAsk` before `settingsBackupPutResetToken`. Then the Yes never meets a refusal after the card is burned. If the order is deliberate, at least refuse before consuming.
- **Confidence:** high (the order is visible in the code; AGENTS documents it but not its consequence).

### SET-03: The two-step add leaves no prompt and no working Cancel when the step-2 prompt fails to send (low)

- **File:** `settings_list_input.go:427-443` (`listStepOne`).
- **What is wrong:**
  - After `settingsInputAdvance` succeeds, the wait is at step 2: `t` is the next part and the nonce is new.
  - If `sendWithin` then fails (`id == 0`, for example a transient 5xx, a timeout under `settingsListStepSendTimeout`, or a 429), the code only logs.
  - The code then always runs `r.editPrompt("settings_entries_step_done")`, which strips the step-1 prompt's keyboard.
  - The step-1 Cancel could not work anyway: the cancel script compares the button's `t` (the step-1 part) with the wait's new `t`, so it would answer "stale".
- **Failure scenario:**
  1. The owner adds a filter and types the keyword.
  2. The step-2 prompt send times out.
  3. The step-1 prompt becomes "step done" with no button.
  4. Nothing tells the owner that the bot is waiting for the reply content, and no Cancel button exists.

  The owner's next ordinary private message is silently consumed and stored as the filter's reply (or as the note's content, or the reason text). The only way out is `/cancel`, which nothing on screen mentions.
- **Fix:** when `id == 0`:
  - do not edit the step-1 prompt;
  - send a plain fallback, or retry the prompt once.

  Alternatively, cancel the advanced wait (`settingsInputCancel` with the new part) and answer `settings_check_failed`, so the owner starts over.
- **Confidence:** medium (the failure needs a send error; the code path is unconditional).

### SET-04: The Copy Settings picker hides a Staff Group lookup failure and lists Staff Groups as targets (low)

- **File:** `settings_copy.go:285-299` (`settingsCopyLoadCandidates`).
- **What is wrong:** `staffIDs, staffErr = settingsCopyStaffBatchLookup(readCtx, candidateIDs)` returns the error only when `readCtx.Err() != nil`. Any other database error (a dropped connection, a query error) is discarded, and `staffIDs` stays nil. Every Staff Group the presser administers is then listed as a copy target, although the page contract (and the function's own comment) says it "excludes ... any definite Staff Group".
- **Failure scenario:** during a database blip, the picker shows Staff Groups as targets. Picking one runs `settingsCopyVerifyTarget`, which reads fresh and fails closed (`settings_pick_unavailable` or `settings_check_failed`). Nothing wrong is written, but the list is wrong and the admin gets an unexplained refusal.
- **Fix:** return `staffErr` whenever it is non-nil, which makes the page show the cannot-open edit, as the roster read error already does:

  ```go
  if staffErr != nil { return nil, staffErr }
  ```
- **Confidence:** high.

### SET-05: Some typed-reply handlers do not re-check that the page still exists for the group (Staff Group / Hidden), while others do (low)

- **File:** `settings_input_door.go:213-262` (`run`) and `settings_list_input.go:315-334` (`runList`). The handlers are `settingsModDefAppealTyped` (`settings_moddefaults.go:421`), the Reason shortcuts two-step (`settings_reasons.go:80`, checked through `listStepCheck` only) and the Messages editor definitions (the `hbng`/`hbnp` waits go through `run` → `settingsEditPageByKey`).
- **What is wrong:** these pages are `Hidden` in a Staff Group: Manual defaults `q`, Reason shortcuts `rs` and Messages `h`. A press is refused there by `pageHidden`. But the typed-reply door checks neither `Hidden` nor the Staff Group status before writing.
  - **Handlers that do check:** the Backup import handler (`settingsBackupImportTyped`), the Presence typed lists (`settingsPresenceTypedList`, `settingsPresenceTypedSave`) and Blocked sources (through `applyForwardBlockAdd`).
  - **Handlers that do not:** the three pages listed above.
- **Failure scenario:**
  1. The owner opens Manual defaults → Set appeal link, or Messages → ban → Set text, in a private menu for group G.
  2. Within the 10-minute wait, G is made a Staff Group.
  3. The owner's typed reply passes `authorize`, which checks member, gate, right and `getChat` but not the Staff Group, and it is stored for a chat whose page "does not exist" there.

  The effect is a stray row: `chat_manual_defaults`, `chat_reason_shortcuts` or `chat_event_messages` for a Staff Group. That breaks the documented "nothing is set at Staff Group level" rule, with no security impact.
- **Fix:**
  - **In `run()` and `runList()`:** after `authorize`, when the wait's page has a `Hidden` hook, evaluate it fresh against `r.group` and `r.end("common_callback_invalid_request")` when it says hidden. For an editor definition, use the owning page's `Hidden` (`h` for every `h…g` / `h…p` key).
  - **Fail-closed alternative:** when a fail-closed variant is wanted (as Presence does), use the page's own fresh Staff Group lookup.
- **Confidence:** medium (the scenario needs the group's Staff Group status to change during the wait).

## Areas verified with no defect found (for the record)

- **Press pipeline order (`verify`):**
  - Steps 1 to 3 make no I/O.
  - `c` is accepted only in a private chat and `u` only in a non-private chat.
  - The private pick's opaque answers work.
  - `getChat` restricts a private menu to `group`/`supergroup`.
  - The deferred single answer survives a panic.
- **Owner gate:** the creator is let in first. The switch is read fresh before the memo, so a flip to on is seen at once. Only "owner exists" is memoised, and only for less than 30 s. The list is judged per presser (the presser must be listed; a creator entry equal to the presser means unknown). The singleflight result is discarded after the deadline.
- **Wait store Lua scripts:**
  - Cancel is scoped by group, page, part and `m` (or a noted refusal).
  - Claim extends the wait's TTL and the marker together.
  - Finish and release run on `context.WithoutCancel`.
  - Advance requires the nonce, the same `c`/`p` and no claim.
  - The `q` guard ignores a redelivered step-1 message.
- **List engine:**
  - Delete is chat-scoped by row ID; a gone row and a foreign row get the same answer.
  - The 17-digit ID cap keeps a Yes within 64 bytes.
  - The No button returns to the ask's page.
  - The cap gates work: Filters 150, Reactions 100, Reasons 50.
- **Privacy:**
  - **Staff Group:** `settingsStaffViewFor` is the single gate. The group-menu picker uses positions; refusals use the group's own title; the Lift card uses the stored title.
  - **Log channel:** the page never receives the row.
  - **Escaping:** every user value is escaped or spliced after translation.
- **Member requirements:** the channel and AI gates run after the right, the expiry check and the fresh same-value read. Off is never gated. The Yes Validate admits only values 2 to 4.
- **Copy Settings:** the target check is live and fails closed:
  - live member, gate, dual rights for a non-creator, `getChat` type and a fresh Staff Group read;
  - the token is bound to user and source, peeked before it is consumed.
- **Backup:**
  - the mask is canonical;
  - the token is bound to user and chat, peeked before it is consumed;
  - a fresh Staff Group re-check runs before the consume;
  - the import's module names are validated by `BackupFormat.Validate`, so `buildModuleList` cannot inject HTML.

---
_Reviewer: Claude (gsd-code-reviewer), depth: deep_
