//go:build testtools

package presence

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/vmihailenco/msgpack/v5"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	utilsCache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

func TestRemembersSettings(t *testing.T) {
	ctx := context.Background()
	utilsCache.SetupTestMemoryMarshaler(t)

	t.Run("a chat with no row reads both switches off and creates no row", func(t *testing.T) {
		chatID := newChat(t)
		s, err := Get(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if s.LoreEnabled || s.FollowupsEnabled {
			t.Errorf("defaults = %+v, want both switches off", s)
		}
		if rowCount(t, chatID) != 0 {
			t.Fatal("a read created a row")
		}
	})

	t.Run("each switch is a column-targeted write that keeps the other", func(t *testing.T) {
		chatID := newChat(t)
		if _, err := Get(ctx, chatID); err != nil { // warm the cache
			t.Fatal(err)
		}
		if err := SetLoreEnabled(ctx, chatID, true, 7); err != nil {
			t.Fatal(err)
		}
		s, err := Get(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if !s.LoreEnabled || s.FollowupsEnabled {
			t.Fatalf("after SetLoreEnabled(true) = lore %v follow-ups %v, want true/false", s.LoreEnabled, s.FollowupsEnabled)
		}
		if err := SetFollowupsEnabled(ctx, chatID, true, 7); err != nil {
			t.Fatal(err)
		}
		s, err = Get(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if !s.LoreEnabled || !s.FollowupsEnabled {
			t.Fatalf("after SetFollowupsEnabled(true) = lore %v follow-ups %v, want true/true", s.LoreEnabled, s.FollowupsEnabled)
		}
		// A Go false is written, not skipped, and each write drops the cache key so the next read is new.
		if err := SetLoreEnabled(ctx, chatID, false, 7); err != nil {
			t.Fatal(err)
		}
		s, err = Get(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if s.LoreEnabled || !s.FollowupsEnabled {
			t.Fatalf("after SetLoreEnabled(false) = lore %v follow-ups %v, want false/true", s.LoreEnabled, s.FollowupsEnabled)
		}
		if err := SetFollowupsEnabled(ctx, chatID, false, 7); err != nil {
			t.Fatal(err)
		}
		s, err = Get(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if s.LoreEnabled || s.FollowupsEnabled {
			t.Fatalf("after SetFollowupsEnabled(false) = lore %v follow-ups %v, want false/false", s.LoreEnabled, s.FollowupsEnabled)
		}
		fresh, err := GetFresh(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if fresh.LoreEnabled || fresh.FollowupsEnabled {
			t.Fatalf("GetFresh = %+v, want both false", fresh)
		}
	})
}

func TestRemembersSettingsOldCache(t *testing.T) {
	// The previous build's Settings carried none of the two new fields: a value it cached decodes both false.
	type oldSettings struct {
		ConsensusEnabled   bool   `msgpack:"ce"`
		ConsensusThreshold int    `msgpack:"ct"`
		RetractEnabled     bool   `msgpack:"re"`
		AIReactMode        string `msgpack:"ar"`
		CatStickerEnabled  bool   `msgpack:"cs"`
		ArchiveEnabled     bool   `msgpack:"ae"`
		ArchiveChatID      int64  `msgpack:"ac"`
		ArchiveThreadID    int64  `msgpack:"at"`
		ArchiveThreshold   int    `msgpack:"ah"`
		ArchiveEmojiMode   string `msgpack:"am"`
		ArchiveDelivery    string `msgpack:"ad"`
		AmbientContext     bool   `msgpack:"ax"`
		VocativeEnabled    bool   `msgpack:"ve"`
		PMBriefReact       bool   `msgpack:"pb"`
		ReferendumEnabled  bool   `msgpack:"rf"`
		InspectEnabled     bool   `msgpack:"in"`
		ReactTextFreq      int    `msgpack:"rt"`
		ReactStickerFreq   int    `msgpack:"rs"`
		ReactPhotoFreq     int    `msgpack:"rp"`
		ReactTopics        string `msgpack:"rtp"`
		BotNames           string `msgpack:"bn"`
		ChimeMode          int    `msgpack:"cm"`
		Tone               int    `msgpack:"tn"`
		VoiceMatch         bool   `msgpack:"vm"`
		ChimeTopics        string `msgpack:"cpt"`
		CharacterCard      string `msgpack:"cc"`
	}
	raw, err := msgpack.Marshal(oldSettings{ConsensusEnabled: true, ConsensusThreshold: 3, VoiceMatch: true, CharacterCard: "card"})
	if err != nil {
		t.Fatal(err)
	}
	var s Settings
	if err := msgpack.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	s = normalizeSettings(s)
	if s.LoreEnabled || s.FollowupsEnabled {
		t.Errorf("a value cached by the previous build = lore %v follow-ups %v, want both false", s.LoreEnabled, s.FollowupsEnabled)
	}
	if !s.ConsensusEnabled || !s.VoiceMatch || s.CharacterCard != "card" {
		t.Errorf("the old fields were lost: %+v", s)
	}
}

func TestSummariesSettings(t *testing.T) {
	ctx := context.Background()
	utilsCache.SetupTestMemoryMarshaler(t)

	chatID := newChat(t)
	s, err := Get(ctx, chatID)
	if err != nil {
		t.Fatal(err)
	}
	if s.SummariesEnabled {
		t.Fatalf("default SummariesEnabled = true, want false")
	}
	if err := SetLoreEnabled(ctx, chatID, true, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := Get(ctx, chatID); err != nil { // fill cache
		t.Fatal(err)
	}
	if err := SetSummariesEnabled(ctx, chatID, true, 2); err != nil {
		t.Fatal(err)
	}
	s, err = Get(ctx, chatID)
	if err != nil {
		t.Fatal(err)
	}
	if !s.SummariesEnabled || !s.LoreEnabled {
		t.Fatalf("after SetSummariesEnabled(true) = %+v", s)
	}
	if err := SetSummariesEnabled(ctx, chatID, false, 3); err != nil {
		t.Fatal(err)
	}
	s, err = Get(ctx, chatID)
	if err != nil {
		t.Fatal(err)
	}
	if s.SummariesEnabled || !s.LoreEnabled {
		t.Fatalf("after SetSummariesEnabled(false) = %+v", s)
	}
	fresh, err := GetFresh(ctx, chatID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.SummariesEnabled {
		t.Fatalf("GetFresh = %+v, want SummariesEnabled false", fresh)
	}

	// An old cached value with no sm tag decodes SummariesEnabled off.
	oldChat := newChat(t)
	type oldSettings struct {
		LoreEnabled bool `msgpack:"lo"`
	}
	raw, err := msgpack.Marshal(oldSettings{LoreEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var decoded Settings
	if err := msgpack.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	decoded = normalizeSettings(decoded)
	if decoded.SummariesEnabled || !decoded.LoreEnabled {
		t.Fatalf("old cached value decoded %+v, want SummariesEnabled false and LoreEnabled true", decoded)
	}
	_ = oldChat
}

func TestDailyMemoryPresenceSwitches(t *testing.T) {
	ctx := context.Background()
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 6_100_000_000_000)
	t.Cleanup(func() { db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatPresence{}) })

	require.NoError(t, SetLoreEnabled(ctx, chatID, true, 1))
	got, err := Get(ctx, chatID)
	require.NoError(t, err)
	require.False(t, got.PlansEnabled)
	require.False(t, got.RitualMemory)

	require.NoError(t, SetPlansEnabled(ctx, chatID, true, 1))
	got, err = Get(ctx, chatID)
	require.NoError(t, err)
	require.True(t, got.PlansEnabled)
	require.False(t, got.RitualMemory)
	require.NoError(t, SetRitualMemory(ctx, chatID, true, 1))
	require.NoError(t, SetPlansEnabled(ctx, chatID, false, 1))
	got, err = Get(ctx, chatID)
	require.NoError(t, err)
	require.False(t, got.PlansEnabled)
	require.True(t, got.RitualMemory)
	require.True(t, got.LoreEnabled)
}

// TestDailyMemorySwitchesOldCache: a value the previous build cached has neither daily memory switch.
func TestDailyMemorySwitchesOldCache(t *testing.T) {
	type oldSettings struct {
		LoreEnabled        bool `msgpack:"lo"`
		WelcomeBackEnabled bool `msgpack:"wb"`
	}
	raw, err := msgpack.Marshal(oldSettings{LoreEnabled: true, WelcomeBackEnabled: true})
	require.NoError(t, err)
	var s Settings
	require.NoError(t, msgpack.Unmarshal(raw, &s))
	s = normalizeSettings(s)
	require.False(t, s.PlansEnabled)
	require.False(t, s.RitualMemory)
	require.True(t, s.LoreEnabled && s.WelcomeBackEnabled, "the old fields were lost: %+v", s)

	raw, err = msgpack.Marshal(Settings{PlansEnabled: true, RitualMemory: true})
	require.NoError(t, err)
	var back Settings
	require.NoError(t, msgpack.Unmarshal(raw, &back))
	require.True(t, back.PlansEnabled && back.RitualMemory)
}
