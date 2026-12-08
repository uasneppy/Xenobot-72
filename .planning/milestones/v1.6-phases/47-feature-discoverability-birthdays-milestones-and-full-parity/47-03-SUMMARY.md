---
phase: 47-feature-discoverability-birthdays-milestones-and-full-parity
plan: 03
subsystem: presence-discoverability
tags: [features-command, presence, locales, fact-sheet, docs, discoverability]

requires:
  - phase: 47-01
    provides: "presence.Settings BirthdaysEnabled, MilestonesEnabled and WelcomeBackEnabled"
provides:
  - "/features: one synchronous card of the companion features that are on in a group, built from cached state under a 2 s context"
  - "31 features_ locale keys in 8 languages and TestCommunityLocaleKeys, the limits test later plans extend for birthday_, milestone_ and welcomeback_"
  - "the /features line in presence_help_msg, the fact sheet entry and the regenerated Presence docs page"
affects: [47-04 birthday command, 47-07 cb page, 47-08 closing plan and AGENTS.md]

actuals:
  tokens: 21000
  tasks: 2
  commits: 2

plan_head_before: 8a3306a3e982e975cb1416c68108b3aa98d6e39a
plan_head_after: 230499f0365fc3b92b1afdb1f02853340730c7a2
commits: 2

tech-stack:
  added: []
  patterns:
    - "A pure catalog (key, command, on) plus a pure judge and renderer, with one thin handler that reads cached state through package-variable seams"
    - "A fail-open SET NX cooldown on a member's own command reply, as memoriesListingAllowed"

key-files:
  created:
    - xenobot/modules/presence_features.go
    - xenobot/modules/presence_features_test.go
    - xenobot/i18n/community_locale_test.go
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
    - xenobot/utils/xenopersona/factsheet.go
    - docs/src/content/docs/commands/presence/index.md

key-decisions:
  - "The AI-reaction line is keyed on mode low or medium, not on != off, because a zero-value Settings carries an empty mode that the repository normalises to off; the pure judge must not read an empty string as on"
  - "Welcome and goodbye come from greetings.LoadSettingsContext as it returns them (a missing block reads on, a chat the bot never met reads goodbye off), not from a guess"
  - "/features sits in LoadPresence through helpers.WrapCommand at group 0 with the descriptor in presence_reactions.go; no new handler group, drain or goroutine"

requirements-completed:
  - DISC-01

coverage:
  - id: D1
    description: "/features replies once, to the command, with only the features that are on, in catalog order, HTML and no link preview; AI lines need the owner's Conversations with a configured provider and the Message log where it is needed; a line tied to a disabled command is omitted"
    requirement: "DISC-01"
    verification:
      - kind: unit
        ref: "xenobot/modules/presence_features_test.go#TestFeaturesLines"
        status: pass
      - kind: integration
        ref: "xenobot/modules/presence_features_test.go#TestFeaturesCommand"
        status: pass
    human_judgment: false
  - id: D2
    description: "The card never shows the archive's chat ID or thread ID; a Staff Group answers features_none with zero reads, a private chat features_private with zero reads, a failed read features_unavailable, and a second /features inside 15 s sends nothing (fail open without Redis); a disabled /features ends at the check"
    requirement: "DISC-01"
    verification:
      - kind: integration
        ref: "xenobot/modules/presence_features_test.go#TestFeaturesCommand"
        status: pass
    human_judgment: false
  - id: D3
    description: "All 31 features_ keys exist, are non-empty and within their ceilings in all 8 locales with only the {n} placeholder of the reactions line, and the fullest card is at most 3800 UTF-16 units in every language"
    requirement: "DISC-01"
    verification:
      - kind: unit
        ref: "xenobot/i18n/community_locale_test.go#TestCommunityLocaleKeys"
        status: pass
      - kind: unit
        ref: "xenobot/modules/presence_features_test.go#TestFeaturesCardFitsEveryLocale"
        status: pass
    human_judgment: false
  - id: D4
    description: "/features is Disableable, checks its own name, is listed in presence_help_msg in all 8 languages, the fact sheet (persona budget intact) and the generated Presence docs"
    requirement: "DISC-01"
    verification:
      - kind: unit
        ref: "xenobot/modules/presence_features_test.go#TestFeaturesCommand (disabled /features subtest)"
        status: pass
      - kind: unit
        ref: "xenobot/modules#TestDisableRefusesNamesThatHaveNoCheck, TestCommandRepliesStayInsideTheHandler, TestXenopersonaFactSheetMatchesRegistry, TestHelpModuleNamesExist"
        status: pass
      - kind: unit
        ref: "xenobot/i18n#TestShowsUpHelpTexts, TestLocaleStyle, TestLocalePlaceholdersMatchOtherLanguages; xenobot/utils/xenopersona#TestEmpathyGearShift"
        status: pass
    human_judgment: false
  - id: D5
    description: "The wording of the 31 lines in the six non-English, non-Ukrainian languages reads naturally"
    requirement: "DISC-01"
    verification: []
    human_judgment: true
    rationale: "Machine tests hold keys, ceilings, placeholders and markup, not translation quality; the strings follow the existing presence_help_msg register of each language"

duration: 14min
completed: 2026-12-08
status: complete
---

# Phase 47 Plan 03: /features Discoverability Card Summary

**A cached, 2 s bounded, 15 s per-group cooled-down `/features` that lists in the group's language only the companion features that are on there, with neutral Staff Group, private and error answers and no archive target ever shown.**

## Performance

- **Duration:** about 14 min (2026-12-08T19:21Z to 19:35Z)
- **Tasks:** 2 (one tracer, one auto)
- **Files:** 14 changed

## Accomplishments

- Tracer: `presence_features.go` (cooldown key `xenobot:presence:{<chat>}:feat:cd`, `featuresClaimCooldown`, `featuresReadState`, the 26-entry `featuresCatalog`, the pure `featuresLines` and `featuresCardText`, `featuresCommand`), registered in `LoadPresence` through `helpers.WrapCommand(dispatcher, featuresDesc, ...)`. Proven through the real dispatcher before any expansion; the tracer verify command was re-run and passed (`Tracer verified end-to-end`).
- Task 2: the 31 keys in `es fr hi id pt ru`, the `/features` bullet under a new "Commands for everyone" heading in every `presence_help_msg`, `"/features"` in the Presence fact sheet entry, regenerated docs, `community_locale_test.go` and `TestFeaturesCardFitsEveryLocale`.

## Task Commits

1. **Task 1 (tracer): command, catalog, en and uk keys, tests** - `5b1af83` (feat)
2. **Task 2: 8-locale parity, community locale test, help, fact sheet, docs** - `230499f` (feat)

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Bug] Empty AI-reaction mode read as on**
- **Found during:** Task 1 (first `TestFeaturesLines` run)
- **Issue:** The plan's catalog says `AIReactMode != presence.AIReactModeOff`, but a zero-value `presence.Settings` (as the pure test table builds it) has mode `""`, which the repository only normalises to `off` on read, so the pure judge showed the AI-reaction line for every conversation-enabled state.
- **Fix:** the entry is on only for `AIReactModeLow` or `AIReactModeMedium`; the read path is unchanged because `presence.Get` already normalises.
- **Files modified:** xenobot/modules/presence_features.go
- **Commit:** 5b1af83

**2. [Rule 3 - Blocker] Command test cannot rely on the greetings default for an unknown chat**
- **Found during:** Task 1 design
- **Issue:** `greetings.LoadSettingsContext` reads goodbye off for a chat the bot has never met (the harness chat is not in `chats`), so "welcome and goodbye lines (greetings defaults)" is not what the real reader returns there.
- **Fix:** `TestFeaturesCommand` swaps `featuresGreetings` for a stub returning both on in the card subtests (and both off in the "nothing on" subtest); the real reader is still the production default. `TestFeaturesLines` covers the pure side.
- **Files modified:** xenobot/modules/presence_features_test.go
- **Commit:** 5b1af83

**Total deviations:** 2 auto-fixed (1 Rule 1, 1 Rule 3). **Impact:** none on the plan's contracts.

## Verification run

- `go test -tags testtools -race -count=1 -run '^(TestFeaturesLines|TestFeaturesCommand|TestFeaturesCardFitsEveryLocale|TestXenopersonaFactSheetMatchesRegistry|TestHelpModuleNamesExist|TestCommandRepliesStayInsideTheHandler|TestDisableRefusesNamesThatHaveNoCheck)$' ./xenobot/modules` exit 0; `TestNoRawNewCommand` passes in `./xenobot/utils/helpers`.
- `go test -tags testtools -race -count=1 ./xenobot/i18n ./xenobot/utils/xenopersona` exit 0 (includes `TestCommunityLocaleKeys`, `TestShowsUpHelpTexts`, `TestLocaleStyle`, `TestLocalePlaceholdersMatchOtherLanguages`, `TestEmpathyGearShift`).
- `make check-translations` exit 0 ("All translations are present"); `make check-docs` exit 0 after `make generate-docs` ("No drift detected").
- `CGO_ENABLED=0 go build ./...` ok; `go vet -tags testtools ./xenobot/modules ./xenobot/i18n` clean; gofmt clean on every touched file (it still lists the pre-existing `xenobot/i18n/chat_brief_locale_test.go`).
- `git diff --exit-code main.go xenobot/modules/copy_settings.go` exit 0.
- Acceptance greps: `featuresDesc` in presence_reactions.go 2; `"feat:cd"` in presence_features.go 1; `^features_` 31 in each of the 8 locale files; `"/features"` in factsheet.go 1; `/features` lines in the Presence docs 3.
- Not run: `make test`, `golangci-lint`, the whole `xenobot/modules` package (per the environment instructions).

## Known Stubs

None.

## Threat Flags

None. No endpoint, auth path or trust boundary beyond the plan's threat model (T-47-09 to T-47-11, all mitigated and covered by `TestFeaturesCommand`).

## For plan 47-08 (AGENTS.md, carried over)

AGENTS.md was not edited here. Rules this plan adds:

- **`/features` (DISC-01, P47-01):** `presence_features.go`, registered in `LoadPresence` (`presence_reactions.go`) through `helpers.WrapCommand` with `featuresDesc` (`Disableable`, `CheckDisabled("features")`, group 0, no new handler group, goroutine or drain). The handler order is: private chat replies `features_private`; other chat types end silently; the per-group cooldown `xenobot:presence:{<chat>}:feat:cd` (`SET NX`, `featuresCooldown` 15 s, silent inside the window, fails open without Redis or on a Redis error); a Staff Group (`presenceIsStaffGroup`, fail closed) replies `features_none` with nothing read; the cached state read (`featuresReadState`: `chatconv.Get`, `presenceSettingsGet`, `reactions.GetReactionRulesContext`, `greetings.LoadSettingsContext`, `disabling.GetChatDisabledCMDsCachedContext`, each a package-variable seam) under `featuresReadTimeout` 2 s, an error replies `features_unavailable` (logged by chat ID and error class only); no line replies `features_none`; else the card. Replies are sent inside the handler in HTML with link previews off.
- **Catalog:** `featuresCatalog` (26 entries in display order); AI lines need `conv.Enabled` plus `chatProviderConfigured`, log lines also `conv.LogEnabled`; an entry tied to `ask`, `unrollshort`, `memories`, `referendum`, `inspect` or `birthday` is omitted while that command is disabled; the archive and highlight lines need a linked target and never render `ArchiveChatID` or `ArchiveThreadID`; the AI-reaction line needs mode low or medium; `features_line_reactions` takes `{n}`.
- **Locale family:** 31 `features_` keys in 8 languages (`features_title`, `_hint`, `_none`, `_private`, `_unavailable`, `features_line_<name>`), rows in `communityLocaleLimits` of `xenobot/i18n/community_locale_test.go`, which also covers the `birthday_`, `milestone_` and `welcomeback_` prefixes (each later plan adds its rows). `presence_help_msg` gained a "Commands for everyone" section with `/features`; the fact sheet's Presence entry lists `/features` (11 runes of persona budget; 47-04 and 47-07 add theirs).
- **Tests:** `TestFeaturesLines`, `TestFeaturesCommand`, `TestFeaturesCardFitsEveryLocale` (`presence_features_test.go`), `TestCommunityLocaleKeys`.

## Self-Check: PASSED
