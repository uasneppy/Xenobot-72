---
phase: 47-feature-discoverability-birthdays-milestones-and-full-parity
plan: 04
subsystem: presence-birthdays
tags: [birthday-command, presence, callbacks, date-parser, locales, fact-sheet, docs]

requires:
  - phase: 47-01
    provides: "birthdays.Set, Get, Delete and ValidDate; presence.GetFresh with BirthdaysEnabled"
  - phase: 47-03
    provides: "the community_locale_test.go limits table, the featuresDesc registration pattern and the Commands for everyone help section"
provides:
  - "/birthday: a member sets, views and removes their own month and day in a group; the year of a typed date is discarded"
  - "bdy|v1 remove button: exactly fields a and u, owner-only, deletes only the presser's own row of the button's chat"
  - "birthdayParse: a strict date grammar that refuses ambiguous numeric dates and impossible dates, with English and group-language month names"
  - "28 birthday_ locale keys in 8 languages with limits rows, the help line, the fact sheet entry and regenerated docs"
affects: [47-05 birthday greeting cycle, 47-07 cb page, 47-08 closing plan and AGENTS.md]

actuals:
  tokens: 28600
  tasks: 3
  commits: 4

plan_head_before: 1614b492f1ce2ee3aad8e15261402737937a47f6
plan_head_after: e50cb5586e852d41412360d5703d711ac3847410
commits: 4

tech-stack:
  added: []
  patterns:
    - "A pure parser returning (value, outcome) with a zero-value invalid outcome, split into small helpers to hold cyclomatic complexity"
    - "Month names live in locale keys as a display form followed by accepted spellings separated by |, matched English first"
    - "A callback decoder that checks namespace, exact field set and field shape before any I/O"

key-files:
  created:
    - xenobot/modules/presence_birthday.go
    - xenobot/modules/presence_birthday_parse.go
    - xenobot/modules/presence_birthday_parse_test.go
    - xenobot/modules/presence_birthday_test.go
  modified:
    - xenobot/modules/presence_reactions.go
    - locales/en.yml
    - locales/uk.yml
    - locales/es.yml
    - locales/fr.yml
    - locales/hi.yml
    - locales/id.yml
    - locales/pt.yml
    - locales/ru.yml
    - xenobot/i18n/community_locale_test.go
    - xenobot/utils/xenopersona/factsheet.go
    - docs/src/content/docs/commands/presence/index.md

key-decisions:
  - "birthdayParseOutcome's zero value is birthdayInvalid, so a forgotten assignment can never read as a parsed date"
  - "A numeric token must use one separator character (14.03/2000 is invalid); a trailing year is read for shape only (2 or 4 digits) and discarded, and 2000-02-30 and 29.02.2001 are judged by birthdays.ValidDate (29 February is valid in any year)"
  - "The button's chat comes from the message the button sits in (a group or supergroup), never from callback data; the member's own user ID is the second delete scope"

patterns-established:
  - "Phase 47 member-facing commands: view and remove always work, set needs the fresh switch read and no Staff Group"

requirements-completed:
  - MIL-01
  - MIL-03

coverage:
  - id: D1
    description: "A member's /birthday <date> with Birthdays on stores only month and day (year discarded) and replies with the saved date and a remove button only that member can use; the reply echoes the parsed date, never the typed text"
    requirement: "MIL-01"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_birthday_test.go#TestBirthdayCommand"
        status: pass
    human_judgment: false
  - id: D2
    description: "An ambiguous numeric date is refused with birthday_ambiguous and stores nothing, an impossible date is birthday_invalid, 29 February is accepted with the 28 February note; every unambiguous numeric, named, ordinal and local-language form parses"
    requirement: "MIL-01"
    verification:
      - kind: unit
        ref: "xenobot/modules/presence_birthday_parse_test.go#TestBirthdayParse"
        status: pass
      - kind: integration
        ref: "xenobot/modules/presence_birthday_test.go#TestBirthdayCommand"
        status: pass
    human_judgment: false
  - id: D3
    description: "View and remove work whatever the switch says; set is refused while the switch is off or unreadable and in a Staff Group; a private chat gets birthday_private; an anonymous admin or a bot gets no reply; a disabled /birthday ends at the check"
    requirement: "MIL-01"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_birthday_test.go#TestBirthdayCommand"
        status: pass
    human_judgment: false
  - id: D4
    description: "The bdy|v1 button carries exactly a and u (at most 64 bytes), is answered exactly once, refuses forged field sets before any read, answers birthday_not_yours to anyone but u, and deletes only the presser's own row of the button's chat"
    requirement: "MIL-01"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_birthday_test.go#TestBirthdayCallback"
        status: pass
      - kind: unit
        ref: "xenobot/modules/presence_birthday_test.go#TestBirthdayCallbackBytes"
        status: pass
    human_judgment: false
  - id: D5
    description: "/birthday is Disableable and checks its own name; all 28 birthday_ keys exist within their ceilings in 8 locales; it is listed in presence_help_msg, the fact sheet (persona budget intact) and the generated docs"
    requirement: "MIL-03"
    verification:
      - kind: unit
        ref: "xenobot/i18n#TestCommunityLocaleKeys, TestShowsUpHelpTexts, TestLocaleStyle; xenobot/utils/xenopersona#TestEmpathyGearShift; xenobot/modules#TestXenopersonaFactSheetMatchesRegistry, TestDisableRefusesNamesThatHaveNoCheck, TestCommandRepliesStayInsideTheHandler"
        status: pass
    human_judgment: false
  - id: D6
    description: "The wording of the birthday_ keys and month spellings in es, fr, hi, id, pt and ru reads naturally"
    requirement: "MIL-01"
    verification: []
    human_judgment: true
    rationale: "Machine tests hold keys, ceilings, placeholders, markup and that no month spelling names two months; they do not hold translation quality"

duration: 15min
completed: 2026-12-08
status: complete
---

# Phase 47 Plan 04: /birthday Member Command Summary

**`/birthday` lets a member keep only the month and day of an unambiguous date in one group and remove it with their own `bdy|v1` button at any time, with a parser that refuses `03/04` and `31 April` and reads month names in English and the group's language.**

## Performance

- **Duration:** about 15 min
- **Tasks:** 3 (one tracer, one TDD, one auto)
- **Files:** 16 changed

## Accomplishments

- Tracer: `birthdayCommand` and `birthdayCallback` registered in `LoadPresence` through `helpers.WrapCommand(dispatcher, birthdayDesc, ...)` and `callbackquery.Prefix("bdy|")` at group 0, with the numeric date grammar and the en and uk keys. Proven through the real dispatcher before any expansion (`Tracer verified end-to-end`): set, feb 29 note, ambiguous, impossible, view, every remove word, switch off, unreadable switch, failed write, Staff Group, private chat, anonymous admin and bot, disabled command, own-press delete, wrong presser, forged data, private-chat press, failed delete, and row isolation across members and groups.
- Task 2 (TDD): the named-month grammar (English names and abbreviations first, then the group's own spellings; day and month in either order; ordinals; an optional four-digit year discarded).
- Task 3: the 28 keys in `es fr hi id pt ru`, the limits rows and plain keys, the `/birthday` bullet in every `presence_help_msg` (naming `/forgetme`, leaving the group and the admins turning Birthdays off as what deletes the date), `"/birthday"` in the Presence fact sheet entry, regenerated docs, and `TestBirthdayCallbackBytes`.

## Task Commits

1. **Task 1 (tracer): command, callback, numeric parser, en and uk keys, tests** - `2df2696` (feat)
2. **Task 2 RED: named-month grammar test** - `2ec1af1` (test)
3. **Task 2 GREEN: named-month parser** - `a9b838c` (feat)
4. **Task 3: 8-locale parity, limits rows, help, fact sheet, docs, byte test** - `e50cb55` (feat)

## TDD notes (Task 2)

- RED (`2ec1af1`): `TestBirthdayParse` compiled against the numeric-only parser (the named branch a stub returning invalid) and failed on exactly the 16 named-month and local-language rows; every numeric, ambiguous and invalid row already passed. Semantic assessment: the failures are the planned assertions, not build, load or fixture faults. The machine classifier `gsd_run check tdd-red-evidence` was not run because the plan is `type: execute` with a `tdd="true"` task, not a `type: tdd` plan.
- GREEN: `a9b838c`. The numeric branch was split into `birthdayParseISO` and `birthdayParseOrdered` in the same commit to hold the complexity at or under 15; no separate REFACTOR commit.

## Deviations from Plan

None - plan executed exactly as written. (Task 1 shipped the numeric forms only and a stub named-month function, as the plan directs, so Task 2's RED was genuine.)

## Verification run

- `go test -tags testtools -race -count=1 -run '^(TestBirthdayParse|TestBirthdayCommand|TestBirthdayCallback|TestBirthdayCallbackBytes|TestXenopersonaFactSheetMatchesRegistry|TestCommandRepliesStayInsideTheHandler|TestDisableRefusesNamesThatHaveNoCheck|TestHelpModuleNamesExist|TestFeaturesCardFitsEveryLocale)$' ./xenobot/modules` exit 0.
- `go test -tags testtools -race -count=1 ./xenobot/i18n` exit 0 (80 s; includes `TestCommunityLocaleKeys`, `TestShowsUpHelpTexts`, `TestLocaleStyle`, `TestLocalePlaceholdersMatchOtherLanguages`); `go test ... ./xenobot/utils/xenopersona` exit 0 (includes `TestEmpathyGearShift`); `TestNoRawNewCommand` passes in `./xenobot/utils/helpers`.
- `make check-translations` exit 0 ("All translations are present"); `make check-docs` exit 0 after `make generate-docs` ("No drift detected").
- `CGO_ENABLED=0 go build ./...` ok; `go vet -tags testtools ./xenobot/modules ./xenobot/i18n` clean; gofmt clean on every touched file.
- `git diff --exit-code main.go xenobot/modules/copy_settings.go` exit 0.
- Acceptance greps: `birthdayDesc` in presence_reactions.go 2; `callbackquery.Prefix(birthdayCallbackNamespace` 1; `^birthday_` 28 in each of the 8 locale files; `"/birthday"` in factsheet.go 1; `/birthday` in the Presence docs 3; `"sept"` in the parser 1; `TestBirthdayParse` signature on one line 1.
- Not run: `make test`, `golangci-lint`, the whole `xenobot/modules` package (per the environment instructions).

## Known Stubs

None. (The named-month stub of Task 1 was replaced in Task 2.)

## Threat Flags

None. The surface is exactly the plan's threat model: T-47-12 (callback forgery, covered by `TestBirthdayCallback`), T-47-13 (replies echo only the rendered month and day, no raw text, year, name or ID), T-47-14 (`TestBirthdayParse`, `birthdays.ValidDate` and the table CHECK), T-47-15 (Staff Group, switch and sender gates in `TestBirthdayCommand`).

## For plan 47-08 (AGENTS.md, carried over)

AGENTS.md was not edited here. Rules this plan adds:

- **`/birthday` (MIL-01, P47-02, P47-10):** `presence_birthday.go` and `presence_birthday_parse.go`; `birthdayDesc` (`Disableable`, `CheckDisabled("birthday")`) and the `bdy|` callback are registered in `LoadPresence` (`presence_reactions.go`) at group 0 with no `SetAllowChannel`, no new handler group, goroutine or drain. Handler order: a private chat replies `birthday_private`; other chat types end silently; `raidFloodSenderCounts` false or a bot sender ends with no reply; the argument is `chatCommandArgument(chatMessageText(msg))` under `birthdayCommandTimeout` (3 s); no argument views, `off`, `clear` or `remove` (any case) deletes, anything else sets. View and remove work whatever the switch says. A set replies `birthday_unavailable` in a Staff Group (`presenceIsStaffGroup`, fail closed), `birthday_failed` when the fresh switch read (`birthdaySwitch`, `presence.GetFresh`) fails, `birthday_off` when it is off, `birthday_ambiguous` or `birthday_invalid` (each plus a blank line and `birthday_usage`) for a date `birthdayParse` refuses, and stores month and day through `birthdaySet` (the seams `birthdaySet`, `birthdayGet`, `birthdayDelete`, `birthdaySwitch` are package variables). The reply echoes only the parsed date rendered from `birthday_date` and `birthday_month_<n>`, never the typed text or year; 29 February adds `birthday_set_feb29`. Logs carry chat and user IDs and an error class only.
- **Parser:** `birthdayParse(raw, local)` lower-cases and collapses white space, drops a trailing `.` or `,`; a numeric token (one separator character among `- . /`) is `YYYY-MM-DD`, or two parts with an optional two- or four-digit year last, where the part above 12 is the day, two equal parts at most 12 are both, and two different parts both at most 12 are `birthdayAmbiguous`; a text with a month name takes two tokens (a day with an optional `st nd rd th .` suffix and a month name, either order) and an optional four-digit year last. English names (`birthdayEnglishMonths`) are matched before the group's `birthday_month_<n>` spellings (display form first, then accepted spellings separated by `|`). Every result passes `birthdays.ValidDate`. The zero outcome is `birthdayInvalid`.
- **Button `bdy|v1`:** fields exactly `a` (`r`) and `u` (a positive 1 to 19 digit user ID), at most 64 bytes, decoded by `birthdayDecode` before any I/O; the message must be in a group or supergroup; the presser must equal `u` (else the alert `birthday_not_yours`); the delete is `birthdayDelete(chat of the button's message, presser)`; the message is edited to `birthday_removed` or `birthday_none` with no keyboard; the query is answered exactly once.
- **Locale family:** 28 `birthday_` keys in 8 languages with rows in `communityLocaleLimits`; `birthday_btn_remove`, `birthday_not_yours` and the twelve month keys are plain keys. `presence_help_msg` lists `/birthday` under "Commands for everyone" and says what deletes the date; the fact sheet's Presence entry lists `/birthday` (11 runes of persona budget; 47-07 adds its own).
- **Tests:** `TestBirthdayParse` (`presence_birthday_parse_test.go`), `TestBirthdayCommand`, `TestBirthdayCallback`, `TestBirthdayCallbackBytes` (`presence_birthday_test.go`), `TestCommunityLocaleKeys`.

## Self-Check: PASSED
