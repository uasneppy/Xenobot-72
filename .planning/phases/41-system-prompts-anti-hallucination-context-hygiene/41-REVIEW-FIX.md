---
phase: 41-system-prompts-anti-hallucination-context-hygiene
fixed_at: 2026-12-04T14:33:02Z
review_path: .planning/phases/41-system-prompts-anti-hallucination-context-hygiene/41-REVIEW.md
iteration: 1
findings_in_scope: 6
fixed: 6
skipped: 0
status: all_fixed
---

# Phase 41: Code Review Fix Report

**Fixed at:** 2026-12-04T14:33:02Z
**Source review:** `.planning/phases/41-system-prompts-anti-hallucination-context-hygiene/41-REVIEW.md`
**Iteration:** 1
**Verification environment:** Main checkout (`workflow.use_worktrees: false`)

**Summary:**
- Findings in scope: 6 (`CR-01`, `WR-01`, `WR-02`, `WR-03`, `WR-04`, `WR-05`)
- Fixed: 6
- Skipped: 0
- Info items (`IN-01`..`IN-03`): out of fix scope, remain advisory in `41-REVIEW.md`

## Fixed Issues

### CR-01: Canonicalization-order bypass using `unicode.Co` private-use runes in memory and lore write filters

**Files modified:** `xenobot/utils/lexguard/normalize.go`, `xenobot/utils/lexguard/guard_test.go`, `xenobot/modules/chat_memory.go`, `xenobot/modules/chat_lore.go`, `xenobot/modules/chat_hygiene_test.go`
**Commit:** `807ec4e2`
**Applied fix:** Added `unicode.Is(unicode.Co, r)` to `isDroppedInvisible` in `xenobot/utils/lexguard/normalize.go` (preserving `0 B/op`, `0 allocs/op` on clean ASCII/Cyrillic in `BenchmarkCheckClean` / `BenchmarkCheckCleanParallel` and `0 allocs/op` in `BenchmarkCheckLongBrief`) and added `0xE000` plus `Check("ху\uE000йня")` and `Check("pi\uE000zda")` assertions to `xenobot/utils/lexguard/guard_test.go`. Pre-cleaned inputs via `membermem.Clean` in `chatMemoryAcceptNotes` (`xenobot/modules/chat_memory.go`) and `chatLoreAcceptItems` (`xenobot/modules/chat_lore.go`) before `chatSanitizeText`, `chatLoreNamesMember`, `chatLoreInstructionPattern`, and `lexguard.Check`, rejecting inputs modified by `membermem.Clean` (`cleaned != note` / `cleaned != item`), and added `ху\uE000йня` / `pi\uE000zda` regression cases to `xenobot/modules/chat_hygiene_test.go`.

### WR-01: Stray trailing backtick literal in four `chatprompt` static system prompts

**Files modified:** `xenobot/utils/chatprompt/reaction.go`, `xenobot/utils/chatprompt/toys.go`
**Commit:** `a87aaacf`
**Applied fix:** Removed the stray `+ "`"` suffix from `reactionStaticPrompt` (`xenobot/utils/chatprompt/reaction.go`) and `referendumStaticPrompt`, `inspectStaticPrompt`, and `tieBreakerStaticPrompt` (`xenobot/utils/chatprompt/toys.go`).

### WR-02: `db/presence` read-time `splitStoredList` runs `lexguard.Check` without `cleanListEntry`

**Files modified:** `xenobot/db/presence/personality.go`, `xenobot/db/presence/personality_test.go`
**Commit:** `838d687b`
**Applied fix:** Updated `splitStoredList` in `xenobot/db/presence/personality.go` to normalize each line via `cleanListEntry(p)` before checking `p != "" && !lexguard.Check(p).Blocked`, and added `TestSplitStoredList` in `xenobot/db/presence/personality_test.go`.

### WR-03: Unformatted lines in `chatprompt_test.go` fail `gofmt`

**Files modified:** `xenobot/utils/chatprompt/chatprompt_test.go`
**Commit:** `4e99c593`
**Applied fix:** Ran `gofmt -w xenobot/utils/chatprompt/chatprompt_test.go` to align `TestName` map entries.

### WR-04: `FactSheetEntry.Summary` populated across all 32 entries but never used

**Files modified:** `xenobot/utils/xenopersona/factsheet.go`
**Commit:** `aa9779c6`
**Applied fix:** Removed the unused `Summary` field from `FactSheetEntry` and all 32 entries in `factSheetEntries`.

### WR-05: Redundant `normalizedCard` pass in `ReplacePortableTx`

**Files modified:** `xenobot/db/presence/repository.go`
**Commit:** `48002a79`
**Status:** `fixed: requires human verification` (necessity finding, explicitly requested)
**Applied fix:** Replaced `CharacterCard: normalizedCard(norm.CharacterCard)` with `CharacterCard: norm.CharacterCard` in `ReplacePortableTx` (`norm := normalizeSettings(s)` already normalizes `CharacterCard`).

## Verification

- `gofmt -l` on all 12 modified files: 0 files listed (clean). Note: `gofmt -l xenobot/` still lists 44 pre-existing unformatted files outside these fixes (including `xenobot/i18n/chat_brief_locale_test.go` from Phase 41 and 43 pre-existing files across `xenobot/`).
- `go vet -tags testtools ./...`: exited 0.
- `CGO_ENABLED=0 go build ./...`: exited 0.
- `~/go/bin/golangci-lint run --default=none --enable=godox,gocyclo,dupl ./...`: `0 issues.`
- `make test-shard-check`: exited 0.
- `make check-translations`: all 1076 translation keys present across all 8 locales (`ru`, `uk`, `en`, `es`, `fr`, `hi`, `id`, `pt`).
- `go test -tags testtools -bench='BenchmarkCheck(Clean|LongBrief)' -benchmem -run='^$' ./xenobot/utils/lexguard/...`: `BenchmarkCheckClean-14` (`0 B/op`, `0 allocs/op`), `BenchmarkCheckLongBrief-14` (`1 B/op`, `0 allocs/op`), `BenchmarkCheckCleanParallel-14` (`0 B/op`, `0 allocs/op`).
- `go test -tags testtools -race -count=1 ./xenobot/utils/lexguard/... ./xenobot/utils/xenopersona/... ./xenobot/utils/chatprompt/... ./xenobot/db/presence/...`: all 4 packages passed (`15.798s`, `1.227s`, `1.311s`, `1.554s`).
- `TZ=UTC go test -tags testtools -race -count=1 -run '^(TestChatMemoryHygieneWriteAndRead|TestChatLoreHygieneWriteAndRead|TestFollowupWorkerHygieneDrops|TestPresenceHygieneApplyAndRead|TestXenopersonaFactSheetMatchesRegistry|TestPromptHygieneZeroFalsePositives|TestChatBriefPrompt)$' ./xenobot/modules/...` (run with `BypassSandbox: true` after sandboxed run hit `dial tcp 127.0.0.1:57534: connect: operation not permitted` for `miniredis`): `ok github.com/uasneppy/Xenobot-72/xenobot/modules 3.499s`.

---

_Fixed: 2026-12-04T14:33:02Z_
_Fixer: the agent (gsd-code-fixer)_
_Iteration: 1_
