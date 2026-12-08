---
phase: 45-natural-presence-upgrade
plan: 03
subsystem: chat, presence, chatprompt, i18n
tags: [banter-moods, chime-media, rituals, topics, weekly-digest, lexguard, stopchat, redis]
requires:
  - phase: 45-natural-presence-upgrade
    plan: 01
    provides: ChatPresenceMedia.Label, MorningHour/NightHour, RitualThreadID, WeeklyDigest/DigestWeekday/DigestHour schema/cache/repo helpers
  - phase: 45-natural-presence-upgrade
    plan: 02
    provides: CHIME-01 media chime pipeline and chat_prompt_hygiene_test fixtures
provides:
  - BANTR-01 mood taxonomy (laugh, love, hype, applause, sad) with ChatPresenceMedia.Label + Sticker.Emoji fallback + lexguard hygiene
  - Opt-in [[MEDIA:<mood>]] chime-in media drops with unconditional tag stripping before chatGuardEnforce and showsUpBanterGate rate-limiting
  - RIT-01 configurable MorningHour/NightHour slots, LogEnabled+LoreEnabled lore and ChimeTopics prompt injection, and RitualThreadID delivery with 400 thread-not-found self-heal
  - Synchronous /setritual and /unsetritual commands keeping repliesGuardAllowed empty
  - RIT-02 Weekly Facility Digest inside showsUpRitualOffer under StopChat with ISO-week Redis deduplication, !conv.LogEnabled privacy gate, anonymized first-name log summary, and chatGuardEnforce("digest")
affects: [45-04]
tech-stack:
  added: []
  patterns: [canonical mood taxonomy + emoji fallback, unconditional prompt-tag stripping, 400 thread-not-found self-heal, ISO-week digest dedup]
key-files:
  created: []
  modified:
    - xenobot/utils/chatprompt/chime.go
    - xenobot/utils/chatprompt/chime_test.go
    - xenobot/utils/chatprompt/showsup.go
    - xenobot/utils/chatprompt/showsup_test.go
    - xenobot/modules/showsup_banter.go
    - xenobot/modules/showsup_banter_test.go
    - xenobot/modules/chat_watch.go
    - xenobot/modules/chat_run.go
    - xenobot/modules/chat_chime.go
    - xenobot/modules/chat_chime_test.go
    - xenobot/modules/presence.go
    - xenobot/modules/presence_archive.go
    - xenobot/modules/presence_archive_test.go
    - xenobot/modules/presence_reactions.go
    - xenobot/modules/showsup_ritual.go
    - xenobot/modules/showsup_ritual_test.go
    - xenobot/modules/chat_prompt_hygiene_test.go
    - locales/en.yml
    - locales/uk.yml
    - locales/ru.yml
    - locales/es.yml
    - locales/fr.yml
    - locales/pt.yml
    - locales/id.yml
    - locales/hi.yml
key-decisions:
  - showsUpBanterSendChimeMedia takes *redis.Client rather than gotgbot.BotClient (which is already on *gotgbot.Bot) because showsUpBanterGate and showsUpBanterLast require Redis.
  - Digest outcomes fold into existing showsUpRitualSentCount/SkippedCount/FailedCount so chatShowsUpStatsSection remains byte-compatible with TestShowsUpStats.
  - RitualUserWithContext produces byte-identical output to RitualUser when both loreLines and topics are empty.
  - Added 6 ritual command keys across all 8 locales/*.yml files so /setritual and /unsetritual work across every supported language and satisfy make check-translations and TestLocaleStyle.
status: complete
commits: 2
plan_head_before: f632edbeb2ce216ccdf46d80df97d9dc67c9edaf
plan_head_after: 82094187f40916dde7f7a4a820770bc5d72a440a
requirements-completed: [BANTR-01, RIT-01, RIT-02]
completed: 2026-12-08
---

# Phase 45 Plan 03: BANTR-01 Mood Banter & RIT-01/RIT-02 Rituals & Weekly Digest Summary

**Canonical 5-mood banter with `[[MEDIA:<mood>]]` chime-in drops, configurable lore/topic/thread rituals with `/setritual` & `/unsetritual`, and a privacy-gated Weekly Facility Digest under `StopChat`.**

## Commits
- `355e820` — `feat(45-03): implement BANTR-01 mood banter and chime media drops`
- `8209418` — `feat(45-03): implement RIT-01 configurable/topic rituals and RIT-02 weekly digest`

## Implemented Behavior
### Task 1 (`BANTR-01`: Mood Taxonomy & Chime Media Drops)
- **Mood taxonomy & hygiene (`showsup_banter.go`):** Added canonical moods (`laugh`, `love`, `hype`, `applause`, `sad`), emoji and synonym normalization (`showsUpCleanMediaMood`, `showsUpMediaMoodCluster`, `showsUpMoodFromEmoji`, `showsUpBanterAvailableMoods`), 4-tier mood-aware picker `showsUpBanterChoose(items, kind, mood, last)` avoiding consecutive repeats when alternatives exist, and `lexguard` checks in `showsUpBanterHistoryLabel`.
- **Trigger mood capture (`chat_watch.go`, `chat_run.go`):** Captured sticker emoji into `chatJob.banterEmoji` when `banterKind == showsUpBanterSticker && msg.Sticker != nil` so sticker banter triggers prefer matching pack moods.
- **Chime media drops (`chatprompt/chime.go`, `chat_chime.go`, `showsup_banter.go`):** Added `chatprompt.ChimeMediaDropNote` (listing available moods for the chat's pack), `chatExtractMediaTag` (stripping `[[MEDIA:<mood>]]` unconditionally before `chatGuardEnforce` and Telegram send), and `showsUpBanterSendChimeMedia` gated by `showsUpBanterGate`, `Presence` + `Banter` enabled checks, and thread routing (`chatChimeThreadID` via `ReplyParameters` when in a topic).

### Task 2 (`RIT-01` & `RIT-02`: Configurable Topic Rituals & Weekly Facility Digest)
- **Prompts (`chatprompt/showsup.go`):** Added `RitualUserWithContext(kind, chatTitle, groupLang, weekday, loreLines, topics)` (with `RitualUser` delegating directly), `DigestMaxTokens=2000`, `DigestMaxRunes=900`, `DigestSystem`, and `DigestUser`.
- **Configurable hours, context, & topic self-heal (`showsup_ritual.go`):** Normalized configured `MorningHour` (5..12) and `NightHour` (18..23) in `showsUpRitualSlot` / `showsUpRitualDueAt`; injected lore (only when `conv.LogEnabled && pres.LoreEnabled`, filtered through `lexguard` and `chatprompt.Clean`) plus `ChimeTopics` (`presence.ChimeTopicList`); routed ritual and digest sends via `MessageThreadId` (`RitualThreadID`), recording bot turns with `chatRecordBotTurn(..., task.threadID, ...)`; self-healed `RitualThreadID` to `0` on Telegram 400 `thread not found` via `showsUpRitualClearThread` without triggering failure counters or provider breakers.
- **Ritual topic commands (`presence_archive.go`, `presence_reactions.go`):** Registered `/setritual` and `/unsetritual` in `LoadPresence` with synchronous handler replies (keeping `repliesGuardAllowed` empty) and 6 new localized strings across all 8 `locales/*.yml` files.
- **Weekly Facility Digest (`presence.go`, `showsup_ritual.go`):** Added `presenceDigestDoneKey` (`8 * 24h` TTL) for ISO-week deduplication; scheduled digest offers inside `showsUpRitualOffer` (zero new goroutines, drains, or `main.go` changes); enforced `!conv.Enabled || !conv.LogEnabled` before reading Redis `chat_log`; anonymized entries to first-name only with `@mention`, URL, and `lexguard` scrubbing (`showsUpDigestLogLines`, `showsUpDigestFormatEntry`, `showsUpDigestScrubText`); enforced `chatGuardEnforce` on lane `digest` and `StopChat` cancellation semantics (`TestShutdownEndsShowsUpDigest`).

## Deviations from Plan
- **Verified prompt hygiene & budget coverage:** Registered `ChimeMediaDropNote`, `RitualUserWithContext`, `DigestSystem`, and `DigestUser` in `TestPromptHygieneZeroFalsePositives`. Swapped `chatRitualChatHourlyBudget` to `5` inside `TestShowsUpRitualThreadDeliveryAndSelfHeal` and enabled `chatconv.SetLogEnabled` in `TestShutdownEndsShowsUpDigest` so multi-cycle test scenarios exercise retry and shutdown cancellation cleanly.

## Verification
- `CGO_ENABLED=0 go build ./...` — PASS
- `go vet -tags testtools ./...` — PASS
- `make test-shard-check` — PASS
- `make check-translations` — PASS (1076 keys across all 8 locales)
- `go test -tags testtools -race -count=1 ./xenobot/utils/chatprompt` — PASS (`1.078s`)
- `go test -tags testtools -race -count=1 -run '^(TestLocaleStyle|TestShowsUpHelpTexts)$' ./xenobot/i18n` — PASS (`6.850s`)
- `go test -tags testtools -race -count=1 -run '^(TestShowsUpBanter|TestShowsUpRitual|TestShowsUpSafety|TestShowsUpSeenWatch|TestShowsUpStats|TestPresenceArchive|TestSetRitual|TestChatChime|TestShutdownEndsShowsUp|TestShutdownEndsChatRitual|TestCommandRepliesStayInsideTheHandler|TestPromptHygieneZeroFalsePositives)' ./xenobot/modules` — PASS (`10.136s`)

## Self-Check: PASSED
- Verified created/modified files exist on disk, `git status --short` is clean prior to summary commit, and commits `355e820` and `8209418` are ancestors of `HEAD`.
