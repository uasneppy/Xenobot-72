package federations

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
)

const (
	maxFedNameLen       = 64
	maxFedSubs          = 5
	cachePrefixFed      = "fed"
	cachePrefixFedChat  = "fed_chat"
	cachePrefixFedAdmin = "fed_admins"
	cachePrefixFedBan   = "fed_ban"
	cachePrefixFedSubs  = "fed_subs"
	missingBanUserID    = -9999
)

const (
	// MaxImportBans is the most bans one import may carry. A larger list is refused whole:
	// the command's parsers stop at that many usable rows, and ImportBans counts again after
	// importRows has dropped the unusable rows and the repeats.
	MaxImportBans = 5000
	// importBatchSize bounds how many rows one INSERT of an import carries, well inside the
	// bind variable limits of both databases.
	importBatchSize = 500
	// importTimeout bounds the one transaction of an import.
	importTimeout = 30 * time.Second
)

var (
	ErrAlreadyOwnsFed = errors.New("user already owns a federation")
	ErrAlreadyJoined  = errors.New("chat already joined to a federation")
	ErrAlreadyAdmin   = errors.New("user is already a federation admin")
	ErrOwnerIsAdmin   = errors.New("owner is already a federation admin")
	ErrSubSelf        = errors.New("cannot subscribe a federation to itself")
	ErrAlreadySub     = errors.New("already subscribed")
	ErrSubLimit       = errors.New("subscription limit reached")
	ErrImportTooLarge = errors.New("federation ban import is over the row limit")
)

// MaxSubscriptions is the Rose-compatible per-federation subscription cap.
const MaxSubscriptions = maxFedSubs

func invalidateFed(fedID string, extra ...string) {
	keys := []string{
		cache.CacheKey(cachePrefixFed, fedID),
		cache.CacheKey(cachePrefixFedAdmin, fedID),
		cache.CacheKey(cachePrefixFedSubs, fedID),
	}
	keys = append(keys, extra...)
	for _, key := range keys {
		cache.DeleteCache(key)
	}
}

func invalidateChat(chatID int64) {
	cache.DeleteCache(cache.CacheKey(cachePrefixFedChat, chatID))
}

func invalidateBan(fedID string, userID int64) {
	cache.DeleteCache(cache.CacheKey(cachePrefixFedBan, fedID, userID))
}

// trimFedName trims a federation name and cuts it to maxFedNameLen characters. The
// column is VARCHAR(64), which counts characters, so the cut is by runes: a byte cut
// halved non-Latin names and could end inside a character.
func trimFedName(name string) string {
	name = strings.TrimSpace(name)
	if runes := []rune(name); len(runes) > maxFedNameLen {
		name = strings.TrimSpace(string(runes[:maxFedNameLen]))
	}
	return name
}

func CreateFederation(ownerID int64, name string) (*models.Federation, error) {
	name = trimFedName(name)
	if name == "" {
		return nil, fmt.Errorf("federation name is required")
	}
	if err := user.EnsureUserInDb(ownerID, "", ""); err != nil {
		return nil, err
	}
	if existing := GetFedByOwner(ownerID); existing != nil {
		return nil, ErrAlreadyOwnsFed
	}

	fed := &models.Federation{
		FedID:       uuid.NewString(),
		OwnerID:     ownerID,
		Name:        name,
		NotifyOwner: true,
	}
	if err := db.CreateRecord(fed); err != nil {
		log.Errorf("[Federations] CreateFederation: %v", err)
		return nil, err
	}
	invalidateFed(fed.FedID)
	return fed, nil
}

func RenameFederation(ownerID int64, name string) (*models.Federation, error) {
	name = trimFedName(name)
	if name == "" {
		return nil, fmt.Errorf("federation name is required")
	}
	fed := GetFedByOwner(ownerID)
	if fed == nil {
		return nil, gorm.ErrRecordNotFound
	}
	err := db.UpdateRecordWithZeroValues(
		&models.Federation{},
		models.Federation{FedID: fed.FedID},
		map[string]any{"name": name},
	)
	if err != nil {
		log.Errorf("[Federations] RenameFederation: %v", err)
		return nil, err
	}
	invalidateFed(fed.FedID)
	fed.Name = name
	return fed, nil
}

func DeleteFederation(fedID string) error {
	fedID = strings.TrimSpace(fedID)
	if fedID == "" {
		return fmt.Errorf("federation id is required")
	}
	var chatIDs []int64
	var bans []models.FederationBan
	var subscribers []models.FederationSub
	err := db.DB.Transaction(func(tx *gorm.DB) error {
		var fed models.Federation
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("fed_id = ?", fedID).
			Take(&fed).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := tx.Model(&models.FederationChat{}).
			Where("fed_id = ?", fedID).
			Pluck("chat_id", &chatIDs).Error; err != nil {
			return err
		}
		if err := tx.Where("fed_id = ?", fedID).Find(&bans).Error; err != nil {
			return err
		}
		if err := tx.Where("subscribed_fed_id = ?", fedID).Find(&subscribers).Error; err != nil {
			return err
		}
		if err := tx.Where("fed_id = ?", fedID).Delete(&models.FederationBanChat{}).Error; err != nil {
			return err
		}
		if err := tx.Where("fed_id = ?", fedID).Delete(&models.FederationBan{}).Error; err != nil {
			return err
		}
		if err := tx.Where("fed_id = ?", fedID).Delete(&models.FederationAdmin{}).Error; err != nil {
			return err
		}
		if err := tx.Where("fed_id = ?", fedID).Delete(&models.FederationChat{}).Error; err != nil {
			return err
		}
		if err := tx.Where("fed_id = ? OR subscribed_fed_id = ?", fedID, fedID).
			Delete(&models.FederationSub{}).Error; err != nil {
			return err
		}
		return tx.Where("fed_id = ?", fedID).Delete(&models.Federation{}).Error
	})
	if err != nil {
		log.Errorf("[Federations] DeleteFederation: %v", err)
		return err
	}
	invalidateFed(fedID)
	for _, chatID := range chatIDs {
		invalidateChat(chatID)
	}
	for _, ban := range bans {
		invalidateBan(fedID, ban.UserID)
	}
	for _, sub := range subscribers {
		cache.DeleteCache(cache.CacheKey(cachePrefixFedSubs, sub.FedID))
	}
	return nil
}

func GetFed(fedID string) *models.Federation {
	return GetFedContext(context.Background(), fedID)
}

func GetFedContext(ctx context.Context, fedID string) *models.Federation {
	fedID = strings.TrimSpace(fedID)
	if fedID == "" {
		return nil
	}
	result, err := cache.GetFromCacheOrLoad(ctx, cache.CacheKey(cachePrefixFed, fedID), cache.CacheTTLFederation, func(ctx context.Context) (models.Federation, error) {
		var fed models.Federation
		err := db.GetRecordContext(ctx, &fed, models.Federation{FedID: fedID})
		if err != nil {
			return models.Federation{}, err
		}
		return fed, nil
	})
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Errorf("[Federations] GetFed: %v", err)
		}
		return nil
	}
	return &result
}

func GetFedByOwner(ownerID int64) *models.Federation {
	var fed models.Federation
	err := db.GetRecord(&fed, models.Federation{OwnerID: ownerID})
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Errorf("[Federations] GetFedByOwner: %v", err)
		}
		return nil
	}
	return &fed
}

func GetChatFed(chatID int64) *models.FederationChat {
	return GetChatFedContext(context.Background(), chatID)
}

func GetChatFedContext(ctx context.Context, chatID int64) *models.FederationChat {
	row, err := LoadChatFed(ctx, chatID)
	if err != nil {
		log.Errorf("[Federations] GetChatFed: %v", err)
		return nil
	}
	return row
}

// LoadChatFed is the chat's federation membership, nil for none, with a failed read reported.
func LoadChatFed(ctx context.Context, chatID int64) (*models.FederationChat, error) {
	result, err := cache.GetFromCacheOrLoad(ctx, cache.CacheKey(cachePrefixFedChat, chatID), cache.CacheTTLFederation, func(ctx context.Context) (models.FederationChat, error) {
		var row models.FederationChat
		err := db.GetRecordContext(ctx, &row, models.FederationChat{ChatID: chatID})
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return models.FederationChat{}, nil
		}
		if err != nil {
			return models.FederationChat{}, err
		}
		return row, nil
	})
	if err != nil {
		return nil, err
	}
	if result.ChatID == 0 {
		return nil, nil
	}
	return &result, nil
}

func JoinFed(chatID int64, chatName, fedID string) error {
	fed := GetFed(fedID)
	if fed == nil {
		return gorm.ErrRecordNotFound
	}
	if err := chats.EnsureChatInDb(chatID, chatName); err != nil {
		return err
	}
	existing := GetChatFed(chatID)
	if existing != nil {
		if existing.FedID == fed.FedID {
			return nil
		}
		return ErrAlreadyJoined
	}
	row := &models.FederationChat{FedID: fed.FedID, ChatID: chatID}
	if err := db.CreateRecord(row); err != nil {
		log.Errorf("[Federations] JoinFed: %v", err)
		return err
	}
	invalidateChat(chatID)
	return nil
}

func LeaveFed(chatID int64) error {
	existing := GetChatFed(chatID)
	if existing == nil {
		return gorm.ErrRecordNotFound
	}
	err := db.DB.Where("chat_id = ?", chatID).Delete(&models.FederationChat{}).Error
	if err != nil {
		log.Errorf("[Federations] LeaveFed: %v", err)
		return err
	}
	invalidateChat(chatID)
	return nil
}

func SetQuietFed(chatID int64, quiet bool) error {
	existing := GetChatFed(chatID)
	if existing == nil {
		return gorm.ErrRecordNotFound
	}
	err := db.UpdateRecordWithZeroValues(
		&models.FederationChat{},
		models.FederationChat{ChatID: chatID},
		map[string]any{"quiet": quiet},
	)
	if err != nil {
		log.Errorf("[Federations] SetQuietFed: %v", err)
		return err
	}
	invalidateChat(chatID)
	return nil
}

func ListFedChatIDs(fedID string) ([]int64, error) {
	var rows []models.FederationChat
	if err := db.GetRecords(&rows, models.FederationChat{FedID: fedID}); err != nil {
		log.Errorf("[Federations] ListFedChatIDs: %v", err)
		return nil, err
	}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ChatID)
	}
	return ids, nil
}

func CountFedChats(fedID string) int {
	var count int64
	if err := db.DB.Model(&models.FederationChat{}).Where("fed_id = ?", fedID).Count(&count).Error; err != nil {
		log.Errorf("[Federations] CountFedChats: %v", err)
		return 0
	}
	return int(count)
}

func CountFedBans(fedID string) int {
	var count int64
	if err := db.DB.Model(&models.FederationBan{}).Where("fed_id = ?", fedID).Count(&count).Error; err != nil {
		log.Errorf("[Federations] CountFedBans: %v", err)
		return 0
	}
	return int(count)
}

func countModel(model any, op string) int64 {
	var count int64
	if err := db.DB.Model(model).Count(&count).Error; err != nil {
		log.Errorf("[Federations] %s: %v", op, err)
		return 0
	}
	return count
}

func LoadFederationStats() (feds, chats, admins, bans, subs int64) {
	feds = countModel(&models.Federation{}, "LoadFederationStats (feds)")
	chats = countModel(&models.FederationChat{}, "LoadFederationStats (chats)")
	admins = countModel(&models.FederationAdmin{}, "LoadFederationStats (admins)")
	bans = countModel(&models.FederationBan{}, "LoadFederationStats (bans)")
	subs = countModel(&models.FederationSub{}, "LoadFederationStats (subs)")
	return
}

func IsFedOwner(fedID string, userID int64) bool {
	fed := GetFed(fedID)
	return fed != nil && fed.OwnerID == userID
}

func IsFedAdmin(fedID string, userID int64) bool {
	if IsFedOwner(fedID, userID) {
		return true
	}
	for _, id := range ListFedAdmins(fedID) {
		if id == userID {
			return true
		}
	}
	return false
}

func listCachedColumn[Row any, ID any](cacheKey, op string, filter Row, pick func(Row) ID) []ID {
	result, err := loadCachedColumn(cacheKey, filter, pick)
	if err != nil {
		log.Errorf("[Federations] %s: %v", op, err)
		return nil
	}
	return result
}

func loadCachedColumn[Row any, ID any](cacheKey string, filter Row, pick func(Row) ID) ([]ID, error) {
	return cache.GetFromCacheOrLoad(context.Background(), cacheKey, cache.CacheTTLFederation, func(ctx context.Context) ([]ID, error) {
		var rows []Row
		if err := db.GetRecordsContext(ctx, &rows, filter); err != nil {
			return nil, err
		}
		ids := make([]ID, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, pick(row))
		}
		return ids, nil
	})
}

func ListFedAdmins(fedID string) []int64 {
	return listCachedColumn(
		cache.CacheKey(cachePrefixFedAdmin, fedID),
		"ListFedAdmins",
		models.FederationAdmin{FedID: fedID},
		func(row models.FederationAdmin) int64 { return row.UserID },
	)
}

func PromoteFedAdmin(fedID string, userID int64) error {
	if IsFedOwner(fedID, userID) {
		return ErrOwnerIsAdmin
	}
	if IsFedAdmin(fedID, userID) {
		return ErrAlreadyAdmin
	}
	if err := user.EnsureUserInDb(userID, "", ""); err != nil {
		return err
	}
	err := db.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "fed_id"}, {Name: "user_id"}},
		DoNothing: true,
	}).Create(&models.FederationAdmin{FedID: fedID, UserID: userID}).Error
	if err != nil {
		log.Errorf("[Federations] PromoteFedAdmin: %v", err)
		return err
	}
	cache.DeleteCache(cache.CacheKey(cachePrefixFedAdmin, fedID))
	return nil
}

func DemoteFedAdmin(fedID string, userID int64) error {
	result := db.DB.Where("fed_id = ? AND user_id = ?", fedID, userID).Delete(&models.FederationAdmin{})
	if result.Error != nil {
		log.Errorf("[Federations] DemoteFedAdmin: %v", result.Error)
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	cache.DeleteCache(cache.CacheKey(cachePrefixFedAdmin, fedID))
	return nil
}

func ListFedsForAdmin(userID int64) []models.Federation {
	var owned []models.Federation
	if err := db.GetRecords(&owned, models.Federation{OwnerID: userID}); err != nil {
		log.Errorf("[Federations] ListFedsForAdmin owned: %v", err)
	}
	var adminRows []models.FederationAdmin
	if err := db.GetRecords(&adminRows, models.FederationAdmin{UserID: userID}); err != nil {
		log.Errorf("[Federations] ListFedsForAdmin admin: %v", err)
	}
	seen := make(map[string]struct{}, len(owned)+len(adminRows))
	out := make([]models.Federation, 0, len(owned)+len(adminRows))
	for _, fed := range owned {
		seen[fed.FedID] = struct{}{}
		out = append(out, fed)
	}
	for _, row := range adminRows {
		if _, ok := seen[row.FedID]; ok {
			continue
		}
		if fed := GetFed(row.FedID); fed != nil {
			out = append(out, *fed)
		}
	}
	return out
}

func updateFedField(fedID string, fields map[string]any) error {
	if GetFed(fedID) == nil {
		return gorm.ErrRecordNotFound
	}
	err := db.UpdateRecordWithZeroValues(
		&models.Federation{},
		models.Federation{FedID: fedID},
		fields,
	)
	if err != nil {
		log.Errorf("[Federations] updateFedField: %v", err)
		return err
	}
	invalidateFed(fedID)
	return nil
}

func SetRequireReason(fedID string, required bool) error {
	return updateFedField(fedID, map[string]any{"require_reason": required})
}

func SetNotifyOwner(fedID string, notify bool) error {
	return updateFedField(fedID, map[string]any{"notify_owner": notify})
}

func SetFedLogChat(fedID string, logChatID int64) error {
	return updateFedField(fedID, map[string]any{"log_chat_id": logChatID})
}

// ClearFedLogChat unsets the federation log only while it is still logChatID, so a log set in the
// meantime stays.
func ClearFedLogChat(fedID string, logChatID int64) error {
	err := db.DB.Model(&models.Federation{}).
		Where("fed_id = ? AND log_chat_id = ?", fedID, logChatID).
		Update("log_chat_id", 0).Error
	if err != nil {
		log.Errorf("[Federations] ClearFedLogChat: %v", err)
		return err
	}
	invalidateFed(fedID)
	return nil
}

func Fban(fedID string, userID, bannedBy int64, reason string) (*models.FederationBan, bool, error) {
	if GetFed(fedID) == nil {
		return nil, false, gorm.ErrRecordNotFound
	}
	if err := user.EnsureUserInDb(userID, "", ""); err != nil {
		return nil, false, err
	}
	reason = strings.TrimSpace(reason)
	existing := GetFedBan(fedID, userID)
	row := models.FederationBan{
		FedID:    fedID,
		UserID:   userID,
		Reason:   reason,
		BannedBy: bannedBy,
		// Only a new row is tracked: an older ban keeps its value, having no records of where
		// it already banned.
		Tracked: true,
	}
	err := db.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "fed_id"}, {Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"reason", "banned_by", "updated_at"}),
	}).Create(&row).Error
	if err != nil {
		log.Errorf("[Federations] Fban: %v", err)
		return nil, false, err
	}
	invalidateBan(fedID, userID)
	created := existing == nil
	return &row, created, nil
}

// Unfban removes the ban and reports whether the removed ban was tracked.
func Unfban(fedID string, userID int64) (tracked bool, err error) {
	var removed []models.FederationBan
	result := db.DB.Clauses(clause.Returning{Columns: []clause.Column{{Name: "tracked"}}}).
		Where("fed_id = ? AND user_id = ?", fedID, userID).Delete(&removed)
	if result.Error != nil {
		log.Errorf("[Federations] Unfban: %v", result.Error)
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		return false, gorm.ErrRecordNotFound
	}
	invalidateBan(fedID, userID)
	return len(removed) > 0 && removed[0].Tracked, nil
}

// RecordBanChat records that the federation's ban banned the user in the chat.
func RecordBanChat(fedID string, chatID, userID int64) error {
	return recordBanChat(db.DB, fedID, chatID, userID)
}

func recordBanChat(tx *gorm.DB, fedID string, chatID, userID int64) error {
	return tx.Clauses(clause.OnConflict{DoNothing: true}).
		Create(&models.FederationBanChat{FedID: fedID, ChatID: chatID, UserID: userID}).Error
}

// ListBanChats returns the chats where the federation's ban is recorded to have banned the user.
func ListBanChats(fedID string, userID int64) ([]int64, error) {
	var ids []int64
	err := db.DB.Model(&models.FederationBanChat{}).
		Where("fed_id = ? AND user_id = ?", fedID, userID).Pluck("chat_id", &ids).Error
	return ids, err
}

// DeleteBanChat forgets one record.
func DeleteBanChat(fedID string, chatID, userID int64) error {
	return db.DB.Where("fed_id = ? AND chat_id = ? AND user_id = ?", fedID, chatID, userID).
		Delete(&models.FederationBanChat{}).Error
}

// ForgetBanChats drops every federation's record of the user in the chat: they are not banned there.
func ForgetBanChats(chatID, userID int64) error {
	return db.DB.Where("user_id = ? AND chat_id = ?", userID, chatID).Delete(&models.FederationBanChat{}).Error
}

// MoveBanChat hands a record to the federation whose ban keeps the user out of the chat.
func MoveBanChat(fromFedID, toFedID string, chatID, userID int64) error {
	if fromFedID == toFedID {
		return nil
	}
	return db.DB.Transaction(func(tx *gorm.DB) error {
		if err := recordBanChat(tx, toFedID, chatID, userID); err != nil {
			return err
		}
		return tx.Where("fed_id = ? AND chat_id = ? AND user_id = ?", fromFedID, chatID, userID).
			Delete(&models.FederationBanChat{}).Error
	})
}

func GetFedBan(fedID string, userID int64) *models.FederationBan {
	return GetFedBanContext(context.Background(), fedID, userID)
}

func GetFedBanContext(ctx context.Context, fedID string, userID int64) *models.FederationBan {
	ban, err := loadFedBan(ctx, fedID, userID)
	if err != nil {
		log.Errorf("[Federations] GetFedBan: %v", err)
		return nil
	}
	return ban
}

// loadFedBan is GetFedBanContext that tells a failed read apart from "not banned".
func loadFedBan(ctx context.Context, fedID string, userID int64) (*models.FederationBan, error) {
	result, err := cache.GetFromCacheOrLoad(ctx,
		cache.CacheKey(cachePrefixFedBan, fedID, userID),
		cache.CacheTTLFederation,
		func(ctx context.Context) (models.FederationBan, error) {
			var row models.FederationBan
			err := db.GetRecordContext(ctx, &row, models.FederationBan{FedID: fedID, UserID: userID})
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return models.FederationBan{UserID: missingBanUserID}, nil
			}
			if err != nil {
				return models.FederationBan{}, err
			}
			return row, nil
		},
	)
	if err != nil {
		return nil, err
	}
	if result.UserID == missingBanUserID {
		return nil, nil
	}
	return &result, nil
}

// FindBanInFedTree returns the ban of the user in fedID or in a federation it subscribes to,
// with the federation that owns it. An error means a part of the tree could not be read, which
// is not "not banned"; a ban found before the failure is returned without one.
func FindBanInFedTree(fedID string, userID int64) (*models.FederationBan, string, error) {
	ctx := context.Background()
	ban, err := loadFedBan(ctx, fedID, userID)
	if ban != nil {
		return ban, fedID, nil
	}
	if err != nil {
		return nil, "", err
	}
	subs, err := LoadSubscribedFedIDs(fedID)
	if err != nil {
		return nil, "", err
	}
	for _, subID := range subs {
		ban, subErr := loadFedBan(ctx, subID, userID)
		if ban != nil {
			return ban, subID, nil
		}
		if subErr != nil {
			err = subErr
		}
	}
	return nil, "", err
}

func ListFedBans(fedID string) ([]models.FederationBan, error) {
	var rows []models.FederationBan
	if err := db.GetRecords(&rows, models.FederationBan{FedID: fedID}); err != nil {
		log.Errorf("[Federations] ListFedBans: %v", err)
		return nil, err
	}
	return rows, nil
}

func ListUserFedBans(userID int64) ([]models.FederationBan, error) {
	var rows []models.FederationBan
	if err := db.GetRecords(&rows, models.FederationBan{UserID: userID}); err != nil {
		log.Errorf("[Federations] ListUserFedBans: %v", err)
		return nil, err
	}
	return rows, nil
}

func SubscribeFed(subscriberFedID, targetFedID string) error {
	if subscriberFedID == targetFedID {
		return ErrSubSelf
	}
	if GetFed(subscriberFedID) == nil || GetFed(targetFedID) == nil {
		return gorm.ErrRecordNotFound
	}
	subs := ListSubscribedFedIDs(subscriberFedID)
	for _, id := range subs {
		if id == targetFedID {
			return ErrAlreadySub
		}
	}
	if len(subs) >= maxFedSubs {
		return ErrSubLimit
	}
	err := db.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "fed_id"}, {Name: "subscribed_fed_id"}},
		DoNothing: true,
	}).Create(&models.FederationSub{FedID: subscriberFedID, SubscribedFedID: targetFedID}).Error
	if err != nil {
		log.Errorf("[Federations] SubscribeFed: %v", err)
		return err
	}
	cache.DeleteCache(cache.CacheKey(cachePrefixFedSubs, subscriberFedID))
	return nil
}

func UnsubscribeFed(subscriberFedID, targetFedID string) error {
	result := db.DB.Where("fed_id = ? AND subscribed_fed_id = ?", subscriberFedID, targetFedID).
		Delete(&models.FederationSub{})
	if result.Error != nil {
		log.Errorf("[Federations] UnsubscribeFed: %v", result.Error)
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	cache.DeleteCache(cache.CacheKey(cachePrefixFedSubs, subscriberFedID))
	return nil
}

func ListSubscribedFedIDs(subscriberFedID string) []string {
	ids, err := LoadSubscribedFedIDs(subscriberFedID)
	if err != nil {
		log.Errorf("[Federations] ListSubscribedFedIDs: %v", err)
		return nil
	}
	return ids
}

// LoadSubscribedFedIDs is ListSubscribedFedIDs with a failed read reported.
func LoadSubscribedFedIDs(subscriberFedID string) ([]string, error) {
	return loadCachedColumn(
		cache.CacheKey(cachePrefixFedSubs, subscriberFedID),
		models.FederationSub{FedID: subscriberFedID},
		func(row models.FederationSub) string { return row.SubscribedFedID },
	)
}

func ChatsContainingUser(userID int64, chatIDs []int64) []int64 {
	if len(chatIDs) == 0 {
		return nil
	}
	var rows []models.Chat
	if err := db.DB.Model(&models.Chat{}).Select("chat_id, users").Where("chat_id IN ?", chatIDs).Find(&rows).Error; err != nil {
		log.Errorf("[Federations] ChatsContainingUser: %v", err)
		return nil
	}
	out := make([]int64, 0)
	for _, chat := range rows {
		for _, member := range chat.Users {
			if member == userID {
				out = append(out, chat.ChatId)
				break
			}
		}
	}
	return out
}

// importRows returns the bans an import of the given rows writes: a row without a positive
// user ID is dropped, a user named more than once keeps the last row naming them (what a
// row-by-row import left), reasons are trimmed, and the result is ordered by user ID, so two
// imports running at once take their row locks in the same order.
func importRows(bans []models.FederationBan) []models.FederationBan {
	last := make(map[int64]int, len(bans))
	for i := range bans {
		if bans[i].UserID > 0 {
			last[bans[i].UserID] = i
		}
	}
	rows := make([]models.FederationBan, 0, len(last))
	for userID, i := range last {
		rows = append(rows, models.FederationBan{
			UserID:   userID,
			Reason:   strings.TrimSpace(bans[i].Reason),
			BannedBy: bans[i].BannedBy,
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].UserID < rows[j].UserID })
	return rows
}

// ImportBans writes the bans of importRows(bans) into the federation and returns how many it
// wrote. More than MaxImportBans of them returns ErrImportTooLarge before any write. The
// import is one transaction bounded by importTimeout: the users the bans name get a bare row
// where they have none (federation_bans.user_id references users), then the bans are
// upserted as Fban upserts one, both importBatchSize rows to a statement. An error rolls all
// of it back and reports zero rows. The ban and user cache entries are dropped only after the
// commit.
func ImportBans(fedID string, bans []models.FederationBan) (int, error) {
	if GetFed(fedID) == nil {
		return 0, gorm.ErrRecordNotFound
	}
	rows := importRows(bans)
	if len(rows) > MaxImportBans {
		return 0, ErrImportTooLarge
	}
	if len(rows) == 0 {
		return 0, nil
	}
	users := make([]models.User, len(rows))
	for i := range rows {
		rows[i].FedID = fedID
		rows[i].Tracked = true
		users[i] = models.User{UserId: rows[i].UserID}
	}
	ctx, cancel := context.WithTimeout(context.Background(), importTimeout)
	defer cancel()
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}},
			DoNothing: true,
		}).CreateInBatches(&users, importBatchSize).Error; err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "fed_id"}, {Name: "user_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"reason", "banned_by", "updated_at"}),
		}).CreateInBatches(&rows, importBatchSize).Error
	})
	if err != nil {
		log.Errorf("[Federations] ImportBans into %s: %v", fedID, err)
		return 0, err
	}
	for i := range rows {
		invalidateBan(fedID, rows[i].UserID)
		// The same key user.EnsureUserInDb drops: it may hold a cached "no such user".
		cache.DeleteCache(cache.CacheKey("user", rows[i].UserID))
	}
	return len(rows), nil
}
