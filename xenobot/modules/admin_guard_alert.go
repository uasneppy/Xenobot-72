package modules

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/adminguard"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// The alert of the admin guard and its buttons (guard|v1: a, c and u). a is f (It's fine: end the
// pause), r (remove the paused admin) or l (remove an admin who was not paused, a lockdown being
// on). An alert about the anonymous admin account has no button. u is the admin's ID, or guardRef for an anonymous admin outside the owner's private chat.

const (
	guardCallbackNamespace = "guard"
	guardListed            = 10
	guardActFine           = "f"
	guardActRemove         = "r"
	guardActRemoveUnpaused = "l"
)

// guardAlert is one alert about an admin of chat.
type guardAlert struct {
	chat *gotgbot.Chat
	// adminID is lockdownGroupAnonymousBot for the anonymous admin account, which is never paused.
	adminID int64
	// member is the admin's live record; zero for the anonymous admin account.
	member   gotgbot.MergedChatMember
	count    int
	removed  []int64
	lockdown bool
}

// guardRef names an anonymous admin in a button that others than the owner can read: a keyed hash of
// the chat and the account, which only this bot can turn back, by trying the chat's pauses.
func guardRef(b *gotgbot.Bot, chatID, userID int64) string {
	mac := hmac.New(sha256.New, []byte(b.Token))
	_, _ = fmt.Fprintf(mac, "guard:%d:%d", chatID, userID)
	return "x" + hex.EncodeToString(mac.Sum(nil)[:8])
}

// targets are the places the alert goes to, best first: the owner in private, the log channel, the
// group.
func (a guardAlert) targets() []botAlarmTarget {
	targets := botAlarmTargets(a.chat)
	slices.SortStableFunc(targets, func(x, y botAlarmTarget) int {
		rank := func(t botAlarmTarget) int {
			if t.Name == "owner" {
				return 0
			}
			return 1
		}
		return rank(x) - rank(y)
	})
	return targets
}

// send tells the first target that takes it. The pause stays whether or not anybody was told.
func (a guardAlert) send(b *gotgbot.Bot) {
	anonymous := a.adminID == lockdownGroupAnonymousBot || a.member.IsAnonymous
	people := a.people()
	admin := a.member.User
	if admin.Id == 0 {
		admin = gotgbot.User{Id: a.adminID}
	}
	for _, to := range a.targets() {
		owner := to.Name == "owner"
		// The recorded owner is a hint; only the live creator is told in private.
		if owner && !guardIsCreator(b, a.chat.Id, to.ChatID) {
			continue
		}
		shown := logActor{User: &admin, Anonymous: a.adminID == lockdownGroupAnonymousBot}
		if !owner && !shown.Anonymous {
			shown = logShownActor(b, a.chat.Id, shown)
			shown.Anonymous = shown.Anonymous || anonymous
		}
		view := logView{Tr: to.Tr, Loc: chatClockOf(a.chat.Id)}
		text := to.Header + a.text(to.Tr, shown.html(view), people(to.Tr))
		if to.LogChat != nil {
			text = botAlarmLogPost(view, a.text(to.Tr, shown.html(view), people(to.Tr))).html(view, to.LogChat, logNow())
		}
		if botAlarmSendTo(b, a.chat.Id, to, "guard_alert", text, a.keyboard(b, to.Tr, owner, shown.Anonymous)) {
			return
		}
	}
	log.Warnf("[AdminGuard] nobody of chat %d could be told", a.chat.Id)
}

// guardIsCreator reports that a live read says userID is the group's creator.
func guardIsCreator(b *gotgbot.Bot, chatID, userID int64) bool {
	member, err := lockdownLiveMember(b, chatID, userID)
	if err != nil {
		log.Warnf("[AdminGuard] the owner of chat %d could not be checked: %s", chatID, escalationErrClass(err))
	}
	return err == nil && member.Status == gotgbot.ChatMemberStatusCreator
}

func (a guardAlert) text(tr *i18n.Translator, admin, people string) string {
	key := "guard_alert"
	switch {
	case a.adminID == lockdownGroupAnonymousBot:
		key = "guard_alert_anonymous"
	case a.lockdown:
		key = "guard_alert_lockdown"
	}
	text := settingsText(tr, key, i18n.TranslationParams{
		"admin": admin, "count": strconv.Itoa(a.count), "minutes": strconv.Itoa(int(guardWindow.Minutes())),
	})
	if people != "" {
		text += "\n\n" + people
	}
	if a.adminID != lockdownGroupAnonymousBot && !a.member.CanBeEdited {
		text += "\n\n" + settingsText(tr, "guard_alert_by_hand")
	}
	return text
}

// people lists up to guardListed of the removed people, then how many more there are.
func (a guardAlert) people() func(*i18n.Translator) string {
	listed := a.removed[:min(len(a.removed), guardListed)]
	known, err := user.FindUsersByIDs(listed)
	if err != nil {
		log.Warnf("[AdminGuard] the removed people of chat %d could not be named: %s", a.chat.Id, escalationErrClass(err))
	}
	lines := make([]string, 0, len(listed))
	for _, id := range listed {
		name := plainName(known[id].Name)
		if name == "" {
			name = strconv.FormatInt(id, 10)
		}
		lines = append(lines, "• "+logUser(&gotgbot.User{Id: id, FirstName: name}))
	}
	list := strings.Join(lines, "\n")
	return func(tr *i18n.Translator) string {
		if more := len(a.removed) - len(listed); more > 0 {
			return list + "\n" + settingsText(tr, "guard_alert_more", i18n.TranslationParams{"n": strconv.Itoa(more)})
		}
		return list
	}
}

// keyboard is It's fine, for a pause, and Remove admin when the bot may take their rights. It is nil
// when there is neither, as for the anonymous admin account. An anonymous admin is never named by a
// button that others can read.
func (a guardAlert) keyboard(b *gotgbot.Bot, tr *i18n.Translator, owner, anonymous bool) gotgbot.ReplyMarkup {
	if a.adminID == lockdownGroupAnonymousBot {
		return nil
	}
	ref := strconv.FormatInt(a.adminID, 10)
	if !owner && anonymous {
		if a.lockdown {
			return nil // there is no pause a reference could name
		}
		ref = guardRef(b, a.chat.Id, a.adminID)
	}
	remove := guardActRemove
	if a.lockdown {
		remove = guardActRemoveUnpaused
	}
	var rows [][]gotgbot.InlineKeyboardButton
	if !a.lockdown {
		rows = append(rows, []gotgbot.InlineKeyboardButton{guardButton(tr, "guard_btn_fine", guardActFine, a.chat.Id, ref)})
	}
	if a.member.CanBeEdited {
		rows = append(rows, []gotgbot.InlineKeyboardButton{guardButton(tr, "guard_btn_remove", remove, a.chat.Id, ref)})
	}
	if len(rows) == 0 {
		return nil
	}
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func guardButton(tr *i18n.Translator, key, action string, chatID int64, ref string) gotgbot.InlineKeyboardButton {
	return gotgbot.InlineKeyboardButton{
		Text: settingsText(tr, key),
		CallbackData: encodeCallbackData(guardCallbackNamespace,
			map[string]string{"a": action, "c": strconv.FormatInt(chatID, 10), "u": ref}),
	}
}

// guardDecode reads a button's data: exactly a, c and u, as guardButton writes them.
func guardDecode(data string) (action string, chatID int64, ref string, ok bool) {
	decoded, ok := decodeCallbackData(data, guardCallbackNamespace)
	if !ok || len(decoded.Fields) != 3 {
		return "", 0, "", false
	}
	action, ref = decoded.Fields["a"], decoded.Fields["u"]
	chatID, err := strconv.ParseInt(decoded.Fields["c"], 10, 64)
	if err != nil || chatID >= 0 || strconv.FormatInt(chatID, 10) != decoded.Fields["c"] {
		return "", 0, "", false
	}
	if action != guardActFine && action != guardActRemove && action != guardActRemoveUnpaused {
		return "", 0, "", false
	}
	if digits, hidden := strings.CutPrefix(ref, "x"); hidden {
		if raw, err := hex.DecodeString(digits); err != nil || len(raw) != 8 {
			return "", 0, "", false
		}
	} else if id, err := strconv.ParseInt(ref, 10, 64); err != nil || id <= 0 || strconv.FormatInt(id, 10) != ref {
		return "", 0, "", false
	}
	return action, chatID, ref, true
}

// guardPaused finds the admin a button names among the chat's pauses. paused says they are paused;
// userID is 0 when a hidden reference names nobody paused.
func guardPaused(ctx context.Context, b *gotgbot.Bot, chatID int64, ref string) (userID int64, paused bool, err error) {
	if !strings.HasPrefix(ref, "x") {
		userID, _ = strconv.ParseInt(ref, 10, 64)
	}
	pauses, err := adminguard.ListPauses(ctx, chatID)
	if err != nil {
		return userID, false, err
	}
	for _, p := range pauses {
		if p.UserID == userID || hmac.Equal([]byte(guardRef(b, chatID, p.UserID)), []byte(ref)) {
			return p.UserID, true, nil
		}
	}
	return userID, false, nil
}

// guardPress is one press on an alert's button.
type guardPress struct {
	b     *gotgbot.Bot
	ctx   context.Context
	query *gotgbot.CallbackQuery
	tr    *i18n.Translator
}

// guardCallback serves the alert's buttons. Only the group's live creator decides; the query is
// answered once on every path.
func guardCallback(b *gotgbot.Bot, ctx *ext.Context) error {
	query, ok := callbackQueryFromContext(ctx)
	if !ok {
		return ext.EndGroups
	}
	answer := &gotgbot.AnswerCallbackQueryOpts{}
	defer func() {
		if _, err := query.Answer(b, answer); err != nil {
			log.WithField("user_id", query.From.Id).Debugf("[AdminGuard] a button was not answered: %s", forwardBlockErrClass(err))
		}
	}()
	defer error_handling.RecoverFromPanic("guardCallback", "AdminGuard")

	callCtx, cancel := context.WithTimeout(cache.Context, raidPostTimeout)
	defer cancel()
	p := guardPress{b: b, ctx: callCtx, query: query, tr: ctxTr(ctx)}
	if query.Message != nil && query.Message.GetChat().Type == gotgbot.ChatTypePrivate {
		p.tr = i18n.MustNewTranslator(lang.GetUserLanguage(callCtx, query.From.Id))
	}
	answer.Text, answer.ShowAlert = p.apply()
	return ext.EndGroups
}

// apply judges the presser and does what the button asks. alert says the answer is a refusal or a
// failure, which changed nothing on the message.
func (p *guardPress) apply() (answer string, alert bool) {
	refuse := func(key string) (string, bool) { return settingsText(p.tr, key), true }
	action, chatID, ref, ok := guardDecode(p.query.Data)
	if !ok || p.query.Message == nil {
		return refuse("common_callback_invalid_request")
	}
	member, err := lockdownLiveMemberContext(p.ctx, p.b, chatID, p.query.From.Id)
	if err != nil {
		return refuse("common_member_check_failed")
	}
	if member.Status != gotgbot.ChatMemberStatusCreator {
		return refuse("guard_not_owner")
	}
	userID, paused, err := guardPaused(p.ctx, p.b, chatID, ref)
	if err != nil {
		log.Warnf("[AdminGuard] the pauses of chat %d could not be read: %s", chatID, escalationErrClass(err))
		return refuse("guard_failed")
	}
	switch {
	case !paused && action != guardActRemoveUnpaused:
		return p.done("guard_done_ended", nil), false
	case action == guardActFine:
		ended, err := guardEndPause(chatID, userID)
		if err != nil {
			return refuse("guard_failed")
		}
		if !ended {
			return p.done("guard_done_ended", nil), false
		}
		return p.done("guard_done_fine", nil), false
	}
	return p.remove(chatID, userID, ref, paused)
}

// remove takes the admin's rights. A refusal keeps the pause and asks the owner to do it by hand.
func (p *guardPress) remove(chatID, userID int64, ref string, paused bool) (answer string, alert bool) {
	if userID <= 0 {
		return p.done("guard_done_ended", nil), false
	}
	// Every right false demotes; can_restrict_members has to be sent, since it defaults to true.
	_, err := p.b.PromoteChatMemberWithContext(p.ctx, chatID, userID,
		&gotgbot.PromoteChatMemberOpts{CanRestrictMembers: helpers.Ptr(false)})
	if err != nil {
		log.Warnf("[AdminGuard] an admin of chat %d was not removed: %s", chatID, forwardBlockErrClass(err))
		if !isTelegramClientError(err) {
			return settingsText(p.tr, "guard_failed"), true
		}
		var rows [][]gotgbot.InlineKeyboardButton
		if paused {
			rows = [][]gotgbot.InlineKeyboardButton{{guardButton(p.tr, "guard_btn_fine", guardActFine, chatID, ref)}}
		}
		return p.done("guard_done_refused", rows), false
	}
	cache.InvalidateAdminCache(chatID)
	_, _ = guardEndPause(chatID, userID) // the bot's own update of the demotion ends it too
	return p.done("guard_done_removed", nil), false
}

// done writes the outcome over the alert, with rows as its buttons, and returns it for the answer.
func (p *guardPress) done(key string, rows [][]gotgbot.InlineKeyboardButton) string {
	text := settingsText(p.tr, key)
	_, _, err := p.b.EditMessageTextWithContext(p.ctx, &gotgbot.EditMessageTextOpts{
		ChatId: p.query.Message.GetChat().Id, MessageId: p.query.Message.GetMessageId(), Text: text,
		ParseMode: formatting.HTML, ReplyMarkup: gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows},
	})
	if err != nil {
		log.Warnf("[AdminGuard] an alert was not rewritten: %s", forwardBlockErrClass(err))
	}
	return text
}
