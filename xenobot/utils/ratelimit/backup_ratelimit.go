package ratelimit

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/eko/gocache/lib/v4/store"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

type BackupRateLimiter struct {
	mu sync.RWMutex
}

var (
	backupLimiter *BackupRateLimiter
	once          = &sync.Once{}
)

func GetBackupRateLimiter() *BackupRateLimiter {
	once.Do(func() {
		backupLimiter = &BackupRateLimiter{}
	})
	return backupLimiter
}

const (
	exportRatePrefix = "backup:export:"
	importRatePrefix = "backup:import:"
	resetRatePrefix  = "backup:reset:"
	// fedImportRatePrefix keys the /importfbans cooldown by federation ID, in the operational
	// xenobot:fed:* family.
	fedImportRatePrefix = "xenobot:fed:import:"
	// importAttemptRatePrefix keys the pause between two import files one person sends.
	importAttemptRatePrefix = "xenobot:import:attempt:"
	// connectLookupRatePrefix keys the pause between two /connect lookups of one person.
	connectLookupRatePrefix = "xenobot:connect:lookup:"
)

// ConnectLookupCooldown is the pause between two chats one person asks /connect for in private.
const ConnectLookupCooldown = 5 * time.Second

// ImportAttemptCooldown is the pause between two import files (a backup or a federation ban list)
// one person sends, whichever group or federation they are for and whether or not the file was good.
const ImportAttemptCooldown = 15 * time.Second

const (
	DefaultExportCooldown = 5 * time.Minute
	DefaultImportCooldown = 10 * time.Minute
	DefaultResetCooldown  = 1 * time.Hour
)

func (r *BackupRateLimiter) AcquireExport(chatID int64) (bool, time.Duration) {
	return r.acquireOperation(exportRatePrefix+strconv.FormatInt(chatID, 10), DefaultExportCooldown)
}

// ReleaseExport gives back the export cooldown of chatID, for an export that delivered nothing (the admin had
// not started the bot), so they can try again once they have.
func (r *BackupRateLimiter) ReleaseExport(chatID int64) {
	r.releaseOperation(exportRatePrefix + strconv.FormatInt(chatID, 10))
}

func (r *BackupRateLimiter) releaseOperation(cacheKey string) {
	if client := cache.GetRedisClient(); client != nil {
		if err := client.Del(cache.Context, cacheKey).Err(); err != nil {
			log.Debugf("[BackupRateLimit] Failed to release operation for key %s: %v", cacheKey, err)
		}
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if m := cache.GetMarshal(); m != nil {
		if err := m.Delete(context.Background(), cacheKey); err != nil {
			log.Debugf("[BackupRateLimit] Failed to release operation for key %s: %v", cacheKey, err)
		}
	}
}

func (r *BackupRateLimiter) AcquireImport(chatID int64) (bool, time.Duration) {
	return r.acquireOperation(importRatePrefix+strconv.FormatInt(chatID, 10), DefaultImportCooldown)
}

func (r *BackupRateLimiter) AcquireReset(chatID int64) (bool, time.Duration) {
	return r.acquireOperation(resetRatePrefix+strconv.FormatInt(chatID, 10), DefaultResetCooldown)
}

// ReleaseImport gives back the import cooldown of chatID, for an import that was never run (its
// confirm card was gone by the time it was claimed).
func (r *BackupRateLimiter) ReleaseImport(chatID int64) {
	r.releaseOperation(importRatePrefix + strconv.FormatInt(chatID, 10))
}

// ReleaseReset gives back the reset cooldown of chatID, for a reset that was never run (its
// confirm card was gone by the time it was claimed).
func (r *BackupRateLimiter) ReleaseReset(chatID int64) {
	r.releaseOperation(resetRatePrefix + strconv.FormatInt(chatID, 10))
}

// AcquireFedImport takes the ban import cooldown of the federation (DefaultImportCooldown, the
// cooldown of a group's backup import). It also keeps two imports into one federation from
// running at once.
func (r *BackupRateLimiter) AcquireFedImport(fedID string) (bool, time.Duration) {
	return r.acquireOperation(fedImportRatePrefix+fedID, DefaultImportCooldown)
}

// ReleaseFedImport gives back the ban import cooldown of the federation, for an import that
// wrote nothing (a file that was refused or a write that failed).
func (r *BackupRateLimiter) ReleaseFedImport(fedID string) {
	r.releaseOperation(fedImportRatePrefix + fedID)
}

// AcquireImportAttempt takes the pause before the bot downloads and reads an import file of userID.
// It is never given back: a refused file costs as much to read as a good one.
func (r *BackupRateLimiter) AcquireImportAttempt(userID int64) (bool, time.Duration) {
	return r.acquireOperation(importAttemptRatePrefix+strconv.FormatInt(userID, 10), ImportAttemptCooldown)
}

// AcquireConnectLookup takes the pause before the bot looks up a chat userID named in /connect.
func (r *BackupRateLimiter) AcquireConnectLookup(userID int64) (bool, time.Duration) {
	return r.acquireOperation(connectLookupRatePrefix+strconv.FormatInt(userID, 10), ConnectLookupCooldown)
}

func (r *BackupRateLimiter) acquireOperation(cacheKey string, cooldown time.Duration) (bool, time.Duration) {
	if client := cache.GetRedisClient(); client != nil {
		acquired, err := client.SetNX(cache.Context, cacheKey, time.Now().Unix(), cooldown).Result()
		if err != nil {
			log.Debugf("[BackupRateLimit] Failed to reserve operation for key %s: %v", cacheKey, err)
			return true, 0
		}
		if acquired {
			return true, 0
		}
		remaining, err := client.TTL(cache.Context, cacheKey).Result()
		if err != nil || remaining <= 0 {
			return false, cooldown
		}
		return false, remaining
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	m := cache.GetMarshal()
	if m == nil {
		return true, 0
	}
	var timestamp time.Time
	if _, err := m.Get(context.Background(), cacheKey, &timestamp); err == nil {
		if remaining := cooldown - time.Since(timestamp); remaining > 0 {
			return false, remaining
		}
	}
	if err := m.Set(context.Background(), cacheKey, time.Now(), store.WithExpiration(cooldown)); err != nil {
		log.Debugf("[BackupRateLimit] Failed to reserve operation for key %s: %v", cacheKey, err)
		return true, 0
	}
	return true, 0
}

func FormatCooldown(duration time.Duration) string {
	if duration < time.Minute {
		seconds := int(duration.Seconds())
		return fmt.Sprintf("%d second%s", seconds, pluralSuffix(seconds))
	}
	if duration < time.Hour {
		minutes := int(duration.Minutes())
		seconds := int(duration.Seconds()) % 60
		if seconds > 0 {
			return fmt.Sprintf("%d minute%s %d second%s", minutes, pluralSuffix(minutes), seconds, pluralSuffix(seconds))
		}
		return fmt.Sprintf("%d minute%s", minutes, pluralSuffix(minutes))
	}
	hours := int(duration.Hours())
	minutes := int(duration.Minutes()) % 60
	if minutes > 0 {
		return fmt.Sprintf("%d hour%s %d minute%s", hours, pluralSuffix(hours), minutes, pluralSuffix(minutes))
	}
	return fmt.Sprintf("%d hour%s", hours, pluralSuffix(hours))
}

func pluralSuffix(value int) string {
	if value == 1 {
		return ""
	}
	return "s"
}
