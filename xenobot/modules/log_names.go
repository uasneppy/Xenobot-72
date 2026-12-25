package modules

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"
	"github.com/hashicorp/golang-lru/v2/expirable"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
)

// Members' names and usernames, and what they write, are remembered per group in Redis so that the
// log can say what changed: only while the group's log takes that category. Without Redis there is
// neither.

const (
	// logNameTTL is how long a name is remembered after the member was last seen.
	logNameTTL = 60 * 24 * time.Hour
	// logNameLocalTTL is how long a replica takes an unchanged name on its word, so a member costs
	// one Redis call per replica in that time.
	logNameLocalTTL = 10 * time.Minute
)

var logNameSeen = expirable.NewLRU[string, string](10_000, nil, logNameLocalTTL)

type logName struct {
	First    string `json:"f"`
	Last     string `json:"l"`
	Username string `json:"u"`
	// Date is the Telegram date of the message the name came with.
	Date int64 `json:"d"`
}

func logNameKey(chatID, userID int64) string {
	return "xenobot:log:name:{" + strconv.FormatInt(chatID, 10) + "}:" + strconv.FormatInt(userID, 10)
}

// logNameScript stores ARGV[1] and returns the earlier record when the names differ from it, so of
// several replicas only one gets it. A record newer than ARGV[1] is left alone: a late update must
// not report a change backwards. KEYS[2] is the member's forget marker: a name from before they asked
// to be forgotten is not stored, and "" says so.
var logNameScript = redis.NewScript(`
local old = redis.call('GET', KEYS[1])
local new = cjson.decode(ARGV[1])
local gone = redis.call('GET', KEYS[2])
if gone and tonumber(gone) >= new.d then return '' end
local o = old and cjson.decode(old)
if o and o.d > new.d then return false end
redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2])
if o and (o.f ~= new.f or o.l ~= new.l or o.u ~= new.u) then return old end
return false
`)

// logNameNote remembers the name of user as of date and returns the one before, when it differs.
func logNameNote(client *redis.Client, chatID int64, user gotgbot.User, date int64) (old logName, changed bool) {
	key := logNameKey(chatID, user.Id)
	seen := user.FirstName + "\x00" + user.LastName + "\x00" + user.Username
	if known, ok := logNameSeen.Get(key); ok && known == seen {
		return logName{}, false
	}
	record, err := json.Marshal(logName{First: user.FirstName, Last: user.LastName, Username: user.Username, Date: date})
	if err != nil {
		return logName{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	raw, err := logNameScript.Run(ctx, client, []string{key, chatForgetKey(chatID, user.Id)}, record, int(logNameTTL.Seconds())).Text()
	switch {
	case errors.Is(err, redis.Nil):
		logNameSeen.Add(key, seen)
		return logName{}, false
	case err != nil:
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": user.Id}).
			Debugf("[LogChannel] the name could not be remembered: %s", chatRedisErrClass(err))
		return logName{}, false
	}
	if raw == "" {
		return logName{}, false
	}
	logNameSeen.Add(key, seen)
	if json.Unmarshal([]byte(raw), &old) != nil {
		return logName{}, false
	}
	return old, true
}

// logNameChanged posts a change of the full name and of the username, one post each.
func logNameChanged(b *gotgbot.Bot, chat gotgbot.Chat, user gotgbot.User, old logName) {
	was, now := formatting.GetFullName(old.First, old.Last), formatting.GetFullName(user.FirstName, user.LastName)
	post := func(tag string, before, after string) {
		logEvent(b, &chat, logchannels.CategoryNames, logKindName, func(v logView) logPost {
			value := func(s string) string {
				if s == "" {
					return logText(logWord(v.Tr, "log_w_none", nil), logTitleRunes)
				}
				return logText(s, memberReqNameCap)
			}
			return logPost{Icon: "✏️", Tag: tag, IDs: []int64{user.Id}, Lines: []logLine{
				{"log_l_who", logNamed(user.Id, now, user.Username)},
				{"log_l_was", value(before)}, {"log_l_now", value(after)},
			}}
		})
	}
	if was != now {
		post("log_t_name", was, now)
	}
	if old.Username != user.Username {
		post("log_t_username", logAt(old.Username), logAt(user.Username))
	}
}

func logAt(username string) string {
	if username == "" {
		return ""
	}
	return "@" + strings.TrimPrefix(username, "@")
}

// logKeepsOf is which of names and texts the group's log takes. It is one cached read.
func logKeepsOf(ctx context.Context, chatID int64) (names, texts bool) {
	ctx, cancel := context.WithTimeout(ctx, modRecordTimeout)
	defer cancel()
	row := logchannels.GetContext(ctx, chatID)
	if row == nil || row.LogChannelID == 0 {
		return false, false
	}
	return logchannels.CategoryEnabled(row, logchannels.CategoryNames),
		logchannels.CategoryEnabled(row, logchannels.CategoryMessages)
}

// logKeepsMembers reports whether the log keeps anything of the group's members, so that a member who
// goes needs a forget marker: without one a message handled late stores them again.
func logKeepsMembers(ctx context.Context, chatID int64) bool {
	names, texts := logKeepsOf(ctx, chatID)
	return names || texts
}

// logForgetMember deletes what the log remembers of a member of a group, for /forgetme and a leave.
// It reports how many records went.
func logForgetMember(ctx context.Context, chatID, userID int64) (int64, error) {
	logNameSeen.Remove(logNameKey(chatID, userID))
	client := chatRedisClient()
	if client == nil {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, raidRedisTimeout)
	defer cancel()
	return client.Del(ctx, logNameKey(chatID, userID), logTextKey(chatID, userID)).Result()
}

const (
	logSweepCount   = 500
	logSweepTimeout = 30 * time.Second
)

// logDropUnkept deletes, in the background, the names and texts a group's log no longer takes.
func logDropUnkept(chatID int64) {
	group := ":{" + strconv.FormatInt(chatID, 10) + "}:"
	// This replica's memory of the names goes at once, so it cannot hide the next one.
	for _, key := range logNameSeen.Keys() {
		if strings.HasPrefix(key, "xenobot:log:name"+group) {
			logNameSeen.Remove(key)
		}
	}
	client := chatRedisClient()
	if client == nil {
		return
	}
	raidPosts.start()
	logGo(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, logSweepTimeout)
		defer cancel()
		row, err := logchannels.LoadContext(ctx, chatID)
		if err != nil {
			log.Warnf("[LogChannel] what is stored of chat %d was not deleted: %s", chatID, escalationErrClass(err))
			return
		}
		for kind, category := range map[string]string{"name": logchannels.CategoryNames, "text": logchannels.CategoryMessages} {
			if logchannels.CategoryEnabled(row, category) {
				continue
			}
			if err := logUnlinkMatching(ctx, client, "xenobot:log:"+kind+group+"*"); err != nil {
				log.Warnf("[LogChannel] what is stored of chat %d was not deleted: %s", chatID, chatRedisErrClass(err))
			}
		}
	})
}

func logUnlinkMatching(ctx context.Context, client *redis.Client, pattern string) error {
	var cursor uint64
	for {
		keys, next, err := client.Scan(ctx, cursor, pattern, logSweepCount).Result()
		if err != nil {
			return err
		}
		if len(keys) > 0 {
			if err := client.Unlink(ctx, keys...).Err(); err != nil {
				return err
			}
		}
		if next == 0 {
			return nil
		}
		cursor = next
	}
}

func init() {
	logchannels.TurnedOff = logDropUnkept
	logWatchers = append(logWatchers,
		handlers.NewMessage(message.All, logOnMemberMessage).SetAllowEdited(true),
		handlers.NewChatMember(nil, logOnNameJoin))
}

// logOnMemberMessage remembers a real member's name and text. The work is Redis only and done here,
// not in the background, so that a /forgetme or a leave that follows deletes what it wrote.
func logOnMemberMessage(b *gotgbot.Bot, ctx *ext.Context) (err error) {
	err = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("logOnMemberMessage", "LogEvents")

	msg := ctx.EffectiveMessage
	if !logGroupChat(msg.Chat) || (!memberContentMessage(msg) && len(msg.NewChatMembers) == 0) {
		return err
	}
	names, texts := logKeepsOf(context.Background(), msg.Chat.Id)
	if !names && !texts {
		return err
	}
	client := chatRedisClient()
	if client == nil {
		return err
	}
	// A join is a first sight: it seeds, and a name kept from before is replaced in silence.
	if len(msg.NewChatMembers) > 0 {
		for _, user := range msg.NewChatMembers {
			if names && !user.IsBot {
				logNameNote(client, msg.Chat.Id, user, msg.Date)
			}
		}
		return err
	}
	userID, ok := raidFloodSenderCounts(b, ctx)
	if !ok || ctx.EffectiveSender.User.IsBot {
		return err
	}
	edited := ctx.EditedMessage != nil
	if names && !edited {
		user := *ctx.EffectiveSender.User
		if old, changed := logNameNote(client, msg.Chat.Id, user, msg.Date); changed {
			logNameChanged(b, msg.Chat, user, old)
		}
	}
	if texts {
		logTextNote(b, client, msg, userID, edited)
	}
	return err
}

// logOnNameJoin seeds the name of a member who joined, where the bot gets chat_member updates.
func logOnNameJoin(_ *gotgbot.Bot, ctx *ext.Context) (err error) {
	err = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("logOnNameJoin", "LogEvents")

	upd := ctx.ChatMember
	now := upd.NewChatMember.MergeChatMember()
	if !logGroupChat(upd.Chat) || now.User.IsBot || logInGroup(upd.OldChatMember.MergeChatMember()) || !logInGroup(now) {
		return err
	}
	if names, _ := logKeepsOf(context.Background(), upd.Chat.Id); !names {
		return err
	}
	if client := chatRedisClient(); client != nil {
		logNameNote(client, upd.Chat.Id, now.User, upd.Date)
	}
	return err
}
