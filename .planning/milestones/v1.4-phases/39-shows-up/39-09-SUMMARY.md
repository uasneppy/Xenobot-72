---
phase: 39-shows-up
plan: 09
subsystem: presence
tags: [presence, reactions, archive, consensus, highlight]

requires:
  - phase: 39-shows-up
    provides: presence.Settings ReactTranslate, ReactRemind, ReactHighlight (plan 39-03), the Gestures sub-page and media screen (plans 39-07, 39-08)
provides:
  - Reaction command table (translate, remind, highlight) and the exclusion sets showsUpExcluded and showsUpArchiveExcluded
  - showsUpHandleHighlight, an admin's or anonymous admin's 🏆 archives at once
  - presenceArchiveClaimAndDeliver shared by the archive vote path and the highlight
  - Command emoji kept out of Emoji Consensus (and its retry), the AI reaction palette and (🤓, 🫡) the archive count
affects: [39-10, 39-11]

actuals:
  tokens: 45000
  tasks: 1
  commits: 1
plan_head_before: f3b5cb0
plan_head_after: 6f8ecfe

key-files:
  created:
    - xenobot/modules/showsup_reactions.go
    - xenobot/modules/showsup_reactions_test.go
  modified:
    - xenobot/modules/presence_reactions.go
    - xenobot/modules/presence_archive.go
    - xenobot/modules/chat_react.go
    - AGENTS.md

key-decisions:
  - "Blocks T1, N1, C1-C11 and D1-D2 applied verbatim, extracted from the plan text by script (not retyped)."

requirements-completed: []

status: complete
---

# Phase 39 Plan 09: Reaction routing and exclusions Summary

An administrator's or anonymous admin's newly added 🏆 now sends a message straight to the Highlights Archive through the archive's own claim, and while a command's switch is on its emoji is never mirrored, never picked by the bot and (🤓, 🫡) never an archive vote. One commit (6f8ecfe).

## What was built

- `showsup_reactions.go`: constants `showsUpCmdTranslate`, `showsUpCmdRemind`, `showsUpCmdHighlight`, the `showsUpCommands` table, `showsUpExcluded`, `showsUpArchiveExcluded`, `showsUpCommandSet`, `showsUpWithout` (returns its input when nothing is excluded) and `showsUpHandleHighlight`.
- `presence_reactions.go`: the highlight branch runs after retraction and before the `mru.User == nil` return; consensus and `presenceConsensusRetry` filter command emoji.
- `presence_archive.go`: `presenceArchiveFilterEmojis` and `presenceArchiveOp` take an excluded set; the claim-and-deliver tail of `presenceArchiveTrackAndCheck` moved unchanged into `presenceArchiveClaimAndDeliver`.
- `chat_react.go`: `chatReactJob.excluded`, filled in `chatReactWatch`, palette filtered right after `presenceAllowedPalette` and before any budget.
- AGENTS.md: D1 (Presence bullet) and D2 (test families).

## Deviations from Plan

None - plan executed exactly as written.

## Verification

- Red: modules command failed to build (`undefined: showsUpCmdHighlight`, `undefined: showsUpCmdTranslate`, `undefined: showsUpCmdRemind`).
- Green: `go test -tags testtools -race -count=1 -run '^(TestShowsUpDispatchOrder|TestShowsUpExclusions|TestShowsUpHighlight)$' -v ./xenobot/modules`: three top-level and eleven subtests PASS (`ok ... 3.480s`).
- `go test -tags testtools -race -count=1 -run 'PresenceArchive|PresenceConsensus|PresenceRetract|PresencePMBrief|PresenceMirror|PresenceDiff|ChatReact|ChatWatchSharesPresenceReads|ShutdownEndsPresenceReaction|ShutdownEndsChatReact|ReactionsSmart|CatSticker|SetArchive' ./xenobot/modules`: `ok ... 9.400s`, existing tests unedited.
- `go test -tags testtools -race -count=1 .`: `ok`. `gofmt -l` on the five Go files: nothing. `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- Mutations a to h (each reverted, files identical afterwards) all FAILED in the subtest named by the plan; (a) and (h) also fail the anonymous-admin subtest because the moved block sits after the anonymous return.
- Gates: `presenceArchiveClaimAndDeliver(` 1, `showsUpArchiveExcluded(settings)` 1, `showsUpWithout(` 3 in presence_reactions.go, AGENTS.md `showsUpHandleHighlight` 1 and `TestShowsUpHighlight` 2; the commit touches no chat_run.go, xenobot/db, locales, main.go, go.mod, go.sum or migrations.

## Commits

- `6f8ecfe` feat(showsup): route the reaction commands and archive an admin's highlight

## Known Stubs

None.

## Threat Flags

None.

## Artifacts produced

Confirmed present: constants `showsUpCmdTranslate`, `showsUpCmdRemind`, `showsUpCmdHighlight`; type `showsUpCommand` and `showsUpCommands`; `showsUpExcluded`, `showsUpArchiveExcluded`, `showsUpCommandSet`, `showsUpWithout`, `showsUpHandleHighlight`; `presenceArchiveClaimAndDeliver`, `presenceArchiveFilterEmojis` and `presenceArchiveOp` with the excluded argument; `chatReactJob.excluded`; tests `TestShowsUpDispatchOrder`, `TestShowsUpExclusions`, `TestShowsUpHighlight` with `showsUpArchiveTarget`, `showsUpArchiveSettings`, `showsUpAdmins`, `showsUpArchiveChat`, `showsUpReactAs`.

## Self-Check: PASSED
