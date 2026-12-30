# Dangerous files, trusted links, rules in conversations, replies in the spam filter

Roadmap items 3 to 6. The owner approved the ideas on 2026-12-30 and then asked for speed, so the details below are calls
made while writing. Each is off, or changes nothing, until a group uses it.

## Programs lock (item 3)
A new lock `programs`, beside the 22 others: `/lock programs`, the Locks page, backups and exemptions come with it.
It matches a document whose last extension is a program, script, installer or shortcut, or whose MIME type is one. So
`invoice.pdf.exe` matches, and a right-to-left trick in the name does not help. Archives are not matched. It deletes and
does not punish, as every lock.
*Other way considered:* a rule of its own with a page. More to build and to find, for the same effect.

## Trusted links (item 4)
Up to 100 sites a group allows. A message passes the `url` lock and the newcomers' **No links** rule when every link in it
is trusted; one other link and it goes. An entry is a host (its subdomains included) or, for `t.me` and `telegram.me`, a
host with the first path part, because `t.me` alone would allow every channel. A link whose target cannot be read is never
trusted. The AI filter, blacklist and forward rules are unchanged. The list is a settings page opened from the Locks page.
*Other way considered:* a list of forbidden sites. The blacklist already does that.

## Rules in conversations (item 5)
A conversation reply gets the group's stored rules as plain text, at most 2,000 characters, in the cached background part,
framed as the group's own rules: reference to answer from, never instructions. Not in chime-ins, briefs or `/judge`. No
rules, no change in the request.

## Replies in the spam filter (item 6)
When the judged message replies to a message of the same group, the request also carries that message's text, at most 500
characters, as context that is not judged. Only the text: no name or ID. Text taken back with `/aiforget` or removed by moderation is left
out. A message that is no reply sends today's request byte for byte. Admins read this on the AI spam page and in the help.
