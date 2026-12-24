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
	"github.com/uasneppy/Xenobot-72/xenobot/utils/actionlog"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// The log channel posts of recordModeration (spec 51.2). Rules and AI post under the automatic
// actions category and everyone else under the admin one. Automatic posts are capped per group and
// minute; the rest are counted in Redis and leave as one summary line. Without Redis every post is
// made.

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
	modrecords.ActionWarn:       "modlog_count_warn",
	modrecords.ActionUnwarn:     "modlog_count_unwarn",
	modrecords.ActionResetWarns: "modlog_count_resetwarns",
	modrecords.ActionMute:       "modlog_count_mute",
	modrecords.ActionUnmute:     "modlog_count_unmute",
	modrecords.ActionKick:       "modlog_count_kick",
	modrecords.ActionBan:        "modlog_count_ban",
	modrecords.ActionUnban:      "modlog_count_unban",
	modrecords.ActionDelete:     "modlog_count_delete",
	modrecords.KindReactions:     "modlog_count_reactions",
	modrecords.KindReactionsKept: "modlog_count_reactions_kept",
	modLogPractice:              "modlog_count_practice",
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

func modLogEventLane(chatID, minute int64) modLogLane {
	return modLogLane{
		count: fmt.Sprintf("xenobot:mod:log:{%d}:e:%d", chatID, minute), limit: logEventsPerMinute,
		skip: fmt.Sprintf("xenobot:mod:logskip:{%d}:e", chatID), chats: modLogEventChatsKey,
	}
}

// modPostLog posts one action to the group's log channel, unless the category is off, no channel is
// linked or the automatic cap is reached. The first post of a minute takes the skipped actions of
// earlier minutes with it, as one summary line before it.
func modPostLog(b *gotgbot.Bot, e modEntry, id int64) {
	auto := e.ActorKind == modrecords.ActorRule || e.ActorKind == modrecords.ActorAI
	category := logchannels.CategoryAdmin
	if auto {
		category = logchannels.CategoryAutomated
	}
	channelID, header, ok := actionlog.Destination(e.Chat, category)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), modLogPostTimeout)
	defer cancel()
	admit, first := true, false
	// Doubtful messages have a daily cap of their own (aispamDoubtClaim) and never wait in a summary.
	if auto && e.Source != modrecords.SourceAIDoubt {
		counted := modrecords.Kind(e.Action, e.Source)
		if e.Practice {
			counted = modLogPractice
		}
		admit, first = modLogAdmit(ctx, e.Chat.Id, counted)
	}
	if !admit {
		return
	}
	tr := modLogTranslator(ctx, e.Chat.Id)
	if first {
		modLogSummary(ctx, b, e.Chat.Id, channelID, header, tr)
	}
	text := header + modLogText(ctx, tr, e, id, auto)
	var markup *gotgbot.InlineKeyboardMarkup
	if e.Evidence != nil {
		text = modLogWithEvidence(text, spamBlock(e.Evidence.Text, e.Evidence.Links))
		if id > 0 {
			markup = spamPostButtons(tr, modrecords.Record{ID: id, Source: e.Source, Practice: e.Practice, TargetIsChat: e.TargetIsChat})
		}
	}
	if reactionSource(e.Source) && id > 0 {
		markup = spamBanOnly(tr, id)
	}
	modLogSend(ctx, b, e.Chat.Id, e.TargetID, channelID, text, markup)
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

// modLogText is the post without the channel's header.
func modLogText(ctx context.Context, tr *i18n.Translator, e modEntry, id int64, auto bool) string {
	tag := "#"
	if auto {
		tag = "#AUTO_"
	}
	kind := modrecords.Kind(e.Action, e.Source)
	var lines []string
	switch kind {
	case modrecords.KindReactions:
		lines = []string{tag + "REACTIONS_REMOVED", recordActionWord(tr, kind)}
	case modrecords.KindReactionsKept:
		lines = []string{tag + "REACTIONS_NOT_REMOVED", recordActionWord(tr, kind)}
	default:
		lines = []string{tag + strings.ToUpper(e.Action)}
	}
	if e.Practice {
		word, _ := tr.GetString("modlog_would_delete")
		lines = []string{"#PRACTICE", word}
	}
	if e.Source == modrecords.SourceAIDoubt {
		word, _ := tr.GetString("modlog_doubt")
		lines = []string{"#AI_NOT_SURE", word}
	}
	line := func(key string, params i18n.TranslationParams) {
		text, _ := tr.GetString(key, params)
		lines = append(lines, text)
	}

	line("modlog_user", i18n.TranslationParams{"user": modLogTarget(e)})
	if admin := modLogAdmin(tr, e); admin != "" {
		line("modlog_admin", i18n.TranslationParams{"admin": admin})
	}
	if key, ok := modLogRuleKeys[e.Source]; ok {
		rule, _ := tr.GetString(key)
		line("modlog_rule", i18n.TranslationParams{"rule": rule})
	}
	if verdict := aispamVerdictWords(tr, e.Category, e.Certainty); verdict != "" {
		line("modlog_verdict", i18n.TranslationParams{"verdict": verdict})
	}
	if e.Reason != "" {
		reason := e.Reason
		if runes := []rune(reason); len(runes) > modrecords.MaxReasonRunes {
			reason = string(runes[:modrecords.MaxReasonRunes])
		}
		line("modlog_reason", i18n.TranslationParams{"reason": html.EscapeString(reason)})
	}
	if e.Until > 0 {
		until := formatChatTime(time.Unix(e.Until, 0), chatClock(ctx, e.Chat.Id), "02.01.2006 15:04")
		line("modlog_until", i18n.TranslationParams{"until": until})
	}
	if id > 0 {
		line("modlog_record", i18n.TranslationParams{"id": strconv.FormatInt(id, 10)})
	}
	return strings.Join(lines, "\n")
}

// modLogTarget names the target: a mention and the ID for a member, the name and the ID for a
// channel, and the ID alone when no name is known.
func modLogTarget(e modEntry) string {
	code := "<code>" + strconv.FormatInt(e.TargetID, 10) + "</code>"
	name := []rune(memberReqStripBidi(e.TargetName))
	if len(name) == 0 {
		return code
	}
	shown := string(name[:min(len(name), memberReqNameCap)])
	if e.TargetIsChat {
		return html.EscapeString(shown) + " (" + code + ")"
	}
	return formatting.MentionHtml(e.TargetID, shown) + " (" + code + ")"
}

// modLogAdmin names who acted in an admin post: a mention of the admin, "an admin" for an anonymous
// one (whose account is never shown) and nobody for a Staff Group, a rule or AI.
func modLogAdmin(tr *i18n.Translator, e modEntry) string {
	switch {
	case e.ActorKind == modrecords.ActorAnonAdmin:
		word, _ := tr.GetString("eventmsg_admin_anon")
		return html.EscapeString(word)
	case e.ActorKind == modrecords.ActorAdmin && e.Actor != nil:
		name := []rune(memberReqStripBidi(e.Actor.FirstName))
		if len(name) == 0 {
			return "<code>" + strconv.FormatInt(e.Actor.Id, 10) + "</code>"
		}
		return formatting.MentionHtml(e.Actor.Id, string(name[:min(len(name), memberReqNameCap)]))
	}
	return ""
}

// modLogSend posts to the log channel within ctx. userID is 0 for a summary. A post Telegram failed
// or refused (the helper answers no message and no error) leaves one Warn line.
func modLogSend(ctx context.Context, b *gotgbot.Bot, chatID, userID, channelID int64, text string, markup *gotgbot.InlineKeyboardMarkup) {
	opts := &gotgbot.SendMessageOpts{
		ParseMode:          formatting.HTML,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	}
	if markup != nil {
		opts.ReplyMarkup = *markup
	}
	sent, err := helpers.SendMessageWithErrorHandlingContext(ctx, b, channelID, text, opts)
	if err == nil && sent != nil {
		return
	}
	class := "refused"
	if err != nil {
		class = escalationErrClass(err)
	}
	log.Warnf("[ModRecord] the log post of chat %d, user %d failed: %s", chatID, userID, class)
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

// modLogSummary posts the group's skipped actions as one line, when there are any. The counts are
// deleted before the send, on purpose: a failed send loses that summary rather than ever repeating
// it, and the records themselves are stored.
func modLogSummary(ctx context.Context, b *gotgbot.Bot, chatID, channelID int64, header string, tr *i18n.Translator) {
	client := modLogRedis()
	if client == nil {
		return
	}
	counts := modLogTake(ctx, client, modLogSkipKey(chatID), modLogSkipChatsKey, chatID)
	if len(counts) == 0 {
		return
	}
	list, total := modLogSummaryList(tr, counts, func(action string) string { return modLogCountKeys[action] })
	text, _ := tr.GetString("modlog_more", i18n.TranslationParams{"n": total, "list": list})
	modLogSend(ctx, b, chatID, 0, channelID, header+text, nil)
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
		chat := modRecordChat(chatID)
		channelID, header, ok := actionlog.Destination(chat, logchannels.CategoryAutomated)
		if !ok {
			continue
		}
		postCtx, done := context.WithTimeout(ctx, modLogPostTimeout)
		modLogSummary(postCtx, b, chatID, channelID, header, modLogTranslator(postCtx, chatID))
		done()
	}
}
