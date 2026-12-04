# Phase 42: Post-Generation Output Guard & Breaker-Safe Retry Pipeline - Context

**Gathered:** 2026-12-04
**Status:** Ready for planning (`workflow.skip_discuss: true`; populated from owner-locked milestone decisions)

<domain>
## Phase Boundary

Guarantee that no lexically violating AI output reaches Telegram from ANY outbound AI lane. A shared runtime guard (`xenobot/modules/chat_guard.go`) checks final parsed output via `xenobot/utils/lexguard` before Telegram delivery; on a first violation it performs at most 1 silent retry with a strict reminder appended only to the user turn (coordinated cleanly with `chatWithLanguageRetry` inside remaining job deadline and `StopChat` `root.Err()`), and on repeat violation it silently drops the output with zero Telegram message, zero preachy refusal text, zero circuit-breaker pollution, clean worker/budget/latch state, and zero PII in logs.

Requirements in scope: `GUARD-01`, `GUARD-02`, `GUARD-03`.
Depends on Phase 40 (`xenobot/utils/lexguard`) and Phase 41 (`TranslateStatic` and `chatBriefInstruction` alignment).

Out of scope for Phase 42:
- Two-level LLM authority (`audience` / `trust_level`), live member gate, `[TRUSTED]`/`[UNTRUSTED]` turn framing, and Settings UI (Phase 43: `AUTH-01..05`).
- New `main.go` shutdown drains or extra goroutine pools (stay strictly inside existing `StopChat` budgets and `stop_grace_period: 75s`).
</domain>

<decisions>
## Implementation Decisions

### Shared Outbound Output Guard Coverage (`GUARD-01`)
- **D-01 (Complete Outbound Lane Coverage):** Create shared runtime guard `xenobot/modules/chat_guard.go` using `xenobot/utils/lexguard` (`Check` / `CheckAny`) and wire it into EVERY outbound AI delivery lane before Telegram delivery:
  1. `chat_run.go` (main `/ask`, `/xeno`, `@mention`, reply, vocative replies)
  2. `chat_chime.go` (proactive group chime-ins)
  3. `chat_brief.go` (`/unrollshort`, `/unrolllong`, `/judge`)
  4. `chat_polls.go` (`/referendum` question + ALL poll options AND tie-breaker reply)
  5. `chat_inspect.go` (`/inspect` image commentary)
  6. `chat_followup_worker.go` (proactive follow-up messages)
  7. `showsup_ritual.go` (morning/night group rituals)
  8. `showsup_translate.go` (`🤓` translation replies)

### Single Silent Retry & Silent Drop (`GUARD-02`)
- **D-02 (At Most 1 Silent Retry on User Turn, Then Silent Drop):**
  - On a first lexical violation of parsed final output, `chat_guard` performs at most 1 silent retry by appending a strict, compact lexical reminder ONLY to the user turn (`req.User`) — NEVER mutating `req.Static` (preserves Anthropic `ephemeral`, Gemini 4 implicit, and Featherless KV prefix caching!).
  - Coordinate cleanly with `chatWithLanguageRetry` (where applicable) so total retries stay bounded, respect the remaining job `ctx` deadline, and abort immediately if `StopChat` / `root.Err()` cancels the context.
  - On a repeat lexical violation (or if retry cannot run due to cancelled/expired context), silently drop the output: send NO Telegram message, send NO preachy refusal or fallback text, and do NOT record a conversation turn as delivered.

### Breaker Isolation, State Cleanliness & Zero-PII Telemetry (`GUARD-03`)
- **D-03 (Zero Breaker Pollution):** Lexical guard triggers and silent drops are content-policy rejections, NOT provider outages — they MUST NEVER call `chatRecordFailure` and MUST NEVER trip `chatBreakers`.
- **D-04 (Clean Worker/Budget/Latch State & Zero New Drains):**
  - Follow-up worker: a silent drop completes/drops the claimed `chat_followups` row cleanly (`followupDrop` / `followupComplete`) so it never loops infinitely; does not leave dangling claims.
  - Rituals (`showsup_ritual.go`): a silent drop leaves ritual budget/state clean without infinite retry loops.
  - Translate (`showsup_translate.go`): a silent drop leaves the 24h translate-latch / dedup state clean so reacting again does not spin or corrupt state.
  - Zero new shutdown drains in `main.go` or `StopChat`.
- **D-05 (Zero-PII Observability & CI Discipline):**
  - Emit only zero-PII counters/logs (`lane`, `chat_id`, `category`, `tier`, `outcome` = retry/drop — NEVER log generated AI text, user prompts, or matched substrings).
  - Keep `CGO_ENABLED=0 go build ./...`, `gofmt`, `go vet -tags testtools ./...`, `golangci-lint` (`godox`, `gocyclo`, `dupl`, `staticcheck`), `make test-shard-check`, and `-race` tests green.

### the agent's Discretion
- Exact helper signatures in `xenobot/modules/chat_guard.go` (e.g., generic `chatRunGuarded` / `chatGuardCheck` + retry wrapper that works cleanly with both single-string lanes and multi-field structured outputs like referendum question+options and chime JSON `say`).
- Exact atomic counter names for tests/metrics (following existing `chat*Count` `atomic.Int64` patterns in `xenobot/modules`).
- Wave structure and plan count (sequential waves on main working tree, `use_worktrees: false`).
</decisions>

<canonical_refs>
## Canonical References

- `.planning/REQUIREMENTS.md` — `GUARD-01`, `GUARD-02`, `GUARD-03`
- `.planning/ROADMAP.md` — Phase 42 goal and success criteria
- `.planning/research/SUMMARY.md` & `.planning/research/ARCHITECTURE.md` — Milestone v1.5 post-generation guard & breaker isolation architecture
- `xenobot/utils/lexguard/guard.go` — `lexguard.Check`, `lexguard.CheckAny`, `Result{Blocked, Category, Tier}`
- `xenobot/modules/chat_run.go`, `chat_chime.go`, `chat_brief.go`, `chat_polls.go`, `chat_inspect.go`, `chat_followup_worker.go`, `showsup_ritual.go`, `showsup_translate.go`
</canonical_refs>

<deferred>
## Deferred Ideas

- Level 1 Access Gate + Level 2 Directive Trust + Private Settings UI → Phase 43 (`AUTH-01..05`).
</deferred>

---
*Phase: 42-post-generation-output-guard-breaker-safe-retry-pipeline*
*Context gathered: 2026-12-04*
