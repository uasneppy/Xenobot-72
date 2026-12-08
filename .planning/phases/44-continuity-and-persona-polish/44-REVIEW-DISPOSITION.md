---
phase: 44
review: 44-REVIEW.md
titles: json
findings:
  - id: IN-01
    severity: info
    disposition: open
    title: "`:relay` and `:mine` are not yet coupled for keys written before the fix or by a replica on older code"
  - id: WR-04
    severity: warning
    disposition: fixed
    title: "The relay set expires independently of `:mine`, so an older translation is again quoted in the bot's own voice"
  - id: CR-01
    severity: critical
    disposition: fixed
    title: "Reply-to-bot quote sends any bot message to the provider"
  - id: WR-01
    severity: warning
    disposition: fixed
    title: "The quote is dropped against an unfiltered history ID set"
  - id: WR-02
    severity: warning
    disposition: fixed
    title: "Translated member text is presented to the model as the bot's own words"
  - id: WR-03
    severity: warning
    disposition: fixed
    title: "AGENTS.md not updated for Phase 44 recording behaviour"
open: 1
total: 6
recorded: 2026-12-08T15:06:28.560Z
---

# Phase 44: Code Review Disposition

| Finding | Severity | Disposition | Source |
|---------|----------|-------------|--------|
| IN-01 | info | open | - |
| WR-04 | warning | fixed | 44-REVIEW-FIX.md (not in the current review) |
| CR-01 | critical | fixed | 44-REVIEW-FIX.iter2.md (not in the current review) |
| WR-01 | warning | fixed | 44-REVIEW-FIX.iter2.md (not in the current review) |
| WR-02 | warning | fixed | 44-REVIEW-FIX.iter2.md (not in the current review) |
| WR-03 | warning | fixed | 44-REVIEW-FIX.iter2.md (not in the current review) |

Dispositions: `open` (recorded, not yet triaged), `fixed`, `skipped`, `deferred`.
Set `deferred` by hand and put the reason in the Source cell; both are preserved. A `|` in the reason is kept as prose and escaped on the next run.
Re-running the gate keeps every row it can. A row the current review no longer reports is kept and its Source cell flagged, so a finding does not leave this record silently. ONE exception: when a finding id is REUSED by a different finding, the earlier decision cannot keep a row — the id is taken — and it is dropped. A RECORDED decision (anything but `open`) is named on the console when that happens; a row still at `open` is replaced silently, because `open` records no decision to lose.
