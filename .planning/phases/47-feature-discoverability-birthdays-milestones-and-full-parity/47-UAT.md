---
status: testing
phase: 47-feature-discoverability-birthdays-milestones-and-full-parity
source:
  - 47-VERIFICATION.md
started: 2026-12-08T23:10:00Z
updated: 2026-12-08T23:10:00Z
audit_acknowledged:
  milestone: v1.6
  at: 2026-12-08
  gap_snapshot: "testing::scenarios=4"
---

## Current Test

number: 1
name: CI is green on the Phase 47 head (golangci-lint, the full make test, make test-postgres-integrity)
expected: |
  The CI run of the pull request head is green: Code Quality (golangci-lint v2), the four xenobot/modules shards,
  the other packages, and the PostgreSQL integrity job with the Phase 47 entries of its -run list.
awaiting: user response

## Tests

### 1. CI is green on the Phase 47 head (DISC-01, MIL-01..MIL-03)
how: Open the pull request's latest CI run and read Code Quality, Tests (xenobot/modules 1/4 to 4/4), Tests (other packages) and the PostgreSQL integrity step.
expected: Every job is green; no golangci-lint finding in the Phase 47 files.
why_human: golangci-lint cannot run in the agent environment (its build is go1.25, the module is go1.26); only CI runs the full suite.
result: [pending]

### 2. /features in a real group (DISC-01)
how: In a real Telegram group with several companion switches on (Conversations, a reaction, Birthdays), run /features; turn one off and run it again; run it twice within 15 seconds; run it in a private chat and in a Staff Group.
expected: One card listing exactly the enabled features, with no archive or topic IDs; a second call inside 15 seconds gets no reply; a private chat points to a group; a Staff Group gets the neutral "nothing is on" line.
why_human: Real Telegram rendering and the 15 second cooldown in a real client.
result: [pending]

### 3. A birthday greeting and the Community & Birthdays page on a phone (MIL-01)
how: Turn Birthdays on from Settings > Presence > Room & catch-up > Community & Birthdays on a phone, pick a greeting hour, save /birthday for today's date as a member, and wait for the greeting hour in the group's time zone. Then run /forgetme.
expected: Exactly one quiet (no notification) greeting naming the member inside the 30 minute window after the hour; nothing again the same day; /forgetme removes the saved date and its answer names the birthday; the cb page reads well and its buttons fit on the phone.
why_human: The real clock, time zone, DST and 29 February behaviour and the page layout on a phone cannot be proven without a live bot.
result: [pending]

### 4. A milestone line and a welcome-back (MIL-02)
how: Turn Milestones and Welcome-backs on; add a real member who brings the group to a round count such as 50 or 100; separately have a regular with ten or more active days write after three weeks of silence.
expected: One quiet milestone line after the join and one quiet welcome-back reply to that regular's message, both reading naturally in the group's language.
why_human: Real joins, getChatMemberCount and the tone of the wording need a live group.
result: [pending]

## Summary

total: 4
passed: 0
issues: 0
pending: 4
skipped: 0
blocked: 0

## Gaps

[none yet]
