//go:build testtools

package aispam

import (
	"context"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestAISpamMode(t *testing.T) {
	ctx := context.Background()
	chatID := -time.Now().UnixNano()
	t.Cleanup(func() { db.DB.Where("chat_id = ?", chatID).Delete(&models.AISpamSettings{}) })
	load := func() Settings {
		t.Helper()
		s, err := LoadSettings(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	want := func(step string, mode Mode, enabled, practice bool) {
		t.Helper()
		s := load() // through the cache, so a write that keeps the key shows here
		if s.Mode() != mode || s.Enabled != enabled || s.Practice != practice || IsAISpamEnabled(chatID) != enabled {
			t.Errorf("%s: settings %+v mode %v enabled %v", step, s, s.Mode(), IsAISpamEnabled(chatID))
		}
		if on, err := LoadEnabledContext(ctx, chatID); err != nil || on != enabled {
			t.Errorf("%s: LoadEnabledContext = %v, %v", step, on, err)
		}
	}
	set := func(mode Mode) {
		t.Helper()
		if err := SetMode(ctx, chatID, mode); err != nil {
			t.Fatal(err)
		}
	}

	want("no row", ModeOff, false, false)
	if err := SetImprove(ctx, chatID, true); err != nil {
		t.Fatal(err)
	}
	if s := load(); !s.Improve || s.Mode() != ModeOff {
		t.Errorf("after SetImprove: %+v", s)
	}
	set(ModePractice)
	want("practice", ModePractice, false, true)
	set(ModeOn)
	want("on", ModeOn, true, false)
	set(ModePractice)
	want("practice again", ModePractice, false, true)
	if err := SetAISpamEnabled(chatID, true); err != nil {
		t.Fatal(err)
	}
	want("the old on switch ends practice", ModeOn, true, false)
	set(ModeOff)
	want("off", ModeOff, false, false)
	if s := load(); !s.Improve {
		t.Errorf("a mode change cleared Improve: %+v", s)
	}
	if err := SetImprove(ctx, chatID, false); err != nil {
		t.Fatal(err)
	}
	if s := load(); s.Improve {
		t.Errorf("Improve stayed on: %+v", s)
	}
	if err := SetMode(ctx, chatID, Mode(9)); err == nil {
		t.Error("an unknown mode was stored")
	}

	// An older replica turning the filter on leaves practice set: practice wins.
	set(ModePractice)
	if err := db.DB.Model(&models.AISpamSettings{}).Where("chat_id = ?", chatID).Update("enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	if err := SetDeleteImages(ctx, chatID, false); err != nil { // drops the cached value
		t.Fatal(err)
	}
	want("enabled and practice", ModePractice, false, true)
}

// TestAISpamStatsLeaveOutPractice: /stats counts the chats where the filter acts, so a chat in
// practice is not one, even with enabled stored beside it.
func TestAISpamStatsLeaveOutPractice(t *testing.T) {
	ctx := context.Background()
	chatID := -time.Now().UnixNano()
	t.Cleanup(func() { db.DB.Where("chat_id = ?", chatID).Delete(&models.AISpamSettings{}) })
	before := LoadAISpamStats()
	if err := SetMode(ctx, chatID, ModeOn); err != nil {
		t.Fatal(err)
	}
	if got := LoadAISpamStats(); got != before+1 {
		t.Fatalf("on: %d chats, want %d", got, before+1)
	}
	if err := SetMode(ctx, chatID, ModePractice); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&models.AISpamSettings{}).Where("chat_id = ?", chatID).Update("enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	if got := LoadAISpamStats(); got != before {
		t.Errorf("practice: %d chats, want %d", got, before)
	}
}
