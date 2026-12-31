package modules

import (
	"context"
	"errors"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// /modlog <question>: an administrator asks the group's own moderation records in plain words and
// gets the answer in private; the group sees one line that it was sent. It only reads. It runs on the
// brief queue and worker, so StopChat covers it, with its own cooldown, hourly budgets and usage
// lane. The bot counts in Go, the model only words the answer. No user ID, username, message text or
// evidence reaches the provider, and an anonymous admin is never named.

const (
	// chatModlogDays is how far back the records are read.
	chatModlogDays = 30
	// chatModlogSayAllowance gates the used-up line apart from the briefs' own.
	chatModlogSayAllowance = "modlog_allowance"
)

var (
	// chatModlogCooldown is the least time between two questions of one admin in one group.
	chatModlogCooldown = 20 * time.Second
	// The hourly budgets: one admin, one group, the whole bot.
	chatModlogUserHourlyBudget   int64 = 6
	chatModlogChatHourlyBudget   int64 = 20
	chatModlogGlobalHourlyBudget int64 = 200
	// The most record lines and runes sent, and the most rows the counts are taken over.
	chatModlogMaxRows  = 200
	chatModlogMaxRunes = 24000
	chatModlogMaxRead  = 5000

	// chatModlogRead reads the records; a variable only so a test can make it fail.
	chatModlogRead = modrecords.ListSince
)

var chatModlogHandle = regexp.MustCompile(`@[A-Za-z0-9_]{4,32}`)

var chatModlogNumber = regexp.MustCompile(`\d{7,}`)

// modlogCommand answers /modlog. Its authority is the descriptor's live check of the sender, so this
// body is never entered for an anonymous first message. It checks, in order, a group and a sender
// that counts, the question (none answers the usage) and the gate, then queues the job.
func (moduleStruct) modlogCommand(c *helpers.CommandContext) error {
	msg, chat := c.Msg, c.Chat
	if chat.Type != "group" && chat.Type != "supergroup" {
		return ext.EndGroups
	}
	userID, ok := raidFloodSenderCounts(c.Bot, c.Ctx)
	if !ok || c.User.IsBot {
		return ext.EndGroups
	}
	question := chatprompt.Clean(chatCommandArgument(chatMessageText(msg)), chatprompt.ModlogMaxQuestionRunes)
	if question == "" {
		chatReplyText(c, "brief_modlog_usage")
		return ext.EndGroups
	}
	provider, replyKey, open := chatModlogGate(c.Bot, chat.Id, userID)
	if !open {
		if replyKey != "" {
			chatReplyText(c, replyKey)
		}
		return ext.EndGroups
	}
	job := chatBriefJob{
		bot: c.Bot, chatID: chat.Id, chatTitle: chat.Title, userID: userID, messageID: msg.MessageId,
		provider: provider, kind: chatBriefModlog, dest: chatconv.JudgeToPrivate, question: question,
	}
	if msg.IsTopicMessage {
		job.threadID = msg.MessageThreadId
	}
	chatBriefEnqueue(job)
	return ext.EndGroups
}

// modlogAnon is the re-entry of /modlog after an anonymous admin's proof tap; the tapper asks and
// receives the answer.
func modlogAnon(b *gotgbot.Bot, ctx *ext.Context) error {
	c, err := helpers.BuildCommandContext(b, ctx)
	if err != nil {
		return ext.EndGroups
	}
	return chatModule.modlogCommand(c)
}

// chatModlogGate is the briefs' gate with the owner's Conversations switch in place of the Message
// log: the server can run conversations, the setting (an error answers nothing), the switch, the
// stored provider, Redis (none answers nothing) and the AI audience.
func chatModlogGate(b *gotgbot.Bot, chatID, userID int64) (provider, replyKey string, open bool) {
	if !chatAnyProviderConfigured() {
		return "", "brief_unavailable", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatWatchTimeout)
	defer cancel()
	settings, err := chatSettingsLookup(ctx, chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] the conversation setting could not be read, no records answer")
		return "", "", false
	}
	switch {
	case !settings.Enabled:
		return "", "chat_off_hint", false
	case !chatProviderConfigured(settings.Provider):
		return "", "brief_unavailable", false
	case chatRedisClient() == nil:
		return "", "", false
	case !chatAudienceAllows(ctx, b, settings.Audience, chatID, userID):
		return "", "", false
	}
	return settings.Provider, "", true
}

// chatModlogCooldownKey is one admin's cooldown in one group.
func chatModlogCooldownKey(chatID, userID int64) string {
	return chatKeyPrefix + "modlog:cd:{" + strconv.FormatInt(chatID, 10) + "}:" + strconv.FormatInt(userID, 10)
}

// chatModlogProcess writes and sends one answer, in order: Redis and the provider, the cooldown, the
// records (none answers so without a provider call), the breaker, the budgets, the request, the one
// provider call, the answer's text and its private delivery.
func chatModlogProcess(job chatBriefJob) {
	root := chatContext()
	ctx, cancel := context.WithTimeout(root, chatJobTimeout)
	defer cancel()
	chat := job.asChat()

	client := chatRedisClient()
	if client == nil || !chatProviderConfigured(job.provider) {
		chatBriefShedCount.Add(1)
		return
	}
	if !chatClaimCooldown(ctx, client, chatModlogCooldownKey(job.chatID, job.userID), chatModlogCooldown) {
		chatBriefShedCount.Add(1)
		return
	}
	loc := chatClock(ctx, job.chatID)
	now := time.Now()
	records, err := chatModlogRead(ctx, job.chatID, now.AddDate(0, 0, -chatModlogDays), chatModlogMaxRead+1)
	if err != nil {
		chatBriefFailedCount.Add(1)
		log.WithField("chat_id", job.chatID).Warnf("[Chat] the moderation records could not be read: %s", escalationErrClass(err))
		chatSayGated(ctx, job.bot, client, chat, chatBriefSaidMalfunction, "brief_malfunction", chatMalfunctionGate)
		return
	}
	code := lang.GetUserLanguage(ctx, job.userID)
	if len(records) == 0 {
		header := chatModlogHeader(code, job.chatTitle)
		chatDeliverPrivate(ctx, job, client, []string{header + "\n\n" + chatCannedTextWithLang(code, "brief_modlog_empty")}, false)
		return
	}
	breaker := chatBreaker(job.provider)
	if breaker.isPaused(job.chatID, raidNow()) {
		chatBriefShedCount.Add(1)
		chatSayGated(ctx, job.bot, client, chat, chatBriefSaidMalfunction, "brief_malfunction", chatMalfunctionGate)
		return
	}
	switch chatReserveWith(client, job.chatID, job.userID, "modlog:b",
		chatModlogUserHourlyBudget, chatModlogChatHourlyBudget, chatModlogGlobalHourlyBudget) {
	case chatBudgetCapped:
		chatBriefCappedCount.Add(1)
		chatSayGated(ctx, job.bot, client, chat, chatModlogSayAllowance, "brief_allowance", chatAllowanceGate)
		return
	case chatBudgetFault:
		chatBriefShedCount.Add(1)
		return
	}
	chatSendTyping(ctx, job.bot, chat)

	more := len(records) > chatModlogMaxRead
	if more {
		records = records[:chatModlogMaxRead]
	}
	names := chatModlogNamesOf(job.chatID, records)
	lines := chatModlogLines(records, names, loc)
	omittedNote := ""
	if len(lines) < len(records) || more {
		omittedNote = "Only the newest " + strconv.Itoa(len(lines)) + " records are listed; older ones were left out."
		if more {
			omittedNote += " The totals count only the newest " + strconv.Itoa(len(records)) + "."
		}
	}
	languageName, err := i18n.MustNewTranslator(code).GetString("language_name")
	if err != nil || strings.TrimSpace(languageName) == "" {
		languageName = code
	}
	request := chatRequest{
		Static:  chatprompt.ModlogInstruction,
		Dynamic: chatprompt.ModlogDynamic(job.chatTitle, languageName, formatChatTime(now, loc, "2006-01-02 15:04")),
		User: chatprompt.ModlogUser(chatModlogTotals(records, now, loc), lines, omittedNote,
			chatModlogScrubQuestion(job.question, names)),
		MaxTokens: chatprompt.ModlogMaxTokens,
	}
	answer, err := chatConverse(ctx, root, chatCall{Lane: aiusage.LaneModlog, ChatID: job.chatID}, job.provider, request)
	if err != nil {
		if root.Err() != nil || errors.Is(err, context.Canceled) {
			chatBriefShedCount.Add(1)
			return
		}
		chatBriefFailedCount.Add(1)
		chatRecordFailure(chat, err)
		chatSayGated(ctx, job.bot, client, chat, chatBriefSaidMalfunction, "brief_malfunction", chatMalfunctionGate)
		return
	}
	breaker.clear(job.chatID)
	chatModlogFinish(ctx, root, job, client, request, answer, code, len(lines), omittedNote != "")
}

// chatModlogFinish filters, guards, splits and frames the answer and sends it in private.
func chatModlogFinish(ctx, root context.Context, job chatBriefJob, client *redis.Client, request chatRequest,
	answer chatAnswer, code string, listed int, omitted bool,
) {
	chat := job.asChat()
	if answer.Outcome == chatRefused {
		chatBriefRefusedCount.Add(1)
		chatBriefSay(ctx, job, "brief_refused")
		return
	}
	parts := chatBriefExtractParts(answer)
	if len(parts) == 0 {
		chatBriefFailedCount.Add(1)
		chatSayGated(ctx, job.bot, client, chat, chatBriefSaidMalfunction, "brief_malfunction", chatMalfunctionGate)
		return
	}
	parts, _, status := chatBriefGuardParts(ctx, root, job, request, parts)
	switch status {
	case chatGuardShutdown:
		chatBriefShedCount.Add(1)
		return
	case chatGuardDropped:
		chatSayGated(ctx, job.bot, client, chat, chatBriefSaidMalfunction, "brief_malfunction", chatMalfunctionGate)
		return
	}
	for i := range parts {
		parts[i] = html.EscapeString(parts[i])
	}
	closing := chatCannedTextWithLang(code, "brief_modlog_notice")
	if omitted {
		if text, err := i18n.MustNewTranslator(code).GetString("brief_modlog_omitted", i18n.TranslationParams{"n": listed}); err == nil {
			closing = strings.TrimSpace(text) + "\n" + closing
		}
	}
	chatDeliverPrivate(ctx, job, client, chatBriefMessages(chatModlogHeader(code, job.chatTitle), parts, closing), false)
}

// chatModlogHeader is the first line of the private answer, in the asker's language.
func chatModlogHeader(code, title string) string {
	text, err := i18n.MustNewTranslator(code).GetString("brief_modlog_header", i18n.TranslationParams{
		"group": html.EscapeString(chatprompt.Clean(title, chatprompt.MaxTitleRunes)),
	})
	if err != nil {
		return ""
	}
	return strings.TrimSpace(text)
}

// chatModlogNames are the labels of the people in the records and the usernames that stand for them.
type chatModlogNames struct {
	labels    map[int64]string
	usernames map[string]int64
}

// chatModlogNamesOf gives everybody the newest records name one label each, numbered when two share
// a name (chatBriefLabels). A target is a first name (a channel keeps its title); a name that is
// unknown or that the word guard blocks becomes the neutral member label. Only the acting admin of
// an admin record has a name: anonymous admins, rules, the AI and staff are named by their kind.
func chatModlogNamesOf(chatID int64, records []modrecords.Record) chatModlogNames {
	var ids []int64
	channel := map[int64]bool{}
	seen := map[int64]bool{}
	add := func(id int64) {
		if id != 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, r := range records[:min(len(records), chatModlogMaxRows)] {
		add(r.TargetID)
		channel[r.TargetID] = r.TargetIsChat
		if r.ActorKind == modrecords.ActorAdmin {
			add(r.ActorID)
		}
	}
	rows, err := user.FindUsersByIDs(ids)
	if err != nil {
		rows = nil
	}
	out := chatModlogNames{usernames: map[string]int64{}}
	memberWord := chatCannedText(chatID, "brief_member_label")
	var entries []chatLogEntry
	unknown := 0
	for _, id := range ids {
		row := rows[id]
		username, name := row.UserName, row.Name
		if channel[id] {
			if u, n, found := extraction.GetUserInfo(id); found {
				username, name = u, n
			}
		} else if fields := strings.Fields(name); len(fields) > 0 {
			name = fields[0]
		}
		if username != "" {
			out.usernames[strings.ToLower(username)] = id
		}
		if strings.TrimSpace(name) == "" {
			unknown++
			name = memberWord + " " + strconv.Itoa(unknown)
		}
		// A name must not look like the end of a field of a record line.
		entries = append(entries, chatLogEntry{UserID: id, Name: strings.ReplaceAll(name, "|", "/")})
	}
	out.labels = chatBriefLabels(chatBriefNeutralNames(entries, memberWord))
	return out
}

// chatModlogText is a reason as the provider gets it: one line, without handles, links to people,
// long numbers or the separator of a record line.
func chatModlogText(s string) string {
	s = spamScrub(chatprompt.Clean(s, modrecords.MaxReasonRunes))
	return strings.NewReplacer("|", "/", "[", "(", "]", ")", "\"", "'").Replace(s)
}

// chatModlogScrubQuestion replaces the handles and IDs an admin typed with the names the records use,
// and any other one with a neutral word.
func chatModlogScrubQuestion(question string, names chatModlogNames) string {
	label := func(id int64) string {
		if name := names.labels[id]; name != "" {
			return name
		}
		return "someone"
	}
	question = chatModlogHandle.ReplaceAllStringFunc(question, func(handle string) string {
		return label(names.usernames[strings.ToLower(handle[1:])])
	})
	question = chatModlogNumber.ReplaceAllStringFunc(question, func(number string) string {
		id, err := strconv.ParseInt(number, 10, 64)
		if err != nil {
			return "someone"
		}
		return label(id)
	})
	return spamScrub(question)
}

var chatModlogSources = map[string]string{
	modrecords.SourceCommand:      "admin command",
	modrecords.SourceReport:       "report card",
	modrecords.SourceFlood:        "antiflood",
	modrecords.SourceBlacklist:    "blocked word",
	modrecords.SourceFwdBlock:     "blocked forward source",
	modrecords.SourceWarnLimit:    "warn limit reached",
	modrecords.SourceRequirement:  "member requirements",
	modrecords.SourceCaptcha:      "captcha failed",
	modrecords.SourceAISpam:       "AI spam filter",
	modrecords.SourceNewcomer:     "newcomer rule",
	modrecords.SourceRepeat:       "repeated messages rule",
	modrecords.SourceReaction:     "reaction spam rule",
	modrecords.SourceReactionKept: "reaction spam rule, nothing removed",
	modrecords.SourceStaff:        "staff action",
	modrecords.SourceSpamMark:     "text marked as spam before",
	modrecords.SourceAIDoubt:      "AI spam filter was unsure",
	modrecords.SourceAbuseAlert:   "abuse alert, nothing was done",
}

var chatModlogKinds = map[string]string{
	modrecords.KindReactions:     "reactions removed",
	modrecords.KindReactionsKept: "reactions not removed",
	modrecords.ActionResetWarns:  "warns reset",
	modrecords.ActionUnwarn:      "warn removed",
	modrecords.ActionDelete:      "message deleted",
}

// chatModlogKind words what a record did. A practice record did nothing: a doubt or an abuse alert only
// flagged the message, and any other practice deletion only would have happened.
func chatModlogKind(r modrecords.Record) string {
	if r.Practice && r.Action == modrecords.ActionDelete {
		if r.Source == modrecords.SourceAIDoubt || r.Source == modrecords.SourceAbuseAlert {
			return "message flagged"
		}
		return "message would have been deleted"
	}
	kind := modrecords.Kind(r.Action, r.Source)
	if word, ok := chatModlogKinds[kind]; ok {
		return word
	}
	return kind
}

// chatModlogLine is one record as one line.
func chatModlogLine(r modrecords.Record, names chatModlogNames, loc *time.Location) string {
	fields := []string{formatChatTime(r.CreatedAt, loc, "2006-01-02 15:04"), chatModlogKind(r), "source: " + chatModlogSources[r.Source]}
	target := names.labels[r.TargetID]
	if r.TargetIsChat {
		target += " (a channel)"
	}
	fields = append(fields, "about: "+target)
	switch r.ActorKind {
	case modrecords.ActorAdmin:
		fields = append(fields, "done by admin: "+names.labels[r.ActorID])
	case modrecords.ActorAnonAdmin:
		fields = append(fields, "done by: an admin")
	case modrecords.ActorStaff:
		fields = append(fields, "done by: staff")
	default:
		fields = append(fields, "done by: the bot")
	}
	if r.UntilAt != nil {
		fields = append(fields, "until "+formatChatTime(*r.UntilAt, loc, "2006-01-02 15:04"))
	}
	if r.Practice {
		fields = append(fields, "practice: nothing was done")
	}
	if r.Overturned {
		fields = append(fields, "an admin called this wrong")
	}
	if reason := chatModlogText(r.Reason); reason != "" {
		fields = append(fields, `reason: "`+reason+`"`)
	}
	return chatprompt.NeutralizeReplyTags(strings.Join(fields, " | "))
}

// chatModlogLines are the newest records as lines, at most chatModlogMaxRows and chatModlogMaxRunes.
func chatModlogLines(records []modrecords.Record, names chatModlogNames, loc *time.Location) []string {
	var lines []string
	used := 0
	for _, r := range records[:min(len(records), chatModlogMaxRows)] {
		line := chatModlogLine(r, names, loc)
		used += len([]rune(line)) + 1
		if used > chatModlogMaxRunes {
			break
		}
		lines = append(lines, line)
	}
	return lines
}

// chatModlogCounts renders a tally as "name: n" in name order.
func chatModlogCounts(tally map[string]int) string {
	names := make([]string, 0, len(tally))
	for name := range tally {
		names = append(names, name)
	}
	slices.Sort(names)
	for i, name := range names {
		names[i] = name + ": " + strconv.Itoa(tally[name])
	}
	return strings.Join(names, ", ")
}

// chatModlogTotals counts the records so that the model does not: by action and by source over all of
// them, and by action for each of the last 7 calendar days of the group's zone. Practice records did
// nothing, so they are only counted apart.
func chatModlogTotals(records []modrecords.Record, now time.Time, loc *time.Location) string {
	actions, sources := map[string]int{}, map[string]int{}
	days := map[string]map[string]int{}
	practice, overturned := map[string]int{}, 0
	practiced := 0
	for _, r := range records {
		if r.Practice {
			practiced++
			practice[chatModlogKind(r)]++
			continue
		}
		if r.Overturned {
			overturned++
		}
		actions[chatModlogKind(r)]++
		sources[chatModlogSources[r.Source]]++
		day := r.CreatedAt.In(loc).Format("2006-01-02")
		if days[day] == nil {
			days[day] = map[string]int{}
		}
		days[day][chatModlogKind(r)]++
	}
	var b strings.Builder
	b.WriteString("By action: " + chatModlogCounts(actions))
	b.WriteString("\nBy source: " + chatModlogCounts(sources))
	b.WriteString("\nOf these, called wrong by an admin: " + strconv.Itoa(overturned))
	b.WriteString("\nPractice records (nothing was done, not counted above): " + strconv.Itoa(practiced))
	if practiced > 0 {
		b.WriteString(" (" + chatModlogCounts(practice) + ")")
	}
	today := now.In(loc)
	for i := range 7 {
		day := today.AddDate(0, 0, -i).Format("2006-01-02")
		counts := chatModlogCounts(days[day])
		if counts == "" {
			counts = "nothing"
		}
		b.WriteString("\n" + day + ": " + counts)
	}
	return b.String()
}
