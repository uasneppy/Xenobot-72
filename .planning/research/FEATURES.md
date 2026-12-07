# Feature, UX & Settings UI Blueprint — Milestone v1.6 Community Companion

**Researched:** 2026-12-07
**Domain:** Interactive Presence, Conversations, Community Memory & Settings UX (`xenobot/modules/`, `xenobot/db/`, `locales/`, `xenobot/utils/xenopersona/`)
**Confidence:** HIGH (verified directly against `settings_*.go`, `chat_*.go`, `showsup_*.go`, `presence*.go`, `xenobot/i18n/*_test.go`, `xenobot/db/backup/*`, and live UTF-16 / callback measurements)

---

## 1. Hard Invariants & Measured Constraints

Every UX, command, callback, and locale change in v1.6 must satisfy these verified codebase invariants:

### 1.1 Settings Registry & Menu Structure (`settings_pages.go`, `settings_menu.go`, `settings_test.go`)
- **`len(settingsPages) == 31`** and **`settingsMainOwnerRows == 17`** (`settingsMainOwnerOnlyRows == 2`: `p` Conversations, `ba` Backup) are locked by tests (`settings_test.go`, `settings_phase33_test.go`). **Do NOT add a 32nd top-level page.** All v1.6 settings screens mount as sub-page actions inside `prPage` (`settingsPagePresence = "pr"`).
- **Keyboard ceiling:** Every Settings screen and sub-page MUST stay **`<= 8` rows** across all 8 locales.
- **Screen text ceiling:** `TestSettingsPresencePageFitsEveryLocale` and `TestSettingsChatPageFitsEveryLocale` require every rendered screen across every state combination and all 8 locales to be **`<= 3800` UTF-16 code units**.
- **Action / Control uniqueness (`registerSettingsPage`):** Panics on duplicate `pg.Key`, duplicate `pg.Actions` code across ALL pages, or reuse of core codes `{"oh", "op", "bk", "cl", "tg", "st", "no", "pk"}`.
- **Callback field allowlist (`settingsCheckFields` in `settings_menu.go`):** Every `settings|` callback requires `a`, exactly one of `c` (private) or `u` (group), and ONLY fields explicitly registered for that action (`p`/`t`/`v` for `tg`/`st`, or `Fields` declared on `settingsActionSpec`). `pr` (`PrivateOnly: true`) uses `c=<chatID>`.

### 1.2 Shipped Locales, Label Ceilings & Alert Rules (`xenobot/i18n/`)
- **Exact 8 locales (`locale_set_test.go`, `staff_locale_test.go`):** `uk`, `en`, `es`, `fr`, `hi`, `id` (Indonesian), `pt`, `ru`. *(Note: `de` is NOT shipped — `TestLocalesAreTheEight` rejects a 9th locale.)*
- **Button label limits (`TestSettingsLabelLengths`, `settings_locale_test.go`):**
  - Full-width toggle/action button (`accessToggle`, e.g., `✅ On` / `❌ Off` + label): **`<= 40` runes** rendered.
  - Half-width grid cell (`gridMax` / `editorCellMax`, e.g., `2` buttons per row): **`<= 20` runes** rendered (so plain button template before `✅ ` / icon prefix should stay **`<= 16–18` runes**).
  - 3-way segmented button (`settings_btn_pr_ai_*`): **`"✓ " + label <= 16` runes**.
  - Choice option row (`options`): **`"✅ " + label <= 13` runes (`en`) / `<= 15` runes (other 7 locales)**.
- **Callback alert strings (`settingsAlertKeys`):** Plain text ONLY (zero `<...>` HTML tags) and **`<= 200` runes**.
- **Locale style (`TestLocaleStyle`):** Adhere to `uk`/`en` phrasing rules without breaking existing allowlists.

### 1.3 Help Texts & Persona Fact-Sheet Constraints (`xenobot/i18n/`, `chat_factsheet_test.go`, `factsheet.go`)
Measured UTF-16 lengths (after HTML tag strip + entity unescape, matching `showsup_help_test.go`):

| Locale | `chat_help_msg` | Headroom to `3996` (`TestShowsUpHelpTexts`) | `presence_help_msg` | Headroom to `4096` | `settings_help_msg` |
|---|---|---|---|---|---|
| `pt` | **3979** | **17** (CRITICAL BOTTLENECK) | 1337 | 2759 | 1359 |
| `uk` | 3859 | 137 | 1363 | 2733 | 1316 |
| `ru` | 3802 | 194 | 1314 | 2782 | 1334 |
| `hi` | 3715 | 281 | 1285 | 2811 | 1231 |
| `en` | 3708 | 288 | 1278 | 2818 | 1237 |
| `es` | 3676 | 320 | 1361 | 2735 | 1379 |
| `id` | 3373 | 623 | 1283 | 2813 | 1360 |
| `fr` | 3334 | 662 | 1416 | 2680 | 1441 |

**Key implication for command placement:**
- `pt.yml`'s `chat_help_msg` sits at **`3979 / 3996`** (only **17** UTF-16 units free!).
- **`/memories`** belongs in **`Chat`** (`chat_help_msg` + `factsheet.go`), so its addition MUST be paired with tightening existing verbose prose in `chat_help_msg` across all 8 locales while keeping all required substrings (`• /forgetme — ...` notes/follow-ups/reminders check in `TestShowsUpHelpTexts`, `/referendum` and `/inspect` check in `TestChatHelpIncludesToys`).
- **`/features`, `/birthday`, `/setritual`, `/unsetritual`** belong in **`Presence`** (`presence_help_msg` + `factsheet.go`), where **2,580+ UTF-16 units** of headroom exist in every locale.
- **`TestXenopersonaFactSheetMatchesRegistry` (`chat_factsheet_test.go`):** Requires `len(factSheetEntries) == 32`, every command in `Commands` & every `/cmd` token in `StaticSystemText` to be registered via `helpers.NewBotCommand` / `helpers.IsBotCommand`, and `Chat` topics to match `DefaultHelpRegistry().AltHelpOptions["Chat"]` (which already contains `"memories"`).

### 1.4 Backup & Copy-Settings Boundary (`db/backup/backup.go`, `settings_copy.go`, `settings_presence.go`)
- `chat_conversations` (`p`) is strictly `OwnerOnly` and NEVER exported/copied/imported.
- `chat_presence` (`pr` + all sub-pages) IS exported/imported under `BackupModulePresence` and copied by Copy Settings — **EXCEPT chat-specific identifiers (`ArchiveChatID`, `ArchiveThreadID`)** and **private runtime content (`chat_group_lore`, `chat_followup`, `chat_reminder`, `chat_presence_media`, `chat_member_memories`)** which NEVER export.
- Any new **group-specific forum topic binding** (e.g., `RitualThreadID`) MUST follow the `ArchiveThreadID` rule: omit from JSON on export, preserve/leave `0` on import. Any new **PII tables** (birthdays, member activity counters) MUST NEVER export/copy and MUST delete on group reset, member leave, and `/forgetme`.

---

## 2. Existing Settings Row Budgets & Collision-Free Code Registry

### 2.1 Verified Current Row Counts
| Page / Sub-page | Code | File | Current Rows | Max Rows | Status / Free Slots |
|---|---|---|---|---|---|
| Conversations | `p` | `settings_chat.go` | **8** | 8 | Full (no changes needed) |
| Authority & Trust | `pt` | `settings_chat_authority.go` | **4** | 8 | 4 free |
| **Presence (main)** | `pr` | `settings_presence.go` | **8** (`[1,5,1,3,1,2,2,2]`) | 8 | Full (`settings_presence_test.go:319` indexes `kb[1]`; **keep `pr` rows unchanged!**) |
| Highlights Archive | `ph` | `settings_presence.go` | **5–6** (`[1,5,2,2,(1),2]`) | 8 | 2–3 free |
| **Room & Catch-Up** | `pc` | `settings_presence.go` | **6** (`[1,1,1,1,1,2]`) | 8 | **2 free** (`af` Active Floor + `pg` Community link -> **8/8**) |
| Personality | `pf` | `settings_presence_personality.go` | **8** | 8 | Full (sub-pages `ps` and `pm` absorb growth) |
| **Speaking Up** | `ps` | `settings_presence_speaking.go` | **6** (`[1,1,1,2,2,2]`) | 8 | **2 free** (`cm` Photo chime-ins -> **7/8**) |
| **Remembers** | `pm` | `settings_presence_remembers.go` | **3–5** (`[1,1,(1,1),2]`) | 8 | **3–5 free** (`rm` Room-life notes -> **4–6/8**) |
| **Gestures** | `pa` | `settings_presence_gestures.go` | **8** (`[1,1,1,1,1,1,1,2]`) | 8 | Full (`rn`+`rg` consolidate into `pi` Rituals & Digest -> **7/8**) |
| **Stickers & GIFs** | `pe` | `settings_presence_media.go` | **2–4** (`[1?,5?,5?,2]`) | 8 | **4–6 free** (`md` Chime media drop + `pp` 1-row mood bar -> **4–6/8**) |

### 2.2 Action & Control Collision Audit
Verified across all 31 existing pages (`xenobot/modules/settings_*.go` non-test files):
- **All 92 existing `ACTIONS` (`a=`):** `aa, ao, ar, as, ax, ay, bd, be, bi, bj, bk, bl, bo, bq, bs, bu, bv, bz, cg, ck, cl, cy, dl, dr, dy, fd, ft, hc, he, hf, hl, ho, hp, hq, hr, hs, ht, hv, ja, jd, je, jf, jr, js, jt, kg, ls, ly, ma, md, mk, mo, mr, mt, mx, my, nd, ne, no, nt, nx, oh, op, pa, pc, pd, pe, pf, ph, pj, pk, pl, pm, pn, pq, ps, pt, pu, pv, pw, px, py, pz, st, tg, ve, vs, xo, xr, xs, zk, zo`.
  *(CRITICAL NOTE: `cy` is already taken! Do NOT use `cy` for Community.)*
- **All 34 existing `CONTROLS` (`t=`):** `ad, ae, ah, ai, ap, ax, c, cn, cs, ct, e, fu, hg, in, j, l, lo, m, mz, pb, qp, qs, qt, r, rf, rg, rn, rq, tn, tr, tw, ve, vm, w`.

**Assigned v1.6 Codes (100% collision-free against all Pages, Actions, and Controls):**
- **New `prPage.Actions` (`a=`):**
  - `pi` (`settingsActPresenceRituals`) — Opens **Rituals & Digest** sub-page (from `pa`)
  - `po` (`settingsActPresenceRitualUnlink`) — Unlinks custom ritual forum topic (on `pi`, mirrors `pu`)
  - `pg` (`settingsActPresenceCommunity`) — Opens **Community & Birthdays** sub-page (from `pc`)
  - `pp` (`settingsActPresenceMediaTag`) — Quick mood-tag setter on `pe` (`Fields: []string{"k", "v"}`)
- **New `prPage.Controls` (`t=`):**
  - `af` — Active floor (60s window) toggle (`pc`, `tg`: `0`/`1`)
  - `cm` — Vision photo/meme chime-ins toggle (`ps`, `tg`: `0`/`1`)
  - `md` — Use Stickers & GIFs in chime-ins toggle (`pe`, `tg`: `0`/`1`)
  - `rh` — Morning ritual local hour stepper (`pi`, `st`: `5`..`12`)
  - `nh` — Night ritual local hour stepper (`pi`, `st`: `18`..`23`)
  - `wd` — Weekly Facility Digest toggle (`pi`, `tg`: `0`/`1`)
  - `wy` — Weekly Digest weekday cycle (`pi`, `st`: `0`..`6`)
  - `wh` — Weekly Digest local hour cycle (`pi`, `st`: `9`,`12`,`18`,`20`,`21`)
  - `rm` — Room-life member notes toggle (`pm`, `tg`: `0`/`1`)
  - `bd` — Member birthdays toggle (`pg`, `tg`: `0`/`1`)
  - `bh` — Birthday announcement hour stepper (`pg`, `st`: `6`..`12`)
  - `ms` — Round member-count milestones toggle (`pg`, `tg`: `0`/`1`)
  - `wb` — Returning-regular welcome-back toggle (`pg`, `tg`: `0`/`1`)
  *(Note: existing `rn` Morning toggle and `rg` Night toggle keep their control codes and move cleanly from `pa` onto `pi`.)*

---

## 3. Pillar 1 — Continuity & Persona Polish

Pure behavioral/reliability upgrades — **zero new toggles, zero Settings UI clutter**.

### 3.1 Reply-to-Bot Continuity Fix (`chat_watch.go`, `chat_history.go`)
- **Current gap:** `chatJobOf` (`chat_watch.go:235`) sets `job.quoted` only when `reply.From.Id != b.Id`, assuming bot messages are already in `chat_history` (12 entries / 2h TTL). Replies to follow-ups (`chat_followup_worker.go`), rituals (`showsup_ritual.go`), banter (`showsup_banter.go`), or older bot messages (>12 turns or 2–24h old in `chat_mine`) lose quoted context and answer blind.
- **Target UX:**
  1. When `reply.From.Id == b.Id`, inspect the thread's rolling `chatReadHistoryEntries` for `entry.MessageID == reply.MessageId`.
  2. If **not** present in the rolling transcript, synthesize `job.quoted` (`Bot: true`, `Name: ""`) directly from `reply.Text` / `reply.Caption` / `[sticker]` / `[photo]` + `chatExtractQuotedMedia` (within existing media download limits).
  3. Record Morning/Night rituals, Weekly Digests, Follow-ups, Banter captions (if any), and Community Milestone/Birthday posts into `chatRememberOwn` so replying to *any* companion post cleanly counts as talking to the bot (when Owner's Conversations is On and audience allows).

### 3.2 Forum-Topic-Isolated Rolling History (`chat_history.go`, `chat_watch.go`)
- **Current gap:** `chatHistoryKey(chatID)` stores one flat list per supergroup (`xenobot:chat:h:<chatID>`), leaking turns across forum topics (while `chat_log.go` already stores and filters `Thread`).
- **Target UX:**
  - Key transcripts by `(chatID, threadID)`: keep `xenobot:chat:h:<chatID>` for `threadID == 0` (non-forum & General topic) and `xenobot:chat:h:<chatID>:t:<threadID>` for `threadID > 0`.
  - Track active thread IDs in a lightweight Redis set `xenobot:chat:ht:<chatID>` (24h TTL) so `applyChatEnabled(ctx, chatID, false, by)` cleans up every topic history key deterministically.

### 3.3 In-Character Empathy / Warmth Gear-Shift (`persona.md` & `persona_uk.md`)
- **Current gap:** Both persona specs enforce "Dry, understated, slightly weary" and cover only Group business vs casual/rude banter (`Two kinds of question`), with no guidance for genuine member distress or heartfelt moments.
- **Target UX:** Add a concise `# Moments that are not a bit` / `# Моменти не для жарту` section to both `persona.md` and `persona_uk.md`:
  - Drop facility sarcasm/banter immediately when a member expresses real loss, grief, illness, acute stress, burnout, or genuine personal celebration.
  - Shift into quiet, unadorned steadiness and warmth — still concise, never preachy or corporate-therapeutic, no exclamation-mark spam, and no joke deflection.
  - Preserve lexical guard, zero-capability disclosure, and brevity rules.

### 3.4 Time-Based Lore Cadence Fallback (`chat_lore.go`)
- **Current gap:** `chatLoreGateScript` fires solely at `>= 150` new messages since last run (6h cooldown, 3/day cap). Smaller groups (30–100 msgs/day) rarely accumulate 150 messages before logs roll off.
- **Target UX:** Trigger a lore update pass when **either**:
  - **Volume trigger (existing):** `>= 150` new non-command messages accumulated, **OR**
  - **Time fallback (new):** `>= 24h` elapsed since last lore attempt **and** `>= 30` real logged messages accumulated since `last_msg_id` (still bounded by the 6h cooldown and 3/day Redis budget).
- Update `settings_pm_hint` / `pm` help text subtly to note updates happen automatically in active or daily conversations (no new switch).

---

## 4. Pillar 2 — Natural Presence Upgrade

### 4.1 Opt-In Short "Active Floor" Window (`pc` -> `af`)
- **Problem:** A natural multi-message follow-up immediately after the bot replies stalls unless the member swipes to reply or re-tags `@bot`.
- **UX Rules (False-Trigger Prevention First):**
  - **Default:** `false` (strictly opt-in).
  - **Eligibility:** Requires Owner's Conversations `On`, excludes Staff Groups and active Lockdowns.
  - **Window Arming:** Only armed when the bot sends a **direct conversation reply** (via `/ask`, `@mention`, reply-to-bot, or an active-floor turn — NOT `/unroll*`, `/judge`, `/referendum`, `/inspect`, or chime-ins) to `userID` in `(chatID, threadID)`. Stores Redis key `xenobot:presence:floor:<chatID>:<threadID>` (TTL **60s**, fields: `userID`, `otherMsgs`, `turnsLeft: 2`).
  - **Window Trigger:** When an unaddressed non-command message (`>= 2` runes, not a forward) arrives in `(chatID, threadID)`:
    - If `msg.ReplyToMessage != nil` (and NOT replying to this bot): they are replying to another human — do NOT trigger; increment `otherMsgs`.
    - If `msg.From.Id != floor.UserID`: increment `otherMsgs`; if `otherMsgs >= 2`, **close the floor early** (the room moved on).
    - If `msg.From.Id == floor.UserID` within `60s` (`otherMsgs <= 1` and `turnsLeft > 0`): decrement `turnsLeft`, refresh TTL to `45s`, and run the conversation prompt with `[SILENT]` **bailout enabled** ("If the user clearly shifted to talking to the room or another person rather than continuing with you, output `[SILENT]` only").
- **Placement:** Row 6 of **`pc` (Room & Catch-Up)**.

### 4.2 Vision-Aware Photo / Meme / Caption Chime-ins (`ps` -> `cm`)
- **Current gap (`chat_chime.go:174`):** `chatChimeCandidate` rejects any message with `len(msg.Text) < 8`, ignoring `msg.Photo`, captions, and meme image documents despite `chat_media.go` already handling image download + Featherless text-fallback gracefully.
- **UX Design:**
  - **Toggle:** `🖼 Photo chime-ins: {state}` (`cm`) on **`ps` (Speaking up)**, default **`false`** (avoids silent image-token cost spikes for existing groups).
  - **Gate:** Requires Owner's Conversations `On`, Message Log `On`, `ChimeMode > Off`, excludes Staff Groups. (If Owner's provider is Featherless without vision, `chatConverse` naturally degrades or falls back cleanly; screen body on `ps` displays a brief note if current provider is text-only or notes caption fallback).
  - **Runtime rules:**
    - When `cm == true`, `chatChimeCandidate` admits `msg.Photo` (non-spoiler, attached as 1 image via `chatPrepareMedia`) and `msg.Caption` (`>= 8` runes on photos/GIFs/videos).
    - **Separate vision cooldown:** At most **1 vision chime-in per 15 min** per chat (respecting existing `ChimeMode` daily cap & cooldown) so meme-heavy rooms stay balanced and cheap.

### 4.3 Mood-Tagged Stickers & GIFs + Chime-In Media Drop (`pe` -> `pp`, `md`)
- **Current gap (`showsup_banter.go`, `models/chat_presence_media.go`):** `ChatPresenceMedia.Label` (`size:16`) stores `sticker.Emoji` for stickers and `""` for GIFs, and `showsUpBanter` picks randomly by `Kind` ignoring `Label` completely.
- **UX Design (Zero schema migration needed — reuses `ChatPresenceMedia.Label`!):**
  - **1. Mood Tagging on `pe` (`Stickers and GIFs`):**
    - On upload in PM (`settingsActPresenceMediaAdd = "pd"`):
      - Stickers auto-tag `Label = sticker.Emoji` (existing behavior).
      - GIFs accept an optional emoji caption on upload (e.g., caption `"🔥"` auto-stores `Label = "🔥"`), AND after saving a GIF, `pe` displays a **1-row Quick Mood Bar** (`a=pp`) beneath the prompt/preview:
        `[😂] [❤️] [🔥] [👏] [😭] [➖]` (6 compact 1-emoji buttons in 1 row! Tapping sets `Label` on that GIF ID; `[➖]` clears the tag).
      - In the `pe` numbered item list (`1..10`), show each item's current mood tag (`1. GIF [🔥]`, `2. Sticker [😂]`), and tapping a small tag indicator or adding a GIF surfaces that 1-row mood bar without bloating `pe` beyond 6 rows!
  - **2. Mood-Matched Banter (`showsup_banter.go`):**
    - Map incoming sticker emoji / reply emoji / reaction context into 6 mood clusters (`laugh`, `warm`, `hype`, `surprise`, `sad`, `approve`).
    - When picking from `ChatPresenceMedia`, weight items matching the mood cluster first; if none match, fall back cleanly to any item of that `Kind` (never going dead silent just because no exact emoji matches).
  - **3. Optional Chime-in Media Drop (`md` on `pe`):**
    - Toggle: **`💭 Use in chime-ins: {state}`** (`md`, default `false`) inside **`pe`** (frees `pa` & `ps` from extra toggles; requires `MediaBanter` + `ChimeMode > Off`).
    - When a chime-in fires (or on high-energy/funny burst when no text chime-in is chosen), allow emitting a matching `ChatPresenceMedia` sticker/GIF (up to `1 / 30 min` cooldown).

### 4.4 Consolidated Rituals & Digest Sub-page (`pa` -> `pi`, `po`) + `/setritual` / `/unsetritual`
- **Problem:** `pa` (`Gestures`) is currently **`8 / 8` rows** full, leaving zero room for Morning hour (`05:00–12:00`), Night hour (`18:00–23:00`), topic binding, or the Weekly Facility Digest.
- **Structural UI Solution (`pa` -> `pi`):**
  - On **`pa` (Gestures)**, replace Row 6 (`🌅 Morning`) + Row 7 (`🌙 Night`) with **ONE** navigation row: **`🕯 Rituals & Digest →`** (`a=pi`).
  - **`pa` shrinks from `8 / 8` rows to `7 / 8` rows** (even freeing 1 row!), and its body text prints a 1-line summary (e.g., `Rituals: Morning 09:00 · Night 22:00 · Digest Sun 20:00` or localized `Off`).
  - **`pi` (Rituals & Digest)** runs inside `prPage` (NOT a 32nd page!), requires `settingsRightChangeInfo` + Conversations `On`, excludes Staff Groups:

  **Exact `pi` Keyboard Layout (7 rows default, 8 rows max with custom topic linked):**
  1. `[🌅 Morning greeting: {state}]` (`tg`, `p=pr`, `t=rn`) — full-width `<= 40` runes
  2. `[ −1h ]` `[ 09:00 ]` `[ +1h ]` (`st`, `p=pr`, `t=rh`, clamped `5..12`, `"·"` bounds) — 3 buttons
  3. `[🌙 Night greeting: {state}]` (`tg`, `p=pr`, `t=rg`) — full-width `<= 40` runes
  4. `[ −1h ]` `[ 22:00 ]` `[ +1h ]` (`st`, `p=pr`, `t=nh`, clamped `18..23`, `"·"` bounds) — 3 buttons
  5. `[🗞 Weekly digest: {state}]` (`tg`, `p=pr`, `t=wd`) — full-width `<= 40` runes
  6. `[ 📅 Sun ]` (`st`, `t=wy`, cycles `0..6`) | `[ ⏰ 20:00 ]` (`st`, `t=wh`, cycles `9,12,18,20,21`) — 2 half-width cells (`<= 20` runes each!)
  7. *(Conditional, only when `RitualThreadID > 0`)* `[🗑 Unlink ritual topic]` (`a=po`) — 1 full-width button
  8. `[◀ Back]` (`a=pa`) | `[✕ Close]` (`a=cl`) — 2 buttons

- **Topic Binding (`/setritual` & `/unsetritual`):**
  - Mirrors `/setarchive` inside forum topics (`presence_archive.go:162`): admin with `CanUserChangeInfo` runs `/setritual` inside any forum topic to pin Morning, Night, Weekly Digest (and optional Birthdays/Milestones if desired, or rituals specifically) to that `MessageThreadId`. `/unsetritual` (or `🗑 Unlink ritual topic` on `pi`) resets `RitualThreadID = 0` (posts in General / main group).
  - **Backup rule:** `RitualThreadID` is omitted on export and zeroed/preserved on import (`BackupModulePresence`), matching `ArchiveThreadID`.
- **Lore-Aware Rituals & Weekly Facility Digest Behavior:**
  - All scheduling uses group local timezone (`chatClock(ctx, chatID)`).
  - Morning (`RitualHourMorning`, default `9`) & Night (`RitualHourNight`, default `22`) inject up to 4 top notes from `chat_group_lore` (when `LoreEnabled`) into `chatRitualRequest` so greetings reference real recent inside jokes/themes lightly without repetition.
  - **Weekly Facility Digest (`DigestEnabled`, default `false`, `DigestWeekday = 0` Sun, `DigestHour = 20`):**
    - Requires Conversations `On` AND (`LogEnabled` OR `LoreEnabled`). Skips quiet weeks (`< 20` logged messages or `< 3` active days).
    - Posts once per ISO week in-character: condensed 4–6 bullet recap covering highlighted posts (if any), main conversation themes/lore shifts of the week, upcoming/recent birthdays (only if `BirthdaysEnabled`), and a brief sign-off (`<= 900` chars).

---

## 5. Pillar 3 — Deeper Memory, Recognition & Transparency

### 5.1 Chime-ins Read Triggering Member's Notes (`chat_chime.go`)
- When `chat_chime.go` evaluates/generates a chime-in triggered by `userID`'s message AND Owner's `MemoriesEnabled == true`:
  - Read `membermem.Get(ctx, chatID, userID)` fresh from DB and include those notes in `chatChimeRequest` (`MemberNotes`, no user ID/username).
  - Read-only during chime-ins (only direct replies or opt-in Room-life notes write memory). Zero extra settings toggle; noted in `pm` help text, `/features`, and `chat_help_msg`.

### 5.2 PM-Delivered `/memories` Inspector & Pruner (`chat_converse.go` / `chat_memories_cmd.go`)
- **Privacy Guarantee (Critical):** A member's notes are **NEVER** posted publicly in a group chat.
- **Invocation Flows:**
  1. **In a group (`/memories`):**
     - Immediately attempts `b.SendMessage(user.Id, ...)` with that group's interactive memory card for `(chat.Id, user.Id)`.
     - If PM succeeds: replies in group with a minimal confirmation (`"📬 Sent your memories for this group to private chat."`).
     - If PM fails (user hasn't started bot in PM / blocked): replies in group with a clean inline deep-link URL button `[📬 Open in PM]` pointing to `https://t.me/<bot>?start=memories_<chatID>` (registered via `RegisterDeepLinkHandler("memories_", ...)`).
  2. **In private chat (`/memories` or `/start memories_<chatID>`):**
     - `/start memories_<chatID>` opens that group's card directly.
     - Plain `/memories` lists all groups where `user.Id` currently holds non-stale `chat_member_memories` rows (`ListUserChats` using an index on `user_id`), paginated at `<= 6` group buttons per page + `[✕ Close]` (`<= 8` rows total). If none exist: shows `"I don't hold any memory notes about you in any group right now."`.
- **PM Memory Card Screen & Keyboard (`mem` namespace):**
  - Body text (`<= 2,800` UTF-16 even at max 12 × 200-rune notes):
    - Header (`🧠 Your memories in <Group Title>`), privacy reminder (`Only used here when replying to you; idle notes expire after 180 days`), and numbered list `1. <note>` .. `N. <note>`.
  - Keyboard (`<= 5` rows max for all 12 notes):
    - Rows 1–3 (`1..12` rendered **4 buttons per row**): `[🗑 1] [🗑 2] [🗑 3] [🗑 4]`, etc.
    - Bottom Row: `[🧹 Clear all]` (`mem|v1|a=x&c=<chatID>`) | *(if >1 group or opened in PM)* `[◀ Groups]` (`mem|v1|a=l`) | `[✕ Close]` (`mem|v1|a=z`).
    - Pressing `🧹 Clear all` swaps the bottom row in-place to `[⚠️ Confirm clear]` (`mem|v1|a=y&c=<chatID>`) | `[Cancel]` (`mem|v1|a=o&c=<chatID>`) to prevent accidental wipes (while `/forgetme` remains the instant nuke).
- **Idempotency via Note Hash (Double-Tap Safe):**
  - Each `[🗑 N]` button encodes `mem|v1|a=d&c=<chatID>&h=<8hex>` (first 8 hex chars of FNV-1a/SHA256 of the normalized note text).
  - Deleting matches the exact note hash inside `membermem.ReplaceIf` rather than positional index `N`, so rapid double-taps on `[🗑 1]` never accidentally delete note #2!
  - All `mem` callbacks measure **`10`–`45` bytes** (`<= 64` bytes even for min `int64` chat IDs).

### 5.3 Opt-In Lightweight Room-Life Memory & Follow-Up Capture (`pm` -> `rm`)
- **Control:** `💬 Room-life notes: {state}` (`rm`, default `false`) on **`pm` (Remembers)**.
- **Strict Gates:** Requires Owner's Conversations `On` + Owner's Message Log `On` + Owner's Memories `On`, excludes Staff Groups and active Lockdowns.
- **Capture & Noise Rules:**
  - Observes unaddressed non-command messages (`>= 20` runes, non-forward, non-bot) batched on a lightweight per-user cooldown (at most 1 extraction candidate per member per 60 minutes, queued at low priority behind addressed replies in `chatMemoryQueue`) so quiet regulars who share real life context with the room (`"moving to Lisbon next month"`, `"starting night shifts Monday"`) can be remembered gently and followed up on without pinging `@bot`.
  - Turning `Memories` off (Owner) still deletes all `chat_member_memories` rows immediately; turning `Room-life notes` off stops ambient capture while keeping existing notes until `/forgetme`, `/memories` pruning, or 180-day expiry.
- **Exact `pm` Row Budget:**
  - Row 1: `📚 Lore: {state}` (`lo`)
  - Row 2: `📅 Follow-ups: {state}` (`fu`)
  - Row 3: `💬 Room-life notes: {state}` (`rm`)
  - Row 4 *(if Lore On)*: `📜 Show lore` (`pl`)
  - Row 5 *(if Lore On)*: `🗑 Clear lore` (`pq`)
  - Row 6: `[◀ Back]` | `[✕ Close]` -> **4 rows (Lore Off) / 6 rows (Lore On)**, comfortably `<= 8`.

---

## 6. Pillar 4 — Feature Discoverability, Birthdays & Community Milestones

### 6.1 Dynamic `/features` Group Card (`Presence` Module)
- **Purpose:** One clean, self-updating directory command so any member can see which companion features this group actually has turned on—never showing disabled commands or noise.
- **UX Rules:**
  - **In a normal group:** Inspects cached `chatconv.Get`, `presence.Get`, and `greeting`/community settings and renders ONLY enabled categories/items (`<= 1,500` UTF-16 units):
    - **💬 Conversations & Catch-up** *(only if `chatconv.Enabled`)*: `@bot` / `/ask` · `/unrollshort` & `/unrolllong` *(if `LogEnabled`)* · `/memories` & `/forgetme` *(if `MemoriesEnabled`)* · Active floor *(if `ActiveFloor`)* · Chime-ins *(if `ChimeMode > 0`)*
    - **🎮 Group Toys** *(if `ReferendumEnabled` or `InspectEnabled`)*: `/referendum` · `/inspect`
    - **✨ Presence & Gestures** *(if any reaction/archive/gesture active)*: Emoji reactions / AI reactions / Cat stickers · `🤓` Translate · `🫡` Remind me · `🏆` Archive · `✍` PM brief · Stickers & GIFs · Morning / Night / Weekly Digest
    - **🎂 Community & Milestones** *(if `BirthdaysEnabled` or `MilestonesEnabled` or `WelcomeBackEnabled`)*: `/birthday` · Member-count milestones · Welcome-backs
  - **Empty state:** If nothing is enabled -> `"No companion features are currently enabled in this group."` (appends `"Admins can configure them in /settings."` when caller is admin).
  - **Staff Group:** Replies `"Companion features are turned off in Staff Groups."` (matches fail-closed posture).
  - **Private Chat:** Replies `"Run /features inside a group to see what's enabled there."`
  - **Controls:** Supports standard `disabling` module (`/disable features`) and a lightweight 15s per-chat group reply cooldown against command spam.

### 6.2 Community & Birthdays Sub-Page (`pc` -> `pg`)
- **Mounting Point:** Row 7 on **`pc` (Room & Catch-Up)** (`🎊 Birthdays & milestones →`, action `a=pg`), keeping `pr`'s `8/8` layout (and `settings_presence_test.go:319` `kb[1]` assertion) **100% intact** while putting `pc` at **`8 / 8` rows**.
- **Access & Zero-AI Principle:**
  - Requires `settingsRightChangeInfo`, excludes Staff Groups.
  - **Zero AI dependency:** Works even when Owner's Conversations is `Off` and zero AI provider keys are configured! All announcements use clean deterministic localized strings in all 8 locales using the group's timezone (`chatClock`).
- **Exact `pg` Keyboard Layout (5 rows total -> `<= 8` rows):**
  1. `[🎂 Birthdays: {state}]` (`tg`, `p=pr`, `t=bd`, default `false`) — full-width
  2. `[ −1h ]` `[ 09:00 ]` `[ +1h ]` (`st`, `p=pr`, `t=bh`, clamped `6..12`, `"·"` bounds) — 3 buttons
  3. `[🎉 Group milestones: {state}]` (`tg`, `p=pr`, `t=ms`, default `false`) — full-width
  4. `[👋 Welcome back: {state}]` (`tg`, `p=pr`, `t=wb`, default `false`) — full-width
  5. `[◀ Back]` (`a=pc`) | `[✕ Close]` (`a=cl`) — 2 buttons
  *(If `RitualThreadID > 0`, optionally obey `RitualThreadID` for birthdays/milestones or keep milestones in General where joins occur; `pg` clearly states timezone used is `/timezone` and turning Birthdays off deletes saved group birthdays.)*

### 6.3 Opt-In Member Birthdays (`/birthday`)
- **Single multi-form command (`Presence` module):**
  - `/birthday` — shows your saved birthday in this group (e.g., `"🎂 Saved birthday here: March 14"` + inline `[🗑 Remove]` button `bdy|v1|a=d&c=<chatID>`, 30B) or usage instructions if unset.
  - `/birthday <date>` — parses unambiguous formats (`DD.MM`, `DD-MM`, `YYYY-MM-DD`, `Mar 14`, `14 March` — **discarding any year**, storing ONLY `(birth_month, birth_day)` so birth year / age PII is never stored!). If an input like `04/05` is ambiguous (`<= 12` on both sides), replies with explicit format hint `"Please write the month name (e.g. /birthday May 4) or YYYY-MM-DD."`.
  - `/birthday off` / `clear` / `remove` — immediately deletes `(chatID, userID)` birthday row.
  - Refuses cleanly if `BirthdaysEnabled == false` in that group (`"Birthdays aren't enabled in this group."`).
- **Calendar & Announcement Rules:**
  - Leap day (`Feb 29`) celebrates on **Feb 28** in non-leap years (explicitly stated on save).
  - Scheduled hourly worker checks groups with `BirthdaysEnabled == true` where local hour (`chatClock`) matches `BirthdayHour` (default `9`), posting **one consolidated group greeting per day** (deduplicated per `(chatID, local_YYYY-MM-DD)` via DB/Redis claim) listing all members whose birthday falls on that local date (capped at reasonable chunk size), using clickable mentions or plain names if privacy-restricted.
- **Strict Auto-Deletion Lifecycle:**
  1. Member leaves / is kicked / banned (`greetings.go` `leftMember` hook) -> deletes `(chatID, userID)` birthday row immediately.
  2. `/forgetme` (`chatForgetMemberAt`) -> deletes `(chatID, userID)` birthday row alongside `membermem`, `followup`, and `reminder`.
  3. Admin turns `Birthdays` `Off` (`pg`) OR runs `Backup` reset -> deletes all `chat_member_birthdays` rows for `chatID`.

### 6.4 Community Milestones & Returning-Regular Welcomes (`greetings.go` + lightweight tracker)
- **1. Round Member-Count Milestones (`MilestonesEnabled`):**
  - Evaluated inside `greetings.go` `newMember` hook (excluding Staff Groups and active Lockdowns), reading `b.GetChatMemberCount(chat.Id)` (Redis-throttled once per 60s during join bursts).
  - **Milestone Ladder:** `50, 100, 250, 500, 1000, 2500, 5000, 10000` (and every `+5000` thereafter).
  - **High-Water-Mark Anti-Spam:** Store `last_announced_milestone` per `chatID`. Only triggers when `count >= nextMilestone && nextMilestone > lastAnnouncedMilestone`, preventing repeat posts if members oscillate around `99 <-> 100`.
- **2. Returning-Regular Welcome-Back (`WelcomeBackEnabled`):**
  - **Zero hot-path Postgres load:** When `WelcomeBackEnabled == true`, message path checks a 24h Redis key `xenobot:presence:seen:<chatID>:<userID>:<UTC_date>` (`SETNX` with 26h TTL). Only the **first message per user per day** increments `active_days` and updates `last_active_at` in `chat_member_activity(chat_id, user_id)`.
  - **Trigger Qualification (no noise):** A member triggers a welcome-back post iff:
    1. Prior `active_days >= 10` (an established regular across 10+ distinct days, never a one-off visitor),
    2. Gap `(now - prev_last_active_at) >= 30 days`,
    3. `(now - last_welcomed_at) >= 60 days` (anti-repeat cooldown),
    4. Group has `WelcomeBackEnabled == true` and is NOT locked down / NOT Staff Group,
    5. Per-chat global cool-down (`1 welcome-back per 30 min`) prevents floods if several old regulars return together.
  - **Lifecycle:** Rows in `chat_member_activity` expire lazily / delete on `leftMember`? *(Careful! If a regular leaves and rejoins 3 months later, `newMember` handles standard welcome, whereas silent absences stay intact; `/forgetme` and disabling `WelcomeBackEnabled` wipe the member's/chat's activity row cleanly!)*

---

## 7. Unified End-State Page & Callback Matrix

### 7.1 Final Page Row Budget Across Every Modified Screen
| Screen | Key / Action | End-State Row Breakdown | Total Rows | Max | Safe? |
|---|---|---|---|---|---|
| Main Presence | `pr` | `[1, 5, 1, 3, 1, 2, 2, 2]` *(unchanged)* | **8** | 8 | Yes (`kb[1]` preserved) |
| Room & Catch-Up | `pc` | `ax`, `ve`, `pb`, `rf`, `in`, **`af`**, **`pg`**, `Back\|Close` | **8** | 8 | Yes |
| Speaking Up | `ps` | `cn`, `tn`, `vm`, **`cm`**, `h`, `d`, `Back\|Close` | **7** | 8 | Yes |
| Remembers | `pm` | `lo`, `fu`, **`rm`**, `(pl)`, `(pq)`, `Back\|Close` | **4–6** | 8 | Yes |
| Gestures | `pa` | `tw`, `rq`, `hg`, `mz`, `pe`, **`pi`**, `Back\|Close` | **7** | 8 | Yes (freed 1 row) |
| **Rituals & Digest** | `pi` | `rn`, `rh[-/+]`, `rg`, `nh[-/+]`, `wd`, `wy\|wh`, `(po)`, `Back\|Close` | **7–8** | 8 | Yes |
| Stickers & GIFs | `pe` | **`md`**, `pd`, `(pp 6-emoji bar)`, `(items 1..10)`, `Back\|Close` | **4–6** | 8 | Yes |
| **Community & Birthdays** | `pg` | `bd`, `bh[-/+]`, `ms`, `wb`, `Back\|Close` | **5** | 8 | Yes |
| **PM `/memories` Card** | `mem` | `(1..3 rows of 4x 🗑 N)`, `Clear\|Groups\|Close` | **2–4** | 8 | Yes |

### 7.2 Worst-Case Callback Lengths (`<= 64` Bytes Guaranteed)
Tested against Telegram's `64`-byte limit with min `int64` supergroup ID (`-1009999999999999999`, 20 bytes) and 8-digit item IDs:
- `settings|v1|a=tg&c=-1009999999999999999&p=pr&t=af&v=1` -> **54 bytes** (`<= 64`)
- `settings|v1|a=st&c=-1009999999999999999&p=pr&t=bh&v=12` -> **55 bytes** (`<= 64`)
- `settings|v1|a=pi&c=-1009999999999999999` -> **35 bytes** (`<= 64`)
- `settings|v1|a=pp&c=-1009999999999999999&k=99999999&v=5` -> **57 bytes** (`<= 64`)
- `mem|v1|a=d&c=-1009999999999999999&h=a1b2c3d4` -> **45 bytes** (`<= 64`)
- `mem|v1|a=y&c=-1009999999999999999` -> **34 bytes** (`<= 64`)
- `bdy|v1|a=d&c=-1009999999999999999` -> **34 bytes** (`<= 64`)

---

## 8. Locale, Fact-Sheet & Backup Strategy

### 8.1 `chat_help_msg` Compaction Strategy (Solving the 17-Unit `pt.yml` Tightrope)
Because `pt.yml` `chat_help_msg` currently consumes **3979 / 3996** UTF-16 units (`TestShowsUpHelpTexts` enforces `<= 3996`):
1. **Add `/memories` bullet** under `Commands for everyone`:
   `• /memories — sends your memory notes here to private chat so you can read or remove them.` (~95 UTF-16 units).
2. **Update `Notes` memory clause:** Replace `"no one else can read them"` with `"only you can read yours via /memories"`.
3. **Reclaim ~250–350 UTF-16 units** in all 8 locales by tightening repetitive wording in the `Message log`, `Chime-ins`, and `Notes` paragraphs (e.g., repeating `"in /settings in a private chat with me"` 3 times -> once in `Notes` + concise `"in /settings"` elsewhere; trimming verbose clauses without dropping ANY factual privacy/scope statement or ANY test-asserted words like `notes`, `follow-ups`, `reminders`, `/referendum`, `/inspect`, `/forgetme`).
4. **Target post-edit budget:** Keep `pt.yml` `<= 3750` UTF-16 units (`>= 246` units of headroom under `3996`).

### 8.2 `presence_help_msg`, `factsheet.go` & Active Badge Count
- **`presence_help_msg` (`>= 2,580` UTF-16 headroom everywhere):** Document `/features`, `/birthday`, `/setritual`, `/unsetritual`, and mention active-floor, photo chime-ins, weekly digest, and Community & Birthdays concisely while preserving all existing test tokens (`🤓`, `🫡`, `🏆`, `/settings`, `settings_pa_title`).
- **`factsheet.go` (`len(factSheetEntries) == 32` unchanged):**
  - Under `"Chat"`: add `"/memories"` to `Commands` (keeping `"memories"` in `DefaultHelpRegistry().AltHelpOptions["Chat"]` synced).
  - Under `"Presence"`: add `"/features"`, `"/birthday"`, `"/setritual"`, `"/unsetritual"` to `Commands`, and mention `active_floor`, `chime_media`, `rituals`, `weekly_digest`, `room_memory`, `birthdays`, `milestones`, `welcome_back` in `Settings` / `StaticSystemText` (ensuring every `/cmd` token in `StaticSystemText` passes `helpers.IsBotCommand`).
- **`settingsPresenceCountActive` (`settings_presence.go`):** Update badge count cleanly on main Settings menu button `Presence` (`N / 17` or group logically, keeping all existing badge assertions updated in `settings_presence_test.go`).
- **New `settingsLocaleLimits` & `settingsAlertKeys`:**
  - Full-width toggle keys (`settings_btn_pc_active_floor`, `settings_btn_ps_chime_media`, `settings_btn_pm_room_memory`, `settings_btn_pe_chime_drop`, `settings_btn_pa_rituals`, `settings_btn_pc_community`, `settings_btn_pi_digest`, `settings_btn_pi_unlink`, `settings_btn_pg_birthdays`, `settings_btn_pg_milestones`, `settings_btn_pg_welcomeback`): assert **`<= 40` runes** rendered (`✅ ` / `❌ `).
  - Half-width grid cells (`settings_btn_pi_day_*`, `settings_btn_pi_hour_*`): assert **`<= 20` runes** rendered.
  - Any new alert keys (e.g., mood tag applied, topic unlinked): register in `settingsAlertKeys` (**`<= 200` runes, plain text, no HTML tags**).

### 8.3 `BackupModulePresence` & Copy-Settings Parity
Add the new portable boolean/scalar fields to `models.ChatPresence` and `PresencePortableBackup` (`omitempty` at defaults so existing JSON exports stay byte-compatible):
- `ActiveFloor bool` (`active_floor,omitempty`)
- `ChimeMedia bool` (`chime_media,omitempty`)
- `ChimeMediaDrop bool` (`chime_media_drop,omitempty`)
- `RitualHourMorning int` (`ritual_hour_morning,omitempty` — default `9`)
- `RitualHourNight int` (`ritual_hour_night,omitempty` — default `22`)
- `DigestEnabled bool` (`digest_enabled,omitempty`)
- `DigestWeekday int` (`digest_weekday,omitempty` — default `0` Sun)
- `DigestHour int` (`digest_hour,omitempty` — default `20`)
- `RoomMemoryEnabled bool` (`room_memory_enabled,omitempty`)
- `BirthdaysEnabled bool` (`birthdays_enabled,omitempty`)
- `BirthdayHour int` (`birthday_hour,omitempty` — default `9`)
- `MilestonesEnabled bool` (`milestones_enabled,omitempty`)
- `WelcomeBackEnabled bool` (`welcome_back_enabled,omitempty`)
- **Non-portable / NEVER exported:** `RitualThreadID` (strip on export, keep `0` on import just like `ArchiveThreadID`), `chat_member_birthdays`, `chat_member_activity`, `last_announced_milestone`, and `chat_member_memories`. Clearing/turning off `BirthdaysEnabled` or `WelcomeBackEnabled` on import or `Clear` deletes stored rows cleanly just like `importShowsUpData` / `importRemembersData`.

---

## 9. Recommended Implementation Ordering & Pitfalls to Avoid

1. **Recommended Phase Grouping:**
   - **Phase A — Continuity & Persona Foundation:** Reply-to-bot quoted reconstruction, `(chatID, threadID)` Redis transcripts, `persona.md`/`persona_uk.md` warmth gear-shift, 24h+30msg lore cadence fallback. *(Zero UI risk, immediate daily quality win.)*
   - **Phase B — Natural Presence Upgrade:** Active floor (`pc` -> `af`), vision photo/meme chime-ins (`ps` -> `cm`), mood-tagged stickers/GIFs + chime drop (`pe` -> `pp`, `md`), consolidated `pi` Rituals & Digest sub-page + `/setritual`/`/unsetritual`.
   - **Phase C — Memory Transparency & Room-Life:** Chime-in member note reads, PM `/memories` inspector & hash-safe pruning, opt-in room-life note capture (`pm` -> `rm`), `chat_help_msg` compaction for `pt.yml`.
   - **Phase D — Discoverability & Community Milestones:** Dynamic `/features` card, `pc -> pg` Community & Birthdays sub-page, `/birthday`, round member-count milestones, returning-regular welcome-backs, full `BackupModulePresence` + `CopySettings` + `factsheet.go` + 8-locale verification.

2. **Watch-Outs / Anti-Patterns:**
   - **Never change `pr` row layout lightly:** `settings_presence_test.go:319` directly indexes `kb[1]`, and `pr` is 8/8 full. Keep `pr` untouched and mount Community & Birthdays inside `pc` Row 7.
   - **Never use action code `"cy"` or duplicate `"rg"`/`"rn"`:** `cy` already belongs to Copy Settings; moving `rn`/`rg` onto `pi` keeps their control codes while retiring their `pa` rows.
   - **Never put `/features` or `/birthday` in `chat_help_msg`:** `pt.yml` only has 17 UTF-16 units left under `3996`. Put them under `Presence` (`presence_help_msg`).
   - **Never leak `/memories` or `room_memory` into groups or backups:** `/memories` delivers ONLY via PM (or PM deep link button), and member birthdays / activity / memories never travel in exports.
