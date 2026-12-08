# Phase 43: Two-Level LLM Authority, Injection Defense & Private Settings UI - Context

**Gathered:** 2026-12-04
**Status:** Ready for execution (`workflow.skip_discuss: true`; populated from owner-locked milestone decisions)

<domain>
## Phase Boundary

Give group owners explicit two-level authority control over all AI features in private Settings:
1. **Level 1 — Access Control (`audience`):** who is allowed to trigger AI features in the group (`0=All`, `1=Admins+Approved`, `2=AdminsOnly`, `3=OwnerOnly`), enforced live via `lockdownLiveMember` across every AI entrypoint.
2. **Level 2 — Directive Trust (`trust_level`, active in `All` mode):** whose messages are trusted to steer bot behavior/instructions (`0=Admins+Owner` default for rolling-deploy zero-value safety, `1=OwnerOnly`), computed strictly in Go for the current turn, immune to spoofing via `FirstName`, `CharacterCard`, `history`, `memory`, or `lore`, and injected via `[TRUSTED]` / `[UNTRUSTED]` framing in `Dynamic()` so non-trusted members cannot override bot rules, persona, greeting format, or style.
3. **Owner-Only Private Settings Sub-Page & 8-Locale Parity:** dedicated sub-page `settings_chat_authority.go` under `p` (`settings_chat.go`), preserving `settings_chat.go <= 8` rows, `settingsMainOwnerRows == 17`, `<= 64`-byte callbacks, hidden in Staff Groups, leaving `chat_help_msg` untouched (`locales/pt.yml <= 3,996` UTF-16 guard), and complete 8-locale parity (`en`, `es`, `fr`, `hi`, `id`, `pt`, `ru`, `uk`).

Requirements in scope: `AUTH-01`, `AUTH-02`, `AUTH-03`, `AUTH-04`, `AUTH-05`.
Depends on Phase 41 (`chatprompt` turn framing) and Phase 42 (complete post-generation output guard pipeline).
</domain>

<decisions>
## Implementation Decisions

- **D-01 (`AUTH-01`):** Append-only idempotent PostgreSQL migration on `chat_conversations` extending `audience` (`0..3`) and adding `trust_level` (`0..1`); zero GORM `default:` tags on booleans; `skipLocal` `cache.DeleteCache` on `chat_conv:<chat>`; `TestChatConvMsgpackCompat`; strictly excluded from `db/backup` and `copy_settings.go`.
- **D-02 (`AUTH-02`):** Level 1 live Access Gate enforces `lockdownLiveMember` verification (fail-closed on API/Redis error, rejecting `777000` and anonymous `SenderChat` without proof tap, placed after cheap address/command/roll gates) across `/ask`, `/xeno`, `@mention`, reply, vocative, `/unroll*`, `✍`, `/referendum`, `/inspect`, `🤓`, `🫡`, `chatChime`, `chatReact`.
- **D-03 (`AUTH-03`):** Level 2 Directive Trust computes speaker trust strictly in Go for the current turn, strips spoofing markers in `chatprompt.Name()`, and injects `[TRUSTED]` / `[UNTRUSTED]` framing in `Dynamic()` before `CardBlock` without mutating `Static` / `StaticFor`.
- **D-04 (`AUTH-04`):** Owner-only private Settings sub-page `settings_chat_authority.go` under `p` keeping `settings_chat.go <= 8` rows, `settingsMainOwnerRows == 17`, `<= 64`-byte callbacks, hidden fail-closed in Staff Groups, and leaving `chat_help_msg` untouched. **Amended 2026-12-04 (owner, after review WR-07):** not hidden in Staff Groups; a Staff Group gets the same sub-page.
- **D-05 (`AUTH-05`):** Complete 8-locale parity (`en`, `es`, `fr`, `hi`, `id`, `pt`, `ru`, `uk`), passing `make check-translations`, `TestSettingsLabelLengths`, `TestLocaleStyle`, `TestLegacyPhase30Baseline`, `TestShippedProseZeroFalsePositives`, `make test-shard-check`, `go vet -tags testtools`, `CGO_ENABLED=0 go build`, `gofmt`, and `-race` tests.
</decisions>
