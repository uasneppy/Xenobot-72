# Milestones

## v1.6 Community Companion (Shipped: 2026-12-08)

**Phases completed:** 4 phases, 17 plans, 39 tasks

**Delivered:** A continuous, transparent community companion: topic-isolated memory and quote continuity, opt-in active-floor and vision-aware presence, mood-aware banter, configurable rituals and a Weekly Facility Digest, member-visible `/memories` and opt-in room-life memory, a dynamic `/features` card, opt-in birthdays, round member-count milestones and welcome-backs, with every new per-group row erased on leave, `/forgetme`, switch-off and Backup reset.

**Stats:** 16/16 requirements satisfied (audit `tech_debt`, integration 7/7, flows 5/5); 167 non-planning files changed, about 22,200 lines added and 930 removed over 144 commits (2026-12-07 to 2026-12-08); zero new Go dependencies, handler groups or shutdown drains.

**Known verification overrides:** 9 newly acknowledged, 1 carried forward (closeout type `override_closeout`). Live Telegram checks of Phases 44, 46 and 47 were deferred by the owner; Phases 44 and 46 verification reports read `stale` because later phases changed the files they cover. See STATE.md `Deferred Items` and each phase's `*-UAT.md`.

**Key accomplishments:**
- Topic-isolated rolling Redis history (`:h:<threadID>` + `:ht`), atomic companion turn recording across all 6 producers, and `lexguard`-gated reply-to-bot continuity with in-window deduplication
- Compact EN (366 runes) and UK (370 runes) empathy warmth gear-shift within the `<12k`-token budget, 24h + 30-message small-group lore gate fallback (`:lore:last`) with multi-surface `chatLoreWipe`, and full Phase 44 `AGENTS.md` parity
- 60s `(chatID, threadID)` active-floor continuation with `[SILENCE]` escape and vision-aware photo/sticker/GIF chime-ins with Featherless text-only fallback, all bounded under `StopChat`.
- Canonical 5-mood banter with `[[MEDIA:<mood>]]` chime-in drops, configurable lore/topic/thread rituals with `/setritual` & `/unsetritual`, and a privacy-gated Weekly Facility Digest under `StopChat`.
- Opt-in `room_memory_enabled` switch with Redis/PostgreSQL/backup parity, a `(user_id, chat_id)` notes index with user-scoped `ListByUser` and row-locked `DeleteNoteByHash`, and MEM-01: chime-ins now see the triggering speaker's own lexguard-clean notes under the owner's Memories switch, failing closed on `/forgetme`.
- `/memories` lets a member see and prune the notes the bot keeps about them, only in their own private chat and only for groups a live `getChatMember` proves they are still in, with hash-addressed single-note delete buttons and a forget-marker-protected two-tap Clear all.
- Posted chime-ins and, behind the admins' opt-in `rm` switch plus the owner's Conversations, Message log and Memories switches, ambient room messages feed the existing member-memory writer lane with their own cooldowns, hourly budget family, fresh-switch re-checks and forget-marker undo, with the `rm` toggle on the Remembers page and `/memories` plus the new capture sources named in `chat_help_msg` in all 8 languages.
- Append-only migration 20261209120000, four rolling-deploy-safe chat_presence settings and three fresh-read repositories (birthdays, milestones, member activity) whose claims each have exactly one winner under eight concurrent PostgreSQL callers.
- Birthdays, Milestones and Welcome-backs now own and erase their rows (switch off, seen leave, /forgetme, Backup reset and import) before any feature writes to them, and their settings travel in BackupModulePresence while no personal or runtime row ever does.
- A cached, 2 s bounded, 15 s per-group cooled-down `/features` that lists in the group's language only the companion features that are on there, with neutral Staff Group, private and error answers and no archive target ever shown.
- `/birthday` lets a member keep only the month and day of an unambiguous date in one group and remove it with their own `bdy|v1` button at any time, with a parser that refuses `03/04` and `31 April` and reads month names in English and the group's language.
- One consolidated, deterministic, quiet birthday greeting per group per local day at the group's waking hour, run inside the existing Shows Up loop and ritual lane under StopChat, behind a Redis day claim, a per-member PostgreSQL year claim and live membership, Staff Group, lockdown and forget checks, with no provider.
- Round member-count milestones and returning-regular welcome-backs as deterministic, zero-AI, 8-locale quiet posts on the existing ritual lane, with a 6 h write throttle, a 60 s count throttle and every post claimed exactly once.
- One private sub-page `cb` off Room & catch-up with the Birthdays switch and greeting hour, Milestones and Welcome-backs, a plain statement of what is stored, full 8-locale and length parity, and the fact sheet entry, with the page, row and owner-row counts the grid tests pin unchanged.
- TestPhase47EndToEnd proves birthdays, milestones, welcome-backs and /features through the real dispatcher, /forgetme and /stats reflect the new data in every language, and AGENTS.md carries every Phase 47 rule with every closing gate green.

---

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
