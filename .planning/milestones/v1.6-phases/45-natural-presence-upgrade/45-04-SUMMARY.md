---
phase: 45-natural-presence-upgrade
plan: 04
subsystem: settings-ui-i18n-docs
tags: [settings-ui, i18n, locales, xenopersona, factsheet, docs, agents-md]
requires:
  - phase: 45-01
    provides: chat_presence schema/fields, SetMediaLabel, and applyPresence* helpers
  - phase: 45-02
    provides: active-floor (ActiveFloor) and vision chime-ins (ChimeMedia) runtime gates
  - phase: 45-03
    provides: mood banter (ChimeMediaDrop), /setritual / /unsetritual, and weekly digest (WeeklyDigest, DigestWeekday, DigestHour)
provides:
  - Full 8-locale Phase 45 UI strings, updated presence_help_msg, and i18n rune/alert guards
  - Private Settings UI wiring for pc (+af), ps (+cm), pe (+md & pp mood bar), pa (-rn/-rg +pi), and pi (Rituals & Digest)
  - Updated xenopersona fact sheet (/setritual, /unsetritual, Rituals & Digest), regenerated docs, and Phase 45 AGENTS.md contracts
affects: [settings, i18n, xenopersona, docs, AGENTS.md]
tech-stack:
  added: []
  patterns:
    - Reused pr private-only sub-page action dispatch with zero changes to len(settingsPages)==31, settingsMainOwnerRows==17, or pr 8/8 layout
    - Kept pe <= 6/8 rows via 1-row quick mood bar (pp) targeting newest media item and compact emoji labels
    - Kept pi <= 6/8 rows by using ✅/❌ state icons on two-column ritual toggles (rn/rh, rg/nh)
key-files:
  created:
    - xenobot/modules/settings_presence_rituals.go
    - xenobot/modules/settings_presence_rituals_test.go
  modified:
    - locales/uk.yml
    - locales/en.yml
    - locales/es.yml
    - locales/fr.yml
    - locales/hi.yml
    - locales/id.yml
    - locales/pt.yml
    - locales/ru.yml
    - xenobot/i18n/settings_locale_test.go
    - xenobot/modules/settings_presence.go
    - xenobot/modules/settings_presence_speaking.go
    - xenobot/modules/settings_presence_media.go
    - xenobot/modules/settings_presence_gestures.go
    - xenobot/modules/settings_phase33_test.go
    - xenobot/modules/settings_presence_test.go
    - xenobot/modules/settings_presence_speaking_test.go
    - xenobot/modules/settings_presence_media_test.go
    - xenobot/modules/settings_presence_gestures_test.go
    - xenobot/utils/xenopersona/factsheet.go
    - docs/src/content/docs/commands/presence/index.md
    - AGENTS.md
key-decisions:
  - "Used {thread} instead of {id} in settings_pi_topic_set to satisfy TestSettingsReusedKeyPlaceholders allowlist."
  - "Used ✅/❌ state icons (settingsStateIcon) on two-column rn/rg toggle buttons on pi so all 8 locales remain <= 20 code points per cell while body lines display full state words."
  - "Excluded dead showsup_digest_header/ritual_need_admin locale keys since showsup_locale_test.go forbids unused showsup_* keys."
metrics:
  completed: "2026-12-08"
plan_head_before: b388048e69455b8cc0ca5880be5f926f10fe89c6
plan_head_after: a7a1985d9e51daf0d62392da14155f1c7f4ff7a6
commits:
  - hash: a5ec47c9222f054540a01c8c962b975cc359b4a8
    message: "feat(45-04): add Phase 45 locale keys, presence_help_msg, and i18n guard limits"
  - hash: 46f9837ae07059399fe4236c67d3cae47c4858d7
    message: "feat(45-04): wire Phase 45 private Settings UI and guard tests"
  - hash: a7a1985d9e51daf0d62392da14155f1c7f4ff7a6
    message: "docs(45-04): sync factsheet, generated docs, and AGENTS.md for Phase 45"
---

# Phase 45 Plan 04: Private Settings UI, 8 Locales, Fact Sheet, Docs, and AGENTS.md Sync

## Summary

Completed Wave 4 of Phase 45 (`FLOW-01`, `CHIME-01`, `BANTR-01`, `RIT-01`, `RIT-02`), exposing all Phase 45 controls in the private Settings UI, shipping translations in all 8 locales, updating `xenopersona/factsheet.go`, regenerating documentation, and syncing `AGENTS.md`.

## Tasks Completed

1. **8 Locales & i18n Guards (`a5ec47c9222f054540a01c8c962b975cc359b4a8`)**
   - Added all Phase 45 `settings_pc_*`, `settings_ps_*`, `settings_pa_*`, `settings_pe_*`, `settings_pi_*`, and button/weekday keys plus updated `presence_help_msg` across `uk`, `en`, `es`, `fr`, `hi`, `id`, `pt`, and `ru`.
   - Updated `settingsLocaleLimits`, `settingsAlertKeys`, and `TestSettingsLabelLengths` in `xenobot/i18n/settings_locale_test.go`.

2. **Private Settings UI & Guard Tests (`46f9837ae07059399fe4236c67d3cae47c4858d7`)**
   - Preserved `len(settingsPages) == 31`, `settingsMainOwnerRows == 17`, `pr` (`8/8` rows), and left `xenobot/modules/copy_settings.go` untouched.
   - `pc` (`settings_presence.go`): added `af` (`Active floor`, `7/8` rows), gated on Owner `Conversations` + `Message log` (`settings_pc_need_owner_conv_log`), updating `settingsPresenceRoomActiveCount` and `settingsPresenceCountActive`.
   - `ps` (`settings_presence_speaking.go`): added `cm` (`Chime on images`, `7/8` rows `[1,1,1,1,2,2,2]`), gated on `settingsPresenceSpeakingUnlocked`.
   - `pe` (`settings_presence_media.go`): added `md` (`Chime media drops`, gated on Owner `Conversations`) and 1-row quick mood bar `pp` (`😂 ❤️ 🔥 👏 😭 ➖` targeting `items[len(items)-1].ID`) calling `presence.SetMediaLabel`, keeping `pe <= 6/8` rows and `<= 64 B` callbacks.
   - `pa` (`settings_presence_gestures.go`): moved `rn`/`rg` to `pi`, added `settings_pa_rituals_line` and `🕯 Rituals & Digest →` (`7/8` rows `[1,1,1,1,1,1,2]`).
   - `pi` (`settings_presence_rituals.go`): added Rituals & Digest sub-page (`rn`, `rh` `5..12`, `rg`, `nh` `18..23`, `wd`, `wy` `0..6`, `wh` `{9,12,18,20,21}`, conditional `po` topic unlink, `5` default / `6` linked rows).
   - Updated `settings_phase33_test.go`, `settings_presence_test.go`, `settings_presence_speaking_test.go`, `settings_presence_media_test.go`, `settings_presence_gestures_test.go`, and added `settings_presence_rituals_test.go` with single-line `func TestXxx(t *testing.T)` signatures and zero `t.Skip`.

3. **Fact Sheet, Docs & `AGENTS.md` Sync (`a7a1985d9e51daf0d62392da14155f1c7f4ff7a6`)**
   - Updated `xenobot/utils/xenopersona/factsheet.go` (`Commands`: `/setarchive`, `/unsetarchive`, `/setritual`, `/unsetritual`; `Settings`: added `"Rituals & Digest"`), staying `<= 12,000` tokens in `en` and `uk`.
   - Regenerated `docs/src/content/docs/commands/presence/index.md` via `make generate-docs` and documented Phase 45 contracts in `AGENTS.md`.

## Verification Results

- `make check-translations`: PASS (1076 keys across all 8 locales).
- `make check-docs`: PASS (no drift).
- `make test-shard-check`: PASS (exact test shard list match).
- `go vet -tags testtools ./...`: PASS.
- `CGO_ENABLED=0 go build ./...`: PASS.
- `go test -tags testtools -race -count=1 ./xenobot/i18n ./xenobot/utils/xenopersona`: PASS (`xenobot/i18n` 135.122s, `xenobot/utils/xenopersona` 1.174s).
- `go test -tags testtools -race -count=1 -run '^(TestPhase33Codes|TestPhase37Codes|TestPhase39Codes|TestPhase45RitualsCodes|TestSettingsPresence|TestSettingsSpeaking|TestSettingsMedia|TestSettingsGestures|TestSettingsAuthorityGestures|TestSettingsRituals|TestChatFactsheet|TestXenopersonaFactSheet|TestCommandRepliesStayInsideTheHandler)' ./xenobot/modules`: PASS (14.146s).
- `make lint`: `golangci-lint` binary not installed in VM environment (`go vet -tags testtools ./...` ran cleanly).

## Self-Check: PASSED

- All created/modified files exist on disk (`settings_presence_rituals.go`, `settings_presence_rituals_test.go`, `factsheet.go`, `docs/src/content/docs/commands/presence/index.md`, `AGENTS.md`, 8 `locales/*.yml`).
- Commits `a5ec47c`, `46f9837`, `a7a1985` are ancestors of `HEAD` after `b388048e69455b8cc0ca5880be5f926f10fe89c6`.
- `xenobot/modules/copy_settings.go` is untouched.
