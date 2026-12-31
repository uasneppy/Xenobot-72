package modules

import (
	"cmp"
	"context"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// The log channel posts of recordModeration (spec 51.2), in the layout of logPost. Rules and AI post
// under the automatic actions category and everyone else under the admin one. Automatic posts are capped
// per group and minute; the rest are counted in Redis and leave as one summary post. Without Redis every
// post is made.

const (
	modLogPerMinute  = 10
	modLogCounterTTL = 2 * time.Hour
	modLogSkipTTL    = 24 * time.Hour
	// modLogMaxUnits is the longest message Telegram takes, in UTF-16 units.
	modLogMaxUnits = 4096
	// modLogPostTimeout bounds everything one action's post does over the network, summary and post
	// together, so a post never holds a handler longer than the record's write does.
	modLogPostTimeout   = modRecordTimeout
	modLogSkipChatsKey  = "xenobot:mod:logskip:chats"
	modLogEventChatsKey = "xenobot:mod:logskip:events:chats"
)

var (
	modLogNow   = time.Now
	modLogRedis = raidRedis
)

// modLogRuleKeys name the rule of a post; a source without one (an admin's command, report or
// Staff Group action) has no rule line.
var modLogRuleKeys = map[string]string{
	modrecords.SourceFlood:       "modlog_rule_flood",
	modrecords.SourceBlacklist:   "modlog_rule_blacklist",
	modrecords.SourceFwdBlock:    "modlog_rule_fwdblock",
	modrecords.SourceWarnLimit:   "modlog_rule_warnlimit",
	modrecords.SourceRequirement: "modlog_rule_requirement",
	modrecords.SourceCaptcha:     "modlog_rule_captcha",
	modrecords.SourceAISpam:      "modlog_rule_aispam",
	modrecords.SourceSpamMark:    "modlog_rule_spammark",
	modrecords.SourceAIDoubt:     "modlog_rule_aispam",
	modrecords.SourceNewcomer:    "modlog_rule_newcomer",
	modrecords.SourceRepeat:      "modlog_rule_repeat",
	modrecords.SourceReaction:    "modlog_rule_reaction",

	modrecords.SourceReactionKept: "modlog_rule_reaction",
}

// modLogCountKeys are the words of the summary and /history totals, one per modrecords.Kind.
var modLogCountKeys = map[string]string{
	modrecords.ActionWarn:        "modlog_count_warn",
	modrecords.ActionUnwarn:      "modlog_count_unwarn",
	modrecords.ActionResetWarns:  "modlog_count_resetwarns",
	modrecords.ActionMute:        "modlog_count_mute",
	modrecords.ActionUnmute:      "modlog_count_unmute",
	modrecords.ActionKick:        "modlog_count_kick",
	modrecords.ActionBan:         "modlog_count_ban",
	modrecords.ActionUnban:       "modlog_count_unban",
	modrecords.ActionDelete:      "modlog_count_delete",
	modrecords.KindReactions:     "modlog_count_reactions",
	modrecords.KindReactionsKept: "modlog_count_reactions_kept",
	modLogPractice:               "modlog_count_practice",
}

// modLogPractice counts a skipped "would have deleted" post apart from the deletions.
const modLogPractice = "practice"

func modLogCountKey(chatID, minute int64) string {
	return fmt.Sprintf("xenobot:mod:log:{%d}:%d", chatID, minute)
}

// modLogPracticeKey counts practice posts apart, so a practice never uses up the cap of real ones.
func modLogPracticeKey(chatID, minute int64) string {
	return fmt.Sprintf("xenobot:mod:log:{%d}:p:%d", chatID, minute)
}

func modLogSkipKey(chatID int64) string {
	return fmt.Sprintf("xenobot:mod:logskip:{%d}", chatID)
}

// modLogLane is one of the counted streams of posts to a log channel: automatic actions, practice
// ones, and events. Each has a counter of its own per group and minute.
type modLogLane struct {
	count string // the group's counter of this minute
	other string // a lane whose post in this minute means a later one is not the minute's first; may be empty
	limit int
	skip  string // hash of the group's skipped posts
	chats string // set of the groups that have skipped posts
}

func modLogAutoLane(chatID, minute int64, practice bool) modLogLane {
	lane := modLogLane{
		count: modLogCountKey(chatID, minute), other: modLogPracticeKey(chatID, minute), limit: modLogPerMinute,
		skip: modLogSkipKey(chatID), chats: modLogSkipChatsKey,
	}
	if practice {
		lane.count, lane.other = lane.other, lane.count
	}
	return lane
}

// modLogEventLane is the lane of an event of kind. What decides who holds the group
// (logKindAuthority) has a counter of its own, so no number of other events hides it.
func modLogEventLane(chatID, minute int64, kind string) modLogLane {
	lane := modLogLane{
		count: fmt.Sprintf("xenobot:mod:log:{%d}:e:%d", chatID, minute),
		other: fmt.Sprintf("xenobot:mod:log:{%d}:a:%d", chatID, minute), limit: logEventsPerMinute,
		skip: fmt.Sprintf("xenobot:mod:logskip:{%d}:e", chatID), chats: modLogEventChatsKey,
	}
	if kind == logKindAuthority {
		lane.count, lane.other = lane.other, lane.count
	}
	return lane
}

// modPostLog posts one action to the group's log channel, unless the category is off, no channel is
// linked or the automatic cap is reached. The first post of a minute takes the skipped actions of
// earlier minutes with it, as one summary before it.
func modPostLog(b *gotgbot.Bot, e modEntry, id int64) {
	auto := e.ActorKind == modrecords.ActorRule || e.ActorKind == modrecords.ActorAI
	category := logchannels.CategoryAdmin
	if auto {
		category = logchannels.CategoryAutomated
	}
	at := logNow()
	ctx, cancel := context.WithTimeout(context.Background(), modLogPostTimeout)
	defer cancel()
	channelID, ok := logChannelOf(ctx, e.Chat.Id, category)
	if !ok {
		return
	}
	admit, first := true, false
	// Doubtful messages have a daily cap of their own (aispamDoubtClaim) and never wait in a summary.
	if auto && e.Source != modrecords.SourceAIDoubt && e.Source != modrecords.SourceAbuseAlert {
		counted := modrecords.Kind(e.Action, e.Source)
		if e.Practice {
			counted = modLogPractice
		}
		admit, first = modLogAdmit(ctx, e.Chat.Id, counted)
	}
	if !admit {
		return
	}
	view := logViewOf(ctx, e.Chat.Id)
	view.shown = logShownIn(b, e.Chat.Id)
	if first {
		modLogSummary(ctx, b, e.Chat, channelID, view)
	}
	e.targetUsername, e.TargetName = modLogTargetNames(e)
	text := modLogPostOf(view, e, id).html(view, e.Chat, at)
	var markup *gotgbot.InlineKeyboardMarkup
	if e.Evidence != nil && id > 0 {
		markup = spamPostButtons(view.Tr, modrecords.Record{ID: id, Source: e.Source, Practice: e.Practice, TargetIsChat: e.TargetIsChat})
	}
	if e.Source == modrecords.SourceAbuseAlert {
		markup = nil
		if id > 0 {
			markup = abuseButtons(view.Tr, id)
		}
	}
	if reactionSource(e.Source) && id > 0 {
		markup = spamBanOnly(view.Tr, id)
	}
	modLogSend(ctx, b, e.Chat.Id, e.TargetID, channelID, text, markup)
}

// modLogTargetNames adds what the users tracker knows of the target: the username to link to, and the
// whole name where the site gave only the first one.
func modLogTargetNames(e modEntry) (username, name string) {
	username, stored, _ := extraction.GetUserInfo(e.TargetID)
	if e.targetUsername != "" {
		username = e.targetUsername
	}
	name = e.TargetName
	if name == "" || strings.HasPrefix(stored, name) {
		name = stored
	}
	return username, name
}

// modLogWithEvidence appends the deleted text to a post as a code block.
func modLogWithEvidence(post, text string) string {
	return logWithEvidence(post, text, "")
}

// logWithEvidence appends text to a post as a code block, where its links cannot be tapped, then tail.
// The text is cut on a whole character so the escaped post, tail included, stays within one message.
func logWithEvidence(post, text, tail string) string {
	const open, closing, cut = "\n<code>", "</code>", "…"
	room := modLogMaxUnits - utf16Units(post+open+closing+cut+tail)
	var out strings.Builder
	for _, r := range memberReqStripBidi(text) {
		escaped := html.EscapeString(string(r))
		if room -= utf16Units(escaped); room < 0 {
			out.WriteString(cut)
			break
		}
		out.WriteString(escaped)
	}
	return post + open + out.String() + closing + tail
}

// utf16Units is the length of s as Telegram counts it.
func utf16Units(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// modLogTranslator speaks the group's language.
func modLogTranslator(ctx context.Context, chatID int64) *i18n.Translator {
	return i18n.MustNewTranslator(lang.GetGroupLanguage(ctx, chatID))
}

// modLogLooks are the icon and tag of an action's post; the tag is never translated.
var modLogLooks = map[string][2]string{
	modrecords.ActionWarn:       {"⚠️", "WARN"},
	modrecords.ActionUnwarn:     {"✅", "UNWARN"},
	modrecords.ActionResetWarns: {"♻️", "RESETWARNS"},
	modrecords.ActionMute:       {"🔇", "MUTE"},
	modrecords.ActionUnmute:     {"🔊", "UNMUTE"},
	modrecords.ActionKick:       {"👢", "KICK"},
	modrecords.ActionBan:        {"🚷", "BAN"},
	modrecords.ActionUnban:      {"🕊", "UNBAN"},
	modrecords.ActionDelete:     {"🗑", "DELETE"},
}

// modLogHead is the icon, tag and body of e's post.
func modLogHead(v logView, e modEntry) logPost {
	look, ok := modLogLooks[e.Action]
	if !ok {
		look = [2]string{"📝", strings.ToUpper(e.Action)}
	}
	post := logPost{Icon: look[0], Tag: look[1]}
	switch kind := modrecords.Kind(e.Action, e.Source); kind {
	case modrecords.KindReactions:
		post = logPost{Icon: "🗑", Tag: "log_t_reactions_removed"}
	case modrecords.KindReactionsKept:
		post = logPost{Icon: "🟡", Tag: "log_t_reactions_kept"}
	}
	if e.Practice {
		post.Icon, post.Body = "🧪", logWord(v.Tr, "modlog_would_delete", nil)
	}
	if e.Source == modrecords.SourceAIDoubt {
		post = logPost{Icon: "❓", Tag: "log_t_ai_doubt", Body: logWord(v.Tr, "modlog_doubt", nil)}
	}
	return post
}

// modLogPostOf is the post of one action.
func modLogPostOf(v logView, e modEntry, id int64) logPost {
	if e.Source == modrecords.SourceAbuseAlert {
		return abusePost(v, e, id)
	}
	post := modLogHead(v, e)
	var actor logActor
	switch e.ActorKind {
	case modrecords.ActorAnonAdmin:
		actor = logActor{Anonymous: true}
	case modrecords.ActorAdmin:
		actor = logActorOf(nil, e.Actor)
		actor.Unchecked = e.actorUnchecked
		actor = v.checked(actor)
	}
	add := func(key, value string) { post.Lines = append(post.Lines, logLine{key, value}) }
	add("log_l_who", actor.html(v))
	add("log_l_whom", logNamed(e.TargetID, e.TargetName, e.targetUsername))
	if key, ok := modLogRuleKeys[e.Source]; ok {
		add("log_l_rule", html.EscapeString(logWord(v.Tr, key, nil)))
	}
	for _, detail := range e.Details {
		if strings.HasPrefix(detail.Value, "log_") {
			detail.Value = html.EscapeString(v.word(detail.Value))
		}
		add(detail.Key, detail.Value)
	}
	add("log_l_verdict", html.EscapeString(aispamVerdictWords(v.Tr, e.Category, e.Certainty)))
	add("log_l_reason", logText(e.Reason, modrecords.MaxReasonRunes))
	if e.Seconds > 0 {
		add("log_l_duration", html.EscapeString(v.span(e.Seconds)))
	}
	if e.Until > 0 {
		add("log_l_until", v.time(time.Unix(e.Until, 0)))
	}
	if e.Command != "" {
		add("log_l_command", "<code>/"+html.EscapeString(e.Command)+"</code>")
	}
	if e.ReplyDeleted {
		add("", html.EscapeString(logWord(v.Tr, "log_w_deleted_too", nil)))
	}
	if id > 0 {
		add("log_l_record", "#"+strconv.FormatInt(id, 10))
	}
	if e.Evidence != nil {
		post.Evidence = spamBlock(e.Evidence.Text, e.Evidence.Links)
	}
	post.IDs = []int64{e.TargetID, actor.id()}
	if e.ActorKind == modrecords.ActorRule || e.ActorKind == modrecords.ActorAI {
		post.Tags = append(post.Tags, "AUTO")
	}
	if e.Practice && e.Source != modrecords.SourceAIDoubt {
		post.Tags = append(post.Tags, "PRACTICE")
	}
	return post
}

// modLogSend posts to the log channel within ctx. userID is 0 for a summary. A post Telegram failed
// or refused (the helper answers no message and no error) leaves one Warn line. A rate limit that
// names a short wait is waited out on a goroutine of its own, once.
func modLogSend(ctx context.Context, b *gotgbot.Bot, chatID, userID, channelID int64, text string, markup *gotgbot.InlineKeyboardMarkup) {
	opts := &gotgbot.SendMessageOpts{
		ParseMode:          formatting.HTML,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	}
	if markup != nil {
		opts.ReplyMarkup = *markup
	}
	send := func(ctx context.Context) (bool, error) {
		sent, err := helpers.SendMessageWithErrorHandlingContext(ctx, b, channelID, text, opts)
		return err == nil && sent != nil, err
	}
	failed := func(err error) {
		class := "refused"
		if err != nil {
			class = escalationErrClass(err)
		}
		log.Warnf("[ModRecord] the log post of chat %d, user %d failed: %s", chatID, userID, class)
	}
	ok, err := send(ctx)
	if ok {
		return
	}
	// The wait is longer than the handler's own deadline, so it is measured against none.
	wait, retry := logRetryAfter(context.Background(), err)
	var slot *logSlot
	if retry {
		slot = logSlotTake(chatID)
	}
	if slot == nil {
		failed(err)
		return
	}
	slot.park()
	logGoSlot(slot, func(ctx context.Context) {
		if err := logRetryWait(ctx, wait); err != nil {
			failed(err)
			return
		}
		ctx, cancel := context.WithTimeout(ctx, logStepTimeout)
		defer cancel()
		if ok, err := send(ctx); !ok {
			failed(err)
		}
	})
}

// modLogAdmit counts one automatic post in the group's current minute. Over the cap it counts the
// action for the summary instead and does not admit it. first marks the minute's first post, the only
// one that may take the summary, so a summary never leaves in the minute that skipped its actions.
// With no Redis, or on a Redis error, it admits.
func modLogAdmit(ctx context.Context, chatID int64, action string) (admit, first bool) {
	client := modLogRedis()
	if client == nil {
		return true, false
	}
	lane := modLogAutoLane(chatID, modLogNow().Unix()/60, action == modLogPractice)
	admit, first, err := modLogCount(ctx, client, lane, chatID, action)
	if err != nil {
		return true, false
	}
	return admit, first
}

// modLogCount counts one post in lane, and counts counted as skipped when the post is over the cap.
func modLogCount(
	ctx context.Context, client *redis.Client, lane modLogLane, chatID int64, counted string,
) (admit, first bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, raidRedisTimeout)
	defer cancel()
	var count, others *redis.IntCmd
	if _, err := client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		count = pipe.Incr(ctx, lane.count)
		pipe.Expire(ctx, lane.count, modLogCounterTTL)
		if lane.other != "" {
			others = pipe.Exists(ctx, lane.other)
		}
		return nil
	}); err != nil {
		return false, false, err
	}
	if n := count.Val(); n <= int64(lane.limit) {
		return true, n == 1 && (others == nil || others.Val() == 0), nil
	}
	return false, false, modLogSkip(ctx, client, lane, chatID, counted)
}

// modLogSkip counts one post for the lane's summary.
func modLogSkip(ctx context.Context, client *redis.Client, lane modLogLane, chatID int64, counted string) error {
	// The hash is written before the chat joins the set: modLogTake removes in the other order, so
	// a count added between the two is never left without its chat in the set.
	_, err := client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.HIncrBy(ctx, lane.skip, counted, 1)
		pipe.Expire(ctx, lane.skip, modLogSkipTTL)
		pipe.SAdd(ctx, lane.chats, chatID)
		pipe.Expire(ctx, lane.chats, modLogSkipTTL)
		return nil
	})
	return err
}

// modLogTakeScript reads and deletes a group's skipped counts in one step, so one replica posts them.
var modLogTakeScript = redis.NewScript(`
local counts = redis.call('HGETALL', KEYS[1])
redis.call('DEL', KEYS[1])
return counts`)

// modLogTake takes a group's skipped counts of one lane; empty when there are none or Redis fails.
func modLogTake(ctx context.Context, client *redis.Client, skipKey, chatsKey string, chatID int64) map[string]int {
	ctx, cancel := context.WithTimeout(ctx, raidRedisTimeout)
	defer cancel()
	// A separate command: the set's key is not in the chat's hash slot.
	if err := client.SRem(ctx, chatsKey, chatID).Err(); err != nil {
		return nil
	}
	pairs, err := modLogTakeScript.Run(ctx, client, []string{skipKey}).StringSlice()
	if err != nil {
		return nil
	}
	counts := make(map[string]int, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		if n, err := strconv.Atoi(pairs[i+1]); err == nil && n > 0 {
			counts[pairs[i]] = n
		}
	}
	return counts
}

// modLogSummary posts the group's skipped actions as one post, when there are any. The counts are
// deleted before the send, on purpose: a failed send loses that summary rather than ever repeating
// it, and the records themselves are stored.
func modLogSummary(ctx context.Context, b *gotgbot.Bot, chat *gotgbot.Chat, channelID int64, view logView) {
	client := modLogRedis()
	if client == nil {
		return
	}
	counts := modLogTake(ctx, client, modLogSkipKey(chat.Id), modLogSkipChatsKey, chat.Id)
	if len(counts) == 0 {
		return
	}
	post := logMorePost(view, counts, func(action string) string { return modLogCountKeys[action] })
	modLogSend(ctx, b, chat.Id, 0, channelID, post.html(view, chat, logNow()), nil)
}

// modLogSummaryList words the counts of a summary, largest first, and adds them up.
func modLogSummaryList(tr *i18n.Translator, counts map[string]int, keyOf func(string) string) (list string, total int) {
	names := make([]string, 0, len(counts))
	for name, n := range counts {
		names = append(names, name)
		total += n
	}
	slices.SortFunc(names, func(x, y string) int {
		return cmp.Or(cmp.Compare(counts[y], counts[x]), cmp.Compare(x, y))
	})
	parts := make([]string, 0, len(names))
	for _, name := range names {
		part, _ := tr.GetString(keyOf(name), i18n.TranslationParams{"n": counts[name]})
		parts = append(parts, part)
	}
	return strings.Join(parts, ", "), total
}

// modLogWaiting lists the groups in a lane's set of groups with skipped posts.
func modLogWaiting(ctx context.Context, client *redis.Client, chatsKey string) []int64 {
	listCtx, cancel := context.WithTimeout(ctx, raidRedisTimeout)
	defer cancel()
	members, err := client.SMembers(listCtx, chatsKey).Result()
	if err != nil {
		log.Warnf("[ModRecord] the skipped log posts could not be listed: %s", escalationErrClass(err))
		return nil
	}
	chatIDs := make([]int64, 0, len(members))
	for _, member := range members {
		if chatID, err := strconv.ParseInt(member, 10, 64); err == nil {
			chatIDs = append(chatIDs, chatID)
		}
	}
	return chatIDs
}

// modFlushLogSummaries posts the summary of every group that has skipped posts or events waiting. A
// group with no destination keeps its counts until they expire, so a failed database read deletes
// nothing.
func modFlushLogSummaries(ctx context.Context, b *gotgbot.Bot) {
	if b == nil {
		return
	}
	logFlushEvents(ctx, b)
	client := modLogRedis()
	if client == nil {
		return
	}
	for _, chatID := range modLogWaiting(ctx, client, modLogSkipChatsKey) {
		if ctx.Err() != nil {
			return
		}
		postCtx, done := context.WithTimeout(ctx, modLogPostTimeout)
		if channelID, ok := logChannelOf(postCtx, chatID, logchannels.CategoryAutomated); ok {
			modLogSummary(postCtx, b, modRecordChat(chatID), channelID, logViewOf(postCtx, chatID))
		}
		done()
	}
}
