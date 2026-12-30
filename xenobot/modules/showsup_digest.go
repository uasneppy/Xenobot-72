package modules

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// The Weekly Facility Digest (RIT-02): what it reads of the week, its request and its job inside the ritual
// lane. It covers the whole week: every day with logged messages gets a share of the lines, and with Daily
// memory on the points of each day come with them, so a day the message log no longer holds is still told.

const (
	showsUpDigestLookback = 7 * 24 * time.Hour
	// showsUpDigestLineRunes caps one log line, so that no message eats a day's share.
	showsUpDigestLineRunes = 200
	// showsUpDigestShortRunes is the text length under which a line is left out of a day over its share.
	showsUpDigestShortRunes = 20
	// showsUpDigestMaxLines and showsUpDigestMaxChars bound the log lines of one request; Featherless models
	// have a 32K context and no fallback from a request that is too large.
	showsUpDigestMaxLines         = 240
	showsUpDigestMaxChars         = 16000
	showsUpDigestFeatherlessLines = 80
	showsUpDigestFeatherlessChars = 6000
	// showsUpDigestFeatherlessPoints is the most points of one day a Featherless request holds.
	showsUpDigestFeatherlessPoints = 3
)

var (
	// showsUpDigestWindow is how long after its slot a digest may still be sent, never past its weekday, and
	// showsUpDigestRetryWait how long a failed try waits for the next one.
	showsUpDigestWindow    = 3 * time.Hour
	showsUpDigestRetryWait = 30 * time.Minute
)

// chatRitualDigestRun executes one Weekly Facility Digest job inside the ritual lane under StopChat.
func chatRitualDigestRun(ctx, root context.Context, client *redis.Client, task chatRitualTask) (showsUpRitualEnd, string) {
	isoYear, isoWeek, due := showsUpDigestDue(showsUpNow(), chatClock(ctx, task.chatID), task.chatID, task.digestWeekday, task.digestHour)
	if !due || isoYear != task.isoYear || isoWeek != task.isoWeek {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualLost, "outside window"
	}
	if showsUpDigestDone(ctx, client, task.chatID, isoYear, isoWeek) {
		return showsUpRitualLost, "already sent this week"
	}
	if !showsUpTake(ctx, client, showsUpRitualClaimKey(task.chatID, task.kind, task.day), showsUpRitualClaimTTL) {
		return showsUpRitualLost, "claimed elsewhere"
	}
	conv, settings, why := chatDigestAllowed(ctx, &task)
	if why != "" {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualGiveBack, why
	}
	now, loc := showsUpNow(), chatClock(ctx, task.chatID)
	logged, total, err := showsUpDigestLogged(ctx, client, task.chatID, now, loc)
	if err != nil {
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "log unreadable"
	}
	if total < showsUpDigestMinMessages || len(logged) == 0 {
		showsUpCount(&showsUpRitualSilentCount, "ritual", "silent")
		return showsUpRitualGiveBack, "quiet week"
	}
	if end, failWhy := chatRitualPreflight(ctx, client, task, conv.Provider); failWhy != "" {
		// A paused provider and a used budget may pass within the window.
		if end == showsUpRitualGiveBack && failWhy != showsUpRitualCountWhy {
			end = showsUpRitualRetry
		}
		return end, failWhy
	}
	days := showsUpDigestDays(ctx, client, task.chatID, conv, logged, now, loc)
	return showsUpDigestWrite(ctx, root, client, task, conv, settings, days)
}

// showsUpDigestWrite asks the provider for the digest of the days and sends it.
func showsUpDigestWrite(ctx, root context.Context, client *redis.Client, task chatRitualTask, conv chatconv.Settings,
	settings presence.Settings, days []chatprompt.DigestDay,
) (showsUpRitualEnd, string) {
	req, ok := chatDigestRequest(ctx, task, settings, days)
	if !ok {
		showsUpCount(&showsUpRitualSilentCount, "ritual", "silent")
		return showsUpRitualGiveBack, "empty digest request"
	}
	answer, err := chatConverse(ctx, root, chatCall{Lane: chatDigestLane, ChatID: task.chatID}, conv.Provider, req)
	if err != nil {
		if root.Err() != nil || errors.Is(err, context.Canceled) {
			showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
			return showsUpRitualGiveBack, "shutdown"
		}
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		chatRitualWarnProvider(task, err)
		return showsUpRitualRetry, "provider error " + chatErrorClass(err)
	}
	text := ""
	if answer.Outcome != chatRefused {
		text = chatFilterReplyMax(answer.Text, chatprompt.DigestMaxRunes)
	}
	if text == "" {
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualRetry, "no digest"
	}
	guarded, end, why := chatRitualGuardLine(ctx, root, chatDigestLane, task, conv.Provider, req, text,
		chatprompt.DigestMaxRunes, showsUpDigestSalvage)
	switch {
	case why == showsUpRitualGuardWhy:
		return showsUpRitualRetry, why
	case why != "":
		return end, why
	}
	end, why = chatRitualSend(ctx, root, client, task, guarded, nil)
	if why == showsUpRitualRateWhy {
		end = showsUpRitualRetry
	}
	return end, why
}

func chatDigestAllowed(ctx context.Context, task *chatRitualTask) (chatconv.Settings, presence.Settings, string) {
	if presenceIsStaffGroup(task.chatID) {
		return chatconv.Settings{}, presence.Settings{}, "staff group"
	}
	if presenceHushed(task.chatID) {
		return chatconv.Settings{}, presence.Settings{}, "quiet or lockdown"
	}
	conv, err := showsUpRitualOwner(ctx, task.chatID)
	if err != nil || !conv.Enabled || !conv.LogEnabled || !chatProviderConfigured(conv.Provider) {
		return chatconv.Settings{}, presence.Settings{}, "conversations or log off"
	}
	settings, err := showsUpRitualSwitch(ctx, task.chatID)
	if err != nil || !settings.WeeklyDigest {
		return chatconv.Settings{}, presence.Settings{}, "digest off or unreadable"
	}
	task.threadID = settings.RitualThreadID
	return conv, settings, ""
}

var (
	digestMentionPattern = regexp.MustCompile(`@[A-Za-z0-9_]{3,}`)
	digestURLPattern     = regexp.MustCompile(`(?i)\b(?:https?://|t\.me/)\S+`)
)

func showsUpDigestScrubText(raw string) string {
	s := digestMentionPattern.ReplaceAllString(raw, "")
	s = digestURLPattern.ReplaceAllString(s, "")
	cleaned := chatprompt.Clean(s, chatprompt.MaxQuotedRunes)
	if cleaned == "" || lexguard.Check(cleaned).Blocked {
		return ""
	}
	return cleaned
}

func showsUpDigestFormatEntry(entry chatLogEntry) string {
	name := chatprompt.Name(entry.Name)
	if lexguard.Check(name).Blocked {
		name = "Member"
	}
	text := showsUpDigestScrubText(entry.Text)
	if text == "" {
		text = entry.Media
	}
	if text == "" {
		return ""
	}
	if entry.Forwarded {
		text = chatForwardedMark + " " + text
	}
	return chatprompt.Clean(name+": "+text, showsUpDigestLineRunes)
}

// showsUpDigestLine is one formatted log line; short marks one that says little: a bare media tag or a text
// under showsUpDigestShortRunes.
type showsUpDigestLine struct {
	text  string
	short bool
}

// showsUpDigestLogged reads the logged messages of the past 7 days as lines, oldest first under the date of
// the group's day they belong to, with first names only and scrubbed text (no user ID, no @username). total
// counts every logged message of those days.
func showsUpDigestLogged(ctx context.Context, client *redis.Client, chatID int64, now time.Time, loc *time.Location,
) (days map[string][]showsUpDigestLine, total int, err error) {
	rCtx, cancel := context.WithTimeout(ctx, chatLogReadTimeout)
	defer cancel()
	raw, err := chatLogZRevRange(rCtx, client, chatID, 0, -1)
	if err != nil {
		return nil, 0, err
	}
	cutoff := now.Add(-showsUpDigestLookback).Unix()
	days = map[string][]showsUpDigestLine{}
	// Newest first in the ring.
	for _, item := range slices.Backward(raw) {
		var entry chatLogEntry
		if json.Unmarshal([]byte(item), &entry) != nil || entry.At <= 0 || entry.At < cutoff {
			continue
		}
		total++
		line := showsUpDigestFormatEntry(entry)
		if line == "" {
			continue
		}
		text := showsUpDigestScrubText(entry.Text)
		short := utf8.RuneCountInString(text) < showsUpDigestShortRunes
		if text == "" {
			// A media tag that carries a description says something.
			short = !strings.Contains(entry.Media, ":") || utf8.RuneCountInString(entry.Media) < showsUpDigestShortRunes
		}
		date := dayDateOf(time.Unix(entry.At, 0), loc)
		days[date] = append(days[date], showsUpDigestLine{text: line, short: short})
	}
	return days, total, nil
}

func showsUpDigestRunes(lines []showsUpDigestLine) int {
	n := 0
	for _, line := range lines {
		n += utf8.RuneCountInString(line.text)
	}
	return n
}

// showsUpDigestSpread is n of the lines taken evenly over all of them, the first and last among them.
func showsUpDigestSpread(lines []showsUpDigestLine, n int) []showsUpDigestLine {
	switch {
	case n >= len(lines):
		return lines
	case n <= 0:
		return nil
	case n == 1:
		return lines[:1]
	}
	out := make([]showsUpDigestLine, n)
	for i := range out {
		out[i] = lines[i*(len(lines)-1)/(n-1)]
	}
	return out
}

// showsUpDigestFit is one day's lines within its share: all of them when they fit; else the short ones are left
// out (unless nothing else is there) and the rest is taken evenly over the day.
func showsUpDigestFit(lines []showsUpDigestLine, maxLines, maxRunes int) []showsUpDigestLine {
	fits := func(l []showsUpDigestLine) bool { return len(l) <= maxLines && showsUpDigestRunes(l) <= maxRunes }
	if fits(lines) {
		return lines
	}
	telling := slices.DeleteFunc(slices.Clone(lines), func(l showsUpDigestLine) bool { return l.short })
	if len(telling) > 0 {
		lines = telling
	}
	n := min(len(lines), maxLines)
	for n > 0 && !fits(showsUpDigestSpread(lines, n)) {
		n--
	}
	return showsUpDigestSpread(lines, n)
}

// showsUpDigestShare gives every day an equal share of the two budgets; what a day does not use goes to the
// others, so the days that need least of them are served first.
func showsUpDigestShare(days map[string][]showsUpDigestLine, maxLines, maxRunes int) map[string][]string {
	need := func(date string) float64 {
		return max(float64(len(days[date]))/float64(maxLines), float64(showsUpDigestRunes(days[date]))/float64(maxRunes))
	}
	dates := slices.Sorted(maps.Keys(days))
	slices.SortStableFunc(dates, func(a, b string) int { return cmp.Compare(need(a), need(b)) })
	out := make(map[string][]string, len(dates))
	for i, date := range dates {
		left := len(dates) - i
		taken := showsUpDigestFit(days[date], maxLines/left, maxRunes/left)
		maxLines -= len(taken)
		maxRunes -= showsUpDigestRunes(taken)
		for _, line := range taken {
			out[date] = append(out[date], line.text)
		}
	}
	return out
}

// showsUpDigestPoints are the points of the daily memory from the date from on that may be said in front of
// everyone, at most perDay of a day, by date. It is nothing with Daily memory off, while members' messages
// self-destruct (P61-14) and whenever something cannot be read.
func showsUpDigestPoints(ctx context.Context, client *redis.Client, chatID int64, conv chatconv.Settings,
	from string, perDay int,
) map[string][]string {
	if !chatDaysSwitched(chatID, conv) {
		return nil
	}
	loc, err := chatDaysClock(ctx, chatID)
	if err != nil {
		return nil
	}
	if destructs, err := chatDaysSelfDestruct(ctx, chatID); err != nil || destructs {
		return nil
	}
	days, err := daymem.Recent(ctx, chatID, from)
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] the daily memory could not be read for the digest")
		return nil
	}
	var all []daymem.Point
	for _, day := range days {
		all = append(all, day.Points...)
	}
	job := &dayJob{chatID: chatID, client: client}
	gone, err := job.takenBack(ctx, all, dayStart(from, loc).Unix())
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] the daily memory could not be checked for the digest")
		return nil
	}
	out := map[string][]string{}
	for _, day := range days {
		for _, p := range day.Points {
			if p.Fit && !p.Own && !gone(p) && !lexguard.Check(p.Text).Blocked && len(out[day.Date]) < perDay {
				out[day.Date] = append(out[day.Date], p.Text)
			}
		}
	}
	return out
}

// showsUpDigestDays is the week of the digest, oldest first: the seven days up to today, whether or not anything
// is kept of them, and the part of the day before them that is still within the last 7 days.
func showsUpDigestDays(ctx context.Context, client *redis.Client, chatID int64, conv chatconv.Settings,
	logged map[string][]showsUpDigestLine, now time.Time, loc *time.Location,
) []chatprompt.DigestDay {
	maxLines, maxRunes, perDay := showsUpDigestMaxLines, showsUpDigestMaxChars, chatprompt.DayMaxPoints
	if conv.Provider == chatconv.ProviderFeatherless {
		maxLines, maxRunes, perDay = showsUpDigestFeatherlessLines, showsUpDigestFeatherlessChars, showsUpDigestFeatherlessPoints
	}
	today := dayDateOf(now, loc)
	from := dayShift(today, -6)
	lines := showsUpDigestShare(logged, maxLines, maxRunes)
	points := showsUpDigestPoints(ctx, client, chatID, conv, from, perDay)

	dates := slices.Collect(maps.Keys(lines))
	for back := range 7 {
		dates = append(dates, dayShift(today, -back))
	}
	slices.Sort(dates)
	var out []chatprompt.DigestDay
	for _, date := range slices.Compact(dates) {
		day, err := time.Parse(chatDaysDateShape, date)
		if err != nil || date > today {
			continue
		}
		out = append(out, chatprompt.DigestDay{Date: day, Points: points[date], Lines: lines[date]})
	}
	return out
}

// showsUpDigestSalvage keeps what the word guard lets through of a digest it still blocks after the retry: the
// blocked bullets are dropped whole. A text of one line is cleaned sentence by sentence, as a reply is.
func showsUpDigestSalvage(texts []string) (string, bool) {
	if len(texts) == 0 {
		return "", false
	}
	bullet := func(line string) bool {
		line = strings.TrimSpace(line)
		return line != "" && strings.ContainsAny(line[:1], "-*0123456789") || strings.HasPrefix(line, "•")
	}
	lines := strings.Split(texts[0], "\n")
	if !slices.ContainsFunc(lines, bullet) {
		return chatGuardSalvageReply(texts)
	}
	kept := slices.DeleteFunc(slices.Clone(lines), func(line string) bool { return lexguard.Check(line).Blocked })
	clean := strings.TrimSpace(strings.Join(kept, "\n"))
	if !slices.ContainsFunc(kept, bullet) || lexguard.Check(clean).Blocked {
		return "", false
	}
	return clean, true
}

func chatDigestRequest(ctx context.Context, task chatRitualTask, settings presence.Settings, days []chatprompt.DigestDay) (chatRequest, bool) {
	code, language := chatLanguageName(ctx, task.chatID)
	replyLanguage := chatprompt.ReplyLanguageName(code, language)
	title := ""
	if chat, err := chats.GetChatBasicInfoCachedContext(ctx, task.chatID); err == nil && chat != nil {
		title = chat.ChatName
	}
	var loreLines []string
	if settings.LoreEnabled {
		readCtx, cancel := context.WithTimeout(ctx, chatLoreReadTimeout)
		lore, err := chatLoreRead(readCtx, task.chatID)
		cancel()
		if err == nil {
			loreLines = chatFilterLexClean(lore.Items)
			if len(loreLines) > 4 {
				loreLines = loreLines[:4]
			}
		}
	}
	user := chatprompt.DigestUser(title, replyLanguage, days, loreLines)
	if user == "" {
		return chatRequest{}, false
	}
	if reminder := chatprompt.ReplyLanguageReminder(replyLanguage); reminder != "" {
		user += "\n\n" + reminder
	}
	return chatRequest{
		Static:    chatprompt.DigestSystem(task.bot.FirstName),
		User:      user,
		MaxTokens: chatprompt.DigestMaxTokens,
	}, true
}
