---
phase: 44-continuity-and-persona-polish
fixed_at: 2026-12-08T14:55:00Z
review_path: /home/user/Xenobot-72/.planning/phases/44-continuity-and-persona-polish/44-REVIEW.md
iteration: 1
findings_in_scope: 4
fixed: 4
skipped: 0
status: all_fixed
---

# Phase 44: Code Review Fix Report

**Fixed at:** 2026-12-08T14:55:00Z
**Source review:** /home/user/Xenobot-72/.planning/phases/44-continuity-and-persona-polish/44-REVIEW.md
**Iteration:** 1

**Summary:**
- Findings in scope: 4 (CR-01, WR-01, WR-02, WR-03; Info findings are out of scope)
- Fixed: 4
- Skipped: 0

Edits, commits and verification all ran in the main checkout on branch `gsd/v1.6-community-companion` (no isolated worktree was created, so the gates are reproducible from this tree). Gates run: `CGO_ENABLED=0 go build ./...`, `make check-translations`, `make check-docs`, and targeted tests with `-tags testtools -race` (`TestChat*`, `TestShowsUpTranslate`, `TestShowsUpBanter`, `TestSettingsChat*`, i18n `TestChatHelpFitsOneMessage`, `TestSettingsLabelLengths`, settings locale limits). The full `make test` was not run.

## Fixed Issues

### CR-01: Reply-to-bot quote sends any bot message to the provider

**Files modified:** `xenobot/modules/chat_watch.go`, `xenobot/modules/chat_watch_test.go`, `AGENTS.md`, `locales/{en,es,fr,hi,id,pt,ru,uk}.yml`
**Commit:** 799902e
**Applied fix:** `chatPopulateQuoted` now quotes a replied-to bot message (and attaches its media) only when its ID is in the `:mine` set; otherwise `quotedMessageID` is cleared and nothing of that message reaches the provider. Regression subtest in `TestChatReplyToBotContinuity` (mention plus reply to an unremembered `/info`-style bot message with digits, an @handle and a photo): asserts no quote section, no digits, no handle, no attachment; it fails without the fix. `settings_chat_data_notice` in all 8 locales now says the replied-to message may be the bot's own conversation reply (Indonesian wording compacted to keep the Conversations page under 3800 UTF-16 units). AGENTS.md Chat bullet updated.
**Note:** `chat_help_msg` was left unchanged on purpose. It already says generically that "the message it replies to" goes to the provider, which stays accurate, and the help has little length headroom (the Phase 39 test requires at most 3996 units).

### WR-01: The quote is dropped against an unfiltered history ID set

**Files modified:** `xenobot/modules/chat_history.go`, `xenobot/modules/chat_language.go`, `xenobot/modules/chat_run.go`, `xenobot/modules/chat_watch.go`, `xenobot/modules/chat_language_test.go`, `AGENTS.md`
**Commit:** fb909fb
**Applied fix:** Added `chatReadHistoryDetailedThread` (returns the message ID of each rendered turn) and `chatDropForeignBotTurnsWithIDs`; `chatPrepareJobRequest` now drops the quote only when the quoted message is really one of the rendered history turns. Because the quote now survives where the history line was filtered, a leaked planning draft is also refused as a bot quote (`chatDraftShown` in `chatPopulateBotQuote`). New test `TestChatQuoteSurvivesFilteredHistoryTurn` covers the foreign-script turn (quoted exactly once) and the leaked-draft turn (neither history nor quote).
**Status note (logic change):** fixed: requires human verification.
**Design choice for the reviewer:** a foreign-script bot turn that is quoted is still shown, because it is the message the member explicitly replied to and the "Reply language" lines still govern the answer. IN-04 (out of scope) suggested also filtering by script there.

### WR-02: Translated member text is presented to the model as the bot's own words

**Files modified:** `xenobot/modules/chat_history.go`, `xenobot/modules/chat_settings.go`, `xenobot/modules/chat_watch.go`, `xenobot/modules/showsup_translate.go`, `xenobot/modules/chat_watch_test.go`, `xenobot/modules/showsup_translate_test.go`, `AGENTS.md`
**Commit:** b90e896
**Applied fix:** New relay set `xenobot:chat:{<chat>}:relay` (`chatRelayKey`, `chatRememberRelay`, `chatOwnMessageKind`). 🤓 translations are written to both `:mine` (so a reply stays an address) and `:relay`; a quote of a relayed message is member text under the neutral name `Translation` (`chatPopulateRelayQuote`), with no media and the lexguard check, never `Turn{Bot: true}`. `chatWipeMemory` deletes `:relay` with `:mine`. Tests: relay subtest in `TestChatReplyToBotContinuity` (quoted as `Translation:`, not `Xenobot-72:`, still answered, relay set wiped on Off) and a relay-key assertion in `TestShowsUpTranslate`.
**Status note (logic change):** fixed: requires human verification.

### WR-03: AGENTS.md not updated for Phase 44 recording behaviour

**Files modified:** `AGENTS.md`
**Commit:** 97f25d2
**Applied fix:** Updated the three stale sentences: group-delivered briefs and verdicts now join the feature's own message IDs (PM briefs and Staff Group verdicts do not); ritual lines are recorded through `chatRecordBotTurn` and written into the topic transcript; sticker/GIF banter goes through `chatRecordBotTurn` into the transcript. `make check-docs` reports no drift.

---

_Fixed: 2026-12-08T14:55:00Z_
_Fixer: Claude (gsd-code-fixer)_
_Iteration: 1_
