package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/adminindex"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/greetings"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberreq"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
)

const (
	// botAlarmEvery is how long postBotAlarmOnce stays quiet about one kind of trouble in one group.
	botAlarmEvery = 24 * time.Hour

	// botAlarmLostLife is how long the bot remembers that it told a group about a lost right, so it
	// can say when the right is back. Chosen by the author, not measured.
	botAlarmLostLife = 90 * 24 * time.Hour

	// botAlarmCaptcha is the kind of the alarm of a captcha that cannot mute (botAlarmCaptchaRefused).
	botAlarmCaptcha = "captcha"
)

// botAlarmTarget is one chat an alarm can go to.
type botAlarmTarget struct {
	Name   string // for the log line only
	ChatID int64
	Header string // names the group when the alarm is read somewhere else
	Tr     *i18n.Translator
	// LogChat is set for the log channel copy, which is a log post about that group.
	LogChat *gotgbot.Chat
}

// botAlarmParams gives an alarm's parameters in the language of whoever reads it. Values are HTML:
// the caller escapes what a person typed.
type botAlarmParams func(*i18n.Translator) i18n.TranslationParams

// botAlarmTargets are the places an alarm about the group goes to, best first: its log channel (the
// automatic category), else its owner in private, else the group itself. The owner is the creator the
// bot last saw in the group's administrator list, a hint that is good enough for being told about
// trouble and authorises nothing.
func botAlarmTargets(chat *gotgbot.Chat) []botAlarmTarget {
	header := fmt.Sprintf("<b>%s</b> (<code>%d</code>)\n", staffDisplayTitle(chat.Title), chat.Id)
	groupTr := staffChatTranslator(chat.Id)
	var targets []botAlarmTarget
	if channelID, ok := logChannelOf(context.Background(), chat.Id, logchannels.CategoryAutomated); ok {
		targets = append(targets, botAlarmTarget{Name: "log channel", ChatID: channelID, Tr: groupTr, LogChat: chat})
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidSettingsTimeout)
	defer cancel()
	rows, err := adminindex.ListChatFresh(ctx, chat.Id)
	if err != nil {
		log.Warnf("[BotAlarm] the owner of chat %d could not be read: %s", chat.Id, escalationErrClass(err))
	}
	for _, row := range rows {
		if row.Role == models.AdminIndexRoleCreator {
			targets = append(targets, botAlarmTarget{
				Name: "owner", ChatID: row.UserID, Header: header, Tr: i18n.MustNewTranslator(lang.GetUserLanguage(ctx, row.UserID)),
			})
			break
		}
	}
	return append(targets, botAlarmTarget{Name: "group", ChatID: chat.Id, Tr: groupTr})
}

// postBotAlarm tells the people of a group that something of the bot needs them: the text of key
// goes to the first of botAlarmTargets that takes it. It reports whether somebody was told; an answer
// that never came counts as told, so nobody reads the same alarm twice. It waits for Telegram, so an
// update's handler calls it inside raidPostAsync.
func postBotAlarm(b *gotgbot.Bot, chat *gotgbot.Chat, key string, params botAlarmParams) bool {
	return sendBotAlarm(b, chat.Id, botAlarmTargets(chat), key, params)
}

// postBotAlarmOnce is postBotAlarm at most once in 24 hours per group and kind, across replicas. An
// alarm nobody received does not count. Without Redis nothing is sent, because nothing could stop a
// repeat.
func postBotAlarmOnce(b *gotgbot.Bot, chat *gotgbot.Chat, kind, key string, params botAlarmParams) bool {
	if !botAlarmMark(chat.Id, kind, botAlarmEvery) {
		return false
	}
	if postBotAlarm(b, chat, key, params) {
		return true
	}
	botAlarmUnmark(chat.Id, kind)
	return false
}

func botAlarmLogPost(v logView, sentence string) logPost {
	return logPost{Icon: "🤖", Tag: "log_t_bot_alarm", Body: sentence}
}

func sendBotAlarm(b *gotgbot.Bot, chatID int64, targets []botAlarmTarget, key string, params botAlarmParams) bool {
	for _, to := range targets {
		var values i18n.TranslationParams
		if params != nil {
			values = params(to.Tr)
		}
		text := to.Header + settingsText(to.Tr, key, values)
		if to.LogChat != nil {
			view := logView{Tr: to.Tr, Loc: chatClockOf(chatID)}
			text = botAlarmLogPost(view, text).html(view, to.LogChat, logNow())
		}
		if botAlarmSendTo(b, chatID, to, key, text, nil) {
			return true
		}
	}
	return false
}

// botAlarmSendTo sends one copy of an alarm, with a keyboard when markup is not nil, and reports
// that no other target is to be tried: it arrived, or the answer never came. Only a refusal by
// Telegram says somebody else should be told.
func botAlarmSendTo(b *gotgbot.Bot, chatID int64, to botAlarmTarget, key, text string, markup gotgbot.ReplyMarkup) bool {
	ctx, cancel := context.WithTimeout(context.Background(), raidPostTimeout)
	defer cancel()
	_, err := b.SendMessageWithContext(ctx, to.ChatID, text, &gotgbot.SendMessageOpts{
		ParseMode: formatting.HTML, LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		ReplyMarkup: markup,
	})
	if err == nil {
		return true
	}
	log.Warnf("[BotAlarm] %s of chat %d was not delivered to its %s: %s", key, chatID, to.Name, forwardBlockErrClass(err))
	var tgErr *gotgbot.TelegramError
	return !errors.As(err, &tgErr) || tgErr.Code < 400 || tgErr.Code > 499
}

func botAlarmKey(chatID int64, kind string) string {
	return fmt.Sprintf("xenobot:alarm:{%d}:%s", chatID, kind)
}

// botAlarmMark sets a group's mark and reports whether this call set it. No Redis and an error say no.
func botAlarmMark(chatID int64, kind string, life time.Duration) bool {
	client := raidRedis()
	if client == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(cache.Context, raidRedisTimeout)
	defer cancel()
	won, err := client.SetNX(ctx, botAlarmKey(chatID, kind), "1", life).Result()
	if err != nil {
		log.Debugf("[BotAlarm] the mark %s of chat %d was not set: %v", kind, chatID, err)
	}
	return err == nil && won
}

// botAlarmUnmark removes a group's mark and reports whether this call removed it.
func botAlarmUnmark(chatID int64, kind string) bool {
	client := raidRedis()
	if client == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(cache.Context, raidRedisTimeout)
	defer cancel()
	n, err := client.Del(ctx, botAlarmKey(chatID, kind)).Result()
	if err != nil {
		log.Debugf("[BotAlarm] the mark %s of chat %d was not removed: %v", kind, chatID, err)
	}
	return err == nil && n > 0
}

// telegramMissingRight reports whether Telegram refused a request because the bot lacks an
// administrator right. Any other refusal, a rate limit, a 5xx and a lost answer say nothing about it.
func telegramMissingRight(err error) bool {
	var tgErr *gotgbot.TelegramError
	if !errors.As(err, &tgErr) || !isTelegramClientError(err) {
		return false
	}
	text := strings.ToLower(tgErr.Description)
	return strings.Contains(text, "not enough rights") || strings.Contains(text, "chat_admin_required")
}

// botAlarmCaptchaRefused tells the group, once a day, that its captcha lets people in unchecked because
// the bot may not mute them. err is Telegram's answer to the mute of a joiner.
func botAlarmCaptchaRefused(b *gotgbot.Bot, chat *gotgbot.Chat, err error) {
	if !telegramMissingRight(err) {
		return
	}
	group := *chat
	raidPostAsync("botAlarmCaptcha", func() {
		postBotAlarmOnce(b, &group, botAlarmCaptcha, "bot_alarm_captcha", nil)
	})
}

// botRight is a set of the administrator rights the bot's own rules need.
type botRight uint8

const (
	botRightDelete botRight = 1 << iota
	botRightRestrict
	botRightInvite

	// botAlarmRights are the rights whose loss is told; the Protection page names a missing one of any.
	botAlarmRights = botRightDelete | botRightRestrict
)

// botRightMarks are the marks that remember, per right, that its loss was told.
var botRightMarks = []struct {
	Right botRight
	Mark  string
}{
	{botRightDelete, "lost:delete"},
	{botRightRestrict, "lost:restrict"},
}

// botAlarmLocksRead is a variable so a test can fail it.
var botAlarmLocksRead = locks.GetChatLocksCachedContext

// botRightFeatures are the features an alarm names, in its order. Needs is the rights the feature
// uses as the group has it set now, none while it is off or cannot work anyway. The warn limit is not
// one of them: it is on in every group, so every alarm would name it.
var botRightFeatures = []struct {
	NameKey string
	Needs   func(ctx context.Context, chatID int64) (botRight, error)
}{
	{"settings_page_captcha", func(ctx context.Context, chatID int64) (botRight, error) {
		s, err := captcha.GetCaptchaSettingsContext(ctx, chatID)
		return botRightIf(err == nil && s.Enabled, botRightRestrict), err
	}},
	{"settings_page_antiflood", func(ctx context.Context, chatID int64) (botRight, error) {
		s, err := antiflood.GetAntifloodSettingsCachedContext(ctx, chatID)
		on := err == nil && s.Limit > 0
		return botRightIf(on && autoActionEffective(s.Action, s.ActionSecs), botRightRestrict) |
			botRightIf(on && s.DeleteAntifloodMessage, botRightDelete), err
	}},
	{"settings_page_blacklist", func(ctx context.Context, chatID int64) (botRight, error) {
		words, err := blacklists.ListBlacklistEntriesFresh(ctx, chatID)
		var needs botRight
		for _, w := range words {
			needs |= botRightDelete | botRightIf(autoActionEffective(w.Action, w.ActionSecs), botRightRestrict)
		}
		return needs, err
	}},
	{"settings_page_fwdblock", func(ctx context.Context, chatID int64) (botRight, error) {
		link, err := staff.GetLinkOfGroupFresh(chatID)
		if err != nil || link == nil {
			return 0, err
		}
		s, err := forwardBlockRulesLookup(ctx, link.StaffChatID)
		on := err == nil && len(s.Sources) > 0
		return botRightIf(on, botRightDelete) | botRightIf(on && autoActionEffective(s.Action, 0), botRightRestrict), err
	}},
	{"settings_page_locks", func(ctx context.Context, chatID int64) (botRight, error) {
		locked, err := botAlarmLocksRead(ctx, chatID)
		var needs botRight
		for kind, on := range locked {
			switch {
			case !on:
			case kind == "bots": // the one lock that bans and deletes nothing
				needs |= botRightRestrict
			default:
				needs |= botRightDelete
			}
		}
		return needs, err
	}},
	{"settings_page_aispam", func(ctx context.Context, chatID int64) (botRight, error) {
		// Practice deletes nothing, pictures included.
		on := aispamModeNow(ctx, chatID) == aispam.ModeOn && (aispamConfigured() || aispamPicturesOn(ctx, chatID))
		return botRightIf(on, botRightDelete), nil
	}},
	{"settings_page_newcomers", func(ctx context.Context, chatID int64) (botRight, error) {
		s, err := newcomers.Get(ctx, chatID)
		return botRightIf(s.NoLinks || s.NoForwards || s.NoMedia || s.NoMentions || s.ReactionGuard, botRightDelete), err
	}},
	{"bot_alarm_feature_repeat", func(ctx context.Context, chatID int64) (botRight, error) {
		s, err := newcomers.Get(ctx, chatID)
		return botRightIf(s.RepeatAction != newcomers.RepeatOff, botRightDelete) |
			botRightIf(s.RepeatAction == newcomers.RepeatDeleteMute, botRightRestrict), err
	}},
	{"settings_page_mreq", func(ctx context.Context, chatID int64) (botRight, error) {
		s, err := memberReqSettingsLookup(ctx, chatID)
		if err != nil {
			return 0, err
		}
		var needs botRight
		for _, rule := range memberReqRules {
			action := memberreq.ActionOf(s, rule.Store)
			if action == models.RequirementActionOff || (rule.Configured != nil && !rule.Configured()) {
				continue
			}
			needs |= botRightIf(s.DeleteMessages, botRightDelete) | botRightIf(action != models.RequirementActionWarn, botRightRestrict)
		}
		return needs, nil
	}},
	{"settings_page_del", func(_ context.Context, chatID int64) (botRight, error) {
		staffRow, err := deletionStaffLookup(chatID)
		if err != nil || staffRow != nil {
			return 0, err // nothing is deleted by a rule in a Staff Group
		}
		rows := slices.DeleteFunc(settingsDelAllRows(), func(row deletionRow) bool { return !deletion.NeedsDeleteRight(row.Kind) })
		data, err := settingsDelRead(chatID, rows)
		return botRightIf(err == nil && settingsDelCountOn(rows, data) > 0, botRightDelete), err
	}},
	{"bot_alarm_feature_lockdown", func(ctx context.Context, chatID int64) (botRight, error) {
		s, err := raidSettingsLookup(ctx, chatID)
		return botRightIf(err == nil && raidRedis() != nil && raidAnyTriggerOn(s), botRightRestrict), err
	}},
	{"settings_prot_autoapprove", func(ctx context.Context, chatID int64) (botRight, error) {
		s, err := greetings.LoadSettingsContext(ctx, chatID)
		return botRightIf(err == nil && s != nil && s.ShouldAutoApprove, botRightInvite), err
	}},
}

// raidAnyTriggerOn reports whether an automatic lockdown can start in a group with these settings.
func raidAnyTriggerOn(s *models.ChatRaidDetection) bool {
	return s != nil && (s.JoinEnabled || s.FloodEnabled || (s.AIEnabled && raidAIConfigured()))
}

func botRightIf(on bool, right botRight) botRight {
	if on {
		return right
	}
	return 0
}

// botRightFeaturesOf returns the name keys of the group's features that stop, fully or in part,
// without the lost rights, and which of those rights they use. A setting that cannot be read names
// nothing.
func botRightFeaturesOf(chatID int64, lost botRight) (names []string, used botRight) {
	ctx, cancel := context.WithTimeout(context.Background(), raidSettingsTimeout)
	defer cancel()
	for _, f := range botRightFeatures {
		needs, err := f.Needs(ctx, chatID)
		if err != nil {
			log.Warnf("[BotAlarm] a setting of chat %d could not be read: %s", chatID, escalationErrClass(err))
			continue
		}
		if needs&lost != 0 {
			names = append(names, f.NameKey)
			used |= needs & lost
		}
	}
	return names, used
}

// botRightFeatureWords joins the names of features in the reader's language.
func botRightFeatureWords(tr *i18n.Translator, names []string) string {
	words := make([]string, len(names))
	for i, name := range names {
		words[i] = settingsText(tr, name)
	}
	return strings.Join(words, ", ")
}

// botRightsOf returns the rights a member record of the bot gives it. In a basic group an administrator
// has no single rights and Telegram restricts nobody, so the role stands for the rights to delete and to
// invite.
func botRightsOf(chatType string, m gotgbot.MergedChatMember) botRight {
	switch {
	case m.Status != gotgbot.ChatMemberStatusAdministrator:
		return 0
	case chatType == gotgbot.ChatTypeGroup:
		return botRightDelete | botRightInvite
	}
	return botRightIf(m.CanDeleteMessages, botRightDelete) | botRightIf(m.CanRestrictMembers, botRightRestrict) |
		botRightIf(m.CanInviteUsers, botRightInvite)
}

// botRightsNews reads the bot's own my_chat_member update and returns the post it calls for: what
// stops working when the bot lost a right that a feature of the group uses, and one line when a right
// it had told about is back. The caller loads the administrator list again before it runs the post.
// That load forgets the owner of a group the bot is no longer an administrator of, so a loss is
// addressed here, before it, and it finds the owner again when the bot is back, so that line is
// addressed after it. A bot that left or was removed says nothing, and neither does any other update.
func botRightsNews(b *gotgbot.Bot, u *gotgbot.ChatMemberUpdated) (post func()) {
	nothing := func() {}
	if u == nil || u.OldChatMember == nil || u.NewChatMember == nil ||
		(u.Chat.Type != gotgbot.ChatTypeSupergroup && u.Chat.Type != gotgbot.ChatTypeGroup) {
		return nothing
	}
	now, chat := u.NewChatMember.MergeChatMember(), u.Chat
	before := botRightsOf(chat.Type, u.OldChatMember.MergeChatMember()) & botAlarmRights
	after := botRightsOf(chat.Type, now) & botAlarmRights
	if before == after || now.Status == gotgbot.ChatMemberStatusLeft || now.Status == gotgbot.ChatMemberStatusKicked {
		return nothing
	}
	lost, back := before&^after, after&^before
	if back&botRightDelete != 0 {
		aispamRightBack(chat.Id)
	}
	var targets []botAlarmTarget
	if lost != 0 {
		targets = botAlarmTargets(&chat)
	}
	return func() {
		raidPostAsync("botRightsNews", func() {
			botRightsLost(b, &chat, targets, lost, now.Status == gotgbot.ChatMemberStatusAdministrator)
			botRightsBack(b, &chat, back)
		})
	}
}

// botRightsLost tells which features stop without the lost rights, if any does. A linked group's Staff
// Group already hears that the bot is no administrator or cannot restrict members (applyLinkHealth),
// so for such a group only the right to delete is told, and only while the bot is still an
// administrator.
func botRightsLost(b *gotgbot.Bot, chat *gotgbot.Chat, targets []botAlarmTarget, lost botRight, stillAdmin bool) {
	if lost == 0 {
		return
	}
	if link, err := staff.GetLinkOfGroupFresh(chat.Id); err == nil && link != nil {
		lost &= botRightIf(stillAdmin, botRightDelete)
	}
	names, used := botRightFeaturesOf(chat.Id, lost)
	if used == 0 {
		return
	}
	key := "bot_alarm_lost_admin"
	switch {
	case !stillAdmin:
	case used == botRightDelete:
		key = "bot_alarm_lost_delete"
	case used == botRightRestrict:
		key = "bot_alarm_lost_restrict"
	default:
		key = "bot_alarm_lost_both"
	}
	if !sendBotAlarm(b, chat.Id, targets, key, func(tr *i18n.Translator) i18n.TranslationParams {
		return i18n.TranslationParams{"features": botRightFeatureWords(tr, names)}
	}) {
		return
	}
	for _, r := range botRightMarks {
		if used&r.Right != 0 {
			botAlarmMark(chat.Id, r.Mark, botAlarmLostLife)
		}
	}
	if slices.Contains(names, "settings_page_captcha") {
		botAlarmMark(chat.Id, botAlarmCaptcha, botAlarmEvery) // said just now, so the next joiner does not repeat it
	}
	if slices.Contains(names, "settings_page_aispam") {
		botAlarmMark(chat.Id, botAlarmAISpam, botAlarmEvery) // nor the next refused deletion
	}
}

// botRightsBack says in one line that a right is back, when its loss was told. The mark of the loss
// goes with it, so one replica says it once.
func botRightsBack(b *gotgbot.Bot, chat *gotgbot.Chat, back botRight) {
	var told botRight
	for _, r := range botRightMarks {
		if back&r.Right != 0 && botAlarmUnmark(chat.Id, r.Mark) {
			told |= r.Right
		}
	}
	switch told {
	case 0:
		return
	case botRightDelete:
		postBotAlarm(b, chat, "bot_alarm_back_delete", nil)
	case botRightRestrict:
		postBotAlarm(b, chat, "bot_alarm_back_restrict", nil)
	default:
		postBotAlarm(b, chat, "bot_alarm_back_both", nil)
	}
	if told&botRightRestrict != 0 {
		botAlarmUnmark(chat.Id, botAlarmCaptcha)
	}
}
