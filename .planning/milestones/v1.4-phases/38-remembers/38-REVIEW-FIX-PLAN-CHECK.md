# Phase 38 review-fix plans (38-20..38-24): plan check

Verdict: ISSUES FOUND (0 blockers, 1 warning, 6 info). Executable as written; the warning is a one-line change.

Evidence run: 38-20 T1 applied by `go test -overlay` over HEAD: the first four subtests fail with
"notes written across the forget" / "follow-ups written across the forget" (red for the stated reason), the fifth passes.
All AGENTS.md `old_string` anchors of 38-20/21/22/24 found exactly once at HEAD (grep -cF); 38-22's 38-20-added anchor
is created by 38-20. `go list -deps` of grouplore and followup: only xenobot/db, models, membermem, utils (no cycle with backup).
`/ask` builds its job through `chatJobOf` (chat.go:135), so `sentAt` is set on every conversation path.

| Sev | Plan | Task | Evidence | Fix |
|---|---|---|---|---|
| WARNING | 38-24 | T1 | New test body carries `withChatFeatherless(t, "chat-test-featherless-value", "Qwen/Qwen3-32B")`; executor brief line 22: no model identifier in test data. (It replaces an identical line, but the plan re-writes it.) | Use a neutral valid owner/model string, e.g. `"test-owner/test-model"` (passes `featherless.ValidModel`), or keep it and record it as a pre-existing exception in the SUMMARY. Orchestrator decides; the remeasured numbers do not depend on it (the name is not on the page). |
| INFO | 38-20 | T1 | Marker = max(server now, Telegram date); writer refuses `forgotAt >= sentAt` (Telegram date). With the server clock ahead of Telegram, a genuinely new message sent within the skew (or in the same second as the forget) is not remembered. Bounded to seconds; never "forever". | Optional: store `at` when `at > 0`, else `now`. |
| INFO | 38-20 | T1 | `chatMemoryUndoIfForgotten` deletes all of the member's notes/follow-ups, including a newer writer's legitimate write landing at the same moment. Safe direction. | None. |
| INFO | 38-21 | T1 | `updated_at >= ?` is a text comparison on SQLite; correct only while stored values and the parameter share one zone format (true in CI, same `time.Now()` source). PostgreSQL is a timestamp compare. Boundary matches `stale()` complement. | None; note in SUMMARY. |
| INFO | 38-22 | T2 | Restore after Take while /forgetme or Off runs between: DeleteMember finds nothing, Restore resurrects with old `created_at`; next cycle `checkForgotten` (created_at <= marker) or `checkSwitches` drops it. Holds only if the marker SET succeeded (already an accepted limit of 38-20). | None. |
| INFO | 38-24 | T1 | pt text mixes pt-PT (`ficheiro`, `correu`) with pt-BR (`usuário`, `registro`), as the existing file does. | None. |
| INFO | 38-24 | - | id (53), uk (93), ru (108) margins under 150 left unedited. | Acceptable: the cap is 3800 and the extended test now guards every state; a 150-unit margin is a planner target, not a rule. Track as follow-up. |

## Answers

1. CR-01 (38-20): sound. Marker before deletes closes the delete->SET window; three writer checks (start, pre-write fail-closed, post-write undo) plus worker checks (pre-provider, pre-send) close the races; ReplaceIf(expected=nil) re-insert is caught by the post-write undo (proved red by subtest 1). Marker suppresses only writers whose source message predates it; later messages are remembered (subtest 5) except the skew/same-second case above. Leave with memories off writes no marker: no writer runs then (start guard) and the follow-up worker's switch check drops rows. Key growth: one key per /forgetme and per seen leave in memories-on groups, 65-day TTL: acceptable. Both call sites (greetings.go:1036, :1180) are changed; the 3-arg wrapper keeps remembers_safety_test.go:298 compiling. The wide `-run` list covers chat/greet/clean-service/deletion/member-req-join/settings/remembers.
2. WR-01 (38-21): condition is the exact complement of `stale()`; 179-day `TestMemberMemoryIdle` case still touched; both new tests fail on today's unconditional UPDATE.
3. WR-02 (38-22): Take/Restore safe: unique key conflict and existing ID -> DO NOTHING (dropped, never doubled); caps skipped deliberately for a slot just held; stale release and second replica cannot touch a deleted row; DeleteMember in between is handled by the marker/created_at check. The safety-subtest swap is legitimate (behaviour removed by design; the replacement still asserts one IDs-only line naming the chat and the final sentinel sweep). AGENTS.md `StillHeld` sentence (line 4003) describes the repository and stays true. Anchors unique.
4. WR-03 (38-23): no import cycle; ClearTx keeps/raises last_log_id on import, DeleteChatTx on reset/off; stored switches read inside the tx (missing row = off). Defensible reading: the tables are never exported or imported; reset and switch changes clear them, as the page does.
5. WR-04 (38-24): placeholders match en/uk ({provider} 1 and 2); no HTML; every disclosure fact present per the fact map; nothing contradicts CR-01/WR-02. Numbers not re-measured here (planner proved red/green in clone; the test asserts them).
6. Order 20->21->22->23->24 serial, depends_on chain correct; file overlaps (chat_followup_worker.go deliver, notes writer area) are sequenced and 38-22 keeps 38-20's check first. gofmt gates name only task files; each verify gives explicit `-run` lists; trailers, red-first, root pin, no push restated.
7. No contradiction found except the model-identifier warning. Info findings are not planned.

## Corrected SAFE-01 wording

"SAFE-01: The new tables (`chat_group_lore`, `chat_followups`) are never exported, imported or copied by Copy Settings; a presence `/reset` deletes them and an import that writes a Remembers switch off, or turns it on from off, deletes or empties that switch's data, exactly as turning the switch off on the Settings page does."
