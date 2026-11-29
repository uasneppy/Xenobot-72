package modules

import (
	"context"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/memberreq"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
)

// The orphan mute recovery (MRD-01). A requirement mute is confirmed punished before its notice
// goes out; when a shutdown cuts the notice off, memberReqAnnounce lifts nothing (a lift would race
// the drain and the database close), so the hold stays punished with notice_msg_id 0 and the
// member carries the marker with no "I fixed it" button. Being muted, the member cannot send the
// message that would start a new episode, so nothing else ever looks at that hold again.
//
// One recovery pass per process finishes such holds: it lists punished mute holds with no notice
// that are older than memberReqOrphanAge, claims each one with a conditional update (one winner
// across replicas) and runs the undelivered-notice path on it (memberReqUndeliveredMute: a live
// check of the marker, the lift with the shared unmute permissions, the hold back to pending), so
// the member's first message after memberreq.StaleClaim starts a fresh episode with a notice.
//
// The pass is one enforcement job: counted in memberReqJobs, refused while memberReqDraining is
// set and derived from memberReqContext(), so StopMemberReqJobs ends it and no shutdown drain or
// handler registration is added. It runs memberReqOrphanPassDelay after the start, from a timer
// that holds no goroutine while it waits, because the holds a shutdown left are usually younger
// than memberReqOrphanAge when the replacement process starts.

// memberReqOrphanAge is how long ago a punished mute hold with no notice must have been confirmed
// before the recovery takes it. It is longer than any live job can still be posting the notice
// (memberReqJobTimeout, then memberReqUndeliveredTimeout for an undelivered lift, then the record
// write), so a pass never lifts a mute whose notice another replica is still sending.
var memberReqOrphanAge = 5 * time.Minute

// memberReqOrphanPassDelay is how long after the start the recovery pass runs.
var memberReqOrphanPassDelay = memberReqOrphanAge + time.Minute

// memberReqOrphanBatch is how many holds one listing of the pass reads.
var memberReqOrphanBatch = 50

// memberReqOrphanMaxBatches bounds the listings of one pass, so a pass always ends.
const memberReqOrphanMaxBatches = 20

// StartMemberReqRecovery schedules the one recovery pass of this process,
// memberReqOrphanPassDelay from now. It is called from postInit, once the database and the bot
// exist.
func StartMemberReqRecovery(b *gotgbot.Bot) {
	time.AfterFunc(memberReqOrphanPassDelay, func() { memberReqRecoverAsync(b) })
}

// memberReqRecoverAsync starts the recovery pass as an enforcement job and reports whether it
// started: a full runner or a process that is draining starts none (the next start's pass
// takes the holds).
func memberReqRecoverAsync(b *gotgbot.Bot) bool {
	if !memberReqJobs.startBelow(memberReqMaxInFlight) {
		log.Debug("[MemberReq] the runner is full, so the orphan mute recovery pass was not started")
		return false
	}
	if memberReqDraining.Load() {
		memberReqJobs.finish()
		return false
	}
	go func() {
		defer memberReqJobs.finish()
		defer error_handling.RecoverFromPanic("memberReqRecoverOrphans", "MemberRequirements")
		ctx, cancel := context.WithTimeout(memberReqContext(), memberReqJobTimeout)
		defer cancel()
		if n := memberReqRecoverOrphans(ctx, b); n > 0 {
			log.Infof("[MemberReq] the orphan mute recovery pass took %d holds", n)
		}
	}()
	return true
}

// memberReqRecoverOrphans runs one recovery pass and returns how many holds it claimed. It stops
// at once when ctx ends (before a claim, never between a claim and its lift) or a database call
// fails. Every Telegram call goes through memberReqPaced inside memberReqUndeliveredMute.
func memberReqRecoverOrphans(ctx context.Context, b *gotgbot.Bot) int {
	claimed := 0
	for range memberReqOrphanMaxBatches {
		if ctx.Err() != nil {
			return claimed
		}
		before := time.Now().Add(-memberReqOrphanAge)
		rows, err := memberreq.ListOrphanMuteHolds(ctx, before, memberReqOrphanBatch)
		if err != nil {
			log.Warnf("[MemberReq] listing orphan mute holds failed: %s", memberReqErrText(err))
			return claimed
		}
		if len(rows) == 0 {
			return claimed
		}
		for i := range rows {
			if ctx.Err() != nil {
				return claimed
			}
			hold := &rows[i]
			won, err := memberreq.ClaimOrphanMuteHold(ctx, hold.ID, before)
			if err != nil {
				log.Warnf("[MemberReq] claiming the orphan mute hold of user %d in chat %d failed: %s", hold.UserID, hold.ChatID, memberReqErrText(err))
				return claimed
			}
			if !won {
				continue
			}
			claimed++
			c := memberReqCase{Chat: gotgbot.Chat{Id: hold.ChatID, Type: "supergroup"}, User: gotgbot.User{Id: hold.UserID}}
			memberReqUndeliveredMute(ctx, b, c, hold)
		}
	}
	return claimed
}
