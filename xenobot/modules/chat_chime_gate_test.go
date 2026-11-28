//go:build testtools

package modules

import (
	"context"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

func TestChimeProfiles(t *testing.T) {
	want := map[int]chimeProfile{
		presence.ChimeModeRare:      {minGap: 40, chancePct: 8, dailyCap: 3, scoreBar: 5, chatCooldown: 90 * time.Minute, userCooldown: 60 * time.Minute},
		presence.ChimeModeSometimes: {minGap: 20, chancePct: 15, dailyCap: 8, scoreBar: 4, chatCooldown: 30 * time.Minute, userCooldown: 20 * time.Minute},
		presence.ChimeModeOften:     {minGap: 10, chancePct: 30, dailyCap: 20, scoreBar: 3, chatCooldown: 12 * time.Minute, userCooldown: 10 * time.Minute},
	}
	if len(chimeProfiles) != len(want) {
		t.Fatalf("chimeProfiles has %d entries, want %d (Off has none)", len(chimeProfiles), len(want))
	}
	for mode, p := range want {
		if got := chimeProfiles[mode]; got != p {
			t.Errorf("mode %d: profile = %+v, want %+v", mode, got, p)
		}
	}
	if _, ok := chimeProfiles[presence.ChimeModeOff]; ok {
		t.Error("Off must have no profile: a chat that is Off never reaches the gate")
	}
	rare, some, often := chimeProfiles[presence.ChimeModeRare], chimeProfiles[presence.ChimeModeSometimes], chimeProfiles[presence.ChimeModeOften]
	if !(rare.minGap > some.minGap && some.minGap > often.minGap) ||
		!(rare.chancePct < some.chancePct && some.chancePct < often.chancePct) ||
		!(rare.dailyCap < some.dailyCap && some.dailyCap < often.dailyCap) ||
		!(rare.scoreBar > some.scoreBar && some.scoreBar > often.scoreBar) ||
		!(rare.chatCooldown > some.chatCooldown && some.chatCooldown > often.chatCooldown) ||
		!(rare.userCooldown > some.userCooldown && some.userCooldown > often.userCooldown) {
		t.Error("the dial must be monotonic: a chattier setting has a smaller gap, cooldowns and bar and a bigger chance and cap")
	}
}

func TestChimeKeys(t *testing.T) {
	const chatID int64 = -1001234567890
	for name, tc := range map[string]struct{ got, want string }{
		"gap":           {presenceChimeGapKey(chatID), "xenobot:presence:{-1001234567890}:chime:gap"},
		"chat cooldown": {presenceChimeChatCooldownKey(chatID), "xenobot:presence:{-1001234567890}:chime:cd:chat"},
		"user cooldown": {presenceChimeUserCooldownKey(chatID, 789), "xenobot:presence:{-1001234567890}:chime:cd:u:789"},
		"day":           {presenceChimeDayKey(chatID, "20261128"), "xenobot:presence:{-1001234567890}:chime:day:20261128"},
		"question":      {presenceChimeQuestionKey(chatID), "xenobot:presence:{-1001234567890}:chime:q"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s key = %q, want %q", name, tc.got, tc.want)
		}
	}
}

func TestChimeGate(t *testing.T) {
	ctx := context.Background()
	p := chimeProfile{minGap: 3, chancePct: 50, dailyCap: 2, scoreBar: 4, chatCooldown: 10 * time.Minute, userCooldown: 5 * time.Minute}
	const day = "20261128"

	t.Run("below the gap it only counts, and a miss at the gap keeps counting", func(t *testing.T) {
		mr, client := withChatRedis(t)
		chatID := uniqueModuleChatID()
		for i := 1; i <= 2; i++ {
			if chimeTakeGate(client, chatID, 7, p, 1, day) {
				t.Fatalf("message %d is below the gap of 3 and must not pass, even with a win", i)
			}
		}
		if got, _ := mr.Get(presenceChimeGapKey(chatID)); got != "2" {
			t.Fatalf("gap = %q, want 2", got)
		}
		if chimeTakeGate(client, chatID, 7, p, 0, day) {
			t.Fatal("at the gap with a lost roll the gate must not pass")
		}
		if chimeTakeGate(client, chatID, 7, p, 0, day) {
			t.Fatal("a lost roll never passes")
		}
		if got, _ := mr.Get(presenceChimeGapKey(chatID)); got != "4" {
			t.Errorf("a lost roll must keep the gap counting, gap = %q, want 4", got)
		}
		if mr.Exists(presenceChimeChatCooldownKey(chatID)) || mr.Exists(presenceChimeUserCooldownKey(chatID, 7)) {
			t.Error("a lost roll started a cooldown")
		}
	})

	t.Run("a win at the gap passes, resets the gap and starts both cooldowns", func(t *testing.T) {
		mr, client := withChatRedis(t)
		chatID := uniqueModuleChatID()
		chimeTakeGate(client, chatID, 7, p, 1, day)
		chimeTakeGate(client, chatID, 7, p, 1, day)
		if !chimeTakeGate(client, chatID, 7, p, 1, day) {
			t.Fatal("the third message with a win must pass")
		}
		if got, _ := mr.Get(presenceChimeGapKey(chatID)); got != "0" {
			t.Errorf("gap after a pass = %q, want 0", got)
		}
		if ttl := mr.TTL(presenceChimeChatCooldownKey(chatID)); ttl != p.chatCooldown {
			t.Errorf("chat cooldown ttl = %v, want %v", ttl, p.chatCooldown)
		}
		if ttl := mr.TTL(presenceChimeUserCooldownKey(chatID, 7)); ttl != p.userCooldown {
			t.Errorf("sender cooldown ttl = %v, want %v", ttl, p.userCooldown)
		}
		if mr.Exists(presenceChimeDayKey(chatID, day)) {
			t.Error("the gate must not write the day counter: it is counted only after a chime is sent")
		}
	})

	t.Run("a held chat cooldown blocks every sender", func(t *testing.T) {
		mr, client := withChatRedis(t)
		chatID := uniqueModuleChatID()
		if err := mr.Set(presenceChimeChatCooldownKey(chatID), "1"); err != nil {
			t.Fatal(err)
		}
		mr.SetTTL(presenceChimeChatCooldownKey(chatID), time.Minute)
		for i := 0; i < 5; i++ {
			if chimeTakeGate(client, chatID, int64(100+i), p, 1, day) {
				t.Fatal("a chat in cooldown must never pass")
			}
		}
	})

	t.Run("a held sender cooldown blocks that sender only", func(t *testing.T) {
		mr, client := withChatRedis(t)
		chatID := uniqueModuleChatID()
		if err := mr.Set(presenceChimeUserCooldownKey(chatID, 7), "1"); err != nil {
			t.Fatal(err)
		}
		mr.SetTTL(presenceChimeUserCooldownKey(chatID, 7), time.Minute)
		for i := 0; i < 3; i++ {
			if chimeTakeGate(client, chatID, 7, p, 1, day) {
				t.Fatal("a sender in cooldown must not pass")
			}
		}
		if !chimeTakeGate(client, chatID, 8, p, 1, day) {
			t.Error("another sender in the same chat must still pass")
		}
	})

	t.Run("the daily cap blocks, and the gate never increments the day key", func(t *testing.T) {
		mr, client := withChatRedis(t)
		chatID := uniqueModuleChatID()
		for i := 0; i < 2; i++ {
			chimeCountSent(ctx, client, chatID, day)
		}
		for i := 0; i < 5; i++ {
			if chimeTakeGate(client, chatID, 7, p, 1, day) {
				t.Fatal("a chat at its daily cap must not pass")
			}
		}
		if got, _ := mr.Get(presenceChimeDayKey(chatID, day)); got != "2" {
			t.Errorf("day counter = %q, want it untouched at 2", got)
		}
		if !chimeTakeGate(client, chatID, 7, p, 1, "20261129") {
			t.Error("the next day starts at zero")
		}
	})

	t.Run("chats and senders never share state", func(t *testing.T) {
		_, client := withChatRedis(t)
		a, b := uniqueModuleChatID(), uniqueModuleChatID()
		chimeTakeGate(client, a, 7, p, 1, day)
		chimeTakeGate(client, a, 7, p, 1, day)
		if !chimeTakeGate(client, a, 7, p, 1, day) {
			t.Fatal("chat a should have passed")
		}
		if chimeTakeGate(client, b, 7, p, 1, day) {
			t.Error("chat b's first message passed on chat a's gap")
		}
	})

	t.Run("no client and a failing Redis never pass", func(t *testing.T) {
		if chimeTakeGate(nil, uniqueModuleChatID(), 7, p, 1, day) {
			t.Error("a nil client passed")
		}
		mr, client := withChatRedis(t)
		mr.Close()
		if chimeTakeGate(client, uniqueModuleChatID(), 7, p, 1, day) {
			t.Error("a failing Redis passed")
		}
	})
}

func TestChimeRelease(t *testing.T) {
	mr, client := withChatRedis(t)
	chatID := uniqueModuleChatID()
	p := chimeProfile{minGap: 1, chancePct: 100, dailyCap: 5, scoreBar: 3, chatCooldown: 10 * time.Minute, userCooldown: 5 * time.Minute}
	if !chimeTakeGate(client, chatID, 7, p, 1, "20261128") {
		t.Fatal("the gate should have passed")
	}
	if !mr.Exists(presenceChimeChatCooldownKey(chatID)) || !mr.Exists(presenceChimeUserCooldownKey(chatID, 7)) {
		t.Fatal("the pass must have started both cooldowns")
	}
	chimeReleaseCooldowns(client, chatID, 7)
	if mr.Exists(presenceChimeChatCooldownKey(chatID)) || mr.Exists(presenceChimeUserCooldownKey(chatID, 7)) {
		t.Error("releasing must delete both cooldown keys")
	}
	if got, _ := mr.Get(presenceChimeGapKey(chatID)); got != "0" {
		t.Errorf("the gap stays reset after a release, got %q", got)
	}
	// Another sender's cooldown is not this job's to give back.
	if err := mr.Set(presenceChimeUserCooldownKey(chatID, 8), "1"); err != nil {
		t.Fatal(err)
	}
	chimeReleaseCooldowns(client, chatID, 7)
	if !mr.Exists(presenceChimeUserCooldownKey(chatID, 8)) {
		t.Error("releasing for one sender deleted another sender's cooldown")
	}
	chimeReleaseCooldowns(nil, chatID, 7) // no client: a no-op, never a panic
	mr.Close()
	chimeReleaseCooldowns(client, chatID, 7) // a failing Redis: a no-op, never a panic
}

func TestChimeReleaseChatCooldown(t *testing.T) {
	mr, client := withChatRedis(t)
	chatID := uniqueModuleChatID()
	if err := mr.Set(presenceChimeChatCooldownKey(chatID), "1"); err != nil {
		t.Fatal(err)
	}
	if err := mr.Set(presenceChimeUserCooldownKey(chatID, 7), "1"); err != nil {
		t.Fatal(err)
	}
	chimeReleaseChatCooldown(client, chatID)
	if mr.Exists(presenceChimeChatCooldownKey(chatID)) {
		t.Error("the chat cooldown must be deleted")
	}
	if !mr.Exists(presenceChimeUserCooldownKey(chatID, 7)) {
		t.Error("a sender's cooldown is not the question job's to give back")
	}
	chimeReleaseChatCooldown(nil, chatID)
	mr.Close()
	chimeReleaseChatCooldown(client, chatID)
}

func TestChimeTakeChatCooldown(t *testing.T) {
	ctx := context.Background()
	mr, client := withChatRedis(t)
	chatID := uniqueModuleChatID()
	p := chimeProfile{chatCooldown: 10 * time.Minute}
	if !chimeTakeChatCooldown(ctx, client, chatID, p) {
		t.Fatal("the first take must succeed")
	}
	if chimeTakeChatCooldown(ctx, client, chatID, p) {
		t.Fatal("a second take inside the cooldown must fail")
	}
	mr.FastForward(11 * time.Minute)
	if !chimeTakeChatCooldown(ctx, client, chatID, p) {
		t.Error("after the cooldown ended the take must succeed again")
	}
	if chimeTakeChatCooldown(ctx, nil, chatID, p) {
		t.Error("a nil client must not take")
	}
	mr.Close()
	if chimeTakeChatCooldown(ctx, client, uniqueModuleChatID(), p) {
		t.Error("a failing Redis must not take")
	}
}

func TestChimeCapAndCount(t *testing.T) {
	ctx := context.Background()
	mr, client := withChatRedis(t)
	chatID := uniqueModuleChatID()
	p := chimeProfile{dailyCap: 2}
	const day = "20261128"
	if chimeCapReached(ctx, client, chatID, p, day) {
		t.Fatal("a chat with no count is not at its cap")
	}
	chimeCountSent(ctx, client, chatID, day)
	if chimeCapReached(ctx, client, chatID, p, day) {
		t.Fatal("1 of 2 is not the cap")
	}
	chimeCountSent(ctx, client, chatID, day)
	if !chimeCapReached(ctx, client, chatID, p, day) {
		t.Fatal("2 of 2 is the cap")
	}
	if ttl := mr.TTL(presenceChimeDayKey(chatID, day)); ttl != 48*time.Hour {
		t.Errorf("day counter ttl = %v, want 48h", ttl)
	}
	if chimeCapReached(ctx, client, chatID, p, "20261129") {
		t.Error("the next day starts at zero")
	}
	if !chimeCapReached(ctx, nil, chatID, p, day) {
		t.Error("with no Redis the cap cannot be checked, which must read as reached: a chime is optional")
	}
	mr.Close()
	if !chimeCapReached(ctx, client, chatID, p, day) {
		t.Error("a failing Redis must read as reached")
	}
	chimeCountSent(ctx, nil, chatID, day)
}

func TestChimeDayOf(t *testing.T) {
	ctx := context.Background()
	chatID := uniqueModuleChatID()
	mreqSwap(t, &chatTimezoneLookup, func(context.Context, int64) (string, error) { return "Asia/Tokyo", nil })
	mreqSwap(t, &chimeNow, func() time.Time { return time.Date(2026, 11, 28, 14, 59, 0, 0, time.UTC) })
	if got := chimeDayOf(ctx, chatID); got != "20261128" {
		t.Errorf("at 23:59 in Tokyo the day = %q, want 20261128", got)
	}
	chimeNow = func() time.Time { return time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC) }
	if got := chimeDayOf(ctx, chatID); got != "20261129" {
		t.Errorf("at Tokyo midnight the day = %q, want 20261129", got)
	}
}

func TestChimeTopicHit(t *testing.T) {
	cases := []struct {
		name   string
		text   string
		topics []string
		want   bool
	}{
		{"a whole word in any case", "my Cat sleeps", []string{"cat"}, true},
		{"not inside a longer word", "a category of things", []string{"cat"}, false},
		{"not at the end of a longer word", "concatenate these", []string{"cat"}, false},
		{"punctuation is a boundary", "I saw a cat.", []string{"cat"}, true},
		{"Cyrillic whole words", "Мій кіт спить", []string{"кіт"}, true},
		{"Cyrillic not inside a longer word", "котел кипить", []string{"кіт", "кот"}, false},
		{"a second topic", "football tonight?", []string{"cat", "football"}, true},
		{"a topic with a space", "I love board games", []string{"board games"}, true},
		{"empty topics never hit", "anything at all", nil, false},
		{"an empty text never hits", "", []string{"cat"}, false},
		{"a blank topic never hits", "anything", []string{""}, false},
	}
	for _, tc := range cases {
		if got := chimeTopicHit(tc.text, tc.topics); got != tc.want {
			t.Errorf("%s: chimeTopicHit(%q, %v) = %v, want %v", tc.name, tc.text, tc.topics, got, tc.want)
		}
	}
}
