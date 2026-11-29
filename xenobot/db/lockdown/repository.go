package lockdown

// Lockdown state (chat_lockdowns, chat_lockdown_joiners) is authority data: whether
// a group is locked decides who may talk, who is banned on joining and what a lift
// restores. It is always read fresh from the database on every replica and never
// cached, so no cache key is read here and none needs invalidation. Writes use
// db.DB without a request context, so a cancelled context never loses a record
// write. A cache for these reads would need skipLocal and a DeleteCache on every
// write below.

import (
	"errors"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

// unfinishedJoinerStates are the joiner states in which a lockdown still has work
// to do. A lift is finished only when no joiner row of the lockdown is in one.
var unfinishedJoinerStates = []string{
	models.JoinerStatePending,
	models.JoinerStateActing,
	models.JoinerStateBanned,
	models.JoinerStateUnbanning,
}

// now is the time written to a row, cut to the microsecond so the value round-trips
// exactly through PostgreSQL's microsecond timestamps.
func now() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}

// isUniqueViolation reports whether err says a unique constraint or index refused a
// write, on PostgreSQL (SQLSTATE 23505) and on SQLite.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "23505") ||
		strings.Contains(text, "unique constraint") ||
		strings.Contains(text, "duplicate key")
}

// Start records a new active lockdown. It is the one-active-lockdown-per-chat
// guarantee: the insert is refused by the uk_chat_lockdowns_active partial unique
// index while the chat has an active row, so exactly one caller ever sees true for
// a chat, on any replica. false with no error means the chat is already locked and
// nothing was written. On true the row's ID, State and timestamps are filled in.
func Start(row *models.ChatLockdown) (bool, error) {
	stamp := now()
	row.State = models.LockdownStateActive
	row.CreatedAt = stamp
	row.UpdatedAt = stamp
	result := db.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(row)
	if result.Error != nil {
		if isUniqueViolation(result.Error) {
			return false, nil
		}
		log.Errorf("[Lockdown] Start: %v", result.Error)
		return false, xenoerrors.Wrapf(result.Error, "start lockdown of chat %d", row.ChatID)
	}
	return result.RowsAffected == 1, nil
}

// GetActiveFresh reads the chat's active lockdown straight from the database,
// whether or not Telegram confirmed its lock. It returns (nil, nil) when the chat
// has none.
func GetActiveFresh(chatID int64) (*models.ChatLockdown, error) {
	var row models.ChatLockdown
	err := db.DB.Where("chat_id = ? AND state = ?", chatID, models.LockdownStateActive).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		log.Errorf("[Lockdown] GetActiveFresh: %v", err)
		return nil, xenoerrors.Wrapf(err, "get active lockdown of chat %d", chatID)
	}
	return &row, nil
}

// ListActiveByChatsFresh reads, in one query straight from the database, when each of
// the given chats' lockdowns was confirmed. Only an active lockdown whose lock
// Telegram confirmed (locked_at set) counts: unconfirmed rows, lifts in progress and
// lifted rows are absent, and so is every chat that was not asked about. The /staff
// panel uses it to mark locked groups, and it returns only the time, never a reason or
// a name. An empty input returns an empty map without a query.
func ListActiveByChatsFresh(chatIDs []int64) (map[int64]time.Time, error) {
	locked := make(map[int64]time.Time, len(chatIDs))
	if len(chatIDs) == 0 {
		return locked, nil
	}
	var rows []struct {
		ChatID   int64
		LockedAt time.Time
	}
	err := db.DB.Model(&models.ChatLockdown{}).
		Select("chat_id, locked_at").
		Where("chat_id IN ? AND state = ? AND locked_at IS NOT NULL", chatIDs, models.LockdownStateActive).
		Scan(&rows).Error
	if err != nil {
		log.Errorf("[Lockdown] ListActiveByChatsFresh: %v", err)
		return nil, xenoerrors.Wrap(err, "list active lockdowns of chats")
	}
	for _, row := range rows {
		locked[row.ChatID] = row.LockedAt.UTC()
	}
	return locked, nil
}

// GetFresh reads one lockdown by its row ID straight from the database. It returns
// (nil, nil) when there is no such row.
func GetFresh(id uint) (*models.ChatLockdown, error) {
	var row models.ChatLockdown
	err := db.DB.Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		log.Errorf("[Lockdown] GetFresh: %v", err)
		return nil, xenoerrors.Wrapf(err, "get lockdown %d", id)
	}
	return &row, nil
}

// GetCurrentFresh reads the lockdown a status command reports, straight from the
// database: the chat's active row, else its lifting row with the highest ID. A lifted
// lockdown is over and never current. It returns (nil, nil) when the chat has
// neither.
func GetCurrentFresh(chatID int64) (*models.ChatLockdown, error) {
	active, err := GetActiveFresh(chatID)
	if err != nil || active != nil {
		return active, err
	}
	var rows []models.ChatLockdown
	err = db.DB.Where("chat_id = ? AND state = ?", chatID, models.LockdownStateLifting).
		Order("id DESC").Limit(1).Find(&rows).Error
	if err != nil {
		log.Errorf("[Lockdown] GetCurrentFresh: %v", err)
		return nil, xenoerrors.Wrapf(err, "get current lockdown of chat %d", chatID)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

// ListLiftingFresh reads every lockdown that is being lifted, oldest first, straight
// from the database: the lifts the worker still has joiners to unban for.
func ListLiftingFresh() ([]models.ChatLockdown, error) {
	var rows []models.ChatLockdown
	err := db.DB.Where("state = ?", models.LockdownStateLifting).Order("id").Find(&rows).Error
	if err != nil {
		log.Errorf("[Lockdown] ListLiftingFresh: %v", err)
		return nil, xenoerrors.Wrap(err, "list lifting lockdowns")
	}
	return rows, nil
}

// TallyJoiners counts the joiner rows of one lockdown by state, straight from the
// database. A state with no rows is absent from the map, and a lockdown with no
// joiner rows gets an empty map.
func TallyJoiners(lockdownID uint) (map[string]int64, error) {
	var counts []struct {
		State string
		N     int64
	}
	err := db.DB.Model(&models.LockdownJoiner{}).
		Select("state, COUNT(*) AS n").
		Where("lockdown_id = ?", lockdownID).
		Group("state").
		Scan(&counts).Error
	if err != nil {
		log.Errorf("[Lockdown] TallyJoiners: %v", err)
		return nil, xenoerrors.Wrapf(err, "tally joiners of lockdown %d", lockdownID)
	}
	tally := make(map[string]int64, len(counts))
	for _, count := range counts {
		tally[count.State] = count.N
	}
	return tally, nil
}

// ConfirmLocked records that Telegram confirmed the lock. It matches only an active
// row that is not confirmed yet, and reports whether this call wrote the time.
func ConfirmLocked(id uint) (bool, error) {
	stamp := now()
	result := db.DB.Model(&models.ChatLockdown{}).
		Where("id = ? AND state = ? AND locked_at IS NULL", id, models.LockdownStateActive).
		Updates(map[string]any{"locked_at": stamp, "updated_at": stamp})
	if result.Error != nil {
		log.Errorf("[Lockdown] ConfirmLocked: %v", result.Error)
		return false, xenoerrors.Wrapf(result.Error, "confirm lock of lockdown %d", id)
	}
	return result.RowsAffected == 1, nil
}

// DeleteUnconfirmed removes an active lockdown whose lock Telegram never confirmed,
// so a refused lock leaves no row behind. It never touches a confirmed row, and
// reports whether it deleted one.
func DeleteUnconfirmed(id uint) (bool, error) {
	result := db.DB.
		Where("id = ? AND state = ? AND locked_at IS NULL", id, models.LockdownStateActive).
		Delete(&models.ChatLockdown{})
	if result.Error != nil {
		log.Errorf("[Lockdown] DeleteUnconfirmed: %v", result.Error)
		return false, xenoerrors.Wrapf(result.Error, "delete unconfirmed lockdown %d", id)
	}
	return result.RowsAffected == 1, nil
}

// ListUnconfirmedFresh reads, straight from the database, the active lockdowns whose
// lock Telegram never confirmed (locked_at NULL) and that have not changed since
// before, oldest ID first. They are what a bot that stopped between storing a lockdown
// and the lock call leaves behind, and the worker settles them from the live
// permissions. A row younger than the cut-off may still be in its own /lockdown call.
func ListUnconfirmedFresh(before time.Time) ([]models.ChatLockdown, error) {
	var rows []models.ChatLockdown
	err := db.DB.
		Where("state = ? AND locked_at IS NULL AND updated_at < ?", models.LockdownStateActive, before.UTC()).
		Order("id").
		Find(&rows).Error
	if err != nil {
		log.Errorf("[Lockdown] ListUnconfirmedFresh: %v", err)
		return nil, xenoerrors.Wrap(err, "list unconfirmed lockdowns")
	}
	return rows, nil
}

// TouchLockdown moves updated_at of a lockdown row to now and changes nothing else. It
// is how an unconfirmed row whose permissions could not be read is put back, so it is
// tried again after another grace period and not on every cycle.
func TouchLockdown(id uint) error {
	result := db.DB.Model(&models.ChatLockdown{}).
		Where("id = ?", id).
		UpdateColumn("updated_at", now())
	if result.Error != nil {
		log.Errorf("[Lockdown] TouchLockdown: %v", result.Error)
		return xenoerrors.Wrapf(result.Error, "touch lockdown %d", id)
	}
	return nil
}

// BeginLift moves an active lockdown to lifting and records who lifted it. It is
// the one-lifter guarantee: a single conditional update matches only while the row
// is active, so exactly one caller ever sees true. manualChange records that the
// live permissions were no longer the locked set when the lift was made.
func BeginLift(id uint, by int64, byName string, manualChange bool) (bool, error) {
	stamp := now()
	result := db.DB.Model(&models.ChatLockdown{}).
		Where("id = ? AND state = ?", id, models.LockdownStateActive).
		Updates(map[string]any{
			"state":           models.LockdownStateLifting,
			"lifted_by":       by,
			"lifted_by_name":  byName,
			"lift_started_at": stamp,
			"manual_change":   manualChange,
			"updated_at":      stamp,
		})
	if result.Error != nil {
		log.Errorf("[Lockdown] BeginLift: %v", result.Error)
		return false, xenoerrors.Wrapf(result.Error, "begin lift of lockdown %d", id)
	}
	return result.RowsAffected == 1, nil
}

// FinishLift marks a lifting lockdown lifted. It matches only while no joiner row of
// the lockdown is pending, acting, banned or unbanning, and no row that is not a join
// request is ban_failed, in one conditional update, and reports whether this call
// finished it. false with no error means the lockdown is not lifting or still has
// joiners to handle. A ban_failed row may carry a ban that landed although its
// answer was a failure; it can be written after a lift cycle ran RouteUncertainBans
// (a ban on another replica, a response ban's restore), so the lift waits for the
// next cycle to route it to the live-checked unban instead of finishing past it. The
// join_path test mirrors RouteUncertainBans, so a row the lift never routes can never
// hold the lift open.
func FinishLift(id uint) (bool, error) {
	stamp := now()
	result := db.DB.Model(&models.ChatLockdown{}).
		Where("id = ? AND state = ? AND NOT EXISTS ("+
			"SELECT 1 FROM chat_lockdown_joiners WHERE lockdown_id = ? AND "+
			"(state IN ? OR (state = ? AND join_path <> ?)))",
			id, models.LockdownStateLifting, id, unfinishedJoinerStates,
			models.JoinerStateBanFailed, models.JoinPathRequest).
		Updates(map[string]any{
			"state":      models.LockdownStateLifted,
			"lifted_at":  stamp,
			"updated_at": stamp,
		})
	if result.Error != nil {
		log.Errorf("[Lockdown] FinishLift: %v", result.Error)
		return false, xenoerrors.Wrapf(result.Error, "finish lift of lockdown %d", id)
	}
	return result.RowsAffected == 1, nil
}
