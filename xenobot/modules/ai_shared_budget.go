package modules

import (
	"context"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// The hourly budgets of a paid AI lane, as every lane takes them. Anyone can add the bot to groups of
// their own, so the limits per member of a group and per group alone let one set of new groups empty the
// all-groups total and leave every other group without the lane until the next hour. Two more counters
// stop that: one per account over all groups, and a pool of half the total that new groups, and a group
// past the first quarter of its own hour, have to share. The other half is always left to the groups the
// bot has known for a week.

const (
	// aiAccountFactor is how many groups' worth of a member's budget one account has over all groups.
	aiAccountFactor = 3
	// aiGroupLightPart is the part of a group's own budget (one in so many) it may use outside the pool.
	aiGroupLightPart = 4
	// aiNewGroupAge is how long the bot must have known a group before it stops counting as new.
	aiNewGroupAge = 7 * 24 * time.Hour
	// aiGroupLookupTimeout bounds the read of the group's age.
	aiGroupLookupTimeout = 2 * time.Second
)

// aiLaneBudget names the counters of one lane for one check. A userKey of "" is a check no member asked for.
type aiLaneBudget struct {
	userKey, accountKey, chatKey, poolKey, globalKey string
	userLimit, chatLimit, globalLimit                int64
	// accountFloor is how many checks an account over its all-groups budget still gets in each group. A
	// moderation lane needs one: without it a spammer empties their budget in a group of their own first
	// and is then judged nowhere.
	accountFloor int64
	// taken, when set, collects the counters a reservation added to, for aiBudgetRefund.
	taken *[]string
}

func (l aiLaneBudget) accountLimit() int64 { return l.userLimit * aiAccountFactor }

// poolLimit is half the total, rounded up, so a total a test made tiny still lets a check through.
func (l aiLaneBudget) poolLimit() int64 { return (l.globalLimit + 1) / 2 }

// lightLimit is what an established group uses in an hour before it draws on the pool.
func (l aiLaneBudget) lightLimit() int64 { return max(l.chatLimit/aiGroupLightPart, 1) }

// aiSharedAccount reports a Telegram service account many people post as, which has no all-groups budget.
func aiSharedAccount(userID int64) bool { return staffServiceUserIDs[userID] }

func aiAccountKey(prefix string, userID int64, stamp string) string {
	if userID == 0 || aiSharedAccount(userID) {
		return ""
	}
	return prefix + strconv.FormatInt(userID, 10) + ":" + stamp
}

// aiGroupIsNew reports whether the bot has known the group for less than aiNewGroupAge. A group that
// cannot be read counts as new: it still has the pool. A variable only so a test can swap it.
var aiGroupIsNew = func(chatID int64) bool {
	ctx, cancel := context.WithTimeout(context.Background(), aiGroupLookupTimeout)
	defer cancel()
	row, err := chats.GetChatBasicInfoCachedContext(ctx, chatID)
	return err != nil || row == nil || raidNow().Sub(row.CreatedAt) < aiNewGroupAge
}

// aiBudgetScope says what a reservation found used up.
type aiBudgetScope int

const (
	// aiBudgetTaken means every unit was taken and the call may be made.
	aiBudgetTaken aiBudgetScope = iota
	// aiBudgetMember means the member's own budget is used up.
	aiBudgetMember
	// aiBudgetGroup means the group's budget is, or what all groups share.
	aiBudgetGroup
)

// aiBudgetReserve takes one unit of each counter in order, the member's first and the total last, and stops
// at the first that is used up, so a refused check never spends a wider counter. The unit is taken before the
// call, so a call that fails still spends it. With an error the scope says nothing.
func aiBudgetReserve(client *redis.Client, chatID int64, lane aiLaneBudget) (aiBudgetScope, error) {
	var own int64
	if lane.userKey != "" {
		var err error
		if own, err = lane.count(client, lane.userKey); err != nil || own > lane.userLimit {
			return aiBudgetMember, err
		}
	}
	if lane.accountKey != "" {
		total, err := lane.count(client, lane.accountKey)
		if err != nil || (total > lane.accountLimit() && own > lane.accountFloor) {
			return aiBudgetMember, err
		}
	}
	used, err := lane.count(client, lane.chatKey)
	if err != nil || used > lane.chatLimit {
		return aiBudgetGroup, err
	}
	if used > lane.lightLimit() || aiGroupIsNew(chatID) {
		if pooled, err := lane.count(client, lane.poolKey); err != nil || pooled > lane.poolLimit() {
			return aiBudgetGroup, err
		}
	}
	all, err := lane.count(client, lane.globalKey)
	if err != nil || all > lane.globalLimit {
		if all == lane.globalLimit+1 {
			log.Warnf("[AI] the hourly budget of all groups is used up (%s): no group gets this check until the next UTC hour", lane.globalKey)
		}
		return aiBudgetGroup, err
	}
	return aiBudgetTaken, nil
}

// count adds one to the lane's counter and notes it in taken.
func (l aiLaneBudget) count(client *redis.Client, key string) (int64, error) {
	n, err := raidAIBudgetCount(client, key)
	if err == nil && l.taken != nil {
		*l.taken = append(*l.taken, key)
	}
	return n, err
}

// aiBudgetRefund gives back what a reservation took, best effort.
func aiBudgetRefund(client *redis.Client, keys []string) {
	if client == nil || len(keys) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(cache.Context, raidRedisTimeout)
	defer cancel()
	pipe := client.TxPipeline()
	for _, key := range keys {
		pipe.Decr(ctx, key)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		log.Debugf("[AI] a budget unit could not be given back: %v", err)
	}
}
