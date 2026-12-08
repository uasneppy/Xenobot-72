---
phase: 47-feature-discoverability-birthdays-milestones-and-full-parity
verified: 2026-12-08T22:50:00Z
status: human_needed
score: 13/14 must-haves verified
covered_files: [".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-01-PLAN.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-01-SUMMARY.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-02-PLAN.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-02-SUMMARY.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-03-PLAN.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-03-SUMMARY.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-04-PLAN.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-04-SUMMARY.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-05-PLAN.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-05-SUMMARY.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-06-PLAN.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-06-SUMMARY.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-07-PLAN.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-07-SUMMARY.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-08-PLAN.md",".planning/phases/47-feature-discoverability-birthdays-milestones-and-full-parity/47-08-SUMMARY.md","AGENTS.md","Makefile","docs/src/content/docs/commands/presence/index.md","locales/en.yml","locales/es.yml","locales/fr.yml","locales/hi.yml","locales/id.yml","locales/pt.yml","locales/ru.yml","locales/uk.yml","migrations/20261209120000_add_birthdays_and_milestones.sql","migrations/20261209130000_add_birthday_set_unix.sql","xenobot/db/backup/backup.go","xenobot/db/backup/presence_community_test.go","xenobot/db/backup/roundtrip_test.go","xenobot/db/backup/testmain_test.go","xenobot/db/backup/types.go","xenobot/db/birthdays/repository.go","xenobot/db/birthdays/repository_test.go","xenobot/db/birthdays/testmain_test.go","xenobot/db/memberactivity/repository.go","xenobot/db/memberactivity/repository_test.go","xenobot/db/memberactivity/testmain_test.go","xenobot/db/migrations/birthday_set_unix_migration_test.go","xenobot/db/migrations/community_migration_test.go","xenobot/db/milestones/repository.go","xenobot/db/milestones/repository_test.go","xenobot/db/milestones/testmain_test.go","xenobot/db/models/chat_member_activity.go","xenobot/db/models/chat_member_birthday.go","xenobot/db/models/chat_milestone.go","xenobot/db/models/chat_presence.go","xenobot/db/presence/community.go","xenobot/db/presence/community_test.go","xenobot/db/presence/repository.go","xenobot/db/presence/repository_test.go","xenobot/db/presence/showsup.go","xenobot/db/presence/showsup_test.go","xenobot/i18n/community_locale_test.go","xenobot/i18n/settings_locale_test.go","xenobot/modules/chat.go","xenobot/modules/chat_forget_test.go","xenobot/modules/chat_memory.go","xenobot/modules/chat_memory_test.go","xenobot/modules/chat_watch.go","xenobot/modules/memberreq_join.go","xenobot/modules/phase47_e2e_test.go","xenobot/modules/presence.go","xenobot/modules/presence_birthday.go","xenobot/modules/presence_birthday_parse.go","xenobot/modules/presence_birthday_parse_test.go","xenobot/modules/presence_birthday_test.go","xenobot/modules/presence_community.go","xenobot/modules/presence_community_apply_test.go","xenobot/modules/presence_community_birthday_forget_test.go","xenobot/modules/presence_community_birthday_test.go","xenobot/modules/presence_community_milestone_test.go","xenobot/modules/presence_community_welcomeback_test.go","xenobot/modules/presence_features.go","xenobot/modules/presence_features_test.go","xenobot/modules/presence_reactions.go","xenobot/modules/reactions_smart_test.go","xenobot/modules/settings_phase33_test.go","xenobot/modules/settings_presence.go","xenobot/modules/settings_presence_community.go","xenobot/modules/settings_presence_community_test.go","xenobot/modules/settings_presence_test.go","xenobot/modules/showsup_ritual.go","xenobot/modules/showsup_stats.go","xenobot/modules/showsup_stats_test.go","xenobot/modules/showsup_worker.go","xenobot/modules/test_harness_test.go","xenobot/utils/xenopersona/factsheet.go"]
covered_digest: "v4:sha256:976143a01920a555b424f71013c0cba542b459d993e6d399db7c4d14243b82a1"
behavior_unverified: 0
overrides_applied: 0
human_verification:
  - test: "Run make lint (golangci-lint v2 built with Go >= 1.26) in CI"
    expected: "No findings in the Phase 47 files"
    why_human: "The local golangci-lint 2.5.0 is built with go1.25 and refuses the go1.26 module ('can't load config'); lint could not be run here."
  - test: "Run the full make test (four module shards plus test-rest) and make test-postgres-integrity in CI"
    expected: "All green, including the Phase 47 entries of the PostgreSQL -run list"
    why_human: "Only targeted tests were run here. The local PostgreSQL test database was migrated before 20261209130000 existed, so TestBirthdayYearClaim fails against it with 'column set_unix does not exist'; against a freshly migrated throwaway database every Phase 47 integrity test passed. CI runs the migration chain first."
  - test: "In a real group, run /features with several switches on, then off; run it again within 15 s; run it in a private chat and in a Staff Group"
    expected: "One card listing exactly the enabled features, no archive or topic IDs; a second call within 15 s is silent; private chat points to a group; Staff Group gets the neutral 'nothing is on' line"
    why_human: "Live Telegram rendering and cooldown timing in a real client"
  - test: "Save /birthday for today's date in a group whose Birthdays switch is on, with the greeting hour set on the cb page from a phone; wait for the greeting hour in the group's time zone"
    expected: "Exactly one quiet (no notification) greeting naming the member in the ritual topic or General, inside the 30-minute window after the hour plus the chat's offset; nothing again that day; /forgetme deletes the date and names the birthday"
    why_human: "Real clock, time zone, DST and leap-day behaviour in production, and the cb page layout on a phone, cannot be proven without a live bot"
  - test: "Turn Milestones on and add a real member who brings the count to a round number (e.g. 50 or 100); separately, have a regular with 10+ active days speak after 21+ quiet days with Welcome-backs on"
    expected: "One quiet milestone line; one quiet welcome-back reply to that message, with a tone that reads naturally in the group's language"
    why_human: "Real joins, getChatMemberCount, and wording tone need a live group"
audit_acknowledged:
  milestone: v1.6
  at: 2026-12-08
  status: human_needed
---

# Phase 47: Feature Discoverability, Birthdays, Milestones & Full Parity Verification Report

**Phase Goal:** Members can inspect enabled companion features in one dynamic card, opt into group-scoped MM-DD birthdays and deterministic community milestones, and close Milestone v1.6 with complete 8-locale, Backup, Fact Sheet, docs, PostgreSQL, and `AGENTS.md` parity.
**Verified:** 2026-12-08T22:50:00Z
**Status:** human_needed
**Re-verification:** No (initial verification)

## Goal Achievement

### Observable Truths

| # | Truth | Status | Evidence |
|---|-------|--------|----------|
| 1 | SC1 / DISC-01: `/features` builds a synchronous card from cached chatconv, presence, reactions, greetings and disabling state (2 s context, 15 s per-chat SET NX cooldown), omits disabled commands and archive IDs, gives a Staff Group the neutral `features_none` with nothing read, and points a private chat to a group | ✓ VERIFIED | `presence_features.go` (`featuresReadTimeout` 2 s, `featuresCooldown` 15 s, `featuresCatalog` gates AI lines on `conv.Enabled && providerOK`, command lines dropped when disabled, archive line renders no ID). `featuresDesc` is `Disableable` with `CheckDisabled("features")`, registered through `WrapCommand` in `presence_reactions.go`. `TestFeaturesCommand`, `TestFeaturesLines`, `TestFeaturesCardFitsEveryLocale` pass |
| 2 | MIL-01: `/birthday` stores only month and day of an unambiguous date, refuses ambiguous numeric dates and impossible dates, accepts 29 February, has view/off/clear/remove and a `bdy|v1` remove button for the member only (≤ 64 B) | ✓ VERIFIED | `presence_birthday_parse.go` (`birthdayOrder` returns `birthdayAmbiguous` for two values ≤ 12 that differ; `birthdays.ValidDate`), `presence_birthday.go`; `TestBirthdayParse`, `TestBirthdayCommand`, `TestBirthdayCallback`, `TestBirthdayCallbackBytes` pass |
| 3 | MIL-01: the greeting runs in the Shows Up loop / ritual lane under StopChat, behind a Redis day claim, a fresh switch read, no Staff Group, no lockdown, a live getChatMember, the birthday forget marker and a PostgreSQL year claim; 29 Feb on 28 Feb in common years; quiet (DisableNotification) | ✓ VERIFIED | `showsup_worker.go:115` calls `runShowsUpBirthdayCycle`; `showsup_ritual.go:521` dispatches `chatCommunityRun`; `chatCommunityBirthdayRun` order verified in `presence_community.go`; `communityPost` sets `DisableNotification: true`. `TestBirthdayGreeting` (two replicas, Redis flush, Feb 29, Staff Group/lockdown, gone member, give-back), `TestShutdownEndsBirthdayGreeting` pass; `TestBirthdayYearClaim` passes on PostgreSQL (8 goroutines, 1 winner) |
| 4 | MIL-01 / SC2: at most one consolidated greeting per (chatID, local date) | ✓ VERIFIED (owner decision: wording amended 2026-12-08) | The review fix WR-01 (`593cb86`) gives the day claim back after a sent post when a celebrant was unconfirmed or the listing hit `birthdayListLimit` (25), so a second post the same day can name the remaining members. Each member is still greeted at most once a year. Deliberate and documented in AGENTS.md:2039, but contrary to the literal requirement wording. Human decision |
| 5 | MIL-01: `chat_member_birthdays` persists solely (chat_id, user_id, birth_month, birth_day, last_greeted_year), no birth year or age | ✓ VERIFIED (owner decision: wording amended 2026-12-08) | The table also holds `set_unix` (migration `20261209130000_add_birthday_set_unix.sql`, review WR-03): when the date was saved, not a birth year or age. The privacy intent holds; the literal "solely" does not. Human decision |
| 6 | MIL-01 retention: birthday and activity rows erased on a seen leave, `/forgetme`, switch-off and Backup reset; `/memories` Clear all does not suspend the greeting | ✓ VERIFIED | `chatForgetMemberAt` deletes both rows and writes the separate `:forgotb:` marker when greetings are on (`chat_memory.go:403-425`); `chat.go:194` (`/forgetme`); `applyPresenceDataSwitch` with `chatBirthdaysDeleteChat`; `clearPresence` deletes all three tables (`backup.go:1685-1691`). `TestChatForgetMember`, `TestForgetMeCommand`, `TestApplyPresenceCommunity`, `TestBirthdayGreetingAfterClearAll`/`AfterForgetMe`/`AfterLeave` pass (the iteration-3 fix `4ee8381` was not re-reviewed; its tests pass) |
| 7 | SC3 / MIL-02 milestones: a real human join (welcome path, after captcha) offers one check per group per 60 s; ritual lane reads paced getChatMemberCount; silent baseline first; monotonic high-water claim; round numbers 50, 100, 250, 500, 1000, 2500, 5000 … | ✓ VERIFIED | `memberreq_join.go:78` calls `communityJoinOffer` in the welcome closure; `communityMilestoneThrottle` 60 s; `milestones.For` sequence; `chatCommunityMilestoneRun`. `TestCommunityMilestone`, `TestMilestoneObserve` (PostgreSQL) pass |
| 8 | SC3 / MIL-02 welcome-backs: unaddressed message, 6 h `:act:seen` throttle (no DB write when off or throttled), ≥ 10 active days, ≥ 21-day gap, 60-day member claim, 3 h group claim, never Staff Group / lockdown / addressed / active-floor / moderated / forgotten | ✓ VERIFIED | `chat_watch.go:102` (after the addressed and vocative returns); `communityActivityGate`/`communityActivityRecord`; constants in `presence_community.go`. `TestCommunityWelcomeBack`, `TestMemberActivityObserve` (PostgreSQL), `TestChatWatchSharesPresenceReads` (unedited) pass |
| 9 | Migration `20261209120000` adds the four `chat_presence` columns, the partial index, and the three tables idempotently; the msgpack tags `bd bh ms wb` keep old cache values decoding off / hour 9 | ✓ VERIFIED | Migration file read; `TestCommunityMigrationPostgres` and `TestBirthdaySetUnixMigrationPostgres` pass on a freshly migrated database; `TestCommunitySettingsOldCache` passes |
| 10 | `cb` sub-page off `pc`: rows `[2 1 1 2]`, controls `bd bh ms wb` with `settingsRightChangeInfo`, fresh reads, Staff Group and group-menu refusals in step 1; `pc` 8 rows, `pr` 8 rows, 31 pages, 17 owner rows | ✓ VERIFIED | `settings_presence_community.go`, `settings_presence.go:279,291,1082`. `TestSettingsCommunity*`, `TestSettingsAuthorityCommunity`, `TestPhase47Codes`, `TestPhase33Codes`, `TestSettingsPresenceRoomCatchup` pass |
| 11 | BackupModulePresence round-trips the four settings with `omitempty`, strips `RitualThreadID`, never exports the three tables; `copy_settings.go` and `main.go` untouched | ✓ VERIFIED | `types.go:290-296`, `backup.go:1499-1766`; `git log 2b45f1a^..HEAD -- main.go xenobot/modules/copy_settings.go` is empty; `TestAllModulesRoundTripEveryMeaningfulField` passes on PostgreSQL; `xenobot/db/backup` package passes |
| 12 | 8-locale parity, help, fact sheet and docs: `features_`/`birthday_`/`milestone_`/`welcomeback_` and `settings_cb_` keys in all 8 locales, `presence_help_msg` names both commands in all 8, fact sheet lists `/features` and `/birthday`, docs page lists both, `chat_help_msg` ≤ 3996 | ✓ VERIFIED | `make check-translations` passes; `xenobot/i18n` package passes (`TestCommunityLocaleKeys`, `TestSettingsLabelLengths`, `TestShowsUpHelpTexts`, `TestChatBriefLocaleKeys`); both names present in every locale's `presence_help_msg`; `factsheet.go:118`; `TestXenopersonaFactSheetMatchesRegistry` and `xenobot/utils/xenopersona` pass; `make check-docs` reports no drift |
| 13 | SC4 gates: `make test-shard-check`, `make check-docs`, `make check-translations`, PostgreSQL integrity registration, `-race` suites | ✓ VERIFIED | `make test-shard-check` clean; `make check-docs` no drift; Makefile `test-postgres-integrity` lists `TestCommunityMigrationPostgres`, `TestBirthdaySetUnixMigrationPostgres`, `TestBirthdayYearClaim`, `TestMilestoneObserve`, `TestMemberActivityObserve` and the three packages; 52 Phase 47 module tests pass under `-race` |
| 14 | SC4 gate: `make lint` passes | ? UNCERTAIN | The local golangci-lint 2.5.0 (go1.25) refuses the go1.26 module. `go vet -tags testtools` on the touched packages and `CGO_ENABLED=0 go build ./...` are clean. CI must confirm |

**Score:** 13/14 truths verified (0 present, behavior-unverified; 1 uncertain: `make lint`, which only CI can run)

### Required Artifacts

| Artifact | Expected | Status | Details |
|----------|----------|--------|---------|
| `migrations/20261209120000_add_birthdays_and_milestones.sql` | Phase 47 schema | ✓ VERIFIED | Idempotent, no transaction control, no FK |
| `migrations/20261209130000_add_birthday_set_unix.sql` | Review fix WR-03 column | ✓ VERIFIED | Last in sort order, one `ADD COLUMN IF NOT EXISTS` |
| `xenobot/db/birthdays/repository.go` | ValidDate, Set, Get, Delete, ListDue, ClaimYear, ReleaseYear | ✓ VERIFIED | Wired to the greeting and `/birthday` |
| `xenobot/db/milestones/repository.go` | For, Observe, Release | ✓ VERIFIED | Wired to `chatCommunityMilestoneRun` |
| `xenobot/db/memberactivity/repository.go` | Observe, WelcomeRule, DeleteMember | ✓ VERIFIED | Wired to `communityActivityRecord` and `chatForgetMemberAt` |
| `xenobot/db/presence/community.go` | setters, BirthdayChat, ListBirthdayChats | ✓ VERIFIED | Used by the loop and the apply helpers |
| `xenobot/modules/presence_features.go` | /features | ✓ VERIFIED | Registered in `LoadPresence` |
| `xenobot/modules/presence_birthday*.go` | /birthday, parse, bdy|v1 | ✓ VERIFIED | Registered in `LoadPresence` |
| `xenobot/modules/presence_community.go` | greeting, milestones, welcome-backs | ✓ VERIFIED | Wired from the worker, the ritual lane, the join path and group 13 |
| `xenobot/modules/settings_presence_community.go` | cb page | ✓ VERIFIED | Merged into page `pr` |
| `xenobot/modules/phase47_e2e_test.go` | TestPhase47EndToEnd | ✓ VERIFIED | Passes |
| `xenobot/modules/showsup_stats.go` | community line in /stats | ✓ VERIFIED | `TestShowsUpStats` passes |
| `AGENTS.md` | Phase 47 rules | ✓ VERIFIED | 35 Phase 47/P47 mentions, including `bdy|v1`, tables, `:forgotb:`, `cb`, test families, and both deviations |

### Key Link Verification

| From | To | Via | Status |
|------|----|-----|--------|
| `showsup_worker.go` | `presence_community.go` | `showsUpTickOnce -> runShowsUpBirthdayCycle` | ✓ WIRED |
| `showsup_ritual.go` | `presence_community.go` | `chatRitualRun -> chatCommunityRun` when `chatCommunityKind` | ✓ WIRED |
| `memberreq_join.go` | `presence_community.go` | welcome closure -> `communityJoinOffer` | ✓ WIRED |
| `chat_watch.go` | `memberactivity` | `communityActivityWatch -> communityActivityObserve` | ✓ WIRED |
| `presence_reactions.go` | `presence_features.go` / `presence_birthday.go` | `WrapCommand(featuresDesc / birthdayDesc)`, `bdy|` callback | ✓ WIRED |
| `settings_presence.go` | `settings_presence_community.go` | `maps.Copy` of controls and actions; pc row `a=cb` | ✓ WIRED |
| `chat_memory.go` | birthdays / memberactivity | `chatForgetMemberAt -> chatBirthdaysDeleteMember, chatActivityDeleteMember` | ✓ WIRED |
| `backup.go` | the three repositories | `clearPresence`, `importCommunityData -> *.DeleteChatTx` | ✓ WIRED |

### Data-Flow Trace (Level 4)

| Artifact | Data | Source | Real data | Status |
|----------|------|--------|-----------|--------|
| /features card | `featuresState` | `chatconv.Get`, `presenceSettingsGet`, `reactions.GetReactionRulesContext`, `greetings.LoadSettingsContext`, `disabling.GetChatDisabledCMDsCachedContext` | yes | ✓ FLOWING |
| Birthday greeting | celebrants | `birthdays.ListDue` + live `GetChatMember` | yes | ✓ FLOWING |
| Milestone line | count | paced `GetChatMemberCount` + `milestones.Observe` | yes | ✓ FLOWING |
| cb page | stored settings | `presence.GetFresh` | yes | ✓ FLOWING |

### Behavioral Spot-Checks

| Behavior | Command | Result | Status |
|----------|---------|--------|--------|
| Phase 47 module tests (52 top-level, every test of the 17 module test files touched by the phase, plus guards) | `go test -tags testtools -race -count=1 -run '^(...)$' ./xenobot/modules` | ok, 52 PASS | ✓ PASS |
| Phase 47 DB, backup, migration, i18n and persona packages (SQLite) | `go test -tags testtools -race ./xenobot/db/{birthdays,milestones,memberactivity,presence,backup,migrations} ./xenobot/i18n ./xenobot/utils/xenopersona` | all ok | ✓ PASS |
| PostgreSQL integrity subset on a freshly migrated throwaway database | `XENOBOT_TEST_DATABASE=true go test -run '^(TestCommunityMigrationPostgres\|TestBirthdaySetUnixMigrationPostgres\|TestBirthdayYearClaim\|TestMilestoneObserve\|TestMemberActivityObserve\|TestAllModulesRoundTripEveryMeaningfulField\|...)$'` | all PASS | ✓ PASS |
| Same against the shared local test database | as above | `TestBirthdayYearClaim` FAIL: `set_unix` missing (that database was migrated before 20261209130000) | ? ENV (not a code gap) |
| Translations | `make check-translations` | all present | ✓ PASS |
| Docs drift | `make check-docs` | no drift | ✓ PASS |
| Shard list | `make test-shard-check` | no diff | ✓ PASS |
| Command registry guard | `go test -run '^TestNoRawNewCommand$' ./xenobot/utils/helpers` | PASS | ✓ PASS |
| Build / vet | `CGO_ENABLED=0 go build ./...`; `go vet -tags testtools` | clean | ✓ PASS |
| Lint | `golangci-lint run` | refused: built with go1.25 | ? SKIP (CI) |

### Probe Execution

Not applicable: the phase declares no `scripts/*/tests/probe-*.sh` probes.

### Requirements Coverage

| Requirement | Source Plan | Description | Status | Evidence |
|-------------|------------|-------------|--------|----------|
| DISC-01 | 47-03, 47-08 | Dynamic `/features` card | ✓ SATISFIED | Truth 1 |
| MIL-01 | 47-01, 02, 04, 05, 07, 08 | Opt-in birthdays, greeting, retention | ✓ SATISFIED (wording amended to match the code) | Truths 2, 3, 6; deviations in truths 4 and 5 |
| MIL-02 | 47-01, 02, 06, 07, 08 | Milestones and welcome-backs | ✓ SATISFIED | Truths 7, 8 |
| MIL-03 | 47-01, 02, 03, 04, 07, 08 | 8-locale, Backup, fact sheet, PostgreSQL, docs, AGENTS.md parity | ✓ SATISFIED (lint pending in CI) | Truths 9-14 |

No orphaned requirements: REQUIREMENTS.md maps exactly DISC-01, MIL-01, MIL-02 and MIL-03 to Phase 47, and every one appears in the plans.

### Anti-Patterns Found

| File | Line | Pattern | Severity | Impact |
|------|------|---------|----------|--------|
| `Makefile` | 129 | `XXXXXX` in a `mktemp` template | ℹ️ Info | Not a debt marker |
| `docs/src/content/docs/commands/presence/index.md` | 30-31 | "No description available" and Disableable ❌ for `/birthday` and `/features` | ℹ️ Info | Pre-existing generator behaviour (`/forgetme` reads the same); `make check-docs` is clean |

No TBD, FIXME, TODO or placeholder markers in any non-test file changed by the phase. Review Info items IN-01, IN-02, IN-03 and IN-05 stay deferred per the disposition ledger (accepted).

### Human Verification Required

1. **Decide on `set_unix` (MIL-01 "persist solely").** The birthday table holds a sixth column, the moment a date was saved, so the birthday forget marker can tell a re-saved date from one that a failed `/forgetme` left behind. It is no birth year or age. Accept with an override or amend the requirement wording.
2. **Decide on the same-day greeting retry (MIL-01 / SC2 "at most one greeting per local date").** When a celebrant could not be confirmed, or more than 25 are due, a later tick in the same window may post a second greeting that names only the members still waiting. No member is greeted twice. Accept with an override or amend the wording.
3. **Run `make lint` in CI.** The local golangci-lint cannot load a go1.26 module.
4. **Run the full `make test` and `make test-postgres-integrity` in CI.** The local shared PostgreSQL test database predates migration `20261209130000`. A freshly migrated database passes.
5. **Live `/features` in a real group.** Check the card contents, the 15 s silence, the private-chat answer and the Staff Group answer.
6. **Live birthday greeting.** Check the greeting hour in the group's time zone, the quiet post, one post per day, DST and 29 February behaviour, and the `cb` page on a phone.
7. **Live milestone line after a real join, and a welcome-back to a returning regular.** Also check the tone of both.

Suggested overrides, if the owner accepts the deviations (add to this file's frontmatter):

```yaml
overrides:
  - must_have: "MIL-01: chat_member_birthdays persists solely (chat_id, user_id, birth_month, birth_day, last_greeted_year), no birth year or age"
    reason: "set_unix (review WR-03) records when a date was saved, never a birth year or age; it lets the birthday forget marker honour a failed /forgetme delete"
    accepted_by: "<owner>"
    accepted_at: "<ISO timestamp>"
  - must_have: "MIL-01 / SC2: at most one consolidated greeting per (chatID, local date)"
    reason: "review WR-01: a member left unconfirmed or beyond the 25-row listing is greeted by a later tick the same day; each member is still greeted at most once a year by the PostgreSQL year claim"
    accepted_by: "<owner>"
    accepted_at: "<ISO timestamp>"
```

### Gaps Summary

No blocking gaps. Every artifact exists, is substantive and is wired. The behavioural invariants (one year claim per member across replicas and after a Redis flush, the monotonic milestone claim, the welcome-back claims, the StopChat give-backs) are covered by passing tests, and the claim tests also pass on PostgreSQL. Three items stay open for the owner and CI:

- two review-fix behaviours that depart from the literal MIL-01 wording on purpose (`set_unix`; the same-day retry), both documented in AGENTS.md;
- `make lint`, which cannot run in this environment;
- the live-bot behaviours listed above.

---

_Verified: 2026-12-08T22:50:00Z_
_Verifier: Claude (gsd-verifier)_

## Owner Decisions

Recorded on 2026-12-08 through the autonomous run's validation prompt (a genuine user answer):

- **MIL-01 wording:** the two review-fix deviations (the sixth column `set_unix`, and the same-day greeting retry that names only members still waiting) are accepted and the requirement wording was amended to match the code (`REQUIREMENTS.md` MIL-01 and `ROADMAP.md` Phase 47 success criterion 2). The two corresponding human-verification items are closed.
- **Live checks:** deferred. The remaining human items (CI `make lint`, CI full `make test` and `make test-postgres-integrity`, and the live `/features`, birthday greeting, milestone and welcome-back checks) stay under `STATE.md` Deferred Verification for Phase 47 (`/gsd-verify-work 47`).
