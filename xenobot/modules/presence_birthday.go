package modules

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// /birthday (Phase 47, MIL-01, P47-02, P47-10) is how a member keeps their own birthday in one group: only the
// month and the day, the year of a typed date is discarded before storage. Setting needs the admins' Birthdays
// switch and is refused in a Staff Group; viewing and removing always work, so a member can delete what the bot
// keeps about them even after the switch went off. The reply echoes the parsed date rendered from locale keys and
// never the typed text, and the one button (bdy|v1, fields a and u) deletes only the presser's own row of the
// group the button sits in. The command starts no goroutine and adds no drain or handler group.

const (
	// birthdayCallbackNamespace is the callback namespace of the remove button.
	birthdayCallbackNamespace = "bdy"
	// birthdayActRemove is the button's only action.
	birthdayActRemove = "r"
	// birthdayUserIDMaxLen is the longest user ID in digits (a positive 63-bit number).
	birthdayUserIDMaxLen = 19
)

var (
	// birthdayCommandTimeout bounds the reads and the write of one /birthday. A variable only so a test can change it.
	birthdayCommandTimeout = 3 * time.Second
	// birthdayCallbackTimeout bounds one press of the remove button.
	birthdayCallbackTimeout = 5 * time.Second

	// Test seams over the repository and the switch read.
	birthdaySet    = birthdays.Set
	birthdayGet    = birthdays.Get
	birthdayDelete = birthdays.Delete
	birthdaySwitch = presence.GetFresh
	birthdayClaim  = birthdays.ClaimYear
)

// birthdayButton is the one-button keyboard of a reply: Remove, which only the member can use. It is false when
// the callback data does not fit.
func birthdayButton(tr *i18n.Translator, userID int64) (gotgbot.InlineKeyboardMarkup, bool) {
	data := encodeCallbackData(birthdayCallbackNamespace, map[string]string{
		"a": birthdayActRemove,
		"u": strconv.FormatInt(userID, 10),
	})
	if data == "" {
		return gotgbot.InlineKeyboardMarkup{}, false
	}
	label, err := tr.GetString("birthday_btn_remove")
	if err != nil || strings.TrimSpace(label) == "" {
		return gotgbot.InlineKeyboardMarkup{}, false
	}
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
		{Text: strings.TrimSpace(label), CallbackData: data},
	}}}, true
}

// birthdayDecode reads the callback data of the remove button: namespace bdy, exactly the fields a and u, a = r
// and u a positive whole number of at most 19 digits. It makes no I/O.
func birthdayDecode(data string) (int64, bool) {
	decoded, ok := decodeCallbackData(data, birthdayCallbackNamespace)
	if !ok || len(decoded.Fields) != 2 || decoded.Fields["a"] != birthdayActRemove {
		return 0, false
	}
	raw, present := decoded.Fields["u"]
	if !present || raw == "" || len(raw) > birthdayUserIDMaxLen {
		return 0, false
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// birthdayLocalMonthNames is the group's month names: each birthday_month_<n> split on |, trimmed, lower-cased,
// empty parts dropped.
func birthdayLocalMonthNames(tr *i18n.Translator) [12][]string {
	var names [12][]string
	for i := range names {
		raw, err := tr.GetString("birthday_month_" + strconv.Itoa(i+1))
		if err != nil {
			continue
		}
		for _, part := range strings.Split(raw, "|") {
			if name := strings.ToLower(strings.TrimSpace(part)); name != "" {
				names[i] = append(names[i], name)
			}
		}
	}
	return names
}

// birthdayMonthDisplay is the month's name as it is written in the date line: the first spelling, as written.
func birthdayMonthDisplay(tr *i18n.Translator, month int) string {
	if month < 1 || month > 12 {
		return ""
	}
	raw, err := tr.GetString("birthday_month_" + strconv.Itoa(month))
	if err != nil {
		return ""
	}
	first, _, _ := strings.Cut(raw, "|")
	return strings.TrimSpace(first)
}

// birthdayDateText is the date as a member reads it ("14 March"), built only from the parsed month and day.
func birthdayDateText(tr *i18n.Translator, d birthdayDate) string {
	text, err := tr.GetString("birthday_date", i18n.TranslationParams{
		"day":   strconv.Itoa(d.day),
		"month": birthdayMonthDisplay(tr, d.month),
	})
	if err != nil {
		return ""
	}
	return strings.TrimSpace(text)
}

// birthdayRemoveWord reports whether the argument asks to delete the birthday: off, clear or remove in any case.
func birthdayRemoveWord(arg string) bool {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "off", "clear", "remove":
		return true
	}
	return false
}

// birthdayErrClass names a failure without its text.
func birthdayErrClass(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	return "database error"
}

// birthdayReply answers the command with one HTML text inside the handler, with the remove button when given.
func birthdayReply(c *helpers.CommandContext, text string, markup *gotgbot.InlineKeyboardMarkup) {
	if strings.TrimSpace(text) == "" {
		return
	}
	opts := &gotgbot.SendMessageOpts{
		ParseMode:          "HTML",
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	}
	if markup != nil {
		opts.ReplyMarkup = *markup
	}
	if _, err := c.Msg.Reply(c.Bot, text, opts); err != nil {
		log.WithField("chat_id", c.Chat.Id).Debugf("[Presence] the /birthday answer could not be sent: %s", chatSendErrClass(err))
	}
}

// birthdayKey is one locale line of the command's translator.
func birthdayKey(c *helpers.CommandContext, key string) string {
	text, err := c.Tr.GetString(key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(text)
}

// birthdayView shows the member's own saved date, or says there is none. It works whatever the switch says.
func birthdayView(ctx context.Context, c *helpers.CommandContext, userID int64) {
	row, found, err := birthdayGet(ctx, c.Chat.Id, userID)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": c.Chat.Id, "user_id": userID}).Debugf("[Presence] /birthday could not read: %s", birthdayErrClass(err))
		birthdayReply(c, birthdayKey(c, "birthday_failed"), nil)
		return
	}
	if !found {
		birthdayReply(c, birthdayKey(c, "birthday_view_none")+"\n\n"+birthdayKey(c, "birthday_usage"), nil)
		return
	}
	date := birthdayDateText(c.Tr, birthdayDate{month: row.Month, day: row.Day})
	text, err := c.Tr.GetString("birthday_view", i18n.TranslationParams{"date": date})
	if err != nil {
		return
	}
	markup, ok := birthdayButton(c.Tr, userID)
	if !ok {
		birthdayReply(c, text, nil)
		return
	}
	birthdayReply(c, text, &markup)
}

// birthdayRemove deletes the member's own row. It works whatever the switch says.
func birthdayRemove(ctx context.Context, c *helpers.CommandContext, userID int64) {
	removed, err := birthdayDelete(ctx, c.Chat.Id, userID)
	switch {
	case err != nil:
		log.WithFields(log.Fields{"chat_id": c.Chat.Id, "user_id": userID}).Debugf("[Presence] /birthday could not delete: %s", birthdayErrClass(err))
		birthdayReply(c, birthdayKey(c, "birthday_failed"), nil)
	case removed:
		birthdayReply(c, birthdayKey(c, "birthday_removed"), nil)
	default:
		birthdayReply(c, birthdayKey(c, "birthday_none"), nil)
	}
}

// birthdaySetDate stores a typed date: refused in a Staff Group and while the switch, read fresh, is off or
// unreadable; an ambiguous or impossible date stores nothing.
func birthdaySetDate(ctx context.Context, c *helpers.CommandContext, userID int64, arg string) {
	if presenceIsStaffGroup(c.Chat.Id) {
		birthdayReply(c, birthdayKey(c, "birthday_unavailable"), nil)
		return
	}
	settings, err := birthdaySwitch(ctx, c.Chat.Id)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": c.Chat.Id}).Debugf("[Presence] /birthday could not read the switch: %s", birthdayErrClass(err))
		birthdayReply(c, birthdayKey(c, "birthday_failed"), nil)
		return
	}
	if !settings.BirthdaysEnabled {
		birthdayReply(c, birthdayKey(c, "birthday_off"), nil)
		return
	}
	date, outcome := birthdayParse(arg, birthdayLocalMonthNames(c.Tr))
	switch outcome {
	case birthdayAmbiguous:
		birthdayReply(c, birthdayKey(c, "birthday_ambiguous")+"\n\n"+birthdayKey(c, "birthday_usage"), nil)
		return
	case birthdayParsed:
	default:
		birthdayReply(c, birthdayKey(c, "birthday_invalid")+"\n\n"+birthdayKey(c, "birthday_usage"), nil)
		return
	}
	if err := birthdaySet(ctx, c.Chat.Id, userID, date.month, date.day); err != nil {
		log.WithFields(log.Fields{"chat_id": c.Chat.Id, "user_id": userID}).Debugf("[Presence] /birthday could not store: %s", birthdayErrClass(err))
		birthdayReply(c, birthdayKey(c, "birthday_failed"), nil)
		return
	}
	key := "birthday_set_done"
	if birthdayClaimToday(ctx, c.Chat.Id, userID, date, settings.BirthdayHour) {
		key = "birthday_set_today"
	}
	text, err := c.Tr.GetString(key, i18n.TranslationParams{"date": birthdayDateText(c.Tr, date)})
	if err != nil {
		return
	}
	if date.month == 2 && date.day == 29 {
		text += "\n" + birthdayKey(c, "birthday_set_feb29")
	}
	if markup, ok := birthdayButton(c.Tr, userID); ok {
		birthdayReply(c, text, &markup)
		return
	}
	birthdayReply(c, text, nil)
}

// birthdayClaimToday takes the member's greeting of this year for the answer to a date saved on its own day, once
// the greeting's moment has come: the daily greeting may be over by then, so the answer congratulates at once. It
// reports false before that moment, on another day and when this year's greeting is already taken.
func birthdayClaimToday(ctx context.Context, chatID, userID int64, date birthdayDate, hour int) bool {
	if !presence.ValidBirthdayHour(hour) {
		hour = presence.DefaultBirthdayHour
	}
	local := showsUpNow().In(chatClock(ctx, chatID))
	month, day, feb29 := showsUpBirthdayCelebrationDay(local)
	today := date.month == month && date.day == day || feb29 && date.month == 2 && date.day == 29
	slot := time.Date(local.Year(), local.Month(), local.Day(), hour, showsUpRitualOffset(chatID), 0, 0, local.Location())
	if !today || local.Before(slot) {
		return false
	}
	claimed, err := birthdayClaim(ctx, chatID, userID, local.Year())
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Debugf("[Presence] /birthday could not claim the year: %s", birthdayErrClass(err))
		return false
	}
	return claimed
}

// birthdayCommand answers /birthday. A private chat is told to use a group; a sender that is not a real member
// (an anonymous admin, a channel, a bot) gets nothing; no argument views, off, clear or remove deletes, any other
// argument sets.
func (moduleStruct) birthdayCommand(c *helpers.CommandContext) error {
	chat := c.Chat
	if chat.Type == "private" {
		birthdayReply(c, birthdayKey(c, "birthday_private"), nil)
		return ext.EndGroups
	}
	if chat.Type != "group" && chat.Type != "supergroup" {
		return ext.EndGroups
	}
	userID, ok := raidFloodSenderCounts(c.Bot, c.Ctx)
	if !ok || c.User.IsBot {
		return ext.EndGroups
	}
	arg := strings.TrimSpace(chatCommandArgument(chatMessageText(c.Msg)))
	ctx, cancel := context.WithTimeout(context.Background(), birthdayCommandTimeout)
	defer cancel()
	switch {
	case arg == "":
		birthdayView(ctx, c, userID)
	case birthdayRemoveWord(arg):
		birthdayRemove(ctx, c, userID)
	default:
		birthdaySetDate(ctx, c, userID, arg)
	}
	return ext.EndGroups
}

// birthdayCallback handles the Remove button. Each press is checked in this order: the message exists in a group
// or supergroup, the data decodes with exactly its fields, the presser is the member the button names, and then
// the presser's own row of the message's chat is deleted. The query is answered exactly once.
func (moduleStruct) birthdayCallback(b *gotgbot.Bot, ctx *ext.Context) error {
	defer error_handling.RecoverFromPanic("birthday", "birthdayCallback")
	query := ctx.CallbackQuery
	if query == nil {
		return ext.EndGroups
	}
	callCtx, cancel := context.WithTimeout(context.Background(), birthdayCallbackTimeout)
	defer cancel()
	tr := ctxTr(ctx)
	answered := false
	answer := func(text string, alert bool) {
		if answered {
			return
		}
		answered = true
		if _, err := b.AnswerCallbackQueryWithContext(callCtx, query.Id, &gotgbot.AnswerCallbackQueryOpts{Text: text, ShowAlert: alert}); err != nil {
			log.WithField("user_id", query.From.Id).Debugf("[Presence] /birthday could not answer a button: %s", chatSendErrClass(err))
		}
	}
	defer func() { answer("", false) }()
	invalid := func() {
		text, _ := tr.GetString("common_callback_invalid_request")
		answer(text, true)
	}

	if query.Message == nil {
		invalid()
		return ext.EndGroups
	}
	chat := query.Message.GetChat()
	if chat.Type != "group" && chat.Type != "supergroup" {
		invalid()
		return ext.EndGroups
	}
	owner, ok := birthdayDecode(query.Data)
	if !ok {
		invalid()
		return ext.EndGroups
	}
	if query.From.Id != owner {
		text, _ := tr.GetString("birthday_not_yours")
		answer(text, true)
		return ext.EndGroups
	}
	removed, err := birthdayDelete(callCtx, chat.Id, query.From.Id)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chat.Id, "user_id": query.From.Id}).Debugf("[Presence] /birthday button could not delete: %s", birthdayErrClass(err))
		text, _ := tr.GetString("birthday_failed")
		answer(text, true)
		return ext.EndGroups
	}
	key := "birthday_none"
	if removed {
		key = "birthday_removed"
	}
	answer("", false)
	text, err := tr.GetString(key)
	if err != nil || strings.TrimSpace(text) == "" {
		return ext.EndGroups
	}
	_, _, editErr := b.EditMessageTextWithContext(callCtx, &gotgbot.EditMessageTextOpts{
		ChatId:             chat.Id,
		MessageId:          query.Message.GetMessageId(),
		Text:               strings.TrimSpace(text),
		ParseMode:          "HTML",
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	})
	if editErr != nil && !strings.Contains(strings.ToLower(editErr.Error()), "not modified") {
		log.WithField("chat_id", chat.Id).Debugf("[Presence] /birthday could not edit its message: %s", chatSendErrClass(editErr))
	}
	return ext.EndGroups
}
