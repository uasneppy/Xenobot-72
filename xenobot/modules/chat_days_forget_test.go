//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/groupplan"
	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
)

const (
	dayAliceMsg = 5001
	dayBobMsg   = 5002
	dayOwnToA   = 9001
	dayOwnToB   = 9002
)

var (
	daySeedPoints = []string{
		"month alice", "month bob", "day alice", "day bob", "day both", "notes alice", "notes bob",
	}
	// What stays once Alice is forgotten, or her message is.
	dayBobPoints = []string{"day bob", "month bob", "notes bob"}
)

func nilRedis() *redis.Client { return nil }

// dayNoProvider leaves the server without any conversation provider.
func dayNoProvider(t *testing.T) {
	t.Helper()
	chatSwap(t, &config.AppConfig.AnthropicAPIKey, "")
	chatSwap(t, &config.AppConfig.GeminiAPIKey, "")
	chatSwap(t, &config.AppConfig.FeatherlessAPIKey, "")
}

// daySeed is one chat with everything a removal can touch, and another chat that must stay.
type daySeed struct {
	*chatDaysEnv
	alice, bob *gotgbot.User
	other      int64
}

func newDaySeed(t *testing.T) *daySeed {
	t.Helper()
	s := &daySeed{chatDaysEnv: newChatDaysEnv(t), other: uniqueModuleChatID()}
	s.alice, s.bob = s.member("Alice"), s.member("Bob")
	t.Cleanup(func() {
		ctx := context.Background()
		_ = daymem.DeleteChat(ctx, s.other)
		for _, chatID := range []int64{s.chatID, s.other} {
			_ = groupplan.DeleteChat(ctx, chatID)
		}
	})
	s.row(s.chatID, models.ChatDayMonth, "2025-11-01", map[string][]int64{"month alice": {s.alice.Id}, "month bob": {s.bob.Id}})
	s.row(s.chatID, models.ChatDayDay, s.date(2), map[string][]int64{
		"day alice": {s.alice.Id}, "day bob": {s.bob.Id}, "day both": {s.alice.Id, s.bob.Id},
	})
	s.row(s.chatID, models.ChatDayNotes, s.today, map[string][]int64{"notes alice": {s.alice.Id}, "notes bob": {s.bob.Id}})
	s.row(s.other, models.ChatDayDay, s.date(2), map[string][]int64{"other chat": {s.alice.Id}})

	due := time.Now().Add(48 * time.Hour)
	plan := func(chatID int64, what string, msgs []int64, sources ...int64) groupplan.Plan {
		return groupplan.Plan{
			ChatID: chatID, What: what, Date: "2030-01-02", Sources: sources, Messages: msgs,
			MadeAt: time.Now(), Next: models.ChatPlanBefore, DueAt: due,
		}
	}
	if err := groupplan.Sync(context.Background(), s.chatID, []groupplan.Plan{
		plan(s.chatID, "alice goes", []int64{dayAliceMsg}, s.alice.Id),
		plan(s.chatID, "both go", []int64{dayAliceMsg, dayBobMsg}, s.alice.Id, s.bob.Id),
		plan(s.chatID, "bob goes", []int64{dayBobMsg}, s.bob.Id),
	}); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	for _, w := range []chatOwnWord{
		{MessageID: dayOwnToA, AnsweredID: s.alice.Id, ReplyTo: []int64{dayAliceMsg}, Text: "to Alice"},
		{MessageID: dayOwnToB, AnsweredID: s.bob.Id, ReplyTo: []int64{dayBobMsg}, Text: "to Bob"},
	} {
		w.At = time.Now().Unix()
		chatKeepOwnWord(context.Background(), s.rc, s.chatID, w)
	}
	for _, key := range s.gateKeys() {
		if err := s.rc.Set(context.Background(), key, "1", time.Hour).Err(); err != nil {
			t.Fatalf("Set: %v", err)
		}
	}
	s.wantPoints(daySeedPoints...)
	s.wantPlans("alice goes", "bob goes", "both go")
	s.wantOwn(dayOwnToA, dayOwnToB)
	return s
}

// row stores one memory directly, each point made from the messages of its people.
func (s *daySeed) row(chatID int64, kind, date string, points map[string][]int64) {
	s.t.Helper()
	day := models.ChatDay{ChatID: chatID, Kind: kind, Day: date, LastLogID: 1}
	if err := db.DB.Create(&day).Error; err != nil {
		s.t.Fatalf("Create day: %v", err)
	}
	pos := 0
	for text, people := range points {
		point := models.ChatDayPoint{ChatID: chatID, DayID: day.ID, Pos: pos, Text: text}
		pos++
		if err := db.DB.Create(&point).Error; err != nil {
			s.t.Fatalf("Create point: %v", err)
		}
		for _, id := range people {
			msg := int64(dayAliceMsg)
			if id == s.bob.Id {
				msg = dayBobMsg
			}
			for _, link := range []models.ChatDayLink{
				{Kind: models.ChatDayLinkAbout, Ref: id},
				{Kind: models.ChatDayLinkSource, Ref: id},
				{Kind: models.ChatDayLinkMessage, Ref: msg},
			} {
				link.ChatID, link.PointID = chatID, point.ID
				if err := db.DB.Create(&link).Error; err != nil {
					s.t.Fatalf("Create link: %v", err)
				}
			}
		}
	}
}

// gateKeys are the gate's keys and every per-date key of the last 8 dates.
func (s *daySeed) gateKeys() []string {
	keys := []string{chatDaysKey(s.chatID, "n"), chatDaysKey(s.chatID, "cd"), chatDaysKey(s.chatID, "last")}
	for back := range 8 {
		for _, part := range []string{"done:", "try:", "bad:", "wait:"} {
			keys = append(keys, chatDaysKey(s.chatID, part+s.date(back)))
		}
	}
	return keys
}

func dayPointsOf(t *testing.T, chatID int64) []string {
	t.Helper()
	var texts []string
	if err := db.DB.Model(&models.ChatDayPoint{}).Where("chat_id = ?", chatID).Pluck("text", &texts).Error; err != nil {
		t.Fatalf("points: %v", err)
	}
	slices.Sort(texts)
	return texts
}

func dayPlansOf(t *testing.T, chatID int64) []string {
	t.Helper()
	plans, err := groupplan.Open(context.Background(), chatID)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	var whats []string
	for _, p := range plans {
		whats = append(whats, p.What)
	}
	slices.Sort(whats)
	return whats
}

func (s *daySeed) wantPoints(want ...string) {
	s.t.Helper()
	slices.Sort(want)
	if got := dayPointsOf(s.t, s.chatID); !slices.Equal(got, want) {
		s.t.Errorf("points = %q, want %q", got, want)
	}
	if got := dayPointsOf(s.t, s.other); !slices.Equal(got, []string{"other chat"}) {
		s.t.Errorf("another chat's points = %q", got)
	}
}

func (s *daySeed) wantPlans(want ...string) {
	s.t.Helper()
	if got := dayPlansOf(s.t, s.chatID); !slices.Equal(got, want) {
		s.t.Errorf("plans = %q, want %q", got, want)
	}
}

func (s *daySeed) wantOwn(want ...int64) {
	s.t.Helper()
	words, err := chatOwnWords(context.Background(), s.rc, s.chatID, 0)
	if err != nil {
		s.t.Fatalf("chatOwnWords: %v", err)
	}
	var got []int64
	for _, w := range words {
		got = append(got, w.MessageID)
	}
	if !slices.Equal(got, want) {
		s.t.Errorf("own words = %v, want %v", got, want)
	}
}

// rows counts the chat's day rows of any kind, gone ones included.
func (s *daySeed) rows() int64 {
	s.t.Helper()
	var n int64
	if err := db.DB.Model(&models.ChatDay{}).Where("chat_id = ?", s.chatID).Count(&n).Error; err != nil {
		s.t.Fatalf("Count: %v", err)
	}
	return n
}

func (s *daySeed) wantNothingLeft() {
	s.t.Helper()
	s.wantPoints()
	s.wantPlans()
	s.wantOwn()
	if n := s.rows(); n != 0 {
		s.t.Errorf("%d day rows remain", n)
	}
	if n, err := s.rc.Exists(context.Background(), s.gateKeys()...).Result(); err != nil || n != 0 {
		s.t.Errorf("%d day keys remain (%v)", n, err)
	}
}

func (s *daySeed) forgetMeCommand() {
	msg := s.message(s.alice, "/forgetme")
	msg.Entities = []gotgbot.MessageEntity{{Type: "bot_command", Offset: 0, Length: int64(len("/forgetme"))}}
	s.deliver(msg)
}

// TestDayRemovalTable: one case per row of the design's "Removing things".
func TestDayRemovalTable(t *testing.T) {
	member := func(t *testing.T, s *daySeed) {
		// Shared points go too; the shared plan stays, because it names nobody.
		s.wantPoints(dayBobPoints...)
		s.wantPlans("bob goes", "both go")
		s.wantOwn(dayOwnToB)
		plans, err := groupplan.Open(context.Background(), s.chatID)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range plans {
			if slices.Contains(p.Sources, s.alice.Id) {
				t.Errorf("plan %q still holds Alice", p.What)
			}
		}
	}
	message := func(_ *testing.T, s *daySeed) {
		s.wantPoints(dayBobPoints...)
		s.wantPlans("bob goes")
		s.wantOwn(dayOwnToB)
	}
	everything := func(t *testing.T, s *daySeed) {
		s.wantNothingLeft()
		conv, err := chatconv.GetFresh(context.Background(), s.chatID)
		if err != nil || conv.DaysEnabled || conv.DaysWriter != "" {
			t.Errorf("Daily memory is still on: %+v (%v)", conv, err)
		}
	}
	off := func(apply func(context.Context, int64, bool, int64) chatApplyResult) func(*testing.T, *daySeed) {
		return func(t *testing.T, s *daySeed) {
			if res := apply(context.Background(), s.chatID, false, 1); res.Outcome != chatApplied {
				t.Fatalf("Off = %+v", res)
			}
		}
	}
	for _, c := range []struct {
		name  string
		act   func(*testing.T, *daySeed)
		check func(*testing.T, *daySeed)
	}{
		{"/forgetme", func(t *testing.T, s *daySeed) {
			s.forgetMeCommand()
			if sends := s.sends(); len(sends) != 1 || sends[0] != chatCanned(t, "chat_forgetme_done") {
				t.Fatalf("/forgetme answered %q", sends)
			}
		}, member},
		{"a seen leave", func(_ *testing.T, s *daySeed) {
			chatForgetMemberAt(context.Background(), s.chatID, s.alice.Id, time.Now().Unix())
		}, member},
		{"/aiforget", func(t *testing.T, s *daySeed) {
			target := s.message(s.alice, "a line")
			target.MessageId = dayAliceMsg
			s.deliver(s.commandMessage(s.alice, "/aiforget", target))
			if sends := s.sends(); len(sends) != 1 || sends[0] != chatCanned(t, "chat_aiforget_done") {
				t.Fatalf("/aiforget answered %q", sends)
			}
		}, message},
		{"an AI spam deletion", func(t *testing.T, s *daySeed) {
			task := aispamTask{bot: s.bot, chatID: s.chatID, messageID: dayAliceMsg, userID: s.alice.Id, itemKey: "m:5001"}
			if r := aispamRemove(task); !r.gone {
				t.Fatalf("aispamRemove = %+v", r)
			}
		}, message},
		{"/del", func(t *testing.T, s *daySeed) {
			if deleted, err := modDeleteForAdmin(s.bot, s.chatID, s.alice.Id, dayAliceMsg); err != nil || !deleted {
				t.Fatalf("modDeleteForAdmin = %v %v", deleted, err)
			}
		}, message},
		{"/purge", func(_ *testing.T, s *daySeed) {
			gone, _ := modDeleteMany(s.bot, s.chatID, []int64{dayAliceMsg})
			modForgetDeleted(s.chatID, gone, s.alice.Id)
		}, message},
		{"a late edit", func(_ *testing.T, s *daySeed) {
			deletionInlineSettle(context.Background(), s.bot,
				deletionAction{ChatID: s.chatID, MessageID: dayAliceMsg, Kind: deletion.KindMemberEdited}, nil)
		}, message},
		{"Daily memory off", off(applyChatDays), everything},
		{"Conversations off", off(applyChatEnabled), everything},
		{"Message log off", off(applyChatLog), everything},
		{"Memory off", off(applyChatMemories), everything},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newDaySeed(t)
			c.act(t, s)
			c.check(t, s)
		})
	}
}

// TestDayRemovalBeyondTheLog: a message removed long after it left the log, or where the log is not read at
// all, still takes its days with it; a group with Daily memory off is not asked.
func TestDayRemovalBeyondTheLog(t *testing.T) {
	for _, c := range []struct {
		name   string
		before func(*testing.T, *daySeed)
		keep   bool
	}{
		{"without Redis", func(t *testing.T, _ *daySeed) { chatSwap(t, &chatRedisClient, nilRedis) }, false},
		{"without a provider", func(t *testing.T, _ *daySeed) { dayNoProvider(t) }, false},
		{"with the message log off", func(t *testing.T, s *daySeed) {
			if err := chatconv.SetLogEnabled(context.Background(), s.chatID, false, 1); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"off the server's list", func(t *testing.T, _ *daySeed) {
			chatSwap(t, &config.AppConfig.ChatAllowedGroups, []int64{1})
			chatSwap(t, &chatRedisClient, nilRedis)
		}, false},
		{"settings unreadable", func(t *testing.T, _ *daySeed) {
			chatSwap(t, &chatSettingsLookup, func(context.Context, int64) (chatconv.Settings, error) {
				return chatconv.Settings{}, errors.New("db down")
			})
			chatSwap(t, &chatRedisClient, nilRedis)
		}, false},
		{"Daily memory off", func(t *testing.T, s *daySeed) {
			if err := chatconv.SetDays(context.Background(), s.chatID, false, "", 1); err != nil {
				t.Fatal(err)
			}
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newDaySeed(t)
			c.before(t, s)
			chatForgetModerated(s.chatID, dayAliceMsg)
			if c.keep {
				s.wantPoints(daySeedPoints...)
				s.wantPlans("alice goes", "bob goes", "both go")
				return
			}
			s.wantPoints(dayBobPoints...)
			s.wantPlans("bob goes")
		})
	}
}

// TestDayRemovalTombstoneFirst: a write in flight looks for the tombstone after it wrote, so the tombstone is
// there before the points are deleted.
func TestDayRemovalTombstoneFirst(t *testing.T) {
	s := newDaySeed(t)
	marked := false
	real := chatDaysDeleteMessages
	chatSwap(t, &chatDaysDeleteMessages, func(ctx context.Context, chatID int64, ids ...int64) (int64, error) {
		n, err := s.rc.Exists(ctx, chatAIForgetKey(chatID, dayAliceMsg)).Result()
		marked = err == nil && n == 1
		return real(ctx, chatID, ids...)
	})
	chatForgetModerated(s.chatID, dayAliceMsg)
	if !marked {
		t.Error("the points were deleted before the tombstone was written")
	}
}

// TestDaySeenLeaveWhileOff: a moved group keeps its days with the switch off, and a leave still removes them.
func TestDaySeenLeaveWhileOff(t *testing.T) {
	s := newDaySeed(t)
	if err := chatconv.SetDays(context.Background(), s.chatID, false, "", 1); err != nil {
		t.Fatal(err)
	}
	chatForgetMemberAt(context.Background(), s.chatID, s.alice.Id, 0)
	s.wantPoints(dayBobPoints...)
}

// TestDayClearAllKeepsDays: /memories Clear all removes notes, follow-ups and reminders, not days.
func TestDayClearAllKeepsDays(t *testing.T) {
	s := newDaySeed(t)
	if err := chatForgetMemberStrict(context.Background(), s.chatID, s.alice.Id, 0); err != nil {
		t.Fatalf("chatForgetMemberStrict: %v", err)
	}
	s.wantPoints(daySeedPoints...)
}

// TestDayRemovalTriesAll: a deletion that fails does not stop the others, and the failure is reported.
func TestDayRemovalTriesAll(t *testing.T) {
	ctx := context.Background()
	down := errors.New("db down")

	t.Run("a member", func(t *testing.T) {
		s := newDaySeed(t)
		chatSwap(t, &chatDaysDeleteMember, func(context.Context, int64, int64) (int64, error) { return 0, down })
		removed, err := chatDaysForgetMember(ctx, s.chatID, s.alice.Id)
		// The pass by name still takes the four points that name her.
		if !errors.Is(err, down) || removed != 7 {
			t.Errorf("chatDaysForgetMember = %d %v, want 7 (four points, two plans and a line) and the failure", removed, err)
		}
		s.wantPlans("bob goes", "both go")
		s.wantOwn(dayOwnToB)
	})
	t.Run("messages", func(t *testing.T) {
		s := newDaySeed(t)
		chatSwap(t, &chatDaysDeleteMessages, func(context.Context, int64, ...int64) (int64, error) { return 0, down })
		removed, err := chatDaysForgetMessages(ctx, s.chatID, dayAliceMsg)
		if !errors.Is(err, down) || removed != 3 {
			t.Errorf("chatDaysForgetMessages = %d %v, want 3 and the failure", removed, err)
		}
		s.wantPlans("bob goes")
		s.wantOwn(dayOwnToB)
	})
	t.Run("everything", func(t *testing.T) {
		s := newDaySeed(t)
		chatSwap(t, &chatDaysDeleteChat, func(context.Context, int64) error { return down })
		if err := chatDaysDeleteEverything(ctx, s.chatID, false); !errors.Is(err, down) {
			t.Errorf("chatDaysDeleteEverything = %v", err)
		}
		s.wantPlans()
		s.wantOwn()
		if n, err := s.rc.Exists(ctx, s.gateKeys()...).Result(); err != nil || n != 0 {
			t.Errorf("%d day keys remain (%v)", n, err)
		}
	})
	for name, apply := range map[string]func(context.Context, int64, bool, int64) chatApplyResult{
		"conversations": applyChatEnabled, "memory": applyChatMemories, "log": applyChatLog,
	} {
		t.Run(name+" off after an earlier failure", func(t *testing.T) {
			s := newDaySeed(t)
			// The first delete of each switch: the notes for two of them, the lore for the log.
			chatSwap(t, &chatNotesDeleteChat, func(context.Context, int64) error { return down })
			chatSwap(t, &chatLoreDeleteChat, func(context.Context, int64) error { return down })
			if res := apply(ctx, s.chatID, false, 1); res.Outcome != chatSaveFailed {
				t.Errorf("Off = %+v, want a failed save", res)
			}
			s.wantNothingLeft()
		})
	}
}

// TestDayOwnerSwitchesAndFailedDeletes: a failed delete is a failed save and the next press deletes; a chat
// that never had Daily memory on writes nothing about it.
func TestDayOwnerSwitchesAndFailedDeletes(t *testing.T) {
	ctx := context.Background()
	down := errors.New("db down")
	for name, apply := range map[string]func(context.Context, int64, bool, int64) chatApplyResult{
		"days": applyChatDays, "conversations": applyChatEnabled, "log": applyChatLog, "memory": applyChatMemories,
	} {
		t.Run(name, func(t *testing.T) {
			s := newDaySeed(t)
			chatSwap(t, &chatDaysDeleteChat, func(context.Context, int64) error { return down })
			if res := apply(ctx, s.chatID, false, 1); res.Outcome != chatSaveFailed {
				t.Fatalf("Off with a failing delete = %+v", res)
			}
			chatDaysDeleteChat = daymem.DeleteChat
			// The switch is stored as off by now; the press still deletes.
			if res := apply(ctx, s.chatID, false, 1); res.Outcome != chatApplied {
				t.Fatalf("Off again = %+v", res)
			}
			s.wantNothingLeft()
		})
	}
	t.Run("never on", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		chatConvCleanup(t, chatID)
		withChatRuntime(t)
		writes := 0
		real := chatConvWrites.Days
		chatSwap(t, &chatConvWrites.Days, func(ctx context.Context, chatID int64, on bool, writer string, by int64) error {
			writes++
			return real(ctx, chatID, on, writer, by)
		})
		for _, apply := range []func(context.Context, int64, bool, int64) chatApplyResult{
			applyChatEnabled, applyChatLog, applyChatMemories,
		} {
			if res := apply(ctx, chatID, false, 1); res.Outcome != chatApplied {
				t.Fatalf("Off = %+v", res)
			}
		}
		if writes != 0 {
			t.Errorf("Daily memory was written %d times in a chat that never had it on", writes)
		}
	})
}

// TestDayDeleteEverythingStillOn: with the switch left on, the last 7 days stay deleted and nothing said
// before the press is read again; a log or zone that cannot be read deletes nothing.
func TestDayDeleteEverythingStillOn(t *testing.T) {
	ctx := context.Background()

	t.Run("wipes", func(t *testing.T) {
		s := newDaySeed(t)
		s.msg = 7000
		last := s.say(s.bob.Id, "Bob", "newest", time.Now().Unix())
		if err := chatDaysDeleteEverything(ctx, s.chatID, true); err != nil {
			t.Fatal(err)
		}
		s.wantPoints()
		s.wantPlans()
		s.wantOwn()
		closed, err := daymem.Closed(ctx, s.chatID, s.date(30))
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]bool{}
		for back := 1; back <= 7; back++ {
			want[s.date(back)] = true
		}
		if len(closed) != len(want) {
			t.Errorf("closed = %v, want the 7 days before today", closed)
		}
		for date := range want {
			if !closed[date] {
				t.Errorf("%s is not closed", date)
			}
		}
		basis, err := daymem.BasisOf(ctx, s.chatID, s.today)
		// The newest of the log and of the bot's own lines.
		if err != nil || basis.Covered != max(last, dayOwnToB) {
			t.Errorf("basis = %+v %v, want covered %d", basis, err, max(last, dayOwnToB))
		}
		if n, err := s.rc.Exists(ctx, s.gateKeys()...).Result(); err != nil || n != 0 {
			t.Errorf("%d day keys remain (%v)", n, err)
		}
	})
	t.Run("no Redis", func(t *testing.T) {
		s := newDaySeed(t)
		chatSwap(t, &chatRedisClient, nilRedis)
		if err := chatDaysDeleteEverything(ctx, s.chatID, true); err != nil {
			t.Fatal(err)
		}
		s.wantPoints()
		if basis, err := daymem.BasisOf(ctx, s.chatID, s.today); err != nil || basis.Covered != 0 {
			t.Errorf("basis = %+v %v", basis, err)
		}
	})
	for name, breakIt := range map[string]func(*testing.T, *daySeed){
		"the log unreadable": func(t *testing.T, s *daySeed) {
			if err := s.rc.Set(ctx, chatLogKey(s.chatID), "not a sorted set", time.Hour).Err(); err != nil {
				t.Fatal(err)
			}
		},
		"the zone unreadable": func(t *testing.T, _ *daySeed) {
			chatSwap(t, &chatTimezoneLookup, func(context.Context, int64) (string, error) {
				return "", errors.New("db down")
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newDaySeed(t)
			breakIt(t, s)
			if err := chatDaysDeleteEverything(ctx, s.chatID, true); err == nil {
				t.Fatal("no error")
			}
			s.wantPoints(daySeedPoints...)
			s.wantPlans("alice goes", "bob goes", "both go")
			s.wantOwn(dayOwnToA, dayOwnToB)
		})
	}
}

func TestApplyChatDays(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (*chatDaysEnv, *[]dayTask) {
		env := newChatDaysEnv(t)
		if err := chatconv.SetDays(ctx, env.chatID, false, "", 1); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = db.DB.Where("chat_id = ?", env.chatID).Delete(&models.ChatPresence{}).Error
		})
		offered := &[]dayTask{}
		chatDaysOffer = func(task dayTask) bool {
			*offered = append(*offered, task)
			return true
		}
		return env, offered
	}
	ambient := func(t *testing.T, chatID int64) bool {
		t.Helper()
		settings, err := presence.GetFresh(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		return settings.AmbientContext
	}
	stored := func(t *testing.T, chatID int64) chatconv.Settings {
		t.Helper()
		conv, err := chatconv.GetFresh(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		return conv
	}

	t.Run("on", func(t *testing.T) {
		env, offered := setup(t)
		res := applyChatDays(ctx, env.chatID, true, 1)
		if res.Outcome != chatApplied || res.Settings == nil || !res.Settings.DaysEnabled {
			t.Fatalf("On = %+v", res)
		}
		if got := stored(t, env.chatID); !got.DaysEnabled || got.DaysWriter != chatconv.ProviderAnthropic {
			t.Errorf("stored %+v", got)
		}
		if !ambient(t, env.chatID) {
			t.Error("Room context is not on")
		}
		if want := []dayTask{{chatID: env.chatID, kind: chatDaysCatchup}}; !slices.Equal(*offered, want) {
			t.Errorf("offered %+v", *offered)
		}
		// Already on with the same writer: nothing is stored or offered.
		chatSwap(t, &chatConvWrites.Days, func(context.Context, int64, bool, string, int64) error {
			t.Error("written again")
			return nil
		})
		if res := applyChatDays(ctx, env.chatID, true, 1); res.Outcome != chatApplied || len(*offered) != 1 {
			t.Errorf("On again = %+v, offered %d", res, len(*offered))
		}
	})
	t.Run("no writer", func(t *testing.T) {
		env, offered := setup(t)
		dayNoProvider(t)
		if res := applyChatDays(ctx, env.chatID, true, 1); res.Outcome != chatNoWriter {
			t.Fatalf("On = %+v", res)
		}
		if stored(t, env.chatID).DaysEnabled || ambient(t, env.chatID) || len(*offered) != 0 {
			t.Error("a refusal wrote something")
		}
	})
	t.Run("Room context fails", func(t *testing.T) {
		env, offered := setup(t)
		chatSwap(t, &presenceWrites.AmbientContext, func(context.Context, int64, bool, int64) error {
			return errors.New("db down")
		})
		if res := applyChatDays(ctx, env.chatID, true, 1); res.Outcome != chatSaveFailed {
			t.Fatalf("On = %+v", res)
		}
		if stored(t, env.chatID).DaysEnabled || len(*offered) != 0 {
			t.Error("Daily memory is on although Room context failed")
		}
	})
	t.Run("off with a failing write deletes nothing", func(t *testing.T) {
		s := newDaySeed(t)
		chatSwap(t, &chatConvWrites.Days, func(context.Context, int64, bool, string, int64) error {
			return errors.New("db down")
		})
		if res := applyChatDays(ctx, s.chatID, false, 1); res.Outcome != chatSaveFailed {
			t.Fatalf("Off = %+v", res)
		}
		s.wantPoints(daySeedPoints...)
	})
}

// TestDaysSupergroupMove: days move and are kept unused, plans, kept lines and day keys go, the old chat's
// switch goes off, whichever side announces the move and however often.
func TestDaysSupergroupMove(t *testing.T) {
	ctx := context.Background()
	// true is the announcement in the old chat, false the one in the new chat. One may be all that arrives.
	for name, steps := range map[string][]bool{
		"to then from": {true, false}, "from then to": {false, true}, "to only": {true}, "from only": {false},
	} {
		t.Run(name, func(t *testing.T) {
			s := newDaySeed(t)
			newID := uniqueModuleChatID()
			chatConvCleanup(t, newID)
			t.Cleanup(func() {
				_ = daymem.DeleteChat(ctx, newID)
				_ = db.DB.Where("chat_id = ?", newID).Delete(&models.ChatPresence{}).Error
			})
			for _, to := range slices.Concat(steps, steps) {
				update := migrateContext(s.bot, staffSupergroup(s.chatID), newID, 0)
				if !to {
					update = migrateContext(s.bot, staffSupergroup(newID), 0, s.chatID)
				}
				_ = staffWatchersModule.onMigrateMessage(s.bot, update)
			}
			// Today's notes are dropped with the message IDs they were made from.
			want := []string{"day alice", "day bob", "day both", "month alice", "month bob"}
			if got := dayPointsOf(t, newID); !slices.Equal(got, want) {
				t.Errorf("moved points = %q, want %q", got, want)
			}
			if got := dayPointsOf(t, s.chatID); len(got) != 0 {
				t.Errorf("points left behind: %q", got)
			}
			s.wantPlans()
			s.wantOwn()
			if n, err := s.rc.Exists(ctx, s.gateKeys()...).Result(); err != nil || n != 0 {
				t.Errorf("%d day keys remain (%v)", n, err)
			}
			if conv, err := chatconv.GetFresh(ctx, s.chatID); err != nil || conv.DaysEnabled {
				t.Errorf("the old chat still has Daily memory on: %+v (%v)", conv, err)
			}
			// Unused while off, kept when it is turned on again.
			if chatDaysOn(ctx, newID) {
				t.Error("the new chat has Daily memory on")
			}
			for _, on := range []func(context.Context, int64, bool, int64) error{
				chatconv.SetEnabled, chatconv.SetLogEnabled, chatconv.SetMemoriesEnabled,
			} {
				if err := on(ctx, newID, true, 1); err != nil {
					t.Fatal(err)
				}
			}
			chatDaysOffer = func(dayTask) bool { return true }
			if res := applyChatDays(ctx, newID, true, 1); res.Outcome != chatApplied {
				t.Fatalf("On = %+v", res)
			}
			if got := dayPointsOf(t, newID); !slices.Equal(got, want) {
				t.Errorf("turning it on deleted days: %q", got)
			}
		})
	}
}

// TestDaysSupergroupMoveFailed: while the days could not be moved the old switch stays on, so that no writer
// takes them for switched off and deletes them.
func TestDaysSupergroupMoveFailed(t *testing.T) {
	s := newDaySeed(t)
	chatSwap(t, &chatDaysRekey, func(context.Context, int64, int64) error { return errors.New("db down") })
	chatDaysMoveChat(s.chatID, uniqueModuleChatID())
	if conv, err := chatconv.GetFresh(context.Background(), s.chatID); err != nil || !conv.DaysEnabled {
		t.Errorf("the switch went off: %+v (%v)", conv, err)
	}
	s.wantPlans()
}

// TestDayRemovalTime: a day delete can touch years, so it has time of its own, and it runs after the deletes
// that share the caller's few seconds. A caller that is already cancelled still removes.
func TestDayRemovalTime(t *testing.T) {
	ctx := context.Background()
	t.Run("a cancelled caller", func(t *testing.T) {
		s := newDaySeed(t)
		spent, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := chatDaysForgetMember(spent, s.chatID, s.alice.Id); err != nil {
			t.Fatal(err)
		}
		s.wantPoints(dayBobPoints...)
		s.wantOwn(dayOwnToB)
		if _, err := chatDaysForgetMessages(spent, s.chatID, dayBobMsg); err != nil {
			t.Fatal(err)
		}
		s.wantPoints()
		s.wantOwn()
		if err := chatDaysDeleteEverything(spent, s.chatID, false); err != nil {
			t.Fatal(err)
		}
		s.wantNothingLeft()
	})
	for name, act := range map[string]func(*daySeed){
		"/forgetme": func(s *daySeed) { s.forgetMeCommand() },
		"a seen leave": func(s *daySeed) {
			chatForgetMemberAt(ctx, s.chatID, s.alice.Id, 0)
		},
		"/aiforget": func(s *daySeed) { aiForgetWipe(s.chatID, 0, dayAliceMsg) },
	} {
		t.Run(name, func(t *testing.T) {
			s := newDaySeed(t)
			var order []string
			realNotes, realFollowups := chatFollowupsDeleteMember, chatFollowupsDeleteMessage
			chatSwap(t, &chatFollowupsDeleteMember, func(ctx context.Context, chatID, userID int64) (int64, error) {
				order = append(order, "others")
				return realNotes(ctx, chatID, userID)
			})
			chatSwap(t, &chatFollowupsDeleteMessage, func(ctx context.Context, chatID, messageID int64) (int64, error) {
				order = append(order, "others")
				return realFollowups(ctx, chatID, messageID)
			})
			realMember, realMessages := chatDaysDeleteMember, chatDaysDeleteMessages
			chatSwap(t, &chatDaysDeleteMember, func(ctx context.Context, chatID, userID int64) (int64, error) {
				order = append(order, "days")
				return realMember(ctx, chatID, userID)
			})
			chatSwap(t, &chatDaysDeleteMessages, func(ctx context.Context, chatID int64, ids ...int64) (int64, error) {
				order = append(order, "days")
				return realMessages(ctx, chatID, ids...)
			})
			act(s)
			if want := []string{"others", "days"}; !slices.Equal(order, want) {
				t.Errorf("order = %v, want %v", order, want)
			}
		})
	}
}

// TestDaySwitchedOffUnread: a switch that cannot be read is stored as off.
func TestDaySwitchedOffUnread(t *testing.T) {
	s := newDaySeed(t)
	chatSwap(t, &chatConvRead, func(context.Context, int64) (chatconv.Settings, error) {
		return chatconv.Settings{}, errors.New("db down")
	})
	if res := applyChatLog(context.Background(), s.chatID, false, 1); res.Outcome != chatApplied {
		t.Fatalf("Off = %+v", res)
	}
	if conv, err := chatconv.GetFresh(context.Background(), s.chatID); err != nil || conv.DaysEnabled {
		t.Errorf("Daily memory is still on: %+v (%v)", conv, err)
	}
	s.wantNothingLeft()
}

// TestDayLeaveWithOnlyTheLog: somebody who left while only the Message log was on is not written about when
// Daily memory is turned on afterwards.
func TestDayLeaveWithOnlyTheLog(t *testing.T) {
	env := newChatDaysEnv(t)
	ctx := context.Background()
	alice, bob := uniqueLinkOwnerID(), uniqueLinkOwnerID()
	for _, err := range []error{
		chatconv.SetDays(ctx, env.chatID, false, "", 1),
		chatconv.SetMemoriesEnabled(ctx, env.chatID, false, 1),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	env.chatter2(12, bob, env.at(2, 12))
	env.say(alice, "Alice", "my secret allergy", env.at(1, 12))
	chatForgetMemberAt(ctx, env.chatID, alice, env.at(1, 13))
	env.chatter2(12, bob, env.at(1, 14))
	for _, err := range []error{
		chatconv.SetMemoriesEnabled(ctx, env.chatID, true, 1),
		chatconv.SetDays(ctx, env.chatID, true, chatconv.ProviderAnthropic, 1),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // one call for each of the two days the log holds
		env.provider.script(chatAnswerText(dayReply("Alice has an allergy")))
	}
	env.run(chatDaysCatchup, "")
	calls := env.provider.calls()
	if len(calls) != 2 {
		t.Fatal("nothing was asked")
	}
	for _, req := range calls {
		if text := fmt.Sprintf("%+v", req); strings.Contains(text, "secret allergy") {
			t.Errorf("a request holds the line of somebody who left: %s", text)
		}
	}
	if got := dayTexts(env.stored()); len(got) != 0 {
		t.Errorf("points = %q", got)
	}
}

func (e *chatDaysEnv) chatter2(n int, userID int64, at int64) {
	e.t.Helper()
	for i := range n {
		e.say(userID, "Bob", "chatter "+strconv.Itoa(i), at)
	}
}

// TestDayLockedEdit: a logged message edited into locked content leaves the days and the log with it.
func TestDayLockedEdit(t *testing.T) {
	defer raidPosts.wait()
	for _, kind := range []string{"url", "previews"} {
		t.Run(kind, func(t *testing.T) {
			defer raidPosts.wait()
			s := newDaySeed(t)
			ctx := context.Background()
			lockGoldenCleanup(t, s.chatID)
			if err := locks.UpdateLock(s.chatID, kind, true); err != nil {
				t.Fatal(err)
			}
			LoadLocks(s.dispatcher)
			if err := chatLogRecord(s.rc, s.chatID, chatLogEntry{
				MessageID: dayAliceMsg, UserID: s.alice.Id, Name: "Alice", Text: "hello", At: time.Now().Unix(),
			}); err != nil {
				t.Fatal(err)
			}
			msg := s.message(s.alice, "https://example.com")
			msg.MessageId, msg.EditDate = dayAliceMsg, msg.Date+60
			msg.Entities = []gotgbot.MessageEntity{{Type: "url", Offset: 0, Length: 19}}
			if err := s.dispatcher.ProcessUpdate(s.bot, &gotgbot.Update{UpdateId: time.Now().UnixNano(), EditedMessage: msg}, nil); err != nil {
				t.Fatal(err)
			}
			chatJobs.wait()
			s.wantPoints(dayBobPoints...)
			ring, err := chatLogSince(ctx, s.rc, s.chatID, dayAliceMsg)
			if err != nil {
				t.Fatal(err)
			}
			if slices.ContainsFunc(ring, func(e chatLogEntry) bool { return e.MessageID == dayAliceMsg }) {
				t.Error("the log still holds the line")
			}
		})
	}
}

// TestThumbsDownLeavesTheDays: a line taken back leaves the memory, with what was already made from it.
func TestThumbsDownLeavesTheDays(t *testing.T) {
	s := newDaySeed(t)
	presenceCleanup(t, s.chatID)
	LoadPresence(s.dispatcher)
	s.row(s.chatID, models.ChatDayDay, s.date(3), map[string][]int64{"from the bot line": nil})
	var point models.ChatDayPoint
	if err := db.DB.Where("chat_id = ? AND text = ?", s.chatID, "from the bot line").First(&point).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.ChatDayLink{
		ChatID: s.chatID, PointID: point.ID, Kind: models.ChatDayLinkMessage, Ref: dayOwnToA,
	}).Error; err != nil {
		t.Fatal(err)
	}
	chatRememberLine(s.rc, s.chatID, &gotgbot.Message{MessageId: dayOwnToA}, chatOwnLine{UserID: s.alice.Id})
	marked := false
	real := chatDaysDeleteMessages
	chatSwap(t, &chatDaysDeleteMessages, func(ctx context.Context, chatID int64, ids ...int64) (int64, error) {
		n, err := s.rc.Exists(ctx, chatAIForgetKey(chatID, dayOwnToA)).Result()
		marked = err == nil && n == 1
		return real(ctx, chatID, ids...)
	})
	thumbsDownBy(t, s.dispatcher, s.bot, s.chatID, dayOwnToA, s.alice)
	s.wantPoints(daySeedPoints...)
	s.wantOwn(dayOwnToB)
	if !marked {
		t.Error("no tombstone before the points were deleted")
	}
}

// TestDayDeletedBotLine: a kept line of the bot that is itself deleted goes, and so does one that replied to a
// deleted message among several.
func TestDayDeletedBotLine(t *testing.T) {
	for name, gone := range map[string]int64{"the line itself": dayOwnToA, "a later reply target": 4999} {
		t.Run(name, func(t *testing.T) {
			s := newDaySeed(t)
			chatKeepOwnWord(context.Background(), s.rc, s.chatID, chatOwnWord{
				MessageID: 9003, ReplyTo: []int64{4998, 4999}, Text: "to two", At: time.Now().Unix(),
			})
			chatForgetModerated(s.chatID, gone)
			want := []int64{dayOwnToB, 9003}
			if gone == 4999 {
				want = []int64{dayOwnToA, dayOwnToB}
			}
			s.wantOwn(want...)
		})
	}
}

// TestDayOffWithoutRedis: a chat that never had Daily memory on turns a switch off although Redis fails;
// one that had it on says the save failed.
func TestDayOffWithoutRedis(t *testing.T) {
	down := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	t.Cleanup(func() { _ = down.Close() })
	for name, apply := range map[string]func(context.Context, int64, bool, int64) chatApplyResult{
		"conversations": applyChatEnabled, "log": applyChatLog, "memory": applyChatMemories,
	} {
		t.Run(name, func(t *testing.T) {
			chatID := uniqueModuleChatID()
			chatConvCleanup(t, chatID)
			withChatRuntime(t)
			chatSwap(t, &chatRedisClient, func() *redis.Client { return down })
			if res := apply(context.Background(), chatID, false, 1); res.Outcome != chatApplied {
				t.Errorf("Off in a chat that never had Daily memory = %+v", res)
			}
			ownDaysOn(t, chatID)
			if res := apply(context.Background(), chatID, false, 1); res.Outcome != chatSaveFailed {
				t.Errorf("Off with Daily memory on = %+v", res)
			}
		})
	}
}

// TestDayMarkerBeforeDeletes: the forget marker is there before anything of a member is deleted.
func TestDayMarkerBeforeDeletes(t *testing.T) {
	for name, act := range map[string]func(*daySeed){
		"/forgetme": func(s *daySeed) { s.forgetMeCommand() },
		"a seen leave": func(s *daySeed) {
			chatForgetMemberAt(context.Background(), s.chatID, s.alice.Id, time.Now().Unix())
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newDaySeed(t)
			marked, ran := false, false
			real := chatFollowupsDeleteMember
			chatSwap(t, &chatFollowupsDeleteMember, func(ctx context.Context, chatID, userID int64) (int64, error) {
				n, err := s.rc.Exists(ctx, chatForgetKey(chatID, userID)).Result()
				marked, ran = err == nil && n == 1, true
				return real(ctx, chatID, userID)
			})
			act(s)
			if !ran || !marked {
				t.Errorf("deleted = %v, marked first = %v", ran, marked)
			}
		})
	}
}

// TestDayNewWriterAndOffResult: On with another writer than the stored one stores the new one, and an Off says
// that Daily memory is off.
func TestDayNewWriterAndOffResult(t *testing.T) {
	ctx := context.Background()
	env := newChatDaysEnv(t)
	t.Cleanup(func() { _ = db.DB.Where("chat_id = ?", env.chatID).Delete(&models.ChatPresence{}).Error })
	chatDaysOffer = func(dayTask) bool { return true }
	if err := chatconv.SetDays(ctx, env.chatID, true, chatconv.ProviderGoogle, 1); err != nil {
		t.Fatal(err)
	}
	res := applyChatDays(ctx, env.chatID, true, 1)
	if res.Outcome != chatApplied || res.Settings == nil || res.Settings.DaysWriter != chatconv.ProviderAnthropic {
		t.Fatalf("On with a new writer = %+v", res)
	}
	res = applyChatLog(ctx, env.chatID, false, 1)
	if res.Outcome != chatApplied || res.Settings == nil || res.Settings.DaysEnabled || res.Settings.DaysWriter != "" {
		t.Errorf("Off = %+v, settings %+v", res, res.Settings)
	}
}
