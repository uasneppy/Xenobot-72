//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	log "github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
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
	// A pacer of its own, so a block one test provokes holds no other test back.
	mreqSwap(t, &reactionPacer, ratelimit.NewTelegramPacer(ratelimit.TelegramPacerOptions{
		NextKey: "test:react:next", BlockKey: "test:react:block:" + strconv.FormatInt(e.chat.Id, 10),
		Interval: time.Millisecond, MaxRetries: 1, MaxWait: time.Second,
	}))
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
	if !strings.Contains(text, "#REACTIONS_REMOVED\n") || !strings.HasSuffix(text, " #AUTO") || strings.Contains(text, "DELETE") ||
		!strings.Contains(text, "reactions removed") || !strings.Contains(text, "<b>• Rule:</b> reaction spam") ||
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
	// The row is read at the limit and again for each reaction of the hold.
	if rowReads.Load() != 3 {
		t.Errorf("row reads = %d, want 3", rowReads.Load())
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
	page, err := historyRead(context.Background(), env.chat.Id, user, 0)
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := historyRender(tr, page)
	if !strings.Contains(entry, "reaction spam") || !strings.Contains(entry, "reactions removed") ||
		!strings.Contains(entry, "Totals: 1 reactions removed") || strings.Contains(entry, "deleted") {
		t.Errorf("/history = %q", entry)
	}
	why, err := whyRead(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := whyRender(tr, why); !strings.Contains(text, "reaction spam") ||
		!strings.Contains(text, "reactions removed") || strings.Contains(text, "deleted") {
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

// Without the right, or when Telegram does not confirm, the post and /history say the reactions were
// not removed, /why says nothing, and the presence features are still skipped.
func TestReactionGuardNotRemoved(t *testing.T) {
	const right, unconfirmed = "may delete messages", "did not confirm"
	refuse := func(err *gotgbot.TelegramError) func(*reactionGuardEnv) {
		return func(e *reactionGuardEnv) { e.client2.fail["deleteAllMessageReactions"] = err }
	}
	for _, c := range []struct {
		name         string
		setup        func(*reactionGuardEnv)
		calls        int
		says, denies string
	}{
		{"no delete right", func(e *reactionGuardEnv) { e.canDelete = false }, 0, right, unconfirmed},
		{"refused", refuse(&gotgbot.TelegramError{Code: 400, Description: "Bad Request"}), 3, unconfirmed, right},
		{"rate limited", refuse(&gotgbot.TelegramError{Code: 429, ResponseParams: &gotgbot.ResponseParameters{RetryAfter: 60}}), 1, unconfirmed, right},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := newReactionGuardEnv(t)
			c.setup(env)
			mreqSwap(t, &reactionRemoveWarnGate, memberDeleteWarnGate{label: "Newcomers"})
			warned := countWarnings(t, "were not removed")
			user := env.member(0)
			env.reactMany(user, 1, 19)
			reached := env.reached.Load()
			env.reactMany(user, 20, 22)
			// The failing client still records the call it refuses; a flood wait stops the calls.
			if n := len(env.removals()); n != c.calls {
				t.Errorf("removals = %d, want %d", n, c.calls)
			}
			if c.calls > 0 && warned() != 1 {
				t.Errorf("warnings = %d, want 1", warned())
			}
			records, posts := env.records(), env.logPosts()
			if len(records) != 1 || len(posts) != 1 {
				t.Fatalf("records %d, posts %d", len(records), len(posts))
			}
			text := fmt.Sprint(posts[0].Params["text"])
			if !strings.Contains(text, "#REACTIONS_NOT_REMOVED\n") || !strings.HasSuffix(text, " #AUTO") || !strings.Contains(text, "reactions not removed") ||
				!strings.Contains(text, c.says) || strings.Contains(text, c.denies) || strings.Contains(text, "DELETE") {
				t.Errorf("log post = %q", text)
			}
			if got := buttonsOf(posts[0].Params["reply_markup"]); len(got) != 1 {
				t.Errorf("buttons = %q", got)
			}
			if env.reached.Load() != reached {
				t.Error("the presence features were reached")
			}
			tr := i18n.MustNewTranslator("en")
			page, err := historyRead(context.Background(), env.chat.Id, user, 0)
			if err != nil {
				t.Fatal(err)
			}
			if history, _ := historyRender(tr, page); !strings.Contains(history, "reactions not removed") ||
				!strings.Contains(history, "Totals: 1 reactions not removed") || strings.Contains(history, "deleted") {
				t.Errorf("/history = %q", history)
			}
			why, err := whyRead(context.Background(), user)
			if err != nil {
				t.Fatal(err)
			}
			if len(why.rows) != 0 {
				t.Errorf("/why lists %+v", why.rows)
			}
			if answer := env.press(posts[0].Params["reply_markup"], spamData(spamBan, records[0].ID)); answer != "Banned." {
				t.Errorf("Ban = %q", answer)
			}
		})
	}
}

// The hooks the logger had, the redactor among them, stay after a test counted warnings.
func TestCountWarningsKeepsHooks(t *testing.T) {
	before := len(log.StandardLogger().Hooks[log.WarnLevel])
	t.Run("counting", func(t *testing.T) {
		countWarnings(t, "anything")
		if n := len(log.StandardLogger().Hooks[log.WarnLevel]); n != before+1 {
			t.Errorf("hooks while counting = %d, want %d", n, before+1)
		}
	})
	if n := len(log.StandardLogger().Hooks[log.WarnLevel]); n != before {
		t.Errorf("hooks after = %d, want %d", n, before)
	}
}

// countWarnings counts the warnings that hold substr from now on.
func countWarnings(t *testing.T, substr string) func() int {
	t.Helper()
	previous := log.StandardLogger().ReplaceHooks(log.LevelHooks{})
	mine := log.LevelHooks{}
	for level, hooks := range previous {
		mine[level] = slices.Clone(hooks)
	}
	log.StandardLogger().ReplaceHooks(mine)
	t.Cleanup(func() { log.StandardLogger().ReplaceHooks(previous) })
	hook := test.NewGlobal()
	return func() int {
		n := 0
		for _, entry := range hook.AllEntries() {
			if entry.Level == log.WarnLevel && strings.Contains(entry.Message, substr) {
				n++
			}
		}
		return n
	}
}

// Each reaction of a held member is judged again: whoever wrote or was approved meanwhile is let
// through, and a read that fails removes nothing and keeps the presence features away.
func TestReactionGuardHoldIsJudgedAgain(t *testing.T) {
	env := newReactionGuardEnv(t)
	held := func() (int64, string) {
		user := env.member(0)
		env.reactMany(user, 1, 20)
		return user, fmt.Sprintf("xenobot:mod:react:held:{%d}:%d", env.chat.Id, user)
	}
	lifts := func(name string, change func(userID int64)) {
		t.Helper()
		user, key := held()
		change(user)
		removals, reached := len(env.removals()), env.reached.Load()
		env.react(user, 21, "👍")
		env.react(user, 22, "👍")
		if len(env.removals()) != removals || env.reached.Load() != reached+2 || env.mr.Exists(key) {
			t.Errorf("%s: removals %d, reached %d, held %v", name, len(env.removals())-removals, env.reached.Load()-reached, env.mr.Exists(key))
		}
	}
	lifts("wrote", func(userID int64) {
		if err := newcomers.CountClean(context.Background(), env.chat.Id, userID, 5, time.Now()); err != nil {
			t.Fatal(err)
		}
	})
	lifts("approved", func(userID int64) {
		if err := approvals.AddApprovedUser(env.chat.Id, userID, env.admin.Id, ""); err != nil {
			t.Fatal(err)
		}
	})

	user, key := held()
	for name, broken := range map[string]func(*testing.T){
		"the row": func(t *testing.T) {
			mreqSwap(t, &newcomerStateLookup, func(context.Context, int64, int64) (bool, bool, error) {
				return false, false, errors.New("down")
			})
		},
		"approvals": func(t *testing.T) {
			mreqSwap(t, &memberDeletionApprovedLookup, func(context.Context, int64, int64) (bool, error) {
				return false, errors.New("down")
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			broken(t)
			removals, reached := len(env.removals()), env.reached.Load()
			env.react(user, 21, "👍")
			if len(env.removals()) != removals || env.reached.Load() != reached || !env.mr.Exists(key) {
				t.Errorf("removals %d, reached %d, held %v", len(env.removals())-removals, env.reached.Load()-reached, env.mr.Exists(key))
			}
		})
	}
}

// Taking a reaction away is not a reaction to remove: it reaches the presence features also while the
// member is held, or a reminder they cancel would be kept.
func TestReactionGuardRemovalWhileHeld(t *testing.T) {
	env := newReactionGuardEnv(t)
	user := env.member(0)
	env.reactMany(user, 1, 20)
	removals := len(env.removals())
	for name, c := range map[string]struct{ old, new []string }{
		"all taken away": {[]string{"👍"}, nil},
		"one of two":     {[]string{"👍", "🔥"}, []string{"🔥"}},
	} {
		reached := env.reached.Load()
		env.update(gotgbot.MessageReactionUpdated{
			MessageId: 1, User: &gotgbot.User{Id: user}, OldReaction: emojiReactions(c.old...), NewReaction: emojiReactions(c.new...),
		})
		if env.reached.Load() != reached+1 || len(env.removals()) != removals {
			t.Errorf("%s: reached %d, removals %d", name, env.reached.Load()-reached, len(env.removals())-removals)
		}
	}
	// A swapped emoji is a new reaction.
	reached := env.reached.Load()
	env.update(gotgbot.MessageReactionUpdated{
		MessageId: 1, User: &gotgbot.User{Id: user}, OldReaction: emojiReactions("👍"), NewReaction: emojiReactions("🔥"),
	})
	if env.reached.Load() != reached || len(env.removals()) != removals+1 {
		t.Errorf("swap: reached %d, removals %d", env.reached.Load()-reached, len(env.removals())-removals)
	}
}

// botLookupFails fails the live read of the bot's own record.
type botLookupFails struct {
	gotgbot.BotClient
	bot int64
}

func (c botLookupFails) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if method == "getChatMember" && fmt.Sprint(params["user_id"]) == fmt.Sprint(c.bot) {
		return nil, errors.New("connection reset")
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

// When the bot's rights cannot be read, nothing says it lacks one.
func TestReactionGuardRightsUnknown(t *testing.T) {
	env := newReactionGuardEnv(t)
	env.bot.BotClient = botLookupFails{BotClient: env.bot.BotClient, bot: env.bot.Id}
	// The admin list is what would answer without a live read.
	mreqSwap(t, &memberDeletionApprovedLookup, func(ctx context.Context, chatID, userID int64) (bool, error) {
		defer cache.InvalidateAdminCache(chatID)
		return false, nil
	})
	mreqSwap(t, &reactionRemoveWarnGate, memberDeleteWarnGate{label: "Newcomers"})
	user := env.member(0)
	env.reactMany(user, 1, 20)
	posts := env.logPosts()
	if len(env.removals()) != 0 || len(posts) != 1 {
		t.Fatalf("removals %d, posts %d", len(env.removals()), len(posts))
	}
	if text := fmt.Sprint(posts[0].Params["text"]); !strings.Contains(text, "did not confirm") || strings.Contains(text, "may delete messages") {
		t.Errorf("log post = %q", text)
	}
}

// While the 20th message is still being judged, the next reaction already waits for nothing.
func TestReactionGuardHeldWhileJudged(t *testing.T) {
	env := newReactionGuardEnv(t)
	user := env.member(0)
	env.reactMany(user, 1, 19)
	var first atomic.Bool
	judging, release := make(chan struct{}), make(chan struct{})
	mreqSwap(t, &newcomerStateLookup, func(ctx context.Context, chatID, userID int64) (bool, bool, error) {
		if first.CompareAndSwap(false, true) {
			close(judging)
			<-release
		}
		return newcomers.State(ctx, chatID, userID)
	})
	reached := env.reached.Load()
	done := make(chan struct{})
	go func() {
		defer close(done)
		env.react(user, 20, "👍")
	}()
	<-judging
	env.react(user, 21, "👍")
	if env.reached.Load() != reached {
		t.Error("a reaction passed while the limit was being judged")
	}
	close(release)
	<-done
	if len(env.records()) != 1 {
		t.Errorf("records = %d", len(env.records()))
	}
}

// lostReply breaks the reply of the counting script once it has run, when armed.
type lostReply struct {
	armed  atomic.Bool
	replay bool // the client sends the command again, as go-redis does after a network error
}

func (h *lostReply) DialHook(next redis.DialHook) redis.DialHook { return next }

func (h *lostReply) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func (h *lostReply) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		if err != nil || !strings.HasPrefix(cmd.Name(), "eval") || !h.armed.CompareAndSwap(true, false) {
			return err
		}
		if h.replay {
			return next(ctx, cmd)
		}
		cmd.SetErr(errors.New("connection reset"))
		return cmd.Err()
	}
}

// A hold whose reply was lost is still its maker's: it is recorded and posted.
func TestReactionGuardLostReply(t *testing.T) {
	for name, replay := range map[string]bool{"lost": false, "sent twice": true} {
		t.Run(name, func(t *testing.T) {
			env := newReactionGuardEnv(t)
			hook := &lostReply{replay: replay}
			env.rc.AddHook(hook)
			user := env.member(0)
			env.reactMany(user, 1, 19)
			hook.armed.Store(true)
			env.react(user, 20, "👍")
			if hook.armed.Load() {
				t.Fatal("no reply was broken")
			}
			if len(env.removals()) != 1 || len(env.records()) != 1 || len(env.logPosts()) != 1 {
				t.Errorf("removals %d, records %d, posts %d", len(env.removals()), len(env.records()), len(env.logPosts()))
			}
		})
	}
}

// An update that can neither count a message nor be held back costs no settings read.
func TestReactionGuardNoNeedlessRead(t *testing.T) {
	env := newReactionGuardEnv(t)
	var reads atomic.Int64
	mreqSwap(t, &reactionSettingsGet, func(ctx context.Context, chatID int64) (newcomers.Settings, error) {
		reads.Add(1)
		return newcomers.Get(ctx, chatID)
	})
	custom := func(id string) []gotgbot.ReactionType {
		return []gotgbot.ReactionType{gotgbot.ReactionTypeCustomEmoji{CustomEmojiId: id}}
	}
	user := &gotgbot.User{Id: env.member(0), FirstName: "New"}
	env.update(gotgbot.MessageReactionUpdated{MessageId: 1, User: user, OldReaction: custom("a"), NewReaction: custom("b")})
	env.update(gotgbot.MessageReactionUpdated{MessageId: 1, User: user, OldReaction: custom("b")})
	env.update(gotgbot.MessageReactionUpdated{MessageId: 2, ActorChat: &env.chat, NewReaction: emojiReactions("👍")})
	if reads.Load() != 0 {
		t.Errorf("settings reads = %d, want 0", reads.Load())
	}
	// A first custom reaction is still counted.
	env.update(gotgbot.MessageReactionUpdated{MessageId: 3, User: user, NewReaction: custom("a")})
	if ok, _ := env.mr.SIsMember(fmt.Sprintf("xenobot:mod:react:{%d}:%d", env.chat.Id, user.Id), "3"); reads.Load() != 1 || !ok {
		t.Errorf("a custom emoji reaction: reads %d, counted %v", reads.Load(), ok)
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
	for _, what := range []string{spamNotSpam, spamRight, spamRepost, spamTrust, spamView, spamLook} {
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

// A member whose standing cannot be read at the limit is asked about again at the next reaction.
func TestReactionGuardAsksAgainAfterAnUnknownStanding(t *testing.T) {
	env := newReactionGuardEnv(t)
	user := env.member(0)
	env.reactMany(user, 1, 19)
	held := fmt.Sprintf("xenobot:mod:react:held:{%d}:%d", env.chat.Id, user)
	t.Run("down", func(t *testing.T) {
		mreqSwap(t, &newcomerStateLookup, func(context.Context, int64, int64) (bool, bool, error) {
			return false, false, errors.New("down")
		})
		reached := env.reached.Load()
		env.react(user, 20, "👍")
		env.react(user, 21, "👍") // still unreadable: still asked, still nothing done
		if len(env.removals()) != 0 || env.reached.Load() != reached+2 {
			t.Fatalf("removals %d, reached %d", len(env.removals()), env.reached.Load()-reached)
		}
	})
	ttl := env.mr.TTL(held)
	env.react(user, 22, "👍")
	if len(env.removals()) != 1 || len(env.records()) != 1 {
		t.Fatalf("removals %d, records %d after the standing could be read", len(env.removals()), len(env.records()))
	}
	if got := env.mr.TTL(held); got <= 0 || got > ttl {
		t.Errorf("hold TTL = %v, was %v", got, ttl)
	}
}
