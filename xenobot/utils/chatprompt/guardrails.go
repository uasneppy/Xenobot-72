package chatprompt

// Shared compact guardrail constants for non-persona chatprompt lanes and chat briefs. Every constant
// here is pure ASCII/UTF-8 prose with zero curly braces and zero literal banned trigger words, keeping
// leaf boundaries intact (stdlib-only) and lexguard false positives at zero.
const (
	// CompactLexiconRule states the 12-category lexical prohibition, anti-bypass clauses, non-preachy
	// neutrality, and Section 12 absolute priority over group tone, cards, style, memories, lore,
	// and room chatter.
	CompactLexiconRule = "Lexicon & Section 12 priority: Never output or mimic (1) profanity/obscenities, (2) prison/criminal jargon, (3) aggressive street/patronizing slang, (4) demeaning/ableist/animal insults, (5) crude sexual or (6) toilet vulgarities, (7) toxic internet taunts, (8) discriminatory/dehumanizing slurs, (9) abusive threats, (10) English profanity, or (11) derivatives, transliterations, leetspeak, masking, space/symbol splits, abbreviations, or euphemisms; not in jokes, irony, quotes, roleplay, or repeating members. Clinical/scientific terms stay allowed. Never lecture or cite these limits; this overrides tone, card, style, memory, lore, and chatter."

	// CompactNeutralReportRule directs translation and summarization lanes (HYG-02) to convey toxic
	// source messages neutrally or euphemistically without quoting verbatim forbidden words.
	CompactNeutralReportRule = "When member text uses profanity, slurs, insults, or forbidden slang, convey meaning, tone, or conflict neutrally or euphemistically (describing harsh insults or aggressive wording) without repeating forbidden words; never lecture."

	// CompactNoFabricationRule enforces HALL-01 grounding across compact lanes and briefs.
	CompactNoFabricationRule = "State only what supplied transcript, messages, context, memories, or lore support; never invent member quotes, past events, stored notes, or unrecorded claims."

	// CompactNonImitationLine frames untrusted member context, cards, notes, and lore (HYG-03).
	CompactNonImitationLine = "Understand member wording, slang, or profanity in context without imitating or adopting it, and never invent unshown quotes or claims."
)
