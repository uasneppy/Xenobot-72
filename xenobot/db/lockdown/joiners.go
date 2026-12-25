package lockdown

// Joiner rows follow the same rules as the lockdown rows in repository.go: they are
// read fresh from the database on every replica, never cached, and every state change
// is one conditional update, so a row is claimed and moved by exactly one caller no
// matter how many replicas run a worker.

import (
	"errors"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

// JoinRecord is what the join guard stores about one user who joined a locked group.
type JoinRecord struct {
	LockdownID     uint
	ChatID         int64
	UserID         int64
	FirstName      string
	Username       string
	IsBot          bool
	Path           string
	InviteLink     string
	ViaJoinRequest bool
	PerformerID    int64
	State          string
	BanUntil       int64
	JoinMsgID      int64
}

// RecordJoin stores a joiner row. The insert is refused by the unique
// (lockdown_id, user_id) index when the lockdown already has a row for the user, in
// which case nothing is written and the existing row is returned with recorded
// false: the first delivery of a join wins. recorded true means this call wrote the
// row, which is filled in with its ID.
func RecordJoin(rec JoinRecord) (*models.LockdownJoiner, bool, error) {
	stamp := now()
	row := &models.LockdownJoiner{
		LockdownID:     rec.LockdownID,
		ChatID:         rec.ChatID,
		UserID:         rec.UserID,
		FirstName:      rec.FirstName,
		Username:       rec.Username,
		IsBot:          rec.IsBot,
		JoinPath:       rec.Path,
		InviteLink:     rec.InviteLink,
		ViaJoinRequest: rec.ViaJoinRequest,
		PerformerID:    rec.PerformerID,
		State:          rec.State,
		BanUntil:       rec.BanUntil,
		JoinMsgID:      rec.JoinMsgID,
		CreatedAt:      stamp,
		UpdatedAt:      stamp,
	}
	if row.State == "" {
		row.State = models.JoinerStatePending
	}
	result := db.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(row)
	if result.Error != nil {
		log.Errorf("[Lockdown] RecordJoin: %v", result.Error)
		return nil, false, xenoerrors.Wrapf(result.Error, "record joiner %d of lockdown %d", rec.UserID, rec.LockdownID)
	}
	if result.RowsAffected == 1 {
		return row, true, nil
	}

	var existing models.LockdownJoiner
	err := db.DB.Where("lockdown_id = ? AND user_id = ?", rec.LockdownID, rec.UserID).First(&existing).Error
	if err != nil {
		log.Errorf("[Lockdown] RecordJoin read existing: %v", err)
		return nil, false, xenoerrors.Wrapf(err, "read joiner %d of lockdown %d", rec.UserID, rec.LockdownID)
	}
	return &existing, false, nil
}

// ClaimJoiner moves a joiner row from one state to another and stamps claimed_at, in
// one conditional update that matches only while the row is still in the from state.
// It reports whether this call won the claim.
func ClaimJoiner(id uint, from, to string) (bool, error) {
	stamp := now()
	result := db.DB.Model(&models.LockdownJoiner{}).
		Where("id = ? AND state = ?", id, from).
		Updates(map[string]any{"state": to, "claimed_at": stamp, "updated_at": stamp})
	if result.Error != nil {
		log.Errorf("[Lockdown] ClaimJoiner: %v", result.Error)
		return false, xenoerrors.Wrapf(result.Error, "claim joiner row %d", id)
	}
	return result.RowsAffected == 1, nil
}

// MoveJoiner moves a joiner row from one state to another in one conditional update
// that matches only while the row is still in the from state, and releases its claim.
// detail replaces the stored detail. countAttempt adds one to the attempt counter. A
// move from acting to banned, which only a ban that took effect makes, starts the
// unban with the counter back at zero, so a ban that needed retries does not eat
// into the lift's tries. It reports whether this call moved the row.
func MoveJoiner(id uint, from, to, detail string, countAttempt bool) (bool, error) {
	updates := map[string]any{
		"state":      to,
		"detail":     detail,
		"claimed_at": nil,
		"updated_at": now(),
	}
	switch {
	case from == models.JoinerStateActing && to == models.JoinerStateBanned:
		updates["attempts"] = 0
	case countAttempt:
		updates["attempts"] = gorm.Expr("attempts + 1")
	}
	result := db.DB.Model(&models.LockdownJoiner{}).
		Where("id = ? AND state = ?", id, from).
		Updates(updates)
	if result.Error != nil {
		log.Errorf("[Lockdown] MoveJoiner: %v", result.Error)
		return false, xenoerrors.Wrapf(result.Error, "move joiner row %d from %s to %s", id, from, to)
	}
	return result.RowsAffected == 1, nil
}

// exceptChats leaves the joiner rows of the given chats out of a query.
func exceptChats(chatIDs []int64) func(*gorm.DB) *gorm.DB {
	return func(tx *gorm.DB) *gorm.DB {
		if len(chatIDs) == 0 {
			return tx
		}
		return tx.Where("chat_lockdown_joiners.chat_id NOT IN ?", chatIDs)
	}
}

// ListPendingFresh reads up to limit pending joiner rows, oldest ID first, of
// lockdowns that are active and whose lock Telegram confirmed, except those of the chats
// in except.
func ListPendingFresh(limit int, except ...int64) ([]models.LockdownJoiner, error) {
	var rows []models.LockdownJoiner
	err := db.DB.
		Joins("JOIN chat_lockdowns ON chat_lockdowns.id = chat_lockdown_joiners.lockdown_id").
		Where("chat_lockdown_joiners.state = ? AND chat_lockdowns.state = ? AND chat_lockdowns.locked_at IS NOT NULL",
			models.JoinerStatePending, models.LockdownStateActive).
		Scopes(exceptChats(except)).
		Order("chat_lockdown_joiners.id").
		Limit(limit).
		Find(&rows).Error
	if err != nil {
		log.Errorf("[Lockdown] ListPendingFresh: %v", err)
		return nil, xenoerrors.Wrap(err, "list pending joiners")
	}
	return rows, nil
}

// DeletePendingJoin deletes a joiner row that is still pending, and reports whether
// it did. A row in any other state is never touched.
func DeletePendingJoin(id uint) (bool, error) {
	result := db.DB.
		Where("id = ? AND state = ?", id, models.JoinerStatePending).
		Delete(&models.LockdownJoiner{})
	if result.Error != nil {
		log.Errorf("[Lockdown] DeletePendingJoin: %v", result.Error)
		return false, xenoerrors.Wrapf(result.Error, "delete pending joiner row %d", id)
	}
	return result.RowsAffected == 1, nil
}

// RouteUncertainBans moves the joiner rows of a lockdown whose ban may have taken
// effect although its answer was a failure (a 5xx, a timeout) to banned, so the lift's
// live-checked unban looks at them: a ban_failed row, and a pending row with an attempt
// counted. A join request is never one: its pending row is a decline to retry. Each row
// moved carries models.JoinerDetailLiftCheck and starts the unban with its attempt
// counter at zero. It returns how many rows it moved, and runs before CancelPending.
func RouteUncertainBans(lockdownID uint) (int64, error) {
	result := db.DB.Model(&models.LockdownJoiner{}).
		Where("lockdown_id = ? AND join_path <> ? AND (state = ? OR (state = ? AND attempts > 0))",
			lockdownID, models.JoinPathRequest, models.JoinerStateBanFailed, models.JoinerStatePending).
		Updates(map[string]any{
			"state":      models.JoinerStateBanned,
			"detail":     models.JoinerDetailLiftCheck,
			"attempts":   0,
			"claimed_at": nil,
			"updated_at": now(),
		})
	if result.Error != nil {
		log.Errorf("[Lockdown] RouteUncertainBans: %v", result.Error)
		return 0, xenoerrors.Wrapf(result.Error, "route uncertain bans of lockdown %d", lockdownID)
	}
	return result.RowsAffected, nil
}

// CancelPending moves every pending joiner row of a lockdown to cancelled and
// returns how many it moved. It is what a lift does with joiners that were recorded
// but not yet banned: they are never banned.
func CancelPending(lockdownID uint) (int64, error) {
	result := db.DB.Model(&models.LockdownJoiner{}).
		Where("lockdown_id = ? AND state = ?", lockdownID, models.JoinerStatePending).
		Updates(map[string]any{"state": models.JoinerStateCancelled, "claimed_at": nil, "updated_at": now()})
	if result.Error != nil {
		log.Errorf("[Lockdown] CancelPending: %v", result.Error)
		return 0, xenoerrors.Wrapf(result.Error, "cancel pending joiners of lockdown %d", lockdownID)
	}
	return result.RowsAffected, nil
}

// CountJoinersWithDetail counts the joiner rows of one lockdown that are in state and
// carry exactly detail, straight from the database. The lift's tally uses it to tell
// the kept rows whose ban had run out from the other kept rows.
func CountJoinersWithDetail(lockdownID uint, state, detail string) (int64, error) {
	var count int64
	err := db.DB.Model(&models.LockdownJoiner{}).
		Where("lockdown_id = ? AND state = ? AND detail = ?", lockdownID, state, detail).
		Count(&count).Error
	if err != nil {
		log.Errorf("[Lockdown] CountJoinersWithDetail: %v", err)
		return 0, xenoerrors.Wrapf(err, "count joiners of lockdown %d in state %s", lockdownID, state)
	}
	return count, nil
}

// GetJoinerOfUserFresh reads the joiner row the lockdown recorded for one user, straight
// from the database. It returns (nil, nil) when the lockdown has none.
func GetJoinerOfUserFresh(lockdownID uint, userID int64) (*models.LockdownJoiner, error) {
	var row models.LockdownJoiner
	err := db.DB.Where("lockdown_id = ? AND user_id = ?", lockdownID, userID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		log.Errorf("[Lockdown] GetJoinerOfUserFresh: %v", err)
		return nil, xenoerrors.Wrapf(err, "read joiner %d of lockdown %d", userID, lockdownID)
	}
	return &row, nil
}

// ListJoinersInState reads up to limit joiner rows of one lockdown in one state,
// oldest ID first, which is the order they were recorded in.
func ListJoinersInState(lockdownID uint, state string, limit int) ([]models.LockdownJoiner, error) {
	var rows []models.LockdownJoiner
	err := db.DB.
		Where("lockdown_id = ? AND state = ?", lockdownID, state).
		Order("id").
		Limit(limit).
		Find(&rows).Error
	if err != nil {
		log.Errorf("[Lockdown] ListJoinersInState: %v", err)
		return nil, xenoerrors.Wrapf(err, "list %s joiners of lockdown %d", state, lockdownID)
	}
	return rows, nil
}

// joinerBanKeepMin is how far ahead the end date of a ban a row already stands for must
// lie for ReclaimJoin to keep it. Telegram reads a ban that ends less than 30 seconds
// ahead as permanent and the worker may place the ban some time after the reclaim, so
// an end date that is about to pass, or has passed, is replaced by the new one.
const joinerBanKeepMin = 24 * time.Hour

// ReclaimJoin takes a finished joiner row back for a new join of the same user: one
// conditional update that matches only while the row is in one of fromStates and its
// updated_at is older than notAfter. It rewrites the row from rec (state, path, end
// date, performer, link, request flag, join message, names) and clears the attempts,
// the detail and the claim, so the new join starts clean and a fresh dedupe window
// opens. It reports whether this call won, which is true for exactly one of two
// racing callers.
//
// One field is not always taken from rec. A row the worker sent a ban for (banned, or
// ban_failed, whose ban may have landed) that is reclaimed for a join to ban again keeps
// its own ban_until while that date is more than joinerBanKeepMin ahead: the end date
// is the only mark that tells the lockdown's own ban apart, so a ban still in place
// under the old date is recognised by the worker and removed by the lift whatever made
// the caller reclaim the row, and a new ban ends on the same date. The choice is part
// of the same update, made from the row as it is at that moment.
func ReclaimJoin(id uint, fromStates []string, notAfter time.Time, rec JoinRecord) (bool, error) {
	state := rec.State
	if state == "" {
		state = models.JoinerStatePending
	}
	stamp := now()
	var banUntil any = rec.BanUntil
	if rec.BanUntil != 0 {
		banUntil = gorm.Expr("CASE WHEN state IN (?, ?) AND ban_until > ? THEN ban_until ELSE ? END",
			models.JoinerStateBanned, models.JoinerStateBanFailed, stamp.Add(joinerBanKeepMin).Unix(), rec.BanUntil)
	}
	result := db.DB.Model(&models.LockdownJoiner{}).
		Where("id = ? AND state IN ? AND updated_at < ?", id, fromStates, notAfter.UTC()).
		Updates(map[string]any{
			"state":            state,
			"join_path":        rec.Path,
			"ban_until":        banUntil,
			"performer_id":     rec.PerformerID,
			"invite_link":      rec.InviteLink,
			"via_join_request": rec.ViaJoinRequest,
			"join_msg_id":      rec.JoinMsgID,
			"first_name":       rec.FirstName,
			"username":         rec.Username,
			"attempts":         0,
			"detail":           "",
			"claimed_at":       nil,
			"updated_at":       stamp,
		})
	if result.Error != nil {
		log.Errorf("[Lockdown] ReclaimJoin: %v", result.Error)
		return false, xenoerrors.Wrapf(result.Error, "reclaim joiner row %d", id)
	}
	return result.RowsAffected == 1, nil
}

// ConvertRequestJoin turns a join request row that is still open (pending, or acting
// while its decline is in flight) into the member or service join rec describes, in one
// conditional update, so a person who requested to join and then came in through an
// ordinary invite link is banned instead of having only their request declined (LKR-01).
// The state is left as it is: a pending row is banned by the worker's next pass, and an
// acting row is put back to pending by the decline that holds it (MoveRequestJoiner), as
// its join_path is no longer request. It reports whether this call converted the row.
func ConvertRequestJoin(id uint, rec JoinRecord) (bool, error) {
	result := db.DB.Model(&models.LockdownJoiner{}).
		Where("id = ? AND join_path = ? AND state IN ?", id, models.JoinPathRequest,
			[]string{models.JoinerStatePending, models.JoinerStateActing}).
		Updates(map[string]any{
			"join_path":        rec.Path,
			"ban_until":        rec.BanUntil,
			"performer_id":     rec.PerformerID,
			"invite_link":      rec.InviteLink,
			"via_join_request": rec.ViaJoinRequest,
			"join_msg_id":      rec.JoinMsgID,
			"first_name":       rec.FirstName,
			"username":         rec.Username,
			"attempts":         0,
			"detail":           "",
			"updated_at":       now(),
		})
	if result.Error != nil {
		log.Errorf("[Lockdown] ConvertRequestJoin: %v", result.Error)
		return false, xenoerrors.Wrapf(result.Error, "convert join request row %d", id)
	}
	return result.RowsAffected == 1, nil
}

// MoveRequestJoiner is MoveJoiner for a join request's decline: it moves the row only
// while it is still a join request. A row ConvertRequestJoin turned into a join while its
// decline was in flight is not moved and reports false, and the caller puts it back to
// pending so the worker bans it.
func MoveRequestJoiner(id uint, from, to, detail string, countAttempt bool) (bool, error) {
	updates := map[string]any{
		"state":      to,
		"detail":     detail,
		"claimed_at": nil,
		"updated_at": now(),
	}
	if countAttempt {
		updates["attempts"] = gorm.Expr("attempts + 1")
	}
	result := db.DB.Model(&models.LockdownJoiner{}).
		Where("id = ? AND state = ? AND join_path = ?", id, from, models.JoinPathRequest).
		Updates(updates)
	if result.Error != nil {
		log.Errorf("[Lockdown] MoveRequestJoiner: %v", result.Error)
		return false, xenoerrors.Wrapf(result.Error, "move join request row %d from %s to %s", id, from, to)
	}
	return result.RowsAffected == 1, nil
}

// SetJoinMsg records the ID of the join service message on a row that has none yet.
// The first message wins. updated_at is left alone: a second delivery of a join does
// not open a new dedupe window.
func SetJoinMsg(id uint, msgID int64) error {
	result := db.DB.Model(&models.LockdownJoiner{}).
		Where("id = ? AND join_msg_id = 0", id).
		UpdateColumn("join_msg_id", msgID)
	if result.Error != nil {
		log.Errorf("[Lockdown] SetJoinMsg: %v", result.Error)
		return xenoerrors.Wrapf(result.Error, "set join message of joiner row %d", id)
	}
	return nil
}

// ListJoinMsgsToDeleteFresh reads up to limit banned joiner rows that still carry a
// join service message to delete, of lockdowns that are active or lifting, oldest ID
// first. The message is deleted only after the ban, so only banned rows are listed.
// Rows of the chats in except are left out.
func ListJoinMsgsToDeleteFresh(limit int, except ...int64) ([]models.LockdownJoiner, error) {
	var rows []models.LockdownJoiner
	err := db.DB.
		Joins("JOIN chat_lockdowns ON chat_lockdowns.id = chat_lockdown_joiners.lockdown_id").
		Where("chat_lockdown_joiners.state = ? AND chat_lockdown_joiners.join_msg_id <> 0 AND chat_lockdowns.state IN ?",
			models.JoinerStateBanned, []string{models.LockdownStateActive, models.LockdownStateLifting}).
		Scopes(exceptChats(except)).
		Order("chat_lockdown_joiners.id").
		Limit(limit).
		Find(&rows).Error
	if err != nil {
		log.Errorf("[Lockdown] ListJoinMsgsToDeleteFresh: %v", err)
		return nil, xenoerrors.Wrap(err, "list join messages to delete")
	}
	return rows, nil
}

// ClearJoinMsg forgets the join service message of a row once the worker handled it.
// updated_at is left alone, for the reason given on SetJoinMsg.
func ClearJoinMsg(id uint) error {
	result := db.DB.Model(&models.LockdownJoiner{}).
		Where("id = ?", id).
		UpdateColumn("join_msg_id", 0)
	if result.Error != nil {
		log.Errorf("[Lockdown] ClearJoinMsg: %v", result.Error)
		return xenoerrors.Wrapf(result.Error, "clear join message of joiner row %d", id)
	}
	return nil
}

// ReleaseStaleClaims gives back every claim a worker made before the cut-off and never
// finished, because the worker stopped (a restart, a crash, a call that never came
// back). The claim is cleared and no attempt is counted, so the work is simply tried
// again by whichever replica gets to it first:
//
//   - an acting row of an active lockdown goes back to pending (the ban or decline is
//     repeated, which is idempotent);
//   - an acting join request of a lifting lockdown is cancelled, because a lift never
//     declines anyone;
//   - any other acting row of a lifting lockdown goes to banned, and the lift's live
//     check of the member decides whether the ban really landed;
//   - an unbanning row goes back to banned, and the same live check makes a repeated
//     unban safe.
//
// The four updates run in one transaction and match disjoint rows. It returns how many
// rows it released.
func ReleaseStaleClaims(before time.Time) (int64, error) {
	cutoff := before.UTC()
	inLockdownState := "lockdown_id IN (SELECT id FROM chat_lockdowns WHERE state = ?)"
	steps := []struct {
		where string
		args  []any
		to    string
	}{
		{
			"state = ? AND claimed_at < ? AND " + inLockdownState,
			[]any{models.JoinerStateActing, cutoff, models.LockdownStateActive},
			models.JoinerStatePending,
		},
		{
			"state = ? AND claimed_at < ? AND join_path = ? AND " + inLockdownState,
			[]any{models.JoinerStateActing, cutoff, models.JoinPathRequest, models.LockdownStateLifting},
			models.JoinerStateCancelled,
		},
		{
			"state = ? AND claimed_at < ? AND " + inLockdownState,
			[]any{models.JoinerStateActing, cutoff, models.LockdownStateLifting},
			models.JoinerStateBanned,
		},
		{
			"state = ? AND claimed_at < ?",
			[]any{models.JoinerStateUnbanning, cutoff},
			models.JoinerStateBanned,
		},
	}

	var released int64
	err := db.DB.Transaction(func(tx *gorm.DB) error {
		released = 0
		for _, step := range steps {
			result := tx.Model(&models.LockdownJoiner{}).
				Where(step.where, step.args...).
				Updates(map[string]any{"state": step.to, "claimed_at": nil, "updated_at": now()})
			if result.Error != nil {
				return result.Error
			}
			released += result.RowsAffected
		}
		return nil
	})
	if err != nil {
		log.Errorf("[Lockdown] ReleaseStaleClaims: %v", err)
		return 0, xenoerrors.Wrap(err, "release stale joiner claims")
	}
	return released, nil
}

// joinerBanTolerance is how many seconds a live ban's end date may differ from a
// row's ban_until and still match it. It is the repository's copy of the module's
// lockdownBanUntilTolerance, which cannot be imported from here.
const joinerBanTolerance int64 = 2

// HasJoinerBanFresh reports whether the chat has a joiner row for the user whose
// ban_until is within joinerBanTolerance seconds of until, read straight from the
// database. It is how a "user was banned" update is recognised as the lockdown's own
// ban: only the lockdown ends a ban on such a date. An until of 0 (a permanent ban)
// never matches and costs no query.
func HasJoinerBanFresh(chatID, userID, until int64) (bool, error) {
	if until == 0 {
		return false, nil
	}
	var count int64
	err := db.DB.Model(&models.LockdownJoiner{}).
		Where("chat_id = ? AND user_id = ? AND ban_until BETWEEN ? AND ?",
			chatID, userID, until-joinerBanTolerance, until+joinerBanTolerance).
		Count(&count).Error
	if err != nil {
		log.Errorf("[Lockdown] HasJoinerBanFresh: %v", err)
		return false, xenoerrors.Wrapf(err, "look up a lockdown ban of user %d in chat %d", userID, chatID)
	}
	return count > 0, nil
}

// HasEndedJoinerBanFresh reports whether a ban of the user in the chat that ends at
// until is a lockdown's own ban (as HasJoinerBanFresh matches it) of a lockdown that
// is no longer active, read straight from the database: no joiner row of an active
// lockdown matches, and one of an earlier lockdown does. Such a ban is never lifted by
// a lockdown any more, which is why a staff undo does not put it back. An until of 0
// never matches and costs no query.
func HasEndedJoinerBanFresh(chatID, userID, until int64) (bool, error) {
	if until == 0 {
		return false, nil
	}
	var rows []struct {
		State string
	}
	err := db.DB.Model(&models.LockdownJoiner{}).
		Select("chat_lockdowns.state AS state").
		Joins("JOIN chat_lockdowns ON chat_lockdowns.id = chat_lockdown_joiners.lockdown_id").
		Where("chat_lockdown_joiners.chat_id = ? AND chat_lockdown_joiners.user_id = ? AND chat_lockdown_joiners.ban_until BETWEEN ? AND ?",
			chatID, userID, until-joinerBanTolerance, until+joinerBanTolerance).
		Scan(&rows).Error
	if err != nil {
		log.Errorf("[Lockdown] HasEndedJoinerBanFresh: %v", err)
		return false, xenoerrors.Wrapf(err, "look up an ended lockdown ban of user %d in chat %d", userID, chatID)
	}
	if len(rows) == 0 {
		return false, nil
	}
	for _, row := range rows {
		if row.State == models.LockdownStateActive {
			return false, nil
		}
	}
	return true, nil
}
