---
phase: 47
review: 47-REVIEW.md
titles: json
findings:
  - id: WR-01
    severity: warning
    disposition: fixed
    title: "`/memories` Clear all now silently suspends the birthday greeting, contradicting P47-07 and the user-facing texts"
  - id: IN-01
    severity: info
    disposition: deferred
    title: "A forget-marker read error still drops a celebrant for the year (residual of WR-01)"
  - id: IN-02
    severity: info
    disposition: deferred
    title: "The day claim is kept after an unknown send outcome, and after a capped listing in which nobody was claimed"
  - id: IN-03
    severity: info
    disposition: deferred
    title: "A date saved through a replica on older code, or across a clock skew, can be held back by an earlier marker"
  - id: IN-04
    severity: info
    disposition: fixed
    title: "The test log hook still races between a late `Fire` and the unlocked read of `lines`"
  - id: IN-05
    severity: info
    disposition: deferred
    title: "The ritual and digest lane's own topic heal is still unconditional"
  - id: IN-06
    severity: info
    disposition: fixed
    title: "The WR-03 migration comment and AGENTS.md overstate the seen-leave case"
  - id: CR-01
    severity: critical
    disposition: fixed
    title: "A welcome-back in a deleted or closed topic resets the group's ritual topic binding"
  - id: WR-02
    severity: warning
    disposition: fixed
    title: "Spanish and Portuguese date input refuses the bot's own date format (\"14 de marzo\")"
  - id: WR-03
    severity: warning
    disposition: fixed
    title: "The birthday greeting's forget check cannot catch a `/forgetme` whose birthday delete failed"
open: 0
total: 10
recorded: 2026-12-08T22:36:00.936Z
---

# Phase 47: Code Review Disposition

| Finding | Severity | Disposition | Source |
|---------|----------|-------------|--------|
| WR-01 | warning | fixed | iteration 3 fix 4ee8381 (the Clear all marker split); not re-reviewed, the --auto cap of 3 was reached |
| IN-01 | info | deferred | residual of the greeting retry: a Redis read error on the marker skips the member for that day; out of the Critical+Warning fix scope |
| IN-02 | info | deferred | a documented limit: the day claim is kept after an unknown send outcome; out of the fix scope |
| IN-03 | info | deferred | rolling-deploy / clock-skew edge of the saved-time comparison; out of the fix scope |
| IN-04 | info | fixed | bonus in 4ee8381: the test log hook appends and switches off under one lock |
| IN-05 | info | deferred | pre-Phase-47 code: the ritual and digest lane topic heal stays unconditional; out of the fix scope |
| IN-06 | info | fixed | AGENTS.md wording corrected in 4ee8381; the migration comment is checksum-bound and stays |
| CR-01 | critical | fixed | 47-REVIEW-FIX.iter3.md (not in the current review) |
| WR-02 | warning | fixed | 47-REVIEW-FIX.iter3.md (not in the current review) |
| WR-03 | warning | fixed | 47-REVIEW-FIX.iter3.md (not in the current review) |

Dispositions: `open` (recorded, not yet triaged), `fixed`, `skipped`, `deferred`.
Set `deferred` by hand and put the reason in the Source cell; both are preserved. A `|` in the reason is kept as prose and escaped on the next run.
Re-running the gate keeps every row it can. A row the current review no longer reports is kept and its Source cell flagged, so a finding does not leave this record silently. ONE exception: when a finding id is REUSED by a different finding, the earlier decision cannot keep a row — the id is taken — and it is dropped. A RECORDED decision (anything but `open`) is named on the console when that happens; a row still at `open` is replaced silently, because `open` records no decision to lose.
