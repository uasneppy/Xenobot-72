---
phase: 45-natural-presence-upgrade
verified: 2026-12-08T13:49:19Z
status: passed
base_commit: 1366888
head_commit: ed4159b
prior_review_head: fc9e66a
requirements: [FLOW-01, CHIME-01, BANTR-01, RIT-01, RIT-02]
score: 5/5 requirements verified; all E2E, i18n, docs, shard, race, and gocyclo gates pass
---

# Phase 45: Natural Presence Upgrade — Verification & Code Review Report

**Phase Goal:** Opted-in communities get natural multi-turn floor flow, vision-aware meme chime-ins, mood-matched sticker/GIF banter, configurable lore-aware rituals, and an optional Weekly Facility Digest inside existing `StopChat`, `BackupModulePresence`, and `pr` sub-page bounds.
**Re-verified:** `2026-12-08T13:49:19Z` against `git diff 1366888..ed4159b` (`14` commits: `c16c900..ed4159b`, including fix commit `ed4159b` over prior `gaps_found` head `fc9e66a`)
**Verdict:** **`passed` (PASSED)** — All 5 High blockers (`H1`–`H5`) and all 4 Medium/Low findings (`M1`, `M2`, `L1`, `L2`) from the prior `fc9e66a` review are verified resolved in `ed4159b`, with all automated build, translation, docs, shard, `-race`, E2E, and AST `gocyclo` checks green.

---

## 1. Resolution of Prior Blocker Findings (`H1`–`H5`) in `ed4159b`

### H1 — `TestShowsUpEndToEnd` updated for `pa` → `pi` navigation (`RESOLVED`)
- **Resolution:** [xenobot/modules/showsup_e2e_test.go:146-163](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_e2e_test.go#L146-L163) now tracks `onRituals`, taps `settings_btn_pa_rituals` (`pi`) before toggling `settingsPresenceControlMorning` (`rn`) or `settingsPresenceControlNight` (`rg`), and taps `settings_btn_back` when returning to `pa` controls or finishing.
- **Verification:** `go test -tags testtools -race -count=1 -run '^TestShowsUpEndToEnd$' ./xenobot/modules` **PASS**.

### H2 — `gocyclo <= 20` restored across all modified non-test functions (`RESOLVED`)
- **Resolution:**
  1. `chatProcessJob` ([xenobot/modules/chat_run.go:488-530](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_run.go#L488-L530)) extracted `chatAdmitAndReserve` (`9`), `chatPrepareJobRequest` (`7`), and `chatHandleRunOutcome` (`5`), dropping `chatProcessJob` from `25` → **`10`**.
  2. `settingsPresenceCountActive` ([xenobot/modules/settings_presence.go:482-510](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/settings_presence.go#L482-L510)) extracted `settingsPresenceCountFlags` (`3`) and `settingsPresenceActiveLocks` (`3`), dropping `settingsPresenceCountActive` from `24` → **`6`**.
  3. `chatChimeWatch` ([xenobot/modules/chat_chime.go:268-305](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_chime.go#L268-L305)) extracted `chatChimeWatchSettings` (`11`) and `chatChimeWatchTakeGates` (`7`), dropping `chatChimeWatch` from `22` → **`9`**.
- **Verification:** AST `gocyclo` scan across all 28 non-test Go files modified in `1366888..ed4159b` shows max complexity **`19`** (`chatAmbientContextTurns`, `setArchive`), with zero modified/added functions `> 20`. (`importWarns` at `21` in `xenobot/db/backup/backup.go:990` is untouched in `1366888..ed4159b` and ignored by `.golangci.yml`'s `issues.new: true`. `golangci-lint` is not installed in the VM, so `make lint` remains for CI.)

### H3 — `AGENTS.md` Phase 45 documentation synced to exact code/schema (`RESOLVED`)
- **Resolution:** [AGENTS.md:8186-8189](file:///home/antigravity/uasneppy/Xenobot-72/AGENTS.md#L8186-L8189) corrected all 6 discrepancies:
  1. Handler groups now cite `group 0` (reactions/polls), `logHandlerGroup = 11`, `chatWatchGroup = 13`, `chatLogGroup = 14`, and `helpers.NewBotCommand` for `/setritual` and `/unsetritual`.
  2. Migration filename corrected to `migrations/20261208120000_add_companion_presence_upgrade.sql`.
  3. Default morning hour corrected to `5..12 default 9` (matching `DefaultRitualMorningHour = 9` and SQL `DEFAULT 9`).
  4. `msgpack` tags corrected to `af, rcm, cmd, rmh, rnh, rtid, wd, wy, wh` (matching `xenobot/db/presence/repository.go:125-133`).
  5. Nonexistent `chat_floor.go` replaced with `chat_watch.go, chat_run.go, presence.go, chat_chime.go, showsup_banter.go, showsup_ritual.go, presence_archive.go`.
  6. `ActiveFloor` gate rule corrected to `Owner Conversations + ActiveFloor` and `RIT-02` threshold `>= 20` (`showsUpDigestMinMessages = 20`) documented.

### H4 — `RIT-02` Weekly Facility Digest minimum activity enforced at `>= 20` (`RESOLVED`)
- **Resolution:** [xenobot/modules/showsup_ritual.go:70](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_ritual.go#L70) sets `showsUpDigestMinMessages = 20`. [xenobot/modules/showsup_ritual_test.go:787-835,900](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_ritual_test.go#L787-L835) now seeds `19` entries and asserts silence before adding the `20`th entry and verifying digest delivery (and seeds `20` entries in `TestShutdownEndsShowsUpDigest`).
- **Verification:** `TestShowsUpWeeklyDigest` and `TestShutdownEndsShowsUpDigest` **PASS** (`-race`).

### H5 — `FLOW-01` gate consistency & early floor close on human-to-human replies (`RESOLVED`)
- **Resolution:**
  1. **Unified gate (Owner `Conversations` only, matching `REQUIREMENTS.md:26` & `chatAccept`):** `settingsPresenceSetActiveFloor` ([xenobot/modules/settings_presence.go:1200](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/settings_presence.go#L1200)) now gates on `settingsPresenceNeedConv` (`settings_pr_ai_need_owner`), `settingsPresenceCountActive` ([xenobot/modules/settings_presence.go:491-498](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/settings_presence.go#L491-L498)) counts `stored.ActiveFloor` under `convUnlocked` alone, and `TestSettingsPresenceRoomCatchup` ([xenobot/modules/settings_presence_test.go:1108,1139-1190](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/settings_presence_test.go#L1108)) proves `conv=true, log=false` unlocks `af` and `conv=false, log=true` refuses with `settings_pr_ai_need_owner`.
  2. **Early close on human-to-human exchange:** `chatTryActiveFloor` ([xenobot/modules/chat_watch.go:138-155](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_watch.go#L138-L155)) detects `sideReply := chatReplyTargetsOtherUser(msg, b.Id)` and, once `pres.ActiveFloor && chatActiveFloorOpen`, calls `chatClearActiveFloor(context.Background(), client, chat.Id, threadID)` (clearing both `:floor:<threadID>` and `:floor:b:<threadID>`) without calling `chatAdmitActiveFloor`/`getChatMember` (also preserving 0 `getChatMember` and 0 Redis calls when off or idle). `chatWipeMemory` ([xenobot/modules/chat_settings.go:333-355](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_settings.go#L333-L355)) also clears active-floor and burst keys across thread `0` and tracked forum topics.
- **Verification:** `TestChatFlowActiveFloorLifecycle` (`human-to-human reply closes active floor early`), `TestChatFlowZeroGetChatMemberWhenIdle`, and `TestSettingsPresenceRoomCatchup` **PASS** (`-race`).

---

## 2. Resolution of Medium & Low Findings (`M1`, `M2`, `L1`, `L2`) in `ed4159b`

- **M1 — `chatIsThreadNotFound` matches `"topic_closed"` (`RESOLVED`):** [xenobot/modules/showsup_ritual.go:875](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_ritual.go#L875) adds `strings.Contains(desc, "topic_closed")`, verified by `TestShowsUpRitualThreadDeliveryAndSelfHeal` (`chatIsThreadNotFound matches Telegram TOPIC_CLOSED` in [showsup_ritual_test.go:754-760](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_ritual_test.go#L754-L760)).
- **M2 — `chatChimeSettings` re-checks `pres.ChimeMedia` after queue wait (`RESOLVED`):** [xenobot/modules/chat_chime.go:365-367](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_chime.go#L365-L367) sheds queued media jobs when `job.media != nil && !pres.ChimeMedia` and releases the vision cooldown cleanly, verified by `TestChatChimeMediaPipeline` (`sheds queued media job when ChimeMedia is turned off before worker runs` in [chat_chime_test.go:1118-1146](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_chime_test.go#L1118-L1146)).
- **L1 — GIF upload captions auto-extract canonical mood on `pe` (`RESOLVED`):** `settingsMediaCaptionMood` ([xenobot/modules/settings_presence_media.go:472-485,507](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/settings_presence_media.go#L472-L485)) scrubs captions with `lexguard.Check` + `chatprompt.Clean` and maps canonical moods via shared `showsUpCanonicalMood` ([showsup_banter.go:227-247](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_banter.go#L227-L247)), verified by `TestSettingsGesturesMedia` ([settings_presence_media_test.go:478-500](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/settings_presence_media_test.go#L478-L500)).
- **L2 — Active-floor Redis keys hash-tagged to `{<chatID>}` (`RESOLVED`):** `presenceActiveFloorKey` and `presenceActiveFloorBurstKey` ([xenobot/modules/presence.go:40-47](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/presence.go#L40-L47)) now use `xenobot:chat:{<chatID>}:floor:<threadID>` and `xenobot:chat:{<chatID>}:floor:b:<threadID>`, co-locating them in the `{<chatID>}` slot with `:h`, `:mine`, and `:ht` for cluster-safe single-slot `chatWipeMemory` and `chatClearActiveFloor` pipelines.

---

## 3. Requirements & Safety Matrix (`5/5` Passed)

| Requirement | Status | Summary of Code & Test Evidence |
| --- | --- | --- |
| **FLOW-01** (`active_floor`) | **Passed** | Pre-gate avoids `GetChatMember`/Redis when off or unaddressed (`chat_watch.go:132-180`), 60s `(chatID, threadID)` TTL & 4-turn Lua cap (`chat_run.go:550-555`, `chat_watch.go:45-53`), human-to-human reply closes floor & burst early (`chat_watch.go:151-154`), `[SILENCE]` clears floor without breaker/transcript pollution (`chat_run.go:520-523,576`), `chatGuardEnforce` runs (`chat_run.go:614`), `settingsPresenceNeedConv` aligned (`settings_presence.go:494,1200`), and `StopChat` drains cleanly (`TestChatFlow*`, `TestShutdownEndsActiveFloor`, `TestSettingsPresenceRoomCatchup`). |
| **CHIME-01** (`chime_media`) | **Passed** | Admits non-spoiler photos, static regular stickers, and video/GIF thumbnails (`chat_media.go`), defers download after gate/cooldown/budget/two-person/10m vision cooldown (`chat_chime.go:247-263,505-545`), re-checks `pres.ChimeMedia` post-queue (`chat_chime.go:365-367`), aborts cleanly when `answer.TextOnly && !job.hasText` or falls back to `UnseenPictureNote`, passes `chatGuardEnforce` JSON mode, and shuts down cleanly under `StopChat` (`TestChatChime*`, `TestChime*`, `TestShutdownEndsChimeVisionDownload`). |
| **BANTR-01** (moods & `chime_media_drop`) | **Passed** | Canonical 5 moods (`laugh, love, hype, applause, sad`), `Sticker.Emoji`, GIF upload caption extraction (`settingsMediaCaptionMood`), and `lexguard` scrub on write & read (`presence/media.go:63-75,162-177`, `showsup_banter.go:218-265`), 4-tier mood selection (`showsup_banter.go:327-364`), unconditional `[[MEDIA:<mood>]]` strip before `chatGuardEnforce` (`chat_chime.go:442-475,578-583`), rate-limited `showsUpBanterSendChimeMedia` recording `chatRecordBotTurn` (`showsup_banter.go:394-499`), and `pp` 1-row mood bar on `pe` (`settings_presence_media.go:186-207`, `TestShowsUpBanter*`, `TestSettingsGesturesMedia`). |
| **RIT-01** (configurable topic rituals) | **Passed** | Morning (`5..12`, default `9`) & Night (`18..23`, default `22`) slots (`showsup_ritual.go:57-58`), `/setritual`/`/unsetritual` synchronous admin+`CanUserChangeInfo`+Staff+bot-post checks (`presence_archive.go:290-377`), `RitualThreadID` delivery + `chatRecordBotTurn` + `chatIsThreadNotFound` (`topic_closed` self-heal, `showsup_ritual.go:866-878`), `chat_group_lore` (`LogEnabled && LoreEnabled`) + `ChimeTopics` + `chatGuardEnforce`, `pi` sub-page `5..6/8` rows (`TestShowsUpRitual*`, `TestSetRitualAndUnsetRitual`, `TestSettingsRituals*`, `TestShowsUpEndToEnd`). |
| **RIT-02** (Weekly Facility Digest) | **Passed** | ISO-week dedup (`presenceDigestDoneKey`), `chatDigestAllowed` gates (`!StaffGroup`, `!Lockdown`, `conv.Enabled && conv.LogEnabled`, `WeeklyDigest`), `showsUpDigestMinMessages = 20` threshold (`showsup_ritual.go:70,750`), PII/URL/@mention/`lexguard` scrub (`showsup_ritual.go:702-770`), `chatGuardEnforce` lane `"digest"` (`showsup_ritual.go:671`), `DisableNotification: true`, and `StopChat` cancellation (`TestShowsUpWeeklyDigest`, `TestShutdownEndsShowsUpDigest`, `TestShowsUpEndToEnd`). |

### Cross-Cutting Invariants Verified
- **`copy_settings.go` & `main.go` untouched:** `git diff --stat 1366888..ed4159b -- xenobot/modules/copy_settings.go main.go` is empty (zero new shutdown drains).
- **`BackupModulePresence` parity:** `exportPresenceData` & `importPresence` ([xenobot/db/backup/backup.go:1493-1625](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/backup/backup.go#L1493-L1625)) round-trip all Phase 45 fields with `omitempty` defaults and omit/preserve `RitualThreadID`.
- **Zero `chatRecordFailure` pollution:** `chatRecordFailure` is invoked solely in `chatProcessJob` ([chat_run.go:510](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_run.go#L510)), never in `[SILENCE]`, `chat_chime.go`, `showsup_ritual.go`, or `chat_guard.go`.
- **Zero PII in logs:** `TestShowsUpLogsCarryIDsOnly` and diff inspection confirm only numeric IDs, mood names, and error classes in logs.
- **Scope:** `.planning/phases/46-*` untouched by Phase 45 code commits.

---

## 4. Verification Command Log (Observed Results on `ed4159b`)

| Check | Command | Result | Notes |
| --- | --- | --- | --- |
| Build & Vet | `CGO_ENABLED=0 go build ./... && go vet -tags testtools ./...` | **PASS** | Zero warnings/errors. |
| Translations | `make check-translations` | **PASS** | `1076` keys present across all 8 locales (`fr`, `hi`, `id`, `pt`, `ru`, `uk`, `en`, `es`). |
| Docs drift | `make check-docs` | **PASS** | `35` module help texts, `171` commands, zero drift. |
| Test shards | `make test-shard-check` | **PASS** | Empty diff between `scripts/test_shard.sh` and `go test -list`. |
| Focused Re-verify (`-race`) | `go test -tags testtools -race -count=1 -run '^(TestShowsUpEndToEnd\|TestChatFlow\|TestShowsUpWeeklyDigest\|TestSettingsPresenceRoomCatchup\|TestChatChime\|TestSettingsMedia)' ./xenobot/modules` | **PASS** | `8.385s` — all targeted E2E, flow, digest, room/catchup, chime, and media suites pass. |
| DB, Prompt, Persona (`-race`) | `go test -tags testtools -race -count=1 ./xenobot/db/migrations ./xenobot/db/presence ./xenobot/db/backup ./xenobot/utils/chatprompt ./xenobot/utils/xenopersona` | **PASS** | `migrations` (`11.559s`), `presence` (`3.139s`), `backup` (`4.948s`), `chatprompt` (`1.079s`), `xenopersona` (`1.166s`; `en` 46,285 / `uk` 46,521 runes <= 12,000 tokens). *(PostgreSQL-only `TestCompanionPresenceUpgradeMigrationPostgres` requires CI Postgres.)* |
| i18n & Presence Modules (`-race`) | `go test -tags testtools -race -count=1 ./xenobot/i18n && go test -tags testtools -race -count=1 -run '^(TestChime\|TestApplyPresence\|TestPresence\|TestBackupPresence)' ./xenobot/modules` | **PASS** | `i18n` (`160.385s`), `modules` (`22.767s`). |
| Phase 45 Broad Modules (`-race`) | `go test -tags testtools -race -count=1 -run '^(TestShowsUp\|TestChatFlow\|TestShutdownEnds\|TestSettings(Rituals\|Gestures\|Speaking\|Presence)\|TestPhase(33\|37\|39\|45)\|TestSetRitual\|TestXenopersonaFactSheet\|TestPromptHygiene\|TestLegacy)' ./xenobot/modules` | **PASS** | `32.358s`. |
| Chat Watch/Run/Backup/Handlers (`-race`) | `TestBackup\|TestExportHandler\|TestImportHandler\|TestSharedBackupApplyHelpers\|TestCommandsIgnoreForumTopicRoot\|TestCommandRepliesStayInsideTheHandler` (`6.719s`) & `TestChatWatch\|TestChatRun\|TestChatSettings\|TestChatAuthority\|TestPresenceArchive\|TestPromptHygieneZeroFalsePositives` (`3.004s`) | **PASS** | Zero races, zero skips. |
| Linter (`gocyclo` / `godox`) | AST `gocyclo` over all 28 modified non-test `.go` files (`1366888..ed4159b`) + `godox` grep (`golangci-lint` absent in VM) | **PASS** | `godox`: 0 markers. Max modified function `gocyclo`: `19` (`chatAmbientContextTurns`, `setArchive`), `chatProcessJob` (`10`), `settingsPresenceCountActive` (`6`), `chatChimeWatch` (`9`). CI `make lint` and `make test-postgres-integrity` run on GitHub Actions. |

