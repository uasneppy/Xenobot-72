package modules

import (
	"context"
	"hash/fnv"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/federations"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
)

// The log posts about AI decisions, lockdown, federations, locks and member requirements. Each is made
// where the thing is known to have happened.

// logReasonRunes bounds a federation ban's reason in a post.
const logReasonRunes = 500

// logSpamDecision posts what an admin decided about a message the AI filter judged; button is the
// label of the button they pressed.
func logSpamDecision(b *gotgbot.Bot, rec modrecords.Record, presser gotgbot.User, anonymous bool, button string) {
	by := logActor{User: &presser, Anonymous: anonymous}
	logAction(b, modRecordChat(rec.ChatID), logchannels.CategoryAdmin, func(v logView) logPost {
		_, whom := logSubjectID(rec.TargetID)(v)
		return logPost{
			Icon: "🧠", Tag: "log_t_spam_decision", IDs: []int64{rec.TargetID, by.id()},
			Lines: []logLine{
				{"log_l_who", by.html(v)},
				{"log_l_action", html.EscapeString(logWord(v.Tr, button, nil))},
				{"log_l_whom", whom},
				{"log_l_record", "#" + strconv.FormatInt(rec.ID, 10)},
			},
		}
	})
}

// spamDecisionButton is the label of the button of what on rec.
func spamDecisionButton(rec *modrecords.Record, what string) string {
	doubt := rec.Source == modrecords.SourceAIDoubt
	switch {
	case what == spamRight && doubt:
		return "spam_btn_spam"
	case what == spamRight:
		return "spam_btn_right"
	case what == spamRepost:
		return "spam_btn_repost"
	case doubt:
		return "spam_btn_fine"
	}
	return "spam_btn_not_spam"
}

// logLockdownLifted posts the lift of row: every door lifts through liftLockdownRow, so one lift has
// one post.
func logLockdownLifted(b *gotgbot.Bot, row models.ChatLockdown, by logActor, res lockdownLiftResult) {
	chat := &gotgbot.Chat{Id: row.ChatID, Type: "supergroup", Title: row.ChatTitle}
	if chat.Title == "" {
		chat = modRecordChat(row.ChatID)
	}
	since := row.CreatedAt
	if row.LockedAt != nil {
		since = *row.LockedAt
	}
	lasted := int64(logNow().Sub(since) / time.Second)
	logAction(b, chat, logchannels.CategoryAdmin, func(v logView) logPost {
		shown := logShownActor(b, row.ChatID, by)
		post := logPost{Icon: "🔓", Tag: "log_t_lockdown_lifted", IDs: []int64{shown.id()}, Lines: []logLine{
			{"log_l_who", shown.html(v)},
			{"log_l_duration", logLength(v.Tr, lasted)},
		}}
		if res.Unbanning > 0 {
			post.Lines = append(post.Lines, logLine{"log_l_unbanning", strconv.FormatInt(res.Unbanning, 10)})
		}
		if res.ManualChange {
			post.Body = html.EscapeString(logWord(v.Tr, "log_w_manual_change", nil))
		}
		return post
	})
}

// logLinkRevoked posts that the raid's invite link was revoked; the link itself is never shown.
func logLinkRevoked(b *gotgbot.Bot, chatID int64, presser gotgbot.User) {
	logAction(b, modRecordChat(chatID), logchannels.CategoryAdmin, func(v logView) logPost {
		by := logShownActor(b, chatID, logActorOf(nil, &presser))
		return logPost{
			Icon: "🔗", Tag: "log_t_link_revoked", IDs: []int64{by.id()},
			Lines: []logLine{{"log_l_who", by.html(v)}},
		}
	})
}

// logFedPost is a federation ban or unban that took effect in a group.
func logFedPost(v logView, tag, fedName string, userID int64, whom, reason string) logPost {
	return logPost{Icon: "🌐", Tag: tag, IDs: []int64{userID}, Tags: []string{"AUTO"}, Lines: []logLine{
		{"log_l_whom", whom},
		{"log_l_federation", logText(fedName, memberReqNameCap)},
		{"log_l_reason", logText(reason, logReasonRunes)},
	}}
}

// logFedClaimTTL covers an /fban's fan-out.
const logFedClaimTTL = time.Hour

// logFedClaim claims the one post a group gets of a federation ban, which both the passive ban and the
// /fban fan-out would make. The ban's own row and reason are part of the claim, so a new ban after an
// /unfban, or a new reason, is told again.
func logFedClaim(ctx context.Context, chatID, userID int64, ban *models.FederationBan) bool {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strconv.FormatInt(ban.CreatedAt.UnixNano(), 10) + "\x00" + ban.Reason))
	return logClaimFor(ctx, "fedban", chatID, userID, int64(h.Sum64()), logFedClaimTTL)
}

// logPassiveFedBan posts the ban of a federation banned member seen in chat. A burst of their
// messages bans them more than once and posts once.
func logPassiveFedBan(
	ctx context.Context, b *gotgbot.Bot, chat *gotgbot.Chat, userID int64, name, username, sourceFed string,
	ban *models.FederationBan,
) {
	if !logFedClaim(ctx, chat.Id, userID, ban) {
		return
	}
	logEvent(b, chat, logchannels.CategoryAutomated, logKindBan, func(v logView) logPost {
		readCtx, done := context.WithTimeout(context.Background(), logStepTimeout)
		defer done()
		fedName := sourceFed
		if fed := federations.GetFedContext(readCtx, sourceFed); fed != nil {
			fedName = fed.Name
		}
		return logFedPost(v, "log_t_fedban", fedName, userID, logNamed(userID, name, username), ban.Reason)
	})
}

// logFedFanout posts, in a group an /fban or /unfban took effect in, that it did. The post is made
// by the log's own goroutine, so a slow group holds up no other.
func logFedFanout(b *gotgbot.Bot, fed *models.Federation, userID int64, reason string, ban bool) func(chatID int64) {
	tag := "log_t_fedunban"
	if ban {
		tag = "log_t_fedban"
	}
	return func(chatID int64) {
		if ban {
			ctx, cancel := context.WithTimeout(context.Background(), logStepTimeout)
			defer cancel()
			record := federations.GetFedBanContext(ctx, fed.FedID, userID)
			if record != nil && !logFedClaim(ctx, chatID, userID, record) {
				return
			}
		}
		logEvent(b, modRecordChat(chatID), logchannels.CategoryAutomated, logKindBan, func(v logView) logPost {
			_, whom := logSubjectID(userID)(v)
			return logFedPost(v, tag, fed.Name, userID, whom, reason)
		})
	}
}

// logLockRule is the rule line of the lock of kind, named as its page names it.
func logLockRule(v logView, kind string) logLine {
	name := kind
	for _, row := range settingsLockRows {
		if row.Kind == kind {
			name = logWord(v.Tr, row.NameKey, nil)
			break
		}
	}
	return logLine{"log_l_rule", html.EscapeString(logWord(v.Tr, "log_w_lock", map[string]any{"name": name}))}
}

// logLockDelete posts a message a lock removed, with its text while the log takes message texts.
func logLockDelete(b *gotgbot.Bot, ctx *ext.Context, msg *gotgbot.Message, kind string) {
	sender := ctx.EffectiveSender
	id := sender.Id()
	whom := logNamed(id, sender.Name(), sender.Username())
	if sender.Chat == nil {
		whom = logUser(sender.User)
	}
	text := strings.TrimSpace(chatLogMediaTag(msg) + " " + logCut(chatMessageText(msg), logTextRunes))
	chat := msg.Chat
	logEvent(b, &chat, logchannels.CategoryAutomated, logKindDelete, func(v logView) logPost {
		post := logPost{Icon: "🗑", Tag: "DELETE", IDs: []int64{id}, Tags: []string{"AUTO"}, Lines: []logLine{
			{"log_l_whom", whom}, logLockRule(v, kind),
		}}
		readCtx, done := context.WithTimeout(context.Background(), logStepTimeout)
		defer done()
		if logKeepsTexts(readCtx, chat.Id) {
			post.Evidence = text
		}
		return post
	})
}

// logBotLockBan posts the ban of a bot the anti-bot lock removed; by is who added it.
func logBotLockBan(b *gotgbot.Bot, chat *gotgbot.Chat, bot gotgbot.User, by logActor) {
	logEvent(b, chat, logchannels.CategoryAutomated, logKindBan, func(v logView) logPost {
		return logPost{Icon: "🚷", Tag: "BAN", IDs: []int64{bot.Id, by.id()}, Tags: []string{"AUTO"}, Lines: []logLine{
			{"log_l_whom", logUser(&bot)}, logLockRule(v, "bots"), {"log_l_added_by", by.html(v)},
		}}
	})
}

// logRequirementFixed posts that a muted member met the requirements and was let back.
func logRequirementFixed(b *gotgbot.Bot, chat gotgbot.Chat, member gotgbot.User, rules int) {
	logEvent(b, &chat, logchannels.CategoryAdmin, logKindRequirement, func(v logView) logPost {
		return logPost{Icon: "✅", Tag: "log_t_requirement_fixed", IDs: []int64{member.Id}, Lines: []logLine{
			{"log_l_who", logUser(&member)},
			{"log_l_rule", html.EscapeString(memberReqRulesText(v.Tr, rules))},
		}}
	})
}

// logRequirementPause posts that the chat's requirement punishments are paused.
func logRequirementPause(b *gotgbot.Bot, chatID int64, perMinute int, pause time.Duration) {
	logEvent(b, modRecordChat(chatID), logchannels.CategoryAdmin, logKindRequirement, func(v logView) logPost {
		return logPost{Icon: "⏸", Tag: "log_t_requirement_pause", Lines: []logLine{
			{"log_l_rule", html.EscapeString(logWord(v.Tr, "modlog_rule_requirement", nil))},
			{"log_l_count", strconv.Itoa(perMinute)},
			{"log_l_duration", html.EscapeString(v.span(int64(pause / time.Second)))},
		}}
	})
}
