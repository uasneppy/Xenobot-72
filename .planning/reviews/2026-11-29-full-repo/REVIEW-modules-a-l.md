---
scope: xenobot/modules (a-l slice)
reviewed: 2026-11-29
depth: deep (cross-file call chains traced into xenobot/utils/chat_status, xenobot/db/captcha, xenobot/modules/memberreq_join.go, membership.go)
files_reviewed_list:
  - xenobot/modules/admin.go
  - xenobot/modules/admin_index_feed.go
  - xenobot/modules/admin_index_sweeper.go
  - xenobot/modules/advthresholds.go
  - xenobot/modules/anonymous_admin_router.go
  - xenobot/modules/antiflood.go
  - xenobot/modules/approvals.go
  - xenobot/modules/backup.go
  - xenobot/modules/bans.go
  - xenobot/modules/blacklists.go
  - xenobot/modules/bot_updates.go
  - xenobot/modules/callback_codec.go
  - xenobot/modules/callback_context.go
  - xenobot/modules/callback_parse_overwrite.go
  - xenobot/modules/captcha.go
  - xenobot/modules/captcha_web.go
  - xenobot/modules/connections.go
  - xenobot/modules/connections_auth.go
  - xenobot/modules/copy_settings.go
  - xenobot/modules/core.go
  - xenobot/modules/deeplink_router.go
  - xenobot/modules/devs.go
  - xenobot/modules/disabling.go
  - xenobot/modules/error_logging.go
  - xenobot/modules/escalation.go
  - xenobot/modules/escalation_settings.go
  - xenobot/modules/federations.go
  - xenobot/modules/federations_io.go
  - xenobot/modules/filters.go
  - xenobot/modules/formatting.go
  - xenobot/modules/greetings.go
  - xenobot/modules/help.go
  - xenobot/modules/help_system.go
  - xenobot/modules/i18n_helpers.go
  - xenobot/modules/language.go
  - xenobot/modules/list_validation.go
  - xenobot/modules/locks.go
  - xenobot/modules/logchannels.go
findings:
  high: 1
  medium: 2
  low: 7
  total: 10
---

# Review: xenobot/modules, files a to l

All 38 files in scope were read. Calls were traced into the `chat_status` predicates, the
captcha repository, `membership.go` and `memberreq_join.go`. The captcha, connections,
federations, backup, bans, approvals, greetings, filters, blacklists, locks and log-channel
paths got the most attention.

Most of the code holds up under adversarial reading:
- PM connections pass the connected chat to the admin predicates.
- Callbacks are decoded through the codec.
- The captcha pass, the failed solve and the timeout are each decided by one conditional
  delete.
- The fed fan-out is paced and recovers from panics.
- User text is escaped almost everywhere.

The real problems are in the captcha's unmute paths. Every captcha unmute restores the
group's default permissions with no regard for a restriction someone else placed. A muted
member can use that to lift an admin's mute, and one release path can leave an approved
member muted forever.

---

## MAL-01: An admin-muted member lifts their own mute by leaving, rejoining and solving the captcha

- **Severity:** high
- **File:** `xenobot/modules/captcha.go:1191-1345` (`SendCaptcha`), `captcha.go:1747-1769`
  (`claimCaptchaPass`), `captcha.go:1696-1710` (`unmuteCaptchaUser`); join entry
  `greetings.go:1131-1170` (`cleanService`) and `membership.go:72-108`
- **What is wrong:**
  - `SendCaptcha` reads the joiner's live `getChatMember` record only to get their names
    (`userMember.GetUser()`). It never looks at the status or the restriction already on them.
  - It then restricts the joiner with `MutedPermissions`.
  - On a pass, `claimCaptchaPass` calls `restoreCaptchaPermissions` → `unmuteCaptchaUser`. That
    sends `restrictChatMember` with the group's default permissions (`resolveUnmutePermissions`).
  - The only guard on that unmute is `memberReqCaptchaGuard`, which re-applies a mute only for a
    member-requirements hold. An admin's `/mute`, `/tmute` or `/restrict`, a warn-limit mute, an
    antiflood mute and a blacklist mute are not protected.
  - Telegram keeps a restriction across a leave. The rejoin of a restricted user is
    restricted→restricted, which `ExtractJoinLeftStatusChange` does not count as a join (AGENTS.md
    says so for requirement mutes). The join service message still reaches `cleanService` →
    `ProcessJoins` → `SendCaptcha`.
- **Failure scenario:**
  1. Captcha is on (any mode). An admin runs `/mute @spammer` (permanent) or `/tmute @spammer 7d`.
  2. The spammer leaves and rejoins through the invite link.
  3. `cleanService` gets the `new_chat_members` message and sends a math captcha.
  4. The spammer taps the right button.
  5. `unmuteCaptchaUser` writes the group defaults and the spammer can post again.

  The same happens if `SendCaptcha` fails after the mute: `rollbackCaptchaAttempt` →
  `restoreCaptchaPermissions` writes the group defaults too.
- **Minimal fix:** in `SendCaptcha`, keep the live member record that is already fetched. When its
  status is `restricted` and it lacks a right the group grants (reuse `memberReqRestrictedBelow`
  against the `getChat` defaults), do one of these:
  - Preferred: store that restriction on the attempt (or on a new `captcha_muted_users`-style
    row), and have `claimCaptchaPass` and `rollbackCaptchaAttempt` re-apply it instead of the
    defaults.
  - Simpler: skip the challenge-and-unmute and leave the member as they are, as
    `memberReqMuteOverRestriction` does for requirement mutes.
- **Confidence:** high. The code path was traced end to end. Restrictions surviving a leave is
  Bot API behaviour that AGENTS.md already relies on.

---

## MAL-02: Captcha unmute paths ignore a restriction placed after the captcha mute

- **Severity:** medium
- **File:** `xenobot/modules/captcha.go:2369-2436` (`unmuteExpiredCaptchaUsers`),
  `captcha.go:596-633` (`disableCaptchaForChat`), `captcha.go:1712-1725`
  (`restoreCaptchaPermissions`)
- **What is wrong:**
  - The failure action `mute` (and the fallback after an unknown action outcome) stores a
    `captcha_muted_users` row due in 24 h.
  - The worker (`unmuteExpiredCaptchaUsers`) unmutes anyone whose live status is `member` or
    `restricted`. A `restricted` status does not mean the restriction is still the captcha's, and
    the captcha mute has no `until_date` marker, so the worker cannot tell them apart.
  - `disableCaptchaForChat` (`/captcha off`, and the settings switch through `applyCaptchaEnabled`)
    is worse: it calls `restoreCaptchaPermissions` for every scheduled user with no live read at
    all. That breaks the worker's own C3 rule ("a restrict on a banned member would replace the
    ban"). In practice the risk is a row left behind when `leftMember`'s `DeleteMutedUser` failed.
- **Failure scenario:**
  1. A joiner fails the captcha and is muted for 24 h.
  2. An hour later an admin `/mute`s them for good because they spam in DMs.
  3. At the 24 h mark the worker sees `restricted` and writes the group defaults: the admin's mute
     is gone.
  4. Or the owner turns the captcha off: every scheduled user is unmuted on the spot, including
     anyone muted by an admin since.
- **Minimal fix:**
  - Give the captcha's failure mute an `until_date` marker (as the requirement mute does), store it
    on the row, and only unmute when `isMemberReqMute`-style marker matching holds.
  - In `disableCaptchaForChat`, read the live member first, the way the worker does, and skip
    `kicked` and `left` members.
- **Confidence:** high

---

## MAL-03: `releaseIncompleteCaptchaAttempt` can leave a member muted forever

- **Severity:** medium
- **File:** `xenobot/modules/captcha.go:309-318`; callers: `approvals.go:84-94` (`/approve`),
  `captcha.go:283` (startup recovery), `captcha.go:2347` (cleanup tick), `captcha.go:1523-1529`
  (`releaseSparedCaptchaAttempt`, used by `settleCaptchaAttempt` for approved members and for a
  group whose captcha is off)
- **What is wrong:**
  - The function deletes the attempt row first (`ReleaseCaptchaAttemptAtomic`), then unmutes.
  - When the unmute fails with an error that is not "permanent" (a `getChat` 5xx or timeout, a 429,
    a lockdown read error from `resolveUnmutePermissions`), it returns `(true, unmuteErr)`.
  - It schedules no retry. Compare `restoreCaptchaPermissions`, which writes a due-now
    `captcha_muted_users` row for the 5-minute worker.
  - The attempt is already gone, so the timer, the cleanup tick and recovery never see this member
    again. `approveUser` even logs "captcha release will retry", but nothing retries.
- **Failure scenario:**
  1. An admin `/approve`s a member who is mid-captcha while Telegram answers `getChat` with a 502.
  2. The attempt row is deleted and the unmute fails.
  3. The member stays under `MutedPermissions` permanently, approved but unable to speak, until an
     admin notices and runs `/unmute`.

  The same happens on the timer path for an approved member, or after `/captcha off`.
- **Minimal fix:** in `releaseIncompleteCaptchaAttempt`, call `restoreCaptchaPermissions` instead of
  `unmuteCaptchaUser`. It already writes the retry row on failure and clears it on success. Keep the
  permanent-error deletion.
- **Confidence:** high

---

## MAL-04: `/approved` from a PM connection posts the approved list into the group

- **Severity:** low
- **File:** `xenobot/modules/approvals.go:335-353` (`listApprovedUsers`)
- **What is wrong:**
  - `chat` is the connected group. With more than 50 approvals the list goes out as a document
    through `b.SendDocument(chat.Id, ...)`.
  - The reply parameters point at the private message's ID with `AllowSendingWithoutReply: true`,
    so the document lands in the group.
  - The inline (50 or fewer) branch uses `msg.Reply` and stays private. The two branches disagree.
- **Failure scenario:** an admin runs `/approved` in the bot's private chat while connected. The
  group, and every member in it, receives a file with every approved user's name and the
  admin-only approval reasons.
- **Minimal fix:** send to `ctx.EffectiveMessage.Chat.Id` (the chat the command came from), or use
  `msg.Chat.Id`, for the document.
- **Confidence:** high

---

## MAL-05: A captcha settings read error makes joins skip the captcha (fail-open)

- **Severity:** low
- **File:** `xenobot/modules/greetings.go:1001-1005` (`newMember`), `greetings.go:1145-1149`
  (`cleanService`)
- **What is wrong:** when `captcha.GetCaptchaSettingsContext` fails, both entries replace the
  settings with `{Enabled: false}`. `ProcessSingleJoin` then welcomes the joiner with no challenge
  and no mute, and the join claim is spent, so the other delivery of the same join cannot retry it.
  `handlePendingCaptchaMessage` makes the opposite choice on purpose ("a cache or DB failure cannot
  weaken enforcement").
- **Failure scenario:** during a short Postgres or Redis fault (or a raid that drives up DB
  latency), every joiner of a captcha group gets in unchallenged and is never asked again.
- **Minimal fix:** on a read error, treat the captcha as enabled and let `SendCaptcha` (which reads
  the settings again and fails closed) decide. Or return the error without spending the claim.
- **Confidence:** medium. Exploiting it needs a backend fault.

---

## MAL-06: `/export` reports success when the backup could not be delivered

- **Severity:** low
- **File:** `xenobot/modules/backup.go:507-511`
- **What is wrong:** the `backupExportSendFailed` outcome (`SendDocument` to the admin's private
  chat failed with something other than a 403) replies with `backup_export_success_text`: "✅
  Modules exported: N. Download the backup file above." No file was sent. The export rate-limit
  slot also stays taken (`ReleaseExport` is only called for a 403), so the admin cannot retry for
  the whole cooldown.
- **Failure scenario:** Telegram answers the document upload with a 5xx or a timeout. The admin is
  told the export succeeded, finds no file, and gets "rate limited" on retry.
- **Minimal fix:** reply `backup_export_failed` for `backupExportSendFailed` and call
  `limiter.ReleaseExport(chatID)` before returning that outcome.
- **Confidence:** high

---

## MAL-07: Raw error text goes unescaped into HTML replies

- **Severity:** low
- **File:** `xenobot/modules/backup.go:681, 760, 869, 932` (`backup_import_failed` /
  `backup_reset_failed` with `"error": err.Error()`); `approvals.go:465`
  (`approvals_unapproveall_error`, edited with `ParseMode: HTML`)
- **What is wrong:**
  - `err.Error()` is put into an HTML-mode message without `html.EscapeString`.
  - `error` is one of `extractOrderedValues`' common keys, so the `%s` templates are filled.
  - Database and validation errors can carry `<`, `>` or `&` (and the backup import errors can
    quote parts of the imported file). Telegram then rejects the message ("can't parse entities"),
    so the failure report is lost. It also prints internal error text into the group.
- **Failure scenario:** a crafted backup whose import fails with an error that quotes `<x>`. The
  admin gets no reply at all.
- **Minimal fix:** `html.EscapeString(err.Error())`, or better, a fixed localized message with the
  error only in the log.
- **Confidence:** medium. Whether the text breaks depends on which error string comes back.

---

## MAL-08: The federation file download follows redirects and its error carries the token URL

- **Severity:** low
- **File:** `xenobot/modules/federations_io.go:192-231` (`downloadTelegramFile`, shared with
  `/import`, `/importfbans` and `/setgpic`), `backup.go:92`
- **What is wrong:**
  - `backupDownloadHTTPClient` is `&http.Client{}`. It follows redirects, which
    `raid_ai_media.go` refuses with `CheckRedirect`.
  - The `client.Do` error is returned as is. `net/http` puts the full URL, with `bot<token>`, in it,
    and the callers log it (`[Federations] download: %v`, `[Backup] Failed to download file: %v`,
    `admin.go` `log.Error(err)`).
  - AGENTS.md "Go rules" forbids both. Today the global logredact registration of `BotToken` hides
    the token in logs, so the practical impact is the rule break and a missing second safeguard.
- **Minimal fix:**
  - Set `CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }`.
  - Rebuild a transport error from `url.Error.Err` (as `raidAIDownload` does) before returning it.
- **Confidence:** high

---

## MAL-09: A stale `/delfed` confirm button deletes whatever federation the presser owns now

- **Severity:** low
- **File:** `xenobot/modules/federations.go:166-167, 1314-1333`
- **What is wrong:** the confirm button's data is just `fed|v1|a=del`, with no federation ID. The
  handler deletes `GetFedByOwner(query.From.Id)`, whatever it is at press time.
- **Failure scenario:**
  1. An owner runs `/delfed`, does not press it, and later deletes the fed some other way (or
     leaves the prompt alone).
  2. They create a new federation.
  3. Pressing the old "Delete" button in their private chat history deletes the new federation and
     all of its bans, with no confirmation naming it.
- **Minimal fix:** put the federation ID (a UUID, 36 bytes, which fits) in the callback data. On
  press, delete only when it equals the presser's current fed. Otherwise answer
  `feds_callback_stale`.
- **Confidence:** high

---

## MAL-10: Albums bypass antiflood

- **Severity:** low
- **File:** `xenobot/modules/antiflood.go:270-273`
- **What is wrong:** `checkFlood` returns `ext.ContinueGroups` for every message with a
  `MediaGroupId`, before any counting, so album items never count toward the flood limit at all.
- **Failure scenario:** a spammer sends albums of 10 photos back to back. Each album is up to 10
  messages and antiflood never triggers. Only the raid flood counter (Redis, new members only,
  supergroups) sees them.
- **Minimal fix:** count an album once: keep the media group ID per (chat, user) for a short
  window and only count the first item, rather than skipping every item.
- **Confidence:** high that this is the behaviour. Whether albums were exempted on purpose is not
  documented, so medium that it is unintended.

---

## Checked and dropped (no defect substantiated)

- `verifyAnonymousAdmin`: the chat triangle check, the single answer and the live admin check are
  all correct.
- Captcha verify and refresh: there is no way to forge a pass.
  - The Turnstile attempts are refused.
  - `CompleteCaptchaAttemptAtomic` matches the answer, the message, the refresh count and the
    expiry.
  - The attempts counter is a conditional update.
- `captcha_web` `Fail`, `Expire`, `Pass` and `decidedElsewhere` follow the documented contract.
- PM connection flows in antiflood, locks, disabling, filters, blacklists, greetings and approvals
  all pass the connected chat to the admin predicates.
- Fed fan-out: owners and fed admins are refused as targets, and unfban checks the fed tree. The
  `/setfedlog` and `/setlog` two-step markers check ownership or admin rights before they consume
  the marker.
- `backupCallbackHandler` ties the chat ID to the callback chat and is owner-only. The settings
  backup tokens peek the binding before consuming.
- `connectDeepLinkHandler` and `canUserConnectToChat` re-check on every entry.
- `copy_settings` drops every cache key it writes and works inside one transaction.
- `filters_added_success` / `filters_removed_success` splice the keyword unescaped. AGENTS.md
  records this as a golden-pinned quirk, so it is not reported.

_Reviewer: Claude (gsd-code-reviewer), depth: deep_
