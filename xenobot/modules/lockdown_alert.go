package modules

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lockdown"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// A lockdown's alert is a message posted where staff will see it. The worker decides
// it once per lockdown (lockdownPlanAlerts, one conditional update that also creates
// one copy row per destination) and then posts each pending copy through the lockdown
// pacer (lockdownPostAlerts). The locked group itself gets one only when a trigger locked it
// and there is no other place, and that copy names no account and no invite link.

const (
	// lockdownAlertBatch is how many pending copies one cycle posts.
	lockdownAlertBatch = 20
	// lockdownGroupPlaceholder stands in for the locked group's name until the translated
	// text is assembled, so a group title is never run through the translator.
	lockdownGroupPlaceholder = "<<lockdown-group>>"
	// lockdownSamplePlaceholder stands in for the burst sample's account lines until the
	// translated text is assembled, so a name is never run through the translator.
	lockdownSamplePlaceholder = "<<lockdown-sample>>"
	// lockdownLinkPlaceholder stands in for an invite link until the translated text is
	// assembled, so a link is never run through the translator.
	lockdownLinkPlaceholder = "<<lockdown-link>>"
	// lockdownAlertSampleMax is how many accounts of the burst an alert lists.
	lockdownAlertSampleMax = 10
	// lockdownDetailSuperseded is the detail of a reminder copy that was never posted
	// because a newer reminder was due by the time its turn came.
	lockdownDetailSuperseded = "superseded"
	// lockdownDetailNoLongerLinked is the detail of a staff copy that was never posted
	// because the locked group is not linked to that Staff Group any more.
	lockdownDetailNoLongerLinked = "no longer linked"
	// lockdownDetailElsewhere is the detail of a group copy that was never posted because the
	// group got a Staff Group or a log channel first.
	lockdownDetailElsewhere = "another destination now"
)

// The lockdown| callback namespace: the buttons of an alert and of the confirm cards
// they open. Field a is the action, r the alert copy row's ID, and Confirm and Cancel
// also carry the asker u and, on Confirm, the expiry e in unix minutes.
const (
	lockdownCallbackNamespace = "lockdown"
	// lockdownActLiftAsk is the alert's Lift lockdown button.
	lockdownActLiftAsk = "lk"
	// lockdownActLiftConfirm is the confirm card's Confirm button.
	lockdownActLiftConfirm = "lc"
	// lockdownActCancel is the confirm card's Cancel button.
	lockdownActCancel = "x"
	// lockdownActBanAsk is the alert's Ban N recent joiners button.
	lockdownActBanAsk = "bn"
	// lockdownActBanConfirm is the Ban confirm card's Confirm button.
	lockdownActBanConfirm = "bc"
	// lockdownActRevokeAsk is the alert's Revoke link button.
	lockdownActRevokeAsk = "rk"
	// lockdownActRevokeConfirm is the Revoke confirm card's Confirm button.
	lockdownActRevokeConfirm = "rc"
)

// lockdownReminderEvery is how often a lockdown nobody lifted is announced again,
// counted from the moment its alert was decided (alert_started_at), not from the lock.
// A variable so a test can age an alert instead of sleeping.
var lockdownReminderEvery = time.Hour

// lockdownGroupReminderEvery is how often the locked group itself is reminded after its first
// reminder, which comes at the usual time: every member reads it, so it comes less often than a
// Staff Group's. Chosen by the author, not measured.
var lockdownGroupReminderEvery = 6 * time.Hour

// lockdownCardLifetime is how long a confirm card's Confirm button stays valid. It is
// written into the button as an expiry minute, so the card needs no stored state and
// works with Redis down. A variable so a test can shorten it.
var lockdownCardLifetime = 5 * time.Minute

// lockdownAlertKeyboard is the keyboard an alert copy is posted with: a row holding the
// Lift lockdown button, a second row holding the Ban recent joiners button and, while
// the copy's stored link is one the bot can revoke and none was revoked yet, a third row
// holding the Revoke link button. The Ban label carries the number of accounts a run started now would act on (approved users,
// the bot and people an admin let in are left out), or a generic label when that number
// is 0 or cannot be read. A button whose data does not encode is left out and logged,
// because a dead button is never sent; with no button left it returns nil.
func lockdownAlertKeyboard(b *gotgbot.Bot, tr *i18n.Translator, slot *models.ChatLockdownAlert, ld *models.ChatLockdown) *gotgbot.InlineKeyboardMarkup {
	copyID := strconv.FormatUint(uint64(slot.ID), 10)
	var rows [][]gotgbot.InlineKeyboardButton

	if data := encodeCallbackData(lockdownCallbackNamespace, map[string]string{
		"a": lockdownActLiftAsk,
		"r": copyID,
	}); data != "" {
		rows = append(rows, []gotgbot.InlineKeyboardButton{
			{Text: lockdownText(tr, "lockdown_alert_btn_lift"), CallbackData: data},
		})
	} else {
		log.Errorf("[Lockdown] the Lift button of alert copy %d (lockdown %d) did not encode and is left out", slot.ID, ld.ID)
	}

	if data := encodeCallbackData(lockdownCallbackNamespace, map[string]string{
		"a": lockdownActBanAsk,
		"r": copyID,
	}); data != "" {
		rows = append(rows, []gotgbot.InlineKeyboardButton{
			{Text: lockdownBanButtonLabel(b, tr, ld), CallbackData: data},
		})
	} else {
		log.Errorf("[Lockdown] the Ban button of alert copy %d (lockdown %d) did not encode and is left out", slot.ID, ld.ID)
	}

	// Revoke only for a link the bot could revoke (shown in full, so it made it) and only
	// until a revoke was recorded: after that no copy offers it again.
	if lockdownLinkRevocable(slot.Link) && ld.LinkRevokedAt == nil {
		if data := encodeCallbackData(lockdownCallbackNamespace, map[string]string{
			"a": lockdownActRevokeAsk,
			"r": copyID,
		}); data != "" {
			rows = append(rows, []gotgbot.InlineKeyboardButton{
				{Text: lockdownText(tr, "lockdown_alert_btn_revoke"), CallbackData: data},
			})
		} else {
			log.Errorf("[Lockdown] the Revoke button of alert copy %d (lockdown %d) did not encode and is left out", slot.ID, ld.ID)
		}
	}

	if len(rows) == 0 {
		return nil
	}
	return &gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// lockdownBanButtonLabel is the Ban button's text: the candidate count when it is above
// 0, the generic label when it is 0 or the approved users or the count cannot be read.
func lockdownBanButtonLabel(b *gotgbot.Bot, tr *i18n.Translator, ld *models.ChatLockdown) string {
	excluded, err := lockdownBanExcluded(b, ld.ChatID)
	if err != nil {
		log.Warnf("[Lockdown] the approved users of chat %d could not be read for the Ban button: %v", ld.ChatID, err)
		return lockdownText(tr, "lockdown_alert_btn_ban_any")
	}
	count, err := lockdown.CountBanCandidatesFresh(ld.ID, excluded)
	if err != nil || count <= 0 {
		return lockdownText(tr, "lockdown_alert_btn_ban_any")
	}
	return lockdownText(tr, "lockdown_alert_btn_ban", i18n.TranslationParams{
		"count": strconv.FormatInt(count, 10),
	})
}

// lockdownLogChat is the locked group as a log post names it. A lockdown only exists in a
// supergroup, and the stored title may be empty for a lockdown from before titles were
// kept.
func lockdownLogChat(ld *models.ChatLockdown) *gotgbot.Chat {
	return &gotgbot.Chat{Id: ld.ChatID, Title: ld.ChatTitle, Type: "supergroup"}
}

// lockdownAlertDestinations lists the copies a lockdown's alert is posted as: one for
// the Staff Group the locked group is linked to, read uncached at decision time, and one
// for the group's log channel when its admin category is on (the same resolver as every
// log post, logChannelOf). With neither, a lockdown a trigger started is told in the
// locked group itself, because its admins would not hear of it otherwise, and one an admin
// started has no copy. A failed lookup of the link is returned, so the cycle retries and
// nothing is decided.
func lockdownAlertDestinations(ld *models.ChatLockdown) ([]models.ChatLockdownAlert, error) {
	var slots []models.ChatLockdownAlert
	link, err := staff.GetLinkOfGroupFresh(ld.ChatID)
	if err != nil {
		return nil, err
	}
	if link != nil {
		slots = append(slots, models.ChatLockdownAlert{
			LockdownID: ld.ID,
			ChatID:     ld.ChatID,
			Kind:       models.AlertKindAlert,
			Seq:        0,
			Dest:       models.AlertDestStaff,
			DestChatID: link.StaffChatID,
		})
	}
	if channelID, ok := logChannelOf(context.Background(), ld.ChatID, logchannels.CategoryAdmin); ok {
		slots = append(slots, models.ChatLockdownAlert{
			LockdownID: ld.ID,
			ChatID:     ld.ChatID,
			Kind:       models.AlertKindAlert,
			Seq:        0,
			Dest:       models.AlertDestLog,
			DestChatID: channelID,
		})
	}
	if len(slots) == 0 && lockdownStartedAutomatically(ld) {
		slots = append(slots, models.ChatLockdownAlert{
			LockdownID: ld.ID,
			ChatID:     ld.ChatID,
			Kind:       models.AlertKindAlert,
			Seq:        0,
			Dest:       models.AlertDestGroup,
			DestChatID: ld.ChatID,
		})
	}
	return slots, nil
}

// lockdownBurstSnapshot reads the recent-joins tracker for the ten minutes before the
// lock (locked_at minus lockdownRecentWindow, up to locked_at) and returns its joins as
// pre-lockdown burst rows, to be saved with the alert in the same transaction, so
// nothing later needs Redis. Joins after locked_at are the lockdown's own joiner rows.
// The tracker is best effort: without Redis it returns nothing, and a failed read is
// logged at warn and treated as empty, because the alert must still post. The bot's
// own ID is skipped, and so is every join the tracker noted as performed by an admin
// (lockdownRecentJoin.AdminAdded), the joins the guard would have let in.
//
// For a lockdown the flood trigger started it adds the flooding accounts too (D-17): the
// recently joined accounts that posted in the flood window, saved at the moment the
// trigger fired, however long ago they joined (lockdownMergeFlooders). A lockdown the AI
// burst trigger started adds the recent joiners behind the counted spam verdicts the same
// way (lockdownMergeAISpammers); an established member whose verdict counted is never saved,
// so "Ban N recent joiners" cannot offer one (WR-04).
func lockdownBurstSnapshot(b *gotgbot.Bot, ld *models.ChatLockdown) []models.ChatLockdownBurst {
	if ld.LockedAt == nil {
		return nil
	}
	lockedAt := *ld.LockedAt
	joins, err := lockdownRecentLookup(ld.ChatID, lockedAt.Add(-lockdownRecentWindow), lockedAt)
	if err != nil {
		log.Warnf("[Lockdown] the recent joins of chat %d could not be read for the alert of lockdown %d: %v", ld.ChatID, ld.ID, err)
		joins = nil
	}
	switch ld.TriggerKind {
	case models.LockdownTriggerFlood:
		joins = lockdownMergeFlooders(b, ld, joins)
	case models.LockdownTriggerAIBurst:
		joins = lockdownMergeAISpammers(b, ld, joins)
	}
	rows := make([]models.ChatLockdownBurst, 0, len(joins))
	for _, join := range joins {
		if b != nil && join.UserID == b.Id {
			continue
		}
		if join.AdminAdded {
			// An admin let this account in (LKR-07): it is no raider, so it is neither listed
			// in the alert's sample and counts nor queued by "Ban N recent joiners".
			continue
		}
		joinedAt := join.At.UTC()
		rows = append(rows, models.ChatLockdownBurst{
			ChatID:     ld.ChatID,
			UserID:     join.UserID,
			FirstName:  join.Name,
			Username:   join.Username,
			IsBot:      join.Bot,
			InviteLink: join.Link,
			Source:     models.BurstSourcePre,
			JoinedAt:   &joinedAt,
		})
	}
	return rows
}

// lockdownMergeFlooders adds the flooding accounts of a flood lockdown to the tracker's
// joins, from the snapshot the flood trigger saved when it fired (raidFloodersLookup).
// See lockdownMergeSnapshot for how they are merged.
func lockdownMergeFlooders(b *gotgbot.Bot, ld *models.ChatLockdown, joins []lockdownRecentJoin) []lockdownRecentJoin {
	return lockdownMergeSnapshot(b, ld, joins, raidFloodersLookup, "flooding")
}

// lockdownMergeAISpammers adds the accounts behind an AI burst lockdown's spam verdicts to
// the tracker's joins, from the snapshot the AI trigger saved when it fired
// (raidAISpammersLookup), which holds recent joiners only. See lockdownMergeSnapshot for how
// they are merged.
func lockdownMergeAISpammers(b *gotgbot.Bot, ld *models.ChatLockdown, joins []lockdownRecentJoin) []lockdownRecentJoin {
	return lockdownMergeSnapshot(b, ld, joins, raidAISpammersLookup, "spamming")
}

// lockdownMergeSnapshot adds the accounts of a trigger's snapshot to the tracker's joins.
// The accounts come from lookup, the snapshot the trigger saved when it fired (no Redis or
// no snapshot adds nothing, a failed read is logged at warn and adds nothing, because the
// alert must still post); what names them in the warn logs. They are merged by user ID: an
// account the tracker also saw keeps the tracker's name, username, link and bot flag, and
// the earlier of the two times wins. An account the tracker never saw is named from the
// users table with one query (a failed read leaves the names empty, and the account is still
// saved), with the name and username capped as the tracker caps them. The bot itself is
// skipped. The result is ordered by time, then user ID.
func lockdownMergeSnapshot(
	b *gotgbot.Bot,
	ld *models.ChatLockdown,
	joins []lockdownRecentJoin,
	lookup func(int64) ([]lockdownRecentJoin, error),
	what string,
) []lockdownRecentJoin {
	flooders, err := lookup(ld.ChatID)
	if err != nil {
		log.Warnf("[Lockdown] the %s accounts of chat %d could not be read for the alert of lockdown %d: %v", what, ld.ChatID, ld.ID, err)
		return joins
	}
	if len(flooders) == 0 {
		return joins
	}

	merged := slices.Clone(joins)
	index := make(map[int64]int, len(merged)+len(flooders))
	for i, join := range merged {
		index[join.UserID] = i
	}
	var unnamed []int64
	for _, flooder := range flooders {
		if b != nil && flooder.UserID == b.Id {
			continue
		}
		if i, seen := index[flooder.UserID]; seen {
			if flooder.At.Before(merged[i].At) {
				merged[i].At = flooder.At
			}
			continue
		}
		index[flooder.UserID] = len(merged)
		merged = append(merged, flooder)
		unnamed = append(unnamed, flooder.UserID)
	}

	if len(unnamed) > 0 {
		names, err := user.FindUsersByIDs(unnamed)
		if err != nil {
			log.Warnf("[Lockdown] the names of the %s accounts of chat %d could not be read for the alert of lockdown %d: %v", what, ld.ChatID, ld.ID, err)
		}
		for _, id := range unnamed {
			row, found := names[id]
			if !found {
				continue
			}
			i := index[id]
			merged[i].Name = lockdownCapRunes(row.Name, lockdownNameMaxRunes)
			merged[i].Username = lockdownCapRunes(row.UserName, lockdownRecentUsernameMaxRunes)
		}
	}

	slices.SortFunc(merged, func(x, y lockdownRecentJoin) int {
		if c := x.At.Compare(y.At); c != 0 {
			return c
		}
		return cmp.Compare(x.UserID, y.UserID)
	})
	return merged
}

// lockdownPlanAlerts decides the alert of every confirmed active lockdown that has
// none yet. Whoever wins lockdown.BeginAlert for a lockdown creates its copies and
// saves the tracker's pre-lockdown joins as its burst rows; a lockdown with no
// destination (one an admin started) is still stamped, so a Staff Group linked later never
// gets an alert for a lockdown that began before the link. It reports whether any lockdown
// was decided here.
func lockdownPlanAlerts(ctx context.Context, b *gotgbot.Bot) bool {
	rows, err := lockdown.ListAlertsToPlanFresh(lockdownWorkerBatch)
	if err != nil {
		log.Errorf("[Lockdown] alerts to plan could not be listed: %v", err)
		return false
	}
	progress := false
	for i := range rows {
		if ctx.Err() != nil {
			return progress
		}
		ld := &rows[i]
		slots, err := lockdownAlertDestinations(ld)
		if err != nil {
			log.Warnf("[Lockdown] alert destinations of lockdown %d could not be read: %v", ld.ID, err)
			continue
		}
		burst := lockdownBurstSnapshot(b, ld)
		won, err := lockdown.BeginAlert(ld.ID, lockdown.AlertPlan{Slots: slots, Burst: burst})
		if err != nil {
			log.Warnf("[Lockdown] alert of lockdown %d could not be decided: %v", ld.ID, err)
			continue
		}
		if won {
			progress = true
		}
	}
	return progress
}

// lockdownReminderSeqFor is the sequence number of the reminder due at now: how many whole
// every periods passed since the lockdown's alert was decided. It is 0 while the first period
// is not over, when every is not positive, and for a lockdown whose alert was not decided.
// Only the current number is ever planned, so a long outage never owes a backlog.
func lockdownReminderSeqFor(ld *models.ChatLockdown, now time.Time, every time.Duration) int {
	if ld.AlertStartedAt == nil || every <= 0 {
		return 0
	}
	elapsed := now.Sub(*ld.AlertStartedAt)
	if elapsed < 0 {
		return 0
	}
	return int(elapsed / every)
}

// lockdownReminderSeq delegates to lockdownReminderSeqFor with the package-variable default
// lockdownReminderEvery.
func lockdownReminderSeq(ld *models.ChatLockdown, now time.Time) int {
	return lockdownReminderSeqFor(ld, now, lockdownReminderEvery)
}

// lockdownReminderIntervalFor returns the effective reminder interval for chatID, deferring
// to lockdownReminderEvery when no custom lockdown_reminder_mins override is stored.
func lockdownReminderIntervalFor(ctx context.Context, chatID int64) time.Duration {
	return advLockdownReminderEvery(advThresholdsFor(ctx, chatID))
}

// lockdownNextReminderSeq returns the sequence number of the next reminder due at now, or 0
// when none is due. It preserves the elapsed/every bucket progression when the interval is
// unchanged (skipping missed buckets after an outage without catch-up), while also handling
// mid-lockdown interval lengthening: when lastSeq already equals or exceeds elapsed/every,
// a new reminder (lastSeq + 1) becomes due once every has elapsed since lastAt.
func lockdownNextReminderSeq(ld *models.ChatLockdown, now time.Time, every time.Duration, lastSeq int, lastAt time.Time) int {
	bucket := lockdownReminderSeqFor(ld, now, every)
	if lastSeq <= 0 {
		return bucket
	}
	if bucket > lastSeq {
		return bucket
	}
	if every > 0 && !lastAt.IsZero() && now.Sub(lastAt) >= every {
		return lastSeq + 1
	}
	return 0
}

// lockdownReminderSuperseded reports whether a pending reminder slot is behind a newer
// reminder seq (either due under the current interval or already planned). The locked group is
// reminded less often than the interval, so only a planned one is newer there.
func lockdownReminderSuperseded(ctx context.Context, ld *models.ChatLockdown, slot *models.ChatLockdownAlert) bool {
	interval := lockdownReminderIntervalFor(ctx, ld.ChatID)
	if slot.Dest != models.AlertDestGroup && slot.Seq < lockdownReminderSeqFor(ld, time.Now(), interval) {
		return true
	}
	lastSeq, _, err := lockdown.LatestReminder(ld.ID)
	return err == nil && slot.Seq < lastSeq
}

// lockdownReminderBatch is how many lockdowns one cycle of the reminder planner reads.
// A variable so a test can make it small.
var lockdownReminderBatch = lockdownWorkerBatch

// lockdownReminderCursor is the highest lockdown ID the reminder planner read in its
// last cycle on this replica. The next cycle reads the batch after it, and a batch
// shorter than lockdownReminderBatch starts over from the lowest ID, so with more due
// lockdowns than one batch every lockdown is reached within a few cycles instead of
// the lowest IDs over and over. It is in memory only: a restart starts from the lowest
// ID, and each replica keeps its own (planning is ON CONFLICT DO NOTHING, so two
// replicas planning one lockdown create its reminder once).
var lockdownReminderCursor atomic.Uint64

// lockdownPlanReminders plans the reminder that is due for every confirmed active
// lockdown whose alert was decided (lockdownPlanReminder). It reports whether any copy was
// planned here.
func lockdownPlanReminders(ctx context.Context, _ *gotgbot.Bot) bool {
	after := uint(lockdownReminderCursor.Load())
	rows, err := lockdown.ListRemindableFresh(after, lockdownReminderBatch)
	if err != nil {
		log.Errorf("[Lockdown] lockdowns that may need a reminder could not be listed: %v", err)
		return false
	}
	if len(rows) < lockdownReminderBatch {
		// The end of the list: the next cycle starts over from the lowest ID.
		lockdownReminderCursor.Store(0)
	} else {
		lockdownReminderCursor.Store(uint64(rows[len(rows)-1].ID))
	}
	now := time.Now()
	progress := false
	for i := range rows {
		if ctx.Err() != nil {
			return progress
		}
		planned, err := lockdownPlanReminder(ctx, &rows[i], now)
		if err != nil {
			log.Warnf("[Lockdown] a reminder of lockdown %d could not be planned: %v", rows[i].ID, err)
			continue
		}
		progress = progress || planned
	}
	return progress
}

// lockdownPlanReminder plans the reminder of one lockdown when it is due. The destinations are
// the alert's destination kinds, each resolved again now (lockdownAlertDestinations): a Staff
// Group the group was unlinked from, a log channel whose admin category is off and a kind the
// alert never went to get no reminder. The copies are inserted with ON CONFLICT DO NOTHING, so
// whichever replica plans first creates them and the others add nothing.
//
// A lockdown whose alert went to the locked group itself is different in two ways. A Staff
// Group or log channel that appears during it gets an alert of its own at once, and from then
// on the reminders, the first a full interval after that alert, while the group gets no more.
// And the group's own reminders come every lockdownGroupReminderEvery after the first.
func lockdownPlanReminder(ctx context.Context, ld *models.ChatLockdown, now time.Time) (bool, error) {
	kinds, err := lockdown.AlertDestKinds(ld.ID)
	if err != nil || len(kinds) == 0 {
		return false, err
	}
	interval := lockdownReminderIntervalFor(ctx, ld.ChatID)
	lastSeq, lastAt, err := lockdown.LatestReminder(ld.ID)
	if err != nil {
		return false, err
	}
	seq := lockdownNextReminderSeq(ld, now, interval, lastSeq, lastAt)
	toldInGroup := slices.Contains(kinds, models.AlertDestGroup)
	if seq < 1 && !toldInGroup {
		return false, nil
	}
	slots, err := lockdownAlertDestinations(ld)
	if err != nil {
		return false, err
	}
	var plan, late []models.ChatLockdownAlert
	for _, slot := range slots {
		if slices.Contains(kinds, slot.Dest) {
			plan = append(plan, slot)
		} else if toldInGroup {
			late = append(late, slot)
		}
	}
	if len(late) > 0 {
		inserted, err := lockdown.PlanLateAlerts(ld.ID, late)
		return inserted > 0, err
	}
	if seq < 1 || len(plan) == 0 {
		return false, nil
	}
	if toldInGroup {
		if plan[0].Dest == models.AlertDestGroup {
			if lastSeq > 0 && now.Sub(lastAt) < max(interval, lockdownGroupReminderEvery) {
				return false, nil
			}
		} else if alertAt, err := lockdown.LatestAlertAt(ld.ID); err != nil || now.Sub(alertAt) < interval {
			return false, err
		}
	}
	inserted, err := lockdown.PlanReminderSlots(ld.ID, seq, plan)
	return inserted > 0, err
}

// lockdownSlotTranslator is the translator of the chat a copy is posted in: the Staff
// Group for a staff copy, the locked group (whose log channel gets it) for a log copy.
// lockdownSlotClock is the zone a copy shows its times in: the Staff Group's for a Staff Group copy, the
// locked group's for the log channel copy.
func lockdownSlotClock(slot *models.ChatLockdownAlert) *time.Location {
	if slot.Dest == models.AlertDestLog {
		return chatClockOf(slot.ChatID)
	}
	return chatClockOf(slot.DestChatID)
}

// lockdownSlotTranslator is the language of a copy's destination.
func lockdownSlotTranslator(slot *models.ChatLockdownAlert) *i18n.Translator {
	if slot.Dest == models.AlertDestLog {
		return staffChatTranslator(slot.ChatID)
	}
	return staffChatTranslator(slot.DestChatID)
}

// lockdownGroupLabel names the locked group for an alert: its stored title, escaped and
// in bold, or the chat ID in code tags when the title was never stored (a lockdown from
// before titles were kept).
func lockdownGroupLabel(ld *models.ChatLockdown) string {
	if ld.ChatTitle == "" {
		return fmt.Sprintf("<code>%d</code>", ld.ChatID)
	}
	return "<b>" + html.EscapeString(ld.ChatTitle) + "</b>"
}

// lockdownRenderSampleAccount is one line of the burst sample: a bullet, the name
// (capped and escaped), the @username when there is one, the ID in code tags and a
// translated mark for a bot. Every user string is escaped here and never passes through
// the translator.
func lockdownRenderSampleAccount(tr *i18n.Translator, account lockdown.BurstAccount) string {
	var line strings.Builder
	line.WriteString("• ")
	line.WriteString(html.EscapeString(lockdownCapRunes(account.FirstName, lockdownNameMaxRunes)))
	if account.Username != "" {
		line.WriteString(" @")
		line.WriteString(html.EscapeString(lockdownCapRunes(account.Username, lockdownRecentUsernameMaxRunes)))
	}
	line.WriteString(" (<code>")
	line.WriteString(strconv.FormatInt(account.UserID, 10))
	line.WriteString("</code>)")
	if account.IsBot {
		line.WriteString(" · ")
		line.WriteString(lockdownText(tr, "lockdown_alert_bot_mark"))
	}
	return line.String()
}

// lockdownCountsLine is an alert's line of how many accounts are behind the trigger.
func lockdownCountsLine(tr *i18n.Translator, counts lockdown.BurstCounts, kind string) string {
	key := "lockdown_alert_counts"
	switch kind {
	case models.LockdownTriggerFlood:
		key = "lockdown_alert_counts_flood"
	case models.LockdownTriggerAIBurst:
		key = "lockdown_alert_counts_ai"
	}
	return lockdownText(tr, key, i18n.TranslationParams{
		"before": strconv.FormatInt(counts.Before, 10),
		"since":  strconv.FormatInt(counts.Since, 10),
	})
}

// lockdownRenderSample is the burst part of an alert: the counts behind the trigger,
// then, when the burst is not empty, a title, one line per listed account and an "and N
// more" line for the accounts not listed. The counts line of a flood lockdown says that
// the listed accounts are the flooding accounts as well as the joins just before the lock;
// that of an AI burst names the accounts behind the spam verdicts and does not say they
// joined, because it is not the join counts line; every other kind says only who
// joined. The account lines hold user text, so they are
// built outside the translator and spliced in after it, in place of a token.
func lockdownRenderSample(tr *i18n.Translator, accounts []lockdown.BurstAccount, counts lockdown.BurstCounts, kind string) string {
	lines := []string{lockdownCountsLine(tr, counts, kind)}
	total := counts.Before + counts.Since
	if total == 0 {
		return lockdownJoinLines(lines)
	}
	lines = append(lines, lockdownText(tr, "lockdown_alert_sample_title"), lockdownSamplePlaceholder)
	if rest := total - int64(len(accounts)); rest > 0 {
		lines = append(lines, lockdownText(tr, "lockdown_alert_sample_more", i18n.TranslationParams{
			"count": strconv.FormatInt(rest, 10),
		}))
	}
	listed := make([]string, 0, len(accounts))
	for _, account := range accounts {
		listed = append(listed, lockdownRenderSampleAccount(tr, account))
	}
	return lockdownSplice(lockdownJoinLines(lines), lockdownSamplePlaceholder, strings.Join(listed, "\n"))
}

// lockdownLinkRevocable reports whether the bot could revoke an invite link it saw:
// the link is not empty and was not cut short. Telegram reports a link made by another
// admin cut short with "..." (or "…"), and a bot can revoke only a link in full.
func lockdownLinkRevocable(link string) bool {
	return link != "" && !strings.Contains(link, "...") && !strings.Contains(link, "…")
}

// lockdownRenderLinkLine is the invite-link part of an alert: the link most of the burst
// used with how many joined through it, a pointer to Telegram's own settings when that
// link was cut short and so cannot be revoked by the bot, and, when other links were used
// too, how many others. links is TopInviteLinksFresh's answer, most used first. It
// returns the text, empty when no link was reported, and the top link as the alert shows
// it. The link is HTML-escaped in code tags and spliced in after the translator.
func lockdownRenderLinkLine(tr *i18n.Translator, links []lockdown.InviteLinkCount) (text, top string) {
	if len(links) == 0 {
		return "", ""
	}
	top = links[0].Link
	lines := []string{lockdownSplice(
		lockdownText(tr, "lockdown_alert_link_line", i18n.TranslationParams{
			"link":  lockdownLinkPlaceholder,
			"count": strconv.FormatInt(links[0].Count, 10),
		}),
		lockdownLinkPlaceholder, "<code>"+html.EscapeString(top)+"</code>",
	)}
	if !lockdownLinkRevocable(top) {
		lines = append(lines, lockdownText(tr, "lockdown_alert_link_foreign"))
	}
	if others := len(links) - 1; others > 0 {
		lines = append(lines, lockdownText(tr, "lockdown_alert_link_others", i18n.TranslationParams{
			"count": strconv.Itoa(others),
		}))
	}
	return lockdownJoinLines(lines), top
}

// lockdownAlertTriggerLine is the alert's line saying how the lockdown was triggered. A
// join surge names its count and window, a flood its count, window and the percent from
// new members, an AI burst its count of spam verdicts and window; any other kind, a manual
// lockdown included, names who started it with
// /lockdown. The numbers come from the row's trigger columns, never from the reason, so
// each destination reads them in its own language. They are passed as strings built with
// strconv and by name only, so the translator's legacy printf pass never meets the
// percent sign. The starter's name is user-controlled and goes in after translation.
func lockdownAlertTriggerLine(tr *i18n.Translator, ld *models.ChatLockdown, lockedAt time.Time, loc *time.Location) string {
	count := strconv.Itoa(ld.TriggerCount)
	window := strconv.Itoa(ld.TriggerWindow)
	switch ld.TriggerKind {
	case models.LockdownTriggerJoinSurge:
		return lockdownText(tr, "lockdown_alert_trigger_join_surge", i18n.TranslationParams{
			"count":  count,
			"window": window,
			"time":   lockdownTime(lockedAt, loc),
		})
	case models.LockdownTriggerFlood:
		return lockdownText(tr, "lockdown_alert_trigger_flood", i18n.TranslationParams{
			"count":   count,
			"window":  window,
			"percent": strconv.Itoa(ld.TriggerPercent),
			"time":    lockdownTime(lockedAt, loc),
		})
	case models.LockdownTriggerAIBurst:
		return lockdownText(tr, "lockdown_alert_trigger_ai_burst", i18n.TranslationParams{
			"count":  count,
			"window": window,
			"time":   lockdownTime(lockedAt, loc),
		})
	}
	return lockdownSplice(
		lockdownText(tr, "lockdown_alert_trigger_manual", i18n.TranslationParams{
			"name": lockdownNameToken,
			"time": lockdownTime(lockedAt, loc),
		}),
		lockdownNameToken, lockdownMention(ld.StartedBy, ld.StartedByName),
	)
}

// lockdownAlertHead is the start of an alert: which group, how and when the lockdown was
// triggered and the reason.
func lockdownAlertHead(tr *i18n.Translator, ld *models.ChatLockdown, loc *time.Location) []string {
	lockedAt := ld.CreatedAt
	if ld.LockedAt != nil {
		lockedAt = *ld.LockedAt
	}
	title := lockdownSplice(
		lockdownText(tr, "lockdown_alert_title", i18n.TranslationParams{"group": lockdownGroupPlaceholder}),
		lockdownGroupPlaceholder, lockdownGroupLabel(ld),
	)
	return []string{title, lockdownAlertTriggerLine(tr, ld, lockedAt, loc), lockdownReasonLine(tr, ld.Reason)}
}

// lockdownRenderAlert is the text of a lockdown's first alert: which group, how the
// lockdown was triggered (by whom and when), the reason, the burst behind it (the
// counts and a sample of its accounts) and the invite link it used, all read fresh from
// the database; a failed read leaves that part out and the alert still posts. The group,
// the name, the reason and the link are user-controlled, so they go in after
// translation, in place of their tokens. It also returns the link the alert shows, to
// be stored on the copy, empty when none is shown.
func lockdownRenderAlert(tr *i18n.Translator, ld *models.ChatLockdown, loc *time.Location) (text, link string) {
	lines := lockdownAlertHead(tr, ld, loc)
	accounts, counts, err := lockdown.BurstSampleFresh(ld.ID, lockdownAlertSampleMax)
	if err != nil {
		log.Warnf("[Lockdown] the burst of lockdown %d could not be read for its alert: %v", ld.ID, err)
	} else {
		lines = append(lines, lockdownRenderSample(tr, accounts, counts, ld.TriggerKind))
	}
	links, err := lockdown.TopInviteLinksFresh(ld.ID)
	if err != nil {
		log.Warnf("[Lockdown] the invite links of lockdown %d could not be read for its alert: %v", ld.ID, err)
	} else {
		var linkLine string
		linkLine, link = lockdownRenderLinkLine(tr, links)
		lines = append(lines, linkLine)
	}
	return lockdownJoinLines(lines), link
}

// lockdownReminderHead is the start of a reminder: which group is still locked and since when,
// why, and how many joiners the lockdown removed so far.
func lockdownReminderHead(tr *i18n.Translator, ld *models.ChatLockdown, loc *time.Location) []string {
	lockedAt := ld.CreatedAt
	if ld.LockedAt != nil {
		lockedAt = *ld.LockedAt
	}
	title := lockdownSplice(
		lockdownText(tr, "lockdown_reminder_title", i18n.TranslationParams{
			"group": lockdownGroupPlaceholder,
			"since": lockdownTime(lockedAt, loc),
		}),
		lockdownGroupPlaceholder, lockdownGroupLabel(ld),
	)
	// An automatic lockdown has no reason: the trigger sentence, rendered from the row's
	// trigger columns, takes its place.
	reasonOrTrigger := lockdownReasonLine(tr, ld.Reason)
	if lockdownStartedAutomatically(ld) {
		reasonOrTrigger = lockdownTriggerSentence(tr, ld.TriggerKind, ld.TriggerCount, ld.TriggerWindow, ld.TriggerPercent)
	}
	lines := []string{title, reasonOrTrigger}
	tally, err := lockdown.TallyJoiners(ld.ID)
	if err != nil {
		log.Warnf("[Lockdown] the joiners of lockdown %d could not be counted for its reminder: %v", ld.ID, err)
	} else {
		lines = append(lines, lockdownText(tr, "lockdown_reminder_counts", i18n.TranslationParams{
			"removed": strconv.FormatInt(lockdownRemovedSoFar(ld.ID, tally), 10),
			"pending": strconv.FormatInt(tally[models.JoinerStatePending]+tally[models.JoinerStateActing], 10),
		}))
	}
	return lines
}

// lockdownRenderReminder is the text of a lockdown's hourly reminder: which group is still
// locked and since when, the reason (for an automatic lockdown the trigger sentence with
// its numbers instead), how many joiners the lockdown removed so far (its own
// bans plus the response bans, the number /lockdownstatus gives) and how many are still
// pending, and the invite link line of the alert. It carries no burst sample. It also
// returns the invite link the text shows, to be stored on the copy, empty when none is
// shown. The group, the reason and the link are user-controlled, so they go in after
// translation, in place of their tokens. A failed read leaves that line out and the
// reminder still posts. The footers for what happened since (a revoked link) are not part
// of it: the post adds them to what it sends, as a refresh does.
func lockdownRenderReminder(tr *i18n.Translator, ld *models.ChatLockdown, loc *time.Location) (text, link string) {
	lines := lockdownReminderHead(tr, ld, loc)
	links, err := lockdown.TopInviteLinksFresh(ld.ID)
	if err != nil {
		log.Warnf("[Lockdown] the invite links of lockdown %d could not be read for its reminder: %v", ld.ID, err)
	} else {
		var linkLine string
		linkLine, link = lockdownRenderLinkLine(tr, links)
		lines = append(lines, linkLine)
	}
	return lockdownJoinLines(lines), link
}

// lockdownRenderGroupCopy is the text of an alert or a reminder posted in the locked group
// itself. Everybody there reads it, so it names no account and shows no invite link: what a
// trigger saw, how many accounts are behind it, who can use the buttons, and invisible mentions
// of the admins who take reports.
func lockdownRenderGroupCopy(b *gotgbot.Bot, tr *i18n.Translator, ld *models.ChatLockdown, loc *time.Location, reminder bool) string {
	var lines []string
	if reminder {
		lines = lockdownReminderHead(tr, ld, loc)
	} else {
		lines = lockdownAlertHead(tr, ld, loc)
		if _, counts, err := lockdown.BurstSampleFresh(ld.ID, 1); err != nil {
			log.Warnf("[Lockdown] the burst of lockdown %d could not be read for its alert: %v", ld.ID, err)
		} else {
			lines = append(lines, lockdownCountsLine(tr, counts, ld.TriggerKind))
		}
	}
	lines = append(lines, lockdownText(tr, "lockdown_alert_group_hint"))
	return lockdownJoinLines(lines) + reportMentions(reportAdminIDs(b, ld.ChatID))
}

// lockdownPostAlerts posts the pending copies of active lockdowns, oldest first. Each
// copy is claimed first, so one replica sends it exactly once; the message ID and the
// exact text sent are recorded so later edits start from what was posted. A rate limit
// or a shutdown puts the copy back without costing an attempt; any other failure
// costs one, and the last of lockdownMaxAttempts ends the copy as failed. It reports
// whether any copy was posted or ended.
func lockdownPostAlerts(ctx context.Context, b *gotgbot.Bot) bool {
	slots, err := lockdown.ListPendingAlertSlotsFresh(lockdownAlertBatch)
	if err != nil {
		log.Errorf("[Lockdown] pending alert copies could not be listed: %v", err)
		return false
	}
	progress := false
	for i := range slots {
		if ctx.Err() != nil {
			return progress
		}
		if lockdownPostAlertSlot(ctx, b, &slots[i]) {
			progress = true
		}
	}
	return progress
}

// lockdownShownRow is ld as the copy of slot words it. The log channel's copy names no anonymous
// admin, and nobody whose standing cannot be had: they read as an admin, with no mention and no ID.
// The Staff Group's and the group's own copies get ld itself. The stored row is never changed.
func lockdownShownRow(b *gotgbot.Bot, tr *i18n.Translator, slot *models.ChatLockdownAlert, ld *models.ChatLockdown) *models.ChatLockdown {
	if slot.Dest != models.AlertDestLog {
		return ld
	}
	admin := logWord(tr, "eventmsg_admin_anon", nil)
	hidden := func(id int64) bool {
		return logShownActor(b, ld.ChatID, logActorOf(nil, &gotgbot.User{Id: id})).Anonymous
	}
	shown := *ld
	// An automatic lockdown's starter is the bot, and its copies name no starter.
	if !lockdownStartedAutomatically(ld) && ld.StartedBy != 0 && hidden(ld.StartedBy) {
		shown.StartedBy, shown.StartedByName = 0, admin
	}
	if ld.LinkRevokedBy != nil && hidden(*ld.LinkRevokedBy) {
		shown.LinkRevokedBy, shown.LinkRevokedByName = nil, admin
	}
	if ld.LiftedBy != nil && hidden(*ld.LiftedBy) {
		shown.LiftedBy, shown.LiftedByName = nil, admin
	}
	return &shown
}

// lockdownRenderCopy is the text of a copy for its destination and the invite link it shows,
// which is empty for the locked group's own copy.
func lockdownRenderCopy(b *gotgbot.Bot, tr *i18n.Translator, slot *models.ChatLockdownAlert, ld *models.ChatLockdown) (text, link string) {
	loc, reminder := lockdownSlotClock(slot), slot.Kind == models.AlertKindReminder
	switch {
	case slot.Dest == models.AlertDestGroup:
		return lockdownRenderGroupCopy(b, tr, ld, loc, reminder), ""
	case reminder:
		return lockdownRenderReminder(tr, ld, loc)
	default:
		return lockdownRenderAlert(tr, ld, loc)
	}
}

// lockdownCopyMisplaced says, right before the send, why a copy must not go to the destination
// chosen when it was planned; empty means it may. A group unlinked since, or linked to another
// Staff Group, must not have its alert land in a former one, and a group that has a Staff Group
// or a log channel by now is not told in front of everybody.
func lockdownCopyMisplaced(slot *models.ChatLockdownAlert, ld *models.ChatLockdown) (string, error) {
	switch slot.Dest {
	case models.AlertDestStaff:
		link, err := staff.GetLinkOfGroupFresh(ld.ChatID)
		if err != nil {
			return "", err
		}
		if link == nil || link.StaffChatID != slot.DestChatID {
			return lockdownDetailNoLongerLinked, nil
		}
	case models.AlertDestGroup:
		slots, err := lockdownAlertDestinations(ld)
		if err != nil {
			return "", err
		}
		if len(slots) == 0 || slots[0].Dest != models.AlertDestGroup {
			return lockdownDetailElsewhere, nil
		}
	}
	return "", nil
}

// lockdownLogHead is what a log channel copy starts with: the tag, the group and the date.
func lockdownLogHead(tr *i18n.Translator, slot *models.ChatLockdownAlert, ld *models.ChatLockdown) string {
	post := logPost{Icon: "🔒", Tag: "log_t_lockdown"}
	if slot.Kind == models.AlertKindReminder {
		post = logPost{Icon: "🔔", Tag: "log_t_lockdown_reminder"}
	}
	return post.html(logView{Tr: tr, Loc: lockdownSlotClock(slot)}, lockdownLogChat(ld), logNow())
}

// lockdownPostAlertSlot claims and posts one copy. It reports whether the copy was
// posted or ended as failed.
func lockdownPostAlertSlot(ctx context.Context, b *gotgbot.Bot, slot *models.ChatLockdownAlert) bool {
	claimed, err := lockdown.ClaimAlertSlot(slot.ID)
	if err != nil || !claimed {
		return false
	}
	release := func(detail string, countAttempt bool) {
		if _, err := lockdown.ReleaseAlertSlot(slot.ID, detail, countAttempt); err != nil {
			log.Errorf("[Lockdown] alert copy %d could not be given back: %v", slot.ID, err)
		}
	}

	ld, err := lockdown.GetFresh(slot.LockdownID)
	if err != nil {
		release("", false)
		return false
	}
	if ld == nil || ld.State != models.LockdownStateActive {
		release("", false)
		return false
	}

	tr := lockdownSlotTranslator(slot)
	reminder := slot.Kind == models.AlertKindReminder
	// A reminder that is behind the current one (its send failed or waited out an
	// outage) is never posted late: only the current reminder is ever sent.
	if reminder && lockdownReminderSuperseded(ctx, ld, slot) {
		if _, err := lockdown.FailAlertSlot(slot.ID, lockdownDetailSuperseded); err != nil {
			log.Errorf("[Lockdown] reminder copy %d could not be ended: %v", slot.ID, err)
			return false
		}
		return true
	}
	shown := lockdownShownRow(b, tr, slot, ld)
	text, link := lockdownRenderCopy(b, tr, slot, shown)
	if slot.Dest == models.AlertDestLog {
		// The log channel's owner chose which categories it receives, and may have
		// changed that since the alert was decided: nothing is sent to a channel that
		// would not get it now. The head is the one every log post starts with. The
		// lookup cannot tell a turned-off category from a failed read, so the copy is
		// tried again on the usual attempt budget before it is ended.
		channelID, ok := logChannelOf(ctx, ld.ChatID, logchannels.CategoryAdmin)
		if !ok || channelID != slot.DestChatID {
			const detail = "log channel no longer receives admin posts"
			if slot.Attempts+1 >= lockdownMaxAttempts {
				if _, err := lockdown.FailAlertSlot(slot.ID, detail); err != nil {
					log.Errorf("[Lockdown] alert copy %d could not be ended: %v", slot.ID, err)
					return false
				}
				return true
			}
			release(detail, true)
			return false
		}
		text = lockdownLogHead(tr, slot, ld) + "\n\n" + text
	}
	misplaced, err := lockdownCopyMisplaced(slot, ld)
	if err != nil {
		// Nothing is known about the destination, so nothing is sent; the copy waits.
		log.Warnf("[Lockdown] the destinations of chat %d could not be read for alert copy %d: %v", ld.ChatID, slot.ID, err)
		release("", false)
		return false
	}
	if misplaced != "" {
		if _, err := lockdown.FailAlertSlot(slot.ID, misplaced); err != nil {
			log.Errorf("[Lockdown] alert copy %d could not be ended: %v", slot.ID, err)
			return false
		}
		return true
	}
	opts := &gotgbot.SendMessageOpts{
		ParseMode:          formatting.HTML,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	}
	// The copy is stored with the link its text shows, and its Revoke button revokes
	// exactly that link; the keyboard is built from the same value.
	slot.Link = link
	if keyboard := lockdownAlertKeyboard(b, tr, slot, ld); keyboard != nil {
		opts.ReplyMarkup = *keyboard
	}
	// A copy posted after a revoke (an alert as well as a reminder) shows the revoked
	// footer at once, because the revoke marked only the copies that were posted by then.
	// The stored body stays without it, because a later refresh appends the footers to the
	// stored body.
	sendText := lockdownCopyText(tr, &models.ChatLockdownAlert{Body: text}, shown, false)
	var sent *gotgbot.Message
	sendErr := lockdownPaced(ctx, slot.DestChatID, func(callCtx context.Context) error {
		call, cancel := context.WithTimeout(callCtx, lockdownCallTimeout)
		defer cancel()
		var callErr error
		sent, callErr = b.SendMessageWithContext(call, slot.DestChatID, sendText, opts)
		return callErr
	})
	switch lockdownClassify(ctx, sendErr) {
	case lockdownCallDone:
		if _, err := lockdown.RecordAlertPosted(slot.ID, sent.MessageId, text, link); err != nil {
			log.Errorf("[Lockdown] alert copy %d was sent but not recorded: %v", slot.ID, err)
			return false
		}
		if reminder {
			// Only the newest reminder and the original alert keep their buttons.
			if err := lockdown.SupersedeReminders(slot.LockdownID, slot.Dest, slot.Seq); err != nil {
				log.Warnf("[Lockdown] the older reminders of lockdown %d keep their buttons: %v", slot.LockdownID, err)
			}
		}
		return true
	case lockdownCallRetryFree:
		release("", false)
		return false
	}

	log.Warnf("[Lockdown] alert copy %d to chat %d failed: %v", slot.ID, slot.DestChatID, sendErr)
	detail := telegramErrorDetail(sendErr)
	if slot.Attempts+1 >= lockdownMaxAttempts {
		if _, err := lockdown.FailAlertSlot(slot.ID, detail); err != nil {
			log.Errorf("[Lockdown] alert copy %d could not be ended: %v", slot.ID, err)
			return false
		}
		return true
	}
	release(detail, true)
	return false
}

// lockdownLiftedFooter is the line added under an alert's stored text once its lockdown
// is lifting or lifted: who lifted it and when, read from the lockdown row. The name is
// user-controlled, so it goes in after translation, escaped.
func lockdownLiftedFooter(tr *i18n.Translator, ld *models.ChatLockdown, loc *time.Location) string {
	when := ld.UpdatedAt
	if ld.LiftStartedAt != nil {
		when = *ld.LiftStartedAt
	}
	lifter := html.EscapeString(ld.LiftedByName)
	if ld.LiftedBy != nil {
		lifter = lockdownMention(*ld.LiftedBy, ld.LiftedByName)
	}
	text := lockdownText(tr, "lockdown_alert_lifted_footer", i18n.TranslationParams{
		"name": lockdownNameToken,
		"time": lockdownTime(when, loc),
	})
	return lockdownSplice(text, lockdownNameToken, lifter)
}

// lockdownAlertFooters are the lines added under an alert's stored text for what
// happened to its lockdown while it was active: today, that an admin revoked the raid's
// invite link, with who and when. The name is user-controlled, so it goes in after
// translation, escaped. The lifted footer is separate (lockdownLiftedFooter) and always
// comes last.
func lockdownAlertFooters(tr *i18n.Translator, ld *models.ChatLockdown, loc *time.Location) []string {
	var footers []string
	if ld.LinkRevokedAt != nil {
		reviser := html.EscapeString(ld.LinkRevokedByName)
		if ld.LinkRevokedBy != nil {
			reviser = lockdownMention(*ld.LinkRevokedBy, ld.LinkRevokedByName)
		}
		text := lockdownText(tr, "lockdown_alert_link_revoked", i18n.TranslationParams{
			"name": lockdownNameToken,
			"time": lockdownTime(*ld.LinkRevokedAt, loc),
		})
		footers = append(footers, lockdownSplice(text, lockdownNameToken, reviser))
	}
	return footers
}

// lockdownCopyText is the text of a posted copy as it is edited later: the exact text
// that was posted, then the footers for what happened since and, once its lockdown is
// lifting or lifted, the lifted footer.
func lockdownCopyText(tr *i18n.Translator, slot *models.ChatLockdownAlert, ld *models.ChatLockdown, lifted bool) string {
	loc := lockdownSlotClock(slot)
	parts := append([]string{slot.Body}, lockdownAlertFooters(tr, ld, loc)...)
	if lifted {
		parts = append(parts, lockdownLiftedFooter(tr, ld, loc))
	}
	return strings.Join(parts, "\n\n")
}

// lockdownSyncAlertCopies refreshes the posted copies of active lockdowns that were
// marked edit_pending (today by a recorded link revoke): each is edited to its stored
// text plus the footers, with the keyboard it would be posted with now, through the
// lockdown pacer. A copy is claimed first, so one replica edits it once. An edit that
// worked and a message that already shows that text clear the mark; a message that is
// gone closes the copy; a rate limit or a shutdown gives the claim back without costing
// an attempt and ends the step; any other failure costs an attempt and the third one
// gives the refresh up (logged at warn), so a copy never loops. It takes at most
// lockdownAlertBatch copies per cycle and reports whether any copy was refreshed or
// ended.
func lockdownSyncAlertCopies(ctx context.Context, b *gotgbot.Bot) bool {
	slots, err := lockdown.ListAlertSlotsToSyncFresh(lockdownAlertBatch)
	if err != nil {
		log.Errorf("[Lockdown] alert copies to refresh could not be listed: %v", err)
		return false
	}
	progress := false
	for i := range slots {
		if ctx.Err() != nil {
			return progress
		}
		claimed, err := lockdown.ClaimAlertSync(slots[i].ID)
		if err != nil || !claimed {
			continue
		}
		// The copy is read again once it is claimed: a reminder that took its buttons off
		// after the list was read must be edited without them.
		slot, err := lockdown.GetAlertSlotFresh(slots[i].ID)
		if err != nil || slot == nil {
			releaseAlertClose(slots[i].ID, false)
			continue
		}
		done, stop := lockdownSyncClaimed(ctx, b, slot)
		if done {
			progress = true
		}
		if stop {
			// The same pacer limits every copy, so the rest would only be refused too.
			break
		}
	}
	return progress
}

// lockdownSyncClaimed edits one claimed copy and records the result. done reports
// whether the copy was refreshed or ended; stop that the step should end for this cycle.
func lockdownSyncClaimed(ctx context.Context, b *gotgbot.Bot, slot *models.ChatLockdownAlert) (done, stop bool) {
	ld, err := lockdown.GetFresh(slot.LockdownID)
	if err != nil || ld == nil || ld.State != models.LockdownStateActive {
		// A lockdown that left the active state is closed, not refreshed; the claim goes
		// back and the close step takes the copy.
		releaseAlertClose(slot.ID, false)
		return false, false
	}
	// The mark is cleared only if the copy's buttons are still as this edit left them.
	recordSynced := func() bool {
		if _, err := lockdown.RecordAlertSynced(slot.ID, slot.ButtonsLive); err != nil {
			log.Errorf("[Lockdown] alert copy %d was refreshed but not recorded: %v", slot.ID, err)
			return false
		}
		return true
	}

	tr := lockdownSlotTranslator(slot)
	opts := &gotgbot.EditMessageTextOpts{
		Text:               lockdownCopyText(tr, slot, lockdownShownRow(b, tr, slot, ld), false),
		ChatId:             slot.DestChatID,
		MessageId:          slot.MessageID,
		ParseMode:          formatting.HTML,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	}
	if slot.ButtonsLive {
		if keyboard := lockdownAlertKeyboard(b, tr, slot, ld); keyboard != nil {
			opts.ReplyMarkup = *keyboard
		}
	}
	editErr := lockdownPaced(ctx, slot.DestChatID, func(callCtx context.Context) error {
		call, cancel := context.WithTimeout(callCtx, lockdownCallTimeout)
		defer cancel()
		_, _, err := b.EditMessageTextWithContext(call, opts)
		return err
	})

	switch {
	case lockdownClassify(ctx, editErr) == lockdownCallDone, isMessageNotModified(editErr):
		return recordSynced(), false
	case lockdownClassify(ctx, editErr) == lockdownCallRetryFree:
		releaseAlertClose(slot.ID, false)
		return false, !errors.Is(editErr, ratelimit.ErrChatRateLimited)
	case lockdownEditGone(editErr):
		if _, err := lockdown.RecordAlertClosed(slot.ID, "gone"); err != nil {
			log.Errorf("[Lockdown] alert copy %d is gone but not recorded closed: %v", slot.ID, err)
			return false, false
		}
		return true, false
	}

	log.Warnf("[Lockdown] refreshing alert copy %d in chat %d failed: %v", slot.ID, slot.DestChatID, editErr)
	if slot.Attempts+1 >= lockdownMaxAttempts {
		log.Warnf("[Lockdown] alert copy %d keeps its old text: the refresh failed %d times", slot.ID, lockdownMaxAttempts)
		return recordSynced(), false
	}
	releaseAlertClose(slot.ID, true)
	return false, false
}

// lockdownEditGone reports whether err says the message to edit no longer exists or can
// no longer be edited: Telegram's "message to edit not found", "message can't be
// edited" and MESSAGE_ID_INVALID. Such a copy cannot be changed, so it counts as closed.
// The text is matched case-insensitively.
func lockdownEditGone(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	for _, gone := range []string{"message to edit not found", "message can't be edited", "message_id_invalid"} {
		if strings.Contains(text, gone) {
			return true
		}
	}
	return false
}

// lockdownCloseAlerts closes the posted copies of lockdowns that are no longer active:
// each is edited to its stored text plus the lifted footer, with no buttons. It runs
// whatever lifted the lockdown (/unlockdown or the alert's button), covers a restart,
// takes newest copies first and at most lockdownAlertBatch per cycle, so the 5 s wait
// of StopLockdownWorker holds. It reports whether any copy was closed.
func lockdownCloseAlerts(ctx context.Context, b *gotgbot.Bot) bool {
	slots, err := lockdown.ListAlertSlotsToCloseFresh(lockdownAlertBatch)
	if err != nil {
		log.Errorf("[Lockdown] alert copies to close could not be listed: %v", err)
		return false
	}
	progress := false
	for i := range slots {
		if ctx.Err() != nil {
			return progress
		}
		claimed, err := lockdown.ClaimAlertClose(slots[i].ID)
		if err != nil || !claimed {
			continue
		}
		// The copy is read again once it is claimed: the claim resets the attempts that
		// failed refreshes left, and the close must count from what the row holds now.
		slot, err := lockdown.GetAlertSlotFresh(slots[i].ID)
		if err != nil || slot == nil {
			releaseAlertClose(slots[i].ID, false)
			continue
		}
		ld, err := lockdown.GetFresh(slot.LockdownID)
		if err != nil || ld == nil || ld.State == models.LockdownStateActive {
			releaseAlertClose(slot.ID, false)
			continue
		}
		closed, stop := lockdownCloseClaimed(ctx, b, slot, ld)
		if closed {
			progress = true
		}
		if stop {
			// The same pacer limits every copy, so the rest would only be refused too.
			break
		}
	}
	return progress
}

// lockdownCloseSlotNow closes one copy at once, for a press on a button of a lockdown
// that is lifting or lifted: the same claim, edit and record as the worker's step. It
// returns false when the claim was lost, because the worker (or another press) owns the
// copy and will close it.
func lockdownCloseSlotNow(ctx context.Context, b *gotgbot.Bot, slot *models.ChatLockdownAlert, ld *models.ChatLockdown) bool {
	claimed, err := lockdown.ClaimAlertClose(slot.ID)
	if err != nil || !claimed {
		return false
	}
	// Read again after the claim, which resets the attempts failed refreshes left.
	fresh, err := lockdown.GetAlertSlotFresh(slot.ID)
	if err != nil || fresh == nil {
		releaseAlertClose(slot.ID, false)
		return true
	}
	lockdownCloseClaimed(ctx, b, fresh, ld)
	return true
}

// releaseAlertClose gives a claimed copy back, logging a failure.
func releaseAlertClose(id uint, countAttempt bool) {
	if _, err := lockdown.ReleaseAlertClose(id, countAttempt); err != nil {
		log.Errorf("[Lockdown] alert copy %d could not be given back after closing: %v", id, err)
	}
}

// lockdownCloseClaimed edits a claimed copy to its stored text plus the lifted footer,
// without buttons, through the lockdown pacer, and records the result. An edit that
// worked, a message that already shows that text and a message that is gone all close
// the copy. A rate limit or a shutdown gives the claim back without costing an attempt
// and reports stop; any other failure costs an attempt and the third one closes the
// copy with Telegram's reason. closed reports whether the copy was closed.
func lockdownCloseClaimed(ctx context.Context, b *gotgbot.Bot, slot *models.ChatLockdownAlert, ld *models.ChatLockdown) (closed, stop bool) {
	record := func(detail string) bool {
		if _, err := lockdown.RecordAlertClosed(slot.ID, detail); err != nil {
			log.Errorf("[Lockdown] alert copy %d was edited but not recorded closed: %v", slot.ID, err)
			return false
		}
		return true
	}

	tr := lockdownSlotTranslator(slot)
	text := lockdownCopyText(tr, slot, lockdownShownRow(b, tr, slot, ld), true)
	err := lockdownPaced(ctx, slot.DestChatID, func(callCtx context.Context) error {
		call, cancel := context.WithTimeout(callCtx, lockdownCallTimeout)
		defer cancel()
		_, _, editErr := b.EditMessageTextWithContext(call, &gotgbot.EditMessageTextOpts{
			Text:               text,
			ChatId:             slot.DestChatID,
			MessageId:          slot.MessageID,
			ParseMode:          formatting.HTML,
			LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		})
		return editErr
	})

	switch {
	case lockdownClassify(ctx, err) == lockdownCallDone, isMessageNotModified(err):
		return record(""), false
	case lockdownClassify(ctx, err) == lockdownCallRetryFree:
		releaseAlertClose(slot.ID, false)
		return false, !errors.Is(err, ratelimit.ErrChatRateLimited)
	case lockdownEditGone(err):
		return record("gone"), false
	}

	log.Warnf("[Lockdown] closing alert copy %d in chat %d failed: %v", slot.ID, slot.DestChatID, err)
	if slot.Attempts+1 >= lockdownMaxAttempts {
		return record(telegramErrorDetail(err)), false
	}
	releaseAlertClose(slot.ID, true)
	return false, false
}
