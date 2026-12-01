# Full-repo review: xenobot/utils, xenobot/config, xenobot/i18n

Reviewed: 2026-11-29. Scope: non-test Go files under `xenobot/utils/` (captchaweb, claude, gemini,
featherless, chatprompt, chat_status, cache, helpers, extraction, httpserver, content, formatting,
media, ratelimit, keyword_matcher, logredact, namecanon, shutdown, tracing, monitoring, callbackcodec,
keyboard, actionlog, errors, updatememo), `xenobot/config/`, `xenobot/i18n/`.

Every finding below was checked against the current source. Areas read in depth and found sound (no
finding): captchaweb initData HMAC check (constant-time, hash checked before any field, repeated keys
refused, auth_date window), the challenge store's claim/finish/release/rearm scripts, the done marker,
siteverify classification and redirect refusal, the Redis abuse windows, the client-IP walk of
X-Forwarded-For, the page CSP nonce and frame-ancestors, the webhook secret compare, metrics bearer
compare, callbackcodec, the Claude/Gemini/Featherless key handling (header only, URL stripped from
transport errors, body caps, strict verdict parsing), chatprompt JSON parsers, namecanon, i18n one-pass
interpolation, the shutdown manager's budget handling.

---

## UTL-01 — Restricted (non-admin) members pass the `CanUser*` admin-right checks

- **Severity:** medium
- **File:** `xenobot/utils/chat_status/access.go:8-36` (`hasUserPermission`), used by
  `CanUserChangeInfo`, `CanUserPin`, `CanUserInvite`
- **What is wrong:** `hasUserPermission` returns
  `requiredField(&userMember) || userMember.Status == "creator"` and never checks that the member is an
  administrator. For a member not in the admin cache it falls back to a live `getChatMember`, and
  gotgbot's `ChatMemberRestricted.MergeChatMember()` copies the restricted user's own permission flags
  into `CanChangeInfo`, `CanInviteUsers` and `CanPinMessages` (verified in
  `gotgbot/v2 gen_types.go:2602-2626`). Those flags describe what a restricted *member* may still do,
  not an admin right. So a restricted, non-admin user whose restriction leaves "Change info" (or "Pin",
  "Add members") allowed — the Telegram default permission set for groups allows these, and an admin's
  partial restriction (e.g. "no media") keeps them — is reported as having the admin right.
- **Failure scenario:** `/addreaction`, `/removereaction` and `/resetreactions`
  (`xenobot/modules/reactions.go:52-55`, handlers at `:141`, `:210`, `:306`) are gated by
  `CanUserChangeInfo` alone (no `RequireUserAdmin`). A member an admin restricted from sending media in a
  group whose default permissions allow "Change group info" runs `/resetreactions` and wipes every
  configured reaction, or adds arbitrary keyword reactions. AGENTS.md states these commands require
  "the creator or an administrator with `can_change_info`". Other current callers (pins, filters, notes,
  greetings, timezone, join-request card) happen to run an admin check first, so the defect is latent
  there but live for reactions and any future caller.
- **Minimal fix:** in `hasUserPermission`, require an admin status before reading the flag:
  `return userMember.Status == "creator" || (userMember.Status == "administrator" && requiredField(&userMember))`.
  Optionally also add `RequireUserAdmin` to the three reactions handlers.
- **Confidence:** high (code path and gotgbot merge behaviour verified).

---

## UTL-02 — `/setwelcome` / `/setgoodbye` with inline text always fail inside a forum topic

- **Severity:** medium
- **File:** `xenobot/utils/content/content.go:188-226` (`ExtractWelcome`) and `:326-352`
  (`setRawText`); call sites `xenobot/modules/greetings.go:597,614` and `:710`
- **What is wrong:** `ExtractWelcome` and `setRawText` read the raw `msg.ReplyToMessage`. AGENTS.md
  requires `extraction.ReplyTarget` because in a forum supergroup Telegram sets `reply_to_message` to the
  topic's `forum_topic_created` service message on every topic message that is not an explicit reply.
  The notes/filters path is protected because its callers pass `withRealReply(ctx.EffectiveMessage)`,
  but `setWelcome`/`setGoodbye` pass `ctx.EffectiveMessage` unchanged.
- **Failure scenario:** in a non-General forum topic an admin sends `/setwelcome Hello {first}!`.
  `ReplyToMessage` is the topic-creation service message, so `ExtractWelcome` takes the reply branch:
  `setRawText` drops the first word (`parts[2]`) or reads the service message's empty text, and
  `extractGreetingMedia(replyMsg)` finds no media and returns `-1`. `preFixes` leaves `DataType == -1`,
  so `setWelcome` replies "You need to give me some content…" and nothing is saved. Inline-text welcome
  and goodbye setup is impossible from any topic of a forum group.
- **Minimal fix:** in `ExtractWelcome` (and `setRawText`) use `extraction.ReplyTarget(msg)` instead of
  `msg.ReplyToMessage`, or wrap the message with `withRealReply` in `setWelcome`/`setGoodbye` as
  filters/notes already do (content cannot import modules, so the call-site wrap is the smallest change;
  making `content` use a local equivalent of `ReplyTarget` removes the trap for future callers).
- **Confidence:** high for the code path; relies on the forum `reply_to_message` behaviour AGENTS.md
  documents.

---

## UTL-03 — A caller's cancelled context is treated as a Redis outage by the Telegram pacer

- **Severity:** low
- **File:** `xenobot/utils/ratelimit/telegram_pacer.go:190-209` (`reserve`), `:264-275`
  (`warnRedisDown`)
- **What is wrong:** `reserve` derives the Redis call context from the caller's `ctx`. If that context
  is cancelled or hits its deadline during the round trip (a job budget, a shutdown cancel, a flight
  timeout), `reserveSlotScript.Run` returns `context.Canceled`/`DeadlineExceeded`, and `reserve` calls
  `warnRedisDown`, which sets `redisDownUntil = now + 5s` for the whole pacer and logs
  "Redis unavailable (context canceled)".
- **Failure scenario:** while Telegram has a fleet-wide flood block recorded in `…:pace:block`, one
  caller's deadline expires mid-reservation. For the next 5 s every call through that pacer on this
  replica uses `reserveLocal`, which ignores the shared block and the fleet slot key, so this replica
  sends requests into a known 429 window (Telegram escalates retry_after), and operators get a false
  "Redis unavailable" warning. The script may also already have taken a fleet slot that is now unused.
- **Minimal fix:** in `reserve` (and `block`), when `ctx.Err() != nil` or the error is
  `context.Canceled`/`context.DeadlineExceeded` from the caller, return `(0, false)` without calling
  `warnRedisDown`; `wait` then returns the context error as it already does.
- **Confidence:** high.

---

## UTL-04 — `retry-after` integer overflow in the Claude and Gemini clients

- **Severity:** low
- **File:** `xenobot/utils/claude/errors.go:113-135` (`parseRetryAfter`),
  `xenobot/utils/gemini/errors.go:397-407` (`parseRetryAfter`)
- **What is wrong:** both compute `time.Duration(seconds) * time.Second` before clamping. For a large
  value the multiplication wraps. Claude checks `delay > maxParsedDelay || delay < 0`, but a wrap can land
  on a small positive value (verified: `18446744074` seconds → `290.448384ms`). Gemini checks only
  `d < maxParsedDelay`, so a wrap to a negative duration is returned as a negative `RetryDelay`. The
  Featherless client already does this correctly (compares seconds before multiplying).
- **Failure scenario:** a proxy or misbehaving upstream answers a 429 with an absurd `retry-after`. The
  Claude client treats it as a 0.29 s wait and retries immediately; the breakers that read
  `RetryDelay` (provider-wide pause when the delay is over 2 s) skip the pause and count a per-chat
  failure instead. Gemini returns a negative delay, which `exec` replaces with `retryWait` and retries.
- **Minimal fix:** compare before multiplying, as in `featherless/errors.go:383-393`:
  `if seconds >= int(maxParsedDelay/time.Second) { return maxParsedDelay }`.
- **Confidence:** high (reproduced the wrap).

---

## UTL-05 — A malformed `REDIS_URL` is logged, password included, before secrets are registered

- **Severity:** low
- **File:** `xenobot/config/config.go:44-61` (`getRedisAddress`), called from `LoadConfig`
  before `registerSecrets` (`init`, `:741-787`)
- **What is wrong:** on a parse failure `getRedisAddress` logs `log.Warnf("Failed to parse REDIS_URL: %v", err)`.
  `*url.Error` embeds the whole raw URL (verified: `parse "redis://user:s3cretpass@host:63 79": invalid port …`).
  At that point no secret is registered with logredact (and `getRedisPassword` returns "" on the same
  parse failure, so the password would never be registered anyway). Only the structural
  `scheme://user:pass@` pattern can save it, and that pattern (`[^@/\s]+`) does not match a password
  containing `/` or whitespace — exactly the characters that commonly make the URL unparsable.
- **Failure scenario:** an operator sets `REDIS_URL=redis://default:pa/ss w0rd@redis:6379`; the startup
  log line ships the password to the log aggregator in clear. (`newRedisOptions` in
  `xenobot/utils/cache/cache.go:146-148` wraps `redis.ParseURL`'s error the same way.)
- **Minimal fix:** never print the parse error: `log.Warn("Failed to parse REDIS_URL (value not logged)")`,
  and in `newRedisOptions` return `errors.New("parse REDIS_URL failed")` without `%w`.
- **Confidence:** high for the leak path; low-probability trigger.

---

## UTL-06 — "REDIS_ADDRESS or REDIS_URL is required" can never fire; Redis silently defaults to localhost

- **Severity:** low
- **File:** `xenobot/config/config.go:493-495` (`setDefaults` sets `RedisAddress = "localhost:6379"`)
  versus `:433-435` (`ValidateConfig` check); order in `LoadConfig` `:551-555`
- **What is wrong:** `setDefaults` runs before `ValidateConfig` and fills an empty `RedisAddress` with
  `localhost:6379`, so the validation that is meant to stop startup when neither variable is set is dead
  code.
- **Failure scenario:** a deployment forgets `REDIS_ADDRESS`/`REDIS_URL`. Instead of a clear
  configuration error the bot tries `localhost:6379`; in a container with a sidecar or a local Redis
  that is not the intended one, the bot runs against the wrong database (shared locks, pacers and
  captcha challenges split from the rest of the fleet) with no warning. Otherwise it fails later with a
  generic connection error after five back-off retries.
- **Minimal fix:** drop the `RedisAddress` default from `setDefaults` (keep the explicit check), or move
  the check before `setDefaults`, or at least log a warning when the default is applied.
- **Confidence:** high.

---

## UTL-07 — `formatting.SplitMessage` measures runes, Telegram measures UTF-16 units

- **Severity:** low
- **File:** `xenobot/utils/formatting/formatting.go:97-148`; caller `xenobot/modules/warns.go:748`
- **What is wrong:** chunks are cut at 4096 *runes* (`utf8.RuneCountInString`, `slices.Chunk([]rune)`),
  but Telegram's 4096 limit counts UTF-16 code units; every emoji and other astral character counts
  twice. A chunk can therefore reach 8192 units.
- **Failure scenario:** `/warns` for a member with many long, emoji-heavy warn reasons produces a chunk
  above 4096 UTF-16 units; Telegram answers "message is too long", the handler logs and returns the
  error, and the admin sees no warn list at all.
- **Minimal fix:** count `len(utf16.Encode([]rune(s)))` (or a running UTF-16 length) for the budget and
  cut long lines by UTF-16 length, as `formatting.VisibleLength` already does.
- **Confidence:** high.

---

## UTL-08 — Gemini finish reasons outside the known set count as provider failures

- **Severity:** low
- **File:** `xenobot/utils/gemini/response.go:77-127` (`refusedFinish`, `parseReply` default branch);
  consumed by `xenobot/modules/chat_run.go:431-453` (`chatRecordFailure`)
- **What is wrong:** only `SAFETY`, `PROHIBITED_CONTENT`, `BLOCKLIST`, `SPII`, `RECITATION` are refusals;
  every other non-STOP/MAX_TOKENS finish (`LANGUAGE`, `OTHER`, `IMAGE_SAFETY`,
  `IMAGE_PROHIBITED_CONTENT`, `MALFORMED_FUNCTION_CALL`, …) is a plain `ErrNoReply`, which is neither
  `ErrEmptyAnswer` nor a refusal, so `chatRecordFailure` counts it toward the per-group breaker.
- **Failure scenario:** members repeatedly address the bot with content Gemini ends with `OTHER` or
  `LANGUAGE` (both content-driven); after five such answers the group's conversations are paused for
  5 minutes for everyone, although the provider is healthy. A member can trigger this deliberately.
- **Minimal fix:** treat content-driven finishes (`LANGUAGE`, `OTHER`, and the `IMAGE_*` safety/prohibited
  reasons) as `OutcomeRefused`, or return a distinct error type that callers do not count as a breaker
  failure.
- **Confidence:** medium (depends on which finish reasons the deployed model emits).

---

## UTL-09 — Captcha page gives up (12 s) before the server's worst case, then can see a false "invalid"

- **Severity:** low
- **File:** `xenobot/utils/captchaweb/page/captcha.html:242` (`VERIFY_TIMEOUT_MS = 12000`) versus
  `xenobot/utils/captchaweb/verify.go:28-34,602-653,704-732`
- **What is wrong:** the server's worst case per verify is the bot-rights check (3 s) + attempt read +
  siteverify (5 s) + the detached pass (`passWorkTimeout` 20 s). The page aborts at 12 s and shows
  "retry". The pass continues detached, but the challenge key was already consumed, and the done marker
  is written only when the pass returns.
- **Failure scenario:** a slow Telegram unmute during a pass: the page times out and shows Try again;
  the member taps, gets a new Turnstile token, and the second verify finds no challenge and no done
  marker yet (`answerUnknown`) and answers `invalid` — a dead-end screen — although the first request
  then passes and unmutes them.
- **Minimal fix:** raise `VERIFY_TIMEOUT_MS` above the server's write deadline (`verifyWriteDeadline`,
  20 s) plus siteverify, or have `answerUnknown` answer `retry` (not `invalid`) when the token is
  unknown but the signed user is the challenge's user and a decision may still be in flight (e.g. write
  a short "in progress" marker at consume time).
- **Confidence:** medium (UX defect; no security impact).

---

_Reviewer: Claude (gsd-code-reviewer), utils/config/i18n lane._
