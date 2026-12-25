//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/advthresholds"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	dbcache "github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/raiddetection"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	tgcache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// newPictureEnv is the raid AI image env with a 0.95 verdict and the AI spam rows removed after
// the test.
func newPictureEnv(t *testing.T) *raidAIImageEnv {
	t.Helper()
	env := newRaidAIImageEnv(t)
	env.answerProbability(0.95)
	withFastAISpamNoticePacer(t)
	chatID := env.chat.Id
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.AISpamSettings{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatModRecord{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatEventMessage{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.LogChannel{})
		dbcache.DeleteCache(dbcache.CacheKey("ai_spam_settings", chatID))
		dbcache.DeleteCache(dbcache.CacheKey("event_messages", chatID))
		dbcache.ResetLocalForTest()
	})
	return env
}

// pictureSwitches turns the filter and the picture switch on or off for the env's chat.
func pictureSwitches(t *testing.T, chatID int64, filter, pictures bool) {
	t.Helper()
	if err := aispam.SetAISpamEnabled(chatID, filter); err != nil {
		t.Fatalf("SetAISpamEnabled: %v", err)
	}
	if err := aispam.SetDeleteImages(context.Background(), chatID, pictures); err != nil {
		t.Fatalf("SetDeleteImages: %v", err)
	}
}

func raidAIOff(t *testing.T, chatID int64) {
	t.Helper()
	if err := raiddetection.SetAIEnabled(chatID, false); err != nil {
		t.Fatalf("SetAIEnabled: %v", err)
	}
}

// deletedIDs are the message IDs the bot deleted in the env's chat, singly or as an album.
func (e *raidAIImageEnv) deletedIDs() []string {
	var ids []string
	for _, c := range e.calls("deleteMessage") {
		ids = append(ids, fmt.Sprint(c.Params["message_id"]))
	}
	for _, c := range e.calls("deleteMessages") {
		raw, _ := json.Marshal(c.Params["message_ids"])
		var list []json.Number
		_ = json.Unmarshal(raw, &list)
		for _, id := range list {
			ids = append(ids, id.String())
		}
	}
	return ids
}

func (e *raidAIImageEnv) wantVerdictItems(want int64) {
	e.t.Helper()
	n, err := e.redis.ZMembers(raidKey(e.chat.Id, raidPartAIVerdicts))
	if err != nil && want != 0 {
		e.t.Fatalf("verdict items: %v", err)
	}
	if int64(len(n)) != want {
		e.t.Errorf("lockdown verdict items = %d, want %d", len(n), want)
	}
}

func TestAISpamPicturesQueueing(t *testing.T) {
	cases := []struct {
		name                       string
		filter, pictures, raid     bool
		requests, deleted, counted int
	}{
		{"only the picture switch", true, true, false, 1, 1, 0},
		{"only the raid trigger", false, false, true, 1, 0, 1},
		{"both, one request serves both", true, true, true, 1, 1, 1},
		{"neither", false, false, false, 0, 0, 0},
		{"picture switch without the filter", false, true, false, 0, 0, 0},
		{"filter without the picture switch", true, false, false, 0, 0, 0},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newPictureEnv(t)
			pictureSwitches(t, env.chat.Id, c.filter, c.pictures)
			if !c.raid {
				raidAIOff(t, env.chat.Id)
			}
			member := env.newMembers(1, 2*time.Hour)[0]
			env.sendMedia(member, gotgbot.Message{Photo: photoNamed("q" + strconv.Itoa(i))})
			env.settleAI()

			if got := env.claudeRequests(); got != c.requests {
				t.Errorf("provider requests = %d, want %d", got, c.requests)
			}
			if got := len(env.deletedIDs()); got != c.deleted {
				t.Errorf("deleted = %d, want %d", got, c.deleted)
			}
			env.wantVerdictItems(int64(c.counted))
		})
	}
}

func TestAISpamPicturesBar(t *testing.T) {
	cases := []struct {
		name        string
		probability float64
		groupPct    int
		deleted     int
	}{
		{"0.89 is kept", 0.89, 0, 0},
		{"0.90 is deleted", 0.90, 0, 1},
		{"a lower group bar still needs 0.90", 0.89, 50, 0},
		{"a group bar of 0.95 raises it", 0.94, 95, 0},
		{"at the group bar", 0.95, 95, 1},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newPictureEnv(t)
			pictureSwitches(t, env.chat.Id, true, true)
			raidAIOff(t, env.chat.Id)
			env.answerProbability(c.probability)
			if c.groupPct > 0 {
				if err := advthresholds.SetField(context.Background(), env.chat.Id, advthresholds.FieldRaidAIImageBar, c.groupPct, 1); err != nil {
					t.Fatalf("SetField: %v", err)
				}
			}
			member := env.newMembers(1, 2*time.Hour)[0]
			env.sendMedia(member, gotgbot.Message{Photo: photoNamed(fmt.Sprintf("bar%d", i))})
			env.settleAI()
			if got := len(env.deletedIDs()); got != c.deleted {
				t.Errorf("deleted = %d, want %d", got, c.deleted)
			}
		})
	}

	t.Run("a cached verdict deletes too", func(t *testing.T) {
		env := newPictureEnv(t)
		pictureSwitches(t, env.chat.Id, true, true)
		members := env.newMembers(2, 2*time.Hour)
		for _, m := range members {
			env.sendMedia(m, gotgbot.Message{Photo: photoNamed("bar-cached")})
			env.settleAI()
		}
		if got := env.claudeRequests(); got != 1 {
			t.Errorf("provider requests = %d, want 1", got)
		}
		if got := len(env.deletedIDs()); got != 2 {
			t.Errorf("deleted = %d, want 2", got)
		}
	})
}

func TestAISpamPicturesNeverSent(t *testing.T) {
	env := newPictureEnv(t)
	pictureSwitches(t, env.chat.Id, true, true)
	raidAIOff(t, env.chat.Id)

	admin := env.admin
	seedRecentJoin(env.lockdownEnv, admin.Id, time.Hour)
	approved := env.newMembers(1, time.Hour)[0]
	if err := approvals.AddApprovedUser(env.chat.Id, approved.Id, 1, "test"); err != nil {
		t.Fatalf("AddApprovedUser: %v", err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ApprovedUsers{}) })
	established := env.newJoiner("Established")
	lastWeek := env.newJoiner("LastWeek")
	seedJoinedIn(t, env.chat.Id, lastWeek.Id, 7*24*time.Hour)

	for i, u := range []gotgbot.User{admin, approved, established, lastWeek} {
		env.sendMedia(u, gotgbot.Message{Photo: photoNamed(fmt.Sprintf("never%d", i))})
	}

	// A group that counts a week of newcomers for its raid check still sends nothing for this switch
	// after 24 hours.
	if err := advthresholds.SetField(context.Background(), env.chat.Id, advthresholds.FieldRaidRecentHours, 168, 1); err != nil {
		t.Fatalf("SetField: %v", err)
	}
	old := env.newMembers(1, 48*time.Hour)[0]
	env.sendMedia(old, gotgbot.Message{Photo: photoNamed("never-old")})
	env.settleAI()

	if got := env.claudeRequests(); got != 0 {
		t.Errorf("provider requests = %d, want 0", got)
	}
	if got := env.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted = %v, want none", got)
	}

	t.Run("an unreadable setting sends nothing", func(t *testing.T) {
		mreqSwap(t, &aispamSettingsRead, func(context.Context, int64) (aispam.Settings, error) {
			return aispam.Settings{Enabled: true, DeleteImages: true}, errors.New("boom")
		})
		env.sendMedia(env.newMembers(1, time.Hour)[0], gotgbot.Message{Photo: photoNamed("never-unreadable")})
		env.settleAI()
		if got := env.claudeRequests(); got != 0 {
			t.Errorf("provider requests = %d, want 0", got)
		}
	})

	t.Run("switched off while queued", func(t *testing.T) {
		env := newPictureEnv(t)
		raidAIOff(t, env.chat.Id)
		pictureSwitches(t, env.chat.Id, true, false)
		raidAIProcessImage(context.Background(), raidAIJob{
			bot: env.bot, chat: env.chat, userID: 9, messageID: 5, itemKey: "m:5", noRaid: true, deletePicture: true,
			media: &raidAIMedia{FileID: "gone", FileUniqueID: "ugone", Kind: "photo"},
		})
		if got := env.claudeRequests(); got != 0 {
			t.Errorf("provider requests = %d, want 0", got)
		}
	})
}

// A shutdown while the member is looked up again spares the picture.
func TestAISpamPicturesStillDueAfterShutdown(t *testing.T) {
	env := newPictureEnv(t)
	pictureSwitches(t, env.chat.Id, true, true)
	member := env.newMembers(1, time.Hour)[0]
	job := raidAIJob{bot: env.bot, chat: env.chat, userID: member.Id}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !raidAIPictureStillDue(ctx, job) {
		t.Fatal("a new member's picture is not due, want due")
	}
	lookup := memberDeletionApprovedLookup
	mreqSwap(t, &memberDeletionApprovedLookup, func(lookupCtx context.Context, chatID, userID int64) (bool, error) {
		cancel()
		return lookup(lookupCtx, chatID, userID)
	})
	if raidAIPictureStillDue(ctx, job) {
		t.Error("the picture is still due after the shutdown, want spared")
	}
}

// An advertisement behind a clean first picture takes the whole album with it, also when a picture
// before it reached only the lockdown's lower bar.
func TestAISpamPicturesLaterAlbumItem(t *testing.T) {
	env := newPictureEnv(t)
	pictureSwitches(t, env.chat.Id, true, true)
	member := env.newMembers(1, time.Hour)[0]

	var ids []string
	for i, probability := range []float64{0.1, 0.87, 0.95} {
		env.answerProbability(probability)
		id := env.deliverPicture(member, gotgbot.Message{Photo: photoNamed(fmt.Sprintf("later%d", i)), MediaGroupId: "later"}, false)
		ids = append(ids, strconv.FormatInt(id, 10))
		if i < 2 && len(env.deletedIDs()) != 0 {
			t.Fatalf("deleted = %v after picture %d", env.deletedIDs(), i+1)
		}
	}
	if got := env.deletedIDs(); !slices.Equal(got, ids) {
		t.Errorf("deleted = %v, want the whole album %v", got, ids)
	}
	autoRows(t, env.chat.Id, member.Id, "delete aispam ai 0")
	env.wantVerdictItems(1)
}

func TestAISpamPicturesTrail(t *testing.T) {
	env := newPictureEnv(t)
	pictureSwitches(t, env.chat.Id, true, true)
	raidAIOff(t, env.chat.Id)
	channel := uniqueModuleChatID()
	if err := logchannels.Set(env.chat.Id, env.chat.Title, channel); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	if err := eventmsg.SetSilent(context.Background(), env.chat.Id, eventmsg.EventAISpam, eventmsg.DestGroup, false, 1); err != nil {
		t.Fatalf("SetSilent: %v", err)
	}
	member := env.newMembers(1, time.Hour)[0]

	// An album of three spam pictures, all judged at once: one record, one post and one notice.
	var ids []int64
	for i := range 3 {
		env.sendMedia(member, gotgbot.Message{Photo: photoNamed(fmt.Sprintf("trail%d", i)), MediaGroupId: "trail"})
		ids = append(ids, env.updateID()-1)
	}
	env.settleAI()

	if got := env.deletedIDs(); len(got) < 3 {
		t.Fatalf("deleted = %v, want the whole album %v", got, ids)
	}
	autoRows(t, env.chat.Id, member.Id, "delete aispam ai 0")
	var posts, notices int
	for _, c := range env.fake.callsFor("sendMessage") {
		switch fmt.Sprint(c.Params["chat_id"]) {
		case strconv.FormatInt(channel, 10):
			posts++
		case strconv.FormatInt(env.chat.Id, 10):
			notices++
		}
	}
	if posts != 1 || notices != 1 {
		t.Errorf("log posts = %d, notices = %d, want 1 and 1", posts, notices)
	}
	client := raidRedis()
	if !chatIsModerated(context.Background(), client, env.chat.Id, ids[0]) {
		t.Errorf("message %d is not marked moderated", ids[0])
	}

	t.Run("an album item that arrives later is deleted and punishes nobody again", func(t *testing.T) {
		before := len(env.deletedIDs())
		env.sendMedia(member, gotgbot.Message{Photo: photoNamed("trail-late"), MediaGroupId: "trail"})
		env.settleAI()
		if got := len(env.deletedIDs()); got != before+1 {
			t.Errorf("deleted grew by %d, want 1", got-before)
		}
		autoRows(t, env.chat.Id, member.Id, "delete aispam ai 0")
	})
}

// deliverPicture runs msg from user through the dispatcher with the date it carries, now when it
// carries none, as an edit when edited, waits for the checks and returns the message ID.
func (e *raidAIImageEnv) deliverPicture(user gotgbot.User, msg gotgbot.Message, edited bool) int64 {
	e.t.Helper()
	id := e.updateID()
	if msg.MessageId == 0 {
		msg.MessageId = id
	}
	if msg.Date == 0 {
		msg.Date = time.Now().Unix()
	}
	msg.Chat, msg.From = e.chat, &user
	update := &gotgbot.Update{UpdateId: id, Message: &msg}
	if edited {
		msg.EditDate = time.Now().Unix()
		update = &gotgbot.Update{UpdateId: id, EditedMessage: &msg}
	}
	if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
		e.t.Fatalf("ProcessUpdate: %v", err)
	}
	e.settleAI()
	return msg.MessageId
}

// With the picture switch on an edit that carries a picture is judged like a new one, for the same
// members. It never counts toward a lockdown.
func TestAISpamPicturesEdited(t *testing.T) {
	setup := func(t *testing.T) (*raidAIImageEnv, gotgbot.User) {
		env := newPictureEnv(t)
		pictureSwitches(t, env.chat.Id, true, true)
		env.answerProbability(0.1)
		return env, env.newMembers(1, time.Hour)[0]
	}
	// wantEdit sends the edit with a spam verdict and checks what it cost.
	wantEdit := func(t *testing.T, env *raidAIImageEnv, user gotgbot.User, msg gotgbot.Message, requests int, deleted ...int64) {
		t.Helper()
		env.answerProbability(0.95)
		env.deliverPicture(user, msg, true)
		if got := env.claudeRequests(); got != requests {
			t.Errorf("provider requests = %d, want %d", got, requests)
		}
		var want []string
		for _, id := range deleted {
			want = append(want, strconv.FormatInt(id, 10))
		}
		if got := env.deletedIDs(); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("deleted = %v, want %v", got, want)
		}
		env.wantVerdictItems(0)
	}

	t.Run("a clean photo edited into spam", func(t *testing.T) {
		env, member := setup(t)
		msg := gotgbot.Message{Photo: photoNamed("edit-clean")}
		msg.MessageId = env.deliverPicture(member, msg, false)
		msg.Photo = photoNamed("edit-spam")
		wantEdit(t, env, member, msg, 2, msg.MessageId)
		autoRows(t, env.chat.Id, member.Id, "delete aispam ai 0")
	})

	t.Run("a text edited into a spam picture", func(t *testing.T) {
		env, member := setup(t)
		msg := gotgbot.Message{Text: "hello"}
		msg.MessageId = env.deliverPicture(member, msg, false)
		msg.Text, msg.Photo = "", photoNamed("edit-from-text")
		wantEdit(t, env, member, msg, 1, msg.MessageId)
	})

	t.Run("an unchanged picture is not sent again", func(t *testing.T) {
		env, member := setup(t)
		msg := gotgbot.Message{Photo: photoNamed("edit-same")}
		msg.MessageId = env.deliverPicture(member, msg, false)
		// The verdict cache lives an hour, shorter than a member stays new.
		env.redis.Del(raidAIVerdictCachePrefix + "uedit-same")
		msg.Caption = "see www.example.com"
		wantEdit(t, env, member, msg, 1)
	})

	t.Run("an edited album item is judged again", func(t *testing.T) {
		env, member := setup(t)
		first := env.deliverPicture(member, gotgbot.Message{Photo: photoNamed("edit-a1"), MediaGroupId: "edited"}, false)
		msg := gotgbot.Message{Photo: photoNamed("edit-a2"), MediaGroupId: "edited"}
		msg.MessageId = env.deliverPicture(member, msg, false)
		msg.Photo = photoNamed("edit-a2-spam")
		wantEdit(t, env, member, msg, 3, first, msg.MessageId)
	})

	t.Run("an old message is ignored", func(t *testing.T) {
		env, member := setup(t)
		msg := gotgbot.Message{MessageId: 5, Date: time.Now().Add(-48 * time.Hour).Unix(), Photo: photoNamed("edit-old")}
		wantEdit(t, env, member, msg, 0)
	})

	t.Run("an admin, an approved or an established member is not sent", func(t *testing.T) {
		env, approved := setup(t)
		if err := approvals.AddApprovedUser(env.chat.Id, approved.Id, 1, "test"); err != nil {
			t.Fatalf("AddApprovedUser: %v", err)
		}
		t.Cleanup(func() { db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ApprovedUsers{}) })
		seedRecentJoin(env.lockdownEnv, env.admin.Id, time.Hour)
		lastWeek := env.newJoiner("LastWeek")
		seedJoinedIn(t, env.chat.Id, lastWeek.Id, 7*24*time.Hour)
		for i, user := range []gotgbot.User{env.admin, approved, lastWeek, env.newJoiner("Established")} {
			wantEdit(t, env, user, gotgbot.Message{MessageId: int64(10 + i), Photo: photoNamed(fmt.Sprintf("edit-no%d", i))}, 0)
		}
	})

	t.Run("an edited text stays out of the raid text check", func(t *testing.T) {
		env := newPictureEnv(t)
		member := env.newMembers(1, time.Hour)[0]
		key := raidKey(env.chat.Id, raidPartAIRepeat+":"+strconv.FormatInt(member.Id, 10))
		env.deliverPicture(member, gotgbot.Message{Text: "read this long text please"}, true)
		if env.redis.Exists(key) {
			t.Error("the edited text was recorded for the raid check")
		}
		env.deliverPicture(member, gotgbot.Message{Text: "read this long text please"}, false)
		if !env.redis.Exists(key) {
			t.Error("the new text was not recorded, so this test proves nothing")
		}
	})
}

// A deleted picture leaves the Message log, like a text the filter deletes.
func TestAISpamPicturesForgetsTheLog(t *testing.T) {
	withChatProviders(t, true, true, false)
	env := newPictureEnv(t)
	pictureSwitches(t, env.chat.Id, true, true)
	client := raidRedis()
	mreqSwap(t, &chatRedisClient, func() *redis.Client { return client })
	if err := chatconv.SetLogEnabled(context.Background(), env.chat.Id, true, 1); err != nil {
		t.Fatalf("SetLogEnabled: %v", err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ChatConversation{}) })
	member := env.newMembers(1, time.Hour)[0]
	env.sendMedia(member, gotgbot.Message{Photo: photoNamed("forget"), Caption: "x"})
	id := env.updateID() - 1
	env.settleAI()
	if forgotten, err := chatSummaryAIForgotten(context.Background(), client, env.chat.Id, id); err != nil || !forgotten {
		t.Errorf("tombstone of %d = %v, %v", id, forgotten, err)
	}
	env.answerProbability(0.1)
	msg := gotgbot.Message{Photo: photoNamed("forget-clean")}
	msg.MessageId = env.deliverPicture(member, msg, false)
	env.answerProbability(0.95)
	msg.Photo = photoNamed("forget-edited")
	env.deliverPicture(member, msg, true)
	if forgotten, err := chatSummaryAIForgotten(context.Background(), client, env.chat.Id, msg.MessageId); err != nil || !forgotten {
		t.Errorf("tombstone of the edited %d = %v, %v", msg.MessageId, forgotten, err)
	}
}

// The room memory waits for the picture verdict, so the caption of a deleted picture never reaches it.
func TestAISpamPicturesHoldTheCaption(t *testing.T) {
	for _, c := range []struct {
		name        string
		probability float64
		offered     bool
	}{{"deleted", 0.95, false}, {"kept", 0.2, true}} {
		t.Run(c.name, func(t *testing.T) {
			env := newPictureEnv(t)
			pictureSwitches(t, env.chat.Id, true, true)
			env.answerProbability(c.probability)
			member := env.newMembers(1, time.Hour)[0]
			offered := make(chan struct{}, 1)
			env.dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, func(_ *gotgbot.Bot, ctx *ext.Context) error {
				deferModerated(ctx, func() { offered <- struct{}{} })
				return ext.ContinueGroups
			}), raidAIGroup+1)
			env.sendMedia(member, gotgbot.Message{Photo: photoNamed("hold-" + c.name), Caption: "a long enough caption"})
			env.settleAI()
			if got := len(offered) == 1; got != c.offered {
				t.Errorf("caption offered = %v, want %v", got, c.offered)
			}
		})
	}
}

func TestAISpamPicturesJoinList(t *testing.T) {
	for _, on := range []bool{false, true} {
		t.Run(fmt.Sprintf("pictures %v", on), func(t *testing.T) {
			env := newPictureEnv(t)
			pictureSwitches(t, env.chat.Id, true, on)
			seedRaidSettings(t, models.ChatRaidDetection{ChatID: env.chat.Id, AIThreshold: 5, JoinThreshold: 3, FloodThreshold: 30})
			for _, set := range []func(int64, bool) error{raiddetection.SetJoinEnabled, raiddetection.SetFloodEnabled, raiddetection.SetAIEnabled} {
				if err := set(env.chat.Id, false); err != nil {
					t.Fatalf("disable a trigger: %v", err)
				}
			}
			env.selfJoins(5)
			env.settleAI()

			got := 0
			if members, err := env.redis.ZMembers(raidKey(env.chat.Id, raidPartJoined)); err == nil {
				got = len(members)
			}
			if want := map[bool]int{false: 0, true: 5}[on]; got != want {
				t.Errorf("join list = %d, want %d", got, want)
			}
			if row := env.activeLockdown(); row != nil {
				t.Errorf("a lockdown started: %+v", row)
			}
		})
	}
}

// What changes while the provider is thinking: the deletion reads it again right before it deletes.
func TestAISpamPicturesRecheckedBeforeDeleting(t *testing.T) {
	cases := []struct {
		name   string
		during func(t *testing.T, env *raidAIImageEnv, member gotgbot.User)
	}{
		{"the switch is turned off", func(t *testing.T, env *raidAIImageEnv, _ gotgbot.User) {
			if err := aispam.SetDeleteImages(context.Background(), env.chat.Id, false); err != nil {
				t.Error(err)
			}
		}},
		{"the filter is turned off", func(t *testing.T, env *raidAIImageEnv, _ gotgbot.User) {
			if err := aispam.SetAISpamEnabled(env.chat.Id, false); err != nil {
				t.Error(err)
			}
		}},
		{"the member is approved", func(t *testing.T, env *raidAIImageEnv, member gotgbot.User) {
			if err := approvals.AddApprovedUser(env.chat.Id, member.Id, 1, "test"); err != nil {
				t.Error(err)
			}
		}},
		{"the member is promoted", func(_ *testing.T, env *raidAIImageEnv, member gotgbot.User) {
			env.fake.setMember(env.chat.Id, member.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusAdministrator})
			env.fake.listAdministrator(env.chat.Id, member.Id)
			tgcache.InvalidateAdminCache(env.chat.Id)
		}},
		{"the lookup fails", func(t *testing.T, _ *raidAIImageEnv, _ gotgbot.User) {
			mreqSwap(t, &memberDeletionApprovedLookup, func(context.Context, int64, int64) (bool, error) {
				return false, errors.New("boom")
			})
		}},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newPictureEnv(t)
			pictureSwitches(t, env.chat.Id, true, true)
			raidAIOff(t, env.chat.Id)
			t.Cleanup(func() {
				db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ApprovedUsers{})
				tgcache.InvalidateAdminCache(env.chat.Id)
			})
			if err := eventmsg.SetSilent(context.Background(), env.chat.Id, eventmsg.EventAISpam, eventmsg.DestGroup, false, 1); err != nil {
				t.Fatal(err)
			}
			member := env.newMembers(1, time.Hour)[0]
			offered := make(chan struct{}, 1)
			env.dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, func(_ *gotgbot.Bot, ctx *ext.Context) error {
				deferModerated(ctx, func() { offered <- struct{}{} })
				return ext.ContinueGroups
			}), raidAIGroup+1)
			env.answerWith(func(w http.ResponseWriter, _ *http.Request) {
				c.during(t, env, member)
				_, _ = w.Write([]byte(raidAIClaudeAnswer(0.95)))
			})

			env.sendMedia(member, gotgbot.Message{Photo: photoNamed(fmt.Sprintf("recheck%d", i)), Caption: "a long enough caption"})
			env.settleAI()

			if got := env.claudeRequests(); got != 1 {
				t.Fatalf("provider requests = %d, want 1", got)
			}
			if got := env.deletedIDs(); len(got) != 0 {
				t.Errorf("deleted = %v, want none", got)
			}
			autoRows(t, env.chat.Id, member.Id)
			if got := len(env.calls("sendMessage")); got != 0 {
				t.Errorf("notices = %d, want none", got)
			}
			if len(offered) != 1 {
				t.Error("the caption hold was not released")
			}
		})
	}
}

// The picture switch covers 24 hours whatever the group's own raid window, and the join list keeps
// joins that long while the switch is on.
func TestAISpamPicturesShortRaidWindow(t *testing.T) {
	env := newPictureEnv(t)
	pictureSwitches(t, env.chat.Id, true, true)
	if err := advthresholds.SetField(context.Background(), env.chat.Id, advthresholds.FieldRaidRecentHours, 1, 1); err != nil {
		t.Fatalf("SetField: %v", err)
	}
	member := env.newMembers(1, 5*time.Hour)[0]
	env.selfJoins(1) // a later join trims the list
	env.sendMedia(member, gotgbot.Message{Photo: photoNamed("short-window")})
	env.settleAI()

	if got := len(env.deletedIDs()); got != 1 {
		t.Errorf("deleted = %d, want 1", got)
	}
	env.wantVerdictItems(0) // the raid check keeps the group's own window
}

// /aispam and the Switches page say that pictures leave the server only while the switch sends them.
func TestAISpamPicturesDisclosed(t *testing.T) {
	withModerationGoldenLocales(t)
	env := newPictureEnv(t)
	LoadAISpam(env.dispatcher)
	tr := i18n.MustNewTranslator("en")
	note, _ := tr.GetString("aispam_pictures_notice")
	code, err := lang.LoadGroupLanguageContext(context.Background(), env.chat.Id)
	if err != nil {
		t.Fatalf("LoadGroupLanguageContext: %v", err)
	}
	chatNote, _ := i18n.MustNewTranslator(code).GetString("aispam_pictures_notice")
	if note == "" || chatNote == "" {
		t.Fatal("the picture line has no text")
	}
	for _, on := range []bool{false, true} {
		pictureSwitches(t, env.chat.Id, true, on)
		before := len(env.fake.sentTo(env.chat.Id))
		env.dispatchMessage(env.chat, gotgbot.Message{
			From: &env.admin, Text: "/aispam", Entities: []gotgbot.MessageEntity{{Type: "bot_command", Length: 7}},
		})
		sent := env.fake.sentTo(env.chat.Id)
		if len(sent) != before+1 {
			t.Fatalf("switch %v: replies = %d, want one", on, len(sent)-before)
		}
		reply := fmt.Sprint(sent[len(sent)-1])
		if got := strings.Contains(reply, chatNote); got != on {
			t.Errorf("switch %v: /aispam names the pictures = %v: %s", on, got, reply)
		}

		state, err := settingsSwReadState(context.Background(), env.chat.Id)
		if err != nil {
			t.Fatalf("settingsSwReadState: %v", err)
		}
		screen := renderSettingsSwitches(settingsView{Tr: tr, GroupID: env.chat.Id}, state, "")
		if got := strings.Contains(screen.Text, note); got != on {
			t.Errorf("switch %v: the Switches page names the pictures = %v", on, got)
		}
	}
}

func TestAISpamPicturesEvidence(t *testing.T) {
	env := newPictureEnv(t)
	pictureSwitches(t, env.chat.Id, true, true)
	raidAIOff(t, env.chat.Id)
	channel := uniqueModuleChatID()
	if err := logchannels.Set(env.chat.Id, env.chat.Title, channel); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ChatModEvidence{}) })
	member := env.newMembers(1, 2*time.Hour)[0]
	const caption = "a long caption that sells coins"
	hidden := []gotgbot.MessageEntity{{Type: "text_link", Offset: 0, Length: 1, Url: "https://coins.example/hidden"}}
	env.sendMedia(member, gotgbot.Message{Photo: photoNamed("ev"), Caption: caption, CaptionEntities: hidden})
	env.settleAI()

	rows, err := modrecords.ListForTarget(context.Background(), env.chat.Id, member.Id, 0, 1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %v, %v", rows, err)
	}
	ev, err := modevidence.Get(context.Background(), rows[0].ID)
	// The verdict was about the picture, so the caption gets no fingerprint.
	if err != nil || ev == nil || ev.Text != "[photo]\n"+caption || ev.Links != "https://coins.example/hidden" || ev.MediaID != "uev" || ev.Fingerprint != "" {
		t.Fatalf("evidence = %+v, %v", ev, err)
	}
	var posts []string
	for _, c := range env.fake.callsFor("sendMessage") {
		if fmt.Sprint(c.Params["chat_id"]) == strconv.FormatInt(channel, 10) {
			posts = append(posts, fmt.Sprint(c.Params["text"]))
		}
	}
	if len(posts) != 1 || !strings.Contains(posts[0], "<code>[photo]\n"+caption+"\n\n→ https://coins.example/hidden</code>\n#id") {
		t.Fatalf("log posts = %q, want one showing [photo], the caption and its link", posts)
	}
}
