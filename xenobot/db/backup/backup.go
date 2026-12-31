package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	dbcache "github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/filters"
	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/groupplan"
	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberactivity"
	"github.com/uasneppy/Xenobot-72/xenobot/db/milestones"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reactions"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reminder"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reportcards"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reports"
	"github.com/uasneppy/Xenobot-72/xenobot/db/slang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/content"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/wordmatch"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// moduleExporters maps each backup module to its export function. A table keeps
// ExportModuleData flat as modules are added (gocyclo counts every switch case).
var moduleExporters = map[string]func(chatID int64) (interface{}, error){
	BackupModuleAdmin:       exporter(exportAdminData),
	BackupModuleAntiflood:   exporter(exportAntifloodData),
	BackupModuleAntiraid:    exporter(exportAntiraidData),
	BackupModuleApprovals:   exporter(exportApprovalsData),
	BackupModuleBlacklists:  exporter(exportBlacklistsData),
	BackupModuleCaptcha:     exporter(exportCaptchaData),
	BackupModuleConnections: exporter(exportConnectionsData),
	BackupModuleDisabling:   exporter(exportDisablingData),
	BackupModuleFilters:     exporter(exportFiltersData),
	BackupModuleGreetings:   exporter(exportGreetingsData),
	BackupModuleLocks:       exporter(exportLocksData),
	BackupModuleNotes:       exporter(exportNotesData),
	BackupModulePins:        exporter(exportPinsData),
	BackupModuleReactions:   exporter(exportReactionsData),
	BackupModuleReports:     exporter(exportReportsData),
	BackupModuleRules:       exporter(exportRulesData),
	BackupModuleWarns:       exporter(exportWarnsData),
	BackupModuleFederations: exporter(exportFederationsData),
	BackupModuleLogChannels: exporter(exportLogChannelsData),
	BackupModuleMessages:    exporter(exportMessagesData),
	BackupModulePresence:    exporter(exportPresenceData),
	BackupModuleLorebook:    exporter(exportLorebookData),
	BackupModuleNewcomers:   exporter(exportNewcomersData),
}

// exporter adapts a typed export function to the moduleExporters signature.
func exporter[T any](export func(int64) (T, error)) func(int64) (interface{}, error) {
	return func(chatID int64) (interface{}, error) { return export(chatID) }
}

func ExportModuleData(chatID int64, module string) (interface{}, error) {
	export, ok := moduleExporters[module]
	if !ok {
		return nil, fmt.Errorf("unknown module: %s", module)
	}
	return export(chatID)
}

func withBackupTx(fn func(tx *gorm.DB) ([]string, error)) error {
	database, err := backupDB()
	if err != nil {
		return err
	}
	var keys []string
	if err := database.Transaction(func(tx *gorm.DB) error {
		var err error
		keys, err = fn(tx)
		return err
	}); err != nil {
		return err
	}
	invalidate(keys...)
	return nil
}

func ImportModuleData(chatID int64, module string, data interface{}) error {
	return withBackupTx(func(tx *gorm.DB) ([]string, error) {
		return importModuleData(tx, chatID, module, data, false, &ImportReport{})
	})
}

// ImportReport is what an import left out on purpose: Skipped counts the filters, blacklist words,
// notes and custom event messages that would not pass the checks the commands/editor make (a keyword
// or word too broad or too long, a note name that could never be fetched, a button link that is not
// http or https, an unknown event/destination, disallowed media, over-limit text/caption, or a repeat
// after lower-casing), LogChannelSkipped says the log channel categories were not imported because
// the target has no log channel, and ArchiveChannelSkipped says Highlights Archive stayed off because
// the target has no /setarchive destination.
type ImportReport struct {
	Skipped               int
	LogChannelSkipped     bool
	ArchiveChannelSkipped bool
}

func ClearModuleData(chatID int64, module string) error {
	return withBackupTx(func(tx *gorm.DB) ([]string, error) {
		return clearModuleData(tx, chatID, module)
	})
}

func ExportChatData(chatID int64, chatName string, exportedBy int64, modules []string) (*BackupFormat, error) {
	modules, err := checkedModules(modules)
	if err != nil {
		return nil, err
	}

	backup := NewBackupFormat(chatID, chatName, exportedBy, modules)
	for _, module := range modules {
		data, err := ExportModuleData(chatID, module)
		if err != nil {
			return nil, fmt.Errorf("failed to export module %s: %w", module, err)
		}
		backup.Data[module] = data
	}
	return backup, nil
}

func ImportChatData(chatID int64, backup *BackupFormat, modules []string) error {
	_, err := ImportChatDataReport(chatID, backup, modules)
	return err
}

// ImportChatDataReport imports like ImportChatData and also returns what the import left out on purpose.
func ImportChatDataReport(chatID int64, backup *BackupFormat, modules []string) (ImportReport, error) {
	var report ImportReport
	if err := importChatData(chatID, backup, modules, &report); err != nil {
		return ImportReport{}, err
	}
	return report, nil
}

func importChatData(chatID int64, backup *BackupFormat, modules []string, report *ImportReport) error {
	if backup == nil {
		return fmt.Errorf("invalid backup: backup cannot be nil")
	}
	if err := backup.Validate(); err != nil {
		return fmt.Errorf("invalid backup: %w", err)
	}
	if !backup.IsCompatibleVersion() {
		return fmt.Errorf("unsupported backup version %q", backup.Version)
	}
	if len(modules) == 0 {
		modules = backup.Modules
	}
	for _, module := range modules {
		if !IsValidModule(module) {
			return fmt.Errorf("unknown module: %s", module)
		}
		if _, ok := backup.Data[module]; !ok {
			return fmt.Errorf("missing data for module: %s", module)
		}
	}

	return tellLogChannel(chatID, modules, withBackupTx(func(tx *gorm.DB) ([]string, error) {
		var keys []string
		for _, module := range modules {
			data := backup.Data[module]
			moduleKeys, err := importModuleData(tx, chatID, module, data, backup.Version == legacyFormatVersion, report)
			if err != nil {
				return nil, fmt.Errorf("failed to import module %s: %w", module, err)
			}
			keys = append(keys, moduleKeys...)
		}
		return keys, nil
	}))
}

func ClearChatData(chatID int64, modules []string) error {
	modules, err := checkedModules(modules)
	if err != nil {
		return err
	}
	return tellLogChannel(chatID, modules, withBackupTx(func(tx *gorm.DB) ([]string, error) {
		var keys []string
		for _, module := range modules {
			moduleKeys, err := clearModuleData(tx, chatID, module)
			if err != nil {
				return nil, fmt.Errorf("failed to clear module %s: %w", module, err)
			}
			keys = append(keys, moduleKeys...)
		}
		return keys, nil
	}))
}

// tellLogChannel lets the log drop what it no longer takes, after a write of its categories went through.
func tellLogChannel(chatID int64, modules []string, err error) error {
	if err == nil && slices.Contains(modules, BackupModuleLogChannels) {
		logchannels.TurnedOff(chatID)
	}
	return err
}

func checkedModules(modules []string) ([]string, error) {
	if len(modules) == 0 {
		return AllExportableModules(), nil
	}
	for _, module := range modules {
		if !IsValidModule(module) {
			return nil, fmt.Errorf("unknown module: %s", module)
		}
	}
	return modules, nil
}

func backupDB() (*gorm.DB, error) {
	if db.DB == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	return db.DB, nil
}

func findChatSetting[T any](chatID int64) (*T, error) {
	database, err := backupDB()
	if err != nil {
		return nil, err
	}
	var setting T
	err = database.Where("chat_id = ?", chatID).Take(&setting).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &setting, nil
}

func findChatRows[T any](chatID int64) ([]T, error) {
	database, err := backupDB()
	if err != nil {
		return nil, err
	}
	var rows []T
	if err := database.Where("chat_id = ?", chatID).Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func replaceChatSetting[T any](tx *gorm.DB, chatID int64, setting *T) error {
	if err := tx.Where("chat_id = ?", chatID).Delete(new(T)).Error; err != nil {
		return err
	}
	if setting == nil {
		return nil
	}
	var desired T
	raw, err := json.Marshal(setting)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &desired); err != nil {
		return err
	}
	stmt := &gorm.Statement{DB: tx}
	if err := stmt.Parse(&desired); err != nil {
		return err
	}
	m := make(map[string]interface{}, len(stmt.Schema.Fields))
	rv := reflect.ValueOf(&desired).Elem()
	for _, field := range stmt.Schema.Fields {
		if field.Name == "ID" || field.DBName == "created_at" {
			continue
		}
		val, _ := field.ValueOf(context.Background(), rv)
		m[field.DBName] = val
	}
	return tx.Model(new(T)).Create(m).Error
}

func replaceChatRows[T any](tx *gorm.DB, chatID int64, rows []T) error {
	if err := tx.Where("chat_id = ?", chatID).Delete(new(T)).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	var desired []T
	raw, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &desired); err != nil {
		return err
	}
	maps := make([]map[string]interface{}, len(desired))
	for i := range desired {
		stmt := &gorm.Statement{DB: tx}
		if err := stmt.Parse(&desired[i]); err != nil {
			return err
		}
		m := make(map[string]interface{}, len(stmt.Schema.Fields))
		rv := reflect.ValueOf(&desired[i]).Elem()
		for _, field := range stmt.Schema.Fields {
			if field.Name == "ID" || field.DBName == "created_at" {
				continue
			}
			val, _ := field.ValueOf(context.Background(), rv)
			m[field.DBName] = val
		}
		maps[i] = m
	}
	return tx.Model(new(T)).Create(&maps).Error
}

func decodeModuleData(data interface{}, module string, target interface{}) error {
	if _, ok := data.(map[string]interface{}); !ok {
		return fmt.Errorf("invalid %s data format", module)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("invalid %s data format: %w", module, err)
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return fmt.Errorf("failed to parse %s data: %w", module, err)
	}
	return nil
}

func invalidate(keys ...string) {
	for _, key := range keys {
		dbcache.DeleteCache(key)
	}
}

func cacheKey(module string, chatID int64) string {
	return dbcache.CacheKey(module, chatID)
}

func exportAdminData(chatID int64) (*AdminBackup, error) {
	adminSettings, err := findChatSetting[models.AdminSettings](chatID)
	if err != nil {
		return nil, fmt.Errorf("get admin settings: %w", err)
	}
	antifloodSettings, err := findChatSetting[models.AntifloodSettings](chatID)
	if err != nil {
		return nil, fmt.Errorf("get antiflood settings: %w", err)
	}
	captchaSettings, err := findChatSetting[models.CaptchaSettings](chatID)
	if err != nil {
		return nil, fmt.Errorf("get captcha settings: %w", err)
	}
	connectionSettings, err := findChatSetting[models.ConnectionChatSettings](chatID)
	if err != nil {
		return nil, fmt.Errorf("get connection settings: %w", err)
	}
	blacklistEntries, err := findChatRows[models.BlacklistSettings](chatID)
	if err != nil {
		return nil, fmt.Errorf("get blacklist settings: %w", err)
	}

	result := &AdminBackup{
		AdminSettings:      adminSettings,
		AntifloodSettings:  antifloodSettings,
		CaptchaSettings:    captchaSettings,
		ConnectionSettings: connectionSettings,
	}
	if len(blacklistEntries) > 0 {
		result.BlacklistMode = blacklistEntries[0].Action
	}
	return result, nil
}

func exportAntifloodData(chatID int64) (*AntifloodBackup, error) {
	settings, err := findChatSetting[models.AntifloodSettings](chatID)
	return &AntifloodBackup{Settings: settings}, err
}

func exportAntiraidData(chatID int64) (*AntiraidBackup, error) {
	settings, err := findChatSetting[models.AntiRaidSettings](chatID)
	return &AntiraidBackup{Settings: settings}, err
}

func exportApprovalsData(chatID int64) (*ApprovalsBackup, error) {
	users, err := findChatRows[models.ApprovedUsers](chatID)
	return &ApprovalsBackup{ApprovedUsers: users}, err
}

func exportBlacklistsData(chatID int64) (*BlacklistsBackup, error) {
	entries, err := findChatRows[models.BlacklistSettings](chatID)
	if err != nil {
		return nil, err
	}
	options, err := findChatSetting[models.ChatFilterOptions](chatID)
	if err != nil {
		return nil, err
	}
	result := &BlacklistsBackup{Entries: entries, CatchDisguised: options != nil && options.CatchDisguised}
	if len(entries) > 0 {
		result.BlacklistMode = entries[0].Action
	}
	return result, nil
}

func exportCaptchaData(chatID int64) (*CaptchaBackup, error) {
	settings, err := findChatSetting[models.CaptchaSettings](chatID)
	return &CaptchaBackup{Settings: settings}, err
}

func exportConnectionsData(chatID int64) (*ConnectionsBackup, error) {
	settings, err := findChatSetting[models.ConnectionChatSettings](chatID)
	return &ConnectionsBackup{Settings: settings}, err
}

func exportDisablingData(chatID int64) (*DisablingBackup, error) {
	settings, err := findChatSetting[models.DisableChatSettings](chatID)
	if err != nil {
		return nil, err
	}
	commands, err := findChatRows[models.DisableSettings](chatID)
	if err != nil {
		return nil, err
	}
	return &DisablingBackup{ChatSettings: settings, Commands: commands}, nil
}

func exportFiltersData(chatID int64) (*FiltersBackup, error) {
	rows, err := findChatRows[models.ChatFilters](chatID)
	return &FiltersBackup{Filters: rows}, err
}

func exportGreetingsData(chatID int64) (*GreetingsBackup, error) {
	settings, err := findChatSetting[models.GreetingSettings](chatID)
	dropGreetingMessageIDs(settings)
	return &GreetingsBackup{Settings: settings}, err
}

// dropGreetingMessageIDs clears the IDs of the last welcome and goodbye. They name messages of the group
// the settings come from, so an export leaves them out and an import never stores them: "Delete last" in
// another group would otherwise delete a message of its own that happens to carry that ID.
func dropGreetingMessageIDs(settings *models.GreetingSettings) {
	if settings == nil {
		return
	}
	if settings.WelcomeSettings != nil {
		settings.WelcomeSettings.LastMsgId = 0
	}
	if settings.GoodbyeSettings != nil {
		settings.GoodbyeSettings.LastMsgId = 0
	}
}

func exportLocksData(chatID int64) (*LocksBackup, error) {
	rows, err := findChatRows[models.LockSettings](chatID)
	return &LocksBackup{Locks: rows}, err
}

func exportNotesData(chatID int64) (*NotesBackup, error) {
	settings, err := findChatSetting[models.NotesSettings](chatID)
	if err != nil {
		return nil, err
	}
	rows, err := findChatRows[models.Notes](chatID)
	if err != nil {
		return nil, err
	}
	return &NotesBackup{Settings: settings, Notes: rows}, nil
}

func exportPinsData(chatID int64) (*PinsBackup, error) {
	settings, err := findChatSetting[models.PinSettings](chatID)
	return &PinsBackup{Settings: settings}, err
}

func exportReactionsData(chatID int64) (*ReactionsBackup, error) {
	rows, err := findChatRows[models.Reactions](chatID)
	return &ReactionsBackup{Reactions: rows}, err
}

func exportReportsData(chatID int64) (*ReportsBackup, error) {
	settings, err := findChatSetting[models.ReportChatSettings](chatID)
	// The default ping threshold is left out, so a group that changes nothing keeps the export it had.
	if settings != nil && settings.PingAfter == reports.DefaultPingAfter {
		settings.PingAfter = 0
	}
	return &ReportsBackup{Settings: settings}, err
}

func exportRulesData(chatID int64) (*RulesBackup, error) {
	settings, err := findChatSetting[models.RulesSettings](chatID)
	return &RulesBackup{Settings: settings}, err
}

func exportWarnsData(chatID int64) (*WarnsBackup, error) {
	settings, err := findChatSetting[models.WarnSettings](chatID)
	if err != nil {
		return nil, err
	}
	rows, err := findChatRows[models.Warns](chatID)
	if err != nil {
		return nil, err
	}
	expiryDays := 0
	if settings != nil {
		expiryDays = settings.ExpiryDays
	}
	return &WarnsBackup{WarnSettings: settings, Warns: exportedWarns(rows, expiryDays, time.Now())}, nil
}

// exportedWarns is what the warns export carries of the members' rows. With expiry off every row
// is exported as stored, without its times: they decide nothing while every warn counts, and a group
// that sets no expiry keeps the export it had before warn times existed. With expiry on each row
// carries only what counts (Counted with the group's expiry and the current time), so the group that
// imports it counts what the source counted; a member with no counted warn is left out, and the times
// travel only when the row stores one per warn (otherwise the importer dates the warns itself).
func exportedWarns(rows []models.Warns, expiryDays int, now time.Time) []models.Warns {
	out := make([]models.Warns, 0, len(rows))
	for _, row := range rows {
		if expiryDays <= 0 {
			row.WarnTimes = nil
			out = append(out, row)
			continue
		}
		complete := len(row.WarnTimes) == row.NumWarns
		count, reasons, times := row.Counted(expiryDays, now)
		if count == 0 {
			continue
		}
		row.NumWarns, row.Reasons, row.WarnTimes = count, models.StringArray(reasons), nil
		if complete {
			row.WarnTimes = models.Int64Array(times)
		}
		out = append(out, row)
	}
	return out
}

func exportFederationsData(chatID int64) (*FederationsBackup, error) {
	row, err := findChatSetting[models.FederationChat](chatID)
	if err != nil {
		return nil, err
	}
	return &FederationsBackup{Membership: row}, nil
}

func exportLogChannelsData(chatID int64) (*LogChannelsBackup, error) {
	settings, err := findChatSetting[models.LogChannel](chatID)
	if err != nil {
		return nil, err
	}
	return &LogChannelsBackup{Settings: settings}, nil
}

func exportMessagesData(chatID int64) (*MessagesBackup, error) {
	database, err := backupDB()
	if err != nil {
		return nil, err
	}
	var rows []models.ChatEventMessage
	if err := database.Where("chat_id = ?", chatID).
		Order("event ASC, dest ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	opts, err := findChatSetting[models.ChatEventMessageOptions](chatID)
	if err != nil {
		return nil, err
	}
	return &MessagesBackup{Messages: rows, Options: opts}, nil
}

func importModuleData(tx *gorm.DB, chatID int64, module string, data interface{}, preserveLegacyOmissions bool, report *ImportReport) ([]string, error) {
	if err := ensureBackupChat(tx, chatID); err != nil {
		return nil, err
	}
	if keys, ok, err := importListModule(tx, chatID, module, data, preserveLegacyOmissions, report); ok {
		return keys, err
	}
	switch module {
	case BackupModuleAdmin:
		return importAdmin(tx, chatID, data)
	case BackupModuleAntiflood:
		return importAntiflood(tx, chatID, data)
	case BackupModuleAntiraid:
		return importAntiraid(tx, chatID, data)
	case BackupModuleApprovals:
		return importApprovals(tx, chatID, data, report)
	case BackupModuleCaptcha:
		return importCaptcha(tx, chatID, data)
	case BackupModuleConnections:
		return importConnections(tx, chatID, data)
	case BackupModuleDisabling:
		return importDisabling(tx, chatID, data, report)
	case BackupModuleGreetings:
		return importGreetings(tx, chatID, data)
	case BackupModuleLocks:
		return importLocks(tx, chatID, data, report)
	case BackupModulePins:
		return importPins(tx, chatID, data)
	case BackupModuleReactions:
		return importReactions(tx, chatID, data, report)
	case BackupModuleReports:
		return importReports(tx, chatID, data)
	case BackupModuleRules:
		return importRules(tx, chatID, data)
	case BackupModuleFederations:
		return importFederations(tx, chatID, data)
	default:
		return nil, fmt.Errorf("unknown module: %s", module)
	}
}

// importListModule imports the modules whose import takes the report or the legacy flag
// (the list modules, warns, log channel and custom messages). ok is false for every other module.
func importListModule(tx *gorm.DB, chatID int64, module string, data interface{}, preserveLegacyOmissions bool, report *ImportReport) (keys []string, ok bool, err error) {
	switch module {
	case BackupModuleBlacklists:
		keys, err = importBlacklists(tx, chatID, data, report)
	case BackupModuleFilters:
		keys, err = importFilters(tx, chatID, data, report)
	case BackupModuleNotes:
		keys, err = importNotes(tx, chatID, data, preserveLegacyOmissions, report)
	case BackupModuleWarns:
		keys, err = importWarns(tx, chatID, data, preserveLegacyOmissions)
	case BackupModuleLogChannels:
		keys, err = importLogChannels(tx, chatID, data, report)
	case BackupModuleMessages:
		keys, err = importMessages(tx, chatID, data, report)
	case BackupModulePresence:
		keys, err = importPresence(tx, chatID, data, report)
	case BackupModuleLorebook:
		keys, err = importLorebook(tx, chatID, data, report)
	case BackupModuleNewcomers:
		keys, err = importNewcomers(tx, chatID, data)
	default:
		return nil, false, nil
	}
	return keys, true, err
}

// adminBlacklistModes are the blacklist actions the admin module's legacy mode may set on every
// word: the plain actions, which need no duration.
var adminBlacklistModes = map[string]bool{"warn": true, "mute": true, "kick": true, "ban": true, "none": true}

func importAdmin(tx *gorm.DB, chatID int64, payload interface{}) ([]string, error) {
	var data AdminBackup
	if err := decodeModuleData(payload, BackupModuleAdmin, &data); err != nil {
		return nil, err
	}
	if data.AdminSettings != nil {
		data.AdminSettings.ChatId = chatID
	}
	if data.AntifloodSettings != nil {
		data.AntifloodSettings.ChatId = chatID
		sanitizeImportedAntiflood(data.AntifloodSettings)
	}
	if data.CaptchaSettings != nil {
		data.CaptchaSettings.ChatID = chatID
	}
	if data.ConnectionSettings != nil {
		data.ConnectionSettings.ChatId = chatID
	}

	if err := replaceChatSetting(tx, chatID, data.AdminSettings); err != nil {
		return nil, fmt.Errorf("restore admin settings: %w", err)
	}
	if err := replaceChatSetting(tx, chatID, data.AntifloodSettings); err != nil {
		return nil, fmt.Errorf("restore antiflood settings: %w", err)
	}
	if err := replaceChatSetting(tx, chatID, data.CaptchaSettings); err != nil {
		return nil, fmt.Errorf("restore captcha settings: %w", err)
	}
	if err := replaceChatSetting(tx, chatID, data.ConnectionSettings); err != nil {
		return nil, fmt.Errorf("restore connection settings: %w", err)
	}
	// The admin module's blacklist mode is a legacy one-value summary of the words' actions. It is
	// applied only when it is a plain action, together with seconds 0 (DB-04): a timed mode carries no
	// duration here, and writing tmute or tban with 0 seconds would leave every word inert.
	if mode := strings.ToLower(strings.TrimSpace(data.BlacklistMode)); adminBlacklistModes[mode] {
		if err := tx.Model(&models.BlacklistSettings{}).
			Where("chat_id = ?", chatID).
			Updates(map[string]any{"action": mode, "action_secs": 0}).Error; err != nil {
			return nil, fmt.Errorf("restore blacklist mode: %w", err)
		}
	}
	return []string{
		cacheKey("antiflood", chatID),
		cacheKey("captcha_settings", chatID),
		cacheKey("blacklist", chatID),
	}, nil
}

func importAntiflood(tx *gorm.DB, chatID int64, payload interface{}) ([]string, error) {
	var data AntifloodBackup
	if err := decodeModuleData(payload, BackupModuleAntiflood, &data); err != nil {
		return nil, err
	}
	if data.Settings != nil {
		data.Settings.ChatId = chatID
		sanitizeImportedAntiflood(data.Settings)
	}
	if err := replaceChatSetting(tx, chatID, data.Settings); err != nil {
		return nil, err
	}
	return []string{cacheKey("antiflood", chatID)}, nil
}

func importAntiraid(tx *gorm.DB, chatID int64, payload interface{}) ([]string, error) {
	var data AntiraidBackup
	if err := decodeModuleData(payload, BackupModuleAntiraid, &data); err != nil {
		return nil, err
	}
	if data.Settings != nil {
		data.Settings.ChatID = chatID
		if data.Settings.RaidTime < 0 || data.Settings.RaidActionTime < 0 || data.Settings.AutoAntiRaidThreshold < 0 {
			return nil, fmt.Errorf("invalid antiraid settings")
		}
	}
	if err := replaceChatSetting(tx, chatID, data.Settings); err != nil {
		return nil, err
	}
	return []string{cacheKey("antiraid", chatID)}, nil
}

func importApprovals(tx *gorm.DB, chatID int64, payload interface{}, report *ImportReport) ([]string, error) {
	var data ApprovalsBackup
	if err := decodeModuleData(payload, BackupModuleApprovals, &data); err != nil {
		return nil, err
	}
	for i := range data.ApprovedUsers {
		if data.ApprovedUsers[i].UserID == 0 {
			return nil, fmt.Errorf("invalid approved user ID")
		}
		data.ApprovedUsers[i].ChatID = chatID
	}
	// A user listed twice would hit the unique key and abort the whole import (DB-06): keep the first.
	data.ApprovedUsers = keepValidEntries(data.ApprovedUsers, report, func(a *models.ApprovedUsers) (string, bool) {
		return strconv.FormatInt(a.UserID, 10), true
	})
	if err := replaceChatRows(tx, chatID, data.ApprovedUsers); err != nil {
		return nil, err
	}
	return []string{cacheKey("approvals", chatID)}, nil
}

func importBlacklists(tx *gorm.DB, chatID int64, payload interface{}, report *ImportReport) ([]string, error) {
	var data BlacklistsBackup
	if err := decodeModuleData(payload, BackupModuleBlacklists, &data); err != nil {
		return nil, err
	}
	if len(data.Entries) == 0 && data.Settings != nil {
		data.Entries = []models.BlacklistSettings{*data.Settings}
	}
	for i := range data.Entries {
		if data.Entries[i].Word == "" {
			return nil, fmt.Errorf("invalid empty blacklist word")
		}
		data.Entries[i].ChatId = chatID
		if data.Entries[i].Action == "" {
			data.Entries[i].Action = data.BlacklistMode
		}
		if data.Entries[i].Action == "" {
			data.Entries[i].Action = "warn"
		}
		sanitizeImportedBlacklist(&data.Entries[i])
	}
	data.Entries = keepValidEntries(data.Entries, report, func(e *models.BlacklistSettings) (string, bool) {
		e.Word = strings.ToLower(e.Word)
		return e.Word, validListKeyword(e.Word)
	})
	data.Entries = keepFirstEntries(data.Entries, blacklists.MaxWords, report)
	if err := replaceChatRows(tx, chatID, data.Entries); err != nil {
		return nil, err
	}
	var options *models.ChatFilterOptions
	if data.CatchDisguised {
		options = &models.ChatFilterOptions{ChatID: chatID, CatchDisguised: true, UpdatedAt: time.Now()}
	}
	if err := replaceChatSetting(tx, chatID, options); err != nil {
		return nil, fmt.Errorf("restore filter options: %w", err)
	}
	return []string{cacheKey("blacklist", chatID), cacheKey("filter_options", chatID)}, nil
}

func importCaptcha(tx *gorm.DB, chatID int64, payload interface{}) ([]string, error) {
	var data CaptchaBackup
	if err := decodeModuleData(payload, BackupModuleCaptcha, &data); err != nil {
		return nil, err
	}
	if data.Settings != nil {
		data.Settings.ChatID = chatID
	}
	if err := replaceChatSetting(tx, chatID, data.Settings); err != nil {
		return nil, err
	}
	return []string{cacheKey("captcha_settings", chatID)}, nil
}

func importConnections(tx *gorm.DB, chatID int64, payload interface{}) ([]string, error) {
	var data ConnectionsBackup
	if err := decodeModuleData(payload, BackupModuleConnections, &data); err != nil {
		return nil, err
	}
	if data.Settings != nil {
		data.Settings.ChatId = chatID
	}
	return nil, replaceChatSetting(tx, chatID, data.Settings)
}

func importDisabling(tx *gorm.DB, chatID int64, payload interface{}, report *ImportReport) ([]string, error) { //nolint:dupl // module-specific schema
	var data DisablingBackup
	if err := decodeModuleData(payload, BackupModuleDisabling, &data); err != nil {
		return nil, err
	}
	if data.ChatSettings != nil {
		data.ChatSettings.ChatId = chatID
	}
	for i := range data.Commands {
		if data.Commands[i].Command == "" {
			return nil, fmt.Errorf("invalid empty disabled command")
		}
		data.Commands[i].ChatId = chatID
	}
	// A command listed twice would hit the unique key and abort the whole import (DB-06): keep the first.
	data.Commands = keepValidEntries(data.Commands, report, func(c *models.DisableSettings) (string, bool) {
		return c.Command, true
	})
	if err := replaceChatSetting(tx, chatID, data.ChatSettings); err != nil {
		return nil, err
	}
	if err := replaceChatRows(tx, chatID, data.Commands); err != nil {
		return nil, err
	}
	return []string{cacheKey("disabled_cmds", chatID)}, nil
}

func importFilters(tx *gorm.DB, chatID int64, payload interface{}, report *ImportReport) ([]string, error) { //nolint:dupl // module-specific schema
	var data FiltersBackup
	if err := decodeModuleData(payload, BackupModuleFilters, &data); err != nil {
		return nil, err
	}
	for i := range data.Filters {
		if data.Filters[i].KeyWord == "" {
			return nil, fmt.Errorf("invalid empty filter keyword")
		}
		data.Filters[i].ChatId = chatID
	}
	data.Filters = keepValidEntries(data.Filters, report, func(f *models.ChatFilters) (string, bool) {
		f.KeyWord = strings.ToLower(f.KeyWord)
		return f.KeyWord, validListKeyword(f.KeyWord) && validButtonLinks(f.Buttons)
	})
	data.Filters = keepFirstEntries(data.Filters, filters.MaxFilters, report)
	if err := replaceChatRows(tx, chatID, data.Filters); err != nil {
		return nil, err
	}
	return []string{
		cacheKey("filter_list", chatID),
		cacheKey("filters_optimized", chatID),
	}, nil
}

func importGreetings(tx *gorm.DB, chatID int64, payload interface{}) ([]string, error) {
	var data GreetingsBackup
	if err := decodeModuleData(payload, BackupModuleGreetings, &data); err != nil {
		return nil, err
	}
	if data.Settings != nil {
		data.Settings.ChatID = chatID
		// replaceChatSetting writes SQL NULL for every column of a nil embedded block, which the NOT NULL
		// switch columns of migration 20261105120000 refuse (SQLSTATE 23502). An empty block writes the
		// zero values those NULLs always read as.
		if data.Settings.WelcomeSettings == nil {
			data.Settings.WelcomeSettings = &models.WelcomeSettings{}
		}
		if data.Settings.GoodbyeSettings == nil {
			data.Settings.GoodbyeSettings = &models.GoodbyeSettings{}
		}
		dropGreetingMessageIDs(data.Settings)
		// A button link the editor and the commands refuse is left out (DB-06).
		data.Settings.WelcomeSettings.Button = keepValidButtons(data.Settings.WelcomeSettings.Button)
		data.Settings.GoodbyeSettings.Button = keepValidButtons(data.Settings.GoodbyeSettings.Button)
	}
	if err := replaceChatSetting(tx, chatID, data.Settings); err != nil {
		return nil, err
	}
	return []string{cacheKey("greetings", chatID)}, nil
}

func importLocks(tx *gorm.DB, chatID int64, payload interface{}, report *ImportReport) ([]string, error) { //nolint:dupl // module-specific schema
	var data LocksBackup
	if err := decodeModuleData(payload, BackupModuleLocks, &data); err != nil {
		return nil, err
	}
	for i := range data.Locks {
		if data.Locks[i].LockType == "" {
			return nil, fmt.Errorf("invalid empty lock type")
		}
		data.Locks[i].ChatId = chatID
	}
	// A lock type listed twice would hit the unique key and abort the whole import (DB-06): keep the first.
	data.Locks = keepValidEntries(data.Locks, report, func(l *models.LockSettings) (string, bool) {
		return l.LockType, true
	})
	if err := replaceChatRows(tx, chatID, data.Locks); err != nil {
		return nil, err
	}
	return []string{cacheKey("lock", chatID), cacheKey("locks_map", chatID)}, nil
}

func importNotes(tx *gorm.DB, chatID int64, payload interface{}, preserveLegacyOmissions bool, report *ImportReport) ([]string, error) { //nolint:dupl // module-specific schema
	restoreSettings := !preserveLegacyOmissions || moduleFieldPresent(payload, "settings")
	var data NotesBackup
	if err := decodeModuleData(payload, BackupModuleNotes, &data); err != nil {
		return nil, err
	}
	if data.Settings != nil {
		data.Settings.ChatId = chatID
	}
	for i := range data.Notes {
		if data.Notes[i].NoteName == "" {
			return nil, fmt.Errorf("invalid empty note name")
		}
		data.Notes[i].ChatId = chatID
	}
	data.Notes = keepValidEntries(data.Notes, report, func(n *models.Notes) (string, bool) {
		n.NoteName = strings.ToLower(n.NoteName)
		return n.NoteName, !content.NoteNameInvalid(n.NoteName) && validButtonLinks(n.Buttons)
	})
	if restoreSettings {
		if err := replaceChatSetting(tx, chatID, data.Settings); err != nil {
			return nil, err
		}
	}
	if err := replaceChatRows(tx, chatID, data.Notes); err != nil {
		return nil, err
	}
	return []string{cacheKey("notes_settings", chatID), cacheKey("notes_list", chatID)}, nil
}

func importPins(tx *gorm.DB, chatID int64, payload interface{}) ([]string, error) {
	var data PinsBackup
	if err := decodeModuleData(payload, BackupModulePins, &data); err != nil {
		return nil, err
	}
	if data.Settings != nil {
		data.Settings.ChatId = chatID
	}
	return nil, replaceChatSetting(tx, chatID, data.Settings)
}

func importReactions(tx *gorm.DB, chatID int64, payload interface{}, report *ImportReport) ([]string, error) {
	var data ReactionsBackup
	if err := decodeModuleData(payload, BackupModuleReactions, &data); err != nil {
		return nil, err
	}
	for i := range data.Reactions {
		if data.Reactions[i].Keyword == "" || data.Reactions[i].Emoji == "" {
			return nil, fmt.Errorf("invalid reaction")
		}
		data.Reactions[i].ID = 0
		data.Reactions[i].ChatID = chatID
		if !reactions.ValidChancePct(int(data.Reactions[i].ChancePct)) {
			data.Reactions[i].ChancePct = reactions.DefaultChancePct
		}
		if !reactions.ValidCooldownSecs(data.Reactions[i].CooldownSecs) {
			data.Reactions[i].CooldownSecs = 0
		}
	}
	// The commands' limits (DB-06): the keyword lower-cased and at most reactions.MaxKeywordRunes code points,
	// an emoji Telegram takes as a reaction, one row per keyword (the first) and at most reactions.MaxPerChat.
	data.Reactions = keepValidEntries(data.Reactions, report, func(r *models.Reactions) (string, bool) {
		r.Keyword = strings.ToLower(strings.TrimSpace(r.Keyword))
		r.Emoji = reactions.NormaliseEmoji(r.Emoji)
		return r.Keyword, r.Keyword != "" &&
			utf8.RuneCountInString(r.Keyword) <= reactions.MaxKeywordRunes &&
			slices.Contains(reactions.SupportedEmoji, r.Emoji)
	})
	if len(data.Reactions) > reactions.MaxPerChat {
		report.Skipped += len(data.Reactions) - reactions.MaxPerChat
		data.Reactions = data.Reactions[:reactions.MaxPerChat]
	}
	if err := replaceChatRows(tx, chatID, data.Reactions); err != nil {
		return nil, err
	}
	return []string{
		cacheKey("reactions", chatID),
		cacheKey("reaction_rules", chatID),
	}, nil
}

func importReports(tx *gorm.DB, chatID int64, payload interface{}) ([]string, error) {
	var data ReportsBackup
	if err := decodeModuleData(payload, BackupModuleReports, &data); err != nil {
		return nil, err
	}
	if data.Settings != nil {
		data.Settings.ChatId = chatID
		data.Settings.Status = data.Settings.Enabled
		data.Settings.PingAfter = min(max(data.Settings.PingAfter, reports.DefaultPingAfter), reports.MaxPingAfter)
	}
	return nil, replaceChatSetting(tx, chatID, data.Settings)
}

func importRules(tx *gorm.DB, chatID int64, payload interface{}) ([]string, error) {
	var data RulesBackup
	if err := decodeModuleData(payload, BackupModuleRules, &data); err != nil {
		return nil, err
	}
	if data.Settings != nil {
		data.Settings.ChatId = chatID
		// A button link the editor and the commands refuse is left out (DB-06).
		data.Settings.Buttons = keepValidButtons(data.Settings.Buttons)
	}
	return nil, replaceChatSetting(tx, chatID, data.Settings)
}

func importWarns(tx *gorm.DB, chatID int64, payload interface{}, preserveLegacyOmissions bool) ([]string, error) {
	restoreWarns := !preserveLegacyOmissions || moduleFieldPresent(payload, "warns")
	var data WarnsBackup
	if err := decodeModuleData(payload, BackupModuleWarns, &data); err != nil {
		return nil, err
	}
	if data.WarnSettings != nil {
		data.WarnSettings.ChatId = chatID
		if data.WarnSettings.WarnLimit <= 0 {
			return nil, fmt.Errorf("invalid warn limit %d", data.WarnSettings.WarnLimit)
		}
		// /setwarnlimit and the Warnings page accept 1 to 100; a larger imported limit is stored as
		// 100 (DB-06).
		if data.WarnSettings.WarnLimit > maxImportedWarnLimit {
			data.WarnSettings.WarnLimit = maxImportedWarnLimit
		}
		// An export without a mode (the field is omitempty) or with an empty one is stored as mute,
		// the warn module's default: an empty mode applies nothing at the limit.
		if data.WarnSettings.WarnMode == "" {
			data.WarnSettings.WarnMode = "mute"
		}
		sanitizeImportedWarnSettings(data.WarnSettings)
	}
	now := time.Now()
	for i := range data.Warns {
		if data.Warns[i].UserId == 0 || data.Warns[i].NumWarns < 0 {
			return nil, fmt.Errorf("invalid warn record")
		}
		// No reader counts more than models.WarnCountMax warns of one member, and each read builds one
		// time per warn, so a larger imported count is stored as that number (review B2).
		data.Warns[i].NumWarns = min(data.Warns[i].NumWarns, models.WarnCountMax)
		data.Warns[i].ChatId = chatID
		sanitizeImportedWarnTimes(&data.Warns[i], now)
	}
	if len(data.Warns) > 0 {
		users := make([]models.User, len(data.Warns))
		for i := range data.Warns {
			users[i].UserId = data.Warns[i].UserId
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}},
			DoNothing: true,
		}).Create(&users).Error; err != nil {
			return nil, fmt.Errorf("ensure warned users: %w", err)
		}
	}

	var oldUserIDs []int64
	if restoreWarns {
		if err := tx.Model(&models.Warns{}).Where("chat_id = ?", chatID).Pluck("user_id", &oldUserIDs).Error; err != nil {
			return nil, err
		}
	}
	if err := replaceChatSetting(tx, chatID, data.WarnSettings); err != nil {
		return nil, err
	}
	if restoreWarns {
		if err := replaceChatRows(tx, chatID, data.Warns); err != nil {
			return nil, err
		}
	}

	keys := []string{cacheKey("warn_settings", chatID)}
	for _, userID := range oldUserIDs {
		keys = append(keys, dbcache.CacheKey("warns", userID, chatID))
	}
	if restoreWarns {
		for _, row := range data.Warns {
			keys = append(keys, dbcache.CacheKey("warns", row.UserId, chatID))
		}
	}
	return keys, nil
}

// timedPunishAction reports whether action is a timed punishment (tmute, tban), the only actions an
// imported duration is kept for.
func timedPunishAction(action string) bool {
	return strings.EqualFold(action, "tmute") || strings.EqualFold(action, "tban")
}

// sanitizeImportedWarnSettings stores 0 for an imported warn limit duration that is not a valid
// duration (models.PunishDurationValid) of a timed mode, and for a warn expiry outside 0 to
// models.WarnExpiryMaxDays (D-37). A file is never refused over them: a timed mode left with 0 is inert
// and an expiry of 0 is off, the safe readings.
func sanitizeImportedWarnSettings(s *models.WarnSettings) {
	if !timedPunishAction(s.WarnMode) || !models.PunishDurationValid(s.WarnModeSecs) {
		s.WarnModeSecs = 0
	}
	if s.ExpiryDays < 0 || s.ExpiryDays > models.WarnExpiryMaxDays {
		s.ExpiryDays = 0
	}
}

// sanitizeImportedAntiflood stores 0 for an imported flood action duration that is not a valid
// duration of a timed action, so a tampered value never reaches a restriction (D-37). It also stores
// an imported flood limit /setflood would refuse as the nearest one it accepts
// (models.ClampFloodLimit): the flood counter sizes its list of message IDs by the limit, so a huge
// one must never be stored.
func sanitizeImportedAntiflood(s *models.AntifloodSettings) {
	s.Limit = models.ClampFloodLimit(s.Limit)
	if !timedPunishAction(s.Action) || !models.PunishDurationValid(s.ActionSecs) {
		s.ActionSecs = 0
	}
}

// importedReasonMax is the most characters an imported blacklist reason may have; a longer one is
// dropped and the word gets the default reason.
const importedReasonMax = 500

// sanitizeImportedBlacklist stores 0 for an imported blacklist word's action duration that is not a
// valid duration of a timed action (D-37). A match mode no entry can have becomes a whole word, the
// meaning that deletes least, and an entry with a mode loses any stars and quotes; one without a mode, an
// old backup's, keeps its text and matches anywhere, as it did.
func sanitizeImportedBlacklist(e *models.BlacklistSettings) {
	if !timedPunishAction(e.Action) || !models.PunishDurationValid(e.ActionSecs) {
		e.ActionSecs = 0
	}
	if !wordmatch.ValidMode(e.MatchMode) {
		e.MatchMode = wordmatch.Whole
	}
	if e.MatchMode != wordmatch.Anywhere {
		e.Word = wordmatch.Parse(e.Word).Word
	}
	if utf8.RuneCountInString(e.Reason) > importedReasonMax {
		e.Reason = ""
	}
}

// sanitizeImportedWarnTimes keeps an imported member's warn times only when there is one per warn,
// each positive, non-decreasing and at most one minute after now (validImportedWarnTimes). Otherwise it
// drops them and dates the row at the import, so its warns are counted from now and a tampered time can
// neither expire a warn early nor keep one forever (D-37).
func sanitizeImportedWarnTimes(row *models.Warns, now time.Time) {
	if validImportedWarnTimes(row.WarnTimes, row.NumWarns, now) {
		return
	}
	row.WarnTimes = nil
	row.UpdatedAt = now
}

// validImportedWarnTimes is the import's check of a member's warn times; see sanitizeImportedWarnTimes.
func validImportedWarnTimes(times []int64, numWarns int, now time.Time) bool {
	if len(times) != numWarns {
		return false
	}
	latest := now.Add(time.Minute).Unix()
	var prev int64
	for _, t := range times {
		if t <= 0 || t < prev || t > latest {
			return false
		}
		prev = t
	}
	return true
}

func moduleFieldPresent(payload interface{}, field string) bool {
	raw, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return false
	}
	_, ok := fields[field]
	return ok
}

// moduleClearers maps each backup module to the function that resets its data,
// kept as a table for the same reason as moduleExporters.
var moduleClearers = map[string]func(tx *gorm.DB, chatID int64) ([]string, error){
	BackupModuleAdmin:       clearAdmin,
	BackupModuleAntiflood:   clearAntiflood,
	BackupModuleAntiraid:    clearAntiraid,
	BackupModuleApprovals:   clearApprovals,
	BackupModuleBlacklists:  clearBlacklists,
	BackupModuleCaptcha:     clearCaptcha,
	BackupModuleConnections: clearConnections,
	BackupModuleDisabling:   clearDisabling,
	BackupModuleFilters:     clearFilters,
	BackupModuleGreetings:   clearGreetings,
	BackupModuleLocks:       clearLocks,
	BackupModuleNotes:       clearNotes,
	BackupModulePins:        clearPins,
	BackupModuleReactions:   clearReactions,
	BackupModuleReports:     clearReports,
	BackupModuleRules:       clearRules,
	BackupModuleWarns:       clearWarns,
	BackupModuleFederations: clearFederations,
	BackupModuleLogChannels: clearLogChannels,
	BackupModuleMessages:    clearMessages,
	BackupModulePresence:    clearPresence,
	BackupModuleLorebook:    clearLorebook,
	BackupModuleNewcomers:   clearNewcomers,
}

func clearModuleData(tx *gorm.DB, chatID int64, module string) ([]string, error) {
	if err := ensureBackupChat(tx, chatID); err != nil {
		return nil, err
	}
	clearFn, ok := moduleClearers[module]
	if !ok {
		return nil, fmt.Errorf("unknown module: %s", module)
	}
	return clearFn(tx, chatID)
}

func ensureBackupChat(tx *gorm.DB, chatID int64) error {
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "chat_id"}},
		DoNothing: true,
	}).Create(&models.Chat{ChatId: chatID}).Error
}

func clearAdmin(tx *gorm.DB, chatID int64) ([]string, error) {
	if err := replaceChatSetting(tx, chatID, &models.AdminSettings{ChatId: chatID}); err != nil {
		return nil, err
	}
	if _, err := clearAntiflood(tx, chatID); err != nil {
		return nil, err
	}
	if _, err := clearCaptcha(tx, chatID); err != nil {
		return nil, err
	}
	if _, err := clearConnections(tx, chatID); err != nil {
		return nil, err
	}
	if err := tx.Model(&models.BlacklistSettings{}).
		Where("chat_id = ?", chatID).
		Updates(map[string]any{"action": "warn", "action_secs": 0}).Error; err != nil {
		return nil, err
	}
	return []string{
		cacheKey("antiflood", chatID),
		cacheKey("captcha_settings", chatID),
		cacheKey("blacklist", chatID),
	}, nil
}

func clearAntiflood(tx *gorm.DB, chatID int64) ([]string, error) {
	return []string{cacheKey("antiflood", chatID)}, replaceChatSetting(tx, chatID, models.UnsetAntiflood(chatID))
}

func clearAntiraid(tx *gorm.DB, chatID int64) ([]string, error) {
	settings := &models.AntiRaidSettings{
		ChatID:                chatID,
		RaidTime:              21600,
		RaidActionTime:        3600,
		AutoAntiRaidThreshold: 0,
	}
	return []string{cacheKey("antiraid", chatID)}, replaceChatSetting(tx, chatID, settings)
}

func clearApprovals(tx *gorm.DB, chatID int64) ([]string, error) {
	return []string{cacheKey("approvals", chatID)}, replaceChatRows[models.ApprovedUsers](tx, chatID, nil)
}

func clearBlacklists(tx *gorm.DB, chatID int64) ([]string, error) {
	if err := replaceChatSetting[models.ChatFilterOptions](tx, chatID, nil); err != nil {
		return nil, err
	}
	// The spam marks and the kept texts travel in no backup either; they go with the spam filters.
	if err := spammarks.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	if err := modevidence.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	keys := []string{cacheKey("blacklist", chatID), cacheKey("filter_options", chatID), spammarks.CacheKey(chatID)}
	return keys, replaceChatRows[models.BlacklistSettings](tx, chatID, nil)
}

func clearCaptcha(tx *gorm.DB, chatID int64) ([]string, error) {
	settings := &models.CaptchaSettings{
		ChatID:        chatID,
		CaptchaMode:   "math",
		Timeout:       2,
		FailureAction: "kick",
		MaxAttempts:   3,
	}
	return []string{cacheKey("captcha_settings", chatID)}, replaceChatSetting(tx, chatID, settings)
}

func clearConnections(tx *gorm.DB, chatID int64) ([]string, error) {
	return nil, replaceChatSetting(tx, chatID, &models.ConnectionChatSettings{ChatId: chatID})
}

func clearDisabling(tx *gorm.DB, chatID int64) ([]string, error) {
	if err := replaceChatSetting(tx, chatID, &models.DisableChatSettings{ChatId: chatID}); err != nil {
		return nil, err
	}
	return []string{cacheKey("disabled_cmds", chatID)}, replaceChatRows[models.DisableSettings](tx, chatID, nil)
}

func clearFilters(tx *gorm.DB, chatID int64) ([]string, error) {
	return []string{
		cacheKey("filter_list", chatID),
		cacheKey("filters_optimized", chatID),
	}, replaceChatRows[models.ChatFilters](tx, chatID, nil)
}

func clearGreetings(tx *gorm.DB, chatID int64) ([]string, error) {
	settings := &models.GreetingSettings{
		ChatID: chatID,
		WelcomeSettings: &models.WelcomeSettings{
			WelcomeText: db.DefaultWelcome,
			WelcomeType: db.TEXT,
			Button:      models.ButtonArray{},
		},
		GoodbyeSettings: &models.GoodbyeSettings{
			GoodbyeText: db.DefaultGoodbye,
			GoodbyeType: db.TEXT,
			Button:      models.ButtonArray{},
		},
	}
	return []string{cacheKey("greetings", chatID)}, replaceChatSetting(tx, chatID, settings)
}

func clearLocks(tx *gorm.DB, chatID int64) ([]string, error) {
	return []string{
		cacheKey("lock", chatID),
		cacheKey("locks_map", chatID),
	}, replaceChatRows[models.LockSettings](tx, chatID, nil)
}

func clearNotes(tx *gorm.DB, chatID int64) ([]string, error) {
	if err := replaceChatSetting(tx, chatID, &models.NotesSettings{ChatId: chatID}); err != nil {
		return nil, err
	}
	return []string{cacheKey("notes_settings", chatID), cacheKey("notes_list", chatID)}, replaceChatRows[models.Notes](tx, chatID, nil)
}

func clearPins(tx *gorm.DB, chatID int64) ([]string, error) {
	return nil, replaceChatSetting(tx, chatID, &models.PinSettings{ChatId: chatID})
}

func clearReactions(tx *gorm.DB, chatID int64) ([]string, error) {
	return []string{
		cacheKey("reactions", chatID),
		cacheKey("reaction_rules", chatID),
	}, replaceChatRows[models.Reactions](tx, chatID, nil)
}

func clearReports(tx *gorm.DB, chatID int64) ([]string, error) {
	settings := &models.ReportChatSettings{
		ChatId:      chatID,
		Enabled:     true,
		Status:      true,
		BlockedList: models.Int64Array{},
		PingAfter:   reports.DefaultPingAfter,
	}
	// The report cards are no setting and travel in no backup, so a reset is how they go.
	if err := reportcards.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	return nil, replaceChatSetting(tx, chatID, settings)
}

func clearRules(tx *gorm.DB, chatID int64) ([]string, error) {
	return nil, replaceChatSetting(tx, chatID, &models.RulesSettings{ChatId: chatID})
}

func clearWarns(tx *gorm.DB, chatID int64) ([]string, error) {
	var userIDs []int64
	if err := tx.Model(&models.Warns{}).Where("chat_id = ?", chatID).Pluck("user_id", &userIDs).Error; err != nil {
		return nil, err
	}
	if err := replaceChatSetting(tx, chatID, &models.WarnSettings{ChatId: chatID, WarnLimit: 3, WarnMode: "mute"}); err != nil {
		return nil, err
	}
	if err := replaceChatRows[models.Warns](tx, chatID, nil); err != nil {
		return nil, err
	}
	keys := []string{cacheKey("warn_settings", chatID)}
	for _, userID := range userIDs {
		keys = append(keys, dbcache.CacheKey("warns", userID, chatID))
	}
	return keys, nil
}

// ImportGrants is what an import of the chosen modules would hand out beyond settings.
type ImportGrants struct {
	FedID         string // the federation the group would join, "" for none
	ApprovedUsers int
	AnonAdmin     bool // anonymous admins would act without the proof
}

// GrantsOf reads ImportGrants from a parsed backup. No modules means all the file lists, as for
// the import itself. A module that does not decode grants nothing here; its import fails.
func GrantsOf(bkp *BackupFormat, modules []string) ImportGrants {
	var grants ImportGrants
	if bkp == nil {
		return grants
	}
	if len(modules) == 0 {
		modules = bkp.Modules
	}
	for _, module := range modules {
		payload, ok := bkp.Data[module]
		if !ok {
			continue
		}
		switch module {
		case BackupModuleFederations:
			var data FederationsBackup
			if decodeModuleData(payload, module, &data) == nil && data.Membership != nil {
				grants.FedID = data.Membership.FedID
			}
		case BackupModuleApprovals:
			var data ApprovalsBackup
			if decodeModuleData(payload, module, &data) == nil {
				users := make(map[int64]bool, len(data.ApprovedUsers))
				for i := range data.ApprovedUsers {
					users[data.ApprovedUsers[i].UserID] = true
				}
				grants.ApprovedUsers = len(users)
			}
		case BackupModuleAdmin:
			var data AdminBackup
			if decodeModuleData(payload, module, &data) == nil && data.AdminSettings != nil {
				grants.AnonAdmin = data.AdminSettings.AnonAdmin
			}
		}
	}
	return grants
}

func importFederations(tx *gorm.DB, chatID int64, payload interface{}) ([]string, error) {
	var data FederationsBackup
	if err := decodeModuleData(payload, BackupModuleFederations, &data); err != nil {
		return nil, err
	}
	// A membership of a federation that does not exist is not stored, and the group keeps what
	// it has.
	if data.Membership != nil && data.Membership.FedID != "" {
		var found int64
		if err := tx.Model(&models.Federation{}).Where("fed_id = ?", data.Membership.FedID).Count(&found).Error; err != nil {
			return nil, err
		}
		if found == 0 {
			return nil, nil
		}
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.FederationChat{}).Error; err != nil {
		return nil, err
	}
	if data.Membership != nil && data.Membership.FedID != "" {
		row := models.FederationChat{
			FedID:  data.Membership.FedID,
			ChatID: chatID,
			Quiet:  data.Membership.Quiet,
		}
		if err := tx.Create(&row).Error; err != nil {
			return nil, fmt.Errorf("restore federation membership: %w", err)
		}
	}
	return []string{cacheKey("fed_chat", chatID)}, nil
}

// importLogChannels never imports the log channel itself: a backup names the source group's channel, and a
// link must be proved by an administrator of that channel (/setlog). The category flags are applied to the
// target's own log channel when it has one; with none the import leaves them out and says so in the report.
// A backup with no log channel leaves the target's link alone.
func importLogChannels(tx *gorm.DB, chatID int64, payload interface{}, report *ImportReport) ([]string, error) {
	var data LogChannelsBackup
	if err := decodeModuleData(payload, BackupModuleLogChannels, &data); err != nil {
		return nil, err
	}
	if data.Settings == nil {
		return nil, nil
	}
	var current models.LogChannel
	err := tx.Where("chat_id = ?", chatID).First(&current).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && current.LogChannelID == 0) {
		report.LogChannelSkipped = true
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// The columns added later are pointers: an export made before them must leave the target's value
	// alone, and the model above reads an absent one as false.
	var later struct {
		Settings struct {
			CatChat     *bool `json:"cat_chat"`
			CatNames    *bool `json:"cat_names"`
			CatMessages *bool `json:"cat_messages"`
		} `json:"settings"`
	}
	if err := decodeModuleData(payload, BackupModuleLogChannels, &later); err != nil {
		return nil, err
	}
	flags := map[string]interface{}{
		"cat_settings":  data.Settings.CatSettings,
		"cat_admin":     data.Settings.CatAdmin,
		"cat_user":      data.Settings.CatUser,
		"cat_automated": data.Settings.CatAutomated,
		"cat_reports":   data.Settings.CatReports,
		"cat_other":     data.Settings.CatOther,
	}
	for column, value := range map[string]*bool{
		"cat_chat":     later.Settings.CatChat,
		"cat_names":    later.Settings.CatNames,
		"cat_messages": later.Settings.CatMessages,
	} {
		if value != nil {
			flags[column] = *value
		}
	}
	if err := tx.Model(&models.LogChannel{}).Where("chat_id = ?", chatID).Updates(flags).Error; err != nil {
		return nil, err
	}
	return []string{cacheKey("log_channel", chatID)}, nil
}

// validListKeyword is the check /filter and /addblacklist make of a keyword or word: not too broad and at
// most content.ListKeywordMaxRunes code points.
func validListKeyword(word string) bool {
	return !content.KeywordTooBroad(word) && utf8.RuneCountInString(word) <= content.ListKeywordMaxRunes
}

// maxImportedWarnLimit is the largest warn limit the commands and the Warnings page accept.
const maxImportedWarnLimit = 100

// keepValidButtons returns the buttons whose link may be stored (content.ValidButtonURL), in order.
func keepValidButtons(buttons models.ButtonArray) models.ButtonArray {
	kept := make(models.ButtonArray, 0, len(buttons))
	for _, button := range buttons {
		if content.ValidButtonURL(button.Url) {
			kept = append(kept, button)
		}
	}
	return kept
}

// validButtonLinks reports whether every button link may be stored (content.ValidButtonURL).
func validButtonLinks(buttons models.ButtonArray) bool {
	for _, button := range buttons {
		if !content.ValidButtonURL(button.Url) {
			return false
		}
	}
	return true
}

// keepValidEntries keeps the entries check accepts, in order, and the first of those that share a key;
// every other entry is left out and counted in report.Skipped. check may normalise the entry.
func keepValidEntries[T any](entries []T, report *ImportReport, check func(*T) (string, bool)) []T {
	kept := entries[:0]
	seen := make(map[string]bool, len(entries))
	for i := range entries {
		key, ok := check(&entries[i])
		if !ok || seen[key] {
			report.Skipped++
			continue
		}
		seen[key] = true
		kept = append(kept, entries[i])
	}
	return kept
}

// keepFirstEntries keeps the first limit entries of an imported list and counts the others as skipped,
// so a backup cannot store more than the commands allow.
func keepFirstEntries[T any](entries []T, limit int, report *ImportReport) []T {
	if len(entries) <= limit {
		return entries
	}
	report.Skipped += len(entries) - limit
	return entries[:limit]
}

func clearFederations(tx *gorm.DB, chatID int64) ([]string, error) {
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.FederationChat{}).Error; err != nil {
		return nil, err
	}
	return []string{cacheKey("fed_chat", chatID)}, nil
}

func clearLogChannels(tx *gorm.DB, chatID int64) ([]string, error) {
	if err := replaceChatSetting(tx, chatID, (*models.LogChannel)(nil)); err != nil {
		return nil, err
	}
	return []string{cacheKey("log_channel", chatID)}, nil
}

func importMessages(tx *gorm.DB, chatID int64, payload interface{}, report *ImportReport) ([]string, error) {
	var data MessagesBackup
	if err := decodeModuleData(payload, BackupModuleMessages, &data); err != nil {
		return nil, err
	}
	rows := make([]eventmsg.Message, len(data.Messages))
	for i, row := range data.Messages {
		rows[i] = eventmsg.Message{
			Event:     row.Event,
			Dest:      row.Dest,
			Text:      row.Text,
			FileID:    row.FileID,
			MediaType: row.MediaType,
			Buttons:   []models.Button(row.Buttons),
			Silent:    row.Silent,
		}
	}
	var opts eventmsg.Options
	if data.Options != nil {
		opts = eventmsg.Options{
			PMDetails: data.Options.PMDetails,
			PMLog:     data.Options.PMLog,
			PlainTone: data.Options.PlainTone,
		}
	}
	writeReport, err := eventmsg.ReplaceAllValidatedTx(tx, chatID, rows, opts, 0)
	if err != nil {
		return nil, err
	}
	report.Skipped += len(writeReport.Skipped)
	return []string{eventmsg.CacheKey(chatID)}, nil
}

func clearMessages(tx *gorm.DB, chatID int64) ([]string, error) {
	if _, err := eventmsg.ReplaceAllValidatedTx(tx, chatID, nil, eventmsg.Options{}, 0); err != nil {
		return nil, err
	}
	return []string{eventmsg.CacheKey(chatID)}, nil
}

func exportPresenceData(chatID int64) (*PresenceBackup, error) {
	row, err := findChatSetting[models.ChatPresence](chatID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return &PresenceBackup{}, nil
	}
	var morningHour, nightHour, digestHour, birthdayHour int
	if int(row.RitualMorningHour) != presence.DefaultRitualMorningHour && presence.ValidRitualMorningHour(int(row.RitualMorningHour)) {
		morningHour = int(row.RitualMorningHour)
	}
	if int(row.RitualNightHour) != presence.DefaultRitualNightHour && presence.ValidRitualNightHour(int(row.RitualNightHour)) {
		nightHour = int(row.RitualNightHour)
	}
	if int(row.DigestHour) != presence.DefaultDigestHour && presence.IsValidDigestHour(int(row.DigestHour)) {
		digestHour = int(row.DigestHour)
	}
	if int(row.BirthdayHour) != presence.DefaultBirthdayHour && presence.ValidBirthdayHour(int(row.BirthdayHour)) {
		birthdayHour = int(row.BirthdayHour)
	}
	return &PresenceBackup{
		Settings: &PresencePortableBackup{
			ConsensusEnabled:   row.ConsensusEnabled,
			ConsensusThreshold: int(row.ConsensusThreshold),
			RetractEnabled:     row.RetractEnabled,
			AIReactMode:        row.AIReactMode,
			CatStickerEnabled:  row.CatStickerEnabled,
			ArchiveEnabled:     row.ArchiveEnabled,
			ArchiveThreshold:   int(row.ArchiveThreshold),
			ArchiveEmojiMode:   row.ArchiveEmojiMode,
			ArchiveDelivery:    row.ArchiveDelivery,
			AmbientContext:     row.AmbientContext,
			VocativeEnabled:    row.VocativeEnabled,
			PMBriefReact:       row.PMBriefReact,
			ReferendumEnabled:  row.ReferendumEnabled,
			InspectEnabled:     row.InspectEnabled,
			ReactTextFreq:      int(row.ReactTextFreq),
			ReactStickerFreq:   int(row.ReactStickerFreq),
			ReactPhotoFreq:     int(row.ReactPhotoFreq),
			ReactTopics:        row.ReactTopics,
			BotNames:           row.BotNames,
			ChimeMode:          int(row.ChimeMode),
			Tone:               int(row.Tone),
			VoiceMatch:         row.VoiceMatch,
			ChimeTopics:        row.ChimeTopics,
			CharacterCard:      row.CharacterCard,
			AvoidPhrases:       row.AvoidPhrases,
			LoreEnabled:        row.LoreEnabled,
			SlangEnabled:       row.SlangEnabled,
			SummariesEnabled:   row.SummariesEnabled,
			FollowupsEnabled:   row.FollowupsEnabled,
			ReactTranslate:     row.ReactTranslate,
			ReactRemind:        row.ReactRemind,
			ReactHighlight:     row.ReactHighlight,
			MediaBanter:        row.MediaBanter,
			RitualMorning:      row.RitualMorning,
			RitualNight:        row.RitualNight,
			ActiveFloor:        row.ActiveFloor,
			ChimeMedia:         row.ChimeMedia,
			ChimeMediaDrop:     row.ChimeMediaDrop,
			RitualMorningHour:  morningHour,
			RitualNightHour:    nightHour,
			WeeklyDigest:       row.WeeklyDigest,
			DigestWeekday:      int(row.DigestWeekday),
			DigestHour:         digestHour,
			RoomMemoryEnabled:  row.RoomMemoryEnabled,
			BirthdaysEnabled:   row.BirthdaysEnabled,
			BirthdayHour:       birthdayHour,
			MilestonesEnabled:  row.MilestonesEnabled,
			WelcomeBackEnabled: row.WelcomeBackEnabled,
			PlansEnabled:       row.PlansEnabled,
			RitualMemory:       row.RitualMemory,
			HolidaysEnabled:    row.HolidaysEnabled,
			HolidayCountry:     row.HolidayCountry,
		},
	}, nil
}

// importPresence restores portable chat_presence settings without ever importing
// archive_chat_id, archive_thread_id, or ritual_thread_id. When the imported settings enable archiving
// and the target chat has no /setarchive target, archive_enabled is forced false and
// report.ArchiveChannelSkipped is set.
func importPresence(tx *gorm.DB, chatID int64, payload interface{}, report *ImportReport) ([]string, error) {
	var data PresenceBackup
	if err := decodeModuleData(payload, BackupModulePresence, &data); err != nil {
		return nil, err
	}
	if data.Settings == nil {
		return nil, nil
	}
	morningHour := data.Settings.RitualMorningHour
	if morningHour == 0 || !presence.ValidRitualMorningHour(morningHour) {
		morningHour = presence.DefaultRitualMorningHour
	}
	nightHour := data.Settings.RitualNightHour
	if nightHour == 0 || !presence.ValidRitualNightHour(nightHour) {
		nightHour = presence.DefaultRitualNightHour
	}
	digestWeekday := data.Settings.DigestWeekday
	if !presence.ValidDigestWeekday(digestWeekday) {
		digestWeekday = presence.DefaultDigestWeekday
	}
	digestHour := data.Settings.DigestHour
	if digestHour == 0 || !presence.IsValidDigestHour(digestHour) {
		digestHour = presence.DefaultDigestHour
	}
	birthdayHour := data.Settings.BirthdayHour
	if birthdayHour == 0 || !presence.ValidBirthdayHour(birthdayHour) {
		birthdayHour = presence.DefaultBirthdayHour
	}
	s := presence.Settings{
		ConsensusEnabled:   data.Settings.ConsensusEnabled,
		ConsensusThreshold: data.Settings.ConsensusThreshold,
		RetractEnabled:     data.Settings.RetractEnabled,
		AIReactMode:        data.Settings.AIReactMode,
		CatStickerEnabled:  data.Settings.CatStickerEnabled,
		ArchiveEnabled:     data.Settings.ArchiveEnabled,
		ArchiveChatID:      0,
		ArchiveThreadID:    0,
		ArchiveThreshold:   data.Settings.ArchiveThreshold,
		ArchiveEmojiMode:   data.Settings.ArchiveEmojiMode,
		ArchiveDelivery:    data.Settings.ArchiveDelivery,
		AmbientContext:     data.Settings.AmbientContext,
		VocativeEnabled:    data.Settings.VocativeEnabled,
		PMBriefReact:       data.Settings.PMBriefReact,
		ReferendumEnabled:  data.Settings.ReferendumEnabled,
		InspectEnabled:     data.Settings.InspectEnabled,
		ReactTextFreq:      data.Settings.ReactTextFreq,
		ReactStickerFreq:   data.Settings.ReactStickerFreq,
		ReactPhotoFreq:     data.Settings.ReactPhotoFreq,
		ReactTopics:        data.Settings.ReactTopics,
		BotNames:           data.Settings.BotNames,
		ChimeMode:          data.Settings.ChimeMode,
		Tone:               data.Settings.Tone,
		VoiceMatch:         data.Settings.VoiceMatch,
		ChimeTopics:        data.Settings.ChimeTopics,
		CharacterCard:      data.Settings.CharacterCard,
		AvoidPhrases:       data.Settings.AvoidPhrases,
		LoreEnabled:        data.Settings.LoreEnabled,
		SlangEnabled:       data.Settings.SlangEnabled,
		SummariesEnabled:   data.Settings.SummariesEnabled,
		FollowupsEnabled:   data.Settings.FollowupsEnabled,
		ReactTranslate:     data.Settings.ReactTranslate,
		ReactRemind:        data.Settings.ReactRemind,
		ReactHighlight:     data.Settings.ReactHighlight,
		MediaBanter:        data.Settings.MediaBanter,
		RitualMorning:      data.Settings.RitualMorning,
		RitualNight:        data.Settings.RitualNight,
		ActiveFloor:        data.Settings.ActiveFloor,
		ChimeMedia:         data.Settings.ChimeMedia,
		ChimeMediaDrop:     data.Settings.ChimeMediaDrop,
		RitualMorningHour:  morningHour,
		RitualNightHour:    nightHour,
		RitualThreadID:     0,
		WeeklyDigest:       data.Settings.WeeklyDigest,
		DigestWeekday:      digestWeekday,
		DigestHour:         digestHour,
		RoomMemoryEnabled:  data.Settings.RoomMemoryEnabled,
		BirthdaysEnabled:   data.Settings.BirthdaysEnabled,
		BirthdayHour:       birthdayHour,
		MilestonesEnabled:  data.Settings.MilestonesEnabled,
		WelcomeBackEnabled: data.Settings.WelcomeBackEnabled,
		PlansEnabled:       data.Settings.PlansEnabled,
		RitualMemory:       data.Settings.RitualMemory,
		HolidaysEnabled:    data.Settings.HolidaysEnabled,
		// ReplacePortableTx reads an unknown code as no country.
		HolidayCountry: data.Settings.HolidayCountry,
	}
	if err := importRemembersData(tx, chatID, s.LoreEnabled, s.SummariesEnabled, s.FollowupsEnabled); err != nil {
		return nil, err
	}
	if err := importSlangData(tx, chatID, s.LoreEnabled, s.SlangEnabled); err != nil {
		return nil, err
	}
	if err := importShowsUpData(tx, chatID, s.ReactRemind); err != nil {
		return nil, err
	}
	if err := importCommunityData(tx, chatID, s.BirthdaysEnabled, s.MilestonesEnabled, s.WelcomeBackEnabled); err != nil {
		return nil, err
	}
	if err := importPlansData(tx, chatID, s.PlansEnabled); err != nil {
		return nil, err
	}
	archiveSkipped, err := presence.ReplacePortableTx(tx, chatID, s, 0)
	if err != nil {
		return nil, err
	}
	if archiveSkipped {
		report.ArchiveChannelSkipped = true
	}
	return []string{presence.CacheKey(chatID)}, nil
}

func clearPresence(tx *gorm.DB, chatID int64) ([]string, error) {
	if err := presence.ClearTx(tx, chatID); err != nil {
		return nil, err
	}
	// The reset turns the Remembers switches off, and turning a switch off deletes its data (review WR-03).
	if err := grouplore.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	if err := topicsummary.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	// Slang suggestions and refused terms never travel either.
	if err := slang.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	// The reset deletes the Phase 50 stores too: recall chunks and knowledge documents
	// never travel in backups, so a reset is the only backup-side way they go (spec 50.2/50.3).
	if err := recall.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	if err := knowledgebase.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	if err := followup.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	// The reset turns Group plans off, which deletes the plans. Daily memories are never touched.
	if err := groupplan.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	// The reset turns the Remind switch off, which deletes the group's reminders, and leaves the presence
	// module empty, so the stickers and GIFs the admins added go too (Phase 39).
	if err := reminder.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	if err := presence.DeleteMediaChatTx(tx, chatID); err != nil {
		return nil, err
	}
	// The reset turns Birthdays, Milestones and Welcome-backs off, and turning a switch off deletes its rows
	// (Phase 47, P47-07): the stored birthdays, the member-count high-water row and the activity rows go.
	if err := birthdays.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	if err := milestones.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	if err := memberactivity.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	return []string{presence.CacheKey(chatID)}, nil
}

// importRemembersData keeps the lore, summary and follow-up data in step with the Remembers switches an import is
// about to write (review WR-03), as the Settings page does: a switch the import turns on from off starts
// clean (lore emptied with its last read log ID kept, so the next run reads no older message; summaries and
// follow-ups deleted), a switch it writes off deletes its data, and a switch that stays on keeps it. The stored
// switches are read inside the import's transaction.
func importRemembersData(tx *gorm.DB, chatID int64, lore, summaries, followups bool) error {
	var stored models.ChatPresence
	err := tx.Select("lore_enabled", "summaries_enabled", "followups_enabled").Where("chat_id = ?", chatID).Take(&stored).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	switch {
	case !lore:
		if err := grouplore.DeleteChatTx(tx, chatID); err != nil {
			return err
		}
	case !stored.LoreEnabled:
		if err := grouplore.ClearTx(tx, chatID, 0); err != nil {
			return err
		}
	}
	if !summaries || !stored.SummariesEnabled {
		if err := topicsummary.DeleteChatTx(tx, chatID); err != nil {
			return err
		}
	}
	if !followups || !stored.FollowupsEnabled {
		if err := followup.DeleteChatTx(tx, chatID); err != nil {
			return err
		}
	}
	return nil
}

// importSlangData keeps the waiting slang suggestions in step with the Lore and Group slang switches an
// import is about to write, as the Settings page does: they stay only while both were on and stay on. The
// refused terms stay whatever the file says.
func importSlangData(tx *gorm.DB, chatID int64, lore, slangOn bool) error {
	var stored models.ChatPresence
	err := tx.Select("lore_enabled", "slang_enabled").Where("chat_id = ?", chatID).Take(&stored).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if lore && slangOn && stored.LoreEnabled && stored.SlangEnabled {
		return nil
	}
	return slang.DeleteWaitingTx(tx, chatID)
}

// importShowsUpData keeps the reminders in step with the Remind switch an import is about to write (Phase 39,
// as importRemembersData does for the Remembers switches): an import that writes Remind off, or turns it on
// from off, deletes the group's reminders; one that keeps it on keeps them. The stored switch is read inside
// the import's transaction. The stickers and GIFs are never touched by an import.
func importShowsUpData(tx *gorm.DB, chatID int64, remind bool) error {
	var stored models.ChatPresence
	err := tx.Select("react_remind").Where("chat_id = ?", chatID).Take(&stored).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if !remind || !stored.ReactRemind {
		return reminder.DeleteChatTx(tx, chatID)
	}
	return nil
}

// importCommunityData keeps the birthdays, the member-count high-water row and the activity rows in step with
// the three Phase 47 switches an import is about to write (as importShowsUpData does for Remind): a switch the
// import writes off, or turns on from off, deletes its group's rows; one that stays on keeps them. The stored
// switches are read inside the import's transaction. A birthday, milestone or activity row is never exported or
// imported.
func importCommunityData(tx *gorm.DB, chatID int64, birthdaysOn, milestonesOn, welcomeBackOn bool) error {
	var stored models.ChatPresence
	err := tx.Select("birthdays_enabled", "milestones_enabled", "welcome_back_enabled").Where("chat_id = ?", chatID).Take(&stored).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if !birthdaysOn || !stored.BirthdaysEnabled {
		if err := birthdays.DeleteChatTx(tx, chatID); err != nil {
			return err
		}
	}
	if !milestonesOn || !stored.MilestonesEnabled {
		if err := milestones.DeleteChatTx(tx, chatID); err != nil {
			return err
		}
	}
	if !welcomeBackOn || !stored.WelcomeBackEnabled {
		if err := memberactivity.DeleteChatTx(tx, chatID); err != nil {
			return err
		}
	}
	return nil
}

// importPlansData keeps the group plans in step with the Group plans switch an import is about to write, as
// importShowsUpData does for Remind. Daily memories are never touched.
func importPlansData(tx *gorm.DB, chatID int64, plansOn bool) error {
	var stored models.ChatPresence
	err := tx.Select("plans_enabled").Where("chat_id = ?", chatID).Take(&stored).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if !plansOn || !stored.PlansEnabled {
		return groupplan.DeleteChatTx(tx, chatID)
	}
	return nil
}

func exportLorebookData(chatID int64) (*LorebookBackup, error) {
	if _, err := backupDB(); err != nil {
		return nil, err
	}
	book, err := lorebook.GetFresh(context.Background(), chatID)
	if err != nil {
		return nil, err
	}
	entries := make([]LorebookEntryBackup, 0, len(book.Entries))
	for _, e := range book.Entries {
		entries = append(entries, LorebookEntryBackup{
			Title:         e.Title,
			Keys:          slices.Clone(e.Keys),
			SecondaryKeys: slices.Clone(e.SecondaryKeys),
			Logic:         e.Logic,
			ChancePct:     e.ChancePct,
			Sticky:        e.Sticky,
			Cooldown:      e.Cooldown,
			Delay:         e.Delay,
			Content:       e.Content,
			Always:        e.Always,
			Enabled:       e.Enabled,
		})
	}
	return &LorebookBackup{Entries: entries}, nil
}

func importLorebook(tx *gorm.DB, chatID int64, payload interface{}, report *ImportReport) ([]string, error) {
	var data LorebookBackup
	if err := decodeModuleData(payload, BackupModuleLorebook, &data); err != nil {
		return nil, err
	}
	rows := make([]lorebook.Entry, 0, len(data.Entries))
	for _, item := range data.Entries {
		rows = append(rows, lorebook.Entry{
			Title:         item.Title,
			Keys:          item.Keys,
			SecondaryKeys: item.SecondaryKeys,
			Logic:         item.Logic,
			ChancePct:     item.ChancePct,
			Sticky:        item.Sticky,
			Cooldown:      item.Cooldown,
			Delay:         item.Delay,
			Content:       item.Content,
			Always:        item.Always,
			Enabled:       item.Enabled,
		})
	}
	skipped, err := lorebook.ReplaceAllTx(tx, chatID, rows, 0)
	if err != nil {
		return nil, err
	}
	report.Skipped += skipped
	return []string{lorebook.CacheKey(chatID)}, nil
}

func clearLorebook(tx *gorm.DB, chatID int64) ([]string, error) {
	if err := lorebook.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	return []string{lorebook.CacheKey(chatID)}, nil
}

func exportNewcomersData(chatID int64) (*NewcomersBackup, error) {
	settings, err := findChatSetting[models.ChatNewcomerSettings](chatID)
	if settings != nil {
		settings.UpdatedBy = 0 // who changed them is not a setting
	}
	return &NewcomersBackup{Settings: settings}, err
}

// importNewcomers replaces the rules. As on the page, turning the first rule that asks who is new
// on starts with no rows, and turning the last one off deletes them.
func importNewcomers(tx *gorm.DB, chatID int64, payload interface{}) ([]string, error) {
	var data NewcomersBackup
	if err := decodeModuleData(payload, BackupModuleNewcomers, &data); err != nil {
		return nil, err
	}
	if data.Settings == nil {
		return clearNewcomers(tx, chatID)
	}
	s := data.Settings
	repeat := s.RepeatAction
	if repeat < newcomers.RepeatOff || repeat > newcomers.RepeatDeleteMute {
		repeat = newcomers.RepeatOff
	}
	err := newcomers.ReplaceTx(tx, chatID, 0, newcomers.Settings{
		NoLinks: s.NoLinks, NoForwards: s.NoForwards, NoMedia: s.NoMedia, NoMentions: s.NoMentions,
		AIOnlyRisky: s.AIOnlyRisky, ReactionGuard: s.ReactionGuard, RepeatAction: repeat,
	})
	if err != nil {
		return nil, fmt.Errorf("restore newcomer rules: %w", err)
	}
	return []string{newcomers.CacheKey(chatID)}, nil
}

func clearNewcomers(tx *gorm.DB, chatID int64) ([]string, error) {
	if err := newcomers.DeleteChatTx(tx, chatID); err != nil {
		return nil, err
	}
	return []string{newcomers.CacheKey(chatID)}, nil
}
