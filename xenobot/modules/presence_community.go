package modules

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The community greetings of Phase 47 (MIL-01, birthdays; MIL-02 follows in the same file). With a group's Birthdays
// switch on, the Shows Up loop hands at most one greeting job per group-local day to the ritual lane, inside the
// 30 minute window that starts at the group's birthday hour plus its stable 0..29 minute offset. The job posts one
// consolidated, deterministic greeting that names every celebrant it could confirm, quietly, to the ritual topic or
// General. It needs no provider and no member to have spoken: a greeting is a fixed locale line with names, so the
// whole path makes no AI call.
//
// Nothing here adds a shutdown drain, a handler group or a main.go registration. The cycle runs in the Shows Up loop
// (its context is chatContext()), the job runs on chatRitualQueue (counted in chatJobs, refused while chatDraining,
// ended by StopChat's cancel) and every Telegram call goes through showsUpPaced on a context derived from
// chatContext(). The job is reached only through the package variable chatRitualProcess. A community post is never
// recorded as a conversation turn (P47-08): it is a notice, not something the bot said in a conversation.

const (
	// chatCommunityBirthday is the kind of the birthday greeting job inside the ritual lane; it is also the kind in the
	// day claim's Redis key (xenobot:presence:{<chat>}:rit:birthday:<yyyymmdd>).
	chatCommunityBirthday = "birthday"
	// communityFeatureBirthday is the Prometheus feature label of the greeting.
	communityFeatureBirthday = "birthday"
)

var (
	// showsUpBirthdayWindow is how long after the group's slot a greeting may still be started.
	showsUpBirthdayWindow = 30 * time.Minute
	// showsUpBirthdayPage is how many groups one tick lists.
	showsUpBirthdayPage = 500
	// birthdayGreetingMaxNames is how many celebrants a greeting names; the rest are counted in the "and n more" form.
	birthdayGreetingMaxNames = 10
	// birthdayListLimit is how many celebrants one group lists a day.
	birthdayListLimit = 25

	// showsUpBirthdayCursor is the listing cursor of the birthday cycle, guarded by showsUpRitualMu.
	showsUpBirthdayCursor = presence.RitualCursorStart

	// The seams of the greeting job; variables so a test can make them fail or observe them.
	communityBirthdaySwitch  = presence.GetFresh
	communityBirthdayList    = birthdays.ListDue
	communityBirthdayClaim   = birthdays.ClaimYear
	communityBirthdayRelease = birthdays.ReleaseYear
	communityBirthdayDelete  = birthdays.Delete
	communityMemberLookup    = communityMemberLookupLive

	// The greeting counters, in memory per replica: a greeting sent; a greeting not handed or not posted (a Staff Group,
	// a lockdown, a switch off, a full queue, a shutdown, nobody to name); and a try that failed (an unreadable list or
	// switch, a send).
	showsUpBirthdaySentCount    atomic.Int64
	showsUpBirthdaySkippedCount atomic.Int64
	showsUpBirthdayFailedCount  atomic.Int64
)

// communityMembership is what a member's live record says about their place in the group. Its zero value is
// unknown, so a forgotten assignment can never read as a member who is present.
type communityMembership int

const (
	communityMemberUnknown communityMembership = iota
	communityMemberActive
	communityMemberGone
)

// communityCelebrant is one member the job claimed the year of: their live user record and the year that was stored
// before the claim, which a give-back restores.
type communityCelebrant struct {
	user     gotgbot.User
	previous int
}

// showsUpBirthdayDueAt reports whether now is inside the greeting window of a group in loc and returns the group's
// local day (yyyymmdd). The slot is hour:offset of that local day, the offset being the group's stable 0..29 minute
// spread; a slot that does not exist that day (a spring-forward gap) is never due, and an hour outside the allowed
// range reads as the default.
func showsUpBirthdayDueAt(now time.Time, loc *time.Location, chatID int64, hour int) (string, bool) {
	if !presence.ValidBirthdayHour(hour) {
		hour = presence.DefaultBirthdayHour
	}
	local := now.In(loc)
	minute := showsUpRitualOffset(chatID)
	slot := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, loc)
	if slot.Hour() != hour || slot.Minute() != minute {
		return "", false
	}
	if local.Before(slot) || !local.Before(slot.Add(showsUpBirthdayWindow)) {
		return "", false
	}
	return local.Format("20060102"), true
}

// showsUpBirthdayCelebrationDay is the month and day whose birthdays a greeting on the local day greets. includeFeb29 is
// true on 28 February of a year that has no 29 February, so a member born on 29 February is greeted a day early in those
// years and on the day itself in a leap year (P47-04).
func showsUpBirthdayCelebrationDay(local time.Time) (month, day int, includeFeb29 bool) {
	year := local.Year()
	leap := year%4 == 0 && (year%100 != 0 || year%400 == 0)
	month, day = int(local.Month()), local.Day()
	return month, day, month == 2 && day == 28 && !leap
}

// showsUpBirthdayNextPage reads the groups with Birthdays on after the cursor and moves it, as showsUpRitualNextPage
// does for the rituals: a short page starts the next tick from the beginning, an empty tail page after a full page wraps
// in the same tick, and a read that fails lists nothing.
func showsUpBirthdayNextPage(ctx context.Context) []presence.BirthdayChat {
	showsUpRitualMu.Lock()
	after := showsUpBirthdayCursor
	showsUpRitualMu.Unlock()
	readCtx, cancel := context.WithTimeout(ctx, showsUpRecordTimeout)
	defer cancel()
	groups, err := presence.ListBirthdayChats(readCtx, after, showsUpBirthdayPage)
	if err != nil {
		log.Debug("[Presence] the groups with birthdays on could not be listed")
		return nil
	}
	if len(groups) == 0 && after != presence.RitualCursorStart {
		groups, err = presence.ListBirthdayChats(readCtx, presence.RitualCursorStart, showsUpBirthdayPage)
		if err != nil {
			showsUpRitualMu.Lock()
			showsUpBirthdayCursor = presence.RitualCursorStart
			showsUpRitualMu.Unlock()
			log.Debug("[Presence] the groups with birthdays on could not be listed")
			return nil
		}
	}
	showsUpRitualMu.Lock()
	if len(groups) < showsUpBirthdayPage {
		showsUpBirthdayCursor = presence.RitualCursorStart
	} else {
		showsUpBirthdayCursor = groups[len(groups)-1].ChatID
	}
	showsUpRitualMu.Unlock()
	return groups
}

// runShowsUpBirthdayCycle is the birthday part of a tick: it lists the next page of groups with Birthdays on and hands
// each group whose greeting window is open to the ritual lane. It returns how many jobs it handed. It asks for no
// provider (a greeting is deterministic, zero AI) and for no member to have spoken, only for Redis, which holds the
// day's claim.
func runShowsUpBirthdayCycle(ctx context.Context, b *gotgbot.Bot) int {
	if ctx.Err() != nil || chatDraining.Load() {
		return 0
	}
	client := chatRedisClient()
	if client == nil {
		return 0
	}
	now, handed := showsUpNow(), 0
	for _, group := range showsUpBirthdayNextPage(ctx) {
		if ctx.Err() != nil {
			break
		}
		if showsUpBirthdayOffer(ctx, b, client, group, now) {
			handed++
		}
	}
	return handed
}

// showsUpBirthdayOffer hands one group's greeting to the lane when its window is open, the day's claim is not taken,
// the job is not already queued on this replica and the group is neither a Staff Group nor locked down (both fail
// closed). A greeting skipped here takes no claim.
func showsUpBirthdayOffer(ctx context.Context, b *gotgbot.Bot, client *redis.Client, group presence.BirthdayChat, now time.Time) bool {
	day, due := showsUpBirthdayDueAt(now, chatClock(ctx, group.ChatID), group.ChatID, group.Hour)
	if !due || showsUpRitualClaimed(ctx, client, group.ChatID, chatCommunityBirthday, day) {
		return false
	}
	task := chatRitualTask{
		bot:          b,
		chatID:       group.ChatID,
		kind:         chatCommunityBirthday,
		day:          day,
		threadID:     group.ThreadID,
		birthdayHour: group.Hour,
	}
	if !showsUpRitualQueue(task.key()) {
		return false
	}
	if presenceIsStaffGroup(group.ChatID) || presenceIsLockedDown(group.ChatID) {
		showsUpCount(&showsUpBirthdaySkippedCount, communityFeatureBirthday, "skipped")
		showsUpRitualUnqueue(task.key())
		return false
	}
	if chatCommunityEnqueue(task) {
		return true
	}
	showsUpRitualUnqueue(task.key())
	return false
}

// chatCommunityEnqueue hands a community job to the ritual lane as chatRitualEnqueue hands a ritual, skipping it when the
// process is draining or the queue is full, and without touching the ritual counters.
func chatCommunityEnqueue(task chatRitualTask) bool {
	chatEnsureWorkers()
	chatJobs.start()
	if chatDraining.Load() {
		chatJobs.finish()
		chatCommunitySkipped(task.kind)
		return false
	}
	select {
	case chatRitualQueue <- task:
		return true
	default:
		chatJobs.finish()
		chatCommunitySkipped(task.kind)
		log.WithField("chat_id", task.chatID).Debug("[Chat] community queue full, the group waits for the next tick")
		return false
	}
}

// chatCommunitySkipped counts a community job that was not handed or not tried.
func chatCommunitySkipped(kind string) {
	if kind == chatCommunityBirthday {
		showsUpCount(&showsUpBirthdaySkippedCount, communityFeatureBirthday, "skipped")
	}
}

// chatCommunityKind reports whether a ritual lane job kind is a community greeting rather than a ritual or a digest.
func chatCommunityKind(kind string) bool {
	return kind == chatCommunityBirthday
}

// chatCommunityRun runs a community job of the ritual lane under StopChat; it reports how the day's claim ends and why.
func chatCommunityRun(ctx, root context.Context, client *redis.Client, task chatRitualTask) (showsUpRitualEnd, string) {
	switch task.kind {
	case chatCommunityBirthday:
		return chatCommunityBirthdayRun(ctx, root, client, task)
	}
	chatCommunitySkipped(task.kind)
	return showsUpRitualLost, "unknown community kind"
}

// chatCommunityBirthdayRun is the greeting job's steps, in the design's order: the window again, the day's claim, the
// Staff Group and lockdown checks, the switch read fresh, the list of celebrants, the member checks and the year claims,
// then one post. A greeting that posts nothing for a reason that may pass gives the day claim and every year claim back.
func chatCommunityBirthdayRun(ctx, root context.Context, client *redis.Client, task chatRitualTask) (showsUpRitualEnd, string) {
	now := showsUpNow()
	loc := chatClock(ctx, task.chatID)
	day, due := showsUpBirthdayDueAt(now, loc, task.chatID, task.birthdayHour)
	if !due || day != task.day {
		chatCommunitySkipped(chatCommunityBirthday)
		return showsUpRitualLost, "outside window"
	}
	if !showsUpTake(ctx, client, showsUpRitualClaimKey(task.chatID, chatCommunityBirthday, task.day), showsUpRitualClaimTTL) {
		return showsUpRitualLost, "claimed elsewhere"
	}
	if presenceIsStaffGroup(task.chatID) || presenceIsLockedDown(task.chatID) {
		chatCommunitySkipped(chatCommunityBirthday)
		return showsUpRitualGiveBack, "staff group or lockdown"
	}
	settings, err := communityBirthdaySwitch(ctx, task.chatID)
	if err != nil {
		showsUpCount(&showsUpBirthdayFailedCount, communityFeatureBirthday, "failed")
		return showsUpRitualGiveBack, "switch unreadable"
	}
	if !settings.BirthdaysEnabled {
		chatCommunitySkipped(chatCommunityBirthday)
		return showsUpRitualGiveBack, "switch off"
	}
	task.threadID = settings.RitualThreadID
	listedAt := showsUpNow().Unix()
	local := now.In(loc)
	month, dayOfMonth, feb29 := showsUpBirthdayCelebrationDay(local)
	rows, err := communityBirthdayList(ctx, task.chatID, month, dayOfMonth, feb29, local.Year(), birthdayListLimit)
	if err != nil {
		showsUpCount(&showsUpBirthdayFailedCount, communityFeatureBirthday, "failed")
		return showsUpRitualGiveBack, "list unreadable"
	}
	if len(rows) == 0 {
		return showsUpRitualKeep, "nobody today"
	}
	claimed, unknownSeen := communityBirthdayClaimAll(ctx, client, task, rows, listedAt, local.Year())
	if len(claimed) == 0 {
		if unknownSeen {
			chatCommunitySkipped(chatCommunityBirthday)
			return showsUpRitualGiveBack, "no celebrant could be confirmed"
		}
		chatCommunitySkipped(chatCommunityBirthday)
		return showsUpRitualKeep, "nobody to name"
	}
	users := make([]gotgbot.User, 0, len(claimed))
	for _, celebrant := range claimed {
		users = append(users, celebrant.user)
	}
	text := communityBirthdayText(task.chatID, users)
	end, why := showsUpRitualGiveBack, "no text"
	if text != "" {
		end, why = communityPost(ctx, root, task, text, nil)
	}
	switch {
	case why == "sent":
		showsUpCount(&showsUpBirthdaySentCount, communityFeatureBirthday, "sent")
	case why == "shutdown" || why == "thread not found" || why == "rate limited":
		chatCommunitySkipped(chatCommunityBirthday)
	default:
		showsUpCount(&showsUpBirthdayFailedCount, communityFeatureBirthday, "failed")
	}
	if end == showsUpRitualGiveBack {
		communityBirthdayReleaseAll(ctx, task.chatID, local.Year(), claimed)
	}
	return end, why
}

// communityBirthdayClaimAll walks the listed members and claims each one it may name. A member with a forget marker at or
// after the listing is skipped; a member whose live status is gone has their row deleted; one whose status cannot be read
// (or a bot account) is skipped, and unknownSeen then tells the caller that nobody-claimed is not a final answer. The
// forget marker is read again after the claim, so a /forgetme that landed in between gives the claim back.
func communityBirthdayClaimAll(ctx context.Context, client *redis.Client, task chatRitualTask, rows []birthdays.Birthday, listedAt int64, year int) (claimed []communityCelebrant, unknownSeen bool) {
	for _, row := range rows {
		if ctx.Err() != nil {
			return claimed, true
		}
		if chatIsForgotten(ctx, client, task.chatID, row.UserID, listedAt) {
			continue
		}
		member, err := communityMemberLookup(ctx, task.bot, task.chatID, row.UserID)
		if err != nil {
			log.WithFields(log.Fields{"chat_id": task.chatID, "user_id": row.UserID}).
				Debugf("[Presence] a birthday member could not be read: %s", chatSendErrClass(err))
			unknownSeen = true
			continue
		}
		switch communityMemberState(member) {
		case communityMemberGone:
			communityBirthdayDrop(ctx, task.chatID, row.UserID)
			continue
		case communityMemberUnknown:
			unknownSeen = true
			continue
		}
		user := member.MergeChatMember().User
		if user.IsBot {
			continue
		}
		record, cancel := showsUpRecordContext(ctx)
		won, err := communityBirthdayClaim(record, task.chatID, row.UserID, year)
		cancel()
		if err != nil {
			log.WithFields(log.Fields{"chat_id": task.chatID, "user_id": row.UserID}).Debug("[Presence] a birthday year could not be claimed")
			unknownSeen = true
			continue
		}
		if !won {
			continue
		}
		celebrant := communityCelebrant{user: user, previous: row.LastGreetedYear}
		if chatIsForgotten(ctx, client, task.chatID, row.UserID, listedAt) {
			communityBirthdayReleaseAll(ctx, task.chatID, year, []communityCelebrant{celebrant})
			continue
		}
		claimed = append(claimed, celebrant)
	}
	return claimed, unknownSeen
}

// communityBirthdayDrop deletes the row of a member who left the group, on a context a shutdown cannot cancel.
func communityBirthdayDrop(ctx context.Context, chatID, userID int64) {
	record, cancel := showsUpRecordContext(ctx)
	defer cancel()
	if _, err := communityBirthdayDelete(record, chatID, userID); err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Debug("[Presence] the birthday of a member who left could not be deleted")
	}
}

// communityBirthdayReleaseAll gives the year claims back, on a context a shutdown cannot cancel: each member's last
// greeted year goes back to what it was before the claim, only while it is still the claimed year.
func communityBirthdayReleaseAll(ctx context.Context, chatID int64, year int, claimed []communityCelebrant) {
	record, cancel := showsUpRecordContext(ctx)
	defer cancel()
	for _, celebrant := range claimed {
		if _, err := communityBirthdayRelease(record, chatID, celebrant.user.Id, year, celebrant.previous); err != nil {
			log.WithFields(log.Fields{"chat_id": chatID, "user_id": celebrant.user.Id}).Debug("[Presence] a birthday year claim could not be given back")
		}
	}
}

// communityPost is the shared sender of the community greetings: one quiet HTML message to task.threadID (General when 0),
// with link previews off, through the conversation pacer. It reports how the day's claim ends and why. A send that was not
// issued, was rate limited or was cut by the shutdown gives the claim back; a deleted topic heals the stored topic to
// General and gives the claim back; any other failure is an unknown outcome and keeps the claim, so a greeting is never
// sent twice.
func communityPost(ctx, root context.Context, task chatRitualTask, text string, reply *gotgbot.ReplyParameters) (showsUpRitualEnd, string) {
	opts := &gotgbot.SendMessageOpts{
		ParseMode:           "HTML",
		DisableNotification: true,
		LinkPreviewOptions:  &gotgbot.LinkPreviewOptions{IsDisabled: true},
		ReplyParameters:     reply,
	}
	if task.threadID > 0 {
		opts.MessageThreadId = task.threadID
	}
	err, issued := showsUpPaced(ctx, func(callCtx context.Context) error {
		_, sendErr := task.bot.SendMessageWithContext(callCtx, task.chatID, text, opts)
		return sendErr
	})
	switch {
	case err == nil:
		return showsUpRitualKeep, "sent"
	case root.Err() != nil && (!issued || errors.Is(err, context.Canceled)):
		return showsUpRitualGiveBack, "shutdown"
	case !issued || showsUpRateLimited(err):
		return showsUpRitualGiveBack, "rate limited"
	case task.threadID > 0 && chatIsThreadNotFound(err):
		record, cancel := showsUpRecordContext(ctx)
		defer cancel()
		if healErr := showsUpRitualClearThread(record, task.chatID, 0, 0); healErr != nil {
			log.WithField("chat_id", task.chatID).Debug("[Chat] the deleted community topic could not be cleared")
		}
		return showsUpRitualGiveBack, "thread not found"
	}
	log.WithField("chat_id", task.chatID).Warnf("[Chat] the community post could not be sent: %s", chatSendErrClass(err))
	return showsUpRitualKeep, "send outcome unknown"
}

// communityMemberState judges a member's live record: the creator, an administrator, a member and a restricted member who
// is still in the group are active; someone who left, was kicked or is restricted out is gone; anything else, and no
// record at all, is unknown.
func communityMemberState(member gotgbot.ChatMember) communityMembership {
	if member == nil {
		return communityMemberUnknown
	}
	merged := member.MergeChatMember()
	switch merged.Status {
	case gotgbot.ChatMemberStatusCreator, gotgbot.ChatMemberStatusAdministrator, gotgbot.ChatMemberStatusMember:
		return communityMemberActive
	case gotgbot.ChatMemberStatusRestricted:
		if merged.IsMember {
			return communityMemberActive
		}
		return communityMemberGone
	case gotgbot.ChatMemberStatusLeft, gotgbot.ChatMemberStatusKicked:
		return communityMemberGone
	}
	return communityMemberUnknown
}

// communityMemberLookupLive reads a member's live record through the conversation pacer.
func communityMemberLookupLive(ctx context.Context, b *gotgbot.Bot, chatID, userID int64) (gotgbot.ChatMember, error) {
	var found gotgbot.ChatMember
	err, _ := showsUpPaced(ctx, func(callCtx context.Context) error {
		var getErr error
		found, getErr = b.GetChatMemberWithContext(callCtx, chatID, userID, nil)
		return getErr
	})
	return found, err
}

// communityBirthdayText is the greeting for the confirmed celebrants in the group's language: the first
// birthdayGreetingMaxNames named through memberReqMention (bidirectional controls stripped, 64 runes, isolated, HTML
// escaped), the rest counted. The template is a fixed locale key; no member text passes through the translator.
func communityBirthdayText(chatID int64, users []gotgbot.User) string {
	if len(users) == 0 {
		return ""
	}
	shown, rest := users, 0
	if len(users) > birthdayGreetingMaxNames {
		shown, rest = users[:birthdayGreetingMaxNames], len(users)-birthdayGreetingMaxNames
	}
	names := make([]string, 0, len(shown))
	for _, user := range shown {
		id := strconv.FormatInt(user.Id, 10)
		fallback := chatCannedTextWith(chatID, "mreq_name_unknown", i18n.TranslationParams{"id": id})
		if fallback == "" {
			fallback = id
		}
		names = append(names, memberReqMention(user, fallback))
	}
	joined := strings.Join(names, ", ")
	if rest == 0 {
		return chatCannedTextWith(chatID, "birthday_greeting", i18n.TranslationParams{"names": joined})
	}
	return chatCannedTextWith(chatID, "birthday_greeting_more", i18n.TranslationParams{"names": joined, "n": strconv.Itoa(rest)})
}
