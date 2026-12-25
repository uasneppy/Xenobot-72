package modules

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// The conversation watcher (Phase 20). It answers only a message addressed to the bot (a mention
// of the bot, or a reply to a message the conversation feature itself sent) by an ordinary member
// of a group whose owner switched conversations on. It never calls a provider and never sends: it
// hands one job to the intake (chat_intake.go) and returns ext.ContinueGroups on every
// path, so it ends no update.

// chatWatchGroup is the handler group of the conversation watcher: after aispam (3),
// antiflood (4), locks (5, 6) and blacklists (7), so a message those delete is never
// answered, and after the late raid flood counter (12). The watcher handles no command, ends
// no update and ignores slash texts, so group 12 still sees every slash text no command took.
const chatWatchGroup = 13

// chatWatchTimeout bounds the watcher's reads (the reply check, the settings, the audience).
const chatWatchTimeout = 3 * time.Second

// chatStaleMessageAge bounds how old an incoming message may be and still enter an active-floor window.
var chatStaleMessageAge = 2 * time.Minute

// chatSettingsLookup reads a chat's conversation setting through the cache. A variable only so a
// test can make it fail.
var chatSettingsLookup = chatConvGet

// chatActiveFloorBurstScript atomically checks and increments the consecutive active-floor reply
// counter for (chatID, threadID), capping unaddressed turns at ARGV[1] per floor epoch.
var chatActiveFloorBurstScript = redis.NewScript(`
local n = tonumber(redis.call('GET', KEYS[1]) or '0') or 0
if n >= tonumber(ARGV[1]) then
	return 0
end
n = redis.call('INCR', KEYS[1])
redis.call('EXPIRE', KEYS[1], tonumber(ARGV[2]))
return 1
`)

// chatWatcher is the handler of group 13.
func (moduleStruct) chatWatcher(b *gotgbot.Bot, ctx *ext.Context) (result error) {
	result = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("chatWatcher", "Chat")
	chatWatch(b, ctx)
	return result
}

// chatWatch runs the watcher's checks, cheapest first, with no I/O before the message is known to
// be addressed to the bot or eligible for an open active-floor window.
func chatWatch(b *gotgbot.Bot, ctx *ext.Context) {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	if msg == nil || chat == nil || (chat.Type != "group" && chat.Type != "supergroup") {
		return
	}
	if raidFloodIsSlashText(msg) {
		return
	}
	userID, ok := raidFloodSenderCounts(b, ctx)
	if !ok || ctx.EffectiveSender.User.IsBot {
		return
	}
	if !presenceIsStaffGroupMemo(ctx, chat.Id) {
		lorebookCountChatMessage(context.Background(), chatRedisClient(), chat.Id, chatMessageThreadID(msg))
	}
	if chatPhraseWatch(b, ctx, userID) || chatBurstJoin(b, ctx, userID) {
		return
	}
	if addressed, _ := chatAddressed(b, msg); addressed {
		gate, provider, authority := chatAccept(b, chat.Id, userID)
		if gate != chatGateOpen || updateRemovedByModeration(ctx) {
			return
		}
		job := chatJobOf(b, msg, userID, provider)
		job.authority = authority
		chatOffer(job)
		return
	}
	if msg.ForwardOrigin == nil && chatAnyProviderConfigured() {
		if chatTryVocative(b, ctx, userID) {
			return
		}
		chatTryActiveFloor(b, ctx, userID)
	}
	// The chime-in and the reaction have independent gates: one message may get an emoji and a line.
	chatChimeWatch(b, ctx)
	chatReactWatch(b, ctx)
	// The rituals' note of a member's message (P39-16): only through the memo the reaction watcher filled, and only
	// while a ritual is on.
	showsUpSeenWatch(ctx, chat.Id)
	// Welcome-backs (P47-06): the throttled activity note of an unaddressed message, behind the admins' switch.
	communityActivityWatch(b, ctx, userID)
	// Ambient room-life memory (MEM-03): opt-in behind the owner's three switches and the admins' room switch.
	chatMemoryWatchRoom(b, ctx, userID)
}

// chatMemoryWatchRoom offers one unaddressed room message to the memory writer (MEM-03). It captures only when,
// checked cheapest first: the server can converse and is not draining; the message is not a forward, not taken
// by an active-floor turn (which offers itself), not one the group's moderation is removing (updateModerated) and
// holds at least chatMemoryRoomMinRunes of text; the group is
// no Staff Group (the memoised answer, which fails closed) and the admins' room switch is on (the update's
// memoised read, so a group with it off costs no read, Redis call or Telegram call of its own); the group is not
// locked down; the owner's Conversations, Message log and Memories switches are on with a configured provider;
// the provider's breaker is running; neither ambient cooldown runs; and the sender passes the group's AI audience
// (the one possible Telegram lookup, made last so a cooling member costs none). It never calls a provider and
// sends nothing: the capture is one job of the writer lane, joined to StopChat, and ends no update. A message
// the AI spam filter is judging is offered only after its verdict keeps it (moderationHold), and one the member
// requirements may delete (memberReqStartJob marks the update) is never offered.
func chatMemoryWatchRoom(b *gotgbot.Bot, ctx *ext.Context, userID int64) {
	msg, chat := ctx.EffectiveMessage, ctx.EffectiveChat
	text := strings.TrimSpace(chatMessageText(msg))
	if msg.ForwardOrigin != nil || utf8.RuneCountInString(text) < chatMemoryRoomMinRunes || !chatAnyProviderConfigured() || chatDraining.Load() {
		return
	}
	if taken, _ := ctx.Data[chatActiveFloorEnqueuedKey].(bool); taken || updateModerated(ctx) || presenceIsStaffGroupMemo(ctx, chat.Id) {
		return
	}
	pres, err := presenceSettingsOnce(ctx, chat.Id, chatWatchTimeout)
	if err != nil || !pres.RoomMemoryEnabled || presenceIsLockedDown(chat.Id) {
		return
	}
	client := chatRedisClient()
	readCtx, cancel := context.WithTimeout(context.Background(), chatWatchTimeout)
	defer cancel()
	conv, err := chatSettingsLookup(readCtx, chat.Id)
	if err != nil || !conv.Enabled || !conv.LogEnabled || !conv.MemoriesEnabled || !chatProviderConfigured(conv.Provider) ||
		chatBreaker(conv.Provider).isPaused(chat.Id, raidNow()) || chatMemoryRoomCooling(client, chat.Id, userID) ||
		!chatAudienceAllows(readCtx, b, conv.Audience, chat.Id, userID) {
		return
	}
	task := chatMemoryTask{
		chatID: chat.Id, userID: userID, messageID: msg.MessageId, threadID: chatMessageThreadID(msg), sentAt: msg.Date,
		provider: conv.Provider, message: text,
	}
	// A message the AI spam filter accepted for judgement may still be deleted by the verdict, long after this
	// update: park the capture on the filter's hold instead of offering it now, so the text reaches the provider
	// only once the verdict kept the message (Phase 46 review WR-01). The offer claims its cooldowns and takes its
	// queue slot only then, so a message that is dropped costs neither.
	deferModerated(ctx, func() { chatMemoryOfferRoom(client, task) })
}

func chatTryVocative(b *gotgbot.Bot, ctx *ext.Context, userID int64) bool {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	text := chatMessageText(msg)
	if text == "" || presenceIsStaffGroupMemo(ctx, chat.Id) {
		return false
	}
	pres, err := presenceSettingsOnce(ctx, chat.Id, chatWatchTimeout)
	if err != nil || !pres.VocativeEnabled {
		return false
	}
	stripped, isVocative := chatprompt.ParseVocativePrefix(text, b.FirstName, pres.BotNameList()...)
	if !isVocative {
		return false
	}
	gate, provider, authority := chatAccept(b, chat.Id, userID)
	if gate == chatGateOpen && !updateRemovedByModeration(ctx) {
		job := chatJobOf(b, msg, userID, provider)
		job.authority = authority
		stripped = strings.TrimSpace(stripped)
		job.hasText = stripped != ""
		if !job.hasText {
			stripped = chatMediaLabel(msg)
		}
		job.turn.Text = stripped
		chatOffer(job)
	}
	return true
}

func chatTryActiveFloor(b *gotgbot.Bot, ctx *ext.Context, userID int64) {
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	if chatIsStaleMessage(msg) || presenceIsStaffGroupMemo(ctx, chat.Id) {
		return
	}
	sideReply := chatReplyTargetsSomebodyElse(msg, b.Id, userID)
	if !sideReply && !chatMessageHasContent(msg) {
		return
	}
	pres, err := presenceSettingsOnce(ctx, chat.Id, chatWatchTimeout)
	if err != nil || !pres.ActiveFloor {
		return
	}
	client := chatRedisClient()
	threadID := chatMessageThreadID(msg)
	if !chatActiveFloorOpen(context.Background(), client, chat.Id, threadID) {
		return
	}
	if sideReply {
		chatClearActiveFloor(context.Background(), client, chat.Id, threadID)
		return
	}
	chatAdmitActiveFloor(b, ctx, client, msg, chat.Id, threadID, userID)
}

func chatAdmitActiveFloor(b *gotgbot.Bot, ctx *ext.Context, client *redis.Client, msg *gotgbot.Message, chatID, threadID, userID int64) {
	gate, provider, authority := chatAccept(b, chatID, userID)
	if gate != chatGateOpen || updateRemovedByModeration(ctx) || presenceHushed(chatID) || chatBreaker(provider).isPaused(chatID, raidNow()) {
		return
	}
	if !chatActiveFloorBudgetOpen(client, chatID, userID) {
		return
	}
	if !chatTakeActiveFloorBurst(client, chatID, threadID) {
		return
	}
	job := chatJobOf(b, msg, userID, provider)
	job.authority = authority
	job.activeFloor = true
	taken, own := chatOffer(job)
	if !own {
		// The floor counts turns: a line that joined another one's is none.
		chatReleaseActiveFloorBurst(client, chatID, threadID)
	}
	if !taken {
		return
	}
	if ctx.Data == nil {
		ctx.Data = map[string]any{}
	}
	ctx.Data[chatActiveFloorEnqueuedKey] = true
}

func chatMessageThreadID(msg *gotgbot.Message) int64 {
	if msg != nil && msg.IsTopicMessage {
		return msg.MessageThreadId
	}
	return 0
}

func chatIsStaleMessage(msg *gotgbot.Message) bool {
	return msg.Date > 0 && raidNow().Sub(time.Unix(msg.Date, 0)) > chatStaleMessageAge
}

func chatMessageHasContent(msg *gotgbot.Message) bool {
	if strings.TrimSpace(chatMessageText(msg)) != "" {
		return true
	}
	_, ok := chatExtractMediaRef(msg)
	return ok
}

func chatActiveFloorOpen(ctx context.Context, client *redis.Client, chatID, threadID int64) bool {
	if client == nil {
		return false
	}
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	n, err := client.Exists(rCtx, presenceActiveFloorKey(chatID, threadID)).Result()
	return err == nil && n > 0
}

func chatActiveFloorBudgetOpen(client *redis.Client, chatID, userID int64) bool {
	if client == nil {
		return false
	}
	lane := chatLaneBudget(chatID, userID, "b", chatUserHourlyBudget, chatChatHourlyBudget, chatGlobalHourlyBudget)
	steps := []struct {
		key   string
		limit int64
	}{
		{lane.userKey, lane.userLimit},
		{lane.chatKey, lane.chatLimit},
		{lane.globalKey, lane.globalLimit},
	}
	if lane.accountKey != "" {
		steps = append(steps, struct {
			key   string
			limit int64
		}{lane.accountKey, lane.accountLimit()})
	}
	rCtx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	pipe := client.Pipeline()
	cmds := make([]*redis.StringCmd, len(steps))
	for i, step := range steps {
		cmds[i] = pipe.Get(rCtx, step.key)
	}
	_, err := pipe.Exec(rCtx)
	if err != nil && err != redis.Nil {
		return false
	}
	for i, cmd := range cmds {
		val, getErr := cmd.Int64()
		if getErr == redis.Nil {
			continue
		}
		if getErr != nil || val >= steps[i].limit {
			return false
		}
	}
	return true
}

func chatTakeActiveFloorBurst(client *redis.Client, chatID, threadID int64) bool {
	if client == nil {
		return false
	}
	rCtx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	won, err := chatActiveFloorBurstScript.Run(rCtx, client, []string{
		presenceActiveFloorBurstKey(chatID, threadID),
	}, chatActiveFloorBurstLimit, int(chatActiveFloorTTL.Seconds())).Int()
	return err == nil && won == 1
}

func chatReleaseActiveFloorBurst(client *redis.Client, chatID, threadID int64) {
	if client == nil {
		return
	}
	rCtx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	_ = client.Decr(rCtx, presenceActiveFloorBurstKey(chatID, threadID)).Err()
}

// chatGate is what the group's settings and the server say about one addressed message.
type chatGate int

const (
	// chatGateOpen means the message gets a job.
	chatGateOpen chatGate = iota
	// chatGateOff means conversations are off in the group or cannot run on this server: /ask
	// answers chat_off_hint, a mention or a reply gets nothing.
	chatGateOff
	// chatGateSilent means no reply and no line: an unreadable setting, no Redis or an audience
	// the sender is not in.
	chatGateSilent
)

// chatAccept applies the checks after the address: the server can converse, the cached setting
// (an error answers nothing), the switch and its provider, Redis, and the audience.
func chatAccept(b *gotgbot.Bot, chatID, userID int64) (chatGate, string, chatTurnAuthority) {
	var none chatTurnAuthority
	if !chatAnyProviderConfigured() {
		return chatGateOff, "", none
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatWatchTimeout)
	defer cancel()
	settings, err := chatSettingsLookup(ctx, chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] the conversation setting could not be read, no reply")
		return chatGateSilent, "", none
	}
	if !settings.Enabled || !chatProviderConfigured(settings.Provider) {
		return chatGateOff, "", none
	}
	if chatRedisClient() == nil {
		return chatGateSilent, "", none
	}
	authority, allowed := chatResolveTurnAuthority(ctx, b, settings, chatID, userID)
	if !allowed {
		return chatGateSilent, "", none
	}
	return chatGateOpen, settings.Provider, authority
}

// chatAddressed reports whether the message is addressed to the bot: a mention (pure), else a
// reply to a message the conversation feature sent (one Redis read, only for a reply to the bot).
// It returns the Redis client when it had to read it.
func chatAddressed(b *gotgbot.Bot, msg *gotgbot.Message) (bool, *redis.Client) {
	if chatMentionsBot(b, msg) {
		return true, nil
	}
	reply := extraction.ReplyTarget(msg)
	if reply == nil || reply.From == nil || reply.From.Id != b.Id {
		return false, nil
	}
	client := chatRedisClient()
	if client == nil || !chatIsOwnMessage(client, msg.Chat.Id, reply.MessageId) {
		return false, nil
	}
	return true, client
}

// chatMentionsBot reports whether the message mentions the bot: an @username mention entity of
// the bot (compared without regard to case) or a text_mention of the bot, in the text or the
// caption. It is pure.
func chatMentionsBot(b *gotgbot.Bot, msg *gotgbot.Message) bool {
	username := strings.ToLower(b.Username)
	check := func(text string, entities []gotgbot.MessageEntity) bool {
		for _, entity := range entities {
			switch entity.Type {
			case "text_mention":
				if entity.User != nil && entity.User.Id == b.Id {
					return true
				}
			case "mention":
				if username == "" {
					continue
				}
				handle := strings.TrimPrefix(extractEntityText(text, entity.Offset, entity.Length), "@")
				if strings.ToLower(handle) == username {
					return true
				}
			}
		}
		return false
	}
	return check(msg.Text, msg.Entities) || check(msg.Caption, msg.CaptionEntities)
}

// chatMessageText is the text or the caption of a message.
func chatMessageText(msg *gotgbot.Message) string {
	if msg.Text != "" {
		return msg.Text
	}
	return msg.Caption
}

// chatJobOf builds the job of an addressed message: the speaker's first name, the text with the
// bot's mention removed, any downloadable image/sticker/file reference on the message or the
// message it replies to (no download runs here), and the quoted message: a member's, or one the
// conversation feature itself sent (never any other message of the bot).
func chatJobOf(b *gotgbot.Bot, msg *gotgbot.Message, userID int64, provider string) chatJob {
	text := strings.TrimSpace(chatprompt.StripMention(chatMessageText(msg), b.Username))
	hasText := text != ""
	if !hasText {
		text = chatMediaLabel(msg)
	}
	forwarded := chatForwardsOthers(msg, userID)
	if forwarded && text != "" {
		text = chatForwardedMark + " " + text
	}
	banterKind := showsUpBanterKindOf(b, msg)
	banterEmoji := ""
	if banterKind == showsUpBanterSticker && msg.Sticker != nil {
		banterEmoji = msg.Sticker.Emoji
	}
	job := chatJob{
		bot:         b,
		chatID:      msg.Chat.Id,
		chatTitle:   msg.Chat.Title,
		userID:      userID,
		messageID:   msg.MessageId,
		sentAt:      msg.Date,
		threadID:    chatMessageThreadID(msg),
		provider:    provider,
		hasText:     hasText,
		banterKind:  banterKind,
		banterEmoji: banterEmoji,
		aside:       chatReplyTargetsSomebodyElse(msg, b.Id, userID),
		albumID:     msg.MediaGroupId,
		forwarded:   forwarded,
		turn: chatprompt.Turn{
			Name: msg.From.FirstName,
			Text: text,
		},
	}
	chatAppendMessageMedia(&job, msg, provider)
	job.ownMedia, job.ownAudio = len(job.media), job.audioSeen
	if reply := extraction.ReplyTarget(msg); reply != nil {
		chatPopulateQuoted(b, &job, reply, provider)
		chatPopulateQuotedPart(&job, msg.Quote)
	} else if msg.ExternalReply != nil && msg.Quote != nil {
		chatPopulateExternalQuote(&job, msg)
	}
	return job
}

// chatForwardsOthers reports whether the message forwards anything but its sender's own words.
func chatForwardsOthers(msg *gotgbot.Message, userID int64) bool {
	if msg.ForwardOrigin == nil {
		return false
	}
	author := msg.ForwardOrigin.MergeMessageOrigin().SenderUser
	return author == nil || author.Id != userID
}

// chatPopulateQuotedPart adds the piece of the quoted message the speaker selected. A quote the server added by
// itself points at nothing, and neither does a selection of the whole message.
func chatPopulateQuotedPart(job *chatJob, quote *gotgbot.TextQuote) {
	if job.quoted == nil || quote == nil || !quote.IsManual {
		return
	}
	part := chatprompt.Clean(quote.Text, chatprompt.MaxQuotedRunes)
	if part == "" || part == chatprompt.Clean(job.quoted.Text, chatprompt.MaxQuotedRunes) {
		return
	}
	// The bot's own words are checked as in chatPopulateBotQuote: what is past the shown start of the message was not.
	if job.quotedFromBot && (lexguard.Check(part).Blocked || chatDraftShown(part)) {
		return
	}
	job.quoted.Part = part
}

// chatPopulateExternalQuote quotes what the speaker replies to in another chat or topic: Telegram sends the quoted
// text only, and of the source the bot shows nothing but the chat's title.
func chatPopulateExternalQuote(job *chatJob, msg *gotgbot.Message) {
	if text := strings.TrimSpace(msg.Quote.Text); text != "" {
		job.quoted = &chatprompt.Turn{Name: externalReplyTitle(msg.ExternalReply), Text: text, Elsewhere: true}
	}
}

func chatAppendMessageMedia(job *chatJob, msg *gotgbot.Message, provider string) {
	if chatMessageHasAudio(msg) {
		job.audioSeen++
	}
	if ref, ok := chatExtractMediaRef(msg); ok && chatRefSendable(ref, provider) {
		job.media = append(job.media, ref)
	}
}

func chatPopulateQuoted(b *gotgbot.Bot, job *chatJob, reply *gotgbot.Message, provider string) {
	job.quotedMessageID = reply.MessageId
	if reply.From == nil || reply.From.Id != b.Id {
		chatPopulateMemberQuote(job, reply, provider)
		return
	}
	// Only a message of the conversation feature (:mine) is context for the provider. Any other message of
	// the bot (/id, /info, a welcome, a note, a moderation notice) can carry IDs, usernames or admin-typed
	// text and is never quoted, and none of its media is attached.
	// A translation relays a member's text and is quoted as such (WR-02).
	own, relay := chatOwnMessageKind(chatRedisClient(), job.chatID, reply.MessageId)
	switch {
	case !own:
		job.quotedMessageID = 0
	case relay:
		chatPopulateRelayQuote(job, reply)
	default:
		chatPopulateBotQuote(job, reply, provider)
	}
}

// chatPopulateRelayQuote quotes a message of the feature that only relays a member's own text (a 🤓
// translation) as member text under a neutral name, never as the bot's own words and with no media of
// its own.
func chatPopulateRelayQuote(job *chatJob, reply *gotgbot.Message) {
	text := chatprompt.Clean(strings.TrimSpace(chatMessageText(reply)), chatprompt.MaxQuotedRunes)
	if text == "" || lexguard.Check(text).Blocked {
		return
	}
	job.quoted = &chatprompt.Turn{Name: chatRelayQuoteName, Text: text}
}

// chatRelayQuoteName labels a quoted translation, which is a member's text and not the bot's reply.
const chatRelayQuoteName = "Translation"

func chatPopulateMemberQuote(job *chatJob, reply *gotgbot.Message, provider string) {
	quotedText := strings.TrimSpace(chatMessageText(reply))
	if quotedText == "" {
		quotedText = chatMediaLabel(reply)
	}
	quoted := chatprompt.Turn{Text: quotedText}
	if reply.From != nil {
		quoted.Name = reply.From.FirstName
		job.quotedUserID = reply.From.Id
		job.quotedForwarded = chatForwardsOthers(reply, reply.From.Id) && !helpers.IsAutomaticForward(reply)
	}
	if strings.TrimSpace(quoted.Text) != "" {
		job.quoted = &quoted
	}
	chatAppendMessageMedia(job, reply, provider)
}

func chatPopulateBotQuote(job *chatJob, reply *gotgbot.Message, provider string) {
	job.quotedFromBot = true
	quotedText := strings.TrimSpace(chatMessageText(reply))
	if quotedText == "" && reply.Poll != nil {
		if q := strings.TrimSpace(reply.Poll.Question); q != "" {
			quotedText = "[Poll] " + q
		}
	}
	if quotedText == "" {
		quotedText = chatMediaLabel(reply)
	}
	quotedText = chatprompt.Clean(quotedText, chatprompt.MaxQuotedRunes)
	// A leaked planning draft is never shown as the bot's earlier reply (the history readers leave it out too).
	if quotedText != "" && (lexguard.Check(quotedText).Blocked || chatDraftShown(quotedText)) {
		quotedText = ""
	}
	if quotedText != "" {
		quoted := chatprompt.Turn{Bot: true, Text: quotedText}
		job.quoted = &quoted
	}
	if len(job.media) == 0 && job.audioSeen == 0 {
		chatAppendMessageMedia(job, reply, provider)
	}
}

// chatRefSendable reports whether the provider receives the ref's file. Only audio depends on the
// provider (chatProviderSupportsAudio): a deaf provider's job carries no audio ref at all, so the
// worker downloads nothing for it and the request says the audio is not available.
func chatRefSendable(ref chatMediaRef, provider string) bool {
	return ref.Kind != chatMediaAudio || chatProviderSupportsAudio(provider)
}

// chatIsOwnMessage reports whether messageID is one the conversation feature sent in the chat. A
// Redis error is "no".
func chatIsOwnMessage(client *redis.Client, chatID, messageID int64) bool {
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	_, err := client.ZScore(ctx, chatMineKey(chatID), strconv.FormatInt(messageID, 10)).Result()
	return err == nil
}
