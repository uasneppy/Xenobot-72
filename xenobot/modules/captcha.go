package modules

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/callbackquery"
	"github.com/eko/gocache/lib/v4/store"
	"github.com/mojocn/base64Captcha"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/advthresholds"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/captchaweb"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/tracing"
)

var captchaMemberRetryDelay = 300 * time.Millisecond

func isTransientMemberError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "user not found") || strings.Contains(s, "user_id_invalid") || strings.Contains(s, "participant_id_invalid")
}

var captchaModule = moduleStruct{moduleName: "Captcha"}

type fixedStringCaptchaDriver struct {
	*base64Captcha.DriverString
	content string
}

func (d *fixedStringCaptchaDriver) GenerateIdQuestionAnswer() (id, q, a string) {
	id = base64Captcha.RandomId()
	return id, d.content, d.content
}

type noopCaptchaStore struct{}

func (noopCaptchaStore) Set(id string, value string) error {
	return nil
}

func (noopCaptchaStore) Get(id string, clear bool) string {
	return ""
}

func (noopCaptchaStore) Verify(id, answer string, clear bool) bool {
	return false
}

func newMathImageCaptchaDriver(question string) *fixedStringCaptchaDriver {
	return &fixedStringCaptchaDriver{
		DriverString: base64Captcha.NewDriverString(
			80,
			240,
			0,
			0,
			len(question),
			question,
			nil,
			nil,
			[]string{},
		),
		content: question,
	}
}

func messageTypeToString(tr *i18n.Translator, messageType int) string {
	var key string
	switch messageType {
	case db.TEXT:
		key = "message_type_text"
	case db.STICKER:
		key = "message_type_sticker"
	case db.DOCUMENT:
		key = "message_type_document"
	case db.PHOTO:
		key = "message_type_photo"
	case db.AUDIO:
		key = "message_type_audio"
	case db.VOICE:
		key = "message_type_voice"
	case db.VIDEO:
		key = "message_type_video"
	case db.VIDEO_NOTE:
		key = "message_type_video_note"
	default:
		key = "message_type_unknown"
	}
	text, _ := tr.GetString(key)
	return text
}

const (
	// captchaOptionCount is how many answers a math or text captcha offers.
	captchaOptionCount      = 8
	captchaMaxRefreshes     = 3
	captchaRefreshCooldownS = 5
)

var (
	captchaLifecycleOnce sync.Once
	captchaLifecycleErr  error
	captchaLifecycleMu   sync.Mutex
	captchaLifecycleWG   sync.WaitGroup
	captchaLifecycleCtx  context.Context
	captchaLifecycleStop context.CancelFunc
	captchaLifecycleDone bool
	errCaptchaDisabled   = errors.New("captcha disabled")
	errCaptchaStopped    = errors.New("captcha lifecycle already stopped")

	// captchaProcessStart tells an attempt that may come from a build whose challenge mute had no
	// end date (captchaMuteOwner).
	captchaProcessStart = time.Now()
)

// StartCaptchaLifecycle restores persisted attempts and starts the cleanup workers.
func StartCaptchaLifecycle(bot *gotgbot.Bot) error {
	if bot == nil {
		return errors.New("captcha lifecycle requires a bot")
	}
	captchaLifecycleOnce.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		captchaLifecycleMu.Lock()
		if captchaLifecycleDone {
			captchaLifecycleErr = errCaptchaStopped
			captchaLifecycleMu.Unlock()
			cancel()
			return
		}
		captchaLifecycleCtx = ctx
		captchaLifecycleStop = cancel
		captchaLifecycleMu.Unlock()

		captchaLifecycleErr = runOrphanedCaptchaRecovery(bot)
		if captchaLifecycleErr == nil {
			startCaptchaWorkers(bot)
		} else {
			StopCaptchaLifecycle()
		}
	})

	captchaLifecycleMu.Lock()
	defer captchaLifecycleMu.Unlock()
	if captchaLifecycleErr != nil {
		return captchaLifecycleErr
	}
	if captchaLifecycleDone {
		return errCaptchaStopped
	}
	return nil
}

func StopCaptchaLifecycle() {
	captchaLifecycleMu.Lock()
	captchaLifecycleDone = true
	stop := captchaLifecycleStop
	captchaLifecycleMu.Unlock()
	if stop != nil {
		stop()
	}
	captchaLifecycleWG.Wait()
}

func startCaptchaLifecycleTask(task func(context.Context)) bool {
	captchaLifecycleMu.Lock()
	if captchaLifecycleCtx == nil || captchaLifecycleDone {
		captchaLifecycleMu.Unlock()
		return false
	}
	ctx := captchaLifecycleCtx
	captchaLifecycleWG.Add(1)
	captchaLifecycleMu.Unlock()

	go func() {
		defer captchaLifecycleWG.Done()
		defer error_handling.RecoverFromPanic("captchaLifecycleTask", "captcha")
		task(ctx)
	}()
	return true
}

func isPermanentTelegramError(err error) bool {
	if err == nil {
		return false
	}
	errStr := err.Error()
	permanentErrors := []string{
		"message to delete not found",
		"message can't be deleted",
		"bot was kicked",
		"chat not found",
		"group chat was deactivated",
		"bot is not a member",
		"CHAT_NOT_FOUND",
		"PEER_ID_INVALID",
	}
	for _, pe := range permanentErrors {
		if strings.Contains(errStr, pe) {
			return true
		}
	}
	return false
}

func isPermanentUnmuteError(err error) bool {
	// An unreadable requirement hold is a database fault that passes: the member stays muted and the
	// retry stays scheduled, so it is never permanent.
	if err == nil || errors.Is(err, errMemberReqHoldUnreadable) {
		return false
	}
	errStr := strings.ToLower(err.Error())
	permanentErrors := []string{
		"user not found",
		"user_not_participant",
		"group chat was deactivated",
		"user is an administrator",
	}
	for _, pe := range permanentErrors {
		if strings.Contains(errStr, pe) {
			return true
		}
	}
	return false
}

func runOrphanedCaptchaRecovery(bot *gotgbot.Bot) error {
	log.Info("[CaptchaRecovery] Starting orphaned captcha recovery...")

	attempts, err := captcha.GetAllPendingCaptchaAttempts()
	if err != nil {
		return fmt.Errorf("load pending captcha attempts: %w", err)
	}

	if len(attempts) == 0 {
		log.Info("[CaptchaRecovery] No orphaned captchas found")
		return nil
	}

	log.Infof("[CaptchaRecovery] Found %d orphaned captcha attempts to process", len(attempts))

	var (
		expiredCount int
		resumedCount int
	)

	for _, attempt := range attempts {
		// An attempt whose challenge was never posted is treated like any other: it may be a join
		// another replica is still sending (C4), and unmuting it would let a raid in unasked.
		if time.Now().Before(attempt.ExpiresAt) {
			scheduleCaptchaTimeout(bot, attempt)
			resumedCount++
			continue
		}

		handled, err := expireCaptchaAttempt(bot, attempt)
		if err != nil {
			log.Warnf("[CaptchaRecovery] Failed to expire attempt %d; will retry: %v", attempt.ID, err)
		} else if handled {
			expiredCount++
		}
	}

	log.Infof("[CaptchaRecovery] Completed: %d expired, %d resumed", expiredCount, resumedCount)
	return nil
}

func releaseIncompleteCaptchaAttempt(bot *gotgbot.Bot, attempt *db.CaptchaAttempts) (bool, error) {
	claimed, deleteErr := captcha.ReleaseCaptchaAttemptAtomic(attempt.ID, attempt.UserID, attempt.ChatID)
	if deleteErr != nil || !claimed {
		return false, deleteErr
	}
	_, unmuteErr := liftCaptchaChallengeMute(bot, attempt)
	if isPermanentUnmuteError(unmuteErr) {
		return true, errors.Join(unmuteErr, captcha.DeleteMutedUser(attempt.UserID, attempt.ChatID))
	}
	return true, unmuteErr
}

// captchaMuteOwnership is whose restriction a member with a captcha attempt is under.
type captchaMuteOwnership int

const (
	// captchaMuteForeign: banned, gone, or muted by someone other than the captcha.
	captchaMuteForeign captchaMuteOwnership = iota
	// captchaMuteOwn: the challenge mute, or a plain member it never reached.
	captchaMuteOwn
	// captchaMuteGone: someone replaced the challenge mute with a restriction that lets them write.
	captchaMuteGone
)

// captchaMuteOwner reads the live record of a member with an attempt. marker is what a schedule for
// their unmute must carry. The challenge mute ends at captcha.ChallengeMuteUntil, so a mute an admin
// placed meanwhile, one with no end date included, is told apart.
func captchaMuteOwner(live gotgbot.MergedChatMember, attempt *db.CaptchaAttempts) (owner captchaMuteOwnership, marker int64) {
	marker = captcha.ChallengeMuteUntil(attempt.CreatedAt)
	switch {
	case captchaScheduleOwnsMute(live, marker):
		return captchaMuteOwn, marker
	case attempt.CreatedAt.Before(captchaProcessStart) && captchaScheduleOwnsMute(live, 0):
		return captchaMuteOwn, 0
	case live.Status == gotgbot.ChatMemberStatusRestricted && live.CanSendMessages:
		return captchaMuteGone, marker
	}
	return captchaMuteForeign, marker
}

// liftCaptchaChallengeMute unmutes the member of an attempt this call has claimed, after a live read:
// a ban or a mute someone else placed while the captcha was pending is never replaced. kept reports
// one. On an error the unmute the claim scheduled stays for the worker, which reads the member too.
func liftCaptchaChallengeMute(bot *gotgbot.Bot, attempt *db.CaptchaAttempts) (kept bool, err error) {
	member, err := bot.GetChatMember(attempt.ChatID, attempt.UserID, nil)
	if err != nil {
		return false, fmt.Errorf("read user %d: %w", attempt.UserID, err)
	}
	owner, marker := captchaMuteOwner(member.MergeChatMember(), attempt)
	if owner == captchaMuteOwn {
		return false, restoreCaptchaPermissions(bot, attempt.ChatID, attempt.UserID, marker)
	}
	if err := captcha.DeleteMutedUser(attempt.UserID, attempt.ChatID); err != nil {
		log.Errorf("[Captcha] Failed to clear the scheduled unmute of user %d in chat %d: %v", attempt.UserID, attempt.ChatID, err)
	}
	return owner == captchaMuteForeign, nil
}

// secureIntn returns a cryptographically secure random integer in [0, max).
// If max <= 0, it returns 0. On persistent entropy failure it returns an error
// instead of falling back to a predictable PRNG.
func secureIntn(max int) (int, error) {
	if max <= 0 {
		return 0, nil
	}
	const maxRetries = 10
	for i := 0; i < maxRetries; i++ {
		n, err := crand.Int(crand.Reader, big.NewInt(int64(max)))
		if err == nil {
			return int(n.Int64()), nil
		}
	}
	return 0, fmt.Errorf("secureIntn: exhausted retries for crypto/rand.Int (max=%d)", max)
}

func secureShuffleStrings(values []string) error {
	for i := len(values) - 1; i > 0; i-- {
		j, err := secureIntn(i + 1)
		if err != nil {
			return err
		}
		values[i], values[j] = values[j], values[i]
	}
	return nil
}

func (moduleStruct) viewPendingMessages(bot *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	user := chat_status.RequireUser(bot, ctx)
	if user == nil {
		return ext.EndGroups
	}

	if !chat_status.RequireUserAdmin(bot, ctx, nil, user.Id) {
		chat_status.NewPermissionResponder(bot).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return ext.EndGroups
	}

	if len(ctx.Args()) < 2 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_pending_usage")
		_, err := msg.Reply(bot, text, formatting.Shtml())
		return err
	}

	targetUserID := extraction.ExtractUser(bot, ctx)
	if targetUserID == 0 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_invalid_user")
		_, err := msg.Reply(bot, text, formatting.Shtml())
		return err
	}

	messages, err := captcha.GetStoredMessagesForUser(targetUserID, chat.Id)
	if err != nil || len(messages) == 0 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_no_pending_messages")
		_, err := msg.Reply(bot, text, formatting.Shtml())
		return err
	}

	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	var response strings.Builder
	headerText, _ := tr.GetString("captcha_pending_messages_header")
	fmt.Fprintf(&response, captchaHeldLine(headerText, "", "\n\n"), targetUserID)

	for i, msg := range messages {
		typeText, _ := tr.GetString("captcha_pending_message_type")
		fmt.Fprintf(&response, captchaHeldLine(typeText, "", "\n"), i+1, messageTypeToString(tr, msg.MessageType))
		if msg.Caption != "" {
			captionText, _ := tr.GetString("captcha_pending_message_caption")
			fmt.Fprintf(&response, captchaHeldLine(captionText, "   ", "\n"), html.EscapeString(msg.Caption))
		}
		if msg.Content != "" && msg.MessageType == db.TEXT {
			preview := msg.Content
			if runes := []rune(preview); len(runes) > 100 {
				preview = string(runes[:100]) + "..."
			}
			contentText, _ := tr.GetString("captcha_pending_message_content")
			fmt.Fprintf(&response, captchaHeldLine(contentText, "   ", "\n"), html.EscapeString(preview))
		}
		timeText, _ := tr.GetString("captcha_pending_message_time")
		fmt.Fprintf(&response, captchaHeldLine(timeText, "   ", "\n\n"), formatChatTime(msg.CreatedAt, chatClockOf(chat.Id), "15:04:05"))
	}

	_, err = msg.Reply(bot, response.String(), formatting.Shtml())
	return err
}

func (moduleStruct) clearPendingMessages(bot *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	user := chat_status.RequireUser(bot, ctx)
	if user == nil {
		return ext.EndGroups
	}

	if !chat_status.RequireUserAdmin(bot, ctx, nil, user.Id) {
		chat_status.NewPermissionResponder(bot).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return ext.EndGroups
	}
	if !requireRestrictRight(bot, ctx, chat, user.Id) {
		return ext.EndGroups
	}

	args := ctx.Args()[1:]
	if len(args) < 1 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_clear_usage")
		_, err := msg.Reply(bot, text, formatting.Shtml())
		return err
	}

	targetUserID := extraction.ExtractUser(bot, ctx)
	if targetUserID == 0 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_invalid_user")
		_, err := msg.Reply(bot, text, formatting.Shtml())
		return err
	}

	held, _ := captcha.GetStoredMessagesForUser(targetUserID, chat.Id)
	err := captcha.DeleteStoredMessagesForUser(targetUserID, chat.Id)
	if err != nil {
		log.Errorf("Failed to delete stored messages for user %d in chat %d: %v", targetUserID, chat.Id, err)
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_clear_failed")
		_, err := msg.Reply(bot, text, formatting.Shtml())
		return err
	}

	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	if len(held) > 0 {
		logAdminAction(bot, chat, logKnown(logActorOf(ctx, user)), "🧹", "log_t_captcha_clear", logSubjectID(targetUserID),
			func(_ logView, p *logPost) {
				p.Lines = append(p.Lines, logLine{"log_l_count", strconv.Itoa(len(held))})
			})
	}
	text, _ := tr.GetString("captcha_clear_success",
		i18n.TranslationParams{"user_id": targetUserID})
	_, err = msg.Reply(bot, text, formatting.Shtml())
	return err
}

func captchaAdminGate(bot *gotgbot.Bot, ctx *ext.Context, requireBotAdmin bool) (*gotgbot.User, bool) {
	user := chat_status.RequireUser(bot, ctx)
	if user == nil {
		return nil, false
	}
	if !chat_status.RequireGroup(bot, ctx, nil) {
		chat_status.NewPermissionResponder(bot).Respond(ctx, "chat_status_group_only_error", "", chat_status.WithReply())
		return nil, false
	}
	if !chat_status.RequireUserAdmin(bot, ctx, nil, user.Id) {
		chat_status.NewPermissionResponder(bot).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
		return nil, false
	}
	if requireBotAdmin && !chat_status.RequireBotAdmin(bot, ctx, nil) {
		chat_status.NewPermissionResponder(bot).Respond(ctx, "chat_status_bot_not_admin", "", chat_status.WithReply())
		return nil, false
	}
	return user, true
}

func (moduleStruct) captchaCommand(bot *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	user, ok := captchaAdminGate(bot, ctx, true)
	if !ok {
		return ext.EndGroups
	}
	args := ctx.Args()[1:]
	if len(args) > 0 && !requireRestrictRight(bot, ctx, chat, user.Id) {
		return ext.EndGroups
	}

	if len(args) == 0 {
		settings, err := captcha.GetCaptchaSettingsContext(tracing.UpdateContext(ctx), chat.Id)
		if err != nil {
			log.Errorf("[Captcha] Failed to get settings for chat %d: %v", chat.Id, err)
			return ext.EndGroups
		}
		status := "disabled"
		if settings.Enabled {
			status = "enabled"
		}

		timeout := effectiveCaptchaTimeout(tracing.UpdateContext(ctx), chat.Id, settings.Timeout)

		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		statusUsage, _ := tr.GetString("captcha_status_usage")
		header, _ := tr.GetString("captcha_settings_header")
		statusLine, _ := tr.GetString("captcha_settings_status", i18n.TranslationParams{"s": status})
		modeLine, _ := tr.GetString("captcha_settings_mode", i18n.TranslationParams{"s": settings.CaptchaMode})
		timeoutLine, _ := tr.GetString("captcha_settings_timeout", i18n.TranslationParams{"d": timeout})
		actionLine, _ := tr.GetString("captcha_settings_failure_action", i18n.TranslationParams{"s": settings.FailureAction})
		attemptsLine, _ := tr.GetString("captcha_settings_max_attempts", i18n.TranslationParams{"d": settings.MaxAttempts})

		text := fmt.Sprintf(
			"%s\n%s\n%s\n%s\n%s\n%s\n\n%s",
			header, statusLine, modeLine, timeoutLine, actionLine, attemptsLine, statusUsage,
		)

		_, err = msg.Reply(bot, text, formatting.Shtml())
		return err
	}

	defer commandAudit(bot, ctx, chat, settingsPageCaptcha).done()
	switch strings.ToLower(args[0]) {
	case "on", "enable", "yes":
		return captchaEnabledReply(bot, ctx, true)

	case "off", "disable", "no":
		return captchaEnabledReply(bot, ctx, false)

	default:
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_usage")
		_, err := msg.Reply(bot, text, formatting.Shtml())
		return err
	}
}

// captchaEnabledReply runs applyCaptchaEnabled for /captcha on|off and sends the reply the
// command has always sent for each outcome.
func captchaEnabledReply(bot *gotgbot.Bot, ctx *ext.Context, on bool) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	result := applyCaptchaEnabled(bot, chat.Id, on)
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	switch result.Outcome {
	case captchaSaveFailed:
		text, _ := tr.GetString(result.Key)
		if _, replyErr := msg.Reply(bot, text, nil); replyErr != nil {
			log.Warnf("[Captcha] Failed to send captcha switch error message in chat %d: %v", chat.Id, replyErr)
		}
		return result.Err
	case captchaCleanupFailed:
		text, _ := tr.GetString(result.Key)
		_, _ = msg.Reply(bot, text, nil)
		return result.Err
	}

	key := "captcha_disabled_success"
	if on {
		key = "captcha_enabled_success"
	}
	text, _ := tr.GetString(key)
	_, err := msg.Reply(bot, text, formatting.Shtml())
	return err
}

// applyCaptchaEnabled is the one path that switches a group's captcha on or off, called by
// /captcha and by the settings menu. Turning it off also runs disableCaptchaForChat, which
// releases the pending attempts, deletes their challenges and restores the muted members. A
// failed write is captchaSaveFailed with nothing changed; a failed cleanup is
// captchaCleanupFailed with the switch already saved, as /captcha off has always reported it.
func applyCaptchaEnabled(b *gotgbot.Bot, chatID int64, on bool) captchaApplyResult {
	if err := captcha.SetCaptchaEnabled(chatID, on); err != nil {
		key := "captcha_enable_failed"
		if !on {
			key = "captcha_disable_failed"
		}
		return captchaApplyResult{Outcome: captchaSaveFailed, Key: key, Err: err}
	}
	if !on {
		if err := disableCaptchaForChat(b, chatID); err != nil {
			log.Errorf("[Captcha] Failed to clean up chat %d after disabling captcha: %v", chatID, err)
			return captchaApplyResult{Outcome: captchaCleanupFailed, Key: "captcha_disable_failed", Err: err}
		}
	}
	return captchaReadBack(chatID, "a switch change")
}

// captchaReadBack reads the stored row after a successful write. A failed read-back is only
// logged: the write itself succeeded.
func captchaReadBack(chatID int64, what string) captchaApplyResult {
	result := captchaApplyResult{Outcome: captchaApplied}
	settings, err := captcha.GetCaptchaSettingsContext(context.Background(), chatID)
	if err != nil {
		log.Warnf("[Captcha] read back settings of chat %d after %s: %v", chatID, what, err)
		return result
	}
	result.Settings = settings
	return result
}

func disableCaptchaForChat(bot *gotgbot.Bot, chatID int64) error {
	attempts, err := captcha.GetCaptchaAttemptsForChat(chatID)
	if err != nil {
		return err
	}
	mutedUsers, err := captcha.GetMutedUsersForChat(chatID)
	if err != nil {
		return err
	}

	// usersToRestore maps a member to the schedule of the captcha mute on them (MAL-02).
	usersToRestore := make(map[int64]*models.CaptchaMutedUsers, len(attempts)+len(mutedUsers))
	for _, user := range mutedUsers {
		usersToRestore[user.UserID] = user
	}
	pending := make(map[int64]*db.CaptchaAttempts, len(attempts))
	var cleanupErr error
	for _, attempt := range attempts {
		claimed, err := captcha.ReleaseCaptchaAttemptAtomic(attempt.ID, attempt.UserID, chatID)
		if err != nil {
			cleanupErr = errors.Join(cleanupErr, err)
			continue
		}
		if !claimed {
			continue
		}
		if attempt.MessageID > 0 {
			if err := helpers.DeleteMessageWithErrorHandling(bot, chatID, attempt.MessageID); err != nil && !isPermanentTelegramError(err) {
				cleanupErr = errors.Join(cleanupErr, err)
			}
		}
		// A pending attempt means the challenge mute, which replaced any earlier captcha mute.
		usersToRestore[attempt.UserID] = nil
		pending[attempt.UserID] = attempt
	}
	for userID, row := range usersToRestore {
		// The schedule is a snapshot, as for the unmute worker (C3): a restrict on a banned
		// member would replace the ban, and one on a member someone else restricted since would
		// replace that restriction, so the member is read live first.
		member, liveErr := bot.GetChatMember(chatID, userID, nil)
		if liveErr != nil {
			// The schedule stays (the release wrote a due-now row for an attempt), so the unmute
			// worker tries again later.
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("read user %d: %w", userID, liveErr))
			continue
		}
		live := member.MergeChatMember()
		var owns bool
		var marker int64
		if row != nil {
			owns, marker = captchaRowOwnsMute(live, row)
		}
		if attempt := pending[userID]; attempt != nil {
			var owner captchaMuteOwnership
			owner, marker = captchaMuteOwner(live, attempt)
			owns = owner == captchaMuteOwn
		}
		if !owns {
			if err := captcha.DeleteMutedUser(userID, chatID); err != nil {
				cleanupErr = errors.Join(cleanupErr, err)
			}
			continue
		}
		if err := restoreCaptchaPermissions(bot, chatID, userID, marker); err != nil {
			cleanupErr = errors.Join(cleanupErr, err)
		}
	}
	return cleanupErr
}

// captchaScheduleOwnsMute reports whether a captcha unmute schedule may still lift the live
// member's restriction (MAL-02). A member who is no longer in the group (left, kicked) is never
// restricted, because that would replace a ban. A plain member has nothing to replace. A
// restricted member is the captcha's only while the restriction is the captcha's own: with a
// marker, its end date must be that marker (restrictChatMember replaces the whole restriction, so
// an admin's mute placed since has another end date); without one (rows from before the marker
// existed) the restriction must have no end date.
func captchaScheduleOwnsMute(live gotgbot.MergedChatMember, marker int64) bool {
	switch live.Status {
	case gotgbot.ChatMemberStatusMember:
		return true
	case gotgbot.ChatMemberStatusRestricted:
		if marker != 0 {
			return memberReqUntilMatches(live.UntilDate, marker)
		}
		return live.UntilDate == 0
	default:
		return false
	}
}

// captchaRowOwnsMute is captchaScheduleOwnsMute for a stored schedule, with the marker of the mute that is
// live. The schedule of an attempt that may come from a build whose challenge mute had no end date
// owns such a mute too, as captchaMuteOwner has it for the attempt itself.
func captchaRowOwnsMute(live gotgbot.MergedChatMember, row *models.CaptchaMutedUsers) (owns bool, marker int64) {
	if captchaScheduleOwnsMute(live, row.MuteUntil) {
		return true, row.MuteUntil
	}
	createdAt, challenge := captcha.ChallengeMuteCreatedAt(row)
	return challenge && createdAt.Before(captchaProcessStart) && captchaScheduleOwnsMute(live, 0), 0
}

func (moduleStruct) captchaModeCommand(bot *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	user, ok := captchaAdminGate(bot, ctx, false)
	if !ok {
		return ext.EndGroups
	}
	args := ctx.Args()[1:]
	if len(args) > 0 && !requireRestrictRight(bot, ctx, chat, user.Id) {
		return ext.EndGroups
	}

	if len(args) == 0 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_mode_specify")
		_, err := msg.Reply(bot, text, formatting.Shtml())
		return err
	}

	mode := strings.ToLower(args[0])
	defer commandAudit(bot, ctx, chat, settingsPageCaptcha).done()
	result := applyCaptchaMode(bot, chat.Id, mode)
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	switch result.Outcome {
	case captchaInvalid, captchaRefused:
		text, _ := tr.GetString(result.Key)
		_, err := msg.Reply(bot, text, formatting.Shtml())
		return err
	case captchaSaveFailed:
		text, _ := tr.GetString(result.Key)
		if _, replyErr := msg.Reply(bot, text, formatting.Shtml()); replyErr != nil {
			log.Warnf("[Captcha] Failed to send mode error message in chat %d: %v", chat.Id, replyErr)
		}
		return result.Err
	}

	modeDesc, _ := tr.GetString("captcha_mode_math_desc")
	switch mode {
	case "text":
		modeDesc, _ = tr.GetString("captcha_mode_text_desc")
	case "turnstile":
		modeDesc, _ = tr.GetString("captcha_mode_turnstile_desc")
	}

	textTemplate, _ := tr.GetString("captcha_mode_set_formatted")
	text := fmt.Sprintf(textTemplate, mode, modeDesc)
	_, err := msg.Reply(bot, text, formatting.Shtml())
	return err
}

// applyCaptchaMode is the one path that changes a group's captcha mode, called by
// /captchamode and by the settings menu. The mode is lower-cased and must be math, text or
// turnstile. Turnstile is stored only when captchaWebModeRefusal finds nothing against it
// (D-05, D-09 of Phase 8): a group switched to a mode that could only fall back would be a
// setting that lies. Nothing is written on a refusal.
func applyCaptchaMode(b *gotgbot.Bot, chatID int64, mode string) captchaApplyResult {
	mode = strings.ToLower(mode)
	if mode != "math" && mode != "text" && mode != "turnstile" {
		return captchaApplyResult{Outcome: captchaInvalid, Key: "captcha_mode_invalid"}
	}
	if mode == "turnstile" {
		if refusal := captchaWebModeRefusal(b, &gotgbot.Chat{Id: chatID}); refusal != "" {
			return captchaApplyResult{Outcome: captchaRefused, Key: refusal}
		}
	}
	if err := captcha.SetCaptchaMode(chatID, mode); err != nil {
		if errors.Is(err, captcha.ErrInvalidCaptchaMode) {
			return captchaApplyResult{Outcome: captchaSaveFailed, Key: "captcha_invalid_mode_error", Err: err}
		}
		return captchaApplyResult{Outcome: captchaSaveFailed, Key: "captcha_mode_failed", Err: err}
	}
	return captchaReadBack(chatID, "a mode change")
}

// captchaWebInstalled is the first Turnstile condition: a web captcha runtime is installed,
// the bot has a username and the runtime has a Redis client. It does no I/O, so the settings
// page can mark Turnstile unavailable without waiting, and captchaWebModeRefusal starts with
// it so the page and the command never disagree.
func captchaWebInstalled(bot *gotgbot.Bot) bool {
	return captchaWebRuntimeInstalled(captchaWebCurrent.Load(), bot)
}

// captchaWebRuntimeInstalled is captchaWebInstalled for a runtime the caller already loaded,
// so a caller that goes on to use the runtime judges and uses the same one.
func captchaWebRuntimeInstalled(rt *captchaWebRuntime, bot *gotgbot.Bot) bool {
	return rt != nil && bot != nil && bot.Username != "" && rt.cfg.Redis != nil
}

// captchaWebModeRefusal decides whether /captchamode turnstile may be stored in chat and
// returns the locale key of the reason when it may not, or "" when it may. The order is the
// contract: no installed runtime (the web captcha's settings are not all set, or the bot
// has no username), then a fresh Redis PING within captchaweb.RedisTimeout (not the memo
// of captchaWebAvailable: the admin deserves a live answer), then the bot's own rights by a
// live getChatMember, never the admin cache. The math and text captcha need the same right
// to mute and unmute, and an unknown answer refuses.
func captchaWebModeRefusal(bot *gotgbot.Bot, chat *gotgbot.Chat) string {
	rt := captchaWebCurrent.Load()
	if !captchaWebRuntimeInstalled(rt, bot) {
		return "captcha_web_refuse_not_configured"
	}

	pingCtx, cancel := context.WithTimeout(context.Background(), captchaweb.RedisTimeout)
	defer cancel()
	if err := rt.cfg.Redis.Ping(pingCtx).Err(); err != nil {
		return "captcha_web_refuse_no_redis"
	}

	member, result, err := chat_status.FetchBotMember(bot, chat.Id)
	if result == chat_status.BotMemberUnknown {
		log.Warnf("[Captcha] bot rights check in chat %d failed: %v", chat.Id, err)
		return "captcha_web_refuse_no_rights"
	}
	if result == chat_status.BotMemberMissing ||
		(member.Status != gotgbot.ChatMemberStatusCreator &&
			(member.Status != gotgbot.ChatMemberStatusAdministrator || !member.CanRestrictMembers)) {
		return "captcha_web_refuse_no_rights"
	}
	return ""
}

func (moduleStruct) captchaTimeCommand(bot *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	user, ok := captchaAdminGate(bot, ctx, false)
	if !ok {
		return ext.EndGroups
	}
	args := ctx.Args()[1:]
	if len(args) > 0 && !requireRestrictRight(bot, ctx, chat, user.Id) {
		return ext.EndGroups
	}

	if len(args) == 0 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_timeout_specify")
		_, err := msg.Reply(bot, text, nil)
		return err
	}

	timeout64, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_timeout_invalid")
		_, err = msg.Reply(bot, text, nil)
		return err
	}

	defer commandAudit(bot, ctx, chat, settingsPageCaptcha).done()
	result := applyCaptchaTimeout(tracing.UpdateContext(ctx), chat.Id, timeout64)
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	switch result.Outcome {
	case captchaInvalid:
		text, _ := tr.GetString(result.Key)
		_, err = msg.Reply(bot, text, nil)
		return err
	case captchaSaveFailed:
		text, _ := tr.GetString(result.Key)
		if _, replyErr := msg.Reply(bot, text, formatting.Shtml()); replyErr != nil {
			log.Warnf("[Captcha] Failed to send timeout error message in chat %d: %v", chat.Id, replyErr)
		}
		return result.Err
	}

	text, _ := tr.GetString("captcha_timeout_set_success", i18n.TranslationParams{"d": int(timeout64)})
	_, err = msg.Reply(bot, text, formatting.Shtml())
	return err
}

// captchaApplyOutcome says how an apply function ended. The zero value is success.
type captchaApplyOutcome int

const (
	// captchaApplied means the change was validated and stored.
	captchaApplied captchaApplyOutcome = iota
	// captchaInvalid means the value was refused before anything was written.
	captchaInvalid
	// captchaSaveFailed means the repository refused or failed the write.
	captchaSaveFailed
	// captchaRefused means a setting-specific refusal stopped the change before any write;
	// Key says which.
	captchaRefused
	// captchaCleanupFailed means the switch was saved but the follow-up cleanup failed.
	captchaCleanupFailed
)

// captchaApplyResult is what an apply function reports to its callers: the command turns it
// into a reply, the settings menu into a redraw or a notice.
type captchaApplyResult struct {
	Outcome captchaApplyOutcome
	// Key is the exact locale key the command replies with for a refusal or a failure. It
	// is empty on success.
	Key string
	// Settings is the stored row read back after a successful write (nil on failure, and
	// when the read-back itself failed although the write succeeded).
	Settings *models.CaptchaSettings
	// Err is the repository error of a failed write.
	Err error
}

// effectiveCaptchaTimeout returns the captcha timeout in minutes for chatID: the extended
// override stored in chat_advanced_thresholds (11..60 min) when set, otherwise baseTimeout
// (captcha_settings.timeout, 1..10 min) (P28-02).
func effectiveCaptchaTimeout(ctx context.Context, chatID int64, baseTimeout int) int {
	return advCaptchaTimeout(advThresholdsFor(ctx, chatID), baseTimeout)
}

// applyCaptchaTimeout is the one path that changes a group's captcha time limit, called by
// /captchatime and by the settings menu. It validates the range, writes through
// captcha.SetCaptchaTimeout (which invalidates the settings cache), clears any active
// extended captcha_timeout_mins override so the new 1..10 minute limit takes effect
// immediately, and reads the stored row back.
func applyCaptchaTimeout(ctx context.Context, chatID int64, minutes int64) captchaApplyResult {
	if minutes < 1 || minutes > 10 {
		return captchaApplyResult{Outcome: captchaInvalid, Key: "captcha_timeout_invalid"}
	}
	if err := captcha.SetCaptchaTimeout(chatID, int(minutes)); err != nil {
		if errors.Is(err, captcha.ErrInvalidTimeout) {
			return captchaApplyResult{Outcome: captchaSaveFailed, Key: "captcha_timeout_range_error", Err: err}
		}
		return captchaApplyResult{Outcome: captchaSaveFailed, Key: "captcha_timeout_failed", Err: err}
	}
	if advThresholdsFor(ctx, chatID).CaptchaTimeoutMins > 0 {
		if err := advThresholdsWrites.ResetField(ctx, chatID, advthresholds.FieldCaptchaTimeout, 0); err != nil {
			log.Warnf("[Captcha] failed to clear extended captcha timeout override of chat %d: %v", chatID, err)
			return captchaApplyResult{Outcome: captchaSaveFailed, Key: "captcha_timeout_failed", Err: err}
		}
	}
	result := captchaApplyResult{Outcome: captchaApplied}
	settings, err := captcha.GetCaptchaSettingsContext(ctx, chatID)
	if err != nil {
		log.Warnf("[Captcha] read back settings of chat %d after a timeout change: %v", chatID, err)
		return result
	}
	result.Settings = settings
	return result
}

func (moduleStruct) captchaActionCommand(bot *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	user, ok := captchaAdminGate(bot, ctx, false)
	if !ok {
		return ext.EndGroups
	}
	args := ctx.Args()[1:]
	if len(args) > 0 && !requireRestrictRight(bot, ctx, chat, user.Id) {
		return ext.EndGroups
	}

	if len(args) == 0 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_action_specify")
		_, err := msg.Reply(bot, text, formatting.Shtml())
		return err
	}

	action := strings.ToLower(args[0])
	defer commandAudit(bot, ctx, chat, settingsPageCaptcha).done()
	result := applyCaptchaAction(chat.Id, action)
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	switch result.Outcome {
	case captchaInvalid:
		text, _ := tr.GetString(result.Key)
		_, err := msg.Reply(bot, text, formatting.Shtml())
		return err
	case captchaSaveFailed:
		text, _ := tr.GetString(result.Key)
		if _, replyErr := msg.Reply(bot, text, formatting.Shtml()); replyErr != nil {
			log.Warnf("[Captcha] Failed to send action error message in chat %d: %v", chat.Id, replyErr)
		}
		return result.Err
	}

	text, _ := tr.GetString("captcha_action_set_success", i18n.TranslationParams{"s": action})
	_, err := msg.Reply(bot, text, formatting.Shtml())
	return err
}

// applyCaptchaAction is the one path that changes what happens to a member who fails the
// captcha, called by /captchaaction and by the settings menu. The action is lower-cased and
// must be kick, ban or mute; anything else is refused before a write.
func applyCaptchaAction(chatID int64, action string) captchaApplyResult {
	action = strings.ToLower(action)
	if action != "kick" && action != "ban" && action != "mute" {
		return captchaApplyResult{Outcome: captchaInvalid, Key: "captcha_action_invalid"}
	}
	if err := captcha.SetCaptchaFailureAction(chatID, action); err != nil {
		if errors.Is(err, captcha.ErrInvalidFailureAction) {
			return captchaApplyResult{Outcome: captchaSaveFailed, Key: "captcha_invalid_action_error", Err: err}
		}
		return captchaApplyResult{Outcome: captchaSaveFailed, Key: "captcha_action_failed", Err: err}
	}
	return captchaReadBack(chatID, "a failure action change")
}

func (moduleStruct) captchaMaxAttemptsCommand(bot *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	user, ok := captchaAdminGate(bot, ctx, true)
	if !ok {
		return ext.EndGroups
	}
	args := ctx.Args()[1:]
	if len(args) > 0 && !requireRestrictRight(bot, ctx, chat, user.Id) {
		return ext.EndGroups
	}

	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	if len(args) == 0 {
		settings, err := captcha.GetCaptchaSettingsContext(tracing.UpdateContext(ctx), chat.Id)
		if err != nil {
			log.Errorf("[Captcha] Failed to get settings for chat %d: %v", chat.Id, err)
			return ext.EndGroups
		}
		text, _ := tr.GetString("captcha_max_attempts_current", map[string]any{
			"attempts": settings.MaxAttempts,
		})
		_, err = msg.Reply(bot, text, formatting.Shtml())
		return err
	}

	attempts64, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || attempts64 < 1 || attempts64 > 10 {
		text, _ := tr.GetString("captcha_max_attempts_invalid")
		_, err := msg.Reply(bot, text, formatting.Shtml())
		return err
	}
	attempts := int(attempts64)

	defer commandSetting(bot, chat, actorOfCommand(ctx), "log_w_captcha_attempts", captchaAttemptsRead(chat.Id))()
	if err := captcha.SetCaptchaMaxAttempts(chat.Id, attempts); err != nil {
		log.Errorf("Failed to set captcha max attempts: %v", err)
		text, _ := tr.GetString("captcha_internal_error")
		_, err := msg.Reply(bot, text, formatting.Shtml())
		return err
	}

	text, _ := tr.GetString("captcha_max_attempts_set", map[string]any{
		"attempts": attempts,
	})
	_, err = msg.Reply(bot, text, formatting.Shtml())
	return err
}

func generateMathCaptcha() (string, string, []string, error) {
	opIdx, err := secureIntn(3)
	if err != nil {
		return "", "", nil, err
	}
	operations := []string{"+", "-", "*"}
	operation := operations[opIdx]

	var a, b, answer int
	var question string

	switch operation {
	case "+":
		a0, err := secureIntn(50)
		if err != nil {
			return "", "", nil, err
		}
		b0, err := secureIntn(50)
		if err != nil {
			return "", "", nil, err
		}
		a = a0 + 1
		b = b0 + 1
		answer = a + b
		question = formatMathQuestion(a, b, operation)
	case "-":
		a0, err := secureIntn(50)
		if err != nil {
			return "", "", nil, err
		}
		a = a0 + 20
		bRaw, err := secureIntn(a)
		if err != nil {
			return "", "", nil, err
		}
		b = bRaw + 1
		answer = a - b
		question = formatMathQuestion(a, b, operation)
	case "*":
		a0, err := secureIntn(12)
		if err != nil {
			return "", "", nil, err
		}
		b0, err := secureIntn(12)
		if err != nil {
			return "", "", nil, err
		}
		a = a0 + 1
		b = b0 + 1
		answer = a * b
		question = formatMathQuestion(a, b, operation)
	}

	// The answer sits anywhere among 20 neighbouring numbers, so its rank among the options says nothing.
	below, err := secureIntn(20)
	if err != nil {
		return "", "", nil, err
	}
	lowest := max(answer-below, 0)
	options := []string{strconv.Itoa(answer)}
	for len(options) < captchaOptionCount {
		off, err := secureIntn(20)
		if err != nil {
			return "", "", nil, err
		}
		if wrongStr := strconv.Itoa(lowest + off); !slices.Contains(options, wrongStr) {
			options = append(options, wrongStr)
		}
	}

	if err := secureShuffleStrings(options); err != nil {
		return "", "", nil, err
	}

	return question, strconv.Itoa(answer), options, nil
}

func formatMathQuestion(a, b int, operation string) string {
	operator := operation
	if operation == "*" {
		// Use ASCII x instead of the multiplication symbol to avoid missing glyphs
		// in some embedded captcha fonts.
		operator = "x"
	}
	return fmt.Sprintf("%d %s %d", a, operator, b)
}

func generateTextCaptcha() (string, []byte, []string, error) {
	store := base64Captcha.DefaultMemStore

	driver := base64Captcha.NewDriverString(
		80,
		160,
		0,
		2,
		4,
		"234567890abcdefghjkmnpqrstuvwxyz",
		nil,
		nil,
		[]string{},
	)

	captcha := base64Captcha.NewCaptcha(driver, store)

	id, b64s, answer, err := captcha.Generate()
	if err != nil {
		return "", nil, nil, err
	}
	_ = id

	if strings.HasPrefix(b64s, "data:image/") {
		parts := strings.Split(b64s, ",")
		if len(parts) > 1 {
			b64s = parts[1]
		}
	}

	imageBytes, err := base64.StdEncoding.DecodeString(b64s)
	if err != nil {
		return "", nil, nil, err
	}

	options := []string{answer}
	characters := "234567890abcdefghjkmnpqrstuvwxyz"
	for len(options) < captchaOptionCount {
		decoy := ""
		for range len(answer) {
			idx, err := secureIntn(len(characters))
			if err != nil {
				return "", nil, nil, err
			}
			decoy += string(characters[idx])
		}
		if !slices.Contains(options, decoy) {
			options = append(options, decoy)
		}
	}

	if err := secureShuffleStrings(options); err != nil {
		return "", nil, nil, err
	}

	if !slices.Contains(options, answer) {
		log.Error("[Captcha] Generated text answer was missing from its options, regenerating")
		return generateTextCaptcha()
	}

	return answer, imageBytes, options, nil
}

func generateMathImageCaptcha() (string, []byte, []string, error) {
	question, answer, options, err := generateMathCaptcha()
	if err != nil {
		return "", nil, nil, err
	}

	// DriverString normally samples random characters from Source on Generate.
	// Wrap it so the rendered image always matches the computed math question.
	driver := newMathImageCaptchaDriver(question)

	captcha := base64Captcha.NewCaptcha(driver, noopCaptchaStore{})
	_, b64s, _, err := captcha.Generate()
	if err != nil {
		return "", nil, nil, err
	}

	if strings.HasPrefix(b64s, "data:image/") {
		parts := strings.Split(b64s, ",")
		if len(parts) > 1 {
			b64s = parts[1]
		}
	}
	imageBytes, err := base64.StdEncoding.DecodeString(b64s)
	if err != nil {
		return "", nil, nil, err
	}

	if !slices.Contains(options, answer) {
		log.Error("[Captcha] Generated math answer was missing from its options, regenerating")
		return generateMathImageCaptcha()
	}

	return answer, imageBytes, options, nil
}

func buildCaptchaKeyboard(attemptID uint, userID int64, refreshCount int, options []string, includeRefresh bool, refreshBtnText string) gotgbot.InlineKeyboardMarkup {
	var buttons [][]gotgbot.InlineKeyboardButton
	for _, option := range options {
		data, ok := mustCallbackData(
			"captcha_verify",
			map[string]string{
				"a": fmt.Sprint(attemptID),
				"r": fmt.Sprint(refreshCount),
				"u": fmt.Sprint(userID),
				"s": option,
			},
		)
		if !ok {
			log.WithFields(log.Fields{
				"attemptID": attemptID,
				"option":    option,
			}).Warn("[Captcha] Failed to encode verify button, omitting")
			continue
		}
		button := gotgbot.InlineKeyboardButton{
			Text:         option,
			CallbackData: data,
		}
		if last := len(buttons) - 1; last >= 0 && len(buttons[last]) < 2 {
			buttons[last] = append(buttons[last], button)
			continue
		}
		buttons = append(buttons, []gotgbot.InlineKeyboardButton{button})
	}
	if includeRefresh {
		if data, ok := mustCallbackData(
			"captcha_refresh",
			map[string]string{
				"a": fmt.Sprint(attemptID),
				"r": fmt.Sprint(refreshCount),
				"u": fmt.Sprint(userID),
			},
		); ok {
			buttons = append(buttons, []gotgbot.InlineKeyboardButton{{
				Text:         refreshBtnText,
				CallbackData: data,
			}})
		} else {
			log.WithField("attemptID", attemptID).Warn("[Captcha] Failed to encode refresh button, omitting")
		}
	}
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: buttons}
}

// SendCaptcha sends a captcha challenge to a new member. nil also means that the challenge waits in
// the group's queue (captcha_delivery.go).
func SendCaptcha(bot *gotgbot.Bot, ctx *ext.Context, userID int64, userName string) error {
	return sendCaptcha(bot, ctx, userID, userName, 0)
}

// sendCaptcha is SendCaptcha; tries counts the earlier runs for the same join (retryCaptchaJoin).
//
//nolint:gocyclo // The ordered mute/send/persist rollback state machine is intentionally cohesive.
func sendCaptcha(bot *gotgbot.Bot, ctx *ext.Context, userID int64, userName string, tries int) (err error) {
	var preAttempt *db.CaptchaAttempts
	muted := false
	defer func() {
		if r := recover(); r != nil {
			if preAttempt != nil {
				if muted {
					_ = rollbackCaptchaAttempt(bot, preAttempt)
				} else {
					_, _ = captcha.DeleteCaptchaAttemptByIDAtomic(preAttempt.ID, userID, preAttempt.ChatID)
				}
			}
			err = fmt.Errorf("send captcha: %v", r)
		}
	}()
	chat := ctx.EffectiveChat
	settings, err := captcha.GetCaptchaSettingsContext(tracing.UpdateContext(ctx), chat.Id)
	if err != nil {
		log.Errorf("[Captcha][SendCaptcha] Failed to get settings for chat %d: %v", chat.Id, err)
		return err
	}

	if !settings.Enabled {
		return errCaptchaDisabled
	}

	// mode is the captcha this join actually gets. A Turnstile group whose web captcha is
	// not available gets the group's math captcha, so nobody is left muted with no way in
	// (D-09).
	mode := settings.CaptchaMode
	var webRuntime *captchaWebRuntime
	if mode == "turnstile" {
		if rt, ok := captchaWebAvailable(bot); ok {
			webRuntime = rt
		} else {
			mode = "math"
			logCaptchaWebFallback(chat.Id)
		}
	}

	var question string
	var answer string
	var options []string
	var imageBytes []byte
	isImage := false

	if mode == "turnstile" {
		answer, err = captchaweb.NewReservedAnswer()
		if err != nil {
			log.Errorf("[Captcha][SendCaptcha] Failed to create the Turnstile answer: %v", err)
			return fmt.Errorf("generate captcha: %w", err)
		}
	} else if mode == "math" {
		var err error
		answer, imageBytes, options, err = generateMathImageCaptcha()
		if err != nil || imageBytes == nil {
			log.Errorf("Failed to generate math image captcha: %v", err)
			var fbErr error
			question, answer, options, fbErr = generateMathCaptcha()
			if fbErr != nil {
				log.Errorf("Failed to generate fallback math captcha: %v", fbErr)
				return fmt.Errorf("generate captcha: %w", fbErr)
			}
			isImage = false
		} else {
			isImage = true
		}
	} else {
		var err error
		answer, imageBytes, options, err = generateTextCaptcha()
		if err != nil {
			log.Errorf("Failed to generate text captcha: %v", err)
			var fbErr error
			question, answer, options, fbErr = generateMathCaptcha()
			if fbErr != nil {
				log.Errorf("Failed to generate fallback math captcha: %v", fbErr)
				return fmt.Errorf("generate captcha: %w", fbErr)
			}
			isImage = false
		} else {
			isImage = true
		}
	}

	userMember, err := bot.GetChatMember(chat.Id, userID, nil)
	if err != nil {
		if isTransientMemberError(err) {
			time.Sleep(captchaMemberRetryDelay)
			userMember, err = bot.GetChatMember(chat.Id, userID, nil)
		}
		if err != nil {
			if retryCaptchaJoin(bot, ctx, userID, userName, tries, err) {
				log.Warnf("[Captcha] Joiner %d in chat %d could not be read, so their captcha is tried again: %v", userID, chat.Id, err)
				return nil
			}
			log.Errorf("Failed to validate user %d via Telegram API: %v", userID, err)
			return fmt.Errorf("user %d does not exist or is not accessible: %w", userID, err)
		}
	}

	// A restriction survives a leave, so a member someone else restricted can rejoin and meet the
	// captcha. Its mute and the unmute after a pass (or a rollback) would replace that restriction
	// with the group's defaults, so such a joiner is left as they are and gets no challenge
	// (MAL-01), as memberReqMuteOverRestriction does for the requirement mute.
	live := userMember.MergeChatMember()
	if live.Status == gotgbot.ChatMemberStatusKicked {
		// Banned meanwhile (a federation ban, a lockdown, an admin): the mute would replace the ban.
		log.Infof("[Captcha] Joiner %d in chat %d is banned, so no captcha is sent", userID, chat.Id)
		return errCaptchaJoinerBanned
	}
	if tries > 0 && live.Status == gotgbot.ChatMemberStatusLeft {
		return nil
	}
	if live.Status == gotgbot.ChatMemberStatusRestricted {
		othersRestriction, checkErr := captchaJoinerRestrictedByOthers(bot, chat.Id, userID, live)
		if checkErr != nil {
			log.Warnf("[Captcha] Could not tell whose restriction is on joiner %d in chat %d, so no captcha is sent: %v", userID, chat.Id, checkErr)
			return fmt.Errorf("read the joiner's restriction: %w", checkErr)
		}
		if othersRestriction {
			log.Infof("[Captcha] Joiner %d in chat %d is already restricted by someone else, so no captcha is sent", userID, chat.Id)
			return errCaptchaJoinerRestricted
		}
	}

	validatedUser := userMember.GetUser()
	validatedUserName := userName
	if validatedUser.FirstName != "" {
		validatedUserName = validatedUser.FirstName
	}
	validatedUsername := validatedUser.Username

	if chat.Id == 0 || chat.Title == "" {
		log.Errorf("Invalid chat data: ID=%d, title empty=%t", chat.Id, chat.Title == "")
		return fmt.Errorf("invalid chat data")
	}

	if err := user.EnsureUserInDb(userID, validatedUsername, validatedUserName); err != nil {
		log.Errorf("Failed to ensure user in database: %v", err)
		return err
	}
	if err := chats.EnsureChatInDb(chat.Id, chat.Title); err != nil {
		log.Errorf("Failed to ensure chat in database: %v", err)
		return err
	}

	timeout := effectiveCaptchaTimeout(tracing.UpdateContext(ctx), chat.Id, settings.Timeout)

	preAttempt, err = captcha.CreateCaptchaAttemptPreMessageIfEnabled(userID, chat.Id, answer, timeout)
	if err != nil || preAttempt == nil {
		if errors.Is(err, captcha.ErrCaptchaDisabled) {
			return errCaptchaDisabled
		}
		if err == nil {
			err = errors.New("captcha attempt was not created")
		}
		log.Errorf("Failed to pre-create captcha attempt: %v", err)
		return err
	}

	muteErr := muteForCaptcha(bot, chat, preAttempt)
	if isTelegramClientError(muteErr) {
		return fmt.Errorf("mute user for captcha: %w", muteErr)
	}
	muted = muteErr == nil

	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	delivery := &captchaDelivery{
		bot: bot, chat: *chat, attempt: preAttempt, timeout: time.Duration(timeout) * time.Minute,
		muted: muted, web: mode == "turnstile",
	}
	if mode == "turnstile" {
		delivery.post = func(expires time.Time) (*gotgbot.Message, error) {
			issued := *preAttempt
			issued.ExpiresAt = expires
			token, issueErr := webRuntime.issueChallenge(&issued)
			if issueErr != nil {
				log.Errorf("[Captcha][SendCaptcha] Failed to issue the web challenge for attempt %d: %v", preAttempt.ID, issueErr)
				return nil, fmt.Errorf("%w: %w", errCaptchaIssue, issueErr)
			}
			text, _ := tr.GetString("captcha_web_welcome", i18n.TranslationParams{
				"first":  formatting.MentionHtml(userID, userName),
				"number": timeout,
			})
			buttonText, _ := tr.GetString("captcha_web_button")
			return helpers.SendMessageWithErrorHandling(bot, chat.Id, text, &gotgbot.SendMessageOpts{
				ParseMode: formatting.HTML,
				ReplyMarkup: gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
					{Text: buttonText, Url: captchaweb.MiniAppLink(bot.Username, webRuntime.cfg.ShortName, token)},
				}}},
			})
		}
		return captchaDeliver(delivery, muteErr)
	}

	includeRefresh := isImage && imageBytes != nil
	refreshBtnText := ""
	if includeRefresh {
		refreshBtnText, _ = tr.GetString("captcha_refresh_button")
	}
	keyboard := buildCaptchaKeyboard(preAttempt.ID, userID, preAttempt.RefreshCount, options, includeRefresh, refreshBtnText)
	verifyCount := len(keyboard.InlineKeyboard)
	if includeRefresh && verifyCount > 0 {
		verifyCount--
	}
	if verifyCount == 0 {
		log.Errorf("[Captcha] No verify buttons could be encoded for attempt %d", preAttempt.ID)
		return errors.Join(errors.New("captcha keyboard empty: no encodable options"), rollbackCaptchaAttempt(bot, preAttempt))
	}
	msgText := captchaChallengeText(tr, mode, isImage, userID, userName, question, timeout)
	delivery.post = func(time.Time) (*gotgbot.Message, error) {
		if includeRefresh {
			return bot.SendPhoto(chat.Id, gotgbot.InputFileByReader("captcha.png", bytes.NewReader(imageBytes)), &gotgbot.SendPhotoOpts{
				Caption:     msgText,
				ParseMode:   formatting.HTML,
				ReplyMarkup: keyboard,
			})
		}
		return helpers.SendMessageWithErrorHandling(bot, chat.Id, msgText, &gotgbot.SendMessageOpts{
			ParseMode:   formatting.HTML,
			ReplyMarkup: keyboard,
		})
	}
	return captchaDeliver(delivery, muteErr)
}

// errCaptchaJoinerRestricted is a join SendCaptcha left alone because someone other than the
// captcha restricted the joiner (MAL-01): the join is handled as if the captcha were off.
var errCaptchaJoinerRestricted = errors.New("joiner already restricted by someone else")

// errCaptchaJoinerBanned is a join of someone already banned again: no captcha and no welcome.
var errCaptchaJoinerBanned = errors.New("joiner is banned")

// captchaJoinerRestrictedByOthers reports whether a restricted joiner's live restriction was placed
// by someone other than the captcha and takes a right away from the group's defaults (the
// permissions a captcha unmute would write). The captcha's own mutes are a pending attempt's
// challenge mute (captchaMuteOwner), and the mute a scheduled unmute's stored marker names. Any read that fails is an error, so nothing is muted or
// unmuted on a guess.
func captchaJoinerRestrictedByOthers(bot *gotgbot.Bot, chatID, userID int64, live gotgbot.MergedChatMember) (bool, error) {
	attempt, err := captcha.GetCaptchaAttemptIncludingExpired(userID, chatID)
	if err != nil {
		return false, err
	}
	if attempt != nil {
		if owner, _ := captchaMuteOwner(live, attempt); owner == captchaMuteOwn {
			return false, nil
		}
	}
	row, err := captcha.GetMutedUser(userID, chatID)
	if err != nil {
		return false, err
	}
	if row != nil {
		if owns, _ := captchaRowOwnsMute(live, row); owns {
			return false, nil
		}
	}
	chat, err := bot.GetChat(chatID, nil)
	if err != nil {
		return false, err
	}
	perms, err := resolveUnmutePermissions(chat)
	if err != nil {
		return false, err
	}
	return memberReqRestrictedBelow(live, perms), nil
}

// captchaChallengeText is the welcome text of a math or text captcha: the image keys when
// the challenge is a picture, the question text otherwise.
func captchaChallengeText(tr *i18n.Translator, mode string, isImage bool, userID int64, userName, question string, timeout int) string {
	if !isImage {
		text, _ := tr.GetString("captcha_welcome_math_text", i18n.TranslationParams{
			"first":    formatting.MentionHtml(userID, userName),
			"question": question,
			"number":   timeout,
		})
		return text
	}
	key := "captcha_welcome_text_image"
	if mode == "math" {
		key = "captcha_welcome_math_image"
	}
	text, _ := tr.GetString(key, i18n.TranslationParams{
		"first":  formatting.MentionHtml(userID, userName),
		"number": timeout,
	})
	return text
}

func rollbackCaptchaAttempt(bot *gotgbot.Bot, attempt *db.CaptchaAttempts) error {
	claimed, err := captcha.ReleaseCaptchaAttemptAtomic(attempt.ID, attempt.UserID, attempt.ChatID)
	if err != nil || !claimed {
		return err
	}
	_, err = liftCaptchaChallengeMute(bot, attempt)
	return err
}

func scheduleCaptchaTimeout(bot *gotgbot.Bot, attempt *db.CaptchaAttempts) {
	delay := time.Until(attempt.ExpiresAt)
	if delay < 0 {
		delay = 0
	}
	capturedRefreshCount := attempt.RefreshCount
	capturedExpiresAt := attempt.ExpiresAt
	capturedID := attempt.ID
	startCaptchaLifecycleTask(func(ctx context.Context) {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
			defer error_handling.RecoverFromPanic("captchaTimeout", "captcha")
			if fresh, err := captcha.GetCaptchaAttemptByID(capturedID); err == nil && fresh != nil {
				// Compared to the microsecond, the precision PostgreSQL stores (C1).
				if fresh.RefreshCount != capturedRefreshCount ||
					!fresh.ExpiresAt.Truncate(time.Microsecond).Equal(capturedExpiresAt.Truncate(time.Microsecond)) {
					log.Debugf("[Captcha] Stale timer for attempt %d ignored (refreshCount %d->%d, expires %v->%v)", capturedID, capturedRefreshCount, fresh.RefreshCount, capturedExpiresAt, fresh.ExpiresAt)
					return
				}
			}
			if _, err := expireCaptchaAttempt(bot, attempt); err != nil {
				log.Errorf("[Captcha] Failed to expire attempt %d: %v", attempt.ID, err)
			}
		case <-ctx.Done():
		}
	})
}

func expireCaptchaAttempt(bot *gotgbot.Bot, attempt *db.CaptchaAttempts) (bool, error) {
	claimed, _, err := expireCaptchaAttemptApplied(bot, attempt)
	return claimed, err
}

// expireCaptchaAttemptApplied is expireCaptchaAttempt that also reports whether the group's
// failure action took effect. A released attempt (an approved member, or a group that turned
// the captcha off) is claimed without any action applied.
func expireCaptchaAttemptApplied(bot *gotgbot.Bot, attempt *db.CaptchaAttempts) (claimed, applied bool, err error) {
	settled, err := settleCaptchaAttempt(bot, attempt)
	if settled.Claimed && !settled.Released && captchaweb.IsReservedAnswer(attempt.Answer) {
		captchaweb.CountExpired()
	}
	return settled.Claimed, settled.Applied, err
}

// captchaSettled is what settleCaptchaAttempt did with an attempt.
type captchaSettled struct {
	// Claimed is true when this call won the conditional delete of the attempt row.
	Claimed bool
	// Applied is true when the group's failure action then took effect.
	Applied bool
	// Released is true when the attempt was released without any action, because the member is
	// approved or the group turned the captcha off.
	Released bool
}

// settleCaptchaAttempt is the one decision about what happens to an attempt that is over, shared
// by the timer, the cleanup tick, the web captcha's late check and its failed solve, so the
// paths cannot drift: an approved member, and a group that turned the captcha off, are released
// and unmuted instead of punished (AGENTS.md: approved users skip captcha); everyone else gets
// the group's failure action through handleCaptchaTimeout. The conditional delete of the row
// decides who acts.
func settleCaptchaAttempt(bot *gotgbot.Bot, attempt *db.CaptchaAttempts) (captchaSettled, error) {
	if chat_status.IsApproved(bot, attempt.ChatID, attempt.UserID) {
		return releaseSparedCaptchaAttempt(bot, attempt)
	}
	settings, err := captcha.GetCaptchaSettings(attempt.ChatID)
	if err != nil {
		return captchaSettled{}, fmt.Errorf("load captcha settings for chat %d: %w", attempt.ChatID, err)
	}
	if !settings.Enabled {
		return releaseSparedCaptchaAttempt(bot, attempt)
	}
	claimed, applied := handleCaptchaTimeout(
		bot,
		attempt.ChatID,
		attempt.UserID,
		attempt.ID,
		attempt.MessageID,
		settings.FailureAction,
	)
	return captchaSettled{Claimed: claimed, Applied: applied}, nil
}

// releaseSparedCaptchaAttempt deletes the challenge message and releases the attempt of a
// member the captcha no longer applies to.
func releaseSparedCaptchaAttempt(bot *gotgbot.Bot, attempt *db.CaptchaAttempts) (captchaSettled, error) {
	if attempt.MessageID > 0 {
		_ = helpers.DeleteMessageWithErrorHandling(bot, attempt.ChatID, attempt.MessageID)
	}
	claimed, err := releaseIncompleteCaptchaAttempt(bot, attempt)
	return captchaSettled{Claimed: claimed, Released: true}, err
}

func handleCaptchaTimeout(bot *gotgbot.Bot, chatID, userID int64, attemptID uint, fallbackMessageID int64, action string) (bool, bool) {
	attempt, err := captcha.GetCaptchaAttemptByID(attemptID)
	if err != nil || attempt == nil {
		log.Debugf("[Captcha] Timeout handler skipped - attempt not found for attempt_id=%d", attemptID)
		return false, false
	}
	if attempt.UserID != userID || attempt.ChatID != chatID {
		log.WithFields(log.Fields{
			"attempt_id":   attemptID,
			"attempt_user": attempt.UserID,
			"attempt_chat": attempt.ChatID,
			"user_id":      userID,
			"chat_id":      chatID,
		}).Warn("[Captcha] Timeout handler skipped - attempt identity mismatch")
		return false, false
	}

	target := gotgbot.User{Id: userID, FirstName: "User"}
	member, liveErr := bot.GetChatMember(chatID, userID, nil)
	if liveErr == nil {
		user := member.GetUser()
		target = gotgbot.User{Id: userID, FirstName: user.FirstName, LastName: user.LastName, Username: user.Username}
		live := member.MergeChatMember()
		if owner, _ := captchaMuteOwner(live, attempt); owner == captchaMuteForeign && live.Status != gotgbot.ChatMemberStatusLeft {
			return dropCaptchaAttempt(bot, attempt, live.Status), false
		}
	} else if action != "ban" && !isTelegramClientError(liveErr) {
		// A kick is an unban and a mute replaces a ban, so neither is sent at a member who may have
		// been banned meanwhile. The attempt stays, and the cleanup tick tries again once it expired.
		log.Warnf("[Captcha] Could not read user %d in chat %d, so their captcha ends later: %v", userID, chatID, liveErr)
		return false, false
	}

	storedMsgCount, _ := captcha.CountStoredMessagesForAttempt(attemptID)

	deleted, err := captcha.ReleaseCaptchaAttemptAtomic(attemptID, userID, chatID)
	if err != nil || !deleted {
		log.Debugf("[Captcha] Timeout handler skipped - attempt already handled for attempt_id=%d", attemptID)
		return false, false
	}

	messageID := attempt.MessageID
	if messageID == 0 {
		messageID = fallbackMessageID
	}
	if messageID > 0 {
		_ = helpers.DeleteMessageWithErrorHandling(bot, chatID, messageID)
	}

	unmuteAt := time.Now().Add(captchaFailureMuteSpan)
	if err := executeCaptchaFailureAction(bot, chatID, userID, action, unmuteAt); err != nil {
		if !settleFailedCaptchaAction(bot, attempt, action, err) {
			return true, false
		}
	}
	if action != "mute" {
		if err := captcha.DeleteMutedUser(userID, chatID); err != nil {
			log.Errorf("[Captcha] Failed to clear fallback unmute for user %d: %v", userID, err)
		}
	}

	// Without a challenge there is nothing a notice would explain to the group, and in a raid it
	// would only take the place of a waiting challenge.
	if messageID > 0 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(&ext.Context{EffectiveChat: &gotgbot.Chat{Id: chatID}}))
		if err := postCaptchaFailureNotice(bot, chatID, tr, target, action, storedMsgCount); err != nil {
			log.Errorf("Failed to send captcha failure message: %v", err)
		}
	}
	recordCaptchaFailure(bot, chatID, target, action, unmuteAt, storedMsgCount)
	logJoinCaptcha(bot, chatID, userID, false, "", attempt.Attempts)

	return true, true
}

// dropCaptchaAttempt ends the attempt of a member who was banned, or muted by someone else, while it
// was pending: the challenge and the rows go, and no action touches what the other one did. It
// reports whether this call ended it.
func dropCaptchaAttempt(bot *gotgbot.Bot, attempt *db.CaptchaAttempts, status string) bool {
	deleted, err := captcha.DeleteCaptchaAttemptByIDAtomic(attempt.ID, attempt.UserID, attempt.ChatID)
	if err != nil || !deleted {
		return false
	}
	log.Infof("[Captcha] User %d in chat %d is %s by someone else, so their captcha ends with no action", attempt.UserID, attempt.ChatID, status)
	if attempt.MessageID > 0 {
		_ = helpers.DeleteMessageWithErrorHandling(bot, attempt.ChatID, attempt.MessageID)
	}
	if err := captcha.DeleteMutedUser(attempt.UserID, attempt.ChatID); err != nil {
		log.Errorf("[Captcha] Failed to clear the scheduled unmute of user %d in chat %d: %v", attempt.UserID, attempt.ChatID, err)
	}
	return true
}

// recordCaptchaFailure records the failure action of a captcha, which took effect.
func recordCaptchaFailure(bot *gotgbot.Bot, chatID int64, target gotgbot.User, action string, unmuteAt time.Time, held int64) {
	e := modEntry{
		Chat: modRecordChat(chatID), TargetID: target.Id, TargetName: target.FirstName,
		ActorKind: modrecords.ActorRule, Action: action, Source: modrecords.SourceCaptcha,
	}
	if held > 0 {
		e.Details = []logLine{{"log_l_held", strconv.FormatInt(held, 10)}}
	}
	switch action {
	case modrecords.ActionMute:
		e.Until = unmuteAt.Unix()
	case modrecords.ActionKick, modrecords.ActionBan:
	default:
		return // no action was applied
	}
	recordModeration(bot, e)
}

func buildCaptchaFailureMessage(tr *i18n.Translator, action string, userID int64, userName string, storedMsgCount int64) string {
	if storedMsgCount > 0 {
		var actionKey string
		switch action {
		case "ban":
			actionKey, _ = tr.GetString("captcha_action_banned")
		case "mute":
			actionKey, _ = tr.GetString("captcha_action_muted")
		default:
			actionKey, _ = tr.GetString("captcha_action_kicked")
		}

		template, _ := tr.GetString("captcha_timeout_with_messages")
		return fmt.Sprintf(template, formatting.MentionHtml(userID, userName), actionKey, storedMsgCount)
	}

	var msgKey string
	switch action {
	case "ban":
		msgKey = "captcha_timeout_failure_banned"
	case "mute":
		msgKey = "captcha_timeout_failure_muted"
	default:
		msgKey = "captcha_timeout_failure_kicked"
	}

	template, _ := tr.GetString(msgKey)
	return fmt.Sprintf(template, formatting.MentionHtml(userID, userName))
}

// captchaFailureMuteSpan is how long the captcha's mute action lasts, and how long a member
// whose failure action had an unknown outcome stays muted before the fallback unmute.
const captchaFailureMuteSpan = 24 * time.Hour

// errCaptchaMuteNotStored is a mute action that stopped before any Telegram call, because its
// automatic unmute could not be stored: nothing was applied.
var errCaptchaMuteNotStored = errors.New("store automatic unmute")

// settleFailedCaptchaAction decides what a failure action Telegram answered with an error did,
// from the member's live record (C2), and reports whether it took effect after all:
//   - a kick or ban whose member is now left or kicked, and a mute whose member is restricted
//     without the right to send, took effect (a mute gets its 24 hour unmute back);
//   - a mute whose member is gone has nothing left to do;
//   - with the member still there, a definite refusal (a Telegram 4xx other than 429, or a mute
//     whose unmute could not be stored) releases and unmutes them (WR-07);
//   - anything else (a 429, a 5xx, a timeout, an unreadable record) may have taken effect, so the
//     member stays muted, the 24 hour fallback unmute is scheduled (the unmute worker reads the
//     live member before it restricts) and one warning names the IDs.
//
// It never sends a member-removing unban: a failed kick is not retried blindly.
func settleFailedCaptchaAction(bot *gotgbot.Bot, attempt *db.CaptchaAttempts, action string, actionErr error) bool {
	chatID, userID := attempt.ChatID, attempt.UserID
	marker := captcha.ChallengeMuteUntil(attempt.CreatedAt)
	member, readErr := bot.GetChatMember(chatID, userID, nil)
	if readErr == nil {
		status := member.GetStatus()
		removed := status == "left" || status == "kicked"
		switch {
		case action == "mute" && status == "restricted" && !member.MergeChatMember().CanSendMessages:
			if err := captcha.CreateMutedUserWithMarker(userID, chatID, time.Now().Add(captchaFailureMuteSpan), member.MergeChatMember().UntilDate); err != nil {
				log.Errorf("[Captcha] Failed to schedule the unmute of user %d in chat %d: %v", userID, chatID, err)
			}
			return true
		case action != "mute" && removed:
			return true
		case removed:
			if err := captcha.DeleteMutedUser(userID, chatID); err != nil {
				log.Errorf("[Captcha] Failed to clear fallback unmute for user %d: %v", userID, err)
			}
			return false
		case isTelegramClientError(actionErr) || errors.Is(actionErr, errCaptchaMuteNotStored):
			log.Errorf("[Captcha] Failed to apply %s to user %d in chat %d: %v", action, userID, chatID, actionErr)
			if restoreErr := restoreCaptchaPermissions(bot, chatID, userID, marker); restoreErr != nil {
				log.Errorf("[Captcha] Failed to restore permissions after action failure: %v", restoreErr)
			}
			return false
		}
	}
	log.Warnf("[Captcha] The %s of user %d in chat %d has an unknown outcome; the member stays muted until the fallback unmute",
		action, userID, chatID)
	if err := captcha.CreateMutedUserWithMarker(userID, chatID, time.Now().Add(captchaFailureMuteSpan), marker); err != nil {
		log.Errorf("[Captcha] Failed to schedule the fallback unmute of user %d in chat %d: %v", userID, chatID, err)
	}
	return false
}

func executeCaptchaFailureAction(bot *gotgbot.Bot, chatID, userID int64, action string, unmuteAt time.Time) error {
	switch action {
	case "kick":
		if err := kickMember(bot, chatID, userID); err != nil {
			return fmt.Errorf("kick: %w", err)
		}
	case "ban":
		if _, err := bot.BanChatMember(chatID, userID, nil); err != nil {
			return fmt.Errorf("ban: %w", err)
		}
	case "mute":
		// The mute ends at its own until_date, the marker the unmute paths match before they lift
		// it, so a restriction someone else places afterwards is never replaced (MAL-02).
		marker := unmuteAt.Unix()
		if err := captcha.CreateMutedUserWithMarker(userID, chatID, unmuteAt, marker); err != nil {
			return fmt.Errorf("%w: %w", errCaptchaMuteNotStored, err)
		}
		if _, muteErr := bot.RestrictChatMember(chatID, userID, MutedPermissions, &gotgbot.RestrictChatMemberOpts{UntilDate: marker}); muteErr != nil {
			return errors.Join(fmt.Errorf("mute: %w", muteErr), captcha.DeleteMutedUser(userID, chatID))
		}
		log.Infof("User %d muted in chat %d, will be unmuted at %s", userID, chatID, unmuteAt.Format(time.RFC3339))
	}
	return nil
}

func unmuteCaptchaUser(bot *gotgbot.Bot, chatID, userID int64) error {
	if handled, err := memberReqCaptchaGuard(bot, chatID, userID); err != nil || handled {
		return err
	}
	chat, err := bot.GetChat(chatID, nil)
	if err != nil {
		return err
	}
	perms, err := resolveUnmutePermissions(chat)
	if err != nil {
		return err
	}
	_, err = bot.RestrictChatMember(chatID, userID, perms, nil)
	return err
}

// restoreCaptchaPermissions unmutes the member, or schedules the unmute of the mute marker names.
func restoreCaptchaPermissions(bot *gotgbot.Bot, chatID, userID, marker int64) error {
	err := unmuteCaptchaUser(bot, chatID, userID)
	if err != nil {
		scheduleErr := captcha.CreateMutedUserWithMarker(userID, chatID, time.Now(), marker)
		return errors.Join(err, scheduleErr)
	}
	// The member is unmuted. A schedule that could not be deleted is not a failed unmute (C6):
	// it is logged, and the worker finds the member already unmuted when it runs.
	if err := captcha.DeleteMutedUser(userID, chatID); err != nil {
		log.Errorf("[Captcha] Unmuted user %d in chat %d but could not clear the fallback unmute: %v", userID, chatID, err)
	}
	return nil
}

// captchaPassInput is everything a captcha pass needs and nothing about how it was
// triggered, so the button callback and the web verify run the same pass.
type captchaPassInput struct {
	Bot *gotgbot.Bot
	// Chat carries the ID, type, title and username the greeting's placeholders need.
	Chat *gotgbot.Chat
	// Attempt is the freshly read row; its Answer, MessageID and RefreshCount are what the
	// claim matches on.
	Attempt   *db.CaptchaAttempts
	UserID    int64
	FirstName string
	// Way is how the member solved it, a log_t_captcha_* tag.
	Way string
	// Ctx is the update's context for the callback; the web pass builds one that only holds
	// the chat, as the timeout path does.
	Ctx *ext.Context
}

// captchaWayOf is the log tag of a pass by the button callback: the text captcha shows an image of
// text, math a sum, both answered with buttons.
func captchaWayOf(mode string) string {
	if mode == "text" {
		return logCaptchaText
	}
	return logCaptchaButton
}

// claimCaptchaPass reads the held messages, claims the attempt and unmutes the member. The
// messages are read first because the claim deletes them. It returns claimed false when
// the attempt is gone or taken by something else (err is then only a database error), or when the
// member was banned or muted by someone else meanwhile, whose decision a pass never undoes; and
// claimed true with a non-nil err when the unmute failed, in which case restoreCaptchaPermissions
// has already scheduled the durable retry.
func claimCaptchaPass(in captchaPassInput) (stored []*models.StoredMessages, claimed bool, err error) {
	storedMessages, storedErr := captcha.GetStoredMessagesForAttempt(in.Attempt.ID)
	if storedErr != nil {
		log.Warnf("[Captcha] Failed to read stored messages for attempt %d: %v", in.Attempt.ID, storedErr)
		storedMessages = nil
	}

	claimed, claimErr := captcha.CompleteCaptchaAttemptAtomic(
		in.Attempt.ID,
		in.UserID,
		in.Chat.Id,
		in.Attempt.Answer,
		in.Attempt.MessageID,
		in.Attempt.RefreshCount,
	)
	if claimErr != nil || !claimed {
		return nil, false, claimErr
	}

	kept, err := liftCaptchaChallengeMute(in.Bot, in.Attempt)
	if kept {
		log.Infof("[Captcha] User %d passed in chat %d but is banned or muted by someone else, so nothing is lifted", in.UserID, in.Chat.Id)
		_ = helpers.DeleteMessageWithErrorHandling(in.Bot, in.Chat.Id, in.Attempt.MessageID)
		return nil, false, nil
	}
	return storedMessages, true, err
}

// finishCaptchaPass posts the held-message summary, deletes the challenge, posts the success
// note and runs the greeting. It runs after a claim whose unmute succeeded.
func finishCaptchaPass(in captchaPassInput, stored []*models.StoredMessages) {
	bot, chat := in.Bot, in.Chat
	logJoinCaptcha(bot, chat.Id, in.UserID, true, in.Way, in.Attempt.Attempts)

	if len(stored) > 0 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(in.Ctx))
		var messageTypes []string
		for _, msg := range stored {
			msgTypeStr := messageTypeToString(tr, msg.MessageType)
			if !slices.Contains(messageTypes, msgTypeStr) {
				messageTypes = append(messageTypes, msgTypeStr)
			}
		}
		summaryText, _ := tr.GetString("captcha_stored_messages_summary",
			i18n.TranslationParams{
				"user":  formatting.MentionHtml(in.UserID, in.FirstName),
				"count": len(stored),
				"types": strings.Join(messageTypes, ", "),
			})

		summaryMsg, _ := helpers.SendMessageWithErrorHandling(bot, chat.Id, summaryText, &gotgbot.SendMessageOpts{
			ParseMode: formatting.HTML,
		})

		if summaryMsg != nil {
			time.AfterFunc(30*time.Second, func() {
				defer error_handling.RecoverFromPanic("captchaSummaryMsgDelete", "captcha")
				_ = helpers.DeleteMessageWithErrorHandling(bot, chat.Id, summaryMsg.MessageId)
			})
		}
	}

	_ = helpers.DeleteMessageWithErrorHandling(bot, chat.Id, in.Attempt.MessageID)

	tr := i18n.MustNewTranslator(lang.GetLanguage(in.Ctx))
	msgTemplate, _ := tr.GetString("greetings_captcha_verified_success")
	successMsg := fmt.Sprintf(msgTemplate, formatting.MentionHtml(in.UserID, in.FirstName))
	sent, _ := helpers.SendMessageWithErrorHandling(bot, chat.Id, successMsg, &gotgbot.SendMessageOpts{ParseMode: formatting.HTML})

	if sent != nil {
		time.AfterFunc(5*time.Second, func() {
			defer error_handling.RecoverFromPanic("captchaSuccessMsgDelete", "captcha")
			_ = helpers.DeleteMessageWithErrorHandling(bot, chat.Id, sent.MessageId)
		})
	}

	if err := memberReqJoinThenWelcome(bot, in.Ctx, gotgbot.User{Id: in.UserID, FirstName: in.FirstName}); err != nil {
		log.Errorf("Failed to send welcome message after captcha verification: %v", err)
	}
}

func (moduleStruct) captchaVerifyCallback(bot *gotgbot.Bot, ctx *ext.Context) error {
	query, ok := callbackQueryFromContext(ctx)
	if !ok {
		return ext.EndGroups
	}
	chat := ctx.EffectiveChat
	user := query.From

	attemptIDRaw := ""
	targetUserIDRaw := ""
	selectedAnswer := ""
	refreshCountRaw := "0"
	if decoded, ok := decodeCallbackData(query.Data, "captcha_verify"); ok {
		attemptIDRaw, _ = decoded.Field("a")
		targetUserIDRaw, _ = decoded.Field("u")
		selectedAnswer, _ = decoded.Field("s")
		if value, exists := decoded.Field("r"); exists {
			refreshCountRaw = value
		}
	}
	if attemptIDRaw == "" || targetUserIDRaw == "" || selectedAnswer == "" {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_invalid_data")
		_, err := query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}

	attemptID64, err := strconv.ParseUint(attemptIDRaw, 10, 64)
	if err != nil {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_invalid_attempt")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}

	targetUserID, err := strconv.ParseInt(targetUserIDRaw, 10, 64)
	if err != nil {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_invalid_user")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}
	expectedRefreshCount, err := strconv.Atoi(refreshCountRaw)
	if err != nil || expectedRefreshCount < 0 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_invalid_data")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}

	if user.Id != targetUserID {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_not_for_you")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}

	attempt, err := captcha.GetCaptchaAttempt(targetUserID, chat.Id)
	if err != nil || attempt == nil {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_expired_or_not_found")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}
	if attempt.ID != uint(attemptID64) {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_attempt_not_valid")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}
	// D-25: a Turnstile attempt is passed only by the web check. A hand-built callback can
	// carry any bytes, so it is refused before any answer comparison or count.
	if captchaweb.IsReservedAnswer(attempt.Answer) {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_attempt_not_valid")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}
	if attempt.RefreshCount != expectedRefreshCount {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_attempt_not_valid")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}

	settings, err := captcha.GetCaptchaSettingsContext(tracing.UpdateContext(ctx), chat.Id)
	if err != nil {
		log.Errorf("[Captcha] Failed to get settings for chat %d: %v", chat.Id, err)
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_error_processing")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}

	// The last wrong answer was counted, but the group's action has not ended the attempt yet.
	if attempt.Attempts >= settings.MaxAttempts {
		return endCaptchaAfterLastTry(bot, ctx, query, attempt, settings.FailureAction)
	}

	if selectedAnswer == attempt.Answer {
		in := captchaPassInput{
			Bot:       bot,
			Chat:      chat,
			Attempt:   attempt,
			UserID:    targetUserID,
			FirstName: user.FirstName,
			Way:       captchaWayOf(settings.CaptchaMode),
			Ctx:       ctx,
		}
		storedMessages, claimed, claimErr := claimCaptchaPass(in)
		if !claimed {
			tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
			text, _ := tr.GetString("captcha_expired_or_not_found")
			_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
			return err
		}
		if claimErr != nil {
			log.Errorf("Failed to unmute user %d on verify: %v", targetUserID, claimErr)
			_ = helpers.DeleteMessageWithErrorHandling(bot, chat.Id, attempt.MessageID)
			tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
			text, _ := tr.GetString("captcha_failed_verify")
			_, _ = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
			return claimErr
		}

		finishCaptchaPass(in, storedMessages)

		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_verified_success_msg")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err

	}

	// A wrong answer replaces the question: with the same buttons left standing, pressing through them
	// would pass.
	next, err := newCaptchaQuestion(settings.CaptchaMode)
	if err != nil {
		log.Errorf("[Captcha] Failed to generate the next question for attempt %d: %v", attempt.ID, err)
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_error_processing")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}
	attempt, err = captcha.IncrementCaptchaAttempts(
		attempt.ID,
		targetUserID,
		chat.Id,
		attempt.Answer,
		attempt.MessageID,
		attempt.RefreshCount,
		next.answer,
	)
	if err != nil {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		key := "captcha_error_processing"
		if errors.Is(err, captcha.ErrNoActiveCaptcha) {
			key = "captcha_attempt_not_valid"
		}
		text, _ := tr.GetString(key)
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}
	// The join's timer sees the changed refresh count and exits as stale.
	scheduleCaptchaTimeout(bot, attempt)

	if attempt.Attempts >= settings.MaxAttempts {
		return endCaptchaAfterLastTry(bot, ctx, query, attempt, settings.FailureAction)
	}

	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	showNextCaptchaQuestion(bot, tr, attempt, next, user.FirstName)

	remainingAttempts := settings.MaxAttempts - attempt.Attempts
	text, _ := tr.GetString("captcha_wrong_answer_remaining", i18n.TranslationParams{"d": remainingAttempts})
	_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{
		Text:      text,
		ShowAlert: true,
	})
	return err
}

// endCaptchaAfterLastTry applies the group's failure action to a member who has no answers left, and
// tells them.
func endCaptchaAfterLastTry(bot *gotgbot.Bot, ctx *ext.Context, query *gotgbot.CallbackQuery, attempt *db.CaptchaAttempts, action string) error {
	claimed, applied := handleCaptchaTimeout(bot, attempt.ChatID, attempt.UserID, attempt.ID, attempt.MessageID, action)
	if applied {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		actionText, _ := tr.GetString("captcha_action_kicked")
		switch action {
		case "ban":
			actionText, _ = tr.GetString("captcha_action_banned")
		case "mute":
			actionText, _ = tr.GetString("captcha_action_muted")
		}

		text, _ := tr.GetString("captcha_wrong_answer_final", i18n.TranslationParams{"s": actionText})
		_, err := query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{
			Text:      text,
			ShowAlert: true,
		})
		return err
	}
	if claimed {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_error_processing")
		_, err := query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}
	return ext.EndGroups
}

// captchaQuestion is one math or text question as an image.
type captchaQuestion struct {
	mode    string
	answer  string
	image   []byte
	options []string
}

// newCaptchaQuestion makes a text question for a text group and a math one for every other.
func newCaptchaQuestion(mode string) (captchaQuestion, error) {
	q := captchaQuestion{mode: mode}
	var err error
	if mode == "text" {
		q.answer, q.image, q.options, err = generateTextCaptcha()
	} else {
		q.answer, q.image, q.options, err = generateMathImageCaptcha()
	}
	if err == nil && q.image == nil {
		err = errors.New("captcha image is empty")
	}
	return q, err
}

// caption is the text of a question that replaces an earlier one of the same attempt.
func (q captchaQuestion) caption(tr *i18n.Translator, attempt *db.CaptchaAttempts, firstName string) string {
	key := "captcha_welcome_math_detailed"
	if q.mode == "text" {
		key = "captcha_welcome_text_detailed"
	}
	template, _ := tr.GetString(key)
	return fmt.Sprintf(template, formatting.MentionHtml(attempt.UserID, firstName), max(int(time.Until(attempt.ExpiresAt).Minutes()), 0))
}

// showNextCaptchaQuestion puts q, whose answer attempt already holds, into the challenge message, or
// into a new one when that message cannot be edited. Telegram's refusal for now is retried while the
// question is still the current one.
func showNextCaptchaQuestion(bot *gotgbot.Bot, tr *i18n.Translator, attempt *db.CaptchaAttempts, q captchaQuestion, firstName string) {
	refreshText, _ := tr.GetString("captcha_refresh_button")
	keyboard := buildCaptchaKeyboard(attempt.ID, attempt.UserID, attempt.RefreshCount, q.options, true, refreshText)
	show := func() error {
		caption := q.caption(tr, attempt, firstName)
		if attempt.MessageID > 0 {
			_, _, err := bot.EditMessageMedia(gotgbot.InputMediaPhoto{
				Media:     gotgbot.InputFileByReader("captcha.png", bytes.NewReader(q.image)),
				Caption:   caption,
				ParseMode: formatting.HTML,
			}, &gotgbot.EditMessageMediaOpts{ChatId: attempt.ChatID, MessageId: attempt.MessageID, ReplyMarkup: keyboard})
			if err == nil || !isTelegramClientError(err) {
				return err
			}
		}
		sent, err := bot.SendPhoto(attempt.ChatID, gotgbot.InputFileByReader("captcha.png", bytes.NewReader(q.image)), &gotgbot.SendPhotoOpts{
			Caption: caption, ParseMode: formatting.HTML, ReplyMarkup: keyboard,
		})
		if err != nil || sent == nil {
			return err
		}
		stale := attempt.MessageID
		if moved, err := captcha.MoveCaptchaChallenge(attempt.ID, stale, attempt.RefreshCount, sent.MessageId); err != nil || !moved {
			stale = sent.MessageId
		}
		if stale > 0 {
			_ = helpers.DeleteMessageWithErrorHandling(bot, attempt.ChatID, stale)
		}
		return nil
	}
	err := show()
	if err == nil {
		return
	}
	log.Warnf("[Captcha] The next question of user %d in chat %d was not shown: %v", attempt.UserID, attempt.ChatID, err)
	startCaptchaLifecycleTask(func(ctx context.Context) {
		for failures := 0; err != nil && !isTelegramClientError(err) && sleepStaffRetry(ctx, captchaRetryWait(err, failures)); failures++ {
			fresh, readErr := captcha.GetCaptchaAttemptByID(attempt.ID)
			if readErr == nil && (fresh == nil || fresh.RefreshCount != attempt.RefreshCount || !time.Now().Before(fresh.ExpiresAt)) {
				return
			}
			err = show()
		}
	})
}

func (moduleStruct) captchaRefreshCallback(bot *gotgbot.Bot, ctx *ext.Context) error {
	query, ok := callbackQueryFromContext(ctx)
	if !ok {
		return ext.EndGroups
	}
	chat := ctx.EffectiveChat
	user := query.From

	attemptIDRaw := ""
	targetUserIDRaw := ""
	refreshCountRaw := "0"
	if decoded, ok := decodeCallbackData(query.Data, "captcha_refresh"); ok {
		attemptIDRaw, _ = decoded.Field("a")
		targetUserIDRaw, _ = decoded.Field("u")
		if value, exists := decoded.Field("r"); exists {
			refreshCountRaw = value
		}
	}
	if attemptIDRaw == "" || targetUserIDRaw == "" {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_invalid_refresh")
		_, err := query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}

	attemptID64, err := strconv.ParseUint(attemptIDRaw, 10, 64)
	if err != nil {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_invalid_attempt")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}

	targetUserID, err := strconv.ParseInt(targetUserIDRaw, 10, 64)
	if err != nil {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_invalid_user")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}
	expectedRefreshCount, err := strconv.Atoi(refreshCountRaw)
	if err != nil || expectedRefreshCount < 0 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_invalid_refresh")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}

	if user.Id != targetUserID {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_not_for_you")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}

	cooldownKey := fmt.Sprintf("xenobot:captcha:refresh:cooldown:%d:%d", chat.Id, targetUserID)
	if m := cache.GetMarshal(); m != nil {
		if exists, _ := m.Get(cache.Context, cooldownKey, new(bool)); exists != nil {
			tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
			text, _ := tr.GetString("captcha_wait_refresh")
			_, err := query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
			return err
		}
	}

	attempt, err := captcha.GetCaptchaAttempt(targetUserID, chat.Id)
	if err != nil || attempt == nil {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_expired_or_not_found")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}
	if attempt.ID != uint(attemptID64) {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_attempt_not_valid")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}
	// D-25: a Turnstile attempt is passed only by the web check; a refresh would replace its
	// challenge with an image the sender can solve.
	if captchaweb.IsReservedAnswer(attempt.Answer) {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_attempt_not_valid")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}
	if attempt.RefreshCount != expectedRefreshCount {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_invalid_refresh")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}

	if attempt.RefreshCount >= captchaMaxRefreshes {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_refresh_limit_reached")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}

	oldMessageID := attempt.MessageID

	settings, err := captcha.GetCaptchaSettingsContext(tracing.UpdateContext(ctx), chat.Id)
	if err != nil {
		log.Errorf("[Captcha] Failed to get settings for chat %d: %v", chat.Id, err)
	}

	mode := ""
	if settings != nil {
		mode = settings.CaptchaMode
	}
	question, genErr := newCaptchaQuestion(mode)
	if genErr != nil {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_failed_generate")
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}

	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	refreshBtnText, _ := tr.GetString("captcha_refresh_button")
	keyboard := buildCaptchaKeyboard(attempt.ID, targetUserID, attempt.RefreshCount+1, question.options, true, refreshBtnText)

	sent, sendErr := bot.SendPhoto(chat.Id, gotgbot.InputFileByReader("captcha.png", bytes.NewReader(question.image)), &gotgbot.SendPhotoOpts{
		Caption:     question.caption(tr, attempt, user.FirstName),
		ParseMode:   formatting.HTML,
		ReplyMarkup: keyboard,
	})
	if sendErr != nil || sent == nil || sent.MessageId <= 0 {
		if sendErr == nil {
			sendErr = errors.New("telegram returned no refreshed captcha message")
		}
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("captcha_failed_send")
		if _, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text}); err != nil {
			return errors.Join(sendErr, err)
		}
		return sendErr
	}

	updated, err := captcha.UpdateCaptchaAttemptOnRefreshByID(
		attempt.ID,
		attempt.Answer,
		attempt.MessageID,
		attempt.RefreshCount,
		question.answer,
		sent.MessageId,
	)
	if err != nil || updated == nil {
		if err != nil {
			log.Errorf("Failed to update captcha attempt on refresh: %v", err)
		}
		_ = helpers.DeleteMessageWithErrorHandling(bot, chat.Id, sent.MessageId)
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		key := "captcha_internal_update_error"
		if err == nil {
			key = "captcha_invalid_refresh"
		}
		text, _ := tr.GetString(key)
		_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return err
	}

	if oldMessageID > 0 {
		if err := helpers.DeleteMessageWithErrorHandling(bot, chat.Id, oldMessageID); err != nil {
			log.Warnf("[CaptchaRefresh] Failed to delete old message %d in chat %d: %v", oldMessageID, chat.Id, err)
		}
	}

	// The join's timer now sees a changed refresh count and exits as stale, so the refreshed
	// attempt gets its own timer; its expiry is unchanged, so it fires when the attempt ends.
	scheduleCaptchaTimeout(bot, updated)

	if m := cache.GetMarshal(); m != nil {
		if err := m.Set(cache.Context, cooldownKey, true, store.WithExpiration(time.Duration(captchaRefreshCooldownS)*time.Second)); err != nil {
			log.Errorf("[CaptchaRefresh] Failed to set refresh cooldown for chat %d user %d: %v", chat.Id, targetUserID, err)
		}
	}

	tr = i18n.MustNewTranslator(lang.GetLanguage(ctx))
	text, _ := tr.GetString("captcha_refresh_success")
	_, err = query.Answer(bot, &gotgbot.AnswerCallbackQueryOpts{Text: text})
	return err
}

func (moduleStruct) handlePendingCaptchaMessage(bot *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	// A service message (the joiner's own join or leave message, a pin, a title change and the
	// other deletion-table kinds) is never held: the lockdown guard, fed-ban, the service deletion
	// watcher and cleanService must still see it.
	if !memberContentMessage(msg) {
		return ext.ContinueGroups
	}
	user := chat_status.RequireUser(bot, ctx)
	if user == nil {
		return ext.ContinueGroups
	}

	if chat.Type != "group" && chat.Type != "supergroup" {
		return ext.ContinueGroups
	}

	// On lookup error fall through to the checks below, so a cache or DB
	// failure cannot weaken enforcement.
	settings, err := captcha.GetCaptchaSettingsContext(tracing.UpdateContext(ctx), chat.Id)
	if err != nil {
		log.Errorf("[Captcha] Failed to get settings for chat %d: %v", chat.Id, err)
	} else if settings != nil && !settings.Enabled {
		return ext.ContinueGroups
	}

	// No unexpired attempt in the chat means the per-user lookup below cannot
	// find one either. On error fall through, as for the settings lookup.
	if pending, err := captcha.HasPendingCaptchaAttemptsContext(tracing.UpdateContext(ctx), chat.Id); err == nil && !pending {
		return ext.ContinueGroups
	}

	if chat_status.IsUserAdminForUpdate(bot, ctx, chat.Id, user.Id) {
		return ext.ContinueGroups
	}
	if chat_status.IsApprovedForUpdate(bot, ctx, chat.Id, user.Id) {
		return ext.ContinueGroups
	}

	attempt, err := captcha.GetCaptchaAttempt(user.Id, chat.Id)
	if err != nil {
		log.Errorf("Failed to check captcha attempt for user %d: %v", user.Id, err)
		return ext.ContinueGroups
	}

	if attempt == nil {
		return ext.ContinueGroups
	}

	var messageType int
	var content, fileID, caption string

	switch {
	case msg.Text != "":
		messageType = db.TEXT
		content = msg.Text
	case msg.Sticker != nil:
		messageType = db.STICKER
		fileID = msg.Sticker.FileId
	case msg.Document != nil:
		messageType = db.DOCUMENT
		fileID = msg.Document.FileId
		caption = msg.Caption
	case msg.Photo != nil:
		messageType = db.PHOTO
		if len(msg.Photo) > 0 {
			fileID = msg.Photo[len(msg.Photo)-1].FileId
		}
		caption = msg.Caption
	case msg.Audio != nil:
		messageType = db.AUDIO
		fileID = msg.Audio.FileId
		caption = msg.Caption
	case msg.Voice != nil:
		messageType = db.VOICE
		fileID = msg.Voice.FileId
		caption = msg.Caption
	case msg.Video != nil:
		messageType = db.VIDEO
		fileID = msg.Video.FileId
		caption = msg.Caption
	case msg.VideoNote != nil:
		messageType = db.VIDEO_NOTE
		fileID = msg.VideoNote.FileId
	default:
		messageType = db.TEXT
		content = "[Unsupported message type]"
	}

	err = captcha.StoreMessageForCaptcha(user.Id, chat.Id, attempt.ID, messageType, content, fileID, caption)
	if err != nil {
		log.Errorf("Failed to store message for user %d with pending captcha: %v", user.Id, err)
	}

	_ = helpers.DeleteMessageWithErrorHandling(bot, chat.Id, msg.MessageId)

	return ext.EndGroups
}

func cleanupExpiredCaptchaAttempts(ctx context.Context, bot *gotgbot.Bot) error {
	defer error_handling.RecoverFromPanic("CaptchaCleanupExpiredAttempts", "captcha")

	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	attempts, err := captcha.GetExpiredCaptchaAttempts()
	if err != nil {
		return err
	}

	if len(attempts) == 0 {
		return nil
	}
	if bot == nil {
		return errors.New("captcha cleanup has no bot")
	}

	log.Infof("[CaptchaCleanup] Processing %d expired captcha attempts", len(attempts))

	var cleanupErr error
	for _, attempt := range attempts {
		select {
		case <-ctx.Done():
			log.Warn("[CaptchaCleanup] Cleanup cancelled due to timeout")
			return ctx.Err()
		default:
		}

		if _, err = expireCaptchaAttempt(bot, attempt); err != nil {
			cleanupErr = errors.Join(cleanupErr, err)
		}
	}
	return cleanupErr
}

func runCaptchaCleanupTick(baseCtx context.Context, bot *gotgbot.Bot) {
	defer error_handling.RecoverFromPanic("CaptchaCleanup", "captcha")

	ctx, cancel := context.WithTimeout(baseCtx, 2*time.Minute)
	defer cancel()

	if err := cleanupExpiredCaptchaAttempts(ctx, bot); err != nil {
		log.Errorf("[CaptchaCleanup] Cleanup error: %v", err)
	}
}

func unmuteExpiredCaptchaUsers(bot *gotgbot.Bot) {
	if bot == nil {
		return
	}

	users, err := captcha.GetUsersToUnmute()
	if err != nil {
		log.Errorf("[CaptchaUnmute] Failed to get users to unmute: %v", err)
		return
	}

	if len(users) == 0 {
		return
	}

	log.Infof("[CaptchaUnmute] Processing %d users to unmute", len(users))

	for _, user := range users {
		// The schedule is a snapshot: the member may have been banned or left since. A restrict
		// on a banned member would replace the ban, so only a member or a restricted member is
		// unmuted, and a schedule for anyone else is dropped (C3).
		member, liveErr := bot.GetChatMember(user.ChatID, user.UserID, nil)
		if liveErr != nil {
			log.Warnf("[CaptchaUnmute] Could not read user %d in chat %d (will retry): %v", user.UserID, user.ChatID, liveErr)
			continue
		}
		if owns, _ := captchaRowOwnsMute(member.MergeChatMember(), user); !owns {
			log.Infof("[CaptchaUnmute] User %d in chat %d is %s and no longer under the captcha's mute, removing from muted list",
				user.UserID, user.ChatID, member.GetStatus())
			if _, deleteErr := captcha.DeleteMutedUserIfUnchanged(user.ID, user.UnmuteAt); deleteErr != nil {
				log.Errorf("[CaptchaUnmute] Failed to delete schedule %d: %v", user.ID, deleteErr)
			}
			continue
		}
		err := unmuteCaptchaUser(bot, user.ChatID, user.UserID)
		if err != nil {
			if isPermanentUnmuteError(err) {
				log.Infof("[CaptchaUnmute] User %d no longer in chat %d, removing from muted list: %v",
					user.UserID, user.ChatID, err)
				if _, deleteErr := captcha.DeleteMutedUserIfUnchanged(user.ID, user.UnmuteAt); deleteErr != nil {
					log.Errorf("[CaptchaUnmute] Failed to delete permanent schedule %d: %v", user.ID, deleteErr)
				}
			} else {
				log.Warnf("[CaptchaUnmute] Failed to unmute user %d in chat %d (will retry): %v",
					user.UserID, user.ChatID, err)
			}
			continue
		}

		deleted, deleteErr := captcha.DeleteMutedUserIfUnchanged(user.ID, user.UnmuteAt)
		if deleteErr != nil {
			log.Errorf("[CaptchaUnmute] Failed to delete muted user record %d: %v", user.ID, deleteErr)
			continue
		}
		if deleted {
			log.Infof("[CaptchaUnmute] Unmuted user %d in chat %d", user.UserID, user.ChatID)
			continue
		}

		current, currentErr := captcha.GetMutedUser(user.UserID, user.ChatID)
		if currentErr != nil {
			log.Errorf("[CaptchaUnmute] Failed to reload schedule for user %d: %v", user.UserID, currentErr)
		} else if current != nil && current.UnmuteAt.After(user.UnmuteAt) {
			if _, remuteErr := bot.RestrictChatMember(user.ChatID, user.UserID, MutedPermissions,
				&gotgbot.RestrictChatMemberOpts{UntilDate: current.MuteUntil}); remuteErr != nil {
				log.Errorf("[CaptchaUnmute] Failed to restore newer mute for user %d: %v", user.UserID, remuteErr)
			}
		}
	}
}

func startCaptchaWorkers(bot *gotgbot.Bot) {
	startCaptchaLifecycleTask(func(ctx context.Context) {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				runCaptchaCleanupTick(ctx, bot)
			case <-ctx.Done():
				return
			}
		}
	})

	startCaptchaLifecycleTask(func(ctx context.Context) {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				func() {
					defer error_handling.RecoverFromPanic("CaptchaUnmute", "captcha")
					unmuteExpiredCaptchaUsers(bot)
				}()
			case <-ctx.Done():
				return
			}
		}
	})
}

type captchaCommandSpec struct {
	name    string
	checks  []helpers.CheckFunc
	handler func(*gotgbot.Bot, *ext.Context) error
}

// captchaCommands are the /captcha* commands with the checks each runs before its handler. A form that
// changes something also asks for can_restrict_members, inside the handler.
func captchaCommands() []captchaCommandSpec {
	fullAdmin := []helpers.CheckFunc{helpers.RequireGroup(), helpers.RequireUserAdmin(), helpers.RequireBotAdmin()}
	userAdmin := []helpers.CheckFunc{helpers.RequireGroup(), helpers.RequireUserAdmin()}
	userOnly := []helpers.CheckFunc{helpers.RequireUserAdmin()}
	return []captchaCommandSpec{
		{"captcha", append([]helpers.CheckFunc{helpers.CheckDisabled("captcha")}, fullAdmin...), captchaModule.captchaCommand},
		{"captchamode", append([]helpers.CheckFunc{helpers.CheckDisabled("captchamode")}, userAdmin...), captchaModule.captchaModeCommand},
		{"captchatime", append([]helpers.CheckFunc{helpers.CheckDisabled("captchatime")}, userAdmin...), captchaModule.captchaTimeCommand},
		{"captchaaction", append([]helpers.CheckFunc{helpers.CheckDisabled("captchaaction")}, userAdmin...), captchaModule.captchaActionCommand},
		{"captchamaxattempts", append([]helpers.CheckFunc{helpers.CheckDisabled("captchamaxattempts")}, fullAdmin...), captchaModule.captchaMaxAttemptsCommand},
		{"captchapending", append([]helpers.CheckFunc{helpers.CheckDisabled("captchapending")}, userOnly...), captchaModule.viewPendingMessages},
		{"captchaclear", append([]helpers.CheckFunc{helpers.CheckDisabled("captchaclear")}, userOnly...), captchaModule.clearPendingMessages},
	}
}

func LoadCaptcha(dispatcher *ext.Dispatcher) {
	SetModuleEnabled(captchaModule.moduleName, true)

	dispatcher.AddHandlerToGroup(handlers.NewMessage(nil, captchaModule.handlePendingCaptchaMessage), -10)

	for _, cfg := range captchaCommands() {
		desc := helpers.CommandDescriptor{Name: cfg.name, RequiredChecks: cfg.checks}
		helpers.WrapCommand(dispatcher, desc, pipelineHandler(cfg.handler))
	}

	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix("captcha_verify"), captchaModule.captchaVerifyCallback))
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix("captcha_refresh"), captchaModule.captchaRefreshCallback))
}

func init() {
	RegisterLegacyModule("Captcha", 220, LoadCaptcha)
	for _, cfg := range captchaCommands() {
		desc := helpers.CommandDescriptor{Name: cfg.name, RequiredChecks: cfg.checks}
		RegisterAnonymousAdminHandler(cfg.name, anonPipelineHandler(desc, cfg.handler))
	}
}

// captchaHeldLine is one line of the held-messages list: the template without its own surrounding whitespace, with
// the indent before it and the line break after it, so every translation lays the list out the same way.
func captchaHeldLine(template, indent, end string) string {
	return indent + strings.Trim(template, " \n") + end
}
