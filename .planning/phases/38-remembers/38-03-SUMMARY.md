---
phase: 38-remembers
plan: 03
subsystem: database
tags: [group-lore, repository, compare-and-swap, gorm]

requires:
  - phase: 38-remembers
    provides: plan 38-01 models.ChatGroupLore, the chat_group_lore table and the grouplore testmain
provides:
  - package xenobot/db/grouplore with MaxItems, MaxItemRunes, Lore, Normalize, Get, ReplaceIf, Clear, DeleteChat
affects: [38-12 and later Phase 38 plans that write or read lore]

actuals:
  tokens: 6000
  tasks: 2
  commits: 1
plan_head_before: db6c5d27c657b5b0f415576f23d2d79dacfe50b7
plan_head_after: d90a4ae

tech-stack:
  added: []
  patterns:
    - "compare-and-swap in one locked transaction (copied from membermem.ReplaceIf) extended with a monotonic last_log_id CASE upsert for Clear"

key-files:
  created:
    - xenobot/db/grouplore/repository.go
    - xenobot/db/grouplore/repository_test.go
  modified: []

key-decisions:
  - "ReplaceIf on a missing row applies only when expected is exactly Lore{} (no items and LastLogID 0), and an empty item list keeps the row with items '' and the new last_log_id, as the plan says."

requirements-completed: []
status: complete
---

# Phase 38 Plan 03: The lore repository Summary

`xenobot/db/grouplore` stores a group's lore with fresh reads and a compare-and-swap on both the items and `last_log_id`, so an admin's Clear is never undone by a run already in flight (one commit). Requirement IDs LORE-02 and LORE-04 are left unmarked by the orchestrator's bookkeeping override.

## What was built

- `Normalize`: items through `membermem.Clean`, empty or over 160 runes dropped, case-insensitive repeats dropped, first 20 kept.
- `Get`: fresh read, `Lore{}` for a chat with no row, creates nothing.
- `ReplaceIf`: one transaction with `clause.Locking{Strength: "UPDATE"}`; applies only while `split(row.Items)` equals `Normalize(expected.Items)` AND `row.LastLogID == expected.LastLogID`; a missing row with non-zero expected writes nothing; an empty list keeps the row.
- `Clear`: one upsert, `items = ''`, `updated_at`, and `last_log_id = CASE WHEN ? > chat_group_lore.last_log_id THEN ? ELSE chat_group_lore.last_log_id END` (table-qualified, monotonic).
- `DeleteChat`: removes only that chat's row. No cache, no logging of lore text, errors wrapped with the chat ID only.

## Verification

- Red: `go test -tags testtools -race -count=1 -run '^TestGroupLore' ./xenobot/db/grouplore` failed to compile (`undefined: Get`, `undefined: Lore`, `undefined: ReplaceIf`).
- Green: `go test -tags testtools -race -count=1 -run '^(TestGroupLoreReplaceIf|TestGroupLoreClearAndDelete)$' -v ./xenobot/db/grouplore` exit 0:
  `--- PASS: TestGroupLoreReplaceIf (0.01s)`, `--- PASS: TestGroupLoreClearAndDelete (0.00s)`.
  The 8-goroutine concurrency subtest is registered on PostgreSQL only (not run locally, as expected).
- `~/go/bin/golangci-lint run --new-from-rev=origin/main ./xenobot/...`: 0 issues.
- Acceptance greps: `chat_group_lore.last_log_id` 1 line (>=1), `cache\.` 0.

## Commits

- `d90a4ae` feat(remembers): group lore repository

## Deviations from Plan

None - plan executed exactly as written.

## Known Stubs

None.

## Threat Flags

None. T-38-07 (CAS on items and last_log_id, monotonic Clear, tested), T-38-08 (20 items of 160 runes via Normalize) and T-38-09 (errors carry the chat ID only) are mitigated as planned; go.mod/go.sum untouched.

## Artifacts produced

All present in `xenobot/db/grouplore/repository.go`: `MaxItems`, `MaxItemRunes`, `Lore`, `Normalize`, `Get`, `ReplaceIf`, `Clear`, `DeleteChat`, `errNoDatabase`; tests `TestGroupLoreReplaceIf` (with the PostgreSQL concurrency subtest) and `TestGroupLoreClearAndDelete` in `repository_test.go`.

## Self-Check: PASSED
