package modules

import (
	"strconv"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"
)

// The hourly budgets of the raid-only TypeSafe text checks (LKR-08), the text twin of the
// image budgets in raid_ai_image.go. They have keys of their own, so a text burst never spends
// the image allowance and the reverse; only the stateless aiBudgetReserve is shared. Only the
// raid-only path is budgeted: a text /aispam judges never reaches raidAIProcessText.

const (
	// raidPartAITextBudget starts the key of a chat's hourly text budget; the hour stamp
	// follows (xenobot:raid:{<chat>}:tb:<hour>).
	raidPartAITextBudget = "tb"
	// raidPartAITextUserBudget starts the key of one account's hourly text budget in one chat;
	// the user ID and the hour stamp follow (xenobot:raid:{<chat>}:tbu:<user>:<hour>).
	raidPartAITextUserBudget = "tbu"
	// raidAITextGlobalBudgetPrefix is the key prefix of the all-groups hourly text budget; the
	// hour stamp follows. It has no hash tag, so it is only ever used in single-key commands.
	raidAITextGlobalBudgetPrefix = "xenobot:raid:aitextbudget:"
)

// The hourly text-check budgets: code constants, held in variables only so a test can make
// them small. Production code never reassigns them. The per-account budget sits in front of
// the two shared ones, so one account posting links spends its own 10 units and then nothing
// else, and a group over its own 200 never spends the fleet's 1000.
var (
	raidAITextUserHourlyBudget   int64 = 10
	raidAITextChatHourlyBudget   int64 = 200
	raidAITextGlobalHourlyBudget int64 = 1000
)

// raidAIReserveLane takes one unit of the lane's budgets. A refusal counts as capped and a Redis error (or
// no client) as shed; both are no verdict. what names the check in the debug lines ("image" or "text").
func raidAIReserveLane(client *redis.Client, chatID int64, what string, lane aiLaneBudget) bool {
	if client == nil {
		raidAIShed.Add(1)
		log.Debugf("[RaidDetection] AI %s budget for chat %d could not be counted without Redis, no verdict", what, chatID)
		return false
	}
	scope, err := aiBudgetReserve(client, chatID, lane)
	if err != nil {
		raidAIShed.Add(1)
		log.Debugf("[RaidDetection] AI %s budget for chat %d could not be counted, no verdict: %v", what, chatID, err)
		return false
	}
	if scope != aiBudgetTaken {
		raidAICapped.Add(1)
		log.Debugf("[RaidDetection] AI %s budget used up for chat %d, no verdict", what, chatID)
	}
	return scope == aiBudgetTaken
}

// raidAIAccountFloor is how many checks of each kind an account over its all-groups budget still gets in
// each group in an hour (aiLaneBudget.accountFloor).
const raidAIAccountFloor = 5

// raidAIReserveTextBudget takes one unit of the account's hourly text budget in this chat and over all
// chats, then of the chat's, then of the fleet's (aiBudgetReserve).
func raidAIReserveTextBudget(client *redis.Client, chatID, userID int64) bool {
	stamp := raidAIHourStamp(raidNow())
	return raidAIReserveLane(client, chatID, "text", aiLaneBudget{
		userKey:      raidKey(chatID, raidPartAITextUserBudget+":"+strconv.FormatInt(userID, 10)+":"+stamp),
		accountKey:   aiAccountKey(raidAITextGlobalBudgetPrefix+"u:", userID, stamp),
		chatKey:      raidKey(chatID, raidPartAITextBudget+":"+stamp),
		poolKey:      raidAITextGlobalBudgetPrefix + "pool:" + stamp,
		globalKey:    raidAITextGlobalBudgetPrefix + stamp,
		userLimit:    raidAITextUserHourlyBudget,
		chatLimit:    raidAITextChatHourlyBudget,
		globalLimit:  raidAITextGlobalHourlyBudget,
		accountFloor: raidAIAccountFloor,
	})
}
