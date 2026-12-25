//go:build testtools

package modrecords

import (
	"slices"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// seen puts users on the chat's member list.
func seen(t *testing.T, chat int64, users ...int64) {
	t.Helper()
	if err := db.DB.Create(&models.Chat{ChatId: chat, Users: users}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", chat).Delete(&models.Chat{}) })
}

// TestListForMemberSharesTheRoom: the newer rows of one chat never push out another chat's, and a ban by hand in a
// chat that never saw the member is not told.
func TestListForMemberSharesTheRoom(t *testing.T) {
	loud, quiet, strange, target := newChat(t), newChat(t), newChat(t), newUser()
	now := time.Now()
	seen(t, loud, target+1, target)
	seen(t, strange, target+1)
	mute := add(t, record(quiet, target, ActionMute, now.Add(-24*time.Hour)))
	var bans []int64
	for i := range 20 {
		at := now.Add(time.Duration(i-20) * time.Minute)
		bans = append(bans, add(t, record(loud, target, ActionBan, at)))
		add(t, record(strange, target, ActionBan, at))
	}
	slices.Reverse(bans) // newest first
	byRule := record(strange, target, ActionBan, now.Add(-48*time.Hour))
	byRule.ActorKind, byRule.Source = ActorRule, SourceFlood
	rule := add(t, byRule)

	rows, err := ListForMember(t.Context(), target, now.Add(-72*time.Hour), []string{ActionMute, ActionBan}, 5, 8)
	want := append(slices.Clone(bans[:5]), mute, rule, bans[5])
	if got := ids(t, rows, err); !slices.Equal(got, want) {
		t.Fatalf("ListForMember = %v, want %v: five of the loud chat, the others, then the rest", got, want)
	}
}
