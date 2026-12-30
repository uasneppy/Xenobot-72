package modules

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// The caption lane (Phase 50): one worker describes logged pictures and rewrites their log
// tag from [photo] to [photo: <description>]. It copies the summary lane's shape: a queue
// inside chatEnsureWorkers() under StopChat, the group's provider asked through
// chatConverse, and the record write on context.WithoutCancel. A failure anywhere leaves
// the tag as it was.

const (
	chatCaptionQueueCapacity = 16
	chatCaptionWorkerCount   = 1
	chatCaptionJobTimeout    = 60 * time.Second
	chatCaptionWriteTimeout  = 5 * time.Second
	chatCaptionBudgetFamily  = "cap:b"
	chatCaptionAlbumTTL      = 10 * time.Minute
)

var (
	chatCaptionChatBudget   int64 = 30
	chatCaptionGlobalBudget int64 = 600

	chatCaptionQueue chan chatCaptionTask

	chatCaptionOffer   = chatCaptionEnqueue
	chatCaptionProcess = chatCaptionProcessTask

	chatCaptionConvFresh = chatConvGetFresh
	// chatCaptionDownload fetches the one picture; a variable only so tests can stub it.
	chatCaptionDownload = chatDownloadMedia

	chatCaptionDoneCount   atomic.Int64
	chatCaptionSameCount   atomic.Int64
	chatCaptionShedCount   atomic.Int64
	chatCaptionCappedCount atomic.Int64
	chatCaptionFailedCount atomic.Int64
)

type chatCaptionTask struct {
	bot       *gotgbot.Bot
	chatID    int64
	userID    int64
	messageID int64
	provider  string
	ref       chatMediaRef
	kind      string
}

// chatCaptionRef picks the captionable picture of a message and the kind words for the
// describer: a photo, a sticker (an animated or video sticker rides its still thumbnail),
// or a still preview frame of a GIF, video or round video. Never an image document, audio,
// voice or a plain file: a document yields only its moving-picture frame.
func chatCaptionRef(msg *gotgbot.Message) (chatMediaRef, string, bool) {
	if msg == nil || msg.HasMediaSpoiler {
		// A spoiler is hidden on purpose: a description in the public log would disclose it.
		return chatMediaRef{}, "", false
	}
	switch {
	case len(msg.Photo) > 0:
		photoRef, ok := raidAIPhotoRef(msg.Photo)
		if !ok {
			return chatMediaRef{}, "", false
		}
		return chatMediaRef{FileID: photoRef.FileID, Kind: chatMediaImage}, "the attached photo", true
	case msg.Sticker != nil:
		ref, ok := chatExtractStickerRef(msg.Sticker)
		if !ok {
			return chatMediaRef{}, "", false
		}
		if ref.Frame != chatFrameNone {
			return ref, "one still frame of " + ref.Frame.noun(), true
		}
		return ref, "the attached sticker", true
	case msg.Animation != nil || msg.Video != nil || msg.VideoNote != nil || msg.Document != nil:
		ref, ok := chatExtractFrameRef(msg)
		if !ok {
			return chatMediaRef{}, "", false
		}
		return ref, "one still frame of " + ref.Frame.noun(), true
	}
	return chatMediaRef{}, "", false
}

// chatCaptionLiveSettings reads the setting fresh and reports whether captions are live
// for the chat: Conversations, Message log and Describe pictures on, the stored provider
// runnable here, and not a Staff Group (fail closed).
func chatCaptionLiveSettings(ctx context.Context, chatID int64,
	convGet func(context.Context, int64) (chatconv.Settings, error),
) (chatconv.Settings, bool) {
	settings, err := convGet(ctx, chatID)
	if err != nil || !settings.Enabled || !settings.LogEnabled || !settings.CaptionsEnabled ||
		!chatProviderConfigured(settings.Provider) || presenceIsStaffGroup(chatID) {
		return settings, false
	}
	return settings, true
}

// chatCaptionAfterLog runs after the message log records a new message: while captions
// are live by the watcher's settings it offers the picture of the message, if any, to
// the caption lane. Albums offer their first item only.
func chatCaptionAfterLog(ctx *ext.Context, b *gotgbot.Bot, chatID int64, msg *gotgbot.Message, entry chatLogEntry, settings chatconv.Settings, client *redis.Client) {
	if client == nil || b == nil || msg == nil {
		return
	}
	if !settings.Enabled || !settings.LogEnabled || !settings.CaptionsEnabled {
		return
	}
	if presenceIsStaffGroupMemo(ctx, chatID) {
		return
	}
	ref, kind, ok := chatCaptionRef(msg)
	if !ok {
		return
	}
	if settingsInputIsAlbum(msg) {
		gateCtx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
		won, err := client.SetNX(gateCtx, presenceChatTag(chatID)+"cap:album:"+msg.MediaGroupId, "1", chatCaptionAlbumTTL).Result()
		cancel()
		if err != nil || !won {
			return
		}
	}
	if !chatCaptionOffer(chatCaptionTask{
		bot: b, chatID: chatID, userID: entry.UserID, messageID: entry.MessageID,
		provider: settings.Provider, ref: ref, kind: kind,
	}) && settingsInputIsAlbum(msg) {
		// The queue shed the task: give the album's gate back so a later item of the album can still offer.
		relCtx, relCancel := context.WithTimeout(context.Background(), chatRedisTimeout)
		_ = client.Del(relCtx, presenceChatTag(chatID)+"cap:album:"+msg.MediaGroupId).Err()
		relCancel()
	}
}

func chatCaptionEnsureWorkers() {
	chatCaptionQueue = make(chan chatCaptionTask, chatCaptionQueueCapacity)
	for range chatCaptionWorkerCount {
		go chatCaptionWorker()
	}
}

func chatCaptionWorker() {
	defer error_handling.RecoverFromPanic("chatCaptionWorker", "Chat")
	for task := range chatCaptionQueue {
		func() {
			defer chatJobs.finish()
			defer error_handling.RecoverFromPanic("chatCaptionProcess", "Chat")
			if chatContext().Err() != nil {
				showsUpCount(&chatCaptionShedCount, "caption", "shed")
				return
			}
			chatCaptionProcess(task)
		}()
	}
}

func chatCaptionEnqueue(task chatCaptionTask) bool {
	chatEnsureWorkers()
	chatJobs.start()
	if chatDraining.Load() {
		chatJobs.finish()
		showsUpCount(&chatCaptionShedCount, "caption", "shed")
		return false
	}
	select {
	case chatCaptionQueue <- task:
		return true
	default:
		chatJobs.finish()
		showsUpCount(&chatCaptionShedCount, "caption", "shed")
		log.WithFields(log.Fields{"chat_id": task.chatID, "message_id": task.messageID}).
			Debug("[Chat] caption queue full, description shed")
		return false
	}
}

func chatCaptionStatsSection() string {
	return fmt.Sprintf("\n        captions: done %d, same %d, shed %d, capped %d, failed %d",
		chatCaptionDoneCount.Load(), chatCaptionSameCount.Load(),
		chatCaptionShedCount.Load(), chatCaptionCappedCount.Load(), chatCaptionFailedCount.Load())
}

func chatCaptionProcessTask(task chatCaptionTask) {
	root := chatContext()
	ctx, cancel := context.WithTimeout(root, chatCaptionJobTimeout)
	defer cancel()
	client := chatRedisClient()
	desc, ok := chatCaptionDescribe(ctx, root, client, task)
	if !ok {
		return
	}
	chatCaptionStore(root, client, task, desc)
}

// chatCaptionDescribe runs every gate and the provider call of a description job and returns the validated
// description. It counts and logs every way the job can end without one.
func chatCaptionDescribe(ctx, root context.Context, client *redis.Client, task chatCaptionTask) (string, bool) {
	fields := log.Fields{"chat_id": task.chatID, "message_id": task.messageID}
	settings, live := chatCaptionLiveSettings(ctx, task.chatID, chatCaptionConvFresh)
	if client == nil || !live {
		showsUpCount(&chatCaptionShedCount, "caption", "shed")
		return "", false
	}
	provider := settings.Provider
	if chatBreaker(provider).isPaused(task.chatID, raidNow()) {
		showsUpCount(&chatCaptionShedCount, "caption", "shed")
		return "", false
	}
	switch chatReserveChat(client, task.chatID, chatCaptionBudgetFamily, chatCaptionChatBudget, chatCaptionGlobalBudget) {
	case chatBudgetCapped:
		showsUpCount(&chatCaptionCappedCount, "caption", "capped")
		return "", false
	case chatBudgetFault:
		showsUpCount(&chatCaptionShedCount, "caption", "shed")
		return "", false
	}

	downloaded := chatCaptionDownload(ctx, task.bot, task.chatID, task.userID, provider, []chatMediaRef{task.ref})
	if len(downloaded.Attachments) == 0 {
		showsUpCount(&chatCaptionFailedCount, "caption", "failed")
		log.WithFields(fields).Debug("[Chat] the logged picture could not be downloaded for a description")
		return "", false
	}
	_, language := chatLanguageName(ctx, task.chatID)
	date := time.Now().In(chatClock(ctx, task.chatID)).Format("2006-01-02")
	request := chatRequest{
		Static:      chatprompt.CaptionStatic(),
		Dynamic:     "Group language: " + language + "\nToday's date: " + date + ".",
		User:        chatprompt.CaptionUser(task.kind),
		MaxTokens:   chatprompt.CaptionMaxTokens,
		Attachments: downloaded.Attachments,
	}
	answer, err := chatConverse(ctx, root, chatCall{Lane: aiusage.LaneCaption, ChatID: task.chatID}, provider, request)
	if err != nil {
		if root.Err() != nil || ctx.Err() != nil {
			showsUpCount(&chatCaptionShedCount, "caption", "shed")
			return "", false
		}
		showsUpCount(&chatCaptionFailedCount, "caption", "failed")
		log.WithFields(fields).Debugf("[Chat] the picture description failed: %s", chatErrorClass(err))
		return "", false
	}
	if answer.Outcome == chatRefused {
		showsUpCount(&chatCaptionSameCount, "caption", "same")
		return "", false
	}
	if answer.TextOnly {
		// The picture was dropped, so whatever the model says about it is made up.
		showsUpCount(&chatCaptionFailedCount, "caption", "failed")
		log.WithFields(fields).Debug("[Chat] the provider could not take the picture, so it was not described")
		return "", false
	}
	desc, ok := chatprompt.ParseCaptionJSON(answer.Text)
	if !ok || lexguard.Check(desc).Blocked {
		showsUpCount(&chatCaptionFailedCount, "caption", "failed")
		log.WithFields(fields).Debug("[Chat] the picture description failed validation")
		return "", false
	}
	if root.Err() != nil {
		showsUpCount(&chatCaptionShedCount, "caption", "shed")
		return "", false
	}
	return desc, true
}

// chatCaptionStore writes the description into the logged entry's media tag.
func chatCaptionStore(root context.Context, client *redis.Client, task chatCaptionTask, desc string) {
	fields := log.Fields{"chat_id": task.chatID, "message_id": task.messageID}
	writeCtx, writeCancel := context.WithTimeout(context.WithoutCancel(root), chatCaptionWriteTimeout)
	defer writeCancel()
	if _, live := chatCaptionLiveSettings(writeCtx, task.chatID, chatCaptionConvFresh); !live {
		showsUpCount(&chatCaptionShedCount, "caption", "shed")
		return
	}
	// Read, tag and swap only while the stored entry is still the one read: an edit that lands in between wins,
	// and the tag is applied to the edited entry on the next attempt.
	for attempt := 0; attempt < chatCaptionSwapAttempts; attempt++ {
		rawEntry, entry, found, err := chatLogRawAt(writeCtx, client, task.chatID, task.messageID)
		if err != nil {
			showsUpCount(&chatCaptionFailedCount, "caption", "failed")
			log.WithFields(fields).Debugf("[Chat] the log entry could not be read for its description: %s", chatRedisErrClass(err))
			return
		}
		if !found {
			// The message already left the ring: nothing to describe.
			showsUpCount(&chatCaptionShedCount, "caption", "shed")
			return
		}
		if strings.Contains(entry.Media, ": ") {
			showsUpCount(&chatCaptionSameCount, "caption", "same")
			return
		}
		if entry.Media == "" {
			entry.Media = "[photo: " + desc + "]"
		} else {
			entry.Media = strings.TrimSuffix(entry.Media, "]") + ": " + desc + "]"
		}
		swapped, err := chatLogSwap(client, task.chatID, rawEntry, entry)
		if err != nil {
			showsUpCount(&chatCaptionFailedCount, "caption", "failed")
			log.WithFields(fields).Debugf("[Chat] the description could not be written to the log: %s", chatRedisErrClass(err))
			return
		}
		if swapped {
			showsUpCount(&chatCaptionDoneCount, "caption", "done")
			return
		}
	}
	showsUpCount(&chatCaptionShedCount, "caption", "shed")
}

// chatCaptionSwapAttempts bounds the read-tag-swap retries of one description against concurrent edits.
const chatCaptionSwapAttempts = 3
