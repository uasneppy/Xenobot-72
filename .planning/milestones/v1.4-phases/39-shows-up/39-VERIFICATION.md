---
phase: 39-shows-up
verified: 2026-12-02T19:55:00Z
status: human_needed
score: 14/14 truths verified (SHOW-01..SHOW-03 + WR-01..WR-05 + IN-01..03, 05, 08)
head_verified: c613154
human_verification:
  - test: "Live MessageReactionUpdated delivery for 🤓, 🫡, and 🏆"
    expected: "🤓 translates a logged non-group-language message once with header; 🫡 stores a reminder and confirms privately with t.me/c/ jump button; 🏆 (human or anonymous admin) archives immediately into linked archive; Telegram updates include message_reaction."
    why_human: "Real Telegram Bot API update delivery and live LLM translation output cannot be verified offline."
  - test: "Live 🫡 delivery at 10:00 local time and pre-due removal cancellation"
    expected: "At the next 10:00 >= 6h away in 09:00–21:00 local window, message is forwarded privately with showsup_remind_line reply + jump button; removing 🫡 beforehand prevents delivery."
    why_human: "Requires real Telegram forwarding across time windows."
  - test: "Live sticker/GIF banter reply and Telegram 400 error wording"
    expected: "Captionless sticker/GIF reply to bot occasionally answers from admin-added list; restricted sticker rights preserve list and fall back to text, while stale file_id removes the item."
    why_human: "Live Telegram API 400 error descriptions depend on Telegram server responses."
  - test: "Live morning/night timezone rituals"
    expected: "Inside 09:00+offset / 22:00+offset 15-minute window after recent member speech, bot posts one quiet, in-character line without @-mentions, links, or member names."
    why_human: "Live model generation quality and quiet delivery timing require live environment."
audit_acknowledged:
  milestone: v1.6
  at: 2026-12-08
  status: human_needed
---

# Phase 39: Shows Up Verification Report

**Phase Goal:** Members can use chosen reactions as commands (`🤓` translate, `🫡` remind me, `🏆` highlight), the bot can answer bare stickers/GIFs in character from an admin list within budgets, and groups can opt into quiet timezone morning/night rituals.
**Verified:** 2026-12-02T19:55:00Z (verified at branch head `c613154`)
**Status:** `human_needed` (all offline/code/unit/integration/race checks pass; live Telegram & live-model checks need human smoke test)
**Requirements Covered:** `SHOW-01`, `SHOW-02`, `SHOW-03`

## Observable Truths & Requirement Coverage

| # | Truth / Requirement | Status | Evidence |
|---|---|---|---|
| 1 | `SHOW-01` Reaction command routing & exclusions (`🤓`, `🫡`, `🏆`) | VERIFIED | [`showsUpCommands`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_reactions.go#L22), [`presenceDispatchReaction`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/presence_reactions.go#L247), [`showsUpExcluded`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_reactions.go#L45), [`showsUpArchiveExcluded`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_reactions.go#L72) |
| 2 | `SHOW-01a` `🤓` reaction translation behind Owner + Message log + Redis + cooldown/latch/budgets | VERIFIED | [`showsUpHandleTranslate`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_translate.go#L105), [`chatTranslateProcessTask`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_translate.go#L186), [`chatprompt.TranslateStatic`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/utils/chatprompt/showsup.go#L14) |
| 3 | `SHOW-01b` `🫡` reminder creation, cancel, retention & delivery worker (`chat_reminders`) | VERIFIED | `migrations/20261206120000_add_shows_up.sql`, [`xenobot/db/reminder/repository.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/reminder/repository.go), [`showsUpRemindCreate`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_remind.go#L172), [`showsUpRemindProcess`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_worker.go#L48), [`chatForgetMemberAt`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_memory.go#L256) |
| 4 | `SHOW-01c` `🏆` admin / anonymous-admin immediate highlight archive sharing durable claim | VERIFIED | [`showsUpHandleHighlight`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_reactions.go#L92), [`presenceArchiveClaimAndDeliver`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/presence_archive.go#L379) |
| 5 | `SHOW-02` Gestures sub-page (`pa`), Media list/add/delete (`pe`/`pd`/`pz`/`pn`), and banter replies (`mb:*`) | VERIFIED | [`settings_presence_gestures.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/settings_presence_gestures.go), [`settings_presence_media.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/settings_presence_media.go), [`presence/media.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/presence/media.go), [`showsUpBanter`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_banter.go#L108) |
| 6 | `SHOW-03` Morning & night timezone rituals, seen watch, DST spring-forward skip, `/stats` | VERIFIED | [`presence/showsup.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/presence/showsup.go), [`showsup_ritual.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_ritual.go), [`chatShowsUpStatsSection`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_stats.go#L19) |
| 7 | Zero new shutdown drains / handler groups (`StopChat` shared, `70 s` worst-case unchanged) | VERIFIED | [`chatEnsureWorkers`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_run.go#L180), [`StartShowsUpWorker`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_worker.go#L73) (`main.go:526`, `main_test.go:127`) |
| 8 | Backup parity, reset cleanup, zero `copy_settings.go` exposure | VERIFIED | [`xenobot/db/backup/backup.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/backup/backup.go#L1585), `copy_settings.go` untouched |
| 9 | Privacy & logging invariants (`TestShowsUpLogsCarryIDsOnly`, `TestShowsUpRequestIsMinimal`, `TestShowsUpTextsFitEveryLocale`) | VERIFIED | `showsup_safety_test.go` + independent grep confirms IDs/error-classes only, no member text/title/name/`file_id` logged |

## Review-Fix Batch (`39-20` to `39-24`) & Ruling

All 5 Warnings and 4 in-scope Info findings from `.planning/phases/39-shows-up/39-REVIEW.md` are fixed and verified:

| Finding | Fix | Verified At |
|---|---|---|
| **WR-01** | 1h cancel tombstone (`rmd:x:<msg>:<user>`) written on remove, cleared atomically on newer add, checked before `member`, before `Take`, and before `Restore` | [`showsup_remind.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_remind.go#L77), [`showsup_worker.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_worker.go#L257), [`TestShowsUpWorkerCancelDuringForward`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_worker_test.go#L462) |
| **WR-02** | Transient Staff Group error (`presenceUnknownStaffGroup`) defers 10m instead of dropping claimed reminder | [`showsup_worker.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_worker.go#L280), `TestShowsUpWorkerDefers` |
| **WR-03** | `showsUpPaced` / `chatSendReplyIssued` tracks actual pacer issuance (resetting on 429); `!issued` treated as rate limit at forward, remind confirm, and ritual send | [`chat_send.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_send.go#L49), [`showsup_worker.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_worker.go#L391), [`showsup_remind.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_remind.go#L374), [`showsup_ritual.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_ritual.go#L515) |
| **WR-04** | **Ruling departing from P39-06 ("no cooldown")**: cached `HasProtectedContent` (`rmd:pc`, 10m) and added hourly add budget (`rmd:b`: 10/member, 200/group, 2000/global) before stamp so add/remove cycles cannot amplify onto `chatPacer`; removals remain unbudgeted | [`showsup_remind.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_remind.go#L189), [`TestShowsUpRemindBudgetAndProtectedCache`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_remind_test.go#L642) |
| **WR-05** | Only file-error 400s (`wrong file`, `file_id`, `file id`, `invalid file`, `sticker_`) delete an item; non-file 400s preserve item, return cooldown, count `showsUpBanterMissedCount`, and fall back to text | [`showsup_banter.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_banter.go#L252), [`TestShowsUpBanter`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_banter_test.go#L305) |
| **IN-01** | `chatTranslateSend` keeps `tl:<msg>` latch on issued unknown send errors, releasing only on `!issued` or `showsUpRateLimited(err)` | [`showsup_translate.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_translate.go#L276) |
| **IN-02** | `chatRitualRun` re-checks `showsUpRitualDue` before claiming `rit:<kind>:<day>`, skipping without claiming or counting a try if window closed or day changed | [`showsup_ritual.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_ritual.go#L386) |
| **IN-03** | `showsUpRitualNextPage` wraps and re-lists from `presence.RitualCursorStart` within the same tick when an exact page multiple ends at an empty tail page | [`showsup_ritual.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_ritual.go#L235) |
| **IN-05** | Spanish `chat_help_msg` shortened to 3676 UTF-16 units (420 units below 4096, passing `<= 3996` guard) | [`locales/es.yml`](file:///home/antigravity/uasneppy/Xenobot-72/locales/es.yml#L3640), [`showsup_help_test.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/i18n/showsup_help_test.go#L69) |
| **IN-08** | `chatReserveChat` reserves `:c:` and `:g:` without double-counting `:u:0` | [`chat_run.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_run.go#L291), [`showsup_ritual.go`](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/showsup_ritual.go#L415) |

### Deferred & Rejected Items

- **Deferred (`IN-04`, `IN-06`, `IN-07`)**: "next morning" wording when lead >= 6h (`IN-04`), test helper composer extraction in `showsup_safety_test.go` (`IN-06`), and `ReleaseStale`/`ClaimDue` bounded outside `chatJobs` (`IN-07`). Tracked intentionally with no change.
- **Rejected**: Replacing `common_callback_invalid_request` with `staff_unset_not_staff` on the typed media handler (`settings_presence_media.go:315`); rejected to avoid leaking Staff Group status (`AGENTS.md:1916`).

## Local Verification Commands (Post-39-24)

| Command | Result |
|---|---|
| `gofmt -l` on touched files | exit 0, empty |
| `go vet -tags testtools ./xenobot/... .` | exit 0 |
| `CGO_ENABLED=0 go build ./...` | exit 0 |
| `make check-translations` | exit 0 (`1076` keys, all 8 locales complete) |
| `make check-docs` | exit 0 (no drift) |
| `go test -tags testtools -race -count=1 ./xenobot/i18n` | exit 0 (`130.024s`) |
| `go test -tags testtools -race -count=1 -run '^(TestShowsUp|TestSettingsGestures|TestApplyPresenceShowsUp|TestChatForgetMember|TestForgetMeCommand|TestCommandRepliesStayInsideTheHandler|TestChatWatchSharesPresenceReads)' ./xenobot/modules` | exit 0 (`15.434s`) |
