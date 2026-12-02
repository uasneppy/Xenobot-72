---
phase: 38-remembers
plan: 08
subsystem: chat
tags: [lore, gate, lua, message-log]

requires:
  - phase: 38-remembers
    provides: chat_lore.go with chatLoreFor (38-07), presence.Settings.LoreEnabled
provides:
  - chatLoreGate (one Lua script) and chatLoreAfterLog called from chatLogWatch
  - chatLoreTask, the chatLoreOffer seam (no-op until 38-09 wires the lane)
  - presenceLoreCountKey, presenceLoreCooldownKey, presenceLoreDayKey
affects: [38-09 lore lane and job]

actuals:
  tokens: 11000
  tasks: 2
  commits: 1
plan_head_before: 4be370c
plan_head_after: 3e5606296a81d78eb927033a6889414b6e8084ef

key-files:
  created:
    - xenobot/modules/chat_lore_gate_test.go
  modified:
    - xenobot/modules/chat_lore.go
    - xenobot/modules/chat_log.go
    - xenobot/modules/presence.go
    - AGENTS.md

key-decisions:
  - "The Conversations check (settings.Enabled) lives in chatLoreAfterLog, because chatLogWatch itself checks only LogEnabled."
  - "chatLogWatch now returns after a failed write, so the gate runs only after a successful new-message record."

requirements-completed: []
status: complete
---

# Phase 38 Plan 08: The lore gate in the log watcher Summary

**After the message log records a new message, one Lua script counts it and lets a lore run through only after 150 messages, outside a 6 hour cooldown and under 3 runs a day, and only for chats with Conversations, Message log and Lore on that are no Staff Group (one commit).** Requirement IDs LORE-01 and SAFE-01 are left unmarked by the orchestrator's bookkeeping override.

## What was built

- `chat_lore.go`: `chatLoreTask{chatID, provider}`, `chatLoreOffer` (a `func(chatLoreTask) bool` variable, no-op default returning false), `chatLoreThreshold` 150, `chatLoreCooldown` 6 h, `chatLoreDayCap` 3, the gate script copied verbatim from the Opus task (`chatLoreGateScript`), `chatLoreGate` (nil client false, bounded by `chatRedisTimeout`, day from `chimeDayOf`, a Redis error is false with one Debug line using `chatRedisErrClass`) and `chatLoreAfterLog` (order: `Enabled && LogEnabled` and a client, `presenceIsStaffGroupMemo`, `presenceSettingsOnce` with `LoreEnabled`, the gate, then the offer with the group's provider).
- `presence.go`: `presenceLoreCountKey` (`lore:n`), `presenceLoreCooldownKey` (`lore:cd`), `presenceLoreDayKey` (`lore:day:<day>`), next to the chime keys, under the same `{<chat>}` hash tag.
- `chat_log.go`: `chatLogWatch` returns after a failed write and calls `chatLoreAfterLog(ctx, chat.Id, settings, client)` only when `ctx.EditedMessage == nil`.
- `AGENTS.md`: the sentence `runs the lore gate (Phase 38)` in the group `14` list entry, and a paragraph in the Chat bullet's log-watcher text (switches, keys, 150 / 6 h / 3 a day, counted before any job, no Redis call while off, no new group, drain or command).

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^TestChatLoreGate$' ./xenobot/modules` failed to build (`undefined: chatLoreTask`, `chatLoreOffer`, `chatLoreThreshold`, `chatLoreGate`, `presenceLoreCountKey`).
- Green with `-v`: `--- PASS` for `TestChatLoreGate` (script thresholds, cooldown with `mr.FastForward(chatLoreCooldown)`, refill, day cap of 2; two clients racing 40 calls from a refilled counter give exactly one run; nil client; through the dispatcher three logged messages offer exactly one task for the group's provider while an edit and a slash text count nothing, counter 2 before the third; lore off leaves no `lore` key; Staff Group; Conversations off; no Redis) and `TestChatWatchSharesPresenceReads` unchanged.
- Regression, all PASS: `TestChatLogWatcher`, `TestChatLogWatcherNeverEndsUpdate`, `TestChatLogWatcherGroupReached`, `TestChimeWatchMakesNoRedisCallWhenOff`, `TestChatMemoryGuards`, `TestChimeGuards`.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- Acceptance greps: `chatLoreAfterLog` in `chat_log.go` is 1 call site; `grep -c "lore gate" AGENTS.md` is 2; `runs the lore gate (Phase 38)` is 1; the commit holds AGENTS.md and subject and trailers match; `git status --short` is clean.

## Commits

- `3e56062` feat(remembers): lore gate counted from the message log

## Deviations from Plan

None. One small addition: `chatLoreAfterLog` also returns when the Redis client is nil, so no Redis-dependent work is attempted without Redis (the plan's "no redis" subtest is covered earlier by `chatLogWatch` itself).

## Known Stubs

`chatLoreOffer` defaults to a no-op that returns false; plan 38-09 points it at `chatLoreEnqueue`. This is the plan's own interface.

## Threat Flags

None. T-38-21 (one script, hash tag, counted before any job, race subtest), T-38-22 (all opt-in checks before any Redis call) and T-38-23 (errors are false, the watcher still ends no update) are mitigated as planned; go.mod and go.sum untouched.

## Self-Check: PASSED
