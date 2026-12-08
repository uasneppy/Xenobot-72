// Package birthdays stores the birthdays of the Birthdays community feature (Phase 47): a member's month
// and day in one chat, the last year the bot greeted them and the moment the date was saved, and nothing else
// (no year of birth, no name). A member sets their own date; the greeting cycle lists the members due on a day, claims each
// member's year with one conditional update, and so can never greet a member twice in a year across
// replicas, restarts or a retried send.
//
// Every read and write is a fresh query scoped by (chat, member): nothing here is cached. The table is never
// exported, imported or copied; a seen leave, /forgetme, Birthdays Off, a presence reset and an import that
// writes the switch off or turns it on from off delete rows (Delete, DeleteChat, DeleteChatTx). No error
// built here carries anything but IDs.
package birthdays

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

var (
	// ErrInvalidDate is returned, before any write, for a month and day that exist in no year.
	ErrInvalidDate = errors.New("birthdays: invalid date")
	// ErrInvalidValue is returned, before any statement, for an argument that cannot be used: a chat ID that
	// is not negative, a user ID that is not positive or a limit that is not positive.
	ErrInvalidValue = errors.New("birthdays: invalid value")

	errNoDatabase = errors.New("database not initialized")
)

// Birthday is one member's stored birthday: the month (1 to 12), the day, the last year the member was
// greeted (0 when never) and the unix time the date was last saved (0 for a row an older build wrote).
type Birthday struct {
	ChatID, UserID  int64
	Month, Day      int
	LastGreetedYear int
	SetUnix         int64
}

// daysInMonth is the most days a month can have in any year, February counted as 29.
var daysInMonth = [13]int{0, 31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}

// ValidDate reports whether month and day name a date that exists in some year: February up to 29, April,
// June, September and November up to 30, every other month up to 31.
func ValidDate(month, day int) bool {
	if month < 1 || month > 12 {
		return false
	}
	return day >= 1 && day <= daysInMonth[month]
}

func checkScope(chatID, userID int64) error {
	if chatID >= 0 || userID <= 0 {
		return ErrInvalidValue
	}
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "use the birthdays")
	}
	return nil
}

func toBirthday(row models.ChatMemberBirthday) Birthday {
	return Birthday{
		ChatID:          row.ChatID,
		UserID:          row.UserID,
		Month:           int(row.BirthMonth),
		Day:             int(row.BirthDay),
		LastGreetedYear: row.LastGreetedYear,
		SetUnix:         row.SetUnix,
	}
}

// Set stores a member's month and day. A date that does not exist is ErrInvalidDate and a chat ID that is not
// negative or a user ID that is not positive ErrInvalidValue, both before any write. An update changes the
// month, the day and the saved time, and keeps last_greeted_year, so a member who corrects the date after
// being greeted is not greeted twice in one year. The saved time is what the greeting compares with the
// member's forget marker: a date saved after the marker is greeted, one saved before it is not.
func Set(ctx context.Context, chatID, userID int64, month, day int) error {
	if err := checkScope(chatID, userID); err != nil {
		return err
	}
	if !ValidDate(month, day) {
		return ErrInvalidDate
	}
	row := models.ChatMemberBirthday{
		ChatID:     chatID,
		UserID:     userID,
		BirthMonth: int16(month), // #nosec G115 -- validated as 1 to 12
		BirthDay:   int16(day),   // #nosec G115 -- validated as 1 to 31
		SetUnix:    time.Now().Unix(),
	}
	err := db.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "chat_id"}, {Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"birth_month", "birth_day", "set_unix"}),
	}).Create(&row).Error
	if err != nil {
		return xenoerrors.Wrapf(err, "store the birthday of user %d in chat %d", userID, chatID)
	}
	return nil
}

// Get reads one member's birthday in one chat; found is false when the member has none.
func Get(ctx context.Context, chatID, userID int64) (Birthday, bool, error) {
	if err := checkScope(chatID, userID); err != nil {
		return Birthday{}, false, err
	}
	var row models.ChatMemberBirthday
	err := db.DB.WithContext(ctx).Where("chat_id = ? AND user_id = ?", chatID, userID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Birthday{}, false, nil
	}
	if err != nil {
		return Birthday{}, false, xenoerrors.Wrapf(err, "read the birthday of user %d in chat %d", userID, chatID)
	}
	return toBirthday(row), true, nil
}

// Delete removes one member's birthday in one chat and reports whether a row went.
func Delete(ctx context.Context, chatID, userID int64) (bool, error) {
	if err := checkScope(chatID, userID); err != nil {
		return false, err
	}
	res := db.DB.WithContext(ctx).Where("chat_id = ? AND user_id = ?", chatID, userID).Delete(&models.ChatMemberBirthday{})
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "delete the birthday of user %d in chat %d", userID, chatID)
	}
	return res.RowsAffected > 0, nil
}

// DeleteChat removes every birthday of a chat.
func DeleteChat(ctx context.Context, chatID int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete the birthdays")
	}
	return DeleteChatTx(db.DB.WithContext(ctx), chatID)
}

// DeleteChatTx removes every birthday of a chat inside tx.
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete the birthdays")
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.ChatMemberBirthday{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the birthdays of chat %d", chatID)
	}
	return nil
}

// ListDue lists, in ascending user ID order and at most limit, the members of chatID whose birthday is on
// month and day and who were not greeted in year yet. With includeFeb29 a list for 28 February also holds the
// 29 February members, who are greeted a day early in a year that has no 29 February. An argument that cannot
// be used (a chat ID that is not negative, a date that does not exist, a limit that is not positive) is
// ErrInvalidValue.
func ListDue(ctx context.Context, chatID int64, month, day int, includeFeb29 bool, year, limit int) ([]Birthday, error) {
	if chatID >= 0 || limit <= 0 || !ValidDate(month, day) {
		return nil, ErrInvalidValue
	}
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "list the birthdays due")
	}
	query := db.DB.WithContext(ctx).Where("chat_id = ? AND last_greeted_year < ?", chatID, year)
	if includeFeb29 && month == 2 && day == 28 {
		query = query.Where("birth_month = 2 AND birth_day IN (28, 29)")
	} else {
		query = query.Where("birth_month = ? AND birth_day = ?", month, day)
	}
	var rows []models.ChatMemberBirthday
	if err := query.Order("user_id").Limit(limit).Find(&rows).Error; err != nil {
		return nil, xenoerrors.Wrapf(err, "list the birthdays due in chat %d", chatID)
	}
	out := make([]Birthday, 0, len(rows))
	for _, row := range rows {
		out = append(out, toBirthday(row))
	}
	return out, nil
}

// ClaimYear claims a member's greeting for year with one conditional update and reports whether this caller
// won: it is true once for a member who has a row and was not greeted in year or later, and false for every
// later or concurrent call of that year.
func ClaimYear(ctx context.Context, chatID, userID int64, year int) (bool, error) {
	if err := checkScope(chatID, userID); err != nil {
		return false, err
	}
	res := db.DB.WithContext(ctx).Model(&models.ChatMemberBirthday{}).
		Where("chat_id = ? AND user_id = ? AND last_greeted_year < ?", chatID, userID, year).
		Update("last_greeted_year", year)
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "claim the birthday year of user %d in chat %d", userID, chatID)
	}
	return res.RowsAffected == 1, nil
}

// ReleaseYear gives a claim back: it writes previous as the last greeted year only while the stored year is
// still year, and reports whether it did, so a release never undoes a later claim.
func ReleaseYear(ctx context.Context, chatID, userID int64, year, previous int) (bool, error) {
	if err := checkScope(chatID, userID); err != nil {
		return false, err
	}
	res := db.DB.WithContext(ctx).Model(&models.ChatMemberBirthday{}).
		Where("chat_id = ? AND user_id = ? AND last_greeted_year = ?", chatID, userID, year).
		Update("last_greeted_year", previous)
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "release the birthday year of user %d in chat %d", userID, chatID)
	}
	return res.RowsAffected == 1, nil
}
