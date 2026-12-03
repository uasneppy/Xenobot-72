# Phase 38 review-fix coverage

Source: `.planning/phases/38-remembers/38-REVIEW.md` (1 Critical, 4 Warnings, 7 Info). Owner gate: Critical and Warning findings are fixed now; Info findings are deferred and reported, not planned.

Plans run serially, one per wave, in this order: 38-20 -> 38-21 -> 38-22 -> 38-23 -> 38-24. 38-22 builds on 38-20 (it keeps 38-20's forget check as the first statement of `deliver`, before the new take); 38-21 and 38-20 both touch the notes writer's area but not the same lines (38-21 changes only `membermem.Touch`).

## Finding to plan

| Finding | Confirmed by the planner | Plan | Requirements |
|---|---|---|---|
| CR-01 writer queued or running across /forgetme or a leave writes data back; follow-up asked in public | yes: code read (no forget signal on the writer's unchanged path or after `ReplaceIf(expected=nil)`, none in the worker); the plan's tests reproduce it red with existing identifiers | 38-20 (2 tasks) | FUP-02, RET-01, RET-02 |
| WR-01 `membermem.Touch` revives notes past 180 days | yes: overlay test, `Get` `[]` before Touch, `["Old secret note"]` after | 38-21 (1 task) | RET-01 |
| WR-02 a sent follow-up is sent again after a failed `Complete` or a crash; `StillHeld` races the send | yes: code read; the plan's two tests reproduce two sends red with existing identifiers | 38-22 (2 tasks) | FUP-02, FUP-03 |
| WR-03 `/reset` and `/import` of presence leave lore and follow-ups out of step with the switches | yes: code read (`clearPresence` deletes only `chat_presence`, `importPresence` never clears); the plan's test is red on three subtests | 38-23 (1 task) | RET-02, SET-01, SAFE-01 |
| WR-04 Conversations page over 3800 units in fr/es/pt | yes: overlay probe, fr 3816 (all set up), fr/es/pt 3958/3915/3858 (stored provider missing), identical to the review; the extended test proven red on current and green on the new texts | 38-24 (1 task) | SET-01, SAFE-01, RET-01 |

## Deferred Info findings (not planned, reported to the owner)

| Finding | Why deferred |
|---|---|
| IN-01 lore lane names the language by its own name only | Prompt quality, no privacy or correctness break; owner gate defers Info. |
| IN-02 a follow-up line can go out just after 21:00 | At most about 60 s past the window; owner gate defers Info. |
| IN-03 Clear lore with Redis unreachable does not raise `last_log_id` | Needs Redis down during a Clear; owner gate defers Info (fix would be a refusal or a stored Clear time). |
| IN-04 untagged `main_test.go` uses a `testtools`-only symbol | Builds and CI always pass the tag; nothing breaks today. |
| IN-05 follow-ups from `/ask` reply to a command the deletion rule removes | Such a follow-up is dropped at delivery ("source deleted"); it only holds a slot. |
| IN-06 follow-ups dropped while the stored provider is unconfigured | The design lists this drop as the safe direction. |
| IN-07 `Add` answers `MemberCapped` for a duplicate at the cap | Same behaviour and counters; only a Debug line's number differs. |

## Owner notes raised by the plans

- 38-20: marker written before the deletes (the review's sketch wrote it after, which leaves a window); TTL 65 days (horizon + overdue + 2) instead of the review's 2 h, so the delivery-time check can actually see it; a leave writes it only while memories are on. Not covered: a marker SET that fails while Redis is unreachable, a writer crash between its insert and its post-write check, the unmarked reply-time notes read, leaves the bot never sees.
- 38-22: a 429 or pacer refusal restores the taken row (same ID, `created_at`, attempts; caps skipped; nothing on conflict) instead of accepting the loss; nothing was sent in either case, so a restore cannot cause a second send.
- 38-23: REQUIREMENTS SAFE-01 and 38-CONTEXT say the new tables stay out of "reset"; after 38-23 they are still never exported or imported, but a presence reset and an import that changes a switch delete or empty them, as turning the switch off does. The requirement wording is left to the orchestrator.
- 38-24: Indonesian (53 units), Ukrainian (93) and Russian (108) fit the cap but have less than 150 units of margin; not edited (Ukrainian is owner-approved wording).

## What the planner ran (scratch overlays only; no repository file was edited)

- Red: each plan's new tests over the current tree, failing as each plan says (38-20 T1 subtests 1-4, T2; 38-21 both; 38-22 the two double-send subtests; 38-23 three subtests; 38-24 the extended fit test).
- Green, overlay: every production and test block of 38-20 to 38-24 applied together, then `gofmt -w` on the copies. `go vet -tags testtools` was clean for the modules, membermem, followup, grouplore and backup packages and the repository root. `go test -race` passed:
  - on the membermem, followup, grouplore, backup and presence packages;
  - on the new modules tests, the existing families the plans name, and the greetings, leave and clean-service tests.
- Green, scratch clone: the plan changes were applied to real files: the patched Go files, the six locale lines taken from 38-24 at its cited line numbers, and the AGENTS.md edits of all five plans. Each AGENTS edit was applied in plan order, and every `old_string` was found exactly once at its turn. In the clone:
  - `go test ./xenobot/i18n` passed;
  - `make check-translations` and `make check-docs` passed;
  - the extended fit test passed on the real locale files, taking 9.8 s under `-race`;
  - 38-20's wide `-run` pattern passed in 59 s;
  - `golangci-lint run --new-from-rev=origin/main ./xenobot/...` printed `0 issues.`.
- Not run: the whole `./xenobot/modules` package and PostgreSQL.
- Plan fix after the clone run: the `gofmt -l <directory>` gates were self-failing at HEAD, because about a dozen untouched modules files and about thirty db files are listed (import order). The gates now name only each task's files, and they forbid `gofmt -w` on a directory.
- Owner note: `chatMemoryProcessTask` rises from gocyclo 27 to 29 with 38-20's two checks. CI's only-new-issues reports it at the unchanged declaration line, so it stays quiet. The gocyclo count over the touched packages (modules, backup, followup, grouplore, membermem) stays at 48, so no new function crosses 20.

## Plan-check outcome (Opus, 38-REVIEW-FIX-PLAN-CHECK.md)

Verdict: no blockers, one warning, plans executable as written. Orchestrator rulings:

- WARNING (38-24 task 1 used a real model name as test data): fixed in the plan, the rewritten test uses the neutral value `test-owner/test-model` (matches `featherless.ValidModel`). The page never shows the model name, so the measured lengths do not change.
- INFO (38-20 clock skew, the marker is the later of server time and the Telegram date): accepted. The window is seconds, never the 65-day TTL.
- INFO (id/uk/ru margins of 53/93/108 units): accepted, the extended fit test covers every page state; tracked as a follow-up, not a blocker.
- SAFE-01 wording to apply when requirements are marked complete after verification: "The new tables (`chat_group_lore`, `chat_followups`) are never exported, imported or copied by Copy Settings; a presence `/reset` deletes them and an import that writes a Remembers switch off, or turns it on from off, deletes or empties that switch's data, exactly as turning the switch off on the Settings page does."
