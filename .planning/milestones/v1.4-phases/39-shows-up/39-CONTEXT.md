# Phase 39: Shows Up - Context

**Gathered:** 2026-12-02
**Status:** Ready for planning
**Source:** PRD Express Path (`docs/superpowers/specs/2026-12-02-phase-39-shows-up-design.md`). The owner ordered this phase to be completed autonomously, so the design stands as approved; it wins on any detail, and its "Review notes (adversarial pass)" and its decisions P39-01 to P39-25 are binding.

<domain>
## Phase Boundary

The bot shows up in a group's own ways, not only in words, behind the same owner and admin consent and cost guards as the other presence features, all off by default:

- Reactions as commands (SHOW-01): a member's reaction on a message makes the bot act: translate (the nerd face), remind (the saluting face), highlight (the trophy). Telegram's reaction list has no globe, bell or pin, which the roadmap first named; the emoji above replace them.
- Stickers and GIFs the bot sends itself (SHOW-02): admin-registered media, sent as banter when a member answers the bot with a bare sticker or GIF, within strict budgets.
- Timezone rituals (SHOW-03): a morning and a night line in the group's own zone, quiet and opt-in.

Requirements: `SHOW-01`, `SHOW-02`, `SHOW-03` (the design refines them with acceptance statements).

Out of this phase: Phase 40, the v3.6.0 version bump (separate bump-only change), any new command or handler group (the design adds none), `xenobot/modules/copy_settings.go`, the existing `/tr` command (its raw-text log line is reported, not fixed here).

</domain>

<decisions>
## Implementation Decisions

All decisions are in the design document, section "Decisions" (P39-01 to P39-25), the "Data model" (migration `migrations/20261206120000_add_shows_up.sql`, tables `chat_reminders` and `chat_presence_media`, six booleans and a partial index on `chat_presence`), the "Requirements" refinement, the "Failure modes" table and the "Task breakdown" of 19 tasks (rituals are tasks 15 and 16 and can be cut to a follow-up phase). Plans copy the design's values exactly (budgets, windows, key names, callback codes `pa pd pe pn pz`, control keys, locale key names) and expand each task into executor-ready detail.

Lessons carried from the Phase 38 review (`.planning/phases/38-remembers/38-REVIEW.md`): a delivered line is never sent twice (take the row before the send), a deleted source never sends, a forgotten or departed member is never served (forget marker), every gate fails closed, `Touch`-style refreshes never revive expired data, reset and import keep switches and data in step, and a settings page text is measured in every stored state in all 8 languages.

</decisions>
