package modules

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/holidays"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// Holiday greetings (docs/superpowers/specs/2026-12-31-holiday-greetings-design.md). A group with Holidays on
// gets one greeting per holiday of its country: at 00:00 local for New Year, else at 09:00. The text is written
// a few minutes early (chatHolidayPrepKind) and sent at the slot (chatHolidayKind), both on the ritual lane.
// Member notes are never read here.

const (
	chatHolidayKind     = "holiday"
	chatHolidayPrepKind = "holiday-prep"
)

var (
	// showsUpHolidayLead is how early a greeting is written and showsUpHolidayWindow how late it may still go out.
	showsUpHolidayLead   = 10 * time.Minute
	showsUpHolidayWindow = 30 * time.Minute
	// showsUpHolidayArm is how close to the slot a tick arms the exact timer: just over one tick. The slack keeps a
	// timer from reading a clock that is still a moment before the slot.
	showsUpHolidayArm   = 65 * time.Second
	showsUpHolidaySlack = 100 * time.Millisecond
	// showsUpHolidayTextTTL is how long a prepared greeting lives.
	showsUpHolidayTextTTL = 2 * time.Hour
	showsUpHolidayPage    = 500

	// The material of one greeting. Featherless models have a 32K context.
	showsUpHolidayPeople           = 6
	showsUpHolidayLookups          = 12
	showsUpHolidayLines            = 60
	showsUpHolidayChars            = 6000
	showsUpHolidayFeatherLines     = 30
	showsUpHolidayFeatherChars     = 3000
	showsUpHolidayPointsPerPerson  = 3
	showsUpHolidayPointsOther      = 8
	showsUpHolidayFeatherPoints    = 8
	showsUpHolidayPointDays        = 30
	showsUpHolidayNewYearPointDays = 365
	// showsUpHolidayOldPoints bounds the folded months read for New Year.
	showsUpHolidayOldPoints = 3000

	// showsUpHolidayAfter arms the send at the slot; a variable so a test can observe the wait.
	showsUpHolidayAfter = func(wait time.Duration, run func()) { time.AfterFunc(wait, run) }

	// Guarded by showsUpRitualMu: the listing cursor and the timers armed on this replica.
	showsUpHolidayCursor = presence.RitualCursorStart
	showsUpHolidayArmed  = map[string]struct{}{}
)

// holidayText is a prepared greeting with what it was written from, so that it can be checked before it is sent.
type holidayText struct {
	Country  string  `json:"country"`
	Text     string  `json:"text"`
	Users    []int64 `json:"users,omitempty"`
	Messages []int64 `json:"messages,omitempty"`
	Made     int64   `json:"made"`
	// Log and Points say the text was written from the message log and from the daily memory.
	Log    bool `json:"log,omitempty"`
	Points bool `json:"points,omitempty"`
	Lore   bool `json:"lore,omitempty"`
}

func showsUpHolidayTextKey(chatID int64, day string) string {
	return presenceChatTag(chatID) + "hol:" + day
}

// holidayDue is the holiday of today or tomorrow in loc whose sending time is near: from showsUpHolidayLead
// before the slot to showsUpHolidayWindow after it. The slot is 00:00 for New Year, else 09:00.
func holidayDue(now time.Time, loc *time.Location, country string) ([]holidays.Holiday, time.Time, bool) {
	local := now.In(loc)
	for ahead := range 2 {
		date := time.Date(local.Year(), local.Month(), local.Day()+ahead, 12, 0, 0, 0, loc)
		list := holidays.On(country, date.Year(), date.Month(), date.Day())
		if len(list) == 0 {
			continue
		}
		hour := 9
		if slices.ContainsFunc(list, func(h holidays.Holiday) bool { return h.NewYear }) {
			hour = 0
		}
		slot := time.Date(date.Year(), date.Month(), date.Day(), hour, 0, 0, 0, loc)
		if slot.Day() != date.Day() { // A clock change skipped midnight.
			slot = slot.Add(time.Hour)
		}
		if !now.Before(slot.Add(-showsUpHolidayLead)) && now.Before(slot.Add(showsUpHolidayWindow)) {
			return list, slot, true
		}
	}
	return nil, time.Time{}, false
}

// runShowsUpHolidayCycle is the holiday part of a tick. It returns how many jobs it handed to the ritual lane.
func runShowsUpHolidayCycle(ctx context.Context, b *gotgbot.Bot) int {
	if ctx.Err() != nil || chatDraining.Load() || !chatAnyProviderConfigured() {
		return 0
	}
	client := chatRedisClient()
	if client == nil {
		return 0
	}
	now, handed := showsUpNow(), 0
	groups := showsUpNextPage(ctx, &showsUpHolidayCursor, showsUpHolidayPage, presence.ListHolidayChats,
		func(group presence.HolidayChat) int64 { return group.ChatID },
		"[Presence] the groups with holidays on could not be listed")
	for _, group := range groups {
		if ctx.Err() != nil {
			break
		}
		if showsUpHolidayOffer(ctx, b, client, group, now) {
			handed++
		}
	}
	return handed
}

// showsUpHolidayOffer hands one group's due greeting to the lane: before the slot the writing, and close to the
// slot the timer too; from the slot on the send, which covers a restart.
func showsUpHolidayOffer(ctx context.Context, b *gotgbot.Bot, client *redis.Client, group presence.HolidayChat, now time.Time) bool {
	_, slot, ok := holidayDue(now, chatClock(ctx, group.ChatID), group.Country)
	if !ok {
		return false
	}
	task := chatRitualTask{
		bot: b, chatID: group.ChatID, country: group.Country, threadID: group.ThreadID,
		kind: chatHolidayKind, day: slot.Format("20060102"),
	}
	if now.Before(slot) {
		if slot.Sub(now) <= showsUpHolidayArm {
			showsUpHolidayArmTimer(task, slot.Sub(now)+showsUpHolidaySlack)
		}
		task.kind = chatHolidayPrepKind
	}
	if showsUpRitualClaimed(ctx, client, task.chatID, task.kind, task.day) {
		return false
	}
	return showsUpHolidayEnqueue(task)
}

func showsUpHolidayEnqueue(task chatRitualTask) bool {
	if !showsUpRitualQueue(task.key()) {
		return false
	}
	if presenceIsStaffGroup(task.chatID) || presenceHushed(task.chatID) {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
	} else if chatRitualEnqueue(task) {
		return true
	}
	showsUpRitualUnqueue(task.key())
	return false
}

// showsUpHolidayArmTimer arms one send per group and day on this replica. The timer only enqueues; the job
// checks and claims like any other.
func showsUpHolidayArmTimer(task chatRitualTask, wait time.Duration) {
	key := task.key()
	showsUpRitualMu.Lock()
	_, armed := showsUpHolidayArmed[key]
	showsUpHolidayArmed[key] = struct{}{}
	showsUpRitualMu.Unlock()
	if armed {
		return
	}
	showsUpHolidayAfter(wait, func() {
		defer error_handling.RecoverFromPanic("showsUpHolidayTimer", "Presence")
		showsUpRitualMu.Lock()
		delete(showsUpHolidayArmed, key)
		showsUpRitualMu.Unlock()
		if chatDraining.Load() || chatContext().Err() != nil {
			return
		}
		showsUpHolidayEnqueue(task)
	})
}

// chatHolidayRun is the job of both holiday kinds inside the ritual lane.
func chatHolidayRun(ctx, root context.Context, client *redis.Client, task chatRitualTask) (showsUpRitualEnd, string) {
	list, slot, ok := holidayDue(showsUpNow(), chatClock(ctx, task.chatID), task.country)
	prep := task.kind == chatHolidayPrepKind
	// Never before the slot, and never written early once the slot is here.
	if !ok || slot.Format("20060102") != task.day || showsUpNow().Before(slot) != prep {
		return showsUpRitualLost, "outside window"
	}
	if !showsUpTake(ctx, client, showsUpRitualClaimKey(task.chatID, task.kind, task.day), showsUpRitualClaimTTL) {
		return showsUpRitualLost, "claimed elsewhere"
	}
	conv, settings, why := chatHolidayAllowed(ctx, &task)
	if why != "" {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualGiveBack, why
	}
	if !prep {
		if stored, ok := showsUpHolidayStored(ctx, client, task, conv, settings); ok {
			return showsUpHolidaySend(ctx, root, client, task, stored)
		}
	}
	if end, failWhy := chatRitualPreflight(ctx, client, task, conv.Provider); failWhy != "" {
		return end, failWhy
	}
	text, end, why := showsUpHolidayWrite(ctx, root, client, task, conv, settings, list, slot)
	if why != "" {
		return end, why
	}
	if prep {
		return showsUpHolidayStore(ctx, client, task, text)
	}
	return showsUpHolidaySend(ctx, root, client, task, text)
}

// chatHolidayAllowed reads fresh that the greeting may still go out, and takes the topic.
func chatHolidayAllowed(ctx context.Context, task *chatRitualTask) (chatconv.Settings, presence.Settings, string) {
	if presenceIsStaffGroup(task.chatID) {
		return chatconv.Settings{}, presence.Settings{}, "staff group"
	}
	if presenceHushed(task.chatID) {
		return chatconv.Settings{}, presence.Settings{}, "quiet or lockdown"
	}
	conv, err := showsUpRitualOwner(ctx, task.chatID)
	if err != nil || !conv.Enabled || !chatProviderConfigured(conv.Provider) {
		return chatconv.Settings{}, presence.Settings{}, "conversations off or unreadable"
	}
	settings, err := showsUpRitualSwitch(ctx, task.chatID)
	if err != nil || !settings.HolidaysEnabled || settings.HolidayCountry != task.country {
		return chatconv.Settings{}, presence.Settings{}, "switch or country changed"
	}
	task.threadID = settings.RitualThreadID
	return conv, settings, ""
}

// showsUpHolidayStored is the prepared greeting, when everything it was written from may still be used.
func showsUpHolidayStored(ctx context.Context, client *redis.Client, task chatRitualTask, conv chatconv.Settings,
	settings presence.Settings,
) (holidayText, bool) {
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	raw, err := client.Get(rCtx, showsUpHolidayTextKey(task.chatID, task.day)).Result()
	var stored holidayText
	if err != nil || json.Unmarshal([]byte(raw), &stored) != nil || stored.Text == "" || stored.Country != task.country {
		return holidayText{}, false
	}
	if stored.Log && !conv.LogEnabled || stored.Lore && (!conv.LogEnabled || !settings.LoreEnabled) {
		return holidayText{}, false
	}
	if stored.Points {
		if destructs, err := chatDaysSelfDestruct(ctx, task.chatID); err != nil || destructs || !chatDaysSwitched(task.chatID, conv) {
			return holidayText{}, false
		}
	}
	return stored, showsUpHolidayStands(ctx, client, task.chatID, stored)
}

// showsUpHolidayStands reports that the text may still be sent: nobody and nothing it came from was taken back
// since it was written, and it neither comes from nor names anybody left out now. What cannot be read refuses it.
func showsUpHolidayStands(ctx context.Context, client *redis.Client, chatID int64, text holidayText) bool {
	from := daymem.Point{About: text.Users, Messages: text.Messages}
	job := &dayJob{chatID: chatID, client: client}
	gone, err := job.takenBack(ctx, []daymem.Point{from}, text.Made)
	if err != nil || gone(from) {
		return false
	}
	k, err := showsUpHolidayKeptOut(ctx, client, chatID)
	return err == nil && !showsUpHolidayNames(k, text.Text) &&
		!slices.ContainsFunc(text.Users, func(id int64) bool { return showsUpHolidayLeftOut(k, id) })
}

// showsUpHolidayKeptOut is who was forgotten or opted out, with their names, as the daily memory reads it.
func showsUpHolidayKeptOut(ctx context.Context, client *redis.Client, chatID int64) (dayKeptOut, error) {
	ring, err := showsUpHolidayRing(ctx, client, chatID)
	if err != nil {
		return dayKeptOut{}, err
	}
	job := &dayJob{chatID: chatID, client: client, ring: ring}
	return job.keptOut(ctx)
}

func showsUpHolidayLeftOut(k dayKeptOut, id int64) bool {
	_, forgotten := k.forgotten[id]
	return forgotten || k.optedOut[id]
}

// showsUpHolidayNames reports whether text names anybody left out.
func showsUpHolidayNames(k dayKeptOut, text string) bool {
	for id := range k.named.Candidates(text) {
		if slices.ContainsFunc(k.names[id], func(name string) bool { return dayNamed(text, name, nil) }) {
			return true
		}
	}
	return false
}

func showsUpHolidayStore(ctx context.Context, client *redis.Client, task chatRitualTask, text holidayText) (showsUpRitualEnd, string) {
	raw, err := json.Marshal(text)
	if err == nil {
		record, cancel := showsUpRecordContext(ctx)
		defer cancel()
		err = client.Set(record, showsUpHolidayTextKey(task.chatID, task.day), raw, showsUpHolidayTextTTL).Err()
	}
	if err != nil {
		return showsUpRitualGiveBack, "greeting not stored"
	}
	return showsUpRitualKeep, "prepared"
}

func showsUpHolidaySend(ctx, root context.Context, client *redis.Client, task chatRitualTask, text holidayText) (showsUpRitualEnd, string) {
	// A removal while the text was written or waited still counts.
	if !showsUpHolidayStands(ctx, client, task.chatID, text) {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualGiveBack, "material taken back"
	}
	// Writing may have run past the window.
	if _, slot, ok := holidayDue(showsUpNow(), chatClock(ctx, task.chatID), task.country); !ok || slot.Format("20060102") != task.day {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualKeep, "too late"
	}
	task.about, task.from = text.Users, text.Messages
	return chatRitualSend(ctx, root, client, task, text.Text, nil)
}

// showsUpHolidayWrite asks the provider for the greeting. why is empty when text holds one.
func showsUpHolidayWrite(ctx, root context.Context, client *redis.Client, task chatRitualTask, conv chatconv.Settings,
	settings presence.Settings, list []holidays.Holiday, slot time.Time,
) (holidayText, showsUpRitualEnd, string) {
	// Taken before the material is read, so that a forget during the reading counts too.
	out := holidayText{Country: task.country, Made: time.Now().Unix(), Log: conv.LogEnabled}
	req := showsUpHolidayRequest(ctx, client, task, conv, settings, list, slot, &out)
	answer, err := chatConverse(ctx, root, chatCall{Lane: chatRitualLane, ChatID: task.chatID}, conv.Provider, req)
	if err != nil {
		if root.Err() != nil || errors.Is(err, context.Canceled) {
			showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
			return out, showsUpRitualGiveBack, "shutdown"
		}
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		chatRitualWarnProvider(task, err)
		return out, showsUpRitualRetry, "provider error " + chatErrorClass(err)
	}
	text := ""
	if answer.Outcome != chatRefused {
		text = chatFilterReplyMax(answer.Text, chatprompt.HolidayMaxRunes)
	}
	if text == "" {
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return out, showsUpRitualRetry, "no greeting"
	}
	guarded, end, why := chatRitualGuardLine(ctx, root, chatRitualLane, task, conv.Provider, req, text,
		chatprompt.HolidayMaxRunes, chatGuardSalvageReply)
	if why == showsUpRitualGuardWhy {
		end = showsUpRitualRetry
	}
	out.Text = guarded
	return out, end, why
}

// showsUpHolidayRequest builds the request as chatRitualRequest does and notes in out what it was written from.
func showsUpHolidayRequest(ctx context.Context, client *redis.Client, task chatRitualTask, conv chatconv.Settings,
	settings presence.Settings, list []holidays.Holiday, slot time.Time, out *holidayText,
) chatRequest {
	h := chatprompt.Holiday{Country: holidays.Name(task.country), Year: slot.Year()}
	for _, item := range list {
		h.Names = append(h.Names, item.Name)
		h.NewYear = h.NewYear || item.NewYear
	}
	showsUpHolidayMaterial(ctx, client, task, conv, settings, &h, out)

	code, language := chatLanguageName(ctx, task.chatID)
	replyLanguage := chatprompt.ReplyLanguageName(code, language)
	title := ""
	if chat, err := chats.GetChatBasicInfoCachedContext(ctx, task.chatID); err == nil && chat != nil {
		title = chat.ChatName
	}
	voice := chatVoiceOf(ctx, task.chatID, task.threadID)
	user := chatprompt.HolidayUser(h)
	if reminder := chatprompt.ReplyLanguageReminder(replyLanguage); reminder != "" {
		user += "\n\n" + reminder
	}
	return chatRequest{
		Static: chatprompt.StaticFor(code),
		Dynamic: chatprompt.Dynamic(chatprompt.Chat{
			Title: title, Language: language, Date: slot.Format("2006-01-02") + " (" + slot.Weekday().String() + ")",
			BotUsername: task.bot.Username, Tone: voice.Tone, Card: voice.Card, ReplyLanguage: replyLanguage,
		}),
		User:      user,
		MaxTokens: chatprompt.HolidayMaxTokens,
	}
}

// showsUpHolidayMaterial fills the people, lines, points and lore, without anything of or naming anybody
// forgotten or opted out. When that cannot be read it takes nothing at all.
func showsUpHolidayMaterial(ctx context.Context, client *redis.Client, task chatRitualTask, conv chatconv.Settings,
	settings presence.Settings, h *chatprompt.Holiday, out *holidayText,
) {
	k, err := showsUpHolidayKeptOut(ctx, client, task.chatID)
	if err != nil {
		log.WithField("chat_id", task.chatID).Debug("[Chat] who is left out could not be read; the greeting is plain")
		return
	}
	named := func(text string) bool { return showsUpHolidayNames(k, text) }
	var entries []chatLogEntry
	if conv.LogEnabled {
		entries = showsUpHolidayLog(ctx, client, task.chatID, func(id int64) bool { return showsUpHolidayLeftOut(k, id) })
	}
	// A namesake of somebody left out is not greeted by name either.
	people := slices.DeleteFunc(showsUpHolidayPeopleOf(ctx, task, entries), func(p showsUpHolidayPerson) bool { return named(p.name) })
	for _, p := range people {
		h.People = append(h.People, p.name)
		out.Users = append(out.Users, p.id)
	}
	showsUpHolidayLinesOf(conv, entries, named, h, out)
	showsUpHolidayPointsOf(ctx, client, task.chatID, conv, named, h, people, out)
	h.Lore = slices.DeleteFunc(showsUpRitualLore(ctx, task.chatID, conv, settings), named)
	out.Lore = len(h.Lore) > 0
	slices.Sort(out.Users)
	out.Users = slices.Compact(out.Users)
}

// showsUpHolidayRing is the whole message log, newest first.
func showsUpHolidayRing(ctx context.Context, client *redis.Client, chatID int64) ([]chatLogEntry, error) {
	rCtx, cancel := context.WithTimeout(ctx, chatLogReadTimeout)
	defer cancel()
	raw, err := chatLogZRevRange(rCtx, client, chatID, 0, -1)
	if err != nil {
		return nil, err
	}
	ring := make([]chatLogEntry, 0, len(raw))
	for _, item := range raw {
		var e chatLogEntry
		if json.Unmarshal([]byte(item), &e) == nil {
			ring = append(ring, e)
		}
	}
	return ring, nil
}

// showsUpHolidayLog is the last week of the message log, newest first, without what may not be used.
func showsUpHolidayLog(ctx context.Context, client *redis.Client, chatID int64, leftOut func(int64) bool) []chatLogEntry {
	ring, err := showsUpHolidayRing(ctx, client, chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] the message log could not be read for a greeting: %s", chatRedisErrClass(err))
		return nil
	}
	cutoff := showsUpNow().Add(-showsUpDigestLookback).Unix()
	entries := slices.DeleteFunc(ring, func(e chatLogEntry) bool { return e.UserID <= 0 || e.At < cutoff || leftOut(e.UserID) })
	kept, ok := chatSummaryCheckInputMarkers(ctx, client, chatID, entries, true)
	if !ok {
		return nil
	}
	return kept
}

type showsUpHolidayPerson struct {
	id    int64
	name  string
	count int
}

// showsUpHolidayPeopleOf is who wrote most and is still in the group, by Telegram's live answer.
func showsUpHolidayPeopleOf(ctx context.Context, task chatRitualTask, entries []chatLogEntry) []showsUpHolidayPerson {
	byID := map[int64]*showsUpHolidayPerson{}
	var all []*showsUpHolidayPerson
	for _, e := range entries { // Newest first: the newest name counts.
		p := byID[e.UserID]
		if p == nil {
			p = &showsUpHolidayPerson{id: e.UserID, name: chatprompt.Name(e.Name)}
			byID[e.UserID], all = p, append(all, p)
		}
		p.count++
	}
	slices.SortStableFunc(all, func(a, b *showsUpHolidayPerson) int { return cmp.Compare(b.count, a.count) })
	var out []showsUpHolidayPerson
	for _, p := range all[:min(len(all), showsUpHolidayLookups)] {
		if len(out) == showsUpHolidayPeople {
			break
		}
		if p.name == chatprompt.DefaultName || lexguard.Check(p.name).Blocked {
			continue
		}
		member, err := communityMemberLookup(ctx, task.bot, task.chatID, p.id)
		if err != nil || communityMemberState(member) != communityMemberActive || member.MergeChatMember().User.IsBot {
			continue
		}
		out = append(out, *p)
	}
	return out
}

// showsUpHolidayLinesOf adds the newest lines that fit, oldest first.
func showsUpHolidayLinesOf(conv chatconv.Settings, entries []chatLogEntry, named func(string) bool,
	h *chatprompt.Holiday, out *holidayText,
) {
	maxLines, left := showsUpHolidayLines, showsUpHolidayChars
	if conv.Provider == chatconv.ProviderFeatherless {
		maxLines, left = showsUpHolidayFeatherLines, showsUpHolidayFeatherChars
	}
	for _, e := range entries {
		line := showsUpDigestFormatEntry(e)
		if line == "" || named(line) {
			continue
		}
		if left -= len([]rune(line)); left < 0 || len(h.Lines) == maxLines {
			break
		}
		h.Lines = append(h.Lines, line)
		out.Users = append(out.Users, e.UserID)
		out.Messages = append(out.Messages, e.MessageID)
	}
	slices.Reverse(h.Lines)
}

// showsUpHolidayPointsOf adds points of the daily memory that may be said in front of everyone, each with the
// day it was noted: those about the listed people newest first, then the others (for New Year spread over the
// whole year). None with Daily memory off, while members' messages self-destruct, or when something cannot be
// read.
func showsUpHolidayPointsOf(ctx context.Context, client *redis.Client, chatID int64, conv chatconv.Settings,
	named func(string) bool, h *chatprompt.Holiday, people []showsUpHolidayPerson, out *holidayText,
) {
	days, gone, ok := showsUpHolidayDays(ctx, client, chatID, conv, h.NewYear)
	if !ok {
		return
	}
	var listed, others []showsUpHolidayNote
	about := map[int64]int{}
	for _, day := range slices.Backward(days) {
		noted := "noted " + day.Date + ": "
		if day.Kind == models.ChatDayMonth && len(day.Date) >= len("2006-01") {
			noted = "noted in " + day.Date[:len("2006-01")] + ": "
		}
		for _, p := range slices.Backward(day.Points) {
			if !p.Fit || p.Own || gone(p) || named(p.Text) || lexguard.Check(p.Text).Blocked {
				continue
			}
			switch mine, room := showsUpHolidayRoom(p, people, about); {
			case !mine:
				others = append(others, showsUpHolidayNote{noted, p})
			case room:
				listed = append(listed, showsUpHolidayNote{noted, p})
			}
		}
	}
	rest := showsUpHolidayPointsOther
	if conv.Provider == chatconv.ProviderFeatherless {
		listed = listed[:min(len(listed), showsUpHolidayFeatherPoints)]
		rest = min(rest, showsUpHolidayFeatherPoints-len(listed))
	}
	if h.NewYear {
		others = showsUpHolidaySpread(others, rest)
	}
	for _, n := range append(listed, others[:min(len(others), rest)]...) {
		h.Points = append(h.Points, n.noted+n.point.Text)
		out.Users = append(append(out.Users, n.point.About...), n.point.Sources...)
		out.Messages = append(out.Messages, n.point.Messages...)
		out.Points = true
	}
}

type showsUpHolidayNote struct {
	noted string
	point daymem.Point
}

// showsUpHolidaySpread is n of the notes taken evenly over all of them, the first and last among them.
func showsUpHolidaySpread(notes []showsUpHolidayNote, n int) []showsUpHolidayNote {
	if n >= len(notes) || n < 2 {
		return notes
	}
	out := make([]showsUpHolidayNote, n)
	for i := range out {
		out[i] = notes[i*(len(notes)-1)/(n-1)]
	}
	return out
}

// showsUpHolidayRoom reports whether the point speaks of a listed person, and if so takes a place among those
// of each it speaks of while one still has room.
func showsUpHolidayRoom(p daymem.Point, people []showsUpHolidayPerson, about map[int64]int) (mine, room bool) {
	var listed []int64
	for _, person := range people {
		if slices.Contains(p.About, person.id) {
			listed = append(listed, person.id)
		}
	}
	if !slices.ContainsFunc(listed, func(id int64) bool { return about[id] < showsUpHolidayPointsPerPerson }) {
		return len(listed) > 0, false
	}
	for _, id := range listed {
		about[id]++
	}
	return true, true
}

// showsUpHolidayDays reads the days (and for New Year the folded months) behind a greeting, oldest first.
func showsUpHolidayDays(ctx context.Context, client *redis.Client, chatID int64, conv chatconv.Settings, newYear bool,
) ([]daymem.Day, func(daymem.Point) bool, bool) {
	if !chatDaysSwitched(chatID, conv) {
		return nil, nil, false
	}
	loc, err := chatDaysClock(ctx, chatID)
	if err != nil {
		return nil, nil, false
	}
	if destructs, err := chatDaysSelfDestruct(ctx, chatID); err != nil || destructs {
		return nil, nil, false
	}
	back := showsUpHolidayPointDays
	if newYear {
		back = showsUpHolidayNewYearPointDays
	}
	today := dayDateOf(showsUpNow(), loc)
	from := dayShift(today, -back)
	days, err := daymem.Recent(ctx, chatID, from)
	if err == nil && newYear {
		var older []daymem.Day
		older, err = daymem.Older(ctx, chatID, dayShift(today, 1), showsUpHolidayOldPoints)
		for _, d := range older {
			if d.Kind == models.ChatDayMonth && d.Date >= from {
				days = append(days, d)
			}
		}
	}
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] the daily memory could not be read for a greeting")
		return nil, nil, false
	}
	slices.SortStableFunc(days, func(a, b daymem.Day) int { return cmp.Compare(a.Date, b.Date) })
	var all []daymem.Point
	for _, d := range days {
		all = append(all, d.Points...)
	}
	job := &dayJob{chatID: chatID, client: client}
	gone, err := job.takenBack(ctx, all, dayStart(from, loc).Unix())
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] the daily memory could not be checked for a greeting")
		return nil, nil, false
	}
	return days, gone, true
}
