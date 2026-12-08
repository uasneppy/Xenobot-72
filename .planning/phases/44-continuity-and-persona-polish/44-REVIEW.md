---
phase: 44-continuity-and-persona-polish
reviewed: 2026-12-08T00:00:00Z
depth: standard
files_reviewed: 29
files_reviewed_list:
  - AGENTS.md
  - xenobot/modules/chat_brief.go
  - xenobot/modules/chat_brief_judge_test.go
  - xenobot/modules/chat_brief_test.go
  - xenobot/modules/chat_chime.go
  - xenobot/modules/chat_chime_test.go
  - xenobot/modules/chat_followup_worker.go
  - xenobot/modules/chat_followup_worker_test.go
  - xenobot/modules/chat_history.go
  - xenobot/modules/chat_inspect.go
  - xenobot/modules/chat_inspect_test.go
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
  - xenobot/utils/chatprompt/ambient_test.go
  - xenobot/utils/xenopersona/persona.md
  - xenobot/utils/xenopersona/persona_uk.md
  - xenobot/utils/xenopersona/xenopersona_test.go
findings:
  critical: 1
  warning: 3
  info: 8
  total: 12
  necessity: 1
status: issues_found
---

# Phase 44: Code Review Report

**Reviewed:** 2026-12-08T00:00:00Z
**Depth:** standard
**Files Reviewed:** 29
**Status:** issues_found

## Summary

I reviewed the Phase 44 changes as they stand at HEAD: the topic-isolated rolling history (`:h` / `:h:<thread>` / `:ht`), the
reply-to-bot quote, the companion producers writing to `:mine` and the transcript, the empathy paragraphs in the persona, and the
small-group lore gate. I read the Phase 44 diff (`18bcd53..b13c864`) and then the HEAD code, because Phase 45 later split
`chatJobOf` into `chatPopulateBotQuote` and other helpers.

The topic keys, the hash-tagged wipe and the Lua lore gate are correct for what they are meant to do. The main defect is in
`chatPopulateBotQuote`. It quotes any bot-authored message the speaker replies to, not only messages the conversation feature
sent. That puts `/id` and `/info` output (user IDs and @usernames), welcome texts and moderation notices into the provider
request, labelled as the bot's own earlier reply. It also breaks the data disclosure the owner agrees to before turning
conversations on. Smaller problems:

- The quote is dropped when it matches a history turn that was filtered out, so no context is sent at all.
- Member text that was translated by 🤓 is shown to the model as the bot's own words.
- AGENTS.md still describes rituals and briefs as they worked before this phase, which breaks the project rule to update it in the same commit.

The prior verification report's items (`chatJobOf` complexity and the duplicate `## Commits` block) are fixed at HEAD and are not
repeated here.

## Narrative Findings (AI reviewer)

## Critical Issues

### CR-01: Reply-to-bot quote sends any bot message to the provider, including user IDs and usernames, against the owner's disclosure

**File:** `xenobot/modules/chat_watch.go:422-468` (`chatPopulateQuoted`, `chatPopulateBotQuote`); disclosure `locales/en.yml:2397` (`settings_chat_data_notice`, and the same text in the other 7 locales)

**Issue:** `chatPopulateQuoted` sends every reply whose `From.Id == b.Id` to `chatPopulateBotQuote`. That function quotes the
replied-to message's full text (or caption, poll question or media label) as `Turn{Bot: true}` and attaches its media. It never
checks that the message is one the conversation feature sent. `chatIsOwnMessage` / `:mine` is consulted only by `chatAddressed`,
and only for a *bare* reply. A message addressed by `@mention`, by name (vocative) or by `/ask`, that also replies to *any* bot
message, therefore forwards that message's content to the provider. Bot messages in a group include:

- `/id` and `/info` replies (`misc_user_id`, `misc_user_info`: numeric user IDs, chat IDs, names, usernames);
- welcome and goodbye texts filled with `{username}`, `{id}` or `{mention}`;
- warn, ban and mute notices carrying admin-typed reasons;
- notes and filter replies.

Example: member A runs `/info @victim`, then member B replies to that output with "@Xenobot what do you think of this person?".
Anthropic, Google or Featherless then receives the victim's numeric ID and @username, presented as "Xenobot-72: …", which the
closing line calls "your own earlier replies".

This contradicts three things:
- The documented request invariant (AGENTS.md, chatprompt: "carries no user ID, username or chat ID").
- The owner's consent text, which says the provider gets "the message it replies to **when that is someone else's**" and
  "Never sent: user IDs, usernames of members".
- The documented scope of `:mine`, which excludes moderation notices on purpose.

Before Phase 44 a reply to a bot message sent no quote. This is new behaviour. The only test of the moderation-notice case
(`bare reply to unremembered moderation notice stays ignored`) covers a bare reply, never a mention plus a reply, so the leak is
not tested.

**Fix:** Quote only bot messages the feature actually sent, and keep the disclosure accurate.

```go
func chatPopulateQuoted(b *gotgbot.Bot, job *chatJob, reply *gotgbot.Message, provider string) {
	job.quotedMessageID = reply.MessageId
	if reply.From == nil || reply.From.Id != b.Id {
		chatPopulateMemberQuote(job, reply, provider)
		return
	}
	// Only a message of the conversation feature (:mine) is context; a moderation notice, /id, /info,
	// a welcome or a note carries IDs, usernames or admin text and is never quoted.
	if client := chatRedisClient(); client == nil || !chatIsOwnMessage(client, job.chatID, reply.MessageId) {
		job.quotedMessageID = 0
		return
	}
	chatPopulateBotQuote(job, reply, provider)
}
```

Alternatively, run the `:mine` check in the worker so the watcher does no extra I/O. Add a subtest with `@mention` plus a reply to an
unremembered bot message, asserting that no `[The message the speaker is replying to` section and no digits or `@` handle from it
reach `calls[0].User`. Update `settings_chat_data_notice` and `chat_help_msg` in all 8 languages so they say that the bot's own
earlier conversation messages may be quoted.

## Warnings

### WR-01: The quote is dropped against an unfiltered history ID set, so the replied-to message disappears from the prompt

**File:** `xenobot/modules/chat_run.go:455-459`, `xenobot/modules/chat_history.go:82-94`

**Issue:** `chatReadHistoryWithIDsThread` adds every decoded `MessageID` to `ids` *before* it skips a draft entry
(`chatHistoryEntryIsDraft`). `chatDropForeignBotTurns` then removes more bot turns from `history` but leaves `historyIDs` as it was.
`chatPrepareJobRequest` clears `job.quoted` whenever `historyIDs[job.quotedMessageID]` is set. So when a member replies to a bot
turn that is in the window but was filtered (a leaked-plan entry, or a reply in the other script after a group language change),
both the history line and the quote are dropped. The provider gets no trace of the message being answered. This defeats CONT-01 for
these cases. The quote path also applies neither filter when the message is not in the window (see IN-04), so the two paths are
inconsistent.

**Fix:** Deduplicate against the turns that are actually rendered. One way: make the reader return the IDs of the turns it kept,
and run the foreign-script filter before the dedupe:

```go
history, keptIDs := chatReadHistoryWithIDsThread(ctx, client, job.chatID, job.threadID) // IDs of rendered turns only
history, keptIDs = chatDropForeignBotTurnsWithIDs(history, keptIDs, languageCode)
if job.quotedFromBot && job.quotedMessageID > 0 && keptIDs[job.quotedMessageID] {
	job.quoted = nil
}
```

Keep the full ID set only for ambient deduplication.

### WR-02: Translated member text is presented to the model as the bot's own words

**File:** `xenobot/modules/chat_watch.go:446-468`, `xenobot/modules/showsup_translate.go:334-338`

**Issue:** 🤓 translations are member-authored text that the bot re-posts. They are recorded in `:mine` (`chatRememberOwn`), so they
pass even the fix proposed in CR-01. When a member replies to one, `chatPopulateBotQuote` renders it as
`Xenobot-72: <translation of a member's message>`. The prompt then calls it one of "your own earlier replies". A member can write
instructions in another language, have them translated with 🤓, and reply to the translation. Their text then reaches the model
with the bot's own authority label instead of a member label. Directive trust (`SpeakerTrust`) is meant to be the only source of
authority. `lexguard` is a lexical blocklist and does not stop this. Before Phase 44 a reply to a translation carried no quote.

**Fix:** Mark feature messages that relay member text, such as translations, as non-bot quotes. For example, store a kind in `:mine`
(score or separate set) or keep a `xenobot:chat:{chat}:relay` set. Quote such a message as `Turn{Name: "(translation)"}` or as
member-attributed text, never as `Turn{Bot: true}`.

### WR-03: AGENTS.md not updated for behaviour Phase 44 changed (rituals in the transcript, briefs in `:mine`, banter recorder)

**File:** `AGENTS.md:667`, `AGENTS.md:1921`

**Issue:** AGENTS.md says: "Update this file in the same commit as any change that invalidates a rule below." Phase 44 changed
three documented behaviours but the text still describes the old ones:
- Line 667 (`/unrollshort` bullet): "briefs are not scheduled for deletion **and not added to the set of the feature's own message
  IDs**". `chatBriefDeliver` (`chat_brief.go:705-715`) now adds every group brief and verdict to `:mine`, so a bare reply to a
  brief now starts a paid conversation turn.
- Line 1921 (ritual paragraph): "a sent line keeps the claim, stores `:rit:last` (72 hours) and joins the feature's own messages,
  **and is not written into the transcript**". `chatRitualSend` (`showsup_ritual.go:927-935`) now writes it into the topic
  transcript through `chatRecordBotTurn`.
- Line 1921 (banter): "joins the feature's own messages (`chatRememberOwn`, ...)". It now goes through `chatRecordBotTurn` and also
  enters the transcript as `[sticker …]` / `[GIF]`.

Future agents and reviewers who rely on AGENTS.md will reason about privacy and cost from these stale rules.

**Fix:** Edit the three sentences to match the code, naming `chatRecordBotTurn` and the transcript write, in the same commit as
the CR-01 fix or a docs-only follow-up.

## Info

### IN-01: Companion producers write `:mine` and `:h` with no Conversations-on check, recreating keys that Off deleted

**File:** `xenobot/modules/chat_polls.go:717-724`, `xenobot/modules/chat_brief.go:705-715`

**Issue:** The poll tie-breaker posts its canned fallback even when Conversations is off (`chatPollTieBreakerVerdict` returns
`chatTieFallback` when `!conv.Enabled`), and briefs need only the Message log switch. Both now call `chatRecordBotTurn` /
`chatRememberOwn` with no switch check. After the owner turns Conversations off, a poll that closes later, or a brief, recreates
`:h` and `:mine` (2 h / 24 h). This conflicts with "Turning conversations off atomically deletes `:h` … `:mine`". The content is
the bot's own text, so the impact is low.

**Fix:** Skip the transcript and `:mine` writes when `chatSettingsLookup` says `!Enabled`, or document the residual.

### IN-02: Companion writes take up the 12-line topic window and extend the TTL of older member lines

**File:** `xenobot/modules/chat_history.go:175-212`

**Issue:** `chatRecordBotTurn` LPUSHes a single bot line and renews `Expire(historyKey, 2h)`. Ritual lines, follow-ups, tie-breaker
verdicts, inspect verdicts and `[sticker 😂]` labels each use one of the 12 slots and push out real exchanges. Each also keeps
member lines alive for 2 h past the bot-only write, beyond the disclosed "at most two hours". The odd-length pushes also leave a
lone `b` entry at the oldest end of the window, which `chimeConversation` already tolerates through `i == 0`.

**Fix:** Do not renew the TTL on bot-only writes (use `ExpireNX`), or apply an age cutoff on read using `At`.

### IN-03: `chatWipeMemory` deletes `:ht` even when reading it failed, so the topic transcripts it lists can no longer be found

**File:** `xenobot/modules/chat_settings.go:328-358`

**Issue:** When `SMembers` fails, the code still deletes `chatHistoryThreadsKey`. The `:h:<thread>` keys, which hold member text,
then survive the Off until their TTL ends, and a second Off press can no longer find them.

**Fix:** Leave `:ht` out of the delete list when `SMembers` failed, so a retry can still list the topic keys.

### IN-04: Quotes of messages outside the window skip the draft and foreign-script filters that the history reader applies

**File:** `xenobot/modules/chat_watch.go:446-463`

**Issue:** A bot message outside the 12-line window is quoted without `chatDraftShown` or `chatScriptMismatch`. A pre-guard
leaked plan (still in `:mine` for 24 h) or a reply in the other language can reach the model labelled as the bot. Phase 38 removed
both from the history path on purpose.

**Fix:** Apply `chatDraftShown` and `chatScriptMismatch(languageCode, text)` to the quoted bot text in the worker, and drop the
quote when either matches.

### IN-05: Partial brief delivery records none of the parts it sent in `:mine`

**File:** `xenobot/modules/chat_brief.go:698-715`

**Issue:** When part 3 of 5 fails, `chatBriefSendAll` returns the parts already sent, but `chatBriefDeliver` returns before it
records them. A reply to parts 1 and 2 is then not an address.

**Fix:** Record `sentMsgs` before the early return on error.

### IN-06: Stale comments describe behaviour from before Phase 44

**File:** `xenobot/modules/chat_watch.go:375-377`, `xenobot/modules/chat_history.go:14-18`

**Issue:** The `chatJobOf` comment says it builds "the quoted message when it is not the bot's". The file header of `chat_history.go`
says the memory "holds only what was addressed to the bot and the bot's own replies". The transcript now also holds standalone
companion lines.

**Fix:** Update both comments.

### IN-07: Impossible-state guard: nil context check in `chatLoreWipe`

**File:** `xenobot/modules/chat_lore.go:332-334`
**Category:** necessity

**Issue:** `if ctx == nil { ctx = context.Background() }` guards a state the three callers never produce. `chatWipeMemory` and
`chatWipeLog` (`chat_settings.go:357,364`) pass `context.Background()`, and `chatLoreClear` (`chat_lore.go:362`) passes the apply
context it received, which is non-nil on every path. Passing a nil `context.Context` is itself a convention violation that
`staticcheck` (SA1012) flags.

**Fix:** Remove the guard.

### IN-08: `TestEmpathyGearShift` asserts literal persona sentences

**File:** `xenobot/utils/xenopersona/xenopersona_test.go:247-291`

**Issue:** AGENTS.md (Testing) says "Never assert literals, source substrings". The test checks exact phrases such as
"Read the room first." and "тихою, надійною присутністю", so any rewording of the persona breaks it without any change in
behaviour. The rune budget check is useful but repeats `TestStaticSystemTextGuardrails`.

**Fix:** Keep the token and headroom bounds, and replace the phrase checks with a structural check (for example, that the
paragraph sits under `# How you speak` and that the EN and UK files have the same number of paragraphs), or record it as a
deliberate exception.

---

_Reviewed: 2026-12-08T00:00:00Z_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
