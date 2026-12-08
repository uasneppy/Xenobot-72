//go:build testtools

package presence

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	utilsCache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

func TestCommunitySettings(t *testing.T) {
	ctx := context.Background()

	t.Run("a chat with no row reads off with hour 9 and creates nothing", func(t *testing.T) {
		chatID := newChat(t)
		got, err := Get(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if got.BirthdaysEnabled || got.MilestonesEnabled || got.WelcomeBackEnabled || got.BirthdayHour != DefaultBirthdayHour {
			t.Errorf("defaults = %+v", got)
		}
		if rowCount(t, chatID) != 0 {
			t.Error("a read created a row")
		}
	})

	t.Run("each setter writes only its column and round-trips", func(t *testing.T) {
		chatID := newChat(t)
		if err := SetBirthdaysEnabled(ctx, chatID, true, 7); err != nil {
			t.Fatal(err)
		}
		got, _ := Get(ctx, chatID)
		if !got.BirthdaysEnabled || got.MilestonesEnabled || got.WelcomeBackEnabled || got.BirthdayHour != 9 {
			t.Fatalf("after birthdays on: %+v", got)
		}
		if err := SetMilestonesEnabled(ctx, chatID, true, 7); err != nil {
			t.Fatal(err)
		}
		if err := SetWelcomeBackEnabled(ctx, chatID, true, 7); err != nil {
			t.Fatal(err)
		}
		if err := SetBirthdayHour(ctx, chatID, 11, 7); err != nil {
			t.Fatal(err)
		}
		got, _ = Get(ctx, chatID)
		if !got.BirthdaysEnabled || !got.MilestonesEnabled || !got.WelcomeBackEnabled || got.BirthdayHour != 11 {
			t.Fatalf("after all writes: %+v", got)
		}
		fresh, err := GetFresh(ctx, chatID)
		if err != nil || fresh != got {
			t.Fatalf("GetFresh = %+v, %v; want %+v", fresh, err, got)
		}
		if err := SetBirthdaysEnabled(ctx, chatID, false, 7); err != nil {
			t.Fatal(err)
		}
		got, _ = Get(ctx, chatID)
		if got.BirthdaysEnabled || !got.MilestonesEnabled || !got.WelcomeBackEnabled || got.BirthdayHour != 11 {
			t.Fatalf("after birthdays off: %+v", got)
		}
	})

	t.Run("an hour outside 6 to 12 is refused and writes nothing", func(t *testing.T) {
		chatID := newChat(t)
		for _, hour := range []int{5, 13, 0, -1} {
			if err := SetBirthdayHour(ctx, chatID, hour, 7); !errors.Is(err, ErrInvalidValue) {
				t.Errorf("SetBirthdayHour(%d) = %v, want ErrInvalidValue", hour, err)
			}
		}
		if rowCount(t, chatID) != 0 {
			t.Error("a refused hour created a row")
		}
	})

	t.Run("writers of two switches never clobber each other", func(t *testing.T) {
		chatID := newChat(t)
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(2)
			go func() {
				defer wg.Done()
				_ = SetMilestonesEnabled(ctx, chatID, true, 7)
			}()
			go func() {
				defer wg.Done()
				_ = SetWelcomeBackEnabled(ctx, chatID, true, 7)
			}()
		}
		wg.Wait()
		got, err := GetFresh(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if !got.MilestonesEnabled || !got.WelcomeBackEnabled {
			t.Errorf("a concurrent write was lost: %+v", got)
		}
	})
}

func TestCommunitySettingsOldCache(t *testing.T) {
	utilsCache.SetupTestMemoryMarshaler(t)
	ctx := context.Background()

	// A pre-Phase-47 Settings struct: every current tag except bd, bh, ms and wb.
	type preV47Settings struct {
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
		LoreEnabled        bool   `msgpack:"lo"`
		FollowupsEnabled   bool   `msgpack:"fu"`
		ReactTranslate     bool   `msgpack:"xt"`
		ReactRemind        bool   `msgpack:"xr"`
		ReactHighlight     bool   `msgpack:"xh"`
		MediaBanter        bool   `msgpack:"xm"`
		RitualMorning      bool   `msgpack:"xa"`
		RitualNight        bool   `msgpack:"xn"`
		ActiveFloor        bool   `msgpack:"af"`
		ChimeMedia         bool   `msgpack:"rcm"`
		ChimeMediaDrop     bool   `msgpack:"cmd"`
		RitualMorningHour  int    `msgpack:"rmh"`
		RitualNightHour    int    `msgpack:"rnh"`
		RitualThreadID     int64  `msgpack:"rtid"`
		WeeklyDigest       bool   `msgpack:"wd"`
		DigestWeekday      int    `msgpack:"wy"`
		DigestHour         int    `msgpack:"wh"`
		RoomMemoryEnabled  bool   `msgpack:"rm"`
	}

	chatID := newChat(t)
	if err := utilsCache.GetMarshal().Set(ctx, CacheKey(chatID), preV47Settings{
		ConsensusEnabled:   true,
		ConsensusThreshold: 5,
		AIReactMode:        AIReactModeLow,
		RitualMorning:      true,
		RoomMemoryEnabled:  true,
	}); err != nil {
		t.Fatalf("seed pre-Phase-47 cache: %v", err)
	}
	got, err := Get(ctx, chatID)
	if err != nil {
		t.Fatalf("Get(pre-Phase-47 cache): %v", err)
	}
	if got.BirthdaysEnabled || got.MilestonesEnabled || got.WelcomeBackEnabled {
		t.Errorf("the Phase 47 switches must decode off, got %+v", got)
	}
	if got.BirthdayHour != DefaultBirthdayHour {
		t.Errorf("BirthdayHour = %d, want %d", got.BirthdayHour, DefaultBirthdayHour)
	}
	if !got.ConsensusEnabled || !got.RoomMemoryEnabled || !got.RitualMorning {
		t.Errorf("older fields lost: %+v", got)
	}
}

func TestListBirthdayChats(t *testing.T) {
	ctx := context.Background()
	a, b, c, off := newChat(t), newChat(t), newChat(t), newChat(t)
	// newChat IDs descend with time: order the three by value so the assertions hold either way.
	ids := []int64{a, b, c}
	for i := 0; i < len(ids); i++ {
		for j := i + 1; j < len(ids); j++ {
			if ids[j] < ids[i] {
				ids[i], ids[j] = ids[j], ids[i]
			}
		}
	}
	for _, id := range ids {
		if err := SetBirthdaysEnabled(ctx, id, true, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := SetBirthdayHour(ctx, ids[1], 7, 1); err != nil {
		t.Fatal(err)
	}
	if err := SetRitualThreadID(ctx, ids[2], 55, 1); err != nil {
		t.Fatal(err)
	}
	if err := SetMilestonesEnabled(ctx, off, true, 1); err != nil {
		t.Fatal(err)
	}

	got, err := ListBirthdayChats(ctx, ids[0]-1, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d chats, want 3: %+v", len(got), got)
	}
	for i, want := range ids {
		if got[i].ChatID != want {
			t.Errorf("row %d = chat %d, want %d", i, got[i].ChatID, want)
		}
	}
	if got[0].Hour != 9 || got[1].Hour != 7 || got[2].ThreadID != 55 {
		t.Errorf("hour or thread wrong: %+v", got)
	}

	after, err := ListBirthdayChats(ctx, ids[0], 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 2 || after[0].ChatID != ids[1] {
		t.Errorf("cursor not honoured: %+v", after)
	}
	limited, err := ListBirthdayChats(ctx, ids[0]-1, 1)
	if err != nil || len(limited) != 1 || limited[0].ChatID != ids[0] {
		t.Errorf("limit not honoured: %+v, %v", limited, err)
	}
	if _, err := ListBirthdayChats(ctx, 0, 0); !errors.Is(err, ErrInvalidValue) {
		t.Errorf("limit 0 = %v, want ErrInvalidValue", err)
	}

	// A stored 0 (a direct insert that omits the column) reads as the default hour.
	zero := newChat(t)
	if err := db.DB.Create(&models.ChatPresence{ChatID: zero, BirthdaysEnabled: true, ConsensusThreshold: 3, ArchiveThreshold: 5, ArchiveEmojiMode: "positive", ArchiveDelivery: "copy", AIReactMode: "off", RitualMorningHour: 9, RitualNightHour: 22, DigestHour: 20}).Error; err != nil {
		t.Fatal(err)
	}
	row, err := ListBirthdayChats(ctx, zero-1, 1)
	if err != nil || len(row) != 1 || row[0].ChatID != zero || row[0].Hour != 9 {
		t.Errorf("hour 0 must read 9: %+v, %v", row, err)
	}
}
