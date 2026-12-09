package modules

// chatRewriteLane names a kind of provider text, as a bit flag, so a rule can say which kinds it applies to.
type chatRewriteLane uint8

const (
	// chatLaneReply is a conversation reply, a tie-breaker, a translation or a ritual line: member-facing speech
	// that may carry a leaked planning draft.
	chatLaneReply chatRewriteLane = 1 << iota
	// chatLaneChime is a chime-in line, filtered like a reply and cut shorter by its caller.
	chatLaneChime
	// chatLaneBrief is text that summarises member conversation (a brief, a verdict, a poll, a note): it is never
	// run through the reasoning strip.
	chatLaneBrief
)

// chatRewriteRule is one code-owned rewrite of provider text. Apply is pure and idempotent.
type chatRewriteRule struct {
	Name  string
	Lanes chatRewriteLane
	Apply func(string) string
}

// chatRewriteRules is the ordered table of rewrites every provider text passes before it is posted. The order
// matters: leaked reasoning goes first so links and handles are judged on the answer alone. No rule strips reply
// tags: chatConverse extracts the tagged block before any text reaches this table, and a stray tag is removed there.
var chatRewriteRules = []chatRewriteRule{
	{Name: "reasoning", Lanes: chatLaneReply | chatLaneChime, Apply: chatStripReasoning},
	{Name: "links", Lanes: chatLaneReply | chatLaneChime | chatLaneBrief, Apply: func(s string) string {
		return chatLinkPattern.ReplaceAllString(s, chatLinkRemoved)
	}},
	{Name: "handles", Lanes: chatLaneReply | chatLaneChime | chatLaneBrief, Apply: func(s string) string {
		return chatHandlePattern.ReplaceAllString(s, "@\u200b$1")
	}},
}

// chatRewrite applies, in table order, the rules that include lane. It does not trim or cap: the callers do.
func chatRewrite(lane chatRewriteLane, text string) string {
	for _, rule := range chatRewriteRules {
		if rule.Lanes&lane != 0 {
			text = rule.Apply(text)
		}
	}
	return text
}
