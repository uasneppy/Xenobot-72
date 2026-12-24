//go:build testtools

package modules

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// aispamNotifyBreaker sends the group's notice in the words it had before it told how long the pause can last.
// goldenScreenAISpamBreaker, which is never re-recorded, holds the request and the queue row through it.
func aispamNotifyBreaker(b *gotgbot.Bot, chatID int64, language string) {
	aispamNotifyGroup(b, chatID, language, "aispam_breaker_notice")
}

// outageEnv is the corrections environment with a provider that answers with status, a clock the
// pauses read and a bot owner.
type outageEnv struct {
	*correctEnv
	status  atomic.Int64 // 200 judges the message as fine
	asks    atomic.Int64
	advance func(time.Duration)
	owner   int64
}

func newOutageEnv(t *testing.T) *outageEnv {
	t.Helper()
	e := &outageEnv{correctEnv: newCorrectEnv(t), owner: uniqueLinkOwnerID()}
	clock := movableClock(t)
	e.advance = func(d time.Duration) {
		clock(d)
		e.redis.FastForward(d)
	}
	withAISpamJevServer(t, func(w http.ResponseWriter, _ *http.Request) {
		e.asks.Add(1)
		if status := int(e.status.Load()); status != http.StatusOK {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(status)
			return
		}
		_, _ = fmt.Fprint(w, aispamDecisionBody(0.1, "none"))
	})
	previous := config.AppConfig.OwnerId
	config.AppConfig.OwnerId = e.owner
	if err := lang.ChangeUserLanguage(e.owner, "en"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		config.AppConfig.OwnerId = previous
		db.DB.Where("user_id = ?", e.owner).Delete(&models.User{})
	})
	return e
}

// messages has the member post n messages the provider answers with status.
func (e *outageEnv) messages(t *testing.T, n, status int) {
	t.Helper()
	e.status.Store(int64(status))
	for i := range n {
		e.post(t, gotgbot.Message{Text: fmt.Sprintf("an ordinary message of the day, number %d", i)}, false)
	}
}

func (e *outageEnv) texts(chatID int64) (out []string) {
	for _, call := range e.callsTo("sendMessage", chatID) {
		out = append(out, fmt.Sprint(call.Params["text"]))
	}
	return out
}

func (e *outageEnv) want(t *testing.T, step string, where int64, parts ...string) {
	t.Helper()
	got := e.texts(where)
	ok := len(got) == len(parts)
	for i := range parts {
		ok = ok && strings.Contains(got[i], parts[i])
	}
	if !ok {
		t.Fatalf("%s: posts = %q, want %q", step, got, parts)
	}
}

// The icons mark the two posts in every language; the tags after them are translated.
const (
	outagePaused = "⏸ #"
	outageBack   = "▶️ #"
)

// TestAISpamOutageInLogChannel: an outage is one post in the log channel however many pauses it has, and
// one more when a check works again.
func TestAISpamOutageInLogChannel(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mode     aispam.Mode
		withoutR bool
	}{{"on", aispam.ModeOn, false}, {"practice", aispam.ModePractice, false}, {"no redis", aispam.ModeOn, true}} {
		t.Run(tc.name, func(t *testing.T) {
			e := newOutageEnv(t)
			e.mode(t, tc.mode)
			if tc.withoutR {
				mreqSwap(t, &modRedisClient, func() *redis.Client { return nil })
			}
			e.messages(t, aispamBreakerFailures-1, 500)
			e.want(t, "four failures", e.channel)
			e.messages(t, 1, 500)
			e.want(t, "the fifth", e.channel, outagePaused)
			for range 3 {
				e.advance(aispamBreakerCooldown + time.Second)
				e.messages(t, aispamBreakerFailures+2, 500)
			}
			e.want(t, "three pauses later", e.channel, outagePaused)
			e.advance(aispamBreakerCooldown + time.Second)
			e.messages(t, 3, http.StatusOK)
			e.want(t, "working again", e.channel, outagePaused, outageBack)
			e.messages(t, aispamBreakerFailures, 500)
			e.want(t, "a new outage", e.channel, outagePaused, outageBack, outagePaused)
			e.want(t, "the group", e.chat.Id)
			e.want(t, "the owner of the bot", e.owner)
		})
	}
}

// TestAISpamOutageInGroup: with no log channel for it the group hears of an outage once in 24 hours, and
// a practice never says anything there.
func TestAISpamOutageInGroup(t *testing.T) {
	e := newOutageEnv(t)
	if err := logchannels.SetCategory(e.chat.Id, logchannels.CategoryAutomated, false); err != nil {
		t.Fatal(err)
	}
	const notice = "New messages are not checked until it answers again"
	for range 3 {
		e.messages(t, aispamBreakerFailures, 500)
		e.advance(aispamBreakerCooldown + time.Second)
	}
	e.want(t, "three pauses", e.chat.Id, notice)
	e.messages(t, 1, http.StatusOK)
	e.messages(t, aispamBreakerFailures, 500)
	e.want(t, "a second outage the same day", e.chat.Id, notice)
	e.advance(aispamBreakerCooldown + time.Second)
	e.messages(t, 1, http.StatusOK)
	e.advance(24 * time.Hour)
	e.messages(t, aispamBreakerFailures, 500)
	e.want(t, "a day later", e.chat.Id, notice, notice)
	e.want(t, "the log channel", e.channel)
	// An outage can last for days and its end is told nowhere: neither is promised.
	for _, untrue := range []string{"few minutes", "I will post here"} {
		if text := e.texts(e.chat.Id)[0]; strings.Contains(text, untrue) {
			t.Errorf("the group reads %q", text)
		}
	}
}

// TestAISpamKeyRejected: a key the provider refuses is asked with once, pauses every group, is told to
// each group once and to the owner of the bot once, until a check works again.
func TestAISpamKeyRejected(t *testing.T) {
	for _, status := range []int{401, 402} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			e := newOutageEnv(t)
			first, firstLog := e.chat, e.channel
			second, secondLog := e.secondGroup(t)

			e.messages(t, 2, status)
			e.chat = second
			e.messages(t, 2, status)
			if got := e.asks.Load(); got != 1 {
				t.Fatalf("the provider was asked %d times, want once for every group", got)
			}
			e.want(t, "first group", firstLog, outagePaused)
			e.want(t, "second group", secondLog, outagePaused)
			e.want(t, "the owner", e.owner, fmt.Sprint(status))
			if text := e.texts(e.owner)[0]; strings.Contains(text, first.Title) || strings.Contains(text, fmt.Sprint(first.Id)) {
				t.Errorf("the owner's message names a group: %q", text)
			}

			e.advance(aispamKeyPause + time.Second)
			e.messages(t, 1, status)
			if got := e.asks.Load(); got != 2 {
				t.Fatalf("after the pause the provider was asked %d times in all, want 2", got)
			}
			e.want(t, "the owner, same outage", e.owner, fmt.Sprint(status))

			e.advance(aispamKeyPause + time.Second)
			e.messages(t, 1, http.StatusOK)
			e.want(t, "second group back", secondLog, outagePaused, outageBack)
			e.messages(t, 1, status)
			e.want(t, "the owner, a new outage", e.owner, fmt.Sprint(status), fmt.Sprint(status))
			e.want(t, "no group chat", first.Id)
			e.want(t, "no group chat", second.Id)
		})
	}
}

// secondGroup is another group with the filter on and a log channel of its own.
func (e *outageEnv) secondGroup(t *testing.T) (gotgbot.Chat, int64) {
	t.Helper()
	chat, logChannel := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Second"}, uniqueModuleChatID()
	if err := aispam.SetAISpamEnabled(chat.Id, true); err != nil {
		t.Fatal(err)
	}
	if err := logchannels.Set(chat.Id, chat.Title, logChannel); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, model := range []any{&models.AISpamSettings{}, &models.LogChannel{}, &models.ChatModRecord{}} {
			db.DB.Where("chat_id = ?", chat.Id).Delete(model)
		}
	})
	return chat, logChannel
}

// TestAISpamForbidden: a 403 can be about one message, so it is an ordinary failure of its group and no
// other group is paused. The owner of the bot hears of it when it pauses the group, once per outage and
// once a day at most.
func TestAISpamForbidden(t *testing.T) {
	e := newOutageEnv(t)
	first, firstLog := e.chat, e.channel
	second, secondLog := e.secondGroup(t)

	e.messages(t, aispamBreakerFailures-1, http.StatusForbidden)
	e.want(t, "four refusals", firstLog)
	e.want(t, "the owner, four refusals", e.owner)
	e.messages(t, 1, http.StatusForbidden)
	e.want(t, "the fifth", firstLog, outagePaused)
	e.want(t, "the owner, the fifth", e.owner, "403")
	if text := e.texts(e.owner)[0]; strings.Contains(text, first.Title) || strings.Contains(text, fmt.Sprint(first.Id)) {
		t.Errorf("the owner's message names a group: %q", text)
	}

	asked := e.asks.Load()
	e.chat = second
	e.messages(t, 2, http.StatusOK)
	if got := e.asks.Load() - asked; got != 2 {
		t.Errorf("another group was checked %d times, want 2", got)
	}
	e.want(t, "second group", secondLog)

	e.chat = first
	e.advance(24*time.Hour + time.Second)
	e.messages(t, aispamBreakerFailures, http.StatusForbidden)
	e.want(t, "the owner, the same outage a day later", e.owner, "403")
	e.advance(aispamBreakerCooldown + time.Second)
	e.messages(t, 1, http.StatusOK)
	e.messages(t, aispamBreakerFailures, http.StatusForbidden)
	e.want(t, "the owner, a new outage", e.owner, "403", "403")
	e.advance(aispamBreakerCooldown + time.Second)
	e.messages(t, 1, http.StatusOK)
	e.messages(t, aispamBreakerFailures, http.StatusForbidden)
	e.want(t, "the owner, a third outage the same day", e.owner, "403", "403")
	e.want(t, "no group chat", first.Id)
}

// TestAISpamOutageLateSuccess: an answer to a request sent before the key was refused, or before the pause
// began, does not end the outage, so nobody is told of it twice.
func TestAISpamOutageLateSuccess(t *testing.T) {
	for status, failures := range map[int]int{http.StatusUnauthorized: 1, http.StatusInternalServerError: aispamBreakerFailures} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			e := newOutageEnv(t)
			started, release := make(chan struct{}), make(chan struct{})
			withAISpamJevServer(t, func(w http.ResponseWriter, _ *http.Request) {
				if e.asks.Add(1) == 1 {
					close(started)
					<-release
					_, _ = fmt.Fprint(w, aispamDecisionBody(0.1, "none"))
					return
				}
				w.Header().Set("Retry-After", "30")
				w.WriteHeader(status)
			})
			send := func(n int) {
				e.nextID++
				update := aispamMessageUpdate(e.chat, e.member, e.nextID, fmt.Sprintf("an ordinary message of the day, number %d", n))
				update.Message.Date = time.Now().Unix()
				aispamProcessRawUpdate(t, e.dispatcher, e.bot, update)
			}
			send(0)
			<-started
			for i := range failures {
				send(i + 1)
			}
			for deadline := time.Now().Add(10 * time.Second); !aispamBreakerPaused(e.chat.Id); time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the checks were never paused")
				}
			}
			close(release)
			waitAISpamChecks()
			send(100)
			waitAISpamChecks()
			e.want(t, "after the late answer", e.channel, outagePaused)
			if status == http.StatusUnauthorized {
				e.want(t, "the owner of the bot", e.owner, fmt.Sprint(status))
			}
			if !aispamBreakerPaused(e.chat.Id) {
				t.Error("the late answer ended the pause")
			}
		})
	}
}

// TestRaidAITextKeyRejected: the raid check shares the key, so a refusal it meets pauses every group, and
// a 403 only its own group after the usual failures. Either reaches the owner of the bot, and the group
// hears nothing.
func TestRaidAITextKeyRejected(t *testing.T) {
	for status, asked := range map[int]int64{http.StatusPaymentRequired: 1, http.StatusForbidden: aispamBreakerFailures} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			env := newRaidAIEnv(t)
			resetAISpamRuntime()
			t.Cleanup(resetAISpamRuntime)
			owner, previous := uniqueLinkOwnerID(), config.AppConfig.OwnerId
			config.AppConfig.OwnerId = owner
			t.Cleanup(func() { config.AppConfig.OwnerId = previous })
			var asks atomic.Int64
			withAISpamJevServer(t, func(w http.ResponseWriter, _ *http.Request) {
				asks.Add(1)
				w.WriteHeader(status)
			})
			for _, member := range env.newMembers(aispamBreakerFailures+2, time.Hour) {
				env.sendText(member, spamLink)
				env.settleAI()
			}
			if got := asks.Load(); got != asked || !aispamBreakerPaused(env.chat.Id) {
				t.Errorf("requests = %d, want %d and the group paused", got, asked)
			}
			if got, want := aispamBreakerPaused(uniqueModuleChatID()), status == http.StatusPaymentRequired; got != want {
				t.Errorf("another group paused = %v, want %v", got, want)
			}
			sends := env.fake.callsFor("sendMessage")
			if len(sends) != 1 || fmt.Sprint(sends[0].Params["chat_id"]) != fmt.Sprint(owner) {
				t.Errorf("sends = %+v, want one, to the owner of the bot", sends)
			}
		})
	}
}
