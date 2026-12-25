package user

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// userTouchInterval throttles last_activity refreshes: an unchanged user is
// rewritten at most once per interval.
const userTouchInterval = time.Hour

func EnsureBotInDb(b *gotgbot.Bot) error {
	me, errGet := b.GetMe(nil)
	if errGet != nil {
		log.Errorf("[Database] EnsureBotInDb: failed to fetch bot identity via GetMe: %v", errGet)
	}

	botID := b.Id
	botUsername := b.Username
	botFirstName := b.FirstName
	if me != nil {
		botID = me.Id
		botUsername = me.Username
		botFirstName = me.FirstName
	}

	usersUpdate := &models.User{UserId: botID, UserName: botUsername, Name: botFirstName}
	result := db.DB.Where("user_id = ?", botID).Assign(usersUpdate).FirstOrCreate(&models.User{})
	if result.Error != nil {
		log.Errorf("[Database] EnsureBotInDb: %v", result.Error)
		return fmt.Errorf("failed to ensure bot %d in database: %w", botID, result.Error)
	}
	log.Infof("[Database] Bot Updated in Database! (id=%d username=%s)", botID, botUsername)
	return nil
}

func EnsureUserInDb(userId int64, username, firstName string) error {
	userUpdate := &models.User{
		UserId:   userId,
		UserName: username,
		Name:     firstName,
	}
	columns := make([]string, 0, 3)
	if username != "" {
		columns = append(columns, "username")
	}
	if firstName != "" {
		columns = append(columns, "name")
	}
	onConflict := clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoNothing: len(columns) == 0,
	}
	if len(columns) > 0 {
		columns = append(columns, "updated_at")
		onConflict.DoUpdates = clause.AssignmentColumns(columns)
	}
	result := db.DB.Clauses(onConflict).Create(userUpdate)
	if result.Error != nil {
		log.Errorf("[Database] EnsureUserInDb: %v", result.Error)
		return fmt.Errorf("failed to ensure user %d in database: %w", userId, result.Error)
	}
	cache.DeleteCache(cache.CacheKey("user", userId))
	return nil
}

func checkUserInfo(userId int64) (userc *models.User) {
	userc, err := GetUserBasicInfoCached(userId)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		log.Errorf("[Database] checkUserInfo: %v - %d", err, userId)
		return &models.User{UserId: userId}
	}
	return userc
}

func UpdateUser(userId int64, username, name string) error {
	now := time.Now()
	userRecord := &models.User{
		UserId:       userId,
		UserName:     username,
		Name:         name,
		LastActivity: now,
	}
	upsert := db.DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns(
			[]string{"username", "name", "last_activity", "updated_at"},
		),
		Where: clause.Where{Exprs: []clause.Expression{clause.Expr{
			SQL:  "users.last_activity < ? OR coalesce(users.username, '') <> excluded.username OR coalesce(users.name, '') <> excluded.name",
			Vars: []any{now.Add(-userTouchInterval)},
		}}},
	}).Create(userRecord)
	if upsert.Error != nil {
		log.Errorf("[Database] UpdateUser: %v - %d", upsert.Error, userId)
		return upsert.Error
	}
	if upsert.RowsAffected > 0 {
		cache.DeleteCache(cache.CacheKey("user", userId))
		releaseUsername(username, userId)
	}
	log.Debugf("[Database] UpdateUser: %d", userId)
	return nil
}

// releaseUsername takes username from every other account that still holds it: Telegram gives a name
// to one account at a time, so the account just seen with it is the holder. It runs after the
// account's own write, and again at its next touch, so a failure here leaves the name ambiguous
// (and refused) for at most that long.
func releaseUsername(username string, holder int64) {
	username = strings.TrimSpace(username)
	if username == "" {
		return
	}
	var stale []int64
	err := db.DB.Model(&models.User{}).
		Where("LOWER(username) = LOWER(?) AND user_id <> ?", username, holder).
		Pluck("user_id", &stale).Error
	if err == nil && len(stale) > 0 {
		err = db.DB.Model(&models.User{}).
			Where("user_id IN ? AND LOWER(username) = LOWER(?)", stale, username).
			UpdateColumn("username", "").Error
	}
	if err != nil {
		log.Errorf("[Database] releaseUsername: %v - %d", err, holder)
		return
	}
	for _, id := range stale {
		cache.DeleteCache(cache.CacheKey("user", id))
	}
}

// GetUserIdByUserName returns the user ID of the one account holding username,
// matched case-insensitively (newest activity first), or 0 when nobody holds it,
// the read failed, or more than one account holds it: an ambiguous name is refused
// rather than guessed, so a stale row of an old holder can never be acted on.
func GetUserIdByUserName(username string) int64 {
	rows, err := FindUsersByUsername(username, 2)
	if err != nil {
		return 0
	}
	switch len(rows) {
	case 1:
		log.Debugf("[Database] GetUserIdByUserName: %d", rows[0].UserId)
		return rows[0].UserId
	case 0:
		return 0
	default:
		log.Debug("[Database] GetUserIdByUserName: the username is held by more than one account, refused as ambiguous")
		return 0
	}
}

// FindUsersByUsername is the Staff Group target resolver for an @username. It reads
// the users table only (never channels, never Telegram), matches case-insensitively
// by equality (an underscore is literal), and returns up to limit rows, newest
// last_activity first, so the caller can refuse an ambiguous name and list who
// shares it. A leading "@" is stripped; an empty name returns (nil, nil) without a
// query. Unlike GetUserIdByUserName it returns the database error: a failed lookup
// must never read as "never seen". It is uncached on purpose, so a fresh username
// change is seen.
func FindUsersByUsername(username string, limit int) ([]models.User, error) {
	username = strings.TrimSpace(username)
	username = strings.TrimSpace(strings.TrimPrefix(username, "@"))
	if username == "" {
		return nil, nil
	}
	var rows []models.User
	err := db.DB.Where("LOWER(username) = LOWER(?)", username).
		Order("last_activity DESC").
		Limit(limit).
		Find(&rows).Error
	if err != nil {
		// The username is the caller's input: it is never logged or put in the error.
		log.Errorf("[Database] FindUsersByUsername: %v", err)
		return nil, fmt.Errorf("find users by username: %w", err)
	}
	return rows, nil
}

// FindUsersByIDs reads the users rows of many IDs in one uncached query and returns them
// by user ID. An ID with no row is absent from the map, and an empty input returns an
// empty map without querying. A database error is returned, never reported as "no rows".
func FindUsersByIDs(ids []int64) (map[int64]models.User, error) {
	found := make(map[int64]models.User, len(ids))
	if len(ids) == 0 {
		return found, nil
	}
	var rows []models.User
	if err := db.DB.Where("user_id IN ?", ids).Find(&rows).Error; err != nil {
		log.Errorf("[Database] FindUsersByIDs: %v - %d ids", err, len(ids))
		return nil, fmt.Errorf("find users by %d ids: %w", len(ids), err)
	}
	for _, row := range rows {
		found[row.UserId] = row
	}
	return found, nil
}

func GetUserInfoById(userId int64) (username, name string, found bool) {
	user := checkUserInfo(userId)
	if user != nil {
		username = user.UserName
		name = user.Name
		found = true
	}
	return
}

func LoadUsersStats() (count int64) {
	return db.TableRowCount("users")
}

func LoadUserActivityStats() (dau, wau, mau int64) {
	now := time.Now()
	dayAgo := now.Add(-24 * time.Hour)
	weekAgo := now.Add(-7 * 24 * time.Hour)
	monthAgo := now.Add(-30 * 24 * time.Hour)

	err := db.DB.Model(&models.User{}).
		Where("last_activity >= ?", dayAgo).
		Count(&dau).Error
	if err != nil {
		log.Errorf("[Database][LoadUserActivityStats] counting daily active users: %v", err)
	}

	err = db.DB.Model(&models.User{}).
		Where("last_activity >= ?", weekAgo).
		Count(&wau).Error
	if err != nil {
		log.Errorf("[Database][LoadUserActivityStats] counting weekly active users: %v", err)
	}

	err = db.DB.Model(&models.User{}).
		Where("last_activity >= ?", monthAgo).
		Count(&mau).Error
	if err != nil {
		log.Errorf("[Database][LoadUserActivityStats] counting monthly active users: %v", err)
	}

	return dau, wau, mau
}
