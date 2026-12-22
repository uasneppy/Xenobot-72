//go:build testtools

package modules

import (
	"errors"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// newAlbumEnv is the once environment with the lockdown module, whose LoadLockdown registers the
// album collector.
func newAlbumEnv(t *testing.T, fwdAction, blacklistAction string) *onceEnv {
	t.Helper()
	env := newOnceEnv(t, fwdAction, blacklistAction)
	raidCleanup(t, env.group)
	LoadLockdown(env.dispatcher)
	return env
}

// photo is one item of the member's album, with a caption when given.
func (e *onceEnv) photo(from gotgbot.User, group, caption string) *gotgbot.Update {
	update := e.message(from, "")
	update.Message.MediaGroupId = group
	update.Message.Caption = caption
	update.Message.Photo = []gotgbot.PhotoSize{{FileId: "f", FileUniqueId: "u"}}
	return update
}

// album sends n captionless items and returns their message IDs.
func (e *onceEnv) album(from gotgbot.User, group string, n int) []int64 {
	var ids []int64
	for range n {
		update := e.photo(from, group, "")
		e.process(update)
		ids = append(ids, update.Message.MessageId)
	}
	return ids
}

// bulkDeletes returns the message IDs of every deleteMessages call in chat.
func bulkDeletes(t *testing.T, calls []moduleBotCall) [][]int64 {
	t.Helper()
	var out [][]int64
	for _, call := range calls {
		ids, ok := call.Params["message_ids"].([]int64)
		if !ok {
			t.Fatalf("message_ids = %T, want []int64", call.Params["message_ids"])
		}
		out = append(out, ids)
	}
	return out
}

func (e *onceEnv) wantAlbumDeletes(t *testing.T, want ...[]int64) {
	t.Helper()
	got := bulkDeletes(t, e.callsTo("deleteMessages", e.group))
	if !slices.EqualFunc(got, want, slices.Equal[[]int64]) {
		t.Fatalf("deleteMessages = %v, want %v", got, want)
	}
}

func TestAlbumRemovedAsOne(t *testing.T) {
	t.Run("a blocked caption removes the album and punishes once", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		member := env.member()
		ids := env.album(member, "a1", 2)
		bad := env.photo(member, "a1", "spam")
		env.process(bad)
		ids = append(ids, bad.Message.MessageId)
		env.wantAlbumDeletes(t, ids)
		env.wantPunishments(t, "restrictChatMember")
		env.wantDeletes(t)
		// The other items were logged and offered to memory when they arrived.
		if got, _ := modRedisClient().Exists(t.Context(), chatModeratedKey(env.group, ids[0])).Result(); got != 1 {
			t.Fatal("an earlier item carries no moderation marker")
		}

		// The items that arrive afterwards go too, and punish nobody.
		late := env.photo(member, "a1", "")
		env.process(late)
		env.wantDeletes(t, late.Message.MessageId)
		env.wantPunishments(t, "restrictChatMember")
		autoRows(t, env.group, member.Id, "mute blacklist rule 0")
		items, _, _, err := func() (int64, int64, int64, error) {
			n, err := modRedisClient().ZCard(t.Context(), raidKey(env.group, raidPartFloodItems)).Result()
			return n, 0, 0, err
		}()
		if err != nil || items != 1 {
			t.Fatalf("flood items = %d (%v), want the album once", items, err)
		}
	})

	t.Run("a late item is marked moderated, another sender's is not", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		member, other := env.member(), env.member()
		env.album(member, "a1", 1)
		modAlbumCondemn(env.group, "a1")
		for _, c := range []struct {
			from gotgbot.User
			want bool
		}{{other, false}, {member, true}} {
			update := env.photo(c.from, "a1", "")
			ctx := ext.NewContext(env.bot, update, nil)
			if err := lockdownModule.albumCollector(env.bot, ctx); !errors.Is(err, ext.ContinueGroups) {
				t.Fatalf("collector = %v, want ContinueGroups", err)
			}
			if got := updateModerated(ctx); got != c.want {
				t.Fatalf("moderated = %v, want %v", got, c.want)
			}
		}
		if got := env.deletedIDs(); len(got) != 1 {
			t.Fatalf("deleted %v, want the same sender's item alone", got)
		}
	})

	t.Run("a refused delete of the first item leaves the record to the next", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "delete")
		member := env.member()
		env.fake.script("deleteMessages", env.group, staffFakeError(400, "Bad Request: no rights"))
		env.fake.script("deleteMessage", env.group, staffFakeError(400, "Bad Request: message can't be deleted"))
		env.process(env.photo(member, "a1", "spam"))
		autoRows(t, env.group, member.Id)
		env.process(env.photo(member, "a1", "spam"))
		env.process(env.photo(member, "a1", "spam"))
		autoRows(t, env.group, member.Id, "delete blacklist rule 0")
	})

	t.Run("a lock removes the album, and another album and chat stay", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		t.Cleanup(func() { db.DB.Where("chat_id = ?", env.group).Delete(&models.LockSettings{}) })
		LoadLocks(env.dispatcher)
		member := env.member()
		first := env.album(member, "a1", 2)
		second := env.album(member, "a2", 1)
		modAlbumAdd(env.group+1, "a1", 5, member.Id)
		if err := locks.UpdateLock(env.group, "photo", true); err != nil {
			t.Fatalf("UpdateLock: %v", err)
		}
		locked := env.photo(member, "a1", "")
		env.process(locked)
		env.wantAlbumDeletes(t, append(first, locked.Message.MessageId))
		if ids, fresh := modAlbumCondemn(env.group, "a2"); !fresh || !slices.Equal(ids, second) {
			t.Fatalf("the other album = %v (first %v), want %v untouched", ids, fresh, second)
		}
		if ids, fresh := modAlbumCondemn(env.group+1, "a1"); !fresh || !slices.Equal(ids, []int64{5}) {
			t.Fatalf("the other chat = %v (first %v)", ids, fresh)
		}
	})

	t.Run("antiflood removes an earlier album whole", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		t.Cleanup(func() { db.DB.Where("chat_id = ?", env.group).Delete(&models.AntifloodSettings{}) })
		if err := antiflood.SetFlood(env.group, 3); err != nil {
			t.Fatalf("SetFlood: %v", err)
		}
		if err := antiflood.SetFloodMsgDel(env.group, true); err != nil {
			t.Fatalf("SetFloodMsgDel: %v", err)
		}
		member := env.member()
		ids := env.album(member, "a1", 3)
		for range 3 {
			env.process(env.message(member, "hello"))
		}
		env.wantAlbumDeletes(t, ids)
	})

	t.Run("a blocked forward removes the album, and each item has one record", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		member := env.member()
		ids := env.album(member, "a1", 2)
		send := func(group string) int64 {
			update := env.photo(member, group, "")
			update.Message.ForwardOrigin = channelOrigin(env.source)
			env.process(update)
			return update.Message.MessageId
		}
		ids = append(ids, send("a1"))
		env.wantAlbumDeletes(t, ids)
		send("a1")
		autoRows(t, env.group, member.Id, "delete fwdblock rule 0")
		send("")
		autoRows(t, env.group, member.Id, "delete fwdblock rule 0", "delete fwdblock rule 0")
	})

	t.Run("a second forward inside the punishment window has its own record", func(t *testing.T) {
		env := newAlbumEnv(t, "mute", "mute")
		member := env.member()
		env.forward(member)
		env.forward(member)
		autoRows(t, env.group, member.Id, "mute fwdblock rule 0", "delete fwdblock rule 0")
	})

	t.Run("the report card's Delete removes the album", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		LoadReports(env.dispatcher)
		member := env.member()
		ids := env.album(member, "a1", 3)
		modAlbumKeep(&gotgbot.Message{Chat: env.groupChat, MessageId: ids[1], MediaGroupId: "a1"})
		if ttl := modRedisClient().TTL(t.Context(), modAlbumOfKey(env.group, ids[1])).Val(); ttl <= modAlbumTTL {
			t.Fatalf("a reported album lives %v, want more than %v", ttl, modAlbumTTL)
		}
		env.process(&gotgbot.Update{UpdateId: env.updateID(), CallbackQuery: &gotgbot.CallbackQuery{
			Id:      "report",
			From:    gotgbot.User{Id: env.owner, FirstName: "Owner"},
			Message: gotgbot.Message{MessageId: 900, Date: 1, Chat: env.groupChat},
			Data: encodeCallbackData("report", map[string]string{
				"a": "delete", "u": strconv.FormatInt(member.Id, 10), "m": strconv.FormatInt(ids[1], 10),
			}),
		}})
		env.wantAlbumDeletes(t, ids)
	})

	t.Run("a late item with a blocked word punishes nobody again after the blacklist", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		member := env.member()
		env.process(env.photo(member, "a1", "spam"))
		late := env.photo(member, "a1", "spam")
		env.process(late)
		env.wantPunishments(t, "restrictChatMember")
		if !slices.Contains(env.deletedIDs(), late.Message.MessageId) {
			t.Fatalf("deleted %v, want the late item %d", env.deletedIDs(), late.Message.MessageId)
		}
	})

	t.Run("a late item with a blocked word is punished once after a lock removed the album", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		t.Cleanup(func() { db.DB.Where("chat_id = ?", env.group).Delete(&models.LockSettings{}) })
		LoadLocks(env.dispatcher)
		member := env.member()
		if err := locks.UpdateLock(env.group, "photo", true); err != nil {
			t.Fatalf("UpdateLock: %v", err)
		}
		env.process(env.photo(member, "a1", ""))
		env.wantPunishments(t)
		env.process(env.photo(member, "a1", "spam"))
		env.process(env.photo(member, "a1", "spam"))
		env.wantPunishments(t, "restrictChatMember")
	})

	t.Run("a late item under a lock or the blacklist is deleted by the collector alone", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		t.Cleanup(func() { db.DB.Where("chat_id = ?", env.group).Delete(&models.LockSettings{}) })
		LoadLocks(env.dispatcher)
		member := env.member()
		if err := locks.UpdateLock(env.group, "photo", true); err != nil {
			t.Fatalf("UpdateLock: %v", err)
		}
		first := env.album(member, "a1", 1)
		late := env.photo(member, "a1", "spam")
		env.process(late)
		env.wantDeletes(t, late.Message.MessageId)
		env.wantAlbumDeletes(t, first)
		env.wantPunishments(t, "restrictChatMember")
	})

	t.Run("without Redis the one item goes as before", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		member := env.member()
		env.album(member, "a1", 2)
		withoutModRedis(t)
		bad := env.photo(member, "a1", "spam")
		env.process(bad)
		env.wantDeletes(t, bad.Message.MessageId)
		env.wantAlbumDeletes(t)
	})

	t.Run("two items condemned at once are first once", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		member := env.member()
		var firsts atomic.Int32
		var wg sync.WaitGroup
		for i := range 8 {
			msg := env.photo(member, "a1", "").Message
			msg.MessageId = int64(100 + i)
			wg.Go(func() {
				if first, err := modDeleteItem(env.bot, nil, msg); err == nil && first {
					firsts.Add(1)
				}
			})
		}
		wg.Wait()
		if got := firsts.Load(); got != 1 {
			t.Fatalf("first %d times, want once", got)
		}
	})
}

func TestAlbumRemovedByAIVerdict(t *testing.T) {
	env := newOnceAI(t, 0.99)
	manualRecordsCleanup(t, env.chat.Id)
	env.dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, lockdownModule.albumCollector), raidFloodGroup)
	from := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Member"}
	item := func(id int64, caption string) {
		env.send(t, from, id, "", false, func(m *gotgbot.Message) {
			m.MediaGroupId, m.Caption = "a1", caption
			m.Photo = []gotgbot.PhotoSize{{FileId: "f", FileUniqueId: "u"}}
		})
	}
	item(1, "")
	item(2, "")
	item(3, "buy cheap crypto now http://scam.example")
	got := bulkDeletes(t, env.client.callsFor("deleteMessages"))
	if len(got) != 1 || !slices.Equal(got[0], []int64{1, 2, 3}) {
		t.Fatalf("deleteMessages = %v, want one call with 1, 2, 3", got)
	}
	item(4, "buy cheap crypto now http://scam.example")
	autoRows(t, env.chat.Id, from.Id, "delete aispam ai 0")
}
