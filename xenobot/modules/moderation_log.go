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

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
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
	modLogPerMinute    = 10
	modLogCounterTTL   = 2 * time.Hour
	modLogSkipTTL      = 24 * time.Hour
	modLogSendTimeout  = 10 * time.Second
	modLogSkipChatsKey = "xenobot:mod:logskip:chats"
)

var (
	modLogNow   = time.Now
	modLogRedis = raidRedis
)

// modLogRuleKeys name the rule of a post; a source without one (an admin's command, report,
// reaction or Staff Group action) has no rule line.
var modLogRuleKeys = map[string]string{
	modrecords.SourceFlood:       "modlog_rule_flood",
	modrecords.SourceBlacklist:   "modlog_rule_blacklist",
	modrecords.SourceFwdBlock:    "modlog_rule_fwdblock",
	modrecords.SourceWarnLimit:   "modlog_rule_warnlimit",
	modrecords.SourceRequirement: "modlog_rule_requirement",
	modrecords.SourceCaptcha:     "modlog_rule_captcha",
	modrecords.SourceAISpam:      "modlog_rule_aispam",
	modrecords.SourceNewcomer:    "modlog_rule_newcomer",
	modrecords.SourceRepeat:      "modlog_rule_repeat",
}

// modLogCountKeys are the words of the summary line, one per action.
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
}

func modLogCountKey(chatID, minute int64) string {
	return fmt.Sprintf("xenobot:mod:log:{%d}:%d", chatID, minute)
}

func modLogSkipKey(chatID int64) string {
	return fmt.Sprintf("xenobot:mod:logskip:{%d}", chatID)
}

// modPostLog posts one action to the group's log channel, unless the category is off, no channel is
// linked or the automatic cap is reached.
func modPostLog(b *gotgbot.Bot, e modEntry, id int64) {
	auto := e.ActorKind == modrecords.ActorRule || e.ActorKind == modrecords.ActorAI
	category := logchannels.CategoryAdmin
	if auto {
		category = logchannels.CategoryAutomated
	}
	channelID, header, ok := actionlog.Destination(e.Chat, category)
	if !ok || (auto && !modLogAdmit(e.Chat.Id, e.Action)) {
		return
	}
	tr := modLogTranslator(e.Chat.Id)
	if auto {
		modLogSummary(context.Background(), b, e.Chat.Id, channelID, header, tr)
	}
	modLogSend(context.Background(), b, e.Chat.Id, e.TargetID, channelID, header+modLogText(tr, e, id, auto))
}

// modLogTranslator speaks the group's language.
func modLogTranslator(chatID int64) *i18n.Translator {
	ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
	defer cancel()
	return i18n.MustNewTranslator(lang.GetGroupLanguage(ctx, chatID))
}

// modLogText is the post without the channel's header.
func modLogText(tr *i18n.Translator, e modEntry, id int64, auto bool) string {
	tag := "#"
	if auto {
		tag = "#AUTO_"
	}
	lines := []string{tag + strings.ToUpper(e.Action)}
	line := func(key string, params i18n.TranslationParams) {
		text, _ := tr.GetString(key, params)
		lines = append(lines, text)
	}

	line("modlog_user", i18n.TranslationParams{"user": modLogTarget(e)})
	if key, ok := modLogRuleKeys[e.Source]; ok {
		rule, _ := tr.GetString(key)
		line("modlog_rule", i18n.TranslationParams{"rule": rule})
	}
	if e.Reason != "" {
		reason := e.Reason
		if runes := []rune(reason); len(runes) > modrecords.MaxReasonRunes {
			reason = string(runes[:modrecords.MaxReasonRunes])
		}
		line("modlog_reason", i18n.TranslationParams{"reason": html.EscapeString(reason)})
	}
	if e.Until > 0 {
		until := formatChatTime(time.Unix(e.Until, 0), chatClockOf(e.Chat.Id), "02.01.2006 15:04")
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

// modLogSend posts to the log channel, bounded by modLogSendTimeout. userID is 0 for a summary.
func modLogSend(ctx context.Context, b *gotgbot.Bot, chatID, userID, channelID int64, text string) {
	ctx, cancel := context.WithTimeout(ctx, modLogSendTimeout)
	defer cancel()
	if _, err := helpers.SendMessageWithErrorHandlingContext(ctx, b, channelID, text, &gotgbot.SendMessageOpts{
		ParseMode:          formatting.HTML,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	}); err != nil {
		log.Warnf("[ModRecord] the log post of chat %d, user %d failed: %s", chatID, userID, escalationErrClass(err))
	}
}

// modLogAdmit counts one automatic post in the group's current minute. Over the cap it counts the
// action for the summary instead and reports false. With no Redis, or on a Redis error, it admits.
func modLogAdmit(chatID int64, action string) bool {
	client := modLogRedis()
	if client == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	key := modLogCountKey(chatID, modLogNow().Unix()/60)
	var count *redis.IntCmd
	if _, err := client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		count = pipe.Incr(ctx, key)
		pipe.Expire(ctx, key, modLogCounterTTL)
		return nil
	}); err != nil || count.Val() <= modLogPerMinute {
		return true
	}
	// The hash is written before the chat joins the set: modLogTake removes in the other order, so
	// a count added between the two is never left without its chat in the set.
	_, err := client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.HIncrBy(ctx, modLogSkipKey(chatID), action, 1)
		pipe.Expire(ctx, modLogSkipKey(chatID), modLogSkipTTL)
		pipe.SAdd(ctx, modLogSkipChatsKey, chatID)
		pipe.Expire(ctx, modLogSkipChatsKey, modLogSkipTTL)
		return nil
	})
	return err != nil
}

// modLogTakeScript reads and deletes a group's skipped counts in one step, so one replica posts them.
var modLogTakeScript = redis.NewScript(`
local counts = redis.call('HGETALL', KEYS[1])
redis.call('DEL', KEYS[1])
return counts`)

// modLogTake takes a group's skipped counts by action; empty when there are none or Redis fails.
func modLogTake(ctx context.Context, client *redis.Client, chatID int64) map[string]int {
	ctx, cancel := context.WithTimeout(ctx, raidRedisTimeout)
	defer cancel()
	// A separate command: the set's key is not in the chat's hash slot.
	if err := client.SRem(ctx, modLogSkipChatsKey, chatID).Err(); err != nil {
		return nil
	}
	pairs, err := modLogTakeScript.Run(ctx, client, []string{modLogSkipKey(chatID)}).StringSlice()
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

// modLogSummary posts the group's skipped actions as one line, when there are any.
func modLogSummary(ctx context.Context, b *gotgbot.Bot, chatID, channelID int64, header string, tr *i18n.Translator) {
	client := modLogRedis()
	if client == nil {
		return
	}
	counts := modLogTake(ctx, client, chatID)
	if len(counts) == 0 {
		return
	}
	actions := make([]string, 0, len(counts))
	total := 0
	for action, n := range counts {
		actions = append(actions, action)
		total += n
	}
	slices.SortFunc(actions, func(x, y string) int {
		return cmp.Or(cmp.Compare(counts[y], counts[x]), cmp.Compare(x, y))
	})
	parts := make([]string, 0, len(actions))
	for _, action := range actions {
		part, _ := tr.GetString(modLogCountKeys[action], i18n.TranslationParams{"n": counts[action]})
		parts = append(parts, part)
	}
	text, _ := tr.GetString("modlog_more", i18n.TranslationParams{"n": total, "list": strings.Join(parts, ", ")})
	modLogSend(ctx, b, chatID, 0, channelID, header+text)
}

// modFlushLogSummaries posts the summary of every group that has skipped posts waiting. A group
// whose channel or category is gone loses its counts.
//
//nolint:unused // the hourly sweep calls it (Phase 51, Task 7)
func modFlushLogSummaries(ctx context.Context, b *gotgbot.Bot) {
	client := modLogRedis()
	if client == nil || b == nil {
		return
	}
	listCtx, cancel := context.WithTimeout(ctx, raidRedisTimeout)
	members, err := client.SMembers(listCtx, modLogSkipChatsKey).Result()
	cancel()
	if err != nil {
		log.Warnf("[ModRecord] the skipped log posts could not be listed: %s", escalationErrClass(err))
		return
	}
	for _, member := range members {
		if ctx.Err() != nil {
			return
		}
		chatID, err := strconv.ParseInt(member, 10, 64)
		if err != nil {
			continue
		}
		chat := &gotgbot.Chat{Id: chatID, Type: "supergroup", Title: chats.GetChatSettings(chatID).ChatName}
		channelID, header, ok := actionlog.Destination(chat, logchannels.CategoryAutomated)
		if !ok {
			modLogTake(ctx, client, chatID)
			continue
		}
		modLogSummary(ctx, b, chatID, channelID, header, modLogTranslator(chatID))
	}
}
