//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// showsUpBanterClient sits over the conversation env's fake: it answers sendSticker and sendAnimation itself (the module
// fake answers true, which is no message) with the next scripted error or a sent message, and records which file each
// one sent.
type showsUpBanterClient struct {
	gotgbot.BotClient
	mu    sync.Mutex
	errs  []error
	sends []showsUpBanterSent
}

// showsUpBanterSent is one sendSticker or sendAnimation the bot made.
type showsUpBanterSent struct {
	method string
	file   string
	params map[string]any
}

func (c *showsUpBanterClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if method != "sendSticker" && method != "sendAnimation" {
		return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
	}
	field := "sticker"
	if method == "sendAnimation" {
		field = "animation"
	}
	var file string
	if raw, err := json.Marshal(params[field]); err == nil {
		_ = json.Unmarshal(raw, &file)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sends = append(c.sends, showsUpBanterSent{method: method, file: file, params: params})
	if len(c.errs) > 0 {
		err := c.errs[0]
		c.errs = c.errs[1:]
		if err != nil {
			return nil, err
		}
	}
	return json.RawMessage(fmt.Sprintf(`{"message_id":%d,"date":1,"chat":{"id":%v,"type":"supergroup"}}`, 7100+len(c.sends), params["chat_id"])), nil
}

// fail makes the next sends answer these errors, in order (nil sends).
func (c *showsUpBanterClient) fail(errs ...error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.errs = append(c.errs, errs...)
}

func (c *showsUpBanterClient) sent() []showsUpBanterSent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]showsUpBanterSent(nil), c.sends...)
}

// showsUpBanterEnv is the conversation env with the answer-in-kind client on top, the group's presence settings held in
// memory (every read counted), no Staff Group, no lockdown, the roll always won and the first item of a pool picked.
type showsUpBanterEnv struct {
	*chatEnv
	banter *showsUpBanterClient
	botMsg int64
	mu     sync.Mutex
	pres   presence.Settings
	reads  atomic.Int64
}

func newShowsUpBanterEnv(t *testing.T) *showsUpBanterEnv {
	t.Helper()
	base := newChatEnv(t)
	env := &showsUpBanterEnv{chatEnv: base, botMsg: 400, pres: presence.Settings{MediaBanter: true}}
	env.banter = &showsUpBanterClient{BotClient: base.bot.BotClient}
	base.bot.BotClient = env.banter
	chatSwap(t, &presenceSettingsGet, func(context.Context, int64) (presence.Settings, error) {
		env.reads.Add(1)
		env.mu.Lock()
		defer env.mu.Unlock()
		return env.pres, nil
	})
	chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return nil })
	chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, nil })
	chatSwap(t, &showsUpBanterRoll, func() bool { return true })
	chatSwap(t, &showsUpBanterPick, func(int) int { return 0 })
	t.Cleanup(func() { _ = presence.DeleteMediaChat(context.Background(), base.chatID) })
	if err := chatRememberOwn(base.rc, base.chatID, env.botMsg); err != nil {
		t.Fatalf("chatRememberOwn: %v", err)
	}
	return env
}

// banterOn sets the admins' Stickers and GIFs switch.
func (e *showsUpBanterEnv) banterOn(on bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pres.MediaBanter = on
}

// add stores one item of the group's list.
func (e *showsUpBanterEnv) add(kind, unique string) {
	e.t.Helper()
	res, err := presence.AddMedia(context.Background(), e.chatID, presence.MediaItem{Kind: kind, FileID: "file-" + unique, FileUniqueID: unique})
	if err != nil || res != presence.MediaAdded {
		e.t.Fatalf("presence.AddMedia(%s) = %v, %v", unique, res, err)
	}
}

// items is the group's list as stored.
func (e *showsUpBanterEnv) items() []models.ChatPresenceMedia {
	e.t.Helper()
	items, err := presence.ListMedia(context.Background(), e.chatID)
	if err != nil {
		e.t.Fatalf("presence.ListMedia: %v", err)
	}
	return items
}

// replyWith builds a member's bare sticker (kind "sticker") or GIF ("gif") that replies to the bot's message; the
// sticker is animated and the GIF has no thumbnail, so neither is sent to the provider as a picture.
func (e *showsUpBanterEnv) replyWith(from *gotgbot.User, kind string) *gotgbot.Message {
	msg := e.message(from, "")
	if kind == showsUpBanterGIF {
		msg.Animation = &gotgbot.Animation{FileId: "in-gif", FileUniqueId: "in-ugif"}
	} else {
		msg.Sticker = &gotgbot.Sticker{FileId: "in-st", FileUniqueId: "in-ust", Emoji: "😀", IsAnimated: true, Type: "regular"}
	}
	msg.ReplyToMessage = &gotgbot.Message{
		MessageId: e.botMsg, Date: msg.Date, Chat: msg.Chat, Text: "Notice. Acknowledged.",
		From: &gotgbot.User{Id: e.bot.Id, IsBot: true, FirstName: "Xenobot-72"},
	}
	return msg
}

// next lets the member's 5 s conversation cooldown pass (the 10 minute answer-in-kind cooldown stays).
func (e *showsUpBanterEnv) next() { e.mr.FastForward(6 * time.Second) }

func (e *showsUpBanterEnv) cooldownHeld() bool {
	return e.mr.Exists(showsUpBanterCooldownKey(e.chatID))
}

func (e *showsUpBanterEnv) dayCount() string {
	value, _ := e.mr.Get(showsUpBanterDayKey(e.chatID, chimeDayOf(context.Background(), e.chatID)))
	return value
}

// methods is the method of every Telegram request the conversation env's fake saw, in order.
func (e *showsUpBanterEnv) methods() []string {
	e.client.mu.Lock()
	defer e.client.mu.Unlock()
	out := make([]string, 0, len(e.client.calls))
	for _, call := range e.client.calls {
		out = append(out, call.Method)
	}
	return out
}

func showsUpBanterErr(code int, description string) error {
	return &gotgbot.TelegramError{Method: "sendSticker", Code: code, Description: description}
}

// TestShowsUpBanter: a member's bare sticker or GIF reply to the bot is sometimes answered with an item of the group's
// list instead of text (P39-11): the same kind first, never the same item twice in a row, at most once per cooldown and
// six times a day, a stale item deleted on its 400 (P39-12); every not-sent failure but a deleted target and an unknown
// outcome falls through to the text reply, and with the switch off the job reads and sends what it did before.
func TestShowsUpBanter(t *testing.T) {
	t.Run("a sticker reply is answered with a sticker of the list and no text", func(t *testing.T) {
		env := newShowsUpBanterEnv(t)
		env.add(showsUpBanterSticker, "st-a")
		alice := env.member("Alice")
		sentBefore := showsUpBanterSentCount.Load()
		msg := env.replyWith(alice, showsUpBanterSticker)
		env.deliver(msg)

		sends := env.banter.sent()
		if len(sends) != 1 || sends[0].method != "sendSticker" || sends[0].file != "file-st-a" {
			t.Fatalf("answers in kind = %+v, want one sendSticker of file-st-a", sends)
		}
		reply := chatReplyTo(t, sends[0].params)
		if reply.MessageId != msg.MessageId || reply.AllowSendingWithoutReply {
			t.Fatalf("the sticker replies to %+v, want message %d and never without its target", reply, msg.MessageId)
		}
		if got := len(env.provider.calls()); got != 0 || len(env.sends()) != 0 {
			t.Fatalf("provider calls %d, text sends %q: an answer in kind is no text reply", got, env.sends())
		}
		if !env.cooldownHeld() || env.dayCount() != "1" {
			t.Fatalf("cooldown held %v, day count %q: want the cooldown kept and the day counted once", env.cooldownHeld(), env.dayCount())
		}
		if last, _ := env.mr.Get(showsUpBanterLastKey(env.chatID)); last != "st-a" {
			t.Fatalf("last item = %q, want st-a", last)
		}
		if !chatIsOwnMessage(env.rc, env.chatID, 7101) {
			t.Fatal("the sent sticker is not among the feature's own messages, so a reply to it would not be a conversation")
		}
		if entries := chatReadHistoryEntriesThread(context.Background(), env.rc, env.chatID, 0); len(entries) != 1 || entries[0].Role != "b" || entries[0].MessageID != 7101 || entries[0].Text != "[sticker]" {
			t.Fatalf("sticker banter transcript = %+v, want one [sticker] bot turn", entries)
		}
		if got := showsUpBanterSentCount.Load() - sentBefore; got != 1 {
			t.Fatalf("sent counter moved by %d, want 1", got)
		}
	})

	t.Run("a GIF reply gets a GIF first, and any item when the list has none of its kind", func(t *testing.T) {
		env := newShowsUpBanterEnv(t)
		env.add(showsUpBanterSticker, "st-a")
		env.add(showsUpBanterGIF, "gif-a")
		alice, bob := env.member("Alice"), env.member("Bob")
		gifMsg := env.replyWith(alice, showsUpBanterGIF)
		gifMsg.IsTopicMessage, gifMsg.MessageThreadId = true, 55
		env.deliver(gifMsg)
		sends := env.banter.sent()
		if len(sends) != 1 || sends[0].method != "sendAnimation" || sends[0].file != "file-gif-a" {
			t.Fatalf("answer to a GIF = %+v, want one sendAnimation of file-gif-a", sends)
		}
		if entries := chatReadHistoryEntriesThread(context.Background(), env.rc, env.chatID, 55); len(entries) != 1 || entries[0].Role != "b" || entries[0].MessageID != 7101 || entries[0].Text != "[GIF]" {
			t.Fatalf("topic 55 GIF banter transcript = %+v, want one [GIF] bot turn", entries)
		}
		if len(chatReadHistoryEntriesThread(context.Background(), env.rc, env.chatID, 0)) != 0 {
			t.Fatal("topic 55 GIF banter leaked into General :h")
		}

		only := newShowsUpBanterEnv(t)
		only.add(showsUpBanterSticker, "st-b")
		only.deliver(only.replyWith(bob, showsUpBanterGIF))
		if sends := only.banter.sent(); len(sends) != 1 || sends[0].method != "sendSticker" || sends[0].file != "file-st-b" {
			t.Fatalf("answer to a GIF with only stickers = %+v, want the sticker", sends)
		}
	})

	t.Run("a lost roll falls through to the text reply and gives the cooldown back", func(t *testing.T) {
		env := newShowsUpBanterEnv(t)
		env.add(showsUpBanterSticker, "st-a")
		chatSwap(t, &showsUpBanterRoll, func() bool { return false })
		missedBefore := showsUpBanterMissedCount.Load()
		env.deliver(env.replyWith(env.member("Alice"), showsUpBanterSticker))
		if sends := env.banter.sent(); len(sends) != 0 {
			t.Fatalf("a lost roll sent %+v", sends)
		}
		if got := len(env.provider.calls()); got != 1 || len(env.sends()) != 1 {
			t.Fatalf("provider calls %d, text sends %q: want the normal reply", got, env.sends())
		}
		if env.cooldownHeld() || env.dayCount() != "" {
			t.Fatalf("cooldown held %v, day %q after a lost roll: want both free", env.cooldownHeld(), env.dayCount())
		}
		if got := showsUpBanterMissedCount.Load() - missedBefore; got != 1 {
			t.Fatalf("missed counter moved by %d, want 1", got)
		}
	})

	t.Run("never the same item twice in a row, at most once per cooldown and six times a day", func(t *testing.T) {
		env := newShowsUpBanterEnv(t)
		env.add(showsUpBanterSticker, "st-a")
		env.add(showsUpBanterSticker, "st-b")
		alice := env.member("Alice")
		env.deliver(env.replyWith(alice, showsUpBanterSticker))
		env.next()
		// Inside the 10 minute cooldown: the text reply.
		env.deliver(env.replyWith(alice, showsUpBanterSticker))
		if got := len(env.banter.sent()); got != 1 || len(env.sends()) != 1 {
			t.Fatalf("inside the cooldown: answers in kind %d, text sends %d; want 1 and 1", got, len(env.sends()))
		}
		env.mr.FastForward(showsUpBanterCooldown)
		env.deliver(env.replyWith(alice, showsUpBanterSticker))
		sends := env.banter.sent()
		if len(sends) != 2 || sends[0].file != "file-st-a" || sends[1].file != "file-st-b" {
			t.Fatalf("answers in kind = %+v, want st-a then st-b (never the last item again)", sends)
		}
		// The day's cap reached: the text reply, whatever the cooldown says.
		env.mr.FastForward(showsUpBanterCooldown)
		if err := env.mr.Set(showsUpBanterDayKey(env.chatID, chimeDayOf(context.Background(), env.chatID)), strconv.Itoa(showsUpBanterDayCap)); err != nil {
			t.Fatal(err)
		}
		env.deliver(env.replyWith(alice, showsUpBanterSticker))
		if got := len(env.banter.sent()); got != 2 || len(env.sends()) != 2 {
			t.Fatalf("at the day's cap: answers in kind %d, text sends %d; want 2 and 2", got, len(env.sends()))
		}
	})

	t.Run("a refused item is deleted from the list and the text reply follows", func(t *testing.T) {
		env := newShowsUpBanterEnv(t)
		env.add(showsUpBanterSticker, "st-a")
		env.banter.fail(showsUpBanterErr(400, "Bad Request: wrong file identifier/HTTP URL specified"))
		droppedBefore := showsUpBanterDroppedCount.Load()
		env.deliver(env.replyWith(env.member("Alice"), showsUpBanterSticker))
		if items := env.items(); len(items) != 0 {
			t.Fatalf("the refused item is still listed: %+v", items)
		}
		if got := len(env.provider.calls()); got != 1 || len(env.sends()) != 1 {
			t.Fatalf("provider calls %d, text sends %q: want the normal reply after a refused item", got, env.sends())
		}
		if env.cooldownHeld() || env.dayCount() != "" {
			t.Fatalf("cooldown held %v, day %q after a refused item: want both free", env.cooldownHeld(), env.dayCount())
		}
		if got := showsUpBanterDroppedCount.Load() - droppedBefore; got != 1 {
			t.Fatalf("dropped counter moved by %d, want 1", got)
		}
	})

	t.Run("a chat-rights 400 keeps the item, gives the cooldown back, and falls through to text", func(t *testing.T) {
		env := newShowsUpBanterEnv(t)
		env.add(showsUpBanterSticker, "st-a")
		env.banter.fail(showsUpBanterErr(400, "Bad Request: not enough rights to send stickers to the chat"))
		droppedBefore := showsUpBanterDroppedCount.Load()
		missedBefore := showsUpBanterMissedCount.Load()
		env.deliver(env.replyWith(env.member("Alice"), showsUpBanterSticker))
		if items := env.items(); len(items) != 1 {
			t.Fatalf("chat-rights 400 dropped an item: %+v", items)
		}
		if got := len(env.provider.calls()); got != 1 || len(env.sends()) != 1 {
			t.Fatalf("provider calls %d, text sends %q: want the normal reply after a chat-rights 400", got, env.sends())
		}
		if env.cooldownHeld() || env.dayCount() != "" {
			t.Fatalf("cooldown held %v, day %q after a chat-rights 400: want both free", env.cooldownHeld(), env.dayCount())
		}
		if got := showsUpBanterDroppedCount.Load() - droppedBefore; got != 0 {
			t.Fatalf("dropped counter moved by %d, want 0", got)
		}
		if got := showsUpBanterMissedCount.Load() - missedBefore; got != 1 {
			t.Fatalf("missed counter moved by %d, want 1", got)
		}
	})

	t.Run("a deleted reply target sends nothing at all", func(t *testing.T) {
		env := newShowsUpBanterEnv(t)
		env.add(showsUpBanterSticker, "st-a")
		env.banter.fail(showsUpBanterErr(400, "Bad Request: message to be replied not found"))
		env.deliver(env.replyWith(env.member("Alice"), showsUpBanterSticker))
		if got := len(env.provider.calls()); got != 0 || len(env.sends()) != 0 {
			t.Fatalf("provider calls %d, text sends %q after a deleted target: want nothing", got, env.sends())
		}
		if len(env.items()) != 1 || env.cooldownHeld() {
			t.Fatalf("items %d, cooldown held %v: the item stays and the cooldown is given back", len(env.items()), env.cooldownHeld())
		}
	})

	t.Run("a rate limit falls through to text, an unknown outcome keeps the cooldown and stops", func(t *testing.T) {
		env := newShowsUpBanterEnv(t)
		env.add(showsUpBanterSticker, "st-a")
		alice := env.member("Alice")
		env.banter.fail(showsUpBanterErr(429, "Too Many Requests: retry after 1"))
		env.deliver(env.replyWith(alice, showsUpBanterSticker))
		if got := len(env.sends()); got != 1 || env.cooldownHeld() || len(env.items()) != 1 {
			t.Fatalf("after a rate limit: text sends %d, cooldown held %v, items %d; want 1, false, 1", got, env.cooldownHeld(), len(env.items()))
		}
		env.next()
		env.banter.fail(showsUpBanterErr(500, "Internal Server Error"))
		env.deliver(env.replyWith(alice, showsUpBanterSticker))
		if got := len(env.sends()); got != 1 || !env.cooldownHeld() || len(env.items()) != 1 {
			t.Fatalf("after an unknown outcome: text sends %d, cooldown held %v, items %d; want still 1, true, 1", got, env.cooldownHeld(), len(env.items()))
		}
	})

	t.Run("switched off, in a Staff Group, during a lockdown or with no item: the text reply, with the reads of before", func(t *testing.T) {
		env := newShowsUpBanterEnv(t)
		env.add(showsUpBanterSticker, "st-a")
		env.banterOn(false)
		alice := env.member("Alice")
		msg := env.replyWith(alice, showsUpBanterSticker)
		// The request today's code builds for this message: a job with no presence read of its own.
		want := chatBuildRequest(context.Background(), chatJobOf(env.bot, msg, alice.Id, "anthropic"), env.bot.Username, nil, nil, chatDownloadedMedia{})
		env.reads.Store(0)
		env.deliver(msg)
		// One presence read, as before the branch existed: the branch makes it and the reply's voice reuses it.
		if got := env.reads.Load(); got != 1 {
			t.Fatalf("presence settings reads = %d, want 1", got)
		}
		calls := env.provider.calls()
		if len(calls) != 1 || calls[0].Static != want.Static || calls[0].Dynamic != want.Dynamic || calls[0].User != want.User || len(calls[0].Attachments) != 0 {
			t.Fatalf("the provider request differs from today's:\n got %+v\nwant %+v", calls, want)
		}
		// The one getChatMember is the live read of the speaker's directive trust, made for every addressed message.
		if got := fmt.Sprint(env.methods()); got != "[getChatMember sendChatAction sendMessage]" || len(env.banter.sent()) != 0 {
			t.Fatalf("Telegram requests = %s, answers in kind %d; want the trust read, the typing action and the reply only", got, len(env.banter.sent()))
		}
		if keys := env.mr.Keys(); len(keys) > 0 {
			for _, key := range keys {
				if key == showsUpBanterCooldownKey(env.chatID) || key == showsUpBanterLastKey(env.chatID) {
					t.Fatalf("the branch wrote %s with the switch off", key)
				}
			}
		}

		for name, setup := range map[string]func(e *showsUpBanterEnv){
			"staff group": func(e *showsUpBanterEnv) {
				e.add(showsUpBanterSticker, "st-a")
				chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{ChatID: e.chatID} })
			},
			"lockdown": func(e *showsUpBanterEnv) {
				e.add(showsUpBanterSticker, "st-a")
				chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return &models.ChatLockdown{ChatID: e.chatID}, nil })
			},
			"no item": func(*showsUpBanterEnv) {},
		} {
			other := newShowsUpBanterEnv(t)
			setup(other)
			other.deliver(other.replyWith(other.member("Bob"), showsUpBanterSticker))
			if len(other.banter.sent()) != 0 || len(other.sends()) != 1 || other.cooldownHeld() {
				t.Fatalf("%s: answers in kind %d, text sends %d, cooldown held %v; want 0, 1, false", name, len(other.banter.sent()), len(other.sends()), other.cooldownHeld())
			}
		}
	})
}

func TestShowsUpBanterMoods(t *testing.T) {
	t.Run("4-tier mood selection and immediate repeat avoidance", func(t *testing.T) {
		pool := []models.ChatPresenceMedia{
			{ID: 1, Kind: showsUpBanterGIF, FileID: "gif-hype", FileUniqueID: "g-hype", Label: "fire"},
			{ID: 2, Kind: showsUpBanterSticker, FileID: "st-laugh-1", FileUniqueID: "s-laugh-1", Label: "😂"},
			{ID: 3, Kind: showsUpBanterSticker, FileID: "st-laugh-2", FileUniqueID: "s-laugh-2", Label: "funny"},
			{ID: 4, Kind: showsUpBanterSticker, FileID: "st-sad", FileUniqueID: "s-sad", Label: "😭"},
		}
		chatSwap(t, &showsUpBanterPick, func(int) int { return 0 })

		// Tier 1: mood cluster + matching kind; skips last.
		got, ok := showsUpBanterChoose(pool, showsUpBanterSticker, banterMoodLaugh, "")
		if !ok || got.FileUniqueID != "s-laugh-1" {
			t.Fatalf("tier 1 first = (%q, %v), want s-laugh-1", got.FileUniqueID, ok)
		}
		got, ok = showsUpBanterChoose(pool, showsUpBanterSticker, banterMoodLaugh, "s-laugh-1")
		if !ok || got.FileUniqueID != "s-laugh-2" {
			t.Fatalf("tier 1 anti-repeat = (%q, %v), want s-laugh-2", got.FileUniqueID, ok)
		}

		// Tier 2: mood cluster + any kind (sticker incoming, only GIF has hype).
		got, ok = showsUpBanterChoose(pool, showsUpBanterSticker, banterMoodHype, "")
		if !ok || got.FileUniqueID != "g-hype" {
			t.Fatalf("tier 2 = (%q, %v), want g-hype", got.FileUniqueID, ok)
		}

		// Tier 3: matching kind when mood has no match.
		got, ok = showsUpBanterChoose(pool, showsUpBanterSticker, banterMoodLove, "")
		if !ok || got.Kind != showsUpBanterSticker {
			t.Fatalf("tier 3 = (%+v, %v), want sticker kind", got, ok)
		}

		// Tier 4: full pool fallback when neither mood nor kind matches.
		onlyGIF := []models.ChatPresenceMedia{{ID: 1, Kind: showsUpBanterGIF, FileID: "gif-hype", FileUniqueID: "g-hype", Label: ""}}
		got, ok = showsUpBanterChoose(onlyGIF, showsUpBanterSticker, banterMoodLove, "")
		if !ok || got.FileUniqueID != "g-hype" {
			t.Fatalf("tier 4 = (%q, %v), want g-hype", got.FileUniqueID, ok)
		}
	})

	t.Run("incoming Sticker.Emoji routes reply banter to matching mood", func(t *testing.T) {
		env := newShowsUpBanterEnv(t)
		_, _ = presence.AddMedia(context.Background(), env.chatID, presence.MediaItem{Kind: showsUpBanterSticker, FileID: "file-sad", FileUniqueID: "u-sad", Label: "sad"})
		_, _ = presence.AddMedia(context.Background(), env.chatID, presence.MediaItem{Kind: showsUpBanterSticker, FileID: "file-hype", FileUniqueID: "u-hype", Label: "hype"})
		msg := env.replyWith(env.member("Alice"), showsUpBanterSticker)
		msg.Sticker.Emoji = "🔥"
		env.deliver(msg)

		sends := env.banter.sent()
		if len(sends) != 1 || sends[0].file != "file-hype" {
			t.Fatalf("sticker banter sent = %+v, want file-hype for 🔥 emoji", sends)
		}
	})

	t.Run("lexguard filters toxic legacy labels on read", func(t *testing.T) {
		if got := showsUpMediaMoodCluster("nigger"); got != "" {
			t.Fatalf("blocked label returned %q, want empty", got)
		}
		if got := showsUpMediaMoodCluster("❤️"); got != banterMoodLove {
			t.Fatalf("heart emoji returned %q, want %q", got, banterMoodLove)
		}
		item := models.ChatPresenceMedia{Kind: showsUpBanterSticker, Label: "nigger"}
		if got := showsUpBanterHistoryLabel(item); got != "[sticker]" {
			t.Fatalf("history label for toxic label = %q, want [sticker]", got)
		}
	})
}

