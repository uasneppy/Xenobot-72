# Security and AI roadmap

On 2026-12-30 the owner approved this whole list. Each item is its own design, branch state and pull request, built in
this order. A design is written when its turn comes.

| # | Item | Waits for | Status |
|---|---|---|---|
| 1 | Admin guard: stop an admin account that removes people en masse | nothing ([design](2026-12-30-admin-guard-design.md)) | Built |
| 2 | Fake admins: a member whose name imitates an admin's, look-alike letters included | nothing | Built |
| 3 | Dangerous files: programs and double extensions such as `invoice.pdf.exe` | nothing | Built |
| 4 | Trusted links: sites a group allows while links are blocked | nothing | Built |
| 5 | Conversations know the group's `/rules` | nothing | Built |
| 6 | The spam filter sees the message that is replied to | nothing; score before and after once keys exist | Built; its `scripts/aieval` score still waits |
| 7 | The spam filter sees some of the group's own corrected examples | nothing; score as above | Built; its `scripts/aieval` score still waits |
| 8 | Admins ask the moderation records in plain words, answered in private, read only | nothing | Built |
| 9 | Abuse alerts: threats and harassment are reported to admins, never deleted | nothing | Built |
| 10 | Voice and round video messages of newcomers are checked for spam | nothing | Built |
| 11 | Web search in conversations | nothing; last, because it brings in outside text and cost | Built |
| M | Measure: spam and conversation baselines with `scripts/aieval` | the owner's API keys | Waits: no `scripts/aieval` run yet |
| J | Screening before someone joins | the owner's run of `scripts/livetest` | Waits: `scripts/livetest` not run |
