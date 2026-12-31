package modules

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/disabling"
	"github.com/uasneppy/Xenobot-72/xenobot/db/greetings"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reactions"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// /features (Phase 47, DISC-01, P47-01) is one card that tells every member which companion features are on in
// their group right now. It is read only and uses no AI: every answer is built from cached state (the conversation
// setting, the presence settings, the static reaction rules, the greetings switches and the disabled commands)
// under one short context and sent inside the handler. The catalog holds fixed locale lines only, so nothing an
// admin stored (an archive target, a topic, a card, a word list) can reach the group through it, and a Staff Group
// or a private chat gets a neutral answer before anything is read.

const (
	// featuresCooldownSuffix is the per-chat cooldown key's tail, after presenceChatTag.
	featuresCooldownSuffix = "feat:cd"
	// featuresBullet starts every line of the card.
	featuresBullet = "• "
)

var (
	// featuresReadTimeout bounds the state read of one /features. A variable only so a test can change it.
	featuresReadTimeout = 2 * time.Second
	// featuresCooldown is the least time between two answers of /features in one group. A variable only so a
	// test can change it; 0 or less turns the cooldown off.
	featuresCooldown = 15 * time.Second

	// Test seams over the cached readers the card is built from.
	featuresConvLookup    = chatConvGet
	featuresReactionRules = reactions.GetReactionRulesContext
	featuresGreetings     = greetings.LoadSettingsContext
	featuresDisabled      = disabling.GetChatDisabledCMDsCachedContext
)

// featuresCooldownKey is one group's /features cooldown (xenobot:presence:{<chat>}:feat:cd).
func featuresCooldownKey(chatID int64) string {
	return presenceChatTag(chatID) + featuresCooldownSuffix
}

// featuresClaimCooldown claims the group's cooldown (SET NX). It is a cost control on a member's own command
// reply and not a gate, so it fails open: no Redis client, a Redis error or a cooldown of 0 allows the answer.
func featuresClaimCooldown(ctx context.Context, chatID int64) bool {
	client := chatRedisClient()
	if client == nil || featuresCooldown <= 0 {
		return true
	}
	setCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	won, err := client.SetNX(setCtx, featuresCooldownKey(chatID), "1", featuresCooldown).Result()
	return err != nil || won
}

// featuresState is everything the catalog judges: the cached settings of one group.
type featuresState struct {
	conv            chatconv.Settings
	providerOK      bool
	pres            presence.Settings
	staticReactions int
	welcome         bool
	goodbye         bool
	disabled        map[string]bool
}

// ai reports whether the owner's Conversations switch is on with a provider this server can run.
func (s featuresState) ai() bool { return s.conv.Enabled && s.providerOK }

// withLog reports whether the owner's Message log switch is on as well.
func (s featuresState) withLog() bool { return s.ai() && s.conv.LogEnabled }

// featuresReadState reads the group's cached state. Any read error is returned: the card never guesses.
func featuresReadState(ctx context.Context, chatID int64) (featuresState, error) {
	var state featuresState
	conv, err := featuresConvLookup(ctx, chatID)
	if err != nil {
		return state, err
	}
	state.conv = conv
	state.providerOK = chatProviderConfigured(conv.Provider)
	pres, err := presenceSettingsGet(ctx, chatID)
	if err != nil {
		return state, err
	}
	state.pres = pres
	rules, err := featuresReactionRules(ctx, chatID)
	if err != nil {
		return state, err
	}
	state.staticReactions = len(rules)
	greet, err := featuresGreetings(ctx, chatID)
	if err != nil {
		return state, err
	}
	// A missing block reads on, as the join and leave paths read it.
	state.welcome = greet == nil || greet.WelcomeSettings == nil || greet.WelcomeSettings.ShouldWelcome
	state.goodbye = greet == nil || greet.GoodbyeSettings == nil || greet.GoodbyeSettings.ShouldGoodbye
	state.disabled = map[string]bool{}
	for _, name := range featuresDisabled(ctx, chatID) {
		state.disabled[strings.ToLower(name)] = true
	}
	return state, nil
}

// featuresEntry is one line the card can show: its locale key, the command it advertises (omitted while that
// command is disabled in the group) and the test that says it is on.
type featuresEntry struct {
	key     string
	command string
	on      func(featuresState) bool
}

// featuresCatalog is the card's lines in the order they appear.
var featuresCatalog = []featuresEntry{
	{key: "features_line_chat", command: "ask", on: func(s featuresState) bool { return s.ai() }},
	{key: "features_line_vocative", on: func(s featuresState) bool { return s.ai() && s.pres.VocativeEnabled }},
	{key: "features_line_floor", on: func(s featuresState) bool { return s.ai() && s.pres.ActiveFloor }},
	{key: "features_line_briefs", command: "unrollshort", on: func(s featuresState) bool { return s.withLog() }},
	{key: "features_line_pmbrief", on: func(s featuresState) bool { return s.withLog() && s.pres.PMBriefReact }},
	{key: "features_line_memories", command: "memories", on: func(s featuresState) bool { return s.ai() && s.conv.MemoriesEnabled }},
	{key: "features_line_days", on: func(s featuresState) bool { return s.providerOK && chatDaysOwnerOn(s.conv) }},
	{key: "features_line_chime", on: func(s featuresState) bool { return s.withLog() && s.pres.ChimeMode != presence.ChimeModeOff }},
	{key: "features_line_aireact", on: func(s featuresState) bool {
		return s.ai() && (s.pres.AIReactMode == presence.AIReactModeLow || s.pres.AIReactMode == presence.AIReactModeMedium)
	}},
	{key: "features_line_lore", on: func(s featuresState) bool { return s.withLog() && s.pres.LoreEnabled }},
	{key: "features_line_referendum", command: "referendum", on: func(s featuresState) bool { return s.ai() && s.pres.ReferendumEnabled }},
	{key: "features_line_inspect", command: "inspect", on: func(s featuresState) bool { return s.ai() && s.pres.InspectEnabled }},
	{key: "features_line_translate", on: func(s featuresState) bool { return s.withLog() && s.pres.ReactTranslate }},
	{key: "features_line_banter", on: func(s featuresState) bool { return s.ai() && s.pres.MediaBanter }},
	{key: "features_line_rituals", on: func(s featuresState) bool { return s.ai() && (s.pres.RitualMorning || s.pres.RitualNight) }},
	{key: "features_line_digest", on: func(s featuresState) bool { return s.withLog() && s.pres.WeeklyDigest }},
	{key: "features_line_holidays", on: func(s featuresState) bool {
		return s.ai() && s.pres.HolidaysEnabled && s.pres.HolidayCountry != ""
	}},
	{key: "features_line_reactions", on: func(s featuresState) bool { return s.staticReactions > 0 }},
	{key: "features_line_consensus", on: func(s featuresState) bool { return s.pres.ConsensusEnabled }},
	{key: "features_line_cat", on: func(s featuresState) bool { return s.pres.CatStickerEnabled }},
	// The archive lines are keyed on the switch and a linked target; the target's IDs are never rendered.
	{key: "features_line_archive", on: func(s featuresState) bool { return s.pres.ArchiveEnabled && s.pres.ArchiveChatID != 0 }},
	{key: "features_line_highlight", on: func(s featuresState) bool {
		return s.pres.ReactHighlight && s.pres.ArchiveEnabled && s.pres.ArchiveChatID != 0
	}},
	{key: "features_line_remind", on: func(s featuresState) bool { return s.pres.ReactRemind }},
	{key: "features_line_birthdays", command: "birthday", on: func(s featuresState) bool { return s.pres.BirthdaysEnabled }},
	{key: "features_line_milestones", on: func(s featuresState) bool { return s.pres.MilestonesEnabled }},
	{key: "features_line_welcomeback", on: func(s featuresState) bool { return s.pres.WelcomeBackEnabled }},
	{key: "features_line_welcome", on: func(s featuresState) bool { return s.welcome }},
	{key: "features_line_goodbye", on: func(s featuresState) bool { return s.goodbye }},
}

// featuresLine is one line of the card: a locale key and its parameters.
type featuresLine struct {
	key    string
	params i18n.TranslationParams
}

// featuresLines is the pure judgement: the lines that are on, in catalog order, minus the ones tied to a command
// the group disabled.
func featuresLines(state featuresState) []featuresLine {
	var lines []featuresLine
	for _, entry := range featuresCatalog {
		if entry.command != "" && state.disabled[entry.command] {
			continue
		}
		if !entry.on(state) {
			continue
		}
		line := featuresLine{key: entry.key}
		if entry.key == "features_line_reactions" {
			line.params = i18n.TranslationParams{"n": state.staticReactions}
		}
		lines = append(lines, line)
	}
	return lines
}

// featuresCardText is the card: the title, a blank line, one bullet per line, a blank line and the hint. A line
// with no translation is dropped.
func featuresCardText(tr *i18n.Translator, lines []featuresLine) string {
	title, err := tr.GetString("features_title")
	if err != nil || strings.TrimSpace(title) == "" {
		return ""
	}
	var body []string
	for _, line := range lines {
		var text string
		if line.params != nil {
			text, err = tr.GetString(line.key, line.params)
		} else {
			text, err = tr.GetString(line.key)
		}
		if err != nil || strings.TrimSpace(text) == "" {
			continue
		}
		body = append(body, featuresBullet+strings.TrimSpace(text))
	}
	out := strings.TrimSpace(title) + "\n\n" + strings.Join(body, "\n")
	if hint, err := tr.GetString("features_hint"); err == nil && strings.TrimSpace(hint) != "" {
		out += "\n\n" + strings.TrimSpace(hint)
	}
	return out
}

// featuresReply answers the command with one locale line or the finished card, in HTML with link previews off,
// inside the handler. A missing translation sends nothing.
func featuresReply(c *helpers.CommandContext, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	opts := &gotgbot.SendMessageOpts{
		ParseMode:          "HTML",
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	}
	if _, err := c.Msg.Reply(c.Bot, text, opts); err != nil {
		log.WithField("chat_id", c.Chat.Id).Debugf("[Presence] the /features answer could not be sent: %s", chatSendErrClass(err))
	}
}

// featuresKey is one locale line of the command's translator.
func featuresKey(c *helpers.CommandContext, key string) string {
	text, err := c.Tr.GetString(key)
	if err != nil {
		return ""
	}
	return text
}

// featuresErrClass names a read failure without its text.
func featuresErrClass(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	return "read error"
}

// featuresCommand answers /features. In a private chat it points to a group; in any other chat type, and while the
// group's cooldown runs, it says nothing; a Staff Group gets the neutral "nothing is on here" with nothing read;
// otherwise the card is built from the cached state of the group under featuresReadTimeout.
func (moduleStruct) featuresCommand(c *helpers.CommandContext) error {
	chat := c.Chat
	if chat.Type == "private" {
		featuresReply(c, featuresKey(c, "features_private"))
		return ext.EndGroups
	}
	if chat.Type != "group" && chat.Type != "supergroup" {
		return ext.EndGroups
	}
	if !featuresClaimCooldown(context.Background(), chat.Id) {
		return ext.EndGroups
	}
	if presenceIsStaffGroup(chat.Id) {
		featuresReply(c, featuresKey(c, "features_none"))
		return ext.EndGroups
	}
	ctx, cancel := context.WithTimeout(context.Background(), featuresReadTimeout)
	defer cancel()
	state, err := featuresReadState(ctx, chat.Id)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chat.Id}).Debugf("[Presence] /features could not read the group's state: %s", featuresErrClass(err))
		featuresReply(c, featuresKey(c, "features_unavailable"))
		return ext.EndGroups
	}
	lines := featuresLines(state)
	if len(lines) == 0 {
		featuresReply(c, featuresKey(c, "features_none"))
		return ext.EndGroups
	}
	featuresReply(c, featuresCardText(c.Tr, lines))
	return ext.EndGroups
}
