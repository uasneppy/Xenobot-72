---
phase: 44-continuity-and-persona-polish
reviewed: 2026-12-08T16:00:00Z
depth: standard
files_reviewed: 35
files_reviewed_list:
  - AGENTS.md
  - locales/en.yml
  - xenobot/modules/chat_brief.go
  - xenobot/modules/chat_brief_judge_test.go
  - xenobot/modules/chat_brief_test.go
  - xenobot/modules/chat_chime.go
  - xenobot/modules/chat_chime_test.go
  - xenobot/modules/chat_flow_test.go
  - xenobot/modules/chat_followup_worker.go
  - xenobot/modules/chat_followup_worker_test.go
  - xenobot/modules/chat_history.go
  - xenobot/modules/chat_inspect.go
  - xenobot/modules/chat_inspect_test.go
  - xenobot/modules/chat_language.go
  - xenobot/modules/chat_language_test.go
  - xenobot/modules/chat_lore.go
  - xenobot/modules/chat_lore_gate_test.go
  - xenobot/modules/chat_polls.go
  - xenobot/modules/chat_polls_test.go
  - xenobot/modules/chat_run.go
  - xenobot/modules/chat_settings.go
  - xenobot/modules/chat_settings_test.go
  - xenobot/modules/chat_watch.go
  - xenobot/modules/chat_watch_test.go
  - xenobot/modules/presence.go
  - xenobot/modules/showsup_banter.go
  - xenobot/modules/showsup_banter_test.go
  - xenobot/modules/showsup_ritual.go
  - xenobot/modules/showsup_ritual_test.go
  - xenobot/modules/showsup_translate.go
  - xenobot/modules/showsup_translate_test.go
  - xenobot/utils/chatprompt/ambient_test.go
  - xenobot/utils/xenopersona/persona.md
  - xenobot/utils/xenopersona/persona_uk.md
  - xenobot/utils/xenopersona/xenopersona_test.go
findings:
  critical: 0
  warning: 1
  info: 11
  total: 12
  necessity: 1
status: issues_found
---

# Phase 44: Code Review Report (re-review after fix pass)

**Reviewed:** 2026-12-08T16:00:00Z
**Depth:** standard
**Files Reviewed:** 35
**Status:** issues_found

## Summary

This is the `--auto` re-review after the fix pass. I read the fix commits `b230547..HEAD` (799902e CR-01, fb909fb WR-01,
b90e896 WR-02, 97f25d2 WR-03, 1d478ab active-floor refresh-only, 0230f6c migration-test predicate) against the current source,
then re-checked the rest of the phase scope. Gates I ran myself: `CGO_ENABLED=0 go build ./...`, `go vet -tags testtools
./xenobot/modules`, `make check-translations`, `go test ./xenobot/i18n`, and the targeted module tests
`TestChatReplyToBotContinuity`, `TestChatQuoteSurvivesFilteredHistoryTurn`, `TestShowsUpTranslate`,
`TestChatFlowActiveFloorLifecycle`, `TestChatLanguageTranscriptFilter`, `TestChatTopicHistoryIsolation`,
`TestSettingsChatPageFitsEveryLocale` and `TestSettingsChatCallbackBytes`. All pass.

### Status of the previous findings

| ID | Status | Notes |
|----|--------|-------|
| CR-01 | **Fixed** | `chatPopulateQuoted` (`chat_watch.go:423-442`) quotes a bot message only when `chatOwnMessageKind` finds it in `:mine`. Otherwise it clears `quotedMessageID` and attaches no media. A Redis error or a nil client gives `own=false`, so the check fails closed. The read runs only in `chatJobOf`, after the message is addressed or admitted to the floor, so the unaddressed hot path pays nothing. The regression subtest (mention + reply to an `/info`-style message with digits, a handle and a photo) is correct. All 8 `settings_chat_data_notice` texts were updated and still fit the page (see IN-11 for wording). |
| WR-01 | **Fixed** | `chatReadHistoryDetailedThread` returns IDs in parallel with each rendered turn, `chatDropForeignBotTurnsWithIDs` keeps the two slices aligned, and `chatPrepareJobRequest` drops the quote only when `chatTurnShown` holds. The full `historyIDs` set is still used for ambient dedupe, which is correct. `ids[i]` cannot go out of range because the only caller passes slices of equal length. |
| WR-02 | **Partially fixed** | The relay set and `chatPopulateRelayQuote` work while the set exists. The set expires on its own clock, which reopens the issue. See **WR-04**. |
| WR-03 | **Fixed** | The three stale sentences now match the code. One related claim is now inaccurate; see IN-05. |
| IN-01 | Open | Not touched. |
| IN-02 | Open | Not touched. |
| IN-03 | Open | `chat_settings.go:347-363` still deletes `:ht` after a failed `SMembers`. |
| IN-04 | Partially fixed | Quoted bot text is now dropped when `chatDraftShown` matches (`chat_watch.go:486`). Quoting a foreign-script turn is a deliberate design choice the fixer documented, so that part stays open by decision. |
| IN-05 | Open | AGENTS.md now says the opposite of the code; see the updated text below. |
| IN-06 | Partially fixed | The `chatJobOf` comment is updated. The `chat_history.go:14-18` header still describes the old memory. |
| IN-07 | Open | `chat_lore.go:332-334`. |
| IN-08 | Open | `xenobot_test.go:259,271`. |

The 1d478ab change (`chatArmActiveFloor(..., refreshOnly)` with `SET XX`) is correct: a continuation turn can no longer reopen a
floor that a human-to-human reply closed while its provider call was in flight, and the new subtest drives that through the real
dispatcher. Its `redis.Nil` branch cannot run (IN-09). The 0230f6c migration-test change loosens the predicate assertion only
enough to accept Phase 45's widened index, and `TestCompanionPresenceUpgradeMigrationPostgres` covers the widened form. No
regression found.

Wiping: `chatRelayKey` shares the `{chat}` hash tag with `:mine`, and `chatWipeMemory` deletes it in the same `DEL`. No other
production path deletes `:mine`, so the relay key is wiped everywhere `:mine` is.

## Narrative Findings (AI reviewer)

## Warnings

### WR-04: The relay set expires independently of `:mine`, so an older translation is again quoted in the bot's own voice

**File:** `xenobot/modules/chat_history.go:242-286` (`chatRememberRelay`, `chatOwnMessageKind`, `chatRememberOwnPipe`); `AGENTS.md:3936`

**Issue:** `chatRememberOwnPipe` renews the expiry of only the key it is given. Every message the feature sends (conversation
replies, refusals, polls, briefs, rituals, follow-ups, banter, inspect verdicts, tie-breakers, translations) renews `:mine`'s
24 h TTL. Only a translation renews `:relay`'s TTL. In a chat that keeps talking to the bot but has no 🤓 translation for 24 hours,
`:relay` expires while `:mine` still holds the translation's ID, because `:mine` is trimmed by count (newest 200), not by age.
A later reply to that translation then gets `own=true, relay=false` from `chatOwnMessageKind`. `chatPopulateBotQuote` renders the
member-authored text as `Xenobot-72: …` with `quotedFromBot` set. This is exactly the WR-02 escalation the fix was meant to close.

The attacker needs nothing special: post instructions in another language, get them 🤓-translated, wait a day while the group goes
on chatting with the bot, then reply to the translation with a mention.

A second, smaller fail-open has the same effect. `chatOwnMessageKind` treats any error on the `:relay` `ZSCORE` other than a miss
as "not a relay" (`return true, rel.Err() == nil`). A timeout or connection error that hits after the `:mine` reply was read
therefore also falls back to the bot voice. `AGENTS.md:3936` says the relay set has the "same trimming and expiry" as `:mine`.
That is true of the constants but not of how the TTL is renewed, so the documentation hides the gap.

**Fix:** Keep the two keys' lifetimes coupled, and fail closed on the relay read. For example, renew the relay TTL on every `:mine`
write (EXPIRE on a missing key is a no-op, and both keys share the `{chat}` slot):

```go
// chatRememberOwnPipe(ctx, pipe, chatID, key, messageID) — or in each caller's TxPipelined:
pipe.ZAdd(ctx, key, redis.Z{Score: float64(messageID), Member: strconv.FormatInt(messageID, 10)})
pipe.ZRemRangeByRank(ctx, key, 0, -chatMineMax-1)
pipe.Expire(ctx, key, chatMineTTL)
pipe.Expire(ctx, chatRelayKey(chatID), chatMineTTL) // the relay subset lives exactly as long as :mine
```

and in `chatOwnMessageKind`:

```go
if mine.Err() != nil {
	return false, false
}
switch err := rel.Err(); {
case err == nil:
	return true, true
case errors.Is(err, redis.Nil):
	return true, false
default:
	return false, false // unknown kind: quote nothing rather than speak in the bot's voice
}
```

Another option is to encode the kind in the `:mine` member itself (for example `r:<id>`), so one read answers both questions and
the two can never diverge. Add a subtest that records a translation, fast-forwards miniredis past `chatMineTTL` while renewing
`:mine` with a plain `chatRememberOwn`, replies to the translation, and asserts `Translation:` rather than `Xenobot-72:`. Update
AGENTS.md:3936 to match.

## Info

### IN-01: Companion producers write `:mine` and `:h` with no Conversations-on check (still open)

**File:** `xenobot/modules/chat_polls.go:717-724`, `xenobot/modules/chat_brief.go:705-715`
**Issue:** Unchanged from the previous review. Tie-breaker fallbacks and briefs can recreate `:h`/`:mine` after Conversations Off.
**Fix:** Skip the transcript and `:mine` writes while `!Enabled`, or document the residual.

### IN-02: Companion writes take up the 12-line window and renew the transcript TTL (still open)

**File:** `xenobot/modules/chat_history.go:185-221`
**Issue:** Unchanged. Bot-only writes renew `Expire(historyKey, 2h)`, so member lines can outlive the disclosed two hours.
**Fix:** Use `ExpireNX` for bot-only writes, or apply an age cutoff on read.

### IN-03: `chatWipeMemory` deletes `:ht` even when reading it failed (still open)

**File:** `xenobot/modules/chat_settings.go:347-363`
**Issue:** Unchanged. When `SMembers` fails, `chatHistoryThreadsKey` is still deleted, and the `:h:<thread>` keys can no longer be
found by a second Off.
**Fix:** Leave `:ht` out of `keys` when `SMembers` returned an error.

### IN-04: Quoted bot text skips the foreign-script filter (partially fixed)

**File:** `xenobot/modules/chat_watch.go:473-496`
**Issue:** The draft filter now applies to quotes. A foreign-script bot turn that the history reader removed is still quoted. The
fixer marked this as a deliberate design choice, so it stays open only as a design note. `chat_leak.go:47-48` also says a brief,
verdict or poll "is never run through" the draft detector. Quoted briefs and verdicts now are, as history entries already were.
**Fix:** Decide and record the choice in AGENTS.md. Update the `chatStripReasoning` comment.

### IN-05: Partial brief delivery records none of its parts, and AGENTS.md now says every part is recorded

**File:** `xenobot/modules/chat_brief.go:698-715`, `AGENTS.md:666-667`
**Issue:** `chatBriefDeliver` still returns on a send error before the `chatRememberOwn` loop, so parts 1..k of a failed 5-part
brief never join `:mine`. The WR-03 edit to AGENTS.md now states "every part delivered to the group is added to the set of the
feature's own message IDs", which is false for a partial delivery.
**Fix:** Record `sentMsgs` before the early return, or say "a fully delivered brief" in AGENTS.md.

### IN-06: `chat_history.go` file header still describes the pre-Phase-44 memory (partially fixed)

**File:** `xenobot/modules/chat_history.go:14-18`
**Issue:** The header says the memory "holds only what was addressed to the bot and the bot's own replies" and lists two keys. It
does not mention standalone companion lines or the new `:relay` set. The `chatWipeMemory` comment (`chat_settings.go:330-333`)
also omits `:relay`.
**Fix:** Update both comments.

### IN-07: Impossible-state guard: nil context check in `chatLoreWipe` (still open)

**File:** `xenobot/modules/chat_lore.go:332-334`
**Category:** necessity
**Issue:** Unchanged. All three callers pass a non-nil context: `chat_settings.go:364,371` pass `context.Background()`, and
`chatLoreClear` passes its apply context.
**Fix:** Remove the guard.

### IN-08: `TestEmpathyGearShift` asserts literal persona sentences (still open)

**File:** `xenobot/utils/xenopersona/xenopersona_test.go:259,271`
**Issue:** Unchanged. Exact-phrase assertions break on any rewording, against the AGENTS.md testing rule.
**Fix:** Use structural checks, or record a deliberate exception.

### IN-09: Dead `redis.Nil` branch after `SetXX`

**File:** `xenobot/modules/chat_run.go:333-338`
**Issue:** `client.SetXX` returns a `*BoolCmd`. Its `readReply` in go-redis v9.22.0 (`command.go:1755-1764`) turns the nil reply
of a `SET ... XX` that did not set into `val=false, err=nil`. So `errors.Is(err, redis.Nil)` can never be true. The code still
behaves correctly, because a non-set gives `err == nil` and nothing is logged, but the comment "The floor was closed meanwhile"
describes a branch that never runs.
**Fix:** Drop the `redis.Nil` check, and read `.Val()` if the closed-floor case should ever be observed.

### IN-10: A bare reply to a bot message now reads `:mine` twice

**File:** `xenobot/modules/chat_watch.go:333-334`, `xenobot/modules/chat_watch.go:433`
**Issue:** `chatAddressed` makes one `ZSCORE :mine` round trip for a bare reply, then `chatJobOf` → `chatOwnMessageKind` makes a
second pipelined round trip (`:mine` + `:relay`) for the same message. That is one extra synchronous Redis round trip per answered
bare reply in the watcher. It is not on the unaddressed hot path, so the cost is small.
**Fix:** Have `chatAddressed` call `chatOwnMessageKind` and pass the result into `chatJobOf`, or accept the extra read.

### IN-11: Updated data notice says "conversation replies", but every `:mine` message is quoted

**File:** `locales/en.yml:2397` (`settings_chat_data_notice`, and the same text in the other 7 locales)
**Issue:** The notice now says the provider gets the replied-to message "when that is someone else's or one of the bot's own
conversation replies". In fact, any `:mine` message is quoted. That includes group briefs and `/judge` verdicts (summaries and
scores of logged member messages, with first names), `/referendum` polls, ritual lines, follow-ups, inspect verdicts, tie-breakers,
banter labels and translations. A quoted `/judge` verdict carries content from other group messages, which the same notice lists
under "Never sent … any other messages of the group". The Indonesian text ("balasan bot") is broader than the others. The provider
produced these texts in the first place, so the privacy impact is small, but the consent text should match.
**Fix:** Reword to "one of the bot's own conversation-feature messages (replies, briefs, verdicts, polls, translations)" within the
page budget, or narrow the quote to conversation replies only.

---

_Reviewed: 2026-12-08T16:00:00Z_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
