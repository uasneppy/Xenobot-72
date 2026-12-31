package modules

import (
	"context"
	"encoding/hex"
	"errors"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lockdown"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberactivity"
	"github.com/uasneppy/Xenobot-72/xenobot/db/milestones"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reminder"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/holidays"
)

// presenceModule owns the Interactive Presence module state and handlers.
var presenceModule = moduleStruct{moduleName: "Presence"}

// presenceKeyPrefix is the operational Redis namespace for Interactive Presence. It sits strictly
// outside xenobot:cache: so CLEAR_CACHE_ON_STARTUP never wipes bot_react retraction records,
// per-user cooldowns, AI reaction cooldowns/gap counters, or Emoji Consensus sets and latches.
const presenceKeyPrefix = "xenobot:presence:"

// presenceStaticReactedKey is the ctx.Data boolean handoff key set by group 8 static/cat-sticker
// reactions (Phase 33) and respected by group 13 contextual AI reactions so AI reactions never
// overwrite a static reaction.
const presenceStaticReactedKey = "presence.static_reacted"

// chatActiveFloorEnqueuedKey is the ctx.Data boolean handoff key set when active-floor handling
// enqueues a conversation job, so chatChimeWatch skips chiming on that same message.
const chatActiveFloorEnqueuedKey = "chat.active_floor_enqueued"

// presenceActiveFloorKey holds the 60s active-floor continuation window for (chatID, threadID).
func presenceActiveFloorKey(chatID, threadID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:floor:" + strconv.FormatInt(threadID, 10)
}

// presenceActiveFloorBurstKey caps consecutive unaddressed active-floor replies per floor epoch.
func presenceActiveFloorBurstKey(chatID, threadID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:floor:b:" + strconv.FormatInt(threadID, 10)
}

// presenceRedisClient returns the Redis client shared with the conversation feature, or nil when
// Redis is unavailable. Swapped automatically in tests via withChatRedis (or directly via chatSwap).
var presenceRedisClient = func() *redis.Client {
	return chatRedisClient()
}

func presenceChatTag(chatID int64) string {
	return presenceKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:"
}

// presenceBotReactKey holds 24h metadata ({e, a, s}) for one bot reaction on a message.
func presenceBotReactKey(chatID, msgID int64) string {
	return presenceChatTag(chatID) + "bot_react:" + strconv.FormatInt(msgID, 10)
}

// presenceUserCooldownKey holds a per-user cooldown (extended on thumbs-down retraction).
func presenceUserCooldownKey(chatID, userID int64) string {
	return presenceChatTag(chatID) + "cd:u:" + strconv.FormatInt(userID, 10)
}

// presenceStyleKey holds the cached style statistics of one thread of a group (numbers only, never text),
// 30 minutes. Thread 0 is the group outside any forum topic.
func presenceStyleKey(chatID, threadID int64) string {
	return presenceChatTag(chatID) + "style:" + strconv.FormatInt(threadID, 10)
}

// The chime-in keys (Phase 37) share the {<chatID>} hash tag so one Lua script reads and writes the gap
// counter, both cooldowns and the day counter in one slot.

// presenceChimeGapKey holds the per-chat count of member messages since the last chime-in.
func presenceChimeGapKey(chatID int64) string {
	return presenceChatTag(chatID) + "chime:gap"
}

// presenceChimeChatCooldownKey holds the chat-wide quiet period after a chime-in.
func presenceChimeChatCooldownKey(chatID int64) string {
	return presenceChatTag(chatID) + "chime:cd:chat"
}

// presenceChimeUserCooldownKey holds the quiet period after a chime-in to one member's message. It is the
// chime's own key: unlike the thumbs-down retraction cooldown it is never shared.
func presenceChimeUserCooldownKey(chatID, userID int64) string {
	return presenceChatTag(chatID) + "chime:cd:u:" + strconv.FormatInt(userID, 10)
}

// presenceChimeDayKey counts the chime-ins a chat has had on one local day (yyyymmdd in the chat's zone).
func presenceChimeDayKey(chatID int64, day string) string {
	return presenceChatTag(chatID) + "chime:day:" + day
}

// presenceChimeVisionCooldownKey holds the per-chat quiet period after a vision chime-in.
func presenceChimeVisionCooldownKey(chatID int64) string {
	return presenceChatTag(chatID) + "chime:viscd"
}

// The lore gate keys (Phase 38, extended Phase 44) share the {<chatID>} hash tag so one Lua script
// reads and writes the message counter, the cooldown, the day counter and the last-run timestamp in one slot.

// presenceLoreCountKey holds the per-chat count of logged messages since the last lore run.
func presenceLoreCountKey(chatID int64) string {
	return presenceChatTag(chatID) + "lore:n"
}

// presenceLoreCooldownKey holds the quiet period after a lore run.
func presenceLoreCooldownKey(chatID int64) string {
	return presenceChatTag(chatID) + "lore:cd"
}

// presenceLoreDayKey counts the lore runs a chat has had on one local day (yyyymmdd in the chat's zone).
func presenceLoreDayKey(chatID int64, day string) string {
	return presenceChatTag(chatID) + "lore:day:" + day
}

// presenceLoreLastRunKey holds the Unix timestamp (seconds) of the last lore run or first counted message.
func presenceLoreLastRunKey(chatID int64) string {
	return presenceChatTag(chatID) + "lore:last"
}

// The follow-up worker's keys (Phase 38) share the {<chatID>} hash tag so one Lua script reads the day
// counter and takes the gap in one slot.

// presenceFollowupGapKey holds the quiet period after a follow-up line was posted in a chat.
func presenceFollowupGapKey(chatID int64) string {
	return presenceChatTag(chatID) + "fu:gap"
}

// presenceFollowupDayKey counts the follow-up lines a chat has had on one local day (yyyymmdd in the chat's zone).
func presenceFollowupDayKey(chatID int64, day string) string {
	return presenceChatTag(chatID) + "fu:day:" + day
}

// presenceChimeQuestionKey is the one-pending-question latch of a chat.
func presenceChimeQuestionKey(chatID int64) string {
	return presenceChatTag(chatID) + "chime:q"
}

// presenceConsensusUsersKey holds the Redis SET of distinct non-bot user IDs who reacted with emoji
// on msgID. Hex-encoding the UTF-8 emoji avoids colons or whitespace issues in Redis keys.
func presenceConsensusUsersKey(chatID, msgID int64, emoji string) string {
	return presenceChatTag(chatID) + "cons:u:" + strconv.FormatInt(msgID, 10) + ":" + hex.EncodeToString([]byte(emoji))
}

// presenceReactionStampKey holds the update_id of the newest reaction update applied for one user on
// one message (consensus and archive share it), so a late update is recognised and dropped.
func presenceReactionStampKey(chatID, msgID, userID int64) string {
	return presenceChatTag(chatID) + "react:stamp:" + strconv.FormatInt(msgID, 10) + ":" + strconv.FormatInt(userID, 10)
}

// presenceConsensusCooldownKey gates per-chat Emoji Consensus firing across replicas.
func presenceConsensusCooldownKey(chatID int64) string {
	return presenceChatTag(chatID) + "cons:cd"
}

// presenceConsensusDoneKey is the once-only per-message Emoji Consensus latch.
func presenceConsensusDoneKey(chatID, msgID int64) string {
	return presenceChatTag(chatID) + "cons:done:" + strconv.FormatInt(msgID, 10)
}

// presenceAIReactGapKey holds the per-chat non-slash member message counter between AI reactions.
// It shares the {<chatID>} Redis Cluster hash tag with presenceAIReactChatCooldownKey and
// presenceUserCooldownKey so one Lua script checks and updates all three atomically.
func presenceAIReactGapKey(chatID int64) string {
	return presenceChatTag(chatID) + "ai:gap"
}

// presenceAIReactChatCooldownKey gates per-chat Contextual AI Emoji Reactions across replicas.
func presenceAIReactChatCooldownKey(chatID int64) string {
	return presenceChatTag(chatID) + "ai:cd:chat"
}

// presenceArchiveUsersKey holds the Redis SET of distinct non-bot, non-author member user IDs who
// have an active qualifying reaction on msgID for Highlights Archive.
func presenceArchiveUsersKey(chatID, msgID int64) string {
	return presenceChatTag(chatID) + "arch:u:" + strconv.FormatInt(msgID, 10)
}

// presenceArchiveDoneKey is the fast per-message Redis latch indicating msgID was already claimed
// in PostgreSQL (or permanently skipped) for Highlights Archive.
func presenceArchiveDoneKey(chatID, msgID int64) string {
	return presenceChatTag(chatID) + "arch:done:" + strconv.FormatInt(msgID, 10)
}

// presenceDigestDoneTTL keeps the Weekly Facility Digest ISO-week deduplication key across week boundaries.
const presenceDigestDoneTTL = 8 * 24 * time.Hour

// presenceDigestDoneKey deduplicates Weekly Facility Digest once per ISO week per group.
func presenceDigestDoneKey(chatID int64, isoYear, isoWeek int) string {
	return presenceChatTag(chatID) + "digest:" + strconv.Itoa(isoYear) + "-W" + strconv.Itoa(isoWeek)
}

// presencePollKey holds JSON metadata ({chat_id, message_id, thread_id, lang, question}) for an
// active /referendum poll so closed Update.Poll payloads (which omit chat_id) route back to their
// origin chat and thread.
func presencePollKey(pollID string) string {
	return presenceKeyPrefix + "poll:" + pollID
}

// presencePollTieKey is the atomic cross-replica once-only tie-breaker claim key for a closed poll.
func presencePollTieKey(pollID string) string {
	return presenceKeyPrefix + "poll:tie:" + pollID
}

// presenceToyChatCooldownKey gates per-chat Interactive Group Toys invocations across replicas.
func presenceToyChatCooldownKey(chatID int64) string {
	return presenceChatTag(chatID) + "toy:cd"
}

// presenceToyUserCooldownKey gates per-user Interactive Group Toys invocations within a chat.
func presenceToyUserCooldownKey(chatID, userID int64) string {
	return presenceChatTag(chatID) + "toy:cd:u:" + strconv.FormatInt(userID, 10)
}

// Shared safety gate seams (PRES-02). Package variables only so tests can inject fixtures/errors.
var (
	// presenceStaffLookup is the cached skipLocal Staff Group gate for hot paths.
	presenceStaffLookup = presenceStaffGroupOrUnknown
	// presenceLockdownLookup reads active lockdowns straight from PostgreSQL and MUST be invoked
	// lazily only when an action is about to fire.
	presenceLockdownLookup = lockdown.GetActiveFresh
)

// presenceChatTypeAllowed reports whether chat is a group or supergroup (rejecting nil, private
// chats, and channels).
func presenceChatTypeAllowed(chat *gotgbot.Chat) bool {
	return chat != nil && (chat.Type == "group" || chat.Type == "supergroup")
}

// presenceUnknownStaffGroup stands in for a Staff Group whose lookup failed, so every gate
// that asks presenceStaffLookup fails closed: an unreadable answer is never read as "not a
// Staff Group" (CHT-06).
var presenceUnknownStaffGroup = &models.StaffGroup{}

// presenceStaffChecked is staff.GetStaffGroupE, a seam so a test can make it fail.
var presenceStaffChecked = staff.GetStaffGroupE

// presenceStaffGroupOrUnknown is the default presenceStaffLookup: the cached Staff Group
// gate, with a failed load answered as presenceUnknownStaffGroup.
func presenceStaffGroupOrUnknown(chatID int64) *models.StaffGroup {
	row, err := presenceStaffChecked(chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] Staff Group lookup failed; treating the chat as a Staff Group")
		return presenceUnknownStaffGroup
	}
	return row
}

// presenceIsStaffGroup reports whether chatID is registered as a Staff Group, or could not
// be told apart from one.
func presenceIsStaffGroup(chatID int64) bool {
	return presenceStaffLookup(chatID) != nil
}

// The update's own memo of the two per-message reads the group 13 watchers share, kept in ctx.Data:
// chatWatch (name addressing) and chatReactWatch (reactions) both need the chat's presence settings and
// the Staff Group answer, so each is asked once per update, whichever watcher asks first.
const (
	presenceStaffMemoKey    = "xenobot:presence:staffmemo"
	presenceSettingsMemoKey = "xenobot:presence:settingsmemo"
)

type presenceSettingsMemo struct {
	settings presence.Settings
	err      error
}

// presenceIsStaffGroupMemo is presenceIsStaffGroup answered once per update.
func presenceIsStaffGroupMemo(ctx *ext.Context, chatID int64) bool {
	if ctx == nil || ctx.Data == nil {
		return presenceIsStaffGroup(chatID)
	}
	if known, ok := ctx.Data[presenceStaffMemoKey].(bool); ok {
		return known
	}
	staffGroup := presenceIsStaffGroup(chatID)
	ctx.Data[presenceStaffMemoKey] = staffGroup
	return staffGroup
}

// presenceSettingsOnce reads the chat's presence settings once per update (an error is memoised too, so a
// failing read is not retried by the second watcher).
func presenceSettingsOnce(ctx *ext.Context, chatID int64, timeout time.Duration) (presence.Settings, error) {
	if ctx != nil && ctx.Data != nil {
		if memo, ok := ctx.Data[presenceSettingsMemoKey].(presenceSettingsMemo); ok {
			return memo.settings, memo.err
		}
	}
	readCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	settings, err := presenceSettingsGet(readCtx, chatID)
	if ctx != nil && ctx.Data != nil {
		ctx.Data[presenceSettingsMemoKey] = presenceSettingsMemo{settings: settings, err: err}
	}
	return settings, err
}

// presenceSettingsPeek returns the chat's presence settings when a watcher of this update already read them, and
// false when none did or that read failed. It never reads (P39-16).
func presenceSettingsPeek(ctx *ext.Context) (presence.Settings, bool) {
	if ctx == nil || ctx.Data == nil {
		return presence.Settings{}, false
	}
	memo, ok := ctx.Data[presenceSettingsMemoKey].(presenceSettingsMemo)
	if !ok || memo.err != nil {
		return presence.Settings{}, false
	}
	return memo.settings, true
}

// presenceIsLockedDown checks whether chatID has an active lockdown in PostgreSQL. It fails closed
// (returns true) on any database error so Interactive Presence stays silent during outages.
func presenceIsLockedDown(chatID int64) bool {
	row, err := presenceLockdownLookup(chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Presence] active lockdown lookup failed; failing closed")
		return true
	}
	return row != nil
}

// presenceMessageAllowed enforces the shared message-path safety gate (PRES-02): rejects private
// chats, channels, slash-prefixed commands, anonymous channels/admins (sender_chat), bots, and
// Staff Groups. Active lockdown checks (presenceIsLockedDown) are intentionally left lazy for
// callers right before firing so hot-path messages never hit PostgreSQL.
func presenceMessageAllowed(b *gotgbot.Bot, ctx *ext.Context) (int64, bool) {
	if b == nil || ctx == nil {
		return 0, false
	}
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	if msg == nil || !presenceChatTypeAllowed(chat) {
		return 0, false
	}
	if raidFloodIsSlashText(msg) {
		return 0, false
	}
	userID, ok := raidFloodSenderCounts(b, ctx)
	if !ok || ctx.EffectiveSender.User.IsBot {
		return 0, false
	}
	if presenceIsStaffGroupMemo(ctx, chat.Id) {
		return 0, false
	}
	return userID, true
}

// presenceIsAnonGroupAdmin reports whether a MessageReactionUpdated came from an anonymous
// administrator of the same group (User == nil and ActorChat.Id == Chat.Id). External linked
// channels (ActorChat.Id != Chat.Id) and ordinary users return false.
func presenceIsAnonGroupAdmin(mru *gotgbot.MessageReactionUpdated) bool {
	return mru != nil && mru.User == nil && mru.ActorChat != nil && mru.ActorChat.Id == mru.Chat.Id
}

// presenceWrites wraps the database writers for Interactive Presence settings; fields are
// variables only so tests can inject write failures.
var presenceWrites = struct {
	ConsensusEnabled   func(ctx context.Context, chatID int64, enabled bool, by int64) error
	ConsensusThreshold func(ctx context.Context, chatID int64, threshold int, by int64) error
	RetractEnabled     func(ctx context.Context, chatID int64, enabled bool, by int64) error
	AIReactMode        func(ctx context.Context, chatID int64, mode string, by int64) error
	CatStickerEnabled  func(ctx context.Context, chatID int64, enabled bool, by int64) error
	ArchiveEnabled     func(ctx context.Context, chatID int64, enabled bool, by int64) error
	ArchiveTarget      func(ctx context.Context, chatID, targetChatID, targetThreadID, by int64) error
	ClearArchiveTarget func(ctx context.Context, chatID, by int64) error
	ArchiveThreshold   func(ctx context.Context, chatID int64, threshold int, by int64) error
	ArchiveEmojiMode   func(ctx context.Context, chatID int64, mode string, by int64) error
	ArchiveDelivery    func(ctx context.Context, chatID int64, delivery string, by int64) error
	AmbientContext     func(ctx context.Context, chatID int64, enabled bool, by int64) error
	VocativeEnabled    func(ctx context.Context, chatID int64, enabled bool, by int64) error
	PMBriefReact       func(ctx context.Context, chatID int64, enabled bool, by int64) error
	PlansEnabled       func(ctx context.Context, chatID int64, enabled bool, by int64) error
	RitualMemory       func(ctx context.Context, chatID int64, enabled bool, by int64) error
	ReferendumEnabled  func(ctx context.Context, chatID int64, enabled bool, by int64) error
	InspectEnabled     func(ctx context.Context, chatID int64, enabled bool, by int64) error
	ReactFreq          func(ctx context.Context, chatID int64, kind string, freq int, by int64) error
	ReactTopics        func(ctx context.Context, chatID int64, raw string, by int64) error
	BotNames           func(ctx context.Context, chatID int64, raw string, by int64) error
	ChimeMode          func(ctx context.Context, chatID int64, mode int, by int64) error
	Tone               func(ctx context.Context, chatID int64, tone int, by int64) error
	VoiceMatch         func(ctx context.Context, chatID int64, on bool, by int64) error
	ChimeTopics        func(ctx context.Context, chatID int64, raw string, by int64) error
	CharacterCard      func(ctx context.Context, chatID int64, raw string, by int64) error
	AvoidPhrases       func(ctx context.Context, chatID, by int64, mutate func([]presence.AvoidPhrase) ([]presence.AvoidPhrase, bool)) ([]presence.AvoidPhrase, bool, error)
	LoreEnabled        func(ctx context.Context, chatID int64, on bool, by int64) error
	SlangEnabled       func(ctx context.Context, chatID int64, on bool, by int64) error
	SummariesEnabled   func(ctx context.Context, chatID int64, on bool, by int64) error
	FollowupsEnabled   func(ctx context.Context, chatID int64, on bool, by int64) error
	ReactTranslate     func(ctx context.Context, chatID int64, on bool, by int64) error
	ReactRemind        func(ctx context.Context, chatID int64, on bool, by int64) error
	ReactHighlight     func(ctx context.Context, chatID int64, on bool, by int64) error
	MediaBanter        func(ctx context.Context, chatID int64, on bool, by int64) error
	RitualMorning      func(ctx context.Context, chatID int64, on bool, by int64) error
	RitualNight        func(ctx context.Context, chatID int64, on bool, by int64) error
	ActiveFloor        func(ctx context.Context, chatID int64, on bool, by int64) error
	ChimeMedia         func(ctx context.Context, chatID int64, on bool, by int64) error
	ChimeMediaDrop     func(ctx context.Context, chatID int64, on bool, by int64) error
	RitualMorningHour  func(ctx context.Context, chatID int64, hour int, by int64) error
	RitualNightHour    func(ctx context.Context, chatID int64, hour int, by int64) error
	RitualThreadID     func(ctx context.Context, chatID, threadID, by int64) error
	WeeklyDigest       func(ctx context.Context, chatID int64, on bool, by int64) error
	DigestWeekday      func(ctx context.Context, chatID int64, weekday int, by int64) error
	DigestHour         func(ctx context.Context, chatID int64, hour int, by int64) error
	RoomMemoryEnabled  func(ctx context.Context, chatID int64, on bool, by int64) error
	BirthdaysEnabled   func(ctx context.Context, chatID int64, on bool, by int64) error
	BirthdayHour       func(ctx context.Context, chatID int64, hour int, by int64) error
	MilestonesEnabled  func(ctx context.Context, chatID int64, on bool, by int64) error
	WelcomeBackEnabled func(ctx context.Context, chatID int64, on bool, by int64) error
	HolidaysEnabled    func(ctx context.Context, chatID int64, on bool, by int64) error
	HolidayCountry     func(ctx context.Context, chatID int64, code string, by int64) error
}{
	ConsensusEnabled:   presence.SetConsensusEnabled,
	ConsensusThreshold: presence.SetConsensusThreshold,
	RetractEnabled:     presence.SetRetractEnabled,
	AIReactMode:        presence.SetAIReactMode,
	CatStickerEnabled:  presence.SetCatStickerEnabled,
	ArchiveEnabled:     presence.SetArchiveEnabled,
	ArchiveTarget:      presence.SetArchiveTarget,
	ClearArchiveTarget: presence.ClearArchiveTarget,
	ArchiveThreshold:   presence.SetArchiveThreshold,
	ArchiveEmojiMode:   presence.SetArchiveEmojiMode,
	ArchiveDelivery:    presence.SetArchiveDelivery,
	AmbientContext:     presence.SetAmbientContext,
	VocativeEnabled:    presence.SetVocativeEnabled,
	PMBriefReact:       presence.SetPMBriefReact,
	PlansEnabled:       presence.SetPlansEnabled,
	RitualMemory:       presence.SetRitualMemory,
	ReferendumEnabled:  presence.SetReferendumEnabled,
	InspectEnabled:     presence.SetInspectEnabled,
	ReactFreq:          presence.SetReactFreq,
	ReactTopics:        presence.SetReactTopics,
	BotNames:           presence.SetBotNames,
	ChimeMode:          presence.SetChimeMode,
	Tone:               presence.SetTone,
	VoiceMatch:         presence.SetVoiceMatch,
	ChimeTopics:        presence.SetChimeTopics,
	CharacterCard:      presence.SetCharacterCard,
	AvoidPhrases:       presence.ModifyAvoidPhrases,
	LoreEnabled:        presence.SetLoreEnabled,
	SlangEnabled:       presence.SetSlangEnabled,
	SummariesEnabled:   presence.SetSummariesEnabled,
	FollowupsEnabled:   presence.SetFollowupsEnabled,
	ReactTranslate:     presence.SetReactTranslate,
	ReactRemind:        presence.SetReactRemind,
	ReactHighlight:     presence.SetReactHighlight,
	MediaBanter:        presence.SetMediaBanter,
	RitualMorning:      presence.SetRitualMorning,
	RitualNight:        presence.SetRitualNight,
	ActiveFloor:        presence.SetActiveFloor,
	ChimeMedia:         presence.SetChimeMedia,
	ChimeMediaDrop:     presence.SetChimeMediaDrop,
	RitualMorningHour:  presence.SetRitualMorningHour,
	RitualNightHour:    presence.SetRitualNightHour,
	RitualThreadID:     presence.SetRitualThreadID,
	WeeklyDigest:       presence.SetWeeklyDigest,
	DigestWeekday:      presence.SetDigestWeekday,
	DigestHour:         presence.SetDigestHour,
	RoomMemoryEnabled:  presence.SetRoomMemoryEnabled,
	BirthdaysEnabled:   presence.SetBirthdaysEnabled,
	BirthdayHour:       presence.SetBirthdayHour,
	MilestonesEnabled:  presence.SetMilestonesEnabled,
	WelcomeBackEnabled: presence.SetWelcomeBackEnabled,
	HolidaysEnabled:    presence.SetHolidaysEnabled,
	HolidayCountry:     presence.SetHolidayCountry,
}

// chatSummariesDeleteChat deletes every topic summary row of a chat; a variable only so tests can fail it.
var chatSummariesDeleteChat = topicsummary.DeleteChat

// chatRemindersDeleteChat deletes every reminder of a chat (Phase 39); a variable only so a test can make the
// delete fail.
var chatRemindersDeleteChat = reminder.DeleteChat

// chatBirthdaysDeleteChat deletes every stored birthday of a chat (Phase 47); a variable only so a test can make
// the delete fail.
var chatBirthdaysDeleteChat = birthdays.DeleteChat

// chatMilestonesDeleteChat deletes a chat's member-count high-water row (Phase 47), so a re-enabled Milestones
// switch baselines silently; a variable only so a test can make the delete fail.
var chatMilestonesDeleteChat = milestones.DeleteChat

// chatActivityDeleteChat deletes every activity row of a chat (Phase 47); a variable only so a test can make the
// delete fail.
var chatActivityDeleteChat = memberactivity.DeleteChat

// presenceReadFresh reads a chat's Interactive Presence settings straight from PostgreSQL after a
// write; a variable only so tests can make read-back fail.
var presenceReadFresh = presence.GetFresh

// presenceApplyOutcome describes the result of an applyPresence* writer.
type presenceApplyOutcome int

const (
	// presenceApplied means the write succeeded.
	presenceApplied presenceApplyOutcome = iota
	// presenceInvalidValue means the supplied value failed bounds validation; nothing was written.
	presenceInvalidValue
	// presenceSaveFailed means the database write failed; stored settings are unchanged.
	presenceSaveFailed
)

// presenceApplyResult is the typed outcome of an applyPresence* call. Settings is the freshly read
// row after a successful write, or nil if read-back failed or nothing was written.
type presenceApplyResult struct {
	Outcome  presenceApplyOutcome
	Settings *presence.Settings
	Err      error
}

// applyPresenceConsensusEnabled toggles Emoji Consensus for chatID and reads back the stored row.
func applyPresenceConsensusEnabled(ctx context.Context, chatID int64, enabled bool, by int64) presenceApplyResult {
	if err := presenceWrites.ConsensusEnabled(ctx, chatID, enabled, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving consensus_enabled failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceConsensusThreshold stores the Emoji Consensus distinct-member threshold (2..20) for
// chatID, rejecting out-of-range values with zero database calls.
func applyPresenceConsensusThreshold(ctx context.Context, chatID int64, threshold int, by int64) presenceApplyResult {
	if !presence.ValidConsensusThreshold(threshold) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.ConsensusThreshold(ctx, chatID, threshold, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving consensus_threshold failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceRetractEnabled toggles thumbs-down reaction retraction for chatID and reads back
// the stored row.
func applyPresenceRetractEnabled(ctx context.Context, chatID int64, enabled bool, by int64) presenceApplyResult {
	if err := presenceWrites.RetractEnabled(ctx, chatID, enabled, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving retract_enabled failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceAIReactMode stores the Contextual AI Emoji Reactions mode ('off', 'low', 'medium')
// for chatID, rejecting invalid values with zero database calls.
func applyPresenceAIReactMode(ctx context.Context, chatID int64, mode string, by int64) presenceApplyResult {
	if !presence.ValidAIReactMode(mode) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.AIReactMode(ctx, chatID, mode, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving ai_react_mode failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceCatStickerEnabled toggles Cat-Sticker Micro-Triggers for chatID and reads back
// the stored row.
func applyPresenceCatStickerEnabled(ctx context.Context, chatID int64, enabled bool, by int64) presenceApplyResult {
	if err := presenceWrites.CatStickerEnabled(ctx, chatID, enabled, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving cat_sticker_enabled failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceArchiveEnabled toggles Highlights Archive for chatID. Enabling without a linked
// destination fails validation (presenceInvalidValue).
func applyPresenceArchiveEnabled(ctx context.Context, chatID int64, enabled bool, by int64) presenceApplyResult {
	if err := presenceWrites.ArchiveEnabled(ctx, chatID, enabled, by); err != nil {
		if errors.Is(err, presence.ErrInvalidValue) {
			return presenceApplyResult{Outcome: presenceInvalidValue}
		}
		log.WithField("chat_id", chatID).Warn("[Presence] saving archive_enabled failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceArchiveTarget links targetChatID (and optional targetThreadID) as chatID's
// Highlights Archive destination, rejecting invalid target IDs before any database call.
func applyPresenceArchiveTarget(ctx context.Context, chatID, targetChatID, targetThreadID, by int64) presenceApplyResult {
	if targetChatID == 0 || targetThreadID < 0 {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.ArchiveTarget(ctx, chatID, targetChatID, targetThreadID, by); err != nil {
		if errors.Is(err, presence.ErrInvalidValue) {
			return presenceApplyResult{Outcome: presenceInvalidValue}
		}
		log.WithField("chat_id", chatID).Warn("[Presence] saving archive target failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceClearArchiveTarget unlinks chatID's Highlights Archive destination and disables
// archiving without overwriting unrelated presence settings.
func applyPresenceClearArchiveTarget(ctx context.Context, chatID, by int64) presenceApplyResult {
	if err := presenceWrites.ClearArchiveTarget(ctx, chatID, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] clearing archive target failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceArchiveThreshold stores the Highlights Archive distinct-member threshold (2..50)
// for chatID, rejecting out-of-range values with zero database calls.
func applyPresenceArchiveThreshold(ctx context.Context, chatID int64, threshold int, by int64) presenceApplyResult {
	if !presence.ValidArchiveThreshold(threshold) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.ArchiveThreshold(ctx, chatID, threshold, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving archive_threshold failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceArchiveEmojiMode stores the Highlights Archive emoji filter ('positive', 'all')
// for chatID, rejecting invalid values with zero database calls.
func applyPresenceArchiveEmojiMode(ctx context.Context, chatID int64, mode string, by int64) presenceApplyResult {
	if !presence.ValidArchiveEmojiMode(mode) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.ArchiveEmojiMode(ctx, chatID, mode, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving archive_emoji_mode failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceArchiveDelivery stores the Highlights Archive delivery mode ('copy', 'forward')
// for chatID, rejecting invalid values with zero database calls.
func applyPresenceArchiveDelivery(ctx context.Context, chatID int64, delivery string, by int64) presenceApplyResult {
	if !presence.ValidArchiveDelivery(delivery) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.ArchiveDelivery(ctx, chatID, delivery, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving archive_delivery failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceAmbientContext toggles ambient room context for chatID and reads back the stored row.
func applyPresenceAmbientContext(ctx context.Context, chatID int64, enabled bool, by int64) presenceApplyResult {
	if err := presenceWrites.AmbientContext(ctx, chatID, enabled, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving ambient_context failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceVocativeEnabled toggles vocative name-addressing for chatID and reads back the stored row.
func applyPresenceVocativeEnabled(ctx context.Context, chatID int64, enabled bool, by int64) presenceApplyResult {
	if err := presenceWrites.VocativeEnabled(ctx, chatID, enabled, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving vocative_enabled failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresencePMBriefReact toggles silent ✍ PM briefs for chatID and reads back the stored row.
func applyPresencePMBriefReact(ctx context.Context, chatID int64, enabled bool, by int64) presenceApplyResult {
	if err := presenceWrites.PMBriefReact(ctx, chatID, enabled, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving pm_brief_react failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceReferendumEnabled toggles /referendum polls for chatID and reads back the stored row.
func applyPresenceReferendumEnabled(ctx context.Context, chatID int64, enabled bool, by int64) presenceApplyResult {
	if err := presenceWrites.ReferendumEnabled(ctx, chatID, enabled, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving referendum_enabled failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceReactFreq stores how often the bot reacts to one kind of message (presence.KindText,
// KindSticker or KindPhoto), rejecting an unknown kind or frequency with zero database calls.
func applyPresenceReactFreq(ctx context.Context, chatID int64, kind string, freq int, by int64) presenceApplyResult {
	if !presence.ValidReactKind(kind) || !presence.ValidReactFreq(freq) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.ReactFreq(ctx, chatID, kind, freq, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving a reaction frequency failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceReactTopics stores the topics AI reactions are limited to (raw is a typed list; empty
// clears it). A list the repository refuses is an invalid value with nothing written; the refusal's
// reason is the returned Err (presence.ErrListTooMany, ErrListTooLong or ErrListInvalid).
func applyPresenceReactTopics(ctx context.Context, chatID int64, raw string, by int64) presenceApplyResult {
	if _, err := presence.NormalizeTopics(raw); err != nil {
		return presenceApplyResult{Outcome: presenceInvalidValue, Err: err}
	}
	if err := presenceWrites.ReactTopics(ctx, chatID, raw, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving react_topics failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceBotNames stores the extra names the bot answers to (raw is a typed list; empty clears
// it), with the same refusals as applyPresenceReactTopics.
func applyPresenceBotNames(ctx context.Context, chatID int64, raw string, by int64) presenceApplyResult {
	if _, err := presence.NormalizeBotNames(raw); err != nil {
		return presenceApplyResult{Outcome: presenceInvalidValue, Err: err}
	}
	if err := presenceWrites.BotNames(ctx, chatID, raw, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving bot_names failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceChimeMode stores how often the bot speaks up unprompted (presence.ChimeModeOff to
// ChimeModeOften), rejecting any other value with zero database calls.
func applyPresenceChimeMode(ctx context.Context, chatID int64, mode int, by int64) presenceApplyResult {
	if !presence.ValidChimeMode(mode) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.ChimeMode(ctx, chatID, mode, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving chime_mode failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceTone stores the group's tone (presence.ToneDeadpan to ToneFormal), rejecting any other
// value with zero database calls.
func applyPresenceTone(ctx context.Context, chatID int64, tone int, by int64) presenceApplyResult {
	if !presence.ValidTone(tone) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.Tone(ctx, chatID, tone, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving tone failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceVoiceMatch toggles group voice matching for chatID and reads back the stored row.
func applyPresenceVoiceMatch(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	if err := presenceWrites.VoiceMatch(ctx, chatID, on, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving voice_match failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceChimeTopics stores the topics the bot speaks up about (raw is a typed list; empty
// clears it), with the same refusals as applyPresenceReactTopics.
func applyPresenceChimeTopics(ctx context.Context, chatID int64, raw string, by int64) presenceApplyResult {
	if _, err := presence.NormalizeTopics(raw); err != nil {
		return presenceApplyResult{Outcome: presenceInvalidValue, Err: err}
	}
	if err := presenceWrites.ChimeTopics(ctx, chatID, raw, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving chime_topics failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceCharacterCard stores the group's character card (raw is typed text; empty clears it). A
// card over presence.MaxCardRunes is an invalid value with nothing written and presence.ErrListTooLong as
// the returned Err.
func applyPresenceCharacterCard(ctx context.Context, chatID int64, raw string, by int64) presenceApplyResult {
	if _, err := presence.NormalizeCharacterCard(raw); err != nil {
		return presenceApplyResult{Outcome: presenceInvalidValue, Err: err}
	}
	if err := presenceWrites.CharacterCard(ctx, chatID, raw, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving character_card failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceAvoidPhrases changes the group's avoided phrases in one locked read, change and write
// (presence.ModifyAvoidPhrases), so two admins changing two entries at one moment never lose a change: mutate
// gets the stored list and returns the list to store, or false to leave it as it is. It returns the stored
// list and whether it wrote. An entry or a count that does not validate is the repository's error with
// nothing written.
func applyPresenceAvoidPhrases(ctx context.Context, chatID, by int64, mutate func([]presence.AvoidPhrase) ([]presence.AvoidPhrase, bool)) ([]presence.AvoidPhrase, bool, error) {
	list, written, err := presenceWrites.AvoidPhrases(ctx, chatID, by, mutate)
	if err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving avoid_phrases failed")
		return nil, false, err
	}
	return list, written, nil
}

// applyPresenceLoreEnabled toggles the group's shared lore for chatID and reads back the stored row.
func applyPresenceLoreEnabled(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceDataSwitch(ctx, chatID, on, by, "lore_enabled", presenceWrites.LoreEnabled, chatLoreDataClear)
}

// chatLoreDataClear is what the Lore switch owns: the lore and the slang suggestions waiting on it.
func chatLoreDataClear(ctx context.Context, chatID int64) error {
	if err := chatLoreClearChat(ctx, chatID); err != nil {
		return err
	}
	return chatSlangDeleteWaiting(ctx, chatID)
}

// applyPresenceSlangEnabled toggles group slang for chatID and reads back the stored row. It owns the waiting
// suggestions; the refused terms stay.
func applyPresenceSlangEnabled(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceDataSwitch(ctx, chatID, on, by, "slang_enabled", presenceWrites.SlangEnabled, chatSlangDeleteWaiting)
}

// applyPresenceSummariesEnabled toggles rolling topic summaries for chatID and reads back the stored row.
func applyPresenceSummariesEnabled(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceDataSwitch(ctx, chatID, on, by, "summaries_enabled", presenceWrites.SummariesEnabled, chatSummariesDeleteChat)
}

// applyPresenceFollowupsEnabled toggles dated follow-ups for chatID and reads back the stored row.
func applyPresenceFollowupsEnabled(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceDataSwitch(ctx, chatID, on, by, "followups_enabled", presenceWrites.FollowupsEnabled, chatFollowupsDeleteChat)
}

// applyPresencePlansEnabled toggles group plans for chatID and reads back the stored row. It owns the stored plans.
func applyPresencePlansEnabled(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceDataSwitch(ctx, chatID, on, by, "plans_enabled", presenceWrites.PlansEnabled,
		func(ctx context.Context, chatID int64) error {
			_, err := chatDaysDeletePlans(ctx, chatID)
			return err
		})
}

// applyPresenceRitualMemory toggles whether the morning line picks up a point of an earlier day.
func applyPresenceRitualMemory(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceSwitch(ctx, chatID, on, by, "ritual_memory", presenceWrites.RitualMemory)
}

// applyPresenceReactTranslate toggles the translate reaction command for chatID and reads back the stored row.
func applyPresenceReactTranslate(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceSwitch(ctx, chatID, on, by, "react_translate", presenceWrites.ReactTranslate)
}

// applyPresenceReactRemind toggles the remind reaction command for chatID and reads back the stored row. It owns
// the group's reminders: On deletes leftovers first and Off deletes them after the switch is written (Phase 39,
// through applyPresenceDataSwitch).
func applyPresenceReactRemind(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceDataSwitch(ctx, chatID, on, by, "react_remind", presenceWrites.ReactRemind, chatRemindersDeleteChat)
}

// applyPresenceReactHighlight toggles the highlight reaction command for chatID and reads back the stored row.
func applyPresenceReactHighlight(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceSwitch(ctx, chatID, on, by, "react_highlight", presenceWrites.ReactHighlight)
}

// applyPresenceMediaBanter toggles the sticker and GIF answers for chatID and reads back the stored row. Off keeps
// the stickers and GIFs the admins added.
func applyPresenceMediaBanter(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceSwitch(ctx, chatID, on, by, "media_banter", presenceWrites.MediaBanter)
}

// applyPresenceRitualMorning toggles the daily morning line for chatID and reads back the stored row.
func applyPresenceRitualMorning(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceSwitch(ctx, chatID, on, by, "ritual_morning", presenceWrites.RitualMorning)
}

// applyPresenceRitualNight toggles the daily night line for chatID and reads back the stored row.
func applyPresenceRitualNight(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceSwitch(ctx, chatID, on, by, "ritual_night", presenceWrites.RitualNight)
}

// applyPresenceActiveFloor toggles the 60s active-floor conversation window for chatID and reads back the stored row.
func applyPresenceActiveFloor(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceSwitch(ctx, chatID, on, by, "active_floor", presenceWrites.ActiveFloor)
}

// applyPresenceChimeMedia toggles vision-aware chime-ins for chatID and reads back the stored row.
func applyPresenceChimeMedia(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceSwitch(ctx, chatID, on, by, "chime_media", presenceWrites.ChimeMedia)
}

// applyPresenceChimeMediaDrop toggles optional [[MEDIA:<mood>]] sticker/GIF drops on chime-ins for chatID.
func applyPresenceChimeMediaDrop(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceSwitch(ctx, chatID, on, by, "chime_media_drop", presenceWrites.ChimeMediaDrop)
}

// applyPresenceRitualMorningHour stores the configured morning ritual hour (5..12) for chatID.
func applyPresenceRitualMorningHour(ctx context.Context, chatID int64, hour int, by int64) presenceApplyResult {
	if !presence.ValidRitualMorningHour(hour) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.RitualMorningHour(ctx, chatID, hour, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving ritual_morning_hour failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceRitualNightHour stores the configured night ritual hour (18..23) for chatID.
func applyPresenceRitualNightHour(ctx context.Context, chatID int64, hour int, by int64) presenceApplyResult {
	if !presence.ValidRitualNightHour(hour) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.RitualNightHour(ctx, chatID, hour, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving ritual_night_hour failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceRitualThreadID stores the dedicated ritual/digest forum thread ID (>= 0) for chatID.
func applyPresenceRitualThreadID(ctx context.Context, chatID, threadID, by int64) presenceApplyResult {
	if !presence.ValidRitualThreadID(threadID) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.RitualThreadID(ctx, chatID, threadID, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving ritual_thread_id failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceWeeklyDigest toggles Weekly Facility Digest for chatID and reads back the stored row.
func applyPresenceWeeklyDigest(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceSwitch(ctx, chatID, on, by, "weekly_digest", presenceWrites.WeeklyDigest)
}

// applyPresenceHolidaysEnabled toggles AI holiday greetings for chatID and reads back the stored row.
func applyPresenceHolidaysEnabled(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceSwitch(ctx, chatID, on, by, "holidays_enabled", presenceWrites.HolidaysEnabled)
}

// applyPresenceHolidayCountry stores the group's holiday country, a code of holidays.Countries.
func applyPresenceHolidayCountry(ctx context.Context, chatID int64, code string, by int64) presenceApplyResult {
	if !holidays.Valid(code) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.HolidayCountry(ctx, chatID, code, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving holiday_country failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceRoomMemoryEnabled toggles opt-in room-life memory capture (Phase 46) for chatID and reads back
// the stored row. Turning it off keeps every note already stored: the notes belong to the owner's Memories
// switch and the member's /forgetme, never to this admin switch.
func applyPresenceRoomMemoryEnabled(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceSwitch(ctx, chatID, on, by, "room_memory_enabled", presenceWrites.RoomMemoryEnabled)
}

// applyPresenceBirthdaysEnabled toggles birthday greetings for chatID and reads back the stored row. It owns the
// group's stored birthdays (month and day only): On deletes leftovers first and Off deletes them after the switch
// is written (Phase 47, through applyPresenceDataSwitch). It judges no person's rights; the settings page does.
func applyPresenceBirthdaysEnabled(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceDataSwitch(ctx, chatID, on, by, "birthdays_enabled", presenceWrites.BirthdaysEnabled, chatBirthdaysDeleteChat)
}

// applyPresenceBirthdayHour stores the local hour (6..12) at which birthdays are greeted for chatID. It owns no
// data and judges no person's rights.
func applyPresenceBirthdayHour(ctx context.Context, chatID int64, hour int, by int64) presenceApplyResult {
	if !presence.ValidBirthdayHour(hour) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.BirthdayHour(ctx, chatID, hour, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving birthday_hour failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceMilestonesEnabled toggles member-count milestone posts for chatID and reads back the stored row. It
// owns the group's high-water row: both On and Off delete it, so a re-enabled switch baselines silently (Phase 47).
// It judges no person's rights.
func applyPresenceMilestonesEnabled(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceDataSwitch(ctx, chatID, on, by, "milestones_enabled", presenceWrites.MilestonesEnabled, chatMilestonesDeleteChat)
}

// applyPresenceWelcomeBackEnabled toggles welcome-backs for chatID and reads back the stored row. It owns the
// group's per-member activity rows: On deletes leftovers first and Off deletes them after the switch is written
// (Phase 47). It judges no person's rights.
func applyPresenceWelcomeBackEnabled(ctx context.Context, chatID int64, on bool, by int64) presenceApplyResult {
	return applyPresenceDataSwitch(ctx, chatID, on, by, "welcome_back_enabled", presenceWrites.WelcomeBackEnabled, chatActivityDeleteChat)
}

// applyPresenceDigestWeekday stores the configured Weekly Facility Digest weekday (0..6) for chatID.
func applyPresenceDigestWeekday(ctx context.Context, chatID int64, weekday int, by int64) presenceApplyResult {
	if !presence.ValidDigestWeekday(weekday) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.DigestWeekday(ctx, chatID, weekday, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving digest_weekday failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceDigestHour stores the configured Weekly Facility Digest hour ({9,12,18,20,21}) for chatID.
func applyPresenceDigestHour(ctx context.Context, chatID int64, hour int, by int64) presenceApplyResult {
	if !presence.IsValidDigestHour(hour) {
		return presenceApplyResult{Outcome: presenceInvalidValue}
	}
	if err := presenceWrites.DigestHour(ctx, chatID, hour, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving digest_hour failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceSwitch writes an admin switch that owns no stored data and reads back the stored row. A failed
// write is presenceSaveFailed and logs the chat ID and the switch only.
func applyPresenceSwitch(
	ctx context.Context, chatID int64, on bool, by int64, name string,
	write func(context.Context, int64, bool, int64) error,
) presenceApplyResult {
	if err := write(ctx, chatID, on, by); err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "switch": name}).Warn("[Presence] saving a switch failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceDataSwitch writes an admin switch that owns stored data (lore, follow-ups, reminders) and
// keeps the data and the switch in step (Phase 38 retention). Turning it on clears leftovers first, so a
// writer that passed its checks just before an Off and wrote once afterwards can never resurface; nothing is
// written when the clear fails. Turning it off writes the switch first and then clears, so a failed clear
// still leaves the lane stopped. Every failure is presenceSaveFailed and logs the chat ID and the switch only.
func applyPresenceDataSwitch(
	ctx context.Context, chatID int64, on bool, by int64, name string,
	write func(context.Context, int64, bool, int64) error, wipe func(context.Context, int64) error,
) presenceApplyResult {
	fields := log.Fields{"chat_id": chatID, "switch": name}
	if on {
		if err := wipe(ctx, chatID); err != nil {
			log.WithFields(fields).Warn("[Presence] clearing the leftovers before turning a switch on failed")
			return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
		}
	}
	if err := write(ctx, chatID, on, by); err != nil {
		log.WithFields(fields).Warn("[Presence] saving a switch failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	if !on {
		if err := wipe(ctx, chatID); err != nil {
			log.WithFields(fields).Warn("[Presence] deleting the data after turning a switch off failed")
			return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
		}
	}
	return presenceReadBack(ctx, chatID)
}

// applyPresenceInspectEnabled toggles /inspect verdicts for chatID and reads back the stored row.
func applyPresenceInspectEnabled(ctx context.Context, chatID int64, enabled bool, by int64) presenceApplyResult {
	if err := presenceWrites.InspectEnabled(ctx, chatID, enabled, by); err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] saving inspect_enabled failed")
		return presenceApplyResult{Outcome: presenceSaveFailed, Err: err}
	}
	return presenceReadBack(ctx, chatID)
}

func presenceReadBack(ctx context.Context, chatID int64) presenceApplyResult {
	settings, err := presenceReadFresh(ctx, chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Warn("[Presence] reading back presence settings failed")
		return presenceApplyResult{Outcome: presenceApplied}
	}
	return presenceApplyResult{Outcome: presenceApplied, Settings: &settings}
}
