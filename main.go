package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/constants"

	"github.com/uasneppy/Xenobot-72/xenobot"
	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	dbmonitoring "github.com/uasneppy/Xenobot-72/xenobot/db/monitoring"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/modules"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/captchaweb"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/httpserver"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/monitoring"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/shutdown"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/tracing"
)

//go:embed locales
var Locales embed.FS

func main() {
	appStartTime := time.Now()

	// Health check mode for Docker healthcheck (distroless images have no curl/wget)
	if len(os.Args) > 1 && (os.Args[1] == "--health" || os.Args[1] == "-health") {
		healthPort := healthCheckPort()
		resp, err := http.Get(fmt.Sprintf("http://localhost:%d/health", healthPort))
		if err != nil {
			os.Exit(1)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		os.Exit(0)
	}

	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "-version" || os.Args[1] == "-v") {
		version := config.AppConfig.BotVersion
		if version == "" {
			version = "v4.1.0"
		}
		fmt.Println(version)
		os.Exit(0)
	}

	defer func() {
		if r := recover(); r != nil {
			log.Errorf("[Main] Panic recovered: %v", r)
			os.Exit(1)
		}
	}()

	if config.AppConfig.Debug {
		log.Info("Running in DEBUG Mode...")
	} else {
		log.Info("Running in RELEASE Mode...")
	}

	if err := cache.InitCache(); err != nil {
		log.Fatalf("Failed to initialize cache: %v", err)
	}
	log.Info("Cache system initialized successfully")

	localeManager := i18n.GetManager()
	if err := localeManager.Initialize(&Locales, "locales", i18n.DefaultManagerConfig()); err != nil {
		log.Fatalf("Failed to initialize locale manager: %v", err)
	}
	log.Infof("Locale manager initialized with %d languages: %v", len(localeManager.GetAvailableLanguages()), localeManager.GetAvailableLanguages())

	if err := tracing.InitTracing(); err != nil {
		log.Warnf("Failed to initialize tracing: %v - continuing without distributed tracing", err)
	} else {
		log.Info("Distributed tracing initialized successfully")
	}

	maxIdleConns := config.AppConfig.HTTPMaxIdleConns
	maxIdleConnsPerHost := config.AppConfig.HTTPMaxIdleConnsPerHost

	transport := newBotAPITransport(maxIdleConns, maxIdleConnsPerHost)

	log.Infof("[Main] HTTP transport configured with MaxIdleConns: %d, MaxIdleConnsPerHost: %d", maxIdleConns, maxIdleConnsPerHost)

	log.Info("[Main] Initializing bot with optimized HTTP client (connection pooling enabled)")
	b, err := gotgbot.NewBot(config.AppConfig.BotToken, &gotgbot.BotOpts{
		BotClient: &gotgbot.BaseBotClient{
			Client: http.Client{
				Transport: transport,
				Timeout:   constants.LongTimeout,
			},
			UseTestEnvironment: false,
			DefaultRequestOpts: &gotgbot.RequestOpts{
				Timeout: time.Duration(constants.LongTimeout),
				APIURL:  resolveBotAPIURL(config.AppConfig.ApiServer),
			},
		},
	})
	if err != nil {
		log.Fatalf("Failed to create new bot: %v", err)
	}
	log.Infof("[Main] Bot initialized with optimized connection pooling (MaxIdleConns: %d, MaxIdleConnsPerHost: %d, HTTP/2 enabled)", maxIdleConns, maxIdleConnsPerHost)

	botUsername := resolveBotUsername(b)

	if err := xenobot.InitialChecks(b); err != nil {
		log.Fatalf("Initial checks failed: %v", err)
	}

	dispatcher := newConfiguredDispatcher(config.AppConfig.DispatcherMaxRoutines)

	var statsCollector *monitoring.BackgroundStatsCollector
	var autoRemediation *monitoring.AutoRemediationManager
	var activityMonitor *monitoring.ActivityMonitor
	var dbMonitoringCancel context.CancelFunc

	if config.AppConfig.EnableDBMonitoring {
		var ctx context.Context
		ctx, dbMonitoringCancel = context.WithCancel(context.Background())
		dbmonitoring.StartMonitoring(ctx, time.Minute)
	}

	if config.AppConfig.EnableBackgroundStats {
		statsCollector = monitoring.NewBackgroundStatsCollector()
		monitoring.SetGlobalCollector(statsCollector)
		error_handling.SetOnErrorCallback(monitoring.GlobalRecordError)
		tracing.SetOnProcessUpdateCallback(monitoring.GlobalRecordMessage)
		statsCollector.Start()
	}

	if config.AppConfig.EnablePerformanceMonitoring {
		autoRemediation = monitoring.NewAutoRemediationManager(statsCollector)
		autoRemediation.Start()
	}

	activityMonitor = monitoring.NewActivityMonitor()
	activityMonitor.Start()

	shutdownManager := shutdown.NewManager()

	shutdownManager.RegisterHandler(func() error {
		log.Info("[Shutdown] Closing database connections...")
		return closeDBConnections()
	})
	shutdownManager.RegisterHandler(func() error {
		log.Info("[Shutdown] Draining users async writes...")
		modules.DrainUsersAsyncWrites()
		return nil
	})
	shutdownManager.RegisterHandler(func() error {
		log.Info("[Shutdown] Stopping monitoring systems...")
		if activityMonitor != nil {
			activityMonitor.Stop()
		}
		if autoRemediation != nil {
			autoRemediation.Stop()
		}
		if statsCollector != nil {
			statsCollector.Stop()
		}
		return nil
	})

	if dbMonitoringCancel != nil {
		shutdownManager.RegisterHandler(func() error {
			log.Info("[Shutdown] Stopping database monitoring...")
			dbMonitoringCancel()
			return nil
		})
	}

	shutdownManager.RegisterHandler(func() error {
		log.Info("[Shutdown] Shutting down tracer provider...")
		return tracing.Shutdown(context.Background())
	})

	shutdownManager.RegisterHandler(func() error {
		log.Info("[Shutdown] Stopping captcha lifecycle...")
		modules.StopCaptchaLifecycle()
		return nil
	})
	// Registered after the DB-close handler, so LIFO stops the sweeper before the
	// database closes.
	shutdownManager.RegisterHandler(func() error {
		log.Info("[Shutdown] Stopping staff sweeper...")
		modules.StopStaffSweeper()
		return nil
	})
	// Registered right after the staff sweeper's stop, so LIFO runs it after the staff
	// actions drain below (it never takes from that drain's 31 s) and before the database
	// closes. It cancels the sweep context and then waits on the sweep's WaitGroup, so it
	// returns once the in-flight call ends: every Telegram call of a sweep derives from that
	// cancelled context and the one roster write in flight is bounded by the database context
	// it was started with. A database call that ignored cancellation would hold it until its
	// own 10 s handler timeout.
	shutdownManager.RegisterHandler(func() error {
		log.Info("[Shutdown] Stopping admin index sweeper...")
		modules.StopAdminIndexSweeper()
		return nil
	})
	// Registered right after the admin index sweeper's stop and before the member requirements
	// drain, so LIFO runs it after the staff actions drain and the member requirements drain and
	// before the admin index sweeper stop and the database close. It cancels the deletion root
	// context and waits at most 3 s; every Telegram call of a cycle and every inline delete
	// derives from that cancelled root, so it returns as soon as the calls end. Every queued row
	// resumes from the database: a cycle cut off leaves its rows pending, or claimed until the
	// 2 minute stale release. The handler logs and returns nil.
	shutdownManager.RegisterHandler(func() error {
		log.Info("[Shutdown] Stopping deletion worker...")
		modules.StopDeletionWorker()
		return nil
	})
	// Registered right before the staff actions drain, so LIFO runs it after that drain and
	// before the deletion worker stop and the database close: the enforcement jobs of the
	// member requirements read and write holds, warns and notices. It cancels the jobs and
	// waits at most 2 s, plus a grace period. Every hold resumes from the database: a job cut
	// off leaves a pending hold that a reclaim retries.
	modules.RegisterMemberReqDrain(shutdownManager)
	// Also registered after the DB-close handler, so LIFO cancels the staff fan-outs
	// and lets them deliver their final summaries before the database closes: their
	// workers still write links through recheckLink while they wind down. It gets the
	// staff wait plus a grace period, not the 10 s default.
	modules.RegisterStaffActionsDrain(shutdownManager)
	// Also registered after the DB-close handler, so LIFO stops the lockdown worker
	// before the database closes. It waits at most 5 s: every lockdown row resumes
	// from the database, so a worker cut off here loses nothing. It gets the worker's
	// wait plus a grace period, not the 10 s default.
	modules.RegisterLockdownWorkerDrain(shutdownManager)
	// Also after the DB-close handler: an automatic lockdown's public notice and cannot-lock
	// warning are sent from goroutines that read the database. It waits at most 2 s; a post
	// is best effort.
	modules.RegisterRaidPostsDrain(shutdownManager)
	// Also after the DB-close handler, and after the raid posts drain, so LIFO runs it after
	// the AI spam drain below (whose verdicts can start lockdowns) and before the raid posts
	// drain (a start posts a notice) and the database close. It cancels the in-flight AI
	// checks first and waits at most 1 s for them and for the lockdown starts they began.
	modules.RegisterRaidAIDrain(shutdownManager)

	shutdownManager.RegisterHandler(func() error {
		log.Info("[Shutdown] Draining AI spam checks...")
		modules.DrainAISpamChecks()
		return nil
	})

	// Registered right after the AI spam drain, so LIFO runs it first: it sheds late messages,
	// cancels every conversation provider call and send in flight and waits at most 2 s.
	shutdownManager.RegisterHandler(func() error {
		log.Info("[Shutdown] Stopping conversations...")
		modules.StopChat()
		return nil
	})

	httpServer := httpserver.New(config.AppConfig.HTTPPort, appStartTime)
	httpServer.RegisterHealth()
	httpServer.SetMetricsAuthToken(config.AppConfig.MetricsAuthToken)
	httpServer.RegisterMetrics()
	httpServer.RegisterDBMetrics()

	if config.AppConfig.CaptchaWebConfigured() {
		registerCaptchaWeb(b, httpServer, localeManager)
	}

	if config.AppConfig.EnablePPROF {
		httpServer.RegisterPPROF()
		log.Warn("[Main] pprof endpoints enabled - DO NOT enable in production!")
	}

	if config.AppConfig.UseWebhooks {
		if config.AppConfig.WebhookDomain == "" {
			log.Fatal("[Webhook] WEBHOOK_DOMAIN is required when USE_WEBHOOKS is enabled")
		}
		if config.AppConfig.WebhookSecret == "" {
			log.Fatal("[Webhook] WEBHOOK_SECRET is required when USE_WEBHOOKS is enabled for security")
		}

		if err := httpServer.RegisterWebhook(b, dispatcher, config.AppConfig.WebhookSecret, config.AppConfig.WebhookDomain); err != nil {
			log.Fatalf("[HTTPServer] Failed to register webhook: %v", err)
		}

		shutdownManager.RegisterHandler(func() error {
			log.Info("[Shutdown] Stopping HTTP server...")
			return httpServer.Stop()
		})

		postInit(b, dispatcher, botUsername, "webhook")

		if err := httpServer.Start(); err != nil {
			log.Fatalf("[HTTPServer] Failed to start HTTP server: %v", err)
		}

		log.Infof("[HTTPServer] Unified HTTP server started on port %d (health, metrics, webhook)", config.AppConfig.HTTPPort)
		// WorkingMode already set by postInit before Start serves traffic; writing it
		// here would race concurrent webhook-handler/tracing readers.

		go shutdownManager.WaitForShutdown()

		select {}
	} else {

		shutdownManager.RegisterHandler(func() error {
			log.Info("[Shutdown] Stopping HTTP server...")
			return httpServer.Stop()
		})

		if err := httpServer.Start(); err != nil {
			log.Fatalf("[HTTPServer] Failed to start HTTP server: %v", err)
		}

		log.Infof("[HTTPServer] Unified HTTP server started on port %d (health, metrics)", config.AppConfig.HTTPPort)

		updater := ext.NewUpdater(dispatcher, nil)

		shutdownManager.RegisterHandler(func() error {
			log.Info("[Polling] Stopping updater...")
			err := updater.Stop()
			if err != nil {
				log.Errorf("[Polling] Error stopping updater: %v", err)
				return err
			}
			log.Info("[Polling] Updater stopped successfully")
			return nil
		})

		if _, err = b.DeleteWebhook(nil); err != nil {
			log.Fatalf("[Polling] Failed to remove webhook: %v", err)
		}
		log.Info("[Polling] Removed Webhook!")

		postInit(b, dispatcher, botUsername, "polling")

		err = updater.StartPolling(b, newPollingOpts(config.AppConfig.DropPendingUpdates, config.AppConfig.AllowedUpdates))
		if err != nil {
			log.Fatalf("[Polling] Failed to start polling: %v", err)
		}
		log.Info("[Polling] Started Polling...!")

		go shutdownManager.WaitForShutdown()

		// Block like the webhook branch. updater.Idle() would return as soon as the updater
		// stop handler above (the first one in LIFO order) calls updater.Stop(), and main
		// returning ends the process before the other handlers run: the drains, the users
		// async writes and the database close. The shutdown manager exits the process.
		select {}
	}
}

func healthCheckPort() int {
	for _, name := range []string{"HTTP_PORT", "PORT"} {
		value := os.Getenv(name)
		if value == "" {
			continue
		}
		port, err := strconv.Atoi(value)
		if err == nil && port > 0 && port <= 65535 {
			return port
		}
		break
	}
	if config.AppConfig != nil && config.AppConfig.HTTPPort > 0 {
		return config.AppConfig.HTTPPort
	}
	return constants.DefaultHTTPPort
}

// pollingLongPollSeconds is how long Telegram holds one getUpdates call open while no update
// waits. With 0 (short polling) Telegram answers at once and the updater asks again without a
// pause. It has to stay under two limits: the ResponseHeaderTimeout of newBotAPITransport, which
// every Bot API call shares and which would fail a longer poll as "timeout awaiting response
// headers", and the 10 s shutdown allowance of the updater stop handler, because updater.Stop()
// waits for the poll in flight.
const pollingLongPollSeconds = 5

// pollingRequestTimeout bounds one whole getUpdates request. It has to be longer than the long
// poll, or the client would cut every idle poll.
const pollingRequestTimeout = constants.DefaultTimeout

func newPollingOpts(dropPendingUpdates bool, allowedUpdates []string) *ext.PollingOpts {
	return &ext.PollingOpts{
		DropPendingUpdates: dropPendingUpdates,
		GetUpdatesOpts: &gotgbot.GetUpdatesOpts{
			Timeout:        pollingLongPollSeconds,
			AllowedUpdates: allowedUpdates,
			RequestOpts:    &gotgbot.RequestOpts{Timeout: pollingRequestTimeout},
		},
	}
}

func newBotAPITransport(maxIdleConns, maxIdleConnsPerHost int) *http.Transport {
	return &http.Transport{
		MaxIdleConns:          maxIdleConns,
		MaxIdleConnsPerHost:   maxIdleConnsPerHost,
		MaxConnsPerHost:       maxIdleConnsPerHost + constants.MaxIdleConnsExtraBuffer,
		IdleConnTimeout:       constants.VeryLongTimeout,
		DisableCompression:    false,
		ForceAttemptHTTP2:     true,
		DisableKeepAlives:     false,
		TLSHandshakeTimeout:   constants.DefaultTimeout,
		ResponseHeaderTimeout: constants.DefaultTimeout,
		ExpectContinueTimeout: constants.ShortTimeout,
	}
}

func resolveBotAPIURL(apiServer string) string {
	if apiServer == "" {
		return gotgbot.DefaultAPIURL
	}

	parsed, err := url.Parse(apiServer)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		log.Warnf("[Main] Invalid API_SERVER '%s'; falling back to default Telegram API.", apiServer)
		return gotgbot.DefaultAPIURL
	}

	parsed.User = nil
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	parsed.RawFragment = ""
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawPath = strings.TrimRight(parsed.RawPath, "/")

	return parsed.String()
}

func resolveBotUsername(b *gotgbot.Bot) string {
	if me, errMe := b.GetMe(nil); errMe == nil && me != nil {
		if me.Username == "" {
			log.Warn("[Main] Bot username is empty after GetMe; deep links may not work until resolved")
		}
		return me.Username
	} else if errMe != nil {
		log.Warnf("[Main] GetMe failed during bootstrap: %v", errMe)
	}
	return ""
}

func newConfiguredDispatcher(maxRoutines int) *ext.Dispatcher {
	return ext.NewDispatcher(&ext.DispatcherOpts{
		Processor:   modules.CommandDeletionProcessor{Inner: tracing.TracingProcessor{}},
		Error:       dispatcherErrorHandler,
		MaxRoutines: maxRoutines,
	})
}

func dispatcherErrorHandler(_ *gotgbot.Bot, ctx *ext.Context, err error) ext.DispatcherAction {
	defer error_handling.RecoverFromPanic("DispatcherErrorHandler", "Main")

	logFields := log.Fields{
		"update_id": func() int64 {
			if ctx != nil && ctx.UpdateId != 0 {
				return ctx.UpdateId
			}
			return -1
		}(),
		"error_type": fmt.Sprintf("%T", err),
	}

	if wrappedErr, ok := err.(*xenoerrors.WrappedError); ok {
		logFields["file"] = wrappedErr.File
		logFields["line"] = wrappedErr.Line
		logFields["function"] = wrappedErr.Function
	}

	if errors.Is(err, ext.EndGroups) || errors.Is(err, ext.ContinueGroups) {
		return ext.DispatcherActionNoop
	}

	if helpers.IsExpectedTelegramError(err) {
		log.WithFields(logFields).Warnf("Expected Telegram API error: %v", err)
		return ext.DispatcherActionNoop
	}

	log.WithFields(logFields).Errorf("Handler error occurred: %v", err)
	return ext.DispatcherActionNoop
}

// registerCaptchaWeb configures the Turnstile web captcha runtime and mounts its three routes
// on the bot's HTTP server, before Start. The verify route stays closed (503 retry) until
// modules.MarkCaptchaWebReady runs at the end of postInit, which covers polling mode, where
// the HTTP server starts before the modules load (D-30). It adds no shutdown handler: the
// HTTP server stops first, and a web pass's finish joins the captcha lifecycle drain.
func registerCaptchaWeb(b *gotgbot.Bot, httpServer *httpserver.Server, localeManager *i18n.LocaleManager) {
	pageStrings, err := localeManager.StringTable(captchaweb.PageLanguages, captchaweb.PageKeys)
	if err != nil {
		log.Fatalf("[CaptchaWeb] Failed to build the page strings: %v", err)
	}
	cfg := config.AppConfig
	redisClient := cache.GetRedisClient()
	if redisClient == nil {
		// The challenges live in Redis (D-16). Without it no runtime is installed, so no
		// route is mounted and a Turnstile group gets the math captcha at join (D-09).
		log.Warn("[CaptchaWeb] The web captcha settings are set but Redis is not available: the web captcha stays off and Turnstile groups use the math captcha")
		return
	}
	err = modules.ConfigureCaptchaWeb(b, modules.CaptchaWebConfig{
		BaseURL:        cfg.CaptchaWebBaseURL,
		ShortName:      cfg.TelegramMiniAppShortName,
		SiteKey:        cfg.TurnstileSiteKey,
		Secret:         cfg.TurnstileSecretKey,
		Redis:          redisClient,
		TrustedProxies: cfg.CaptchaWebTrustedProxies,
		PageStrings:    pageStrings,
		StartNotReady:  true,
	})
	if err != nil {
		log.Fatalf("[CaptchaWeb] Failed to configure the web captcha: %v", err)
	}
	for pattern, handler := range modules.CaptchaWebRoutes() {
		httpServer.Handle(pattern, handler)
	}
	for _, warning := range modules.CaptchaWebStartupWarnings(cfg.MetricsAuthToken != "", cfg.CaptchaWebTrustedProxies) {
		log.Warn(warning)
	}
}

func postInit(b *gotgbot.Bot, d *ext.Dispatcher, username string, mode string) {
	xenobot.LoadModules(d)
	if err := modules.StartCaptchaLifecycle(b); err != nil {
		log.Fatalf("[Captcha] Failed to start lifecycle: %v", err)
	}
	modules.StartStaffSweeper(b)
	modules.StartAdminIndexSweeper(b)
	modules.StartLockdownWorker(b)
	modules.StartDeletionWorker(b)
	modules.StartFollowupWorker(b)
	modules.StartShowsUpWorker(b)
	modules.StartMemberReqRecovery(b)
	log.Infof("[Modules] Loaded modules: %s", xenobot.ListModules())

	config.AppConfig.WorkingMode = mode

	tr := i18n.MustNewTranslator("uk")
	startDesc, _ := tr.GetString("main_bot_command_start")
	helpDesc, _ := tr.GetString("main_bot_command_help")
	_, err := b.SetMyCommands(
		[]gotgbot.BotCommand{
			{Command: "start", Description: startDesc},
			{Command: "help", Description: helpDesc},
		},
		&gotgbot.SetMyCommandsOpts{
			Scope: gotgbot.BotCommandScopeAllPrivateChats{},
		},
	)
	if err != nil {
		log.Fatal(err)
	}
	log.Info("Custom bot commands set for private chats")

	_, err = b.SendMessage(config.AppConfig.MessageDump,
		fmt.Sprintf("<b>Started Bot!</b>\n<b>Mode:</b> %s\n<b>Loaded Modules:</b>\n%s", mode, xenobot.ListModules()),
		&gotgbot.SendMessageOpts{
			ParseMode: formatting.HTML,
		},
	)
	if err != nil {
		log.Errorf("[Bot] Failed to send startup message to log group: %v", err)
		log.Warn("[Bot] Continuing without log channel notifications")
	}

	if username == "" {
		log.Infof("[Bot] Bot has been started in %s mode...", mode)
	} else {
		log.Infof("[Bot] %s has been started in %s mode...", username, mode)
	}

	// Everything the captcha routes depend on is loaded: open the verify route (D-30).
	modules.MarkCaptchaWebReady()
}

func closeDBConnections() error {
	err := db.Close()
	if err != nil {
		log.Errorf("[Shutdown] Failed to close database connections: %v", err)
		return fmt.Errorf("failed to close database: %w", err)
	}
	log.Info("[Shutdown] Database connections closed successfully")
	return nil
}
