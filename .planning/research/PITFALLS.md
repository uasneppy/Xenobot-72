# Milestone v1.6 Community Companion — Pitfalls, Guardrails & Test Contracts

**Domain:** Telegram Group-Management & Community Companion Bot (Go, PostgreSQL/GORM, Redis, SQLite test parity)
**Baseline Researched:** Commit history through Phase 43 (v1.5 complete; latest SQL migration `migrations/20261207120000_add_chat_conversation_authority.sql`)
**Scope Guarded:** Reply-to-bot continuity, forum topic-isolated conversation history, persona warmth gear-shift, 24h lore cadence fallback, active-floor conversation window, vision chime-ins, mood sticker/GIF banter, lore-aware rituals & Weekly Facility Digest, member-note injection in chime-ins, PM `/memories`, room-life / quiet-regular capture, dynamic `/features`, opt-in member birthdays, and community milestones / returning regulars.

---

## Quick Reference: Non-Negotiable v1.6 Invariants

| Invariant | Exact Baseline / Limit | Primary Gatekeeper |
|---|---|---|
| Persona static token ceiling | `<= 12,000` tokens (~4 chars/token); current `en` = `45,873` runes (`~11,468` tok), `uk` = `46,105` runes (`~11,526` tok -> **~474 tok / ~1,895 runes left**) | [xenopersona_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/utils/xenopersona/xenopersona_test.go) (`TestStaticSystemTextSize`, `TestStaticSystemTextGuardrails`) |
| FactSheet module & command count | `len(FactSheetModuleNames()) == 32`; `/memories` currently **forbidden** as a slash command in `FactSheetText()` until updated together | [chat_factsheet_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_factsheet_test.go) |
| AI output guard & breaker isolation | Every AI lane must call `chatGuardEnforce`: max 1 silent retry (`chatGuardMinRetryRemaining = 12s`), identical prompt/attachments on retry, silent drop on 2nd fail, zero `chatRecordFailure` | [chat_guard.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_guard.go), [chat_guard_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_guard_test.go) |
| Command replies inside handler | `repliesGuardAllowed` is **empty**; `go` statements must not trace to `.Reply` / `ReplyParameters` within AST depth 4 | [command_replies_guard_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/command_replies_guard_test.go) |
| Shutdown drain budget | Zero new drains in `main.go`; webhook worst case stays `70s` inside `stop_grace_period: 75s`; all new AI/companion lanes join `StopChat` (`chatJobs`/`chatDraining`/`chatContext()`) | `AGENTS.md`, `main.go`, [chat_run.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_run.go) |
| Backup & Copy Settings boundary | `copy_settings.go` untouched (9 legacy tables only); `chat_conversations`, member data, birthdays, returning-regular tracking strictly excluded from Backup | [copy_settings_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/copy_settings_test.go), [presence_backup_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/backup/presence_backup_test.go) |
| Settings UI grid | `len(allPages) == 31`, `settingsMainOwnerRows == 17`, `pr` `PrivateOnly` & Staff-Group-hidden; control codes allow-listed; callbacks `<= 64` bytes | [settings_phase33_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/settings_phase33_test.go), [settings_main_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/settings_main_test.go), [settings_mreq_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/settings_mreq_test.go) |
| GORM / Migration rules | **ZERO** `default:` tags on booleans; `length()` (not `char_length()`) in GORM `check:` tags; monotonic SQL timestamps `> 20261207120000`; registered in `Makefile` | [Makefile](file:///home/antigravity/uasneppy/Xenobot-72/Makefile), [runner.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/migrations/runner.go) |

---

## 1. Byte-Identical-When-Off, Prompt Goldens, Legacy Contracts & Rolling Deploys

### Pitfall 1.1: Blowing the 12,000-Token Static Persona Ceiling & FactSheet Contracts
- **What goes wrong:** Adding an in-character empathy/warmth gear-shift to both [persona.md](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/utils/xenopersona/persona.md) and [persona_uk.md](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/utils/xenopersona/persona_uk.md) alongside v1.6 entries in [factsheet.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/utils/xenopersona/factsheet.go) (`/memories`, `/features`, `/birthday`, birthday/milestone settings) pushes `StaticSystemText()` or `StaticSystemTextFor("uk")` past `12,000` tokens. Right now `en` is at `45,873` runes (`~11,468` tokens: persona `2,842`, archive `8,293`) and `uk` is at `46,105` runes (`~11,526` tokens) — leaving **only ~474 tokens (~1,895 runes) of Ukrainian headroom**.
- **Secondary breakage:** [chat_factsheet_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_factsheet_test.go) asserts `len(FactSheetModuleNames()) == 32`, verifies every command in `AltHelpOptions["Chat"]` exists in `FactSheetCommands()`, and at lines 98–102 **explicitly forbids** `"/memories"` in `FactSheetText()` because `"memories"` was a non-command setting topic in v1.5. Help strings also face UTF-16 message limits (`TestChatHelpFitsOneMessage` <= `3996` UTF-16 units in [chat_brief_locale_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/i18n/chat_brief_locale_test.go); `showsUpForgetMeWords` / `TestShowsUpHelpTexts` in [showsup_help_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/i18n/showsup_help_test.go)).
- **Prevention rules:**
  1. Keep empathy/warmth additions in `persona.md` and `persona_uk.md` ultra-compact (budget `<= 150` tokens per language, or trim redundant wording in the persona prose without altering `# Canon rules` / `# Правила канону`).
  2. Never add dynamic flags, dates, or group state into `persona*.md` or `factsheet.go` (`TestStaticSystemTextHasNothingThatVaries`, `TestUkrainianPersonaHasNothingThatVaries`). Keep section headings aligned and preserve exact canon anchors tested by `TestStaticSystemTextKeepsTheCanonRules`, `TestStaticSystemTextNamesNoOldProject`, and `TestArchiveWritesNoAddress`.
  3. When adding `/memories`, `/features`, `/birthday` as bot commands, move `"memories"` from `FactSheetEntry.Settings` to `Commands`, register all new slash commands in `helpers.IsBotCommand`, `AltHelpOptions["Chat"]`, and `FactSheetCommands()` simultaneously, and update the non-command loop in [chat_factsheet_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_factsheet_test.go#L98-L102). Re-run `go test -tags testtools -v ./xenobot/utils/xenopersona` immediately to verify token margin.

### Pitfall 1.2: Mutating `chatprompt` Goldens When v1.6 Options Are Off
- **What goes wrong:** Modifying [chatprompt.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/utils/chatprompt/chatprompt.go), [ambient.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/utils/chatprompt/ambient.go), [chime.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/utils/chatprompt/chime.go), or [showsup.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/utils/chatprompt/showsup.go) adds whitespace, headers, or labels even when new fields (`RoomLife`, `BirthdayHint`, `DigestFacts`, `MoodTag`, `ChimeNotes`, etc.) are empty/zero — breaking `TestDynamic`, `TestUser`, `TestStaticIsThePersona`, `TestUserWithFiles`, `TestReplyLanguageInstruction`, and `TestDynamicDefangsForgedAuthority` in [chatprompt_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/utils/chatprompt/chatprompt_test.go).
- **Additional prompt hygiene contracts:**
  - [chat_authority_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_authority_test.go) (`TestChatAuthorityDirectiveTrust`) asserts `[TRUSTED]` / `[UNTRUSTED]` speaker trust markers appear **before** `CardBlock` in `Dynamic`. Never reorder `SpeakerTrust` after admin-supplied cards or room context.
  - [chat_prompt_hygiene_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_prompt_hygiene_test.go) enforces static prompt size ceilings (`< 3000` bytes on `ReactionStatic`, `ReferendumStatic`, `InspectStatic`), asserts `LoreStatic` has **exact** opening brace count `== 2`, and asserts `MemoryStatic` does not mention `followups`.
- **Prevention rules:**
  1. Every new field on `chatprompt.Chat` and every new prompt section helper MUST emit **zero bytes** when its value is zero/empty.
  2. Never inject free-form text directly adjacent to `[TRUSTED]`/`[UNTRUSTED]` or system-role markers without passing `chatprompt.Clean` and `Defang` protections.
  3. Keep `LoreStatic` template braces unchanged unless updating [chat_prompt_hygiene_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_prompt_hygiene_test.go) for a deliberate structural change.

### Pitfall 1.3: Changing `chatHistoryKey` Format or Leaking Forum Topic History on Wipe
- **What goes wrong:** Changing `chatHistoryKey(chatID)` in [chat_settings.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_settings.go) from `xenobot:chat:{<chatID>}:h` to `:h:0` breaks existing unit tests (`chat_guard_test.go`, `chat_media_test.go`, `chat_settings_test.go`, `chat_followup_worker_test.go`) and causes a rolling-deploy split where old and new replicas miss each other's general history. Conversely, creating per-topic keys like `xenobot:chat:{<chatID>}:h:<threadID>` without updating `chatWipeMemory(chatID)` leaves forum-topic conversation history alive in Redis after an owner disables Conversations (`chatWipeMemory` currently only deletes `chatHistoryKey(chatID)` and `chatMineKey(chatID)`).
- **Prevention rules:**
  1. Preserve `chatHistoryKey(chatID)` (`xenobot:chat:{<chatID>}:h`) **unchanged** for `threadID == 0` (non-forum chats and Telegram's General topic `IsTopicMessage == false` / `MessageThreadId == 0`).
  2. For forum topics (`threadID > 0` where `msg.IsTopicMessage`), store history under `xenobot:chat:{<chatID>}:h:<threadID>` — keeping the `{<chatID>}` Redis Cluster hash tag intact so multi-key operations on the same chat stay in one hash slot.
  3. Maintain a companion per-chat Redis set of known thread IDs (or bounded tracking key `xenobot:chat:{<chatID>}:ht` with same `chatHistoryTTL`) and make `chatWipeMemory(chatID)` delete `chatHistoryKey(chatID)`, `chatMineKey(chatID)`, the tracking set, and every tracked topic key in one pipeline.
  4. Never key active-floor state or rolling history by `chatID` alone in forum supergroups: isolate both history AND active-floor windows strictly by `(chatID, threadID)`.

### Pitfall 1.4: Reply-to-Bot Continuity Answering Blind, Double-Prefixing, or Engaging Moderation Notices
- **What goes wrong:** In [chat_watch.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_watch.go#L235), `chatJobOf` intentionally skips `job.quoted` whenever `reply.From != nil && reply.From.Id == b.Id`. Because follow-ups (`chat_followup_worker.go`), rituals (`showsup_ritual.go`), sticker/GIF banter (`showsup_banter.go`), chime-ins (`chat_chime.go`), and bot replies older than the `12`-entry / `2h` `chatHistoryKey` window were either never recorded into `chatHistoryKey` or evicted from it, replies to them arrive with `job.quoted == nil` and empty context.
- **Four hidden traps when fixing this:**
  1. **Double prefixing:** Setting `Role` / `Name` wrong on `chatprompt.Turn` for a bot reply causes `chatprompt.line` to output `"Resident: Xenobot-72: ..."` instead of `"Xenobot-72: ..."`. Always set `Turn{Bot: true, Text: ...}` with `Name: ""`.
  2. **Awakening dead moderation threads:** If `reply_to_message` points to a bot `/ban`, `/warn`, `/mute`, `/welcome`, `/rules`, lockdown alert, or captcha prompt that fell out of `chatMineKey` (`200` msgs / `24h`), blindly replying conversationally to *any* bot message turns enforcement notices into banter — or ignores `chatAddressed` rules! Remember `chatAddressed` already checks `chatIsOwnMessage(rc, chat.Id, msg.ReplyToMessage.MessageId)` separately; distinguish *addressed companion continuity* (recorded bot companion/conversation/ritual/banter/follow-up/chime-in/digest messages) from moderation/system messages, and NEVER bypass `chatAccept`, `chatAudienceAllows`, `presenceIsStaffGroup`, or `presenceIsLockedDown`.
  3. **Untrusted / poisoned self-quotes:** A bot's own old reply might include quoted member text or edited legacy text; still run `chatprompt.Clean` + `lexguard` scrub on `reply.Text`/`reply.Caption` before placing it in `job.quoted`.
  4. **Recording outgoing companion lines:** Follow-ups, chime-ins, rituals, and text banter that want multi-turn follow-up continuity MUST record both `chatRememberOwn` (with appropriate TTL) AND — when Conversations is enabled for that group — append a sanitized bot turn into the `(chatID, threadID)` `chatHistoryKey` (or dedicated companion message cache) so subsequent replies have full conversational context.

### Pitfall 1.5: Breaking `msgpack` Rolling Deploys or Any `TestLegacy*Requests` Golden
- **What goes wrong:**
  1. Changing existing `msgpack:"..."` short field names, types, or semantic zero values on `presence.Settings` (`chat_presence:<chat>`) or `chatconv.Settings` (`chat_conv:<chat>`) — both cached via `dbcache` with `skipLocal` prefix — breaks deserialization across rolling-deploy replicas running old + new binaries simultaneously.
  2. Turning a non-zero default into `bool` / `int` `0` without migration awareness causes stale cached `oldSettings` msgpack blobs (missing the new tag) to decode to `0` (`false`) and accidentally disable an existing feature or enable a new one by default!
  3. Changing default request outputs when new toggles are off breaks one or more of the **24** `TestLegacy*Requests` characterization tests in `xenobot/modules/*_legacy_request_test.go` (`TestLegacyPhase29Baseline`, `TestLegacyPhase30Baseline`, `TestLegacyModerationRequests`, `TestLegacyPhase27ModerationRequests`, `TestLegacyPhase28DefaultThresholds`, `TestLegacyReactionRequests`, `TestLegacyLanguageRequests`, `TestRulesLegacyRowSendsTodaysRequest`, `TestLegacyGreetingsRequestsUnchanged`, `TestLegacyScreeningNoticeRequests`, `TestLegacyPunishmentNoticeRequests`, etc.).
- **Prevention rules:**
  1. **Zero value = "off / baseline behavior":** Every new field in `presence.Settings` or `chatconv.Settings` MUST have a unique short `msgpack` tag not already used (`ce..xn` are taken in `presence.Settings`) and MUST treat Go zero value (`false`, `0`, `""`) as **off / baseline / byte-identical to v1.5**. Never put an enabled-by-default boolean directly onto an existing msgpack struct where missing-tag decoding yields `false`.
  2. Write an explicit `OldCache` rolling-deploy compatibility test (encoding a v1.5 struct without new fields and decoding as v1.6) in `db/presence` and/or `db/chatconv`.
  3. Run the legacy request suites after any change to defaults, `eventmsg`, settings readers, or message handlers (`go test -tags testtools -race -count=1 -run 'TestLegacy|TestRulesLegacy' ./xenobot/modules`).

---

## 2. Phase 40–43 AI Guardrails, Lexical Hygiene & Authority/Safety Gates

### Pitfall 2.1: Bypassing `chatGuardEnforce` or Polluting the Provider Breaker
- **What goes wrong:** A developer adds a new AI call (active floor, vision chime-in, lore-aware ritual, Weekly Facility Digest, room-life extractor, AI-phrased birthday/milestone greeting) calling the LLM provider directly without `chatGuardEnforce` (`chat_guard.go`), or logs/counts guard drops against `chatRecordFailure`, opening the circuit breaker on normal moderation-filtered completions.
- **Exact `chat_guard.go` contract (`TestChatGuardASTSafety`):**
  - `chatGuardEnforce[T any]` allows at most **one** silent retry, and **only** when remaining context deadline `>= chatGuardMinRetryRemaining` (`12s`).
  - Retries MUST keep `Static`, `Dynamic`, and `Attachments` byte-identical; only a concise internal correction reminder is added (`chatWithGuardRetry`).
  - A second rejection silently drops the output (`chatGuardStatus`), returns zero `chatSayGated` / `.SendMessage*`, and **never** calls `chatRecordFailure`.
  - `TestChatGuardASTSafety` statically inspects [chat_guard.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_guard.go) and forbids `go` statements, `chatRecordFailure`, `chatSayGated`, `.SendMessage*`, and `.SendPoll*` inside it.
  - `[Chat] lexical output guard` log line contains **no user/message text, chat title, or draft completion**.
- **Vision chime-in trap:** Vision downloads MUST go through `chatDownloadMedia` / size caps (`chatMediaMaxBytes` in [chat_media.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_media.go)) and respect provider multimodal capability checks (including Featherless fallback/limits). Never stream raw Telegram `FileID`s or unbounded buffers outside `chatContext()`.
- **Prevention rules:**
  1. **Zero unguarded LLM outputs:** Every v1.6 generative path (including structured JSON outputs like room-life extraction or digest drafts) MUST wrap provider generation in `chatGuardEnforce`, passing plain-text fields or parsed JSON string fields (`Preserve` / custom guard validator) before touching Telegram or Postgres.
  2. Never touch `chatRecordFailure` for lexical guard rejections, empty drops, or context cancellations (`StopChat` shutdown).
  3. Extend `chat_guard_test.go` with tests proving each new v1.6 AI lane drops cleanly after 1 silent retry without tripping the breaker or sending partial text.

### Pitfall 2.2: Prompt Injection via Stored Text (`lexguard` Write/Read Gaps & Non-CAS Races)
- **What goes wrong:** Storing member mood labels, room-life notes, chime-in member notes, group lore updates, or Weekly Digest snippets without `lexguard.Check` on both write AND read allows a member to plant slurs/hostile imperatives or prompt-override strings that later re-enter `Dynamic` prompts or chime-ins. Simultaneously, updating a member's JSON note list via read-modify-write without row locking loses concurrent extractions from `chatMemoryProcessTask` or PM `/memories` pruning.
- **Prevention rules:**
  1. Scrub every stored/retrieved line on **both** write and read using `chatFilterLexClean` / `chatMemoryAcceptNotes` ([chat_memory.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_memory.go)) and `chatprompt.Clean`. When an entry fails read-time hygiene, perform a quiet CAS scrub (just like `chat_hygiene_test.go` verifies for memories, lore, and follow-ups).
  2. Never overwrite array/JSON rows with plain `Save` or `Updates`; use Postgres row-locked compare-and-swap (`ReplaceIf` with `clause.Locking{Strength: "UPDATE"}`, matching [membermem/repository.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/membermem/repository.go)).
  3. Add hygiene & prompt-injection coverage in [chat_hygiene_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_hygiene_test.go) for every new stored text type (mood/banter, room-life memory, birthday note/name if any, digest inputs).

### Pitfall 2.3: Missing Authority, Staff Group, Lockdown, or Spoofed-Sender Gates
- **What goes wrong:** A companion feature fires on linked channel auto-forwards (`777000`), Telegram anonymous group admins (`1087968824`), anonymous `SenderChat`, muted/banned/non-allowed users, inside Staff Groups, or while a group is under Lockdown — or lets display names spoof `[TRUSTED]`/`[ADMIN]` authority.
- **Exact Phase 43 & Presence safety gates:**
  1. **Staff Group:** Always fail closed (`presenceIsStaffGroup` / `presenceIsStaffGroupMemo`) on every companion lane, active floor, chime-in, digest, milestone welcome, birthday shoutout, room-life capture, and group `/features` card (unless appropriate — wait: check spec for `/features` in Staff Groups, and NEVER run AI companion/presence chatter/lore/capture inside a Staff Group!).
  2. **Lockdown:** Always call `presenceIsLockedDown(chatID)` (fail-closed `true` on DB error) lazily right before sending any unprompted companion line, ritual, digest, chime-in, birthday shoutout, or milestone notice.
  3. **Spoofed / Non-member senders:** Reject `from == nil`, `from.IsBot`, `from.Id == 777000`, `from.Id == 1087968824`, and `msg.SenderChat != nil` (`raidFloodSenderCounts` / `presenceMessageAllowed`).
  4. **Audience & Trust:** Call `chatAccept(b, chatID, userID)` / `chatAudienceAllows`. `SpeakerTrust` MUST be computed solely in Go via `GetChatMember` / `chatRoleMemo` (fail-closed `TrustNone` on lookup errors; never trust `FirstName`/`Username`/reply prefixes).
  5. **Handler group order:** Interactive message watchers MUST sit at group `13` (after moderation, locks, blacklists, flood, AI spam, and captcha handlers so deleted/punished messages never reach companion AI or room-life memory).

### Pitfall 2.4: Active-Floor Loops, `getChatMember` 429 Storms & Hijacking Unrelated Chatter
- **What goes wrong:** An opt-in 45–60s "active floor" conversation window triggers on *every* unaddressed group message while open:
  1. **429 rate-limit storm:** Checking `chatAudienceAllows` (`GetChatMember`) on every unaddressed chatter message in an active group exhausts Telegram API budgets unless cheap local/Redis checks gate it **before** `GetChatMember` (this exact guard exists in `chat_authority_test.go` via `chatRoleMemo` and cheap Redis pre-checks!).
  2. **Moderation / muted bypass:** Responding to messages in the active floor without checking `chatAccept` / `chatCooldown` / `chatReserve` lets restricted/banned/untrusted speakers or rapid-fire spam commandeer the bot.
  3. **Cross-topic & cross-speaker chaos:** Firing on another user's side conversation in a busy group or resetting the floor timer endlessly on the bot's own replies creates an unprompted runaway loop.
- **Prevention rules:**
  1. Gate order on unaddressed group messages for active floor: `(a)` cheap message/sender sanity (`group/supergroup`, `!IsBot`, `!777000`, `!1087968824`, `SenderChat == nil`, `msg.Text != ""`, not a bot command) -> `(b)` feature enabled & `presenceIsStaffGroupMemo` -> `(c)` cheap `(chatID, threadID)` Redis floor check (`active` & `userID` match) -> `(d)` `presenceIsLockedDown` -> `(e)` `chatAccept` (audience + `chatRoleMemo`) -> `(f)` `chatReserve` / cooldown. **Never** call `GetChatMember` when there is no active floor on `(chatID, threadID)`.
  2. Key the floor strictly by `(chatID, threadID)` and bind/cap it cleanly (e.g., hard TTL without infinite self-extension, max consecutive floor turns, skip if message is clearly replying to another human user `msg.ReplyToMessage != nil && msg.ReplyToMessage.From.Id != b.Id`).
  3. Floor participation still respects `chatCooldown` and AI rate-limit budgets.

---

## 3. Privacy, Retention, Zero-PII Logging & PM `/memories` Isolation

### Pitfall 3.1: Incomplete `/forgetme` / Leave Cleanup & Async Resurrection Races
- **What goes wrong:** Adding birthdays, room-life notes, or returning-regular / quiet-regular tracking tables without wiring them into **both** `/forgetme` ([chat.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat.go)) and `chatForgetMemberAt` ([chat_memory.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_memory.go#L270)) leaves orphaned personal data after a user leaves, is banned/kicked, or invokes `/forgetme`. Worse, if rows are deleted *before* setting `chatMarkForgotten`, or if a new birthday/returning-regular writer ignores `chatIsForgotten`, an in-flight goroutine writes the deleted user's row right back into Postgres!
- **Verified leave entrypoints:** [greetings.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/greetings.go) calls `chatForgetMemberAt` from **both** `chat_member` status transitions (left/kicked) **and** `left_chat_member` service messages (even when greetings/remembers checks vary).
- **Prevention rules:**
  1. Wire deletion of **all** v1.6 per-member tables/keys (birthdays, returning-regular timestamps/counters, any member-specific room-life state, plus existing notes, follow-ups, reminders) directly inside `chatForgetMemberAt(ctx, chatID, userID, at)`.
  2. Update the `chatMarkForgotten` guard so it always records the forgotten marker *whenever* any privacy-scoped feature (Memories, Reminders, Birthdays, Returning Regulars) is enabled — not just `chatMemoriesOn || chatRemindOn` — and check `chatIsForgotten` inside every async memory/room-life/regular writer right before persistence.
  3. **Strict `(chatID, userID)` isolation:** Birthdays and returning-regular states MUST be per-group `(chatID, userID)`, never global by `userID`. Verify with tests modeled on [chat_forget_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_forget_test.go) that forgetting `(chatA, user)` leaves `(chatB, user)` untouched while erasing `(chatA, user)` completely across DB + Redis.

### Pitfall 3.2: Cross-Group / Cross-User Leakage & Membership Bypass in PM `/memories`
- **What goes wrong:** When implementing PM `/memories` (self-inspection and single-note/full pruning across groups in private chat):
  1. Querying `membermem` by `userID` and showing every group that still has rows leaks memories from groups the user left during downtime (or was kicked/banned from if a leave event was missed), or lets users delete notes without proving current membership.
  2. Omitting callback-signer user checks or using unverified callback IDs lets a tampered callback query read or mutate another user's notes.
  3. Pruning a single note via blind slice replacement races with `chatMemoryProcessTask` appending a newly extracted note.
- **Prevention rules:**
  1. Before listing or pruning a group's notes in PM `/memories`, **verify live membership** in that group via `GetChatMember(chatID, userID)` (require active status `member`/`administrator`/`creator`, or `restricted` with `IsMember == true`; fail closed on API error or non-member). If the user is no longer a member, do NOT reveal any notes from that group (optionally trigger cleanup if appropriate per spec, never leak note contents).
  2. Also verify the caller's group still has Memories enabled / non-forgotten status, scrub notes on read with `chatFilterLexClean`, and never show another member's notes or group lore.
  3. Encode PM `/memories` callbacks via `callbackcodec` (`<= 64` bytes!) signed/bound to `userID` and verify `cq.From.Id == targetUserID` on every button tap.
  4. Prune single notes atomically using `membermem.ReplaceIf` CAS (`clause.Locking{Strength: "UPDATE"}`) — never read-then-overwrite unconditionally.

### Pitfall 3.3: Leaking PII in Logs
- **What goes wrong:** Logging birthday month/day, user display names, memory strings, room-life summaries, digest highlights, or raw prompt text at `Debug` / `Info` / `Warn` levels leaks member PII to log aggregators.
- **Prevention rules:**
  1. Log only numeric `chat_id`, `user_id`, `thread_id`, status codes, counts, and error types — **never** message text, note bodies, lore text, birthday dates, or member names.
  2. Copy the `logrus` debug-level hook assertion pattern from [chat_hygiene_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_hygiene_test.go) and [chat_forget_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_forget_test.go) for every new v1.6 logger/worker.

---

## 4. Handler Safety, `StopChat` Budget, Backup Parity, `copy_settings.go` & Settings Grid

### Pitfall 4.1: Tripping `TestCommandRepliesStayInsideTheHandler` or Racing `CommandDeletionProcessor`
- **What goes wrong:** [command_replies_guard_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/command_replies_guard_test.go) parses every non-test `.go` file in `xenobot/modules` and walks up to depth `4` from every `go` statement, failing the build if any reachable function calls `.Reply(...)` or touches `ReplyParameters`. `repliesGuardAllowed` is **empty** (`map[string]string{}`). Additionally, any slash command that replies asynchronously loses the race against `CommandDeletionProcessor` deleting the user's command message, causing Telegram reply-to-deleted failures or missing replies.
- **Prevention rules:**
  1. Every user-invoked slash command (`/memories`, `/features`, `/birthday`, etc.) MUST perform its synchronous checks and send its reply (or immediate acknowledgement) **inside the command handler before returning** (register commands via `helpers.NewBotCommand` so `disabling`, help, and `/aispam` command checks stay aligned).
  2. Never start an inline `go func()` that touches `.Reply` or `ReplyParameters`. Follow the established worker-pool pattern in [chat_run.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_run.go), [chat_chime.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_chime.go), and [chat_followup_worker.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/chat_followup_worker.go): enqueue onto a bounded worker lane invoking a package-var seam (`SendMessageWithContext` / `sendMessage` rather than `.Reply` inside async code).

### Pitfall 4.2: Adding Shutdown Drains to `main.go` or Breaching `StopChat` / `75s` Grace Budget
- **What goes wrong:** Webhook-mode worst-case shutdown drains already sum to **`70s`** against the `60s` global shutdown budget and `docker-compose.yml`'s `stop_grace_period: 75s`. Adding a new `RegisterHandler` drain in `main.go` or launching untracked background goroutines/timers for Weekly Digest, active floor, vision chime-ins, or milestone checks breaches the budget or panics/hangs on DB close.
- **Prevention rules:**
  1. **Zero `main.go` drain changes:** Register **zero** new shutdown handlers or timers in `main.go`.
  2. **Join `StopChat`:** All new async companion workers, periodic loops, or one-shot timers MUST check `chatDraining`, increment/decrement `chatJobs` (`chatAcquireJob` / `chatJobs.Add(1)` before re-checking `chatDraining`), and derive every network/DB/pacer context from `chatContext()` (or run inside `showsUpWorker` under `chatContext()`).
  3. **Shed cleanly:** On `chatContext()` cancellation, return without sending partial Telegram messages, without writing memory/digest/milestone completion markers (unless atomic step already succeeded), and without marking `chatRecordFailure`.
  4. Write `TestShutdownEnds*` unit tests (matching `TestShutdownEndsChat`, `TestShutdownEndsChatChime`, `TestShutdownEndsShowsUp`) using `restoreChatPool` cleanup so tests don't poison subsequent tests in the same shard!

### Pitfall 4.3: Violating Backup Exclusions, `BackupModulePresence` Parity, or `copy_settings.go`
- **What goes wrong:**
  1. Touching [copy_settings.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/copy_settings.go) or `CopySettings` (which intentionally covers only the 9 moderation/legacy tables and **must not** mirror Presence/Conversations/companion settings) fails `TestCopySettingsMirrorAndExclusions` ([copy_settings_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/copy_settings_test.go)).
  2. Exporting personal/chat-specific tables (`chat_conversations`, `chat_member_memories`, `chat_group_lore`, `chat_followups`, `chat_reminders`, `chat_presence_media`, birthdays, returning-regular tracking, digest state/cursor tables) inside `/export` breaks [chatconv_backup_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/backup/chatconv_backup_test.go), [member_memories_backup_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/backup/member_memories_backup_test.go), and privacy contracts.
  3. Adding per-group admin toggles to `ChatPresence` without `omitempty` on `PresencePortableBackup` changes the JSON output for default groups (breaking byte-identical-when-off assertions in [presence_backup_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/backup/presence_backup_test.go)), or forgets validation/clamping on import (`ReplacePortableTx`) or companion cleanup on `/reset` (`clearPresence`).
- **Prevention rules:**
  1. Leave [copy_settings.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/copy_settings.go) **completely untouched**.
  2. Keep `chat_conversations` (all `chatconv` / `ActiveFloor` / owner-only AI config), birthdays, returning-regular records, room-life records, member notes, follow-ups, reminders, group lore, and digest cursors **strictly excluded** from Backup (`ExportChatData`, `ImportChatDataReport`, `ClearModuleData`).
  3. For any **admin-facing Presence setting** added to `ChatPresence`:
     - Add it to `PresencePortableBackup` in [xenobot/db/backup/types.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/backup/types.go) with `,omitempty` so default/off groups produce byte-identical JSON exports.
     - Normalize/clamp/lexguard-sanitize on import in `presence.ReplacePortableTx` (refuse/strip invalid values cleanly without corrupting other modules in a multi-module atomic backup transaction).
     - Update `clearPresence` / `import*Data` in [backup.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/backup/backup.go) if toggling an admin feature off via `/import` or `/reset` must delete stale companion rows (just as `presence_remembers_data_test.go` & `presence_showsup_test.go` require).
     - Exercise every new field in `TestAllModulesRoundTripEveryMeaningfulField` ([roundtrip_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/backup/roundtrip_test.go)) and [presence_backup_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/backup/presence_backup_test.go). Keep `len(AllExportableModules()) == 21` unless intentionally introducing a whole new backup module (prefer extending `BackupModulePresence` for admin Presence settings).

### Pitfall 4.4: Breaking the Settings Grid, Control Allow-Lists, Callback Lengths, or 8-Locale Limits
- **What goes wrong:**
  1. Adding a top-level settings page breaks `len(allPages) == 31` ([settings_phase33_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/settings_phase33_test.go)) and `settingsMainOwnerRows == 17` ([settings_main_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/settings_main_test.go)).
  2. Adding a button action/control code to `settingsPagePresence` (`pr`) or `settingsPageChat` (`p`) without registering it in `settingsPhase33Codes()` or passing `TestSettingsControlActionAllowList` ([settings_mreq_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/settings_mreq_test.go)) fails the settings surface tests.
  3. Exceeding Telegram's `64`-byte `callback_data` cap or omitting any of the 8 locales (`en`, `uk`, `es`, `de`, `fr`, `pl`, `pt`, `ru`) or breaking button label character ceilings fails [settings_locale_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/i18n/settings_locale_test.go) (`TestSettingsLocaleKeys`, `TestSettingsLabelLengths`, `settingsLocaleLimits`) and `TestShowsUpHelpTexts` / `TestChatBriefLocaleKeys`.
- **Prevention rules:**
  1. Keep `settingsPages` at `31` and `settingsMainOwnerRows` at `17`: place new admin-facing companion controls inside sub-pages under `pr` (`settingsPagePresence`, e.g. under `pc` or a new `pr` sub-page), and keep owner-only AI controls (e.g. `ActiveFloor`) as sub-controls/sub-pages under `p` (`settingsPageChat`). Remember `pr` MUST remain `PrivateOnly: true`, Staff-Group-hidden (`settingsPresenceHidden`), and gated on live `settingsRightChangeInfo`.
  2. Keep control keys `t` and action keys `a` to 1–3 chars, check callback payloads are `<= 64` bytes even with max-length chat IDs (`-100...`) and multi-page/topic IDs, and register every new `pr` / `p` code in `settingsPhase33Codes` / `TestSettingsControlActionAllowList`.
  3. Add all new i18n keys to all 8 locale files + register length checks in `settingsLocaleLimits` / `showsUpLocaleLimits` / `chatBriefLocaleLimits`.
  4. For `/features` in groups: dynamically read live group config (respecting Staff Group suppression, Owner-vs-Admin visibility or enabled-only rules, `disabling` overrides, and zero PII/secret details — never show private admin-only targets like Highlights Archive channel ID/link to regular members unless allowed).

---

## 5. `Makefile` CI Test Budget, Sharding, Skips & Coverage

### Pitfall 5.1: Multi-Line Test Signatures Silently Dropped by the CI Sharder
- **What goes wrong:** [scripts/test_shard.sh](file:///home/antigravity/uasneppy/Xenobot-72/scripts/test_shard.sh) discovers tests in `./xenobot/modules` using the strict regex:
  `^func Test[A-Za-z0-9_]*\([A-Za-z0-9_]+ \*testing\.T\)`
  Any top-level test written across multiple lines (e.g. `func TestFoo(\n\tt *testing.T,\n)`) or with extra whitespace fails `make test-shard-check` (and would otherwise be silently skipped in CI shards!).
- **Prevention rule:** Every top-level test signature in `xenobot/modules/*_test.go` MUST stay on one single line: `func TestYourFeature(t *testing.T) {`.

### Pitfall 5.2: CI Timeouts (`xenobot/modules` Shards), Cross-Product Bloat & Forbidden `t.Skip`
- **What goes wrong:** `xenobot/modules` already takes 19–30 minutes across CI runners under `-race` (`40m` per-package timeout). Writing `(8 locales × N feature toggles × M message kinds)` loops inside `xenobot/modules` tests or creating a fresh `withRealLocales` inside every subtest (loading 8 locale files costs ~1s under `-race`) blows CI runtime. Meanwhile, calling `t.Skip` outside Postgres-gated DB tests trips the CI skip gate (`scripts/check_test_results` in `Makefile`).
- **Prevention rules:**
  1. Never call `t.Skip` in `xenobot/modules` or non-DB tests; only `XENOBOT_TEST_DATABASE != "true"` DB-only tests may skip via `skipIfNoPostgres` / `PGTestMain` rules.
  2. Cut cross-products down to worst-case combinations (e.g., longest/shortest locale or `en`+`uk`, boundary states off/on/locked/staff). If a `modules` test needs real locales across subtests, install `withRealLocales(t)` **once** at the top of the test (following `withModerationGoldenLocales` in [moderation_legacy_request_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/modules/moderation_legacy_request_test.go)) and do multi-locale length/key sweeps inside the fast `xenobot/i18n` package instead.
  3. Never use raw `time.Sleep` for synchronization in tests; override package clock/delay seams (e.g. `punishNow` / `chatNow` / fake timers / channels).

### Pitfall 5.3: Missing `Makefile` Postgres Registration & Static/Lint Gates
- **What goes wrong:** Adding a new migration default/integrity test in `xenobot/db/migrations` or `xenobot/db/<pkg>` without adding its anchored test name (and package if new) to `test-postgres-integrity` in [Makefile](file:///home/antigravity/uasneppy/Xenobot-72/Makefile) leaves Postgres DDL/defaults/constraints untested in CI! Additionally, CI ([.github/workflows/ci.yml](file:///home/antigravity/uasneppy/Xenobot-72/.github/workflows/ci.yml)) runs `golangci-lint` (v2), `gosec`, `dupl`, `gocyclo -over 15`, `CGO_ENABLED=0 go build ./...`, `make check-translations`, `make check-docs`, and `make coverage-merge` (`>= 78%`).
- **Prevention rules:**
  1. Register EVERY new Postgres-only migration/repository integrity test inside `test-postgres-integrity` in [Makefile](file:///home/antigravity/uasneppy/Xenobot-72/Makefile) (in its `-run '^...$'` anchor list and package list).
  2. Keep cyclomatic complexity `<= 15` (`gocyclo -over 15`), extract shared helpers cleanly without triggering `dupl` clone alerts (or duplicating existing test fixtures verbatim across 3+ places), run `make generate-docs` / `make check-docs` if commands/help change, run `make check-translations` for all locale edits, and verify `CGO_ENABLED=0 go build ./...`.

---

## 6. SQLite vs PostgreSQL Parity, Migrations & GORM Boolean Rule

### Pitfall 6.1: GORM `default:` Tags Silently Overwriting `false` Booleans
- **What goes wrong:** Putting `default:true` (or any `default:` tag) in a GORM struct tag causes GORM/SQLite to omit Go's zero value (`false`, `0`, `""`) when building `INSERT`/`Save` SQL, letting the DB column `DEFAULT` silently re-enable toggles an owner/admin just turned off!
- **Prevention rules:**
  1. **NEVER put `default:` in GORM struct tags on booleans** (and avoid `default:` tags on any new GORM fields in general).
  2. Define defaults exclusively in the `.sql` migration (`ALTER TABLE ... ADD COLUMN ... NOT NULL DEFAULT ...` / `CREATE TABLE`) AND in the Go `Defaults()` / `defaultRow()` constructor.
  3. Persist settings via explicit `upsertColumns` / `Select(...)` + `OnConflict{DoUpdates: clause.AssignmentColumns(...)}` (pattern in [xenobot/db/presence/repository.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/presence/repository.go)) rather than blind `Save`.

### Pitfall 6.2: SQLite `AutoMigrate` Failing on Postgres-Only `check:` Constraints or Missing Models
- **What goes wrong:**
  1. Using Postgres-only SQL functions such as `char_length(...)` inside a GORM model struct's `check:` tag breaks SQLite `AutoMigrate` across unit tests (compare [chat_member_memory.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/models/chat_member_memory.go) and [chat_presence_media.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/models/chat_presence_media.go), which use `length(...)` in Go `check:` tags and `char_length(...)` only inside `./migrations/*.sql`).
  2. Adding a new DB model struct without registering it in **both** `xenobot/modules/test_harness_test.go` AND every affected `xenobot/db/<pkg>/testmain_test.go` `AutoMigrate` list causes `"no such table"` failures in SQLite unit tests even though Postgres migrations pass.
- **Prevention rules:**
  1. Use SQLite-compatible expressions (`length(...)`, standard `CHECK (...)` comparisons) in GORM struct tags; keep Postgres-specific syntax (`char_length`, partial indexes if dialect-split, triggers) in `./migrations/*.sql`.
  2. Register every new model in `xenobot/modules/test_harness_test.go` AND the corresponding `xenobot/db/<pkg>/testmain_test.go` (plus `xenobot/db/backup/testmain_test.go` if touched by Backup/Clear).

### Pitfall 6.3: Non-Idempotent, Out-of-Order, or Transaction-Breaking SQL Migrations
- **What goes wrong:**
  - Choosing a migration timestamp `<= 20261207120000` causes conflicts or out-of-order replay failures (`TestRepositoryMigrationChain`).
  - Including `BEGIN`, `COMMIT`, or `CREATE INDEX CONCURRENTLY` breaks `TestPsqlScriptRefusesTransactionStatements` in [runner.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/migrations/runner.go).
  - Non-idempotent `ALTER TABLE ... ADD COLUMN` (missing `IF NOT EXISTS`) or malformed `ADD CONSTRAINT` breaks `TestAddConstraintRuleMatchesPsql` or re-application checks.
- **Prevention rules:**
  1. Name new SQL migrations `./migrations/<YYYYMMDDHHMMSS>_<name>.sql` with unique timestamps strictly `> 20261207120000` (e.g. `20261208120000_...`).
  2. Keep every migration self-contained in a single implicit transaction (zero `BEGIN`/`COMMIT`, zero `CONCURRENTLY`), fully idempotent (`CREATE TABLE IF NOT EXISTS`, `ADD COLUMN IF NOT EXISTS`, `CREATE INDEX IF NOT EXISTS`).
  3. Add **both** an offline `Test*MigrationStatements` test and a Postgres-only `Test*MigrationDefaults` test (following [shows_up_migration_test.go](file:///home/antigravity/uasneppy/Xenobot-72/xenobot/db/migrations/shows_up_migration_test.go)) and register the Postgres test in `Makefile`'s `test-postgres-integrity`.

### Pitfall 6.4: SQLite `"database is locked"` & Lock-Emulation Divergences in Tests
- **What goes wrong:** Under `-race`, multi-goroutine writers against SQLite's in-memory/file test DB throw `"database is locked"` errors, and SQLite ignores `clause.Locking{Strength: "UPDATE"}` (`FOR UPDATE`), masking real Postgres serialization races — or conversely making valid concurrent CAS tests flake in SQLite shards.
- **Prevention rules:**
  1. Keep SQLite unit tests sequential/single-writer or channel-serialized, and route high-concurrency / row-lock (`FOR UPDATE`) / unique-constraint conflict stress tests through `XENOBOT_TEST_DATABASE=true` inside `test-postgres-integrity`.
  2. Never rely on Postgres-specific error string parsing without dialect-safe handling or `xenoerrors` helpers if unit tests exercise both SQLite and Postgres.

---

## 7. v1.6 Feature-by-Feature Pitfall Matrix

| Planned v1.6 Capability | Specific Traps & Edge Cases | Exact Guards & Verification Checks |
|---|---|---|
| **Reply-to-bot continuity** (follow-ups, rituals, banter, older bot msgs) | `chatJobOf` skips `reply.From.Id == b.Id`; `Turn` without `Bot: true` double-prefixes `Xenobot-72: `; stale moderation notice (`ban`/`warn`/`rules`) hijacked as chat; uncleaned `reply.Text` injects into `quoted`. | Distinguish companion/conversation bot msgs (`chatMineKey` / companion ID cache); set `Turn{Bot: true}` + `chatprompt.Clean` + `lexguard`; enforce `chatAccept`, `presenceIsStaffGroup`, `presenceIsLockedDown`; preserve `TestUser` golden when `quoted == nil`. |
| **Forum topic-isolated history** `(chatID, threadID)` | Changing `chatHistoryKey(chatID)` breaks legacy tests & rolling deploys; `chatWipeMemory` leaves topic keys behind when Conversations disabled; active-floor bleeds across topics. | Keep `xenobot:chat:{<chat>}:h` for `threadID == 0`; use `xenobot:chat:{<chat>}:h:<thread>` with `{<chat>}` tag for `threadID > 0`; track active thread IDs & purge all topic keys in `chatWipeMemory`. |
| **Persona warmth / empathy gear-shift** (`persona.md`, `persona_uk.md`) | Only `~474` tokens (`~1,895` runes) left in `uk` below `12,000` token cap; breaking canon lines or introducing time/group wording. | Keep additions `<= ~150` tokens per language (or tighten verbose phrasing elsewhere); preserve `# Canon rules`; run `TestStaticSystemTextSize`, `TestUkrainianPersonaHasNothingThatVaries`, `TestStaticSystemTextGuardrails`. |
| **24h lore cadence fallback** (150 msgs OR 24h w/ `>= 30` msgs) | `chatLoreGateScript` Lua atomicity broken; silent/dead chats re-extracting stale logs every restart; unguarded extraction output leaking into Postgres/logs. | Keep gate atomic in Redis (count + last-extracted timestamp); require `>= 30` fresh messages in window; wrap extractor in `chatGuardEnforce` + `lexguard`; share `StopChat` (`chatJobs`/`chatContext()`). |
| **Opt-in active-floor window** (45–60s same-thread continuation) | `getChatMember` 429 storm on unaddressed chatter; muted/restricted/anon users triggering AI; replying to human-to-human side replies; runaway self-retriggering. | Check cheap flags + `(chatID, threadID)` floor + `!ReplyToOtherHuman` **before** `chatAudienceAllows`; enforce `chatAccept` + `chatCooldown` + `chatReserve` + Staff/Lockdown; bind/cap floor turns; `Bot` msgs never start a new user floor; byte-identical off. |
| **Vision-aware photo/meme chime-ins** | Downloading unbounded files or bypassing `chatMediaMaxBytes`; breaking Featherless capability checks; ignoring Staff/Lockdown/breaker rules; violating `chatGuardEnforce`. | Reuse `chatExtractMediaRef` / `chatDownloadMedia` bounded by `chatContext()` & `chatMediaMaxBytes`; route prompt + caption/meme output through `chatGuardEnforce`; zero `chatRecordFailure` on guard drops or shutdown; `TestShutdownEndsChatChime`. |
| **Mood-aware sticker/GIF banter** (+ optional chime-in drop) | `lexguard` bypassed on stored mood tags; sticker pack/file_id bloat in Backup (`chat_presence_media` must stay excluded from Backup!); double-firing in Staff/Lockdown. | Scrub mood tags write+read (`lexguard`); keep `chat_presence_media` excluded from Backup; obey `presenceIsStaffGroup` & `presenceIsLockedDown`; wrap any generative chime-in line in `chatGuardEnforce`. |
| **Configurable-hour / topic rituals & Weekly Facility Digest** | Running at wrong timezone (`db/timezone`) or duplicate-firing across multi-replica pods without Redis/DB claim; leaking member PII or `lexguard`-dirty quotes into Digest; adding new shutdown drains in `main.go`. | Atomic cross-replica claim (Redis `SET NX` / Postgres conditional update); respect `chat_timezone`; scrub all inputs & pass output via `chatGuardEnforce`; join `StopChat` (`chatJobs`/`chatContext()`), zero `main.go` drains; `PresencePortableBackup` `omitempty` for admin settings, exclude digest cursor/state from Backup. |
| **Chime-in reading triggering member's notes** (when Memories on) | Reading notes when Memories disabled or member forgotten (`chatIsForgotten`); failing to scrub via `chatFilterLexClean`; passing raw unescaped notes alongside `CardBlock`. | Check `chatMemoriesOn` & `!chatIsForgotten` & `chatFilterLexClean`; keep `Chat` prompt zero-valued when off so `chime` goldens stay byte-identical; obey `chatCooldown` & `chatGuardEnforce`. |
| **PM `/memories`** (self-inspection & single/all pruning) | `chat_factsheet_test.go:98` currently fails if `/memories` appears in `FactSheetText()`; leaking notes after user left a group; callback spoofing; race vs `chatMemoryProcessTask`; command deleted by `CommandDeletionProcessor`. | Reply synchronously inside handler (`TestCommandRepliesStayInsideTheHandler`); verify live `GetChatMember` per group before displaying/pruning; `callbackcodec` `<= 64` bytes + `userID` check; `membermem.ReplaceIf` CAS prune; update `factsheet.go` + `chat_factsheet_test.go` + `TestStaticSystemTextSize`. |
| **Room-life & quiet-regular capture** | Recording in Staff Groups or during Lockdown; resurrecting deleted user after `/forgetme`/leave; storing raw text/PII without `lexguard`; exporting user tracking in Backup. | Check `presenceIsStaffGroup`, `presenceIsLockedDown`, `!chatIsForgotten`, `raidFloodSenderCounts` before write; scrub with `lexguard`; wire cleanup into `chatForgetMemberAt`; exclude completely from Backup & `copy_settings.go`. |
| **Dynamic `/features` card** | Exposing internal IDs/archive channels, enabled owner-only internals in Staff Groups, or ignoring `disabling` module overrides; async `.Reply` tripping `command_replies_guard_test.go`. | Build card synchronously inside command handler; suppress/refuse in Staff Groups; compute cleanly from `presence.Get`, `chatconv.Get`, `disabling`; test `AltHelpOptions["Chat"]` + `FactSheetCommands()` + 8-locale limits. |
| **Opt-in member birthdays** | Cross-group leakage (storing by `userID` alone instead of `(chatID, userID)`); missed cleanup on `/forgetme` or member leave; timezone drift causing repeated shoutouts across pods; GORM `default:` or Backup inclusion. | Key by `(chatID, userID)` (never global); wipe in `chatForgetMemberAt` + `/forgetme`; atomic per-year/per-day claim before posting; obey Lockdown + Staff Group + `chatGuardEnforce` (if AI line); exclude from Backup; synchronous command reply for `/birthday`; SQL migration `> 20261207120000` + `test-postgres-integrity`. |
| **Community milestones & welcoming returning regulars** | Greeting spammer/kicked/unverified/captcha-muted joiners or auto-forwarded channels (`777000`/`1087968824`); firing during Raid Lockdown (strictly forbidden!); leaking PII/tracking in Backup or orphaned rows after leave. | Gate milestone/welcome checks strictly after captcha/mreq/lockdown/staff gates; ignore `SenderChat`/bots; atomic claim per milestone/return episode so multi-replica pods post once; clean returning-regular state in `chatForgetMemberAt`; exclude tracking from Backup; share `StopChat`. |

---

*Researched against live codebase contracts, CI workflow, `Makefile`, and test guards on 2026-12-07.*
