package modules

import (
	"context"
	"strconv"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

// The hourly budgets of the /aispam text checks and each group's share of their queue. Without them one
// outsider's group, or one member editing one message, could spend any amount of the bot owner's money and
// keep the checks of every other group waiting. The numbers are far above what a busy group sends.

const (
	aispamBudgetPrefix = "xenobot:aispam:b:"
	// aispamAccountFloor is aiLaneBudget.accountFloor of these checks.
	aispamAccountFloor = 30
	// aispamEditChecks and aispamRiskyEditChecks are how many edits of one message are checked, plain ones
	// and ones with a link, a forward or the like (aispamRisky). They are counted apart, so harmless edits
	// do not use up the check of the edit that adds the link. The count ends two hours after the last edit.
	aispamEditChecks      = 5
	aispamRiskyEditChecks = 15
	// aispamQueueShare is how many checks one group may have waiting once the queue is half full.
	aispamQueueShare = 32
	// aispamBudgetToldEvery is how often a group's log channel may hear that the budget is used up.
	aispamBudgetToldEvery = 24 * time.Hour
)

// Variables only so a test can make them small.
var (
	// aispamUserHourlyBudget is one member's checks in one group, plain messages and risky ones each.
	aispamUserHourlyBudget   int64 = 120
	aispamChatHourlyBudget   int64 = 2000
	aispamGlobalHourlyBudget int64 = 12000
)

// aispamMayCheck takes the check's units and reports whether the provider may be asked. A counter that
// cannot be read refuses nothing: no member can cause that, and the filter must not end with Redis.
func aispamMayCheck(ctx context.Context, task aispamTask) bool {
	client := raidRedis()
	if client == nil {
		return true
	}
	chat, user, kind, edits := strconv.FormatInt(task.chatID, 10), strconv.FormatInt(task.userID, 10), "", int64(aispamEditChecks)
	if task.risky {
		kind, edits = "r", aispamRiskyEditChecks
	}
	if task.edited {
		key := aispamBudgetPrefix + "e" + kind + ":" + chat + ":" + strconv.FormatInt(task.messageID, 10)
		if n, err := raidAIBudgetCount(client, key); err == nil && n > edits {
			return false
		}
	}
	stamp := raidAIHourStamp(raidNow())
	scope, err := aiBudgetReserve(client, task.chatID, aiLaneBudget{
		userKey:      aispamBudgetPrefix + "u" + kind + ":" + chat + ":" + user + ":" + stamp,
		accountKey:   aiAccountKey(aispamBudgetPrefix+"a"+kind+":", task.userID, stamp),
		chatKey:      aispamBudgetPrefix + "c:" + chat + ":" + stamp,
		poolKey:      aispamBudgetPrefix + "p:" + stamp,
		globalKey:    aispamBudgetPrefix + "g:" + stamp,
		userLimit:    aispamUserHourlyBudget,
		chatLimit:    aispamChatHourlyBudget,
		globalLimit:  aispamGlobalHourlyBudget,
		accountFloor: aispamAccountFloor,
	})
	if err != nil {
		log.WithField("chat_id", task.chatID).Debug("[AISpam] the hourly budget could not be counted, checking anyway")
		return true
	}
	if scope == aiBudgetGroup && aispamLatchSet(ctx, "xenobot:aispam:budget:{"+chat+"}", aispamBudgetToldEvery) {
		aispamOutagePost(ctx, task, "⏸", "log_t_ai_paused", "aispam_budget_log")
	}
	return scope == aiBudgetTaken
}

// aispamWaiting counts each group's checks in the queue.
var aispamWaiting = struct {
	mu sync.Mutex
	m  map[int64]int
}{m: map[int64]int{}}

// aispamQueuePut queues the check when there is room and the group is within its share, and reports whether
// it did. A group alone may fill half the queue; beyond that each has aispamQueueShare places, so one
// group's flood leaves room for the others.
func aispamQueuePut(task aispamTask) bool {
	aispamWaiting.mu.Lock()
	defer aispamWaiting.mu.Unlock()
	if aispamWaiting.m[task.chatID] >= aispamQueueShare && len(aispamQueue) >= cap(aispamQueue)/2 {
		return false
	}
	select {
	case aispamQueue <- task:
		aispamWaiting.m[task.chatID]++
		return true
	default:
		return false
	}
}

// aispamQueueTook notes that a worker took a check of the group.
func aispamQueueTook(chatID int64) {
	aispamWaiting.mu.Lock()
	defer aispamWaiting.mu.Unlock()
	if aispamWaiting.m[chatID]--; aispamWaiting.m[chatID] <= 0 {
		delete(aispamWaiting.m, chatID)
	}
}
