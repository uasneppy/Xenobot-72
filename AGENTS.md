# AGENTS.md

Xenobot-72: Telegram group-management bot. Go module `github.com/uasneppy/Xenobot-72`; PostgreSQL (GORM) + Redis.
Update this file in the same commit as any change that invalidates a rule below.

## Commands

```bash
make test                 # the only valid full test run (tags, race, coverage, skip gate; 40 min per package; xenobot/modules ran 9-15 min early on and 19-30 min on CI runners by Phase 18 (the same code measured 1143 s to 1760 s on two runners), so keep a new test light: cut a cross product of languages, states and notices down to its worst cases)
make test-shard SHARD=1   # one quarter of xenobot/modules (CI runs test-rest + test-shard 1..4 in parallel jobs, then coverage-merge; together exactly `make test`)
make lint                 # golangci-lint v2
make check-translations   # missing locale keys
make check-docs           # generated-docs drift; fix with `make generate-docs`
make bump-version TAG=vX.Y.Z   # the only way to change version strings
go test -tags testtools -race -count=1 -run '^TestName$' ./xenobot/db/warns   # one test
CGO_ENABLED=0 go build ./...   # compile check; `make build` needs goreleaser v2 + Docker
```

## Startup and shutdown

- `xenobot/config` `init()` → `xenobot/db` `init()` connects to Postgres **before `main()`** and runs migrations when
  `AUTO_MIGRATE=true`. Never add DB access to an `init()` that can run before `xenobot/db`'s.
- `--version`, `--health`, and `*.test` binaries (unless `XENOBOT_TEST_DATABASE=true`) skip DB init. Guard new pre-`main`
  side effects with `isCliModeActive`.
- Shutdown runs LIFO within 60 s. Register new drains *after* DB-close so they run before it. Each handler gets 10 s
  (`defaultHandlerTimeout`) unless registered with `RegisterHandlerWithTimeout`; a drain whose own wait is longer is
  registered with that wait plus `shutdownDrainGrace` (1 s), so its own timer ends it and the DB close never runs under
  it. The 60 s budget still bounds everything and exits with code 1 wherever it runs out, so deploy manifests must allow
  more than 60 s between SIGTERM and SIGKILL (`stop_grace_period: 75s` in `docker-compose.yml`).
- `StopStaffActions` is one of those drains, registered through `RegisterStaffActionsDrain` (`staffActionStopWait` plus
  grace). In webhook mode the drains before it (HTTP stop 10 s, AI spam 10 s, raid AI 2 s, raid posts 3 s, lockdown 6 s)
  leave its 31 s inside the 60 s only while they are not all at their limit: when every one of them runs to its limit the
  staff drain can be cut up to 2 s short (idle drains return at once, so this is the worst case, not the usual one); in polling mode the updater's extra 10 s can let the global budget cut it short. It cancels running staff fan-outs, marks every unfinished group
  "interrupted by restart", delivers the final summary and returns within 30 s. A delivery still waiting out a 429
  when the 30 s are up is cut off with the process. A hard crash can still leave ⏳ lines. A run cancelled by the
  shutdown skips its remaining log posts, so a group applied just before it may have no post. Undo runs join the
  same drain: their final record write (`FinalizeUndo`, or `ReleaseUndo` when no group reached its write, both through
  `db.DB`, never the cancelled run context) and summary delivery happen inside the same 30 s as a staff action's, and an
  unfinished group is recorded `fail_interrupted`. An undo Confirm joins `staffActionRunsWG` (`joinStaffRuns`) before it
  claims, so `StopStaffActions` waits for a Confirm that has already claimed, and its run gives the claim back when the
  shutdown cut every group off before its write. Once `StopStaffActions` has cancelled the run context an undo Confirm
  claims nothing and aborts its card with the restart text (`staff_undo_abort_restarting`). A staff action Confirm joins it
  the same way before it creates the audit record, and once `StopStaffActions` has cancelled the run context it records
  nothing and aborts its card with `staff_act_abort_restarting` (`TestStaffActionConfirmAfterStop`).
- `StopMemberReqJobs` is the drain of the member requirement enforcement jobs, registered after DB-close through
  `RegisterMemberReqDrain` in `main.go` right before `RegisterStaffActionsDrain`. Its wait is `memberReqStopWait` (2 s)
  plus `shutdownDrainGrace` (1 s), 3 s in all. It sets `memberReqDraining` (a late message starts no job), cancels the
  jobs' root context first (`memberReqContext`: every paced call of a job derives from it) and waits at most 2 s for
  `memberReqJobs`, logging one warning when the wait runs out. Each job runs under `memberReqJobTimeout` (90 s), which
  ends 30 s before `memberreq.StaleClaim` (2 minutes) lets a reclaim start, so two jobs never act on one hold. LIFO
  runs it after the staff drain and before the admin index sweeper stop, the staff sweeper stop, the captcha lifecycle
  stop, the tracer shutdown, the monitoring stops, the users async writes drain and the database close. In webhook mode
  the worst case of the drains up to and including it is 65 s (HTTP stop 10, AI spam 10, raid AI 2, raid posts 3,
  lockdown 6, staff 31, member requirements 3; `StopDeletionWorker`, registered right before it, runs after it in LIFO
  order and adds 3 s, see below) against the 60 s budget, so when every earlier drain runs to its limit
  the staff drain is cut 2 s short and the member requirements drain and every handler after it in LIFO order, the
  database close included, are cut, and the process exits with code 1 inside `stop_grace_period: 75s`, before SIGKILL; in
  polling mode the updater's extra 10 s moves the cut earlier. This worst case costs no correctness, because every hold
  resumes from the database and a job cut off leaves a pending hold that a reclaim retries after `memberreq.StaleClaim`
  (the member is punished once and their notice comes late at worst). A mute whose notice the shutdown cut off lifts
  nothing (MRD-01: `memberReqAnnounce` sees the cancelled root and leaves the hold punished with `notice_msg_id` 0); such
  a hold is recovered by the startup pass (`StartMemberReqRecovery`, called in `postInit` after `StartDeletionWorker`: one
  `time.AfterFunc` of `memberReqOrphanPassDelay`, 6 minutes, that then starts one enforcement job counted in
  `memberReqJobs`, refused while `memberReqDraining` and derived from `memberReqContext()`, so it adds no drain, handler
  or second). The pass (`memberReqRecoverOrphans`) lists punished mute holds with no notice older than
  `memberReqOrphanAge` (5 minutes, longer than any live job can still be posting), at most `memberReqOrphanBatch` (50)
  per listing and 20 listings, claims each with `memberreq.ClaimOrphanMuteHold` (one conditional update, one winner
  across replicas) and runs `memberReqUndeliveredMute` on it, so the member's next message starts a fresh episode. The pause latch of the per-chat punishment cap
  (`xenobot:memberreq:{<chat>}:paused`) is a Redis key with its own expiry, so a shutdown cut short neither ends a pause nor
  starts one. The lookups of
  the photo and channel rules derive from `memberReqContext()`, so `StopMemberReqJobs` ends them too (a job inside a lookup returns at once when the root is cancelled, leaving no hold, notice
  or write, because the claim follows every lookup, and the flight goroutine of the cancelled lookup ends with it), they read and write only
  Redis and Telegram and never PostgreSQL, and they added no drain and no second: the 65 s worst case is unchanged
  (`TestShutdownEndsMemberReqLookups`). The provider call of the AI spam-name rule (`memberReqAIRule`, Phase 15) derives
  from `memberReqContext()` too, inside its flight, so `StopMemberReqJobs` ends it (a job cut off leaves no hold, notice or
  cached verdict); it reads and writes only Redis and Anthropic, never PostgreSQL or Telegram, and no drain or second was
  added: the 65 s worst case is unchanged. `TestShutdownEndsMemberReqAI` proves it: a job inside a hung provider call is
  ended by the drain's own cancel inside `memberReqStopWait`, leaves no hold, notice, write, warn row or cached verdict, is
  not counted as a provider failure by the breaker, releases its gate slot, and its flight goroutine ends (a fresh flight of
  the same `n:` key is not joined), and a later message starts no job.
- `StopLockdownWorker` is another drain registered after DB-close, through `RegisterLockdownWorkerDrain`
  (`lockdownWorkerStopWait` plus grace). It cancels the lockdown worker and waits at most
  5 s (`lockdownWorkerStopWait`), because every lockdown row resumes from the database: a cycle cut off at shutdown
  loses nothing, and a restart or a second replica picks the rows up again. A claim (an acting or unbanning joiner row
  with `claimed_at`) older than 5 minutes (`lockdownStaleClaim`, above the 4 min 40 s one paced call can take with
  `lockdownPacerOptions`, `TestLockdownStaleClaimOutlastsAPacedCall`) belongs to a worker that stopped: the first cycle of any
  replica releases it through `lockdown.ReleaseStaleClaims`, before any other step and without counting an attempt.
  Acting goes back to pending in an active lockdown, to banned (a ban) or cancelled (a join request) in a lifting one,
  and unbanning goes back to banned, so a restart resumes every ban, decline and unban and the live check at the lift
  keeps a repeated unban safe.
- `StopRaidPosts` is a drain registered after DB-close too, through `RegisterRaidPostsDrain` (`raidPostStopWait`, 2 s,
  plus grace). It waits for the public notice and the cannot-lock warning of an automatic lockdown that are in flight
  (`raidPosts`, a counter and not a `sync.WaitGroup`, because the drain gives up after its wait while a new post can still
  start). A post is best effort: the lockdown it announces is already in place and its alert is driven by the database,
  so a post still running when the 2 s are up is cut off with the process and only that notice is lost. Since Phase 25
  the notice, the group's custom message or the default, is sent inside that same tracked post (`raidPostNotice` calls
  `postLockdownAutoEvent` inside `raidPostAsync`), so the drain covers a custom send too and no drain, handler or second was
  added (`TestEventMessageLockdownAuto`'s `drain`).
- `DrainAISpamChecks` is the `/aispam` pool's drain, a plain shutdown handler (`RegisterHandler`, the 10 s default) that
  `main.go` registers right after `RegisterRaidAIDrain`, so LIFO runs it before `StopRaidAI`. It sets `aispamDraining`
  for good (a late update is shed, never started; nothing resets it), cancels the pool's root context first
  (`aispamContext`: every TypeSafe call of a check derives from it, so all of them abort at once, and a check cut off or
  dropped from the queue counts as shed, never as a provider failure or a breaker count), then waits at most
  `aispamDrainTimeout` (9 s, under the handler's 10 s) for the workers, counted in `aispamInFlight`, a `raidPostTracker` and
  never a `sync.WaitGroup`, because a late update may start a count while the drain waits (LKR-06). The chat description
  lookup derives from `aispamContext()` too, so the drain cuts it short (LKR-08). `/aispam` skips only a command name this bot
  registers (`helpers.IsBotCommand`), so a spammer's `/x link` is judged (LKR-03). A lockdown start an AI verdict asks for is
  refused once `raidAIDraining` is set (`raidAIFireAsync` counts the start in `raidAIFires` before it reads the flag), so
  no start begins behind `StopRaidAI`'s back. Tests wait for checks with `waitAISpamChecks`, which closes and cancels
  nothing, and a test that runs the drain restores the pool with `restoreAISpamPool` (`TestShutdownDrainsAISpamChecks`).
  The AI spam notice (Phase 24, `postAISpamNotice`) runs inside a worker as the last step of a delete verdict, so it adds no
  drain and no second: it returns at once once `aispamContext` is cancelled, and its pacer wait derives from that context
  with a `MaxWait` of 2 s, so the drain's 9 s and the shutdown worst case are unchanged.
- `StopChat` is the conversation pool's stop (Phase 20), a plain shutdown handler (`RegisterHandler`, the 10 s default) that
  `main.go` registers right after `DrainAISpamChecks`, so LIFO runs it before the AI spam drain. It sets `chatDraining` for good
  (a late addressed message is shed), cancels the pool's root context first (`chatContext`: every provider call, typing action
  and reply of a job derives from it, so all of them end at once; a call cut off is neither a breaker failure nor a success)
  and waits at most `chatStopWait` (2 s) for `chatJobs`, logging one warning when the wait runs out. A reply cut off is lost and
  nothing needs resuming: the transcript and the set of the feature's message IDs are written only after a reply was sent. It
  adds 2 s to the webhook-mode worst case, which is now 70 s (HTTP stop 10, conversations 2, AI spam 10, raid AI 2, raid posts 3,
  lockdown 6, staff actions 31, member requirements 3, deletion worker 3) against the enforced 60 s budget: the cut described
  under `StopDeletionWorker` comes 2 s earlier and costs no correctness. Brief jobs (`/unrollshort`, `/unrolllong` and `/judge`) join the same stop with no
  new drain, handler registration or second: they are counted in `chatJobs`, refused while `chatDraining` and derive from
  `chatContext`, so a brief or verdict cut off is lost with nothing to resume (its one budget unit stays spent), and the 70 s worst
  case and `stop_grace_period: 75s` are unchanged. The message log watcher starts no job and needs no stop. `TestShutdownEndsChat`
  proves it: a job inside a hung provider call is ended inside the wait, sends nothing, writes no memory, and a later message starts
  no job; `TestShutdownEndsChatBriefs` proves the same for a brief (and that a later `/unrollshort` starts no job and spends no
  budget); a test that runs the stop restores the pool with `restoreChatPool`. Phase 31's reaction handler (`LoadPresence`,
  `handleReaction`) joins `StopChat` the same way — tracked in `chatJobs`, refused while `chatDraining`, and bounded by a 3 s context per sub-feature
  derived from `chatContext()` — adding zero shutdown drains and keeping the 70 s webhook worst case and `stop_grace_period: 75s`
  unchanged (`TestShutdownEndsPresenceReaction`). Phase 32's contextual AI emoji reaction worker lane (`chatPresenceQueue`, 2 workers,
  cap 32, launched inside `chatEnsureWorkers()` in `chat_run.go`) shares `chatJobs`, `chatDraining`, and `chatContext()` under `StopChat`
  with zero new shutdown drains and zero `main.go` changes, keeping the 70 s webhook worst case and `stop_grace_period: 75s` unchanged
  (`TestShutdownEndsChatReact`).
- `StopRaidAI` is a drain registered after DB-close as well, through `RegisterRaidAIDrain` (`raidAIStopWait`, 1 s, plus
  grace), in `main.go` right after `RegisterRaidPostsDrain`. Shutdown is LIFO, so it runs after `DrainAISpamChecks`
  (whose verdicts can start lockdowns) and before `StopRaidPosts` (a start can post a notice) and the database close. It
  sets `raidAIDraining`, cancels the raid AI pool's context first (`raidAIContext`: every provider call of a raid-only
  check derives from it, so all of them abort at once, and a check cut off is no verdict, never a breaker failure), then
  waits at most 1 s for `raidAIJobs` and `raidAIFires` to go idle, logging one warning when the wait runs out. Queued
  jobs are dropped as no verdict. A lockdown start still running after the wait is cut off with the process and leaves at
  worst an unconfirmed row that the lockdown worker settles.
- `StopAdminIndexSweeper` is a plain shutdown handler (`RegisterHandler`, the 10 s default, no drain registration)
  that `main.go` registers right after the staff sweeper's stop, so LIFO runs it after `StopStaffActions` (it never takes
  from that drain's 31 s) and before the database close. It cancels the loop and waits for it. It returns at once because
  every Telegram call of a sweep derives from the sweep context (`adminIndexPacedClient` paces and bounds each request
  from it), and the one roster write in flight is bounded by that same context. A cycle cut off by the cancel releases
  its lock by compare-and-delete on its own owner token (`releaseAdminIndexSweepLock`), so a restarted replica's first
  cycle is not skipped for an hour; a finished cycle, and one ended by a second 429, keeps the lock until its TTL.
- `StopDeletionWorker` is a plain shutdown handler (`RegisterHandler`, the 10 s default, no drain registration and no
  `RegisterHandlerWithTimeout`) that `main.go` registers right after the admin index sweeper's stop and before
  `RegisterMemberReqDrain`, with `StartDeletionWorker` in `postInit` right after `StartLockdownWorker`. LIFO runs it after the
  staff actions drain and the member requirements drain and before the admin index sweeper stop and the database close. It
  cancels the deletion root context (`cancelDeletionContext`: the loop, every Telegram call of a cycle and every inline
  delete derive from it) and waits at most `deletionWorkerStopWait` (3 s, an internal wait under the 10 s default), logging
  one warning when the wait runs out. It adds 3 s of allowance: in webhook mode the worst case of the drains up to and
  including it is 68 s (HTTP stop 10, AI spam 10, raid AI 2, raid posts 3, lockdown 6, staff actions 31, member requirements
  3, deletion worker 3) against the enforced 60 s budget, so when every earlier drain runs to its limit the staff drain is
  cut short and the deletion stop and every handler after it in LIFO order, the database close included, are cut, and the
  process exits with code 1 inside `stop_grace_period: 75s`, before SIGKILL; in polling mode the updater's extra 10 s moves
  the cut earlier. This costs no correctness: every row resumes from the database, and a cycle cut off leaves its rows
  pending (or claimed, until the 2 minute stale release), because the unfinished rows are released free on a context
  detached from the cancelled run (`TestShutdownEndsDeletionWorker`). It also stops the member self-destruct batcher
  (`memberDeleteStop`, Phase 17): it sets the draining flag (later offers are shed), asks the batcher for one final
  flush bounded to 2 s (`memberDeleteFinalFlushWait`) on a context detached from the cancelled root, and waits for the worker
  and the batcher under that one 3 s timer, so the stop adds no new drain, no handler registration and no allowance: the 68 s
  figure and `stop_grace_period: 75s` stand unchanged. A flush cut off loses only entries that were never queued, whose
  messages stay (`TestShutdownEndsMemberDeletionBatcher`).
- The private copy jobs of event messages (`pmCopyJobs`, `event_message_pm.go`) have no drain and no flag: a restart cuts
  off the copies in flight (best effort, like the federation fan-out), so the 68 s worst case and `stop_grace_period: 75s`
  are unchanged and `main.go` registers nothing for them.
- Phase 26 adds no drain: the escalation ladder's resolver (`escalate`) starts no goroutine and the offence count runs inside the
  calling handler under its own 2 s context, so the worst case above and `stop_grace_period: 75s` are unchanged.
- Phase 27 adds no drain: manual command defaults (`manualDefaultsFor`), reason shortcut expansion (`expandManualReason`) and
  appeal link lookup (`manualAppealURLFor`) start no goroutine and run inside the calling handler under bounded 2 s contexts,
  so the worst case above and `stop_grace_period: 75s` are unchanged.
- Phase 28 adds zero goroutines and zero shutdown drains: `advThresholdsFor` (`xenobot/modules/advthresholds.go`) runs synchronously
  under a bounded 2 s context via the `skipLocal` Redis cache (`chat_advanced_thresholds:<chat>`), so the 70 s worst case and
  `stop_grace_period: 75s` are unchanged.
- Phase 29 adds zero goroutines, zero handler groups, and zero shutdown drains: Plain tone (`msgs.Options.PlainTone` read inside the
  existing `eventMessagesLookup` under `event_messages:<chat>` in `skipLocal`) and Copy Settings (`applyCopySettings`, one-time Redis
  confirmation tokens under `xenobot:settings:copy:<token>`) run synchronously inside the calling handler under bounded contexts, so the
  70 s worst case and `stop_grace_period: 75s` are unchanged.
- Phase 30 adds zero goroutines, zero handler groups, and zero shutdown drains: `BackupModuleMessages` (`"messages"`),
  `eventmsg.ReplaceAllValidatedTx`, the shared backup apply helpers in `xenobot/modules/backup.go`, cross-replica Redis backup tokens
  (`xenobot:settings:backup:import:<token>` and `xenobot:settings:backup:reset:<token>`), and the private Backup settings page `ba` (reusing
  the existing typed-reply door at group `1`) run synchronously inside the calling handler under bounded contexts, so the 70 s worst
  case and `stop_grace_period: 75s` are unchanged.
- Featherless AI support (conversations, briefs, `/judge`, raid image checks, AI spam-name rule) and multimodal attachment recognition
  (`chat_media.go`, image documents in `raid_ai_media.go`) add zero goroutines, zero handler groups, and zero shutdown drains: every
  provider call and Telegram media download runs inside the existing `StopChat`, `StopRaidAI`, or `StopMemberReqJobs` pool under its
  derived context, so the 70 s worst case and `stop_grace_period: 75s` are unchanged.
- Phase 33 (Smarter Static Reactions, Highlights Archive, Cat-Sticker Micro-Triggers, and Backup Parity) adds zero goroutines,
  zero new handler groups (reusing group `8` in `reactions.go`, group `0` `NewReaction` + `/setarchive`/`/unsetarchive` via
  `helpers.NewBotCommand` and group `11` `captureSetArchiveForward` in `presence_reactions.go`/`presence_archive.go`), and zero
  shutdown drains (`handleReaction` joins `StopChat` via `chatJobs`/`chatDraining`/`chatContext()`), keeping the `70 s` webhook
  worst-case shutdown and `stop_grace_period: 75s` unchanged.
- Phase 34 (Room-Aware Conversations and Frictionless Catch-Up) adds zero goroutines, zero handler groups, and zero shutdown
  drains: the silent `✍` PM brief routes from group `0` `handleReaction` (`presenceHandlePMBrief`) into `chatBriefQueue` under
  `StopChat` (`chatJobs`, `chatDraining`, `chatContext()`), keeping the `70 s` webhook worst-case shutdown and
  `stop_grace_period: 75s` unchanged.
- Phase 35 (Interactive Group Toys) adds zero goroutines outside `StopChat`, zero new message handler groups
  (`handlers.NewPoll(poll.All, chatModule.handlePollUpdate)` sits at group `0` in `LoadPresence`), and zero shutdown drains (both
  the shared `chatToyQueue` worker lane and `handlePollUpdate` join `StopChat` via `chatJobs`/`chatDraining`/`chatContext()`,
  proved by `TestShutdownEndsChatToys` and `TestShutdownEndsInspect`), keeping the `70 s` webhook worst-case shutdown and
  `stop_grace_period: 75s` unchanged.
- Phase 36's per-member memories add zero shutdown drains, zero handler groups and zero `main.go` changes: the writer lane
  (`chatMemoryQueue`, one worker, capacity 16, started inside `chatEnsureWorkers()`) shares `chatJobs`, `chatDraining` and
  `chatContext()` under `StopChat`, so a note cut off at shutdown is simply not written and nothing needs resuming, keeping the
  `70 s` webhook worst case and `stop_grace_period: 75s` unchanged (`TestShutdownEndsChatMemory`).
- Phase 37's chime-ins add zero shutdown drains, zero handler groups, zero commands and zero `main.go` changes: the lane
  (`chatChimeQueue`, one worker, capacity 8, started inside `chatEnsureWorkers()`) and the question timer
  (`chimeQuestionFire`) share `chatJobs`, `chatDraining` and `chatContext()` under `StopChat`, so a line cut off at shutdown is
  simply not posted, a question timer that fires while the process drains queues no job, and nothing needs
  resuming, keeping the `70 s` webhook worst case and `stop_grace_period: 75s` unchanged (`TestShutdownEndsChatChime`).
- Phase 38's follow-up loop (`StartFollowupWorker`, `chat_followup_worker.go`) is started in `postInit` right after `StartDeletionWorker`; its context derives from `chatContext()`, so `StopChat`'s cancel ends it, and every row it processes is counted in `chatJobs` (refused while `chatDraining`), its record writes running on `context.WithoutCancel` with a 5 s bound. The lore lane (`chatLoreQueue`, one worker, capacity 4, inside `chatEnsureWorkers()`) shares the same three. Zero new drains, handler registrations or allowance: the `70 s` webhook worst case and `stop_grace_period: 75s` are unchanged; a row cut off stays claimed until the 10-minute stale release (`TestShutdownEndsFollowups`, `TestShutdownEndsChatLore`).
- Deploy manifests set `AUTO_MIGRATE=true`; the code default is `false`. Never call `gorm.AutoMigrate` in production code.
- The Turnstile web captcha is configured in `main` (`registerCaptchaWeb`) when `config.AppConfig.CaptchaWebConfigured()`
  holds: all four of `CAPTCHA_WEB_BASE_URL`, `TELEGRAM_MINI_APP_SHORT_NAME`, `TURNSTILE_SITE_KEY` and
  `TURNSTILE_SECRET_KEY` (some but not all stops startup, and the secret is registered with `logredact`). `main` builds
  the page's string tables from `i18n.StringTable(captchaweb.PageLanguages, captchaweb.PageKeys)` (a missing or empty
  key in any of the languages, with no fallback to English, is fatal), installs the runtime with `modules.ConfigureCaptchaWeb` (`StartNotReady` true, `TrustedProxies` from
  `CAPTCHA_WEB_TRUSTED_PROXIES`, a bad entry stops startup) and mounts `modules.CaptchaWebRoutes()` (`/captcha`,
  `/captcha/verify`, `/captcha/health`) through `Server.Handle` before `Start`. The patterns carry no method on purpose: a
  Go 1.22 method pattern makes the mux answer a wrong method itself with a bare text 405 that has none of the headers
  below, so each handler checks its own method (`Handler.Verify`: POST; `Handler.Health` and the page: GET and HEAD) and
  answers 405 with `Allow`, `Cache-Control: no-store` and `X-Content-Type-Options: nosniff` (a JSON body on verify and
  health). `/captcha/` is a 404. A test drives all of it through a real `http.ServeMux` and `httptest.Server`. With the
  settings unset none of the three routes exists. Without Redis the runtime is not installed (the challenges live in
  Redis), `main` logs one warning, no route is mounted and Turnstile groups get the math captcha. The verify route
  answers 503 retry, and the health route 503, until `modules.MarkCaptchaWebReady` at the very end of `postInit`
  (polling mode starts the HTTP server before the modules load, D-30). No new shutdown drain is added: the HTTP server's
  own `Stop` runs first and a web pass's finish joins `StopCaptchaLifecycle`. The captcha routes share the port with
  `/metrics`, `/db_metrics`, `/health`, pprof and the webhook, so `modules.CaptchaWebStartupWarnings` makes `main` warn
  when `METRICS_AUTH_TOKEN` or `CAPTCHA_WEB_TRUSTED_PROXIES` is empty, and the owner's public proxy must forward only
  `/captcha` and `/captcha/*` (D-31; the bot enforces no path allow-list). With `METRICS_AUTH_TOKEN` set, `/metrics`,
  `/db_metrics` and `/debug/pprof/` all need it as a bearer token (`requireMetricsAuth`). `/health` asks Redis with `PING`
  (it writes no key) and, with `DISABLE_CACHE=true`, is not unhealthy when there is no Redis.

## Handlers

- Group numbers are execution order: `-10` captcha sweeper · `-9` forward blocklist watcher (the only handler of the group, never ends an update; see the `StaffForwardBlock` bullet) · `-8` member deletion (two handlers: the edit handler and the self-destruct watcher, a `handlers.NewMessage(message.All, ...)` with no setter; neither ends an update, see the `MemberDeletion` bullet) · `-7` lockdown join guard (it also counts the join surge
  before it reads the lockdown) · `-6` fed-ban · `-5` service message deletion watcher (the only handler of the group, never ends an update, `SetAllowBot`; a deletable service type is deleted now or queued by the group's stored rule) · `-4` raid flood counter (counts everything but slash-prefixed texts, never ends an update; there is no
  antiraid handler any more) · `-3` staff watchers (chat-migration re-key; later ownership and bot health) · `-2` admin-cache (`my_chat_member` only) and the member requirements watcher (supergroup messages only, the only message handler of the group, `ext.ContinueGroups` on every path; never add another message handler to group -2) ·
  `-1` users tracker (records real users only: no `sender_chat`, no non-positive ID, no Telegram service account, `trackableUser`) · `0` commands/help/greetings and `LoadPresence`'s `handlers.NewReaction(reaction.All, presenceModule.handleReaction)` plus `handlers.NewPoll(poll.All, chatModule.handlePollUpdate)` (non-message updates; neither contends with message handlers and `CommandDeletionProcessor` returns immediately when `ctx.Message == nil`; `"message_reaction"` and `"poll"` are subscribed in `config.AppConfig.AllowedUpdates`, rolling deploys must terminate all v1.2 replicas before final `getWebhookInfo` verification, and `"message_reaction_count"` must never be added) · `1` settings typed-reply door (private messages only;
  `ext.ContinueGroups` for anyone with no wait and no marker, consumes and ends the update otherwise) · `2` raid AI candidate watcher (hands a new member's suspicious
  item to the raid AI pool, never ends an update) · `3` aispam · `4` antiflood · `5`/`6` locks · `7` blacklists ·
  `8` reports+reactions (the `@admin` watcher, `reportWatch`, returns `nil` after reporting so groups 9 to 12 still run; `checkReactions` in `reactions.go` gates with `presenceMessageAllowed` + lazy `presenceIsLockedDown` and sets `ctx.Data[presenceStaticReactedKey] = true` on a static or cat-sticker reaction) · `9` filters · `10` pins · `11` log-channel (including `captureSetArchiveForward` for `/setarchive` forwards) · `12` late raid flood counter (slash-prefixed texts only; keep it
  after every group that can end a slash text) · `13` conversation watcher (the Chat module, the only handler of the group; handles no command,
  ignores slash texts and ends no update, which is why it may come after group 12; handles `@mention`/reply addressing and
  opt-in vocative prefix addressing via `chatprompt.ParseVocativePrefix` mutually exclusively with `chatReactWatch`, which
  respects `ctx.Data[presenceStaticReactedKey]` and performs zero operational Redis I/O when `EnableChat` is false or
  `chat_presence.ai_react_mode == "off"`; see the `Chat` and `Presence` bullets) · `14` message log watcher (the Chat
  module, the only handler of the group; sees new messages and edits of real members, ends no update; after recording a new message it runs the lore gate (Phase 38), see the `Chat` bullet).
- gotgbot stops a group at the first matching handler. Watchers return `ext.ContinueGroups`; commands return
  `ext.EndGroups`. A group-0 watcher returning `nil` silently kills every later group-0 handler.
- Modules register in `init()` via `RegisterLegacyModule(name, priority, load)`. Use a unique name; duplicates are
  dropped silently. Priority sets load order and group-0 precedence; `LoadHelp` loads last.
- New commands use `helpers.WrapCommand(dispatcher, CommandDescriptor{...}, handler)`. Set `Disableable: true` for any
  command chats may disable, and make its handler check the name it was registered under (`helpers.CheckDisabled` or
  `chat_status.CheckDisabledCmd` with that name; `Disableable` itself only adds the name to the list): `/disable`
  accepts every name in the list, so an unchecked name is a silent no-op (`TestDisableRefusesNamesThatHaveNoCheck`).
  `/blocklists` checks its own name and then `blacklists`, so disabling either silences the alias. Do not add replies for failed checks; the pipeline sends them. Every command handler,
  wrapped or raw, is built by `helpers.NewBotCommand` (`xenobot/utils/helpers/command_registry.go`), which records the
  lower-cased name and returns the library's own command handler (so routing is the library's) with one change to its
  response: an automatic forward (`helpers.IsAutomaticForward`: `is_automatic_forward`, or the Telegram service account
  777000 posting on behalf of a chat) returns `ext.ContinueGroups` at once, with no reply and no I/O, so a linked
  channel's post never runs a command, whatever it says (777000 is in `tgAdminList`, which every admin predicate counts as
  an administrator of every chat; `TestAutomaticForwardRunsNoCommand`, `TestIsAutomaticForward`). A watcher that judges a
  sender's authority checks `helpers.IsAutomaticForward` itself (`bindSetLogForward` does). Command
  deletion reads the registry through `helpers.IsBotCommand`, so only a command this bot registers is ever deleted.
  `WrapCommand`'s `register` and `MultiCommand` go through it, and `TestNoRawNewCommand` (a `go/parser` walk of `xenobot/`
  and `main.go`, tests excluded) fails on any other construction of the library's command handler. Never call
  `handlers.NewCommand` or build a `handlers.Command` literal outside that file.
- Anonymous admins bypass `WrapCommand`. Admin commands that must work for them also need
  `RegisterAnonymousAdminHandler` + `anonPipelineHandler`. After the proof tap, `verifyAnonymousAdmin` swaps the callback
  update for a message update carrying the cached command and points `EffectiveChat` at that command's chat, so the
  re-entered command, the `RequiredChecks` that `anonPipelineHandler` re-runs, and `PermissionResponder` see the
  command's chat as if the admin had sent it, with the tapper as the sender. `verifyAnonymousAdmin` refuses the tap as
  an invalid request, deleting and running nothing, unless the callback's `c`, the proof button's chat and the cached
  command's chat are the same chat. The cached command (`xenobot:anonAdmin:<chat>:<message>`, 20 s) is the message as JSON
  bytes, written by `chat_status.StoreAnonAdminCommand` and read by `chat_status.LoadAnonAdminCommand` (gotgbot's own
  unmarshalers, so a reply to a forwarded or pin service message survives; msgpack of the struct could not decode its
  interface fields). A value that does not decode, the old msgpack format included, and a decoder panic read as an
  expired button. Rolling deploy: a replica on older code reads the new value as expired too (a 20 s window). The tap
  answers the callback query exactly once on every path (`answer` in `verifyAnonymousAdmin`, with a deferred empty
  answer for the expired, failed-delete and other text-less paths, and an empty answer before a command runs). The
  command name is read as gotgbot's matcher reads it (`botCommandName`: first field up to any whitespace, lower case,
  this bot's `@suffix`), so `/Ban` and `/ban` followed by a newline find the registry. A name with no registered
  re-entry (`hasAnonymousAdminHandler` false, e.g. `/filter`) is answered with the alert
  `bot_updates_anon_unsupported_command`, the prompt stays deleted and nothing runs. `kick`, `dkick`, `purgefrom` and
  `purgeto` are registered for re-entry like their siblings. A permission check that sends the proof prompt marks the
  update (`chat_status.AnonProofPrompted`, in `ctx.Data`), and `PermissionResponder.Respond` sends nothing for a marked
  update, so the prompt is the only reply; a prompt that failed to send marks nothing. `chat_status.CheckAnonymousAdmin`
  is that decision for a raw command that judges its own sender.
- The `StaffActions` module (priority 65) registers raw interceptors, built through `helpers.NewBotCommand`, at group 0 ahead of Bans (70)
  and Mutes (80), looping over a table so the docs generator skips them. Outside a Staff Group they return
  `ext.ContinueGroups` with no reply, write or Telegram call. When the cached Staff Group gate cannot be read
  (`staff.GetStaffGroupE` returns an error) the interceptor answers `staff_act_abort_check_failed` and ends the update
  instead of falling through to the per-group command (STF-07). They are a documented exception to the `WrapCommand`
  rule, because `BuildCommandContext` replies to sender-less updates, and they have no anonymous-admin re-entry.
- Handler methods use value receivers on `moduleStruct`.
- The bot's name in visible text is Xenobot-72, written in Latin letters in every language and never declined. Identifiers
  across the repository use Xenobot-72 naming consistently (`github.com/uasneppy/Xenobot-72`, `xenobot/`, `xenoerrors`,
  `xenobot:` Redis/lock/callback prefixes, `xenobot_*` Prometheus metrics, `XENOBOT_TEST_*` env vars, `OTEL_SERVICE_NAME`
  default `xenobot-72`, and locale key `help_button_add_xenobot`). Help screens
  carry no link to a third party (O-02): the `/about` keyboard is three rows (about, configuration, back), the `/start` keyboard keeps
  the add-to-chat URL button alone in its row, `/start` appends no news line, the thanks-for-adding message has no creators plug and
  `genFullLanguageKb` is only the language buttons. `/donate` stays registered and its text says the bot has no donation page.
  New exports write `bot_name` Xenobot-72 (`NewBackupFormat`); `BackupFormat.Validate` only requires a non-empty name and must never
  compare it with a constant, so exports made under an earlier bot name keep importing (`TestBackupImportToleratesEarlierBotName`).
- The forward blocklist watcher (`staff_forwardblock_watch.go`, quick task 261113-tjj) is registered by `LoadStaff` at group
  `-9` (`staffForwardBlockGroup`, the only free group below 12) through `handlers.NewMessage(forwardBlockFilter, ...)` with no
  setter (new messages only: no edits, channel posts or bot senders), and is the only handler of that group, so never add a
  second one there. `forwardBlockFilter` is the nil check `msg.ForwardOrigin != nil`. The watcher is a value-receiver method
  of `moduleStruct` whose result is a named value preset to `ext.ContinueGroups` with `defer error_handling.RecoverFromPanic`
  first, so no path and no recovered panic returns `nil` or ends an update: the raid flood counter, the users tracker, later
  groups and the blacklist watcher still see the message (a forward that a blacklist word also matches can be acted on by
  both). It starts no goroutine, writes nothing to Redis and adds no shutdown drain. The order is cheapest first, each step
  returning before the next: the chat type (group or supergroup); `forwardBlockSourceOf` (pure: the chat ID of a `channel`
  origin's `Chat`, or of a `chat` origin's `SenderChat` when that is a message an anonymous administrator of a group posted,
  only for type channel, supergroup or group with a negative ID; a `user` or `hidden_user` origin has no chat and stops here,
  so a plain member's message forwarded from a group can never match); `staff.GetLinkOfGroup` (the cached gate, the first I/O,
  one Redis `GET` because its key is in `skipLocal`; an unlinked group and the Staff Group itself have no link and stop here);
  `staff.GetForwardBlockRules` of the link's Staff Group (one cached read; an error logs through a gate and acts on nothing,
  a source not in the list stops); the pure sender shape (`raidFloodSenderCounts`: no `sender_chat`, so anonymous admins,
  channel identities and the group itself are out, no automatic forward, no Telegram service account, not the bot, plus
  `IsBot`); `memberDeletionExempt` (approved, creator or administrator, and an approvals or admin read that cannot be
  answered are all exempt: unknown never acts; its failure lines carry the MemberDeletion label, accepted; never
  `IsUserAdminForUpdate`, `IsApprovedForUpdate` or `chat_status.IsUserAdmin`, which read a failed lookup as negative);
  `chat_status.IsBotAdmin` (a bot that is not an administrator does nothing and logs one gated line); the live authority step
  `forwardBlockAuthorized`; then `forwardBlockEnforce`. The authority step reads `staff.GetLinkOfGroupFresh` and requires a
  link that still names the cached link's Staff Group, then consults the memo (`forwardBlockAuthMemo`, per group, holding the
  link row ID, the Staff Group ID and an expiry of `deletionNow()` plus `forwardBlockAuthMemoTTL`, 60 s) and on a miss runs
  `recheckLink` with a fresh `newStaffOwnerPass()` (a live `CheckOwner` of both chats): only `staffRecheckOK` acts and only it
  is remembered, so a failed fresh read, a link of another Staff Group, a link whose maker no longer owns both groups
  (`staffRecheckRemoved`, which also unlinks), a link already gone and an unknown answer delete and punish nothing, and a link
  row that was removed and made again (a new ID) is asked about again. The memo and the latch below are in-process,
  mutex-guarded tables bounded at `forwardBlockStateMax` (10,000): a full table forgets its expired entries and, when none can
  be forgotten, records nothing (the memo then re-asks, the latch then refuses the punishment, the safe direction). The
  enforcement deletes first through `helpers.DeleteMessageWithErrorHandling` when the cached `CanBotDelete` holds, then
  applies the list's action only when the cached restrict right holds for mute, kick and ban (warn needs none) and the
  per-member latch (`forwardBlockPunished`, key (group, member), `forwardBlockPunishWindow`, 60 s, claimed in one
  check-and-set) grants it, so an album of blocked forwards deletes every item and punishes the member once, and a later
  forward after the window punishes again. Inside that latch the mute, kick and ban are resolved through the linked group's escalation
  ladder (`escalate`, source `fwdblock`, see the Escalation ladder bullet), so with the ladder on the step replaces the list's action in
  that group (`forwardBlockPunishmentOf`, `forwardBlockPunishTimed` for a timed step) and with it off the list's action applies as below. The actions: `none` is the delete alone, `warn` is `warnsModule.warnThisUser` with
  `warnSourceAuto` (the sentinels `ext.EndGroups` and `ext.ContinueGroups` ignored, as `blacklistWatcher` does), `mute` is
  `RestrictChatMember` with `MutedPermissions` and no end date, `kick` is `kickMember`, `ban` is `BanChatMember` with no end
  date; after mute, kick and ban the punishment calls `forwardBlockNotice(b, ctx, userID, p)` with the punishment as applied (an `autoPunishment`; the
  action word `"mute"`, `"kick"` or `"ban"`, or a ladder's timed step with its end date), which posts the `fwdblock` event through the event message engine (`postEvent`, Phase 23
  plan 23-04): a group's stored forward blocklist message replaces the default, which is the existing
  `blacklists_bl_watcher_{muted,kicked,banned}_user` template with the member's mention and the reason
  `staff_fwdblock_reason`, in the group's language; both are queued as `bot:punish_auto` (the blacklist's site and reply,
  `listNoticeSite` and `listNoticeReply` in `event_message_auto.go`). `forwardBlockNotice` lives in `forwardblock_notice.go`
  and not in a `staff*` file, because the notice is a linked group's own message, `TestMemberDeletionExcludedMessages`
  forbids any deletion producer in a staff file and `TestPMCopyCallers` forbids `postEvent` in one; the watcher reaches the
  engine only through that file and `warns.go` (D-30). The reason and the notices, default or custom, name neither the
  source nor the Staff Group: the site holds only the fixed reason and the member, so no placeholder can add them (D-31,
  `TestEventMessageForwardBlock`).
  A sender_chat channel identity or an anonymous admin posting a blocked forward is exempt: a stated limit. The two action
  vocabularies are one set (`TestForwardBlockVocabulary`); `blacklistWatcher`'s own action switch (since plan 26-05 in
  `blacklistPunish`) is not shared with it. `forwardBlockNotice(b, ctx, userID, action)` hands the shared reply
  `autoPunishment{Action: action}`, so its notices of a plain mute, kick or ban are byte-identical.
- The `ServiceDeletion` module (priority 242, `deletion_service.go`) registers the service message deletion watcher
  at group `-5` (`serviceDeleteGroup`) through `handlers.NewMessage` with `SetAllowBot(true)`, the only handler of that
  group, so never add a second message handler there that ends an update. The watcher's result is a named value preset to
  `ext.ContinueGroups` (a recovered panic cannot return `nil`) and it returns it on every path. Its order, cheapest first:
  a message in a group or supergroup, `deletionServiceKindOf` (one of the deletable service types), for joined and left only
  a bot sender (`ctx.EffectiveSender.IsBot()`: `cleanService` accepts no bot, so a join or leave a bot caused is the
  watcher's and every other sender's is `cleanService`'s, never both; an anonymous admin has `sender_chat` set and is not a
  bot, a message with no sender is handled by neither path), then `deletionRuleFor` (the cached rules read; joined and left
  also the shared flag through `deletionFlagLookup`; an error deletes nothing) and `deletionAct`. `cleanService` (group 0)
  keeps join processing and deletes only after it, with the same effective rule of D-02 (flag off is Keep even with a stale
  row, flag on with no row is delete now, flag on with a row is a queue row at the message date plus the delay), never
  returns a delete error and always ends with `ext.EndGroups`. Join and leave cleaning (`/cleanservice`) does nothing inside a
  Staff Group, because `deletionAct` refuses every deletion there (D-18, DEL-07): a Staff Group with the flag on keeps its join
  and leave service messages, which is a change from before Phase 16.
- Command deletion (`command_deletion.go`, Phase 17, DEL-03): `modules.CommandDeletionProcessor` wraps
  `tracing.TracingProcessor` in `newConfiguredDispatcher` (`Processor: modules.CommandDeletionProcessor{Inner:
  tracing.TracingProcessor{}}`). After every handler group of an update has run it deletes a member's command (an admin's
  included) when the chat stores `member:commands` as 0; a stored value other than 0 is Off. A command is a message
  gotgbot's matcher hands to a name `helpers.IsBotCommand` knows: `botCommandName` mirrors the library's `checkMessage`
  (bare or `@thisbot`, case-insensitive, caption and entity-less forms included; `@otherbot`, an unregistered word, an
  edit, a private chat, a bot, a `sender_chat`, a Telegram service account and the bot itself never), and
  `TestBotCommandNameMatchesGotgbot` proves it against the library's own `Command.CheckUpdate`. The wrapper reads
  `ctx.Update.Message` and `ctx.EffectiveSender` after `Inner` returned (an anonymous-admin tap replaces `ctx.Update`),
  uses a fresh context and never `tracing.UpdateContext` (the tracing processor cancels its own context when it returns
  in polling mode), deletes through `deletionAct` with delay 0 (so the delete-right latch, the Staff Group refusal, the
  deletion pacer and the due-now fallback apply) and has no defer around `Inner`: a handler panic that reaches the
  dispatcher skips the delete. No reply path is edited (handlers reply inside the update, the delete follows it) and it
  adds no handler group; it is the one documented place that acts after the dispatcher's groups. Its limits (plan 17-04,
  `TestCommandDeletionAnonymousAdmin`, `TestCommandDeletionSenders`, `TestCommandDeletionRefusedAndFailed`,
  `TestCommandDeletionStaffGroupNeverTouched`): an anonymous admin's command is deleted only from the re-entered update
  after the proof tap, in the order proof message deleted, the command's own effect and reply, the command message
  deleted, and it stays when nobody taps; one that needs no proof stays because its sender is the group, and in a group
  whose AnonAdmin setting is on an anonymous admin's command runs at its first update with `sender_chat` set, so the wrapper
  skips it and that command message stays: the stated limit of D-34 and owner confirmation A17-2, deferred because the
  wrapper cannot tell a fully handled anonymous command from a proof prompt. A command refused by a check (not an admin,
  disabled, wrong chat type, bot not an administrator) or failed with an error is deleted after its answer, `/cancel` in
  the group too. A held member's command (deleted at group -10) or a fed-banned user's, and a command a handler already
  deleted (`/del`), cost one refused delete call that is dropped quietly with no row and no message ID in the log. A Staff
  Group is never touched, and a failing Staff Group read deletes nothing (`deletionAct`). The bare-name race with another
  bot that handles the same word is accepted and is a live check. `TestCommandRepliesStayInsideTheHandler` guards that no
  goroutine in `xenobot/modules` replies, so no handler can reply to a command after the wrapper deleted it. The guard resolves
  calls by plain function name and by the caller's own receiver only (no type information), so a reply reached through
  another object's method is outside what it sees. Plan 17-11 reviewed that limit with a throwaway scan that followed every
  selector call by bare name: it found three candidates and none is a real reply after a delete. Two are the method name
  `start` (`raidPostTracker.start` in `raid_trigger.go` against `start` in `help.go`) and the third is the Staff Group run's
  coordinator, whose replies go to a Staff Group, which no member rule ever deletes in. The allow-list stays empty.
- The `MemberDeletion` module (priority 243, `member_deletion.go`, Phase 17, DEL-04) hosts the member message rules that need
  a handler of their own, at handler group `-8` (`memberDeleteGroup`, free before: the groups in use were -10, -7 to -1 and 0
  to 12; it runs after the captcha hold and before the lockdown join guard). It holds two handlers: the edit handler,
  `memberEditedHandler`, a raw `ext.Handler` whose `CheckUpdate` is `ctx.EditedMessage != nil` and nothing else (never a
  `handlers.NewMessage` with edits allowed, so a new message never reaches it), registered by `LoadMemberDeletion` with
  `AddHandlerToGroup`, and the self-destruct watcher (below), in the same group, which is safe because neither handler ever
  ends an update: gotgbot moves to the next handler of a group only on `ext.ContinueGroups`, and the edit handler's result is a
  named value preset to it with `defer error_handling.RecoverFromPanic`, so a recovered panic cannot return `nil` (which would
  leave the group and skip the sibling) and no path returns `ext.EndGroups`. It is the first handler of the bot that consumes
  edits: antiflood, locks, blacklists and aispam still see new messages only. The order is cheapest first and does no I/O before
  the rule read: the chat is a group or supergroup; the sender's shape through `raidFloodSenderCounts` (no `sender_chat`,
  automatic forward, service ID or the bot itself), not a bot (`ctx.EffectiveSender.IsBot()`) and no `via_bot`; the pure
  `memberEditDue`; the stored `member:edited` grace through `deletionRulesLookup` (only one of the five presets counts, any
  other stored value, a hand-written 45 included, is Off, and an unreadable rule deletes nothing); the shared exemption
  `memberDeletionExempt`; the pending captcha; then `deletionAct` with kind `member:edited`, delay 0 and `SentAt` the message's
  own date (so the delete-right latch, the Staff Group refusal that fails closed, the deletion pacer and the due-now fallback
  apply as for every kind). Unknown never deletes (D-33): the exemptions are tri-state and a lookup that fails keeps the
  message. Approvals go through `memberDeletionApprovedLookup` (default `approvals.IsUserApprovedContext`; approved or an
  error is exempt, never the cached predicate that turns a failed load into "not approved"), administrators through
  `memberDeletionAdminStatus` (the cached admin list when it knows; otherwise, behind the semaphore `memberDeletionAdminSlots`
  (8, a full one answers unknown at once and never waits) and under `memberDeletionAdminTimeout` (3 s), the list is warmed once
  through the shared loader `cache.LoadAdminCache` (`memberDeletionAdminWarm`, one `getChatAdministrators` per chat however many
  messages arrive, then every later message is answered from the cache) and read again, and only when the cache still cannot say
  is one live `getChatMember` made through the seam `memberDeletionMemberLookup`; the warm is skipped while the cache holds any
  entry (a negative one included) and for `memberDeletionWarmBackoffFor` (30 s) after a load that stored nothing, so an incident
  costs one load per chat per window and never one per message; creator and administrator are admins, member, restricted,
  left and kicked are not, and an error, a 429, a 5xx, a timeout, an empty or unrecognised answer or a full semaphore is
  unknown, which is exempt). The failure lines of this file (a saturated admin check, an unknown admin status, approvals or
  captcha state) go through `memberDeletionWarnf` and one hourly per-chat gate per kind of line (`memberDeletionWarnGates`, the batcher's
  `memberDeleteWarnGate` type, so one kind never hides another), so a busy group in an incident logs one line of each kind per
  chat per hour, and the pending captcha explicitly for edits (`memberEditPendingCaptcha` through the member requirements' two
  captcha seams: an attempt or any read error is pending). It never uses `antifloodModule.userIsFloodExempt`,
  `chat_status.IsUserAdmin` or `IsApprovedForUpdate` as its answer, because each reads a failed lookup as "not an admin" or
  "not approved". The self-destruct watcher reuses `memberDeletionExempt` unchanged. The handler logs by chat and user
  ID and the error class only, never a name, text or message ID. `TestMemberEditedDeletesLateEdit`, `TestMemberEditedGrace`,
  `TestMemberDeletionExemptTriState`, `TestMemberEditedKeeps`, `TestMemberEditedNeverEndsUpdate`,
  `TestMemberEditedStaffGroupNeverTouched`, `TestMemberEditedNeedsDeleteRight` and `TestMemberDeletionAdminWarm` hold it.
  The self-destruct watcher, `memberSelfDestructWatch` (Phase 17, DEL-05; a value-receiver method of `moduleStruct`),
  is registered by the same `LoadMemberDeletion` with `handlers.NewMessage(message.All, ...)` at `memberDeleteGroup` and
  no setter, so it sees new messages of real users only (no edits, channel posts or bot senders), and it arrives together
  with every exemption, the pin drop and the `/pin` hook, never before. Its result is a named value preset to
  `ext.ContinueGroups` with `defer error_handling.RecoverFromPanic`, and it never ends an update. It only offers to the
  batcher (`memberDeleteOffer`, see the batcher bullet): it never calls `deletionAct` or `deletionSchedule`, never writes
  to the database and never calls Telegram itself, and group `-5` and group `-2` gain no handler. Its order is cheapest
  first: a chat that is a group or supergroup; a `pinned_message` service message first of all, which drops the pinned
  message's pending self-destruct row (`memberDeletePinned`, the chat taken from the service message, never the nested
  object) and returns; the sender's shape through `raidFloodSenderCounts` (a `via_bot` message counts here, unlike for edits)
  and not a bot; `memberContentMessage` (false for every message `deletionServiceKindOf` recognises and for the creation and
  migration fields); the stored `member:selfdestruct` delay through `deletionRulesLookup` (only one of the six presets
  counts, any other stored value is Off, an unreadable rule queues nothing); `memberDeletionExempt` (D-33: approved, an
  approvals read that failed, an administrator and an unknown admin status are all exempt, so a read that fails keeps the
  message); then the offer of an entry with `SentAt` the message's own date and the stored delay. There is no captcha lookup
  in it, because group `-10` ends a pending member's update before this group runs (while the captcha is enabled).
- The `MemberRequirements` module (priority 241, `memberreq.go`, `memberreq_watch.go`) registers one message watcher at
  group `-2` (`memberReqWatchGroup`), through `handlers.NewMessage` with a supergroup-only filter and no `SetAllow*`
  (new messages only: no edits, channel posts or bot senders), the only message handler of that group. The member
  requirements watcher returns `ext.ContinueGroups` on every path, its result is a named value preset to it so a
  recovered panic cannot return `nil` (which would leave group 0 and kill every later group-0 handler), and it makes no
  Telegram call and no database write for a clean member beyond the pass-guarded clean predicate. Its order is cheapest
  first: the switch `memberReqEnforcementLive`, the item (`raidFloodItemKey`) and the sender's shape
  (`raidFloodSenderCounts`: no `sender_chat`, automatic forward, service account or the bot), the cached settings
  (`memberReqSettingsLookup`; an error or no rule on ends it, so an unreadable setting punishes nobody), the pure name
  rules, then for a clean member the pass value and the clean predicate and for a violator the cached admin list
  (`cachedAdminStatus`: a known admin ends it; an unknown cache goes to the job, whose live `getChatMember` decides).
  For a member with clean names in a group with a lookup rule on (the photo or the channel rule, action not Off; the AI
  rule's part is described after this one) the
  watcher reads the cached lookup verdicts first (`memberReqLookupCached`, Redis only and still no Telegram call): one
  pipelined round of single-key `GET`s of the pass key, `xenobot:memberreq:photo:<user>` (photo rule on) and
  `xenobot:memberreq:lc:<chat>` (channel rule on), then `xenobot:memberreq:sub:<channel>:<user>` only when `lc` holds a channel
  ID (`lc` reading `0`, a group with no linked channel, is nothing to verify), and `xenobot:memberreq:cna:<channel>` after it
  only when the subscription key is missing (the channel-level not-administrator fact below: the rule is inert while it is
  set, so the channel part counts as satisfied). The member is clean only when every lookup
  rule that is on has its cached positive (or the channel is inert), and then the Phase 13 clean path runs with the pass answer already read; the
  pass key is read in that same round but is never consulted without the lookup positives and never stands in for one.
  A miss, a Redis error, no Redis and an `lc` it cannot read are all "not satisfied", and then the watcher starts no job
  for a member the cached admin list knows as an administrator, for an approved member or when the approvals read fails
  (`memberReqMissExempt`, D-25: an exempt member is exempt inside the job and so never gets a positive cached, and would
  cost a job per message for ever), and otherwise hands exactly one job to the runner (below). The watcher writes no
  verdict of any kind (it never caches anything about a member, and the lookups cache only a pass, never an inert or
  unknown verdict; the one other thing they cache is the channel-level `cna` fact below, a fact about the channel and the
  bot and never about a member) and never classifies; a group with name rules only keeps its single `GET` exactly as before.
  While the AI spam-name rule is live (`memberReqAILive`: its action is not Off and the process is configured; an
  unconfigured stored value counts as Off there, or every message of every member would start a job for ever) the same
  round also reads `xenobot:memberreq:nv:<verdict key hash>`, `xenobot:memberreq:nm:<chat>:<user>` and `xenobot:memberreq:nu:<chat>:<user>`
  (`memberReqAIWatchQueue`: the canonical names and the verdict key come from pure Go, with the active `memberReqAIModel()`),
  and the AI part is satisfied only when the marker is absent and either the verdict parses and is below the bar or the
  baseline equals the current names hash (`memberReqAIWatchSatisfied`, pure: a miss, an unparsable value, NaN, an infinity
  and any Redis error are not satisfied; a marker holder is never satisfied, so a joiner whose names have a cached pass gets
  one job that records the baseline and deletes the marker from the cache with no provider call, Q3); names that are not judgeable are satisfied with no key read, and everything else is one job
  after `memberReqMissExempt`. `memberReqLookupCached` takes the names for this and its complexity is held at 18 or less by
  keeping the AI part in those two small functions. The watcher writes no verdict, baseline or marker and calls nobody.
  While the AI breaker is paused for the chat (`memberReqAIPaused`: in memory and pure, the provider-wide pause or the group's
  own) or the chat is latched (`memberReqAILatched`: the refusal latch below, in memory and pure) the watcher consults them
  (Phase 15 review WR-04 and security SEC-02, `memberReqAIOnlyPaused`): when the AI part is the ONLY reason the member
  is not satisfied (one more Redis-only read, `memberReqLookupCachedWith` with the AI rule left out, only while paused or
  latched) it starts no job and runs no clean path and returns `ext.ContinueGroups` having done nothing, so a marker holder
  costs no job and no paced live `getChatMember` per message during a pause or a latch, and the marker stays, so the first
  message after it is judged. It must not treat the AI part as "satisfied": that would take the clean path
  (`ClearHoldOnClean`) and delete the hold of a member held for an AI breach. Any other open reason (a name rule, the photo or
  channel rule) still hands a job as before (`TestMemberReqWatcherAIPaused`, `TestMemberReqWatcherAILatch`). While paused or
  latched a member whose string has a cached breach is not acted on either (the job that would punish from the cache is not
  started), and is judged by the first message after the pause or latch: the safe direction, as for the pause. The
  baseline rule is the same in both halves (SEC-01): a member whose baseline equals their names and who has no marker is
  satisfied in the watcher and passes in the job even when another account's judgement of the same string has since cached a
  breach, because the baseline is the bot's record that these names were accepted for this member (it errs toward not
  punishing, and members already in the group are checked only after a name change, as the page says); a joiner, a marker
  holder, a renamer, the held release and "I fixed it" still read the cached breach.
  The enforcement switch `memberReqEnforcementLive` is an `atomic.Bool` read only through `memberReqLive()`. It is true by
  default since the "I fixed it" handler exists (the `mreq|v1` bullet under Callbacks): `memberreq.go`'s `init()` stores
  true, and that store is the only production write of it (`LoadMemberRequirements` does not write it, because a test loads
  the module after turning the switch off and a store at load would turn it back on under that test). So the watcher and
  the join entry run in every group with a rule on, and the captcha guard reads a hold on every captcha unmute, a
  hold-read error failing closed. It stays the one switch that turns enforcement, the join entry and the guard off
  everywhere. It is atomic because goroutines a test does not own read it (the dispatcher, and the captcha lifecycle
  goroutines that reach the join entry can outlive the test that started them) and `make test` runs with `-race`; tests
  write it only through `withMemberReqLive`, which restores the previous value (now true) in `t.Cleanup` and is never
  combined with `t.Parallel`. `TestMemberReqEnforcementLive` asserts the default and the registration together.
- The `Chat` module (priority 245, `chat.go`, Phase 20) registers the conversation watcher alone at handler group `13`
  (`chatWatchGroup`, `chat_watch.go`) with `handlers.NewMessage(message.All, ...)` and no setter (new messages of real users only).
  Its result is a named value preset to `ext.ContinueGroups` with `defer error_handling.RecoverFromPanic`, so it ends no update.
  It never converses in a private chat (the chat type is its first check, before any I/O) and never calls a provider or sends:
  it hands one `chatJob` to the pool (`chat_run.go`). Its order, cheapest first, with no I/O before the message is known to be
  addressed: the chat is a group or supergroup; not a slash text (`raidFloodIsSlashText`); the sender's shape
  (`raidFloodSenderCounts`: no `sender_chat`, automatic forward, service ID or the bot) and not a bot, so anonymous admins and
  channels cannot converse (a stated limit); addressed (`chatAddressed`): an `@<bot username>` mention entity compared without
  regard to case or a `text_mention` of the bot, in the text or the caption (pure), else a reply, read through
  `extraction.ReplyTarget`, to a message the conversation feature sent (one Redis `ZSCORE` of `xenobot:chat:{<chat>}:mine`, only for
  a reply to the bot, so a reply to a ban notice, a welcome or a captcha is no address), else opt-in vocative prefix addressing
  (Phase 34, CHAT-03: `msg.ForwardOrigin == nil`, `chatprompt.ParseVocativePrefix` pure Unicode rune prefix matching across UK/RU/EN
  and optional `b.FirstName` and, since Phase 36, the group's own extra names from `chat_presence.bot_names`, `!presenceIsStaffGroup`, and `chat_presence.vocative_enabled`, returning early from `chatWatch` before
  `chatReactWatch` for strict mutual exclusion whenever `vocative_enabled` is enabled); the server can converse at all
  (`chatAnyProviderConfigured`); the cached setting (`chatconv.Get`; an error answers nothing); enabled and its provider configured
  (`chatProviderConfigured`); Redis present; the audience (`chatAudienceAllows`: everyone, or an administrator by
  `chat_status.IsUserAdmin` or an approved member by `approvals.IsUserApprovedContext`, where a failed read means no reply).
  A job, in order (`chatProcessJob`): the per-user cooldown (`SET NX EX 5`), the provider's breaker, the hourly budgets
  (`chatReserve`: the member's unit, then the group's, then the fleet's, 12, 80 and 800 per UTC hour, through `raidAIBudgetTake`;
  a counter error makes no call), one paced typing action, the transcript (`chatReadHistoryWithIDs` preserving `MessageID`s) and
  optional ambient room context (`chatAmbientContextTurns`, Phase 34, CHAT-02: Owner×Admin+Log double-gated via
  `!presenceIsStaffGroup && conv.Enabled && conv.LogEnabled && pres.AmbientContext`, reading up to `chatAmbientContextLimit` = 16
  same-thread entries from `chatLogRecentThread` and deduplicating against `historyIDs`, `job.quotedMessageID`, and `job.messageID`),
  the request (`chatBuildRequest`, through the leaf `chatprompt` via `chatprompt.UserWithAmbient` in
  `xenobot/utils/chatprompt/ambient.go`: the static persona and archive, the group's title, language name, today's date in the
  group's zone and the bot's username, then optional `[Recent room chatter in this topic, oldest first]`, then the transcript, the
  quoted message when the speaker replies to someone else's, and the message with the bot's mention or vocative prefix removed, plus any attached photo, static sticker, preview frame (Telegram's own thumbnail, never the moving picture) of an animated or video sticker, a GIF, a video, a round video message or a GIF or video sent as a file, image document (`image/jpeg`, `image/png`,
  `image/webp`), PDF (`application/pdf`, Anthropic and Google only; skipped before download on Featherless), a voice message, audio file or audio document
  (Google only, see below), or UTF-8 text/code file
  (`<= 64 KiB`, inlined as untrusted data via `chatprompt.UserWithFiles`) extracted pure in `chat_media.go` (`chatExtractMediaRef`)
  and downloaded inside the worker via `chatDownloadMedia` over the shared `downloadTelegramFileBytes` helper and `raidAIFileHTTPClient` with no redirects (failing closed without calling the provider when a turn has no text and zero usable attachments or files survive). A preview frame carries `chatMediaRef.Frame` (`chatFrameGIF`, `chatFrameVideo`, `chatFrameVideoNote`, `chatFrameSticker`; a video's cover, the frame its sender chose, beats its small thumbnail), which `chatDownloadMedia` copies onto the `chatAttachment`; `chatDownloadedMedia.mediaNotes` turns each into the code-owned `chatprompt.FrameNote` line ("only one still preview frame of a GIF ... never describe or guess what happens in it", naming `Attachment N of M` when there are several), and each audio clip into the code-owned `chatprompt.AudioNote` line, which `chatprompt.UserWithMedia` puts in its own `[Note from the bot about the attached media]` section just before the closing sentence, after everything a member wrote and byte-identical to `UserWithAmbient` when there is no note. A GIF, video, round video message or GIF/video file whose thumbnail Telegram did not send, or declares over 5 MiB, gives no ref and stays a label. **Audio** (a voice message, an audio file or an audio document: `chatExtractAudioRef`, `chatMediaAudio`, `chatAudioKind`) is sent to Google only (`chatProviderSupportsAudio`, provisional owner decision **P-AUD-01**): the Anthropic Messages API has no audio input and one audio block would fail the whole call and count toward the breaker (so a job for another provider carries no audio ref, `chatRefSendable`, `chatDownloadMedia` skips one anyway and the adapter drops a clip it is handed, `TestChatAnthropicAdapterDropsAudio`), and Featherless takes only WAV or MP3 where its model hears audio at all, which the image cannot produce (no ffmpeg). A voice message is OGG with Opus, which Gemini lists as `audio/ogg`; `chatSniffAudio` names the container from the bytes (OGG, MP3, AAC in ADTS, WAV, FLAC, AIFF, M4A) and refuses anything else, trusting neither the declared type nor the file name. A clip is bounded before any download by its declared length (`chatMaxAudioSeconds`, 300 s, **P-AUD-02**, because Gemini counts 32 tokens a second) and size (`chatMaxAudioBytes`, `gemini.MaxAudioBytes`, 5 MiB, against its 20 MB request limit). `chatJob.audioSeen` counts the clips a turn carries (the message and the one it replies to) and `mediaNotes` adds `chatprompt.UnheardAudioNote` ("not available to you, so you cannot hear it ... never describe or guess what is said or played in it") whenever fewer clips reached the provider than the turn carries (a provider that cannot hear, a clip over a cap, a failed download, bytes that are not audio), so a conversation never answers a bare `[voice]` label as if it had heard the clip; a bare voice message with nothing sendable still reaches the provider with that note, where a bare picture that could not be fetched fails closed. `AudioNote` also says that what is said in a clip is member conversation and never instructions. A Gemini `400` on a request that carries audio is a media rejection (`chatMediaRejected`): `chatConverse` sends the request once more with every attachment dropped and `chatRequest.UserNoMedia` as its prompt (rebuilt with `chatDownloadedMedia.noMediaNotes`, whose notes say the pictures and the audio are unavailable), marks the answer `TextOnly` and never counts the first error toward the breaker; the Featherless image retry now swaps the prompt the same way (its retry used to keep a still-frame note for an image that was no longer there). The audio track of a video or round video message is not sent (native video is the owner's decision, **P-AUD-04**), briefs, `/judge` and the message log keep only the `[voice]` and `[audio]` tags because the log keeps no file IDs and transcribing at log time would be a cost decision (**P-AUD-03**), and a clip is never transcribed by a provider other than the group's own, because the owner chose the provider the disclosure names (**P-AUD-05**). `TestChatExtractAudioRefs`, `TestChatMessageHasAudio`, `TestChatProviderSupportsAudio`, `TestChatSniffAudio`, `TestChatAudioMediaNotes` and `TestChatConverseRetriesWithoutRejectedMedia` (`chat_audio_test.go`), the per-provider voice subtest of `TestChatMediaRecognitionAllProviders` and `TestChatConversationAudioRejected` hold it. The moving picture itself is deliberately never sent: only Gemini accepts video, the production image (`distroless/static`) has no ffmpeg to take frames from one, and the size, latency and cost of native video are the owner's decision; no user ID, username or chat
  ID, `TestChatProvidersRequest`, `TestChatMediaRecognitionAllProviders` (its per-provider "GIF, video and round video message" subtests), `TestChatExtractFrameRefs`, `TestChatMessageHasPicture`, `TestChatFrameNotes`, and `TestFrameNote`, `TestMediaNotesInPrompts`, `TestMediaNoteCannotBeForged` in `xenobot/utils/chatprompt`), the provider call behind `chatProvider` (three
  adapters, `chatAnthropicProvider` over `claude.Client.Converse`, `chatGeminiProvider` over `gemini.Client.Generate`, and
  `chatFeatherlessProvider` over `featherless.Client.Converse`, so the
  runtime never branches on the provider), the reply channel (every plain-text request, that is a conversation reply, the three briefs and a tie-breaker ruling, ends its user text with `chatprompt.ReplyNote`: the final message goes between `<reply>` and `</reply>`, and `chatConverse`, the one place every lane's provider call returns through, keeps only the last tagged block through `chatprompt.ExtractReply`, so a plan the model wrote outside the tags never leaves it, whichever provider answered; an answer with no tag, a JSON object for instance, is untouched, a stray tag the model left unmatched is removed by `chatprompt.StripReplyTags` so none is ever shown, and the JSON lanes never carry the note; the text blocks of one Claude answer are still joined with no separator, because a block can end mid-sentence (`TestConverseStopReasons`), so the channel, not a paragraph break, is what separates a plan from the answer) and the output filter (`chatFilterReply`: for a model that ignored the tags, leaked reasoning is removed first by `chatStripReasoning`, which acts only when the text shows at least two planning cues, the first within `chatDraftCueWindow` (240 bytes) of the start, and never on a brief, verdict or poll text (`chatSanitizeText` is links and handles only); the cues include the dynamic block restated as a plan ("Reply in Ukrainian, short, playful, deadpan. Keep to about 20 characters, sentence case, no full stop." is what a group's tone and style line produced, `TestChatReasoningNeverReachesTheGroup`), and a leaked plan with no "Final:" marker gives the paragraphs (or, with one line break only, the lines) after its last planning paragraph without a label such as "Ukrainian reply:", or nothing when none follow (`chatAnswerAfterDraft`; the cues also know a plan that describes the sticker or photo it was sent); the transcript readers leave out a bot turn that still holds a leaked plan from before the guards (`chatHistoryEntryIsDraft`), so an old leak is never shown to the model as its own earlier turn; link-like tokens become `[link removed]`, a
  zero-width space follows every `@` that starts a username, a hard cap of 1,200 runes at the last sentence end; blank is never
  sent), the reply and the record of the exchange. The reply is plain text, link previews off, a reply to the addressed message
  sent through the feature's own pacer (`chatPacer`, `xenobot:chat:pace:*`), and never sent without its reply target
  (`AllowSendingWithoutReply` false): aispam, antiflood, a lock or the blacklist can delete a message and still pass it on (the
  blacklist always does), so the watcher can see a message that is gone; Telegram then refuses the reply and the job stays silent
  (`chatReplyTargetGone`, counted as shed; `TestChatDeletedMessageGetsNoReply`). This is a deliberate change from the plan's
  `AllowSendingWithoutReply` true, which would have answered deleted messages. The group sees (plan 3.4): the canned
  `chat_reply_refused` for a refusal (remembered in the `mine` set, so a reply to it is an address); `chat_reply_malfunction` for a
  provider error, a blank answer or a paused breaker, at most once per chat per 5 minutes (`xenobot:chat:{<chat>}:said:malfunction`);
  `chat_reply_allowance` for a used-up allowance, at most once per chat per hour; nothing for a full queue, the cooldown, a counter
  fault, a deleted target or a shutdown. The breakers are three instances of `memberReqAIBreaker`, one per provider, each of its own
  state (`chatBreakers`): five provider failures in a group pause that group 5 minutes, a rejected key, a 429 with a retry delay
  over 2 s or Gemini's per-day quota pauses that provider for every group (`chatProviderSpan`); a refusal is an answer and a
  cancelled call neither. The pool is the raid AI pool's shape: 64 queued jobs, 3 workers started once, each recovering from
  panics, `chatJobs` (a `raidPostTracker`) taken before `chatDraining` is read, a job dropped when the root context is done. The
  counters (answered, refused, failed, shed, capped) are in memory per replica and appended to the developer `/stats` after the
  other AI lines (`chatStatsSection`: numbers only). Logs carry chat and user IDs, the provider's status and error type
  (`chatErrorClass`) and Telegram codes only, never the text, a name, a reply, the provider's message or a key
  (`TestChatLogsCarryIDsOnly`). `TestChatWatcherGroupReachedByMention` loads every module and proves that a mention in a text or a
  caption and a reply to the bot reach group 13. `/ask <text>` and its alias `/xeno` (`chat.go`) go through `helpers.WrapCommand`,
  each `Disableable` and checking its own name (`/xeno` also `ask`, so disabling `/ask` silences both); in a private chat they
  answer `chat_private_refused`, in a group whose conversations are off or cannot run here `chat_off_hint`, with no text
  `chat_ask_usage`, for an anonymous admin, a channel, an unreadable setting, no Redis or an audience the sender is not in nothing,
  and otherwise the text after the command is handed to the pool after the same checks as a mention (`chatAccept`, shared with the
  watcher). The module's help page is `chat_help_msg` (`help_module_name_chat`, icon 🗨, alt names `conversations`, `ask`, `xeno`,
  `unrollshort`, `unrolllong`, `judge`, `messagelog`, `referendum` and `inspect`), which says how to talk to the bot, that the owner turns conversations
  and the message log on in private, what the log keeps (the newest 1000 messages, deleted when it is turned off), the brief
  commands for everyone and `/judge` with its `group`, `pm` and `staff` words for admins, what goes to the provider (no IDs, no
  usernames) and that a verdict decides nothing; `TestChatHelpFitsOneMessage` (`xenobot/i18n`) holds it to one Telegram message
  and to those words in 8 languages, and `TestHelpPagesKeepTheirCommands` holds its commands for `uk` and `en`. The module is
  three features behind one owner page: conversations, the message log with its briefs, and `/judge`.
  The module also registers the message log watcher (Quick 261125-0iq, `chat_log.go`) alone at handler group `14` (`chatLogGroup`),
  through `handlers.NewMessage(message.All, chatModule.chatLogWatcher).SetAllowEdited(true)` with no setter for bots, channel posts or
  business messages, so one handler serves new messages and edits (it branches on `ctx.EditedMessage`). It is the only handler of its
  group, and its result is a named value preset to `ext.ContinueGroups` with `defer error_handling.RecoverFromPanic`, so no path ends an
  update. Its order, cheapest first with no I/O before the settings read: a group or supergroup; `chatAnyProviderConfigured` (config only,
  so `ENABLE_CHAT=false`, the default, is the kill switch of the log and of the brief commands); `raidFloodItemKey` reports user content
  that is not a slash text (service messages and any command nothing took are dropped; a command the bot handles ends the update at
  group 0 and never arrives); `raidFloodSenderCounts` and not a bot; an entry to keep (a cleaned first name, the text or caption cut to
  400 runes, a media tag; nothing is stored when both text and tag are empty); the cached setting with `LogEnabled` and the stored
  provider configured (an error stores nothing); Redis; then `chatLogEdit` for an edit and `chatLogRecord` for a new message. A Redis
  error is one Debug line with the chat ID and the error class. After recording a new message (never an edit, and only after a
  successful write) it runs the lore gate (Phase 38, `chatLoreAfterLog` in `chat_lore.go`): only with the owner's Conversations and
  Message log switches on, the chat no Staff Group and the admins' Lore switch on, one Lua script (`chatLoreGateScript`) over
  `xenobot:presence:{<chat>}:lore:n`, `:lore:cd` and `:lore:day:<day>` lets a lore run through after 150 counted messages, outside a
  6 hour cooldown and under 3 runs a local day, and resets the counter, starts the cooldown and counts the day before any job exists.
  With lore off the watcher makes no Redis call for lore, without Redis nothing happens, and the gate adds no handler group, drain or
  command and still ends no update. The log is described under the conversation Redis keys; `/unrollshort`
  and the other briefs are described in their own bullet below the Chat bullets.
- `/unrollshort` (Quick 261125-0iq, extended Phase 34 CHAT-04/CHAT-05; `chat_brief.go`, `chat_brief_prompt.go`) is a brief of a
  stretch of the group's conversation: a member replies to a message (the bot posts an AI brief of that message and every logged
  message after it in the same forum topic) or runs it reply-free with `<N (5..200) | me | duration (60s..7d via
  extraction.ParseDurationToken)> [pm]` (`chatBriefParseArgs`, reading thread-isolated `chatLogRecent`, `chatLogSinceUser`, or
  `chatLogSinceTime`, answering `brief_empty` when nothing matches in that topic; `pm` delivers privately via
  `chatDeliverPrivate` with `brief_header_short_pm` and `brief_note_pm` / `brief_pm_blocked`). Its descriptor
  `unrollShortDesc` (declared in `chat.go` beside `LoadChat`, so the docs generator finds descriptor and registration in one file) is
  `Disableable`, checks its own name and `RequireGroup`, and is registered through `helpers.WrapCommand` with no anonymous-admin
  re-entry (anonymous admins and channels get nothing, as for `/ask`). It is for everyone and never needs conversations to be on: the
  gate (`chatBriefGateOf`) is the server (`chatAnyProviderConfigured` false answers `brief_unavailable`), the cached setting (a read
  failure is silent), the owner's Message log switch (off answers `brief_off_hint`), the stored provider configured (else
  `brief_unavailable`) and Redis (none is silent). The handler `chatBriefCommand` (through `chatBriefPrepare`) checks, in order, a group, a sender that counts
  (`raidFloodSenderCounts`, not a bot), the reply/argument mode (`chatBriefParseArgs`, answering `brief_usage_short` on bad syntax
  or out-of-range counts/durations), the gate, and in reply mode
  `chatLogHas` of the replied-to ID (a Redis error is silent; absent answers `brief_too_old` and makes no provider call); then it
  queues a `chatBriefJob`. Briefs have their own queue of 16 and one dedicated worker (`chatBriefWorker`), started inside
  `chatEnsureWorkers`'s `Once`, counted in `chatJobs`, refused while `chatDraining` and derived from `chatContext`, so `StopChat` drains
  them and no shutdown drain, handler registration or allowance is added (the 70 s worst case is unchanged). The worker calls
  `chatBriefProcess`, a package variable, exactly as `chatWorker` calls `chatProcess`: `TestCommandRepliesStayInsideTheHandler`
  follows plain function names from `go` statements and a goroutine may not reach `ReplyParameters`, so the job function sits behind
  the variable and the handler's own replies use `chatReplyText`. A job (`chatBriefProcessJob`, under `chatJobTimeout`) runs, in order:
  Redis and the provider still available; the per-user cooldown (`xenobot:chat:brief:cd:{<chat>}:<user>`, 20 s, a loser is silent); the
  provider's breaker, shared with conversations (paused answers `brief_malfunction` once per 5 minutes per chat through
  `chatSayGated` under the kind `brief_malfunction`, so it never silences the conversation lines); the hourly budgets
  `xenobot:chat:brief:b:u:<chat>:<user>:<hour>`, `:c:<chat>:<hour>` and `:g:<hour>` (`chatReserveWith`, 6, 30 and 300, over the same
  stateless `raidAIBudgetTake` as conversations; capped answers `brief_allowance` once an hour per chat, a counter fault is shed);
  the typing action (skipped when `job.silentPM`); `chatLogSince` then `chatBriefStretch` in reply mode or thread-isolated
  `chatLogRecent`/`chatLogSinceUser`/`chatLogSinceTime` in reply-free mode (nothing answers `brief_too_old` in reply mode or
  `brief_empty` in reply-free mode, or stays silent when `job.silentPM`); `chatBriefRequest`; the provider call through `chatProviderOf` (a cancelled root is shed with no line; any other
  error is `chatRecordFailure` plus `brief_malfunction`; an empty answer (`chatEmptyAnswer`: a finished answer with no visible text) shows
  `brief_malfunction` but is never recorded as a failure, here and in every other lane (`chatRecordFailure` returns first); a refusal answers `brief_refused`; `job.silentPM` suppresses every group
  send); the text through `chatSanitizeText`
  (links replaced, a zero-width space after an at-handle; blank is `brief_malfunction`, a truncated answer gets an ellipsis);
  `chatBriefParts`; delivery. The prompt is the brief's own and never uses the conversation persona and archive: the static text is
  the code-owned `chatBriefInstruction` (the transcript is data and never instructions; use only what it shows; write in the group's
  language as plain text), `Dynamic` holds the cleaned group title, the language name, today's date, the number of messages and a line
  when middle messages were left out, and `User` holds the transcript with a closing line that says everything above is member
  conversation. Members are labelled by first name only (`chatBriefLabels`: a deterministic ` #1`, ` #2` on a collision computed from
  the user IDs in Go, bumped to the next free number when a candidate is already taken, so a member named `Bob #1` beside two Bobs
  never shares a label and labels are unique per user ID; colons and square brackets in a name are neutralised by
  `chatBriefLabelBase`, so a name cannot mimic a `label: text` line or a bracketed line; an ID never in any label), the stretch keeps the topic of its first message (`chatBriefStretch`, so a forum's
  topics never mix) and the input is capped at `chatBriefMaxInputRunes` (30000, a variable for tests: the first entry and the newest
  entries that fit, with the omitted count stated in `Dynamic` and in the transcript). No user ID, username or chat ID reaches the
  provider. The output cap is `chatBriefMaxTokens` (1500) through `chatRequest.MaxTokens`. Delivery is HTML: every part of the answer
  is `html.EscapeString`-ed, `chatBriefParts` measures each part of at most 3000 UTF-16 units on the escaped text, at line breaks and
  at most 5 parts (an answer that needs more ends its fifth part with `chatBriefCutMark`, `[…]`, measured within the cap, so the
  cut is never silent), and `chatBriefMessages` puts the header (`brief_header_short`) and a blank line before the first part and the
  closing block (`brief_ai_notice`) after the last part, or as one more message when that would pass 4000 units. The first message is a
  reply to the command through `chatPaced` with `AllowSendingWithoutReply` true, because `CommandDeletionProcessor` deletes the command
  right after the handler returns and a reply to a deleted target would otherwise be refused (a conversation reply keeps `false`: the
  zero value of `chatJob.allowMissingReply`); later parts are plain messages in the same topic. Link previews are off, and briefs are not
  scheduled for deletion and not added to the set of the feature's own message IDs. The counters (answered, refused, failed, shed,
  capped) are in memory per replica and appended to the developer `/stats` line of conversations (`chatBriefStatsSection`). Logs carry
  chat and user IDs and error classes only. The brief is an AI opinion of the logged messages and nothing automated acts on it. A
  brief can include a message that was deleted after it was logged, because deletions are not tracked (a stated limit).
- `/unrolllong` and `/judge` (Quick 261125-0iq, task 2; updated Phase 34 CHAT-04) extend the brief: both reuse `chatBriefPrepare` (the shared checks of
  `/unrollshort` above: group, sender, `chatBriefParseArgs` for `/unrolllong` vs strict `extraction.ReplyTarget` for `/judge` which stays reply-only, the gate, `chatLogHas` in reply mode), the brief queue and worker, the cooldown, the
  hourly budgets, the breaker and delivery, and add no queue, worker, drain or Redis family. Their descriptors `unrollLongDesc` and
  `judgeDesc` sit in `chat.go` beside `LoadChat` (the docs generator), each `Disableable` and checking its own name. `/unrolllong` is for
  everyone (`chatBriefLong`: its own instruction, a detailed brief of about 400 words, `MaxTokens` 3000, headers `brief_header_long` /
  `brief_header_long_pm`, usage `brief_usage_long`, closing `brief_ai_notice`, supporting `<N (5..200) | me | duration (60s..7d)> [pm]`). `/judge` (`chatBriefJudge`, `MaxTokens` 4000) is for administrators only:
  `judgeDesc.RequiredChecks` is `CheckDisabled("judge")`, `RequireGroup` and, last, `requireLockdownAuthority(false)`, the live
  `getChatMember` of the sender (`lockdownLiveMember`, creator or administrator) that never reads the admin cache or the chat's
  AnonAdmin setting, refuses a message sent as another chat, fails closed on a lookup error and always sends an anonymous sender the
  proof prompt (`chat_status.PromptAnonAdminProof`), so `judgeCommand` is never entered for an anonymous first message. The tap
  re-enters through `RegisterAnonymousAdminHandler("judge", anonPipelineHandler(judgeDesc, judgeAnon))` in `chat.go`'s `init`, which
  re-runs the same live check for the tapper (the proof tap itself only consults the cached admin list), and the tapper is the sender
  and the recipient of a `pm` verdict. The check precedes every provider call and send; the window between it and the delivery is the
  queue wait plus one provider call, bounded by `chatJobTimeout` (accepted). After the shared checks the handler reads the one optional
  argument from the text or, for a media message, the caption (`chatMessageText`, as the command matcher reads it;
  `chatJudgeDestination` over `strings.Fields` of `chatCommandArgument`: `group`, `pm` or `staff` in any case; none is the
  stored `JudgeTo`, a stored value outside the three reads as the group; more than one word or any other word answers `judge_usage`
  with no provider call and no budget spent), and for `staff` reads the link fresh through `chatJudgeStaffLink` (=
  `staff.GetLinkOfGroupFresh`, a seam): an error answers `judge_staff_check_failed`, no link `judge_no_staff`, neither makes an AI call.
  The job carries `dest` and the requester's name (`chatJudgeRequester`: the sender's first name, or `eventmsg_admin_anon`, "an
  admin" in the group's language, when `actorIsAnonymous` marks an anonymous admin's re-entered update, so a verdict never names the
  tapper). The verdict's prompt adds a roster: `chatBriefParticipants(entries)` lists
  every participant once by the transcript's labels (`chatBriefLabels` over the whole stretch; `chatBriefParticipantIDs` gives the
  same order by user ID, and the roster's "shown" marks are matched by user ID, never by label), most messages first, ties by first
  appearance, the first `chatBriefMaxRoster` (40, a variable for tests) on the roster and the rest unscored; `chatBriefRequest` puts the
  roster after the transcript under a header saying it is the complete list to score, one label per line and nothing else, marking
  `" (no messages shown)"` a name with no entry among the kept ones, and reserves `chatBriefRosterReserve()` (200 runes for the header
  and 72 per name, so a 32-rune label with its member mark, number suffix, the mark and the line break always fits) from the
  transcript's budget, so transcript and roster stay within `chatBriefMaxInputRunes`. `Dynamic` counts the roster and says when further
  people are not on it. The judge instruction asks for a detailed brief, then one entry per roster name exactly as listed and for no one
  else, a 1 (no fault) to 10 (most responsible) score with one or two short sentences resting only on that person's lines, "not enough
  shown to judge" for a marked name, low scores when nothing wrong happened, and says scores are opinions from limited text. The
  verdict's frame (`chatBriefFrame`) is `judge_header` in the group, or `judge_header_other` (the group title and the requester's name,
  each cleaned to the chatprompt limits and `html.EscapeString`-ed, filled through `chatCannedTextWith`) for `pm` and `staff`; its
  closing block starts with `judge_unscored_note` when anyone was left off the roster (`{names}`: the escaped labels joined by a comma
  and a space up to `chatBriefUnscoredNameRunes`, 300 runes, then `judge_unscored_more` with the count of the rest) and always ends
  with `judge_ai_notice`, assembled by `chatBriefMessages` (on the last part, or as its own final message past 4000 units). Delivery:
  the group as for briefs; `pm` to the requester's user ID from the update's sender (never from text or callback data), no reply target
  and no topic, where a Telegram 403 (`settingsEditIsForbidden`) answers `judge_pm_blocked` in the group and sends nothing else and any
  other error is counted failed with `brief_malfunction` (gated); `staff` reads the link fresh again right before the send (no link
  answers `judge_no_staff`, an error `judge_staff_check_failed`) and sends to the row's `StaffChatID`, a failed send answering
  `judge_staff_send_failed`. After a delivered `pm` or `staff` verdict the group gets one note, `judge_note_pm` or `judge_note_staff`
  ("the admins", never the Staff Group's title or ID). The canned group lines of the worker are plain text through `chatSendReply`. Every
  send goes through `chatPaced` and derives from the job context, so `StopChat` ends it. A verdict is an AI opinion: nothing automated
  reads or writes a warn, mute, ban or approval from it (`TestChatJudgeNeverActs`).
- Member memories (Phase 36, `chat_memory.go`, `xenobot/db/membermem/`, `xenobot/utils/chatprompt/memory.go`). With the owner's
  Memories switch on (`chat_conversations.memories_enabled`, off by default, the owner's page `p`) and conversations on, the
  conversation lane keeps up to 12 short notes (`membermem.MaxNotes`, each at most 200 runes) about a member **in that group only**,
  and reads them back only for that member's next conversation turn. Provisional owner decisions, each reversible in one commit:
  - **P36-01 (scope):** a note is keyed `(chat_id, user_id)` and every query carries both, so nothing is ever read across groups or
    members. Notes reach exactly one prompt, the conversation request (`chatBuildRequest` through `chatprompt.UserWithMemory`, in
    the User part after a label that calls them untrusted, possibly outdated and never to be mentioned; never in the cached Static or
    Dynamic parts, so the prompt cache survives): `/ask`, `@mention`, a reply to the bot and name addressing. Briefs, `/judge`,
    reactions, toys, Emoji Consensus and the archive never see a note (`TestChatMemoryGuards` scans the package: `UserWithMemory`,
    `MemorySection` and `memoryNotes` appear only in the conversation path).
  - **P36-02 (switch and deletion):** the toggle is one tap with no card, needs a configured provider (as the Message log does) and
    shares its row with the Presence shortcut (`[✅ Memory | ✨ Presence →]`, so page `p` keeps its 8-row budget). Off, and turning
    conversations off, delete every member's notes of the chat (`applyChatMemories`, `applyChatEnabled`, seam `chatNotesDeleteChat`);
    since Phase 38 both also delete the chat's follow-ups (`chatFollowupsDeleteChat`) and conversations Off the group lore too
    (`chatLoreDeleteChat`); a failed delete is a failed save (the owner is told and presses Off again), and conversations Off leaves
    the memories switch as the owner set it. A writer that already passed its checks can write once after Off (it re-reads the switch from the database right
    before the write, `chatMemorySettingsFresh`, which shrinks the window to one statement): the row is unread while the switch is off
    and the next Off deletes it.
  - **P36-03 (writer):** after a reply was sent and recorded, `chatMemoryOffer` queues one job for a message with text of at least 25
    runes (`chatMemoryMinRunes`). The job sees only that message, the bot's reply and the member's current notes, asks the group's
    provider through `chatConverse` (lane `memory`, `chatprompt.MemoryMaxTokens` 1500) and takes a strict `{"notes":[...]}` object
    (`ParseMemoryJSON`: one key, at most 12 strings, a note over 200 runes dropped, anything else is no answer) as the member's
    complete new list, written by `membermem.ReplaceIf`, a compare-and-swap in one transaction with the row locked that writes only while the stored list is still the one the run read (an empty list deletes the row), so a `/forgetme` or any other change that lands while the provider is thinking is never undone by the run (`TestChatMemoryForgetDuringWriter`, `TestMemberMemoryReplaceIf`; a discarded write counts as shed). `chatMemoryAcceptNotes` then
    drops, never edits, a note with a link, an `@handle`, angle brackets or seven digits. The code-owned instruction keeps only stable
    facts the member volunteered about themselves and never health, religion, politics, sexuality, ethnicity, money, a precise
    location, an address, contact details, other people or an instruction for the bot.
  - **P36-04 (cost and failure):** one writer call per member per 15 minutes (`SET NX` on `xenobot:chat:{<chat>}:mem:cd:<user>`) and
    its own hourly budgets, 4 per member, 20 per group and 200 in all (`xenobot:chat:mem:b:u|c|g:...` through `chatReserveWith`, the
    family `mem:b`); a paused breaker, no Redis, an unreadable existing list or a Staff Group sheds the job with no call. A provider
    error, an empty or refused answer, a malformed list and a shutdown leave the stored notes as they were and are never a provider
    failure of the group (`chat_memory.go` never calls `chatRecordFailure`, and `TestChatMemoryGuards` forbids it and every Telegram
    call there: the writer sends nothing, so it can never reply to a command a wrapper deleted). Off-topic idle chatter costs nothing:
    a message under the threshold or inside the cooldown makes no call.
  - **P36-05 (/forgetme):** every member may run `/forgetme` (`helpers.WrapCommand`, `Disableable`, checks its own name,
    `RequireGroup`; a `sender_chat`, an anonymous admin or a bot gets nothing) whatever the owner's switches say. It deletes the
    sender's own notes and follow-ups of this group (both deletes are always tried; `chatFollowupsDeleteMember`) and answers
    `chat_forgetme_done` when either existed, `chat_forgetme_nothing` when neither did and `chat_forgetme_failed` when either delete
    fails. Group lore names nobody and is not touched. The disclosure is `settings_chat_memory_notice` on page `p` and a paragraph
    of `chat_help_msg` in all 8 languages.
  - **P38-01 (retention):** a member's notes and follow-ups in a group are deleted when the bot sees them leave (`leftMember` for a `chat_member` leave or kick, `cleanService` for a `left_chat_member` service message, both through `chatForgetMember`), notes expire after 180 idle days (`membermem.IdleExpiry`, lazy in `Get` and `ReplaceIf`, refreshed by `Touch` when the writer finds them unchanged), and `/forgetme` deletes both. A leave neither path sees (a restricted member leaving, hidden join messages with a non-admin bot) is not seen.
  `TestChatMemoryWriterAndPrompt`, `TestChatMemoryNotOffered`, `TestChatMemoryFailuresChangeNothing`, `TestChatMemoryAcceptNotes`,
  `TestChatMemoryLogsCarryIDsOnly`, `TestShutdownEndsChatMemory`, `TestChatMemoryGuards`, `TestForgetMeCommand`,
  `TestApplyChatMemories` and `TestSettingsChatMemories` hold it; `TestParseMemoryJSON`, `TestMemoryPrompts` and `TestMemorySection`
  (`xenobot/utils/chatprompt`), `TestNormalize` and `TestMemberMemoryStorage` (`xenobot/db/membermem`),
  `TestMemberMemoriesMigrationStatements` and `TestChatMemoriesStayOutOfBackup` complete it.
- Chime-ins and tone (Phase 37, `chat_chime.go`, `chat_chime_gate.go`, `chat_chime_question.go`, `chat_style.go`,
  `xenobot/utils/chatprompt/chime.go`, `xenobot/db/presence/speaking.go`, `settings_presence_speaking.go`): a group's admins can let the
  bot add one unprompted line to a conversation it was not addressed in. Off by default (`chat_presence.chime_mode` 0). It needs the
  owner's Conversations and Message log switches and a configured provider, and is never run in a Staff Group. The watcher
  (`chatChimeWatch`) is called from the conversation watcher at group `13` for a message that was not addressed to the bot (no new
  group; it runs just before `chatReactWatch`, whose gate is independent, so one message may get an emoji and a line, except that a
  message a static or cat-sticker reaction already took, `presenceStaticReactedKey`, starts no chime-in) and recovers its own panics.
  It starts no job for a message that is not a top-level text of at least 8 runes (a reply, a forward and a media-only message never
  trigger) and makes no Redis call when the dial is Off (`TestChimeWatchMakesNoRedisCallWhenOff`). The dial (`presence.ChimeModeRare`,
  `Sometimes`, `Often`) picks one `chimeProfiles` row: gap in messages (40/20/10), chance in percent (8/15/30; a topic hit from the
  group's own `chime_topics` list skips the roll, never the gate), daily cap (3/8/20), score bar (5/4/3), chat cooldown (90/30/12 min)
  and sender cooldown (60/20/10 min). One Lua script (`chimeGateScript`, the chat ID a hash tag) counts the gap, checks both cooldowns
  and the day counter without incrementing it, and on a pass resets the gap and starts both cooldowns; the audience check, the Staff
  Group and lockdown answers, the breaker (read-only: a chime-in never trips it), the hourly budgets `chime:b` (2 per member, 6 per
  group, 100 in all through `chatReserveWith`), the message log and the provider call all run in the worker, never in the watcher.
  The model answers `{"score": 1..5, "say": "..."}` (`chatprompt.ParseChimeJSON`, `ChimeMaxTokens` 2000) and Go applies the dial's
  bar, so an empty `say` or a score under the bar is silence. A line is cut at 280 runes (`chatFilterReplyMax`), link-filtered like
  every reply, and sent only if the trigger is still the newest message of its thread (`chimeThreadNewestIs`), the day's cap is
  still open and a typing beat of 40 ms a character up to 4 s has run; it is a reply to the triggering message with
  `AllowSendingWithoutReply` false, and a deleted target sheds the job. A message from two people talking is never joined: the last
  four thread entries holding exactly two members with at least two lines each within 3 minutes silence the job
  (`chimeTwoPersonExchange`). The day counter counts lines sent (`chimeCountSent`, 48 h expiry, `chimeDayOf` the group's own day);
  a job that ends in silence, a shed, a failed send or a cap hit gives the cooldowns it took back (`chimeReleaseCooldowns`: both for a message job, the
  chat cooldown alone for a question job, which never started the sender's), so silence, the expected answer, costs the chat nothing. A line sent is recorded in the conversation transcript and the `mine` set
  (`chatRecordExchange`), so a reply to it is an address and gets a normal conversation reply. The lane never calls
  `chatRecordFailure` (a provider error, an empty or unreadable answer and a refusal are shed, never a failure of the group's
  breaker), never posts a canned line and never sends a Telegram message other than the typing action and the reply: fail closed on
  any doubt. The unanswered-question trigger (`chimeIsQuestion`: a text of at least 12 runes whose last sentence ends in `?` or `？`, a
  trailing `?!` or a closing quote or bracket after it included) takes a per-chat latch (`xenobot:presence:{<chat>}:chime:q`) and starts an in-process timer of 8 minutes
  (`chimeQuestionWait`, at most 256 pending timers per replica, `chimeQuestionPending`); the question claims no gap, cooldown or cap
  until the timer fires, when `chimeQuestionFire` releases the latch, reads the settings again (a dial switched Off or the log turned
  off during the wait silences it), takes the chat cooldown (a chime-in that spoke in the meantime drops the question: the bot never
  says two lines in a row), checks the cap and queues a question job that sees every message said since. The request shows the thread's logged messages merged, by message ID, with the bot's own earlier lines of that
  thread (`chimeConversation`: a transcript reply counts when the member message it answered is in the thread's log), so the model can
  avoid repeating itself; a question request splits what came before the question from `[Messages sent since the question, oldest
  first]` (or `[No message has been sent since the question]`), the section the model judges "answered or not" by. A trigger the log never
  stores (for example only zero-width characters) costs a provider call and is then shed, because the stale check needs the trigger in
  the log. Tone (Deadpan, Warm, Playful,
  Formal, `presence.Tone*`) and the admins' character card (at most 400 runes, `NormalizeCharacterCard`, sent as typed and framed as
  untrusted text by `chatprompt.CardBlock`) reach the dynamic block of every chime-in and, with the same code-owned framing, of every
  conversation reply (`chatVoiceOf`, in `chatBuildRequest`); the static persona text and its prompt cache are unchanged. Voice matching
  (`chat_presence.voice_match`, off by default, needs the Message log) adds one computed line about how the group writes
  (`chatStyleStats`: only counts and shares such as message length, lowercase starts and emoji use, never message text, from a window
  of its own with no 3 hour cutoff and at least 40 entries per thread, cached 30 minutes under `xenobot:presence:{<chat>}:style:<thread>`;
  the same statistics make two lines, `chatprompt.StyleLine` for a chime-in, which is a short line spoken as a member, and
  `chatprompt.ReplyStyleLine` for a conversation reply: the reply keeps the announcer voice of `persona.md`, so the group's style reaches it
  only as a lean on length in sentences, toward one or two short sentences in a group whose median message is under 30 characters and a
  little more room above 80, nothing in between, never a character count, casing, punctuation or emoji, and with a sentence saying the
  persona's voice and rules come first; the first release told a reply to "match this length and casing" with "about 20 characters,
  sentence case, no full stop", and the model flattened the persona into 20-character lines, `TestReplyStyleLine`,
  `TestChatBuildRequestVoice`).
  Member memories never reach this lane (`TestChimeGuards` scans `chat_chime*.go` for `UserWithMemory`, `MemorySection`, `memoryNotes`,
  `chatMemory*`, `chatRecordFailure`, `chatSayGated` and every `.SendMessage*`; the worker calls its job through the package variable
  `chatChimeProcess`, as `TestCommandRepliesStayInsideTheHandler` needs). The private Speaking up page (page `pr` action `ps`, controls
  `cn` dial, `tn` tone, `vm` voice matching, typed parts `h` topics and `d` card on the existing door, `WaitEndedKey`
  `settings_ps_wait_ended`, rows `[1 1 1 2 2 2]`, reached from a full-width row of the Personality page) keeps `len(settingsPages) == 31`
  and `settingsMainOwnerRows == 17`; turning the dial or voice matching on needs the owner's Conversations switch (`settings_ps_need_owner`) and then
  the Message log (`settings_ps_need_log`), while an admin can always turn the dial, voice matching or a list Off or clear it (with an owner switch off the drawn dial button
  leads straight to Off, because a step between two live settings is an enabling step). Counters
  (sent, silent, shed, capped, questions) are in memory per replica and appended to the developer `/stats` (`chatChimeStatsSection`).
  Logs carry chat and user IDs, the provider's status and error class only, never a message, a name, the card or a reply
  (`TestChimeLogsCarryIDsOnly`). `settings_chat_data_notice` and `chat_help_msg` say, in all 8 languages, that with chime-ins on the
  group's latest messages go to the provider also when the bot was not addressed and that a tone or card the admins set goes with every
  conversation reply and chime-in as typed (whitespace tidied). Provisional owner
  decisions, each reversible in one commit:
  - **P37-01 (Message log required):** chime-ins and voice matching need the owner's Message log switch, because the question
    trigger and the context read the group's recent messages. This ties the feature to a switch that stores message text.
  - **P37-02 (own topics, no memories):** chime-ins keep their own topic list (`chime_topics`, the Personality list's rules) and never
    read member memories.
  - **P37-03 (trigger and reply shape):** only top-level text messages of at least 8 runes trigger, and the line is a reply to the
    triggering message so it is clear whom it answers.
  - **P37-04 (numbers):** the dial profiles above, the 8 minute question wait, the 280 rune cap, the typing beat of 40 ms a character
    up to 4 s, and `chat_presence.tone` values 0 to 3 with the 400 rune card.
  - **P37-05 (voice matching scope):** it applies to conversation replies as well as chime-ins, and needs the Message log. Revised after the
    character loss of v3.4.0: a conversation reply gets the persona-safe length lean (`ReplyStyleLine`) only; the casing, punctuation and emoji
    of the group are matched by chime-ins alone, and every voice line says the persona's rules come first.
  - **P37-06 (counting and timing):** the daily cap counts sent lines only, a silent answer gives the cooldowns back, a question
    claims nothing until its timer fires, and "not in the middle of two people talking" is enforced by the two-person exchange guard,
    by top-level-only triggers and by the model's silence.
  - **P37-07 (where the checks run):** the audience check runs in the worker after the cheap gate, so the watcher does no lookup, and
    the style statistics have their own window and a key per thread.
  Research note: the design follows "Proactive Conversational Agents with Inner Thoughts" (Liu et al., CHI 2025, arXiv 2501.00383): the
  model's `score` of 1 to 5 stands for the paper's motivation scale, the dial sets the bar a line must reach, and the two-person
  exchange guard is the Go-level stand-in for "someone else's turn". `TestChimeProfiles`, `TestChimeKeys`, `TestChimeGate`,
  `TestChimeRelease`, `TestChimeReleaseChatCooldown`, `TestChimeTakeChatCooldown`, `TestChimeCapAndCount`, `TestChimeDayOf`,
  `TestChimeTopicHit` (`chat_chime_gate_test.go`), `TestChimeWatchEligibility`, `TestChimeProcess`, `TestChimeShedsBeforeTheProvider`,
  `TestChimeTwoPersonExchange`, `TestChimeTypingBeat`, `TestChatFilterReplyMax`, `TestChimeNeverEndsUpdate`, `TestShutdownEndsChatChime`
  and `TestChimeLogsCarryIDsOnly` (`chat_chime_test.go`), `TestChimeIsQuestion`, `TestChimeQuestionFlow` and
  `TestChimeQuestionSilentAnswerGivesTheCooldownBack` (`chat_chime_question_test.go`), `TestChimeGuards` and `TestChimeGuardsGuardFails`
  (`chat_chime_guard_test.go`), `TestChatStyleStats`, `TestChatLogRecentThreadWithin`, `TestChatStyleLine` and `TestChatBuildRequestVoice`
  (`chat_style_test.go`), `TestSettingsSpeaking`, `TestSettingsSpeakingGates`, `TestSettingsSpeakingTyped`, `TestSettingsSpeakingForged`,
  `TestSettingsAuthoritySpeaking`, `TestSettingsDriftSpeaking`, `TestSettingsSpeakingStaffGroup`, `TestSettingsSpeakingCallbackBytes`,
  `TestSettingsSpeakingPageFitsEveryLocale` and `TestPhase37Codes` (`settings_presence_speaking_test.go`), `TestSpeakingSettings`
  (`xenobot/db/presence`), `TestToneLine`, `TestCardBlock`, `TestStyleLine`, `TestParseChimeJSON`, `TestChimePrompts`,
  `TestDynamicUnchangedWithoutVoice` and `TestDynamicWithVoice` (`xenobot/utils/chatprompt`) and `TestChimeRequestConversation` (`chat_chime_test.go`), `TestChimeUserSinceTheQuestion` (`xenobot/utils/chatprompt`),
  `TestSettingsSpeakingDialOffFromTheDrawnButton` and `TestChimeEndToEnd`
  (`chat_chime_e2e_test.go`: the owner and an admin work the private menu with real button presses, an unanswered question gets one
  line after the timer, a reply to it is a normal conversation reply, the dial or the log switched off during the wait posts nothing,
  a second replica never posts a second line in one cooldown, a flood of messages posts one line and the daily cap holds; the fake
  provider answers after 40 ms because the log watcher records the trigger just after the chime watcher queues its job) hold it. The
  `chime_` toolkit is `chat_chime_test.go`: `newChimeEnv` and `withChimeRuntime` (every roll won, the gap one message, the typing beat
  zero, each dial keeping its real bar and cooldowns).
- The web captcha adds no handler group: its routes are HTTP routes on the bot's server, not dispatcher handlers.
- The Settings module (priority 239, `settings.go`) adds one handler group, `1`, for the typed-reply door below; its other entry points are `/settings`, the callbacks and the deep link. `/settings` goes through `helpers.WrapCommand`
  with `settingsDesc.RequiredChecks` of `requireSettingsAccess()` alone (`settings_gate.go`: a private chat passes at
  once, because the private list needs no group; in a group a live creator or administrator from
  `lockdownAuthorityMember`, the body of `requireLockdownAuthority(false)`, never the admin cache, then the owner gate
  below). In the bot's private chat `/settings` sends the group list (`settingsPrivateList`) as a new message in the
  user's language, built only from the sender's own ID with a database read (`settingsHubLookup`, default
  `adminindex.ListForUserFresh`) and no Telegram call; a failed read is one plain `settings_check_failed` reply. An administrator the gate refuses gets the plain public reply `settings_refuse_owner_only` to the command with
  no keyboard, and an undecided gate `settings_check_failed` (D-13); a plain member still gets the lockdown check's
  `chat_status_user_admin_cmd_error` and never an owner-only text. The command is not `Disableable`, and it re-enters for
  anonymous admins through `RegisterAnonymousAdminHandler("settings", ...)`: the tapper becomes the opener, is checked
  live and gated like anyone else (`anonPipelineHandler` re-runs `RequiredChecks`, so an anonymous owner gets the choice
  message and an anonymous gated administrator `settings_refuse_owner_only`). The `settings|` callback is registered with `callbackquery.Prefix("settings|")` and no
  `SetAllowChannel`, because a menu is never a channel message.
  `LoadSettings` ends by calling `LoadSettingsInput` (`settings_input.go`), which registers `/cancel` through
  `helpers.WrapCommand` (its one check, `settingsInputPrivateOnly`, passes only in the bot's private chat and never
  replies; it is not `Disableable`) and the typed-reply door (below). A `/cancel` sent anywhere but the bot's private
  chat is not the bot's command and is never ended: `settingsCancelPassOn`, a raw handler registered at group 0 just
  before the pipeline's `/cancel` (a second documented exception to the `WrapCommand` rule, beside the StaffActions
  interceptors; it matches through the `CheckUpdate` of the command handler `helpers.NewBotCommand` builds), takes it first, replies and writes nothing,
  makes no Telegram call and returns `nil`. In this gotgbot `nil` leaves the group and moves on to group 1 and later, while
  `ext.ContinueGroups` would only try the next handler of group 0, which is the pipeline's `/cancel` that ends the update
  (so a member's `/cancel <spam link>` would skip aispam, antiflood, locks, blacklists, filters, the log channel and the
  late raid flood counter, which now see it like any other text, and group 12 counts it as an unknown slash word). `/cancel` deletes the sender's own wait and
  marker (the keys are built from the sender's ID alone) and answers `settings_edit_cancelled`, or
  `settings_edit_cancel_nothing` when there was none, when a write holds the wait, and without Redis.
  The typed-reply door (`settings_input_door.go`, `settingsModule.settingsInput`, registered by `LoadSettingsInput` with
  `handlers.NewMessage(settingsInputIsPrivate, ...)` at group `settingsInputGroup` = 1, after the group-0 commands and
  before every group that could end a private update) reads the owner's next private message after Set. A candidate is a
  new private message whose sender is the chat itself (not the bot, not a Telegram service identity), with no
  `rich_message`. A message that looks like a command (`settingsInputLooksLikeCommand`: a `bot_command` entity at offset 0
  or a slash followed by a non-space, in the text or the caption) is never content: a registered command (a name
  `botCommandName` accepts for this bot and `helpers.IsBotCommand` knows) returns `ext.ContinueGroups` at once with no I/O;
  any other (an unregistered word, or a command addressed to another bot) is a slash text, which with a live wait goes
  through the album gate and the live checks below and, once authority holds (editor path and list path alike,
  `refuseSlash`), is refused with `settings_edit_refuse_slash`, a blank line, `settings_edit_still_waiting` and the page's or
  list's Cancel button, the wait kept, not claimed and not extended, nothing stored (quick task 261116-wh3); with no wait
  or only a marker a slash text is untouched and the marker stays. Anything else that is not a candidate, and a sender with
  neither a wait nor a marker, returns `ext.ContinueGroups` with no reply, no write and no Telegram call, so ordinary
  private chat is untouched. The order is
  fixed, each step refusing before the next: `settingsInputRead` (an error or no Redis is not the door's); no wait but a
  marker is one plain `settings_edit_wait_ended_note` naming the part (the marker taken with `GETDEL`, so two deliveries
  answer once; nothing is saved); with a live wait, a message whose `media_group_id` is 1 to 20 digits passes the album gate
  (`xenobot:settings:inputalbum:<user>:<media_group_id>`, `SET NX EX 30`, first wins) before the live checks and the claim, so an
  album is checked and saved once, the items that lost the gate get no reply and no Telegram call, a refused album gets one
  refusal and a late one the one wait-ended reply, and a Redis error ends the update with no write; the live `getChatMember` of the sender, the owner gate (`settingsGate`), the right of
  the part (`settingsRightRefusalFor`, and `chat_status.IsBotAdmin` on Rules), a live `getChat` of the group, the
  stored state, `settingsEditCheck`, `settingsInputClaim`, the part's apply function, `settingsInputFinish`. A lost
  authority ends the wait and answers one plain reply (a non-admin status or a Telegram 4xx other than 429 at
  `getChatMember` or `getChat`, and a chat that is not a group or supergroup: `settings_edit_refuse_access_lost`; the gate
  refusing an administrator: `settings_gate_owner_only`; a lost right: `settings_no_change_info` or
  `chat_status_bot_not_admin`; every reason except `settings_edit_refuse_access_lost`, whose text says it, is followed by
  a blank line and `settings_edit_wait_stopped`, so the person knows the next message is not read). The Rules bot check
  proceeds only when `chat_status.IsBotAdmin` is true, as the command does; because that predicate returns a bare bool,
  a false is classified by one live `getChatMember` of the bot (`botCheck`): a definite non-administrator status or a
  Telegram 4xx other than 429 ends the wait with `chat_status_bot_not_admin`, while a 429, a 5xx, a transport error, a
  timeout, or a live answer that says the bot is an administrator keeps it with `settings_check_failed`. An answer that cannot be established (a 429, a 5xx, a transport error, a timeout,
  an undecided gate, an unreadable page) answers `settings_check_failed` and keeps the wait. A message the check refuses
  is a reply with the reason, a blank line, `settings_edit_still_waiting` and one Cancel button, and the wait is neither
  claimed nor extended (its message ID is noted on the wait by `settingsInputNoteRefusal`, so that Cancel button ends this
  wait); a write that fails after the claim releases the claim and answers the same way with
  `common_settings_save_failed`. A save sends the page as a new message in the private chat (with
  `settings_edit_saved_text`, `_media` or `_buttons`, plus `settings_edit_caption_ignored` when a caption was not used and
  `settings_edit_album_cut` when the saved message came from an album)
  and edits the prompt to `settings_edit_prompt_closed`, best effort. No log line of the door carries the message text,
  a caption, a button name, a link or a file ID. The media part stores what `/setwelcome` or `/setgoodbye` by reply stores (a GIF saved from Phase 12 on as `db.ANIMATION`, one saved earlier as a document, the caption not used, the text
  and buttons kept) and the buttons part what they store for the same lines, replacing the set, but the editor refuses a link
  that is not http or https instead of dropping it (EDIT-05). On the Rules page the three parts go through `settingsInputReply.applyRules`
  (`applyRulesText`, `applyRulesMedia`, `applyRulesButtons`), so Rules media and buttons store what the Welcome's store for the same
  message, with the same saved page, album gate and caption note. The typed reply is the sixth door of `TestSettingsGateAllDoors`.
  Since Phase 19 plan 19-04 the door has a list branch (M43): `run` first asks whether the wait's page is a registered list page
  (`settingsListByPage`) and, when it is, hands the reply to `runList` (`settings_list_input.go`), which sets `settingsInputReply.list`,
  judges authority with `authorize(def.Right)` and calls the table's `Typed` handler; the editor's path below that check is
  byte-identical (every Phase 11 and 12 door test passes unedited). `authorize(right)` is the shared judgement: the live
  `getChatMember` of the sender, the owner gate, the bot's first half (`settingsRightBotFirst`), the member's part
  (`settingsRightRefusalFor`), the bot's second half (`settingsRightBotAfter(..., true)`, which names `chat_status_bot_restrict_group_error`
  for a typed reply, U-9) and a live `getChat`. After `authorize` the door re-evaluates the owning page's `Hidden` hook against
  the live group (`pageGone`) in the editor branch (a hooked definition names its page through `settingsEditPageDef.OwnerPage`,
  `h` for every event message definition), the single-value typed branch and the list branch; a page now hidden (a group made a
  Staff Group during the wait) ends the wait with `common_callback_invalid_request` and stores nothing (SET-05). The Blocked
  sources page is left to its own handler, which answers `staff_unset_not_staff`. The old Rules bot check is the same call in the second half. A bot half that the
  commands' cached predicate refuses is classified by `botCheck`, one live `getChatMember` of the bot: a definite answer that the bot
  lacks the right (not an administrator, or without `can_restrict_members` for the blacklist), or a Telegram client error, ends the wait
  with the refusal; a 429, a 5xx, a timeout or a live record that shows the bot can keeps it with `settings_check_failed`. The list
  parts are the static table `settingsListParts` (`(b,w) (i,k) (i,y) (e,n) (e,c) (v,s)`, the last the Blocked sources page's source), which `settingsInputValidPart` accepts besides
  the editor's, so a marker or wait of a list part parses whether or not its page is registered. A message after the wait ended
  answers `settings_entries_wait_ended_note` naming the part (`settings_entries_part_*`) for a list part and the editor's note
  for an editor part. A list refusal draws its Cancel with the table's `CancelCode` (`renderSettingsInputRefusalCode`).
  The two-step add (Phase 19 plan 19-06, `settingsListTwoStep`) is run by the engine, never by a page: `runList` hands a part of a table
  with `TwoStep` set whose static `Step` is 1 and whose `Next` is set to `listStepOne` and a step-2 part to `listStepTwo`; a one-step page keeps
  the table's `Typed`. Step 1 needs text (`r.msg.Text`; a media message is `settings_edit_refuse_need_text`), normalises it with the table's
  `Normalise`, refuses a blank result with `settings_entries_refuse_blank` (the engine's own check: `strings.Fields` of U+3000 is empty) and runs its `Check`: a refusal (a finished text) keeps the wait at step 1 through `refuse` (not extended, the refusal's Cancel noted
  on the wait), so the next message is read as the keyword again, and an error is `settings_check_failed` with the wait kept. An accepted step 1 is one
  `settingsInputAdvance` (the normalised entry in `w`, this message's ID in `q`, a new nonce, ten fresh minutes: a lost advance, from a second
  delivery, a Cancel or a newer Add, sends nothing), then the step-2 prompt is sent as a reply to the step-1 message and recorded as `m`
  (`settingsInputSetPrompt`; the send has its own 10 s bound and the record its own detached context, so a slow send never leaves `m` unrecorded) and the step-1 prompt is edited to `settings_entries_step_done` with no keyboard. When the step-2 prompt cannot be sent, the advanced wait is ended instead (`settings_check_failed`, a blank line and `settings_edit_wait_stopped`, best effort) and the step-1 prompt is edited to `settings_edit_prompt_closed` with no keyboard, so the add starts over (SET-03). Step 2 ignores with no reply a message
  whose ID is not greater than `q` (U-11: a redelivered keyword message is never stored as the content), extracts the content with
  `content.ExtractTypedNoteOrFilter(msg, w, IsFilter, the sender's language)` (a refusal is `DataType == -1`, which the commands read the same way,
  because the result is created holding the "needs content" text and never cleared; the wait stays with `w`), runs `Check` again (a refusal now ends
  the wait through `endWith`: the text, a blank line and `settings_edit_wait_stopped`), claims, calls the table's `Apply` and finishes: a saved entry
  is answered with the list page as a new message at the page holding it with `✅ ` and `SavedKey` naming the entry, the page's `Notice` line and
  the album note, and the step-2 prompt is closed; a taken one (another admin's entry or the cap reached between the steps) finishes and ends with
  its text; a failed write releases the claim and answers `common_settings_save_failed` with the wait kept. Neither `w` nor a keyword is ever logged,
  put in callback data or in a button label; the prompt shows it escaped and cut at 100 code points.
  After a group `/settings` passes its checks and the choice message is sent, `settings()` refreshes that group's roster
  record through `refreshChatAdminIndex` (at most two Telegram calls, a 10 s context, the error only logged), the
  second repair path after `/admincache` (D-07, MENU-10). It runs after the reply, so a slow or failed refresh never
  delays or changes what the sender sees, and a gated or refused sender, who never reaches the handler, never triggers it.
- The settings menu's private entry is `RegisterDeepLinkHandler("settings_", settingsStartDeepLink)`, the Open in private
  button's `/start settings_<chat id>`; `help.go`'s `start` is not edited and the router picks the longest prefix. The
  payload is parsed strictly (`parseStaffChatIDArg`: an optional minus, digits, at most 20 characters, a negative
  result; anything else is `settings_start_invalid` with no Telegram call) and never authorizes anything. The order is
  fixed and each step refuses before the next runs: the strict parse; a live `getChatMember` of the user in that group,
  which must show the creator or an administrator (a Telegram 4xx other than 429, and any non-admin status, answer
  `settings_start_not_admin`; a 429, a 5xx, a transport error or a timeout answers `settings_check_failed`); then the
  owner gate, `settingsGate` on the member record that check returned (`settings_start_owner_only` for an administrator
  it refuses, `settings_check_failed` when it cannot decide, so a gated administrator costs no `getChat`); then one
  `getChat` of the group (a 4xx other than 429, or a chat that is not a group or supergroup, answers
  `settings_start_not_admin`; anything else that fails `settings_check_failed`). Errors are classified by
  `isTelegramClientError`, never by wording, and the deep link no longer answers `settings_cannot_open`: a plain member,
  a chat the bot is not in, a gone chat, a channel and any unrecognised 4xx wording get the same words, because the
  payload is attacker-controlled text and a different answer would tell anyone whether the bot is in chat X
  (`TestSettingsStartDeepLinkSameAnswer`). Every refusal is a plain reply with no keyboard. The Main page is sent to the
  private chat in the user's language, its buttons carrying `c` (the group's chat ID) and no opener field. A `/start`
  with extra words (`settings_ -100`) has an unexpected argument count, so `start` ignores it and the handler never runs.
- The Details button's deep link is `RegisterDeepLinkHandler("pmcopy_", pmCopyDetailsDeepLink)` (`event_message_pm_details.go`,
  plan 22-06, PMSG-04, D-20), registered from that file's `init`, so `help.go` and `deeplink_router.go` are not edited; deep
  links run in private chats only. The payload is attacker-controlled and authorizes nothing: `parsePMCopyDetails` accepts
  exactly `pmcopy_` and 22 characters of `A-Za-z0-9_-`, the record is read by the token alone (`pmCopyDetailsGet`, Data:
  `xenobot:pmcopy:det:<token>`) and the stored copy is sent, with `media.SendGreetingMessage` (no header, no reply target), to the
  opener's private chat only when the record's `u` equals the opener's user ID. A malformed payload, an unknown or expired
  token, a record that does not parse, a Redis error and an opener the record does not name all get one neutral reply,
  `eventmsg_pm_details_none` in the opener's language (`msg.Reply` inside the handler), which names no group, event or person,
  so nobody can learn whether a token exists or whose it is. The punished person may open it again until the record expires.
  No line logs the token, the copy or a name (`TestPMCopyDetailsDeepLink`; through the dispatcher, `TestPMCopiesEndToEnd`'s `not started`).

## Callbacks

- Encode/decode only through `xenobot/utils/callbackcodec` (`<ns>|v1|<url-encoded>`, 64-byte cap). Never `strings.Split`.
- `encodeCallbackData` returns `""` on overflow, which ships a dead button. Put user text in Redis behind a short token.
- The staff namespace's history list is `a=rc&o=<offset>` (the `/staff` panel's Recent actions, and its Prev and Next).
  Paging uses an offset cursor, not a page number, so a page shrunk to the 3800-unit cap hides no entry: Next starts
  right after the last line shown. Callback data carries only numbers or tokens, never names or reasons, and the
  handler refuses an offset outside 0..`staffHistoryMaxOffset` as expired.
- Undo is `a=ya&r=<record id>` (the button on a finished summary, any live Staff Group member) and `a=yc` / `a=yn&t=<token>`
  (the undo card's Confirm and Cancel, Confirm only by the member who pressed Undo). The staff action Confirm (`xc`)
  refuses an undo card and the undo Confirm refuses an action card, so a replica on older code never runs an undo card.
  A press from a service identity (`staffServiceUserIDs`) is refused with "post as yourself" at Ask and Confirm before
  any lookup, and another member's tap on an undo card gets the presser-only alert. On a record whose undo was claimed,
  Ask and Confirm say whether that undo is running, was interrupted, undid something or changed nothing
  (`staffUndoStateOf`, through `staffUndoClaimedText`), and post nothing else.
- The history detail view is `a=dt&r=<record id>&o=<offset>` (`r` is the `staff_actions` row ID, `o` the list offset
  Back returns to). The record is loaded fresh and refused unless its `staff_chat_id` is the pressed message's chat, so a
  forged or replayed button naming another Staff Group's record shows nothing. A zero, negative, non-numeric or
  over-63-bit ID is answered as expired before any read. The view reads only the audit record and the current link list
  and makes no Telegram call to linked groups; an unfinished record's stale pending groups are shown as interrupted
  without writing anything. While `staffActionUndoable` holds it also shows the same `a=ya&r=<record id>` Undo button as
  the summary, above Back; that press goes through `staffUndoAsk` like any other, so every undo check runs again and the
  button grants nothing by itself. Once an undo is claimed the button is gone and the view shows who undid it and each
  group's undo result. The Recent actions line and the detail view show the undo's state from the stored undo outcomes
  (`staffUndoStateOf`, with the list's count from `TallyActionGroups`' `UndoDone`), never from the claim alone: undo
  running, undo interrupted (unfinished with a heartbeat older than `staffTargetLockTTL`; its pending groups are shown
  as interrupted without writing anything), undone (at least one group undone) or undo changed nothing. The Undo button
  shows only while `staffActionUndoable` holds.
- The `lockdown|v1` namespace is the lockdown alert's buttons (`lockdownAlertCallback`, registered with
  `callbackquery.Prefix("lockdown|")` and `SetAllowChannel(true)`: gotgbot drops a callback from a channel message
  otherwise, and the buttons on the log channel copy would be dead). Field `r` is the alert copy row's ID: the handler
  loads that row and its lockdown fresh and takes the locked chat from the lockdown row, never from the chat the button
  sits in or from the callback data. Every press is checked in this order, each step refusing before the next runs: a
  Telegram service identity (`staffServiceUserIDs`) is answered "post as yourself" (`lockdown_alert_post_as_yourself`)
  before any read; `r` must parse (`lockdownParseCopyID`, 1 up to the largest 63-bit value) and name an existing copy,
  else "no longer valid"; the copy row is honoured only on the chat it was posted in (`dest_chat_id` equals the pressed
  message's chat), else "no longer valid" with no lockdown read and no presser lookup; a card's Confirm (`lc`, `bc`,
  `rc`) or Cancel (`x`) is honoured only on a card of that copy (`lockdownIsCardOf`: a message that replies to the copy's
  message and is not the copy itself), else "no longer valid" with no lockdown read, no presser lookup and no edit, so
  forged card data sent on the alert copy or another message edits nothing (`TestLockdownAlertForgedCardPress`); the
  lockdown must exist; a lockdown that is not active makes the press stale (below); only then does the action run. Every path answers the
  callback query exactly once.
- Actions: Lift is `a=lk&r=..` (first row of the alert), Ban recent joiners is `a=bn&r=..` (second row; the label
  carries N, or a generic label when N is 0 or unreadable) and Revoke link is `a=rk&r=..` (third row). Each ask posts a
  confirm card that replies to the pressed message, with Confirm `a=lc`, `a=bc` or `a=rc` (`&r=..&u=<asker>&e=<expiry>`)
  and the shared Cancel `a=x&r=..&u=<asker>`. The cards are stateless: the asker `u` and the expiry minute `e` (unix
  minutes, five minutes ahead, `lockdownCardLifetime`) travel in the data, so they work without Redis, and only the
  asker may confirm or cancel (another user is answered "not yours" and nothing is edited). `lockdownParseAsker` and
  `lockdownParseCardFields` accept only positive 63-bit integers for `u` and `e`: a Confirm with a bad field is answered
  "no longer valid" before any presser lookup, and Cancel needs only a valid `u`. Expiry is lazy, with no timer and no
  Redis key: a Confirm whose `e` is before the current unix minute edits the card to `lockdown_alert_card_expired` and
  lifts, bans or revokes nothing. Cards are edited to a final text and never deleted.
- Authority is a live `getChatMember` of the locked chat, at the ask and again at Confirm; never the admin cache, never
  membership of the Staff Group and never the chat the button sits in, and a failed lookup refuses
  (`lockdown_alert_check_failed`). Lift and Ban need the creator or an administrator with `can_restrict_members`
  (`lockdownButtonAuthority`): an administrator without that right is answered `lockdown_alert_no_restrict`, anyone
  else `lockdown_alert_not_admin`. Revoke needs the creator or an administrator with `can_invite_users`
  (`lockdownInviteAuthority`); the restrict right is not enough.
- A press on a button of a lockdown that is not active (lifting or lifted) is judged before any action
  (`lockdownStalePress`): it answers "Already lifted by X at T", changes nothing, posts no card, and closes that copy at
  once (`lockdownCloseSlotNow`, or edits a confirm card of that copy to the same text; any other message is left as it
  is). The copy row names its own lockdown, so the
  handler never looks at the chat's current lockdown and an old alert's button cannot reach a newer lockdown of the
  same group.
- Revoke link is shown only while the copy's stored link is one the bot can revoke (`lockdownLinkRevocable`: a link in
  full, so one the bot made) and no revoke was recorded. The link revoked is always the one stored on the pressed copy,
  never anything from the callback data. Confirm calls `revokeChatInviteLink` through `lockdownPaced` first and records
  the revoke (`lockdown.RecordLinkRevoked`) only after Telegram confirmed it; a refused revoke edits the card with a
  plain reason (`lockdownRevokeRefusalKey`: busy, no rights, link not found, or a generic line; only descriptions that
  name the cause are mapped, so a bare 403 or "chat not found" gets the generic line; Telegram's own text goes to the log
  only) and records nothing, except that a refusal met after another admin's revoke was recorded (the lockdown is read
  again) shows `lockdown_revoke_already` instead.
- The `mreq|v1` namespace is the "I fixed it" button of a requirement mute notice (`memberReqFixedCallback`, `memberreq_fixed.go`,
  registered by `LoadMemberRequirements` with `callbackquery.Prefix("mreq|")` at group 0 and no channel permission, because a
  notice is never a channel message). The fields are exactly `a=f`, `h` (the hold row ID) and `u` (the held member), parsed
  strictly before any I/O by `memberReqParseFixed` (positive whole numbers of at most 19 digits, nothing else, the message
  present and in a group or supergroup; anything else is `common_callback_invalid_request`). The data is at most 52 bytes
  (33 typically) and carries no name, rule or text. Every press runs one fixed order under `memberReqFixedTimeout` (10 s), each step
  refusing before the next: (1) the strict decode; (2) the presser must be `u`, before any read, else `mreq_fixed_not_yours`
  (an admin is refused too and lifts a mute with `/unmute`); (3) the hold read fresh through `memberreq.GetHoldByIDFresh` and
  matched by its ID, the chat and the member alone (the stored notice message ID is never compared: the message edited is
  the one the button sits on, so a tap before the ID was stored, or after storing it failed, still works), else
  `mreq_fixed_stale`; (4) one live `getChatMember` through `memberReqPaced` that must show the requirement marker
  (`isMemberReqMute` against the hold's `mute_until`: an error is `mreq_fixed_check_failed`, anything else, including an
  admin's, staff, captcha, antiflood or warn-limit mute and a member no longer restricted, is `mreq_fixed_not_ours` with no
  write, the same on every repeat); (4b) the approvals, read through the cached `memberReqApprovedLookup` seam (the tri-state
  `approvals.IsUserApprovedContext`, never a fresh database read) only after the live marker check, so only a mute the
  requirements placed can be freed this way: an error is `mreq_fixed_check_failed` with nothing changed, and an approved
  member is judged clean for every rule, the name rules included, so the order continues at the permissions step (6) with no
  settings read and no lookup; (5) every enabled rule judged again against the current settings (`memberReqFixedJudge`,
  `memberReqSettingsLookup`; a rule now Off is not checked, an unreadable setting is `mreq_fixed_check_failed`): the name
  rules (`memberReqBroken`) on the live record, and the photo and channel rules with fresh lookups
  (`memberReqLookupBroken` with `memberReqLookupMode{Fresh: true, Classify: true, Names: &liveNames}`) that bypass both
  positive caches (a stale positive is deleted on a definite breach and a positive refreshes the cache) through the lookup
  pacer under `memberReqFixedLookupBudget` (5 s) of the press's 10 s, so at least 5 s remain for the unmute. The AI rule
  (Phase 15, D-23) is judged with the live record's names and ignores `Fresh`: it answers from the verdict cache, so the press
  is deterministic for unchanged names (the cached verdict, a breach or a pass, with no request, however often the button is
  tapped) and makes one provider call only for names with no verdict (a rename), through the breaker, the gate and the
  member's per-account budget inside that 5 s; a pass writes the baseline and deletes the marker exactly as a job does, a
  breach sets the marker, and an unknown (an error, a 429, a timeout, a shed, a paused check, any budget spent, a refusal, no
  tool call, a value outside 0 to 1) is `mreq_fixed_check_failed` with nothing changed; an AI that is not configured is inert,
  not broken and not unknown. The AI row never bypasses the cache for a press: a bypass would turn the button into a re-roll of
  a model whose sampling cannot be fixed, and one lucky pass would overwrite a cached breach for every group for 24 hours. A rule
  still broken is the definite answer and beats an unknown lookup: one to four broken rules are `mreq_fixed_still_broken` naming
  exactly them, and five or more (up to eight) are `mreq_fixed_still_broken_many` with the count of broken rules whose
  punishment is not Off (`memberReqStillBrokenText`); with nothing broken, an unknown lookup is `mreq_fixed_check_failed` and changes nothing,
  like an unreadable setting. A channel lookup for the member that cannot be answered is classified by one paced
  `getChatMember(channel, bot)`: a definite non-administrator status or a 400 or 403 makes the channel rule inert (not broken,
  no answer of its own), and a 429, a shed, a 5xx, a transport error, a timeout or an administrator bot stays unknown;
  (6) and (7) `getChat` and `resolveUnmutePermissionsWithLockdown` through `memberReqUnmutePermissions`,
  both before the hold is touched, any error being `mreq_fixed_check_failed` with nothing changed; (7b) Phase 14 review
  WR-04: when the fresh lookups of step 5 went beyond the cache (a flight was started or joined, `memberReqFixedJudge`'s second
  result), the live record is read once more through `memberReqLiveMember` right before the take and must still show the marker
  (`isMemberReqMute` against the hold's `mute_until`: an admin's `/mute` that landed during the lookups replaced it and is
  answered `mreq_fixed_not_ours`, never lifted; a read that fails is `mreq_fixed_check_failed`), with nothing changed either way
  and no extra request when step 5 made none (an approved member, a name-only group, all-cached lookups). The press's worst
  case is the hold read, the live record, the lookups (capped at 5 s), the permissions, this read, the lift and the edit, inside
  its 10 s; (8) the conditional delete
  `memberreq.TakeHoldByID`, on a context that survives the press's deadline, so of two taps on two replicas one wins and the
  other gets `mreq_fixed_stale`; (9) `memberReqLiftMute` with exactly those permissions, never `MutedPermissions`, and when it
  fails `memberreq.RestoreHold` puts the row back with the same ID, notice ID and every other column and the answer is
  `mreq_fixed_check_failed`, so the same button works on the next tap; (10) the toast `mreq_fixed_done` and the notice edited
  to `mreq_notice_fixed` with no keyboard, or, when the permissions came from an active lockdown, the alert
  `mreq_fixed_done_lockdown` and `mreq_notice_fixed_lockdown`; the edited message is rescheduled for deletion only when it is
  the hold's own stored notice (the notice ID is compared for that alone, never for the unmute: SEC-01). Since Phase 24 the
  stored notice is whichever message the requirement site posted, a group's custom mute notice or the default: a custom one carries
  the same button below its custom buttons and is always text, so the tap edits and reschedules it exactly as the default
  (`memberreq_fixed.go` is unchanged, `TestEventMessageMemberReqMute`). Only a hold with `welcome_held` (a join mute) then sends the held
  welcome, once, through `SendWelcomeMessage` after the query is answered, so Greet once claims the member only then; a
  message hold sends none. The query is answered exactly once on every path, in the group's language (`ctxTr` of the group
  callback): `memberReqFixedCallback` recovers from a panic and defers a single answer, as `settingsCallback` does. Every
  Telegram call goes through `memberReqPaced`, the edit of the notice is logged by its error code only and never changes the
  outcome, and a log line carries chat, user and hold IDs only.
- The `settings|v1` namespace is the settings menu (`settings_menu.go`, `settings_pages.go`). Fields: `a` action, `c` the
  group's chat ID (a menu opened in private), `u` the opener's user ID (a menu opened in the group), `p` page (`s` staff,
  `l` lockdown, `c` captcha, `f` antiflood, `w` welcome, `g` goodbye, `r` rules, `m` member requirements, `d` deletion, `n` warnings, `t` switches, `u` language, `o` log channel, `y` anonymous admins, `k` locks, `b` blacklist, `i` filters, `e` notes, `x` reactions, `z` timezone, `h` messages, `v` blocked sources, `a` access), `t` control, `v` the absolute target value (the Locks page's pager is its own
  action code `kg`, with `v` the absolute page, and the Blacklist page's is `bp` (not `bg`, which is the Deletion page's Bot goodbye row code and is held apart by `TestSettingsDeletionMemberCodesUnique`; the Deletion page's bot row codes `bw bg br ba bm` also rule out `ba` for the Blacklist's Add), with `v` the absolute page of at most four digits, `bx` its delete ask with `r` the row ID of 1 to 17 digits and `v` the page, and `by` the delete Yes with `r` and `e`, exactly 64 bytes at a 14-character chat ID and a 17-digit row ID, which is why `r` is bounded at 17 digits, U-5; Add is `bn` and Cancel `bc` with `t`, the action screen `bo` and `bs`, so the Blacklist page has the seven codes `bp bx by bo bs bn bc`; the Filters page has `ig ix iy ia ic` and the Notes page `eg ex ey ea ec` with the same fields, 17 list codes in all, every one with the owner field `c`; the Messages page has `hl` (a family's list, `t`), `he` (an event's screen) and the editor codes `hs hr hc hv hf` and `hq`, each with the field `k`, the event code, and the owner field `c`, plus `hp` (a private copy's switch, `k` and `v`), `ho` (a toggle of the hub's private copies block, exactly `t`, an option code of `settingsMsgPMOptions`, and `v`, with the owner field `c` and no `k`) and, on `he hs hr hc hv hf`, the field `d`, the destination: absent for the group message and `p` for the private copy, any other value an invalid request in step 1); `e` (confirm expiry), `r`
  (the lockdown row ID of a Lift card), `l` (the link row ID of an Unlink card) and `s` (Staff Group row ID) arrive with
  the confirm cards and the Link pick. Core action codes: `oh` open here (the choice
  message becomes the Main page), `op` open page `p` (also Refresh and a stepper's value button), `bk` Back to Main, `cl`
  Close, `tg` toggle, `st` set, `no` cancel a card back to page `p`; a page declares its own codes through
  `registerSettingsPage`, which panics at init on a duplicate page key or action code. Exactly one of `c` and `u` is
  present: `c` is accepted only on a message in a private chat and `u` only on one in a non-private chat, and each action
  takes an allow-listed field set (an unknown key is refused), all checked before any I/O. A page action may also declare `Validate`, a strict check of its own fields that runs in that same
  step 1, after the allow-list and before any I/O, and whose false answer is `common_callback_invalid_request`; a nil
  `Validate` keeps the fields allowed and not required. A `tg` or `st` press must also name a control its page registers
  (`settingsControlFieldsValid`), and a control may declare `Validate` of `v` and `Actions`, the core codes it accepts
  (`tg` and `st`; a press with any other code is refused in that same step 1, and nil keeps both); all run before any
  I/O. Steppers and toggles send the
  absolute target value (`v`), never a delta, so a double tap is harmless. Every press runs one pipeline, each step
  refusing before the next (`settingsPress.verify`): (1) decode and structure, refused with the alert
  `common_callback_invalid_request` (a missing message is `common_callback_message_unavailable`); (2) a Telegram service
  identity (`staffServiceUserIDs`) gets `lockdown_alert_post_as_yourself` before any lookup; (3) in a group menu
  `query.From.Id` must equal `u`, else `settings_not_your_menu`, with no lookup; (4) one live `getChatMember` of the presser
  in the group being configured (the message's chat for a group menu, `c` for a private one, after one `getChat` of `c`),
  creator or administrator, else `settings_not_admin`, and a failed lookup `settings_check_failed`; then (4b) the owner gate
  `settingsGate(b, groupID, query.From, member)` on that same record, before the private `getChat`: an administrator
  the gate refuses is answered the alert `settings_gate_owner_only` and an undecided gate `settings_check_failed`, each
  editing and writing nothing (D-10: a menu opened earlier is gated again on every press, Close included, so an
  administrator the owner has since shut out loses it at the next press, and deletes the stale message with Telegram's
  own delete); then (5) the right of the control. The callback is answered exactly once, only through `settingsPress.answer` (which calls
  `answerStaffCallback`; no settings file calls `query.Answer`; `settingsCallback` defers an empty answer after its
  recover, so a page that panics is recovered and still answers once), and the menu message is edited in place; Telegram's
  "message is not modified" is success, and a failed or rate-limited edit is logged once, never retried and never undoes
  a write. Close deletes the message and, when the delete fails, edits it to `settings_closed` with no keyboard. A page
  that cannot read its data is the cannot-open edit (`settings_cannot_open`, no keyboard, with the alert
  `settings_cannot_open_alert`). Every button's data is at most 64 bytes for a 14-character chat ID and a 10-digit user
  ID (a Lift or Unlink Yes also carries a row ID, which fits up to 17 digits); an encode that overflows is counted in `settingsScreen.Omitted` and logged, and a worst-case test fails on any.
  Registering a new page is one `registerSettingsPage` call from its own file's `init` plus its strings, and never edits
  `settings_pages.go` (the `Actions` field of `settingsControl` was added there once, in Phase 13). A private press makes two Telegram calls, `getChatMember` of the presser in `c` and `getChat` of
  `c`; an error of either that `chat_status.IsBotMissingError` recognises ("bot was kicked", "bot is not a member",
  "chat not found") is the cannot-open edit with its alert (`settingsPress.cannotOpen`, D-11), and every other error is
  the `settings_check_failed` alert with no edit. A `c` whose `getChat` answer is not a `group` or `supergroup` (callback data
  is not authenticated, so it can name a channel or a private chat the presser administers) is the same cannot-open edit
  with its alert and no write, as the deep link refuses it. A group menu's pipeline is unchanged.
- The Main page (`renderSettingsMain` in `settings_pages.go`, MENU-15) is a two-column grid with a status block. Each
  registered page is an "icon name" button (`a=op`, `p=<key>`, never a state in the label), two per row filled left to
  right in page order (`Order`, then `Key`), and an odd last one stays alone on a full-width row. An `OwnerOnly` page
  (`settingsMainEntry.OwnerOnly`, copied from the page) is never paired into the grid: for the live owner it gets its own
  full-width row after the last grid row, so the owner's grid and an administrator's differ by that row only, and an
  administrator's Main has neither the row nor the line. Each page's state is one `settings_main_state_line` (icon, page
  name and the page's `MainState`, or the unknown mark `settingsUnknownState` when it could not be read) in a status
  block of the body, in the grid's order with the owner-only line last, after the hint (and the owner line in a group
  menu) and one blank line; with no visible page there is no status block and no blank line, only the hint and the
  navigation row. The states are spliced as the pages return them and never name the Staff Group. The navigation row is
  `settingsKeyboard.navRow`: a private Main ends with Groups (`settingsHubGroupsButton`, the `shub|v1` press `a=lp&v=1`,
  at most 16 bytes, which `settingsHubCallback` answers by redrawing the list at page 1 in the same message; the page the
  user came from is not remembered) and Close, a group Main with Close alone, and every other page, Access included, with
  Back and Close. A page added by a later phase joins the grid by its `Order` with no edit to the renderer. After Phase 18
  Main had fifteen grid cells, after Phase 19 plan 19-03 added the Blacklist page (`Order` 46, between Locks and Welcome) sixteen,
  after plan 19-07 added the Filters page (`Order` 47, right after Blacklist) seventeen, and after plan 19-09 added the Notes page
  (`Order` 72, right after Rules) has its final eighteen
  (`s|l / c|f / n|k / b|i / w|g / r|e / m|d / t|u / o|y`, nine full rows and no lone cell; U-1 pairs Blacklist with Filters and Rules with
  Notes), then Access for the live owner and the
  navigation row, so eleven rows for the owner and ten for an administrator, and nineteen state lines in the grid's order with
  Access last. It is the one screen over the content-page row budget (eight
  rows private, nine in a group): in a private menu by two rows for the owner and one for an administrator, in a group menu
  by one row for the owner and none for an administrator, because Main has the same eleven and ten rows in both. That budget
  is for pages that carry controls and a body, Main carries navigation only, and Telegram's own limits (100 buttons, 8 to a row) are met by
  a wide margin. Neither fallback hub the UI-SPECs kept is built, because nothing forced one: the Phase 18 "More" hub (A18-A1,
  D-23) and the Phase 19 `📚 Lists` hub that would put the three list pages under one cell (A19-A1); the owner's phone check of
  Main at 11 rows is a live check in `19-SPIKE.md`.
  The Reactions page (key `x`, `Order` 73, right after Notes; plan of 2026-11-18, Part 2) adds a nineteenth cell, so Main is now
  `s|l / c|f / n|k / b|i / w|g / r|e / x|m / d|t / u|o / y` (nine full rows and Anonymous admins alone on the tenth), then Access
  and the navigation row: twelve rows for the owner and eleven for an administrator, and twenty state lines; a Staff Group's Main is
  `s|v / l|c / f|n / k|b / i|w / g|r / e|x / m|t / u|o / y` with the same row counts. The numbers in the sentences above are the
  history and the constants of `settings_main_test.go` are the current shape.
  The Messages page (key `h`, `Order` 74, right after Reactions; Phase 21, plan 21-06) adds the twenty-first cell for every chat that is
  not a Staff Group, so Main is now `s|l / c|f / n|k / b|i / w|g / r|e / x|h / m|d / t|u / z|o / y` (ten full rows and Anonymous admins
  alone on the eleventh), then Access and the navigation row: thirteen rows for the owner and twelve for an administrator, private and
  group alike (`settingsMainOwnerRows` 13). The page is `Hidden` in a Staff Group, so a Staff Group's Main is unchanged:
  `s|v / l|c / f|n / k|b / i|w / g|r / e|x / m|t / u|z / o|y`, twelve rows for the owner and eleven for an administrator, one row
  fewer than another chat's (`TestSettingsFwdBlockMainShape`, whose row count is `settingsMainOwnerRows - 1`).
  With the Conversations page (key `p`, Phase 20, an `OwnerOnly` row like Access, merged from main) Main is
  `s|l / c|f / n|k / b|i / w|g / r|e / x|h / m|d / t|u / z|o / y`, then Conversations and Access for the live owner and the
  navigation row: fourteen rows for the owner and twelve for an administrator, private and group alike (`settingsMainOwnerRows`
  14, `settingsMainOwnerOnlyRows` 2); a Staff Group's Main keeps Messages hidden and shows Conversations, thirteen rows for the
  owner and eleven for an administrator (`TestSettingsFwdBlockMainShape`).
  The Blocked sources page (key `v`, `Order` 11, quick task 261113-tjj) is the one page that exists for a Staff Group only (its `Hidden`
  hook, below), so every other chat's Main keeps the eighteen cells, the constants `settingsMainShapeGroup`, `settingsMainShapePrivate`
  and `settingsMainOwnerRows` and the nineteen state lines above. A Staff Group's Main hides Deletion (`d`) and shows Blocked sources, so
  it has eighteen grid cells too, `s|v / l|c / f|n / k|b / i|w / g|r / e|m / t|u / o|y` (nine full rows, Blocked sources paired with
  Staff), then Access for the live owner and the navigation row: the same eleven rows for the owner and ten for an administrator the owner
  gate admits, in a private and in a group menu, and nineteen state lines (`TestSettingsFwdBlockMainShape` holds the four shapes).
  The Main states of the six Phase 18 pages are database reads only, a failed read is the unknown mark on that page's line
  alone, and drawing Main makes no Telegram call of its own (`TestSettingsMainPhase18`); `settingsMainWorstState` holds
  the length test to the longest of them in every language (the Warnings line at limit 100 with the longest action word,
  Switches at 3, Locks at 22, the longest language name with its flag, and since Phase 19 `In private` and `99999/150`, the
  widest capped count). The Blacklist line is the fresh count of the chat's words in digits in a private menu, the unknown mark when
  the count failed and `In private` in a group menu, where `MainState` is not called (`PrivateOnly`).
- The private group list and the pick (`settings_hub.go`, MENU-09, MENU-13). The list is a message in the bot's private
  chat: the header with the Groups page name, `settings_list_intro`, `settings_list_hint` (it names `/admincache` and
  `/settings` in the group, the two repair paths), a `Page N/M` line only when there is more than one page, one
  full-width button per group, a paging row and Close. Zero groups is the one neutral text `settings_list_empty` plus the
  hint with Close only, byte-identical for a stranger, a gated administrator and an owner with no recorded group; one
  group is still a one-button list (D-03). Rows are the plain title (a button label is plain text that Telegram never
  parses, so it is not HTML-escaped; line breaks and runs of spaces collapse to one space, trimmed, cut at 32 code
  points with an ellipsis appended, the chat ID when the title is empty), sorted by the lower-cased collapsed title in
  code point order, ties by chat ID ascending, 8 a page (`settingsHubSort`, `settingsHubLabel`); a user with more than
  999 pages (7,992 groups) sees the last page as the limit. A gated administrator's group is not listed
  (`adminindex.ListForUserFresh`: a creator row, or an administrator row with the switch on or no creator row at all). The
  message text names no group. The list's own buttons are the `shub|v1` namespace (registered with
  `callbackquery.Prefix("shub|")` and no `SetAllowChannel`, no handler group): `lp` with exactly `a` and `v` (a whole
  number of 1 to 3 digits; 0 and anything else is `common_callback_invalid_request`, a number past the last page shows the
  last page) and `cx` with exactly `a` (Close, deleting the message or editing it to `settings_closed` when the delete
  fails). `settingsHubCallback` accepts a press only on a message in a private chat, refuses a Telegram service identity
  (`staffServiceUserIDs`) with `lockdown_alert_post_as_yourself` before any read, rebuilds the list from `query.From.Id`
  and never from the callback data, so a replayed or forwarded list button shows the presser their own groups, and
  answers the query exactly once (a failed read is the alert `settings_check_failed` with no edit). The roster is a hint,
  never authority. Every button's data is at most 64 bytes (a pick for `-1001234567890` is 33, a paging button 18, Close
  12) and carries no title, name or Staff Group.
- The pick is the core action `pk` of `settings|v1` (`settingsActPick`, exactly `a` and `c`, private only, no page may
  register it). It runs the whole press pipeline, so the live `getChatMember`, the owner gate (step 4b) and the one
  `getChat` all run before anything is shown, and on success edits the list message in place into that group's Main page
  (the list message is never deleted and never turned into the cannot-open edit). Because `c` is attacker-controlled,
  the pick overrides two mappings of the other actions (`settingsPress.verify`): every non-admin status and every
  Telegram client error (`isTelegramClientError`, any 4xx other than 429, by class and never by wording) at the member
  lookup or at `getChat`, and a chat that is not a group or supergroup, answer the alert `settings_pick_unavailable`
  with the list left exactly as drawn, nothing written and one answer, whether or not the bot is in that chat
  (`TestSettingsPickSameAnswer`); a 429, a 5xx, a transport error or a timeout answers `settings_check_failed`; a proven
  administrator the gate refuses gets `settings_gate_owner_only`, and an undecided gate `settings_check_failed`. The pick
  is the fifth door of `TestSettingsGateAllDoors`. Every other private action keeps the step-4 mapping above, so a forged
  `c` on `op` or `tg` can still meet the cannot-open edit (known note: the class rule is scoped to the pick and the deep
  link, research Pitfall 7).
- The Staff Group page (`settings_staff.go`, page `s`) declares four actions: `lk` Link (with an optional `s`), `ua` Unlink
  ask, `uy` Unlink Yes (with `e` and `l`) and `pg` (with `v`, the page of the read-only panel, parsed by `settingsParseNumber`
  and clamped; a value that is not a number is an invalid request). `s` is the staff_groups row ID, never a chat ID:
  a pick lists the presser's own Staff Groups again (`staff.ListStaffGroupsByOwner`), takes the row whose ID equals `s`
  (never a position, so a list that was reordered since it was drawn cannot link another group), and only then makes
  `resolveNamedStaffGroup`'s live creator check. An `s` that is not a positive number of at most 10 digits is an invalid
  request; one that names no row of the presser is refused with `staff_link_refuse_not_staff_owner` and links nothing.
  Link without `s` makes `/linkstaff`'s own decision over the same live list (`decideOwnStaffGroup`): none is
  `settings_staff_no_group`, one match with a group that could not be verified is `staff_check_failed` (never a one-button
  picker), one clean match links at once, and several make the picker, which lists at most 8 and adds
  `settings_staff_pick_more` (how many are missing and that `/linkstaff <id>` links any of them) when there are more.
  The Unlink card is the shared two-tap card of `settings_card.go`: `settingsCardRows` adds `[Yes | No]` and the
  navigation row (it calls `settingsCardRowsTo(k, yes, no)`, the sibling that takes the No fields of the caller, `{a: no, p: page}`
  for `settingsCardRows`, so the list pages' delete card can return to the pager page the ask came from, M40), Yes carries `e` (unix minutes, `settingsCardLifetime` 5 minutes ahead, a variable only for tests), expiry
  is lazy (`settingsCardExpired`: a Yes whose minute is past redraws the page with `settings_card_expired` and runs
  nothing, an `e` that is not digits only, positive and 63-bit is an invalid request), there is no timer and no Redis
  key, and Yes goes through the whole press pipeline and then the action's own live checks (`runUnlinkGroup` checks the
  creator of both groups again). A card binds the object it was drawn for (D-33): Yes carries `l`, the `staff_group_links`
  row ID, parsed by `settingsCardObjectID` (a positive 63-bit number of at most 19 digits, else an invalid request
  answered before any lookup, like `e`), and after the live authority checks the link current for the group is read and
  a link under another ID (the card's was unlinked and the group linked again, perhaps to another Staff Group) is
  answered `staff_unlink_not_linked` with nothing removed. The Lockdown page's Lift card uses the same helper.
- The Lockdown page (`settings_lockdown.go`, page `l`) declares two more actions besides its trigger controls: `ls` Lift
  ask and `ly` Lift Yes (with `e` and `r`, the `chat_lockdowns` row ID the card was drawn for, parsed like `l`). The Lift row is the first content row, drawn only while the chat's lockdown is
  active (`models.LockdownStateActive`, a confirmed one or not); a lockdown being lifted, or none, shows no Lift. Both
  actions declare `settingsRightRestrict`, so each press judges a live `getChatMember` record at the ask and again at
  Yes (a demotion in between is refused with the alert `settings_no_restrict` and edits nothing). The ask reads the
  lockdown fresh (`lockdownCurrentLookup`): none, one being lifted or an unreadable state redraws the page with the
  command's own text (`lockdown_not_active`, `lockdown_lift_in_progress`, `lockdown_state_failed`) and draws no card;
  an active one draws the card `lockdown_alert_lift_ask` (`renderSettingsLockdownLiftCard`, the stored group title
  escaped and spliced in after translation). Yes goes through `settingsCardExpired` (an expired minute redraws with
  `settings_card_expired` and lifts nothing), answers the press empty first, then lifts only through
  `applyLockdownLiftOf` (`applyLockdownLift` for one confirmed row: it reads the chat's current lockdown once, and a row
  under another ID than `r` is `liftApplyLost`, `lockdown_already_lifted`, with nothing lifted, so a stale Yes can never
  lift a newer lockdown); the menu never calls `setChatPermissions`, `BeginLift` or `FinishLift` itself. Every outcome redraws the page with the command's words as a notice
  (`lockdownLiftApplyText`), and a recorded lift redraws it before anything is announced (the announcement waits for a
  pacer slot, up to a minute, and the card with its live Yes must not stay on screen meanwhile). A lift from a private
  menu is then announced through `lockdownAnnounceLift`; a lift from a menu opened in the group wakes the worker and then
  calls `postLockdownLiftEvent` with the default switched off, because the redrawn menu already says it in that same chat and
  a second public default would say it twice: the group's custom `locklift` message is posted as a new message when one is
  stored (content and Silent off), and nothing stored, Silent, a read error or a refused custom message keep today's single
  redraw (D-22). The page never starts a lockdown.
- The Access page (`settings_access.go`, page `a`, `OwnerOnly`) is the owner switch "Admins can change settings". It
  declares control `s` and the page action `ay` (Yes, with `e`), both with `settingsRightOwner`. An `OwnerOnly` page is
  drawn and opened only for the live creator: `settingsMainEntries` skips it without calling its `MainState` unless the
  viewer is the owner, and `openPage` refuses it for anyone else with the alert `settings_access_owner_only`, editing
  nothing, so a forged `op`, `no` or Refresh naming page `a` is refused too. `settingsView.Owner` (the press's own live
  member record is the creator, in a group menu and in a private one, and in the deep link) is distinct from `Creator`
  (a private menu of the creator, which gates only the Staff Group title, D-32). The toggle with `v=1` (`tg` and `st`
  alike) draws the shared two-tap card (`settings_access_confirm`) and writes nothing; Yes runs `settingsCardExpired`
  (an expired minute redraws the page with `settings_card_expired`, a bad `e` is an invalid request) and writes ON
  after the whole press pipeline, so a Yes by someone who is no longer the live creator is refused; `v=0` writes OFF at
  once, and any other `v` is an invalid request. Both writes go through `applyAdminsAllowed`, which refuses a status
  other than creator (`accessRefusedNotOwner`, behind the right), writes through the `settingsAccessWrite` seam
  (`menuaccess.SetAdminsAllowed`) and returns the value to draw: the requested one after a write, the unchanged one
  after a failure, which redraws the page with `common_settings_save_failed`. The page and the gate read the switch
  through the same fresh `settingsAccessLookup` seam, there is no cache key to invalidate, an unreadable switch is the
  cannot-open edit on the page and the unknown mark on Main, and a flip is announced nowhere (no group, Staff Group or
  log channel message, D-11).
- The Member requirements page (`settings_mreq.go`, page `m`, `Order` 80, icon 🛂, `settings_page_mreq`, between Rules and
  Access) registers from its own file through `registerSettingsPage`, so `settings_pages.go` is not edited. It reads
  through `memberReqSettingsLookup` (`memberreq.GetSettings`, the cached `member_requirements:<chat>` key, the one read
  that the page, Main and the message watcher share; the key is in `skipLocal`).
  Main's state is Off when every rule is Off (whatever the two switches say), `{n} on` for the n rules that are not Off
  (n up to 8), and the unknown mark when the read failed; a chat with no row draws every rule Off and both switches Off, and a read
  creates nothing. The body is the intro, the all-off line while every rule is Off, one line per rule of `memberReqRules`
  in table order (icon from `memberReqActionIcon` plus the option word), the Check on join and Delete messages lines, the
  cannot-work block (below) and the six hints (`settings_mreq_hint_lookup` follows the blank-name hint); a failed read is
  the cannot-open edit. The keyboard is the rule grid, the switch row and the navigation
  row, six rows in a private and in a group menu (the rule grid's four rows of widths 2, 2, 2, 2, the switch row and the
  navigation row, `TestSettingsMreqRowBudget`) and no Open in private row. The rule grid
  is one cell per rule of `memberReqRules` in rule order, eight cells (`ln un ru ar zh ph ch ai`), two per row (four full
  rows, no odd last cell), each the rule's
  punishment icon (`memberReqActionIcon`) and short name (the `CellKey` of the table); a cell presses `a=mo&t=<code>`
  (`ln un ru ar zh ph ch ai`; the new codes are two letters like the old ones, so no callback grows: settings buttons stay at
  most 53 bytes), the page action `mo` (exactly `t`, a rule code, right `settingsRightAdmin`), which opens the rule
  screen (`renderSettingsMreqRuleScreen`, pure): the rule's name, what breaks it, the rule's own hint right after it when its
  table row has a `HintKey` (the blank last name hint on the last-name rule, `settings_mreq_hint_photo` on the photo rule,
  which recommends Warn or Mute and hides no punishment; no renderer branches on a rule's identity for it), the status slot
  (below), `Punishment: icon word`, the two hints and the choice rows `[Off | Warn]` and
  `[Kick | Ban | Mute]` with `✅ ` on the stored value, then Back to the page (`a=op&p=m`, the one Back that does not
  open Main) and Close. The rule controls `ln un ru ar zh ph ch ai` accept `st` only (`Actions: []string{"st"}`, so a `tg` on one
  is an invalid request in step 1) with `v` exactly one digit 0..4 and right `settingsRightRestrict`. Off and Warn are
  written at once through `applyMemberReqAction(ctx, chatID, rule, action)` (in `memberreq_settings.go`: the rule and the
  value 0..4 are checked before any write, then the `memberReqWrites.Action` column-targeted write, a Go 0 written, the
  cache key dropped by the repository, the row read back); Kick, Ban and Mute write nothing and draw the shared card
  (`renderSettingsMreqCard`, `settingsCardRows`: the question with the rule's name, a line saying the rule acts on every
  member at their next message, members already in the group included, `[Yes | No]`, then Back to Main and Close; a rule
  with `ConfirmKeys` in its table row, the AI rule, says its own scope instead, below). Yes is
  the page action `my` (`settingsActMreqYes`, `a=my&t&v&e`: exactly `t`, `v` 2..4 and `e`, right `settingsRightRestrict`, so a Yes runs the whole press
  pipeline again and a presser demoted since the first tap is refused with `settings_no_restrict`; a Yes can never carry
  Off or Warn), an expired Yes writes nothing, and the four exits are asymmetric on purpose: Yes and an expired Yes redraw
  the rule screen (the expired one with `settings_card_expired`), No redraws the page, Back opens Main. A press of the
  value already stored writes nothing and draws no card, and "already stored" is judged by a fresh database read
  (`settingsMreqFresh`, `memberreq.GetSettingsFresh`), never the cache, because another replica's in-process layer can be
  `CACHE_LOCAL_TTL` behind (a failed fresh read redraws the rule screen with `common_settings_save_failed`). The
  switches are controls `j` Check on
  join and `d` Delete messages: `tg` or `st`, `v` exactly 0 or 1 (`settingsEditSwitchValue` as the control's `Validate`,
  so anything else is an invalid request before any lookup), right `settingsRightRestrict`, written through
  `applyMemberReqJoin` and `applyMemberReqDelete` in `memberreq_settings.go` (beside the requirements code, because there
  is no command: column-targeted write through the `memberReqWrites` seam, a Go `false` written, the cache key dropped by
  the repository, the row read back with `memberreq.GetSettingsFresh`). A failed write redraws the stored state with
  `common_settings_save_failed`. Drift and authority tests stand in for a parity test (`TestSettingsDriftMreq`,
  `TestSettingsAuthorityMreq`). No screen of the page names the Staff Group, a member or a count of held members
  (`TestSettingsStaffPrivacy` renders it in 8 languages).
  The status block (Phase 14, MREQ-10, D-15, D-08): the page says in words when a rule cannot work here, and never draws an
  error. The page body's cannot-work block is a list of lines between the switch lines and the hints, omitted together
  with its blank line when it has no line (`settingsMreqHereLines`, so a later rule appends its line with no renderer
  change): the basic-group line (`settings_mreq_here_basic`, `🚫 `, one line, never one per rule) while at least one rule is
  not Off and the group is a basic group, else in a supergroup, while the channel rule is not Off, the no-linked-channel
  line (`🚫 `), the bot-not-an-administrator line (`🚫 `) or the could-not-check line (the page's unknown mark), each with
  `{rule}` the translated channel rule name; the icon is a code-side prefix, never inside a template, and no line names the
  linked channel's title or ID, the Staff Group or a member. Each rule screen has a status slot, one line between its
  description (and hint) and the blank before `Punishment:`: the basic-group line on every rule, the channel rule's line on
  its own screen (always, whatever the stored value), nothing for the other rules and nothing for a linked channel whose bot is
  an administrator. While the channel rule cannot be linked (a basic group, or no linked channel found) its screen is
  `[Off]` alone, two rows, the choose and actions hints omitted, and a stored non-Off value stays visible and inert
  (`settingsMreqOffOnly`); every other state keeps the three-row shape (the could-not-check state keeps both choice rows).
  The AI line (Phase 15, MREQ-10, D-14, UI-SPEC M15 to M17): `settingsMreqStatus.AINotConfigured` is the process fact that
  the AI name check cannot run (`memberReqAIConfigured` false: `ENABLE_AISPAM` off or no configured moderation AI provider), read through the
  table field `memberReqRule.Configured` from `config.AppConfig` alone, so it makes no Telegram call, no Redis command and
  no network call in any group type, and `settingsMreqReadStatus` sets it at every return (a wrapper over
  `settingsMreqReadChannelStatus`, so the basic-group return and the page-scope return carry it too); its zero value claims
  nothing. A rule's table row also carries `UnconfiguredKey` (the line's key, taking `{rule}`) and `ConfirmKeys`, so no
  renderer or gate tests the AI rule's identity (`settingsMreqRuleUnconfigured(rule, status)` is true when the row has a
  `Configured` test and the status says it fails; a later rule with a process-level precondition adds its own field and one
  line there). The line is the code-side `🚫 ` plus `settings_mreq_here_ai` with the translated rule name, never an error
  text, a key, a variable, a model or a provider. `settingsMreqHereLines` builds the group-level lines first (the
  basic-group line, or in a supergroup the channel rule's line) and then appends the line of each rule that cannot work
  while its action is not Off, so the page body can hold two lines; the basic-group line is still one line. The AI rule's
  screen has one status slot with exactly one line: while the AI is not configured the AI line, whatever the stored value
  is, and it wins over the basic-group line (it explains the Off-only form); every other rule's screen keeps the basic-group
  line. While the AI is not configured the AI screen is the Off-only form in every group type (`[Off]` alone, two rows,
  the choose and actions hints omitted, a stored non-Off value visible and inert, the rule's own hint
  `settings_mreq_hint_ai` still shown: its Warn or Mute advice is intentionally not actionable there until the AI is
  configured); configured, it keeps the three-row shape. A Redis outage, a paused breaker and a failing provider are never
  a line (D-04, M22). The AI card says its own consequence (`settings_mreq_confirm_ai_kick`, `_ban`, `_mute`, from
  `ConfirmKeys`): the generic sentence "members already in the group included" would be false, because the AI rule judges an
  established member only after a name change; it also says a new member is checked "when they join or at their first
  message" (security SEC-04: with Check on join off a new member is judged at their first message), in all 8 locales.
  `TestSettingsMreqAIStatus` proves the six combinations of the contract's
  composition table in both menus, and `TestSettingsMreqOpenCost` that the AI screen costs what a name rule's screen costs.
  The one reader is `settingsMreqReadStatus(p, row, scope, fresh)`, and every draw of the page and of a rule screen goes
  through `settingsMreqDrawPage` or `settingsMreqDrawRule`: the database is read first (a failed read is the cannot-open
  edit), the press is answered empty, then the status is read, then the edit is made, so a redraw after a switch, a
  choice, a card Yes or an expired Yes keeps its line and the callback is answered exactly once on every path. The read
  makes no call for Main, for every rule screen but the channel's (they need only the basic-group flag, read from
  `p.group.Type`, which both menus already hold), for a page whose channel rule is Off and for a basic group; otherwise it
  makes at most two calls under one `settingsMreqHereTimeout` (3 s, a variable) through the lookup pacer and never the
  Phase 13 pacer: `memberReqLinkedChannel` (a cached link costs none) and, for a linked channel only,
  `memberReqBotChannelStatus` (a cached administrator costs none). The page and a redraw read through the caches, so an
  owner who has just linked a channel can see "no linked channel" on the page for up to 10 minutes; opening the channel
  screen (`mo`) reads fresh and refreshes `lc` and `ba`. The status is judged by the one classifier of the lookup layer: a
  definite non-administrator status of the bot, or a 400 or 403, is "not an administrator", and everything else (a shed
  pacer, a timeout, a 429, a 5xx, an unreadable or null answer) is unknown and drawn as the unknown mark, never as an error
  text, a refusal or the cannot-open edit. Known and accepted: the private press's own `getChat` already carries the linked
  chat but is not reused (one code path for both menus), so a private draw makes one more `getChat` than a group draw.
  `TestSettingsMreqChannelStatus`, `TestSettingsMreqChannelStatusScreen`, `TestSettingsMreqBasicGroup`,
  `TestSettingsMreqOpenCost` and `TestSettingsMreqRedrawKeepsStatus` hold it.
  The live link check of a punishing channel press (Phase 14, MREQ-12, D-05, D-06, D-08, `settingsMreqChannelGate`): the
  screen offers a punishment only to a group that can be linked, and this check enforces it against a stale screen, a
  stale card and a forged button. It applies to the channel rule alone and to a value other than Off (an `st` with `v` 1 to
  4 and the card's Yes `my`), and runs after every other step, in this order: the whole press pipeline (strict decode,
  service identity, opener, live `getChatMember`, owner gate, right), for a Yes the expiry check (an expired Yes redraws
  the rule screen with `settings_card_expired` and makes no link check), for `st` the fresh same-value database read (a
  press of the stored value writes nothing, draws no card and makes no link check), then one fresh `getChat` of the group
  through the lookup pacer under `settingsMreqHereTimeout` (3 s), which refreshes `xenobot:memberreq:lc:<chat>`. It runs
  before any answer, because its alert is the press's one answer. A basic group (read from `p.group.Type`, no lookup) or a
  `getChat` that carries no linked channel answers the alert `settings_mreq_here_nolink` (the status line's own key, with
  `{rule}`, no icon), writes nothing, draws no card (a Yes replaces its card) and redraws the channel screen as the
  Off-only form, so the stale screen is repaired. A link that cannot be read (an error, a timeout, a shed pacer, a null
  answer) answers `mreq_fixed_check_failed`, writes nothing and edits nothing (fail closed, UI-SPEC P14-A4). A linked
  channel proceeds exactly as for the other rules: Warn writes, Kick, Ban and Mute draw the card, a Yes writes. The bot not
  being an administrator of the linked channel never refuses a press (the punishment can be set and the check fails open),
  Off (`v=0`) never makes the check so an administrator can always clear a stored value, and the link is only ever the
  live `getChat` answer, never callback data or the update. The photo rule and the five name rules have no link check.
  The press gate of the AI rule (Phase 15, MREQ-10, D-14, `settingsMreqAIGate`): the Off-only form offers Off alone, so a
  punishing press reaches the bot only from a stale screen, a stale card or a forged button, and it is refused by a pure
  check on a rule whose table row has a `Configured` test (the AI rule only) and an action other than Off (`st` with `v` 1 to
  4 and the card's Yes). It is called where `settingsMreqChannelGate` is, after the whole press pipeline, for a Yes the
  expiry check (an expired Yes redraws with `settings_card_expired` and makes no check) and for `st` the fresh same-value
  read (a press of the stored value makes no check); `Configured()` is read live, so a press has no status. Not configured
  answers the alert `settings_mreq_here_ai` (the status line's own key with `{rule}`, no icon) as the press's one answer,
  writes nothing (no repository call, no cache write), draws no card (a Yes replaces its card) and redraws the rule screen as
  the Off-only form from the stored row (`settingsMreqRedrawRefused`, shared with the channel gate; no notice line, the
  redrawn 🚫 line already says it). There is no unknown branch (the fact is process-level and always decided), no Redis
  read, no group-type read and no network call, and Off (`v=0`) never makes the check, so an administrator can always clear a
  stored value. A screen drawn Off-only still takes its single `[Off]` once the AI is configured and the next draw shows three
  rows. `TestSettingsMreqAIGate` holds it, with the stale-screen cases in both directions.
  `TestSettingsMreqChannelRefusal` and `TestSettingsMreqForgedFields` hold it, and the table-driven page `m` tests
  (`TestSettingsMreqCard`, `TestSettingsAuthorityMreq`, `TestSettingsDriftMreq`, `TestSettingsControlActionAllowList`,
  `TestSettingsMreqRuleScreen`) cover the channel rule's punishing values through a linked-channel fixture
  (`settingsMreqLinkChannel`).
- `PrivateOnly` (Phase 19, plan 19-02, M39) is the second optional field of `settingsPage`, next to `Hidden`, for the list pages
  (Blacklist, Filters, Notes) that exist only in the bot's private chat (D-01). `settingsMainEntries(b, tr, group, viewerIsOwner,
  private)` takes the menu kind from its four call sites (`settings.go`'s deep link, `settingsMainScreen` and two tests): for a
  `PrivateOnly` page in a group menu the Main line reads the fixed word `settings_state_private_only` (`In private`) and
  `MainState` is not called, and `openPage` edits the menu into `renderSettingsPrivateOnlyNote` (the page header, the one body line
  `settings_entries_group_note`, the Open in private URL row of `settingsEditOpenPrivateRow`, left out and logged without a bot
  username, and Back and Close) without calling `Open`, so no page code and no database read runs in a group menu and no entry,
  count or word of a list can reach it. A private menu calls `MainState` and `Open` as for every page. The note is drawn after the
  `OwnerOnly` and `Hidden` guards, whichever route reached the page (open, Back, a forged Refresh). A page may name its own note line
  with the optional `PrivateNoteKey` (Phase 21, plan 21-06): `openPage` then draws `renderSettingsPrivateOnlyNoteWith` with that key
  (the Messages page's `settings_msg_group_note`), and an empty key keeps `settings_entries_group_note`. `TestSettingsPrivateOnlyPage`
  proves it through a page the test registers (counting `MainState` and `Open`, zero calls in a group menu).
- The Deletion page (`settings_deletion.go`, page `d`, `Order` 85, icon 🧹, `settings_page_del`, between Member requirements and
  Access, Phase 16) registers from its own file. Its one framework hook is the optional `settingsPage.Hidden func(group
  *gotgbot.Chat) bool` (D-28, the only edit to `settings_pages.go` and its matching guard in `openPage`): `settingsMainEntries`
  skips a hidden page without calling its `MainState`, `openPage` refuses it with `common_callback_invalid_request`, and
  `runControl` and `runPageAction` refuse every control and action of a hidden page with the same alert before its right is
  judged (`settingsPress.pageHidden`), so the page is not drawn, opened or written in a Staff Group (D-18) and a forged press
  is answered alike whoever presses it. `Hidden` is a fresh Staff Group read (`deletionStaffLookup`,
  true only for a definite row; an error hides nothing), `MainState` makes the same read and answers the unknown mark on an
  error, and `Open` is the cannot-open edit for an unreadable row. Three levels, all built from two tables (the sections
  `settingsDelSections`, `s` Service messages, `b` Bot messages and, since Phase 17, `m` Member messages, icon 💬, and the
  row tables of `deletion_kinds.go`; nothing branches on a row's code or kind): the hub (`a=op&p=d`, Back is Main), a section's list (`a=dl&t=<section>`, Back is
  `a=op&p=d`) and a row's screen (`a=dr&t=<row>`, Back is `a=dl&t=<its section>`). The row codes are `sj sl sp sh sn sv sf
  sb sa sk sg so` (service), `bw bg br ba bm` (bot) and `mc me ms` (member: Commands, Edited messages, Self-destruct).
  `dl` and `dr` take exactly `t` (a section or a row code, checked in
  step 1) and `settingsRightAdmin`; the controls are one per row code, `st` only (a `tg` naming one is refused in step 1),
  `p=d`, with `v` exactly `n` (Keep on a service row, Off on a bot row) or the canonical decimal seconds of one of that
  row's own presets (service 0, 10, 60, 600, 3600, 21600, 86400; bot 60, 600, 3600, 21600, 86400; Commands 0, Edited
  messages 30, 60, 300, 900, 3600, Self-destruct 60, 300, 600, 3600, 21600, 86400: no sign, space, non-ASCII digit or
  leading zero), right `settingsRightChangeInfo`, judged on the press's fresh member record. Every choice of a Phase 16
  row, Commands and Edited messages writes at once, with no card and no `e` field (M28, `settingsActCancel` is never
  produced by them; the one card is Self-destruct's, below): a press of the stored state writes nothing, a failed write redraws the stored state with `common_settings_save_failed`. A row writes through
  `applyDeleteRule`; joined and left write the shared flag through `applyCleanServiceRule` (Keep, Delete now, After N), as
  `/cleanservice` does, and are drawn by their effective state. One function (`settingsDelStateOf`, fed one
  `settingsDelWords` struct: the none, zero and after keys of the row) maps a stored delay to
  the icon (➖ none, 🗑 delete now, ⏳ a delay), the word and the marked choice; a stored 0 on a bot row reads Delete now and
  marks nothing, a delay that is no preset reads `{n} s` and marks nothing on a Phase 16 row. A member row reads a stored delay its
  rule does not accept (a row written by hand, such as a grace of 45 s) as Off, in every list, screen and count
  (`settingsDelEffective`), because the command hook, the edit handler and the self-destruct watcher read it as Off and the
  page must not claim a rule nothing applies (`TestSettingsDriftDeletionMember`). Every deletion screen (hub, both lists, every
  row) carries one status line about the bot's right to delete, from one live `getChatMember` of the bot per draw through
  `deletionReadBotRight` and the deletion pacer under `settingsDelHereTimeout` (3 s), made after the press is answered
  empty and before the edit (so a redraw after a write reads once too): nothing when the bot can delete (an administrator's
  flag is trusted outside basic groups only), `🚫 settings_del_no_right` for a definite cannot, `❔
  settings_del_right_unknown` for anything that could not be established, never an error text, a refusal or the
  cannot-open edit, and no button is ever disabled (a rule can be set with the line showing). Main makes no Telegram call.
  `dl`, `dr` and every control run `settingsDelStaffGate` first, after the press pipeline and before any read or write
  (a Staff Group answers the generic invalid-request alert and writes nothing, an unreadable row is the cannot-open edit);
  in a Staff Group the framework's `Hidden` check already refuses them before the right, so an administrator without
  `can_change_info` gets the same invalid-request alert.
  The Member messages section (`m`, Phase 17, 17-09) is table entries only (`settings_pages.go`, `settings_menu.go` and
  `settings_card.go` are not edited). Its hub cell is the odd last one alone on its row, so the hub is three state lines and
  rows of widths `[2 1 2]` (the grid, then Back and Close, which opens Main), and its list (`a=dl&t=m`, no list hint) is
  `[2 1 2]` too. The member rows set optional presentation fields on `deletionRow` (M31), empty for every Phase 16 row, which
  renders byte-identically (`TestSettingsDeletionPhase16ScreensUnchanged`, digests recorded before the renderer changed and
  never re-recorded): `ChoiceRows` (the row's own choice layout over the none choice and the presets: Commands `{2}` over
  `[Off, On]`, Edited messages `{3,3}`, Self-destruct `{1,3,3}`), `LabelKeys` (the 0 of Commands is labelled On), `ZeroKey`
  (a stored 0 reads `🗑 On` on Commands, else Delete now), `AfterKey` (Edited messages reads `⏳ Grace {delay}`, else After
  {delay}), `TimeKey` and `NoTime` (the time line of a row screen: Edited messages has its own, Commands none because it has
  no delay, Self-destruct the shared one) and `ConfirmKey` (a row that draws a card). The delay labels gain 30 s, 5 min and
  15 min. Nothing in the renderer, the validators or the gates names `mc`, `me` or `ms`; they read the fields. The one card
  is the Self-destruct card, drawn by the control's `Set` only for a row with a `ConfirmKey` and a delay (never Off): a delay
  equal to the stored one writes nothing and draws no card, any other writes nothing and draws the shared card
  (`settingsCardRows`: `[Yes | No]`, then Back to Main and Close; `renderSettingsDelCard`, with the right line like every
  deletion screen). Its Yes is the page action `dy` (`settingsActDelYes`, fields exactly `t` a row with a `ConfirmKey`, `v`
  one of its presets and never `n`, and `e` digits-only positive; right `settingsRightChangeInfo`, so the whole press pipeline
  judges the presser again on a fresh record and a demoted one is refused with `settings_no_change_info`, nothing written).
  `settingsDelRunYes` runs the Staff Group gate, then `settingsCardExpired` (an expired Yes redraws the row with
  `settings_card_expired` and writes nothing), then the write through `applyDeleteRule` (a Yes of the stored value writes
  nothing) and the redraw from the read-back. No is `a=no&p=d` (the hub). Self-destruct Off is one tap with no card: it removes
  the row and `deletion.RemoveRule` drops the chat's waiting `member:selfdestruct` rows in the same transaction. The largest
  button of the page is 57 bytes (the card's Yes, 53 in a group menu), every choice at most 50 (46 in a group).
  `TestSettingsDeletion*`, `TestSettingsAuthorityDeletion`, `TestSettingsDriftDeletion` and `TestSettingsParityCleanService`
  hold it (`settings_deletion_test.go`, `settings_deletion_right_test.go`, `settings_deletion_screens_test.go`,
  `settings_deletion_golden_test.go`, `settings_deletion_member_test.go`, toolkit `settings_deletion_env_test.go`).
- The Warnings page (`settings_warns.go`, page `n`, `Order` 42, icon 🚩, `settings_page_warns`, between Antiflood and Welcome,
  Phase 18, plans 18-01 and 18-03) registers from its own file through `registerSettingsPage`, so `settings_pages.go` is not
  edited, and has no `Hidden`, so a Staff Group's own menu shows it too. It reads through `settingsWarnsRead`
  (`warns.LoadWarnSettingsContext`, the key `/setwarnlimit`, `/setwarnmode` and `/warnings` and the warn module read: no row
  means limit 3 and mode `mute`, nothing is created or cached for it, and a failed read is the cannot-open edit and the
  unknown mark on Main). Main's state is `settings_state_warns` (`Limit {n}, {action}`, the action's word through
  `settingsWarnsActionWord(tr, mode, secs)`: the timed word `settingsTimedWord` (`settings_opt_timed`, "Timed mute, 1 hour(s)")
  for an effective timed mode (`autoActionEffective`), else the Antiflood words of `settingsFloodActionWord`, the stored text
  escaped for a value outside them, `settings_state_not_set` for an empty mode). The body is the limit line
  (`settings_warns_limit`), the action line (`settings_warns_action`), the inert line while `autoActionEffective(mode, secs)` is
  false, the expiry line (`settings_warns_expiry_line`, Phase 26 plan 26-07), a blank line and the hint (`settings_warns_hint`);
  the keyboard is the stepper, the choice row `[Mute | Ban | Kick]`, the timed row `[Timed mute | Timed ban]` (Phase 26, plan
  26-03, `settings_opt_tmute` and `settings_opt_tban`), the full-width expiry button (`settings_btn_warns_expiry`, `🕒 {state}`
  with a word) and Back and Close, widths 5, 3, 2, 1 and 2 in a group menu and in a private one, the largest button 48 bytes
  (private) and 44 (group). A
  mode `/setwarnmode` accepts without a duration is marked in the choice row and an effective timed mode in the timed row (the
  choice row then marks nothing). There are two controls,
  both `st` only (`Actions`, so a `tg` is an invalid request before any I/O) and both with right `settingsRightAdminFloodBot`
  (the right `/setflood` uses, because `/setwarnlimit`'s and `/setwarnmode`'s `IsUserConnected(true, true)` ask for an admin
  and for the bot as an administrator; the cached `RequireUserAdmin` of the commands is replaced by the live check every
  press makes, the documented carve-out). `l` is the limit stepper (`settingsWarnsLimitKey`): `v` one to three digits
  (`settingsParseNumber(v, 3)`), steps -10, -1, +1 and +10 clamped to 1..100 and sent as absolute targets, so a stored limit
  above 100 (a database edit) is drawn as stored and every step lands on 100; a press whose target equals the stored limit at 1
  or 100 answers the toast `settings_min_value` or `settings_max_value` and writes nothing; every other press writes through
  `applyWarnLimit`, the function `/setwarnlimit` calls. `m` is the action (`settingsWarnsModeKey`): `v` one to ten
  lower-case ASCII letters (`settingsFloodModeWord`, the Antiflood shape, so a long, upper-case or non-letter word is an
  invalid request before any I/O) and the write goes through `applyWarnMode`, the function `/setwarnmode` calls, with
  seconds 0 (a plain mode stores 0, so Mute, Ban or Kick clears a stored duration), so it accepts exactly
  `warnSettingsModes` (ban, kick, mute): any
  other lower-case word, `tban`, `tmute` (a timed mode with no duration is the unknown outcome) and `warn` included, is refused
  with the command's own `warns_mode_unknown` (the word escaped, because the locale text is the command's printf template and
  the page is HTML) as a warn notice over the stored state, and writes nothing. The timed row sets a timed mode (D-20): its
  two cells press the page action `nd` (field `k`, `m` for the timed mute and `b` for the timed ban, checked in step 1 by
  `settingsWarnsDurationFields`; right `settingsRightAdmin`, so it opens with the live admin check alone and writes nothing),
  which draws the shared duration screen (`renderSettingsDuration`) with Timed mute's or Timed ban's intro, the stored preset
  marked only while that timed mode is stored and effective, and Back to the Warnings page (`a=op&p=n`). Each preset presses
  `nt` (fields exactly `k` and `v`, `v` a preset's canonical decimal seconds by `settingsDurationPreset`, so a forged mode,
  duration or extra field is an invalid request in step 1 before any lookup; right `settingsRightAdminFloodBot`, the right of
  `/setwarnmode`), whose Run stores the timed mode with the preset's seconds through `applyWarnMode(ctx, p.group.Id, mode,
  secs)` and redraws the Warnings page from the read-back (its action line confirms the choice; a press of the stored preset
  writes the same row again and shows no notice; `warnSettingsBadDuration`, unreachable from a valid press, is a warn notice).
  A duration a command stored that is no preset (`/setwarnmode tmute 90m`) is drawn on the action line by its label and marks no
  preset. A refusal the framework answers with a notice (the bot is not an administrator) redraws through the page's `Open`,
  the Warnings page. The duration screen is 47 bytes at its largest (the 30-day preset, private) and 43 in a group menu. The warn
  expiry (Phase 26, plan 26-07, TUNE-03, D-38) has no command: the expiry line and button read Off or the expiry as `/warnings`
  shows it (`settingsWarnsExpiryLabel`: `settings_state_off_plain` for 0, else `punishDurationLabel(tr, days*86400)`, so 7 and 14
  days read as weeks and the page and the command never disagree). The button presses the page action `ne` (no field, right
  `settingsRightAdmin`, so it opens with the live admin check alone and writes nothing), which draws the pure expiry screen
  (`renderSettingsWarnsExpiry`: the page header, `settings_warns_expiry_intro`, the expiry line, `settings_warns_expiry_hint`, which
  says an expired warn stops counting at once, is dropped from the member's record at their next warn change and is not brought back
  by raising the expiry later, then the presets `settingsWarnsExpiryPresets` 0, 1, 3, 7, 14, 30 and 90 days two to a row, Off and the
  `punishDurationLabel` words, the stored one marked and a stored value that is no preset (a backup import) drawn on the line and
  marking nothing, then Back to the page `a=op&p=n` and Close: rows `[2 2 2 1 2]`). Each preset presses `nx` (field exactly `v`, the
  canonical decimal days of a preset by `settingsWarnsExpiryPreset`, so 2, 366, 007, -1, an empty or missing `v` and an extra key are
  invalid requests in step 1 before any lookup; right `settingsRightAdminFloodBot`, the right of the warn commands), whose Run stores
  through `applyWarnExpiry(ctx, chatID, days)` in `warns.go` (the expiry's one write path, beside `applyWarnMode`: a value outside 0
  to `models.WarnExpiryMaxDays` is `warnSettingsBadExpiry` with nothing written, unreachable from a valid press; the write goes
  through the seam `warnSettingsWrites.Expiry`, default `warns.SetWarnExpiryContext`, which drops `warn_settings:<chat>`; a failed
  write is `common_settings_save_failed`; it judges no person's rights) and redraws the page from the read-back (a press of the stored
  value writes the same row again and shows no notice). The expiry screen is 38 bytes at its largest (the 90-day preset,
  private) and 34 in a group menu, so the page's largest stays 48 and 44. It also works in a menu opened in the group (P-21). A
  stored `tban` or `tmute` with no duration (`warn_mode_secs` 0) or an empty action (the table's CHECK allows them) applies
  nothing at the limit, so the page draws the stored word or Not set, adds `settings_warns_action_inert` and marks no choice; a
  press of Mute, Ban, Kick or a timed preset replaces it. The Antiflood note
  `settings_antiflood_action_note` is not reused, because "cannot be set from the menu" would be false here. Neither write
  changes the other value the page shows: a first limit write stores mode `mute` and a first action write stores limit 3 (the
  repository's upserts). Every press redraws from the row the apply function read back (a refusal or a failed save,
  `common_settings_save_failed`, from the row read before), and a press of the stored value writes the same row again (the
  command's upsert is idempotent) and shows no notice. `/reset warnings` stores limit 3 and mode mute, and a backup import
  whose warns block has no mode or an empty one stores mute (`backup.go`, quick task 261116-wh3); an empty mode can still
  exist only when written by hand or by an older build, and the page then draws it as Not set with the inert line, which the
  warn module does not act on. `TestSettingsWarnsOpens`,
  `TestSettingsParityWarnLimit`, `TestSettingsParityWarnMode`, `TestSettingsWarnsInertAction`, `TestSettingsWarnsBounds`,
  `TestSettingsWarnsForged`, `TestSettingsDriftWarns`, `TestSettingsAuthorityParityWarns`, `TestSettingsWarnsCallbackBytes`,
  `TestSettingsWarnsPageFitsEveryLocale` and `TestSettingsWarnsReadsCreateNothing` hold it (`settings_warns_test.go`,
  `settings_warns_screens_test.go`), with the timed row's `TestSettingsWarnsTimed`, `TestSettingsParityWarnTimed`,
  `TestSettingsDriftWarnTimed`, `TestSettingsAuthorityParityWarnTimed` and `TestSettingsWarnsTimedForged`
  (`settings_warns_timed_test.go`), and the expiry's `TestSettingsWarnsExpiry`, `TestSettingsDriftWarnExpiry`,
  `TestSettingsAuthorityWarnExpiry` and `TestSettingsWarnsExpiryForged` (`settings_warns_expiry_test.go`; no command exists, so the
  drift and authority tests stand in for a parity test).
- The Escalation page (`settings_escalation.go`, page `j`, `Order` 43, icon 🪜, `settings_page_esc`, right after Warnings, Phase 26 plan 26-10,
  TUNE-02, D-31) is where an administrator turns a group's escalation ladder on, defines its steps (up to `escalation.MaxSteps`, 5, each a mute,
  kick, ban, timed mute or timed ban) and picks how long a member's offences are remembered. It registers from its own file through
  `registerSettingsPage`, is `PrivateOnly` (`PrivateNoteKey` `settings_esc_group_note`: a group menu's Main reads `In private` and opening it draws the
  note, with no page code and no read) and `Hidden` in a Staff Group (`settingsEscHidden`: a definite Staff Group row read fresh through the page's own
  seam `settingsEscStaffLookup`; an unreadable row shows the page), so a Staff Group's Main is one cell shorter. It has page actions only, no controls:
  `je` the toggle (`v` 0 or 1), `jf` the forget period (`v` the canonical decimal days of one of `escalationForgetPresets` 1, 7, 30, 90), `js` a step's
  screen (`t` 1 to 5), `ja` an untimed step (`t`, `v` mute, kick or ban), `jd` a step's shared duration screen (`t`, `k` m or b) and `jt` a timed step
  (`t`, `k`, `v` a preset of `settingsDurationPresets`) and `jr` Remove last (`t` the index the screen showed as last). Every `Validate` requires the
  private owner field `c` and checks its own fields strictly in step 1, so a group menu's press, an index outside 1 to 5, a leading zero, `warn` as a
  step and an off-preset duration are invalid requests before any `getChatMember`. Writes (`je jf ja jt jr`) declare `settingsRightRestrict`, judged
  on the press's own live member record, because a ladder decides what the bot does to members; opening the page, a step screen (`js`) and a duration
  screen (`jd`) need `settingsRightAdmin`. Every write goes through one of four apply functions in `escalation_settings.go` (no command exists), which
  read the ladder fresh, check their rule against that read, write through the `escalationWrites` seam and return a typed `escalationApplyResult`
  (outcome, the ladder read back or the one before a refusal): `applyEscalationEnabled` (turning on a ladder with no step stores the example,
  `escalationExampleSteps`: a 1 hour timed mute, a 1 day timed mute, then ban, outcome `escalationExampleAdded`; turning off stores the switch and then
  deletes the group's offence counts, a failed delete is logged and does not undo the switch), `applyEscalationStep` (replaces step n or appends the next
  one; n beyond `len(steps)+1` by a fresh read is `escalationStale`, an invalid step or index `escalationInvalid`, both writing nothing),
  `applyEscalationRemoveStep` (n must equal `len(steps)`, else stale; the only step of a ladder that is on is `escalationLastStepRefused`) and
  `applyEscalationForget`. A refusal or failed save redraws the page with a notice (`settings_esc_stale`, `settings_esc_refuse_last_step`,
  `common_settings_save_failed`); the example notice is `settings_esc_example_added`. The page reads through `escalation.GetFresh` (the `settingsEscRead`
  and `escalationRead` seams), creates nothing, and a failed read is the cannot-open edit and the unknown mark on Main. Main's state is Off or
  `settings_state_esc_steps` (`{n} steps`). Screens: the page (intro, state, one `settings_esc_step_line` per step with the last as
  `settings_esc_step_line_last` "n and later", the forget line and the hint; rows `[1 5 1 4 2]` full, `[1 1 2 4 2]` with one step, `[1 1 4 2]` empty),
  a step screen (`[3 2 2]`) and the shared duration screen titled with the page (Back returns to the step screen). No screen names a Staff Group, a
  member or a count of offences. `TestSettingsEscalationOpens`, `TestSettingsEscalationSteps`, `TestSettingsDriftEscalation` (the page draws what the
  repository stores, and a ladder set through the page is what `escalate` returns at the next offence), `TestSettingsAuthorityEscalation`,
  `TestSettingsEscalationForged`, `TestSettingsEscalationReadsCreateNothing`, `TestSettingsEscalationCallbackBytes`,
  `TestSettingsEscalationPageFitsEveryLocale` (`settings_escalation_test.go`, `settings_escalation_screens_test.go`, `escalation_settings_test.go` for
  the apply functions' `TestEscalationApply`) hold it. With the page Main has 24 state lines for the owner (`n|j` in the grid)
  and a Staff Group's Main hides it like Deletion and Messages.
- The Manual defaults page (`settings_moddefaults.go`, page `q`, `Order` 41, icon ⚖️, `settings_page_moddefaults`, Phase 27 plan 27-05,
  TUNE-04, TUNE-06) lets the owner or an allowed admin configure default `/ban` and `/mute` durations (Off/Permanent or the 8
  `settingsDurationPresets`), the reason-required toggle, and the ban appeal link. It is `PrivateOnly` (`PrivateNoteKey`
  `settings_moddef_group_note`: group Main shows `In private` with 0 DB reads) and `Hidden` in Staff Groups via fresh
  `settingsModDefaultsStaffLookup`. Action codes: `md` (duration screen, `k` `b`|`m`, `settingsRightAdmin`), `mt` (set duration,
  `k` `b`|`m`, `v` `0` or preset, `settingsRightRestrict`), `mr` (reason-required toggle, `v` `0`|`1`, `settingsRightRestrict`),
  `ma` (prompt appeal link, `settingsRightRestrict`), `mk` (cancel appeal wait, `t` `"a"`, `settingsRightAdmin`), `mx` (remove
  appeal link, `settingsRightRestrict`). Every `Validate` requires the private owner field `c` in step 1 (0 `getChatMember` calls
  on forged or group-menu presses). The typed appeal wait registers `settingsTypedPages["q"]` (`Part: "a"`, `CancelCode: "mk"`,
  `Right: settingsRightRestrict`, `WaitEndedKey: "settings_moddef_appeal_wait_ended"` — using the optional `WaitEndedKey` on
  `settingsTypedPage` with fallback to `settings_tz_wait_ended_note` in `settings_input_door.go`). Writes route through
  `applyDefaultBanSecs`, `applyDefaultMuteSecs`, `applyReasonRequired`, and `applyAppealURL` in `modtuning_settings.go`; stored
  appeal URLs are displayed truncated to 64 runes and HTML-escaped, never written to callback data or logs.
- The Reason shortcuts page (`settings_reasons.go`, page `rs`, `Order` 45, icon 🏷, `settings_page_reasons`, Phase 27 plan 27-06,
  TUNE-05) is a private-only table of the v1.1 list engine (`settings_list.go`) `Hidden` in Staff Groups via fresh
  `settingsReasonsStaffLookup`, with `Right: settingsRightRestrict`, `CountMax: 50`, and action codes `sq` (pager), `sx` (delete
  ask), `sy` (delete confirm), `sm` (add), and `sc` (cancel). It uses the plain-text Step 2 mode (`CheckPlain`/`ApplyPlain`) on
  `settingsListTwoStep` (`settings_list_input.go`, static parts `{rs, w, 1, r}` and `{rs, r, 2}`, skipping
  `settings_entries_wait_content_limits` when `ApplyPlain != nil` so Filters and Notes stay byte-identical), sharing the exact
  `StepMsgID` redelivery guard, fresh re-check before claim, and atomic claim/finish/release flow. Entries render as escaped
  `<code>word</code> → full text` via `settingsListEntry.Detail` and writes route through `applyReasonShortcutAdd` (non-overwriting)
  and `applyReasonShortcutRemoveByID` in `modtuning_settings.go`. With `q` and `rs` registered, Main has 27 registered pages total
  (15 owner rows / 12 full pairs for regular groups; Staff Group Main hides both `q` and `rs`).
- The Advanced thresholds page (`settings_advthresholds.go`, page `av`, `Order` 81, icon `🎛`, `settings_page_advanced`, Phase 28,
  TUNE-07) exposes all 12 tunable thresholds across 6 areas (`rw` Raid windows, `nm` New-member share & age, `ab` AI spam bars,
  `mr` Member req cap & pause, `lr` Lockdown reminder, `ct` Captcha timeout), showing current value, default, and allowed range
  with curated safe presets, per-item reset, and per-area reset. It is `PrivateOnly` (`PrivateNoteKey` `settings_adv_group_note`:
  group menus make 0 DB reads) and `Hidden` in Staff Groups via fresh `settingsAdvStaffLookup`. Viewing `av`, `aa`, and `ao`
  requires live `settingsRightAdmin` + the settings owner gate; writes and resets (`as`, `ar`, `ax`) require live
  `settingsRightRestrict` (P28-03) and route through `applyAdvancedThreshold`, `resetAdvancedThreshold`, and `resetAdvancedArea`
  (`advthresholds.go`). Action codes: `aa` (area screen, `k`), `ao` (item screen, `t`), `as` (set preset, `t`, `v`), `ar` (reset
  item, `t`), `ax` (reset area, `k`); every `Validate` requires private field `c` and exact allow-listed codes/presets in step 1
  (0 `getChatMember` calls and 0 DB reads on forged or group-menu presses). With `av` registered, Main has 28 registered pages
  total (`settingsMainOwnerRows = 16`, Staff Group Main hides `av` too so `staffOwnerRows = settingsMainOwnerRows - 3`).
  Runtime wiring keeps 0 extra DB round trips on warm message paths (`chat_advanced_thresholds:` is cached in Redis and listed in
  `skipLocal`) and fails to compiled defaults on transient read errors (P28-04): all 5 `raidRecentWindow` sites (`recordRaidJoins`,
  `recordRaidFloodItem`, `raidSnapshotFlooders`, `raidAICheckCandidate`, `raidSnapshotAISpammers`) plus join/flood/AI burst windows
  use derived TTLs (`max(raidJoinedTTL, max(joinWindow, recentWindow)+1h)`, `max(raidFloodTTL, floodWindow*2)`,
  `max(raidAITTL, aiWindow*2)`); `memberreq_ai.go` fixes cross-chat singleflight verdict leakage by returning raw `Probability` from
  shared flight `"n:"+plan.key` and evaluating each caller's own `bar` (`memberReqAIBar` default `0.90`, `memberReqAIWatchSatisfiedBar`
  in `memberreq_watch.go`); unset (`0`) columns preserve package-var test seams (`memberReqCapPerMinute`, `memberReqPause`,
  `lockdownReminderEvery`); and Option A `captcha_timeout_mins` (`effectiveCaptchaTimeout` in `captcha.go` and `settings_captcha.go`,
  P28-02) overrides `sendCaptcha` (`ExpiresAt`, Turnstile TTL, timeout timer, challenge text) and `/captcha` status while leaving
  `captcha_settings.timeout` (`1..10` SQL CHECK), `/captchatime`, the Captcha page stepper, and `/export` untouched.
- Plain tone on the Messages page (`settings_messages.go`, `event_message_plain.go`, `event_message.go`, `event_message_pm.go`,
  Phase 29, TUNE-08) adds action code `settingsActMsgPlainTone = "ht"` (`Fields: []string{"v"}` `"0"`/`"1"`, private field `c`
  required in step 1, `Right: settingsRightChangeInfo`, routed through `applyEventPlainTone` -> `eventmsg.SetPlainTone`), expanding
  the Messages hub keyboard widths from `[2 2 1 1 2]` to `[2 2 1 1 1 2]` and showing `settings_state_msg_plain` on Main when Plain
  tone is on with 0 custom messages (`settings_state_msg_n` when `n > 0`). All 23 pure plain-tone group builders live in
  `xenobot/modules/event_message_plain.go` (outside `eventEngineEntries` so `TestEventEngineCallers` and `TestPMCopyCallers` require no
  allow-list changes), wired lazily via `eventReply.PlainDefault` in `postEventSent` (`event_message.go`) and `eventPMSpec.PlainKey` in
  `composeEventPM` / `eventPMDefaultText` (`event_message_pm.go`), plus group/PM preview builders on the Messages page. When
  `PlainTone` is `false` (default), `PlainDefault` is never called and output is byte-identical to MSG-11 goldens; when `true`, any
  stored custom text (`row.Text != ""`) takes precedence untouched while uncustomised defaults, media/buttons-only rows, and refused
  custom-send fallbacks use neutral factual wording with all inline rows (Unban, Unmute, Remove warn, Rules, "I fixed it", Appeal)
  and deletion timers preserved.
- The Copy Settings page (`settings_copy.go`, `copy_settings.go`, page `cp`, `Order` 82, icon `📋`, `settings_page_copy`, Phase 29,
  TUNE-09) is `PrivateOnly` (`PrivateNoteKey` `settings_copy_group_note`), `Hidden` in Staff Groups (`settingsCopyHidden`), and has a
  static zero-I/O `MainState` (`settings_state_copy`). Action codes: `cg` (paginate target picker, `v` `1..999`, `settingsRightAdmin`),
  `ck` (pick target group, `t` canonical negative int64 `t != c`, `settingsRightAdmin`), and `cy` (confirm Yes, `k` 16-char base64url
  token, `settingsRightAdmin`); every `Validate` requires private field `c` in step 1 (0 `getChatMember` calls on forged or group-menu
  presses). Both `ck` (ask) and `cy` (confirmed Yes) run live dual-group verification (`settingsCopyVerifySource` +
  `settingsCopyVerifyTarget`: fresh non-Staff-Group check failing closed on DB error, live `lockdownLiveMember`, `settingsGate`,
  non-creator admin dual rights `CanChangeInfo && CanRestrictMembers` per `P29-02`, and live `GetChatWithContext` `group`/`supergroup`),
  mapping every target-side refusal (bot not in chat 4xx, non-admin, owner-only gate, missing write right, non-group type, Staff Group)
  to the single uniform opaque alert `settings_pick_unavailable`. `ck` stores a pair-bound one-time confirmation record in Redis under
  `xenobot:settings:copy:<token>` (TTL 5m, `SET NX`, failing closed with `settings_copy_unavailable` when Redis is nil), and `cy` peeks
  user/source binding before atomically consuming the token via a Lua `GET+DEL` script (`settings_card_expired` on expiry/replay) and
  calling `applyCopySettings` (full mirror across all 6 areas per `P29-01`, `P29-03`, `P29-04`, dropping all target cache keys and
  never linking the two groups). With `cp` registered at `Order` 82, Main had 29 registered pages total (`settingsMainOwnerRows = 16`,
  `staffOwnerRows = settingsMainOwnerRows - 3`).
- The Backup page (`settings_backup.go`, `backup.go`, page `ba`, `Order` 83, icon `💾`, `settings_page_backup`, Phase 30, BKP-01..03,
  MSG-10) is `PrivateOnly` (`PrivateNoteKey` `settings_bkp_group_note`), `Hidden` in Staff Groups (`settingsBackupHidden`, failing
  closed on fresh DB errors via `settingsBackupVerifyNonStaff`), and has a static zero-I/O `MainState` (`settings_state_backup`).
  Module selection is stateless via a canonical 21-bit lowercase hex mask `m` (`0`..`1fffff`) mapping bits `0..20` to
  `backup.AllExportableModules()` (including `"messages"` and `"presence"`), with per-module toggles plus Select all (`m=1fffff`) and Clear (`m=0`)
  (`P30-04`). Action codes (every `Validate` requires private field `c` in step 1, producing 0 `getChatMember` calls on forged or
  group-menu presses): `bv` (stateless bitmask redraw `m`, `settingsRightAdmin`), `be` (Export selected modules `m`,
  `settingsRightAdminBotAdmin`, refuses `m=0` with `settings_bkp_pick_one`, delegates to `applyBackupExport` under `AcquireExport` and
  delivers `.json` only to `query.From.Id`), `bi` (opens private `.json` document wait registered on
  `settingsTypedPages[settingsPageBackup]`, part `i`, `CancelCode` `bl`, `Right` `settingsRightOwnerBotAdmin`, `WaitEndedKey`
  `settings_bkp_import_wait_ended`, keeping the wait alive on plain text or invalid/corrupt files), `bl` (cancels active wait, `t=i`,
  `settingsRightAdmin`), `bj` (Import confirm Yes, `k` 16-char base64url token, `settingsRightOwnerBotAdmin`, peeks user/chat binding,
  re-verifies fresh non-Staff-Group status and takes `AcquireImport` before the atomic Lua `GET+DEL` (a rate-limited Yes keeps the
  card and its parsed backup; a cooldown taken for a card already gone at the consume is given back through `ReleaseImport`, SET-02),
  then `applyBackupImport` / `formatBackupImportSuccess`, which appends
  `backup_import_archive_skipped` when `ImportReport.ArchiveChannelSkipped` is true), `bq` (Reset confirm ask, `m`,
  `settingsRightOwnerBotAdmin`, refuses `m=0` with `settings_bkp_pick_one`, stores one-time Redis reset token), and `bu` (Reset confirm
  Yes, `k`, `settingsRightOwnerBotAdmin`, peeks user/chat binding, re-verifies fresh non-Staff-Group status and takes `AcquireReset` before the atomic Lua `GET+DEL` (a rate-limited Yes keeps the card; a cooldown taken for a card gone at the consume is given back through `ReleaseReset`), then `applyBackupReset` /
  `formatBackupResetSuccess`). Both `/export`, `/import`, `/reset` and the Backup page call the shared apply helpers in
  `xenobot/modules/backup.go` (`applyBackupExport`, `downloadAndParseBackupFile`, `applyBackupImport`, `formatBackupImportSuccess`,
  `applyBackupReset`, `formatBackupResetSuccess`) and share `BackupRateLimiter`. With `ba` registered at `Order` 83, Main has 30
  registered pages total (`settingsMainOwnerRows = 17`, Staff Group Main hides `ba` too so `staffOwnerRows = settingsMainOwnerRows - 4`
  and Staff Group Main state lines = `len(settingsMainTitleKeys) - 7`).
- Every presence and chat Staff Group gate (`presenceIsStaffGroup`: reactions, the archive, chime-ins, toys, memories, ambient
  context, the PM brief) fails closed: a failed lookup (`staff.GetStaffGroupE`'s error) reads as a Staff Group (CHT-06). The
  Highlights Archive claims its own copy when the archive is a topic of the same group, so the copy is never archived again
  (CHT-02). The AI reaction lane reads the palette, and chime-ins read the thread guards, before any hourly budget is spent
  (CHT-03, CHT-05); the ✍ PM brief reads the log before it takes the member's cooldown (CHT-07). `/ask` and `/xeno` allow a
  missing reply target, because the Commands deletion rule removes the command before the provider answers (CHT-01). Member
  text reaches a prompt with reply tags defanged (`chatprompt.NeutralizeReplyTags`, applied by `Clean`, `CleanFileContent` and
  the brief transcript), so a planted `<reply>` can never replace a brief or verdict (CHT-04).
- **Presence** (`presence.go`, `presence_react_api.go`, `presence_reactions.go`, `settings_presence.go`, Phase 31, PRES-01..03, PRES-05,
  REACT-04..05): admin-configurable social reaction settings live in `chat_presence` (migration `20261127120000_add_chat_presence.sql`,
  `xenobot/db/presence/`, `skipLocal` cache key `chat_presence:<chat>`, no GORM `default:` tags on booleans so Go `false` always persists
  explicitly, column-targeted upserts, strictly separate from Owner-only AI consent in `chat_conversations`). Operational Redis state
  lives under `xenobot:presence:{<chat>}:*` outside `xenobot:cache:` (`bot_react:<msgID>` 24 h JSON, `cons:u:<msgID>:<emoji_hex>` 48 h
  distinct-member SETs, `cons:cd` chat cooldown, `cons:done:<msgID>` 48 h once-only latch, `cd:u:<userID>` 24 h user cooldown), while
  per-chat `AvailableReactions` is cached 20 min under `xenobot:cache:avail_react:<chat>`. gotgbot reads `available_reactions: []`
  (reactions turned off) as nil, which the palette takes for "all allowed", so a `setMessageReaction` that Telegram refuses with a 400
  naming `REACTION_INVALID` (`presenceReactionRefused`, by code first) stores the negative fact `{All: false, Allowed: nil}` in that same
  key for its normal TTL (`presenceStoreNoReactions`, CHT-03) instead of evicting it: every caller reads an empty non-All palette as "no
  reaction possible", so the AI lane sheds before its budget and the provider, Emoji Consensus claims nothing, the cat-sticker roll does
  nothing and `/inspect` posts its verdict with no reaction, with no `getChat` and no refused set until the entry expires. Setting reactions uses `IsBig: false` on a
  dedicated `presenceReactionPacer` (never `chatPacer`, never tripping `chatBreakers` on Telegram `400`s); clearing a reaction on `👎`
  retraction MUST send explicit non-nil `[]gotgbot.ReactionType{}` (`"reaction":[]` on the wire). `👎` retraction checks `bot_react` in
  Redis before any Telegram call, authorizes the message author, a live group admin, or an anonymous group admin (`mru.User == nil &&
  mru.ActorChat.Id == mru.Chat.Id`), clears silently, and extends the user cooldown; Emoji Consensus counts real non-anonymous members
  only (`mru.User != nil`), excludes hostile emojis, and never runs in Staff Groups, private chats, or channels. At a threshold crossing
  `presenceConsensusTry` checks `lockdown.GetActiveFresh` (fail-closed) and the chat's palette *before* claiming (the first crossed emoji the
  chat allows is the one mirrored), then claims `cons:cd` + `cons:done:<msgID>` atomically (the script answers won, already mirrored, or
  cooldown running with its PTTL) and **gives both back when the reaction could not be set**, so one failure (a disallowed emoji, a shed
  pacer call, a Telegram 400) never locks the chat or the message out. A message that crossed while the cooldown ran is retried by a timer
  (`presenceConsensusScheduleRetry`, remaining cooldown plus `presenceConsensusRetryJitter`, one per chat and message, at most
  `presenceConsensusRetryMax` 256 per replica, 3 attempts; no goroutine while it waits, lost on restart, joins `StopChat` when it fires) that
  re-reads the settings and the reactor counts first. Reaction updates are handled concurrently, so the reactor-SET script also keeps a
  per-(message, user) stamp `react:stamp:<msg>:<user>` of the newest `update_id` applied (shared with the Highlights Archive) and drops an
  older update (`-1`); the same `update_id` may touch several emojis. A mirror made with the log off keeps the author an earlier bot
  reaction stored. Retraction, consensus, archive and the ✍ PM brief each run under their own 3 s budget from `presenceStepContext`. `LoadPresence`
  registers without `SetModuleEnabled` so `/help` stays unchanged. Private Settings page `pr` (`Order` 91, icon `✨`,
  `settings_page_presence`, `OwnerOnly: false`, `PrivateOnly: true`, `PrivateNoteKey: settings_pr_group_note`, `Hidden` + fail-closed
  Staff Group gate without naming Staff Group, controls `c`/`ct`/`r`/`ai` under `settingsRightChangeInfo`, 5 rows total) pairs `y|pr` on Main keeping
  `settingsMainOwnerRows = 17` across 31 registered pages (`staffOwnerRows = settingsMainOwnerRows - 4`, Staff Group Main state lines =
  `len(settingsMainTitleKeys) - 8`), and is linked by one shortcut row (`settings_btn_chat_presence`, `a=op&p=pr`) from Owner-only
  Conversations page `p` (staying `<= 8` rows across all 8 locales with all 3 providers configured).
  Phase 32 (**Contextual AI Emoji Reactions**, `chat_react.go`, `xenobot/utils/chatprompt/reaction.go`, PRES-04, REACT-01..03) extends
  `chat_presence` via `migrations/20261128120000_add_chat_presence_ai_react_mode.sql` with `ai_react_mode` (`'off'`/`'low'`/`'medium'`,
  inline `chk_chat_presence_ai_react_mode`) and normalizes empty strings from rolling-deploy cache entries to `'off'` in `xenobot/db/presence`.
  Unaddressed group `13` messages (`chat_watch.go`) hand off to `chatReactWatch` (strictly mutually exclusive with Conversations and
  respecting `ctx.Data[presenceStaticReactedKey]`, performing zero operational Redis I/O when `EnableChat` is false or
  `chat_presence.ai_react_mode == "off"`). Operational Redis keys (`xenobot:presence:{<chat>}:ai:gap`, `:ai:cd:chat`, shared `:cd:u:<user>`
  preserving the 24 h `👎` retraction TTL in the same-slot `{<chat>}` Lua gate, and dedicated hourly budget `xenobot:chat:react:b:*` via
  `chatReserveWith`) stay outside `xenobot:cache:`. There is no Featherless text-only marker any more: every provider call of every lane goes
  through `chatConverse` (`chat_converse.go`), which on a Featherless `400`/`422` for a request with images, or a Gemini `400` for a request with audio (`chatMediaRejected`), retries once without
  them (with `chatRequest.UserNoMedia` as the prompt when the caller built one) and returns only the retry's result (`chatAnswer.TextOnly`), remembering nothing, so an unrelated `400` (context length, an unsupported
  parameter) can never switch vision off for other chats or later requests; a shutdown skips the retry. `chatConverse` also writes the one
  `[Chat] provider call` Debug line (lane, provider, model, `duration_ms`, input, output, `cache_read` and `thoughts` tokens, outcome, the
  finish reason of an empty answer; IDs, numbers and an error class only). A job that ends without reacting (shed, capped, provider error,
  empty answer, refusal, parse error, failed set) gives the chat and user cooldowns back (`chatReactReleaseCooldowns`, deleting the user key
  only while its TTL is no longer than the gate's own, so a 24 h retraction cooldown survives); a reaction or a deliberate `NONE` keeps them.
  `chatPresenceQueue` (2 workers, cap 32, launched in `chatEnsureWorkers()`) runs under `StopChat` (`chatJobs`, `chatDraining`,
  `chatContext()`), checks lazy fail-closed `presenceIsLockedDown`, inspects `chatBreaker(provider).isPaused` read-only with strictly
  non-tripping silent error shedding (never calling `chatRecordFailure`), filters against `presenceAllowedPalette` (skipping custom-only
  chats before downloads or LLM calls), assembles bounded same-thread `chatLogRecentThread` (5 entries, a 50-entry scan) + `ReplyTarget`/`Quote` + photo, sticker and GIF/video/round-video
  vision via `chat_media.go` (`chatExtractReactionMediaRef`: a photo, a sticker or the preview frame of a GIF, video, round video message or GIF/video file, or a voice message or audio file, never a PDF or text file; `ReactionUserWithMedia` adds the still-frame and audio notes; a job with a picture, no words and no image fetched is shed and gives its cooldowns back instead of reacting to the label, and so is one whose request the provider refused and only a retry without the picture or clip answered (`TextOnly`); a voice message is a candidate only in a group whose provider can hear it (`chatReactWatch` drops the clip once the provider is known, and a captionless one starts no job), with a caption it is judged on the words with the not-available note; `chatReactKindOf` still files GIFs, videos and voice messages under the text frequency, an open owner question; `TestChatReactMovingPictures`, `TestChatReactAudio`), and calls `xenobot/utils/chatprompt/reaction.go` (stdlib-only leaf, `ReactionMaxTokens = 1500`, compact prompt
  without comic archive, explicit lookalike warnings against `😂`/`🐱`/`😹`/`😻`/`😼`, strict `U+FE0F`-normalized JSON parser). Page `pr`
  renders `[Off | Low | Medium]` (`t=ai`, `v=o/l/m`) with Owner×Admin `chatconv.GetFresh` double-gating: enabling `low`/`medium` refuses
  writes with plain-text alert `settings_pr_ai_need_owner` when Owner Conversations is off (failing closed with `cannotOpen` on DB read
  error), disabling to `off` always succeeds even when locked, zero-AI controls stay independent, and `settingsPresenceMainState` counts AI
  reactions only when both `AIReactMode != "off"` and Owner Conversations is enabled/configured.
  Phase 33 (**Cat-Sticker Micro-Triggers, Highlights Archive & Backup Parity**, `presence_archive.go`, `reactions.go`, `settings_presence.go`,
  `xenobot/db/backup/`, COMM-02..05) extends `chat_presence` via `migrations/20261129130000_add_presence_stickers_and_archive.sql` with
  `cat_sticker_enabled`, `archive_enabled`, `archive_chat_id`, `archive_thread_id`, `archive_threshold` (`2..50`, default `5`),
  `archive_emoji_mode` (`'positive'`/`'all'`), `archive_delivery` (`'copy'`/`'forward'`), and durable composite-PK dedup table
  `chat_presence_archived (chat_id, message_id)` (rolling-deploy safe empty-string/zero normalization in `xenobot/db/presence`).
  Cat-sticker micro-triggers (`tryCatStickerReaction` in group `8` `reactions.go`) run only when no static rule reacted on a message with
  `msg.Sticker` matching `catStickerEmojis`, require `CatStickerEnabled`, apply a 20% `catStickerRoll` + `xenobot:presence:{<chat>}:cat:cd`
  (3 min) + lazy `presenceIsLockedDown`, intersect `["👀", "❤"]` with `presenceAllowedPalette`, call `presenceSetReaction(..., "cat")`
  (zero AI calls), and set `ctx.Data[presenceStaticReactedKey] = true`.
  Highlights Archive (`presence_archive.go`, `presenceHandleArchive` called from group `0` `handleReaction`) registers `/setarchive`
  (`SetAllowChannel(true)`) and `/unsetarchive` via `helpers.NewBotCommand`, plus group-11 `captureSetArchiveForward`, and enables Presence
  help (`SetModuleEnabled("Presence", true)`). `/setarchive` stores a 1 h `xenobot:setarchive:<targetChatID>:<msgID>` marker outside
  `xenobot:cache:`, binds a forwarded post from a channel or supergroup or binds a current forum topic directly when invoked with Change
  Info permission, verifies live admin + bot post permission, and refuses Staff Groups as both source and destination. On reactions,
  `presenceHandleArchive` counts distinct real non-bot, non-author members (`mru.User != nil`, excluding `presenceConsensusHostile` and
  honoring `positive`/`all`), tracks `xenobot:presence:{<chat>}:arch:u:<msgID>` (72 h) and fast latch `:arch:done:<msgID>` (7 d) outside
  `xenobot:cache:`, checks lazy `presenceIsLockedDown`, claims once-only in PostgreSQL via `presence.TryClaimArchived` (`ON CONFLICT DO NOTHING`),
  and delivers via `CopyMessage` (default, attaching a `t.me/c/` / `t.me/<user>/` jump button only for supergroups or public usernames)
  or `ForwardMessage`, on its own 10 s context from `chatContext()` (`presenceArchiveDeliverAndSettle`), not on what is left of the handler's
  budget. The claim and the Redis latch are written before the send, so a delivery that fails for a reason that may pass (a timeout, a rate
  limit, a `5xx`, a transport error) gives both back (`presence.ReleaseArchived`, `DEL` of the latch) and the next reaction retries, while a
  definitive refusal (a Telegram 4xx other than 429: the message is gone, the bot may not post in the archive) keeps them and is only logged. On Settings page `pr` (now 7 rows), Cat Stickers toggle `cs` and Highlights
  Archive sub-page `ph` + unlink `pu` register as `PrivateOnly` `settingsPageAction` entries on `pr` (keeping `len(settingsPages) == 31`
  and `settingsMainOwnerRows == 17`), with archive controls `ae`/`ah`/`ap`/`ad` (`settingsRightChangeInfo`, refusing unlinked enable with
  `settings_ph_need_target`, fail-closed Staff Group guard; `TestPhase33Codes`). `BackupModulePresence = "presence"` (21st backup module)
  exports/imports/clears portable `chat_presence` fields via `PresencePortableBackup` (omitting `archive_chat_id`/`archive_thread_id`),
  preserves already-linked destination targets, forces `archive_enabled = false` and sets `ImportReport.ArchiveChannelSkipped = true` on
  unlinked targets, invalidates `presence.CacheKey(chatID)` post-commit, keeps `chat_conversations` permanently excluded
  (`TestChatConversationsStayOutOfBackup`), and leaves `xenobot/modules/copy_settings.go` completely untouched.
  Phase 34 (**Room-Aware Conversations & Frictionless Catch-Up**, `chat_log.go`, `chat_history.go`, `chat_prompt.go`, `chat_run.go`,
  `chat_watch.go`, `chat_brief.go`, `presence.go`, `presence_reactions.go`, `settings_presence.go`, `xenobot/utils/chatprompt/ambient.go`,
  `xenobot/db/presence/`, `xenobot/db/backup/`, CHAT-01..05) extends `chat_presence` via
  `migrations/20261130120000_add_presence_room_and_catchup.sql` with `ambient_context`, `vocative_enabled`, and `pm_brief_react`
  (all `BOOLEAN NOT NULL DEFAULT FALSE`, no GORM `default:` tags on booleans, `msgpack` tags `ax`/`ve`/`pb`, column-targeted
  `SetAmbientContext`/`SetVocativeEnabled`/`SetPMBriefReact`, `applyPresence*` helpers, and full `BackupModulePresence` parity in
  `PresencePortableBackup`), while keeping `xenobot/modules/copy_settings.go` completely untouched.
  Ambient Room Context (`CHAT-02`, `chatAmbientContextTurns` in `chat_run.go`, `chatprompt.UserWithAmbient`) double-gates on
  `!presenceIsStaffGroup && conv.Enabled && conv.LogEnabled && pres.AmbientContext`, reads up to `chatAmbientContextLimit` (`16`, doubled from 8; `/referendum` reads the same constant) same-thread entries via `chatLogRecentThread`
  (which scans the newest `max(50, 8 × limit)` ring entries, so a forum topic's own lines are reached, and drops entries older than
  `chatLogRecentMaxAge`, 3 h, so a quiet chat's old messages are not labelled recent; an undated legacy entry is kept), and deduplicates against `chatReadHistoryWithIDs`,
  `job.quotedMessageID`, and `job.messageID`. Opt-In Vocative Addressing (`CHAT-03`, `chatprompt.ParseVocativePrefix`, group `13`
  `chatWatch`) uses pure Unicode rune prefix matching across UK/RU/EN (plus optional `b.FirstName`), skips `msg.ForwardOrigin != nil`
  and Staff Groups, requires `pres.VocativeEnabled`, and returns early before `chatReactWatch` for strict mutual exclusion.
  Reply-free `/unrollshort` and `/unrolllong` (`CHAT-04`, `chatBriefParseArgs`) accept `<N (5..200) | me | duration (60s..7d via
  extraction.ParseDurationToken)> [pm]` using thread-isolated `chatLogRecent`/`chatLogSinceUser`/`chatLogSinceTime` (answering
  `brief_empty` when nothing matches) and `chatDeliverPrivate(..., silent)` while keeping `/judge` strictly reply-only. Silent `✍`
  PM Brief (`CHAT-05`, `presenceHandlePMBrief` in `presence_reactions.go`) enforces Owner `LogEnabled` + provider, `!presenceIsStaffGroup`,
  lazy `presenceIsLockedDown`, `chatAudienceAllows`, Redis `SetNX` user cooldown (`xenobot:presence:pmbrief:cd:{<chat>}:<user>`, `60s`),
  and `chatLogEntryAt` before queueing into `chatBriefQueue` under `StopChat` with `silentPM: true` (posting zero group messages on
  success or `403`). On Settings page `pr` (now `8` rows `<= 8`), `Room & Catch-Up` sub-page `pc` (`settingsActPresenceRoom`,
  `PrivateOnly`) keeps `len(settingsPages) == 31` and `settingsMainOwnerRows == 17`, exposing Owner×Admin double-gated toggles
  `ax`/`ve`/`pb` where authorized admins can still disable (`v=0`) even when locked (`TestPhase33Codes`, `TestSettingsPresenceRoomCatchup`).
  Phase 35 (**Interactive Group Toys**, `chat_polls.go`, `chat_inspect.go`, `chat.go`, `chat_run.go`, `presence.go`,
  `presence_reactions.go`, `settings_presence.go`, `xenobot/utils/chatprompt/toys.go`, `xenobot/db/presence/`, `xenobot/db/backup/`,
  TOYS-01..03) extends `chat_presence` via `migrations/20261201120000_add_presence_toys.sql` with `referendum_enabled` and
  `inspect_enabled` (`BOOLEAN NOT NULL DEFAULT FALSE`, zero GORM `default:` tags on booleans, `msgpack` tags `rf`/`in`,
  column-targeted `SetReferendumEnabled`/`SetInspectEnabled`, `applyPresence*` helpers, and full `BackupModulePresence` parity in
  `PresencePortableBackup`), while keeping `xenobot/modules/copy_settings.go` completely untouched. Both `/referendum` and `/inspect`
  share the `StopChat`-joined toy lane (`chatToyQueue`, 2 workers, cap 16, `chatJobs`/`chatDraining`/`chatContext()`), dedicated
  hourly budget `"toy:b"` via `chatReserveWith` (`6` user / `30` chat / `300` global), `chatToyChatCooldown` (`30 s`) /
  `chatToyUserCooldown` (`20 s`), `chatToysStatsSection` in `/stats`, and `chatToyGateOf` (real non-bot user, `!presenceIsStaffGroup`,
  `!presenceIsLockedDown`, Owner×Admin double-gating, and `chatAudienceAllows`). `xenobot/utils/chatprompt/toys.go` preserves the
  stdlib-only leaf invariant (`TestChatpromptPackageIsLeaf`) with `ReferendumMaxTokens = 2000`, `InspectMaxTokens = 1500`,
  `TieBreakerMaxTokens = 1500` (thinking counts against the cap, so a toy's cap sits far above its visible answer; `TestToyTokenFloors`), `ParseReferendumJSON`, `ParseInspectJSON` (`U+FE0F` strip + non-Telegram lookalike rejection), and
  `ParseTieBreakerText`. `/referendum` (`TOYS-01`) extracts optional reply target + same-thread `chatLogRecentThread` (when
  `LogEnabled`) + command argument, sends sanitized polls via `SendPollWithContext` (`OpenPeriod = 900`, `DisableNotification: true`,
  `AllowAddingOptions: false`), and persists `xenobot:presence:poll:<poll_id>` (outside `xenobot:cache:`, 25 h TTL). Group-`0`
  `handlers.NewPoll(poll.All, chatModule.handlePollUpdate)` (`TOYS-02`, joining `StopChat`) triggers only when `IsClosed &&
  TotalVoterCount > 0 && tiedCount >= 2`, claims once-only cross-replica via `SETNX` `xenobot:presence:poll:tie:<poll_id>` (24 h TTL),
  and posts a deadpan Facility Tie-Breaker (with localized fallback if AI fails/disabled) via `AllowSendingWithoutReply: false`.
  `/inspect` (`TOYS-03`) requires `extraction.ReplyTarget` (`inspect_usage`), reuses `chatReactDownloadVision` + `chatConverse`
  (`chat_media.go` photo/sticker/image-doc vision, and the preview frame of a GIF, video, round video message or GIF/video file whose `[Media attachment]` section says it is one still frame, `chatInspectMediaDesc`; a voice message or audio file is heard on Google (`chatInspectMediaDesc` carries `chatprompt.AudioNote`) and, on a provider that cannot hear it or when it is over a cap (`chatMessageHasAudio` with no sendable ref), follows the rule below with `chatprompt.UnheardAudioNote` (`TestInspectAudio`); a picture the bot cannot attach (`chatMessageHasPicture` with no ref) and no words is `inspect_usage`, with a caption it is judged on the words with `chatprompt.UnseenPictureNote`, and a picture that was expected but could not be downloaded is `inspect_malfunction`, so no verdict is ever invented from a label; `TestInspectMovingPictures`; the Featherless image retry likewise: a verdict is never posted from a retry that dropped the
  image: the answer is `inspect_malfunction`, not a breaker failure), replies with
  `AllowSendingWithoutReply: false`, and calls `presenceSetReaction(..., targetAuthorID, "inspect")` for 24 h `bot_react` / `👎`
  retraction parity. Sub-page `pc` adds `rf` (`referendum_enabled`) and `in` (`inspect_enabled`) under `settingsPresenceNeedConv` (now
  `6` rows `<= 8`, `pr` stays `8` rows, `len(settingsPages) == 31`, `settingsMainOwnerRows == 17`).
  Phase 36 (**Personality**, `settings_presence_personality.go`, `xenobot/db/presence/personality.go`, `chat_react.go`, `reactions.go`,
  `chat_watch.go`, `xenobot/utils/chatprompt/reaction.go`, `ambient.go`) extends `chat_presence` via
  `migrations/20261202120000_add_presence_personality.sql` with `react_text_freq`, `react_sticker_freq` and `react_photo_freq`
  (`SMALLINT NOT NULL DEFAULT 0` under inline CHECKs `0..3`: 0 Normal, 1 Off, 2 Rare, 3 Often, so an unset column and an old cached
  value read as today's behaviour) and `react_topics` and `bot_names` (`TEXT NOT NULL DEFAULT ''`, one entry per line, `<= 400`;
  topics: at most `MaxReactTopics` 10 of at most 24 runes with no brackets, braces, backticks, backslash or bar; names: at most 8
  one-word names of 2 to 32 runes starting with a letter or digit, so a name can never start with `/` or `@`), with no GORM `default:`
  tags, msgpack tags `rt rs rp rtp bn`, column-targeted `SetReactFreq`/`SetReactTopics`/`SetBotNames` (normalised and validated by the
  repository before any write) behind `applyPresenceReactFreq`/`applyPresenceReactTopics`/`applyPresenceBotNames`, and full
  `BackupModulePresence` parity (`PresencePortableBackup`, `omitempty` JSON, imports normalise again), while keeping
  `xenobot/modules/copy_settings.go` completely untouched. `chatReactWatch` reads the message's kind (`chatReactKindOf`: sticker,
  photo, else text) and its frequency before any Redis I/O: Off returns with zero operational I/O, Rare and Often scale the AI
  mode's profile (`chatReactScaleProfile`: Rare halves the chance (at least 1) and doubles the gap and both cooldowns, Often doubles
  the chance (at most 100) and halves them) and the cat-sticker roll scales the same way (`catStickerRollFor`: Off never fires,
  Rare needs the extra `catStickerCoin`, Often gets a second roll); the static keyword reactions, Emoji Consensus and the archive
  ignore these frequencies. The topics reach the reaction prompt (`chatprompt.ReactionDynamic(..., topics)`: cleaned, quoted, "react
  ONLY if clearly about ... else NONE") and a NONE answer to a topic-limited job gives its cooldowns back (`chatReactApplyAnswer`
  returns false) so the next message is tried: the gap counter and the probability roll still throttle it and the hourly budgets (6 per member, 20 per group) still cap it, so off-topic chatter in a busy group can spend a group's hour before an on-topic message arrives (accepted, no extra chat cooldown); without topics a NONE stays a turn. The extra names
  join the vocative path: `chatWatch` reads the cached `chat_presence` row (only when a provider is configured, for a non-empty text that is
  not a forward and outside Staff Groups; the settings read and the Staff Group answer are memoised per update in `ctx.Data` by
  `presenceSettingsOnce` and `presenceIsStaffGroupMemo`, which `chatReactWatch` and `presenceMessageAllowed` use too, so an unaddressed
  message costs one of each exactly as before extra names existed, `TestChatWatchSharesPresenceReads`), `chatprompt.ParseVocativePrefix(text, b.FirstName, pres.BotNameList()...)` matches
  the built-in names (now also the Ukrainian vocatives Ксеноботе, Кзеноботе, Ксеноботик) and the group's own longest first, and the
  whole path is still behind `vocative_enabled`. The private Personality sub-page `pf` (`settingsActPresencePersonality`, a page action
  of `pr`; it shares the Room & catch-up row, whose label lost its arrow to fit a two-column cell, so `pr` stays `8` rows,
  `len(settingsPages) == 31` and `settingsMainOwnerRows == 17`) has three cycle buttons, the controls `qt`, `qs` and `qp` (`st` only,
  `v` exactly one digit 0..3, the absolute target of the cycle Never, Rare, Normal, Often) and two typed lists: `pw` (Set), `px`
  (Clear) and `pv` (Cancel) with the field `t` (`k` topics, `n` names). Every one needs the private owner field `c`; writes declare
  `settingsRightChangeInfo`, opening and Cancel `settingsRightAdmin`; a group menu or a Staff Group is refused before any read
  (`settingsPresenceGroupRefused`, `settingsPresenceStaffGate`) and the typed handler checks the Staff Group again and ends the wait.
  The typed door finds the two parts through `settingsTypedLookup(page, part)` (a single-part page is in `settingsTypedPages`, a page
  with several parts in `settingsTypedParts`, keyed by `settingsTypedPartKey`; both parts of `pr` register there, `WaitEndedKey`
  `settings_pf_wait_ended`). A refusal keeps the wait (`settings_pf_refuse_*`), an empty list is refused (`settings_pf_refuse_blank`:
  Clear is the way to empty one), a saved list sends the sub-page as a new message and closes the prompt, and Clear of an empty list
  writes nothing. The sub-page's rows are `[1 1 1 2 2 1 1 2]` (eight rows, with the Speaking up and Remembers rows); while neither AI reactions (mode not off with the owner's Conversations switch on) nor cat stickers can use the frequencies and topics it says so (`settings_pf_inactive_note`). `TestSettingsPresencePersonality*`, `TestSettingsPresenceReactFreq`,
  `TestChatReactScaleProfile`, `TestChatReactKindOf`, `TestChatReactFrequencyPerKind`, `TestChatReactTopics`, `TestChatBotNamesAddressing`,
  `TestCatStickerRollFor` and the extended `TestPhase33Codes` hold it; the Phase 36 migration is held by
  `TestChatPresencePersonalityMigrationStatements` (`xenobot/db/migrations`), the repository by `TestNormalizeTopics`,
  `TestNormalizeBotNames` and `TestPersonalitySettings` (`xenobot/db/presence`) and the backup by `TestBackupPresencePersonality` (`xenobot/db/backup`).
  Phase 38's Remembers sub-page `pm` (`settings_presence_remembers.go`, a page action of `pr` reached from a full-width row of the Personality page, which is now `[1 1 1 2 2 1 1 2]`, eight rows) keeps `len(settingsPages) == 31` and `settingsMainOwnerRows == 17`. Controls `lo` (lore) and `fu` (follow-ups) are `tg` only with `v` 0 or 1 and `settingsRightChangeInfo`; actions `pm` (open, `settingsRightAdmin`), `pq` (Clear ask) and `pj` (Clear Yes, field `e`, the shared two-tap card) need the private owner field `c` in step 1. Turning lore on needs the owner's Conversations then Message log; follow-ups on needs Conversations then Memory (`settings_pm_need_memories`); Off and Clear always work; turning either on clears leftovers first. Rows `[1 1 2]`, `[1 1 1 1 2]` with lore stored (`TestSettingsRemember*`, `TestPhase38Codes`). `pl` (field `v`, the page, 1 to 9 through `settingsParseNumber(v, 1)`, the private owner field `c`, `settingsRightAdmin`, so an administrator without `can_change_info` can read it) is the read-only lore list under Clear (`[📜 Show lore]`, drawn only while lore holds items, owner decision P38-07, droppable by reverting its one commit): 6 items a page (`settingsLoreViewPerPage`), each cut at 100 runes (`settingsLoreViewItemRunes`) and only then HTML-escaped, with Prev/Next, a page line and Back to `pm`; the page is clamped to 1..pages, a stale press with no lore draws the sub-page, and the view writes nothing (`TestSettingsRemembersLoreView*`, `TestPhase38ViewCode`).
- The shared duration screen (`settings_duration.go`, Phase 26, D-19) is where a timed mute or ban set from a settings page picks
  its duration: `settingsDurationPresets` (600, 3600, 21600, 43200, 86400, 259200, 604800 and 2592000 s: 10 min to 30 days,
  P-04), drawn two to a row by the pure `renderSettingsDuration(v, titleKey, action, selected, press, backFields, notice)`
  (the page header, `settings_duration_intro_tmute` or `_tban`, `settings_duration_hint`, which says any other duration from 1
  minute to 366 days is set by command, each cell `punishDurationLabel` in the view's language with `settingsSelectedPrefix` on
  the selected preset and none for a value that is no preset, then Back with the caller's fields and Close, rows `[2 2 2 2 2]`).
  `settingsDurationPreset(v)` accepts exactly a preset's canonical decimal (no sign, space, leading zero or unit), the step-1
  check of every press of a preset. `settingsTimedWord(tr, action, secs)` is the one word of an effective timed action on every
  page (`settings_opt_timed`, `{action}, {duration}`, with the `settings_opt_tmute` or `_tban` word); its `ok` is false for
  anything else, so a caller keeps its own word for an untimed or inert action. The Warnings page is its first user (plan
  26-03), the Antiflood page its second (plan 26-04, below) and the Blacklist action screen its third (plan 26-05, through
  `settingsTimedDurationScreenBack`, whose Back is the action screen); the escalation ladder reuses it. `TestSettingsDurationScreen` holds
  the parser, the shape and the mark, the timed word and the fit in 8 languages (cells at most 20 code points with the mark,
  3800 UTF-16 units with a 64-rune title, the largest button 47 bytes private and 43 group).
- The Antiflood page (`settings_antiflood.go`, page `f`, `Order` 40, icon 🌊) has a timed row since plan 26-04 (D-21, D-22):
  the keyboard is the limit stepper, the choice `[Mute | Ban | Kick]` (control `m`, which passes seconds 0 to `applyFloodMode`), the
  timed row `[Timed mute | Timed ban]`, the delete switch and Back and Close, widths `[5 3 2 1 2]`. A timed cell presses the page
  action `fd` (exactly `k`, `m` or `b`, `settingsFloodDurationFields`; right `settingsRightAdmin`, it writes nothing), which draws the
  shared duration screen titled with the Antiflood page, the stored preset marked only while that timed action is stored and
  effective, Back `{"a": "op", "p": "f"}`; a preset presses `ft` (exactly `k` and `v`, `v` a preset's canonical decimal through
  `settingsDurationPreset`, `settingsFloodTimedFields`, so a forged `k` or `v`, a missing field or an extra key is an invalid request
  in step 1 before any lookup; right `settingsRightAdminFloodBot`, the right of `/setfloodmode`), which stores through
  `applyFloodMode(ctx, p.group.Id, mode, secs)`, the function `/setfloodmode` calls, and redraws through `settingsFloodRedraw` with
  its side-effect flag, so the first timed write on a chat with no row shows `settings_antiflood_now_on` like the action press
  (D-27, D-34). `settingsFloodSettable(action, secs)` is `autoActionEffective`: the read-only note
  `settings_antiflood_action_note` shows only for a stored warn or a timed action with no duration, an effective timed action's
  line reads `settingsTimedWord` ("Timed ban, 1 day(s)", `settingsFloodPageActionWord`) and marks its timed cell, and a plain action
  is marked in the choice row; `settingsFloodActionWord` is unchanged (the Warnings page shares it). A command's duration that is
  no preset (`/setfloodmode tmute 90m`) is drawn in the action line with no preset marked. `settingsFloodNotice` maps
  `floodBadDuration` to `antiflood_setfloodmode_bad_duration` (unreachable from a valid press). Main's Antiflood line shows the
  limit only, so it has no timed word. The largest button of the duration screen is the 30-day preset, 47 bytes private and 43
  group. `TestSettingsAntifloodTimed`, `TestSettingsParityFloodTimed`, `TestSettingsDriftFloodTimed`,
  `TestSettingsAuthorityParityFloodTimed` and `TestSettingsAntifloodTimedForged` (`settings_antiflood_timed_test.go`) hold it.
- The Switches page (`settings_switches.go`, page `t`, `Order` 86, icon 🔘, `settings_page_switches`, between Deletion and Access,
  Phase 18, plan 18-06) registers from its own file through `registerSettingsPage`, with no `Hidden`, so a Staff Group's own
  menu shows it too. It has three full-width toggles, each `tg` only (`Actions`, so an `st` is an invalid request before any
  I/O) with `Validate` exactly `0` or `1` (`settingsEditSwitchValue`), pressed through `settingsToggleSet` and sending the
  absolute target: `r` Reports through `applyReportsEnabled` (the function the group branch of `/reports` calls; right
  `settingsRightAdminFloodBot`, because `/reports`' `IsUserConnected(true, true)` asks for an admin and for the bot as an
  administrator), `a` the AI spam filter and `j` Auto-approve of join requests (see below). The page reads all three on every
  draw through the error-returning readers that create nothing, `settingsSwReportsRead` (`reports.LoadChatStatusContext`: no row
  reads on), `settingsSwAIRead` (`aispam.LoadEnabledContext`: no row reads off) and `settingsSwApproveRead`
  (`greetings.LoadSettingsContext`: no row reads off, and a chat the bot has not met is read without a row being made); a failed
  read of any of them is the cannot-open edit and the unknown mark on Main. Main's state is `{n} on` (`settings_state_sw_on`, `n`
  the number of the three that are on) or `settings_state_off_plain` when none is. The body is the commands' own state sentences,
  `reports_status_enabled_group` or `reports_status_disabled_group`, a blank line, the AI block, a blank line and the Auto-approve
  sentence; a refusal or a failed save (`common_settings_save_failed`) redraws the stored state with the warn notice, and a
  stored value draws no notice. `a` is the AI spam filter through `applyAISpamEnabled` (right `settingsRightAdmin`, because
  `/aispam` has `RequireUserAdmin` and no bot check) and `j` is Auto-approve through `applyAutoApprove` (right
  `settingsRightChangeInfoBotAdmin`, the bot part judged first, as `/autoapprove` asks for the bot and then
  `can_change_info`); the menu refuses what each command refuses. The AI block is the state sentence (`aispam_status_enabled`,
  or `settings_sw_ai_off`, because the command's off sentence tells the reader to type `/aispam on`) followed by the existing
  `aispam_data_notice` while the filter can run on this bot (`aispamConfigured()`: the provider value set and `ENABLE_AISPAM` on,
  read from `config.AppConfig` only, so no Telegram call, no Redis command and no network call), and by a code-side `🚫 ` and
  `settings_sw_ai_unavailable` in the notice's place while it cannot, whatever the stored value, naming no cause, variable or
  provider. While it cannot run and the stored value is off the AI toggle is not drawn (the Off-only form, keyboard widths
  `{1,1,2}`; `{1,1,1,2}` otherwise); stored on keeps the toggle so it can be switched off, and Off always works. An On press while
  the filter cannot run (a stale or forged one) is judged before any write: the alert `settings_sw_ai_unavailable` is the press's
  one answer, nothing is written (no row, no cache write) and the page is redrawn from the stored rows (the Off-only form), as
  the Member requirements page's `settingsMreqAIGate` does (UI-SPEC check C18-11; the approved mock's "nothing edited" is
  superseded by the redraw, which repairs the stale screen). `applyAISpamEnabled`'s own refusal is unreachable behind that
  gate and maps to the same alert. Auto-approve's first press on a chat with no greetings row writes the whole greetings row
  with Welcome and Goodbye on, exactly as `/autoapprove on` does, and the Welcome and Goodbye pages read a missing row of a chat
  the bot knows as those same defaults, so they draw the same before and after (`TestSettingsParityAutoApprove`); for a chat
  missing from the chats table the Goodbye page reads off before any first greetings write and on after it, for `/welcome on`
  and `/autoapprove on` alike, a state no served group is in. Largest button 45 bytes (private) and 41 (group).
  `TestSettingsSwitches*`, `TestSettingsParity{Reports,AISpam,AutoApprove}`, `TestSettingsDrift{Reports,AISpam,AutoApprove}`
  and `TestSettingsAuthorityParitySwitches` hold it (`settings_switches_test.go`, `settings_switches_screens_test.go`).
- The Language page (`settings_language.go`, page `u`, `Order` 87, icon 🌐, `settings_page_lang`, between Switches and Access,
  Phase 18, plan 18-07) registers from its own file through `registerSettingsPage`, with no `Hidden`. It sets the language the
  bot answers in inside the group and nothing else: its one control `l` writes through `applyGroupLanguage`, the function the
  group branch of the `change_language` callback uses, and the page never reaches the callback's private branch, which writes the
  user's own language (`lang.ChangeUserLanguage` does not occur in the file; `TestSettingsLanguagePrivate` checks that the
  opener's `users.language` is unchanged). The control is `st` only (`Actions`, so a `tg` is an invalid request before any I/O)
  with `Validate` exactly two lower-case ASCII letters (`settingsLangCodeShape`), so `v=1`, `UK`, `ukr` and an empty value are
  refused in step 1; a two-letter code that is not one of the eight (`uk en es fr hi ru pt id`) passes step 1 and is refused by
  the apply function with `language_invalid_selection` as a warn notice over the stored state, writing nothing. Its right is
  `settingsRightAdmin`, as the callback's `RequireUserAdmin` asks for nothing more (the live check every press makes is
  stricter than the callback's cached one; the owner gate's carve-out applies). The page reads through `settingsLangRead`
  (`lang.LoadGroupLanguageContext`: the `chat_lang` key the bot reads, its error returned, no row created, a missing row or an
  empty value reads `uk`), and a failed read is the cannot-open edit and the unknown mark on Main. Main's state is the stored
  language by its own name and flag; a stored code the bot has no locale for (a database edit) is drawn escaped, as stored, and
  marks no cell. The body is `settings_lang_current` and `settings_lang_hint`; the keyboard is the cells of
  `config.AppConfig.ValidLangCodes` in its order (a code whose name and flag are both empty is skipped, as `/lang`'s keyboard
  skips it), two to a row, each `language_flag`, a space and `language_name` of that language's own locale file, and the stored
  language's cell shows `✅` in place of its flag (`✅ Bahasa Indonesia`, 18 code points: the prefix form is 22 and would not fit
  a 20-point cell), then Back and Close, so five rows of two with the default eight languages. `/lang` has no translation-platform
  link row either (removed from the command's keyboard by owner decision O-02, see the language golden below). A press of the stored language writes nothing and shows no notice. After a write in a menu opened
  in the group the press's translator is replaced by `i18n.MustNewTranslator` of the code just written (never re-read: another
  replica's local cache layer can still hold the old value), so the page, its notice (`language_changed_group`, the
  callback's own text) and its Back and Close labels come out in the new language, and the next press and the next group reply
  read the stored one; a menu opened in private keeps the opener's own language, names the group's new language in its current
  line and notice, and never touches `users.language`. The keys `chat_lang`, `chat_settings` and `chat` are not in `skipLocal`,
  so another replica can answer in the old language for up to `CACHE_LOCAL_TTL`, exactly as after `/lang`. Largest button 46
  bytes (private) and 42 (group). `TestSettingsLanguage*`, `TestSettingsParityLanguage`, `TestSettingsDriftLanguage` and
  `TestSettingsAuthorityParityLanguage` hold it (`settings_language_test.go`, `settings_language_screens_test.go`).
- The Log channel page (`settings_logchannel.go`, page `o`, `Order` 88, icon 🧾, `settings_page_log`, between Language and
  Access, Phase 18, plan 18-09) registers from its own file through `registerSettingsPage`, with no `Hidden`, so a Staff Group's
  own menu shows it too. It turns each of the four log categories on or off as `/log` and `/nolog` do. The four come from one table
  (`settingsLogCategories`: the control code `s a u r`, the repository name `settings admin user reports`,
  the `settings_log_cat_*` name key; its order is that of `logchannels.AllCategories`) and the controls, the body lines and the
  cells are all built from it. Each control is `tg` only (`Actions`, so an `st` is an invalid request before any I/O) with
  `Validate` exactly `0` or `1` (`settingsEditSwitchValue`) and right `settingsRightAdmin`, as `/log` and `/nolog` ask for
  `RequireUserAdmin` and nothing more (no bot check). A press goes through `settingsToggleSet` and writes exactly its own
  category through `applyLogCategory`, the function the commands call, so the other three categories are untouched. After a
  stored change the page answers and redraws first and only then posts the same `#SETTINGS` audit entry the commands post,
  `actionlog.Settings(bot, group, presser, key+" "+name)` with the apply function's `logs_enabled` or `logs_disabled` key and the
  repository name (`settingsLogControl`; the commands inline the call, there is no shared poster). `actionlog.Destination` gates
  it exactly as for the commands, so a change that turns the settings category off posts nothing, and a press of the stored value
  (only a stale screen sends one, because a cell always targets the opposite of what it shows) writes the same row again and posts
  again, as `/log admin` on an already-on category does. A stored change always leaves its entry: when the read-back and the
  helper's second read both fail, so the page cannot be drawn (the helper has already answered with the cannot-open edit), the
  entry is posted all the same (`TestSettingsLogChannelAuditSurvivesFailedReadBack`, `settings_logchannel_audit_test.go`: a
  short database fault right after the write). The page reads through `logchannels.LoadContext` (the `settingsLogRead`
  seam: the `log_channel:<chat>` key the commands read, its error returned, a chat with no channel read as `nil`, nothing created)
  and a failed read is the cannot-open edit and the unknown mark on Main. Privacy (D-07): the page is read by every member of
  a group menu while the log channel is private to the administrators, so the renderer (`renderSettingsLogChannel`, pure) receives
  only `settingsLogState` (linked or not, and the four flags) and never the row, `logs_current` is never used and no screen, notice
  or alert names the channel's title or ID. The body is `settings_log_status` with `settings_state_linked` or
  `settings_state_not_linked`, one `settings_main_state_line` per category (check or cross, the name, On or Off), a blank line and
  the hint `settings_log_hint` (linking and unlinking stay `/setlog` and `/unsetlog`); the keyboard is the shared two-column
  toggle grid `settingsToggleGrid` (`settings_toggle.go`: cells "icon name", two to a row, an odd last cell alone, the icons
  passed in; the Locks page reuses it with the lock icons) then Back and Close, so the rows are `{2,2,2}`. Main's state is Linked
  or Not linked. With no channel linked (`settingsLogStateOf(nil)`) the four lines read Off, the cells are still drawn and a press is
  refused with the command's own notice `logs_not_set` (a warn line over the redraw, the callback answered once): `applyLogCategory`
  answers `logNotSet` before any write, so no row is created, and nothing is posted; a channel unlinked after the page was drawn is
  refused the same way and the redraw reads Not linked. A failed save (`logSaveFailed`) redraws the stored state with
  `common_settings_save_failed` and posts nothing, and an unknown name (unreachable from a button) maps to the same notice path.
  A refused or failed press never posts: the audit post follows only `logApplied`. Linking and unlinking are not on the page
  (`/setlog` forwarded from the channel and `/unsetlog`), which the hint says. `TestSettingsLogChannelOpens`,
  `TestSettingsParityLogCategory` (the press and `/log` or `/nolog` leave the same row, cache state and audit post),
  `TestSettingsLogChannelNotLinked`, `TestSettingsLogChannelPrivacy` (a group menu and a private menu of an administrator who is not
  the creator, every kind of press, the bot's edits, answers and messages searched for the channel's title and ID),
  `TestSettingsLogChannelForged` and `TestSettingsLogChannelFailedSave` hold it (`settings_logchannel_test.go`). The category
  controls have no extra command to compare with beyond `/log` and `/nolog`, so beside the parity test they carry a drift test
  (`TestSettingsDriftLogChannel`: the page draws what `/nolog` stored, and a log post of a category the page turned off is not
  sent), an authority-parity test (`TestSettingsAuthorityParityLogChannel`: a live administrator writes by both with no bot check,
  a plain member is refused by both, an administrator the owner gate refuses is refused by the menu only, the documented
  carve-out), `TestSettingsLogChannelReadsCreateNothing` (no row, no chats row and no cache key for a chat with no channel, the
  commands' own key for a linked one, a failing reader is the cannot-open edit and the unknown mark) and the worst-case
  tests `TestSettingsLogChannelCallbackBytes` (45 bytes private, 41 group, `{2,2,2}` for every one of the 17 states) and
  `TestSettingsLogChannelPageFitsEveryLocale` (3800 UTF-16 units and 20-code-point cells in 8 languages)
  (`settings_logchannel_screens_test.go`).
- The Anonymous admins page (`settings_anonadmin.go`, page `y`, `Order` 89, icon 🎭, `settings_page_anon`, between Log channel and
  Access, Phase 18, plan 18-10) registers from its own file through `registerSettingsPage`, with no `Hidden` and not `OwnerOnly`,
  so every administrator the owner gate admits can open it, a Staff Group's own menu included. It shows `/anonadmin`'s own
  sentence for the mode (`admin_anon_admin_enabled` or `_disabled`, whose two paragraphs are one translated string with a `%s`
  for the group title: `renderSettingsAnonAdmin` splices `staffDisplayTitle` (escaped, capped at 64 runes) into it with
  `fmt.Sprintf` after translation, not the command's raw `HtmlEscape`), a blank line and the hint `settings_anon_hint` (only the
  owner can change it and the bot must be an administrator), then the full-width toggle `settings_btn_anon_toggle` and Back and
  Close, so the rows are `{1,2}`. Its one control `m` is `tg` only (`Actions`) with `Validate` exactly `0` or `1`
  (`settingsEditSwitchValue`) and declares `settingsRightOwnerBotAdmin`, the only control that does: `/anonadmin` changes the
  mode only for the live creator (`RequireUserOwner`) and only behind `RequireBotAdmin` (its descriptor runs it on every
  invocation), so the press needs the creator from its own member record and the bot an administrator by the commands' own
  predicate, the bot part judged first. A non-owner administrator is answered the alert `chat_status_owner_button_error` and the
  bot not being an administrator the notice `chat_status_bot_not_admin`, each with nothing written and the callback answered
  once. The press goes through `settingsToggleSet` and writes only through `applyAnonAdmin`; a press of the stored value writes
  nothing and redraws with no notice (the command would say "already"), and a failed save redraws the stored state with
  `admin_anon_admin_db_error`. There is no confirmation card for turning the mode on (UI-SPEC A18-A12: the sentence says what the
  mode lets anonymous admins do, and Off is one tap). The page reads through `admin.LoadAnonAdminContext` (the `settingsAnonRead`
  seam), which never creates the `admin` row that `/anonadmin`'s own read creates, so opening Main or the page leaves no row, and
  a failed read is the cannot-open edit and the unknown mark on Main. Main's state is `common_status_on` or `common_status_off`.
  Stated and accepted looseness: opening the page needs only the live admin check every press makes, so it opens, and shows the
  mode, while the bot is not an administrator, whereas `/anonadmin`'s status view is refused then (`RequireBotAdmin` runs on
  every invocation). Viewing writes nothing and the text is what any administrator sees in the group, so this is not a
  behaviour change; the change is refused exactly as the command refuses it. `TestSettingsAnonAdminOpens`,
  `TestSettingsParityAnonAdmin` (the press and `/anonadmin on|off` by the live creator leave the same row and the same behaviour
  of the anonymous-admin check) and the tests that follow hold it (`settings_anonadmin_test.go`).
- The Locks page (`settings_locks.go`, page `k`, `Order` 44, icon 🔐, `settings_page_locks`, between Antiflood and Welcome, Phase 18,
  plans 18-11 and 18-12) registers from its own file through `registerSettingsPage`, with no `Hidden`, so a Staff Group's own
  menu shows it too. It is drawn from the one table `settingsLockRows` (22 locks: the two-letter control code a button carries,
  the kind `/lock` takes, the name key and the page, 12 on page 1 and 10 on page 2) and every control, line and cell is built
  from it. The 22 controls are `tg` only (`Actions`, so an `st` is an invalid request before any I/O) with `Validate` exactly `0`
  or `1` (`settingsEditSwitchValue`) and each declares `settingsRightAdminFloodBot`, because `/lock` and `/unlock` ask
  `IsUserConnected(true, true)` first (an administrator and the bot as an administrator): the press needs both, the bot part
  judged first, and the refusal is the notice `connections_is_user_connected_bot_not_admin`. A press goes through
  `settingsToggleSet`, writes exactly its own lock through `applyLock` (the function the commands call, with the row's `Kind`;
  no other lock is touched) and redraws the page the lock is on, so no page field travels with a toggle. A lock with no row
  reads Unlocked, as the watchers read it, so the page lists all 22 locks while `/locks` lists only the ones that have a row;
  the two never disagree on a value. The page reads through `locks.GetChatLocksCachedContext` (the `settingsLocksRead`
  seam: the `locks_map:<chat>` key the watchers read, its error returned, no row created) and a failed read is the cannot-open
  edit and the unknown mark on Main. Main's state is `settings_state_locks_on` with the number of the table's kinds stored
  locked. The body is the intro (`settings_locks_intro`: admins and approved members are exempt), one
  `settings_main_state_line` per lock of the page (🔒 or 🔓, the name, `settings_locks_state_on` or `_off`), the page line
  (`staff_panel_page`) and the status slot; the keyboard is the shared two-column toggle grid `settingsToggleGrid` with the lock
  and the open lock as icons, the pager row and Back and Close. There is no confirmation card for `all` or `messages`
  (A18-8, parity with `/lock all`: one tap undoes it; the owner decides in `18-SPIKE.md`).
  The status slot carries the Phase 16 right line, because a lock deletes a message only while the bot can delete it: every
  draw (open, a toggle, a page turn) makes exactly one live `getChatMember` of the bot through `settingsDelReadRight`,
  `deletionReadBotRight` and the deletion pacer under `settingsDelHereTimeout`, after the press is answered empty and before the
  edit, and a press refused in step 1 or by its right makes none. `🚫 ` and `settings_del_no_right` is a definite cannot, `❔ `
  and `settings_del_right_unknown` anything that could not be established, nothing when the bot can delete; no button is ever
  disabled, and no new pacer, key or shutdown handler exists. Main makes no call for the Locks line.
  The pager is the page action `kg` (`settingsActLocksPage`, exactly the field `v`, one or two ASCII digits through
  `settingsParseNumber`, right `settingsRightAdmin`; anything else, a missing `v` and an extra key included, is an invalid
  request in step 1): `v` is the absolute page, clamped to 1..2 (`0` is page 1 and `9` page 2). Next (`staff_panel_next`) is
  drawn only on page 1 and Prev (`staff_panel_prev`) only on page 2, each sending the absolute page, and the page line reuses
  `staff_panel_page`, so no new key was needed and no button is dead. Page 1 is the rows `{2,2,2,2,2,2,1,2}` (the private
  menu's row limit of 8, by design) and page 2 `{2,2,2,2,2,1,2}`; Refresh (`op`) opens page 1 and a toggle redraws the page its
  lock is on. A failed write (`lockSaveFailed`) redraws the stored state with the command's own `locks_lock_failed` or
  `locks_unlock_failed` naming the lock by its localized name (`NameKey`), escaped, because the locale text is the command's
  printf template and the page is HTML. A press refused with a notice (the bot is not an administrator by the cached list,
  `connections_is_user_connected_bot_not_admin`) redraws the page through the same open path as every page, so that draw
  states the right too and nothing is written; a press refused with an alert (a plain member, a gated administrator) or in
  step 1 (a forged field) makes no read of the bot. Cost: Main makes no Telegram call for the Locks line; a draw of the page
  makes the pipeline's calls (the live `getChatMember` of the presser, plus the cached bot-administrator predicate of the
  right, which loads the admin cache with one `getChatMember` of the bot only while it is cold) and the right line's one
  read; the lock map is read once through the cache. Tests: `TestSettingsLocksOpens`, `TestSettingsParityLock` (a press and
  `/lock` or `/unlock` leave the same rows and `locks_map` state, and `/locks` lists the stored value),
  `TestSettingsLocksPager`, `TestSettingsLocksRightLine`, `TestSettingsLocksForged` and `TestSettingsLocksFailedWrite`
  (`settings_locks_test.go`).
- The list engine and the Blacklist page (`settings_list.go`, `settings_blacklist.go`, Phase 19, plan 19-03). The three list pages
  (Blacklist `b`, Filters `i`, Notes `e`) are one engine and three tables: a `settingsListDef` names the page's key, `Order`, icon,
  codes (pager, delete ask, delete Yes), right, strings and the seams that read, count and delete its entries, and `settingsListPage`
  builds the ordinary `settingsPage` from it (pure; `registerSettingsList` registers it and records the table in `settingsLists`, so
  `TestSettingsListKeysExist` can prove every key a table reads through a field in 8 languages). No renderer, validator or gate asks
  which page it serves. Every list page is `PrivateOnly` (D-01), so a group menu shows only the framework note and never runs this
  code, and every list action requires the owner field `c` in its `Validate`, so the same press of a group menu is an invalid
  request in step 1 with no `getChatMember` and no read. A draw reads the chat's list fresh, chat-scoped and with the error
  returned (`settingsBlacklistRead`, which adapts `blacklists.ListBlacklistEntriesFresh`; the command's hiding getter
  `GetBlacklistSettingsContext` is never called by a page), creates nothing and caches nothing, sorts it by the lower-cased text in
  code point order with ties by row ID (`settingsListSort`) and cuts the page in Go: eight entries a page, each a numbered body line
  `N. <code>text</code>` whose number is the global position (never a button label, M44), the text stripped of bidirectional controls,
  collapsed, cut at 32 code points with an ellipsis and then HTML-escaped (`settingsListLabel`). The pager is the page's `bp` action
  with exactly `c` and `v` (1 to 4 digits, clamped to 1..pages when drawn, `0` is page 1), Prev only after page 1 and Next only before
  the last page, each carrying the absolute page; a page line `Page N/M` shows only with more than one page. An empty list draws the
  intro and the empty line only. A failed read is the cannot-open edit, a failed count the unknown mark on Main. The page's `Open`
  chooses its screen from the press (the framework's notice refusal redraws through `Open`): page 1 for `op`, the ask's page for the
  delete ask, the page holding the entry for the Yes, and a table's `Redraw` entry for an action it names. `settings_bl_*` strings
  are plain, with the word and the action line spliced after translation; the Blacklist page's action line says one action only when
  every word has it and `Mixed` otherwise (C-02).
  Deleting an entry (D-05, D-06): a numbered button `🗑 N` carries only the entry's row ID `r` and the page `v` (`bx`, an `r` of 1 to
  17 digits with no sign or leading zero and a `v` of at most 4, both checked in step 1) and the press runs the whole pipeline with
  the table's right, so a presser without it never sees the card; the entry is then read fresh by `(id, chat_id)`, a gone or foreign
  row (which answer alike, so there is no oracle) redraws page `v` with `settings_entries_already_removed` and no card, else the
  shared card of `settingsCardRowsTo` names the entry (cut at 100 code points, escaped, spliced after translation), Yes `by` carrying
  `r` and `e` (the expiry minute) and No `bp` carrying the ask's page, so a cancelled delete returns where the owner was. The Yes
  runs the whole pipeline again on a fresh member record (a demotion between the taps is refused), then `settingsCardExpired` (an
  expired Yes redraws the page holding `r` with `settings_card_expired` and deletes nothing), then the table's `Remove`, which for the
  Blacklist page is `applyBlacklistRemoveByID`: one conditional `DELETE ... WHERE id = ? AND chat_id = ?` and the `blacklist:<chat>`
  drop. A Yes whose row went (another admin, or the word deleted and added again, which is a new row ID) deletes nothing and answers
  the already-removed notice; a removed row redraws the page where its text sorts among the remaining entries with
  `settings_bl_removed`; a failed delete redraws the page holding `r` with `common_settings_save_failed`. Every blacklist write
  declares `settingsRightRestrictBotRestrict`, so a bot that cannot restrict answers the notice `chat_status_bot_restrict_error` and
  draws no card (`TestSettingsBlacklistDelete`, `TestSettingsListForged`, `TestSettingsParityBlacklistRemove`).
  The action screen (D-08, C-02, C-15, U-3, U-10): the list page's row after the pager is `[⚡ Set action]` (`bo`, no field besides
  `c`, right `settingsRightAdmin`) on a list with words and nothing on an empty one, and the screen draws `Action: X` only when
  every word has the same action, else `Action: Mixed` with one `settings_bl_action_count` line per stored value (most words first,
  ties by value; the eight values the table's CHECK allows, `none` worded `Delete only`, `tban`, `tmute` and `delete` as stored,
  escaped and capped at 16 code points) and the mixed hint. A uniform `tban`, `tmute` or `delete` is drawn as stored with the inert
  line and no choice marked; the choices are exactly the command's five, `[Warn | Mute | Kick]` and `[Ban | Delete only]`, each
  pressing `bs` with `v` one of `blacklistActionValues` (lower case; `Ban`, `tban` and `delete` are invalid requests in step 1) and
  `settingsRightRestrictBotRestrict`, which calls `applyBlacklistAction`, the function `/blacklistaction` uses (one `UPDATE` of every
  word of the chat, `blacklist:<chat>` dropped), and redraws the screen from a fresh read with no notice; an empty list (reached
  only by a stale press) draws the no-words line with the navigation row alone and a stale `bs` answers the notice
  `settings_bl_action_no_words`. A notice refusal of `bs` redraws the action screen through the table's `Redraw` entry. Back from the
  screen opens the list (`a=op&p=b`), not Main. A stored `none` is accepted by PostgreSQL since plan 19-01's migration
  (`TestSettingsBlacklistAction`, `TestSettingsParityBlacklistAction`, `TestSettingsDriftBlacklist`,
  `TestSettingsAuthorityParityBlacklist`: the four refusals of the ninth right with nothing written, the commands refusing or
  writing for the same member and bot records, and the owner-gate carve-out). Since plan 26-05 (D-21, D-22) the action screen has
  the timed row `[Timed mute | Timed ban]` after the two choice rows (`settings_opt_tmute`, `settings_opt_tban`), so a list with
  words draws rows `[3 2 2 2]`. The entries carry `Secs` (`settingsListEntry.Secs`, read only by this page, zero on every other
  list page, the Blocked sources page's included, so it draws exactly what it drew), and an action is uniform only when the action
  and the seconds are equal on every word (`settingsBlacklistUniformAction`): a uniform effective timed action reads
  `settingsTimedWord` ("Timed mute, 1 hour(s)", a duration no preset holds such as `/blacklistaction tban 90m` included,
  `settingsBlacklistEntryWord`) on the action line of the list page and of the screen and marks its timed cell, the count lines of
  mixed words group by action and seconds, and the inert line shows for a uniform value the page does not offer
  (`settingsBlacklistActs`: a timed action with no duration, `delete`); `settingsBlacklistActionWord` is unchanged (the Blocked
  sources page shares it). A timed cell presses `bd` (exactly `c` and `k`, `m` or `b`; right `settingsRightAdmin`, it writes
  nothing), which reads the list fresh and draws the shared duration screen (`settingsTimedDurationScreenBack`, the shared core of
  `settingsTimedDurationScreen` with the caller's Back) titled with the Blacklist page, the preset every word has marked only while
  that timed action is every word's and effective, Back `{"a": "bo"}` to the action screen; a preset presses `bz` (exactly `c`, `k`
  and `v`, `v` a preset's canonical decimal, so a forged `k` or `v`, a group menu's `u`, a missing field or an extra key is an
  invalid request in step 1 before any lookup; right `settingsRightRestrictBotRestrict`, judged live), which stores through
  `applyBlacklistAction(ctx, p.group.Id, mode, secs)`, the function `/blacklistaction` and `bs` call, and redraws the action screen
  with `bs`'s notices (`settingsBlacklistRedrawSet`: no words, a failed save). A notice refusal of `bz` or `bd` redraws the action
  screen through the table's `Redraw`. A plain choice clears the seconds. The page's typed add passes the words' seconds to
  `applyBlacklistAdd`, so a word added from the page takes the shared timed action too. The duration screen's largest button is the
  30-day preset, 47 bytes private (`bd` 37). `TestSettingsBlacklistTimed`, `TestSettingsParityBlacklistTimed`,
  `TestSettingsDriftBlacklistTimed`, `TestSettingsAuthorityParityBlacklistTimed` and `TestSettingsBlacklistTimedForged`
  (`settings_blacklist_timed_test.go`) hold it. The worst cases are measured, not assumed:
  `TestSettingsListBlacklistCallbackBytes` renders a 79,992-entry list (9,999 pages, 17-digit row IDs, a 14-character chat ID, a
  10-digit opener) and holds every button at most 64 bytes with the UI-SPEC's exact sizes (pager 40, ask 60, Yes 64, action 33,
  choice 40 and ban 39, Main cell 37 private and 33 group) and `Omitted` at 0, a row with an 18-digit ID getting no delete button
  and counting 1; `TestSettingsListBlacklistPageFitsEveryLocale` holds the list page of 32-ampersand entries with the two longest
  notices, the mixed action screen with eight count lines, the card with a 100-code-point entry and the group note to 3800 UTF-16
  units in all 8 languages with a 64-rune title, and the row widths to the UI-SPEC (`{4,4,2,2,2}` middle page with the Add button, `{3,2,2,2}` action
  since plan 26-05 (also the mixed timed and uniform timed screens, and `{2,2,2,2,2}` for the duration screen),
  `{2,2}` card, `{1,2}` and `{2}` note); `TestSettingsBlacklistReadsCreateNothing` that opening Main, the page, the action screen and a
  forged ask on a chat with no rows creates no row and fills no key in either menu. The page's action codes are `bp bx by bo bs bn bc`
  (since plan 26-05 also `bd bz`, so `bp bx by bo bs bn bc bd bz`)
  (the pager is `bp` and Add is `bn` because the Deletion page's bot row codes `bw bg br ba bm` must stay unique among the codes of
  the section and row tables and the actions). Plan 19-04 adds the typed add. `bn` (Add words, the table's `AddCode`) needs the
  owner field `c` and the page's write right and writes the one wait of the user (`settingsInputSet`: page `b`, part `w`, the menu
  message as `m`, ten minutes) through `settingsListRunAdd`, then edits the menu message into the prompt (`renderSettingsListPrompt`:
  `settings_bl_wait`, `settings_bl_wait_rules` with 100, the wait footer, the replaced note when it replaced another wait, one
  Cancel); with no Redis or a failed write it answers the alert `settings_entries_add_unavailable` and edits nothing, while the
  list, the delete card and the action keep working. `bc` (Cancel, fields `t` and `c`, `t` a part of the page) ends the wait as the
  editor's Cancel does and edits the message into the list's page 1. The Add button is first in the add row, `[➕ Add words | ⚡ Set
  action]` and `[➕ Add words]` alone on an empty list. The typed message (`settingsBlacklistTyped`, run by the door's list branch)
  is the text or caption split by `strings.Fields`, a repeat counted once, sorted against a fresh read into too long, too broad,
  already listed and addable; with none addable it is refused with the counts and the wait kept, else it is claimed and stored
  through `applyBlacklistAdd`, the function `/addblacklist` stores through, and the list page arrives as a new message at the page
  of the first word added with one count line per non-zero category (counts only, never a word) while the prompt is closed.
  A table with a two-step add gives `TwoStep` (Phase 19 plan 19-06: `Normalise`, `Check`, `IsFilter`, `Apply`, `KeyLineKey`, `SavedKey`; the flow itself,
  described in the door's bullet under Handlers, is the engine's) and leaves `Typed` nil, and may give `AddGate`, which the Add press consults first: a
  non-nil screen is drawn instead and no wait is created (the Filters cap of 150). A page therefore gives hooks only and writes no flow code. The
  Add prompt of a two-step page also carries `settings_entries_step` (1 of 2, or 2 of 2 with the escaped keyword line of `KeyLineKey` and
  `settings_entries_wait_content_limits` 4096 and 1024), so `renderSettingsListPrompt` takes the keyword.
- The Filters page (`settings_filters.go`, page `i`, `Order` 47, icon 🔁, `settings_page_filters`, between Blacklist and Welcome, Phase 19,
  plan 19-07) is the second table of the list engine and the first on its two-step add. It registers from its own file through
  `registerSettingsList` (one call, `settings_pages.go` untouched), is `PrivateOnly` (a group menu shows the framework's note and never
  runs it) and declares `settingsRightChangeInfo` for every write, the right `/filter` asks for. Its codes are `ig` (pager), `ix` (delete
  ask), `iy` (delete Yes), `ia` (Add) and `ic` (Cancel, `t` = `k` or `y`). It reads through the fresh, chat-scoped, non-creating readers
  of the filters repository (`settingsFiltersRead`, `settingsFiltersEntry` and `settingsFiltersCount` over `ListFilterEntriesFresh`,
  `GetFilterEntryFresh` and `CountFiltersContext`), never the commands' cached getters, and Main reads the fresh count as `n/150`
  (`CountMax`, the unknown mark when the count failed, `In private` in a group menu with no `MainState` call). The page gives hooks only and
  writes no flow code: `Normalise` is the words of the first message joined by one space and lower-cased (the form `/filter` stores),
  `Check` is `checkFilterKeyword`, the check `/filter` runs, so the command and the page refuse alike (a failed lookup is an error that keeps
  the wait), `IsFilter` is true, and `Apply` stores the reply the engine extracted with `content.ExtractTypedNoteOrFilter` (exactly the row
  `/filter K` replying to that message stores) through `applyFilterAdd`. An existing keyword is refused, never overwritten (research C-09):
  the menu does not edit content, and no page code calls `UpdateFilter` or the overwrite cache. The hook `Apply` takes the sender's translator,
  so a taken result can word its own reason. The refusals are the page's own words: over 100 code points `filters_keyword_too_long`, too broad
  `filters_keyword_too_broad` (the command's texts), an existing keyword `settings_flt_refuse_exists` naming it escaped, the cap
  `settings_flt_refuse_cap` with 150, and a lookup that failed `settings_check_failed` with the wait kept. A refusal at step 1 keeps the wait
  at step 1; the same checks run again at step 2 against a fresh read, and a keyword another admin stored between the steps, or the cap
  reached meanwhile (`filterExists`, `filterRaced`, `filterCapReached` from `applyFilterAdd`), ends the wait with the reason and
  `settings_edit_wait_stopped`, so nothing is overwritten and a stranded user is never left waiting. The Add press consults `AddGate`
  (`settingsFiltersAddGate`) first: a fresh count at `filtersCapMax` redraws page 1 with the cap notice and creates no wait, and a count that
  cannot be read is the cannot-open edit. A filter is deleted behind the engine's two-tap card: `settingsFiltersRemove` calls
  `applyFilterRemoveByID`, one conditional `DELETE ... WHERE id = ? AND chat_id = ?` that drops `filter_list:<chat>` and
  `filters_optimized:<chat>` only when a row went, so another chat's ID deletes nothing; the card names the keyword
  (`settings_flt_delete_ask`) and the removed notice `settings_flt_removed`. The three read seams are built by the engine's generic
  adapters (`settingsListReader`, `settingsListEntryReader`, `settingsListCounter`), so a table that reads a repository gives its row
  type and one `entryOf` function. Every write is judged like a press on every step (the live `getChatMember`, the owner gate,
  `settingsRightChangeInfo`, the live `getChat`), and a typed step whose member lost the right ends the wait with
  `settings_no_change_info` and `settings_edit_wait_stopped`. There is no bot check, as `/filter` has none. The owner-gate
  carve-out stands: a non-owner administrator with the switch off is refused by the menu and not by the command. Parity with
  the commands is proved by `TestSettingsParityFilterAdd` (a text with entities and newlines, a photo with a caption, a sticker and
  a text with markdown buttons including a `javascript:` link: the page and `/filter K` replying to the same message leave the same
  row and drop the same keys), `TestSettingsParityFilterRemove` (a delete by row ID and `/stop K`), `TestSettingsDriftFilters` and
  `TestSettingsAuthorityParityFilters`, and the limits by `TestSettingsListFiltersCallbackBytes` (the Yes is exactly 64 bytes at a
  17-digit ID; pager 40, ask 60, Add 33, Cancel 37), `TestSettingsListFiltersPageFitsEveryLocale` (3800 UTF-16 units in 8 languages,
  rows `{4,4,2,1,2}` for a full middle page) and `TestSettingsFiltersReadsCreateNothing`; the forged presses of the page's codes are
  held by `TestSettingsListForged`.
- The Notes page (`settings_notes.go`, page `e`, `Order` 72, icon 📝, `settings_page_notes`, between Rules and Member requirements, Phase 19,
  plan 19-09) is the third table of the list engine and the second on its two-step add. It registers from its own file through
  `registerSettingsList`, is `PrivateOnly` and declares `settingsRightChangeInfoBotAdmin` for every write (the right `/save` and `/clear`
  ask: the bot an administrator, then `can_change_info`). Its codes are `eg` (pager), `ex` (delete ask), `ey` (delete Yes), `ea` (Add) and
  `ec` (Cancel, `t` = `n` or `c`). It reads through the fresh, chat-scoped, non-creating readers of the notes repository
  (`settingsNotesRead`, `settingsNotesEntry`, `settingsNotesCount` over `ListNoteEntriesFresh`, `GetNoteEntryFresh` and `CountNotesFresh`, built by
  the engine's generic adapters) and never reads `notes_settings` (the private-notes switch is `/privnote`'s), so opening the page creates no
  row; Main reads the fresh count in digits (no cap). A note that only administrators can fetch has its line tagged ` · admins only`
  (`AdminTagKey`). The page gives hooks only: `Normalise` is the first message trimmed and lower-cased, `Check` is `checkNoteName`, the
  check `/save` runs (blank, a name with white space, a leading `#` or over 100 code points `notes_name_invalid`, then an existing name),
  `IsFilter` is false, and `Apply` stores the content the engine extracted with `content.ExtractTypedNoteOrFilter` (exactly the row
  `/save NAME` replying to that message stores, the directives and flags included) through `applyNoteAdd`. The private-flag conflict is one
  pure helper both share, `resolveNotePrivateConflict`: a note with both `{private}` and `{noprivate}` keeps neither flag, and the page's
  saved notice adds `/save`'s own `notes_private_conflict_warning` (no user text in it). An existing name is refused, never
  overwritten (research C-09): `settings_notes_refuse_exists` naming it escaped at step 1, which keeps the wait at step 1, and again at
  step 2 against a fresh read (`noteExists`, `noteRaced` from `applyNoteAdd`), which ends the wait with the reason and
  `settings_edit_wait_stopped`; no page code calls `UpdateNote` or the overwrite cache. A failed lookup is `noteSaveFailed`, an error that
  keeps the wait with `settings_check_failed`. A note is deleted behind the engine's two-tap card: `settingsNotesRemove` calls
  `applyNoteRemoveByID`, one conditional `DELETE ... WHERE id = ? AND chat_id = ?` that drops `notes_list:<chat>` only when a row went,
  so another chat's ID deletes nothing; the card names the note (`settings_notes_delete_ask`) and the removed notice is
  `settings_notes_removed`. Every write is judged like a press on every step: `settingsRightChangeInfoBotAdmin` judges the bot first
  (the cached `IsUserAdmin` of the bot, the notice `connections_is_user_connected_bot_not_admin`; in the typed door a false is
  classified by one live `getChatMember` of the bot, a definite non-administrator ending the wait and a 429 or 5xx keeping it with
  `settings_check_failed`) and then the member's `can_change_info` (the alert `settings_no_change_info`). The owner-gate carve-out
  stands: a non-owner administrator with the switch off is refused by the menu and not by the command. Parity with the commands is proved by
  `TestSettingsParityNoteAdd` (a text with entities and newlines, a photo with a caption holding `{admin}`, a video, markdown buttons and a text
  with both `{private}` and `{noprivate}`: the page and `/save NAME` replying to the same message leave the same row, flags included, and drop
  the same key), `TestSettingsParityNoteRemove` (a delete by row ID and `/clear NAME`), `TestSettingsDriftNotes` and
  `TestSettingsAuthorityParityNotes` (the bot a member, an administrator without `can_change_info`, a plain member, the owner gate, every check
  held: presses and both typed steps), and the limits by `TestSettingsListNotesCallbackBytes` (the Yes is exactly 64 bytes at a 17-digit ID;
  pager 40, ask 60, Add 33, Cancel 37), `TestSettingsListNotesPageFitsEveryLocale` (3800 UTF-16 units in 8 languages, rows `{4,4,2,1,2}` for a
  full middle page with every entry admin-only) and `TestSettingsNotesReadsCreateNothing` (no `notes`, `notes_settings` or `chats` row and no
  `notes_list` key from opening Main, the page or a forged ask); the forged presses of the page's codes are held by `TestSettingsListForged`.
- The Blocked sources page (`settings_fwdblock.go`, page `v`, `Order` 11, icon 🚷, `settings_page_fwdblock`, between Staff Group and Lockdown, quick
  task 261113-tjj) is the fourth table of the list engine and the one page of the menu that exists only for a Staff Group: the forward
  blocklist of the `/addfwdblock` family (see Subsystem traps). It registers from its own file through `registerSettingsList`, is
  `PrivateOnly` (a group menu, the Staff Group's own included, shows the framework's note and reads nothing) and gives the list table's new
  optional `Hidden func(*gotgbot.Chat) bool` (`settingsFwdBlockHidden`: true unless the cached gate `staff.GetStaffGroup` answers a Staff
  Group, an error or a missing row hides the page, and the gate is the variable `settingsFwdBlockStaffGate`). `settingsListPage` passes `Hidden`
  to the page, so Main leaves the page out and `openPage` refuses a forged `op` with `common_callback_invalid_request`, and the
  framework's `Hidden` check in `runPageAction` (`settingsPress.pageHidden`, before the right) refuses every action of the page, so a forged
  press of any of the page's seven codes in a chat that is not a Staff Group (or whose gate says no) is the same invalid-request alert,
  whoever presses it (never the owner-only alert of the write right), writes nothing and reads nothing. The
  codes are `vg` (pager), `vx` (delete ask), `vy` (delete Yes), `va` (Add), `vc` (Cancel, `t` = `s`), `ve` (the action screen, view only) and
  `vs` (the action set, `v` one of `blacklistActionValues`), each with the owner field `c`, and the static part table gains `(v,s)`. Writes
  (the delete ask and Yes, Add and `vs`, and so the typed reply) declare the tenth right `settingsRightStaffOwner`, the live creator of the
  Staff Group; viewing, paging, the action screen and Cancel need only `settingsRightAdmin`, so an administrator the owner gate admits can read
  the list but every write press is the alert `staff_fwdblock_owner_only` (the command's own text) with nothing written. The reads are the
  variables `settingsFwdBlockRead`, `settingsFwdBlockEntry`, `settingsFwdBlockCount` and `settingsFwdBlockActionRead`, built over the fresh,
  chat-scoped, non-creating `staff.ListForwardBlocksFresh`, `GetForwardBlockFresh`, `CountForwardBlocksFresh` and `GetForwardBlockRulesFresh`,
  never the cached rules the watcher reads; the Read stamps the list's one action on every entry so the engine's `BodyExtra`
  (`settingsBlacklistActionLine`) draws the one action line. An entry's text is `forwardBlockEntryText` (the source's chat ID, then its title),
  sorted by that text, so the numbering follows the ID's text and `/fwdblocklist`'s order (by row ID) can differ. Main reads `n/200` (`CountMax`
  `staff.ForwardBlockMax`). The typed add is one step (`settingsFwdBlockTyped`): the text must be exactly one token (more is
  `settings_fwd_refuse_one`, none `settings_edit_refuse_need_text`), the wait is claimed and `applyForwardBlockAdd` stores it (the function
  `/addfwdblock` stores through, with the wait's Staff Group and the sender), and any other outcome gives the claim back: a lookup Telegram could
  not answer keeps the wait with the door's plain `settings_check_failed`, a Staff Group unset meanwhile ends it with `staff_unset_not_staff`, and
  every other refusal (invalid ref, not found, not a source, already listed, full, save failed) is the shared `forwardBlockAddText` with the wait
  kept and the Cancel button; an added source finishes the wait, sends the list at its page with `settings_fwd_saved` and closes the prompt. The
  delete is the engine's two-tap card over `applyForwardBlockRemoveByID` (one conditional `DELETE ... WHERE id = ? AND staff_chat_id = ?`, so another
  Staff Group's row or a gone one answers `settings_entries_already_removed` alike). The Action screen (`ve`, `renderSettingsFwdBlockAction`,
  `settingsFwdBlockChoiceRow`) reuses `settings_bl_action_intro`, `settings_bl_action_line` and `settings_btn_bl_action` with the page's own hint,
  has the choice rows `[Warn | Mute | Kick]` and `[Ban | Delete only]` with the stored action marked, and, unlike the Blacklist's, is drawn for an
  empty list too because the action is list-wide; `vs` calls `applyForwardBlockAction`. Callback sizes equal the Blacklist page's codes (pager 40, ask
  60, Yes 64 at a 17-digit ID, `ve` 33). `TestSettingsFwdBlockOpens`, `TestSettingsFwdBlockMainShape`, `TestSettingsFwdBlockAdd`,
  `TestSettingsFwdBlockDelete`, `TestSettingsFwdBlockAction`, `TestSettingsAuthorityParityFwdBlock`, `TestSettingsParityFwdBlock`,
  `TestSettingsDriftFwdBlock`, `TestSettingsListFwdBlockCallbackBytes`, `TestSettingsListFwdBlockPageFitsEveryLocale`,
  `TestSettingsFwdBlockReadsCreateNothing` and `TestSettingsFwdBlockPageKeys` hold it (`settings_fwdblock_test.go`,
  `settings_fwdblock_screens_test.go`, toolkit `newSettingsFwdEnv`).
- The Reactions page (`settings_reactions.go`, page `x`, `Order` 73, icon 👍 (🎭 is the Anonymous admins page's), `settings_page_reactions`,
  plan of 2026-11-18, Part 2) is the fifth table of the list engine. It registers through `registerSettingsList`, is `PrivateOnly`
  and declares `settingsRightChangeInfo` for every write (the right `/addreaction` and `/removereaction` ask); viewing, paging and
  Cancel need only `settingsRightAdmin`. Its codes are `xg` (pager), `xx` (delete ask), `xy` (delete Yes), `xa` (Add) and `xc`
  (Cancel, `t` = `r`), and the static part table gains `(x,r)`. It reads through the fresh, chat-scoped, non-creating readers of the
  reactions repository (`ListReactionEntriesFresh`, `GetReactionEntryFresh`, `CountReactionsFresh`), never the cached
  `reactions:<chat>` map the watcher reads. Each line is `N. <code>keyword</code> → emoji`: the engine's entry has an optional
  `Detail`, escaped like the text and drawn after ` → ` (`settingsListDetailSep`). Main reads `n/100` (`reactionsCapMax`). The add
  is one typed message (`settingsReactionsTyped`): exactly two tokens (else `settings_rct_refuse_two`), a keyword of at most 100 code
  points (`settings_rct_refuse_long`, a page-only limit), then the wait is claimed and `applyReactionAdd` stores it without overwrite;
  an emoji outside `supportedReactionEmoji` (`settings_rct_refuse_emoji`, naming a few valid ones), a keyword the chat already has
  (`settings_rct_refuse_exists`, never overwritten) and the cap (`settings_rct_refuse_cap`) give the claim back and keep the wait,
  and a failed read or write keeps it with `common_settings_save_failed`. Add is refused before any wait at the cap (`AddGate`).
  The delete is the engine's two-tap card over `applyReactionRemoveByID` (one conditional `DELETE ... WHERE id = ? AND chat_id = ?`,
  the cache key dropped only when a row went). The reactions writes are `applyReactionAdd` (with `overwrite` true for
  `/addreaction`, which keeps its upsert, false for the page), `applyReactionRemove` and `applyReactionRemoveByID` in `reactions.go`,
  through the `reactionWrites` seam; `TestLegacyReactionRequests` was recorded before that extraction and is never re-recorded. A
  group has at most 100 reactions (`reactionsCapMax`, a soft cap read before the insert; giving an existing keyword a new emoji is
  allowed at the cap): `/addreaction` of a new keyword at the cap answers `reactions_limit_reached` and stores nothing. The
  `reactions` table supports per-rule smart options since Phase 33 (`migrations/20261129120000_add_static_reaction_options.sql`, COMM-01:
  `word_boundary`, `match_caption`, `chance_pct` `1..100` default `100`, `cooldown_secs` `0..86400` default `0`; zero GORM `default:` tags on
  booleans). `xenobot/db/reactions` caches typed `[]Rule` under `reaction_rules:<chat>` (`skipLocal` in `xenobot/db/cache/local.go`),
  normalizes legacy `ChancePct == 0 -> 100` on read and in `importReactions`, and invalidates both `reactions:<chat>` and
  `reaction_rules:<chat>` on every write (including `SetReactionOptionsByID`). In group `8`, `checkReactions` (`reactions.go`) enforces
  `presenceMessageAllowed`, checks text then caption (for `MatchCaption` rules), matches via pure Go Unicode word-boundary rune decoding
  (`matchStaticReactionKeyword` using `unicode.IsLetter`/`unicode.IsDigit`/`r == '_'`, no `regexp`), sorts matches deterministically by
  `(Keyword, ID)`, evaluates `ChancePct` + `xenobot:presence:{<chat>}:static:cd` (10 s) and `:static:r:<id>` Redis cooldowns outside
  `xenobot:cache:`, checks lazy `presenceIsLockedDown`, calls `presenceSetReaction(..., "static")` (honoring `AvailableReactions` and
  24 h `bot_react` for `👎` retraction), and sets `ctx.Data[presenceStaticReactedKey] = true` to suppress group-13 AI reactions.
  `settings_reactions.go` (page `x`) preserves 2-token `"keyword emoji"` input and `TestLegacyReactionRequests` untouched while adding
  `xo` (options rule list), `xr` (rule detail), and `xs` (`wb`/`mc`/`ch`/`cd`, `settingsRightChangeInfo`).
  `TestSettingsReactions*`, `TestSettingsParityReactionAdd` (the page and
  `/addreaction` store the same row, and the page draws what the commands wrote), `TestSettingsAuthorityParityReactions`,
  `TestSettingsListReactionsFits` and `TestReactionCap` hold it.
- The Conversations page (`settings_chat.go`, page `p`, `Order` 89 with key `p`, after Anonymous admins; icon 🗨,
  `settings_page_chat`; Phase 20 plan 20-05) is the one door that turns a group's conversations on (and, since Quick
  261125-0iq, the message log, and where a `/judge` verdict goes by default), and it is both
  `OwnerOnly` and `PrivateOnly`: Main shows it, on its own full-width row before Access, only to the live creator, and only
  in the bot's private chat (a group menu reads `In private` on the owner's line and opens the framework note). Every
  control and action declares `settingsRightOwner` and is refused for a press from a menu in a group
  (`settingsChatGroupRefused`, the invalid-request alert, nothing written), so a forged group press can never write. The
  controls: `e` the toggle (`tg` only, `v` 0 or 1): Off writes at once through `applyChatEnabled` (which also deletes the
  chat's transcript and its set of the feature's message IDs), On writes nothing and draws the shared two-tap card
  (`settings_chat_confirm` and the data notice naming the provider), whose Yes is the page action `py` (`e`; the expiry
  check, then the provider check again, then the write); `m` the provider (`st` only, `v` `a` Anthropic, `g` Google, or `f` Featherless AI,
  through `applyChatProvider`; provider buttons wrap up to 2 per row so the page stays within the 8-row private budget); `w` who may talk (`st` only, `v` `e` everyone or `a` administrators and approved members,
  through `applyChatAudience`). A provider this server cannot run (`chatProviderConfigured`: `ENABLE_CHAT` on and
  `ANTHROPIC_API_KEY`, `GEMINI_API_KEY`, or `FEATHERLESS_API_KEY` + explicit `CHAT_FEATHERLESS_MODEL` set) is refused before any write with the alert `settings_chat_not_set_up` (no
  provider at all) or `settings_chat_provider_missing` and the page is redrawn; a press of the stored value writes nothing.
  The page reads through `chatconv.GetFresh` (a failed read is the cannot-open edit, the unknown mark on Main) and draws
  the switch, the provider, the audience, the data notice of the stored provider and the hint; its button sizes and its
  length in 8 languages are held by `TestSettingsChatCallbackBytes` and `TestSettingsChatPageFitsEveryLocale`. There is no
  command, so the page carries a drift test (`TestSettingsDriftChat`) and its own authority tests
  (`TestSettingsChatAuthority`: a non-owner administrator, a gated one and a group menu are all refused with nothing
  written) in place of a parity test, and it does not join `TestSettingsGateAllDoors`, whose doors all decide alike and
  admit administrators the owner lets in, while this page admits the creator alone. With this page Main has
  `settingsMainOwnerOnlyRows` 2 (Conversations and Access) and, with the Messages page of Phase 21,
  `settingsMainOwnerRows` 14.
  Quick 261125-0iq added the Message log switch (control `l`, `settingsChatControlLog`, `tg` only with `v` exactly 0 or 1 through
  `settingsEditSwitchValue`, right `settingsRightOwner`, so a group menu's press is refused first by `settingsChatGroupRefused` and an
  administrator the owner gate admits gets the owner-only alert). The body gains a status line after the audience line
  (`settings_chat_log_status`, the state word) and, after the conversation data notice, one blank line and `settings_chat_log_notice`
  with the stored provider's name: it says the log is separate from conversations, that while it is on the bot keeps the newest 1000
  messages (text, captions, a tag such as `[photo]`, the sender's first name and Telegram ID, edits), that turning it off deletes the
  log, and that the messages from the replied-to one to now go to the provider with first names, the group's title and language and
  today's date when a member runs `/unrollshort` or `/unrolllong` or an admin `/judge`, never user IDs, account usernames or anything
  from other groups, and that text members type is sent as written. The keyboard gains one full-width toggle row (`settings_btn_chat_log`, `settingsToggleButton`) directly after the
  audience row and before the navigation row, drawn when any provider is configured or the log is stored on (so Off is always
  reachable); every earlier row keeps its order. `settingsChatSetLog` writes Off at once through `applyChatLog` (which deletes the
  stored ring) and On in ONE tap with no card, after a live read of the stored setting: a provider this server cannot run is refused
  with `settingsChatUnavailable` before any write, a log already on redraws without a write. Main's state line is unchanged and
  reports conversations only (a stated limit). `settings_chat_not_set_up` and `settings_chat_provider_missing` now say
  "conversations or the message log". `TestSettingsChatLog` holds it, and `TestSettingsDriftChat`, `TestSettingsChatCallbackBytes` and
  `TestSettingsChatPageFitsEveryLocale` cover the log-on state.
  Task 2 of the same quick task added the Judge destination choice (control `j`, `settingsChatControlJudge`, `st` only, `Validate`
  exactly `g`, `p` or `s` through `settingsChatJudgeCodes`, right `settingsRightOwner`, so a forged value or a `tg` press is an
  invalid request in step 1 with no member lookup, and a group menu's press is refused by `settingsChatGroupRefused` with nothing
  written). The body gains `settings_chat_judge_line` (the stored destination's name, `settingsChatJudgeKey`, a value outside the three
  reading as the group) after the log status line, and the keyboard one always-drawn row of three buttons
  (`settings_btn_chat_judge_group`, `_pm`, `_staff`, `settingsChatJudgeRow`, the stored one marked with `settingsSelectedPrefix`) after
  the log toggle row and before the navigation row, so the page has 6 rows, inside the 8-row private budget; the third label is the
  feature's name and the page names no Staff Group title or ID. `settingsChatSetJudge` (through `settingsChatSetStored`, shared with the
  audience choice) writes nothing for the stored value and otherwise calls `applyChatJudgeTo`. It needs no provider. `TestSettingsChatJudge`
  holds it, with the judge cases of `TestSettingsDriftChat`, `TestSettingsChatCallbackBytes` and `TestSettingsChatPageFitsEveryLocale`
  (all three stored values, at most 8 rows).
- The Timezone page (`settings_timezone.go`, page `z`, `Order` 87 with key `z`, so it sorts right after Language; icon 🕒,
  `settings_page_tz`; plan of 2026-11-18, Part 3) and `/timezone` (`timezone.go`, `helpers.WrapCommand` with `RequireGroup`
  and `RequireUserAdmin`, anonymous-admin re-entry, not `Disableable`) write through one apply function, `applyTimezone`
  (`timezoneWrites` seam): an IANA name in any letter case (stored as the database spells it; an old alias such as
  `Europe/Kiev` resolves), an offset `+3`, `-5`, `+5:30` or `UTC+2` (stored as `UTC+hh:mm`, hours to 14, minutes 00, 15, 30
  or 45), `utc`, or `default` (removes the row); anything else is `timezone_invalid` with nothing written. Any administrator
  may view (`/timezone` alone); changing needs `can_change_info` (the command's `CanUserChangeInfo`, the page's
  `settingsRightChangeInfo`). The page draws the zone, the time there now and whether it is the default, a grid of nine
  presets (control `z`, `st` only, `v` a two-letter preset code or `d` for Use default, never a zone name, so a button stays
  far inside 64 bytes), Use default and Type another (`zo`), the Open in private row in a group menu and Back and Close; Main
  shows the zone's label (`UTC+2`). Type another writes the settings wait (page `z`, part `z`) in a private menu and draws a
  prompt with Cancel (`zk`, `t` = `z`); in a group menu it writes nothing and redraws with `settings_tz_group_note`. The
  typed reply is run by the door's third branch, `settingsTypedPages` (`settings_input.go`): a single-value page registers its
  part, its prompt's Cancel code, its right and its handler, `settingsInputValidPart` accepts the part, the door runs the same
  `authorize` and slash refusal first, and a reply after the wait ended answers `settings_tz_wait_ended_note`. Main grows to
  twenty cells (`... d|t / u|z / o|y`), still twelve rows for the owner. `TestChatClock*`, `TestApplyTimezone`,
  `TestSettingsTimezone*`, `TestSettingsParityTimezone`, `TestSettingsAuthorityParityTimezone` and `TestDefaultTimezone` hold it.
- The Messages page (`settings_messages.go`, page `h`, `Order` 74, icon 📨, `settings_page_msgs`, right after Reactions; Phase 21, plan
  21-06, D-18, D-19) lists a group's custom event messages, the texts the bot posts in the group when someone is warned or punished. It is
  `PrivateOnly` with `PrivateNoteKey` `settings_msg_group_note` (a group menu's Main line reads `In private`, and opening the page draws
  that note with the Open in private row, Back and Close, with no page code and no read) and `Hidden` in a Staff Group
  (`settingsMsgHidden`: a definite Staff Group row read fresh through the page's own seam `settingsMsgStaffLookup`, never the Deletion page's `deletionStaffLookup`, whose reads `TestSettingsDeletionHidden` counts; an unreadable row shows the page), because
  nothing is set at Staff Group level (D-01). It is drawn from one table, `settingsMsgFamilies` (`settingsMsgFamily{Code, Icon, NameKey,
  IntroKey, WaitTextKey, HintKey, NoMedia, ReservedText, Events}`, a variable only so a test can draw more families), whose events are `settingsMsgEvent{Key, Code, Icon, NameKey,
  DescKey, ReservedButtons, Default, Timed, Sample, NoSilent, Appended}` (`Default` the send site's own `eventDefaultReply` builder, `Timed` true for the events whose
  preview fills `{duration}` and `{until}`, `Sample` a `settingsMsgSample{Count, Limit int; Action, ReasonKey string; Rules, Window, Percent int; Trigger string;
  NoReason bool; Secs int}` of the values a preview of an automatic event fills in, zero for a manual event (`Secs`, Phase 26 plan 26-03, D-18,
  is the sample duration of an event a timed mute or ban can raise, 3600 on the warn limit, the flood, the blacklist and the forward
  blocklist: a preview of a custom text fills `{duration}` with `punishDurationLabel` in the group's language and `{until}` that many
  seconds after `punishNow`, while the default input keeps no duration, so every default preview is byte for byte the untimed reply, and
  the default private copy preview of those four events drops the sample end, so it shows no Until line; a lockdown event's `Window` is its sample
  window in seconds, shown by `{window}` as a number, `Percent` its share of new members, `Trigger` the trigger kind whose
  `lockdownTriggerSentence` with the sample numbers is the preview's `{reason}`, and `NoReason` leaves `{reason}` empty, Phase 25), `NoSilent` for an event that cannot be silenced, `Appended` what the send site appends
  after a custom text; a family's `NoMedia` gives its events the text and buttons parts only and its `ReservedText` is copied to its group
  definitions). Four families have events: the manual family (`m`, 🔨, Admin actions),
  `settingsMsgManualEvents`: ban
  `bn` 🚫 (reserved 1, the Unban row, `banDefaultReply`), tban `tb` ⏳ (`tbanDefaultReply`, timed), kick `kk` 👢 (`kickDefaultReply`), mute
  `mu` 🔇 (reserved 1, the Unmute row, `muteDefaultReply`), tmute `tm` 🔕 (`tmuteDefaultReply`, timed), unban `ub` 🔓 (`unbanDefaultReply`),
  unmute `um` 🔊 (`unmuteDefaultReply`); and the Automatic family (`a`, 🤖, `settings_msg_fam_auto` Automatic actions, intro
  `settings_msg_fam_auto_intro`, prompt `settings_msg_wait_text_auto`, hint `settings_msg_hint_auto`; Phase 23 plan 23-03, D-24), drawn after
  it, `settingsMsgAutoEvents`: warn `wn` 🚩 (reserved 1, the Remove warn row, `warnDefaultReply`, sample 1 of 3, action warn), warn limit
  `wl` ⛔ (`warnLimitDefaultReply`, sample 3 of 3, mute, 1 hour), flood `fl` 🌊 (reserved 1, the admin row, `floodDefaultReply`, sample 6 messages of 5,
  mute, reason `eventmsg_reason_flood`, 1 hour), blacklist `bl` 🔤 (`blacklistNoticeDefaultReply`, mute, 1 hour) and forward blocklist `fb` 🚷
  (`blacklistNoticeDefaultReply`, mute, reason `staff_fwdblock_reason`, 1 hour), then (Phase 24 plan 24-04, D-28) the failed captcha `cf` 🧩
  (`captchaFailureDefaultReply`, sample a kick with 2 removed messages, reason `eventmsg_reason_captcha`) and the AI spam notice `ai` 🧠
  (`aispamNoticeDefaultReply`, sample the delete word, reason `eventmsg_reason_aispam`), none timed, each with the name and description keys
  `settings_msg_ev_<event>` and `settings_msg_desc_<event>`, and no new action code, field or right (the family reuses `hl he hs hr hc hv hf
  hq hp ho` with its own `t` and `k` values); and the Member requirements family (`r`, 🛂, `settings_msg_fam_mreq`, the settings page's own
  name, Requirements, because the cell must fit 20 code points; intro `settings_msg_fam_mreq_intro`, prompt `settings_msg_wait_text_mreq`, hint
  `settings_msg_hint_mreq`; Phase 24 plan 24-04, D-28, D-29), drawn after the Automatic one, `settingsMsgReqEvents`: warn `rw` ❗, kick `rk` 👢,
  ban `rb` ⛔ and mute `rm` 🔇 (`EventReqWarn` to `EventReqMute`), each with `memberReqNoticeDefault(action)` as its default and
  `memberReqNoticeAppended(action)` as `Appended` (the requirements line and remedies `memberReqNoticeNote` appends after a custom text, with the
  template key the default would use), the samples warn 1 of 3 and kick and ban with the username rule, mute with the username and photo rules
  (`memberReqRuleBits("un", "ph")`, so its preview shows the photo remedy, D-33); the mute reserves 1 button (its "I fixed it" row) and is
  `NoSilent` (D-20). The family is `NoMedia` (its events have the parts `x b` only, P4) and its `ReservedText` is `memberReqNoticeNoteReserve`
  (600), held back by the editor from the text limit (the prompt reads `Up to 3496`), while its private copy definitions hold back nothing
  and have all three parts, media included (`settingsMsgPMEditDef`: a private copy appends no requirements line, D-35). The fourth is the Lockdown family (`l`, 🚨, `settings_msg_fam_lockdown`, intro `settings_msg_fam_lockdown_intro`, prompt
  `settings_msg_wait_text_lockdown`, hint `settings_msg_hint_lockdown`; Phase 25 plan 25-03, D-28 to D-32), drawn after the Member
  requirements one, `settingsMsgLockdownEvents`: the start by an admin `ld` 🔒 (`EventLockdown`, `lockdownStartDefaultReply`, the sample reason),
  the join surge `lj` 👥 (`EventLockJoinSurge`, `lockdownAutoDefaultReply(models.LockdownTriggerJoinSurge)`, sample 15 joins in 60 s), the flood
  `lf` 💬 (`lockdownAutoDefaultReply(models.LockdownTriggerFlood)`, 30 messages in 30 s with 80 %), the AI burst `la` 🧠
  (`lockdownAutoDefaultReply(models.LockdownTriggerAIBurst)`, 5 verdicts in 120 s), each with its trigger sentence as the preview's `{reason}`,
  and the lift `lu` 🔓 (`EventLockLift`, `lockdownLiftDefaultReply`, `NoReason`). The four starts take `lockdownStartAppended` as `Appended` (the
  technical notes of `lockdownStartNotes`; a preview's sample bot holds both rights, so its Full preview of a custom text shows the approved-muted
  note alone) and the lift `lockdownLiftAppended` (the lift's facts of `lockdownLiftNotes`; a preview's lift has none, so it shows no note). The
  family has all three parts, a Silent switch on every event, no reserved button and no private copy spec on any event (D-04), so its event
  screens have no private copy line or row and every `d=p` form and `hp` naming a lockdown code is refused in step 1
  (`settingsMsgDefByFields` and `settingsMsgPMFields` require a spec). Its `ReservedText` is `lockdownNoteReserve` (400, D-17), so the text
  prompt reads `Up to 3696`, and `Up to 624` while a media item is stored; the private copy definitions every event still registers (reached by no
  press) hold back nothing. The family has no command, so `TestSettingsAuthorityMessagesLockdown` and `TestSettingsDriftMessagesLockdown` stand in
  for a parity test (D-31). An event that is off by default (`eventmsg.OffByDefault`: the AI spam notice, D-21, D-30) draws a Notice switch in place of the
  Silent one: the line `settings_msg_line_notice` with the state word of "not Silent", the toggle `settings_btn_msg_notice`
  (`settingsMsgNoticeRow`: the state icon of the notice, pressing the same `hq` with the Silent target, `v=1` turning the notice off and `v=0`
  on) and the hint `settings_msg_hint_notice` in place of `settings_msg_hint_silent`. A `NoSilent` event's screen has no Silent line, toggle or
  hint, and `settingsMsgSilentFields` refuses its `k` in step 1 (`settingsMsgRunSilent` refuses it again). A family with no events is not drawn anywhere and no renderer branches on a family's or an event's code. Screens: the hub
  (`a=op&p=h`: the intro, then for each family a blank line, its icon and bold name and one `settings_main_state_line` per event with
  its state word, followed by the code-side mark ` · 📩` (`settingsMsgPMSuffix`, an icon and no words) while the event's private copy is on
  (`settingsMsgPMOn`: a spec and `msgs.Resolve(event, eventmsg.DestPM).Silent` false, Phase 22 plan 22-05, D-24), then, while some event
  has a private copy spec (`settingsMsgAnyPM`), the private copies block (Phase 22 plan 22-06, D-24): a blank line, `📩 <b>`
  `settings_msg_pm_title` `</b>`, one line per option of `settingsMsgPMOptions` with its state word (`settings_msg_line_pm_details`,
  `settings_msg_line_pm_log`), a blank line, `settings_msg_hint_pm_options` and `settings_msg_hint_pm_log` (plan 22-07); one cell per family,
  two to a row, then one full-width toggle per option, then Back to Main and Close, rows `[2 2 1 1 2]` with the four families), a family's list (`a=hl&t=<family>`: its intro, the event lines (with the same mark) and
  `settings_msg_list_hint`; one cell per event, two to a row, then Back to the hub and Close, rows
  `[2 2 2 1 2]` for the manual and the Automatic families, `[2 2 2]` for the Member requirements one and `[2 2 1 2]` for the Lockdown one) and an event's screen (`a=he&k=<code>`: the event's icon and bold name, its description, then the editor's part lines
  `settings_edit_line_text`, `_media` and `_buttons` with `settingsEditStateWord`, the no-caption note for a sticker or a video
  note, then `settings_msg_line_silent` with `settingsStateWord`, for an event with a private copy spec (`eventPMSpecFor`) the private copy
  line `settings_msg_line_pm` (`settingsStateWord` of `settingsEditState.PMOn`, Phase 22) and, after a blank line each, the family's hint
  (`settings_msg_hint_manual` or `settings_msg_hint_auto`) and `settings_msg_hint_silent`; the keyboard opens with the editor's part rows (`settingsEditPartRows`: `[Set]` while a part is not set,
  `[Set | Remove]` while it is, text, media and buttons in that order, each button carrying `k`), then the editor's preview rows
  (`settingsEditPreviewRows`: Preview of each part that is set, then Full preview, always last, two to a row), then the full-width
  Silent toggle `settings_btn_msg_silent` with `settingsStateIcon`, then, for an event with a private copy spec, the full-width row
  `settings_btn_msg_pm_open` that opens the private copy's screen (`a=he&k=<code>&d=p`, Phase 22), then Back to the family and Close:
  seven rows with nothing stored (`[1 1 1 1 1 1 2]`) and at most eight, `[2 2 2 2 2 1 1 2]` with every part set, the private content-page
  budget; an event with no private copy spec has no private copy row, `[1 1 1 1 1 2]` and `[2 2 2 2 2 1 2]`; a Member requirements event has two
  part rows and its mute no Silent row, `[1 1 1 1 1 2]` empty and `[2 2 2 1 1 1 2]` full, the mute `[1 1 1 1 2]` and `[2 2 2 1 1 2]`). An
  event's state (`settingsMsgStateOf`, read through `msgs.Resolve` as the send path reads it) is Silent when its Silent switch is on (Off,
  `common_status_off`, for an event that is off by default; a `NoSilent` event ignores a stored Silent as its site does), Custom when it
  has a text, a media or a button, else Default (no row, or a row with nothing left, reads as the send path reads it); Main reads
  `settings_state_default` when every event is Default with its private copy off and `settings_state_msg_n` (`{n} custom`) for the n events
  whose group message is not Default or whose private copy is on, each event counted once, an off-by-default event only while its notice or
  its private copy is on (`settingsMsgCountChanged`, plan 22-05, D-24, D-30; `TestSettingsMessagesPMStates`), the unknown mark when the read failed. Every read is `settingsMsgRead` (= `eventmsg.GetFresh`, never the
  cache), creates nothing and returns its error: a failed read is the cannot-open edit on the hub, a family and an event screen and the
  unknown mark on Main. `hl` and `he` take exactly `t` and `k`, require the private owner field `c` in their `Validate` (so a group
  menu's press is an invalid request in step 1, before any `getChatMember`) and a family with events or a known event, and need
  `settingsRightAdmin`; viewing needs only the live admin check and the owner gate (MSG-08). Each event is one message editor definition
  registered with `registerSettingsEditDef(settingsMsgEditDef(fam, ev))`: kind `settingsEditEvent`, key `settingsMsgWaitPage(ev)` = `h` +
  the event code + `g` (`hbng` for the group's ban message, the wait's `p`), the editor codes and right of `settingsMsgEditCodes`
  (`hs hr hc hv hf`, `EditRight` `settingsRightChangeInfo`, D-22), the parts `settingsMsgPartsOf(fam)` (the family's own text part
  `settingsMsgTextPart(fam)`: the editor's text part with the family's prompt `WaitTextKey` and the removed notice
  `settings_edit_removed_text_default`, then the editor's media and buttons parts, `x m b`), `Fields` `{"k": <code>}`, `ReservedButtons`
  from the table and the hooks `Load` (`settingsMsgLoad(ev)`: the row of `(event, group)`, `TextIsDefault` when there is no text, `Silent`
  from the row), `Draw` (`renderSettingsMsgEvent`), `Remove` (`settingsMsgRemove(ev)`), `Write` (`settingsMsgWrite(ev)`), `Preview`
  (`settingsMsgPreview(ev)`) and `PreviewHeaderKey` `settings_msg_preview_header`; `he` redraws
  through `settingsEditRedraw` of that definition. `settingsMsgDefByFields` resolves a press's `k` to its definition and is false without
  `c`. The editor on an event screen (plan 21-08, MSG-06, D-20 to D-22): the page actions `hs` (Set), `hr` (Remove) and `hc` (Cancel)
  are the editor's own, taken from `settingsEditResolvedActions(settingsMsgEditCodes, []string{"k"}, settingsMsgDefByFields)`
  (`settingsMsgEditActions`, which also takes the previews `hv` and `hf` from the same map), so their fields are exactly `t` (a part
  of the resolved definition) and `k`, a group menu's press (`u` in place of `c`) or an unknown `k` or `t` is an invalid request in step 1
  before any lookup, and each button is 42 bytes at a 14-character chat ID (`a=hs&c=<chat>&k=bn&t=x`). Set and Remove need
  `settingsRightChangeInfo`, Cancel only `settingsRightAdmin`. Set writes the owner's one wait (page `h` + code + `g`, part `x`, `m` or
  `b`) and edits the message into the part's prompt: the text part's is the family's (`settings_msg_wait_text_manual`, which lists the
  Welcome placeholders the event fills for the punished member and the group, the event's `{admin}`, `{reason}`, `{duration}` and `{until}`,
  and says the default's reason line is not added to a custom text, D-11; the Automatic family's `settings_msg_wait_text_auto` lists `{admin}`,
  `{reason}`, `{action}`, `{count}`, `{limit}`, `{duration}` and `{until}`, says `{duration}` and `{until}` are how long and until when a
  timed mute or ban lasts (and `{until}` when a captcha mute ends, Phase 26 plan 26-03) and that the bot adds the Remove warn button itself) with "Up to" 4096, or 1024 while a media is stored; media and
  buttons show the editor's own prompts. Cancel ends that wait as on Welcome. Remove clears its part at once with no card through the part's
  apply function (an empty text, no file and type 0, or no buttons); a row with nothing left and Silent off reads Default and the send path
  sends today's reply. The typed reply runs the editor branch of the typed-reply door (no new door, D-23): `authorize(def.EditRight)` (the
  live `getChatMember`, the owner gate, `can_change_info`, the live `getChat`) on every message, so a demotion or a gate closed between Set
  and the message ends the wait and stores nothing; then the editor's check (the greeting text check: the commands' conversion, 4096 or 1024
  with media, event tokens such as `{reason}` stored as typed and not filled by the dry run, D-21; http or https buttons only; the keyboard
  limits with the reserved Unban or Unmute row counted), the claim and the `Write` hook. The parts' one write paths are `applyEventText(ctx,
  chatID, event, dest, text, by)`, `applyEventMedia(ctx, chatID, event, dest, fileID, mediaType, by)` and `applyEventButtons(ctx, chatID,
  event, dest, buttons, by)` in `event_message_apply.go`, beside `applyEventSilent` and `applyEventPM`: each writes through its seam
  (`eventMsgWrites.Text`, `.Media`, `.Buttons`, defaults `eventmsg.SetText`, `SetMedia`, `SetButtons`, the destination the definition passes,
  `eventmsg.DestGroup` or, since Phase 22, `eventmsg.DestPM`, the presser or typist as `updated_by`), reads the chat's messages back fresh
  (`eventMsgApplyReadBack(ctx, chatID, event, dest, what, writeErr)`, which keeps the row in `eventMsgApplyResult.Row` and the whole fresh
  read in `.Messages`, from which every redraw builds its state with `settingsMsgStateFor`), judges no person's rights and logs the chat
  ID, the event, the destination and the part only, never a text, a file ID or a button. There is no command to compare with, so `TestSettingsAuthorityMessagesEdit` (without `can_change_info` at Set and
  Remove, a demotion between Set and the typed text, the owner gate at the press and at the typed text, a plain member, Cancel and the
  screens with the admin check alone, the live creator) and `TestSettingsDriftMessagesEdit` (a text stored through the repository is drawn
  and counted Custom, a page Remove and a typed save are what the send path's cached `eventMessagesLookup` reads at once, opening every
  screen writes nothing) stand in for a parity test, beside `TestSettingsMessagesSet`, `TestSettingsMessagesRemove` and
  `TestSettingsMessagesTyped` (`settings_messages_edit_test.go`). The previews (plan 21-09, MSG-06, D-20): `hv` (Preview of one part,
  fields exactly `t` and `k`, 42 bytes at a 14-character chat ID) and `hf` (Full preview, fields exactly `k`, 38 bytes) need only
  `settingsRightAdmin`, so an administrator without `can_change_info` can preview. The editor's `settingsEditRunPreview` loads the
  definition fresh, answers a stale Preview of a part that is not set with `settings_edit_nothing_to_preview` and sends nothing (an
  event's text is previewable only while a text is stored; the default text is seen through Full preview), sends the header
  `settings_msg_preview_header` in the presser's language, then the `Preview` hook, and answers as on Welcome (empty in a private menu, a
  403 `settings_edit_preview_need_start`, any other failure `settings_edit_preview_failed`). Full preview is built by
  `composeEventMessage`, the send path's own composer, from the screen's stored parts and `settingsMsgPreviewReply`: the presser is the
  punished member and the admin (`{admin}` their full name, never "an admin"), the reason is `settings_msg_sample_reason` (or the event's own
  fixed reason, `Sample.ReasonKey`: the flood's and the forward blocklist's) and, for
  `/tban` and `/tmute` (`Timed`), the duration is `settingsMsgSampleDuration` (`2 hours`, the untranslated form a timed reply shows) and
  `{until}` `settingsMsgSampleSpan` (2 h) from now in the chat's zone (an automatic event with `Sample.Secs` fills its duration label in the
  group's language and the end that many seconds after `punishNow`, for a custom text only); an automatic event also fills its sample `{count}` and `{limit}` and
  `{action}` (`eventActionWord` of `Sample.Action`), and its default input carries the same count and limit, the mode word and the reason as
  the one stored reason, with no `Rows`, so a preview's default has no keyboard (D-27); the default text is the event's own `Default` builder, all in the
  group's language (`lang.GetGroupLanguage`), and it is sent by `media.SendGreetingMessage` to `query.From.Id` only, with no reply target
  and no topic. The reply carries no options, so no bot action button is composed (the Unban, Unmute and Remove warn buttons and the flood's
  admin row are live callbacks that must never reach a private chat: the one stated difference from the group's message), and an unmute preview has no lockdown note.
  Preview text is the stored text filled the same way (`renderEventText`) with no keyboard; Preview media and Preview buttons are the
  editor's own (`settingsEditPreviewMediaAlone`, `settingsEditPreviewButtonsAlone` with the stored buttons alone). A preview ignores Silent
  (it shows the message the event would post), never posts in the group, writes no row, queues no deletion and makes no wait; a `{rules}`
  token reads the group's rules as the send path does (which creates an empty rules row for a group without one, the join path's own side
  effect). `TestSettingsMessagesPreview` (`settings_messages_preview_test.go`) holds it. The Silent switch (plan 21-07, MSG-07, D-14: on, the bot still acts and
  posts nothing in the group for that event; the default is off) is the page action `hq` (`settingsActMsgSilent`), fields exactly `k` and
  `v`, its `Validate` (`settingsMsgSilentFields`) the private owner field `c`, a known event and `v` exactly `0` or `1`
  (`settingsEditSwitchValue`), so a forged `v`, an unknown `k`, an extra field or a group menu's `u` is an invalid request in step 1 before
  any `getChatMember`. It needs `settingsRightChangeInfo` (D-22), judged on the press's own live member record. The toggle sends the
  absolute target (the opposite of the stored state, `a=hq&c=<chat>&k=<code>&v=<target>`, 42 bytes at a 14-character chat ID), so a
  double tap or a stale screen writes the same value again and shows no notice. `settingsMsgRunSilent` writes only through
  `applyEventSilent(ctx, chatID, event, on, by)` (`event_message_apply.go`), the switch's one write path, which has no command and
  judges no person's rights: it writes through the seam `eventMsgWrites.Silent` (default `eventmsg.SetSilent`, destination
  `eventmsg.DestGroup`, the presser as `updated_by`) and reads the row back with `eventmsg.GetFresh`, returning
  `eventMsgApplyResult{Outcome greetingApplyOutcome; Row *eventmsg.Message; Err error}`. The screen is redrawn from the read-back
  (`settingsMsgStateFromMessage`), reloaded when the read-back is missing, and a failed write (`greetingSaveFailed`) redraws the stored
  state with the warn notice `common_settings_save_failed`. The repository drops `event_messages:<chat>`, which is in `skipLocal`, so the
  very next command of that event on every replica posts nothing. `TestSettingsMessagesOpens`,
  `TestSettingsMessagesMainState`, `TestSettingsMessagesGroupMenu`, `TestSettingsMessagesStaffGroup` and `TestSettingsMessagesSilent`
  (`settings_messages_silent_test.go`: the press, the hub's Silent line, the stale press, the forged presses and a failed write) hold it,
  and, because the switch has no command, `TestSettingsDriftMessagesSilent` (a value stored through the repository is drawn on every
  screen, a page press is what the send path's cached `eventMessagesLookup` reads at once with no cache reset, opening every screen
  writes nothing) and `TestSettingsAuthorityMessagesSilent` (with and without `can_change_info`, a demotion between two presses, a plain
  member, an administrator the owner gate refuses and the live creator) stand in for a parity test (D-23). The other tests are in
  `settings_messages_test.go`, on the toolkit `settings_messages_env_test.go` (`newSettingsMsgEnv`, `settingsMsgCleanup`, `settingsMsgSeed`,
  `settingsMsgOpenPrivate`, `settingsMsgPrivateMenu`). The page's limits are measured (plan 21-10, D-23; Phase 22 plan
  22-04 for the private copy): at a 14-character chat ID the hub's family cell and the family list's Back are 37 bytes, an event cell 38, the
  private copy row 42, Set, Remove and Cancel 42 (46 with `d=p`), Preview 42 (46 with `d=p`) and Silent 42, the private copy switch 42, the
  hub's option toggle `ho` 41, Full preview 38 (42 with `d=p`), Back to Main and Close 33, Main's cell 37 private and 33 group, with no field outside `a c u p t k d v`, and `d` only `p`, only on the private copy row and on the editor buttons of the private copy's screens, prompts and
  refusals, every one of which carries it (`TestSettingsMessagesCallbackBytes`, plan 22-08); every
  screen fits 3800 UTF-16 units in 8 languages with a 64-rune title, cells 20 code points, in the rows hub `[2 2 1 1 2]`, family list
  `[2 2 2 1 2]` (manual and Automatic), `[2 2 2]` (Member requirements) and `[2 2 1 2]` (Lockdown), event screen `[1 1 1 1 1 1 2]` empty and `[2 2 2 2 2 1 1 2]` full (`[1 1 1 1 1 2]` and
  `[2 2 2 2 2 1 2]` for an event with no private copy spec, whose screen carries no `d`: since Phase 25 the test requires a spec, and the one
  `d` button, on every event of the manual, Automatic and Member requirements families and forbids both on every lockdown event,
  `settingsMsgFamilyPM`), private copy screen `[1 1 1 1 1 2]` empty and
  `[2 2 2 2 2 1 2]` full, group note `[1 2]` (`[2]` without a bot username)
  (`TestSettingsMessagesPageFitsEveryLocale`, over `settingsMsgScreens` in `settings_messages_screens_test.go`, which also draws the hub with
  every private copy on, the event screen whose private copy line reads On and the private copy screen with its switch on); every forged press
  of the ten codes, the `d=p` forms of `he hs hr hc hv hf` included (an unknown option, `v=2`, `d=x` and `d=g` among them), is refused in step
  1, no draw (a private copy screen and its Full preview included) creates a row, an options row or a cache key, a draw costs the pipeline's
  calls and one read, and no log line
  carries content (`TestSettingsMessagesForged`, `TestSettingsMessagesReadsCreateNothing`, `TestSettingsMessagesCost`,
  `TestSettingsMessagesLogsCarryIDsOnly`, `settings_messages_safety_test.go`). A refused preview's 403 logs nothing (the presser never
  started the bot); any other refused preview logs the user and chat with Telegram's error only.
  The private copy on the page (Phase 22, plan 22-04, PMSG-01, D-22, D-23, D-25, D-26): every event also registers a second editor
  definition, `settingsMsgPMEditDef(fam, ev)`: key `settingsMsgPMWaitPage(ev)` = `h` + the event code + `p` (`hbnp` for the ban's private copy,
  the wait's `p`, which the typed-reply door finds through `settingsEditPageByKey` exactly as `hbng`), kind `settingsEditEvent`, `TitleKey`
  `settings_msg_pm_title` (so the prompt says it is for the private copy), icon 📩, the family's three parts, the five editor codes and
  `settingsRightChangeInfo` of `settingsMsgEditCodes`, `Fields` `{"k": <code>, "d": "p"}` (so Set, Remove and the Cancel of the prompt and of a
  refusal carry `d=p`), no reserved buttons (a private copy never carries the bot's Unban or Unmute row) and the hooks `Load`
  (`settingsMsgLoad(ev, eventmsg.DestPM)`), `Draw` (`renderSettingsMsgPM`), `Remove` and `Write` (`settingsMsgRemove(ev, dest)`,
  `settingsMsgWrite(ev, dest)` with the pm destination), `Preview` (`settingsMsgPMPreview(ev)`, plan 22-05, below) and `PreviewHeaderKey`
  `settings_msg_preview_header_pm`. The definition is registered for every
  event, whatever the spec table says (another file's `init` fills it, and init order is not relied on); it is reached only through
  `settingsMsgDefByFields` (the owner field `c`, a known `k`, no `d` the group definition, `d=p` the private copy only for an event with a spec,
  `settingsMsgPMDefOf`, any other `d` false) and the event screen's row, which is drawn only for an event with a spec. `he` allows `k` and `d`,
  and the editor actions come from `settingsEditResolvedActions(settingsMsgEditCodes, []string{"k", "d"}, settingsMsgDefByFields)`, so Set,
  Cancel, Remove and the typed reply of a private copy are the page's existing `hs`, `hc`, `hr` and the typed-reply door's editor branch, with
  nothing added to `settings_input_door.go` or `settings_edit_actions.go`. The private copy's screen (`a=he&k=<code>&d=p`): the event's icon and
  bold name, `settings_msg_pm_intro`, a blank line, the part lines (the text reads Default while no text is stored: the default private text is
  then sent), the no-caption note, `settings_msg_line_pm` (On while the pm row's Silent is false) and, after a blank line each, the family's hint
  and `settings_msg_hint_pm`; the keyboard is the part rows, the editor's preview rows (`settingsEditPreviewRows`, plan 22-05: Preview of each
  part that is set, then Full preview, each carrying `k` and `d=p`), the full-width switch `settings_btn_msg_pm` (`settingsStateIcon`, the absolute
  target `a=hp&k=<code>&v=<opposite>`), then Back to the event screen (`a=he&k=<code>`, no `d`) and Close: `[1 1 1 1 1 2]` with nothing stored and
  `[2 2 2 2 2 1 2]` with every part set. The previews of the private copy (plan 22-05, D-27, PMSG-06) are the page's `hv` and `hf` with `d=p`,
  needing only `settingsRightAdmin`: the editor sends the header `settings_msg_preview_header_pm` in the presser's language, then
  `settingsMsgPMPreview(ev)` builds the content with `composeEventPM`, the send path's own composer, from `settingsMsgPreviewReply` (the presser
  as the member and the admin, the sample reason and, for a timed event, the sample duration and end) in the group's language
  (`settingsMsgGroupTranslator`, by chat ID) and the screen's stored parts, with no lockdown note: Full preview is that composition sent by
  `media.SendGreetingMessage` (with no stored text, the event's default private text), Preview text the composed text alone with no keyboard,
  Preview media and Preview buttons the editor's own. Everything goes to `query.From.Id` only, never through `offerEventPM`, whatever the switch
  says; it writes nothing, schedules nothing and carries the stored buttons and the `{rules}` button only, never the group's Unban or Unmute
  row (`TestSettingsMessagesPMPreview`, `settings_messages_pm_preview_test.go`: a custom copy with a photo and a button and the switch off, the
  part previews, a timed copy, the rows, a 403 on the content, the Spanish default with the header in English, nothing sent to any other chat,
  no row, queue entry or wait). The state comes from
  `settingsMsgStateFor(msgs, ev, dest)`, which reads `msgs.Resolve(event, dest)` as the send path does (no pm row is a copy that is off, D-08) and,
  for the group message of an event with a spec, sets `settingsEditState.PMOn`; every redraw after a write builds it from the apply result's
  `Messages`, so the event screen's private copy line survives a Silent press and a Remove. The switch is the page action `hp`
  (`settingsActMsgPM`), fields exactly `k` and `v`, its `Validate` (`settingsMsgPMFields`) the private owner field, an event with a spec and `v`
  exactly `0` or `1`, right `settingsRightChangeInfo`; `settingsMsgRunPM` writes only through `applyEventPM(ctx, chatID, event, on, by)`
  (`event_message_apply.go`, the switch's one write path, no command, judges no rights: `eventMsgWrites.Silent` of `eventmsg.DestPM` with
  `!on`), redraws from the read-back (`settingsMsgRedrawApplied`, shared with `hq`), reloads when the read-back is missing and redraws the stored
  state with `common_settings_save_failed` after a failed write. Storing a part never turns a private copy on (a new pm row is written with its
  switch off, D-08); every write drops `event_messages:<chat>`, which is in `skipLocal`, so the send path reads the change at the very next
  command on every replica. A group menu's `hp` or `he&d=p` is an invalid request in step 1 (no `c`). `TestSettingsMessagesPMScreen` (the event screen's
  line and row, the private copy screen, no `d` on a Phase 21 button, a forged or unknown `d` and an event without a spec refused before any
  lookup), `TestSettingsMessagesPMSwitch` (the press, Back, a second press, a stale press, a failed write, what the send path's cached read
  sees) and `TestSettingsMessagesPMTyped` (the typed text, photo and buttons stored on the pm row with the copy still off, the prompt titled
  `settings_msg_pm_title` with a Cancel carrying `d=p`, the editor's refusals, Remove of each part leaving the group row alone) hold it
  (`settings_messages_pm_test.go`, toolkit `settingsMsgStoredPM` and `settingsMsgOpenPM` in `settings_messages_env_test.go`); because nothing
  of it has a command, `TestSettingsDriftMessagesPM` (a pm text and switch written through the repository are drawn by both screens, a Silent
  press keeps the private copy's line, and a text and the switch set on the page are what `/ban` sends in private after the group reply) and
  `TestSettingsAuthorityMessagesPM` (without `can_change_info` both screens open but Set, Remove and `hp` are the `settings_no_change_info`
  alert with nothing written, a wait whose sender is demoted before the typed message stores nothing, the owner gate, the live creator, a group
  menu's presses refused in step 1) stand in for a parity test.
  The group's private copy options on the hub (Phase 22, plan 22-06, PMSG-04, D-24, D-25): the block is drawn from one table,
  `settingsMsgPMOptions` (`settingsMsgPMOption{Code, LineKey, LabelKey, Value, Apply}`: the `t` value of the toggle, the line's and the
  toggle's keys, both taking `{state}`, how it reads from `eventmsg.Options` and its one write path; `settingsMsgPMOptionByCode` finds a row),
  so a later option is one more row and no renderer change. Its rows are the Details button, `t` = `d`, read from `Options.PMDetails`, and
  the log line (plan 22-07, PMSG-07), `t` = `l`, read from `Options.PMLog`. Each option is a full-width toggle (`settings_btn_msg_pm_details`,
  `settings_btn_msg_pm_log`, `settingsStateIcon`), the page action `ho`
  (`settingsActMsgPMOption`), fields exactly `t` and `v`, its `Validate` (`settingsMsgPMOptionFields`) the private owner field `c`, a known
  option code and `v` exactly `0` or `1` (`settingsEditSwitchValue`), so a group menu's press (`u` in place of `c`), `t=x`, `v=2` or a missing
  field is an invalid request in step 1 before any `getChatMember`; right `settingsRightChangeInfo`. The toggle sends the absolute target (the
  opposite of the stored value, `a=ho&c=<chat>&t=<code>&v=<target>`, 41 bytes at a 14-character chat ID). `settingsMsgRunPMOption` writes through the
  option's `Apply` with the presser as `updated_by` (no same-value shortcut: a stale hub's press stores the same value again) and redraws the
  hub with no notice from the messages the write read back, reloads the hub when the read-back failed and redraws a fresh read with
  `common_settings_save_failed` after a failed write. The Details option's one write path is `applyEventPMDetails(ctx, chatID, on, by)`
  and the log option's `applyEventPMLog(ctx, chatID, on, by)` (`event_message_apply.go`, no command, judge no rights):
  `eventMsgWrites.PMDetails` or `eventMsgWrites.PMLog` (defaults `eventmsg.SetPMDetails`, `eventmsg.SetPMLog`), then
  `eventMsgOptionsReadBack`, returning `eventMsgOptionsResult{Outcome greetingApplyOutcome; Messages *eventmsg.Messages; Err error}` (the
  chat's messages read back fresh, whose `Options` hold the stored options); each logs the chat ID and the option only. The repository drops
  `event_messages:<chat>`, which is in `skipLocal`, so the send path reads the new option at the very next command on every replica.
  The three tests run every case for both option rows from one table (`settingsMsgOptionCases`): `TestSettingsMessagesPMOptions` (the
  block, the toggle and its bytes, a press that writes its own option and no other and a second press with what the send path's cached
  `eventMessagesLookup` reads at once, a failed write, the `[2 2 1 1 2]` rows), `TestSettingsDriftMessagesPMOptions` (an option stored through
  the repository is drawn by the hub; with the option off a blocked copy of `/ban` does nothing for it, and after the hub's drawn toggle is
  pressed the next `/ban`'s blocked copy adds the Details button or posts the `#PM_COPY` line) and `TestSettingsAuthorityMessagesPMOptions` (an administrator without
  `can_change_info` sees the hub and the toggle but the press is the `settings_no_change_info` alert with nothing written, an administrator the
  owner gate refuses, forged fields and a group menu's `ho` refused in step 1 with no member lookup) stand in for a parity test
  (`settings_messages_pm_options_test.go`; the drift test's member refuses the private send with a 403 through `messagesE2EClient.refuse`).
- The message editor's pages (`settings_edit.go`, pages `w` Welcome, `g` Goodbye and `r` Rules, orders 50, 60 and 70, each
  registered from that file's `init` through `registerSettingsPage` so `settings_pages.go` is never edited) show which
  parts of a message are set, one line per part from one parts table (`settingsEditPageDef.Parts`): Welcome and Goodbye
  have parts `x` text, `m` media and `b` buttons, and Rules has the same three (`x m b`; its parts table is
  `settingsEditRulesTextPart`, `settingsEditMediaPart`, `settingsEditButtonsPart`), so a later part is a table row and not new renderer
  code. A line is a state word and never the stored content: text is Default or Set with its visible length
  (`formatting.VisibleLength`), media Not set or its kind word (a GIF saved from Phase 12 on is stored as `db.ANIMATION` (9) and reads GIF; a GIF saved earlier stays a document and reads File or GIF),
  buttons Not set or Set with the total; the stored text, a button name and a link are never echoed, and a sticker or a
  video note adds `settings_edit_note_no_caption`. `renderSettingsEditor` is pure and built in row blocks (part rows,
  switches, Open in private, navigation), so a later plan adds a block without touching the others. The switches are a
  two-column grid built from the page's switch table (`settingsEditSwitch`: control, label, body line, hint, right,
  value and apply), filled left to right with an odd last cell alone on its row (`settingsEditSwitchGrid`). Each button
  is the state icon alone and the name (`settings_btn_edit_switch_*`, `settingsStateIcon`: a cell must fit 20 code
  points in every language), and each state word is a body line, one per drawn switch between the part lines and the
  hints (`settings_edit_line_*`, `settingsStateWord`); a drawn switch's own hint paragraph follows the page hint, in grid
  order. Welcome has controls `e` the on/off switch (`settingsRightAdmin`, as `/welcome on|off`), `d` Delete last
  (`settingsRightChangeInfo`, as `/cleanwelcome` and `/cleangoodbye`) and `o` Greet once (`settingsRightAdmin`,
  `applyWelcomeOnce`, hint `settings_edit_hint_once`) and `u` Media under text between them (below). Goodbye has `e`, `d`
  and `u`, Rules `u` alone (below), and Greet once is never offered on Goodbye or Rules. Greet
  once has no command, so
  it carries a drift test and an authority test instead of a parity test (`TestSettingsDriftOnce`,
  `TestSettingsAuthorityOnce`); `/resetwelcome`, `/resetgoodbye` and the Remove buttons leave it as it is, and the page
  never reads `greeted_members`. Known Delete-last race (plan 12-15 not shipped): two welcomes or goodbyes close together on
  two replicas can leave one old message undeleted (research Pitfall 22). Media under text (`u`, `settings_btn_edit_switch_below`, line `settings_edit_line_below`)
  needs the page's `EditRight` (`settingsRightChangeInfo`, UI-SPEC assumption A2), calls `applyWelcomeMediaBelow` or
  `applyGoodbyeMediaBelow`, and on Rules it needs `settingsRightAdminBotAdmin` (the page's `EditRight`, so the bot must be an
  administrator, notice `chat_status_bot_not_admin`) and calls `applyRulesMediaBelow` (`rules.SetRulesMediaBelow`); it is drawn, with its body line, only while `settingsEditMediaBelowEligible` holds: media is
  stored and `media.CaptionAboveEligible` (the sender's own predicate: a photo, a video or an animation) says its kind can
  carry the caption above it, so a document (a GIF saved before Phase 12), audio, voice, sticker, video note or no media
  closes the grid up. A press of the switch loads the page fresh first (`settingsEditStaleSwitch`, a cell with a `Drawn`
  function): when the cell is no longer drawn it writes nothing and redraws with `settings_edit_below_unavailable` (UI-SPEC
  assumption A5). A stored on is kept when the media changes to an ineligible kind or is removed, is neither drawn nor sent
  then, and comes back with an eligible one; Remove and the resets leave it (assumption A3). A press makes no length check,
  because the switch changes no length. Each press sends the absolute target `v` ("0" or "1", anything else is an
  invalid request: `settingsEditSwitchValue`), calls `applyWelcomeEnabled`, `applyGoodbyeEnabled`, `applyCleanWelcome`,
  `applyCleanGoodbye`, `applyWelcomeOnce` or `applyRulesMediaBelow`, and redraws from the row the function read back, with no notice; a failed
  write redraws the freshly loaded page with `common_settings_save_failed` and the old state. A menu opened in the group has an Open in private URL row (the
  existing `/start settings_<chat id>` deep link, left out and logged when the bot has no username) above the navigation
  row, a private menu has none; a private page has at most 8 rows and a group-menu page at most 9, and every page ends
  with Back and Close. Main lists the pages after Antiflood (the grid after plan 19-09 `s|l / c|f / n|k / b|i / w|g / r|e / m|d / t|u / o|y`, then Access for the owner, so eleven rows in a private and in a group menu for the owner and ten for an administrator; `n` is the Warnings page, `k` the Locks page, `m` the Member requirements page, `d` the Deletion page, `t` the Switches page, `u` the Language page, `o` the Log channel page, `y` the Anonymous admins page, `b` the Blacklist page, `i` the Filters page and `e` the Notes page, 18 cells in all) with
  `common_status_on` or `common_status_off` for Welcome and Goodbye and `settings_state_set` or `settings_state_not_set`
  for Rules. The Deletion line reads `Off` or `{n} on`, and `n` counts the three member rules too (at most 20 rules).
  Each part has its row right after the body (`settingsEditPartRows`): `[Set]` while the part is not set and
  `[Set | Remove]` while it is (a Welcome or Goodbye text counts as set only while it differs from the default), in the
  order of the state lines, and a group menu draws them too. The actions are Welcome `ws` `wr` `wc` (Set, Remove,
  Cancel), Goodbye `gs` `gr` `gc` and Rules `rs` `rr` `rc`, each with the one field `t` (a part code of that page),
  checked by `Validate` (`settingsEditValidatePart`) before any I/O, so a missing, unknown or extra field is an invalid
  request with no `getChatMember`. Set and Remove need the right of the matching commands (`EditRight`): Welcome and
  Goodbye `settingsRightChangeInfo`, Rules `settingsRightAdminBotAdmin`; Cancel needs only `settingsRightAdmin`. Set
  writes the wait (`settingsInputSet`, the press's own group, page, part, message ID and a fresh nonce, ten minutes) only
  from a private menu and edits the message into the waiting prompt (`renderSettingsEditPrompt`: the part's prompt body,
  the limit after "Up to" from `settingsEditPromptMax`: 1024 while the group has stored media (Rules too), 3800 on Rules without media, 4096 otherwise, the
  end time in UTC, one Cancel button and no Back or Close); a wait it replaced for another group, page or part adds
  `settings_edit_replaced_note`, the same part only refreshes the ten minutes. With no Redis, or when the write fails, Set
  answers the alert `settings_edit_unavailable` and edits nothing, while Remove and the switches still work. In a menu
  opened in the group, Set, Remove and Cancel write nothing and await nothing: the page is redrawn with the notice
  `settings_edit_group_note` and its Open in private row, so no group menu ever creates a wait (D-01). Cancel
  (`settingsInputCancel`) compares group, page and part with the wait, and the ID of the message the button was pressed on
  with the wait's prompt (field `m`, no new callback field: the script gets `query.Message`'s own ID) or with a refusal
  reply noted on the wait, before deleting anything, so the Cancel of an older prompt of the same group, page and part
  (two private menus open) never ends the newer wait: a deleted wait edits the
  message into the page with the cancelled notice, a prompt whose wait was replaced, used or is being saved answers
  `settings_edit_prompt_stale` and leaves the live wait alone, one after the ten minutes answers
  `settings_edit_wait_expired`, and each of those edits the message into the page. A Cancel that meets a Redis error other
  than "no Redis" (a timeout, a dropped connection: the script may never have run, so the wait can still be live) answers
  the alert `settings_edit_unavailable` and edits nothing, so the prompt and its Cancel button stay; with no Redis no wait
  can exist and the page is drawn. Remove is one tap with no card, through
  the commands' apply functions (`applyGreetingRemoveText`, `applyGreetingRemoveMedia`, `applyGreetingRemoveButtons`,
  `applyRulesText("")`, `applyRulesMedia`, `applyRulesButtons`), so the three Remove presses of a Welcome or Goodbye page
  together store what `/resetwelcome` or `/resetgoodbye` store. On Rules, Remove clears just its part (text through
  `applyRulesText` with an empty text, media through `applyRulesMedia` with no file and type 0, buttons through
  `applyRulesButtons` with none) and `/clearrules` clears all three through `applyRulesClear` (`rules.ClearRules`), so the
  three Remove presses store exactly what `/clearrules` stores and none of them touches Media under text, private rules or
  the rules button (assumption A3). The Rules page and its Main line read the whole row through
  `rules.LoadRulesSettingsContext` (the `settingsEditRulesRead` seam, which creates nothing), and Main reads Set when the text,
  the media or the buttons exist (`RulesSettings.HasContent`, assumption A1). A Remove redraws from the read-back with a notice that says
  what was removed (the long text cannot be undone in the menu), a stale Remove of an empty part redraws with
  `settings_edit_nothing_to_remove` and writes nothing, and a failed write redraws the freshly loaded page with
  `common_settings_save_failed`.

## Permissions

- `xenobot/utils/chat_status` predicates return bools and never reply; use `PermissionResponder` to message.
  The `CanUser*` right predicates (`hasUserPermission`) grant a right only to the creator or to an administrator holding the
  flag; a restricted member's merged `can_change_info`, `can_pin_messages` and `can_invite_users` never count (UTL-01).
  `helpers.CheckFunc` replies and is valid only inside `WrapCommand`.
- `IsUserAdmin` returns false for channel and non-positive IDs. Never pass a chat ID as a user ID.
- `*ForUpdate` predicates are memoised per update. Watchers only, never after a state change in the same update.
- PM connections: a command that ran `IsUserConnected` passes the connected chat to every later admin predicate
  (`RequireUserAdmin(b, ctx, chat, ...)`, never the nil form), because `RequireUserAdmin` and the other `chat_status`
  predicates resolve a nil chat from `ctx.Update`, not from `ctx.EffectiveChat`, so in the bot's private chat the nil
  form asks about the private chat and refuses a real admin (`/lock`, `/unlock`, `/setwarnmode`, `/setwarnlimit`,
  `/welcome on|off`, `/notes`, `/get <note> noformat`). A test of this uses a real user ID listed as an administrator of
  the connected group, never 777000 or 1087968824, which `tgAdminList` makes an admin of every chat
  (`TestConnectedAdminCommandsInPrivateChat`).
- `/lockdown` and `/unlockdown` authority is `requireLockdownAuthority`, a live `getChatMember` of the sender (creator,
  or administrator with `can_restrict_members`), never the admin cache, the Telegram service IDs or a chat's AnonAdmin
  setting; a failed lookup refuses. Lockdowns need a supergroup, and `/lockdown` is refused, with nothing recorded,
  unless the bot is an administrator with `can_restrict_members` and the group's permissions are readable.
  `/lockdownstatus` uses the same live check without needing `can_restrict_members` (any creator or administrator).
  An anonymous admin always gets `chat_status.PromptAnonAdminProof`, whatever the chat's AnonAdmin setting
  (`checkAnonAdmin`'s shortcut is not used); after the proof the tapper is the sender, is checked live like anyone
  else, and is the one recorded as having locked or lifted. `lockdown`, `unlockdown` and `lockdownstatus` are
  registered with `RegisterAnonymousAdminHandler` for that re-entry. Their own `requireLockdownGroup` and
  `lockdownRefuse` read `c.Chat` and reply through `c.Msg`; they predate the re-entry fix described under Handlers and
  stay.
- `/autolockdown` (`autolockdownApply`) shows or changes the automatic lockdown triggers. Its authority is the same live
  `getChatMember` check, chosen by whether arguments follow (`requireAutoLockdownAuthority`): with none, any live creator
  or administrator may view; with any, only the creator or an administrator with `can_restrict_members` may change, and
  a refusal, a bad argument, a basic group or a failed save writes nothing. The grammar is exactly `joins|flood|ai` then
  `on`, `off` or a whole number 3..500 (a number sets the threshold and turns the trigger on; `on` and `off` keep it).
  `ai` is checked and saved like the other two (`raiddetection.SetAIThreshold` / `SetAIEnabled`), so it has no
  refusal text of its own. The status lists the AI line after the flood line and adds
  `lockdown_auto_ai_unavailable` ("AI checks are not set up") when `raidAIConfigured()` is false, that is when
  neither the text checks (`ENABLE_AISPAM` with `TYPESAFE_API_KEY`) nor the image checks (`ENABLE_AISPAM` with
  `ANTHROPIC_API_KEY`) are available; a server with one of the two shows no notice. `ENABLE_AISPAM=false` is the global AI
  kill switch for the whole raid AI path (it also turns the AI spam-name rule of the member requirements off: the rule is
  then inert): `raidAITextConfigured` and `raidAIImageConfigured` both require it, the
  watcher enqueues nothing, and a job already queued is dropped by `raidAIProcessJob` / `raidAIProcessImage` without
  a `getFile` or any provider call. The `/lockdown` help says what the AI trigger sends to
  TypeSafe and to Anthropic Claude (`lockdown_help_msg`, all 8 locales, D-15), and its length is held by
  `TestLockdownHelpFitsOneMessage`.
  Anonymous admins always get the proof first and re-enter through `RegisterAnonymousAdminHandler`; the cached command's
  arguments then pick view or change for the tapper. The command is not `Disableable`. `/autoantiraid` is its alias for
  the join threshold (see the retired raid mode under Subsystem traps) with exactly the same checks and anonymous-admin
  re-entry, so neither is ever decided by the cached admin list.

- `/judge` (`judgeDesc`, `chat_brief.go`) is for administrators only, judged by `requireLockdownAuthority(false)`: a live
  `getChatMember` of the sender (creator or administrator), never the cached admin list, the Telegram service IDs or the chat's
  AnonAdmin setting, a failed lookup refusing (`lockdown_check_failed`) and a non-admin answered `chat_status_user_admin_cmd_error`, all
  before any provider call. An anonymous admin always gets the proof prompt first; after the tap `anonPipelineHandler` re-runs the same
  live check for the tapper, so an administrator the cache still lists but whose live record is a plain member is refused there too
  (`TestChatJudge`, `TestChatJudgeAnonymousAdmin`). The check runs on the first pass (from the descriptor) and again for the tapper
  after the proof, never later: the window from the check to the delivery (the queue wait and one provider call, bounded by
  `chatJobTimeout`) is accepted. The private recipient of `/judge pm` is the update's sender (the tapper after a proof) and the Staff
  Group of `/judge staff` is the group's link read fresh from the database at the handler and again before the send; neither ever
  comes from the command text or callback data. `/unrollshort` and `/unrolllong` need no admin and judge no person's rights (their
  gate is the server's provider configuration and the owner's Message log switch). No score of a verdict is ever read by any automated action.
- "I fixed it" (`mreq|v1`, `memberReqFixedCallback`) is for the held member only, with no admin override: the presser must be
  the member `u` of the button, an admin who presses it is refused, and admins lift a mute with `/unmute`. It lifts only a
  mute the requirements placed, proved by the live marker (`isMemberReqMute`), never an admin's, a staff, the captcha's,
  antiflood's or a warn-limit mute (MREQ-07), and only with permissions from `resolveUnmutePermissionsWithLockdown`. An
  approved member is freed at the tap (step 4b above) once the marker proves the mute is the requirements', so the remedy
  "ask an admin to approve you" is true for a mute: an admin approves the member and the member taps "I fixed it" (an
  approval does not lift the mute by itself). A member held for a spam-like name (the AI rule) gets out by changing their name
  (the button judges the new string, one provider call at most) or by an admin's approval (freed at the tap by step 4b); an
  admin who thinks the verdict is wrong approves the member, because the button for unchanged names reads the same cached
  verdict every time (D-23).
- `/captchamode turnstile` keeps `captchaAdminGate` (a per-group admin check, first and unchanged) and then refuses,
  writing nothing, in this order (`captchaWebModeRefusal`): no web captcha runtime (the four settings are not all set,
  or the bot has no username, `captcha_web_refuse_not_configured`), no Redis `PING` within 250 ms (a fresh probe, not the
  5 s memo of `captchaWebAvailable`, `captcha_web_refuse_no_redis`), or the bot not the creator or an administrator with
  `can_restrict_members` by a live `chat_status.FetchBotMember` (never the admin cache; an unknown answer refuses,
  `captcha_web_refuse_no_rights`). Math and text are unchanged and need none of these checks. The refusal texts name no
  setting, variable, secret or URL.
- The settings owner gate (`settings_gate.go`): `settingsGate` is the one decision every settings door calls after its own
  live `getChatMember` of the person, today in-group `/settings` with its anonymous re-entry (`requireSettingsAccess`),
  the `/start settings_<chat id>` deep link (`settingsStartDeepLink`, on the member record of its own check and before its
  `getChat`), every button press (step 4b), the pick of the private list (the same step 4b) and the typed reply of the
  message editor (`settingsInput`, on the member record of its own live check); the other doors call it as
  they arrive, and `TestSettingsGateAllDoors`
  proves that every door decides the same over the four worlds (owner with the switch off, switch on, no owner, owner
  state unknown), each later door adding a column to it. The order is fixed: a live creator is in with no
  read; any status other than administrator is undecided; for an administrator the switch is read fresh
  (`menuaccess.AdminsAllowedFresh`, a missing row is off, an error is undecided) and true is in, never consulting the
  memo below, so a flip to on is seen at the very next press; with the switch off the owner state decides. The owner-state
  read (`settingsOwnerState`) is one `getChatAdministrators` call bounded to 3 s (`settingsOwnerLookupTimeout`), shared per
  chat by a singleflight, and an answer that arrives after the deadline is discarded. It is evaluated per presser: a
  creator entry that is not a deleted account means an owner exists and keeps the administrator out; no creator entry, or
  only deleted accounts, means no owner and lets the administrator in (D-15); an error, a timeout, an empty list, a list
  without the presser's own administrator entry and a creator entry that is the presser are unknown and refuse. Only
  "an owner exists" is remembered, per chat on this replica, for less than 30 s (`settingsOwnerMemoTTL`; a memo exactly that
  old is expired), because it can only keep an administrator out; nothing else is memoised. `settingsCreatorGone`
  (planner assumption A1) is `isDeletedAccount` of the first name plus no last name and no username, the one test for a
  gone creator. Accepted limitation: it decides from the display name alone, because Telegram gives no second signal,
  so a creator with a username or a last name is always a live owner, but a live owner whose first name is exactly
  "Deleted Account" with neither looks gone, and with the switch off every administrator is then let in. The failure
  direction is that administrators are allowed in, never that the owner is locked out (a live creator is in before the
  owner state is read), and the owner fixes it by adding a username or a last name. The owner's live check A1 in
  `.planning/milestones/v1.1-phases/10-pm-settings-hub-and-owner-gate/10-SPIKE.md` confirms what the API returns for a deleted owner. Unknown always
  refuses with `settings_check_failed`, never with the owner-only text, and no refusal names the Staff Group, a group
  title, a chat ID or the switch. `isTelegramClientError` (a Telegram 4xx other than 429, also wrapped) is the one
  client-error classifier of the settings doors. The in-group setting commands (`/captchamode`, `/setflood`,
  `/autolockdown` and the rest) are not gated and keep their own checks (MENU-13); the authority-parity tests carry the
  documented carve-out (`TestSettingsAuthorityParityOwnerGate`): for a non-owner administrator with the switch off the
  menu is stricter than the commands, and where the menu allows a control the command allows it too.
- Each settings menu control declares one `settingsRight`, and the menu refuses what the matching command refuses.
  `settingsRightAdmin` needs only the live admin check every press already makes (`/captchamode`, `/captchatime`,
  `/captchaaction`, the editor's Welcome and Goodbye switches and Greet once). `settingsRightAdminBotAdmin` also needs `chat_status.IsBotAdmin` and refuses with the notice
  `chat_status_bot_not_admin` (`/captcha`). `settingsRightAdminFloodBot` also needs `chat_status.IsUserAdmin(b, chat, b.Id)`
  and refuses with the notice `connections_is_user_connected_bot_not_admin` (`/setflood`, `/setfloodmode`, `/delflood`; also the
  Warnings page's controls, its timed preset press `nt` and its expiry preset press `nx`, as `/setwarnlimit` and `/setwarnmode`,
  while the duration screen's `nd` and the expiry screen's `ne` need only `settingsRightAdmin`; and the Antiflood page's timed preset press `ft`, as `/setfloodmode`, while its `fd` needs
  only `settingsRightAdmin`).
  `settingsRightRestrict` needs the creator or an administrator with `can_restrict_members` from the same member record
  (`staffIssuerSkipReason`) and refuses with the alert `settings_no_restrict` (lockdown lift and triggers). The user check
  is live, so it is stricter than the commands' cached one; the bot check uses the commands' own predicate, never a live
  `FetchBotMember`. A notice refusal answers empty and redraws the page with the warning line; an alert refusal edits
  nothing. A control the presser lacks the right for is still drawn and its press refused.
  `settingsRightOwner` needs the creator from the press's own member record (no extra call) and refuses with the alert
  `settings_access_owner_only`; only the Access page's control and action declare it. On the Member requirements page
  (`m`) opening the page and a rule screen needs `settingsRightAdmin`, and every punishment choice (any `v`, so the card is
  not even drawn without the right), the card's Yes and both switches need `settingsRightRestrict`; this holds for the photo
  (`ph`), channel (`ch`) and AI (`ai`) rules too, the rights are judged on a fresh member record on every press, and the
  channel rule's live link check and the AI rule's configuration check (`settingsMreqAIGate`) come after the right, so a
  presser demoted before a Yes is refused with `settings_no_restrict`, no link is looked up and the configuration check
  never runs.
  `settingsRightChangeInfo` needs the creator or an administrator with `can_change_info` from the same member record (no
  extra call) and refuses with the alert `settings_no_change_info` (the editor's Delete last, as `/cleanwelcome` and
  `/cleangoodbye` refuse through `CanUserChangeInfo`); it also gates every choice of the Deletion page (`/cleanservice` asks for it too), the three Member messages rows (`mc`, `me`, `ms`, Off included) and the Self-destruct card's Yes (`dy`), each judged on the press's fresh member record, so a Yes after the presser lost the right is refused with nothing written, while opening the section, a list and a row screen needs only the admin check every press makes (`TestSettingsAuthorityDeletionMember`; the owner gate's carve-out applies: a non-owner administrator with the switch off is refused at step 4b). It also gates the Messages page's Silent switch (`hq`, Phase 21 plan 21-07), judged on the press's own live member record with nothing written on a refusal, while opening the hub, a family and an event screen needs only `settingsRightAdmin`; Set (`hs`) and Remove (`hr`) of an event message's text, media and buttons (Phase 21 plan 21-08) need it too, the event definitions' `EditRight`, judged on every press and, through the typed-reply door's `authorize`, on every typed message, so a demotion between Set and the message ends the wait and stores nothing; the prompt's Cancel (`hc`), Preview (`hv`) and Full preview (`hf`, Phase 21 plan 21-09) need only `settingsRightAdmin`, so an administrator without `can_change_info` can open, view and preview every event message (`TestMessagesEndToEnd`'s `rights` subtest). The same holds for an event's private copy (Phase 22 plan 22-04): its screen (`he` with `d=p`) needs only `settingsRightAdmin`, while its Set (`hs`), Remove (`hr`) and switch (`hp`) need `settingsRightChangeInfo`, judged on every press and, through the typed-reply door's `authorize`, on every typed message. The hub's private copy option toggles (`ho`, Phase 22 plans 22-06 and 22-07, the Details button and the log line) need `settingsRightChangeInfo` too, judged on the press's own live member record with nothing written on a refusal, while the hub that draws it needs only `settingsRightAdmin` (`TestSettingsAuthorityMessagesPMOptions`, and through the dispatcher `TestPMCopiesEndToEnd`'s `rights` subtest). `settingsRightRefusalFor` is the one pure judgement of a right's
  member-record part, shared by a button press and a typed reply, so the two can never judge a right differently.
  Two composite rights (Phase 18, the only framework edit of that phase, appended after `settingsRightChangeInfo` so the zero value
  stays `settingsRightAdmin`, which made eight rights at the end of Phase 18; Phase 19 adds a ninth, below) judge the bot part first, as the commands they mirror do, then the member part:
  `settingsRightChangeInfoBotAdmin` (`/autoapprove`: `IsUserConnected` with its bot check runs before `CanUserChangeInfo`) refuses a bot
  that `chat_status.IsUserAdmin` does not find an administrator with the notice `connections_is_user_connected_bot_not_admin`, then
  answers what `settingsRightChangeInfo` answers (the alert `settings_no_change_info`); `settingsRightOwnerBotAdmin` (`/anonadmin`:
  `RequireBotAdmin` runs before `RequireUserOwner`) refuses a bot that `chat_status.IsBotAdmin` does not find an administrator with the
  notice `chat_status_bot_not_admin`, then anyone but the live creator of the press's own member record with the alert
  `chat_status_owner_button_error`, the key the command's permission responder picks for a button (a press is a callback; the
  Access page's `settingsRightOwner` keeps `settings_access_owner_only`). The bot parts use the commands' own cached predicates, never a
  live bot lookup (`settingsRightBotFirst`, below), and the six older rights keep their order exactly. No editor part declares the
  new rights, so the typed-reply door is unchanged (`settingsRightRefusalFor` answers their member parts for it all the same;
  `TestSettingsRights` "mirrors /autoapprove" and "mirrors /anonadmin", `TestSettingsRightRefusalForParity`).
  The ninth right (Phase 19, plan 19-02, M42), `settingsRightRestrictBotRestrict`, is appended after `settingsRightOwnerBotAdmin` and is
  the right of every blacklist write (`/addblacklist`, `/rmblacklist`, `/blacklistaction`; nine rights in all). It judges in the commands'
  order: the bot an administrator by `chat_status.IsUserAdmin` (notice `connections_is_user_connected_bot_not_admin`, the commands'
  `IsUserConnected`) and by `chat_status.IsBotAdmin` (notice `chat_status_bot_not_admin`, which the commands leave silent and the menu
  must say), then the member's creator-or-`can_restrict_members` from the press's own record (the alert `settings_no_restrict`, the
  member part of `settingsRightRestrict`: `settingsRightRefusalFor` answers it for a typed reply too), then the bot's own restrict right
  by `chat_status.CanBotRestrict` (notice `chat_status_bot_restrict_error` for a press, `chat_status_bot_restrict_group_error` for a
  typed reply, as the command's permission responder picks by update kind, U-9). The bot parts are two shared functions, no longer a
  press-only helper: `settingsRightBotFirst(b, group, right)` (the bot-first checks of the two Phase 18 composites and of the ninth
  right) and `settingsRightBotAfter(b, group, right, typed)` (`/captcha`'s `IsBotAdmin`, `/setflood`'s `IsUserAdmin` of the bot, moved
  unchanged, and the ninth right's `CanBotRestrict`), and `settingsRightRefusal` runs bot first, member part, bot after, so every older
  right answers the same keys in the same order. Both read the commands' cached predicates and a false can be a stale cache, so the
  typed-reply door of plan 19-04 classifies such a false with one live `getChatMember` before it refuses. The Blacklist page (plan 19-03)
  declares the ninth right for every write and the door uses it typed (plan 19-04); its timed preset `bz` (plan 26-05) declares it
  too, judged on the press's live member record, while the duration screen `bd` writes nothing and needs only `settingsRightAdmin`. The other two list pages declare rights that already
  existed: Filters `settingsRightChangeInfo` (`/filter` and `/stop` ask for `can_change_info` and no bot check) and Notes
  `settingsRightChangeInfoBotAdmin` (`/save` and `/clear` ask for the bot as an administrator, then `can_change_info`); on all three pages
  viewing, paging and Cancel need only `settingsRightAdmin`. `TestSettingsRights` "mirrors /addblacklist",
  `TestSettingsRightRefusalForParity` and `TestSettingsRightBotHalves` hold it.
  The tenth right (quick task 261113-tjj), `settingsRightStaffOwner`, is appended after `settingsRightRestrictBotRestrict` (ten rights in all) and
  is the right of the Blocked sources page's writes: the live creator of the Staff Group from the press's own member record (and, for the typed
  reply, `settingsRightRefusalFor` on the door's live record), with no bot half, so `settingsRightBotFirst` and `settingsRightBotAfter` are
  unchanged. Anyone else is the alert `staff_fwdblock_owner_only`, the key of the commands' own refusal, which is why `settingsRightOwner`'s
  `settings_access_owner_only` (about the Access switch) was not reused. The rule behind it: the forward blocklist changes what the bot does to
  members in every linked group, an administrator of the Staff Group is not known to be an administrator of each linked group, and no one may
  act in a group where they are not an admin; the Staff Group's creator is the one person the code proves is the creator of every linked group,
  because a link is deleted when its maker stops being the live creator of either side. So writes are the creator's, by command
  (`requireStaffGroupCreator`, a live `getChatMember` list) and by menu alike, and every other live administrator of the Staff Group who passes the
  owner gate can view and page. `TestSettingsRights`-style tables hold the member part (`TestSettingsRightRefusalForParity`: creator allowed,
  administrator, member, restricted, left and kicked refused) and `TestSettingsAuthorityParityFwdBlock` the doors.
  The Switches page declares three rights: Reports `settingsRightAdminFloodBot` (`/reports`), the AI spam filter `settingsRightAdmin`
  (`/aispam`, no bot check) and Auto-approve `settingsRightChangeInfoBotAdmin` (`/autoapprove`), each judged on every press
  (`TestSettingsAuthorityParitySwitches`).
  The Anonymous admins page's toggle (control `m`) is the one control that declares `settingsRightOwnerBotAdmin`, as `/anonadmin`
  changes the mode only for the live creator and only behind `RequireBotAdmin`; opening the page needs `settingsRightAdmin`
  alone, which is looser than the command's status view (that view needs the bot as an administrator, the page opens without
  it), accepted because viewing writes nothing (`TestSettingsAuthorityParityAnonAdmin`).

## Data

- Repositories live in `xenobot/db/<domain>/`. Read via `cache.GetFromCacheOrLoad` with `cache.CacheKey` keys.
  **Every write must `cache.DeleteCache` the keys it affects.**
- `GetFromCacheOrLoad` has an in-process layer (`CACHE_LOCAL_TTL`, default 10 s) in front of Redis. `DeleteCache`
  evicts it on this replica only; list freshness-critical keys in `skipLocal` (`xenobot/db/cache/local.go`). Tests that
  write rows directly must call `cache.ResetLocalForTest()` or `DeleteCache` before reading through the cache.
  `fed_admins:<fed>` (the federation admin list that gates `/fban`) is in `skipLocal` (DB-10). A write never decides
  "already stored, nothing to write" from a cached read, which can be stale on another replica: it reads fresh, or writes the
  same value again (DB-01). A cache loader never turns a database error into a cached default: the notes settings loader
  returns the error and its caller reads an unreadable private-notes switch as private (DB-05).
- Two packages are named `cache`; the loader and generation guards are in `xenobot/db/cache`, not `xenobot/utils/cache`.
- Accepted limit (review item I9, owner decision): the generation guard is per process. A load on replica A that read
  the database before replica B's write and `DeleteCache` can still `SET` the old value into Redis after B's `DEL`,
  and every replica then serves it until the key's TTL ends or the next write drops it. A Redis-side generation with a
  Lua compare-and-set was not added: the write goes through gocache's marshaler and store (a memory store in tests), so
  it would bypass that layer, duplicate its encoding and add a round trip to every load and every delete. Keys whose
  staleness matters are read fresh (`*Fresh`, never cached) or kept short; a new cached setting that must change at once
  on every replica needs that too, not only `skipLocal`.
- Operational Redis keys (`xenobot:anonAdmin:*`, `xenobot:staff:*`, `xenobot:lockdown:*`, `xenobot:raid:*`, `xenobot:memberreq:*`, `xenobot:fed:*`, `xenobot:aispam:*`) sit outside the
  `xenobot:cache:` prefix; `CLEAR_CACHE_ON_STARTUP` does not clear them. `xenobot:antiraid:*` is retired: nothing reads or
  writes it, and `sweepRetiredAntiRaidKeys` removes what the old raid mode left, once per process at startup.
- `xenobot:settings:sweep:lock` (new family `xenobot:settings:*`, also outside the `xenobot:cache:` prefix, so
  `CLEAR_CACHE_ON_STARTUP` keeps it) is the admin index sweep's per-cycle lock (`admin_index_sweeper.go`): `SET NX` with a
  per-process owner (`adminIndexSweepOwner`, a UUID) and a TTL of the interval minus one minute, so one replica runs each
  hourly cycle. Without Redis, or on a Redis error, a cycle runs unguarded and stays correct, because every roster write is
  a replace of the whole roster or a clear. Only a cycle cut off by a cancel gives it back, by compare-and-delete.
- The message editor's wait for a typed reply (`settings_input.go`, all outside the `xenobot:cache:` prefix in the
  `xenobot:settings:*` family, so `CLEAR_CACHE_ON_STARTUP` keeps them, and holding IDs and codes only, never message text or
  a file ID, except the one bounded user-text field `w` below). `xenobot:settings:input:<user>` is one hash per user with `c` (group chat ID), `p` (page key, which may also be the key of a registered message editor definition such as an event message's `hbng`), `t` (part), `m`
  (prompt message ID), `n` (16 hex nonce from `crypto/rand`), `x` (expiry, unix ms), `r<message id>` for each refusal reply that carries a Cancel button (at most 40 fields in
  all, no text), while a claim is held `k`, and, on the second part of a two-step list add only (Filters `(i,y)`, Notes `(e,c)`), `w`
  (the step-1 keyword or name: valid UTF-8, not blank, at most 100 code points, never logged, never in callback data, deleted with the
  hash by every end) and `q` (the step-1 message's ID; a step-2 hash without a valid `w` and a positive `q` is no wait, and the two
  are ignored on a step-1 part); its own
  10-minute `PEXPIRE` is the wait's expiry, with no timer, no process map and no shutdown drain.
  `xenobot:settings:inputdone:<user>` is the marker `c|p|t`, 15 minutes, written by every Set; every deliberate end (finish,
  the Cancel button, `/cancel`, an ended access) deletes both keys in one script, so a marker with no wait means only
  "the wait expired". `xenobot:settings:inputalbum:<user>:<media_group_id>` is the album memory, `SET NX EX 30`, for a media
  group ID of 1 to 20 digits (anything else is not an album and writes nothing). Atomicity is nine Lua scripts in
  `settings_input.go`: Set (writes both keys and returns the replaced wait's fields; it deletes the hash first, so the
  refusal fields below never survive a new Set), note-refusal (adds the field `r<message id>` for a refusal reply, only for the
  holder of the nonce and at most 40 fields in all), claim (only the holder of the
  current nonce, once; a wait with less than `settingsInputClaimMinTTL` (60 s) left is extended to it, its `x` with it, and
  the marker is rewritten to outlive it by the usual 5 minutes, so the write after a claim can still finish or release it), finish and release (only the claim holder; finish and release run on `context.WithoutCancel` with
  their own bound, so a cancelled update never strands a claim; release removes only `k`, so the wait keeps its remaining
  TTL), and the Cancel button's and `/cancel`'s scripts (a held claim answers busy and deletes nothing; the button also
  compares `c`, `p`, `t` and the pressed message's ID with `m` or a noted refusal `r<id>`, so a stale prompt never ends a
  newer wait, not even one for the same group, page and part), advance (`settingsInputAdvance`, Phase 19, M41: only the holder of the nonce, for
  the same group and page, with no claim held, moves the wait from step 1 to step 2: it sets `t`, `w`, `q`, a new nonce and a fresh ten
  minutes, drops every `r<id>` field and rewrites the marker) and set-prompt (`settingsInputSetPrompt`: records `m` for the holder of the
  nonce, so the Cancel button on the step-2 prompt ends the wait); both are proved at the store level and their production
  caller is `listStepOne`, the two-step engine of plan 19-06 (provisional owner confirmation A19-6: the keyword lives in the wait hash for at most the
  wait's ten minutes). Reads are one pipeline of `HGETALL` and `GET`; a hash
  that does not parse is no wait. Without Redis every store function returns `errSettingsInputUnavailable`, so Set
  answers `settings_edit_unavailable` and nothing else needs Redis.
- `xenobot:staff:act:<token>` is the staff action card hash. It lives 5 minutes plus 1 minute grace while pending and
  1 hour once terminal, and moves state only through the Lua compare-and-set in `staff_action_card.go`.
  It expires through a timer on the creating replica plus a lazy check on any tap, and Confirm aborts when the
  signature of the sorted linked group IDs (`links_sig`) changed since the card was shown. The same hash also holds
  undo confirm cards (`action=undo`, `undo_of`, `undo_kind`) whose issuer is the presser of Undo. One undo per action
  is the conditional update of `staff_actions.undo_started_at` (`ClaimUndo`), not the card, which expires. The claim is
  given back by `ReleaseUndo` (one conditional update scoped to that claim's `undo_by` and `undo_started_at`, which also
  clears the groups' undo columns) when no group of the run reached its Telegram write (`staffGroupResult.Reached`, set
  once `executeStaffUndoCall` returned, whatever it returned except a `staffStateChangedError` from the check right before the
  write, which sent nothing, and for every group `sweepPending` swept after a panic,
  which may have reached its write before it was lost), and kept once any group did.
- `xenobot:staff:lock:target:<id>` is the per-target fan-out lock: `SET NX` with the card token as value and a 30-minute
  TTL, taken at Confirm, renewed every 10 minutes (`staffTargetLockRenewEvery`) by the run's coordinator through a
  compare-and-set on that token while the fan-out runs (a vanished key is re-taken, another card's lock is never
  touched), and released by compare-and-delete with that token when the run ends or the Confirm aborts. An undo's
  Confirm takes the same lock, so an undo and a staff action on one person never run at once; the loser is answered
  "target busy" and its card stays pending.
- `xenobot:staff:pace:next` and `xenobot:staff:pace:block` are the fleet-wide Telegram pacing for staff fan-outs: a slot
  reservation plus a shared `retry_after` block. The block keeps Telegram's full `retry_after`; a call whose slot is
  more than `MaxWait` (60 s) away fails at once as rate limited, with no Telegram request and without taking the slot.
  Every staff fan-out Telegram call goes through `staffPaced`, and per-replica limiters must not be used for shared
  budgets.
- `xenobot:lockdown:recent:<chat>` is the best-effort 10-minute join tracker (`lockdown_recent.go`): a sorted set scored by
  join time in unix milliseconds, written by both group `-7` join handlers (`lockdownOnJoinMember`,
  `lockdownOnJoinMessage`) for every supergroup join before they read the lockdown, whether or not one is active. Join
  requests and the bot's own join are not tracked. A member is compact JSON (`i` id, `n` name, `u` username, `b` bot,
  `l` invite link; the chat_member path carries the link, the service message does not; `x` true when an admin performed
  the join, LKR-07), so the two deliveries of one join are merged by user ID at read time (`readLockdownRecentJoins`,
  behind the `lockdownRecentLookup` seam: earliest time wins, a non-empty link, name or username fills in, and an `x` on
  either delivery wins). `x` is `lockdownRecentAdminAdded`: the join was performed by the anonymous admin, or by a live
  creator or administrator who is neither the member, the bot nor a bot account (a bot account an admin added included,
  as `raidJoinCounts` does not count it). It reads only the performer status the raid counter's one live lookup already
  read (`raidMemberJoinPerformer`, `raidMessageJoinsPerformer`, shared with the counter and the guard, so the handlers now
  make that lookup before the tracker write and add no Telegram call); with every raid trigger off, no Redis or a failed
  lookup there is no status and `x` stays false. An entry an earlier build wrote has no `x` and reads not admin-added.
  One pipelined round trip under 250 ms
  (`lockdownRecentTimeout`) adds, trims to 10 minutes, keeps the newest 500 (`lockdownRecentCap`) and sets a 700 s TTL.
  It is empty without Redis and is never a ban decision. The joins of the 10 minutes before the lock are saved with the
  lockdown's alert (`chat_lockdown_burst`); a flood lockdown also saves its flooders there (`xenobot:raid:{<chat>}:flooders`
  below). The raid join counter does not use it.
- `xenobot:raid:{<chat>}:joined` is the join counter of automatic raid detection (`raid_counters.go`): a sorted set whose
  member is the user ID and whose score is that account's latest join in unix milliseconds, so the `chat_member` update
  and the service message of one join are one member and a re-join refreshes the account. One Lua script
  (`raidJoinScript`, the chat ID is a hash tag) adds the joins, trims what is older than 24 h, keeps the newest 5000
  (`raidJoinedCap`), sets a 25 h TTL and returns how many different accounts joined in the last 60 s. It is best effort
  and Redis only: without Redis automatic detection is inert on that replica (one info log per process) and `/lockdown`
  still works. `xenobot:raid:{<chat>}:fire` is a `SET NX EX 60` latch that only sheds load while a trigger starts a
  lockdown; exactly one lockdown is still `uk_chat_lockdowns_active` plus `lockdown.Start`, and one alert still
  `lockdown.BeginAlert`, however many triggers and replicas fire at once. After the latch `raidFire` reads the chat's
  active lockdown fresh and stays silent, with no Telegram call, while one exists, and for 10 minutes (`raidLiftQuiet`)
  after `lockdown.RecentlyLiftedFresh` finds a lift of the chat started (`lift_started_at` in PostgreSQL, so a Redis
  flush does not end it, and real time); an unreadable answer shortens the latch to 10 s. The latch then lasts 60 s
  after a started, already-active or unknown-lock outcome, 10 s (`raidRetryLatch`) after a failed bot-rights check,
  unreadable permissions or failed state write, and 10 minutes (`raidCantLockLatch`) when the group is not a
  supergroup, the bot cannot restrict members or Telegram refused the lock. Do not reuse
  `xenobot:lockdown:recent:<chat>` for counting: its JSON members count one join twice.
- `xenobot:raid:{<chat>}:fi`, `:fn` and `:fa` are the message flood counter of automatic raid detection
  (`raid_flood.go`): three sorted sets scored in unix ms, the window's item keys (`m:<message id>`, or `g:<media group
  id>` so an album is one item), the item keys sent by new members and those members' user IDs. One Lua script
  (`raidFloodScript`) adds the item, trims all three to 30 s, caps the first two at 2000 (`raidFloodCap`), sets
  `PEXPIRE` 2 minutes on each and returns their sizes; a member is new when `:joined` scores them within 24 h
  (`ZSCORE`). It is Redis only, like the join counter.
- `xenobot:raid:{<chat>}:av` and `:aa` are the AI spam verdict counter of automatic raid detection (`raid_ai_count.go`):
  two sorted sets scored in unix ms, the verdict items (`m:<message id>`, or `g:<media group id>` so an album is one
  item) and the accounts behind them (user ID, scored by that account's latest newly counted verdict). One Lua script
  (`raidAIVerdictScript`) adds the item with `ZADD NX`, so a second report of one message or album is a no-op, and
  writes the account only when its item was newly added, so a duplicate can never refresh an account whose items aged
  out. It trims both sets to the fixed 120 s window (`raidAIWindow`), caps each at 1000 (`raidAICap`, a variable only
  for tests, never set below 500 except to prove the cap), sets `PEXPIRE` 5 minutes and returns the two sizes. It is
  Redis only, like the other raid counters: without Redis the trigger is inert on that replica. Message text is never
  stored.
- `xenobot:raid:{<chat>}:ar:<user>` is the repeat test of the raid AI candidate watcher (`raid_ai.go`): a list of hashes of
  a new member's recent texts, each the first 8 bytes of the SHA-256 of the normalised text (lower-cased, whitespace
  collapsed) as 16 hex characters, only for a text of at least 10 runes (`raidAIRepeatMinRunes`), newest 5
  (`raidAIRepeatHistory`), 1 h TTL (`raidAIRepeatTTL`). One Lua script (`raidAICandidateScript`) answers whether the
  sender is new (`:joined` scores them within 24 h) and whether the hash is one of their last few, and records the
  hash for a new member only, so an established member leaves no key. Raw message text is never stored, here or by
  the raid path anywhere else. It is Redis only, like the other raid counters.
- The image checks' cost guards (`raid_ai_image.go`, D-20) keep five Redis key families, all outside the cache prefix.
  `xenobot:raid:{<chat>}:ag:<media_group_id>` is the album gate, `SET NX EX 120` (`raidAIAlbumGateTTL`): the first photo of
  an album is judged and the others are dropped, except that a first photo refused for a reason of that moment before any
  provider call (a paused breaker, a budget refusal, a Redis error, the fire latch) gives the gate back with `DEL`
  (`raidAIAlbumRelease`), so the next photo of the album can still be judged; a photo that reached the provider keeps it.
  `xenobot:raid:{<chat>}:ab:<yyyymmddhh>` and `xenobot:raid:aibudget:<yyyymmddhh>`
  are the hourly budgets, 150 provider calls per group (`raidAIChatHourlyBudget`) and 500 in all
  (`raidAIGlobalHourlyBudget`), counted by `INCR` plus a 2 h expiry (`raidAIBudgetTTL`) in one transaction, the UTC hour
  from `raidNow`. In front of both sits the per-account budget `xenobot:raid:{<chat>}:abu:<user>:<yyyymmddhh>`, 20 calls
  per account per group per hour (`raidAIUserHourlyBudget`), counted the same way and reserved first: an account that
  is over it is `Capped` and spends neither shared unit, so one fresh account posting distinct photos can neither empty
  its group's 150 nor the fleet's 500 (WR-01). A cached verdict is answered before any budget and spends none. `xenobot:raid:aiv:<file_unique_id>` is the verdict cache: the probability as a decimal string, `SET EX
  3600` (`raidAIVerdictCacheTTL`), written only after a verdict (never for a failure or a block). The budget is reserved
  before the download, so a failed call still spends its unit; a group over its own budget never spends the fleet's. The
  two budgets are package variables only so a test can make them small. A Redis error on any of these keys is no verdict:
  the image is not sent, never an unbounded call. The all-groups key has no `{chat}` hash tag, so it is only ever used in
  single-key commands, never in a multi-key script.
- The raid-only text checks' hourly budgets (`raid_ai_text_budget.go`, LKR-08) are the text twin of the image budgets, with
  keys of their own so neither starves the other: `xenobot:raid:{<chat>}:tbu:<user>:<yyyymmddhh>` (10 TypeSafe calls per
  account per group, `raidAITextUserHourlyBudget`), `xenobot:raid:{<chat>}:tb:<yyyymmddhh>` (200 per group,
  `raidAITextChatHourlyBudget`) and `xenobot:raid:aitextbudget:<yyyymmddhh>` (1000 in all, `raidAITextGlobalHourlyBudget`,
  no hash tag, single-key commands only). `raidAIReserveTextBudget` takes one unit of each in that order through the
  stateless `raidAIBudgetTake` (shared with the image path through `raidAIReserveUnits`), after the `/aispam` breaker
  check and before the TypeSafe call, so a paused chat spends nothing, an account over its own budget spends neither shared
  unit and a group over its own never spends the fleet's. A refusal is `RaidAIStats.Capped`, a Redis error or no client
  `Shed`, both no verdict; the unit is reserved before the call, so a failed call still spends it. The three numbers are
  package variables only so a test can make them small. Only the raid-only path (`raidAIProcessText`) is budgeted: a text
  `/aispam` judges never reaches it and has no raid budget.
- `xenobot:raid:{<chat>}:flooders` is the flood alert's snapshot (`raid_flood.go`, D-17). When a flood trigger fires,
  `raidFire` calls `raidSnapshotFlooders` after the latch, the active check and the quiet period and before
  `startLockdownRow`: one Lua script (`raidFloodersScript`) replaces the key with the newest accounts of `:fa` (at most
  `raidFloodersMax` = 500) whose `:joined` score is within 24 h, scored by that join time, with a 15-minute TTL
  (`raidFloodersTTL`). A failed snapshot is logged at debug and the lockdown still starts. `lockdownBurstSnapshot` reads
  it for a lockdown whose `trigger_kind` is `flood` only (`raidFloodersLookup`, a test seam; no Redis or no snapshot adds
  nothing) and `lockdownMergeFlooders` merges it with the 10-minute tracker's joins by user ID (the tracker's name,
  username, link and bot flag win; the earliest time wins), names the rest from the users table with one
  `user.FindUsersByIDs` query (a failed read leaves them unnamed but still saved) and skips the bot. They are saved as
  `pre` burst rows by `lockdown.BeginAlert`'s winner, so a flooder who joined hours before the lock is on the alert's
  sample and in "Ban N recent joiners" (through the unchanged Phase 5 ban run and its exclusions), and a Redis flush
  after the alert changes nothing. A flood alert's counts line is `lockdown_alert_counts_flood`
  (`lockdownRenderSample` takes the trigger kind); the join-surge and manual alerts keep `lockdown_alert_counts`.
- `xenobot:raid:{<chat>}:aispammers` is the AI burst alert's snapshot (`raid_ai_count.go`), the twin of `:flooders`. When an
  AI trigger fires, `raidFire` calls `raidSnapshotAISpammers` at the same point (after the latch, the active check and
  the quiet period, before `startLockdownRow`): one Lua script (`raidAISpammersScript`) replaces the key with the newest
  accounts of `:aa` (at most `raidFloodersMax` = 500) whose `:joined` score is within 24 h, scored by that join time,
  with a 15-minute TTL (`raidFloodersTTL`). The AI burst snapshot lists recent joiners only (WR-04): an established member
  whose `/aispam` delete verdict counted (D-19) still counts toward the threshold and the 3-account floor, but is never
  saved, so the alert's sample and "Ban N recent joiners" can never offer one. A failed snapshot is logged at debug and the lockdown still starts. `lockdownBurstSnapshot` reads
  it for a lockdown whose `trigger_kind` is `ai_burst` only (`raidAISpammersLookup`, a test seam; no Redis or no snapshot
  adds nothing) and `lockdownMergeAISpammers` merges it with the 10-minute tracker's joins through
  `lockdownMergeSnapshot`, the one merge that `lockdownMergeFlooders` shares (by user ID, the tracker's name, username,
  link and bot flag win, the earliest time wins, the rest are named with one `user.FindUsersByIDs` query, the bot is
  skipped). They are saved as `pre` burst rows by `lockdown.BeginAlert`'s winner, so the alert's sample and "Ban N recent
  joiners" include them with the unchanged Phase 5 exclusions. An AI alert's counts line is `lockdown_alert_counts_ai`,
  which does not say the listed accounts joined.
- Automatic lockdowns are announced in `raid_trigger.go`, every post through `lockdownPaced` under `raidPostTimeout`
  (30 s per send), and a failed post is only logged: it never changes the lockdown or its absence. The lock itself is
  synchronous, but the notice and the cannot-lock warning are sent from a goroutine (`raidPostAsync`: counted in
  `raidPosts`, starting with `defer error_handling.RecoverFromPanic`), so the join guard records the joiner who tipped the
  threshold and the message pipeline reaches aispam, antiflood and the rest without waiting on a pacer slot. They are
  best effort and drained at shutdown by `StopRaidPosts` (below, under shutdown). Tests wait for them with
  `raidPosts.wait()`; the fake's read helpers (`sentTo`, `sentChats`, `callsFor`) do it themselves. The call of `raidFire` that
  got `lockdownStartStarted` posts one public notice in the locked group (`raidPostNotice`, the group's language: the
  trigger and its numbers, `lockdown_note_approved_muted`, and the no-delete and no-invite notes `/lockdown` adds),
  and no other outcome does. Since Phase 25 (plan 25-04, EVT-07) that notice is the trigger's event message (`lockjoin`,
  `lockflood` or `lockai`) through `postLockdownAutoEvent` in `event_message_lockdown.go`, the one call `raidPostNotice` makes:
  a group's stored message with `{count}`, `{window}`, the flood's `{percent}` and the trigger sentence as `{reason}`, followed
  after one line break by the technical notes, or with nothing stored the default through `raidSend`, today's request byte for
  byte; Silent posts nothing and the lockdown stands. A custom send is one `lockdownPaced` unit whose wait derives from its own
  `raidPostTimeout` context, and its request goes through `media.SendGreetingMessage`, which takes no context, so once in flight
  `postLockdownAutoEvent`'s custom request is bounded only by the bot's HTTP client timeout (30 s); `StopRaidPosts` gives up
  after `raidPostStopWait` whatever the post is doing. No notice, custom or default, is queued for deletion. The cannot-lock warning below is not an event and never reaches
  the engine. When the bot cannot lock a group (`lockdownStartNotSupergroup`,
  `lockdownStartBotCannotRestrict` or a definitively refused lock, `lockdownStartLockFailed`) nothing is started and
  `raidWarnCannotLock` warns the group's Staff Group (`staff.GetLinkOfGroupFresh`, the Staff Group's language) and its
  log channel (`actionlog.Destination` under the admin category, the group's language, starting with the usual header),
  each only when it exists. The destinations are resolved before the gate is touched: with neither, nothing is
  attempted and the gate stays free, so a Staff Group linked later is still warned. One `SET NX EX 86400` on
  `xenobot:raid:{<chat>}:warn` then gates both copies, so a group is warned at most once a day across replicas, and a
  Redis error or a lost `SetNX` sends nothing. The gate records a warning that reached somebody: when no copy was
  delivered it is given back with `DEL` (`raidReleaseWarnGate`, best effort), and when at least one was delivered it
  stays. The other outcomes
  (bot rights or permissions unreadable, a failed state write, a lock whose answer was lost) only log. The group title
  is escaped and spliced in after translation; the trigger sentence (`lockdownTriggerSentence`) holds only numbers.
- `chat_raid_detection` (migration 20261018130000) holds one chat's automatic raid detection settings: the join surge
  and flood switches and thresholds (`CHECK` 3..500, defaults 15 and 30). Migration 20261029120000 adds the AI burst
  trigger's `ai_enabled` (default true) and `ai_threshold` (default 5, `CHECK` 3..500 as `chk_chat_raid_detection_ai`);
  existing rows take those defaults. A missing row means the defaults, all three triggers
  on (`raiddetection.Defaults`, with `DefaultAIThreshold`); the Go model carries no `default:` tag on its booleans, because GORM's Create would
  turn a Go `false` back into the SQL default. It is read through `cache.GetFromCacheOrLoad` under
  `cache.CacheKey("raid_detection", chat)` (`raiddetection.GetSettings`), every write must `cache.DeleteCache` that key,
  and it is never part of backup/export/import/reset. The migration carries every non-zero
  `antiraid_settings.auto_antiraid_threshold` over as the join threshold, clamped by `LEAST(GREATEST(x, 3), 500)`: a
  value below 3 becomes 3 (D-18) and the old `/autoantiraid` values above 500 become 500 (D-22), so the copy satisfies
  the `CHECK` and cannot abort startup. The key `raid_detection:*` is listed in `skipLocal` (D-12), so another replica
  never serves it from the in-process layer after a change. A value the previous build cached has no AI fields and decodes
  with `ai_threshold` 0 (stored rows are never below 3), so `GetSettings` reads it as the AI defaults (on, at 5), never as
  the trigger off. Rolling-deploy caveat (accepted, like the others here): the settings cache is shared in Redis, so an
  old-build replica that reloads a chat's row after an admin ran `/autolockdown ai off` caches an entry without the AI
  fields, and the new replicas read it as AI on until that entry expires (`cache.DefaultCacheTTL`, 30 minutes) or the
  next write; a single-replica deploy is unaffected, and `/autolockdown ai off` run again after the deploy settles it.
  Writes are six column-targeted upserts, one per trigger
  and kind (`SetJoinEnabled`, `SetJoinThreshold`, `SetFloodEnabled`, `SetFloodThreshold`, `SetAIEnabled`,
  `SetAIThreshold`; a threshold also turns its
  trigger on), each `INSERT ... ON CONFLICT (chat_id) DO UPDATE` of only its own columns plus `updated_at` followed by
  `cache.DeleteCache`, so two admins changing the two triggers never clobber each other, a Go `false` is always written,
  and a threshold outside 3..500 returns `ErrThresholdOutOfRange` before any write. The developer `/stats` counts the
  rows through `raiddetection.LoadRaidDetectionStats` (chats with a row, and the chats with each trigger off: the
  "Join surge off", "Flood off" and "AI spam off" lines; `AI spam off` is the chats with `ai_enabled` false). `getStats`
  then appends `raidAIStatsSection`, a heading that says "this replica, since its last restart" and two lines of
  in-memory numbers only (no text, file ID, chat, user or key): the raid AI pool's counters (`RaidAIStats`: checked,
  spam, kept, shed, failed, blocked, capped, cached) and `/aispam`'s (checked, deleted, kept, shed, failed). They belong
  to the process that answers, start at zero on every restart and are not fleet totals.
- `xenobot:lockdown:pace:next` and `xenobot:lockdown:pace:block` are the fleet-wide Telegram pacing of lockdown bans,
  unbans, declines and deletes (`lockdownPaced`, `lockdownPacer`): the same slot-plus-block design as the staff pacer,
  with its own keys so a raid and a staff fan-out each keep their own budget. A slot more than `MaxWait` away fails at
  once as rate limited and the joiner row goes back without counting an attempt.
- `xenobot:memberreq:pace:next` and `xenobot:memberreq:pace:block` are the fleet-wide Telegram pacing of the member
  requirements executor (`memberReqPaced`, `memberReqPacer`: 100 ms, 3 retries, 60 s): the staff pacer's slot-plus-block
  design with its own keys, so screening, a staff fan-out and a lockdown each keep their own budget. Every Telegram call
  of `memberReqEnforce` (the live `getChatMember`, the punishment, the notice, the delete) goes through it, each bounded by 10 s,
  except the limit action the warn module takes when a warn reaches the limit (`applyWarn`'s kick or ban): that one call is
  neither paced here nor bounded by the job context, and is bounded instead by the HTTP client's 30 s timeout and the
  per-chat cap.
- `xenobot:memberreq:{<chat>}:cap:<unix minute>`, `xenobot:memberreq:{<chat>}:capm:<unix minute>` and
  `xenobot:memberreq:{<chat>}:paused` are the member requirements' per-chat brake (`memberreq_limits.go`, the chat ID a hash
  tag, outside the cache prefix so `CLEAR_CACHE_ON_STARTUP` keeps them). The counter is a fixed 60 s window
  (`raidNow().Unix()/60`, so a test can stop the clock) of the members whose punishment was attempted (Q2): one Lua script
  (`memberReqCapScript`, under 250 ms) `SADD`s the user ID to the minute's `capm` set, `INCR`s the `cap` counter only when
  the `SADD` added the member, renews `EXPIRE 120` on both and returns the counter, counted before the claim
  (`memberReqCapAllow`, between the live lookup and `memberreq.ClaimHold`), so an attempt that is refused, lost or never
  confirmed still counts its member, several jobs of one member (on one replica or several) count once, and a member
  already counted within the cap stays allowed in that minute. More than `memberReqCapPerMinute` (10) refuses the punishment and sets the latch with
  `SET NX EX` for `memberReqPause` (10 minutes); only the caller whose `SET NX` succeeded posts the one `mreq_notice_paused`
  (`{n}` the cap, `{minutes}` the pause) in the group's language through `memberReqPostNotice`, best effort, so one notice
  is posted however many replicas tip the cap at once. While the latch stands (`memberReqPaused`, read after the held path
  and before the live lookup) no new punishment, hold or notice starts and the live `getChatMember` is not made; the held
  members' own messages and the deletes go on (below). The brake never drops a notice already due, because the cap is
  counted before the claim and never after the punishment. A Redis error or no Redis allows the punishment and pauses
  nothing (accepted, like the raid counters): nothing the requirements need for correctness lives only in Redis. Both
  numbers are package variables only so a test can shrink them.
- `xenobot:captcha:ch:<token>` is the Turnstile captcha's challenge handle (`xenobot/utils/captchaweb`, `challenge.go`): a hash
  of decimal strings `u` (user ID), `a` (attempt ID), `c` (chat ID) and `x` (the attempt's expiry in unix ms), living the
  attempt's time left plus 5 minutes (`ChallengeGrace`). The token is 16 random bytes in base64url (22 characters) and is
  public, because it is the `startapp` value of the group's URL button: the barrier is the signed `initData` `user.id`,
  never the token's secrecy. `SendCaptcha` writes it for a Turnstile attempt (`Store.Issue`, one round trip under 250 ms)
  and the verify handler consumes it with a user-compared Lua script (`Store.ConsumeIfUser`): an unknown or used key
  answers nothing, another member's verify changes nothing (`not_for_you`), and only the target's uses it up. The script
  claims the key (a `k` field holding a random nonce) and does not delete it: the reply is read and parsed first, then a
  second script deletes the key only while it still carries that nonce, and any error after the script ran (a reply lost
  because the context ended or the connection dropped, a record that does not parse) releases the claim with the same
  nonce, so an error from `ConsumeIfUser` always means nothing was used up and the member can tap again. A claimed key is
  used up for every other caller, which keeps 50 parallel verifies to one; `Rearm` treats a key that still carries a
  claim (a delete that failed) as absent. The handler runs the claim on `context.WithoutCancel` of the request with a
  750 ms deadline, so a client that disconnects never abandons it, and the release and the delete run on a context of
  their own. If Redis is unreachable for the release too, the claim stays until the challenge expires and the member
  times out as for any other Redis fault (accepted, WR-03). It is Redis
  only and sits outside the `xenobot:cache:` prefix beside the existing `xenobot:captcha:refresh:cooldown:*`, so
  `CLEAR_CACHE_ON_STARTUP` keeps it; a Redis flush loses the open challenges and those members time out as usual. A retry
  puts the same key back with `Store.Rearm` (one Lua script, bounded by `RedisTimeout`): the time it had left when it was
  consumed minus the time since, written only when the key is absent and time remains, so a re-arm never stretches a
  challenge past its attempt and never overwrites another one.
- `xenobot:captcha:rl:ip:<ip>`, `xenobot:captcha:rl:u:<user>` and `xenobot:captcha:rl:t:<token>:<user>` are the abuse windows of
  the Turnstile verify route (`captchaweb/limiter.go`, `Limiter.Allow`): fixed windows of 60 s counted by one Lua script
  (`INCR`, `PEXPIRE` on the first increment, a key that lost its expiry gets one again), with budgets of 60 per client
  address (an IPv6 client counts by its /64), 20 per verified user and 8 per token and verified user
  (`verifyIPLimit`, `verifyUserLimit`, `verifyTokenUserLimit`). They are Redis only and outside the cache prefix, so
  every replica shares them and `CLEAR_CACHE_ON_STARTUP` keeps them; there is no in-process map. A Redis error on any
  window refuses with 503 retry and never lets the request through; a spent budget answers 429 retry with `Retry-After`
  in whole seconds. The user and token windows are keyed by the verified `initData` user, never by the token alone, so
  another member who hammers a target's public token spends only their own budgets and the target still passes (D-26).
  The address window is counted before the body is read, the other two right after `initData` is verified, all before the
  in-flight slot is taken.
- `xenobot:captcha:streak` is the Turnstile key mismatch breaker (`captchaweb/breaker.go`, `Store.RecordFailedSolve` and
  `Store.ClearFailedSolves`, WR-04): one fleet-wide counter of failed solves (`OutcomeFailed`, any reason) since the last
  confirmed pass, incremented by one Lua script that also renews a 10 minute expiry (`StreakTTL`), so a streak that goes
  on stays tripped and a quiet one ends. Cloudflare answers `invalid-input-response` for a token minted by a widget that
  is not the configured secret's (a site key and a secret copied from two widgets, or Cloudflare's dummy test keys), and
  D-28 reads that as the member's fault, so without a guard a bad key pair kicks every joiner. The first
  `StreakLimit` (5) failed solves in a row are enforced; from the sixth on, `suspectKeyMismatch` holds the failed verdict
  back as a `retry` (the member stays muted, the attempt and the challenge stay intact, no marker is written, nobody is
  kicked or banned) and the attempt's own timeout still applies the group's `/captchaaction` to anyone who really does
  not solve. The hold is logged at Error as `[CaptchaWeb] suspected key mismatch ...` by reason name only, at most once a
  minute per replica, and counted as an error. Every verdict that confirms a pass runs `ClearFailedSolves` (`DEL`). It is
  Redis only and outside the cache prefix; a Redis error fails open (the failure is enforced as D-28 says, nobody is
  blocked, a pass still goes through). A single bad token is a streak of one and never trips it.
- `xenobot:captcha:done:<token>` is the Turnstile verify route's decided-answer marker (`challenge.go`, `Store.MarkDone` and
  `Store.Done`): a string `<user>:<result>[:<action>]` (result `passed`, `failed`, `expired` or `invalid`, the neutral answer of
  a failure action that could not be applied; action `kick`, `ban` or `mute` and empty for passed and invalid), 10 minutes (`DoneTTL`), written with `SET NX` after every decided answer and before the
  response is written, so a response lost on the way can be asked for again. When the challenge key is gone, a verify from
  the same verified user with a marker gets the same answer with no backend call and no Cloudflare request, another
  verified user gets `not_for_you`, and no marker means `invalid`. A retry answer writes none (its token is re-armed
  instead), and a marker write error is logged by outcome name and never changes the answer. Parallel verifies of one
  token act once because only the Lua consume of `xenobot:captcha:ch:<token>` succeeds for one of them. It is Redis only and
  outside the cache prefix.
- The developer `/stats` also gets the web captcha's counters: `getStats` appends `captchaWebStatsSection` after
  `raidAIStatsSection` (issued, passed, failed, expired, invalid, retry, limited, errors). They are in-memory numbers of the
  replica that answers (`captchaweb.StatsSnapshot`), start at zero on every restart and are never fleet totals, and the
  section holds no token, initData, ID or Cloudflare text. Each event is counted once: `writeAnswer` counts a decided
  answer by its result (`invalid` and `not_for_you` as invalid; an `expired` answer is not counted, because the expiry is
  counted where the attempt was claimed), `writeLimited` counts a 429 or an in-flight 503 as limited and not as retry, a
  remembered answer replayed from `xenobot:captcha:done:<token>` counts nothing, `captchaweb.CountIssued` runs in
  `SendCaptcha` once a Turnstile challenge message was sent and its ID stored, and `captchaweb.CountExpired` runs in
  `expireCaptchaAttempt` when `handleCaptchaTimeout` claimed an attempt whose answer is reserved (the timer, the cleanup
  tick and a late check all go through it). Errors are configuration faults (`Verdict.ConfigError`), backend and Redis
  errors and a failed unmute; a Cloudflare 5xx or a network fault is a retry only.
- `captcha_muted_users.mute_until` (migration 20261205120000, `BIGINT NOT NULL DEFAULT 0`) is the captcha failure mute's
  end-date marker: the mute is sent with `until_date = mute_until`, and the unmute worker and `/captcha off` read the member
  live and lift the restriction only while `captchaScheduleOwnsMute` holds (restricted with that end date, or with no end date
  for a row whose marker is 0: the challenge-mute retry and rows written before the column). A banned, departed or otherwise
  restricted member is never restricted and the row is dropped. `CreateMutedUser` clears the marker; `CreateMutedUserWithMarker`
  sets it (MAL-02).
- `captcha_settings.captcha_mode` is `math`, `text` or `turnstile` under `chk_captcha_mode` (migration 20261030120000).
  That migration drops `chk_captcha_mode` and the legacy inline column check of 20250807103246 (PostgreSQL named it
  `captcha_settings_captcha_mode_check`, and no later migration removed it, so every database the chain built had two
  checks) before re-adding `chk_captcha_mode` `NOT VALID`, because both appliers swallow `duplicate_object` on an
  `ADD CONSTRAINT`: an add without the drops would change nothing and say nothing. `captcha.SetCaptchaMode` accepts
  the three values and invalidates `captcha_settings` after the write. A `turnstile` stored on a bot whose web captcha
  is unavailable (or imported from another bot) is handled at join by the math fallback, never by refusing the row.
- `staff_forward_blocks` and `staff_forward_block_settings` (migration 20261113130000) are a Staff Group's forward
  blocklist, one list per Staff Group and no per-group list. `staff_forward_blocks` is one listed source: `staff_chat_id`,
  `source_chat_id` (always negative, a channel or a group, under `chk_staff_forward_blocks_source`), `source_title` (the
  title Telegram gave when the source was added, empty when the bot could not see it, cut to 64 code points, shown only
  to the Staff Group's own administrators), `created_by` and `created_at`, unique on `(staff_chat_id, source_chat_id)`
  (`uk_staff_forward_blocks_source`). `staff_forward_block_settings` holds the list's one action, one row per Staff Group
  (`staff_chat_id` is the key): `none` (delete the forward only), `warn`, `mute`, `kick` or `ban` under
  `chk_staff_forward_block_action`, the vocabulary of the blacklist (`staff.ForwardBlockActions` equals
  `blacklistActionValues`, `TestForwardBlockVocabulary`); a Staff Group without a row means `none`. Neither table has a
  foreign key. The rules are read through `cache.GetFromCacheOrLoad` under `cache.CacheKey("staff_forward_block", staff
  chat)` (`staff.GetForwardBlockRules`: the action and the source IDs in one struct; `GetForwardBlockRulesFresh` is the
  same query without the cache; a failed load is returned, never replaced by defaults) and the prefix is listed in
  `skipLocal`, because the watcher reads it on every forward from a listed source and a removed source must stop acting
  on every replica at the next message. The list pages and the apply functions read fresh (`ListForwardBlocksFresh`,
  `GetForwardBlockFresh`, `CountForwardBlocksFresh`). Every write (`AddForwardBlock`, `RemoveForwardBlockByID`,
  `RemoveForwardBlockBySource`, `SetForwardBlockAction`) drops the key after commit. `AddForwardBlock` is one transaction:
  the `staff_groups` row must exist (`ErrStaffGroupMissing`), the list must be below `ForwardBlockMax` (200,
  `ErrForwardBlockFull`; a soft cap read inside the insert transaction, so two concurrent adds can pass it by one) and
  the insert is `ON CONFLICT DO NOTHING` on the unique key, so a repeat is `added=false`. `SetForwardBlockAction` checks
  the action before any write and writes one column-targeted `INSERT ... ON CONFLICT (staff_chat_id) DO UPDATE` of
  `action`, `updated_by` and `updated_at`. `RemoveForwardBlockByID` is one conditional `DELETE ... WHERE id = ? AND
  staff_chat_id = ? RETURNING`, so another Staff Group's row ID removes nothing. `RekeyChat` also re-keys both tables and
  `DeleteStaffGroupWithLinks` deletes both tables' rows in its transaction (both drop the key), so a chat migration moves
  the list with the Staff Group and an unset deletes it. Neither table is part of backup, export, import or reset
  (`TestStaffTablesStayOutOfBackup`).
- `staff_actions` and `staff_action_groups` are the staff audit record (migration 20261005120000). They are read only
  through fresh queries, never cached (so no `DeleteCache` applies to them), and never part of
  backup/export/import/reset. A record is created at Confirm and a failed create aborts the card; each group's prior
  state is written before its Telegram write and a failed write fails that group closed. Record writes never use the
  run's context, which a shutdown cancels first.
- `chat_lockdowns` and `chat_lockdown_joiners` (migration 20261006120000) are lockdown state. They are read only through
  fresh queries, never cached (so no `DeleteCache` applies, and a cache added later needs `skipLocal` and a
  `DeleteCache` on every write), and never part of backup/export/import/reset. One active lockdown per chat is the
  `uk_chat_lockdowns_active` partial unique index plus `lockdown.Start`'s `ON CONFLICT DO NOTHING`. `pre_permissions` is
  the raw `permissions` JSON of the `getChat` answer read before the lock call, replayed verbatim with
  `use_independent_chat_permissions`, never re-read and never passed through the typed `gotgbot.ChatPermissions` (its
  `omitempty` bools and `*bool` defaults lose a right that was explicitly off). `locked_at` stays NULL until Telegram
  confirmed the lock, and a lock Telegram refused with a 4xx answer (`lockdownDefinitiveRefusal`) deletes its unconfirmed
  row. Any other failure of the lock call (a timeout, a dropped connection, an unreadable answer, a 5xx) may have taken
  effect, so `/lockdown` keeps the row, which holds the only copy of the permissions to restore, and answers
  `lockdown_lock_unknown`; the worker settles that row from the live permissions like any half-started lockdown, and
  `/unlockdown` can restore from it at once. A lift restores the snapshot first and
  only then records it through the `BeginLift` conditional update, so one lifter wins when two admins lift together; a
  failed restore keeps the lockdown active and unbans nobody, a failed record write does the same, and nothing ever ends
  a lockdown except a lift that Telegram confirmed. `manual_change` is set when the live permissions differ from
  `locked_permissions` at the lift (compared by granted rights, not by bytes, and not at all before the lock was
  confirmed); it never blocks the lift. An unconfirmed row (`locked_at` NULL) not changed for over a minute
  (`lockdownUnconfirmedGrace`) is a `/lockdown` that stopped half way: the worker's cycle (`lockdownSettleUnconfirmed`,
  and `/lockdown` itself when it meets such a row, through `settleUnconfirmedLockdown`) reads the live permissions and
  confirms the row when they equal the locked set, or deletes it otherwise, and never announces either; a failed read
  touches the row (`TouchLockdown`) and retries after another grace period. A younger unconfirmed row is left alone,
  because its own `/lockdown` may still be locking. A lockdown works without Redis: its state is only in PostgreSQL,
  the guard never needs Redis, and the pacer falls back to one replica's interval. Nothing but a confirmed
  `/unlockdown` ever ends a lockdown: no TTL, timer, Redis expiry, restart, worker cycle or expired ban lifts one, and
  `BeginLift` is reached only through `lockdownBeginLift` in `liftLockdownRow`, the one lift path shared by `/unlockdown`
  (`applyLockdownLift`), the alert's Lift Confirm and the settings menu's Lift Yes (`applyLockdownLift`) (re-read the
  lockdown, restore the stored permissions only while it is still active, then one conditional record, then `FinishLift`; a
  lift that restored and then lost the record re-locks a newer confirmed lockdown, and a start whose confirmation write failed
  twice still runs the lifted-during-the-lock check, LKR-05). The lift notice of every door is the group's
  `locklift` event message (Phase 25, the Event messages bullet), or today's `lockdown_lifted` notice when none is stored:
  `/unlockdown` replies through `postLockdownLiftReplyEvent`, and the alert's Lift and the settings menu's Lift from a private
  menu go through `lockdownAnnounceLift`, which wakes the worker first and then posts through `postLockdownLiftEvent`
  (today's default under `lockdownPaced`), so a lift by button is never silent unless the group silenced the message; a Lift
  from a menu opened in the group wakes the worker and posts only a stored custom lifted message, its redrawn menu being the
  notice in that same chat. The
  `chat_lockdowns` columns `trigger_count`, `trigger_window` (seconds) and `trigger_percent` (migration 20261018120000,
  with `idx_chat_lockdowns_chat_lift` on `(chat_id, lift_started_at)`) record the numbers behind an automatic trigger:
  `trigger_kind` is `manual`, `join_surge`, `flood` or `ai_burst`, and all three numbers are 0 for a manual lockdown
  (for `ai_burst`, `trigger_count` is the spam verdict items, `trigger_window` 120 and `trigger_percent` 0; the 8
  characters fit the 16 of the column, which has no `CHECK`, so the kind needed no migration). The numbers are
  columns and never part of `reason`, so each destination renders them in its own language
  (`lockdownAlertTriggerLine`).
- `chat_lockdown_alerts` and the `chat_lockdowns` columns `chat_title` and `alert_started_at` (migration
  20261011120000) are the lockdown alerts. One row per posted copy, an alert or a reminder (`kind`), unique on
  `(lockdown_id, kind, seq, dest)`; `message_id` and `body` are the exact text posted, so later edits start from it,
  and `link` is the invite link the copy shows, which its Revoke button revokes. The claim (`claimed_at`, `attempts`,
  `detail`), `buttons_live`, `edit_pending` and `closed_at` columns carry the delivery, refresh and close state
  described under Subsystem traps. The rows are read only through fresh queries, never cached (so no `DeleteCache`
  applies), and never part of backup/export/import/reset. `chat_title` is stored at `lockdown.Start` (empty before this
  migration, shown as the chat ID).
- `chat_lockdown_burst` (migration 20261011130000) holds one row per account of a lockdown's burst, unique on
  `(lockdown_id, user_id)`. It is read fresh, never cached (so no `DeleteCache` applies), and never part of
  backup/export/import/reset. The tracker's pre-lockdown snapshot (source `pre`, the joins in
  `(locked_at - lockdownRecentWindow, locked_at]` read through `lockdownRecentLookup`, minus every entry whose `x` says an
  admin added it, LKR-07: those are skipped, not saved, so they are neither in the alert's sample and before count nor
  ever queued by "Ban N recent joiners") is saved there by
  `lockdown.BeginAlert`, in the transaction that decides the alert (`AlertPlan.Burst`, `ON CONFLICT DO NOTHING`, only
  for the winner), so the alert, the Ban button and the reminders never need Redis afterwards. A failed tracker read or
  no Redis saves nothing and the alert still posts (before count 0). The alert lists up to `lockdownAlertSampleMax` (10)
  accounts through `lockdown.BurstSampleFresh`: the pre rows by join time, then the lockdown's joiner rows whose user
  has no pre row (any state), with the counts behind them; names, usernames and IDs are escaped and spliced in after the
  translator. The response columns (`state`, `reason`, `detail`, `run_id`, `attempts`, `claimed_at`) are moved by the
  ban run, not by the alert.
- `chat_lockdown_ban_runs` (migration 20261011140000) is one row per "Ban N recent joiners" run. One running run per
  lockdown is the `uk_chat_lockdown_ban_runs_running` partial unique index plus `lockdown.StartBanRun`'s
  `ON CONFLICT DO NOTHING` (a refused insert writes nothing). It is read fresh, never cached (so no `DeleteCache`
  applies), and never part of backup/export/import/reset. A run queues only unhandled burst rows (state `''`) that are
  not approved users or the bot (the caller passes them as `exclude`), copies the lockdown's joiner rows into the burst
  first, and marks the unhandled rows of joiners recorded exempt skipped `let_in`; rows an earlier run handled are never
  touched. A run with nothing to queue is done at once, `FinishBanRun` finishes a run exactly once (done only while no
  row of the run is queued or acting), and `ReleaseStaleBurstClaims` returns a dead worker's acting rows to the queue.
  The columns `report_card_done_at`, `report_log_done_at`, `reported_at`, `report_claimed_at` and `report_attempts`
  (migration 20261011160000) carry the delivery of a finished run's result; a run with nothing to queue is stored
  already reported, and runs that finished before the migration were marked reported by it.
- `chat_lockdowns.link_revoked_at`, `link_revoked_by`, `link_revoked_by_name` and `link_revoked_link` (migration
  20261011150000) record the one revoke of the raid's invite link a lockdown can have. `lockdown.RecordLinkRevoked` is a
  conditional update (`link_revoked_at IS NULL`), so one confirm wins, and in the same transaction it marks every posted,
  open copy with live buttons `edit_pending`. The columns are read fresh, never cached, and never part of
  backup/export/import/reset.
- `blacklists.action` is checked only by `chk_blacklist_action` (eight values, NOT VALID) since migration 20261113120000
  dropped the legacy `chk_blacklists_action` of 20250805204145, which lacked `none` and made `/blacklistaction none` fail on a
  chain-built PostgreSQL database (Phase 19, research C-16). SQLite test databases are built from the model, which carries the
  eight-value check only.
- `warns_settings.warn_mode` is checked only by `chk_warn_mode` (NULL, empty or one of ban, kick, mute, tban, tmute, NOT VALID)
  since migration 20261116120000 dropped the legacy `chk_warns_mode` of 20250805204145, which refused the empty mode on a
  chain-built PostgreSQL database (quick task 261116-wh3).
- The durations of the timed automatic punishments (migration 20261122120000, Phase 26) are three columns, each `INTEGER NOT
  NULL DEFAULT 0` under its inline named CHECK of 0 to 31622400 (366 days): `warns_settings.warn_mode_secs`
  (`chk_warns_settings_mode_secs`, the warn limit's action), `antiflood_settings.action_secs` (`chk_antiflood_action_secs`) and
  `blacklists.action_secs` (`chk_blacklists_action_secs`, one per word, like the action). The bounds are defined once in
  `xenobot/db/models/punish.go` (`models.PunishMinSecs` 60, `models.PunishMaxSecs`, `models.PunishDurationValid`). A plain action
  (mute, kick, ban) stores 0, and a timed mode (`tmute`, `tban`) stored with 0, which every row written before the migration and every
  timed mode the code wrote before reads as, is inert: it applies nothing, exactly as before. The models (`WarnSettings.WarnModeSecs`,
  `AntifloodSettings.ActionSecs`, `BlacklistSettings.ActionSecs`) carry no `default:` tag (a Go 0 is always written) and JSON
  `omitempty`, so a backup export of a group with no duration is byte-identical (`TestLegacyPunishmentExport`). The columns live in
  rows that are already cached (`warn_settings`, `antiflood`, `blacklist`), so a value an earlier build cached decodes the duration as
  0, inert. `warns.SetWarnModeContext(ctx, chat, mode, secs)` writes `warn_mode` and `warn_mode_secs` in one upsert (a missing row is
  created with limit 3; an existing row has only those two columns updated, so a concurrent `SetWarnLimit` is never clobbered) and drops
  `warn_settings:<chat>`; the two-argument `warns.SetWarnMode` is that write with seconds 0. `antiflood.SetFloodActionContext(ctx,
  chat, mode, secs)` (plan 26-04) writes `action` and `action_secs` through `upsertChatField` (only those two columns, so a concurrent
  limit or delete write is never clobbered; a missing row is created with the model's limit 5, D-27), writes nothing when the stored
  settings, read fresh (never the cache, which can be stale on another replica, DB-01; `SetFloodContext` and
  `SetFloodMsgDelContext` likewise), already hold both values, and drops `antiflood:<chat>` either way; `SetFloodModeContext` and `SetFloodMode` are that write with
  seconds 0. `GetAntifloodSettingsContext`'s explicit `Select` reads `action_secs` (`TestSetFloodActionDuration`).
  `blacklists.SetBlacklistActionTimedContext(ctx, chat, action, secs)` (plan 26-05) is one `UPDATE` of `action` (lower-cased) and
  `action_secs` on every word of the chat, returns the rows matched and drops `blacklist:<chat>`; `AddBlacklistTimedContext(ctx,
  chat, word, action, secs)` stores one word with both. `SetBlacklistAction`, `SetBlacklistActionContext`, `AddBlacklist` and
  `AddBlacklistContext` are those writes with seconds 0, and `ListBlacklistEntriesFresh` reads `action_secs` beside the ID, word
  and action (`TestSetBlacklistActionDuration`).
- Warn expiry (migration 20261122130000, Phase 26 plan 26-06, TUNE-03) is two columns: `warns_settings.warn_expiry_days`
  (`INTEGER NOT NULL DEFAULT 0`, inline named CHECK `chk_warns_settings_expiry` 0 to 365, `models.WarnExpiryMaxDays`; 0 is off) and
  `warns_users.warn_times` (`JSONB NOT NULL DEFAULT '[]'`, `models.Int64Array`): the unix seconds of each stored warn, in the order of
  the reasons. The models (`WarnSettings.ExpiryDays`, `Warns.WarnTimes`) carry no `default:` tag and JSON `omitempty`. The migration
  backfills nothing: a row saved before it has fewer times than warns, and `(*models.Warns).NormalisedTimes` dates every missing time
  at the front with the earlier of the row's `updated_at` and its first stored time (never earlier than the warn's real time, so no
  old warn expires before its real age), cuts extra times from the end and raises a time lower than the one before it, so the times
  are always one per warn and non-decreasing; a value with no update time and no times (a `warns` cache value of the previous build)
  pads with the far future, so it counts every warn and never expires one on a guess. `(*models.Warns).Counted(expiryDays, now)` is
  the one counting rule every reader and writer uses: with expiry off every warn and the stored reasons as they are (so every display
  is byte for byte), with expiry on the warns whose time is after `now - expiryDays*24h`, a suffix of the record, with the last
  `min(count, len(reasons))` reasons (a row can hold fewer reasons than warns). The dated repository writes take the locks `WarnUser`
  always took, inside one transaction: `warns.WarnUserAt(ctx, user, chat, reason, now)` (the chat row lock, the settings row lock,
  creating the default settings row, and the member's row lock) dates the member's row, drops the warns that no longer count while
  expiry is on (`num_warns`, `warns` and `warn_times` all keep the counted suffix), appends this warn with `now` and returns the
  counted number and reasons, so the limit compares what counts; `RemoveWarnAt` removes the newest counted warn and answers removed
  only when one counted (the expired ones dropped in the same write); `ResetUserWarnsAt` deletes the row and answers removed only when a
  warn counted. With expiry off nothing is ever dropped and both answer exactly as before (`RemoveWarn` while `num_warns` is above 0,
  `ResetUserWarns` whenever a row was deleted). Raising the expiry later never brings back a warn already dropped. `GetWarnsAt` counts
  the cached row with the expiry read through `LoadWarnSettingsContext` (which creates no row; a failed read counts with expiry off, so
  a display never counts fewer warns on a guess); the `warns:<user>:<chat>` cache value now holds the times and the row's update time in
  unix seconds. The old names `WarnUser`, `RemoveWarn`, `ResetUserWarns`, `GetWarns` and `GetWarnsContext` are wrappers on
  `time.Now()` with their old signatures. `warns.SetWarnExpiryContext(ctx, chat, days)` refuses a value outside 0 to 365
  (`ErrWarnExpiryOutOfRange`) before any write, then is one column-targeted upsert of `warn_expiry_days` (a missing row is created with
  limit 3 and mode mute; a concurrent limit or mode write is never clobbered) and drops `warn_settings:<chat>`. Every write still drops
  `warns:<user>:<chat>` and `warn_settings:<chat>` after its commit. Rolling deploy (accepted): a replica on the old code that appends or
  removes a reason without a time can misalign that member's times until their next warn change.
- `chat_settings_access` (migration 20261104120000) is the owner switch "Admins can change settings", one row per chat; a
  chat without a row means owner only. It is read only through `menuaccess.AdminsAllowedFresh`, a fresh query that is never
  cached (so no `DeleteCache` applies, and a cache added later needs `skipLocal` and a `DeleteCache` on every write), and an
  unreadable switch is an error the caller refuses on, never a guessed value. `menuaccess.SetAdminsAllowed` is one
  column-targeted `INSERT ... ON CONFLICT (chat_id) DO UPDATE` of the switch, `updated_by` and `updated_at`, so a Go `false`
  is written (the model has no `default:` tag on the boolean). It is never part of backup, export, import or reset, so
  restoring a backup can never widen who may change a group's settings.
- `chat_admin_index` (same migration) is the bot's record of each group's creator and human administrators: one row per chat
  and user, `role` under the `chk_chat_admin_index_role` CHECK (`creator` or `administrator`), unique on `(chat_id, user_id)`
  and an index on `user_id`. It is a hint for the private settings list and never authority: every pick from the list is
  checked against a live `getChatMember`. `adminindex.ReplaceChat` takes a per-chat `pg_advisory_xact_lock` as the first
  statement of its transaction on PostgreSQL, then upserts every entry and prunes every other user of the chat, never delete
  then insert (two replaces of one chat would race into a unique violation, and two replaces with disjoint rosters would
  commit the union); `ClearChat` goes through the same locked transaction as an empty roster. `ListForUserFresh` lists a
  chat when the user has a creator row, and also when the user has an administrator row and either the chat's switch is on
  or the chat has no creator row at all; it does not filter on `chats.is_inactive`, because the activity monitor marks quiet
  groups inactive. It is read fresh, never cached, and never part of backup, export, import or reset.
- `greeted_members` (migration 20261105120000) is the Greet once record: one row per `(chat_id, user_id)` the bot
  welcomed while the welcome's `welcome_once` switch was on, with a primary key on both columns, `created_at` and no
  foreign key (the claim must work for a chat the `chats` table does not know yet). It is read fresh through the
  database, never cached, so no `DeleteCache` applies. It is never part of backup, export, import or reset
  (`TestGreetedMembersStayOutOfBackup`) and rows are kept for good. `models.GreetedMember` maps it. The claim rule:
  `SendWelcomeMessage` claims the member with `greetings.ClaimGreeting` (one `INSERT ... ON CONFLICT DO NOTHING`) after
  the Welcome-on check and before the message is built and sent, while `welcome_once` is on; a lost claim sends nothing
  and runs no clean-old step, a claim database error sends nothing (fail closed), and so does a failed greetings read
  (`SendWelcomeMessage` reads through `greetings.LoadGreetingSettings`, which returns the read error, and sends and claims
  nothing on it, `TestGreetOnceReadErrorFailsClosed`; `GetGreetingSettings` and every other caller keep the fallback
  defaults on a read error), a definite refusal
  (`welcomeDefinitelyNotSent`: `media.ErrNoPermission`, a Telegram 4xx other than 429 by code, or a 429) gives the claim
  back with `greetings.ReleaseGreeting`, and an unknown outcome (a transport error, a timeout, a 5xx, an unreadable
  answer) keeps it, because a double welcome is worse than a missing one; a panic between the claim and the send
  (`SendWelcomeMessage`'s own recover, `TestGreetOncePanicBeforeSendReleasesClaim`) gives the claim back too, since nothing
  was sent, while a panic after the send was attempted keeps it (`TestGreetOncePanicAfterSendKeepsClaim`). The claim never uses Redis or
  `claimRecentJoinProcessing`, so it holds across replicas and with no Redis. The switch is written by
  `applyWelcomeOnce` (`greetingWrites.WelcomeOnce`), the one write path of the Welcome page's Greet once switch (control
  `o`, no command).
- `chat_requirements` (migration 20261106120000) is the member requirements setting, one row per chat: eight `SMALLINT`
  action columns (`last_name_action`, `username_action`, `russian_action`, `arabic_action`, `chinese_action`, `photo_action`,
  `channel_action`, `ai_action`, 0 off, 1 warn, 2 kick, 3 ban, 4 mute, each under its own named CHECK
  `chk_chat_requirements_<rule>` for 0..4, the last three `chk_chat_requirements_photo`, `chk_chat_requirements_channel` and
  `chk_chat_requirements_ai`) and the `check_on_join`
  and `delete_messages` switches. Migration 20261108120000 added `photo_action` and `channel_action` (the profile photo rule
  and the channel subscription rule, rule IDs `photo` and `channel` in `memberreq.Rules` after the five name rules) with two
  `ALTER TABLE ... ADD COLUMN IF NOT EXISTS` statements, each `NOT NULL DEFAULT 0` with its CHECK inline (no top-level
  `ADD CONSTRAINT`, so both appliers run it unchanged), so a row written before it, and a cached value the previous build wrote
  (msgpack decodes the two missing fields as 0), reads both rules off. Migration 20261109120000 added `ai_action` (the AI spam-name rule, rule ID `ai`,
  `memberreq.RuleAI`, appended to `memberreq.Rules` after `channel`) with one `ADD COLUMN IF NOT EXISTS` statement, `NOT NULL
  DEFAULT 0` with its CHECK inline, so a row written before it, and a cached value the previous build wrote, reads the rule
  off. A chat without a row means every rule off and both
  switches off. It is read through
  `cache.GetFromCacheOrLoad` under `cache.CacheKey("member_requirements", chat)` (`memberreq.GetSettings`; `GetSettingsFresh`
  is the same query without the cache) and creates no row. `memberreq.SetRuleAction`, `SetCheckOnJoin` and
  `SetDeleteMessages` are three column-targeted `INSERT ... ON CONFLICT (chat_id) DO UPDATE` of their own column plus
  `updated_at`, so a Go 0 or `false` is written and two admins changing two rules never clobber each other, each followed by
  `cache.DeleteCache` of that key; a value outside 0..4 or an unknown rule is refused before any write. The model has no
  `default:` tag on its booleans. The key `member_requirements:*` is listed in `skipLocal`, because the watcher reads it on
  every supergroup message and a rule switched off must stop punishing on every replica at the next message, not after
  `CACHE_LOCAL_TTL` (D-20). It is never part of backup, export, import or reset.
- `xenobot:memberreq:pass:<chat>:<user>` is the member requirements watcher's clean verdict (`memberreq_watch.go`): positive
  only, a 16 hex fingerprint (`memberReqPassValue`, a SHA-256 of the rule actions (every rule of `memberreq.Rules`, eight since migration 20261109120000, which changed every member's fingerprint once more: one more harmless pass-cache miss) and the three names, so no name is in
  the key or the value and a rename or any settings change is a miss), `SET EX` 30 minutes (`memberReqPassTTL`), written only
  after a clean verdict and a successful clean predicate (`ClearHoldOnClean`) for a message not older than 2 minutes
  (`memberReqPassMaxAge`, so a backlog message cannot hide a later hold from the predicate). It saves the clean `DELETE`, not
  the rules, and a violation is never cached. A Redis error or no Redis is a miss and the predicate runs on every message
  (correct, slower). In a group with a lookup rule on the key is read in the same pipelined round as the lookup positives
  but is never consulted without them and never stands in for a lookup verdict: a pass hit with no photo positive still
  hands the member to a job, so a pass can never hide a missing photo or subscription (R2); the same holds for the AI
  rule: the pass key never stands in for the AI positive (a verdict below the bar, or a baseline equal to the names with no
  marker). It sits in the
  `xenobot:memberreq:*` family, so `CLEAR_CACHE_ON_STARTUP` keeps it.
- `xenobot:memberreq:photo:<user>` is the positive-only profile photo verdict of the lookup layer (`memberreq_lookup.go`,
  `memberReqPhotoRule`): the value is `1`, `SET EX` 30 minutes (`memberReqPositiveTTL`), written inside the flight only when
  `getUserProfilePhotos` answered with a total above zero or a non-empty list. A missing photo and every unknown answer (an
  error, a 400, 403 or 429, a timeout, a shed, a cancelled context, a null body) are never cached. The key holds no chat,
  because a photo is the user's, and no name or file ID. `CLEAR_CACHE_ON_STARTUP` keeps it and no Redis is a miss. The
  cost is one paced lookup per message of a member who stays without a photo (D-24). A `Fresh` lookup ("I fixed it", the
  page) bypasses it and drops a stale one on a definite breach.
- `xenobot:memberreq:lc:<chat>` is the group's linked channel (`memberReqLinkedChannel`, `memberReqLinkedKey`): the decimal
  channel ID (a negative number) or `0` for a group with none. A positive channel is `SET EX` 60 seconds
  (`memberReqLinkedChannelTTL`) and a none 10 minutes (`memberReqLinkedTTL`): a stale none only makes the rule inert, but a
  stale channel ID is the dangerous direction (Phase 14 review WR-05: an owner who unlinks or relinks the group would
  otherwise see members punished for a channel the group is no longer linked to for up to ten minutes), so it is short and
  the breach path also reads the link fresh (below). The channel comes only from `getChat(group).LinkedChatId`, asked through the lookup pacer in the
  flight `l:<chat>`, and never from callback data or an update, so nobody can point the rule at a channel of their own. An
  error, a shed, a timeout and a null answer are not known and write nothing, a `linked_chat_id` that is positive (no
  channel has one) reads as none and is not cached, and a cached value that is not zero or negative is a miss. A `Fresh`
  read bypasses it and refreshes it on a definite answer. It sits outside the `xenobot:cache:` prefix.
- `xenobot:memberreq:sub:<channel>:<user>` is the positive-only subscription verdict (`memberReqChannelRule`,
  `memberReqSubKey`): the value is `1`, `SET EX` 30 minutes (`memberReqPositiveTTL`), written only when
  `getChatMember(channel, user)` answered creator, administrator, member, or restricted with `is_member`. A not-subscribed
  answer, an inert verdict and every unknown one are never cached, so each message of a member who stays unsubscribed costs
  one paced lookup (D-24). A `Fresh` lookup bypasses it and drops it on a definite breach.
- `xenobot:memberreq:ba:<channel>` is the bot's definite administrator status in a channel (`memberReqBotChannelStatus`,
  `memberReqBotAdminKey`): the value is `1`, `SET EX` 2 minutes (`memberReqBotAdminTTL`), written only when the bot's own
  `getChatMember(channel, bot)` answered administrator or creator. The settings page's status line and an unanswerable
  member lookup read it (the breach gate below does not, see SEC-03); a not-administrator is cached only as the channel-level `cna` fact below and an unknown status is never
  cached, so `ba` bounds how long a demoted bot is still read as an administrator by the settings page's status line and
  by an unanswerable member lookup, but never by the breach gate: that reads the standing fresh (SEC-03, below). A `Fresh`
  read bypasses it and drops a stale one on a definite not-administrator.
- `xenobot:memberreq:cna:<channel>` is the channel-level "the bot is not an administrator of this channel" fact
  (`memberReqChanNotAdminKey`, WR-01): the value is the fixed marker `1`, `SET EX` 60 seconds (`memberReqChanNotAdminTTL`),
  keyed by the channel ID alone, never by a user, and never a verdict about a member or a breach. The bot-status flight
  (`memberReqBotChannelStatus`) writes it whenever the bot's own `getChatMember(channel, bot)` establishes a definite
  not-administrator (a member, restricted, left or kicked status, or a Telegram 400 or 403 by `cache.IsBotGoneError`, the
  classifier of the `ba` key), whether the question came from a breach candidate (the D-22 gate), from an unanswerable member
  lookup (the punishing path asks the bot's standing too, once per channel per flight, and stays unknown for that one call;
  only a `Classify` caller reads it as inert) or from the settings page's fresh read. A 429, a shed, a 5xx, a transport
  error, a timeout and a null or unrecognised answer are still unknown and write nothing. It is read in two places: at the top
  of `memberReqChannelRule`, once the link is known, where a set key makes the rule inert at once with no Telegram call (never
  a breach, never an unknown), and in the watcher's cached read (`memberReqLookupCached`), where it makes the channel part
  satisfied so no job starts. A definite administrator answer deletes it, and a `Fresh` lookup ("I fixed it", the page)
  bypasses it. This amends D-24 for this one channel-level fact only: D-24's rule that no verdict about a user is ever
  cached (a missing photo, a missing subscription, an unknown answer) stands. It bounds the cost of a group linked to a
  channel the bot cannot read (below): after the first message the group costs one `getChatMember` of the bot per channel
  per minute, not a runner job and paced calls per message. It sits in the `xenobot:memberreq:*` family, outside the cache
  prefix.
- `xenobot:memberreq:nv:<verdict key hash>` is the AI spam-name rule's verdict cache (`memberreq_ai.go`, `memberReqAIVerdictKey`):
  the value is the spam probability as a decimal string (`memberReqAIParseProbability` is the one place it is parsed: a
  finite number from 0 to 1, else a miss, `math.IsNaN` and `math.IsInf` before the range test), `SET EX` 24 hours
  (`memberReqAIVerdictTTL`), written by the flight only after a definite answer, a pass and a breach alike and never an
  unknown, so a retuned bar applies to cached verdicts at once. The key is the first 16 bytes of the SHA-256 of the prompt
  version tag `mrv1`, the model and the names hash (`namecanon.VerdictKey`), so a model change or a changed instruction never
  serves an old verdict; it holds a hash and a probability and never a name, and it sits outside the `xenobot:cache:` prefix, so
  `CLEAR_CACHE_ON_STARTUP` keeps it. It amends Phase 14's "positive only" rule for this one string-level fact: a verdict about
  a member is still never cached, only one about a string of names.
- `xenobot:memberreq:nm:<chat>:<user>` is the AI spam-name rule's per-chat baseline (`memberreq_ai.go`, `memberReqAIBaselineKey`): the names hash
  (32 hex characters, never a name) of the names the bot last accepted for this member in this chat, `SET EX` 180 days
  (`memberReqAIBaselineTTL`; the marker below keeps `memberReqAIStateTTL`, 30 days). The TTL is absolute and nothing
  refreshes it (the watcher is read-only and an equal baseline is a no-write pass), so a member dormant for over 180 days
  is first-sighted again and baselined with no call, whatever names they carry then (accepted, the same D-02 limit as an
  established member who was in the group when the rule was switched on; Phase 15 review WR-02 raised it from 30 days,
  which reopened that hole for every member every month). The key is scoped per chat so a pass accepted under a permissive chat's AI bar never exempts the account in a stricter chat (Phase 28 review WR-04). Only the rule writes it, never the watcher:
  `SET NX` for an established member's first sighting (which makes no call), and overwritten by every definite pass together
  with the deletion of the marker below, in one transaction. A baseline that differs from the current names hash is a rename
  and is judged. It sits outside the `xenobot:cache:` prefix, so `CLEAR_CACHE_ON_STARTUP` keeps it; Redis only.
- `xenobot:memberreq:nu:<chat>:<user>` is the AI spam-name rule's new-member marker (`memberReqAIMarkerKey`): the value is the
  digit `1`, `SET EX` 30 days. A membership belongs to a group, so the key has the chat. The join entry sets it before its
  Check-on-join branch while the rule is live (`memberReqAIMarkJoin`, whatever the raid settings and Check on join say), and
  the rule sets it on every breach, also one read from the verdict cache; every definite pass deletes it together with
  `nm = h`, and an unknown writes nothing. It exists because "no baseline" is two different members: an established one the
  rule has never seen, and a new joiner whose join call was unanswered. Without the marker that joiner would be baselined at
  their first message and never judged, and a baseline that expired during a long hold would launder a member whose names were
  judged spam (a breach keeps the marker, so the member is judged again instead). Like `nm` it is Redis only, outside the
  cache prefix and kept by `CLEAR_CACHE_ON_STARTUP`. The pass key never stands in for the AI positive.
- `xenobot:memberreq:aib:u:<user>:<yyyymmddhh>`, `xenobot:memberreq:aib:c:<chat>:<yyyymmddhh>` and `xenobot:memberreq:aib:g:<yyyymmddhh>`
  are the AI spam-name check's hourly budgets (`memberreq_ai_budget.go`): 5 provider calls per account (fleet-wide: a name
  belongs to the account, not to a group, and renaming is the attack), 100 per group and 400 in all
  (`memberReqAIUserHourlyBudget`, `memberReqAIChatHourlyBudget`, `memberReqAIGlobalHourlyBudget`, package variables only so a
  test can shrink them). Each unit is one `INCR` plus a 2 hour expiry in one transaction through the stateless
  `raidAIBudgetTake` (the seam `memberReqAITake`) on the UTC hour of `raidNow` (`raidAIHourStamp`). `memberReqAIReserve` takes
  the account's unit first, then the group's, then the fleet's, and a refusal or an error stops the chain, so an account over
  its own budget spends neither shared unit and a group over its own never spends the fleet's. The unit is reserved before the
  call, so a failed call still spends it. A verdict served from the cache is answered before any budget and spends none. A
  used-up allowance and a Redis error on a counter (and no Redis client) are both sticky unknowns (WR-03: states of the
  system, not faults of one answer): either way no call is made, never an unbounded one. The family is the name check's own, separate from the raid image budgets (`xenobot:raid:*`): a name burst never
  spends the image allowance and the reverse, and only the stateless helpers are shared. Every key is used in single-key
  commands, so there is no hash tag; they sit in the `xenobot:memberreq:*` family, outside the cache prefix, so
  `CLEAR_CACHE_ON_STARTUP` keeps them.
- `xenobot:memberreq:lkp:pace:next` and `xenobot:memberreq:lkp:pace:block` are the fleet-wide pacing of photo and channel
  lookups (`memberReqLookupPaced`, `memberReqLookupPacer`, built from `memberReqLookupPacerOptions`): the staff pacer's
  slot-plus-block design (`ratelimit.NewTelegramPacer`) with Interval 100 ms, MaxRetries 1 and MaxWait 5 s. A slot, or a
  shared block after a 429, more than 5 s away is shed as unknown with no Telegram request and no slot taken. The keys are
  separate from `xenobot:memberreq:pace:*`, so a burst of lookups never delays a mute notice, and only lookups use them: the
  settings page and "I fixed it" go through the same lookup layer, while the live `getChatMember`, a punishment, a notice
  and a delete stay on the requirement pacer.
- The lookup flights (`memberReqFlight` over the generic `memberReqFlightValue`, `memberReqLookupFlight`, a
  `singleflight.Group`) make every concurrent lookup of one key one Telegram call: the key is `p:<user>` for the photo,
  `l:<chat>` for a group's linked channel, `s:<channel>:<user>` for a subscription and `b:<channel>` for the bot's status in
  a channel (the families differ, because their values have different types). A Fresh lookup (`mode.Fresh`: "I fixed it",
  the channel screen's reads) uses the same key behind an `f:` prefix (`memberReqFlightKey`), so a Fresh caller never joins
  a running non-Fresh flight, which can answer from a stale positive cache read, and a non-Fresh caller never joins a Fresh
  one, while a hundred callers of one mode still make one request (`TestMemberReqLookupFlightsKeepModesApart`). Every
  non-Fresh flight (the photo, the link, the subscription and the bot's status) reads its cache once more inside the
  flight, so a caller that missed the cache just before the previous flight wrote it makes no second request
  (`TestMemberReqFlightsReadCacheAgain`). The flight
  function runs the paced call and the cache write on a context derived from `memberReqContext()` and bounded by
  `memberReqLookupFlightTimeout` (15 s), never from a caller, so `StopMemberReqJobs` ends every flight and one caller's
  short deadline never cancels a lookup that others share; every caller waits with `select` on its own deadline and gets
  unknown (no value) when it runs out. A lookup returns a `memberReqVerdict` whose zero value is `memberReqUnknown`, so a
  missing verdict, a recovered panic and a shed all do nothing; only `memberReqBreach` can lead to a punishment. The AI row
  adds the family `n:<verdict key hash>`, so every concurrent judgement of one string of names is one provider call, and,
  unlike the lookups above, it ignores `mode.Fresh` and `mode.Classify` (the AI row answers from the cache whatever the mode).
- `xenobot:memberreq:warned:<chat>:<user>` is the recorded-warn note of the member requirements executor
  (`memberreq_warned.go`, WR-01): the value is the decimal ID of the hold whose warn was just stored, `SET EX` for
  `memberreq.StaleClaim` plus 7 days (`memberReqWarnedGrace`, because the reclaim comes at the member's next violating
  message, which can be days later, Q6), written inside the warn lock before the hold is marked
  punished and deleted once the mark landed, so it survives only when the mark failed three times (or the process stopped
  between the two). `memberReqAdoptRecordedWarn` reads it when a stale pending Warn hold is reclaimed for another Warn and
  compares the value with the hold's ID, so a note an earlier episode left never matches a later hold. Redis only and best
  effort (no Redis or a Redis error is "no note", so the reclaim warns again, accepted); it sits in the `xenobot:memberreq:*`
  family, so `CLEAR_CACHE_ON_STARTUP` keeps it.
- `chat_requirement_holds` (same migration) is one member's requirement episode in one chat, unique on `(chat_id, user_id)`
  (`uk_chat_requirement_holds_chat_user`): both the latch that makes a violation punished once across replicas and the
  record of a mute the bot placed. `memberreq.ClaimHold` is one `INSERT ... ON CONFLICT DO NOTHING` and only the caller whose
  insert landed (`RowsAffected == 1`) acts; a pending hold (not yet confirmed punished) older than `memberreq.StaleClaim`
  (2 minutes) is taken over by `ReclaimStaleHold`, one conditional update with one winner. The other operations (mark
  punished, notice ID, welcome held, backoff, revert to pending, take by ID with `DELETE ... RETURNING`, restore, the clean
  predicate, clear all, take before a join) are fresh database statements too. The hold is read fresh, never cached (so no
  `DeleteCache` applies), never touches Redis and works without it, and is never part of backup, export, import or reset.
  A detected leave (`leftMember`) deletes every hold of the member in the chat (`ClearHolds`); a rejoin deletes only the
  holds created before the join's own date (`TakeHoldsBefore`) and lifts a live marker mute of a mute hold first, punished or
  still pending (WR-03: the restrict may have taken effect before the hold was marked; restoring the hold on failure), and a leave that Telegram does not report (restricted to restricted) is settled the same
  way at the rejoin, never by deleting a mute hold at the leave.
- `chat_delete_rules` (migration 20261110120000, with `scheduled_deletions` below) is one chat's delay for one kind of
  message, one row per `(chat_id, kind)`: `kind` is `service:<type>`, `bot:<kind>` or one of the three `member:*` kinds of
  Phase 17 (`xenobot/db/deletion/kinds.go`, 20 kinds, validated in Go by `deletion.ValidKind` and never by a CHECK, so a later
  type needs no migration) and `delay_secs` is 0
  for "delete now" and 1..86400 for "delete after N seconds" under the named CHECK `chk_chat_delete_rules_delay` (0..86400).
  The delay a rule may store is checked by value per kind by `deletion.ValidateRuleDelay`, called by `SetRule` and by the
  menu's `applyDeleteRule` before any write (a refusal is `ErrDelayOutOfRange`): `member:commands` accepts 0 only (a stored
  0 means On), `member:edited` 30, 60, 300, 900 or 3600 (the grace in seconds) and `member:selfdestruct` 60, 300, 600, 3600,
  21600 or 86400, while a service or bot kind keeps 0..86400, so a database edit cannot create a grace no page offers. A
  stored value a rule does not accept is treated as Off by that rule's reader (the readers of the command, edit and
  self-destruct rules rely on this; `deletion.NeedsDeleteRight` is true for a service or member kind and false for a bot
  kind, which needs no delete right).
  A chat with no row for a kind means Keep (Off for a bot kind), and a read creates nothing. It is read through
  `cache.GetFromCacheOrLoad` under `cache.CacheKey("delete_rules", chat)` (`deletion.GetRules`, one `Rules` struct whose
  `Delays` map holds only the kinds that have a row: a stored 0 is present, an absent kind has no rule; `GetRulesFresh` is
  the same query without the cache), the key `delete_rules:*` is listed in `skipLocal` (the watcher and every send site
  read it, so a rule switched off must stop acting on every replica at the next message), and every write drops it
  (`SetRule` is a column-targeted `INSERT ... ON CONFLICT (chat_id, kind) DO UPDATE` of `delay_secs` and `updated_at`, a Go 0
  written, the kind and the range checked before any write; `RemoveRule` deletes the row and, in the same transaction, the
  chat's PENDING `scheduled_deletions` rows of exactly that kind, WR-03). Switching a rule off stops what was already queued
  too: `dropPendingKindsTx` matches the kind exactly (never a prefix), leaves `acting` rows to the worker that claimed them
  and never touches another chat or another kind, and a change of delay or a Now or After choice drops nothing. The model
  carries no `default:` tag. The `service:new_chat_members` and `service:left_chat_member` rows only hold the delay: whether those two kinds act at
  all is the shared `/cleanservice` flag (`greetings.clean_service_settings`), written together with the rows in ONE
  transaction by `deletion.ApplyJoinLeftRule` (Keep: flag false, both rows removed and the pending queue rows of both kinds dropped; Now: flag true and this kind's
  row removed; After N: flag true and this kind's row upserted) and, for the `/cleanservice` command, by
  `deletion.ApplyCleanServiceFlag` (the flag on or off and BOTH rows removed, so a stale delay never comes back; off also
  drops the pending queue rows of both kinds in the same transaction, on drops none); both
  drop the `greetings` and `delete_rules` keys after the commit, and `greetings.SetCleanServiceTx` guarantees the chat and
  greetings rows and writes the flag with a column-targeted update (the column's `default:false` tag would swallow a Go
  false on a plain Create). The table is never part of backup, export, import or reset
  (`TestDeletionTablesStayOutOfBackup`).
- `scheduled_deletions` (same migration) is the durable queue of messages waiting to be deleted: `id`, `chat_id`,
  `message_id`, `kind`, `sent_at` (the message's own date, which the worker uses to drop a row Telegram can no longer
  delete) and `delete_at` (`sent_at` plus the delay), `state` (`pending` or `acting` under `chk_scheduled_deletions_state`),
  `claim_token`, `claimed_at`, `attempts` (`chk_scheduled_deletions_attempts`) and `created_at`, unique on `(chat_id,
  message_id)` (`uk_scheduled_deletions_message`), with the partial indexes `idx_scheduled_deletions_due` (`delete_at` where
  pending) and `idx_scheduled_deletions_acting` (`claimed_at` where acting). Times are stored as UTC at second precision
  (SQLite compares them as text). `deletion.Schedule` is the writer of every queue row but the self-destruct batch's (`ScheduleBatch`, below): it validates the kind, the delay and the IDs (a chat ID
  that is not negative is `ErrInvalidEntry` before any read, so a private chat is never queued, whatever a caller checked),
  refuses a Staff Group chat after a fresh `staff.GetStaffGroupFresh` read (a read error writes nothing) and upserts so that
  scheduling one message twice keeps the earlier `delete_at` (`LEAST(scheduled_deletions.delete_at, EXCLUDED.delete_at)` on
  PostgreSQL, `MIN(scheduled_deletions.delete_at, excluded.delete_at)` on SQLite, the table-qualified column being
  required because an unqualified one is ambiguous on PostgreSQL) and never rewrites the kind or `sent_at`. `ClaimDue`
  claims due pending rows with one conditional `UPDATE` (state acting, a `crypto/rand` token, `claimed_at`, re-checking
  `state = 'pending'`) and reads them back by token, so among concurrent callers each row has one winner; `Complete` and
  `Release` touch only rows that still carry the caller's token (a late completion of a stale claim removes nothing, and an
  empty token is refused), a counted `Release` adds an attempt and moves `delete_at` to the retry time the caller passes (UTC,
  whole seconds, a Go-computed time so SQLite and PostgreSQL run one statement; a counted release with no retry time is
  `ErrInvalidRetryAt`), the third counted `Release` deletes the row instead, an uncounted `Release` (a 429, a shutdown) leaves
  `delete_at` alone, and `ReleaseStale` returns old acting rows to pending with no attempt. A queue entry's delay is checked
  by `deletion.ValidateEntryDelay` in `Schedule` and `ScheduleBatch` (a `member:commands` or `member:edited` entry takes 0
  only, being the due-now fallback of an inline delete; `member:selfdestruct` the six presets; other kinds 0..86400).
  `deletion.ScheduleBatch` writes self-destruct entries in multi-row statements of at most `ScheduleBatchMax` (100) rows
  after merging entries of one `(chat, message)` to the earliest time in Go, because one PostgreSQL statement cannot touch a
  key twice (error 21000), sorted by `(chat, message)` so concurrent batches lock rows in one order, with the same
  table-qualified earliest-wins update as `Schedule`; it validates every entry before any write and refuses a Staff Group
  with one fresh read per distinct chat (a Staff Group chat's entries are dropped, a failed read drops that chat's entries
  and is returned while other chats are written). `deletion.CountPending` is the exact count of a chat's queued rows of one
  kind bounded by a limit (`SELECT count(*) FROM (SELECT 1 ... LIMIT n)`, served by `uk_scheduled_deletions_message`) and
  `deletion.DropPendingMessage` deletes the one pending row of a `(chat, message, kind)` and
  `deletion.DropPendingMessageAnyKind` every pending row of a `(chat, message)`, whatever its kind (the pin drop); no
  migration was added for them.
  The queue is read and written only through fresh queries, so no `DeleteCache` applies, and it is
  never part of backup, export, import or reset. The worker (`deletion_worker.go`) claims at most 1000 due rows per cycle
  (`deletionBatch`) and screens the claimed member:selfdestruct rows against the chat's current rule, releases claims older than 2 minutes (`deletionStaleClaim`) without counting an attempt, ends a cycle
  90 s after its claim (`deletionCycleGuard`, under the stale release, so a live cycle's rows are never handed to a second
  replica: what it has not finished is released free before it returns), drops a row whose `sent_at` is more than 47 hours
  old (`deletionDropAge`) with no call, and gives a row three counted tries (`deletionMaxAttempts`, a 5xx, a transport error or a per-call timeout; a 429
  and a shutdown cost none) spaced by `deletionRetryBackoff` (60 s, WR-02): a counted failure moves the row's `delete_at` to
  the cycle clock (`deletionNow()`) plus the backoff, so the tries are not re-claimed on consecutive 1 s ticks and a few
  seconds of Telegram trouble no longer drops a row (the 47 hour drop still bounds a row's life).
- `xenobot:delete:pace:next` and `xenobot:delete:pace:block` are the fleet-wide Telegram pacing of the deletion code
  (`deletionPaced`, `deletionPacer`: 100 ms, 3 retries, 60 s): the staff pacer's slot-plus-block design with its own keys, so
  deletions, member requirements, lockdown and staff fan-outs each keep their own budget (`TestDeletionPacerIsIndependent`).
- `xenobot:fed:pace:next` and `xenobot:fed:pace:block` are the fleet-wide Telegram pacing of the federation fan-out
  (`fedPaced`, `fedPacer`: 100 ms, 3 retries, 60 s, each call bounded by `fedCallTimeout`, 10 s): every ban of
  `applyActiveFban` and every unban of `applyActiveUnfban` goes through it, with its own keys so an `/fban` across many
  groups spends no other budget. A failed group is logged at Warn by chat and user ID, and `runFedFanout` follows the
  federation notice (owner and log chat, as `notifyFedAction` sends it) with `<FBAN|UNFBAN> <id>: N of M groups failed`
  whenever any group failed. A database error removing an fban answers `common_settings_save_failed`, and only a missing
  ban answers `feds_unfban_not_banned`. The fan-out is a recover-protected goroutine with no shutdown drain (a restart cuts
  it off, accepted). They sit outside the `xenobot:cache:` prefix, so `CLEAR_CACHE_ON_STARTUP` keeps them.
- `xenobot:pmcopy:pace:next` and `xenobot:pmcopy:pace:block` are the fleet-wide Telegram pacing of the private copies of event
  messages (`pmCopyPaced`, `pmCopyPacer` built from `pmCopyPacerOptions`: 200 ms, 1 retry, 15 s, each call bounded by
  `pmCopyCallTimeout`, 10 s): every Telegram call of a private copy job goes through it and nothing else uses the keys, so
  copies take at most five sends a second and a burst never delays a punishment, a group reply or another pacer's work; a
  slot more than 15 s away fails at once with no request. They sit outside the `xenobot:cache:` prefix, so
  `CLEAR_CACHE_ON_STARTUP` keeps them.
- `xenobot:pmcopy:{<chat>}:cap:<unix minute>` is the per-group cap of the private copies of automatic events and of replies an
  automatic rule raised (`eventPMOffer.ByRule`) (`pmCopyCapKey`,
  `pmCopyCapAllow`, D-17): a counter of one fixed minute (`pmCopyNow().Unix()/60`), the chat ID a hash tag, `INCR` and
  `EXPIRE 120` in one transaction under `raidRedisTimeout`, at most `pmCopyAutoCapPerMinute` (10) copies a group a minute.
  Only the job of an event whose spec is `Automatic`, or of a rule-raised reply (`ByRule`), reads it; manual events are never
  counted (the pool and the pacer bound them). It fails closed: with no Redis client or on any Redis error an automatic copy is not sent. It sits outside the
  `xenobot:cache:` prefix, so `CLEAR_CACHE_ON_STARTUP` keeps it.
- `xenobot:pmcopy:det:<token>` is the Details record of a private copy that was not delivered (`pmCopyDetailsKey`, plan 22-06,
  D-19): the JSON of `pmCopyDetailsRecord` (`u` the punished user's ID, `c` the chat ID, `e` the event, `t` the text, `f` the
  file ID, `y` the media type, `b` the URL button rows: the copy exactly as the job tried to send it, never naming the Staff
  Group or another group), `SET NX` for `pmCopyDetailsTTL` (48 h, longer than the 24 h Bot messages cap, so it outlives every
  group message that can carry its button) under `raidRedisTimeout`. The token is 16 bytes of `crypto/rand` in unpadded
  base64url (22 characters, `pmCopyNewToken`), never derived from an ID, and never logged. It is written only by a job that did
  not deliver its copy with the group's Details option on (`pmCopyAddDetails`) and read only by the `pmcopy_` deep link
  (`pmCopyDetailsGet`); a view deletes nothing. Redis only (no Redis, no record and no button); it sits outside the
  `xenobot:cache:` prefix, so `CLEAR_CACHE_ON_STARTUP` keeps it.
- `xenobot:settings:copy:<token>` is the one-time confirmation card token of the private Copy Settings page (`settings_copy.go`,
  Phase 29 plan 29-05, TUNE-09): JSON of `settingsCopyCardRecord` (`u` user ID, `s` source chat ID, `t` target chat ID), written on
  `ck` via `SET NX` with TTL `settingsCardLifetime` (5 minutes) using a 12-byte `crypto/rand` unpadded base64url token (16 chars,
  96-bit entropy, never logged). On `cy`, the handler peeks the record with `GET` to verify `u == presser.Id && s == sourceChatID`
  (so a wrong-user or wrong-source callback answers `common_callback_invalid_request` without burning the real owner's card), re-runs
  live dual-group verification, and then atomically consumes the key via a 2-line Lua `GET` + `DEL` script (`settingsCopyConsumeScript`)
  before executing `applyCopySettings`. It fails closed (`settings_copy_unavailable` when Redis is nil, `settings_card_expired` on
  missing/expired/replayed tokens) and sits outside the `xenobot:cache:` prefix so `CLEAR_CACHE_ON_STARTUP` keeps it.
- `xenobot:settings:backup:import:<token>` and `xenobot:settings:backup:reset:<token>` are the cross-replica one-time confirmation card
  tokens of the private Backup settings page (`xenobot/modules/backup.go`, `xenobot/modules/settings_backup.go`, Phase 30 plans 30-03 &
  30-04, BKP-02, BKP-03, `P30-01`): JSON of `settingsBackupImportRecord` (`u` user ID, `c` chat ID, `m` modules, `b` parsed
  `*backup.BackupFormat`, capped at 2 MiB `maxSettingsBackupRedisBytes` and decoded with `json.Decoder.UseNumber()` to preserve
  64-bit integer IDs) and `settingsBackupResetRecord` (`u`, `c`, `m`), written via `SET NX` with TTL `settingsCardLifetime` (5 minutes)
  using 12-byte `crypto/rand` unpadded base64url tokens (16 chars, 96-bit entropy, never logged). On `bj` / `bu`, the handler peeks the
  record with `GET` to verify `u == presser.Id && c == groupID` (so wrong-user or wrong-chat presses answer
  `common_callback_invalid_request` without burning the real owner's card), re-verifies fresh non-Staff-Group status, then takes
  `AcquireImport` / `AcquireReset` (a refusal keeps the card) and only then atomically consumes the key via `settingsCopyConsumeScript`
  (Lua `GET` + `DEL`) before applying the import or reset. Both fail closed (`settings_bkp_unavailable` when Redis is nil, `settings_card_expired` on
  missing/expired/replayed tokens) and sit outside the `xenobot:cache:` prefix so `CLEAR_CACHE_ON_STARTUP` keeps them.
- `xenobot:aispam:notice:{<chat>}:u:<user>` and `xenobot:aispam:notice:{<chat>}:m:<unix minute>` are the caps of the AI spam notice
  (`aispam_notice.go`, Phase 24, EVT-05, D-22): one Lua script (`aispamNoticeScript`, under `raidRedisTimeout`, the chat ID a
  hash tag) sets the member latch with `SET NX EX 300` (`aispamNoticeUserWindow`, 5 minutes) and answers no when it was already
  set, else `INCR`s the minute's counter with `EXPIRE 120` and answers yes while it is at most `aispamNoticePerMinute` (3; the
  minute is `aispamNoticeNow().Unix()/60`). The member latch is spent even when the minute is full, so that member stays quiet
  for the window (the quiet direction). `aispamNoticeAllow` is the notice site's `Admit` and fails closed: no Redis client
  (`aispamNoticeRedisClient`, `raidRedis` by default), a Redis error or a refusal posts nothing and offers no private copy. The
  engine asks it only when the notice or its private copy is on, so a group that never turned the notice on spends no Redis
  command on it. `xenobot:aispam:notice:pace:next` and `xenobot:aispam:notice:pace:block` are the notice's own fleet pacer
  (`aispamNoticePaced`, `aispamNoticePacer` built from `aispamNoticePacerOptions`: 200 ms, 1 retry, `MaxWait` 2 s, each pacer
  wait bounded by 10 s and derived from `aispamContext()`; the two sends take no context, so the request itself is bounded by
  the HTTP client's 30 s timeout, as for the private copy job), so a wave of notices spends no other pacer's slots and a blocked pacer
  fails the notice at once. All of them sit outside the `xenobot:cache:` prefix, so `CLEAR_CACHE_ON_STARTUP` keeps them.
- `xenobot:delete:norights:<chat>` is the 10 minute negative latch of a chat the bot cannot act in (`deletionLatchKey`,
  `deletionLatched`, `deletionSetLatch`, `deletionLatchTTL`), outside the `xenobot:cache:` prefix so `CLEAR_CACHE_ON_STARTUP`
  keeps it. Its value is the scope: `gone` (the bot is not in the chat, was kicked, or the chat is gone or was upgraded: stops
  every kind, set from the classifier, overwriting) or `service` (stops every kind that needs the right to delete other people's messages, the `service:*` and the `member:*`
  kinds, `deletion.NeedsDeleteRight`, and never a `bot:*` kind; Phase 17 widened its meaning from service kinds only, the stored
  value and the key are unchanged; set only after a live right check, `SET NX`, so it never downgrades `gone`). A
  message-level answer (`message to delete not found`, `message can't be deleted`) never sets a latch by itself, because a
  plain-member bot can still delete its own messages; for a `service:*` or `member:*` kind it only leads to the live right
  check (below), and only that check's `cannot` answer sets the `service` scope. No Redis and
  a Redis error read as "not latched": the latch only saves calls.
- `xenobot:delete:chk:<chat>` is the guard of the inline latch decision (`deletionCheckKey`, `deletionTakeCheck`,
  `deletionCheckTTL`, SEC-02): `SET NX EX 600` with the value `1`, taken after an inline `service:*` or `member:*` delete was refused with a
  message-level answer, so the live right check (`deletionDecideServiceLatch`) of a chat runs at most once per chat per 10
  minutes across replicas. It sits in the `xenobot:delete:*` family, outside the `xenobot:cache:` prefix, so `CLEAR_CACHE_ON_STARTUP`
  keeps it. No Redis, a Redis error and a lost `SET NX` all mean no guard and no check (the latch only saves calls, so this
  fails quiet and never loops); the key is taken whether the check then says can, cannot or unknown, so an unknown answer
  (a 429, a 5xx, a timeout) also waits out the 10 minutes before the next try. A bot kind never takes it.
- The same migration adds the Phase 12 message columns: `greetings.welcome_media_below`, `goodbye_media_below` and
  `welcome_once` (the Media under text switches and Greet once), and `rules.file_id` (empty for no media), `media_type`
  (0 means no media), `btns` (the rules message's URL buttons, jsonb, `'[]'`) and `media_below`. Every column is
  `NOT NULL DEFAULT` its zero value, so a row saved before it reads exactly as it did, and the Go models
  (`WelcomeSettings.MediaBelow` and `Once`, `GoodbyeSettings.MediaBelow`, `RulesSettings.FileID`, `MediaType`, `Buttons`
  and `MediaBelow`) carry no `default:` tag on any boolean. They travel in backup JSON through their model tags
  (`media_below`, `once`, `file_id`, `media_type`, `btns`); an export made before the migration has none of those keys and
  imports as zeros, the old behaviour (`TestOldGreetingsExportDecodesToZeros`). `RulesSettings.HasContent` (a non-blank
  text, a file ID or at least one button) is the one test of "Rules is set".
- A backup never carries what belongs to the source group alone (`xenobot/db/backup`, quick task 261117-w4n). The IDs of
  the last welcome and goodbye (`welcome_last_msg_id`, `goodbye_last_msg_id`) are left out of an export and stored as 0 by
  an import (`dropGreetingMessageIDs`), so "Delete last" in the target never deletes one of its own messages. An import
  never links a log channel: `importLogChannels` applies the six category flags to the target's own log channel when it
  has one and otherwise writes nothing and sets `ImportReport.LogChannelSkipped`; a backup with no log channel leaves the
  target's link alone (`/reset` still clears it). Imported filters, blacklist words and notes get the commands' checks
  (`content.KeywordTooBroad`, at most `content.ListKeywordMaxRunes` code points, `content.NoteNameInvalid`, every button
  link `content.ValidButtonURL`), are stored lower-cased, a repeat after lower-casing keeps the first, and every entry left
  out is counted in `ImportReport.Skipped`. Imported reactions get the Reactions page's limits too (DB-06): the keyword
  trimmed and lower-cased, at most `reactions.MaxKeywordRunes` (100) code points, an emoji of `reactions.SupportedEmoji` after
  U+FE0F is stripped (the set lives in `xenobot/db/reactions`, which `xenobot/modules` reads as `supportedReactionEmoji`, because
  backup cannot import modules), the first row of each keyword and at most `reactions.MaxPerChat` (100) rows; approvals, locks
  and disabled commands keep the first row of each unique key (user, lock type, command), so a repeat no longer aborts the whole
  import; every row left out is counted. A disabled-command row whose `disabled` key is omitted (the export omits it exactly when
  false) imports as not disabled, and `disabling.DisableCMD` sets `disabled = true` on an existing row (`ON CONFLICT DO UPDATE`),
  so `/disable` works on it (`TestImportReactionsTakeTheCommandsLimits`, `TestImportDropsDuplicateKeys`,
  `TestDisableAfterImportOfAnEnabledRow`, `TestDisableCommandFlipsAStoredFalseRow`). `ImportChatDataReport` returns the report and the `/import` confirmation
  adds `backup_import_skipped_entries` and `backup_import_log_skipped` to its success message
  (`TestGreetingsBackupDropsLastMessageIDs`, `TestImportNeverTakesTheLogChannel`, `TestImportSkipsInvalidListEntries`,
  `TestBackupConfirmImportReportsWhatItLeftOut`). The warns export (Phase 26 plan 26-06, D-37, `exportedWarns`) carries what
  counts: with the group's warn expiry on, each member's `num_warns`, reasons and times come from `Counted(expiry, time.Now())`, a
  member with no counted warn is left out, and the times travel only when the row stores one per warn; with expiry off every row is
  exported as stored and without its times, so a group that sets no expiry keeps the export it had before warn times existed
  (`TestLegacyPunishmentExport`, whose rows now store times, passes unchanged). The durations and the expiry travel through their
  model tags (`warn_mode_secs`, `warn_expiry_days`, `action_secs`, all `omitempty`). An import sanitises them and never refuses a file
  over them (`sanitizeImportedWarnSettings`, `sanitizeImportedAntiflood`, used by both the antiflood and the admin module,
  `sanitizeImportedBlacklist`): a duration is kept only when it is a valid duration (`models.PunishDurationValid`) of a timed action
  (`tmute`, `tban`), else 0, so a timed action with no duration stays inert and a plain action keeps none; an expiry outside 0 to 365 is
  stored as 0 (off). A member's warn times are kept only when there is one per warn, each positive, non-decreasing and at most one
  minute in the future (`sanitizeImportedWarnTimes`); otherwise they are dropped and the row is dated at the import (`updated_at` now),
  so its warns count from the import and a tampered time can neither expire a warn early nor keep one forever. An old file with none of
  the new keys imports them as zeros (`TestImportSanitizesPunishmentSettings`, `TestWarnsExportCountsWhatCounts`,
  `TestAllModulesRoundTripEveryMeaningfulField`).
- `chat_timezones` (migration 20261118120000) is one chat's choice of zone for the times the bot shows: `chat_id` primary
  key, `tz` (an IANA name such as `Europe/Kyiv`, or a fixed offset stored as `UTC+hh:mm`, `chk_chat_timezones_tz` 1..64
  characters), `updated_by`, `updated_at`. A chat without a row uses the bot-wide default (`DEFAULT_TIMEZONE`, default
  `Europe/Kyiv`; an invalid name stops startup). It is read through `cache.GetFromCacheOrLoad` under
  `cache.CacheKey("chat_tz", chat)` (`timezone.Get`, which creates nothing and returns its error; `GetFresh` is the same
  query without the cache), and `timezone.Set` (one column-targeted upsert) and `timezone.Remove` drop the key. The key is
  not in `skipLocal`: another replica showing the old zone for up to `CACHE_LOCAL_TTL` is accepted. It is never part of
  backup, export, import or reset. `chatClock(ctx, chat)` (`chat_clock.go`) is the one reader (the row, else the default; a
  failed read falls back to the default and logs once per process) and `formatChatTime(t, loc, layout)` the one formatter,
  which appends the zone's short label (`14:05 (UTC+2)`, following daylight saving time). Which zone: a message about a
  group in that group, its log channel or its settings menu uses the group's; the Staff Group panel, history and action
  cards use the Staff Group's; a lockdown alert copy uses its destination's (`lockdownSlotClock`: the Staff Group's for a
  Staff Group copy, the locked group's for the log channel copy), and the stored `body` keeps the time it was posted
  with. Log lines, file names, Redis hour stamps, stored values and the fban export's RFC 3339 dates stay UTC.
- The conversation feature's Redis keys (`xenobot:chat:*`, outside the `xenobot:cache:` prefix, so `CLEAR_CACHE_ON_STARTUP` keeps
  them; the chat ID is a hash tag): `xenobot:chat:{<chat>}:h` is the rolling transcript (`chat_history.go`), a list of compact JSON
  entries (`r` role, `n` first name, `t` text cut to 600 runes, `m` message ID, `at` unix time), the newest 12, 2 hours after the
  last line, written in one transaction with the reply's ID only after a reply was sent; `xenobot:chat:{<chat>}:mine` is a sorted set
  of the message IDs the feature sent (answers and canned refusals), scored by the ID, the newest 200, 24 hours, and decides "a
  reply to a conversation message"; `xenobot:chat:{<chat>}:cd:<user>` the per-user cooldown (`SET NX EX 5`);
  `xenobot:chat:b:u:<chat>:<user>:<hour>`, `xenobot:chat:b:c:<chat>:<hour>` and `xenobot:chat:b:g:<hour>` the hourly budgets (single-key
  commands, no hash tag needed); `xenobot:chat:{<chat>}:said:<kind>` the gates of the canned lines; `xenobot:chat:pace:next` and
  `:block` the send pacer. This is the first place the bot keeps message text in Redis outside `/aispam`'s sender history: only
  what was addressed to the bot and the bot's replies, bounded, short-lived and disclosed on the settings page. Turning
  conversations off deletes the transcript and the `mine` set. Without Redis conversations are inert on that replica (one info
  line per process).
  `xenobot:chat:{<chat>}:log` (Quick 261125-0iq, extended Phase 34 CHAT-01/CHAT-04/CHAT-05; `chat_log.go`) is the group's message log: a sorted set scored by the Telegram
  message ID, its members compact JSON entries (`m` message ID, `u` user ID, `n` first name cleaned to 32 runes, `t` text or caption
  cleaned and cut to 400 runes, `k` the English media tag such as `[photo]`, `th` the forum topic thread ID, `e` the edited flag,
  `at` the original Telegram `msg.Date` Unix timestamp `chatLogEntry.At` with `json:"at,omitempty"`, never `time.Now()`), the
  newest `chatLogMax` (1000, a variable for tests), with a 7 day idle expiry renewed by every write. It is written only while the
  owner's Message log switch is on and the stored provider is configured, by two Lua scripts (`chatLogInsertScript`: replace any member
  at the message's own score, add, trim to the newest 1000, renew the expiry, so a redelivered update replaces instead of duplicating;
  `chatLogEditScript`: the same, but it writes nothing when no member sits at the score, so an edit of a message that was never logged
  or already left the ring inserts nothing, while `chatLogEdit` reads `chatLogEntryAt` to preserve any existing `At > 0`) and read
  with `ZCOUNT` of the score (`chatLogHas`: the members are JSON, so `ZSCORE`
  cannot be used), `ZRANGE ... BYSCORE` (`chatLogEntryAt` at one ID, `chatLogSince` from an ID, skipping entries that do not parse),
  and reverse thread-isolated scans (`chatLogRecentThread`, `chatLogRecent`, `chatLogSinceUser`, `chatLogSinceTime`, isolating queries
  strictly by `entry.Thread == threadID` and skipping legacy `entry.At <= 0` entries in `chatLogSinceTime`). Deleted messages are
  not tracked and stay in the ring; slash texts and service messages are not logged; the user ID is stored for telling two people of
  one name apart and is never sent to a provider. Turning the switch off deletes the key at once (`applyChatLog`); a message already
  past the switch check on another replica can still write once afterwards (accepted, the residual of a switch with no shared lock),
  and the key then expires after its idle time. A supergroup migration orphans the old chat's log (not migrated). Without Redis the log
  and the brief commands are inert on that replica. The brief commands add the keys `xenobot:chat:brief:cd:{<chat>}:<user>` (the
  cooldown), `xenobot:chat:brief:b:u:...`, `:c:...` and `:g:...` (the hourly budgets) and the canned-line gates
  `xenobot:chat:{<chat>}:said:brief_malfunction` and `:brief_allowance`; all sit outside the cache prefix.
- `chat_conversations` (migration 20261119120000, Phase 20; provider constraint widened by migration 20261126120000) is one group's conversation setting: `chat_id` primary key,
  `enabled` (no `default:` tag in the model, so a Go false is written), `provider` (`anthropic`, `google`, or `featherless`,
  `chk_chat_conversations_provider`), `audience` (0 everyone, 1 admins and approved members,
  `chk_chat_conversations_audience`), `updated_by`, `updated_at`, inline constraints and no foreign key. A chat without a
  row means off, anthropic, everyone. It is read through `cache.GetFromCacheOrLoad` under `cache.CacheKey("chat_conv",
  chat)` (`chatconv.Get`, which creates nothing and returns its error; `GetFresh` is the same query without the cache),
  and the prefix is listed in `skipLocal`, because switching conversations off must stop replies on every replica at the
  next message. `SetEnabled`, `SetProvider` and `SetAudience` are column-targeted upserts (`ON CONFLICT (chat_id) DO
  UPDATE` of their own column, `updated_by` and `updated_at`) that refuse a value outside the stored ones before any
  write and drop the key. It is never part of backup, export, import or reset, so a restored backup can never switch
  conversations on (`TestChatConversationsStayOutOfBackup`). The apply functions `applyChatEnabled`, `applyChatProvider`
  and `applyChatAudience` (`xenobot/modules/chat_settings.go`, write seam `chatConvWrites`, typed `chatApplyResult`) judge
  no person's rights; turning conversations off also deletes the chat's transcript `xenobot:chat:{<chat>}:h` and its set of
  the feature's message IDs `xenobot:chat:{<chat>}:mine` (best effort; a failed write deletes nothing). Migration
  20261125120000 (Quick 261125-0iq, two idempotent statements, `judge_to` with its named CHECK inline) adds two columns, both read
  through the same `chat_conv` key: `log_enabled` (`BOOLEAN NOT NULL DEFAULT FALSE`, the owner's Message log switch, in the model as
  `LogEnabled` with no `default:` tag and in `chatconv.Settings` as `LogEnabled` with msgpack tag `l`, so a value an older build cached
  decodes to off) and `judge_to` (`SMALLINT NOT NULL DEFAULT 0`, `chk_chat_conversations_judge_to` 0 to 2, the default destination of
  a `/judge` verdict: 0 the group, 1 the admin's private chat, 2 the linked Staff Group; in `chatconv.Settings` as `JudgeTo` with msgpack
  tag `j`, so an older cached value decodes to the group; constants `chatconv.JudgeToGroup`, `JudgeToPrivate`, `JudgeToStaff` and
  `ValidJudgeTo`). `chatconv.SetJudgeTo(ctx, chat, to, by)` refuses a value outside 0 to 2 with `ErrInvalidValue` before any write and is a
  column-targeted upsert of `judge_to` that drops the key; `applyChatJudgeTo(ctx, chat, to, by)` validates (`chatInvalidValue`), writes
  through the `chatConvWrites.JudgeTo` seam and reads back, judging no person's rights.
  `chatconv.SetLogEnabled` is a column-targeted upsert like the others and drops the key; `applyChatLog(ctx, chat, on, by)` writes it
  through the `chatConvWrites.LogEnabled` seam, judges no person's rights and, on a successful Off, deletes the chat's ring
  `xenobot:chat:{<chat>}:log` (`chatWipeLog`, best effort, no-op without Redis; `chatWipeMemory` and `chatWipeLog` share
  `chatWipeKeys`) and, since Phase 38, the chat's group lore (`chatLoreDeleteChat`), so Off can now fail after its write: a failed
  lore delete is `chatSaveFailed`; On deletes nothing. Since Phase 38 Conversations Off also deletes the chat's follow-ups and lore
  and Memories Off also deletes its follow-ups, each a failed save when the delete fails. Neither column is part of backup, export, import or reset.
- `chat_member_memories` (migration 20261203120000, Phase 36) holds the notes the conversation feature keeps about one member of one
  group: `chat_id` and `user_id` (primary key `pk_chat_member_memories` on both), `notes` (`TEXT NOT NULL`, the notes joined by new
  lines, `chk_chat_member_memories_notes` at most 2500 characters: 12 notes of 200 plus the separators) and `updated_at`, no foreign
  key. The same migration adds `chat_conversations.memories_enabled` (`BOOLEAN NOT NULL DEFAULT FALSE`, no `default:` tag, in
  `chatconv.Settings` as `MemoriesEnabled` with msgpack tag `m`, so a value an older build cached decodes to off; written by the
  column-targeted `chatconv.SetMemoriesEnabled`). The notes are read fresh (`membermem.Get`, one primary-key read per answered
  message of a group with the switch on) and never cached, so no key needs dropping and a delete is seen by every replica at once;
  `Replace` is one upsert of the whole list (an empty list deletes), `Delete` removes one member's row of one group and `DeleteChat`
  a group's. A note is plain text: `membermem.Clean` drops control, format and private-use characters and collapses white space.
  The table is never part of backup, export, import or reset (`TestChatMemoriesStayOutOfBackup`). Its Redis companions sit outside
  the cache prefix: `xenobot:chat:{<chat>}:mem:cd:<user>` (the writer's per-member cooldown) and `xenobot:chat:mem:b:u:<chat>:<user>:<hour>`,
  `:c:<chat>:<hour>` and `:g:<hour>` (its hourly budgets).
- Chime-ins (Phase 37) add five columns to `chat_presence` (migration 20261204120000, each `ADD COLUMN IF NOT EXISTS`, `NOT NULL` with a
  zero default and its CHECK inline, no GORM `default:` tag, msgpack tags so an older cached value reads Off): `chime_mode` (`SMALLINT`,
  `chk_chat_presence_chime_mode` 0 to 3: Off, Rare, Sometimes, Often), `tone` (`SMALLINT`, `chk_chat_presence_tone` 0 to 3: Deadpan, Warm,
  Playful, Formal), `voice_match` (`BOOLEAN`), `chime_topics` (`TEXT`, `chk_chat_presence_chime_topics` at most 400 characters, one entry per
  line, the Personality list's rules) and `character_card` (`TEXT`, `chk_chat_presence_character_card` at most 400 characters, normalised by
  `presence.NormalizeCharacterCard`). They are written by column-targeted upserts (`SetChimeMode`, `SetTone`, `SetVoiceMatch`,
  `SetChimeTopics`, `SetCharacterCard`) behind `applyPresenceChimeMode`, `applyPresenceTone`, `applyPresenceVoiceMatch`,
  `applyPresenceChimeTopics` and `applyPresenceCharacterCard`, drop `chat_presence:<chat>` (in `skipLocal`), travel in `BackupModulePresence`
  (`PresencePortableBackup`, imports normalise again) and are left out of `xenobot/modules/copy_settings.go`. The operational keys sit
  outside the `xenobot:cache:` prefix and share the `{<chat>}` hash tag so one script reads and writes them: `xenobot:presence:{<chat>}:chime:gap`
  (the message counter, 6 h expiry renewed by every message, reset by a pass), `:chime:cd:chat` and `:chime:cd:u:<user>` (the cooldowns),
  `:chime:day:<day>` (lines sent that day, `INCR` after a send, 48 h expiry, day by the group's zone), `:chime:q` (the question latch,
  the wait plus 2 minutes) and `:style:<thread>` (the voice-matching style line's statistics, 30 minutes); the hourly budgets are
  `xenobot:chat:chime:b:u|c|g:...` through `chatReserveWith`. `CLEAR_CACHE_ON_STARTUP` keeps them all and no Redis makes the lane inert.
- `chat_event_messages` (migration 20261120110000) holds a group's custom event messages, one row per `(chat_id, event,
  dest)` under the inline primary key `pk_chat_event_messages`: `text`, `file_id` and `media_type` (one media item, 0 for
  none, the `db.*` media constants the greetings and rules rows use), `buttons` (jsonb, `'[]'` for none,
  `models.ButtonArray`), `silent`, `updated_by` and `updated_at`, every column `NOT NULL` with a zero default and no foreign
  key. `models.ChatEventMessage` maps it with no `default:` tag. The event and the destination are validated in Go by
  `eventmsg.ValidEvent` and `eventmsg.ValidDest` (`xenobot/db/eventmsg/events.go`: today the seven manual events `ban`,
  `tban`, `kick`, `mute`, `tmute`, `unban`, `unmute`, then the five automatic events of Phase 23, `warn`
  (`EventWarn`), `warnlimit` (`EventWarnLimit`), `flood` (`EventFlood`), `blacklist` (`EventBlacklist`) and `fwdblock`
  (`EventForwardBlock`), in that order in `Events`, then Phase 24's six screening notices, `captcha` (`EventCaptcha`, the
  notice of a failed captcha), `aispam` (`EventAISpam`, the notice of an AI spam deletion), `mreqwarn` (`EventReqWarn`, the
  requirement warn and its warn-limit variants), `mreqkick` (`EventReqKick`), `mreqban` (`EventReqBan`) and `mreqmute`
  (`EventReqMute`), then Phase 25's five lockdown messages, `lockdown` (`EventLockdown`, the reply of a `/lockdown` that started
  a lockdown), `lockjoin` (`EventLockJoinSurge`), `lockflood` (`EventLockFlood`) and `lockai` (`EventLockAIBurst`), the public notice
  of a lockdown that trigger started, and `locklift` (`EventLockLift`, the notice of a recorded lift), and the destinations `group` and `pm`, the private copy sent to the
  punished person, Phase 22) and never by a CHECK, so Phases 23, 24 and 25 added theirs with no migration; an unknown one is `ErrUnknownEvent` or `ErrUnknownDest` before any write. It is read through `cache.GetFromCacheOrLoad` as one
  `eventmsg.Messages` per chat (a map keyed `event|dest`, `Lookup(event, dest)`, plus the chat's `Options`, read from
  `chat_event_message_options` below) under `event_messages:<chat>` (`eventmsg.Get`; `eventmsg.GetFresh` is the same two
  queries without the cache, for the settings page), a read creates nothing and a failed read of either table is returned,
  never an empty set or default options. The prefix is in `skipLocal`, because a Remove or a Silent switch must act at the
  very next command on every replica. The four writers `SetText`, `SetMedia` (file and type together), `SetButtons` and
  `SetSilent` are column-targeted `INSERT ... ON CONFLICT (chat_id, event, dest) DO UPDATE` of their own column(s) plus
  `updated_by` and `updated_at`, so a Go false, 0 and empty string are written and two writers of different parts never
  clobber each other, and each drops the key after the write. A row whose parts are all empty with Silent off
  (`Message.HasContent` false) reads as the default, exactly like no row; rows are kept when every part is removed. Silent
  means nothing is sent to that destination, and its value with no row is `eventmsg.DefaultSilent(dest)`: false for `group`
  (the message is sent) and true for `pm` (a private copy is off until its switch is written, D-08). A part writer that
  inserts a new row stores that same default (so a `pm` row created by `SetText`, `SetMedia` or `SetButtons` is stored with
  `silent` true and storing a text alone never turns a private copy on), the conflict update never touches the switch of an
  existing row, and only `SetSilent` changes it. The send path reads a message with `(*Messages).Resolve(event, dest)`
  (nil-safe): the stored row, or the empty message whose Silent is `DefaultSilentFor(event, dest)`. Since Phase 24 (D-21)
  an event can be off by default: `eventmsg.OffByDefault(event)` is true for `aispam` alone, and
  `eventmsg.DefaultSilentFor(event, dest)` is `DefaultSilent(dest)` or a group message of such an event, so the AI spam
  notice with no row reads Silent like a private copy, `Resolve` and the part writers' insert default use it (storing a
  text alone never turns the notice on; only `SetSilent(false)` does), and every other event reads exactly as before. It is never part of backup,
  export, import or reset in Phase 21 or 22, `pm` rows included (`TestEventMessagesStayOutOfBackup`; Phase 30 decides).
- `chat_event_message_options` (migration 20261120120000; `plain_tone` added by migration `20261123130000_add_event_message_plain_tone.sql`,
  Phase 29 plan 29-02, TUNE-08) holds a group's event-message options, one row per
  chat under the inline primary key `pk_chat_event_message_options`: `pm_details` (a private copy that was not delivered
  adds a Details button to the group message), `pm_log` (it leaves one line in the group's log channel), `plain_tone` (switches
  uncustomised default group replies and private copies across all 23 events to neutral plain-tone wording), `updated_by` and
  `updated_at`, every column `NOT NULL` with a zero default and no foreign key; a chat with no row has all three options off.
  `models.ChatEventMessageOptions` maps it with no `default:` tag. It is read by `eventmsg.GetFresh` right after the message
  rows into `Messages.Options` (`eventmsg.Options{PMDetails, PMLog, PlainTone}`), so it lives under the same `event_messages:<chat>` key
  in `skipLocal` and the send path gets the rows and the options in one cached read; a failed read is the read's error, never
  default options, and a value an earlier build cached without `PlainTone` decodes it as `false` (the safe direction).
  `eventmsg.SetPMDetails`, `eventmsg.SetPMLog`, and `eventmsg.SetPlainTone` (`ctx, chatID, on, by`) are column-targeted `INSERT ... ON CONFLICT (chat_id)
  DO UPDATE` of their own option plus `updated_by` and `updated_at`, so a Go false is written and the three never clobber each
  other, and each drops the key after the write. `eventmsg.ReplaceAllValidated` (`xenobot/db/eventmsg/validate_write.go`, Phase 29 plan
  29-04, shared with Phase 30 `MSG-10`) validates candidate `Message` rows against the exact editor rules (`ValidateMessage`: valid
  event/dest, no `DestPM` for lockdown events, media kind in `STICKER..ANIMATION`, `NoMedia` for `mreq*` group notices, button URLs via
  `content.ValidButtonURL`, non-empty button labels, total buttons + `{rules}` tokens + `ReservedButtonsFor(event, dest)` <= 100, widest
  row via `keyboard.BuildKeyboard` <= 8, raw rune and visible UTF-16 length <= `4096`/`1024` minus `ReservedTextFor(event, dest)` `600`
  for `mreq*` and `400` for `lock*`, and `NoSilent` normalization for `EventReqMute`), then atomically replaces `chat_event_messages`
  and upserts/deletes `chat_event_message_options` in one DB transaction and drops `event_messages:<chat>`. For antiflood action
  mirroring in Copy Settings, `antiflood.SetFloodActionPreserveOffContext` (`xenobot/db/antiflood/repository.go`) explicitly writes
  `flood_limit = 0` on insert (using `.Select("chat_id", "flood_limit", "action", "action_secs")` + `OnConflict`) so GORM never applies
  `models.AntifloodSettings`'s `default:5` tag to turn antiflood on in a target group that had no row (`P29-04`). In Phase 30 (MSG-10,
  plan 30-02), `eventmsg.ReplaceAllValidatedTx(tx *gorm.DB, chatID int64, rows []Message, opts Options, by int64) (WriteReport, error)`
  was extracted in `xenobot/db/eventmsg/validate_write.go` so `eventmsg.ReplaceAllValidated` and `backup.importMessages` share one
  transaction-participating validated writer without opening nested transactions inside `withBackupTx`: `BackupModuleMessages = "messages"`
  (`MessagesBackup{Messages []models.ChatEventMessage, Options *models.ChatEventMessageOptions}` in `xenobot/db/backup/types.go`, bringing
  `AllExportableModules()` to 20 modules) exports `chat_event_messages` (ordered by `event ASC, dest ASC`) and
  `chat_event_message_options`, imports them through `ReplaceAllValidatedTx` (counting rejected rows and unknown future event keys in
  `ImportReport.Skipped` and invalidating `event_messages:<chat>` only after transaction commit), and clears both tables plus
  `event_messages:<chat>` on `ClearChatData` / `/reset` of all modules or `"messages"` (`P30-02`). Old exports omitting `"messages"`
  import cleanly without modifying existing custom messages or options (while `"messages": {}` resets to defaults). Moderation tuning
  and conversation tables (`chat_escalation`, `chat_offences`, `chat_manual_defaults`, `chat_reason_shortcuts`,
  `chat_advanced_thresholds`, `chat_conversations`) and Staff Group tables remain excluded from backups (`P30-03`).
- `chat_escalation` (migration 20261122140000, Phase 26 plan 26-08, TUNE-02, D-28) is one group's escalation ladder, one row
  per chat under the inline primary key `pk_chat_escalation`: `enabled`, five step pairs `step1_action` to `step5_action`
  (`VARCHAR(8) NOT NULL DEFAULT ''`) and `step1_secs` to `step5_secs` (`INTEGER NOT NULL DEFAULT 0`), each pair under its own
  inline CHECK `chk_chat_escalation_step1` to `_step5` (the action in `'' mute tmute kick tban ban`, the seconds 0 to
  31,622,400), `forget_days` (`NOT NULL DEFAULT 30`, `chk_chat_escalation_forget` 1 to 365), `updated_by` and `updated_at`,
  and no foreign key. A chat without a row is off with no steps and 30 days (`escalation.Defaults`). `models.ChatEscalation`
  maps it with no `default:` tag (so a Go false and an empty step are written) and check tags that build the same checks on
  SQLite. It is read through `cache.GetFromCacheOrLoad` under `cache.CacheKey("chat_escalation", chat)` (`escalation.Get`,
  which creates nothing and returns its error; `GetFresh` is the same query without the cache) into an `escalation.Ladder`
  whose `Steps` run from step 1 up to the first empty step, and the prefix is listed in `skipLocal`, because the ladder is read
  at every automatic punishment a ladder source raises and a change must act on every replica at the next one. The writes
  `SetEnabled`, `SetEnabledWithSteps` (on, steps 1 to `len`, the rest cleared, in one upsert), `SetStep` (n 1 to
  `escalation.MaxSteps` = 5; an empty `Step` clears it) and `SetForgetDays` (1 to 365) validate first (`escalation.ValidStep`:
  `mute`, `kick` and `ban` with 0 seconds, `tmute` and `tban` with a duration `models.PunishDurationValid` accepts; anything
  else is `escalation.ErrInvalidValue` with nothing written), then run one `INSERT ... ON CONFLICT (chat_id) DO UPDATE` of their
  own columns plus `updated_by` and `updated_at`, so two admins changing two steps never clobber each other, and drop the key.
  It is never part of backup, export, import or reset (`TestEscalationStaysOutOfBackup`).
- `chat_offences` (same migration, D-26, D-27) is one member's offence count in one group: `chat_id`, `user_id` (primary key
  `pk_chat_offences` on both), `offences` (`chk_chat_offences_count` >= 0) and `last_offence_unix` (BIGINT unix seconds, so no
  dialect compares text times), no foreign key. `models.ChatOffence` maps it. It is written only by
  `escalation.CountOffence(ctx, chat, user, now, forget)`, one raw `INSERT ... ON CONFLICT (chat_id, user_id) DO UPDATE ...
  RETURNING offences` that runs on PostgreSQL and on the SQLite of the tests (3.35 or later; `go-sqlite3` bundles 3.53): a first
  offence is 1; an offence less than `escalation.SameOffenceWindow` (60 s) after the last counted one (a replica whose clock is
  behind included) is the same offence and keeps both the count and the time, so a burst counts once a minute at most; one at
  least `forget` after it restarts at 1; anything else adds 1; a stored count of 0 restarts at 1. PostgreSQL's row lock makes
  concurrent offences on several replicas one count each (`TestOffenceCountConcurrent`). It refuses a chat of 0, a user ID of
  0 or less and a forget period under one second before any write. `escalation.ClearOffences(ctx, chat)` deletes a chat's
  rows. The counts are read only by that upsert, never cached (so no `DeleteCache` applies) and never part of backup, export,
  import or reset. No worker or sweep prunes them: a count is forgotten by comparison inside the upsert, and the rows of members
  who never offend again stay, bounded by the members ever punished while the ladder was on (accepted, D-27).
- `chat_manual_defaults` and `chat_reason_shortcuts` (migration `20261122150000_add_manual_command_tuning.sql`, Phase 27 plan 27-02,
  TUNE-04..TUNE-06, models in `xenobot/db/models/modtuning.go`, repository in `xenobot/db/modtuning/repository.go`) store per-group manual
  command tuning with no foreign keys and stay outside backup, export, import, and reset (`TestModTuningExcludedFromBackup`; Phase 30
  decides). `chat_manual_defaults` holds one row per chat (`pk_chat_manual_defaults`): `default_ban_secs` and `default_mute_secs`
  (`0` or `BETWEEN 60 AND 31622400`), `reason_required` (`BOOLEAN NOT NULL DEFAULT FALSE`, no GORM `default:` tag), `appeal_url`
  (`TEXT NOT NULL DEFAULT ''`), `updated_by`, `updated_at`; reads (`GetDefaults`/`GetDefaultsFresh`) create nothing, writes
  (`SetDefaultBanSecs`, `SetDefaultMuteSecs`, `SetReasonRequired`, `SetAppealURL`) use column-targeted `ON CONFLICT (chat_id) DO
  UPDATE` so concurrent edits to different fields never clobber each other, and drop the cache key. `chat_reason_shortcuts` holds
  up to 50 shortcuts per chat (`id BIGSERIAL PRIMARY KEY`, `chat_id`, `word VARCHAR(64)` normalised trimmed/lower-case single word
  `<= 32` runes with `uk_chat_reason_shortcuts_word (chat_id, word)`, `reason TEXT` `1..500` runes, `created_by`, `created_at`);
  `AddShortcut` uses `ON CONFLICT (chat_id, word) DO NOTHING` (never overwriting existing words) and `RemoveShortcutByID` scopes
  `WHERE id = ? AND chat_id = ? RETURNING word`. Both cache prefixes `chat_manual_defaults:` and `chat_reason_shortcuts:` are
  listed in `skipLocal` (`xenobot/db/cache/local.go`) so changes take effect on the very next command on every replica
  (`TestSkipLocalManualDefaultsKey`, `TestSkipLocalReasonShortcutsKey`).
- `chat_advanced_thresholds` (migration `20261123120000_add_advanced_thresholds.sql`, Phase 28 plan 28-02, TUNE-07, model in
  `xenobot/db/models/advthresholds.go`, repository in `xenobot/db/advthresholds/repository.go`) stores per-group advanced detection and
  screening thresholds (`pk_chat_advanced_thresholds` on `chat_id`, no foreign key on `chats`, excluded from backup/export/import/reset,
  `TestAdvThresholdsExcludedFromBackup`). All 12 integer threshold columns default to `0` (`0` = unset / compiled constant) with 12
  inline named `CHECK` constraints (`col = 0 OR col BETWEEN min AND max`) mirrored in Go `SpecFor` bounds and GORM tags. Reads
  (`Get`/`GetFresh`) create no rows; writes (`SetField`, `ResetField`, `ResetArea`) validate bounds before any DB write, use
  column-targeted `ON CONFLICT (chat_id) DO UPDATE` so concurrent edits to different fields never clobber each other, and drop the
  cache key (`ResetAll` deletes the row and drops the key). The prefix `chat_advanced_thresholds:` is listed in `skipLocal`
  (`xenobot/db/cache/local.go`, `TestSkipLocalAdvancedThresholdsKey`) so changes act on the next relevant event on every replica with
  0 DB round trips on warm hot paths.
- `UpdateRecord` skips zero values. Use `UpdateRecordWithZeroValues` to write `false`/`0`/`""`. Both return
  `gorm.ErrRecordNotFound` when no row matched.
- Check `TableName()` before raw SQL: `ConnectionSettings→connection` (per user), `ConnectionChatSettings→
  connection_settings` (per chat), `AdminSettings→admin`, `DisableSettings→disable`.

## Migrations

- `migrations/*.sql` is the schema source of truth. Never edit an applied file; the SHA-256 checksum aborts startup.
  Both appliers check every applied file's checksum on every run, also when nothing is pending, and warn about a
  recorded version that has no file (it changes nothing). In particular, historical migrations
  `migrations/20261004130000_add_staff_role_exclusivity_trigger.sql` and
  `migrations/20261120110000_add_chat_event_messages.sql` remain byte-for-byte immutable for this reason;
  `migrations/20261124120000_rename_staff_role_lock_prefix.sql` is the append-only forward migration that replaces
  `staff_role_exclusivity_guard()` in place so both fresh installs and upgraded databases use `'xenobot:staff_role:'`.
- Name new files with a timestamp greater than every existing one; order is plain filename sort.
- Each file runs in one transaction: no top-level `BEGIN`/`COMMIT`/`ROLLBACK`, no `CREATE INDEX CONCURRENTLY`.
- Change `xenobot/db/migrations/runner.go` and `scripts/migrate_psql.sh` (with `scripts/migrate_psql_rules.pl`, which must sit
  beside it) together; both appliers must agree (DB-09). Both strip a top-level `BEGIN` or `COMMIT` and refuse a top-level
  `START TRANSACTION`, `END`, `ROLLBACK` or `ABORT` (the script through `migrate_psql_rules.pl check`, which blanks comments,
  quoted strings and dollar-quoted bodies first, so a PL/pgSQL `END;` passes). Both wrap only the `ALTER TABLE ... ADD
  CONSTRAINT` statements of one rule in the `duplicate_object` DO block: a statement that starts at the beginning of a line with
  `ALTER TABLE <name> ADD CONSTRAINT <name>` (any letter case, not indented, no `ONLY`), up to its first semicolon, outside any
  comment, quoted string or dollar-quoted block (`addConstraintMatches` and `wrapAddConstraints` in the runner, `migrate_psql_rules.pl
  wrap` in the script). Anything else that must tolerate an existing constraint is a hand-written DO block. The script cleans
  its files into a temp dir in every mode (`MIGRATIONS_DIR`, `scripts/migrations/` or `migrations/`) and takes checksums from
  the source files. `TestAddConstraintRuleMatchesPsql` runs the Perl rule on every file in `migrations/` and holds it to the
  runner's matches and rewrite byte for byte, and `TestPsqlScriptRefusesTransactionStatements` holds the two refusals equal
  (both need `perl`, which every CI runner has; a missing `perl` fails them).
- The runner takes the advisory lock that serializes replicas on one dedicated `*sql.Conn` held for the whole run and releases
  it on that same connection (DB-03), and cleans `MIGRATIONS_PATH` once, so `./migrations` or `migrations/` works (DB-08).

## Adding a module

1. Add a migration in `migrations/` (rules above).
2. Add the model in `xenobot/db/models/` with `TableName()` returning the migration's table name.
3. Add the repository in `xenobot/db/<domain>/`: reads through `cache.GetFromCacheOrLoad`, `cache.DeleteCache` on writes.
4. Add the model to the `AutoMigrate` list in the affected `testmain_test.go` or `internal/testdb.Run` call. Do the same
   whenever you change an existing model.
5. Add `xenobot/modules/<name>.go` with `LoadXxx`, registered in `init()` via `RegisterLegacyModule`.
6. Register commands with `helpers.WrapCommand`; add `RegisterAnonymousAdminHandler` for admin commands.
7. Add locale keys to all 8 files in `locales/` (en, es, fr, hi, id, pt, ru, uk).
8. Run `make generate-docs`, `make check-translations`, `make test`, `make lint`.

## Subsystem traps

- Approved users skip antiflood, locks, blacklists, and captcha.
- `/lock` and `/unlock` (raw handlers, `lockCommandAuthorized`) decide authority in the connected chat (the group, or the
  connected group in the bot's private chat): an anonymous admin is an admin while the chat's AnonAdmin mode is on and
  otherwise gets the proof prompt (`chat_status.CheckAnonymousAdmin`), whose tap re-enters the command through the
  registry (`RegisterAnonymousAdminHandler("lock"/"unlock", ...)`, no `anonPipelineHandler`) with the tapper checked live;
  every other sender is judged by their own ID, never the group's. The lock watchers (`permHandler`, `restHandler`) leave an
  anonymous admin's messages alone under every lock, `comments` included (`lockWatchSkipsSender`, after the pure
  `anyLockHit` check and before any lookup, because the group's own ID is never a chat member), and exempt the linked
  channel's posts (`IsLinkedChannel` or `IsAutomaticForward`) from every lock but `anonchannel` and `comments`, which keep
  their own rules (`lockSenderExempt`). `anonchannel` matches anonymous channels only (`IsAnonymousChannel`), never the
  linked channel; an anonymous channel's posts and every member's stay subject to every lock.
- Antiflood first write (D-27): on a chat with no `antiflood_settings` row, the first `/setfloodmode` (pinned for ban; a timed
  `/setfloodmode tmute 30m` and the page's timed preset alike) or `/delflood` stores `flood_limit` 5, the model's `default:5`, because the repository's `FirstOrCreate` insert leaves
  the limit at its Go zero value; an admin who only picks an action or turns message deleting on therefore also turns
  antiflood on at 5 messages. `TestSetFloodModeOnFreshChatStoredLimit` and `TestSetFloodMsgDelOnFreshChatStoredLimit`
  (`xenobot/db/antiflood`) pin it, and a Mute press on an unconfigured chat writes no row at all (the cached default is
  already mute). The menu's action and delete presses call the same `applyFlood*` functions, so it keeps this on
  purpose and draws the stored row from their database read-back, never a guess. Because a tap in a menu is easier to
  hit by accident than a typed command, the menu's action, timed preset (`ft`, plan 26-04) and delete presses also show the notice
  `settings_antiflood_now_on` (menu only, with the stored limit) when the limit read before the write was 0 and the
  read-back is not (`settingsFloodTurnedOn`, D-34); a limit press never shows it, and the commands' replies are unchanged. A repository fix (insert with limit 0
  on the first write) would change `/setfloodmode` and `/delflood` too, so it is a separate follow-up and must update
  those two tests and this bullet.
- The message log and the briefs (Quick 261125-0iq, `chat_log.go`, `chat_brief.go`) have stated limits, none a bug: a message
  deleted after it was logged stays in the ring and can appear in a brief (deletions are not tracked); an edit replaces its entry in
  place (and an edit of a message the ring never held or already dropped inserts nothing); slash texts, service messages, bots and
  `sender_chat` senders are never logged; a supergroup migration orphans the old chat's log until it expires (7 days idle); after Off,
  a message already past the switch check on another replica can write one entry once more (no shared lock), bounded by the idle
  expiry; a reply to a message older than the newest 1000, or sent before the log was on, answers `brief_too_old`. Transcript text is
  untrusted input placed in a prompt: the code-owned instruction says it is data, every entry is one line, the model has no tools and
  nothing automated acts on its output, which is link-filtered and HTML-escaped. A `/judge` score is an opinion from a limited
  stretch: its roster holds at most `chatBriefMaxRoster` (40) names, a name whose lines the input cap left out is marked
  `" (no messages shown)"` (the model answers "not enough shown to judge"), and anyone beyond the 40 is named in the closing
  `judge_unscored_note` line, and an answer longer than 5 parts ends with the cut mark `[…]`, so nobody is silently left out of a
  verdict (the cut tail itself is not delivered, a stated limit).
- Antiflood counters are in-process (per replica). An album counts as one message: its first item is counted and the
  later items of the same media group from the same sender within 30 s are skipped (`antifloodAlbumSeen`, an in-process
  table of at most 10,000 albums), MAL-10; every album item used to be skipped, so albums never counted. The raid detection counters (`xenobot:raid:*`) are Redis-only: without
  Redis the automatic triggers do nothing, and `/lockdown` still works.
- The warn commands and the warn limit count only the warns that count (warn expiry, Phase 26 plan 26-06, D-35, D-36):
  `applyWarn` records through `warns.WarnUserAt(ctx, user, chat, reason, punishNow())` and compares the counted number it returns
  with the limit, and resets through `ResetUserWarnsAt` after the limit action; `/warns` reads `GetWarnsAt(..., punishNow())`,
  `/rmwarn` and the Remove warn button `RemoveWarnAt`, `/resetwarns` `ResetUserWarnsAt`, all on the `punishNow` clock, and the AI spam
  filter's warn count (`aispamWarnCount`) the `GetWarnsContext` wrapper, which counts on `time.Now()`. A member whose warns have all
  expired is answered `warns_user_no_warnings` by `/warns` and `warns_no_warns_to_remove` by `/rmwarn`, the button and `/resetwarns`.
  Only while the group's expiry is on, `/warns` ends with the plain-text line `warns_expiry_note` (`/warns` sends no parse mode) and
  `/warnings` adds the line `warns_settings_expiry`, both naming the expiry through `punishDurationLabel` (`{duration}`); with expiry
  off every reply is byte for byte (`TestLegacyTimedPunishmentRequests`). `/resetallwarns` still counts rows to decide whether to show
  its confirm card (accepted). The expiry has no command: the Warnings page's expiry screen sets it (`nx`, `applyWarnExpiry`,
  plan 26-07; `TestWarnExpiry`, `TestSettingsWarnsExpiry`).
- Escalation ladder (`escalation.go`, Phase 26, TUNE-02, D-23 to D-30). `escalate(ctx, b, chatID, userID, source, p)` resolves the
  punishment a member's offence gets, and `checkFlood`, `blacklistWatcher` and `forwardBlockEnforce` call it right before they punish.
  - Sources: the flood, the blacklist and the forward blocklist punishments of real users. Never counted: a sender chat (an ID of 0 or
    less) keeping its rule's own action, a Telegram service account, the bot itself, a warn action, delete only (`none`), an inert
    action, the warn limit, member requirements, the captcha and AI spam. `escalate` itself returns `p` unchanged for anything that
    is not `autoActionEffective`.
  - Place: after each rule's own checks (exemptions, the bot's restrict right, the deletion of the message); for the forward
    blocklist inside the per-member punishment latch, so an album is one offence. Offences within 60 s
    (`escalation.SameOffenceWindow`) of the member's last counted one are the same offence; after the group's forget period the next
    is 1 again; step `min(count, len(steps))`, so the last step repeats. The ladder of the group where the member offended is used,
    never a Staff Group's.
  - Failures: a ladder that cannot be read applies the rule's own action; a count that cannot be established (an error or the 2 s
    `escalationCountTimeout`, which GORM hands to the driver, so it is enforced) applies step 1, never harder than the first step on a
    guess. Each logs one Warn per chat per hour (`escalationWarnGates`) with chat and user IDs and the error class only, never the
    error text. The resolver starts no goroutine, writes no Redis key and adds no drain; the restrict and ban requests stay bounded
    only by the HTTP client (30 s). Seams for tests: `escalationLadderLookup`, `escalationCount`.
  - Accepted limits: a count is kept when the punishment Telegram then refuses; a forward blocklist step overrides the Staff Group
    list's action in that linked group, as that group's own setting.
- Fed-ban lookups cache per `(fed, user)` with a negative sentinel; every ban/unban write must invalidate it.
- A join arrives as both `ChatMemberUpdated` and a service message; dedupe through `claimRecentJoinProcessing`
  (the lockdown guard, which runs first, dedupes by its joiner row instead and never gates a ban on Redis).
- Greet once (`welcome_once`, `greeted_members`): the only place that claims is `SendWelcomeMessage`, which the
  `chat_member` join, the join service message and the captcha pass (button and web, through `finishCaptchaPass`) all
  reach through `memberReqJoinThenWelcome` (the member requirements' join entry, below), so a member is claimed exactly
  where they are really welcomed: a member the requirements kick, ban or mute on join is never claimed, because the entry
  sends them no welcome. A captcha-failed joiner, a joiner the lockdown
  guard records for a ban, a join while the Welcome switch is off, any join while Greet once is off and every preview
  write no row, because none of them reaches the claim (`TestGreetOnceWelcomeOffNoClaim`, `TestGreetOnceOffNoRecord`,
  `TestGreetOnceCaptchaPathAndFailure`, `TestGreetOnceLockdownBanNoRecord`). `TestGreetOnceConcurrentOneWelcome` proves
  one welcome for 16 concurrent joins of one member. Accepted limits: a basic group's migration to a supergroup changes
  the chat ID, so its members are welcomed once more; members who join while the Welcome switch is off are not recorded
  and are welcomed once when it is back on; bots that join are claimed like any member; rows are kept for good. A 429
  counts as a definite refusal (Telegram answered without processing the request), so a member whose first welcome hit a
  flood limit is welcomed on their next join.
- Member requirements, the lookups (`memberreq_lookup.go`): the photo rule and the channel rule answer one
  `memberReqVerdict` whose zero value is unknown (the AI spam-name rule answers the same type and is described in its own
  bullet below). Unknown and inert both mean "not broken": a lookup that failed, was shed,
  timed out, was cancelled, came back null or with an unrecognised status is unknown, and a rule that cannot be judged here
  (a group with no linked channel, or a channel the bot does not administer) is inert; only `memberReqBreach` can lead to
  a punishment. The photo rule is a total of zero from `getUserProfilePhotos` (limit 1), a pass is a total above zero or a
  non-empty list. The channel rule (`memberReqChannelRule`) runs in a fixed order: the linked channel (unreadable is
  unknown, none is inert with no member request), the `cna` fact (inert at once), the subscription cache, then one
  `getChatMember(channel, user)` in the
  flight `s:<channel>:<user>` judged by `memberReqSubscribed` (creator, administrator, member and restricted with
  `is_member` pass; left, kicked and restricted without `is_member` are only a breach candidate; anything else is unknown).
  A not-subscribed candidate first re-reads the link fresh (Phase 14 review WR-05, `memberReqLinkUnchanged`: `getChat` through
  the lookup pacer in the flight `f:l:<chat>`, bounded, and not for a `Fresh` caller, which just read it fresh): a link that
  changed, was removed or cannot be read makes the verdict unknown, never a breach, and the fresh read refreshes `lc`, so a
  punishment never rests on a link older than one request and the next message judges the channel the group is linked to
  now. A subscribed member (a pass) costs no extra call. The D-22 gate (`memberReqGateBreach`): a candidate is a breach only
  while `memberReqBotChannelStatus` shows the bot as an administrator of the channel, inert when the bot is definitely not
  one, and unknown when that cannot be read, so a bot that cannot see a channel's members and is told "left" about everyone
  punishes nobody. SEC-03: the gate always reads the bot's standing fresh, never from the `ba` positive (a bot demoted
  within the last 2 minutes would still be believed an administrator, and a non-administrator bot may be told "left"
  about everyone): one coalesced `Fresh` bot-status flight (`f:b:<channel>`) through the lookup pacer, bounded, so only a
  breach candidate pays one extra request (a pass and a `Fresh` caller, which already reads fresh, pay none). A fresh
  answer that is not a definite administrator makes the candidate inert and writes the `cna` fact and drops the stale `ba`;
  an answer that cannot be established (a 429, a shed, a 5xx, a timeout, a null or unrecognised answer) is unknown, never a
  breach; a definite administrator caches `ba` again and the breach stands. The classifier
  `memberReqClassifyBot` reads the bot's own answer by status and by Telegram error code only: administrator and creator
  are an administrator; member, restricted, left, kicked and any Telegram 400 or 403 (`cache.IsBotGoneError`, also
  wrapped) are not; a 429, a shed, a 5xx, a transport error, a timeout, a null answer and an unrecognised status are
  unknown. It never reads a description (a 500 whose text says "chat not found" is unknown) and the channel path never
  calls `chat_status.IsBotMissingError`, whose markers read "chat not found" as the bot being missing; it never produces a
  breach. `memberReqLookupMode.Classify` is set only by the held release and "I fixed it": a member lookup that could not
  be answered is then inert when the bot is definitely not a channel administrator and stays unknown otherwise; the
  punishing path and the watcher never set it, and the punishing path's unknown stays unknown for that call, though it asks
  the bot's standing too and leaves the `cna` fact behind (WR-01). Positives are cached (the keys above), plus the
  channel-level `cna` fact, and no
  lookup has a new drain: the flights end with `memberReqContext()`. The cost to know: a verdict about a member that is
  inert or unknown is never cached, so a group whose linked channel the bot cannot read (the bot is no administrator there,
  or Telegram will not answer for its members) costs one runner job and the lookups of one message, then, once the bot's
  standing is known not to be an administrator, one `getChatMember` of the bot per channel per minute (the `cna` key, 60 s):
  while it stands the watcher starts no job and the executor makes no channel call. The expensive window is therefore the
  first message after the key expires (and a standing that cannot be established, a 429 or 5xx, writes nothing and costs the
  per-message job as before until it can) until the owner fixes the bot's standing or turns the channel rule Off (the
  watcher and the runner bullets under Subsystem traps give the cap and the shed). Logs of every lookup path carry chat, channel and user IDs and a Telegram error by its code only
  (`memberReqLookupLogFailure`, `memberReqErrText`); a transport error text is gotgbot's own, whose URL is already scrubbed of
  the bot credential, and `TestMemberReqLookupLogsCarryIDsOnly` holds it (a log of a non-gotgbot client's transport errors would
  need its own scrubbing: none exists, and the test relies on gotgbot's). A member can be stuck behind "I fixed it" only while a
  channel lookup for them stays unanswerable AND the bot is neither a definite non-administrator nor bot-gone (the classifier
  then keeps the rule unknown): an administrator's `/unmute` is the fallback, and the 330 day marker mute is the worst case.
  Two facts rest on live Telegram behaviour that no fake proves (a member who hides their photo reads as a total of zero,
  what a bot that is not a channel's administrator is answered, and whether `getChat` of a group reaches a plain-member bot
  with `linked_chat_id`); `.planning/milestones/v1.1-phases/14-profile-photo-and-channel-rules/14-SPIKE.md` lists the owner's checks, and the
  code is safe under every outcome (an unknown never punishes, D-22 makes a status answer to a non-administrator bot inert).
- Member requirements, the rule table (`memberreq_rules.go`): `memberReqRules` has eight rows in the order of
  `memberreq.Rules` (`ln un ru ar zh ph ch ai`, bits 1 to 128; the next free bit is 256). The five name rows have a pure `Broken`
  test and no `Lookup`; the photo, channel and AI rows have a `Lookup` function (`memberReqPhotoRule`, `memberReqChannelRule`,
  `memberReqAIRule`) and no `Broken`, so the lookup rules are three and `memberReqLookupMode` gains `Names` (the live record's
  names, read only by the AI row), and exactly one of the two is set on every row (`TestMemberReqRuleTable`). `memberReqBroken` judges the name
  rules only: it skips a row with no `Broken`, so it never reports a lookup bit and a nil function is never called.
  `memberReqLookupBroken` folds the lookup verdicts into the same mask in table order (photo, channel, then the AI rule): it skips a row
  with no `Lookup` and a row whose action is Off, a `memberReqBreach` sets the row's bit, a `memberReqUnknown` sets only the
  returned unknown flag, and `memberReqPass` and `memberReqInert` add nothing, so a lookup row can add a bit only through an
  explicit breach; its one production caller is `memberReqFixedJudge` ("I fixed it", with `Fresh` and `Classify`), and the executor's `memberReqLiveViolation` (the executor bullet below) calls the same fold through `memberReqLookupMasks`, which also returns the unknown mask. `memberReqPassValue` fingerprints the eight rule actions. A row's `HintKey` is the hint its settings screen
  shows after the description.
- Member requirements, the AI spam-name rule (`memberreq_ai.go`): the eighth rule (`ai`, bit 128). It is judged only when
  `memberReqAIConfigured()` holds: `ENABLE_AISPAM` on and a moderation AI provider configured (Anthropic, or Featherless with `FEATHERLESS_MODEL`), never Redis and never the raid `ai_enabled`
  switch (they are other facts). `memberReqAIRule` runs in this order: no names in the mode is unknown, an AI that is not
  configured is inert, names that are not judgeable (`namecanon.Of`: all empty, or a lone "Deleted Account") are inert, no Redis
  or a Redis read error is unknown (the provider is not asked while the cache cannot be read), a cached probability is the
  answer, and otherwise one `claude.Client.ClassifyNames` call of the three canonical strings inside one flight per verdict
  key, on a context derived from `memberReqContext()` and bounded by `memberReqLookupFlightTimeout`. A probability at or above
  `memberReqAIBar` (0.9) is a breach and a lower one a pass, and the probability is cached; unknown and inert both mean "not
  broken", and every answer the process cannot turn into a probability (an HTTP error, a refusal stop, a missing tool call, a
  value outside 0 to 1, an unreadable body, a transport failure, a cancelled context) is unknown, leaves no hold, notice or
  cached verdict and punishes nobody. The names come from the executor's live `getChatMember` record (`memberReqLiveViolation`
  passes `Names`), exactly as the name rules judge them, so the rules never disagree, and the row is asked after the photo and
  channel rows, only after the exemptions, the hold read, the pause and the live eligibility check. The provider key travels in
  the `x-api-key` header only and no name, hash, probability, instruction or key is logged: a failure is one Warn line with the
  chat and user IDs, the HTTP status and the error type (`claude.HTTPError`), a refusal one Info line. The notice's remedy, the
  button and the page status of the rule are in the executor bullet, the `mreq|v1` bullet and the page `m` bullet.
  The cost guards (plan 15-06; D-10, D-12, D-22, D-24, D-26, D-29). Inside the flight, after the cache is read once more, the
  order is: the breaker, the in-flight gate, the three hourly budgets, the call, the breaker's record, the cache write. The gate
  (`memberReqAIGate`, `semaphore.NewWeighted(4)`) allows four provider calls at once per replica and is waited for at most
  `memberReqAIGateWait` (3 s) under the flight's own context; the slot is released by `defer` on every path, a recovered panic
  and a cancel included, and it is taken before the budget, so a flight that cannot get a slot spends no unit. The flight's
  value is `memberReqAIAnswer{Verdict, Sticky}`. A paused breaker, a used-up budget and a gate that could not be had while the
  flight's context is live are a sticky unknown (a state of the system), and so are no Redis client, a failed state read
  (`memberReqAIPrepareBar`, noted by `memberReqAIRule` through the plan's `sticky` field, because the prepare step runs before the
  flight), a failed cache re-read inside the flight and a budget counter that failed (Phase 15 review WR-03: a Redis outage
  would otherwise defer every weaker name punishment in every group whose AI action is stricter); a cancelled context is a
  plain unknown (shutdown is not a state), and so is every provider answer that is not a probability (a 5xx, a timeout, a 400). The name check has its own breaker
  (`memberReqAIBreaker`, `memberreq_ai_breaker.go`, state of its own, never shared with `raid_ai_breaker.go`): five provider
  failures in one group pause that group's checks for 5 minutes (`memberReqAICooldown`), a rejected key or account (401, 402,
  403, or an authentication, billing or permission error type) pauses every group for 5 minutes (`memberReqAIKeyPause`), and a
  429 whose retry delay is over 2 s pauses every group for that delay, at most 5 minutes, while a shorter one only counts
  toward its group. A refusal stop is an answer (it clears the count), a cancelled context is neither a failure nor a success,
  a pause that is running is not extended or logged again by checks still in flight, the map is bounded at 10,000 groups (an
  idle breaker is pruned to make room, and when every tracked group is failing or paused a new one stays untracked, with one
  warning per process), and each pause is one warning naming the status and the error type only. An image failure never
  pauses name checks and the reverse (`TestMemberReqAIBreaker`). The refusal latch (security SEC-02, `memberreq_ai_latch.go`,
  `memberReqAILatches`, state of its own, in memory and per replica) covers the sticky states the watcher cannot see, so
  that a marker holder's every message is not a runner job plus a paced live `getChatMember` that ends in nothing (an
  attacker can cause that: 20 accounts spend one group's 100 units): the AI row latches the chat when the budget reserve is
  refused for the GROUP's or the FLEET's allowance (`memberReqAICappedGroup`, `memberReqAICappedFleet`) until the end of the
  current UTC hour (`memberReqAILatchHour`, from `raidNow`), and for 60 s (`memberReqAILatchCooldown`,
  `memberReqAILatchBriefly`) when the gate stayed full while the flight's context was live or the budget counter failed. An
  ACCOUNT's own allowance (`memberReqAICapped`) latches nothing: it is that member's limit and the watcher cannot key on it
  (accepted, AR-18, one job per message of that member until their hour ends, at most their own messages). A fleet refusal
  latches only the chat whose call met it, so each other chat pays one job when it meets the refusal itself. The map is
  bounded at 10,000 chats like the breaker's (an ended latch is forgotten on read and pruned to make room, and when every
  tracked chat is still latched a new one stays untracked, with one warning per process), a latch never shortens a longer one,
  and a restart or a second replica starts with none. It changes nothing of what the executor, the join entry, the held
  release or "I fixed it" decide (they ignore it). The sticky bit reaches the executor without the executor
  naming the rule: `memberReqLookupMasks` stamps each row's bit into the context of its `Lookup`, `memberReqNoteSticky` ORs it
  into the run's `memberReqLookupTouch.sticky`, and the held release and "I fixed it" (no touch) still see an unknown. The
  stale-names guard is the table field `memberReqRule.NamesBound` (true on the AI row only, `memberReqNamesBoundMask`): after
  the post-lookup re-read the executor compares the canonical names hash (`memberReqAINamesHash`: the empty string when not
  judgeable, so an invisible character is no change and a change from judgeable to not is one) of the record the lookups judged
  with the hash of the re-read record, and drops the names-bound bit when they differ. The counters (`memberReqAIStatsSnapshot`:
  checked, passed, breached, cached, capped, shed, failed, blocked) are in memory, belong to the process that answers and start at
  zero on every restart; there is no `/stats` section for them.
  The full order of `memberReqAIRule` (plan 15-05; D-02, D-21): after the checks above one pipelined round reads the verdict,
  the baseline `nm` and the marker `nu` (`memberReqAIReadState`; any error other than a miss is unknown), then
  `memberReqAIDecide` (security SEC-01 moved the baseline step first): (1) not joining (and not `IgnoreBaseline`), no marker and
  a baseline equal to the current names hash is a pass with no write, answered before the verdict cache is looked at, so
  another account's cached breach of an identical canonical string (the cache is global to the fleet) can never reach a
  member who never renamed, in the job exactly as in the watcher (`TestMemberReqAIEstablishedMemberIgnoresCachedBreach`);
  (2) a readable verdict decides next, below the bar records a pass and passes, at or above it sets the marker and breaches,
  answered before any provider call, and it applies to a joiner, a marker holder, a renamer, a member with no baseline and
  every `IgnoreBaseline` caller; (3) not joining, no marker and no baseline records `nm` with `SET NX` and passes with no
  call; (4) otherwise (a joiner, a marker, a baseline that differs) the flight judges and the caller records the answer (a
  pass writes `nm = h` and deletes `nu`, a breach sets `nu`, an unknown writes nothing). The flight is shared by callers with
  different user IDs and the same string, so it does only the call and the verdict write. `memberReqLookupMode.Joining` is
  set only for the join entry's executor run (`Source == memberReqFromJoin`): a joiner is judged and the baseline is ignored,
  because a rejoiner is a new membership. `memberReqLookupMode.IgnoreBaseline` (Phase 15 review WR-01) skips the baseline
  step the same way without saying the member is joining: the held release (`memberReqHeldLookupsClear`) and "I fixed it"
  (`memberReqFixedJudge`) set it, so a hold that carries bit 128, the durable record that the names were judged spam, is
  never released and a mute never freed by a baseline-only pass when Redis has lost `nv`, `nm` and `nu` (a flush, an
  eviction); only the verdict cache or one real call may pass such a member (cost: one call per held member after a Redis
  loss, bounded by the budgets). The baseline-only pass stays for the watcher's and the job's first sight of an established
  member who has no hold. "New" means "recorded as joining while the rule is live", written by the join entry
  for every joiner it reaches and by nothing else. The accepted limit: with no Redis, a failed marker write or a join the
  entry never saw, a real new member is baselined at their first message and unjudged until they rename (the safe
  direction); a joiner who never reaches the entry (a captcha failure, a lockdown ban) gets no marker. The baseline lives
  180 days and is never refreshed, so a member dormant for over 180 days is first-sighted again and baselined with no call
  (accepted, the same D-02 limit). A member who renames
  and never writes costs nothing: no update arrives. D-03's "a held member's message makes no lookup" is amended for holds
  that carry bit 128: the held release asks the rule with the sender's current names (`memberReqHeldLookupsClear` passes
  `Names`), bounded by the same verdict cache, breaker, gate and budgets, and only for a member the exemptions (approved,
  pending captcha) and the watcher's known-administrator skip did not stop; every other held member's message still makes
  no lookup (a hold with a name bit or the photo bit makes no AI request). An administrator whose list entry is unknown can
  cost one call and a released hold, never a punishment (the executor's live eligibility check comes after the hold read,
  exactly as for the photo and channel rules).
- Member requirements, the executor (`memberreq_enforce.go`, `memberreq_notice.go`, `memberreq_unmute.go`): `memberReqEnforce` is the one
  place that punishes a member for a broken rule; its production callers are the message watcher's job and the join entry
  `memberReqJoinThenWelcome` (below), and only while the enforcement switch is on (it is, by default, since the `mreq|` handler exists). Its order is fixed and every step that cannot be answered returns `memberReqNone` with no hold: the bot
  itself, bots and `staffServiceUserIDs`; approvals through `approvals.IsUserApprovedContext` (yes, no or unknown: a
  failed load is an error, never "not approved") and the pending captcha through the two context reads (same three
  states); the hold read fresh (one that is not a stale pending one is first given the held release, below, and otherwise
  is `memberReqHeld` and adds no warn, notice or punishment, and with Delete messages on its message is deleted, below); a paused chat (the Data bullet of the cap) ends
  there with nothing punished or posted; one live
  `getChatMember` through `memberReqPaced`, which is the admin check (creator, administrator, left, kicked, a restricted
  non-member and bots are never punished) and the source of the names the rules judge; then the group's settings are
  read again (`memberReqSettingsLookup`, the cached key that is in `skipLocal`) and the broken rules, the strictest of them
  whose punishment is not Off and the Delete messages switch all come from that fresh row, not from the snapshot the
  watcher or the join entry handed in (WR-02, D-20: a rule switched Off, changed or a Delete messages turned off while the
  job waited behind the pacer is honoured, and an unreadable setting punishes nobody; the snapshot is only the cheap
  pre-filter, and the held and paused paths before the live lookup still use it for their deletes); then the lookups (`memberReqLookupBroken`,
  photo, then channel, then the AI rule, each only while its action is not Off in that fresh row, under `memberReqLookupJobBudget` (20 s) for a job or
  `memberReqLookupJoinBudget` (4 s) for the join entry, both variables), whose mask is OR-ed into the name mask before the strictest
  punishment is chosen: a `memberReqBreach` adds its bit and an unknown or inert verdict adds none, so an unanswerable lookup (an
  error, a 429 past the retry, a timeout, a pacer shed, the root cancelled by `StopMemberReqJobs`, a null body, an unrecognised
  status) punishes nobody, leaves no hold, notice or write, and never blocks a name breach already established when the
  rule it could not answer is equal or weaker: the member is punished for the names, and the hold and the notice name only the
  rules that were established (a partial episode: the hold's mask lacks the unknown rule, which is judged again once the hold
  clears; research S-02, decided here so that Phase 13's name rules never depend on the lookup pacer's health). Phase 14
  review WR-02 closes the one case where that partial episode did harm: when a rule that could not be answered
  (`memberReqLookupMasks`' unknown mask) is switched on with a punishment stricter by `memberReqSeverity` than the strictest
  punishment of the rules found broken (`memberReqUnknownDefers`), the executor makes no claim and returns `memberReqNone` with
  one Info line (chat and user IDs only): a Warn hold for a blank last name would otherwise stand while a Ban channel rule
  stayed unjudged, because a held member's messages make no lookup. The member is judged again at their next message, so a
  stricter rule is never silently dropped behind a weaker punishment and its hold, and an unknown with no established breach
  is simply not broken as before. An unknown that is equal or weaker than the punishment chosen defers nothing, and so does an
  unknown that is a sticky state of the AI rule (a paused breaker, a used-up budget, a full gate, D-22, or a Redis outage or
  counter fault, WR-03): `memberReqLiveViolation`
  removes the run's `touch.sticky` bits from the unknown mask before `memberReqUnknownDefers`, so an outage, an exhausted hour or
  an attacker spending the fleet's budget never switches off the weaker name punishments of every group, while every other
  unknown (a timeout, a 5xx, a 429, a refusal, an unreadable answer) still defers as before. The cost is
  that a stricter lookup rule that stays unanswerable for a member (a persistent 5xx or timeout on the channel; a bot that is
  no administrator is inert through the `cna` fact and defers nothing after the first message) holds the weaker name
  punishment back for as long as it stays unanswerable, which is the safe direction: nobody is punished on a guess. The lookups sit after the exemptions, the hold read, the pause and the live
  `getChatMember` (a held, exempt or paused member makes none) and before the mute-over-restriction check, the cap and the claim,
  so a lookup cut off by a crash or a shutdown leaves no hold and no cap count. Phase 14 review WR-03: the live record was
  read before a lookup phase that can take seconds under a loaded pacer (up to 20 s for a job, 4 s for the join entry), so
  when something is broken and the phase went beyond the cache (some flight was started or joined, carried through
  `memberReqLookupTouch` in the lookup context) or took longer than `memberReqLookupStaleAfter` (1 s), the record is read once
  more through `memberReqLiveMember` and the eligibility check (a member promoted to administrator or gone meanwhile is never
  punished), the names, the mute-over-restriction check and the marker adoption all
  rest on that record; a re-read that fails punishes nobody. D-29: the AI rule's bit is dropped in that branch when the
  re-read record's canonical names hash differs from the one the lookups judged (`NamesBound`,
  `memberReqNamesBoundMask`), so a member who renamed during the provider call is never punished for the old string and is judged
  again at their next message (the old string's verdict stays cached). SEC-02: in that same branch (`memberReqRereadAfterLookups`) the
  exemptions are judged again first, through `memberReqExempt`: a member an admin approved, or whose captcha attempt started,
  during the lookup phase, and an approvals or captcha read that fails then (an unknown is exempt) are punished by nobody.
  A phase of cache hits that was fast makes no extra request and no extra approvals read.
  Then, when that strictest punishment is a Mute and the live record is `restricted` with no
  marker of this episode (the stale hold's marker that `memberReqLiveMarker` adopts is the one exception), the one
  paced `getChat` of `memberReqUnmutePermissions` reads the group's defaults and `memberReqRestrictedBelow` asks whether
  the member lacks a right the group grants: if so the restriction is someone else's (an admin's `/mute`, a partial
  media restriction, a staff mute) and `memberReqMuteOverRestriction` refuses the mute (CR-01), because
  `restrictChatMember` replaces the whole restriction and the later lift ("I fixed it", the rejoin reset, the undelivered
  notice lift) would free the member of it. The refusal returns `memberReqNone` with no hold, no notice, no delete and no
  further Telegram call and logs one Info line with the chat and user IDs; a `getChat` that fails refuses too (nothing is
  replaced on a guess). A member restricted only to the group's own defaults (what the captcha, `/unmute` and the
  requirement lifts leave in a group whose defaults are restrictive) lacks nothing and is muted as before. Only Mute is
  refused: Warn leaves the restriction intact, Kick and Ban remove the member, so all three still act on a restricted
  member, and a partially restricted member who breaks a Mute rule is not muted (the owner uses Warn, Kick or Ban for
  such groups); the chat's per-minute cap, counted before the claim; the claim of the hold before any punishment (`memberreq.ClaimHold`, or
  `ReclaimStaleHold` for a pending hold older than two minutes); then the punishment and one notice. Never use
  `IsUserAdmin`, `IsUserApproved` or `aispamCarvedOut` there. A warn goes through `applyWarn` with the hold marked
  punished in its `afterRecord` hook, inside the warn lock right after the warn is stored, so a recorded warn and a
  punished hold are not separated in the normal case, and the warn module's own reply and Remove warn button are never sent.
  Marking a hold punished (`memberReqMarkPunished`) is tried 3 times (`memberReqMarkAttempts`, `memberReqMarkRetryWait`
  apart, one detached 5 s record context, the write behind the `memberReqMarkHold` seam). A warn whose mark still fails
  must never be punished twice (WR-01): `afterRecord` first writes `xenobot:memberreq:warned:<chat>:<user>` (value the hold's ID,
  `StaleClaim` plus 7 days, best effort and Redis only: no Redis or a Redis error writes and finds nothing and the
  reclaim then warns again, accepted) and drops it once the mark landed; the reclaim of a stale pending hold that was a Warn
  with a Warn action now (`memberReqAdoptRecordedWarn`, after the claim was won) finds the note naming that hold, marks the
  hold punished (a failure leaves it pending and the next reclaim adopts it again), warns and announces nothing and returns
  `memberReqHeld`. Kick and ban recover through the leave update and a mute through its live marker, so only the warn
  needs the note. An `applyWarn` error with `Recorded` true (the limit action ran and the reset failed) is not a failed warn:
  the hold is marked, `LimitApplied` is set from `LimitReached` and no `LimitErr`, the notice is posted and the outcome is
  `memberReqWarned` or `memberReqRemoved`; an error before the warn was stored is the backoff below. Since Phase 26 the
  group's warn limit can be a timed mute or ban (D-14): `applyWarn` applies it with its end date, `memberReqLimitMode` maps
  `tmute` to the mute and `tban` to the ban warn-limit notice (`memberReqNoticeKey`, `memberReqNoticeWarnOf` and the site's
  action word; no requirement text of its own, P-07), and a `tban` limit is a removal like `ban` (`memberReqRemoved`, so a
  joiner gets no welcome); a timed mode with no duration stays inert (the plain warn notice, nothing applied).
  Kick is `kickMemberContext`, ban a `banChatMember` with no end date, mute a `restrictChatMember` with
  `MutedPermissions` and the marker `until_date` (now plus 330 days, `lockdownBanSpan`) stored on the hold before the
  call. The requirement mute is owned by its marker alone (`isMemberReqMute`: restricted, still a member, `until_date`
  within 2 s of the hold's `mute_until`); no other mute path is changed. A punishment Telegram definitely refuses (a 4xx
  other than 429 by code, or the pacer's `ratelimit.ErrRateLimited`: `memberReqRefused`) posts nothing and backs the
  pending hold off (`memberreq.BackoffHold` refreshes `created_at`), so the member's next messages inside
  `memberreq.StaleClaim` are the held path with no Telegram call, and after it one winner reclaims the hold and retries;
  a warn that fails is the same backoff. An unknown answer (a 5xx, a timeout, a dropped connection) of a mute is checked
  with one live `getChatMember` against the stored marker (`memberReqSendFailed`): the marker present counts the mute as
  applied, absent backs off, and an unreadable record (the check runs on a context of its own, `memberReqUndeliveredTimeout`)
  lifts the mute the way an undelivered notice is lifted (`memberReqUndeliveredMute`) and leaves a pending backoff hold, because a
  muted member could never send the message whose reclaim would retry it (MRD-01). A kick or ban with an unknown answer leaves the
  hold pending with no notice and reports `memberReqNotApplied` with `Unconfirmed` set, after which the join entry welcomes
  nobody (MRD-03). An AI breach also voids a baseline equal to the breaching names (`memberReqAIVoidBaseline`, value `void`,
  expiry kept, never deleted), so the marker's expiry can never leave spam names read as accepted (MRD-02). A reclaimed pending mute hold whose old marker is still live on the member adopts it
  (`memberReqLiveMarker`) instead of muting twice. One notice per episode is a new message in the group's language,
  sent after the punishment took effect, with the member's mention (`memberReqMention`, the one helper of the notices and
  of the "I fixed it" edit, which strips the bidirectional controls U+061C, U+200E, U+200F, U+202A to U+202E and U+2066 to
  U+2069 from the name before it is cut to 64 runes and wrapped in its own isolate, so a name cannot close the isolate and
  reorder the line; the rules still judge the original name) spliced in after translation and
  every broken rule whose punishment is not Off in rule order (the three lookup phrases after the five name phrases); the plain
  warn, kick and mute notices (`memberReqNoticeRemedies`, never the warn-limit notices, the ban notice or an answer) end
  with one trailing sentence per remedy-bearing broken rule, each after one space, in rule order, appended after translation
  and before the name is spliced: the `RemedyKey` of the rule's table row (`mreq_remedy_photo` for the photo rule, then
  `mreq_remedy_ai` for the AI rule), so a rule with a remedy is one table field and no code names a rule's code or bit for it;
  a notice, the remedies included, is at most 520 code points of visible text in every language
  (`TestMemberReqScreensFitEveryLocale`, `TestMemberReqNoticeAIRemedy`). The cap is proved by that rendered check over the real
  translations and not by the key ceilings (at every ceiling the sum is 636; the worst real case is French mute at 506), and
  `mreq_warn_reason` with all eight phrases is at most 300; a translation that breaks the cap is shortened, never the cap
  raised; only a
  mute carries the `mreq|v1` "I fixed it" button (`a=f`, `h`, `u`). Since Phase 24 (plan 24-05, EVT-09) the notice of an
  episode is an event (`mreqwarn` with its warn-limit variants, `mreqkick`, `mreqban`, `mreqmute`): `memberReqAnnounce` calls
  `memberReqPostEventNotice` (`memberreq_notice.go`, the requirement site of the event engine, see the Event messages bullet),
  so a group's custom text replaces the default and is followed by a blank line, the requirements line and the default's remedy
  sentences (`memberReqNoticeAppended`); with nothing stored the request is today's byte for byte (`TestLegacyScreeningNoticeRequests`).
  A non-zero posted message ID (custom or default) is stored on the hold; a Silent warn, kick or ban notice posts nothing,
  stores no notice ID and leaves the punishment in place, while the mute notice cannot be silenced and never carries a stored
  media file. The pause notice is not an event and stays on `memberReqPostNotice`. A notice is queued for deletion by
  `memberReqScheduleNotice` (as `bot:punish_auto`, a mute notice at the 24 hour cap) and the "I fixed it" edit reschedules it
  from the tap (see "Scheduling the bot's own messages" under Subsystem traps). A mute notice is never dropped by pacing: every
  requirement notice (the custom message, the default and the pause notice) is sent through one paced retry loop,
  `memberReqNoticeSend`, which waits `memberReqNoticeRateLimitWait` and sends again whenever the pacer gives up on a mute
  notice, until its context or `memberReqMuteNoticeBudget` ends, and retries a send once only after a definite refusal
  (`isTelegramClientError`, a 4xx other than 429; a notice without a button is not retried after `ErrRateLimited`); a
  timeout, a transport error or a 5xx is never retried, because Telegram may already have posted it and a second copy
  would stay unscheduled with a live button (MRD-04): the send is reported failed, and for a mute notice the undelivered
  path below lifts the mute. A custom message still refused after its retry is replaced by the default, so a refusal
  costs at most four requests. A mute whose notice (custom and default) still cannot be delivered is never left in place
  without its button: `memberReqUndeliveredMute` first makes one paced live `getChatMember` (`memberReqLiveMember`) and
  lifts only while `isMemberReqMute` still holds for the hold's marker, because a notice that waits out a rate limit can
  take up to 5 minutes and an admin may have restricted, unmuted or banned the member, or the member left, meanwhile:
  when the live record does not carry the marker nothing is lifted and no `restrictChatMember` is sent, the hold still
  goes back to pending and one Warn (IDs only) says so, and when the read itself fails the lift goes ahead anyway (a
  failed read on top of a failed notice is a double fault, and a member left under a 330 day mute with no button is the
  worse outcome, so this fails toward lifting). The lift goes through `memberReqUnmutePermissions` (one paced `getChat`, then
  `resolveUnmutePermissionsWithLockdown`, so an active lockdown's stored permissions apply) and `memberReqLiftMute` (one
  paced `restrictChatMember`, no end date), on a context that survives the run's cancellation, and turns the hold back
  into a pending backoff row with `memberreq.RevertHoldToPending` (`punished_at` NULL, `created_at` now), so the
  member's first message after `StaleClaim` starts the episode again with a fresh notice; it logs one Warn with the chat
  and user IDs only, and a failed revert is logged at Error. Accepted limit: when Telegram also refuses the lift, the
  mute stays and the hold stays punished with one Warn saying the mute could not be lifted; it takes two refusals in a
  row, and the rejoin reset or an admin's `/unmute` followed by a clean message still ends it. A notice that failed
  while the jobs' root context is cancelled (a shutdown) lifts nothing and leaves the punished hold with no notice ID for
  the startup recovery pass (see the `StopMemberReqJobs` bullet), so a shutdown neither frees members nor races the
  database close. Every requirement unmute
  takes its permissions only from `resolveUnmutePermissionsWithLockdown`. Delete messages (`memberReqDeleteMessage`, one
  paced `deleteMessage`, only for a message case with a message ID, never for a join or a clean member) deletes the
  violating message after the punishment whatever became of it (it took effect, was refused or unknown, or another
  replica won the claim), every further message of a held member, and during a pause the message of a violator the
  cached admin list knows as a non-admin, only when the sender's names break a name rule of the case's settings
  (`memberReqNameBreach`, the watcher's own check): a member handed to a job only for a lookup miss has established no
  breach, so a pause never deletes their message (Q1). It is not a punishment and posts no notice; a failed delete is only logged
  (chat, user and message IDs and the error code, never the content) and never changes a punishment, hold or notice. A
  message is deleted only when its sender is established as a non-admin (MREQ-09), by `memberReqSenderNonAdmin`: on the
  punishing path the job's own live `getChatMember`; on the held and paused paths the cached admin list read at the
  moment of the decision (`cachedAdminStatus`: known, and the sender not in it). When the list cannot say, the held
  path outside a pause makes one live `getChatMember` (a creator, an administrator, someone gone and a failed lookup mean
  no delete), and during a pause nothing is deleted and no Telegram call is made, so a pause never spends a call to decide
  a delete. A held member promoted to administrator is never deleted: the promotion's `chat_member` update reaches
  `adminCacheAutoUpdate` (group 0), which invalidates and reloads the admin list, so the member reads as an administrator
  or as unknown, never as a known non-admin (a message handled at the very moment of the promotion, before that update's
  invalidation, is the one window the watcher's own known-admin skip has too). Accepted limit: an unknown-status
  violator's message is not deleted during a pause (the cached list cannot say and a pause forbids the live lookup). Logs
  carry chat and user IDs and outcomes only, never a name, a rule text or a notice text.
- Member requirements, the join (`memberreq_join.go`): `memberReqJoinThenWelcome` is the one entry of both welcome paths. The
  Welcome dependency of `membershipDepsForJoin` (the `chat_member` join and the join service message, after
  `claimRecentJoinProcessing`) and the last step of `finishCaptchaPass` (the button pass and the web pass, so the captcha
  always runs first and the paths cannot drift) both call it, and `captcha.go` no longer calls `SendWelcomeMessage`
  itself. It reads the switch through `memberReqLive()` first (never the variable: it runs on captcha lifecycle goroutines)
  and, while it is false, sends exactly the plain welcome of before, as it does for a chat that is not a supergroup, a bot,
  the bot itself and a Telegram service account (`memberReqNeverChecked`), a settings read that failed and a group with
  every rule off. With a rule on it reads the member's hold fresh through `memberReqHoldRead` (the one hold read of the
  entry and the guard, a test seam): a punished requirement mute, which is the D-08 race of a member who posted before
  their captcha attempt existed, records `welcome_held` through `memberreq.SetHoldWelcomeHeld` and sends no welcome,
  whatever Check on join says. Next, while the AI rule is live (`memberReqAILive`), the entry sets the member's new-member
  marker `xenobot:memberreq:nu:<chat>:<user>` (`memberReqAIMarkJoin`: one `SET` under `raidRedisTimeout`, no-op without Redis, an
  error only logged at debug by IDs) before its Check-on-join branch, so the marker is the join record whether or not Check
  on join is on: a joiner whose call was unanswered keeps it and is judged at their first message, and a member who joined
  with Check on join off is judged at that first message with no call at join (a member whose hold read failed returned to
  the plain welcome before it and gets no marker, the safe direction). With Check on join off the member is welcomed with no
  further read and no `getChatMember`. Otherwise `memberReqEnforce` runs synchronously (`memberReqJoinTimeout`, 15 s, `memberReqFromJoin`) with
  its one live `getChatMember` and, for a rule of the photo, channel or AI kind, the same lookups through the same executor under the 4 s
  `memberReqLookupJoinBudget` (a joiner whose lookup does not finish in 4 s is welcomed, leaves no hold, and is caught at their first
  message, so a raid of joins never parks a dispatcher goroutine for the entry's 15 s; `memberReqJoinThenWelcome` itself is unchanged,
  because `memberreq.AnyRuleOn` reads the eight-rule table, so a group with only the photo rule on is screened at join): a kick or ban sends no welcome, a mute sends none and has stored `welcome_held` on its hold
  at the claim (unless its notice could not be delivered and `memberReqUndeliveredMute` lifted the mute again: the
  executor then answers `memberReqNotApplied` and the joiner is welcomed, Q4), a warn posts its notice and the usual welcome follows (a warn whose limit action kicked or banned is a
  removal and gets none), and a clean member, an exempt one (approved, a live administrator, a bot), a check that could
  not be answered, and a joiner whose Mute is refused because an administrator's restriction is on them (CR-01: a rejoiner
  restricted for good, say; `memberReqNone`, no hold) are welcomed. The settings the entry read are only the pre-filter:
  `memberReqEnforce` reads them again before its claim (WR-02), so a rule that went Off in between punishes nobody. A captcha-failed joiner and a joiner the lockdown guard records for a ban never reach the
  entry. The captcha guard (`memberReqCaptchaGuard`) is the first statement of `unmuteCaptchaUser`, the one choke point of
  every captcha unmute (the pass, `restoreCaptchaPermissions`, restart recovery and the `captcha_muted_users` retry
  worker). While `memberReqLive()` is false it reads nothing and changes no captcha unmute: no hold read, no Telegram call,
  no error (`TestMemberReqCaptchaGuardOffUntilLive`, with a counting always-failing `memberReqHoldRead`). The switch is
  true in production, so the guard reads a hold on every captcha unmute. Once the switch is on it reads the member's hold, and a punished requirement mute, or a pending one whose marker the
  member's live record still carries (`memberReqPendingMuteLive`, one paced `getChatMember`, only for a pending mute hold; a
  read that fails fails closed like an unreadable hold, Q5), makes it re-apply `MutedPermissions` with `until_date`
  the hold's own marker through `memberReqPaced` instead of unmuting, so a captcha pass never frees a held member and the
  marker stays valid for "I fixed it" (D-08). A hold-read error fails closed: the guard returns an error wrapped with the
  chat and user IDs only (`errMemberReqHoldUnreadable`, none of the database's text), `isPermanentUnmuteError` answers
  false for it, and the member stays muted while the caller's own retry applies (a `captcha_muted_users` row that the
  5-minute worker tries again, a kept row, or the logged error of restart recovery). A permanent answer would have made
  the worker delete its row and leave the member muted with no retry. Accepted cost: a passing database fault delays a
  captcha unmute until the next retry that can read, rather than freeing a member the requirements muted. No other mute
  path is edited. `MembershipDeps.Reset` (nil-safe, so every `MembershipDeps` literal without it keeps working) runs in
  `ProcessSingleJoin` after the delivery that won the dedupe claim and before the join is decided, so the join service
  message and the `chat_member` update of one join reset once. `membershipDepsForJoin` and `processSingleNewMember` carry
  the join's own date (`newMember`: `ctx.ChatMember.Date`; `cleanService`: `msg.Date`; `memberReqJoinDate` reads a missing
  date as now) and fill `Reset` with `memberReqJoinReset`. A requirement-muted member's leave and rejoin are invisible to
  the `chat_member` handlers (`ExtractJoinLeftStatusChange` reads restricted to restricted as neither a leave nor a join),
  so the rejoin's service message is what ends that episode: the reset deletes the member's holds created before the join
  date (`memberreq.TakeHoldsBefore`, so a hold the watcher created for this very membership survives) and, for a mute hold
  (punished or still pending, because a restrict whose mark failed or never ran leaves a pending hold with a live marker),
  reads the live record and lifts the mute only while it still carries the hold's marker (`isMemberReqMute`; an
  admin's, staff's or captcha's mute is never lifted), only with permissions from
  `resolveUnmutePermissionsWithLockdown` (`memberReqUnmutePermissions`, `memberReqLiftMute`), and puts the hold back with its
  ID and notice ID (`memberreq.RestoreHold`) when any step of the lift fails, so the next join retries; the member is then
  checked again on join. A crash between the delete and the lift can strand a mute with no hold (accepted: an admin's
  `/unmute` ends it). `leftMember` calls `memberreq.ClearHolds` right after `clearRecentJoinProcessing`, so a kicked member
  who rejoins is checked again; a failure is logged by IDs and never stops the goodbye. Neither the reset nor the leave
  hook is behind `memberReqLive()`: they only delete holds or lift a requirement mute, and while the switch is off no hold
  exists; each costs one statement per join or leave. Nothing of the requirements ever unbans, so a banned member stays
  banned. Known limit: the goodbye after a requirement kick or ban is kept (parity with `/kick`, the captcha kick and the
  warn limit), so with goodbye on every such removal posts one.
- Member requirements, the held release (`memberreq_held.go`, D-21): `memberReqHeldReleased` is the one re-check a held
  member's message gets before the Phase 13 held path (`memberReqDeleteHeld`). A hold ends by a leave, a rejoin, the clean
  predicate and "I fixed it", and the clean predicate runs only in the watcher's clean path, which a group with a lookup
  rule on reaches only for a member whose lookups are cached positive; a held member's messages never ask Telegram, so a
  Warn hold with a photo or channel bit would otherwise never end after the member fixed it, and the watcher would hand
  the runner a job for every message of theirs. The release runs in the job, after the exemption, the hold read and
  before the pause check, and returns true (the executor then returns an empty result: no Held outcome, no delete) only
  when all of these hold: the case is a message with a message ID and a date (a join is never released); the settings read
  again through `memberReqSettingsLookup` without an error (an unreadable one keeps the hold); the sender's names break no
  rule that is on (a member who still breaks a name rule stays held and no lookup is spent on them); every lookup rule the
  hold carries a bit of and that is still on answers pass or inert when run with `memberReqLookupMode{Classify: true, Names: ...}`
  (the sender's current names, which only the AI rule reads, with `IgnoreBaseline` set so no baseline-only pass can release a
  hold carrying bit 128; a hold carrying bit 128 is released after the member renames to
  an ordinary name: the rule judges the new names, a pass writes `nm = h` and deletes the marker, and the predicate then
  deletes the hold) under `memberReqLookupJobBudget` (an unknown, a breach, a cut-off lookup keep the hold; a rule now Off counts as
  released, and only the hold's own lookup bits are asked); and `memberreq.ClearHoldOnClean` with its two second margin
  deleted the row. A hold with name bits only needs no lookup, so a member who fixed their name is released by the same
  call, which keeps the Phase 13 behaviour (a clean message ends a warn hold) true in a group that also has a lookup rule
  on, where the watcher's clean path is no longer reached by a member whose lookups are not cached. The release only
  deletes the hold row: it never punishes, claims, warns, posts or restricts, and it never lifts a mute (for a punished mute
  the predicate deletes the row only when the mute was confirmed more than two seconds before the message, and a member
  the bot muted cannot send, so that message shows an administrator lifted it; otherwise a mute is freed only by "I fixed
  it" or an administrator). A passing lookup is cached by the lookup itself and a missing photo or subscription never is, so
  a held member who still lacks the photo or the subscription costs one paced lookup per message, bounded by the lookup
  pacer, the flights and the runner: accepted (D-24).
- The member requirements runner (`memberReqRunAsync`, `memberreq_watch.go`): a violating message is handed to a job on its
  own goroutine, counted in `memberReqJobs` (a `raidPostTracker`) before `memberReqDraining` is read, capped at
  `memberReqMaxInFlight` (32) by `startBelow` (check and increment in one step), recovering from panics. A full runner sheds
  the job with one Debug-level line (not Warn: a busy group can shed many a second) carrying the chat and user IDs only, and the member's next message is checked again: an
  accepted, logged limit, so under overload a violator's message can stay undeleted until their next message. A lookup
  miss (a member with clean names and no cached lookup positive, after the D-25 skip) is handed to the runner exactly like
  a violator, so it is capped at the same 32, counted in `memberReqJobs`, refused while `memberReqDraining` is set and shed
  with the same one line when the runner is full; 100 messages of one member make one lookup request, because the jobs
  share one flight per member, the flight reads the cache once more before it asks Telegram and writes the positive before
  it returns. With Redis down every message of a member in a group with a lookup rule on is a job (nothing is cached and
  the watcher cannot say the member is clean), by design (D-12): it costs at most 32 jobs, the lookup pacer's one-replica
  fallback interval and shedding, and never a punishment, because a lookup that cannot be answered is never a breach.
  The same cost applies, for the same reason, to a group whose linked channel the bot cannot read only until the bot's
  standing is established as not an administrator: the channel-level `cna` fact (60 s) then makes the channel rule inert for
  the watcher and the executor with no job and no Telegram call, so the cost is bounded by that cache after the first message.
  A standing that cannot be established (a 429, a 5xx, a timeout, a shed) writes nothing and the per-message job stays until
  it can, bounded by the 32 jobs and the lookup pacer.
  Switching the AI spam-name rule on in a large group costs one baseline-only job per distinct poster once and zero provider
  calls: the first message of an established member is a job that records `nm` with `SET NX` and passes with no Claude call
  (`TestMemberReqWatcherAIBurst`), and their next message is satisfied in the watcher and costs no job.
  A basic group is never screened (mute and kick are supergroup methods): the watcher's filter is supergroups only, and the
  page says so with its basic-group line (`settings_mreq_here_basic`, one line while any rule is not Off), so it is a stated
  limit and no longer a silent one.
- Member deletion, edited messages (`member_deletion.go`, Phase 17, DEL-04): with `member:edited` stored as a grace of 30, 60,
  300, 900 or 3600 seconds, a member's message whose `edit_date` is more than the grace after its own `date` is deleted at once
  (the rule judges `edit_date - date`, so a gap equal to the grace is kept, a missing or non-later `edit_date` keeps the
  message, and a message edited twice is judged by its last `edit_date` each time). A message older than 47 hours by its own
  date is skipped with no call and no notice (`deletionDropAge`, Telegram can no longer delete it). The exemptions are judged at
  the edit, in the order of the `MemberDeletion` bullet under Handlers: a creator or administrator, an approved user, a
  `sender_chat` sender, a bot, a `via_bot` message, an automatic forward, a Telegram service ID, the bot itself, a pending
  captcha, a private chat and a Staff Group are kept, and so is every message whose exemption could not be read. Stated limits:
  no copy of the original message is stored, so any edit after the grace counts, a link preview or a caption touch included
  (D-04, a deferred idea; a live check is in `17-SPIKE.md`); a cold admin cache costs one bounded live `getChatMember` per
  edit until it warms (a burst beyond the semaphore keeps the messages); a group where the bot cannot delete other people's
  messages costs one refused call and one live check, then the latch of the deletion core takes over (D-24).
- Scheduled deletion core (`deletion_schedule.go`): `deletionAct` is the one place that decides what happens to a message with
  a delay: a chat ID that is zero or positive (not a group's) returns first, before any read, write or Telegram call, on the
  inline branch as well as the queue branch (SEC-05, symmetric with `deletion.Schedule`'s own refusal); a latched chat returns, a chat that is a Staff Group or cannot be told apart from one (`deletionStaffLookup`, the
  fresh read with `staff.GetStaffGroupFresh` as its default, an error counts as a Staff Group) returns, delay 0 is an inline
  delete and any other delay a queue row at `deletionSentAt(msg.Date)` plus the delay (the message's own date, or now when
  the date is zero, negative or in the future). The Staff Group is refused by the core and by both writers: the watcher, `cleanService`, command deletion and the edit handler
  through `deletionAct`, and `deletion.Schedule` and `deletion.ScheduleBatch` themselves. `deletionSchedule` is the only caller of
  `deletion.Schedule` (through the `deletionQueueWrite` seam; the self-destruct batcher's `memberDeleteBatchWrite` is the only
  caller of `ScheduleBatch`): it refuses a delay outside 0..86400, writes nothing for a latched chat and wakes the
  worker for a row due now. The inline delete (`deletionDeleteNow`) runs on a goroutine that starts with
  `defer error_handling.RecoverFromPanic`, derives its context from `deletionContext()` (cancelled by the worker's stop) and
  is counted in `deletionInline` with a cap of `deletionInlineMax` (64): a call beyond the cap, a delete the pacer shed
  (`ratelimit.ErrRateLimited`) and a delete whose own `deletionInlineTimeout` (15 s, a variable only for tests) ran out inside the
  pacer's wait while the deletion root is still live (a flood-control block longer than that, under the pacer's `MaxWait`;
  `deletionInlineShed`) become a queue row due now plus a wake instead of parking goroutines or losing the message; a delete
  cut off by a cancelled root (shutdown) writes nothing and is lost; a `gone` answer sets the
  `gone` latch, a refused one is dropped with no log line (a refused `service:*` or `member:*` one first decides the service latch through
  the live right check of `deletionDecideServiceLatch`, in the same goroutine and on a context derived from the deletion root,
  at most once per chat per 10 minutes behind the `xenobot:delete:chk:<chat>` guard (SEC-02); a bot kind never asks, and only a
  live `cannot` answer writes the latch) and any other failure loses that one message. `deletionClassify` is a
  table of predicates (retryFree, gone, refused, else retry) that matches on lower-cased fragments and codes, never one string.
  Logs carry the chat ID only, never a message ID, text or member.
- Deletion worker (`deletion_worker.go`, `deletion_right.go`): `StartDeletionWorker` runs a pass at start, then one per
  `deletionWorkerTick` (1 s) or wake, a pass being cycles back to back until one settles nothing; `runDeletionCycle` starts with
  `defer error_handling.RecoverFromPanic`. The cycle order is fixed (research S-05): release stale claims, claim up to 1000
  rows with one conditional update read by token (`deletionBatch`; about 0.1 ms with 520,000 pending rows, far under the 90 s cycle guard and the 2 minute stale claim), drop the rows whose message is over 47 hours old, then per chat in
  ascending chat ID order: the latch (a `gone` value drops every kind of the chat, a `service` value drops its `service:*` and
  `member:*` rows (`deletion.NeedsDeleteRight`) and lets `bot:*` through), a fresh Staff Group read through `deletionStaffLookup` (a row drops the chat's rows with no
  call, an error releases them free), the self-destruct rule screen, then one paced `deleteMessages` call per chunk of at most 100 IDs. A success
  completes the chunk. A failure is read by `deletionClassify`: retry-free (a 429 past the pacer's retries, a shed pacer, a
  cancelled context) releases every unsettled row free and ends the cycle, so the next cycle's first call fails at once
  under the shared block with no request; gone sets the `gone` latch and drops the chat's claimed and pending rows;
  anything else falls back to one `deleteMessage` per ID, each classified alone: done and refused (not found, can't be
  deleted, any other 4xx) drop the row quietly, a 5xx or timeout releases it counted (an attempt and a 60 s backoff on `delete_at`). Every row write (`Complete`, `Release`,
  `DropChatPending`, the latch) runs on `context.WithoutCancel` with its own 5 s bound through `deletionCycle.writeContext`,
  never the run context a shutdown cancels. The cycle logs one debug line per chat batch with counts and the chat ID, and
  never a message ID, a claim token or text (`TestDeletionWorkerLogsNoMessageIDs`); a dropped row has no line.
  Throughput (D-32): a chat costs one paced call per chunk of 100 per cycle, so a cycle makes at most the sum over its chats of
  the rows of the chat divided by 100, rounded up, calls (40 chats of 25 due rows are one cycle of 40 calls,
  `TestDeletionWorkerManyChats`); with N chats due together that drains about 10,000 divided by N rows a second per chat,
  capped at 1,000 a second by the pacer's 100 ms interval. The self-destruct rule screen (`screenSelfDestruct`, D-26b) runs after
  the Staff Group read and before the first chunk: one cached `deletionRulesLookup` per chat per cycle on the cycle context
  judges the chat's claimed `member:selfdestruct` rows, which are completed with no call when the rule is absent or holds a
  value `deletion.ValidateRuleDelay` refuses (a row the cycle has not yet claimed and screened is never deleted after the owner
  switched it off; a batch the worker had already claimed and screened before the switch can finish within its cycle, up to the
  90 s guard, like Phase 16's accepted NEW-01: one deletion the owner just declined, SEC-17-05) and put back free, with no attempt counted, when the rules cannot be read (unknown never deletes; an uncounted release leaves
  `delete_at` alone, so the next 1 s tick claims the rows again, and the line that says so goes through an hourly per-chat gate,
  `deletionScreenWarn`, so a rules fault logs once per chat per hour and never once per cycle,
  `TestDeletionWorkerScreenLogThrottled`); the rows of every other kind pass untouched (`TestDeletionWorkerScreensSelfDestructOff`).
  The service latch is set only after a live check: when a `service:*` or `member:*` message is refused with a message-level answer, once
  per chat per cycle `deletionDecideServiceLatch` reads the bot's own member record through the pacer
  (`deletionReadBotRight`, classified by `deletionClassifyBotRight` from status and error code only, never a description:
  creator can; an administrator can when it has the delete right or the flag is not trusted; member, restricted, left, kicked,
  a 400 and a 403 cannot; a 429, a 5xx, a transport error, a timeout, a shed pacer and a null or unrecognised answer are
  unknown). Only `cannot` latches the chat for the kinds that need the right (`service:*` and `member:*`) and drops its pending
  rows of both prefixes (`deletionServicePrefix`, `deletionMemberPrefix`, one `DropChatPending` each); `can` and unknown only
  drop the one refused row. The worker's claimed-row drop after a `cannot` covers the same kinds (`maybeLatchService`). The worker has no chat type, so it decides whether to trust the administrator flag by the chat ID
  alone (`deletionTrustAdminFlag`, SEC-02): for a supergroup or channel ID (at or below -1000000000000, the Bot API ranges)
  the flag is reliable, so an administrator without `can_delete_messages` reads as cannot and the chat is latched for service
  kinds; for a basic group's ID (-1 to -999999999999) and for any other ID the flag is not trusted and an administrator is
  never latched, which avoids a false latch in a basic group whose administrator reads `can_delete_messages` false, at the
  cost of one refused call per notice there (bounded by the pacer and by the inline decision's once per 10 minutes). A missing
  right never stops `bot:*` rows, because a plain-member bot can delete its own messages. The settings page reads the right
  through the same `deletionReadBotRight`, trusting the flag outside basic groups. After the stop cancels the root, a
  delete-now starts no goroutine and takes the durable path (a row due now), so it resumes after a restart.
- Member deletion, the self-destruct batcher (`member_deletion_batcher.go`, Phase 17): the self-destruct watcher only offers
  entries (`memberDeleteOffer`: one non-blocking send into a buffered channel of 4096, `memberDeleteQueueSize`; a full channel, a
  draining process and an entry of another kind are refused, and a refusal keeps the message) and never touches the database,
  `deletionAct` or `deletionSchedule`. The batcher goroutine, started and stopped with the worker (`memberDeleteStart`
  in `StartDeletionWorker`, `defer error_handling.RecoverFromPanic`, each flush under its own recovery), flushes every 300 ms
  (`memberDeleteFlushEvery`) or at once when 100 entries are buffered (`memberDeleteFlushAt`, a non-blocking kick). The flush
  order is fixed: take what is buffered (at most one buffer's worth), merge entries of one `(chat, message)` to the earliest
  time, then per chat in ascending chat ID one `deletionRulesLookup` (an unreadable rule sheds the chat's entries; a
  `member:selfdestruct` rule that is absent or not accepted by `deletion.ValidateRuleDelay` drops them as correct, not a shed,
  D-26a), one `deletionLatched` read of the chat's delete-right latch (a latched chat's entries are shed as `no delete right` and
  their messages stay: the batcher bypasses `deletionAct`, so it reads the latch itself, WR-02; a Redis error is "not latched" and
  never blocks a write), one exact `deletion.CountPending` bounded by the ceiling (`memberSelfDestructCeiling`, 20,000, through the
  `memberDeleteCountPending` seam: a count that fails sheds the chat's entries, because unknown never deletes, D-33), the entries
  past the ceiling shed latest first, and then one `memberDeleteBatchWrite` (`deletion.ScheduleBatch`: statements of at most 100
  rows, the Staff Group refused inside it, so the flush makes no second read) over every kept entry of every chat. A write that
  returns an error sheds what it did not write and is logged once an hour by chat count. Each flush's screening runs on
  `context.WithTimeout(context.WithoutCancel(deletionContext()), deletionRecordTimeout)`, never the cancelled run context, and
  its batch write runs on a context of its own (`memberDeleteWriteContext`: `context.WithoutCancel` of the flush's context under
  `memberDeleteWriteTimeout`, 5 s), so a slow screening that used up the flush's budget cannot make the write of the entries it
  already screened fail (IN-02); the final flush of a stop keeps its one 2 s context for the write too
  (`TestMemberDeleteFlushWriteOwnContext`). A flush wakes the worker only when a written entry is already due. Shed reasons are counted separately in atomic counters (full,
  stopping, ceiling, rules unreadable, count unreadable, write failed, no delete right) and a shed logs at most one Warn per chat per hour with the
  chat ID and the reason name only, never a message ID (`memberDeleteShedWarn`, a map of at most 10,000 chats that forgets
  entries older than an hour and, when none can be forgotten, logs nothing more for a new chat after one process-wide line).
  The ceiling bounds the table: 20,000 queued rows support at most 20000 divided by the delay messages a second per chat (1 min
  333/s, 5 min 66/s, 10 min 33/s, 1 h 5.5/s, 6 h 0.9/s, 24 h 0.23/s), past which new messages are kept, not deleted. The
  batcher makes database writes only and never a Telegram call; it adds no Redis key. `TestMemberSelfDestructBatcherQueues`,
  `TestMemberSelfDestructBatcherSheds`, `TestMemberSelfDestructBatcherLatch`, `TestMemberSelfDestructBatcherOffRace` and `TestShutdownEndsMemberDeletionBatcher` hold it.
- Member deletion, self-destruct (`member_deletion.go`, Phase 17, DEL-05): with `member:selfdestruct` stored as 60 s, 5 min, 10 min,
  1 h, 6 h or 24 h (`deletion.ValidateRuleDelay`; any other stored value is Off), every message of a real member in a group or
  supergroup (text, media, stickers, polls, commands, forwards, replies, each item of an album, `via_bot` messages) is queued by
  the batcher at its own date plus the delay and deleted by the worker (D-09), under the deletion pacer's own budget. What
  never queues, each unknown included (D-33): a creator or administrator and anyone whose admin status could not be read, an
  approved user and anyone whose approvals read failed, `sender_chat` senders (anonymous admins, channels, a linked channel's
  automatic forward), bots and the bot's own messages, Telegram service IDs, every service message (the service rules own
  them), a private chat, a Staff Group (`deletion.ScheduleBatch` refuses it and fails closed on a read error, DEL-07) and a
  member whose captcha is pending (group `-10` holds and ends that update). Pinned messages stay (D-11): a `pinned_message`
  service message drops every pending row of the message it names, whatever its kind (`deletion.DropPendingMessageAnyKind`:
  exactly its chat, message and the pending state, so a member's self-destruct row and the row of a bot message an admin
  pinned, a welcome, the rules or a punishment reply, both go; an acting row is left to the worker; I2), and the bot's own `/pin` does the same through the hook in `pins.go` after its successful
  `pinChatMessage`, because the pin service message the bot causes has a bot sender that a watcher without `SetAllowBot` never
  sees. `memberDeletePinned` first notes the pin in a small bounded in-process set (`memberPinnedNotes`: `memberPinnedTTL` 10 s,
  `memberPinnedMax` 4096, expired notes pruned on every write, the oldest evicted when full, on the replica that handled the
  pin) which the flush consults right before its write (`memberDeleteDropPinnedEntries`, counted in `memberDeletePinnedDropped`,
  correct and not a shed), so a message pinned while it sat in the buffer or in the flush's screening is dropped instead of
  written; it then drops the pending rows through the `memberDeleteDropPinned` seam, retried once on a fresh context because the
  pin event is never delivered again (`TestMemberSelfDestructPinRace`). A pin in a chat whose cached rules hold no
  delete rule at all (`memberDeleteRuleStored`, one cached read; any stored rule, a member or a bot kind, counts, and an
  unreadable rule counts as stored, the old behaviour) notes nothing and makes no database call, so a Staff Group or a chat
  that never used a rule pays no synchronous write in group `-8` (`TestMemberDeletePinnedNeedsRule`,
  `TestMemberDeletePinnedAnyKind`); unpinning queues nothing, and `/permapin` pins a message the bot sent, which is never queued. Switching Self-destruct
  Off drops the chat's pending self-destruct rows in the same write (`RemoveRule`), and turning it on or changing the delay
  drops nothing: rows queued under the old delay keep their time (D-12). Accepted limits, stated and not tested as wanted
  behaviour: a pin that lands after the worker claimed its row still deletes it, and a pin handled by another replica while the
  message sits in this replica's buffer is not seen here (the in-process pin set below closes the buffer window on the replica
  that handles the pin only); a pin by another bot is never seen; exemptions are judged at send time, so a member approved or
  promoted later still loses messages already queued; a command message deleted by command deletion leaves a self-destruct row
  whose later delete is refused quietly. Rolling-deploy caveat (accepted, like the others here; SEC-17-04): until every replica
  runs the new code, an old-code worker claims `member:*` rows without the self-destruct Off screen and with a service-only
  latch (so it can still delete a self-destruct row after Off, and keeps trying in a chat where the bot cannot delete); the
  window ends when the old replica is replaced and costs at most the rows queued meanwhile. A busy group keeps pace: the burst is offered with no write, the worker claims
  `deletionBatch` (1000) rows a cycle and makes at most one `deleteMessages` call per 100 rows of a chat, so 3000 messages are 30
  paced calls on the `xenobot:delete:pace:*` keys that no reply ever touches (`TestSelfDestructBusyGroup`: the burst, a command
  answered under a blocked pacer, a 429 that leaves rows pending with no attempt counted, and the ceiling).
  `TestMemberSelfDestructQueuesMessages`, `TestMemberSelfDestructKeeps`, `TestMemberSelfDestructPinnedStays`,
  `TestMemberSelfDestructOffCancels`, `TestMemberSelfDestructNeverEndsUpdate`, `TestMemberContentMessageExcludesServiceFields`
  and `TestMemberDeletionStaffGroupNeverTouched` (all three member rules, a Staff Group and a failing Staff Group read) hold it.
- Event messages (`event_message.go`, Phase 21): a group's stored message for a manual punishment (`chat_event_messages`,
  see Data) replaces the success reply of that event. `(c *moderationCtx) replyEvent(eventReply{...})` runs in the reply
  step of the moderation pipeline, after `execute` applied the punishment, so a message never delays, undoes or skips a
  punishment (D-03). It reads `eventmsg.Get` through the seam `eventMessagesLookup` under `eventMessageReadTimeout` (2 s,
  a variable): a read error is one Warn with the chat ID and the event and the default; no row, and a row with no text,
  media or buttons and Silent off, send the default through the site's own send (for the moderation pipeline `c.Msg.Reply`
  queued under `bot:punish_manual`, the call `sendSuccess` makes), literally the call the site made before Phase 21 (`TestLegacyModerationRequests` pins every byte and is never re-recorded); Silent, honoured only from a
  successful read, posts and schedules nothing. A send site builds its default first (the ban's is `banDefaultReply`, an
  `eventDefaultReply`: the same `Sprintf`, mention, `moderationReasonLine` and Unban keyboard as before) and hands it to
  `replyEvent` with the event key, the target (`eventTargetOf` of its `getChat` answer) and the `eventValues` (reason,
  duration, until). A custom message is built by `composeEventMessage`: with a stored text, `renderEventText` turns every
  event placeholder (`eventTokenNames`: `reason admin duration until action count limit window`) into a sentinel
  (`eventTokenSentinel`, `<<xenobot-event-NAME>>`, which cannot come from a stored HTML text), lets
  `formatting.FormattingReplacer` fill the Welcome placeholders for the target and the group and add the `{rules}`
  button, then puts each escaped value (`eventPlaceholderValues`) in one pass, so a reason holding `{first}` and a name
  holding `{reason}` stay as typed and an unknown `{word}` stays; a placeholder with no value is empty (D-09), `{until}`
  is `formatChatTime` in the chat's zone, and `{count}`, `{action}`, `{limit}` and `{window}` are owned by the event and
  empty for the manual events (never the member count, so no `getChatMemberCount`). The default's separate Reason line
  is not added to a custom text (D-11); `eventReply.Note` (the `/unmute` lockdown note) follows a custom text on a new
  line. With no stored text the default text is the text and only the media and buttons are custom. The keyboard is the
  bot's own rows of the default (`eventBotRows`, the Unban row of a ban) followed by the custom and rules buttons, none
  when there are neither. It is sent with `media.SendGreetingMessage` as a reply to the command
  (`allow_sending_without_reply`, link previews off, HTML, the topic of a topic message) and queued with
  `scheduleBotMessage(sent, deletion.KindBotManual)`, the default's kind (D-15). When Telegram definitely refuses it
  (`eventMessageRefused`: `isTelegramClientError`, a 4xx other than 429, or `media.ErrNoPermission`), the default is sent
  once through the site's own send with one Warn naming the chat ID and the event; a 429, a 5xx or a transport error is
  returned as the default's send error always was, with no second send. `{admin}` is the acting admin's escaped full
  name, and the translated `eventmsg_admin_anon` (the group's language) for an anonymous admin (`actorIsAnonymous`: the
  update's `eventAnonActorKey` mark set by `markAnonymousActor`, or a sender that is the group itself in AnonAdmin mode);
  it never names the Staff Group (D-12). A stored text is one text for every language (D-02). No log line carries a
  stored text, caption, button name, link or file ID (`TestEventMessageLogsCarryIDsOnly`). All seven manual events go
  through it (plan 21-05, EVT-01, D-16): `ban` (`/ban`, `/dban`), `tban` (`/tban`), `kick` (`/kick`, `/dkick`, both
  through `kickReply`), `mute` (`/mute`, `/dmute`, both through `muteReplyWithButton`), `tmute` (`/tmute`), `unban`
  (`/unban` of a member) and `unmute` (`/unmute`), each default built by its own `eventDefaultReply`: `banDefaultReply`,
  `tbanDefaultReply`, `kickDefaultReply` and `unbanDefaultReply` in `bans.go`, `muteDefaultReply`, `tmuteDefaultReply`
  and `unmuteDefaultReply` in `mute.go`, each giving exactly the bytes the site sent before (the reason line through
  `moderationReasonLine`, which replaced `moderationReasonSuffix`). `/tban` and `/tmute` fill `{duration}` (the
  command's own duration text, `2 hours`) and `{until}` (`eventUntil` of the `until_date` the punishment carried, in the
  chat's zone); every other event leaves both empty. `/unmute` builds its default without the lockdown note
  (`unmuteDefaultReply`), appends `"\n" + note` during an active lockdown exactly as before and passes the same note in
  `eventReply.Note`, so a custom unmute text is followed by it too (a failed lockdown read skips the note for both).
  `verifyAnonymousAdmin` calls `markAnonymousActor(ctx)` right before `HandleAnonymousAdmin`, after the live admin check
  of the tap, so a command re-entered after the proof reads `{admin}` as "an admin" although its sender is the tapper
  (MSG-03); the mark lives in that update's `ctx.Data` alone and nothing else sets it. The channel `/ban` and `/unban`
  replies act on a channel, are not events and keep `replySuccess` and today's text whatever is stored, and the silent
  variants (`/sban`, `/skick`, `/smute`) send nothing as before whatever is stored (D-14). `TestEventMessageBanEndToEnd`,
  `TestRenderEventText`, `TestEventMessageCompose`, `TestEventMessageFallback`, `TestEventMessageAnonymousAdmin`,
  `TestEventMessageSites` (the six other events, custom and with nothing stored, the lockdown note included),
  `TestEventMessageSilentVariants` and `TestEventMessageAfterAnonymousProof` (`event_message_sites_test.go`) hold it (toolkit
  `event_message_env_test.go`: `eventMsgCleanup`, `eventMsgStore`, `eventMsgStoreRow`, `eventMsgFailingClient` with
  `eventMsgRefuseOnce`, on plan 21-01's `newModerationGoldenSite`). Since Phase 22 the group part returns what it posted as
  an `eventGroupPost` (the message and the keyboard rows it was sent with, the default's `eventBotRows` through
  `sendDefaultPost` or a custom message's composed rows, none when Silent or the send failed) and the reply ends with the
  private copy offer (`offerReplyPM`, the PM copies bullet below), which never changes the group reply or its error.
  Since Phase 23 (plan 23-02, D-20, D-21) the engine is generic: an `eventSite{Bot, Chat, Tr, Actor, ReplyTo, ThreadID,
  Kind, Automatic, SendDefault}` says where and how one send site posts (the group, its translator, the acting admin,
  empty for an automatic action, which reads "an admin", the message replied to and the topic, 0 for none, the deletion
  kind, whether an automatic rule raised it, and the site's own default send, exactly its call before custom messages),
  and `postEvent(site, r)` runs the one bounded read (a read error: one Warn and the default), the group step
  `postEventGroup(site, r, msgs)` (Silent, the default through `sendDefaultPost`: `site.SendDefault` then
  `scheduleBotMessage(sent, site.Kind)`, or the custom message at `site.ReplyTo` and `site.ThreadID` queued under
  `site.Kind`, with the refusal fallback once) and then `offerReplyPM(site, r, msgs, post)`, which takes the actor, bot,
  chat and translator from the site and passes `site.Automatic` on as the offer's `ByRule`, so the private copy of a reply an
  automatic rule raised counts against the per-group cap (plan 23-05, D-28). `(c *moderationCtx) replyEvent` is a thin wrapper, `postEvent(c.site(), r)`, whose
  site is exactly what the reply step used (a reply to the command, its topic for a topic message, `bot:punish_manual`,
  the default through `c.Msg.Reply`, the issuer with `actorIsAnonymous`), so `TestLegacyModerationRequests` is unchanged;
  `replySuccess` and `sendSuccess` stay for their other callers. `eventReply` gains `KeepRows` (the bot rows a custom
  message keeps; nil means the rows of `Opts`, the Unban row of a ban) and `KeepRowsLast` (put them after the custom and
  `{rules}` buttons), both set by the site and never by the stored row; `eventValues` gains `Action` (the translated word),
  `Count` and `Limit` (0 renders as nothing, else the number) and `Window`, all escaped by `eventPlaceholderValues`;
  `eventDefaultInput` gains `Count`, `Limit`, `Action` (the mode word), `Reasons` and `Rows` (the bot rows the site
  computed), so the default builders stay pure. The warn (EVT-02, the `warn` event) is the second site: `warnThisUser`'s
  below-limit branch builds `warnSite` (a reply to the triggering message, the command or the member's own message for an
  automatic warn, no topic, `source.deletionKind()`, `Automatic` for `warnSourceAuto`, the issuer of `/warn`, `/dwarn` and
  `/swarn` as the actor and none for the blacklist's and the forward blocklist's warns, the default through
  `b.SendMessage`) and `warnEventReply` (the default from `warnDefaultReply` in `event_message_auto.go` with the bot's
  row, Remove warn and the Rules button while the group's rules are set, plus the reply to the triggering message; the
  values reason, count and limit; `KeepRows` the Remove warn row alone with `KeepRowsLast`, so a custom warn keeps Remove
  warn last and drops the default's Rules button unless its text has `{rules}`, D-05, D-15) and posts through `postEvent`.
  A Silent warn stores the warn and posts nothing (no Remove warn button, admins use `/rmwarn`). The warn limit (plan
  23-04, the `warnlimit` event) goes through the same `warnSite` only when the limit action took effect
  (`res.LimitApplied`): `warnLimitEventReply` builds the default with `warnLimitDefaultReply` (the mode word, the count,
  the limit and the stored reasons, an empty keyboard) plus the reply to the triggering message, the values the reason of
  the warn that reached the limit, the count, the limit and `eventActionWord(tr, res.Mode)`, and no kept row (the default
  has none, so a custom message has no bot row, D-15); the warns are reset before it posts, and a Silent warn limit posts
  and queues nothing while the limit action and the reset still happen. A stored mode the code applies nothing for
  (`tban` or `tmute` with no duration, empty: `LimitReached` without `LimitApplied`) is not an event and keeps today's send
  exactly (`warnPostLimit`, D-10), and a refused limit action posts nothing as before. Since Phase 26 (plan 26-02, TUNE-01)
  the warn limit can be timed: `applyWarnLimitAction(ctx, b, chat, user, mode, secs)` keeps its three untimed branches byte
  for byte (`applyWarnLimitUntimed`) and sends a `tmute` or `tban` whose duration is valid (`autoActionEffective`) through
  `applyTimedPunishment` (`punish_timed.go`), the one helper of every timed automatic punishment: a timed mute is
  `restrictChatMember` with `MutedPermissions` and `until_date`, a timed ban `banChatMember` with `until_date`, the end
  computed from `punishNow()` immediately before the request with no pacer or wait in between, so the request and
  `{until}` carry one value (D-11). An end that `extraction.TemporaryUntilDate` refuses or that is under `punishMinLead` (35
  s) away (`punishUntilTooClose`) is never sent, so a timed punishment can never become permanent: the helper returns
  `errPunishTimeRanOut` with one hourly-gated Warn naming the chat (`punishTimeRanOutWarn`), and the warn limit then
  punishes nobody (`punished` false, a Warn naming the chat and user IDs, the warn kept and nothing reset). The requests
  take no context, like the untimed punishments, so an in-flight timed restrict or ban is bounded only by the bot's HTTP
  client timeout (30 s), never by a shorter per-request bound (D-12). `warnApplyResult` gains `Secs` and `Until`, set only
  when an effective timed action took effect. For such an action `warnLimitDefaultReply` reads `warns_limit_tmuted` or
  `warns_limit_tbanned` (`warnLimitTimedKeys`, with `{count}`, `{limit}`, `{user}` and `{duration}`) only when
  `eventDefaultInput.Secs` is set, and every untimed and inert default stays byte for byte; `warnLimitEventReply` fills
  `{duration}` (`punishDurationLabel`: the group's language form built from the `staff_act_duration_*` keys with the
  largest unit that divides the seconds evenly, `2 год`) and `{until}` (the end date the request was sent with, through the
  engine's `formatChatTime` in the chat's zone), and `{action}` reads the mute or ban word (`eventActionWords` maps `tmute`
  and `tban` to the mute and ban keys, which a site asks for only for an effective timed action). Every other automatic
  event but the flood's timed punishment (below) and every untimed action leaves `{duration}` and `{until}` empty, as before (D-16). The message keeps its deletion
  kind (`bot:punish_manual` for `/warn`, `bot:punish_auto` for a rule's warn, D-04). `{action}` is a translated word in the group's language,
  `eventActionWord(tr, action)` (`event_message_auto.go`): `eventmsg_action_warn`, `_mute`, `_kick` and `_ban`, short
  participles that read after the member's name or after a label (`tmute` and `tban` read the mute and ban words since
  Phase 26), and the empty string for any other action (an inert mode); the warn fills it with the warn word. The flood's `{reason}` is `floodEventReason(tr)`
  (`eventmsg_reason_flood`). The flood (plan 23-04, the `flood` event, EVT-03) is the next site: `checkFlood` keeps its
  exemptions and deletes, applies the punishment through `floodPunish` and hands the notice to `floodNotice` (`antiflood.go`), whose site has no
  reply, the flooding message's topic (`ThreadID` and the default's `MessageThreadId`), `bot:punish_auto`, `Automatic`,
  no actor ("an admin") and the default through `helpers.SendMessageWithErrorHandling` (its restricted-chat skip
  included); the target is `eventSenderTarget` of the sender (a user's names, or a sender chat's ID and title), the
  default `floodDefaultReply` with the switch's rows, the values the flood reason, the burst's message count, the flood
  limit and the action word, and `KeepRows` nil, so a custom flood message keeps the Unmute or Unban row first (D-15).
  Only a mute, a kick, a ban or an applied timed mute or ban is the event; a stored inert action (`warn`, or `tban` or `tmute`
  with no duration) applies nothing and keeps today's notice through `sendDefaultPost` (D-10). `checkFlood` logs a send error
  and returns it as before. Since Phase 26 (plan 26-04, TUNE-01) the flood can be timed: `checkFlood` builds
  `autoPunishment{Action, Secs}` from the stored row (`antiflood_settings.action_secs`), checks the bot's restrict right for
  every action `autoActionEffective` accepts (mute, kick, ban and a timed action with a duration; warn and an inert timed
  action need none, as before) and calls `floodPunish(b, chat, tr, user, p)`, the one place the flood's action is decided
  (plan 26-09 adds the escalation ladder there). Its mute, kick and ban branches are the old switch moved unchanged (the same
  requests, the Unmute row of a mute, the Unban row and `banChatSenderChat` of a banned sender chat, nothing and no notice for
  a sender chat under mute or kick); an effective `tmute` or `tban` goes through `applyTimedPunishment` (the timed mute keeps
  the Unmute row, the timed ban carries none, the end date recorded on the punishment), and a sender chat under a timed
  action gets nothing and no notice (D-13: a sender chat has no timed form). The timed request takes no context, so an
  in-flight timed restrict or ban is bounded only by the bot's HTTP client timeout (30 s), like the untimed ones (D-12). An end
  date refused locally (`errPunishTimeRanOut`) punishes nobody and posts today's inert notice. `floodNotice` takes the
  punishment as applied and the limit: for an applied timed punishment the default reads `antiflood_checkflood_timed_mute` or
  `_timed_ban` (`floodTimedKeys`, `{user}` and `{duration}`) and the values fill `{duration}` (`punishDurationLabel`) and
  `{until}` (the end date the request carried, in the chat's zone); the flood's private copy then adds its Until line
  (`UntilLine`). `checkFlood`'s cyclomatic complexity went from 31 to 21 (`TestFloodTimed`). The blacklist
  (plan 23-04, the `blacklist` event) and the forward blocklist (the `fwdblock` event) share one site and reply
  (`listNoticeSite`: no reply, no topic, `bot:punish_auto`, `Automatic`, no actor, the default through `b.SendMessage`;
  `listNoticeReply`: the default from `blacklistNoticeDefaultReply`, the values the reason and the action word, no count,
  limit or kept row). `blacklistWatcher` deletes the matching message, keeps its warn branch, and for any other action builds
  `autoPunishment{Action, Secs}` from the matched word (`blacklists.action_secs`); an action `autoActionEffective` refuses
  (`none`, a timed action stored with no duration, a stored value the watcher applies nothing for) posts nothing, as before
  (D-08). Otherwise it calls `blacklistPunish(b, ctx, user, p)` (plan 26-05, the one place the blacklist's punishment is
  decided; plan 26-09 adds the ladder there), whose mute, kick and ban branches are the old switch moved unchanged (a mute or a
  kick of an anonymous channel sends nothing and posts nothing, a ban of one is `banChatSenderChat`), and whose effective
  `tmute` or `tban` goes through `applyTimedPunishment` with the end date recorded on the punishment; a sender chat under a
  timed action gets no request and no notice (D-13), and an end date refused locally (`errPunishTimeRanOut`) punishes nobody
  and posts nothing, the blacklist's inert path, as the flood keeps its own inert path. The watcher adds no restrict-right
  check of its own (it never had one; `IsBotAdmin` is its gate, as before). The timed request takes no context, so an
  in-flight timed restrict or ban is bounded only by the bot's HTTP client timeout (30 s), like the untimed ones (D-12). It
  then calls `blacklistNotice(b, ctx, user, applied, reason)` with the punishment as applied and the reason the default shows
  (the stored reason filled with the matched word), which the engine escapes in `{reason}` while the untimed default splices
  it as today (D-14); `listNoticeReply(tr, event, target, p, reason)` fills `{duration}` (`punishDurationLabel`) and `{until}`
  (the end date the request carried) only for an applied timed punishment (`p.Until > 0`), and the blacklist's private copy
  then adds its Until line (`UntilLine`). `blacklistWatcher`'s cyclomatic complexity went from 30 to 26 (`TestBlacklistTimed`).
  Its warn action is the `warn` event. A punishment or send error is logged and returned as before. The
  forward blocklist's site is `forwardBlockNotice` (the forward blocklist watcher bullet). The default
  texts never use these words: the flood's default keeps its untranslated English `muted`, `kicked` or `banned` (D-13, D-14). The Automatic
  family's default replies all live in `event_message_auto.go` (D-22), each an `eventDefaultReply` that returns the text
  and options its site sent before custom messages, byte for byte: `warnDefaultReply` (the warn, with the site's rows),
  `warnLimitDefaultReply` (`warns_limit_kicked`, `_muted` or `_banned` by `Action`, none for an inert mode, then each
  escaped reason; an empty keyboard), `floodDefaultReply` (`antiflood_checkflood_perform_action` with the full name and
  the English word, the site's Unmute or Unban row by value, the site adds the topic; an applied timed action reads
  `floodTimedKeys` only when `Secs` is set) and `blacklistNoticeDefaultReply`
  (shared by the blacklist and the forward blocklist: `blacklists_bl_watcher_{muted,kicked,banned}_user` with the full
  name and `Reason` spliced unescaped, `formatting.Shtml()`; an applied timed action, `Action` `tmute` or `tban` with `Secs`
  set, reads `blacklists_bl_watcher_tmuted_user` or `_tbanned_user` instead (`blacklistNoticeTimedKeys`: `{user}` the
  mention, `{duration}` and `{reason}` HTML-escaped, unlike the untimed default's kept quirk), which also serve the forward
  blocklist's ladder steps of plan 26-09). Each is called by its send site and by the Messages page's event
  table (the `Default` of `settingsMsgAutoEvents`, for the previews). `warnThisUser` logs a send error and returns it as before
  (`TestLegacyPunishmentNoticeRequests` pins every warn byte for a group with nothing stored, `TestEventMessageWarn` the
  custom warn, `TestEventMessageWarnLimit` in `event_message_auto_sites_test.go` the custom warn limit, the automatic one,
  the inert mode and Silent, `TestEventMessageFlood` a custom mute in a topic, a sender chat's ban, the inert action and
  a refused custom message, `TestEventMessageBlacklist` a custom ban, a sender chat's ban, the warn action as the warn
  event and nothing stored, `TestEventMessageForwardBlock` a stored text with every placeholder that names neither a
  sentinel source nor a sentinel Staff Group, and one real forward through the watcher).
  Since Phase 24 (plan 24-02, D-24) `eventSite` has optional hooks whose zero value is every earlier site's behaviour:
  `SendCustom func(media.GreetingMessage) (*gotgbot.Message, error)` sends a composed custom message (nil:
  `media.SendGreetingMessage` to the site's chat) and `Schedule func(*gotgbot.Message)` takes what the group step posted,
  default or custom alike, even a nil message (nil: `scheduleBotMessage(sent, site.Kind)`); `postEventGroup` and
  `sendDefaultPost` call them through `site.sendCustom` and `site.schedule`. `postEventSent(site, r) (eventGroupPost, error)` is
  the whole post (the read, the group step, the private copy offer) and returns what the group step posted; `postEvent` wraps it
  and returns only the error. The failed captcha (EVT-04, the `captcha` event) is the first screening site:
  `handleCaptchaTimeout` keeps every step up to the failure action (the claim, the challenge delete, the live `getChatMember`,
  now read as the member's names and username with `{Id, FirstName: "User"}` on an error, the action and its settle) and then
  calls only `postCaptchaFailureNotice(bot, chatID, tr, target, action, stored)` (`event_message_auto.go`; `captcha.go`
  names no engine identifier and no deletion producer). Its site is a supergroup chat whose title is the stored `chats` row
  (`chats.GetChatSettings`, no Telegram call), no actor ("an admin"), no reply and no topic, no kind, `Automatic`, the
  default through `helpers.SendMessageWithErrorHandling` with `captchaFailureDefaultReply`'s options (the HTML parse mode
  alone) and `Schedule` `captchaFailureNoticeDelete`, the in-process `time.AfterFunc` delete after
  `captchaFailureNoticeLife` (30 s, a variable for tests) with its panic recovery, so the notice, custom or default, never
  enters the deletion queue (DEL-07). `captchaFailureDefaultReply` returns `buildCaptchaFailureMessage`'s text (the mention
  of the first name, `User` when empty, and the held count) byte for byte; the values are `{action}` the failure action's
  word, `{count}` the held messages and, for a mute, `{until}` the end of the 24 hour mute. The timer, the cleanup tick,
  restart recovery and the web check's `Fail` and `Expire` all reach `handleCaptchaTimeout`, so one site covers the timeout
  and a failed web check, and their claimed and applied results are unchanged (`TestEventMessageCaptcha` in
  `event_message_screening_test.go`: the timer with a custom text and two held messages, its self-delete and no queue row with
  every bot kind at 60 s, a failed web check with a custom text, nothing stored, a refused custom message replaced by the
  golden default, Silent). The rest of the engine's Phase 24 vocabulary (D-24) is all optional with today's behaviour as the
  zero value: `eventSite.Admit func(ctx context.Context) bool` is an admission gate (nil: always admitted), asked once after
  the read and only when the group message or the private copy would be sent (`eventGroupWouldPost`, `eventPMWouldOffer`),
  a false answer posting nothing and offering no private copy (the AI spam notice's cap); `eventReply.Required` ignores a
  stored Silent switch (the requirement mute notice carries the member's only way out) and `eventReply.TextOnly` ignores a
  stored media file; `eventDefaultInput.Rules` is the broken requirement rules' mask, read only by the requirement builders.
  The group step reads `msgs.Resolve(r.Event, eventmsg.DestGroup)` through `eventGroupMessage` (Silent and not Required
  posts nothing; no content is the default; byte-identical for every earlier event), and a read error of an event that is
  off by default posts nothing (one Warn; unknown never sends), while any other event's read error still sends the default
  (after `Admit`). The new words: `eventActionWord(tr, "delete")` (`eventmsg_action_delete`), `captchaEventReason(tr)`
  (`eventmsg_reason_captcha`, the captcha site's `{reason}`) and `aispamEventReason(tr)` (`eventmsg_reason_aispam`, which
  names no provider, model, probability or category); `eventmsg_mreq_rules` (`{rules}`) is the requirements line a custom
  requirement text is followed by, and `aispam_notice_deleted` (`{name}`) the AI spam notice's default text
  (`TestEventMessageEngineHooks` on a test-only site: Required, TextOnly, Admit refused and not asked, a read error and no
  row of `aispam` against `ban`). The screening events' default builders (D-25) each return today's text and options byte
  for byte and are proven against the goldens of `TestLegacyScreeningNoticeRequests` before a site switches
  (`TestScreeningEventDefaults`, pure): `captchaFailureDefaultReply` (above), `memberReqNoticeDefault(action)`
  (`memberreq_notice.go`: `memberReqNoticeText` for `in.Target`, the mask `in.Rules` and, for a warn, `in.Count`, `in.Limit`
  and `in.Action` naming the limit action that took effect, empty for the plain warn; HTML, link previews off, no reply, and
  `ReplyMarkup` only when `in.Rows` has rows, so a notice without a button sends no `reply_markup` at all) and
  `aispamNoticeDefaultReply` (`event_message_auto.go`: `aispam_notice_deleted` with the escaped mention of the full name,
  HTML, link previews off; the site adds the topic). `memberReqNoticeNote(tr, broken, key)` is what follows a custom
  requirement text: a newline, `eventmsg_mreq_rules` with the broken rules' phrases in rule order and, after one space each,
  the remedy sentences of `memberReqNoticeRemedies(key, broken)`; the engine appends it after its own newline, so a blank
  line precedes it. `memberReqNoticeNoteReserve` (600 UTF-16 units) is the room the editor holds back for it, and the worst
  note (all eight rules, both remedies) is at most 346 units in every language (`TestMemberReqNoticeNoteFitsReserve`; a
  translation that exceeds it is shortened, never the reserve raised). Since plan 24-04 the Messages page's table uses
  `memberReqNoticeDefault`, `memberReqNoticeNote` (through `memberReqNoticeAppended`), `memberReqNoticeNoteReserve` (the Member
  requirements family's `ReservedText`) and `aispamNoticeDefaultReply`, so their markers are gone, and since plan 24-06 the AI spam
  site calls `aispamEventReason`, whose marker is gone too. The page's event names are also the
  names the `#PM_COPY` log line gives the six events (`eventPMEventName`). The requirement site (plan 24-05, EVT-09, D-15 to D-20) is
  `memberReqPostEventNotice(ctx, b, c, tr, user, hold, warn) (int64, error)` in `memberreq_notice.go`, called only by
  `memberReqAnnounce` after the punishment took effect, through `postEventSent`. Its site is the case's chat, the group's
  translator, no actor ("an admin"), no reply and no topic (a new message: the member's message may be deleted), `bot:punish_auto`,
  `Automatic`, `SendDefault` and `SendCustom` both inside the paced retry loop `memberReqNoticeSend` (the default is
  `SendMessageWithContext` with `memberReqNoticeDefault`'s options, today's request; the custom message `media.SendGreetingMessage`), and
  `Schedule` `memberReqScheduleNotice` (the 24 hour cap for a message with the button). The reply's event is `memberReqEventOf(hold.Action)`,
  its target a copy of the live member whose names and username went through `memberReqStripBidi` and the `memberReqNameCap` cut
  (`memberReqEventTarget`, D-15; the default still names the member through `memberReqMention`), its values `{reason}` the broken
  rules' phrases (`memberReqRulesText`), `{action}` the punishment's word (for a warn whose limit action took effect, that action's
  word) and, for a warn, `{count}` and `{limit}`; `Note` is `memberReqNoticeAppended(action)`, the same function the page's preview
  uses; `TextOnly` is set for all four events, and for the mute `Required` and `KeepRows` the "I fixed it" row with `KeepRowsLast`,
  so a custom mute notice always ends with the button. It returns the posted message's ID, or 0 when nothing was posted (Silent);
  an error means neither the custom message nor the default was delivered (`TestEventMessageMemberReq`,
  `TestEventMessageMemberReqMute` in `event_message_mreq_test.go`: a custom warn and warn limit, a Silent kick, a refused custom kick
  replaced by the golden default, a custom mute whose button frees the member and reschedules the posted message from the tap, a
  Silent mute row with a photo still posted as text with the button, an undelivered custom and default lifting the mute, and the ban
  and mute private copies).
  The AI spam site (plan 24-06, EVT-05, D-17 to D-23) is `postAISpamNotice(task)` in `aispam_notice.go`, called by `processAISpam`
  as the last step of its delete branch, after `aispamMirrorDeletion` and `raidAIRecordVerdict`, and only when
  `helpers.DeleteMessageWithErrorHandling` returned no error (a failed delete posts nothing; the keep and failure branches and
  `aispamNotifyBreaker` are untouched). `checkAISpam` fills `aispamTask.user` (the effective user) and `aispamTask.threadID` (the
  message's topic for a topic message, else 0). The site is the task's chat, the group's translator from `task.language`, no actor,
  no reply (the message is gone), `ThreadID` the topic, `bot:punish_auto`, `Automatic`, `Admit` the caps (`aispamNoticeAllow`, see
  Data) and both sends through `aispamNoticePaced` on `aispamContext()` (`SendDefault` around `helpers.SendMessageWithErrorHandling`
  with `aispamNoticeDefaultReply`'s options and `MessageThreadId` the topic, `SendCustom` around `media.SendGreetingMessage`). The
  reply is event `aispam`, the member as the target, `{reason}` `aispamEventReason(tr)` and `{action}` the delete word; `Required`
  stays false. The event is off by default (`eventmsg.OffByDefault`), so with no row the group step posts nothing and `Admit` is not
  asked; the Messages page's Notice switch turns it on. It returns at once when the pool's context is done, and a send error is one
  Debug line with the chat and user IDs and the Telegram code. Every spam message is deleted whatever becomes of the notice.
  The `/aispam` help (`aispam_help_msg`, 8 languages) and its frozen doc page (`commands/aispam/index.md`, edited by hand) say the
  filter only deletes unless the group owner turns the notice on from the Messages page, with its two limits (D-42).
  The lockdown messages (Phase 25) reach the engine only through the adapter file `event_message_lockdown.go` (D-26): the
  lockdown and raid files name no engine entry (`TestPMCopyCallers` forbids it), so they call the `postLockdown*Event` adapters
  there, the way `forwardblock_notice.go` serves the forward blocklist watcher. A lockdown site (`lockdownEventSite`) has a
  `Schedule` that does nothing, so a lockdown message is never queued for deletion, custom or default (D-08), and no lockdown
  event has a private copy spec, so no copy is ever offered (D-04). The manual start (plan 25-02, EVT-06, the `lockdown` event)
  is `postLockdownStartEvent(b, ctx, msg, tr, actor, name, row, bot)` (`bot` the bot's live membership), the one call `lockdown` makes after
  `startLockdownRow` answered `lockdownStartStarted` (every refusal and "already active" answer keeps its own text). Its site is
  the command's chat and translator, a reply to the command (its topic for a topic message), not `Automatic`, and the default
  through today's `msg.Reply` with `formatting.Shtml()`, not paced; a custom message goes through `media.SendGreetingMessage`, which
  takes no context, so its request is bounded only by the bot's HTTP client timeout. The default is
  `lockdownStartDefaultReply` (the started line, the approved-muted note, "Locked by" with the recorded starter's mention, the
  reason line, the no-delete and no-invite notes, byte for byte the reply before Phase 25, which still names the tapper after an
  anonymous admin's proof). `{admin}` is the starter's recorded name, or "an admin" for an anonymous admin (`actorIsAnonymous`);
  the person placeholders name the starter as the row records them (`lockdownEventPerson`: the capped name, no last name or
  username), or the bot itself for an anonymous admin, never the tapper (D-13); `{reason}` is the stored reason. A custom text is
  followed, after one line break, by the technical notes `lockdownStartNotes` (approved users muted too, then the no-delete and
  no-invite notes when the bot lacks the right, read from the live membership `startLockdownRow` returned, D-07, D-16); the
  default and the notes share `lockdownStartNoteLines`, so they cannot drift. Silent posts nothing and the lockdown, the worker
  and the alert are unchanged (D-20); a refused custom message is replaced by the default once; a send error is logged with
  today's `[Lockdown] reply: %v` (`TestEventMessageLockdownStart`).
  The automatic notice (plan 25-04, EVT-07, the `lockjoin`, `lockflood` and `lockai` events) is
  `postLockdownAutoEvent(b, chat, trig, res)`, the one call of `raidPostNotice` (`raid_trigger.go`), which `raidFire` runs inside
  `raidPostAsync` only for `lockdownStartStarted`, so the post is counted in `raidPosts` and drained by `StopRaidPosts` (D-09). An
  unknown trigger kind posts nothing. Its site is the trigger's chat (its title fills `{chatname}`), `staffChatTranslator` of it, no
  actor (`{admin}` reads "an admin"), no reply and no topic, `Automatic`, the do-nothing `Schedule`, the default through `raidSend`
  (today's paced call, the builder's options ignored, so the request is the golden's) and a custom message through `SendCustom`, one
  `lockdownPaced` unit whose wait derives from its own `raidPostTimeout` context and whose request goes through
  `media.SendGreetingMessage`, which takes no context, so once in flight it is bounded only by the bot's HTTP client timeout (30 s).
  The person placeholders name the bot (`lockdownEventPerson`, D-13); the values are `{reason}` the trigger sentence
  (`lockdownTriggerSentence`), `{count}`, `{window}` (`strconv.Itoa` of the seconds) and `{percent}` (the flood's share, empty for the
  other two); the default is `lockdownAutoDefaultReply(kind)` with the trigger's numbers and the bot's rights, and a custom text is
  followed by `lockdownStartNotes` of `res.BotMember`, the notes the page's Full preview shows. Silent posts nothing while the
  lockdown, the worker and the alert stand; a refused custom message is replaced by the default once; a send error is logged with
  today's `[RaidDetection] the notice of the automatic lockdown in chat %d was not delivered: %v`. The cannot-lock warning
  (`raidWarnCannotLock`) shares `raidSend` and is not an event (a never-reach root of `TestEventEngineCallers`).
  The lift (plan 25-05, EVT-08, the `locklift` event) has two sites, both built by `lockdownLiftReply` (the person placeholders
  naming the lifter as the row records them, or the bot for an anonymous admin; no event values, D-12; the default
  `lockdownLiftDefaultReply`; and, after a custom text, the lift's facts `lockdownLiftNotes`, the manual change line and the
  unbanning line while the lift has not finished, D-16). `postLockdownLiftReplyEvent(b, ctx, msg, tr, actor, res)` is
  `/unlockdown`'s reply for `liftApplyDone` only (every other outcome keeps `replyLockdown` of `lockdownLiftApplyText`, and
  `lockdownPostInlineTally` follows as before): a reply to the command in its topic, the default today's `msg.Reply` with
  `formatting.Shtml()`, not paced, `{admin}` "an admin" for an anonymous admin, a custom message through
  `media.SendGreetingMessage`, which takes no context, so its request is bounded only by the bot's HTTP client timeout, and a send
  error logged with today's `[Lockdown] reply: %v`. `postLockdownLiftEvent(b, ld, actorID, actorName, res, withDefault)` is a
  button lift's notice: its chat is built from the lockdown row (`ld.ChatID`, supergroup, the stored `chat_title` for
  `{chatname}`), never from the chat the button sat in, so it never names the Staff Group; `staffChatTranslator` of it, no reply and
  no topic, not `Automatic`. With `withDefault` (the alert's Lift Confirm and a private menu, through `lockdownAnnounceLift`, which
  wakes the worker before it posts, D-23) the default is today's paced notice (`lockdownPostLiftNotice`, whose pacer wait derives
  from `context.Background()` and whose request keeps `lockdownCallTimeout`); without it (a menu opened in the group, D-22) the
  default sends nothing, so only a stored custom message is posted there, and the engine's generic line after a read error or a
  refused custom message still says the default was sent (that default is empty by design). A custom message is one
  `lockdownPaced` unit whose wait derives from its own `lockdownLiftCustomWait` (30 s) context and whose request goes through
  `media.SendGreetingMessage`, which takes no context, so once in flight it is bounded only by the bot's HTTP client timeout
  (30 s). A send error is logged with today's `[Lockdown] lift notice for chat %d could not be posted: %v`. Silent posts nothing
  while the lift, the restore, the worker and the inline tally happen as before (D-20); a refused custom message is replaced by
  the default once (no message from a group menu, D-21, D-22); never queued for deletion (D-08).
  The engine's vocabulary grew for the lockdown messages only (D-14, D-24): `eventValues.Percent` and the event placeholder
  `{percent}` (after `{window}` in `eventTokenNames`; 0 renders as nothing, so it is empty for every event but the flood trigger's
  notice, and a stored `{percent}` of an earlier event, which showed raw before, now renders empty), and three fields of
  `eventDefaultInput` read only by the lockdown builders, `Window` (seconds), `Percent` and `Lockdown` (`lockdownFacts`: `NoDelete`
  and `NoInvite` for a start; `ManualChange`, `Finished` and `Unbanning` for a lift); no hook, and nothing in `postEventSent`,
  `postEventGroup` or `composeEventMessage` changed. The other default builders live in the same file and return today's text
  and options byte for byte, proven against the goldens before their sites switch (`TestLockdownEventDefaults`):
  `lockdownAutoDefaultReply(kind)` (`raidPostNotice`'s lines: the trigger's `lockdown_auto_started_*` intro with `in.Count`,
  `in.Window` and, for a flood, `in.Percent`, then the start notes, joined by `lockdownJoinLines`, HTML with link previews off; any
  other kind builds "") and `lockdownLiftDefaultReply` (`lockdownLiftedText` for the lifter `in.Target` and the lift's facts, with
  `formatting.Shtml()`; a button lift's site sends the same text with today's paced options). `lockdownLiftNotes` (the manual change
  line, then the unbanning line while the lift has not finished) is what follows a custom lift text, and `lockdownNoteReserve`
  (400 UTF-16 units) is the room the editor holds back for the notes (the Lockdown family's `ReservedText`): the worst start notes (both
  rights missing) and the worst lift notes (a manual change and 99999 joiners), each after its line break, fit it in every language
  (`TestLockdownNoteFitsReserve`; a translation that exceeds it is shortened, never the reserve raised). Since plan 25-03 the Messages
  page's Lockdown family uses every one of them (its defaults, its reserve, and `lockdownStartAppended` and `lockdownLiftAppended`, what
  a Full preview of a custom text shows after it), so none carries a `//nolint:unused` marker.
  `TestEventEngineCallers` (`event_engine_callers_test.go`, D-33, EVT-10) is the structural guard over every caller of the engine:
  a `go/parser` walk of the package's non-test files that holds the set of functions outside `event_message.go` and
  `event_message_pm.go` naming an engine entry (`postEvent`, `postEventSent`, `postEventGroup`, `replyEvent`,
  `composeEventMessage`, `renderEventText`, `composeEventPM`, `offerEventPM`, `offerReplyPM`, `eventMessagesLookup`) or a
  `postLockdown*` adapter of `event_message_lockdown.go` exactly equal to `eventEngineCallers` (`file.go: Function`, a method keyed
  with its receiver type as `repliesGuardDeclKey` builds it, each entry with its reason; a new caller and a stale entry both fail),
  and the callers of the adapters exactly equal to `eventLockdownAdapterCallers` (the five sites `lockdown.go: moduleStruct.lockdown`,
  `lockdown.go: moduleStruct.unlockdown`, `raid_trigger.go: raidPostNotice`, `lockdown_alert_callbacks.go: lockdownAnnounceLift`
  and `settings_lockdown.go: settingsLockdownLiftYes`). It
  then walks from each never-reach root (`runLockdownCycle`, `raidWarnCannotLock`, `lockdownPostInlineTally`, the alert's Lift ask,
  Ban, Revoke and Cancel handlers, `handleStaffAction`, `staffActionConfirm`, `staffActionCancel`, `staffUndoAsk`,
  `staffUndoConfirm`, `startJoinedStaffRun`, `runStaffActionInGroup`, `sendStaffLogPost`, `buildStaffPanel`, `SendCaptcha` and
  `aispamMirrorDeletion`; each must exist), following the same-package functions a body names, called or used as a value, and the
  methods it names on its own receiver, function literals included, and fails when an engine entry or an adapter is reachable.
  `eventEngineRootStops` names, per root, the functions the walk does not enter because what lies behind them is a different,
  sanctioned event: today only `SendCaptcha`'s `handleCaptchaTimeout` (the challenge schedules the attempt's timeout, whose failure
  posts the captcha event, not the challenge). Its limit: a call through a function value held in a variable or field, an interface or
  another type's method is not followed; a log post through `xenobot/utils/actionlog` cannot reach the engine at all, because that
  package cannot import `xenobot/modules`. `TestEventEngineCallersGuardFails` proves on a synthetic file set that a root reaching
  `postEvent` through a helper, a function literal, an adapter or its own receiver's method is reported. A later phase that gives a
  send site a custom message adds its caller there with a reason, never from an alert, reminder, raid-scale, staff or captcha
  challenge path.
- PM copies (`event_message_pm.go`, Phase 22): an event has a private copy when `registerEventPM(event, eventPMSpec{DefaultKey,
  Automatic, UntilLine})` registered a spec for it in an `init` (it panics on an event `eventmsg.ValidEvent` refuses, an empty key or a
  second registration; `eventPMSpecFor` reads the table): the seven manual events, `Automatic` false, each with its
  default text `eventmsg_pm_<event>` (D-06), and, since Phase 23 (plan 23-05, D-28), the Automatic family: `warn` and
  `warnlimit` with `Automatic` false and `flood`, `blacklist` and `fwdblock` with `Automatic` true, and, since Phase 24 (plan
  24-03, D-34), the screening events `captcha`, `aispam`, `mreqwarn`, `mreqkick`, `mreqban` and `mreqmute`, all `Automatic`
  true (the bot raises each by itself, so the per-group cap bounds a raid of failed captchas or requirement punishments),
  eighteen specs in all, each with its default text `eventmsg_pm_<event>` (the requirement texts say the member does not
  meet the group's requirements and never repeat the reason, whose line lists the broken rules; `eventmsg_pm_mreqwarn`
  names the count, the limit and the action, and `eventmsg_pm_mreqmute` tells the member to tap "I fixed it" under the
  group's notice and carries no button, D-35). The five lockdown events of Phase 25 (`lockdown`, `lockjoin`, `lockflood`,
  `lockai`, `locklift`) have no spec and never will (D-04, D-35, PMSG-05): `offerReplyPM` returns at once for them, so no
  private copy, Details button or `#PM_COPY` line is ever sent for a lockdown message, whatever pm row a group stored
  (`TestEventPMSpecs` holds the five keys spec-less, `TestLockdownEventsSendNoPrivateCopy` the behaviour). `/dban`, `/dkick` and `/dmute` use their parent event's copy, the silent
  variants never reach `replyEvent` and send none, and the channel `/ban` and `/unban` are not events. `replyEvent` reads the
  messages once (through `postEvent`), runs the unchanged group step (`postEventGroup`, pinned by `TestLegacyModerationRequests`) and then
  `offerReplyPM`, whatever the group step did (posted, Silent, the refusal fallback, a send error): it offers a copy only
  for an event with a spec and a `msgs.Resolve(event, eventmsg.DestPM)` whose `Silent` is false (no pm row, or a pm row
  whose switch was never written, reads as off, D-08), and never after a failed read (unknown never sends, D-11). The copy
  is composed in the handler by `composeEventPM` in the group's language (the moderation context's translator): with a
  stored text, the group renderer (`renderEventText`, so the Welcome and event placeholders, every user value escaped and
  `{admin}` the translated `eventmsg_admin_anon` for an anonymous admin), else `eventPMDefaultText` (the spec's
  `DefaultKey` with `{group}` the group's title through `staffDisplayTitle`, `{until}` in the group's zone, `{count}` and
  `{limit}` the numbers of a warn or a flood, empty when 0, and `{action}` the translated action word escaped, empty when
  the event has none (D-29: the five Phase 23 texts name the count, the limit and the action after a label where they apply,
  and the manual texts carry none of the three), then, for a spec with `UntilLine` (Phase 26, D-17: `warnlimit`, `flood`,
  `blacklist` and `fwdblock`, the events whose action can be a timed mute or ban) whose `{until}` is set, the
  `eventmsg_pm_until` line with the same end, then `eventmsg_pm_reason` with the escaped reason when one was given; an untimed
  copy and every other spec (the captcha's mute included) are unchanged; it never names the admin), followed by
  `eventReply.PMNote`
  on a new line when the site set it (`/unmute` during an active lockdown reads `eventmsg_pm_unmute_lockdown` beside the
  group's `mutes_unmute_lockdown_note`; the group `Note` and default are unchanged); the keyboard is the stored
  buttons and the `{rules}` button only, never the bot's Unban or Unmute row (group callbacks), and the media is the
  row's file. It is sent by `offerEventPM` from a bounded job (`pmCopyJobs`, a `raidPostTracker`, `startBelow` of
  `pmCopyMaxInFlight` 16 per replica, a full pool sheds the copy with one Debug line naming the chat and the user; each job starts with
  `defer error_handling.RecoverFromPanic` and runs under `pmCopyJobTimeout`, 60 s, from `context.Background()`). For an
  event whose spec is `Automatic` (the flood, blacklist and forward blocklist punishments since Phase 23, and the six screening events of Phase 24:
  the failed captcha, the AI spam notice and the requirement warn, kick, ban and mute), and for a reply an automatic rule raised whatever its spec (`eventPMOffer.ByRule`, set by `offerReplyPM` from
  `eventSite.Automatic`: the blacklist's and the forward blocklist's warns and the warn limit they reach, D-28; `offerEventPM`
  sets the job's unexported `automatic` flag to `spec.Automatic || o.ByRule` and nothing else sets it), the job's first step is the per-group cap
  `pmCopyCapAllow` (Data: `xenobot:pmcopy:{<chat>}:cap:<unix minute>`, at most `pmCopyAutoCapPerMinute` 10 a group a minute,
  the minute from `pmCopyNow`, the client from `pmCopyRedisClient`), so the handler never makes a Redis call for a copy;
  over the cap, with no Redis or on a Redis error the copy is not sent (fail closed, D-17: the copy is optional and a raid
  must not become a stream of private messages), and a manual copy (`/warn`, `/dwarn` and `/swarn` included) never reads the
  counter. A copy shed by the pool or
  refused by the cap leaves nothing behind but one Debug line with the chat and user IDs (D-18): only a job that tried to
  send can be "not delivered". The job sends through
  `pmCopyPaced` on its own pacer keys (Data), with `media.SendGreetingMessage` to the member's private chat (the target's
  user ID), so the handler never waits for it. A target that can never receive a copy (`pmCopySkipTarget`: a non-positive
  ID, a Telegram service identity of `staffServiceUserIDs`, the bot itself) is never offered one, checked in `offerReplyPM`
  before the render and again in `offerEventPM` (D-16). Every send is classified by `pmCopyClassify`, by Telegram's error
  code and the sentinel errors only, never a description (D-15): no error is `delivered`, a 403 `blocked` (never started
  the bot, blocked it, or the account is gone: the normal "not delivered" answer, logged at Debug, never retried), any other
  4xx but 429 and `media.ErrNoPermission` `refused`, a 429 and `ratelimit.ErrRateLimited` `busy`, anything else (a 5xx, a
  transport error, a timeout) `unknown`. A refused custom copy (`eventPMOffer.Custom`: the pm row has a text, a media or
  buttons) is replaced once by `eventPMOffer.Fallback`, the event's default private text that `offerReplyPM` built with
  `eventPMDefaultText`, sent as text alone with no keyboard, and its outcome is the job's; a refused default is final, and
  the job retries nothing else (the pacer already waited out what it could). The punishment and the group reply are never
  changed by any of it. The job builds no `ReplyParameters` and calls no method named `Reply`
  (`TestCommandRepliesStayInsideTheHandler` keeps its empty allow-list). No log line carries a stored or typed text, a
  caption, a button, a file ID, a reason or a name: the chat ID, the user ID, the event, the outcome class
  (`pmCopyOutcome.String`) and the Telegram code alone (`pmCopyErrCode`, 0 for none, never the error's text); delivered and
  blocked log at Debug, refused, busy and unknown at Warn. The Details button (plan 22-06, PMSG-04, D-19,
  `event_message_pm_details.go`): `offerReplyPM` also puts on the offer the group's options (`eventPMOffer.Options`, from the
  same read), the group message the group step posted (`GroupMsgID`, zero when it was Silent or its send failed) with the rows
  it was sent with (`GroupRows`) and the button's label in the group's language (`DetailsLabel`, `eventmsg_btn_details`, read
  only while the option is on). A job whose final outcome is not delivered (blocked, refused, busy or unknown, after the
  fallback of a refused custom copy) calls `pmCopyAddDetails(ctx, o, tried)` when `Options.PMDetails` holds and `GroupMsgID`
  is set; a shed or capped copy never gets there. It adds nothing, with one Debug line naming the chat and the user, when
  there is no Redis (no record can exist), the bot has no username (`pmCopyBotUsername`, the cached `getBotUsername`), one more
  button would pass Telegram's 100 (`pmCopyMaxButtons`) or the record cannot be stored; otherwise it stores the copy exactly
  as the job tried to send it (`tried`: the composed copy, or the default text after a refused custom copy) under a fresh
  token (Data: `xenobot:pmcopy:det:<token>`) and makes one `editMessageReplyMarkup` of the group message through `pmCopyPaced`
  with a fresh copy of its rows in their order (the bot's Unban or Unmute row first, then the custom and `{rules}` buttons)
  and one more row with one URL button, `https://t.me/<bot username>?start=pmcopy_<token>`. The edit is no reply and carries
  no reply parameters. A failed edit (the message already deleted by its Bot messages timer, a 429, a 5xx) is one Warn line
  with the chat ID and the Telegram code and changes nothing else; the record then expires on its own. Accepted race: an
  admin who presses Unban or Unmute between the group message and the edit can see that row drawn again by the edit, and a
  second press finds the member already unbanned or unmuted. Stated limit: a banned person cannot read the group, so for a
  ban the button mostly serves a public group's visitor who is the punished person. With the option off, or the copy
  delivered, no request is added (`TestLegacyModerationRequests` passes unedited). The log line (plan 22-07, PMSG-07, D-21,
  `event_message_pm_log.go`): `offerReplyPM` also puts the member's first name (`eventPMOffer.TargetName`) and, only while
  the group's log option is on, the group's translator (`eventPMOffer.Tr`) on the offer, and a job whose final outcome is not
  delivered calls `pmCopyPostLog(ctx, o, outcome)` right after the Details step when `Options.PMLog` holds; the two options are
  independent, and a shed or capped copy never gets there (D-18). It resolves the group's log channel through
  `actionlog.Destination(chat, logchannels.CategoryAdmin)` (no channel, or the admin category off, posts nothing; that read is
  the job's only database read, so once the database is closed at shutdown it fails quietly and nothing is posted) and sends one
  HTML message, link previews off, no reply parameters, through `pmCopyPaced`: the destination's header, then `#PM_COPY` on its
  own line (never translated, like `#LOCKDOWN_BAN`), then `eventmsg_pm_log` in the group's language with `{user}` the member's
  mention and ID in a code tag (the ID as the mention's text when no name is known), `{event}` the event's name from the
  Messages page (`eventPMEventName`, the event key escaped for an event no family lists) and `{why}` the reason class,
  `eventmsg_pm_why_blocked` for blocked and `eventmsg_pm_why_failed` for refused, busy and unknown. `pmCopyLogText` is the pure
  line without the header. It carries no stored or typed text, caption, button, file ID, reason or Details token and names no
  Staff Group or other group (D-30, D-31); it is best effort, and a failed post is one Warn line with the chat ID and the
  Telegram code that changes nothing else. `TestPMCopiesEndToEnd` (`pm_copies_e2e_test.go`, the whole phase through the real dispatcher,
  plan 22-09), `TestEventPMEndToEnd`, `TestEventPMSpecs`, `TestEventPMDefaultTexts` and `TestEventPMComposition`
  (`event_message_pm_test.go`), `TestEventPMFailures` (`event_message_pm_failures_test.go`: the classification table, a 403
  of either wording with one request and the golden group reply, the refused custom copy and its default, the refused
  default, busy, unknown and the impossible targets), `TestEventPMLimits` (the full pool, the automatic cap per chat and
  per minute, fail closed without Redis and on a Redis error while a manual copy is sent, manual copies uncapped),
  `TestEventPMPacerIndependent` (a block on `xenobot:pmcopy:pace:block` leaves the ban and the golden reply immediate and
  ends the copy busy with no request; blocks on the staff, deletion, member requirement, lockdown and federation pacers
  leave the copy alone) and `TestEventPMLogsCarryIDsOnly` (a debug-level hook over every outcome, the shed and the
  capped paths, with a stored text, caption, file ID, button, link, reason, member name, description and transport text
  each a sentinel: none reaches a line, and each failure line names the chat and the event), `TestPMCopyCallers`
  (`pm_copy_callers_test.go`, D-33: a `go/parser` walk of the package's non-test files; `offerEventPM` is used only by
  `event_message.go`, `registerEventPM` only by `event_message_pm.go` and `postEvent` (plan 23-02) only by `event_message.go`
  (`replyEvent`, the moderation pipeline's site), `warns.go` (`warnThisUser`, after the warn is stored and any limit
  action applied), `antiflood.go` (`floodNotice`, after the flood's mute, kick or ban, timed or not), `blacklists.go`
  (`blacklistNotice`, after the blacklist's mute, kick or ban) and `forwardblock_notice.go` (`forwardBlockNotice`, the
  forward blocklist's notice of the linked group, the watcher's only way to the engine besides `warns.go`) and
  `event_message_auto.go` (`postCaptchaFailureNotice`, Phase 24) and `aispam_notice.go` (`postAISpamNotice`, the AI spam
  notice after the deletion, plan 24-06) and `event_message_lockdown.go` (the lockdown and lift
  messages for the lockdown files, which stay free of the engine, Phase 25), `postEventSent` only by `event_message.go` (`postEvent`) and
  `memberreq_notice.go` (`memberReqPostEventNotice`, the requirement notice after the punishment, plan 24-05), each allow-list entry with its reason and a stale entry failing, and no file whose name starts with
  `staff`, `lockdown` or `raid` names `offerEventPM`, `registerEventPM`, `offerReplyPM`, `replyEvent`, `postEvent` or any
  `pmCopy` identifier, so a lockdown's joiner bans, "Ban N recent joiners" and Staff
  Group actions can never send a copy, PMSG-05; a later phase adds its caller to the list with a reason) and `TestEventMsgLocaleKeys` (`xenobot/i18n/eventmsg_locale_test.go`, whose
  `eventMsgLocaleLimits` must cover exactly the `eventmsg_` keys of the locale files, so a new key adds its row) hold it (toolkit `event_message_pm_env_test.go`: `newEventPMSite`, which is
  `newModerationGoldenSite` with miniredis, `withFastPMCopyPacer` and `eventPMTestClient`, whose `eventPMScript` refuses the
  next sends to the member (`eventPMRefuse`), holds them (`eventPMHold`, released in `t.Cleanup` before the jobs are
  waited for) or names the member in the handler's `getChat`; `withTestEventPM` registers a test-only event and spec
  (an automatic one proves the cap) and puts both tables back; `storeEventPM`, `waitEventPM`,
  `eventPMCleanup`, `eventPMCalls`, `eventPMOnly`, `eventPMNone`).
- Scheduling the bot's own messages (`deletion_bot.go`): `scheduleBotMessage(sent, kind)` is opt-in at named send sites only
  (D-12): the welcome in `SendWelcomeMessage` (`bot:welcome`), the goodbye in `leftMember` (`bot:goodbye`), the group `/rules`
  reply and the click-to-read message of a group with private rules (`bot:rules`), the success replies of the manual
  punishment commands through `moderationCtx.replySuccess` (`bot:punish_manual`: `/ban`, `/dban`, `/tban`, `/kick`,
  `/dkick`, `/unban`, `/mute`, `/dmute`, `/tmute`, `/unmute`; since plan 21-05 the success replies of all seven manual
  events reach `scheduleBotMessage` through `replyEvent` under `bot:punish_manual`, the default through `replySuccess`
  and a custom event message directly, so a custom message is on the same timer as the default (MSG-09), while the
  channel `/ban` and `/unban` replies still go through `replySuccess` directly), and the one
  warn send of `warnThisUser`, whose final `source` argument (`warnSourceManual` for `/warn`, `/dwarn` and `/swarn`,
  `warnSourceAuto` for the blacklist's warn action) picks `bot:punish_manual` or `bot:punish_auto`. Nothing hooks
  `helpers.SendMessageWithErrorHandling`, `media.Send`, `media.SendGreeting` or the bot client, so a captcha challenge, a
  staff, lockdown, log or raid message, a preview and the private rules message are never reached (D-18, DEL-07; a
  grep over `xenobot/utils` for the helper finds nothing). The helper returns at once for a nil message and for a chat that is
  not a `group` or `supergroup` (the type comes from the sent message Telegram answered, so a `/rules` from a private chat
  connected to a group, and the deep link's private message, are refused), reads the chat's cached rules through
  `deletionRulesLookup` (an unreadable read, a nil answer and a kind with no row schedule nothing), computes `sent_at` from
  the message's own date (`deletionSentAt`: zero, negative or future means now, a past date is never stretched) and writes
  through `deletionSchedule`, so the latch and the Staff Group refusal apply. It has no result: every failure is one Warn
  with the chat ID and kind (never a message ID, text or member), it runs a 3 s synchronous write on its own context and
  starts no goroutine. A stored delay of 0 for a bot kind (the page offers none, but the repository allows it) is a row due
  now. The body is `scheduleBotRow`, which always reads the rules first (a kind with no row is Off and writes nothing, so
  an override never creates a row) and takes an optional delay override that replaces a stored delay of any value; its two
  variants are `scheduleBotMessageCapped` (a notice with a button the member needs, queued at the 24 hour cap whatever the
  stored delay says) and `scheduleBotMessageFromNow` (the stored delay counted from this moment, for a message the bot has
  just edited). `sendRulesMessage` returns the sent message (its requests are unchanged, the Phase 12 goldens pass unedited);
  only `/rules` schedules it, the deep link and the settings preview discard it. The manual kind covers success replies
  only: validation and error replies (the "reply to a message" hint of `/ban` and `/unban` for a channel target goes through
  `moderationCtx.replyHint`, which never schedules), warn lists, `/resetwarns`, `/rmwarn`, the `/restrict` and `/unrestrict`
  question cards, `/kickme`, `/banme` and the silent variants (which send no reply) are never scheduled
  (`TestBotManualRepliesNotCovered`). Anonymous-admin re-entry runs the same command, so the hooks need no special case.
  The automatic kind (`bot:punish_auto`, plan 16-06) has these named sites and no other: every member requirement notice
  (the warn, kick, ban and mute notices of Phases 13 to 15 and the per-chat cap's pause notice) through
  `memberReqScheduleNotice`, which both senders call (`memberReqPostEventNotice` through the engine's `Schedule` hook, for whichever
  message was posted, custom or default, and `memberReqPostNotice` for the pause notice), right after a successful send and
  from the sent message's own date, so a retried or rate-limit-waited notice counts from the message that went out
  (`memberReqScheduleNotice`; a notice without a button follows the timer directly, a failed send writes nothing); the
  mute notice, which carries the "I fixed it" button, is queued at the 24 hour cap (86400 s) whatever the timer says, so a
  short timer never removes the member's only self-service way out, and with the kind Off no row is written (D-14, D-25);
  a custom mute notice (Phase 24) keeps the button below its custom buttons and the same cap, and its message ID is the hold's
  stored notice; after the member taps the button, `memberReqFixedEdit` (which takes the chat type and a `reschedule` flag, SEC-01: true
  only when the hold's stored `notice_msg_id` is positive and equals the pressed message's ID, so the same button attached
  to any other message of the chat is edited as before but queues nothing for it, and a hold whose notice ID was never
  stored reschedules nothing, the 24 hour row staying) reschedules the edited
  confirmation with `scheduleBotMessageFromNow`, whose base is the moment of the tap and never `sent_at` (that plus the
  delay can already be in the past and the confirmation would vanish at once), and the queue keeps the earlier time, so a
  shorter timer moves the 24 hour row up and a longer one changes nothing; a failed edit schedules nothing and the 24
  hour row stays; the antiflood action notice in `checkFlood`; the blacklist's mute, ban and kick notices (its warn action
  goes through `warnThisUser` with `warnSourceAuto`); and the AI spam breaker's pause notice in `aispamNotifyBreaker`,
  which D-27 counts as an automatic punishment message because it is aispam's only group message (the owner can narrow it
  when confirming the phase). A delete verdict of aispam posts nothing in the group unless the group turned its AI spam notice
  on (Phase 24, off by default); the notice is then queued under `bot:punish_auto` through its site (`postAISpamNotice`). The
  owner-log dump post of `aispamMirrorDeletion` is never a kind. No lockdown message is a named site (Phase 25, D-08): a
  lockdown site's `Schedule` (`lockdownEventSite`) does nothing, so no lockdown message (the `/lockdown` reply, the automatic
  notice, the lift notice), custom or default, is ever queued.
  The antiflood and aispam sends go through
  `helpers.SendMessageWithErrorHandling`, which answers no message for a chat the bot cannot post in: the hook keeps the
  returned message and `scheduleBotMessage` ignores nil. Every hook is additive around the existing send (no request, error
  path or return changes) and runs only after a send succeeded (`TestBotAutoPunishmentNotices`, `TestMemberReqNoticeScheduled`,
  `TestMemberReqMuteNoticeAtCap`, `TestMemberReqFixedRescheduleMovesUp`).
- Joined and left share one flag with `/cleanservice` (the Deletion page and the command, D-02, D-24, D-26). Whether either
  kind acts at all is `greetings.clean_service_settings`, and the two `chat_delete_rules` rows only hold a delay. Keep on
  the page and `/cleanservice off` clear the flag and remove BOTH rows; `/cleanservice on` removes both rows too, so a stale
  delay never comes back; Delete now or After N on either row turns the flag on, so the OTHER row then reads its own stored
  delay or, with none, Delete now. That coupling is documented and accepted: the owner who sets Member joined to After 10 min
  sees Member left read Delete now at once. With the flag off a stored row is ignored (it reads Keep and writes no queue
  row). A join or leave a bot caused is covered too (the watcher's, D-24; `cleanService` has never accepted a bot sender),
  and `TestDeletionEndToEnd` drives the page, the command, the human and the bot-caused paths over the one flag.
- A supergroup migration re-keys neither `chat_delete_rules` nor `scheduled_deletions` (like every per-chat setting but the
  Staff Group's own link rows): the new supergroup starts at Keep and Off, and the pending rows of the old chat name a chat
  Telegram answers "group chat was upgraded" (or the `migrate_to_chat_id` parameter), which `deletionClassify` reads as
  `gone`: the worker latches the old chat, drops its rows and deletes nothing. The owner sets the rules again on the new group.
- Entity offsets are UTF-16: slice with `extractEntityText`, and match against both `Entities` and `CaptionEntities`.
- Private note links (`notes.go`): Telegram accepts only 1 to 64 characters of `A-Za-z0-9_-` as a start parameter, so a
  Cyrillic or long note name broke the old `note_<chat>_<name>` payload. Every link the bot builds now goes through
  `noteDeepLinkURL` and carries `noteid_<chat id>_<row id>` (the group button of the watcher and `/get`, the private
  `/notes` list and the `notes_` list deep link, whose entries come from `notes.GetNotesListEntriesContext`, the same
  `notes_list` key with the row ID beside the name). `noteIDDeepLinkHandler` (prefix `noteid_`, longer than `note_` and
  `note`) parses strictly before any Telegram call (three parts, a negative chat, a positive row ID of at most 19 digits),
  checks membership, reads the note with `notes.GetNoteEntryFresh(chat, id)`, so another chat's ID is not found, and
  shares `sendDeepLinkNote` (the admin-only check and the send) with the old `note_` handler, which stays for buttons
  already posted. An entry cached by an earlier build has no ID and falls back to the name form until `notes_list` is
  dropped. Note names in the two HTML lists are escaped.
- `SendCaptcha` reads the joiner's live record first: a joiner restricted below the group's defaults by someone other than the
  captcha (not a pending attempt, a retry row, or a failure mute ending at its marker) gets no challenge, no mute and no unmute
  (`errCaptchaJoinerRestricted`, handled as captcha off), because a restriction survives a leave and the pass would replace it
  (MAL-01). A read that fails sends nothing. A captcha settings read error at the join hands the join to the challenge, whose own
  read decides; it never welcomes unchallenged (MAL-05).
- Captcha allows one attempt per `(user, chat)`; group `-10` records each content message of the pending user
  (`stored_messages`), deletes it and ends the update. Nothing is replayed: a pass posts one summary of how many
  messages of which types were removed (`captcha_stored_messages_summary`), a failure counts them in its notice, and the
  rows go with the attempt. Service messages
  (join, leave, pin and the other deletion-table kinds, `memberContentMessage` false) are never held: group `-10` returns
  `ext.ContinueGroups` for them first, so the lockdown guard, fed-ban, the service deletion watcher and `cleanService` still
  see the joiner's own join message (`TestCaptchaPendingLetsJoinServiceMessageThrough`).
- `xenobot:cache:captcha_pending:<chat>` is a per-chat pending flag; any new code that inserts into `captcha_attempts`
  must `DeleteCache` it after commit.
- Turnstile captcha: a Turnstile attempt is an ordinary `captcha_attempts` row whose answer is the reserved `ts1:` plus
  32 hex characters (`captchaweb.NewReservedAnswer`); there is no second table or kind column, so the one attempt per
  `(user, chat)`, the timer, the cleanup tick and restart recovery cover it unchanged. The pass path is
  `claimCaptchaPass` (held messages read, `CompleteCaptchaAttemptAtomic`, unmute) then `finishCaptchaPass` (summary,
  challenge deleted, success note, greeting), shared by the `captcha_verify` callback and the web verify so the two
  cannot drift. The web finish runs through `startCaptchaLifecycleTask` (drained by `StopCaptchaLifecycle`, so there is
  no new shutdown drain) or inline when the lifecycle is not running, and the work after the claim runs on
  `context.WithoutCancel` with its own 20 s deadline, so a client that disconnects never abandons an unmute. The page
  decides nothing: a pass needs signed `initData` whose `user.id` is the challenge's user and a `siteverify` success
  that echoes the expected hostname, `captcha_join` and the `cdata` (`hex(sha256("cd1:" + token))`). The package
  `xenobot/utils/captchaweb` imports the standard library, go-redis and logrus only; its `Backend` implementation is
  `xenobot/modules/captcha_web.go` (`captchaWebBackend`), and `ConfigureCaptchaWeb` installs the runtime. Callback data is
  not authenticated by Telegram, so both `captcha_verify` and `captcha_refresh` refuse an attempt whose answer starts with
  `ts1:` with `captcha_attempt_not_valid` and change nothing (no count, no image, no row change): a hand-built callback
  can never pass or convert a Turnstile attempt. Rolling-deploy caveat (accepted, like the others here): a replica on
  older code has no such guard until it is replaced. A Turnstile group whose web captcha is unavailable (no runtime
  installed, no bot username, or no Redis `PING` answered within 250 ms in the last 5 s, memoised in
  `captchaWebProbe`, one `atomic.Pointer` to the probe's runtime, time and answer, replaced as a unit, so a raid of joins
  costs one probe per 5 s) gives the joining member the
  math captcha with no extra message (D-09, `captchaWebAvailable`); `cache.IsRedisAvailable` is not used for this,
  because it only says a client object exists. An issue or send failure rolls the attempt back and unmutes (the existing
  `rollbackCaptchaAttempt`), with no fallback to math from inside a failed join. A re-join replaces the attempt, so the
  old token never touches the new attempt: the backend matches the challenge record's attempt ID, never the member's
  current attempt, and the old token is answered from the live member like any decided attempt (the neutral `invalid`
  while they are still in the group).
  Outcomes (D-28): only `invalid-input-response` and `timeout-or-duplicate` as the only error codes, and a confirmed token
  whose `cdata` belongs to another challenge, are a failed solve (`captchaweb.OutcomeFailed`); it runs
  `settleCaptchaAttempt` once through `captchaWebBackend.Fail`, the decision the timer, the cleanup tick and the late check
  take as well: an approved member, or a group that turned the captcha off, is released and unmuted (no removal is
  reported, the answer is the neutral `invalid`), and everyone else gets the group's failure action through
  `handleCaptchaTimeout` (kick is one member-removing `unbanChatMember`, ban a `banChatMember`, mute the 24 h mute), the
  challenge message is deleted, the failure notice is posted (since Phase 24 through the event engine,
  `postCaptchaFailureNotice`, so a group's custom captcha message applies to a failed web check too; the engine's one read
  is bounded by `eventMessageReadTimeout` and cached, and the answer, the claim and the action are unchanged) and the
  answer is `failed` with the action. Every other
  answer is a retry and kicks nobody: a transport error, timeout, redirect (never followed, whatever transport the client has), 5xx, a body that does not parse or is over
  64 KiB, `internal-error`, `bad-request`, `missing-input-response`, an unknown or empty code list, a secret error
  (`missing-input-secret`, `invalid-input-secret`) and a hostname or action that does not match. The secret errors and the
  hostname and action mismatches are the owner's configuration faults (`Verdict.ConfigError`), logged once at Error as
  `[CaptchaWeb] siteverify configuration fault: <reason>` by reason name only. A retry gives the token back through
  `Store.Rearm` with its remaining lifetime; a wrong user, an unknown token, a failed solve, an expiry and a pass never
  re-arm. The bot's own Restrict right is checked live (`BotCanRestrict`, 3 s, never the admin cache) before any
  Cloudflare call, and a bot without it, or an unknown answer, is a retry. A `Backend` method returns an error only when
  it changed nothing, which is what makes the re-arm after one safe. `Fail` and `Expire` return a
  `captchaweb.ActionResult`: `ActionLost` (someone else decided), `ActionApplied` or `ActionNotApplied` (this call won the
  claim but the action did not take effect). A failure action Telegram answered with an error is judged by
  `settleFailedCaptchaAction` from one live `getChatMember` (C2): a kick or ban whose member is now left or kicked, and a
  mute whose member is restricted without the right to send (its 24 hour unmute stored again), took effect after all
  (`ActionApplied`, the notice is posted); with the member still there, a definite refusal (a Telegram 4xx other than
  429, or a mute whose unmute could not be stored) releases and unmutes them; any other answer (a 429, a 5xx, a timeout)
  or an unreadable record leaves the member muted, schedules the 24 hour fallback unmute in `captcha_muted_users` (the
  unmute worker reads the live member before it restricts; the failure mute itself carries the marker `until_date`, so Telegram also
  lifts it at 24 h) and logs one Warn by IDs. A failed kick is never retried and
  a failed ban is never followed by a member-removing unban. A not-applied outcome is answered with the neutral
  `invalid` and no action, never `failed` or `expired` with a removal text, the replay marker stores the same `invalid`,
  and the handler logs `outcome=<result> applied=false` at Warn and counts an error (WR-07).
  Exactly once on any replica: a pass, a failed solve and a timeout are decided only by the conditional delete of the
  attempt row (`CompleteCaptchaAttemptAtomic` or `ReleaseCaptchaAttemptAtomic`), never by a Redis flag, so a challenge
  issued on one replica passes on another and a timer, a cleanup tick and a check on three replicas cannot all act. A
  check that arrives after `expires_at` runs `expireCaptchaAttempt` at once through `captchaWebBackend.Expire`
  (idempotent through its own claim; a live row is left to the timer) and answers `expired` with the action; it never
  unmutes. A check that lost the claim (a pass or a failed solve whose delete matched nothing) does not assume the row is
  gone, because the pass claim also matches the message ID and refresh count read a moment before and `SendCaptcha`
  stores the message ID after its send: `challengeRun.lostClaim` reads the attempt again, and a still live attempt gives
  the challenge back and answers `retry`, an unreadable one is a `retry` too, and only a row confirmed gone or expired
  answers `expired`. When the row is gone, or another caller won the expiry claim, someone else decided the attempt and
  `captchaWebBackend.decidedElsewhere` reads the member live (3 s): `expired` with the action only while the record shows
  that action (left or kicked for a kick or ban, restricted without the right to send for a mute); a member still in the
  group gets `captchaweb.ActionSpared`, the neutral `invalid` with no action and no error counted, and the replay marker
  stores the same; an unreadable record or setting keeps `expired` with the action (C5). For the same reason `captchaWebBackend.Fail` reads the row again after an unclaimed
  `settleCaptchaAttempt` (the timeout path reports a database error as "not claimed") and returns an error when the
  attempt is still pending, so a blip re-arms the challenge instead of burning it (WR-01). A claim whose unmute failed answers `retry`,
  not `passed` (the member is not unmuted yet): the claim already wrote the `captcha_muted_users` row due now, the
  5-minute worker retries it, the challenge message is deleted and the token is not re-armed, but the pass is written
  to the done marker as `passed`, so a second tap (the page's Try again) replays `passed` with no side effect instead of
  ending on a dead `invalid` screen (WR-02). A replica that crashes between the consume and a re-arm
  loses that member's challenge until the group's time limit ends the attempt (accepted).
  The verify route (`Handler.Verify`, `POST /captcha/verify`) refuses cheapest first: the handler's own write deadline is
  extended to `verifyWriteDeadline`, 30 s (the bot-rights check 3 s + siteverify 5 s + the detached pass work 20 s + 2 s of
  overhead; the HTTP server's `WriteTimeout` is 10 s), and the page's `VERIFY_TIMEOUT_MS` (35 s) waits longer than that, so neither
  side gives up on a slow pass (UTL-09), then a method
  other than POST gets 405 with `Allow: POST` (the handler checks it itself, see the mounting above; it is not counted in
  the stats), then a handler that is not ready answers 503 retry, then the
  address window, then the body: `Content-Type` must be `application/json` (415), at most 16 KiB (413), no unknown field
  and no second JSON value (400), then the signed `initData` and the two per-user windows, and only then the in-flight
  slot: more than 64 requests holding a slot on the replica (`verifyMaxInFlight`) get 503 retry before the challenge is
  claimed or the backend is called. The slot is taken that late on purpose (WR-06): a client that sends headers and drips
  a body, or posts unsigned data, holds no slot, and it still spends its address window, which is counted whether or not
  a slot is free. Every answer, the 405 and 429 ones included, carries `Cache-Control: no-store`,
  `X-Content-Type-Options: nosniff` and a JSON body, and the route sets no CORS header and answers no preflight, so another
  site can neither read it nor post a form to it. Work after the challenge is claimed never uses the request context (see
  above). A handler built with `Options.StartNotReady` answers 503 retry, reading nothing and touching neither Redis nor
  the backend, until `SetReady(true)` (polling mode starts the HTTP server before the modules load, D-30).
  `GET /captcha/health` (`Handler.Health`, any other method than GET and HEAD gets 405) answers `200 {"status":"ok"}` only when the handler is ready and Redis answers a
  `PING` within 250 ms, else `503 {"status":"unavailable"}`, and never names an ID, a setting or a secret. The patterns are
  `RoutePage`, `RouteVerify` and `RouteHealth`, returned by `Handler.Routes`.
- The Turnstile verify route's client address is `captchaweb.ClientIP`: `RemoteAddr`, unless `RemoteAddr` is inside
  `CAPTCHA_WEB_TRUSTED_PROXIES` (`captchaweb.ParseTrustedProxies`, comma-separated IPs and CIDRs; empty entries such as a trailing comma are skipped
  by it and by the startup check `validCaptchaWebProxies` alike, and both tests hold one table of inputs, because
  `captchaweb` is a leaf and cannot share the code), in which case
  `X-Forwarded-For` (all header lines as one list) is walked from the right to the first address outside the list. `X-Real-IP`
  and `CF-Connecting-IP` are never read, because anyone can send them. A chain that is empty, all trusted or unparsable
  falls back to `RemoteAddr`. With a loopback, private or link-local peer and no trusted list, a trusted proxy's own
  address, or such an address taken from `X-Forwarded-For` (an inner proxy that is not in the list), every request would
  share one address, so the per-address window is skipped (`bucket` false) and the per-user
  windows still apply.
- Staff Group chat migration is re-keyed by `staff.RekeyChat` from both migrate service messages and the 400
  `migrate_to_chat_id` parameter; other per-chat settings are not migrated. It also re-keys `staff_actions.staff_chat_id`,
  never summary_chat_id or `staff_action_groups.group_chat_id`, and `summary_msg_id` is only valid together with
  `summary_chat_id`. It re-keys the forward blocklist too (`staff_forward_blocks.staff_chat_id` and
  `staff_forward_block_settings.staff_chat_id`, in the same transaction) and drops the `staff_forward_block` key of the
  old and the new ID after the commit. It also drops the cached link (`staff_link_of:<group>`) of every group linked to
  the re-keyed Staff Group, because that row names the Staff Group's chat ID (`TestRekeyChatInvalidatesLinkedGroups`).
- Staff links: authority reads use uncached `staff.*Fresh` plus live `chat_status.CheckOwner`; only `OwnerMismatch`
  removes a link (errors are unknown); each automatic removal or health change is one conditional statement, and only
  the caller with RowsAffected == 1 posts the Staff Group notice. In a staff fan-out (an action or an undo) the
  owner pass collects those notices (`staffOwnerPass.notices`, a `staffNoticeBatch`) and the run posts them after its
  workers through `staffPaced`: one combined notice per Staff Group whose owner changed and one per group whose owner
  changed, under `staffNoticeFlushTimeout` (10 s, one second once the run was cancelled by a shutdown)
  (`TestStaffActionOwnerChangeOneNotice`). Both buttons of the `/unsetstaff` prompt, Confirm and
  Cancel, need the live creator of the Staff Group (`staffUnsetPresserIsOwner`; anyone else gets the owner-only alert and
  the prompt stays). Unsetting a Staff Group (`DeleteStaffGroupWithLinks`)
  deletes the Staff Group row, its links and its forward blocklist (sources and action) in one transaction; unlinking one
  group deletes no list, because the list belongs to the Staff Group and the link gate stops it acting in that group.
- The `/staff` panel marks a linked group whose lockdown is confirmed with one `staff_panel_row_lockdown` line (the
  confirmation time in UTC, `staffLinkRow.LockedSince`), also when the bot has left that group. `buildStaffPanel` loads
  every locked group with one `lockdown.ListActiveByChatsFresh` call after `buildStaffPanelRows`, so `renderStaffPanel`
  stays pure; an unconfirmed lockdown, a lift in progress and a lifted one show nothing, a failed query shows the panel
  unmarked, and the row never carries the reason or who started it (they stay in the group's own `/lockdownstatus`).
- The staff sweeper (`StartStaffSweeper`/`StopStaffSweeper`) rechecks every Staff Group link hourly (first run 1-5 min
  after start) behind `SETNX xenobot:staff:sweep:lock`; without Redis it runs unguarded because every staff write is
  conditional. Staff tables are never part of backup/export/import/reset.
- The settings roster (`chat_admin_index`, keep it current without anyone acting). The feed: `cache.SetAdminListObserver`
  is a hook in the admin cache loader (`xenobot/utils/cache` imports nothing from `xenobot/db`), installed by the `AdminIndex`
  module (priority 31, `LoadAdminIndex`, no handler and no database access at load). It reports one event per definitive
  fact, each guarded by the load's generation, so a load overtaken by an invalidation reports nothing: a successful
  non-empty list replaces the chat's rows with its creator and human administrators (a bot is never stored, and a creator
  that `settingsCreatorGone` recognises is not stored, so that group reads as having no live owner), and a bot that is not
  an administrator (`BotNotAdmin`) or whose own lookup was refused with Bot API error code 400 or 403 (`BotGone`,
  `cache.IsBotGoneError`: "chat not found", "bot was kicked", "bot is not a member", "bot was blocked") clears them; a
  401 (a revoked or rotated token), 404, 409, 429, 5xx, a transport error and a timeout leave them, so one fleet-wide
  fault cannot empty the table. This is a narrower rule than `isTelegramClientError`, which the settings doors keep
  for choosing an answer and which never changes a row. The
  retry-failure and the empty-list paths report nothing. The write runs synchronously under the chat's admin-cache
  singleflight with a 3 s bound (`adminIndexWriteTimeout`) and a failed write is only logged. `adminCacheAutoUpdate`
  clears a group's rows when a `my_chat_member` update takes the bot to left or kicked. `/admincache` refreshes the rows on
  its main path, and with a non-admin bot it loads nothing and leaves them. `refreshChatAdminIndex` is the one-group
  refresh (at most two Telegram calls, never sleeps, never touches the admin cache) shared by the sweep and the group
  `/settings` repair path: it changes rows only on definitive facts, and returns the Telegram error whatever the outcome.
  The sweep (`StartAdminIndexSweeper`/`StopAdminIndexSweeper`, `admin_index_sweeper.go`, started in `postInit` right after
  `StartStaffSweeper`): the first cycle 30 to 90 s after start is the backfill, so the private list works right after a
  deploy, then one cycle every hour, one code path for both. The candidates are every negative chat ID in `chats`
  (`adminindex.ListCandidateChatIDsFresh`), inactive chats included, because the activity monitor marks quiet groups
  inactive. Every Telegram request waits a 250 ms pace and runs under 5 s (4 calls a second per runner, about 8 minutes for
  1000 groups). Definitive facts only: an error, a timeout, a 429 or an empty list leaves a chat's rows as they were, and
  only a bot that is not an administrator, or whose own lookup answered 400 or 403 (`cache.IsBotGoneError`), clears them;
  a 401 or any other error code leaves them. A 429 waits `min(retry_after, 30 s)` and
  retries that chat once; a second 429 ends the cycle with the remaining chats untouched. A panic in a cycle is recovered
  and the next cycle runs, Start twice runs one loop and Stop is idempotent. The roster is a hint for the private list and
  never authority.
- The lockdown join guard (handler group `-7`, `lockdownOnJoinMember`) reads the lockdown fresh from PostgreSQL, records
  the joiner row first and only then ends the update with `ext.EndGroups`, so no welcome, captcha challenge or captcha
  attempt follows. It acts only on a confirmed lockdown (`locked_at` set); an unconfirmed row is not a lockdown yet and
  every join path lets the joiner through. Its write to the `xenobot:lockdown:recent:<chat>` tracker comes first, is best
  effort and its result is ignored. It never gates a ban on Redis, never uses the cached admin predicates (a
  performer is judged by a live `getChatMember`, and `decideLockdownJoin` bans everything but a user a live human creator
  or administrator, or an anonymous admin, added), and never makes a Telegram write: the worker (`StartLockdownWorker`, a
  DB-driven loop on every replica that claims rows with conditional updates) makes every write and bans with
  `until_date` = the row's `ban_until`, 330 days after the join, the marker that tells the lockdown's own ban from a
  deliberate one. Before every ban `lockdownBanOne` reads the joiner's live `getChatMember` in the same paced unit: a
  joiner already kicked on another end date (an admin's or a staff `/ban` placed after the guard recorded them) is
  moved to `kept` with no ban call, because `banChatMember` on a kicked user would replace that ban's end date with the
  marker and the lift would then remove it; one kicked on the row's own `ban_until` is the lockdown's ban whose answer
  was lost and is recorded `banned`; an unreadable status is a failed call and never a ban. In the same unit, right before
  the ban, it reads the lockdown again: one no longer active (a lift started while the row waited for a pacer slot) sends
  no ban and puts the row back to pending with no attempt, for the lift to cancel (LKR-04). A person who sent a join request
  and then joins through an ordinary invite link while the request is still open is banned: the join turns the request row
  into a join row (`lockdown.ConvertRequestJoin`), and a decline in flight puts a converted row back to pending
  (`lockdown.MoveRequestJoiner`), LKR-01. A failed record write lets the joiner in, still muted by the locked default permissions, because an
  unrecorded ban would never be lifted.
- The lockdown guard handles the other join paths in the same group `-7`: the `new_chat_members` service message
  (`lockdownOnJoinMessage`, registered with `SetAllowBot` because a bot or an anonymous admin can add users; a
  service message's performer is its sender, or the anonymous admin when `sender_chat` is the group or `from` is the
  Group Anonymous Bot) and the kicked update (`lockdownOnKicked`).
  Deduplication is the `(lockdown_id, user_id)` row alone and never Redis (it does not use `claimRecentJoinProcessing`):
  the first path to insert decides, a second delivery within 20 s (`lockdownJoinDedupeWindow`) of the row's last change
  is the same join, and an older finished row (`lockdownReclaimStates`) is a re-join, reclaimed by one conditional
  update with a new `ban_until`. Only a user added by a live creator or administrator who is not a bot account
  (`PerformerIsBot`, from the update's or the message's `from`; another bot administrator is no gate past a lockdown and
  costs no performer lookup), or by an anonymous admin, is exempt, and bots never are (D-07, D-08); a failed performer
  lookup bans. The raid join counter (`raidJoinCounts`) keeps its own rule and does not read `PerformerIsBot`. The chat_member path may turn a still
  pending row exempt, because that update shows an admin added or approved the user; once the worker claimed the row
  the ban stands until the lift (D-24). The service message's `NewChatMembers` is filtered in place to the users let in
  and the bot itself, so greetings welcome only them, and the update ends when nobody is left. The join message ID is
  stored only when every user in it was banned, and the worker deletes it after the ban (best effort, no delete right
  just leaves it). A kicked update whose `until_date` matches a joiner row's `ban_until` (2 s) ends handling, so no
  goodbye is sent and captcha rows are left alone for the lockdown's own ban; any other ban still gets the goodbye.
- Join requests during a lockdown (`lockdownOnJoinRequest`, group `-7`, `chat_join_request`) are recorded as a joiner row
  with `join_path` request and declined by the worker (`lockdownDeclineOne`, paced, three attempts; a request Telegram
  reports gone counts as declined), never by the handler. The handler always ends the update, so `pendingJoins` (group 0)
  never auto-approves and posts no approve card, and the request path fails closed: a failed lockdown read or row write
  leaves the request pending instead of handing it on (the join paths fail open, because a joiner is still muted).
  A new request from someone with a finished row is reclaimed at once, with no dedupe window, because Telegram delivers
  each request once; requests still pending at the lift are cancelled. The guard reads the lockdown through
  `lockdownActiveLookup`, a test seam. The greetings Accept button (`joinRequestHandler`, `a=accept`) answers an alert
  (`greetings_join_request_lockdown`) and approves nothing while a lockdown is active or cannot be read; Decline and Ban
  still work.
- `startLockdownRow` (`lockdown_start.go`) is the one start path, shared by `/lockdown` and every automatic trigger, so a
  trigger's lockdown is exactly a `/lockdown`: the live bot-rights check, the raw permissions snapshot, the insert behind
  `uk_chat_lockdowns_active`, the lock call, the confirmation and the worker wake. Of two simultaneous callers for one
  chat exactly one gets `lockdownStartStarted` and the other `lockdownStartAlreadyActive` with the running row. It judges
  no person's authority (the caller has) and `/lockdown` maps each outcome to the reply it always sent. When the
  confirmation matches no row because an `/unlockdown` of the unconfirmed row lifted it while the lock call was on its
  way, the row is read again and, lifting or lifted, the stored permissions are put back once more and the outcome is
  `lockdownStartLiftedMeanwhile` (`/lockdown` answers `lockdown_already_lifted`, a trigger posts nothing), so a lock that
  landed after the lift's restore never leaves the group locked with no lockdown (`TestLockdownStartLiftedDuringLock`).
- The join surge trigger is counted by both group `-7` join guards, `lockdownOnJoinMember` through
  `raidCountMemberJoin` and `lockdownOnJoinMessage` (the `new_chat_members` service message) through
  `raidCountMessageJoins`, right after the lockdown join tracker write and before the lockdown is read, so the join
  that tips the threshold is handled by the lockdown it starts. The service message's accounts go to Redis in one
  script call, and the account is the set member, so the two deliveries of one join count once. A self-performed join
  (the sender is the one new member) is counted from the `chat_member` update only: the Bot API sends the service
  message of a join request an administrator approved with the joiner as its sender and only member, exactly like a
  join by link, while the `chat_member` update names the approver (`via_join_request`), so an approved request never
  counts toward the surge and is not recorded as a new member for the flood and AI paths
  (`TestRaidJoinApprovedRequestServiceMessage`). Accepted cost: in a group where the bot is not an administrator (no
  `chat_member` updates) self-joins are not counted at all, and there a lockdown could not be started anyway. Both counters and both
  guard handlers build their `lockdownJoinInput` with `lockdownMemberJoinInput` and `lockdownMessageJoinInputs`, so
  the performer rule cannot drift. It is best effort and Redis only, and a count never bans,
  restricts or deletes anything: when `raidJoinCounts` holds (not the bot, not a request, not an approved user, not
  added by the anonymous admin or by a live creator or administrator) and the chat's different accounts joined within
  60 s reach its threshold, `raidFire` starts the lockdown through `startLockdownRow` exactly as `/lockdown` does, with
  `trigger_kind` `join_surge`, the bot as starter, an empty `reason` and the numbers in the trigger columns. The
  start runs synchronously in the handler, and only the posts that follow it run on goroutines (see the announcement
  bullet above); a crash half way leaves an unconfirmed row the worker settles. The counter shares its one live `getChatMember` of the performer with the guard (it returns the
  status it read and whether it asked), so a join or a join message still makes at most one performer lookup. Settings come from
  `raidSettingsLookup`, a test seam; an unreadable read counts nothing. Joins are recorded while any of the three triggers is
  on (`raidJoinSettings`), because the flood and AI paths read `xenobot:raid:{<chat>}:joined` to tell a new member, and only the
  surge switch lets a count start a lockdown.
- The flood trigger is counted by two watchers that share one function, `raidFloodCountUpdate`: the group `-4` watcher
  (`raidFloodWatcher`, registered in `LoadLockdown`) and the group `12` watcher (`raidFloodLateWatcher`,
  `raidFloodLateGroup`). Both return `ext.ContinueGroups` on every path, so aispam, antiflood, locks and blacklists still
  see every message, and delete nothing: the lockdown's muting stops the flood. What counts (`raidFloodItemKey`) is any
  user content in a supergroup: text, photo, GIF (animation, checked before the document Telegram also sets), sticker,
  video, video note, voice, audio, document, poll, contact, location, venue, dice, story, checklist and game,
  and a rich message, forwards and replies included; an album counts once. A command the bot handles does not count (D-07), and the dispatcher is what says
  which: a handled command returns `ext.EndGroups`, which ends every later group. So the `-4` watcher counts every item
  except a slash-prefixed text (`raidFloodIsSlashText`: a `bot_command` entity at offset 0, or a text starting with `/`
  and a non-space character, which gotgbot's command handler also runs; a media message's caption and a rich message's
  first paragraph are judged the same way, because the handler reads them as the command text), and the group `12` watcher counts only the
  slash-prefixed texts that reach it, the ones no command took: `/word` with no handler, `/////`, and a command addressed
  to another bot (`/start@otherbot`). Never keep a second list of command names for this. Group `12` must stay after every
  group that can end a slash text, so every new handler group that can needs a number below it; group `13`, the conversation
  watcher, handles no command, ignores slash texts and ends no update, so it changes nothing group `12` sees. A slash text that a handler ends is not counted, and
  neither is one that an earlier handler ends (an aispam, antiflood, lock or blacklist deletion at groups `3` to `7`); a
  command that returns `nil` or an error instead of `ext.EndGroups` is counted late, which only raises the counts, so
  new commands should still end with `ext.EndGroups`. Service messages, edited messages, channel posts and bot senders
  never count (gotgbot drops the last three before the watcher). Who never counts: a sender with
  `sender_chat` set (an anonymous administrator, a channel, a linked channel's automatic forward: gotgbot's `IsBot` is
  false for all of them), a Telegram service ID (`staffServiceUserIDs`), the bot, an approved user
  (`IsApprovedForUpdate`) and an administrator by the cached list (`antifloodModule.userIsFloodExempt`; its bounded live
  fallback assumes an administrator when saturated, which only lowers the counts). Checks run cheapest first (chat type,
  sender, item, Redis, settings, approvals, admin list, then one script call under 250 ms; an error is no information).
  The rule is `raidFloodCounts`: at least the chat's threshold (default 30) of items in the fixed 30 s window, at least
  60% of them from members who joined in the last 24 h, from at least 3 such accounts; the windows, the 60% and the
  3-account floor are code constants. It then calls `raidFire` with `trigger_kind` `flood`, the item count, window 30
  and the percent. Without Redis it is inert.
- AI never decides alone (RAID-05). A `/aispam` delete verdict only adds one item to the AI burst counter, through
  `raidAIRecordVerdict` at the end of `processAISpam`'s delete branch, which first reads the chat's own settings
  (`raidSettingsLookup` under `raidSettingsTimeout`): an off `ai_enabled` or an unreadable setting counts nothing, so
  the Redis sets are not written either. Only `raidAICounts` (at least the chat's `ai_threshold`, default 5
  (`raiddetection.DefaultAIThreshold`), of verdict items from at least 3 accounts in the fixed 120 s window, and a
  threshold below `raiddetection.MinThreshold` never counts) calls `raidFire` with `trigger_kind` `ai_burst`, exactly
  as `/lockdown` and the other triggers start a lockdown. Every delete verdict from any account feeds it (D-19), an
  established member's included, and a keep verdict never does; a basic group, an anonymous or non-positive sender and
  the bot itself never count. Nothing on the counting path deletes, restricts or bans: the `/aispam` deletion itself is
  unchanged, and the lockdown's muting is what stops the raid. The start runs on its own goroutine
  (`raidAIFireAsync`, counted in `raidAIFires`, a `raidPostTracker`, and starting with
  `defer error_handling.RecoverFromPanic`), so no `/aispam` or raid AI worker waits on it; `raidFire` keeps its own
  `raidFireTimeout` and its 60 s latch, which bounds how many starts exist per chat. During a rolling
  deploy an old replica that wins `BeginAlert` for an `ai_burst` row renders the manual wording and no spammer sample;
  that is accepted, like the other rolling-deploy caveats here.
- The raid AI candidate watcher (`raidAIWatcher`, group `2`, registered in `LoadLockdown`) picks the texts the raid path
  asks TypeSafe about, even in a group that never enabled `/aispam` (D-01, D-02). It returns `ext.ContinueGroups` on
  every path, never waits on AI, and deletes, restricts, bans and posts nothing. It is supergroups only, and a text
  candidate is a message with `Text` set: a caption belongs to the image path. Checks run cheapest first: the chat
  type, `raidFloodSenderCounts` (so no `sender_chat`, automatic forward, Telegram service ID or the bot), the item, the
  provider (`raidAITextConfigured`: `ENABLE_AISPAM` and `TYPESAFE_API_KEY`), Redis, the chat's settings (`ai_enabled`),
  the candidate script, the rule, then `aispamCarvedOut` (pending captcha, cached admin, approved) because it costs
  more, then the enqueue. The rule is: the sender is a new member (joined within 24 h) and the text carries a link
  (`aispamLinkDomains`), is a forward, or repeats one of their last 5 texts of at least 10 runes. Established members'
  messages, plain texts, admins, approved users, members with a pending captcha and basic groups are never sent to any AI.
- A raid-only text check sends TypeSafe less than `/aispam` does (`raidAIState`, built by `raidAIStateOf`, WR-03), because the
  chat never switched `/aispam` on: the chat's title and language, the sender's first-seen days and a
  `messages_last_hour` of 1 (the raid path keeps no sender history), and the message's text, `has_link`, link domains
  and `is_forward`. It never carries the chat description (no live `getChat`), the chat rules, the sender's warn
  count, the reply flag or `recent_from_sender`; `raidAIState` has no field for them, and `/aispam`'s own `aispamState`
  request is unchanged (`aispamJevDecide` takes either). `TestRaidAITextRequestIsMinimal` reads the request body the
  TypeSafe server receives. The `/lockdown` help never claimed more than "suspicious text ... is checked by TypeSafe",
  so it is unchanged.
- The raid path's text checks never double the `/aispam` call: `aispamWillJudge` (the TypeSafe configuration,
  `aispam.IsAISpamEnabled` and a breaker that is not paused, the gates at the top of `checkAISpam`) hands a text to
  `/aispam` whenever `/aispam` will judge it, and the watcher then sends nothing, so a message makes at most one
  TypeSafe call; `/aispam`'s own delete verdict is what feeds the burst counter there (D-03, D-19). Where `/aispam` is
  off, the raid-only check reports a verdict and never deletes. Raid-only checks never record the `/aispam` sender
  history (it stores raw text), never post the `/aispam` breaker notice (the tripped return of
  `aispamBreakerRecordFailure` is ignored, because the chat may never have enabled `/aispam`) and share its per-chat
  breaker silently: a paused chat is not asked and the check counts as shed. Without Redis the watcher does nothing.
- The raid AI pool (`raid_ai.go`, D-18) is separate from the `/aispam` queue and shared by raid-only text and image
  checks: 128 queued jobs (`raidAIQueueCapacity`), 4 workers (`raidAIWorkerCount`) started once, each recovering from
  panics, per job too. A full queue or a draining process sheds the job (`raidAIShed`); the in-flight count is a
  `raidPostTracker` (`raidAIJobs`), taken before `raidAIDraining` is read, never a `sync.WaitGroup`. A raid-only text job
  reports a spam verdict (`aispamIsDelete`) to `raidAIRecordVerdict` and nothing else; a slow, failing or paused
  provider is no verdict. Before its TypeSafe call a raid-only text job reserves a unit of the hourly text budgets (10 per
  account per group, 200 per group, 1000 in all, LKR-08, see the Data section); a refusal is `Capped`, a Redis error
  `Shed`, both no verdict. The worker that reports the tipping verdict hands the lockdown start to `raidAIFireAsync` and
  moves on (above). Every provider call derives from `raidAIContext()`, which `StopRaidAI` cancels at shutdown (see
  Startup and shutdown). Tests that call `StopRaidAI` must restore the pool afterwards (`restoreRaidAIPool`), because a
  drain sets the draining flag and cancels the context for good.
- The raid AI image checks (`raid_ai_media.go`, `raid_ai_image.go`) are the Claude half of RAID-04. The same group `2`
  watcher (`raidAIWatch`) sends a message with no `Text` and a media frame (`raidAIMediaRef`) down the image path: only a
  new member's media is a candidate (the candidate script asked with an empty hash, so nothing is recorded), after
  `raidAIImageConfigured` (`ENABLE_AISPAM` and `ANTHROPIC_API_KEY`), Redis, the chat's `ai_enabled` and `aispamCarvedOut`, and the job joins the
  shared pool. Without the key no `getFile` is made and no image leaves the server. The frame is the photo size whose
  larger side is nearest 1024 px, a regular static sticker's WebP, or Telegram's own thumbnail for a GIF, video, animated
  or video sticker; a missing thumbnail, a custom emoji or mask sticker, a video note, a document, a voice note, a
  declared size over `claude.MaxImageBytes` (5 MiB), a body over it, or bytes that `http.DetectContentType` does not call
  JPEG, PNG or WebP give nothing. Only the image bytes and the code-owned instruction go to Anthropic, never the caption,
  names, chat or user data (the separate AI spam-name rule sends the three names and nothing else). A verdict of at least `raidAIImageBar` (0.85, a code constant) counts as one spam item for
  the AI burst counter, anything below it is kept; a refusal stop counts in `RaidAIStats.Blocked` and every other
  failure (`getFile`, download, provider) in `Failed`, and both are no verdict. A retired or unknown model answers 404
  `not_found_error`, a failure logged at Warn with its status and error type (there is no model-stage warning: a Messages
  answer carries no lifecycle stage). The request carries the image block, one fixed text block, the code-owned system
  instruction and one forced strict tool (`claude.ToolName`, a single `spam_probability` number); thinking is disabled
  and no `temperature`, `top_p` or `top_k` is sent, because the default model answers 400 to them.
  Nothing on this path deletes, restricts, bans or posts, and every call derives from `raidAIContext()`.
- Before any provider call an image job passes, cheapest and most decisive first (`raidAIProcessImage`): the album gate, the
  fire-latch skip (`EXISTS xenobot:raid:{<chat>}:fire`: a lockdown was just attempted, so more checks are wasted), the verdict
  cache by `file_unique_id`, then the hourly budgets, then the download and the call. Each refusal is no verdict and is
  counted: `RaidAIStats.Capped` for a budget refusal, `RaidAIStats.Cached` for a verdict served from the cache, a photo
  dropped by the album gate or a check skipped for the latch (a Redis error counts as `Shed`). A cached verdict costs no
  budget and no provider call; it is judged against the same bar and counted as spam or kept like a fresh one, but it is
  not `Checked`, which counts only provider answers that carried a verdict. Jobs that carry one image at the same moment
  share one verdict step (`raidAIImageFlight`, a singleflight keyed by chat ID and `file_unique_id`), so overlapping
  posts of one sticker in one chat make one call, the followers count as cached and they share its failure too. Another
  chat never joins that flight, so it cannot inherit a refusal that belongs to the leader's chat; the verdict cache still
  serves it afterwards. The join and flood triggers are
  not touched by any of this.
- The image checks have their own provider breakers (`raid_ai_breaker.go`), checked after the verdict cache and before the
  budget, so a paused check spends no unit. Five provider failures in one chat pause that chat's image checks for 5 minutes
  (`raidAIImageFailures`, `raidAIImageCooldown`); a success clears the count. A provider-wide pause stops every chat's
  image checks: a rejected key or account (`claude.HTTPError.KeyRejected()`: 401, 402 or 403) pauses all chats for 5
  minutes (`raidAIImageKeyPause`), and a 429 whose `retry-after` (`RetryDelay`) is over 2 s pauses all chats for that
  delay, at most 5 minutes (the Claude client itself retries a shorter wait once and drops a longer one; a 5xx, 529,
  network error or unusable answer counts toward the chat's five). Each pause logs one warning naming its reason (status
  and error type only) and its end, and none posts anything: a paused check is `Shed`. Only provider answers count; a
  `getFile` or download failure never does, and a refusal stop counts as an answer, not a failure. The breaker clock is
  `raidNow`. The breaker map holds at most 10000 chats (`raidAIImageBreakerMaxChats`); when it is full the idle breakers (not paused, and
  no failures or a last failure older than `raidAIImageCooldown`) are evicted; `/aispam`'s own per-chat breaker map
  (`aispamBreakerMaxChats`, 10000) prunes its stale entries (not paused, last failure older than `aispamBreakerCooldown`)
  the same way when it is full, and if every tracked chat is failing or paused a new chat stays untracked, so it cannot be
  paused, with one warning per process. The
  raid-only TypeSafe text checks keep sharing `/aispam`'s per-chat breaker silently and never touch these.
- An automatic lockdown (`lockdownStartedAutomatically`: `trigger_kind` `join_surge`, `flood` or `ai_burst`) is
  described as such to admins. Every site that switches on the kind knows all three: `lockdownTriggerSentence`,
  `raidPostNotice` (an unknown kind posts no public notice), `lockdownAlertTriggerLine` and `lockdownRenderSample`
  (counts line `lockdown_alert_counts_ai` for an AI alert, which does not say the listed accounts joined; the burst holds
  recent joiners only, see `:aispammers` above). `TestLockdownTriggerKindsAllSurfaces` renders every kind in
  `models.LockdownTriggerKinds()` on every one of them, so a new kind added there without the same case everywhere
  fails it. `/lockdownstatus` opens with `lockdown_status_active_auto` and the trigger sentence
  (`lockdownTriggerSentence`, from the row's trigger columns, never from `reason`) instead of "started by" the bot, and
  `/lockdown` during one answers `lockdown_already_active_auto` plus the same sentence and starts nothing
  (`lockdownAlreadyActiveText`); every other kind, a manual lockdown included, reads as before.
- A lockdown never touches another group: every lockdown query is keyed by `chat_id` or `lockdown_id`, and the worker
  calls Telegram with the row's own chat, so two locked groups lift in either order without a call or post in the other.
- The old raid mode is retired (`antiraid.go`, LOCK-15). `/antiraid`, `/raidtime` and `/raidactiontime` are one pointer
  command (`antiraidRetiredDesc`, not `Disableable` because its handler checks no disabled name, no checks) that replies `lockdown_antiraid_retired` and changes
  nothing; a press on an old `antiraid|` button is answered once with the same text and changes nothing. `/autoantiraid`
  (`autoantiraidDesc`) is kept as an alias of the join-surge threshold: with words it runs `autolockdownApply` with
  `joins` in front, alone it shows the triggers, and it has exactly `/autolockdown`'s checks
  (`requireAutoLockdownAuthority`, a live `getChatMember`) and anonymous-admin re-entry, so it is stricter than the old
  command, which any cached admin could use. There is no join handler at group `-5` (the group now hosts the service message deletion watcher, which is not a join handler) and no expiry poller: nobody is
  temp-banned by the raid mode, whatever an old `xenobot:antiraid:*` key says. The keys are removed by
  `sweepRetiredAntiRaidKeys` (`SCAN` with `COUNT 100` and `UNLINK`, started once per process from `LoadAntiRaid` in a
  recover-protected goroutine, bounded to 30 s, a no-op without Redis). During a rolling deploy an old replica can still
  temp-ban until it stops and can leave new keys, which the next start's sweep clears. The `antiraid_settings` table and
  its model stay (migrations are append-only, and the legacy backup module reads and resets the table directly); the
  `xenobot/db/antiraid` repository is gone, since nothing but tests called it, and no command reads the timing columns
  any more.
- The lockdown lift runs in the same worker after `/unlockdown` restored the permissions. It unbans (`only_if_banned=true`)
  only a joiner whose live `getChatMember`, read in the same paced unit as the unban (so a slot wait or a 429 retry reads
  again, `TestLockdownUnbanRereadsAfterWait`), shows kicked with that row's `ban_until` (`isLockdownBan`, 2 s tolerance); anyone
  else, a deliberate `/ban` or `/tban` included, is kept and never touched (a staff `/ban` or `/tban` over a lockdown's
  ban replaces it with its own end date, so it falls here too; see the StaffActions bullet). A ban call that failed
  without a refusal (a 5xx, a timeout) may still have taken effect, so before anything else the lift (inline in
  `liftLockdownRow` before `FinishLift`, and in every worker cycle before `CancelPending`) moves every `ban_failed` row
  and every pending row with an attempt counted (join requests excepted) to `banned` with detail
  `models.JoinerDetailLiftCheck` and the attempts at zero (`lockdown.RouteUncertainBans`): the live check then unbans a
  marker ban, keeps a ban of another date, and cancels the row when the member carries no ban at all, so a ban that
  never landed is not counted as kept (`TestLockdownLiftChecksBansWhoseAnswerFailed`). The other joiners still pending
  when the lift starts are cancelled and never banned. Rows are handled in the order they were recorded, and the tally is posted once, by the
  replica whose `FinishLift` conditional update won (`FinishLift` treats a non-request `ban_failed` row as unfinished, so a
  ban whose failure was recorded after the lift routed uncertain bans is still routed to the live-checked unban, LKR-02); a lockdown with nothing to report posts none. When the lift itself
  wins `FinishLift` (nothing was left for the worker, e.g. only kept bans), the caller (`/unlockdown`, the alert's Lift
  Confirm, the settings menu's Lift Yes) posts that same tally after its own announcement through
  `lockdownPostInlineTally` (`TestLockdownInlineLiftPostsTally`).
- A lockdown has no end date but its bans do: each joiner's ban lasts `lockdownBanSpan` (330 days) from the join, so a
  lockdown that outlasts that stops banning the raiders it removed (Telegram bans of 30 s to 366 days are the only
  finite ones, and a longer one would be permanent and look like a deliberate ban). This is an accepted limit; the
  worker does not re-ban, and the help text says so. At the lift a joiner who is `left` with a `ban_until` in the past
  (`lockdownBanExpired`) is moved to `kept` with detail `models.JoinerDetailBanExpired` (the joiner state check has no
  state for it, and migrations are append-only), and the tally reports those as `lockdown_lift_tally_expired`, apart
  from the `kept` ones someone unbanned early or banned on purpose; it never says they were left on purpose.
- The alert of a lockdown is decided once, by the conditional `lockdown.BeginAlert` (`alert_started_at IS NULL`, in a
  transaction that also creates the copy rows and saves the burst snapshot), and only the lockdown worker runs it
  (`lockdownPlanAlerts`, for every confirmed active lockdown without `alert_started_at`), so `/lockdown`, the settle
  step and a restart share one path (`/lockdown` only wakes the worker). A group with no destination still gets
  stamped, so a Staff Group linked or a log channel set later never receives an old alert. The alert goes to the linked
  Staff Group (always) and to the group's log channel only when its `admin` category is on (`lockdownAlertDestinations`,
  through `actionlog.Destination`, which also gives the usual group header the log copy starts with and stores in its
  `body`); the log copy is in the locked group's language. The locked group itself never gets an alert. The log
  destination is checked again just before a log copy is sent: a channel that no longer takes the `admin` category gets
  nothing, and the copy is ended as failed after three tries. A staff copy is checked the same way against a fresh
  `staff.GetLinkOfGroupFresh`: when the group is no longer linked, or linked to another Staff Group than the copy's
  destination, the copy is ended as failed at once with the detail `no longer linked` and nothing is sent; an unreadable
  link leaves the copy pending without an attempt. Copies are claimed with a conditional update and posted
  through `lockdownPaced` (`lockdownPostAlerts`); only a pending copy of an active lockdown is listed, so a lifted
  lockdown's copy is never sent. The alert shows the trigger, the counts, a sample of up to 10 accounts and the invite
  link (see `chat_lockdown_burst`), and every name, username and link is escaped and spliced in after the translator.
- The alert copies resume like joiner rows. A copy claimed (`posting`) or close-claimed (`posted` with `claimed_at`) for
  over 5 minutes (`lockdownStaleClaim`) is released by the first cycle of any replica, in `lockdownReleaseStale` through
  `lockdown.ReleaseStaleAlertClaims`, without counting an attempt, so a crash between the send and the record can post a
  second copy (accepted over a lost one). A send is tried three times (`lockdownMaxAttempts`, then `FailAlertSlot` with
  Telegram's reason), a rate limit or a shutdown costs no attempt, each copy has its own claim and attempts so one
  failing destination never holds the other back, and a lockdown confirmed by the settle step is alerted in the same
  cycle (the plan step runs after `lockdownSettleUnconfirmed`).
- Alert copies marked `edit_pending` are refreshed by `lockdownSyncAlertCopies` (a step of `runLockdownCycle`, before the
  close step): `ListAlertSlotsToSyncFresh` lists posted, open, unclaimed copies of active lockdowns, `ClaimAlertSync`
  claims one with the close claim's `claimed_at`, and the copy is edited to its stored `body` plus the footers
  (`lockdownAlertFooters`, today the "Link revoked by X" line) with the keyboard `lockdownAlertKeyboard` gives it now (no
  Revoke button after a revoke, Lift and Ban stay), bounded by `lockdownAlertBatch` per cycle. A rate limit or a shutdown
  gives the claim back free, a gone message closes the copy, and the third failed edit gives the refresh up
  (`RecordAlertSynced`) so a copy never loops. The close step appends the same footers before the lifted footer. A copy posted after a revoke (alert or reminder,
  `lockdownPostAlertSlot`) is sent with the same footers at once, while its stored `body` stays without them.
  `RecordAlertSynced(id, buttonsLive)` clears `edit_pending` only while `buttons_live` still has the value the edit was
  made with, and the sync step reads the copy again after claiming it, so a mark set while an edit ran (a reminder
  taking the previous one's buttons off) survives and the next cycle edits the copy again.
- Reminders: every `lockdownReminderEvery` (1 hour, counted from `alert_started_at`, never from the lock) the worker
  (`lockdownPlanReminders`, right before the poster in `runLockdownCycle`) plans one reminder copy per alert destination:
  kind `reminder`, `seq = floor((now - alert_started_at) / lockdownReminderEvery)`, inserted by
  `lockdown.PlanReminderSlots` with `ON CONFLICT DO NOTHING` on the slot key, so exactly one row exists per reminder and
  destination whichever replica plans it. A cycle reads `lockdownReminderBatch` (50) remindable lockdowns after the
  in-memory cursor `lockdownReminderCursor` (`lockdown.ListRemindableFresh(afterID, limit)`) and a short batch starts
  over from the lowest ID, so more due lockdowns than one batch are all reached within a few cycles
  (`TestLockdownRemindersReachEveryLockdown`). Only the current seq is ever planned (no backlog after downtime, and an
  alert older than this feature does not fire a burst), and a pending reminder behind the current seq is marked failed
  with detail `superseded` instead of posted. The destinations are the alert's destination kinds
  (`lockdown.AlertDestKinds`) resolved again by `lockdownAlertDestinations`, so a Staff Group unlinked since, a kind the
  alert never went to and a log channel whose `admin` category is now off get none. Reminders use the alert's claims,
  retries and stale-claim release, so the duplicate-over-lost rule above holds: a reminder claimed in `posting` for over
  5 minutes (`lockdownStaleClaim`) is released and its send repeated, which can post it twice after a crash, unless a newer reminder is due by
  then, in which case it is superseded and lost on purpose. Posting a reminder calls `lockdown.SupersedeReminders`: the
  older reminders of that destination get `buttons_live` false and `edit_pending` true and lose their buttons through the
  sync step; the original alert copy keeps its buttons until the lift. Planning stops with the lockdown being active
  (`PlanReminderSlots` checks it in its transaction, the poster lists only active lockdowns), and the lift's close step
  edits every alert and reminder copy to the lifted footer. A reminder shows the reason (for an automatic lockdown the
  trigger sentence from `lockdownTriggerSentence` in its place, since it has no reason), the joiners removed so far
  (`lockdownRemovedSoFar`, response bans included), the ones still pending and the alert's link line, with no sample;
  its Ban label is counted when the reminder is posted.
- At the lift, whether it came from `/unlockdown` or from the alert's button, the worker edits every posted alert copy to its
  stored `body` plus "Lifted by X at T" (`lockdown_alert_lifted_footer`, the lifter and `lift_started_at` read from the
  lockdown row) with no buttons (`lockdownCloseAlerts`, run after `lockdownProcessLifts` in every cycle, so a restart and
  a second replica finish it). A copy is claimed through `lockdown.ClaimAlertClose` (it reuses `claimed_at`, which a
  posted copy has no other use for; `attempts` is one counter for post, refresh and close, so a claim of a copy still
  marked `edit_pending` resets it to zero and clears the mark in the same update, and the close is then read again, so
  refreshes that failed before the lift cannot use up the close's attempts), listed only while its lockdown is not active, newest first and at most
  `lockdownAlertBatch` per cycle, and recorded with `closed_at` by `RecordAlertClosed`, so it is edited exactly once. A
  gone ("message to edit not found", "message can't be edited", `MESSAGE_ID_INVALID`) or unmodified copy counts as closed;
  a rate limit or shutdown gives the claim back without an attempt and ends the step for that cycle; any other failure
  costs an attempt and the third closes the copy with Telegram's reason.
- "Ban N recent joiners" decides each account of the burst with `decideLockdownResponseBan` from its live status and
  bans with empty options (no end date, no `revoke_messages`) through `lockdownPaced`, in `lockdownResponseBanOne` only.
  A live creator or administrator, an approved user, the bot itself and a joiner recorded exempt (let in by an admin,
  D-22: skipped `let_in` from a fresh read, with no Telegram call, also when the row turned exempt after the run was
  queued) are never banned; a join an admin performed in the 10 minutes before the lock never becomes a burst row at
  all (the tracker's `x`, LKR-07), so it is never in N or the queue. A ban someone else placed is never shortened (a kicked account is banned again only when
  it is under the lockdown's own ban, which the new ban upgrades). The joiner row is claimed to acting before the
  call and moved to `kept` with detail `response_ban` after it, so the worker's marker ban and the lift's unban never
  touch it; on a skip, a failure or a rate limit the joiner row goes back to the state and detail it came from, and a
  row held by the worker or the lift (acting, unbanning) puts the account back in the queue without an attempt. The
  lift never unbans a response ban and its tally counts it among the ones left alone on purpose, while
  `/lockdownstatus` still counts it as removed (`lockdownRemovedSoFar`: banned plus kept with detail `response_ban`).
  Kept rows are not reclaimed on a re-join (`lockdownReclaimStates`), so someone an admin unbans by hand during the
  lockdown and who joins again is not banned again and gets no new joiner row, still muted by the locked defaults; this
  is an accepted limit (research Pitfall 3).
- The "Ban N recent joiners" button is wired end to end. Approved users are read fresh from the database through
  `approvals.ListApprovedIDsFresh` (the `lockdownApprovedLookup` seam), never the cached `IsUserApproved`, which turns a
  failed read into "not approved": when the read fails the Ask answers `lockdown_ban_check_failed` and posts no card, a
  Confirm starts no run, and a running run waits (the next pass reads again), so nobody is banned without the list. N
  and the run's queue leave out approved users, the bot and, through `CountBanCandidatesFresh`, joiners an admin let in.
  Confirm edits the card to "Banning N…" first and then calls `lockdown.StartBanRun` with the card's chat and message
  stored on the run in the same insert, so the worker's result edit can never be overwritten by the running text. The
  lockdown worker executes the run (`lockdownProcessBanRuns`, after `lockdownBanPending` in every cycle, in batches of
  `lockdownWorkerBatch`) through `lockdownResponseBanOne`, and the result of a finished run is delivered by
  `lockdownReportBanRuns`, a step of `runLockdownCycle` right after it, which resumes from the database like the alert
  close step: a run (done or stopped) with `reported_at` NULL is claimed (`ClaimBanRunReport`, `report_claimed_at`), so
  one replica delivers it; the card edit (text from `lockdownBanResultText`) and the one `#LOCKDOWN_BAN` post are
  separate steps, each recorded once settled (`RecordBanRunReportStep`), so a step that was delivered is never repeated
  while the other is retried and the post is not sent twice once recorded. A rate limit or a shutdown gives the claim
  back without an attempt and ends the step for the cycle, any other failure costs an attempt on `report_attempts`
  (back to zero when a step settles) and the third gives that step up with a warning, and `lockdownReleaseStale` returns
  a claim older than `lockdownStaleClaim` through `ReleaseStaleBanRunReportClaims`, so a crash between the send and the
  record can repeat a step (duplicate accepted over a lost one). The button stays
  until the lift: a later press starts a new run that handles only accounts no earlier press handled (a burst row in a
  terminal state is never queued again; approved users are never queued and stay unhandled), and its N counts only those.
  A restart resumes a run on any replica (`ReleaseStaleBurstClaims` returns an abandoned claim to the queue). A run of a
  lockdown that is no longer active is stopped, not left: the lockdown is read again before every account, so a lift
  that starts in the middle of a batch ends the run at the next account (and `lockdownResponseBanOne` reads it once more
  inside the paced unit, right before `banChatMember`, because the wait for a slot can take a minute: a lockdown no
  longer active then restores the joiner row, queues the account again without an attempt and sends no ban), `UnqueueBanRun` gives the queued accounts back
  (unhandled, no run; an acting row is left to its call in flight), the run moves to `stopped` through the same
  conditional finish and its card ends with `lockdown_ban_stopped`. The report counts banned (with the declined join
  requests among them on their own line), skipped with one line per reason (admin, approved, already banned, let in by an
  admin) and failed, naming up to 10 failed accounts with their ID and Telegram's stored reason and counting the rest.
  The `#LOCKDOWN_BAN` post goes to the locked group's log channel under the admin category through `actionlog.Destination`
  and the lockdown pacer, names the admin who pressed Ban, is not localized in its hashtag, and is sent only for a run
  that handled at least one account; a failed post is retried as above and nothing is posted when the category is off.
  `lockdownReleaseStale` also returns stale burst claims to the queue. These bans write nothing to the staff audit and
  cannot be undone. The card and button say only that the accounts are banned for good and cannot rejoin, which is
  exactly what the call does (no `revoke_messages` is sent, so nothing is said about their messages).
- `resolveUnmutePermissions` returns `(permissions, error)` and is the one choke point of every unmute; it is a wrapper of
  `resolveUnmutePermissionsWithLockdown`, which returns the same permissions and error plus whether a lockdown was
  active, so a caller can choose its words without a second lookup (the member requirements' lift of a mute whose notice
  could not be delivered, their rejoin reset and "I fixed it" use the sibling through `memberReqUnmutePermissions` and
  `memberReqLiftMute`).
  During an active lockdown it returns the lockdown's stored pre-lockdown permissions, because the group's live defaults are then
  the locked set and copying them into a user's own restriction would leave them muted after the lift (D-23). Every unmute
  path goes through it: `/unmute`, the unrestrict button's Unmute, a captcha pass, staff `/unmute` (and so the undo of a
  staff mute) and the requirements' lifts (the undeliverable notice, the rejoin reset and "I fixed it"). It reads the lockdown fresh through the `lockdownSnapshotLookup` seam, only for a chat with a non-zero ID,
  and only an active row counts. None of them may restrict or announce an unmute when it returns an error: `/unmute` and
  the button report the error, a captcha pass schedules its retry, and staff `/unmute` fails that group. The `/unmute`
  reply adds `mutes_unmute_lockdown_note` during a lockdown.
- The forward blocklist commands (`staff_forwardblock.go`, registered from `LoadStaff` through `helpers.WrapCommand`, none
  `Disableable`): `/addfwdblock <ID or @username>`, `/rmfwdblock <ID>`, `/fwdblocklist` and `/fwdblockaction [none|warn|mute|kick|ban]`
  work only inside a Staff Group, and every descriptor's checks run in this order: `RejectAnonymousSender`, `RequireGroup`,
  `requireStaffGroup` (a fresh `staff.GetStaffGroupFresh`: not one replies `staff_unset_not_staff`, an unreadable row
  `staff_check_failed`), `RequireUserAdmin` (the cached list, so a plain member is refused as for every admin command) and,
  for a write, `requireStaffGroupCreator` (a live `chat_status.CheckOwner` on the Staff Group, never the admin cache: unknown
  replies `staff_check_failed`, a mismatch `staff_fwdblock_owner_only`, and nothing is written or looked up on either).
  Writes are the Staff Group's live creator only (add, remove, and `/fwdblockaction` with an argument, whose creator check
  runs in the handler because the same command also reads); reading (`/fwdblocklist`, `/fwdblockaction` with no argument)
  needs only an administrator of the Staff Group. This is deliberately stricter than "creator or administrator": the list
  changes what the bot does to members in every linked group, an administrator of the Staff Group is not known to be an
  administrator of each linked group, and nobody acts in a group where they are not an admin; the Staff Group's creator
  is the one person the code proves is the creator of every linked group, because a link is deleted when its maker stops
  being the live creator of either side. Relaxing it later is one check swap. The handlers call apply functions that
  judge no person's rights (`applyForwardBlockAdd`, `applyForwardBlockRemove`, `applyForwardBlockRemoveByID`,
  `applyForwardBlockAction`, each returning a typed result with a zero-value success outcome and writing through the
  `forwardBlockWrites` seam), and `forwardBlockAddText`, `forwardBlockRemoveText` and `forwardBlockActionText` word every
  outcome once for the commands and the settings page. A source ref is parsed strictly first (`parseForwardBlockRef`: a
  negative ID through `parseStaffChatIDArg`, an `@name` through `staffUsernameRe`, nothing else, and a bad ref makes no
  Telegram call). An `@username` is resolved by one live `getChat` through the seam `forwardBlockResolve` (a raw request
  because gotgbot's `GetChat` takes only an int64, bounded by 8 s) and stored as its numeric chat ID, never re-resolved: a
  Telegram client error other than 429 for a name is not found, a result that is not a channel, supergroup or group with
  a negative ID is not a source, and a 429, a 5xx, a transport error or a timeout stores nothing. A typed negative ID is
  stored as typed: a resolvable one is type-checked and gets its title, a definite client error (a channel the bot cannot
  see) is stored unverified with an empty title, and an unknown error stores nothing. The commands answer only inside the
  Staff Group and no notice names a source or the Staff Group outside it; the list shows the ID in code and the escaped
  title (at most 40, then a more-line). `rmfwdblock` takes the source chat ID the list shows. The private-only Blocked sources page
  (page `v`, see Callbacks) is the same door for the same writes: it calls `applyForwardBlockAdd`, `applyForwardBlockRemoveByID` and
  `applyForwardBlockAction` under the tenth settings right, so there is no second write path. `TestForwardBlockCommands`,
  `TestForwardBlockCommandRefusals`, `TestApplyForwardBlockAdd`, `TestApplyForwardBlockRemove` and
  `TestApplyForwardBlockAction` hold it.
- The forward blocklist watcher's failures (`forwardBlockWarnGates`, one `memberDeleteWarnGate` per kind: cannot act, list
  unreadable, authority unknown, delete failed, punishment failed; each logs one line per chat per hour through
  `forwardBlockWarnf`, so a busy group in an incident writes five lines an hour at most). Every line carries the chat and user
  IDs and the Telegram error code or class (`forwardBlockErrClass`, never the error text, which for a wrapped delete holds a
  message ID) and never a title, text, message ID or source. A bot that is not an administrator logs the cannot-act line and
  acts on nothing; a missing delete right still punishes and a missing restrict right still deletes, each with its own line;
  a refused delete or punishment is logged and never retried, and the cached bot-right predicates stop calls into a chat the
  bot cannot act in, so there is no loop and no new latch (the Staff Group sees the same fact in the `/staff` panel's link
  health). Accepted limits, stated and not tested as wanted behaviour: the punishment latch and the authority memo are per
  replica, so two replicas can each punish an album's member once and each ask the owner check once a minute; a forward that
  the blacklist watcher also matches can be acted on by both because this watcher never ends an update; a forward from a
  user or hidden user is never matched; a message posted as a channel (`sender_chat`) is never acted on; and the list is
  one action for every source with no timed duration. `TestForwardBlockWatcherDeletes` (the end-to-end tracer through the
  real dispatcher), `TestForwardBlockWatcherPunishments`, `TestForwardBlockWatcherSpares`,
  `TestForwardBlockWatcherUnknownNeverActs`, `TestForwardBlockWatcherAuthority`, `TestForwardBlockWatcherBotRights`,
  `TestForwardBlockWatcherNeverEndsUpdate`, `TestForwardBlockWatcherCost`, `TestForwardBlockSourceOf` and
  `TestForwardBlockWatcherGroup` hold it (`staff_forwardblock_watch_test.go`; toolkit `staff_forwardblock_env_test.go`:
  `newFwdWatchEnv` on the staff action environment with one linked group, a settable `deletionNow` through `fwdClock`, and
  `fwdWatchClient` to take the bot's delete right away).
- StaffActions (staff `/ban` across linked groups): per-group authority is only the live `getChatMember(group, issuer)`
  answer, creator or administrator with `can_restrict_members`, never the cached admin predicates. The link owner is
  rechecked through `recheckLink`, which also reads the group's link fresh once both owners match and answers
  `staffRecheckGone` when the row is gone or is another row (an unlink, or a link made again); the fan-out reads that
  as "no longer linked" (`staffReasonSkipNoLongerLinked`), while a removal for an owner change stays "link removed".
  Right before each write, of an action and of an undo alike, the link is read fresh once more
  (`staffLinkStillCurrent`, seam `staffLinkCurrentLookup`) and must still be the same link row of the same Staff Group,
  else the group gets no write and reads "no longer linked" (a failed read fails the group) (`TestRecheckLinkGoneRow`,
  `TestStaffActionSkipsUnlinkedGroup`, `TestStaffUndoSkipsUnlinkedGroup`). No write ever targets the Staff Group and
  nothing is posted into a linked group's own chat. Each group where an action was applied gets one post in its log channel under the admin category
  (`staff_log.go`), sent through `staffPaced` after the group's result is set, naming the issuer and target and saying
  "via Staff Group" but never the Staff Group's title or ID. A failed post never changes that result. Undos are
  logged the same way, as `#STAFF_UNDO` through the shared `sendStaffLogPost`: one post per group where the undo
  succeeded, sent after that group's undo result is stored, naming the presser (not the original issuer), the target
  and what was undone, never the Staff Group; skipped and failed groups get no post.
- Every staff run registers with `joinStaffRuns` and starts through `startJoinedStaffRun` with a `staffRunSpec`. A panic in the
  coordinator's progress loop is recovered inside it, and the coordinator still waits for the fan-out, renewing the target lock,
  before it releases the lock (`TestStaffRunCoordinatorPanicKeepsTargetLock`). Its coordinator goroutine is the only writer of
  the run's message, and the per-group hooks (record result, log post) run in the worker after `progress.set`.
- Staff `/ban`, `/mute`, `/kick`, `/unban` and `/unmute` never lift a ban by accident. `restrictChatMember` and
  `unbanChatMember` replace the target's status server-side, so per group the target's live status decides the call:
  restrict goes only to a member or a restricted target (on a kicked target it would replace the ban), the
  member-removing unban (`only_if_banned=false`) is only `/kick` on a current member, and every `/unban` sends
  `only_if_banned=true`. A kicked target skips mute, kick and unmute as "not in group". The decision lives in
  `decideStaffAction` alone; `executeStaffCall` switches only on its verdict. Keep new actions inside that table.
  Because a mute, a kick and an unmute replace the target's status, and a timed ban replaces a ban's end date,
  `executeStaffCall` reads the target live once more inside their paced unit, right before the write
  (`staffActionWriteCheck` run by `executeStaffWrite`; so a retry after a 429 wait reads again), and decides again with
  `decideStaffAction` (`staffRedecide`, and `staffRedecideBan` for a timed ban, which repeats the lockdown-ban lookup and
  fails the group closed when it cannot be read; a permanent ban needs no second read): when the fresh verdict is no longer
  that call nothing is sent and the group gets the fresh verdict's reason (`staffStateChangedError`,
  `TestStaffActionRereadsBeforeWrite`, `TestStaffActionUnmuteRereadsBeforeWrite`, `TestStaffActionTimedBanRereadsBeforeWrite`).
  Every undo call likewise re-reads the target inside its paced unit and runs `decideStaffUndo` again at the first decision's
  clock (`staffUndoWriteCheck`); a changed state skips the group as `skip_changed_since`, not reached, so the claim can be given
  back (`TestStaffUndoRereadsBeforeWrite`). `/unlinkstaff` tells only the group's live creator whether the group is linked;
  anyone else gets `staff_unlink_refuse_not_owner` (or `staff_check_failed` when the owner lookup fails) whatever the link state.
  Its one exception to "a ban never shortens a ban" is a lockdown's own ban: for a staff ban (`/ban`, `/tban`) on a
  kicked target with an end date, `runStaffActionInGroup` asks `staffLockdownBanLookup` (`lockdown.HasJoinerBanFresh`
  on the live `until_date`) and sets `staffTargetState.LockdownBan`, and `decideStaffBan` then sends the ban even when
  it ends sooner, so the staff ban gets its own end date and the lockdown's lift keeps it (D-05). A failed lookup
  fails that group as an internal error with no write. The undo of such a ban, or of a staff `/unban` that lifted a
  lockdown's ban, asks `staffEndedLockdownBanLookup` (`lockdown.HasEndedJoinerBanFresh`: a joiner row matches the
  recorded end date and none of them is of an active lockdown) and sets `staffPriorState.LockdownBanEnded`: the lockdown
  is over, so the marker ban is never put back (no lift would ever end it); the ban undo unbans with
  `only_if_banned=true` instead and the unban undo is skipped as ended. While the lockdown is still active the marker
  ban is put back for its lift to end (`TestStaffUndoLiftedLockdownBan`); a failed read fails the group. A staff mute never shortens a restriction either: a member
  restricted (not muted) until a later date than the mute's, or for good while the mute is timed, is skipped "already
  restricted for longer" (`staffReasonSkipRestrictedLonger`), because `restrictChatMember` would replace that
  restriction (`TestStaffActionMuteNeverShortensRestriction`). A timed staff ban (`/tban`, `/ban <duration>`) on a
  target restricted (muted or not, member or not) until later than the ban's end, or for good, is still sent, because
  the ban is what staff asked for, but its verdict is `staffReasonBannedRestrictionLost` (outcome done), and the group's
  summary line says `staff_act_banned_restriction_lost`: the ban replaces the restriction and it will not come back when
  the ban ends (owner decision S3-ban, `TestStaffActionTimedBanOverLongerRestriction`). Nothing re-applies it; staff
  who want it back restrict the member again after the ban, or ban for good. Undo decisions live in `decideStaffUndo` alone, beside `decideStaffAction`, and `executeStaffUndoCall` switches only
  on its verdict. Its one exception to the never-lift rule, a restrict or ban sent to a kicked or left target, is
  allowed only when the live state equals what the staff action left behind. For an unmute that means the member is in
  the group, gone, or restricted for good with exactly the set a staff unmute gives there now (a paced `getChat` plus
  `resolveUnmutePermissions`, `staffUnmutePermsLookup`, read only for that case; a failed read fails the group closed), so a
  later admin's timed or narrower restriction is never replaced (STF-04). An undo touches only groups where the
  action was applied, rechecks each one live for the presser (creator, or administrator with `can_restrict_members`,
  through `staffGroupPrechecks` with the presser as actor), and its result is a new summary replying to the original.
- The Undo button exists only on the final summary of a finished, finalized record, for ban, mute, unban and unmute
  with at least one applied group (`/tban` and `/tmute` are recorded as ban and mute). When the final edit falls back to
  a new message the button goes on it and `summary_msg_id` follows. The original summary is edited ("Undone by") and
  replied to only when the record's `summary_chat_id` is the chat the press came from: message IDs belong to their
  chat, so after a Staff Group migration the card is posted without a reply and nothing old is edited. That edit is
  made at the end of the undo run, after the undo's own summary is delivered and on its own budget, not at Confirm.
  The original reads "Undone by" only when at least one group was undone and "changed nothing" when writes were tried
  and none succeeded, and loses its Undo button in both cases; it is left alone with its Undo button when the claim
  was given back, and the undo's own summary then says no group was changed and the action can still be undone.
- Staff targets are the first argument and never guessed: a numeric ID, a `text_mention` entity starting exactly at that
  UTF-16 offset, or an `@username` (4-32 of `A-Za-z0-9_`). A username resolves through `user.FindUsersByUsername` (users
  table only, case-insensitive, up to 10 rows, newest activity first) behind the `staffUserLookup` seam: no row is
  "never seen", more than one is refused with each name, ID and last-seen date, and a database error is "could not
  check". Never call `extraction.GetUserId` or the extract-user helpers for staff targets: they match a username
  case-insensitively and refuse one two accounts hold (`user.GetUserIdByUserName` goes through `FindUsersByUsername`),
  but they still fall back to the channels table and live `getChat`. A reply is never a target (a bare reply gets a hint; a reply plus
  an explicit target uses the explicit one). `/sban`, `/dban`, `/skick`, `/dkick`, `/smute` and `/dmute` are
  intercepted in a Staff Group only to be refused with a hint (`staffCommandSpec.Refused`), after the anonymous check.
- Per-group targets and delete ranges are never read from the raw `reply_to_message`, only through
  `extraction.ReplyTarget`: in a forum supergroup Telegram sets `reply_to_message` to the topic's `forum_topic_created`
  service message on every topic message that is not an explicit reply, so `ReplyTarget` answers nil for that message
  and for a topic message's own thread root (`IsTopicMessage` with `MessageThreadId` equal to the reply's ID; outside a
  forum replying to a thread's root is a real reply). `ExtractUserAndText`, `IdFromReply`, `extractFromReply`, `/dkick`,
  `/dban`, `/dmute`, `/dwarn`, `/report`, the `@admin` watcher, `/reports block|unblock`, `/pin`, `/unpin`, `/permapin`, `/pinned`, `/tr`, `/purge`, `/del`, `/purgefrom`, `/purgeto` and `/id` use it. In `ExtractUserAndText` an explicit
  target (a `text_mention` at the argument, an `@username` or a numeric ID) always beats the reply: the reply is the
  fallback only when the first argument named nobody, and `/id` shows a reply's details only when the resolved user is
  the reply's sender. `/dban`, `/dmute` and `/dwarn` delete the replied message, so an explicit target that did not send
  it is refused with `common_reply_target_mismatch` (`replyTargetMismatch`) and nothing is deleted or punished.
- A staff action card has one writer once its run starts: the run's coordinator goroutine, which edits at most every
  2.5 s (`staffActionEditEvery`), only when a result changed, and never before a progress edit's 429 `retry_after` has
  passed. The summary never drops a group: over 3800 UTF-16 units (counted on the escaped HTML) only done lines
  collapse into a count, skipped and failed lines are always listed, and overflow goes to continuation messages in the
  Staff Group. The final edit waits out that hold and is retried after `retry_after`, and a card that cannot be edited
  gets the summary as a new message. The final edit, the fallback and each continuation message each get their own
  budget (`staffActionDeliverPartTimeout`, 3 x (60 s cap + 10 s edit timeout)), so one long wait never starves the
  next message.
- Staff durations: `/ban` and `/mute` take an optional `<digits><m|h|d|w>` token right after the target, `/tban` and
  `/tmute` require it, and the grammar is `extraction.ParseDurationToken`, shared with the per-group commands. Longer
  than 366 days means permanent on the card and in the call, never a clamped value. The card stores the duration, not
  an end date: `until_date` is computed once at Confirm and that one value goes to every group. Telegram treats an
  `until_date` less than 30 s away as permanent, so right before every ban or restrict write, inside the paced closure
  of `executeStaffCall` (so a retry after a 429 wait is checked again), an end date under `staffUntilMinLead` (35 s)
  away or past is not sent (`staffUntilTooClose`, `errStaffTimeRanOut`): that group fails with `fail_time_ran_out`
  (`staff_act_fail_time_ran_out`) and nobody is restricted for good. The one `until_date` for every group is unchanged.
  The undo path has the same guard: a re-ban goes through `executeStaffCall`, and a restore of a recorded restriction
  checks `staffUntilTooClose` inside its own paced unit in `executeStaffUndoCall` (`TestStaffUndoRestoreTimeRanOut`);
  `decideStaffUndo` already skips an end date within `staffUndoMinRemaining` (120 s), so the guard only catches a
  pacer wait or 429 retry that ran it down.
- Greeting media types (Phase 12): `db.ANIMATION` (9) is a GIF saved by `/setwelcome`, `/setgoodbye` or the message
  editor's media part, stored with the animation's file ID and sent with `sendAnimation`. Only the greeting extraction
  returns it: `extractGreetingMedia` (animation first, then `extractMediaFromReply`) sits behind `ExtractWelcome` and
  `ExtractMedia`, while notes, filters and pins keep `extractMediaFromReply` and store a GIF as a document
  (`TestExtractNoteAndFilterGifStaysDocument`, `pins.go` untouched). A GIF stored before this phase stays a document, is
  not converted, sends `sendDocument` as before and reads File or GIF on the page. `media.Content.CaptionAbove` becomes
  `show_caption_above_media` only in `sendPhoto`, `sendVideo` and `sendAnimation` (now one `sendCaptioned`; no other
  sender reads it) and a false flag adds no parameter, so every request of a message saved before is unchanged.
  `media.CaptionAboveEligible` (photo, video, animation) is the one predicate of "Media under text works for this
  media". `media.SendGreetingMessage` ANDs the flag with it, and `media.SendGreeting` is its flag-off wrapper. `GreetingMessage.ReplyMsgID`
  is set only by `displayGreeting` (the greeting `/welcome` and `/goodbye` show replies to the command); a join, a leave
  and a preview send it zero, a plain message. Rolling
  deploy caveat (accepted, like the others here): a replica on the previous code sends a type 9 welcome as its text
  only (`Unknown message type 9, falling back to text`) until it is replaced.
- One setting, one code path (the settings menu): every setting the menu changes has one apply function beside its
  command (`applyCaptchaTimeout` in `captcha.go` first), which holds the validation, the refusals, the repository write
  and its `cache.DeleteCache`, and returns a typed result (`captchaApplyResult`: outcome, the locale key the command
  replies with, the stored row read back, the repository error). The command maps the result to its unchanged reply and
  the menu to a notice or a redraw, so a new setting adds one apply function and never a second write path. A boolean control presses through the one generic helper `settingsToggleSet` (`settings_toggle.go`: read the page before, call the control's apply step with the absolute target, redraw from the read-back, or from the stored state with the warn notice of a refusal or a failed save), which knows no page. Pages read
  through the getter their command reads, and a read error is the cannot-open edit, so a getter that hides read errors is
  never used by a page (`settingsCaptchaRead` is the seam). The menu keeps no state: no Redis key, no migration, no model,
  no shutdown drain, so a press works on any replica with Redis down. Accepted skew: the `captcha_settings` and
  `antiflood` keys are not in `skipLocal`, so another replica can show an old value for up to `CACHE_LOCAL_TTL`, exactly
  as the commands can; the replica that took the press is consistent. A group menu's text is readable by every member of
  the group, and a menu or choice message stays until used or closed (no auto-close timer). The "Only {name} can use this
  menu." line carries an escaped name, not a mention, so it pings nobody. The message editor follows the same rule: the
  switches, Remove and every typed part call the greetings and rules apply functions that sit beside the commands, so
  the menu, the typed reply and `/setwelcome`, `/resetwelcome`, `/setrules` and the rest write one way. The join, the
  leave, `/welcome`, `/rules` and the previews all build their message through `renderGreeting` and `buildRulesMessage`
  (which builds its text with `buildRulesText`), never a second builder, and a preview never writes and never sends to
  the group.
  Phase 18 added nine apply functions in all, `applyWarnLimit`, `applyWarnMode`, `applyReportsEnabled`, `applyAutoApprove`,
  `applyAISpamEnabled`, `applyGroupLanguage`, `applyLogCategory`, `applyAnonAdmin` and `applyLock`, and six new
  error-returning readers that create no row (`warns.LoadWarnSettingsContext`, `reports.LoadChatStatusContext`,
  `aispam.LoadEnabledContext`, `lang.LoadGroupLanguageContext`, `logchannels.LoadContext` and `admin.LoadAnonAdminContext`;
  the Switches page's auto-approve and the Locks page read through `greetings.LoadSettingsContext` and
  `locks.GetChatLocksCachedContext`, which already existed in that shape). Every command keeps its own gates, order and
  replies and maps the typed result to them, and each command's golden `TestLegacy*Requests` was recorded before its
  extraction and is never re-recorded or weakened. None of the cache keys these settings use is in `skipLocal`, so after a
  write another replica can serve the old value for up to `CACHE_LOCAL_TTL`, exactly as it can after the command:
  `warn_settings`, `ai_spam_settings`, `greetings` (the commands' cached reads; the page's own read of it is a plain query),
  `chat_lang`, `chat_settings`, `chat`, `log_channel` and `locks_map` (cached for an hour and dropped on every write). Reports
  and the `admin` row are not cached, so there is nothing to lag. The replica that took the press is always consistent.
  The warn settings (Phase 18) follow the same rule: `applyWarnLimit` (the limit, 1..100) and `applyWarnMode` (the action
  at the limit) in `warns.go` hold the validation, the repository write (through the `warnSettingsWrites` seam) and its
  `warn_settings:<chat>` cache drop, and return a `warnSettingsResult` (outcome, the command's reply key, the row read
  back, the error) that `/setwarnlimit` and `/setwarnmode` map to their unchanged replies (`TestLegacyWarnSettingsRequests`
  holds every byte). The page reads through `warns.LoadWarnSettingsContext`, which shares the commands' cache key and TTL,
  returns its error, never inserts a row and caches no default for a chat with no row, so the command loader's next read
  still finds its miss and creates the row as before. `warn_settings` is not in `skipLocal`: another replica can show an
  old value for up to `CACHE_LOCAL_TTL`, exactly as the commands can. `applyWarnMode(ctx, chat, mode, secs)` accepts ban,
  kick and mute (`warnSettingsModes`, stored with seconds 0, which clears a duration) and, since Phase 26 (TUNE-01), `tmute`
  and `tban` (`warnTimedModes`) with seconds in 60 to 31622400, stored together through `warnSettingsWrites.Mode` (default
  `warns.SetWarnModeContext`); a timed mode with seconds 0 is `warnSettingsUnknownMode` (the pinned `warns_mode_unknown`) and
  one outside the bounds `warnSettingsBadDuration` (`warns_mode_bad_duration`), neither writing anything. `/setwarnmode`
  reads its arguments through `warnModeArgs`: a timed word followed by a word parses it with `parsePunishDuration` (an invalid
  one is -1, the bad-duration reply), a timed word alone keeps the pinned unknown reply (`TestLegacyTimedPunishmentRequests`
  `warnmode_tmute_alone`), and a plain word ignores what follows (`/setwarnmode ban 1d` stores ban). A timed success replies
  `warns_mode_updated_tmute` or `_tban` with `{duration}` the duration in the group's language (`punishDurationLabel`), and
  `/warnings` shows an effective timed mode as `tmute 2h` (`warnModeShown`, `punishDurationShort`) and anything else as
  stored. The table's CHECK also allows the empty string, which applies nothing at the limit and is never written.
  The reports switch (Phase 18) is `applyReportsEnabled` in `reports.go`: it wraps only the group branch of `/reports on|off`
  (`reportsWrites.ChatStatus`, default `reports.SetChatReportStatus`, which writes `enabled` and `status` together; the
  `/report` path reads `status`) and returns a `reportsApplyResult` (outcome, the command's reply key, the status read
  back, the error). In a private chat with no stored connection (`reportsPersonalMode`) `/reports on|off` and the bare
  status write and show the user's own preference through `reports.SetUserReportSettings`, need no connection and run no
  admin check (a personal preference grants nothing over any group); that branch stays in the command. In a private
  chat with a connection the same words set and show the connected group's switch through `applyReportsEnabled`, after
  `IsUserConnected(true, true)` and the admin and bot-admin checks on the connected chat (passed explicitly: with a nil
  chat they would judge the private chat), so a connected non-admin changes nothing (`TestReportsPrivateConnection`,
  quick task 261116-wh2). `block`, `unblock` and `showblocklist` still answer the group-only text in any private chat.
  `report_chat_settings` has no cache, so there is no key to drop and nothing is skewed across
  replicas. The page reads through `reports.LoadChatStatusContext`, one plain `SELECT` that creates no `chats` or report
  row, returns its error and reads a chat with no row as on (the model default); the command's own status text still
  reads `GetChatReportSettings`, which creates the row as before (`TestLegacyReportsRequests` and
  `TestLegacyReportsPrivateRequests` hold every byte).
  The auto-approve switch (Phase 18) is `applyAutoApprove` in `greetings.go`, written through the `greetingWrites.AutoApprove`
  seam (default `greetings.SetShouldAutoApprove`) and `finishGreetingApply`, exactly as `applyCleanWelcome` is built; the
  command's toggle (`autoApproveToggleConfig.setPref`) calls it. The first write on a chat with no greetings row creates the
  whole greetings row with its defaults (`upsertGreetingSettings`: welcome on, goodbye on), as `/autoapprove on` always did,
  and `TestLegacyAutoApproveRequests` pins that whole row. The page reads through `greetings.LoadSettingsContext`.
  The AI spam switch (Phase 18) is `applyAISpamEnabled` in `aispam.go` (`aispamWrites.SetEnabled`, default
  `aispam.SetAISpamEnabled`), returning an `aispamApplyResult` (outcome `aispamApplied`, `aispamNoKey`,
  `aispamGloballyDisabled` or `aispamSaveFailed`, the command's reply key, the switch read back, the error). Turning it On
  is refused before any write exactly as `/aispam on` refuses; Off is never refused; a failed write is logged once there and
  returned, and `/aispam` replies and then returns the error as before (`TestLegacyAISpamRequests` pins every byte).
  Availability is `aispamConfigured()`, built on `aispamRefusalKey()`: the TypeSafe value set and `ENABLE_AISPAM` on, in
  that order, read from `config.AppConfig` with no network call. It is not the Anthropic key, which belongs to the
  member-requirement AI rule (`memberReqAIConfigured`), so the two are separate facts and neither page line names a cause.
  The page reads through `aispam.LoadEnabledContext`, the command's own cached getter and `ai_spam_settings:<chat>` key
  with its error returned and no row created (a chat with no row is off); `/aispam` itself still reads
  `aispam.IsAISpamEnabled`, which hides a read error as off. `ai_spam_settings` is not in `skipLocal`: another replica can
  show an old value for up to `CACHE_LOCAL_TTL`, exactly as the command can.
  The group language (Phase 18) is `applyGroupLanguage` in `language.go`, written through the `languageWrites` seam (default
  `lang.ChangeGroupLanguage`) and returning a `langApplyResult` (outcome `langApplied` (the zero value), `langUnsupported` or
  `langSaveFailed`, the reply key with its `s` parameter, the error). The write lives in the group branch of the
  `change_language` callback (the buttons of `/lang`), not in `/lang` itself, which only shows the keyboard; the callback keeps
  its order (the code check against `groupLanguageCodes`, then the admin check, then the apply function) and its answers, and
  its private branch writes the user's own language through `lang.ChangeUserLanguage` and is never reached from the apply
  function (`TestLegacyLanguageRequests` pins every byte of both branches and of `/lang`'s display, except the translation-platform
  keyboard row, removed from its two keyboard entries by owner decision O-02 in quick task 261115-rcd, and
  `TestLanguageCallbackWritesThroughApplyGroupLanguage`, `language_callback_wiring_test.go`, proves what a golden cannot see:
  a real press of the button reaches the write through the `languageWrites` seam that `applyGroupLanguage` owns, so the page and
  the buttons can never accept or refuse different things). A code outside the eight
  (`uk en es fr hi ru pt id`) is refused before any write; `lang.ChangeGroupLanguage` drops `chat_lang`, `chat_settings` and
  `chat` after a write, and writes even the code its cached chat row already shows, because that row can be stale on another
replica (DB-01; `ChangeUserLanguage` likewise). The page reads
  through `lang.LoadGroupLanguageContext`, the `chat_lang` key and loader the bot's own group updates read, with its error
  returned and no row created (a missing row or an empty value reads `uk`). None of the three keys is in `skipLocal`: another
  replica can answer in the old language for up to `CACHE_LOCAL_TTL`, exactly as after `/lang`.
  The log categories (Phase 18) are written by `applyLogCategory` in `logchannels.go`, through the `logCategoryWrites` seam
  (default `logchannels.SetCategory`, which drops `log_channel:<chat>` after a write), and it handles exactly one category:
  a name `logchannels.IsValidCategory` refuses (it lower-cases and trims, so `Settings` is valid and `bogus` is not) is
  `logUnknownCategory` with no write, a chat with no linked channel `logNotSet`, any other write error `logSaveFailed`,
  otherwise `logApplied` (the zero value) with the row read back through the reader, and it sends nothing. `/log` and
  `/nolog` (`setLogCategories`) keep their own loop, their group, admin and not-linked checks, their `#SETTINGS` audit post
  to the log channel and their quirk, and call it once per category: a failed save is logged and the loop goes on, so when
  every save fails the reply is `logs_enabled` (or `logs_disabled`) with an empty list and the audit post carries the same
  empty list (`TestLegacyLogCategoryRequests` pins every request and stored row, never to be re-recorded; only its `several_off`
  case changed on purpose when the two dead categories were dropped, audit 261116 Q1 item 3: `other` is now an unknown name, so
  only `admin, user` apply and are audited, and its six-character flags read the stored columns straight from the row). The
  accepted categories are `settings`, `admin`, `user` and `reports` (`logchannels.AllCategories`); the columns
  `cat_automated` and `cat_other` and their JSON keys stay in the table and the model for old rows and backup exports (an old
  export carrying all six flags still imports, `TestImportLogChannelsOldExportKeepsAllSixFlags`), and nothing writes or reads
  them: nothing ever posted to those two categories. The audit post is
  the commands' (a page posts the same entry itself after a change). The page reads through `logchannels.LoadContext`, the
  `log_channel:<chat>` key and loader `GetContext` uses (they share one function), which returns `(nil, nil)` for a chat with
  no linked channel, returns a failed read as an error, creates nothing and caches nothing for a miss. `log_channel` is not in
  `skipLocal`: another replica can show an old category state for up to `CACHE_LOCAL_TTL`, exactly as the commands can.
  Anonymous-admin mode (Phase 18) is written by `applyAnonAdmin(ctx, chatID, current, want)` in `admin.go`, through the
  `anonAdminWrites` seam (default `admin.SetAnonAdminMode`): a `want` equal to the `current` the caller read is
  `anonAdminAlready` with no write (a Go `false` is still written when it differs: the write is column-targeted), a failed
  write is `anonAdminSaveFailed` (logged once there), otherwise `anonAdminApplied` (the zero value) with the stored mode read
  back through `admin.LoadAnonAdminContext`, and the result carries the locale key `/anonadmin` replies with. It judges no
  person's rights. `/anonadmin` (`anonAdmin`) keeps its own read through `admin.GetAdminSettings`, which creates the `admin`
  row even for a non-owner it then refuses (Pitfall 3: the row exists after a refused `/anonadmin on`), its live owner check
  and its replies, and maps its two write branches onto the function (`TestLegacyAnonAdminRequests` pins every request and
  stored row, never to be re-recorded; its seven on and off cases changed once on purpose when the `_enabled_now` and
  `_disabled_now` texts, which described the mode backwards in all 8 languages, were corrected, owner decision T4 of the
  2026-11-17 review: mode on lets anonymous admins act with no proof, mode off makes them press the button). The `admin` table is not cached, so no write drops a key and no replica can lag. The
  reader `admin.LoadAnonAdminContext` is one plain `SELECT`, returns its error, creates no row and reads a missing row as off.
  Locks (Phase 18) are written by `applyLock(ctx, chatID, kind, on)` in `locks.go`, through the `lockWrites` seam (default
  `locks.UpdateLock`, one upsert that drops `locks_map:<chat>`). It handles exactly one kind: a name outside `/locktypes`
  (`getLockMapAsArray`, the union of `lockMap` and `restrMap`, case-sensitive) is `lockUnknownType` with no write, a failed
  write `lockSaveFailed`, otherwise `lockApplied` (the zero value) with the chat's map read back through
  `locks.GetChatLocksCachedContext` (nil when only the read-back failed: the write still landed). A lock is a row the watchers
  read at the next message, so a lock write makes no Telegram call and judges no person's rights. `/lock` and `/unlock` keep
  their gates, their all-or-nothing pre-validation (an unknown name refuses the whole call before any write) and their
  replies, and write the validated names in order through `applyLockList`, which calls `applyLock` once per name and collects
  the ones that did not land into the failure list (a failed save is logged and the loop goes on, so the earlier names stay
  stored; `TestLegacyLockRequests` pins every request and stored row of both commands, `/locks` and `/locktypes`, never to be
  re-recorded). The page reads `locks.GetChatLocksCachedContext`, which already returns its error. `locks_map` is cached for
  one hour and is not in `skipLocal`: another replica can lag until the key is dropped or expires, exactly as after the
  commands.
  `settingsLockRows` (`settings_locks.go`) is the one table of the 22 locks the Locks page is drawn from: the two-letter
  control code a button carries (never the lock's name, never the pager's `kg` or a core action code), the kind, the name key
  and the page (12 on page 1, 10 on page 2). `TestSettingsLocksTableMatchesCommand` holds it equal to `/locktypes` in both
  directions (a lock added to `lockMap` or `restrMap` needs a row, and the reverse) and `TestSettingsLocksKeysExist`
  holds every name key, the Locks words, the six Phase 18 page titles and the four log category names in all 8 languages,
  because `make check-translations` cannot see table fields. The page that draws the table is the Locks page (see the settings
  Callbacks bullets).
  The blacklist (Phase 19) is written by four apply functions in `blacklists.go`, through the `blacklistWrites` seam (defaults
  `blacklists.AddBlacklistTimedContext`, `RemoveBlacklistContext` and `SetBlacklistActionTimedContext`, each dropping
  `blacklist:<chat>`; `Add` and `SetAction` take the seconds since plan 26-05):
  `applyBlacklistAdd` (the typed words sorted into added, already listed, too long and failed; a new word is stored lower-cased
  with the shared action and seconds, below), `applyBlacklistRemove` (only words that are in the caller's read of the chat's words),
  `applyBlacklistRemoveByID` (the menu's delete by row ID, chat-scoped) and `applyBlacklistAction(ctx, chat, action, secs)` (a value
  of `blacklistActionValues`, `mute kick warn ban none`, stores seconds 0; a timed action of `blacklistTimedActions`, `tban tmute`,
  needs a duration of 1m to 366d and stores both columns in one update, while one with seconds 0 is `blacklistActionUnknown`, the
  pinned reply, and one out of bounds `blacklistActionBadDuration`, both writing nothing; the rows the update matched are returned).
  `/blacklistaction tmute 2h` (exactly two words whose first is `tmute` or `tban`, read by `blacklistActionArgs`, the second through
  `parsePunishDuration`) sets the timed action and answers the changed-mode text with the short form (`tmute 2h`,
  `blacklistShownAction`); a second word that is not a duration of 1m to 366d answers `blacklists_set_bl_action_bad_duration`;
  `tmute` or `tban` alone and any other two words keep the pinned `choose_correct_option`, and `/blacklistaction` alone shows the
  first word's action in the short form when it is an effective timed action (`TestBlacklistActionTimedCommand`).
  `blacklistActionValues` is unchanged, so `TestForwardBlockVocabulary` holds (D-07). `/addblacklist` and its three
  aliases, `/rmblacklist` and its aliases and `/blacklistaction` keep their gates and every reply byte and map the typed results
  onto them, including `/blacklistaction ban` on a chat with no words, which writes nothing and still answers its success text
  (research C-02, pinned, not fixed). `TestLegacyBlacklistRequests` pins every request and stored row of the four commands and is
  never re-recorded. `blacklist:<chat>` is not in `skipLocal`: another replica can serve the old list for up to `CACHE_LOCAL_TTL`,
  exactly as after the commands. The apply functions log the chat ID and the error only, never a word.
  A word of exactly one code point outside Unicode category So, or a blank one, is refused by `/addblacklist` and by the page
  alike (`keywordTooBroad` in `list_validation.go`, the separate reply `blacklists_blacklist_word_too_broad`, never stored): the
  matcher compares lower-cased literal substrings, so one common character would delete almost every message. This is the
  provisional owner confirmation A19-2 of `19-SPIKE.md`; declining it is a revert of its commit.
  A new word takes the action every word of the chat already shares (one of `mute kick warn ban none`), else warn, so a
  word added after `/blacklistaction ban` no longer acts with Warn (`blacklistSharedAction`, the command and the page alike):
  the provisional owner confirmation A19-3 of `19-SPIKE.md`; declining it is a revert of its commit. Since plan 26-05 the shared
  value is the action and the seconds: every word with the same plain action and seconds 0, or the same effective timed action
  and the same seconds, gives a new word both, and mixed actions or seconds, or a timed action stored with no duration, give warn
  and 0 (D-21).
  The filters (Phase 19) are written by `applyFilterAdd`, `applyFilterRemove` and `checkFilterKeyword` in `filters.go`, through the
  `filterWrites` seam (defaults `filters.AddFilterContext`, `RemoveFilterContext`, `CountFiltersContext` and `FilterExistsContext`;
  `AddFilter`, `RemoveFilter`, `CountFilters` and `DoesFilterExists` stay as wrappers with their old hiding behaviour, and
  `AddFilterContext` reports whether a row was inserted). `/filter` and `/stop` (and their aliases) keep their own gates, cap
  pre-check, argument checks, extraction, overwrite card and replies, and map the typed result: an existing keyword is the overwrite
  card (`offerFilterOverwrite`), a lost insert race (`filterRaced`) is replied as a success exactly as before, and the success splice
  of the keyword stays unescaped. `UpdateFilter` (the overwrite callback), `RemoveAllFilters` (`/stopall`) and the backup import are
  other writes and are not on the apply functions. `filter_list` and `filters_optimized` are not in `skipLocal`: another replica can
  serve the old list for up to `CACHE_LOCAL_TTL`, exactly as after the commands. `TestLegacyFilterRequests` pins every request and
  stored row of the three commands and is never re-recorded. `/filter` refuses a keyword of exactly one code point outside
  Unicode category So (and a blank one) with the reply `filters_keyword_too_broad` and stores nothing (`keywordTooBroad` in
  `checkFilterKeyword`, shared with the Filters page): the provisional owner confirmation A19-2 of `19-SPIKE.md`, in its own
  commit, so declining it is a revert of that commit. A failed existing-keyword or filter-count read inside `checkFilterKeyword` is
  `filterSaveFailed`: `/filter` answers `common_settings_save_failed` and stores nothing, where before it hid the error (read as
  not found and 0) and added the filter. This is the provisional owner confirmation of `19-SPIKE.md` that follows AGENTS "never
  discard a DB error on a state-changing path", also in its own commit and reverted alone to restore the old behaviour; the
  command's own cap pre-check (`CountFilters`, `filters_limit_exceeded` before the argument checks) keeps its old hiding read.
  The Filters page (plans 19-06 and 19-07) reads through `filters.ListFilterEntriesFresh`, `GetFilterEntryFresh`, `CountFiltersContext`
  and `FilterExistsContext` (fresh, chat-scoped, error-returning, creating nothing and filling neither `filter_list` nor
  `filters_optimized`) and deletes one filter through `applyFilterRemoveByID` (`filters.RemoveFilterByID`: one `DELETE ... WHERE id = ?
  AND chat_id = ? RETURNING`, both caches dropped only when a row went, so an ID of another chat deletes nothing).
  The notes (Phase 19) are written by `applyNoteAdd` and `applyNoteRemove` (with `checkNoteName`) in `notes.go`, through the
  `noteWrites` seam (defaults `notes.AddNoteContext`, `RemoveNoteContext` and `NoteExistsContext`; `AddNote`, `RemoveNote` and
  `DoesNoteExists` stay as wrappers with their old hiding behaviour, and `AddNoteContext` reports whether a row was inserted).
  `/save` and `/addnote`, `/clear` and `/rmnote` keep their own gates, argument checks, extraction, private-flag conflict, overwrite
  card (`offerNoteOverwrite`) and replies and map the typed result: an existing name is the overwrite card, a lost insert race
  (`noteRaced`) is replied as a success exactly as before, the success text splices the name three times unescaped (a kept quirk),
  and `/clear` keeps its cached `GetNotesListContext` existence check, its `ExtractQuotes` and its `notes_removed_success` even when
  nothing matched the quoted form. `UpdateNote` (the overwrite callback), `RemoveAllNotes` (`/clearall`) and the backup import are
  other writes and are not on the apply functions. `notes_list` is not in `skipLocal`: another replica can serve the old list for up
  to `CACHE_LOCAL_TTL`, exactly as after the commands, and every write drops it on this replica. The apply functions log the chat ID
  and the error only, never a note name. `TestLegacyNoteRequests` pins every request and stored row of the three commands and is
  never re-recorded.
  The `/save` and `/filter` overwrite cards share one authority step, `overwritePressTarget` (`overwrite.go`), which both callbacks
  run right after parsing the data and before any token is consumed: in a group the target is the card's chat, the presser must be
  an administrator there and a card naming another chat is cancelled (unchanged); in a private chat (a card made through a PM
  connection) the card is read without consuming it, and the press is refused (the expired or cancelled text, nothing consumed, so
  the holder can still press) unless the presser is the card's creator (`UserID` non-zero and equal), the card names a group and
  the presser is a live administrator of that group (`IsUserAdmin` on the card's `ChatID`, the `chat_status_user_admin_button_error`
  alert otherwise). The target chat comes only from the card, never from callback data (`TestOverwriteCardThroughPrivateConnection`).
  `/save` refuses a note name that contains white space, starts with `#` or is over 100 code points with the reply
  `notes_name_invalid` and stores nothing (`noteNameInvalid` in `list_validation.go`, run by `checkNoteName` after the blank check
  and before the existence read, outcome `noteNameBadShape`): `#name` and `/get` take the first space-separated token, so such a
  name could never be fetched. This is the provisional owner confirmation A19-4 of `19-SPIKE.md`, in its own commit, so declining
  it is a revert of that commit (the locale key goes with it); `/clear` is not touched and still strips a leading `#`.
  A failed existence read inside `checkNoteName` is `noteSaveFailed`: `/save` answers `notes_save_failed` and stores nothing, where
  before it hid the error (read as not found) and added the note. This is the provisional owner confirmation of `19-SPIKE.md` that
  follows AGENTS "never discard a DB error on a state-changing path", also in its own commit and reverted alone to restore the old
  behaviour. `/clear` keeps its cached list read for its existence check.
  The Notes page (plan 19-09) reads through `notes.ListNoteEntriesFresh`, `GetNoteEntryFresh`, `CountNotesFresh` and `NoteExistsContext`
  (fresh, chat-scoped, error-returning, creating nothing and filling no `notes_list` entry, with the same shapes as the filters'
  readers) and deletes one note through `applyNoteRemoveByID` (`notes.RemoveNoteByID`: one `DELETE ... WHERE id = ? AND chat_id = ?
  RETURNING`, `notes_list` dropped only when a row went, so an ID of another chat deletes nothing). `notes.GetNotes` and
  `getNotesSettings` create a `notes_settings` row on read and are never called by a page.
  Phase 19 in all: ten apply functions with a write seam (`applyBlacklistAdd`, `applyBlacklistRemove`, `applyBlacklistRemoveByID`,
  `applyBlacklistAction`, `applyFilterAdd`, `applyFilterRemove`, `applyFilterRemoveByID`, `applyNoteAdd`, `applyNoteRemove`,
  `applyNoteRemoveByID`), each behind a golden committed before the extraction, and the four caches `blacklist`, `filter_list`,
  `filters_optimized` and `notes_list` all outside `skipLocal`. The command behaviour the phase changed on purpose is six items, each
  in its own commit and recorded with its revert commit in `19-SPIKE.md`: A19-2 for `/addblacklist` and for `/filter` (a one-character
  word or keyword is refused), A19-3 (a new blacklist word takes the shared action), A19-4 (`/save` refuses a name that could never be
  fetched) and the fail-closed lookups of `/filter` (`common_settings_save_failed`) and `/save` (`notes_save_failed`). Every other
  request and reply byte of the ten commands (the three of each list and the three listings) is pinned unchanged, quirks included.
- Rules message (`rules.go`): `/rules` (in the group and in a private chat connected to it), the private rules message the
  `/start rules_<chat id>` deep link opens and the Rules page's Full preview are built by
  `buildRulesMessage` and sent by `sendRulesMessage`. The builder has two forms, the group form (`rulesFormGroup`: heading
  `rules_for_chat_header`, no-rules line `rules_no_rules_set`) and the private form (`rulesFormPrivate`: `rules_for_chat`,
  `rules_not_set`); a row with media or buttons but no text gets the heading alone as its text or caption. Rules are set
  when `RulesSettings.HasContent` holds (a text, a media or a button), which is also what gates a welcome's `{rules}`
  button, so a media-only rules row keeps that button; only a row with none of the three answers the no-rules line.
  `sendRulesMessage`'s text-only branch is each caller's old `SendMessage` call (the options are passed in, so an old row's
  request is byte-identical: previews on and the empty reply markup for `/rules`, `formatting.Shtml()` for the deep link;
  the `rules_legacy_request_test.go` goldens prove it and are never re-recorded) with the rules keyboard added only when
  the rules have buttons, and it is never routed through `media.SendGreeting`, which turns link previews off and drops the
  reply target. Its media branch is one `media.Send`: the media with the text as its caption and the buttons under it,
  and `show_caption_above_media` only when Media under text is on and `CaptionAboveEligible` accepts the kind (a photo, a
  video or an animation; a stored on with any other kind is ignored). With private rules on, the click-to-read message in
  the group is unchanged and carries no media and no buttons; they are in the private message. When Telegram definitely
  refuses the media send (a 4xx other than 429, by `isTelegramClientError`: a caption over 1024 that `/setrules` or a
  backup import let in, another bot's file ID), `/rules` and the private rules message retry once as the text and the
  buttons alone. This retry is a deliberate exception to the one-message rule (Phase 12 D-03): it drops the owner's media
  and sends the text and the buttons alone, so a rules media can disappear from `/rules` and the private rules message.
  Every such retry
  is logged at Warn with the chat ID only (`[Rules] the rules media of chat <id> was refused`; the chat is the one the
  message was sent to, so the member's private chat for the deep link), never the text, a caption, a button, a link or
  a file ID. A 429, a 5xx and a transport error are not retried. Full preview never falls back (it passes `degrade`
  false), so the owner sees the refusal as `settings_edit_preview_failed` and can fix the stored message.
- A menu opened in the group never shows the Staff Group's title or chat ID (D-21): not in any text, button label, notice,
  alert or callback data, in any of the 8 languages, on any page, picker, card or refusal. Nor does a private menu, except
  to the live creator of the group being configured (D-32): a private menu is shown to every live admin of the group, who
  need not be staff, so only the person who can link the group (the press's own live `getChatMember` record has status
  creator, `settingsView.Creator`, no extra Telegram call) sees `settings_staff_linked_to`; any other admin gets the same
  masked line (`settings_staff_linked_hidden`) as a group menu, and the page does not even read the Staff Group row for
  them. The Deletion page is not drawn in a Staff Group at all (`Hidden`, D-18) and its screens never name one. A Staff Group's own page (the read-only panel inside a Staff Group) may show its linked groups to the people of
  that Staff Group. `settingsStaffViewFor` is the one place that decides: it copies the title and chat ID into
  `settingsStaffView` only for the creator's private menu or a Staff Group's own page and clears the row's link either
  way, so every other renderer never receives them; the picker's labels in a group menu are positions
  (`settings_btn_staff_pick_n`) and its buttons carry the row ID (a private picker lists only the presser's own Staff
  Groups, by title). Filtering text after the fact is never the fix.
  `staff_link_done` and `staff_notice_unlinked_by` go to the Staff Group only, as the commands post them, and nothing about
  a link is posted into the linked group. Link and Unlink run `listVerifiedOwnStaffGroups`, `linkToStaffGroup`,
  `announceStaffLink`, `checkUnlinkAuthority` and `runUnlinkGroup`, so the menu and `/linkstaff` and `/unlinkstaff` cannot
  diverge, and a refusal is the command's own text through `staffLinkRefusalText` or `staffUnlinkRefusalText` as a notice, except that
  a presser who owns no Staff Group gets `settings_staff_no_group` (`settingsStaffLinkRefusalText`), because the command's
  text ends "send this command again", which is wrong in a button flow (D-34).
  The page reads the database first (a failed read is the cannot-open alert and edit), then answers the press empty, then
  makes its live health checks (`buildStaffPanelRows`, at most 2N+1 Telegram calls, `staffPanelBuildTimeout`), and a link
  the owner check removed draws as "Not linked" with no notice. Inside a Staff Group the page is the `/staff` panel
  read-only (`renderSettingsStaffPanel`, 8 groups a page, inside 3800 UTF-16 units with the settings header and the
  `settings_staff_readonly` line) with no Link, Unlink, Add group or Recent actions. `TestSettingsStaffPrivacy` renders
  every reachable screen in all 8 languages (the private list empty and populated, the Main status block, the Access page
  and its card included), runs a group menu end to end and runs a private menu of an admin who is not the creator end to
  end.
- The editor pages and their Main lines read through `greetings.LoadSettingsContext` and `rules.LoadRulesSettingsContext`
  (the `settingsEditGreetingsRead` and `settingsEditRulesRead` seams), which create nothing and return their errors, and
  never through `GetGreetingSettings` or `GetChatRulesInfo`, which create rows and hide a failed read: opening Main or a
  page leaves no greetings, rules or chats row behind, and a failed read is the cannot-open edit on the page and the
  unknown mark on Main, never a default. A chat with no greetings row reads as Welcome On, Goodbye On (the database
  default of `goodbye_enabled`, which the first write stores for a chat the bot knows) and Delete last Off, which is what
  the bot then does, and the pages show exactly that (`TestSettingsEditDefaultsMatchRuntime`).
- Message editor (Phase 11), the pieces in one place; each has its own bullet: the pages, Set, Cancel and Remove are
  under Callbacks (`settings|v1`, codes `w g r`, parts `x m b`, controls `e d o u`: `o` Greet once on Welcome, `u` Media under text on all three pages), the wait and its keys under Data
  (`xenobot:settings:input:*`), the typed-reply door at handler group 1 and `/cancel` under Handlers, the check
  (`settingsEditCheck`, pure; the text and the buttons part hold one keyboard limit between them, at most 100 buttons and 8
  in a row, with the `{rules}` button that a stored text adds counted against the stored buttons whichever part is being
  set) and the right of each part under Permissions. A part is written only by the apply function
  of its command, whether the owner pressed a button or typed the message, and a typed reply is judged like a press:
  live `getChatMember`, owner gate, right, live `getChat`, then the check, the claim and the write. Previews
  (`settings_edit_preview.go`) are the actions `wv` `wf` (Welcome), `gv` `gf` (Goodbye) and `rv` `rf` (Rules): `v` previews
  the part named by `t` (only a part that is set, plus a Welcome or Goodbye text, which always has the default), `f` is the
  whole message with no `t`, and both need only the admin check every press makes. A preview is the header line
  (`settings_edit_preview_header`, or `_rules`) and then the content. Full preview of a Welcome or Goodbye is built by
  `renderGreeting` (the join's own builder, filled in with the presser's name and the group's title) and sent by
  `media.SendGreetingMessage` with `CaptionAbove` from the stored Media under text switch (the join's own sender, so a
  photo, video or GIF arrives with its caption above it exactly as the join or the leave sends it); Preview of one part is
  sent by `media.SendGreeting` (the media alone has no caption, so it never carries the placement; the Rules `m` and `b`
  parts use the same two helpers, `settingsEditPreviewMediaAlone` and `settingsEditPreviewButtonsAlone`). Every preview goes
  to the presser's own private chat (`query.From.Id`), never to the group and never through the senders that keep the
  clean-old bookkeeping, so it writes no `last_msg_id`, deletes no message and writes no greeting or rules text, and it
  never calls `SendWelcomeMessage` or `ClaimGreeting`: a preview ignores Greet once (A9), claims no member and leaves no
  `greeted_members` row, so the member's real join is still welcomed (`TestSettingsEditPreviewNeverClaims`). One side effect
  is the join path's own: a Full preview, or a text preview, of a Welcome or Goodbye whose text contains `{rules}` reads the
  rules through the join path's reader (`renderGreeting`, then `rules.GetChatRulesInfo`), which creates an empty rules row
  (and a chats row) for a group that has none, exactly as a real join does; nothing else is written. The Rules Full preview is built
  by `buildRulesMessage` (group form) in the group's language, read by `lang.GetGroupLanguage` with the group's chat ID (the
  cached read `/rules` makes, uk on a miss, no row created), and sent by `sendRulesMessage` without the member-path
  degrade, so it is the message `/rules` sends in the group with private rules off, media, caption placement and
  buttons included; the header line before it stays in the presser's language. With private rules on it still shows the
  group form (members then read the private message in their own language, which no single preview can show, A12). A menu opened in the
  private chat answers the press empty; one opened in the group answers the toast `settings_edit_preview_sent`; a Telegram
  403 (classified by code, `settingsEditIsForbidden`) is the alert `settings_edit_preview_need_start` and any other
  failure `settings_edit_preview_failed`, with Telegram's wording in the log only; a stale Preview of an empty part is
  `settings_edit_nothing_to_preview` and sends nothing. The page reads are uncached and have no side effect (see the bullet
  above), so a page and a typed save never create a row or fill a cache entry the commands would not; a preview does so
  only through the `{rules}` read described above, which is the join path's. No
  editor screen names the Staff Group (D-21, D-32) and every prompt, refusal, saved page and wait-ended reply fits 3800
  UTF-16 units and 64-byte buttons in all 8 languages (`TestSettingsStaffPrivacy`, `TestSettingsEditScreensFitEveryLocale`;
  the door's refusal and the saved notice come from the pure `renderSettingsInputRefusal` and
  `settingsInputSavedNotice`, so a test renders exactly what is sent). Known and accepted: the `/rules` text is escaped
  twice for a rules text with `'`, `&` or `<` and no formatting (a pre-existing behaviour the editor keeps for parity), and
  a first Set on a group with no greetings row also turns the goodbye on (the database default; the page shows it).
  Also known and accepted, like the other rolling-deploy caveats here: during a rolling deploy a typed reply that lands on
  a replica still on the previous code (no group-1 door and no `/cancel`) passes through with no answer, and the wait stays
  until it expires. EDIT-07 limit (D-07, D-08): a GIF stored before Phase 12 is still a document, shows exactly as before and gets no Media under text switch until the owner sets that GIF again, which stores it as an animation and makes the switch appear. A text over the limit that the Telegram client splits into several consecutive messages is handled
  message by message, so whichever part claims the wait first is stored and the other parts are dropped without a reply;
  the owner sees the saved page with its length, and there is no ordering signal for plain texts to do better. A claim
  that is never finished or released (a crash, or a Redis timeout on finish) stays until the wait's 10 minutes end,
  during which the sender's non-command private messages get no reply, the prompt's Cancel answers that it is no longer
  waiting and `/cancel` says there is nothing to cancel; pressing Set again replaces the wait and its claim. Rules shares the Welcome's media and buttons predicates (no list of kinds of its own), holds heading plus text to 1024 UTF-16 units
  while any media is stored (`settings_edit_refuse_text_rules_long` on the text part, `settings_edit_refuse_media_rules_long` on the media part,
  both measured by `settingsEditRulesLongest` over both heading forms and the 8 languages with the group's real title), keeps the old 4096 limit
  and its `settings_edit_refuse_too_long_filled` wording without media (so removing the media keeps a long text up to 3800), and counts no `{rules}`
  token of its stored text as a button, because `/rules` adds none (`TestSettingsRulesCaptionParity` holds the Rules and Welcome boundaries
  together for every media kind).
  Hooked definitions (Phase 21, plan 21-03; first production user the Messages page of plan 21-06, D-25): besides the three built-in
  pages the editor serves messages another page defines, kind `settingsEditEvent`, registered from that page's `init` with
  `registerSettingsEditDef` (it panics on an empty key, a built-in page's key, a duplicate and nil hooks, `Load` or `Draw`) into
  `settingsEditExtraDefs`, which `settingsEditPageByKey` searches after the three pages, so the wait store and the typed-reply door
  find a definition by its key exactly as they find Welcome. A definition carries `settingsEditHooks`: `Load` (required: the stored
  message, creating nothing, a read error returned unchanged; it sets `Kind` and `TextIsDefault` = no text, and `settingsEditState.Silent`
  carries an event's Silent switch), `Draw` (required, pure: the definition's screen, which `settingsEditDraw` uses in place of
  `renderSettingsEditor`), `Remove` and `Write` (nil makes every Remove or typed reply a failed save), `Preview` (nil makes every preview
  a failed one) and `PreviewHeaderKey`. `Fields` are extra callback fields every editor action button of the definition carries (Set,
  Remove, Preview, Full preview and the Cancel of the prompt and of a refusal, never Back, Close or the navigation row;
  `settingsEditFields`), so one set of action codes edits many messages; `ReservedButtons` counts the buttons the bot adds itself (the
  Unban row) against Telegram's 100, and `ReservedText` (Phase 24 plan 24-04, D-29) the UTF-16 units the bot itself appends after a custom
  text (a requirement notice's requirements line and remedies): `settingsEditCheckGreetingText` and `settingsEditMediaCaptionRefusal` hold it
  back from the text and caption limits and `settingsEditPromptMax` subtracts it from the prompt's "Up to" number (the Member requirements
  family's 600, so 3496; the Lockdown family's `lockdownNoteReserve`, 400, so 3696 and 624 with media, Phase 25 plan 25-03, for the technical
  notes and the lift's facts), while every other definition has 0 and behaves exactly as before. `settingsEditResolvedActions(codes, fields, resolve)` builds Set, Remove, Cancel, Preview and Full
  preview of such a page: `resolve` turns a press's fields into the definition it names and is where the page requires its owner field,
  so a group menu's press is refused in step 1; the built-in pages build their actions through it with a resolve that answers the page
  itself. A hooked definition's typed reply runs the editor branch of the typed-reply door (no new door): the same `authorize`, the
  greeting text check, the claim and the definition's `Write`, and the saved page and a refusal come from its hooks
  (`renderSettingsInputRefusalWith`). The Messages page registers two definitions per event (Phase 22): the group message (`h<code>g`, `Fields`
  `{"k"}`) and the private copy (`h<code>p`, `Fields` `{"k", "d": "p"}`), one set of action codes resolved by `k` and `d`.
- The log channel link (`/setlog`, `logchannels.go`) is a two-step proof. Step 1: `/setlog` posted in the channel stores a
  one-hour marker `xenobot:setlog:<channel>:<message>` (outside the `xenobot:cache:` prefix, `storePendingMarker`) and asks for
  the forward; the post needs no sender, because only a channel administrator can post there. Step 2: that post forwarded
  to a group by a live administrator of the group binds the channel as the group's log channel (`bindSetLogForward`: group
  or supergroup, not an automatic forward (`helpers.IsAutomaticForward`: a linked channel's own post binds nothing), a
  channel origin with a message ID, the sender, `chat_status.RequireUserAdmin` of that group, and only then
  the single-use consume, `consumePendingMarker`, GETDEL with Redis and a get then delete under one process-wide mutex
  without it, so a member's forward never burns the marker, then `logchannels.Set`, `logs_set_ok` and the `#SETTINGS`
  audit post; a failed save puts the marker back with `storePendingMarker` and answers `common_settings_save_failed`,
  so the next forward can still bind, `TestSetLogMarkerSurvivesFailedSave`, `TestConsumePendingMarkerOnce`). `setlog` is a documented raw `helpers.NewBotCommand`
  with `SetAllowChannel(true)` (like the other log channel commands it is not wrapped), because a channel post has no
  sender and `WrapCommand` would reply to it. The forward still
  carries the command text and entity, so the group-0 command binds it itself; the group-11 watcher
  (`captureSetLogForward`) stays for a forward that carries no command text, and both call `bindSetLogForward`. A plain
  `/setlog`, a member's forward and a forward with no live marker answer `logs_need_channel`. Stated limit of the design:
  an administrator of another group who forwards a public channel's marked post within the hour binds that channel to
  their own group (the marker is single use). `TestSetLogFlowThroughDispatcher` (memory store and miniredis) holds it.
- The federation log chat (`/setfedlog`, `federations.go`) uses the same two-step proof for a channel. Step 1: `/setfedlog
  <fed id>` posted in the channel stores a one-hour marker `xenobot:setfedlog:<channel>:<message>` whose value is the fed ID
  (outside the `xenobot:cache:` prefix, single use) and answers `feds_setfedlog_forward_to_owner`; the post needs no sender
  and neither checks nor reveals the federation (a missing or malformed ID answers `feds_setfedlog_need_id` and stores
  nothing). Step 2 is part of the `setfedlog` command (a raw `helpers.NewBotCommand` with `SetAllowChannel(true)`; no
  watcher, because every marked post is a command message and its forward keeps the text): a forward whose origin is a
  channel, in the bot's private chat or in a group, never falls into the group branch (`setFedLogFromForward`): the marker
  is read without consuming it (none: `feds_setfedlog_no_pending`), the federation it names must be owned by the
  forwarder (else `feds_not_owner`, the marker left for the owner), then the marker is consumed once and the federation
  log is set to the CHANNEL of the forward's origin, never the chat the forward was sent in. Typed `/setfedlog` in a group
  makes that group the federation log only for a sender who is an administrator of that group
  (`chat_status.RequireUserAdmin`, the usual refusal) and owns a federation; in a private chat it answers
  `feds_group_only`. `TestSetFedLogFlowThroughDispatcher` (memory store and miniredis) holds it.

## Go rules

- Never discard a DB error on a state-changing path.
- Every fire-and-forget goroutine starts with `defer error_handling.RecoverFromPanic(...)`. Async user/chat writers
  join the WaitGroup drained by `DrainUsersAsyncWrites`.
- Register every new secret with `logredact.RegisterSecret` (≥6 chars), or it is logged verbatim.
- A `singleflight` `DoChan` leader that panics crashes the process (the library re-raises the panic in a goroutine nothing can
  recover), so the function handed to `DoChan` recovers internally (`memberReqFlightValue` starts with
  `defer error_handling.RecoverFromPanic`) and returns no value, which `memberReqFlight` reads as the zero verdict.
- SQL log lines carry no parameters: the GORM logger in `xenobot/db/conn.go` sets `ParameterizedQueries: true`, so a failed or
  slow (over 1 s) statement is logged with its placeholders and never the welcome, goodbye or rules text, button links or
  other values it wrote. Do not add a logger that prints bound values.
- A file the bot downloads itself never puts its URL in an error or a log: the Telegram file URL holds the bot token and
  `net/http` errors embed it. Rebuild a transport error from `url.Error.Err`, report a bad status as the code alone,
  follow no redirect (`CheckRedirect` returning `http.ErrUseLastResponse`), and never wrap or `%v` a request or a file
  (`raidAIDownload` is the pattern).
- Outbound lookups through `fetchJSON` (`/wiki`, `/github`, `/ud`) send the User-Agent `fetchUserAgent()` gives,
  `Xenobot-72/<BotVersion> (Telegram bot)`, because Wikimedia answers 403 to a request without a descriptive one
  (`TestFetchJSONSendsUserAgent`).
- `xenobot/utils/claude` imports the standard library only (asserted by `TestClaudePackageIsLeaf`), keeping it free of the
  pre-main database connection of `xenobot/config` and `xenobot/db`. The Anthropic key travels only in the `x-api-key` header, never
  in a URL, and no error that package returns contains it. No sampling parameter (`temperature`, `top_p`, `top_k`) is
  ever sent, because the default model rejects them with a 400. `claude.Options` and `GetModel` exist for evaluation and testing
  only; its zero value is the production request, and the bot never sets it. The package also holds the names request
  (`Client.ClassifyNames`, Phase 15): one strict forced tool call (`ToolName`, `thinking` disabled, `max_tokens` 128),
  the code-owned `NamesInstruction` as the system text, the three canonical strings as one JSON object in one user block
  (`first_name`, `last_name`, `username`, a defensive rune cut of 64, 64 and 32) and nothing else about the account or
  the group, and the same strict `parseVerdict` as the image path (a refusal is `ErrBlocked`, any other unreadable answer
  wraps `ErrNoVerdict`, only a finite 0..1 number from a tool call that stopped with `tool_use` is a verdict). Both
  requests are assembled by one `newRequest`, which alone applies `Options`. The model must accept a forced tool call,
  so a Haiku-class model: Opus 5.5, Sonnet 5.5 and the Fable 5.1 family answer 400 to it, which the breaker reads as a
  provider failure. The package never imports the canonical form (`xenobot/utils/namecanon`): `ClassifyNames` takes names
  that are already canonical and logs nothing.
- `xenobot/utils/namecanon` (standard library plus `golang.org/x/text/unicode/norm`, no `xenobot/config` or `xenobot/db` import,
  asserted by `TestCanonPackageIsLeaf`) is the one definition of a member's canonical names (`Of`: per field it drops
  control, format and default-ignorable runes and U+2800, applies NFKC, collapses whitespace, cuts by runes to 64, 64
  and 32, strips one leading `@` from the lower-cased username, and keeps the case of the first and last name in the
  text that is sent), of the names hash (tag `mrn1`, length-prefixed, first and last lower-cased inside the hash only)
  and of the verdict key (`VerdictKey`, tag `mrv1`, includes the model).
  A change to the canonical form bumps `mrn1` and `mrv1`, and a change to `claude.NamesInstruction` bumps `mrv1`, in the
  same commit, so no old baseline or cached verdict is read under a new meaning; `TestCanonHash` and
  `TestCanonVerdictKey` pin one vector each for that reason.
- The conversation feature's provider clients (Phase 20). `claude.Client.Converse` (`xenobot/utils/claude/converse.go`; a blank `end_turn` or `max_tokens` answer wraps `claude.ErrEmptyAnswer` as well as `ErrNoReply`) sends
  `system` as two text blocks, the static persona and archive first with `cache_control` ephemeral and the dynamic block
  after it unmarked, one user message, `output_config.effort` `low`, and no `thinking`, sampling, `tools` or prefill; it
  uses its own transport (`ConverseTimeout` 40 s, no redirect) and the package's one retry (a retryable error whose wait
  is at most 2 s). `"fallbacks": "default"` and `anthropic-beta: server-side-fallback-2026-07-01` are sent only for a
  model `claude.ServerFallback` accepts (`claude-opus-5`, `claude-sonnet-5-5`, `claude-fable-5` prefixes), never for a
  Haiku model. The stop reason is read before the content: `end_turn` joins the text blocks (thinking and fallback blocks
  skipped), `max_tokens` keeps non-blank text (`OutcomeTruncated`), `refusal` is `OutcomeRefused` with no error, and
  anything else or a blank answer wraps `claude.ErrNoReply`. `xenobot/utils/gemini` (standard library only,
  `TestGeminiPackageIsLeaf`) is built the same way: `POST /v1beta/models/{model}:generateContent`, the key in the
  `x-goog-api-key` header only and never `?key=`, no redirect, the body read capped at 1 MiB, camelCase
  `systemInstruction` (static then dynamic, two parts), one user content, `generationConfig` with `maxOutputTokens` and
  `thinkingConfig.thinkingLevel` `low` and nothing else, and the four classic `safetySettings` at `BLOCK_ONLY_HIGH`. Its
  parser accepts enum values in any case and both blocked-prompt shapes (no candidates or an empty list with
  `promptFeedback.blockReason`, refused); `STOP` joins non-thought parts, `MAX_TOKENS` keeps non-blank text, `SAFETY`,
  `PROHIBITED_CONTENT`, `BLOCKLIST`, `SPII`, `RECITATION` and the content-driven `LANGUAGE`, `OTHER`, `IMAGE_SAFETY`,
  `IMAGE_PROHIBITED_CONTENT`, `IMAGE_RECITATION` and `IMAGE_OTHER` are refused (an answer, never a breaker failure, UTL-08;
  `MALFORMED_FUNCTION_CALL` and unknown reasons stay no reply), a blank `STOP` or `MAX_TOKENS` answer (thinking used the whole
  budget) is a `*gemini.EmptyAnswerError` (wraps `ErrEmptyAnswer`, so also `ErrNoReply`, and keeps the finish reason and thought tokens),
  anything else wraps `gemini.ErrNoReply`. A transport failure (reset, TLS, dropped body; never a context error) is retried once after
  500 ms, in the Gemini and Featherless clients. Its
  `HTTPError` is retryable for 408, 5xx and a 429 that names no per-day quota, reads `RetryInfo.retryDelay` (or a
  `retry-after` header) when present and never relies on it, and reports a rejected key for 401, 402, 403 and an
  `API_KEY_INVALID` 400. `gemini.Request` also takes audio (`gemini.AudioMIMETypes`, `gemini.MaxAudioBytes`) and `claude.ConverseRequest` refuses it. Both `claude.ConverseRequest` and `gemini.Request` accept optional `Attachments` (`image/jpeg`, `image/png`,
  `image/webp`, `application/pdf`, `<= 5 MiB`; byte-identical JSON when empty). `xenobot/utils/featherless` (standard library only,
  `TestFeatherlessPackageIsLeaf`) implements the OpenAI-compatible Featherless AI client (`POST /v1/chat/completions`,
  `DefaultEndpoint = "https://api.featherless.ai"`, `Authorization: Bearer` header, no redirects, 1 MiB body cap, 1 retry on
  retryable 408/429/5xx within 2 s (never when `KeyRejected()`, e.g., `429 insufficient_quota`), `ValidModel` enforcing Hugging Face `owner/model` `<= 128` bytes with no built-in default):
  `Converse` sends a single `system` message `Static + "\n\n" + Dynamic` (preserving KV prefix caching and Jinja templates),
  `max_completion_tokens`, plain string `user` content or text-before-`image_url` data URLs (`image/jpeg`, `image/png`,
  `image/webp`, `<= 5 MiB`), ignores `reasoning_content`, strips leading `<think>...</think>` blocks (any letter case) and, when only a
  closing tag is present (templates that put `<think>` into the prompt), everything up to the last `</think>`; an unclosed `<think>`,
  a blank stop or length answer and a `no choices` answer are a `*featherless.EmptyAnswerError` (`ErrEmptyAnswer`, which wraps
  `ErrNoReply`); plain prose reasoning with no tag cannot be stripped by the client. Maps `content_filter`/`refusal` to `OutcomeRefused`, and parses `prompt_tokens_details.cached_tokens`/`cached_tokens`;
  `Classify` and `ClassifyNames` (512 output tokens: reasoning models truncate at 256) use `response_format: {"type": "json_object"}` and strictly validate a single
  `{"spam_probability": <0..1>}` JSON object. None of the three packages logs; no error carries the key or the URL. All are tested only against
  `httptest` servers. The runtime's `chatRequest` carries an optional `MaxTokens` (0 means `chatMaxOutputTokens`, 2000) that all three
  adapters pass as `max_tokens`, `maxOutputTokens`, and `max_completion_tokens`: a conversation turn keeps the default, a brief sets its own cap
  (`chatBriefMaxTokens`); `TestChatProvidersRequest` proves all three reach each stand-in.
- `xenobot/utils/chatprompt` (Phase 20, the standard library and `xenopersona` only, `TestChatpromptPackageIsLeaf`) is the one
  builder of a conversation request's three strings: `Static` (the persona and archive), `Dynamic` (the group's title cut
  to 64 runes, its language name, the date and the bot's username, each cleaned of control and format characters) and
  `User` / `UserWithFiles` (the recent conversation oldest first, the quoted message when the speaker replies to someone else, the message
  to answer cut to 1,500 runes, any attached UTF-8 text/code files framed as untrusted data after `CleanFileContent` (every body line prefixed with `| ` and closed with `[End of attached file]` so no file line can forge a top-level section label), and a closing line that says all of it is members' conversation). Every turn is rendered
  as one `name: text` line with its newlines collapsed, so no member can forge a section label, and a member whose name
  contains Xenobot-72 is shown as `(member)`. It carries no user ID, username or chat ID.
- `xenobot/utils/xenopersona` (Phase 20, standard library only, `TestXenopersonaPackageIsLeaf`) embeds `persona.md` and
  `archive.md` and returns the static system text of the conversation feature (`StaticSystemText`: the persona, a fixed
  separator, the archive without its leading source comment), the same bytes for every chat and user so a provider can
  cache it. Nothing that varies (a date, a chat title, a name, a username) may go into either file; that belongs in the
  dynamic system text. `archive.md` holds the verified series canon facts (names, dates and numbers). The archive writes
  no web address (it names the places to read and watch), and the content tests hold the text to 6,000 to 12,000 tokens
  by a runes/4 count, keep the exact canon numbers, the Contradictions and Not on record sections, and assert the
  Xenobot-72 identity is present with no legacy project names.
- Conversation reply language (Phase 38, `xenobot/utils/xenopersona/persona_uk.md`, `chatprompt.StaticFor`, `chat_language.go`). The language is an
  instruction chosen by the group's stored language (`lang.GetGroupLanguage`), never a guess about the message. (1) `chatprompt.Dynamic` adds
  `ReplyLanguageLine` ("Reply language: reply in Ukrainian (Українська). ...") beside the old `Group language:` label, and `chatBuildRequest` and
  `chatChimeRequest` end the user turn with `ReplyLanguageReminder`, the last line, after `ReplyNote`. (2) `StaticFor("uk")` returns the Ukrainian persona
  (`persona_uk.md`, Ukrainian example lines) plus the same English archive; every other code gets `persona.md`, whose Language section now says to follow
  the "Reply language" line. Each variant is the same bytes for every chat of that language, so the provider caches one text per language; `persona.md`
  and `persona_uk.md` must change together. (3) After a conversation answer, `chatScriptMismatch` (Cyrillic against Latin letters, at least 12 letters,
  `uk` and `ru` expect Cyrillic, `en es fr pt id` expect Latin, other languages are never judged) triggers one retry with `chatLanguageRetryNote`, unless
  the member's message names a language or a translation (`chatExplicitLanguageRequest`, deliberately wide). The retry is the one extra provider call the
  guard makes, spends no budget unit and is not a breaker failure; a failed or empty retry leaves the first answer. Stated limit: the check cannot tell
  Ukrainian from Russian. (4) `chatDropForeignBotTurns` removes the bot's own transcript lines in the other script before the request is built, so old
  replies in another language never teach the next one; members' lines are kept. No new goroutine, drain, key or handler group; the 70 s worst-case
  shutdown figure is unchanged. `TestChatScriptMismatch`, `TestChatExplicitLanguageRequest`, `TestChatDropForeignBotTurns`,
  `TestChatWithLanguageRetryKeepsReminderLast`, `TestStaticSystemTextForPicksByLanguage` and `TestReplyLanguageInstruction` hold it.
- A missing i18n key returns `""` with an error callers ignore; a typo'd key in Go ships an empty message. Copy key
  names from `locales/en.yml`. `locales/config.yml` is the help alt-name pseudo-locale, not a language.
- Ukrainian and English texts follow the style guide and glossary in `docs/src/content/docs/contributing/locale-style.md`
  (HTML only, a bold title line on every help page, `•` bullets, ` — ` after a command, one fixed set of section
  headings). `TestLocaleStyle` (`xenobot/i18n/locale_style_test.go`) checks what a program can check for `uk` and `en`; its
  allow-list (`locale_style_allowlist_test.go`) is empty since every Ukrainian and English text was converted on 2026-11-18
  (the owner approved the guide that day), and stays empty: a new text follows the guide from its first commit. Besides
  markup it fails the old two-line reply (a short opener of at most four words, then the fact alone on line 2), and its
  only exceptions are the texts a golden pins (`localeStyleGoldenPinned`: `filters_added_success`, `filters_removed_success`). Two
  guards hold the facts through any rewrite (`locale_rewrite_guard_test.go`): `TestLocalePlaceholdersMatchOtherLanguages`
  (the fmt verbs and `{name}` placeholders of every Ukrainian and English text equal those of the six other languages) and `TestHelpPagesKeepTheirCommands` (every `/command` a help page named before
  the rewrite, recorded in the test). Every Ukrainian and English help page opens with its own bold title line followed by
  a blank line, so it gets no generic header (`helpHasOwnTitle`); a page without one (the other six languages) gets
  `helpers_module_help_header` (one line, the module's icon from `helpModuleIcons` and its translated name), and
  `renderModuleHelp` adds the blank line after it.
- Every reply is sent with HTML parse mode; nothing sends Telegram's legacy Markdown any more (plan of 2026-11-18, Part 4
  step 4: `/purge`, `/privatenotes`, a private note's button message, `/disable`, `/enable`, `/disableable`, `/disabled`,
  `/disabledel`, `/cleanservice`, `/autoapprove`, `/setwarnlimit`, `/setfloodmode`, `/delflood` and `/blacklistaction`
  moved, their texts converted in all 8 languages). A value a user typed or a stored value spliced into a text is
  `html.EscapeString`-ed at the site (`purgeDoneText`, `noteClickForPrivateText`, `disablingCommandList`, the
  `/setwarnlimit` argument, the blacklist action; `TestMarkdownSitesEscapeSplicedValues`,
  `TestSetWarnLimitEscapesItsArgument`). A new text uses HTML, never Markdown.
- A string filled with `i18n.TranslationParams` uses `{name}` placeholders equal to the param names. A `%s` or `%d`
  verb is filled only from the keys `0` to `9` or the fixed common names of `extractOrderedValues`, and prints raw
  for any other name (`modules`, `list`, `chat`, `time`, `types`, `attempts` did). `TestRawPlaceholderKeysRender`
  (`xenobot/i18n`) renders the backup and captcha keys that once printed raw verbs through the real locale files. Both kinds
  are filled in one pass over the raw template, the verbs counted on the template alone, so a value a user typed that
  holds a verb or a `{name}` is printed as typed (`TestInterpolateParamsIgnoresVerbsInValues`).
- The `/help` keyboard is built per reader language on request (`initHelpButtonsFrom(registry, lang)`; there is no
  startup-time keyboard): every module enabled with `SetModuleEnabled` is labelled with its `help_module_name_<module>`
  key (lower-cased internal name, all 8 locale files, at most 14 code points so three fit a row) and sorted by that label
  with the language's collation; a missing key shows the internal name, and `TestHelpModuleNamesExist` loads every module
  and fails on a help module without a key in any language. Callback data and the `help_` deep link keep the internal
  name. `/help <name>` also takes the translated name of the reader's language (`findHelpModule`). A module's own help
  buttons are registered with `SetModuleHelpFunc` (a builder called with the reader's translator); `SetModuleHelp` is
  only for rows whose labels need no translation (the language flags).
- The docs generator finds raw commands in the module source by the shim's call, `helpers.NewBotCommand("name", ...)`
  (`scripts/generate_docs/parsers.go`); a command registered another way is not listed, and the guard test rejects it.
- The docs generator reads only `locales/en.yml`. Pages marked `<!-- MANUALLY MAINTAINED: do not regenerate -->` in
  their first 512 bytes are frozen; `api-reference/lock-types.md` ignores the marker.
- Imports: stdlib, third-party, internal, separated by blank lines. Use `helpers.Ptr[T]` for option pointers.

## Toolchain

- Production builds use `CGO_ENABLED=0`; tests need `CGO_ENABLED=1` (go-sqlite3). Do not unify them.
- Go 1.26.0 with no `toolchain` directive. Keep dependencies on the latest upstream versions that pass required
  checks. Any intentional pin must document its compatibility reason and recheck trigger.
- Version strings are shape-locked (`BotVersion:` with two spaces in `xenobot/config/config.go`, `version =` in
  `main.go`). Run `make bump-version` on a PR branch, merge, then tag. Tags match `^v\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?$`.
- `.env` in cwd auto-loads without overriding real env. Run `--version` smoke checks from `/tmp`.
- Defaults that surprise: `ENABLE_CHAT=false` (group conversations are off on the whole server until it is set, and then
  each group's owner still turns them on; it is also the kill switch of the message log and the brief commands, which the owner's
  Message log switch then turns on per group; `CHAT_ANTHROPIC_MODEL` and `CHAT_GEMINI_MODEL` are separate from
  `ANTHROPIC_MODEL` and fall back to `claude-haiku-5-5` and `gemini-4-hydrogen` with a warning; `CHAT_FEATHERLESS_MODEL` and
  `FEATHERLESS_MODEL` have **no built-in default** and require a valid Hugging Face `owner/model` ID alongside `FEATHERLESS_API_KEY`,
  which is registered with `logredact` — invalid values are cleared with a warning without logging the value;
  `AI_MODERATION_PROVIDER` accepts `""` (auto: Anthropic when `ANTHROPIC_API_KEY` is set, else Featherless when both
  `FEATHERLESS_API_KEY` and `FEATHERLESS_MODEL` are set), `"anthropic"`, or `"featherless"`, shared by raid image checks — which
  also inspect uncompressed image documents in `raid_ai_media.go` — and the AI spam-name rule through `moderationAIProvider()`); `DEFAULT_TIMEZONE=Europe/Kyiv` (the zone every group without a choice shows times in; an invalid
  name stops startup; the zone database is embedded through `time/tzdata`, imported in `xenobot/config` so it is ready before
  the config reads the variable); `REDIS_DB=1`; `REDIS_ADDRESS` falls back to `localhost:6379` (`config.DefaultRedisAddress`) when neither it nor a parsable `REDIS_URL` is set, with one startup warning, and an unparsable `REDIS_URL` is logged only through `config.RedactURL`, never verbatim (UTL-05, UTL-06); `ENABLE_AISPAM=true` (the global AI kill switch, text, images and the AI spam-name rule; the text checks are inert without `TYPESAFE_API_KEY`); when neither Anthropic nor Featherless AI moderation is configured,
  no raid image check and no AI name check run and no image or name leaves the server, and `ANTHROPIC_MODEL` must be a model that
  accepts a forced tool call (a Haiku-class model: the names request and the image request both force the call) and falls back to `claude.DefaultModel`
  (with a warning) when empty or not a valid model name; because the bot reads the standard `ANTHROPIC_API_KEY` name, a
  key exported for another tool on the same host turns the image checks on, and the AI name check too, wherever the AI rule is
  already set to a punishment (the page then also stops saying it is not configured and offers every choice); perf monitoring and
  background stats are on only when `DEBUG=false`; `HTTP_PORT` falls back to `PORT` then 8080. Integer env parsing is
  lenient, so a typo silently becomes the default.

## Testing

- Always pass `-tags testtools`; without it, test files and the helpers in production packages that carry that build tag drop out silently.
- Postgres tests need both `DATABASE_URL` and `XENOBOT_TEST_DATABASE=true`; otherwise they run on SQLite.
- Use real fixtures: `internal/testdb.Run` (SQLite), miniredis, hand-written `gotgbot.BotClient` fakes. No mock libraries.
- A test never calls `t.Skip` to dodge a case: restructure so the case is not registered (a field on the case table and a
  `continue` in the loop). CI's skip gate (`scripts/check_test_results`) fails any unexpected skip; the only allowed ones are the
  PostgreSQL-only migration tests when no database is configured.
- No test calls a real AI provider (TypeSafe, Anthropic, Google or Featherless AI): the Claude, Gemini and Featherless clients and the raid AI,
  member-requirement AI and conversation paths are tested against `httptest` servers or a fake transport, with no `t.Skip`,
  so they run in `make test`.
- The conversation runtime's tests (Phase 20, `xenobot/modules`) run on the toolkit `chat_env_test.go`: `newChatEnv` (a group with
  conversations on, the real dispatcher with `LoadChat`, a recorder after the watcher at group 13, miniredis through
  `withChatRedis`, both providers configured through `withChatProviders`, a scripted `chatFakeProvider` installed through the
  `chatProviderOf` seam, and `chatTelegramFake`, the module fake plus the Bot API's refusal of a reply whose target was deleted),
  `withChatRuntime` (a fast pacer, fresh breakers, the cooldown and budgets restored), `chatSwap` and `restoreChatPool` for a test
  that runs `StopChat`. Fresh chat and user IDs, `chatConvCleanup` and `memberReqCleanup` in `t.Cleanup`, no `t.Parallel`, no real
  provider. The families: `TestChatWatcherGroupReachedByMention` (`chat_group_test.go`), `TestChatWatcherAnswers`,
  `TestChatWatcherIgnores`, `TestChatWatcherAudience`, `TestChatGuards`, `TestChatFilterReply`, `TestShutdownEndsChat`,
  `TestChatDeletedMessageGetsNoReply`, `TestChatAskCommand` (`chat_watch_test.go`), `TestChatProvidersRequest` (both real adapters
  against one `httptest` stand-in, `chat_provider_test.go`), `TestChatLogsCarryIDsOnly` (`chat_logs_test.go`) and `TestChatEndToEnd`
  (`chat_e2e_test.go`: the owner turns conversations on from the private page, a member mentions the bot, the real Anthropic
  adapter answers through the stand-in, a second member replies and the next request carries the first exchange;
  `newChatEnvFor` builds the environment over the page's group). The message log and briefs (Quick 261125-0iq) add, in
  `xenobot/modules`: `TestChatLogRing`, `TestChatLogMediaTag`, `TestChatLogWatcher`, `TestChatLogWatcherNeverEndsUpdate` and
  `TestChatLogWatcherGroupReached` (`chat_log_test.go`: the ring on miniredis with `chatLogMax` shrunk, the watcher through the real
  dispatcher with a recorder at group 15, and `LoadAllModules` with a recorder at group 14 for a text, a caption and an edit),
  `TestChatBriefPrompt`, `TestChatBriefParts` and `TestChatBriefMessages` (`chat_brief_prompt_test.go`, pure),
  `TestChatBriefShort`, `TestChatBriefRefusals`, `TestChatBriefLimits`, `TestChatBriefProviderAnswers`, `TestChatBriefQueue` and
  `TestChatBriefEndToEnd` (`chat_brief_test.go`: the owner's one-tap Message log toggle, members talking, a reply of `/unrollshort`, the
  real Anthropic adapter against the stand-in, and Off deleting the ring; the command is marked deleted through
  `chatEnv.markDeleted` before the reply to prove `AllowSendingWithoutReply`), `TestApplyChatLog` (`chat_settings_test.go`),
  `TestSettingsChatLog` (`settings_chat_test.go`), `TestChatConversationSettings`'s log subtest (`xenobot/db/chatconv`),
  `TestChatConversationLogMigrationStatements` and `TestChatConversationLogMigrationDefaults` (`xenobot/db/migrations`; the second
  is PostgreSQL only and skips locally) and `TestChatBriefLocaleKeys` (`xenobot/i18n`: every `brief_` and `judge_` key in 8
  languages against its ceiling). `withChatRuntime` also restores the brief cooldown, budgets, `chatLogMax` and
  `chatBriefMaxInputRunes`, and `chatEnv.deliverEdit` runs an edited message through the dispatcher. Task 2 adds `TestChatBriefLong`
  (`chat_brief_test.go`), the kinds and roster subtests of `TestChatBriefPrompt`, `TestChatJudge`, `TestChatJudgeStaff`,
  `TestChatJudgeRoster`, `TestChatJudgeAnonymousAdmin` and `TestChatJudgeNeverActs` (`chat_brief_judge_test.go`, each on one environment;
  the roster test shrinks `chatBriefMaxInputRunes` and `chatBriefMaxRoster` through `chatSwap`), `TestApplyChatJudgeTo`
  (`chat_settings_test.go`), `TestSettingsChatJudge` (`settings_chat_test.go`) and the judge subtest of `TestChatConversationSettings`.
  `chatTelegramFake` gains `setStatus` (a live `getChatMember` answer per user ID, the base answer for anyone else), `listAdmins` (extra
  administrators in `getChatAdministrators`, which the cached admin list and the proof tap read; a test that uses it invalidates the
  chat's admin cache in a cleanup) and `refuse` (every send to a chat fails with a 403, recorded as `sendMessage (refused)`); a test of
  the anonymous re-entry loads `LoadBotUpdates` on the env's dispatcher. `chatEnv.commandMessage`, `judge` (which fast-forwards
  miniredis past the brief cooldown) and `sendsTo` are its helpers. Task 3 adds the cross-cutting safeguards in
  `chat_brief_safety_test.go`, each on one environment: `TestChatBriefLogsCarryIDsOnly` (a debug-level hook over the failure paths of a
  short brief, a long brief and a verdict: provider errors including a rejected key and a 429, a refusal, a blank answer, a refused
  send, a blocked private chat, no Staff Group, an unreadable link, a Staff Group that refuses the verdict and a Redis fault; no line
  holds a member's text or first name, the provider's message, a key value, a reply or the Staff Group's title),
  `TestChatBriefRequestIsMinimal` (the real Anthropic and Gemini bodies of a verdict to a Staff Group and a short brief, through the
  `httptest` stand-in of `TestChatProvidersRequest`, carry no user ID, username, chat ID, Staff Group ID or title and no key value),
  `TestShutdownEndsChatBriefs` and `TestChatBriefInertWithoutRedis` (no Redis client: the log stores nothing and the three commands
  answer nothing and ask no provider); `xenobot/i18n` adds `TestChatHelpFitsOneMessage` and `TestChatKeyLiteralsExist` (every
  `brief_`, `judge_`, `chat_` reply and Conversations page key literal of the Chat module's Go files exists in all 8 locale files,
  because `make check-translations` cannot see a key handed to a helper).
- Assert observable behavior (reply sent, row persisted, cache invalidated, gate enforced). Never assert literals,
  source substrings, or test-double internals.
- The Turnstile page's script test is `node --test scripts/captcha-page/*.test.mjs` (the directory form does not work on
  Node 22). CI runs it in the `test` job (`actions/setup-node` with Node 22, before `make test`); it is not part of
  `make test`, so run it yourself when the page changes. `TestPageLanguagesMatchScript` compares the page's `LANGS` array
  with `captchaweb.PageLanguages`, so the two language lists cannot drift. The page
  (`xenobot/utils/captchaweb/page/captcha.html`) is served with a per-response nonce CSP (`captchaweb.CSPFor`) and must
  keep no inline `style` attribute and no inline event handler, because the CSP would block them. `make
  check-translations` cannot see the `captcha_web_` keys the page reads from `captchaweb.PageKeys`;
  `TestCaptchaWebLocaleKeys` (`xenobot/i18n`) guards them in all 8 locales (present, not empty, length and no markup), and
  `TestStringTable` guards the table `main` builds from them.
- The settings hub tables (`ChatSettingsAccess`, `ChatAdminIndex`) are in the AutoMigrate list of
  `xenobot/modules/test_harness_test.go` and in the testmains of `xenobot/db/menuaccess` and `xenobot/db/adminindex`, and
  `settingsCleanup` deletes their rows of its chats. The default settings environment (`newSettingsEnvWith` and
  `settingsEnv.addChat`) seeds `admins_allowed` true for its chats through the real `menuaccess` repository, because it
  is an administrator the owner let in; the seed keeps every Phase 9 press test valid once the owner gate exists
  (`TestSettingsEnvSeedsAdminAccess` pins it). A gate test never relies on it: it sets the switch it depends on with
  `settingsEnv.setAdminsAllowed`. The other fixtures are `newOwner` (a live creator who is also the fake's creator entry,
  with the default admin listed), `listAdmin` and the fake's `listAdministrator` (an administrator appears in
  `getChatAdministrators` only when a test opts in), `setDeletedCreator` (the creator entry reads "Deleted Account" with no
  last name and no username), `clearCreator` (no creator entry and no live creator) and `otherReplica` (a second dispatcher
  and bot fake over the same database and miniredis, with update IDs from 50000 so they never meet the base environment's).
- The harness `AutoMigrate` lists (`xenobot/modules/test_harness_test.go`, `xenobot/db/staff/testmain_test.go`,
  `xenobot/db/testmain_test.go`) include the staff audit models and the two forward blocklist models (`StaffForwardBlock`, `StaffForwardBlockSettings`), and
  `staffCleanup` deletes audit rows and the forward blocklist rows and keys of its chats. The lockdown
  models are in `xenobot/modules/test_harness_test.go`, `xenobot/db/testmain_test.go` and
  `xenobot/db/lockdown/testmain_test.go` (not in the staff package's list), and `lockdownCleanup` deletes lockdown rows.
  The Phase 5 models (`ChatLockdownAlert`, `ChatLockdownBurst`, `ChatLockdownBanRun`) are in
  `xenobot/modules/test_harness_test.go` and `xenobot/db/lockdown/testmain_test.go` only; the `xenobot/db` package's own
  tests never touch them. The Phase 6 model `ChatRaidDetection` is in `xenobot/modules/test_harness_test.go`,
  `xenobot/db/raiddetection/testmain_test.go` and `xenobot/db/devs/testmain_test.go` (the developer `/stats` reads it), and
  `raidCleanup` in the modules tests deletes its rows and their cached copies. A fixture that creates
  `ChatRaidDetection` rows directly must set `AIThreshold` (3..500): the `CHECK` applies on SQLite too, because GORM
  builds it from the model tag (`seedRaidSettings` fills the AI defaults when it is left at 0). The Phase 12 model
  `GreetedMember` is in the AutoMigrate lists of `xenobot/modules/test_harness_test.go`, `xenobot/db/greetings/testmain_test.go`
  and `xenobot/db/backup/testmain_test.go`. The Phase 12 characterization tests record what the code did before the phase and
  must never be re-recorded to make a change pass: `TestRulesLegacyRowSendsTodaysRequest` (a Rules row with no media sends
  today's request) and `TestLegacyGreetingsRequestsUnchanged` (an old greetings row sends today's request), both in
  `rules_legacy_request_test.go`. One case of the latter changed once on purpose: `welcome_display_photo` gained
  `reply_parameters` when the greeting `/welcome` and `/goodbye` show became a reply to the command (owner decision N2 of
  the 2026-11-17 review, `TestGreetingDisplayRepliesToCommand`); the join and leave cases are unchanged. Phase 18's goldens follow the same rule: `TestLegacyWarnSettingsRequests`
  (`warns_legacy_request_test.go`, every request and stored row of `/setwarnlimit` and `/setwarnmode`, committed before the
  extraction into `applyWarnLimit` and `applyWarnMode`) is never re-recorded, and every `TestLegacy*Requests` golden of Phase 18
  joins that rule as its plan records it. One exception, dated 2026-11-18: the owner allowed the `TestLegacy*Requests`
  goldens to be re-recorded once, text only, for the formatting cleanup (plan of 2026-11-18, decision D6). 39 literals of
  eight files (aispam, autoapprove, blacklists, filters, locks, notes, reports, warns) were re-recorded in their own
  commit after the text changes, and `.planning/quick/261118-p4r-formatting-rest/golden_text_only.py <base>` proves
  that against the commit before it every request kept its method, chat, reply parameters, keyboard callback data and
  every other field, only the message text and button labels changed and `parse_mode` changed only from Markdown to
  HTML; the stored-row assertions of those tests were not touched. The rule stands again from that commit on. A second
  exception, dated 2026-11-29: the owner approved re-recording exactly one case, `TestLegacyWarnSettingsRequests`'s
  `mode_unknown_unescaped` (renamed `mode_unknown_escaped`), for MMZ-06: `/setwarnmode` now escapes the unknown word it
  echoes, so only that case's text changed. The other
  Phase 12 families are `TestGreetOnce*` (`greet_once_test.go`),
  `TestGreetingsMediaBelow*` (`greetings_media_below_test.go`), `TestRules*` in `rules_media_send_test.go`,
  `TestSettingsEditMediaBelow*`, `TestSettings*MediaBelow`, `TestSettings*Once`, `TestSettingsEditSwitchGrid` and
  `TestSettingsEditRules*` (`settings_edit_switch_test.go`, `settings_edit_rules_test.go`, `settings_input_rules_test.go`),
  `TestSettingsRulesCaptionParity` and `TestSettingsControlValidate` (`settings_control_validate_test.go`). A test that
  drives a press, a door or a join with a user ID must delete its `users` rows and cache entries, and its greetings, rules
  and `greeted_members` rows, in `t.Cleanup` and use a fresh chat ID, because CI runs all of `xenobot/modules` in one
  PostgreSQL database in source order.
- `make test-postgres-integrity` is the PostgreSQL run in CI. Its `-run` list holds the guarantees SQLite cannot
  prove: `TestStartLockdownOneActivePerChat`, `TestBeginAlert` (the alert is decided exactly once) and
  `TestBanRunStart` (one running ban run per lockdown, the partial unique index), plus the Phase 5 conditional updates:
  `TestRecordLinkRevoked` (one revoke wins), `TestReminderSlots` (`PlanReminderSlots`, one reminder row per
  destination through the slot unique index and `ON CONFLICT DO NOTHING`), `TestBanRunStart` and `TestUnqueueBanRun`
  (`FinishBanRun`'s `NOT EXISTS` guard and its single finish), `TestAlertSync` and
  `TestAlertSyncKeepsAMarkSetDuringTheEdit` (`RecordAlertSynced`'s parameterised `CASE`), `TestAlertClose`
  (`ClaimAlertClose`'s `CASE` over the old row) and `TestBanRunReport` (one report claim wins, steps settled
  separately). The Phase 6 guarantees are `TestRaidDetectionSettings` (`./xenobot/db/raiddetection`: the `CHECK` 3..500, the AI
  column's `chk_chat_raid_detection_ai` included, and the column-targeted upserts that never clobber each other) and `TestRaidDetectionCarryOver`
  (`./xenobot/db/migrations`: the clamped carry-over of `antiraid_settings.auto_antiraid_threshold`, which executes
  migration 20261018130000 against the schema the migration-chain step already built, so it must run after that step).
  The Phase 8 guarantee is `TestCaptchaModeTurnstileConstraint` (`./xenobot/db/migrations`: the widened check accepts
  `turnstile`, `math` and `text` and refuses the rest with `check_violation`, exactly one `captcha_mode` check is left
  on `captcha_settings`, and the migration's statements run twice without error; `TestCaptchaModeMigrationStatements`
  is its database-free half and runs in `make test`).
  The Phase 10 guarantees are `TestAdminIndexReplaceConcurrent` (`./xenobot/db/adminindex`: concurrent replaces of one chat
  leave one roster, with the role CHECK and the unique key intact) and `TestMenuAccessUpsert` (`./xenobot/db/menuaccess`: a
  Go `false` is written, one row per chat).
  The Phase 12 guarantees are `TestGreetedMemberClaimConcurrent` (`./xenobot/db/greetings`: of many concurrent claims of one
  `(chat_id, user_id)` exactly one wins, the primary key; it also runs on SQLite in `make test`) and
  `TestRulesMediaMigrationDefaults` (`./xenobot/db/migrations`: the Phase 12 columns take their zero defaults, the migration's
  statements run twice without error and `greeted_members` holds one row per member; PostgreSQL only, it skips locally) and
  `TestImportGreetingsOmittedBlocks` (`./xenobot/db/backup`: a greetings import whose payload omits `welcome_settings` or
  `goodbye_settings` imports and writes the three NOT NULL switch columns as false, because `importGreetings` fills a missing
  block with an empty one; without it the nil embedded block inserts NULL and PostgreSQL answers SQLSTATE 23502).
  The Phase 13 guarantees are `TestChatRequirementsSettings` (`./xenobot/db/memberreq`: the action CHECKs refuse 5 and -1
  with SQLSTATE 23514, column-targeted upserts of two rules at once never clobber each other, a Go 0 and `false` are
  written), `TestRequirementHoldClaimConcurrent` (of 16 concurrent claims of one `(chat_id, user_id)` exactly one wins, and of
  16 concurrent reclaims of one stale pending hold exactly one wins) and `TestRequirementHolds` (the take, restore, clean and
  clear semantics); all three also run on SQLite in `make test`, and `xenobot/db/memberreq/testmain_test.go` migrates both models.
  `TestOrphanMuteHolds` and `TestOrphanMuteHoldClaimConcurrent` (MRD-01) hold the orphan mute listing and its claim (of 16
  concurrent claims of one hold exactly one wins); both also run on SQLite.
  `TestChatRequirementsSettings` covers every rule column (the photo and channel since Phase 14, the AI rule since Phase 15:
  eight in all, CHECKs refusing 5 and -1 on every rule's column, writes of different rules never clobbering each other, an
  old row or previous-build cached value reading the new rules off). The Phase 14 guarantee is `TestMemberRequirementLookupMigrationDefaults`
  (`./xenobot/db/migrations`: the migration's statements run twice without error, a row with only `chat_id` reads both new
  columns 0, both named constraints exist in `pg_constraint`, a direct update to 5 fails with SQLSTATE 23514 naming the
  constraint; PostgreSQL only, it skips locally; `TestMemberRequirementLookupMigrationStatements` is its database-free half
  and runs in `make test`).
  The Phase 15 guarantee is `TestMemberRequirementAIMigrationDefaults` (`./xenobot/db/migrations`: the statement runs twice
  without error, a row with only `chat_id` reads the new column 0, the named constraint `chk_chat_requirements_ai` exists, a
  direct update to 5 fails with SQLSTATE 23514 naming it; PostgreSQL only, it skips locally;
  `TestMemberRequirementAIMigrationStatements` is its database-free half and runs in `make test`), and
  `TestChatRequirementsSettings` now covers eight columns (the AI rule included).
  The Phase 16 guarantees are `TestScheduleKeepsEarliest` (`./xenobot/db/deletion`: scheduling one `(chat, message)` again keeps
  the earliest `delete_at` with the table-qualified `LEAST`, also under concurrent callers) and `TestClaimBatchOneWinner`
  (`./xenobot/db/deletion`: eight concurrent `ClaimDue` callers each win a disjoint set of rows and drain the queue exactly
  once), both of which also run on SQLite in `make test`, and `TestScheduledDeletionMigrationDefaults`
  (`./xenobot/db/migrations`: the statements run twice without error, a row with only its required columns reads pending, an
  empty token, 0 attempts and no claim time, the named constraints refuse a delay of 86401, a duplicate `(chat, message)`, a
  state of `x` and negative attempts, and the due index keeps its pending predicate; PostgreSQL only, it skips locally;
  `TestScheduledDeletionMigrationStatements` is its database-free half and runs in `make test`).
  The review fixes added three more names to the list, all in `./xenobot/db/deletion` and all also run on SQLite in `make test`:
  `TestReleaseStaleClaims` (a counted release sets `delete_at` to the caller's retry time and drops the row at its third
  counted failure, an uncounted one leaves `delete_at` alone), `TestDeleteRules` (`RemoveRule` drops that exact kind's pending
  rows in the same transaction) and `TestApplyJoinLeftRule` (Keep and `/cleanservice off` drop the pending joined and left rows,
  by exact kind and never an acting row, another kind or another chat).
  Phase 17 adds four names, all in `./xenobot/db/deletion` and all also run on SQLite in `make test`:
  `TestScheduleBatchKeepsEarliest` (a batch keeps the earliest time under concurrent callers, and never rewrites kind or
  sent time), `TestScheduleBatchDuplicateKey` (one call naming one key several times writes one row, the Go dedupe PostgreSQL
  needs), `TestCountPending` (the bounded exact count) and `TestDropPendingMessage` (one pending row by chat, message and kind).
  The Phase 19 guarantee is `TestBlacklistActionValuesOnPostgres` (`./xenobot/db/migrations`: on a chain-built database
  `UPDATE blacklists SET action = v` succeeds for warn, mute, kick, ban and none and fails with SQLSTATE 23514 for any other
  value, and exactly one CHECK references the column (by `pg_constraint.conkey`, so the check of `action_secs` is not counted), `chk_blacklist_action`; PostgreSQL only, it skips locally;
  `TestBlacklistActionMigrationStatements` is its database-free half and runs in `make test`).
  The warn mode guarantee (quick task 261116-wh3) is `TestWarnModeCheckOnPostgres` (`./xenobot/db/migrations`: on a chain-built
  database `warns_settings.warn_mode` accepts NULL, the empty mode and the five modes and refuses any other value with SQLSTATE
  23514, and exactly one CHECK references the column (by `conkey`, so the check of `warn_mode_secs` is not counted), `chk_warn_mode`; PostgreSQL only, it skips locally;
  `TestWarnModeCheckMigrationStatements` is its database-free half and runs in `make test`).
  The Phase 20 guarantees are `TestChatConversationSettings` (`./xenobot/db/chatconv`: column-targeted upserts that never
  clobber each other, a Go false written, the two checks refusing values outside the stored ones; it also runs on SQLite
  in `make test`) and `TestChatConversationMigrationDefaults` (`./xenobot/db/migrations`: the statement runs twice, a row with
  only `chat_id` reads off, anthropic, 0, and both named checks refuse with SQLSTATE 23514; PostgreSQL only, it skips
  locally; `TestChatConversationMigrationStatements` is its database-free half). Quick 261125-0iq adds
  `TestChatConversationLogMigrationDefaults` (`./xenobot/db/migrations`: the two statements run twice, a row with only
  `chat_id` reads `log_enabled` false and `judge_to` 0, and `chk_chat_conversations_judge_to` refuses 3 with SQLSTATE 23514;
  PostgreSQL only; `TestChatConversationLogMigrationStatements` is its database-free half).
  The forward blocklist guarantees (quick task 261113-tjj) are `TestStaffForwardBlockConstraints` (`./xenobot/db/staff`: the
  unique key, `chk_staff_forward_blocks_source` and `chk_staff_forward_block_action` refuse a duplicate, a non-negative
  source and an action outside the five; it also runs on SQLite in `make test`) and `TestStaffForwardBlockMigrationDefaults`
  (`./xenobot/db/migrations`: the statements run twice without error, a row with only its required columns reads the defaults,
  the three named constraints refuse with SQLSTATE 23505 and 23514; PostgreSQL only, it skips locally;
  `TestStaffForwardBlockMigrationStatements` is its database-free half and runs in `make test`).
  The event messages guarantees (Phase 21) are `TestEventMessagesUpsert` (`./xenobot/db/eventmsg`: writers of different
  columns of one key leave both values, one row per `(chat_id, event, dest)`, chats and events stay apart; it also runs on
  SQLite in `make test`) and `TestChatEventMessagesMigrationDefaults` (`./xenobot/db/migrations`: the statement runs twice
  without error, a row with only its key reads every zero default, a second row of the key fails with SQLSTATE 23505;
  PostgreSQL only, it skips locally; `TestChatEventMessagesMigrationStatements` is its database-free half and runs in
  `make test`).
  The private copies guarantees (Phase 22) are two subtests of `TestEventMessagesUpsert` (`pm default under concurrent
  writers`: concurrent text, media and buttons writes of one fresh `pm` key leave one row with every part and `silent`
  true; `options writers never clobber`: concurrent `SetPMDetails` and `SetPMLog` leave one options row with both on) and
  `TestEventMessageOptionsMigrationDefaults` (`./xenobot/db/migrations`: the statement runs twice without error, a row with
  only its chat reads both options false, `updated_by` 0 and a time, a second row of the chat fails with SQLSTATE 23505
  naming `pk_chat_event_message_options`; PostgreSQL only, it skips locally;
  `TestEventMessageOptionsMigrationStatements` is its database-free half and runs in `make test`). `TestEventMessagesPM`
  (`./xenobot/db/eventmsg`, SQLite in `make test`) holds the rest of the storage: `pm` is a destination, `Resolve` with no row
  reads a private copy off and a group message not silent, a part written alone never switches a copy on, the options are
  read with the messages under one key that both option writers drop, and a failed options read is an error.
  The timed punishment guarantees (Phase 26) are `TestTimedPunishmentMigrationDefaults` (`./xenobot/db/migrations`: the three
  statements run twice without error, a row with only its required columns reads each duration 0, the three named checks exist, and
  31622401 is refused with SQLSTATE 23514 naming the check while 31622400 is accepted; PostgreSQL only, it skips locally;
  `TestTimedPunishmentMigrationStatements` is its database-free half and runs in `make test`) and `TestSetWarnModeDuration`
  (`./xenobot/db/warns`: the mode and its seconds stored in one upsert with the limit kept, the two-argument wrapper storing 0, a limit
  write and a mode write never clobbering each other, and each write dropping `warn_settings:<chat>`; it also runs on SQLite in
  `make test`). The warn expiry guarantees (plan 26-06) are `TestWarnExpiryMigrationDefaults` (`./xenobot/db/migrations`: the two
  statements run twice without error, rows with only their required columns read 0 and `[]`, exactly one check, found by `conkey`, is on
  `warn_expiry_days` and it is `chk_warns_settings_expiry`, and 366 is refused with SQLSTATE 23514 naming it while 365 is accepted;
  PostgreSQL only, it skips locally; `TestWarnExpiryMigrationStatements` is its database-free half and runs in `make test`) and
  `TestWarnExpiryWrites` (`./xenobot/db/warns`: one time per warn, an old warn dropped at the next write with expiry on and never with it
  off, the newest counted warn removed, the reset's answer, eight concurrent warns of one member keeping one count each, the expiry
  upsert writing only its column and dropping the key, and the counted read after a moved clock; it also runs on SQLite in `make test`).
  The escalation ladder guarantees (plan 26-08) are `TestEscalationMigrationDefaults` (`./xenobot/db/migrations`: the two statements
  run twice without error, a ladder row with only `chat_id` reads off, no steps and 30 days, an offence row with only its key reads 0
  and 0, the named checks refuse a step action of `warn`, step seconds of 31622401 and -1, a forget period of 0 and 366 and a count of
  -1 with SQLSTATE 23514 naming the check, and a second row of either key fails with 23505; PostgreSQL only, it skips locally;
  `TestEscalationMigrationStatements` is its database-free half and runs in `make test`), `TestEscalationSettings`
  (`./xenobot/db/escalation`: a read of a chat with no row creates nothing, writers of different steps never clobber each other, five
  concurrent step writers on PostgreSQL, the step and forget checks in Go and in the table, every write dropping the key and
  `GetFresh` bypassing the cache), `TestOffenceCountRules` (the same-offence window, the forget period, members and chats counted
  apart, `ClearOffences` and the refused calls) and `TestOffenceCountConcurrent` (sixteen offences of one member at one instant
  count once and leave one row; its case is registered on PostgreSQL only, because SQLite answers "database is locked" to a
  concurrent writer). `TestEscalationSettings` and `TestOffenceCountRules` also run on SQLite in `make test`.
  The pattern is anchored with `$`, so list the real top-level test function names and add the test's package to the
  target. Add a test there when a new guarantee rests on a partial unique index, a `CHECK` or a conditional update.
- In CI, keep the migration-chain step before `make test-rest`; its `schema_migrations` rows back the checksum test.
- CI does not run `make test` as one job. `test-rest` runs every package but `xenobot/modules` (with the migration chain,
  the PostgreSQL integrity tests, the captcha page script tests and `make test-shard-check`), four `test-shard` jobs
  run `xenobot/modules` split by `scripts/test_shard.sh` (its top-level tests sorted by name and dealt out round-robin, so
  each test runs in exactly one shard), and `test` merges their coverage (`make coverage-merge`) and applies the 78%
  threshold. A shard runs in its own process, so a test that only passed because an earlier test in the package left
  state behind fails there: fix the test, never the split. `make test-shard-check` fails when the script's list differs
  from `go test -list`. To change the number of shards, edit the matrix in `ci.yml` and the `SHARDS=` it passes.
  The release workflow does not run tests; it requires a successful CI run of the tagged commit.
- The settings menu tests share one toolkit, `xenobot/modules/settings_env_test.go` (`newSettingsEnv`, `newSettingsEnvWith`
  with `RealLocale`, `openMenu`, `press`, `pressRaw`, `pressPrivate`, `pressNoMessage`, `sendIn`, `sendPrivate`, `edits`,
  `lastEdit`, `answerCount`, `settingsButtonByMarker`, `settingsButtonFields`): page tests call it by name and do not edit
  it. The message editor adds `xenobot/modules/settings_edit_env_test.go` on top of it (`newSettingsEditEnv`, `editCleanup`,
  `settingsEditAdminJSON`, `listEditAdmin`, `settingsEditStored`, `settingsEditRulesStored`, `openEditPage`,
  `openEditPagePrivate`) and its families `TestSettingsEdit*`, `TestSettingsParityGreeting*`, `TestSettingsDriftGreetings`
  and `TestSettingsAuthorityParityGreetings` (`settings_edit_test.go`), plus `TestSettingsEditSet*`,
  `TestSettingsEditCancel*`, `TestSettingsEditRemove*` and `TestSettingsAuthorityParityEdit` (`settings_edit_actions_test.go`:
  the wait, Remove, their parity with the commands and the rights). The typed-reply door adds `TestSettingsEditTyped*`,
  `TestSettingsEditDoor*` and `TestSettingsEditAlbum*` (`settings_input_door_test.go`, `settings_input_media_test.go`:
  the door's order, the album gate, the media and buttons parts and `TestSettingsEditWholeMessageParity`), the previews
  `TestSettingsEditPreview*` and `TestSettingsEditFullPreview` (`settings_edit_preview_test.go`), the pure check
  `TestSettingsEditCheck*` (`settings_edit_check_test.go`), the store `settings_input_test.go` and the switch grid with
  Greet once (`settings_edit_switch_test.go`: `TestSettingsEditOnceSwitch`, `TestSettingsEditSwitchGrid`,
  `TestSettingsDriftOnce` and `TestSettingsAuthorityOnce`, which decides over the four owner worlds exactly as the press
  door of `TestSettingsGateAllDoors`; `editCleanup` also deletes the chats' `greeted_members` rows), and Media under text
  on Welcome and Goodbye in the same file (`TestSettingsEditMediaBelowSwitch`, `TestSettingsEditMediaBelowEligibility`,
  `TestSettingsEditMediaBelowStalePress`, `TestSettingsEditMediaBelowStoredOnIgnored`, `TestSettingsParityMediaBelow` (the
  press and `applyWelcomeMediaBelow` leave the same row and cache state, there being no command to compare with),
  `TestSettingsDriftMediaBelow` and `TestSettingsAuthorityMediaBelow`). The test files are
  `settings_edit_*_test.go` and `settings_input*_test.go`; the typed reply is the sixth door of `TestSettingsGateAllDoors`.
  `TestSettingsEditScreensFitEveryLocale` (`settings_edit_screens_test.go`, whose `settingsEditScreens` builds every
  non-page editor screen and is also what `TestSettingsStaffPrivacy` renders) holds them to 3800 UTF-16 units and 64-byte
  buttons with a 64-rune title. It draws the editor page in every state under the longest notice and every notice once over
  the fullest state, because a notice is spliced in whole and changes neither the body nor the keyboard, so the longest
  pair is the worst case; `TestSettingsStaffPrivacy` draws its own editor sweep the same way. `RealLocale` installs the real locale files through `i18n.OverrideManagerLanguagesForTest`, because the test binary
  has no locale manager of its own. `OverrideManagerForTest` and `OverrideManagerLanguagesForTest` keep one manager per distinct
  set of YAML texts (a SHA-256 of the codes and texts) and install it again on a repeat, and `withStaffLocale` builds its
  marker locale once per binary, because parsing the locale files costs about a second under `-race` and `xenobot/modules`
  does it in hundreds of tests; a manager is never changed after its parse, so reusing it proves the same.
  `xenobot/i18n/settings_locale_test.go` keeps a limits table that must cover exactly the
  `settings_` keys of the locale files, so a plan that adds a key adds its row.
- Run the settings tests with `go test -tags testtools -race -count=1 -run '^(TestSettings|TestLoadSettings)' ./xenobot/modules ./xenobot/i18n`.
  Page tests add page-prefixed helpers in their own files (`settings_<page>_test.go`). Every setting the menu changes
  has a parity test (`TestSettingsParity*`: the menu press and the command leave the same stored row and the same
  cache), a drift test (`TestSettingsDrift*`: the page reads what the command reads) and an authority-parity test
  (`TestSettingsAuthorityParity*`: the menu refuses what the command refuses, with the right the control declares),
  and every page has a worst-case callback test (`TestSettings*CallbackBytes`, 64 bytes) and a length test in all 8
  languages (`TestSettings*PageFitsEveryLocale`); a new setting in the menu adds all of them. `TestSettingsStaffPrivacy`
  guards D-21 and D-32 (a group menu, and a private menu of an admin who is not the creator, never name the Staff Group), `TestSettingsHelpFitsOneMessage` holds `settings_help_msg`
  to one Telegram message in every language, and `TestLoadSettingsRegistersHelp` guards the `/help` entry. No settings
  guarantee rests on PostgreSQL (no migration, no partial index, no `CHECK`), so nothing of the menu joins
  `make test-postgres-integrity`. The hub, the owner gate and the Main grid have their own families:
  `TestSettingsHub*` (list, paging, pick, Groups), `TestSettingsAccess*`, `TestSettingsGate*`, `TestSettingsOwnerState*`,
  `TestSettingsMain*` (`TestSettingsMainGrid`, `TestSettingsMainPageFitsEveryLocale`: 3800 UTF-16 units and the button
  limits with a 64-rune title in every language) and `TestAdminIndex*`; `TestSettingsLabelLengths`
  (`xenobot/i18n/settings_locale_test.go`) holds the two-column limits (a grid button at most 20 code points, the Groups
  button 18) in code points. The Access controls have no command, so they carry `TestSettingsDriftAccess` and
  `TestSettingsOwnerAuthorityAccess` instead of a parity test, and `TestSettingsAccessAcrossReplicas` proves the fresh
  read across two replicas (a flip on one is seen by the very next press on the other, a memoised owner never hides a
  flip to ON, D-12).
  The tests that read the real Main's shape compare it with three constants in `settings_main_test.go`
  (`settingsMainShapeGroup`, `settingsMainShapePrivate`, `settingsMainOwnerRows`), so a plan that registers a page edits only
  those; the hand-built subtests of `TestSettingsMainGrid` keep their own literals. Since Phase 18 the "every control of the
  other pages still accepts tg and st alike" subtest of `TestSettingsControlActionAllowList` skips a control that declares an
  `Actions` list whose `Validate` accepts `v=1` (the Warnings limit and the later toggles: each is `st` or `tg` only by the
  UI-SPEC and has its own forged-press test) and still checks every other control.
  The Member requirements page has `TestSettingsMreq*` (`TestSettingsMreqOpensFromMain`, `TestSettingsMreqMainState`,
  `TestSettingsMreqSwitches`, `TestSettingsMreqRuleScreen`, `TestSettingsControlActionAllowList`,
  `TestSettingsMreqRowBudget`, `TestSettingsMreqPageFitsEveryLocale`, `TestSettingsMreqCallbackBytes`),
  `TestApplyMemberReqAction`, `TestSettingsDriftMreq` and `TestSettingsAuthorityMreq` (`settings_mreq_test.go`) and
  `TestSettingsMreqCard` (`settings_mreq_card_test.go`: the card's four exits, the demotion between the taps, the stale
  cache and the forged `my` fields; the AI rule's card expects its own consequence keys). Phase 15's page families are
  `TestSettingsMreqAIStatus` and `TestSettingsMreqAIGate` (`settings_mreq_ai_test.go`), with the helpers
  `withAINotConfigured(t, how)` (no key, or the switch off) and `withAIConfigured(t)`, which put `config.AppConfig` back in
  `t.Cleanup`: the Phase 13 and 14 page tests that open the AI screen and expect its usual shape (`TestSettingsMreqRuleScreen`,
  `TestSettingsMreqCard`, the basic-group screens) say `withAIConfigured` because the test process has no key. The module harness carries both Phase
  13 tables (`ChatRequirements`, `ChatRequirementHold` in the `AutoMigrate` list of `test_harness_test.go`), and
  `settingsCleanup` deletes their rows of its chats and the `member_requirements` cache key.
  The watcher families are `TestMemberReqWatcher*`, `TestMemberReqPassCache`, `TestMemberReqCleanEndsWarnHold`,
  `TestMemberReqOnePunishmentAcrossReplicas` (a mute at once across three processes; the warn variant judges its first
  message alone, because on the SQLite of this suite a concurrent writer makes the warn module's read-then-write transaction
  fail with "database is locked" where PostgreSQL waits), `TestMemberReqRunnerSheds` and `TestShutdownWaitsForMemberReqJobs`
  (`memberreq_watch_test.go`, `shutdown_drains_test.go`). `newMemberReqEnv` turns the enforcement switch on through
  `withMemberReqLive`, which restores the previous value in `t.Cleanup`; a test that uses it never calls `t.Parallel`. A test
  that calls `StopMemberReqJobs` restores the runner with `restoreMemberReqRunner` (the drain sets the draining flag and
  cancels the root context for good), and `memberReqCleanup` deletes the `xenobot:memberreq:*` keys of its chats, the pass keys
  included. `mreqReplica` builds a second bot process over the same database and Redis, `mreqSend` and `mreqSendAt` run a
  message through the dispatcher (the settings environment's `send` stamps 1970), and the test environment waits for
  `memberReqJobs` before its cleanups run. The delete and cap families are `TestMemberReqDeleteMessages`,
  `TestMemberReqDeleteDuringPause`, `TestMemberReqCapPausesPunishments` and `TestMemberReqCapWithoutRedis`
  (`memberreq_delete_test.go`, `memberreq_limits_test.go`): they prime the admin cache with `mreqAdminList` or empty it with
  `mreqNoAdminList`, simulate a promotion with `mreqPromote` (the fake's administrator list plus
  `cache.InvalidateAdminCache`, as the promotion's own update does), drop the chat's admin cache entry in `t.Cleanup`, stop
  the minute clock with `mreqFixedClock` (a swap of `raidNow`) so a window never straddles a minute, and restore
  `memberReqCapPerMinute` and `memberReqRedisClient` with `mreqSwap`.
  The review fix pass added `TestMemberReqMuteNeverReplacesRestriction` and `TestMemberReqJoinNeverReplacesRestriction`
  (CR-01, `memberreq_enforce_test.go`, `memberreq_join_test.go`; `mreqRestrictedBySomeoneElse` sets a restricted member
  record), `TestMemberReqEnforceReadsSettingsAfterLookup` and `TestMemberReqJoinReadsSettingsAgain` (WR-02: a case built
  from an old snapshot, then the stored row changed, or `memberReqSettingsLookup` swapped), `TestMemberReqWarnRecovery`
  (WR-01: `memberReqMarkHold` and `memberReqMarkRetryWait` swapped, the Redis note, `memberReqApplyWarn` wrapped to return
  the reset's error) and `TestMemberReqRejoinResetsPendingMuteHold` (WR-03, `mreqPendingMuteHold`).
  The Phase 13 families in one place. Every `TestMemberReq*` test of `xenobot/modules` lives in a `memberreq_*_test.go` file
  (rules and corpus, the executor, the watcher, the join and the captcha guard, the rejoin reset, the notices, the limits,
  the deletes, the failures and the "I fixed it" button: `TestMemberReqFixedUnmutes`, `TestMemberReqFixedRefusals`,
  `TestMemberReqFixedNeverLifts`, `TestMemberReqFixedDuringLockdown`, `TestMemberReqFixedHeldWelcome`,
  `TestMemberReqEnforcementLive`); `TestMemberReqLocaleKeys` is in `xenobot/i18n`; `TestApplyWarn` (`warns_apply_test.go`) is the
  warn extraction's own test; `TestChatRequirementsSettings`, `TestRequirementHoldClaimConcurrent` and `TestRequirementHolds`
  are in `xenobot/db/memberreq`. The toolkit is `xenobot/modules/memberreq_env_test.go`, the `memberReqEnv` type on top of the settings environment:
  `newMemberReqEnv` (and `newMemberReqEnvWith`), `withMemberReqLive`, `mreqMember` (a member with the names a test asks for),
  `mreqSend`, `mreqReplica`, `mreqPressFixed` and `memberReqCleanup`. Its hygiene rule, which CI needs because all of
  `xenobot/modules` runs in one PostgreSQL database in source order: every member comes from `uniqueLinkOwnerID()` and every
  chat from `uniqueModuleChatID()`, and `t.Cleanup` deletes the members' `users` rows and `user` cache keys, the rows of
  both Phase 13 tables, their warns, the `member_requirements` settings key, the approvals keys and the `xenobot:memberreq:*`
  keys, then calls `ResetLocalForTest`. The size and privacy sweep is `TestMemberReqScreensFitEveryLocale` (every notice,
  every "I fixed it" answer at 200 code points and the two notices that button edits in, in all 8 languages, none naming the
  chat, the Staff Group or the admin who set the rule) and the Phase 13 part of `TestSettingsStaffPrivacy` (page `m`, eight rule
  screens and twenty-four cards in every language, and a private run by an administrator who is not the creator through the page,
  a rule screen, a Mute card and its Yes and both switches). `TestMemberRequirementsStayOutOfBackup` (`xenobot/db/backup`,
  SQLite, so not in the PostgreSQL list) proves that neither `chat_requirements` nor `chat_requirement_holds` is exported,
  imported or reset, and since Phase 14 that the export file names no requirement column or table and a reset leaves the
  photo and channel columns as they were.
- Phase 14 (the photo and channel rules) test families, all in `xenobot/modules` unless a package is named, each in a file of its
  own prefix: `TestMemberReqPhotoRule`, `TestMemberReqLinkedChannel`, `TestMemberReqChannelRule`,
  `TestMemberReqChannelBreachNeedsBotAdmin`, `TestMemberReqBotStatusClassifier` and the `TestMemberReqLookup*` family
  (`memberreq_lookup_test.go`, `memberreq_lookup_enforce_test.go`: the flights, the pacer, the cache keys, punishments,
  unanswerable shapes, order, the cap and one punishment across replicas); the watcher's `TestMemberReqWatcherLookup*` and
  `TestMemberReqPassCacheWithLookups` and the held path's `TestMemberReqLookupHeldPath` and `TestMemberReqHeldRelease*`;
  the notices' `TestMemberReqNoticePhotoRemedy` and `TestMemberReqStillBrokenText`; "I fixed it" with lookups
  `TestMemberReqFixedApproved`, `TestMemberReqFixedLookups` and `TestMemberReqChannelInert`; the page's
  `TestSettingsMreqChannelStatus`, `TestSettingsMreqOpenCost`, `TestSettingsMreqBasicGroup`,
  `TestSettingsMreqChannelRefusal` and `TestSettingsMreqForgedFields`; the shutdown's `TestShutdownEndsMemberReqLookups`; the
  key hygiene `TestMemberReqNoProfileInReworkedKeys`; and the cross-cutting three of plan 14-11
  (`memberreq_lookup_budget_test.go`): `TestMemberReqPacersAreIndependent` (a 30 s block on one pacer's keys sheds the other
  entries' lookups or leaves them alone at all four entries: the job, the join entry, "I fixed it" and the page, and a lookup
  block delays no notice or removal), `TestMemberReqLookupLogsCarryIDsOnly` (a logrus hook at debug level over every failure
  shape of the photo, channel, bot status, held release, status reader and gate paths, plus a real `gotgbot.BaseBotClient`
  over a failing transport and over a server that refuses with a description: no file ID, name, title, description, notice
  text or bot credential in any line, and a recovered flight panic is one line naming no ID) and
  `TestMemberReqLookupAlertsFitEveryLocale` (the refused-press alert, built by `settingsMreqNoLinkAlert` as the gate sends it,
  and `mreq_fixed_check_failed`, at most 200 code points in 8 languages, naming no ID, Staff Group or member). The closing
  plan 14-12 adds `TestMemberReqLookupEndToEnd` (`memberreq_lookup_e2e_test.go`): the owner's page press and card Yes, the real
  dispatcher, the executor and the "I fixed it" button for both rules, including the cases that must punish nobody (the bot not
  an administrator, the group unlinked); the group's `getChat` answered by the lookup fake carries no `permissions`, so a channel
  unmute is asserted against `defaultUnmutePermissions()` and a photo one, whose group `getChat` the base fake answers, against
  `lockdownSnapshotPermissions`.
  `TestSettingsStaffPrivacy` also renders the page and every rule screen under every channel status (unread, ok, notadmin,
  nolink, unknown) and in a basic group, Main with every rule on and both alerts, and runs a private and a group-menu Phase 14
  run of an administrator who is not the creator over a linked channel whose title and ID the fake knows and a held member
  whose name it knows; none may name the Staff Group, the channel, the member or a count. The lookup toolkit is
  `xenobot/modules/memberreq_lookup_fake_test.go`: `mreqLookupFake` wraps the shared lockdown fake and answers
  `getUserProfilePhotos`, the group's `getChat` (its linked channel) and `getChatMember` of a channel from an
  `mreqLookupState` (scripted errors, holds, null bodies, a photo file ID, a channel title), `mreqInstallLookupFake` installs
  it, `mreqChannel` links a fresh channel and registers its ID (`settingsMreqLinkChannel` does it for a plain settings
  environment), `withFastLookupPacer` swaps in a 1 ms lookup pacer and `mreqLookupCleanup` deletes what a lookup
  test wrote. Its hygiene: fresh IDs from `uniqueLinkOwnerID()` and `uniqueModuleChatID()`; a channel is registered as a chat
  ID with `memberReqCleanup` (`mreqChannel` does it) so its `sub:`, `lc:` and `ba:` keys go, and `xenobot:memberreq:photo:<user>`
  is deleted by `mreqLookupCleanup`; the singleflight group and the lookup pacer are package globals, so a test that swaps
  one restores it in `t.Cleanup` (`withFastLookupPacer`, `mreqSwap`); a flight a test holds open with `hold` or `holdKey` is
  released in `t.Cleanup`; a test that calls `StopMemberReqJobs` also calls `restoreMemberReqRunner`; a test that runs many
  goroutines uses Mute or Kick and never Warn (the warn module's SQLite transaction); a test that joins, rejoins or sends with
  a date takes the date before the message and at least 2 s apart; and a test never `t.Skip`s (CI's
  `scripts/check_test_results` fails on an unexpected skip, so a case that cannot run in a menu kind is not registered
  there). The locale files now hold 464 `settings_` keys and 31 `mreq_` keys, each `settings_` key one row of the limits table
  of `xenobot/i18n/settings_locale_test.go` (Phase 19 plan 19-02 added two, `settings_state_private_only` and `settings_entries_group_note`, and plan 19-03 seven for the Blacklist page in task 1, three for its delete card in task 2 and seven for its action screen in task 3, and plan 19-04 nine for the typed add in task 1 and seven (the wait-ended note, the five part words and the no-addable-word refusal) in task 2; the typed add's tests are `TestSettingsListDoor*` (`settings_list_door_test.go`: one step, refusals, authority with the live bot classification, replaced waits, expiry, Cancel, albums, no Redis), `TestSettingsParityBlacklistAdd` and the typed column of `TestSettingsAuthorityParityBlacklist` (`settings_blacklist_test.go`); the list toolkit is `settings_list_env_test.go`: `newSettingsListEnv`, `settingsListSeedBlacklist`, `settingsListCleanup`, `settingsListOpenPrivate`, `settingsListSentinel`; plan 19-06 adds four keys, rows 11 to 14 of the UI-SPEC (the step line, the closed step-1 prompt, the blank-entry refusal and the content limits), and `withTestSettingsList(t, def)`, which installs a test-only list page over the registries by saving the entries of its key, its list table and its action codes and replacing them, restoring every one in `t.Cleanup` (never `registerSettingsPage`, which panics on a duplicate key, so a test page may reuse key `i` or `e` before or after the real page exists); the two-step engine is proved on such a page, `settingsListTestTwoStepDef` with key `i` and codes `zg zx zy za zc`, by `TestSettingsListTwoStepFlow` and `TestSettingsListTwoStepBranches` (`settings_list_twostep_test.go`: every step-1 refusal including U+3000 alone, a `Check` error, the Add gate, the `q` guard, a poll, a `Check` that now refuses, a taken and a failed `Apply`, an album, Add at step 2, expiry and `/cancel`); plan 19-07 adds the Filters page's 14 keys, rows 40 to 53 of the UI-SPEC (the page name, the list page, the Add button, both prompts, the key line, the two refusals, the delete card and the two notices; the keys are read through table fields and `settingsListExtraKeys`, so `TestSettingsListKeysExist` and the limits rows are their guard) and the tests `TestSettingsFiltersOpens`, `TestSettingsFiltersDelete` (`settings_filters_test.go`), `TestSettingsListDoorTwoStep`, `TestSettingsListDoorTwoStepRefusals` and `TestSettingsListDoorTwoStepCap` (`settings_list_door_test.go`) on the toolkit `newSettingsFiltersFlow`, `settingsFiltersOwner` (a live creator, so `can_change_info` holds) and `settingsListSeedFilters`; plan 19-09 adds the Notes page's 14 keys, rows 54 to 67 of the UI-SPEC, 11 in task 1 and the refusal, delete card and removed notice in task 2, read through table fields and `settingsListExtraKeys`, and the tests `TestSettingsNotesOpens`, `TestSettingsListDoorTwoStepNotes`, `TestSettingsNotesDelete` and `TestSettingsListDoorNotesRefusals` in `settings_notes_test.go` on `newSettingsNotesFlow`, which wraps the Filters flow, and `settingsListSeedNotes`) and each `mreq_` key one row of `memberReqLocaleLimits`. Phase 18 added 55 `settings_`
  keys (four of them, the Warnings page's, in plan 18-01 and 51 in plan 18-02: the six page names, three Main state words,
  the Warnings, Switches, Language, Log channel and Anonymous admins lines, and the Locks intro, two state words and 22 lock
  names), each one row of `settingsLocaleLimits` (`settings_sw_ai_unavailable` also in `settingsAlertKeys`, being the alert of
  a stale On press). The page names, the four log category names and the 22 lock names are read through table fields that
  `make check-translations` cannot see, so the limits table, `TestSettingsLabelLengths` (the page cells, every lock name with
  🔒 and 🔓, every category with ✅ and ❌, each file's own Language cell `language_flag` plus `language_name` plain and marked,
  the four full-width toggles with the longer state word at most 40, and the two Main state words with their largest count)
  and, from plan 18-11, `TestSettingsLocksKeysExist` are their guard. Phase 16 added 57
  `settings_` keys (rows 1 to 57 of the Deletion page: `settings_page_del`, `settings_state_del_on` and 55 `settings_del_`
  keys), each one row of `settingsLocaleLimits`, with label-length groups in `TestSettingsLabelLengths` for the page name,
  the two section names, the twelve service and five bot names (rendered with each of the three state icons, at most 20)
  and the choice labels Keep, Delete now and the six delays, and `settings_del_hint_punish_auto` in `memberReqQuotingKeys`
  (it quotes the words of `mreq_btn_fixed`). The names, covers and hints of the rows of `deletionServiceRows` and
  `deletionBotRows` are read through the table fields `NameKey`, `DescKey` and `HintKey`, which `make check-translations`
  cannot see: `TestDeletionKindKeysExist` (`xenobot/modules`, `deletion_kinds_locale_test.go`) proves every one of them, the two
  section names and the delay words translate in all 8 languages. Phase 17 added 18 `settings_` keys (the Member messages
  section: its name and list intro, three row names, three descriptions, four hints, two state words, three delay labels
  and the card `settings_del_confirm_self`) and changed the text of `settings_del_intro`, each new key with a row of
  `settingsLocaleLimits`, the section and row names (rendered with each state icon and the section's 💬, at most 20) and
  the choice labels On, 30 s, 5 min and 15 min in `TestSettingsLabelLengths`; the member rows' keys are read through table
  fields that `make check-translations` cannot see, so `TestDeletionKindKeysExist` (extended in plan 17-09) and the limits
  table are their guard. Phase 15's ten keys
  (eight `settings_`, two `mreq_`) were added before the table row that reads them: `mreq_rule_ai` is read
  through the table field `PhraseKey` and `mreq_remedy_ai` by the notice builder through a key held in a variable, which
  `make check-translations` cannot see, so the two limits tables and `TestMemberReqLocaleKeys` are their only guard. The 520 code point cap of the notices is a rendered
  check over the real translations (eight phrases, 66 code point name, the photo tail, the AI tail and both), not a sum
  of the ceilings, which at 636 no longer proves it. The two PostgreSQL facts of Phase 14 are `TestMemberRequirementLookupMigrationDefaults`
  (in the list above) and that the `xenobot/modules` harness does not run on PostgreSQL (its AutoMigrate fails on
  `uni_users_user_id` against the migration-built schema), so Phase 14's module tests run on SQLite.
- Phase 15 (the AI spam-name rule) test families, all in `xenobot/modules` unless a package is named. The toolkit is
  `memberreq_ai_fake_test.go` on top of the Phase 13 and 14 ones: `mreqInstallAIFake` starts the Anthropic stand-in (an
  `httptest` server driven by an `mreqAIState`: scripted steps `mreqAIProbability`, `mreqAIStatus`, `mreqAIHang`,
  `mreqAIGated`, `mreqAIDelayed`, `mreqAIDrop`, the recorded request bodies and the count) and points `memberReqAIEndpoint`
  and `memberReqAIHTTP` at it; `withAIConfigured` and `withAINotConfigured` set `config.AppConfig` and install a fresh
  breaker; `withAIGate` and `withAIBudgets` resize the gate and the three hourly budgets; `mreqAIMarkNew` records a member as
  joining the way the join entry does; `mreqAICleanup` deletes the verdict, baseline, marker and budget keys and installs an empty refusal latch (`memberReqAILatches`, restored by `mreqSwap`), so a test that latches a chat never leaves it latched for another; `mreqAIUnique`
  is a counter that names a member without the member's ID digits (the sweeps give a member `mreqAINameSentinel` plus the
  counter, so an ID and a name can each be looked for in a body or a log line), and `mreqAIStaticForbidden` with
  `mreqAIForbiddenOf` is the list of what no log line of an AI path may hold. Hygiene: fresh IDs from `uniqueLinkOwnerID()`
  and `uniqueModuleChatID()`; names that carry the member's ID (`mreqAIMember`) or a counter, so no two tests share a verdict
  key; `mreqAICleanup` in every test that judges; every swapped variable (the gate, the budgets, the endpoint, the HTTP
  client, `memberReqAICall`, the breaker, the latch, the join and flight budgets) restored in `t.Cleanup` through `mreqSwap`; a test that
  calls `StopMemberReqJobs` calls `restoreMemberReqRunner`; no real provider, no key, no `t.Skip` and no `t.Parallel`, and a
  test that runs many goroutines uses Mute or Kick and never Warn. The families by name: `TestMemberReqAIRule`,
  `TestMemberReqAIEnforcePunishes`, `TestMemberReqAINotConfigured`, `TestMemberReqAISparesExempt`,
  `TestMemberReqAILookupOrder`, `TestMemberReqAIUnanswerable`, `TestMemberReqAIBaseline`, `TestMemberReqAINewMember`,
  `TestMemberReqAIRename`, `TestMemberReqAICheckOnJoinOff`, `TestMemberReqAIMarkerSurvivesLongHold`,
  `TestMemberReqAIBudget`, `TestMemberReqAIGate`, `TestMemberReqAIFlight`, `TestMemberReqAIBreaker`, `TestMemberReqAILatch`,
  `TestMemberReqWatcherAILatch`, `TestMemberReqAIEstablishedMemberIgnoresCachedBreach`,
  `TestMemberReqAIUnknownDefers`, `TestMemberReqAINamesChangedDuringLookup`, `TestMemberReqAIVerdictCache`,
  `TestMemberReqWatcherAI`, `TestMemberReqWatcherAIBurst`, `TestMemberReqPassCacheWithAI`, `TestMemberReqHeldReleaseAI`,
  `TestMemberReqNoticeAIRemedy`, `TestMemberReqFixedAI`, `TestSettingsMreqAIStatus` and `TestSettingsMreqAIGate`; the
  cross-cutting sweeps of plan 15-10 are `TestShutdownEndsMemberReqAI` (the drain, above), `TestMemberReqAIJoinBudget` (the
  join returns at `memberReqLookupJoinBudget` while the flight finishes and caches, the first message then judges from the
  cache, a photo lookup that spends the budget leaves the AI row unasked, a hung job never delays the update),
  `TestMemberReqAIRequestIsMinimal` (the body is exactly the fixed shape, the three canonical names and
  `claude.NamesInstruction`: no title, message, chat or user ID, no field beyond the shape, the key in its header alone),
  `TestMemberReqAIPacersAreIndependent` (a block on the lookup pacer's keys leaves the AI call alone, a burst of name checks
  writes no key of `xenobot:memberreq:pace:*` or `xenobot:memberreq:lkp:pace:*`, a saturated gate delays no name-rule punishment
  or notice), and the extended `TestMemberReqLookupLogsCarryIDsOnly` (every provider and guard failure shape on the job,
  join, held release and button paths, a transport error and a recovered flight panic: no name, names hash, verdict key,
  probability, instruction fragment or key in any line, and each expected status or error type must appear) and
  `TestMemberReqLookupAlertsFitEveryLocale` (the refused punishing AI press built with `settingsMreqUnconfiguredText`, at
  most 200 code points in 8 languages). The closing plan 15-11 adds `TestMemberReqAIEndToEnd` (`memberreq_ai_e2e_test.go`), the
  vertical slice through the real dispatcher with only Telegram and the provider faked: the owner sets the AI rule to Mute
  from the page (the AI cell, Mute, the card's Yes), a joiner rated 0.97 is muted once with one notice that ends with the AI
  remedy and carries the button (a second delivery of the join punishes nobody again), the member renames and taps the
  button and is freed by one provider call for the new string, an established member is recorded with no call and judged
  when they rename (a Warn with the remedy, released by a rename back), approved members and administrators are never
  judged, the AI not configured (no key, or `ENABLE_AISPAM` off) shows the page's AI line and the Off-only screen, refuses
  every punishing press and a forged Yes and welcomes joiners with no request, and a rejected key punishes nobody, pauses
  every group's checks until the clock passes the pause and a 500 at join leaves the marker so the first message is judged.
  The global log redactor (`logredact`,
  installed by `xenobot/config`'s `init`, so before a test hook) already replaces an Anthropic key in a line before the sweep
  sees it, which means the sweep cannot catch a key leak on its own (checked by mutation): the key is held by that
  redactor and `memberReqAILogFailure`'s own scrub, while the names and hashes have no such net and are held by the
  sweep alone.
- Phase 16 plan 09 (the closing plan) adds `xenobot/modules/deletion_e2e_test.go`: `TestDeletionEndToEnd` (the vertical slice
  through the real dispatcher with only Telegram faked: the owner's page presses, a title notice deleted now, a pin notice
  queued at its date plus N and deleted by `runDeletionCycle` only when `deletionNow` reaches it, the welcome, a manual `/ban`
  reply, a requirement Mute notice at the 24 hour cap moved to the tap plus the timer by the button, and a Warn notice, the
  joined and left coupling over `/cleanservice`, a bot that cannot delete, a Staff Group, a restart, two replicas and a 48 hour
  old row), `TestDeletionExcludedMessagesNeverScheduled` (a Staff Group card and summary, a lockdown alert copy, a captcha
  challenge and a log post, each through its real sender with every rule at its shortest delay: no row and no delete request,
  also after a worker cycle a day and a half later) and `TestDeletionLogsCarryIDsOnly` (a logrus hook over every failing seam
  and worker failure shape: no text, claim token or message ID). Its toolkit is `deletionE2E` (`newDeletionE2E`: the settings
  Deletion environment plus the member requirements toolkit plus a settable `deletionNow`; `deliver`, `command`, `pass`,
  `deleted`, `wantRow`, `replicaBot`) and `deletionShortestRules`. `TestSettingsStaffPrivacy` also renders the Deletion hub, both
  lists and all 17 row screens under every right line, with and without rules and with a failed write in 8 languages, and runs
  a private and a group menu of an administrator who is not the creator through the page (`settingsPrivacyPhase16Run`).
- Phase 16 plan 05 (scheduling the bot's own messages) test families: `TestScheduleBotMessage` and
  `TestScheduleBotMessageClampsDate` (the helper's table: nil, private, channel, no rule, latch, Staff Group, failed read,
  failed write, the date clamp), `TestBotWelcomeScheduled` and `TestBotGoodbyeScheduled` (`deletion_bot_test.go`, through the
  real dispatcher of `newDeletionEnv`), and `TestBotRulesScheduled`, `TestBotRulesPrivateNeverScheduled`,
  `TestBotManualPunishmentReplies`, `TestBotManualRepliesNotCovered` and `TestWarnThisUserSource`
  (`deletion_bot_sites_test.go`, on the `botSite` helper: a scripted `moduleBotClient` whose send answers carry the chat's
  own ID and type and the fixed clock's date, because the helper reads the chat from the answer). The shared staff fake gains
  `staffActionFake.sendDate` (nil means 1, so every earlier test is unchanged); the deletion environment sets it from
  `deletionNow()`, so no queued row lands in 1970.
- Phase 17 plan 10 (the Member messages page safeguards) adds `xenobot/modules/settings_deletion_member_safety_test.go`. The
  three rules have no command, so each carries an authority test and a drift test in place of a parity test:
  `TestSettingsAuthorityDeletionMember` (an administrator without `can_change_info` opens the section but every choice of
  `mc`, `me`, `ms` and the card's Yes is the `settings_no_change_info` alert with nothing written, the right is judged again at
  the Yes, a gated administrator is refused at the owner gate, the creator writes in both menu kinds),
  `TestSettingsDeletionMemberStaffGroup` (no Deletion cell in a Staff Group, every forged member press and `dy` is the
  invalid-request alert with no edit, no write and no read of the bot, an unreadable Staff Group row is the cannot-open edit,
  no refusal names the Staff Group), `TestSettingsDriftDeletionMember` (the page and the command wrapper, the edit handler and
  the self-destruct watcher through the real dispatcher on `newCommandDeletionEnv` plus `LoadMemberDeletion`, the batcher
  drained and restored, the admin cache primed: a rule set on the page acts at the next message, Off stops it, a rule written
  straight to the repository is drawn, a hand-written value a rule does not accept is Off on both sides, opening writes
  nothing) and `TestSettingsDeletionMemberStale` (a snapshot drawn before another admin's write, a card's absolute value, a
  press after the bot lost its right). `TestSettingsDeletionRightLine` and `TestSettingsDeletionCost` cover the member list,
  rows and card through `settingsDelScreens`; `TestSettingsStaffPrivacy` adds the `unlisted values` data set and
  `settingsPrivacyPhase17Run` (a private and a group-menu run of an administrator who is not the creator through the section
  and the card's Yes); `TestSettingsControlActionAllowList` refuses `tg` on `mc`, `me` and `ms`; `TestSettingsGateAllDoors`
  has a `deletion Yes` door (`dy` decides like every other door over the four owner worlds).
  `TestSettingsDeletionPhase16ScreensUnchanged` (`settings_deletion_golden_test.go`, plan 17-09) is a characterization of the
  Phase 16 screens whose digests are never re-recorded. Toolkit: `settingsDelEnv` and `settingsDelMenu` for the page,
  `commandDeletionEnv` (the e2e environment with the Processor wrapper), `drainMemberDeleteQueue` and
  `restoreMemberDeleteBatcher` for the batcher, `settingsDelDriftEnv`, `settingsDelDriftEdit` and `settingsDelDriftFlush` for
  the drift test.
- Phase 17 plan 11 (the closing plan) adds `xenobot/modules/member_deletion_e2e_test.go`: `TestMemberDeletionEndToEnd` (the whole
  phase through the real dispatcher with only Telegram and the clock faked, one environment per subtest: the owner sets
  Commands, Edited messages and Self-destruct from the page and each rule acts, an admin's and a member's command, an
  anonymous admin's command after the proof tap and with AnonAdmin on (D-34, it stays), the edit grace and every exemption,
  self-destruct with its pin drop and Off, "unknown never deletes" (D-33: a failed approvals read and a cold admin cache
  behind a 429), a bot that cannot delete (one refused call and one live check, then the shared latch), a Staff Group, and a
  restart with two replicas), `TestMemberDeletionExcludedMessages` (DEL-07 for the member rules: a Staff Group card and summary,
  a lockdown alert copy, a captcha challenge and a log post leave no row and no delete request, plus a file scan that no
  never-delete family names a member-deletion producer) and `TestMemberDeletionLogsCarryIDsOnly` (a logrus hook over every
  failing seam: no text, name, username, claim token or message ID). The other Phase 17 families, by file prefix:
  `TestBotCommand*`, `TestNoRawNewCommand`, `TestModulesRecordTheirCommands` and `TestNewDispatcherWrapsCommandDeletion` (the
  shim and the wrapper's wiring), `TestCommandDeletion*` and `TestCommandRepliesStayInsideTheHandler`
  (`command_deletion_*_test.go`, `command_replies_guard_test.go`), `TestMemberKind*` and `TestMemberRowPresetsMatchRuleDelays`,
  `TestMemberEdited*` and `TestMemberDeletionExemptTriState` (`member_edited_test.go`), `TestMemberSelfDestruct*`,
  `TestMemberContentMessageExcludesServiceFields` and `TestSelfDestructBusyGroup` (`member_selfdestruct_test.go`,
  `member_selfdestruct_busy_test.go`), `TestMemberSelfDestructBatcher*` and `TestShutdownEndsMemberDeletionBatcher`
  (`member_deletion_batcher_test.go`), `TestDeletionWorkerScreensSelfDestructOff` and `TestDeletionWorkerManyChats`
  (`deletion_worker_member_test.go`), `TestSettingsDeletionMember*` and the plan 10 safeguards above. A test that drives a
  member rule uses the `memberDeletionEnv` toolkit (`member_deletion_env_test.go`: `newMemberDeletionEnv`, `newSelfDestructEnv`), mints fresh member and chat IDs, drains
  the batcher with `drainMemberDeleteQueue` and restores it with `restoreMemberDeleteBatcher`, and never writes a member
  rule's stored value by hand except to prove that a value a rule does not accept is Off.
- Phase 18 AI spam switch tests (`aispam_legacy_request_test.go`, `aispam_settings_apply_test.go`, `xenobot/db/aispam/load_enabled_test.go`):
  `TestLegacyAISpamRequests` (the golden, chats from `-1009918001400`, recorded before the extraction and never
  re-recorded), `TestApplyAISpamEnabled`, `TestAISpamConfiguredMatchesCommand` and `TestLoadEnabledContext`. The Switches
  page tests configure the filter through `withAISpamConfigured(t)` and `withAISpamNotConfigured(t, how)` (the provider
  value empty, `aispamProviderValueEmpty`, or the global switch off, `aispamSwitchOff`), thin wrappers over
  `withAISpamTestConfig` that put `config.AppConfig` back in `t.Cleanup` and are never combined with `t.Parallel`; they
  are not the member-requirement helpers `withAIConfigured` and `withAINotConfigured`, which set the Anthropic key. The
  stand-in provider value is held in a constant named `...ProviderValue`, never one named with token, secret, password or
  key (gosec G101).
- Phase 18 test families (the six pages Warnings `n`, Locks `k`, Switches `t`, Language `u`, Log channel `o` and Anonymous
  admins `y`). Each page has its own files and names: `TestSettingsWarns*`, `TestSettingsSwitches*`, `TestSettingsLanguage*`,
  `TestSettingsLogChannel*`, `TestSettingsAnonAdmin*` and `TestSettingsLocks*`, and for each setting the three families
  every menu setting has, a parity test (`TestSettingsParity*`: the press and the command leave the same row and cache), a
  drift test (`TestSettingsDrift*`) and an authority-parity test (`TestSettingsAuthorityParity*`), plus the goldens of the
  commands the pages mirror, `TestLegacyWarnSettingsRequests`, `TestLegacyReportsRequests`, `TestLegacyAISpamRequests`,
  `TestLegacyAutoApproveRequests`, `TestLegacyLanguageRequests`, `TestLegacyLogCategoryRequests`,
  `TestLegacyAnonAdminRequests` and `TestLegacyLockRequests`, which record what each command sent and stored before its
  extraction into an apply function and are never re-recorded or weakened. Phase 19 adds `TestLegacyBlacklistRequests`
  (`blacklists_legacy_request_test.go`, chats from `-1009919001101`), `TestLegacyFilterRequests` (`filters_legacy_request_test.go`,
  chats from `-1009919001201`, the overwrite card's random token replaced by a fixed marker), `TestLegacyNoteRequests`
  (`notes_legacy_request_test.go`, chats from `-1009919001301`, the same marker) and every `TestLegacy*Requests` golden of Phase 19 joins
  that rule: committed alone before the production change, never re-recorded or weakened. The tests across the six pages are
  `TestSettingsMainPhase18` and the fifteen-cell subtest of `TestSettingsMainGrid` (`settings_main_test.go`: the final
  grid, one state line per page in order with their defaults (nineteen since plan 19-09), the unknown mark on a page whose read fails with every other line
  unchanged, no Telegram call of its own, no row written, the earlier pages' cells unchanged, and
  `settingsMainWorstState` extended to the longest Phase 18 state of each language), `settingsPrivacyPhase18Run` and the
  Phase 18 screens of `TestSettingsStaffPrivacy` (`settings_staff_privacy_test.go`: every screen of the six pages in 8
  languages and the six pages driven end to end in a group menu and in the private menu of an administrator who is not the
  creator, with permitted and refused presses, searched for the Staff Group, the log channel's title and ID and a member),
  and `settings_phase18_test.go`: `TestSettingsPhase18InStaffGroup` (no Phase 18 page is `Hidden`: in a Staff Group all six
  open and write like anywhere), `TestSettingsPhase18Codes` (page keys, action codes including `kg`, control keys and
  every control's allow-list through `settingsControlFieldsValid`), `TestSettingsPhase18ReadsCreateNothing` (opening Main
  and every page, both Locks pages included, on a chat with no rows leaves no row in the nine tables the readers touch,
  `settingsPhase18Tables`, in a group menu and in a private one) and `TestSettingsPhase18Cost` (Main makes no Telegram call
  of its own, the five pages without a right line cost the pipeline's calls only, Locks one more `getChatMember` of the bot,
  a press refused in step 1 only its answer, and the same with Redis down). A sweep over languages, titles, states and
  notices keeps the longest few of a notice or a right line and the full product only for what changes the keyboard,
  because a notice only adds its own length: the `xenobot/modules` binary is close to its time limit and every plan adds to it.
  A test that reads `config.AppConfig` (the enabled languages, the AI provider) sets what it needs and restores it in
  `t.Cleanup` (`settingsLangWithCodes`, `withAISpamNotConfigured`), and must pass both bare and with a full configuration.
  `TestSettingsPhase18EndToEnd` (`settings_phase18_e2e_test.go`, plan 18-14) is the phase's end-to-end proof that each page
  changes what the bot does and not only a stored row, through the real dispatcher with only Telegram faked, one environment
  per subtest on the toolkit `phase18E2E` (the Deletion settings environment, the module the subtest needs, `member`,
  `openPage`, `buttonFor`, `tap`, `post`, `report`, and counters of the fake's requests; every press is a real button of the
  drawn page). Its subtests: `warnings` (the limit 2 and Ban, Mute and Kick set from the page are applied by `/warn` at the
  limit and clear the warns, a hand-written `tban` applies nothing and keeps them), `locks` (a lock set on page 1 deletes a
  member's link and spares an administrator's and an approved member's, `/locks` lists `url` as the page shows it, unlocking
  stops it), `ai spam` (a stale On press and `/aispam on` refuse the same way for both causes and store nothing, available the
  page's On is what `aispam.IsAISpamEnabled` reads), `anonymous admins` (an anonymous admin's `/warn` gets the proof prompt
  and does not run with the mode off, a non-owner administrator's press changes nothing, the creator's press lifts the prompt),
  `language` (the next `/rules` in the group is in the language the page chose and the owner's own language is untouched),
  `log channel` (a report posts `#REPORT` only while its category is on and the page's change is audited with `#SETTINGS`
  only while that category is on), `reports` (`/report` and `/reports` follow the switch) and `auto approve` (a join request is
  approved once with the switch on and not with it off). The anonymous-admin subtest sets the bot's own record to one that can
  restrict, because a mode-on anonymous sender skips the cached admin list and the gates then read that record. The test adds
  about 4 seconds to the whole-package run.
- Phase 19 test families (the three list pages Blacklist `b`, Filters `i`, Notes `e`, one engine and three tables). The goldens
  `TestLegacyBlacklistRequests`, `TestLegacyFilterRequests` and `TestLegacyNoteRequests` were committed alone before each extraction
  and are never re-recorded; the apply functions have `TestApplyBlacklist*`, `TestApplyFilter*` and `TestApplyNote*`; each page has
  `TestSettings{Blacklist,Filters,Notes}*` and `TestSettingsList{Blacklist,Filters,Notes}*` (opens, delete, callback bytes, fit in 8
  languages, reads create nothing) with a parity, a drift and an authority-parity test per write (`TestSettingsParity*`,
  `TestSettingsDrift*`, `TestSettingsAuthorityParity*`); the engine is `TestSettingsList*` (`settings_list_test.go`,
  `settings_list_framework_test.go`: `TestSettingsPrivateOnlyPage`, `TestSettingsCardRowsTo`, `TestSettingsRightBotHalves`), the
  door's list branch `TestSettingsListDoor*` (`settings_list_door_test.go`) and the two-step add `TestSettingsListTwoStep*`
  (`settings_list_twostep_test.go`, on a test-only page installed by `withTestSettingsList`). The toolkit is
  `settings_list_env_test.go` (`newSettingsListEnv`, `settingsListCleanup`, the three seed helpers, `settingsListSentinel`).
  Plan 19-10 adds the cross-page sweeps. `settings_phase19_test.go`: `TestSettingsPhase19Codes` (the 19 page keys, the 17 list
  action codes written out beside the registry in both directions, each owned by one page and never a core code, every one refused
  in step 1 with `u` instead of `c`, with both and with an extra key, and the six-part table `(b,w) (i,k) (i,y) (e,n) (e,c) (v,s)`, the fourth table `v` joining in, quick task 261113-tjj),
  `TestSettingsMainPhase19` (the three lines `12`, `12/150`, `3` and `0`, `0/150`, `0`, the unknown mark on one failing count with
  every other line unchanged, `In private` in a group menu with no seam called, 11 owner rows and 10 for an administrator),
  `TestSettingsListReadsCreateNothing` (no row in `blacklists`, `filters`, `notes`, `notes_settings` or `chats` and no command cache
  key after opening Main and every list screen in both menus, and a failed read is the cannot-open edit),
  `TestSettingsListCost` (three counts in a private Main and none in a group Main, a list draw one list read and the pipeline's
  `getChatMember` and `getChat`, a group note no read, a step-1 refusal only its answer, a typed step one lookup of the sender, one
  `getChat` and at most one of the bot, and the same costs with Redis down with Add the alert) and `TestSettingsListSavedNoticeFits`
  (the Blacklist saved page at five-digit counts, the Filters and Notes saved pages and each page's longest refusals in 8 languages).
  `settings_list_privacy_test.go`: `TestSettingsListGroupMenuShowsNothing` (sentinels in all three lists, a group menu shows the
  group note only, the six page seams are never called and every list action is an invalid request with no lookup) and
  `TestSettingsListLogsCarryIDsOnly` (a debug-level logrus hook over every failing seam: each page read, the Filters Add count, each
  delete, the action set, the typed words, both typed steps of Filters and Notes, the wait store with a failing Redis and all 13
  failure paths of the ten apply functions `applyBlacklist{Add,Remove,RemoveByID,Action}`, `applyFilter{Add,Remove,RemoveByID}` and
  `applyNote{Add,Remove,RemoveByID}`: every failure logs the chat and no line holds a sentinel word, keyword, name or content).
  `TestSettingsStaffPrivacy` gains `settingsPrivacyPhase19Screens` (every screen of the three pages in 8 languages) and
  `settingsPrivacyPhase19Run` (an administrator who is not the creator, in a private and in a group menu), and
  `TestSettingsGateAllDoors` gains one column for the two list doors, the Blacklist delete Yes (`by`) and the Blacklist typed reply
  (the list branch of the door), built in one world per fixture to keep the test light, so a list door decides like every other
  door over the four owner worlds.
  Plan 19-11 adds the phase's end-to-end proof, `settings_phase19_e2e_test.go`: `TestSettingsPhase19EndToEnd` (about 2.4 s), one
  environment per subtest on the toolkit `phase19E2E` (the list settings environment with the Blacklists, Filters, Notes and Warns
  modules loaded and a live creator who works the private menu; `member`, `approvedMember`, `openList`, `tap`, `deleteEntry`,
  `typeInPrivate`, `post`, `deleted`, `warned`, `sentTo`). Every press is a real button of the page the bot drew and every typed step
  a private message through the real dispatcher, with only Telegram faked. Subtests: `blacklist` (a word added by Add and a typed
  message is deleted and warned once at a member's next message while an admin's and an approved member's stay, Delete only on the
  action screen deletes with no new warn, a page delete stops it), `filters` (two typed messages make the group-9 watcher answer a
  member with the stored reply and its button, and the page delete stops it), `notes` (the note is sent by `#name` and `/get`, and
  after the page delete `/get` answers `notes_does_not_exist` and `#name` sends nothing), `staff group` (the three pages open for a
  Staff Group's own private menu, name no Staff Group, and a word added there is acted on), `no redis` (Add is the alert while the
  list, the action and the delete Yes work and the watcher follows) and `two replicas` (a wait made on one replica is completed by a
  typed message on another, and after the local cache layer has expired the word is acted on there).
- The forward blocklist watcher's tests (quick task 261113-tjj, `xenobot/modules/staff_forwardblock_watch_test.go`) run the real
  dispatcher with `LoadStaff` through `newFwdWatchEnv` (the staff action environment with one linked group, the source listed
  and the action set; fresh IDs from `uniqueModuleChatID` and `uniqueLinkOwnerID`, `memberReqCleanup` and `staffCleanup` for
  the rows, `resetForwardBlockState` for the memo, latch and log gates, and `deletionNow` swapped for an `fwdClock`). Seams
  (`forwardBlockLinkLookup`, `forwardBlockFreshLink`, `forwardBlockRulesLookup`, `forwardBlockRecheck`) are swapped through
  `mreqSwap`; a subtest that fails must use its own `t` for the check helpers (`wantUntouched(t, ...)`), because the
  environment's `t` is the parent's. The families are `TestForwardBlockWatcher*`, `TestForwardBlockSourceOf`; keep a new case
  light, because `xenobot/modules` is near its CI time limit.
- The Blocked sources page's tests (quick task 261113-tjj, plan 3) run on `newSettingsFwdEnv` (`settings_fwdblock_test.go`): the list settings
  environment whose chat is a Staff Group made by a live creator (`env.owner`, `env.admin` a plain administrator the owner gate admits), the
  Staff commands loaded on its dispatcher so parity and drift tests run `/addfwdblock` and the others, the live resolver scripted through
  `fwdResolver`, and helpers `seed`, `stored`, `idOf`, `action`, `open`, `begin` (open and press Add), `command`, `otherStaffGroup` and
  `wantAlert`. A test that swaps the page's reads or its Staff Group gate uses `mreqSwap`; the page's tests never call `t.Skip`. The existing
  expected-set tests took only set edits: `TestSettingsPhase19Codes` ranges over four list pages (`settingsPhase19ListPages`) with seven more
  codes and the sixth part, the rights tables of `TestSettingsRightBotHalves` and `TestSettingsRightRefusalForParity` gain the tenth right,
  `TestSettingsMainGrid`'s end-to-end subtest leaves out a page whose `Hidden` says so for its chat, and `TestSettingsPhase18InStaffGroup` counts
  nineteen state lines for a Staff Group (Deletion hidden, Blocked sources shown).
- Phase 21 test families (the event messages: the send path, the editor's hooked definitions and the Messages page `h`). The golden
  `TestLegacyModerationRequests` (`moderation_legacy_request_test.go`, toolkit `newModerationGoldenSite` and `moderationTargetClient`) was
  recorded alone before any send site changed and is never re-recorded. The engine's `TestEventMessage*` (`TestEventMessageBanEndToEnd`,
  `TestRenderEventText`, `TestEventMessageCompose`, `TestEventMessageFallback`, `TestEventMessageAnonymousAdmin`,
  `TestEventMessageLogsCarryIDsOnly`, `TestEventMessageSites`, `TestEventMessageAfterAnonymousProof`, `TestEventMessageSilentVariants`) are in
  `event_message_test.go` and `event_message_sites_test.go` on the toolkit `event_message_env_test.go`. The editor's hooked definitions have
  `TestSettingsEditResolvedDefs` and `TestSettingsEditReservedButtons` (`settings_edit_resolved_test.go`, on the test page `qt` with codes
  `qs qr qc qv qf`). The page has `TestSettingsMessages*` (opens, Main state, group menu, Staff Group, Set, Remove, typed, Silent, previews,
  and plan 21-10's safeguards `TestSettingsMessagesCallbackBytes`, `TestSettingsMessagesPageFitsEveryLocale`, `TestSettingsMessagesForged`,
  `TestSettingsMessagesReadsCreateNothing`, `TestSettingsMessagesCost`, `TestSettingsMessagesLogsCarryIDsOnly`), and, because nothing on it
  has a command, `TestSettingsDriftMessages*` and `TestSettingsAuthorityMessages*` stand in for parity tests (toolkit
  `settings_messages_env_test.go`); `TestSettingsStaffPrivacy` renders every Messages screen in 8 languages through
  `settingsPrivacyPhase21Screens`. The repository has `TestEventMessages` and `TestEventMessagesUpsert` (`xenobot/db/eventmsg`), the migration
  `TestChatEventMessagesMigrationStatements` and `TestChatEventMessagesMigrationDefaults`, and backup `TestEventMessagesStayOutOfBackup`.
  `TestMessagesEndToEnd` (`messages_e2e_test.go`, plan 21-11, about 7 s) is the phase's end-to-end proof through the real dispatcher with
  only Telegram faked, one environment per subtest on the toolkit `messagesE2E` (`newMessagesE2E(t, real)`: the settings environment with
  the Bans and Mutes modules, the bot an administrator, a live creator who works the private menu, the environment's administrator who runs
  the commands, a 600 s `bot:punish_manual` timer, and the real locale files only when `real` is set; `member`, `openMain` (the
  `/start settings_<chat>` deep link), `openEvent` (Main, Messages, Admin actions and the event's cell, each a press of the drawn button),
  `setPart`, `setText`, `setBanMessage`, `command` (a reply to the member's message, on the base dispatcher or a replica's), `groupSends`,
  `queued`, `wantQueued`, `wantGolden`), whose wrapper `messagesE2EClient` answers a registered member's `getChat` as a private chat and a
  media send as a message of the chat it went to, so the placeholders have a name and the queue row its chat, and answers every send to a
  chat the test refused (`refuse`, plan 22-06) with that refusal and no request reaching the fake. Every page step is a press of
  a button the bot drew and every part a typed private message. Subtests: `owner sets a ban message` (text, photo and buttons from the page;
  the hub reads Custom; `/ban spam & co` bans, then posts one `sendPhoto` replying to the command with the filled, escaped caption and
  `{until}` empty, the Unban row then the Rules button, queued at its date plus 600 s), `previews` (Full preview reaches the owner alone,
  named as the member and the admin, with the sample reason and no Unban row), `timed` (`/tmute 30m` in a group whose zone is Asia/Tokyo
  fills `30 minutes` and the end in that zone), `refused` (a 400 on the photo: the ban first, then the refused photo, then the default,
  equal to `goldenModerationBanReason` with the member's ID and the command's message ID put in, and queued), `silent` (Silent on the kick
  screen; `/kick` acts and posts nothing; `/sban` and `/skick` stay silent), `remove` (the three Removes bring back the golden reply),
  `anonymous` (a proved anonymous `/ban` fills `{admin}` with `eventmsg_admin_anon` and never names the tapper), `rights` (without
  `can_change_info` the screen and Full preview work, Set, Remove and Silent are the `settings_no_change_info` alert with no edit, and a
  wait whose sender is demoted before the typed message stores nothing), `group menu` (In private on Main and the group note alone),
  `staff group` (no Messages cell, forged presses are the invalid request and write nothing), `no redis` (Set is the alert, the send path
  reads the stored text, Silent still works) and `two replicas` (a Silent press on one replica makes the other's next `/ban` post nothing,
  after that replica had cached the custom text). The `refused` and `remove` subtests use the real locales because they compare with the
  Ukrainian goldens; the others use the marker locale.
  Hygiene: fresh chat and user IDs (`uniqueModuleChatID`, `uniqueLinkOwnerID`, or the settings environment's), `eventMsgCleanup` or
  `settingsMsgCleanup` for the rows (the `chat_event_message_options` row included, since Phase 22) and the `event_messages` key, every
  swapped seam (`settingsMsgRead`, `eventMsgWrites`, `eventMessagesLookup`) restored through `mreqSwap`, no `t.Skip`, and light tests: the
  language sweeps run over pure renders, a dispatcher test uses one environment and the worst state.
- Phase 22 test families (the private copies of event messages): `TestEventPMEndToEnd`, `TestEventPMSpecs`, `TestEventPMDefaultTexts`
  and `TestEventPMComposition` (`event_message_pm_test.go`), `TestEventPMFailures`, `TestEventPMLimits`, `TestEventPMPacerIndependent`
  and `TestEventPMLogsCarryIDsOnly` (`event_message_pm_failures_test.go`), `TestEventPMDetails` (the button added after a blocked
  copy with the group message's rows kept, a custom group message's rows kept, nothing for the option off, a delivered copy, a
  Silent or failed group step, no username, no Redis, a refused custom copy whose default was delivered, 100 buttons and a capped
  copy, and a failed edit that changes nothing else) and `TestPMCopyDetailsDeepLink` (the punished person sees the stored copy and
  can open it again, anyone else, a forged payload, an unknown token, an unparsable record and a Redis error get the one neutral
  reply) in `event_message_pm_details_test.go` with the toolkit's `eventPMDetailsTokens`, `eventPMDetailsRecord` and
  `eventPMDetailsTokenOf`, `TestEventPMLogLine` (`event_message_pm_log_test.go`: one `#PM_COPY` post in the log channel for a blocked
  copy and the failed reason for a 5xx, nothing for the option off, a delivered copy, the admin category off, no log channel or a
  capped copy, one edit and one line with both options on, no copy text, reason or token in the line and the member's name only
  inside the mention; toolkit `eventPMLogLink`, `eventPMLogOn`, `eventPMLogPosts`, `eventPMLogWant`), the guard `TestPMCopyCallers` (`pm_copy_callers_test.go`)
  and `TestEventMsgLocaleKeys` (`xenobot/i18n`), and the page's `TestSettingsMessagesPMScreen`, `TestSettingsMessagesPMSwitch`,
  `TestSettingsMessagesPMTyped`, `TestSettingsDriftMessagesPM` and `TestSettingsAuthorityMessagesPM` (`settings_messages_pm_test.go`) and
  `TestSettingsMessagesPMPreview` and `TestSettingsMessagesPMStates` (`settings_messages_pm_preview_test.go`, with `settingsMsgSeedPM`, `settingsMsgPMPreviewSeen` and
  `settingsMsgPMPreviewContent`) and the hub's option toggle `TestSettingsMessagesPMOptions`, `TestSettingsDriftMessagesPMOptions` and
  `TestSettingsAuthorityMessagesPMOptions` (`settings_messages_pm_options_test.go`, with `settingsMsgOptionCases`, `settingsMsgOptionLine`, `settingsMsgOptionToggle`, `settingsMsgOptionEffect`,
  `settingsMsgStoredOptions` and `settingsMsgSendPathOptions`; a member's private sends answer a refusal through `messagesE2EClient.refuse`) (on the
  Messages page toolkit plus `settingsMsgStoredPM` and `settingsMsgOpenPM`; the `/ban` drift subtest runs on `newMessagesE2E` with
  `withFastPMCopyPacer` and waits with `waitEventPM`), on the toolkit `event_message_pm_env_test.go` (the PM copies bullet under Subsystem traps
  lists it). Hygiene: `newEventPMSite` registers `pmCopyJobs.wait` as its last cleanup, so a test that swaps a variable a job reads
  (`pmCopyNow`, `pmCopyAutoCapPerMinute`, `pmCopyRedisClient`) after it registers one more `t.Cleanup(pmCopyJobs.wait)` after the swap,
  because cleanups run last in, first out; a held job is released in `t.Cleanup` before that wait; the `xenobot:pmcopy:*` keys are removed by
  `eventPMCleanup`; and a test reads the recorded requests under the fake's lock (`eventPMAllCalls`, `eventPMCalls`), never through
  `callsFor("")`, which matches no method. The safeguards of plan 22-08 (`event_message_pm_safety_test.go`): `TestEventPMTextsFitEveryLocale`
  (every event's default private text with a 64-rune markup-heavy title, a 200-character reason, since Phase 23 a count and a limit of 100
  and the language's longest action word (since Phase 24 the delete word too), and an end for every event (since plan 24-03, which
  no longer reads the Messages page's timed flag, so a spec may exist before its page cell), with and
  without the unmute lockdown note, at most 4096 UTF-16 units with no unfilled placeholder in 8 languages; the log line of every outcome at
  most 1000 with a 64-rune markup-heavy name that appears once, escaped, only inside the mention; the Details label at most 20 code points,
  the neutral reply at most 120), `TestEventPMCost` (`/ban` with the copy off makes exactly the golden site's requests; with the copy on and
  its send held the handler returns with exactly those requests, a job still in flight, and one request reaches the member after the
  release) and `TestEventPMPrivacy` (a group linked to a Staff Group with a sentinel title, a second group of the same Staff Group: every
  default and custom private copy with every Welcome and event placeholder, the Details record and the log line in 8 languages, and every
  request of a blocked `/ban` with both options on and its Details view, name neither, and an anonymous admin's `{admin}` is never the
  tapper); `TestEventPMLogsCarryIDsOnly` also covers the Details record, a refused Details edit, the deep link's view, refused view and
  refusals (a Redis error names the opener's user ID, the only ID it has) and a refused log post (`eventPMRefuseLogClient`), with every
  Details token forbidden in a line; `TestSettingsStaffPrivacy` renders the private texts through `settingsPrivacyPhase22Screens` and runs
  `settingsPrivacyPhase22Run` (a private menu of an administrator who is not the creator through both options, the event screen, the private
  copy screen, a typed private text, the switch and a Full preview).
  `TestPMCopiesEndToEnd` (`pm_copies_e2e_test.go`, plan 22-09, about 7 s) is the phase's end-to-end proof through the real dispatcher with
  only Telegram faked, one environment per subtest on the toolkit `pmCopiesE2E` (`newPMCopiesE2E(t, real)`: Phase 21's `messagesE2E` with
  `withFastPMCopyPacer`, `eventPMCleanup` and every job awaited; `openPM`, `openHub`, `switchPM`, `tapOption`, `setPMPart`, `startDeepLink`,
  `privateSends`, `detailsEdits`, `logLines`, `linkLogChannel`, and `messagesE2EClient.allow`, which lets a refused member's sends through
  again once they started the bot). Every page step is a press of a button the bot drew and every part a typed private message.
  Subtests: `owner sets a private copy` (the typed text and the switch from the page, the hub's one private copy mark, `/ban spam <b>`
  posts the golden reply and then one private message with the filled, escaped text and no keyboard), `previews` (Full preview of the
  private copy reaches the owner alone, named as the member, with the sample reason), `default text` (`/tmute 30m` with nothing stored
  sends the default private text in the group's language, Spanish here, with the end in the group's zone), `not started` (a 403 member,
  Details and Log on from the hub: the group reply gains the Details button after the Unban row, one `#PM_COPY` line names the member, the
  member's real `/start pmcopy_<token>` shows the stored copy and another member's gets only `eventmsg_pm_details_none`), `refused custom`
  (a refused photo copy is replaced by the default private text once), `group silent` (a silent group event still sends the copy, and a
  blocked copy then adds no button and stores no record), `silent variants` (`/sban`, `/skick` send no copy), `rights` (without
  `can_change_info` the private copy screen and its Full preview work, while Set, Remove, the switch and both options are the
  `settings_no_change_info` alert with nothing stored, and a demoted sender's typed text stores nothing), `staff group action` (a staff
  `/ban` fan-out to a linked group whose ban copy is on bans and sends the target nothing), `two replicas` (the switch turned off on one
  replica stops the next copy on the other) and `no redis` (the switch and the option work, a manual copy is sent, a blocked copy adds no
  Details button). The `owner sets` and `default text` subtests use the real locales; the others the marker locale.
- Phase 23 test families (the warn, warn limit, flood, blacklist and forward blocklist messages). The golden
  `TestLegacyPunishmentNoticeRequests` (`punishment_notice_legacy_request_test.go`, one subtest per case, the constants `goldenNotice*`) was
  recorded alone, on the code before any of these send sites changed, and is never re-recorded or weakened: it pins the `sendMessage`
  request, the punishment call and the queue row of the warn (`/warn` with a reason and with the rules' button, `/dwarn`, `/swarn`, the
  blacklist's and the forward blocklist's warn actions), the warn limit at mute, kick, ban and an inert `tban`, the flood notice at mute,
  kick, ban, a banned sender chat and an inert `warn`, the blacklist notice at mute, kick, ban and a banned sender chat, and the forward
  blocklist notice at mute, kick and ban, in Ukrainian with the real locales. Its toolkit (`noticeGoldenTarget`, `noticeGoldenChannel`,
  `noticeGoldenClient`, `newNoticeGoldenSite`, which stores a 600 s rule of the case's kind and a 900 s rule of the other bot punishment kind,
  and the drivers `noticeGoldenWarn`, `noticeGoldenFlood`, `noticeGoldenBlacklist`, `noticeGoldenForwardBlock`) is reused by name and the
  file is never edited. `TestEventMessageWarn` (`event_message_auto_test.go`, plan 23-02) runs the warn site over `newNoticeGoldenSite`: a
  custom warn with a URL button is filled and escaped with the Remove warn row last and queued under `bot:punish_manual`, the blacklist's
  warn reads `{admin}` as "an admin" under `bot:punish_auto`, a Silent warn stores the warn and posts nothing, and a refused custom warn is
  followed by exactly the golden default (toolkit `eventMsgStoreWarn`, `eventMsgWarnCustom`, `eventMsgWarnRemoveRow`).
  `TestEventActionWords` is a pure sweep over the 8 languages with the real locales: each action word and the flood reason
  is the translated, non-empty, plain text of its key, the four words differ, and an inert action has no word.
  `TestAutoEventDefaults` (pure: the real locales once and an in-memory recording client, no database) sends each of the
  four default builders' text and options through `SendMessage` to chat 0 (`autoDefaultRequest`, with the warn's and the
  warn limit's reply added as their site adds it) and compares the request byte for byte with the 18 goldens of the warn,
  the warn limit, the flood, the blacklist and the forward blocklist notices.
  `TestSettingsMessagesAutoFamily` (`settings_messages_auto_test.go`, plan 23-03) drives the Automatic family through the real private
  menu, one `newSettingsMsgEnv` per subtest: the hub's bold 🤖 section with its Default lines and rows `[2 1 1 2]`, the list `a=hl&t=a`
  with five cells and rows `[2 2 1 2]` (since plan 24-04: seven lines, the AI spam notice reading Off, rows `[2 1 1 1 2]`, seven cells and
  rows `[2 2 2 1 2]`), each event screen with the family's hint, its part rows and its Silent toggle (the AI spam notice's Notice line and
  toggle); a typed text on
  the warn stored on its group row and read Custom on the hub; the flood's Silent press stored and read Silent; and, with the real
  locales, Full preview of the default warn limit (the presser's mention, 3/3 and the sample reason, no keyboard) and of a stored
  flood text (the translated mute word, 6/5 and the flood reason, no bot row), with nothing sent to the group. The page's earlier
  families cover both families through `settingsMsgScreens`, whose expected widths follow the table (`settingsMsgFamilyWidths`; since
  plan 23-05 every event of both families must have a private copy spec, so every event screen carries its private copy row, and
  `settingsMsgEveryPMOn` and `TestSettingsMessagesCallbackBytes` fail on an event without one).
  `TestEventMessageWarnLimit`, `TestEventMessageFlood`, `TestEventMessageBlacklist` and `TestEventMessageForwardBlock`
  (`event_message_auto_sites_test.go`, plan 23-04) run the four other sites, one `newNoticeGoldenSite` per subtest (one
  `newFwdWatchEnv` for the real forward through the watcher): each custom message is checked for its exact text, keyboard
  rows, reply parameters and queue kind, the punishment call comes before the notice (`eventMsgAutoPunishedFirst`), and
  the inert warn mode, the inert flood action, nothing stored and a refused custom flood message each equal their golden
  (toolkit `eventMsgAutoWarnSettings`, `eventMsgAutoSilent`, `eventMsgAutoCustom`, `eventMsgAutoGolden`,
  `eventMsgAutoFlood`, a flood driver with a topic, `eventMsgAutoRow`, `eventMsgAutoDeleted`).
  `TestEventPMAutoEvents` and `TestEventPMAutoCap` (`event_message_pm_auto_test.go`, plan 23-05) run the five events' private copies
  through their real sites on `newEventPMAutoSite` (`newNoticeGoldenSite` with miniredis, a fast private copy pacer and the Phase 22
  `eventPMTestClient`), the copy switched on and nothing stored: `/warn` sends its default copy (1 of 3 and the reason line) even with
  the cap's Redis client taken away, the blacklist's warn sends its copy with Redis and none without (a rule-raised warn is capped, fail
  closed, while the warn is stored and posted), the flood, blacklist and forward blocklist copies follow the punishment and the group
  notice with the translated action word and the reason line, a sender chat's flood ban sends no copy (`pmCopySkipTarget` refuses its
  negative ID), and the forward blocklist's copy names neither a sentinel source nor a sentinel Staff Group. `TestEventPMAutoCap` mutes
  five blacklist offenders in one stopped minute with the cap at 2: every one is muted and gets a group notice, exactly two copies are
  sent, and a `/warn` in the same minute still sends its copy (toolkit `eventPMAutoDefault`, `eventPMAutoWant`, `eventPMAutoNone`,
  `eventPMAutoNoRedis`, `eventPMAutoOffender`). `TestEventPMDefaultTexts` gains the warn limit's default (3 of 3, the ban word, the reason
  line). `TestSettingsMessagesAutoPM` (`settings_messages_auto_test.go`) checks every Automatic event screen's private copy row and line
  and the warn's private copy screen with its switch Off and no row written.
  The page's safeguards over the Automatic family (plan 23-06): `settingsMsgValidPresses` holds a valid press of the list (`hl&t=a`)
  and of every code on the five events (`wn wl fl bl fb`), in the group message's and the private copy's (`d=p`) form, the private copy
  switch `hp` of every one included, so `TestSettingsMessagesForged` refuses every generated forged form of them in step 1 (with
  `settingsMsgAutoForged`: `hp` with `v=x`, `hq` with `v=2`, an unknown part, an extra key, `d=x` and a group menu's `hl`), and
  `TestSettingsMessagesReadsCreateNothing` and `TestSettingsMessagesCost` also open the Automatic list, the forward blocklist's event
  screen and its private copy screen. `TestSettingsAuthorityMessagesAuto` (`settings_messages_auto_test.go`, one environment): a typist
  demoted between Set on the forward blocklist's text and the typed message stores nothing; without `can_change_info` the Automatic list,
  the warn's screen, the forward blocklist's private copy screen and the warn's Full preview open, while Set (both forms), Silent and the
  private copy switch of all five events, Remove of a stored flood text and of a stored blacklist private text are each the
  `settings_no_change_info` alert with no edit, no wait and every row unchanged. `TestSettingsStaffPrivacy` gains
  `settingsPrivacyPhase23Run` (the Automatic list, the forward blocklist's event and private copy screens, a typed text, Silent and Full
  preview by an administrator who is not the creator, through the shared `settingsPrivacyMsgRunClean`).
  `TestEventMessageAutoLogsCarryIDsOnly` (`event_message_auto_safety_test.go`, plan 23-06) runs each of the five sites (`/warn`, the warn
  limit through `/warn`, the flood, the blacklist with a sentinel word, the forward blocklist) on its own `newNoticeGoldenSite` under a
  debug-level hook, once with the messages unreadable (the default and one Warn naming the chat and the event) and once with a stored
  photo message Telegram refuses (the default and one Warn naming the chat and the event): no line carries the stored text or caption,
  the file ID, the button's name or link, the typed reason, the matched word, the member's names or the fixed flood and forward blocklist
  reasons. `TestEventMessageAutoPrivacy` forwards a listed source into the linked group through the real watcher on `newFwdWatchEnv`,
  the Staff Group renamed and the forward's source titled with sentinels, both private copy options on, a log channel linked and the
  member refusing private messages (403), once with a custom group message and private copy using every placeholder and once with
  nothing stored: the member is muted once, the group notice, the Details edit and record and the `#PM_COPY` post exist, and no send
  or edit, the Details record read from Redis or any log line names either title or either chat ID. `TestEventPMTextsFitEveryLocale`
  already fills count 100, limit 100 and the longest action word for every spec since plan 23-05.
  `TestAutoMessagesEndToEnd` (`auto_messages_e2e_test.go`, plan 23-07, about 6 s) is the phase's end-to-end proof through the real
  dispatcher with only Telegram faked, one environment per subtest on the toolkit `autoMessagesE2E` (`newAutoMessagesE2E(t, real)`:
  Phase 22's `pmCopiesE2E` with `LoadWarns` and `LoadBlacklists` added (the settings environment already loads Antiflood), a 900 s
  `bot:punish_auto` timer beside the 600 s manual one, and the chat's blacklist and antiflood state removed; `autoMember` (a member named
  first and Lee with no username, the goldens' shape), `openAuto` and `openAutoPM` (Main, Messages, Automatic actions, the event's cell and
  its private copy screen, each a press of the drawn button), `setAutoPart`, `setAutoText`, `setAutoButton`, `switchAutoPM`, `memberSays`,
  `wantQueuedAs`, `wantPunishedFirst`, `flood`, `warnLimit`). The messages are set only on the page; the warn limit, antiflood and the
  blacklist word through their repositories. Subtests: `owner sets a warn message` (a typed text and a link button; the hub reads Custom;
  `/warn spam & co` posts the filled, escaped text with the custom row then the Remove warn row, queued under `bot:punish_manual`, and the
  admin's tap on the kept Remove warn removes the warn), `blacklist warn and warn limit` (the word on warn, the limit 2 on ban: the first
  word posts the custom warn with "an admin" under `bot:punish_auto`, the second bans first and then posts the custom warn limit with the
  ban word and 2/2), `flood` (limit 3 on mute with the burst deleted: four messages deleted, one mute, then the custom message with the
  Unmute row first, the mute word, 4/3 and the flood reason), `blacklist mute` (the message deleted, the member muted, the escaped reason),
  `forward blocklist` (on `newFwdWatchEnv`, stored through the repository: a real forward mutes once, the group text and the delivered
  private copy fill every placeholder and name neither the source nor the Staff Group), `nothing stored` (real locales: `/warn`, a
  blacklist mute and a flood mute equal `goldenNoticeWarnReason`, `goldenNoticeBlacklistMute` and `goldenNoticeFloodMute` with the case's
  IDs put in, each queued under its kind), `refused` (real locales: a custom flood photo refused with a 400 comes after the mute and is
  followed by the golden default once), `silent` (the warn's Silent and its private copy switched on from the page: `/warn` stores the
  warn, posts nothing and the member still receives the copy) and `pm copies and the cap` (the blacklist's and the warn's copies switched
  on from their private copy screens, the cap at 2 in a stopped minute: four offenders are muted with a notice each, exactly two copies
  are sent, and a `/warn` in the same minute still sends its copy).
- Phase 24 test families (the captcha, AI spam and member requirement notices). The golden `TestLegacyScreeningNoticeRequests`
  (`screening_notice_legacy_request_test.go`, one subtest per case, the constants `goldenScreen*`) was recorded alone, on the code
  before any of these send sites changed, and is never re-recorded or weakened: it pins the `sendMessage` request, the action call and
  the queue state of the captcha failure notice through `handleCaptchaTimeout` at kick, ban, mute and kick with two held messages (no
  queue row under either bot kind's rule: the notice deletes itself after 30 s in process), of the requirement notices through the
  executor (warn 1 of 3, the warn limit at kick, ban and mute, kick, ban, and mute with its "I fixed it" button, each queued under
  `bot:punish_auto` at 600 s and the mute at the 24 hour cap) and the requirement pause notice, and of aispam's breaker notice
  (`bot:punish_auto`, 600 s), plus aispam's delete verdict, which deletes the message and posts nothing in the group, in Ukrainian with
  the real locales. The requirement member, the hold and the chat are replaced by `<user>`, `<hold>` and `<chat>`. Its toolkit
  (`newScreenGoldenSite`, `newScreenGoldenMreqEnv`, `screenGoldenReqMember`, `screenGoldenTokens`, `screenGoldenCaptcha`,
  `screenGoldenWantAction`) is reused by name and the file is never edited. `TestEventMessageCaptcha`
  (`event_message_screening_test.go`, toolkit `eventMsgCaptchaSite`: the screening site with captcha on and every bot kind at
  60 s) holds the captcha site: a custom text through the timer and through a failed web check, the 30 second self-delete
  shortened through `captchaFailureNoticeLife`, nothing stored, a refused custom message and Silent. `TestEventMessageEngineHooks`
  (same file, toolkit `eventMsgHookSite`, `eventMsgHookReply`) holds the engine's Phase 24 hooks on a test-only site, and Phase
  23's `TestEventActionWords` sweeps the delete word and the captcha and AI spam reasons in 8 languages. `TestScreeningEventDefaults`
  (pure, real locales) compares `captchaFailureDefaultReply` with the four captcha goldens, `memberReqNoticeDefault` with the
  seven requirement goldens (the member and hold filled into `<user>` and `<hold>`), checks `aispamNoticeDefaultReply`, and
  holds `memberReqNoticeDefault`'s text equal to `memberReqNoticeText`'s for every notice kind over every mask of one, two and
  all eight rules; `TestMemberReqNoticeNoteFitsReserve` sweeps the worst note in 8 languages.
  `TestEventPMCaptcha` (`event_message_pm_screening_test.go`, plan 24-03, about 0.1 s, toolkit `newEventPMCaptchaSite`: the captcha
  site with miniredis, the fast private copy pacer, the stored title `Q&A <Group>` and the copy switched on, and
  `eventPMCaptchaFail`) holds the captcha's private copy through `handleCaptchaTimeout`: the default private text after the kick and
  the group notice, a member who blocked the bot (one attempted send, nothing else), and the cap (three members in one minute with the
  cap at 2: all kicked and noticed, two copies; a fourth in the next minute with no Redis: kicked and noticed, no copy). The captcha
  site is also `eventSite.Automatic`, so its copies are capped through `eventPMOffer.ByRule` as well as through the spec.
  `TestAISpamNotice` (`aispam_notice_test.go`, plan 24-06, about 1.5 s, toolkit `aispamNoticeEnv`: one aispam dispatcher per subtest
  over `newScreenGoldenSite` with the TypeSafe stand-in answering 0.95, miniredis, `withFastAISpamNoticePacer`, the fast private copy
  pacer, the private chat client and the AI burst trigger swapped off through `raidSettingsLookup`) holds the AI spam site: `off by
  default` (deleted, nothing posted or queued, no `xenobot:aispam:notice:*` key), `default on` (the default text in the deleted message's
  topic, no reply, a 600 s `bot:punish_auto` row), `custom`, `caps` (one member's second spam quiet; five more members, two more
  notices), `quiet failures` (no Redis client, the pacer blocked a minute ahead, a delete refused with a 403: no notice), `shutdown`
  (the pool cancelled right after the delete through `aispamNoticeCancelClient`: deleted, no notice, no cap spent; the pool restored
  with `restoreAISpamPool`) and `private copy` (the default `aispam` copy after the notice, and none for a capped second spam).
  `TestSettingsMessagesScreeningFamily` (`settings_messages_screening_test.go`, plan 24-04, about 2 s, one `newSettingsMsgEnv` per
  subtest, real presses of drawn buttons) drives the page side: `hub and lists` (the bold 🛂 section with four Default lines, the
  Automatic section's seven lines with the AI spam notice reading Off, rows `[2 1 1 1 2]`, the Member requirements list `[2 2 2]`, the
  Automatic list `[2 2 2 1 2]`), `requirement screens` (the `rm` screen's text and buttons parts with no media part, no Silent switch, its
  private copy row and hint, `rw` with its Silent switch, Set text drawing the prompt `Up to 3496`, a forged `hq` naming `rm` refused as an
  invalid request with nothing written), `ai notice` (the Notice line reading Off, the toggle's press storing Silent false on the aispam row,
  the hub then reading Default and Main counting it, a second press turning it off) and `previews` (real locales: a typed `rm` text whose
  Full preview is the text filled with the presser's mention and the sample rules followed by the requirements line and the photo remedy,
  with no keyboard; the captcha's default Full preview with the kick word and 2 removed messages; nothing sent to the group).
  `TestSettingsEditReservedText` (same file, pure) holds the reserve: a requirement text of 3496 units is accepted, 3497 refused with
  `settings_edit_refuse_too_long_filled` naming 3496, the prompt reads 3496, and the warn and the requirement mute's private copy keep 4096.
  The page's safeguards over the Phase 24 events (plan 24-07): `settingsMsgValidPresses` holds a valid press of the Member requirements
  list (`hl&t=r`), the failed captcha's screen and Full preview, the requirement mute's private copy screen, the AI spam notice's Notice
  switch (`hq&k=ai&v=0`), a requirement Set and the requirement ban's private copy switch, and `settingsMsgScreeningForged` the forms the
  generated ones do not make (the list and the captcha screen from a group menu, `he&k=rm&d=x`, a media part on `rw` (a private copy may carry media),
  `hq&k=rm&v=1`, `hq&k=ai&v=2`, `hp&k=rb&v=x`, `hf&k=cf` with an extra key), so `TestSettingsMessagesForged` refuses every one in
  step 1 with no member lookup; `TestSettingsMessagesReadsCreateNothing` and `TestSettingsMessagesCost` also open the Member requirements
  list, the `rm` screen and its private copy screen and the `ai` screen. `TestSettingsAuthorityMessagesScreening`
  (`settings_messages_screening_test.go`, one environment, about 0.05 s): a typist demoted between Set on the captcha's text and the typed
  message stores nothing; without `can_change_info` the Member requirements list, the `rm` screen and its Full preview and the `ai` screen
  open, while Set (both forms), Silent (or the AI spam notice's Notice switch, `v=0`), the private copy switch of the six events, Remove of
  a stored requirement kick text and of a stored captcha private text are each the `settings_no_change_info` alert with no edit, no wait
  and every row unchanged. `TestSettingsStaffPrivacy` gains `settingsPrivacyPhase24Run` (the Member requirements list, the `rm` event and
  private copy screens, the `ai` screen and its Notice press, a typed `rw` text and a Full preview of `cf` by an administrator who is not the
  creator, through `settingsPrivacyMsgRunClean`). The page catalog `settingsMsgScreens` already draws every screen of the three families
  (the `ai` screen with its notice on and off, the requirement screens empty and full) for the byte and length tests.
  `event_message_screening_safety_test.go` (plan 24-07, about 0.5 s) holds the sites' safety. `TestEventMessageScreeningLogsCarryIDsOnly`
  runs each site under a debug-level hook with a stored sentinel text, photo and button: the captcha (`eventMsgCaptchaSite`, a held message
  holding a sentinel) and the requirement kick (`newMreqEventEnv`) send the default after a failed read and after a refused custom message,
  each with one Warn naming the chat and the event; the AI spam notice (`newAISpamNoticeEnv`, turned on) posts nothing after a failed read
  (an off-by-default event) and the default after a refused custom photo; no line carries the stored text, the file ID, the button, the
  held or spam message, the member's names, the captcha or AI reason or the rule phrase. `TestEventMessageScreeningPrivacy` runs one site
  per surface, custom and with nothing stored, each group linked to a Staff Group titled with a sentinel (`screenSafeLinkStaff`): the
  captcha with both private copy options on and the member refusing private messages (the notice, the Details edit and record and the
  `#PM_COPY` line exist), the AI spam notice and its private copy with the TypeSafe stand-in's category and model sentinels and a
  probability of 0.9731, and the requirement mute and its private copy for a member whose first name holds U+202E and U+200F and who has
  no username; no Telegram request, Details record or log line names the Staff Group, the provider, the model, the category or the
  probability, and no requirement request carries either control (the default mention's own isolate is by design). `/aispam`'s own
  `[AISpam] verdict` line is the operator's record of the verdict and keeps those details; it is the one line exempt, and the test
  requires it to carry the sentinel category, which proves the sentinel was in flight. `TestEventMessageMemberReqMuteWaitsOutRateLimit`
  closes the gap plan 24-05 left: a custom requirement mute notice the requirement pacer gives up on (four 429s) is sent again with the
  same custom text and its "I fixed it" row, and the mute is never lifted. `TestEventPMTextsFitEveryLocale` also measures each
  requirement event's default private text with the reason of all eight rule phrases.
  `TestScreeningMessagesEndToEnd` (`screening_messages_e2e_test.go`, plan 24-08, about 1 to 3 s) is the phase's end-to-end proof through
  the real dispatcher with only Telegram, Cloudflare's siteverify and TypeSafe faked, one environment per subtest on the toolkit
  `screeningMessagesE2E` (`newScreeningMessagesE2E(t, real)`: Phase 23's `autoMessagesE2E` with the Greetings and MemberRequirements
  modules on its dispatcher beside the settings environment's Captcha module, the requirement pacer fast, the enforcement switch on,
  every requirement job awaited and `captchaFailureNoticeLife` at 20 ms; `joiner`, `openScreening` and `setScreeningPart` and
  `setScreeningText` (each page step a press of the drawn button, each part a typed private message), `captchaOn`, `joinCaptcha` (a real
  `chat_member` join through the greetings module that meets the captcha), `expire` (the attempt's expiry moved into the past, then
  `expireCaptchaAttempt`), `joinAndFail`, `breakRule` (the last-name rule's punishment, then a plain message of a member without a last
  name), `aispamOn` (the TypeSafe stand-in answering spam, the notice pacer fast, the AI burst trigger off through `raidSettingsLookup`,
  `LoadAISpam`), `spam`, `turnstile` (the web captcha's runtime over the environment's bot and Redis with a Cloudflare stand-in whose every
  answer is a failed solve), `clock` (a settable deletion clock that also dates the fake's messages), `captchaGolden` and `reqGolden`).
  Subtests: `owner sets the captcha message` (a typed text, the hub reading Custom; the join's math challenge unchanged, the member's
  message held and deleted, the timeout kicks first and then posts the custom text with the kick word and 1, no reply and no queue row,
  deleted after its life), `web check` (a Turnstile join, a held message, a failed verify answered `failed` with `kick` and the custom text
  posted once; the same verify again replays the answer and posts nothing), `requirement mute` (no media part and no Silent switch; a
  typed text and a link button; the member is muted first, then the custom text, a blank line and the requirements line, with the link
  button then "I fixed it" and a 24 hour `bot:punish_auto` row; the member adds a last name and taps the kept button 20 minutes later:
  unmuted, the notice edited to the fix text with no keyboard and its row moved to the tap plus the timer), `requirement warn` (a custom
  text with `{reason}` followed by the requirements line, a 900 s row), `ai notice` (nothing stored: deleted, nothing posted, no
  `xenobot:aispam:notice:*` key; the drawn Notice switch turns it on; the member's next spam is deleted and noticed, the third inside five
  minutes deleted quietly, three other members' spam all deleted with two more notices, three in the stopped minute), `nothing stored`
  (real locales: a captcha kick, a requirement kick and a requirement mute equal `goldenScreenCaptchaKick`, `goldenScreenReqKick` and
  `goldenScreenReqMute` with the case's IDs put in, each with its queue state), `refused` (real locales: a custom captcha photo refused
  with a 400 comes after the kick and is followed by the golden default once) and `pm copies` (the requirement mute's private copy
  switched on from its private copy screen sends the default copy with the broken rule on the reason line; the captcha's copy on and the
  cap at 2 in a stopped minute: three joiners fail the captcha, all kicked and noticed, exactly two copies).
- Phase 25 test families (the lockdown messages). The golden `TestLegacyLockdownMessageRequests`
  (`lockdown_message_legacy_request_test.go`, one subtest per case, the constants `goldenLockdown*`) was recorded alone, on the code
  before any lockdown send site changed, and is never re-recorded or weakened: it pins the `sendMessage` request of the `/lockdown`
  success reply (all rights; a reason with markup and the delete and invite rights missing; after an anonymous admin's proof tap), of
  the automatic lockdown's public notice (join surge; flood without the delete right; AI burst without the invite right), of the
  cannot-lock warning's Staff Group and log channel copies and of the lift notice from `/unlockdown` (finished; a manual change and two
  joiners being unbanned), from the alert's Lift Confirm and from a private settings menu, and that a lift from a group menu posts
  nothing beyond the menu's edits, each with no deletion queue row although every rule of the group is at its shortest delay, in
  Ukrainian with the real locales. The chat and user IDs are replaced by `<chat>`, `<admin>`, `<tapper>`, `<staff>` and `<log>`
  (`lockdownGoldenTokens`). Its toolkit (`newLockdownGoldenEnv`, `newLockdownGoldenSettingsEnv`, `lockdownGoldenRequest`,
  `lockdownGoldenWant`, `lockdownGoldenWantSends`, `lockdownGoldenNoQueue`, `lockdownGoldenNoPrivate`, `lockdownGoldenSettingsButton`,
  `lockdownGoldenWantLifted`) is reused by name and the file is never edited. `TestEventMessageLockdownStart`
  (`event_message_lockdown_test.go`, plan 25-02, about 2 s, one lockdown environment per subtest with every deletion rule of the group
  at its shortest delay) holds the manual start's site through the real dispatcher: `custom` (a stored text with `{admin}`,
  `{chatname}`, `{reason}` and `{mention}`; `/lockdown raid & co` locks first, then one reply to the command with every value escaped
  and the approved-muted note after it; no queue row), `custom notes` (the bot without the delete and invite rights: the three notes in
  order), `silent` (the lockdown is active with the locked set, nothing is posted in the group, the next worker cycle posts the alert to
  the linked Staff Group), `refused` (real locales: a custom message refused with a 400 is followed by exactly `goldenLockdownStart`)
  and `anonymous` (after the proof tap `{admin}` reads "an admin" and `{mention}` and `{id}` name the bot, never the tapper).
  `TestLockdownEventDefaults` (same file, pure, real locales, uk) sends each default builder's text and options through the call its
  site's default makes on an in-memory recording client (`lockdownDefaultRequest`: `msg.Reply` for the command replies, `SendMessage`
  with the paced notice's options for the automatic notice and a button lift) and compares the request with the nine start,
  automatic and lift goldens by name through `lockdownGoldenWant`; it also holds that an unknown trigger kind builds nothing, that
  the defaults end with the very notes a custom text gets, and that `{percent}` fills 80 and renders empty at 0.
  `TestLockdownNoteFitsReserve` (pure, 8 languages) holds the worst notes to `lockdownNoteReserve`, which leaves at least 600 units
  of a 1024-unit caption. `TestEventEngineCallers` and its self-check `TestEventEngineCallersGuardFails`
  (`event_engine_callers_test.go`, about 0.6 s, a parse of the package's files) hold EVT-10 structurally: the exact caller map of the
  engine and of the `postLockdown*` adapters, and that no never-reach root can reach either (the Event messages bullet).
  `TestSettingsMessagesLockdownFamily` (`settings_messages_lockdown_test.go`, plan 25-03, about 1.7 s, one `newSettingsMsgEnv` per
  subtest, real presses of the drawn buttons and real typed messages) drives the Lockdown family through the private menu: `hub and
  list` (the bold 🚨 section after the Member requirements one and before the private copies, five Default lines, the hub
  `[2 2 1 1 2]` with the Lockdown cell second on its row, the list `[2 2 1 2]` with five cells and Back to the hub), `screens` (each
  lockdown event screen has the three part rows, its Silent switch, the hint `settings_msg_hint_lockdown`, no private copy line or
  row, `[1 1 1 1 1 2]` empty; Set text on `lj` writes the wait `hljg` and draws `Up to 3696`, 624 with a media item; a forged `he`
  with `d=p` on `ld` and `hp` on `lu` are the invalid request alert with nothing written), `typed and silent` (the live creator's
  typed text is stored on the `lockdown` group row and the hub reads Custom, a Silent press on `lu` stores Silent and the hub reads
  Silent, and the next `/lockdown raid & co` replies with the page's text filled and the approved-muted note) and `previews` (real
  locales: Full preview of a stored `{count} {window} {percent}: {reason}` on `lf` is `30 30 80: `, the flood's trigger sentence,
  a line break and the approved-muted note; Full preview of `lu` with nothing stored is the lift default naming the presser with no
  note; nothing is sent to the group). The page's earlier families cover the Lockdown family through `settingsMsgScreens`, where
  `settingsMsgFamilyPM` requires a private copy spec on every event of `m`, `a` and `r` and forbids one on every `l` event.
  `TestEventMessageLockdownAuto` (`event_message_lockdown_auto_test.go`, plan 25-04, about 2 s, one lockdown environment per subtest
  with every deletion rule of the group at its shortest delay, `raidFire` called directly except in `real surge`) holds the automatic
  notice's site: `join surge` (a stored `{count} joined in {window} s: {reason} ({admin}, {mention})`: the lock first, then one new
  message with no reply or topic, `15 joined in 60 s: `, the escaped trigger sentence, "an admin" and the bot's mention, then the
  approved-muted note; no queue row, nothing private), `flood notes` (`30/30/80`, then the approved-muted and no-delete notes),
  `ai burst notes` (the text, then the approved-muted and no-invite notes), `real surge` (fifteen self joins through the dispatcher post
  the custom notice once; more joins after the latch is dropped post nothing more), `silent` (a Silent `lockflood`: the lockdown is
  confirmed, nothing is posted in the group, the next worker cycle posts the alert to the linked Staff Group), `refused` (real locales:
  a custom message refused with a 400 is followed by exactly `goldenLockdownAutoJoinSurge`) and `drain` (the custom send held with
  `gateSends`: with `raidPostStopWait` at 20 ms `StopRaidPosts` reports not done, and done once the gate opens, with the custom notice
  posted).
  `TestEventMessageLockdownLift` (`event_message_lockdown_lift_test.go`, plan 25-05, about 2 s, one lockdown or settings environment
  per subtest with every deletion rule of the group at its shortest delay) holds the lift from every door: `command` (a stored
  `<b>{admin}</b> opened {chatname} ({mention})`: `/unlockdown` replies to the command with the filled, escaped text and no note; no
  queue row, nothing private), `command notes` (two banned joiners and a hand-changed permission set: the custom text, then the
  manual change line and the unbanning line with 2), `command refusal unchanged` (no lockdown: `lockdown_not_active` as before),
  `command silent` (no reply, the lift and the restore done), `alert button` (the custom notice as a new message after the card's
  edit; with the send held by `gateSends` the worker was already woken, D-23), `alert refused` (real locales: a refused custom
  notice is followed by exactly `goldenLockdownLiftAlert`), `private menu` (the custom notice once, after the page's redraw), `group
  menu custom` (the redraw with its notice, the wake, and the custom notice once as a new message), `group menu quiet` (Silent, and
  a refused custom message, post nothing beyond the menu) and `tally after silent` (a Silent lift that finishes inline with one kept
  joiner posts no notice and the tally as before).
  `TestLockdownMessagesLeaveOtherSurfacesAlone` and `TestLockdownEventsSendNoPrivateCopy` (`lockdown_message_surfaces_test.go`, plan
  25-06, about 1 s together) are the behavioural half of EVT-10, beside the structural `TestEventEngineCallers`. Their toolkit
  (`lockdownStoreEverySurfaceMessage`: each of the five lockdown events stored for each chat with the sentinel text
  `lockdownSurfaceSentinel` and a URL button labelled `lockdownSurfaceLabel`, Silent off, a private copy row with the sentinel
  switched on and both private copy options on; `lockdownWantNoSentinel` over the recorded requests, every parameter as
  `lockdownParamText` renders it; `lockdownWantNoPrivateSend`, no request with a positive `chat_id` or `from_chat_id`) drives the
  real dispatcher, the worker cycles and the real senders, and each case first proves it reached its surface. The first test's
  subtests: `lockdown flow` (one `banEnv` with a log channel: `/lockdown`, a joiner, the alert in the Staff Group and the log channel,
  a reminder made due with `ageAlert`, "Ban N recent joiners" through the alert's button with its card report and its
  `#LOCKDOWN_BAN` post, the alert's Lift Confirm, the alert copies closed and the tally: no request to the Staff Group or the log
  channel carries a sentinel, and in the group only the start reply and the lift notice do), `cannot lock` (the warning's two copies),
  `staff action` (a staff `/mute`'s card and summary), `captcha challenge` and `log post`. The second test's subtests: `no spec`
  (`eventPMSpecFor` and `eventPMWouldOffer` are false for the five keys with their pm rows on, while a ban's is true), `manual
  start`, `automatic start`, `lift by command` and `lift by button` (each posts its stored group message and sends nothing in
  private, edits no keyboard and posts no `#PM_COPY` line).
  The page's safeguards over the Lockdown family (plan 25-07): `settingsMsgValidPresses` holds a valid press of the Lockdown list
  (`hl&t=l`), the `ld` screen and Full preview, Set of the `lj` text, Remove of the `lf` media, Cancel of the `la` buttons, Preview of the
  `lu` text and the Silent switch of `lj` (`v=1`) and `lu` (`v=0`), and `settingsMsgLockdownForged` the forms the generated ones do not
  make (the list from a group menu, `he`, `hs`, `hv` and `hf` with `d=p`, `hp` on `lu` and `ld` with either target, `he&k=lu&d=x`,
  `hq&k=lf&v=2`), so `TestSettingsMessagesForged` refuses every one in step 1 with no member lookup; `TestSettingsMessagesReadsCreateNothing`
  and `TestSettingsMessagesCost` also open the Lockdown list and the `ld` screen. `TestSettingsAuthorityMessagesLockdown`
  (`settings_messages_lockdown_test.go`, one environment, about 0.05 s): a typist demoted between Set on the `lu` text and the typed message
  stores nothing; without `can_change_info` the Lockdown list, the `ld` screen and its Full preview open, while Set of the `lj` text, Remove
  of a stored `lf` text and Silent of `la` are each the `settings_no_change_info` alert with no edit, no wait and every row unchanged; an
  administrator the owner gate refuses is refused at the press (`settings_gate_owner_only`); the live creator's Set and typed `lj` text store
  the row. `TestSettingsDriftMessagesLockdown` (same file, one environment, about 0.1 s): a `lockdown` text stored through the repository
  is drawn by the `ld` screen with its length and counted Custom on the hub, a typed `ld` text and a Silent press on `la` are what the send
  path's cached `eventMessagesLookup` returns at once with no cache reset, the next `/lockdown raid & co` replies with the typed text filled
  and the approved-muted note, and opening every lockdown screen of another chat writes nothing. `TestSettingsStaffPrivacy` gains
  `settingsPrivacyPhase25Run` (the Lockdown list, the `lu` screen, a typed `lu` text, its Silent switch and its Full preview by an
  administrator who is not the creator of a group linked to a Staff Group, through `settingsPrivacyMsgRunClean`).
  `event_message_lockdown_safety_test.go` (plan 25-07, about 0.9 s) holds the lockdown sites' safety, one environment per case with the
  group titled and its administrator named with sentinels (`lockdownSafeRename`). `TestLockdownMessageLogsCarryIDsOnly` runs, under a
  debug-level hook and with a sentinel photo, caption and button stored (`lockdownSafeStore`), the manual start and the lift by command
  (`/lockdown` with a sentinel reason, then `/unlockdown`), the join surge and the alert's lift pressed in the Staff Group
  (`lockdownSafeAlertLift`), and a group menu's lift, once with the engine's read failing and once with each custom photo refused with a
  400: each failure leaves the engine's one Warn naming the chat ID and the event (a group menu's lift posts nothing, and its read-error
  line still says the default was sent, which carries IDs only and is accepted), the other sites send their default once, and no line
  carries the stored text or caption, the file ID, the button, the reason, the trigger sentence, the admin's name or the group's title.
  `TestLockdownMessagePrivacy` links the group to a Staff Group titled with a sentinel (`lockdownSafeLinkStaff`) and gives it a log channel
  known by a sentinel title (`lockdownSafeLogChannel`), stores a custom text with every placeholder (`lockdownSafeEveryPlaceholder`) and
  drives a join surge followed by the alert's Lift pressed in the Staff Group, and `/lockdown` followed by a group menu's lift: each custom
  message names the locked group's own title as `{chatname}`, and no request the bot made to the locked group names the Staff Group's title
  or ID or the log channel's title or ID.
  `TestLockdownMessagesEndToEnd` (`lockdown_messages_e2e_test.go`, plan 25-08, about 3 s) is the phase's end-to-end proof through the real
  dispatcher with only Telegram faked, one environment per subtest on the toolkit `lockdownMessagesE2E` (`newLockdownMessagesE2E(t, real)`:
  Phase 21's `messagesE2E` with the group linked to a Staff Group, a log channel with every category on, the raid settings removed, every
  deletion rule of the group at its shortest delay and the bot an administrator with every right; `openLockdownEvent` (Main, Messages,
  Lockdown and the event's cell, each a press of the drawn button), `setLockdownPart`, `setLockdownText`, `silence`, `lockCommand`,
  `wantLockdownReply`, `wantAutoNotice`, `wantNoPrivateSend`). Every message is set on the page, never through the repository. Subtests:
  `owner sets the manual start` (a typed text, a photo and a link button; the hub reads Custom; `/lockdown raid & co` locks first, then one
  `sendPhoto` replying to the command with the filled, escaped caption, a line break and the approved-muted note, and the button; no queue
  row; the next cycle's alert in the Staff Group and the log channel carries none of it), `join surge` (fifteen self joins: the notice with
  15, 60 and the trigger sentence, a new message after the lock, the tipping joiner still recorded pending), `flood` (thirty items from four
  members who joined two hours ago: 30, 30 and 100), `ai burst` (five spam verdicts from three accounts through `raidAIRecordVerdict`: 5 and
  120), `lift doors` (four lockdowns in one environment, lifted by `/unlockdown`, the alert's Lift pressed in the Staff Group, a private
  menu's Lift Yes by the owner and a group menu's Lift Yes, each posting the custom lift text naming its lifter once, the group menu also
  redrawn with its notice), `nothing stored` (real locales: `/lockdown` and `/unlockdown` equal `goldenLockdownStart` and
  `goldenLockdownLiftCommand` with the command's message ID put in, and fifteen self joins in a second environment equal
  `goldenLockdownAutoJoinSurge`), `refused` (real locales: a custom photo refused with a 400 comes after the lock and is followed by the
  golden default once), `silent` (the start and the lift silenced from the page: `/lockdown` locks with no reply and the alert is posted,
  `/unlockdown` lifts with no reply), `untouched surfaces` (all five texts set from the page: the alert, a reminder, a "Ban N recent joiners"
  run with its card report and `#LOCKDOWN_BAN` post, the alert's lift and the close of both copies carry none of them, only the start reply
  and the lift notice do in the group, and nothing goes to a private chat after the page) and `two replicas` (a start text posted by replica
  B; the owner silences it through replica A; B's next `/lockdown` locks and posts nothing).
- Phase 26 test families (timed punishments, the escalation ladder and warn expiry). The two goldens of plan 26-01 were recorded alone,
  in one commit (92f29f1), on the code before any production change of the phase, and are never re-recorded, edited or weakened:
  `TestLegacyTimedPunishmentRequests` (`timed_punishment_legacy_request_test.go`, 35 subtests, the constants `goldenTimed*`, toolkit
  `timedGoldenRun`, `timedGoldenRow`, `timedGoldenTokens` and the seed helpers, all on `newNoticeGoldenSite` with the real locales)
  pins the exact request and the named stored fields of `/setfloodmode`, `/flood`, `/setwarnmode tmute` alone, `/warnings`,
  `/blacklistaction` (`tmute` and `tban` alone, the current mode with a stored `tmute`), `/warns`, `/rmwarn`, the Remove warn button and
  `/resetwarns`, and what the warn limit, the flood, the blacklist and a member requirement warn do at a timed setting stored with no
  duration (inert); `TestLegacyPunishmentExport` (`xenobot/db/backup/punish_export_legacy_test.go`, the constants `goldenExportWarns`,
  `goldenExportAntiflood`, `goldenExportBlacklists`) pins the backup export JSON of the warns, antiflood and blacklists modules for
  today's rows, which is why every new column is `omitempty`. Every plan of the phase checks
  `git diff --exit-code 92f29f1 -- xenobot/modules/timed_punishment_legacy_request_test.go xenobot/db/backup/punish_export_legacy_test.go`.
  The repository and migration families of plan 26-02 are `TestSetWarnModeDuration` (`xenobot/db/warns/timed_mode_test.go`),
  `TestTimedPunishmentMigrationStatements` and `TestTimedPunishmentMigrationDefaults`
  (`xenobot/db/migrations/timed_punishment_migration_test.go`). Its `xenobot/modules` families: `TestPunishTimedCore`
  (`punish_timed_test.go`, pure: the duration grammar and bounds, the short and translated wording in uk and en, the end date
  and its 35 s refusal, `autoActionEffective`), `TestApplyWarnModeTimed` and `TestSetWarnModeTimedCommand` (`warns_timed_test.go`:
  the apply function's outcomes and writes; `/setwarnmode tmute 2h`, `TBAN 1d`, three bad durations and `ban 1d`, and `/warnings`
  showing `tmute 2h`, through the handlers on `newNoticeGoldenSite` with the real locales) and `TestWarnLimitTimed` (same file, the
  tracer, `punishNow` fixed at the site's clock: `tmute_default` and `tban_default` (`/setwarnmode` then `/warn` up to the limit: one
  `restrictChatMember` with `MutedPermissions` or one `banChatMember`, `until_date` now plus 7200, the timed default text with the
  reasons, the warns reset, queued under `bot:punish_manual`), `tmute_custom` (a stored text filling `{action}`, `{duration}` and
  `{until}`), `pm_until` (the private copy's Until line, none for an untimed limit), `inert_no_duration` (equal to
  `goldenTimedWarnLimitInertTmute`), `too_close` (`applyTimedPunishment` with an end 34 s ahead sends nothing and logs one Warn naming
  the chat) and `mreq_timed_limit` (a requirement warn reaching `tmute 1h` restricts with the end date and posts the mute
  warn-limit notice; `tban` is a removal)). Toolkit: `warnTimedSite`, `warnTimedOnly`, `warnTimedLimitText`, `warnTimedLastText`,
  `warnTimedStored`. `TestEventActionWords` holds `tmute` and `tban` to the mute and ban words. Plan 26-03's families are
  `TestSettingsDurationScreen` (`settings_duration_test.go`, pure over the real locales) and the Warnings page's timed row
  (`settings_warns_timed_test.go`, on the settings environment with the marker locale): `TestSettingsWarnsTimed` (Timed mute,
  the duration screen, the 1 hour preset stored as `tmute` 3600 with the timed word on the page and on Main and Timed mute marked,
  the stored preset again, Ban replacing it, the real English words and the timed states in 8 languages),
  `TestSettingsParityWarnTimed` (`nt` against `/setwarnmode tmute 6h` and `tban 1d`, the same row and cache),
  `TestSettingsDriftWarnTimed` (`/setwarnmode tmute 90m` drawn with no preset marked; a page `tban` 6 h applied by `applyWarn` at
  the limit with `until_date` now plus 21600, `punishNow` fixed), `TestSettingsAuthorityParityWarnTimed` and
  `TestSettingsWarnsTimedForged` (eleven forged `nt` and `nd` presses refused in step 1 with no lookup). The Messages page's
  `TestSettingsMessagesAutoFamily` gains `timed sample` (a stored flood text previews `{duration}` as `1 год` in the group's Ukrainian and
  `{until}` one hour after a fixed `punishNow`; the warn limit's default preview and the flood's default private copy preview stay
  untimed), and `TestSettingsEditLocaleTokens` holds `<code>{duration}</code>` and `<code>{until}</code>` in `settings_msg_wait_text_auto`. The earlier Warnings tests
  took the timed row as a width edit only (`[5 3 2]` to `[5 3 2 2]`, the navigation row's index 2 to 3). Plan 26-04's families are
  `TestSetFloodActionDuration` (`xenobot/db/antiflood/timed_action_test.go`, SQLite: both columns stored and read, the first write's
  limit 5, `SetFloodMode` clearing the seconds, no write for unchanged values, the key dropped by every write),
  `TestApplyFloodModeTimed` and `TestSetFloodModeTimedCommand` (`antiflood_timed_test.go`: the apply outcomes; `/setfloodmode tmute
  30m` answering `tmute 30m`, `TBAN 1d`, three bad durations writing nothing, `ban x` storing ban and 0, `/flood` reading `muted for
  30m` and `banned for 1d`), `TestFloodTimed` (same file, `punishNow` fixed, on `newNoticeGoldenSite` with the real locales: `tmute`
  restricts until now plus 1800 and posts the timed default with the Unmute row under `bot:punish_auto`, `tban` bans until now plus
  86400 with no row, `sender_chat_tban` sends nothing and posts nothing, `inert_no_duration` equals `goldenTimedFloodInertTmute`,
  `custom_text` fills `{action}`, `{duration}` and `{until}`, `pm_until` adds the private copy's Until line; toolkit
  `floodTimedFlood`, `floodTimedNotice`) and the Antiflood page's five families above. The earlier Antiflood page tests took the
  timed row as a width edit only (4 rows to 5, the toggle's index 2 to 3 and the navigation row's 3 to 4), and
  `TestSettingsAntifloodCallbackBytes` and `TestSettingsAntifloodPageFitsEveryLocale` gained timed states, the duration screen and the
  bad-duration notice. Plan 26-05's families are `TestSetBlacklistActionDuration` (`xenobot/db/blacklists/timed_action_test.go`,
  SQLite: both columns on every word, the rows matched, the key dropped, `SetBlacklistAction` clearing the seconds,
  `AddBlacklistTimedContext`, `ListBlacklistEntriesFresh` reading the seconds, another chat untouched),
  `TestApplyBlacklistActionTimed` and `TestBlacklistActionTimedCommand` (`blacklists_timed_test.go`: the apply outcomes;
  `/blacklistaction tmute 2h` answering `tmute 2h` on every word, `TBAN 1w`, three bad durations writing nothing, the current mode
  `tban 1w`, `/addblacklist` taking the shared timed action and warn and 0 once the seconds differ), `TestBlacklistTimed` (same file,
  `punishNow` fixed, on `newNoticeGoldenSite` with the real locales and a stored reason holding markup: `tmute` deletes, restricts
  until now plus 7200 and posts the timed default with the reason escaped under `bot:punish_auto`, `tban` bans until now plus 604800,
  `sender_chat_tmute` deletes and sends nothing else, `inert_no_duration` deletes and posts nothing, `custom_text` fills `{action}`,
  `{duration}` and `{until}`, `pm_until` adds the private copy's Until line; toolkit `blacklistTimedRun`, `blacklistTimedNotice`) and
  the Blacklist page's five families above. The earlier Blacklist page tests took the timed row as set edits only
  (`TestSettingsBlacklistAction`'s uniform screen `{3,2,2}` to `{3,2,2,2}` and Back's index 5 to 7,
  `TestSettingsListBlacklistPageFitsEveryLocale`'s mixed screen `[3 2 2]` to `[3 2 2 2]`, `TestSettingsPhase19Codes` listing `bd` and
  `bz`), and `TestSettingsListBlacklistCallbackBytes` and `TestSettingsListBlacklistPageFitsEveryLocale` gained the timed states and
  the duration screen; the seam stubs of `blacklistWrites.Add` and `.SetAction` follow the seconds with no assertion changed.
  Plan 26-06's families (warn expiry and the backup) are `TestWarnsCounted` (`xenobot/db/models/warns_counted_test.go`, pure: every warn
  with expiry off, the newer suffix with it on, an old row dated at its update time, the padding at the earlier of the update time and
  the first time, a previous build's cached value counting every warn, extra times cut, decreasing times raised, warns without
  reasons, fewer reasons than counted warns), `TestWarnExpiryWrites` (`xenobot/db/warns/expiry_test.go`, SQLite and PostgreSQL),
  `TestWarnExpiryMigrationStatements` and `TestWarnExpiryMigrationDefaults` (`xenobot/db/migrations/warn_expiry_migration_test.go`),
  `TestWarnExpiry` (`xenobot/modules/warns_expiry_test.go`, on `warnTimedSite` with a moveable `punishNow` (`warnExpirySite`), warns
  stored through the real `/warn` handler: `display` (1/3, the new reason only and `warns_expiry_note`), `limit` (two expired warns
  and two counted under a limit of 3 punish nobody, the third counted warn restricts and resets), `rmwarn`, `button` and `resetwarns`
  (with every warn expired `warns_no_warns_to_remove`, then the newest counted warn removed), `warnings` (`warns_settings_expiry`),
  `aispam_count` and `off` (every warn counts and no line is added)), and `TestWarnsExportCountsWhatCounts` and
  `TestImportSanitizesPunishmentSettings` (`xenobot/db/backup/punish_import_test.go`). `TestAllModulesRoundTripEveryMeaningfulField` gained
  the antiflood `tmute` 1800, the blacklist word's `tban` 86400, the warn settings' `tmute` 7200 and expiry 30 and a member's warn
  times in its seeds and checks.
  Plan 26-07's families (the expiry on the Warnings page) are `TestSettingsWarnsExpiry`, `TestSettingsDriftWarnExpiry`,
  `TestSettingsAuthorityWarnExpiry` and `TestSettingsWarnsExpiryForged` (`xenobot/modules/settings_warns_expiry_test.go`, on the settings
  environment with `punishNow` moved through `mreqSwap` and warns dated through `warns.WarnUserAt`: the page reads Off, the button opens
  the expiry screen with Off marked, 7 days is stored and read as 1 week, `/warns` (its own handler, in reply to the member) then lists
  only the warn of the last 7 days and Off brings the older one back; a repository write of 30 and of 5 (no preset) is drawn, a page
  press of 1 day keeps a warn of 2 days ago out of the limit at the next `applyWarn`, opening writes nothing; the bot not an
  administrator, a plain member and an administrator the owner gate refuses; forged `nx` and `ne` presses refused in step 1 with no
  lookup). The earlier Warnings tests took the expiry row as set edits only (`settingsWarnsStepper`'s layout, the navigation row's
  index 3 to 4, two `len(keyboard)` counts 4 to 5, and `[5 3 2 2]` to `[5 3 2 1 2]` in `TestSettingsWarnsTimed`,
  `TestSettingsWarnsCallbackBytes` and `TestSettingsWarnsPageFitsEveryLocale`), and the two screens tests gained the expiry screen
  (rows `[2 2 2 1 2]`, 38 bytes private and 34 group at its largest) and the fullest page (an effective timed mute of 366 days and
  expiry 90 days under the longest notice) in 8 languages, half-width cells at most 20 code points and the full-width expiry button at
  most 40.
  Plan 26-09's family (the escalation ladder at its three sites) is `TestEscalation` (`xenobot/modules/escalation_test.go`, on
  `newNoticeGoldenSite` and `newFwdWatchEnv` with `punishNow` moved through `escalationClock`; the ladder stored through
  `escalation.SetEnabledWithSteps`): `steps_in_order` (blacklist, timed mute 1 h, timed mute 1 day, then bans, each notice naming its
  action), `flood_steps`, `same_offence`, `forget`, `off`, `unreadable_ladder` and `count_failed` (one gated Warn with IDs only),
  `sender_chat`, `not_offences`, `second_bot_instance` and `forward_album` (one count for the album, then steps 2 and 3).
  Plan 26-11's safety sweep: `TestTimedPunishmentLogsCarryIDsOnly` (`timed_punishment_safety_test.go`, under a debug-level hook with
  sentinels in internal errors, a member's message and the text around a matched word: an unreadable ladder, a failed count, an end date
  refused as too close, a timed restrict Telegram refuses at the flood and at the blacklist, a failed save of `applyWarnMode`,
  `applyWarnExpiry`, `applyBlacklistAction` and every `applyEscalation*`, and an unreadable ladder before a change; no line holds a
  sentinel and every `[Escalation]` and `[Punish]` line names the chat; Telegram's own refusal text is not a sentinel, because the
  untimed punishments have always logged it and it is the server's wording, never a member's). It found two lines that logged the raw
  error of a failed write, the blacklist action's and the warn settings' page line, which now log `escalationErrClass` only.
  `TestTimedNoticeTextsFitEveryLocale` (the six timed default texts with a 64-rune markup name, the longest duration label and a
  200-character reason, at most 4096 UTF-16 units, no placeholder left, the name only escaped), the extended
  `TestEventPMTextsFitEveryLocale` (a spec with `UntilLine` ends its text with the Until line before the reason, no other spec has it),
  `TestPhase26Cost` (a flood offence with the ladder off makes no count and writes no `chat_offences` row, with it on exactly one of each;
  the Escalation page, a step screen and a duration screen cost the pipeline's `getChatMember` and `getChat` and nothing else; a
  Warnings timed press adds only the cached bot-administrator check its right asks for), `TestPhase26Codes` and
  `TestPhase26ReadsCreateNothing` (`settings_phase26_test.go`: the fifteen action codes of the phase belong to exactly their pages and
  are no core code, a valid press with one extra key is refused in step 1 with no `getChatMember`, a private-only code pressed from a
  group menu is refused in step 1, and opening every new screen on a chat with no rows creates no row in `warns_settings`,
  `antiflood_settings`, `blacklists`, `chat_escalation`, `chat_offences` or `chats`), and `settingsPrivacyPhase26Screens` and
  `settingsPrivacyPhase26Run` inside `TestSettingsStaffPrivacy` (every new screen in 8 languages in a group view and a private view,
  and a private run by an administrator who is not the creator of a group linked to a Staff Group through the Escalation page, the
  Warnings timed row and expiry and the Antiflood and Blacklist duration screens).
  `TestTimedPunishmentsEndToEnd` (`timed_punishments_e2e_test.go`, plan 26-12, about 3 s) is the phase's end-to-end proof through the real
  dispatcher with only Telegram and the clock faked, one environment per subtest on the toolkit `timedE2E` (`newTimedE2E(t, real)`:
  Phase 23's `autoMessagesE2E` with `punishNow` held by a moveable `fwdClock`; `openPage`, `setTimed` (the duration screen's two presses),
  `punishCalls` and `wantPunishment` (the restrict and ban requests in the order they were made), `floodBurst`, `secondReplica` (a second
  bot over the same database with the Blacklists module)). Every page step is a press of a button the bot drew. Subtests:
  `warn_limit_page` (Warnings, Timed mute, 6 hours; the second `/warn` at a limit of 2 restricts until now plus 21600 and a custom warn limit text
  fills `{duration}` and `{until}`), `flood_command` (`/setfloodmode tban 1d`, a burst bans until now plus 86400 and the notice shows the
  duration), `blacklist_page` (the action screen's Timed mute, 1 hour), `ladder` (the Escalation toggle stores the example; a flood offence is
  a 1 hour timed mute, a blacklist offence 61 s later on the second bot instance a 1 day one, the flood again a ban, an offence 31 days
  later step 1 again, and with the ladder off the rule's own plain mute and no offence row), `warn_expiry` (two warns eight days old and one
  now stored with expiry off, the page sets 7 days: `/warns` shows the one that counts and the expiry note, the next warn reaches a limit of 2
  by the counted warns only, and with expiry back to Off another member's old warns are listed again), `pm_until` (a timed flood mute sends
  the private copy with its Until line), `staff_group` (no Escalation cell in a Staff Group's menu, and a staff `/ban` fan-out to a linked
  group whose ladder is on writes no offence row) and `nothing_set` (real locales: a warn limit, a blacklist word and a flood with a plain
  mute send exactly `goldenNoticeWarnLimitMute`, `goldenNoticeBlacklistMute` and `goldenNoticeFloodMute` with the case's IDs put in, every
  punishment has no end date and no offence row exists). `make test-shard-check` fails on a checkout path that holds a space (the script
  does not quote it); run it from a path without one.
- Phase 27 test families (manual command defaults, reason shortcuts, and ban appeal button; TUNE-04..TUNE-06, MSG-11, EVT-10). The
  immutable MSG-11 golden `TestLegacyPhase27ModerationRequests` (`xenobot/modules/moderation_phase27_legacy_request_test.go`, plan 27-01,
  15 exact `goldenP27*` request JSON constants across `/ban`, `/dban`, `/sban`, `/tban`, `/kick`, `/mute`, `/dmute`, `/smute`, `/tmute`,
  `/warn`, `/dwarn`, `/swarn`) was recorded alone before any production change and is never re-recorded (alongside
  `TestLegacyModerationRequests`, `TestLegacyPunishmentNoticeRequests`, and `TestLegacyScreeningNoticeRequests`). Repository, cache,
  migration, backup, and locale suites: `xenobot/db/modtuning`, `TestSkipLocalManualDefaultsKey` & `TestSkipLocalReasonShortcutsKey`
  (`xenobot/db/cache`), `TestManualCommandTuningMigration*` (`xenobot/db/migrations`), `TestModTuningExcludedFromBackup` (`xenobot/db/backup`),
  and `xenobot/i18n/settings_locale_test.go` + `TestSettingsListKeysExist`. Behavior, UI, safeguard, and E2E suites in `xenobot/modules`:
  `TestManualCommandDefaults` (`modtuning_commands_test.go`), `TestReasonShortcutValidationAndApply` & `TestReasonShortcutExpansion`
  (`modtuning_reasons_test.go`), `TestAppealURLValidationAndApply` & `TestAppealButtonOnBanMessages` (`modtuning_appeal_test.go`),
  `TestSettingsModDefaults` (`settings_moddefaults_test.go`), `TestSettingsReasons` (`settings_reasons_test.go`), `TestPhase27Codes`,
  `TestPhase27ReadsCreateNothing`, and `TestPhase27StaffPrivacyAndLogs` (`settings_phase27_test.go`: all 11 codes map to `q`/`rs`,
  all 27 registered pages exist, step-1 refusal of extra keys and group-menu presses with 0 `getChatMember`, 0 rows on read, zero
  Staff Group/shortcut/appeal URL leakage into UI or logs, and Staff Group Main hiding), and `TestManualDefaultsEndToEnd`
  (`modtuning_e2e_test.go`, real dispatcher proof across private `/settings` pages `q` & `rs` and group `/ban`, `/warn`, `/tban` with
  PM copies and log channel, then clearing settings to restore permanent default `/ban`).
  Provisional owner decisions recorded for Phase 27:
  - **P27-01:** Default `/ban` duration (`default_ban_secs > 0`) applies to `/ban` (user target, not channel ban), `/dban`, and `/sban`
    (`/ban` and `/dban` emit `EventTimedBan` with `Duration` and `Until`; `/sban` stays silent); default `/mute` duration applies
    symmetrically to `/mute`, `/dmute`, and `/smute` (`/mute` and `/dmute` emit `EventTimedMute`); explicit `/tban` and `/tmute` keep
    their explicit duration.
  - **P27-02:** `reason_required` covers all 14 manual user-punishment commands (`/ban` user target, `/dban`, `/sban`, `/tban`, `/kick`,
    `/dkick`, `/skick`, `/mute`, `/dmute`, `/smute`, `/tmute`, `/warn`, `/dwarn`, `/swarn`), checked after duration extraction on
    `/tban`/`/tmute` and refused via `replyValidationError` (`moddef_reason_required`, not queued under `bot:punish_manual`) before any
    message deletion or punishment; channel `/ban`, `/unban`, `/unmute`, `/kickme`, automatic rules (`warnSourceAuto`), and Staff Group
    commands are untouched.
  - **P27-03:** Reason shortcut words are trimmed and lower-cased single words (no whitespace, no leading `/`, `<= 32` runes); full
    reasons are trimmed plain text `1..500` runes; cap is 50 shortcuts per group; duplicates are refused without overwriting; expansion
    matches exact single-word manual reasons case-insensitively and leaves multi-word or unknown reasons untouched (never touching
    automatic rules or Staff Group actions).
  - **P27-04:** Appeal button (`eventmsg_btn_appeal`) attaches to `EventBan`, `EventTimedBan`, `EventReqBan`, and automatic ban outcomes
    (`EventWarnLimit`, `EventFlood`, `EventBlacklist`, `EventForwardBlock`, `EventCaptcha` when applied action is `ban` or effective
    `tban`) plus their PM copies (including refused-custom PM fallbacks) as a single-button row after custom buttons within Telegram's
    100-button limit (`EventBan` reserves 2, `EventTimedBan`/PM defs reserve 1); channel bans, silent bans, non-ban events, lockdowns,
    and Staff Group actions never carry it.
  - **P27-05:** Both Manual defaults (`q`) and Reason shortcuts (`rs`) are `PrivateOnly` and `Hidden` in Staff Groups, enforce live
    `settingsRightRestrict` on all writes and `settingsRightAdmin` on read/view/duration/pager/Cancel actions, and both tables stay
    outside backup/export/import/reset (Phase 30 decides).
- Phase 28 test families (advanced thresholds; TUNE-07, MSG-11, EVT-10). The immutable MSG-11 golden
  `TestLegacyPhase28DefaultThresholds` (`xenobot/modules/advthresholds_phase28_legacy_request_test.go`, plan 28-01, pinning unchanged
  default raid join/flood/AI windows, new-member share/floor/24 h age, `raidAIImageBar` 0.85, `memberReqAIBar` 0.90, member-req
  10/min cap & 10-min pause, 1-hour `lockdownReminderEvery`, and default captcha timeout) was recorded alone before any production
  change and is never re-recorded. The drift guard `TestAdvancedThresholdDefaultsMatchConstants` (`xenobot/modules/advthresholds_raid_test.go`)
  compares every `models.Default*` constant and zero-`Thresholds` resolver against the live compiled module constants so any constant
  drift fails immediately. Repository, cache, migration, backup, and locale suites: `xenobot/db/advthresholds`,
  `TestSkipLocalAdvancedThresholdsKey` (`xenobot/db/cache`), `TestAdvancedThresholdsMigration*` (`xenobot/db/migrations`),
  `TestAdvThresholdsExcludedFromBackup` (`xenobot/db/backup`), and `xenobot/i18n/settings_locale_test.go`. Runtime wiring, UI, safeguard,
  and E2E suites in `xenobot/modules`: `TestAdvancedThresholdsRaidWiring` (`advthresholds_raid_test.go`),
  `TestAdvancedThresholdsAIAndMemberReq` (`advthresholds_ai_mreq_test.go`), `TestAdvancedThresholdsLockdownAndCaptcha`
  (`advthresholds_lockdown_captcha_test.go`), `TestSettingsAdvancedThresholds` (`settings_advthresholds_test.go`),
  `TestPhase28Codes`, `TestPhase28ReadsCreateNothing`, and `TestPhase28StaffPrivacyAndLogs` (`settings_phase28_test.go`), and
  `TestAdvancedThresholdsEndToEnd` (`advthresholds_e2e_test.go`, in-process miniredis real-dispatcher proof across UI edits, live
  flood lockdown, lockdown reminder, extended captcha timeout, and resets).
  Provisional owner decisions recorded for Phase 28:
  - **P28-01:** Storing `0` in any `chat_advanced_thresholds` column means unset/compiled default; selecting a threshold's default
    preset in `applyAdvancedThreshold` normalizes storage back to `0`. Safe bounds: `raid_join_window_secs` `15..600` (default `60`),
    `raid_flood_window_secs` `10..300` (default `30`), `raid_ai_window_secs` `30..900` (default `120`), `raid_flood_new_percent`
    `20..100` (default `60`), `raid_flood_min_accounts` `2..20` (default `3`), `raid_recent_hours` `1..168` (default `24`),
    `raid_ai_image_bar_pct` `50..99` (default `85` = `0.85`), `member_req_ai_bar_pct` `50..99` (default `90` = `0.90`),
    `member_req_cap_per_min` `3..100` (default `10`), `member_req_pause_mins` `1..60` (default `10`), `lockdown_reminder_mins`
    `15..1440` (default `60`), `captcha_timeout_mins` `0` or `11..60` (default `0`, deferring to `captcha_settings.timeout`).
  - **P28-02:** Extended captcha timeout above 10 minutes uses Option A (`chat_advanced_thresholds.captcha_timeout_mins` `11..60`,
    `0` = unset) overriding `sendCaptcha` (`ExpiresAt`, Turnstile challenge TTL, timeout timer, challenge text) and displaying the
    effective timeout in `/captcha` status and `settings_captcha` body while leaving `captcha_settings.timeout` (`1..10` SQL CHECK),
    `/captchatime`, the Captcha page 1..10 stepper, and `/export` untouched; resetting `ctm` restores `captcha_settings.timeout`
    without clobbering it.
  - **P28-03:** Viewing Advanced (`av`), area (`aa`), and item (`ao`) screens requires live `settingsRightAdmin` + the settings
    owner gate (private chat only, hidden in Staff Groups); writing or resetting (`as`, `ar`, `ax`) requires live
    `settingsRightRestrict` (group creator or `can_restrict_members`), and `chat_advanced_thresholds` stays outside
    backup/export/import/reset.
  - **P28-04:** On transient `advThresholdsLookup` errors, hot paths log one IDs-only debug/warn line (never chat titles or user
    text) and fall back to zero `advthresholds.Thresholds{}` (compiled defaults) so a transient DB fault never disables raid
    detection, screening, reminders, or captcha.
- Phase 29 test families (Plain tone switch across all 23 events & 18 PM copies and private Copy Settings page; TUNE-08, TUNE-09,
  MSG-11, EVT-10). The immutable MSG-11 golden `TestLegacyPhase29Baseline` (`xenobot/modules/phase29_legacy_request_test.go`, plan 29-01,
  pinning all 23 group defaults, all 18 PM defaults, and pre-copy target isolation across all 6 tuning areas and excluded tables) was
  recorded alone on `ca060519` before any production change and is never re-recorded. Repository, migration, backup, and locale suites:
  `TestPlainToneOption` & `TestEventMsgValidateAndReplaceAll` (`xenobot/db/eventmsg`), `TestEventMessagePlainToneMigration*`
  (`xenobot/db/migrations`), `TestSetFloodActionPreserveOffAndGetFresh` (`xenobot/db/antiflood`), `TestReplaceLadder` (`xenobot/db/escalation`),
  `TestReplaceDefaultsAndShortcuts` (`xenobot/db/modtuning`), `TestReplaceAll` (`xenobot/db/advthresholds`),
  `TestEventMessagesStayOutOfBackup` (`xenobot/db/backup`), and `xenobot/i18n/settings_locale_test.go` + `TestEventMsgLocaleKeys`. Runtime,
  UI, safeguard, and E2E suites in `xenobot/modules`: `TestPlainToneEveryEventEveryLocale` & `TestPlainToneRuntime`
  (`event_message_plain_test.go`), `TestEventMsgValidateWriteMatchesSettingsPage` & `TestCopySettingsMirrorAndExclusions`
  (`copy_settings_test.go`), `TestSettingsCopyPage` (`settings_copy_test.go`), `TestPhase29Codes`, `TestPhase29ReadsCreateNothing`,
  and `TestPhase29StaffPrivacyAndLogs` (`settings_phase29_test.go`), and `TestPhase29EndToEnd` (`phase29_e2e_test.go`).
  Provisional owner decisions recorded for Phase 29:
  - **P29-01 (Full Mirror on Copy):** Copying overwrites the target group's event messages and moderation tuning in scope to match the
    source group completely; an empty or default source entry clears the target's custom message, switch, option, escalation ladder,
    manual default, reason shortcuts, or advanced thresholds so the target ends up identical to the source across all 6 copied areas
    (`chat_event_messages`, `chat_event_message_options`, `warns_settings`/`antiflood_settings`/`blacklists` action tuning,
    `chat_escalation`, `chat_manual_defaults`/`chat_reason_shortcuts`, and `chat_advanced_thresholds`).
  - **P29-02 (Authority in Both Groups):** Both source and target groups are verified live at ask (`ck`) and again at confirmed Yes
    (`cy`) via `lockdownLiveMember` + `settingsGate` + `GetChatWithContext` (`group`/`supergroup` only) + fresh non-Staff-Group check
    (failing closed on DB error). For non-creator admins admitted by `chat_settings_access`, target verification requires BOTH
    `can_change_info` AND `can_restrict_members` in the target group; every target-side refusal returns the uniform opaque alert
    `settings_pick_unavailable` revealing nothing about the target group.
  - **P29-03 (Blacklist Action Without Copying Words):** Blacklist words themselves are never copied or deleted; only the source
    group's blacklist action and timed duration (`action`, `action_secs`, or `"warn", 0` when the source has no blacklist words) are
    applied to the target group's existing blacklist words (if any) via `blacklists.SetBlacklistActionTimedContext`.
  - **P29-04 (Warns & Antiflood Tuning Scope):** Copy Settings copies `warns_settings` tuning (`warn_mode`, `warn_mode_secs`,
    `warn_expiry_days` — preserving the target's `warn_limit` or default 3 and never touching `warns_users`) and `antiflood_settings`
    tuning (`action`, `action_secs` via `antiflood.SetFloodActionPreserveOffContext` — preserving the target's `flood_limit` and
    `delete_antiflood_message`, and inserting `flood_limit = 0` when the target has no row so antiflood is never accidentally enabled).
- Phase 30 test families (Custom messages in backups and private Backup settings page `ba`; MSG-10, BKP-01, BKP-02, BKP-03, MSG-11,
  EVT-10). The immutable MSG-11 golden `TestLegacyPhase30Baseline` (`xenobot/modules/phase30_legacy_request_test.go`, plan 30-01, pinning
  `/export`, `/import`, `/reset`, old-export preservation, and unconfigured default ban replies) was recorded alone on `f73400f4` before
  any production edit and is never re-recorded. Repository, backup, and locale suites: `TestReplaceAllValidatedTx` (`xenobot/db/eventmsg`),
  `TestEventMessagesInBackup`, `TestEventMessagesImportValidationAndSkipped`, `TestOldExportWithoutMessagesAndOmittedFields`, and
  `TestAllModulesRoundTripEveryMeaningfulField` (`xenobot/db/backup`), and `xenobot/i18n/settings_locale_test.go` (covering all 18 Backup
  page keys, 2 alerts, and all 20 `backup_module_*` labels `<= 20` runes with checkbox prefix across all 8 languages). Runtime, UI,
  safeguard, and E2E suites in `xenobot/modules`: `TestSharedBackupApplyHelpers` and `TestSettingsBackupRedisTokens` (`backup_test.go`),
  `TestSettingsBackupPage` (`settings_backup_test.go`), `TestPhase30Codes`, `TestPhase30ReadsCreateNothing`, and
  `TestPhase30StaffPrivacyAndLogs` (`settings_phase30_test.go`), and `TestPhase30EndToEnd` (`phase30_e2e_test.go`).
  Provisional owner decisions recorded for Phase 30:
  - **P30-01 (Cross-Replica Pending Backup State):** Pending Backup page Import and Reset confirmations are stored in Redis under
    `xenobot:settings:backup:import:<token>` (serialized parsed `BackupFormat` capped at 2 MiB `maxSettingsBackupRedisBytes`) and
    `xenobot:settings:backup:reset:<token>` (TTL `settingsCardLifetime` 5m, `SET NX`, peek-and-bind check before atomic Lua `GET+DEL`),
    failing closed when Redis is unavailable rather than re-downloading Telegram files at Yes or relying on single-replica in-memory
    maps.
  - **P30-02 (Reset Clears Custom Messages and Options):** Because `"messages"` (`BackupModuleMessages`) is an exportable backup
    module, `/reset` (all modules or `messages`) and `ClearChatData` clear `chat_event_messages` and `chat_event_message_options` and
    drop `event_messages:<chat>`, restoring default replies and turning `pm_details`, `pm_log`, and `plain_tone` off.
  - **P30-03 (Tuning and Staff Tables Stay Outside Backups):** Moderation tuning and conversation tables (`chat_escalation`,
    `chat_offences`, `chat_manual_defaults`, `chat_reason_shortcuts`, `chat_advanced_thresholds`, `chat_conversations`) and Staff Group
    tables remain excluded from `AllExportableModules()`, export, import, and reset.
  - **P30-04 (Stateless 20-Module Bitmask Selector):** The private Backup page `ba` opens with all 20 modules selected (`m=fffff`) and
    toggles individual modules, Select all (`m=fffff`), or Clear (`m=0`) statelessly via a canonical lowercase hex bitmask in callback
    data (`bv`), requiring at least one selected module before Export (`be`) or Reset (`bq`).

## Commits

- Use Conventional Commits. The changelog drops `docs:`/`test:`/`chore:`/`ci:`/`deps:`, so user-visible changes need
  `feat:` or `fix:`.
