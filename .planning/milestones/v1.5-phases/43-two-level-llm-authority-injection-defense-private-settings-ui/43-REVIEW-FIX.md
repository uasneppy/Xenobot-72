---
phase: 43-two-level-llm-authority-injection-defense-private-settings-ui
fixed_at: 2026-12-04
review_path: .planning/phases/43-two-level-llm-authority-injection-defense-private-settings-ui/43-REVIEW.md
iteration: 1
findings_in_scope: 12
fixed: 8
documented: 1
owner_decision: 0
left_as_is: 3
status: fixed_wr03_awaiting_acceptance
---

# Phase 43: Code Review Fix Report

## Fixed

| Finding | Fix | Test |
| --- | --- | --- |
| CR-01 a lookup error deleted a pending follow-up | `followupRun.checkMember` judges the member record it already read (`chatAudienceCheck`), no second lookup; an audience that cannot be judged makes the row wait | `TestFollowupWorkerDefers` (both cases failed before the fix) |
| WR-01 members could force unlimited live lookups | Where everyone may talk, trust is read in the worker after cooldown, breaker and budgets (`chatSpeakerTrusted`); each replica remembers for 20 s a non-administrator role and for 5 s a failed lookup (`chatRoleMemo`) | `TestChatAuthorityBoundsLookups` |
| WR-02 the lookup ignored the caller's context | `chatLiveMemberRole` takes the context (`lockdownLiveMemberContext`) | `TestChatAuthorityBoundsLookups` |
| WR-04 the admins' card or the title could forge the trust line | `defangAuthority` on the title and in `CardBlock`; the trust line says only it states authority | `TestDynamicDefangsForgedAuthority` |
| WR-05 the untrusted line contradicted the reply-language line | One-off language requests carved out; the page hint no longer mentions language (8 locales) | `TestDynamicDefangsForgedAuthority` |
| WR-06 parts of the authority tests proved nothing | One subtest per door, each with an owner-allowed control; owner trust under owner-only asserted | Mutation check: removing the chime, PM brief, remind, translate, toy or AI reaction gate, the owner's trust or the memory each fails a test |
| IN-01 comments said trust applies only where everyone may talk | Go comments and AGENTS.md say it applies at every level (the applied migration's comment is left unedited) | — |
| WR-07 Staff Groups lost the audience control they had | Owner decision of 2026-12-04: "restore them". A Staff Group gets the same Access & trust row and sub-page as any group, the trust choice included; the Staff Group read and its refusals are gone. This replaces D-04's hiding in Staff Groups | `TestSettingsChatAuthorityStaffGroup` (failed before the change) |

## Documented, needs the owner's acceptance

- **WR-03** A build before migration `20261207120000` reads audience 2 or 3 as everyone and can cache a row without the trust level. AGENTS.md now says: stop old replicas before new ones start; before a rollback run `UPDATE chat_conversations SET audience = 1 WHERE audience > 1;` and clear `xenobot:cache:chat_conv:*`.

## Left as is

- **IN-02** The group lore lane is not behind the audience gate (started by the message count, not by a member).
- **IN-03** A name written wholly in brackets reads as the default name; other bracket lookalikes pass in names (they cannot forge the `[TRUSTED]` line, which only the system text carries).
- **IN-04** An anonymous owner under a restricted audience gets silence from the AI commands other than `/judge`.
