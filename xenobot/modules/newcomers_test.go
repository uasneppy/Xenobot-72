//go:build testtools

package modules

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
)

type newcomerEnv struct {
	t      *testing.T
	client *moduleBotClient
	bot    *gotgbot.Bot
	chat   gotgbot.Chat
	msgID  int64
}

func newNewcomerEnv(t *testing.T) *newcomerEnv {
	t.Helper()
	client := newModuleBotClient()
	env := &newcomerEnv{
		t: t, client: client, bot: newModuleTestBot(client), msgID: 1000,
		chat: gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Newcomers"},
	}
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ChatNewcomer{})
		db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ChatNewcomerSettings{})
	})
	return env
}

func (e *newcomerEnv) rule(on bool) {
	e.t.Helper()
	if _, err := newcomers.Set(context.Background(), e.chat.Id, 1, func(s *newcomers.Settings) { s.NoLinks = on }); err != nil {
		e.t.Fatal(err)
	}
}

func (e *newcomerEnv) row(userID int64) *models.ChatNewcomer {
	e.t.Helper()
	var rows []models.ChatNewcomer
	if err := db.DB.Where("chat_id = ? AND user_id = ?", e.chat.Id, userID).Find(&rows).Error; err != nil {
		e.t.Fatal(err)
	}
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

func (e *newcomerEnv) clean(userID int64) int {
	e.t.Helper()
	r := e.row(userID)
	if r == nil {
		e.t.Fatalf("user %d has no row", userID)
	}
	return r.CleanMessages
}

// member records a join of a fresh member who joined age ago.
func (e *newcomerEnv) member(age time.Duration) int64 {
	e.t.Helper()
	id := uniqueLinkOwnerID()
	if err := newcomers.Joined(context.Background(), e.chat.Id, id, time.Now().Add(-age)); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// message is a new message of userID, run by nobody yet.
func (e *newcomerEnv) message(userID int64, text string) *ext.Context {
	e.msgID++
	ctx := newModuleMessageContext(e.bot, e.chat, gotgbot.User{Id: userID, FirstName: "Member"}, text)
	ctx.EffectiveMessage.MessageId = e.msgID
	ctx.EffectiveMessage.Date = time.Now().Unix()
	return ctx
}

// see runs the message log watcher, the position the count is taken at.
func (e *newcomerEnv) see(ctx *ext.Context) {
	e.t.Helper()
	if err := chatModule.chatLogWatcher(e.bot, ctx); !errors.Is(err, ext.ContinueGroups) {
		e.t.Fatalf("chatLogWatcher = %v, want ContinueGroups", err)
	}
}

func TestNewcomerCleanMessages(t *testing.T) {
	env := newNewcomerEnv(t)
	env.rule(true)
	user := env.member(0)

	first := env.message(user, "hello")
	env.see(first)
	env.see(first) // a redelivery
	if got := env.clean(user); got != 1 {
		t.Fatalf("clean = %d, want 1", got)
	}
	if isNew, wrote := newcomerState(context.Background(), env.chat.Id, user); !isNew || !wrote {
		t.Fatalf("state = %v, %v", isNew, wrote)
	}

	notClean := map[string]func(*ext.Context){
		"moderated": markUpdateModerated,
		"the forward blocklist acted": func(ctx *ext.Context) {
			forwardBlockEnforce(env.bot, ctx, ctx.EffectiveMessage, user, "none")
		},
		"an edit": func(ctx *ext.Context) {
			ctx.EditedMessage, ctx.Message = ctx.Message, nil
		},
	}
	for name, mark := range notClean {
		ctx := env.message(user, "spam")
		mark(ctx)
		env.see(ctx)
		if got := env.clean(user); got != 1 {
			t.Errorf("%s: clean = %d, want 1", name, got)
		}
	}
	env.see(env.message(user, "/rules"))
	if got := env.clean(user); got != 1 {
		t.Errorf("a command: clean = %d, want 1", got)
	}

	// The AI filter judges after the update: only a released message counts.
	for _, keep := range []bool{true, false} {
		ctx := env.message(user, "judge me")
		hold := newModerationHold()
		setUpdateModerationHold(ctx, hold)
		before := env.clean(user)
		parked := false // another watcher's offer, parked first on the same hold
		deferModerated(ctx, func() { parked = true })
		env.see(ctx)
		if got := env.clean(user); got != before {
			t.Fatalf("counted before the verdict: %d", got)
		}
		want := before
		if keep {
			hold.Release()
			want++
		}
		hold.Drop()
		if parked != keep {
			t.Fatalf("keep=%v: the earlier offer ran = %v", keep, parked)
		}
		if got := env.clean(user); got != want {
			t.Fatalf("keep=%v: clean = %d, want %d", keep, got, want)
		}
	}
}

func TestNewcomerAlbumAndLateRemoval(t *testing.T) {
	env := newNewcomerEnv(t)
	server := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	mreqSwap(t, &modRedisClient, func() *redis.Client { return rdb })
	env.rule(true)
	user := env.member(25 * time.Hour)

	for range 3 {
		ctx := env.message(user, "")
		ctx.EffectiveMessage.MediaGroupId = "album"
		ctx.EffectiveMessage.Photo = []gotgbot.PhotoSize{{FileId: "f"}}
		env.see(ctx)
	}
	if got := env.clean(user); got != 1 {
		t.Fatalf("an album counted %d times, want 1", got)
	}

	for range 4 {
		env.see(env.message(user, "hello"))
	}
	if r := env.row(user); r.TrustedAt == nil {
		t.Fatalf("5 messages after 24 h: %+v", r)
	}
	// The AI filter removes a message that had counted: the trust it earned goes.
	aispamRemove(aispamTask{
		bot: env.bot, chat: env.chat, chatID: env.chat.Id, messageID: env.msgID, userID: user, itemKey: "m:1",
	})
	if r := env.row(user); r.TrustedAt != nil || r.CleanMessages != 0 {
		t.Fatalf("after a late spam verdict: %+v", r)
	}

	// A flood burst deletes an earlier message that had counted.
	env.see(env.message(user, "one"))
	earlier := env.msgID
	burst := env.message(user, "two")
	env.see(burst)
	if err := floodDelete(env.bot, burst, burst.EffectiveMessage, earlier).err; err != nil {
		t.Fatal(err)
	}
	if got := env.clean(user); got != 0 {
		t.Fatalf("after a flood removed a counted message: clean = %d, want 0", got)
	}
}

func TestNewcomerNothingWhenOff(t *testing.T) {
	env := newNewcomerEnv(t)
	user := uniqueLinkOwnerID()
	newcomerJoined(env.chat.Id, env.chat.Type, gotgbot.User{Id: user}, time.Now())
	if env.row(user) != nil {
		t.Fatal("a join with every rule off made a row")
	}
	lookups := 0
	mreqSwap(t, &newcomerStateLookup, func(context.Context, int64, int64) (bool, bool, error) {
		lookups++
		return true, false, nil
	})
	env.see(env.message(user, "hello"))
	if isNew, _ := newcomerState(context.Background(), env.chat.Id, user); isNew || lookups != 0 {
		t.Fatalf("rules off: isNew=%v, %d row reads", isNew, lookups)
	}
	env.rule(true)
	mreqSwap(t, &newcomerStateLookup, func(context.Context, int64, int64) (bool, bool, error) {
		return true, true, errors.New("down")
	})
	if isNew, wrote := newcomerState(context.Background(), env.chat.Id, user); isNew || wrote {
		t.Fatalf("a failed read: isNew=%v wrote=%v, want neither", isNew, wrote)
	}
}

func TestNewcomerJoinsAndLeaves(t *testing.T) {
	env := newNewcomerEnv(t)
	env.rule(true)
	join := func(user gotgbot.User) {
		t.Helper()
		if err := processSingleNewMember(env.bot, &env.chat, 0, user, false, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	user := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Joiner"}
	t.Cleanup(func() { clearRecentJoinProcessing(env.chat.Id, user.Id) })
	join(user) // the chat_member update
	env.see(env.message(user.Id, "hi"))
	join(user) // the service message of the same join
	if got := env.clean(user.Id); got != 1 {
		t.Fatalf("the second delivery of a join reset the count: %d", got)
	}
	robot := gotgbot.User{Id: uniqueLinkOwnerID(), IsBot: true, FirstName: "Bot"}
	t.Cleanup(func() { clearRecentJoinProcessing(env.chat.Id, robot.Id) })
	join(robot)
	if env.row(robot.Id) != nil {
		t.Fatal("a bot got a row")
	}

	// A leave seen as a chat_member update.
	leave := func(date int64) {
		t.Helper()
		ctx := ext.NewContext(env.bot, &gotgbot.Update{UpdateId: 2, ChatMember: &gotgbot.ChatMemberUpdated{
			Chat: env.chat, From: user, Date: date,
			OldChatMember: gotgbot.ChatMemberMember{User: user}, NewChatMember: gotgbot.ChatMemberLeft{User: user},
		}}, nil)
		if err := greetingsModule.leftMember(env.bot, ctx); !errors.Is(err, ext.EndGroups) {
			t.Fatalf("leftMember = %v", err)
		}
	}
	// The leave before a quick rejoin, handled after it. The rejoin lost the dedupe claim to the first join.
	now := time.Now()
	if err := processSingleNewMember(env.bot, &env.chat, 0, user, false, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	leave(now.Unix() + 1)
	if env.row(user.Id) == nil {
		t.Fatal("a late leave deleted the row of a member who is back")
	}
	leave(now.Unix() + 3)
	if env.row(user.Id) != nil {
		t.Fatal("leaving kept the row")
	}

	// And as a service message.
	other := env.member(0)
	message := env.message(other, "")
	message.EffectiveMessage.Date++ // the second after the join
	message.EffectiveMessage.LeftChatMember = &gotgbot.User{Id: other}
	if err := greetingsModule.cleanService(env.bot, message); !errors.Is(err, ext.EndGroups) {
		t.Fatalf("cleanService = %v", err)
	}
	if env.row(other) != nil {
		t.Fatal("a left_chat_member message kept the row")
	}
}

func TestNewcomerApproveUpkeepAndMigration(t *testing.T) {
	defer raidPosts.wait()
	env := newNewcomerEnv(t)
	env.rule(true)
	approved, silent, young := env.member(0), env.member(31*24*time.Hour), env.member(time.Hour)

	admin := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	approve := newModuleMessageContext(env.bot, env.chat, admin, "/approve "+strconv.FormatInt(approved, 10))
	if err := approvalsModule.approveUser(env.bot, approve); !errors.Is(err, ext.EndGroups) {
		t.Fatalf("approveUser = %v", err)
	}
	if r := env.row(approved); r == nil || r.TrustedAt == nil {
		t.Fatalf("after /approve: %+v", r)
	}

	sweepModRecords(context.Background(), env.bot)
	if env.row(silent) != nil || env.row(young) == nil || env.row(approved) == nil {
		t.Fatal("the upkeep must drop only rows 30 days after trust or join")
	}

	newID := uniqueModuleChatID()
	if err := staffWatchersModule.onMigrateMessage(env.bot, migrateContext(env.bot, env.chat, newID, 0)); !errors.Is(err, ext.ContinueGroups) {
		t.Fatalf("onMigrateMessage = %v", err)
	}
	if s, err := newcomers.GetFresh(context.Background(), env.chat.Id); err != nil || s != (newcomers.Settings{}) || env.row(young) != nil {
		t.Fatalf("the old chat kept its newcomer data: %+v, %v", s, err)
	}
}

// A message only handed to a member requirement job counts, as the message log records it; the job
// takes the count back when it deletes the message.
func TestNewcomerMessagePendingARequirementJob(t *testing.T) {
	env := newNewcomerEnv(t)
	server := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	chatSwap(t, &chatRedisClient, func() *redis.Client { return rdb })
	env.rule(true)
	user := env.member(0)
	pending := func() *ext.Context {
		ctx := env.message(user, "hello")
		markUpdateModerationPending(ctx)
		return ctx
	}
	env.see(pending())
	if got := env.clean(user); got != 1 {
		t.Fatalf("a message nothing removed: clean = %d, want 1", got)
	}
	memberReqDeleteMessage(context.Background(), env.bot, memberReqCase{
		Source: memberReqFromMessage, Chat: env.chat, User: gotgbot.User{Id: user}, MessageID: env.msgID,
		Settings: &models.ChatRequirements{DeleteMessages: true},
	})
	if got := env.clean(user); got != 0 {
		t.Fatalf("after the job deleted it: clean = %d, want 0", got)
	}
	// The job may be faster than the count.
	late := pending()
	chatMarkModerated(env.chat.Id, env.msgID)
	env.see(late)
	if got := env.clean(user); got != 0 {
		t.Fatalf("a message already deleted counted: clean = %d", got)
	}
}

// One update reads the sender's row once, however many ask.
func TestNewcomerRowReadOncePerUpdate(t *testing.T) {
	env := newNewcomerEnv(t)
	aiOnlyRisky(t, env.chat.Id, true)
	user := env.member(0)
	reads := 0
	mreqSwap(t, &newcomerStateLookup, func(ctx context.Context, chatID, userID int64) (bool, bool, error) {
		reads++
		return newcomers.State(ctx, chatID, userID)
	})
	ctx := env.message(user, "hello")
	if aispamSkips(ctx, user) {
		t.Fatal("a newcomer's message was skipped")
	}
	env.see(ctx)
	if reads != 1 || env.clean(user) != 1 {
		t.Fatalf("row reads = %d, clean = %d, want 1 and 1", reads, env.clean(user))
	}
}
