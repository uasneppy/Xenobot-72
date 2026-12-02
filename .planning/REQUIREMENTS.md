# Requirements: Xenobot-72

**Defined:** 2026-12-01
**Core Value:** My trusted staff can protect every one of my communities from one place. We act on a bad actor across all groups at once, and the bot never lets anyone act in a group where they aren't an admin.

## v1.4 Requirements (A Real Member)

Milestone goal: the bot feels like a real member of a group. Phases 36 and 37 were built outside GSD and are recorded as already satisfied so numbering matches `AGENTS.md`. Phase 38 is designed and owner-approved (`docs/superpowers/specs/2026-11-29-phase-38-remembers-design.md`, plan source `docs/superpowers/plans/2026-11-29-phase-38-remembers.md`); its requirements below are the testable form of that design and the design wins on any detail. Phases 39 and 40 are intent only: their requirements are refined by their own research and design before any plan.

### Member memory notes (Phase 36, shipped outside GSD)

- [x] **MEMO-01**: With the owner's Memories switch on, the conversation lane keeps up to 12 short notes per member per group, reads them only for that member's next conversation turn, and deletes them on `/forgetme` or when the owner turns the switch off.

### Speaks up (Phase 37, shipped outside GSD)

- [x] **SPEAK-01**: A group's admins can let the bot add one unprompted, budgeted line to a conversation it was not addressed in (chime-ins), off by default, silent when the model chooses silence.
- [x] **SPEAK-02**: A group can set a tone and a short admin character card that reach every conversation reply and chime-in as untrusted, framed text.
- [x] **SPEAK-03**: A group can switch on voice matching so the bot follows the group's own writing style, without overriding the persona (persona-safe length lean for replies since v3.4.1).

### Group lore (Phase 38)

- [x] **LORE-01**: An admin can turn per-group lore on once the owner's Conversations and Message log are on; lore is written from the group's message log by a rare, budgeted lane (never per message) and does nothing without Redis.
- [x] **LORE-02**: Lore keeps only group-level, public items (running jokes, nicknames the group itself uses, shared events and plans, group decisions) and never a member's private fact, a name, a link, a handle, an ID or an instruction for the bot.
- [x] **LORE-03**: Lore reaches conversation replies and chime-ins as untrusted background in the user text that the model may use once and never announces; with lore off or empty every request is byte-identical to today's.
- [x] **LORE-04**: A group's admins can read the lore items (read-only) and clear the lore from the private Settings, and a clear is never undone by a lore run that was already in flight.

### Dated follow-ups (Phase 38)

- [x] **FUP-01**: With follow-ups on and the owner's Memories switch on, a dated plan of the member's own, stated in a message addressed to the bot (an exam, a trip, an event, a launch or deadline), is stored durably, bounded per member and per group, one per member per day, and never for health, money, law, relationships, family, politics, religion, a job search or another person.
- [x] **FUP-02**: The bot asks once how it went: the day after the event, in the group's waking hours in its own time zone, as a reply to the message that created it, never with an @-mention, and never after the member left, typed `/forgetme`, or a switch was turned off.
- [x] **FUP-03**: Follow-ups survive restarts and a second replica (conditional claims, stale-claim release), join `StopChat` with no new drain, and a failed provider call, a send of unknown outcome or a cancelled shutdown never causes a second question or a canned error line.

### Retention and member control (Phase 38)

- [x] **RET-01**: A member's notes and open follow-ups in a group are deleted when the bot sees them leave, and notes expire after 180 idle days.
- [x] **RET-02**: `/forgetme` also deletes the sender's open follow-ups and says so; the owner turning off Memories or Conversations deletes follow-ups, turning off the Message log or Conversations deletes lore, and an admin turning lore or follow-ups off deletes their data.

### Settings and safety (Phase 38)

- [x] **SET-01**: A private Settings sub-page `pm` (from the Personality page) holds the Lore and Follow-ups switches, the Clear lore card, counts and the read-only lore list, behind the existing Owner and admin rights, `PrivateOnly`, hidden in a Staff Group, and fits 8 locales within the callback and row limits.
- [x] **SAFE-01**: Logs carry chat and user IDs, error classes and counts only; the new tables (`chat_group_lore`, `chat_followups`) are never exported, imported or copied by Copy Settings, a presence `/reset` deletes them and an import that writes a Remembers switch off, or turns it on from off, deletes or empties that switch's data, exactly as turning the switch off on the Settings page does; there is no new handler group, shutdown drain or command; every new setting is off by default.

### Shows up (Phase 39, intent; refined by its own research and design)

- [ ] **SHOW-01**: Members can use chosen reactions as commands on a message (🤓 translate, 🫡 remind me, 🏆 highlight: Telegram's reaction list has no 🌐, 🔔 or 📌, see the Phase 39 design), opt-in per group and with the same consent and cost guards as the other presence features.
- [ ] **SHOW-02**: The bot can send stickers and GIFs itself, rarely and in character, within strict budgets.
- [ ] **SHOW-03**: The bot can keep timezone rituals in a group's own zone (for example a morning and night line), opt-in and quiet by default.

### Bigger bets (Phase 40, intent; refined by its own research and design)

- [ ] **BIG-01**: The bot can answer with a voice reply (text-to-speech) where a configured provider supports it, opt-in and budgeted.
- [ ] **BIG-02**: Members can play small games with the bot in a group, opt-in, bounded in cost and in noise.
- [ ] **BIG-03**: The bot can greet a new member with an AI-written welcome that respects captcha, member requirements, Greet once and the lockdown guard.

## Future Requirements

Deferred, tracked, not in this milestone.

- A member-facing `/remember` command and a "what do you know about me" view (candidates after Phase 40).
- Cross-group memory of any kind (never planned: every note and lore item is private to its group).

## Out of Scope

| Feature | Reason |
|---------|--------|
| Memory across groups, in private chats, channels or Staff Groups | A note or lore item belongs to the one group it was learned in; the Staff Group never carries member-facing behavior. |
| Lore or follow-ups made from messages not addressed to the bot (follow-ups) | A follow-up is only ever made from a message the member sent to the bot; lore reads only the log the owner switched on and disclosed. |
| @-mentions of members by the bot | A reply to the creating message notifies its author without a ping. |
| Follow-ups about sensitive areas (health, money, law, relationships, family, grief, politics, religion, a job search) | Real members do not raise these unprompted; a wrong guess is worse than silence. |
| New shutdown drains, handler groups or commands for Phase 38 | Everything joins `StopChat`; the 70 s worst case and `stop_grace_period: 75s` stay unchanged. |
| Executing any phase before its design is owner-approved | Owner rule for this milestone. |

## Traceability

Which phases cover which requirements. Updated during roadmap creation.

| Requirement | Phase | Status |
|-------------|-------|--------|
| MEMO-01 | Phase 36 | Complete |
| SPEAK-01 | Phase 37 | Complete |
| SPEAK-02 | Phase 37 | Complete |
| SPEAK-03 | Phase 37 | Complete |
| LORE-01 | Phase 38 | Complete |
| LORE-02 | Phase 38 | Complete |
| LORE-03 | Phase 38 | Complete |
| LORE-04 | Phase 38 | Complete |
| FUP-01 | Phase 38 | Complete |
| FUP-02 | Phase 38 | Complete |
| FUP-03 | Phase 38 | Complete |
| RET-01 | Phase 38 | Complete |
| RET-02 | Phase 38 | Complete |
| SET-01 | Phase 38 | Complete |
| SAFE-01 | Phase 38 | Complete |
| SHOW-01 | Phase 39 | Pending |
| SHOW-02 | Phase 39 | Pending |
| SHOW-03 | Phase 39 | Pending |
| BIG-01 | Phase 40 | Pending |
| BIG-02 | Phase 40 | Pending |
| BIG-03 | Phase 40 | Pending |

**Coverage:**
- v1.4 requirements: 21 total (4 already satisfied, 17 pending)
- Mapped to phases: 21
- Unmapped: 0 ✓

---
*Requirements defined: 2026-12-01*
*Last updated: 2026-12-01 after starting milestone v1.4*
