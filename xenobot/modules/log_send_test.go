//go:build testtools

package modules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

// newLogSite is a Ukrainian group with a linked log channel, a Redis of its own and a stopped clock
// for the posts and the counters.
func newLogSite(t *testing.T) *modLogSite {
	t.Helper()
	s := newModLogSite(t)
	mreqSwap(t, &logNow, func() time.Time { return s.now })
	if err := lang.ChangeGroupLanguage(s.chat.Id, "uk"); err != nil {
		t.Fatal(err)
	}
	resetLogLocal(t)
	return s
}

func resetLogLocal(t *testing.T) {
	t.Helper()
	reset := func() {
		logLocal.Lock()
		defer logLocal.Unlock()
		logLocal.groups = nil
	}
	reset()
	t.Cleanup(reset)
}

func logTestPost(logView) logPost { return logPost{Icon: "➕", Tag: "JOIN"} }

// send makes one event and waits for it, so the posts of a test are in the order of its events.
func (s *modLogSite) send(category, kind string) {
	logEvent(s.bot, &s.chat, category, kind, logTestPost)
	raidPosts.wait()
}

func TestLogAction(t *testing.T) {
	t.Run("posts to the channel with no reply, keyboard or preview", func(t *testing.T) {
		s := newLogSite(t)
		built := 0
		logAction(s.bot, &s.chat, logchannels.CategoryAdmin, func(logView) logPost {
			built++
			return logPost{Icon: "🔨", Tag: "BAN", IDs: []int64{9}}
		})
		calls := s.client.callsFor("sendMessage")
		if built != 1 || len(calls) != 1 {
			t.Fatalf("built = %d, calls = %d", built, len(calls))
		}
		params := calls[0].Params
		want := "🔨 #BAN\n" + fmt.Sprintf("<b>• Група:</b> %s [<code>%d</code>]\n", s.chat.Title, s.chat.Id) +
			"<b>• Дата:</b> 21.12.26, 14:00\n#id9"
		if fmt.Sprint(params["chat_id"]) != strconv.FormatInt(s.channel, 10) || params["text"] != want ||
			params["parse_mode"] != "HTML" || params["reply_parameters"] != nil || params["reply_markup"] != nil {
			t.Fatalf("params = %#v, want text %q", params, want)
		}
		if got := fmt.Sprintf("%+v", params["link_preview_options"]); !strings.Contains(got, "IsDisabled:true") {
			t.Fatalf("link_preview_options = %s", got)
		}
	})

	t.Run("a category off, a private chat, a channel and no chat post nothing", func(t *testing.T) {
		s := newLogSite(t)
		if err := logchannels.SetCategory(s.chat.Id, logchannels.CategoryAdmin, false); err != nil {
			t.Fatal(err)
		}
		built := func(logView) logPost { t.Error("build ran"); return logPost{} }
		private := gotgbot.Chat{Id: s.chat.Id, Type: "private"}
		channel := gotgbot.Chat{Id: s.chat.Id, Type: "channel"}
		for _, chat := range []*gotgbot.Chat{&s.chat, &private, &channel, nil} {
			logAction(s.bot, chat, logchannels.CategoryAdmin, built)
			logEvent(s.bot, chat, logchannels.CategoryAdmin, logKindJoin, built)
		}
		logAction(nil, &s.chat, logchannels.CategorySettings, built)
		if calls := s.client.callsFor("sendMessage"); len(calls) != 0 {
			t.Fatalf("calls = %#v", calls)
		}
	})

	t.Run("a resolved target still takes the post after the link is gone", func(t *testing.T) {
		s := newLogSite(t)
		to, ok := logTargetOf(&s.chat, logchannels.CategorySettings)
		if !ok {
			t.Fatal("no target")
		}
		if err := logchannels.Unset(s.chat.Id); err != nil {
			t.Fatal(err)
		}
		logActionTo(s.bot, to, logTestPost)
		if posts := s.posts(); len(posts) != 1 || !strings.Contains(posts[0], "#JOIN") {
			t.Fatalf("posts = %q", posts)
		}
		logActionTo(s.bot, logTarget{}, logTestPost)
		if _, ok := logTargetOf(&s.chat, logchannels.CategorySettings); ok {
			t.Fatal("a target after unset")
		}
		if posts := s.posts(); len(posts) != 1 {
			t.Fatalf("posts = %q", posts)
		}
	})

	t.Run("the drain counts a post in flight", func(t *testing.T) {
		s := newLogSite(t)
		entered, release := make(chan struct{}), make(chan struct{})
		logAction(s.bot, &s.chat, logchannels.CategoryAdmin, func(v logView) logPost {
			close(entered)
			<-release
			return logTestPost(v)
		})
		<-entered
		select {
		case <-raidPosts.idleChan():
			t.Error("the post is not counted")
		default:
		}
		close(release)
		if posts := s.posts(); len(posts) != 1 {
			t.Fatalf("posts = %q", posts)
		}
	})

	t.Run("sent gets the message and its text", func(t *testing.T) {
		s := newLogSite(t)
		var id int64
		var text string
		logEventSent(s.bot, &s.chat, logchannels.CategoryUser, logKindJoin, logTestPost,
			func(_ context.Context, m *gotgbot.Message, t string) { id, text = m.MessageId, t })
		raidPosts.wait()
		if id != 9001 || !strings.HasPrefix(text, "➕ #JOIN\n") {
			t.Fatalf("sent = %d %q", id, text)
		}
	})
}

func TestLogEventCap(t *testing.T) {
	// flood sends 14 events: ten are posted, two joins and two deletions are counted.
	flood := func(s *modLogSite) {
		for range 10 {
			s.send(logchannels.CategoryUser, logKindJoin)
		}
		for _, kind := range []string{logKindJoin, logKindDelete, logKindDelete, logKindJoin} {
			s.send(logchannels.CategoryUser, kind)
		}
	}
	summary := func(s *modLogSite) string {
		return "📎 #ЩЕ\nЩе подій: 4 — видалень: 2, приєднань: 2\n" +
			fmt.Sprintf("<b>• Група:</b> %s [<code>%d</code>]\n", s.chat.Title, s.chat.Id) +
			"<b>• Дата:</b> " + s.now.In(chatClockOf(s.chat.Id)).Format("02.01.06, 15:04")
	}
	for name, withRedis := range map[string]bool{"with Redis": true, "without Redis": false} {
		t.Run(name, func(t *testing.T) {
			s := newLogSite(t)
			if !withRedis {
				mreqSwap(t, &modLogRedis, func() *redis.Client { return nil })
			}
			flood(s)
			if posts := s.posts(); len(posts) != 10 {
				t.Fatalf("posts = %d, want 10", len(posts))
			}
			s.now = s.now.Add(time.Minute)
			s.send(logchannels.CategoryUser, logKindJoin)
			s.send(logchannels.CategoryUser, logKindJoin)
			posts := s.posts()
			if len(posts) != 13 || posts[10] != summary(s) || !strings.Contains(posts[11], "#JOIN") {
				t.Fatalf("posts = %q, want %q then two joins", posts[10:], summary(s))
			}
		})

		t.Run(name+" the sweep flushes", func(t *testing.T) {
			s := newLogSite(t)
			if !withRedis {
				mreqSwap(t, &modLogRedis, func() *redis.Client { return nil })
			}
			flood(s)
			// Events have counters of their own, so an automatic action is still posted.
			recordModeration(s.bot, s.rule(5, "mute"))
			s.now = s.now.Add(time.Minute)
			modFlushLogSummaries(t.Context(), s.bot)
			modFlushLogSummaries(t.Context(), s.bot)
			posts := s.posts()
			if len(posts) != 12 || !strings.Contains(posts[10], "#MUTE\n") || !strings.Contains(posts[10], "#AUTO") || posts[11] != summary(s) {
				t.Fatalf("posts = %q", posts[10:])
			}
		})
	}

	t.Run("a channel with every category off takes no summary", func(t *testing.T) {
		s := newLogSite(t)
		flood(s)
		for _, category := range logchannels.AllCategories {
			if err := logchannels.SetCategory(s.chat.Id, category, false); err != nil {
				t.Fatal(err)
			}
		}
		s.now = s.now.Add(time.Minute)
		modFlushLogSummaries(t.Context(), s.bot)
		if posts := s.posts(); len(posts) != 10 {
			t.Fatalf("posts = %d", len(posts))
		}
	})

	t.Run("an event with no room for a goroutine is counted", func(t *testing.T) {
		s := newLogSite(t)
		free := fillLogSlots()
		logEvent(s.bot, &s.chat, logchannels.CategoryUser, logKindEdit, func(logView) logPost {
			t.Error("build ran")
			return logPost{}
		})
		free()
		modFlushLogSummaries(t.Context(), s.bot)
		if posts := s.posts(); len(posts) != 1 || !strings.Contains(posts[0], "Ще подій: 1 — редагувань: 1") {
			t.Fatalf("posts = %q", posts)
		}
	})
}

// fillLogSlots takes every place for an event in flight and returns what gives them back.
func fillLogSlots() func() {
	logSlots.Lock()
	defer logSlots.Unlock()
	logSlots.total += logInFlightMax
	return func() {
		logSlots.Lock()
		defer logSlots.Unlock()
		logSlots.total -= logInFlightMax
	}
}

// One group's posts, admin actions and events alike, leave room for another group's event.
func TestLogBusyGroupLeavesRoom(t *testing.T) {
	s := newLogSite(t)
	busy := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup"}
	hold := make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	defer release()
	for range logInFlightMax {
		raidPosts.start()
		logGo(func(context.Context) { <-hold })
	}
	var taken []*logSlot
	for {
		slot := logSlotTake(busy.Id)
		if slot == nil {
			break
		}
		taken = append(taken, slot)
	}
	if len(taken) != logInFlightChat {
		t.Errorf("one group took %d places, want %d", len(taken), logInFlightChat)
	}
	built := make(chan struct{})
	logEvent(s.bot, &s.chat, logchannels.CategoryUser, logKindEdit, func(v logView) logPost {
		close(built)
		return logTestPost(v)
	})
	select {
	case <-built:
	case <-time.After(5 * time.Second):
		t.Error("the other group's event was not posted")
	}
	// A post that waits out a limit gives its place in the process back, not its group's.
	for _, slot := range taken {
		slot.park()
	}
	if logSlotTake(busy.Id) != nil {
		t.Error("a parked post gave its group's place back")
	}
	for _, slot := range taken {
		slot.free()
	}
	release()
	raidPosts.wait()
	logSlots.Lock()
	defer logSlots.Unlock()
	if logSlots.total != 0 || len(logSlots.chats) != 0 {
		t.Errorf("places left taken: %d, %v", logSlots.total, logSlots.chats)
	}
}

// A flood of ordinary events never hides a change of the bot's rights or of the owner, which has
// a cap of its own.
func TestLogAuthorityHasItsOwnCap(t *testing.T) {
	for name, withRedis := range map[string]bool{"with Redis": true, "without Redis": false} {
		t.Run(name, func(t *testing.T) {
			s := newLogSite(t)
			if !withRedis {
				mreqSwap(t, &modLogRedis, func() *redis.Client { return nil })
			}
			for range logEventsPerMinute + 1 {
				s.send(logchannels.CategoryUser, logKindEdit)
			}
			free := fillLogSlots()
			update := &gotgbot.Update{MyChatMember: &gotgbot.ChatMemberUpdated{
				Chat: s.chat, From: logTestUser("Rogue"), Date: 5,
				OldChatMember: gotgbot.ChatMemberAdministrator{User: s.bot.User, CanDeleteMessages: true},
				NewChatMember: gotgbot.ChatMemberMember{User: s.bot.User},
			}}
			if err := logOnMyChatMember(s.bot, ext.NewContext(s.bot, update, nil)); err != ext.ContinueGroups {
				t.Fatal(err)
			}
			free()
			posts := s.posts()
			if len(posts) != logEventsPerMinute+1 || !strings.Contains(posts[logEventsPerMinute], "🤖") {
				t.Fatalf("posts = %d, last %q, want the change of the bot's rights after ten events", len(posts), posts[len(posts)-1])
			}
			for range logEventsPerMinute {
				s.send(logchannels.CategoryChat, logKindAuthority)
			}
			if posts := s.posts(); len(posts) != 2*logEventsPerMinute {
				t.Errorf("posts = %d, want the authority events capped at %d too", len(posts), logEventsPerMinute)
			}
		})
	}
}

func TestLogLocalBound(t *testing.T) {
	resetLogLocal(t)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	mreqSwap(t, &modLogNow, func() time.Time { return now })
	for i := range logLocalChatsMax {
		logLocalAdmit(int64(-1-i), logKindJoin)
	}
	if admit, _ := logLocalAdmit(-99999, logKindJoin); admit {
		t.Error("a new chat was admitted with the map full of this minute's chats")
	}
	now = now.Add(time.Minute)
	if admit, first := logLocalAdmit(-99999, logKindJoin); !admit || !first {
		t.Error("an old minute was not forgotten")
	}
	logLocal.Lock()
	defer logLocal.Unlock()
	if n := len(logLocal.groups); n > logLocalChatsMax {
		t.Errorf("groups = %d", n)
	}
}

func TestLogSendFailureWarnsWithIDsOnly(t *testing.T) {
	for name, sendErr := range map[string]error{
		"refused": errors.New("Bad Request: need administrator rights in the channel chat"),
		"failed":  errors.New("secret-telegram-text"),
	} {
		s := newLogSite(t)
		s.chat.Title = "Secret Title"
		s.client.errors["sendMessage"] = sendErr
		var buf bytes.Buffer
		previous := log.StandardLogger().Out
		log.SetOutput(&buf)
		logAction(s.bot, &s.chat, logchannels.CategoryAdmin, func(logView) logPost {
			return logPost{Icon: "🔨", Tag: "BAN", Lines: []logLine{{"log_l_who", "Secret Name"}}}
		})
		raidPosts.wait()
		log.SetOutput(previous)
		out := buf.String()
		if strings.Count(out, `"level":"warning"`) != 1 || !strings.Contains(out, "[LogChannel] a post of chat "+
			strconv.FormatInt(s.chat.Id, 10)+" failed: ") || strings.Contains(out, "secret-telegram-text") ||
			strings.Contains(out, "Secret") {
			t.Errorf("%s: log = %q", name, out)
		}
	}
}

func TestLogEventKindsHaveWords(t *testing.T) {
	withRealLocales(t)
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		v := logTestView(t, code)
		for _, kind := range logEventKinds {
			if got := logWord(v.Tr, "log_n_"+kind, nil); got == "" {
				t.Errorf("%s: no words for %s", code, kind)
			}
		}
	}
}

// scriptedSends answers each send with the next error, then succeeds.
type scriptedSends struct {
	*moduleBotClient
	mu       sync.Mutex
	errs     []error
	attempts int
}

func (c *scriptedSends) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	if method == "sendMessage" {
		c.mu.Lock()
		c.attempts++
		var err error
		if len(c.errs) > 0 {
			err, c.errs = c.errs[0], c.errs[1:]
		}
		c.mu.Unlock()
		if err != nil {
			return nil, err
		}
	}
	return c.moduleBotClient.RequestWithContext(ctx, token, method, params, opts)
}

func TestLogSendRateLimit(t *testing.T) {
	limited := func(seconds int64) error {
		return &gotgbot.TelegramError{
			Method: "sendMessage", Code: 429, Description: "Too Many Requests",
			ResponseParams: &gotgbot.ResponseParameters{RetryAfter: seconds},
		}
	}
	for name, tc := range map[string]struct {
		errs                   []error
		attempts, posts, warns int
		waits                  []time.Duration
	}{
		"a short wait is waited out":   {[]error{limited(1)}, 2, 1, 0, []time.Duration{time.Second}},
		"a wrapped one too":            {[]error{fmt.Errorf("x: %w", limited(30))}, 2, 1, 0, []time.Duration{30 * time.Second}},
		"only once":                    {[]error{limited(1), limited(1)}, 2, 0, 1, []time.Duration{time.Second}},
		"a long wait is not":           {[]error{limited(300)}, 1, 0, 1, nil},
		"nothing else is tried again":  {[]error{&gotgbot.TelegramError{Code: 400, Description: "Bad Request"}}, 1, 0, 1, nil},
		"nor a 429 that names no wait": {[]error{limited(0)}, 1, 0, 1, nil},
	} {
		t.Run(name, func(t *testing.T) {
			s := newLogSite(t)
			client := &scriptedSends{moduleBotClient: s.client, errs: tc.errs}
			s.bot.BotClient = client
			var waits []time.Duration
			mreqSwap(t, &logRetryWait, func(_ context.Context, d time.Duration) error {
				waits = append(waits, d)
				return nil
			})
			var buf bytes.Buffer
			previous := log.StandardLogger().Out
			log.SetOutput(&buf)
			logAction(s.bot, &s.chat, logchannels.CategoryAdmin, logTestPost)
			raidPosts.wait()
			log.SetOutput(previous)
			warns := strings.Count(buf.String(), `"level":"warning"`)
			if client.attempts != tc.attempts || len(s.posts()) != tc.posts || warns != tc.warns || !slices.Equal(waits, tc.waits) {
				t.Errorf("attempts = %d, posts = %d, warns = %d, waits = %v, want %d, %d, %d, %v",
					client.attempts, len(s.posts()), warns, waits, tc.attempts, tc.posts, tc.warns, tc.waits)
			}
		})
	}

	t.Run("the wait ends with the context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		start := time.Now()
		if err := logRetryWait(ctx, time.Hour); !errors.Is(err, context.Canceled) || time.Since(start) > time.Minute {
			t.Errorf("wait = %v after %v", err, time.Since(start))
		}
	})

	t.Run("no wait that outlives the context", func(t *testing.T) {
		s := newLogSite(t)
		client := &scriptedSends{moduleBotClient: s.client, errs: []error{limited(20)}}
		s.bot.BotClient = client
		mreqSwap(t, &logRetryWait, func(context.Context, time.Duration) error {
			t.Error("waited")
			return nil
		})
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		logDeliver(ctx, s.bot, &s.chat, s.channel, s.now, logTestPost)
		if client.attempts != 1 {
			t.Errorf("attempts = %d", client.attempts)
		}
	})
}

func TestLogCountSkippedNeedsAChannel(t *testing.T) {
	defer raidPosts.wait()
	// fullPool sends one event with no room left for its goroutine.
	fullPool := func(s *modLogSite) {
		free := fillLogSlots()
		defer free()
		logEvent(s.bot, &s.chat, logchannels.CategoryUser, logKindEdit, logTestPost)
	}
	for name, unlink := range map[string]func(*modLogSite) error{
		"no channel": func(s *modLogSite) error { return logchannels.Unset(s.chat.Id) },
		"category off": func(s *modLogSite) error {
			return logchannels.SetCategory(s.chat.Id, logchannels.CategoryUser, false)
		},
	} {
		for redisName, withRedis := range map[string]bool{"with Redis": true, "without Redis": false} {
			t.Run(name+" "+redisName, func(t *testing.T) {
				defer raidPosts.wait()
				s := newLogSite(t)
				if !withRedis {
					mreqSwap(t, &modLogRedis, func() *redis.Client { return nil })
				}
				if err := unlink(s); err != nil {
					t.Fatal(err)
				}
				fullPool(s)
				if keys := strings.Join(s.mr.Keys(), " "); strings.Contains(keys, "logskip") {
					t.Errorf("keys = %s", keys)
				}
				logLocal.Lock()
				defer logLocal.Unlock()
				if len(logLocal.groups) != 0 {
					t.Errorf("counted in the process: %d groups", len(logLocal.groups))
				}
			})
		}
	}
}
