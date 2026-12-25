package modules

import (
	"cmp"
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
	// whyChatShare is how many punishments of one group come before the older ones of any group, in the
	// rows and in the message, so that a group with many cannot hide another's.
	whyChatShare = 5
)

var whyActions = []string{modrecords.ActionWarn, modrecords.ActionMute, modrecords.ActionKick, modrecords.ActionBan}

// whyDeleteSources are the rules whose deletion alone a member is told about: no punishment came with it, so
// the record is the only word of why the message went. history_help_msg names them; a new one belongs there too.
var whyDeleteSources = append([]string{
	modrecords.SourceNewcomer, modrecords.SourceRepeat, modrecords.SourceReaction, modrecords.SourceBlacklist, modrecords.SourceFwdBlock,
}, whySpamSources...)

// whySpamSources are the deletions of the AI spam filter and of texts an admin had marked as spam. The
// member is told neither the text nor what kind of spam it was taken for, only whom to ask.
var whySpamSources = []string{modrecords.SourceAISpam, modrecords.SourceSpamMark}

// whyAnswer is everything one /why shows.
type whyAnswer struct {
	rows    []modrecords.Record // newest first
	more    bool                // older rows of the window were left out of rows
	titles  map[int64]string    // stored group titles
	clocks  map[int64]*time.Location
	appeals map[int64]string
	now     time.Time
}

// whyRead collects the member's own rows of the window, without the ones an admin called wrong.
func whyRead(ctx context.Context, userID int64) (whyAnswer, error) {
	a := whyAnswer{
		titles: map[int64]string{}, clocks: map[int64]*time.Location{}, appeals: map[int64]string{}, now: time.Now(),
	}
	rows, err := modrecords.ListForMember(ctx, userID, a.now.Add(-whyWindow), whyActions, whyChatShare, whyMaxRows+1)
	if err != nil {
		return a, err
	}
	a.rows, a.more = rows[:min(len(rows), whyMaxRows)], len(rows) > whyMaxRows
	// Deletions only fill what the punishments leave; one more is read to tell that some were left out.
	room := whyMaxRows - len(a.rows)
	deletions, err := modrecords.ListForMemberDeletions(ctx, userID, a.now.Add(-whyWindow), whyDeleteSources, room+1)
	if err != nil {
		return a, err
	}
	a.more = a.more || len(deletions) > room
	a.rows = append(a.rows, deletions[:min(len(deletions), room)]...)
	slices.SortStableFunc(a.rows, func(x, y modrecords.Record) int {
		return cmp.Or(y.CreatedAt.Compare(x.CreatedAt), cmp.Compare(y.ID, x.ID))
	})
	for _, r := range a.rows {
		if _, seen := a.clocks[r.ChatID]; !seen {
			a.titles[r.ChatID] = chats.GetChatSettings(r.ChatID).ChatName
			a.clocks[r.ChatID] = chatClock(ctx, r.ChatID)
			a.appeals[r.ChatID] = manualAppealURLFor(r.ChatID)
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
	lines := []string{"• " + recordDate(r.CreatedAt, loc) + " · " + recordActionWord(tr, modrecords.Kind(r.Action, r.Source))}
	// Only a rule or the AI filter has a word here, never a command or a Staff Group action.
	if key, ok := modLogRuleKeys[r.Source]; ok {
		lines = append(lines, settingsText(tr, "modlog_rule", i18n.TranslationParams{"rule": settingsText(tr, key)}))
	}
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
// historyMaxUnits: one line says so when older rows are left out, here or by whyRead.
func whyRender(tr *i18n.Translator, a whyAnswer) (string, gotgbot.InlineKeyboardMarkup) {
	markup := gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{}}
	if len(a.rows) == 0 {
		return settingsText(tr, "why_nothing"), markup
	}
	title := settingsText(tr, "why_title")
	more := settingsText(tr, "why_more")
	hint := settingsText(tr, "why_ai_hint")
	room := historyMaxUnits - visibleUnits(title) - visibleUnits("\n\n"+hint+"\n\n"+more)

	// Room goes to the punishments first, and to the newest of every group before the rest, so neither a newer
	// deletion nor another group's rows push one out of the message.
	place := make([]int, len(a.rows))
	ofChat := map[int64]int{}
	for i, r := range a.rows {
		switch {
		case r.Action == modrecords.ActionDelete:
			place[i] = 2
		case ofChat[r.ChatID] >= whyChatShare:
			place[i] = 1
		default:
			ofChat[r.ChatID]++
		}
	}
	texts := make([]string, len(a.rows))
	seen := map[int64]bool{}
	cut := a.more
	fit := func(turn int) {
		for i, r := range a.rows {
			if place[i] != turn {
				continue
			}
			text := a.entry(tr, r)
			cost := visibleUnits("\n" + text)
			if !seen[r.ChatID] {
				cost += visibleUnits("\n\n<b>" + html.EscapeString(a.title(tr, r.ChatID)) + "</b>")
			}
			if cost > room {
				cut = true
				return
			}
			room -= cost
			seen[r.ChatID], texts[i] = true, text
		}
	}
	for turn := range 3 {
		fit(turn)
	}

	var order []int64
	spam := false
	entries := map[int64][]string{}
	for i, r := range a.rows {
		if texts[i] == "" {
			continue
		}
		if _, listed := entries[r.ChatID]; !listed {
			order = append(order, r.ChatID)
		}
		entries[r.ChatID] = append(entries[r.ChatID], texts[i])
		spam = spam || slices.Contains(whySpamSources, r.Source)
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
	if spam {
		out += "\n\n" + hint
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
