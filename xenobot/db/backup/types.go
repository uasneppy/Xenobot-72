package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

const (
	BackupFormatVersion = "1.1"
	legacyFormatVersion = "1.0"
)

type BackupFormat struct {
	Version    string                 `json:"version"`
	ExportedAt time.Time              `json:"exported_at"`
	BotName    string                 `json:"bot_name"`
	ChatID     int64                  `json:"chat_id"`
	ChatName   string                 `json:"chat_name"`
	ExportedBy int64                  `json:"exported_by"`
	Modules    []string               `json:"modules"`
	Data       map[string]interface{} `json:"data"`
}

func NewBackupFormat(chatID int64, chatName string, exportedBy int64, modules []string) *BackupFormat {
	return &BackupFormat{
		Version:    BackupFormatVersion,
		ExportedAt: time.Now().UTC(),
		BotName:    "Xenobot-72",
		ChatID:     chatID,
		ChatName:   chatName,
		ExportedBy: exportedBy,
		Modules:    modules,
		Data:       make(map[string]interface{}),
	}
}

// Validate checks the structure of a backup before it is imported. The bot name is informational
// only: it must be present, and it must stay unchecked against any constant, so that exports made
// under the bot's earlier name keep importing.
func (b *BackupFormat) Validate() error {
	if b == nil {
		return fmt.Errorf("backup cannot be nil")
	}
	if b.Version == "" {
		return fmt.Errorf("backup version is required")
	}
	if b.BotName == "" {
		return fmt.Errorf("bot name is required")
	}
	if b.ChatID == 0 {
		return fmt.Errorf("chat ID is required")
	}
	if len(b.Modules) == 0 {
		return fmt.Errorf("at least one module must be specified")
	}
	if b.Data == nil {
		return fmt.Errorf("data field cannot be nil")
	}
	seen := make(map[string]struct{}, len(b.Modules))
	for _, module := range b.Modules {
		if !IsValidModule(module) {
			return fmt.Errorf("unknown module: %s", module)
		}
		if _, dup := seen[module]; dup {
			return fmt.Errorf("duplicate module: %s", module)
		}
		seen[module] = struct{}{}
		if _, ok := b.Data[module]; !ok {
			return fmt.Errorf("missing data for module: %s", module)
		}
	}
	return nil
}

func (b *BackupFormat) IsCompatibleVersion() bool {
	return b.Version == BackupFormatVersion || b.Version == legacyFormatVersion
}

func (b *BackupFormat) ToJSON() ([]byte, error) {
	return json.MarshalIndent(b, "", "  ")
}

// maxBackupValues is the most JSON values a backup file may hold. Decoding one costs up to some 100
// bytes whatever its size in the file, so a small file of millions of empty lists would otherwise
// take hundreds of megabytes.
const maxBackupValues = 300_000

// ErrBackupTooComplex is returned for a file with more than maxBackupValues values.
var ErrBackupTooComplex = errors.New("failed to parse backup file: too many values")

// jsonValuesWithin reports whether data holds at most limit JSON values and keys, counted by the
// marks outside strings that start or separate them, without decoding anything.
func jsonValuesWithin(data []byte, limit int) bool {
	count, inString := 0, false
	for i := 0; i < len(data); i++ {
		switch c := data[i]; {
		case inString && c == '\\':
			i++
		case c == '"':
			inString = !inString
		case !inString && (c == '[' || c == '{' || c == ',' || c == ':'):
			if count++; count > limit {
				return false
			}
		}
	}
	return true
}

func BackupFormatFromJSON(data []byte) (*BackupFormat, error) {
	if !jsonValuesWithin(data, maxBackupValues) {
		return nil, ErrBackupTooComplex
	}
	var backup BackupFormat
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&backup); err != nil {
		return nil, fmt.Errorf("failed to parse backup file: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("failed to parse backup file: trailing data")
	}
	return &backup, nil
}

const (
	BackupModuleAdmin       = "admin"
	BackupModuleAntiflood   = "antiflood"
	BackupModuleAntiraid    = "antiraid"
	BackupModuleApprovals   = "approvals"
	BackupModuleBlacklists  = "blacklists"
	BackupModuleCaptcha     = "captcha"
	BackupModuleConnections = "connections"
	BackupModuleDisabling   = "disabling"
	BackupModuleFilters     = "filters"
	BackupModuleGreetings   = "greetings"
	BackupModuleLocks       = "locks"
	BackupModuleNotes       = "notes"
	BackupModulePins        = "pins"
	BackupModuleReactions   = "reactions"
	BackupModuleReports     = "reports"
	BackupModuleRules       = "rules"
	BackupModuleWarns       = "warns"
	BackupModuleFederations = "federations"
	BackupModuleLogChannels = "logchannels"
	BackupModuleMessages    = "messages"
	BackupModulePresence    = "presence"
	BackupModuleLorebook    = "lorebook"
	BackupModuleNewcomers   = "newcomers"
)

func AllExportableModules() []string {
	return []string{
		BackupModuleAdmin,
		BackupModuleAntiflood,
		BackupModuleAntiraid,
		BackupModuleApprovals,
		BackupModuleBlacklists,
		BackupModuleCaptcha,
		BackupModuleConnections,
		BackupModuleDisabling,
		BackupModuleFilters,
		BackupModuleGreetings,
		BackupModuleLocks,
		BackupModuleNotes,
		BackupModulePins,
		BackupModuleReactions,
		BackupModuleReports,
		BackupModuleRules,
		BackupModuleWarns,
		BackupModuleFederations,
		BackupModuleLogChannels,
		BackupModuleMessages,
		BackupModulePresence,
		BackupModuleLorebook,
		BackupModuleNewcomers,
	}
}

func IsValidModule(module string) bool {
	for _, m := range AllExportableModules() {
		if m == module {
			return true
		}
	}
	return false
}

type AdminBackup struct {
	AdminSettings      *models.AdminSettings          `json:"admin_settings,omitempty"`
	AntifloodSettings  *models.AntifloodSettings      `json:"antiflood_settings,omitempty"`
	BlacklistMode      string                         `json:"blacklist_mode,omitempty"`
	CaptchaSettings    *models.CaptchaSettings        `json:"captcha_settings,omitempty"`
	ConnectionSettings *models.ConnectionChatSettings `json:"connection_settings,omitempty"`
}

type SettingBackup[T any] struct {
	Settings *T `json:"settings,omitempty"`
}

type AntifloodBackup = SettingBackup[models.AntifloodSettings]

// NewcomersBackup carries a group's newcomer, repeat and reaction rules, never who joined.
type NewcomersBackup = SettingBackup[models.ChatNewcomerSettings]

type BlacklistsBackup struct {
	Settings      *models.BlacklistSettings  `json:"settings,omitempty"`
	BlacklistMode string                     `json:"blacklist_mode,omitempty"`
	Entries       []models.BlacklistSettings `json:"entries,omitempty"`
	// CatchDisguised is the Catch disguised words switch; absent means off.
	CatchDisguised bool `json:"catch_disguised,omitempty"`
}

type CaptchaBackup = SettingBackup[models.CaptchaSettings]

type ConnectionsBackup = SettingBackup[models.ConnectionChatSettings]

type DisablingBackup struct {
	ChatSettings *models.DisableChatSettings `json:"chat_settings,omitempty"`
	Commands     []models.DisableSettings    `json:"commands,omitempty"`
}

type FiltersBackup struct {
	Filters []models.ChatFilters `json:"filters,omitempty"`
}

type GreetingsBackup = SettingBackup[models.GreetingSettings]

type LocksBackup struct {
	Locks []models.LockSettings `json:"locks,omitempty"`
}

type NotesBackup struct {
	Settings *models.NotesSettings `json:"settings,omitempty"`
	Notes    []models.Notes        `json:"notes,omitempty"`
}

type PinsBackup = SettingBackup[models.PinSettings]

type ReportsBackup = SettingBackup[models.ReportChatSettings]

type RulesBackup = SettingBackup[models.RulesSettings]

type WarnsBackup struct {
	WarnSettings *models.WarnSettings `json:"warn_settings,omitempty"`
	Warns        []models.Warns       `json:"warns,omitempty"`
}

type AntiraidBackup = SettingBackup[models.AntiRaidSettings]

type ApprovalsBackup struct {
	ApprovedUsers []models.ApprovedUsers `json:"approved_users,omitempty"`
}

type ReactionsBackup struct {
	Reactions []models.Reactions `json:"reactions,omitempty"`
}

type FederationsBackup struct {
	Membership *models.FederationChat `json:"membership,omitempty"`
}

type LogChannelsBackup = SettingBackup[models.LogChannel]

type MessagesBackup struct {
	Messages []models.ChatEventMessage       `json:"messages,omitempty"`
	Options  *models.ChatEventMessageOptions `json:"options,omitempty"`
}

// PresencePortableBackup holds the portable fields of chat_presence, explicitly
// omitting archive_chat_id and archive_thread_id so destination targets never leak
// or get overwritten across chats.
type PresencePortableBackup struct {
	ConsensusEnabled   bool   `json:"consensus_enabled"`
	ConsensusThreshold int    `json:"consensus_threshold"`
	RetractEnabled     bool   `json:"retract_enabled"`
	AIReactMode        string `json:"ai_react_mode"`
	CatStickerEnabled  bool   `json:"cat_sticker_enabled"`
	ArchiveEnabled     bool   `json:"archive_enabled"`
	ArchiveThreshold   int    `json:"archive_threshold"`
	ArchiveEmojiMode   string `json:"archive_emoji_mode"`
	ArchiveDelivery    string `json:"archive_delivery"`
	AmbientContext     bool   `json:"ambient_context"`
	VocativeEnabled    bool   `json:"vocative_enabled"`
	PMBriefReact       bool   `json:"pm_brief_react"`
	ReferendumEnabled  bool   `json:"referendum_enabled"`
	InspectEnabled     bool   `json:"inspect_enabled"`
	// The personality fields are omitted at their defaults, so a group that never set them exports
	// the file it always did and an old file imports them as defaults.
	ReactTextFreq    int    `json:"react_text_freq,omitempty"`
	ReactStickerFreq int    `json:"react_sticker_freq,omitempty"`
	ReactPhotoFreq   int    `json:"react_photo_freq,omitempty"`
	ReactTopics      string `json:"react_topics,omitempty"`
	BotNames         string `json:"bot_names,omitempty"`
	// The speaking fields (Phase 37) are omitted at their defaults for the same reason.
	ChimeMode     int    `json:"chime_mode,omitempty"`
	Tone          int    `json:"tone,omitempty"`
	VoiceMatch    bool   `json:"voice_match,omitempty"`
	ChimeTopics   string `json:"chime_topics,omitempty"`
	CharacterCard string `json:"character_card,omitempty"`
	// AvoidPhrases (Phase 48) is omitted when empty.
	AvoidPhrases string `json:"avoid_phrases,omitempty"`
	// The Remembers switches (Phase 38, extended Phase 49) are omitted when off; only the booleans travel, never lore, summaries or follow-ups.
	LoreEnabled      bool `json:"lore_enabled,omitempty"`
	SlangEnabled     bool `json:"slang_enabled,omitempty"` // Group slang (Phase 56): the switch only, never a suggestion.
	SummariesEnabled bool `json:"summaries_enabled,omitempty"`
	FollowupsEnabled bool `json:"followups_enabled,omitempty"`
	// The six Shows Up switches (Phase 39) are omitted when off; only the booleans travel, never a reminder
	// or a sticker or GIF the admins added.
	ReactTranslate bool `json:"react_translate,omitempty"`
	ReactRemind    bool `json:"react_remind,omitempty"`
	ReactHighlight bool `json:"react_highlight,omitempty"`
	MediaBanter    bool `json:"media_banter,omitempty"`
	RitualMorning  bool `json:"ritual_morning,omitempty"`
	RitualNight    bool `json:"ritual_night,omitempty"`
	// Phase 45 (Natural Presence Upgrade): omitted at defaults so plain-chat exports stay byte-compatible.
	// ritual_thread_id is excluded like archive_chat_id and archive_thread_id.
	ActiveFloor       bool `json:"active_floor,omitempty"`
	ChimeMedia        bool `json:"chime_media,omitempty"`
	ChimeMediaDrop    bool `json:"chime_media_drop,omitempty"`
	RitualMorningHour int  `json:"ritual_morning_hour,omitempty"`
	RitualNightHour   int  `json:"ritual_night_hour,omitempty"`
	WeeklyDigest      bool `json:"weekly_digest,omitempty"`
	DigestWeekday     int  `json:"digest_weekday,omitempty"`
	DigestHour        int  `json:"digest_hour,omitempty"`
	// Phase 46: opt-in room-life memory switch; omitted when off so older exports stay byte-compatible.
	RoomMemoryEnabled bool `json:"room_memory_enabled,omitempty"`
	// Phase 47: birthday, milestone and welcome-back switches and the birthday hour; all omitted at their
	// defaults (off, hour 9) so an untouched group exports today's file. No birthday, milestone or activity row
	// is ever exported.
	BirthdaysEnabled   bool `json:"birthdays_enabled,omitempty"`
	BirthdayHour       int  `json:"birthday_hour,omitempty"`
	MilestonesEnabled  bool `json:"milestones_enabled,omitempty"`
	WelcomeBackEnabled bool `json:"welcome_back_enabled,omitempty"`
	// Phase 61: the Group plans and morning-line memory switches, omitted when off. No plan and no daily
	// memory is ever exported.
	PlansEnabled bool `json:"plans_enabled,omitempty"`
	RitualMemory bool `json:"ritual_memory,omitempty"`
	// The Holidays switch and the country, omitted when off and unset.
	HolidaysEnabled bool   `json:"holidays_enabled,omitempty"`
	HolidayCountry  string `json:"holiday_country,omitempty"`
}

type PresenceBackup = SettingBackup[PresencePortableBackup]

// LorebookEntryBackup holds the portable fields of one lorebook entry (omitting id,
// created_by and updated_at so imports are cleanly chat-scoped).
type LorebookEntryBackup struct {
	Title         string   `json:"title"`
	Keys          []string `json:"keys,omitempty"`
	SecondaryKeys []string `json:"secondary_keys,omitempty"`
	Logic         int      `json:"logic"`
	ChancePct     int      `json:"chance_pct"`
	Sticky        int      `json:"sticky,omitempty"`
	Cooldown      int      `json:"cooldown,omitempty"`
	Delay         int      `json:"delay,omitempty"`
	Content       string   `json:"content"`
	Always        bool     `json:"always,omitempty"`
	Enabled       bool     `json:"enabled"`
}

type LorebookBackup struct {
	Entries []LorebookEntryBackup `json:"entries,omitempty"`
}
