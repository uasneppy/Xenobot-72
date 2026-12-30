# Security and AI roadmap

On 2026-12-30 the owner approved this whole list. Each item is its own design, branch state and pull request, built in
this order. A design is written when its turn comes.

| # | Item | Waits for |
|---|---|---|
| 1 | Admin guard: stop an admin account that removes people en masse | nothing ([design](2026-12-30-admin-guard-design.md)) |
| 2 | Fake admins: a member whose name imitates an admin's, look-alike letters included | nothing |
| 3 | Dangerous files: programs and double extensions such as `invoice.pdf.exe` | nothing |
| 4 | Trusted links: sites a group allows while links are blocked | nothing |
| 5 | Conversations know the group's `/rules` | nothing |
| 6 | The spam filter sees the message that is replied to | nothing; score before and after once keys exist |
| 7 | The spam filter sees some of the group's own corrected examples | nothing; score as above |
| 8 | Admins ask the moderation records in plain words, answered in private, read only | nothing |
| 9 | Abuse alerts: threats and harassment are reported to admins, never deleted | nothing |
| 10 | Voice and round video messages of newcomers are checked for spam | nothing |
| 11 | Web search in conversations | nothing; last, because it brings in outside text and cost |
| M | Measure: spam and conversation baselines with `scripts/aieval` | the owner's API keys |
| J | Screening before someone joins | the owner's run of `scripts/livetest` |
