// Package chatconv stores each group's conversation setting.
package chatconv

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

const (
	// ProviderAnthropic, ProviderGoogle and ProviderFeatherless are the stored provider values.
	ProviderAnthropic   = "anthropic"
	ProviderGoogle      = "google"
	ProviderFeatherless = "featherless"

	// AudienceEveryone, AudienceAdminsApproved, AudienceAdminsOnly and AudienceOwnerOnly are the
	// stored audience values.
	AudienceEveryone       = 0
	AudienceAdminsApproved = 1
	AudienceAdminsOnly     = 2
	AudienceOwnerOnly      = 3

	// TrustAdminsOwner and TrustOwnerOnly are the stored directive trust values: whose instructions the bot
	// follows among those the audience lets talk.
	TrustAdminsOwner = 0
	TrustOwnerOnly   = 1

	// JudgeToGroup, JudgeToPrivate and JudgeToStaff are the stored destinations of a /judge verdict:
	// the group, the admin's own private chat and the linked Staff Group.
	JudgeToGroup   = 0
	JudgeToPrivate = 1
	JudgeToStaff   = 2

	cacheTTL = cache.DefaultCacheTTL
)

var (
	errNoDatabase = errors.New("database not initialized")
	// ErrInvalidValue is returned, before any write, for a provider, audience or /judge
	// destination outside the stored values.
	ErrInvalidValue = errors.New("chatconv: invalid value")
)

// Settings is a chat's conversation setting.
type Settings struct {
	Enabled  bool   `msgpack:"e"`
	Provider string `msgpack:"p"`
	Audience int    `msgpack:"a"`
	// LogEnabled is the owner's Message log switch. A value an older build cached has no field
	// and decodes to off.
	LogEnabled bool `msgpack:"l"`
	// JudgeTo is where a /judge verdict goes by default (JudgeToGroup, JudgeToPrivate or
	// JudgeToStaff). A value an older build cached has no field and decodes to the group.
	JudgeTo int `msgpack:"j"`
	// MemoriesEnabled is the owner's per-member memories switch. A value an older build cached has
	// no field and decodes to off.
	MemoriesEnabled bool `msgpack:"m"`
	// TrustLevel controls who may steer bot directives at every audience level (TrustAdminsOwner or
	// TrustOwnerOnly). A value an older build cached has no field and decodes to TrustAdminsOwner (0).
	TrustLevel int `msgpack:"t"`
	// RecallEnabled is the owner's Long-term recall switch (Phase 50). A value an older build
	// cached has no field and decodes to off.
	RecallEnabled bool `msgpack:"r"`
	// CaptionsEnabled is the owner's Describe pictures switch (Phase 50). A value an older build
	// cached has no field and decodes to off.
	CaptionsEnabled bool `msgpack:"c"`
	// DaysEnabled is the owner's Daily memory switch. A value an older build cached has no field and
	// decodes to off.
	DaysEnabled bool `msgpack:"d"`
	// DaysWriter is the provider the owner agreed would write the days; "" while none was agreed.
	DaysWriter string `msgpack:"dw"`
	// WebSearchEnabled is the owner's Web search switch. A value an older build cached has no field
	// and decodes to off.
	WebSearchEnabled bool `msgpack:"ws"`
}

// Defaults is the setting of a chat with no row: off, Anthropic, everyone.
func Defaults() Settings {
	return Settings{Provider: ProviderAnthropic, Audience: AudienceEveryone}
}

// ValidProvider reports whether p is a stored provider value.
func ValidProvider(p string) bool {
	return p == ProviderAnthropic || p == ProviderGoogle || p == ProviderFeatherless
}

// ValidAudience reports whether a is a stored audience value.
func ValidAudience(a int) bool {
	return a >= AudienceEveryone && a <= AudienceOwnerOnly
}

// ValidTrustLevel reports whether level is a stored directive trust level.
func ValidTrustLevel(level int) bool {
	return level >= TrustAdminsOwner && level <= TrustOwnerOnly
}

// ValidJudgeTo reports whether to is a stored /judge destination.
func ValidJudgeTo(to int) bool {
	return to >= JudgeToGroup && to <= JudgeToStaff
}

// CacheKey is the cache key of a chat's setting. Its prefix is listed in skipLocal.
func CacheKey(chatID int64) string {
	return cache.CacheKey("chat_conv", chatID)
}

// Get returns the chat's setting through the cache, the defaults for a chat with no row. It
// creates nothing and returns its error.
func Get(ctx context.Context, chatID int64) (Settings, error) {
	return cache.GetFromCacheOrLoad(ctx, CacheKey(chatID), cacheTTL, func(ctx context.Context) (Settings, error) {
		return GetFresh(ctx, chatID)
	})
}

// GetFresh is Get without the cache.
func GetFresh(ctx context.Context, chatID int64) (Settings, error) {
	if db.DB == nil {
		return Settings{}, xenoerrors.Wrap(errNoDatabase, "read chat conversation setting")
	}
	var row models.ChatConversation
	err := db.DB.WithContext(ctx).Where("chat_id = ?", chatID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Defaults(), nil
	}
	if err != nil {
		return Settings{}, xenoerrors.Wrapf(err, "read the conversation setting of chat %d", chatID)
	}
	return Settings{
		Enabled:         row.Enabled,
		Provider:        row.Provider,
		Audience:        int(row.Audience),
		LogEnabled:      row.LogEnabled,
		JudgeTo:         int(row.JudgeTo),
		MemoriesEnabled: row.MemoriesEnabled,
		TrustLevel:      int(row.TrustLevel),
		RecallEnabled:   row.RecallEnabled,
		CaptionsEnabled: row.CaptionsEnabled,
		DaysEnabled:     row.DaysEnabled,
		DaysWriter:      row.DaysWriter,

		WebSearchEnabled: row.WebSearchEnabled,
	}, nil
}

// SetEnabled writes the on/off switch with one column-targeted upsert and drops the key.
func SetEnabled(ctx context.Context, chatID int64, enabled bool, by int64) error {
	row := defaultRow(chatID, by)
	row.Enabled = enabled
	return upsert(ctx, row, "enabled")
}

// SetProvider writes the provider, refusing a value outside the stored ones before any write.
func SetProvider(ctx context.Context, chatID int64, provider string, by int64) error {
	if !ValidProvider(provider) {
		return ErrInvalidValue
	}
	row := defaultRow(chatID, by)
	row.Provider = provider
	return upsert(ctx, row, "provider")
}

// SetAudience writes the audience, refusing a value outside the stored ones before any write.
func SetAudience(ctx context.Context, chatID int64, audience int, by int64) error {
	if !ValidAudience(audience) {
		return ErrInvalidValue
	}
	row := defaultRow(chatID, by)
	row.Audience = int16(audience) // #nosec G115 -- validated as 0 to 3
	return upsert(ctx, row, "audience")
}

// SetTrustLevel writes the directive trust level, refusing a value outside 0..1 before any write.
func SetTrustLevel(ctx context.Context, chatID int64, level int, by int64) error {
	if !ValidTrustLevel(level) {
		return ErrInvalidValue
	}
	row := defaultRow(chatID, by)
	row.TrustLevel = int16(level) // #nosec G115 -- validated as 0 or 1
	return upsert(ctx, row, "trust_level")
}

// SetLogEnabled writes the Message log switch with one column-targeted upsert and drops the key.
func SetLogEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.LogEnabled = on
	return upsert(ctx, row, "log_enabled")
}

// SetMemoriesEnabled writes the per-member memories switch with one column-targeted upsert and drops
// the key.
func SetMemoriesEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.MemoriesEnabled = on
	return upsert(ctx, row, "memories_enabled")
}

// SetRecallEnabled writes the Long-term recall switch with one column-targeted upsert and drops
// the key.
func SetRecallEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.RecallEnabled = on
	return upsert(ctx, row, "recall_enabled")
}

// SetCaptionsEnabled writes the Describe pictures switch with one column-targeted upsert and
// drops the key.
func SetCaptionsEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.CaptionsEnabled = on
	return upsert(ctx, row, "captions_enabled")
}

// SetWebSearchEnabled writes the Web search switch with one column-targeted upsert and drops the key.
func SetWebSearchEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.WebSearchEnabled = on
	return upsert(ctx, row, "web_search_enabled")
}

// SetDays writes the Daily memory switch and the provider the owner agreed to with one column-targeted
// upsert. writer is a stored provider value, or "" when the switch goes off.
func SetDays(ctx context.Context, chatID int64, on bool, writer string, by int64) error {
	if (on || writer != "") && !ValidProvider(writer) {
		return ErrInvalidValue
	}
	row := defaultRow(chatID, by)
	row.DaysEnabled = on
	row.DaysWriter = writer
	return upsert(ctx, row, "days_enabled", "days_writer")
}

// ListDays returns up to limit chats with Daily memory on whose chat ID is above afterID, in ascending
// chat ID order, read fresh. Start, and start again after a short page, from math.MinInt64.
func ListDays(ctx context.Context, afterID int64, limit int) ([]int64, error) {
	if limit <= 0 {
		return nil, ErrInvalidValue
	}
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "list chats with daily memory")
	}
	var ids []int64
	err := db.DB.WithContext(ctx).Model(&models.ChatConversation{}).
		Where("days_enabled = ? AND chat_id > ?", true, afterID).
		Order("chat_id").Limit(limit).Pluck("chat_id", &ids).Error
	if err != nil {
		return nil, xenoerrors.Wrap(err, "list chats with daily memory")
	}
	return ids, nil
}

// SetJudgeTo writes the default destination of a /judge verdict, refusing a value outside the
// stored ones before any write.
func SetJudgeTo(ctx context.Context, chatID int64, to int, by int64) error {
	if !ValidJudgeTo(to) {
		return ErrInvalidValue
	}
	row := defaultRow(chatID, by)
	row.JudgeTo = int16(to) // #nosec G115 -- validated as 0 to 2
	return upsert(ctx, row, "judge_to")
}

func defaultRow(chatID, by int64) *models.ChatConversation {
	d := Defaults()
	return &models.ChatConversation{
		ChatID: chatID, Provider: d.Provider, Audience: int16(d.Audience), UpdatedBy: by, UpdatedAt: time.Now(),
	}
}

// upsert inserts the row or updates only columns, updated_by and updated_at, so two owners'
// presses on two controls never clobber each other, and drops the cache key.
func upsert(ctx context.Context, row *models.ChatConversation, columns ...string) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "write chat conversation setting")
	}
	err := db.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "chat_id"}},
		DoUpdates: clause.AssignmentColumns(append(slices.Clone(columns), "updated_by", "updated_at")),
	}).Create(row).Error
	if err != nil {
		return xenoerrors.Wrapf(err, "write the conversation %s of chat %d", strings.Join(columns, ","), row.ChatID)
	}
	cache.DeleteCache(CacheKey(row.ChatID))
	return nil
}
