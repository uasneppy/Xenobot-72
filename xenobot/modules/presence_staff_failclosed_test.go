//go:build testtools

package modules

import (
	"errors"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestPresenceStaffGateFailsClosed holds CHT-06: the Staff Group gate every presence and
// chat lane asks (reactions, archive, chime-ins, toys, memories, ambient context, the PM
// brief) reads a failed lookup as a Staff Group, never as "not a Staff Group".
func TestPresenceStaffGateFailsClosed(t *testing.T) {
	chatID := uniqueModuleChatID()
	chatSwap(t, &presenceStaffChecked, func(int64) (*models.StaffGroup, error) {
		return nil, errors.New("database unavailable")
	})
	if !presenceIsStaffGroup(chatID) {
		t.Fatal("a failed Staff Group lookup was read as not a Staff Group")
	}

	chatSwap(t, &presenceStaffChecked, func(int64) (*models.StaffGroup, error) { return nil, nil })
	if presenceIsStaffGroup(chatID) {
		t.Fatal("a chat with no Staff Group row was read as a Staff Group")
	}
	chatSwap(t, &presenceStaffChecked, func(id int64) (*models.StaffGroup, error) {
		return &models.StaffGroup{ChatID: id}, nil
	})
	if !presenceIsStaffGroup(chatID) {
		t.Fatal("a Staff Group row was not read as a Staff Group")
	}
}
