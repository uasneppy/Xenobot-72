package modules

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// The intake of a conversation, between the watcher and the workers (phases 57-60). People write one thought
// in several messages, so a message to the bot opens a burst for its member and topic, their next messages join
// it, and one request answers them all. A topic is answered one message at a time, so the second answer knows
// the first, and a message that meets the member's cooldown waits for it. Everything here is in memory on one
// replica and bounded; open bursts and waiting jobs are counted in chatJobs and dropped by StopChat.

var (
	// chatBurstWait is how long the bot waits for the member's next message, chatBurstMaxWait how long it waits
	// in all and chatBurstMaxMessages how many messages one burst joins. Chosen by the author, not measured.
	// Variables only so a test can change them; a wait of 0 answers every message on its own.
	chatBurstWait        = 2 * time.Second
	chatBurstMaxWait     = 6 * time.Second
	chatBurstMaxMessages = 5
	// chatBurstMaxOpen bounds the open bursts of a replica: beyond it a message is answered without waiting for
	// more. Chosen by the author, not measured.
	chatBurstMaxOpen = 128
	// chatTopicWaitMax is how many jobs wait while their topic is being answered; one more is shed. Chosen by
	// the author, not measured.
	chatTopicWaitMax = 4
	// chatCooldownTries is how often one message waits out the member's cooldown before it is shed (another
	// message of theirs, in another topic, can take the cooldown first). Chosen by the author, not measured.
	chatCooldownTries = 3
	// chatPassedFor is how long a message that found no open burst can still join the one opened by the message
	// before it, and chatPassedMax for how many members that is kept. Chosen by the author, not measured.
	chatPassedFor = time.Second
	chatPassedMax = 256
	// chatTakenFor is how long the intake knows a message it took, and chatTakenMax of how many. Chosen by the
	// author, not measured.
	chatTakenFor = time.Minute
	chatTakenMax = 4096
)

// chatBurstJoiner stands between two messages of a burst: a turn is one line of the prompt.
const chatBurstJoiner = " / "

// chatForwardedMark stands before a text the member forwarded, so it is not read as their own words.
const chatForwardedMark = "[forwarded, somebody else's words]"

// chatWithoutForwardedMark is a text as it is searched: the mark is for the reader and says nothing itself.
func chatWithoutForwardedMark(text string) string {
	return strings.ReplaceAll(text, chatForwardedMark+" ", "")
}

// chatTopic is a forum topic, or a chat outside its topics.
type chatTopic struct{ chatID, threadID int64 }

// chatBurstKey names the burst of one member in one topic.
type chatBurstKey struct {
	chatTopic
	userID int64
}

func (job *chatJob) topic() chatTopic { return chatTopic{job.chatID, job.threadID} }

func (job *chatJob) burstKey() chatBurstKey { return chatBurstKey{job.topic(), job.userID} }

// messages is how many messages the job answers.
func (job *chatJob) messages() int { return len(job.joinedIDs) + 1 }

// split is the messages the job answers, each as a job of its own.
func (job *chatJob) split() []chatJob {
	if len(job.parts) == 0 {
		return []chatJob{*job}
	}
	parts := slices.Clone(job.parts)
	for i := range parts {
		parts[i].cooldownTries = job.cooldownTries
	}
	return parts
}

// messageIDs is the IDs of every message the job answers, the one the reply goes to last.
func (job *chatJob) messageIDs() []int64 { return append(slices.Clone(job.joinedIDs), job.messageID) }

// chatBurst is one member's messages waiting to be answered together. Its fields are guarded by chatIntake.mu.
type chatBurst struct {
	parts  []chatJob
	opened time.Time
	// hold is the end of the member's cooldown, before which the burst is not answered (zero for none).
	hold  time.Time
	due   time.Time
	timer *time.Timer
	// typed is when "typing" was last shown for the burst.
	typed time.Time
}

// messages is how many messages the burst holds. An album is one message, however many pictures it has.
func (b *chatBurst) messages() int {
	n := 0
	for i := range b.parts {
		if part := &b.parts[i]; !chatHasAlbum(b.parts[:i], part.albumID) {
			n += part.messages()
		}
	}
	return n
}

// takes reports whether one more message joins: a full burst still takes the rest of an album it holds, and
// everything while it waits for the member's cooldown, because it cannot be answered before.
func (b *chatBurst) takes(albumID string, now time.Time) bool {
	return b.messages() < chatBurstMaxMessages || b.hold.After(now) || chatHasAlbum(b.parts, albumID)
}

// chatHasAlbum reports whether one of the parts is a picture of the album.
func chatHasAlbum(parts []chatJob, albumID string) bool {
	return albumID != "" && slices.ContainsFunc(parts, func(p chatJob) bool { return p.albumID == albumID })
}

// chatPassed is a message that found no open burst.
type chatPassed struct {
	msg *gotgbot.Message
	at  time.Time
}

// chatMessageKey names one message.
type chatMessageKey struct{ chatID, messageID int64 }

// chatIntake is the intake's whole state. A topic in topics is being answered (or its job is queued); the list
// holds the jobs that wait for it. passed holds the messages of the last moment that found no open burst: updates
// are handled side by side, so what a member sends right after a message to the bot (a comment and the post it
// forwards arrive together) can get here before the burst is open. taken holds the messages taken for an answer: such a
// message comes to the intake once more with its own update.
var chatIntake = struct {
	mu     sync.Mutex
	bursts map[chatBurstKey]*chatBurst
	topics map[chatTopic][]chatJob
	passed map[chatBurstKey][]chatPassed
	taken  map[chatMessageKey]time.Time
}{
	bursts: map[chatBurstKey]*chatBurst{}, topics: map[chatTopic][]chatJob{}, passed: map[chatBurstKey][]chatPassed{},
	taken: map[chatMessageKey]time.Time{},
}

// chatOffer takes one accepted message, unless the intake has it already. It opens the member's burst in the topic, or
// joins the one that is open; a message that replies to somebody else never joins, and the open burst is then
// answered before it. taken is false when the message is shed, and own is true when it got a turn of its own.
func chatOffer(job chatJob) (taken, own bool) {
	if chatBurstWait <= 0 {
		queued := chatEnqueue(job)
		return queued, queued
	}
	key, now := job.burstKey(), time.Now()
	chatIntake.mu.Lock()
	if !chatTakeMessage(job) {
		chatIntake.mu.Unlock()
		return true, false
	}
	burst, answered := chatIntake.bursts[key], (*chatBurst)(nil)
	joins := burst != nil && !job.aside && burst.takes(job.albumID, now)
	opens := false
	if joins {
		if chatBurstAdd(key, burst, job) {
			answered = burst
		}
	} else {
		answered = chatTakeBurst(key)
		opens = len(chatIntake.bursts) < chatBurstMaxOpen && !chatDraining.Load()
	}
	if opens {
		chatJobs.start()
		burst = &chatBurst{parts: []chatJob{job}, opened: now, typed: now}
		chatIntake.bursts[key] = burst
		chatArmBurst(key, burst, now.Add(chatBurstWait))
	}
	later := chatTakePassed(key, job, now)
	chatIntake.mu.Unlock()
	if answered != nil {
		chatSubmitBurst(answered)
	}
	if !joins && !opens {
		queued := chatEnqueue(job)
		return queued, queued
	}
	if opens {
		chatIntakeTyping(job)
	}
	for _, msg := range later {
		chatBurstJoinMessage(job.bot, msg, key, burst, job)
	}
	return true, opens
}

// chatBurstJoin adds the update's message to the burst its sender has open in the topic, addressed or not, and
// reports whether it did. A message that replies to somebody else and one moderation is removing never join; a
// command never reaches the watcher.
func chatBurstJoin(b *gotgbot.Bot, ctx *ext.Context, userID int64) bool {
	msg := ctx.EffectiveMessage
	if updateRemovedByModeration(ctx) || chatReplyTargetsSomebodyElse(msg, b.Id, userID) || !chatAnyProviderConfigured() {
		return false
	}
	key := chatBurstKey{chatTopic{ctx.EffectiveChat.Id, chatMessageThreadID(msg)}, userID}
	chatIntake.mu.Lock()
	burst := chatIntake.bursts[key]
	if burst == nil || !burst.takes(msg.MediaGroupId, time.Now()) {
		chatNotePassed(key, msg)
		chatIntake.mu.Unlock()
		return false
	}
	first := burst.parts[0]
	chatIntake.mu.Unlock()
	return chatBurstJoinMessage(b, msg, key, burst, first)
}

// chatBurstJoinMessage makes a job of the message and adds it to the burst first opened, unless the burst was
// answered or dropped meanwhile.
func chatBurstJoinMessage(b *gotgbot.Bot, msg *gotgbot.Message, key chatBurstKey, burst *chatBurst, first chatJob) bool {
	part := chatJobOf(b, msg, key.userID, first.provider)
	if strings.TrimSpace(part.turn.Text) == "" {
		return false
	}
	part.authority = first.authority
	if first.activeFloor {
		// Follow-on talk stays follow-on talk until one of its messages is meant for the bot.
		addressed, _ := chatAddressed(b, msg)
		part.activeFloor = !addressed && !chatNamesBot(b, msg)
	}
	chatIntake.mu.Lock()
	if chatIntake.bursts[key] != burst {
		chatIntake.mu.Unlock()
		return false
	}
	if !chatTakeMessage(part) {
		chatIntake.mu.Unlock()
		return true
	}
	full := chatBurstAdd(key, burst, part)
	later := chatTakePassed(key, part, time.Now())
	chatIntake.mu.Unlock()
	if full {
		chatSubmitBurst(burst)
	}
	for _, passed := range later {
		chatBurstJoinMessage(b, passed, key, burst, first)
	}
	return true
}

// chatBurstIsOpen reports whether the bot is listening to the member in the topic.
func chatBurstIsOpen(key chatBurstKey) bool {
	chatIntake.mu.Lock()
	defer chatIntake.mu.Unlock()
	return chatIntake.bursts[key] != nil
}

// chatBurstDrop drops the member's open burst in the topic unanswered. With onlyEmpty it leaves a burst that says anything.
func chatBurstDrop(key chatBurstKey, onlyEmpty bool) {
	chatIntake.mu.Lock()
	burst := chatIntake.bursts[key]
	if burst == nil || onlyEmpty && slices.ContainsFunc(burst.parts, chatPartSays) {
		chatIntake.mu.Unlock()
		return
	}
	chatTakeBurst(key)
	chatIntake.mu.Unlock()
	chatJobs.finish()
}

// chatPartSays reports whether a message holds more than the bot's name.
func chatPartSays(part chatJob) bool {
	return part.turn.Text != "" || part.quoted != nil || part.quotedMessageID > 0
}

// chatNamesBot reports whether the message calls the bot by a name, where the group's admins let it answer to one.
func chatNamesBot(b *gotgbot.Bot, msg *gotgbot.Message) bool {
	ctx, cancel := context.WithTimeout(context.Background(), chatWatchTimeout)
	defer cancel()
	pres, err := presenceSettingsGet(ctx, msg.Chat.Id)
	if err != nil || !pres.VocativeEnabled || msg.ForwardOrigin != nil {
		return false
	}
	_, named := chatprompt.ParseVocativePrefix(chatMessageText(msg), b.FirstName, pres.BotNameList()...)
	return named
}

// chatBurstAdd adds a part to an open burst and reports whether the burst is full: it is then removed and
// the caller submits it. A picture of an album leaves a full burst open for the others, which arrive with it. The
// caller holds chatIntake.mu.
func chatBurstAdd(key chatBurstKey, burst *chatBurst, part chatJob) bool {
	now := time.Now()
	burst.parts = append(burst.parts, part)
	if burst.messages() >= chatBurstMaxMessages && !burst.hold.After(now) && part.albumID == "" {
		chatTakeBurst(key)
		return true
	}
	chatArmBurst(key, burst, now.Add(chatBurstWait))
	if now.Sub(burst.typed) >= chatTypingEvery {
		burst.typed = now
		chatIntakeTyping(part)
	}
	return false
}

// chatTakeMessage notes that the job's message is being answered, and reports whether it was not already. The caller
// holds chatIntake.mu.
func chatTakeMessage(job chatJob) bool {
	key, now := chatMessageKey{job.chatID, job.messageID}, time.Now()
	maps.DeleteFunc(chatIntake.taken, func(_ chatMessageKey, at time.Time) bool { return now.Sub(at) > chatTakenFor })
	if _, taken := chatIntake.taken[key]; taken {
		return false
	}
	if len(chatIntake.taken) < chatTakenMax {
		chatIntake.taken[key] = now
	}
	return true
}

// chatNotePassed remembers a message that found no open burst. The caller holds chatIntake.mu.
func chatNotePassed(key chatBurstKey, msg *gotgbot.Message) {
	if chatBurstWait <= 0 {
		return
	}
	now := time.Now()
	maps.DeleteFunc(chatIntake.passed, func(_ chatBurstKey, list []chatPassed) bool {
		return now.Sub(list[len(list)-1].at) > chatPassedFor
	})
	list, known := chatIntake.passed[key]
	if len(list) >= chatBurstMaxMessages || (!known && len(chatIntake.passed) >= chatPassedMax) {
		return
	}
	chatIntake.passed[key] = append(list, chatPassed{msg, now})
}

// chatTakePassed returns the member's messages that were sent after job's and passed the intake just now. The
// caller holds chatIntake.mu.
func chatTakePassed(key chatBurstKey, job chatJob, now time.Time) []*gotgbot.Message {
	var later []*gotgbot.Message
	left := slices.DeleteFunc(chatIntake.passed[key], func(p chatPassed) bool {
		if now.Sub(p.at) > chatPassedFor {
			return true
		}
		if p.msg.MessageId > job.messageID {
			later = append(later, p.msg)
			return true
		}
		return false
	})
	if len(left) == 0 {
		delete(chatIntake.passed, key)
	} else {
		chatIntake.passed[key] = left
	}
	return later
}

// chatReplyTargetsSomebodyElse reports whether the message replies to neither the bot nor its own sender.
// A comment under a linked channel's post answers the post and no person.
func chatReplyTargetsSomebodyElse(msg *gotgbot.Message, botID, userID int64) bool {
	reply := extraction.ReplyTarget(msg)
	switch {
	case reply == nil, helpers.IsAutomaticForward(reply):
		return false
	case reply.From == nil:
		return true
	}
	return reply.From.Id != botID && (reply.From.Id != userID || reply.SenderChat != nil)
}

// chatTakeBurst removes a burst, if there is one: whoever removes it answers it or drops it, and gives its
// chatJobs count back. The caller holds chatIntake.mu.
func chatTakeBurst(key chatBurstKey) *chatBurst {
	burst := chatIntake.bursts[key]
	if burst != nil {
		burst.timer.Stop()
		delete(chatIntake.bursts, key)
	}
	return burst
}

// chatArmBurst sets when the burst is answered: at due, at most chatBurstMaxWait after it opened, and never before
// the member's cooldown ends. The caller holds chatIntake.mu.
func chatArmBurst(key chatBurstKey, burst *chatBurst, due time.Time) {
	if last := burst.opened.Add(chatBurstMaxWait); due.After(last) {
		due = last
	}
	if due.Before(burst.hold) {
		due = burst.hold
	}
	burst.due = due
	wait := max(time.Until(due), 0)
	if burst.timer == nil {
		burst.timer = time.AfterFunc(wait, func() { chatBurstDue(key, burst) })
		return
	}
	burst.timer.Reset(wait)
}

// chatBurstDue answers the burst when its time has come. A timer that fired just before a message joined finds
// a later due time and leaves the burst to the timer that message set.
func chatBurstDue(key chatBurstKey, burst *chatBurst) {
	chatIntake.mu.Lock()
	if chatIntake.bursts[key] != burst || time.Now().Before(burst.due) {
		chatIntake.mu.Unlock()
		return
	}
	chatTakeBurst(key)
	chatIntake.mu.Unlock()
	chatSubmitBurst(burst)
}

// chatSubmitBurst queues a burst that chatTakeBurst removed as one job.
func chatSubmitBurst(burst *chatBurst) {
	defer chatJobs.finish()
	defer error_handling.RecoverFromPanic("chatSubmitBurst", "Chat")
	job := chatJoinParts(burst.parts)
	job.waited = true
	chatEnqueue(job)
}

// chatDropTakenBack leaves the messages, and what they quote, out of a turn that were taken back while it waited,
// and reports whether anything is left to answer.
func chatDropTakenBack(job *chatJob) bool {
	client := chatRedisClient()
	parts := slices.DeleteFunc(job.split(), func(part chatJob) bool {
		return chatTakenBack(chatContext(), client, part.chatID, part.userID, part.sentAt, part.messageID)
	})
	if len(parts) == 0 {
		return false
	}
	for i := range parts {
		part := &parts[i]
		if part.quotedUserID > 0 && chatTakenBack(chatContext(), client, part.chatID, part.quotedUserID, part.sentAt, part.quotedMessageID) {
			part.quoted, part.quotedMessageID, part.quotedUserID = nil, 0, 0
			part.media, part.audioSeen = part.media[:part.ownMedia], part.ownAudio
		}
	}
	*job = chatJoinParts(parts)
	return true
}

// chatJoinParts makes one job of a member's messages: it replies to the last one, holds their texts in one
// line, and takes the first quote and the first part's attachments that the provider can use.
func chatJoinParts(jobs []chatJob) chatJob {
	var parts []chatJob
	for i := range jobs {
		parts = append(parts, jobs[i].split()...)
	}
	slices.SortStableFunc(parts, func(a, b chatJob) int { return cmp.Compare(a.messageID, b.messageID) })
	job := parts[len(parts)-1]
	if len(parts) == 1 {
		return job
	}
	job.parts = parts
	job.quoted, job.quotedMessageID, job.quotedUserID, job.quotedFromBot, job.quotedForwarded = nil, 0, 0, false, false
	job.media, job.joinedIDs = nil, nil
	job.hasText, job.audioSeen, job.activeFloor = false, 0, true
	job.banterKind, job.banterEmoji = "", ""
	job.authority, job.sentAt = parts[0].authority, parts[0].sentAt
	job.forwarded = false
	texts := make([]string, 0, len(parts))
	for i := range parts {
		part := &parts[i]
		// The other pictures of an album say nothing new.
		if part.hasText || !chatHasAlbum(parts[:i], part.albumID) {
			texts = append(texts, strings.TrimSpace(part.turn.Text))
		}
		job.forwarded = job.forwarded || part.forwarded
		job.joinedIDs = append(job.joinedIDs, part.messageID)
		job.hasText = job.hasText || part.hasText
		job.audioSeen += part.audioSeen
		// One message meant for the bot makes the whole burst an address.
		job.activeFloor = job.activeFloor && part.activeFloor
		job.cooldownTries = max(job.cooldownTries, part.cooldownTries)
		if job.quotedMessageID == 0 && job.quoted == nil {
			job.quoted, job.quotedMessageID, job.quotedUserID = part.quoted, part.quotedMessageID, part.quotedUserID
			job.quotedFromBot, job.quotedForwarded = part.quotedFromBot, part.quotedForwarded
		}
		if len(job.media) == 0 {
			job.media = part.media
		}
	}
	job.joinedIDs = job.joinedIDs[:len(job.joinedIDs)-1]
	job.turn.Text = strings.Join(chatFitTexts(texts, chatprompt.MaxMessageRunes), chatBurstJoiner)
	return job
}

// chatFitTexts cuts the longest texts so that all of them, joined, fit in room: the model is shown one line of
// that length, and a long message must not push out the question that follows it.
func chatFitTexts(texts []string, room int) []string {
	room -= (len(texts) - 1) * utf8.RuneCountInString(chatBurstJoiner)
	lengths := make([]int, len(texts))
	for i, text := range texts {
		lengths[i] = utf8.RuneCountInString(text)
	}
	slices.Sort(lengths)
	limit := math.MaxInt
	for i, n := range lengths {
		if share := room / (len(lengths) - i); n > share {
			limit = max(share, 1)
			break
		}
		room -= n
	}
	for i, text := range texts {
		if utf8.RuneCountInString(text) > limit {
			texts[i] = string([]rune(text)[:limit-1]) + "…"
		}
	}
	return texts
}

// chatWaitForCooldown puts back a job that met the member's cooldown: it is a burst again until the cooldown
// ends, so what the member writes meanwhile joins it. A cooldown that cannot be read, and a message that already
// waited chatCooldownTries times, is shed.
func chatWaitForCooldown(ctx context.Context, client *redis.Client, job chatJob) bool {
	readCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	left, err := client.PTTL(readCtx, chatCooldownKey(job.chatID, job.userID)).Result()
	cancel()
	job.cooldownTries++
	if err != nil || job.cooldownTries > chatCooldownTries {
		return false
	}
	key := job.burstKey()
	now := time.Now()
	chatIntake.mu.Lock()
	if chatDraining.Load() {
		chatIntake.mu.Unlock()
		return false
	}
	burst := chatIntake.bursts[key]
	if burst == nil {
		if len(chatIntake.bursts) >= chatBurstMaxOpen {
			chatIntake.mu.Unlock()
			return false
		}
		chatJobs.start()
		burst = &chatBurst{opened: now}
		chatIntake.bursts[key] = burst
	}
	burst.parts = append([]chatJob{job}, burst.parts...)
	burst.hold, burst.typed = now.Add(max(left, 0)), now
	chatArmBurst(key, burst, burst.due)
	chatIntake.mu.Unlock()
	chatIntakeTyping(job)
	return true
}

// chatTopicQueue queues a job, or keeps it waiting while its topic is being answered, joined to the one its
// member already has waiting there. It is false when the queue is full, chatTopicWaitMax jobs already wait for the
// topic, or the process is draining.
func chatTopicQueue(job chatJob) bool {
	topic := job.topic()
	chatIntake.mu.Lock()
	defer chatIntake.mu.Unlock()
	if chatDraining.Load() {
		return false
	}
	if waiting, busy := chatIntake.topics[topic]; busy {
		// What one member writes meanwhile is one job, so nobody takes the places of the others.
		mine := slices.IndexFunc(waiting, func(w chatJob) bool { return w.userID == job.userID && !w.aside })
		if mine >= 0 && !job.aside {
			waiting[mine] = chatJoinParts([]chatJob{waiting[mine], job})
			waiting[mine].waited = true
			chatJobs.finish()
			return true
		}
		if len(waiting) >= chatTopicWaitMax {
			return false
		}
		job.waited = true
		chatIntake.topics[topic] = append(waiting, job)
		return true
	}
	select {
	case chatQueue <- job:
		chatIntake.topics[topic] = nil
		return true
	default:
		return false
	}
}

// chatTopicNext frees the topic after its answer, or hands its next waiting job to the queue. Only when the
// queue is full does it return that job, for the worker to run itself, so a busy topic never keeps a worker
// from the other topics while there is room.
func chatTopicNext(topic chatTopic) (chatJob, bool) {
	chatIntake.mu.Lock()
	defer chatIntake.mu.Unlock()
	waiting := chatIntake.topics[topic]
	if len(waiting) == 0 {
		delete(chatIntake.topics, topic)
		return chatJob{}, false
	}
	next := waiting[0]
	chatIntake.topics[topic] = waiting[1:]
	select {
	case chatQueue <- next:
		return chatJob{}, false
	default:
		return next, true
	}
}

// chatIntakeDrop drops every open burst and every job that waits for its topic, at shutdown. StopChat calls it
// once chatDraining is set, so nothing is added behind its back.
func chatIntakeDrop() {
	chatIntake.mu.Lock()
	dropped := 0
	for key := range chatIntake.bursts {
		chatTakeBurst(key)
		dropped++
	}
	for topic, waiting := range chatIntake.topics {
		dropped += len(waiting)
		chatIntake.topics[topic] = nil
	}
	chatIntake.mu.Unlock()
	for range dropped {
		chatShedCount.Add(1)
		chatJobs.finish()
	}
}

// chatStillOn reports whether the group still has conversations on, for a job that waited: the owner may have
// switched them off meanwhile. A setting that cannot be read is no.
func chatStillOn(chatID int64) bool {
	ctx, cancel := context.WithTimeout(chatContext(), chatWatchTimeout)
	defer cancel()
	settings, err := chatSettingsLookup(ctx, chatID)
	return err == nil && settings.Enabled
}

// chatIntakeTyping shows "typing" while a message waits, on a goroutine of its own because the update must not
// wait for the pacer. Nothing is shown when the answer is known not to come: a paused provider or a used-up
// allowance. A bare sticker or GIF may be answered in kind, which nobody types.
func chatIntakeTyping(job chatJob) {
	if job.banterKind != "" {
		return
	}
	chatJobs.start()
	go func() {
		defer chatJobs.finish()
		defer error_handling.RecoverFromPanic("chatIntakeTyping", "Chat")
		ctx, cancel := context.WithTimeout(chatContext(), chatCallTimeout)
		defer cancel()
		if chatBreaker(job.provider).isPaused(job.chatID, raidNow()) || !chatActiveFloorBudgetOpen(chatRedisClient(), job.chatID, job.userID) {
			return
		}
		chatSendTyping(ctx, job.bot, job)
	}()
}
