package modules

import (
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// floodSite is one group with antiflood on, driven through checkFlood with the dates its messages
// were sent at.
type floodSite struct {
	t      *testing.T
	client *moduleBotClient
	bot    *gotgbot.Bot
	chat   gotgbot.Chat
	msgID  int64
}

var (
	floodSiteMember = gotgbot.User{Id: 142, FirstName: "Member"}
	floodSiteOther  = gotgbot.User{Id: 143, FirstName: "Other"}
	floodSiteAdmin  = gotgbot.User{Id: 144, FirstName: "Admin"}
)

func newFloodSite(t *testing.T, limit int) *floodSite {
	t.Helper()
	resetAntifloodState(t)
	t.Cleanup(func() { resetAntifloodState(t) })
	s := &floodSite{t: t, client: newModuleBotClient(), msgID: 1000}
	s.bot = newModuleTestBot(s.client)
	s.chat = gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Busy Chat"}
	seedCallbackAdmins(t, s.chat.Id,
		gotgbot.MergedChatMember{
			Status: "administrator", User: gotgbot.User{Id: 999, IsBot: true, FirstName: "Xenobot-72"},
			CanRestrictMembers: true, CanDeleteMessages: true,
		},
		gotgbot.MergedChatMember{Status: "administrator", User: floodSiteAdmin},
	)
	t.Cleanup(func() { db.DB.Where("chat_id = ?", s.chat.Id).Delete(&models.AntifloodSettings{}) })
	if limit == 0 {
		return s // never configured
	}
	if err := antiflood.SetFlood(s.chat.Id, limit); err != nil {
		t.Fatalf("SetFlood() error = %v", err)
	}
	if err := antiflood.SetFloodMode(s.chat.Id, "mute"); err != nil {
		t.Fatalf("SetFloodMode() error = %v", err)
	}
	return s
}

// send delivers one message sent at the given second and returns its ID.
func (s *floodSite) send(from gotgbot.User, at int64, album string) int64 {
	s.t.Helper()
	s.msgID++
	ctx := newModuleMessageContext(s.bot, s.chat, from, "hello")
	ctx.EffectiveMessage.MessageId = s.msgID
	ctx.EffectiveMessage.Date = 1_700_000_000 + at
	ctx.EffectiveMessage.MediaGroupId = album
	if err := antifloodModule.checkFlood(s.bot, ctx); err != ext.ContinueGroups {
		s.t.Fatalf("checkFlood(message %d) error = %v, want ContinueGroups", s.msgID, err)
	}
	return s.msgID
}

func (s *floodSite) mutes() int { return len(s.client.callsFor("restrictChatMember")) }

// TestAntifloodBusyChat holds the second way antiflood counts: more than twice the limit of one
// person's messages within 20 seconds is a flood, whoever else writes in between.
func TestAntifloodBusyChat(t *testing.T) {
	t.Run("a sticker storm between other people's messages", func(t *testing.T) {
		s := newFloodSite(t, 3)
		if err := antiflood.SetFloodMsgDel(s.chat.Id, true); err != nil {
			t.Fatalf("SetFloodMsgDel() error = %v", err)
		}
		var burst []int64
		for i := int64(0); i < 7; i++ {
			if got := s.mutes(); got != 0 {
				t.Fatalf("muted after %d messages, want none up to 6 (twice the limit)", i)
			}
			burst = append(burst, s.send(floodSiteMember, i*3, ""))
			s.send(gotgbot.User{Id: 200 + i, FirstName: "Passer-by"}, i*3+1, "")
			s.send(floodSiteAdmin, i*3+2, "")
		}
		if got := s.mutes(); got != 1 {
			t.Fatalf("restrictChatMember calls = %d after 7 messages in 18 s, want 1", got)
		}
		deleted := map[int64]bool{}
		for _, call := range s.client.callsFor("deleteMessage") {
			deleted[call.Params["message_id"].(int64)] = true
		}
		if len(deleted) != len(burst) {
			t.Errorf("%d messages deleted, want the %d that made the burst", len(deleted), len(burst))
		}
		for _, id := range burst {
			if !deleted[id] {
				t.Errorf("message %d of the burst was not deleted", id)
			}
		}
	})

	t.Run("the same number of messages at a calmer pace", func(t *testing.T) {
		s := newFloodSite(t, 3)
		for i := int64(0); i < 20; i++ {
			s.send(floodSiteMember, i*4, "")
			s.send(floodSiteOther, i*4+1, "")
		}
		if got := s.mutes(); got != 0 {
			t.Errorf("restrictChatMember calls = %d for a message every 4 s, want none", got)
		}
	})

	t.Run("albums count once", func(t *testing.T) {
		s := newFloodSite(t, 3)
		for i := int64(0); i < 5; i++ {
			for range 4 {
				s.send(floodSiteMember, i*2, "busy-album-"+string(rune('a'+i)))
			}
			s.send(floodSiteOther, i*2+1, "")
		}
		if got := s.mutes(); got != 0 {
			t.Errorf("restrictChatMember calls = %d for five albums, want none", got)
		}
	})

	t.Run("an admin is never counted", func(t *testing.T) {
		s := newFloodSite(t, 3)
		for i := int64(0); i < 20; i++ {
			s.send(floodSiteAdmin, i, "")
			s.send(floodSiteOther, i*5, "")
		}
		if got := s.mutes(); got != 0 {
			t.Errorf("restrictChatMember calls = %d, want none for an administrator", got)
		}
	})
}

// TestAntifloodSlowStory holds that messages in a row are a flood only when they all lie within a
// minute: it used to be enough that each came within a minute of the one before.
func TestAntifloodSlowStory(t *testing.T) {
	t.Run("a message every 55 seconds", func(t *testing.T) {
		s := newFloodSite(t, 5)
		for i := int64(0); i < 12; i++ {
			s.send(floodSiteMember, i*55, "")
		}
		if got := s.mutes(); got != 0 {
			t.Errorf("restrictChatMember calls = %d for a slow story, want none", got)
		}
	})

	t.Run("exactly a minute", func(t *testing.T) {
		s := newFloodSite(t, 5)
		for i := int64(0); i < 6; i++ {
			s.send(floodSiteMember, i*12, "")
		}
		if got := s.mutes(); got != 1 {
			t.Errorf("restrictChatMember calls = %d for six messages in 60 s, want 1", got)
		}
	})

	t.Run("a flood after a slow start", func(t *testing.T) {
		s := newFloodSite(t, 3)
		for _, at := range []int64{0, 50, 100, 101, 102} {
			s.send(floodSiteMember, at, "")
		}
		if got := s.mutes(); got != 1 {
			t.Errorf("restrictChatMember calls = %d for four messages within 52 s, want 1", got)
		}
	})
}

// TestAntifloodOneBurstOnePunishment holds that a trip of either count clears both: the messages
// that were punished as a run do not go on to be punished again as a storm.
func TestAntifloodOneBurstOnePunishment(t *testing.T) {
	t.Run("in a row first", func(t *testing.T) {
		s := newFloodSite(t, 3)
		for i := int64(0); i < 7; i++ {
			s.send(floodSiteMember, i, "")
		}
		if got := s.mutes(); got != 1 {
			t.Errorf("restrictChatMember calls = %d for seven quick messages, want 1", got)
		}
	})

	t.Run("a storm first", func(t *testing.T) {
		s := newFloodSite(t, 3)
		at := int64(0)
		for range 2 { // three in a row, a break, three in a row
			for range 3 {
				s.send(floodSiteMember, at, "")
				at++
			}
			s.send(floodSiteOther, at, "")
		}
		s.send(floodSiteMember, at, "") // the seventh within 20 s: a storm, and the first of a new run
		if got := s.mutes(); got != 1 {
			t.Fatalf("restrictChatMember calls = %d after the storm, want 1", got)
		}
		for range 3 {
			s.send(floodSiteMember, at, "")
		}
		if got := s.mutes(); got != 1 {
			t.Errorf("restrictChatMember calls = %d, want still 1: the punished message started no new run", got)
		}
	})
}

// TestAntifloodFirstTurnOnMutesForAnHour turns antiflood on with /setflood in a group that never chose
// an action, and floods it: the mute ends by itself. The same command in a group that chose the endless
// mute first keeps that choice.
func TestAntifloodFirstTurnOnMutesForAnHour(t *testing.T) {
	flood := func(t *testing.T, commands ...string) moduleBotCall {
		t.Helper()
		s := newFloodSite(t, 0)
		run := map[string]func(*gotgbot.Bot, *ext.Context) error{
			"/setflood 3": antifloodModule.setFlood, "/setfloodmode mute": antifloodModule.setFloodMode,
		}
		for _, command := range commands {
			ctx := newModuleMessageContext(s.bot, s.chat, gotgbot.User{Id: 777000, FirstName: "Telegram"}, command)
			if err := run[command](s.bot, ctx); err != ext.EndGroups {
				t.Fatalf("%s error = %v", command, err)
			}
		}
		for i := int64(0); i < 4; i++ {
			s.send(floodSiteMember, i, "")
		}
		calls := s.client.callsFor("restrictChatMember")
		if len(calls) != 1 {
			t.Fatalf("restrictChatMember calls = %d, want 1", len(calls))
		}
		return calls[0]
	}

	before := time.Now().Unix()
	call := flood(t, "/setflood 3")
	until, _ := call.Params["until_date"].(int64)
	if until < before+3600 || until > time.Now().Unix()+3600 {
		t.Errorf("until_date = %v, want an hour from now", call.Params["until_date"])
	}
	if call := flood(t, "/setfloodmode mute", "/setflood 3"); call.Params["until_date"] != nil {
		t.Errorf("until_date = %v after /setfloodmode mute, want none", call.Params["until_date"])
	}
}
