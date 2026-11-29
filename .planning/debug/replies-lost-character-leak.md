---
status: investigating
trigger: "Xenobot-72 conversation replies lost the bot's normal character after the latest updates (Phase 36 member memories, Phase 37 tone/character card/group voice matching/chime-ins, v3.3.0 media recognition). It now answers in ~20-character flat deadpan lines instead of its facility-AI persona, and still posts its planning text before the answer (user: 'It seems to have lost its normal character. Use GSD to properly fix this, dig in the latest updates and do whatever you need')."
created: 2026-11-29T15:05:00Z
updated: 2026-11-29T15:05:00Z
---

## Current Focus
<!-- OVERWRITE on each update - always reflects NOW -->

hypothesis: none yet. Suspects only (not conclusions): chatprompt.StyleLine / ToneLine / CardBlock in the Dynamic system block (xenobot/utils/chatprompt/chime.go, chatprompt.go), their position after the long static persona, the media notes (FrameNote) on sticker/photo replies, the memory section, ambient context, and the model's visible planning (see Evidence).
test: read the exact request the conversation lane sends (chatBuildRequest in xenobot/modules/chat_prompt.go) for a group with voice matching + a tone on, a sticker reply and a text reply, and compare what each part tells the model about length and voice.
expecting: a root cause that explains BOTH symptoms (flat ~20-character replies in the group's casing, and a visible plan that quotes the length/casing/tone it was given).
next_action: gather initial evidence: read xenobot/utils/xenopersona/persona.md, xenobot/utils/chatprompt/{chatprompt,chime,ambient}.go and xenobot/modules/{chat_prompt,chat_run,chat_style}.go, then build the request for the scenarios above in a scratch Go test and print Static/Dynamic/User.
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

## Evidence
<!-- APPEND only - facts discovered during investigation -->

- timestamp: 2026-11-29T15:05:00Z
  checked: first leak fix (PR #46) and why the first screenshot leaked
  found: chatStripReasoning needed 2 planning cues from a closed English phrase list; none matched. A draft with no "Final:" marker was dropped whole. In the sticker leak the model wrote its own "Final:" marker, but with fewer than 2 cues the whole text, plan and marker included, was sent.
  implication: the leak filter is a symptom guard; the question for this session is why the model plans in visible text and why the answer is ~20 characters.

## Resolution
<!-- OVERWRITE as understanding evolves -->

root_cause:
fix:
verification:
oracle_type:
files_changed: []
