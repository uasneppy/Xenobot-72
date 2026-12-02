package modules

import (
	"context"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// Reactions as commands (Phase 39, SHOW-01, P39-01 to P39-03, P39-09). When its admin switch is on, a reaction a
// member newly adds can be a command: 🤓 asks for a translation, 🫡 for a private reminder, and an administrator's 🏆
// sends the message straight to the Highlights Archive. This file holds the command table, the exclusions that keep a
// command emoji out of Emoji Consensus, the archive count and the AI reaction palette while its switch is on
// (SHOW-01d), and the highlight branch. With every switch off each of those behaves and requests byte for byte as
// before Phase 39. Reactions set by bots never arrive (Telegram sends no update for them), so the bot cannot loop on
// itself.

const (
	// showsUpCmdTranslate, showsUpCmdRemind and showsUpCmdHighlight are the command emoji (P39-01). Each is on
	// Telegram's fixed reaction list (reactions.SupportedEmoji) and changing one is one line here.
	showsUpCmdTranslate = "🤓"
	showsUpCmdRemind    = "🫡"
	showsUpCmdHighlight = "🏆"
)

// showsUpCommand is one reaction command: its emoji, whether its switch is on in the stored settings, and whether a
// member's reaction with it stays an archive vote while the switch is on.
type showsUpCommand struct {
	emoji       string
	on          func(presence.Settings) bool
	archiveVote bool
}

// showsUpCommands is the command table (P39-01): translate, remind, highlight. A member's 🏆 stays an archive vote
// (P39-09), a 🤓 or 🫡 tap never is while its switch is on.
var showsUpCommands = []showsUpCommand{
	{showsUpCmdTranslate, func(s presence.Settings) bool { return s.ReactTranslate }, false},
	{showsUpCmdRemind, func(s presence.Settings) bool { return s.ReactRemind }, false},
	{showsUpCmdHighlight, func(s presence.Settings) bool { return s.ReactHighlight }, true},
}

// showsUpExcluded is the set of command emoji whose switch is on: Emoji Consensus never mirrors them and the bot never
// picks them as its AI reaction (SHOW-01d). With every switch off it is nil.
func showsUpExcluded(s presence.Settings) map[string]struct{} {
	return showsUpCommandSet(s, func(showsUpCommand) bool { return true })
}

// showsUpArchiveExcluded is the set of command emoji whose switch is on and whose reaction is not an archive vote (🤓
// and 🫡; a member's 🏆 stays a vote, P39-09). With those switches off it is nil.
func showsUpArchiveExcluded(s presence.Settings) map[string]struct{} {
	return showsUpCommandSet(s, func(cmd showsUpCommand) bool { return !cmd.archiveVote })
}

// showsUpCommandSet is the set of the emoji of every command whose switch is on and that keep accepts, or nil when
// there is none.
func showsUpCommandSet(s presence.Settings, keep func(showsUpCommand) bool) map[string]struct{} {
	var out map[string]struct{}
	for _, cmd := range showsUpCommands {
		if !cmd.on(s) || !keep(cmd) {
			continue
		}
		if out == nil {
			out = make(map[string]struct{}, len(showsUpCommands))
		}
		out[cmd.emoji] = struct{}{}
	}
	return out
}

// showsUpWithout returns emojis without the excluded ones. With nothing excluded it returns emojis itself, so every
// caller sees exactly what it saw before Phase 39; otherwise it returns a new slice and never changes emojis.
func showsUpWithout(emojis []string, excluded map[string]struct{}) []string {
	if len(excluded) == 0 {
		return emojis
	}
	out := make([]string, 0, len(emojis))
	for _, emoji := range emojis {
		if _, skip := excluded[emoji]; !skip {
			out = append(out, emoji)
		}
	}
	return out
}

// showsUpHandleHighlight sends the reacted message straight to the group's Highlights Archive when an administrator,
// or an anonymous administrator of the group, adds the highlight emoji while Highlight is on (P39-09). The archive must
// be on and linked, neither the group nor the destination may be a Staff Group (an unreadable answer counts as one),
// and the lockdown check inside presenceArchiveClaimAndDeliver fails closed. The fast latch and the durable claim are
// the archive's own, so a message is archived once whichever path claims it first and across replicas, and an admin's
// 🏆 on a message already archived does nothing. A member's 🏆 is not handled here: it stays an archive vote.
func showsUpHandleHighlight(ctx context.Context, b *gotgbot.Bot, mru *gotgbot.MessageReactionUpdated, settings presence.Settings) {
	if b == nil || mru == nil || !settings.ArchiveEnabled || settings.ArchiveChatID == 0 {
		return
	}
	chatID := mru.Chat.Id
	if mru.MessageId <= 0 || !presenceChatTypeAllowed(&mru.Chat) {
		return
	}
	switch {
	case presenceIsAnonGroupAdmin(mru):
	case mru.User == nil || mru.User.IsBot:
		return
	case !presenceIsAdmin(b, chatID, mru.User.Id):
		return
	}
	if presenceIsStaffGroup(chatID) || presenceIsStaffGroup(settings.ArchiveChatID) {
		return
	}
	client := presenceRedisClient()
	if client == nil {
		return
	}
	presenceArchiveClaimAndDeliver(ctx, client, b, mru, settings)
}
