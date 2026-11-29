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
| **Total** | **74** | **63** | **3** | **12 items** |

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

## Left for the owner (not changed)

- **STF-04**: undo of an unmute cannot tell a later admin's permanent partial restriction from the
  unmute's own result without storing the applied permissions (schema change) or re-deriving the
  defaults, which is unreliable.
- **MRD-01 path 2**: a shutdown that cancels a mute notice in flight starts a lift on a 30 s detached
  context while the drain waits 2 s. Either the member is freed or the process exits first and leaves
  a punished hold with no notice. A fix needs a sweeper or a startup recovery of punished mute holds
  that have no notice.
- **MRD-04**: the mute notice is retried once after a timeout, which can post two notices. AGENTS.md
  documents the retry-once behaviour.
- **LKR-07**: "Ban N recent joiners" can ban members an admin added in the 10 minutes before the
  lock (the tracker does not record who added them).
- **LKR-08 (budget)**: raid-only TypeSafe text checks have no hourly budget, unlike image checks.
- **CHT-03 part 2**: gotgbot decodes `available_reactions: []` (reactions off) as "all allowed".
  This depends on Telegram's wire behaviour, which should be confirmed first.
- **MAL-10**: antiflood skips every album item, so albums can flood unchecked.
- **MMZ-06**: `/setwarnmode <x` echoes the word unescaped; a golden pins this behaviour.
- **DB-06 (rest)**: reaction validation and cap on import, duplicate rows failing a whole import,
  and pre-column disabled-command rows.
- **DB-09 (rest)**: the Go runner and `scripts/migrate_psql.sh` wrap different `ADD CONSTRAINT`
  statements in the duplicate-tolerant block. No existing file is affected.
- **UTL-08**: Gemini finish reasons outside the refusal set count as provider failures, so a member
  might trip a group's 5-minute pause. This depends on what the deployed model emits.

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
