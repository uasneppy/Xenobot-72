---
phase: 43-two-level-llm-authority-injection-defense-private-settings-ui
verified: 2026-12-04T21:10:35Z
verified_head: 653ffb2bdf345c10d3c04a26e24d73b297b10f6c
status: human_needed
score: 4/4 success criteria met in code and local tests (1 PostgreSQL-only test not run)
verifier: implementing session (self-verification; no separate gsd-verifier run)
human_verification:
  - "PostgreSQL: TestChatConversationAuthorityMigrationConstraint through make test-postgres-integrity (CI; no PostgreSQL on this machine)"
  - "Owner acceptance WR-03: deploy and rollback order for builds older than migration 20261207120000"
  - "Live Telegram check of the Access & trust page and the gate in a real group"
audit_acknowledged:
  milestone: v1.6
  at: 2026-12-08
  status: human_needed
---

# Phase 43 Verification Report

**Phase goal:** Group owners control in private Settings who may trigger AI features and whose instructions can steer bot behaviour, enforced live at every AI entrypoint and resistant to prompt-injection spoofing across all 8 locales.

**How it was built:** directly from the pause checkpoint (no PLAN or SUMMARY files). Commits `30151650` (schema), `78694cbc` (gate and trust), `6178fea8` (settings page), `284676f1` (review fixes), `653ffb2b` (Staff Groups, owner decision on WR-07).

## Success criteria

| # | Criterion (short) | Result | Evidence |
| --- | --- | --- | --- |
| 1 | Migration, `audience` 0..3, `trust_level` 0..1, fresh cache, msgpack compatibility, out of backups | Met locally; PostgreSQL constraint test not run | `migrations/20261207120000_add_chat_conversation_authority.sql`; `chatconv.SetTrustLevel` through the shared `upsert` (drops `chat_conv:<chat>`, a `skipLocal` prefix); PASS `TestChatConvMsgpackCompat`, `TestChatConversationAuthorityMigrationStatements`, `TestChatConversationsStayOutOfBackup`; SKIP `TestChatConversationAuthorityMigrationConstraint` |
| 2 | Live access gate at every AI entrypoint, failing closed, after cheap filters | Met | `chat_authority.go`; PASS `TestChatAuthorityLiveAccessGate` (all subtests), `TestChatAuthorityBoundsLookups`, `TestFollowupWorkerDefers` |
| 3 | Directive trust computed in Go per turn, spoofing markers stripped, framed in `Dynamic()` | Met | `chatSpeakerTrusted`, `chatprompt.SpeakerTrustLine`, `stripSpoofBrackets`, `defangAuthority`; PASS `TestChatAuthorityDirectiveTrust`, `TestDynamicDefangsForgedAuthority` |
| 4 | Owner-only private sub-page, size limits, shown in Staff Groups too (amended 2026-12-04), `chat_help_msg` untouched, 8 locales | Met | `settings_chat_authority.go`; PASS `TestSettingsChatAuthority*` (with `TestSettingsChatAuthorityStaffGroup`), `TestSettingsMainGrid`, `TestSettingsFwdBlockMainShape`, `TestSettingsLabelLengths`, `TestLocaleStyle`, `TestLegacyPhase30Baseline`; `settingsMainOwnerRows` is 17; no `chat_help_msg` line changed |

## Checks run

| Check | Result |
| --- | --- |
| `TZ=UTC make test` on a snapshot byte-identical to `653ffb2b` (tracked files outside `.planning` and `.claude`) | 83 packages ok; `xenobot/modules` fails on 3 timezone tests only; the target stops there, so the coverage threshold was not evaluated |
| `TestChatClockReadsTheGroup`, `TestApplyTimezone`, `TestSettingsTimezoneTyped` | Also fail on code without this phase's changes: macOS zone files are case-insensitive |
| `CGO_ENABLED=0 go build ./...`, `go vet -tags testtools ./...`, `gofmt` on changed files | Pass |
| `make check-translations`, `make check-docs` | Pass |
| `golangci-lint` (Go 1.26.0 toolchain) on the changed package trees at `284676f1`, and on `xenobot/modules` at `653ffb2b` | 0 issues |
| `main.go`, `xenobot/utils/shutdown`, `copy_settings.go`, `xenobot/db/backup` | Unchanged since `3518eaa8` |

## Where the build differs from the roadmap wording

- The sub-page's action code is `pt`; the checkpoint's `pa` already belongs to the Gestures page.
- Directive trust applies at every audience level, not only in All mode.
- Where everyone may talk, a message costs a live member lookup only for a turn that passed the cooldown, breaker and budgets.
- Each replica remembers a non-administrator answer for 20 s and a failed lookup for 5 s, so a promotion can take 20 s to count. A demotion counts at the next check.
- Where everyone may talk, a failed lookup does not block the reply; the speaker reads as untrusted.
- Bracketed parts of member names are removed from what the model sees.
- The group lore lane is not behind the audience gate (`43-REVIEW-FIX.md`, IN-02).
- The Access & trust page is shown in Staff Groups too, trust choice included (owner decision on WR-07; replaces D-04's hiding).

## Open before the phase is marked complete

1. **WR-03 (owner acceptance).** Stop old replicas before starting new ones. Before a rollback run `UPDATE chat_conversations SET audience = 1 WHERE audience > 1;` and clear `xenobot:cache:chat_conv:*`.
2. **CI.** The PostgreSQL migration test and the coverage threshold need a CI run. CI runs on pull requests and `main`, not on a bare branch push.
3. **Live check.** Open Settings, Conversations, Access & trust as the owner in a real group and try each audience level.
