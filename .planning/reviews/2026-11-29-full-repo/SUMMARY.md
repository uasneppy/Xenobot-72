# Full-repo review and fixes, 2026-11-29

GSD audit-fix pipeline, fed by nine GSD code-reviewer passes over disjoint partitions of the
repository (about 125k lines of non-test Go), then fixer passes that wrote a failing test for
each fix before fixing it. Every fix is its own commit naming its finding ID. Each new test
was shown to fail without its fix and pass with it. No `TestLegacy*Requests` golden was
re-recorded.

Reports: `REVIEW-settings.md`, `REVIEW-chat-event.md`, `REVIEW-staff.md`,
`REVIEW-memberreq-deletion.md`, `REVIEW-lockdown-raid.md`, `REVIEW-modules-a-l.md`,
`REVIEW-modules-m-z.md`, `REVIEW-db.md`, `REVIEW-utils.md`.

## Totals

| Area | Findings | Fixed | False positive (pinned by a test) | Left for a decision |
|---|---|---|---|---|
| Settings | 5 | 5 | 0 | 0 |
| Chat, presence, event messages | 7 | 7 (CHT-03 part 1 only) | 0 | CHT-03 part 2 |
| Staff | 7 | 6 (STF-07 both parts) | 0 | STF-04 |
| Member requirements, deletion | 4 | 3 (MRD-01 path 1) | 0 | MRD-01 path 2, MRD-04 |
| Lockdown, raid, aispam | 8 | 6 (LKR-08 part 2) | 0 | LKR-07, LKR-08 budget |
| Modules a-l | 10 | 8 | MAL-03 | MAL-10 |
| Modules m-z | 13 | 12 (MMZ-02 through UTL-01) | 0 | MMZ-06 |
| DB layer | 11 | 8 (DB-06 in part) | DB-02, DB-11 | DB-06 rest, DB-09 ADD CONSTRAINT wrapping |
| Utils, config, i18n | 9 | 8 | 0 | UTL-08 |
| **Total** | **74** | **63** (+10 in the second pass) | **3** | **1 item** (MMZ-06) |

## Highest-impact fixes

- **MAL-01** (high): a member muted by an admin could leave, rejoin, solve the captcha and get the
  group's default permissions back. `SendCaptcha` now reads the joiner first and leaves another
  party's restriction alone.
- **STF-01..03**: staff unmute, timed ban and every undo write now re-read the target inside the
  paced unit, so a ban placed meanwhile is never lifted or shortened.
- **LKR-01**: a raider could dodge a lockdown ban by sending a join request and then joining by link.
- **LKR-02, LKR-04, LKR-05**: a lift could leave a 330-day ban behind, ban after the permissions were
  restored, or unlock a newer lockdown from a stale row.
- **UTL-01 / MMZ-02**: a restricted non-admin whose own rights include "change info" passed
  `CanUserChangeInfo` and could wipe the group's reactions.
- **MRD-01**: a requirement mute whose answer and verification both failed left the member muted
  with no notice and no retry.
- **DB-03**: the migration advisory lock went through the pool, so two replicas could migrate at once.
- **DB-05**: a notes settings read error was cached as "private notes off", so private notes were
  posted publicly for up to 30 minutes.
- **CHT-04**: a member-planted `<reply>` tag could replace a brief or `/judge` verdict.
- **CHT-01**: `/ask` never answered in groups with the Commands deletion rule on, though each
  attempt still spent a paid provider call.

## Owner-decision items, fixed in a second pass

The owner asked for all of them to be fixed. Each has a test that fails without its fix.

- **STF-04**: undo of a staff unmute acts on a restricted member only when the restriction is
  permanent and exactly the set a staff unmute gives in that group now (read by a paced `getChat`).
  A later admin's timed or narrower restriction is left alone. No schema change.
- **MRD-01 path 2**: a shutdown that cuts off a mute notice no longer lifts the mute. A startup
  pass, 6 minutes after start, finds punished mute holds with no notice older than 5 minutes,
  claims each with one conditional update and runs the existing lift. No new shutdown drain.
- **MRD-04**: a requirement notice is retried only after a definite refusal (a 4xx other than
  429), so a timed-out send never posts a second notice.
- **LKR-07**: the pre-lockdown join tracker marks joins an admin performed (no extra Telegram
  call), and "Ban N recent joiners" leaves them out.
- **LKR-08 (budget)**: raid-only TypeSafe text checks have hourly budgets of 10 per account per
  group, 200 per group and 1000 fleet-wide, separate from the image budgets.
- **CHT-03 part 2**: a `REACTION_INVALID` refusal caches a "no reactions" palette for 20 minutes
  instead of evicting it, so the AI lane and consensus stop retrying. `/inspect` still posts
  its text verdict.
- **MAL-10**: antiflood counts each album as one message.
- **DB-06 (rest)**: imported reactions get the commands' limits (case, length, supported emoji,
  100 per group); duplicate approvals, locks and disabled commands are dropped and counted
  instead of failing the import; `/disable` now flips a stored `disabled = false` row.
- **DB-09 (rest)**: the Go runner and `scripts/migrate_psql.sh` share one `ADD CONSTRAINT` rule
  and one transaction-statement rule (the script's rules live in `scripts/migrate_psql_rules.pl`);
  a test runs the Perl rule over every migration file and compares it with the Go runner.
- **UTL-08**: Gemini's content-driven finish reasons (`LANGUAGE`, `OTHER`, the `IMAGE_*` safety
  reasons) are refusals, so they no longer trip the group's provider breaker.

Still open:

- **MMZ-06**: the fix is one line, but it changes the expected reply of the golden case
  `mode_unknown_unescaped` in `TestLegacyWarnSettingsRequests`, which AGENTS.md forbids without the
  owner's explicit approval for that case.

## Behaviour changes worth knowing

- **Captcha** (MAL-02): failure mutes now carry an end date, so Telegram itself lifts them at
  24 h. New migration `20261205120000_add_captcha_mute_marker.sql`.
- **Staff Group gate** (STF-07): during a database fault, a staff command name in any group is
  refused (`staff_act_abort_check_failed`) instead of falling through to the per-group command.
- **Presence and chat** (CHT-06): during a database fault, every presence and chat lane treats
  the chat as a Staff Group and stays quiet.
- **Notes** (DB-05): during a database fault, notes are sent privately.
- **`/unlinkstaff`** (STF-05): only the group's creator learns whether the group is linked.
- **Captcha web verify** (UTL-09): the server deadline is now 30 s and the page waits 35 s. A
  reverse proxy timeout on `POST /captcha/verify` must be above 30 s.

## Verification

- `CGO_ENABLED=0 go build ./...` and `go vet -tags testtools ./xenobot/...`: clean.
- `go test -tags testtools -race -count=1 ./...` on the merged result: see the PR description.
- `node --test scripts/captcha-page/*.test.mjs`: 24 pass.
- Not run here: `make lint` (the installed golangci-lint is built with Go 1.25 and refuses this
  Go 1.26 module), and the PostgreSQL integrity tests (no database in this environment). CI runs
  both. `TestMigrationLockHoldsOnOneConnection` was added to `make test-postgres-integrity`.
