---
phase: 39-shows-up
plan: 05
subsystem: chatprompt
tags: [prompts, translation, rituals, chatprompt-leaf]

requires:
  - phase: 39-shows-up
    provides: schema, repositories and backup parity (plans 39-01 to 39-04)
provides:
  - chatprompt.TranslateStatic, TranslateDynamic, TranslateUser, ParseTranslate
  - chatprompt.RitualUser with RitualMorning and RitualNight
  - constants TranslateMaxTokens, TranslateMaxInputRunes, TranslateMaxRunes, TranslateSame, RitualMaxTokens, RitualMaxRunes
affects: [39-10, 39-15]

actuals:
  tokens: 9000
  tasks: 1
  commits: 1
plan_head_before: 120be3b
plan_head_after: f745e4f

key-files:
  created:
    - xenobot/utils/chatprompt/showsup.go
    - xenobot/utils/chatprompt/showsup_test.go
  modified:
    - AGENTS.md

key-decisions:
  - "Blocks N1, T1 and D1-D2 applied verbatim; showsup.go imports strings only."

requirements-completed: []

status: complete
---

# Phase 39 Plan 05: Translation and daily line prompts Summary

Pure, code-owned prompts of the translation lane (instruction, target-language line, line-by-line framed user text, SAME-aware answer parser) and of the morning and night lines, in the chatprompt leaf. One commit (f745e4f).

## What was built

- `showsup.go` (block N1 verbatim) and `showsup_test.go` (block T1 verbatim, with `\xe2\x80\xae`-style escapes kept as escapes).
- AGENTS.md: the Phase 39 prompts description after the "carries no user ID, username or chat ID" sentence and the test names in the Phase 39 test families bullet.

## Deviations from Plan

None - plan executed exactly as written.

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^(TestTranslatePrompts|TestRitualPrompts)$' ./xenobot/utils/chatprompt` failed to build: `undefined: TranslateStatic`, `TranslateMaxTokens`, `TranslateDynamic`, `TranslateUser`, `TranslateMaxInputRunes` (and the rest).
- Green: `-run '^(TestTranslatePrompts|TestRitualPrompts|TestChatpromptPackageIsLeaf)$' -v` PASS for all three; `ok ... xenobot/utils/chatprompt`.
- Mutation (a): `body := text` in `TranslateUser` failed `TestTranslatePrompts/the_message_is_framed_line_by_line_as_data` and `.../the_message_is_cut_at_the_input_cap_and_a_blank_one_gives_nothing`; reverted. Mutation (b): deleting `core = strings.TrimRight(core, ".")` failed `TestTranslatePrompts/ParseTranslate_reads_SAME,_a_translation_or_nothing`; reverted. Green again afterwards.
- `go test -tags testtools -race -count=1 . ./xenobot/utils/chatprompt`: both `ok`.
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: `0 issues.`; `gofmt -l` on the two files printed nothing.
- Gates: format-character grep over both files 0; `xe2.x80.xae` in the test 4; `TranslateStatic` in AGENTS.md 1, `TestTranslatePrompts` 1; five `func` lines in showsup.go. The commit touches no module, database, go.mod, go.sum or main.go file.

## Commits

- `f745e4f` feat(showsup): translation and daily line prompts

## Known Stubs

None.

## Threat Flags

None.

## Artifacts produced

Confirmed present: constants `TranslateMaxTokens` (2000), `TranslateMaxInputRunes` (400), `TranslateMaxRunes` (1200), `TranslateSame`, `RitualMaxTokens` (1500), `RitualMaxRunes` (280), `RitualMorning`, `RitualNight`; functions `TranslateStatic`, `TranslateDynamic`, `TranslateUser`, `ParseTranslate`, `RitualUser`; tests `TestTranslatePrompts`, `TestRitualPrompts` with `wantTranslateStatic`, `wantRitualMorning`, `wantRitualNight`.

## Self-Check: PASSED
