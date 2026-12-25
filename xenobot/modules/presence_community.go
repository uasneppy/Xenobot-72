package modules

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberactivity"
	"github.com/uasneppy/Xenobot-72/xenobot/db/milestones"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The community greetings of Phase 47 (MIL-01, birthdays; MIL-02, milestones and welcome-backs, in the same file). With a group's Birthdays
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
	// chatCommunityMilestone and chatCommunityWelcomeBack are the kinds of the member-count milestone and the
	// returning-regular welcome-back jobs of the ritual lane (MIL-02). Neither has a day claim: each owns its own claim
	// (the milestone's high-water mark, the welcome-back's activity row and chat cooldown) and gives it back itself.
	chatCommunityMilestone   = "milestone"
	chatCommunityWelcomeBack = "welcomeback"
	// communityFeatureMilestone and communityFeatureWelcomeBack are the Prometheus feature labels of the two posts.
	communityFeatureMilestone   = "milestone"
	communityFeatureWelcomeBack = "welcomeback"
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
	// communityClearThread is the heal of a ritual topic found gone: a conditional reset of the stored topic.
	communityClearThread = presence.ClearRitualThreadIf

	// The throttles and rules of the milestone check and the welcome-back (P47-05, P47-06). Variables so a test can
	// shorten them.
	//
	// communityMilestoneThrottle is the least gap between two member-count checks of one group.
	communityMilestoneThrottle = 60 * time.Second
	// communityActivitySeenTTL is how long a member's activity note holds back the next database write.
	communityActivitySeenTTL = 6 * time.Hour
	// communityWelcomeBackMinDays is how many distinct UTC active days make a member a regular.
	communityWelcomeBackMinDays = 10
	// communityWelcomeBackGap is how long a regular must have been silent to be welcomed back.
	communityWelcomeBackGap = 21 * 24 * time.Hour
	// communityWelcomeBackMemberCooldown is the least gap between two welcome-backs of one member (a PostgreSQL claim).
	communityWelcomeBackMemberCooldown = 60 * 24 * time.Hour
	// communityWelcomeBackChatCooldown is the least gap between two welcome-backs of one group (a Redis claim).
	communityWelcomeBackChatCooldown = 3 * time.Hour
	// communityActivityTimeout bounds the watcher's settings, Redis and database steps.
	communityActivityTimeout = 2 * time.Second

	// The seams of the milestone and welcome-back jobs.
	communityMemberCount       = communityMemberCountLive
	communityMilestoneObserve  = milestones.Observe
	communityMilestoneRelease  = milestones.Release
	communityMilestoneSwitch   = presence.GetFresh
	communityActivityObserve   = memberactivity.Observe
	communityWelcomeBackSwitch = presence.GetFresh

	// The milestone and welcome-back counters, in memory per replica: a post sent; a post not handed or not made (a
	// Staff Group, a lockdown, a switch off, a full queue, a shutdown, an unreadable count).
	showsUpMilestoneSentCount      atomic.Int64
	showsUpMilestoneSkippedCount   atomic.Int64
	showsUpWelcomeBackSentCount    atomic.Int64
	showsUpWelcomeBackSkippedCount atomic.Int64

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
	return showsUpNextPage(ctx, &showsUpBirthdayCursor, showsUpBirthdayPage, presence.ListBirthdayChats,
		func(group presence.BirthdayChat) int64 { return group.ChatID },
		"[Presence] the groups with birthdays on could not be listed")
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
	if presenceIsStaffGroup(group.ChatID) || presenceHushed(group.ChatID) {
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
	switch kind {
	case chatCommunityBirthday:
		showsUpCount(&showsUpBirthdaySkippedCount, communityFeatureBirthday, "skipped")
	case chatCommunityMilestone:
		showsUpCount(&showsUpMilestoneSkippedCount, communityFeatureMilestone, "skipped")
	case chatCommunityWelcomeBack:
		showsUpCount(&showsUpWelcomeBackSkippedCount, communityFeatureWelcomeBack, "skipped")
	}
}

// chatCommunityKind reports whether a ritual lane job kind is a community greeting rather than a ritual or a digest.
func chatCommunityKind(kind string) bool {
	return kind == chatCommunityBirthday || kind == chatCommunityMilestone || kind == chatCommunityWelcomeBack
}

// chatCommunityRun runs a community job of the ritual lane under StopChat; it reports how the day's claim ends and why.
func chatCommunityRun(ctx, root context.Context, client *redis.Client, task chatRitualTask) (showsUpRitualEnd, string) {
	switch task.kind {
	case chatCommunityBirthday:
		return chatCommunityBirthdayRun(ctx, root, client, task)
	case chatCommunityMilestone:
		return chatCommunityMilestoneRun(ctx, root, client, task)
	case chatCommunityWelcomeBack:
		return chatCommunityWelcomeBackRun(ctx, root, client, task)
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
	if presenceIsStaffGroup(task.chatID) || presenceHushed(task.chatID) {
		chatCommunitySkipped(chatCommunityBirthday)
		return showsUpRitualGiveBack, "staff group, quiet or lockdown"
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
	task.threadID, task.threadFromSettings = settings.RitualThreadID, true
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
	claimed, unknownSeen := communityBirthdayClaimAll(ctx, client, task, rows, local.Year())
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
	communityBirthdayCount(why)
	if end == showsUpRitualGiveBack {
		communityBirthdayReleaseAll(ctx, task.chatID, local.Year(), claimed)
	} else if why == "sent" && (unknownSeen || len(rows) >= birthdayListLimit) {
		// Some celebrants were not named (one could not be confirmed, or the listing stopped at its cap): the day claim
		// goes back, the year claims stay, so the next tick inside the window greets only the members still waiting.
		communityBirthdayReleaseDay(ctx, client, task)
	}
	return end, why
}

// communityBirthdayCount counts how a greeting's post ended: sent, not made for a reason that may pass, or failed.
func communityBirthdayCount(why string) {
	switch why {
	case "sent":
		showsUpCount(&showsUpBirthdaySentCount, communityFeatureBirthday, "sent")
	case "shutdown", "thread not found", "rate limited", "quiet":
		chatCommunitySkipped(chatCommunityBirthday)
	default:
		showsUpCount(&showsUpBirthdayFailedCount, communityFeatureBirthday, "failed")
	}
}

// communityBirthdayReleaseDay gives the greeting's Redis day claim back after a sent post, on a context a shutdown cannot
// cancel. The members already greeted keep their year claims, so a later run names none of them again.
func communityBirthdayReleaseDay(ctx context.Context, client *redis.Client, task chatRitualTask) {
	record, cancel := showsUpRecordContext(ctx)
	defer cancel()
	if err := client.Del(record, showsUpRitualClaimKey(task.chatID, chatCommunityBirthday, task.day)).Err(); err != nil {
		log.WithField("chat_id", task.chatID).Debugf("[Presence] the birthday day claim could not be given back: %s", chatRedisErrClass(err))
	}
}

// communityBirthdayClaimAll walks the listed members and claims each one it may name. A member with a birthday forget marker
// at or after the moment their date was saved (a /forgetme or a seen leave whose birthday delete failed; never the
// /memories Clear all, which writes only the notes marker and keeps the birthday, P47-07) is skipped; a row an older build wrote has no saved time, and any marker counts for it; a member whose live status is gone has their row deleted; one whose status cannot be read
// (or a bot account) is skipped, and unknownSeen then tells the caller that nobody-claimed is not a final answer. The
// forget marker is read again after the claim, so a /forgetme that landed in between gives the claim back.
func communityBirthdayClaimAll(ctx context.Context, client *redis.Client, task chatRitualTask, rows []birthdays.Birthday, year int) (claimed []communityCelebrant, unknownSeen bool) {
	for _, row := range rows {
		if ctx.Err() != nil {
			return claimed, true
		}
		if chatBirthdayHeldBack(ctx, client, task.chatID, row.UserID, row.SetUnix) {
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
		if chatBirthdayHeldBack(ctx, client, task.chatID, row.UserID, row.SetUnix) {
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
// issued, was rate limited or was cut by the shutdown gives the claim back; a deleted or closed topic gives the claim back
// and, for a post that went to the stored ritual topic (task.threadFromSettings), heals that topic to General, but only
// while it is still the stored one; any other failure is an unknown outcome and keeps the claim, so a greeting is never
// sent twice.
func communityPost(ctx, root context.Context, task chatRitualTask, text string, reply *gotgbot.ReplyParameters) (showsUpRitualEnd, string) {
	if chatIsQuiet(task.chatID) {
		return showsUpRitualGiveBack, "quiet"
	}
	opts := &gotgbot.SendMessageOpts{
		ParseMode:           "HTML",
		DisableNotification: true,
		LinkPreviewOptions:  &gotgbot.LinkPreviewOptions{IsDisabled: true},
		ReplyParameters:     reply,
	}
	if task.threadID > 0 {
		opts.MessageThreadId = task.threadID
	}
	var sent *gotgbot.Message
	err, issued := showsUpPaced(ctx, task.chatID, func(callCtx context.Context) error {
		var sendErr error
		sent, sendErr = task.bot.SendMessageWithContext(callCtx, task.chatID, text, opts)
		return sendErr
	})
	switch {
	case err == nil:
		chatRememberLine(chatRedisClient(), task.chatID, sent, chatOwnLine{UserID: task.userID})
		return showsUpRitualKeep, "sent"
	case root.Err() != nil && (!issued || errors.Is(err, context.Canceled)):
		return showsUpRitualGiveBack, "shutdown"
	case !issued || showsUpRateLimited(err):
		return showsUpRitualGiveBack, "rate limited"
	case task.threadID > 0 && chatIsThreadNotFound(err):
		if task.threadFromSettings {
			record, cancel := showsUpRecordContext(ctx)
			defer cancel()
			if _, healErr := communityClearThread(record, task.chatID, task.threadID); healErr != nil {
				log.WithField("chat_id", task.chatID).Debug("[Chat] the deleted community topic could not be cleared")
			}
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
	err, _ := showsUpPaced(ctx, chatID, func(callCtx context.Context) error {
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

// communityMilestoneThrottleKey is the per-group throttle of the member-count check (xenobot:presence:{<chat>}:ms:cnt).
func communityMilestoneThrottleKey(chatID int64) string { return presenceChatTag(chatID) + "ms:cnt" }

// communityJoinOffer is the join side of the member-count milestones (MIL-02, P47-05). memberReqJoinThenWelcome calls it
// on the welcome path, so only for an accepted human join. With Milestones on and no check in the last
// communityMilestoneThrottle it hands one job to the ritual lane, which reads the count and decides; it never calls
// Telegram and starts no goroutine of its own. A bot, a Telegram service account, the bot itself, a chat that is no
// group, a Staff Group and a group with the switch off queue nothing; with the switch off no Redis key is written.
func communityJoinOffer(bot *gotgbot.Bot, chat *gotgbot.Chat, user gotgbot.User) {
	if bot == nil || chat == nil || (chat.Type != "group" && chat.Type != "supergroup") ||
		user.IsBot || user.Id <= 0 || staffServiceUserIDs[user.Id] || user.Id == bot.Id || chatDraining.Load() {
		return
	}
	readCtx, cancel := context.WithTimeout(context.Background(), communityActivityTimeout)
	defer cancel()
	settings, err := presenceSettingsGet(readCtx, chat.Id)
	if err != nil || !settings.MilestonesEnabled || presenceIsStaffGroup(chat.Id) {
		return
	}
	client := chatRedisClient()
	if client == nil || !showsUpTake(readCtx, client, communityMilestoneThrottleKey(chat.Id), communityMilestoneThrottle) {
		return
	}
	task := chatRitualTask{bot: bot, chatID: chat.Id, kind: chatCommunityMilestone, threadID: settings.RitualThreadID}
	if chatCommunityEnqueue(task) {
		return
	}
	// A refused job (draining, full queue) leaves no throttle behind, so the next join tries again.
	record, cancelRecord := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancelRecord()
	if err := client.Del(record, communityMilestoneThrottleKey(chat.Id)).Err(); err != nil {
		log.WithField("chat_id", chat.Id).Debugf("[Presence] the milestone throttle could not be given back: %s", chatRedisErrClass(err))
	}
}

// chatCommunityMilestoneRun is the milestone job: it reads the group's member count and posts one quiet line only when
// this caller won the monotonic high-water claim. The group's first observation stores a silent baseline. The claim is
// the database row (milestones.Observe), so it holds across replicas; a post that sent nothing for a reason that may
// pass gives the mark back. The job returns showsUpRitualKeep or showsUpRitualLost only: it owns its claim and a ritual
// day claim does not exist for it.
func chatCommunityMilestoneRun(ctx, root context.Context, _ *redis.Client, task chatRitualTask) (showsUpRitualEnd, string) {
	if presenceIsStaffGroup(task.chatID) || presenceHushed(task.chatID) {
		chatCommunitySkipped(chatCommunityMilestone)
		return showsUpRitualLost, "staff group, quiet or lockdown"
	}
	settings, err := communityMilestoneSwitch(ctx, task.chatID)
	if err != nil || !settings.MilestonesEnabled {
		chatCommunitySkipped(chatCommunityMilestone)
		return showsUpRitualLost, "switch off or unreadable"
	}
	task.threadID, task.threadFromSettings = settings.RitualThreadID, true
	count, err := communityMemberCount(ctx, task.bot, task.chatID)
	if err != nil {
		chatCommunitySkipped(chatCommunityMilestone)
		log.WithField("chat_id", task.chatID).Debugf("[Presence] the member count could not be read: %s", chatSendErrClass(err))
		return showsUpRitualLost, "count unreadable"
	}
	milestone := milestones.For(count)
	record, cancel := showsUpRecordContext(ctx)
	res, err := communityMilestoneObserve(record, task.chatID, milestone, showsUpNow())
	cancel()
	if err != nil {
		chatCommunitySkipped(chatCommunityMilestone)
		log.WithField("chat_id", task.chatID).Debug("[Presence] the milestone could not be recorded")
		return showsUpRitualLost, "milestone unrecorded"
	}
	if res.Outcome != milestones.Crossed {
		return showsUpRitualKeep, "no new milestone"
	}
	text := communityMilestoneText(task.chatID, milestone)
	end, why := showsUpRitualGiveBack, "no text"
	if text != "" {
		end, why = communityPost(ctx, root, task, text, nil)
	}
	if end != showsUpRitualGiveBack {
		if why == "sent" {
			showsUpCount(&showsUpMilestoneSentCount, communityFeatureMilestone, "sent")
		}
		return end, why
	}
	chatCommunitySkipped(chatCommunityMilestone)
	giveBack, cancelBack := showsUpRecordContext(ctx)
	defer cancelBack()
	if _, err := communityMilestoneRelease(giveBack, task.chatID, milestone, res.Previous); err != nil {
		log.WithField("chat_id", task.chatID).Debug("[Presence] the milestone claim could not be given back")
	}
	return showsUpRitualLost, why
}

// communityMilestoneText is the milestone line for the group's language: one fixed locale key with the round count as
// written. No member is named.
func communityMilestoneText(chatID, milestone int64) string {
	return chatCannedTextWith(chatID, "milestone_line", i18n.TranslationParams{"count": strconv.FormatInt(milestone, 10)})
}

// communityMemberCountLive reads a group's member count through the conversation pacer.
func communityMemberCountLive(ctx context.Context, b *gotgbot.Bot, chatID int64) (int64, error) {
	var count int64
	err, _ := showsUpPaced(ctx, chatID, func(callCtx context.Context) error {
		var getErr error
		count, getErr = b.GetChatMemberCountWithContext(callCtx, chatID, nil)
		return getErr
	})
	return count, err
}

// communityActivitySeenKey is the per-member throttle of the activity write (xenobot:presence:{<chat>}:act:seen:<user>).
func communityActivitySeenKey(chatID, userID int64) string {
	return presenceChatTag(chatID) + "act:seen:" + strconv.FormatInt(userID, 10)
}

// communityWelcomeBackCooldownKey is the per-group cooldown of the welcome-back (xenobot:presence:{<chat>}:wb:cd).
func communityWelcomeBackCooldownKey(chatID int64) string { return presenceChatTag(chatID) + "wb:cd" }

// communityActivityWatch is the activity side of the welcome-backs (MIL-02, P47-06), called by the group 13 watcher for an
// unaddressed message only (the addressed and vocative branches have already returned). It never ends an update, calls
// no provider and posts nothing itself. Cheapest first: a message that an active-floor turn took or that moderation is
// removing is never recorded; the Staff Group answer and the group's Welcome-backs switch come from the update's memos,
// so a group with the switch off costs no Redis call and no database write; a per-member SET NX throttle of
// communityActivitySeenTTL then holds the one database write back, so a member who spoke in the last 6 h costs none.
// Only then, on a bounded context of its own: no lockdown, no forget marker at or after the message, the group's
// welcome-back cooldown read (a Redis error counts as cooling), the one activity write that also decides the welcome
// (memberactivity.Observe), a second forget check that deletes a row written across a /forgetme, and last the group's
// own cooldown claim before one job is queued on the ritual lane. The member's names stay in memory on the job.
func communityActivityWatch(b *gotgbot.Bot, ctx *ext.Context, userID int64) {
	client := communityActivityGate(ctx)
	if client == nil {
		return
	}
	msg, chat := ctx.EffectiveMessage, ctx.EffectiveChat
	runCtx, cancel := context.WithTimeout(context.Background(), communityActivityTimeout)
	defer cancel()
	if !communityActivityRecord(runCtx, client, chat.Id, userID, msg.Date) {
		return
	}
	task := chatRitualTask{
		bot: b, chatID: chat.Id, kind: chatCommunityWelcomeBack, day: strconv.FormatInt(userID, 10),
		userID: userID, messageID: msg.MessageId, threadID: chatMessageThreadID(msg), member: *ctx.EffectiveSender.User,
	}
	if chatCommunityEnqueue(task) {
		return
	}
	// A refused job (draining, full queue) gives the group's cooldown back; the member's own claim stays used (lost, never twice).
	record, cancelRecord := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancelRecord()
	if err := client.Del(record, communityWelcomeBackCooldownKey(chat.Id)).Err(); err != nil {
		log.WithField("chat_id", chat.Id).Debugf("[Presence] the welcome-back cooldown could not be given back: %s", chatRedisErrClass(err))
	}
}

// communityActivityGate is the cheap front of communityActivityWatch: it answers the Redis client when the update's
// message may be recorded and nil when it may not. A message an active-floor turn took, one moderation is removing, a
// Staff Group's (the memoised answer, which fails closed) and a group whose Welcome-backs switch is off or unreadable
// (the update's memoised settings read) are never recorded, and none of them costs a Redis call.
func communityActivityGate(ctx *ext.Context) *redis.Client {
	msg, chat := ctx.EffectiveMessage, ctx.EffectiveChat
	if msg == nil || chat == nil || ctx.EffectiveSender == nil || ctx.EffectiveSender.User == nil || chatDraining.Load() {
		return nil
	}
	if taken, _ := ctx.Data[chatActiveFloorEnqueuedKey].(bool); taken || updateModerated(ctx) || presenceIsStaffGroupMemo(ctx, chat.Id) {
		return nil
	}
	settings, err := presenceSettingsOnce(ctx, chat.Id, chatWatchTimeout)
	if err != nil || !settings.WelcomeBackEnabled {
		return nil
	}
	return chatRedisClient()
}

// communityActivityRecord is the recording half of communityActivityWatch on the bounded context of its own, and
// answers whether this message makes a welcome-back job. The per-member throttle claim comes first, so a member who
// spoke in the last communityActivitySeenTTL costs no database write; then no lockdown and no forget marker at or after
// the message, the group's welcome-back cooldown read (a Redis error counts as cooling), the one activity write that
// also decides the welcome (memberactivity.Observe; in a quiet time the day is noted and nobody is welcomed), a second forget check that deletes a row written across a
// /forgetme or a seen leave, and last the group's own cooldown claim.
func communityActivityRecord(ctx context.Context, client *redis.Client, chatID, userID, sentAt int64) bool {
	if !showsUpTake(ctx, client, communityActivitySeenKey(chatID, userID), communityActivitySeenTTL) {
		return false
	}
	if presenceIsLockedDown(chatID) || chatIsForgotten(ctx, client, chatID, userID, sentAt) {
		return false
	}
	cooling := true
	if n, existsErr := client.Exists(ctx, communityWelcomeBackCooldownKey(chatID)).Result(); existsErr == nil {
		cooling = n > 0
	}
	welcome, err := communityActivityObserve(ctx, chatID, userID, showsUpNow(), memberactivity.WelcomeRule{
		Allow:    !cooling && !chatIsQuiet(chatID),
		MinDays:  communityWelcomeBackMinDays,
		Gap:      communityWelcomeBackGap,
		Cooldown: communityWelcomeBackMemberCooldown,
	})
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Debug("[Presence] the member activity could not be recorded")
		return false
	}
	if chatIsForgotten(ctx, client, chatID, userID, sentAt) {
		record, cancelRecord := showsUpRecordContext(ctx)
		defer cancelRecord()
		if _, delErr := chatActivityDeleteMember(record, chatID, userID); delErr != nil {
			log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Debug("[Presence] the activity of a forgotten member could not be deleted")
		}
		return false
	}
	return welcome && showsUpTake(ctx, client, communityWelcomeBackCooldownKey(chatID), communityWelcomeBackChatCooldown)
}

// chatCommunityWelcomeBackRun is the welcome-back job: one quiet reply to the returning member's message, in the
// message's own topic. The member's 60-day claim and the group's cooldown were taken before the job was queued. A job
// that posts nothing for a reason that may pass gives the group's cooldown back and leaves the member's claim used: a
// welcome-back can be lost but is never sent twice. It owns its claims, so it never asks for the ritual day claim back.
func chatCommunityWelcomeBackRun(ctx, root context.Context, client *redis.Client, task chatRitualTask) (showsUpRitualEnd, string) {
	if presenceIsStaffGroup(task.chatID) || presenceHushed(task.chatID) {
		chatCommunitySkipped(chatCommunityWelcomeBack)
		communityWelcomeBackGiveBack(ctx, client, task.chatID)
		return showsUpRitualLost, "staff group, quiet or lockdown"
	}
	settings, err := communityWelcomeBackSwitch(ctx, task.chatID)
	if err != nil || !settings.WelcomeBackEnabled {
		chatCommunitySkipped(chatCommunityWelcomeBack)
		communityWelcomeBackGiveBack(ctx, client, task.chatID)
		return showsUpRitualLost, "switch off or unreadable"
	}
	text := communityWelcomeBackText(task.chatID, task.member)
	end, why := showsUpRitualGiveBack, "no text"
	if text != "" {
		reply := &gotgbot.ReplyParameters{MessageId: task.messageID, AllowSendingWithoutReply: false}
		end, why = communityPost(ctx, root, task, text, reply)
	}
	switch {
	case why == "sent":
		showsUpCount(&showsUpWelcomeBackSentCount, communityFeatureWelcomeBack, "sent")
	case end == showsUpRitualGiveBack:
		chatCommunitySkipped(chatCommunityWelcomeBack)
	}
	if end == showsUpRitualGiveBack {
		communityWelcomeBackGiveBack(ctx, client, task.chatID)
		return showsUpRitualLost, why
	}
	return end, why
}

// communityWelcomeBackGiveBack gives the group's welcome-back cooldown back, on a context a shutdown cannot cancel.
func communityWelcomeBackGiveBack(ctx context.Context, client *redis.Client, chatID int64) {
	if client == nil {
		return
	}
	record, cancel := showsUpRecordContext(ctx)
	defer cancel()
	if err := client.Del(record, communityWelcomeBackCooldownKey(chatID)).Err(); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Presence] the welcome-back cooldown could not be given back: %s", chatRedisErrClass(err))
	}
}

// communityWelcomeBackText is the welcome-back line for the group's language: one fixed locale key and the member named
// through memberReqMention (bidirectional controls stripped, 64 runes, isolated, HTML escaped). No member text passes
// through the translator.
func communityWelcomeBackText(chatID int64, member gotgbot.User) string {
	fallback := chatCannedTextWith(chatID, "mreq_name_unknown", i18n.TranslationParams{"id": strconv.FormatInt(member.Id, 10)})
	if fallback == "" {
		fallback = strconv.FormatInt(member.Id, 10)
	}
	return chatCannedTextWith(chatID, "welcomeback_line", i18n.TranslationParams{"name": memberReqMention(member, fallback)})
}
