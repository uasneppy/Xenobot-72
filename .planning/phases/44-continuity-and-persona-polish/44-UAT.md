---
status: testing
phase: 44-continuity-and-persona-polish
source:
  - 44-VERIFICATION.md
started: 2026-12-08T15:20:00Z
updated: 2026-12-08T15:20:00Z
audit_acknowledged:
  milestone: v1.6
  at: 2026-12-08
  gap_snapshot: "testing::scenarios=1"
---

## Current Test

number: 1
name: Empathy gear-shift in a live reply (CONT-03)
expected: |
  The reply drops the roasts, sarcasm and jokes. It acknowledges what was said in a calm
  and plain way, and gives no lecture or unsolicited fix list. It stays in character and in
  the group's language.
awaiting: user response

## Tests

### 1. Empathy gear-shift in a live reply (CONT-03)
how: In an English group and in a Ukrainian group with Conversations on, address the bot with a clear distress message (for example, "my dad died this morning, I can't think").
expected: The reply drops the roasts, sarcasm and jokes. It acknowledges what was said in a calm and plain way, and gives no lecture or unsolicited fix list. It stays in character and in the group's language.
why_human: The directive is proven present in both static prompts and inside the token budget, but whether the provider's model actually shifts tone is model behaviour. No test calls a real provider (AGENTS.md Testing rule).
result: [pending]

## Summary

total: 1
passed: 0
issues: 0
pending: 1
skipped: 0
blocked: 0

## Gaps

[none yet]
