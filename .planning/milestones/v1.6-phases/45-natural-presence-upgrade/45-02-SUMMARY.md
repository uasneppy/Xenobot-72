---
phase: 45-natural-presence-upgrade
plan: 02
subsystem: chat, presence, chatprompt
tags: [active-floor, silence-token, vision-chime, featherless, lexguard, stopchat, redis]
requires:
  - phase: 45-natural-presence-upgrade
    plan: 01
    provides: ActiveFloor and ChimeMedia schema/cache/repo fields and apply helpers
provides:
  - FLOW-01 60s Redis active-floor continuation window keyed by (chatID, threadID) with 4-turn burst cap
  - Zero getChatMember pre-gate on idle chatter or human-to-human side-replies
  - Clean [SILENCE] escape without typing, transcript/memory writes, or breaker mutations
  - Phase 44 chatJobOf helper extraction keeping cyclomatic complexity <= 18
  - CHIME-01 vision-aware chime-ins for non-spoiler photos, static regular stickers, and video/GIF thumbnails
  - Post-gate media downloads, 10m per-chat vision cooldown, and Featherless TextOnly abort/UnseenPictureNote fallback
affects: [45-03, 45-04]
tech-stack:
  added: []
  patterns: [pre-authority Redis floor gate, post-gate worker media download, TextOnly vision abort vs caption fallback]
key-files:
  created:
    - xenobot/modules/chat_flow_test.go
  modified:
    - xenobot/modules/presence.go
    - xenobot/modules/chat_watch.go
    - xenobot/modules/chat_run.go
    - xenobot/modules/chat_prompt.go
    - xenobot/modules/chat_media.go
    - xenobot/modules/chat_chime.go
    - xenobot/modules/chat_chime_gate.go
    - xenobot/modules/chat_chime_test.go
    - xenobot/modules/chat_prompt_hygiene_test.go
    - xenobot/utils/chatprompt/chatprompt.go
    - xenobot/utils/chatprompt/chime.go
    - xenobot/utils/chatprompt/chatprompt_test.go
    - xenobot/utils/chatprompt/chime_test.go
key-decisions:
  - Active-floor note injected in chatRequest.User after lore/memory so Static and Dynamic prompt caches stay byte-invariant.
  - Active-floor turns skip typing indicators before response text is ready and skip canned malfunction/allowance replies to avoid spam on unaddressed chatter.
  - Media bytes for chime-ins are downloaded inside chatChimeDecide strictly after chimeTakeGate, vision cooldown, chatChimeAdmit, two-person check, and hourly budget reservation pass.
  - presenceChimeVisionCooldownKey uses presenceChatTag(chatID) + "chime:viscd" so it shares the Redis Cluster {<chatID>} slot with all other chime keys.
status: complete
commits: 2
plan_head_before: 5592120e59a98263825010fdde356f5e99ff32b0
plan_head_after: 92f087a5c5b9efaa3ebd50e2d10aa48c014af9bb
requirements-completed: [FLOW-01, CHIME-01]
completed: 2026-12-08
---

# Phase 45 Plan 02: FLOW-01 Active Floor & CHIME-01 Vision Chime-Ins Summary

**60s `(chatID, threadID)` active-floor continuation with `[SILENCE]` escape and vision-aware photo/sticker/GIF chime-ins with Featherless text-only fallback, all bounded under `StopChat`.**

## Commits
- `8dbed45` — `feat(45-02): implement FLOW-01 60s active-floor continuation and [SILENCE] escape`
- `92f087a` — `feat(45-02): implement CHIME-01 vision-aware chime-ins with Featherless fallback`

## Implemented Behavior
### Task 1 (`FLOW-01` + `chatJobOf` complexity cleanup)
- **Redis floor keys (`presence.go`):** `presenceActiveFloorKey` (`xenobot:chat:floor:<chatID>:<threadID>`) and `presenceActiveFloorBurstKey` (`xenobot:chat:floor:burst:<chatID>:<threadID>`), plus `chatActiveFloorEnqueuedKey` handoff flag so `chatChimeCandidate` skips messages already taken by active floor.
- **Pre-gate before `chatAccept` (`chat_watch.go`):** `chatTryActiveFloor` runs cheap structural checks (non-forwarded, provider configured, `!chatIsStaleMessage`, `!chatReplyTargetsOtherUser`, content present), cached Staff check, `pres.ActiveFloor`, and Redis `chatActiveFloorOpen` *before* calling `chatAccept` (`getChatMember`). When the floor is open, it enforces `chatAccept` (Owner Conversations, Phase 43 `Audience` + `TrustLevel`), lazy `presenceIsLockedDown`, breaker status, cooldown, hourly budget check, and `chatActiveFloorBurstScript` (cap 4 per floor epoch).
- **Prompt & runtime (`chatprompt.go`, `chat_prompt.go`, `chat_run.go`):** Exported `chatprompt.SilenceToken` (`[SILENCE]`) and `chatprompt.ActiveFloorNote` (230 runes, clean of `lexguard`). `chatProcessJob` skips typing on `activeFloor`, routes `[SILENCE]` (before or after `chatGuardEnforce`) through `chatClearActiveFloor` with zero sent messages, zero transcript/memory writes, and zero breaker mutation, and calls `chatArmActiveFloor` (60s TTL on `chatContext()`) after `chatRecordExchangeThread` succeeds (resetting burst on `!job.activeFloor`).
- **Phase 44 review cleanup (`chat_watch.go`):** Extracted `chatTryVocative`, `chatAppendMessageMedia`, `chatPopulateQuoted`, `chatPopulateMemberQuote`, and `chatPopulateBotQuote` from `chatJobOf` so all functions stay well under `gocyclo` limits.

### Task 2 (`CHIME-01` Vision Chime-Ins)
- **Media extraction (`chat_media.go`):** Added `chatExtractChimeMediaRef` admitting non-spoiler photos, static regular stickers (`!IsAnimated && !IsVideo && Type == gotgbot.StickerTypeRegular`), and `Animation.Thumbnail` / `Video.Thumbnail`.
- **Prompting (`chatprompt/chime.go`):** Added `ChimeUserWithMedia` (with `FrameNote` for GIF/video thumbnails and sanitized captions/topics/context lines) and `ChimeUserWithMediaNoMedia` (with `UnseenPictureNote` for caption fallback).
- **Post-gate download & Featherless fallback (`presence.go`, `chat_chime_gate.go`, `chat_chime.go`):** Gated media candidates on `pres.ChimeMedia`, added 10m per-chat `presenceChimeVisionCooldownKey`, deferred `chatDownloadMedia` into `chatChimeDecide` *after* gates, roll, daily cap, two-person guard, and hourly budgets pass, aborted cleanly on `answer.TextOnly && !job.hasText` (zero reply, zero breaker failure, cooldowns + vision cooldown released), fell back to `UnseenPictureNote` when `job.hasText` (caption >= 8 runes), enforced `chatGuardEnforce`, and bounded all downloads/calls under `chatContext()` (`StopChat`).

## Deviations from Plan
- **[Rule 2 - Correctness] Added `chat_chime_gate.go` & `chat_prompt_hygiene_test.go` updates:** Placed vision cooldown helpers alongside existing chime gate helpers in `chat_chime_gate.go` and registered `ActiveFloorNote`, `ChimeUserWithMedia`, and `ChimeUserWithMediaNoMedia` in `TestPromptHygieneZeroFalsePositives`.
- **[Rule 2 - Correctness] Kept `chatChimeRequest` 4-arg signature:** Preserved `chatChimeRequest(ctx, job, entries, transcript)` as a thin wrapper around `chatChimeRequestWithMedia` so existing `chat_lore_callback_test.go` remains untouched.

## Verification
- `CGO_ENABLED=0 go build ./...` — PASS
- `go vet -tags testtools ./...` — PASS
- `make test-shard-check` — PASS
- `go test -tags testtools -race -count=1 ./xenobot/utils/chatprompt` — PASS (`1.081s`)
- `go test -tags testtools -race -count=1 -run '^(TestChatFlow|TestShutdownEndsActiveFloor|TestChatChime|TestChime|TestShutdownEndsChime|TestShutdownEndsChatChime|TestChatAuthority|TestChatWatch|TestChatMedia|TestPromptHygieneZeroFalsePositives|TestShutdownEndsChat$)' ./xenobot/modules` — PASS (`17.868s`)

## Self-Check: PASSED
- Verified all created/modified files exist on disk and commits `8dbed45` and `92f087a` are ancestors of `HEAD`.
