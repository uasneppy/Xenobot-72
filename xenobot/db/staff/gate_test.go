//go:build testtools

package staff

import (
	"errors"
	"fmt"
	"testing"

	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestGetStaffGroupE: the error-returning cached gate tells "not a Staff Group" apart
// from a failed load, which GetStaffGroup reads as nil (STF-07).
func TestGetStaffGroupE(t *testing.T) {
	staffChat, other := uniqueStaffChatID(), uniqueStaffChatID()
	cleanupStaffRows(t, staffChat, other)
	if _, err := CreateStaffGroup(staffChat, 1, "Staff HQ"); err != nil {
		t.Fatalf("CreateStaffGroup: %v", err)
	}

	if group, err := GetStaffGroupE(staffChat); err != nil || group == nil || group.ChatID != staffChat {
		t.Fatalf("GetStaffGroupE(staff) = %+v, %v, want the Staff Group", group, err)
	}
	if group, err := GetStaffGroupE(other); err != nil || group != nil {
		t.Fatalf("GetStaffGroupE(other) = %+v, %v, want nil, nil", group, err)
	}

	// A chat whose row is not cached, read while every staff_groups query fails.
	cold := uniqueStaffChatID()
	cleanupStaffRows(t, cold)
	cache.DeleteCache(cache.CacheKey(cachePrefixStaffGroup, cold))
	name := fmt.Sprintf("staff-test:fail-staff-group-reads:%d", -cold)
	if err := db.DB.Callback().Query().Before("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == (models.StaffGroup{}).TableName() {
			_ = tx.AddError(errors.New("staff groups read failed"))
		}
	}); err != nil {
		t.Fatalf("register the failing read: %v", err)
	}
	group, err := GetStaffGroupE(cold)
	if removeErr := db.DB.Callback().Query().Remove(name); removeErr != nil {
		t.Fatalf("remove the failing read: %v", removeErr)
	}
	if err == nil || group != nil {
		t.Fatalf("GetStaffGroupE during a read fault = %+v, %v, want nil and the error", group, err)
	}
	if legacy := GetStaffGroup(cold); legacy != nil {
		t.Fatalf("GetStaffGroup after the fault = %+v, want nil", legacy)
	}
}
