package modules

import (
	"context"
	"errors"
	"strconv"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/adminguard"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/filteropts"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// What protects a group and what of it does not work. The Protection page, its line on Main and the
// text after the bot was added all read it here, so they cannot disagree.

// protectionState is what the eight parts of a group's protection are set to.
type protectionState struct {
	Captcha   *models.CaptchaSettings
	Flood     *models.AntifloodSettings
	Newcomers newcomers.Settings
	AI        aispam.Mode
	Disguised bool
	Log       *models.LogChannel // nil without a linked log channel
	Guard     bool               // the admin guard, which only the owner turns on
}

// protectionRead is a variable so a test can fail it.
var protectionRead = readProtection

// readProtection reads the parts from the database and creates nothing. An error is the first read that
// failed.
func readProtection(ctx context.Context, chatID int64) (s protectionState, err error) {
	if s.Captcha, err = captcha.GetCaptchaSettingsFresh(ctx, chatID); err != nil {
		return s, err
	}
	if s.Flood, _, err = antiflood.GetFloodFreshContext(ctx, chatID); err != nil {
		return s, err
	}
	if s.Newcomers, err = newcomers.GetFresh(ctx, chatID); err != nil {
		return s, err
	}
	ai, err := aispam.LoadSettingsFresh(ctx, chatID)
	if err != nil {
		return s, err
	}
	s.AI = ai.Mode()
	words, err := filteropts.GetFresh(ctx, chatID)
	if err != nil {
		return s, err
	}
	s.Disguised = words.CatchDisguised
	if s.Log, err = logchannels.LoadContext(ctx, chatID); err != nil {
		return s, err
	}
	guard, err := adminguard.GetFresh(ctx, chatID)
	s.Guard = guard.Enabled
	return s, err
}

// protectionParts are the eight parts in the page's order, each with the settings page that owns it.
var protectionParts = []struct {
	NameKey, Page string
	On            func(protectionState) bool
}{
	{"settings_page_captcha", settingsPageCaptcha, func(s protectionState) bool { return s.Captcha.Enabled }},
	{"settings_page_antiflood", settingsPageAntiflood, func(s protectionState) bool { return s.Flood.Limit > 0 }},
	{"settings_prot_repeat", settingsPageNewcomers, func(s protectionState) bool { return s.Newcomers.RepeatAction != newcomers.RepeatOff }},
	{"settings_prot_newcomers", settingsPageNewcomers, func(s protectionState) bool {
		return s.Newcomers.NoLinks || s.Newcomers.NoForwards || s.Newcomers.NoMedia || s.Newcomers.NoMentions
	}},
	{"settings_prot_ai", settingsPageAISpam, func(s protectionState) bool { return s.AI == aispam.ModeOn }},
	{"settings_prot_disguised", settingsPageBlacklist, func(s protectionState) bool { return s.Disguised }},
	{"settings_page_log", settingsPageLog, func(s protectionState) bool { return s.Log != nil }},
	{"settings_page_adminguard", settingsPageAdminGuard, func(s protectionState) bool { return s.Guard }},
}

// protectionCount returns how many of the parts are on.
func protectionCount(s protectionState) (on int) {
	for _, part := range protectionParts {
		if part.On(s) {
			on++
		}
	}
	return on
}

// protectionProblem is one thing that does not work: its text and the features it stops, by name key.
type protectionProblem struct {
	Key      string
	Features []string
}

// protectionKnownProblems are the problems the bot knows of without asking Telegram.
func protectionKnownProblems(ctx context.Context, b *gotgbot.Bot, chatID int64, s protectionState) (found []protectionProblem) {
	switch {
	case s.AI != aispam.ModeOff && !aispamConfigured():
		found = append(found, protectionProblem{Key: "settings_prot_ai_cannot"})
	case s.AI == aispam.ModePractice && !logchannels.CategoryEnabled(s.Log, logchannels.CategoryAutomated):
		found = append(found, protectionProblem{Key: "settings_prot_practice"})
	}
	if s.Captcha.Enabled && s.Captcha.CaptchaMode == "turnstile" {
		if _, ok := captchaWebAvailable(b); !ok {
			found = append(found, protectionProblem{Key: "settings_prot_captcha_web"})
		}
	}
	if stopped := protectionWithoutRedis(ctx, chatID, s); len(stopped) > 0 {
		found = append(found, protectionProblem{Key: "settings_prot_no_redis", Features: stopped})
	}
	return found
}

// protectionWithoutRedis names the switched-on features that stop while Redis is away: they count in it.
// It is empty while Redis answers.
func protectionWithoutRedis(ctx context.Context, chatID int64, s protectionState) (names []string) {
	if client := raidRedis(); client != nil {
		pingCtx, cancel := context.WithTimeout(ctx, raidRedisTimeout)
		defer cancel()
		if client.Ping(pingCtx).Err() == nil {
			return nil
		}
	}
	if s.Newcomers.RepeatAction != newcomers.RepeatOff {
		names = append(names, "bot_alarm_feature_repeat")
	}
	if s.Newcomers.ReactionGuard {
		names = append(names, "modlog_rule_reaction")
	}
	if s.Guard {
		names = append(names, "settings_page_adminguard")
	}
	raid, err := raidSettingsLookup(ctx, chatID)
	if err != nil {
		log.Warnf("[Protection] the lockdown settings of chat %d could not be read: %s", chatID, escalationErrClass(err))
	} else if raidAnyTriggerOn(raid) {
		names = append(names, "bot_alarm_feature_lockdown")
	}
	return names
}

// protectionAIPaused reports an AI spam filter that is on and can run, and yet checks nothing because it
// may not delete.
func protectionAIPaused(chatID int64, s protectionState) bool {
	return s.AI == aispam.ModeOn && aispamConfigured() && aispamPausedForRight(chatID)
}

// protectionLiveProblems asks Telegram for the bot's own record in the group and in its log channel, at
// most two calls through the deletion pacer. unknown reports that one of them gave no answer.
func protectionLiveProblems(ctx context.Context, b *gotgbot.Bot, group *gotgbot.Chat, s protectionState) (found []protectionProblem, unknown bool) {
	bot, err := deletionReadBotRecord(ctx, b, group.Id, settingsDelHereTimeout)
	switch admin, known := protectionIsAdmin(bot, err); {
	case !known:
		unknown = true
		if protectionAIPaused(group.Id, s) {
			found = append(found, protectionProblem{Key: "settings_prot_ai_paused"})
		}
	case !admin:
		found = append(found, protectionProblem{Key: "settings_prot_no_admin"})
	default:
		held := botRightsOf(group.Type, bot)
		if held&botRightDelete != 0 {
			aispamRightBack(group.Id)
		}
		found = protectionMissingRights(group, held)
	}
	if s.Log != nil {
		bot, err = deletionReadBotRecord(ctx, b, s.Log.LogChannelID, settingsDelHereTimeout)
		switch admin, known := protectionIsAdmin(bot, err); {
		case !known:
			unknown = true
		case !admin || !bot.CanPostMessages:
			found = append(found, protectionProblem{Key: "settings_prot_log_refused"})
		}
	}
	return found, unknown
}

// protectionIsAdmin reads the bot's own record as a yes or a no. No answer, a rate limit and a server
// error are neither.
func protectionIsAdmin(bot gotgbot.MergedChatMember, err error) (admin, known bool) {
	if err != nil {
		return false, !errors.Is(err, ratelimit.ErrRateLimited) && cache.IsBotGoneError(err)
	}
	return bot.Status == gotgbot.ChatMemberStatusAdministrator, bot.Status != ""
}

// protectionMissingRights names, per right the bot does not hold, the switched-on features that need it.
func protectionMissingRights(group *gotgbot.Chat, held botRight) (found []protectionProblem) {
	restrict := "settings_prot_no_restrict"
	if group.Type == gotgbot.ChatTypeGroup {
		restrict = "settings_prot_basic"
	}
	for _, r := range []struct {
		right botRight
		key   string
	}{
		{botRightDelete, "settings_prot_no_delete"}, {botRightRestrict, restrict}, {botRightInvite, "settings_prot_no_invite"},
	} {
		if held&r.right != 0 {
			continue
		}
		if names, _ := botRightFeaturesOf(group.Id, r.right); len(names) > 0 {
			found = append(found, protectionProblem{Key: r.key, Features: names})
		}
	}
	return found
}

// protectionHints returns the hints about Telegram's own switches that the group's getChat calls for. A
// basic group has none of them.
func protectionHints(full *gotgbot.ChatFullInfo) (keys []string) {
	if full == nil || full.Type != gotgbot.ChatTypeSupergroup {
		return nil
	}
	if full.SlowModeDelay == 0 {
		keys = append(keys, "settings_prot_slow")
	}
	if (full.Username != "" || full.LinkedChatId != 0) && !full.JoinToSendMessages {
		keys = append(keys, "settings_prot_open_write")
	}
	return keys
}

// protectionFloodLimit is the antiflood limit of the recommended set. Chosen by the author, not measured.
const protectionFloodLimit = 10

// protectionSetItem is one part of the recommended set.
type protectionSetItem struct {
	Name func(tr *i18n.Translator) string                    // in the result
	Line func(tr *i18n.Translator, s protectionState) string // on the card: what will change
	Off  func(protectionState) bool
	// TurnOn goes through the setting's own apply function. It changes nothing that is already set.
	TurnOn func(ctx context.Context, b *gotgbot.Bot, chatID, by int64) error
}

// protectionSet is the recommended set, in the order it is turned on. The AI spam filter is not in it,
// because it sends members' messages to a provider.
var protectionSet = []protectionSetItem{
	{
		Name: protectionWord("settings_page_captcha"),
		Line: func(tr *i18n.Translator, s protectionState) string {
			mode, _ := settingsCaptchaModeWords(tr, s.Captcha.CaptchaMode)
			return settingsText(tr, "settings_prot_set_captcha", i18n.TranslationParams{
				"mode": mode, "action": settingsCaptchaActionWord(tr, s.Captcha.FailureAction),
			})
		},
		Off: func(s protectionState) bool { return !s.Captcha.Enabled },
		TurnOn: func(_ context.Context, b *gotgbot.Bot, chatID, _ int64) error {
			return applyCaptchaEnabled(b, chatID, true).Err
		},
	},
	{
		Name: protectionWord("settings_page_antiflood"),
		Line: func(tr *i18n.Translator, s protectionState) string {
			return settingsText(tr, "settings_prot_set_flood", i18n.TranslationParams{
				"limit": strconv.Itoa(protectionFloodLimit), "action": settingsFloodPageActionWord(tr, s.Flood),
			})
		},
		Off: func(s protectionState) bool { return s.Flood.Limit == 0 },
		TurnOn: func(ctx context.Context, _ *gotgbot.Bot, chatID, _ int64) error {
			// Asked again: another admin may have set a limit since the state was read.
			now, _, err := antiflood.GetFloodFreshContext(ctx, chatID)
			if err != nil || now.Limit != 0 {
				return err
			}
			return applyFloodLimit(ctx, chatID, protectionFloodLimit).Err
		},
	},
	protectionNewcomerItem(protectionWord("settings_prot_repeat"), "settings_prot_set_repeat",
		func(s newcomers.Settings) bool { return s.RepeatAction == newcomers.RepeatOff },
		func(s *newcomers.Settings) { s.RepeatAction = newcomers.RepeatDelete }),
	protectionNewcomerItem(protectionNewcomerWord("settings_nc_rule_links"), "settings_prot_set_links",
		func(s newcomers.Settings) bool { return !s.NoLinks },
		func(s *newcomers.Settings) { s.NoLinks = true }),
	protectionNewcomerItem(protectionNewcomerWord("settings_nc_rule_forwards"), "settings_prot_set_forwards",
		func(s newcomers.Settings) bool { return !s.NoForwards },
		func(s *newcomers.Settings) { s.NoForwards = true }),
	{
		Name: protectionWord("settings_prot_disguised"),
		Line: func(tr *i18n.Translator, _ protectionState) string {
			return settingsText(tr, "settings_prot_set_disguised")
		},
		Off: func(s protectionState) bool { return !s.Disguised },
		TurnOn: func(ctx context.Context, _ *gotgbot.Bot, chatID, by int64) error {
			return applyCatchDisguised(ctx, chatID, true, by)
		},
	},
}

func protectionWord(key string) func(*i18n.Translator) string {
	return func(tr *i18n.Translator) string { return settingsText(tr, key) }
}

func protectionNewcomerWord(ruleKey string) func(*i18n.Translator) string {
	return func(tr *i18n.Translator) string {
		return settingsText(tr, "settings_prot_newcomers") + " (" + settingsText(tr, ruleKey) + ")"
	}
}

// protectionNewcomerItem is an item kept in the newcomer settings. Whether it is off is asked again on the
// locked row, so another admin's choice of a moment ago stands.
func protectionNewcomerItem(
	name func(*i18n.Translator) string, lineKey string, off func(newcomers.Settings) bool, set func(*newcomers.Settings),
) protectionSetItem {
	return protectionSetItem{
		Name: name,
		Line: func(tr *i18n.Translator, _ protectionState) string { return settingsText(tr, lineKey) },
		Off:  func(s protectionState) bool { return off(s.Newcomers) },
		TurnOn: func(ctx context.Context, _ *gotgbot.Bot, chatID, by int64) error {
			_, err := applyNewcomerSettings(ctx, chatID, by, func(s *newcomers.Settings) {
				if off(*s) {
					set(s)
				}
			})
			return err
		},
	}
}

// protectionSetOff returns the items of the recommended set that are off.
func protectionSetOff(s protectionState) (off []protectionSetItem) {
	for _, item := range protectionSet {
		if item.Off(s) {
			off = append(off, item)
		}
	}
	return off
}

// protectionTurnOn turns the items on one after another and goes on after one that fails. It judges no
// person's rights. The captcha and antiflood rows need the group's own row, which a group whose only word so
// far was an anonymous admin's does not have.
func protectionTurnOn(b *gotgbot.Bot, group *gotgbot.Chat, by int64, items []protectionSetItem) (done, failed []protectionSetItem) {
	if err := chats.EnsureChatInDb(group.Id, group.Title); err != nil {
		log.Warnf("[Protection] the row of chat %d could not be made: %s", group.Id, escalationErrClass(err))
	}
	for _, item := range items {
		ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
		err := item.TurnOn(ctx, b, group.Id, by)
		cancel()
		if err != nil {
			log.Warnf("[Protection] a part of the recommended set was not turned on in chat %d: %s", group.Id, escalationErrClass(err))
			failed = append(failed, item)
			continue
		}
		done = append(done, item)
	}
	return done, failed
}
