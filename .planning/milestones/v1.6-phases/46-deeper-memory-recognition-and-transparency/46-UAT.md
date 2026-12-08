---
status: testing
phase: 46-deeper-memory-recognition-and-transparency
source:
  - 46-VERIFICATION.md
started: 2026-12-08T17:55:00Z
updated: 2026-12-08T17:55:00Z
audit_acknowledged:
  milestone: v1.6
  at: 2026-12-08
  gap_snapshot: "testing::scenarios=3"
---

## Current Test

number: 1
name: The /memories inspector in a real Telegram client (MEM-02)
expected: |
  The group gets only the fixed sent-to-PM text (or the Open in private URL button) with no note and no count.
  The private chat shows the group's notes with 4-per-row delete buttons. A delete tap removes exactly that note.
  Clear all needs two taps and then shows the cleared notice. The deep link from the group button opens the
  same group's inspector.
awaiting: user response

## Tests

### 1. The /memories inspector in a real Telegram client (MEM-02)
how: In a real Telegram group with Conversations and Memories on, run /memories as a member who has stored notes, once after starting the bot in private and once as a member who never started it.
expected: The group gets only the fixed sent-to-PM text (or the Open in private URL button) with no note and no count; the private chat shows the group's notes with 4-per-row delete buttons; a delete tap removes exactly that note; Clear all needs two taps and then shows the cleared notice; the deep link from the group button opens the same group's inspector.
why_human: Telegram client rendering, deep-link start flow and real callback delivery cannot be exercised here; tests drive a fake BotClient.
result: [pending]

### 2. Room-life capture keeps only safe facts with a live model (MEM-03)
how: With the owner's three switches (Conversations, Message log, Memories) and the admins' Remembers (rm) switch on, let a quiet member post a few substantive unaddressed messages, some containing a link, a phone number, or a health or politics statement, then run /memories as that member.
expected: Only stable, non-sensitive self-volunteered facts are kept; nothing with a link, handle, long digit run, or a sensitive category appears; no capture happens for messages that blacklist, locks, antiflood or AI spam removed.
why_human: Note quality and the model's adherence to the code-owned instruction depend on the live provider; the code-side filters are tested, the model's judgement is not.
result: [pending]

### 3. A chime-in uses what it knows without reciting it (MEM-01)
how: In a group with chime-ins on and Memories on, let a member with stored notes trigger a chime-in.
expected: The chime-in line may reflect what is known about the member but never recites the notes or says it keeps notes.
why_human: Whether the provider obeys the untrusted "never mention" framing is live model behaviour.
result: [pending]

## Summary

total: 3
passed: 0
issues: 0
pending: 3
skipped: 0
blocked: 0

## Gaps

[none yet]
