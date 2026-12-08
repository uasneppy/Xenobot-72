# Xenobot-72

## What This Is

Xenobot-72 is a Go Telegram group-management bot. It runs only for my own communities, and the goal is to make it work more like GroupHelp. v1.0 shipped a **Staff Group** (one Telegram group of trusted admins that bans, mutes or kicks someone in every linked group with one command), durable raid lockdowns with automatic triggers, a Turnstile web captcha and a first button settings menu. v1.1 (shipped 2026-11-13) moved every group setting into the bot's private chat behind buttons, owner-gated, and added member screening (name, profile photo, channel and AI spam-name rules with per-rule punishments), message deletion (service messages, the bot's own messages, commands, edits, self-destruct) and list pages for blacklists, filters and notes. v1.2 (shipped 2026-11-24) added group Conversations (in-character AI replies via Anthropic/Google), per-group custom event messages and optional paced PM copies across all moderation/screening/lockdown events, punishment tuning (timed punishments, escalation ladder, warn expiry, manual command defaults, reason shortcuts, appeal button, advanced thresholds, plain tone, copy settings), and a private-chat Backup page with custom messages inside `/export` and `/import`. v1.3 (shipped 2026-11-27) added Interactive Presence: `"message_reaction"` handling, zero-AI Emoji Consensus and `👎` Retraction, restrained contextual AI emoji reactions with vision, Unicode-safe smarter static reactions and cat-sticker micro-triggers, Crowd-Picked Highlights ("Facility Archive") with `/setarchive` and Backup parity, ambient room context in Conversations, opt-in vocative addressing, reply-free `/unroll*` catch-up and silent `✍` PM briefs, AI-drafted `/referendum` polls with deadpan tie-breakers, and playful vision `/inspect` verdicts. v1.4 (shipped 2026-12-02) made the bot a more real member of the room (per-member notes, chime-ins, tone, group lore, dated follow-ups, reaction commands, stickers and GIFs, timezone rituals) and v1.5 (shipped 2026-12-06) added AI guardrails (lexical guard, anti-hallucination rules, a shared output guard and two-level access and directive-trust controls). v1.6 (shipped 2026-12-08) made the companion feel continuous and transparent: topic-isolated memory and quote continuity, an opt-in active-floor window, vision-aware chime-ins, mood-aware stickers and GIFs, configurable rituals and a Weekly Facility Digest, member-visible `/memories` and opt-in room-life memory, a dynamic `/features` card, opt-in birthdays, round member-count milestones and welcome-backs.

## Core Value

My trusted staff can protect every one of my communities from one place. We act on a bad actor across all groups at once, and the bot never lets anyone act in a group where they aren't an admin.

## Current State

**Shipped: v1.6 Community Companion (Phases 44–47, 2026-12-08).** 4 phases, 17 plans, 39 tasks, 16 requirements (`CONT-01..04`, `FLOW-01`, `CHIME-01`, `BANTR-01`, `RIT-01..02`, `MEM-01..03`, `DISC-01`, `MIL-01..03`), all satisfied in the milestone audit (`tech_debt`: integration 7/7, flows 5/5). Zero new Go dependencies, zero new handler groups and zero new shutdown drains in the milestone (the 70 s webhook worst case and `stop_grace_period: 75s` are unchanged). The live Telegram checks of Phases 44, 46 and 47 were deferred by the owner and the milestone was closed with acknowledged verification overrides (see STATE.md `Deferred Items` and each phase's `*-UAT.md`).

What v1.6 delivered:
- **Continuity & Persona Polish (Phase 44):** topic-isolated rolling history `(chatID, threadID)`, atomic companion turn recording across all producers, `lexguard`-gated reply-to-bot quote continuity, EN/UK empathy gear-shift, and a 24 h / 30-message small-group lore cadence fallback.
- **Natural Presence Upgrade (Phase 45):** opt-in 60 s active-floor continuation with a `[SILENCE]` escape, vision-aware photo/sticker/GIF chime-ins with Featherless text-only fallback, five-mood sticker/GIF banter with an optional chime-in drop, `/setritual` and `/unsetritual`, configurable morning/night hours and a privacy-gated Weekly Facility Digest.
- **Deeper Memory, Recognition & Transparency (Phase 46):** chime-ins read the triggering speaker's own notes (Memories on, fails closed on `/forgetme`), member-facing `/memories` in the member's own private chat with hash-addressed pruning and a two-tap Clear all, and opt-in ambient room-life memory behind the admins' `rm` switch plus the owner's three switches.
- **Feature Discoverability, Birthdays, Milestones & Full Parity (Phase 47):** cached `/features` card listing only what is on in the group, opt-in `/birthday` (month and day only, a `bdy|v1` remove button, one quiet consolidated greeting per local day), round member-count milestones, returning-regular welcome-backs, the private `cb` Settings sub-page, and erase-on-leave, `/forgetme`, switch-off and Backup reset retention for every new table.

**Previously shipped: v1.5 AI Guardrails, Anti-Hallucination & Authority Control (Phases 40–43, release v3.7.0).** Delivered `xenobot/utils/lexguard` 12-category lexical core, system-prompt anti-hallucination and Xenobot-72 fact sheet, write/read storage hygiene, shared post-generation output guard (`chat_guard.go`) with 1 silent retry then drop across all AI lanes, and two-level per-group LLM access (`audience`) and directive trust (`trust_level`) controls.

**Previously shipped: v1.4 A Real Member (Phases 36–39, releases v3.2.0–v3.5.1).** Phases 36–37 shipped outside GSD (`v3.2.0`–`v3.4.1`) and Phases 38–39 shipped through GSD in `v3.5.0`–`v3.5.1`. Phase 40 (*Bigger Bets*: voice replies, small games, AI welcome) remains deferred.

**Previously shipped: v1.3 Interactive Presence (2026-11-27).** Five phases (31 to 35), 34 plans, 23 requirements (`PRES-01..05`, `REACT-01..05`, `COMM-01..05`, `CHAT-01..05`, `TOYS-01..03`). All 5 phases are verified `passed`, security-audited (`SECURED`, 0 open threats across 81 checks), and cross-phase integration-checked (`23/23` wired); `make lint`, `make check-translations`, `make check-docs`, `make test-shard-check`, and `-race` package suites pass. Live Telegram group walkthroughs and opt-in PostgreSQL `make test-postgres-integrity` remain deferred to owner deployment.

What v1.3 delivered:
- **Presence Foundation & Zero-AI Social Reactions (Phase 31):** `"message_reaction"` updates, `chat_presence` persistence (`skipLocal`), shared Staff/lockdown gate, private `Presence` Settings page (`pr`), `AvailableReactions`-validated reaction API (`IsBig: false`, 24 h `bot_react`), Emoji Consensus (≥ 3 distinct members), and `👎` Retraction (`[]gotgbot.ReactionType{}`).
- **Contextual AI Emoji Reactions (Phase 32):** Owner×Admin runtime double-gating, `chatPresenceQueue` under `StopChat`, cross-replica Redis gap/cooldown/roll/`react:b` gate, 3-provider JSON picker (`MaxTokens = 512`, all 73 standard emojis ∩ `AvailableReactions`, non-tripping error shedding), and `chat_media.go` vision with Featherless `text_only` fallback.
- **Smarter Static Reactions, Highlights Archive & Backup Parity (Phase 33):** Unicode rune-boundary static matching, captions, chance %, cooldowns, `ctx.Data` AI handoff, zero-AI cat-sticker micro-triggers, `/setarchive`/`/unsetarchive` Crowd-Picked Highlights with PostgreSQL deduplication, and `BackupModulePresence` / `BackupModuleReactions` parity (excluding `chat_conversations` and keeping `copy_settings.go` untouched).
- **Room-Aware Conversations & Frictionless Catch-Up (Phase 34):** Timestamped `chat_log` (`At: msg.Date`) with thread-isolated queries, deduplicated Ambient Room Context, opt-in vocative addressing, reply-free `/unrollshort`/`/unrolllong <N|me|2h> [pm]`, and silent `✍` react-to-brief in PM.
- **Interactive Group Toys (Phase 35):** AI-drafted native polls (`/referendum`, `toy:b` budget) with `handlers.NewPoll` deadpan tie-breakers, plus playful vision `/inspect` verdicts paired with `bot_react`-tracked reaction emojis.

Previously shipped in **v1.2 Conversations, Custom Messages and Tuning (2026-11-24)** (Phases 20–30, 87 plans):
- **Conversations (Phase 20):** owner-enabled per-group AI replies in character as Xenobot-72 via Anthropic or Google (`ENABLE_CHAT`, 2-tap data notice card, never in private chat).
- **Messages engine, Messages page & manual punishments (Phase 21):** per-group custom text, one media item, URL buttons, and Silent switch on one shared renderer with default fallback, characterization goldens, and private Messages page on the v1.1 editor for ban, timed ban, kick, mute, timed mute, unban, and unmute.
- **PM copies (Phase 22):** optional best-effort private copies to punished members on a fleet-wide pacing budget with a per-group automatic cap, Details deep-link fallback, and `#PM_COPY` log line; never sent for raid-scale removals or Staff Group actions.
- **Automatic, screening & lockdown events (Phases 23–25):** custom group/PM messages for warn, warn limit, antiflood, blacklist, forward blocklist, failed captcha, member requirement notices, a new rate-limited AI spam deletion notice (off by default), and manual/automatic/lift lockdowns while keeping alerts, raid-scale paths, and Staff Group untouched.
- **Punishment & manual tuning (Phases 26–28):** timed bans/mutes for warn limit, blacklist, and antiflood; per-group escalation ladder; expiring warns; default manual durations, reason-required switch, reason shortcuts, and ban appeal button; and an Advanced thresholds page with safe bounds and resets.
- **Plain tone & copy settings (Phase 29):** per-group neutral default texts in all 8 languages and a live-checked, confirmed copy of messages and tuning between two groups the user manages.
- **Backup page & custom messages in backups (Phase 30):** private-only Backup page (export, import, reset behind two-tap cards on the existing command paths) and custom messages inside `/export` and `/import` with editor-equivalent validation.

## Next Milestone Goals

No milestone is in progress. Start the next one with `/gsd-new-milestone`. Candidates carried forward:

- **Bigger Bets (deferred since v1.4):** voice replies, small games, AI welcome.
- **Live verification debt:** the live Telegram walkthroughs deferred by the owner for v1.1 through v1.6 (STATE.md `Deferred Items`, each phase's `*-UAT.md`), plus the open Info items of the v1.6 code reviews (`47-REVIEW-DISPOSITION.md`).
- **v1.6 stated limits worth revisiting:** a shutdown that cuts a birthday greeting can repeat it after restart (documented, rare); a supergroup migration orphans birthday, milestone and activity rows; welcome-backs count only unaddressed messages.

## Requirements

### Validated

<!-- Inferred from the existing Xenobot-72 codebase (.planning/codebase/). Shipped and relied upon. -->

- ✓ Per-group moderation: ban, mute, kick, warn, including timed variants, plus purges — existing
- ✓ Admin tooling: admin list cache, approvals (approved users skip antiflood, locks, blacklists and captcha), disabling commands, anonymous-admin handling — existing
- ✓ Content controls: locks, blacklists, filters, notes, rules, greetings, pins, reactions — existing
- ✓ Antiflood with per-replica in-process counters — existing
- ✓ Antiraid "raid mode": temp-bans new joiners for a set time, auto-enables at N joins/min, expires on its own, Redis-only — existing (retired in Phase 6, replaced by automatic lockdown)
- ✓ Join captcha (math/text/image via base64Captcha), one attempt per user per chat, pending messages replayed on pass — existing
- ✓ AI spam detection through the TypeSafe API (`aispam`, inert without `TYPESAFE_API_KEY`) — existing
- ✓ Federations: `/fban` bans across a federation's chats where the user is known, with federation admins and a federation log chat — existing
- ✓ Per-group log channels and `/report` — existing
- ✓ Connections: manage one group's settings from PM — existing
- ✓ Backup import and export, 7 UI languages, PostgreSQL + Redis, webhook or polling, health and metrics endpoints — existing
- ✓ Staff Group designation: only a group's live owner can set or remove Staff Group status; channels are refused — Phase 1
- ✓ Linking: a person who owns both groups links a group to one Staff Group (`/linkstaff` or the Add group picker), and unlinks it — Phase 1
- ✓ Links break automatically when the same person no longer owns both groups (ownership watchers plus an hourly live sweep; errors never unlink) — Phase 1
- ✓ `/staff` panel shows the help text and each linked group's live status, with Refresh and paging; the settings-menu button is Phase 9 — Phase 1
  <!-- Phase 1 caveat: 10 of 11 live-Telegram UAT checks were deferred without being run (see phases/01-staff-group-links/01-UAT.md Deferred Follow-Ups). -->
- ✓ Staff actions: any Staff Group member runs `/ban`, `/mute`, `/kick`, `/unban` and `/unmute` (timed ban and mute, optional reason) against an `@username`, a numeric ID or a mention, behind a Confirm card only the issuer can tap — Phase 2
- ✓ Every staff action fans out to all linked groups with a live per-group check of the issuer's restrict right; it acts where allowed, skips the rest, never touches the Staff Group, and never lifts a ban by accident — Phase 2
- ✓ One live summary per action: every group is marked done, skipped or failed with its reason, and none is dropped, under Telegram rate limits across replicas — Phase 2
- ✓ Each applied staff action and its reason are posted to the admin log channel of every group where it was applied, naming the issuer and target and "via Staff Group" but never the Staff Group itself — Phase 3
- ✓ Every staff action is recorded (issuer, target, action, duration, reason, each group's prior state and outcome), and `/staff` has a Recent actions list with a per-action detail view — Phase 3
- ✓ The summary has an "Undo everywhere" button: any Staff Group member can undo ban, mute, unban or unmute after a Confirm tap, with a live per-group restrict check for the presser; undo restores each group's prior state and skips a group whose status changed since — Phase 3
- ✓ `/lockdown` locks one group: its default permissions drop to all-off, everyone but its admins is muted (approved users too, because Telegram cannot exempt them), and anyone who joins or asks to join is banned or declined until the lift — Phase 4
- ✓ `/unlockdown` (a live owner or restrict-capable admin, anonymous admins after a proof tap) restores the exact pre-lockdown permissions, unbans only the lockdown's own bans, and posts one tally; `/lockdownstatus` shows since when, why and who — Phase 4
- ✓ A lockdown lives in PostgreSQL only: it survives restarts and Redis being cleared, never lifts on its own, touches only its own group, and shows as 🔒 on the linked group's `/staff` row — Phase 4
- ✓ Unmuting during a lockdown (`/unmute`, the Unmute button, a captcha pass, staff `/unmute`) uses the stored pre-lockdown permissions, so nobody stays muted after the lift — Phase 4
- ✓ Each lockdown posts one alert to the linked Staff Group and to the log channel (when its admin category is on): trigger, counts, up to 10 accounts from the burst including the ones the lockdown removed, and the invite link the burst used — Phase 5
- ✓ The alert's "Lift lockdown" works only for a live admin of the locked group with the restrict right, wherever it is pressed (Staff Group or log channel), through the same lift path as `/unlockdown`; a press on a lifted lockdown says so and changes nothing — Phase 5
- ✓ "Ban N recent joiners" bans the burst for good, skipping admins, approved users, the bot and joiners an admin let in, reports banned/skipped/failed and posts one `#LOCKDOWN_BAN`; the bans survive the lift — Phase 5
- ✓ "Revoke link" revokes the raid's invite link (bot-made links only) for a live admin with the invite right; hourly reminders repeat the alert until the lift — Phase 5
- ✓ A join surge starts a lockdown on its own: 15 different accounts joining within 60 s by default, counted across replicas in Redis; accounts an admin added or approved, approved users, join requests and the bot never count — Phase 6
- ✓ A message or media flood starts a lockdown on its own: 30 or more items (text, photo, GIF, sticker and other media) within 30 s, at least 60% of them from at least 3 accounts that joined in the last 24 h; admins, approved users, anonymous senders, service accounts and the bot never count, and a flood lockdown's alert lists the flooders — Phase 6
- ✓ An automatic lockdown is exactly a `/lockdown` (same snapshot, join guard, worker, alert, buttons, reminders and lift), tagged `join_surge` or `flood` with its numbers. Triggers firing together, on any replica, give one lockdown and one alert, and stay quiet for 10 minutes after a lift; a group the bot cannot lock gets one daily warning in its Staff Group and log channel — Phase 6
- ✓ `/autolockdown` shows both triggers to any live admin and turns each on or off or sets its threshold (3 to 500) for the owner or an admin with restrict rights, checked live; `/autoantiraid` is an alias for the join threshold — Phase 6
- ✓ The old `/antiraid` raid mode is retired: its commands point to `/lockdown` and `/autolockdown`, nobody is temp-banned any more, its leftover Redis keys are swept at startup, and each group's old auto-threshold carried over to the join-surge setting (clamped to 3..500) — Phase 6
- ✓ A burst of AI spam verdicts starts a lockdown on its own: 5 spam verdicts from at least 3 different accounts within 120 s by default, counted across replicas in Redis. `/aispam` delete verdicts feed it, and so do suspicious texts, photos, GIFs and stickers from members who joined in the last 24 h, checked off the update path (text by TypeSafe, images by Google Gemini when `GEMINI_API_KEY` is set). Ordinary messages and established members' messages are never sent to any AI — Phase 7
- ✓ AI never decides alone and never blocks: one verdict, one account or a duplicate delivery never locks; a slow, failing, rate-limited, unreadable or unconfigured provider means no verdict; the join-surge and flood triggers keep working with every provider down; `ENABLE_AISPAM=false` stops it all; hourly spend caps (20 per account, 150 per group, 500 in all) bound the Gemini cost — Phase 7
- ✓ `/autolockdown ai [N|on|off]` turns the AI trigger on or off and sets its threshold (3 to 500) with the same live authority and anonymous-admin proof as the other two triggers; the alert names "AI spam" and its count and lists the recent joiners behind it; the Anthropic API key and the Telegram file URL never reach a log or an error; a stdlib-only client and a spike tool for the owner's own accuracy, latency and cost run ship with it — Phase 7
- ✓ An admin can set a group's captcha mode to Turnstile (`/captchamode turnstile`, beside math and text). A new member is muted on joining and gets one message whose button opens the bot's captcha page as a Telegram Mini App in their own language (8 languages); when the web captcha is not set up, Redis does not answer or the bot has no username, the member gets the group's math captcha instead — Phase 8
- ✓ Only the member the challenge was issued to can pass it, and only the bot's server decides: Telegram's signed user data (HMAC, 5-minute window, user must match) plus Cloudflare's server-side verification of the token, bound to hostname, action and the challenge. A wrong member, a reused token, a forged button or a page reporting a pass by itself never unmutes anyone; a pass unmutes, replays held messages, greets and cleans up exactly like the button captcha — Phase 8
- ✓ A provably failed check or a timeout applies the group's failure action (kick by default, so the member can rejoin), exactly once whichever replica handles the join, the check or the timer; Cloudflare, network and setup faults retry and never kick, and a run of five failed solves with no pass is held back as a suspected key mismatch — Phase 8
- ✓ The owner can deploy the captcha page from a documented guide (public HTTPS hostname, BotFather Mini App, Turnstile keys, reverse-proxy rules), the Turnstile secret is registered with the log redactor and never logged, the verify route is rate-limited and hardened, and the developer `/stats` shows the web captcha's counters — Phase 8

- ✓ `/settings` in a group asks the admin to open the menu in the group or in private (a deep link `/start settings_<chat id>`). A menu opened in the group answers only its opener; a private menu manages the group it was opened from. One message is edited in place with Back and Close on every page, and every press re-checks live that the presser is still a creator or administrator of that group (anonymous admins re-enter through the proof tap) — Phase 9
- ✓ The menu has a Staff Group page (the `/staff` panel read-only inside a Staff Group; Link and Unlink for the owner of both groups, with a two-tap card bound to the object it showed), a Lockdown page (state, a Lift card, an on/off switch and a stepper for each of the join, flood and AI triggers), a Captcha page (switch, mode, time limit, failure action) and an Antiflood page (limit, action, delete switch) — Phase 9
- ✓ A setting changed in the menu is the same code path as the command: one apply function per setting holds the validation, the refusals, the write and its cache invalidation, and parity, drift and authority-parity tests prove the stored row, the cache and the refusals match. A menu opened in the group, or in private by an admin who is not the group's creator, never names the Staff Group — Phase 9
- ✓ `/settings` in the bot's private chat lists every group where the user may manage settings and opens that group's main menu; the list comes from the bot's own admin roster and every pick is checked live — v1.1 (Phase 10)
- ✓ Only a group's owner sees and changes its settings by default; an owner-only switch ("Admins can change settings") lets regular admins in, at every door (private list, in-group `/settings`, deep link, button press, typed reply); in-group setting commands are unchanged — v1.1 (Phase 10)
- ✓ Rules, Welcome and Goodbye are edited from the private chat: text, one media, URL buttons, previews, media under text; Welcome also has greet once and delete last welcome; Rules gain media and buttons — v1.1 (Phases 11 and 12)
- ✓ Member requirements: last name, username, Russian, Arabic and Chinese name blocks, profile photo, linked-channel subscription and an AI spam-name check (Claude Haiku, names only), each with its own punishment (off, warn, kick, ban, mute), "check on join" and "delete messages" switches, one notice per episode and an "I fixed it" button that re-checks and frees a muted member — v1.1 (Phases 13 to 15)
- ✓ Message deletion: service messages per type and the bot's own messages after a delay through a durable queue, members' commands, edited messages after a grace and self-destruct of every member message, never in a Staff Group — v1.1 (Phases 16 and 17)
- ✓ Menu pages for warnings, switches (reports, AI spam, auto-approve), language, log channel, anonymous admins and locks (Phase 18) and for blacklists, filters and notes, each browsed in pages, deleted from behind a two-tap card and added by typing in the private chat (Phase 19), every one writing through its command's apply function — v1.1
- ✓ Group Conversations: owner-enabled in-character AI replies in groups via Anthropic or Google, never in private chat — v1.2 (Phase 20)
- ✓ Custom group messages for every punishment, screening and lockdown event, set per group in the bot's private chat on one shared renderer with default fallback, preview and a Silent switch — v1.2 (Phases 21, 23–25)
- ✓ Optional PM copy to the punished person, best effort and fleet-paced, with Details deep-link fallback and `#PM_COPY` log line, never for raid-scale removals — v1.2 (Phase 22)
- ✓ AI spam deletion notice, off by default and rate-limited — v1.2 (Phase 24)
- ✓ Per-group tuning: timed punishments (warn limit, blacklist, antiflood), escalation ladder, warn expiry, manual-command defaults, reason shortcuts, appeal button, advanced thresholds, plain tone, and copy settings — v1.2 (Phases 26–29)
- ✓ Private-only Backup page (export, import, reset on existing command paths) and custom messages inside `/export` and `/import` — v1.2 (Phase 30)
- ✓ `"message_reaction"` update foundation with zero-AI Emoji Consensus (3+ distinct reactions) and `👎` Retraction (author/admin) — v1.3 (Phase 31)
- ✓ Contextual random AI emoji reactions (text, captions, and photos/stickers on vision providers; all 73 standard Telegram emojis ∩ `AvailableReactions`; `json` format + `MaxTokens = 512`; strict local gate, cooldowns, `NONE` default; reusing `StopChat`) — v1.3 (Phase 32)
- ✓ Smarter static reactions (Unicode word boundaries, captions, chance %, cooldowns) + zero-AI cat-sticker micro-triggers (`msg.Sticker.Emoji`) — v1.3 (Phase 33)
- ✓ Crowd-Picked Highlights ("Facility Archive") forwarding/copying highly-reacted messages to a configured channel or forum topic with PostgreSQL deduplication — v1.3 (Phase 33)
- ✓ Ambient room context in Conversations (`chat_log` last 6–10 same-thread entries injected into `chatBuildRequest`) — v1.3 (Phase 34)
- ✓ Frictionless catch-up (`/unrollshort`/`/unrolllong <N|me|2h> [pm]`, `At int64` in `chatLogEntry`) and silent `✍` react-to-brief in PM — v1.3 (Phase 34)
- ✓ Opt-in vocative name-addressing (`"Xenobot, ..."` / `"Кзенобот, ..."`) — v1.3 (Phase 34)
- ✓ AI-drafted native polls (`/referendum`) + deadpan tie-breaker on tied bot polls — v1.3 (Phase 35)
- ✓ Playful `/inspect` (member sibling to `/judge` + matching `bot_react`-tracked reaction emoji) — v1.3 (Phase 35)
- ✓ Admin toggles for interactive AI features (once Owner enables AI/Conversations for the group) and independent admin config for zero-AI features, with `BackupModulePresence` parity (leaving `copy_settings.go` untouched and `chat_conversations` excluded) — v1.3 (Phases 31–35)

- ✓ Per-member memory notes in the conversation lane (up to 12 short notes per member per group, owner switch, `/forgetme`) — Phase 36 (built outside GSD, see `AGENTS.md`)
- ✓ Chime-ins (unprompted, budgeted, off by default), per-group tone, admin character card and voice matching — Phase 37, v3.4.0 (built outside GSD; reply channel and persona-safe voice fix in v3.4.1)
- ✓ Remembers: per-group lore written from the message log, lore callbacks in replies and chime-ins, dated follow-ups delivered once the next day, retention rules, and private `pm` Settings sub-page — Phase 38, v3.5.0
- ✓ Shows Up: reactions as commands (`🌐` translate, `🔔` remind me, `📌` highlight), bot-sent stickers and GIFs, and timezone rituals — Phase 39, v3.5.0/v3.5.1

- ✓ v1.5 AI Guardrails, Anti-Hallucination & Authority Control (Phases 40–43, v3.7.0): `lexguard` 12-category lexical core, system-prompt rules + fact sheet + anti-hallucination, storage hygiene, shared post-generation output guard (`chat_guard.go`) with 1 silent retry then drop, and two-level LLM authority & access control (`audience` 0..3, `trust_level` 0..1)

- ✓ v1.6 Community Companion (Phases 44–47): topic-isolated history and reply-to-bot continuity, empathy gear-shift, small-group lore cadence, active-floor window, vision-aware chime-ins, mood-aware banter, configurable rituals and Weekly Facility Digest, chime-in speaker notes, `/memories` self-inspection and opt-in room-life memory, `/features`, opt-in birthdays, milestones and welcome-backs with erase-on-leave and `/forgetme` retention — v1.6

(Live Telegram checks of v1.1, v1.2 Phases 21–27, v1.3 Phases 31–35, v1.4 Phases 38–39, v1.5 Phase 43 and v1.6 Phases 44, 46 and 47 are deferred; the code is verified and the checklists are in STATE.md / each VERIFICATION.md or UAT.md.)

### Active

<!-- No milestone in progress. The next milestone's requirements are defined by /gsd-new-milestone. -->

(None — v1.6 shipped. Deferred from v1.4: Bigger Bets — voice replies, small games, AI welcome — remains deferred to a future milestone.)

v1.0, v1.1, v1.2, v1.3, v1.4, v1.5 and v1.6 deferred live checks remain in STATE.md.

### Out of Scope

- Public, multi-tenant bot — it runs for my own communities only.
- A Telegram channel as the Staff Group — it has to be a group so members can talk and run commands.
- Merging with or changing federations — the Staff Group is a separate feature, and `/fban` stays as it is.
- Picking a subset of groups for one Staff Group action — every action hits all linked groups, by design.
- Linking one group to several Staff Groups — one Staff Group per group keeps authority unambiguous.
- Linking by group admins or by two different owners agreeing — only a person who owns both groups can link them.
- Targeting by replying to a forwarded message, or report buttons in the Staff Group — not chosen for v1; `@username` or ID is enough.
- Deleting the target's messages across groups — not needed for v1.
- Google reCAPTCHA — Turnstile was chosen as the more private, less intrusive option.
- Auto-lifting lockdowns — an admin must decide when it's safe (confirmed again for v1.2).
- Staff Group-level message defaults or inheritance — rejected for v1.2: every message and tuning value is set group by group in that group's own settings in the bot's private chat.
- PM copies for raid-scale removals (lockdown joiner bans, "Ban N recent joiners") — hundreds of PMs would hit Telegram's limits and inform the attackers.
- Sending every message to an AI model — too slow and costly; AI only assists rule-based detection. (v1.1's spam-name check sends only a name, on join or when it changes.)
- Forum topic picker for the welcome message — not chosen for v1.1.
- "Must add members" requirement (GroupHelp's Обов'язок додати) — not requested.
- GroupHelp's global silence, mass deletion and delete-all-messages tools — not requested; v1.1 deletion covers service messages, bot messages, commands, edits and self-destruct only.
- Storing a member's birth year or sending birthday text to a provider — v1.6 keeps only month and day, greets deterministically with no AI, and a birthday never enters a prompt.
- Recording community posts (birthdays, milestones, welcome-backs) as conversation turns — they are quiet system posts, not companion speech.
- Lifting a ban or kick through the "I fixed it" button — only a mute gets the button; a kicked member rejoins and is checked again, a banned one waits for an admin.

## Context

- **Unified Xenobot-72 naming.** The Go module path is `github.com/uasneppy/Xenobot-72` with packages under `xenobot/` and Redis/lock prefixes under `xenobot:`. `AGENTS.md` at the repo root is the authoritative rulebook for this codebase, covering migrations, cache invalidation, handler groups, commands, locales and tests. Every phase must follow it.
- **Raid protection replaces the behaviour of the existing `antiraid`.** Today it temp-bans joiners, expires on its own, and relies on Redis alone. The new lockdown mutes, kicks joiners, never expires, and is lifted only by an admin. Existing `antiflood` counters live in-process per replica, and `aispam` already calls the TypeSafe API. Both are building blocks.
- **The existing captcha** uses `base64Captcha` and allows one attempt per user per chat. Group `-10` stores a pending user's messages for replay. The Turnstile captcha has to fit that flow or replace it cleanly.
- **Federations are the closest existing pattern.** `applyActiveFban` in `xenobot/modules/federations.go` already fans out bans across many chats. It is a model for Staff Group fan-out, not something to reuse directly.
- **`@username` lookup has a limit.** The Bot API can't resolve an arbitrary `@username`; the bot only knows users it has seen, through the users tracker in handler group `-1`. A raw user ID always works.
- **Anonymous admins can't be identified.** Someone posting as an anonymous admin in the Staff Group can't pass the per-group admin check, so their actions can't be authorised.
- **Hosting the captcha page.** The bot already runs an HTTP server for webhook, health and metrics, which can host the Mini App page. The owner will host whatever is most secure.
- **v1.1 starting point (settings).** Phase 9's menu (`settings|v1`, `settings_menu.go`, `settings_pages.go`) is stateless and lets any live creator or administrator in; v1.1 narrows that to the owner unless the owner allows admins. Pages register through `registerSettingsPage`, and each setting has one apply function beside its command, so new pages must call those, never write a second path. The `connections` module already manages one group from PM by command; `/admincache` refreshes the admin list the PM group list will be built from.
- **v1.1 starting point (greetings and rules).** Welcome and goodbye already store text, one file, a type and URL buttons, with `cleanwelcome`/`cleangoodbye` (delete the previous one) and `cleanservice` (delete join and leave service messages at once). Rules store text, a button label and a private flag only, so media and URL buttons need a migration. Free-text editing inside the menu was deferred in v1.0 (MENU2-02) and now needs a short-lived "waiting for your message" state shared across replicas.
- **v1.1 Telegram limits.** The Bot API cannot list the groups a user administers, so the PM list comes from the bot's own admin cache and every pick is checked live. A user who hides their profile photo from everyone looks photo-less to the bot. Checking a channel subscription needs the bot to be an admin of that channel. Bots cannot delete messages older than 48 hours, so deletion delays cap below that and scheduled deletions must survive restarts. "Russian name" can only be told from Ukrainian by Russian-only letters (ы, ъ, э, ё).
- **v1.6 shipped state.** The Phase 44–47 diff touches 167 non-planning files (about 22,200 lines added, 930 removed) over 144 commits between 2026-12-07 and 2026-12-08. Every new per-group row has an owner (switch-off, seen leave, `/forgetme` and Backup reset delete it) and no new row type is exported. `AGENTS.md` carries the Phase 44–47 rules; golangci-lint runs only in CI.
- **Reference screenshots.** The owner's GroupHelp screenshots (PM group list, main menu, Rules and Welcome editors, member requirements, message deletion, scheduled deletion) are the UX reference for v1.1; Xenobot-72 keeps its own pages and labels.

## Constraints

- **Tech stack:** Go 1.26.0, gotgbot v2, GORM on PostgreSQL (SQLite in tests), Redis. Stay on the existing stack.
- **Repo rules:** follow `AGENTS.md`:
  - Migrations are append-only, with timestamped names and one transaction per file.
  - Every write `cache.DeleteCache`s the keys it affects.
  - Commands go through `helpers.WrapCommand`.
  - Locale keys go in all 8 locale files.
  - Fire-and-forget goroutines recover from panics.
  - Tests use real fixtures (no mock libraries) and run through `make test`.
- **Security:**
  - The per-group admin check is never skipped.
  - Turnstile verification runs server-side.
  - New secrets, such as the Turnstile secret key, are registered with `logredact.RegisterSecret`.
- **Telegram limits:**
  - Fan-out across many groups has to respect Bot API rate limits and report partial failures, not drop them.
  - Callback data is capped at 64 bytes through `callbackcodec`.
- **Deployment:** Docker, with `AUTO_MIGRATE=true` in the deploy manifests.

## Key Decisions

| Decision | Rationale | Outcome |
|----------|-----------|---------|
| Staff Group is separate from federations | Different model: a shared staff room, not a ban list; keeps `/fban` stable | — Pending |
| Any Staff Group member can act, gated by per-group admin rights | The Staff Group holds trusted people; the per-group check is the real safeguard | ✓ Shipped — Phase 2 |
| Act where allowed, skip the rest, with a per-group summary | Partial success is more useful than all-or-nothing, as long as it's visible | ✓ Shipped — Phase 2 |
| Every action hits all linked groups | That is the core value; per-group targeting adds complexity without demand | ✓ Shipped — Phase 2 |
| Only a person who owns both groups can link them; one Staff Group per group; auto-unlink on ownership change | Strongest guarantee that a Staff Group can't gain control of a group it shouldn't | ✓ Shipped — Phase 1 |
| Lockdown = kick joiners + mute all except admins and approved users; admin-only manual lift | Stops a raid immediately and leaves the "safe again" call to a human | ⚠️ Revised — Phase 4: approved users are muted too (Telegram has no per-user exception to a locked default, spike 1, D-01/D-02); joiners are banned until the lift instead of kicked; the manual lift shipped |
| Rules trigger lockdown; AI only assists | Fast and cheap enough to react to hundreds of joins; AI where judgement is needed | ✓ Shipped — Phases 6 and 7 (join surge, flood, AI burst; AI only adds to a count) |
| Cloudflare Turnstile through a bot-hosted Mini App page | More private and less intrusive than reCAPTCHA; server-side verification | ✓ Good — Phase 8 (live Telegram and Cloudflare checks deferred, `08-SPIKE.md`) |
| `/staff` panel first, folded into the settings menu later | Ships the Staff Group without waiting for the settings menu | ✓ Good — panel Phase 1; menu page Phase 9 (read-only panel inside a Staff Group, Link and Unlink elsewhere) |
| Order: Staff Group → raid protection → web captcha → settings menu | Owner's priority | ✓ Good — Phases 1-9 shipped in this order |
| Every staff action needs a Confirm tap showing the resolved target | `@usernames` can be stale or recycled; owner prefers safety over speed | ✓ Shipped — Phase 2 (5-minute card, issuer-only Confirm) |
| Staff Group members aren't protected from staff actions; only each group's admins and owner, and the bot, are | Owner's call; staff are trusted, not immune | ✓ Shipped — Phase 2 |
| Undo-everywhere button and a recent-actions list in `/staff` are in v1, backed by an audit record | Mistakes are reversible and accountable | ✓ Shipped — Phase 3 (live UAT passed) |
| Old `/antiraid` is retired; its auto-threshold carries over to join-surge detection | One raid system, not two | ✓ Shipped — Phase 6 (carry-over clamped to 3..500, D-18/D-22) |
| Auto-triggers are on by default with conservative thresholds | Protection from day one; admins tune or disable per group | ✓ Shipped — Phase 6 (15 joins in 60 s; 30 items in 30 s); live tuning in real groups still to be checked |
| Images are classified by Claude Haiku 5.5 (`claude-haiku-5-5`) through the Anthropic API (owner's key); text stays on TypeSafe | Owner's choice of provider; TypeSafe is text-only. Replaced Gemini `gemini-3.5-flash-lite` in quick task 261030-rig | ✓ Shipped — Phase 7 (REST client, no new dependency), provider switched in quick task 261030-rig; the request shape is checked against `httptest` doubles |
| Turnstile captcha is one solve only; math and text modes stay as fallbacks | Owner's call; fallbacks cover Cloudflare or hosting outages | — Pending |
| `/settings` asks whether to open in the group or in private | GroupHelp-style choice | — Pending |
| Multiple replicas: pacing, counters, challenges and lockdown state are shared, not per process | That's how the bot is deployed | ✓ Pacing and the per-target lock are shared through Redis — Phase 2; counters, challenges and lockdown state come later |
| Role exclusivity (a group can't be both a Staff Group and linked) is enforced by a PostgreSQL trigger with per-chat advisory locks, on top of the app checks | Closes the two-replica race the app checks alone can't; trigger rejection fails closed | ✓ Good — Phase 1 (concurrency test passes on PostgreSQL 16) |
| Only a definite owner mismatch removes a link; any Telegram error counts as unknown and changes nothing | A 429 or timeout must never mass-unlink groups | ✓ Good — Phase 1 |
| Exactly-once notices come from conditional writes (RowsAffected == 1 posts), not locks | Racing triggers and replicas can't double-post or contradict each other | ✓ Good — Phase 1 |
| Hourly staff sweeper across replicas behind a Redis `SETNX` lock; runs unguarded without Redis because every staff write is conditional | Catches ownership changes Telegram never announced (bot not admin, bot down) | ✓ Good — Phase 1 |
| Link refusals to strangers use one uniform text and never post into the named Staff Group | Prevents probing which chats are Staff Groups and spamming someone else's staff room | ✓ Good — Phase 1 |
| Staff commands are raw group-0 interceptors ahead of Bans and Mutes, a documented exception to `WrapCommand` | `BuildCommandContext` replies to sender-less updates; outside a Staff Group the interceptors pass through with no reply, write or Telegram call, so per-group commands are unchanged | ✓ Good — Phase 2 |
| One decision table picks each group's Telegram call from the target's live status | `restrictChatMember` and `unbanChatMember` replace a status server-side, so a mute, kick or unmute could otherwise lift a ban | ✓ Good — Phase 2 (live UAT passed) |
| Staff fan-out goes through a fleet-wide Redis pacer; a call whose slot is more than 60 s away fails at once as "rate limited" | One flood must not freeze every staff run on every replica, and a refused group is reported, never dropped | ✓ Good — Phase 2 (edge case WR-03 at `retry_after` = 60 left open) |
| One staff run per target, held by a Redis lock the run renews every 10 minutes | A second Confirm on the same person must not race a slow first run | ✓ Good — Phase 2 |
| Each summary message has its own delivery budget, and progress edits pause during a 429 | The final summary must still arrive when Telegram makes the bot wait | ✓ Good — Phase 2 |
| The staff audit record lives in PostgreSQL, is read fresh (never cached) and is kept forever, outside backup, export, import and reset | An audit trail must not be stale, pruned or rewritten by an import | ✓ Good — Phase 3 |
| A record is created at Confirm and each group's prior state is written before its Telegram write; a failed write fails closed | Undo can only restore what was recorded, so nothing acts unrecorded | ✓ Good — Phase 3 |
| Undo restores each group's recorded prior state and skips a group whose live status no longer matches what the action left behind | Undo must never lift a ban or mute an admin put there later | ✓ Good — Phase 3 (unmute undo uses the broad "left behind" check, WR-04, owner accepted) |
| One undo per action through a conditional database claim, given back when no group reached its Telegram write; any attempted write keeps it | A crash or refusal before any write must not burn the only undo, and a possibly applied write must never allow a second one | ✓ Good — Phase 3 (UAT tests 4 and 7) |
| Undo state shown everywhere comes from the stored per-group undo outcomes (running, interrupted, undone, changed nothing), never from the claim alone | The history must say what actually happened; unconfirmed outcomes read "changed nothing" | ✓ Good — Phase 3 (UAT tests 6 and 8) |
| Staff log posts use the existing `admin` log category | No new settings or migration; a group that turns admin logs off gets no staff posts | ✓ Good — Phase 3 |
| The lockdown snapshot is the raw `getChat` permissions JSON, replayed verbatim with `use_independent_chat_permissions` | The typed struct's `omitempty` bools lose rights that were explicitly off; the lift must restore exactly | ✓ Good — Phase 4 (UAT test 3) |
| Lockdown state lives only in PostgreSQL; the join guard records and a DB-driven worker on every replica makes every Telegram write, paced fleet-wide | Survives restarts and Redis loss, and a raid never pins a handler | ✓ Good — Phase 4 (UAT test 11) |
| A lockdown's own ban is marked by a 330-day `until_date`, and the lift unbans only joiners whose live ban carries it | A deliberate `/ban` or staff ban placed during the lockdown must survive the lift | ✓ Good — Phase 4 (UAT tests 6 and 10); bans run out after 330 days, an accepted limit |
| A request approved from Telegram's own list during a lockdown may still be banned first (D-24); the greetings Accept button refuses during a lockdown (D-25) | Accepted residual race; `/unlockdown` unbans them | ✓ Good — Phase 4 (UAT tests 5 and 8) |
| Alert buttons use stateless `lockdown|v1` callbacks (copy row ID, asker and expiry minute in the data) and judge every press by a live `getChatMember` of the locked chat, never Staff Group membership | Works without Redis, from the log channel too, and a forged or old button can reach nothing | ✓ Good — Phase 5 |
| Every alert, reminder, close, ban-run and ban-result delivery is a database row claimed with a conditional update and resumed by the worker on any replica | A restart, a 429 or a dead replica never loses or doubles a notice (duplicate accepted over lost after a crash) | ✓ Good — Phase 5 (code review WR-01 made the ban result resumable too) |
| "Ban N recent joiners" bans are permanent, outside the staff audit and not undoable; only bot-made invite links get a Revoke button, one revoke per lockdown | Owner's call (D-10, D-11, D-18); a cut-short link cannot be revoked by the bot | ✓ Good — Phase 5 (live UAT accepted by the owner) |
| Automatic triggers share one start path with `/lockdown` (`startLockdownRow`); exactly one lockdown and one alert come from `uk_chat_lockdowns_active`, `lockdown.Start` and `lockdown.BeginAlert`, and the Redis fire latch only sheds load | Counters run on every replica and Redis can lose data, so the database decides, never Redis | ✓ Good — Phase 6 (cross-replica proof is a PostgreSQL test run in CI) |
| Detection counters are Redis-only (Lua scripts keyed by `{chat}`); without Redis the automatic triggers do nothing and `/lockdown` still works | Counting is best effort and must never gate a ban or block a handler; a PostgreSQL join log was declined for its per-join cost | ✓ Good — Phase 6 |
| The flood counter is two watchers: group `-4` counts everything but slash-prefixed texts, group `12` counts the slash texts no command took | A handled command ends the update, so the dispatcher itself says which commands the bot handles, with no second command list | ✓ Good — Phase 6 (review WR-01, no reflection) |
| Notices and the "cannot lock" warning are sent from recovered, drained goroutines; the lock itself stays synchronous | A slow pacer slot must not hold the join guard or the message pipeline | ✓ Good — Phase 6 (review WR-03, `StopRaidPosts` drain) |
| A flood lockdown saves the flooders as its alert burst; the settings table carries no backup/export/import | Flooders who joined hours before the lock must be on the alert and in "Ban N recent joiners"; owner kept the new settings out of backups for now | ✓ Good — Phase 6 (D-17, D-20) |
| The Gemini spike gate is deferred; the phase ships a spike kit (`scripts/gemini-spike/`, `07-SPIKE.md`) instead and `/gsd-ai-integration-phase` is not run | The spike needs the owner's key; the client is plain REST behind constants (0.85 bar, model id, thumbnails) the owner tunes from real results | ✓ Good — Phase 7 (owner's choice, "plan now, spike later") |
| The raid AI path has its own bounded pool, breakers, budgets and verdict cache, apart from `/aispam`'s queue | A 100-image raid must not shed real `/aispam` moderation, and an image flood must not burn the owner's Gemini quota | ✓ Good — Phase 7 (D-18, D-20; review WR-01 added the per-account cap) |
| The AI burst lists recent joiners only; established members' `/aispam` verdicts still count toward the threshold | "Ban N recent joiners" must never offer an established member | ✓ Good — Phase 7 (review WR-04) |
| `ENABLE_AISPAM=false` is the one global switch for all AI checks, text and images; no key means no outbound call | The owner must be able to stop every AI call with one setting | ✓ Good — Phase 7 (review WR-02) |
| A Turnstile attempt is an ordinary `captcha_attempts` row with a reserved `ts1:` answer, and the Redis token is only a handle | One attempt per member per group, the timer, the cleanup tick and restart recovery cover it unchanged; the pass path is shared with the button so the two cannot drift | ✓ Good — Phase 8 (D-01, D-25; both button callbacks refuse a `ts1:` attempt) |
| Pass, failed solve and timeout are decided only by the conditional delete of the attempt row; Redis holds handles, rate windows and replay markers, never the decision | Exactly once on any replica, as for lockdown alerts | ✓ Good — Phase 8 (D-16; review WR-01/WR-02/WR-03 hardened the lost-claim, replay and consume paths) |
| Only a provable failed solve kicks; Cloudflare, network and setup faults retry, and a streak of five failed solves with no pass is held back as a suspected key mismatch | A bad site key and secret pair must not mass-kick real joiners | ✓ Good — Phase 8 (D-28; review WR-04 added the breaker) |
| The live Telegram and Cloudflare checks are deferred; the phase ships a checklist (`08-SPIKE.md`) and the self-hosting guide | The checks need the owner's hostname, BotFather Mini App and Turnstile keys | ✓ Good — Phase 8 (owner's choice, "plan and build now, spike later") |
| The verify route shares the bot's HTTP port; the guide and two startup warnings tell the owner to forward only `/captcha*` through the public proxy | A path allow-list in the bot would be a second place to get wrong | ✓ Good — Phase 8 (D-31) |
| The menu is stateless and calls the commands' own apply functions (`applyCaptcha*`, `applyFlood*`, `applyAutoLockdown`, `applyLockdownLift`) | One setting, one code path: the menu can never drift from the command, and a press works on any replica with Redis down | ✓ Good — Phase 9 (D-12, D-13; parity, drift and authority-parity tests per setting) |
| Every menu press re-checks the presser with a live `getChatMember` of the configured group, and each control declares the right it needs | The cached admin list is never the authority; a demoted admin is refused on the next tap | ✓ Good — Phase 9 (D-04, D-05; `settingsRight*`) |
| Two-tap cards (Lift, Unlink) carry the object they were drawn for and an expiry, with no timer and no Redis key | A stale Yes can never lift a newer lockdown or unlink a newer link | ✓ Good — Phase 9 (D-33, from review WR-01) |
| A group menu, and a private menu of an admin who is not the group's creator, never show the Staff Group's title or ID | Phase 1's rule that nothing about a link reaches the linked group's members, since a private menu is shown to every live admin | ✓ Good — Phase 9 (D-21 refined by D-32, from review WR-02) |
| The antiflood first-write side effect (a first action or delete press stores limit 5 and turns antiflood on) is kept in the repository and announced in the menu | Fixing the repository would change `/setfloodmode` and `/delflood` too | ⚠️ Revisit — Phase 9 (D-27, D-34); the repository fix is a separate follow-up |
| v1.1: settings are owner-only by default; an owner-only toggle lets regular admins in, and a regular admin without it does not see the group in `/settings` at all; in-group setting commands stay open to admins | Owner's call: the owner decides who configures the bot, and hiding beats a read-only view | ✓ Shipped — Phase 10 (live checks pending) |
| v1.1: every command-only setting gets a menu page (doc order: hub and gate, editor, member requirements, deletion, then the remaining pages) | Owner wants GroupHelp-style configuration without typing commands in groups | ✓ Shipped — Phases 10 to 19 |
| v1.1: spam nicknames are judged by Claude Haiku (the raid image checks' Anthropic key), names only, on join or when a name changes | A name-specific instruction beats a message classifier; no key means the check is off | ✓ Shipped — Phase 15 (live Haiku spike pending; bar 0.9 untuned) |
| v1.1: only a mute gets the "I fixed it" button; kick lets the member rejoin and be checked again; ban waits for an admin; warn only warns | A banned member cannot see the group's button | ✓ Shipped — Phase 13 |
| v1.1: a typed reply in private is read by one door at handler group 1, from a Redis wait hash with a nonce, a claim and a ten-minute expiry; the door judges the sender like a button press (live `getChatMember`, owner gate, right) | Settings must be typed in private without a second authority path, and a lost or doubled delivery must store once | ✓ Good — Phases 11 and 19 (a two-step add for Filters and Notes on the same door) |
| v1.1: the member requirements executor punishes only on a definite answer; an unknown (a failed lookup, a 429, a shed pacer, a paused AI breaker) never punishes; a hold row is both the once-only latch and the record of a mute the bot placed | A bot that punishes on a guess mass-mutes real members; a restart or a second replica must not punish twice | ✓ Good — Phases 13 to 15 |
| v1.1: caches of lookups hold positives only (photo, subscription), plus one channel-level "bot is not an administrator" fact; a verdict about a member is never cached | A stale negative is the dangerous direction; the cost of a miss is one paced call | ✓ Good — Phase 14 (D-24 and WR-01) |
| v1.1: the AI spam-name rule judges three canonical strings through one forced tool call, behind a verdict cache, its own breaker, a gate and three hourly budgets; an established member is judged only after a name change | Bounded cost and no re-roll of a model whose sampling cannot be fixed | ✓ Shipped — Phase 15 (live Haiku spike pending) |
| v1.1: deletion is one decision point (`deletionAct`) over a durable queue; a Staff Group, a lockdown alert, a captcha challenge and a log post are never deleted; unknown never deletes | Phase 1's rule that the Staff Group is never written to, and a restart must resume every row | ✓ Good — Phases 16 and 17 |
| v1.1: the menu's list pages (blacklist, filters, notes) are one engine and three tables, private-only; entries are numbered lines, deleted by a button that carries only the row ID behind a card, chat-scoped in the statement | A group menu is readable by every member; a forged row ID must never reach another chat | ✓ Good — Phase 19 |
| v1.1: where a menu page and a command share a setting, each command gets a characterization golden committed alone before its extraction into an apply function; owner-visible command changes land in their own revertable commits | Parity must be provable and a provisional owner default must be revertable | ⚠️ Revisit — Phases 18 and 19 (the six Phase 19 changes await the owner; a plain revert now conflicts, see 19-SPIKE.md) |
| v1.1: the autonomous run deferred every live Telegram check and closed the milestone with recorded verification overrides | The checks need the owner's real groups, keys and clients; code and tests were verified phase by phase | ⚠️ Revisit — close-out (10 phases `human_needed`; results to be recorded in each SPIKE file) |
| v1.2: a custom message is one text that replaces all 8 translations for that group; no row means the default translation | The Welcome editor already works this way, and per-language custom texts would multiply every screen | ✓ Shipped — v1.2 (Phases 21–25) |
| v1.2: everything is configured per group in the bot's private chat, with no Staff Group defaults | Owner decision 2026-11-18 | ✓ Shipped — v1.2 (Phases 21–30) |
| v1.2: PM copies are best effort (Telegram only lets a bot message someone who started it), paced on their own budget and never sent for raid-scale removals | A PM must never delay or fail a punishment, and a raid must not turn into hundreds of PMs | ✓ Shipped — v1.2 (Phase 22) |
| v1.2: group conversations are off globally (`ENABLE_CHAT=false`) and enabled per group only by the group creator from private `/settings` after a 2-tap data notice card; the bot never converses in private chats | Owner hard rules; prevents unapproved outbound AI traffic and keeps private chat strictly for settings | ✓ Verified — Phase 20 (`20-UAT.md` 8/8, `20-SECURITY.md` 18/18, `20-VERIFICATION.md` passed) |
| v1.2: conversation replies use `AllowSendingWithoutReply: false` at handler group 13, and the prompt builder lives in leaf `xenobot/utils/chatprompt` | Keeps the bot from answering messages deleted by blacklist/locks/antiflood and keeps the prompt builder self-contained without pulling in `xenobot/config` or `xenobot/db`; async `aispam` race accepted (AR-20-01) | ✓ Verified — Phase 20 |
| v1.2: extended captcha timeouts (>10 min, 11..60 min) live as an overlay column `captcha_timeout_mins` in `chat_advanced_thresholds` (`skipLocal`), leaving `captcha_settings.timeout` (1..10 CHECK), `/captchatime`, and backups untouched; all 12 thresholds store `0` for default and fall back to package-var seams | Zero broken legacy captcha constraints/tests, instant cross-replica effect, clean item/area resets without clobbering Captcha page settings, and tuning stays out of backups | ✓ Verified — Phase 28 (`28-SECURITY.md` 17/17, `28-VERIFICATION.md` passed) |
| v1.2: plain tone is a per-group `plain_tone` switch backed by neutral locale keys across all 8 languages, and copy settings transfers messages and tuning only after live permission checks on both chats and a bound confirmation card | Keeps neutral defaults maintainable alongside themed copy and prevents cross-group privilege escalation | ✓ Verified — Phase 29 (`29-SECURITY.md` 18/18, `29-VERIFICATION.md` passed) |
| v1.2: Backup page reuses `/export`, `/import`, and `/reset` execution paths behind private-only two-tap cards (`bq` reset-ask code), and `event_messages` travel in backups validated by shared `eventmsg.ValidateWrite` | Single source of truth for backup format and validation; old backups without `event_messages` import unchanged | ✓ Verified — Phase 30 (`30-SECURITY.md` 13/13, `30-VERIFICATION.md` passed) |
| v1.3: Contextual AI reactions use `json` wire format (`{"emoji":"..."}`) + `MaxTokens = 512`, offer all 73 standard Telegram emojis (∩ per-chat `AvailableReactions`), include photos/stickers on vision providers, explicitly warn against non-Telegram lookalikes (`😂`, `🐱`/`😹`/`😻`/`😼`), and silently shed parse/network errors as `NONE` | Empirically proven across live Spikes 001–003 (Claude Haiku 5.5, Gemini 4 Hydrogen, Featherless `Ling-3.2-air`): eliminates Claude scratchpad leaks, Gemini `128`-token thinking truncations, and Featherless `384`-token prose overflows while hitting 15/15 red-line safety | ✓ Validated — Spikes 001–003 (2026-11-26) |
| v1.3: Owner unlocks AI/Conversations per group (provider + 2-tap data notice); once unlocked, group admins can toggle individual interactive AI features on/off, while zero-AI features (Emoji Consensus, `👎` retraction, smarter static/sticker reactions, Highlights Archive) are admin-configurable independently | Balances owner cost/privacy gate with practical per-group admin tuning | ✓ Shipped — v1.3 (Phases 31–35) |
| v1.3: Store interactive presence in dedicated `chat_presence` (`skipLocal`) + Settings page `pr`/`ph`/`pc` + `BackupModulePresence` (stripping `archive_chat_id`/`archive_thread_id`) while keeping `chat_conversations` Owner-only/excluded from Backup and leaving `copy_settings.go` untouched | Prevents Owner AI consent bypass and cross-chat archive hijacking; keeps Main at 17 rows and `settingsPages` at 31 | ✓ Shipped — v1.3 (Phases 31–35) |
| v1.3: Join all new async reaction, brief, poll, and `/inspect` lanes to `StopChat` (`chatJobs`/`chatDraining`/`chatContext()`) with zero new shutdown drains and non-tripping background reaction error shedding | Preserves 70 s webhook shutdown worst case (`stop_grace_period: 75s`) and prevents ambient reaction noise from pausing human `/ask` replies | ✓ Shipped — v1.3 (Phases 31–35) |
| v1.6: history, lore and quote continuity are isolated per forum topic `(chatID, threadID)`, and every companion producer records its turn through one atomic path so a reply to the bot's older or standalone message is never answered blind | A topic must never see another topic's context, and a quoted bot message must carry its own text | ✓ Shipped — v1.6 (Phase 44) |
| v1.6: new companion lanes (active floor, vision chime-ins, banter, rituals, digest, ambient memory, birthday greeting, milestone, welcome-back) all run under `StopChat` with no new drain, handler group or `main.go` change | Keeps the 70 s webhook shutdown budget and `stop_grace_period: 75s` unchanged | ✓ Good — v1.6 (Phases 45–47) |
| v1.6: ambient room-life memory is opt-in per group (admins' `rm` switch plus the owner's Conversations, Message log and Memories switches), claims its own cooldowns and budgets, re-reads every switch before writing and undoes itself after a forget | Quiet regulars are recognised safely, and `/forgetme` always wins a race | ✓ Good — v1.6 (Phase 46, P46-03) |
| v1.6: `/memories` shows notes only in the member's own private chat and only for a group a live `getChatMember` proves they are still in; delete buttons carry an 8-hex note hash, never text | Member-facing transparency without leaking notes to the group or to a stale membership | ✓ Good — v1.6 (Phase 46, P46-02) |
| v1.6: birthdays store only month and day (plus a `set_unix` save time), greet once per local day with a per-member PostgreSQL year claim, and use a birthday-only forget marker so `/memories` Clear all never silences or revives a greeting | Minimal personal data, exactly-once greetings across replicas, and a forget that is honoured by the greeting | ✓ Good — v1.6 (Phase 47, P47-02, P47-04, P47-07; MIL-01 wording amended by the owner at the audit) |
| v1.6: milestones are a deterministic round-number sequence (50, 100, 250, 500, 1000, then 1, 2.5, 5 × 10^n) claimed through a monotonic high-water row; welcome-backs need 10 distinct UTC active days and a 21-day gap | Predictable, zero-AI community posts that can never fire twice or go backwards | ✓ Good — v1.6 (Phase 47, P47-05, P47-06) |
| v1.6: the autonomous run deferred the live Telegram checks of Phases 44, 46 and 47 and closed the milestone with acknowledged verification overrides (closeout type `override_closeout`) | The checks need the owner's real groups and clients; code, tests, CI and three review iterations were green | ⚠️ Revisit — run the UAT checklists after deployment |

## Evolution

This document evolves at phase transitions and milestone boundaries.

**After each phase transition** (via `/gsd-transition`):
1. Requirements invalidated? → Move to Out of Scope with reason
2. Requirements validated? → Move to Validated with phase reference
3. New requirements emerged? → Add to Active
4. Decisions to log? → Add to Key Decisions
5. "What This Is" still accurate? → Update if drifted

**After each milestone** (via `/gsd-complete-milestone`):
1. Full review of all sections
2. Core Value check — still the right priority?
3. Audit Out of Scope — reasons still valid?
4. Update Context with current state

---
*Last updated: 2026-12-08 after v1.6 milestone*
