---
phase: 44-continuity-and-persona-polish
reviewed: 2026-12-08T18:00:00Z
depth: standard
files_reviewed: 35
files_reviewed_list:
  - AGENTS.md
  - locales/en.yml
  - xenobot/modules/chat_brief.go
  - xenobot/modules/chat_brief_judge_test.go
  - xenobot/modules/chat_brief_test.go
  - xenobot/modules/chat_chime.go
  - xenobot/modules/chat_chime_test.go
  - xenobot/modules/chat_flow_test.go
  - xenobot/modules/chat_followup_worker.go
  - xenobot/modules/chat_followup_worker_test.go
  - xenobot/modules/chat_history.go
  - xenobot/modules/chat_inspect.go
  - xenobot/modules/chat_inspect_test.go
  - xenobot/modules/chat_language.go
  - xenobot/modules/chat_language_test.go
  - xenobot/modules/chat_lore.go
  - xenobot/modules/chat_lore_gate_test.go
  - xenobot/modules/chat_polls.go
  - xenobot/modules/chat_polls_test.go
  - xenobot/modules/chat_run.go
  - xenobot/modules/chat_settings.go
  - xenobot/modules/chat_settings_test.go
  - xenobot/modules/chat_watch.go
  - xenobot/modules/chat_watch_test.go
  - xenobot/modules/presence.go
  - xenobot/modules/showsup_banter.go
  - xenobot/modules/showsup_banter_test.go
  - xenobot/modules/showsup_ritual.go
  - xenobot/modules/showsup_ritual_test.go
  - xenobot/modules/showsup_translate.go
  - xenobot/modules/showsup_translate_test.go
  - xenobot/utils/chatprompt/ambient_test.go
  - xenobot/utils/xenopersona/persona.md
  - xenobot/utils/xenopersona/persona_uk.md
  - xenobot/utils/xenopersona/xenopersona_test.go
findings:
  critical: 0
  warning: 0
  info: 1
  total: 1
  necessity: 0
status: issues_found
---

# Phase 44: Code Review Report

**Reviewed:** 2026-12-08T18:00:00Z
**Depth:** standard
**Files Reviewed:** 35
**Status:** issues_found (Info only)

## Summary

This is the third and final re-review. It covers the fix commits since `1d478ab`: e39251c (WR-04 code and tests) and
546fc4b (AGENTS.md). I checked them against the current source. The Info items from the earlier reports are not listed
again, and none of them has become a Warning.

**WR-04 is fixed completely.** Each point below was checked in the source:

- **Every `:mine` write renews `:relay`.** `chatMineKey` is written only through `chatRememberOwnPipe`
  (`chat_history.go:296-302`). All four writers call it: `chatRecordExchangeThread`, `chatRecordBotTurn`, `chatRememberOwn` and
  `chatRememberRelay`. It renews the relay expiry in the same `MULTI/EXEC` as the `:mine` ZADD, trim and expiry. Both keys
  share the `{chat}` hash tag. The only other access to `chatMineKey` is the read-only `ZSCORE` in `chatAddressed`
  (`chat_watch.go:510`). No production path writes `:relay` without also writing `:mine`.
- **Lifetimes.** Both keys get `chatMineTTL` (24 h) in the same transaction on every write, so `:relay` can no longer expire
  before `:mine` while both are being written (one exception, covered in IN-01 below). The reverse direction is harmless. A
  relay ID that `:mine` has dropped, or a relay key with no `:mine`, is never read as a relay, because
  `chatOwnMessageKind` checks `:mine` first.
- **Trimming.** `:relay` keeps its own newest 200 IDs by score, and `:mine` keeps its newest 200. Scores are message IDs,
  `:relay` is a subset of `:mine`, and both trims keep the highest scores. So an ID that is still in `:mine` cannot have been
  trimmed out of `:relay`.
- **Fail closed.** `chatOwnMessageKind` (`chat_history.go:263-289`) returns `(true, true)` on a relay hit and `(true, false)`
  only on `redis.Nil`. Any other relay error returns `(false, false)`, and `chatPopulateQuoted` (`chat_watch.go:433-441`)
  then clears `quotedMessageID` and quotes nothing. A context timeout makes both pipelined commands fail, so the result is
  also `(false, false)`. If the translation's relay ZADD fails with WRONGTYPE inside `chatRememberRelay`'s EXEC, `:mine` is
  still written and the later read fails closed.
- **Wipe.** `chatWipeMemory` deletes `:relay` in the same `chatWipeKeys` call as `:mine` (`chat_settings.go:339-343`). No
  other path deletes `:mine`.
- **Regression tests.** Both new subtests of `TestChatReplyToBotContinuity` exercise the real paths. The first relies on
  `chatMineTTL` being 24 h: fast-forward 23 h, write `:mine`, then 2 h more; before the fix `:relay` would have expired at
  24 h. The second uses a wrong-typed relay key, which errors without being a miss, and asserts that no quote section
  reaches the provider. I ran them, together with `TestChatWipeMemoryTopics`, `TestShowsUpTranslate` and
  `TestChatTopicHistoryIsolation`, with `-race -tags testtools`, and they pass.
- **AGENTS.md** line 3936 now matches the code for the steady state (coupled expiry, the same newest-200 trimming, the
  fail-closed read). The brief own-message note at lines 666-667 matches `chat_brief.go`. Lines 3941 and 3982 still leave
  `:relay` out of the list of wiped keys; that gap was already reported as Info in the previous report.

No regressions were found in the changed call sites. Callers of `chatRememberOwnPipe` now pass a chat ID instead of a key,
and the package compiles and passes its tests.

## Info

### IN-01: `:relay` and `:mine` are not yet coupled for keys written before the fix or by a replica on older code

**File:** `xenobot/modules/chat_history.go:296-302`, `AGENTS.md:3936`
**Issue:** The coupling holds only for writes made by the new `chatRememberOwnPipe`. Before e39251c, a `:mine` write did
not renew `:relay`. So a `:relay` key from the old build can expire before its `:mine` key until the first `:mine` write
after the deploy renews it, at most 24 h later. During a rolling deploy, replicas still on the old code keep writing
`:mine` without renewing `:relay`. In both windows WR-04's old behaviour returns: an older translation is quoted as
`Turn{Bot: true}`. The impact is bounded and short-lived, and the next new-code write fixes it. Still, AGENTS.md says the
two keys "live exactly as long" with no transition caveat, unlike the rolling-deploy caveats it lists elsewhere.
**Fix:** Add a one-clause caveat to the `:relay` sentence in AGENTS.md (for example: "an old-build replica's `:mine` writes
do not renew it, so during a rolling deploy, and until the first `:mine` write after it, a translation can still be
quoted as the bot's text; accepted"). No code change is needed.

---

_Reviewed: 2026-12-08T18:00:00Z_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
