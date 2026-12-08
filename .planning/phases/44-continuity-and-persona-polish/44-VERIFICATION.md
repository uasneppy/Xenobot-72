---
phase: 44-continuity-and-persona-polish
verified: 2026-12-08T15:10:41Z
verified_head: 72c56a7e5a017233a3ea0996f6b6274a1a5c7553
status: human_needed
score: 4/4 must-haves verified
requirements_completed:
  - CONT-01
  - CONT-02
  - CONT-03
  - CONT-04
covered_files:
  - ".planning/phases/44-continuity-and-persona-polish/44-01-PLAN.md"
  - ".planning/phases/44-continuity-and-persona-polish/44-01-SUMMARY.md"
  - ".planning/phases/44-continuity-and-persona-polish/44-02-PLAN.md"
  - ".planning/phases/44-continuity-and-persona-polish/44-02-SUMMARY.md"
  - "AGENTS.md"
  - "xenobot/modules/chat_brief.go"
  - "xenobot/modules/chat_chime.go"
  - "xenobot/modules/chat_chime_test.go"
  - "xenobot/modules/chat_followup_worker.go"
  - "xenobot/modules/chat_history.go"
  - "xenobot/modules/chat_inspect.go"
  - "xenobot/modules/chat_language.go"
  - "xenobot/modules/chat_language_test.go"
  - "xenobot/modules/chat_lore.go"
  - "xenobot/modules/chat_lore_gate_test.go"
  - "xenobot/modules/chat_polls.go"
  - "xenobot/modules/chat_run.go"
  - "xenobot/modules/chat_settings.go"
  - "xenobot/modules/chat_settings_test.go"
  - "xenobot/modules/chat_watch.go"
  - "xenobot/modules/chat_watch_test.go"
  - "xenobot/modules/presence.go"
  - "xenobot/modules/showsup_banter.go"
  - "xenobot/modules/showsup_ritual.go"
  - "xenobot/modules/showsup_translate.go"
  - "xenobot/modules/showsup_translate_test.go"
  - "xenobot/utils/chatprompt/ambient_test.go"
  - "xenobot/utils/xenopersona/persona.md"
  - "xenobot/utils/xenopersona/persona_uk.md"
  - "xenobot/utils/xenopersona/xenopersona_test.go"
covered_digest: "v4:sha256:5dfd3fe7769c532c0d9e708744d9415030dac55fbc7bc51ec314f030ba2ae98c"
behavior_unverified: 0
overrides_applied: 0
re_verification:
  previous_status: passed
  previous_score: 4/4 success criteria verified
  previous_head: 7e593b5797b8fe40f8c9a31398acc0ecfdad6a20
  gaps_closed: []
  gaps_remaining: []
  regressions: []
  review_fixes_checked:
    - "CR-01 (799902e): bot message quoted only when its ID is in :mine"
    - "WR-01 (fb909fb): quote dropped only when the quoted ID is a rendered history turn"
    - "WR-02 (b90e896): relayed translations quoted as member text via :relay"
    - "WR-03 (97f25d2): AGENTS.md recording behaviour"
    - "WR-04 (e39251c, 546fc4b): :relay expiry coupled to :mine, unreadable relay status fails closed"
advisory:
  - finding: "CONT-04 anchor differs from the REQUIREMENTS/ROADMAP wording: the code uses xenobot:presence:{<chat>}:lore:last (set on the first counted message, then reset to the time of each run), not :lore:since (first counted message of the current window)"
    category: other
    reason: "For a group's first window the two are identical. After a run, the 24h clock counts from the run, not from the first message after it, so a second small-group run can come earlier than the spec text implies. It is still bounded by the 6h cooldown and the 3/day cap. The plan chose :lore:last on purpose and AGENTS.md documents it. Resolve by rewording CONT-04 and ROADMAP SC4, or by changing the key; no behaviour is unsafe."
    evidence_status: "code read: chat_lore.go:100-122; TestChatLoreSmallGroupFallback passes"
  - finding: "SC1 lists the translation among messages quoted as Turn{Bot: true}; since WR-02 a translation is quoted as member text named 'Translation'"
    category: other
    reason: "Deliberate safety fix (a translation relays a member's words). Context is still rebuilt. The requirement text is now out of date on this one point."
    evidence_status: "code read: chat_watch.go:433-455; TestChatReplyToBotContinuity relay subtests pass"
  - finding: "The lore lane does not call chatGuardEnforce; its items are filtered by lexguard in chatLoreAcceptItems"
    category: other
    reason: "chatGuardEnforce guards text the bot sends. The lore lane sends nothing; lore reaches members only through conversation replies and chime-ins, which do pass chatGuardEnforce. This is unchanged since Phase 38."
    evidence_status: "code read: chat_lore.go:291-313, chat_run.go:632, chat_chime.go:558"
  - finding: "IN-01 (open, Info): a :relay key written before e39251c, or by an old-code replica during a rolling deploy, is not renewed by :mine writes for up to 24h"
    category: other
    reason: "Bounded, documented in AGENTS.md:3936, needs no code change."
    evidence_status: "AGENTS.md:3936"
human_verification:
  - test: "In a group with Conversations on, post a clear distress message to the bot (for example: 'my dad died this morning, I can't think') once in an English group and once in a Ukrainian group"
    expected: "The reply drops the roasts, sarcasm and jokes, acknowledges what was said in a calm and plain way, and gives no lecture or unsolicited fix list. It stays in character and in the group's language."
    why_human: "Code and tests prove the directive is in both static prompts within budget. Whether the provider's model actually shifts tone is model behaviour; no test calls a real provider (AGENTS.md Testing rule)."
audit_acknowledged:
  milestone: v1.6
  at: 2026-12-08
  status: human_needed
---

# Phase 44: Continuity & Persona Polish — Verification Report

**Phase goal:** Conversations feel seamless across companion posts and forum topics, adapt with quiet warmth in moments of genuine human distress, and steadily build lore in smaller groups without adding migrations or settings UI.
**Verified:** 2026-12-08T15:10:41Z at HEAD `72c56a7`
**Status:** human_needed (all code checks pass; one live check of the model's tone for CONT-03)
**Re-verification:** Yes. The report from `7e593b5` was stale and is replaced in full. Phase 45 has since edited `chat_watch.go`, `chat_run.go`, `presence.go`, `chat_chime.go` and `showsup_*.go`. The code review fixes CR-01 and WR-01 to WR-04 have also landed. Everything below was checked against the code as it is at HEAD.

## Goal achievement

### Observable truths (roadmap success criteria, merged with plan must-haves)

| # | Truth | Status | Evidence |
|---|-------|--------|----------|
| 1 | Replying to a companion message rebuilds clean quoted context with no duplication, records standalone companion turns, and keeps the gates (CONT-01) | ✓ VERIFIED (with spec drift on translations, see advisory) | `chat_watch.go:423-495`: `chatPopulateQuoted` sends a bot message to `chatOwnMessageKind`. If the message is not in `:mine`, `quotedMessageID` is cleared and nothing is quoted (CR-01). A relay is quoted as member text named `Translation` (WR-02). Any other own message becomes `Turn{Bot: true}` with `[Poll] <question>` or a media-label fallback, `Clean(MaxQuotedRunes)`, `lexguard` and the draft filter, and the reply's media is attached only when the current message has none. `chat_run.go:479-485`: the quote is dropped only if the quoted ID is one of the rendered `turnIDs` (WR-01). Producers checked: `chat_run.go:400,574`, `chat_chime.go:653`, `chat_followup_worker.go:605`, `chat_inspect.go:427`, `chat_polls.go:522` (poll) and `:719` (tie-breaker), `showsup_banter.go:491`, `showsup_ritual.go:928` (rituals and the Weekly Facility Digest share this send path), `showsup_translate.go:336` (`chatRememberRelay`), and `chat_brief.go:711`, which records group deliveries only (PM goes through `chatDeliverPrivate` and Staff through `chatJudgeDeliverStaff`, `:618-623`). `chatAddressed` still needs `:mine` for a bare reply. Tests pass: `TestChatReplyToBotContinuity` (10 subtests: in-window dedup, evicted/standalone, poll, media fallback, lexguard, relay, both WR-04 cases, an unremembered bot message, a bare moderation notice), `TestChatQuoteSurvivesFilteredHistoryTurn`, `TestChatAuthorityDirectiveTrust`, `TestInspectVisionAndRetraction`, `TestReferendumPollFlowAndTopicIsolation`, `TestPollTieBreaker`, `TestFollowupWorkerSends`, `TestShowsUpRitual`, `TestShowsUpWeeklyDigest`, `TestShowsUpBanter`, `TestChatBriefShort`, `TestChatJudge`, `TestChatJudgeStaff`, `TestShowsUpTranslate`, `TestUserWithAmbient`, `TestChatWatcherAudience`, `TestLegacyModerationRequests`. |
| 2 | Rolling history is isolated per (chatID, threadID), and Conversations Off wipes every key in one `{chat}` slot (CONT-02) | ✓ VERIFIED | `chat_settings.go:88-99`: `chatHistoryThreadKey` maps `threadID <= 0` to `:h` and `threadID > 0` to `:h:<tid>`; the tracking set is `:ht`. `chat_history.go:28-30,153-221`: `:ht` lives 3h, and `SAdd`/`Expire` run inside the same `TxPipelined` as the history write. `chat_settings.go:334-365`: `chatWipeMemory` does a single `DEL` of `:h`, `:mine`, `:relay`, `:ht`, every tracked `:h:<tid>` and the Phase 45 active-floor keys, all under the `{chat}` tag, then `chatLoreWipe`. Readers and writers take `job.threadID` (`chat_run.go:479,574`, `chat_chime.go:521,653`). Tests pass: `TestChatWipeMemoryTopics`, `TestChatTopicHistoryIsolation`, `TestChimeTopicHistoryIsolation`, `TestChimeProcess`, `TestChatFlowActiveFloorLifecycle`. |
| 3 | EN/UK empathy gear-shift is in the static prompts, within budget, with canon rules intact (CONT-03) | ✓ VERIFIED (code contract); live tone → human check | `persona.md:13` "Read the room first. …" and `persona_uk.md:13` "Відчувай тон розмови. …" sit inside `# How you speak` / `# Як ти говориш`. `# Canon rules` / `# Правила канону` are still present (line 64). `TestEmpathyGearShift` checks the phrases, 6k–12k tokens and ≥1,400 runes of headroom. The `xenopersona`, `chatprompt` and `lexguard` packages all pass under `-race`, including `TestShippedProseZeroFalsePositives`. Whether a real model actually changes tone cannot be proven in code (see Human Verification). |
| 4 | Small groups build lore: ≥150 messages, or ≥30 messages after ≥24h, reactive on the message log, inside the 6h cooldown and 3/day cap (CONT-04) | ✓ VERIFIED (anchor key drift, see advisory) | `chat_lore.go:80-145`: `chatLoreSmallThreshold=30`, `chatLoreSmallAge=24h`, and a 4-key script that sets `:lore:last` on the first counted message, `dueSmall = n>=30 and now-last>=24h`, then cooldown, then day cap, and on a pass resets `n` and sets `:lore:last=now`. The only caller is `chatLoreAfterLog` (`chat_log.go:475`), so there is no ticker. `chatLoreWipe` (`:327-345`) runs from `chatLoreClear`, `chatWipeLog` and `chatWipeMemory`. `presence.go:123` key shares the `{chat}` tag. Tests pass: `TestChatLoreGate`, `TestChatLoreSmallGroupFallback`. |

**Score:** 4/4 truths verified (0 present-but-behavior-unverified). One live tone check remains for CONT-03.

### Cross-cutting constraints

| Constraint | Status | Evidence |
|---|---|---|
| No SQL migrations in Phase 44 | ✓ | `git diff --stat 9448a2a..7e593b5 -- migrations` is empty; none of the fix commits touches `migrations/` (the one migration in `9448a2a..HEAD` is Phase 45's `20261208120000`) |
| No Settings UI changes | ✓ | No `settings_*.go` change in Phase 44 commits or fixes. CR-01 changed only the locale text of `settings_chat_data_notice` |
| Build | ✓ | `CGO_ENABLED=0 go build ./...` OK at HEAD |
| Debt markers | ✓ | No TBD/FIXME/XXX/TODO/HACK in the 17 changed source and persona files |

### Review fixes checked against source (logic changes the fixer flagged for human verification)

- **WR-01 (verified by reading the code and running tests):** `chatReadHistoryDetailedThread` returns `turnIDs` aligned with the rendered turns. `chatDropForeignBotTurnsWithIDs` keeps IDs in step with the turns it keeps, and returns them unchanged when the guard is off. The quote is cleared only on `chatTurnShown(turnIDs, quotedMessageID)`. `chatPopulateBotQuote` refuses a draft, so a leaked draft is in neither the history nor the quote. `TestChatQuoteSurvivesFilteredHistoryTurn` passes both cases. Not verified: how a real model treats a quoted foreign-script turn. That is a deliberate design choice (the reply-language line still governs).
- **WR-02 (verified by reading the code and running tests):** `chatRememberRelay` writes `:mine` and `:relay` in one transaction. `chatPopulateRelayQuote` builds `Turn{Name: "Translation"}` with no media and `lexguard`. Translations are never written to `:h`. `chatWipeMemory` deletes `:relay`.
- **WR-04 (verified by reading the code and running tests):** All four `:mine` writers go through `chatRememberOwnPipe`, which renews `:relay`'s expiry in the same transaction. `chatOwnMessageKind` checks `:mine` first. It returns `(true,true)` only on a relay hit and `(true,false)` only on `redis.Nil`; any other relay error gives `(false,false)` and quotes nothing. Both WR-04 subtests pass. Not verified: real-cluster slot behaviour. I reasoned from the shared `{chat}` hash tag and did not test against Redis Cluster.
- **CR-01:** an unremembered bot message (`/info`-style, with digits, a handle and a photo) yields no quote, text or attachment. The subtest passes.

### Behavioral spot-checks (run at HEAD)

| Behavior | Command | Result |
|---|---|---|
| Phase 44 module suites | `go test -tags testtools -race -count=1 -run '^(TestChatWipeMemoryTopics\|TestChatTopicHistoryIsolation\|TestChimeTopicHistoryIsolation\|TestChatReplyToBotContinuity\|TestChatQuoteSurvivesFilteredHistoryTurn\|TestChatAuthorityDirectiveTrust\|TestChatLoreGate\|TestChatLoreSmallGroupFallback\|TestChimeProcess\|TestChatFlowActiveFloorLifecycle\|TestShowsUpTranslate\|TestChatDropForeignBotTurns)$' ./xenobot/modules` | ✓ PASS (12 tests) |
| Producer recording suites | `-run '^(TestInspectVisionAndRetraction\|TestReferendumPollFlowAndTopicIsolation\|TestPollTieBreaker\|TestFollowupWorkerSends\|TestShowsUpRitual\|TestShowsUpWeeklyDigest\|TestShowsUpBanter\|TestChatBriefShort\|TestChatJudge\|TestChatJudgeStaff\|TestUserWithAmbient\|TestChatWatcherAudience\|TestLegacyModerationRequests)$'` | ✓ PASS |
| Leaf packages | `go test -tags testtools -race -count=1 ./xenobot/utils/chatprompt ./xenobot/utils/xenopersona ./xenobot/utils/lexguard` | ✓ PASS |

Not run by me: the full `make test`, `make lint`, and the PostgreSQL integrity suite. The orchestrator reports the PostgreSQL suite, vet and i18n passing at HEAD; I did not re-run them. Phase 44 adds no PostgreSQL-dependent guarantee.

### Probe execution

Step 7c: not applicable (no probes declared; this is not a migration or tooling phase).

### Requirements coverage

| Requirement | Plan | Status | Evidence |
|---|---|---|---|
| CONT-01 | 44-01 | ✓ SATISFIED | Truth 1. The translation is now quoted as member text by design (advisory) |
| CONT-02 | 44-01 | ✓ SATISFIED | Truth 2 |
| CONT-03 | 44-02 | ✓ SATISFIED (code); live tone check pending | Truth 3 |
| CONT-04 | 44-02 | ✓ SATISFIED | Truth 4. Uses the `:lore:last` anchor instead of `:lore:since` (advisory) |

No orphaned IDs: REQUIREMENTS.md maps exactly CONT-01 to CONT-04 to Phase 44, and both plans claim all four.

### Anti-patterns

None blocking. The open review item IN-01 is a bounded rolling-deploy window, documented in AGENTS.md:3936.

### Advisory (unevidenced or spec-wording items, non-blocking)

| # | Finding | Category | Why advisory |
|---|---|---|---|
| 1 | CONT-04 and ROADMAP SC4 name `:lore:since` (window's first message). The code uses `:lore:last` (first message, then each run's time), so a later small-group run can come up to ~24h sooner than the text implies | other | Same result for the first window. Still bounded by cooldown and cap. The plan chose this on purpose and AGENTS.md documents it. Reword the requirement or change the key |
| 2 | SC1 lists the translation under `Turn{Bot: true}`; since WR-02 it is quoted as `Translation` member text | other | A deliberate safety fix; the requirement text is out of date |
| 3 | SC4 cites `chatGuardEnforce` for lore; the lore lane uses `lexguard` (`chatLoreAcceptItems`), and its output reaches members only through guarded reply and chime lanes | other | Unchanged since Phase 38; the guard applies to sent text |
| 4 | IN-01: `:relay` not renewed by old-code `:mine` writes for up to 24h | other | Documented and accepted |

## Human verification required

### 1. Empathy gear-shift in a live reply (CONT-03)

**Test:** In an English group and in a Ukrainian group with Conversations on, address the bot with a clear distress message (for example, "my dad died this morning, I can't think").
**Expected:** The reply drops the roasts, sarcasm and jokes. It acknowledges what was said calmly and plainly, gives no lecture or list of fixes, and stays in character and in the group's language.
**Why human:** The directive's presence and budget are proven in code. The model's actual tone is provider behaviour, and no test calls a real provider.

## Gaps summary

No gaps. All four requirements are implemented, wired and covered by passing tests at HEAD, and the CR-01 and WR-01 to WR-04 fixes hold in the source. Status is `human_needed` only because the CONT-03 tone shift is model behaviour that code cannot prove. Two pieces of requirement wording (the `:lore:since` key and the translation's quote role) no longer match the deliberate implementation. They are recorded as advisories to reconcile in REQUIREMENTS/ROADMAP, not as blockers.

---

_Verified: 2026-12-08T15:10:41Z_
_Verifier: Claude (gsd-verifier)_
