//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// chimeE2E is the whole of Phase 37 through the real dispatcher with only Telegram and the provider faked:
// the group's owner works the private menu (conversations, the message log and the Speaking up page are real
// button presses), and the group is then driven by members' messages.
type chimeE2E struct {
	*chatEnv
	settings *settingsEnv
	owner    gotgbot.User
	menuMsg  int64
	replica  *ext.Dispatcher
}

// chimeE2EAnswer is the provider's scripted answer after a short think, as a real provider is never instant:
// the log watcher records a message just after the chime watcher queued its job, and a job that decides
// before that finds the trigger missing from the log and stays silent (the safe direction).
func chimeE2EAnswer(text string) func(context.Context, chatRequest) (chatAnswer, error) {
	return func(context.Context, chatRequest) (chatAnswer, error) {
		time.Sleep(40 * time.Millisecond)
		return chatAnswer{Text: text}, nil
	}
}

// chimeE2ESay is the provider's chime-in answer that speaks: the top score and one line.
func chimeE2ESay(line string) string { return fmt.Sprintf(`{"score":5,"say":%q}`, line) }

// tap presses the drawn button of the menu message that matches, as the owner.
func (e *chimeE2E) tap(t *testing.T, match func(map[string]string) bool, what string) {
	t.Helper()
	_, keyboard := e.settings.lastEdit(e.owner.Id, e.menuMsg)
	button, ok := settingsChatFind(t, keyboard, match)
	if !ok {
		t.Fatalf("the menu has no %s button: %+v", what, keyboard)
	}
	e.settings.pressRaw(settingsPrivateChat(e.owner), e.owner, e.menuMsg, button.CallbackData)
}

func (e *chimeE2E) tapMarked(t *testing.T, key string) {
	t.Helper()
	_, keyboard := e.settings.lastEdit(e.owner.Id, e.menuMsg)
	button, ok := settingsButtonByMarker(keyboard, key)
	if !ok {
		t.Fatalf("the menu has no %s button: %+v", key, keyboard)
	}
	e.settings.pressRaw(settingsPrivateChat(e.owner), e.owner, e.menuMsg, button.CallbackData)
}

// press sends one control press with the fields typed out (an absolute target, as a stale screen would send).
func (e *chimeE2E) press(kv ...string) {
	e.settings.pressPrivate(e.owner, e.menuMsg, e.settings.privateFields(e.chatID, kv...))
}

// deliver runs one message through a dispatcher and waits for the jobs it started.
func (e *chimeE2E) deliver(t *testing.T, d *ext.Dispatcher, msg *gotgbot.Message) {
	t.Helper()
	id := atomic.AddInt64(&e.nextUpdate, 1)
	if err := d.ProcessUpdate(e.bot, &gotgbot.Update{UpdateId: id, Message: msg}, nil); err != nil {
		t.Fatalf("ProcessUpdate: %v", err)
	}
	chatJobs.wait()
}

// settle waits for every question timer of the process and for the job each one started.
func (e *chimeE2E) settle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for chimeQuestionPending.Load() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d question timers are still pending", chimeQuestionPending.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
	// The timer frees its pending count just before its job joins StopChat's counter.
	time.Sleep(20 * time.Millisecond)
	chatJobs.wait()
}

// later lets the cooldowns of the group run out, as an hour does.
func (e *chimeE2E) later() { e.mr.FastForward(time.Hour) }

func (e *chimeE2E) dayCount(t *testing.T) string {
	t.Helper()
	got, _ := e.mr.Get(presenceChimeDayKey(e.chatID, chimeDayOf(context.Background(), e.chatID)))
	return got
}

func (e *chimeE2E) wantPosted(t *testing.T, sends, calls int, what string) {
	t.Helper()
	if got := len(e.sends()); got != sends {
		t.Errorf("%s: the bot has posted %d lines (%q), want %d", what, got, e.sends(), sends)
	}
	if got := len(e.provider.calls()); got != calls {
		t.Errorf("%s: the provider has been asked %d times, want %d", what, got, calls)
	}
}

func TestChimeEndToEnd(t *testing.T) {
	const (
		questionText = "anyone know a good lift schedule?"
		memoSentinel = "MEMOSENTINEL likes the north lift"
	)
	withChatProviders(t, true, true, true)
	settings := settingsChatEnv(t)
	owner := settings.newOwner(settings.chat)
	settingsPresenceCleanup(t, settings.chat.Id)
	ctx := context.Background()

	// The owner turns conversations and the message log on from the private Conversations page.
	e := &chimeE2E{settings: settings, owner: owner}
	e.menuMsg = settingsChatOpenPrivate(t, settings, owner)
	e.chatEnv = &chatEnv{chatID: settings.chat.Id}
	e.tap(t, func(f map[string]string) bool { return f["a"] == "tg" && f["t"] == settingsChatControlSwitch }, "conversations toggle")
	e.tap(t, func(f map[string]string) bool { return f["a"] == settingsActChatYes }, "conversations Yes")
	e.tap(t, func(f map[string]string) bool { return f["a"] == "tg" && f["t"] == settingsChatControlLog }, "message log toggle")
	if got := settingsChatStored(t, settings.chat.Id); !got.Enabled || !got.LogEnabled {
		t.Fatalf("the page left conversations %v and the log %v, want both on", got.Enabled, got.LogEnabled)
	}

	// An admin turns chime-ins on through Presence, Personality and Speaking up: the dial twice (Off, Rare,
	// Sometimes) and the tone once, each press the button the page drew.
	e.tapMarked(t, "settings_btn_chat_presence")
	e.tapMarked(t, "settings_btn_pr_personality")
	e.tapMarked(t, "settings_btn_pf_speaking")
	dial := func(f map[string]string) bool { return f["t"] == settingsPresenceControlChime }
	e.tap(t, dial, "dial")
	e.tap(t, dial, "dial")
	e.tap(t, func(f map[string]string) bool { return f["t"] == settingsPresenceControlTone }, "tone")
	got := settingsPresenceStored(t, settings.chat.Id)
	if got.ChimeMode != presence.ChimeModeSometimes || got.Tone != presence.ToneWarm {
		t.Fatalf("the page stored dial %d and tone %d, want Sometimes and Warm", got.ChimeMode, got.Tone)
	}

	// The group, its members and the bot's side. The memory switch is on and Alice has a note, so that where a
	// note reaches a request (the speaker's own, in the user text alone, since Phase 46) could not go unseen.
	env := newChatEnvFor(t, settings.chat.Id)
	withChimeRuntime(t)
	e.chatEnv = env
	e.replica = ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadChat(e.replica)
	start := time.Now()
	chatSwap(t, &chimeNow, func() time.Time { return start })
	alice := env.member("Alice")
	// This test counts the provider's calls per chime-in: the memory writer a posted chime-in feeds (MEM-03) has its
	// own tests (TestChimeMemoriesHook), so its lane is switched to a no-op here.
	chatSwap(t, &chatMemoryProcess, func(chatMemoryTask) {})
	if err := chatconv.SetMemoriesEnabled(ctx, env.chatID, true, 1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = membermem.DeleteChat(context.Background(), env.chatID) })
	if _, err := membermem.Replace(ctx, env.chatID, alice.Id, []string{memoSentinel}); err != nil {
		t.Fatal(err)
	}

	var botLine string
	t.Run("an unanswered question gets one line, framed by the tone and carrying the asker's notes in the user text alone", func(t *testing.T) {
		chatSwap(t, &chatReactRoll, func(int) bool { return false })
		chatSwap(t, &chimeQuestionWait, 150*time.Millisecond)
		env.provider.script(chimeE2EAnswer(chimeSayGood))
		question := env.message(alice, questionText)
		e.deliver(t, env.dispatcher, question)
		e.wantPosted(t, 0, 0, "right after the question")
		e.settle(t)
		e.wantPosted(t, 1, 1, "after the wait")
		botLine = env.sends()[0]
		if botLine != chimeSayGoodText {
			t.Errorf("the line = %q, want the scripted %q", botLine, chimeSayGoodText)
		}
		if reply := chatReplyTo(t, env.lastSend()); reply.MessageId != question.MessageId || reply.AllowSendingWithoutReply {
			t.Errorf("the line replies to %d (without-reply %v), want the question %d with a required target", reply.MessageId, reply.AllowSendingWithoutReply, question.MessageId)
		}
		request := env.provider.calls()[0]
		if !strings.Contains(request.Dynamic, chatprompt.ToneLine(presence.ToneWarm)) || !strings.Contains(request.Dynamic, "unprompted chance to speak up") {
			t.Errorf("the request lacks the warm tone line or the chime-in instruction:\n%s", request.Dynamic)
		}
		if !strings.Contains(request.User, questionText) {
			t.Errorf("the request lacks the question:\n%s", request.User)
		}
		// MEM-01 (Phase 46): the asker's own notes reach the chime-in request, in the user text and nowhere
		// the provider caches.
		if !strings.Contains(request.User, memoSentinel) {
			t.Errorf("the asker's note did not reach the chime-in request's user part:\n%s", request.User)
		}
		for name, part := range map[string]string{"static": request.Static, "dynamic": request.Dynamic} {
			if strings.Contains(part, memoSentinel) {
				t.Errorf("a member note reached the chime-in request's cached %s part", name)
			}
		}
		if e.dayCount(t) != "1" {
			t.Errorf("the day counter = %q, want 1", e.dayCount(t))
		}
	})

	t.Run("a member who replies to the bot's line gets a normal conversation reply", func(t *testing.T) {
		env.provider.script(chatAnswerText("Level four. The east one is closed."))
		reply := env.message(alice, "which level was it?")
		reply.ReplyToMessage = &gotgbot.Message{MessageId: chimeSentMessageID, Date: 1, Chat: reply.Chat, From: &env.bot.User, Text: botLine}
		e.deliver(t, env.dispatcher, reply)
		e.wantPosted(t, 2, 2, "after the reply")
		if got := env.sends()[1]; got != "Level four. The east one is closed." {
			t.Errorf("the answer = %q", got)
		}
		if posted := chatReplyTo(t, env.lastSend()); posted.MessageId != reply.MessageId {
			t.Errorf("the answer replies to %d, want %d", posted.MessageId, reply.MessageId)
		}
		request := env.provider.calls()[1]
		if strings.Contains(request.Dynamic, "unprompted chance to speak up") {
			t.Errorf("a reply to the bot was handled as a chime-in:\n%s", request.Dynamic)
		}
		if !strings.Contains(request.User, "MEMOSENTINEL") {
			t.Errorf("the conversation request carries no note, so the chime-in check proved nothing:\n%s", request.User)
		}
	})

	t.Run("the dial switched Off after the question posts nothing and holds no cooldown", func(t *testing.T) {
		e.later()
		chatSwap(t, &chatReactRoll, func(int) bool { return false })
		chatSwap(t, &chimeQuestionWait, 600*time.Millisecond)
		env.provider.script(chimeE2EAnswer(chimeSayGood))
		e.deliver(t, env.dispatcher, env.message(env.member("Carol"), questionText))
		e.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlChime, "v", "0")
		if got := settingsPresenceStored(t, env.chatID).ChimeMode; got != presence.ChimeModeOff {
			t.Fatalf("the press left the dial at %d, want Off", got)
		}
		e.settle(t)
		e.wantPosted(t, 2, 2, "with the dial Off")
		if env.mr.Exists(presenceChimeChatCooldownKey(env.chatID)) {
			t.Error("a question dropped for the dial left the chat cooldown behind")
		}
		e.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlChime, "v", "2")
		if got := settingsPresenceStored(t, env.chatID).ChimeMode; got != presence.ChimeModeSometimes {
			t.Fatalf("the press left the dial at %d, want Sometimes again", got)
		}
		env.provider.mu.Lock()
		env.provider.steps = nil
		env.provider.mu.Unlock()
	})

	t.Run("the message log switched off after the question posts nothing", func(t *testing.T) {
		e.later()
		chatSwap(t, &chatReactRoll, func(int) bool { return false })
		chatSwap(t, &chimeQuestionWait, 600*time.Millisecond)
		env.provider.script(chimeE2EAnswer(chimeSayGood))
		e.deliver(t, env.dispatcher, env.message(env.member("Dave"), questionText))
		e.press("a", "tg", "p", settingsPageChat, "t", settingsChatControlLog, "v", "0")
		if settingsChatStored(t, env.chatID).LogEnabled {
			t.Fatal("the press left the message log on")
		}
		e.settle(t)
		e.wantPosted(t, 2, 2, "with the log off")
		if env.mr.Exists(presenceChimeChatCooldownKey(env.chatID)) {
			t.Error("a question dropped for the log left the chat cooldown behind")
		}
		e.tap(t, func(f map[string]string) bool { return f["a"] == "tg" && f["t"] == settingsChatControlLog }, "message log toggle")
		if !settingsChatStored(t, env.chatID).LogEnabled {
			t.Fatal("the toggle did not turn the message log back on")
		}
		env.provider.mu.Lock()
		env.provider.steps = nil
		env.provider.mu.Unlock()
	})

	t.Run("a second replica never posts a second line", func(t *testing.T) {
		e.later()
		chatSwap(t, &chatReactRoll, func(int) bool { return true })
		env.provider.script(chimeE2EAnswer(chimeE2ESay("The north lift is quicker.")), chimeE2EAnswer(chimeE2ESay("The south lift is quicker.")))
		e.deliver(t, env.dispatcher, env.message(env.member("Erin"), "the lift schedule changed again today"))
		e.wantPosted(t, 3, 3, "after the first replica's line")
		e.deliver(t, e.replica, env.message(env.member("Frank"), "the stairs are closed for painting"))
		e.wantPosted(t, 3, 3, "after the second replica's message")

		e.later()
		sends, calls := len(env.sends()), len(env.provider.calls())
		env.provider.script(chimeE2EAnswer(chimeE2ESay("A line.")), chimeE2EAnswer(chimeE2ESay("Another line.")))
		first, second := env.message(env.member("Gina"), "the gate code changed this morning"), env.message(env.member("Hugo"), "the cafeteria opens early today")
		var wg sync.WaitGroup
		for d, msg := range map[*ext.Dispatcher]*gotgbot.Message{env.dispatcher: first, e.replica: second} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				id := atomic.AddInt64(&env.nextUpdate, 1)
				if err := d.ProcessUpdate(env.bot, &gotgbot.Update{UpdateId: id, Message: msg}, nil); err != nil {
					t.Errorf("ProcessUpdate: %v", err)
				}
			}()
		}
		wg.Wait()
		chatJobs.wait()
		if got := len(env.sends()) - sends; got > 1 {
			t.Errorf("two replicas posted %d lines for two messages in one cooldown", got)
		}
		if got := len(env.provider.calls()) - calls; got > 1 {
			t.Errorf("two replicas asked the provider %d times for two messages in one cooldown", got)
		}
	})

	t.Run("a flood of ordinary messages posts one line, and the daily cap holds once it is reached", func(t *testing.T) {
		e.later()
		profile := chimeProfiles[presence.ChimeModeSometimes]
		key := presenceChimeDayKey(env.chatID, chimeDayOf(ctx, env.chatID))
		if err := env.mr.Set(key, strconv.Itoa(profile.dailyCap-1)); err != nil {
			t.Fatal(err)
		}
		env.mr.SetTTL(key, 48*time.Hour)
		env.provider.mu.Lock()
		env.provider.steps = nil
		env.provider.mu.Unlock()
		env.provider.script(chimeE2EAnswer(chimeSayGood))
		sends, calls := len(env.sends()), len(env.provider.calls())
		for i := 0; i < 12; i++ {
			e.deliver(t, env.dispatcher, env.message(env.member(fmt.Sprintf("Flood%d", i)), fmt.Sprintf("the lift schedule changed again, report %d", i)))
		}
		if got := len(env.sends()) - sends; got != 1 {
			t.Errorf("12 ordinary messages in one cooldown made %d lines, want 1", got)
		}
		if got := len(env.provider.calls()) - calls; got != 1 {
			t.Errorf("12 ordinary messages in one cooldown made %d provider calls, want 1", got)
		}
		if got := e.dayCount(t); got != strconv.Itoa(profile.dailyCap) {
			t.Errorf("the day counter = %q, want the cap %d", got, profile.dailyCap)
		}

		e.later()
		sends, calls = len(env.sends()), len(env.provider.calls())
		for i := 0; i < 8; i++ {
			e.deliver(t, env.dispatcher, env.message(env.member(fmt.Sprintf("After%d", i)), fmt.Sprintf("the stairs are open again, report %d", i)))
		}
		if got := len(env.sends()) - sends; got != 0 {
			t.Errorf("the bot posted %d lines past the daily cap", got)
		}
		if got := len(env.provider.calls()) - calls; got != 0 {
			t.Errorf("the provider was asked %d times past the daily cap", got)
		}
		if got := e.dayCount(t); got != strconv.Itoa(profile.dailyCap) {
			t.Errorf("the day counter moved to %q past the cap", got)
		}
	})
}
