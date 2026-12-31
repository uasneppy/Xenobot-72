package models

import "time"

// ChatPresence is one chat's admin-configurable Interactive Presence settings, separate from
// Owner-only ChatConversation. A chat without a row means ConsensusEnabled=false,
// ConsensusThreshold=3, RetractEnabled=true, AIReactMode="off", CatStickerEnabled=false,
// ArchiveEnabled=false, ArchiveChatID=0, ArchiveThreadID=0, ArchiveThreshold=5,
// ArchiveEmojiMode="positive", ArchiveDelivery="copy", AmbientContext=false,
// VocativeEnabled=false, PMBriefReact=false, ReferendumEnabled=false, and InspectEnabled=false; the
// Phase 39 switches ReactTranslate, ReactRemind, ReactHighlight, MediaBanter, RitualMorning and
// RitualNight are false too, and the partial index idx_chat_presence_rituals over the groups with a
// ritual on lives in the migration only. The Phase 47 switches BirthdaysEnabled, MilestonesEnabled and
// WelcomeBackEnabled are false and BirthdayHour is 9 (a stored 0 reads 9); the partial index
// idx_chat_presence_birthdays over the groups with birthdays on lives in the migration only. It is read through the
// skipLocal cache key chat_presence:<chat> (see xenobot/db/presence).
// All booleans carry NO GORM default: tag so a Go false is always written explicitly on
// Create and Save.
type ChatPresence struct {
	ChatID             int64     `gorm:"column:chat_id;primaryKey;autoIncrement:false" json:"chat_id"`
	ConsensusEnabled   bool      `gorm:"column:consensus_enabled;not null" json:"consensus_enabled"`
	ConsensusThreshold int16     `gorm:"column:consensus_threshold;not null;check:chk_chat_presence_consensus_threshold,consensus_threshold BETWEEN 2 AND 20" json:"consensus_threshold"`
	RetractEnabled     bool      `gorm:"column:retract_enabled;not null" json:"retract_enabled"`
	AIReactMode        string    `gorm:"column:ai_react_mode;not null;size:16;check:chk_chat_presence_ai_react_mode,ai_react_mode IN ('off', 'low', 'medium')" json:"ai_react_mode"`
	CatStickerEnabled  bool      `gorm:"column:cat_sticker_enabled;not null" json:"cat_sticker_enabled"`
	ArchiveEnabled     bool      `gorm:"column:archive_enabled;not null" json:"archive_enabled"`
	ArchiveChatID      int64     `gorm:"column:archive_chat_id;not null" json:"archive_chat_id"`
	ArchiveThreadID    int64     `gorm:"column:archive_thread_id;not null" json:"archive_thread_id"`
	ArchiveThreshold   int16     `gorm:"column:archive_threshold;not null;default:5;check:chk_chat_presence_archive_threshold,archive_threshold BETWEEN 2 AND 50" json:"archive_threshold"`
	ArchiveEmojiMode   string    `gorm:"column:archive_emoji_mode;not null;size:16;default:'positive';check:chk_chat_presence_archive_emoji_mode,archive_emoji_mode IN ('positive', 'all')" json:"archive_emoji_mode"`
	ArchiveDelivery    string    `gorm:"column:archive_delivery;not null;size:16;default:'copy';check:chk_chat_presence_archive_delivery,archive_delivery IN ('copy', 'forward')" json:"archive_delivery"`
	AmbientContext     bool      `gorm:"column:ambient_context;not null" json:"ambient_context"`
	VocativeEnabled    bool      `gorm:"column:vocative_enabled;not null" json:"vocative_enabled"`
	PMBriefReact       bool      `gorm:"column:pm_brief_react;not null" json:"pm_brief_react"`
	ReferendumEnabled  bool      `gorm:"column:referendum_enabled;not null" json:"referendum_enabled"`
	InspectEnabled     bool      `gorm:"column:inspect_enabled;not null" json:"inspect_enabled"`
	ReactTextFreq      int16     `gorm:"column:react_text_freq;not null;check:chk_chat_presence_react_text_freq,react_text_freq BETWEEN 0 AND 3" json:"react_text_freq"`
	ReactStickerFreq   int16     `gorm:"column:react_sticker_freq;not null;check:chk_chat_presence_react_sticker_freq,react_sticker_freq BETWEEN 0 AND 3" json:"react_sticker_freq"`
	ReactPhotoFreq     int16     `gorm:"column:react_photo_freq;not null;check:chk_chat_presence_react_photo_freq,react_photo_freq BETWEEN 0 AND 3" json:"react_photo_freq"`
	ReactTopics        string    `gorm:"column:react_topics;not null;type:text;check:chk_chat_presence_react_topics,length(react_topics) <= 400" json:"react_topics"`
	BotNames           string    `gorm:"column:bot_names;not null;type:text;check:chk_chat_presence_bot_names,length(bot_names) <= 400" json:"bot_names"`
	ChimeMode          int16     `gorm:"column:chime_mode;not null;check:chk_chat_presence_chime_mode,chime_mode BETWEEN 0 AND 3" json:"chime_mode"`
	Tone               int16     `gorm:"column:tone;not null;check:chk_chat_presence_tone,tone BETWEEN 0 AND 3" json:"tone"`
	VoiceMatch         bool      `gorm:"column:voice_match;not null" json:"voice_match"`
	ChimeTopics        string    `gorm:"column:chime_topics;not null;type:text;check:chk_chat_presence_chime_topics,length(chime_topics) <= 400" json:"chime_topics"`
	CharacterCard      string    `gorm:"column:character_card;not null;type:text;check:chk_chat_presence_character_card,length(character_card) <= 400" json:"character_card"`
	AvoidPhrases       string    `gorm:"column:avoid_phrases;not null;type:text;check:chk_chat_presence_avoid_phrases,length(avoid_phrases) <= 1600" json:"avoid_phrases"`
	LoreEnabled        bool      `gorm:"column:lore_enabled;not null" json:"lore_enabled"`
	FollowupsEnabled   bool      `gorm:"column:followups_enabled;not null" json:"followups_enabled"`
	SummariesEnabled   bool      `gorm:"column:summaries_enabled;not null" json:"summaries_enabled"`
	SlangEnabled       bool      `gorm:"column:slang_enabled;not null" json:"slang_enabled"`
	ReactTranslate     bool      `gorm:"column:react_translate;not null" json:"react_translate"`
	ReactRemind        bool      `gorm:"column:react_remind;not null" json:"react_remind"`
	ReactHighlight     bool      `gorm:"column:react_highlight;not null" json:"react_highlight"`
	MediaBanter        bool      `gorm:"column:media_banter;not null" json:"media_banter"`
	RitualMorning      bool      `gorm:"column:ritual_morning;not null" json:"ritual_morning"`
	RitualNight        bool      `gorm:"column:ritual_night;not null" json:"ritual_night"`
	ActiveFloor        bool      `gorm:"column:active_floor;not null" json:"active_floor"`
	ChimeMedia         bool      `gorm:"column:chime_media;not null" json:"chime_media"`
	ChimeMediaDrop     bool      `gorm:"column:chime_media_drop;not null" json:"chime_media_drop"`
	RitualMorningHour  int16     `gorm:"column:ritual_morning_hour;not null" json:"ritual_morning_hour"`
	RitualNightHour    int16     `gorm:"column:ritual_night_hour;not null" json:"ritual_night_hour"`
	RitualThreadID     int64     `gorm:"column:ritual_thread_id;not null" json:"ritual_thread_id"`
	WeeklyDigest       bool      `gorm:"column:weekly_digest;not null" json:"weekly_digest"`
	DigestWeekday      int16     `gorm:"column:digest_weekday;not null" json:"digest_weekday"`
	DigestHour         int16     `gorm:"column:digest_hour;not null" json:"digest_hour"`
	RoomMemoryEnabled  bool      `gorm:"column:room_memory_enabled;not null" json:"room_memory_enabled"`
	BirthdaysEnabled   bool      `gorm:"column:birthdays_enabled;not null" json:"birthdays_enabled"`
	BirthdayHour       int16     `gorm:"column:birthday_hour;not null;check:chk_chat_presence_birthday_hour,birthday_hour = 0 OR birthday_hour BETWEEN 6 AND 12" json:"birthday_hour"`
	MilestonesEnabled  bool      `gorm:"column:milestones_enabled;not null" json:"milestones_enabled"`
	WelcomeBackEnabled bool      `gorm:"column:welcome_back_enabled;not null" json:"welcome_back_enabled"`
	PlansEnabled       bool      `gorm:"column:plans_enabled;not null" json:"plans_enabled"`
	RitualMemory       bool      `gorm:"column:ritual_memory;not null" json:"ritual_memory"`
	HolidaysEnabled    bool      `gorm:"column:holidays_enabled;not null" json:"holidays_enabled"`
	HolidayCountry     string    `gorm:"column:holiday_country;not null;size:2;check:chk_chat_presence_holiday_country,holiday_country IN ('', 'ua', 'pl', 'de', 'cz', 'gb', 'us', 'ca', 'fr', 'es', 'pt', 'br')" json:"holiday_country"`
	UpdatedBy          int64     `gorm:"column:updated_by;not null" json:"updated_by"`
	UpdatedAt          time.Time `gorm:"column:updated_at" json:"updated_at,omitempty"`
}

// TableName returns the migration's table name.
func (ChatPresence) TableName() string {
	return "chat_presence"
}
