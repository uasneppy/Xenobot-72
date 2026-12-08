---
phase: 47-feature-discoverability-birthdays-milestones-and-full-parity
fixed_at: 2026-12-08T22:35:00Z
review_path: /home/user/Xenobot-72/.planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-REVIEW.md
iteration: 3
findings_in_scope: 1
fixed: 1
skipped: 0
status: all_fixed
---

# Phase 47: Code Review Fix Report

**Fixed at:** 2026-12-08T22:35:00Z
**Source review:** 47-REVIEW.md (iteration 2 re-review)
**Iteration:** 3

**Summary:**
- Findings in scope: 1 (WR-01; Info items are out of scope for `critical_warning`)
- Fixed: 1
- Skipped: 0
- Bonus: IN-04 (test log hook)

## Fixed Issues

### WR-01: `/memories` Clear all silently suspended the birthday greeting

**Files modified:** `xenobot/modules/chat_memory.go`, `xenobot/modules/chat.go`, `xenobot/modules/presence_community.go`, `xenobot/modules/chat_memory_test.go`, `xenobot/modules/presence_community_birthday_test.go`, `xenobot/modules/presence_community_birthday_forget_test.go` (new), `AGENTS.md`
**Commit:** 4ee8381 (`fix(47): WR-01 keep the birthday greeting out of reach of /memories Clear all`)

**Verified first:** `chatForgetMemberStrict` (Clear all) writes the notes forget marker (`chatMarkForgottenStrict`) and not the birthday delete. The greeting called `chatIsForgotten(..., row.SetUnix)` on that same marker, so a member whose date was saved before a Clear all was skipped until the marker expired (65 days). The new test failed on the old greeting code ("Clear all suspended the greeting: greetings 0, year 0") and passes now.

**Mechanism chosen (option 1, P47-07 stays binding):** a second Redis key, `xenobot:chat:{<chat>}:forgotb:<user>` (`chatBirthdayForgetKey`), same value (unix second), same TTL (`chatForgetMarkerTTL`), read only by the birthday greeting (`chatBirthdayHeldBack`, fail closed like `chatIsForgotten`, `set_unix` compare unchanged). Writers:
- `/forgetme` (`chat.go`): always, before the deletes, right after the notes marker.
- `chatForgetMemberAt` (seen leave): only in a group whose birthday greetings are on (`chatBirthdaysOn`; an unreadable switch counts as on, as `chatRemindOn` does).
- `chatForgetMemberStrict` (Clear all): never. Its code is unchanged.

Why a second key and not a flag in the existing value: every other reader (`chatForgottenAt`, follow-up and reminder workers, chime-ins, welcome-back, the notes writer) parses the value as an integer. A second key leaves the notes marker byte-identical for all of them, needs no change on the rolling-deploy view (Phase 47 is not live on old replicas, and an old replica never reads the new key), and writes nothing for a leave unless birthdays are on. `chatMarkForgottenStrict` was split only to share `chatSetForgetMarker` (same `SET` with the same bounds); its behaviour is identical.

**Leave decision (IN-06):** a seen leave does not write the birthday marker when birthday greetings are off, and it does not depend on memories or Remind. Where there is no marker, a surviving row of a member who is gone is caught by the greeting's live `getChatMember` (gone deletes the row). The residual case (leave with greetings off and delete failed, then rejoin and greetings turned on) is documented in AGENTS.md (the greeting bullet says so) and is not widened further, because writing a key for every leave in every group would widen what a leave stores. AGENTS.md no longer says the marker catches every leave.

**AGENTS.md (same commit):** the greeting bullet (the "stated limit" sentence naming Clear all is gone; it now says the greeting never reads the notes marker and Clear all keeps the greeting), the `/forgetme` bullet, the P47-07 sentences in the Data bullet and the decision list, the Phase 47 Redis key list (new key `:forgotb:`), and the Phase 47 test-name list. The migration file `20261209130000_add_birthday_set_unix.sql` is untouched.

**Tests (`presence_community_birthday_forget_test.go`, light, single-line declarations, no `t.Skip`, no `t.Parallel`):**
- `TestBirthdayGreetingAfterClearAll`: save a date, run `chatForgetMemberStrict`, assert the notes marker exists and no birthday marker, tick, assert the greeting names the member and the year is claimed.
- `TestBirthdayGreetingAfterForgetMe`: real `/forgetme` through the dispatcher with the birthday delete failing (seam): marker written, nobody greeted, year unclaimed; then a re-saved date (`set_unix` later) is greeted.
- `TestBirthdayGreetingAfterLeave`: `chatForgetMemberAt` with a failing delete writes the marker and holds the greeting back (a second member is named); with the birthday switch off no marker is written.
- Two existing tests (`TestBirthdayGreeting` forgotten-member case, `TestBirthdayGreetingForgetMarkerAgainstSavedTime`) now write the birthday key instead of the notes key.

**Verification run:** `go test -tags testtools -race -count=1 -run '^(TestPhase47|TestCommunity|TestBirthday|TestShowsUp|TestShutdownEnds|TestForgetMe|TestChatForgetMember|TestMemories|TestChatMemory|TestApplyChatMemories|TestSettings|TestPresence|TestFeatures|TestApplyPresence|TestChime|TestRoomMemory)' ./xenobot/modules` passes (147 s); the hygiene tests that use the log hook pass; `make check-translations`, `make check-docs`, `make test-shard-check` pass; `CGO_ENABLED=0 go build ./...` passes; gofmt clean for the touched files; `gocyclo -over 19` and `dupl -t 100` report nothing for the touched non-test files; staticcheck reports nothing for the touched files (the remaining hits are in other files and predate this change). No locale text changed, so the 8 locales and `TestLocaleStyle` are untouched. `main.go` and `copy_settings.go` are untouched; no drain, handler group or dependency was added; `len(settingsPages)` stays 31 and `settingsMainOwnerRows` 17. The i18n and db package tests were not rerun because nothing in them changed.

Logic fix: marked as requiring human verification of the leave rule (birthday marker only while greetings are on).

## Bonus

### IN-04: test log hook race (done, trivial)

`chatMemoryLogHook` (`chat_memory_test.go`) now owns a `chatMemoryLogSwitch` whose `Store(true)` and the hook's append share one mutex. Once `off.Store(true)` returns, no line can still be appended, so the tests that read `lines` afterwards cannot race. No call site changed (all use `hook.off.Store(true)`).

## Skipped Issues

None in scope. Info items IN-01, IN-02, IN-03 and IN-05 were left alone (out of `critical_warning` scope); IN-06 is addressed by the AGENTS.md wording above.

---

_Fixed: 2026-12-08T22:35:00Z_
_Fixer: Claude (gsd-code-fixer)_
_Iteration: 3_
