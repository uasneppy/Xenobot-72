---
status: resolved
trigger: "Xenobot-72 conversation replies lost the bot's normal character after the latest updates (Phase 36 member memories, Phase 37 tone/character card/group voice matching/chime-ins, v3.3.0 media recognition). It now answers in ~20-character flat deadpan lines instead of its facility-AI persona, and still posts its planning text before the answer (user: 'It seems to have lost its normal character. Use GSD to properly fix this, dig in the latest updates and do whatever you need')."
created: 2026-11-29T15:05:00Z
updated: 2026-11-29T15:40:00Z
---

## Current Focus
<!-- OVERWRITE on each update - always reflects NOW -->

hypothesis: TWO independent causes, not one. (A) Character loss = the Phase 37 group style line ("Group style: very short messages (about 20 characters), mostly sentence case, rarely ends with a full stop. Match this length and casing; keep your own voice and facts.") that voice matching adds to the LAST system text of every conversation reply (P37-05). (B) Visible plan = a conversation request that gives the model no reasoning channel plus a closed English phrase list as the only guard; this predates Phase 37 and was merely hidden by the Nov 27 filter until Phase 37's new vocabulary slipped past it. A third, code-proven amplifier: the transcript stores the sent text, so flat lines and leaked plans become the bot's own earlier turns.
test: done (see Evidence). Scratch tests were run and deleted; git tree is clean.
expecting: n/a
next_action: none for this session (goal find_root_cause_only). Hand the fix list under Resolution to the owner; the P37-05 scope question needs an owner decision.
bug_class: null
reasoning_checkpoint: null
tdd_checkpoint: null

## Session Loop

goal: find_root_cause_only
tdd_mode: false
tdd_phase: none
resume_count: 0
awaiting: none
question: none
last_next_action: none

## Symptoms
<!-- Written during gathering, then immutable -->

expected: The bot answers as Xenobot-72, the deadpan facility announcer of xenobot/utils/xenopersona/persona.md: short declarative sentences with an official frame and a blunt verdict ("Notice. Your request has been reviewed. It is a bad idea."), dry roasts, one to four sentences, its own opinions. A reply shows only the final message, never a plan.
actual: Real group "Пухнастий Культ" (Ukrainian, 96 members), Anthropic provider, a group with voice matching and a tone apparently on. Replies are tiny flat lines with no persona: "Ця мордочка каже, що я перегнув" (a reply to a sticker), "Посвідчення котячого статусу не перевіряю. Фото схоже на правду". And the visible text carries the model's plan, verbatim from the screenshots:
  (1) to a text question: "Huntress asks if Ray really is a cat. Reply in Ukrainian, short, playful, deadpan. Ray posted a cat photo claim; no need to verify. Keep to about 20 characters, sentence case, no full stop." then the answer.
  (2) to a sticker (Наліпка): "Sticker is a brown fox with a suspicious squint, so the message is ChocoChip reacting to my roast. Reply in Ukrainian, short, sentence case, no full stop, about 20 characters.\n\nUkrainian reply: "Ви кажете, що ви кіт? Не вірю." Too long. Try: "Ця мордочка каже «я не винен»"\n\nFinal:\n\nЦя мордочка каже, що я перегнув".
  (3) to a sticker: "Sticker shows a brown fox-like character happily biting a chocolate bar, with hearts. The message is ChocoChip sending a sticker after my roast.\n\nЦя мордочка каже, що я перегнув".
  (4) to a text reply: "Huntress says ChocoChip makes that face after doing something wrong. The message is in Ukrainian and in a group with rough language and some Russian-influenced text. I reply in Ukrainian, short, sentence case, no full stop, about 20 characters, playful and deadpan.\n\nUkrainian reply: "Схоже на визнання провини"".
errors: none (no exception, no log line); the provider answers normally.
reproduction: In a group with Conversations on, Anthropic, and (inferred from the plan text) Speaking up > Voice matching on and a tone set, mention the bot or reply to it with a text or send a sticker/photo as the addressed message. The deployed build is whatever the owner runs (v3.3.0 or v3.4.0 with Phase 36/37); branch claude/determined-feynman-rxux1m (PR #46) adds a reply channel and a wider leak filter and is NOT deployed.
started: "now": after the latest updates. The plan texts quote "about 20 characters", "sentence case", "no full stop" which is the Phase 37 group style line ("Group style: very short messages (about 20 characters), mostly sentence case, rarely ends with a full stop. Match this length and casing; keep your own voice and facts.").

## Eliminated
<!-- APPEND only - prevents re-investigating after /clear -->

- hypothesis: Phase 36 member memories cause the character loss or the plan.
  evidence: no trace in any of the four samples (the facts they cite, "Ray posted a cat photo claim", are about someone other than the speaker, so they come from the transcript, the ambient chatter or the quoted message, not from the speaker's notes). Memories are off by default and `UserWithMemory(nil, x) == x` (run). Not eliminated as "cannot happen", eliminated as "not implied by the screenshots".
- hypothesis: media notes (FrameNote/AudioNote) cause the character loss.
  evidence: samples (1) and (4) are text-only turns with the same plan shape and the same flat answer; a FrameNote exists only for an animated sticker, GIF, video or round video. Media turns change the SHAPE of the leak (a picture description first), not its cause.
- hypothesis: persona.md or archive.md changed and weakened the character.
  evidence: persona last touched 2026-11-26 16:20 (dba4859). The leak fixture committed 2026-11-27 (f7938fa) already ends in a full-persona answer under that persona ("Зафіксовано. Смішний результат пов'язаний із формулюванням запиту. Наступного разу формулюйте точніше."): three full-stopped announcer sentences.
- hypothesis: the code truncates replies to ~20 characters.
  evidence: the only caps in the conversation path are chatMaxOutputTokens 2000 (request) and chatReplyMaxRunes 1200 (chatFilterReply). Nothing shortens a reply. The 20 characters are the model's choice under the prompt.
- hypothesis: the chime-in lane produced these lines.
  evidence: chime-ins post one JSON-parsed line with no plan (ParseChimeJSON); the screenshots show replies to mentions, replies and stickers addressed to the bot, which is the conversation lane (chatProcessJob).

## Evidence
<!-- APPEND only - facts discovered during investigation -->

- timestamp: 2026-11-29T15:05:00Z
  checked: first leak fix (PR #46) and why the first screenshot leaked
  found: chatStripReasoning needed 2 planning cues from a closed English phrase list; none matched. A draft with no "Final:" marker was dropped whole. In the sticker leak the model wrote its own "Final:" marker, but with fewer than 2 cues the whole text, plan and marker included, was sent.
  implication: the leak filter is a symptom guard; the question for this session is why the model plans in visible text and why the answer is ~20 characters.

- timestamp: 2026-11-29T15:20:00Z
  checked: what the request tells the model (scratch test in xenobot/utils/chatprompt, RUN, then deleted). StyleLine/Dynamic/UserWithMedia printed.
  found: |
    StyleLine(Entries 120, median 15..24 runes, LowerShare <= 0.3, PunctShare < 0.3, EmojiShare < 0.15) prints exactly
    "Group style: very short messages (about 20 characters), mostly sentence case, rarely ends with a full stop. Match this length and casing; keep your own voice and facts."
    The screenshots' "about 20 characters", "sentence case", "no full stop" are this line, with "rarely ends with" hardened by the model into "no". Median 10..14 prints "about 10 characters" (integer rounding of (n+5)/10*10); median < 30 is "very short messages". A median of 35 with mixed casing prints "short messages (about 40 characters)" and no casing or full stop clause.
    Dynamic with voice matching on = the four group lines (title, language, date, bot username) + [Tone line if tone != 0] + the style line, and it is the SECOND system block, after the 47,441-rune (6k to 12k token by the content tests) static persona + archive. With everything off it is exactly the four lines (TestDynamicUnchangedWithoutVoice passes, run).
    The addressed turn for a captionless sticker is only "[The message to answer]\nChocoChip: [sticker 🦊]" (plus a FrameNote only for an ANIMATED sticker; a static sticker gets no note) with the image attached after it. Nothing in the user text tells the model what to do with the picture.
  implication: the style line is code-proven to be sent and to be the last, most specific, numeric instruction before the user turn. Persona signature lines are 54..59 characters ("Notice. Your request has been reviewed. It is a bad idea.") and end in full stops; the persona one-liners ("Request denied.", 15) are legal but the line tells the model to drop exactly the full stops the persona's declarative format uses.

- timestamp: 2026-11-29T15:25:00Z
  checked: git history of the two symptoms
  found: |
    f7938fa (2026-11-27 19:40 +0200, BEFORE Phase 37) "strip leaked model reasoning from replies": its fixture is a real leak, "Ukrainian reply, short, in character. ... Something like: ... Maybe add a dry line. Keep it brief. Avoid gendered forms for the user. Use «ви». Final: <three persona sentences>".
    Voice matching reached conversation replies in b00b59a (2026-11-28 22:53 UTC). v3.3.0 was tagged 2026-11-28 22:04 UTC (git log says 2026-11-29 00:04 +0200), so v3.3.0 does NOT contain voice matching, tone or the card; v3.4.0 (35fb5bf) does. The leak filter (f7938fa) IS in v3.3.0.
  implication: (a) the visible plan is OLDER than Phase 37 and independent of it; the bot planned visibly on Nov 27 against persona rules (language, short, in character, no gendered forms, "ви"), and the final answer was a full persona reply. (b) The character loss starts with the deploy that contains Phase 37 (v3.4.0), which matches the owner's "after the latest updates" and the plan text quoting the style line. (c) The Nov 27 filter hid plans with its vocabulary; Phase 37 gave the model a different checklist, so the plans stopped matching the cue list and became visible.

- timestamp: 2026-11-29T15:30:00Z
  checked: the four verbatim samples through both filter builds (scratch test in xenobot/modules, RUN, then deleted). origin/main's regexes were copied byte for byte from `git show origin/main:xenobot/modules/chat_leak.go`; the branch path is ExtractReply -> StripReplyTags -> chatFilterReply.
  found: |
    origin/main (deployed): old-cue hits are 0 on ALL FOUR samples, so chatStripReasoning returns each unchanged and all four go to the group whole (plan + answer, with the model's own "Final:" line in (2)). Code-proven.
    branch, tag-less text (what happens if the model ignores <reply>):
      (1) answer after a blank line: "Схоже на визнання провини" (correct). Answer after a single \n, or after a space: "" -> chatProcessJob answers with the malfunction line chat_reply_malfunction (the whole answer is lost).
      (2) with "Final:": "Ця мордочка каже, що я перегнув" (correct).
      (3) "Sticker shows ... The message is ChocoChip sending a sticker after my roast.\n\nЦя мордочка ..." has 0 cues even on the new list, so the whole thing is sent. The picture-description shape is not caught.
      (4) sends `Ukrainian reply: "Схоже на визнання провини` : no Final marker, chatAnswerAfterDraft keeps the label and trims only the quote characters.
    branch, tagged: plan then <reply>x</reply> -> x; unclosed <reply>x -> x; plan INSIDE the tags passes through as written; <reply>x</reply> alone -> x.
  implication: PR #46 fixes the plan only as far as the model obeys the tags (not verifiable offline) and its fallback filter still leaks shapes (3) and (4) and drops (1) on a single newline. PR #46 does not touch chime.go, chat_style.go or chat_prompt.go (git diff origin/main --stat), so it does NOT address the character loss at all.

- timestamp: 2026-11-29T15:34:00Z
  checked: whether the transcript feeds the problem back in (chat_history.go, chat_run.go:351-375, chat_settings.go applyChatEnabled)
  found: |
    chatProcessJob stores `text := chatFilterReply(answer.Text)` (the filtered, SENT text) through chatRecordExchange, collapsed to one line by chatprompt.Clean and cut at chatHistoryTextRunes 600. On origin/main that text is the full plan + answer. Every later request prints it as "Xenobot-72: <plan ... answer>" in [Recent conversation, oldest first] (run: "Xenobot-72: Sticker shows a brown fox-like character happily biting a chocolate bar, with hearts. The message is ChocoChip sending a sticker after my roast. Ця мордочка каже, що я перегнув"). The transcript is the newest 12 lines (6 exchanges), and chatHistoryTTL 2 h is renewed by every exchange, so in an active group it never expires by time.
    The style statistics never include the bot's own lines (chatLogWatch skips bots), so the loop is not through the style line.
    applyChatEnabled(false) wipes the transcript (`h`) and the `mine` set, AND deletes every member's notes of the chat (chatNotesDeleteChat).
  implication: after the first flat reply or leaked plan the model is shown its own earlier flat/plan turns as the bot's voice: a few-shot of the failure that outlives turning voice matching off until six newer exchanges push it out or Conversations is switched off and on.

- timestamp: 2026-11-29T15:37:00Z
  checked: what the provider is asked to do (xenobot/utils/claude/converse.go, parseConverseReply; chat_prompt.go chatMaxOutputTokens)
  found: |
    The Anthropic body has no `thinking` field, `output_config.effort` is "low", max_tokens 2000, no tools, no prefill. parseConverseReply joins ONLY content blocks of type "text" (thinking blocks are skipped), so what leaked was emitted as visible text blocks. Whether claude-haiku-5-5 reasons privately under these settings is not knowable from the repo.
  implication: the plan was written into the answer channel. The mechanism (a model with no, or too little, private reasoning drafting in the answer) is model behaviour; the repo's own comment in chatprompt/reply.go says the same. What the code controls is how much there is to draft: persona rules (language, ви, gender, short) plus, since Phase 37, three mechanical constraints (length, casing, full stop) that invite count-and-revise, which sample (2) shows literally ("Too long. Try:").

## Resolution
<!-- OVERWRITE as understanding evolves -->

root_cause: |
  SYMPTOM 1, the character loss (flat ~20 character lines). CODE-PROVEN that the instruction is sent; MODEL BEHAVIOUR that the model obeys it over the persona.
  Phase 37 voice matching (b00b59a, P37-05 "applies to conversation replies as well as chime-ins") appends one computed line to the Dynamic system block of every conversation reply (chat_prompt.go:278-284 -> chatVoiceOf -> chat_style.go chatStyleLine -> chatprompt.StyleLine). The line is built from the MEDIAN length, the lowercase share and the full-stop share of the group's logged messages, which in a chatty Ukrainian group is about 20 characters, sentence case, rarely a full stop. It states a numeric target ("about 20 characters"), an imperative ("Match this length and casing") and a punctuation habit ("rarely ends with a full stop"), is the last text of the system prompt (after 6k to 12k tokens of persona and archive) and is the only quantitative instruction in the request. The persona's signature move (an official frame plus a blunt verdict, 54-59 characters, several full-stopped declarative sentences, gender-neutral or feminine, "ви") cannot be made at that length and punctuation, so the model keeps only the shape of the group's own chatter: short, casual, no full stop. The screenshots confirm the model read it as a hard rule (it paraphrased "rarely ends with a full stop" as "no full stop" and "Match this length" as "Keep to about 20 characters"), and the replies also drop persona details (a masculine "я перегнув" where persona.md requires feminine or gender-neutral wording). One screenshot reply ("Посвідчення котячого статусу не перевіряю. Фото схоже на правду", 60+ characters, two full stops) shows the pressure is probabilistic, not a truncation. Amplifier, code-proven: the sent text is stored in the transcript, so flat lines become the bot's own earlier turns.
  SYMPTOM 2, the visible plan. Two layers.
  (a) Origin, model behaviour, PRE-EXISTING (Nov 27 fixture f7938fa, before Phase 37): the conversation request gives the model no reasoning channel (no `thinking`, effort low, only "text" blocks are read) and a multi-constraint task, and the model drafts in the answer. The plan quotes whatever constraints are in the prompt: language, "short", "in character", "avoid gendered forms" on Nov 27; length, casing, full stop and the tone words since Phase 37. Cannot be verified offline; only the plan text is evidence.
  (b) Why the user now SEES it, code-proven: the only guard on origin/main is chatStripReasoning, which needs two hits of a closed English phrase list in the first 240 bytes and otherwise returns the text unchanged. Phase 37's checklist vocabulary and the new media shape (a picture description, "The message is ...") have zero hits on all four samples (run), so the whole plan is posted, and then stored in the transcript, which primes the next plan. Media turns add a describe-the-picture step because the addressed turn is only "[sticker 🦊]" plus an image and nothing says what to do with it; the plan then also carries the model's narration of the "[The message to answer]" label ("The message is ...").
  Both are consequences of one design fault: a code-owned style instruction written as a measurable target and delivered to a model that has to count and draft it in public, with a guard that is a closed phrase list.

fix: |
  APPLIED on branch claude/determined-feynman-rxux1m (PR #46), 2026-11-29, by the orchestrator after the diagnosis above.
  1. Character loss: chatprompt.ReplyStyleLine (xenobot/utils/chatprompt/chime.go) is the conversation reply's style line: a lean toward one or two short sentences for a group whose median message is under 30 characters, a little more room above 80, nothing in between, never characters, casing, punctuation or emoji, and a sentence saying the announcer voice, full sentences and rules come first. chatVoiceOf builds both lines from one statistics read (chatStyleStats, xenobot/modules/chat_style.go); chatBuildRequest passes ReplyStyle, the chime-in lane keeps StyleLine, whose tail now says the rules come first. P37-05 is revised in AGENTS.md. (Items 1 to 3 of the diagnosis.)
  2. Amplifier: chatHistoryEntryIsDraft (xenobot/modules/chat_history.go) leaves a bot turn that still holds a leaked plan out of both transcript readers, so an old leak is not shown to the model as its own earlier turn. Flat 20-character lines already stored roll out of the 12-line transcript after about six exchanges. (Item 4, reduced: the PR #46 reply channel already stores only the extracted reply.)
  3. Leak guard: chatDraftShown / chatAnswerAfterDraft (xenobot/modules/chat_leak.go) know the picture-description plan and "I reply in <language>" plans, recover the answer after a single line break, and drop a "Ukrainian reply:" style label. (Item 5, the whack-a-mole part; the structural defence is the reply channel of PR #46.)
  NOT done, on purpose: a retry or fail-closed rule for a tag-less answer (owner trade-off, item 5); a note for captionless stickers and photos (item 6, unproven that the model follows it); raising private reasoning or effort for Anthropic (item 7, depends on the model); the settings hint "Voice matching copies the length and casing of the group's messages" is still true for chime-ins and is not reworded in 8 languages.

verification: |
  RUN (code-proven): StyleLine/Dynamic/UserWithMedia output; the four samples through origin/main's regexes (0 cues each, all four posted whole) and through the branch path (predictions confirmed, including (3) leaking whole, (4) keeping the "Ukrainian reply:" label and (1) blank on a single newline or space); the transcript line origin/main stores; UserWithMemory(nil) unchanged; existing tests TestDynamicUnchangedWithoutVoice, TestStyleLine, TestToneLine, TestCardBlock, TestMemorySection (chatprompt) and TestChatBuildRequestVoice, TestChatStyleLine, TestChatStyleStats (modules) pass.
  AFTER THE FIX (run): TestReplyStyleLine, TestStyleLine, TestChatBuildRequestVoice (a conversation request carries no "characters", "casing", "lowercase", "full stop" or "sentence case"), TestChatHistoryLeavesOutLeakedDrafts and the new TestChatStripReasoning cases (the four verbatim screenshot shapes) failed first and pass; the chat, chime, presence, settings and shutdown families of xenobot/modules and all of xenobot/utils pass with -race; golangci-lint 0 issues.
  NOT verifiable offline (model behaviour): that claude-haiku-5-5 weighs the style line above the persona, that it reasons privately or not under effort low with no thinking field, whether it would obey <reply> tags, and how often the transcript priming matters.
  Group settings the screenshots imply: voice matching ON (certain: the style wording is verbatim, and chatVoiceOf only builds it when conversations, the Message log and voice matching are all on, and the thread has >= 40 logged text messages); tone, card, ambient context and memories are not proven (see the settings table in the report).
settings_implied: |
  Voice matching: ON, certain. The style wording is verbatim and chatVoiceOf only builds it when pres.VoiceMatch AND conversations enabled AND the owner's Message log are on AND the thread has >= 40 logged text messages (chatprompt.MinStyleEntries). Admin switch: Speaking up page (pr > ps) control vm. Default OFF; off = no style line.
  Tone: NOT proven. "playful" and "deadpan" both appear in persona.md ("deadpan, opinionated, and playfully judgmental"), so the plan's "playful, deadpan" does not show tone Playful. If set, Tone Playful adds "Tone for this group: lighter and more playful than usual, with a little more banter. Keep your identity as an AI facility manager and keep the rest of your rules." Default 0 (Deadpan) adds nothing (ToneLine(0) == "").
  Character card: no trace. Default blank adds nothing (CardBlock("") == "").
  Ambient room context: likely but unproven (sample (4) says the group has "rough language and some Russian-influenced text", which the four Dynamic lines do not contain; it may also come from the transcript, the quoted message or the speaker's own text). Needs conv.Enabled + Message log + pres.AmbientContext (page pr > pc, control ax). Default OFF; off = no "[Recent room chatter in this topic, oldest first]" section. On, it adds up to 16 members' short lines to the user text.
  Memories: no trace. Default OFF (page p, owner only); off = no notes, UserWithMemory(nil, x) == x.
  With all five off the request is exactly: 4 Dynamic lines (title, language, date, bot username) + transcript + the message + the closing sentence (+ ReplyNote on the PR #46 branch).
oracle_type: null
files_changed: [xenobot/utils/chatprompt/chime.go, xenobot/modules/chat_style.go, xenobot/modules/chat_prompt.go, xenobot/modules/chat_history.go, xenobot/modules/chat_leak.go, AGENTS.md]
