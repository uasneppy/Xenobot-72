package modules

import (
	"strings"
	"unicode/utf16"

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

// forwardBlockSourceNameMaxUnits caps the source name {bannedsource} shows, in UTF-16 code units, the
// unit Telegram counts a message in and the edit check measures a stored text in
// (formatting.VisibleLength): a title of characters outside the BMP is two units a character, so a cap
// in code points would let a name outgrow the edit check's worst case.
const forwardBlockSourceNameMaxUnits = 128

// forwardBlockCutUnits cuts s to at most limit UTF-16 code units, never inside a character.
func forwardBlockCutUnits(s string, limit int) string {
	units := 0
	for i, r := range s {
		w := utf16.RuneLen(r)
		if w < 1 {
			w = 1
		}
		if units+w > limit {
			return s[:i]
		}
		units += w
	}
	return s
}

// forwardBlockSourceName is the name {bannedsource} shows for the blocked source msg was forwarded
// from, unescaped (the event message engine escapes it): the source's title as the forward carries it,
// with bidirectional controls stripped, line breaks and runs of whitespace collapsed to one space and
// cut at forwardBlockSourceNameMaxUnits; a source with no title left shows its @username, and one with
// neither shows the translated eventmsg_bannedsource_unknown, so the placeholder is never empty in a
// message a blocked forward raised. It never shows an ID, and nothing here knows the Staff Group.
func forwardBlockSourceName(tr *i18n.Translator, msg *gotgbot.Message) string {
	if msg != nil && msg.ForwardOrigin != nil {
		merged := msg.ForwardOrigin.MergeMessageOrigin()
		source := merged.Chat
		if source == nil {
			source = merged.SenderChat
		}
		if source != nil {
			name := strings.Join(strings.Fields(memberReqStripBidi(source.Title)), " ")
			name = strings.TrimSpace(forwardBlockCutUnits(name, forwardBlockSourceNameMaxUnits))
			if name != "" {
				return name
			}
			if source.Username != "" {
				return "@" + source.Username
			}
		}
	}
	unknown, _ := tr.GetString("eventmsg_bannedsource_unknown")
	return unknown
}

// forwardBlockNotice posts the punishment notice of the forward blocklist's punishment as applied (a
// mute, kick or ban, or the timed mute or ban a linked group's escalation ladder chose) in the linked group, through the event message engine (postEvent) with the blacklist's site and
// reply: the group's stored forward blocklist message replaces the default, which is the blacklist's
// punishment notice in the group's language, and both are queued as automatic punishment messages. The
// reason is the fixed translated forwardBlockReason and the member is the sender. The default names
// neither the blocked source nor the Staff Group, and a stored text names the source only where its
// owner typed {bannedsource} (forwardBlockSourceName); the Staff Group is not in scope here, so no
// placeholder can name it (D-06, D-31).
func forwardBlockNotice(b *gotgbot.Bot, ctx *ext.Context, userID int64, p autoPunishment) error {
	tr := ctxTr(ctx)
	target := eventSenderTarget(ctx.EffectiveSender)
	target.Id = userID
	reply := listNoticeReply(tr, eventmsg.EventForwardBlock, target, p, forwardBlockReason(tr))
	reply.Values.BannedSource = forwardBlockSourceName(tr, ctx.EffectiveMessage)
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
// is queued as an automatic message. {reason} is the fixed forwardBlockReason, {action} the delete
// word and {bannedsource} the source's name (forwardBlockSourceName), which only a stored text that
// holds the placeholder shows; the member is the sender. The Staff Group is not in scope (D-31). The
// watcher's per-member latch makes an album one notice.
func forwardDeleteNotice(b *gotgbot.Bot, ctx *ext.Context, userID int64) error {
	tr := ctxTr(ctx)
	target := eventSenderTarget(ctx.EffectiveSender)
	target.Id = userID
	in := eventDefaultInput{Target: target, Action: "delete", Reason: forwardBlockReason(tr)}
	text, opts := forwardDeleteDefaultReply(tr, in)
	reply := eventReply{
		Event:  eventmsg.EventForwardDelete,
		Target: target,
		Values: eventValues{
			Reason:       forwardBlockReason(tr),
			Action:       eventActionWord(tr, "delete"),
			BannedSource: forwardBlockSourceName(tr, ctx.EffectiveMessage),
		},
		Default:      text,
		PlainDefault: func() string { return forwardDeletePlainDefaultReply(tr, in) },
		Opts:         opts,
	}
	return postEvent(listNoticeSite(b, &ctx.EffectiveMessage.Chat, tr), reply)
}

// The deletion notice's default is held to the eventDefaultReply shape at compile time.
var _ eventDefaultReply = forwardDeleteDefaultReply
