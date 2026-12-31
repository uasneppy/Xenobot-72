package modules

import (
	"context"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// chatProviders is the order the providers are offered in.
var chatProviders = []string{chatconv.ProviderAnthropic, chatconv.ProviderGoogle, chatconv.ProviderFeatherless}

// chatProviderConfigured reports whether this server can run conversations on provider: the
// ENABLE_CHAT switch is on and the provider's credentials (and explicit model for Featherless)
// are set. It reads config.AppConfig only, so it makes no network call.
func chatProviderConfigured(provider string) bool {
	cfg := config.AppConfig
	if cfg == nil || !cfg.EnableChat {
		return false
	}
	switch provider {
	case chatconv.ProviderAnthropic:
		return cfg.AnthropicAPIKey != ""
	case chatconv.ProviderGoogle:
		return cfg.GeminiAPIKey != ""
	case chatconv.ProviderFeatherless:
		return cfg.FeatherlessAPIKey != "" && cfg.ChatFeatherlessModel != ""
	}
	return false
}

// chatGroupAllowed reports whether the server lets conversations run in the chat (CHAT_ALLOWED_GROUPS).
func chatGroupAllowed(chatID int64) bool {
	cfg := config.AppConfig
	return cfg == nil || cfg.ChatAllowedGroups == nil || slices.Contains(cfg.ChatAllowedGroups, chatID)
}

// chatConvGet and chatConvGetFresh read a chat's conversation setting for everything that runs on it. In a
// group the server does not allow, every switch reads off, whatever its owner stored. The settings pages
// read the stored row itself.
func chatConvGet(ctx context.Context, chatID int64) (chatconv.Settings, error) {
	settings, err := chatconv.Get(ctx, chatID)
	return chatOffUnlessAllowed(chatID, settings), err
}

func chatConvGetFresh(ctx context.Context, chatID int64) (chatconv.Settings, error) {
	settings, err := chatconv.GetFresh(ctx, chatID)
	return chatOffUnlessAllowed(chatID, settings), err
}

func chatOffUnlessAllowed(chatID int64, settings chatconv.Settings) chatconv.Settings {
	if !chatGroupAllowed(chatID) {
		settings.Enabled, settings.LogEnabled, settings.MemoriesEnabled = false, false, false
		settings.RecallEnabled, settings.CaptionsEnabled = false, false
		settings.DaysEnabled, settings.WebSearchEnabled = false, false
	}
	return settings
}

// chatAnyProviderConfigured reports whether this server can run conversations at all.
func chatAnyProviderConfigured() bool {
	for _, provider := range chatProviders {
		if chatProviderConfigured(provider) {
			return true
		}
	}
	return false
}

// chatProviderName is the provider's name as the page and the data notice show it. Brand
// names are not translated.
func chatProviderName(provider string) string {
	switch provider {
	case chatconv.ProviderGoogle:
		return "Google (Gemini)"
	case chatconv.ProviderFeatherless:
		return "Featherless AI"
	default:
		return "Anthropic (Claude)"
	}
}

// chatProviderShortName is the provider's name on the Main line.
func chatProviderShortName(provider string) string {
	switch provider {
	case chatconv.ProviderGoogle:
		return "Google"
	case chatconv.ProviderFeatherless:
		return "Featherless"
	default:
		return "Anthropic"
	}
}

// chatKeyPrefix is the family of every conversation key in Redis. It sits outside the
// xenobot:cache: prefix, so CLEAR_CACHE_ON_STARTUP keeps it.
const chatKeyPrefix = "xenobot:chat:"

// chatHistoryKey is a chat's rolling transcript (the chat ID is a hash tag).
func chatHistoryKey(chatID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:h"
}

// chatHistoryThreadKey returns the rolling transcript key for a specific thread inside a chat:
// threadID <= 0 uses the General/non-topic key :h; threadID > 0 isolates under :h:<threadID>.
func chatHistoryThreadKey(chatID, threadID int64) string {
	if threadID <= 0 {
		return chatHistoryKey(chatID)
	}
	return chatHistoryKey(chatID) + ":" + strconv.FormatInt(threadID, 10)
}

// chatHistoryThreadsKey tracks active topic thread IDs that hold a topic-isolated transcript,
// sharing the {<chatID>} hash tag so chatWipeMemory can delete all keys in one slot call.
func chatHistoryThreadsKey(chatID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:ht"
}

// chatRebootKey holds a topic's /reboot note: the command's message ID, up to which the bot's own turns of
// that transcript are left out. It lives at least as long as the transcript (see chatRememberReboot).
func chatRebootKey(chatID, threadID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:reboot:" + strconv.FormatInt(max(threadID, 0), 10)
}

// chatMineKey is the set of message IDs the conversation feature sent in a chat.
func chatMineKey(chatID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:mine"
}

// chatRelayKey is the subset of the feature's own message IDs that only relay a member's text (🤓
// translations), so a quote of one is shown as member text and not as the bot's own earlier reply.
func chatRelayKey(chatID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:relay"
}

// chatLogKey is a chat's rolling message log, the newest messages of its members (the chat ID is a
// hash tag). It is written only while the owner's Message log switch is on and deleted when it is
// turned off.
func chatLogKey(chatID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:log"
}

// chatNoRedisLogged makes the no-Redis line appear once per process.
var chatNoRedisLogged atomic.Bool

// chatRedisClient returns the Redis client, or nil without Redis, in which case conversations
// are inert on this replica. The first call without Redis logs one line. It is a variable only
// so a test can swap it.
var chatRedisClient = func() *redis.Client {
	if cache.IsRedisAvailable() {
		if client := cache.GetRedisClient(); client != nil {
			return client
		}
	}
	if chatNoRedisLogged.CompareAndSwap(false, true) {
		log.Info("[Chat] Redis is not available, so conversations are off on this replica")
	}
	return nil
}

// chatWipeTimeout bounds the transcript wipe after an Off write.
const chatWipeTimeout = 2 * time.Second

// chatConvWrites stores the conversation setting. Its fields are variables only so a test can
// make a write fail.
var chatConvWrites = struct {
	Enabled  func(ctx context.Context, chatID int64, enabled bool, by int64) error
	Provider func(ctx context.Context, chatID int64, provider string, by int64) error
	Audience func(ctx context.Context, chatID int64, audience int, by int64) error
	// LogEnabled writes the Message log switch.
	LogEnabled func(ctx context.Context, chatID int64, on bool, by int64) error
	// JudgeTo writes the default destination of a /judge verdict.
	JudgeTo func(ctx context.Context, chatID int64, to int, by int64) error
	// MemoriesEnabled writes the per-member memories switch.
	MemoriesEnabled func(ctx context.Context, chatID int64, on bool, by int64) error
	// TrustLevel writes whose instructions the bot follows.
	TrustLevel func(ctx context.Context, chatID int64, level int, by int64) error
	// RecallEnabled writes the Long-term recall switch.
	RecallEnabled func(ctx context.Context, chatID int64, on bool, by int64) error
	// CaptionsEnabled writes the Describe pictures switch.
	CaptionsEnabled func(ctx context.Context, chatID int64, on bool, by int64) error
	// Days writes the Daily memory switch and the writer the owner agreed to.
	Days func(ctx context.Context, chatID int64, on bool, writer string, by int64) error
	// WebSearchEnabled writes the Web search switch.
	WebSearchEnabled func(ctx context.Context, chatID int64, on bool, by int64) error
}{
	Enabled:  chatconv.SetEnabled,
	Provider: chatconv.SetProvider,
	Audience: chatconv.SetAudience,

	LogEnabled:      chatconv.SetLogEnabled,
	JudgeTo:         chatconv.SetJudgeTo,
	MemoriesEnabled: chatconv.SetMemoriesEnabled,
	TrustLevel:      chatconv.SetTrustLevel,
	RecallEnabled:   chatconv.SetRecallEnabled,
	CaptionsEnabled: chatconv.SetCaptionsEnabled,
	Days:            chatconv.SetDays,

	WebSearchEnabled: chatconv.SetWebSearchEnabled,
}

// chatNotesDeleteChat deletes every member's notes of a chat; a variable only so a test can make the
// delete fail.
var chatNotesDeleteChat = membermem.DeleteChat

// chatLoreDeleteChat deletes a chat's group lore, chatFollowupsDeleteChat every follow-up of a chat and
// chatFollowupsDeleteMember and chatFollowupsDeleteMessage those of one member or one message; variables only so a
// test can make a delete fail.
var (
	chatLoreDeleteChat         = grouplore.DeleteChat
	chatFollowupsDeleteChat    = followup.DeleteChat
	chatFollowupsDeleteMember  = followup.DeleteMember
	chatFollowupsDeleteMessage = followup.DeleteMessage
)

// chatConvRead reads the setting back after a write; a variable so a test can make it fail.
var chatConvRead = chatconv.GetFresh

// chatApplyOutcome is what an apply function did.
type chatApplyOutcome int

const (
	// chatApplied means the setting holds the requested value.
	chatApplied chatApplyOutcome = iota
	// chatInvalidValue means the value is not a stored one; nothing was written.
	chatInvalidValue
	// chatSaveFailed means the write failed; the stored value is unchanged.
	chatSaveFailed
	// chatNoWriter means no provider on this server could write the daily memory; nothing was written.
	chatNoWriter
)

// chatApplyResult is the typed result of an apply function. Settings is the row read back
// after a write, or nil when the read-back failed (the write still landed) or nothing was
// written.
type chatApplyResult struct {
	Outcome  chatApplyOutcome
	Settings *chatconv.Settings
	Err      error
}

// applyChatEnabled switches conversations on or off for a chat. It judges no person's rights:
// the settings page does that before it calls. Turning conversations off also deletes the
// chat's transcript and the set of the feature's own message IDs, so nothing members said to
// the bot outlives the switch. As with the other two switches the daily memory depends on, Off also
// turns Daily memory off and deletes it.
func applyChatEnabled(ctx context.Context, chatID int64, enabled bool, by int64) (result chatApplyResult) {
	if err := chatConvWrites.Enabled(ctx, chatID, enabled, by); err != nil {
		log.Warnf("[Chat] saving the on/off switch of chat %d failed: %v", chatID, err)
		return chatApplyResult{Outcome: chatSaveFailed, Err: err}
	}
	if !enabled {
		defer chatDaysAfterOff(ctx, chatID, by, &result)
		chatWipeMemory(chatID)
		// Member notes exist only while conversations are on: they go with the switch.
		if err := chatNotesDeleteChat(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the member notes of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
		// The follow-ups and the group lore go with the switch too (Phase 38): nothing the feature kept
		// about the group or its members outlives conversations being turned off.
		if err := chatFollowupsDeleteChat(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the follow-ups of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
		if err := chatLoreDeleteChat(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the lore of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
		if err := chatSlangDeleteWaiting(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the slang suggestions of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
		if err := chatSummariesDeleteChat(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the topic summaries of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
		if err := chatRecallDeleteChat(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the recall chunks of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
		if err := chatKBDeleteChat(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the knowledge documents of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
	}
	return chatReadBack(ctx, chatID)
}

// applyChatProvider stores the provider a chat's conversations ask.
func applyChatProvider(ctx context.Context, chatID int64, provider string, by int64) chatApplyResult {
	if !chatconv.ValidProvider(provider) {
		return chatApplyResult{Outcome: chatInvalidValue}
	}
	if err := chatConvWrites.Provider(ctx, chatID, provider, by); err != nil {
		log.Warnf("[Chat] saving the provider of chat %d failed: %v", chatID, err)
		return chatApplyResult{Outcome: chatSaveFailed, Err: err}
	}
	return chatReadBack(ctx, chatID)
}

// applyChatAudience stores who may use the AI features in a chat.
func applyChatAudience(ctx context.Context, chatID int64, audience int, by int64) chatApplyResult {
	if !chatconv.ValidAudience(audience) {
		return chatApplyResult{Outcome: chatInvalidValue}
	}
	if err := chatConvWrites.Audience(ctx, chatID, audience, by); err != nil {
		log.Warnf("[Chat] saving the audience of chat %d failed: %v", chatID, err)
		return chatApplyResult{Outcome: chatSaveFailed, Err: err}
	}
	return chatReadBack(ctx, chatID)
}

// applyChatTrustLevel stores whose instructions the bot follows in a chat: chatconv.TrustAdminsOwner
// or TrustOwnerOnly. It judges no person's rights.
func applyChatTrustLevel(ctx context.Context, chatID int64, level int, by int64) chatApplyResult {
	if !chatconv.ValidTrustLevel(level) {
		return chatApplyResult{Outcome: chatInvalidValue}
	}
	if err := chatConvWrites.TrustLevel(ctx, chatID, level, by); err != nil {
		log.Warnf("[Chat] saving the trust level of chat %d failed: %v", chatID, err)
		return chatApplyResult{Outcome: chatSaveFailed, Err: err}
	}
	return chatReadBack(ctx, chatID)
}

// applyChatWebSearch stores whether conversation replies may search the web. It judges no person's
// rights.
func applyChatWebSearch(ctx context.Context, chatID int64, on bool, by int64) chatApplyResult {
	if err := chatConvWrites.WebSearchEnabled(ctx, chatID, on, by); err != nil {
		log.Warnf("[Chat] saving the web search switch of chat %d failed: %v", chatID, err)
		return chatApplyResult{Outcome: chatSaveFailed, Err: err}
	}
	return chatReadBack(ctx, chatID)
}

// applyChatJudgeTo stores where a chat's /judge verdict goes by default: chatconv.JudgeToGroup,
// JudgeToPrivate or JudgeToStaff. It judges no person's rights.
func applyChatJudgeTo(ctx context.Context, chatID int64, to int, by int64) chatApplyResult {
	if !chatconv.ValidJudgeTo(to) {
		return chatApplyResult{Outcome: chatInvalidValue}
	}
	if err := chatConvWrites.JudgeTo(ctx, chatID, to, by); err != nil {
		log.Warnf("[Chat] saving the judge destination of chat %d failed: %v", chatID, err)
		return chatApplyResult{Outcome: chatSaveFailed, Err: err}
	}
	return chatReadBack(ctx, chatID)
}

// applyChatLog switches a chat's Message log on or off. It judges no person's rights. Turning it
// off deletes the stored log at once; turning it on deletes nothing. The group lore is built from the log,
// so Off deletes it too (Phase 38): a failed lore delete is a failed save, so the owner is told and presses
// Off again (Off could not fail after its write before).
func applyChatLog(ctx context.Context, chatID int64, on bool, by int64) (result chatApplyResult) {
	if err := chatConvWrites.LogEnabled(ctx, chatID, on, by); err != nil {
		log.Warnf("[Chat] saving the message log switch of chat %d failed: %v", chatID, err)
		return chatApplyResult{Outcome: chatSaveFailed, Err: err}
	}
	if !on {
		defer chatDaysAfterOff(ctx, chatID, by, &result)
		chatWipeLog(chatID)
		if err := chatLoreDeleteChat(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the lore of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
		if err := chatSlangDeleteWaiting(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the slang suggestions of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
		if err := chatSummariesDeleteChat(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the topic summaries of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
		if err := chatRecallDeleteChat(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the recall chunks of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
	}
	return chatReadBack(ctx, chatID)
}

// applyChatMemories switches a chat's per-member memories on or off. It judges no person's rights.
// Turning it off deletes every member's notes and follow-ups of the chat at once (a failed delete is a
// failed save, so the owner is told and presses Off again); turning it on deletes nothing.
func applyChatMemories(ctx context.Context, chatID int64, on bool, by int64) (result chatApplyResult) {
	if err := chatConvWrites.MemoriesEnabled(ctx, chatID, on, by); err != nil {
		log.Warnf("[Chat] saving the memories switch of chat %d failed: %v", chatID, err)
		return chatApplyResult{Outcome: chatSaveFailed, Err: err}
	}
	if !on {
		defer chatDaysAfterOff(ctx, chatID, by, &result)
		if err := chatNotesDeleteChat(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the member notes of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
		if err := chatFollowupsDeleteChat(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the follow-ups of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
	}
	return chatReadBack(ctx, chatID)
}

// applyChatRecall switches a chat's long-term recall on or off. It judges no person's rights.
// Turning it off deletes the chat's recall chunks at once (a failed delete is a failed save,
// so the owner is told and presses Off again); turning it on deletes nothing. Knowledge
// documents stay: they are admin text, deleted by Conversations Off or the Knowledge page.
func applyChatRecall(ctx context.Context, chatID int64, on bool, by int64) chatApplyResult {
	if err := chatConvWrites.RecallEnabled(ctx, chatID, on, by); err != nil {
		log.Warnf("[Chat] saving the recall switch of chat %d failed: %v", chatID, err)
		return chatApplyResult{Outcome: chatSaveFailed, Err: err}
	}
	if !on {
		if err := chatRecallDeleteChat(ctx, chatID); err != nil {
			log.Warnf("[Chat] deleting the recall chunks of chat %d failed: %v", chatID, err)
			return chatApplyResult{Outcome: chatSaveFailed, Err: err}
		}
	}
	return chatReadBack(ctx, chatID)
}

// applyChatCaptions switches a chat's picture descriptions on or off. It judges no person's
// rights. Turning it off deletes nothing: descriptions already written into the log ring
// expire with it.
func applyChatCaptions(ctx context.Context, chatID int64, on bool, by int64) chatApplyResult {
	if err := chatConvWrites.CaptionsEnabled(ctx, chatID, on, by); err != nil {
		log.Warnf("[Chat] saving the picture descriptions switch of chat %d failed: %v", chatID, err)
		return chatApplyResult{Outcome: chatSaveFailed, Err: err}
	}
	return chatReadBack(ctx, chatID)
}

func chatReadBack(ctx context.Context, chatID int64) chatApplyResult {
	settings, err := chatConvRead(ctx, chatID)
	if err != nil {
		log.Warnf("[Chat] reading back the setting of chat %d failed: %v", chatID, err)
		return chatApplyResult{Outcome: chatApplied}
	}
	return chatApplyResult{Outcome: chatApplied, Settings: &settings}
}

// chatWipeMemory deletes a chat's General and topic transcripts, its tracked topic set, and its
// set of the feature's message IDs. It is best effort: without Redis there is nothing to delete,
// and a failed delete leaves keys that expire within two/three hours (transcripts/topic set) and a
// day (the ID set).
func chatWipeMemory(chatID int64) {
	client := chatRedisClient()
	if client == nil {
		return
	}
	keys := []string{
		chatHistoryKey(chatID),
		chatMineKey(chatID),
		chatRelayKey(chatID),
		chatHistoryThreadsKey(chatID),
		chatRebootKey(chatID, 0),
		presenceActiveFloorKey(chatID, 0),
		presenceActiveFloorBurstKey(chatID, 0),
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	tids, err := client.SMembers(ctx, chatHistoryThreadsKey(chatID)).Result()
	cancel()
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] reading topic history set failed: %s", chatRedisErrClass(err))
	} else {
		for _, s := range tids {
			if tid, parseErr := strconv.ParseInt(s, 10, 64); parseErr == nil && tid > 0 {
				keys = append(keys,
					chatHistoryThreadKey(chatID, tid),
					chatRebootKey(chatID, tid),
					presenceActiveFloorKey(chatID, tid),
					presenceActiveFloorBurstKey(chatID, tid),
				)
			}
		}
	}
	chatWipeKeys(chatID, "conversation memory", keys...)
	chatLoreWipe(context.Background(), chatID)
}

// chatWipeLog deletes a chat's message log and best-effort clears lore gate keys. It is best effort:
// without Redis there is nothing to delete, and a failed delete leaves keys that expire after their idle time.
func chatWipeLog(chatID int64) {
	chatWipeKeys(chatID, "message log", chatLogKey(chatID))
	chatLoreWipe(context.Background(), chatID)
}

func chatWipeKeys(chatID int64, what string, keys ...string) {
	client := chatRedisClient()
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatWipeTimeout)
	defer cancel()
	if err := client.Del(ctx, keys...).Err(); err != nil {
		log.Warnf("[Chat] deleting the %s of chat %d failed: %v", what, chatID, err)
	}
}
