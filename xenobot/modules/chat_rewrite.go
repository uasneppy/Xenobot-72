package modules

import (
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatreply"
)

// The output filters live in the leaf xenobot/utils/chatreply, which scripts/aieval shares; these are the
// names the module uses them by.

type chatRewriteLane = chatreply.Lane

const (
	chatLaneReply = chatreply.LaneReply
	chatLaneChime = chatreply.LaneChime
	chatLaneBrief = chatreply.LaneBrief
	// chatReplyMaxRunes is the hard cap of a reply; the persona asks for far less.
	chatReplyMaxRunes = chatreply.MaxRunes
	// chatLinkRemoved replaces every link-like token of a reply.
	chatLinkRemoved = chatreply.LinkRemoved
)

var chatRewriteRules = chatreply.Rules

func chatRewrite(lane chatRewriteLane, text string) string { return chatreply.Rewrite(lane, text) }

func chatSanitizeText(text string) string { return chatreply.Sanitize(text) }

func chatFilterReply(text string) string { return chatreply.Filter(text) }

func chatFilterReplyMax(text string, maxRunes int) string {
	return chatreply.FilterMax(text, maxRunes)
}

func chatStripReasoning(text string) string { return chatreply.StripReasoning(text) }

func chatDraftShown(text string) bool { return chatreply.DraftShown(text) }
