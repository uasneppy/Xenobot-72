# Phase 38 coverage map

No external API integration: Phase 38 reuses the existing AI provider clients (`chatConverse` over the Anthropic, Google and Featherless adapters) and the Telegram Bot API calls the conversation lane already makes; the detector's signals come only from plan 38-19's use of the GitHub REST API (`gh api`) to update the draft PR description, which is release tooling, not product integration.

## Opus task to plan

Task source: `docs/superpowers/plans/2026-11-29-phase-38-remembers.md` (unchanged since it was approved).

| Opus task | Title | Plan |
|---|---|---|
| 1 | Migration, models, harness | 38-01 |
| 2 | Presence switches, apply functions, backup parity | 38-02 |
| 3 | Group lore repository | 38-03 |
| 4 | Follow-up repository | 38-04 |
| 5 | Member notes idle expiry | 38-05 |
| 6 + 7 | Lore prompts and follow-up prompts (two commits, one plan: both are chatprompt leaf files) | 38-06 |
| 8 | Lore callbacks in replies and chime-ins | 38-07 |
| 9 | Lore gate in the log watcher | 38-08 |
| 10 | Lore lane and job | 38-09 |
| 11 | Follow-up extraction in the notes writer | 38-10 |
| 12 | Follow-up worker | 38-11 |
| 13 | Retention hooks | 38-12 |
| 14 | Remembers sub-page `pm` | 38-13 |
| 15 | Read-only lore list (P38-07; its own plan so it can be dropped) | 38-14 |
| 16 | Owner disclosure on the Conversations page | 38-15 |
| 17 | Safety sweeps and the 6 mutation checks | 38-16 |
| 18 | End-to-end test | 38-17 |
| 19 | AGENTS.md roll-up, Makefile, full verification | 38-18 |
| 20 | Draft PR #47 description (no commit) | 38-19 |

## Requirement to plans

| ID | Plans |
|---|---|
| LORE-01 | 38-01, 38-02, 38-08, 38-09 |
| LORE-02 | 38-03, 38-06, 38-09 |
| LORE-03 | 38-06, 38-07, 38-17 |
| LORE-04 | 38-03, 38-09, 38-13, 38-14, 38-17, 38-19 |
| FUP-01 | 38-02, 38-04, 38-06, 38-10 |
| FUP-02 | 38-11, 38-17 |
| FUP-03 | 38-01, 38-04, 38-11, 38-18 |
| RET-01 | 38-04, 38-05, 38-10, 38-12, 38-15, 38-17 |
| RET-02 | 38-12, 38-13, 38-17 |
| SET-01 | 38-02, 38-13, 38-14, 38-19 |
| SAFE-01 | 38-01, 38-08, 38-11, 38-13, 38-15, 38-16, 38-18, 38-19 |

## If plan 38-14 (read-only lore list, P38-07) is dropped

LORE-04 and SET-01 stay covered by 38-13. Only two lines need editing: `depends_on` of 38-15 (point it at 38-13; the dependency is ordering only, the locale files were edited in 38-14) and the sentence in 38-19's PR text that says 38-14's commit can be reverted alone.
