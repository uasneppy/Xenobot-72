# Milestones

## v1.3 Interactive Presence (Shipped: 2026-11-27)

**Phases completed:** 5 phases, 34 plans, 91 tasks

**Key accomplishments:**
- Subscribed Telegram `message_reaction` updates, added the append-only `chat_presence` PostgreSQL schema and GORM model, bypassed process-local caching for `chat_presence:<chat>`, and delivered the column-targeted `xenobot/db/presence` repository with SQLite parity.
- Added complete 8-locale UI copy for the private Presence Settings page (`pr`) and Conversations page (`p`) shortcut button, and locked every key into `settingsLocaleLimits` and `TestSettingsLabelLengths` (20-rune Main grid and 40-rune button caps).
- Implemented the group-0 `MessageReactionUpdated` router integrated into `StopChat` with zero new shutdown drains, delivering `👎` Retraction (`REACT-05`) and Redis Lua Emoji Consensus (`REACT-04`) with full Staff/Lockdown/ActorChat safety gates and `-race`-verified integration tests.
- Implemented the private-only `Presence` Settings page (`pr`, Order 91, paired `y|pr` keeping Main at 17 rows), added the `✨ Presence →` shortcut row on Owner-only Conversations page `p` (`<= 8` rows across all 8 locales), verified all permission/Staff Group/locale/callback invariants under `-race`, and documented Phase 31 contracts in `AGENTS.md`.
- Append-only `chat_presence.ai_react_mode` SQL migration with inline CHECK constraint, GORM model column, column-targeted `SetAIReactMode` upsert, and Phase 31 rolling-deploy msgpack normalization in `xenobot/db/presence`
- Stdlib-only leaf reaction prompt builder (`ReactionMaxTokens = 512`, compact `< 3000`-byte `ReactionStatic`, palette-aware `ReactionDynamic`, sanitized `ReactionUser`) and strict `U+FE0F`-normalizing `ParseReactionJSON` parser in `xenobot/utils/chatprompt`
- 8-locale Presence Contextual AI Reactions UI strings (`settings_pr_ai_line`, `settings_pr_ai_locked_note`, `settings_pr_ai_need_owner`, `settings_btn_pr_ai_{off,low,medium}`) validated by `settingsLocaleLimits`, `settingsAlertKeys`, `TestSettingsLabelLengths`, `TestLocaleStyle`, and `make check-translations`
- Same-slot AI reaction Redis keys and `applyPresenceAIReactMode` in `presence.go`, cloned fail-closed `presenceAllowedPalette` in `presence_react_api.go`, and bounded forum-topic-isolated `chatLogRecentThread` in `chat_log.go`
- Dedicated 2-worker/32-cap `chatPresenceQueue` lane under `StopChat`, group 13 mutually exclusive `chatReactWatch` with Owner×Admin double-gating and same-slot Redis Lua throttling, 3-provider `MaxTokens = 512` vision/context reaction worker with 24h Featherless `text_only` fallback, and non-tripping error shedding
- 5-row private Settings page `pr` `[Off | Low | Medium]` Contextual AI Reactions selector with fresh `chatconv.GetFresh` Owner×Admin double-gating, 8-locale/64-byte/authorization `-race` test suite, `AGENTS.md` Phase 32 invariants, and green end-to-end build/translations/docs/lint/test verification gate
- Append-only migration, `models.Reactions` option columns, typed `Rule` cache with `ChancePct == 0 -> 100` normalization, chat-scoped `SetReactionOptionsByID`, and `reaction_rules:` `skipLocal` registration for `COMM-01`
- Append-only SQL migration, GORM models without boolean default tags, durable `(chat_id, message_id)` Highlights Archive deduplication (`TryClaimArchived`), rolling-deploy cache normalization, and transactional backup helpers (`ReplacePortableTx`/`ClearTx`) in `xenobot/db/presence`.
- Added all 47 Phase 33 translation keys (Reactions Options, Cat Stickers, Highlights Archive commands/UI, Presence help, and Backup Presence) across all 8 locales with enforced rune ceilings and plain-text alert guards.
- Unicode word-boundary, caption, chance, and Redis-cooled static reactions with zero-AI cat-sticker micro-triggers (`COMM-01`, `COMM-02`), group `8 -> 13` handoff via `presenceStaticReactedKey`, and Settings page `x` per-rule options UI (`xo`/`xr`/`xs`)
- 21st exportable backup module `BackupModulePresence` (`"presence"`) with archive target stripping (`ArchiveChannelSkipped`), `reactions` Phase 33 option round-trip and legacy `ChancePct == 0 -> 100` normalization, and dual-key cache invalidation
- Extended Presence settings page `pr` (`xenobot/modules/settings_presence.go`) with the Cat Stickers toggle (`cs`) and the Highlights Archive sub-page (`ph`/`pu` + `ae`, `ah`, `ap`, `ad`) as `settingsPageAction` entries on `pr`, keeping `len(settingsPages) == 31`, `settingsMainOwnerRows == 17`, `<= 8` rows, and `<= 64`-byte callbacks across all 8 locales.
- Wired `ArchiveChannelSkipped` and the 21-module (`0x1fffff`) backup mask across `backup.go`, `settings_backup.go`, and Phase 30/Backup test suites, synced Presence command docs and `AGENTS.md`, and passed the complete Phase 33 build, translation, docs, lint, and `-race` verification gate with `copy_settings.go` and `reactions_legacy_request_test.go` untouched.
- Extended `chat_presence` schema, GORM model, `skipLocal`-cached repository setters, and `BackupModulePresence` export/import parity for `ambient_context`, `vocative_enabled`, and `pm_brief_react`
- Pure leaf `UserWithAmbient` prompt builder with `UserWithFiles` delegation (`CHAT-02`) and zero-regexp Unicode `ParseVocativePrefix` parser across EN/UK/RU (`CHAT-03`)
- Added all Phase 34 Room & Catch-Up (`pc`), Owner-lock alert, reply-free `/unrollshort`/`/unrolllong`, and PM brief strings across all 8 locales with full ceiling, alert, style, and help-page test coverage.
- Added `msg.Date` creation timestamps (`at`), edit-time timestamp preservation, and strict topic-isolated Redis query helpers (`chatLogEntryAt`, `chatLogRecent`, `chatLogSinceUser`, `chatLogSinceTime`) to `xenobot/modules/chat_log.go`.
- Wired Owner×Admin double-gated, topic-isolated, deduplicated ambient room context (`CHAT-02`) and opt-in vocative name-addressing mutually exclusive with AI reactions (`CHAT-03`) into Conversations
- Implemented reply-free `/unrollshort` and `/unrolllong` catch-up modes (`<N|me|duration> [pm]`) in `chat_brief.go` and wired silent `✍` react-to-brief PM delivery from `presence_reactions.go` under `StopChat` with zero new shutdown drains.
- Added `applyPresenceAmbientContext`, `applyPresenceVocativeEnabled`, and `applyPresencePMBriefReact` to `presence.go` and exposed `ax`, `ve`, and `pb` on a 4-row `Room & Catch-Up` sub-page (`a=pc`) under Presence (`pr`, 8 rows), with Owner×Admin double-gating, 8-locale UI fit, and fail-closed Staff Group protection.
- Registered `TestChatPresenceRoomMigrationDefaults` in `Makefile`, synced generated docs (`chat` and `presence`), documented all Phase 34 invariants in `AGENTS.md`, confirmed `copy_settings.go` untouched, and passed the full build, translation, docs, Go 1.26 lint, shard-check, and `-race` test gate (`CHAT-01..05`).
- Added `referendum_enabled` and `inspect_enabled` on `chat_presence` across SQL migration, GORM model, `skipLocal`-cached repository writers, and `BackupModulePresence` export/import.
- Stdlib-only leaf prompt builders and strict Telegram-bounded JSON parsers for `/referendum` (`ReferendumMaxTokens=768`), `/inspect` (`InspectMaxTokens=512` with `U+FE0F` strip and lookalike rejection), and tied-poll Facility Tie-Breakers
- Phase 35 Settings `pc` toy controls, `/referendum`, tie-breaker, `/inspect`, and `chat_help_msg` translations across all 8 repository locales with strict rune-ceiling, button-width, HTML-balance, and placeholder-parity tests
- Added `presence.go` operational toy Redis key builders and `applyPresenceReferendumEnabled`/`applyPresenceInspectEnabled` writers, and exposed `rf` and `in` on private Settings sub-page `pc` (`6` rows `<= 8`, `pr` `8` rows, `31` pages, `17` Main rows) with Owner×Admin double-gating across all 8 locales.
- Implemented `/referendum` AI-drafted native polls (`TOYS-01`), the shared `StopChat` toy worker lane with `"toy:b"` hourly budgets, and the group-`0` `handlers.NewPoll` once-only Facility Tie-Breaker (`TOYS-02`).
- Implemented `/inspect` (`TOYS-03`) on the shared `StopChat` toy lane with reply-target extraction, photo/sticker/image-doc vision + Featherless `text_only` fallback, `AllowSendingWithoutReply: false` HTML Facility Inspection verdicts, and `presenceSetReaction(..., "inspect")` `bot_react` stamping supporting `👎` retraction.
- Synced generated command docs with `/referendum` and `/inspect`, added `TestChatPresenceToysMigrationDefaults` to `Makefile`, documented all Phase 35 invariants in `AGENTS.md`, and passed the full build, translation, docs, lint, shard-check, and `-race` test gate with `copy_settings.go` untouched.

---

## v1.4 A Real Member (Shipped: 2026-12-02, releases v3.2.0–v3.5.1)

**Phases completed:** 4 phases (36–39; Phases 36–37 shipped outside GSD, Phases 38–39 via GSD)

**Key accomplishments:**
- Per-member memory notes (up to 12 short notes per member per group, `/forgetme`, owner Memories switch).
- Budgeted chime-ins, unanswered-question rescue, per-group tone, admin character card, and persona-safe voice matching.
- Group lore notebook (`chat_group_lore`), lore callbacks in replies/chime-ins, durable next-day dated follow-ups (`chat_followups`), retention hooks, and private `pm` Settings sub-page.
- Reaction-commands (`🤓` translate, `🫡` remind me, `🏆` highlight), sticker/GIF answer-in-kind banter, and morning/night timezone rituals.

---

## v1.5 AI Guardrails, Anti-Hallucination & Authority Control (Shipped: 2026-12-06, release v3.7.0)

**Phases completed:** 4 phases (40–43)

**Key accomplishments:**
- Pure leaf `xenobot/utils/lexguard` normalizer and 12-category forbidden lexicon matcher with Scunthorpe allowlist.
- System-prompt lexical rules, 3-scope anti-hallucination, code-owned Xenobot-72 capability fact sheet, and write/read storage hygiene across memory, lore, follow-ups, and presence.
- Shared post-generation output guard (`chat_guard.go`) across every outbound AI lane with 1 silent retry then silent drop and zero breaker pollution.
- Two-level LLM authority & access control (`audience` 0..3 and `trust_level` 0..1) enforced live across all AI entrypoints, `[TRUSTED]`/`[UNTRUSTED]` turn framing, and owner-only private Settings sub-page.
