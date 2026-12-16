package modules

import (
	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
)

// The punishment notice of the forward blocklist watcher lives in its own file, outside the staff*
// files, because it is a message of the linked group (an automatic punishment message, like the
// blacklist's and the member requirements') and so is queued for deletion, while the never-delete
// guard (TestMemberDeletionExcludedMessages) forbids any deletion producer in a staff file: a Staff
// Group card or summary must never reach one. The notice is never posted into a Staff Group. It is also
// the one way the forward blocklist watcher reaches the event message engine for a notice
// (TestPMCopyCallers forbids postEvent in staff files): its punishments are the linked group's own
// automatic actions, like a blacklist word's (D-30).

// forwardBlockNotice posts the punishment notice of the forward blocklist's punishment as applied (a
// mute, kick or ban, or the timed mute or ban a linked group's escalation ladder chose) in the linked group, through the event message engine (postEvent) with the blacklist's site and
// reply: the group's stored forward blocklist message replaces the default, which is the blacklist's
// punishment notice in the group's language, and both are queued as automatic punishment messages. The
// reason is the fixed translated forwardBlockReason and the member is the sender: nothing about the
// blocked source or the Staff Group is in scope here, so no placeholder can name them (D-06, D-31).
func forwardBlockNotice(b *gotgbot.Bot, ctx *ext.Context, userID int64, p autoPunishment) error {
	tr := ctxTr(ctx)
	target := eventSenderTarget(ctx.EffectiveSender)
	target.Id = userID
	reply := listNoticeReply(tr, eventmsg.EventForwardBlock, target, p, forwardBlockReason(tr))
	return postEvent(listNoticeSite(b, &ctx.EffectiveMessage.Chat, tr), reply)
}

// forwardDeleteDefaultReply is the default deletion notice of the forward blocklist: the
// fwdblock_notice_deleted text with {name} the escaped mention of the member's full name, in HTML with
// link previews off. It says only that a forward was removed: never the source or the Staff Group (D-31).
func forwardDeleteDefaultReply(tr *i18n.Translator, in eventDefaultInput) (string, *gotgbot.SendMessageOpts) {
	name := formatting.GetFullName(in.Target.FirstName, in.Target.LastName)
	text, _ := tr.GetString("fwdblock_notice_deleted", i18n.TranslationParams{"name": formatting.MentionHtml(in.Target.Id, name)})
	return text, &gotgbot.SendMessageOpts{
		ParseMode:          formatting.HTML,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	}
}

// forwardDeletePlainDefaultReply is the plain-tone default of the deletion notice: it names only the
// member.
func forwardDeletePlainDefaultReply(tr *i18n.Translator, in eventDefaultInput) string {
	name := formatting.GetFullName(in.Target.FirstName, in.Target.LastName)
	return eventPlainRender(tr, "eventmsg_plain_fwddelete", nil, "user", formatting.MentionHtml(in.Target.Id, name))
}

// forwardDeleteNotice posts the deletion notice of the forward blocklist in the linked group, after the
// watcher deleted a blocked forward and no punishment notice follows: the group's stored message for
// EventForwardDelete replaces the default (forwardDeleteDefaultReply), with the blacklist's site, so it
// is queued as an automatic message. {reason} is the fixed forwardBlockReason and {action} the delete
// word; the member is the sender. Nothing about the source or the Staff Group is in scope (D-31). The
// watcher's per-member latch makes an album one notice.
func forwardDeleteNotice(b *gotgbot.Bot, ctx *ext.Context, userID int64) error {
	tr := ctxTr(ctx)
	target := eventSenderTarget(ctx.EffectiveSender)
	target.Id = userID
	in := eventDefaultInput{Target: target, Action: "delete", Reason: forwardBlockReason(tr)}
	text, opts := forwardDeleteDefaultReply(tr, in)
	reply := eventReply{
		Event:        eventmsg.EventForwardDelete,
		Target:       target,
		Values:       eventValues{Reason: forwardBlockReason(tr), Action: eventActionWord(tr, "delete")},
		Default:      text,
		PlainDefault: func() string { return forwardDeletePlainDefaultReply(tr, in) },
		Opts:         opts,
	}
	return postEvent(listNoticeSite(b, &ctx.EffectiveMessage.Chat, tr), reply)
}

// The deletion notice's default is held to the eventDefaultReply shape at compile time.
var _ eventDefaultReply = forwardDeleteDefaultReply
