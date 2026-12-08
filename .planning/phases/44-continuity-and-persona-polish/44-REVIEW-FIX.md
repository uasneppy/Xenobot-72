---
phase: 44
fixed_at: 2026-12-08T17:00:00Z
review_path: /home/user/Xenobot-72/.planning/phases/44-continuity-and-persona-polish/44-REVIEW.md
iteration: 2
findings_in_scope: 1
fixed: 1
skipped: 0
status: all_fixed
---

# Phase 44: Code Review Fix Report

**Fixed at:** 2026-12-08T17:00:00Z
**Source review:** /home/user/Xenobot-72/.planning/phases/44-continuity-and-persona-polish/44-REVIEW.md
**Iteration:** 2

**Summary:**
- Findings in scope: 1 (WR-04; Info findings are out of scope)
- Fixed: 1
- Skipped: 0

## Fixed Issues

### WR-04: The relay set expires independently of `:mine`, so an older translation is again quoted in the bot's own voice

**Files modified:** `xenobot/modules/chat_history.go`, `xenobot/modules/chat_watch_test.go`, `AGENTS.md`
**Commit:** e39251c (code and tests), 546fc4b (AGENTS.md)
**Status:** fixed: requires human verification (logic change in a security-relevant quote path)
**Applied fix:**
- Lifetime coupling: `chatRememberOwnPipe` now takes `chatID` and renews the expiry of both `:mine` and `:relay` on every `:mine` write (EXPIRE on a missing key is a no-op; both keys share the `{chat}` slot). `chatRememberRelay` adds the relay ZADD, newest-200 trim and expiry itself. Callers updated (`chatRecordExchangeThread`, `chatRecordBotTurn`, `chatRememberOwn`).
- Fail closed: `chatOwnMessageKind` returns `(true, true)` on a relay hit, `(true, false)` only on `redis.Nil`, and `(false, false)` on any other relay read error, so a message of unknown kind is not quoted at all.
- Regression tests (subtests of `TestChatReplyToBotContinuity`): one records a translation, fast-forwards to 1 h before `:mine` expiry, renews `:mine` with `chatRememberOwn`, fast-forwards 2 h more, then replies to the translation and asserts `Translation:` and not `Xenobot-72:`. The other makes the relay key unreadable (wrong type) and asserts `chatOwnMessageKind` is `(false, false)` and that the provider request contains no quote. I confirmed both fail against the pre-fix `chat_history.go` and pass with the fix.
- AGENTS.md: the `:relay` description now states the coupled expiry and the fail-closed read (previously "same trimming and expiry"). Also corrected the IN-05 inaccuracy near lines 666-667: only a fully delivered brief/verdict records its parts; a delivery that fails part-way records none. No code change for IN-05, Info findings otherwise untouched.

## Verification

Gates ran in the main checkout (no worktree; `workflow.use_worktrees` not used for this pass): `CGO_ENABLED=0 go build ./...` OK, `gofmt -l` clean on changed Go files, `make check-docs` no drift, `CGO_ENABLED=1 go test -tags testtools -race -count=1 -run '^(TestChat|TestShowsUpTranslate|TestSettingsChat)' ./xenobot/modules` OK. Full `make test` not run.

---

_Fixed: 2026-12-08_
_Fixer: Claude (gsd-code-fixer)_
_Iteration: 2_
