package modules

import (
	"context"
	"html"
	"slices"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// /why (Phase 51) tells a member, in private only, what was done to them lately and why. It names
// no admin, no rule author, no Staff Group, no chat ID and no other person, and it leaves out the
// reason of a Staff Group action, which was typed for the staff alone.

const (
	whyDeepLink   = "why"
	whyWindow     = 30 * 24 * time.Hour
	whyMaxRows    = 20
	whyMaxButtons = 5
	// whyScanRows bounds the rows read to find whyMaxRows of the actions /why shows.
	whyScanRows = 1000
)

var whyActions = []string{modrecords.ActionWarn, modrecords.ActionMute, modrecords.ActionKick, modrecords.ActionBan}

var whyDesc = helpers.CommandDescriptor{
	Name:           "why",
	Disableable:    true,
	RequiredChecks: []helpers.CheckFunc{helpers.CheckDisabled("why")},
}

// whyAnswer is everything one /why shows.
type whyAnswer struct {
	rows    []modrecords.Record // newest first
	titles  map[int64]string    // stored group titles
	clocks  map[int64]*time.Location
	appeals map[int64]string
	now     time.Time
}

// whyRead collects the member's own rows of the window, without corrected ones.
func whyRead(ctx context.Context, userID int64) (whyAnswer, error) {
	a := whyAnswer{
		titles: map[int64]string{}, clocks: map[int64]*time.Location{}, appeals: map[int64]string{}, now: time.Now(),
	}
	rows, err := modrecords.ListForMember(ctx, userID, a.now.Add(-whyWindow), whyScanRows)
	if err != nil {
		return a, err
	}
	for _, r := range rows {
		if r.TargetIsChat || r.CorrectedAt != nil || !slices.Contains(whyActions, r.Action) {
			continue
		}
		a.rows = append(a.rows, r)
		if _, seen := a.clocks[r.ChatID]; !seen {
			a.titles[r.ChatID] = chats.GetChatSettings(r.ChatID).ChatName
			a.clocks[r.ChatID] = chatClock(ctx, r.ChatID)
			a.appeals[r.ChatID] = manualAppealURLFor(r.ChatID)
		}
		if len(a.rows) == whyMaxRows {
			break
		}
	}
	return a, nil
}

func (a whyAnswer) title(tr *i18n.Translator, chatID int64) string {
	if title := plainName(a.titles[chatID]); title != "" {
		return title
	}
	return settingsText(tr, "why_a_group")
}

func (a whyAnswer) entry(tr *i18n.Translator, r modrecords.Record) string {
	loc := a.clocks[r.ChatID]
	lines := []string{"• " + recordDate(r.CreatedAt, loc) + " · " + recordActionWord(tr, r.Action)}
	if reason := recordReason(r.Reason); reason != "" && r.Source != modrecords.SourceStaff {
		lines = append(lines, settingsText(tr, "modlog_reason", i18n.TranslationParams{"reason": reason}))
	}
	if r.UntilAt != nil {
		if r.UntilAt.After(a.now) {
			lines = append(lines, settingsText(tr, "modlog_until", i18n.TranslationParams{"until": recordDate(*r.UntilAt, loc)}))
		} else {
			lines = append(lines, settingsText(tr, "why_ended"))
		}
	}
	return strings.Join(lines, "\n")
}

// whyRender groups the rows by group, the group of the newest row first, and keeps to
// historyMaxUnits: the rows that do not fit are left out, with one line saying so.
func whyRender(tr *i18n.Translator, a whyAnswer) (string, gotgbot.InlineKeyboardMarkup) {
	markup := gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{}}
	if len(a.rows) == 0 {
		return settingsText(tr, "why_nothing"), markup
	}
	title := settingsText(tr, "why_title")
	more := settingsText(tr, "why_more")
	room := historyMaxUnits - utf16Units(title) - utf16Units("\n\n"+more)

	var order []int64
	entries := map[int64][]string{}
	cut := false
	for _, r := range a.rows {
		text := a.entry(tr, r)
		cost := utf16Units("\n" + text)
		if _, seen := entries[r.ChatID]; !seen {
			cost += utf16Units("\n\n<b>" + html.EscapeString(a.title(tr, r.ChatID)) + "</b>")
		}
		if cost > room {
			cut = true
			break
		}
		room -= cost
		if _, seen := entries[r.ChatID]; !seen {
			order = append(order, r.ChatID)
		}
		entries[r.ChatID] = append(entries[r.ChatID], text)
	}

	out := title
	for _, chatID := range order {
		name := a.title(tr, chatID)
		out += "\n\n<b>" + html.EscapeString(name) + "</b>\n" + strings.Join(entries[chatID], "\n")
		if url := a.appeals[chatID]; url != "" && len(markup.InlineKeyboard) < whyMaxButtons {
			markup.InlineKeyboard = append(markup.InlineKeyboard, []gotgbot.InlineKeyboardButton{{
				Text: settingsText(tr, "why_appeal", i18n.TranslationParams{"group": name}), Url: url,
			}})
		}
	}
	if cut {
		out += "\n\n" + more
	}
	return out, markup
}

// whySend sends the member their answer in their private chat.
func whySend(b *gotgbot.Bot, tr *i18n.Translator, userID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), historyHandlerTimeout)
	defer cancel()
	text, markup := settingsText(tr, "why_failed"), gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{}}
	if answer, err := whyRead(ctx, userID); err != nil {
		log.WithField("user_id", userID).Warnf("[History] /why could not be read: %s", escalationErrClass(err))
	} else {
		text, markup = whyRender(tr, answer)
	}
	if _, err := b.SendMessageWithContext(ctx, userID, text, &gotgbot.SendMessageOpts{
		ParseMode: formatting.HTML, ReplyMarkup: markup,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	}); err != nil {
		log.WithField("user_id", userID).Debugf("[History] /why could not be sent: %s", escalationErrClass(err))
	}
}

// why answers /why. In a group it shows nothing and points to the private chat.
func (moduleStruct) why(c *helpers.CommandContext) error {
	userID, ok := raidFloodSenderCounts(c.Bot, c.Ctx)
	if !ok || c.User.IsBot {
		return ext.EndGroups
	}
	switch c.Chat.Type {
	case "private":
		whySend(c.Bot, c.Tr, userID)
	case "group", "supergroup":
		historyReply(c, "why_private", &gotgbot.InlineKeyboardButton{
			Text: settingsText(c.Tr, "why_btn_open"), Url: "https://t.me/" + c.Bot.Username + "?start=" + whyDeepLink,
		})
	}
	return ext.EndGroups
}

// whyDeepLink answers /start why with the same text /why gives in private.
func (moduleStruct) whyDeepLink(b *gotgbot.Bot, ctx *ext.Context, user *gotgbot.User, _ string) error {
	if ctx == nil || ctx.EffectiveChat == nil || ctx.EffectiveChat.Type != "private" ||
		user == nil || user.Id != ctx.EffectiveChat.Id || user.IsBot {
		return ext.EndGroups
	}
	whySend(b, ctxTr(ctx), user.Id)
	return ext.EndGroups
}
