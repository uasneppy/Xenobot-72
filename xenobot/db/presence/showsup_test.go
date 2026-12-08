//go:build testtools

package presence

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/vmihailenco/msgpack/v5"

	utilsCache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// showsUpSwitches reads the six Phase 39 switches in a fixed order.
func showsUpSwitches(s Settings) [6]bool {
	return [6]bool{s.ReactTranslate, s.ReactRemind, s.ReactHighlight, s.MediaBanter, s.RitualMorning, s.RitualNight}
}

func TestShowsUpSettings(t *testing.T) {
	ctx := context.Background()
	utilsCache.SetupTestMemoryMarshaler(t)
	setters := []func(context.Context, int64, bool, int64) error{
		SetReactTranslate, SetReactRemind, SetReactHighlight, SetMediaBanter, SetRitualMorning, SetRitualNight,
	}

	t.Run("a chat with no row reads all six off and creates no row", func(t *testing.T) {
		chatID := newChat(t)
		s, err := Get(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if showsUpSwitches(s) != [6]bool{} {
			t.Errorf("defaults = %v, want all off", showsUpSwitches(s))
		}
		if Defaults() != s {
			t.Errorf("Get of a chat with no row = %+v, want Defaults()", s)
		}
		if rowCount(t, chatID) != 0 {
			t.Fatal("a read created a row")
		}
	})

	t.Run("each switch is a column-targeted write that keeps the others", func(t *testing.T) {
		chatID := newChat(t)
		if err := SetLoreEnabled(ctx, chatID, true, 7); err != nil { // an unrelated column that must survive
			t.Fatal(err)
		}
		if _, err := Get(ctx, chatID); err != nil { // warm the cache
			t.Fatal(err)
		}
		var want [6]bool
		for i, set := range setters {
			if err := set(ctx, chatID, true, 7); err != nil {
				t.Fatalf("setter %d on: %v", i, err)
			}
			want[i] = true
			s, err := Get(ctx, chatID)
			if err != nil {
				t.Fatal(err)
			}
			if got := showsUpSwitches(s); got != want {
				t.Fatalf("after setter %d on: %v, want %v", i, got, want)
			}
			if !s.LoreEnabled {
				t.Fatalf("setter %d cleared lore_enabled", i)
			}
		}
		// A Go false is written, not skipped, and each write drops the cache key so the next read is new.
		for i, set := range setters {
			if err := set(ctx, chatID, false, 7); err != nil {
				t.Fatalf("setter %d off: %v", i, err)
			}
			want[i] = false
			s, err := Get(ctx, chatID)
			if err != nil {
				t.Fatal(err)
			}
			if got := showsUpSwitches(s); got != want {
				t.Fatalf("after setter %d off: %v, want %v", i, got, want)
			}
		}
		fresh, err := GetFresh(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if showsUpSwitches(fresh) != [6]bool{} || !fresh.LoreEnabled {
			t.Fatalf("GetFresh = %+v, want all six off and lore still on", fresh)
		}
	})

	t.Run("ListRitualChats pages through the chats with a ritual on", func(t *testing.T) {
		morning, night, both, none, other := newChat(t), newChat(t), newChat(t), newChat(t), newChat(t)
		if err := SetRitualMorning(ctx, morning, true, 7); err != nil {
			t.Fatal(err)
		}
		if err := SetRitualNight(ctx, night, true, 7); err != nil {
			t.Fatal(err)
		}
		if err := SetRitualMorning(ctx, both, true, 7); err != nil {
			t.Fatal(err)
		}
		if err := SetRitualNight(ctx, both, true, 7); err != nil {
			t.Fatal(err)
		}
		if err := SetMediaBanter(ctx, other, true, 7); err != nil { // a row with no ritual
			t.Fatal(err)
		}
		mine := map[int64]RitualChat{
			morning: {ChatID: morning, Morning: true, MorningHour: DefaultRitualMorningHour, NightHour: DefaultRitualNightHour, DigestWeekday: DefaultDigestWeekday, DigestHour: DefaultDigestHour},
			night:   {ChatID: night, Night: true, MorningHour: DefaultRitualMorningHour, NightHour: DefaultRitualNightHour, DigestWeekday: DefaultDigestWeekday, DigestHour: DefaultDigestHour},
			both:    {ChatID: both, Morning: true, Night: true, MorningHour: DefaultRitualMorningHour, NightHour: DefaultRitualNightHour, DigestWeekday: DefaultDigestWeekday, DigestHour: DefaultDigestHour},
		}
		var seen []RitualChat
		cursor := RitualCursorStart
		for page := 0; page < 10000; page++ {
			rows, err := ListRitualChats(ctx, cursor, 2)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) > 2 {
				t.Fatalf("page %d holds %d rows, want at most 2", page, len(rows))
			}
			for _, row := range rows {
				if row.ChatID <= cursor {
					t.Fatalf("page %d: chat %d is not above the cursor %d", page, row.ChatID, cursor)
				}
				cursor = row.ChatID
				if _, ok := mine[row.ChatID]; ok {
					seen = append(seen, row)
				}
				if row.ChatID == none || row.ChatID == other {
					t.Fatalf("chat %d has no ritual on and was listed", row.ChatID)
				}
			}
			if len(rows) < 2 {
				break
			}
		}
		if len(seen) != 3 {
			t.Fatalf("listed %d of this test's chats, want 3: %+v", len(seen), seen)
		}
		if !slices.IsSortedFunc(seen, func(a, b RitualChat) int { return cmp.Compare(a.ChatID, b.ChatID) }) {
			t.Errorf("chats are not in ascending order: %+v", seen)
		}
		for _, row := range seen {
			if row != mine[row.ChatID] {
				t.Errorf("listed %+v, want %+v", row, mine[row.ChatID])
			}
		}
		if _, err := ListRitualChats(ctx, RitualCursorStart, 0); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("limit 0 err = %v, want ErrInvalidValue", err)
		}
		if rowCount(t, none) != 0 {
			t.Error("listing created a row")
		}
	})

	t.Run("ListRitualChats includes digest-only groups with custom hours and ThreadID", func(t *testing.T) {
		digestOnly := newChat(t)
		if err := SetWeeklyDigest(ctx, digestOnly, true, 9); err != nil {
			t.Fatal(err)
		}
		if err := SetRitualMorningHour(ctx, digestOnly, 6, 9); err != nil {
			t.Fatal(err)
		}
		if err := SetRitualNightHour(ctx, digestOnly, 23, 9); err != nil {
			t.Fatal(err)
		}
		if err := SetDigestWeekday(ctx, digestOnly, 3, 9); err != nil {
			t.Fatal(err)
		}
		if err := SetDigestHour(ctx, digestOnly, 12, 9); err != nil {
			t.Fatal(err)
		}
		if err := SetRitualThreadID(ctx, digestOnly, 777, 9); err != nil {
			t.Fatal(err)
		}
		rows, err := ListRitualChats(ctx, digestOnly-1, 10)
		if err != nil {
			t.Fatal(err)
		}
		var found *RitualChat
		for i := range rows {
			if rows[i].ChatID == digestOnly {
				found = &rows[i]
				break
			}
		}
		want := RitualChat{
			ChatID:        digestOnly,
			WeeklyDigest:  true,
			MorningHour:   6,
			NightHour:     23,
			DigestWeekday: 3,
			DigestHour:    12,
			ThreadID:      777,
		}
		if found == nil || *found != want {
			t.Fatalf("digest-only RitualChat = %+v, want %+v", found, want)
		}
	})

	t.Run("Phase 45 ritual and digest setters validate bounds and preserve unrelated columns", func(t *testing.T) {
		badChat := newChat(t)
		for _, bad := range []int{0, 4, 13} {
			if err := SetRitualMorningHour(ctx, badChat, bad, 1); !errors.Is(err, ErrInvalidValue) {
				t.Errorf("SetRitualMorningHour(%d) = %v, want ErrInvalidValue", bad, err)
			}
		}
		for _, bad := range []int{0, 17, 24} {
			if err := SetRitualNightHour(ctx, badChat, bad, 1); !errors.Is(err, ErrInvalidValue) {
				t.Errorf("SetRitualNightHour(%d) = %v, want ErrInvalidValue", bad, err)
			}
		}
		if err := SetRitualThreadID(ctx, badChat, -1, 1); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("SetRitualThreadID(-1) = %v, want ErrInvalidValue", err)
		}
		for _, bad := range []int{-1, 7} {
			if err := SetDigestWeekday(ctx, badChat, bad, 1); !errors.Is(err, ErrInvalidValue) {
				t.Errorf("SetDigestWeekday(%d) = %v, want ErrInvalidValue", bad, err)
			}
		}
		for _, bad := range []int{0, 8, 10, 15, 22} {
			if err := SetDigestHour(ctx, badChat, bad, 1); !errors.Is(err, ErrInvalidValue) {
				t.Errorf("SetDigestHour(%d) = %v, want ErrInvalidValue", bad, err)
			}
		}
		if rowCount(t, badChat) != 0 {
			t.Fatal("invalid ritual/digest setters created a row")
		}

		chatID := newChat(t)
		if err := SetLoreEnabled(ctx, chatID, true, 10); err != nil {
			t.Fatal(err)
		}
		if err := SetRitualMorningHour(ctx, chatID, 5, 10); err != nil {
			t.Fatal(err)
		}
		if err := SetRitualNightHour(ctx, chatID, 18, 10); err != nil {
			t.Fatal(err)
		}
		if err := SetRitualThreadID(ctx, chatID, 456, 10); err != nil {
			t.Fatal(err)
		}
		if err := SetWeeklyDigest(ctx, chatID, true, 10); err != nil {
			t.Fatal(err)
		}
		if err := SetDigestWeekday(ctx, chatID, 0, 10); err != nil {
			t.Fatal(err)
		}
		if err := SetDigestHour(ctx, chatID, 21, 10); err != nil {
			t.Fatal(err)
		}
		if err := SetWeeklyDigest(ctx, chatID, false, 10); err != nil {
			t.Fatal(err)
		}
		if err := SetRitualThreadID(ctx, chatID, 0, 10); err != nil {
			t.Fatal(err)
		}
		got, err := Get(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if !got.LoreEnabled || got.RitualMorningHour != 5 || got.RitualNightHour != 18 ||
			got.RitualThreadID != 0 || got.WeeklyDigest || got.DigestWeekday != 0 || got.DigestHour != 21 {
			t.Fatalf("unexpected settings after Phase 45 ritual/digest writes: %+v", got)
		}
	})
}

func TestShowsUpSettingsOldCache(t *testing.T) {
	// The previous build's Settings carried none of the six new fields: a value it cached decodes them off.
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
		LoreEnabled        bool   `msgpack:"lo"`
		FollowupsEnabled   bool   `msgpack:"fu"`
	}
	raw, err := msgpack.Marshal(oldSettings{ConsensusEnabled: true, ConsensusThreshold: 3, LoreEnabled: true, FollowupsEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var s Settings
	if err := msgpack.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	s = normalizeSettings(s)
	if showsUpSwitches(s) != [6]bool{} {
		t.Errorf("a value cached by the previous build = %v, want all six off", showsUpSwitches(s))
	}
	if !s.ConsensusEnabled || !s.LoreEnabled || !s.FollowupsEnabled {
		t.Errorf("the old fields were lost: %+v", s)
	}
}

func TestClearRitualThreadIf(t *testing.T) {
	ctx := context.Background()
	utilsCache.SetupTestMemoryMarshaler(t)
	chatID := newChat(t)
	if err := SetRitualThreadID(ctx, chatID, 77, 1); err != nil {
		t.Fatal(err)
	}
	if changed, err := ClearRitualThreadIf(ctx, chatID, 88); err != nil || changed {
		t.Fatalf("a clear of another topic = (%v, %v), want no change", changed, err)
	}
	if changed, err := ClearRitualThreadIf(ctx, chatID, 0); err != nil || changed {
		t.Fatalf("a clear of topic 0 = (%v, %v), want no change", changed, err)
	}
	if got, err := GetFresh(ctx, chatID); err != nil || got.RitualThreadID != 77 {
		t.Fatalf("RitualThreadID = %d (err %v), want 77 kept", got.RitualThreadID, err)
	}
	if changed, err := ClearRitualThreadIf(ctx, chatID, 77); err != nil || !changed {
		t.Fatalf("a clear of the stored topic = (%v, %v), want a change", changed, err)
	}
	if got, err := Get(ctx, chatID); err != nil || got.RitualThreadID != 0 {
		t.Fatalf("cached RitualThreadID = %d (err %v), want 0 after the clear", got.RitualThreadID, err)
	}
	if changed, err := ClearRitualThreadIf(ctx, chatID, 77); err != nil || changed {
		t.Fatalf("a second clear = (%v, %v), want no change", changed, err)
	}
}
