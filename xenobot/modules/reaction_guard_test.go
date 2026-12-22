//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/callbackquery"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

type reactionGuardEnv struct {
	*newcomerRuleEnv
	mr      *miniredis.Miniredis
	rc      *redis.Client
	client2 *correctClient // answers the admin's live rights and fails methods on demand
	channel int64
	reached atomic.Int64 // reactions that got as far as the presence features
	updates atomic.Int64
}

func newReactionGuardEnv(t *testing.T) *reactionGuardEnv {
	t.Helper()
	e := &reactionGuardEnv{newcomerRuleEnv: newNewcomerRuleEnv(t), channel: uniqueModuleChatID()}
	e.mr, e.rc = withChatRedis(t)
	mreqSwap(t, &modRedisClient, func() *redis.Client { return e.rc })
	chatJobs.wait()
	t.Cleanup(chatJobs.wait)
	chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return nil })
	chatSwap(t, &presenceSettingsGet, func(context.Context, int64) (presence.Settings, error) {
		e.reached.Add(1)
		return presence.Settings{}, nil
	})
	e.client2 = &correctClient{BotClient: e.bot.BotClient, fail: map[string]error{}, members: map[string]string{
		fmt.Sprint(e.admin.Id): lockdownAdminJSON(e.admin.Id, true, false),
	}}
	e.bot.BotClient = e.client2
	LoadPresence(e.dispatcher)
	e.dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix(spamCallbackNamespace+"|"), aispamModule.spamCallback).SetAllowChannel(true))
	if _, err := newcomers.Set(context.Background(), e.chat.Id, 1, func(s *newcomers.Settings) { *s = newcomers.Settings{ReactionGuard: true} }); err != nil {
		t.Fatal(err)
	}
	if err := lang.ChangeGroupLanguage(e.chat.Id, "en"); err != nil {
		t.Fatal(err)
	}
	if err := lang.ChangeUserLanguage(e.admin.Id, "en"); err != nil {
		t.Fatal(err)
	}
	if err := logchannels.Set(e.chat.Id, e.chat.Title, e.channel); err != nil {
		t.Fatal(err)
	}
	chatID := e.chat.Id
	t.Cleanup(func() { db.DB.Where("chat_id = ?", chatID).Delete(&models.LogChannel{}) })
	return e
}

// update delivers one reaction update; no emoji is a removal.
func (e *reactionGuardEnv) update(mru gotgbot.MessageReactionUpdated) {
	e.t.Helper()
	mru.Chat = e.chat
	err := e.dispatcher.ProcessUpdate(e.bot, &gotgbot.Update{UpdateId: e.updates.Add(1), MessageReaction: &mru}, nil)
	if err != nil {
		e.t.Errorf("ProcessUpdate: %v", err)
	}
}

func (e *reactionGuardEnv) react(userID, msgID int64, emojis ...string) {
	e.t.Helper()
	e.update(gotgbot.MessageReactionUpdated{
		MessageId: msgID, User: &gotgbot.User{Id: userID, FirstName: "New<b>"}, NewReaction: emojiReactions(emojis...),
	})
}

func (e *reactionGuardEnv) reactMany(userID, from, to int64) {
	e.t.Helper()
	for id := from; id <= to; id++ {
		e.react(userID, id, "👍")
	}
}

func (e *reactionGuardEnv) removals() []moduleBotCall {
	return e.client.callsFor("deleteAllMessageReactions")
}

func (e *reactionGuardEnv) logPosts() []moduleBotCall {
	var out []moduleBotCall
	for _, call := range e.client.callsFor("sendMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(e.channel, 10) {
			out = append(out, call)
		}
	}
	return out
}

// press taps data under the log post's keyboard and returns the answer.
func (e *reactionGuardEnv) press(keyboard any, data string) string {
	e.t.Helper()
	before := len(e.client.callsFor("answerCallbackQuery"))
	markup := gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{settingsAllButtons(staffKeyboardOf(keyboard))}}
	message := gotgbot.Message{MessageId: 555, Date: time.Now().Unix(), Chat: gotgbot.Chat{Id: e.channel, Type: "channel"}, ReplyMarkup: &markup}
	update := &gotgbot.Update{UpdateId: e.updates.Add(1), CallbackQuery: &gotgbot.CallbackQuery{
		Id: "cb" + strconv.FormatInt(e.updates.Load(), 10), From: e.admin, Message: message, Data: data, ChatInstance: "guard",
	}}
	if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
		e.t.Fatal(err)
	}
	answers := e.client.callsFor("answerCallbackQuery")[before:]
	if len(answers) != 1 {
		e.t.Fatalf("%q was answered %d times, want once", data, len(answers))
	}
	return fmt.Sprint(answers[0].Params["text"])
}

func TestReactionGuardThreshold(t *testing.T) {
	env := newReactionGuardEnv(t)
	user := env.member(0)
	var rowReads atomic.Int64
	mreqSwap(t, &newcomerStateLookup, func(ctx context.Context, chatID, userID int64) (bool, bool, error) {
		rowReads.Add(1)
		return newcomers.State(ctx, chatID, userID)
	})

	env.reactMany(user, 1, 19)
	// A redelivery, a changed reaction, a removal and an anonymous reaction add no message.
	env.react(user, 19, "👍")
	env.react(user, 1, "🔥")
	env.react(user, 30)
	env.update(gotgbot.MessageReactionUpdated{MessageId: 31, ActorChat: &env.chat, NewReaction: emojiReactions("👍")})
	if n, records := len(env.removals()), env.records(); n != 0 || len(records) != 0 || rowReads.Load() != 0 {
		t.Fatalf("19 messages: removals %d, records %+v, row reads %d", n, records, rowReads.Load())
	}

	reached := env.reached.Load()
	env.react(user, 20, "👍")
	// Everything is done when the update returns: nothing runs on the side.
	removals, records, posts := env.removals(), env.records(), env.logPosts()
	if len(removals) != 1 || fmt.Sprint(removals[0].Params["user_id"]) != strconv.FormatInt(user, 10) ||
		fmt.Sprint(removals[0].Params["chat_id"]) != strconv.FormatInt(env.chat.Id, 10) {
		t.Fatalf("removals at 20 = %+v", removals)
	}
	if len(records) != 1 || records[0].Action != modrecords.ActionDelete || records[0].Source != modrecords.SourceReaction ||
		records[0].ActorKind != modrecords.ActorRule || records[0].TargetID != user || records[0].Reason != "" {
		t.Fatalf("records = %+v", records)
	}
	if len(posts) != 1 {
		t.Fatalf("log posts = %d", len(posts))
	}
	text := fmt.Sprint(posts[0].Params["text"])
	if !strings.Contains(text, "#AUTO_DELETE") || !strings.Contains(text, "Rule: reaction spam") ||
		!strings.Contains(text, "New&lt;b&gt;") {
		t.Errorf("log post = %q", text)
	}
	want := fmt.Sprintf("Ban|spam|v1|a=ban&r=%d", records[0].ID)
	if got := buttonsOf(posts[0].Params["reply_markup"]); len(got) != 1 || got[0] != want {
		t.Errorf("buttons = %q, want %q", got, want)
	}
	if env.reached.Load() != reached {
		t.Error("the reaction that reached the limit got to the presence features")
	}

	// For the rest of the hour: removed again, no new record or post, no presence feature.
	env.react(user, 21, "👍")
	env.react(user, 1, "🔥")
	env.react(user, 2) // a removal
	if n := len(env.removals()); n != 3 {
		t.Errorf("removals = %d, want 3", n)
	}
	if len(env.records()) != 1 || len(env.logPosts()) != 1 || env.reached.Load() != reached {
		t.Errorf("after the limit: records %d, posts %d, reached %d", len(env.records()), len(env.logPosts()), env.reached.Load()-reached)
	}
	if rowReads.Load() != 1 {
		t.Errorf("row reads = %d, want 1", rowReads.Load())
	}
	if n := len(env.notices()); n != 0 {
		t.Errorf("%d messages in the group", n)
	}
	env.noPunishment()

	// Another member is not held back, and an hour later neither is this one.
	env.react(env.member(0), 1, "👍")
	env.mr.FastForward(time.Hour + time.Second)
	env.react(user, 22, "👍")
	if len(env.removals()) != 3 || env.reached.Load() != reached+2 {
		t.Errorf("after the hour: removals %d, reached %d", len(env.removals()), env.reached.Load()-reached)
	}

	// The record shows with its rule in /history and /why.
	tr := i18n.MustNewTranslator("en")
	entry := historyEntry(tr, historyPage{loc: time.UTC}, modrecords.Record{Source: modrecords.SourceReaction, Action: records[0].Action})
	if !strings.Contains(entry, "reaction spam") {
		t.Errorf("/history = %q", entry)
	}
	why, err := whyRead(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := whyRender(tr, why); !strings.Contains(text, "reaction spam") {
		t.Errorf("/why = %q", text)
	}
}

func TestReactionGuardSpares(t *testing.T) {
	env := newReactionGuardEnv(t)
	wrote := env.member(0)
	if err := newcomers.CountClean(context.Background(), env.chat.Id, wrote, 5, time.Now()); err != nil {
		t.Fatal(err)
	}
	trusted := env.member(time.Hour)
	if err := newcomers.Trust(context.Background(), env.chat.Id, trusted, time.Now()); err != nil {
		t.Fatal(err)
	}
	approved := env.member(0)
	if err := approvals.AddApprovedUser(env.chat.Id, approved, env.admin.Id, ""); err != nil {
		t.Fatal(err)
	}
	if err := newcomers.Joined(context.Background(), env.chat.Id, env.admin.Id, time.Now()); err != nil {
		t.Fatal(err)
	}
	spared := func(name string, userID int64) {
		t.Helper()
		reached := env.reached.Load()
		env.reactMany(userID, 1, 22)
		if len(env.removals()) != 0 || len(env.records()) != 0 || env.reached.Load() != reached+22 {
			t.Errorf("%s: removals %d, records %d, reached %d", name, len(env.removals()), len(env.records()), env.reached.Load()-reached)
		}
	}
	spared("a member who wrote", wrote)
	spared("a trusted member", trusted)
	spared("a member without a row", uniqueLinkOwnerID())
	spared("an approved member", approved)
	spared("an administrator", env.admin.Id)

	// A reaction of a bot is nobody's.
	for id := int64(1); id <= 22; id++ {
		env.update(gotgbot.MessageReactionUpdated{MessageId: id, User: &gotgbot.User{Id: 4242, IsBot: true}, NewReaction: emojiReactions("👍")})
	}
	if env.mr.Exists(fmt.Sprintf("xenobot:mod:react:{%d}:4242", env.chat.Id)) {
		t.Error("a bot's reactions were counted")
	}

	t.Run("the row cannot be read", func(t *testing.T) {
		mreqSwap(t, &newcomerStateLookup, func(context.Context, int64, int64) (bool, bool, error) {
			return true, false, errors.New("down")
		})
		spared("row", env.member(0))
	})
	t.Run("approvals cannot be read", func(t *testing.T) {
		mreqSwap(t, &memberDeletionApprovedLookup, func(context.Context, int64, int64) (bool, error) {
			return false, errors.New("down")
		})
		spared("approvals", env.member(0))
	})
	t.Run("Staff Group", func(t *testing.T) {
		chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{} })
		user := env.member(0)
		env.reactMany(user, 1, 22)
		if len(env.removals()) != 0 || len(env.records()) != 0 || env.mr.Exists(fmt.Sprintf("xenobot:mod:react:{%d}:%d", env.chat.Id, user)) {
			t.Error("the rule acted in a Staff Group")
		}
	})
	t.Run("without Redis", func(t *testing.T) {
		mreqSwap(t, &modRedisClient, func() *redis.Client { return nil })
		spared("no Redis", env.member(0))
	})
	t.Run("rule off", func(t *testing.T) {
		if _, err := newcomers.Set(context.Background(), env.chat.Id, 1, func(s *newcomers.Settings) { s.ReactionGuard, s.NoLinks = false, true }); err != nil {
			t.Fatal(err)
		}
		env.mr.FlushAll()
		spared("off", env.member(0))
		for _, key := range env.mr.Keys() {
			if strings.HasPrefix(key, "xenobot:mod:react:") {
				t.Errorf("a key with the rule off: %s", key)
			}
		}
	})
}

// Without the right, or when Telegram refuses, the post says so and the presence features are still
// skipped.
func TestReactionGuardNotRemoved(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(*reactionGuardEnv)
		calls int
	}{
		{"no delete right", func(e *reactionGuardEnv) { e.canDelete = false }, 0},
		{"refused", func(e *reactionGuardEnv) {
			e.client2.fail["deleteAllMessageReactions"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request"}
		}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := newReactionGuardEnv(t)
			c.setup(env)
			user := env.member(0)
			env.reactMany(user, 1, 19)
			reached := env.reached.Load()
			env.reactMany(user, 20, 22)
			// The failing client still records the call it refuses.
			calls := c.calls
			if c.name == "refused" {
				calls = 3
			}
			if n := len(env.removals()); n != calls {
				t.Errorf("removals = %d, want %d", n, calls)
			}
			records, posts := env.records(), env.logPosts()
			if len(records) != 1 || len(posts) != 1 {
				t.Fatalf("records %d, posts %d", len(records), len(posts))
			}
			if text := fmt.Sprint(posts[0].Params["text"]); !strings.Contains(text, "could not remove the reactions") {
				t.Errorf("log post = %q", text)
			}
			if got := buttonsOf(posts[0].Params["reply_markup"]); len(got) != 1 {
				t.Errorf("buttons = %q", got)
			}
			if env.reached.Load() != reached {
				t.Error("the presence features were reached")
			}
		})
	}
}

// Two replicas crossing the limit at once make one record and one post.
func TestReactionGuardOneWinner(t *testing.T) {
	env := newReactionGuardEnv(t)
	user := env.member(0)
	env.reactMany(user, 1, 18)
	var wg sync.WaitGroup
	for _, id := range []int64{19, 20, 20, 21} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			env.react(user, id, "👍")
		}()
	}
	wg.Wait()
	if len(env.records()) != 1 || len(env.logPosts()) != 1 {
		t.Errorf("records %d, posts %d, want one of each", len(env.records()), len(env.logPosts()))
	}
}

// The post's Ban works as the AI filter's does, and no other correction is taken on the record.
func TestReactionGuardBanButton(t *testing.T) {
	env := newReactionGuardEnv(t)
	user := env.member(0)
	env.reactMany(user, 1, 20)
	records, posts := env.records(), env.logPosts()
	if len(records) != 1 || len(posts) != 1 {
		t.Fatalf("records %d, posts %d", len(records), len(posts))
	}
	keyboard := posts[0].Params["reply_markup"]
	id := records[0].ID
	for _, what := range []string{spamNotSpam, spamRight, spamRepost, spamView} {
		if answer := env.press(keyboard, spamData(what, id)); answer != "This is not available." {
			t.Errorf("%s = %q", what, answer)
		}
	}
	if answer := env.press(keyboard, spamData(spamBan, id)); answer != "Banned." {
		t.Fatalf("Ban = %q", answer)
	}
	bans := env.client.callsFor("banChatMember")
	if len(bans) != 1 || fmt.Sprint(bans[0].Params["user_id"]) != strconv.FormatInt(user, 10) {
		t.Fatalf("bans = %+v", bans)
	}
	var rows []models.ChatModRecord
	db.DB.Where("chat_id = ? AND action = ?", env.chat.Id, modrecords.ActionBan).Find(&rows)
	if len(rows) != 1 || rows[0].ActorID != env.admin.Id || rows[0].TargetID != user {
		t.Errorf("ban record = %+v", rows)
	}
	if answer := env.press(keyboard, spamData(spamBan, id)); !strings.Contains(answer, "already decided") {
		t.Errorf("second Ban = %q", answer)
	}
	if len(env.client.callsFor("banChatMember")) != 1 {
		t.Error("banned twice")
	}
}
