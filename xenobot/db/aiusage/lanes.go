package aiusage

// The lanes: one per feature that calls an AI provider. They are the only values of the lane
// column and of the lane metric label.
const (
	LaneConversation = "conversation"
	LaneBrief        = "brief"
	LaneModlog       = "modlog"
	LaneReaction     = "reaction"
	LaneInspect      = "inspect"
	LaneReferendum   = "referendum"
	LaneTiebreak     = "tiebreak"
	LaneChime        = "chime"
	LaneFollowup     = "followup"
	LaneTranslate    = "translate"
	LaneRitual       = "ritual"
	LaneDigest       = "digest"
	LaneMemory       = "memory"
	LaneSummary      = "summary"
	LaneLore         = "lore"
	LaneCaption      = "caption"
	LaneEmbed        = "embed"
	LaneAISpam       = "aispam"
	LaneRaidText     = "raid_text"
	LaneRaidImage    = "raid_image"
	LaneNames        = "names"
	LaneDays         = "days"
	LanePlan         = "plan"
	LaneWebSearch    = "websearch"
	LaneVoice        = "voice"
)

// Lanes lists every lane, in the order the Usage screen shows them.
var Lanes = []string{
	LaneConversation, LaneBrief, LaneModlog, LaneReaction, LaneInspect, LaneReferendum, LaneTiebreak, LaneChime,
	LaneFollowup, LaneTranslate, LaneRitual, LaneDigest, LaneMemory, LaneSummary, LaneLore,
	LaneCaption, LaneEmbed, LaneAISpam, LaneRaidText, LaneRaidImage, LaneNames, LaneDays, LanePlan, LaneVoice,
	LaneWebSearch,
}
