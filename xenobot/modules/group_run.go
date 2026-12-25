package modules

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// A group run is a command that makes many Telegram calls for one group: /unbanall, /zombies and a purge. Any
// owner of a large group can start one, and the bot's connections, its dispatcher slots and Telegram's budget are
// shared by all groups, so each kind runs once at a time in a group. The two that walk the whole member list also
// run outside the dispatcher, a few at once, through a pacer of their own, and rest groupRunCooldown afterwards.

// groupRunKind is the name of a kind of run, as in its Redis keys.
type groupRunKind string

const (
	groupRunUnbanAll groupRunKind = "unbanall"
	groupRunZombies  groupRunKind = "zombies"
	groupRunPurge    groupRunKind = "purge"
)

const (
	// groupRunCooldown is how long after a walk of the member list the group may start the next.
	groupRunCooldown = 10 * time.Minute
	// groupRunTimeout bounds one walk. groupRunHold, longer than any run, is when a claim ends by itself.
	groupRunTimeout = 10 * time.Minute
	groupRunHold    = 15 * time.Minute
	// groupRunResumeTTL is how long a walk that stopped early is remembered.
	groupRunResumeTTL = 24 * time.Hour
	// groupRunMaxInFlight is how many walks one replica does at once.
	groupRunMaxInFlight = 4
)

// groupRunMaxMembers is the most members one walk visits. A variable only so a test can make it small.
var groupRunMaxMembers = 5000

// groupRunPacerOptions are the options of the walks' pacer: 20 calls a second for the whole fleet. It waits out
// one short retry_after; a longer one ends the walk.
var groupRunPacerOptions = ratelimit.TelegramPacerOptions{
	NextKey:    "xenobot:grouprun:pace:next",
	BlockKey:   "xenobot:grouprun:pace:block",
	Interval:   50 * time.Millisecond,
	MaxRetries: 1,
	MaxWait:    5 * time.Second,
}

// groupRunPacer is a variable so a test can install a fast one.
var groupRunPacer = ratelimit.NewTelegramPacer(groupRunPacerOptions)

// groupRunJobs counts the walks in flight on this replica. Like the private copies they have no shutdown drain.
var groupRunJobs raidPostTracker

// groupRunClaims are this replica's claims by key, with the time each ends. Redis holds them for the fleet.
var groupRunClaims = struct {
	sync.Mutex
	until map[string]time.Time
}{until: map[string]time.Time{}}

func groupRunKey(chatID int64, kind groupRunKind) string {
	return "xenobot:grouprun:{" + strconv.FormatInt(chatID, 10) + "}:" + string(kind)
}

// claimGroupRun takes the group's one place for a run of that kind; ok is false while another run holds it or its
// rest lasts. The caller calls release once at the end with the rest to keep, 0 for none.
func claimGroupRun(chatID int64, kind groupRunKind) (release func(rest time.Duration), ok bool) {
	key, now := groupRunKey(chatID, kind), time.Now()
	hold := func(d time.Duration) {
		groupRunClaims.Lock()
		defer groupRunClaims.Unlock()
		if d <= 0 {
			delete(groupRunClaims.until, key)
			return
		}
		groupRunClaims.until[key] = time.Now().Add(d)
	}

	groupRunClaims.Lock()
	for k, until := range groupRunClaims.until {
		if !now.Before(until) {
			delete(groupRunClaims.until, k)
		}
	}
	_, held := groupRunClaims.until[key]
	if !held {
		groupRunClaims.until[key] = now.Add(groupRunHold)
	}
	groupRunClaims.Unlock()
	if held {
		return nil, false
	}

	if client := raidRedis(); client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
		defer cancel()
		// On an error the claim holds on this replica alone.
		if won, err := client.SetNX(ctx, key, 1, groupRunHold).Result(); err == nil && !won {
			hold(0)
			return nil, false
		}
	}
	return func(rest time.Duration) {
		hold(rest)
		client := raidRedis()
		if client == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
		defer cancel()
		var err error
		if rest > 0 {
			err = client.Set(ctx, key, 1, rest).Err()
		} else {
			err = client.Del(ctx, key).Err()
		}
		if err != nil {
			log.Debugf("[GroupRun] the end of a %s run in chat %d was not stored: %s", kind, chatID, chatRedisErrClass(err))
		}
	}, true
}

// startGroupWalk runs walk outside the dispatcher when the group may start one of that kind now and the replica
// has room, and says whether it did.
func startGroupWalk(chatID int64, kind groupRunKind, walk func(ctx context.Context)) bool {
	if !groupRunJobs.startBelow(groupRunMaxInFlight) {
		return false
	}
	release, ok := claimGroupRun(chatID, kind)
	if !ok {
		groupRunJobs.finish()
		return false
	}
	go func() {
		defer groupRunJobs.finish()
		defer release(groupRunCooldown)
		defer error_handling.RecoverFromPanic("groupWalk", "GroupRun")
		ctx, cancel := context.WithTimeout(context.Background(), groupRunTimeout)
		defer cancel()
		walk(ctx)
	}()
	return true
}

// groupRunCall makes one Telegram call of chatID's walk through the walks' pacer. A limit holds back that group alone.
func groupRunCall(ctx context.Context, chatID int64, call func(context.Context) error) error {
	return groupRunPacer.DoChat(ctx, chatID, func(callCtx context.Context) error {
		bounded, cancel := context.WithTimeout(callCtx, pmCopyCallTimeout)
		defer cancel()
		return call(bounded)
	})
}

// walkGroupMembers calls visit for the members the bot knows in the group. It ends early at a rate limit, at the
// end of ctx and after groupRunMaxMembers, and then the next walk of that kind goes on behind the last one
// visited. complete is false then.
func walkGroupMembers(ctx context.Context, b *gotgbot.Bot, chatID int64, kind groupRunKind, visit func(userID int64) error) (complete bool) {
	users, err := chats.GetChatUsersCachedContext(ctx, chatID)
	if err != nil {
		log.Debugf("[GroupRun] the members of chat %d could not be read for %s: %v", chatID, kind, err)
		return true
	}
	last := groupRunResume(ctx, chatID, kind)
	if i := slices.Index(users, last); i >= 0 {
		users = slices.Concat(users[i+1:], users[:i+1])
	}
	for i, userID := range users {
		if i >= groupRunMaxMembers {
			groupRunSetResume(chatID, kind, last)
			return false
		}
		if chat_status.IsValidUserId(userID) && userID != b.Id {
			err := visit(userID)
			if ctx.Err() != nil || errors.Is(err, ratelimit.ErrRateLimited) || followupIsTooManyRequests(err) {
				log.Warnf("[GroupRun] %s stopped early in chat %d after %d members", kind, chatID, i)
				groupRunSetResume(chatID, kind, last)
				return false
			}
		}
		last = userID
	}
	groupRunSetResume(chatID, kind, 0)
	return true
}

func groupRunResumeKey(chatID int64, kind groupRunKind) string {
	return groupRunKey(chatID, kind) + ":last"
}

// groupRunResume is the last member the walk before this one visited when it stopped early, else 0.
func groupRunResume(ctx context.Context, chatID int64, kind groupRunKind) int64 {
	client := raidRedis()
	if client == nil {
		return 0
	}
	readCtx, cancel := context.WithTimeout(ctx, raidRedisTimeout)
	defer cancel()
	last, _ := client.Get(readCtx, groupRunResumeKey(chatID, kind)).Int64()
	return last
}

func groupRunSetResume(chatID int64, kind groupRunKind, last int64) {
	client := raidRedis()
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	var err error
	if last == 0 {
		err = client.Del(ctx, groupRunResumeKey(chatID, kind)).Err()
	} else {
		err = client.Set(ctx, groupRunResumeKey(chatID, kind), last, groupRunResumeTTL).Err()
	}
	if err != nil {
		log.Debugf("[GroupRun] the place of a %s run in chat %d was not stored: %s", kind, chatID, chatRedisErrClass(err))
	}
}

// groupWalkText is the result of a walk, with a line that says how to go on when it stopped early.
func groupWalkText(tr *i18n.Translator, result string, complete bool) string {
	if complete {
		return result
	}
	return result + "\n" + settingsText(tr, "common_group_run_partial", i18n.TranslationParams{"minutes": int(groupRunCooldown / time.Minute)})
}
