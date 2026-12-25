package modules

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// Sending log channel posts. logAction is for what an admin did and is never capped; logEvent is for
// what happened by itself or by a member and is capped per group and minute, the rest counted into one
// summary post. Every post is made on a goroutine of its own, counted in raidPosts, so it delays
// nothing and StopRaidPosts drains it.

var logNow = time.Now

const (
	// logInFlightMax and logInFlightChat bound the events in flight, in all and of one group. What an
	// admin did is not counted, and a post that waits out Telegram's limit leaves the first of the two.
	logInFlightMax     = 64
	logInFlightChat    = 16
	logEventsPerMinute = 10
	// logPostTimeout bounds a post's goroutine, a wait for Telegram's rate limit included;
	// logStepTimeout bounds each read before the send and each send, so a hung request does not hold
	// a slot that long.
	logPostTimeout = 45 * time.Second
	logStepTimeout = 10 * time.Second
	// logRetryMaxSeconds is the longest retry_after a post waits out.
	logRetryMaxSeconds = 30
	// logLocalChatsMax bounds the counters kept in the process when Redis is not there.
	logLocalChatsMax = 10_000
)

// The kinds of events; each has the summary words log_n_<kind>.
const (
	logKindJoin    = "join"
	logKindLeave   = "leave"
	logKindRequest = "request"
	logKindName    = "name"
	logKindEdit    = "edit"
	logKindDelete  = "delete"
	logKindChat    = "chat"
	logKindCaptcha = "captcha"
	// logKindBan is a ban or unban by a federation or a lock.
	logKindBan         = "ban"
	logKindRequirement = "requirement"
	// logKindMember is what another bot did to a member.
	logKindMember = "member"
	// logKindAuthority is a change of the bot's own place and rights in the group, or of its owner.
	logKindAuthority = "authority"
)

var logEventKinds = []string{
	logKindJoin, logKindLeave, logKindRequest, logKindName, logKindEdit, logKindDelete, logKindChat, logKindCaptcha,
	logKindBan, logKindRequirement, logKindMember, logKindAuthority,
}

// logTarget is a log channel resolved for one category, so a post about a change that removes the link
// or the category can still be sent afterwards.
type logTarget struct {
	chat      gotgbot.Chat
	channelID int64
}

// logPostable reports whether chat is one a post can be about.
func logPostable(b *gotgbot.Bot, chat *gotgbot.Chat) bool {
	return b != nil && chat != nil && chat.Type != "private" && chat.Type != "channel"
}

// logChannelOf is the channel a post of category goes to.
func logChannelOf(ctx context.Context, chatID int64, category string) (int64, bool) {
	ctx, cancel := context.WithTimeout(ctx, logStepTimeout)
	defer cancel()
	row := logchannels.GetContext(ctx, chatID)
	if row == nil || row.LogChannelID == 0 || !logchannels.CategoryEnabled(row, category) {
		return 0, false
	}
	return row.LogChannelID, true
}

func logTargetOf(chat *gotgbot.Chat, category string) (logTarget, bool) {
	if chat == nil || chat.Type == "private" || chat.Type == "channel" {
		return logTarget{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
	defer cancel()
	channelID, ok := logChannelOf(ctx, chat.Id, category)
	if !ok {
		return logTarget{}, false
	}
	return logTarget{chat: *chat, channelID: channelID}, true
}

func logViewOf(ctx context.Context, chatID int64) logView {
	ctx, cancel := context.WithTimeout(ctx, logStepTimeout)
	defer cancel()
	return logView{Tr: modLogTranslator(ctx, chatID), Loc: chatClock(ctx, chatID)}
}

// logSlots counts the events in flight.
var logSlots struct {
	sync.Mutex
	total int
	chats map[int64]int
}

// logSlot is one event in flight.
type logSlot struct {
	chatID int64
	parked bool
}

// logSlotTake takes a place for an event of chatID, nil when the process or the group has none left.
func logSlotTake(chatID int64) *logSlot {
	return logSlotTakeFor(chatID, "")
}

// logSlotTakeFor is logSlotTake for an event of kind: logKindAuthority always gets a place.
func logSlotTakeFor(chatID int64, kind string) *logSlot {
	logSlots.Lock()
	defer logSlots.Unlock()
	if kind != logKindAuthority && (logSlots.total >= logInFlightMax || logSlots.chats[chatID] >= logInFlightChat) {
		return nil
	}
	if logSlots.chats == nil {
		logSlots.chats = make(map[int64]int)
	}
	logSlots.total++
	logSlots.chats[chatID]++
	return &logSlot{chatID: chatID}
}

// park gives the process's place back before a long wait; the group's stays taken.
func (s *logSlot) park() {
	logSlots.Lock()
	defer logSlots.Unlock()
	if !s.parked {
		s.parked = true
		logSlots.total--
	}
}

func (s *logSlot) free() {
	s.park()
	logSlots.Lock()
	defer logSlots.Unlock()
	if logSlots.chats[s.chatID]--; logSlots.chats[s.chatID] <= 0 {
		delete(logSlots.chats, s.chatID)
	}
}

type logSlotKey struct{}

// logGoSlot runs post on a goroutine of its own that holds slot until it ends.
func logGoSlot(slot *logSlot, post func(ctx context.Context)) {
	raidPosts.start()
	logGo(func(ctx context.Context) {
		defer slot.free()
		post(context.WithValue(ctx, logSlotKey{}, slot))
	})
}

// logGo runs post on a goroutine already counted in raidPosts.
func logGo(post func(ctx context.Context)) {
	go func() {
		defer raidPosts.finish()
		defer error_handling.RecoverFromPanic("logPost", "LogChannel")
		ctx, cancel := context.WithTimeout(context.Background(), logPostTimeout)
		defer cancel()
		post(ctx)
	}()
}

// logAction posts what an admin did. Never capped.
func logAction(b *gotgbot.Bot, chat *gotgbot.Chat, category string, build func(logView) logPost) {
	logActionIf(b, chat, category, nil, build)
}

// logActionIf is logAction that asks first, in the background, whether this post is still to be made.
func logActionIf(
	b *gotgbot.Bot, chat *gotgbot.Chat, category string, first func(context.Context) bool, build func(logView) logPost,
) {
	if !logPostable(b, chat) {
		return
	}
	c, at := *chat, logNow()
	raidPosts.start()
	logGo(func(ctx context.Context) {
		if channelID, ok := logChannelOf(ctx, c.Id, category); ok && (first == nil || first(ctx)) {
			logDeliver(ctx, b, &c, channelID, at, build)
		}
	})
}

// logActionTo is logAction to a channel resolved before the change it reports.
func logActionTo(b *gotgbot.Bot, to logTarget, build func(logView) logPost) {
	if b == nil || to.channelID == 0 {
		return
	}
	at := logNow()
	raidPosts.start()
	logGo(func(ctx context.Context) {
		logDeliver(ctx, b, &to.chat, to.channelID, at, build)
	})
}

// logEvent posts what happened by itself or by a member. At most logEventsPerMinute per group and
// minute; the rest are counted by kind and leave as one summary line.
func logEvent(b *gotgbot.Bot, chat *gotgbot.Chat, category, kind string, build func(logView) logPost) {
	logEventSent(b, chat, category, kind, build, nil)
}

// logEventSent is logEvent that gives sent the posted message and its text, with the context of the
// post's goroutine. sent may be nil; it is not called for a post that was not sent.
func logEventSent(
	b *gotgbot.Bot, chat *gotgbot.Chat, category, kind string, build func(logView) logPost,
	sent func(context.Context, *gotgbot.Message, string),
) {
	if !logPostable(b, chat) {
		return
	}
	slot := logSlotTakeFor(chat.Id, kind)
	if slot == nil {
		logCountSkipped(chat.Id, category, kind)
		return
	}
	c, at := *chat, logNow()
	logGoSlot(slot, func(ctx context.Context) {
		channelID, ok := logChannelOf(ctx, c.Id, category)
		if !ok {
			return
		}
		admit, first := logEventAdmit(ctx, c.Id, kind)
		if !admit {
			return
		}
		if first {
			logEventSummary(ctx, b, &c, channelID)
		}
		if message, text := logDeliver(ctx, b, &c, channelID, at, build); message != nil && sent != nil {
			sent(ctx, message, text)
		}
	})
}

// logDeliver writes the post and sends it: nil for a post that was not sent.
func logDeliver(
	ctx context.Context, b *gotgbot.Bot, chat *gotgbot.Chat, channelID int64, at time.Time, build func(logView) logPost,
) (*gotgbot.Message, string) {
	view := logViewOf(ctx, chat.Id)
	view.shown = logShownIn(b, chat.Id)
	text := build(view).html(view, chat, at)
	sent, err := logSendOnce(ctx, b, channelID, text)
	if wait, ok := logRetryAfter(ctx, err); ok {
		if slot, has := ctx.Value(logSlotKey{}).(*logSlot); has {
			slot.park()
		}
		if logRetryWait(ctx, wait) == nil {
			sent, err = logSendOnce(ctx, b, channelID, text)
		}
	}
	if err == nil && sent != nil {
		return sent, text
	}
	class := "refused"
	if err != nil {
		class = escalationErrClass(err)
	}
	log.Warnf("[LogChannel] a post of chat %d failed: %s", chat.Id, class)
	return nil, ""
}

func logSendOnce(ctx context.Context, b *gotgbot.Bot, channelID int64, text string) (*gotgbot.Message, error) {
	ctx, cancel := context.WithTimeout(ctx, logStepTimeout)
	defer cancel()
	return helpers.SendMessageWithErrorHandlingContext(ctx, b, channelID, text, &gotgbot.SendMessageOpts{
		ParseMode:          formatting.HTML,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	})
}

// logRetryAfter is the wait before a rate limited post is sent once more: only for a 429 that names
// at most logRetryMaxSeconds and ends before ctx does. Telegram takes about 20 messages a minute in
// one chat, which a busy group's posts pass.
func logRetryAfter(ctx context.Context, err error) (time.Duration, bool) {
	seconds, ok := ratelimit.RetryAfterSeconds(err)
	if !ok || seconds > logRetryMaxSeconds {
		return 0, false
	}
	wait := time.Duration(seconds) * time.Second
	if deadline, has := ctx.Deadline(); has && time.Until(deadline) <= wait {
		return 0, false
	}
	return wait, true
}

// logRetryWait waits d, or returns at once with ctx's error when ctx ends.
var logRetryWait = func(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// The events lane counts in Redis like the automatic one, and in the process when Redis is not
// there or fails, so events are never posted without a cap.

type logLocalGroup struct {
	minute int64
	count  int
	// authority counts logKindAuthority apart, as modLogEventLane does.
	authority int
	skipped   map[string]int
}

var logLocal struct {
	sync.Mutex
	groups map[int64]*logLocalGroup
}

// logLocalGroupOf is the group's counter for this minute, made if need be. With the map full, a
// group of an earlier minute is forgotten, one with nothing waiting first; nil when every group is of
// this minute. The caller holds logLocal.
func logLocalGroupOf(chatID, minute int64) *logLocalGroup {
	g := logLocal.groups[chatID]
	if g == nil {
		if len(logLocal.groups) >= logLocalChatsMax && !logLocalForget(minute) {
			return nil
		}
		if logLocal.groups == nil {
			logLocal.groups = map[int64]*logLocalGroup{}
		}
		g = &logLocalGroup{minute: minute}
		logLocal.groups[chatID] = g
	}
	if g.minute != minute {
		g.minute, g.count, g.authority = minute, 0, 0
	}
	return g
}

// logLocalForget makes room in a full map and reports whether it did. The caller holds logLocal.
func logLocalForget(minute int64) bool {
	for id, g := range logLocal.groups {
		if g.minute != minute && len(g.skipped) == 0 {
			delete(logLocal.groups, id)
		}
	}
	if len(logLocal.groups) < logLocalChatsMax {
		return true
	}
	for id, g := range logLocal.groups {
		if g.minute != minute {
			delete(logLocal.groups, id)
			return true
		}
	}
	return false
}

func (g *logLocalGroup) skip(kind string) {
	if g.skipped == nil {
		g.skipped = map[string]int{}
	}
	g.skipped[kind]++
}

func logLocalAdmit(chatID int64, kind string) (admit, first bool) {
	logLocal.Lock()
	defer logLocal.Unlock()
	g := logLocalGroupOf(chatID, modLogNow().Unix()/60)
	if g == nil {
		return false, false
	}
	count := &g.count
	if kind == logKindAuthority {
		count = &g.authority
	}
	if *count >= logEventsPerMinute {
		g.skip(kind)
		return false, false
	}
	*count++
	return true, g.count+g.authority == 1
}

// logLocalTake removes and returns the group's counts.
func logLocalTake(chatID int64) map[string]int {
	logLocal.Lock()
	defer logLocal.Unlock()
	g := logLocal.groups[chatID]
	if g == nil {
		return nil
	}
	counts := g.skipped
	g.skipped = nil
	return counts
}

// logLocalWaiting lists the groups with counts waiting.
func logLocalWaiting() []int64 {
	logLocal.Lock()
	defer logLocal.Unlock()
	var out []int64
	for id, g := range logLocal.groups {
		if len(g.skipped) > 0 {
			out = append(out, id)
		}
	}
	return out
}

func logEventAdmit(ctx context.Context, chatID int64, kind string) (admit, first bool) {
	if client := modLogRedis(); client != nil {
		admit, first, err := modLogCount(ctx, client, modLogEventLane(chatID, modLogNow().Unix()/60, kind), chatID, kind)
		if err == nil {
			return admit, first
		}
	}
	return logLocalAdmit(chatID, kind)
}

// logCountSkipped counts an event that was never admitted, for the summary, in a group that posts
// its category.
func logCountSkipped(chatID int64, category, kind string) {
	readCtx, done := context.WithTimeout(context.Background(), modRecordTimeout)
	defer done()
	if _, ok := logChannelOf(readCtx, chatID, category); !ok {
		return
	}
	if client := modLogRedis(); client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
		defer cancel()
		if modLogSkip(ctx, client, modLogEventLane(chatID, 0, kind), chatID, kind) == nil {
			return
		}
	}
	logLocal.Lock()
	defer logLocal.Unlock()
	if g := logLocalGroupOf(chatID, modLogNow().Unix()/60); g != nil {
		g.skip(kind)
	}
}

// logEventSummary posts the group's skipped events as one post, when there are any. The counts are
// removed before the send, so a failed send loses the summary rather than repeating it.
func logEventSummary(ctx context.Context, b *gotgbot.Bot, chat *gotgbot.Chat, channelID int64) {
	counts := logLocalTake(chat.Id)
	if client := modLogRedis(); client != nil {
		lane := modLogEventLane(chat.Id, 0, "")
		for kind, n := range modLogTake(ctx, client, lane.skip, lane.chats, chat.Id) {
			if counts == nil {
				counts = map[string]int{}
			}
			counts[kind] += n
		}
	}
	if len(counts) == 0 {
		return
	}
	logDeliver(ctx, b, chat, channelID, logNow(), func(v logView) logPost {
		return logMorePost(v, counts, func(kind string) string { return "log_n_" + kind })
	})
}

// logMorePost is the summary of what a full lane left out, events or automatic actions; keyOf names
// the words of one count.
func logMorePost(v logView, counts map[string]int, keyOf func(string) string) logPost {
	list, total := modLogSummaryList(v.Tr, counts, keyOf)
	return logPost{
		Icon: "📎", Tag: "log_t_more",
		Body: logWord(v.Tr, "log_w_more", map[string]any{"n": total, "list": list}),
	}
}

// logFlushEvents posts the event summaries of every group that has events waiting. A group with no
// channel or every category off keeps its counts until they expire.
func logFlushEvents(ctx context.Context, b *gotgbot.Bot) {
	chatIDs := logLocalWaiting()
	if client := modLogRedis(); client != nil {
		for _, id := range modLogWaiting(ctx, client, modLogEventChatsKey) {
			if !slices.Contains(chatIDs, id) {
				chatIDs = append(chatIDs, id)
			}
		}
	}
	for _, chatID := range chatIDs {
		if ctx.Err() != nil {
			return
		}
		postCtx, done := context.WithTimeout(ctx, logPostTimeout)
		readCtx, read := context.WithTimeout(postCtx, logStepTimeout)
		row := logchannels.GetContext(readCtx, chatID)
		read()
		on := func(category string) bool { return logchannels.CategoryEnabled(row, category) }
		if row != nil && row.LogChannelID != 0 && slices.ContainsFunc(logchannels.AllCategories, on) {
			logEventSummary(postCtx, b, modRecordChat(chatID), row.LogChannelID)
		}
		done()
	}
}
