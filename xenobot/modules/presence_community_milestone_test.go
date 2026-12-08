//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/milestones"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// communityEnv is the conversation env with Milestones and Welcome-backs ready to switch on, a settable Shows Up clock,
// free Staff Group and lockdown answers and a settable member count that records its calls. Its rows and keys are
// removed in t.Cleanup.
type communityEnv struct {
	*chatEnv
	mu         sync.Mutex
	now        time.Time
	count      int64
	countCalls int
}

func newCommunityEnv(t *testing.T) *communityEnv {
	t.Helper()
	base := newChatEnv(t)
	env := &communityEnv{chatEnv: base, now: time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)}
	chatSwap(t, &showsUpNow, env.clock)
	chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return nil })
	chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, nil })
	chatSwap(t, &communityMemberCount, func(context.Context, *gotgbot.Bot, int64) (int64, error) {
		env.mu.Lock()
		defer env.mu.Unlock()
		env.countCalls++
		return env.count, nil
	})
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", base.chatID).Delete(&models.ChatMilestone{})
		db.DB.Where("chat_id = ?", base.chatID).Delete(&models.ChatMemberActivity{})
		db.DB.Where("chat_id = ?", base.chatID).Delete(&models.ChatPresence{})
		cache.DeleteCache(presence.CacheKey(base.chatID))
	})
	return env
}

func (e *communityEnv) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *communityEnv) setCount(n int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.count = n
}

func (e *communityEnv) countReads() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.countCalls
}

// milestonesOn switches the group's Milestones on or off through the repository.
func (e *communityEnv) milestonesOn(on bool) {
	e.t.Helper()
	if err := presence.SetMilestonesEnabled(context.Background(), e.chatID, on, 1); err != nil {
		e.t.Fatalf("SetMilestonesEnabled: %v", err)
	}
}

// join runs one join through the real welcome entry with a context whose chat is the env's supergroup and waits for the
// jobs it queued. The ordinary welcome it also sends is not a milestone line.
func (e *communityEnv) join(user gotgbot.User) {
	e.t.Helper()
	ctx := &ext.Context{EffectiveChat: &gotgbot.Chat{Id: e.chatID, Type: "supergroup", Title: "Facility 7"}, Data: map[string]any{}}
	if err := memberReqJoinThenWelcome(e.bot, ctx, user); err != nil {
		e.t.Fatalf("memberReqJoinThenWelcome: %v", err)
	}
	chatJobs.wait()
}

// newJoiner is a fresh human whose rows and keys are removed with the test.
func (e *communityEnv) newJoiner() gotgbot.User {
	return *e.member("Newcomer")
}

// milestoneLines is the quiet milestone messages sent to the group, told apart from the ordinary welcome by the count
// in the line and the absence of a reply target.
func (e *communityEnv) milestoneLines(count int64) []map[string]any {
	var out []map[string]any
	for _, call := range e.client.callsFor("sendMessage") {
		text := fmt.Sprint(call.Params["text"])
		if fmt.Sprint(call.Params["chat_id"]) == fmt.Sprint(e.chatID) && call.Params["reply_parameters"] == nil &&
			text == communityMilestoneText(e.chatID, count) {
			out = append(out, call.Params)
		}
	}
	return out
}

// highWater is the stored high-water mark (0 and false with none).
func (e *communityEnv) highWater() (int64, bool) {
	e.t.Helper()
	mark, found, err := milestones.Get(context.Background(), e.chatID)
	if err != nil {
		e.t.Fatalf("milestones.Get: %v", err)
	}
	return mark, found
}

// TestCommunityMilestone: an accepted join that crosses a round member count posts one quiet milestone line after a silent
// baseline, with at most one count check per group per minute, and nothing for a bot, a service account, a Staff Group,
// a lockdown or a switch that is off.
func TestCommunityMilestone(t *testing.T) {
	env := newCommunityEnv(t)
	env.milestonesOn(true)

	env.setCount(50)
	env.join(env.newJoiner())
	if got := env.countReads(); got != 1 {
		t.Fatalf("count reads after the first join = %d, want 1", got)
	}
	if mark, found := env.highWater(); !found || mark != 50 {
		t.Fatalf("high-water after the first observation = %d (found %v), want a baseline of 50", mark, found)
	}
	if got := len(env.milestoneLines(50)); got != 0 {
		t.Fatalf("the silent baseline posted %d lines", got)
	}

	env.setCount(100)
	env.join(env.newJoiner())
	if got := env.countReads(); got != 1 {
		t.Fatalf("a second join inside the throttle read the count again (%d reads)", got)
	}
	if got := len(env.milestoneLines(100)); got != 0 {
		t.Fatalf("a join inside the throttle posted %d lines", got)
	}

	env.mr.FastForward(communityMilestoneThrottle + time.Second)
	env.join(env.newJoiner())
	if got := env.countReads(); got != 2 {
		t.Fatalf("count reads after the throttle passed = %d, want 2", got)
	}
	lines := env.milestoneLines(100)
	if len(lines) != 1 {
		t.Fatalf("milestone lines for 100 = %d, want 1", len(lines))
	}
	if lines[0]["disable_notification"] != true || lines[0]["message_thread_id"] != nil {
		t.Fatalf("the milestone line is not quiet or not in General: %v", lines[0])
	}
	if !strings.Contains(fmt.Sprint(lines[0]["text"]), "100") {
		t.Fatalf("the milestone line does not name the count: %v", lines[0]["text"])
	}
	if mark, _ := env.highWater(); mark != 100 {
		t.Fatalf("high-water after the crossing = %d, want 100", mark)
	}

	// The same milestone again, or a lower count, posts nothing.
	env.mr.FastForward(communityMilestoneThrottle + time.Second)
	env.setCount(120)
	env.join(env.newJoiner())
	env.mr.FastForward(communityMilestoneThrottle + time.Second)
	env.setCount(60)
	env.join(env.newJoiner())
	if got := len(env.milestoneLines(100)); got != 1 {
		t.Fatalf("milestone lines for 100 after a repeat and a drop = %d, want 1", got)
	}
	if mark, _ := env.highWater(); mark != 100 {
		t.Fatalf("a lower count moved the mark to %d", mark)
	}

	// A new milestone goes to the ritual topic when one is bound.
	if err := presence.SetRitualThreadID(context.Background(), env.chatID, 77, 1); err != nil {
		t.Fatal(err)
	}
	env.mr.FastForward(communityMilestoneThrottle + time.Second)
	env.setCount(260)
	env.join(env.newJoiner())
	lines = env.milestoneLines(250)
	if len(lines) != 1 || fmt.Sprint(lines[0]["message_thread_id"]) != "77" {
		t.Fatalf("the 250 milestone was not posted once into topic 77: %v", lines)
	}

	// Never for a bot, a Telegram service account, the bot itself or a joiner of a chat that is no group.
	env.mr.FastForward(communityMilestoneThrottle + time.Second)
	reads := env.countReads()
	for name, user := range map[string]gotgbot.User{
		"a bot":             {Id: uniqueLinkOwnerID(), IsBot: true, FirstName: "Robot"},
		"a service account": {Id: 777000, FirstName: "Telegram"},
		"the bot itself":    {Id: env.bot.Id, FirstName: "Xenobot-72"},
	} {
		communityJoinOffer(env.bot, &gotgbot.Chat{Id: env.chatID, Type: "supergroup"}, user)
		chatJobs.wait()
		if env.mr.Exists(communityMilestoneThrottleKey(env.chatID)) || env.countReads() != reads {
			t.Fatalf("%s queued a milestone check", name)
		}
	}
	communityJoinOffer(env.bot, &gotgbot.Chat{Id: env.chatID, Type: "private"}, env.newJoiner())
	chatJobs.wait()
	if env.mr.Exists(communityMilestoneThrottleKey(env.chatID)) {
		t.Fatal("a private chat queued a milestone check")
	}

	// A Staff Group queues nothing at the hook, and a lockdown that starts after the hook ends the job with nothing posted.
	chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{ChatID: env.chatID} })
	env.join(env.newJoiner())
	if env.mr.Exists(communityMilestoneThrottleKey(env.chatID)) || env.countReads() != reads {
		t.Fatal("a Staff Group queued a milestone check")
	}
	chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return nil })
	chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return &models.ChatLockdown{ChatID: env.chatID}, nil })
	env.setCount(520)
	env.join(env.newJoiner())
	if env.countReads() != reads || len(env.milestoneLines(500)) != 0 {
		t.Fatal("a locked-down group counted or posted a milestone")
	}
	chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, nil })

	// With the switch off nothing is written and no count is read.
	env.mr.FastForward(communityMilestoneThrottle + time.Second)
	env.milestonesOn(false)
	cache.DeleteCache(presence.CacheKey(env.chatID))
	env.join(env.newJoiner())
	if env.mr.Exists(communityMilestoneThrottleKey(env.chatID)) || env.countReads() != reads {
		t.Fatal("a join with Milestones off wrote the throttle or read the count")
	}
	if len(env.milestoneLines(500)) != 0 {
		t.Fatal("a join with Milestones off posted a milestone")
	}
}
