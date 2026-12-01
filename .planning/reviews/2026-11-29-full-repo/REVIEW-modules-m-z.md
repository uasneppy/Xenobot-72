---
scope: xenobot/modules m..z (misc.go misc_extras.go moderation.go moderation_input.go modtuning_settings.go mute.go notes.go overwrite.go pins.go punish_timed.go purges.go reactions.go redis_json.go registry.go reply_scope.go reports.go rules.go rules_format.go shutdown_drains.go timezone.go users.go warns.go membership.go) + main.go
reviewed: 2026-11-29
depth: deep (call chains traced into xenobot/utils/chat_status, extraction, media, formatting)
findings:
  critical: 0
  high: 0
  medium: 2
  low: 11
  total: 13
status: issues_found
---

# Review: modules m..z and main.go

## Summary

All files in scope were read in full; the call chains into `chat_status` (permission predicates,
`IsUserConnected`, `hasUserPermission`, `getUserMemberWithCache`), `extraction` (`ExtractUserAndText`,
`ExtractTime`, `TemporaryUntilDate`), `media.SendNote` and `formatting.Shtml` were traced to confirm
each finding. No critical or high defect was found. The moderation pipeline (target selection, reply vs
explicit argument, `/dmute`/`/dwarn` mismatch refusal, reason-required/shortcut order), the timed
punishment core (`applyTimedPunishment`, 35 s lead guard, 366-day clamp), warn counting/expiry
(`applyWarn` under the shard lock, reset only after the action took effect), purge ranges (1000 cap,
`ReplyTarget` everywhere, swapped `/purgeto` bounds) and the shutdown order in `main.go` (users drain and
all drains run before DB close, HTTP stop/updater stop first) were checked and are sound.

The two medium findings are authorization gaps: the report card's Kick/Ban buttons skip the
admin-protection check every command applies, and the reaction commands rely on a permission predicate
that admits restricted non-admins. The rest are low: unescaped values in HTML replies, raw
`reply_to_message` reads in forum topics (an AGENTS rule), a byte-level truncation that produces invalid
UTF-8, and a few smaller robustness issues.

Findings MMZ-04 and MMZ-06 interact with recorded goldens (MMZ-06 is pinned on purpose by
`TestLegacyWarnSettingsRequests` `mode_unknown_unescaped`); fixing them needs the owner's go-ahead to
re-record.

---

## Medium

### MMZ-01: Report card Kick/Ban skip admin protection; callback `u` is arbitrary

- **Severity:** medium · **Confidence:** high
- **File:** `xenobot/modules/reports.go:553-613` (`markResolvedButtonHandler`)
- **What is wrong:** the `report|v1` Kick and Ban actions take the target user ID from callback data
  (`u`), check only that the *presser* is an admin with `can_restrict_members` and that the bot can
  restrict, then call `kickMember` / `chat.BanMember`. Unlike `/ban`, `/kick` (`validateTarget` ->
  `chat_status.IsUserBanProtected`) there is no check that the target is not an administrator, the
  creator or the bot itself. `readLiveTarget` (Kick only) accepts `administrator` as "in chat"
  (`memberRecordInChat`). Callback data is not authenticated (an MTProto client can send any `data`
  on any bot message that carries an inline keyboard), and even a legitimate report card can outlive
  the target's promotion.
- **Failure scenario:** the bot promoted user X with `/promote` (so Telegram lets the bot ban X,
  `can_be_edited`). An admin who holds `can_restrict_members` but not `can_promote_members` presses
  Ban on an old report against X (or sends crafted data `report|v1|a=ban&u=<X>&m=1` on any report
  card). The bot bans an administrator, which `/ban X` from the same admin would refuse with
  `bans_ban_is_admin`. Kick likewise removes the admin.
- **Fix:** before the action, reject protected targets exactly as the commands do:
  ```go
  case "kick", "ban":
      ...
      if userId == b.Id || chat_status.IsUserBanProtected(b, ctx, chat, userId) {
          text, _ := tr.GetString("common_cannot_target_admin")
          _, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: text, ShowAlert: true})
          return ext.EndGroups
      }
  ```

### MMZ-02: `/addreaction`, `/removereaction`, `/resetreactions` admit restricted non-admins

- **Severity:** medium (low impact, real authority-parity break) · **Confidence:** high
- **File:** `xenobot/modules/reactions.go:141`, `:210`, `:306`; root cause
  `xenobot/utils/chat_status/access.go:30-35` (`hasUserPermission`)
- **What is wrong:** the three commands gate only on `chat_status.CanUserChangeInfo`, with no
  `RequireUserAdmin`. `hasUserPermission` fetches the live member (`getUserMemberWithCache` falls back
  to `getChatMember`) and returns `requiredField(&member) || creator`. For a `restricted` member,
  gotgbot's `ChatMemberRestricted.MergeChatMember` copies the member's own `can_change_info` (and
  `can_pin_messages`, `can_invite_users`), so a restricted non-admin whose permissions still include
  `can_change_info` passes, while an unrestricted plain member (status `member`, no such fields) is
  refused. AGENTS states the Reactions page's writes need `settingsRightChangeInfo` (creator or an
  administrator with `can_change_info`) and that the menu refuses what the command refuses; here the
  command is the looser door.
- **Failure scenario:** a group grants members "Change group info" by default; admins restrict member
  M (e.g. no media). M sends `/resetreactions` and wipes every reaction rule of the group (or adds 100
  junk reactions). A non-restricted member sending the same command is refused, so the behaviour is
  also inconsistent.
- **Fix:** require an administrator first in each handler (as `/timezone` and the notes commands do):
  ```go
  if !chat_status.RequireUserAdmin(b, ctx, chat, user.Id) {
      chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
      return ext.EndGroups
  }
  ```
  Longer term, `hasUserPermission` should only honour the right fields for `administrator`/`creator`
  statuses (other `Can*` callers, e.g. `CanUserPin`, are currently protected only because their
  descriptors run `RequireUserAdmin` first).

---

## Low

### MMZ-03: `/antichannelpin` and `/cleanlinked` status splice the chat title unescaped into HTML

- **Severity:** low · **Confidence:** high
- **File:** `xenobot/modules/pins.go:407`, `:416`, `:483`, `:492`
- **What is wrong:** `fmt.Sprintf(temp, chat.Title)` is sent with `formatting.Shtml()` (HTML parse
  mode); the templates (`pins_antichannelpin_current_enabled` etc.) wrap HTML (`<b>enabled</b> in %s`).
  The sibling `/privaterules` escapes the same title (`rules.go:299`, `:310`).
- **Failure scenario:** a group titled `Q&A <dev>` runs `/antichannelpin` with no argument; Telegram
  answers "can't parse entities" and the admin gets no reply (only an error log). A title holding
  `<a href="...">` renders as a link in the bot's reply.
- **Fix:** `text := fmt.Sprintf(temp, html.EscapeString(chat.Title))` at all four sites.

### MMZ-04: `/rulesbutton` echoes the stored custom button text unescaped into HTML

- **Severity:** low · **Confidence:** high
- **File:** `xenobot/modules/rules.go:493` (also `:490`, harmless constant)
- **What is wrong:** the success reply escapes the new text (`:483`), but the status view
  `fmt.Sprintf(temp5, customRulesBtn)` splices the stored value raw into an HTML reply
  (`rules_button_current: "The rules button currently reads:\n%s"`).
- **Failure scenario:** an admin sets `/rulesbutton Rules <here` (30 runes or fewer, accepted and
  stored). Every later `/rulesbutton` with no argument fails with a Telegram parse error and the admin
  can no longer see the current value.
- **Fix:** `text = fmt.Sprintf(temp5, html.EscapeString(customRulesBtn))`.

### MMZ-05: Raw `msg.ReplyToMessage` reads in forum topics (AGENTS rule)

- **Severity:** low · **Confidence:** high
- **Files:** `xenobot/modules/notes.go:1018` (`/get`), `xenobot/modules/rules.go:338` (`/rules`),
  `xenobot/modules/misc.go:80` (`/tell`), `xenobot/modules/misc_extras.go:66` (`/stickerid`)
- **What is wrong:** AGENTS requires `extraction.ReplyTarget` because in a forum supergroup Telegram
  sets `reply_to_message` to the topic's `forum_topic_created` root on every message that replies to
  nothing.
- **Failure scenario:** in a forum topic, `/tell hello` sent without replying passes the "reply to
  someone" check and the bot posts the admin's text as a reply to the topic's root service message;
  `/get note` and `/rules` reply to the topic root instead of the command (the note/rules then appear
  detached from the request in a long topic).
- **Fix:** replace each `msg.ReplyToMessage` with `extraction.ReplyTarget(msg)` (for `/tell` and
  `/stickerid` the nil check then refuses as intended).

### MMZ-06: `/setwarnmode` unknown-mode reply echoes the argument raw into HTML (pinned)

- **Severity:** low · **Confidence:** high
- **File:** `xenobot/modules/warns.go:215-217`
- **What is wrong:** `replyText = fmt.Sprintf(temp, args[0])` with `formatting.Shtml()`; AGENTS lists
  user values spliced into HTML as escaped at the site (`/setwarnlimit` does it at `:918`). The
  behaviour is pinned by `TestLegacyWarnSettingsRequests` case `mode_unknown_unescaped`
  (`/setwarnmode a&b<c`), so it is a recorded quirk rather than an oversight, but it is still a defect.
- **Failure scenario:** `/setwarnmode <x` makes Telegram reject the reply (parse error) and the admin
  sees nothing.
- **Fix:** `fmt.Sprintf(temp, html.EscapeString(args[0]))`, with an owner-approved re-record of that
  one golden case.

### MMZ-07: Manual default duration has no 366-day clamp (timed may become permanent)

- **Severity:** low · **Confidence:** medium
- **File:** `xenobot/modules/modtuning_settings.go:206-215` (`manualDefaultUntil`), compare
  `xenobot/modules/punish_timed.go:187-189`
- **What is wrong:** `applyTimedPunishment` clamps `until` to `now + 366d - 60s` because Telegram
  treats an `until_date` more than 366 days away as permanent and clocks can skew.
  `manualDefaultUntil` (used by the default `/ban`, `/mute`, `/dban`, `/dmute`, `/sban`, `/smute`
  durations) has the 35 s lower guard but not the upper clamp. `applyDefaultBanSecs`/`MuteSecs` accept
  up to `punishMaxSecs` (366 days exactly).
- **Failure scenario:** a stored default of 31,622,400 s (reachable by a direct DB write; the page's
  presets stop at 30 days) yields `until = now + 366d`; if the bot's clock is a second behind
  Telegram's, the "timed" ban is permanent, violating the "a timed punishment can never become
  permanent" rule.
- **Fix:** apply the same clamp:
  ```go
  if maxUntil := punishNow().Unix() + int64(punishMaxSecs) - int64(punishMaxMargin/time.Second); until > maxUntil {
      until = maxUntil
  }
  ```

### MMZ-08: `/ud` truncates the definition mid-rune, producing invalid UTF-8

- **Severity:** low · **Confidence:** high
- **File:** `xenobot/modules/misc_extras.go:298-300`
- **What is wrong:** `def[:700]` slices bytes; a multi-byte character straddling byte 700 is cut.
  `html.EscapeString` keeps the broken bytes and Telegram refuses non-UTF-8 text.
- **Failure scenario:** `/ud` for a term whose definition holds emoji or Cyrillic near the 700-byte
  mark: the reply fails ("strings must be encoded in UTF-8") and the user gets nothing.
- **Fix:** truncate by runes, e.g. `if r := []rune(def); len(r) > 700 { def = string(r[:700]) + "…" }`.

### MMZ-09: `/tr` target language goes unescaped into the request URL

- **Severity:** low · **Confidence:** high
- **File:** `xenobot/modules/misc.go:404`
- **What is wrong:** `fmt.Sprintf("...&tl=%s&q=%s", toLang, url.QueryEscape(...))` — `toLang` is the
  user's first argument, not escaped, so `&`, `#`, `?` inject or truncate query parameters of the
  outbound request (the host is fixed, so this is parameter injection, not SSRF).
- **Failure scenario:** `/tr uk&q=foo#` overrides the text actually translated (the bot translates
  `foo`, not the user's text) or breaks the request; arbitrary extra parameters reach Google.
- **Fix:** `url.QueryEscape(toLang)` (or validate against a short `[a-zA-Z-]{2,8}` pattern).

### MMZ-10: `/zombies` kicks live accounts whose first name is "Deleted Account"

- **Severity:** low · **Confidence:** high
- **File:** `xenobot/modules/misc_extras.go:55-58`, `:119`
- **What is wrong:** `isDeletedAccount` checks the first name only. AGENTS' one test for a gone account
  (`settingsCreatorGone`) is that first name **plus** no last name and no username. `/zombies` kicks
  anyone named "Deleted Account" (or with an empty first name) even with a username or last name, and
  `memberRecordInChat` includes administrators.
- **Failure scenario:** a member renames themselves "Deleted Account" as a joke, or a bot-promoted admin
  does; an admin runs `/zombies` and the live account is kicked.
- **Fix:** require `merged.User.LastName == "" && merged.User.Username == ""` as well (reuse the
  settings gate's helper), and skip `administrator`/`creator` statuses.

### MMZ-11: Another admin's press on a note overwrite card burns the creator's card

- **Severity:** low · **Confidence:** high
- **File:** `xenobot/modules/notes.go:729-751` (`noteOverWriteHandler`)
- **What is wrong:** in a group `overwritePressTarget` only checks the presser is an admin; the "yes"
  and "no" branches then call `consumeNoteOverwriteCache(token)` (GETDEL) *before* comparing
  `noteData.UserID` with the presser. A different admin's tap deletes the pending card and answers
  "cancelled"; the creator's own later tap finds nothing. The private-chat path deliberately consumes
  nothing on a refusal ("so the holder can still press").
- **Failure scenario:** admin A runs `/save rules` (exists) and gets the card; admin B taps Yes or No
  by mistake: A's new content is silently discarded.
- **Fix:** peek the card (as the private path does via `getOverwriteCache`) and refuse a presser who is
  not `UserID` before consuming the token.

### MMZ-12: `/purgefrom` refuses while any other mark exists; `/purgeto` uses another admin's mark

- **Severity:** low · **Confidence:** high
- **File:** `xenobot/modules/purges.go:316-328`, `:388-396`
- **What is wrong:** `delMsgs` holds one mark per chat. `/purgefrom` answers
  `purges_message_marked` ("already marked") for *any* existing entry, even one another admin placed on
  a different message within the last 30 s; `/purgeto` consumes the mark regardless of who placed it
  (`entry.userID` is stored but never compared).
- **Failure scenario:** admins A and B clean up at the same time: B's `/purgefrom` is refused with a
  misleading text, or B's `/purgeto` deletes the range from A's mark (up to 1000 messages) to B's
  reply.
- **Fix:** key the mark by `(chat, user)` or compare `entry.userID` with the caller in `/purgeto`, and
  word the refusal for a mark placed by someone else.

### MMZ-13: Forwards from supergroups are recorded in the channels table

- **Severity:** low · **Confidence:** medium
- **File:** `xenobot/modules/users.go:201-207`
- **What is wrong:** `if forwarded.Chat != nil && forwarded.Chat.Type != "group"` treats every origin
  chat that is not a basic group as a channel; a `chat` origin (a message an anonymous admin posted in a
  supergroup) has type `supergroup` and is upserted via `channels.UpdateChannel`.
- **Failure scenario:** a member forwards an anonymous-admin post from public supergroup `@foo`; the
  supergroup is stored as a channel, so later `@foo` lookups that consult the channels table resolve to
  a "channel" (e.g. `/info @foo` shows the channel header).
- **Fix:** `if forwarded.Chat != nil && forwarded.Chat.Type == "channel"`.

---

## Checked and found sound (no finding)

- `main.go` shutdown LIFO: HTTP stop (waits for webhook dispatches) or updater stop run first, then
  conversations, AI spam, raid AI, raid posts, lockdown, staff, member requirements, deletion, sweepers,
  captcha lifecycle, tracer, monitoring, users async drain, DB close. Order matches AGENTS.
- `moderation.go` / `mute.go` / `warns.go`: explicit target beats reply; `/dmute`/`/dwarn` mismatch
  refusal before any delete; reason-required checked before deletion; `applyWarn` resets only after the
  limit action took effect and fails closed on a settings read error; timed limit uses
  `applyTimedPunishment`.
- `purges.go`: all reply reads go through `ReplyTarget`; range capped at 1000; goroutines recover.
- PM-connected commands in scope pass the connected chat to the admin predicates
  (`RequireUserAdmin(b, ctx, chat, ...)`); the remaining nil-chat `RequireBotAdmin` calls are redundant
  with `IsUserConnected(..., true)`'s own bot check.
- `notes.go` deep links: strict `noteid_` parse, membership check, chat-scoped fresh read.

_Reviewed: 2026-11-29 · Reviewer: Claude (gsd-code-reviewer) · Depth: deep_
