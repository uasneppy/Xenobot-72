---
phase: 39-shows-up
plan: 14
subsystem: presence
tags: [presence, media-banter, stickers, gifs, conversation]

requires:
  - phase: 39-shows-up
    provides: media list repository (39-03), media screen that fills it (39-08), showsUpRecordContext and showsUpRateLimited (39-11), retention (39-13)
provides:
  - showsup_banter.go, the answer-in-kind branch of the conversation job (P39-11, P39-12)
  - chatJob.banterKind, chatJob.pres and chatJobPresence (the job's one presence read)
  - chatVoiceOfJob and chatVoiceFrom (request building reuses the job's read)
  - the media counters showsUpBanterSentCount, showsUpBanterMissedCount, showsUpBanterDroppedCount (P39-23, for plan 39-16)
affects: [39-15, 39-16, 39-17]

actuals:
  tokens: 40000
  tasks: 1
  commits: 1
plan_head_before: eabceba
plan_head_after: 112e6725b525d5ff0d23aa879ef10fc82cbb0ff0

key-files:
  created:
    - xenobot/modules/showsup_banter.go
    - xenobot/modules/showsup_banter_test.go
  modified:
    - xenobot/modules/chat_run.go
    - xenobot/modules/chat_watch.go
    - xenobot/modules/chat_style.go
    - xenobot/modules/chat_prompt.go
    - AGENTS.md

key-decisions:
  - "Blocks T1, N1, C1 to C8 and D1 to D3 were applied verbatim; every anchor was checked to occur exactly once first."

requirements-completed: []

status: complete
---

# Phase 39 Plan 14: Media banter Summary

A member's bare sticker or GIF (no caption) that replies to one of the bot's messages is now sometimes answered with one item of the group's own list instead of text, inside the conversation job after the member's cooldown and before the breaker and the budgets (10 minute chat cooldown, 6 a day, 50% roll, never the same item twice in a row, a stale item deleted on its 400). One commit (112e672).

## What was built

- `showsup_banter.go`: the branch `showsUpBanter`, the gate script (cooldown, day cap and last item in one round trip), the pure choice, the send through `chatPaced` as a reply with `AllowSendingWithoutReply` false, the outcome table (sent, shutdown, deleted target, 429, other 400, unknown) and the three counters.
- `chat_watch.go`: `chatJobOf` sets `job.banterKind`. `chat_run.go`: the two new job fields, `chatJobPresence` and the branch right after the member's cooldown. `chat_style.go`: `chatVoiceOf` delegates to `chatVoiceFrom`, `chatVoiceOfJob` reuses the job's read. `chat_prompt.go`: `chatBuildRequest` calls `chatVoiceOfJob`.
- `TestShowsUpBanter` (eight subtests) with its own toolkit.
- AGENTS.md: D1 to D3 as the plan gives them (shutdown sentence, Presence sentences, test family sentence).

## Deviations from Plan

None - plan executed exactly as written. Ruling lines: none needed; all code and AGENTS.md anchors matched.

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^TestShowsUpBanter$' ./xenobot/modules` failed to build with `undefined: showsUpBanterRoll`, `undefined: showsUpBanterPick`, `undefined: showsUpBanterGIF`, `undefined: showsUpBanterCooldownKey` (and more, stopped after ten errors).
- Green: the ten-test command (`TestShowsUpBanter|TestChatProvidersRequest|TestChatMediaRecognitionAllProviders|TestChatWatcherAnswers|TestChatEndToEnd|TestChatWatchSharesPresenceReads|TestCommandRepliesStayInsideTheHandler|TestChimeGuards|TestChatMemoryGuards|TestChatLoreGuards`, `-v`): ten top-level PASS, eight `TestShowsUpBanter/` subtests PASS, `ok 6.8 s`.
- `-run 'ChatStyle|ChatBuildRequest|Chime|FollowupWorker|ChatWatch|ChatMedia|ChatAudio|ShutdownEndsChat|ChatLanguage|ChatDeleted|ChatAsk|SettingsGesturesMedia' ./xenobot/modules`: ok 15.3 s. `go test -tags testtools -race -count=1 .`: ok 1.1 s (the plan modified no other package besides xenobot/modules). gofmt on the six Go files: nothing. `golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`
- Mutations a to i (each reverted; `git diff` afterwards shows only the intended edits, no `.bak` left) each failed exactly in the named subtest: (a) refused_item_is_deleted, (b) and (h) and (i) switched_off,_in_a_Staff_Group..., (c) and (g) never_the_same_item_twice..., (d) lost_roll..., (e) deleted_reply_target..., (f) rate_limit_falls_through_to_text,_an_unknown_outcome....
- Gates: `if job.banterKind != "" && showsUpBanter(ctx, root, client, &job) {` 1; branch line between the cooldown and `breaker := chatBreaker(job.provider)` prints 1; `voice := chatVoiceOfJob(ctx, job)` 1; `chatVoiceOf` signature kept; non-comment `FileID` lines in showsup_banter.go 2, log lines carrying a file ID 0; `grep -c TestShowsUpBanter AGENTS.md` 3; main.go, xenobot/db, xenobot/utils, xenobot/i18n, locales, migrations, go.mod, go.sum untouched.

## Commits

- `112e672` feat(showsup): answer a sticker or GIF with one of the group's own

## Known Stubs

None.

## Threat Flags

None.

## Artifacts produced

Verified by grep: in `showsup_banter.go` the constants `showsUpBanterSticker` (:29), `showsUpBanterGIF` (:30); vars `showsUpBanterChance = 50`, `showsUpBanterRoll`, `showsUpBanterPick`, `showsUpBanterCooldown = 10 * time.Minute`, `showsUpBanterDayCap = 6`, `showsUpBanterDayTTL = 48h`, `showsUpBanterLastTTL = 7*24h`, `showsUpBanterMedia = presence.ListMedia`, `showsUpBanterDelete = presence.DeleteMediaByID`, the three `atomic.Int64` counters, `showsUpBanterGateScript`; functions `showsUpBanterCooldownKey`, `showsUpBanterDayKey`, `showsUpBanterLastKey`, `showsUpBanterKindOf`, `showsUpBanter`, `showsUpBanterGate`, `showsUpBanterGiveBack`, `showsUpBanterChoose`, `showsUpBanterSend`, `showsUpBanterRefused`, `showsUpBanterRecord`. `chat_run.go`: `chatJob.banterKind` (:89), `chatJob.pres` (:92), `chatJobPresence` (:420). `chat_style.go`: `chatVoiceOfJob` (:53), `chatVoiceFrom` (:64). Test file: `TestShowsUpBanter`, `showsUpBanterClient` (`fail`, `sent`), `showsUpBanterSent`, `showsUpBanterEnv` (`banterOn`, `add`, `items`, `replyWith`, `next`, `cooldownHeld`, `dayCount`, `methods`), `newShowsUpBanterEnv`, `showsUpBanterErr`.

## Notes for the next plan

- The counters for plan 39-16's `/stats` section are `showsUpBanterSentCount`, `showsUpBanterMissedCount`, `showsUpBanterDroppedCount` (package `modules`, `atomic.Int64`); a deleted target and a shutdown count in `chatShedCount`, an unknown outcome in `chatFailedCount`.
- Mutation runs rebuild the test binary each time (about 40 s under -race); run them in the background and back files up with copies, never `git checkout` while edits are uncommitted.

## Self-Check: PASSED
