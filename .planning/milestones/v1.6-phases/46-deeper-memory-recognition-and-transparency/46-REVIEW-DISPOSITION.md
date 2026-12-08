---
phase: 46
review: 46-REVIEW.md
titles: json
findings:
  - id: IN-08
    severity: info
    disposition: open
    title: "A capture parked behind an AI spam backlog can erase the same member's running 30 min ambient cooldown"
  - id: WR-01
    severity: warning
    disposition: fixed
    title: "The async moderation marker is written after the ambient writer has already sent the message to the provider"
  - id: WR-02
    severity: warning
    disposition: fixed
    title: "The list-draw cooldown silently swallows legitimate Prev, Next and Back taps"
  - id: WR-04
    severity: warning
    disposition: fixed
    title: "Ambient room memory captures messages that moderation already deleted"
  - id: WR-06
    severity: warning
    disposition: fixed
    title: "Single-group empty state says \"in any of your groups\""
  - id: WR-05
    severity: warning
    disposition: fixed
    title: "Clear all reports \"everything deleted\" after checking only the notes"
  - id: WR-03
    severity: warning
    disposition: fixed
    title: "Ambient captures share the 16-slot writer queue and can shed addressed updates fleet-wide"
open: 1
total: 7
recorded: 2026-12-08T17:32:08.222Z
---

# Phase 46: Code Review Disposition

| Finding | Severity | Disposition | Source |
|---------|----------|-------------|--------|
| IN-08 | info | open | - |
| WR-01 | warning | fixed | 46-REVIEW-FIX.md (not in the current review) |
| WR-02 | warning | fixed | 46-REVIEW-FIX.md (not in the current review) |
| WR-04 | warning | fixed | 46-REVIEW-FIX.iter2.md (not in the current review) |
| WR-06 | warning | fixed | 46-REVIEW-FIX.iter2.md (not in the current review) |
| WR-05 | warning | fixed | 46-REVIEW-FIX.iter2.md (not in the current review) |
| WR-03 | warning | fixed | 46-REVIEW-FIX.iter2.md (not in the current review) |

Dispositions: `open` (recorded, not yet triaged), `fixed`, `skipped`, `deferred`.
Set `deferred` by hand and put the reason in the Source cell; both are preserved. A `|` in the reason is kept as prose and escaped on the next run.
Re-running the gate keeps every row it can. A row the current review no longer reports is kept and its Source cell flagged, so a finding does not leave this record silently. ONE exception: when a finding id is REUSED by a different finding, the earlier decision cannot keep a row — the id is taken — and it is dropped. A RECORDED decision (anything but `open`) is named on the console when that happens; a row still at `open` is replaced silently, because `open` records no decision to lose.
