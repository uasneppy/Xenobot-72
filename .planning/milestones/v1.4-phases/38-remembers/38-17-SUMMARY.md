---
phase: 38-remembers
plan: 17
subsystem: testing
tags: [e2e, lore, follow-ups, retention, dispatcher]

requires:
  - phase: 38-remembers
    provides: lore gate, job and callback (38-08 to 38-10), follow-up writer and worker (38-10 to 38-12), Remembers page (38-13 to 38-15), chatForgetMember (38-09)
provides:
  - TestRemembersEndToEnd (subtests follow-up, lore callback, leave, forgetme, clear), file xenobot/modules/remembers_e2e_test.go
affects: [38-18, 38-19]

actuals:
  tokens: 4000
  tasks: 2
  commits: 1
plan_head_before: e26d0fc3884087a96569cf4a938995ae1abe30ef
plan_head_after: 44a92d8

key-files:
  created:
    - xenobot/modules/remembers_e2e_test.go

key-decisions:
  - "The owner's own session performs the pm presses that the Opus plan calls an admin's, as TestChimeEndToEnd does; the owner is a live creator so every right holds."

requirements-completed: []
status: complete
---

# Phase 38 Plan 17: End to end Summary

**Through the real dispatcher with only Telegram, the clock and the provider faked, a dated plan told on Tuesday gets exactly one follow-up line on Saturday after 10:00 group time, lore written by a gate run reaches the next conversation request and an admin's Clear removes it, and a member who leaves or runs /forgetme leaves no notes and no follow-ups.** Requirement IDs LORE-03, LORE-04, FUP-02, RET-01 and RET-02 are left unmarked by the orchestrator's bookkeeping override.

## What was built

`xenobot/modules/remembers_e2e_test.go` (test only, no production change). Toolkit `remembersE2E` combines the settings environment (private menu, real button presses) with `newChatEnvFor` over the same group (`LoadChat`, `LoadGreetings`, miniredis, scripted provider), `followupNow` and `chatMemoryNow` on one settable clock and `chatTimezoneLookup` = Europe/Kyiv. Every subtest builds its own environment; the owner turns Conversations (toggle and Yes card), the Message log and Memory on from page `p`, and navigates Presence, Personality, Remembers by drawn buttons to flip Lore and Follow-ups.

- **follow-up**: Alice mentions the bot on Tuesday 2026-12-01 12:00; the provider answers the reply, then the writer (note plus `has a driving test`, 2026-12-04). Saturday 09:30 a cycle claims 0 rows and the provider is not asked; 10:05 one cycle claims 1 row and posts one line replying to Alice's message (`AllowSendingWithoutReply` false), the row is deleted; a second cycle claims nothing and posts nothing (T-38-54).
- **lore callback**: lore on, three member messages with the gate threshold at 3; nothing runs after two, the lore job runs after the third and stores `Fridays are quiz night`; Bob's mention produces a conversation request whose user text holds `- Fridays are quiz night`.
- **leave**: Alice's note and plan created by the real writer, then a `chat_member` left update through `LoadGreetings`: her notes and follow-ups are gone, another member's notes stay, and a later cycle claims nothing (T-38-55).
- **forgetme**: `/forgetme` answers `chat_forgetme_done`, notes and follow-ups gone, a later cycle at 10:05 posts nothing.
- **clear**: with lore stored, a request carries the lore section; the admin's Clear (ask button, then the drawn Yes) empties the lore and the next request has neither the item nor the section header.

## Deviations from Plan

**1. [Rule 3 - Blocking] `chatLoreMinEntries` is swapped to 2 in "lore callback".** The plan names only the threshold swap to 3, but the job sheds a run with fewer than `chatLoreMinEntries` (default 20) log entries, so three messages never reach the provider. The existing lore tests swap it the same way (`newChatLoreEnv`). No production change.

**2. The Clear subtest refreshes the Remembers page before pressing Clear** (a typed `a=pm` press), because the page drawn at setup had no lore and therefore no Clear row; the lore is seeded after it to prove the request had lore before the Clear. The Clear ask and Yes are presses of buttons drawn on that refreshed page.

No other deviations. The test needed no production fix: every earlier plan's code behaved as predicted.

## Verification

- `go test -tags testtools -race -count=1 -run '^TestRemembersEndToEnd$' -v ./xenobot/modules`: PASS, five subtests passing (follow-up 2.7 s including first-use setup, the others 0.1 s each), `ok ... 4.3s` for the whole run including build, test itself 3.1 s (under the 5 s limit).
- `go test -tags testtools -race -count=1 .` (root package): `ok  github.com/uasneppy/Xenobot-72  1.117s`. No other package was modified.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- `gofmt -l xenobot/modules/remembers_e2e_test.go`: prints nothing.

## Commits

- 44a92d8 `test(remembers): end-to-end proof of lore, follow-ups and retention`

## Known Stubs

None.

## Threat Flags

None. T-38-54 and T-38-55 are mitigated and tested by the subtests above; no new dependency (go.mod and go.sum untouched).

## Artifacts produced

Test `TestRemembersEndToEnd` (subtests follow-up, lore callback, leave, forgetme, clear) in `xenobot/modules/remembers_e2e_test.go`: confirmed present.

## Self-Check: PASSED

`xenobot/modules/remembers_e2e_test.go` exists, commit 44a92d8 is an ancestor of HEAD, subject and both trailers verified, tree clean apart from this summary.
