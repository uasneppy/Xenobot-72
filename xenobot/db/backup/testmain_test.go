package backup

import (
	"fmt"
	"os"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestMain(m *testing.M) {
	var dbFileName string
	if db.DB == nil {
		dbFile, err := os.CreateTemp("", "xenobot_test_*.db")
		if err != nil {
			fmt.Printf("temp file creation failed: %v\n", err)
			os.Exit(1)
		}
		dbFileName = dbFile.Name()
		if closeErr := dbFile.Close(); closeErr != nil {
			fmt.Printf("temp file close failed: %v\n", closeErr)
			os.Exit(1)
		}
		dbPath := dbFileName + "?_busy_timeout=10000&_journal_mode=WAL"
		sqliteDB, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
		if err != nil {
			fmt.Printf("SQLite init failed: %v\n", err)
			os.Exit(1)
		}
		db.DB = sqliteDB
	}

	if dbFileName != "" {
		err := db.DB.AutoMigrate(
			&models.User{},
			&models.Chat{},
			&models.WarnSettings{},
			&models.Warns{},
			&models.GreetingSettings{},
			&models.GreetedMember{},
			&models.ChatRequirements{},
			&models.ChatRequirementHold{},
			&models.DeleteRule{},
			&models.ScheduledDeletion{},
			&models.ChatEventMessage{},
			&models.ChatEventMessageOptions{},
			&models.ChatFilters{},
			&models.AdminSettings{},
			&models.BlacklistSettings{},
			&models.PinSettings{},
			&models.ReportChatSettings{},
			&models.ReportUserSettings{},
			&models.DevSettings{},
			&models.ChannelSettings{},
			&models.AntifloodSettings{},
			&models.ConnectionSettings{},
			&models.ConnectionChatSettings{},
			&models.DisableSettings{},
			&models.DisableChatSettings{},
			&models.RulesSettings{},
			&models.LockSettings{},
			&models.NotesSettings{},
			&models.Notes{},
			&models.CaptchaSettings{},
			&models.CaptchaAttempts{},
			&models.StoredMessages{},
			&models.CaptchaMutedUsers{},
			&models.ApprovedUsers{},
			&models.AntiRaidSettings{},
			&models.Reactions{},
			&models.Federation{},
			&models.FederationAdmin{},
			&models.FederationChat{},
			&models.FederationBan{},
			&models.FederationBanChat{},
			&models.FederationSub{},
			&models.LogChannel{},
			&models.ChatConversation{},
			&models.ChatMemberMemory{},
			&models.ChatGroupLore{},
			&models.ChatSlangProposal{},
			&models.ChatTopicSummary{},
			&models.ChatLorebookEntry{},
			&models.ChatRecallChunk{},
			&models.ChatKBDoc{},
			&models.ChatKBChunk{},
			&models.ChatDay{},
			&models.ChatDayPoint{},
			&models.ChatDayLink{},
			&models.ChatMemoryOptOut{},
			&models.ChatPlan{},
			&models.ChatFollowup{},
			&models.ChatReminder{},
			&models.ChatEscalation{},
			&models.ChatOffence{},
			&models.ChatManualDefaults{},
			&models.ChatReasonShortcut{},
			&models.ChatAdvancedThresholds{},
			&models.ChatPresence{},
			&models.ChatPresenceArchived{},
			&models.ChatPresenceMedia{},
			&models.ChatMemberBirthday{},
			&models.ChatMilestone{},
			&models.ChatMemberActivity{},
			&models.ChatModRecord{},
			&models.ChatAIUsage{},
			&models.ChatModEvidence{},
			&models.ChatSpamMark{},
			&models.ChatReport{},
			&models.ChatReportVote{},
			&models.ChatFilterOptions{},
			&models.ChatTrustedLink{},
			&models.ChatAdminGuard{},
			&models.ChatAdminGuardPause{},
			&models.ChatNewcomerSettings{},
			&models.ChatNewcomer{},
		)
		if err != nil {
			fmt.Printf("AutoMigrate failed: %v\n", err)
			os.Exit(1)
		}
	}

	exitCode := m.Run()

	if db.DB != nil {
		sqlDB, err := db.DB.DB()
		if err != nil {
			fmt.Printf("failed to get underlying DB: %v\n", err)
		} else if closeErr := sqlDB.Close(); closeErr != nil {
			fmt.Printf("DB close failed: %v\n", closeErr)
		}
	}

	if dbFileName != "" {
		if rmErr := os.Remove(dbFileName); rmErr != nil {
			fmt.Printf("temp file remove failed: %v\n", rmErr)
		}
	}

	os.Exit(exitCode)
}
