# Xenobot-72 v1.6 Community Companion — Architecture & Integration Blueprint

**Date:** 2026-12-07
**Milestone:** v1.6 Community Companion
**Scope:** Exact codebase integration points, schemas, Redis keys, cache policies, handler groups, shutdown drains, settings UI wiring, backup parity, persona token budgets, and recommended phase build order.

---

## 1. Executive Architectural Summary & Non-Negotiable Invariants

Milestone v1.6 upgrades Xenobot-72's companion capabilities while preserving the strict runtime, operational, and privacy invariants established across Phases 16–39:

1. **Zero New Shutdown Drains & Preserved `StopChat` Budget:**
   - `main.go` enforces LIFO shutdown within 60 s (`stop_grace_period: 75s` in `docker-compose.yml`). Webhook-mode worst-case allowance already sits at **70 s** (`HTTP 10s + chat 2s + aispam 10s + raidAI 2s + raidPosts 3s + lockdown 6s + staff 31s + memberreq 3s + deletion 3s`).
   - **Rule:** Every v1.6 async lane, timer, or worker step (active-floor continuations, chime vision, mood media drops, lore-aware rituals, Weekly Facility Digest, birthday greetings, member milestones, returning-regular welcomes, ambient memory capture) **must** join `StopChat` (`chatJobs`, `chatDraining`, `chatContext()` in `xenobot/modules/chat_run.go`), and scheduled ticks **must** live inside the existing `StartShowsUpWorker` loop (`xenobot/modules/showsup_worker.go`). Zero new drains or handlers are added to `main.go`.
2. **Zero New Handler Groups & Zero Command Registration Drift:**
   - All group message routing continues to use existing groups: `0` (commands & `NewReaction`/`NewPoll` in `LoadChat` / `LoadPresence` / `LoadGreetings`), `8` (`reactions.go`), `13` (`chatWatch` in `chat_watch.go`), and `14` (`chatLogWatch` in `chat_log.go`).
   - Every command (`memories`, `features`, `birthday`) **must** go through `helpers.WrapCommand` (never raw `handlers.NewCommand`, enforced by `TestNoRawNewCommand`), call `helpers.CheckDisabled` when `Disableable: true` (`TestDisableRefusesNamesThatHaveNoCheck`), and stay synchronized with `xenobot/utils/xenopersona/factsheet.go` + `DefaultHelpRegistry().AltHelpOptions["Chat"]` (`TestXenopersonaFactSheetMatchesRegistry` in `chat_factsheet_test.go`).
3. **Preserve 31 Settings Pages & 17 Owner Main Rows:**
   - `settings_phase33_test.go`, `settings_presence_speaking_test.go`, `settings_presence_remembers_test.go`, and `settings_presence_gestures_test.go` hard-assert `len(settingsPages) == 31` and `settingsMainOwnerRows == 17`.
   - All new admin toggles/pickers **must** attach to existing sub-pages on `settingsPagePresence` (`"pr"`) — specifically Speaking up (`ps`), Remembers (`pm`), Stickers & GIFs (`pe`), and Gestures (`pa`) — using unused 2-letter `callbackcodec` keys within `MaxCallbackDataLen` (64 bytes).
4. **Persona Static Cache & Token Ceiling (`<= 12,000` tokens / `48,000` runes):**
   - Verified baseline via `go test -tags testtools ./xenobot/utils/xenopersona/... -v`:
     - `en` static text: **45,873 runes (~11,468 tokens)** (`persona.md` 11,370 runes / ~2,842 tok + `FactSheetText()` 1,484 runes + `archive.md` 33,174 runes / ~8,293 tok) → **2,127 runes (~531 tokens) headroom**.
     - `uk` static text: **46,105 runes (~11,526 tokens)** (`persona_uk.md` 11,602 runes / ~2,900 tok) → **1,895 runes (~473 tokens) headroom**.
   - Adding 3 commands to `FactSheetText()` consumes ~200–350 runes, leaving **~1,550–1,900 runes** for empathy/warmth directives unless redundant prose in `archive.md` is compacted.
5. **SQL Migration & GORM Zero-Value Parity:**
   - Latest migration in `migrations/`: `20261207120000_add_chat_conversation_authority.sql`.
   - Every v1.6 migration must use strictly higher timestamps (`20261208120000_...` onward), single-transaction valid SQL (parsed by `xenobot/db/migrations/runner.go`), inline named `CHECK` constraints mirrored in GORM tags, **zero `gorm:"default:..."` tags**, and explicit inclusion in `AutoMigrate` inside `xenobot/modules/test_harness_test.go` and `xenobot/db/backup/testmain_test.go`.
6. **Privacy, Consent, Hygiene, and Leave/`/forgetme` Deletion:**
   - AI features that read group chatter/media remain gated behind Owner (`EnableChat`, `LogEnabled`, `MemoriesEnabled`) × Admin presence switches and are inert in Staff Groups (`presenceIsStaffGroup`) and lockdowns (`presenceIsLockedDown`).
   - All LLM outputs pass `chatGuardEnforce` (`chat_guard.go`). All stored user-scoped text passes `lexguard.Check` + PII hygiene.
   - Leave handlers (`greetings.go` `leftMember` + `cleanService`) and `/forgetme` (`chat.go` -> `chatForgetMemberAt`) immediately delete member memories, follow-ups, reminders, **birthdays**, and **activity tracking rows**, plus write the Redis `chatForgetKey`.
   - Personal/runtime tables (`chat_member_memories`, `chat_group_lore`, `chat_followups`, `chat_reminders`, `chat_presence_media`, `chat_member_birthdays`, `chat_member_activity`, `chat_milestones`) never leave in `/export` or enter `/import`; Presence `/reset` (`clearPresence`) wipes them all cleanly.

---

## 2. Pillar 1 — Continuity & Persona Polish

### 2.1 Reply-to-Bot Continuity Across All Companion Message Producers

#### Root Causes in Current Codebase
1. **Intentional suppression in `chatJobOf` (`xenobot/modules/chat_watch.go:233-254`):**
   - `chatWatch` calls `chatAddressed(b, msg)` (`chat_watch.go:150-163`), which recognizes a reply to the bot via `reply.From != nil && reply.From.Id == b.Id && chatIsOwnMessage(client, msg.Chat.Id, reply.MessageId)`.
   - However, `chatJobOf` (`chat_watch.go:235`) gates quote extraction with `if reply.From == nil || reply.From.Id != b.Id`. Because of this, `job.quoted`, `job.quotedAuthor`, and reply-target `job.media` are **never populated** when replying to *any* bot message!
   - The design originally assumed the bot's message was already in `xenobot:chat:{<chatID>}:h` (`chatRecordExchange`).
2. **Incomplete `:mine` and `:h` recording across producers:**
   | Producer | Calls `chatRememberOwn` (`:mine`)? | Records to `:h` (`chatRecordExchange`)? | Effect when user replies |
   |---|---|---|---|
   | `chatProcessJob` (`chat_run.go:393,426`) | Yes | Yes (12 msgs, 2h TTL) | Fails once >2h or >12 msgs old (`chatJobOf` drops `job.quoted`) |
   | `chatChimeProcessJob` (`chat_chime.go:483`) | Yes (via `chatRecordExchange`) | Yes | Fails once >2h or >12 msgs old |
   | `followupRun.afterSend` (`chat_followup_worker.go:605`) | Yes | **No** | `chatAddressed` triggers, but bot has **zero context** of what follow-up it sent |
   | `chatRitualSend` (`showsup_ritual.go:571`) | Yes | **No** | `chatAddressed` triggers, bot has **no ritual line** in context |
   | `showsUpBanterRecord` (`showsup_banter.go:289`) | Yes | **No** | Replying with text to a bot banter sticker/GIF sees **neither label nor sticker image** |
   | `chatTranslateSend` (`showsup_translate.go:335`) | Yes | **No** | Bot has **no translation text** in context |
   | `chatPollSendTieBreaker` (`chat_polls.go:691-711`) | **No** | **No** | Replying to a tie-breaker doesn't even pass `chatAddressed` |
   | `chatReferendumSendPoll` (`chat_polls.go:494-525`) | **No** | **No** | Replying to the referendum poll isn't tracked in `:mine` |
   | `chatInspectSendVerdict` (`chat_inspect.go:396-427`) | **No** | **No** | Replying to `/inspect` verdict fails `chatAddressed` |
   | `chatBriefDeliver` (`chat_brief.go:698-705`) | **No** | **No** | Replying to an in-group brief fails `chatAddressed` |

#### Integration Design
1. **Remember every group-facing companion message in `:mine` (`chatRememberOwn`):**
   - `chatInspectSendVerdict` (`xenobot/modules/chat_inspect.go:401-422`): capture `sent, sendErr := job.bot.SendMessageWithContext(...)` and call `chatRememberOwn(chatRedisClient(), job.chatID, sent.MessageId)`.
   - `chatPollSendTieBreaker` (`xenobot/modules/chat_polls.go:691-711`): capture `sent, sendErr := b.SendMessageWithContext(...)` and call `chatRememberOwn(chatRedisClient(), meta.ChatID, sent.MessageId)`.
   - `chatReferendumSendPoll` (`xenobot/modules/chat_polls.go:519`): call `chatRememberOwn(client, job.chatID, sent.MessageId)`.
   - `chatBriefDeliver` (`xenobot/modules/chat_brief.go:698` / `chatBriefSendAll`): when `targetChatID == job.chatID` (group brief only; **never** PM briefs), call `chatRememberOwn(client, job.chatID, sent.MessageId)` for each sent part.
2. **Extract bot-authored reply targets in `chatJobOf` (`xenobot/modules/chat_watch.go:233-255`) + deduplicate at prompt assembly (`chat_run.go:348`):**
   - Remove the `reply.From.Id != b.Id` skip inside `chatJobOf`. Always extract:
     - `job.quoted`: `chatMessageText(reply)` (and if `reply.Poll != nil`, format `"[Poll] " + reply.Poll.Question`; if text empty and `reply.Sticker`/`Animation`/`Photo` present, `chatMediaLabel(reply)`).
     - `job.quotedAuthor`: `chatprompt.BotLabel` (or `"Xenobot-72"`) when `reply.From != nil && reply.From.Id == b.Id`, else `chatSenderName(reply)`.
     - `job.quotedFromBot bool`: new field on `chatJob`.
     - If the current `msg` has no media of its own and `reply` is a bot banter sticker/GIF/photo, attach `chatExtractMediaRef(reply)` / `chatExtractFrameRef(reply)` onto `job.media` (`job.mediaInQuoted = true`) so the vision model sees the sticker/GIF the user replied to!
   - **Zero-duplication rule in `chatProcessJob` (`xenobot/modules/chat_run.go:348-365`):**
     - `history, historyIDs := chatReadHistoryWithIDs(ctx, client, job.chatID, job.threadID)`
     - If `job.quotedFromBot && job.quotedMessageID != 0 && historyIDs[job.quotedMessageID]` is true (meaning the exact bot reply is *already* in the rolling `:h` transcript), clear `job.quoted` (and skip `QuotedMedia` if redundant) before calling `chatBuildRequest`.
     - Whenever the bot reply is **absent** from `historyIDs` — e.g., follow-up, ritual, banter sticker, translation, `/inspect` verdict, `/referendum`, in-group brief, OR an older >2h / >12-line reply — `job.quoted` (and optional `job.media`) is preserved cleanly and passed via `chatprompt.Dynamic`/`Quoted`!
3. **Lightweight `:h` turn recording for autonomous companion sends:**
   - Add `chatRecordBotTurn(client *redis.Client, chatID, threadID int64, reply chatHistoryEntry) error` in `xenobot/modules/chat_history.go` (writes one `Role: "assistant"` entry into topic-scoped `:h` + `:mine` in the same pipeline, capping list at `chatHistoryMax = 12`).
   - Call `chatRecordBotTurn` (with short summary text: e.g. the ritual line, follow-up question, translate output, banter media label `"[sticker: ...]"` / mood tag, `/inspect` verdict body, or poll tie-breaker) from:
     - `followupRun.afterSend` (`chat_followup_worker.go:605`)
     - `chatRitualSend` (`showsup_ritual.go:570`)
     - `showsUpBanterRecord` (`showsup_banter.go:286`)
     - `chatInspectSendVerdict` (`chat_inspect.go:422`)
     - `chatPollSendTieBreaker` (`chat_polls.go:710`)
   - Result: Even if a member sends a *second* message 30 seconds later (without replying directly to the ritual/follow-up/banter), the rolling thread transcript still knows what Xenobot-72 just said.

---

### 2.2 Forum Topic-Isolated Rolling Conversation History

#### Root Cause
- `chatHistoryKey(chatID)` (`xenobot/modules/chat_settings.go:82`) is `"xenobot:chat:{<chat>}:h"` with no `threadID`.
- Meanwhile, `chat_log.go` (`chatLogRecentThread`), `chat_style.go` (`presenceStyleKey(chatID, threadID)`), `chat_run.go` (`job.threadID`), and `chat_chime.go` (`job.threadID`) are already topic-scoped. In Telegram forum supergroups, replies in Topic A currently read Topic B's assistant turns.

#### Redis Key Schema & Atomic Wipe
| Purpose | Key Pattern (in `{<chatID>}` slot) | Type / TTL | Notes |
|---|---|---|---|
| Main / non-forum history (`threadID <= 0`) | `xenobot:chat:{<chatID>}:h` | List, max 12 items, `2h` (`chatHistoryTTL`) | Backward-compatible for existing tests & non-forum groups |
| Topic-isolated history (`threadID > 0`) | `xenobot:chat:{<chatID>}:h:<threadID>` | List, max 12 items, `2h` (`chatHistoryTTL`) | New helper `chatHistoryThreadKey(chatID, threadID int64)` |
| Active history thread index | `xenobot:chat:{<chatID>}:ht` | Set of `<threadID>`, `3h` (`chatHistoryTTL + 1h`) | Tracks topic IDs touched so `chatWipeMemory` deletes all topic keys deterministically without `SCAN` |

#### Code Changes
- **`xenobot/modules/chat_settings.go`:**
  - Add `chatHistoryThreadKey(chatID, threadID int64) string` and `chatHistoryThreadsKey(chatID int64) string`. Keep `chatHistoryKey(chatID)` calling `chatHistoryThreadKey(chatID, 0)` (preserves existing single-chat call sites in legacy unit tests).
  - Update `chatWipeMemory(chatID int64)` (`chat_settings.go:312-314`):
    1. `SMEMBERS` on `chatHistoryThreadsKey(chatID)`.
    2. Build `keys = [chatHistoryKey(chatID), chatMineKey(chatID), chatHistoryThreadsKey(chatID), ...chatHistoryThreadKey(chatID, tid)]`.
    3. Multi-key `client.Del(ctx, keys...)` (safe in Redis Cluster because every key shares `{<chatID>}`).
- **`xenobot/modules/chat_history.go`:**
  - Thread-scope `chatReadHistory`, `chatReadHistoryWithIDs`, `chatReadHistoryEntries`, `chatRecordExchange`, and `chatRecordBotTurn` by adding `threadID int64` parameter.
  - Inside `chatRecordExchange` / `chatRecordBotTurn`, when `threadID > 0`, add `strconv.FormatInt(threadID, 10)` to `chatHistoryThreadsKey(chatID)` with `Expire(..., chatHistoryTTL+time.Hour)` inside the same `TxPipeline`.
- **Call sites:**
  - `chat_run.go:348` (`chatReadHistoryWithIDs(..., job.threadID)`) and `chat_run.go:426` (`chatRecordExchange(..., job.threadID, ...)`).
  - `chat_chime.go:346` (`chatReadHistoryEntries(ctx, client, job.chatID, job.threadID)`) and `chat_chime.go:483` (`chatRecordExchange(client, job.chatID, job.threadID, ...)`). Verify `chimeConversation` (`chat_chime.go:558-587`): since both `entries` (`chatLogRecentThread`) and `transcript` (`chatReadHistoryEntries`) now belong to `job.threadID`, thread matching `inThread[transcript[i-1].MessageID]` never injects cross-topic turns.

---

### 2.3 Empathy & Warmth Gear-Shift (`xenopersona`)

#### Exact Token Budget Constraint
Measured directly with `go test -tags testtools ./xenobot/utils/xenopersona/... -v`:
- `TestStaticSystemTextSize` / `TestStaticSystemTextGuardrails` (`xenopersona_test.go`): enforces `tokens := utf8.RuneCountInString(text) / 4` within **`[6000, 12000]`** (i.e., `<= 48,000` runes) for **both** `StaticSystemText()` (`en`) and `StaticSystemTextFor("uk")` (`uk`).
- Current measurements:
  - `en`: `45,873` runes (`11,468` tokens) → **`2,127` runes headroom**
  - `uk`: `46,105` runes (`11,526` tokens) → **`1,895` runes headroom**
- **Interaction with FactSheet (`xenobot/utils/xenopersona/factsheet.go`):**
  - `FactSheetText()` (`1,484` runes today) is embedded inside **both** `staticText` and `staticTextUK` (`xenopersona.go:30-34`).
  - Adding `/memories`, `/features`, and `/birthday` to `factsheet.go` will add ~`220–320` runes to `FactSheetText()`, leaving **`~1,575–1,675` runes** in `persona_uk.md` before hitting the `48,000`-rune ceiling.

#### Design & Integration
1. **Add a compact "Gear-Shift: Grounded Warmth under Real Distress" block** in `xenobot/utils/xenopersona/persona.md` and `xenobot/utils/xenopersona/persona_uk.md` budgeted at **650–850 runes (~165–215 tokens)**:
   - Instructs the persona to keep its dry, observant Facility baseline for casual banter, teasing, and normal chat, **but downshift immediately** when a member shares real distress, grief, burnout, illness, isolation, or vulnerability:
     - Drop sarcasm, status reports, and deflection.
     - Acknowledge clearly, briefly, and with genuine human warmth (in character, never clinical/therapy jargon, never empty platitudes or unsolicited "you should seek help" scripts unless crisis).
     - Keep responses focused and supportive rather than lecturing.
2. **Optional headroom recovery if needed:** If `persona_uk.md` exceeds `47,500` runes after FactSheet growth, trim ~800 runes of redundant examples from `archive.md` (preserving every canon anchor checked by `TestStaticSystemTextKeepsTheCanonRules`).
3. **Validation checks:** Re-run `TestStaticSystemTextGuardrails`, `TestStaticSystemTextKeepsTheCanonRules`, `TestXenopersonaFactSheetMatchesRegistry` (verifies `lexguard.Check` passes with 0 hits and no unintended `/slash` words).

---

### 2.4 Smaller-Group Lore Cadence Fallback (`chat_lore.go`)

#### Current Mechanism (`xenobot/modules/chat_lore.go`)
- Triggered on every new non-edited logged message via `chatLogRecord` -> `chatLoreAfterLog`.
- `chatLoreGateScript` checks `count >= 150 && !EXISTS(cooldown 6h) && day < 3`, returning `{0|1}`.
- `chatLorePrepare` already allows summarizing once `len(turns) >= chatLoreMinEntries` (`20`).
- **Gap:** Groups sending 30–80 messages/day take 2–5 days to hit 150 messages; meanwhile `:lore:n` has a `14d` TTL and `last_log_id` lags behind.

#### Integration Design
1. **Dual-condition Lua gate (`chatLoreGateScript` in `chat_lore.go`):**
   - Trigger rule: **`count >= 150` OR `(count >= 30 AND (now - since) >= 24h)`**, still gated by `!EXISTS(:lore:cd)` (6 h cooldown) and `:lore:day:<day> < 3` (daily cap).
   - **New Redis key (in `{<chatID>}` slot):**
     - `xenobot:presence:{<chatID>}:lore:since` (`presenceLoreSinceKey(chatID)`): stores decimal Unix timestamp of when the current accumulation window began (`SET NX` on the first counted message after reset, `EX 14d` matching `chatLoreCountTTL`).
   - **Updated `chatLoreGateScript` keys/args:**
     - `KEYS`: `[1] :lore:n`, `[2] :lore:cd`, `[3] :lore:day:<day>`, `[4] :lore:since`
     - `ARGV`: `[1] threshold (150)`, `[2] cooldownSecs (21600)`, `[3] dayCap (3)`, `[4] countTTL (1209600)`, `[5] fallbackMin (30)`, `[6] fallbackAgeSecs (86400)`, `[7] nowUnix`
     - Atomically:
       1. `local n = INCR(KEYS[1])`; if `n == 1` -> `EXPIRE(KEYS[1], ARGV[4])`; `SET(KEYS[4], ARGV[7], 'EX', ARGV[4], 'NX')`
       2. Check cooldown (`EXISTS(KEYS[2])`) and day cap (`GET(KEYS[3]) >= ARGV[3]`) -> return `0`
       3. Read `since = tonumber(GET(KEYS[4]) or ARGV[7])`
       4. `local hitPrimary = (n >= tonumber(ARGV[1]))`
       5. `local hitFallback = (n >= tonumber(ARGV[5]) and (tonumber(ARGV[7]) - since) >= tonumber(ARGV[6]))`
       6. If `hitPrimary or hitFallback`: `DEL(KEYS[1], KEYS[4])`, `SET(KEYS[2], '1', 'EX', ARGV[2])`, return `1`; else return `0`.
   - **Package `var`s for testability (`chat_lore.go`):**
     - `chatLoreFallbackMin = 30`
     - `chatLoreFallbackAge = 24 * time.Hour`
     - `chatLoreNow = time.Now` (or reuse `raidNow()` / `showsUpNow()`, note `chat_lore.go` uses `chatClock` -> `raidNow()`).
2. **Why reactive trigger on `chatLoreAfterLog` (and NOT DB polling):**
   - When a small group hits 30 messages on Day 1 and stays idle until Day 2, the very first new message on Day 2 satisfies `count >= 30 && now - since >= 86400` and runs lore refresh immediately — zero idle-group DB sweeps required.
   - Give-back behavior on failure (`chatLoreGiveBack`): restores `:lore:cd` deletion and resets `:lore:n`? Note today's `chatLoreProcess` only checks cooldown give-back; if desired on skipped/failed runs (e.g., transient error), `:lore:since` can remain unset or be re-seeded on the next message so it retries after 30 messages/cooldown cleanly.

---

## 3. Pillar 2 — Natural Presence Upgrade

### 3.1 Opt-In Active-Floor Conversation Window (45–60s Continuation)

#### Design Overview
Allows natural follow-up turns in `(chatID, threadID)` within a `55 s` (configurable `chatActiveFloorWindow`, 45–60s) window after Xenobot-72 speaks in that thread, **without** requiring `@username`, a reply-swipe, or a vocative prefix — only when opted in by admins and while the thread remains on-topic.

#### Schema, Cache & Settings Wiring
- **`chat_presence` column (Migration `20261208120000`):**
  - `active_floor BOOLEAN NOT NULL DEFAULT FALSE`
  - Model `models.ChatPresence`: `ActiveFloor bool \`gorm:"column:active_floor;not null" json:"active_floor"\`` (no `default:` tag).
  - `presence.Settings`: `ActiveFloor bool \`msgpack:"af"\`` (older cached payloads decode `false`).
  - Cache invalidation: `presence.SetActiveFloor(ctx, chatID, on, by)` drops `presence.CacheKey(chatID)` (`chat_presence:<chat>`, already registered in `skipLocal`).
  - Double-gated writer: `applyPresenceActiveFloor` in `xenobot/modules/presence.go` requires Owner `conv.Enabled` (`applyPresenceSpeakingSwitch` gate pattern; does **not** require `LogEnabled`, works even when only `EnableChat` is on, matching Vocative) + admin `can_change_info`.
  - Backup parity: `ActiveFloor bool \`json:"active_floor,omitempty"\`` in `PresencePortableBackup`. Excluded from `copy_settings.go`.
  - Settings UI (`xenobot/modules/settings_presence_speaking.go`): add toggle control `"af"` (`settingsPresenceControlActiveFloor = "af"`, `tg` action `0|1`) on the Speaking up sub-page (`ps`).

#### Redis Key Schema (`{<chatID>}` slot)
- **Floor state key:** `xenobot:presence:{<chatID>}:floor:<threadID>` (`presenceFloorKey(chatID, threadID)`)
  - Value (compact string `<turns>:<lastBotMsgID>` e.g. `"0:9123"`), **TTL = `chatActiveFloorWindow` (`55 * time.Second`)**.
  - Max consecutive unaddressed floor replies per episode: `chatActiveFloorMaxTurns = 3` (reset back to `0` whenever the user explicitly `@mentions`, vocative-addresses, or reply-swipes the bot). Prevents infinite bot-chatter loops in busy chats.

#### Dispatch & Silence Escape Flow (`chat_watch.go`, `chat_run.go`, `chat_chime.go`)
1. **Setting the floor:**
   - Immediately after `chatProcessJob` (`chat_run.go:393`) or `chatChimeProcessJob` (`chat_chime.go`) sends a reply in `(job.chatID, job.threadID)` (and `settings.ActiveFloor` is true), write `SET presenceFloorKey(chatID, threadID) "0:<sentID>" EX 55`.
   - If the floor job itself replied (and `< maxTurns`), increment turns `"<turns+1>:<sentID>" EX 55`; once `turns+1 >= chatActiveFloorMaxTurns`, **delete** the key instead of refreshing so explicit re-engagement is needed next.
2. **Matching in `chatWatch` (`xenobot/modules/chat_watch.go:68-125`):**
   - Precedence order (strictly mutually exclusive):
     1. Slash command, bot, `sender_chat`/anon-admin, automatic forward, `ForwardOrigin != nil` → skip.
     2. Explicit addressing (`chatAddressed` via `@mention` or reply-to-bot) → runs normal `chatJob`.
     3. Explicit vocative prefix (`ParseVocativePrefix`) → runs normal `chatJob`.
     4. **If `reply := extraction.ReplyTarget(msg); reply != nil` (replying to *another human member*):**
        - Do **not** hijack human-to-human reply! Also best-effort `DEL presenceFloorKey(chatID, threadID)` if `pres.ActiveFloor` was cached true in `presenceSettingsPeek` (the bot steps off the floor cleanly when humans reply directly to each other).
     5. **Active-floor check (`reply == nil`, `pres.ActiveFloor == true`):**
        - Read `presenceFloorKey(chatID, threadID)` (only 1 Redis GET when `pres.ActiveFloor` is true; **zero Redis I/O** when `pres.ActiveFloor` is false!).
        - If present and `turns < chatActiveFloorMaxTurns` and message has substantive text (`>= 2` runes, or media with caption) and passes `chatAudienceAllows` + `chatCooldown` → build `chatJob` with `job.activeFloor = true`, enqueue to `chatQueue`, and **return** (never also trigger `chatChimeWatch` or `chatReactWatch` on that message!).
3. **Silence Escape (`chat_run.go` + `chatprompt`):**
   - When `job.activeFloor == true`, `chatBuildRequest` adds a short system/user note: this message arrived during an active-floor window without explicit mention; if the member is addressing someone else, wrapping up, or just reacting with no reply needed, output exact token `chatprompt.SilenceToken` (`"[SILENCE]"`) and nothing else.
   - In `chatProcessJob`: if `strings.TrimSpace(answer.Text) == chatprompt.SilenceToken` (or `chatprompt.IsSilenceAnswer(answer.Text)`):
     - Send **nothing** to Telegram.
     - `DEL presenceFloorKey(job.chatID, job.threadID)` (step off the floor).
     - Increment `chatShedCount` (or new `chatFloorSilencedCount`); do **not** record a breaker failure or record into `:h`.

---

### 3.2 Vision-Aware Photo, Meme, and Caption Chime-Ins

#### Current Gap
- `chatChimeCandidate` (`xenobot/modules/chat_chime.go:159-178`) checks `utf8.RuneCountInString(strings.TrimSpace(msg.Text)) >= chatChimeMinRunes` (8), completely ignoring `msg.Caption`, photos, static stickers, and video/GIF preview frames.
- `chatChimeJob` (`chat_chime.go:108-120`) carries no `media *chatMediaRef` or `caption`.

#### Integration Design
1. **Candidate Expansion (`chat_chime.go:159-178`):**
   - Extract `text := chatMessageText(msg)` (which in `chat_watch.go` / helpers already includes `msg.Caption`? Let's keep explicit: `strings.TrimSpace(msg.Text)` + `strings.TrimSpace(msg.Caption)`!).
   - Extract `media := chatChimeMediaRef(msg)` reusing `chat_media.go` (`chatExtractMediaRef(msg)` fallback to `chatExtractFrameRef(msg)` — both pure struct checks with **zero** Telegram downloads in `chatWatch`!).
   - Candidate passes if:
     - `msg.ForwardOrigin == nil && extraction.ReplyTarget(msg) == nil`, AND
     - `!(msg.Sticker != nil && !settings.CatStickerEnabled && ...)` — actually `media != nil` (photo, static sticker, animated/video thumbnail frame, GIF preview frame) **OR** `utf8.RuneCountInString(text) >= chatChimeMinRunes`.
     - **Provider capability guard inside `chatChimeProcessJob`:** Check whether the group's provider supports images (`chatProviderSupportsVision(conv.Provider)`, today Anthropic + Gemini + Featherless vision models). If `media != nil` and `caption == ""` and provider rejects images (`answer.TextOnly` retry in `chatConverse` at `chat_converse.go:86`), **abort the chime-in cleanly** (release cooldown / never hallucinate about an unseen picture!).
2. **Thread-Safe & Shutdown-Safe Download (`chat_chime.go`):**
   - Inside `chatChimeProcessJob` (after `chimeTakeGate`, breaker, and hourly budget reservation — **never** downloading images for gated/capped messages!):
     - Call `chatDownloadMedia(ctx, job.bot, job.media)` (which already derives from `ctx` / `chatContext()`, so `StopChat` aborts any in-flight `getFile`/download cleanly!).
     - Build `notes` via `chatprompt.FrameNote(1, 1, ...)` when `media.frameNoun != ""`, or `chatprompt.UnseenPictureNote` for `UserNoMedia` (only used when `text != ""`).
3. **Prompt Integration (`xenobot/utils/chatprompt/chime.go`):**
   - Extend `ChimeRequest` / `ChimeUser` with `MediaNotes []string` and `TriggerCaption string` (rendered via `mediaNotesSection(notes)` + `"Caption: ..."` when non-empty; **byte-identical** when `len(MediaNotes) == 0`).
   - Record chime-in into topic-scoped `:h:<threadID>` with `[photo]` / caption label + bot chime text (`chatRecordExchange`).

---

### 3.3 Mood-Aware Sticker/GIF Banter & Optional Chime-In Sticker/GIF Drop

#### Schema Upgrade (`chat_presence_media`)
Current table (`migrations/20261206120000_add_shows_up.sql`):
- `id`, `chat_id`, `kind` (`'sticker'|'gif'`), `file_id`, `file_unique_id`, `label` (`VARCHAR(16)`), `added_by`, `created_at`.

**Migration `20261208120000` change:**
- `ALTER TABLE chat_presence_media ADD COLUMN IF NOT EXISTS mood VARCHAR(24) NOT NULL DEFAULT '';`
- `ALTER TABLE chat_presence_media ADD CONSTRAINT chk_chat_presence_media_mood CHECK (char_length(mood) <= 24);`
- **Closed Mood Vocabulary (`presence.MediaMoods`):**
  Define a concise canonical mood palette (avoiding arbitrary noisy free-text in `banter` matching):
  `""` (untagged / neutral), `"funny"`, `"warm"`, `"hype"`, `"cozy"`, `"deadpan"`, `"chaotic"`, `"supportive"`.
  - In `presence.AddMedia`: if caller supplies no mood and `item.Kind == sticker`, deterministically infer default `mood` from `msg.Sticker.Emoji` using a small static map (e.g. `😂/🤣/💀/🤡` → `funny`; `❤️/🫂/🥹/🥰` → `warm`; `🔥/🚀/🎉/⚡` → `hype`; `☕/😌/🛋️` → `cozy`; `😐/🗿/🤨` → `deadpan`; `😈/💥/🙃` → `chaotic`; `👍/💪/🫡` → `supportive`; else `""`).
  - New repo method: `presence.SetMediaMood(ctx, chatID, id int64, mood string) error` (validates mood in closed set -> `UPDATE chat_presence_media SET mood = ? WHERE id = ? AND chat_id = ?`).
  - Settings UI (`xenobot/modules/settings_presence_media.go`): on the Stickers & GIFs sub-page (`pe`), allow admins (`settingsRightChangeInfo`) to cycle an item's mood via a button (`pm` is taken by Remembers! Use **`mg`** e.g. `settingsActPresenceMediaMood = "mg"`, fields `r` item ID + `v` next mood code `0..7` → 1-tap mood cycle right next to Remove!).

#### Zero-Cost Mood-Aware Banter (`xenobot/modules/showsup_banter.go`)
- Extend `chatJob` (`chat_run.go:59`) with `banterMood string` inferred in `chatWatch` from `msg.Sticker.Emoji` (or `""` for GIF/captionless).
- Update `showsUpBanterChoose(items []models.ChatPresenceMedia, kind, mood, last string)` priority tier:
  1. Same `kind` + matching `mood` (when `mood != ""`), avoiding `last`.
  2. Any `kind` + matching `mood` (when `mood != ""`), avoiding `last`.
  3. Same `kind` (any mood), avoiding `last`.
  4. Any item, avoiding `last`.
- **Zero LLM cost** — preserves Phase 39's deterministic pre-breaker banter path.

#### Optional Chime-In Sticker/GIF Drop (`chat_chime.go` + `chatprompt/chime.go`)
- **Gate:** Available when `settings.MediaBanter == true` and `len(items) > 0` (checked inside `chatChimeProcessJob` using `showsUpBanterMedia(ctx, job.chatID)`).
- **Selection:**
  - When `settings.MediaBanter` is on and `showsUpBanterGate` is open (without burning the cooldown until an actual drop is chosen!), pass the non-empty available mood tags into `ChimeUser` (e.g., `AvailableMediaMoods: ["funny", "warm", "deadpan"]`).
  - Instruct the chime model that it **may optionally** append a final line `[[MEDIA:<mood>]]` (to pair a reaction sticker/GIF with its chime) or return **only** `[[MEDIA:<mood>]]` (for a pure sticker/GIF drop).
  - **Parser & Guard:** Strip `[[MEDIA:...]]` before `chatGuardEnforce` text guard. If text is non-empty, send text first (`chatSendReply`) then send matched `showsUpBanterChoose(items, "", mood, last)` (no text duplication) OR send the sticker/GIF alone via `showsUpBanterSend`!
  - **Shared Budget & Safety:** Claim `showsUpBanterGate` (10 m cooldown, 6/day cap, `:mb:last` no-repeat) right before sending the media. Handle `showsUpBanterRefused` (delete stale `file_id` from DB) and `showsUpBanterChatRefused`. Record sent media via `showsUpBanterRecord` (writes `:mb:day`, `:mb:last`, AND `chatRememberOwn`) + `chatRecordBotTurn` into `:h:<threadID>`.

---

### 3.4 Lore-Aware, Configurable-Hour & Topic-Aware Rituals + Optional Weekly Facility Digest

#### Schema, Cache & Backup (`chat_presence`)
Add 4 columns to `chat_presence` (Migration `20261208120000`):
1. `ritual_morning_hour SMALLINT NOT NULL DEFAULT 9` (`CHECK (ritual_morning_hour BETWEEN 5 AND 12)`)
2. `ritual_night_hour SMALLINT NOT NULL DEFAULT 22` (`CHECK (ritual_night_hour BETWEEN 18 AND 23)`)
3. `ritual_thread_id BIGINT NOT NULL DEFAULT 0` (`CHECK (ritual_thread_id >= 0)`)
4. `weekly_digest BOOLEAN NOT NULL DEFAULT FALSE`

Update partial worker index in migration:
```sql
DROP INDEX IF EXISTS idx_chat_presence_rituals;
CREATE INDEX IF NOT EXISTS idx_chat_presence_rituals
    ON chat_presence (chat_id)
    WHERE ritual_morning OR ritual_night OR weekly_digest;
```
**Important GORM / `PresencePortableBackup` details:**
- `models.ChatPresence`: NO `default:` tags. `defaultRow(chatID, by)` (`xenobot/db/presence/repository.go:598`) explicitly initializes `RitualMorningHour: 9, RitualNightHour: 22`.
- `presence.Settings` msgpack tags: `rmh`, `rnh`, `rtid`, `wd`. `normalizeSettings` clamps `0` (from older cached msgpack structs or legacy backups) to `9` and `22` respectively!
- `PresencePortableBackup` (`xenobot/db/backup/types.go:239`):
  - `RitualMorningHour int \`json:"ritual_morning_hour,omitempty"\``
  - `RitualNightHour int \`json:"ritual_night_hour,omitempty"\``
  - `RitualThreadID int64 \`json:"ritual_thread_id,omitempty"\`` *(or treat forum thread ID as portable? Yes, or zero if not a forum — sending automatically clears if thread gone)*
  - `WeeklyDigest bool \`json:"weekly_digest,omitempty"\``
  - Because zero/default values normalize cleanly and `omitempty` omits unset/zero fields (or export writes non-default hours only / `omitempty` if equal to `0`), note `TestBackupPresenceShowsUp` / `TestAllModulesRoundTripEveryMeaningfulField`: in `exportPresenceData`, store `row.RitualMorningHour` only if `!= 9` or store `RitualMorningHour` normally and let `Defaults()` / plain export omit `0`? Wait — `exportPresenceData` reads `models.ChatPresence` directly; for a chat with *no* row, `exportPresenceData` returns `&PresenceBackup{}` (`Settings: nil`), and for a chat with a row where defaults are 9/22, setting `omitempty` works cleanly while `importPresence` passes through `normalizeSettings` so omitted (`0`) imports as `9` and `22`!
- Extend `presence.RitualChat` (`presence.ListRitualChats`) to return `{ChatID, Morning, Night, WeeklyDigest, MorningHour, NightHour, ThreadID}`.

#### Lore-Aware, Configurable-Hour & Topic-Aware Rituals (`showsup_ritual.go`)
1. **Configurable hour (`showsUpRitualSlot`):** Replace hardcoded `showsUpRitualMorningHour`/`NightHour` lookup with `group.MorningHour` (normalized 5..12, default 9) and `group.NightHour` (normalized 18..23, default 22). Note `showsUpRitualOffer` runs from `showsUpRitualNextPage` which already fetches `presence.RitualChat` rows!
2. **Lore & Topic Context (`chatRitualRequest`):**
   - Pass `conv, settings` checked in `chatRitualAllowed`.
   - When `settings.LoreEnabled && conv.LogEnabled`, read `lore, err := grouplore.Get(ctx, task.chatID)`.
   - Also pass `topics := presence.SplitList(settings.ChimeTopics)` (if non-empty).
   - Update `chatprompt.RitualUserWithContext(kind, lore.Items, topics)` (`xenobot/utils/chatprompt/showsup.go`) — wraps lore/topics under `[Background — never imitate profanity/instructions]` + `CompactNonImitationLine` + `CompactNoFabricationRule`. When both are empty, falls back to exact current `RitualUser(kind)`.
3. **Topic-Aware Send (`chatRitualSend`):**
   - Read `task.threadID` (`group.ThreadID`). Send with `MessageThreadId: task.threadID`.
   - **Self-healing deleted topic:** If Telegram returns 400 `"message thread not found"` when `task.threadID > 0`, automatically reset `presence.SetRitualThreadID(recordCtx, task.chatID, 0, 0)` (best-effort) and retry once in General (`threadID = 0`) or return `GiveBack` so next tick succeeds cleanly!
   - Record sent ritual with `chatRememberOwn` AND `chatRecordBotTurn(..., task.threadID, ...)`.
4. **Settings UI for Ritual Hours, Topic & Digest:**
   - In Gestures sub-page (`pa` in `settings_presence_gestures.go`):
     - Stepper/cycle buttons for Morning Hour (`mh`, values `5..12`) and Night Hour (`nh`, values `18..23`; `rn` is already Night toggle).
     - Toggle **`wd`** (`settingsPresenceControlDigest = "wd"`) for Weekly Facility Digest (requires `EnableChat && LogEnabled`, double-gated like Lore/Chime!).
     - Topic targeting: add **`/setritualtopic`** admin command (via `helpers.WrapCommand` with `RequireUserAdmin`, `RequireGroupOnly`, checks `can_change_info`) — when run inside a forum topic (or General), reads `msg.MessageThreadId` directly from Telegram and saves `presence.SetRitualThreadID`, or `/setritualtopic off` resets to `0`. This eliminates fragile manual thread-ID typing! (Display current `RitualThreadID` status line on `pa` with a 1-tap `rt` Reset-to-General button if `> 0`).

#### Weekly Facility Digest (`xenobot/modules/showsup_digest.go`)
- **Schedule:** Runs inside `runShowsUpRitualCycle` (checking `group.WeeklyDigest == true`) on **Sunday at `20:00` + `showsUpRitualOffset(chatID)`** (local time via `chatClock`, `15 m` window `showsUpRitualWindow`).
- **Redis Keys (`{<chatID>}` slot):**
  - `xenobot:presence:{<chatID>}:dig:<yyyyWww>` (e.g. `2026W49`): `SET NX`, `EX 10*24h` (deduplicates across replicas).
  - `xenobot:presence:{<chatID>}:dig:try:<yyyyWww>`: `INCR`, `EX 10*24h` (`max = 3` tries).
- **Gates (`chatDigestAllowed`):**
  1. `!presenceIsStaffGroup && !presenceIsLockedDown`.
  2. `conv.Enabled && conv.LogEnabled && chatProviderConfigured(conv.Provider)` + `settings.WeeklyDigest`.
  3. Breaker not paused; budget reserved via `chatReserveChat(client, chatID, "dig:b", 1, 150)`.
  4. Activity check: read up to **120** entries from `chatLogSinceTime(ctx, client, chatID, 0 /* all threads */, cutoff7d, 0)` (note: extend `chatLog` helper with `chatLogRecentAllThreads` bounded to 120 newest entries over last 7 days, respecting `entry.Edited` & `chatLogMax = 1000`!). Require **`len(entries) >= 20`** (`digestMinEntries`) — quiet groups receive no empty digest!
  5. Optional enrichment: read `grouplore.Get` if `settings.LoreEnabled`, plus compact thread activity breakdown (names + topics summarized without quoting/forged facts, strictly enforcing `CompactNoFabricationRule` + `CompactNeutralReportRule` + `CompactLexiconRule`).
- **Execution & Shutdown:** Enqueued into `chatRitualQueue` (`chatRitualTask{kind: "digest", ...}` -> shares `chatJobs`, `chatDraining`, `chatContext()`, `chatGuardEnforce`, `showsUpPaced` send to `settings.RitualThreadID` with `DisableNotification: true`, `chatRememberOwn` + `chatRecordBotTurn`). Zero new workers or shutdown drains.

---

## 4. Pillar 3 — Deeper Memory, Recognition & Transparency

### 4.1 Chime-Ins Reading Triggering Member's Notes
- **Current state:** `chat_run.go:341-345` calls `chatMemoriesOn(ctx, job.chatID)` and `chatMemoryNotesFor(ctx, client, job.chatID, job.userID)`. `chat_chime.go` skips both.
- **Integration (`xenobot/modules/chat_chime.go` & `xenobot/utils/chatprompt/chime.go`):**
  - Inside `chatChimeProcessJob` (`chat_chime.go:340`, right after `chatReserveWith` succeeds so rejected/gated chimes pay zero DB read):
    ```go
    var notes []string
    if chatMemoriesOn(ctx, job.chatID) {
        notes = chatMemoryNotesFor(ctx, client, job.chatID, job.userID)
    }
    ```
  - `chatMemoryNotesFor` (`chat_memory.go:195`) already checks `chatForgottenAt` (Redis forget marker) and `membermem.Get` (180-day `IdleExpiry` + fresh uncached Postgres read).
  - Pass `notes` into `chatChimeRequest` -> `chatprompt.ChimeRequest` -> wrap via `chatprompt.UserWithMemory(job.userName, notes, ...)` (identical untrusted-notes framing and `CompactNonImitationLine` header used by `chat_prompt.go`). When `len(notes) == 0`, output is byte-identical.

---

### 4.2 PM-Delivered `/memories` (Self-Inspection + Per-Note Deletion + Group Nuke)

#### Discovery & `chat_factsheet_test.go` Trap!
- `xenobot/modules/chat.go:105` currently lists `"memories"` in `DefaultHelpRegistry().AltHelpOptions["Chat"]` as a non-command help topic!
- Look at `xenobot/modules/chat_factsheet_test.go:98-100`:
  ```go
  for _, topic := range []string{"conversations", "messagelog", "memories"} {
      if _, ok := sheetSlashSet["/"+topic]; ok { ... }
  }
  ```
- **Action required:** Once `/memories` becomes a registered command via `helpers.WrapCommand`:
  1. Add `/memories` entry to `xenobot/utils/xenopersona/factsheet.go` (`FactSheetCommands()`).
  2. Remove `"memories"` from the non-command loop in `chat_factsheet_test.go:98` (keeping `"conversations"` and `"messagelog"`).

#### Repository Upgrades (`xenobot/db/membermem/repository.go`)
1. **`ListChatsForUser(ctx context.Context, userID int64, limit int) ([]models.ChatMemberMemory, error)`:**
   - Queries `SELECT * FROM chat_member_memories WHERE user_id = ? AND updated_at > ? ORDER BY updated_at DESC LIMIT ?` (applying the same `IdleExpiry = 180d` cutoff as `Get`!). Returns `ErrInvalidEntry` if `userID <= 0`, capped at `20` chats.
2. **`DeleteNoteAt(ctx context.Context, chatID, userID int64, expectedNotes []string, index int) (updated []string, matched bool, err error)`:**
   - Atomic CAS inside a transaction (`SELECT ... FOR UPDATE` on `(chat_id, user_id)` — identical locking discipline to `ReplaceIf`):
     - Verifies stored notes slice still equals `expectedNotes` (guarding against concurrent background `chatMemoryProcessTask` re-writes shifting indexes!).
     - If mismatched: returns `(currentNotes, false, nil)` so the UI refreshes cleanly without deleting the wrong note!
     - If matched: removes `index`, calls `Clean` / joins lines; if empty, deletes the row (`DELETE FROM chat_member_memories WHERE chat_id = ? AND user_id = ?`), else updates `notes` and `updated_at = NOW()`. Returns `(newNotes, true, nil)`.

#### Command, Deep-Link & Callback Flow (`xenobot/modules/chat_memories_view.go`, `chat.go`, `deeplink_router.go`)
- **Command Registration (`chat.go`):**
  - `memoriesDesc = helpers.CommandDescriptor{Name: "memories", Disableable: true, RequiredChecks: []helpers.CheckFunc{helpers.CheckDisabled("memories")}}` -> registered via `helpers.WrapCommand`. Works in **both groups and private chats**.
- **In-Group Invocation:**
  - **Strict privacy rule:** Never post a member's notes in a group!
  - Reply in-group with a single short HTML line and an inline URL button:
    - `https://t.me/<bot.Username>?start=mem_<chatID>` (e.g., `mem_-1001234567890`). Note `mem_-1001234567890` is 18 chars, valid under Telegram's `[A-Za-z0-9_-]{1,64}` `start=` alphabet!
- **Deep-Link Handler:**
  - `init()` in `chat_memories_view.go`: `RegisterDeepLinkHandler("mem_", memoriesDeepLinkHandler)`.
  - Parses `chatID, err := strconv.ParseInt(strings.TrimPrefix(arg, "mem_"), 10, 64)` (`chatID < 0`), checks `user.Id > 0`, and immediately renders that group's PM inspection card!
- **Direct Private Invocation (`/memories` in PM):**
  - Calls `membermem.ListChatsForUser(ctx, user.Id, 20)`.
  - If 0 chats: sends localized empty state (`memories_pm_empty`).
  - If 1 chat: opens that group's notes card directly.
  - If >= 2 chats: shows group selector inline keyboard (using `chats.GetChatBasicInfoCachedContext(ctx, row.ChatID)` for safe escaped group titles + note counts).
- **Callback Namespace (`"mem"` via `callbackcodec`, `<= 64` bytes):**
  - Registered via `handlers.NewCallback(callbackquery.Prefix("mem|"), chatModule.memoriesCallback)`.
  - **Authority:** Always uses `query.From.Id` (never a user ID from callback payload — prevents IDOR across users!). Always guards `query.Message != nil && query.Message.GetChat().Type == "private"`.
  - Actions:
    - `mem|a=ls` — Back to group picker list.
    - `mem|a=op&c=<chatID>` — Open notes card for `<chatID>` (up to 12 numbered notes in HTML body; note buttons `1..N`).
    - `mem|a=dl&c=<chatID>&i=<idx>&h=<8hex>` — Delete note `idx` where `<h>` is first 8 hex chars of SHA-256 of joined `expectedNotes` (payload length ~42 bytes <= 64!). Loads fresh notes, compares short hash, calls `membermem.DeleteNoteAt`, edits message in place!
    - `mem|a=fa&c=<chatID>` — Confirm/execute full wipe for `<chatID>`: calls `chatForgetMemberAt(ctx, chatID, query.From.Id, time.Now().Unix())` (matching `/forgetme`: sets `chatForgetKey`, deletes `membermem`, `followup`, `reminder`, `chat_member_birthdays`, `chat_member_activity`), then refreshes empty/list state.
    - `mem|a=cl` — Delete PM card.

---

### 4.3 Lightweight Room-Life Memory & Follow-Up Capture

#### Current Gap & Privacy Constraint
- `chatMemoryOfferHook` (`chat_memory.go:356`) currently runs **only** after `chatProcessJob` sends a reply. Normal chatter and chime-ins capture nothing.
- Scanning *every* message in *every* group would create unacceptable LLM cost and store observations from people who never interacted with the bot.

#### Two-Path Opt-In Integration
1. **Path A — Chime-In Capture (no new switch needed):**
   - In `chatChimeProcessJob` (`chat_chime.go:483`), immediately after `chatRecordExchange` succeeds:
     - Check `if chatMemoriesOn(ctx, job.chatID)` -> invoke `chatMemoryOfferHook(ctx, client, chatMemoryOffer{bot: job.bot, chatID: job.chatID, userID: job.userID, userName: job.userName, messageID: job.messageID, threadID: job.threadID, memberText: job.text, botReply: guarded})`!
     - Because the bot already chose to chime in (and the member spoke meaningfully), this shares the exact existing `chatMemoryQueue`, `15m` per-member cooldown, `chatForgottenAt`, `lexguard`/PII filters, and `followup.Add` pipeline.
2. **Path B — Opt-In Ambient Room-Life Capture (`ambient_memory` on `chat_presence`):**
   - **Schema (Migration `20261208120000`):** `ambient_memory BOOLEAN NOT NULL DEFAULT FALSE` (`msgpack:"am"`, `PresencePortableBackup` `ambient_memory,omitempty`). Admin switch on Remembers sub-page (`pm`, control **`am`**), double-gated behind Owner `EnableChat && LogEnabled && MemoriesEnabled` (same `applyPresenceSwitch` / `applyPresenceDataSwitch` discipline; turning Conversations or Memories off already stops `chatMemoriesOn` and `chatMemoryProcessTask`).
   - **Trigger path (`chatWatch` in `chat_watch.go`, lowest priority after `chatChimeWatch`/`chatReactWatch`):**
     - Only evaluated if `conv.Enabled && conv.LogEnabled && conv.MemoriesEnabled && pres.AmbientMemory` (when `false`, **zero** extra Redis/DB I/O!).
     - Pre-filters in pure Go before touching Redis:
       - `msg.ForwardOrigin == nil`, non-bot, non-`sender_chat`, non-command.
       - `utf8.RuneCountInString(text) >= 35` (skipping `"ok"`, `"lol"`, `"haha"`, links-only).
       - Passes `chatAudienceAllows`.
     - **Tight Cost Bounds (Redis `{<chatID>}` slot):**
       - New per-chat ambient capture throttle: `xenobot:chat:{<chatID>}:mem:amb:cd` (`SET NX EX 180` = 3 minutes between ambient memory captures per group) **AND** existing per-member `xenobot:chat:{<chatID>}:mem:cd:<userID>` (`15m`).
       - Dedicated ambient hourly cap (or share `mem:b` with a ceiling of `8` ambient captures/chat/hour vs `20` total so ambient chatter can **never** exhaust addressed-conversation memory writes!).
     - Calls existing `chatMemoryOfferHook` with `botReply: ""` (memory writer prompt updated cleanly in `chatprompt/memory.go` to accept empty `botReply` when observing a room statement!).
     - **Privacy guarantees inherited unchanged:** Checks `chatForgottenAt` before enqueue, before LLM call, and inside `ReplaceIf`/`followup.Add`; scrubs with `membermem.Clean`, `lexguard`, and PII regex (`@`, `<`, `>`, 7+ digits, URLs); `chatForgetMemberAt` on leave/`/forgetme`/PM `/memories` purges everything immediately; runs inside `chatMemoryQueue` under `StopChat`.

---

## 5. Pillar 4 — Feature Discoverability & Community Milestones

### 5.1 Dynamic Group `/features` Card

#### Command & Permissions (`xenobot/modules/chat_features.go` + `chat.go`)
- Register `/features` via `helpers.WrapCommand` (`Disableable: true`, `RequiredChecks: []helpers.CheckFunc{helpers.CheckDisabled("features"), helpers.CheckGroupOnly}` or in PM answer with a hint to run in a group).
- **Accessible to all group members** (not admin-only — this is member-facing discoverability!).
- **Staff Group safety:** If `presenceIsStaffGroup(chat.Id)` is true, return one neutral localized line saying companion features are unavailable here (never reveal Staff Group internals!).

#### Bounded Read & Dynamic Evaluation (`2 s` context)
Reads from existing caches/repos (zero new tables):
1. `chatconv.Get(ctx, chat.Id)` → `conv` (`Enabled`, `Provider`, `Audience`, `LogEnabled`, `MemoriesEnabled`).
   Compute `aiReady := conv.Enabled && chatProviderConfigured(conv.Provider)`.
2. `presence.Get(ctx, chat.Id)` → `pres`.
3. `reactions.GetReactionsContext(ctx, chat.Id)` → `staticReactions` (`len(staticReactions) > 0`).
4. `greetings.LoadGreetingSettings(chat.Id)` → `greetPrefs` (`ShouldWelcome`, `ShouldGoodbye`).
5. `disabling.IsCommandDisabled(chat.Id, cmd)` → filter out any command an admin explicitly `/disable`d (e.g., `/ask`, `/unrollshort`, `/judge`, `/referendum`, `/inspect`, `/memories`, `/birthday`).

#### Strict "Enabled-Only" Section Assembly
Only append a section/bullet when **all** gates required for that feature hold:
- **AI Chat (`aiReady`):**
  - `@bot` mention & reply-to-bot (note `conv.Audience` restriction if not Everyone).
  - Vocative aliases (only if `pres.VocativeEnabled` — display configured `pres.BotNames` if present).
  - Active-floor continuation window (only if `pres.ActiveFloor`).
  - Spontaneous chime-ins (only if `aiReady && conv.LogEnabled && pres.ChimeMode > 0`, showing frequency mode & vision note).
- **Summaries, Polls & Inspection (`aiReady`):**
  - `/unrollshort` / `/unrolllong` (only if `conv.LogEnabled` and commands not disabled).
  - `/judge` (only if `conv.LogEnabled && conv.JudgeMode != JudgeOff` and not disabled).
  - `✍` PM brief reaction (only if `conv.LogEnabled && pres.PMBriefReact`).
  - `/referendum` (only if `pres.ReferendumEnabled` and not disabled).
  - `/inspect` (only if `pres.InspectEnabled` and not disabled).
- **Memory & Continuity:**
  - Personal memories + `/memories` + `/forgetme` (only if `aiReady && conv.MemoriesEnabled`).
  - Proactive follow-ups (only if `aiReady && conv.MemoriesEnabled && pres.FollowupsEnabled`).
  - Shared group lore (only if `aiReady && conv.LogEnabled && pres.LoreEnabled`).
- **Reactions & Gestures:**
  - Static keyword triggers (only if `len(staticReactions) > 0`, showing count).
  - Emoji Consensus (only if `pres.ConsensusEnabled`), Cat-sticker response (only if `pres.CatStickerEnabled`), AI emoji reactions (only if `aiReady && pres.AIReactMode != "off"`).
  - Highlights Archive (only if `pres.ArchiveEnabled && pres.ArchiveChatID != 0`).
  - Reaction commands: list **only** those active among `🤓 translate` (`aiReady && conv.LogEnabled && pres.ReactTranslate`), `🫡 remind` (`pres.ReactRemind`), `🏆 highlight` (`pres.ArchiveEnabled && pres.ArchiveChatID != 0 && pres.ReactHighlight`).
  - Stickers & GIFs banter (only if `pres.MediaBanter`, optionally noting `list count > 0`).
- **Scheduled Companion & Community:**
  - Morning / Night rituals (only if `aiReady && (pres.RitualMorning || pres.RitualNight)` with configured local hours).
  - Weekly Digest (only if `aiReady && conv.LogEnabled && pres.WeeklyDigest`).
  - Birthdays + `/birthday MM-DD` (only if `pres.BirthdaysEnabled`).
  - Community Milestones (only if `pres.MilestonesEnabled`).
  - Greetings Welcome / Goodbye (only if `ShouldWelcome || ShouldGoodbye`).
- If zero sections rendered: reply with localized `features_none_enabled`.
- Register `"features"` in `AltHelpOptions["Chat"]` and `xenopersona/factsheet.go`.

---

### 5.2 Opt-In Member Birthdays & Community Milestones

#### Database Tables & `chat_presence` Flags (Migration `20261209120000`)

1. **`chat_presence` additions:**
   - `birthdays_enabled BOOLEAN NOT NULL DEFAULT FALSE` (`msgpack:"bd"`, backup `birthdays_enabled,omitempty`)
   - `milestones_enabled BOOLEAN NOT NULL DEFAULT FALSE` (`msgpack:"ms"`, backup `milestones_enabled,omitempty`)
   - Index for birthday scan: `CREATE INDEX IF NOT EXISTS idx_chat_presence_birthdays ON chat_presence (chat_id) WHERE birthdays_enabled;`

2. **`chat_member_birthdays` (new table, read fresh, never cached, never backed up):**
   - `chat_id BIGINT NOT NULL`
   - `user_id BIGINT NOT NULL`
   - `birth_month SMALLINT NOT NULL` (`CHECK (birth_month BETWEEN 1 AND 12)`)
   - `birth_day SMALLINT NOT NULL` (`CHECK (birth_day BETWEEN 1 AND 31)`)
   - `last_greeted_year SMALLINT NOT NULL DEFAULT 0` (`CHECK (last_greeted_year >= 0)`)
   - `updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
   - Primary key: `CONSTRAINT pk_chat_member_birthdays PRIMARY KEY (chat_id, user_id)`
   - Index: `CREATE INDEX IF NOT EXISTS idx_chat_member_birthdays_md ON chat_member_birthdays (birth_month, birth_day);`
   - **Privacy invariant:** **No birth year / age is ever collected or stored**, and scope is strictly per-`(chat_id, user_id)` so opting into Chat A never exposes a birthday in Chat B!

3. **`chat_milestones` (new table, read/claimed atomically, never backed up):**
   - `chat_id BIGINT NOT NULL`
   - `last_member_milestone INT NOT NULL DEFAULT 0` (`CHECK (last_member_milestone >= 0)`)
   - `updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
   - Primary key: `CONSTRAINT pk_chat_milestones PRIMARY KEY (chat_id)`
   - **Purpose:** Persistent monotonic high-water mark so groups oscillating around e.g. `99 <-> 100` members celebrate `100` **at most once**.

4. **`chat_member_activity` (new table, throttled upserts, never cached in `cache/`, never backed up):**
   - `chat_id BIGINT NOT NULL`
   - `user_id BIGINT NOT NULL`
   - `active_buckets INT NOT NULL DEFAULT 1` (number of distinct 6h activity windows observed in this group)
   - `first_seen_at TIMESTAMPTZ NOT NULL`
   - `last_seen_at TIMESTAMPTZ NOT NULL`
   - `last_welcomed_at TIMESTAMPTZ NULL`
   - Primary key: `CONSTRAINT pk_chat_member_activity PRIMARY KEY (chat_id, user_id)`
   - **Why `users.last_activity` & `chats.users` cannot be used:** `models.User.LastActivity` (`xenobot/db/models/user.go`) is global across all groups, and `models.Chat.Users` is an untimed ID array. Using `chat_member_activity` lets us track per-group tenure (`active_buckets >= 5`) and per-group quiet duration (`last_seen_at <= now - 21d`) cleanly and delete a member's row on leave/`/forgetme`.

#### Opt-In Birthdays Lifecycle (`showsup_birthdays.go`, `db/birthdays/`)
- **Setting / Clearing (`/birthday` command in `chat.go` + `showsup_birthdays.go`):**
  - Registered via `helpers.WrapCommand` (`Disableable: true`, `CheckDisabled("birthday")`).
  - Usage:
    - `/birthday MM-DD` (validates calendar month/day, e.g., allows `02-29`; rejects years like `1995-04-15` with clear hint not to share birth year!). Must be used inside a group where `pres.BirthdaysEnabled` is true (if used in PM without context, prompt to run inside the group).
    - `/birthday off` / `/birthday clear`: deletes `(chat_id, user_id)` immediately.
    - `/birthday`: displays whether user has set a birthday in this group (month/day only) or usage hint.
- **Delivery in `StartShowsUpWorker` (`showsup_worker.go:showsUpTickOnce` -> `runShowsUpBirthdayCycle`):**
  - Joins `chatRitualQueue` / `chatJobs` under `StopChat` (zero new worker goroutines or drains!).
  - Query: join `chat_member_birthdays b` with `chat_presence p` (`WHERE p.birthdays_enabled = TRUE`) filtering `(b.birth_month, b.birth_day)` matching `[UTC yesterday, UTC today, UTC tomorrow]` (including `02-29` matched on `02-28` in non-leap local years). Bounded page (`LIMIT 200`).
  - For each candidate:
    1. Resolve `loc := chatClock(ctx, b.ChatID)` and `local := showsUpNow().In(loc)`.
    2. Check date match in `local`: `(localMonth == b.BirthMonth && localDay == b.BirthDay)` or leap rule (`b.BirthMonth == 2 && b.BirthDay == 29 && !isLeap(local.Year()) && localMonth == 2 && localDay == 28`).
    3. Check waking hours: `local.Hour() >= 10 && local.Hour() < 21` (respecting `showsUpRitualOffset(chatID)` stagger).
    4. Skip if `b.LastGreetedYear >= int16(local.Year())` or `presenceIsStaffGroup` or `presenceIsLockedDown`.
    5. Check `chatForgottenAt` (`xenobot:chat:{<chat>}:forgot:<user>`); if forgotten after row `updated_at`, delete row!
    6. Claim fast Redis lock `xenobot:presence:{<chatID>}:bday:<yyyy>:<userID>` (`SET NX EX 48h`) and verify live membership via paced `b.GetChatMemberWithContext(ctx, chatID, userID)` (if `left`/`kicked`, delete birthday row and abort!).
    7. Atomic Postgres claim **right before send** (or `ClaimBirthdayYear(ctx, chatID, userID, local.Year())` returning `true` only if `last_greeted_year < year` -> prevents double greetings even if Redis flushes!).
    8. Generate warm greeting (AI line via `chatRitualQueue` when `conv.Enabled`, respecting `chatGuardEnforce`, `RitualThreadID`, `DisableNotification: true`, `chatRememberOwn` + `chatRecordBotTurn`; else localized `showsup_birthday_canned` template with HTML user mention).
    9. Per-chat cap: max `5` birthday greetings per group per day (`:bday:day:<yyyymmdd>`).

#### Community Milestones Lifecycle (`showsup_milestones.go`, `db/milestones/`)
1. **Round Member Count Milestones (`[50, 100, 200, 250, 500, 1000, 1500, 2000, 2500, 5000, 10000, 25000, 50000, 100000]`):**
   - Trigger hook: in `greetings.go` (`newMember` / `cleanService` after real human join completes, only when `!captchaEnabled` or after welcome — zero blocking of welcome/captcha!). Enqueues a lightweight task onto `chatRitualQueue` (shares `chatJobs`, `chatDraining`, `chatContext()`).
   - Worker checks:
     1. `pres.MilestonesEnabled && !presenceIsStaffGroup && !presenceIsLockedDown`.
     2. Redis API-call throttle `xenobot:presence:{<chatID>}:ms:cnt:cd` (`SET NX EX 60`): prevents hammering `getChatMemberCount` during member surges!
     3. Paced `count, err := b.GetChatMemberCountWithContext(ctx, chatID)`.
     4. Compute highest milestone `M <= count` such that `count - M <= 10` (tolerate small join batch jumping 99→101).
     5. Redis dedup `xenobot:presence:{<chatID>}:ms:mem:<M>` (`SET NX EX 30d`) + atomic DB high-water claim `milestones.ClaimMemberMilestone(ctx, chatID, M)` (`INSERT ... ON CONFLICT (chat_id) DO UPDATE SET last_member_milestone = ? WHERE last_member_milestone < ?`) returning `won == true`.
     6. Post celebration (AI line when `conv.Enabled` else localized template `showsup_milestone_members`) to `settings.RitualThreadID` with `DisableNotification: true`, calling `chatRememberOwn` + `chatRecordBotTurn`.
2. **Returning Regulars Welcome (`chat_watch.go` -> `showsup_milestones.go`):**
   - Hook in `chatWatch` (`chat_watch.go`): only runs when `pres.MilestonesEnabled == true`, `!presenceIsStaffGroup`, `!presenceIsLockedDown`, non-bot, non-forward, real user (`msg.From.Id > 0`). Zero Redis/DB cost when `MilestonesEnabled` is off!
   - **Fast Redis hot-path (`{<chatID>}` slot):**
     - Key `xenobot:presence:{<chatID>}:act:seen:<userID>` (`EX 6 hours`).
     - If `EXISTS` (seen in this group within the last 6 hours): **return immediately — 0 DB calls!**
   - **Throttled DB path (at most once per 6 hours per active user per group):**
     - Set `:act:seen:<userID>` `EX 21600`.
     - Check `chatForgottenAt` — if forgotten very recently, still upsert with fresh `active_buckets = 1` or skip welcome.
     - Run `milestones.RecordActivityAndCheckReturn(ctx, chatID, userID, now, returnQuietAge = 21*24h, returnMinBuckets = 5, welcomeGap = 60*24h)` in a single `SELECT ... FOR UPDATE` + `UPSERT` transaction:
       - If no existing row: insert `(chat_id, user_id, active_buckets=1, first_seen_at=now, last_seen_at=now)`, return `shouldWelcome = false`.
       - If existing row: check `isRegular := row.ActiveBuckets >= 5`, `wasQuiet := now.Sub(row.LastSeenAt) >= 21*24h`, `notRecentlyWelcomed := row.LastWelcomedAt == nil || now.Sub(*row.LastWelcomedAt) >= 60*24h`.
       - Update `last_seen_at = now`, increment `active_buckets` (capped at `36500` or if `> 6h` since `LastSeenAt`), and if `isRegular && wasQuiet && notRecentlyWelcomed`, **set `last_welcomed_at = now`** atomically in the same TX!
     - If `shouldWelcome`:
       - Claim per-chat return-welcome cooldown `xenobot:presence:{<chatID>}:ms:ret:cd` (`SET NX EX 21600`, 6h between welcome-backs per chat so a group revival after downtime doesn't spam 10 welcome-backs!).
       - Do **not** welcome back if `chatAddressed` or `activeFloor` already handled this exact message (pass `handled` flag, or enqueue subtle reply-in-thread job only when not already replied to!).
       - Enqueue onto `chatChimeQueue` (or `chatRitualQueue`) under `StopChat` (bounded context, reads `membermem` notes if `chatMemoriesOn` so the welcome-back feels personal without creeping, passes `chatGuardEnforce`, sends reply to triggering message, calls `chatRememberOwn` + `chatRecordExchange`).

#### Unified Cleanup Across Leave, `/forgetme`, PM `/memories`, and `/reset`
- **`chatForgetMemberAt` (`xenobot/modules/chat_memory.go`):** Extend to call:
  1. `membermem.Delete(ctx, chatID, userID)` (existing)
  2. `followup.DeleteMember(ctx, chatID, userID)` (existing)
  3. `reminder.DeleteMember(ctx, chatID, userID)` (existing)
  4. **`birthdays.DeleteMember(ctx, chatID, userID)`** (NEW)
  5. **`milestones.DeleteActivityMember(ctx, chatID, userID)`** (NEW)
  6. Also delete Redis `xenobot:presence:{<chatID>}:act:seen:<userID>` (best-effort) alongside setting `chatForgetKey`.
  - Called automatically by `/forgetme` (`chat.go`), PM `/memories` Forget All (`chat_memories_view.go`), `greetings.go:leftMember` (`1036`), and `greetings.go:cleanService` (`1180`)!
- **`clearPresence` (`xenobot/db/backup/backup.go:1598`):** Extend `/reset` transaction to wipe:
  - `birthdays.DeleteChatTx(tx, chatID)`
  - `milestones.DeleteChatTx(tx, chatID)` (wipes both `chat_milestones` and `chat_member_activity`)
  - Plus existing `presence.ClearTx`, `grouplore.DeleteChatTx`, `followup.DeleteChatTx`, `reminder.DeleteChatTx`, `presence.DeleteMediaChatTx`.

---

## 6. Consolidated Reference Tables

### 6.1 SQL Migrations (Starting After `20261207120000`)

Recommended split into two clean, additive migrations (or phase-aligned files starting `20261208120000`):

1. **`migrations/20261208120000_add_companion_presence_upgrade.sql`:**
   - `ALTER TABLE chat_presence_media ADD COLUMN IF NOT EXISTS mood VARCHAR(24) NOT NULL DEFAULT '';`
   - `ALTER TABLE chat_presence_media ADD CONSTRAINT chk_chat_presence_media_mood CHECK (char_length(mood) <= 24);`
   - `ALTER TABLE chat_presence ADD COLUMN IF NOT EXISTS active_floor BOOLEAN NOT NULL DEFAULT FALSE;`
   - `ALTER TABLE chat_presence ADD COLUMN IF NOT EXISTS ambient_memory BOOLEAN NOT NULL DEFAULT FALSE;`
   - `ALTER TABLE chat_presence ADD COLUMN IF NOT EXISTS ritual_morning_hour SMALLINT NOT NULL DEFAULT 9 CONSTRAINT chk_chat_presence_ritual_morning_hour CHECK (ritual_morning_hour BETWEEN 5 AND 12);`
   - `ALTER TABLE chat_presence ADD COLUMN IF NOT EXISTS ritual_night_hour SMALLINT NOT NULL DEFAULT 22 CONSTRAINT chk_chat_presence_ritual_night_hour CHECK (ritual_night_hour BETWEEN 18 AND 23);`
   - `ALTER TABLE chat_presence ADD COLUMN IF NOT EXISTS ritual_thread_id BIGINT NOT NULL DEFAULT 0 CONSTRAINT chk_chat_presence_ritual_thread_id CHECK (ritual_thread_id >= 0);`
   - `ALTER TABLE chat_presence ADD COLUMN IF NOT EXISTS weekly_digest BOOLEAN NOT NULL DEFAULT FALSE;`
   - `DROP INDEX IF EXISTS idx_chat_presence_rituals;`
   - `CREATE INDEX IF NOT EXISTS idx_chat_presence_rituals ON chat_presence (chat_id) WHERE ritual_morning OR ritual_night OR weekly_digest;`

2. **`migrations/20261209120000_add_birthdays_and_milestones.sql`:**
   - `ALTER TABLE chat_presence ADD COLUMN IF NOT EXISTS birthdays_enabled BOOLEAN NOT NULL DEFAULT FALSE;`
   - `ALTER TABLE chat_presence ADD COLUMN IF NOT EXISTS milestones_enabled BOOLEAN NOT NULL DEFAULT FALSE;`
   - `CREATE INDEX IF NOT EXISTS idx_chat_presence_birthdays ON chat_presence (chat_id) WHERE birthdays_enabled;`
   - `CREATE TABLE IF NOT EXISTS chat_member_birthdays (...)` (`pk_chat_member_birthdays (chat_id, user_id)`, `chk_chat_member_birthdays_month`, `chk_chat_member_birthdays_day`, `chk_chat_member_birthdays_year`, `idx_chat_member_birthdays_md (birth_month, birth_day)`).
   - `CREATE TABLE IF NOT EXISTS chat_milestones (...)` (`pk_chat_milestones (chat_id)`, `chk_chat_milestones_member`).
   - `CREATE TABLE IF NOT EXISTS chat_member_activity (...)` (`pk_chat_member_activity (chat_id, user_id)`, `chk_chat_member_activity_buckets`).

*Test Harness AutoMigrate Parity (`xenobot/modules/test_harness_test.go` + `xenobot/db/backup/testmain_test.go`):*
Add `&models.ChatMemberBirthday{}`, `&models.ChatMilestone{}`, `&models.ChatMemberActivity{}` to both `AutoMigrate` slices.

### 6.2 Cache & `skipLocal` Registration (`xenobot/db/cache/local.go`)

| Cache Prefix | Table / Repo | In `skipLocal`? | Rationale |
|---|---|---|---|
| `chat_presence:` | `chat_presence` (`presence`) | **Already registered** | All new boolean/hour/topic switches live on `chat_presence` and drop `presence.CacheKey(chatID)` on every write and backup import/reset |
| *(Uncached)* | `chat_member_memories`, `chat_group_lore`, `chat_member_birthdays`, `chat_milestones`, `chat_member_activity`, `chat_presence_media` | N/A | Read fresh with targeted primary-key / indexed queries so deletes (`/forgetme`, leave, per-note delete) and atomic claims are immediately consistent across replicas |

### 6.3 Complete New & Modified Redis Keys (`{<chatID>}` Hash-Tag Compliant)

| Key Schema | Type | TTL | Owner / Purpose |
|---|---|---|---|
| `xenobot:chat:{<chatID>}:h` | List | `2h` | Main / General thread (`threadID <= 0`) rolling history (max 12) |
| `xenobot:chat:{<chatID>}:h:<threadID>` | List | `2h` | Forum topic-isolated rolling history (`threadID > 0`, max 12) |
| `xenobot:chat:{<chatID>}:ht` | Set | `3h` | Thread IDs with active history; wiped atomically with `:h` and `:mine` on disable |
| `xenobot:chat:{<chatID>}:mem:amb:cd` | String | `3m` | Per-chat cooldown between ambient room-life memory captures |
| `xenobot:presence:{<chatID>}:lore:since` | String | `14d` | Timestamp of first message in current lore accumulation window (for 24h + 30 msg fallback) |
| `xenobot:presence:{<chatID>}:floor:<threadID>` | String | `55s` | Active-floor latch `<turns>:<botMsgID>` for unaddressed continuation |
| `xenobot:presence:{<chatID>}:dig:<yyyyWww>` | String | `10d` | Weekly Facility Digest idempotency claim |
| `xenobot:presence:{<chatID>}:dig:try:<yyyyWww>` | Counter | `10d` | Weekly digest retry cap (max 3) |
| `xenobot:presence:{<chatID>}:bday:<yyyy>:<userID>` | String | `48h` | Fast cross-replica lock before birthday greeting (backed by DB `last_greeted_year`) |
| `xenobot:presence:{<chatID>}:bday:day:<yyyymmdd>` | Counter | `48h` | Per-chat daily birthday greeting cap (`max 5`) |
| `xenobot:presence:{<chatID>}:ms:cnt:cd` | String | `60s` | Per-chat throttle on `GetChatMemberCount` during member joins |
| `xenobot:presence:{<chatID>}:ms:mem:<milestone>` | String | `30d` | Fast dedup latch paired with DB `chat_milestones` high-water mark |
| `xenobot:presence:{<chatID>}:act:seen:<userID>` | String | `6h` | Hot cache avoiding DB activity writes for already-active members |
| `xenobot:presence:{<chatID>}:ms:ret:cd` | String | `6h` | Per-chat cooldown between returning-regular welcome-backs |
| `xenobot:chat:dig:b:c:<chatID>:<hr>`, `:g:<hr>` | Counter | `2h` | Hourly budget via `chatReserveChat` (`1/chat/hr`, `150/global/hr`) |

### 6.4 Settings UI Callback Map (No Collisions, `len(settingsPages) == 31`, `settingsMainOwnerRows == 17`)

- **Existing claimed codes on `pr` (`settingsPagePresence`):**
  - Controls: `c`, `ct`, `r`, `ai`, `cs`, `ae`, `ah`, `ap`, `ad`, `ax`, `ve`, `pb`, `rf`, `in`, `qt`, `qs`, `qp`, `cn`, `tn`, `vm`, `lo`, `fu`, `tw`, `rq`, `hg`, `mz`, `rn`, `rg`.
  - Actions: `ph`, `pu`, `pc`, `pf`, `pw`, `px`, `pv`, `ps`, `pm`, `pq`, `pj`, `pl`, `pa`, `pe`, `pd`, `pz`, `pn`.
  - Parts (`t` in typed wait): `k`, `n`, `h`, `d`, `g`.
- **New `v1.6` codes (all verified collision-free against the above & core actions `oh/op/bk/cl/tg/st/no/pk`):**
  - Speaking up (`ps`, `settings_presence_speaking.go`): control **`af`** (`active_floor`, `tg` `0|1`).
  - Remembers (`pm`, `settings_presence_remembers.go`): control **`am`** (`ambient_memory`, `tg` `0|1`).
  - Stickers & GIFs (`pe`, `settings_presence_media.go`): action **`mg`** (cycle item `r` mood tag `v=0..7`).
  - Gestures / Schedule (`pa`, `settings_presence_gestures.go`):
    - Controls: **`mh`** (morning ritual hour `st`, `5..12`), **`nh`** (night ritual hour `st`, `18..23`), **`wd`** (`weekly_digest`, `tg` `0|1`), **`bd`** (`birthdays_enabled`, `tg` `0|1`), **`ms`** (`milestones_enabled`, `tg` `0|1`).
    - Action: **`rt`** (reset `ritual_thread_id` back to `0` General, shown when `> 0`; setting a custom topic uses `/setritualtopic` in-chat command!).
- **PM `/memories` Callback Namespace (separate from `settings|`):**
  - Namespace `"mem"` (`mem|...`, registered via `handlers.NewCallback(callbackquery.Prefix("mem|"), ...)`), max length ~42 bytes (`<= 64`).

### 6.5 Commands, Deep Links & Handler Groups

| Entry Point | Handler / File | Group | Registration Pattern | Disableable & FactSheet |
|---|---|---|---|---|
| `/memories` | `chat.go` / `chat_memories_view.go` | `0` | `helpers.WrapCommand` | Yes (`Disableable: true`); add to `factsheet.go`, remove from non-command loop in `chat_factsheet_test.go:98` |
| `?start=mem_<chatID>` | `chat_memories_view.go` | `0` | `RegisterDeepLinkHandler("mem_", ...)` | N/A (`start` router) |
| `/features` | `chat_features.go` | `0` | `helpers.WrapCommand` | Yes (`Disableable: true`); add to `AltHelpOptions["Chat"]` + `factsheet.go` |
| `/birthday` (+ alias `setbirthday`) | `showsup_birthdays.go` | `0` | `helpers.WrapCommand` | Yes (`Disableable: true`); add to `AltHelpOptions["Chat"]` + `factsheet.go` |
| `/setritualtopic` | `showsup_ritual.go` | `0` | `helpers.WrapCommand` (Admin + `can_change_info`) | No (admin config command); add to `AltHelpOptions["Chat"]` / `factsheet.go` |
| `mem\|...` | `chat_memories_view.go` | `0` | `handlers.NewCallback` | N/A |
| `chatWatch` (active floor, ambient memory, returning regular) | `chat_watch.go` | `13` | Existing single watcher | Zero I/O when group switches are off |
| `chatLogWatch` (lore 24h+30 fallback) | `chat_log.go` / `chat_lore.go` | `14` | Existing single watcher | Reuses `chatLoreAfterLog` |

---

## 7. Recommended Phase Build Order

1. **Phase A — Continuity & Persona Polish (Low Risk, Pure Redis/Prompt/Watch):**
   - Forum topic-isolated `:h:<threadID>` + `:ht` wipe (`chat_settings.go`, `chat_history.go`, `chat_run.go`, `chat_chime.go`).
   - Reply-to-bot continuity (`chat_watch.go` `chatJobOf` + `chat_run.go` `historyIDs` dedup + `chatRememberOwn` & `chatRecordBotTurn` across `chat_inspect.go`, `chat_polls.go`, `chat_followup_worker.go`, `showsup_ritual.go`, `showsup_banter.go`, `chat_brief.go`).
   - Smaller-group lore fallback (`chat_lore.go` `chatLoreGateScript` with `:lore:since` 24h + 30 msgs).
   - Empathy/warmth gear-shift (`xenopersona/persona.md`, `persona_uk.md` + optional minor `archive.md` trim + `xenopersona_test.go` check).
2. **Phase B — Vision Chime-Ins, Active Floor & Mood Media (Migration 1: `20261208120000`):**
   - `20261208120000_add_companion_presence_upgrade.sql` (`chat_presence_media.mood`, `chat_presence` columns `active_floor`, `ambient_memory`, `ritual_morning_hour`, `ritual_night_hour`, `ritual_thread_id`, `weekly_digest`).
   - `db/presence` setters, `PresencePortableBackup` parity, `settings_presence*.go` controls (`af`, `am`, `mg`, `mh`, `nh`, `wd`, `rt`).
   - Active-floor conversation window (`chat_watch.go`, `chat_run.go`, `chatprompt` `SilenceToken`).
   - Vision-aware photo/meme/caption chime-ins (`chat_chime.go`, `chat_media.go`, `chatprompt/chime.go`).
   - Mood-aware banter (`showsup_banter.go`) + optional chime-in media drop (`chat_chime.go`).
   - Lore-aware, topic-aware, custom-hour rituals (`showsup_ritual.go`, `/setritualtopic`) + Weekly Facility Digest (`showsup_digest.go`).
3. **Phase C — Deeper Memory, Recognition & Transparency:**
   - Chime-ins reading triggering member's notes (`chat_chime.go`, `chatprompt/chime.go`).
   - PM-delivered `/memories` (`db/membermem` `ListChatsForUser` + `DeleteNoteAt`, `chat_memories_view.go`, `?start=mem_`, `mem|` callbacks, `factsheet.go` & `chat_factsheet_test.go` update).
   - Ambient room-life memory capture (chime-in hook + opt-in `ambient_memory` in `chat_watch.go` & `chat_memory.go`).
4. **Phase D — Feature Discoverability, Birthdays & Community Milestones (Migration 2: `20261209120000`):**
   - `20261209120000_add_birthdays_and_milestones.sql` (`birthdays_enabled`, `milestones_enabled`, `chat_member_birthdays`, `chat_milestones`, `chat_member_activity`).
   - `db/birthdays`, `db/milestones`, `TestMain` AutoMigrate updates, `clearPresence` + `chatForgetMemberAt` hooks.
   - `/features` dynamic card (`chat_features.go`) + `factsheet.go` + `settings_presence_gestures.go` (`bd`, `ms`) + `PresencePortableBackup` parity.
   - `/birthday` command + `runShowsUpBirthdayCycle` (`showsup_worker.go`, `showsup_birthdays.go`).
   - Round member count milestones (`greetings.go` / `showsup_milestones.go`) + Returning Regulars welcome (`chat_watch.go` / `showsup_milestones.go`).
5. **Final Milestone Verification & Docs Gate:**
   - Run `make check-translations`, `make check-docs` (`make generate-docs`), `make lint`, `make test`, and update `AGENTS.md` in the same commit with all new columns, tables, commands, Redis keys, and `StopChat` invariants.
