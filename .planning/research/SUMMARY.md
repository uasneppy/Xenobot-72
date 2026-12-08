# Project Research Summary — Milestone v1.6 Community Companion

**Project:** Xenobot-72
**Domain:** Telegram Group-Management & Community Companion Bot (Go 1.26.0, gotgbot v2, PostgreSQL/GORM, Redis, SQLite tests)
**Researched:** 2026-12-07
**Confidence:** HIGH (all schema, settings, locale, callback, token, and shutdown bounds verified directly against the live codebase through Phase 43 / v3.7.0)

---

## Executive Summary

Milestone **v1.6 Community Companion** transforms Xenobot-72 from an episodic reactive responder into a coherent, perceptive community companion across four pillars: (1) closing reply-to-bot, forum-topic, warmth, and small-group lore continuity gaps; (2) upgrading presence with opt-in active-floor windows, vision-aware meme/photo chime-ins, mood-matched sticker/GIF banter, and configurable lore-aware rituals plus an optional Weekly Facility Digest; (3) letting chime-ins use member notes, delivering private self-inspection and pruning via `/memories`, and adding opt-in room-life capture; and (4) exposing enabled features via `/features` alongside zero-AI opt-in member birthdays (`/birthday`) and community milestones (round member counts and returning-regular welcome-backs).

The recommended approach extends existing architectural lanes with **zero new external dependencies, zero new `main.go` shutdown drains, zero new handler groups, and zero new top-level settings pages**. All async companion tasks, media downloads, digest runs, birthday ticks, and milestone checks execute inside `StopChat` (`chatJobs` / `chatDraining` / `chatContext()`) and `StartShowsUpWorker`, preserving the `70 s` worst-case webhook shutdown inside `stop_grace_period: 75s`. Every new UI control nests inside existing sub-pages off `pr` (`settingsPagePresence`) using collision-free `callbackcodec` keys, leaving `pr` (`8/8` rows), `settingsPages` (`31`), `settingsMainOwnerRows` (`17`), and `copy_settings.go` completely untouched.

The principal risks are operational and contract-driven rather than algorithmic: (a) blowing tight static budgets (`uk` `persona_uk.md` has only `~1,895` runes / `~474` tokens left under `12,000` tokens; `pt.yml` `chat_help_msg` has only `17` UTF-16 units left under `3,996`), (b) callback/msgpack collisions during rolling deploys or against `settings_staff.go`, (c) `GetChatMember` 429 storms or human-reply hijacking in Active Floor, (d) bypassing `chatGuardEnforce` / `lexguard` / Phase 43 `audience` & `trust_level` gates on new AI paths, and (e) incomplete leave/`/forgetme` scrubbing or Backup leaks for personal tables. All five are eliminated upfront by the reconciled contracts below and phased implementation order (Phases 44–47).

---

## Key Findings & Reconciled Decisions

### Recommended Stack & Runtime Baseline
No new Go modules or external services are required (`go.mod` stays unchanged):
- **Core Stack:** Go `1.26.0`, `gotgbot/v2`, GORM (`PostgreSQL` in production / `test-postgres-integrity`; SQLite in unit shards), Redis with `{<chatID>}` cluster hash tags.
- **Safety & Guardrails:** Existing `xenobot/utils/lexguard`, `xenobot/modules/chat_guard.go` (`chatGuardEnforce`: 1 silent retry if `>= 12s` left, silent drop on 2nd fail, zero `chatRecordFailure`), `xenobot/utils/xenopersona/factsheet.go`, and Phase 43 `audience`/`trust_level` checks.
- **Scheduling & Shutdown:** Existing `StartShowsUpWorker` (`xenobot/modules/showsup_worker.go`) and `chatRitualQueue` / `chatChimeQueue` / `chatMemoryQueue` under `StopChat` (`xenobot/modules/chat_run.go`).

### Expected Features

**Must-Have (Milestone v1.6 Scope):**
- **Continuity & Persona Polish:** Reply-to-bot context reconstruction across follow-ups, rituals, banter, `/referendum`, tie-breakers, `/inspect`, translations, and >2h/>12-turn bot replies; `(chatID, threadID)` topic-isolated rolling history; concise EN/UK empathy/warmth gear-shift; 24h + `>= 30`-message small-group lore fallback.
- **Natural Presence Upgrade:** Opt-in `45–60s` active-floor window with `[SILENCE]` escape; opt-in vision photo/meme/caption chime-ins; mood-tagged sticker/GIF banter + optional chime-in media drop; configurable-hour & topic-bound rituals (`/setritual` / `/unsetritual`) + optional Weekly Facility Digest.
- **Memory & Transparency:** Chime-in access to triggering member's notes; PM-delivered `/memories` inspector with single-note hash-CAS pruning and per-group wipe; opt-in room-life capture via chime-ins and `rm` switch.
- **Discoverability & Milestones:** Dynamic group `/features` directory card; opt-in `/birthday` (`MM-DD` only, zero birth year); round member-count milestones and returning-regular welcome-backs.

**Deferred / Out of Scope (Unchanged):**
- v1.4 *Bigger Bets* (voice TTS replies, group mini-games, AI-written welcomes).
- Cross-group memory, cross-group birthdays, global `user_id`-only activity tracking, or exporting PII/runtime tables in Backup or Copy Settings.
- Per-group custom allowed/blocked vocabulary overrides weakening `lexguard`.

### Reconciled Architecture, Schema, Callback & Locale Contracts

Synthesizing `ARCHITECTURE.md`, `FEATURES.md`, and `PITFALLS.md` resolves all minor cross-document discrepancies:

1. **Verified 8 Locales (`FEATURES.md` authoritative):**
   - Exact shipped locales enforced by `TestLocalesAreTheEight`: **`uk`, `en`, `es`, `fr`, `hi`, `id`, `pt`, `ru`** *(corrects `PITFALLS.md`'s erroneous mention of `de`/`pl`)*.

2. **Verified `pr`-Untouched Sub-Page Layout & Collision-Free Callback Codes:**
   - Keep `len(settingsPages) == 31`, `settingsMainOwnerRows == 17`, and `pr` (`8/8` rows, `kb[1]` assertion in `settings_presence_test.go:319`) **100% unchanged**.
   - **Critical Collision Resolved (`pg` → `cb`):** `FEATURES.md` suggested action code `pg` for the Community & Birthdays sub-page, **but `settingsStaffActPage = "pg"` is already globally registered in `settingsActions` (`xenobot/modules/settings_staff.go:35,53`)**, which would panic at `init()` in `registerSettingsPage`. Keep the exact `pc -> Community & Birthdays` sub-page layout slot (Row 7 of `pc`, pushing `pc` to `8/8`), but assign verified collision-free action code **`cb`** (`settingsActPresenceCommunity = "cb"`).
   - **Reconciled `prPage.Actions` (`a=`):** `pi` (Rituals & Digest, linked from `pa` replacing `rn`/`rg` rows so `pa` shrinks from `8/8` to `7/8`), `po` (Unlink ritual topic on `pi`), `pp` (1-row quick mood-tag setter on `pe`, `Fields: ["k","v"]`), `cb` (Community & Birthdays sub-page, linked from `pc`).
   - **Reconciled `prPage.Controls` (`t=` on `p=pr`, per-page scoped):** `af` (active floor, `pc`), `cm` (vision photo chime-ins, `ps`), `md` (chime media drop, `pe`), `rn`/`rg` (moved from `pa` onto `pi`), `rh` (`5..12` morning hour, `pi`), `nh` (`18..23` night hour, `pi`), `wd` (weekly digest toggle, `pi`), `wy` (`0..6` digest weekday, `pi`), `wh` (`9,12,18,20,21` digest hour, `pi`), `rm` (room-life notes toggle, `pm`), `bd` (birthdays toggle, `cb`), `bh` (`6..12` birthday hour, `cb`), `ms` (member milestones toggle, `cb`), `wb` (welcome-back toggle, `cb`).
   - **Dedicated PM/Command Namespaces (`<= 64` bytes):** `mem|v1` (`?start=mem_<chatID>`) for `/memories` (max `~45B`) and `bdy|v1` for `/birthday` remove button (`34B`).

3. **Mood Tags on `ChatPresenceMedia.Label` (`FEATURES.md` wins over `ARCHITECTURE.md`):**
   - Reuse existing `ChatPresenceMedia.Label` (`VARCHAR(16)`, `size:16`) instead of adding a new `mood` column on `chat_presence_media`. Stickers auto-tag from `msg.Sticker.Emoji`; GIFs accept optional upload caption emoji or 1-tap `a=pp` mood bar (`[😂] [❤️] [🔥] [👏] [😭] [➖]`); `showsup_banter.go` matches mood clusters with graceful same-kind fallback; all labels pass `lexguard` write+read checks.

4. **Forum Topic-Isolated Rolling History & Cluster-Safe Wipe:**
   - Keep `threadID <= 0` on `xenobot:chat:{<chatID>}:h` (preserving all existing tests and rolling deploys).
   - Store `threadID > 0` on `xenobot:chat:{<chatID>}:h:<threadID>`.
   - Track active topic IDs in Redis Set `xenobot:chat:{<chatID>}:ht` (`3h` TTL) so `chatWipeMemory` deletes `:h`, `:mine`, `:ht`, and all `:h:<tid>` keys atomically in one `{<chatID>}` slot pipeline.

5. **Reconciled `presence.Settings` Msgpack Tags, Rolling-Deploy Safety & Backup Boundary:**
   - Existing `presence.Settings` (`xenobot/db/presence/repository.go`) already claims `cm` (`ChimeMode`), `am` (`ArchiveEmojiMode`), `rt` (`ReactTextFreq`), etc. Reconciled collision-free `msgpack` tags for v1.6:
     `af` (`ActiveFloor`), `rcm` (`ChimeMedia`), `cmd` (`ChimeMediaDrop`), `rmh` (`RitualMorningHour`), `rnh` (`RitualNightHour`), `rtid` (`RitualThreadID`), `wd` (`WeeklyDigest`), `wy` (`DigestWeekday`), `wh` (`DigestHour`), `rm` (`RoomMemoryEnabled`), `bd` (`BirthdaysEnabled`), `bh` (`BirthdayHour`), `ms` (`MilestonesEnabled`), `wb` (`WelcomeBackEnabled`).
   - **Zero-value / rolling-deploy rule:** `normalizeSettings` maps `0` in `rmh`, `rnh`, `wh`, `bh` (from pre-v1.6 cached msgpack blobs) to canonical non-zero defaults (`9`, `22`, `20`, `9`); `wy=0` naturally means Sunday; all booleans default `false`. Zero `gorm:"default:..."` tags in Go structs; use SQLite-compatible `length()` in GORM `check:` tags.
   - **Backup & Copy Settings:** `copy_settings.go` stays **untouched**. `BackupModulePresence` adds portable booleans/scalars with `,omitempty` so defaults export byte-identically. `RitualThreadID` mirrors `ArchiveThreadID` (omitted on export, `0` on import).
   - **Strict Privacy Tables (Never Exported/Imported/Copied):** `chat_member_birthdays` (`(chat_id, user_id)` PK, `MM-DD` only, zero birth year), `chat_milestones` (`chat_id` PK high-water mark), and `chat_member_activity` (`(chat_id, user_id)` PK, Redis `:act:seen`-throttled). All member rows delete immediately in `chatForgetMemberAt` (leave, kick/ban, `/forgetme`, PM `/memories` Clear All), on feature switch-off, and on Backup `/reset` (`clearPresence`).

6. **Commands, `xenopersona` Token Budget (`<= 12,000`) & Help Text Budget (`<= 3,996` UTF-16):**
   - `chat_help_msg` hosts `/memories` (`pt.yml` currently `3979/3996` — must compact repetitive phrasing across all 8 locales to `<= 3750` UTF-16 units while preserving test substrings `notes`, `follow-ups`, `reminders`, `/forgetme`, `/referendum`, `/inspect`).
   - `presence_help_msg` (`2,580+` UTF-16 headroom) hosts `/features`, `/birthday`, `/setritual`, `/unsetritual`.
   - `xenopersona`: `uk` currently at `46,105` runes (`~11,526` tokens, **`~1,895` runes headroom**). Keep EN/UK empathy gear-shift `<= ~650–800` runes (`~160–200` tokens), move `"memories"` from `FactSheetEntry.Settings` to `Commands` in `factsheet.go` (updating `chat_factsheet_test.go:98`), and keep `len(FactSheetModuleNames()) == 32`.

### Critical Pitfalls & Mitigations

1. **Handler Replies & `StopChat` Drain Guard:** Never call `.Reply` or touch `ReplyParameters` inside `go func()` (`TestCommandRepliesStayInsideTheHandler`); synchronous commands (`/memories`, `/features`, `/birthday`, `/setritual`, `/unsetritual`) reply before returning; background work runs in worker lanes under `StopChat` (`chatJobs` + `chatContext()`).
2. **`getChatMember` 429 Storms in Active Floor:** Gate `(1)` cheap message/sender/forward/command checks → `(2)` cached `ActiveFloor` & `!StaffGroup` → `(3)` Redis `(chatID, threadID)` floor & `!replyToOtherHuman` → **only then** `(4)` `chatAudienceAllows` / `lockdown` / `chatCooldown`.
3. **Unguarded LLM Calls & Breaker Pollution:** Wrap every new generative path (active floor, vision chime-in, lore-aware ritual, Weekly Digest, room-life extractor) in `chatGuardEnforce` + `lexguard` write+read scrub; never call `chatRecordFailure` on guard drops, `[SILENCE]`, or `StopChat` cancellation.
4. **PM `/memories` IDOR & Index Races:** Verify live `GetChatMember` active status per group before listing/pruning; bind `mem|v1` callbacks to `query.From.Id`; delete single notes by content hash inside `membermem.ReplaceIf` (`FOR UPDATE` CAS) rather than raw index; zero PII in logs.
5. **CI Sharding & SQL Parity Traps:** Keep every top-level `func Test...` signature in `xenobot/modules/*_test.go` on one single line (`test_shard.sh`); avoid `t.Skip` outside Postgres tests; keep `xenobot/modules` tests light (`withRealLocales` once per test, worst-case states only); register new models in both `AutoMigrate` harnesses and new Postgres tests in `Makefile` `test-postgres-integrity`.

---

## Implications for Roadmap

Suggested **4-phase structure starting at Phase 44** (continuing from shipped v1.5 Phases 40–43):

### Phase 44: Continuity & Persona Polish
- **Rationale:** Pure Redis, prompt, and `chatWatch` logic with zero SQL migrations and zero settings UI churn — yields immediate daily quality gains and establishes topic-isolated history before Active Floor or Digest build on it.
- **Delivers:** Reply-to-bot continuity across all companion producers (`chatJobOf` + `chatRememberOwn` + `chatRecordBotTurn` + `historyIDs` dedup), topic-isolated `:h:<threadID>` + `:ht` atomic wipe, compact EN/UK empathy gear-shift in `persona.md`/`persona_uk.md` (`<= 12k` tokens), and 24h + `>= 30`-message small-group lore cadence fallback (`:lore:since`).
- **Addresses:** `CONT-01`, `CONT-02`, `CONT-03`, `CONT-04`.
- **Avoids:** Double-prefixing `Xenobot-72:`, awakening stale moderation notices, breaking `chatHistoryKey` rolling deploys, exceeding `12,000` `uk` tokens.
- **Research Flag:** Standard patterns — skip `research-phase`.

### Phase 45: Natural Presence Upgrade
- **Rationale:** Groups Migration 1 (`20261208120000_add_companion_presence_upgrade.sql`) and all Presence sub-page extensions (`af`, `cm`, `pp`/`md`, `pa -> pi`/`po`/`rh`/`nh`/`wd`/`wy`/`wh`) while preserving `pr` (`8/8`) and shipping the full natural-presence behavioral upgrade.
- **Delivers:** Opt-in `45–60s` active-floor window (`pc -> af`) with `[SILENCE]` escape; vision-aware photo/meme/caption chime-ins (`ps -> cm`); mood-tagged `ChatPresenceMedia.Label` + 1-row `pp` mood bar + `md` chime drop on `pe`; consolidated `pi` Rituals & Digest sub-page + `/setritual`/`/unsetritual` topic targeting + lore-aware rituals + optional Weekly Facility Digest inside `StartShowsUpWorker` / `StopChat`.
- **Addresses:** `FLOW-01`, `CHIME-01`, `BANTR-01`, `RIT-01`, `RIT-02`.
- **Avoids:** `getChatMember` 429 storms on unaddressed chatter, `chatGuardEnforce` bypasses on chime/digest/rituals, new `main.go` shutdown drains, msgpack `cm`/`am`/`rt` tag collisions, breaking `pr` `kb[1]`.
- **Research Flag:** Light targeted check on `showsup_ritual.go` & Featherless vision fallback during planning (`plan-phase` inline codebase verification sufficient).

### Phase 46: Deeper Memory, Recognition & Transparency
- **Rationale:** Builds on Phase 44's continuity and Phase 45's vision chime-ins to deepen member recognition safely, unlocks `/memories` self-service before introducing ambient room-life memory capture, and resolves the tight `17`-unit `pt.yml` `chat_help_msg` bottleneck alongside `factsheet.go` sync.
- **Delivers:** Migration 2 (`20261209120000_add_room_memory_and_user_index.sql`: `chat_presence.room_memory_enabled` + `idx_chat_member_memories_user`); chime-in reads of triggering member's notes; PM `/memories` inspector (`?start=mem_<chatID>`, `mem|v1` hash-CAS pruning, live `GetChatMember` verification, `chat_help_msg` compaction `<= 3,996` UTF-16); chime-in memory capture + opt-in room-life capture (`pm -> rm`, tight cooldowns, full `/forgetme` & leave cleanup).
- **Addresses:** `MEM-01`, `MEM-02`, `MEM-03`.
- **Avoids:** `chat_factsheet_test.go:98` failure on `/memories`, IDOR or cross-group note leaks after leave, concurrent `ReplaceIf` index race, `pt.yml` `3996`-unit overflow, async `.Reply` guard violations.
- **Research Flag:** Standard patterns — skip `research-phase`.

### Phase 47: Feature Discoverability, Birthdays, Community Milestones & Full Parity
- **Rationale:** Completes the milestone once every companion feature exists so `/features` reflects the final surface accurately; introduces the zero-AI community tables (`chat_member_birthdays`, `chat_milestones`, `chat_member_activity`), runs full 8-locale / Backup / `factsheet.go` / `AGENTS.md` / generated docs verification across all v1.6 work.
- **Delivers:** Migration 3 (`20261210120000_add_birthdays_and_milestones.sql`); dynamic `/features` card; `pc -> cb` Community & Birthdays sub-page (`bd`, `bh`, `ms`, `wb`); `/birthday` MM-DD command + hourly waking-hour celebration in `StartShowsUpWorker`; round member-count milestones + Redis-throttled returning-regular welcome-backs; strict `chatForgetMemberAt` & `clearPresence` scrubbing; full `BackupModulePresence` parity (`copy_settings.go` untouched), 8-locale & `make check-docs` / `test-postgres-integrity` verification, `AGENTS.md` update.
- **Addresses:** `DISC-01`, `MIL-01`, `MIL-02`, `MIL-03`.
- **Avoids:** `pg` callback panic against `settings_staff.go`, storing birth years or cross-group birthday/activity leakage, milestone oscillation spam, `chat_member_activity` Postgres hot-path writes, missing `Makefile` Postgres test registration.
- **Research Flag:** Standard patterns — skip `research-phase`.

---

## Confidence Assessment

| Area | Confidence | Notes |
|---|---|---|
| Stack & Shutdown (`StopChat`) | **HIGH** | Verified directly in `main.go`, `chat_run.go`, `showsup_worker.go`, `AGENTS.md` |
| Features & Settings Grid | **HIGH** | All 31 pages, row counts, 8 locales, and 100+ action/control codes verified against `settings_*.go`; caught `pg` collision in `settings_staff.go` |
| Architecture & Migrations | **HIGH** | All models, msgpack tags, Redis `{<chatID>}` keys, and migrations through `20261207120000` verified in source |
| Pitfalls & CI Gates | **HIGH** | All AST guards, shard regexes, token/UTF-16 checks, and Backup exclusions verified in `*_test.go` |

**Overall Confidence:** **HIGH** — Ready for immediate roadmap creation (`Phase 44`–`Phase 47`).

### Gaps to Validate During Execution
1. **Featherless Vision Model Behavior:** Verify live/fixture `chatProviderSupportsVision` behavior for `chime_media` when a group switches between Claude/Gemini and Featherless text-only vs vision models during Phase 45 planning.
2. **UTF-16 Post-Compaction Margin:** Measure `pt.yml` `chat_help_msg` via `go test -tags testtools -run TestShowsUpHelpTexts ./xenobot/i18n` immediately after tightening prose in Phase 46 to confirm `>= 200` UTF-16 units margin below `3,996`.
3. **PostgreSQL Integrity Suite:** Ensure newly added migrations and `FOR UPDATE` / partial index behavior (`DeleteNoteAt`, `ClaimBirthdayYear`, `ClaimMemberMilestone`, `RecordActivityAndCheckReturn`) run in `make test-postgres-integrity` in CI.

---
*Research synthesized: 2026-12-07*
*Sources: `.planning/research/ARCHITECTURE.md`, `.planning/research/FEATURES.md`, `.planning/research/PITFALLS.md`, live codebase verification*
*Ready for roadmap: yes*
