package modules

import (
	"context"
	"html"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
)

// staffLogReasonMaxRunes caps the reason in a log post. It is applied before the
// reason is HTML-escaped, so an entity is never cut in half. The stored reason is
// already capped at 200 runes; this is a second guard for rows read back later.
const staffLogReasonMaxRunes = 300

// staffLogLooks are the icon and tag of a staff action's log post; like every punishment tag it is
// not localized.
var staffLogLooks = map[staffActionKind][2]string{
	staffKindBan:    {"🚷", "BAN"},
	staffKindMute:   {"🔇", "MUTE"},
	staffKindKick:   {"👢", "KICK"},
	staffKindUnban:  {"🕊", "UNBAN"},
	staffKindUnmute: {"🔊", "UNMUTE"},
}

// staffLogReason is the reason segment of a log post: "no reason given" for an
// empty one, otherwise the reason cut to staffLogReasonMaxRunes runes (plus an
// ellipsis) and only then HTML-escaped, so no raw tag from it reaches Telegram.
func staffLogReason(tr *i18n.Translator, reason string) string {
	if strings.TrimSpace(reason) == "" {
		text, _ := tr.GetString("staff_act_no_reason")
		return text
	}
	if utf8.RuneCountInString(reason) > staffLogReasonMaxRunes {
		reason = string([]rune(reason)[:staffLogReasonMaxRunes]) + "…"
	}
	return html.EscapeString(reason)
}

// composeStaffActionLog is the log post of a staff action in one group: the issuer, the target, the
// duration and end date (ban and mute only) and the reason, marked as made through the Staff Group.
// Labels are translated; the user text (names, reason) is spliced in escaped and never goes through
// the translator. It never reads the card's Staff Group chat, so the Staff Group's ID cannot reach a
// linked group's log channel.
func composeStaffActionLog(v logView, card *staffActionCard, until int64, anonymous bool) logPost {
	look := staffLogLooks[card.Kind]
	post := staffLogPost(v, card, anonymous, look[0], look[1])
	if staffActionHasDuration(card.Kind) {
		post.Lines = append(post.Lines, logLine{"log_l_duration", html.EscapeString(staffDurationLabel(v.Tr, card))})
		post.Lines = append(post.Lines, staffLogUntil(v, until))
	}
	post.Lines = append(post.Lines, logLine{"log_l_reason", staffLogReason(v.Tr, card.Reason)})
	return post
}

// staffLogPost is what an action's post and an undo's share: who and whom, through the Staff Group.
func staffLogPost(v logView, card *staffActionCard, anonymous bool, icon, tag string) logPost {
	issuer := logActor{Anonymous: anonymous, User: &gotgbot.User{Id: card.Issuer, FirstName: card.IssuerName}}
	return logPost{
		Icon: icon, Tag: tag, Body: html.EscapeString(logWord(v.Tr, "log_w_staff", nil)),
		Lines: []logLine{
			{"log_l_who", issuer.html(v)},
			{"log_l_whom", logNamed(card.Target, card.TargetName, "")},
		},
		IDs: []int64{card.Target, issuer.id()}, Tags: []string{"STAFF"},
	}
}

// staffLogUntil is the end date line of a timed ban or mute, empty for a permanent one.
func staffLogUntil(v logView, until int64) logLine {
	if until <= 0 {
		return logLine{}
	}
	return logLine{"log_l_until", v.time(time.Unix(until, 0))}
}

// sendStaffLogPost posts one staff log message to the admin log channel of link's
// group: it looks up the destination, translates in the group's language and sends
// one paced message. It does nothing when the run was cancelled, the group has no log
// channel or its admin category is off, and nothing is ever sent into the group's own
// chat. build writes the post.
//
// Logging never changes the group's result (D-12): a failed or rate-limited post is
// logged at warn and nothing else happens.
func sendStaffLogPost(ctx context.Context, b *gotgbot.Bot, link models.StaffGroupLink, build func(v logView) logPost) {
	if ctx.Err() != nil {
		return
	}
	chat := &gotgbot.Chat{Id: link.GroupChatID, Title: link.GroupTitle, Type: "supergroup"}
	channelID, ok := logChannelOf(ctx, chat.Id, logchannels.CategoryAdmin)
	if !ok {
		return
	}
	at := logNow()
	view := logView{Tr: staffChatTranslator(chat.Id), Loc: chatClock(ctx, chat.Id)}
	text := build(view).html(view, chat, at)
	err := staffPaced(ctx, channelID, func(ctx context.Context) error {
		callCtx, cancel := context.WithTimeout(ctx, staffActionCallTimeout)
		defer cancel()
		_, err := b.SendMessageWithContext(callCtx, channelID, text, &gotgbot.SendMessageOpts{
			ParseMode:          formatting.HTML,
			LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		})
		return err
	})
	if err != nil {
		log.Warnf("[StaffActions] log post for group %d: %v", link.GroupChatID, err)
	}
}

// postStaffActionLog posts an applied staff action to the admin log channel of the
// group it was applied in, through sendStaffLogPost.
func postStaffActionLog(ctx context.Context, b *gotgbot.Bot, card *staffActionCard, until int64, res staffGroupResult) {
	sendStaffLogPost(ctx, b, res.Link, func(v logView) logPost {
		return composeStaffActionLog(v, card, until, res.IssuerAnonymous)
	})
}

// staffReverseKind is the action that reverses kind: ban and unban, mute and unmute.
// Kick has nothing to reverse and maps to itself.
func staffReverseKind(kind staffActionKind) staffActionKind {
	switch kind {
	case staffKindBan:
		return staffKindUnban
	case staffKindMute:
		return staffKindUnmute
	case staffKindUnban:
		return staffKindBan
	case staffKindUnmute:
		return staffKindMute
	}
	return kind
}

// staffActionNameToken stands in for the undone action's name while "undoes ..." is
// translated.
const staffActionNameToken = "<<staff-action-name>>" // #nosec G101 -- a placeholder spliced after translation, not a credential

// staffUndoDid is what an undo did in a group: a restriction or a shorter ban put back is a mute or a
// ban, not a lift, as recordStaffAction counts it.
func staffUndoDid(undone staffActionKind, reason staffReason) staffActionKind {
	switch reason {
	case staffReasonUndoneBanRestored:
		return staffKindBan
	case staffReasonUndoneRestrictionRestored:
		return staffKindMute
	}
	return staffReverseKind(undone)
}

// composeStaffUndoLog is the log post of an undo: the presser (card.Issuer, named by
// card.IssuerName), the target, what it did in the group and "undoes <action> by <original issuer>", with
// the end date of what it put back. An empty originalIssuer says only the action. The user text (names) is spliced in after translation through
// tokens. It never reads the card's Staff Group chat, so the Staff Group's ID cannot reach a linked
// group's log channel.
func composeStaffUndoLog(
	v logView, card *staffActionCard, originalIssuer string, reason staffReason, until int64, anonymous bool,
) logPost {
	key := "staff_log_undoes"
	if originalIssuer == "" {
		key = "log_w_undoes"
	}
	undoes, _ := v.Tr.GetString(key, i18n.TranslationParams{
		"action": staffActionNameToken,
		"name":   staffUserToken,
	})
	undoes = strings.Replace(undoes, staffActionNameToken, staffActionName(v.Tr, card.UndoKind), 1)
	if originalIssuer != "" {
		undoes = strings.Replace(undoes, staffUserToken, html.EscapeString(staffPlainName(originalIssuer)), 1)
	}

	did := staffUndoDid(card.UndoKind, reason)
	post := staffLogPost(v, card, anonymous, "↩️", "log_t_staff_undo")
	post.Lines = append(post.Lines,
		logLine{"log_l_action", html.EscapeString(staffActionName(v.Tr, did))},
		logLine{"", undoes})
	if staffActionHasDuration(did) {
		post.Lines = append(post.Lines, staffLogUntil(v, until))
	}
	return post
}

// postStaffUndoLog posts a successful undo to the admin log channel of the group it
// was undone in, naming the presser and what was undone. It runs after the group's
// undo result is stored and, like the action's post, never changes it.
func postStaffUndoLog(
	ctx context.Context, b *gotgbot.Bot, card *staffActionCard, a *models.StaffAction, until int64, res staffGroupResult,
) {
	sendStaffLogPost(ctx, b, res.Link, func(v logView) logPost {
		issuer := a.IssuerName
		by := logActor{User: &gotgbot.User{Id: a.IssuerUserID, FirstName: issuer}}
		if logShownActor(b, res.Link.GroupChatID, by).Anonymous {
			issuer = ""
		}
		return composeStaffUndoLog(v, card, issuer, res.Reason, until, res.IssuerAnonymous)
	})
}
