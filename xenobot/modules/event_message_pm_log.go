package modules

import (
	"context"
	"html"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
)

// The log post of a private copy that was not delivered (Phase 22, PMSG-07, D-21). With the group's log option on,
// a private copy job whose final outcome is not delivered posts once in the group's log channel under the admin
// category, so the admins can see which copies did not arrive. Nothing is posted for a delivered copy, a copy the
// pool shed or the automatic cap refused (those never reach the end of the job, D-18), a group with no log channel or
// with its admin category off. The post names the member, the event and the reason class. It carries no message
// content, no reason, no Details token and names no Staff Group or other group (D-30, D-31): it is built from the
// event's own chat and the offer alone.

// pmCopyLogTag is how the post of an undelivered private copy starts, in every language.
const pmCopyLogTag = "📩 #"

// eventPMEventName is the name of event as the Messages page shows it (the page's name key of the event, in the
// translator's language), or the event key escaped when no family of the page lists the event.
func eventPMEventName(tr *i18n.Translator, event string) string {
	for _, fam := range settingsMsgFamilies {
		for _, ev := range fam.Events {
			if ev.Key == event {
				return settingsText(tr, ev.NameKey)
			}
		}
	}
	return html.EscapeString(event)
}

// pmCopyLogText is the post of an undelivered private copy: the member, the event's name (eventPMEventName) and why:
// eventmsg_pm_why_blocked for a blocked copy and eventmsg_pm_why_failed for every other outcome.
func pmCopyLogText(v logView, o eventPMOffer, outcome pmCopyOutcome) string {
	whyKey := "eventmsg_pm_why_failed"
	if outcome == pmCopyBlocked {
		whyKey = "eventmsg_pm_why_blocked"
	}
	why, _ := v.Tr.GetString(whyKey)
	return logPost{
		Icon: "📩",
		Tag:  "log_t_pm_copy",
		Lines: []logLine{
			{Key: "log_l_whom", Value: logNamed(o.UserID, o.TargetName, "")},
			{Key: "log_l_message", Value: eventPMEventName(v.Tr, o.Event)},
			{Key: "log_l_reason", Value: why},
		},
		IDs: []int64{o.UserID},
	}.html(v, &o.Chat, logNow())
}

// pmCopyPostLog posts the log post of a private copy that was not delivered (D-21). runEventPM calls it only for a
// final outcome other than delivered, with the group's log option on. It resolves the group's log channel through
// logChannelOf under the admin category (no channel, or the category off, posts nothing; that read is the
// job's only database read, so once the database is closed at shutdown it fails and nothing is posted) and sends the
// pmCopyLogText as one HTML message, link previews off, through pmCopyPaced, the private copies' own pacer.
// It is best effort: a failed post is one Warn line with the chat ID and the Telegram code, and it never changes the
// punishment, the group reply or the copy. It builds no reply parameters.
func pmCopyPostLog(ctx context.Context, o eventPMOffer, outcome pmCopyOutcome) {
	if o.Tr == nil || o.Bot == nil || ctx.Err() != nil {
		log.Debugf("[EventMessage] no log line for user %d in chat %d: nothing to post with", o.UserID, o.Chat.Id)
		return
	}
	chat := o.Chat
	channelID, ok := logChannelOf(ctx, chat.Id, logchannels.CategoryAdmin)
	if !ok {
		log.Debugf("[EventMessage] no log line for user %d in chat %d: no log channel takes the admin category", o.UserID, o.Chat.Id)
		return
	}
	text := pmCopyLogText(logView{Tr: o.Tr, Loc: chatClockOf(chat.Id)}, o, outcome)
	err := pmCopyPaced(ctx, channelID, func(callCtx context.Context) error {
		_, err := o.Bot.SendMessageWithContext(callCtx, channelID, text, &gotgbot.SendMessageOpts{
			ParseMode:          formatting.HTML,
			LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		})
		return err
	})
	if err != nil {
		log.Warnf("[EventMessage] the private copy log line of chat %d could not be posted (code %d)", o.Chat.Id, pmCopyErrCode(err))
	}
}
