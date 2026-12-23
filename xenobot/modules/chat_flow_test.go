//go:build testtools

package modules

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

func newChatFlowEnv(t *testing.T) *chatEnv {
	t.Helper()
	env := newChatEnv(t)
	presenceCleanup(t, env.chatID)
	chatSwap(t, &chatCooldown, time.Millisecond)
	chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return nil })
	chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, nil })
	if err := presence.SetActiveFloor(context.Background(), env.chatID, true, 1); err != nil {
		t.Fatalf("SetActiveFloor: %v", err)
	}
	return env
}

func TestChatFlowActiveFloorLifecycle(t *testing.T) {
	t.Run("disabled ActiveFloor never opens floor and chime-in never opens floor", func(t *testing.T) {
		env := newChatEnv(t)
		presenceCleanup(t, env.chatID)
		chatLogTurnOn(t, env)
		withChimeRuntime(t)
		alice := env.member("Alice")

		// ActiveFloor is false: addressed reply does not open floor.
		env.deliver(env.mention(alice, "status?"))
		if env.mr.Exists(presenceActiveFloorKey(env.chatID, 0)) {
			t.Fatal("floor opened while ActiveFloor is false")
		}

		// Turn ActiveFloor on and run a chime-in: chime-ins must never open floor.
		if err := presence.SetActiveFloor(context.Background(), env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		if err := presence.SetChimeMode(context.Background(), env.chatID, presence.ChimeModeSometimes, 1); err != nil {
			t.Fatal(err)
		}
		env.provider.script(chatAnswerText(chimeSayGood))
		env.deliver(env.message(alice, chimeEligibleText))
		if env.mr.Exists(presenceActiveFloorKey(env.chatID, 0)) {
			t.Fatal("chime-in unexpectedly opened active floor")
		}
	})

	t.Run("60s window, prompt framing, TTL refresh, expiry, and thread isolation", func(t *testing.T) {
		env := newChatFlowEnv(t)
		alice, bob := env.member("Alice"), env.member("Bob")

		// 1. Addressed mention in General opens (chatID, 0) floor with 60s TTL.
		first := env.mention(alice, "what is the reactor temp?")
		env.deliver(first)
		floorKey0 := presenceActiveFloorKey(env.chatID, 0)
		if !env.mr.Exists(floorKey0) {
			t.Fatal("addressed reply did not open 60s active floor")
		}
		if ttl := env.mr.TTL(floorKey0); ttl <= 50*time.Second || ttl > 60*time.Second {
			t.Fatalf("floor TTL = %v, want ~60s", ttl)
		}
		static0 := env.provider.calls()[0].Static
		dynamic0 := env.provider.calls()[0].Dynamic

		// 2. Advance 40s, Bob sends unaddressed follow-up in General: enters conversation and refreshes TTL to 60s.
		env.mr.FastForward(40 * time.Second)
		env.provider.script(chatAnswerText("Holding steady at 42C."))
		follow := env.message(bob, "and is it still climbing?")
		env.deliver(follow)

		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want 2", len(calls))
		}
		if calls[1].Static != static0 || calls[1].Dynamic != dynamic0 {
			t.Error("active-floor turn mutated Static or Dynamic prefix")
		}
		if !strings.Contains(calls[1].User, chatprompt.ActiveFloorNote) {
			t.Errorf("active-floor request missing ActiveFloorNote:\n%s", calls[1].User)
		}
		if sends := env.sends(); len(sends) != 2 || sends[1] != "Holding steady at 42C." {
			t.Fatalf("sends = %q, want active-floor reply", sends)
		}
		if ttl := env.mr.TTL(floorKey0); ttl <= 50*time.Second {
			t.Fatalf("refreshed floor TTL = %v, want ~60s", ttl)
		}

		// 3. Forum topic 10 is isolated from General floor (0).
		topicMsg := chatTopicMsg(env, bob, 10, "unrelated topic chatter")
		env.deliver(topicMsg)
		if got := len(env.provider.calls()); got != 2 {
			t.Fatalf("topic 10 chatter triggered provider (%d calls), want isolated from General floor", got)
		}

		// 4. Addressing in topic 10 opens topic 10 floor; General floor expiry leaves General silent.
		env.deliver(chatTopicMention(env, alice, 10, "check topic 10"))
		if !env.mr.Exists(presenceActiveFloorKey(env.chatID, 10)) {
			t.Fatal("topic 10 floor did not open")
		}
		env.mr.FastForward(61 * time.Second)
		if env.mr.Exists(floorKey0) || env.mr.Exists(presenceActiveFloorKey(env.chatID, 10)) {
			t.Fatal("floor keys survived 61s expiry")
		}
		before := len(env.provider.calls())
		env.deliver(env.message(bob, "chatter after 60s"))
		if len(env.provider.calls()) != before {
			t.Fatal("unaddressed chatter entered after 60s expiry")
		}
	})

	t.Run("[SILENCE] sends nothing, records nothing, is no breaker error and clears floor", func(t *testing.T) {
		env := newChatFlowEnv(t)
		alice, bob := env.member("Alice"), env.member("Bob")

		env.deliver(env.mention(alice, "status?"))
		env.mr.FastForward(time.Second)
		histBefore := len(chatReadHistoryThread(context.Background(), env.rc, env.chatID, 0))
		failedBefore := chatFailedCount.Load()

		env.provider.script(chatAnswerText(chatprompt.SilenceToken))
		env.deliver(env.message(bob, "hey alice, grabbing coffee?"))

		if len(env.sends()) != 1 {
			t.Fatalf("sends = %q, want no new message on [SILENCE]", env.sends())
		}
		if got := len(chatReadHistoryThread(context.Background(), env.rc, env.chatID, 0)); got != histBefore {
			t.Fatalf("history length = %d, want unchanged %d after [SILENCE]", got, histBefore)
		}
		if env.mr.Exists(presenceActiveFloorKey(env.chatID, 0)) || env.mr.Exists(presenceActiveFloorBurstKey(env.chatID, 0)) {
			t.Fatal("[SILENCE] did not clear floor and burst keys")
		}
		if chatFailedCount.Load() != failedBefore {
			t.Fatalf("chatFailedCount = %d, want unchanged %d on [SILENCE]", chatFailedCount.Load(), failedBefore)
		}
		assertChatBreakersClean(t)

		// Next unaddressed message must not enter floor because [SILENCE] closed it.
		before := len(env.provider.calls())
		env.deliver(env.message(bob, "still talking to alice"))
		if len(env.provider.calls()) != before {
			t.Fatal("unaddressed chatter ran after [SILENCE] closed floor")
		}
	})

	t.Run("burst cap stops after 4 turns and explicit mention resets burst counter", func(t *testing.T) {
		env := newChatFlowEnv(t)
		alice, bob := env.member("Alice"), env.member("Bob")

		env.deliver(env.mention(alice, "start floor"))
		for i := range int(chatActiveFloorBurstLimit) {
			env.mr.FastForward(time.Second)
			env.provider.script(chatAnswerText("Floor reply."))
			env.deliver(env.message(bob, "follow up"))
			if got := len(env.sends()); got != 2+i {
				t.Fatalf("burst step %d: sends = %d, want %d", i+1, got, 2+i)
			}
		}

		// 5th consecutive unaddressed turn hits burst cap without calling provider.
		env.mr.FastForward(time.Second)
		callsBeforeCap := len(env.provider.calls())
		env.deliver(env.message(bob, "fifth follow up"))
		if len(env.provider.calls()) != callsBeforeCap {
			t.Fatalf("burst cap exceeded: provider calls = %d, want %d", len(env.provider.calls()), callsBeforeCap)
		}

		// Explicit mention resets the burst counter.
		env.mr.FastForward(time.Second)
		env.deliver(env.mention(alice, "reset floor"))
		env.mr.FastForward(time.Second)
		env.provider.script(chatAnswerText("Back on the floor."))
		env.deliver(env.message(bob, "new follow up"))
		if got := len(env.provider.calls()); got != callsBeforeCap+2 {
			t.Fatalf("provider calls after reset = %d, want %d", got, callsBeforeCap+2)
		}
	})

	t.Run("active-floor output passes chatGuardEnforce", func(t *testing.T) {
		env := newChatFlowEnv(t)
		alice, bob := env.member("Alice"), env.member("Bob")

		env.deliver(env.mention(alice, "start"))
		env.mr.FastForward(time.Second)
		env.provider.script(
			chatAnswerText("Bad хуйня draft."),
			chatAnswerText("Clean floor reply."),
		)
		env.deliver(env.message(bob, "what happened?"))
		sends := env.sends()
		if len(sends) != 2 || sends[1] != "Clean floor reply." {
			t.Fatalf("sends = %q, want lexguard-recovered reply", sends)
		}
	})

	t.Run("human-to-human reply closes active floor early", func(t *testing.T) {
		env := newChatFlowEnv(t)
		alice, bob, carol := env.member("Alice"), env.member("Bob"), env.member("Carol")

		env.deliver(env.mention(alice, "status?"))
		if !env.mr.Exists(presenceActiveFloorKey(env.chatID, 0)) {
			t.Fatal("floor did not open after mention")
		}
		env.mr.FastForward(time.Second)

		// Bob replies to Alice (human-to-human): floor and burst keys close immediately with 0 provider calls.
		sideReply := env.message(bob, "Alice, did you restart the pump?")
		sideReply.ReplyToMessage = &gotgbot.Message{MessageId: 400, Date: sideReply.Date, Chat: sideReply.Chat, From: alice, Text: "hi"}
		env.deliver(sideReply)
		if len(env.provider.calls()) != 1 {
			t.Fatalf("human-to-human reply triggered provider (%d calls)", len(env.provider.calls()))
		}
		if env.mr.Exists(presenceActiveFloorKey(env.chatID, 0)) || env.mr.Exists(presenceActiveFloorBurstKey(env.chatID, 0)) {
			t.Fatal("human-to-human reply did not close floor and burst keys early")
		}

		// Carol's follow-up unaddressed message stays silent because the floor closed early.
		env.mr.FastForward(time.Second)
		env.deliver(env.message(carol, "wait what happened?"))
		if len(env.provider.calls()) != 1 {
			t.Fatalf("unaddressed message entered after early floor close (%d calls)", len(env.provider.calls()))
		}
	})

	t.Run("a comment under a channel's post and a reply to oneself are no talk to somebody else", func(t *testing.T) {
		env := newChatFlowEnv(t)
		alice := env.member("Alice")
		post := env.message(&gotgbot.User{Id: 777000, FirstName: "Telegram"}, "We open on Friday")
		post.SenderChat, post.IsAutomaticForward = &gotgbot.Chat{Id: -1007, Type: "channel", Title: "News"}, true
		first := env.mention(alice, "at what time?")
		first.ReplyToMessage = post
		env.deliver(first)
		for i, target := range []*gotgbot.Message{post, first} {
			env.mr.FastForward(chatCooldown)
			next := env.message(alice, "and tomorrow?")
			next.ReplyToMessage = target
			env.deliver(next)
			if n := len(env.provider.calls()); n != 2+i || !env.mr.Exists(presenceActiveFloorKey(env.chatID, 0)) {
				t.Fatalf("comment %d: %d calls, floor open %v", i, n, env.mr.Exists(presenceActiveFloorKey(env.chatID, 0)))
			}
		}
	})

	t.Run("lines that arrive at once are one turn", func(t *testing.T) {
		env := newChatFlowEnv(t)
		chatSwap(t, &chatBurstWait, 120*time.Millisecond)
		alice := env.member("Alice")
		env.deliver(env.mention(alice, "status?"))
		env.mr.FastForward(chatCooldown)
		var lines []*gotgbot.Message
		for range chatActiveFloorBurstLimit {
			lines = append(lines, env.message(alice, "and that?"))
		}
		env.postAtOnce(lines...)
		chatJobs.wait()
		env.mr.FastForward(chatCooldown)
		env.deliver(env.message(alice, "and now?"))
		if n := len(env.provider.calls()); n != 3 {
			t.Fatalf("%d calls, want one for the lines and one for the line after them", n)
		}
	})

	t.Run("a human-to-human reply during an in-flight floor turn keeps the floor closed", func(t *testing.T) {
		env := newChatFlowEnv(t)
		alice, bob, carol := env.member("Alice"), env.member("Bob"), env.member("Carol")
		floorKey := presenceActiveFloorKey(env.chatID, 0)
		burstKey := presenceActiveFloorBurstKey(env.chatID, 0)

		env.deliver(env.mention(alice, "status?"))
		if !env.mr.Exists(floorKey) {
			t.Fatal("floor did not open after mention")
		}
		env.mr.FastForward(time.Second)

		// Bob's unaddressed follow-up enters the floor. While its provider call is in flight, Carol
		// replies to Alice through the real dispatcher, which closes the floor.
		env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
			side := env.message(carol, "Alice, did you restart the pump?")
			side.ReplyToMessage = &gotgbot.Message{MessageId: 400, Date: side.Date, Chat: side.Chat, From: alice, Text: "hi"}
			env.nextUpdate++
			if err := env.dispatcher.ProcessUpdate(env.bot, &gotgbot.Update{UpdateId: env.nextUpdate, Message: side}, nil); err != nil {
				t.Errorf("ProcessUpdate (side reply): %v", err)
			}
			if env.mr.Exists(floorKey) {
				t.Error("the side reply did not close the floor while the turn was in flight")
			}
			return chatAnswer{Text: "Holding steady."}, nil
		})
		env.deliver(env.message(bob, "is it still climbing?"))

		// The turn was admitted before the floor closed, so its reply is still sent...
		if sends := env.sends(); len(sends) != 2 || sends[1] != "Holding steady." {
			t.Fatalf("sends = %q, want the in-flight turn's reply", sends)
		}
		// ...but it must not reopen the floor or hand out a fresh burst allowance.
		if env.mr.Exists(floorKey) || env.mr.Exists(burstKey) {
			t.Fatal("an older floor turn reopened the floor a human-to-human reply had closed")
		}
		env.mr.FastForward(time.Second)
		before := len(env.provider.calls())
		env.deliver(env.message(carol, "wait what happened?"))
		if len(env.provider.calls()) != before {
			t.Fatalf("unaddressed message entered after the floor stayed closed (%d calls, want %d)", len(env.provider.calls()), before)
		}
	})
}

func TestChatFlowZeroGetChatMemberWhenIdle(t *testing.T) {
	env := newChatFlowEnv(t)
	owner := env.member("Owner")
	plain := env.member("Plain")
	bob := env.member("Bob")
	env.fake.setStatus(owner.Id, "creator")
	env.fake.setStatus(plain.Id, "member")
	if err := chatconv.SetAudience(context.Background(), env.chatID, chatconv.AudienceOwnerOnly, owner.Id); err != nil {
		t.Fatal(err)
	}

	// 1. ActiveFloor=true but no floor window open in Redis -> 0 getChatMember calls.
	before := len(env.client.callsFor("getChatMember"))
	env.deliver(env.message(plain, "idle unaddressed message"))
	if got := len(env.client.callsFor("getChatMember")); got != before {
		t.Fatalf("idle chatter with ActiveFloor=true triggered %d getChatMember calls, want 0", got-before)
	}

	// 2. Open floor via owner, then deliver side-reply targeting another human -> 0 getChatMember calls and floor closed.
	env.deliver(env.mention(owner, "open floor"))
	before = len(env.client.callsFor("getChatMember"))
	sideReply := env.message(plain, "replying to bob")
	sideReply.ReplyToMessage = &gotgbot.Message{MessageId: 400, Date: sideReply.Date, Chat: sideReply.Chat, From: bob, Text: "hi"}
	env.deliver(sideReply)
	if got := len(env.client.callsFor("getChatMember")); got != before {
		t.Fatalf("side-reply to human triggered %d getChatMember calls, want 0", got-before)
	}
	if len(env.provider.calls()) != 1 {
		t.Fatalf("side-reply triggered provider (%d calls)", len(env.provider.calls()))
	}
	if env.mr.Exists(presenceActiveFloorKey(env.chatID, 0)) {
		t.Fatal("side-reply did not close active floor early")
	}

	// 3. ActiveFloor=false -> 0 getChatMember and 0 Redis calls on unaddressed chatter.
	if err := presence.SetActiveFloor(context.Background(), env.chatID, false, owner.Id); err != nil {
		t.Fatal(err)
	}
	env.mr.FlushAll()
	before = len(env.client.callsFor("getChatMember"))
	redisBefore := env.mr.CommandCount()
	env.deliver(env.message(plain, "plain chatter with ActiveFloor=false"))
	if got := len(env.client.callsFor("getChatMember")); got != before {
		t.Fatalf("ActiveFloor=false triggered %d getChatMember calls, want 0", got-before)
	}
	if got := env.mr.CommandCount(); got != redisBefore {
		t.Fatalf("ActiveFloor=false touched Redis (%d cmds), want 0", got-redisBefore)
	}
}

func TestChatFlowAuthorityAndSafetyGates(t *testing.T) {
	ctx := context.Background()

	t.Run("Phase 43 Audience, TrustLevel, Staff, Lockdown, Stale, and Owner Conversations", func(t *testing.T) {
		env := newChatFlowEnv(t)
		owner := env.member("Owner")
		admin := env.member("Admin")
		plain := env.member("Plain")
		env.fake.setStatus(owner.Id, "creator")
		env.fake.setStatus(admin.Id, "administrator")
		env.fake.setStatus(plain.Id, "member")

		// Seed floor with Everyone first, then switch to OwnerOnly + TrustOwnerOnly.
		env.deliver(env.mention(owner, "open"))
		if err := chatconv.SetAudience(ctx, env.chatID, chatconv.AudienceOwnerOnly, owner.Id); err != nil {
			t.Fatal(err)
		}
		if err := chatconv.SetTrustLevel(ctx, env.chatID, chatconv.TrustOwnerOnly, owner.Id); err != nil {
			t.Fatal(err)
		}

		// Plain and Admin denied under AudienceOwnerOnly.
		env.mr.FastForward(time.Second)
		env.deliver(env.message(plain, "plain follow up"))
		env.deliver(env.message(admin, "admin follow up"))
		if len(env.provider.calls()) != 1 {
			t.Fatalf("OwnerOnly allowed non-owner follow-up (%d provider calls)", len(env.provider.calls()))
		}

		// Owner allowed and gets [TRUSTED]; under AudienceAdminsOnly + TrustOwnerOnly, Admin gets [UNTRUSTED].
		env.mr.FastForward(time.Second)
		env.deliver(env.message(owner, "owner follow up"))
		if calls := env.provider.calls(); len(calls) != 2 || !strings.Contains(calls[1].Dynamic, "[TRUSTED]") {
			t.Fatalf("owner active-floor call missing [TRUSTED]: %+v", calls)
		}
		if err := chatconv.SetAudience(ctx, env.chatID, chatconv.AudienceAdminsOnly, owner.Id); err != nil {
			t.Fatal(err)
		}
		env.mr.FastForward(time.Second)
		env.deliver(env.message(admin, "admin with TrustOwnerOnly"))
		if calls := env.provider.calls(); len(calls) != 3 || !strings.Contains(calls[2].Dynamic, "[UNTRUSTED]") {
			t.Fatalf("admin under TrustOwnerOnly missing [UNTRUSTED]: %+v", calls)
		}

		// Stale message rejected.
		env.mr.FastForward(time.Second)
		stale := env.message(owner, "old backlog message")
		stale.Date = time.Now().Add(-chatStaleMessageAge - time.Minute).Unix()
		env.deliver(stale)
		if len(env.provider.calls()) != 3 {
			t.Fatal("stale message entered active floor")
		}

		// Lockdown blocks active floor.
		chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return &models.ChatLockdown{}, nil })
		env.deliver(env.message(owner, "during lockdown"))
		if len(env.provider.calls()) != 3 {
			t.Fatal("lockdown allowed active floor")
		}
		chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, nil })

		// Staff Group blocks active floor.
		chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{} })
		env.deliver(env.message(owner, "in staff group"))
		if len(env.provider.calls()) != 3 {
			t.Fatal("staff group allowed active floor")
		}
		chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return nil })

		// Owner Conversations off blocks active floor.
		if err := chatconv.SetEnabled(ctx, env.chatID, false, owner.Id); err != nil {
			t.Fatal(err)
		}
		env.deliver(env.message(owner, "when conversations off"))
		if len(env.provider.calls()) != 3 {
			t.Fatal("conversations=false allowed active floor")
		}
	})

	t.Run("active floor skips chatChimeWatch on the same message", func(t *testing.T) {
		env := newChatFlowEnv(t)
		chatLogTurnOn(t, env)
		withChimeRuntime(t)
		if err := presence.SetChimeMode(ctx, env.chatID, presence.ChimeModeOften, 1); err != nil {
			t.Fatal(err)
		}
		alice, bob := env.member("Alice"), env.member("Bob")

		env.deliver(env.mention(alice, "start floor"))
		env.mr.FastForward(time.Second)
		env.provider.script(chatAnswerText("Floor answer."))
		env.deliver(env.message(bob, chimeEligibleText))

		// Only 1 active-floor provider call should happen (no duplicate chime call).
		if got := len(env.provider.calls()); got != 2 {
			t.Fatalf("provider calls = %d, want 2 (mention + active floor, zero chime)", got)
		}
	})
}

func TestShutdownEndsActiveFloor(t *testing.T) {
	env := newChatFlowEnv(t)
	chatSwap(t, &chatStopWait, 2*time.Second)
	alice, bob := env.member("Alice"), env.member("Bob")

	env.deliver(env.mention(alice, "open floor"))
	env.mr.FastForward(time.Second)
	env.mr.Del(presenceActiveFloorKey(env.chatID, 0))
	if err := env.mr.Set(presenceActiveFloorKey(env.chatID, 0), "1"); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	env.provider.script(func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
		close(started)
		<-ctx.Done()
		return chatAnswer{}, ctx.Err()
	})
	restoreChatPool(t)

	msg := env.message(bob, "hang during shutdown")
	env.nextUpdate++
	if err := env.dispatcher.ProcessUpdate(env.bot, &gotgbot.Update{UpdateId: env.nextUpdate, Message: msg}, nil); err != nil {
		t.Fatalf("ProcessUpdate: %v", err)
	}
	<-started
	if !StopChat() {
		t.Fatal("StopChat timed out waiting for active-floor job")
	}
	// Late message after StopChat must be shed cleanly.
	env.deliver(env.message(alice, "late follow-up"))
	if sends := env.sends(); len(sends) != 1 {
		t.Fatalf("sends = %q, want only initial mention reply", sends)
	}
	if got := len(env.provider.calls()); got != 2 {
		t.Fatalf("provider calls = %d, want 2", got)
	}
	assertChatBreakersClean(t)
}
