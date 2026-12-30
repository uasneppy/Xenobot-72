package modules

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/groupplan"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/wordrank"
)

// Every way something leaves the daily memory: a member, a message, a whole chat, the switches and a chat's
// move. Each function tries every store whatever failed before it, each with time of its own (a memory can
// reach back years), detached from a caller that may be cancelled or nearly out of time. Nothing here
// sends anything to Telegram.

// The stores a removal goes through; variables only so a test can make one fail.
var (
	chatDaysDeleteMember   = daymem.DeleteMember
	chatDaysDeleteMessages = daymem.DeleteMessages
	chatDaysWipeStored     = daymem.Wipe
	chatDaysRekey          = daymem.Rekey
	chatPlansDeleteMember  = groupplan.DeleteMember
	chatPlansDeleteMessage = groupplan.DeleteMessages
	chatPlansDeleteChat    = groupplan.DeleteChat
)

// chatDaysRemovalContext is the time one store gets for a removal.
func chatDaysRemovalContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), chatDaysWriteTimeout)
}

// chatDaysStep runs one step of a removal with time of its own.
func chatDaysStep[T any](ctx context.Context, step func(context.Context) (T, error)) (T, error) {
	ctx, cancel := chatDaysRemovalContext(ctx)
	defer cancel()
	return step(ctx)
}

// chatDaysDo is chatDaysStep for a step with nothing to count.
func chatDaysDo(ctx context.Context, step func(context.Context) error) error {
	ctx, cancel := chatDaysRemovalContext(ctx)
	defer cancel()
	return step(ctx)
}

// chatDaysRedisDo is chatDaysDo for a Redis step, which gets far less time than the database.
func chatDaysRedisDo(ctx context.Context, step func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), chatRedisTimeout)
	defer cancel()
	return step(ctx)
}

// chatDaysDropOwn removes the bot's kept lines drop picks; without Redis there are none.
func chatDaysDropOwn(ctx context.Context, chatID int64, drop func(chatOwnWord) bool) (removed int64, err error) {
	client := chatRedisClient()
	if client == nil {
		return 0, nil
	}
	err = chatDaysRedisDo(ctx, func(ctx context.Context) error {
		n, dropErr := chatDropOwnWords(ctx, client, chatID, drop)
		removed = int64(n)
		return dropErr
	})
	return removed, err
}

// chatDaysNames says which texts name one member (ruling R64): names holds what that member and the people
// linked to those texts are called.
type chatDaysNames struct {
	userID int64
	names  map[int64][]string
}

// in reports whether text names the member. A word that also fits somebody linked to the text, by the same
// word of their own name, is theirs.
func (n chatDaysNames) in(text string, linked []int64) bool {
	named := func(taken map[wordrank.Mention]bool) bool {
		return slices.ContainsFunc(n.names[n.userID], func(name string) bool { return dayNamed(text, name, taken) })
	}
	if !named(nil) {
		return false
	}
	taken := map[wordrank.Mention]bool{}
	for _, id := range linked {
		if id == n.userID {
			continue
		}
		for _, name := range n.names[id] {
			for _, m := range wordrank.Mentioned(text, name) {
				taken[m] = true
			}
		}
	}
	return named(taken)
}

// find returns the points about the member or naming them, and the rows whose mood names them.
func (n chatDaysNames) find(days []daymem.Day) (points, moods []int64) {
	for _, d := range days {
		if n.in(d.Mood, nil) {
			moods = append(moods, d.ID)
		}
		for _, p := range d.Points {
			if slices.Contains(p.About, n.userID) || n.in(p.Text, p.About) {
				points = append(points, p.ID)
			}
		}
	}
	return points, moods
}

// chatDaysRing is the message log, nothing without Redis.
func chatDaysRing(ctx context.Context, chatID int64) ([]chatLogEntry, error) {
	client := chatRedisClient()
	if client == nil {
		return nil, nil
	}
	return chatLogSince(ctx, client, chatID, 0)
}

// chatDaysLogNames are the names the message log knows the member by. /forgetme reads them before it takes the
// member's lines out.
func chatDaysLogNames(ctx context.Context, chatID, userID int64) []string {
	ring, err := chatDaysRing(ctx, chatID)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).
			Debugf("[Chat] the log's names could not be read: %s", chatRedisErrClass(err))
	}
	var names []string
	for _, e := range ring {
		if e.UserID == userID && !slices.Contains(names, e.Name) {
			names = append(names, e.Name)
		}
	}
	return names
}

// chatDaysNamesFor reads what the member and everybody linked to days and words are called: the users table
// and the log, and known for the member. What could be read is returned also with an error.
func chatDaysNamesFor(ctx context.Context, chatID, userID int64, known []string,
	days []daymem.Day, words []chatOwnWord,
) (chatDaysNames, error) {
	ids := []int64{userID}
	for _, d := range days {
		for _, p := range d.Points {
			ids = append(ids, p.About...)
		}
	}
	for _, w := range words {
		ids = append(append(ids, w.About...), w.AnsweredID)
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	n := chatDaysNames{userID: userID, names: map[int64][]string{userID: slices.Clone(known)}}
	users, usersErr := chatDaysUsers(ids, nil)
	for id, name := range users {
		n.names[id] = append(n.names[id], name)
	}
	ring, ringErr := chatDaysRing(ctx, chatID)
	for _, e := range ring {
		if _, wanted := users[e.UserID]; wanted && !slices.Contains(n.names[e.UserID], e.Name) {
			n.names[e.UserID] = append(n.names[e.UserID], e.Name)
		}
	}
	return n, cmp.Or(usersErr, ringErr)
}

// chatDaysCountAbout is how many points of the chat are about the member or name them: what a removal takes.
func chatDaysCountAbout(ctx context.Context, chatID, userID int64) (int, error) {
	days, err := daymem.All(ctx, chatID)
	if err != nil || len(days) == 0 {
		return 0, err
	}
	names, err := chatDaysNamesFor(ctx, chatID, userID, nil, days, nil)
	if err != nil {
		return 0, err
	}
	points, _ := names.find(days)
	return len(points), nil
}

// chatDaysForgetMember deletes every point about the member, made from their messages or naming them, clears
// the moods that name them, takes them out of the plans and drops the bot's lines that answered or speak of
// them. removed counts all of it.
func chatDaysForgetMember(ctx context.Context, chatID, userID int64) (removed int64, err error) {
	theirs, named, err := chatDaysForget(ctx, chatID, userID, true, nil)
	return theirs + named, err
}

// chatDaysForget is chatDaysForgetMember with more names the member goes by. theirs counts what was linked to
// them, named what only named them. Without byName (a seen leave of somebody the bot had nothing else of, R66)
// what names them goes only when something linked to them did, or could not be deleted.
func chatDaysForget(ctx context.Context, chatID, userID int64, byName bool, known []string) (theirs, named int64, err error) {
	theirs, err = chatDaysForgetLinked(ctx, chatID, userID)
	if !byName && theirs == 0 && err == nil {
		return 0, 0, nil
	}
	named, namedErr := chatDaysForgetNamed(ctx, chatID, userID, known)
	return theirs, named, cmp.Or(err, namedErr)
}

// chatDaysForgetLinked is the part of a removal that goes by links alone, and all of it for somebody who cannot
// be proved a member (R67): a name they chose afterwards would take other people's points.
func chatDaysForgetLinked(ctx context.Context, chatID, userID int64) (int64, error) {
	points, pointsErr := chatDaysStep(ctx, func(ctx context.Context) (int64, error) {
		return chatDaysDeleteMember(ctx, chatID, userID)
	})
	plans, plansErr := chatDaysStep(ctx, func(ctx context.Context) (int64, error) {
		return chatPlansDeleteMember(ctx, chatID, userID)
	})
	linked, linkedErr := chatDaysStep(ctx, func(ctx context.Context) (int64, error) {
		return chatDaysDropOwn(ctx, chatID, func(w chatOwnWord) bool {
			return w.AnsweredID == userID || slices.Contains(w.About, userID)
		})
	})
	return points + plans + linked, cmp.Or(pointsErr, plansErr, linkedErr)
}

// chatDaysForgetNamed removes the points, moods and kept lines that name the member.
func chatDaysForgetNamed(ctx context.Context, chatID, userID int64, known []string) (int64, error) {
	names := chatDaysNames{userID: userID}
	points, pointsErr := chatDaysStep(ctx, func(ctx context.Context) (int64, error) {
		// The texts are read outside the chat's lock; the delete is by ID.
		days, daysErr := daymem.All(ctx, chatID)
		words, wordsErr := chatDaysKeptWords(ctx, chatID)
		readErr := cmp.Or(daysErr, wordsErr)
		if len(days) == 0 && len(words) == 0 {
			return 0, readErr
		}
		var nameErr error
		names, nameErr = chatDaysNamesFor(ctx, chatID, userID, known, days, words)
		readErr = cmp.Or(readErr, nameErr)
		ids, moods := names.find(days)
		if len(ids)+len(moods) == 0 {
			return 0, readErr
		}
		n, removeErr := daymem.Remove(ctx, chatID, ids, moods)
		return n, cmp.Or(removeErr, readErr)
	})
	lines, linesErr := chatDaysStep(ctx, func(ctx context.Context) (int64, error) {
		return chatDaysDropOwn(ctx, chatID, func(w chatOwnWord) bool {
			return names.in(w.Text, append([]int64{w.AnsweredID}, w.About...))
		})
	})
	return points + lines, cmp.Or(pointsErr, linesErr)
}

// chatDaysKeptWords are the bot's kept lines; without Redis there are none.
func chatDaysKeptWords(ctx context.Context, chatID int64) ([]chatOwnWord, error) {
	client := chatRedisClient()
	if client == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	words, _, err := chatOwnScan(ctx, client, chatID)
	return words, err
}

// chatDaysLeftTTL is how long a leave's removal that failed is tried again.
const chatDaysLeftTTL = 30 * 24 * time.Hour

// chatDaysRememberLeft notes a member whose removal on leaving failed, for the chat's next day task.
func chatDaysRememberLeft(ctx context.Context, chatID, userID int64) error {
	client := chatRedisClient()
	if client == nil {
		return nil
	}
	return chatDaysRedisDo(ctx, func(ctx context.Context) error {
		key := chatDaysKey(chatID, "left")
		pipe := client.TxPipeline()
		pipe.SAdd(ctx, key, userID)
		pipe.Expire(ctx, key, chatDaysLeftTTL)
		_, err := pipe.Exec(ctx)
		return err
	})
}

// chatDaysRetryLeft runs the removals that failed when their members left.
func chatDaysRetryLeft(ctx context.Context, client *redis.Client, chatID int64) {
	key := chatDaysKey(chatID, "left")
	members, err := client.SMembers(ctx, key).Result()
	if err != nil {
		return
	}
	for _, member := range members {
		userID, err := strconv.ParseInt(member, 10, 64)
		if err == nil {
			_, err = chatDaysForgetMember(ctx, chatID, userID)
		}
		if err == nil {
			err = client.SRem(ctx, key, member).Err()
		}
		if err != nil {
			log.WithField("chat_id", chatID).Warn("[Chat] the daily memory of a member who left could still not be deleted")
		}
	}
}

// chatDaysForgetMessages deletes every point and plan made from one of the messages, and the bot's kept lines
// that are one of them, replied to one or came from one.
func chatDaysForgetMessages(ctx context.Context, chatID int64, ids ...int64) (removed int64, err error) {
	points, pointsErr := chatDaysStep(ctx, func(ctx context.Context) (int64, error) {
		return chatDaysDeleteMessages(ctx, chatID, ids...)
	})
	plans, plansErr := chatDaysStep(ctx, func(ctx context.Context) (int64, error) {
		return chatPlansDeleteMessage(ctx, chatID, ids...)
	})
	lines, linesErr := chatDaysDropOwn(ctx, chatID, func(w chatOwnWord) bool {
		return slices.ContainsFunc(slices.Concat([]int64{w.MessageID}, w.ReplyTo, w.From),
			func(id int64) bool { return slices.Contains(ids, id) })
	})
	return points + plans + lines, cmp.Or(pointsErr, plansErr, linesErr)
}

// chatDaysDropPlanSendNote removes the note of a plan line that is being sent, so that a send that fails
// from here on puts no plan back. Without Redis no line is being sent.
func chatDaysDropPlanSendNote(ctx context.Context, chatID int64) error {
	client := chatRedisClient()
	if client == nil {
		return nil
	}
	return chatDaysRedisDo(ctx, func(ctx context.Context) error { return client.Del(ctx, chatDaysKey(chatID, planSendKey)).Err() })
}

// chatDaysDeletePlans is how every delete of all of a chat's plans is made: the send note first, then the
// plans. The note's failure comes apart, because most callers have nothing to repeat for it.
func chatDaysDeletePlans(ctx context.Context, chatID int64) (noteErr, err error) {
	noteErr = chatDaysDropPlanSendNote(ctx, chatID)
	if noteErr != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] the plan send note could not be deleted: %s", chatRedisErrClass(noteErr))
	}
	return noteErr, chatDaysDo(ctx, func(ctx context.Context) error { return chatPlansDeleteChat(ctx, chatID) })
}

// chatDaysDeleteEverything deletes the chat's days, months, notes, plans, kept lines and day keys. With the
// switch left on (stillOn) the last chatDaysBack days stay deleted and nothing said so far is read again;
// with it off no gone row stays, so turning it on writes the days still in the log.
func chatDaysDeleteEverything(ctx context.Context, chatID int64, stillOn bool) error {
	var storedErr error
	if stillOn {
		// Where to go on from comes first: without it nothing is deleted.
		dates, covered, err := chatDaysWipePoint(ctx, chatID)
		if err != nil {
			return err
		}
		storedErr = chatDaysDo(ctx, func(ctx context.Context) error {
			return chatDaysWipeStored(ctx, chatID, dates, covered)
		})
	} else {
		storedErr = chatDaysDo(ctx, func(ctx context.Context) error { return chatDaysDeleteChat(ctx, chatID) })
	}
	noteErr, plansErr := chatDaysDeletePlans(ctx, chatID)
	return cmp.Or(storedErr, noteErr, plansErr, chatDaysDeleteKept(ctx, chatID))
}

// chatDaysWipePoint is what a wipe with the switch on leaves behind: the past dates that are never written
// again, oldest first, and the newest message ID of the log and of the bot's lines.
func chatDaysWipePoint(ctx context.Context, chatID int64) (dates []string, covered int64, err error) {
	ctx, cancel := chatDaysRemovalContext(ctx)
	defer cancel()
	loc, err := chatDaysClock(ctx, chatID)
	if err != nil {
		return nil, 0, err
	}
	today := dayDateOf(chatDaysNow(), loc)
	for i := chatDaysBack; i > 0; i-- {
		dates = append(dates, dayShift(today, -i))
	}
	client := chatRedisClient()
	if client == nil {
		return dates, 0, nil
	}
	ring, err := chatLogSince(ctx, client, chatID, 0)
	if err != nil {
		return nil, 0, err
	}
	var own []chatOwnWord
	err = chatDaysRedisDo(ctx, func(ctx context.Context) (readErr error) {
		own, readErr = chatOwnWords(ctx, client, chatID, 0)
		return readErr
	})
	if err != nil {
		return nil, 0, err
	}
	for _, e := range ring {
		covered = max(covered, e.MessageID)
	}
	for _, w := range own {
		covered = max(covered, w.MessageID)
	}
	return dates, covered, nil
}

// chatDaysDeleteKept deletes what the chat has in Redis: the kept lines, the gate's keys and every key of
// the last chatDaysBack+1 dates.
func chatDaysDeleteKept(ctx context.Context, chatID int64) error {
	client := chatRedisClient()
	if client == nil {
		return nil
	}
	ownErr := chatDaysRedisDo(ctx, func(ctx context.Context) error { return chatWipeOwnWords(ctx, client, chatID) })
	// A zone that cannot be read only moves the dates by a day, which the extra one covers.
	zoneCtx, cancel := chatDaysRemovalContext(ctx)
	defer cancel()
	loc, err := chatDaysClock(zoneCtx, chatID)
	if err != nil {
		loc = defaultChatLocation()
	}
	return cmp.Or(ownErr, chatDaysRedisDo(ctx, func(ctx context.Context) error {
		today := dayDateOf(chatDaysNow(), loc)
		keys := []string{
			chatDaysKey(chatID, "n"), chatDaysKey(chatID, "cd"), chatDaysKey(chatID, "last"), chatDaysKey(chatID, "skip"),
		}
		for i := -1; i <= chatDaysBack+1; i++ {
			date := dayShift(today, -i)
			for _, part := range []string{"done:", "try:", "bad:", "wait:", "month:"} {
				keys = append(keys, chatDaysKey(chatID, part+date))
			}
		}
		return client.Del(ctx, keys...).Err()
	}))
}

// chatDaysStoreOff stores Daily memory as off.
func chatDaysStoreOff(ctx context.Context, chatID, by int64) error {
	return chatDaysDo(ctx, func(ctx context.Context) error { return chatConvWrites.Days(ctx, chatID, false, "", by) })
}

// chatDaysSwitchedOff follows one of the owner's other switches going off: Daily memory goes off with it and
// everything is deleted, also where it was off already, so that a press repeats a failed delete. A chat that
// never had it on gets nothing written about it.
func chatDaysSwitchedOff(ctx context.Context, chatID, by int64) error {
	conv, err := chatDaysStep(ctx, func(ctx context.Context) (chatconv.Settings, error) { return chatConvRead(ctx, chatID) })
	if err != nil || conv.DaysEnabled || conv.DaysWriter != "" {
		storeErr := chatDaysStoreOff(ctx, chatID, by)
		return cmp.Or(storeErr, chatDaysDeleteEverything(ctx, chatID, false))
	}
	// Never on here: the switch the owner pressed is saved whatever Redis does, and what Redis holds expires.
	daysErr := chatDaysDo(ctx, func(ctx context.Context) error { return chatDaysDeleteChat(ctx, chatID) })
	_, plansErr := chatDaysDeletePlans(ctx, chatID)
	storedErr := cmp.Or(daysErr, plansErr)
	if err := chatDaysDeleteKept(ctx, chatID); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] the day keys could not be deleted: %s", chatRedisErrClass(err))
	}
	return storedErr
}

// chatDaysAfterOff is chatDaysSwitchedOff for a switch's apply function, run last, so that nothing before it
// can skip it and it takes none of the other deletes' time.
func chatDaysAfterOff(ctx context.Context, chatID, by int64, res *chatApplyResult) {
	if err := chatDaysSwitchedOff(ctx, chatID, by); err != nil {
		log.WithField("chat_id", chatID).Warnf("[Chat] deleting the daily memory failed: %s", escalationErrClass(err))
		*res = chatApplyResult{Outcome: chatSaveFailed, Err: err}
		return
	}
	if res.Settings != nil {
		res.Settings.DaysEnabled, res.Settings.DaysWriter = false, ""
	}
}

// applyChatDays switches a chat's Daily memory on or off. It judges no person's rights. On turns Room
// context on, stores the writer the owner agreed to and writes the past days; Off deletes everything at once,
// and a failed delete is a failed save.
func applyChatDays(ctx context.Context, chatID int64, on bool, by int64) chatApplyResult {
	failed := func(err error) chatApplyResult {
		log.WithField("chat_id", chatID).Warnf("[Chat] saving the daily memory switch failed: %s", escalationErrClass(err))
		return chatApplyResult{Outcome: chatSaveFailed, Err: err}
	}
	if !on {
		if err := chatDaysStoreOff(ctx, chatID, by); err != nil {
			return failed(err)
		}
		// Only now: a line sent past the switch check would come back with the memory.
		if err := chatDaysDeleteEverything(ctx, chatID, false); err != nil {
			return failed(err)
		}
		return chatReadBack(ctx, chatID)
	}
	conv, err := chatConvRead(ctx, chatID)
	if err != nil {
		return failed(err)
	}
	writer, _, ok := dayWriterOf(conv)
	if !ok {
		return chatApplyResult{Outcome: chatNoWriter}
	}
	if conv.DaysEnabled && conv.DaysWriter == writer {
		return chatApplyResult{Outcome: chatApplied, Settings: &conv}
	}
	// Room context first: a failure then leaves Daily memory off.
	if res := applyPresenceAmbientContext(ctx, chatID, true, by); res.Outcome != presenceApplied {
		return chatApplyResult{Outcome: chatSaveFailed, Err: res.Err}
	}
	if err := chatConvWrites.Days(ctx, chatID, true, writer, by); err != nil {
		return failed(err)
	}
	chatDaysOffer(dayTask{chatID: chatID, kind: chatDaysCatchup})
	return chatReadBack(ctx, chatID)
}

// chatDaysMoveChat follows a group that became a supergroup: the days move and stay unused until Daily
// memory is turned on there, the plans, kept lines and keys of the old chat go and its switch goes off.
// Telegram announces a move from both chats, so every step runs twice without harm.
func chatDaysMoveChat(oldChatID, newChatID int64) {
	ctx := context.Background()
	fields := log.Fields{"chat_id": oldChatID, "new_chat_id": newChatID}
	rekeyErr := chatDaysDo(ctx, func(ctx context.Context) error { return chatDaysRekey(ctx, oldChatID, newChatID) })
	if rekeyErr != nil {
		log.WithFields(fields).Warn("[Chat] the daily memory of a moved chat could not be moved")
	}
	if _, err := chatDaysDeletePlans(ctx, oldChatID); err != nil {
		log.WithFields(fields).Warn("[Chat] the plans of a moved chat could not be deleted")
	}
	if err := chatDaysDeleteKept(ctx, oldChatID); err != nil {
		log.WithFields(fields).Debugf("[Chat] the day keys of a moved chat could not be deleted: %s", chatRedisErrClass(err))
	}
	// Only once the days are safe: a write in flight that finds the switch off deletes what the chat holds.
	if rekeyErr != nil {
		return
	}
	// The stored row, whatever the server's list says.
	conv, err := chatDaysStep(ctx, func(ctx context.Context) (chatconv.Settings, error) { return chatConvRead(ctx, oldChatID) })
	if err == nil && !conv.DaysEnabled {
		return
	}
	if err := chatDaysStoreOff(ctx, oldChatID, 0); err != nil {
		log.WithFields(fields).Warn("[Chat] Daily memory of a moved chat could not be switched off")
	}
}
