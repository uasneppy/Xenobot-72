# Requirements: Xenobot-72

**Defined:** 2026-12-07
**Core Value:** My trusted staff can protect every one of my communities from one place. We act on a bad actor across all groups at once, and the bot never lets anyone act in a group where they aren't an admin.

## v1.6 Requirements (Community Companion)

**Milestone Goal:** Make Xenobot-72 feel genuinely like an active member of every opted-in community and a warm, perceptive companion to everyone—closing continuity seams, upgrading presence and media-aware banter, deepening memory transparency and rituals, adding dynamic feature discoverability, and celebrating opt-in member birthdays and community milestones.

**Reconciled Architectural & UX Decisions:**
- **Zero New Shutdown Drains & Handler Groups:** All background tasks, media downloads, digests, birthday checks, milestones, and ambient captures run inside `StopChat` (`chatJobs`/`chatDraining`/`chatContext()`) and `StartShowsUpWorker`, keeping the `70 s` webhook shutdown worst case and `stop_grace_period: 75s` unchanged and using existing handler groups (`0`, `8`, `13`, `14`).
- **Settings Surface & Collision-Free Callbacks:** Preserve `len(settingsPages) == 31`, `settingsMainOwnerRows == 17`, and `pr` (`8/8` rows, `kb[1]`) untouched. Mount all new admin controls inside existing `pr` sub-pages (`pc`, `ps`, `pm`, `pa`->`pi`, `pe`, and `cb` off `pc` — using collision-free action code `cb` rather than `pg`, which is taken by `settings_staff.go`) with `<= 64`-byte callbacks and rolling-deploy-safe `presence.Settings` `msgpack` tags.
- **Media Mood Storage & History Keys:** Reuse `ChatPresenceMedia.Label` (`size:16`) for sticker/GIF mood tags (`Sticker.Emoji` fallback), keep `threadID <= 0` on `xenobot:chat:{<chatID>}:h`, isolate `threadID > 0` on `xenobot:chat:{<chatID>}:h:<threadID>`, and track thread IDs in `:ht` SET for cluster-safe `chatWipeMemory`.
- **Budget & Locale Parity:** Keep `xenopersona` `<= 12,000` tokens in both `en` and `uk`, `chat_help_msg <= 3,996` UTF-16 units across all 8 verified locales (`uk`, `en`, `es`, `fr`, `hi`, `id`, `pt`, `ru`), `/memories` in `chat_help_msg` (`pt.yml` compacted), and `/features`, `/birthday`, `/setritual`, `/unsetritual` in `presence_help_msg`.
- **Guardrails & Privacy Boundary:** All generative lanes pass `lexguard` write/read hygiene, `chatGuardEnforce` (1 silent retry then silent drop, zero `chatRecordFailure`), and Phase 43 `audience`/`trust_level` + Staff/Lockdown gates; `copy_settings.go` stays untouched; personal tables (`chat_member_birthdays`, `chat_member_activity`, `chat_milestones`, `chat_member_memories`, `chat_group_lore`, `chat_followups`, `chat_reminders`, `chat_presence_media`) never export/import and wipe cleanly on leave, `/forgetme`, switch-off, and Backup reset.

### Continuity & Persona Polish

- [x] **CONT-01**: Replying to any companion-authored bot message (conversation reply, chime-in, dated follow-up, morning/night ritual, Weekly Facility Digest, sticker/GIF banter, translation, `/referendum` poll, tie-breaker, `/inspect` verdict, or >2h/>12-turn older bot turn) resolves `chatIsOwnMessage` (`chatRememberOwn`) and reconstructs sanitized `Quoted` context (including quoted sticker/GIF/photo media when current message has none), deduplicated against `historyIDs`, using `Turn{Bot: true, Name: ""}` (zero double-prefixing), and records autonomous companion turns via `chatRecordBotTurn` while preserving `chatAccept`, `chatAudienceAllows`, Staff Group, and Lockdown gates.
- [x] **CONT-02**: Rolling conversation history in Redis is isolated per `(chatID, threadID)` so forum topics never leak turns across threads: `threadID <= 0` remains on `xenobot:chat:{<chatID>}:h`, `threadID > 0` writes to `xenobot:chat:{<chatID>}:h:<threadID>`, active thread IDs are tracked in `xenobot:chat:{<chatID>}:ht` (`3h` TTL), and `chatWipeMemory` deletes `:h`, `:mine`, `:ht`, and every tracked `:h:<threadID>` key atomically in one `{<chatID>}` slot pipeline.
- [x] **CONT-03**: `persona.md` (`en`) and `persona_uk.md` (`uk`) add a compact, in-character empathy and warmth gear-shift directive (dropping facility sarcasm/deflection for quiet, non-preachy steadiness during genuine member distress, grief, illness, or heartfelt moments) while preserving all `# Canon rules`, anti-hallucination guarantees, zero dynamic state, and `<= 12,000` tokens across both `StaticSystemText()` and `StaticSystemTextFor("uk")` (`xenopersona_test.go`).
- [x] **CONT-04**: `chatLoreGateScript` (`chat_lore.go`) triggers shared lore extraction on either `>= 150` accumulated logged messages OR `>= 30` messages after `>= 24h` since the first counted message in the current window (`:lore:since` in `{<chatID>}` slot), remaining strictly reactive on `chatLogRecord` (zero idle DB sweeps), bounded by the existing `6h` cooldown and `3/day` cap, and protected by `chatGuardEnforce` and `lexguard`.

### Natural Presence Upgrade

- [x] **FLOW-01**: An opt-in active-floor conversation window (`active_floor` on `chat_presence`, default `false`, `af` toggle on `pc`, gated on Owner `Conversations` + `!StaffGroup` + `!Lockdown`) arms a `45–60s` per-`(chatID, threadID)` Redis window (`xenobot:presence:{<chatID>}:floor:<threadID>`) after direct bot replies; evaluates cheap sender/message/forward/command flags, cached `ActiveFloor`, Redis floor presence, and `!replyToOtherHuman` **before** calling `chatAudienceAllows` (`GetChatMember` 429 prevention); caps consecutive unaddressed turns, closes early on human-to-human exchanges, supports a `[SILENCE]` LLM bailout without tripping breakers or recording `:h`, and runs inside `StopChat`.
- [x] **CHIME-01**: Vision-aware photo, meme, and caption chime-ins (`chime_media` on `chat_presence`, default `false`, `cm` toggle on `ps`, gated on Owner `Conversations` + `LogEnabled` + `ChimeMode > Off` + `!StaffGroup` + `!Lockdown`) admit non-spoiler photos, static stickers, video/GIF preview frames, and `>= 8`-rune media captions in `chatChimeCandidate`; download media via `chatDownloadMedia` bounded by `chatMediaMaxBytes` and `chatContext()` only after gate/cooldown/budget reservation (plus a per-chat vision cooldown); abort cleanly without hallucinating when a text-only provider cannot read a captionless image; and pass `chatGuardEnforce`.
- [x] **BANTR-01**: Mood-aware sticker/GIF banter reuses `ChatPresenceMedia.Label` (`size:16`, auto-populated from `msg.Sticker.Emoji`, optional upload caption emoji, or 1-row `pp` mood bar on `pe`, `lexguard`-scrubbed on write and read) to prioritize matching mood clusters at zero LLM cost with same-kind fallback; plus opt-in `chime_media_drop` (`md` toggle on `pe`, default `false`) lets chime-ins optionally emit a `[[MEDIA:<mood>]]` tag (stripped before `chatGuardEnforce`) that sends a matched sticker/GIF behind `showsUpBanterGate` cooldown/daily cap and records `chatRememberOwn` + `chatRecordBotTurn`.
- [x] **RIT-01**: Configurable-hour, topic-aware, and lore-aware rituals consolidate Morning/Night switches (`rn`, `rg`) from `pa` onto sub-page `pi` (keeping `pr` `8/8` untouched and shrinking `pa` to `7/8`), add `ritual_morning_hour` (`5..12`, default `9`, `rh`), `ritual_night_hour` (`18..23`, default `22`, `nh`), `ritual_thread_id` (default `0`, configured via admin `/setritual` / `/unsetritual` + `po` unlink button on `pi`, self-healing to `0` on deleted forum topic), inject untrusted `chat_group_lore` + `ChimeTopics` context into `chatRitualRequest`, pass `chatGuardEnforce`, and run inside `StartShowsUpWorker` / `StopChat`.
- [x] **RIT-02**: Optional Weekly Facility Digest (`weekly_digest` default `false` `wd`, `digest_weekday` `0..6` default `0` Sun `wy`, `digest_hour` `{9,12,18,20,21}` default `20` `wh` on `pi`, gated on Owner `Conversations` + `LogEnabled` + `!StaffGroup` + `!Lockdown`) posts at most once per local ISO week (`:dig:<yyyyWww>` cross-replica claim + `dig:b` budget) inside `StartShowsUpWorker` / `StopChat` when `>= 20` weekly logged entries exist, summarizing themes/lore/highlights/upcoming birthdays (if `BirthdaysEnabled`) cleanly through `chatGuardEnforce` into `ritual_thread_id` with `DisableNotification: true`.

### Deeper Memory, Recognition & Transparency

- [x] **MEM-01**: When Owner `MemoriesEnabled` is true and `!chatIsForgotten`, `chatChimeProcessJob` reads the triggering member's notes fresh via `chatMemoryNotesFor`, scrubs via `chatFilterLexClean`, injects them via untrusted `chatprompt.UserWithMemory` framing (keeping requests byte-identical when `MemoriesEnabled` is off or notes are empty), and enforces `chatGuardEnforce` on the chime output.
- [x] **MEM-02**: PM-delivered `/memories` (`helpers.WrapCommand` `Disableable: true`, registered in `factsheet.go` + `AltHelpOptions["Chat"]`, with `chat_factsheet_test.go:98` updated and `chat_help_msg` compacted to `<= 3,996` UTF-16 units across all 8 locales including `pt.yml`) never prints member notes in groups (sending to PM or replying with inline `?start=mem_<chatID>` deep link); verifies live active `GetChatMember` membership per group before listing or pruning; renders `1..12` notes with `mem|v1` callbacks (`<= 64` bytes, `query.From.Id` verified); deletes individual notes atomically by content hash via `membermem.ReplaceIf` / `DeleteNoteAt` (`FOR UPDATE` CAS); clears a group's notes via `chatForgetMemberAt`; and logs zero PII.
- [x] **MEM-03**: Lightweight room-life memory and follow-up capture triggers `chatMemoryOfferHook` after chime-ins (when `MemoriesEnabled` is on) and adds opt-in `room_memory_enabled` (`rm` toggle on `pm`, default `false`, gated on Owner `Conversations` + `LogEnabled` + `MemoriesEnabled` + `!StaffGroup` + `!Lockdown`) evaluating substantive unaddressed member chatter (`>= 20–35` runes, non-forward, passing `chatAudienceAllows`, per-chat `3m` + per-member `15–60m` + bounded hourly ambient caps) via `chatMemoryQueue` under `StopChat` while enforcing `chatForgottenAt`, `lexguard`, PII regex scrubbing, and immediate deletion on leave/`/forgetme`/PM `/memories` Clear All.

### Feature Discoverability & Community Milestones

- [x] **DISC-01**: Dynamic `/features` command (`helpers.WrapCommand` `Disableable: true`, documented in `presence_help_msg` and `factsheet.go`) evaluates live cached `chatconv.Get`, `presence.Get`, `reactions`, `greetings`, and `disabling` state synchronously inside the command handler (`2s` context, `15s` per-chat reply cooldown) to display only companion features currently active in that group (never exposing disabled features, private Archive IDs, or Staff Group internals), refuses Staff Groups neutrally, and instructs PM callers to run it inside a group.
- [x] **MIL-01**: Opt-in member birthdays (`birthdays_enabled` `bd` default `false`, `birthday_hour` `6..12` default `9` `bh` on sub-page `cb` off `pc`) provide `/birthday` (view/inline `bdy|v1` remove `<= 64B`, set unambiguous date discarding any year and rejecting ambiguous `DD/MM` vs `MM/DD`, `Feb 29` celebrated `Feb 28` in non-leap years, `off`/`clear`/`remove`), persist solely `(chat_id, user_id, birth_month, birth_day, last_greeted_year, set_unix)` in `chat_member_birthdays` (`set_unix` is the unix second the date was saved, compared with the member's birthday forget marker; zero birth year/age PII), post one consolidated deterministic 8-locale waking-hour greeting per `(chatID, local_YYYY-MM-DD)` (a later tick the same day may post a second one naming only the members still waiting when a celebrant could not be confirmed or the 25-name cap was reached; each member is greeted at most once a year by the PostgreSQL year claim) inside `StartShowsUpWorker` / `StopChat` behind Redis + atomic Postgres year claims, live `GetChatMember`, `!StaffGroup`, `!Lockdown`, and `!chatIsForgotten` checks, and delete rows immediately on leave, `/forgetme`, turning Birthdays off, or Backup reset.
- [x] **MIL-02**: Community milestones and returning-regular welcomes (`milestones_enabled` `ms` and `welcome_back_enabled` `wb` on sub-page `cb` off `pc`, default `false`, deterministic zero-AI 8-locale templates) celebrate round member counts (`50, 100, 250, 500, 1000, ...`) via `chatRitualQueue` after non-locked real human joins behind a `60s` Redis `GetChatMemberCount` throttle and monotonic `chat_milestones` high-water claim, and welcome returning regulars via `chat_member_activity` behind a `6h–24h` Redis `:act:seen` throttle (zero DB hot-path writes when off or already seen), firing only for established regulars (`active_buckets >= 5` / `active_days >= 10`) after `>= 21–30d` quiet gap with per-member `>= 60d` and per-chat cooldowns, never in Staff Groups/Lockdowns/captcha-pending/addressed turns, and wiping cleanly in `chatForgetMemberAt`, switch-off, and `clearPresence`.
- [x] **MIL-03**: Complete 8-locale UI and help parity (`uk`, `en`, `es`, `fr`, `hi`, `id`, `pt`, `ru`) passing `make check-translations`, `TestSettingsLabelLengths`, `settingsAlertKeys`, `TestShowsUpHelpTexts`, and `TestChatBriefLocaleKeys`; `BackupModulePresence` round-trip parity (`omitempty` defaults, `RitualThreadID` stripped on export and zeroed on import, PII/runtime tables excluded, `copy_settings.go` untouched); rolling-deploy `OldCache` `msgpack` compatibility tests; `xenopersona/factsheet.go` + `DefaultHelpRegistry` sync; SQLite + PostgreSQL migration parity registered in `test-postgres-integrity`; single-line `Test*` signatures (`make test-shard-check`); and `AGENTS.md` + `make generate-docs` (`make check-docs`) sync.

## Future Requirements

Deferred, tracked, not in this milestone.

- **BIG-01**: Voice replies (text-to-speech) where a configured provider supports it, opt-in and budgeted *(deferred from v1.4 Bigger Bets)*.
- **BIG-02**: Small games with the bot in a group, opt-in, bounded in cost and noise *(deferred from v1.4 Bigger Bets)*.
- **BIG-03**: AI-written welcome respecting captcha, member requirements, Greet once, and lockdown guard *(deferred from v1.4 Bigger Bets)*.

## Out of Scope

| Feature | Reason |
|---------|--------|
| Adding a 32nd top-level settings page or modifying `pr`'s `8/8` row layout | Preserves `settingsPages == 31`, `settingsMainOwnerRows == 17`, and `settings_presence_test.go` `kb[1]` layout contracts |
| Storing member birth years, ages, or global cross-group birthdays/activity | Minimizes PII and enforces strict per-group `(chat_id, user_id)` isolation and `/forgetme`/leave deletion |
| Exporting personal tables or `RitualThreadID` in Backup or touching `copy_settings.go` | Preserves cross-group privacy, Backup byte-compatibility when off, and `TestCopySettingsMirrorAndExclusions` |
| Adding new `main.go` shutdown drains or background goroutine pools | Webhook worst-case shutdown sits at `70 s` inside `stop_grace_period: 75s`; all v1.6 lanes join `StopChat` and `StartShowsUpWorker` |
| Per-group custom lexicon overrides or unguarded LLM outputs | Preserves v1.5 `lexguard` floor, `chatGuardEnforce` 1-retry/silent-drop, and Phase 43 `audience`/`trust_level` controls |

## Traceability

Which phases cover which requirements. Updated during roadmap creation.

| Requirement | Phase | Status |
|-------------|-------|--------|
| CONT-01 | Phase 44 | Complete |
| CONT-02 | Phase 44 | Complete |
| CONT-03 | Phase 44 | Complete |
| CONT-04 | Phase 44 | Complete |
| FLOW-01 | Phase 45 | Complete |
| CHIME-01 | Phase 45 | Complete |
| BANTR-01 | Phase 45 | Complete |
| RIT-01 | Phase 45 | Complete |
| RIT-02 | Phase 45 | Complete |
| MEM-01 | Phase 46 | Complete |
| MEM-02 | Phase 46 | Complete |
| MEM-03 | Phase 46 | Complete |
| DISC-01 | Phase 47 | Complete |
| MIL-01 | Phase 47 | Complete |
| MIL-02 | Phase 47 | Complete |
| MIL-03 | Phase 47 | Complete |

**Coverage:**
- v1.6 requirements: 16 total
- Mapped to phases: 16
- Unmapped: 0

---
*Requirements defined: 2026-12-07*
*Last updated: 2026-12-08 after Phase 45 verification and completion*
