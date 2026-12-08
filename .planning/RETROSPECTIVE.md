# Project Retrospective

*A living document updated after each milestone. Lessons feed forward into future planning.*

## Milestone: v1.3 — Interactive Presence

**Shipped:** 2026-11-27
**Phases:** 5 (Phases 31–35) | **Plans:** 34 | **Tasks:** 91

### What Was Built
- **Presence Foundation & Zero-AI Social Reactions (Phase 31):** Subscribed `"message_reaction"`, introduced `chat_presence` (`skipLocal`), enforced shared Staff Group/lockdown safety gates, built private `Presence` Settings page `pr`, shipped `AvailableReactions`-validated reaction API (`IsBig: false`, 24 h `bot_react`), Emoji Consensus (≥ 3 distinct reactors), and `👎` Retraction (`[]gotgbot.ReactionType{}`).
- **Contextual AI Emoji Reactions (Phase 32):** Owner×Admin runtime double-gating, dedicated `chatPresenceQueue` under `StopChat`, cross-replica Redis gap/cooldown/roll/`react:b` gate, 3-provider JSON picker (`MaxTokens = 512`, all 73 standard emojis ∩ `AvailableReactions`, non-tripping error shedding), and `chat_media.go` vision with Featherless `text_only` fallback.
- **Smarter Static Reactions, Highlights Archive & Backup Parity (Phase 33):** Unicode rune-boundary matching (UK/RU/EN safe), captions, chance %, cooldowns, group `8 -> 13` `ctx.Data` AI handoff, zero-AI cat-sticker micro-triggers, Crowd-Picked Highlights (`/setarchive`/`/unsetarchive` + durable PostgreSQL dedup), and `BackupModulePresence` / `BackupModuleReactions` parity (excluding `chat_conversations`, keeping `copy_settings.go` untouched).
- **Room-Aware Conversations & Frictionless Catch-Up (Phase 34):** Timestamped `chat_log` (`At: msg.Date`) with topic isolation, deduplicated Ambient Room Context, opt-in vocative addressing, reply-free `/unrollshort`/`/unrolllong <N|me|2h> [pm]`, and silent `✍` react-to-brief in PM.
- **Interactive Group Toys (Phase 35):** AI-drafted native polls (`/referendum`, `toy:b` budget) with `handlers.NewPoll` deadpan tie-breakers, plus playful vision `/inspect` verdicts paired with `bot_react`-tracked reaction emojis.

### What Worked
- **Empirical AI spikes before roadmap planning:** Live Spikes 001–003 caught Gemini 4 `thinkingLevel: "low"` truncations below `256` tokens, Claude Haiku scratchpad prose leaks and `😂`/`🐱`/`😹` lookalike picks, and Featherless untagged reasoning cutoffs at `384` tokens — preventing every one of those defects from entering production code.
- **File-disjoint wave parallelization:** Waves across Phases 33–35 executed 3–4 independent plans simultaneously with zero merge conflicts and fast `-race` test turnaround.
- **Shared `StopChat` & zero new dependencies:** Routing reaction, brief, poll, and `/inspect` lanes through `chatJobs`/`chatDraining`/`chatContext()` preserved the 70 s webhook shutdown budget and required zero `go.mod` changes.

### What Was Inefficient
- **Spikes 001–003 untracked JSON exports:** Local `results-live.json` and `results-claude.json` outputs were left untracked in `.planning/spikes/` after spike evaluation (harmless, can be cleaned or ignored).
- **Multi-plan summary `requirements-completed` tracking:** In parallel wave runs, downstream milestone updates (`REQUIREMENTS.md` / `ROADMAP.md`) occasionally waited for the final wave cleanup plan instead of updating atomically.

### Patterns Established
- Dedicated `chat_presence` (`skipLocal`) + `BackupModulePresence` boundary separating Owner AI consent (`chat_conversations`, non-backupable) from admin-configurable interactivity toggles.
- `gotgbot/v2` wire-level `[]gotgbot.ReactionType{}` clearing verified via real `httptest` server assertions.
- Pure Go Unicode rune-boundary matching (`unicode.IsLetter`/`unicode.IsDigit`) across UK/RU/EN without RE2 `\b`.

### Key Lessons
1. Always verify Telegram Bot API / `gotgbot/v2` wire serialization directly (`Reaction: nil` omits `"reaction"`, `Update.Poll` omits `ChatId`, `ForwardMessageOpts` omits `ReplyMarkup`) before designing handlers.
2. Keep `xenobot/utils/chatprompt` strictly stdlib-only (`TestChatpromptPackageIsLeaf`) so pure prompt builders and JSON parsers run in millisecond unit tests without bloating `xenobot/modules` CI runtime.

## Milestone: v1.6 — Community Companion

**Shipped:** 2026-12-08
**Phases:** 4 (Phases 44–47) | **Plans:** 17 | **Tasks:** 39

### What Was Built
- **Continuity & Persona Polish (Phase 44):** Topic-isolated rolling history, atomic companion turn recording across all producers, `lexguard`-gated reply-to-bot quote continuity, EN/UK empathy gear-shift and the 24 h / 30-message small-group lore fallback.
- **Natural Presence Upgrade (Phase 45):** Opt-in active-floor window with a `[SILENCE]` escape, vision-aware chime-ins, five-mood banter, `/setritual` and `/unsetritual`, configurable rituals and a privacy-gated Weekly Facility Digest.
- **Deeper Memory, Recognition & Transparency (Phase 46):** Chime-ins read the speaker's own notes, member-facing `/memories`, and opt-in ambient room-life memory with its own cooldowns, budgets and forget-marker undo.
- **Feature Discoverability, Birthdays, Milestones & Full Parity (Phase 47):** `/features`, opt-in `/birthday`, round member-count milestones, welcome-backs, the private `cb` page and erase-on-leave, `/forgetme`, switch-off and Backup-reset retention for every new table.

### What Worked
- **Reusing existing lanes:** Every new async job rode `StopChat`, `chatRitualQueue` or the Shows Up loop, so four phases added no shutdown drain, handler group or Go dependency and kept the 70 s shutdown budget.
- **Retention designed before features:** Plan 47-02 gave each new table an owner for its erasure (leave, `/forgetme`, switch-off, Backup reset) before any feature wrote to it, which the reviews then only had to refine, not retrofit.
- **Three-iteration review loop with a disposition ledger:** Reviewing, fixing and re-reviewing Phase 47 caught real defects (a thread-heal that overwrote a newer ritual topic, day claims that were not given back, a forget marker that was ignored) before verification, and the ledger made each accept/fix decision auditable.

### What Was Inefficient
- **Lint limits that only CI enforces:** `dupl` (100) and `gocyclo` (>20) violations from plan 47-05 surfaced only in CI because golangci-lint could not run locally; standalone `dupl`, `gocyclo` and `staticcheck` binaries were needed to reproduce them.
- **A fix that regressed:** The second review iteration's fix made `/memories` Clear all silence birthday greetings; it took a third iteration (a birthday-only forget marker) and that last change could not be re-reviewed because of the iteration cap.
- **Oversized plans and early bookkeeping:** The plan checker warned on 47-01 (20 files) and 47-04 (16 files), and plan 47-07 marked MIL-03 complete before the closing plan's gates had run (reverted).
- **Cancelled-run noise:** `cancel-in-progress` made every push cancel the previous CI run, so aggregate "failure" results often described an old head and the jobs list had to be read instead.

### Patterns Established
- A per-feature forget marker (`:forgotb:`) when a shared marker would over-erase or under-erase another feature's data.
- A generic cursor-walk helper (`showsUpNextPage`) and split watchers (gate plus recorder) to stay under the `dupl` and `gocyclo` limits.
- Closing every milestone with a requirements-wording amendment gate when the shipped behaviour is stricter than the written requirement (MIL-01).

### Key Lessons
1. Run the CI-only linters locally (standalone `dupl`, `gocyclo`, `staticcheck`) before pushing a plan that adds a loop, a watcher or a table-driven helper.
2. When a review fix changes data-retention behaviour, add a regression test for the sibling feature that shares the marker, because the fix of a fix is where retention bugs return.
3. Keep requirement completion in one place: only the plan that owns the closing gates marks the last requirement complete.
4. Live Telegram checks keep accumulating as deferred debt (v1.1 through v1.6); schedule a dedicated verification pass after deployment instead of carrying them into every close.

### Cost Observations
- Model mix: not tracked in this environment.
- Sessions: one long autonomous session (context compacted several times).
- Notable: the reviewer agent hit a usage limit once and was resumed after it reset; no work was lost.

---

## Cross-Milestone Trends

### Process Evolution

| Milestone | Sessions | Phases | Key Change |
|-----------|----------|--------|------------|
| v1.3 | 1 | 5 (31–35) | Added live pre-milestone multi-provider AI spikes (`001`–`003`) + file-disjoint wave parallelization + per-phase `VERIFICATION` + `SECURITY` (`SECURED`) |
| v1.6 | 1 (compacted) | 4 (44–47) | Autonomous run with iterative review-fix-review loops and a disposition ledger, requirement-wording amendment gate and override close with acknowledged live-check debt |

### Cumulative Quality

| Milestone | Plans | Verified Phases | Security Open Threats | Zero-Dep Additions |
|-----------|-------|-----------------|----------------------|--------------------|
| v1.3 | 34 | 5/5 (`passed`) | 0 (81/81 closed) | 0 (`go.mod` untouched) |
| v1.6 | 17 | 1/4 `passed`, 3/4 `human_needed` (live checks deferred) | not audited this milestone | 0 (`go.mod` untouched) |

### Top Lessons (Verified Across Milestones)

1. Pre-implementation live AI spikes eliminate thinking-token truncation and format drift across Claude, Gemini, and Featherless before code is written.
2. Enforcing `skipLocal` cache bypass, column-targeted GORM writes without boolean `default:` tags, and append-only SQL migrations prevents cross-replica stale-cache and zero-value overwrite bugs.
3. Retention and erase-on-leave rules designed ahead of the features that write the data (v1.6) leave reviews with refinements instead of retrofits.
