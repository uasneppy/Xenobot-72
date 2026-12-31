package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/federations"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
)

func TestAllModulesRoundTripEveryMeaningfulField(t *testing.T) {
	skipIfNoDb(t)

	srcChat := time.Now().UnixNano()
	dstChat := srcChat + 1
	warnUserID := srcChat + 2
	staleWarnUserID := srcChat + 3
	fedOwnerID := srcChat + 4
	logChannelID := srcChat + 5
	require.NoError(t, chats.EnsureChatInDb(srcChat, "backup_source"))
	require.NoError(t, chats.EnsureChatInDb(dstChat, "backup_destination"))
	require.NoError(t, user.EnsureUserInDb(warnUserID, "", ""))
	require.NoError(t, user.EnsureUserInDb(staleWarnUserID, "", ""))
	t.Cleanup(func() {
		cleanupBackupChat(t, srcChat)
		cleanupBackupChat(t, dstChat)
		require.NoError(t, db.DB.Where("user_id IN ?", []int64{warnUserID, staleWarnUserID, fedOwnerID}).Delete(&models.User{}).Error)
	})

	buttons := models.ButtonArray{{Name: "docs", Url: "https://example.com", SameLine: true}}
	require.NoError(t, db.DB.Create(&models.AdminSettings{ChatId: srcChat, AnonAdmin: true}).Error)
	require.NoError(t, db.DB.Create(&models.AntifloodSettings{
		ChatId:                 srcChat,
		Limit:                  9,
		Action:                 "tmute",
		ActionSecs:             1800,
		DeleteAntifloodMessage: true,
	}).Error)
	require.NoError(t, db.DB.Create(&models.AntiRaidSettings{
		ChatID:                srcChat,
		RaidTime:              7777,
		RaidActionTime:        8888,
		AutoAntiRaidThreshold: 12,
	}).Error)
	require.NoError(t, db.DB.Create(&models.ApprovedUsers{
		ChatID: srcChat, UserID: 101, ApprovedBy: 202, Reason: "trusted",
	}).Error)
	require.NoError(t, db.DB.Create(&models.BlacklistSettings{
		ChatId: srcChat, Word: "scam", Action: "tban", ActionSecs: 86400, MatchMode: 5, Reason: "custom reason",
	}).Error)
	require.NoError(t, db.DB.Create(&models.ChatFilterOptions{ChatID: srcChat, CatchDisguised: true}).Error)
	require.NoError(t, db.DB.Create(&models.CaptchaSettings{
		ChatID: srcChat, Enabled: true, CaptchaMode: "text", Timeout: 9,
		FailureAction: "mute", MaxAttempts: 8,
	}).Error)
	require.NoError(t, db.DB.Create(&models.ConnectionChatSettings{
		ChatId: srcChat, AllowConnect: true,
	}).Error)
	require.NoError(t, db.DB.Model(&models.ConnectionChatSettings{}).
		Where("chat_id = ?", srcChat).
		Update("allow_connect", false).Error)
	require.NoError(t, db.DB.Create(&models.DisableChatSettings{
		ChatId: srcChat, DeleteCommands: true,
	}).Error)
	require.NoError(t, db.DB.Create(&models.DisableSettings{
		ChatId: srcChat, Command: "ban", Disabled: true,
	}).Error)
	require.NoError(t, db.DB.Model(&models.DisableSettings{}).
		Where("chat_id = ?", srcChat).
		Update("disabled", false).Error)
	require.NoError(t, db.DB.Create(&models.ChatFilters{
		ChatId: srcChat, KeyWord: "hello", FilterReply: "world", MsgType: 2,
		FileID: "filter-file", NoNotif: true, Buttons: buttons,
	}).Error)
	require.NoError(t, db.DB.Create(&models.GreetingSettings{
		ChatID:             srcChat,
		ShouldCleanService: true,
		ShouldAutoApprove:  true,
		WelcomeSettings: &models.WelcomeSettings{
			CleanWelcome: true, LastMsgId: 111, ShouldWelcome: true,
			WelcomeText: "welcome", FileID: "welcome-file", WelcomeType: 2, Button: buttons,
			MediaBelow: true, Once: true,
		},
		GoodbyeSettings: &models.GoodbyeSettings{
			CleanGoodbye: true, LastMsgId: 222, ShouldGoodbye: true,
			GoodbyeText: "goodbye", FileID: "goodbye-file", GoodbyeType: 3, Button: buttons,
			MediaBelow: true,
		},
	}).Error)
	require.NoError(t, db.DB.Model(&models.GreetingSettings{}).
		Where("chat_id = ?", srcChat).
		Update("welcome_enabled", false).Error)
	require.NoError(t, db.DB.Create(&models.ChatNewcomerSettings{
		ChatID: srcChat, NoLinks: true, NoForwards: true, NoMedia: true, NoMentions: true,
		AIOnlyRisky: true, ReactionGuard: true, RepeatAction: 2,
	}).Error)
	require.NoError(t, db.DB.Create(&models.LockSettings{
		ChatId: srcChat, LockType: "stickers", Locked: false,
	}).Error)
	require.NoError(t, db.DB.Create(&models.NotesSettings{ChatId: srcChat, Private: true}).Error)
	require.NoError(t, db.DB.Create(&models.Notes{
		ChatId: srcChat, NoteName: "policy", NoteContent: "read it", FileID: "note-file",
		MsgType: 4, Buttons: buttons, AdminOnly: true, PrivateOnly: true,
		GroupOnly: false, WebPreview: true, IsProtected: true, NoNotif: true,
	}).Error)
	require.NoError(t, db.DB.Model(&models.Notes{}).
		Where("chat_id = ?", srcChat).
		Update("web_preview", false).Error)
	require.NoError(t, db.DB.Create(&models.PinSettings{
		ChatId: srcChat, MsgId: 4242, CleanLinked: true, AntiChannelPin: true,
	}).Error)
	require.NoError(t, db.DB.Create(&models.Reactions{
		ChatID:       srcChat,
		Keyword:      "nice",
		Emoji:        "🔥",
		WordBoundary: true,
		MatchCaption: true,
		ChancePct:    35,
		CooldownSecs: 120,
	}).Error)
	require.NoError(t, db.DB.Create(&models.ReportChatSettings{
		ChatId: srcChat, Enabled: true, Status: true, BlockedList: models.Int64Array{303, 404},
	}).Error)
	require.NoError(t, db.DB.Model(&models.ReportChatSettings{}).
		Where("chat_id = ?", srcChat).
		Updates(map[string]interface{}{"enabled": false, "status": false}).Error)
	require.NoError(t, db.DB.Create(&models.RulesSettings{
		ChatId: srcChat, Rules: "be kind", RulesBtn: "Read", Private: true,
		FileID: "rules-file", MediaType: 4, Buttons: buttons, MediaBelow: true,
	}).Error)
	require.NoError(t, db.DB.Create(&models.WarnSettings{
		ChatId: srcChat, WarnLimit: 7, WarnMode: "tmute", WarnModeSecs: 7200, ExpiryDays: 30,
	}).Error)
	warnTimes := models.Int64Array{time.Now().Unix() - 2*86400, time.Now().Unix() - 3600}
	require.NoError(t, db.DB.Create(&models.Warns{
		UserId: warnUserID, ChatId: srcChat, NumWarns: 2, Reasons: models.StringArray{"one", "two"}, WarnTimes: warnTimes,
	}).Error)
	require.NoError(t, db.DB.Create(&models.ChatEventMessage{
		ChatID: srcChat, Event: eventmsg.EventBan, Dest: eventmsg.DestGroup,
		Text: "custom ban", FileID: "ban-photo", MediaType: db.PHOTO, Buttons: buttons, Silent: false,
	}).Error)
	require.NoError(t, db.DB.Create(&models.ChatEventMessage{
		ChatID: srcChat, Event: eventmsg.EventBan, Dest: eventmsg.DestPM,
		Text: "custom pm ban", Buttons: buttons, Silent: false,
	}).Error)
	require.NoError(t, db.DB.Create(&models.ChatEventMessageOptions{
		ChatID: srcChat, PMDetails: true, PMLog: true, PlainTone: true,
	}).Error)
	srcArchiveChatID := srcChat + 10
	dstArchiveChatID := srcChat + 11
	require.NoError(t, db.DB.Create(&models.ChatPresence{
		ChatID:             srcChat,
		ConsensusEnabled:   true,
		ConsensusThreshold: 7,
		RetractEnabled:     false,
		AIReactMode:        presence.AIReactModeMedium,
		CatStickerEnabled:  true,
		ArchiveEnabled:     true,
		ArchiveChatID:      srcArchiveChatID,
		ArchiveThreadID:    55,
		ArchiveThreshold:   9,
		ArchiveEmojiMode:   presence.ArchiveEmojiModeAll,
		ArchiveDelivery:    presence.ArchiveDeliveryForward,
		AmbientContext:     true,
		VocativeEnabled:    false,
		PMBriefReact:       true,
		ReferendumEnabled:  true,
		InspectEnabled:     false,
		ReactTranslate:     true,
		ReactHighlight:     true,
		RitualNight:        true,
		ActiveFloor:        true,
		ChimeMedia:         true,
		ChimeMediaDrop:     true,
		RitualMorningHour:  7,
		RitualNightHour:    23,
		RitualThreadID:     55,
		HolidaysEnabled:    true,
		HolidayCountry:     "ua",
		WeeklyDigest:       true,
		DigestWeekday:      3,
		DigestHour:         18,
		RoomMemoryEnabled:  true,
		BirthdaysEnabled:   true,
		BirthdayHour:       11,
		AvoidPhrases:       "cut\tas an ai",
		SummariesEnabled:   true,
		SlangEnabled:       true,
		MilestonesEnabled:  true,
		WelcomeBackEnabled: true,
	}).Error)
	require.NoError(t, db.DB.Create(&models.ChatPresence{
		ChatID:             dstChat,
		ConsensusEnabled:   false,
		ConsensusThreshold: 4,
		RetractEnabled:     true,
		AIReactMode:        presence.AIReactModeLow,
		CatStickerEnabled:  false,
		ArchiveEnabled:     false,
		ArchiveChatID:      dstArchiveChatID,
		ArchiveThreadID:    88,
		ArchiveThreshold:   3,
		ArchiveEmojiMode:   presence.ArchiveEmojiModePositive,
		ArchiveDelivery:    presence.ArchiveDeliveryCopy,
		AmbientContext:     false,
		VocativeEnabled:    true,
		PMBriefReact:       false,
		ReferendumEnabled:  false,
		InspectEnabled:     true,
		ReactRemind:        true,
		MediaBanter:        true,
		RitualMorning:      true,
		RitualMorningHour:  10,
		RitualNightHour:    20,
		RitualThreadID:     88,
		DigestWeekday:      5,
		DigestHour:         12,
		BirthdayHour:       7,
	}).Error)

	// Existing destination data must be replaced, not merged.
	require.NoError(t, db.DB.Create(&models.Reactions{
		ChatID: dstChat, Keyword: "stale", Emoji: "❌",
	}).Error)
	require.NoError(t, db.DB.Create(&models.ChatFilters{
		ChatId: dstChat, KeyWord: "stale", FilterReply: "stale",
	}).Error)
	require.NoError(t, db.DB.Create(&models.Warns{
		UserId: staleWarnUserID, ChatId: dstChat, NumWarns: 1, Reasons: models.StringArray{"stale"},
	}).Error)
	require.NoError(t, db.DB.Create(&models.ChatEventMessage{
		ChatID: dstChat, Event: eventmsg.EventKick, Dest: eventmsg.DestGroup, Text: "stale kick",
	}).Error)
	_, err := lorebook.Add(context.Background(), srcChat, lorebook.Entry{
		Title:         "Vault",
		Keys:          []string{"vault", "убежище"},
		SecondaryKeys: []string{"door"},
		Logic:         lorebook.LogicAll,
		ChancePct:     50,
		Sticky:        5,
		Cooldown:      10,
		Delay:         2,
		Content:       "Sector 4 manual",
		Always:        true,
		Enabled:       false,
	}, 42)
	require.NoError(t, err)
	_, err = lorebook.Add(context.Background(), dstChat, lorebook.Entry{
		Title: "StaleEntry", Keys: []string{"old"}, ChancePct: 100, Content: "stale", Enabled: true,
	}, 1)
	require.NoError(t, err)

	fed, err := federations.CreateFederation(fedOwnerID, "Backup Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	require.NoError(t, federations.JoinFed(srcChat, "backup_source", fed.FedID))
	require.NoError(t, federations.SetQuietFed(srcChat, true))
	require.NoError(t, logchannels.Set(srcChat, "backup_source", logChannelID))
	require.NoError(t, logchannels.SetCategory(srcChat, "admin", false))
	require.NoError(t, logchannels.SetCategory(srcChat, "chat", false))
	require.NoError(t, logchannels.SetCategory(srcChat, "messages", true))
	// An import never takes the source's log channel: the target keeps its own and takes the categories.
	dstLogChannelID := srcChat + 6
	require.NoError(t, logchannels.Set(dstChat, "backup_destination", dstLogChannelID))

	exported, err := ExportChatData(srcChat, "source", 42, nil)
	require.NoError(t, err)
	require.Len(t, exported.Data, len(AllExportableModules()))

	raw, err := exported.ToJSON()
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "archive_chat_id", "export must omit archive_chat_id")
	assert.NotContains(t, string(raw), "archive_thread_id", "export must omit archive_thread_id")
	assert.NotContains(t, string(raw), "ritual_thread_id", "export must omit ritual_thread_id")
	decoded, err := BackupFormatFromJSON(raw)
	require.NoError(t, err)
	require.NoError(t, ImportChatData(dstChat, decoded, nil))

	adminData, err := exportAdminData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, adminData.AdminSettings)
	assert.True(t, adminData.AdminSettings.AnonAdmin)

	antifloodData, err := exportAntifloodData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, antifloodData.Settings)
	assert.Equal(t, 9, antifloodData.Settings.Limit)
	assert.Equal(t, "tmute", antifloodData.Settings.Action)
	assert.Equal(t, 1800, antifloodData.Settings.ActionSecs)
	assert.True(t, antifloodData.Settings.DeleteAntifloodMessage)

	antiraidData, err := exportAntiraidData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, antiraidData.Settings)
	assert.Equal(t, 7777, antiraidData.Settings.RaidTime)
	assert.Equal(t, 8888, antiraidData.Settings.RaidActionTime)
	assert.Equal(t, 12, antiraidData.Settings.AutoAntiRaidThreshold)

	approvalsData, err := exportApprovalsData(dstChat)
	require.NoError(t, err)
	require.Len(t, approvalsData.ApprovedUsers, 1)
	assert.Equal(t, int64(101), approvalsData.ApprovedUsers[0].UserID)
	assert.Equal(t, int64(202), approvalsData.ApprovedUsers[0].ApprovedBy)
	assert.Equal(t, "trusted", approvalsData.ApprovedUsers[0].Reason)

	blacklistsData, err := exportBlacklistsData(dstChat)
	require.NoError(t, err)
	require.Len(t, blacklistsData.Entries, 1)
	assert.Equal(t, "scam", blacklistsData.Entries[0].Word)
	assert.Equal(t, "tban", blacklistsData.Entries[0].Action)
	assert.Equal(t, 86400, blacklistsData.Entries[0].ActionSecs)
	assert.Equal(t, 5, blacklistsData.Entries[0].MatchMode)
	assert.Equal(t, "custom reason", blacklistsData.Entries[0].Reason)
	assert.True(t, blacklistsData.CatchDisguised)

	newcomersData, err := exportNewcomersData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, newcomersData.Settings)
	got := *newcomersData.Settings
	got.UpdatedAt = time.Time{}
	assert.Equal(t, models.ChatNewcomerSettings{
		ChatID: dstChat, NoLinks: true, NoForwards: true, NoMedia: true, NoMentions: true,
		AIOnlyRisky: true, ReactionGuard: true, RepeatAction: 2,
	}, got)

	captchaData, err := exportCaptchaData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, captchaData.Settings)
	assert.True(t, captchaData.Settings.Enabled)
	assert.Equal(t, "text", captchaData.Settings.CaptchaMode)
	assert.Equal(t, 9, captchaData.Settings.Timeout)
	assert.Equal(t, "mute", captchaData.Settings.FailureAction)
	assert.Equal(t, 8, captchaData.Settings.MaxAttempts)

	connectionsData, err := exportConnectionsData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, connectionsData.Settings)
	assert.False(t, connectionsData.Settings.AllowConnect)

	disablingData, err := exportDisablingData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, disablingData.ChatSettings)
	assert.True(t, disablingData.ChatSettings.DeleteCommands)
	require.Len(t, disablingData.Commands, 1)
	assert.Equal(t, "ban", disablingData.Commands[0].Command)
	assert.False(t, disablingData.Commands[0].Disabled)

	filtersData, err := exportFiltersData(dstChat)
	require.NoError(t, err)
	require.Len(t, filtersData.Filters, 1)
	assert.Equal(t, "hello", filtersData.Filters[0].KeyWord)
	assert.Equal(t, "world", filtersData.Filters[0].FilterReply)
	assert.Equal(t, 2, filtersData.Filters[0].MsgType)
	assert.Equal(t, "filter-file", filtersData.Filters[0].FileID)
	assert.True(t, filtersData.Filters[0].NoNotif)
	assert.Equal(t, buttons, filtersData.Filters[0].Buttons)

	greetingsData, err := exportGreetingsData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, greetingsData.Settings)
	assert.True(t, greetingsData.Settings.ShouldCleanService)
	assert.True(t, greetingsData.Settings.ShouldAutoApprove)
	require.NotNil(t, greetingsData.Settings.WelcomeSettings)
	assert.True(t, greetingsData.Settings.WelcomeSettings.CleanWelcome)
	assert.Zero(t, greetingsData.Settings.WelcomeSettings.LastMsgId, "the last welcome ID is not exported")
	assert.False(t, greetingsData.Settings.WelcomeSettings.ShouldWelcome)
	assert.Equal(t, "welcome", greetingsData.Settings.WelcomeSettings.WelcomeText)
	assert.Equal(t, "welcome-file", greetingsData.Settings.WelcomeSettings.FileID)
	assert.Equal(t, 2, greetingsData.Settings.WelcomeSettings.WelcomeType)
	assert.Equal(t, buttons, greetingsData.Settings.WelcomeSettings.Button)
	assert.True(t, greetingsData.Settings.WelcomeSettings.MediaBelow)
	assert.True(t, greetingsData.Settings.WelcomeSettings.Once)
	require.NotNil(t, greetingsData.Settings.GoodbyeSettings)
	assert.True(t, greetingsData.Settings.GoodbyeSettings.CleanGoodbye)
	assert.Zero(t, greetingsData.Settings.GoodbyeSettings.LastMsgId, "the last goodbye ID is not exported")
	assert.True(t, greetingsData.Settings.GoodbyeSettings.ShouldGoodbye)
	assert.Equal(t, "goodbye", greetingsData.Settings.GoodbyeSettings.GoodbyeText)
	assert.Equal(t, "goodbye-file", greetingsData.Settings.GoodbyeSettings.FileID)
	assert.Equal(t, 3, greetingsData.Settings.GoodbyeSettings.GoodbyeType)
	assert.Equal(t, buttons, greetingsData.Settings.GoodbyeSettings.Button)
	assert.True(t, greetingsData.Settings.GoodbyeSettings.MediaBelow)

	locksData, err := exportLocksData(dstChat)
	require.NoError(t, err)
	require.Len(t, locksData.Locks, 1)
	assert.Equal(t, "stickers", locksData.Locks[0].LockType)
	assert.False(t, locksData.Locks[0].Locked)

	notesData, err := exportNotesData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, notesData.Settings)
	assert.True(t, notesData.Settings.Private)
	require.Len(t, notesData.Notes, 1)
	note := notesData.Notes[0]
	assert.Equal(t, "policy", note.NoteName)
	assert.Equal(t, "read it", note.NoteContent)
	assert.Equal(t, "note-file", note.FileID)
	assert.Equal(t, 4, note.MsgType)
	assert.Equal(t, buttons, note.Buttons)
	assert.True(t, note.AdminOnly)
	assert.True(t, note.PrivateOnly)
	assert.False(t, note.GroupOnly)
	assert.False(t, note.WebPreview)
	assert.True(t, note.IsProtected)
	assert.True(t, note.NoNotif)

	pinsData, err := exportPinsData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, pinsData.Settings)
	assert.Equal(t, int64(4242), pinsData.Settings.MsgId)
	assert.True(t, pinsData.Settings.CleanLinked)
	assert.True(t, pinsData.Settings.AntiChannelPin)

	reactionsData, err := exportReactionsData(dstChat)
	require.NoError(t, err)
	require.Len(t, reactionsData.Reactions, 1)
	assert.Equal(t, "nice", reactionsData.Reactions[0].Keyword)
	assert.Equal(t, "🔥", reactionsData.Reactions[0].Emoji)
	assert.True(t, reactionsData.Reactions[0].WordBoundary)
	assert.True(t, reactionsData.Reactions[0].MatchCaption)
	assert.Equal(t, int16(35), reactionsData.Reactions[0].ChancePct)
	assert.Equal(t, 120, reactionsData.Reactions[0].CooldownSecs)

	reportsData, err := exportReportsData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, reportsData.Settings)
	assert.False(t, reportsData.Settings.Enabled)
	assert.False(t, reportsData.Settings.Status)
	assert.Equal(t, models.Int64Array{303, 404}, reportsData.Settings.BlockedList)

	rulesData, err := exportRulesData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, rulesData.Settings)
	assert.Equal(t, "be kind", rulesData.Settings.Rules)
	assert.Equal(t, "Read", rulesData.Settings.RulesBtn)
	assert.True(t, rulesData.Settings.Private)
	assert.Equal(t, "rules-file", rulesData.Settings.FileID)
	assert.Equal(t, 4, rulesData.Settings.MediaType)
	assert.Equal(t, buttons, rulesData.Settings.Buttons)
	assert.True(t, rulesData.Settings.MediaBelow)

	warnsData, err := exportWarnsData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, warnsData.WarnSettings)
	assert.Equal(t, 7, warnsData.WarnSettings.WarnLimit)
	assert.Equal(t, "tmute", warnsData.WarnSettings.WarnMode)
	assert.Equal(t, 7200, warnsData.WarnSettings.WarnModeSecs)
	assert.Equal(t, 30, warnsData.WarnSettings.ExpiryDays)
	require.Len(t, warnsData.Warns, 1)
	assert.Equal(t, warnUserID, warnsData.Warns[0].UserId)
	assert.Equal(t, 2, warnsData.Warns[0].NumWarns)
	assert.Equal(t, models.StringArray{"one", "two"}, warnsData.Warns[0].Reasons)
	assert.Equal(t, warnTimes, warnsData.Warns[0].WarnTimes)

	fedsData, err := exportFederationsData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, fedsData.Membership)
	assert.Equal(t, fed.FedID, fedsData.Membership.FedID)
	assert.True(t, fedsData.Membership.Quiet)

	logsData, err := exportLogChannelsData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, logsData.Settings)
	assert.Equal(t, dstLogChannelID, logsData.Settings.LogChannelID)
	assert.False(t, logsData.Settings.CatAdmin)
	assert.True(t, logsData.Settings.CatReports)
	assert.False(t, logsData.Settings.CatChat)
	assert.True(t, logsData.Settings.CatNames)
	assert.True(t, logsData.Settings.CatMessages)

	messagesData, err := exportMessagesData(dstChat)
	require.NoError(t, err)
	require.Len(t, messagesData.Messages, 2, "stale destination custom message must be replaced")
	assert.Equal(t, eventmsg.EventBan, messagesData.Messages[0].Event)
	assert.Equal(t, eventmsg.DestGroup, messagesData.Messages[0].Dest)
	assert.Equal(t, "custom ban", messagesData.Messages[0].Text)
	assert.Equal(t, "ban-photo", messagesData.Messages[0].FileID)
	assert.Equal(t, db.PHOTO, messagesData.Messages[0].MediaType)
	assert.Equal(t, buttons, messagesData.Messages[0].Buttons)
	assert.False(t, messagesData.Messages[0].Silent)
	assert.Equal(t, eventmsg.EventBan, messagesData.Messages[1].Event)
	assert.Equal(t, eventmsg.DestPM, messagesData.Messages[1].Dest)
	assert.Equal(t, "custom pm ban", messagesData.Messages[1].Text)
	assert.Empty(t, messagesData.Messages[1].FileID)
	assert.Zero(t, messagesData.Messages[1].MediaType)
	assert.Equal(t, buttons, messagesData.Messages[1].Buttons)
	assert.False(t, messagesData.Messages[1].Silent)
	require.NotNil(t, messagesData.Options)
	assert.True(t, messagesData.Options.PMDetails)
	assert.True(t, messagesData.Options.PMLog)
	assert.True(t, messagesData.Options.PlainTone)

	presenceData, err := exportPresenceData(dstChat)
	require.NoError(t, err)
	require.NotNil(t, presenceData.Settings)
	assert.True(t, presenceData.Settings.ConsensusEnabled)
	assert.Equal(t, 7, presenceData.Settings.ConsensusThreshold)
	assert.False(t, presenceData.Settings.RetractEnabled)
	assert.Equal(t, presence.AIReactModeMedium, presenceData.Settings.AIReactMode)
	assert.True(t, presenceData.Settings.CatStickerEnabled)
	assert.True(t, presenceData.Settings.ArchiveEnabled)
	assert.Equal(t, 9, presenceData.Settings.ArchiveThreshold)
	assert.Equal(t, presence.ArchiveEmojiModeAll, presenceData.Settings.ArchiveEmojiMode)
	assert.Equal(t, presence.ArchiveDeliveryForward, presenceData.Settings.ArchiveDelivery)
	assert.True(t, presenceData.Settings.AmbientContext)
	assert.False(t, presenceData.Settings.VocativeEnabled)
	assert.True(t, presenceData.Settings.PMBriefReact)
	assert.True(t, presenceData.Settings.ReferendumEnabled)
	assert.False(t, presenceData.Settings.InspectEnabled)
	assert.True(t, presenceData.Settings.ActiveFloor)
	assert.True(t, presenceData.Settings.ChimeMedia)
	assert.True(t, presenceData.Settings.ChimeMediaDrop)
	assert.Equal(t, 7, presenceData.Settings.RitualMorningHour)
	assert.Equal(t, 23, presenceData.Settings.RitualNightHour)
	assert.True(t, presenceData.Settings.WeeklyDigest)
	assert.Equal(t, 3, presenceData.Settings.DigestWeekday)
	assert.Equal(t, 18, presenceData.Settings.DigestHour)
	assert.True(t, presenceData.Settings.RoomMemoryEnabled)
	// The three Phase 47 switches and the birthday hour are replaced by the source's like every portable field.
	assert.True(t, presenceData.Settings.BirthdaysEnabled)
	assert.True(t, presenceData.Settings.MilestonesEnabled)
	assert.True(t, presenceData.Settings.WelcomeBackEnabled)
	assert.Equal(t, 11, presenceData.Settings.BirthdayHour)
	assert.Equal(t, "cut\tas an ai", presenceData.Settings.AvoidPhrases)
	assert.True(t, presenceData.Settings.SummariesEnabled)
	assert.True(t, presenceData.Settings.SlangEnabled)
	assert.True(t, presenceData.Settings.HolidaysEnabled)
	assert.Equal(t, "ua", presenceData.Settings.HolidayCountry)

	dstPresenceRow, err := findChatSetting[models.ChatPresence](dstChat)
	require.NoError(t, err)
	require.NotNil(t, dstPresenceRow)
	assert.Equal(t, dstArchiveChatID, dstPresenceRow.ArchiveChatID, "destination archive_chat_id must be preserved")
	assert.Equal(t, int64(88), dstPresenceRow.ArchiveThreadID, "destination archive_thread_id must be preserved")
	assert.Equal(t, int64(88), dstPresenceRow.RitualThreadID, "destination ritual_thread_id must be preserved")
	// The six Shows Up switches (Phase 39) are replaced by the source's, like every portable field.
	assert.True(t, dstPresenceRow.ReactTranslate)
	assert.False(t, dstPresenceRow.ReactRemind)
	assert.True(t, dstPresenceRow.ReactHighlight)
	assert.False(t, dstPresenceRow.MediaBanter)
	assert.False(t, dstPresenceRow.RitualMorning)
	assert.True(t, dstPresenceRow.RitualNight)
	assert.True(t, dstPresenceRow.RoomMemoryEnabled, "room_memory_enabled is replaced by the source's like every portable field")
	assert.True(t, dstPresenceRow.SummariesEnabled)
	assert.True(t, dstPresenceRow.SlangEnabled)
	assert.True(t, dstPresenceRow.HolidaysEnabled)
	assert.Equal(t, "ua", dstPresenceRow.HolidayCountry)

	lbExportedRaw, err := json.Marshal(decoded.Data[BackupModuleLorebook])
	require.NoError(t, err)
	assert.NotContains(t, string(lbExportedRaw), `"id"`)
	assert.NotContains(t, string(lbExportedRaw), "created_by")
	assert.NotContains(t, string(lbExportedRaw), "updated_at")
	dstBook, err := lorebook.GetFresh(context.Background(), dstChat)
	require.NoError(t, err)
	require.Len(t, dstBook.Entries, 1)
	assert.Equal(t, "Vault", dstBook.Entries[0].Title)
	assert.Equal(t, []string{"vault", "убежище"}, dstBook.Entries[0].Keys)
	assert.Equal(t, []string{"door"}, dstBook.Entries[0].SecondaryKeys)
	assert.Equal(t, lorebook.LogicAll, dstBook.Entries[0].Logic)
	assert.Equal(t, 50, dstBook.Entries[0].ChancePct)
	assert.Equal(t, 5, dstBook.Entries[0].Sticky)
	assert.Equal(t, 10, dstBook.Entries[0].Cooldown)
	assert.Equal(t, 2, dstBook.Entries[0].Delay)
	assert.Equal(t, "Sector 4 manual", dstBook.Entries[0].Content)
	assert.True(t, dstBook.Entries[0].Always)
	assert.False(t, dstBook.Entries[0].Enabled)
}

func TestExportChatDataReturnsDatabaseErrors(t *testing.T) {
	original := db.DB
	db.DB = nil
	t.Cleanup(func() { db.DB = original })

	_, err := ExportChatData(1, "chat", 2, []string{BackupModuleFilters})
	require.ErrorContains(t, err, "database not initialized")
}

func TestImportChatDataRollsBackEarlierModules(t *testing.T) {
	skipIfNoDb(t)

	chatID := time.Now().UnixNano()
	require.NoError(t, chats.EnsureChatInDb(chatID, "backup_atomicity"))
	t.Cleanup(func() { cleanupBackupChat(t, chatID) })
	require.NoError(t, db.DB.Create(&models.RulesSettings{
		ChatId: chatID, Rules: "original",
	}).Error)

	backup := NewBackupFormat(chatID, "chat", 1, []string{BackupModuleRules, BackupModuleCaptcha})
	backup.Data[BackupModuleRules] = map[string]interface{}{
		"settings": map[string]interface{}{"rules": "replacement"},
	}
	backup.Data[BackupModuleCaptcha] = map[string]interface{}{
		"settings": map[string]interface{}{
			"enabled": true, "captcha_mode": "invalid", "timeout": 2,
			"failure_action": "kick", "max_attempts": 3,
		},
	}

	require.Error(t, ImportChatData(chatID, backup, nil))
	settings, err := findChatSetting[models.RulesSettings](chatID)
	require.NoError(t, err)
	require.NotNil(t, settings)
	assert.Equal(t, "original", settings.Rules)
}

func TestImportWarnsCreatesMissingParents(t *testing.T) {
	skipIfNoDb(t)

	chatID := time.Now().UnixNano()
	userID := chatID + 1
	t.Cleanup(func() {
		cleanupBackupChat(t, chatID)
		require.NoError(t, db.DB.Where("user_id = ?", userID).Delete(&models.User{}).Error)
	})

	bkp := NewBackupFormat(chatID, "fresh", 1, []string{BackupModuleWarns})
	bkp.Data[BackupModuleWarns] = map[string]interface{}{
		"warn_settings": map[string]interface{}{"warn_limit": 3, "warn_mode": "mute"},
		"warns": []interface{}{
			map[string]interface{}{"user_id": userID, "num_warns": 1, "warns": []interface{}{"reason"}},
		},
	}
	require.NoError(t, ImportChatData(chatID, bkp, nil))

	require.NoError(t, db.DB.Where("chat_id = ?", chatID).Take(&models.Chat{}).Error)
	require.NoError(t, db.DB.Where("user_id = ?", userID).Take(&models.User{}).Error)
	require.NoError(t, db.DB.Where("chat_id = ? AND user_id = ?", chatID, userID).Take(&models.Warns{}).Error)
}

func TestLegacyBackupPreservesFieldsThatVersionDidNotExport(t *testing.T) {
	skipIfNoDb(t)

	chatID := time.Now().UnixNano()
	warnUserID := chatID + 1
	require.NoError(t, chats.EnsureChatInDb(chatID, "legacy_backup"))
	require.NoError(t, user.EnsureUserInDb(warnUserID, "", ""))
	t.Cleanup(func() {
		cleanupBackupChat(t, chatID)
		require.NoError(t, db.DB.Where("user_id = ?", warnUserID).Delete(&models.User{}).Error)
	})
	require.NoError(t, db.DB.Create(&models.NotesSettings{ChatId: chatID, Private: true}).Error)
	require.NoError(t, db.DB.Create(&models.Notes{
		ChatId: chatID, NoteName: "old", NoteContent: "old",
	}).Error)
	require.NoError(t, db.DB.Create(&models.WarnSettings{
		ChatId: chatID, WarnLimit: 3, WarnMode: "mute",
	}).Error)
	require.NoError(t, db.DB.Create(&models.Warns{
		ChatId: chatID, UserId: warnUserID, NumWarns: 2, Reasons: models.StringArray{"one", "two"},
	}).Error)

	raw := fmt.Sprintf(`{
		"version":"1.0",
		"bot_name":"Xenobot-72",
		"chat_id":%d,
		"modules":["notes","warns"],
		"data":{
			"notes":{"notes":[{"note_name":"new","note_content":"new"}]},
			"warns":{"warn_settings":{"warn_limit":7,"warn_mode":"kick"}}
		}
	}`, chatID)
	legacy, err := BackupFormatFromJSON([]byte(raw))
	require.NoError(t, err)
	require.NoError(t, ImportChatData(chatID, legacy, nil))

	noteSettings, err := findChatSetting[models.NotesSettings](chatID)
	require.NoError(t, err)
	require.NotNil(t, noteSettings)
	assert.True(t, noteSettings.Private)
	notes, err := findChatRows[models.Notes](chatID)
	require.NoError(t, err)
	require.Len(t, notes, 1)
	assert.Equal(t, "new", notes[0].NoteName)

	warnSettings, err := findChatSetting[models.WarnSettings](chatID)
	require.NoError(t, err)
	require.NotNil(t, warnSettings)
	assert.Equal(t, 7, warnSettings.WarnLimit)
	warnRows, err := findChatRows[models.Warns](chatID)
	require.NoError(t, err)
	require.Len(t, warnRows, 1)
	assert.Equal(t, warnUserID, warnRows[0].UserId)
}
